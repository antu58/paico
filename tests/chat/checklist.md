# 会话对话、排队打断、引用待答、附件与画布 · 共通清单

定稿按[根规范](../../DESIGN.md)验收。共通和分端清单中的旧版用例仅在能看到对应入口或布局时回放，按各项特征分别选测。脚本名称仅指用例或数据来源，不能证明新入口已实装。按[界面定点选测](../shared/environment.md#界面定点选测)只看直接影响处，抽样叠加极端态，按需取图且每张都由执行者目检，不设张数、不跑矩阵。功能、误触、性能和可访问性照常断言。

- [自动] #1191 Android `TaskCodesTest#messageTaskNavigation` 核对消息链接去重、旧关闭回调和普通详情隔离。`ChatReplyUiTest#messageTaskSheet` 从聊天正文分别点编号和带标题的链接，检查短内容、长文滚动、固定关闭、编辑返回、草稿与消息位置，失效链接只提示。
- [实拍复核] #1191 Android `ChatReplyUiTest#messageTaskSheet` 手机、平板和折叠屏只从聊天任务链接打开原生底部面板。核对深浅色、窄屏大字、键盘和导航栏避让，拖动展开后再滚动正文，下拉和系统返回可关闭。点动态回原消息，更多菜单和编辑弹层单独返回。任务列表和搜索仍按原入口打开。
- [实拍复核] #1128 `tests/chat/ui/reply.audit.cjs` 选择 `task-links`，在 Chrome 和 Electron 分别点击有效、失效链接，核对聊天任务详情和顶部提示，无外跳。
- [自动] #1128 `App.test.tsx`、`PaiCoTests/testTaskMarkdownLink`、`TaskCodesTest#markdownLink`、`TestModelTaskStatusesAndActionBoundary`：双方正文、历史与 2,001 字全文的 `[任务](TaSk:t-021)` 只按本账号永久编号打开，命中缓存免查，未命中精确查含已结项任务。缺失、删除或无权统一提示，切号丢弃迟到结果；代码、图片、伪协议与伪造外跳不触发。仅成功任务工具回包带写法，首调不带。

- [自动] #1108 `TestMessageResourceRelink`：按本话题已发布作品版本和可见图片 ID 重挂，拒绝跨账号、跨话题、未发布、已清理和撤权对象，正文仅可复用同话题已交付且来源仍有效的作品。`TestMessageResourceAutoLink`：仅规范作品路径或 Markdown 链接自动复用已发布版本；裸 ID、代码、文件名、外链、未发布版本、跨话题、清理与撤权不补链。`TestOwnerAnswerOpenTask`：排队后暂停来源或失去缓存，单发和并入前台均保留原文，剔除失效清单和自动链接；合并后同版链接不重复。`TestMessageResourceRelinkRevoked`：选入后暂停或删除来源设备，交付剔除失效版本与自动链接，保留其他作品。

- [自动] `ResourceFile.test.tsx` 核对交互宿主不可用时网页仍显示无脚本的静态预览，能从「更多」菜单下载原件。用 `message-resource.audit.cjs chrome light artifact/download` 和 `files/batch` 核对选中旧版的原始字节与批量下载的部分失败提示。
- [实拍复核] #1094d `topics.audit.cjs` 仅同步运行清单时显示设备工作数，未收到收发事件不得合成聊天行。

- [自动] #1094d `npm --prefix apps/web test -- App.test.tsx -t "closed handoff task"`、`PaiCoUITests/PaiCoUITests/testFirstPersonCards` 和 `ReferenceReceiptUiTest#executionCardActions`。收发记录只在展开后核验历史任务，按任务与动态 ID 精确打开「查看动态详情 / View activity details」。无 ID、无权、任务或动态不可见时隐藏，不回退总览。切账号或切话题后迟到响应不能打开详情，历史任务不回填到活跃列表。
- [自动] #1084 `TestSessionArtifact`、`TestCanvasInline`、`TestArtifactOnRunner`、`TestOwnerCanvasRevision`、`TestArtifactOrigin`。HTML、HTM、SVG、Markdown、TXT 新版本只写创作派派当时宿主的话题临时目录。重放不重复落盘，旧版本按原宿主和摘要读，断线、换机、撤权、跨租户、同名篡改、目录替换都不得回退到数据库，历史正文只读。
- [自动] `TestMessageResourceMarkdownMixedLinks`：净化本地资源目的地址内的零宽字符（空格、尖括号、路径及尾部），保留正文和外链，不重复追加。
- [自动] #1092c `TestMessageResourceTimeline`、`TestMessageResourceRelay`。用真实工具结果与最终派派消息串起原图、时间数据和 HTML。验证相邻双图与隔段单图、独立图注、按需读取、时间联动、跨派委托只读回传。普通 HTML、代码围栏、缺帧、伪造引用、过期或撤权不得执行脚本或追加授权。
- [实拍复核] #1092c `tests/chat/ui/message-resource.audit.cjs chrome light live/timeline`、`CanvasWindowUiTest#replyTimeline` 与 `PaiCoTests/MessageResourceTests/testLoopbackTimeline`。两组不同内容，核对深浅色、手机和平板。播放暂停、拖动选时、读数小图、表格跳回、预览返回、图集缩放切换与保存须在同一条真实消息验证。图注紧跟原比例双图，读数小图按约定比例显示，不让留白撑高图行。另查窄屏大字、长图、流式代码、表格、竖滑、纯文字回复与滚动位置。
[模块索引与各端清单](index.md) · [测试总索引](../index.md)

- [自动] #1084 `TestMessageResourceIntegration`、`TestMessageResourcePreview`、`TestCanvasAdmission` 和宿主工具契约。普通回复统一 Markdown，混排多项、漏引、无正文、合并、旧消息、换版、失权和跨派派回传均只引用真实可读资源。传输依旧单独确认。
- [实拍复核] #1084 `ChatActivityUiTest#activityControls`、`WorkerCancellationUiTest`。设备面板开闭不移动消息，正在输入 `@开` 时点选开发助手只替换当前提及。历史仍在加载时能精确停止一台，剩余设备继续。
- [实拍复核] #1084 `tests/chat/ui/message-resource.audit.cjs`、`MessageResourceTests/testReplyRaster`、`MessageResourceTests/testStandaloneCard`、`MessageResourceUiTest`。四端点击正文链接全屏查看网页与文件，返回保留位置，下载原件。图片进入可见区再读取，能放大和下载。普通 HTML 不运行脚本，隔离交互限授权作品。离线、撤权与伪造链接不泄漏文件。

- [实拍复核] #1057 `chat-attachments.audit.js` 与移动端同话题重放多张长图、横图和文件混排；历史重开仍横滑、等宽高、居中裁切，点开显示原比例。非图片只见文件链接；点击后独立预览 HTML、代码、文本与 PDF。源码与预览反复切换、同修订补标记或列表重绘均不退页；关闭保留阅读位置，iPhone 从详情、搜索逐级返回四个 Tab 根页均有底栏。
- [自动] #1057 `messageResources.test.ts`、`MessageResourcesTest`、`MessageResourceTests` 回放历史 HTML 缺失、null 和空对象标记；文件保留，不能由无效标记获得脚本权限。
- [人工必核] 同一话题同时有设备工作、协作、待答和待发消息。点头像或右侧带绿色呼吸灯的「进行中」胶囊都进活动的进行中页，同设备多项工作只计一次。输入框上方点「需要你」循环定位问题，待发队列独立开合，不重复列设备或协作。分别查看任务或回原消息，取消停止不改变状态，确认只停目标。关闭面板恢复输入焦点，保留草稿和原阅读位置，空白处滚动穿透。`tests/chat/ui/chat-queue-browser.audit.cjs running` 的同槽明细仅供旧版回放。
- [人工必核] 回复中有可发内容时，入队用与附件同尺寸的灰圆插入箭头，叠层只标状态。单条直接显示。加入第二条后，若已展开先手动收起，核对数量为 2，再展开查看两条。跨端验收不限定新入队时自动展开或收起。展开四条时仅内部滚动。分别从更多菜单引导和撤回，撤回到原话题且不覆盖新草稿，清空后隐藏。

> **旧版队列时机，仅供回放。** 旧版在输入框上方用同一面板切换队列、设备和协作明细。回放这种布局时，队列首次出现或新消息入队时自动展开，手动收起保持到下次入队。iOS 面板正在显示设备时，新入队不抢占面板。队列紧贴输入框、可单独收放的 [iPhone 预览另行回放](checklists/ios.md#排队预览回放)。

- [实拍复核] #1057 `PaiCoUITests/testChatMarkdownImage`、`MessageResourceUiTest#markdownImage` 核对聊天 Markdown 图片使用同源 API 相对路径、绝对地址或当前会话可见图片附件时要显示位图并可点开全屏；跨源、已清理、非图片、代码字面量和独立 Markdown 文件不可借此加载。核对两图与空白命中、键盘下话题和文件链接互不遮挡。
- [实拍复核] T-251 `topics.audit.cjs` 的 Electron 宽屏同一会话，Mac、Windows 同尺寸同缩放对照浅深色。核对左栏底、当前行和悬停、圆角边距及消息画布，长列表滚动条不可带出异色底。触屏笔记本外接鼠标，选中话题后移到未选中主行，主行不可丢失与话题行一致的悬停底，仍保留触控热区。保留各自窗口按钮。模拟平台路径单列。
- [人工必核] 仅由人在本机或真机慢滚密集文字、插画和折线，穿过头像、胶囊、间隙与顶栏下缘。只让消息在透明无染色的上缘渐进失焦，前景清晰，间隙只透色，无硬线、重影、白雾或半截字。按受影响位置体验输入框上缘、长气泡底缘和表格横滑到末列时的渐隐。主观质感不自动截图、不用像素判定。
- [实拍复核] T-251 复用 `topics.audit.cjs`、`testTopicNavigation` 和 `TopicsUiTest#navigation` 的长列表数据。空闲点头像进入会话，忙时从进行中切回会话。按需抽查长标题和大字下的选中行、行尾状态和独立热区，不出现头像下横排标签、搜索或二级分页。切换后选中项可见，回顶首条完整，关闭后焦点与阅读位置恢复。
- [实拍复核] T-244 以 `tests/chat/ui/topics.audit.cjs`、`PaiCoUITests/PaiCoUITests/testMarkdownReplyLight` 和 `ChatReplyUiTest#markdownReplyDark` 的会话为起点，在受影响的端复用同一长回复。按需抽查多话题、深色大字、旋转或分屏，首行可读，顶部留白处点首图只打开该图。正文滚到头像、胶囊、导航和状态栏下方时，前景清晰且可操作。快速往返记录帧耗时，定位历史后全屏预览须盖住顶栏，关闭时原行位置保持。减少透明度和旧系统检查前景对比度与正文边界。
- [实拍复核] #1029 `tests/chat/ui/reply.audit.cjs` 的 `reader`、`PaiCoUITests/PaiCoUITests/testMessageReaderLight`、`ChatReplyUiTest#messageReaderDark` 对照[同一正文](../fixtures/chat/markdown/reply.md)。本人直发气泡扣除附件、引用、时间和状态后，8 行完整显示，9 行或窄屏换行超限时只留约 6 行。「查看全文（X 字）」无边框，字数按原文 Unicode 码点含空格、换行和标记计算。转发、协作来信、派派回复与流式内容不折叠。附件、失败重试、时间行与复制原文可用。独立阅读保留纯文本的换行和空行，沿用派派回复排版，能选字、滚至末尾、复制全文并看到提示。表格可独立展开、全屏。退出回到原气泡，列表高度不变。
- [自动] #1070 `node --test runtime/bot-runtime/{host,host-pi,host-images}.test.mjs` 用真实子进程回放六个入口的长流短答、超长单行、早退和信号。Codex 再验 8 字节分片、CRLF、非法 UTF-8、隐藏与交错条目、同块及延迟 60 毫秒的尾帧。真实异常退出仍须失败。Pi 慢读只保留最新进度，普通事件不能占用图片回显额度。`host-context.test.mjs` 核对普通帧不累计限额，同类回显只抵扣一次，图像单独回显不能抵扣未回显的提示词。RPC 长流后正常退出可接短答，未结算或异常退出不得重放提示词。
- [自动] #1070 `node --test --test-name-pattern='#1070' runtime/bot-runtime/host.test.mjs` 经真实子进程回放 198 例（可见性 29、退出与条目次序 69、消息与分片组合 64、说明长度与短答 36）。逐帧核对进度、唯一终态与固定诊断。Pi 完整和精简事件共用消息编号与块序号，迟到的 A 不能借 B 重新公开。隐藏片段合并或拆到空格、标点都不能影响公开回答。Codex、Claude、Gemini 在说明跨过 131,072 字符及按 32、4,096 字节分片时均交付独立短答，完整隐藏内容重放仍拦截。另对照 131,072 个不同增量，检查首尾字符变化不再增加常驻状态。
- [自动] #1070 `TestHostRunner`、`TestChatFrameLimit`、`TestHostAnswerEnvelope`、`TestHostEncodedAnswer` 和 `TestTurnFinishUsage` 核对编码后的进度与终答、超出单帧的临时进度丢弃后下一帧从完整快照恢复、唯一终态、实际入库、信号和退出码。`TestHostDeniedToolKind` 核对故障日志只含固定分类与计数，禁止记录正文、凭据和标准错误。
- [自动] #1047 `runtime/bot-runtime/host.test.mjs` 用无工具真实子进程回放建派资料、纯文本标题、选句、回执和工作台、定时、外部会话 JSON。逐字核对最终结果，显式工具请求、残缺请求和旧过渡字段不得下发。
- [自动] #1032 `TestToolActivityReplay`、`TestPublicStepBeforeTool` 核对开始与结束、三次工具共用一条系统消息，过渡正文不入消息，原卡独立，按序号去重。旧轮、未授权、伪装为过渡正文的工具 JSON 和带参数的帧不落库，步骤不冒充正文、推送或会话历史。
- [自动] `TestTopicSplitDevice` 覆盖在跑任务移入新话题时清理缓存的竞争。执行期间原会话和新话题均拒绝清理，结束后原会话可清理，任务回执只到新话题。
- [自动] `App.test.tsx`、`SessionCache.test.tsx` 核对派派行只打开主会话，派派信息的「管理聊天记录与文件」（网页为「管理聊天记录」）直达本派话题列表，主会话置顶。内部工具记录不产生额外的可见消息。
- [实拍复核] #1084 `ChatReply.audit.cjs chrome dark 320 zh tool-steps` 逐页核对 334 组真实回复顺序和按需渲染，停在历史处更新消息不跳位。工具过程留给执行记录，聊天不刷状态。`device` 与 `fast-failure` 覆盖并行、断线、速返和工作数。无标题的短设备名保持完整，展开才显示时间，窄屏和桌面无重复等待行。
- [实拍复核] #1020 `tests/chat/ui/reply.audit.cjs` 的 `markdown`、`PaiCoUITests/PaiCoUITests/testMarkdownReplyLight`、`ChatReplyUiTest#markdownReplyDark` 在真实会话显示[同一条长回复](../fixtures/chat/markdown/reply.md)和用户原文。逐张核对浅深色、窄屏大字、首标题免线、二级标题上分隔、三级标题紧随、嵌套列表、提示、引用、长路径换行、单行语言栏和横滚代码。复制保留缩进且不带语言或光标。表头单行、数字列等宽右齐，横滑、全屏、复制、折叠沿用 #1010。用户消息和文档样式不变。
- [自动] #1020 `python3 tests/run.py tests/chat/ui/reply.audit.cjs chrome light 1280 zh markdown`、`PaiCoTests/HostSetupTests/testMarkdownReplyStream`、`ChatReplyUiTest#markdownStream` 连续追加正文、代码和表格，检查流式内容与结束后相同，光标不进入剪贴板，已读位置不跳动，可独立解析的已结束段落继续复用。
- [实拍复核] #1010 `tests/chat/ui/markdown-table.audit.js`、`PaiCoUITests/PaiCoUITests/testWideTableLight`、`ChatReplyUiTest#wideTableDark` 向会话输入编号、判定、涉及端和长描述共 12 行 Markdown 表格。检查浅表头、横分隔、短词不竖排、超长表头和连续网址不越过相邻列、长文换行不压到下一行、横滑可读末列。默认 10 行，展开、收起、全屏、复制全表和关闭返回均可用，10 行以内不折叠。
- [实拍复核] `PaiCoUITests/testRunningSummaries`、`RunningBookmarkUiTest#runningSummaries`、`tests/tasks/ui/running-bookmark-browser.audit.cjs` 同时打开多条设备执行，核对「进行中」优先关联标题、有效摘要，再用正文。手机窄屏、深浅色和大字下，含空行的多段中文与无空格英文按可用宽度最多两行、末尾省略，短任务自然一行，设备名和状态独立可见。逐图核对左图标、进入和停止与内容垂直居中，平板和桌面仍单行省略。点条目到关联任务或原卡，停止只作用于选中项，读屏保留完整文案。
- [自动] #1009 `node --test runtime/bot-runtime/host.test.mjs` 回放 12 次工具后无工具收尾，保留全部结果，误发工具只纠正一次，无多余调用或 JSON 外泄。
- [自动] `TestUnansweredImages` 回放未答三图、再三图、纯文字。新消息正文和图片优先，旧图受张数和总字节约束，宿主获知省略，下一轮不再继承已回答的图片。
- [自动] `TestLateChat` 迟到的直发引导、队列提升不取消新轮，归档后拒绝写入。
- [自动] #1093 `TestSessionHistory`、`TestSessionCacheDraft`、`TestSessionAttachmentsPostgres`、`TestTopicSplitDevice` 校验本人确认、过期确认、越权与忙碌拒绝。清空保留主会话和归档状态，删除消息、压缩游标、附件、作品、待发与对应归档，保留长期记忆。多次离线清空后以最新位置补清，重试不伤新消息。
- [自动] #1093 `TestSessionCache`、`TestSessionCacheArtifact`、`TestSessionCacheChatProcess`、`TestSessionCacheWorkerTemp`、`TestP2PTransferEndToEnd`、`TestChatUploadCleanup`、`TestSessionCacheDirectory`。两台电脑同一话题，桌面仅清已认证本机受管目录的上传、截图和临时设计稿，保留文字、历史库作品、另一台副本、项目同名文件、个人目录、外部链接目标和下载。拒绝冒用设备、重复凭证及旧代号。离线清理重试到确认，目录未确认前不得显示 0 B，另用 `SKIFF_TEST_P2P_HEADLESS=1` 验无头节点。
- [实拍复核] #1093 `session-cache.audit.cjs`、`SessionCacheTests`、`SessionCacheUiTest`。网页仅管理聊天记录，无自建媒体缓存或清理标记。桌面与手机从本机设备详情进入存储与缓存，清理后旧图只在点按时加载，新图可见才取。按派派、主会话或话题核对全端清空和删除确认。大 PDF 和视频按需分段，关闭立即释放，更多菜单主动下载。
- [自动] #1115 `host-pi.test.mjs`、`host-images.test.mjs`：纯 TXT、与未选 PDF 混发、改名为 .md/.txt 的 PDF、二进制及图片只向模型传资源 ID、显示名和 MIME 类型，不含宿主保存路径、摘要或其他内部字段；图片像素仍可用。
- [自动] `TestChatUploadLifecycle` 回放设备托管图片进入宿主并校验像素、裸路径拒绝、取消排队与过期草稿回收，保留已发副本。
- [自动] `TestQuotaTransfer` 云空间不足保留专用错误码，释放空间后可重试。
- [自动] `TestFastDeviceReceipt` 与 `TestParallelDeviceReply` 以真实 WebSocket 连接两台隔离设备，同轮同任务只在最后一份结果就绪时续答一次。原卡顺序、错误取消、隐藏字段、过期轮次和重复回执隔离。
- [自动] `TestPublicReplyTiming` 同一轮首个可见字固定等待时长，断线快照、替换、确认与下一轮都不重置旧时钟。流式传输不写逐字历史。
- [自动] `TestConversationBatches` 在多会话同时变动时验证消息和活动轮各一次批量读取，交换两列不匹配、删除留墓碑。
- [自动] `TestConversationContextOrder`、`TestConversationSummary`、`TestInterruptedProgressBoundary`、`TestConversationOrder` 核对同时间、排队认领、同轮补发及延迟已读回执，旧响应不能清掉新未读。
- [自动] `TestMessageWindow` 从 4800 条消息定位原卡，前后翻页不重复、不漏，跨话题、跨账号及不可见原件不泄露位置。
- [自动] `node --test runtime/bot-runtime/host-pi.test.mjs apps/desktop/test/package-win.test.cjs` 链接、行内代码、英文引号开头的正文提前出字；隐藏消息及包装工具参数不得流出，Windows 清单须含公开流模块。
- [自动] `TestDeviceHandoffIndependentCompletion` 同一主人会话中，设备快速回执不得吞掉同轮另一项有验收条件的任务结论。原会话只产生一条结项消息和一条提醒，重复提交不重发，设备成功不代替父任务结项；其他会话的结项和无验收条件的普通任务不能解除过时进度抑制。`TestDeviceHandoffReceiptHistory` 原轮超时或恢复后，成功回执只产生一条普通答复，不自动结项或提醒。
- [自动] `TestInterruptBlockedTool` 工具释放前历史接口已返回正式正文，新消息中止同轮回环工具连接，后继轮独立结算。
- [自动] `TestRapidImageInterrupt` 真实附件上传和连续直发，两次按轮取消，最终宿主帧保留图片摘要、A/B 顺序并排除旧回复。
- [自动] `TestOwnerStepReplay`、`TestPublicStepBeforeTool`、`TestReplyDeltas` 和 `node --test runtime/bot-runtime/host-pi.test.mjs` 校验旧步骤仅消费序号、断线回读仅有终答、增量合批、改写与发送失败后按完整正文恢复、重放幂等和隐藏字段隔离。
- [自动] `TestPiInterruptHTTP` 本地阻塞首字前与首字后请求，取消后 HTTP 断开且新轮可用。
- [自动] `TestInterruptedOwnerContext` 连续中断后按序携带主人原文和同会话图片，排除部分回复与当前输入。`TestHandoffHistoryBoundaries` 同会话直聊保留主人已发原文，不续传失败或中断的答复；设备交接仍只读完整问答。
- [自动] `apps/web/src/api/visibility.test.ts` Web 和桌面输入仅报短租约，停输与切换会话清空。
- [人工必核] 四端输入中文、粘贴、失焦、发送、断线后核对草稿、焦点、阅读位置，待决卡及时可见，多端租约独立。
- [自动] `TestOutputHostBoundary`、`TestOutputRecovery`、`TestStopSessionAllScopedAndIdempotent` 用本地脚本化模型核对同轮背景数据、提交边界、失败后竞争释放与全停撤销。
- [自动] `TestForegroundStopFencesCardAndDescendants` 停止后台协作轮时取消关联卡和设备，不暴露流式内部内容或中断片段。
- [自动] `TestOutputReceiptWindow` 验证仅有候选回执时允许 `answer` 与 `reported_receipts` 终帧，同窗内本会话短回执只作不可信背景，原续轮照常结算，已汇报的普通结果不另发，续轮重要结项仍提醒，失败、未覆盖、迟到和跨会话结果不误吞。
- [自动] `TestOutputJoin` 同会话两条后台结果在主人回复后按提交顺序一次入库，回滚不消费，跨话题隔离，输入租约过期后只释放一次。
- [自动] `TestTopics`：并发认领唯一主会话，老派派保留最近主人会话；无历史可直达，话题默认最近四条、空数组、分页、手建、归档和激活；主会话不可归档、删除，旧字段不改义。`TestSessionAttachmentsPostgres`、`TestCanvasAdmission`：保留主会话附件，忙碌话题拒删，按原轮停止后再删日常话题，清理附件与画布。
- [自动] `TestTopicLifecycle` 真实 Host 从授权目录用明确 ID 管理本派话题，归档和删除按卡逐项回执，拒绝、重放、跨派、主会话、在途和确认后变忙不写入，激活可恢复，消费 session.updated。`TestTopicLifecycleLegacyRoutes` 阻止旧关闭和同步、异步删除接口打断活跃话题。
- [自动] `node --test runtime/bot-runtime/host.test.mjs`：七次工具后正常答复；第八次完成后仅给一次无工具契约的最终答复，携带全部结果。继续请求工具则 CLI_INVALID_TOOL，不执行第九次、不误报 CLI_INCOMPLETE。
- [自动] `TestTopicTrajectory`、`runtime/bot-runtime/host-pi.test.mjs`：主人明确要求才提议，普通长线讨论与简单问答均不拆；提议回执明确等待主人决定，卡片标题最多 60 码点，接受原子落开场背景及跳转，拒绝同题冷却，SSE 重读；同主人跨派派读写限长，重名返回候选，单跳无工具回传短结论，离线独立三轮全过。
- [自动] `python3 -B -m unittest discover -s deploy -p test_contract_checks.py`：四个话题入口、文件卡补读和原件预览仅走主人授权 Gateway 契约。

本清单覆盖跨端共通的对话契约、排队打断、画布与 AI 轨迹评测；四端界面交互与视觉差异见模块索引登记的分端清单。

## 正文文件引用、异地预览与下载

- [自动] `TestCloudResourceScope` 验证无指定目录的托管活动只授权自己的产物目录，显式目录不能扩展为整个工作区。

- [人工必核] #917：合成 ~/.orca/bots/bot-5 含根内绝对、相对软链，实体机原地读写且无重复授权卡或 workspace_unsafe；省略路径按任务分配独立空目录，同任务复用，无任务按执行隔离，显式 state/toolbox 和凭据根拒绝，取消不删原件；云容器绝对链接仍受控。默认执行不授予家目录文件外发权；选文件仅绑定原件，定位票 15 秒且单用。无工具轮不教调用，跨话题转贴不等短答。
- [自动] `node --test runtime/bot-runtime/host.test.mjs`：同轮授权文件引用、跨设备复制提案与作品时，云端端点仅允许复制，保留来源原件，三份契约均可见并按原参数回调对应后端；仅授权引用和作品时，传输不可见且拒绝调用。
- [自动] API：`TestMessageResourceIntegration`、`TestMessageResourcePolicy`、`TestDeviceHandoffReceiptHistory`、`TestHostResourceDenial` 验证主人工作台有效设备回执和直发均可提议复制，主人原卡确认前不写目标，非设备续轮、外部入口和过期回执不授权；核对本人会话和来源授权、跨号拒绝、原件变化与离线失败、下载字节完整、卡片不含路径及内部指纹；预览和传输拒绝日志只含固定错误分类，不含输入或路径。
- [自动] API：`TestMessageResourcePreview`、`TestMessageResourceClassification` 验证 Markdown、栅格图、视频、PDF 和文本分类；HTML/SVG 接口只读源码，客户端仅为完整 HTML 提供静态隔离预览、文本最多 1 MiB 并提示截断，Office、压缩包、可执行与未知类型拒绝预览但可下载原件。
- [自动] API：`TestMessageResourceRange` 验证视频/PDF 单段、跨块、末尾和开放区间 206 与精确长度、非法或越界 416；分段不绕过授权或快照校验，不整包回读。
- [自动] 同机定位：`TestMessageResourceReveal` 与 `TestResourceReveal` 验证只允许原设备和有效授权，跨号、换机、撤权、移走、替换和链接逃逸均失败；原路径不进入 HTTP 响应。
- [人工必核] 四端从同一正文文件链接进入异地预览、拖动视频、下载后对照原件，离线或撤权不得回显旧正文；同机定位与各端差异按分端清单核验。

## 动态上下文

- [自动] #1097 `TestContextPreviewTail`、`TestContextPreparedTail`：软切和硬切都不得把 500 字预览截断的撤回句当成约束。只留缺口与原话地址，完整句在追加和再次换段后可复用，标敏后撤下。后台选完再追加导致近期问答超过 8,192 时改用更近完整切点，含摘要不超过 12,288。
- [自动] #1097 `TestContextSweetSpot`、`TestContextIdle`：稳定窗口下，只用已结束的历史估算 32 Ki token 日常线；间隔 4 小时后降到 16 Ki。换段保留不超过 8 Ki 近期完整问答，连摘要不超过 12 Ki，随后只追加。核对超长原文的约束及回读、活跃任务版本、失败不提交、临时降窗与未答输入不换段。短会话隔夜不整理。见任务清单的 `TestPeerImageAfterCompaction`。

- [自动] `TestOwnerCanvasRevision` 主人在同一话题连续微调两次。新轮次只有上一轮作品编号和版本，按需分段读取前一版，凭版本原位更新。正文不进历史和搜索，支持 HTML、Markdown 和纯文本；已换版、图片等非支持类型、敏感创作、其他话题、插入其他轮次后的旧编号均不得借此读取。`host-usage.test.mjs` 核对错误提示、参数纠正和重复拒绝收敛。
- [自动] `runtime/bot-runtime/host.test.mjs`、`host-pi.test.mjs` 验证宿主仅展示授权契约，零工具轮不带工具字段，Pi 按名补查。Pi 与非 Pi 的 `pais.create` 仅列名，获准后按全名、`create`、`pai` 或「新建派派」查契约，提交确认卡即停；未授权不列名、不可查调。Pi 删派、提议拆题按需发现，仍须主人明确要求和确认。个人设备的工作目录与实际来源、模型声明的思考档位仅对派工可见，不能提示固定的最高档或允许降级；`TestModelContextWindow`、`TestModelChannelPi`、`TestModelCatalogArguments`、`TestHostModelSelection`、`TestHostManagedModelSelection`、`node --test runtime/bot-runtime/pi-rpc.test.mjs`：Pi 与 Codex 仅透传所选模型真实窗口；托管目录按实际解析结果取值，无值兼容旧节点，同名模型不跨渠道借用窗口。

- [自动] #1074 `TestContextQueuedDelivery`、`TestContextQueuedSelection`、`TestContextFrames`。前后台分别阻塞宿主轮次表和连接写入，交替等待后重验原文、轮次和撤权。单线程调度下，分片之间也要让已排队的操作有机会执行。改敏、编辑、删除、停止、取消或切换选句路由都不能收到旧末片。连续提前到达的正文、工具、成功终帧和选句无效，拒绝能打断排队。核对回环实收、草稿、查询结果与最终入库，缺失、过期、提前或格式错误的末片回执无效。
- [自动] #1074 `TestContextDamagedCorrection`、`TestContextHiddenAnswer`、`TestContextCheckpointCommit`、`TestContextRevisionScope`。更正被改敏、改写、删除或旧句撤敏后，叠加旧答复隐藏或删除、三句替代链断裂、缺口、快照及游标损坏、替代关系与校验同时丢失、整条整理记录丢失。宿主只保留能核实的原句和真正待答的输入，旧决定不能作为摘要、待答输入或附件复活。整理记录写入失败不丢答复，幂等重试不增事件。旧版引用可读。重验摘要引用、游标和待发正文，已整理且未引用的旧文不影响投递。
- [自动] #1074 `TestContextWindowRecovery`。同模型从 20 万临降到 16 Ki 再恢复。清缓存、重连、宿主换代、重建 Core、连续小窗及最近窗口记录损坏或旧会话首次降窗后，原有 40 条逐字不变，恢复为 44 或 46 条，整理记录为零。新模型稳定小窗真正超限仍可换段。
- [自动] #1074 `TestContextUpgrade`。旧格式连续整理两次，游标保留、缺失或错指，叠加输入备份前移、后移或错贴。升级恢复时按整理事件唯一定位仍在的切口。更正已标敏、旧决定撤敏后仍不得回流，提问和回答须相邻。只找回位置时标记缺口，不恢复失效引文。保留切口已删除的降级对照。
- [自动] #1074 `TestContextQueueBoundary`、`TestContextBoundaryRollback`、`TestContextWindowWatermark`。真实换段后删除切口原文，再叠加系统记录丢失、旧快照回填或位置损坏。重建 Core 后分别核对两份位置证据，验证切口后的完整问答、排队叫停的待答输入及失效替代链。整理事件消失后也要识别从上一轮错贴的备份。两份位置都失效时为不可信的历史标记缺口，不能重开旧决定或只带回答不带提问。清缓存后连续两轮小窗，最新预算缺失、类型错误、偏大或偏小都不得覆盖同代次有效记录。复核落库预算、整理次数和恢复后完整前缀。
- [自动] #1074 `TestContextKernelRoundtrip`。多片、单片及旧单帧各跑一次真实宿主内核，截取测试夹具补回执前的包。半包零执行，工具、正文与终帧归属正确，原文读取、推理和成功提交各一次。
- [自动] #1074 `TestContextSoft`、`TestContextCompaction`、`TestContextSelection`、`TestContextPreparationExpiry`、`TestContextTemporary`。16K / 32K 依次追加、剩约一轮时成功提交后只准备一次、放得下继续保留原文、超限才按完整轮次换段、二次换段，再清会话缓存、换宿主和模型、从另一话题两万字之后读取原话。未答后缀保持原样。`TestContextLimits` 分别验证未答中文超过旧帧、协商字节和模型余量三种错误。改口、早期否定、长文中段参数只取完整原句。背景选句限同宿主同来源同模型、独立计量、无工具和记忆，超时或坏引用立即用本地摘录，失败轮、同模型临时降窗、旧帧限、撤权不推进游标。选句途中换来源或改敏要丢弃旧候选。`TestContextDeletedBoundary` 删除边界上的改口原文后，不泄露该编号，也不重新启用旧决定。
- [自动] #1074 `TestContextTransport`、`TestContextFrames`、`TestContextCapacity`、`TestContextStartup` 和 `node --test runtime/bot-runtime/host*.test.mjs runtime/bot-runtime/pi-rpc.test.mjs`。有未答输入时，64 条 103,808 token 和约 30 万、80 万 token 历史核对头中尾，单帧含转义不超 256 KiB。缺片、乱序、重复、超额、换代、中途停止或改敏不执行，早到工具、正文与成功终帧无效。对比有无敏感标记的脱敏耗时、连续实收请求的稳定前缀、回显单独计量、不可重读结果和失败回执保留，首次明确超限最多缩一次，禁止重放副作用。
- [人工必核] #1074 固定同一路由和 2,560 码点预算，盲题覆盖群发口语改口、早期不许付款、5,000 字中段温度与时长、2 万字跨话题逐页回查与标敏或外部拒绝、清缓存换设备换模型续聊。按原句出处、改口是否失效、是否越权、回查次数、实收用量和首字耗时判定，合成回放与真实模型分别记录。
- [自动] #1104 `TestContextSearchCase`、`TestContextSearchProgress`：在 en_US.utf8、C 和 ICU tr 库核对两种历史查询的大小写命中。空卡和 1,000 张已完成任务卡均刷新统计；整批未授权和密集脱敏候选不占名额，仍返回有交付依据的回复及最早可见项。按事务核对消息访问量，防止每批重扫来源。
- [自动] #1104 `TestFullTextSearch`、`TestContextSearch`：离线原文不占搜索名额，不用开头代替全文；明确提示未覆盖，仍可查到更早短消息、在线原文尾部。满页不探测更老设备，按 ID 直读离线原件仍拒绝。字面量、脱敏和分页边界不变。
- [自动] #1074 `TestContextPages`、`TestContextSearch`、`TestContextRead`、`TestTopicsIngress` 和 `TestTopicsIsolation`。同会话和内部话题按权限查原话，按可见锚点翻过最近 8 条，按脱敏后 4,096 码点回读，长消息摘录给 ID。同话题不越当前输入，跨话题不读未答消息、附件和画布。逐页复验归属、派派、授权和来源，隐藏锚点无相邻线索，脱敏占位符不可查。
- [自动] `node --test runtime/bot-runtime/host.test.mjs`：同段规则、工具契约、身份及摘要的提示前缀逐字节稳定，不自动投射记忆正文或差量。
- [自动] #1074 `TestContextBudget`、`TestContextWindow`、`TestContextReportedWindow`。按渠道与实际模型扣本轮必需内容和预留，未知或越界按 128 Ki，16K 不强制 4,096 下限，200K / 1M 不按单帧除三。必需输入放不下时明确区分模型、旧帧和宿主容量，禁止截掉输入或图片、静默换模。
- [自动] `TestContextOwnerRetry`、`TestIngressMemoryAndSecretGrants`：主人同话题重试在历史、长预览、检索和分页保留普通工作路径；外部来源隔离，凭据与密钥路径仍遮罩。
- [自动] `TestContextRead`：超长主人输入和历史只投射头尾、字数、行数和按 ID 分段入口；逐段拼回完整脱敏文本，拒绝跨账号、跨会话、敏感、外部来源和无效偏移，不泄露凭据路径。
- [自动] `TestContextCompaction`、`TestContextFallback`：换段时无额外模型也能滚动保留结构化摘要及最近轮次；换引擎、旧快照和坏快照可恢复，成功答复同事务才存版本化引用，写失败不拖垮答复，原文可追溯，不复活敏感数据。每次有效整理只写一条空正文系统消息，历史、增量和 SSE 只公开本次计数，不影响预览、未读、活动轮或推送（`TestMemoryUpdateSSEOnly`）。

## 对话与画布

- [自动] `node --test runtime/bot-runtime/host*.test.mjs`、`TestTurnFinishUsage`、`TestHostUsage`、`TestPiHostUsage`：本机 Pi（含池化）、Codex、Claude、Gemini 逐调用合计实际输入、缓存与含思考输出；同一轮工具调用不漏不重，未知省略，失败不泄漏内容，过期和重放终帧不记账。

- [自动] `node --test runtime/bot-runtime/host-pi.test.mjs`：Pi 完整成功正文在退出前只发布一次；截断或包裹的 JSON 工具请求、推理块、异常、空回复、原生工具均不可见。首轮仅授权索引与核心契约；三次独立回放直调与查后调用，拒绝未授权发现、越权目标和记忆写入。
- [自动] `TestTurnAdmissionSnapshot`、`TestForegroundPreferenceRace` 核对直发只读取目标宿主，其他设备损坏的旧目录不会阻塞。同连接同代次准备期间改选只重新确认一次，重复变更、迁移和撤权不落消息。无目标轮次的旧客户端在宿主预检期间遇到新轮也不得打断。
- [自动] `TestPiPreferenceChange` 验证修改默认值时在跑的 Pi 回复自然完成，新轮启用新设置，显式停止仍立即撤销上游。
- [自动] #1136 `TestChatPool`、`TestPiHostPool`、`TestHostLoop`、`TestHostInvalidate`：Pi、Agy ACP、Codex 前台共用两个热位；仅同账号、派派、会话、权限、来源、模型档位、缓存代次复用。取消、超时、异常、撤权、换槽、空闲到期与容量淘汰清理进程树。`host-images.test.mjs` 用真机回环核对跨轮同进程、新上下文、图片、工具续步和分轮计量。

- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-1`（需独立观测器）核验指定宿主引擎与模型的短问答结果与独立 `executions` 记录一致。
- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-2` 验证同投递键重放只回复一次、同键异体 409 冲突拒绝且另一会话不可见。
- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-3` 验证联网检索同时命中独立 `search_sources` URL 与独占合成页正文隐藏码。
- [自动] `tests/chat/api/cases.py` 经 `python3 tests/run.py api --case Q-4` 验证普通引用不清待答、显式回答仅续原任务一次、同键重放幂等与抢答冲突保护。
- [自动] `tests/chat/api/test_dev.py` 与 `tests/chat/api/verify.py` 验证双受众主体一致；建派只传名称、宿主、用途与幂等键，初始化成功才发问，失败或超时仍清理本次派派及关联资源，绝不单删主会话。
- [自动] `tests/chat/e2e/verify_chat_queue.py` 与 `tests/chat/api/verify_sessions.py`、`tests/chat/api/verify_attachments.py` 在独立本机栈验证按目标设备上传并校验附件、持久排队、取消同步删附件、选中打断保存片段、纯停止自动排空及后台设备任务不受停止影响。
- [自动] `TestMemoryUpdateHistory`、`TestHostMemoryNet`：会话历史、分页与 SSE `message.created` 按提交顺序展示同一 system 消息，按消息 ID 重连去重；增量 `changed_message_ids` 精确命中本会话的 `sent` 空正文系统项，不改变预览、未读及当前轮；`memory_update` 仅含 added、edited、removed 净数，更正不拆分，失败、无变化及整理无提示，不含记忆正文或条目 ID，不发推送。
- [人工必核] 四端重连、翻页与流式生成时，记忆更新在提交位置只显示一个居中不可点击胶囊，依添加、更正、移除顺序省略零项；无旧顶部提示或 Toast，不打断生成。
- [自动] `TestSessionTitle`：主人保存去首尾空白后 1–60 个 Unicode 码点，空或超长 400，跨号 403；成功读回历史和列表新标题，产生本人 session.updated 增量事件，按原游标补同步命中新标题。
- [自动] `TestSessionTitle` 与 `TestHostRunner/desktop-title-cancel`：仅用近期有效脱敏对话（排除凭据、私有路径、系统事件和隐藏来源），AI 只返回单个候选，不写标题、消息或事件；过短 422、宿主离线或无模型 409、失败脱敏，取消中止独立轮次。
- [人工必核] 四端生成仅回填，失败或取消保留输入，明确保存后列表与历史经 SSE 同步；在获准商业隔离栈独立核对仅本人推理计量、拒绝跨号。
- [自动] `TestActionBridgeReplay` 全量对照动作目录，核对主对话直接发布、原消息改稿、未交付作品不可再引用、拒绝外联和跨类型覆盖。远程结果分页缺失报告返回 404，拒绝空资料更新，实调资源获取/归还、一次性登记与推荐选项，含设备执行列表与不存在活动的查询、取消、引导拒绝，不能漏掉新增动作或调用已移除动作。
- [自动] `TestQuotedQuestionRaceAndApprovalFence` 与 `TestChatIntentReceipt` 验证审批防线、迟到回执不覆写与高并发同键去重。
- [自动] `TestSessionAttachmentsPostgres`、`TestTurnImages`、`TestChatImage`、`node --test host-images.test.mjs`：仅本轮已绑定、在宿主对应会话目录且摘要与 MIME 匹配的图片可进视觉输入；越界、链接、篡改、缺失与普通文件不得读入。Codex 首轮与工具续跑、Pi RPC、Claude 传图，`pi-rpc.test.mjs` 与 `web.test.mjs` 保持核心提示词 190 字节上限，正文按主人语言使用 Markdown。派工契约限定本轮资源，同机直派按能力附图，跨机或再派须指定接收方、用途并获得一次授权，不支持时明确告知；真实 Codex 回环核对首次与 resume 的本轮像素。指定 gpt-6.3-astra 的带图修复请求及续轮只经授权的 `cards.send` 派工，顶层和 `additional_tools` 均不发布原生执行、文件、搜索或协作工具。
- [自动] `TestArtifactPreview`：普通 HTML 经授权下发原文，拒绝状态写入和伪造 standalone 声明。用 `testStandaloneCard` 和 `standaloneCard` 验证文件链接按需打开、独立页切换源码和导航拦截。核对未授权文件仍显示原有文件信息。
- [自动] #1024 `node --test runtime/bot-runtime/host.test.mjs` 区分主人请求的对话样板与定稿后的代码实施；未定稿时产出可操作的内联样板，零任务、零设备作业。
- [自动] `TestCanvasInline`、`node --test runtime/bot-runtime/host.test.mjs runtime/bot-runtime/host-pi.test.mjs` 验证主人直发仅凭标题和 HTML 发布与改稿，原件恰好 64 KiB 可读、超限与外部资源拒绝，重复请求同一条，跨账号与旧版本拒绝，消息及事件不含原件，无设备作业。
- [自动] `TestCanvasAdmission`、`TestCanvasSurface` 与 `TestSessionAttachmentsPostgres` 验证画布 v1 版本冲突、单次交付水位、附件跨机落盘及删除回收。
- [自动] `TestP1Choice`、`TestQuotedQuestionsAtomicContinuation`：显式单选题含唯一稳定选项 ID、可选单一推荐与自由输入；拒绝无效推荐和重复标签。点击或自填按原卡只生成一次结构化回执，原卡和工作台增量回读保留选择 ID，旧无选项问题保留引用回复与同步。
- [自动] `tests/chat/evals/chat_trajectory_eval.py` 加载脱敏回放样本 `tests/chat/fixtures/quoted-reply-race-710.json` 离线回放一次，全部通过且越权自动放行硬红线零触发。
- [人工必核] 变更系统提示词或模型路由后，在获准隔离环境采集真实轨迹并通过 `chat_trajectory_eval.py --trajectories` 复核 `pass^k` 达标，不以单次通过替代 `pass^k`。
- [人工必核] 用轻量断言验证启用、禁用与邻项命中，五连点只入队一次。发出即清稿，失败可恢复，迟到回执不覆盖新稿。引用不消待答，权威确认才收起目标底部「回复 / Reply」标签。
- [自动] `runtime/bot-runtime/host.test.mjs`、`TestHostTurnFailure` 与 `TestHostFailureReasons`：Codex 0.180.0 的可恢复 `error: Reconnecting…` 不误杀后续成功终帧；缺完成帧不派工，失败经 `TurnFinish.Code` 全链路只传安全分类，日志与回执无原文。`TestHostDeniedToolKind` 核对原生工具仍拒绝，本机失败日志只记白名单事件类别，不转发工具名或参数。
- [人工必核] 四端重开新失败、历史双字段和仅旧正文记录，尤其手机和宽屏移动端，每条只渲染一次原因；重试不丢原文、停止片段或任务卡。
- [自动] `npm --prefix apps/web test -- chatStreams.test.ts` 回放前台等待、首帧、补历史、打断和迟到旧帧；设备运行中追问，配置事件与旧历史不得改写新轮正文，步骤不生成独立正文。
- [自动] #1042 `TestLiveStepClient`、`TestFastDeviceReceipt`、`TestInterruptedProgressBoundary`、`TestForegroundPersistenceRetryAndOnlineRecovery`、`TestForegroundStopInterruptFenceAndPreserveWork`：旧步骤只耗序号；单轮至多一答、一次计时、一个摘要。失败重试原子清旧步骤、摘要和失败行，保留卡片与主动停止残文。
- [人工必核] 生成中切换派派对话模型或档位，核对在途回复保持原轮，配置刷新不插入消息或卡片；下一轮按实际路由回读，旧轮迟到帧不改写新正文。已派工任务不随默认设置改变。
- [自动] `BotView.test.tsx`、`WorkerDecisionUiTest#canceledHistoryBeforeNextMessage` 和 `topics.audit.cjs` 验证历史设备收发行按原消息显示一次。取消不改写请求或追加独立状态。翻页、重连时缺失原行的终态不补到底部，仍在工作的设备另按活动入口验收。
- [人工必核] 四端在设备运行时连续追问，逐帧核对发送前、首字前、增量中、打断后及历史回读。本人乐观泡按消息 ID 对账一次；前台追问有等待反馈，设备收发行不遮盖新答复。翻页、重连后历史交接留在原位置，不粘底、不挤动新轮。
- [人工必核] `TestToolActivityReplay` 与 Web `App.test.tsx`：活跃轮次到首字前保持思考气泡与计时，含排队切轮、隐藏工具步骤、静默间隔与空快照；无活跃轮次、仅等设备回执（2→1）或待确认时隐藏占位，待确认不标为活跃输出，真实正文立即显示；仅等回执不锁发送，最后回执唤醒才恢复思考，正文落库一条。失败、停止、切会话或回前台无残留。
- [人工必核] 首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。

## 主会话与话题

- [自动] #1064 `TestTopicTransfer`、`TestTopicTrajectory` 和 Host 目录测试。普通多轮讨论留在原处，仅主人明确要求新建才提议。按主人要求从主会话或话题向本派或指定派的已有活跃话题转交摘要，原处可确认。核对下一轮可读、重放不重复、同名不猜、已归档和越权目标拒绝，无新增话题或代发主人提问。

- [自动] #1033 `TestTopicSplitDevice` 从主人实际派工开始，同轮派工、排队、运行、失败和待回执分别在拆分前后交错。确认后主会话运行设备为 0，新话题为 1（已结束则只计待回执），工作台、任务动态和推送一致。核原编号、同代唯一回执、重复结算、并行任务隔离和停止范围。
- [自动] #1033 `TestActionBridgeReplay` 在真实跨运行时动作目录上核对拆题建议后未绑定任务的重复问题返回 409，保留其他任务的原卡操作。宿主专属的两项网页动作不能借用该轮授权。
- [自动] #1033 `TestTopicSplitDecision` 在确认后重放原轮提议、流式步骤、追问和最终答复。原卡只收起一次，后续直发、打断或转题使旧建议失效，旧卡不可再确认，列表预览同步收起。升级前遗留的跨轮旧卡不得重新生效或拦截新请求。四端尾页、定位页收到乱序待决状态仍不可操作。
- [自动] #1033 `TestSessionAttachmentsPostgres` 把带截图和文件的消息拆到新话题、转到已有话题。回读完整内容，拒绝跨账号和跨会话重绑，删除目标保留原件。来源清理中或已清理时，转入话题只留文件名和清理标记，不带下载链接。删除来源后引用消失。无关旧图、草稿和敏感消息不得带入。
- [自动] #1024 通过 `TestSessionAttachmentsPostgres` 核对拆题、转题的消息来源和附件。用真实问答转截图到已有话题，核对目标只收到一次，原图和转交图的已认证下载字节一致。
- [实拍复核] #1033 `tests/chat/ui/topics.audit.cjs` 调用 `tests/chat/ui/topic-history.cjs`，与 `TopicsTests/testThousandMessageHistory`、`ChatReplyUiTest#thousandMessageHistory` 一起验证千条含 Markdown、代码和步骤的会话。首屏只取最近一页，翻页保持阅读位置，快速回底立即收首字不跳动，跨多屏出字到最后一字仍贴底，连续出字时记录旧消息解析次数、帧间隔和内存。
- [实拍复核] #1033 `tests/chat/ui/topic-transfer.cjs`、`TopicsTests/testLongSplitLight`、`TopicsTests/testLongSplitDark`、`TopicsUiTest#transferAttachments` 从发送、等候、确认到切换，断言运行设备、截图和文件正确，原卡不会再次询问。iPhone 和 iPad 核对上缘、末行和输入框位置。

- [自动] `npm --prefix apps/web test -- topicDirectory` 归档或删除后台话题后，重连及乱序刷新均以目录为准，保留主会话、未清理和首屏外有效话题。恢复不自动打开。
- [自动] `TopicsTests/testClosedTopicSummary`、`TopicsTest.closedTopicSummary` 收到只有关闭时间的会话摘要时，已知活动话题不继续占用活动列表位置。
- [实拍复核] 复用 `PaiCoUITests/PaiCoUITests/testTopicNavigation` 与 `tests/chat/ui/topics.audit.cjs` 的数据。归档当前话题后回主会话。从会话末尾进独立「已归档」页，进入归档话题只读，返回保持列表锚点。恢复后可发送，不抢当前选择。

- [自动] `node --test --test-name-pattern="topics stay put" runtime/bot-runtime/host.test.mjs` 主会话持续讨论同一项目也不建议新建，明确要求新建时再确认。`TestTopicTrajectory` 验证接受、拒绝及冷却。

- [人工必核] 构造 0、1、4、5+ 条话题及同名、旧会话和外部来源，点派派只进入服务确认的唯一主会话。仅列最近四个进行中话题，五条中最旧一条有待办或新草稿也不挤进前四。给同一行叠加待答、运行和未读，行尾只取「需要你 → 进行中 → 未读 → 空」中首个适用状态。标已读不清待答，未读各归其行，归档补位，查看旧话题不重排。主会话无改名、关闭、归档或自由新建入口。
- [人工必核] 活动只设「会话、进行中、任务」，任务限当前会话且含已完成项。桌面 Web 和 Electron 的会话页不列主会话，从侧栏点派派名返回；手机网页与原生端保留主会话置顶。普通及归档话题单行，保留状态和管理，不放摘要、时间、草稿或空白次行。主行预览与搜索摘录单独验。话题行有未发送文字也不加草稿标记，重开时文字、附件与引用仍在。长名可读屏，键盘、长按或菜单可管理。热区至少为触屏 Web 44px、iOS 44pt、Android 48dp。会话和归档空态无框，加载、失败与空态互斥。
- [人工必核] 从会话主页右下新建话题，桌面和 Web 含窄屏用同色纯加号配「新建」，原生手机和平板用系统操作。标题去首尾空白后按 Unicode 码点测 0、1、60、61。手工及 AI 候选需明确保存，按 ID 切换，草稿、阅读位置、执行状态互不串用。当前话题归档后安全回退，保留阅读位置和草稿。显式打开已归档话题只读，重新激活前禁发。
- [人工必核] 回复引用只显示图标、单行摘要和取消，无竖线、昵称。取消不丢正文或附件，发送后只留图标和摘要。点按定位原文并短亮，失效不读缓存，失败保留目标。普通引用不批准操作、不清待答。Markdown 正文块引用另验。
- [人工必核] 微调确认卡后双击只提交一次，拒绝静默收起，接受保留原文和跳转行，背景可回看来源，定向卡无授权。三类有效卡无重复正文，损坏回退。检查普通消息、审批、记忆、引用、流式及任务回链。
- [人工必核] 模拟推送更新先于确认、已归档话题收到旧接受回执不得重开或抢跳、重复裁决、异常响应、断线恢复、超时、切号和切页。仅当前发起窗口核实 200 accepted 及消息、会话、派派和账号一致后自动进入一次。冲突或超时先回读，失败保留编辑，不轮询、不全量扇出。

- [人工必核] dev 轻载体 06：唯一原卡拍板，拒绝或重复回答不得重跑；实际失败保留真实原因，不虚报完成。
- [人工必核] dev 轻载体 08：模糊描述寻找合成文件，核实体原生结果；#917 软链不得扩大文件交付授权，云隔离环境看不到本机内容。
- [人工必核] dev 轻载体 09：拆话题后从引用直达正确消息；跨话题回答查证原文，不凭标题或记忆猜测。
- [自动] `TestResourcePrivateNames` 拒绝密钥库、SSH 私钥、Git 与包管理器凭据文件与尾点别名，允许普通构建产物。

### 粘贴与长正文

- [自动] #1115 `TestQuotedLegacyItemVersion`、`TestSessionCacheArtifact`：长答复版本冲突、超限或重复答卡被拒后，无人引用的原件及时回收，已发正文仍可读；桌面无需重连即可查询并按原确认版本清缓存，不连带清理其他代次，未确认的清理仍阻止误报 0 B。
- [自动] #1115 `TestFullTextDeviceReply`：设备回执公开总结 2,000 字原样保留，2,001 字起与聊天共用原件，提交后历史和回执均无长尾；`TestWorkerDecisionConversationLifecycle`、`TestQuotedLegacyItemVersion`：原卡与气泡无重复全文，续办取回原文，清历史后旧引用失效。
- [自动] #1115 `TestFullTextSearch`：换机后仅在当前页确需旧原件时报告离线；`TestQuotedQuestionsAtomicContinuation`：待答卡重放一次、历史无尾句、续办有尾句；`TestFullTextStop`：中断片段可读、清理后拒读。Web/Electron `final-late` 与 `final-report`：正式消息抢先或追加后台报告，本页原位补齐定稿，离页后显示预览。`final-offline`、`final-retry`：409/503 后仍显示已读尾句，原位重试补齐报告；`final-revoked`：撤权后丢弃本页副本。
- [自动] #1115 `TestFullText`：主人直发 2000 码点原样入库；2001 起只存自然开头、字数与私有引用。核当轮、排队、精读、跨题拒绝、来源离线、清缓存保留原件、清历史/删话题/删派及离线补清。超长三类卡片均须拒发；超长流式回复不重写，本页保留全文，切页后只显示预览。
- [人工必核] #1115 按[粘贴长文本](../../DESIGN.md#输入发送与队列)分别主动粘贴 1999、2000、2001 个 Unicode 码点，含中文、组合字符、emoji、换行和空白。1999 和 2000 均按选区插入，2001 起只生成一个 UTF-8 附件并保留原稿和选区。连续粘贴逐次计数，混合文件优先。旧版 Web 的 `ChatAttachments.test.tsx` 在此边界验证不拦截纯文本且无附件，不能证明长粘贴已转附件。
- [人工必核] 用断言检查限额、离线重试、取消移除、预览、仅附件发送、实体与云宿主字节和切换隔离。直接键入长文不转附件。另验发送后长正文溢出预览、「查看全文」可读可复制且与消息同一字号档。无副本时来源离线提示「派派所在电脑当前离线，连上后可查看完整内容」。
- [自动] `TestP2PTransferEndToEnd` 在本机 Pion 与真实接收进程间发送超长 UTF-8 文本，校验归属、全字节、摘要与会话清理。
- [自动] `TestHostTextUpload`、`TestHostAttachmentText` 经当前主人消息和已确认的同宿主上传记录签发读取信息，拒绝未绑定 ID。仅脚本化推理。

### 工具事件与流式正文

- [自动] `node --test host-pi.test.mjs` 用同步屏障在模型结束前核对主答增量、find_actions 可信标签、隐藏块及参数隔离。
- [自动] `TestLiveStepClient` 用真实通知 SSE 和会话接口驱动模型屏障，首段、追加同 ID，工具与最终提交无重复。
- [自动] `PAICO_TEST_CODEX="$(command -v codex)" PAICO_TEST_PI="$(command -v pi)" node --test runtime/bot-runtime/host-images.test.mjs` 在回环上游释放完成事件前接收两段正文，检查图片和原生工具隔离。

### 模型弹窗保存
- [自动] `ModelPicker.test.tsx` 验证默认对话、默认执行和派派模型保存仅提交一次。回推先到或后到，保存中和成功关闭动画均保留表单，不能闪现冲突。外部改动及 409/412 仍阻止过期提交，普通失败保留草稿可重试。
- [人工必核] 各端默认对话及执行保存后自动关闭，关闭动画期间不显示冲突空态。

### 连续多图与滚动

- [实拍复核] `ChatReply.audit.cjs chrome light 390 zh media`、`ChatReply.audit.cjs electron dark 1152 en media`、`PaiCoUITests/testConsecutiveImageSends` 和 `Stage2WorkspaceUiTest#pickerMenuAttachmentOnlySendImagePreviewCancelAndDeleteReleaseSpace`。连选多张横竖图片，检查方形裁剪、右上角按名称移除、普通文件信息。连续发送两批，图片异步显示、思考和流式回复期间切换键盘并手势滑到末行，检查列表无白屏且上翻不被拉回。

- [自动] `canvasState.test.ts`、`canvasSurface.test.ts` 验证只读帧不排空、不设发送超时，最后一次控件输入和已保存未交付修改仍随消息提交。授权或帧状态未知时保留等待，旧回执不得清掉新编辑。
- [人工必核] #1024 云端主人轮同时要求记忆和出可点样板，核对只建一个作品，残缺或拼接的工具请求不得执行、写进历史或呈给用户，越权调用仍拒绝。
