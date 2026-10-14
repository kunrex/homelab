"""Registry-generated contracts. No tool execution code exists."""
import copy
import json
from datetime import datetime
from pathlib import Path
from typing import Any, Literal
from zoneinfo import ZoneInfo
from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator
from jsonschema import Draft202012Validator

ROOT = Path(__file__).resolve().parent
TOOLS = json.loads((ROOT / 'tools.json').read_text())
REGISTRY = {t['name']: t for t in TOOLS}
CONTEXT = json.loads((ROOT / 'mock_context.json').read_text())

class MockContext(BaseModel):
    model_config = ConfigDict(extra='forbid')
    rooms: list[str] = Field(default_factory=lambda: CONTEXT['rooms'].copy())
    thermostat_rooms: list[str] = Field(default_factory=lambda: CONTEXT['thermostat_rooms'].copy())
    devices: list[str] = Field(default_factory=lambda: CONTEXT['devices'].copy())
    projects: list[str] = Field(default_factory=lambda: CONTEXT['projects'].copy())
    scenes: list[str] = Field(default_factory=lambda: CONTEXT['scenes'].copy())
    services: list[str] = Field(default_factory=lambda: CONTEXT['services'].copy())
    backup_services: list[str] = Field(default_factory=lambda: CONTEXT['backup_services'].copy())
    buckets: list[str] = Field(default_factory=lambda: CONTEXT['buckets'].copy())
    objects: dict[str, list[str]] = Field(default_factory=lambda: copy.deepcopy(CONTEXT['objects']))
    task_ids: list[int] = Field(default_factory=lambda: CONTEXT['task_ids'].copy())
    device_aliases: dict[str, list[str]] = Field(default_factory=lambda: copy.deepcopy(CONTEXT['device_aliases']))

class ClassifyRequest(BaseModel):
    model_config = ConfigDict(extra='forbid')
    text: str = Field(min_length=1, max_length=4000)
    reference_time: datetime
    timezone: str
    context: MockContext = Field(default_factory=MockContext)

    @field_validator('timezone')
    @classmethod
    def timezone_exists(cls, value):
        try: ZoneInfo(value)
        except Exception as e: raise ValueError('Unknown IANA timezone') from e
        return value

    @field_validator('reference_time')
    @classmethod
    def aware(cls, value):
        if value.utcoffset() is None: raise ValueError('reference_time must include timezone offset')
        return value

class Call(BaseModel):
    model_config = ConfigDict(extra='forbid', strict=True)
    name: str
    arguments: dict[str, Any]

class RoutingResult(BaseModel):
    model_config = ConfigDict(extra='forbid', strict=True)
    route: Literal['local','escalate','clarify','unsupported']
    calls: list[Call]
    reason: str = Field(min_length=1)
    question: str | None

    @model_validator(mode='after')
    def invariants(self):
        if not self.reason.strip(): raise ValueError('reason must be nonempty')
        if self.route == 'local':
            if not 1 <= len(self.calls) <= 3: raise ValueError('local needs one to three calls')
        elif self.calls: raise ValueError('non-local calls must be empty')
        if self.route == 'clarify':
            if not self.question or not self.question.strip(): raise ValueError('clarify needs question')
        elif self.question is not None: raise ValueError('question must be null unless clarify')
        return self

class ClassifyResponse(BaseModel):
    result: RoutingResult | None = None
    error: str | None = None
    error_kind: str | None = None
    raw_output: str | None = None
    runtime: dict[str, Any] = Field(default_factory=dict)
    prompt_hash: str

# Union permits every selected tool and every route, without enforcing successful calls.
OUTPUT_SCHEMA = {
    'type':'object','properties':{
        'route':{'type':'string','enum':['local','escalate','clarify','unsupported']},
        'calls':{'type':'array','maxItems':3,'items':{'oneOf':[
            {'type':'object','properties':{'name':{'const':t['name']},'arguments':t['parameters']},'required':['name','arguments'],'additionalProperties':False} for t in TOOLS
        ]}},
        'reason':{'type':'string','minLength':1},
        'question':{'type':['string','null']}
    },'required':['route','calls','reason','question'],'additionalProperties':False
}

ENTITY_FIELDS = {'room':'rooms','device':'devices','project':'projects','scene':'scenes','service':'services','bucket':'buckets','id':'task_ids'}
def validate_result(raw: str, context: dict) -> RoutingResult:
    result = RoutingResult.model_validate(json.loads(raw))
    for call in result.calls:
        if call.name not in REGISTRY: raise ValueError('Unknown tool: ' + call.name)
        schema = REGISTRY[call.name]['parameters']
        Draft202012Validator(schema).validate(call.arguments)
        for key, specification in schema['properties'].items():
            if key not in call.arguments and 'default' in specification:
                call.arguments[key] = specification['default']
        for field, collection in ENTITY_FIELDS.items():
            if field not in call.arguments: continue
            value = call.arguments[field]
            known = context[collection]
            if isinstance(value,str):
                matches = [x for x in known if isinstance(x,str) and ' '.join(x.split()).casefold()==' '.join(value.split()).casefold()]
                if len(matches)!=1: raise ValueError(f'Unknown/ambiguous {field}: {value}')
                call.arguments[field] = matches[0]
            elif value not in known: raise ValueError(f'Unknown {field}: {value}')
        a = call.arguments
        if call.name=='thermostat_temperature' and a['room'] not in context['thermostat_rooms']:
            raise ValueError('No thermostat in room')
        if call.name=='backup_request' and a['service'] not in context['backup_services']:
            raise ValueError('Service not backup-supported')
        if call.name=='storage_link':
            a['object'] = a['object'].strip()
            if a['object'] not in context['objects'].get(a['bucket'],[]):
                raise ValueError('Unknown object')
    return result
