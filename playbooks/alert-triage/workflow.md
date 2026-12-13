# alert-triage

Default local intake playbook for syslog or webhook alerts. It normalizes the inbound fields, looks up the first extracted IP through the cached threat-intel fast path, and writes the structured alert with the merged verdict. The listener binds localhost UDP port 5514 by default; edit the workflow trigger if your devices use another address or TCP.
