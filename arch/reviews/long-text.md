# 长文本与只读引用轻评审

## 范围与决策

目标是保留一次显式粘贴的完整字节和任务正文尾部。非目标包括监听剪贴板、扩大模型窗口、改变外发授权或复制第二套任务和存储协议。四端按原始 Unicode 标量计数，2000 仍内联，2001 起附件化。计入空白和 CRLF 两个标量，组合字符按组成计。按码点避免 UTF-16 和字形簇差异。这个交互界线允许约 8 KB 的普通粘贴，独立于上传容量。图片、文件和输入法优先原生处理。

复用会话草稿和选文件上传。新增入口仅制作唯一 UTF-8 txt。没有用户原件可引用，同机也须取得上传回执。账号、派派、会话、宿主绑定后经云附件（5 件，各 20 MiB）或设备直传（10 件）进入会话，卡片和模型消费原附件。移除、撤销、会话删除沿用各自生命周期。未确认不得当成已上传，失败保留可恢复来源，未知结果须对账。禁止改投和后台读取。

## 正文审计与处置

| 生产与边界 | 权威与消费 | 决策 |
| --- | --- | --- |
| server/tasks.go taskText，标题 120，普通字段 4000，部分 8000 码点 | items → 任务详情、后续轮次 | 超限显式拒绝，保留字段校验 |
| node-runner/worker_report.go 设备完成、失败 | 脱敏后 1600 码点摘要，完整报告按 32 KiB 帧进 task_reports 和 task_report_chunks → 回执、客户端和 readTaskReport | 保持摘要预算和原分片，已修复跨多个短帧检索 |
| server/task_reports.go 读工具 | 限本人原派派会话或有效协作卡、任务代次和摘要，16 KiB 页和码点游标 | 不扩大单页，撤权或过期拒绝，未提交不可见 |
| server/mcp_client.go 工具结果 | 4096 码点文本与 16 KiB 结构化预算 → 调用方 | 超出后将通过敏感检查的结果作为当前轮只读 JSON 文档，经 remote.read 分页，随轮释放；不借设备身份写报告，不自动重放 |
| server/session_engine_switch.go 引擎切换、notification/push_dispatcher.go 推送 | 会话历史 → 有界上下文、通知 | 保留投影，不能据此认定模型已读尾部 |
| server/host_link.go 指令、node-runner/worker_summary.go 诊断 | 受限输入和日志 | 保留拒绝和脱敏，不把诊断当正文 |

旧内联和旧引用照常读。新正文引用必须先有可授权、可回收的权威原件，经任务与活动归属校验后按需读，禁止裸路径、额外云副本和自动外发。缺少完整链路证据时不准出。

## 交付与恢复边界

| 生产位置和限制 | 权威落点与消费者 | 处置与缺口 |
| --- | --- | --- |
| model_actions.go 派发到主人、派派、设备 | cards.send 分别校验 4000、32000 码点及 Host 帧容量 → 卡或 Worker | 主人与跨派保留原上限；设备沿用 Host 有界输入，32 KiB 以上由执行端生成本次执行专用只读文档，避免模型上下文膨胀 |
| bot_collaborations.go、迁移 card_result 回执投影 1600 | task_cards.description 或原卡 result_summary → bot_collaboration_queue.go → 当前宿主 | 原主或计划授权的任务内跨派正文脱敏后超过 32 KiB 时用原卡提供只读文本视图，沿用设备回执内联预算，避免新增云副本。按活跃轮、任务代次与摘要复核。回执和失败聚合保留全文，任务列表仍只投影摘要 |
| workers.go 的 taskCardText 72/360 | workers.task → node-runner/main.go 的任务和 resume_history | 原文随授权作业投递，重连与续跑从同一记录恢复；执行失败关闭读口，不另开文件传输权限。展示摘要保留。workerImages 只给同宿主图片，未向设备授予任意会话文本读取权 |
| worker_decisions.go 的摘要 1200、说明 4096、进度 4/2 KiB | 决策与 Activity → 续跑、同步及设备卡 | 保留状态机和事件预算；累积决定超出预算时按作业隔离读取，取消命令不带正文。router_bot.go 的记忆前缀不可充当原件 |
| host_turn.go 256 KiB 帧，context.go 引用预览 4000 | 当前消息绑定的 chat_uploads → 主人直发轮 context.read → packages/host/images.go | 逐次核验授权，宿主核对会话目录和摘要，4096 码点分页。旧宿主提示升级。旧轮不能复用授权 |

设备成功报告在 32 KiB 内可回填，长报告走现有分页。检索窗口只为跨帧匹配多读至多一个查询长度减一码点。状态事件、日志、推送、列表不附加全文。以 [TestLongDeviceContinuation](../../server/long_device_test.go) 核验跨派交接、断线后并发决定、设备消费、回执和续轮。
