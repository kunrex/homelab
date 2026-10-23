"""Calls-only BitNet prompt and validation; no action execution or route prediction."""
import copy
import json
from jsonschema import Draft202012Validator
from contract import CONTEXT, OUTPUT_SCHEMA, ROOT, TOOLS, validate_result
from needle_adapter import score, system_facts

PROMPT = (ROOT / 'prompts/bitnet_extraction.md').read_text()
SCHEMA = {
    'type':'object',
    'properties':{'calls':{
        'type':'array', 'maxItems':3,
        'items':copy.deepcopy(OUTPUT_SCHEMA['properties']['calls']['items'])
    }},
    'required':['calls'], 'additionalProperties':False
}
# Native grammar cannot parse \\S; independent validation retains the original URL rule.
for variant in SCHEMA['properties']['calls']['items']['oneOf']:
    if variant['properties']['name']['const'] == 'url_save':
        del variant['properties']['arguments']['properties']['url']['pattern']


def messages(case):
    system = PROMPT + '\nFACTS: ' + system_facts(case)
    system += '\nTOOL REGISTRY (JSON):\n' + json.dumps(TOOLS, separators=(',', ':'))
    return [{'role':'system', 'content':system}, {'role':'user', 'content':case['text']}]


def payload(case):
    return {'messages':messages(case), 'temperature':0, 'seed':1234, 'max_tokens':512,
            'stream':False, 'cache_prompt':True,
            'response_format':{'type':'json_schema', 'json_schema':{
                'name':'extraction', 'strict':True, 'schema':SCHEMA}}}


def translate(raw):
    value = json.loads(raw)
    Draft202012Validator(SCHEMA).validate(value)
    if not value['calls']:
        return {'state':'abstained', 'result':None}
    result = validate_result(json.dumps({
        'route':'local', 'calls':value['calls'],
        'reason':'BitNet dry-run validation adapter', 'question':None
    }), CONTEXT)
    return {'state':'accepted', 'result':result.model_dump()}


def completion_text(body):
    choice = body['choices'][0]
    if choice['finish_reason'] != 'stop':
        raise ValueError('Incomplete completion: ' + str(choice['finish_reason']))
    return choice['message']['content']
