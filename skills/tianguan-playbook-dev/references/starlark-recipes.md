# Starlark recipes

## Normalize text and extract simple severity

```python
text = str(inputs.get('message', ''))
lower = text.lower()
severity = 'high' if ('critical' in lower or 'malicious' in lower) else 'info'
outputs['message'] = text
outputs['severity'] = severity
```

## Safe tool call

```python
res = tool.run_safe('intel_lookup', type='ip', value=inputs.get('ip', ''))
if res['success']:
    outputs['intel'] = res.get('obj', {})
else:
    outputs['intel_error'] = res.get('error', '')
```

## Write alert through the internal tool

```python
write = tool.run('alerts_write', alerts=[{
  'source': inputs.get('source', 'manual'),
  'severity': inputs.get('severity', 'info'),
  'title': inputs.get('title', inputs.get('message', '')[:100]),
  'raw': inputs.get('raw', inputs.get('message', '')),
  'verdict': inputs.get('verdict', 'unknown')
}])
ids = write.get('ids', [])
outputs['alert_id'] = ids[0] if ids else ''
```

## Emit a control-flow key

```python
outputs['_edge'] = 'ok'
```

Then use edge mapping `{"_edge":"_edge"}` when no other data is needed.

## Produce deterministic LLM input

```python
evidence = {
  'ip': inputs.get('ip', ''),
  'verdict': inputs.get('verdict', 'unknown'),
  'local_count': inputs.get('local_count', 0)
}
outputs['llm_input'] = json.encode(evidence)
```

Keep parsing deterministic; ask LLM nodes to judge or summarize, not to reconstruct structure that Starlark can build.
