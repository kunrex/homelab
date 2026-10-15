import copy
import json
from unittest.mock import Mock
import pytest
from contract import ROOT
from needle_adapter import infer, score, system_facts, translate


def response(calls=None, **extra):
    return {'type':'call', 'success':True, 'error':None, 'error_code':None,
            'function_calls':calls if calls is not None else [{'name':'light_power', 'arguments':{'room':'study', 'power':'off'}}],
            'suppressed_calls':[], **extra}


def test_translation_defaults_and_no_mutation():
    raw = response([{'name':'task_create', 'arguments':{'title':'Read'}}])
    before = copy.deepcopy(raw)
    result = translate(raw)
    assert result['state'] == 'accepted'
    assert result['result']['calls'][0]['arguments'] == {'title':'Read', 'project':'inbox'}
    assert raw == before
    assert result['result']['reason'] == 'Needle dry-run validation adapter'


@pytest.mark.parametrize('raw,state', [
    (response([], type='respond'), 'abstained'),
    (response([], suppressed_calls=[{'name':'light_power'}]), 'suppressed'),
    (response(suppressed_calls=[{'name':'timer_start'}]), 'suppressed'),
    (response(validation={'ungrounded':['light_power.room']}), 'ungrounded'),
])
def test_withheld_never_credited(raw, state):
    assert translate(raw) == {'state':state, 'result':None}


@pytest.mark.parametrize('call', [
    {'name':'light_power','arguments':{'room':'garage','power':'off'}},
    {'name':'light_power','arguments':{'room':'study','power':'maybe'}},
    {'name':'light_power','arguments':{'room':'study'}},
    {'name':'timer_start','arguments':{'duration_seconds':0}},
    {'name':'unknown','arguments':{}},
])
def test_invalid_proposals(call):
    with pytest.raises(Exception):
        translate(response([call]))


@pytest.mark.parametrize('extra', [{'success':False}, {'error':'failed'}, {'error_code':5},
                                   {'function_calls':None}, {'type':'respond'}])
def test_error_response(extra):
    with pytest.raises(ValueError):
        translate(response(**extra))


def test_missing_confidence_is_not_invented():
    assert translate(response())['state'] == 'accepted'
    assert translate(response(confidence=None))['state'] == 'accepted'


def test_reset_before_every_independent_completion():
    agent = Mock()
    agent.complete.return_value = response()
    infer(agent, 'first'); infer(agent, 'second')
    assert [c[0] for c in agent.mock_calls] == ['reset','complete','reset','complete']
    agent.run.assert_not_called()


def test_inference_error_propagates_without_retry():
    agent = Mock()
    agent.complete.side_effect = RuntimeError('engine failed')
    with pytest.raises(RuntimeError):
        infer(agent, 'request')
    assert agent.complete.call_count == 1


def test_facts_and_local_scoring():
    cases = json.loads((ROOT / 'data/cases.json').read_text())
    case = next(c for c in cases if c['expected']['calls'] == response()['function_calls'])
    assert 'date: 2026-10-14 Wed 16:00' in system_facts(case)
    assert case['text'] not in system_facts(case)
    assert score(case, translate(response()))['exact_local_extraction'] is True
    nonlocal_case = next(c for c in cases if c['expected']['route'] == 'escalate')
    scores = score(nonlocal_case, translate(response()))
    assert scores['unwanted_accepted_proposal'] is True
    assert scores['exact_local_extraction'] is None
    assert not any('route' in k for k in scores)
