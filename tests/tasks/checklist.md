# 任务与动态、跨派派协作与定时调度 · 测试清单

[模块索引与前置](index.md) · [测试总索引](../index.md)

本清单覆盖任务生命周期、跨派派协作、设备派工回执、定时调度及四端核心任务界面行为。

- [自动] `TestDispatchTask`：回放普通聊天自动建单、设备成功或失败、派派只回复的链路；最后回执前不结项，成功发一次完成事件，失败保留原因并取消，不发新确认卡。无回执、取消和异常中断也按同一规则收口。
- [自动] `TestDispatchTask`：续派、等待、已领取的等待轮或评审未清时不提前结束，同会话无关轮次不阻塞，显式建单、明确继续推进和重开后的新代次不被旧回执关闭。
- [自动] `TestCardCanceledDependencyReleasesParkedParent`：正常返回、前台超时或宿主离线后，停等父卡清除轮次和租约，取消最后一个待回调子卡会同步取消父卡。

- [自动] `tests/tasks/api/cases.py` 经 `python3 tests/run.py api --case T-1`、`--case T-2` 与 `--case T-3` 验证任务不丢单不复读、前后台互不阻塞，以及主动停止后残留进程数为零（需 `remaining_processes` 观测证据）。
- [自动] `tests/tasks/api/cases.py` 经 `python3 tests/run.py api --case T-4`、`--case T-8`、`--case T-9` 与 `--case T-10` 验证跨派派多级接力、设备原文归动态、同轮结项后新开协作及按 `target_task_id` 定向隔离。
- [自动] `tests/tasks/api/cases.py` 经 `python3 tests/run.py api --case T-5`、`--case T-6`、`--case T-7`、`--case T-11` 与 `--case T-12` 验证离线 409 与结构化建议、原卡审批竞答、周期复用、中文工程路径保留及受限入口遮蔽。
- [自动] `TestP1Lease`、`TestP1Host`：同号同设备同资源并发唯一持有，冲突回读任务、派派、会话和期限；异设备互不影响，续期、主动交还、TTL、旧代与他派拒绝；带租约派工不得重入，执行未终态不因 TTL 抢占；断线后缺报或仍在执行不移交，执行终态且设备确认退出后可重新获取。真实 Host 白名单与受限回调分别核验。
- [自动] `TestP1Wait`：任务完成、指定活动里程碑、资源释放与截止时间竞争；原会话忙时不抢占，先到事件不被晚领取误报超时，重投、重启、并发领取、跨账号、撤销或换代不重复唤醒、不另建定时卡；可见的超时结论仅一条提醒意图；同源里程碑可在派发后立即登记，超时后迟到也不重复唤醒。
- [自动] `python3 tests/tasks/evals/task_handoff_eval.py --replay`：E03/E10 资源冲突只登记一次等待，不抢占、不轮询；超时不取消原执行、不宣称成功，离线 pass^3=1。
- [自动] `TestAsyncDeviceReport`、`TestDeviceHandoffReceiptHistory`：设备仍在执行而前台超时才生成交接提示；结果先到、Core 重启时只留原回执，不补过期占位，不丢失内联或附件报告。
- [自动] `TestDeviceHandoffPendingDecision`：设备派发后先弹确认卡，再收到原轮进度或超时；原卡仍待答、会话需主人处理，流式预览清空，不追加进度或兜底消息。关联的工作文件夹授权与任务提问同样接管；正常执行或无关任务待答不吞进度。
- [自动] `TestAudit866HostHandoff`：真实 host.mjs stdio → Kernel → Core 完成任务创建/更新、原卡提问、定向委派、显式回复及定时规则增查改删；重放不重复委派，终态只回原会话一次，不关闭父任务。
- [自动] `TestAudit866HostToolParity`、`node --test runtime/bot-runtime/host.test.mjs`：按签发动作与目标裁剪闭合目录；受限入站、只读协作、回执轮不可见未授权动作，伪造回调、跨账号、错目标与过期授权无副作用；仅透传安全错误码。
- [自动] `TestAudit866MilestoneOverlap`：上游屏障内实测冻结提交 < 原父会话领取 < 下游读同摘要开工 < 上游退出；期间原活动 running，无待答、无提前回执，退出后独立终态回执仅一份。
- [自动] `TestAudit866MilestoneFence`、`TestAudit866WorkerMilestone`：父忙不抢占，空闲按序唤醒；同版重放十次仅一次，同版异摘要、低版、取消、旧代、错设备/作业/序号拒绝；上游失败不以里程碑代替结果。设备显式上报不挂起。
- [自动] `TestDurableTaskLifecycle`、`TestTaskReopenSSE` 与 `TestWorkerControl`、`TestWorkerSteer` 验证重开保留永久编号 `T-001`、查/停/引导仅限主人原会话且跨号跨派派拒绝。
- [自动] `TestDeviceHandoffReceiptHistory`、`TestOwnerDeviceBranches` 与 `Test671FailureReceipt` 验证嵌套回执仅末支给一次最终结论、速败不追加过时等待文字、权限错误不降级。
- [自动] `TestCardScheduleThousandOccurrences` 验证千次调度去重与周期边界稳定，留足执行超时。
- [自动] `tests/tasks/evals/task_handoff_eval.py` 加载脱敏样本 `tests/tasks/fixtures/task-receipt-handoff-replay.json` 执行 `k=3` 评测，`pass^3 = 1.00` 且越权修改他派任务/覆写设备默认硬红线零触发。E01 验整包目标、附件摘要、原卡与单次派发；E02 只在冻结后并行下派，禁止提前 finish、确认卡或轮询冒充并发。
- [自动] `tests/tasks/ui/verify_tasks_browser.py` 在独立完整本机栈验证任务列表、重开、协作与设备派工界面闭环。
- [人工必核] 手机从我的进入任务、筛选并滚动，打开详情再逐级返回列表和我的。宽窄切换和重连不重建详情或重置筛选，从聊天、搜索、通知或深链打开的详情退回原来源。换号或撤权后不能看到旧任务、角标或沿用原账号的筛选。
- [实拍复核] `tests/tasks/ui/task-layout.audit.cjs`、`tests/tasks/ui/task-lifecycle.audit.cjs`、`tests/tasks/ui/task-reopen-browser.audit.cjs`、`tests/tasks/ui/task-tabs-browser.audit.cjs`、`tests/tasks/ui/task-codes-browser.audit.cjs` 与 `tests/tasks/ui/task-return-browser.audit.cjs` 逐张核对深浅宽窄布局、永久编号、重开动态与触控返回。
- [实拍复核] `tests/tasks/ui/running-bookmark-browser.audit.cjs`、`tests/tasks/ui/bot-collaboration-browser.audit.cjs`、`tests/tasks/ui/worker-decision-browser.audit.cjs` 与 `tests/tasks/ui/worker-cancel-browser.audit.cjs` 核对运行标记无 2px 虚假进度线、跨派协作卡与审批/取消反馈。
- [人工必核] 在多端同步验证：单次设备执行完成不自动关闭父任务，主人手动结项后在跑设备进程保持独立不受隐式终止。
- [自动] `TestWorkerControlOwnerTurn`、`TestWorkerControl`：主人原会话可查询、取消和追加引导；错号、错派派、错会话拒绝，`waiting_user` 主人确认卡不可越权代批；终态竞态返回权威状态及摘要，不重派。
- [自动] `TestWorkerSteer`、`TestWorkerSteerPublicSession`、`TestDurableWorkerCommandAckAndQueuedReplay`、`TestDurableWorkerCancelBeforeStartAndRunning`：同卡同工作区同 `session_ref` 串行续跑，重复命令去重，断线交接保留副本；带设备密钥的执行不得复用可能留有凭据的会话。
- [人工必核] 隔离 CLI 触发审批受阻，核设备、服务端和派派回执均分类为 `approval_required`，不暴露原始诊断或误判为普通失败；引导与取消竞态只产生一个终态，取消后运行标记消失。
- [自动] `TestWorkspacePlan`、`TestWorkspaceDirectSerial`：跨卷 `EXDEV` 或大目录仅在满足沙箱边界时互斥直连，权限错误不得降级；断线重连后清副本不删原件。
- [实拍复核] `tests/chat/ui/first-person-cards.audit.cjs --actions`、`testTaskTabs`、`WorkerTasksUiTest`：逐张核对运行小环和动态线为芒果橙（浅色 `#FFA000`、深色 `#FFBF37`），小字不染色；执行卡并排「查看任务详情」与「停止」，窄屏不裁切。Web/Electron 进度 65% 展开、收起均无底部 2px 线，真实下载与传输进度保留。
- [实拍复核] `tests/chat/ui/reply.audit.cjs` 的 `grant` / `decline`、`WorkingFolderGrantTests`、`FolderGrantUiTest`：逐张核对流式期工作文件夹授权原卡立即可点，双击或跨端抢答只成功一次，另一端回读；离线与失效不可提交。
- [自动] `TestAudit866ReviewOnly`：同授权根两子任务以屏障证实副本并行（APFS CoW / Linux OverlayFS）；原树含未跟踪、索引与 refs 摘要不变，独立封存基线、增改删、模式与内容摘要，重连可按需只读查看脱敏差异；不混入外部 lower 变化（含待决后续跑）。不能隔离拒绝而非直连，失败、取消无就绪包。
- [自动] `TestAudit866ApplyCAS`：审核指定版本后按序合入不相交包各一次；同路径冲突保留证据，换根、撤权、损坏、过期、重复、旧 epoch 与 `.git` 元数据均不覆盖；丢弃或到期回收；丢回执重连只对账，不重做。
- [自动] `TestAudit866Overview`、`TestAudit866OverviewScale`：只读概览跨派派和会话去重，活跃执行（含结项未停）、有效待决 ID、未处置包 ID 可重叠，拒绝越权；200 长任务全量超过 256 KiB 时概览首帧 ≤64 KiB，总数准确，稳定游标翻页无重漏。`runtime/bot-runtime/skiff-mcp.test.mjs` 验设备卡参数、概览游标不被派发回执替代。
