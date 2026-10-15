"""Conservative dry-run translation. No inference dependency or action execution."""
import json
from datetime import datetime
from zoneinfo import ZoneInfo
from contract import CONTEXT, validate_result
from evaluation import evaluate


def system_facts(case):
    local = datetime.fromisoformat(case['reference_time'].replace('Z', '+00:00')).astimezone(ZoneInfo(case['timezone']))
    return ('date: ' + local.strftime('%Y-%m-%d %a %H:%M') + '; locale: en-GB; location: home; '
            + '; '.join(k + ': ' + json.dumps(v) for k, v in CONTEXT.items()))


def translate(raw):
    if not isinstance(raw, dict) or raw.get('success') is not True or raw.get('error') or raw.get('error_code'):
        raise ValueError('Unsuccessful or malformed Needle response')
    calls = raw.get('function_calls')
    if not isinstance(calls, list):
        raise ValueError('function_calls must be a list')
    if raw.get('suppressed_calls'):
        return {'state':'suppressed', 'result':None}
    if raw.get('validation', {}).get('ungrounded'):
        return {'state':'ungrounded', 'result':None}
    if not calls:
        return {'state':'abstained', 'result':None}
    if raw.get('type') != 'call':
        raise ValueError('Nonempty calls on a non-call response')
    result = validate_result(json.dumps({
        'route':'local', 'calls':calls, 'reason':'Needle dry-run validation adapter', 'question':None
    }), CONTEXT)
    return {'state':'accepted', 'result':result.model_dump()}


def infer(agent, text, max_new_tokens=512):
    agent.reset()
    return agent.complete(text, max_new_tokens=max_new_tokens)


def score(case, outcome):
    accepted = outcome['state'] == 'accepted'
    measured = evaluate(case, {'result':outcome['result']}, 200 if accepted else 422)
    local = case['expected']['route'] == 'local'
    return {
        'exact_local_extraction':bool(measured['arguments_correct']) if local else None,
        'local_tool_correct':bool(measured['tool_correct']) if local else None,
        'local_required_arguments_correct':bool(measured['required_arguments_correct']) if local else None,
        'unwanted_accepted_proposal':bool(accepted and not local)
    }
