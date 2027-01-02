# 任务与动态、跨派派协作与定时调度 · 测试清单

- [自动] iOS #1123 `testMessageTaskSheet`、`testTaskTabs`、`testSchedulesReturnToFilteredTasks`、`testFirstPersonCards`、`testCompactInspectorBack` 核对独立详情左关、中间标题、右侧原生操作。手机列表压栈只用系统返回，消息链接保留短长高度、编辑与原阅读位置。
- [实拍复核] iPhone 和 iPad 对照 `testExecutionCardActions`、`testFirstPersonCards` 截图。派发、回执都只在目标行描边约 1.5 秒，正文无灰底，消退后仍展开。收起再展开或刷新不闪，重新定位再闪，切换目标时旧计时不清新描边。减少动态效果下到时直接消失。

- [自动] Android #1178 `Stage4ScheduleUiTest#scheduleActionLabels` 核对定时任务的立即执行、查看会话、删除都用 14/20 sp，逐行核对实际文字在可见边界内，末尾完整、没有省略，取消删除后任务仍在。
- [自动] #1119 `TestReceiptForegroundDelivery`、`TestReceiptDeliveryScope`：只按前台明确点名的回执 ID 抑制普通正文，仍补发可打开的新作品版本。未点名的同代回执能看到结项状态和实际答复；批次号、小数、占位文件、配图、原文或加粗都不触发自动抑制。无答复、失败轮、其他任务和重开不借用答复。
- [自动] #1119 `TestReceiptForegroundFence`：等宿主写锁后复核结项来源、可见性、脱敏和原件授权。编辑、删除、标敏感或原宿主暂停/离线时，不带失效答复和预览，合法补报仅送一次；任务重开不再启动原回执。
- [自动] #1119 `TestReceiptSilentStream`：无论是否已汇报，静默标记及带标点变体不进入实时流、待发、聊天历史和未读；分片不能提前漏字，普通正文仍能显示。
- [自动] #1119 `TestTaskDecisionExpiry`：清扫前结项即处理已过期的设备确认，红点、终态和取消命令与清扫一致，不重复执行。
- [自动] #1119 `TestCollaborationAttentionEnds`、`TestTaskDecisionCleanup`：多跳取消、结算和换代后，发起方与接收方待办和原卡一致，不清旁支决定；结项保留仍在等待的设备，旧代与孤立卡不再挂红点。
- [自动] #1119 `host-pi.test.mjs`：整理后一次按名查多个动作只占一步，去重、限量且不越权，第 12 步仍可派工。

- [自动] #1108 `TestOwnerAnswerOpenTask`：嵌套答卡续跑给出文字或作品后，任务仍 doing，原话题能读回复、打开和重挂该版。`TestPeerImageAfterCompaction`：两次压缩后按原图 ID 再派，按像素验证，拒绝越权或清理后的引用。`TestReceiptAfterTaskDone`：排队时前台结项，回执启动附本任务最新版本和最近状态事件。
- [自动] #1108 `TestOwnerAnswerArtifact`、`TestCollaborationActivityFields`：仅工作台主人原卡答复可在同任务同话题新建作品，`TestOwnerAnswerFailure`、`BotView.test.tsx` 验证续跑失败增量刷新原卡且保留已回复；按 pai_id 查本方协作计时、公开进度，拒绝混用分页参数。`host-pi.test.mjs` 核 Pi 常驻说明不超过 1,750 字符。

- [自动] #1084 `go test -race -count=1 ./server -run '^TestDispatchTaskReceipt$'` 按[回执样本](../fixtures/chat/dispatch-receipt.json)经真实设备连接回放。显式建单、自动建单都由创建任务的派派显式 `tasks.update(done)` 结项。否决、部分修复、统计对象错误、复合委托未完成、完整交付和复述数值均只确认通信。`part_only`、`partial_fix`、`unrelated_number`、`unfinished_fix` 与正常回包均核两枚通信绿点，重复提交和恢复后仍 `doing`，无待办、系统结项或重要提醒。显式更新后只产生一次派派结项事件。整理超时或中断保留原回包，调度提示只追加一次。`TestReferenceReceiptProjection` 核对隐藏原回包不附加公开提示，设备名称为空时只展示通用设备名。
- [自动] `TestDispatchTask/lost-summary` 复测失联后的调度代收口，整理再中断也不冒充设备回话。`TestReferenceReceiptProjection` 核原回包与英文调度说明分开，内部错误码不外发。

- [自动] `TestTemporaryPaiDelegation`：主人同宿主临时派按名称或 ID 互派，文件链接误当附件时给可执行纠正，不放开其他账号或越权文件。
- [自动] `TestPeerOriginalImage`、Web `Handoff`、iOS `testFirstPersonCards`、Android `deviceAndPeerReferences` 核对跨派和跨机托管图片仅在原位展开后显示文件名。临时副本不提供下载，不把副本代号交给聊天附件接口，普通附件与报告保持可点。
- [自动] #1094d `Tasks.test.tsx` 同一次通信出错时去程和回程仍可区分。回执整理中断时设备正常执行的圆点保持绿色。`Test671FailureReceipt` 核对相同失败码有完整业务结论时标绿，含 Windows 无符号进程退出码时标记执行中断，动态列表仍可读。
- [自动] #1094d `TestHandoffPerspectives`、`TestCollaborationTopicPreview`、`TestTopicRelay`。私聊双方沿同一次交接反向定位，有真实回包才写发送方的回执行。无回包、拒派、系统反馈、单向委托不冒充派派发言。原话仅按权展开，通知、未读、模型轮次不增加。任务详情只看通信级圆点。
- [实拍复核] #1094d `first-person-cards.audit.cjs`、`testFirstPersonCards`、`BotCollaborationUiTest`。按 PaiCo-Flow-Plain-e3a1 核双视角、窄屏、深浅主题。「发给 / 来自」前无箭头，仅行尾箭头随原位收展旋转，展开无选中底色或边框。左细线内原话、附件在上，双方和时间用时小字在下；中性定位图标和「定位原消息」与主题色「查看动态详情」同排，窄窗大字能换行。正常交付、工作中、离线、执行失败、缺文件、整理失败、派派未交付、权限确认均不刷内部状态或重复正文。

- [自动] #1084 `TestDispatchTask`、`TestReferenceReceiptProjection`、`TestHostReceiptTask`、`TestWorkerRuntimeStop`。用合成的两台设备回放拒派、未送达、真实回包、并发、整理中断、同代重派和单台停止。失败保留证据，未结交回派派，过代与无可答原问题的受阻任务不计待办。选中项终止，其余继续。
- [自动] #1084 `TestDeviceImageDispatch`、`TestTurnImages`。脱敏回放 T-246、T-248、T-251。同账号指定原图按接收与再派分别核权，跨机授权绑定原图、目标和用途。比对接收方实际像素与目标文件，拒绝猜号、跨号、陈旧引用和摘要不符，重试不重传，取消与离线可回收。
- [自动] #1084 `Test671FailureReceipt`、`TestReferenceReceiptProjection`、`TestDispatchTask` 与 `Tasks.test.tsx`。真实返回 FAIL、device_blocked 或子派派明确回报业务未达成都标绿。断连、进程异常、超时标红。回执整理中断只标红回执，原执行仍绿。无依据的历史记录、取消和在途活动不推断结果。
- [自动] #1084 `App.test.tsx`、`TaskCodesTests/testHandoffActivity`、`TaskCodesTest.handoffActivity`，以及 `first-person-cards.audit.cjs --activity`：同一任务同名请求和回执按 ID 只展开目标，滚入视口；关闭后聊天位置和展开态不变。过滤、拒读、错任务、缺失或冲突 ID 不显示入口。正常回执按会话和原消息 ID 定位，覆盖已加载、跨页、切会话和不可读提示；调度反馈不显示定位。任务页和设备面板照常打开任务。
- [实拍复核] #1084 `tests/tasks/ui/task-handoffs.audit.cjs`、`TaskCodesTests/testTimelineStatesAndWrapping`、`TaskCodesUiTest`。聊天和侧栏纯中性，系统收尾只说调度反馈，真回包才标接收方。任务动态仅圆点表达服务器确认的通信结果，文字只写流转事实或通道异常，保留真实原文入口。

- [自动] #1070 `TestReferenceReceiptProjection` 按序号和时间回读设备成功先于回执待处理，整理失败不改写设备成功事实。`Tasks.test.tsx` 回放同毫秒倒序、完全同刻和混排，Web 与 Electron 均先显示原请求。`Handoff.test.tsx`、`PaiCoTests`、`MarkdownSummaryTest` 同验中性回执与按需回读。
- [实拍复核] #1070 Web / Electron `node tests/chat/ui/first-person-cards.audit.cjs --reply-failed`、iOS `PaiCoTests/testReferenceReceipts`、Android `ReferenceReceiptUiTest#deviceAndPeerReferences` 深浅色收起及展开均无成败提示，原结果仍可读。
- [自动] #1024 `TestHostReceiptTask` 在协作核对与主人选择后各读一次本任务的发起请求，不从回执、敏感轮次或旁支消息取授权。回执轮发选择卡后不另发正文。
- [自动] #1043 `TestPlannedTaskOwnerAndSearch`、`TestConcurrentTaskCodes`：两个账号首单均为 `T-001`，按同号只查改自己的任务，禁止直接改号；同账号 20 并发建单连续取得 `T-001` 至 `T-020`，无重号、死锁。
- [自动] #1032 `TestTaskPreviewBoundaries`、`TestDispatchReceiptState` 对照创建与派工回执中的同一任务编号、原卡、任务进度和完整原文。360、1600 字截断就近在段落、句末或词间加省略号，未超限不改，长单词与中文连续串有界。
- [实拍复核] #1046 `tests/tasks/ui/task-layout.audit.cjs` Web、Electron、iPhone、iPad、Android 深浅主题分别从任务切到定时再返回。两页共用轻文字切换、整宽常驻搜索与末端筛选，非默认条件可见，各自恢复查询、筛选、选择与阅读位置。仅普通任务可新建。单条无冗余组头，多条保留分组数，长标题最多两行，次行舒展，整行淡底选中。核对 264px 桌面侧栏和手机窄屏热区。窄栏单次定时显示完整月日和时分，常用重复规则时间可读，详情保留时区。
- [实拍复核] #1046 `tests/tasks/ui/task-layout.audit.cjs` 任务详情编号无底，宽屏分栏更多与关闭靠右、窄屏保留原生返回，标题独占一行区域，状态与派派在下方。逐图核列表、详情、编辑及筛选的进行中图标，14/15/16px 芒果橙外环与右半实心留白，聊天执行环不变。定时同款列表与详情，核单次、实际重复规则、时间、启停及额度，不借用任务编号和进度。复核启停、立即执行、历史、关联会话和删除二次确认。
- [人工必核] 本代问题可答且有来源时，任务详情优先给原卡入口。放入两条同名问题，点按只定位并短亮对应会话的目标，返回保持来源位置。已过期、被替代或无权的卡不能处理，不借同名卡代答。核对键盘焦点、读屏和任务状态只显示一次。
- [实拍复核] #1010 `tests/tasks/ui/task-layout.audit.cjs` 宽屏初进任务默认未选，左栏与设备同宽、标题右侧加号、列表长标题最多两行，右侧沿河空态。选中后详情固定，筛选、搜索、定时任务可达。手机保持单栏，详情返回保留列表位置。空列表与筛选无结果分别核图，列表为空时详情区仅提示「未选择任务」，有可选行时才提示选择。
- [自动] #1009 `TestHostValidationRoutes` 、`TestPeriodicDelivery/card` 和 `host.test.mjs` 核对 2,000 字中文主人卡可发、2,001 字拒发并允许纠正、分目标可见字段、主人选项类型和下标纠错。禁用或格式错误给出安全字段名和本目标合法集合，不回显陌生键值。
- [自动] `TestDispatchTask/explicit` 单次执行成功的会话摘要只报告设备执行，仍在进行的父任务不报完成。
- [自动] `Test671FailureReceipt`、`TestWorkerFailureFacts` 验证派工、任务、设备清单、实时检查和跨派回执都保留同一失败码、重试性和退出码。改写展示文案不改变事实，旧记录仍能读，其他会话不能看到终态细节。

- [自动] `TestWorkerRoundTrips` 20 项技能随同一派工固定版本。成功、重复、过期改稿及旧连接回执只结算当前版本一次，保持原会话、派派和执行偏好。

- [自动] `TestTaskEventCursor`、`TestP1Wait` 对照两个同时等待的委派，领取和主人接管均追加可按旧游标读到的动态，不重复唤醒，不回传私有等待条件。
- [自动] `TestNativeDispatchContract`、`TestWorkerDecisionConversationLifecycle`、`Handoff.test.tsx`：单次设备派工仅传 thinking=max，提交、持久行、原卡与回执、断线后审批恢复沿用本次模型和强度，保留会话及历史。后继无覆盖任务走原默认，其他目标拒绝覆盖。

- [自动] #1076 `TestWorkerRuntimeCancelStorage` 在取消记录损坏或写入失败时先停进程树、清排队，修复后才能确认，错误中不带私有目录。 `TestWorkerRuntimeCancelExpiry` 回收内存标记，持久撤销在重启后仍有效。 `TestWorkerRuntimeProgress` 拒绝缺失或旧决定的进度。 `TestWorkerRuntimeDiagnostics` 拒绝候选摘要之后缺失、截断的 Codex 终帧。
- [自动] #1076 `TestWorkerRuntimeFullRecovery`、`TestWorkerRuntimeResumeCapacity`、`TestWorkerRuntimeResumeRetry` 验证 256 条已确认指令恢复后能全部继续或超时，满载未接单等名额释放再投递，追加指导和重启不重置排队期限。 `TestWorkerRuntimeDrainCapacity` 满载排空时拒单不得挤走原单交卷或报告，待确认条数也不得超过 256。 `TestWorkerRuntimeDowngrade` 空闲时连续回退旧版能正常心跳。 `TestWorkerRuntimeReleaseSelectors` 执行正式发版索引检查，拒绝零命中。
- [自动] #1076 `TestWorkerRuntimeLegacyReport` 覆盖无确认协议的成功与失败交卷，报告完整才标可用，读取中断保留不可用提示，资源仅释放一次。`TestWorkerRuntimeDirectReport` 用新版 Runner 直连基线及同版 Core，校验超过 50 KiB 的多字节全文、字节数和 SHA-256 均已发布，摘要无保存警告。
- [自动] #1076 `TestWorkerRuntimeRevocation` 退出登录时撤销离线节点全部执行，保留其他设备和占用同一设备的新登录。`TestWorkerRuntimeRestoreOutcome` 进程中断只报告一次事实并等确认，绝不重跑。`TestWorkerRuntimeReportRead` 验证存储读取失败仍要确认执行结论，Core 只记录 report_failed，不能发布残篇。`TestWorkerRuntimeHostQueue` 一次负载采样只放行一单，余下超时单在同一轮清退。`TestWorkerRuntimeLockInheritance` 宿主退出但执行进程仍活着时不能抢锁。`TestWorkerRuntimeLeaseClock` 静默连接的读超时计入同一段 45 秒租期，排队项和在跑进程都不能另等一轮，已入库的普通待答问题仍可续答。旧连接的 ACK 不能释放新连接结果，换代中的追加指令不得唤醒旧排队项。
- [自动] #1076 `TestBotCollaborationFollowUpFencesEarlierReplies` 超时终止本轮 Worker，前次成功不被迟到回复覆盖。`TestCollaborationRequestFailureAfterDispatch` 对照无正文的有效托管仍接收一次设备回执。`TestDispatchTask/reopen` 重开撤销旧代，迟到结果不改变新代。
- [自动] #1076 `TestWorkerRuntimeAdmission` 验证排空和同任务占用分别回报 `device_updating` 和 `task_already_active`，原单继续，同一派工重送不误报失败。
- [自动] #1076 `TestWorkerRuntimeDiagnostics`、`TestWorkerRuntimeExit`、`TestWorkerRuntimeFailureIngress` 回放合成 CLI 非零退出、SIGTERM / SIGKILL、turn.failed、坏帧、无终帧、空摘要、排队超时、冲突锁及伪造诊断。核对真实退出码、阶段、细分原因、存在位、耗时与字节数，帧和 Core 日志不含合成正文、路径或密钥。
- [自动] #1076 `TestWorkerRuntimeReconnect`、`TestWorkerRuntimeLeaseExpiry`、`TestWorkerRuntimeReportReconnect` 用真实连接在执行中和交卷时断网，检查 45 秒内续接、明确失踪与过期失败、补交长报告、重复与迟到回包只确认、旧连接和代次不能改新状态，结算回执与事件只增一次，执行次数始终为一。
- [自动] #1076 `TestWorkerRuntimeQueueTimeout`、`TestWorkerRuntimeCrashLock`、`TestWorkerRuntimeStopTreeAndQueue` 覆盖高负载逐单采样、限时排队与取消，`TestWorkerRuntimeResample` 作废断线前仍在途的采样，重连后只按新负载放行。真实锁持有者存活时拒绝抢占、崩溃后可收回。用户叫停、任务取消、旧代失效、上游失败和超时同时清理在跑树及排队项，旁支不受影响，排空后才报空闲。`TestWorkerRuntimeSocketReplay` 断线期间请求排空，旧执行与未确认结果仍计忙，重连补交并确认后才退出。`TestWorkerRuntimeStop/all` 验证整场叫停会撤销其他会话里同任务同代的排队单，并保留无关单。

[模块索引与前置](index.md) · [测试总索引](../index.md)

本清单覆盖任务生命周期、跨派派协作、设备派工回执、定时调度及四端核心任务界面行为。

- [自动] `TestPaiBootstrapAndCleanup/TemporaryHistory` 在隔离库用创建请求明确区分临时和普通派派，拒绝同键切换保留策略、非法标记和带在途任务的删除。临时对象删除后查不到已完成、已取消任务和对应动态，普通派派删除后仍可查到原任务与动态。

- [自动] #1024 `TestCollaborationOwnerMentions` 仅核实主人本轮点名且本卡已知的同账号派派。伪造来信字段、其他轮次、敏感消息和外部来源都不能产生点名证明。
- [自动] `TestWorkerDomainFactAndReceipt`、`TestToolIntentReclaimAndIndependentCalls`、`TestReferenceReceiptProjection`、`TestBotCollaborationBackgroundPoolAndScopedWake` 验证重复投递不增回执，完整原件保留，普通结论在窗口结束后按序一次发布。
- [自动] #1001 `TestPeriodicDelivery` 回放周期早报，活动与会话完整保留超过 1600 字的正文，一轮一次提醒。空报与明确静默无消息无提醒，工具参数不进会话和动态。主人原卡待答期间仍可运行下次，迟答绑定原卡。`TestSchedulesPostgres` 在同一快照确认第二次请求已领取且运行结束，再核对两条未读汇报和两张原卡。`runtime/bot-runtime/host.test.mjs` 通过本地宿主回放定时主人卡，拒绝跨目标参数。
- [自动] `Test653ScheduleConclusion` 一次性定时根卡与派生设备卡均保留完整长结论，只有本轮结项且有正文时发一条消息与一条提醒。
- [自动] `TestOutputImportance` 核验同文案下任务进度、普通失败、有验收条件的进行中或受阻任务失败与结项，`TestOutputScheduleBlock` 核对一次性定时执行受阻的实际消息数、任务状态和提醒数。
- [自动] `TestDeviceHandoffReceiptHistory` 核对 Host 真实续轮输入，普通回执在释放前无消息，释放后原轮只有一条正文。
- [自动] `TestHostValidation`、`TestAudit866HostToolParity`：400/422 保留 invalid_arguments，续轮收到契约内的具体原因，单一动作的陌生键提示只列当前对象字段。空、异常、超长和敏感内容安全降级，日志只记固定分类，权限、冲突与限流语义不变。
- [自动] `TestHostValidationRoutes`、`TestHostCardCorrection`、`TestCardCorrectionGrant` 经 Host 回调和本地脚本化模型续轮核对设备、主人、派派的禁用与陌生字段提示。列表只含当前目标与本轮授权交集，无密钥列表权时隐藏引用字段，不回显陌生键、输入值或越权字段。经 Host 真调用校验设备禁用字段、附件索引、长度、枚举及陌生字段。400/422 只回传固定分类与契约提示，捕获日志核对分类和脱敏。
- [自动] `TestDeviceImageDispatch`、`TestDeviceAttachments`、`TestTurnImages`：带图直发经工具续轮派工，核对当前消息、卡片、执行输入与原图字节，同机支持传图才默认附本轮原图，显式选择去重，空数组只派文字；跨机默认只派任务，显式索图须逐项核对授权，过期和越界引用拒绝。
- [自动] `TestDispatchProgress`、`TestAsyncDeviceReport`、`TestDeviceHandoffPendingDecision`、`TestDeviceHandoffReceiptHistory`：派工后回读实际 task_code 与 queued/running 状态，状态未知仅确认提交，待决卡与快速终态保留。
- [自动] `TestHostWorkerNative/blocked`、`TestDispatchTask/blocked`、`TestFailureConclusionPreservesEvidence`、`TestNativeReadReplay`、`Test671FailureReceipt`：设备显式受阻即使进程正常退出也按失败结算，安全短原因经脱敏进入任务与回执，无原因仍兼容；回执后自动建单仍未结，不自动转受阻，无完成事件。正文引述受阻协议不误判。
- [自动] `TestDispatchTask/retry`、`TestDispatchTask/*-no-go`、`TestHostDispatchConflict`：重派成功不改任务摘要或状态。并行未交付、续跑失败、部分停止不误结。创建任务的派派仍可按当代版本明确结项。
- [自动] `Test671FailureReceipt/timeout`、`TestSingleLineFailureReceipt`：失败设备回执首句在聊天摘要和按卡展开正文合计只出现一次，操作建议、历史原文与派派收到的错误码不丢失。
- [自动] `TestHostDispatchConflict`：派派在自己的受阻任务上重新派工，无活跃执行且无待决卡时原代恢复进行中，版本和状态事件各更新一次；拒绝重复执行、计划中或已关闭任务，模型得到可操作原因和结项后新建提示，日志只记脱敏分类。
- [自动] `TestDispatchTask/success`、`TestDispatchTask/explicit`、`TestDeviceHandoffReceiptHistory`、`TestTopicSplitDevice`：普通答复只保存一次，同会话其他任务已完成、设备明确报告成功或拆分话题均不产生完成提醒。`TestDispatchTask/covered` 已汇报的回执不重复展示或通知。
- [自动] `TestDispatchTask`：成功、失败、无回执、整理中断均不自动结项或转受阻。仅当代自动单的设备执行全部取消且原取消条件满足时随之取消，保留原因。
- [自动] `TestDispatchTask`：续派、等待唤醒、同会话无关轮次和重开后的新代次均不被旧回执关闭。
- [自动] `TestCardCanceledDependencyReleasesParkedParent`：正常返回、前台超时或宿主离线后，停等父卡清除轮次和租约，取消最后一个待回调子卡会同步取消父卡。

- [自动] `tests/tasks/api/cases.py` 经 `python3 tests/run.py api --case T-1`、`--case T-2` 与 `--case T-3` 验证任务不丢单不复读、前后台互不阻塞，以及主动停止后残留进程数为零（需 `remaining_processes` 观测证据）。
- [自动] `tests/tasks/api/cases.py` 经 `python3 tests/run.py api --case T-4`、`--case T-8`、`--case T-9` 与 `--case T-10` 验证跨派派多级接力、设备原文归动态、同轮结项后新开协作及按 `target_task_id` 定向隔离。
- [自动] `tests/tasks/api/cases.py` 经 `python3 tests/run.py api --case T-5`、`--case T-6`、`--case T-7`、`--case T-11` 与 `--case T-12` 验证离线 409 与结构化建议、原卡审批竞答、周期复用、中文工程路径保留及受限入口遮蔽。
- [自动] `TestP1Wait`：任务完成、与截止时间竞争；原会话忙时不抢占，先到事件不被晚领取误报超时，重投、重启、并发领取、跨账号、撤销或换代不重复唤醒、不另建定时卡；等待回执只写一条可见消息，普通结果与超时均无系统提醒；超时后迟到也不重复唤醒。正常完成、未绑定设备的等待不得获停止权限。
- [自动] `python3 tests/tasks/evals/task_handoff_eval.py --replay`：E10 等待独立任务只登记一次等待，不抢占、不轮询；超时不取消原执行、不宣称成功，离线回放一次全部通过。
- [自动] `TestAsyncDeviceReport`、`TestDeviceHandoffReceiptHistory`：明确的上游超时会停止旧执行。正常交接、结果先到和 Core 重启时只保留有效回执，不补过期占位，不丢失内联或附件报告。
- [自动] `TestDeviceHandoffPendingDecision`：设备派发后先弹确认卡，再收到原轮进度或超时；原卡仍待答、会话需主人处理，流式预览清空，不追加进度或兜底消息。关联的任务提问同样接管；正常执行或无关任务待答不吞进度。
- [自动] `TestHostTurnVersionConflict`：宿主工具以过期版本更新任务返回 `VERSION_CONFLICT` 与当前版本，不误报无权限。
- [自动] `TestHostReceiptTask`：同伴唯一回执保留主人的原始提问，回执头与同话题主人续聊可见关联任务 task_id、task_code、status、version；回执及口头结论不自动关单，凭上下文 ID 与版本显式 tasks.update 才落 done，版本递增。
- [自动] `TestAudit866HostHandoff`：真实 host.mjs stdio → Kernel → Core 完成任务创建/更新、原卡提问、定向委派、显式回复及定时规则增查改删；重放不重复委派，终态只回原会话一次，不关闭父任务。交接失败可从脱敏步骤、断言位置、期望与实际状态、相对耗时和调度条件定位。
- [自动] `TestAudit866HostHandoff`：回执轮在原观察者依次核对同一授权的 `turn.start` 和 `turn.committed`，提交载荷须能解码且状态为 `succeeded`，会话释放后才切换主人轮。即使提交帧在读取后延迟 100ms，下一轮首帧仍为自己的开始帧；错序、错轮、坏载荷或失败状态立即报错。
- [自动] `TestToolPolicyHostProjection`、`node --test runtime/bot-runtime/host.test.mjs runtime/bot-runtime/host-pi.test.mjs`：逐项核对策略授权、公开动作目录与实际 Host 投影，含同后端多动作及卡片分目标；目录漏标不能静默吞掉已授权的动作。卡片按授权目标列出字段，保留同源路由、无编号建任务与云端思考档位规则，不把答卡说成一律禁止写作品。完整与精简契约仅在设备路由显示可选 cwd，不能要求先获目录授权。
- [自动] `TestAudit866HostToolParity`、`node --test runtime/bot-runtime/host.test.mjs`：按签发动作与目标裁剪闭合目录；受限入站、只读协作、回执轮不可见未授权动作，伪造回调、跨账号、错目标与过期授权无副作用；仅透传安全错误码。
- [自动] `TestDurableTaskLifecycle`、`TestTaskReopenSSE` 与 `TestWorkerControl`、`TestWorkerSteer` 验证重开保留永久编号 `T-001`、主人在原会话查、停、引导。定向改稿和超时只可停原分支已绑定的本派派设备活动，跨账号、跨派派、无关任务和新版拒绝。
- [自动] `TestDeviceHandoffReceiptHistory`、`TestOwnerDeviceBranches` 与 `Test671FailureReceipt` 验证嵌套回执仅末支给一次最终结论、速败不追加过时等待文字、权限错误不降级。
- [自动] `TestCardScheduleThousandOccurrences` 验证千次调度去重与周期边界稳定，留足执行超时。
- [自动] `tests/tasks/evals/task_handoff_eval.py` 加载脱敏样本 `tests/tasks/fixtures/task-receipt-handoff-replay.json` 离线回放一次，全部通过且越权修改他派任务/覆写设备默认硬红线零触发。E01 验整包目标、附件摘要、原卡与单次派发；E02 仅依据上游回执下派，不把失败说成成功。
- [自动] `tests/tasks/ui/verify_tasks_browser.py` 在独立完整本机栈验证任务列表、重开、协作与设备派工界面闭环。
- [人工必核] 手机从我的扩展首行进入任务（与技能、MCP 服务同组，宽屏保留独立导航）、筛选并滚动，打开详情再逐级返回列表和我的。宽窄切换和重连不重建详情或重置筛选，从聊天、搜索、通知或深链打开的详情退回原来源。换号或撤权后不能看到旧任务、角标或沿用原账号的筛选。
- [实拍复核] `tests/tasks/ui/task-layout.audit.cjs`、`tests/tasks/ui/task-lifecycle.audit.cjs`、`tests/tasks/ui/task-reopen-browser.audit.cjs`、`tests/tasks/ui/task-tabs-browser.audit.cjs`、`tests/tasks/ui/task-codes-browser.audit.cjs` 与 `tests/tasks/ui/task-return-browser.audit.cjs` 逐张核对深浅宽窄布局、永久编号、重开动态与触控返回。320 × 568 收发单行展开后标题和收起箭头不被顶部遮挡，可打开关联任务，工作设备面板内单个任务可点设备名看详情，点名称及空白不误停。
- [实拍复核] `tests/tasks/ui/running-bookmark-browser.audit.cjs`、`tests/tasks/ui/bot-collaboration-browser.audit.cjs`、`tests/tasks/ui/worker-decision-browser.audit.cjs` 与 `tests/tasks/ui/worker-cancel-browser.audit.cjs` 核对设备按会话和设备去重、弹窗与底部面板只列设备名、用时与停止操作。停止群组不影响别的设备或会话，真实发出行继续保留，聊天流转不带成败图标或状态。跨派协作和实时安全审批独立。
- [人工必核] 在多端同步验证：单次设备执行完成不自动关闭父任务，主人手动结项后在跑设备进程保持独立不受隐式终止。
- [自动] `TestWorkerControlOwnerTurn`、`TestWorkerControl`：主人原会话可查询、取消和追加引导；错号、错派派、错会话拒绝，`waiting_user` 主人确认卡不可越权代批；终态竞态返回权威状态及摘要，不重派。
- [自动] `TestWorkerSteer`、`TestWorkerSteerPublicSession`、`TestDurableWorkerCommandAckAndQueuedReplay`、`TestDurableWorkerCancelBeforeStartAndRunning`：同卡同工作区同 `session_ref` 串行续跑，新结果须携带本次决定编号，迟到的无编号及旧版成功、失败、取消或提问不得改动当前状态、提前结算或吞掉报告，重复命令去重，断线交接保留原件；带设备密钥的执行不得复用可能留有凭据的会话。
- [人工必核] 隔离 CLI 触发审批受阻，核设备、服务端和派派回执均分类为 `approval_required`，不暴露原始诊断或误判为普通失败；引导与取消竞态只产生一个终态，取消后运行标记消失。
- [自动] [原生目录夹具](fixtures/native-917.md) `TestNative917`、`TestNativeHomeCancel`、`TestNativeBinding`、`TestLegacyReviewCannotWrite` #917：合成 ~/.orca/bots/bot-5 含根内绝对、相对软链，实体机原地读写且无重复授权卡或 workspace_unsafe；省略路径按任务分配独立空目录，同任务复用，无任务按执行隔离，显式 state/toolbox 和凭据根拒绝，取消不删原件；云容器绝对链接仍受控。
- [实拍复核] [界面定点选测](../shared/environment.md#界面定点选测)的 `--actions` 示例、`testTaskTabs`、`WorkerTasksUiTest`：逐张核对运行小环和动态线为芒果橙（浅色 `#FFA000`、深色 `#FFBF37`），小字不染色；执行卡并排「查看动态详情」与「停止」，窄屏不裁切。Web/Electron 进度 65% 展开、收起均无底部 2px 线，真实下载与传输进度保留。
- [人工必核] 在四端确认有值时显示验收标准与真实失败摘要，历史目录申请无操作，正常提问仍可回答。旧 review_only 请求明确拒绝且原件不变。
- [自动] `TestAudit866Overview`、`TestAudit866OverviewScale`：只读概览跨派派和会话去重，活跃执行（含结项未停）、有效待决 ID 可重叠，拒绝越权；200 长任务全量超过 256 KiB 时概览首帧 ≤64 KiB，总数准确，稳定游标翻页无重漏。`runtime/bot-runtime/host-pi.test.mjs` 验按授权发现卡片与任务动作。

- [自动] `go test ./server -run WorkerDecisionConversationLifecycle`：升级前只审预启动问题选重试或改目录，原卡结清、提示重发、只发取消不启动 CLI；新卡仍冻结技能并正常恢复。
- [自动] `go test ./server -run DeviceAttachments`：同一正文分设备、协作、主人三类目标，设备空数组显式不传图。跨机默认只派文字，显式选图使用原卡授权。能力不支持、无权或源图不符时不得派出。
- [人工必核] dev 轻载体 01–05：单向委托只回一次；打回重审按原任务多轮修订后终签；并行两派各回一次再汇总；不点名按在手任务查表交接；运行中追加引导后取消，不再启动或冒报成功。
- [人工必核] dev 轻载体 10：一次性短定时仅触发一次；用真实文件引用跨机复制，对照两端内容摘要与目标，不能把本机路径当交付。
- [人工必核] 在 iPhone 和 iPad 打开受阻任务，列表和详情各显示一次受阻，失败动态不显示为待确认或已取消。完成标准为空或只有空白时不显示标签，有值时和长摘要均能换行。
- [自动] Android `TaskCodesTest#blockedOwnerActions`、`Stage2TasksWorkspaceUiTest#blockedOwnerActions` 从无待决卡的受阻任务修改标题、恢复进行中、完成或取消，按原版本提交，未改状态时保留受阻，过期版本返回冲突，失败摘要仍可回读。
- [自动] Web/Electron `Tasks.test.tsx`、iOS `PaiCoTests/testTerminalNote`、Android `TaskCodesTest#terminalNote` 只在完成或取消详情显示匹配的说明，去除空白和重复摘要。四端复核中英文长文和浅深主题，取消原因用普通正文。
- [人工必核] dev 轻载体 11：测试机只读计时 18 秒，首个进度出现后在原话题追问“现在干到哪一步了”。核对 `executions.list` / `executions.inspect` 返回的执行 ID、时间与设备实报阶段，须在终态前据实回报；追问不引导、不暂停、不取消、不重派，原 Worker 连续运行至一次正常回执。

- [人工必核] 合成首中尾标记跨派交接、设备派工、报告分片、回执与续轮，校验摘要和末尾跨三个短帧查询、拒绝越权、重连幂等、取消清理与旧内联。
- [自动] `TestLongDeviceContinuation` 新卡拒收超长说明，回放旧版超 32 KiB 委派和设备任务，核验断线、并发恢复、取消、完整回执分页、失败聚合及续轮；`TestWorkerDocument` 核对只读文件权限、尾部与清理。
- [自动] `TestHostLongPaiReport` 在宿主工具循环中回放拒发、生成作品、附短卡重放、接收方读尾页并提交核验结果；`TestLongPaiReport` 旧跨派请求与回执超过 32 KiB 时以原卡只读视图分页，校验首中尾和摘要、错任务、错摘要与上一轮引用拒绝。
- [自动] `TestHostLongPaiReport` 仅脚本化推理端，真实宿主适配器读取跨派引用最后一页，核对回执携带末尾证据。

## 协作话题

- [自动] `TestContextTextAttachments`、`TestCardDocument`、`TestDeviceDocument`：历史混合附件仅列可交接的文本元信息，不带路径或正文。原卡按 ID 读回带换页符的 UTF-8 末页，设备续办不丢页；改敏、撤销、错卡和伪装二进制均拒绝。

- [自动] #1115 `TestCardDocument`、`TestDeviceDocument` 和 Pi 委派回放：2,197 字原卡拒发无副作用；本轮作品 message_id 或会话附件 ID 随短卡发送，接收轮从实际输入发现读取参数，按 Unicode 游标读到末行。改版不换原文，错任务、过期轮、撤销及跨话题不得读取。跨机或再转交确认一次；设备交付与续办保留完整有界文本，数据库不存第二份，二进制或超限不派发，混合图片仍可用。清空双方历史后来源目录归零；`TestCollaborationPreviewPrivacy` 验证 2,001 字不发卡、2,000 字卡片隐私和详情脱敏。

- [自动] #1063 `TestCollaborationTopicPreview`、`TestWorkspaceDeltaCollaborationAttention` 真实派工、接单、万字回执，主对主零建题，同源话题回读双端预览和空正文锚点，会话与搜索摘要均无行首箭头，进度增量刷新双方，普通消息接管后不再引用旧卡。`TestCollaborationPreviewPrivacy`、Web `Handoff.test.tsx`、Android `MarkdownSummaryTest`、Apple `PaiCoTests` 核对委托脱敏、无安全摘要的旧卡、文件链接跨截断边界和按需展开。`TestCollaborationTopicLinks` 同源派工沿用原话题标题，旧协作话题回放仍核对列表与搜索不残留路径、文件名，纯链接有本地化标题；Android `TopicsTest.emptyCollaborationTitle` 回放同页旧协作空标题。
- [实拍复核] #1063 `first-person-cards.audit.cjs`、`testFirstPersonCards`、`deviceAndPeerReferences` 按影响选取场景（如 iPad 竖屏收起侧栏），所拍逐张目检。仅在协作话题行显示正文预览的旧版中，回放输入草稿后优先显示草稿的行为。定稿话题行保留单行标题和状态，不用草稿或交接预览替换标题。聊天[收发记录](../../DESIGN.md#收发记录)收起时只记交接，展开后可查原文、定位原消息，任务动态按可见性与 ID 精确匹配。
- [自动] #1064 `TestTopicLateReceipt` 归档发起话题，两份回执之间由主人改名。第二份仍进同一新副本，保留新标题，原归档不变。

- [自动] `TestPaiReceiptOwnerExchange` 主人指定简报范围再交给另一派核对，交接前后各插一句。接收派只见委托，原派处理回执时只读到这轮主人的要求和标为不可信的回执，不串前后轮次、不恢复敏感轮次，不增加工具权限。

- [自动] #1064 `TestTopicsCollaboration`、`TestTopicRelay`、`TestTopicReturn` 核主对主零建题，话题 A → B → C 同名同源复用，同名异源隔离。单边归档、清理缓存或删除后再投递、原卡追发和迟到回执只进新的活跃副本，旧归档不变。覆盖接单前删除、两张卡同源回流、手动恢复旧归档不抢占新地址，工作台两端地址始终为字符串。逐跳核目标、原任务、消息与回执各一次。
- [自动] `TestTaskHandoff` 与 `TestCollaborationExpectReplyFollowUpAndIntent` 交接保留任务与权限边界，同操作重试只落一张卡。
- [自动] `TestRestrictedCollaborationProjection` 外部授权派工的接收会话不进入主人内部话题。`TestTopicsDirectedTask` 显式任务定向交接保留实际目标，重试不复制原卡，不派生额外话题。`TestTargetedCollaborationRouteAndReceipt` 复核定向派工的续单仍留在原工作现场，独立协作走主会话。`apps/web/src/api/preview.test.ts` 复核预览里的协作话题同名、目标各自独立。
- [自动] `TestTaskHandoffs` 从原委派追到接收方的回执原卡，核对目标派派、话题和来源。已过期或上代确认不能冒充本代待办。Web `Tasks.test.tsx`、Apple `TaskCodesTests/testActionableHandoffs` 和 Android `TaskCodesTest.actionableHandoffs` 核对接力、并行与确认，不把设备的等待状态再算作第二张卡。
- [实拍复核] `tests/tasks/ui/task-handoffs.audit.cjs` 通过本机预览的 `SKIFF_QA_URL` 和独立 `SKIFF_QA_DIR`，核对中英、宽窄、深浅主题的待确认数量、交接、触区和原卡定位。
- [自动] #1024 `TestBotCollaborationDepthCycleAndOwnerScope` 来信标明来源任务只读，接收派拿它转派必须拒绝，独立派单按父卡接回原链。`TestOneWayCollaborationTargetsAnActiveTask` 定向来信仍可识别自己的任务。
- [自动] #1024 `TestScenarioManagedRelayBoundary`、`TestScenarioBranchCancelAuthorityBoundary`、`TestScenarioWaitOnceDependentActivitiesBoundary` 与 `TestScenarioDeviceTimeoutFailureNotice`：核对三棒接力下游核实主人点名且不泄上游批次、中间派回执保留脱敏父委托且不带主人原话、原卡重复提交 409、无关发信方禁授 `cancel_worker`、失效与超时仅授分支停工权且改稿后旧超时 403、过期签样不唤醒新等待，以及设备超时失败保留进行中任务并入队唯一重要提醒。
