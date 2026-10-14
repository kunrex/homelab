"""Historical extraction diagnostic; sequential, durable, frozen and resumable."""
import argparse
from collections import Counter
import csv
import hashlib
import json
import math
import random
import statistics
import time
import httpx
import psutil
from benchmark import ROOT, append, digest, drain
from evaluation import evaluate

PRIMARY_IDS = [f'local-{i:02}' for i in list(range(1, 7)) + list(range(9, 24))]
SECONDARY = {'local-07':'compound', 'local-08':'negation', 'local-24':'typos', 'local-25':'distractor_compound'}
CONTROL = {
    'id':'control-light', 'split':'control', 'text':'Turn off the study lights.',
    'reference_time':'2026-10-14T15:00:00Z', 'timezone':'Europe/London',
    'expected':{'route':'local', 'calls':[{'name':'light_power','arguments':{'room':'study','power':'off'}}],
                'variants':[], 'question_terms':[]}
}

def observations():
    out = {'available_ram_bytes':psutil.virtual_memory().available, 'system_cpu_percent':psutil.cpu_percent()}
    for name in ['inference', 'application']:
        try:
            proc = psutil.Process(int((ROOT / f'logs/extraction_{name}.pid').read_text()))
            out[name] = {'rss_bytes':proc.memory_info().rss, 'cpu_seconds':sum(proc.cpu_times()[:2])}
        except (OSError, ValueError, psutil.Error):
            pass
    return out

def score(case, body, status):
    # Frozen evaluator adapter; discard every route/question metric.
    result = body.get('result')
    adapted = {**body, 'result':{'route':'local', **result} if result else None}
    old = evaluate(case, adapted, status)
    out = {k:old[k] for k in ['tool_correct','call_count_correct','arguments_correct','required_arguments_correct']}
    out['extraction_success'] = old['full_success']
    actual = Counter(c['name'] for c in result['calls']) if status == 200 and result and not body.get('error') else None
    expected = Counter(c['name'] for c in case['expected']['calls'])
    out['extra_actions'] = list((actual - expected).elements()) if actual is not None else None
    out['missing_actions'] = list((expected - actual).elements()) if actual is not None else None
    return out

def stratum(case):
    return SECONDARY.get(case['id'], 'control' if case['split'] == 'control' else 'primary_simple')

def export(output):
    rows = [json.loads(line) for line in output.read_text().splitlines()]
    with output.with_suffix('.csv').open('w', newline='') as f:
        writer = csv.DictWriter(f, fieldnames=list(rows[0]))
        writer.writeheader()
        for row in rows:
            writer.writerow({k:json.dumps(v, ensure_ascii=False) if isinstance(v, (dict, list)) else v for k,v in row.items()})
    summary = {'interpretation':'Historical diagnostic, not unseen evaluation. Repetitions are correlated; warm-up excluded.', 'strata':{}}
    for name in sorted({r['stratum'] for r in rows if not r['warmup']}):
        samples = [r for r in rows if not r['warmup'] and r['stratum'] == name]
        latencies = sorted(r['latency_seconds'] for r in samples)
        summary['strata'][name] = {
            'trials':len(samples),
            **{k:sum(bool(r[k]) for r in samples) for k in ['tool_correct','call_count_correct','arguments_correct','required_arguments_correct','extraction_success']},
            'failures':sum(r['http_status'] != 200 for r in samples),
            'http_p50_seconds':statistics.median(latencies),
            'http_p95_seconds':latencies[max(0, math.ceil(.95 * len(latencies))-1)]
        }
    output.with_suffix('.summary.json').write_text(json.dumps(summary, indent=2))
    return summary

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--url', default='http://127.0.0.1:8083')
    parser.add_argument('--mode', choices=['control','primary','secondary'], default='control')
    parser.add_argument('--timeout', type=float, default=60)
    parser.add_argument('--repetitions', type=int, default=3)
    parser.add_argument('--seed', type=int, default=20261014)
    parser.add_argument('--output')
    args = parser.parse_args()
    if args.repetitions < 1:
        parser.error('repetitions must be positive')
    freeze = json.loads((ROOT / 'data/freeze.json').read_text())
    for path, expected in freeze['sha256'].items():
        if digest(ROOT / path) != expected:
            raise RuntimeError('Frozen data modified: ' + path)
    cases = json.loads((ROOT / 'data/cases.json').read_text())
    selected = [CONTROL] if args.mode == 'control' else [c for c in cases if c['id'] in (PRIMARY_IDS if args.mode == 'primary' else SECONDARY)]
    output = ROOT / (args.output or f'results/extraction_{args.mode}.jsonl')
    if not output.name.startswith('extraction_'):
        raise ValueError('Use an extraction_* output filename, never baseline artifacts')
    output.parent.mkdir(parents=True, exist_ok=True)
    with httpx.Client(timeout=args.timeout) as client:
        health = client.get(args.url + '/health').json()
        if health['status'] != 'ok' or health['catalog'] != ('light_power' if args.mode == 'control' else 'full'):
            raise RuntimeError('Inference not ready or wrong catalog for mode')
        paths = ['extraction_server.py', 'benchmark_extraction.py', 'prompts/tool_extraction.md', 'contract.py',
                 'evaluation.py', 'benchmark.py', 'results/config.json', 'models/LFM2.5-1.2B-Instruct-Q4_K_M.gguf',
                 'vendor/llama.cpp/build/bin/llama-server']
        config = {'mode':args.mode, 'case_ids':[c['id'] for c in selected], 'freeze':freeze,
                  'prompt_hash':health['prompt_hash'], 'catalog':health['catalog'], 'timeout':args.timeout,
                  'seed':args.seed, 'repetitions':args.repetitions, 'sha256':{p:digest(ROOT / p) for p in paths}}
        # Capture runtime settings/template independently of archived baseline properties.
        props = client.get(health['inference_url'] + '/props')
        props.raise_for_status()
        config['runtime_props'] = props.json()
        run_id = hashlib.sha256(json.dumps(config, sort_keys=True).encode()).hexdigest()
        done = set()
        if output.exists():
            for line in output.read_text().splitlines():
                r = json.loads(line)
                if r['run_id'] != run_id:
                    raise RuntimeError('Output belongs to different settings; use a new extraction_* filename')
                done.add((r['case_id'], r['repetition']))
        output.with_suffix('.manifest.json').write_text(json.dumps(config, indent=2))
        order = [(c, rep) for rep in range(args.repetitions) for c in selected]
        random.Random(args.seed).shuffle(order)
        for case, rep in [(CONTROL, -1)] + order:
            if (case['id'], rep) in done:
                continue
            drain(client, args.url)
            before = observations()
            start = time.monotonic()
            status, error, body = None, None, {}
            try:
                response = client.post(args.url + '/extract', json={k:case[k] for k in ['text','reference_time','timezone']})
                status = response.status_code
                body = response.json()
                error = body.get('error')
            except Exception as e:
                error = type(e).__name__ + ': ' + str(e)
            row = {'run_id':run_id, 'case_id':case['id'], 'split':case['split'], 'stratum':stratum(case),
                   'repetition':rep, 'warmup':rep == -1, 'text':case['text'], 'expected_calls':case['expected']['calls'],
                   'http_status':status, 'error':error, 'error_kind':body.get('error_kind'),
                   'latency_seconds':time.monotonic()-start, 'raw_output':body.get('raw_output'),
                   'validated_output':body.get('result'), 'runtime':body.get('runtime', {}),
                   'observations':{'before':before, 'after':observations()}, **score(case, body, status)}
            append(output, row)
            export(output)
            print(f"Saved {case['id']} repetition {rep}", flush=True)
            if status is None or status >= 500:
                drain(client, args.url)
    print(json.dumps(export(output), indent=2))

if __name__ == '__main__':
    main()
