# `packages/protocol/` — 共享协议与契约定义

存放 `server/`、`node-runner/`、`runtime/bot-runtime/` 与 `apps/web/` 共享的消息信封、节点注册、派工指令、Skill 缓存校验、流式事件与错误码契约定义。

## 宿主与执行设备

桌面和无头 Server 使用 Host v1，按账号注册真实节点。受信托管节点由 Core 验证签发、归属与代次，通过 `managed_models:true` 声明独立选模能力，设备端目录和双默认由受信服务提供。见[接入契约](../../server/README.md#受信托管宿主可选)。

[ModelSelection](model.go) 包含 `provider,model,thinking,speed`；实体宿主另带 `engine` 指明凭据来源。目录 [ModelOption](protocol.go) 以 `engine + provider + model` 为键，`thinking_levels` 和 `speed_levels` 为空数组时不显示该维度。Host v1 的 `turn.offer`、`turn.start` 和 Worker Job 均平铺传输选择字段，绝不传供应商凭据。

具体模型的 `speed` 只写 `standard` 或 `fast`，缺省为标准。旧值 `priority` 读为快速，`normal` 和 `default` 读为标准。未知值拒绝。可加速目录返回 `["standard","fast"]`，空目录档位只支持标准。切换模型不继承上一模型的快速选择。清空整份派派覆盖仍按宿主默认解析。

## 设备第三方工具

[DeviceTool](device_tools.go) 是注册、心跳、扫描和工作台共用的公开快照：`status` 仅取 `not_installed/logged_out/logged_in`，未登录时账号字段为空，离线时不允许远程登录。首批注册 GitHub。

实体电脑的 `tool_login_start/tool_login_status/tool_login_cancel/tool_logout` 使用连接内 `request_id` 与 `tool_result` 配对。状态查询及取消另带 `session_id`。一次性挑战仅位于 `tool_login`，不属于 `tools`；终态清除挑战，登录或退出后主动更新心跳。

本机 `turn.finish` 可携带 `usage:{input_tokens,cached_input_tokens?,output_tokens}`，按当前轮全部模型调用合计。缓存读取是输入的子集，思考计入输出；无计数时省略，失败诊断仍只允许固定字段。

## 设备执行消息

节点通过同一条连接报告多个执行实例（Worker）的状态。`node_id` 标识电脑，`worker_id` 标识一次执行。

| 类型 | 载荷 |
| --- | --- |
| `worker_running` | `worker_id`，已启动；续跑携带 `command_id` 与 `decision_id` |
| `worker_usage` | 仅在 Core 的 `registered.supports_worker_usage=true` 时发送。开源 Core 不声明此能力，忽略旧节点的用量帧，继续接收同连接的执行结果。携带 `worker_id` 和 `usage:{resume_index,model?,input_tokens,cached_input_tokens?,output_tokens,seq,final}`；每次启动以已接收的续跑决策数为段号，`seq` 从 1 递增，发送本段完整累计快照（输入含缓存，输出含思考）。无计数不发送。 |
| `heartbeat` | `active_worker_ids?: string[]`；每 15 秒发送当前活跃 ID 集合，`[]` 表示没有活跃执行，仍可能有待确认结果。旧节点省略表示未声明活跃集 |
| `worker_result` | `worker_id`、`status`（`succeeded` / `failed` / `canceled`）、`log`（终态摘要，最多 1600 字符）。失败或取消可附 `failure:{code,reason,suggested_action,exit_code,diagnostics?}`。Core 按白名单码和数字退出码重建文案；`device_blocked` 仅保留通过校验的简短原因，无原因或不安全则回退通用失败。旧节点只解析 `log` 中已知信号。 |
| `worker_result_ack` | 协商 `worker_runtime_v1` 后由 Core 回传 `worker_id` 与同次 `decision_id`。已提交、重复、已取消和过期交卷均可停止重传。 |

双方在 `register` 与 `registered` 声明 `worker_runtime_v1` 后，注册和心跳显式携带 `active_worker_ids`。同帧的 `reconcile` 用 `worker_id`、`decision_id` 和 `status` 标明排队、运行、待答，或待确认的 `result` / `question`。注册回包的 `drop` 要求停止旧单，`superseded` 只淘汰旧尝试。普通交卷和非实时提问按尝试重传至确认或到期。实时授权只对原连接有效。

`failure.diagnostics` 只传枚举 `stage`、`reason` 和可选信号名、实际进程退出状态 `process_exit_code`（可为零或负数）、终帧与摘要和报告存在位、毫秒耗时及脱敏后的标准流字节数。未启动进程时省略进程退出状态。诊断不含原始输出、业务正文、路径或凭据。

支持 `worker_steer_supported` 的节点通过 `worker_resume` 接收追加引导。末项 `guidance` 非空、选项为空，`question_id` 是本次指令标识，不代表卡片决定。完整 `resume_history` 按序保留决定和引导，合计最多 32 条。新命令取代尚未开工的旧命令；ACK 仅表示持久接收，开工帧绑定当前命令。续跑的提问、报告分块和终态帧必须带本次 `decision_id`（最后一项 `question_id`），首次派工为空。旧版或漏标的续跑回执不能提交报告、修改状态或触发回调。取消优先，待决不接受引导。

`worker_question` 可附带 `session_ref`（执行器会话引用）；`worker_resume` 携带 Job、原问题 ID 和用户决定，可保留原问题标题与摘要。`cancel` 是每张有效卡片的独立动作，不要求模型在 options 中声明；服务端可使用 WorkerOptionAllowed 校验。

`worker_command_ack` 确认持久接单，重连后使用 `worker_reconcile` 与 `worker_reconcile_result` 对账未开工指令，避免重复执行。

## Agent 按需探测

支持扫描的个人节点在 `register` 中附加 `probe_agents_supported: true`（旧端省略）。Core 可在当前节点连接发送 `probe_agents_request`，仅携带 32 位小写十六进制 `request_id`。节点异步回传同 ID 的 `probe_agents_result`，成功载荷为现有 `detected_engines` 和 `agent_probes`（空列表明确表示无结果）；失败则仅带 `error`（`AGENT_PROBE_BUSY`、`AGENT_PROBE_TIMEOUT`、`AGENT_PROBE_UNAVAILABLE`）。不得下发待执行命令或路径，也不回传本机安装路径、参数、凭据。未声明能力的旧节点继续通过注册与心跳上报。

## Codex 重置卡

Core 通过当前节点连接发送 `codex_reset_credits_read` 或 `codex_reset_credits_consume`，用 `request_id` 匹配 `codex_reset_credits_result`。兑换请求的 `reset_credit_request` 包含可空 `credit_id` 和 `idempotency_key`；结果的 `reset_credit_result` 包含卡片摘要、兑换结果及可选额度快照。摘要 `available_count` 为可用张数，`credits:null` 表示仅知道张数。兑换结果为 `reset`、`nothingToReset`、`noCredit`、`alreadyRedeemed`。凭据、账户标识和 CLI 诊断不进入协议。
