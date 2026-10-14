"""Sequential, durable and resumable HTTP measurement. Stops if drain is uncertain."""
import argparse
import csv
import hashlib
import json
import os
import random
import time
from pathlib import Path
import httpx
import psutil
from evaluation import evaluate

ROOT=Path(__file__).resolve().parent

def digest(path): return hashlib.sha256(path.read_bytes()).hexdigest()
def append(path,record):
    with path.open('a') as f:
        f.write(json.dumps(record,ensure_ascii=False)+'\n'); f.flush(); os.fsync(f.fileno())

def observations():
    out={'available_ram_bytes':psutil.virtual_memory().available,'system_cpu_percent':psutil.cpu_percent()}
    for name in ['inference','application']:
        try:
            proc=psutil.Process(int((ROOT/f'logs/{name}.pid').read_text()))
            out[name]={'rss_bytes':proc.memory_info().rss,'cpu_seconds':sum(proc.cpu_times()[:2])}
        except (OSError,ValueError,psutil.Error): pass
    return out

def drain(client,url):
    # Application lock ensures no overlapping inference. Both app and llama slot must be idle.
    deadline=time.monotonic()+240
    while time.monotonic()<deadline:
        try:
            health=client.get(url+'/health',timeout=5).json()
            slots=client.get(health['inference_url']+'/slots',timeout=5).json()
            if not health['busy'] and isinstance(slots,list) and all(not s.get('is_processing',True) for s in slots): return
        except Exception: pass
        time.sleep(1)
    raise RuntimeError('Cannot prove inference idle; stopping to prevent timeout overlap')

def export(path):
    records=[json.loads(line) for line in path.read_text().splitlines() if line.strip()]
    fields=['run_id','case_id','split','repetition','warmup','expected_route','predicted_route','http_status','error','latency_seconds','route_correct','tool_correct','call_count_correct','arguments_correct','required_arguments_correct','question_correct','full_success','review_required','raw_output','validated_output','runtime','observations','expected_calls']
    with path.with_suffix('.csv').open('w',newline='') as f:
        writer=csv.DictWriter(f,fieldnames=fields,extrasaction='ignore');writer.writeheader()
        for r in records:
            writer.writerow({k:json.dumps(v,ensure_ascii=False) if isinstance(v,(dict,list)) else v for k,v in r.items()})

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--url',default='http://127.0.0.1:8082')
    parser.add_argument('--timeout',type=float,default=60)
    parser.add_argument('--split',choices=['all','development','held_out'],default='all')
    parser.add_argument('--output',default='results/baseline.jsonl')
    parser.add_argument('--seed',type=int,default=20261014)
    parser.add_argument('--repetitions',type=int,default=3)
    args=parser.parse_args()
    freeze=json.loads((ROOT/'data/freeze.json').read_text())
    for path,expected in freeze['sha256'].items():
        if digest(ROOT/path)!=expected: raise RuntimeError('Frozen data modified: '+path)
    cases=json.loads((ROOT/'data/cases.json').read_text())
    selected=[c for c in cases if args.split=='all' or c['split']==args.split]
    output=ROOT/args.output
    with httpx.Client(timeout=args.timeout) as client:
        health=client.get(args.url+'/health').json()
        if health['status']!='ok': raise RuntimeError('Inference not ready')
        config={'prompt_hash':health['prompt_hash'],'freeze':freeze,'timeout':args.timeout,'seed':args.seed,'repetitions':args.repetitions,'split':args.split,'runtime_config_sha256':digest(ROOT/'results/config.json'),'server_sha256':digest(ROOT/'server.py'),'contract_sha256':digest(ROOT/'contract.py'),'evaluator_sha256':digest(ROOT/'evaluation.py')}
        run_id=hashlib.sha256(json.dumps(config,sort_keys=True).encode()).hexdigest()
        (ROOT/f'results/run-{run_id[:12]}.json').write_text(json.dumps(config,indent=2))
        done=set()
        if output.exists():
            for line in output.read_text().splitlines():
                r=json.loads(line);done.add((r['run_id'],r['case_id'],r['repetition']))
        order=[(c,rep) for rep in range(args.repetitions) for c in selected]
        random.Random(args.seed).shuffle(order)
        warmup={**selected[0],'id':'warmup','text':'Turn off the study lights.'}
        samples=[(warmup,-1)]+order
        for c,rep in samples:
            key=(run_id,c['id'],rep)
            if key in done: continue
            drain(client,args.url)
            before=observations();start=time.monotonic();status=None;error=None;body={}
            try:
                response=client.post(args.url+'/classify',json={k:c[k] for k in ['text','reference_time','timezone']})
                status=response.status_code
                body=response.json()
                error=body.get('error')
            except httpx.TimeoutException as e: error='timeout: '+str(e)
            except Exception as e: error=type(e).__name__+': '+str(e)
            latency=time.monotonic()-start
            record={'run_id':run_id,'case_id':c['id'],'split':c['split'],'repetition':rep,'warmup':rep==-1,'expected_route':c['expected']['route'],'expected_calls':c['expected']['calls'],'http_status':status,'error':error,'latency_seconds':latency,'raw_output':body.get('raw_output'),'validated_output':body.get('result'),'runtime':body.get('runtime',{}),'observations':{'before':before,'after':observations()},'text':c['text'],**evaluate(c,body,status)}
            append(output,record);export(output)
            # Print progress only, never held-out outcomes during refinement decisions.
            print(f'{sum(1 for _ in output.open())}/{len(samples)} saved {c["id"]} repetition {rep}',flush=True)
            if status is None or status>=500: drain(client,args.url)
    export(output)

if __name__=='__main__': main()
