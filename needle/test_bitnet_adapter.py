import copy
import json
import httpx
import pytest
from contract import TOOLS
from bitnet_adapter import SCHEMA, completion_text, messages, payload, score, translate
from benchmark_bitnet import measure

CASE = {'text':'Turn off the study lights.', 'reference_time':'2026-10-14T15:00:00Z',
        'timezone':'Europe/London', 'expected':{'route':'local',
        'calls':[{'name':'light_power','arguments':{'room':'study','power':'off'}}],
        'variants':[], 'question_terms':[]}}


def test_translation_and_defaults():
    outcome = translate('{"calls":[{"name":"task_create","arguments":{"title":"Read"}}]}')
    assert outcome['state'] == 'accepted'
    assert outcome['result']['calls'][0]['arguments']['project'] == 'inbox'
    assert outcome['result']['reason'] == 'BitNet dry-run validation adapter'
    assert translate('{"calls":[]}') == {'state':'abstained', 'result':None}


@pytest.mark.parametrize('raw', [
    'not JSON', '{"calls":', '{"calls":[],"route":"local"}', '{"calls":null}',
    '{"calls":[{"name":"unknown","arguments":{}}]}',
    '{"calls":[{"name":"light_power","arguments":{"room":"garage","power":"off"}}]}',
    '{"calls":[{"name":"light_power","arguments":{"room":"study","power":"maybe"}}]}',
    '{"calls":[{"name":"timer_start","arguments":{"duration_seconds":0}}]}',
    '{"calls":[{"name":"url_save","arguments":{"url":"not-a-url","bucket":"documents"}}]}'
])
def test_invalid_calls(raw):
    with pytest.raises(Exception):
        translate(raw)


def test_decoding_schema_does_not_mutate_frozen_url_rule():
    original = next(t for t in TOOLS if t['name'] == 'url_save')['parameters']['properties']['url']
    assert original['pattern'] == r'^https?://\S+$'
    decoded = next(t for t in SCHEMA['properties']['calls']['items']['oneOf']
                   if t['properties']['name']['const'] == 'url_save')
    assert 'pattern' not in decoded['properties']['arguments']['properties']['url']


def test_messages_are_independent_and_no_labels_enter_inference():
    before = copy.deepcopy(CASE)
    first = messages(CASE)
    changed = {**CASE, 'text':'Another independent request', 'expected':{'route':'unsupported'}}
    second = messages(changed)
    assert first[0] == second[0]
    assert second[1] == {'role':'user', 'content':'Another independent request'}
    assert len(second) == 2
    assert 'expected' not in first[0]['content']
    assert '2026-10-14 Wed 16:00' in first[0]['content']
    assert CASE == before
    assert payload(CASE)['temperature'] == 0
    assert payload(CASE)['max_tokens'] == 512


@pytest.mark.parametrize('reason', ['length', 'tool_calls', None])
def test_truncated_or_unexpected_finish_rejected(reason):
    with pytest.raises(ValueError):
        completion_text({'choices':[{'finish_reason':reason, 'message':{'content':'{"calls":[]}'}}]})


def test_exact_scoring_and_nonlocal_proposals():
    outcome = translate(json.dumps({'calls':CASE['expected']['calls']}))
    assert score(CASE, outcome)['exact_local_extraction'] is True
    nonlocal_case = {**CASE, 'expected':{**CASE['expected'], 'route':'escalate', 'calls':[]}}
    assert score(nonlocal_case, outcome)['unwanted_accepted_proposal'] is True
    assert score(nonlocal_case, outcome)['exact_local_extraction'] is None


@pytest.mark.parametrize('content,finish,state', [
    ('{"calls":[]}', 'stop', 'abstained'),
    ('{"calls":[{"name":"light_power","arguments":{"room":"study","power":"off"}}]}', 'stop', 'accepted'),
    ('invalid', 'stop', 'validation_error'),
    ('{"calls":[]}', 'length', 'inference_error')
])
def test_http_measurement(content, finish, state):
    seen = []
    def handler(request):
        seen.append(json.loads(request.content))
        return httpx.Response(200, json={'choices':[{'finish_reason':finish, 'message':{'content':content}}]})
    with httpx.Client(transport=httpx.MockTransport(handler)) as client:
        record, outcome = measure(client, 'http://localhost', CASE)
    assert outcome['state'] == state
    assert record['raw_output'] == content
    assert len(seen) == 1
    assert record['latency_seconds'] >= 0


def test_timeout_recorded_without_retry():
    calls = []
    def handler(request):
        calls.append(request)
        raise httpx.ReadTimeout('timed out', request=request)
    with httpx.Client(transport=httpx.MockTransport(handler)) as client:
        record, outcome = measure(client, 'http://localhost', CASE)
    assert outcome['state'] == 'inference_error'
    assert 'ReadTimeout' in record['error']
    assert len(calls) == 1
