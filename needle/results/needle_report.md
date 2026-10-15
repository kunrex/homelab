# Needle 3: preliminary development dry run

## Bottom line

Needle is substantially faster in this SDK run than the archived LFM HTTP router, but this is **not a matched routing comparison**. Exact local extraction was **12/21 trials (57.1%), 4/7 distinct local cases**. All 12 accepted proposals matched the frozen expected calls; 9 local trials were withheld. No non-local proposal was accepted in 24 trials (8 distinct cases). This small, authored development set does not establish a safe production threshold. Four-route accuracy is **not applicable**. No actions executed and no held-out inference ran.

## Configuration and evidence

- Contract fixed in `results/needle_protocol.md` before development inference; unchanged 15-tool catalog and frozen cases/context/evaluator.
- `cactus-needle==3.2.2`, generation 3 base model; downloaded native engine 3.3.1. Automatic date disabled; explicit fixed London reference facts. 512 tokens; no added confidence threshold or prompt search.
- Separate `.venv-needle`; exact resolved environment in `requirements-needle.lock`. Original `.venv` and `requirements.lock` unchanged.
- Native library SHA256: `182c6b30ba9be19723b0059a2c9edc19ee57fbc089fb89f379265ef4d1a4087c`; model: `c9d915eca282ed42d1a09b143b592adb4cc6744ffe2d294adf5cfc5548170c38`. Actual model is 35,335,380 bytes, not the approximate 29 MB described in older documentation.
- First construction including downloads/load: 20.290 s; first smoke completion: 0.783 s. Development constructor: 9.598 s. These startup costs are excluded from measured trials.
- Three serial shuffled repetitions, seed 20261014; 15 development cases, 45 measured trials, one separate warm-up. Explicit reset for every sample; telemetry disabled. 71 tests pass (one existing Starlette deprecation warning).
- Complete raw responses, confidence, grounding/suppression, rates, RAM, errors and accepted envelopes: `results/needle_development.jsonl` and `.csv`; source/dependency/artifact identities: `.manifest.json`; aggregate counts: `.summary.json`.

## Outcomes

| Expected group | Trials | Accepted | Suppressed | Ungrounded | Empty abstention | Exact local |
|---|---:|---:|---:|---:|---:|---:|
| local | 21 | 12 | 3 | 6 | 0 | 12 |
| escalate | 9 | 0 | 9 | 0 | 0 | N/A |
| clarify | 9 | 0 | 9 | 0 | 0 | N/A |
| unsupported | 6 | 0 | 3 | 0 | 3 | N/A |

There were no inference exceptions or application-schema/entity validation errors in the measured run. Ungrounded/suppressed outputs are failures to serve local requests, not credited extraction successes. The 24 suppressed outcomes may also contain grounding flags; states prioritize suppression and do not count it twice.

## Latency and memory

SDK reset + complete + application validation wall latency, all 45 trials including refusals, nearest-rank: **p50 0.966 s; p95 3.437 s**. Warm-up excluded. This is not HTTP timing.
Maximum process high-water RSS: 151.2 MiB; maximum native peak_ram_mb: 151.2. These are different measurement surfaces; do not equate native reported MB with process RSS.

## Confidence diagnostics (descriptive, not threshold selection)

Only already-grounded, nonsuppressed, independently validated proposals are eligible. Coverage denominator is all 45 trials, not just local cases. Missing confidence: 0. All accepted proposals were correct here; this does not establish calibration or a zero-error rate.

| Threshold | Accepted | Coverage | Wrong accepted |
|---:|---:|---:|---:|
| 0.0 | 12 | 26.7% | 0 |
| 0.3 | 9 | 20.0% | 0 |
| 0.5 | 6 | 13.3% | 0 |
| 0.7 | 3 | 6.7% | 0 |
| 0.9 | 0 | 0.0% | 0 |

For example, the correct backup call has confidence 0.1979, whereas the incorrect light-brightness proposal has confidence 0.3838. Grounding rejects the latter. Confidence alone is not an adequate safety layer.

## Failure review and catalog control

- `local-01`: light-off becomes `light_brightness(percent=0)` instead of `light_power(off)`; SDK flags the invented percentage as ungrounded. All repetitions reject it.
- `local-02`: “Remind me to back up Postgres” becomes a 300-second timer labelled Postgres, not task creation. SDK flags the invented duration; rejected in all repetitions. Preserving reminder intent is essential before any n8n integration.
- `local-07`: the lights-plus-timer compound is suppressed in all repetitions.
- Correct, accepted across repetitions: backup request, complete task 42, bedroom thermostat, overdue physics task list.
- Full catalog smoke (`needle_smoke.json`) reproduces the brightness error. A **post-development, single-tool control**, same factual context/request, returns correct `light_power(study, off)`, confidence 0.6782; independent validation accepts (`needle_single_tool_control.json`). This removes retrieval and competition together, so it does **not prove retrieval was the cause**. Native selected top-five names are not exposed by the SDK and remain unobserved.
- Supplied documentation describes automatic top-five retrieval for catalogs above five tools. Future catalog/entity variants must be separate from frozen fixtures and tested as distinct settings, not silently substituted into this run.

## Reproduce / next steps

```sh
python3 -m venv .venv-needle
.venv-needle/bin/pip install -r requirements-needle.lock
.venv-needle/bin/pytest -q
NEEDLE_TELEMETRY=0 DO_NOT_TRACK=1 .venv-needle/bin/python benchmark_needle.py --output results/needle_development_rerun.jsonl
```

The harness refuses existing output paths rather than retrying or mixing runs. Runtime/model URLs can change independently of Python dependency pins: verify the recorded artifact hashes for exact replication. Cached construction may still contact the download service; it is outside timed trials. Use HF_HUB_OFFLINE=1 after provisioning for offline deployment.

Next: isolate retrieval/catalog effects with separately named development variants and improve reminder/compound coverage before considering production. Freeze any settings before a clearly labeled historical held-out comparison; reserve newly authored untouched cases for stronger evidence. Keep independent grounding/schema/entity checks and n8n authorization, and route withheld cases to a separately specified cloud reasoning layer. No cloud provider, Siri Shortcut or real n8n execution was configured.

Limitations: synthetic development cases, correlated repetitions, only seven distinct local and eight non-local cases, narrow safety coverage, custom entity facts not guaranteed recognized by this model. An absence of unwanted accepted calls here is not evidence about unseen planning/dependency requests.
