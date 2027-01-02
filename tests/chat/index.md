# 会话对话、排队打断、引用待答、附件与画布（chat）

长文本主动粘贴与宿主附件见[粘贴与长正文](checklist.md#粘贴与长正文)。在一次性 PostgreSQL 上使用 `go test -count=1 ./server -run '^TestOwnerCanvasRevision$'` 验证连续改稿、脱敏及越界拒绝。

[总索引](../index.md) · [公共环境](../shared/environment.md) · [共通测试清单](checklist.md)

覆盖前台对话消息发送与幂等重放、持久排队/停止/打断、失败气泡与精确对账（#710/#711）、消息引用与待答原卡、会话附件与消息资源、作品画布 v1、模型与思考/速度档位选择、dev 定向问答及对话 AI 轨迹评测。

## 各端清单

首字前的思考计时、会话内记忆更新的接收与去重分别见下表各端清单。

| 适用端 | 清单入口 | 差异范围 |
| --- | --- | --- |
| 全端共通 | [共通契约](checklist.md) | 编号问答 `Q-1`–`Q-4`、dev 定向问答、排队/打断后端契约、附件、画布 v1、对话 AI 行为评测 |
| Web / Electron | [浏览器与桌面](checklists/web-desktop.md) | 引用与待答单动作、连续复制提示、消息资源预览、执行卡展开、失败重发与桌面时间格式化 |
| iOS / iPadOS | [Apple 端](checklists/ios.md) | 流正文隔离、长历史发送白屏（#648）、软键盘下翻历史（#652）、引用草稿与时间跨日 |
| Android | [Android](checklists/android.md) | 手机活动与待发队列、弱网/丢回执精确对账、引用待答、消息资源联调与连续复制 |

## 专属前置

- 编号套件 `Q-1`–`Q-4` 仅在独占隔离 HTTPS 栈运行（需 `PAICO_E2E_ISOLATED=1`）；其中 `Q-1` 与 `Q-3` 另需仓库外只读计量文件 `PAICO_E2E_EVIDENCE_FILE`，`Q-3` 需独占合成检索页 `PAICO_SEARCH_FIXTURE`。
- `api/verify.py` 专用于共享 dev 获准后的单条定向问答，需通过安全渠道提供 `PAICO_DEV_ACCOUNT` 与仓库外 0600 授权文件，禁止设置 `PAICO_E2E_ISOLATED=1`；本地角色或模型目录映射可保存在 `tests/chat/.local/models.json`（不含凭据）。
- 附件、画布与排队 E2E 在独立本机栈验证设备接收与会话清理，使用 `tests/fixtures/canvas/v1.json`、`tests/fixtures/chat/chat-queue-device-fixture.go`；流式联调 `message-resource` 需另起 `sh server/test-message-resources.sh preview` 并导出 `RESOURCE_SNAPSHOT`。

## 定向入口

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 聊天内嵌图与首图命中 | `npm --prefix apps/web test -- ChatAttachments.test.tsx -t "chat Markdown"`、`PaiCoUITests/PaiCoUITests/testChatImagePreview` | Web、Electron 仅为本站附件取图并释放地址。iPad 横屏首图中心在顶栏控件下沿仍可直接点击。 |
| 消息任务链接详情 | 以 `VITE_MODE=preview` 为 Web 启动本机 Vite，构建桌面端，设置 `SKIFF_QA_URL` 与 Playwright 的 `NODE_PATH` 后执行 `SKIFF_QA_CASE=chrome python3 tests/run.py tests/chat/ui/message-task.audit.cjs`，另选 `electron`、`mobile` | 合成消息实点编号、带标题链接和历史任务，核对整窗居中、底部下拉、分层关闭、阅读位置与草稿。 |
| 存储与缓存 | `go test -race -count=1 ./server ./node-runner ./packages/host -run '^Test(SessionCache.*\|SessionHistory.*\|ChatUpload.*\|SessionAttachmentsPostgres\|P2PTransferEndToEnd)$'`、`npm --prefix apps/web test -- SessionCache.test.tsx mediaCache.test.ts`、`node --test apps/desktop/test/media-cache.test.cjs`、`SKIFF_QA_CASE=electron-1240-light python3 tests/run.py tests/chat/ui/session-cache.audit.cjs`、`SKIFF_QA_CASE=chrome-390-light python3 tests/run.py tests/chat/ui/session-cache.audit.cjs`、iOS `PaiCoTests/SessionCacheTests`、`TopicsTests/testSessionCleanupIsBoundToPreviewAndCurrentAccount` 与 `PaiCoUITests/testSessionCacheLight` 或 `testSessionCacheDark`、Android `SessionCacheTest` 与 `SessionCacheUiTest#light` 或 `#dark` | 使用隔离 PG、Redis、合成文件和原生设备。设置 `SKIFF_TEST_P2P_HEADLESS=1` 复测无头节点。Chrome 390、820、1360 或 Electron 1240，light 或 dark 各定点实拍 |
| 长表格与列表流式更新 | `npm --prefix apps/web test -- BotView.test.tsx chatStreams.test.ts`，`python3 tests/run.py tests/chat/ui/reply.audit.cjs chrome light 1280 zh long-stream` 或 `electron dark 1152 en long-stream` | 分片渲染、贴底、上翻和最终交互 |
| 输入框粘贴文件 | `npm --prefix apps/web test -- App.test.tsx -t 'desktop local file references|keeps archive read-only'`、`npm --prefix apps/web test -- ChatAttachments.test.tsx`。构建桌面端，设置本机 Vite preview 模式的 SKIFF_QA_URL 和 Playwright 的 NODE_PATH 后执行 `python3 tests/run.py tests/chat/ui/paste-files.audit.cjs` | 仅合成粘贴事件与临时文件，系统快捷键和文件管理器另核 |
| 同轮结项与设备回执 | `go test -race -count=1 ./server -run '^TestDeviceHandoff(IndependentCompletion\|PendingDecision\|ReceiptHistory)$'` | 独立 PostgreSQL，核对消息、提醒与过时进度抑制 |
| 末片排队、失效证据与临时降窗 | `go test -race -count=1 ./server -run '^TestContext(Queued.*\|DamagedCorrection\|HiddenAnswer\|CheckpointCommit\|WindowRecovery\|RevisionScope)$'` | 独立 PostgreSQL、Redis 和回环宿主，核对两种锁排队、连续早到包、答复消失、损坏快照和重建 Core 后的窗口 |
| 切口删除、升级恢复、预算与回执回环 | `go test -race -count=1 ./server -run '^TestContext(QueueBoundary\|BoundaryRollback\|Upgrade\|WindowWatermark\|KernelRoundtrip)$'` | 双仓隔离库，核对换段前后原文、真实队列、同代次预算和内核发出的回复 |
| 长会话、分片、只读引用与滚动整理 | `go test -race -count=1 ./server ./packages/host ./packages/protocol ./node-runner ./server/notification -run '^Test(Context.*\|MemoryUpdateSSEOnly)$'` | 独立 PostgreSQL、Redis 和回环 Host；核对日常与闲置换段、预选后缀、截断句缺口、原文、摘要、恢复、拒绝与 SSE |
| 主会话、话题及离线评测 | `go test -race -count=1 -v ./server -run '^TestTopic'`、`node --test runtime/bot-runtime/host-pi.test.mjs` | 隔离 PostgreSQL；`TestTopicTrajectory` 固定离线脚本 v1、无采样、每例三次重置库与宿主，按动作、拒绝码、回传和持久化结果整例判分，pass^3 须 100%，非在线模型测试。 |
| 会话标题编辑与 AI 候选（Web / Electron） | `npm --prefix apps/web test -- SessionTitle.test.tsx`，构建两端后 `python3 tests/run.py tests/chat/ui/session-title.audit.cjs` | 隔离本机模拟生成、保存、断连和跨端变更，核验输入、错误和实拍 |
| 会话标题编辑与 AI 候选（原生） | iOS `-only-testing:PaiCoTests/SessionTitleTests`、`-only-testing:PaiCoUITests/PaiCoUITests/testSessionTitle`，Android `:app:testUiTestUnitTest --tests com.paico.mobile.SessionTitleTest`、`SessionTitleUiTest#lightChinese` 和 `#darkEnglish` | 按分端清单核对原生导航、取消、权限和回执竞态 |
| 编号问答 `Q-1`–`Q-4` | `python3 tests/run.py api --suite chat --dry-run`（定义见 `tests/chat/api/cases.py`，单条如 `--case Q-2`） | 核对指定模型独立执行、同键幂等、独立搜索源与引用待答续轮 |
| dev 定向问答与离线自测 | `python3 tests/run.py tests/chat/api/verify.py check` 与 `(cd tests && python3 -B -m unittest chat.api.test_dev -v)` | `check` 校验双受众换票与目录；获准后单跑 `PAICO_DEV_ALLOW=ask` 等 |
| 会话标题保存与 AI 候选 | `go test -race -count=1 -v ./server -run '^Test(SessionTitle\|ActionBridgeReplay)$'`、`python3 -B -m unittest discover -s deploy -p test_contract_checks.py` | 隔离 PostgreSQL、宿主回环，核对权限、字符边界、SSE、取消和无写入；四端只在保存时改名 |
| 文件引用卡 API / 设备 | 独立本机 PostgreSQL 下 `go test -race -count=1 -v ./server ./node-runner -run '^Test(CloudResourceScope\|HostResourceDenial\|MessageResource.*\|ResourceSourceIdentity\|ResourceReveal)$'`；容器入口 `sh server/test-message-resources.sh test` | `TestMessageResourceIntegration`、`TestMessageResourcePolicy`、`TestMessageResourcePreview`、分类、Range、同机授权与隔离；仅联调快照用 `sh server/test-message-resources.sh preview` |
| 文件引用卡 UI / Electron 桥 | `npm --prefix apps/web test -- messageResources.test.ts resourceRequests.test.ts`、`npm --prefix apps/desktop run build && node --test apps/desktop/test/chat-files.test.cjs apps/desktop/test/runner-config-ipc.test.cjs` | 异地预览与下载、同机授权定位；四端新 UI 由视觉橙按分端清单补实拍 |
| 宿主图片输入 | `go test -race ./server ./packages/host ./node-runner -run '^Test(SessionAttachmentsPostgres\|TurnImages\|ChatImage)$'`、`(cd runtime/bot-runtime && PAICO_TEST_CODEX="$(command -v codex)" PAICO_TEST_PI="$(command -v pi)" node --test host-images.test.mjs)` | 隔离 PostgreSQL、Node 24、真实 CLI 与本机回环；对话本身保持无状态，不读取私人会话 |
| 会话与附件本机接口 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/chat/api/verify_sessions.py` 与 `tests/chat/api/verify_attachments.py` | 校验会话隔离、附件托管副本与清理 |
| 前台排队与打断 E2E | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/chat/e2e/verify_chat_queue.py`（双端浏览器驱动 `tests/chat/e2e/verify_chat_queue_browser.cjs`） | 持久排队、取消删附件、选中打断保存片段、纯停止自动排空 |
| 结构化提问 | `go test -race ./server -run '^TestP1Choice'` | 原决策卡提交、同步读回与唤醒；需独占 PostgreSQL |
| AI 行为轨迹评测（`pass^k`） | `python3 tests/chat/evals/chat_trajectory_eval.py --replay`（脱敏回放样本 `tests/chat/fixtures/quoted-reply-race-710.json`） | 验证普通引用不越权审批、显式回答仅续原任务一次与硬红线零触发 |
| 会话内记忆更新与较早对话整理 | `npm --prefix apps/web test -- memoryUpdate.test.ts App.test.tsx -t 'memory update\|context compaction'` 与 `python3 tests/run.py tests/chat/ui/memory-update.audit.cjs`（本机 Vite preview 模式和已构建桌面端），Apple `PaiCoTests/MemoryUpdateTests`、`PaiCoTests/HostSetupTests/testMemoryUpdateAppearance`、`PaiCoTests/HostSetupTests/testContextCompactionScroll`，Android `MemoryUpdateTest`、`MemoryUpdateUiTest#conversationPills`、`MemoryUpdateUiTest#contextPosition` | 记忆仅显示变化数量，整理仅显示完成文案，核对流式共存、分页去重、无打扰和分栏居中 |
| 长正文溢出 | 隔离 PostgreSQL：`go test -race -count=1 ./server -run '^TestFullText'`；`node --test runtime/bot-runtime/host-pi.test.mjs`。Web 和桌面用下行命令将 `reader` 改为 `overflow` 核对预览、离线和复制；`long-stream` 核已流完的答复本页保持展开。 |
| 本人长消息阅读 | `python3 tests/run.py tests/chat/ui/reply.audit.cjs chrome light 1280 zh reader` 或 `electron dark 1152 en reader`。iOS 选 `PaiCoUITests/PaiCoUITests/testMessageReaderLight` 和 `testMessageReaderDark`，Android 选 `ChatReplyUiTest#messageReaderLight` 和 `#messageReaderDark` | [共用正文](../fixtures/chat/markdown/reply.md)，核对折叠、独立阅读、复制与返回。另按下一行回归流式回复及表格 |
| 派派回复排版与流式更新 | `python3 tests/run.py tests/chat/ui/reply.audit.cjs chrome light 390 zh markdown` 或 `electron dark 1152 en markdown`。iOS 选 `PaiCoUITests/PaiCoUITests/testMarkdownReplyLight`、`testMarkdownReplyDark` 和 `PaiCoTests/HostSetupTests/testMarkdownReplyStream`。Android 选 `ChatReplyUiTest#markdownReplyLight`、`#markdownReplyDark` 和 `#markdownStream` | [长回复样本](../fixtures/chat/markdown/reply.md)，逐端核对正文、代码、滚动与表格，流式回放只走本机合成数据 |
| 消息表格 | `SKIFF_QA_CASE=light-390 python3 tests/run.py tests/chat/ui/markdown-table.audit.js` | 预览环境，深浅主题与 390 / 1440 宽。核对短词、单行长表头、横滑、折叠与全屏 |
| 引用、消息资源与连续复制 UI | `python3 tests/run.py tests/chat/ui/reply.audit.cjs chrome light 390 zh question`、`python3 tests/run.py tests/chat/ui/message-resource.audit.cjs chrome light transfer/retry`、`python3 tests/run.py tests/chat/ui/repeat-copy.audit.cjs electron dark` | 单动作核对竞态、丢回执、移动重试、SVG 源码隔离与连续复制 |
| 排队、执行卡、选模与附件 UI | `tests/chat/ui/chat-queue-browser.audit.cjs`、`tests/chat/ui/first-person-cards.audit.cjs`、`tests/chat/ui/session-switch-browser.audit.cjs`、`tests/chat/ui/chat-viewport-browser.audit.cjs`、`tests/chat/ui/unused-session-browser.audit.cjs`、`tests/chat/ui/history-feedback-browser.audit.cjs`、`tests/chat/ui/message-time.audit.cjs`、`tests/chat/ui/desktop-message-time.audit.cjs`、`tests/chat/ui/session-rings.audit.js`、`tests/chat/ui/chat-attachments.audit.js`、`tests/chat/ui/verify_attachments_browser.py`（辅助 `tests/chat/ui/verify_attachments_browser.cjs`）、`tests/chat/ui/verify_reset_cards_browser.cjs` | 覆盖展开执行卡、选模与速度标、失败重发、跨日时间与重置卡。仅在队列、设备和协作共用输入框上方面板的旧版中回放运行状态浮层 |
| 服务端对话/画布/模型单测 | `go test -race -count=1 ./server ./packages/canvas ./packages/host ./node-runner -run '^Test(ArtifactPreview\|Quoted.*\|ChatIntentReceipt\|ExactClientMessage\|Foreground.*\|Canvas.*\|HostModelSelection\|HostManagedModelSelection\|PiDualProviderLoopback\|HostFailureReasons\|HostTurnFailure\|SessionAttachmentsPostgres\|ChatUploadCleanup)$'` | 覆盖引用竞态、幂等键、画布版本冲突、双供应商回环与失败归因 |
| 无工具答复 | `node --test --test-name-pattern='#1047' runtime/bot-runtime/host.test.mjs` | 建派、标题、选句、回执和空授权会话的正文交付与工具隔离 |
| 推理中正文 | `go test -race ./server -run TestLiveStepClient`、`node --test runtime/bot-runtime/host-pi.test.mjs` | 同步屏障前的首段、同泡追加与工具隔离 |
| 运行时与前端单测 | `node --test runtime/bot-runtime/{host,host-pi,pi-rpc,web}.test.mjs` 与 `npm --prefix apps/web test -- ModelPicker.test.tsx Handoff.test.tsx chatStreams.test.ts canvasState.test.ts` | 覆盖运行时错误码、八品牌图标与速度闪电、流正文隔离与画布状态（源码位于 `apps/web/src/`） |
| 宿主失败与会话交接 | `go test -race -count=1 -v ./packages/host ./node-runner ./server -run '^Test(HostRunner\|HostLoop\|HostFailureReasons\|HostTurnFailure\|SessionHandoffHistoryBudget\|HostSecretSaveMasksTurn)$'` | 核验迟到终帧、错误分类与脱敏，不自动重放；`PAICO_TEST_PI` 仅指向专用 Pi |

## 主会话与话题

#1033 在隔离 PostgreSQL 运行 `go test -race -count=1 -v ./server -run '^Test(TopicSplit.*|TopicTrajectory|ScenarioTopicSplitCollaborationIsolation|SessionAttachmentsPostgres|MessageWindow)$'`。逐端回放按[四端清单](checklist.md#主会话与话题)检查。

Web 和桌面先分别构建，运行 `npm --prefix apps/web test -- topics.test.ts topicDirectory.test.tsx` 与 `python3 tests/run.py tests/chat/ui/topics.audit.cjs`。使用隔离回环服务、合成账号及真实 Chrome 和 Electron 测试目录，核验分页、状态、原卡和仅发起端跳转。Apple 指定 `-only-testing:PaiCoTests/TopicsTests`，Android 运行 `:app:testDebugUnitTest --tests com.paico.mobile.TopicsTest` 和隔离包 `com.paico.mobile.TopicsUiTest`，设备按公共环境逐台回收。仅在聊天顶部横排话题标签的旧版中回放标签操作。活动、独立归档和轻引用按共通清单定点验收。手机聊天顶部单独核验可用 `PAICO_PHONE_ONLY=1 python3 tests/run.py tests/chat/ui/topics.audit.cjs`、`-only-testing:PaiCoUITests/PaiCoUITests/testTopicNavigation` 和 `TopicsUiTest#navigation`。

#1033 定点执行 `SKIFF_QA_CASE=<状态> python3 tests/run.py tests/chat/ui/topics.audit.cjs`。`chrome-1210-light-zh`、`chrome-393-dark-zh`、`electron-1210-dark-zh` 核对拆题时设备归属、回执、转题预览与文件字节。`chrome-1180-dark-zh`、`electron-1180-light-zh` 从最近 30 条向上翻 21 页至 1,000 条，记录帧间隔、堆内存、节点和旧正文变更。iOS 运行 `TopicsTests/testLongSplitLight`、`testLongSplitDark` 和 `testThousandMessageHistory`，Android 运行 `TopicsUiTest#transferAttachments` 和 `ChatReplyUiTest#thousandMessageHistory`。以相同设备和数据复测，逐帧核对拆分瞬间，分别记录滚动、阅读和跟随状态下的帧间隔、内存及渲染次数。

## 文件引用阅读

内联 HTML 使用 [单动作回放](checklists/web-desktop.md)，在隔离浏览器里检查画布无法访问 Service Worker，且无未捕获的页面错误。

Web 与桌面沿用消息资源入口，先构建两端，安装本机 ffmpeg 并通过 NODE_PATH 提供 Playwright。执行 `python3 tests/run.py tests/chat/ui/message-resource.audit.cjs chrome light files/gallery`，将平台换为 electron、主题换为 dark 或动作换为 files/movie，按需设置 RESOURCE_LANG 和 RESOURCE_WIDTH。仅使用回环合成内容和隔离身份。

Apple 平台定向执行 `PaiCoTests/MessageResourceTests` 的 `testFilePreviewScreens`、`testFilePreviewVideo`、`testFilePreviewPolicy`、`testFilePreviewScope`、`testFilesPreview`、`testFilesBatchDownload` 和 `testFilesCancellationAndLogout`。视频回环服务见 [iOS 清单](checklists/ios.md)。Android 执行 [Android 清单](checklists/android.md) 中的 FilePreviewTest、MessageResourcesTest 与 MessageResourceUiTest。

## dev 轻载体对话

用 [轻载体入口](e2e/verify.py) 离线列出 01–11；`python3 tests/run.py tests/chat/e2e/verify.py 07 1` 仅预览第 07 组第 1 条。核[开发环境](../environments/dev.md)、[任务](../tasks/checklist.md)与[记忆](../memory/checklist.md)后，沿用定向问答的身份、主机、费用和单模型前置。仅在独立测试账号中准备名称为 e2e-甲、e2e-乙、e2e-丙 的测试派派、指定宿主的甲及标题以 e2e- 开头的空白测试话题；另备隔离实体机与云端、空目标目录和合成文件，禁用真实外发。设 `PAICO_DEV_BOT_ID`、`PAICO_DEV_SESSION_ID`，逐次获准后仅对该步设 `PAICO_DEV_ALLOW=light-07-1` 并加 `--send`；换话题先重绑会话。按界面进度分步发送，拍板、文件选取、证据复核与清场由人执行，发送成功不代表通过。

模型回推时序按 `ModelPicker.test.tsx`、iOS `ModelSettingsTests/testModelReceiptWhileNodeRefreshIsPending` 和 Android `HostClientTest.writesDeviceDefaultsIndependently` 定向复核。
