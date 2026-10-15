"""Serial development-only Needle SDK benchmark; never executes tools."""
import argparse
import csv
import hashlib
import json
import os
import platform
import random
import resource
import subprocess
import sys
import time
from collections import Counter
from pathlib import Path
import psutil
from benchmark import ROOT, append, digest
from contract import TOOLS
from needle_adapter import infer, score, system_facts, translate


def export(path):
    rows = [json.loads(line) for line in path.read_text().splitlines()]
    with path.with_suffix('.csv').open('w', newline='') as f:
        writer = csv.DictWriter(f, fieldnames=list(rows[0]))
        writer.writeheader()
        for row in rows:
            writer.writerow({k:json.dumps(v, ensure_ascii=False) if isinstance(v, (dict, list)) else v for k,v in row.items()})


def observe():
    return {'rss_bytes':psutil.Process().memory_info().rss,
            'process_high_water_rss_kib':resource.getrusage(resource.RUSAGE_SELF).ru_maxrss,
            'available_ram_bytes':psutil.virtual_memory().available}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', default='results/needle_development.jsonl')
    args = parser.parse_args()
    output = ROOT / args.output
    if not output.name.startswith('needle_') or output.suffix != '.jsonl':
        parser.error('Use a new needle_*.jsonl output path')
    manifest = output.with_suffix('.manifest.json')
    if any(p.exists() for p in [output, manifest, output.with_suffix('.csv')]):
        raise FileExistsError('Use fresh output paths; samples are never silently retried')
    output.parent.mkdir(parents=True, exist_ok=True)
    freeze = json.loads((ROOT / 'data/freeze.json').read_text())
    for path, expected in freeze['sha256'].items():
        if digest(ROOT / path) != expected:
            raise RuntimeError('Frozen data modified: ' + path)
    cases = [c for c in json.loads((ROOT / 'data/cases.json').read_text()) if c['split'] == 'development']
    facts = {system_facts(c) for c in cases}
    if len(facts) != 1:
        raise ValueError('This run requires one common factual context')
    system = facts.pop()
    # Both flags must precede import and native construction.
    os.environ['NEEDLE_TELEMETRY'] = '0'
    os.environ['DO_NOT_TRACK'] = '1'
    start = time.monotonic()
    import needle
    import_seconds = time.monotonic() - start
    start = time.monotonic()
    agent = needle.Needle(tools=TOOLS, system=system, auto_date=False, generation=3)
    load_seconds = time.monotonic() - start
    # Pinned SDK private accessors identify the actual artifacts, including overrides.
    artifacts = [Path(needle._library_path(3)), Path(needle._base_weights_path(3))]
    dependencies = subprocess.check_output([sys.executable, '-m', 'pip', 'freeze'], text=True)
    sources = ['needle_adapter.py', 'benchmark_needle.py', 'contract.py', 'evaluation.py',
               'results/needle_protocol.md', 'data/cases.json', 'tools.json', 'mock_context.json']
    config = {
        'package':needle.__version__, 'generation':3, 'platform':platform.platform(),
        'python':sys.version, 'processor':platform.processor(), 'cpu_count':os.cpu_count(),
        'system':system, 'auto_date':False, 'max_new_tokens':512, 'seed':20261014,
        'repetitions':3, 'split':'development', 'case_ids':[c['id'] for c in cases],
        'dry_run':True, 'additional_confidence_threshold':None, 'four_route_accuracy':'not applicable',
        'retrieval':{'catalog_size':len(TOOLS), 'documented_top_k':5, 'selected_tool_names':'not exposed by SDK'},
        'freeze':freeze, 'source_sha256':{p:digest(ROOT / p) for p in sources},
        'sdk_sha256':digest(Path(needle.__file__)), 'resolved_dependencies':dependencies.splitlines(),
        'artifacts':{str(p):{'sha256':digest(p), 'bytes':p.stat().st_size} for p in artifacts},
        'import_seconds':import_seconds, 'constructor_seconds':load_seconds,
        'timing':'SDK reset + complete + validation wall time; not HTTP; warm-up excluded',
        'telemetry':{'NEEDLE_TELEMETRY':'0', 'DO_NOT_TRACK':'1'}
    }
    run_id = hashlib.sha256(json.dumps(config, sort_keys=True).encode()).hexdigest()
    manifest.write_text(json.dumps({'run_id':run_id, **config}, indent=2))
    order = [(case, rep) for rep in range(3) for case in cases]
    random.Random(20261014).shuffle(order)
    warmup = {**cases[0], 'id':'warmup', 'text':'Turn off the study lights.'}
    for case, rep in [(warmup, -1)] + order:
        raw = None
        outcome = {'state':'inference_error', 'result':None}
        error = None
        before = observe()
        start = time.monotonic()
        try:
            raw = infer(agent, case['text'])
        except Exception as exc:
            error = type(exc).__name__ + ': ' + str(exc)
        else:
            try:
                outcome = translate(raw)
            except Exception as exc:
                outcome = {'state':'validation_error', 'result':None}
                error = type(exc).__name__ + ': ' + str(exc)
        latency = time.monotonic() - start
        record = {
            'run_id':run_id, 'case_id':case['id'], 'split':'development', 'repetition':rep,
            'warmup':rep == -1, 'text':case['text'], 'expected_route':case['expected']['route'] if rep != -1 else None,
            'expected_calls':case['expected']['calls'] if rep != -1 else None,
            'raw_response':raw, 'confidence':raw.get('confidence') if isinstance(raw, dict) else None,
            'raw_proposal':bool(raw.get('function_calls')) if isinstance(raw, dict) else False,
            'state':outcome['state'], 'validated_output':outcome['result'], 'error':error,
            'latency_seconds':latency, 'observations':{'before':before, 'after':observe()},
            **(score(case, outcome) if rep != -1 else {
                'exact_local_extraction':None, 'local_tool_correct':None,
                'local_required_arguments_correct':None, 'unwanted_accepted_proposal':None})
        }
        append(output, record)
        export(output)
        print(f'Saved {case["id"]} repetition {rep}: {outcome["state"]}', flush=True)
    measured = [json.loads(line) for line in output.read_text().splitlines() if not json.loads(line)['warmup']]
    print(dict(Counter(r['state'] for r in measured)))


if __name__ == '__main__':
    main()
