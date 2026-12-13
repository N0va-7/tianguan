# 天关(tianguan)产品需求文档(PRD)

> 版本:v0.2(需求对齐后重写)
> 日期:2026-12-13
> 状态:草案
> 参考实现:`reference/flocks`(AgentFlocks/flocks, Apache-2.0)——仅参考,非模板

---

## 1. 产品定义

**天关(tianguan)** 是一个开源的、个人使用的**安全分析中枢**——取"天关"之名,天门/关口之意,告警与威胁必经之检查哨(亦为 1054 年天关客星所在,记录即洞察):Go 单二进制,本地一条命令跑起来,把告警接入、情报查询、Agent 研判、应急排查沉淀为一个可编程的平台;用户本人和外部通用 Agent(Claude Code 等)都通过 `tianguan` 使用它。

一句话:**给会调命令行的 Agent(和人)用的个人 SOC 大脑**。

### 1.1 为什么存在

- flocks 功能全但太重(27 万行 Python,依赖繁多),个人部署和二次开发成本高
- flocks 的外部接入方式不符合需求;本项目以 **CLI + Skill** 作为外部 Agent 的一等接入方式
- 按自己的理解重新设计架构,flocks 只是参考

### 1.2 项目性质

- 开源项目,目前作者个人使用
- **单用户模型**:无团队协作功能(无分派/SLA/多用户/角色)
- 对外是通用 Agent 的"安全外脑",对内是个人告警处置与研判工具

---

## 2. 目标与非目标

### 2.1 目标(V1)

| # | 目标 |
|---|---|
| G1 | Agent 运行时:LLM 抽象 + 工具循环 + YAML 定义的安全 Agent + 委派 |
| G2 | 告警接入:webhook / syslog 监听 → workflow 触发 → 告警落库(借鉴 flocks ingest 模式) |
| G3 | 情报富化:VirusTotal + 微步(ThreatBook),IP/域名/Hash 查询与 IOC 关联 |
| G4 | Workflow 引擎:DAG 编排 + 触发器 + 逐节点调试,承载 SOP/排查 playbook |
| G4b | SSH 主机能力:主机清单+凭据管理+远程取证命令执行,支撑应急排查 |
| G5 | 研判档案(case):一次事件的完整记录(告警、会话、workflow 执行、结论),供事后回看 |
| G6 | `tianguan`:机器可读协议,覆盖平台全部能力 |
| G7 | Skill 体系:内部技能按需加载 + 对外发行 adapter skill,通用 Agent 端到端接入 |
| G8 | HTTP API + SSE;账号登录 + API Token 双通道认证 |

### 2.2 非目标(V1 不做)

- 多用户/团队功能:工单分派、SLA、角色权限、合规审计
- WebUI / TUI:V1 不做,但属**既定 roadmap**(账号登录体系为此预留);V1 仅 API + CLI
- MCP / ACP 协议
- IM 渠道(钉钉/飞书/企微/Slack 等)
- Kafka ingest(syslog + webhook 先行,Kafka 接口预留)
- LSP、浏览器自动化、插件市场、分布式部署

---

## 3. 用户与角色

| 角色 | 描述 | 关键诉求 |
|---|---|---|
| **作者本人**(分析师) | 唯一个人用户 | 接入告警、看研判结果、沉淀 playbook、调 CLI |
| **外部通用 Agent** | Claude Code / Devin 等 | 装 skill 后用 CLI:查情报、分析告警、关联 IOC、应急排查、拉结果 |
| **平台内建 Agent** | sentinel/triage-analyst 等 | 在 session 与 workflow 中执行研判任务 |
| **未来的开源用户** | 同构的个人安全从业者 | 单二进制易装、skill 易写、playbook 可分享 |

---

## 4. 核心领域概念

| 概念 | 定义 | 要点 |
|---|---|---|
| **Alert(告警)** | 接入并存档的一条安全告警 | syslog/webhook/手动接入,经 workflow 富化后落库;字段含原始报文+结构化解析 |
| **Case(研判档案)** | 一次事件/关注点的完整档案 | 个人语义:非工单,无分派状态;聚合关联告警、研判会话、workflow 执行、结论与报告;状态:open/investigating/resolved/false_positive |
| **Session** | 一次 Agent 研判会话 | 可挂到 case;记录消息与工具调用全过程 |
| **Agent** | YAML 定义的安全角色 | primary(可对话)/subagent(被委派);tools 白名单 |
| **Tool** | Agent 与 workflow 节点可调用的能力 | file/bash/web/intel/case/workflow/skill 等 |
| **Workflow** | SOP 的 DAG 表达 | 触发器:manual/cron/webhook/syslog;逐节点可调试 |
| **IOC** | 失陷指标(IP/域名/hash/URL) | 富化结果缓存,跨告警/跨 case 关联 |
| **Skill** | SKILL.md 指令包 | 对内=Agent 按需加载的领域技能;对外=教通用 Agent 用 CLI 的接入手册 |
| **Task** | 后台任务 | 异步执行 session/workflow,可查询 |

---

## 5. 关键场景(验收以此为据)

### 5.1 告警自动接入与富化

1. 安全设备/syslog 把告警推到平台的 syslog 监听或 webhook
2. 触发告警处置 workflow:解析报文 → 提取 IOC → 调 VT/微步富化 → 告警落库
3. 用户 `tianguan alert list` 看到结构化告警,已带情报标签

### 5.2 外部 Agent 协助研判(核心场景)

以 Claude Code 类通用 Agent 为例,它已安装平台 skill:

1. 用户在工作中遇到可疑 IP/告警,让 Agent"查一下"
2. Agent 按 SKILL.md 指引:
   - `tianguan intel lookup 1.2.3.4` → 直接拿到 VT/微步富化结果(快路径,不过 LLM)
   - `tianguan alert search --ioc 1.2.3.4` → 查历史告警中该 IOC 的关联痕迹
   - `tianguan exec --agent triage-analyst "研判这条告警 ..." --output-format json` → 发起内部 Agent 深度研判(慢路径)
   - 或 `tianguan workflow run incident_response --inputs '{...}' --wait` → 触发应急排查 playbook(可含 SSH 到受害主机取证的节点)
3. Agent 拿到结构化 JSON 结果继续自己的推理;需要时 `tianguan case create/comment` 沉淀档案
4. 用户事后 `tianguan case show CASE-x` 回看完整研判档案

### 5.3 个人交互研判

1. `tianguan alert list --unhandled` 浏览待办
2. `tianguan session create --agent sentinel` 开交互会话,sentinel 委派 triage-analyst/intel-analyst 分工
3. 结论 `case comment` 归档,或直接命令行速览

### 5.4 Playbook 沉淀

1. 把一次手工排查过程写成 workflow( nodes:情报查询/主机命令/LLM 分析/报告)
2. `tianguan workflow test-node` 逐节点调试 → `workflow validate` → `workflow run --wait` 全量验证
3. 配 cron/webhook/syslog 触发器上线;执行历史可查

---

## 6. 功能需求

优先级:**P0** = V1 必须;**P1** = V1 应尽量;**P2** = 后续。

### F1 Agent 运行时

| ID | 需求 | 优先级 |
|---|---|---|
| F1.1 | Agent YAML 定义(name/mode/delegatable/tools/model/prompt 源),用户级+项目级加载,热更新 | P0 |
| F1.2 | 内建角色:`sentinel`(primary 编排)、`triage-analyst`(告警研判)、`intel-analyst`(情报)、`incident-responder`(排查)、`report-writer`(报告) | P0(数量可裁剪,模式先行) |
| F1.3 | 委派 `delegate_task`,subagent 输出回传 | P0 |
| F1.4 | Agent loop:LLM⇄工具循环;`--max-steps`/`--max-budget` 终止条件 | P0 |
| F1.5 | 结构化输出 `--json-schema` | P1 |
| F1.6 | 权限 Ruleset(allow/ask/deny × 工具 glob);bash/write 默认 ask;headless 预授权 | P0 |
| F1.7 | token 用量统计 | P1 |

### F2 工具系统

| ID | 需求 | 优先级 |
|---|---|---|
| F2.1 | 注册表;参数 schema 即 LLM tool schema;统一校验、截断 | P0 |
| F2.2 | file:`read/write/edit/glob/mkdir`;code:`bash/grep`;web:`webfetch/websearch` | P0 |
| F2.3 | agent:`delegate_task/todo`;task:`run_workflow/run_workflow_node/schedule_task` | P0 |
| F2.4 | **intel 组**:`intel_lookup`(VT/微步,ip/domain/hash/url)、`ioc_correlate`(跨告警/档案关联查询)、`intel_cache` | P0(核心差异工具) |
| F2.5 | case 组:`case_create/update/search/comment/link`;alert 组:`alert_search/alert_get` | P0 |
| F2.5b | **ssh 组**:`ssh_exec`(单命令)、`ssh_run_script`(脚本取证)、`host_list/get`;默认 ask 级权限,执行记录入审计线 | P0 |
| F2.6 | skill:`skill_list/skill_load` | P0 |

### F3 告警接入与存储(借鉴 flocks ingest/soc_store)

| ID | 需求 | 优先级 |
|---|---|---|
| F3.1 | **webhook 触发**:`POST /api/workflow/{id}/trigger`,带 token,body 即输入 | P0 |
| F3.2 | **syslog 监听**:workflow trigger 声明 udp/tcp 端口;解析 RFC3164/5424;每消息触发一次运行;有界队列+溢出丢弃计数 | P0(Kafka P2) |
| F3.3 | **告警库**:SQLite `alerts` 表;workflow 节点通过内建能力 `alerts_write` 落库;`alerts` 查询 API/CLI/工具三通道 | P0 |
| F3.4 | IOC 提取与索引:告警入库存 ip/domain/hash 索引,支撑 `ioc_correlate` | P1 |
| F3.5 | 告警去重/降噪(同 IOC 聚合、MinHash 类) | P2 |

### F4 情报富化

| ID | 需求 | 优先级 |
|---|---|---|
| F4.1 | provider: VirusTotal v3(IP/domain/hash/url 基础端点) | P0 |
| F4.2 | provider: 微步 ThreatBook(同源能力) | P0 |
| F4.3 | API key 存 secret store;provider 可启停、可配优先级 | P0 |
| F4.4 | 结果缓存(TTL 可配),降额度消耗 | P1 |
| F4.5 | 统一返回结构 `{verdict, score, tags, raw}` | P0 |

### F5 Workflow 引擎

| ID | 需求 | 优先级 |
|---|---|---|
| F5.1 | 模型同构 flocks:Workflow/Node/Edge;edge.mapping 非空;join 汇聚 | P0 |
| F5.2 | 节点类型:`starlark`(默认内嵌脚本)`tool` `llm` `http_request` `branch` `loop` `subworkflow`;`python`(子进程)与 `logic`(LLM 兜底)P1 | P0 |
| F5.3 | 节点内 `tool.run()/tool.run_safe()/llm.ask()`;禁 async | P0 |
| F5.4 | 执行持久化(节点级 outputs/耗时/错误);`test-node` 逐节点调试 | P0 |
| F5.5 | 触发器:manual/cron/webhook/syslog | P0 |
| F5.6 | 节点超时/失败策略 | P1 |

### F6 Case 研判档案

| ID | 需求 | 优先级 |
|---|---|---|
| F6.1 | CRUD + 状态(open/investigating/resolved/false_positive)+ severity | P0 |
| F6.2 | 关联 alerts/sessions/workflow runs;时间线事件流(非合规审计,个人追溯用) | P0 |
| F6.3 | comment 支持 markdown 报告归档 | P0 |

### F7 `tianguan`(Go,cobra)

| ID | 需求 | 优先级 |
|---|---|---|
| F7.1 | 命令树见附录 A;读命令全部 `--output-format json` | P0 |
| F7.2 | `tianguan exec` headless:stdin、续会话、stream-json、json-schema、工具收窄、预算;退出码 0/1/2/3/4 协议 | P0 |
| F7.3 | **直连能力快路径**:`intel lookup`、`alert search` 等不走 LLM,毫秒级返回 | P0 |
| F7.4 | 双模式:默认 HTTP API(token);`--local` 内嵌运行时(单机调试) | P1 |
| F7.5 | 服务守护:`start/stop/restart/status/logs` | P0 |
| F7.6 | `tianguan doctor` 自检 + shell 补全 | P1 |

### F8 HTTP API + SSE + 认证

| ID | 需求 | 优先级 |
|---|---|---|
| F8.1 | REST 路由:`/api/{health,auth,session,message,agent,workflow,alert,case,task,skill,config,provider,event}` | P0 |
| F8.2 | SSE `GET /api/event`:session 增量/workflow 节点/case 事件 | P0 |
| F8.3 | **账号登录**(面向人,为后续 WebUI 预留):bootstrap 创建 admin 账号,用户名+密码登录,密码哈希存 SQLite,session cookie/JWT | P0 |
| F8.4 | **API Token 认证**(面向 CLI/外部 Agent):`admin generate-api-token`;`Authorization: Bearer`;token 哈希存 SQLite,CLI 本地存 secret store 自动携带 | P0 |
| F8.5 | 错误体统一 `{error:{code,message,detail}}` | P0 |

### F9 Skill 体系 + 外部接入

| ID | 需求 | 优先级 |
|---|---|---|
| F9.1 | SKILL.md 规范(兼容 Anthropic Agent Skills 格式);用户级 `~/.tianguan/skills/`+项目级 | P0 |
| F9.2 | 安装器:本地/git/zip;`skill list/install/remove` | P0 |
| F9.3 | 内部:`skill_load` 按需注入 Agent 上下文 | P0 |
| F9.4 | **对外 adapter skill 包**:`tianguan-cli`(命令手册+认证+JSON 协议)、`tianguan-investigate`(告警分析/IOC 关联/应急排查 SOP)、`tianguan-playbook-dev`(写 workflow) | P0 |
| F9.5 | 场景 5.2 端到端实测通过(外部 Agent 零人工改代码接入) | P0 |

### F10 任务调度

| ID | 需求 | 优先级 |
|---|---|---|
| F10.1 | SQLite 任务表 + 队列;后台执行 session/workflow;`task list/show/cancel` | P0 |
| F10.2 | cron 定时触发 | P0 |

### F11 主机清单与 SSH 凭据

| ID | 需求 | 优先级 |
|---|---|---|
| F11.1 | 主机清单 CRUD:`host` 表(host/ip/port/user/分组/备注/标签);`tianguan host list/add/remove` | P0 |
| F11.2 | SSH 凭据管理:密码/私钥存 secret store(0600),不明文入配置;支持 ssh-agent 引用 | P0 |
| F11.3 | SSH 执行底层:golang.org/x/crypto/ssh;连接超时/并发上限/输出截断 | P0 |
| F11.4 | 执行留痕:每次 ssh 调用记(host、命令摘要、耗时、调用方 agent/workflow),入 case 时间线可关联 | P0 |
| F11.5 | 批量执行:同命令多主机并发(类 pssh),结果聚合 | P1 |

### F12 研判结论契约(对外产品契约)

| ID | 需求 | 优先级 |
|---|---|---|
| F12.1 | 内建研判 Agent 的结论遵循统一 verdict 结构:`{verdict: malicious\|suspicious\|benign\|unknown, confidence: 0-1, severity, reasoning, iocs[], recommended_actions[]}`;外部 Agent 可依赖此结构解析 | P0 |
| F12.2 | `tianguan exec --agent triage-analyst --json-schema` 默认附带 verdict schema | P1 |

---

## 7. 非功能需求

| 类别 | 需求 |
|---|---|
| 平台/分发 | Go ≥1.22 单静态二进制,CGO-free(modernc.org/sqlite);macOS arm64/amd64、Linux amd64/arm64、Windows amd64;goreleaser 出包 + install.sh |
| 部署 | 数据目录 `~/.tianguan/`;`tianguan start` 守护;默认监听 127.0.0.1 |
| 性能 | 直连快路径(intel/alert 查询)p95 < 300ms(情报缓存命中);SSE 延迟 < 100ms |
| 安全 | 登录+token 认证;secret 文件 0600(SSH 私钥/情报 key 同);bash/write/ssh 工具默认 ask;ssh 执行全量留痕;workflow 目录视为可信 |
| 可靠 | 服务重启不丢任务/执行记录;syslog 队列溢出计数可见 |
| 兼容 | SKILL.md 兼容 Anthropic 格式;workflow.json 与 flocks schema 尽量同构 |

---

## 8. 技术约束(已定决策)

| 决策 | 结论 |
|---|---|
| 语言/形态 | **Go** 单静态二进制 |
| 仓库/CLI | 仓库 `tianguan`;CLI 二进制 **`tianguan`** |
| LLM 接入 | provider 抽象直连 Anthropic/OpenAI/Google/OpenAI-compatible;**支持 LiteLLM proxy 作为 provider 类型**(Go 中 litellm 以服务接入) |
| 存储 | SQLite(modernc.org/sqlite)+ `~/.tianguan/` 文件 |
| workflow 脚本节点 | `starlark`(starlark-go 内嵌)默认;`python` 子进程可选 |
| 认证 | 账号登录 + API Token 双通道(单用户规模) |
| 外部接入 | CLI + Skill;**不做 MCP** |

---

## 9. 成功指标

| 指标 | 目标 |
|---|---|
| 下载二进制到 `tianguan start` + 首条 exec 跑通 | < 5 分钟 |
| 外部 Agent 装 skill 后完成场景 5.2 全流程 | 零人工改代码,< 30 分钟 |
| 告警从 syslog 进入到落库可查询(含富化) | 端到端 < 1 分钟 |
| 三平台发布物无需本机编译 | goreleaser CI 出包 |

---

## 10. 里程碑

| 里程碑 | 内容 | 验收 |
|---|---|---|
| M0 骨架 | go module、cobra、config/secrets、SQLite、`tianguan doctor` | doctor 通过 |
| M1 Agent 核心 | provider(一家打通)+ tool registry + 基础工具 + agent YAML + session loop + 权限;`tianguan exec --local` 端到端 | exec 跑通 |
| M2 委派+角色 | delegate_task、prompt_builder、内建 SOC 角色 | sentinel→triage 委派成功 |
| M3 API+SSE+Token | HTTP 服务、token 认证、session/message/event 路由、CLI 远程模式 | curl+SSE 可视 |
| M4 Workflow | 引擎+触发器(manual/cron/webhook)+test-node | 样例 playbook 全量通过 |
| M5 接入链路 | syslog 监听、alerts 库、VT/微步 intel、`alert`/`intel` CLI 快路径 | 场景 5.1 走通 |
| M6 Case+SSH | case CRUD+时间线+关联;主机清单+ssh 工具组 | 场景 5.3 走通,ssh_exec 取证可用 |
| M7 外接打通 | adapter skill 包、端到端实测 | 场景 5.2 走通 |
| M8 加固发布 | 测试、lint、goreleaser、install.sh、README | CI 绿、三平台出包、可开源 |

---

## 11. 开放问题

1. `case` 这个词是否沿用?个人语义下更接近"investigation/档案"——实现无关,命名待你定。
2. syslog 之外,你的实际告警源设备是什么(影响解析器适配:深信服/奇安信/通用 CEF)?
3. 微步用哪个产品端点(ThreatBook API v3?),你有没有 key——影响 F4.2 的联调顺序。
4. 内建 Agent 数量:M2 先做 sentinel+triage-analyst 两个跑通模式,还是一次到位五个?

---

## 12. 已确认的隐含假设(归档备查)

1. **LLM 供给**:用户自配 provider key;OpenAI-compatible 端点类型同时覆盖 LiteLLM proxy、Ollama 与各类网关,不再单做本地模型适配。
2. **alert→case 关系**:不自动建案;是否/何时建 case 由 workflow playbook 节点显式决定(`case_create` 工具),保持平台无默认政策。
3. **SSH 目标网络可达性**由用户保证;平台不做跳板机/堡垒机编排(V2 再议)。

---

## 附录 A. `tianguan` 命令树

```text
# 服务
tianguan start|stop|restart|status|logs|serve|doctor|version

# Agent 执行(外部 Agent 主入口)
tianguan exec "<prompt>" [-C dir] [--model m] [--agent a]
             [--session id|--last] [--output-format text|json|stream-json]
             [--json-schema f] [--permission-mode m]
             [--allowed-tools g] [--disallowed-tools g]
             [--max-budget usd] [-o file] [--local] [--server url]
tianguan session list|show|create|prompt|abort
tianguan agent list|show

# 告警与情报(直连快路径,不过 LLM)
tianguan alert list|search|get|stats
tianguan intel lookup <ip|domain|hash|url> [--provider vt|threatbook]
tianguan ioc correlate <value>

# 工作流
tianguan workflow list|show|validate|run [--wait]|run-status|test-node|trigger

# 研判档案
tianguan case list|show|create|update|comment|link|timeline

# 后台任务
tianguan task list|show|cancel

# 技能
tianguan skill list|install|remove|export-adapter

# 事件流
tianguan events [--channels ...] [--follow]

# 管理
tianguan admin generate-api-token|set-api-token
tianguan config get|set
```

## 附录 B. 术语

- **快路径/慢路径**:快路径=CLI→API→SQLite/情报缓存,毫秒级不过 LLM;慢路径=CLI→API→Agent session/workflow,LLM 推理数十秒
- **研判档案(case)**:个人语义的事件档案,非团队工单
- **adapter skill**:平台发行给外部通用 Agent 阅读的 SKILL.md 包
- **syslog trigger**:workflow 声明的监听端口配置,消息即触发输入
