# 天关(tianguan)架构设计

> 版本:v1.0(Go 版,重写)
> 日期:2026-12-13
> 上游文档:[PRD.md](./PRD.md)(需求唯一来源)
> 下游文档:[SPEC.md](./SPEC.md)(精确技术规范:API/数据模型/CLI/格式)
> 参考实现:`reference/flocks`(AgentFlocks/flocks, Apache-2.0)——仅参考

---

## 1. 架构总览

### 1.1 形态

**单静态二进制 `tianguan`**(Go ≥1.26,CGO-free;下限由 modernc.org/sqlite 依赖链决定),三种角色合一:

| 角色 | 进入方式 | 说明 |
|---|---|---|
| 服务端 | `tianguan serve` / `tianguan start`(守护) | HTTP API + SSE + 全部运行时 |
| 客户端 | `tianguan <cmd>` | 薄 API client(默认模式),token 认证 |
| 单机运行时 | `tianguan exec --local` | 进程内直接构造运行时,不起服务 |

### 1.2 分层

```
┌────────────────────────── 接入层 ──────────────────────────┐
│  tianguan CLI(cobra)   外部 Agent(经 adapter skill 驱动)   │
│  告警源:syslog(udp/tcp) / webhook / cron                   │
└────────────────────────────┬───────────────────────────────┘
                             │ HTTP/JSON + SSE,Bearer Token / 登录 Cookie
┌────────────────────────────▼───────────────────────────────┐
│  server:HTTP 路由 + 认证中间件 + SSE 扇出                    │
├────────────────────────────────────────────────────────────┤
│  核心运行时                                                 │
│  session(agent loop)  agent(registry/委派)  tool(注册表)   │
│  workflow(DAG 引擎)   ingest(syslog)      intel(VT/微步)   │
│  case(档案)           host(SSH)           skill(加载/安装) │
│  task(调度)           bus(事件总线)                          │
├────────────────────────────────────────────────────────────┤
│  provider:anthropic / openai / google / openai-compatible  │
│           (兼容端点覆盖 LiteLLM proxy / Ollama / 网关)      │
├────────────────────────────────────────────────────────────┤
│  storage:SQLite(modernc.org/sqlite)+ ~/.tianguan/ 文件体系  │
└────────────────────────────────────────────────────────────┘
```

### 1.3 关键架构决策

| # | 决策 | 理由 |
|---|---|---|
| AD-1 | 单 binary、单进程、单 SQLite 文件 | 个人使用规模,运维心智成本最低 |
| AD-2 | CLI 默认是薄 API client,`--local` 才内嵌运行时 | 一条数据通路,行为一致;`--local` 仅调试便利 |
| AD-3 | 告警接入 = **workflow 触发器**,不落独立 ingest 服务 | 借鉴 flocks:syslog/webhook 消息即 workflow 输入,处理逻辑用户可编程 |
| AD-4 | 告警落库由 workflow 经内建 `alerts_write` 完成 | 平台无默认政策,playbook 决定一切 |
| AD-5 | workflow 脚本节点用 **Starlark**(starlark-go 内嵌) | 真沙箱、无外部依赖;`python` 子进程节点为可选逃生门 |
| AD-6 | litellm 以服务接入,即 openai-compatible 端点类型 | Go 里 litellm 是 proxy 不是库 |
| AD-7 | 快路径(intel/alert 查询)不过 LLM,直连存储/缓存 | 外部 Agent 高频调用必须毫秒级 |
| AD-8 | 事件总线进程内 pub/sub,SSE 是唯一对外推送通道 | 简单;外部 Agent 也能 `tianguan events --follow` |
| AD-9 | 不做 MCP/ACP;对外契约 = CLI 机器协议 + SKILL.md | PRD 已定 |

---

## 2. 仓库结构

```
tianguan/
├── cmd/tianguan/main.go         # 入口:仅装配 cli root
├── internal/
│   ├── cli/                     # cobra 命令树(每个文件一个命令域)
│   │   ├── root.go  serve.go  exec.go  session.go  agent.go
│   │   ├── workflow.go  alert.go  intel.go  host.go  case.go
│   │   ├── task.go  skill.go  events.go  admin.go  config.go  doctor.go
│   │   └── output.go            # --output-format 渲染、退出码
│   ├── client/                  # CLI→API 的 http client(token 注入、SSE 消费)
│   ├── server/                  # HTTP 服务
│   │   ├── server.go            # 装配、中间件链
│   │   ├── auth.go              # 登录 cookie + bearer token 认证
│   │   ├── routes_*.go          # 按域拆分路由
│   │   └── sse.go               # 事件扇出
│   ├── runtime/                 # 运行时装配(server 与 --local 共用)
│   ├── session/                 # 会话与 agent loop
│   ├── agent/                   # YAML 模型、registry、热加载、prompt builder、委派
│   ├── tool/                    # 注册表 + 内建工具组
│   │   ├── registry.go  context.go  result.go  permission.go  truncate.go
│   │   └── builtin/ file.go  bash.go  grep.go  web.go  agent.go
│   │             (alert/intel 工具在 runtime/security.go 装配,case/ssh 工具在 runtime/case_tools.go 与 runtime/ssh_tools.go 装配,skill 工具在 runtime/skill_tools.go 装配;workflow 工具后续里程碑)
│   ├── provider/                # LLM 抽象与实现
│   ├── workflow/                # 模型/引擎/starlark/触发器/执行存储
│   ├── ingest/                  # syslog 监听与解析(独立于 workflow,被触发器调用)
│   ├── alert/                   # 告警库读写、IOC 提取与检索
│   ├── intel/                   # VT/微步客户端、缓存、统一 verdict
│   ├── kase/                    # 研判档案(case 是 Go 关键字,包名用 kase)
│   ├── host/                    # 主机清单 + SSH 执行器
│   ├── skill/                   # SKILL.md 解析、加载、安装器
│   ├── task/                    # 任务队列 + cron 调度
│   ├── bus/                     # 进程内事件总线
│   ├── storage/                 # sqlite 打开、migrations、通用 helpers
│   ├── config/                  # 路径、config.json、feature flags
│   ├── secrets/                 # secret store(0600)
│   ├── daemon/                  # start/stop/status 守护管理(pidfile、log rotate)
│   └── observ/                  # slog 日志、用量统计
├── agents/                      # 内建 agent YAML(//go:embed)
├── playbooks/                   # 内置样例 workflow(alert-triage、incident-response)
├── skills/                      # 对外 adapter skill 包源(tianguan-cli 等)
├── docs/                        # PRD/architecture/SPEC
├── tests/                       # 集成测试(单元测试随包 _test.go)
├── .goreleaser.yaml
├── install.sh
└── go.mod / go.sum
```

内建资源(agents/playbooks/skills)用 `//go:embed` 进 binary,首次运行释放到 `~/.tianguan/` 相应目录,之后以文件为准(用户可改)。

---

## 3. 核心模块设计

### 3.1 config / secrets / storage(地基)

**目录约定**(全部可经 `TIANGUAN_HOME` 覆盖):

```
~/.tianguan/
├── config.json                  # 服务端口、provider 配置、feature flags
├── secrets/secrets.json         # 0600:api token、LLM key、VT/微步 key、SSH 凭据引用
├── data/tianguan.db             # 唯一 SQLite(WAL 模式)
├── agents/*.yaml                # 用户级 agent(覆盖内建)
├── skills/<name>/               # 用户级 skill
├── workflows/<id>/workflow.json # 用户级 playbook
├── hosts.json                   # 主机清单(也可入库,V1 文件)
├── run/server.pid  server.log
└── workspace/outputs/<YYYY-MM-DD>/   # 报告/产物默认输出
```

- **config**:hand-rolled JSON load/save(不用 viper,配置面小);`tianguan config get/set dotted.key`。
- **secrets**:单 JSON 文件 0600,key-value;引用符 secret://name 可在 hosts.json/config 中出现,运行时解引用——私钥、token 永不落明文配置。
- **storage**:`database/sql` + `modernc.org/sqlite`;`schema_migrations` 版本表 + 手写递增 SQL;WAL + busy_timeout。所有模块共享一个 `*sql.DB`。

### 3.2 provider(LLM 抽象)

```go
type Provider interface {
    ID() string
    Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
    ChatStream(ctx context.Context, req *ChatRequest, emit func(StreamChunk)) (*ChatResponse, error)
    Models(ctx context.Context) ([]ModelInfo, error)
}

type ChatRequest struct {
    Model       string
    Messages    []Message        // role + parts(text/tool_call/tool_result)
    Tools       []ToolSchema     // 来自 tool registry,直接映射
    MaxTokens   int
    Temperature *float64
    ResponseSchema map[string]any // json-schema 结构化输出(支持的 provider)
}
```

| 实现 | 底层 | 备注 |
|---|---|---|
| anthropic | `anthropics/anthropic-sdk-go` | 首批打通 |
| openai | `openai/openai-go` | |
| google | `google.golang.org/genai` | P1 |
| openai-compatible | openai client + 自定义 BaseURL | **覆盖 LiteLLM proxy、Ollama、各类网关** |

要点:

- tool schema 统一内部表示,各 provider 适配器做格式转换(anthropic 的 input_schema vs openai 的 parameters)。
- 流式:统一 `StreamChunk{Type: text_delta|tool_use_delta|usage|error|done}`。
- 用量:`TokenUsage{input,output,cost_usd}` 按内置价目表估算,累计入 session 与全局统计。
- 并发与超时:每 provider 可配 max_concurrent(信号量);stream idle timeout。
- 凭证:`secrets` 中取,如 `anthropic.api_key`。
- LiteLLM:配置 `provider.type=openai-compatible, base_url=http://<litellm-host>:4000`,key 用 litellm master/virtual key——接入即完成,无特殊代码。

### 3.3 tool(工具系统)

```go
type Tool interface {
    Info() ToolInfo                       // name/category/description/group
    Schema() map[string]any               // JSON Schema,同时喂给 LLM 与参数校验
    Execute(ctx context.Context, tc *Context, args map[string]any) (*Result, error)
}

type Context struct {
    SessionID, AgentName string
    WorkDir   string
    Perm      *PermissionChecker
    Emit      func(bus.Event)   // 工具可发进度事件到总线
    Runtime   *RuntimeServices  // 反向引用:intel/alerts/kase/host/workflow 服务
}

type Result struct {
    Success bool
    Output  any              // 给 LLM 的文本/结构
    Obj     any              // 结构化对象(供 workflow 节点 tool.run_safe)
    Error   string
}
```

- **Registry**:内置注册 + 启动时扫描;`Get/List/SchemasFor(agent)`。
- **权限**:Ruleset `(allow|ask|deny) × tool glob` 有序匹配;`bash/write/edit/ssh_exec` 内建默认 ask;headless 模式 ask 即拒绝(除非 `--allowed-tools`/`--permission-mode` 预授权)。
- **截断**:输出统一过 `truncate`(默认 50KB/2000 行,可配),保留头尾。
- **内建组**:file(read/write/edit/glob/mkdir)、code(bash/grep)、web(webfetch/websearch)、intel(intel_lookup/ioc_correlate)、alert(alert_search/alert_get/alerts_write 内部)、kase(case_*)、ssh(ssh_exec/ssh_run_script/host_list)、agent(delegate_task/todo)、workflow(run_workflow/run_workflow_node/schedule_task)、skill(skill_list/skill_load)。
- websearch:无 key 时用可配搜索引擎端点(duckduckgo html 兜底),V1 从简。

### 3.4 agent(多智能体)

```yaml
# agents/sentinel.yaml(内建,go:embed)
name: sentinel
display_name: 哨兵
description: 主编排 Agent:理解意图、分派任务、汇总结论
mode: primary            # primary 可直接建会话;subagent 仅被委派
delegatable: false
tools: ["*"]             # 白名单 glob;subagent 收窄
model: null              # null = 用默认模型
prompt_file: sentinel.md # 同目录 prompt 文件,或内联 prompt:
```

- **registry**:内建(embed)+ `~/.tianguan/agents/` + `<cwd>/.tianguan/agents/`,后者覆盖前者;fsnotify 热加载,变更事件上总线。
- **委派**:`delegate_task(agent, task, context?)` 工具;primary 的 system prompt 由 prompt_builder 注入可委派 agent 表(名称/擅长/触发域,借鉴 flocks DelegationTrigger);subagent 以独立 tool 白名单跑独立子 loop,结果文本回传,委派关系记录于 session 事件。
- **V1 内建**:`sentinel`(primary)+ `triage-analyst`/`intel-analyst`/`incident-responder`/`report-writer`(subagent)。`incident-responder` 的 SSH 工具仍受 execute 权限模型约束,角色存在不代表默认授权。
- **verdict 契约**:triage-analyst 的 prompt 内置 F12 结构要求;`--json-schema` 时引擎以结构化输出强制。

### 3.5 session(agent loop)

```go
type Session struct {
    ID, Title, Agent string
    CaseID   *string
    WorkDir  string
    Status   Status   // idle/busy/retry/aborted
    CreatedAt, UpdatedAt time.Time
}
```

**loop**(`session.Runner.Run(ctx, sessionID, prompt)`):

```
append user message
loop:
  msgs   = load history (+ system prompt 构建)
  stream = provider.ChatStream(tools = schemasFor(agent))
  逐 chunk 落 part + 发 bus 事件(session.part)
  if tool_calls:
      for each call(顺序执行,V1 不并行):
          perm.Check(tool, args)          → deny: 注入拒绝结果
          result = tool.Execute(...)      → 超时可配
          append tool_result part + 事件
      continue
  break  // end_turn
终止条件:max_steps(默认 40)/max_budget_usd/ctx cancel
```

- **并发**:同一 session 串行(per-session run mutex,新 prompt 入队);不同 session 并行。
- **消息存储**:messages/parts 表,part 类型 text/tool_call/tool_result;SSE 推 part 增量。
- **权限询问**:交互模式(未来 WebUI/对话)遇 ask 挂起等 `POST /api/session/{id}/permission`;exec/headless 模式 ask 即拒绝。
- **统计**:每轮 usage 累计,`session show` 可见;超 budget 在调用间隙中止(在途可超,与 flocks 一致)。

### 3.6 workflow(DAG 引擎)

**模型**(与 flocks 同构,JSON tag 兼容):

```go
type Node struct {
    ID       string `json:"id"`
    Type     string `json:"type"`   // starlark|tool|llm|http_request|branch|loop|subworkflow|python|logic
    Code     string `json:"code,omitempty"`      // starlark/python
    Desc     string `json:"description,omitempty"`
    SelectKey string `json:"select_key,omitempty"`
    Join     bool   `json:"join,omitempty"`
    ToolName string `json:"tool_name,omitempty"` + ToolArgs
    Prompt   string `json:"prompt,omitempty"` + Model + OutputKey
    Method/URL/Headers/Body                         // http_request
    WorkflowID/InputsMapping/InputsConst            // subworkflow
    TimeoutS int    `json:"timeout_s,omitempty"`
}
type Edge struct {
    From, To string; Order int; Label string
    Mapping map[string]string `json:"mapping"`   // 强制非空
    Const   map[string]any    `json:"const,omitempty"`
}
type Workflow struct {
    Start string; Nodes []Node; Edges []Edge; Triggers []Trigger
}
```

**执行语义**(沿用 flocks 已验证的规则):

| 规则 | 语义 |
|---|---|
| payload | 沿边流动;`payload = merge(inputs, outputs)`;edge.mapping 上游key→下游key |
| 出边选择 | starlark/python/tool/llm/http:触发全部出边;branch/loop:取 `select_key` 值匹配 edge.label(bool→"true"/"false"),无命中走空 label 默认边 |
| join=true | 全部入边到齐才执行,只执行一次 |
| loop 节点 | select_key 为数组,逐元素沿出边扇出,下游 join 汇聚 |
| outputs | 脚本节点写 `outputs` dict;tool/llm/http 写 output_key/response_key |

**starlark 节点运行时**(核心适配点):

- `go.starlark.net`,每节点新 Thread;`thread.Cancel` 实现超时(秒杀级,无需进程隔离)。
- 预注入全局:`inputs`(dict)、`outputs`(可写 dict)、`tool`(module:`run(name, **kwargs)` / `run_safe(...)`)、`llm`(module:`ask(prompt)`)、`json`(module:encode/decode,自实现,因 starlark 无内置)。
- `tool.run*` 直接 Go 调用进 tool registry——零 IPC,这是选 starlark 的最大收益。
- 禁文件/网络任意访问:starlark 无 io,天然沙箱;要 io 就经 tool(受权限管控)。
- `logic` 节点:LLM 按 description 生成 starlark 代码并执行(P1)。

**python 节点**(逃生门,P1):子进程 `python3 -u node.py`,stdin 喂 `{inputs}`,stdout 收 `{outputs}`;**节点内无 tool/llm 回调**(文档明确),需回调用 starlark。

**执行持久化**:

```
workflow_executions(id, workflow_id, status, inputs, result_json, started_at, finished_at, error)
workflow_node_runs(run_id, node_id, seq, inputs, outputs, duration_ms, status, error)
```

- 每个节点完成即落盘:崩溃恢复可重放;`run-status` 实时可查。
- `test-node`:引擎单节点入口,inputs 直给,不入触发器——playbook 开发的核心体验。
- M4 执行器按拓扑序确定性地调度 DAG;跨 run 并发由每 workflow worker 池控制。subworkflow 同步执行,嵌套节点计入父 subworkflow 节点的结果,不单独展开持久化。

**触发器**(Trigger 定义在 workflow.json):

| 类型 | 实现 |
|---|---|
| manual | `POST /api/workflow/{id}/run` / CLI |
| cron | robfig/cron v3,服务内调度,带 inputs 模板 |
| webhook | `POST /api/workflow/{id}/trigger`(token),body 即 inputs |
| syslog | 见 3.7 |

并发控制:每 workflow 有界 worker 池(默认 maxParallel 5,触发器可配),队列有界(默认 500),溢出丢弃计数并上事件。cron 除标准 5 段表达式外也接受 robfig/cron 的 `@every <duration>`。workflow 内工具默认以 `acceptEdits` headless 权限执行,可在 workflow.json 顶层用 `permission_mode` 显式调整;`bash` 等 execute 工具仍需更高权限模式。

### 3.7 ingest(syslog 接入)

借鉴 flocks,裁剪到 udp/tcp:

```
syslog trigger 配置(在 workflow.json triggers 中):
  {type: syslog, listen: "0.0.0.0:5514", protocol: udp|tcp, format: auto}
```

- **listener**:udp 每 datagram 一条;tcp 按行分帧;解析 RFC3164/RFC5424(auto 嗅探),产出 `{raw,message,format,occurred_at,hostname,app_name,severity,syslog_*}`;无法解析时按 raw 保留。listener 同时本地提取 `iocs` 与首个 `ip/domain/hash/url` 快捷字段。
- **链路**:listener → 该 workflow 的有界队列 → worker 池 → `run(workflow, inputs=parsed)`。
- **生命周期**:随服务启动按所有 workflow trigger 配置拉起;配置变更(经 API 保存 workflow)触发对应 listener 重启;状态可查 `tianguan workflow listeners`。
- 溢出丢弃聚合计数;workflow service 同时发 `workflow.run` dropped 事件。
- Kafka:P2 预留——抽象 `Source` 接口(listener 循环 + decode + enqueue)。

### 3.8 alerts(告警库)

```
alerts(id, source, occurred_at, received_at, severity,
       raw, fields json,           -- 解析后的结构化字段
       iocs json,                  -- [{type,value}] 提取结果
       verdict, confidence,        -- 富化/研判结果(playbook 写)
       workflow_run_id, case_id,   -- 关联
       created_at)
```

- **写入**:仅经 workflow 节点的内建能力 `tool.run("alerts_write", alerts=[...])`(借 flocks 的 soc.write_alerts 思路),或 API `POST /api/alert`(手动/测试)。
- **读取**:`GET /api/alert?query` + CLI `tianguan alert list/search/get` + 工具 `alert_search`——三通道同构,快路径。
- **IOC 索引**:入库时提取 ip/domain/hash/url 进 `alert_iocs(alert_id, type, value)`,`ioc_correlate` 即查此表联表 verdict。
- 检索:V1 SQL LIKE + 索引字段;FTS5 全文为 P1(sqlite 自带,modernc 支持)。

### 3.9 intel(情报)

```go
type Provider interface {  // intel.Provider,与 LLM provider 不同包
    Name() string                    // virustotal | threatbook
    Lookup(ctx, IOC) (*Verdict, error)
}
type Verdict struct {
    IOC      IOC            // {type: ip|domain|hash|url, value}
    Verdict  string         // malicious|suspicious|benign|unknown
    Score    float64        // 0-100 归一
    Tags     []string
    Provider string
    Raw      json.RawMessage
    CachedAt time.Time
}
```

- VT v3:`/ip_addresses/{ip}`、`/domains/{d}`、`/files/{h}`、`/urls/{id}`(base64url);score = malicious+harmless 比例换算。
- 微步 ThreatBook v3:`/v3/scene/ip_reputation` 等(按实际 key 权限联调,PRD §11.3)。
- **缓存**:`intel_cache(ioc_type, ioc_value, provider, verdict_json, fetched_at)`,TTL 默认 24h 可配;`--refresh` 绕过。
- **策略**:多 provider 启用时合并(任一 malicious 即 malicious,score 取 max);未配 key 的 provider 自动禁用并在 doctor 中提示。
- `ioc_correlate`:跨 intel_cache + alert_iocs + case 关联查询,一次给出"该 IOC 在本平台的一切痕迹"。

### 3.10 kase(研判档案)

```
cases(id, title, severity, status, summary, tags json,
      created_at, updated_at, closed_at)
case_events(id, case_id, actor, action, detail json, created_at)
case_links(case_id, kind, ref_id)   -- kind: alert|session|workflow_run|ssh_audit
```

- actor:`user:admin` / `agent:sentinel` / `ext:<token-name>` ——非合规审计,是个人追溯时间线。
- comment 即 `case_events` 的 action=comment(detail.markdown),CLI `--file` 支持归档报告。workflow run inputs 中的 `case_id` 会传入该 run 所有工具上下文,且 workflow_run 本身会幂等入 case_links;带 case 的 session/alert/ssh_audit 关联也会幂等镜像到 case_links。
- 状态机宽松(open→investigating→resolved/false_positive),不强制流转,工具/API 自由设置——个人工具不做workflow式的状态 policing。

### 3.11 host(主机清单 + SSH)

```
hosts.json:[{name, host, port, user, auth: {kind: key|password|agent, secret_ref?, passphrase_secret_ref?}, host_key?, group, tags, note}]
```

- 执行器:`golang.org/x/crypto/ssh`;dial timeout 10s 默认可配;每主机并发 1(命令串行),跨主机并发上限 10。host key 必须经 `host_key` pin 或用户/系统 known_hosts 校验,不提供 insecure 绕过开关。
- `ssh_exec(host, command, timeout_s?, case_id?)`、`ssh_run_script(host, script, interpreter?, timeout_s?, case_id?)`(脚本经 stdin 喂给解释器,默认 `/bin/sh -s`)。带 case 上下文或显式 case_id 时,审计条目幂等写入 case_links。
- 输出截断同 tool 统一规则;stderr 分离返回。
- **留痕**:每次执行写 `ssh_audit(id, host, command_digest, caller_kind, caller_id, duration_ms, exit_code, created_at)`;caller 为 workflow/agent/cli;`case link` 可挂。
- 凭据:私钥/密码只存 secrets;hosts.json 里写 `secret_ref`;支持 `auth: agent` 走 ssh-agent。
- 权限:`ssh_exec`/`ssh_run_script` 内建 ask 规则,headless 必须显式 `--allowed-tools 'ssh_*'` 才可用——**这是平台最危险的能力,默认收缩**。

### 3.12 skill(技能)

```
<name>/SKILL.md(+references/、scripts/)
frontmatter: name(必填) / description(必填) / group / required(依赖其他 skill)
```

- **扫描**:`~/.tianguan/skills/` + `<cwd>/.tianguan/skills/` + embed 内建;`skill_load` 把正文或指定 reference/script 内容注入 agent 上下文(按需,不预载)。
- **安装器**:`tianguan skill install <本地目录|git url|zip>`;git 用外部 git(减依赖,禁用终端凭据 prompt);zip 防路径穿越;安装前做 frontmatter 校验,安装后以 `skill status` 检查 required。
- **adapter skill 输出**:`tianguan skill export-adapter --dir <path>` 把 `tianguan-cli`/`tianguan-investigate`/`tianguan-playbook-dev` 三包从 embed 释放,供外部分发/粘贴到外部 agent 的 skill 目录。
- 恶意 skill 风险:安装是本地用户的显式动作;SKILL.md 内容永远只是 prompt 上下文,不自动执行其中命令(执行权在 agent 判断+工具权限)。

### 3.13 task(后台任务与调度)

```
tasks(id, kind: session_prompt|workflow_run, status: queued|running|done|error|cancelled,
      payload json, result json, schedule, created_at, updated_at)
```

- 进程内 queue + 固定 worker 数;服务重启 queued/running→error(可重交)。
- cron 触发器与 workflow cron trigger 共用 robfig/cron。
- `task list/show/cancel` 三通道;外部 Agent 慢路径(exec --wait=false)靠它轮询。

### 3.14 bus / SSE

- `bus`:topic 订阅(glob),事件类型:`session.part/session.status/tool.call/workflow.node/workflow.run/case.event/task.status/alert.new/intel.lookup/ssh.exec`。
- 实现:sync.RWMutex + subscriber channels(buffered, 慢消费者丢弃最旧并标记 dropped)。
- SSE:`GET /api/event?channels=session:<id>,case:<id>,workflow` 订阅子集;`tianguan events --follow` 逐行 JSON 输出。

### 3.15 server(HTTP)

- 标准库 `net/http` + 轻路由(V1 用 `chi`——零魔法、中间件常规;或标准库 1.22 的 pattern mux 也够,**倾向 chi** 因 SSE/中间件顺手)。
- 中间件链:requestID → recover → auth(cookie session 或 bearer token)→ audit(actor 标注)→ handler。
- 放行:`/api/health`、`/api/auth/login`;其余全鉴权(含回环,不搞 loopback 豁免的隐式提权,flocks 在这上面翻过车)。
- SSE 端点长连接;`Content-Type: text/event-stream`,heartbeat 15s。
- 静态:V1 无 WebUI,`/` 返回 JSON 信息页。

### 3.16 cli

- cobra;每个命令两种输出:人读表格(text)/`--output-format json`/`stream-json`;**stdout 只出数据**,日志进度走 stderr。
- 退出码:0 成功/1 业务失败(body 有 error)/2 参数错/3 认证失败/4 不可达。
- 配置解析顺序:flag > env(`TIANGUAN_*`)> config.json > 默认。
- 认证:token 取 `TIANGUAN_API_TOKEN` 或 secrets;`tianguan admin set-api-token` 写入本地 secrets。
- `exec --local`:经 `runtime.New` 进程内装配(同 server 同一套),对外行为一致,仅省 HTTP。

### 3.17 daemon

- `tianguan start`:fork 自身 `serve`(加上 daemonize 环境标记),写 pidfile;`stop` 发 SIGTERM(优雅停机:drain listener→停止收新任务→等运行中 workflow/session 有界超时);`status` 探 pid + `/api/health`。
- Windows 无 fork 语义:用 `os.StartProcess` +  detached 属性;守护体验弱于 unix,V1 接受(文档注明)。

### 3.18 authn(登录 + token)

```
users(id, username, password_bcrypt, created_at)          -- V1 实际就 admin 一个
login_sessions(id, user_id, token_hash, expires_at)       -- cookie 会话
api_tokens(id, name, token_hash, created_at, last_used_at)
```

- bootstrap:首次启动无 user 时 `POST /api/auth/bootstrap` 或 `tianguan admin bootstrap` 建 admin。
- 登录:`POST /api/auth/login` → cookie(`tianguan_session`,HttpOnly)+ bearer 亦可。
- token:`tianguan admin generate-api-token` 打印一次,存 sha256 哈希;CLI 侧 `set-api-token` 存本地 secrets。
- 中间件:cookie 或 bearer 任一有效即通;标注 actor 供 case_events/ssh_audit。

---

## 4. 关键链路(端到端)

### 4.1 告警自动接入(场景 5.1)

```
EDR/syslog → listener(udp:5514) → parse → enqueue
  → worker: run workflow "alert-triage"(inputs=parsed syslog)
     node1(starlark): normalize 输入并选择首个已提取 IP
     node2(branch/tool intel_lookup): 富化(缓存命中则毫秒级;未配 provider 返回 unknown)
     node3(starlark): tool.run("alerts_write", ...) 落库
     后续 playbook 可加 llm 研判与 case_create(case 工具已内建)
  → bus: alert.new / workflow.node 事件,SSE/CLI 可见
tianguan alert list --output-format json   ← 你看结果
```

### 4.2 外部 Agent 研判(场景 5.2)

```
外部 Agent(已读 tianguan-cli SKILL.md)
  tianguan intel lookup 1.2.3.4 -o json        # 快路径,缓存毫秒级
  tianguan alert search --ioc 1.2.3.4 -o json  # 快路径
  tianguan exec --agent triage-analyst "..." -o stream-json
     → CLI client POST /api/session + prompt,SSE 转 stream-json 行
     → 服务端 session loop(可委派 intel-analyst、调 ssh_exec 取证)
     → 末行 {"success":true,"result":{verdict...},"session_id":...}
  tianguan case comment CASE-x --file report.md
```

### 4.3 SSH 取证节点(场景 5.2 变体)

```
workflow incident_response:
  node triage(llm) → node collect(tool ssh_run_script, host=受害机)
    → host 执行器:secrets 取私钥 → ssh → stdout/stderr/exit
    → ssh_audit 留痕 → outputs.artifacts
  → node analyze(llm): artifacts + intel → node report(starlark): case comment 归档
```

---

## 5. 并发与生命周期模型

| 资源 | 模型 |
|---|---|
| session run | per-session 互斥锁 + FIFO 队列;全局并发上限(默认 8) |
| workflow execution | 每 workflow worker 池(trigger 可配 maxParallel);节点内分支扇出用 errgroup |
| syslog | 每 listener 1 goroutine 收包 + N worker;队列有界,溢出丢弃计数 |
| LLM 调用 | 每 provider 信号量限并发;stream idle 超时重试 1 次(可配) |
| SSH | 每主机串行,全局并发 10 |
| 停机 | drain:停止监听/收新任务 → 等在途 ≤30s → 强制取消落 error |

---

## 6. 存储 schema 一览

详见 [SPEC.md](./SPEC.md) §3;表清单:`users login_sessions api_tokens schema_migrations sessions messages parts agents_index workflows_index workflow_executions workflow_node_runs alerts alert_iocs intel_cache cases case_events case_links tasks ssh_audit`(hosts/config/skills 在文件系统)。

---

## 7. 测试与质量

- 单元:每包 `_test.go`;workflow 引擎/starlark 注入/权限/syslog 解析/verdict 归一为覆盖率重点(目标核心包 ≥70%)。
- 集成:`tests/`:内存 sqlite + httptest server 跑 API 端到端;`exec --local` golden 测试;外部 Agent 场景用 shell 脚本驱动 CLI 断言(stream-json 末行契约)。
- lint:`gofmt` + `go vet` + `staticcheck`(CI);不用重型 linter 全家桶。
- LLM 测试:provider 接口录放(fake provider 实现),绝不在 CI 打真实 API。

---

## 8. 构建与发布

- `goreleaser`:linux/darwin/windows × amd64/arm64,CGO_ENABLED=0;压缩包内含 binary+install.sh+README+skills/。
- `install.sh`:下载对应平台包→`/usr/local/bin` 或 `~/.local/bin`→跑 `tianguan doctor`。
- 版本:semver git tag;`tianguan version` 打印 commit/tag/date。
- 后续可选:homebrew tap、scoop、docker 镜像(distroless)。

---

## 9. 风险与对策

| 风险 | 对策 |
|---|---|
| starlark 表达力弱于 python,playbook 作者不适 | python 子进程节点兜底(P1);内置 playbook 先验证 starlark 够用 |
| modernc.org/sqlite 性能/兼容性 | WAL + 单写者;FTS5 验证;不行再评估 sqlite bindings(cgo 损跨编译,最后手段) |
| anthropic/openai Go SDK 流式细节差异 | provider 适配层 + fake 录放测试;先打通一家抽象再扩散 |
| SSH 能力被滥用 | 默认 ask + headless 显式授权 + 全量留痕 + secrets 隔离 |
| syslog 高流量打爆 workflow | 有界队列+丢弃计数+每 workflow 并发上限;降噪留 P2 |
| 单 binary 体积(embed+sqlite+sdk) | 目标 < 40MB;upx 不做(杀软误报) |

---

## 10. 与 flocks 对照(最终版)

| flocks | tianguan | 说明 |
|---|---|---|
| Python 27.8 万行 | Go 单 binary | 目标核心 < 1/20 体量 |
| python 节点 exec() | starlark 内嵌 / python 子进程 | Go 适配 |
| ingest(syslog/kafka) | syslog 先行,kafka 预留 | 同构借鉴 |
| soc_store(SQLite) | alerts 库 | 同构借鉴 |
| agent YAML + 委派 | 同 | 同构借鉴 |
| tool registry+ruleset | 同 | 同构借鉴 |
| skill SKILL.md | 同 + adapter skill 外发 | 扩展方向 |
| workflow 模型 | 几乎同构 | 借鉴,python→starlark |
| MCP/ACP/TUI/WebUI/IM/license/hub | 不做 | — |
| — | intel VT/微步、SSH 主机、case 档案、CLI+skill 外接 | 本项目增量 |
