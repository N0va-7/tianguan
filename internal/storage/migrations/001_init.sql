-- 001_init: full V1 schema, docs/SPEC.md §2.

CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  username TEXT UNIQUE NOT NULL,
  password_bcrypt TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS login_sessions (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id),
  token_hash TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS api_tokens (
  id TEXT PRIMARY KEY,
  name TEXT UNIQUE NOT NULL,
  token_hash TEXT NOT NULL,
  created_at TEXT NOT NULL,
  last_used_at TEXT
);

CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL DEFAULT '',
  agent TEXT NOT NULL,
  case_id TEXT REFERENCES cases(id),
  workdir TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'idle',
  usage_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  role TEXT NOT NULL,
  seq INTEGER NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS parts (
  id TEXT PRIMARY KEY,
  message_id TEXT NOT NULL REFERENCES messages(id),
  seq INTEGER NOT NULL,
  type TEXT NOT NULL,
  content_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS alerts (
  id TEXT PRIMARY KEY,
  source TEXT NOT NULL,
  occurred_at TEXT,
  received_at TEXT NOT NULL,
  severity TEXT,
  title TEXT NOT NULL DEFAULT '',
  raw TEXT NOT NULL,
  fields_json TEXT NOT NULL DEFAULT '{}',
  verdict TEXT,
  confidence REAL,
  workflow_run_id TEXT,
  case_id TEXT REFERENCES cases(id),
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS alert_iocs (
  alert_id TEXT NOT NULL REFERENCES alerts(id),
  type TEXT NOT NULL,
  value TEXT NOT NULL,
  PRIMARY KEY (alert_id, type, value)
);
CREATE INDEX IF NOT EXISTS idx_alert_iocs_value ON alert_iocs(type, value);
CREATE INDEX IF NOT EXISTS idx_alerts_received ON alerts(received_at DESC);

CREATE TABLE IF NOT EXISTS intel_cache (
  ioc_type TEXT NOT NULL,
  ioc_value TEXT NOT NULL,
  provider TEXT NOT NULL,
  verdict_json TEXT NOT NULL,
  fetched_at TEXT NOT NULL,
  PRIMARY KEY (ioc_type, ioc_value, provider)
);

CREATE TABLE IF NOT EXISTS cases (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  severity TEXT NOT NULL DEFAULT 'medium',
  status TEXT NOT NULL DEFAULT 'open',
  summary TEXT NOT NULL DEFAULT '',
  tags_json TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  closed_at TEXT
);

CREATE TABLE IF NOT EXISTS case_events (
  id TEXT PRIMARY KEY,
  case_id TEXT NOT NULL REFERENCES cases(id),
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  detail_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS case_links (
  case_id TEXT NOT NULL REFERENCES cases(id),
  kind TEXT NOT NULL,
  ref_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (case_id, kind, ref_id)
);

CREATE TABLE IF NOT EXISTS workflow_executions (
  id TEXT PRIMARY KEY,
  workflow_id TEXT NOT NULL,
  trigger_type TEXT NOT NULL,
  status TEXT NOT NULL,
  inputs_json TEXT NOT NULL DEFAULT '{}',
  error TEXT,
  started_at TEXT NOT NULL,
  finished_at TEXT
);

CREATE TABLE IF NOT EXISTS workflow_node_runs (
  run_id TEXT NOT NULL REFERENCES workflow_executions(id),
  node_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  status TEXT NOT NULL,
  inputs_json TEXT,
  outputs_json TEXT,
  stdout TEXT,
  error TEXT,
  duration_ms INTEGER,
  PRIMARY KEY (run_id, node_id, seq)
);

CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  status TEXT NOT NULL,
  payload_json TEXT NOT NULL,
  result_json TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS ssh_audit (
  id TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  command_digest TEXT NOT NULL,
  caller_kind TEXT NOT NULL,
  caller_id TEXT NOT NULL,
  exit_code INTEGER,
  duration_ms INTEGER,
  created_at TEXT NOT NULL
);
