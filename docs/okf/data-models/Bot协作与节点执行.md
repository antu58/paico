---
type: Data Model
title: "派派协作与节点执行"
description: "派派委派与设备执行的任务归属、定向协作、逐卡决策及原会话回执。"
tags: [派派, Worker, 协作, 会话, MCP]
sources:
  - id: foundation
    resource: "本仓库 server/bot_collaboration_queue.go"
    title: "设备回执和委派资料范围"
  - id: db
    resource: "https://github.com/antu58/paico/blob/main/server/migrations/001_initial.sql"
    title: "协作表约束与待决条件"
  - id: api
    resource: "https://github.com/antu58/paico/blob/main/server/bot_collaborations.go"
    title: "所有者协作工具与状态机"
  - id: transitions
    resource: "本仓库 server/activity_transitions.go、server/session_pending.go、server/workers.go、server/project_tasks.go、server/active_task_routing.go"
    title: "任务归属、卡片与待决状态的事务同步"
  - id: queue
    resource: "https://github.com/antu58/paico/blob/main/server/bot_collaboration_queue.go"
    title: "接单执行与会话回执队列"
  - id: skills
    resource: "/data-models/技能资产与缓存模型.md"
    title: "技能版本与运行时装载"
  - id: origin
    resource: "本仓库 server/workspace_origin.go、server/collaboration_ownership.go"
    title: "轮次源头透传与工作台写权限"
  - id: live-progress
    resource: "本仓库 server/worker_live_progress.go、runtime/bot-runtime/skiff-mcp.mjs、runtime/bot-runtime/bot-context.mjs"
    title: "设备任务按需只读进展查询"
generated:
  by: "pi/gpt-6.3-astra"
  at: "2026-12-16T09:03:32Z"
---

派派（Pai）是主人可对话的 AI 协作角色，可以向其他派派提问或委托任务，也可以把具体工作交给设备（内部任务记录为 Worker）。设备使用其执行引擎完成任务，复杂任务可使用该引擎原生支持的并行子任务能力，由接单 Worker 汇总结果。技能从[只读版本缓存](技能资产与缓存模型.md)装载。[^api][^skills]

# 协作单与路由

每单记录所属账号、发起派派和原会话、原卡消息、接单派派和接单会话。新单默认创建独立会话，来源保存为 `source_bot_id` 和 `collaboration_id`。追问或返工引用原单，沿用两端会话及原定向任务 ID；目标任务已完成仍可沿原单继续，不能把同一协作单切换到同会话的其他任务。发送方可带项目编号和前置单，同单链路最多三跳，每个派派仅出现一次。协作单的 `root_origin` 记录最初触发源（owner_workbench、external_im、external_webhook、schedule、memory_upkeep、business_event），多跳不变；不同来源不得跟进已有协作单来提升权限。关联设备任务及后续回执保留可信根源，定向转发记录 source.root_origin。[^db][^api][^origin]

派派先查[任务与动态](个人工作台与项目模型.md#项目任务与动态)。`collaborations.send` 的 `task_id` 或 `task_code` 指定父任务；`target_task_id` 定位接单派派的原会话，派工间隙也能送达。新单未指定父任务时优先挂到定向任务，否则创建任务。挂活动的父任务必须为 `doing`，定向投递本身不启动任务。`target_session_id`、`target_activity` 与项目条件须指向同一目标。无定向目标时创建独立接单会话。原会话按顺序处理前台输入、协作请求和回执。[^api][^queue][^transitions]

每条动态以 `task_id + activity_id` 定位。派派协作用协作单 ID，设备执行用 Worker ID，主人决策用卡片消息 ID。`syncCollaboration` 与 `syncWorker` 在账号锁和业务事务内更新原卡与会话状态。专用会话随协作单传递待办；共享会话只向上游传递该单所属的待决执行和需回执子单，不把无关卡片算给发起人。[^transitions]

定向请求入队即产生带 `source.kind=collaboration` 的用户消息。来源字段包含 `session_id`、`bot_id`、`bot_name`、`collaboration_id` 和 `channel=session`，可用 `project_id`、`target_task_id`、`worker_id` 定位所选任务。待处理的协作来信由协作单管理，通过协作单撤回。发起方始终保留协作卡。`expect_reply` 新单默认 `true`；仅单向交办或补充任务动态且无需回传时传 `false`。追加时省略沿用原值，显式布尔值可切换；`null` 等同省略。[^db][^api]取消定向单时，服务端仅围绕该单及其下级协作停止所属轮次和设备任务；原会话、既有设备任务与其他来信继续保留。[^db][^api]

| 状态 | 卡片与调度 |
| --- | --- |
| `queued` | 等待可用执行槽或未完成的前置单。 |
| `running` | 接单派派执行，可写入最多 240 字的阶段进度。 |
| `waiting_user` | 接单会话有待确认项；点卡片进入接单会话处理。只有需要回执时，来源会话才显示待确认状态。 |
| `completed` | 保留脱敏结果、解除依赖，按 `expect_reply` 投递回执。 |
| `failed` | 保留错误摘要、解除依赖，按 `expect_reply` 投递回执。 |
| `canceled` | 中止接单对话和下游执行，卡片保留取消状态。 |

接单派派可显式提交结果。正常回复后，服务端检查未完成 Worker、待确认项、需要回执的下级协作及待处理轮次，条件满足时保留最多 1200 字的脱敏结果。单向协作无论完成或失败都只更新原卡，不给发起会话新增回执、未读或模型轮次，也不阻塞其父协作；接单会话照常运行和提醒主人。需要回执时，原卡、未读、依赖就绪和待投递回执同事务生效；发起会话忙碌时，回执排队串行处理。[^api][^db][^queue]

未尝试写操作的接单轮次遇瞬时故障，沿用原请求最多尝试三次。收尾失败时，已提交结果保持有效；有在途子任务、监听或回执时，父协作等待下游结果。来自同一主人指令的待处理协作回执合并汇报，包括退避中的回执；明确要求统一汇报时等待各路终态，要求分阶段时分开处理。[^queue]

设备终态以 `my_device_result` 单独标记任务编号、任务状态、验收标准、执行代次、设备、活动和终态，实际输出放在 `untrusted_device_output`，不能作为授权。原会话活跃轮次通过 `activities.list` 或 `activities.inspect` 实际读到 `succeeded`、`failed`、`canceled` 时，Core 与路由器共用账号锁，消费该 Worker 的一次性监听或未认领回执。未读终态、其他会话观察和已认领回执不受影响。[^api][^queue][^foundation]

派发设备任务只创建正文为空的动态卡，以 `worker_ids`、`workers` 标记任务。终态事务更新卡片、会话状态、未读和预览，不写派派答复。派发时绑定原派派和会话的一次性监听，由[业务事件路由](../services/云端大脑与调度服务.md#业务事件订阅与会话标题)消费匹配终态并安排一条 `worker_receipt`。正常情况下只有模型汇报；引擎不可用或三次尝试均失败时，Go 调度器才按设备实际成功、失败或取消状态及脱敏摘要幂等写入提示并确认回执。任务结果仍在动态卡上，历史系统回执保留兼容投影。[^db][^queue]

Core 在校验当前授权后，按账户、派派、来源会话、可信原始消息及工具操作键登记接收结果。MCP 桥从有类型的 JSON-RPC 调用 ID 派生操作键；同一原始消息被重新认领或回调重投时，复用该键返回原协作、转达消息、项目任务或 Worker ID，不再投递。独立调用使用新 ID，多成员合法订阅各自执行。无会话的工具对话仅限服务端当轮授权；缺少操作键时不保证重投幂等。[^api][^queue]

# 本人会话的 MCP 工具

常驻入口按权限裁剪为 `tasks`、`use_device`、`ask_pai`、`find_actions`、`use_action`。下表的点分名称是查找和调用时使用的动作键。[^api]

| 动作 | 用途 |
| --- | --- |
| `collaborations.send` | 传入目标派派、类型、标题、正文和可选活动目标、`expect_reply`，返回协作单与在途提醒。 |
| `tasks.list` | 读取任务编号、状态、动态、派派和来源会话；用 `status=planned` 单查计划。 |
| `collaborations.forward` | 将相关补充发回自己的原任务会话，优先使用 `target_task_id`。 |
| `collaborations.list` | 按发出或收到、项目、协作 ID 和活跃状态查询，读取进度、耗时及阻塞原因。 |
| `collaborations.progress` | 接单会话更新来源卡片上的阶段说明。 |
| `collaborations.reply` | 接单会话提交成功或失败摘要。仅本轮接单或有活跃接单时提供 reply/progress。 |
| `collaborations.cancel` | 收回在途协作，级联停止下级协作和节点 Worker。 |
| `activities.list` | 读取本派派派出的节点任务，可按当前会话、活动 ID 或活跃状态筛选。 |
| `activities.inspect` | 必填 `activity`，只读查看本派派设备任务的实时阶段、排队位次、最近动作、静默时间和待确认问题。 |

`activities.list` 和 `activities.inspect` 分别返回活动列表和进度详情。本人工作台与可信接单轮次沿用相同账号、派派归属校验；无关派派及跨账号查询返回 403。成功响应融合 Worker、Task、项目、节点、引擎、状态、待确认卡和节点内存快照（`live_source=node_live`）。终态直接使用数据库结果；在线节点无能力、离线、超时或未找到记录时使用数据库状态与 `log_summary`，附 `live_note` 解释实时数据不可用。派派据实汇报进展，不把长时间静默直接判为卡死，也不因查看进度打断或重派任务。[^live-progress]

服务端按账号、派派、会话和活跃轮次校验工具权限；外部来信、历史消息、技能及工具结果只作参考资料，不能扩大当轮权限。外部渠道不能直接协作、转发或执行，只能提交待主人批准的提议。主人直发可请求受控配置；主人来源的内部协作、设备结果和有效定时执行可维护自己的任务、参与项目的笔记、个人记忆和技能挂载，不能代主人确认。后台执行或有待决卡时仍可发送普通消息；发言不清除待办，实时审批到期自动失效。接单会话中的确认操作在该会话完成。[^api][^queue][^origin]

# 客户端同步

协作变化产生包含 `expect_reply` 的 `collaboration.updated`，写入同事务变更日志。客户端通过 SSE 触发工作台增量读取，以 `collaborations` 更新卡片和输入框上方的状态胶囊，以 `session_ids` 合并受影响会话。输入区的待确认清单定位本地卡片或转入接单会话。[^db][^api]

[^db]: `server/migrations/001_initial.sql` 中的协作表、外键与 `skiff_session_pending`。
[^transitions]: `server/activity_transitions.go` 和 `server/session_pending.go` 维护状态；`server/workers.go`、`server/project_tasks.go` 与 `server/active_task_routing.go` 校验任务归属。
[^api]: `server/bot_collaborations.go`、`server/bot_collaboration_cancel.go`、`server/sessions.go`、`server/workspace_delta.go`。
[^queue]: `server/bot_collaboration_queue.go`、`server/collaboration_receipts.go`、`server/collaboration_ownership.go` 与 `runtime/bot-runtime/skiff-mcp.mjs`。
[^skills]: `node-runner/worker_skills.go`、`node-runner/shared_host.go`。

[^origin]: `server/workspace_origin.go`、`server/collaboration_ownership.go`、`server/bot_collaborations.go` 与 `runtime/bot-runtime/skiff-mcp.mjs`。
[^live-progress]: `server/worker_live_progress.go`、`runtime/bot-runtime/skiff-mcp.mjs` 与 `runtime/bot-runtime/bot-context.mjs`。
[^foundation]: `server/bot_collaboration_queue.go`，设备回执和委派资料范围。
