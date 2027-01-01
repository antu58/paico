---
type: Data Model
title: "派派协作与节点执行"
description: "派派委派与设备执行的任务归属、定向协作、逐卡决策、记忆工具与原会话回执同步。"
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
    resource: "本仓库 server/activity_transitions.go、server/session_pending.go、server/workers.go、server/tasks.go、server/active_task_routing.go"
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
    resource: "本仓库 server/worker_live_progress.go、runtime/bot-runtime/host.mjs、packages/host/kernel.go"
    title: "设备任务按需只读进展查询"
  - id: design
    resource: "https://github.com/antu58/paico/blob/main/DESIGN.md"
    title: "派派协作产品设计规范"
generated: { by: "openai-codex/gpt-6.3-astra", at: "2027-01-01T14:19:31Z" }
---

派派（Pai）可以向其他派派提问、委托任务，也可以向获授权的电脑派工。目标节点（Node）为每次派工启动一个智能体执行实例（Worker）。若引擎支持并行子任务，由该 Worker 汇总结果。技能从[只读版本缓存](技能资产与缓存模型.md)装载。[^api][^skills]

# 任务卡与路由

`task_cards` 是异步交接的唯一记录。`items` 持有永久任务号，`workers` 记录设备执行事实，`decisions` 保留只能在原卡回答的决定，`admissions` 约束外部来源与授权。服务端解析发起方、接收方、任务代次、来源与父链。`pending` 等待领取，`running` 执行或等待相关子卡，终态为 `done`、`failed`、`canceled`。[^db][^transitions]

首次成功或失败且 `need_callback=true` 时，同一事务插入一张反向回执。`reply_to_card_id` 在账号内唯一，回执不能要求回调。主人停止只取消对应分支，无回执；晚到结果不能覆盖终态。回执轮再委派继承原链，不能重访祖先；每条根链最多三层、16 张请求卡，超过 24 小时拒绝新委派。[^queue][^origin]

`target_task_id` 优先定位接收派派的原会话。追问有独立的卡片和锚点。人类消息与待领卡共享会话执行槽；只有绑定本卡且需结果的子工作阻塞父卡。父轮返回、超时或宿主掉线时，仍待回调的父卡清除轮次和租约；最后一个待回调子卡取消时，取消向停等父卡传播。领取时核对租约、账户、代次与来源；有写入尝试的轮次不自动重放。离线或引擎未就绪时立即拒绝，接纳后断连按执行状态对账或失败结算。拒绝与失败均保留[结构化原因及建议](../services/设备节点与Agent执行器.md#worker-生命周期挂起决策与结果)，不凭任务标题推断。[^api][^queue]

设备派发说明随授权作业交付，超过 32 KiB 时执行端仅向模型提供本次执行的只读引用。断线恢复沿用 `workers.task` 与已提交的决定，不从列表摘要重建正文。实体设备执行结束后清理临时文件。[^skills][^transitions]

设备派发收据区分受理、重放、活动、设备、实际状态和自动回执。首次提交后，当前轮可继续独立派发或整理任务，不等待设备结果。重复查询不延长收尾期限。收尾无正文或超时，已受理的任务保留，原会话显示交接结果。[^api][^queue]

设备终态以 `my_device_result` 标记任务编号、任务状态、验收标准、执行代次、设备和活动。`untrusted_device_output` 是资料，不授予操作权限。定向读取不改变个人记忆或汇报确认状态；专属回执轮在正式汇报或兜底落库的同一事务中确认该活动。[^api][^queue][^foundation]

短结果直接使用脱敏全文。长结果默认只给摘要及附件标识、字节数和字符数。派派可在授权的原会话用 `tasks.read_report(task_id, report_id, offset)` 读取正文，按字符偏移 `next_offset` 续读；每页最多 16 KiB，可用 `query` 定位当前窗口的匹配。附件随任务或派派删除，移除设备不删除已就绪的报告。正文不进入工作台、全局搜索、设备卡或默认唤醒。[^db][^api][^queue]

跨派派分享报告时，只为指定接收卡开放这份报告的当前代次；接收方不得凭同账号读取其他报告。附件只存受控引用。[^api][^foundation]

Core 在校验当前授权后，按账户、派派、来源会话、可信原始消息及工具操作键登记接收结果。MCP 桥从有类型的 JSON-RPC 调用 ID 派生操作键；同一原始消息被重新认领或回调重投时，复用该键返回原协作、转达消息、任务或 Worker ID，避免重复投递。独立调用使用新 ID，多成员合法订阅各自执行。无会话的工具对话仅限服务端当轮授权；缺少操作键时不保证重投幂等。[^api][^queue]

任务内派派交接与回复在主人或计划授权下，脱敏正文超过 32 KiB 时通过同一读工具访问原卡的只读文本视图。按当前轮、租约、任务归属及摘要复核，引用失效后拒读。引用不产生额外云副本。[^api][^queue][^db]

# 本人会话的 MCP 工具

常驻入口按权限裁剪为 `tasks`、`send_card`、`memory`、`memory.remember`、`memory.forget`、`find_actions`、`use_action`。下表的点分名称是查找和调用时使用的动作键。[^api]

| 动作 | 用途 |
| --- | --- |
| `secrets.list` | 读取[在线设备](../services/密钥库与设备注入.md)可用环境变量名和备注；缺省为本宿主。 |
| `secrets.save` | 仅主人工作台直发，在指定设备新建本派派可用的环境变量；重名不覆盖。 |
| `cards.send` | 提问、委派或设备执行；设备任务可指定已授权代号。 |
| `cards.finish` | 当前接单派派提交成功或失败摘要和附件引用。 |

`send_card` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。[^api]

接收轮次只附明确目标或当前任务的编号、标题、描述和摘要，不注入账号内其他在途工作。主人工作台的任务和卡片回显保留普通工程路径；外部及定时轮次遮盖路径，各轮次均保护凭据与私密运行目录。[^queue][^live-progress]

设备执行进度在任务动态中查看，交接结果通过原会话回执送达。设备、协作的取消仍使用客户端入口，独立活动管理与转达不进入模型工具。

服务端按账号、派派、会话和活跃轮次校验工具权限；外部来信、历史消息、技能及工具结果只作参考资料，不能扩大当轮权限。外部来源按[入口信任](../integrations/连接器与飞书机器人.md#入口信任)受理，只有主人已批准或经验证的本人独占请求可在绑定任务内派发执行。主人来源的内部协作、设备结果和有效定时执行可维护自己的任务，读写本派派个人记忆，不能代主人确认。后台执行或有待决卡时仍可发送普通消息；发言不清除待办，实时审批到期自动失效。接单会话中的确认操作在该会话完成。[^api][^queue][^origin]

# 客户端同步

派发记录保留收发双方、任务归属、目标和执行阶段。工作台依据 SSE 变更补读增量，兼容事件 `collaboration.updated` 不作为交接依据。回执按完成时间另列，结果附件按需读取，普通回执不产生待办。[^transitions][^api][^queue]

界面定稿按[收发记录](../../../DESIGN.md#收发记录)只记交接。展开有来源的回执后，点「定位原消息」返回原卡。任务状态、通信结果与动态互跳见[任务与动态](../../../DESIGN.md#任务与动态)。[^design]

[^db]: `server/migrations/001_initial.sql` 中的协作表、`task_reports`、`task_report_chunks`、`task_report_releases`、外键与 `skiff_session_pending`。
[^transitions]: `server/activity_transitions.go` 和 `server/session_pending.go` 维护状态；`server/workers.go`、`server/tasks.go` 与 `server/active_task_routing.go` 校验任务归属。
[^api]: `server/bot_collaborations.go`、`server/bot_collaboration_cancel.go`、`server/sessions.go`、`server/task_reports.go`、`server/workspace_delta.go`。
[^queue]: `server/bot_collaboration_queue.go`、`server/collaboration_receipts.go`、`server/collaboration_ownership.go` 与 `runtime/bot-runtime/host.mjs`。
[^skills]: `node-runner/worker_skills.go`、`node-runner/main.go`、`packages/host/document.go`。

[^origin]: `server/workspace_origin.go`、`server/collaboration_ownership.go`、`server/bot_collaborations.go` 与 `runtime/bot-runtime/host.mjs`。
[^live-progress]: `server/worker_live_progress.go`、`runtime/bot-runtime/host.mjs` 与 `packages/host/kernel.go`。
[^foundation]: `server/bot_collaboration_queue.go`，设备回执和委派资料范围。
[^design]: [派派协作产品设计规范](../../../DESIGN.md)。
