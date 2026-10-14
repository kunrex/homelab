"""Compatibility and token budget checks before measured application requests."""
import hashlib
import json
import subprocess
from pathlib import Path
import httpx
from contract import ClassifyRequest, OUTPUT_SCHEMA
from server import messages
ROOT=Path(__file__).resolve().parent
with httpx.Client(base_url='http://127.0.0.1:8081',timeout=120) as client:
    props=client.get('/props');props.raise_for_status()
    data=props.json()
    (ROOT/'results/runtime_props.json').write_text(json.dumps(data,indent=2))
    template=data.get('chat_template','')
    assert 'im_start' in template and 'im_end' in template, 'Unexpected chat template'
    payload={'messages':[{'role':'system','content':'Output only JSON with route, calls, reason, question. A request to send SMS is unsupported, calls empty, question null.'},{'role':'user','content':'Send SMS.'}], 'temperature':0.1,'max_tokens':128,'response_format':{'type':'json_schema','json_schema':{'name':'router','strict':True,'schema':OUTPUT_SCHEMA}}}
    smoke=client.post('/v1/chat/completions',json=payload);smoke.raise_for_status()
    smoke_data=smoke.json()
    json.loads(smoke_data['choices'][0]['message']['content'])
    cases=json.loads((ROOT/'data/cases.json').read_text())
    budgets=[]
    for c in cases:
        req=ClassifyRequest.model_validate({k:c[k] for k in ['text','reference_time','timezone']})
        formatted=client.post('/apply-template',json={'messages':messages(req),'add_generation_prompt':True})
        formatted.raise_for_status()
        prompt=formatted.json()['prompt']
        tokens=client.post('/tokenize',json={'content':prompt,'add_special':False})
        tokens.raise_for_status()
        n=len(tokens.json()['tokens'])
        budgets.append({'case_id':c['id'],'prompt_tokens':n,'output_allowance':384,'total':n+384})
    assert max(b['total'] for b in budgets)<=4096, 'Context too small'
    (ROOT/'results/token_budget.json').write_text(json.dumps({'context':4096,'max_total':max(b['total'] for b in budgets),'cases':budgets,'note':'Actual embedded chat template via /apply-template and /tokenize; budget checks do not classify cases.'},indent=2))
    verification={'chat_template_verified':True,'schema_constrained_output':True,'smoke_response':smoke_data,'budget_verified':True,'runtime_limitations':['CPU-only; single slot; no live tools','Grammar ensures structure, not routing semantics','Fixed 384-token generation cap; truncation is an explicit error']}
    (ROOT/'results/verification.json').write_text(json.dumps(verification,indent=2))
config_path=ROOT/'results/config.json'
config=json.loads(config_path.read_text())
version=subprocess.run([str(ROOT/'vendor/llama.cpp/build/bin/llama-server'),'--version'],capture_output=True,text=True)
config['runtime_version']=(version.stdout+version.stderr).strip()
config_path.write_text(json.dumps(config,indent=2))
print('Verified proper template, JSON schema, and context budget.')
