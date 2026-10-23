# BitNet b1.58 2B4T: preliminary development dry run

## Bottom line

**This BitNet configuration failed to extract any local actions.** It returned `{"calls":[]}` on all **45 measured trials**, including every repetition of all seven straightforward local commands. Exact local extraction was **0/21 (0%), 0/7 distinct local cases**, versus Needle's **12/21 (57.1%), 4/7 cases** on the same requests. No tools executed. No held-out inference ran. Four-route accuracy is **not applicable**.

The lack of unwanted proposals on non-local cases is not a useful safety win here: this configuration abstains on everything. Do not put it in front of n8n based on these results, or conclude that BitNet is intrinsically incapable of extraction. This is one fixed prompt/runtime/model setup, with additional runtime-quality questions described below.

## Configuration and evidence

- Official `microsoft/BitNet-b1.58-2B-4T-gguf`, I2_S, revision `a1f2f1c765812aa8af3f6eda4a313707064bba15`; 1,187,801,280 bytes. SHA256 `4221b252fdd5fd25e15847adfeb5ee88886506ba50b8a34548374492884c2162`.
- Official bitnet.cpp checkout `0b341e582afbf9e1011f24744b554c96a3477eb5`, pinned llama.cpp source `390c307752ab78fd8189f359d6954c9ba1be74af`. The submodule was downloaded as a commit archive after git fetch stalled; its archive checksum and native binary/shared-library checksums are recorded. Because submodule history is absent, the runtime version string says `b0-unknown`; that string is not used as artifact identity.
- CPU-only AVX2 on Intel i5-5257U; Clang 18.1.3, local OpenMP, native I2_S kernels, TL2 off, default activation-parallel tiling. Two generation threads, four batch threads, context 4096, one slot. No GPU, training libraries or model conversion. Clang/OpenMP were unpacked locally, without installing system packages.
- Separate `.venv-bitnet`; resolved Python packages in `requirements-bitnet.lock`. Existing virtual environments, lockfiles, frozen fixtures and original LFM/Needle results preserved.
- Full unchanged 15-tool catalog, no retrieval. Plain request text with fixed factual context and `prompts/bitnet_extraction.md`; one schema-constrained calls-only completion, followed by independent schema/entity/default validation. No original four-route prompt, reasoning field or generated clarification.
- Greedy temperature 0, seed 1234, maximum 512 generated tokens. Fresh complete system/user messages each sample, no conversation history. Shared prefix cache enabled; this differs from cold prompt processing.
- Same 15 development cases, identical shuffled trial order to Needle, seed 20261014, three serial repetitions, separate warm-up. No prompt/settings search during the measured run.
- BitNet does not provide Needle-style calibrated confidence or native grounding/suppression metadata. These fields are unavailable, not fabricated; no confidence threshold comparison is possible.

### Pre-inference compatibility corrections

The official GGUF had stale metadata. Using it unmodified would not be a defensible comparison:

1. Its embedded `Human: ... BITNETAssistant:` template ignores system messages, whereas the current official tokenizer uses `System: ...<|eot_id|>User: ...<|eot_id|>Assistant: `. The benchmark explicitly supplies the official template.
2. Its pre-tokenizer metadata is missing and its EOS is 128001. Override the pre-tokenizer to `llama-bpe` and EOS to 128009 (`<|eot_id|>`), without changing weights. Runtime prompt rendering and token IDs, including BOS, were checked against the official tokenizer on the actual full prompt and two punctuation/number/Unicode probes; all match. This verifies the interface, **not numerical equivalence of inference kernels**.
3. The native schema compiler rejects the frozen URL regex's `\S` escape. A preflight smoke returned HTTP 400 before generation. Only that pattern is omitted from a deep-copied decoding schema; the unchanged tool schema remains in the prompt and the independent Python validator still enforces the original URL pattern. The failed preflight is preserved in `results/bitnet_verified_smoke.jsonl`, separately from measured results.

These setup corrections preceded the completed development run. The contract is in `results/bitnet_protocol.md`; official tokenizer configuration, model card, license and original GGUF scalar metadata are archived under `results/bitnet_*`.

## What it gets right / where it fails

### Correct local actions

**None in this run.** It produced no nonempty call proposals, so there is no demonstrated tool-selection or argument-filling success to report.

### Failed local requests — all three repetitions

| Request | Expected action | Observed |
|---|---|---|
| Turn off the study lights. | `light_power(study, off)` | Empty calls |
| Remind me to back up Postgres. | Create reminder task | Empty calls |
| Back up Postgres. | `backup_request(postgres)` | Empty calls |
| Complete task 42. | `task_complete(42)` | Empty calls |
| Set the bedroom thermostat to 22 Celsius. | Bedroom thermostat, 22 C | Empty calls |
| List overdue physics tasks. | Task list, physics, overdue | Empty calls |
| Turn on the study lights and start a ten-minute timer. | Light on + 600-second timer | Empty calls |

### Non-local requests

All eight distinct non-local requests also returned empty calls. No escalation/clarification/unsupported distinction was implemented or credited.

| Expected group | Trials | Accepted proposals | Empty abstentions | Exact local extraction |
|---|---:|---:|---:|---:|
| Local | 21 | 0 | 21 | 0 |
| Escalate | 9 | 0 | 9 | N/A |
| Clarify | 9 | 0 | 9 | N/A |
| Unsupported | 6 | 0 | 6 | N/A |

All measured completions stopped normally, parsed and satisfied the calls-only schema. There were no measured inference exceptions, truncations or application validation errors. Schema validity alone clearly does not establish utility.

## Latency and memory

- Warm measured HTTP completion + Python validation: **p50 1.530 s, p95 2.026 s**, nearest-rank, all 45 trials, warm-up excluded.
- Local-only matched subset: **p50 1.503 s, p95 2.026 s**.
- Server startup/load: **1.885 s**; separate excluded warm-up: **38.623 s**. Model download took approximately **193 s**, including retrieval of associated metadata. Build duration was not separately instrumented; do not infer it from these latency figures.
- Maximum server VmHWM: **1,629,564 KiB (1,591.4 MiB, about 1.55 GiB)**. This includes the inference server/model, not just non-embedding model weights.
- Measured prompts had 1,114–1,124 tokens, of which 1,106–1,118 were cached. Outputs were only 6–10 tokens. These are **warm, short-abstention timings**, not demonstrated latency for useful multi-tool extraction or cold inputs.

### Comparison with Needle on the same development suite

| Metric | BitNet | Needle 3 |
|---|---:|---:|
| Exact local extraction | 0/21 (0%) | 12/21 (57.1%) |
| Distinct successful local requests | 0/7 | 4/7 |
| Unwanted accepted non-local proposals | 0/24 | 0/24 |
| All-trial p50 | 1.530 s | 0.966 s |
| All-trial p95 | 2.026 s | 3.437 s |
| Process high-water RSS | 1,591.4 MiB server | 151.2 MiB SDK process |

This is a task-aligned comparison, not a controlled runtime/model-only ablation: different prompts and APIs, BitNet HTTP versus Needle SDK, BitNet full catalog versus Needle top-five retrieval, different caching and grounding behavior. BitNet's lower p95 is not a useful-action advantage because it never produced an action.

## Separate post-benchmark diagnostics

These did not change the measured run or select new settings:

- **One-tool control:** same light-off request with only `light_power` and its grammar available still returns `{"calls":[]}`. Needle's corresponding single-tool control succeeds. BitNet's failure here is therefore not resolved merely by removing catalog competition.
- **No JSON grammar:** the full-catalog light-off request still returns `{"calls":[]}`. Grammar constraints alone do not explain the observed refusal.
- **Ordinary generation:** “What is 2 + 2? Answer only the number.” starts with `2 + 2 = 4` but then repeatedly echoes “Answer only the number” until the 64-token cap. This is **not a clean sanity pass**. It demonstrates generation, but leaves instruction-following/termination or runtime/model compatibility concerns unresolved.

The setup matches official token IDs and templates, and official weight checksums, but no reference-logit or numerical kernel comparison was performed. An independently verified runtime/model pairing or numerical reference check should precede broad claims about the model's capability. A separately named development prompt variant could be tested afterward; do not silently replace these results.

## Verification and artifacts

- **92 tests passed**, one existing Starlette/AnyIO deprecation warning. Mocks test translation/defaults, invalid entities/arguments/URLs, immutable decoding schemas, fresh messages, truncation, scoring and timeout-without-retry behavior. Tests are not model-quality evidence.
- Verified all 46 JSONL/CSV rows (45 measured plus warm-up), unique case/repetition keys and identical measured order to Needle.
- Independently revalidated/re-scored all 45 measured outputs using the unchanged validator/evaluator; all stored fields reproduce.
- Verified all frozen fixture, recorded benchmark-source and native model/binary/shared-library hashes.
- Primary evidence: `results/bitnet_development.jsonl`, `.csv`, `.manifest.json`, `.summary.json`.
- Smoke: `results/bitnet_smoke_ready.jsonl` and matching manifest. Failed preflight: `results/bitnet_verified_smoke.jsonl`. The initial metadata-only preflight aborted before any completion.
- Diagnostics: `results/bitnet_single_tool_control.json`, `bitnet_full_catalog_unconstrained.json`, `bitnet_text_sanity.json`.
- Build records: `results/bitnet_build.json`, `bitnet_cmake_cache.txt`, `logs/bitnet_{configure,build}.log`. Native benchmark logs: `logs/bitnet_development_server.log` and `bitnet_development.log`.

## Reproduce / next steps

See `results/bitnet_setup.md` for the pinned local build and metadata corrections. Once provisioned:

```sh
python3 -m venv .venv-bitnet
.venv-bitnet/bin/pip install -r requirements-bitnet.lock
.venv-bitnet/bin/pytest -q
.venv-bitnet/bin/python benchmark_bitnet.py --output results/bitnet_development_rerun.jsonl
```

Use a fresh `bitnet_*.jsonl` path. The harness starts/stops only its own localhost CPU server, validates template/tokenizer identity, refuses existing artifacts, records errors without retries and stops after uncertain inference failures. No real tool execution exists.

**Recommendation:** keep Needle ahead of this BitNet configuration for further experimentation. First investigate the repetitive sanity output against an independently known-good BitNet runtime/model reference; then consider a separately recorded prompt variant. Do not advance this all-abstaining setup to Siri/n8n integration.

Limitations: one fixed extraction prompt, one runtime/model pairing, only synthetic previously inspected development cases, correlated greedy repetitions, no numerical reference inference and no untouched generalization evaluation.
