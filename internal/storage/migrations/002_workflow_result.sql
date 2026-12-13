-- 002_workflow_result: persist final terminal payload for workflow runs.
ALTER TABLE workflow_executions ADD COLUMN result_json TEXT;
