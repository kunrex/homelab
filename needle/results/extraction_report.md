# LFM2.5-1.2B calls-only extraction diagnostic

## Conclusion

Removing routing, reasons and clarification generation makes this model substantially more useful for the tested extraction task, but **does not establish reliable general-purpose extraction**. The full-catalog primary subset achieved **51/63 strict successes (81.0%)**, representing **17/21 unique requests** successful in all three repetitions. Some remaining errors are minor representation mismatches; others invent information or select an unrelated action despite passing validation. No classifier, live tool execution, cloud call or Cactus integration was added.

These are historical synthetic cases whose labels have been inspected, not an unseen evaluation. Three repetitions of each request are correlated, with a fixed inference seed and prompt-cache reuse. No production acceptance threshold was invented. The original four-route pipeline, frozen inputs, evaluator and baseline results remain unchanged.

## Method

- Separate API: `extraction_server.py`, POST `/extract`, bound to localhost port 8083. Original `/classify` is untouched.
- System instruction: `prompts/tool_extraction.md`, appended tool definitions and a fixed factual entity context (all mock context except ambiguous aliases). User message is plain request text. Reference time and timezone are explicit in the system message.
- One-tool control exposes only `light_power`. Primary and secondary runs expose all 15 tools, without expected-label-based catalog or context selection.
- Strict calls-only schema reuses the registry-generated tool-call union. Extra output fields are rejected before semantic validation. A validator-only adapter adds `route=local`, a fixed reason and null question; no classification accuracy is reported.
- Empty calls, malformed output, truncation and generation errors remain failures. Validated defaults/entity normalization reuse the original contract. No actions are executed.
- Frozen comparison rules and existing variants are retained. Tool correctness compares exact names and multiplicity. Required/all-argument scores use the frozen evaluator's normalization/default rules; strict extraction success requires all arguments to match a listed variant. Extra/missing actions compare tool-name multiplicities, not argument intent.
- Model: `LFM2.5-1.2B-Instruct-Q4_K_M.gguf`, SHA256 `b1b3de114215d9507409a662a501a631095a479a419584e8a2ded6304b19b4f5`; llama.cpp revision `5cdadfc326163ed1fa66cf609fb1761f7928900c`.
- CPU only, context 4096, generation threads 2, prompt threads 4, one slot. Temperature 0.1, top_k 50, repeat_penalty 1.05, seed 1234, max_tokens 384; baseline sampling unchanged.
- Harness: `benchmark_extraction.py`; three repetitions, shuffled seed 20261014, concurrency one, separately recorded/excluded warm-up per run. Durable JSONL and CSV; health/slot draining before requests and after uncertain failures. Resume rejects changed settings instead of mixing runs.
- Each manifest freezes case selection, source/config/model/binary hashes and current `/props` runtime settings/template. Each row preserves raw output, normalized calls, scores, error fields, wall time, token timings and resource observations.

## Results (warm-up excluded)

| Stratum | Trials | Tools exact | Required args | All args / strict success | HTTP/validation errors | HTTP p50 | HTTP p95 |
|---|---:|---:|---:|---:|---:|---:|---:|
| One-tool control | 3 | 3 | 3 | 3 | 0 | 2.77s | 2.87s |
| Primary simple, full catalog | 63 | 60 | 57 | 51 | 0 | 11.84s | 13.20s |
| Compound (`local-07`) | 3 | 3 | 3 | 0 | 0 | 14.06s | 14.09s |
| Negation (`local-08`) | 3 | 3 | 3 | 3 | 0 | 11.65s | 11.80s |
| Typos (`local-24`) | 3 | 0 | 0 | 0 | 0 | 13.12s | 13.42s |
| Distractor/compound (`local-25`) | 3 | 3 | 3 | 3 | 0 | 13.53s | 13.83s |

Primary IDs are `local-01`–`local-06` and `local-09`–`local-23`: 21 single-command requests covering all 15 tools. Call count was correct in all 63 primary trials. Tool accuracy was 95.2%; required-argument accuracy 90.5%; strict all-argument accuracy 81.0%. Secondary strata are not included in that headline. Percentiles use the median and nearest-rank p95.

All **81 recorded responses** (78 measured plus three warm-ups) parsed, passed the calls-only schema and independent application validation; none were truncated. This is not semantic correctness: 18 measured responses still failed strict extraction scoring.

### Primary mismatches (each failed all three repetitions)

| Case | Expected | Observed | Interpretation |
|---|---|---|---|
| `local-02` | Reminder task titled `back up Postgres`, no due text | Title `Backup Postgres`, invented `due_text` such as `Please perform a backup of the Postgres service.` | Correct task tool, but required title mismatch and unsupported due information. No backup action was emitted. |
| `local-13` | `due_text: tomorrow` | `due_text: due tomorrow` | Required arguments correct; strict optional-field representation mismatch. No post-hoc variant credit. |
| `local-14` | `due_text: October 20` (or predeclared variant) | `due_text: Due October 20` | Required arguments correct; strict optional-field representation mismatch. No post-hoc variant credit. |
| `local-23` | `storage_link` for `photos/holiday.jpg`, expiry 900 seconds | `url_save` for invented `https://example.com/photos/holiday.jpg` into `documents` | Wrong action and fabricated URL/bucket selection; passes schema/entity validation. |

### Secondary mismatches

- Compound request: correct light and timer calls, but adds timer label `10-minute timer` although no label was requested. Required arguments succeed; strict all-argument matching fails in all repetitions.
- Typo request `Trun on the bedroom ligths.`: emits light **off** plus brightness **0**, rather than light on. Adds an unwanted brightness action in all repetitions; not merely a spelling/formatting failure.
- The tested negation and distractor/compound requests succeed in all repetitions; one example of each is insufficient to claim robustness for those categories.

## Latency and resources

The control's excluded first request took 8.51s; the full-catalog primary warm-up took 24.53s. Primary prompts contained 1282–1294 tokens. Measured requests reused 768–1280 cached tokens; these latencies are not cold-start estimates. The primary median generation speed was 16.74 tokens/s. Peak observed inference RSS in the primary run was 1,415,290,880 bytes (about 1.32 GiB). System observations are snapshots, not isolated inference CPU utilization measurements.

The original routing benchmark and this experiment differ in task, prompt, input envelope and measured subset. Their headline accuracies are not a controlled one-variable comparison. No evidence here establishes a quantization, template or cache defect.

## Verification and artifacts

- `.venv/bin/pytest -q`: **52 passed**, same existing Starlette/AnyIO deprecation warning. `pytest.ini` now includes `test_extraction.py` in normal discovery.
- Independently reparsed all 81 raw outputs, validated their schema and semantic restrictions, reconstructed normalized calls and reproduced every saved tool/argument/success score with the frozen evaluator.
- Rechecked all frozen input hashes and every source/config/model/binary hash recorded in all three manifests; all matched.
- `results/extraction_{control,primary,secondary}.jsonl`: authoritative individual responses.
- Matching `.csv`, `.manifest.json` and `.summary.json` files: exported rows, frozen setup and aggregate counts.
- `logs/extraction_inference.log`, `logs/extraction_application.log`, `logs/extraction_application_full.log`: separate runtime logs. Original logs/results were not overwritten.

## Reproduction

Check ports 8081 and 8083 are free. Start inference in one terminal:

```bash
vendor/llama.cpp/build/bin/llama-server \
  -m models/LFM2.5-1.2B-Instruct-Q4_K_M.gguf \
  --host 127.0.0.1 --port 8081 -ngl 0 -c 4096 -t 2 -tb 4 -np 1 \
  --slots --temp 0.1 --top-k 50 --repeat-penalty 1.05
```

Start the control app in another terminal:

```bash
EXTRACTION_CATALOG=light_power .venv/bin/uvicorn extraction_server:app \
  --host 127.0.0.1 --port 8083 --workers 1
```

After `/health` reports ready, run:

```bash
.venv/bin/python benchmark_extraction.py --mode control --output results/extraction_control_repeat.jsonl
```

Stop only the control app, restart it with `EXTRACTION_CATALOG=full`, then run:

```bash
.venv/bin/python benchmark_extraction.py --mode primary --output results/extraction_primary_repeat.jsonl
.venv/bin/python benchmark_extraction.py --mode secondary --output results/extraction_secondary_repeat.jsonl
```

Use fresh filenames for new measurements; matching existing files are resumed, not rerun. Per-process resource observations require corresponding `logs/extraction_inference.pid` and `logs/extraction_application.pid`; without them, the harness still records system memory/CPU snapshots. Original `start.sh` and `stop.py` are not extraction lifecycle commands. Stop the foreground processes with Ctrl-C when finished.

## Recommended next experiment

Do not add a classifier yet: the observed boundary includes genuinely simple requests that produce valid but incorrect calls. First use development-only, one-change-at-a-time adjustments targeting unsupported optional fields and storage-link tool selection, preserving these results as the frozen reference. Six due-prefix misses are representation-sensitive, but the reminder and storage errors are not cured by relaxing scoring. Reserve unseen requests before further tuning or generalization claims. No prompt tuning or alternative-runtime/precision ablation was performed in this session.
