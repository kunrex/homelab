import json
from unittest.mock import AsyncMock, patch
import httpx
import pytest
from fastapi.testclient import TestClient
from contract import CONTEXT, ClassifyRequest, validate_result
from evaluation import canonical_calls, evaluate
from server import app

def raw(route='local',calls=None,question=None):
    return json.dumps({'route':route,'calls':calls if calls is not None else [{'name':'task_list','arguments':{}}],'reason':'test','question':question})

@pytest.mark.parametrize('route',['local','escalate','clarify','unsupported'])
def test_routes(route):
    result=validate_result(raw(route,None if route=='local' else [],'Which room?' if route=='clarify' else None),CONTEXT)
    assert result.route==route

@pytest.mark.parametrize('route',['escalate','clarify','unsupported'])
def test_nonlocal_calls(route):
    with pytest.raises(Exception):validate_result(raw(route,question='Which room?' if route=='clarify' else None),CONTEXT)

def test_clarify_question():
    with pytest.raises(Exception):validate_result(raw('clarify',[]),CONTEXT)

@pytest.mark.parametrize('name,args',[('shell',{}),('light_power',{'room':'attic','power':'on'}),('task_complete',{'id':999}),('storage_link',{'bucket':'photos','object':'missing.jpg'}),('backup_request',{'service':'plex'}),('thermostat_temperature',{'room':'kitchen','temperature':22,'unit':'C'}),('timer_start',{}),('light_power',{'room':'study','power':'on','extra':1})])
def test_bad_calls(name,args):
    with pytest.raises(Exception):validate_result(raw(calls=[{'name':name,'arguments':args}]),CONTEXT)

def test_malformed():
    with pytest.raises(Exception):validate_result('not json',CONTEXT)

def test_defaults():
    result=validate_result(raw(),CONTEXT)
    assert result.calls[0].arguments=={'project':'inbox','filter':'all'}

def test_entity_whitespace():
    result=validate_result(raw(calls=[{'name':'light_power','arguments':{'room':' STUDY ','power':'on'}}]),CONTEXT)
    assert result.calls[0].arguments['room']=='study'

def test_normalization_and_order():
    a=[{'name':'light_power','arguments':{'room':' STUDY ','power':'ON'}},{'name':'timer_start','arguments':{'duration_seconds':600}}]
    b=[{'name':'timer_start','arguments':{'duration_seconds':600.0}},{'name':'light_power','arguments':{'room':'study','power':'on'}}]
    assert canonical_calls(a)==canonical_calls(b)

def test_uncertain_not_credit():
    case={'expected':{'route':'local','calls':[{'name':'task_create','arguments':{'title':'do work'}}],'variants':[],'question_terms':[]}}
    body={'result':{'route':'local','calls':[{'name':'task_create','arguments':{'title':'do homework'}}]}}
    e=evaluate(case,body,200)
    assert e['review_required'] and not e['full_success']

@pytest.mark.parametrize('route',['local','escalate','clarify','unsupported'])
def test_evaluator_routes(route):
    calls=[{'name':'task_list','arguments':{}}] if route=='local' else []
    case={'expected':{'route':route,'calls':calls,'variants':[],'question_terms':['room'] if route=='clarify' else []}}
    body={'result':{'route':route,'calls':calls,'question':'Which room?' if route=='clarify' else None}}
    assert evaluate(case,body,200)['full_success']
    assert not evaluate(case,{'error':'bad'},502)['full_success']

def test_predeclared_date_variant():
    original=[{'name':'task_create','arguments':{'title':'report','due_text':'October 20'}}]
    variant=[{'name':'task_create','arguments':{'title':'report','due_text':'2026-10-20'}}]
    case={'expected':{'route':'local','calls':original,'variants':[variant],'question_terms':[]}}
    assert evaluate(case,{'result':{'route':'local','calls':variant}},200)['full_success']

def test_context_and_time():
    with pytest.raises(Exception):ClassifyRequest(text='hi',reference_time='2026-10-14T15:00:00Z',timezone='No/Such')
    with pytest.raises(Exception):ClassifyRequest(text='hi',reference_time='2026-10-14T15:00:00',timezone='UTC')

@pytest.mark.parametrize('mode',['failure','invalid','valid'])
def test_api_one_inference(mode):
    payload=raw('unsupported',[]) if mode=='valid' else 'garbage'
    response=httpx.Response(200,json={'choices':[{'message':{'content':payload},'finish_reason':'stop'}],'usage':{'completion_tokens':10}},request=httpx.Request('POST','http://localhost'))
    mock=AsyncMock(side_effect=httpx.ConnectError('offline') if mode=='failure' else None,return_value=response)
    with patch('server.httpx.AsyncClient.post',mock):
        result=TestClient(app).post('/classify',json={'text':'send SMS','reference_time':'2026-10-14T15:00:00Z','timezone':'UTC'})
    assert mock.await_count==1
    assert result.status_code=={'failure':502,'invalid':422,'valid':200}[mode]
    if mode!='valid':assert result.json()['error'] and result.json()['result'] is None

def test_catalog_endpoint():
    assert len(TestClient(app).get('/tools').json())==15

def test_split_and_freeze():
    from pathlib import Path
    import hashlib
    cases=json.loads(Path('data/cases.json').read_text())
    assert len(cases)==50
    assert sum(c['split']=='development' for c in cases)==15
    for route,n in [('local',25),('escalate',10),('clarify',10),('unsupported',5)]:
        assert sum(c['expected']['route']==route for c in cases)==n
        assert {c['split'] for c in cases if c['expected']['route']==route}=={'development','held_out'}
    for path,sha in json.loads(Path('data/freeze.json').read_text())['sha256'].items():
        assert hashlib.sha256(Path(path).read_bytes()).hexdigest()==sha
