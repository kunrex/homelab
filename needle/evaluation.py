"""Frozen deterministic comparisons; mismatches never receive semantic credit."""
import json
from contract import REGISTRY

def normalize(value,key=''):
    if isinstance(value,str):
        return value.strip() if key in ['url','object'] else ' '.join(value.split()).casefold()
    if isinstance(value,dict): return {k:normalize(v,k) for k,v in sorted(value.items())}
    if isinstance(value,list): return [normalize(v) for v in value]
    return value

def canonical_calls(calls):
    prepared=[]
    for call in calls:
        args=call['arguments'].copy()
        for key, spec in REGISTRY.get(call['name'],{}).get('parameters',{}).get('properties',{}).items():
            if key not in args and 'default' in spec: args[key]=spec['default']
        prepared.append(normalize({'name':call['name'],'arguments':args}))
    return sorted(prepared,key=lambda c:json.dumps(c,sort_keys=True))

def evaluate(case,body,status):
    expected=case['expected']
    result=body.get('result') if isinstance(body,dict) else None
    valid=status==200 and bool(result) and not body.get('error')
    pred=result.get('route') if valid else 'error'
    route_ok=valid and pred==expected['route']
    actual=result.get('calls',[]) if valid else []
    tool_ok=bool(route_ok and sorted(c['name'] for c in actual)==sorted(c['name'] for c in expected['calls']))
    variants=[expected['calls']]+expected['variants']
    args_ok=bool(tool_ok and any(canonical_calls(actual)==canonical_calls(v) for v in variants))
    def required_only(calls):
        return [{'name':c['name'],'arguments':{k:v for k,v in c['arguments'].items() if k in REGISTRY[c['name']]['parameters']['required']}} for c in calls]
    required_ok=bool(tool_ok and any(canonical_calls(required_only(actual))==canonical_calls(required_only(v)) for v in variants))
    question_ok=expected['route']!='clarify' or bool(route_ok and result.get('question') and any(t in normalize(result['question']) for t in expected['question_terms']))
    return {'predicted_route':pred,'route_correct':bool(route_ok),'tool_correct':tool_ok,'arguments_correct':args_ok,'required_arguments_correct':required_ok,'question_correct':question_ok,'full_success':bool(route_ok and args_ok and question_ok),'review_required':bool(tool_ok and not args_ok),'call_count_correct':bool(valid and len(actual)==len(expected['calls']))}
