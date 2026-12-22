# `packages/protocol/` — 共享协议与契约定义

存放 `server/`、`node-runner/`、`runtime/bot-runtime/` 与 `apps/web/` 共享的消息信封、节点注册、派工指令、Skill 缓存校验、流式事件与错误码契约定义。

## 云电脑

`/api/v1/nodes` 与工作台中的 `node_id:"cloud"` 为云电脑。`agents`、`engines`、`default_worker_engine` 只投影生效的执行选择，不支持实体机托管 CLI、扫描或 Agent 开关。云电脑用 `GET /api/v1/cloud/agents?view=execution` 读取已就绪来源，用 `PATCH /api/v1/cloud/preferences` 提交 `agent` 动作或兼容旧 `exec`；全关时不继承平台推荐。单派派用 `PATCH /api/v1/bots/{id}` 设置 `chat`，传 null 跟随平台推荐，详见[模型契约](../../server/README.md#云端模型与受控登录)。[远程 MCP](../../server/README.md#账号级远程-mcp) 属于账号，不是节点注册能力。

## 设备第三方工具

[DeviceTool](device_tools.go) 是注册、心跳、扫描和工作台共用的公开快照：`status` 仅取 `not_installed/logged_out/logged_in`，未登录时账号字段为空，离线时不允许远程登录。首批注册 GitHub。

实体电脑的 `tool_login_start/tool_login_status/tool_login_cancel/tool_logout` 使用连接内 `request_id` 与 `tool_result` 配对。状态查询及取消另带 `session_id`。一次性挑战仅位于 `tool_login`，不属于 `tools`；终态清除挑战，登录或退出后主动更新心跳。云电脑同一 HTTP 契约由 Runtime 执行，不使用共享宿主账号。

## Worker 节点消息

| 类型 | 载荷 |
| --- | --- |
| `worker_running` | `worker_id`，已启动；续跑携带 `command_id` 与 `decision_id` |
| `worker_usage` | 仅在 Core 的 `registered.supports_worker_usage=true` 时发送。携带 `worker_id` 和 `usage:{resume_index,model?,input_tokens,output_tokens,seq,final}`；每次启动以已接收的续跑决策数为段号，`seq` 从 1 递增，发送本段完整累计快照（输入含缓存，输出含思考）。无计数不发送。 |
| `heartbeat` | `active_worker_ids?: string[]`；每 15 秒发送当前活跃 ID 集合，`[]` 表示空闲，省略表示未声明活跃集 |
| `worker_result` | `worker_id`、`status`（`succeeded` / `failed` / `canceled`）、`log`（终态摘要，最多 8 KiB UTF-8）；失败或取消可附 `failure:{code,reason,suggested_action,exit_code?}`。Core 按白名单码和数字退出码重建文案，旧节点只解析 `log` 中已知信号。 |

Worker 执行输出仅供节点本地提取最终答复，工具调用和过程日志不进入节点消息流。

`worker_question` 可附带 `session_ref`（执行器会话引用）；`worker_resume` 携带 Job、原问题 ID 和用户决定，可保留原问题标题与摘要。`cancel` 是每张有效卡片的独立动作，不要求模型在 options 中声明；服务端可使用 WorkerOptionAllowed 校验。

`worker_command_ack` 确认持久接单，重连后使用 `worker_reconcile` 与 `worker_reconcile_result` 对账未开工指令，避免重复执行。云电脑与本地执行器共用该协议。

## Agent 按需探测

支持的非云节点在 `register` 中附加 `probe_agents_supported: true`（旧端省略）。Core 可在当前节点连接发送 `probe_agents_request`，仅携带 32 位小写十六进制 `request_id`。节点异步回传同 ID 的 `probe_agents_result`，成功载荷为现有 `detected_engines` 和 `agent_probes`（空列表明确表示无结果）；失败则仅带 `error`（`AGENT_PROBE_BUSY`、`AGENT_PROBE_TIMEOUT`、`AGENT_PROBE_UNAVAILABLE`）。不得下发待执行命令或路径，也不回传本机安装路径、参数、凭据。未声明能力的旧节点继续通过注册与心跳上报。

## Codex 重置卡

Core 通过当前节点连接发送 `codex_reset_credits_read` 或 `codex_reset_credits_consume`，用 `request_id` 匹配 `codex_reset_credits_result`。兑换请求的 `reset_credit_request` 包含可空 `credit_id` 和 `idempotency_key`；结果的 `reset_credit_result` 包含卡片摘要、兑换结果及可选额度快照。摘要 `available_count` 为可用张数，`credits:null` 表示仅知道张数。兑换结果为 `reset`、`nothingToReset`、`noCredit`、`alreadyRedeemed`。凭据、账户标识和 CLI 诊断不进入协议。
