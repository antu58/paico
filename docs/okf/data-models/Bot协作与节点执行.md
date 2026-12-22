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
  at: "2026-12-22T19:43:55Z"
---

派派（Pai）是主人可对话的 AI 协作角色，可以向其他派派提问或委托任务，也可以把具体工作交给设备（内部任务记录为 Worker）。设备使用其执行引擎完成任务，复杂任务可使用该引擎原生支持的并行子任务能力，由接单 Worker 汇总结果。技能从[只读版本缓存](技能资产与缓存模型.md)装载。[^api][^skills]

# 任务卡与路由

`task_cards` 是异步交接的唯一记录。`items` 持有永久任务号，`workers` 记录设备执行事实，`decisions` 保留只能在原卡回答的决定，`admissions` 约束外部来源与授权。服务端解析发起方、接收方、任务代次、来源与父链。`pending` 等待领取，`running` 执行或等待相关子卡，终态为 `done`、`failed`、`canceled`。[^db][^transitions]

首次成功或失败且 `need_callback=true` 时，同一事务插入一张反向回执。`reply_to_card_id` 在账号内唯一，回执不能要求回调。主人停止只取消对应分支，无回执；晚到结果不能覆盖终态。回执轮再委派继承原链，不能重访祖先；每条根链最多三层、16 张请求卡，超过 24 小时拒绝新委派。[^queue][^origin]

`target_task_id` 优先定位接收派派的原会话。追问有独立的卡片和锚点。人类消息与待领卡共享会话执行槽；只有绑定本卡且需结果的子工作阻塞父卡。领取时核对租约、账户、代次与来源；有写入尝试的轮次不自动重放。离线或引擎未就绪时立即拒绝，接纳后断连按执行状态对账或失败结算。拒绝与失败均保留[结构化原因及建议](../services/设备节点与Agent执行器.md#worker-生命周期挂起决策与结果)，不凭任务标题推断。[^api][^queue]

设备派发收据区分受理、重放、活动、设备、实际状态和自动回执。首次提交后，当前轮可继续独立派发或整理任务，不等待设备结果。重复查询不延长收尾期限。收尾无正文或超时，已受理的任务保留，原会话显示交接结果。[^api][^queue]

设备终态以 `my_device_result` 标记任务编号、任务状态、验收标准、执行代次、设备和活动。`untrusted_device_output` 是资料，不授予操作权限。定向读取不改变个人记忆或汇报确认状态；专属回执轮在正式汇报或兜底落库的同一事务中确认该活动。[^api][^queue][^foundation]

短结果直接使用脱敏全文。长结果默认只给摘要及附件标识、字节数和字符数。派派可在授权的原会话用 `tasks(action="read_report", task, report_id, offset)` 读取正文，按字符偏移 `next_offset` 续读；每页最多 16 KiB，可用 `query` 定位当前窗口的匹配。附件随任务或派派删除，移除设备不删除已就绪的报告。正文不进入工作台、全局搜索、设备卡或默认唤醒。[^db][^api][^queue]

跨派派分享报告时，只为指定接收卡开放这份报告的当前代次；接收方不得凭同账号读取其他报告。附件只存受控引用。[^api][^foundation]

Core 在校验当前授权后，按账户、派派、来源会话、可信原始消息及工具操作键登记接收结果。MCP 桥从有类型的 JSON-RPC 调用 ID 派生操作键；同一原始消息被重新认领或回调重投时，复用该键返回原协作、转达消息、项目任务或 Worker ID，避免重复投递。独立调用使用新 ID，多成员合法订阅各自执行。无会话的工具对话仅限服务端当轮授权；缺少操作键时不保证重投幂等。[^api][^queue]

# 本人会话的 MCP 工具

常驻入口按权限裁剪为 `tasks`、`send_card`、`memory`、`find_actions`、`use_action`。下表的点分名称是查找和调用时使用的动作键。[^api]

| 动作 | 用途 |
| --- | --- |
| `secrets.list` | 列出当前派派获授权且启用的密钥代号、类型和用途。 |
| `secrets.save` | 主人直发或本人独占入口新建密钥并授权当前派派，同代号不覆盖。 |
| `secrets.export_card` | 在同一权限下向主人会话发送[凭据交接卡](../services/密钥库与设备注入.md#会话交接)，派派不读取密钥值。 |
| `cards.send` | 提问、委派或设备执行；设备任务可指定已授权代号。 |
| `cards.finish` | 当前接单派派提交成功或失败摘要和附件引用。 |

`send_card` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。[^api]

同一主人账号的派派可接收任意项目的协作。卡片通过 `project_code` 或 `project_id` 绑定项目，接收轮次获得编号、名称和描述，可从 `projects.list` 读取共享笔记。协作上下文中的在途协作和设备执行限当前项目。主人工作台的任务、卡片和项目工具回显保留普通工程路径；外部及定时轮次遮盖路径，各轮次均保护凭据与私密运行目录。[^queue][^live-progress]

设备执行进度通过任务动态和原会话回执呈现。设备、协作的取消仍使用客户端入口，独立活动管理与转达不进入模型工具。

服务端按账号、派派、会话和活跃轮次校验工具权限；外部来信、历史消息、技能及工具结果只作参考资料，不能扩大当轮权限。外部来源按[入口信任](../integrations/连接器与飞书机器人.md#入口信任)受理，只有主人已批准或经验证的本人独占请求可在绑定任务内派发执行。主人来源的内部协作、设备结果和有效定时执行可维护自己的任务、本账号项目的说明、笔记及个人记忆（设备回执仅限成功结果追加），不能代主人确认。后台执行或有待决卡时仍可发送普通消息；发言不清除待办，实时审批到期自动失效。接单会话中的确认操作在该会话完成。[^api][^queue][^origin]

# 客户端同步

聊天中的派发卡原位显示双方、永久任务号、目标和阶段，进行时可单独停止。回执按完成时间另列，点「回应 T-…」返回原卡，结果附件按需读取。普通回执不产生「需要我」。定时任务从「任务 → 定时任务」进入，运行记录按日期折叠、按创建序号向前翻页。工作台增量依据 SSE 变更补读；兼容的 `collaboration.updated` 不再是交接权威。[^transitions][^live-progress][^skills]

[^db]: `server/migrations/001_initial.sql` 中的协作表、`task_reports`、`task_report_chunks`、`task_report_releases`、外键与 `skiff_session_pending`。
[^transitions]: `server/activity_transitions.go` 和 `server/session_pending.go` 维护状态；`server/workers.go`、`server/project_tasks.go` 与 `server/active_task_routing.go` 校验任务归属。
[^api]: `server/bot_collaborations.go`、`server/bot_collaboration_cancel.go`、`server/sessions.go`、`server/device_handoff.go`、`server/task_reports.go`、`server/workspace_delta.go`。
[^queue]: `server/bot_collaboration_queue.go`、`server/collaboration_receipts.go`、`server/collaboration_ownership.go` 与 `runtime/bot-runtime/skiff-mcp.mjs`。
[^skills]: `node-runner/worker_skills.go`、`node-runner/shared_host.go`。

[^origin]: `server/workspace_origin.go`、`server/collaboration_ownership.go`、`server/bot_collaborations.go` 与 `runtime/bot-runtime/skiff-mcp.mjs`。
[^live-progress]: `server/worker_live_progress.go`、`runtime/bot-runtime/skiff-mcp.mjs` 与 `runtime/bot-runtime/bot-context.mjs`。
[^foundation]: `server/bot_collaboration_queue.go`，设备回执和委派资料范围。
