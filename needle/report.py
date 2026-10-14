"""Build measured report after final prompt selection. Never used for prompt tuning."""
import collections
import json
import math
import statistics
from pathlib import Path
from evaluation import canonical_calls

ROOT=Path(__file__).resolve().parent
baseline_rows=[json.loads(line) for line in (ROOT/'results/baseline.jsonl').read_text().splitlines()]
final=json.loads((ROOT/'results/final_prompt.json').read_text())
revisions=json.loads((ROOT/'results/revision_history.json').read_text())
if final['held_out_reused']:
    rows=baseline_rows
else:
    rows=[json.loads(line) for path in ['v2_development.jsonl','final_held_out.jsonl'] for line in (ROOT/'results'/path).read_text().splitlines()]
measured=[r for r in rows if not r['warmup']]
assert len(measured)==150, 'Final evaluation is incomplete'
config=json.loads((ROOT/'results/config.json').read_text())
runtime_version='; '.join(config.get('runtime_version','').splitlines())

def percentage(n,d): return f'{n}/{d} ({100*n/d:.1f}%)' if d else 'n/a'
def quantile(values,p):
    values=sorted(values)
    return values[max(0,math.ceil(len(values)*p)-1)]

def metrics(data):
    local=[r for r in data if r['expected_route']=='local']
    escalate=[r for r in data if r['expected_route']=='escalate']
    clarify=[r for r in data if r['expected_route']=='clarify']
    lat=[r['latency_seconds'] for r in data]
    lines=[]
    for label,n,d in [
        ('Route accuracy',sum(r['route_correct'] for r in data),len(data)),
        ('Local tool names and count accuracy',sum(r['tool_correct'] for r in local),len(local)),
        ('Local required-argument accuracy',sum(r['required_arguments_correct'] for r in local),len(local)),
        ('Local argument accuracy (all selected arguments, with defaults)',sum(r['arguments_correct'] for r in local),len(local)),
        ('Full-request success',sum(r['full_success'] for r in data),len(data)),
        ('Correct escalation',sum(r['route_correct'] for r in escalate),len(escalate)),
        ('Complex requests accepted locally',sum(r['predicted_route']=='local' for r in escalate),len(escalate)),
        ('Simple/local requests unnecessarily escalated',sum(r['predicted_route']=='escalate' for r in local),len(local)),
        ('Clarification route accuracy',sum(r['route_correct'] for r in clarify),len(clarify)),
        ('Clarification including lexical question check',sum(r['full_success'] for r in clarify),len(clarify)),
        ('Invalid-output rate',sum(r['http_status']==422 for r in data),len(data)),
        ('Timeout rate',sum(str(r['error']).startswith('timeout:') for r in data),len(data)),
        ('HTTP error rate (includes validation errors)',sum(r['http_status'] is not None and r['http_status']>=400 for r in data),len(data)),
        ('Any failed request',sum(not r['full_success'] for r in data),len(data)),
    ]:lines.append(f'- {label}: {percentage(n,d)}')
    lines.append(f'- Warm end-to-end latency, including failures: p50 {quantile(lat,.5):.3f}s; p95 {quantile(lat,.95):.3f}s; max {max(lat):.3f}s.')
    good=[r['latency_seconds'] for r in data if r['http_status']==200]
    if good: lines.append(f'- Valid-response latency: p50 {quantile(good,.5):.3f}s; p95 {quantile(good,.95):.3f}s; max {max(good):.3f}s.')
    bycase=collections.defaultdict(list)
    for r in data:bycase[r['case_id']].append(r)
    stable_routes=0;stable_calls=0;stable_raw=0
    for group in bycase.values():
        stable_routes+=len({r['predicted_route'] for r in group})==1
        values=[]
        for r in group:
            out=r['validated_output']
            values.append(json.dumps({'route':out['route'],'calls':canonical_calls(out['calls']),'question':out['question']} if out else {'error':r['error']},sort_keys=True))
        stable_calls+=len(set(values))==1
        stable_raw+=len({r['raw_output'] for r in group})==1
    lines.append(f'- Repetition stability: routes {percentage(stable_routes,len(bycase))}; normalized route/calls/question {percentage(stable_calls,len(bycase))}; exact raw output {percentage(stable_raw,len(bycase))}. Stability is not accuracy; repeated errors can be stable.')
    routes=['local','escalate','clarify','unsupported','error']
    lines+=['','Confusion matrix (rows expected; columns predicted):','', '| Expected | '+' | '.join(routes)+' |','|---|'+'---:|'*len(routes)]
    for route in routes[:-1]:
        lines.append('| '+route+' | '+' | '.join(str(sum(r['expected_route']==route and r['predicted_route']==p for r in data)) for p in routes)+' |')
    return '\n'.join(lines)

text=['# CPU-only command-routing benchmark','',
'## Configuration',
'- Ubuntu 24.04.5; Intel Core i5-5257U, 2 physical cores / 4 logical threads; 7.7 GiB host RAM. Hardware/resource details are in `config.json`.',
f'- Official model: LiquidAI/LFM2.5-1.2B-Instruct-GGUF, revision `{config["source_revisions"]["LiquidAI/LFM2.5-1.2B-Instruct-GGUF"]}`, Q4_K_M only.',
f'- Model SHA256: `{config.get("model_sha256")}`.',
f'- llama.cpp revision `{config.get("runtime_revision")}`; version `{runtime_version}`. CPU-only build, zero GPU layers, one slot, 4096 context, generation threads 2 / prompt threads 4.',
'- Sampling: temperature 0.1, top_k 50, repetition penalty 1.05, seed 1234, max output 384 tokens. Runtime defaults also include top_p 0.95, min_p 0.05 and repeat_last_n 64 (full sampler settings in runtime_props.json). JSON-schema constrained generation enabled; independent validation still required.',
'- Official GGUF-embedded ChatML-like template verified using `/props` and startup log. Model stays loaded. Timing/token accounting is preserved in each request runtime object.',
'- Runtime limitation: grammar conversion does not support the URL pattern escape `\\\\S`; that field is grammar-constrained only as a string, and the independent Python jsonschema validator enforces the pattern. Route/question invariants are also independently validated.',
'- The separate compatibility smoke response was valid JSON but chose escalation for unsupported SMS and provided an invalid question. It used a minimal smoke prompt, is archived in verification.json, and is not a scored dataset sample.',
'- One inference per request. Dry-run only; no calls are executed, no provided URLs fetched.',
'- Dataset labels, variants, registry, mock context and deterministic rules frozen before classification. 50 cases: 25 local, 10 escalate, 10 clarify, 5 unsupported. Development: 7/3/3/2; held-out: 18/7/7/3.',
'- Context-budget verification is in `token_budget.json` (v1) and `v2_token_budget.json`; official cards and license archived in this directory.',
'', '## Prompt selection and held-out exposure',
'- Baseline v1 was run across all 50 cases (three measured repetitions each, concurrency one), plus one warm-up. Baseline held-out responses were stored but not inspected to guide revisions. Only development outcomes were opened before freezing the final hash.',
f'- One prompt revision: v2 explicitly classifies only the text field (context lists are data), adds development-only JSON examples for all four routes, and disallows confirmation questions for explicit local commands. Development v1: {revisions["v1"]["full_success"]}/45 full success, {revisions["v1"]["route_correct"]}/45 route correct; v2: {revisions["v2"]["full_success"]}/45 full success, {revisions["v2"]["route_correct"]}/45 route correct.',
f'- Final prompt `{final["prompt"]}`, SHA256 `{final["sha256"]}`, frozen at {final["frozen_at"]} before final held-out evaluation. Selection uses development full success, route accuracy, then valid-response count; ties keep v1.',
('- Baseline v1 remains final; unchanged baseline held-out measurements are reused, and no separate final run is claimed.' if final['held_out_reused'] else '- V2 was selected using development results only. A separate final held-out run measured 35 cases three times (105 requests) after freezing the final prompt. Baseline held-out results were not used for refinement.'),
'- The four required generic escalation illustrations appear in v1. No actual held-out request strings were inserted into the prompt. Synthetic held-out cases share policy concepts with those illustrations; this is not a blind external test.',
'', '## First request and warm-up']
first=baseline_rows[0]
text.append(f'- First application classification (warm-up): {first["latency_seconds"]:.3f}s; HTTP {first["http_status"]}. Excluded from warm percentiles. This is not cold-start latency: the model was already loaded and a compatibility smoke request had run. Loading time was not benchmarked.')
for r in rows:
    if r['warmup'] and r is not first:
        text.append(f'- Final-prompt {r["split"]} warm-up: {r["latency_seconds"]:.3f}s; HTTP {r["http_status"]}, excluded from final latency aggregates.')
text+=['','## Baseline v1 results']
for split in ['development','held_out']:
    subset=[r for r in baseline_rows if not r['warmup'] and r['split']==split]
    text += ['',f'### Baseline {split.replace("_"," ")} ({len(subset)} requests)',metrics(subset)]
text+=['',f'## Final overall ({len(measured)} requests)',metrics(measured)]
for split in ['development','held_out']:
    subset=[r for r in measured if r['split']==split]
    text+=['',f'## Final {split.replace("_"," ")} ({len(subset)} requests)',metrics(subset)]
text+=['','## Resource observations']
rss=[r['observations']['after']['inference']['rss_bytes'] for r in rows if 'inference' in r['observations']['after']]
if rss:text.append(f'- Inference RSS sampled at request boundaries: min {min(rss)/2**20:.1f} MiB; max {max(rss)/2**20:.1f} MiB. These are observations, not peak-memory measurements.')
cpu=[]
for r in measured:
    obs=r['observations']
    if all('inference' in obs[k] for k in ['before','after']):
        cpu.append((obs['after']['inference']['cpu_seconds']-obs['before']['inference']['cpu_seconds'])/r['latency_seconds']*100)
if cpu:text.append(f'- Inference CPU time / HTTP wall time: median {statistics.median(cpu):.1f}% (100% = one logical CPU). System CPU and available RAM snapshots are also logged; other host work is not controlled.')
text+=['','## Representative failures']
failures=[r for r in measured if not r['full_success']]
unique={}
for r in failures:unique.setdefault(r['case_id'],r)
representatives=[]
for split in ['development','held_out']:
    representatives += [r for r in unique.values() if r['split']==split][:5]
if len(representatives)<min(10,len(failures)):
    representatives += [r for r in failures if r not in representatives][:min(10,len(failures))-len(representatives)]
for r in representatives:
    output=r['validated_output'] or r['raw_output']
    if isinstance(output,str):
        try:output=json.loads(output)
        except json.JSONDecodeError:pass
    error=' '.join(str(r['error']).splitlines()[:2])
    text += [f'\n### {r["case_id"]}, repetition {r["repetition"]} ({r["split"]})',f'- Request: {r["text"]}',f'- Expected: `{r["expected_route"]}`; calls: `{json.dumps(r["expected_calls"])}`.',f'- Observed HTTP {r["http_status"]}; validated route `{r["predicted_route"]}`; error: {error}.','```json',json.dumps(output,ensure_ascii=False,indent=2),'```']
if not failures:text.append('- No measured failures.')
text+=['','## Interpretation and recommendation',
'- Metrics use the validated route; rejected outputs are error, even if their raw JSON says local. Thus complex requests with invalid local output are not counted as accepted local actions. Measured outputs, not JSON validity, determine reported correctness. Full success requires correct route, tool count/names, all normalized arguments, and the predefined lexical clarification-question check. Reasons are required but their semantic quality is not scored. Unlisted title/date paraphrases receive no credit and are marked for review.',
f'- {sum(r["review_required"] for r in measured)} requests need semantic review due to correct tool selection with unaccepted arguments; they remain failures. Clarification question checking is a limited lexical proxy and can miss insufficient or valid paraphrased questions.',
'- This small authored synthetic dataset, three correlated repetitions, fixed seed and shared example concepts do not establish production reliability. Optional context is schema-validated but is still untrusted data; no live-service safety is tested. CPU latency includes localhost HTTP, prompt caching and concurrent unrelated host activity.',
'- Recommendation: do not deploy this configuration for practical command routing. Development success was only 3/45 even after refinement. Keep it as a dry-run validation/benchmark prototype, not an autonomous router. Any future experiments need deterministic validation, explicit human approval and a larger independent dataset. The cause of the poor results was not established; no runtime/quantization/prompt ablation was performed.',
'- Guesses: performance on different CPUs, real voice transcription, larger catalogs, or live services was not measured. No such performance claims are made.',
'', '## Files',
'- `baseline.jsonl` / `baseline.csv`: durable baseline per-request data with split labels. `v2_development.jsonl` / CSV and `final_held_out.jsonl` / CSV hold the revised measurements when selected. `development.jsonl` and `held_out.jsonl` are final split copies. Configuration, run manifests, final_prompt.json, revision_history.json, token budgets and verification.json record provenance.']
(ROOT/'results/report.md').write_text('\n'.join(text)+'\n')
for split in ['development','held_out']:
    (ROOT/f'results/{split}.jsonl').write_text(''.join(json.dumps(r)+'\n' for r in measured if r['split']==split))
print('Report generated:',len(measured),'measured requests;',len(failures),'failures')
