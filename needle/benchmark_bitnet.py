"""Owned CPU BitNet server, serial development-only calls extraction, no actions."""
import argparse
import hashlib
import json
import os
import platform
import random
import socket
import subprocess
import time
from pathlib import Path
import httpx
import psutil
from benchmark import ROOT, append, digest
from benchmark_needle import export
from bitnet_adapter import completion_text, messages, payload, score, translate

MODEL = ROOT / 'models/BitNet-b1.58-2B-4T-I2_S.gguf'
BINARY = ROOT / 'vendor/bitnet/build/bin/llama-server'
MODEL_SHA256 = '4221b252fdd5fd25e15847adfeb5ee88886506ba50b8a34548374492884c2162'


def observations(pid):
    try:
        proc = psutil.Process(pid)
        status = Path(f'/proc/{pid}/status').read_text()
        hwm = next(int(line.split()[1]) for line in status.splitlines() if line.startswith('VmHWM:'))
        return {'server_rss_bytes':proc.memory_info().rss, 'server_high_water_rss_kib':hwm,
                'server_cpu_seconds':sum(proc.cpu_times()[:2]),
                'available_ram_bytes':psutil.virtual_memory().available}
    except (OSError, psutil.Error, StopIteration) as exc:
        return {'error':type(exc).__name__ + ': ' + str(exc)}


def idle(client, url):
    slots = client.get(url + '/slots', timeout=5).raise_for_status().json()
    if not isinstance(slots, list) or not slots or any(s.get('is_processing', True) for s in slots):
        raise RuntimeError('Cannot prove native inference idle')


def measure(client, url, case):
    raw_response = None
    raw_output = None
    outcome = {'state':'inference_error', 'result':None}
    error = None
    status = None
    start = time.monotonic()
    try:
        response = client.post(url + '/v1/chat/completions', json=payload(case))
        status = response.status_code
        raw_response = response.json()
        response.raise_for_status()
        # Preserve even truncated or otherwise incomplete generated text.
        raw_output = raw_response['choices'][0]['message']['content']
        completion_text(raw_response)
    except Exception as exc:
        error = type(exc).__name__ + ': ' + str(exc)
    else:
        try:
            outcome = translate(raw_output)
        except Exception as exc:
            outcome = {'state':'validation_error', 'result':None}
            error = type(exc).__name__ + ': ' + str(exc)
    return {'raw_response':raw_response, 'raw_output':raw_output, 'http_status':status,
            'state':outcome['state'], 'validated_output':outcome['result'],
            'error':error, 'latency_seconds':time.monotonic() - start}, outcome


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', default='results/bitnet_development.jsonl')
    parser.add_argument('--port', type=int, default=8084)
    parser.add_argument('--smoke', action='store_true')
    args = parser.parse_args()
    output = ROOT / args.output
    manifest = output.with_suffix('.manifest.json')
    log = ROOT / 'logs' / (output.stem + '_server.log')
    if not output.name.startswith('bitnet_') or output.suffix != '.jsonl':
        parser.error('Use a fresh bitnet_*.jsonl filename')
    if any(p.exists() for p in [output, manifest, output.with_suffix('.csv'), log]):
        raise FileExistsError('Refusing existing artifacts; no retries or mixed runs')
    freeze = json.loads((ROOT / 'data/freeze.json').read_text())
    for path, expected in freeze['sha256'].items():
        if digest(ROOT / path) != expected:
            raise RuntimeError('Frozen data modified: ' + path)
    if digest(MODEL) != MODEL_SHA256:
        raise RuntimeError('Wrong model artifact')
    cases = [c for c in json.loads((ROOT / 'data/cases.json').read_text()) if c['split'] == 'development']
    with socket.socket() as sock:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind(('127.0.0.1', args.port))
    command = [str(BINARY), '-m', str(MODEL), '--host', '127.0.0.1', '--port', str(args.port),
               '-ngl', '0', '-c', '4096', '-t', '2', '-tb', '4', '-np', '1', '--slots',
               '--no-warmup', '--offline', '--no-webui',
               '--chat-template-file', str(ROOT / 'prompts/bitnet_chat_template.jinja'),
               '--override-kv', 'tokenizer.ggml.pre=str:llama-bpe',
               '--override-kv', 'tokenizer.ggml.eos_token_id=int:128009']
    env = os.environ.copy()
    env['LD_LIBRARY_PATH'] = str(ROOT / 'vendor/llvm18/usr/lib/llvm-18/lib') + ':' + env.get('LD_LIBRARY_PATH', '')
    output.parent.mkdir(parents=True, exist_ok=True)
    log.parent.mkdir(parents=True, exist_ok=True)
    url = f'http://127.0.0.1:{args.port}'
    start = time.monotonic()
    with log.open('w') as logfile:
        server = subprocess.Popen(command, stdout=logfile, stderr=subprocess.STDOUT, env=env, cwd=ROOT)
        try:
            with httpx.Client(timeout=180) as client:
                deadline = time.monotonic() + 120
                while True:
                    if server.poll() is not None:
                        raise RuntimeError('BitNet server exited; inspect ' + str(log))
                    try:
                        if client.get(url + '/health', timeout=2).status_code == 200:
                            break
                    except httpx.HTTPError:
                        pass
                    if time.monotonic() >= deadline:
                        raise TimeoutError('BitNet startup timed out')
                    time.sleep(.25)
                load_seconds = time.monotonic() - start
                props = client.get(url + '/props').raise_for_status().json()
                template = json.loads((ROOT / 'results/bitnet_tokenizer_config.json').read_text())['chat_template']
                if props.get('chat_template') != template:
                    raise RuntimeError('Runtime chat template differs from official tokenizer template')
                # Compare rendering and token IDs against the official tokenizer, before inference.
                from tokenizers import Tokenizer
                tokenizer = Tokenizer.from_file(str(ROOT / 'vendor/bitnet-tokenizer.json'))
                expected_prompt = ''.join(m['role'].capitalize() + ': ' + m['content'].strip() + '<|eot_id|>'
                                          for m in messages(cases[0])) + 'Assistant: '
                rendered = client.post(url + '/apply-template', json={'messages':messages(cases[0])}).raise_for_status().json()['prompt']
                if rendered != expected_prompt:
                    raise RuntimeError('Runtime prompt rendering differs from official template')
                probes = [rendered, 'Numbers 12345; punctuation: foo_bar.\n\nWhitespace  test', "I'm checking café and 22 Celsius."]
                token_counts = []
                for text in probes:
                    actual = client.post(url + '/tokenize', json={'content':text, 'add_special':True, 'parse_special':True}).raise_for_status().json()['tokens']
                    expected = tokenizer.encode(text, add_special_tokens=True).ids
                    if actual != expected:
                        raise RuntimeError('Runtime tokenization differs from official tokenizer')
                    token_counts.append(len(actual))
                sources = ['benchmark_bitnet.py', 'bitnet_adapter.py', 'benchmark_needle.py', 'needle_adapter.py',
                           'contract.py', 'evaluation.py', 'prompts/bitnet_extraction.md',
                           'prompts/bitnet_chat_template.jinja', 'results/bitnet_protocol.md', 'requirements-bitnet.lock']
                artifacts = [MODEL, BINARY, *(p for p in BINARY.parent.glob('*.so*') if not p.is_symlink())]
                config = {
                    'model':'microsoft/BitNet-b1.58-2B-4T-gguf',
                    'model_revision':'a1f2f1c765812aa8af3f6eda4a313707064bba15',
                    'runtime_commit':'0b341e582afbf9e1011f24744b554c96a3477eb5',
                    'llama_source_commit':'390c307752ab78fd8189f359d6954c9ba1be74af',
                    'build':json.loads((ROOT / 'results/bitnet_build.json').read_text()),
                    'platform':platform.platform(), 'command':command, 'startup_seconds':load_seconds,
                    'runtime_props':props, 'sample_payload':payload(cases[0]),
                    'tokenizer_verification':{'rendering_matches':True, 'token_ids_match':True,
                                              'probe_token_counts':token_counts,
                                              'official_tokenizer_sha256':digest(ROOT / 'vendor/bitnet-tokenizer.json')},
                    'metadata_overrides':{'tokenizer.ggml.pre':'llama-bpe', 'tokenizer.ggml.eos_token_id':128009},
                    'freeze':freeze, 'dry_run':True, 'split':'development', 'smoke_only':args.smoke,
                    'case_ids':[c['id'] for c in cases] if not args.smoke else [],
                    'seed':20261014, 'repetitions':3 if not args.smoke else 0,
                    'source_sha256':{p:digest(ROOT / p) for p in sources},
                    'artifacts':{str(p.relative_to(ROOT)):{'sha256':digest(p), 'bytes':p.stat().st_size} for p in artifacts},
                    'confidence':None, 'grounding_gate':'not provided by BitNet',
                    'four_route_accuracy':'not applicable',
                    'timing':'HTTP native completion + Python validation; failures included; warm-up excluded',
                    'cache_policy':'fresh system/user conversation; shared prefix cache enabled',
                    'resolved_dependencies':subprocess.check_output([str(ROOT / '.venv-bitnet/bin/python'), '-m', 'pip', 'freeze'], text=True).splitlines()
                }
                run_id = hashlib.sha256(json.dumps(config, sort_keys=True).encode()).hexdigest()
                manifest.write_text(json.dumps({'run_id':run_id, **config}, indent=2))
                order = [(c, rep) for rep in range(3) for c in cases]
                random.Random(20261014).shuffle(order)
                warmup = {**cases[0], 'id':'smoke' if args.smoke else 'warmup', 'text':'Turn off the study lights.'}
                for case, rep in [(warmup, -1)] + ([] if args.smoke else order):
                    idle(client, url)
                    before = observations(server.pid)
                    result, outcome = measure(client, url, case)
                    try:
                        parsed = json.loads(result['raw_output']) if result['raw_output'] else None
                    except (ValueError, TypeError):
                        parsed = None
                    record = {
                        'run_id':run_id, 'case_id':case['id'], 'split':'development', 'repetition':rep,
                        'warmup':rep == -1, 'text':case['text'],
                        'expected_route':case['expected']['route'] if rep != -1 else None,
                        'expected_calls':case['expected']['calls'] if rep != -1 else None,
                        **result, 'confidence':None,
                        'raw_proposal':bool(parsed.get('calls')) if isinstance(parsed, dict) else False,
                        'observations':{'before':before, 'after':observations(server.pid)},
                        **(score(case, outcome) if rep != -1 else {
                            'exact_local_extraction':None, 'local_tool_correct':None,
                            'local_required_arguments_correct':None, 'unwanted_accepted_proposal':None})
                    }
                    append(output, record)
                    export(output)
                    print(f'Saved {case["id"]} repetition {rep}: {outcome["state"]}', flush=True)
                    if outcome['state'] == 'inference_error':
                        raise RuntimeError('Inference failed; record saved, stopping without retry')
        finally:
            if server.poll() is None:
                server.terminate()
                try:
                    server.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait()


if __name__ == '__main__':
    main()
