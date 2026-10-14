"""Finish the baseline, try one development-only prompt revision, freeze final, evaluate.
No held-out outcomes are used in selection. Reuses baseline held-out only if v1 wins.
"""
import datetime
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time
import httpx
import psutil

ROOT=Path(__file__).resolve().parent
os.chdir(ROOT)
PYTHON=str(ROOT/'.venv/bin/python')

def records(path):
    return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

def development_summary(path):
    # Do not compute or display held-out outcomes until final selection is frozen.
    rows=[r for r in records(path) if not r['warmup'] and r['split']=='development']
    assert len(rows)==45, f'Expected 45 development samples, got {len(rows)}'
    return {'requests':len(rows),'full_success':sum(r['full_success'] for r in rows),'route_correct':sum(r['route_correct'] for r in rows),'valid_responses':sum(r['http_status']==200 for r in rows),'failures':[{'case_id':r['case_id'],'repetition':r['repetition'],'error':r['error'],'output':r['validated_output'],'raw':r['raw_output']} for r in rows if not r['full_success']]}

def restart_application(prompt):
    path=ROOT/'logs/application.pid'
    if path.exists():
        try:
            proc=psutil.Process(int(path.read_text()))
            assert Path(proc.cwd()).resolve()==ROOT and 'server:app' in proc.cmdline(), 'PID identity mismatch'
            proc.terminate();proc.wait(timeout=30)
        except psutil.NoSuchProcess: pass
    log=(ROOT/f'logs/application-{Path(prompt).stem}.log').open('a')
    proc=subprocess.Popen([str(ROOT/'.venv/bin/uvicorn'),'server:app','--host','127.0.0.1','--port','8082','--workers','1'],env={**os.environ,'PROMPT':prompt},cwd=ROOT,stdout=log,stderr=subprocess.STDOUT,start_new_session=True)
    path.write_text(str(proc.pid)+'\n')
    wanted=hashlib.sha256((ROOT/prompt).read_bytes()).hexdigest()
    for _ in range(60):
        try:
            health=httpx.get('http://127.0.0.1:8082/health',timeout=2).json()
            if health['status']=='ok' and health['prompt_hash']==wanted:return
        except Exception:pass
        time.sleep(1)
    raise RuntimeError('Application restart failed')

def benchmark(split,output):
    with (ROOT/f'logs/{Path(output).stem}-benchmark.log').open('a') as log:
        subprocess.run([PYTHON,'benchmark.py','--split',split,'--output',output,'--timeout','60','--repetitions','3'],stdout=log,stderr=subprocess.STDOUT,check=True)

# Preserve a previously frozen decision when resuming a completed/interrupted experiment.
if (ROOT/'results/final_prompt.json').exists():
    frozen=json.loads((ROOT/'results/final_prompt.json').read_text())
    assert hashlib.sha256((ROOT/frozen['prompt']).read_bytes()).hexdigest()==frozen['sha256']
    restart_application(frozen['prompt'])
    if not frozen['held_out_reused']:benchmark('held_out','results/final_held_out.jsonl')
    (ROOT/'results/processes.json').write_text(json.dumps({n:{'pid':int((ROOT/f'logs/{n}.pid').read_text()),'url':'http://127.0.0.1:'+str(port)} for n,port in [('inference',8081),('application',8082)]},indent=2))
    print('Resumed frozen experiment:',frozen['prompt'],flush=True)
    raise SystemExit(0)

# Wait only for the benchmark process previously started for this experiment.
if (ROOT/'logs/benchmark.pid').exists():
    pid=int((ROOT/'logs/benchmark.pid').read_text())
    while psutil.pid_exists(pid):
        proc=psutil.Process(pid)
        if proc.status()==psutil.STATUS_ZOMBIE:break
        assert 'benchmark.py' in proc.cmdline(), 'Benchmark PID identity mismatch'
        time.sleep(5)
# Resume baseline if it exited before all samples were persisted.
if len([r for r in records(ROOT/'results/baseline.jsonl') if not r['warmup']])!=150:
    benchmark('all','results/baseline.jsonl')
baseline=development_summary(ROOT/'results/baseline.jsonl')
(ROOT/'results/baseline_development_review.json').write_text(json.dumps(baseline,indent=2))
print('Baseline development summary:',{k:v for k,v in baseline.items() if k!='failures'},flush=True)
for name in ['token_budget.json','verification.json','runtime_props.json']:
    (ROOT/f'results/baseline_{name}').write_bytes((ROOT/f'results/{name}').read_bytes())
restart_application('prompts/v2.md')
# Budget-check the revised prompt using the same embedded template, without classifying cases.
from contract import ClassifyRequest, TOOLS
prompt=(ROOT/'prompts/v2.md').read_text()
budgets=[]
with httpx.Client(base_url='http://127.0.0.1:8081',timeout=30) as client:
    for c in json.loads((ROOT/'data/cases.json').read_text()):
        request=ClassifyRequest.model_validate({k:c[k] for k in ['text','reference_time','timezone']})
        messages=[{'role':'system','content':prompt+'\nTOOL REGISTRY (JSON):\n'+json.dumps(TOOLS,separators=(',',':'))},{'role':'user','content':json.dumps(request.model_dump(mode='json'),separators=(',',':'))}]
        formatted=client.post('/apply-template',json={'messages':messages,'add_generation_prompt':True});formatted.raise_for_status()
        tokenized=client.post('/tokenize',json={'content':formatted.json()['prompt'],'add_special':False});tokenized.raise_for_status()
        budgets.append({'case_id':c['id'],'prompt_tokens':len(tokenized.json()['tokens']),'output_allowance':384,'total':len(tokenized.json()['tokens'])+384})
assert max(b['total'] for b in budgets)<=4096
(ROOT/'results/v2_token_budget.json').write_text(json.dumps({'context':4096,'max_total':max(b['total'] for b in budgets),'cases':budgets},indent=2))
benchmark('development','results/v2_development.jsonl')
v2=development_summary(ROOT/'results/v2_development.jsonl')
(ROOT/'results/v2_development_review.json').write_text(json.dumps(v2,indent=2))
print('V2 development summary:',{k:v for k,v in v2.items() if k!='failures'},flush=True)
def score(summary):return (summary['full_success'],summary['route_correct'],summary['valid_responses'])
chosen='prompts/v2.md' if score(v2)>score(baseline) else 'prompts/v1.md'
final={'prompt':chosen,'sha256':hashlib.sha256((ROOT/chosen).read_bytes()).hexdigest(),'frozen_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'selection_rule':'max development full-success count, then route accuracy, then valid-response count; ties keep baseline','held_out_reused':chosen=='prompts/v1.md','held_out_exposure':'No held-out outcome summaries or examples were inspected to guide v2 or selection; stored baseline held-out data is opened for reporting only after this freeze.'}
(ROOT/'results/final_prompt.json').write_text(json.dumps(final,indent=2))
(ROOT/'results/revision_history.json').write_text(json.dumps({'v1':{k:v for k,v in baseline.items() if k!='failures'},'v2':{k:v for k,v in v2.items() if k!='failures'},'changes':['Classify only the text field, not context lists','Exact JSON examples for four routes, using development cases only','Explicit null questions and no confirmation chatter for local requests'],'decision':final,'prompt_revisions':1},indent=2))
if chosen=='prompts/v2.md':
    benchmark('held_out','results/final_held_out.jsonl')
else:restart_application(chosen)
(ROOT/'results/processes.json').write_text(json.dumps({n:{'pid':int((ROOT/f'logs/{n}.pid').read_text()),'url':'http://127.0.0.1:'+str(port)} for n,port in [('inference',8081),('application',8082)]},indent=2))
print('Experiment complete. Final prompt:',chosen,flush=True)
