# 会话对话、排队打断、引用待答、附件与画布 · Android

按[共通清单](../checklist.md)定点选测。聊天顶部有横排话题标签时才回放旧标签用例。旧入口不作为定稿判据。按需取图，所取每张都目检。渐隐和模糊仅人工滚动体验，触控、读屏、滚动位置和帧耗时独立核验。

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

- [自动] #1178 `AndroidTypographyTest`、`ChatReplyUiTest#messageTextScale` 核对双方正文均为 16 sp，本人行高 24 sp，回复、列表和全文行高 26 sp。系统字号和消息档各生效一次，时间与输入不跟消息档变化。`ChatReplyUiTest#attachmentRemovalTargets` 核对附件移除热区各占 48×48 dp，点边缘只移除目标。
- [自动] #1178 `ChatReplyUiTest#attachmentRemovalCorners` 从移除按钮横滑，附件顺序和数量不变。实点图片和文件移除区相对坐标 (47,1)、(43,5) dp 及对照点 (39,9) dp，逐次核对仅目标被移除。
- [自动] #1084 `MarkdownSummaryTest` 核对设备原话与整理反馈同屏时来源不同，展开只引用各自正文，不混入设备执行成败。

- [自动] #1092c `MessageResourcesTest` 验证已授权消息的图片分组、图注和时间图表。`replyTimelineAndImageGroups` 仅从这条已发送回复取图并核对版本，覆盖越界、缺图、伪造片段、正文隔开两图。`CanvasWindowUiTest.replyTimeline` 用本地 Core 的两组不同回复核对播放、拖动读数、表格、跳时、全屏共用时刻、图组缩放及下载，全屏实拍须见作品像素，返回保留位置。其他链接、正文代码、撤权、重绘及切号不带来新读取权。 图表上横拖读数，竖滑滚动消息且不改时刻。交互暂不可用但仍有原件读取权限时，明确标出静态预览，保留下载和返回，脚本不执行。

原生工程位于 `apps/mobile/android/`，须分别核验手机竖屏/横屏与平板形态。

- [实拍复核] #1029 `ChatReplyUiTest#messageReaderLight`、`#messageReaderDark` 在手机、135% 字号窄屏和平板检查 8/9 行边界、失败气泡附件及重试、选字时直接复制全文、选字菜单退出、隔离剪贴板原文和提示。全屏表格与阅读页逐层返回，检查原气泡位置与热区。
- [自动] #1042 `ApprovalContractTest.paiProposalNeverResubmitsProfile`：仅待决创建卡进入「需要你」，结算后移除；预览和确认只提交原卡引用、版本与决定。
- [自动] #1032 `SyncDeltaTest.toolSteps*` 回放同轮连续三次工具调用。系统事件只触发会话增量，不额外请求任务列表。原地更新同一条内部步骤记录，重复、旧版本、异常字段和跨会话数据不串入，旧版历史遇到排队追问时保持原轮顺序。步骤不结束前台轮，不再显示思考三点，派发设备后头像回到静止。千条历史沿用旧消息对象。
- [实拍复核] #1032 `ChatReplyUiTest#toolStepsLight`、`#toolStepsDark` 逐图检查运行和结束后均无工具步骤行或进度卡，收发单行与最终正文独立，深浅色、宽窄屏下无重复、遮挡或参数。排除预览中同一派派在其他会话的待回执协作，验证单独派工后头像挂机。`PaiMotionTest.targetCollaborationCanPrecedeItsSessionButCannotCrossAccounts` 单独验证仍在协作时保持干活态。
- [实拍复核] #1020 `ChatReplyUiTest#markdownReplyLight` 和 `#markdownReplyDark` 使用[共用长回复](../../fixtures/chat/markdown/reply.md)。核对手机和平板回复正文 16/26 sp、小标题不低于正文，窄屏和大字下逐图检查用户气泡与回复的区别、标题和嵌套列表、路径换行、引用、代码及数字列，核对隔离剪贴板和表格横滑、放大、关闭、展开再收起。
- [实拍复核] #1094d `ChatReplyUiTest#timestampsLight` 与 `#timestampsDark` 先点用户消息回复，取消后点派派回复，检查时间、复制和引用各自可触达，引用发送后能回到原处。
- [自动] #1020 `ChatReplyUiTest#markdownFirstHeading` 检查首个二级标题无额外顶距、免线、长表头单行，粗体和行内代码百分数右对齐且无多余空行。`#markdownStream` 手机、平板都先验证已离开末尾，逐帧追加代码和表格，记录帧间隔和内容高度，断言上翻后和流式结束时阅读位置不变、末段不重不漏。`SyncDeltaTest.streamParser*` 逐字对照完整解析，核对已闭合块复用、改写重置、列表续写、围栏和跨段引用，`AuditClosureTest.tableCopyIncludesAllFoldedRows` 核对数字判定和完整表格。
- [实拍复核] `ChatReplyUiTest#publicSteps` 逐图检查第一、第二步各有独立正文，无思考三点、内部参数或遮挡。终答到达后检查没有重复气泡。
- [自动] `SyncDeltaTest.deviceWork` 主人轮出现工具摘要后停止等待动画，仍可打断，正式终答单独显示。

- [自动] `LocalChatTurnsTest.exactAdmissionAndLegacyPaging` 与 `SyncDeltaTest.deviceWork` 验证原会话原键对账、分页互斥及思考占位边界。
- [自动] `ModelPickerTest#fastIcon` 与 `SessionTabsTest.fourRingStatesUseCorrectPrioritySweepAndThemeColors` 验证速度档位闪电标与浅深主题状态环色值。
- [自动] `MessageResourcePreviewTest` 在临时快照核对文件原始字节、取消和旧版本冲突。`CanvasGatewayTest` 在独立网关回读交互画布和静态快照，核对可用控件与只读边界。
- [实拍复核] `ChatReplyUiTest#pendingLight`、`ChatReplyUiTest#pendingDark`、`ChatReplyUiTest#failureLight`、`ChatReplyUiTest#deviceLight` 与 `ChatReplyUiTest#repeatMessageCopy` 用断言核对五击防重、待答消退、单条失败原因与连续复制提示，按需查看提示排版。
- [实拍复核] `UnusedSessionUiTest#optimisticSendFailureRetryAndTargetedRefresh`、`ReferenceReceiptUiTest#executionCardActions` 与 `RunningBookmarkUiTest#rotatePhoneSheet` 核对失败重发、展开设备收发行可见双方与模型档位、手机横屏的进行中面板。
- [实拍复核] `MessageResourceUiTest` 单选 `retryMove` / `switchVersion` 并联调 `fixtureDownload` / `fixtureCancel`，核对保存长度与原卡更新。
- [人工必核] 在 20 会话、每会话 80 条混合消息的隔离样本下切换会话与连续输入，确认列表预览实时更新、不重排会话且无明显卡顿。
- [实拍复核] `SessionTabsUiTest#foldInspectorRoundTrip` 在 1280×800dp 依次模拟外屏、内屏和窄窗。详情打开时往返，逐图核对右栏、居中对话框与底部面板互换、二级编辑返回、会话选择及独立归档页返回位置、阅读位置、草稿和原生返回层级，连接器只加载一次。外屏已返回列表时展开再合拢仍停在列表。用 `#widthAndTextScale` 核对 510、613、614、669、834、1000、1099、1100、1210 dp 与大字切换，正文和选中话题不被列表遮挡。用 `#inspectorInteraction` 检查右栏开合、左列表收放、话题切换、系统返回和再次变宽不反弹。用 `#tabletResizeKeepsConversationAndDraft`、`#rotateOpenChat` 逐图核对横竖屏、分隔铰链、键盘焦点与输入区不越界，软键盘展开后左轨可滚到底且账号按钮完整可见。
- [人工必核] 用真实折叠机在编辑草稿、浏览历史和展开信息时折叠并展开，检查系统姿态上报、内外屏交接、手势导航和键盘，外屏与同尺寸手机布局一致，返回会话不重发请求。

## 会话标题

- [实拍复核] 用 `SessionTitleUiTest#darkEnglish` 和 `MemoryUpdateUiTest#conversationPills` 在 360 dp / 1.3 倍与 320 dp / 2 倍英文大字下复核 Feishu 来源可见，派派名可读屏识别，顶栏仅保留返回和详情，编辑标题从会话行菜单进入。
- [自动] 在 Android 工程运行 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.SessionTitleTest`，核对首尾去空白、换行、组合表情按码点计数、1/60/61 边界、未改动禁保存、未创建和删除中的会话无入口。重生成后可撤销，取消、手改、关闭时回环服务读到断开，迟到结果和身份变化不能回填。生成只发空对象，保存只发标题，两者不重放，错误保留输入。
- [实拍复核] 用 [隔离包](../../../apps/mobile/android/README.md#定向截图) 分别运行 `SessionTitleUiTest#lightChinese`、`SessionTitleUiTest#darkEnglish`，以可见快捷会话和另一条待处理会话为样本，手机和平板逐张核对列表长按不跳转、原生顶栏、单行输入、计数与键盘无遮挡，生成时橙环和取消清晰，候选可微调，冲突保留输入和最新标题，保存后仍在原会话。
- [人工必核] 以隔离账号从列表长按、活动内的会话行菜单编辑，检查 TalkBack 动作和播报、窄屏大字和中文输入法选词。另端改名后核对同步原位刷新，显式覆盖前不写入；删除、撤权或换账号后旧请求不可写回。比较消息、未读、滚动、草稿、选中项及顺序均不变。

## 会话整理与记忆更新

- [自动] `MemoryUpdateTest` 回放主会话和话题的工作台、增量和重叠分页。只认显式 system、sent、context_compaction.summarized_messages 为正整数的消息；缺失、空、错型、零、负数、小数、字符串、布尔、未知字段、其他角色或状态、旧正文均不触发。无状态的 message.created 只触发回读，乱序与重连按消息 ID 去重，同数不同 ID 独立，同刻按 ID 排序，先到的空坏行不遮住同 ID 的有效整理消息。旧引擎切换保留原数据，有效记忆提示优先。切号切会话不串数据，不改预览、未读、思考计时、活跃轮和流式回复。
- [实拍复核] 隔离包 `MemoryUpdateUiTest#conversationPills` 在窄屏与宽屏、深浅色中英文和大字下逐图核对「已整理较早对话上下文」或「Earlier context summarized」与记忆胶囊同屏、柔灰居中，无数字、头像、时间、操作、动画、进度、Toast 或遮挡。`MemoryUpdateUiTest#contextPosition` 检查长历史在底部与中途插入后阅读位置、焦点和草稿稳定。
- [自动] `(cd apps/mobile/android && ./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.MemoryUpdateTest)` 验证空正文系统消息按添加、更正、移除顺序显示净数量，省零，三类汇总；拒绝异常、无变化、失败、旧保存事件和串会话数据。重复、乱序、分页、切号和重连回读均不重复、不改变预览或未读，不结束流式回复。同一时刻有记忆消息时整组按消息 ID 排序，其余同刻保持原序。空系统消息不留横线，单独插入记忆消息不触发滚底。
- [实拍复核] 独立测试包在手机和宽屏分栏运行 `MemoryUpdateUiTest#conversationPills`，逐张核对浅深色、中英和大字下胶囊相对聊天列居中、窄列自动汇总及换行、读屏保留明细，切会话后无残留，流式正文完整，无操作入口、顶部提示或 Toast。
- [自动] `HostVectorsTest.authenticatedEventsAndLiveReads` 回放共享协议样本，核对设备、派派、账号和流式消息的必需事件，允许扩展，旧记忆保存事件如仍存在须被丢弃且不推进游标，其他事件仍须首次接收、重复拒绝，记忆只从派派资料读取最后更新时间。

## 正文文件的异地预览与下载

- [人工必核] 深浅主题逐张核对 Markdown、图片、视频拖动、PDF 和代码全屏预览、超长日志截断提示及普通 HTML 静态隔离与 SVG 源码展示。不支持类型只给说明和下载，异地下载与原件一致。手机与平板核对系统返回、保存选择器与切后台恢复，不提供桌面定位。

## 作品画布

- [自动] `CanvasContractTest.standaloneChecksOriginalBytes` 核验内联 HTML 授权后的字节数和摘要，超限或替换不得执行。
- [实拍复核] `MessageResourceUiTest#markdownImage` 核对聊天内嵌位图、全屏和返回；`fileReaders` 展开键盘后长文件名中心不得被话题遮住，直接点开 Markdown、源码、PDF。`RunningBookmarkUiTest` 长草稿退回短草稿后点历史空白，收键盘不丢内容。
- [实拍复核] `MessageResourceUiTest#standaloneCard`，深浅色、宽窄屏核对文件链接按需打开独立预览，源码只读，切回预览不退页，外联被拦截。

- [自动] `CanvasContractTest`、`CanvasStateTest`：原生受控沙箱渲染拒绝越界交互，冻结快照仅匹配回执可确认。
- [实拍复核] `CanvasWindowUiTest`、`CanvasCoreUiTest`：逐张核对原卡、全屏预览及返回，按钮与整数滑杆不遮挡，旋转或重试不丢选择。
- [自动] `CanvasCoreUiTest` 的 `save`、`retry`、`deliver`：隔离 Core 核 PUT 保存、随下条消息自动携带 `canvas_states` 与匹配 ACK。

## 主会话与话题

- [实拍复核] `TopicsUiTest#navigation` 按需抽查手机聊天页。右上横向三点无内圈，读屏保留详情名称，点按直接进派派详情，返回仍选中原话题。按[共通用例](../checklist.md#主会话与话题)从空闲头像开会话，忙时头像和胶囊都开进行中。主会话置顶，长标题单行，管理可长按或用 TalkBack 操作，热区至少 48 dp。检查轻引用定位与取消，关面板再开保留草稿。
- [自动] 仅旧版横排标签回放。`TopicsTest` 验证仅首次预置最近四条、同名与第五条按编号独立打开、主会话固定、关闭当前回最近访问、全关后刷新不重开、移除会话清理。独立状态槽优先需要你，再显示进行中，最后显示未读。
- [实拍复核] 隔离包 `TopicsUiTest#navigation` 按影响抽样中英、深浅、大字或折叠屏，检查头像与灰色 # 分层、标题左齐、单行选中、绿色未读点、芒果橙环和柔红需要你。主行和话题不加草稿标记。状态只取需要你、进行中、未读、空中的第一项。普通话题与归档均无次行，检查草稿与阅读位置、通知入口和系统返回。
- [自动] #1202 `SyncDeltaTest.singleConversationStatus` 覆盖主会话、普通话题和归档行，待办、运行、未读、空仅取首项，读后重连不恢复旧未读。手机、平板及折叠布局共用状态位，`SessionTabsUiTest` 验证运行环无绿点且 TalkBack 仅读进行中，保留标读入口。
- [自动] `TopicsTest.archivedActivityRows` 验证归档列表仅含本账号、本派的已归档话题，选中的页外归档只补一次。用 `TopicsUiTest#navigation`、`#mainAndTopics` 核对手机标题「活动」、会话主页右下新建，侧栏、会话及归档行无摘要和时间。末尾「已归档」打开同名独立页，隐藏一级标签和新建。返回保留分页位置，菜单恢复成功回会话列表，失败留在归档页。用 `SessionCacheUiTest#light` 核对聊天记录管理页的归档长标题与状态同排。
- [人工必核] 用 0/1/4/5+ 话题从主行、搜索、通知、拆分、活动进入并切回。关闭活动不改变选中、草稿、未读、流式或任务。查看旧话题不重排，归档或删除当前话题回主会话，侧栏补位，归档会话只读，切号或删派无残留。按影响选折叠模拟或真机核查滑动不误触、系统返回、键盘与分栏。
- [实拍复核] `TopicsUiTest` 核对手机与平板会话列表，结构化背景卡显示摘要，兼容正文不泄露，深浅色系统状态栏图标均清晰可辨。
- [自动] `TopicsTest` 覆盖话题分页、归档、Unicode 码点、乱序消息和过期回执，`MemberConnectorsUiTest#webhookUsesMainWithoutChangingExistingMode` 验证编辑连接器不重写旧会话模式。

## 文件引用与全屏预览

- [实拍复核] #1084 `MessageResourceUiTest#replyLinksAndRaster`、`#standaloneReply` 从正文链接或正文位图进入全屏页，核对手势放大、授权交互、撤权和下载。`CanvasWindowUiTest#rotateFullscreen` 在隔离本机服务上检查深浅色、横竖屏、返回后草稿与历史控件状态不变。

- [自动] 在 Android 工程运行 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.FilePreviewTest --tests com.paico.mobile.MessageResourcesTest`。回环服务核对旧卡授权补读、只信服务端支持类型，禁止跳转、凭据入 URL 和无预览参数的误读。文本最多 1 MiB，大小或响应头任一指示截断即提示，UTF-8 尾部不乱码。HTML、XML、SVG 的扩展名或 MIME 任一命中时，五类已授权类型均只按源码读取，完整 HTML 可用静态隔离预览，none、缺失及未知不自行开启，混合旧卡不可给已明确拒绝项追加预览；Markdown 禁止打开链接和加载图片。视频、PDF 只接受准确的有界 206 分片，跳读不补齐中间内容，416、撤权、超限、错误类型和迟到响应不能继续读取，关闭可取消请求。
- [实拍复核] 独立包按 [定向截图](../../../apps/mobile/android/README.md#定向截图) 运行 `MessageResourceUiTest#fileReaders`、`#fileFailures`、`#fullscreenRoundTrip`、`#videoRanges`，用回环服务与自产静音视频。手机小屏大字和宽屏分栏的中英、深浅色逐张检查长文件名保留扩展名、大小和来源清晰、操作可完整触达，无定位按钮，未知类型或 none 只下载。五类全屏打开和退出后保留聊天位置、焦点与草稿，核对标题列表代码、只读源码、截断提示、图片缩放、PDF 翻页放大后仍能辨认页号、视频播放暂停并拖动后新画面与时间一致。加载、失败、离线及撤权状态清晰，关闭、切号、切会话、归档话题、换文件、切后台、删除来源设备、收回所属权或文件夹后旧内容和播放及时消失，快速恢复到前台不得闪回，再进入重新鉴权。

## 首段回复前的思考时长

- [自动] `SyncDeltaTest.thinkingTime` 用单调时钟回放，核对只有实时开始事件能起计，排队、空快照和陌生轮不补计；2999/3000 毫秒、整分、跨分钟和小时中英文正确。重复事件、切会话、断线或后台暂停与同轮同序空前缀和工作台双重确认后恢复不重置或串轮，跳序、待确认或授权、设备执行、首字、失败、停止和完成清除计时。
- [实拍复核] [隔离包](../../../apps/mobile/android/README.md#定向截图) 运行 `ThinkingTimeUiTest#waitingForReply`，在手机、平板、折叠外屏和带分隔铰链的内屏（`viewport=fold-wide`，860×680 dp）逐图核对合成对话浅深色、中英文与大字长名称。满三秒前只有三点，随后浅灰时长和三点可见，无重复头像姓名或多余空位，滚动位置不变，首字后时长消失，读屏不逐秒播报。

## 模型品牌与速度

- [自动] `ModelPickerTest#modelBrand`、`#engineAndProviderBrands`、`#fastIcon` 核对厂商、引擎与有效模型分别按真实来源识别。Agy 下 GPT 显示 OpenAI，未知来源及自定义模型不猜品牌。仅已生效 fast 且能力未否认时显示闪电，其他值、缺失或不支持均不亮。
- [自动] `ModelPickerTest#hostSummary`、`#exactSourceAndIndependentLevels`、`HostSyncTest#effectiveModelIsReadOnlyAndMemoryNeverUsesPaiUpdateTime` 首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。
- [实拍复核] 隔离包 `HostFlowUiTest#concreteChatModel`、`ModelPickerUiTest#brandAndSpeed`、`#hostScope` 和 `#separateDefaultsAndResetDependentFields` 在手机、平板、折叠内外屏宽度检查中英浅深与长名大字。首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。
- [自动] `ModelPickerTest#effectiveWithoutCatalog` 和 `HostFlowUiTest#concreteChatModel` 验证目录为空、暂缺该行或未同步仍展示明确生效及继承的模型名、渠道名与档位，失效配置不冒充生效。无效目录不提供保存。
- [自动] `HostClientTest#modelWriteRequiresCurrentGrantAndMatchingResponse` 与 `ModelPickerTest#modelRoutes` 覆盖实体模型缺引擎、托管目录重复或携带引擎时拒绝保存。托管还需授权，不能靠目录授予写权限。

- [自动] `ModelPickerTest#readUsesHostCatalogAndNullOverrideIsExplicit` 核验仅声明 `priority` 的目录仍提供标准和快速，旧快速选择按 `fast` 读入。
- [人工必核] 历史快速配置配合只含旧快速别名的目录，核验显示快速、保存回读为 `fast`。切换模型默认标准，快速选中前后均能看到「快速模式会加快用量／额度消耗」。真实缺少能力时不能选择快速。

- [人工必核] 按[粘贴与长正文](../checklist.md#粘贴与长正文)分别验 2000 和 2001 码点、文件优先与键入长文。核对系统粘贴、输入法选区与返回后草稿。只在排版受影响时按需取图，所取每张均目检。

## 沉浸对话

- [自动] `JellySceneTest#photoAndLiveBellShareTheIdleFraming` 对照挂机伞盖网格与编辑器原照投影。覆盖预设、耳机转向后自动扩景和其他角度；不按饰品、键盘或触手的外接框缩放。`#bellStaysAtIdleScaleThroughMotion` 跨打盹、思考、工作与纯设备停绘复核主体。
- [自动] `HostFlowUiTest#chatIdentity` 用中英文切换模型可用性，顶栏不加提示或空行，保留读屏状态。`HostSyncTest#offlineAvatarRequiresConfirmedMatchingHost` 核对模型不可用不等于设备离线或撤销发送权限。
- [人工必核] 手机、分栏和折叠内屏的头像下无「模型不可用」热区；详情与模型选择提示、发送失败原因保留。切换减弱动态或省电回退，原照伞盖与正常挂机等大，拖动、活动入口、消息点击和阅读位置不变。
- [实拍复核] `ThinkingTimeUiTest#headerMotion` 使用开启动画的模拟器，以测试时钟推进到打盹、另一话题来信、工作接手，逐图核对三段透明动画与换话题保持同一播放控件，后台停止。再切换为服务端 `mascot:panda` 耳机 3D 照片，逐图核对静止、另一会话执行、操作电脑不同帧、切话题不重播及任务结束恢复静止。保留原颜色和饰品，旧标识静止和工作时都用对应的立体形象。
- [自动] `PaiMotionTest` 和 `JellyPhotoTest` 核对跨话题的协作、工具步骤和后台轮次优先于首字前思考，单独设备派发、运行和待批均保持空闲。已结束的消息流移除后，过期摘要不能重启思考。未载入的协作按两端派派与回执要求判断，已知会话冲突时不跨账号或派派。切换照片、旧预设与自定义体色时，伞盖和触手沿用同一着色规则。
- [实拍复核] `TopicsUiTest#navigation` 检查顶部头像和进行中胶囊，切换会话后草稿复原。正文、用户气泡与输入框两缘齐平，不留重复署名空位，浅深色均无彩色聚焦光圈。
- [人工必核] 空闲一分钟后仅播放一轮打盹，工作即时打断。切话题不从头播放，系统减少动画、退后台、离线时回到真实静态头像，回前台按最新状态展示。
- [实拍复核] `ThinkingTimeUiTest#waitingForReply` 与 `SessionTabsUiTest#rotateOpenChat` 使用同一派派的主会话和话题，检查计时、切换和旋转后主会话固定可达。`ThinkingTimeUiTest#headerMotion` 核对首字与设备派发后停止思考，各配色与饰品均播放三态，黑色触手无偏色，惊醒时帆尖完整。`ThinkingTimeUiTest#portraitSamples` 记录同帧六色四款组合、解码耗时与进程内存。深浅主题下检查滚动列表的上下缘。

- [实拍复核] `SessionTabsUiTest#workspaceThemeComposerStates` 对照同尺寸浅深色和聚焦状态，输入框只有中性细边，聚焦仅加深细边，框外不投影，位置、按键及键盘避让不变。连续测 1、4、5 行、自动折行和删除回缩，第五行起在框内滚动，保留内容及可见光标。

- [自动] `NotificationsTest`、`SyncDeltaTest` 验证未见旧轮、重连等待采样、后台设备与前台交错、按服务端位置排序、停止后不复活，`GlobalSearchTest` 验证按原消息 ID 定位，历史窗口与未读互不覆盖。
- [实拍复核] `ThinkingTimeUiTest#messageWindowKeepsLiveTail` 在真实列表来回跳转，历史前后各加载一页后回到最新，确认只发三次定位与翻页请求，原有最新消息仍在。
- [自动] `SyncDeltaTest#activitySnapshotOutranksALateWorker` 和 `SessionTabsUiTest#ringRowsAndViewportSpecificSessionTabs` 区分原会话活动与旧设备列表，检查主会话、最近话题、并行未读与运行、待确认、详情标读、深浅主题。固定标签仅适用旧版。外部来信不充当内部话题。

## 存储与缓存

- [自动] #1093 `SessionCacheTest`、`SessionCacheUiTest` 验证小图与轻量网页按账号和版本隔离、按容量及最近使用淘汰，退出、换号、撤权、断线补清不留旧副本。在途下载迟到不回填，清理前旧图滚入零正文请求，点按只取一次，之后新图滚入自动加载。
- [实拍复核] #1093 `SessionCacheUiTest#light`、`SessionCacheUiTest#dark` 核对本机设备详情的「存储与缓存」入口、派派信息直达话题清单、按派派与话题选择、两种清理范围、全端确认、老图占位与来源离线提示、全屏更多菜单下载，覆盖中英深浅色与宽窄屏。清理临时缓存使用主按钮，禁用态不可点击。旧图轻占位显示图片图标和重载文字。手机和平板分别检查旋转、返回、系统下载和本地受管目录，不能代删电脑文件。

## 排队与轻引用

- [自动] `ChatQueueTest` 回放 Alpha 长文和 Beta 草稿，204 后刷新失败只回填一次，保留组字，不跨账号、话题或历史。全文失败或截断不删，202、409、503 不回填。
- [实拍复核] 手机和平板按 `ChatQueueUiTest`、`ChatActivityUiTest`、`WorkerTasksUiTest` 检查插入箭头与附件同尺寸，单条直显，四条内滚，标题整行折叠带数量，协作来信只读。验证上传附件和本机文件计数、引用单行与取消、逐条更多、撤回后不发送、不复原原附件，思考与待答不被遮挡。
