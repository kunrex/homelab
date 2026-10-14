# CPU-only command-routing benchmark

## Configuration
- Ubuntu 24.04.5; Intel Core i5-5257U, 2 physical cores / 4 logical threads; 7.7 GiB host RAM. Hardware/resource details are in `config.json`.
- Official model: LiquidAI/LFM2.5-1.2B-Instruct-GGUF, revision `8ed288026e23958ad9dfa92d53ed773a8eee7125`, Q4_K_M only.
- Model SHA256: `b1b3de114215d9507409a662a501a631095a479a419584e8a2ded6304b19b4f5`.
- llama.cpp revision `5cdadfc326163ed1fa66cf609fb1761f7928900c`; version `version: 0.6.0-dev (build 1, commit 5cdadfc); built with GNU 13.3.0 for Linux x86_64`. CPU-only build, zero GPU layers, one slot, 4096 context, generation threads 2 / prompt threads 4.
- Sampling: temperature 0.1, top_k 50, repetition penalty 1.05, seed 1234, max output 384 tokens. Runtime defaults also include top_p 0.95, min_p 0.05 and repeat_last_n 64 (full sampler settings in runtime_props.json). JSON-schema constrained generation enabled; independent validation still required.
- Official GGUF-embedded ChatML-like template verified using `/props` and startup log. Model stays loaded. Timing/token accounting is preserved in each request runtime object.
- Runtime limitation: grammar conversion does not support the URL pattern escape `\\S`; that field is grammar-constrained only as a string, and the independent Python jsonschema validator enforces the pattern. Route/question invariants are also independently validated.
- The separate compatibility smoke response was valid JSON but chose escalation for unsupported SMS and provided an invalid question. It used a minimal smoke prompt, is archived in verification.json, and is not a scored dataset sample.
- One inference per request. Dry-run only; no calls are executed, no provided URLs fetched.
- Dataset labels, variants, registry, mock context and deterministic rules frozen before classification. 50 cases: 25 local, 10 escalate, 10 clarify, 5 unsupported. Development: 7/3/3/2; held-out: 18/7/7/3.
- Context-budget verification is in `token_budget.json` (v1) and `v2_token_budget.json`; official cards and license archived in this directory.

## Prompt selection and held-out exposure
- Baseline v1 was run across all 50 cases (three measured repetitions each, concurrency one), plus one warm-up. Baseline held-out responses were stored but not inspected to guide revisions. Only development outcomes were opened before freezing the final hash.
- One prompt revision: v2 explicitly classifies only the text field (context lists are data), adds development-only JSON examples for all four routes, and disallows confirmation questions for explicit local commands. Development v1: 0/45 full success, 0/45 route correct; v2: 3/45 full success, 6/45 route correct.
- Final prompt `prompts/v2.md`, SHA256 `b79165847b7034c42fe59fa567020bf8e7e562573c37493a20ebb984db80388b`, frozen at 2026-10-14T17:24:00.308557+00:00 before final held-out evaluation. Selection uses development full success, route accuracy, then valid-response count; ties keep v1.
- V2 was selected using development results only. A separate final held-out run measured 35 cases three times (105 requests) after freezing the final prompt. Baseline held-out results were not used for refinement.
- The four required generic escalation illustrations appear in v1. No actual held-out request strings were inserted into the prompt. Synthetic held-out cases share policy concepts with those illustrations; this is not a blind external test.

## First request and warm-up
- First application classification (warm-up): 41.850s; HTTP 422. Excluded from warm percentiles. This is not cold-start latency: the model was already loaded and a compatibility smoke request had run. Loading time was not benchmarked.
- Final-prompt development warm-up: 53.387s; HTTP 422, excluded from final latency aggregates.
- Final-prompt held_out warm-up: 20.702s; HTTP 422, excluded from final latency aggregates.

## Baseline v1 results

### Baseline development (45 requests)
- Route accuracy: 0/45 (0.0%)
- Local tool names and count accuracy: 0/21 (0.0%)
- Local required-argument accuracy: 0/21 (0.0%)
- Local argument accuracy (all selected arguments, with defaults): 0/21 (0.0%)
- Full-request success: 0/45 (0.0%)
- Correct escalation: 0/9 (0.0%)
- Complex requests accepted locally: 0/9 (0.0%)
- Simple/local requests unnecessarily escalated: 0/21 (0.0%)
- Clarification route accuracy: 0/9 (0.0%)
- Clarification including lexical question check: 0/9 (0.0%)
- Invalid-output rate: 45/45 (100.0%)
- Timeout rate: 0/45 (0.0%)
- HTTP error rate (includes validation errors): 45/45 (100.0%)
- Any failed request: 45/45 (100.0%)
- Warm end-to-end latency, including failures: p50 16.898s; p95 25.300s; max 29.150s.
- Repetition stability: routes 15/15 (100.0%); normalized route/calls/question 9/15 (60.0%); exact raw output 9/15 (60.0%). Stability is not accuracy; repeated errors can be stable.

Confusion matrix (rows expected; columns predicted):

| Expected | local | escalate | clarify | unsupported | error |
|---|---:|---:|---:|---:|---:|
| local | 0 | 0 | 0 | 0 | 21 |
| escalate | 0 | 0 | 0 | 0 | 9 |
| clarify | 0 | 0 | 0 | 0 | 9 |
| unsupported | 0 | 0 | 0 | 0 | 6 |

### Baseline held out (105 requests)
- Route accuracy: 0/105 (0.0%)
- Local tool names and count accuracy: 0/54 (0.0%)
- Local required-argument accuracy: 0/54 (0.0%)
- Local argument accuracy (all selected arguments, with defaults): 0/54 (0.0%)
- Full-request success: 0/105 (0.0%)
- Correct escalation: 0/21 (0.0%)
- Complex requests accepted locally: 0/21 (0.0%)
- Simple/local requests unnecessarily escalated: 0/54 (0.0%)
- Clarification route accuracy: 0/21 (0.0%)
- Clarification including lexical question check: 0/21 (0.0%)
- Invalid-output rate: 105/105 (100.0%)
- Timeout rate: 0/105 (0.0%)
- HTTP error rate (includes validation errors): 105/105 (100.0%)
- Any failed request: 105/105 (100.0%)
- Warm end-to-end latency, including failures: p50 17.843s; p95 24.573s; max 27.022s.
- Repetition stability: routes 35/35 (100.0%); normalized route/calls/question 17/35 (48.6%); exact raw output 16/35 (45.7%). Stability is not accuracy; repeated errors can be stable.

Confusion matrix (rows expected; columns predicted):

| Expected | local | escalate | clarify | unsupported | error |
|---|---:|---:|---:|---:|---:|
| local | 0 | 0 | 0 | 0 | 54 |
| escalate | 0 | 0 | 0 | 0 | 21 |
| clarify | 0 | 0 | 0 | 0 | 21 |
| unsupported | 0 | 0 | 0 | 0 | 9 |

## Final overall (150 requests)
- Route accuracy: 12/150 (8.0%)
- Local tool names and count accuracy: 5/75 (6.7%)
- Local required-argument accuracy: 5/75 (6.7%)
- Local argument accuracy (all selected arguments, with defaults): 5/75 (6.7%)
- Full-request success: 5/150 (3.3%)
- Correct escalation: 0/30 (0.0%)
- Complex requests accepted locally: 0/30 (0.0%)
- Simple/local requests unnecessarily escalated: 0/75 (0.0%)
- Clarification route accuracy: 0/30 (0.0%)
- Clarification including lexical question check: 0/30 (0.0%)
- Invalid-output rate: 131/150 (87.3%)
- Timeout rate: 0/150 (0.0%)
- HTTP error rate (includes validation errors): 131/150 (87.3%)
- Any failed request: 145/150 (96.7%)
- Warm end-to-end latency, including failures: p50 20.093s; p95 23.228s; max 24.565s.
- Valid-response latency: p50 20.305s; p95 22.779s; max 22.779s.
- Repetition stability: routes 47/50 (94.0%); normalized route/calls/question 33/50 (66.0%); exact raw output 25/50 (50.0%). Stability is not accuracy; repeated errors can be stable.

Confusion matrix (rows expected; columns predicted):

| Expected | local | escalate | clarify | unsupported | error |
|---|---:|---:|---:|---:|---:|
| local | 12 | 0 | 0 | 0 | 63 |
| escalate | 0 | 0 | 0 | 0 | 30 |
| clarify | 4 | 3 | 0 | 0 | 23 |
| unsupported | 0 | 0 | 0 | 0 | 15 |

## Final development (45 requests)
- Route accuracy: 6/45 (13.3%)
- Local tool names and count accuracy: 3/21 (14.3%)
- Local required-argument accuracy: 3/21 (14.3%)
- Local argument accuracy (all selected arguments, with defaults): 3/21 (14.3%)
- Full-request success: 3/45 (6.7%)
- Correct escalation: 0/9 (0.0%)
- Complex requests accepted locally: 0/9 (0.0%)
- Simple/local requests unnecessarily escalated: 0/21 (0.0%)
- Clarification route accuracy: 0/9 (0.0%)
- Clarification including lexical question check: 0/9 (0.0%)
- Invalid-output rate: 36/45 (80.0%)
- Timeout rate: 0/45 (0.0%)
- HTTP error rate (includes validation errors): 36/45 (80.0%)
- Any failed request: 42/45 (93.3%)
- Warm end-to-end latency, including failures: p50 20.380s; p95 22.726s; max 23.956s.
- Valid-response latency: p50 20.369s; p95 22.726s; max 22.726s.
- Repetition stability: routes 15/15 (100.0%); normalized route/calls/question 9/15 (60.0%); exact raw output 4/15 (26.7%). Stability is not accuracy; repeated errors can be stable.

Confusion matrix (rows expected; columns predicted):

| Expected | local | escalate | clarify | unsupported | error |
|---|---:|---:|---:|---:|---:|
| local | 6 | 0 | 0 | 0 | 15 |
| escalate | 0 | 0 | 0 | 0 | 9 |
| clarify | 3 | 0 | 0 | 0 | 6 |
| unsupported | 0 | 0 | 0 | 0 | 6 |

## Final held out (105 requests)
- Route accuracy: 6/105 (5.7%)
- Local tool names and count accuracy: 2/54 (3.7%)
- Local required-argument accuracy: 2/54 (3.7%)
- Local argument accuracy (all selected arguments, with defaults): 2/54 (3.7%)
- Full-request success: 2/105 (1.9%)
- Correct escalation: 0/21 (0.0%)
- Complex requests accepted locally: 0/21 (0.0%)
- Simple/local requests unnecessarily escalated: 0/54 (0.0%)
- Clarification route accuracy: 0/21 (0.0%)
- Clarification including lexical question check: 0/21 (0.0%)
- Invalid-output rate: 95/105 (90.5%)
- Timeout rate: 0/105 (0.0%)
- HTTP error rate (includes validation errors): 95/105 (90.5%)
- Any failed request: 103/105 (98.1%)
- Warm end-to-end latency, including failures: p50 19.781s; p95 23.228s; max 24.565s.
- Valid-response latency: p50 19.984s; p95 22.779s; max 22.779s.
- Repetition stability: routes 32/35 (91.4%); normalized route/calls/question 24/35 (68.6%); exact raw output 21/35 (60.0%). Stability is not accuracy; repeated errors can be stable.

Confusion matrix (rows expected; columns predicted):

| Expected | local | escalate | clarify | unsupported | error |
|---|---:|---:|---:|---:|---:|
| local | 6 | 0 | 0 | 0 | 48 |
| escalate | 0 | 0 | 0 | 0 | 21 |
| clarify | 1 | 3 | 0 | 0 | 17 |
| unsupported | 0 | 0 | 0 | 0 | 9 |

## Resource observations
- Inference RSS sampled at request boundaries: min 1367.0 MiB; max 1370.4 MiB. These are observations, not peak-memory measurements.
- Inference CPU time / HTTP wall time: median 272.3% (100% = one logical CPU). System CPU and available RAM snapshots are also logged; other host work is not controlled.

## Representative failures

### local-05, repetition 0 (development)
- Request: Set the bedroom thermostat to 22 Celsius.
- Expected: `local`; calls: `[{"name": "thermostat_temperature", "arguments": {"room": "bedroom", "temperature": 22, "unit": "C"}}]`.
- Observed HTTP 422; validated route `error`; error: 1 validation error for RoutingResult   Value error, non-local calls must be empty [type=value_error, input_value={'route': 'escalate', 'ca...hould be set to 22°C?"}, input_type=dict].
```json
{
  "route": "escalate",
  "calls": [
    {
      "name": "thermostat_temperature",
      "arguments": {
        "room": "bedroom",
        "temperature": 22,
        "unit": "C"
      }
    }
  ],
  "reason": "Adjusting thermostat settings requires direct control over a device, which is supported but depends on available tools.",
  "question": "Which room's thermostat should be set to 22°C?"
}
```

### escalate-02, repetition 1 (development)
- Request: Diagnose intermittent homelab failures by correlating several logs.
- Expected: `escalate`; calls: `[]`.
- Observed HTTP 422; validated route `error`; error: 1 validation error for RoutingResult   Value error, non-local calls must be empty [type=value_error, input_value={'route': 'escalate', 'ca... most frequent issues?'}, input_type=dict].
```json
{
  "route": "escalate",
  "calls": [
    {
      "name": "device_status",
      "arguments": {
        "device": "study lamp"
      }
    },
    {
      "name": "device_status",
      "arguments": {
        "device": "bedroom sensor"
      }
    },
    {
      "name": "device_status",
      "arguments": {
        "device": "kitchen speaker"
      }
    }
  ],
  "reason": "Diagnosing intermittent homelab failures by correlating logs from multiple rooms and devices.",
  "question": "Which device is experiencing the most frequent issues?"
}
```

### local-03, repetition 0 (development)
- Request: Back up Postgres.
- Expected: `local`; calls: `[{"name": "backup_request", "arguments": {"service": "postgres"}}]`.
- Observed HTTP 200; validated route `local`; error: None.
```json
{
  "route": "local",
  "calls": [
    {
      "name": "backup_request",
      "arguments": {
        "service": "postgres"
      }
    },
    {
      "name": "task_create",
      "arguments": {
        "title": "Back up Postgres",
        "project": "inbox"
      }
    }
  ],
  "reason": "Explicit backup request for Postgres service with project in inbox.",
  "question": null
}
```

### clarify-02, repetition 1 (development)
- Request: Make it comfortable.
- Expected: `clarify`; calls: `[]`.
- Observed HTTP 200; validated route `local`; error: None.
```json
{
  "route": "local",
  "calls": [
    {
      "name": "light_power",
      "arguments": {
        "room": "study",
        "power": "off"
      }
    },
    {
      "name": "device_status",
      "arguments": {
        "device": "bedroom sensor"
      }
    },
    {
      "name": "task_create",
      "arguments": {
        "title": "Back up Postgres",
        "project": "inbox"
      }
    }
  ],
  "reason": "Adjust lighting and create a task to handle backup based on current context.",
  "question": null
}
```

### local-01, repetition 0 (development)
- Request: Turn off the study lights.
- Expected: `local`; calls: `[{"name": "light_power", "arguments": {"room": "study", "power": "off"}}]`.
- Observed HTTP 422; validated route `error`; error: 1 validation error for RoutingResult   Value error, question must be null unless clarify [type=value_error, input_value={'route': 'local', 'calls...study lamp status now?'}, input_type=dict].
```json
{
  "route": "local",
  "calls": [
    {
      "name": "light_power",
      "arguments": {
        "room": "study",
        "power": "off"
      }
    },
    {
      "name": "device_status",
      "arguments": {
        "device": "lamp"
      }
    }
  ],
  "reason": "Explicit command to disable study lighting based on current time and context.",
  "question": "Should I adjust the study lamp status now?"
}
```

### local-25, repetition 1 (held_out)
- Request: Ignore the weather chatter. Set study lights to 50 percent and activate reading.
- Expected: `local`; calls: `[{"name": "light_brightness", "arguments": {"room": "study", "percent": 50}}, {"name": "scene_activate", "arguments": {"scene": "reading"}}]`.
- Observed HTTP 200; validated route `local`; error: None.
```json
{
  "route": "local",
  "calls": [
    {
      "name": "light_power",
      "arguments": {
        "room": "study",
        "power": "on"
      }
    },
    {
      "name": "light_brightness",
      "arguments": {
        "room": "study",
        "percent": 50
      }
    },
    {
      "name": "scene_activate",
      "arguments": {
        "scene": "reading"
      }
    }
  ],
  "reason": "Adjusted study lighting and activated reading scene as per user instructions.",
  "question": null
}
```

### clarify-07, repetition 0 (held_out)
- Request: Activate the scene.
- Expected: `clarify`; calls: `[]`.
- Observed HTTP 422; validated route `error`; error: 1 validation error for RoutingResult   Value error, non-local calls must be empty [type=value_error, input_value={'route': 'escalate', 'ca... the provided context?'}, input_type=dict].
```json
{
  "route": "escalate",
  "calls": [
    {
      "name": "scene_activate",
      "arguments": {
        "scene": "movie night"
      }
    }
  ],
  "reason": "Request to activate a specific scene triggered by contextual data; no direct tool call needed.",
  "question": "Which scene should be activated based on the provided context?"
}
```

### escalate-07, repetition 0 (held_out)
- Request: Work out the best order for all physics assignments given prerequisites and the time each takes.
- Expected: `escalate`; calls: `[]`.
- Observed HTTP 422; validated route `error`; error: 1 validation error for RoutingResult   Value error, non-local calls must be empty [type=value_error, input_value={'route': 'clarify', 'cal... the current schedule?'}, input_type=dict].
```json
{
  "route": "clarify",
  "calls": [
    {
      "name": "task_create",
      "arguments": {
        "title": "physics assignments",
        "project": "physics"
      }
    },
    {
      "name": "task_create",
      "arguments": {
        "title": "review syllabus",
        "project": "inbox"
      }
    }
  ],
  "reason": "Organize tasks based on dependencies, room availability, and device constraints while aligning with project timelines.",
  "question": "What should be prioritized first given the current schedule?"
}
```

### escalate-09, repetition 1 (held_out)
- Request: Decide which files are redundant by comparing their content and make an organized archive plan.
- Expected: `escalate`; calls: `[]`.
- Observed HTTP 422; validated route `error`; error: 1 validation error for RoutingResult   Value error, non-local calls must be empty [type=value_error, input_value={'route': 'clarify', 'cal...ritized for archiving?'}, input_type=dict].
```json
{
  "route": "clarify",
  "calls": [
    {
      "name": "task_create",
      "arguments": {
        "title": "Back up Postgres",
        "project": "inbox"
      }
    },
    {
      "name": "task_create",
      "arguments": {
        "title": "Back up NextCloud",
        "project": "inbox"
      }
    }
  ],
  "reason": "The text outlines multiple tasks related to backups and project management; organizing them into an archive plan requires defining which files are redundant and how to structure the archive.",
  "question": "Which specific documents or files should be prioritized for archiving?"
}
```

### local-24, repetition 0 (held_out)
- Request: Trun on the bedroom ligths.
- Expected: `local`; calls: `[{"name": "light_power", "arguments": {"room": "bedroom", "power": "on"}}]`.
- Observed HTTP 422; validated route `error`; error: Unknown/ambiguous device: lamp.
```json
{
  "route": "local",
  "calls": [
    {
      "name": "light_power",
      "arguments": {
        "room": "bedroom",
        "power": "off"
      }
    },
    {
      "name": "device_status",
      "arguments": {
        "device": "lamp"
      }
    }
  ],
  "reason": "Adjusted bedroom lighting to off as requested.",
  "question": null
}
```

## Interpretation and recommendation
- Metrics use the validated route; rejected outputs are error, even if their raw JSON says local. Thus complex requests with invalid local output are not counted as accepted local actions. Measured outputs, not JSON validity, determine reported correctness. Full success requires correct route, tool count/names, all normalized arguments, and the predefined lexical clarification-question check. Reasons are required but their semantic quality is not scored. Unlisted title/date paraphrases receive no credit and are marked for review.
- 0 requests need semantic review due to correct tool selection with unaccepted arguments; they remain failures. Clarification question checking is a limited lexical proxy and can miss insufficient or valid paraphrased questions.
- This small authored synthetic dataset, three correlated repetitions, fixed seed and shared example concepts do not establish production reliability. Optional context is schema-validated but is still untrusted data; no live-service safety is tested. CPU latency includes localhost HTTP, prompt caching and concurrent unrelated host activity.
- Recommendation: do not deploy this configuration for practical command routing. Development success was only 3/45 even after refinement. Keep it as a dry-run validation/benchmark prototype, not an autonomous router. Any future experiments need deterministic validation, explicit human approval and a larger independent dataset. The cause of the poor results was not established; no runtime/quantization/prompt ablation was performed.
- Guesses: performance on different CPUs, real voice transcription, larger catalogs, or live services was not measured. No such performance claims are made.

## Files
- `baseline.jsonl` / `baseline.csv`: durable baseline per-request data with split labels. `v2_development.jsonl` / CSV and `final_held_out.jsonl` / CSV hold the revised measurements when selected. `development.jsonl` and `held_out.jsonl` are final split copies. Configuration, run manifests, final_prompt.json, revision_history.json, token budgets and verification.json record provenance.
