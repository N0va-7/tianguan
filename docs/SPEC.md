# 天关(tianguan)技术规范(SPEC)

> 版本:v0.1
> 日期:2026-12-13
> 上游:[PRD.md](./PRD.md)/ [architecture.md](./architecture.md)
> 本文档是实现级**精确规范**:字段、类型、枚举、格式以此为准。架构文档说"为什么",本文档说"确切是什么"。

---

## 1. 通用约定

| 项 | 约定 |
|---|---|
| ID | ULID(26 字符 Crockford Base32);case 显示 ID 为 `C-` + ULID 后 10 位 |
| 时间 | 存储 UTC,RFC3339;API/CLI 输出 RFC3339(UTC,`Z` 结尾) |
| JSON | API 一律 `application/json; charset=utf-8`;字段 snake_case |
| 分页 | `?limit`(默认 50,最大 200)+ `?offset`;响应 `{items:[], total, limit, offset}` |
| 错误体 | `{"error":{"code":"string_enum","message":"人读","detail":{}}}`;HTTP status 语义化 |
| 版本 | API 路径不带版本,V1 期内兼容演进;破坏性变更走 `/api/v2` |

### 1.1 错误码枚举

| code | HTTP | 含义 |
|---|---|---|
| `unauthorized` | 401 | 未认证/token 无效 |
| `forbidden` | 403 | 权限不足(如 tool 被 ruleset 拒绝) |
| `not_found` | 404 | 资源不存在 |
| `conflict` | 409 | 状态冲突(如对已关闭 case 操作) |
| `invalid_argument` | 400 | 参数校验失败,detail 带字段级错误 |
| `busy` | 409 | session/资源忙 |
| `quota_exceeded` | 429 | LLM/情报额度或并发超限 |
| `upstream_error` | 502 | LLM/情报/SSH 上游失败 |
| `internal` | 500 | 未分类内部错误 |

---

## 2. 数据模型(SQLite DDL)

```sql
-- 认证
CREATE TABLE users (
  id TEXT PRIMARY KEY,            -- ULID
  username TEXT UNIQUE NOT NULL,
  password_bcrypt TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE login_sessions (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id),
  token_hash TEXT NOT NULL,       -- sha256 hex
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE api_tokens (
  id TEXT PRIMARY KEY,
  name TEXT UNIQUE NOT NULL,
  token_hash TEXT NOT NULL,       -- sha256 hex;原文仅创建时打印一次
  created_at TEXT NOT NULL,
  last_used_at TEXT
);

-- 会话
CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL DEFAULT '',
  agent TEXT NOT NULL,
  case_id TEXT REFERENCES cases(id),
  workdir TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'idle',     -- idle|busy|retry|aborted
  usage_json TEXT NOT NULL DEFAULT '{}',   -- {input_tokens,output_tokens,cost_usd}
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE messages (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  role TEXT NOT NULL,             -- user|assistant|tool|system
  seq INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE parts (
  id TEXT PRIMARY KEY,
  message_id TEXT NOT NULL REFERENCES messages(id),
  seq INTEGER NOT NULL,
  type TEXT NOT NULL,             -- text|tool_call|tool_result
  content_json TEXT NOT NULL,     -- 按 type 结构不同,见 §7.2
  created_at TEXT NOT NULL
);

-- 告警
CREATE TABLE alerts (
  id TEXT PRIMARY KEY,
  source TEXT NOT NULL,           -- syslog|webhook|manual|<device>
  occurred_at TEXT,               -- 告警声称时间(可空)
  received_at TEXT NOT NULL,
  severity TEXT,                  -- critical|high|medium|low|info|NULL(未定)
  title TEXT NOT NULL DEFAULT '',
  raw TEXT NOT NULL,              -- 原始报文/原文
  fields_json TEXT NOT NULL DEFAULT '{}',   -- 解析结构化字段
  verdict TEXT,                   -- malicious|suspicious|benign|unknown|NULL
  confidence REAL,
  workflow_run_id TEXT,
  case_id TEXT REFERENCES cases(id),
  created_at TEXT NOT NULL
);
CREATE TABLE alert_iocs (
  alert_id TEXT NOT NULL REFERENCES alerts(id),
  type TEXT NOT NULL,             -- ip|domain|hash|url
  value TEXT NOT NULL,
  PRIMARY KEY (alert_id, type, value)
);
CREATE INDEX idx_alert_iocs_value ON alert_iocs(type, value);
CREATE INDEX idx_alerts_received ON alerts(received_at DESC);

-- 情报缓存
CREATE TABLE intel_cache (
  ioc_type TEXT NOT NULL,
  ioc_value TEXT NOT NULL,
  provider TEXT NOT NULL,
  verdict_json TEXT NOT NULL,     -- §6 完整 Verdict
  fetched_at TEXT NOT NULL,
  PRIMARY KEY (ioc_type, ioc_value, provider)
);

-- 研判档案
CREATE TABLE cases (
  id TEXT PRIMARY KEY,            -- ULID;显示 C-xxxx
  title TEXT NOT NULL,
  severity TEXT NOT NULL DEFAULT 'medium',
  status TEXT NOT NULL DEFAULT 'open',   -- open|investigating|resolved|false_positive
  summary TEXT NOT NULL DEFAULT '',
  tags_json TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  closed_at TEXT
);
CREATE TABLE case_events (
  id TEXT PRIMARY KEY,
  case_id TEXT NOT NULL REFERENCES cases(id),
  actor TEXT NOT NULL,            -- user:<name>|agent:<name>|ext:<token-name>|system
  action TEXT NOT NULL,           -- create|update|comment|link
  detail_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);
CREATE TABLE case_links (
  case_id TEXT NOT NULL REFERENCES cases(id),
  kind TEXT NOT NULL,             -- alert|session|workflow_run|ssh_audit
  ref_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (case_id, kind, ref_id)
);

-- 工作流
CREATE TABLE workflow_executions (
  id TEXT PRIMARY KEY,
  workflow_id TEXT NOT NULL,
  trigger_type TEXT NOT NULL,     -- manual|cron|webhook|syslog
  status TEXT NOT NULL,           -- queued|running|done|error|cancelled
  inputs_json TEXT NOT NULL DEFAULT '{}',
  result_json TEXT,               -- 终节点 payload(多终节点时为 {"terminals": [...]})
  error TEXT,
  started_at TEXT NOT NULL,
  finished_at TEXT
);
CREATE TABLE workflow_node_runs (
  run_id TEXT NOT NULL REFERENCES workflow_executions(id),
  node_id TEXT NOT NULL,
  seq INTEGER NOT NULL,           -- 同节点可多次(loop)
  status TEXT NOT NULL,
  inputs_json TEXT,
  outputs_json TEXT,
  stdout TEXT,
  error TEXT,
  duration_ms INTEGER,
  PRIMARY KEY (run_id, node_id, seq)
);

-- 任务
CREATE TABLE tasks (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,             -- session_prompt|workflow_run
  status TEXT NOT NULL,           -- queued|running|done|error|cancelled
  payload_json TEXT NOT NULL,
  result_json TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

-- SSH 留痕
CREATE TABLE ssh_audit (
  id TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  command_digest TEXT NOT NULL,   -- sha256 hex;绝不保存命令原文
  caller_kind TEXT NOT NULL,      -- agent|workflow|cli
  caller_id TEXT NOT NULL,
  exit_code INTEGER,
  duration_ms INTEGER,
  created_at TEXT NOT NULL
);

CREATE TABLE schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at TEXT NOT NULL
);
```

文件侧(非 DB):`config.json`/`secrets.json`/`hosts.json`/agent YAML/skill/workflow.json,格式见 §8。

---

## 3. HTTP API 规范

base:`http://127.0.0.1:7717/api`(默认端口 **7717**,config `server.port` 可改)。除 `/health`、`/auth/login`、`/auth/bootstrap` 外全部要认证。

### 3.1 auth

| Method/Path | body → response | 说明 |
|---|---|---|
| POST `/auth/bootstrap` | `{username,password}` → `{created:true}` | 仅当 users 表为空;否则 409 |
| POST `/auth/login` | `{username,password}` → `{token}` + Set-Cookie | cookie `tianguan_session`,HttpOnly,7d |
| POST `/auth/logout` | - → `{}` | |
| GET `/auth/me` | - → `{username, auth_kind}` | auth_kind: login\|token |

### 3.2 session / message

| Method/Path | 说明 |
|---|---|
| GET `/session?limit&offset&case_id` | 列表 |
| POST `/session` | `{agent, title?, case_id?, workdir?}` → SessionInfo |
| GET `/session/{id}` | 详情(含 usage、status) |
| DELETE `/session/{id}` | 删除及消息 |
| POST `/session/{id}/prompt` | `{text, json_schema?, max_steps?, max_budget?, permission_mode?, allowed_tools?, disallowed_tools?, model?}` → 同步返回 final 或 `?wait=false` 异步入 task;**事件走 SSE** |
| POST `/session/{id}/abort` | 中断当前 run |
| GET `/session/{id}/messages` | 消息+parts 全量 |
| GET `/session/{id}/status` | `{status, is_processing, usage}` |

### 3.3 agent

| GET `/agent` | 列表(name/mode/delegatable/tools/description/来源) |
| GET `/agent/{name}` | 详情含生效 prompt 元数据 |
| POST `/agent/reload` | 手动热加载(通常自动) |

### 3.4 workflow

| Method/Path | 说明 |
|---|---|
| GET `/workflow` | 列表(扫描全部目录) |
| GET `/workflow/{id}` | 定义+运行态(listener 状态、cron 下次触发) |
| PUT `/workflow/{id}` | 创建/更新 `{workflow: {...}, markdown?}`;写文件+重载触发器 |
| DELETE `/workflow/{id}` | 删除文件与执行历史 |
| POST `/workflow/validate` | `{workflow}` → `{valid, errors[]}`;含 starlark compile 检查 |
| POST `/workflow/{id}/run` | `{inputs}` → `202 {run_id, workflow_id, status}`(异步) |
| POST `/workflow/{id}/trigger` | **webhook 入口**,body 即 inputs;响应同 run |
| GET `/workflow/run/{run_id}` | 执行详情+节点明细 |
| GET `/workflow/{id}/runs` | 历史列表 |
| POST `/workflow/test-node` | `{workflow|workflow_id, node_id, inputs}` → `{outputs, stdout, error, duration_ms}`(同步,不入 executions) |
| GET `/workflow/listeners` | syslog listener 状态一览 |

### 3.5 alert / intel / ioc(快路径,全部不过 LLM)

| Method/Path | 说明 |
|---|---|
| GET `/alert?severity&verdict&ioc&case_id&unhandled&limit&offset` | 查询(`unhandled=1` = verdict IS NULL) |
| GET `/alert/{id}` | 详情含 iocs、关联 |
| POST `/alert` | 手工录入(等价 webhook 直写,`{raw, fields?, severity?, title?}`) |
| GET `/alert/stats` | 总数/unhandled/severity/verdict/source 聚合 |
| GET `/intel/{type}/{value}?refresh=1` | type: ip\|domain\|hash\|url → 合并 Verdict 列表(每 provider 一条) |
| GET `/ioc/{value}/correlate` | 跨 intel_cache+alert_iocs+case 的关联报告 |

### 3.6 case

case 存储 ID 是完整 ULID;API/CLI 同时接受显示 ID `C-` + 末 10 位(冲突极少,若后缀不唯一会返回错误并要求使用完整 ID)。

| GET `/case?status&severity&limit&offset` / GET `/case/{id}` | 查询 |
| POST `/case` | `{title,severity?,summary?,tags?,links?}` |
| PATCH `/case/{id}` | `{status?,severity?,summary?,tags?}` |
| POST `/case/{id}/comment` | `{markdown}` 或 multipart 文件 |
| POST `/case/{id}/link` | `{kind, ref_id}`(幂等;kind: alert\|session\|workflow_run\|ssh_audit) |
| GET `/case/{id}/timeline` | case_events + case_links 关联对象摘要,时间序 |
| DELETE `/case/{id}` | 删除档案及其事件/链接;已关联 alert/session 的 case_id 置空 |

### 3.7 host / task / skill / event / admin / config

| Method/Path | 说明 |
|---|---|
| GET/POST/DELETE `/host` `/host/{name}` | 主机清单(secret_ref 永不回显明文) |
| POST `/host/{name}/exec` | `{command, timeout_s?, case_id?}` → `{success, stdout, stderr, exit_code, duration_ms, audit_id}` |
| POST `/host/{name}/script` | `{script, interpreter?, timeout_s?, case_id?}`;script 通过 stdin 传给解释器,默认 `/bin/sh -s` |
| GET `/task` `/task/{id}`、POST `/task/{id}/cancel` | 任务 |
| GET `/skill`、POST `/skill/install` `{source}`、DELETE `/skill/{name}`、GET `/skill/{name}` | 技能;详情含 body/references,`?reference=<path>` 可读单个引用文件 |
| GET `/event?channels=a,b` | **SSE**;事件信封见 §7.1。`GET /session/{id}/events` 是单 session 的便捷别名 |
| POST `/admin/api-token` `{name}` → `{token}`(**仅此处见原文**) ;GET `/admin/api-token` 列表;DELETE `/admin/api-token/{name}` | token 管理 |
| GET `/admin/audit/ssh?limit` | ssh_audit 查询 |
| GET `/config` / PATCH `/config` `{dotted.key:value}` | 配置(secret_ref 值掩码) |
| GET `/health` | `{"ok":true,"version":"..."}` 无鉴权 |

---

## 4. CLI 规范

### 4.1 全局

```
tianguan <cmd> [flags]
全局 flags:
  --server URL          默认 http://127.0.0.1:7717;env TIANGUAN_SERVER;否则 config client.server
  --token T             env TIANGUAN_API_TOKEN;否则 secrets 中 api_token
  --output-format F     text|json|stream-json(读命令默认 text,exec 默认 text)
  -o/--output FILE      部分命令:结果写文件
  --local               exec 专用:进程内运行时
  -v/--verbose          debug 日志(stderr)
```

**输出协议(硬约束)**:

1. `--output-format json`:stdout 仅一个 JSON 文档;错误时 stdout 为空、stderr 人读、退出码非 0,或 stdout 为 `{"success":false,"error":{...}}`(exec 类命令,见下)。
2. `stream-json`:stdout 逐行一个事件 JSON(信封同 §7.1);最后一行固定为结果对象。
3. text:人读表格/排版,**不作机器解析承诺**。
4. 退出码:`0` 成功;`1` 业务失败;`2` 参数/用法错;`3` 认证失败;`4` 服务端不可达。

### 4.2 exec(核心命令)

```
tianguan exec "<prompt>"      # "-" 从 stdin 读
  -C/--cd DIR                 工作目录(默认 .)
  --agent NAME                默认 sentinel
  --model provider/model      覆盖默认
  --session ID | --last       续会话(--last=该目录最近 session)
  --case ID                   关联研判档案
  --output-format text|json|stream-json
  --json-schema FILE          结构化输出约束
  --permission-mode MODE      default|dontAsk|acceptEdits|bypassPermissions
  --allowed-tools GLOBS       逗号分隔/可重复;收窄+预授权
  --disallowed-tools GLOBS    拒绝优先
  --max-steps N               默认 40
  --max-budget USD
  --wait / --wait=false       false 时返回 task_id 供轮询
  -o FILE                     最终文本写文件
```

**json 输出契约**(成功失败均退出码+stdout 一致):

```json
{
  "success": true,
  "result": "最终文本或结构化对象",
  "session_id": "01J...",
  "error": null,
  "usage": {"input_tokens": 0, "output_tokens": 0, "cost_usd": 0},
  "steps": 3
}
```

`--json-schema` 提供时 `result` 为对象(schema 校验失败则 success=false,error.code=`schema_validation`)。

### 4.3 其余命令树(与附录 A 对齐)

```
服务:  start stop restart status logs serve doctor version
会话:  session list|show|create|prompt|abort|delete
agent: agent list|show|reload
告警:  alert list|search|get|stats           # --ioc/--verdict/--severity/--unhandled
情报:  intel lookup <type> <value> [--provider p] [--refresh]
       ioc correlate <value>
工作流: workflow list|show|validate FILE|create|run ID [--inputs JSON|--inputs-file F] [--wait]
        workflow run-status RUN_ID|runs ID|test-node FILE NODE --inputs JSON|listeners
档案:  case list|show|create|update|comment|link|timeline|delete
主机:  host list|add|remove|show
       ssh exec HOST "cmd" [--timeout N] [--case ID]
       ssh run-script HOST [--file F|--script TEXT] [--interpreter CMD] [--case ID]
       ssh audit [--limit N]
任务:  task list|show|cancel
技能:  skill list|show|install SRC|remove NAME|status|export-adapter --dir D
事件:  events [--channels a,b] [--follow]
管理:  admin bootstrap|generate-api-token NAME|set-api-token TOKEN|tokens|revoke-token NAME
配置:  config get|set KEY VALUE|list
```

---

## 5. workflow.json 格式

```jsonc
{
  "name": "alert-triage",
  "description": "告警接入富化研判",
  "start": "extract",
  "permission_mode": "acceptEdits",  // 可选;workflow headless 工具权限,默认 acceptEdits
  "nodes": [
    {
      "id": "extract",
      "type": "starlark",
      "code": "# starlark 代码,读 inputs 写 outputs\nip = inputs.get('message', '')\noutputs['ip'] = ip",
      "timeout_s": 30
    },
    {
      "id": "enrich",
      "type": "tool",
      "tool_name": "intel_lookup",
      "tool_args": {"type": "ip", "value": "${ip}"},   // ${} 引用 inputs key
      "output_key": "intel"
    },
    {"id": "judge", "type": "llm",
     "prompt": "依情报判定:{{intel}};输出 JSON verdict",  // {{}} 模板引用 inputs
     "output_key": "verdict"},
    {"id": "sev_gate", "type": "branch", "select_key": "severity"},
    {"id": "persist", "type": "starlark", "join": true, "code": "..."}
  ],
  "edges": [
    {"from": "extract", "to": "enrich", "order": 0, "mapping": {"ip": "ip"}},
    {"from": "enrich", "to": "judge", "mapping": {"intel": "intel", "ip": "ip"}},
    {"from": "judge", "to": "sev_gate", "mapping": {"verdict": "verdict", "severity": "severity"}},
    {"from": "sev_gate", "to": "persist", "label": "high", "mapping": {"verdict": "verdict"}},
    {"from": "sev_gate", "to": "persist", "label": "", "mapping": {"verdict": "verdict"}}
  ],
  "triggers": [
    {"type": "syslog", "listen": "0.0.0.0:5514", "protocol": "udp", "format": "auto",
     "max_parallel": 5, "queue_size": 500},
    {"type": "webhook"},
    {"type": "cron", "schedule": "*/5 * * * *", "inputs": {}}
  ]
}
```

### 5.1 校验规则(validate 必查)

1. `start` 存在;node id 唯一;edge 端点存在。workflow id 不得使用 API 保留字 `run/validate/test-node/listeners`。
2. 每条 edge `mapping` 非空(纯控制流映射 `{"_edge": "_edge"}` 并上游补写该 key)。
3. `branch/loop` 必须有 `select_key`;空 label 边至多一条。
4. 非互斥多入边节点必须 `join: true`(互斥=全部来自同一 branch/loop 的不同 label)。
5. 节点类型必填字段:starlark/python→code;tool→tool_name;llm→prompt;http_request→method+url;subworkflow→workflow_id。
6. starlark `code` 须通过 compile;python 仅语法可选查。
7. `${}`/`{{}}` 引用合法性静态检查(best-effort,运行时缺失报错)。

### 5.2 运行时注入(starlark 节点)

| 名称 | 类型 | 说明 |
|---|---|---|
| `inputs` | dict(只读) | edge mapping + const 合并结果 |
| `outputs` | dict(可写) | 节点产出,写什么都可 JSON 序列化 |
| `tool.run(name, **kwargs)` | fn | 成功返回 output(常为 str);失败抛错 |
| `tool.run_safe(name, **kwargs)` | fn | 返回 `{"success","text","obj","error"}` 永不抛 |
| `llm.ask(prompt, model=None)` | fn | 返回 str |
| `json.encode/decode` | module | |
| `time.now/parse/format` | module;同时兼容 go.starlark 的 `parse_time`,`format(t, layout)` | |

**禁止**:无文件/网络/os 访问(沙箱);需 IO 一律走 tool(权限受控)。

如果 workflow run 的初始 inputs 含字符串 `case_id`,该值会作为 run 级上下文传给本 run 内所有工具调用,不要求每条 edge 映射它;workflow_run 本身会幂等写入 case_links,`case_comment`、`alerts_write`、`ssh_exec` 等工具也可据此自动归档/关联。

### 5.3 syslog trigger inputs

`type: syslog` 的 trigger 必须提供 `listen: host:port`;`protocol` 为 `udp|tcp`(默认 udp),`format` 为 `auto|raw|rfc3164|rfc5424`(默认 auto)。TCP V1 使用换行分帧;UDP 每个 datagram 一条消息。解析失败不会丢消息,按 `raw` 处理。

注入 workflow inputs 的关键字段:

| key | 说明 |
|---|---|
| `raw` / `message` | 原始报文 / 解析出的消息正文(无法解析时相同) |
| `format` | `rfc3164|rfc5424|raw` |
| `severity` | 按平台枚举映射的初判:critical/high/medium/low/info |
| `syslog_priority/syslog_facility/syslog_severity/syslog_severity_text` | 原始 syslog priority/facility/severity 数值与名称 |
| `hostname/app_name/proc_id/msg_id` | 可解析的 syslog 元数据 |
| `occurred_at/received_at` | 报文声称时间(若可解析)/平台接收时间,RFC3339 |
| `remote_addr` | 对端地址 |
| `iocs` | 本地提取出的 `[{type,value}]`;首个同类型 IOC 同时放在 `ip/domain/hash/url` 键 |

内置 `alert-triage` playbook 默认监听 `127.0.0.1:5514/udp`,链路为 normalize → branch → intel_lookup → alerts_write。

---

## 6. 情报与 verdict 契约

### 6.1 intel lookup 响应

```json
{
  "ioc": {"type": "ip", "value": "1.2.3.4"},
  "results": [
    {"provider": "virustotal", "verdict": "malicious", "score": 82.5,
     "tags": ["c2","mirai"], "cached": true, "fetched_at": "...", "raw_ref": "intel_cache"},
    {"provider": "threatbook", "verdict": "suspicious", "score": 55, "tags": [], "...": "..."}
  ],
  "merged": {"verdict": "malicious", "score": 82.5, "tags": ["c2","mirai"]}
}
```

合并规则:任一 `malicious` → malicious;否则任一 `suspicious` → suspicious;全部 `benign` → benign;无结果 `unknown`。score 取最高。tags 并集去重。

### 6.2 triage verdict 契约(F12)

```json
{
  "verdict": "malicious|suspicious|benign|unknown",
  "confidence": 0.0,
  "severity": "critical|high|medium|low|info",
  "reasoning": "判定依据(中文,简明)",
  "iocs": [{"type": "ip", "value": "1.2.3.4", "verdict": "malicious"}],
  "recommended_actions": ["隔离主机 web-01", "封禁 IP"]
}
```

`triage-analyst` 系统 prompt 内置此契约;`exec --agent triage-analyst` 未显式给 `--json-schema` 时服务端默认附带对应 schema。

---

## 7. 事件与流式协议

### 7.1 事件信封(SSE data 行 / stream-json 行 / events CLI,同构)

```json
{"type": "session.part", "ts": "...", "channel": "session:01J...",
 "data": { "...按类型..." }, "seq": 123}
```

| type | data 要点 |
|---|---|
| `session.part` | `{session_id, message_id, part: {type, content...}, delta?}` |
| `session.delta` | `{session_id, delta}`;assistant 文本增量,适合实时渲染,不作为持久消息 |
| `session.status` | `{session_id, status, usage}` |
| `tool.call` / `tool.result` | `{session_id, tool, call_id, args_digest}` / `{success, duration_ms}` |
| `agent.delegation` | `{status, parent_session_id, child_session_id, parent_agent, agent, depth, error?}`;status: started|completed|failed |
| `workflow.run` | `{run_id, workflow_id, status}`;channel: `workflow:<workflow_id>`,镜像到 `workflow-run:<run_id>` |
| `workflow.node` | `{run_id, workflow_id, node_id, seq, status, duration_ms, error?}`;channel 同 `workflow.run` |
| `case.event` | `{id, case_id, actor, action, detail, created_at}`;channel: `case` 与 `case:<id>` |
| `task.status` | `{task_id, status}` |
| `alert.new` | alert 摘要;channel: `alert` |
| `intel.lookup` | `{ioc, merged, providers, result_count}`;channel: `intel` |
| `ssh.exec` | `{audit_id, host, command_digest, caller_kind, caller_id, exit_code, duration_ms}`(无命令原文,只 digest);channel: `ssh` 与 `host:<name>` |
| `heartbeat` | SSE 保活,15s |

### 7.2 part content 结构

```
text:        {"text": "..."}
tool_call:   {"call_id","tool","args":{...}}
tool_result: {"call_id","success","output":..., "error"?}
```

---

## 8. 文件格式

### 8.1 config.json

```jsonc
{
  "server": {"host": "127.0.0.1", "port": 7717},
  "client": {"server": "http://127.0.0.1:7717"},  // CLI 远端地址;--server/TIANGUAN_SERVER 优先
  "default_model": {"provider": "anthropic", "model": "claude-sonnet-4-5"},
  "providers": {
    "anthropic": {"type": "anthropic", "api_key": "secret://anthropic.api_key"},
    "litellm":   {"type": "openai-compatible", "base_url": "http://127.0.0.1:4000",
                  "api_key": "secret://litellm.key"}
  },
  "intel": {"cache_ttl_hours": 24, "providers": {"virustotal": {"api_key": "secret://vt.key", "base_url": "https://www.virustotal.com/api/v3"},
                                                 "threatbook": {"api_key": "secret://tb.key"}}},
  "limits": {"max_steps": 40, "session_concurrency": 8, "tool_output_bytes": 51200},
  "ssh": {"dial_timeout_s": 10, "global_concurrency": 10}
}
```

### 8.2 hosts.json

```jsonc
[{"name": "web-01", "host": "10.0.0.11", "port": 22, "user": "root",
  "auth": {"kind": "key", "secret_ref": "secret://ssh.web-01.key"},   // 或 {"kind":"agent"} / {"kind":"password","secret_ref":"secret://..."}
  "group": "prod", "tags": ["web"], "note": "", "host_key": "ssh-ed25519 AAAAC3... optional-pin"}]
```

`secret_ref`/`passphrase_secret_ref` 必须带 `secret://` 前缀;hosts.json 不接受明文密码或私钥。`auth.kind` 支持 `key|password|agent`。host key 校验不允许关闭:设置 `host_key` 固定 pin,否则使用用户/系统 `known_hosts`;两者都不可用时执行失败。SSH 每主机串行,全局并发由 `ssh.global_concurrency` 控制;审计只保存命令 sha256 digest、调用方、exit_code 和耗时。`ssh_exec`/`ssh_run_script` 是 execute 级高风险工具,headless 下必须通过 `allowed_tools` 或 `bypassPermissions` 显式授权。

### 8.3 agent YAML

```yaml
name: triage-analyst          # 必填,^[a-z][a-z0-9-]*$
display_name: 研判分析师
description: 告警研判:误报识别、严重度、处置建议
mode: subagent                 # primary|subagent
delegatable: true
tools: [intel_lookup, ioc_correlate, alert_search, websearch, case_comment]
model: null                    # null=默认;或 {provider, model}
prompt_file: triage-analyst.md # 与 yaml 同目录;或内联 prompt: |
metadata:                      # 委派提示(可选)
  triggers: [{domain: 告警研判, trigger: 分析/判定告警}]
```

`delegate_task` 参数契约:`{agent, task, context?}`,`agent` 必须指向已注册且 `delegatable: true` 的非 primary Agent。调用会创建独立子 session(独立消息、工具白名单与 usage),同步等待其完成并把最终文本作为 tool_result 回传;`agent.delegation` 事件记录 started/completed/failed 与 parent/child session 关系。委派最大深度 3,禁止自我委派;子 session 继承调用时的权限模式、CLI 工具收窄与步数/预算限制。

### 8.4 SKILL.md frontmatter

```yaml
---
name: tianguan-investigate     # 必填,目录名一致
description: 何时使用本 skill(注入判断的关键)
group: 可选分组
required: 可选,逗号分隔依赖 skill 名
---
```

正文即指令;`references/` 按需读取;`scripts/` 可执行辅助。与 Anthropic Agent Skills 格式兼容(frontmatter 字段子集一致)。扫描层为 embedded → `~/.tianguan/skills` → 项目 `.tianguan/skills`,后者覆盖前者;内部工具为 `skill_list`/`skill_load(name, reference?)`。安装源支持单个 skill 目录、包含多个 skill 的目录/repo、zip;required 缺失不会阻止安装,但会在 status 中暴露。删除只删除用户级副本,embedded/project 层可能仍然可见。

---

## 9. adapter skill 包内容要求(F9.4)

| 包 | 必须覆盖 |
|---|---|
| `tianguan-cli` | 安装/认证三步(set-api-token→server 配置→验证);命令速查;**输出协议纪律**(永远 json、退出码语义);stream-json 解析法;常见错误码处理表 |
| `tianguan-investigate` | 研判 SOP:快路径优先(intel/alert)→必要时慢路径(exec/workflow);verdict 契约消费;case 回写规范;严禁事项(不盲目重试、不解析 text 输出) |
| `tianguan-playbook-dev` | workflow.json 规范精要;test-node 逐节点调试循环;starlark 约束(无 io、同步);常见错误与修复 |

---

## 10. 兼容性承诺

- workflow.json 与 flocks schema 的差异仅:节点类型集合、`${}`/`{{}}` 引用语法(flocks 无统一语法)、starlark 替代 python 为主力;迁移指南后续补。
- CLI JSON 输出契约、事件信封、verdict 结构:**V1 内只增不减**,变更必须向后兼容(新加字段可,改语义不可)——外部 Agent 依赖这些。
