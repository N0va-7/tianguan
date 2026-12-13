# tianguan（天关）

[![ci](https://github.com/N0va-7/tianguan/actions/workflows/ci.yml/badge.svg)](https://github.com/N0va-7/tianguan/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/N0va-7/tianguan)](https://github.com/N0va-7/tianguan/releases)

个人安全分析中枢：告警接入、威胁情报、Agent 驱动的研判与应急响应，全部通过**机器优先（machine-first）的 CLI** 暴露，既给人用，也给外部 AI Agent 用。

> tianguan is a personal security-analysis hub: alert intake, threat intel, agent-driven triage and incident response — all exposed through a machine-first CLI designed to be operated by both humans and external AI agents.

## 特性

- **Agent 核心**：provider 抽象（Anthropic Messages API 及 Anthropic-compatible 网关）、tool registry、权限模型、YAML 定义的 agent、SQLite 持久化 session loop
- **委派编排**：primary agent（`sentinel`）通过 `delegate_task` 委派给可委派的 subagent（`triage-analyst`、`intel-analyst`、`incident-responder`、`report-writer`），独立子 session、深度限制、事件可观测
- **Workflow 引擎**：`workflow.json` 声明式 DAG，Starlark 节点脚本（内嵌，无 Python 依赖）、tool/llm/http_request/subworkflow 节点、branch/loop/join、manual/webhook/cron/syslog 触发器、`test-node` 单节点调试
- **告警接入**：syslog UDP/TCP 监听（RFC3164/RFC5424/raw 自动识别）、IOC 自动提取、告警库与检索
- **威胁情报**：VirusTotal / ThreatBook（微步）多源合并 verdict、TTL 缓存、`intel lookup` / `ioc correlate` 快路径（不耗 LLM）
- **研判档案（case）**：CRUD、评论、时间线、幂等关联 alert/session/workflow_run/ssh_audit，报告产物上传
- **SSH 取证**：主机清单（凭据只存 secret 引用）、host key pin/known_hosts 强制校验、每主机串行+全局并发、审计只存命令 SHA-256 digest
- **HTTP API + SSE**：token/登录双通道认证、session/message/event 路由、`GET /api/event?channels=...` 流式事件
- **Skill 系统**：Anthropic Agent Skills 兼容的 SKILL.md 扫描/安装/依赖检查；内嵌三个 adapter skill 包供外部 Agent 零改动接入
- **单静态二进制**：CGO-free（modernc.org/sqlite），macOS amd64/arm64、Linux amd64/arm64、Windows amd64

## 安装

### 预编译二进制

从 [Releases](../../releases) 下载对应平台的压缩包，解压后把 `tianguan` 放入 PATH；或使用安装脚本：

```bash
curl -fsSL https://raw.githubusercontent.com/N0va-7/tianguan/main/install.sh | bash
```

### 源码构建

需要 Go ≥ 1.26（下限由 modernc.org/sqlite 依赖链决定）：

```bash
git clone https://github.com/N0va-7/tianguan.git
cd tianguan
go build -o bin/tianguan ./cmd/tianguan
```

## 快速开始

目标：5 分钟内从二进制到第一条 agent 执行跑通。

```bash
# 1. 自检（创建 ~/.tianguan/ 数据目录）
tianguan doctor

# 2. 配置 LLM provider（Anthropic 直连）
tianguan secret set anthropic.api_key          # 从 stdin 读入，不回显
tianguan config set providers.anthropic.type '"anthropic"'
tianguan config set providers.anthropic.api_key '"secret://anthropic.api_key"'
tianguan config set default_model.provider '"anthropic"'
tianguan config set default_model.model '"claude-sonnet-4-5"'
```

OpenAI-compatible 端点（LiteLLM proxy、Ollama、各类网关）用 `type: "openai-compatible"` + `base_url`；Anthropic-compatible 网关（如本地聚合代理）用 `type: "anthropic"` + `base_url`。

```bash
# 3. 本地模式直接跑（不需要 server）
tianguan exec --local 'Reply exactly: ok'

# 4. 后台启动服务，走完整 API/SSE 路径
tianguan start                                   # 守护进程模式；serve 则为前台运行
tianguan status                                  # pid + /api/health 探测
tianguan admin bootstrap admin 'your-password'   # 创建首个用户并写入 API token
tianguan exec '用一句话说明你能做什么'
tianguan events --channels 'session:<id>'        # 实时观察 SSE 事件流
tianguan logs -f                                 # 跟踪服务日志；stop/restart 控制生命周期
```

## 概念速览

| 概念 | 说明 | 入口 |
|---|---|---|
| agent | YAML 定义的 LLM 角色，`mode: primary\|subagent`，工具白名单 | `tianguan agent list` |
| session | 一次 agent 对话执行，全量消息落 SQLite | `tianguan session list` |
| workflow | `workflow.json` 声明式 DAG playbook | `tianguan workflow list` |
| alert | syslog/webhook 接入的安全告警，自动提取 IOC | `tianguan alert list` |
| intel | VT/微步多源威胁情报，带缓存 | `tianguan intel lookup ip 1.2.3.4` |
| case | 研判档案，时间线关联告警/会话/工作流/SSH 审计 | `tianguan case list` |
| host/ssh | SSH 主机清单与受控取证执行 | `tianguan host list`、`tianguan ssh exec` |
| skill | SKILL.md 技能包，按需注入 agent 上下文 | `tianguan skill list` |
| task | `--wait=false` 异步任务 | `tianguan task list` |

## 机器优先 CLI 与外接 Agent

所有读命令支持 `--output-format json`（stdout 即唯一 JSON 文档），exit code 语义稳定：`0` 成功 / `1` 业务失败 / `2` 用法错误 / `3` 认证失败 / `4` server 不可达。

tianguan 不做 MCP；外部 Agent（Claude Code、Codex、其他通用 agent）通过 **adapter skill** 学会操作 tianguan：

```bash
tianguan skill export-adapter --dir ./adapter-out
```

导出三个 SKILL.md 包（`tianguan-cli`、`tianguan-investigate`、`tianguan-playbook-dev`），拷贝到外部 agent 的 skill 目录即可。已验证外部 agent 能按 SOP 完成「fast path 情报/告警关联 → triage 慢路径 → case 归档」全流程，零人工改代码。

## 安全边界

- 默认只绑定 `127.0.0.1`；跨机访问请走 SSH tunnel 或反向代理（V1 无 TLS）
- secret（API token、LLM key、SSH 凭据）只存 `~/.tianguan/secrets/secrets.json`（0600），`hosts.json`/config 只存 `secret://` 引用
- API token 服务端只存 SHA-256 hash；密码 bcrypt
- SSH 无 insecure 跳过开关：host key pin 或 known_hosts 必选其一；审计只记录命令 digest
- `bash`、`ssh_exec` 等高风险工具受权限模型约束，headless 下需显式授权
- SKILL.md 内容只是 prompt 上下文，不自动执行其中命令

## 文档

- [docs/PRD.md](docs/PRD.md)：产品需求与成功指标
- [docs/architecture.md](docs/architecture.md)：架构决策与模块设计
- [docs/SPEC.md](docs/SPEC.md)：API/CLI/文件格式/事件的机器可读契约
- [AGENTS.md](AGENTS.md)：本仓库的 agent 工作约定与验证方式

## 开发

```bash
go test ./...
go test -race ./...
go vet ./...
staticcheck ./...
go build -o bin/tianguan ./cmd/tianguan
```

发布由 goreleaser 在 CI 中产出三平台压缩包（CGO_ENABLED=0）。

## License

许可证尚未确定，当前保留所有权利（all rights reserved）。在 LICENSE 文件落地前，请勿将本仓库视为开源授权软件。
