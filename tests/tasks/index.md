# 任务与动态、跨派派协作与定时调度（tasks）

`go test -race -count=1 ./server ./node-runner -run '^Test(671FailureReceipt|WorkerFailureFacts|WorkerCodexDeliveryEvidence|WorkerPermissionBoundary|WorkerDecisionConversationLifecycle)$'` 在隔离 PostgreSQL 和本地设备回放。`Test671FailureReceipt`、`TestWorkerFailureFacts` 验证派工、任务、设备清单、实时检查和跨派回执都保留同一失败码、重试性和退出码。改写展示文案不改变事实，旧记录仍能读，其他会话不能看到终态细节。

隔离 PostgreSQL 运行 `go test -race -count=1 ./server -run '^TestWorkerRoundTrips$'`，20 项技能随同一派工固定版本。成功、重复、过期改稿及旧连接回执只结算当前版本一次，保持原会话、派派和执行偏好。

#1076 在一次性 PostgreSQL、Redis 及隔离 CLI 上运行 `go test -race -count=1 ./packages/protocol ./packages/host ./node-runner ./server -run '^TestWorkerRuntime'`。用合成事件、真实子进程和断线重连验证诊断脱敏、限时对账、补交幂等、调度与停工，并覆盖满额恢复、取消存储故障、协议回退与发版索引。

跨版本报告复测用 Node 24 和隔离测试库。将候选仓 `server/worker_direct_report_test.go` 通过 Go `-overlay` 挂到基线仓同一位置，在基线仓运行 `TestWorkerRuntimeDirectReport`，`PAICO_TEST_RUNNER_ROOT` 指向候选仓绝对路径。留空则测同一检出。

在隔离 PostgreSQL 上运行 `go test -race -count=1 ./server -run '^Test(ReceiptForegroundDelivery|ReceiptForegroundFence|ReceiptDeliveryScope|ReceiptSilentStream|CollaborationAttentionEnds|TaskDecisionCleanup|TaskDecisionExpiry)$'`，用 Node 24 执行 `node --test runtime/bot-runtime/{host,host-pi}.test.mjs`，核对结项交付、待办清理、批量发现和工具上限。

跨派长报告与分段读取见[共通清单](checklist.md)。

[总索引](../index.md) · [公共环境](../shared/environment.md) · [测试清单](checklist.md)

设备回执与显式结项对照使用隔离 PostgreSQL 执行 `go test -race -count=1 ./server -run '^TestDispatchTask$'`，核对 `success`、`explicit`、`covered` 和 `close-no-go` 分支。

覆盖权威任务表 `items`、账号内永久编号（`T-001`）与重开保号、同会话多任务并行、跨派派定向协作（`target_task_id`）、设备派工回执与逐卡决策、主动停止进程清零、定时调度及任务交接 AI 轨迹评测。显式建单和聊天派工自动建单都不因回执或活动清空而结项，须由创建任务的派派显式更新。主人结项不得隐式停止设备进程。

在一次性 PostgreSQL 上运行 `go test -count=1 ./server -run '^TestPaiBootstrapAndCleanup$'`，核对临时派派的任务回收和普通派派的历史保护。

在同一隔离条件下运行 `go test -race -count=1 ./server -run '^Test(PaiReceiptOwnerExchange|CollaborationTopicPreview|CollaborationPreviewPrivacy|CollaborationTopicLinks|ReferenceReceiptProjection|WorkspaceDeltaCollaborationAttention)$'`，核对协作回执只带回本次交接的主人要求、双端空正文预览和进度增量。

## 专属前置

- 编号套件 `T-1`–`T-12` 仅在独占隔离 HTTPS 栈运行（需 `PAICO_E2E_ISOLATED=1` 与在线就绪独占宿主 `PAICO_E2E_HOST`）；`T-3` 需独立观测器提供 `remaining_processes`，`T-5` / `T-12` 需账号下另有已注册但离线的测试设备。
- 工作区断线交接需隔离测试目录，禁用个人目录；`ui/verify_tasks_browser.py` 需完整独立本机栈并设置 `SKIFF_WEB_URL`；其余 `ui/*.audit.cjs` 使用本机预览与合成夹具，产物统一写入 `SKIFF_QA_DIR`。
- 本地大规模调度样例或协作拓扑配置仅保存在 `tests/tasks/.local/`（不入库、不含凭据）。

## 定向入口

#1064 在隔离 PostgreSQL 上执行 `go test -race -count=1 ./server -run '^Test(TopicsCollaboration|TopicRelay|TopicReturn|TopicLateReceipt|TopicsDirectedTask|RestrictedCollaborationProjection)$'`，核主会话、多跳同源、独立归档删除、回执与改名。

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 工具校验与续轮 | `go test -race -count=1 ./server -run '^Test(HostValidation\|HostValidationRoutes\|HostCardCorrection\|CardCorrectionGrant\|Audit866HostToolParity)$'` | 独占 PostgreSQL、Redis 与 Node 24，核对真实 Host 回调、日志与受限轮次的字段列表。临时 CLI 读取 host.mjs 续轮输入并发起下一次调用，覆盖 Kernel、WebSocket 与 Core，不评估外部模型行为 |
| 一次性派工与停等恢复 | `go test -race -count=1 ./server -run '^Test(DispatchTask.*\|CardCanceledDependencyReleasesParkedParent)$'` | 独占 PostgreSQL；验证终态事件、失败原因、续派、显式目标与代次隔离、末支取消 |
| 任务编号套件 `T-1`–`T-12` | `python3 tests/run.py api --suite tasks --dry-run`（定义见 `tests/tasks/api/cases.py`，单条如 `--case T-9`） | 覆盖不丢单、前后台并行、停后清零、多级接力、定向协作与离线诊断 |
| 任务等待与原卡选择 | `go test -race -count=1 -v ./server -run '^TestP1'`、`node --test runtime/bot-runtime/host.test.mjs` | 独占临时 PostgreSQL，真实 Host + 合成推理，E10 同任务交接回放入口 |
| Host 授权与回调 | `go test -race -count=1 -v ./server ./node-runner -run '^Test(Audit866HostHandoff\|Audit866HostToolParity\|ToolPolicyHostProjection)$'`、`node --test runtime/bot-runtime/host.test.mjs` | 独占 PostgreSQL、Node 24、临时 HOME 与脚本化 CLI；核对打包入口、权限交集、回调、时间屏障、设备帧与终态隔离 |
| 任务交接 AI 轨迹评测 | `python3 tests/tasks/evals/task_handoff_eval.py --replay`（脱敏样本 `tests/tasks/fixtures/task-receipt-handoff-replay.json`） | 设备回执不自动关闭显式父任务，E01 定向交接、E02 上游回执及反例；固定离线轨迹，非真实模型实测 |
| 任务与协作本机栈 UI | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/tasks/ui/verify_tasks_browser.py` | 真实本机栈验证任务创建、重开、协作与设备派工闭环 |
| 任务和定时同栏 | Web / Electron `task-layout.audit.cjs`，Web `npm --prefix apps/web test -- App.test.tsx -t "scheduled tasks"`，Apple `testSchedulesReturnToFilteredTasks` / `testStage4SchedulesNativeNavigationAndManagement`，Android `Stage4ScheduleUiTest#taskViews` / `phoneAndTabletScheduleManagement` | 两侧独立筛选、选中与返回、状态半圆、单次和重复、启停与删除确认 |
| 任务界面与卡片实拍 | `tests/tasks/ui/task-layout.audit.cjs`、`tests/tasks/ui/task-lifecycle.audit.cjs`、`tests/tasks/ui/task-reopen-browser.audit.cjs`、`tests/tasks/ui/task-tabs-browser.audit.cjs`、`tests/tasks/ui/task-codes-browser.audit.cjs`、`tests/tasks/ui/task-return-browser.audit.cjs`、`tests/tasks/ui/running-bookmark-browser.audit.cjs`、`tests/tasks/ui/bot-collaboration-browser.audit.cjs`、`tests/tasks/ui/worker-decision-browser.audit.cjs`、`tests/tasks/ui/worker-cancel-browser.audit.cjs` | 覆盖任务分栏、重开保号、运行书签、跨派协作卡、逐卡审批与取消停止 |
| 周期汇报 | `go test -race -count=1 ./server -run '^Test(PeriodicDelivery\|SchedulesPostgres)$'` | 实际调度、完整正文、静默、原卡提醒与下次运行 |
| 服务端任务与协作单测 | `go test -race -count=1 ./server ./node-runner -run '^Test(DurableTaskLifecycle.*\|PlannedTaskOwnerAndSearch\|ConcurrentTaskCodes\|TaskReopenSSE\|TargetedCollaboration.*\|WorkerDecisionConversationLifecycle\|WorkerControl\|WorkerSteer\|DurableWorkerCommandAckAndQueuedReplay\|DurableWorkerCancelBeforeStartAndRunning\|DeviceHandoffReceiptHistory\|DeviceHandoffPendingDecision\|OwnerDeviceBranches\|671FailureReceipt\|CardScheduleThousandOccurrences)$'` | 覆盖永久编号、重开 SSE、设备查/停/引导隔离、定向改稿与超时的分支取消边界、并发回执与千次调度去重 |
| 运行时与移动端原生入口 | `node --test runtime/bot-runtime/host-pi.test.mjs`、Apple `testTaskTabs` / `testTaskActivityLoop`、Android `WorkerTasksUiTest` / `WorkerTasksTest.directedSourcesAndQueueOwnership` | 覆盖设备执行动作契约、任务标签与运行态浅深橙色标记（`#FFA000` / `#FFBF37`） |
| 运行控制与工作区 | `go test -race -count=1 -v ./server ./node-runner -run '^Test(WorkerControlOwnerTurn\|WorkerSteerPublicSession\|Native917.*\|671ExecutionFailure)$'` | 独占 PostgreSQL 和隔离 CLI，查停、引导、原地写与取消；权限错误不降级 |
| 全局概览 | `go test -race -count=1 -v ./server -run ^TestAudit866Overview` | 临时 PostgreSQL 验权限、分页与帧预算。 |
[dev 轻载体 01–11](../chat/index.md#dev-轻载体对话)：11 在同一执行中先观察、再核对自然终态，见[任务清单](checklist.md)。

### 交接故障取证

在独占测试库运行 `go test -race -count=1 -json ./server -run '^TestAudit866HostHandoff$'`。按事件顺序只保留 `handoff+` 标记的脱敏断言、源码位置、用例状态、耗时和 Go 进程退出码。禁止落盘原始输出、请求体、提示词、标识和凭据。记录 Node 版本、并行度与调度种子，单独归档调度实验和正式门禁，首次失败不得覆盖。

检查提交帧、原会话回执唯一性、父任务状态、事件排空、认领、回执权限和会话释放。夹具使用独立 schema 和回环 WebSocket，主动排空本地事件。回执授权经测试宿主检查，未覆盖线上消息代理投递和外部模型。清理先关闭连接，等待在用数据库连接归零再移除 schema。

反例回放沿用上面的单测命令，加 `-overlay` 指向本次运行目录生成的映射。仅在 `server/host_fixture_test.go` 副本中，于 `ws.ReadJSON` 成功后、`hostObservers.Load(a)` 前对每个 `protocol.TurnCommitted` 延迟 100ms 并记录实际耗时。用 `startOwnerTurn` 的 `f.t.Helper()` 定位调用点。核对 `receipt.release` 后原轮提交成功才进入 `owner.ask`，再撤掉 overlay 跑原生用例。
