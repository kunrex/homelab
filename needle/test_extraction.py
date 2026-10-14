import json
from unittest.mock import AsyncMock, patch
import httpx
import pytest
from fastapi.testclient import TestClient
from contract import ClassifyRequest
import extraction_server as server
from benchmark_extraction import CONTROL, PRIMARY_IDS, SECONDARY, score

CALL = CONTROL['expected']['calls'][0]
REQUEST = {k:CONTROL[k] for k in ['text','reference_time','timezone']}

@pytest.mark.parametrize('value', [
    {'calls':[], 'route':'local'}, {'calls':[], 'reason':'test'}, {'calls':[]},
    {'calls':[{'name':'unknown','arguments':{}}]},
    {'calls':[{'name':'light_power','arguments':{'room':'attic','power':'off'}}]},
    {'calls':[{'name':'light_power','arguments':{'room':'study','power':'off','extra':1}}]},
    {'calls':[{'name':'backup_request','arguments':{'service':'plex'}}]},
    {'calls':[{'name':'thermostat_temperature','arguments':{'room':'kitchen','temperature':22,'unit':'C'}}]},
    {'calls':[{'name':'storage_link','arguments':{'bucket':'photos','object':'missing.jpg'}}]},
    {'calls':[CALL]*4}
])
def test_reject(value):
    with pytest.raises(Exception):
        server.validate_extraction(json.dumps(value))

def test_calls_only_and_defaults():
    assert server.validate_extraction(json.dumps({'calls':[CALL]})) == {'calls':[CALL]}
    assert server.validate_extraction('{"calls":[{"name":"task_list","arguments":{}}]}') == {
        'calls':[{'name':'task_list','arguments':{'project':'inbox','filter':'all'}}]}

def test_plain_user_and_fixed_facts():
    messages = server.messages(ClassifyRequest(**REQUEST))
    assert messages[1]['content'] == REQUEST['text']
    assert 'Reference time:' in messages[0]['content']
    assert 'KNOWN ENTITIES' in messages[0]['content']
    assert len(server.CATALOG) == 15

@pytest.mark.parametrize('mode', ['valid','invalid','empty','extra','length','http','offline'])
def test_api(mode):
    raw = json.dumps({'calls':[CALL], **({'route':'local'} if mode == 'extra' else {})})
    if mode == 'invalid': raw = 'garbage'
    if mode == 'empty': raw = '{"calls":[]}'
    response = httpx.Response(503 if mode == 'http' else 200, json={
        'choices':[{'message':{'content':raw},'finish_reason':'length' if mode == 'length' else 'stop'}],
        'usage':{'completion_tokens':10}
    })
    mock = AsyncMock(return_value=response, side_effect=httpx.ConnectError('offline') if mode == 'offline' else None)
    with patch('extraction_server.httpx.AsyncClient.post', mock):
        result = TestClient(server.app).post('/extract', json=REQUEST)
    assert mock.await_count == 1
    assert result.status_code == (200 if mode == 'valid' else 422 if mode in ['invalid','empty','extra'] else 502)
    body = result.json()
    assert body['result'] == ({'calls':[CALL]} if mode == 'valid' else None)
    assert not server.busy
    payload = mock.call_args.kwargs['json']
    assert set(payload['response_format']['json_schema']['schema']['properties']) == {'calls'}
    if mode not in ['http','offline']:
        assert body['raw_output'] == raw

def test_strata_and_scoring():
    cases = json.load(open('data/cases.json'))
    selected = [c for c in cases if c['id'] in PRIMARY_IDS]
    assert len(selected) == 21
    assert len({call['name'] for c in selected for call in c['expected']['calls']}) == 15
    assert not set(PRIMARY_IDS) & set(SECONDARY)
    good = score(CONTROL, {'result':{'calls':[CALL]}}, 200)
    assert good['extraction_success']
    assert not any('route' in k for k in good)
    bad = score(CONTROL, {'result':{'calls':[CALL, CALL]}}, 200)
    assert not bad['extraction_success'] and bad['extra_actions'] == ['light_power']
    assert not score(CONTROL, {'error':'bad'}, 422)['extraction_success']
