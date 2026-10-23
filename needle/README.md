# Local CPU command router (dry run)

LiquidAI/LFM2.5-1.2B-Instruct Q4_K_M, llama.cpp, FastAPI and a 50-case synthetic benchmark. No returned tools are executed; there is no shell tool, service connector or URL-fetch tool implementation.

## Setup

All dependencies and build artifacts are project-local. The two official model cards and licenses are archived under `results/`. Work from `/mnt/persistent/workspace/homelab/needle` (the physical cwd may resolve through a workspace symlink).

```bash
cd /mnt/persistent/workspace/homelab/needle
python3 -m venv .venv
.venv/bin/pip install -r requirements.lock
mkdir -p vendor models logs
# Skip clone if the recorded checkout already exists.
git clone https://github.com/ggml-org/llama.cpp.git vendor/llama.cpp
git -C vendor/llama.cpp checkout 5cdadfc326163ed1fa66cf609fb1761f7928900c
cmake -S vendor/llama.cpp -B vendor/llama.cpp/build -G Ninja \
  -DGGML_CUDA=OFF -DGGML_VULKAN=OFF -DGGML_METAL=OFF -DGGML_SYCL=OFF \
  -DLLAMA_CURL=OFF -DLLAMA_BUILD_TESTS=OFF -DLLAMA_BUILD_EXAMPLES=OFF
cmake --build vendor/llama.cpp/build --target llama-server -j 2
.venv/bin/python - <<'PY'
import urllib.request
urllib.request.urlretrieve('https://huggingface.co/LiquidAI/LFM2.5-1.2B-Instruct-GGUF/resolve/8ed288026e23958ad9dfa92d53ed773a8eee7125/LFM2.5-1.2B-Instruct-Q4_K_M.gguf','models/LFM2.5-1.2B-Instruct-Q4_K_M.gguf')
PY
sha256sum models/LFM2.5-1.2B-Instruct-Q4_K_M.gguf
```

Expected checksum: `b1b3de114215d9507409a662a501a631095a479a419584e8a2ded6304b19b4f5`.
`prepare_data.py` is the original dataset authoring script; **do not rerun it to modify frozen labels during evaluation**. `data/freeze.json` hashes registry, context, cases and evaluation rules. Case variants and defaults were chosen before inference.

## Needle 3 dry-run benchmark

This is a separate development-only tool extractor, not the LFM router or a four-route classifier. It executes no tools. See [the benchmark contract](results/needle_protocol.md) and [measured results](results/needle_report.md).

```bash
python3 -m venv .venv-needle
.venv-needle/bin/pip install -r requirements-needle.lock
.venv-needle/bin/pytest -q
NEEDLE_TELEMETRY=0 DO_NOT_TRACK=1 .venv-needle/bin/python benchmark_needle.py \
  --output results/needle_development_rerun.jsonl
```

Use a fresh `needle_*.jsonl` filename for each run. The harness refuses existing outputs and records runtime/model hashes; dependency pins alone do not pin downloaded engine/weights. Keep the original `.venv`, frozen fixtures and LFM results unchanged.

## BitNet dry-run benchmark

Microsoft BitNet b1.58 2B4T is tested separately on the same development-only extraction task as Needle, not the original four-route LFM test. No tools execute. See [setup and compatibility corrections](results/bitnet_setup.md), [the contract](results/bitnet_protocol.md) and [results](results/bitnet_report.md).

After provisioning the pinned runtime/model/tokenizer:

```bash
python3 -m venv .venv-bitnet
.venv-bitnet/bin/pip install -r requirements-bitnet.lock
.venv-bitnet/bin/pytest -q
.venv-bitnet/bin/python benchmark_bitnet.py --output results/bitnet_development_rerun.jsonl
```

The harness starts/stops its own localhost CPU server on port 8084, checks the official template/tokenization and refuses existing output files. This measured configuration returned empty calls on every trial; see the report before considering it for routing.

## Start / stop

```bash
PROMPT=prompts/v2.md bash start.sh
# Inference: http://127.0.0.1:8081 ; application: http://127.0.0.1:8082
.venv/bin/python stop.py
```

`start.sh` checks both ports are available, uses zero GPU layers, 4096 context, two generation threads, four prompt threads, and one slot. It writes only the started server PIDs under `logs/`. Do not rerun start while these servers are running. `stop.py` verifies PID cwd/command identity and never kills unrelated services.

Equivalent separate foreground commands:

```bash
vendor/llama.cpp/build/bin/llama-server \
  -m models/LFM2.5-1.2B-Instruct-Q4_K_M.gguf \
  --host 127.0.0.1 --port 8081 -ngl 0 -c 4096 -t 2 -tb 4 -np 1 \
  --slots --temp 0.1 --top-k 50 --repeat-penalty 1.05
PROMPT=prompts/v2.md .venv/bin/uvicorn server:app --host 127.0.0.1 --port 8082 --workers 1
```

## API

```bash
curl http://127.0.0.1:8082/health
curl http://127.0.0.1:8082/tools
curl -s http://127.0.0.1:8082/classify -H 'Content-Type: application/json' \
  -d '{"text":"Turn on the study lights and start a ten-minute timer.","reference_time":"2026-10-14T15:00:00Z","timezone":"Europe/London"}'
```

Request fields: text, timezone (validated IANA name), timezone-aware reference_time, optional typed context overrides. Defaults are `mock_context.json`. Response envelope separates `result` (route/calls/reason/question), `raw_output`, `runtime`, `prompt_hash`, and explicit `error`/`error_kind`. Model validation errors return HTTP 422; inference errors return 502. Request-schema errors also return 422. Exactly one model inference is used, with JSON-schema constrained output; route/entity/argument validation is independent. The runtime warns that the URL regex `\\S` is unsupported in its grammar and permits any string there; the Python validator still enforces the URL pattern. Schema validity does not imply semantic correctness. The application serializes inference and keeps its lock after a client timeout until upstream finishes. The benchmark checks both application and inference slot idleness before sending another request, or stops if it cannot establish idleness.

## Tests / benchmark / report

```bash
.venv/bin/pytest -q
.venv/bin/python benchmark.py --timeout 60 --repetitions 3 --split all --output results/rerun.jsonl
.venv/bin/python report.py  # regenerate the original experiment report
```

The above benchmark measures the currently loaded final prompt and resumes matching completed rerun samples. Use a different output filename for another distinct run; do not mix altered expectations or new prompts into the original baseline file. `report.py` summarizes the original baseline/development/final-held-out files, not arbitrary reruns. Originally v1 was started with `PROMPT=prompts/v1.md bash start.sh`, followed by `benchmark.py --output results/baseline.jsonl` and `experiment.py`. The orchestrator evaluated v2 on development only, froze the selection, and ran held-out; rerunning it preserves the existing frozen decision and resumes final measurements. Ordering is shuffled reproducibly with seed 20261014, concurrency one. Each run writes a configuration manifest; JSONL is flushed/fsynced after every sample and CSV exported. Warm-up is separate. Interrupted timeout samples remain failures, never silently retried as successes. Missing or malformed model output is not counted as escalation.

`results/report.md` documents baseline/final prompt selection, separate development/held-out results, failures and limitations. Measured final held-out full-request success was **2/105 (1.9%)**, validated route accuracy **6/105 (5.7%)**, and warm HTTP latency p50 **19.781s** / p95 **23.228s**. This configuration is not recommended for practical routing. All 32 project tests pass; pytest.ini scopes collection to the project tests rather than vendored llama.cpp suites. One development-only prompt revision was tried. `final_prompt.json` identifies the selected version: if v2 wins it has a separate 105-request final held-out run; if v1 wins its baseline held-out measurements are reused. `experiment.py` automates that selection without using held-out outcomes. `results/revision_history.json` and `results/final_prompt.json` record the decision and hash. Latency percentiles use nearest-rank, include failures, exclude warm-up. Human semantic review flags remain failures. No cloud judge was used.

This is a synthetic dry-run prototype, not evidence of production reliability. Keep deterministic validation and human approval before considering real service integrations.
