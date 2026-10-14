import asyncio
import hashlib
import json
import os
import time
from pathlib import Path
import httpx
from fastapi import FastAPI
from fastapi.responses import JSONResponse
from contract import ClassifyRequest, ClassifyResponse, TOOLS, OUTPUT_SCHEMA, validate_result

ROOT = Path(__file__).resolve().parent
PROMPT_PATH = ROOT / os.environ.get('PROMPT', 'prompts/v1.md')
PROMPT = PROMPT_PATH.read_text()
PROMPT_HASH = hashlib.sha256(PROMPT.encode()).hexdigest()
INFERENCE = os.environ.get('INFERENCE_URL', 'http://127.0.0.1:8081')
CONFIG = json.loads((ROOT / 'results/config.json').read_text())
app = FastAPI(title='Dry-run CPU command router')
lock = asyncio.Lock()
busy = False

@app.get('/health')
async def health():
    try:
        async with httpx.AsyncClient(timeout=2) as client:
            response = await client.get(INFERENCE + '/health')
        ready = response.status_code == 200
    except httpx.HTTPError:
        ready = False
    return {'status':'ok' if ready else 'inference_unavailable','busy':busy,'prompt_hash':PROMPT_HASH,'inference_url':INFERENCE,'schema_constrained':True,'dry_run':True}

@app.get('/tools')
async def tools(): return TOOLS

def messages(req):
    return [{'role':'system','content':PROMPT+'\nTOOL REGISTRY (JSON):\n'+json.dumps(TOOLS,separators=(',',':'))},
            {'role':'user','content':json.dumps(req.model_dump(mode='json'),separators=(',',':'))}]

@app.post('/classify', response_model=ClassifyResponse)
async def classify(req: ClassifyRequest):
    global busy
    async with lock:
        busy = True
        raw = None
        runtime = {'inference_url':INFERENCE,'parameters':{k:CONFIG[k] for k in ['temperature','top_k','repeat_penalty','max_tokens','seed']}}
        start = time.monotonic()
        try:
            payload = {'messages':messages(req),'temperature':CONFIG['temperature'],'top_k':CONFIG['top_k'],'repeat_penalty':CONFIG['repeat_penalty'],'max_tokens':CONFIG['max_tokens'],'seed':CONFIG['seed'],'stream':False,
                       'response_format':{'type':'json_schema','json_schema':{'name':'router','strict':True,'schema':OUTPUT_SCHEMA}}}
            # One inference. Keep the slot locked even if the HTTP caller times out.
            async with httpx.AsyncClient(timeout=180) as client:
                response = await client.post(INFERENCE+'/v1/chat/completions',json=payload)
            if response.status_code!=200:
                runtime['upstream_status']=response.status_code
                raw=response.text
                raise RuntimeError('Inference HTTP '+str(response.status_code))
            data=response.json()
            raw=data['choices'][0]['message']['content']
            runtime.update({k:data.get(k) for k in ['usage','timings','model','id']})
            runtime['finish_reason']=data['choices'][0].get('finish_reason')
            runtime['duration_seconds']=time.monotonic()-start
            if runtime['finish_reason']=='length': raise RuntimeError('Generation truncated at token limit')
            try: result=validate_result(raw,req.context.model_dump())
            except Exception as e:
                return JSONResponse(status_code=422,content=ClassifyResponse(error=str(e),error_kind='validation',raw_output=raw,runtime=runtime,prompt_hash=PROMPT_HASH).model_dump())
            return ClassifyResponse(result=result,raw_output=raw,runtime=runtime,prompt_hash=PROMPT_HASH)
        except Exception as e:
            runtime['duration_seconds']=time.monotonic()-start
            return JSONResponse(status_code=502,content=ClassifyResponse(error=str(e),error_kind='generation',raw_output=raw,runtime=runtime,prompt_hash=PROMPT_HASH).model_dump())
        finally:
            busy=False
