"""Separate dry-run calls-only API; no routing decision or tool execution."""
import asyncio
import hashlib
import json
import os
import time
from pathlib import Path
import httpx
from fastapi import FastAPI
from fastapi.responses import JSONResponse
from jsonschema import Draft202012Validator
from contract import ClassifyRequest, CONTEXT, OUTPUT_SCHEMA, TOOLS, validate_result

ROOT = Path(__file__).resolve().parent
PROMPT = (ROOT / 'prompts/tool_extraction.md').read_text()
CONFIG = json.loads((ROOT / 'results/config.json').read_text())
INFERENCE = os.environ.get('INFERENCE_URL', 'http://127.0.0.1:8081')
CATALOG_MODE = os.environ.get('EXTRACTION_CATALOG', 'full')
if CATALOG_MODE not in ['full', 'light_power']:
    raise ValueError('EXTRACTION_CATALOG must be full or light_power')
CATALOG = TOOLS if CATALOG_MODE == 'full' else [t for t in TOOLS if t['name'] == 'light_power']
SCHEMA = {
    'type':'object',
    'properties':{'calls':{
        'type':'array', 'maxItems':3,
        'items':{'oneOf':[s for s in OUTPUT_SCHEMA['properties']['calls']['items']['oneOf']
                         if s['properties']['name']['const'] in {t['name'] for t in CATALOG}]}
    }},
    'required':['calls'], 'additionalProperties':False
}
# Same predefined facts for every request; no expected-label-based context.
FACTS = {k:v for k,v in CONTEXT.items() if k != 'device_aliases'}
SYSTEM = PROMPT + '\nTOOL REGISTRY (JSON):\n' + json.dumps(CATALOG, separators=(',', ':'))
SYSTEM += '\nKNOWN ENTITIES (JSON):\n' + json.dumps(FACTS, separators=(',', ':'))
PROMPT_HASH = hashlib.sha256(SYSTEM.encode()).hexdigest()
app = FastAPI(title='Dry-run tool extraction')
lock = asyncio.Lock()
busy = False

def messages(req):
    return [
        {'role':'system', 'content':SYSTEM + '\nReference time: ' + req.reference_time.isoformat() + '; timezone: ' + req.timezone},
        {'role':'user', 'content':req.text}
    ]

def validate_extraction(raw):
    value = json.loads(raw)
    Draft202012Validator(SCHEMA).validate(value)
    # Explicit adapter-generated local envelope, never a measured route.
    adapted = {'route':'local', 'calls':value['calls'], 'reason':'extraction validation adapter', 'question':None}
    result = validate_result(json.dumps(adapted), CONTEXT)
    return {'calls':[c.model_dump() for c in result.calls]}

@app.get('/health')
async def health():
    try:
        async with httpx.AsyncClient(timeout=2) as client:
            response = await client.get(INFERENCE + '/health')
        ready = response.status_code == 200
    except httpx.HTTPError:
        ready = False
    return {'status':'ok' if ready else 'inference_unavailable', 'busy':busy,
            'prompt_hash':PROMPT_HASH, 'inference_url':INFERENCE, 'catalog':CATALOG_MODE,
            'schema_constrained':True, 'dry_run':True}

@app.post('/extract')
async def extract(req: ClassifyRequest):
    global busy
    async with lock:
        busy = True
        raw = None
        runtime = {'inference_url':INFERENCE, 'parameters':{k:CONFIG[k] for k in ['temperature','top_k','repeat_penalty','max_tokens','seed']}}
        start = time.monotonic()
        body = {'result':None, 'raw_output':None, 'error':None, 'error_kind':None,
                'runtime':runtime, 'prompt_hash':PROMPT_HASH}
        try:
            # Context overrides would invalidate the fixed factual prompt.
            if req.context.model_dump() != CONTEXT:
                raise ValueError('Extraction uses fixed mock context')
            payload = {'messages':messages(req), **runtime['parameters'], 'stream':False,
                       'response_format':{'type':'json_schema','json_schema':{'name':'extraction','strict':True,'schema':SCHEMA}}}
            async with httpx.AsyncClient(timeout=180) as client:
                response = await client.post(INFERENCE + '/v1/chat/completions', json=payload)
            if response.status_code != 200:
                raw = response.text
                runtime['upstream_status'] = response.status_code
                raise RuntimeError('Inference HTTP ' + str(response.status_code))
            data = response.json()
            raw = data['choices'][0]['message']['content']
            runtime.update({k:data.get(k) for k in ['usage','timings','model','id']})
            runtime['finish_reason'] = data['choices'][0].get('finish_reason')
            if runtime['finish_reason'] == 'length':
                raise RuntimeError('Generation truncated at token limit')
            try:
                body['result'] = validate_extraction(raw)
            except Exception as e:
                body.update(error=str(e), error_kind='validation')
                return JSONResponse(status_code=422, content=body | {'raw_output':raw, 'runtime':runtime | {'duration_seconds':time.monotonic()-start}})
            return body | {'raw_output':raw, 'runtime':runtime | {'duration_seconds':time.monotonic()-start}}
        except Exception as e:
            body.update(error=str(e), error_kind='generation')
            return JSONResponse(status_code=502, content=body | {'raw_output':raw, 'runtime':runtime | {'duration_seconds':time.monotonic()-start}})
        finally:
            busy = False
