#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p logs
# Do not start duplicates or alter services already listening on these ports.
.venv/bin/python - <<'PY'
import socket
for port in (8081,8082):
    with socket.socket() as s:
        s.bind(('127.0.0.1',port))
PY
nohup vendor/llama.cpp/build/bin/llama-server \
  -m models/LFM2.5-1.2B-Instruct-Q4_K_M.gguf \
  --host 127.0.0.1 --port 8081 -ngl 0 -c 4096 -t 2 -tb 4 -np 1 \
  --slots --temp 0.1 --top-k 50 --repeat-penalty 1.05 \
  > logs/inference.log 2>&1 &
echo $! > logs/inference.pid
.venv/bin/python - <<'PY'
import time, urllib.request
for _ in range(120):
    try:
        with urllib.request.urlopen('http://127.0.0.1:8081/health',timeout=2) as r:
            if r.status==200: break
    except Exception: time.sleep(1)
else: raise SystemExit('Inference did not become ready; inspect logs/inference.log')
PY
nohup .venv/bin/uvicorn server:app --host 127.0.0.1 --port 8082 --workers 1 > logs/application.log 2>&1 &
echo $! > logs/application.pid
printf 'Inference PID %s; application PID %s\n' "$(<logs/inference.pid)" "$(<logs/application.pid)"
