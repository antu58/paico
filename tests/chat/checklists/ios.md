# 会话对话、排队打断、引用待答、附件与画布 · iOS / iPadOS

按[共通清单](../checklist.md)定点选测。聊天顶部有横排话题标签时才回放旧标签用例。旧入口不作为定稿判据。按需取图，所取每张都目检。渐隐和模糊仅人工滚动体验，触控、读屏、滚动位置和帧耗时独立核验。

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

- [自动] `PaiCoTests/testTaskMarkdownLink`、`testMessageTaskHeight` 及 `PaiCoUITests/testMessageTaskSheet`。在隔离对话点编号和带标题的任务链接。短详情随内容收高，长文向上展开后能滚到异常动态，更多、关闭始终可点。取消编辑仅退出编辑，关闭详情后原消息和草稿不变。
- [实拍复核] `PaiCoUITests/testMessageTaskSheet` 在 iPhone 窄屏和 iPad 分栏分别看浅色、深色大字。确认底部贴齐，长标题与负责人换行，键盘升降后末行可达。复核下拉、系统返回、全文页接力、连续点击、无权或失效链接及加载中切号。任务列表、搜索、交接卡和“进行中”仍沿用原导航，普通网页链接照旧。

- [自动] `PaiCoTests/testMessageBodyScale` 以同一行中英文比较本人气泡、窄宽回复和系统正文。Large 下四档依次为 15.3、17、19.55、22.1 pt，大字叠加特大只乘一次。输入和提示仅随系统正文。全文沿用回复样式，技能文档不改。
- [自动] `PaiCoTests/testMessageMarkdownScale` 以 XXXL 系统正文为参照，双方一级标题大于正文，次级标题保留半粗层级，本人行内代码跟随消息档。用 `testUserMessageBody` 校验八行、九行和服务端预截短的折叠边界。定点复查全文加载失败重试、末行、关闭后的阅读位置与设置预览。
- [人工必核] 软键盘删除单独复测。隔离预览打开无流式回复的空草稿，系统 XXXL，记录单行高度。输入 56 个 W，确认值完整、四行封顶且键盘可见，再连续退格到一个 W，核对文本、单行回缩、焦点和按钮间距。若 XCUITest 卡在等待空闲，直接手动退格并记录回缩结果，区分未派发按键和应用未响应，不以延长等待判通过。
- [自动] `PaiCoUITests/testDraftRemovalTargets` 用隔离草稿检查相邻移除键各至少 44×44 pt，互不重叠，点第二张边缘只移除第二张，不发送。定点手验横滑图片和长文件名、取消与提交分界、输入四行后滚动和删除回缩、约八行折至六行及全文返回位置。只抽查改动处，叠加窄窗大字，所拍逐张目检。

- [自动] #1084 `testReferenceReceipts` 确认设备和调度可分别展开。`testStandaloneCard` 核对授权网页初载时显示载入提示，首帧就绪或关闭后不遮挡。重试与报错切换需另看实拍。`testLoopbackTimeline` 验证全屏联动和绘制。实拍另看进入全屏的连续过渡。

- [自动] #1092c `MessageResourceTests/testReplyTimeline`、`testReplyRaster` 和 `testLoopbackTimeline` 验证已授权消息的图片分组、图注和时间图表。只在本条消息的资源清单取图，其他链接、正文代码、撤权、重绘及切号不带来新读取权。图表横拖更新读数，竖滑穿过图表正常滚动且不改变读数。全屏联动在首个和末尾时刻都要核对时间与实际画面，网页文字就绪但首帧仍白屏不能算通过。交互暂不可用但仍有原件读取权限时，明确标出静态预览，保留下载和返回，脚本不执行。

- [实拍复核] `PaiCoUITests/PaiCoUITests/testActivityControls` 与 `PaiCoTests/PaiCoTests/testLifecycleNativeScreensInBothAppearances` 覆盖 iPad 无当前话题时自动回到该派派的主会话，以及 iPhone 从列表进入话题，核对排队、并行、单机停止、部分保留和原卡答复，展开时原阅读位置不跳。

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，重点覆盖流正文隔离、长历史键盘交互与跨日刷新。

- [自动] #1029 `PaiCoTests/PaiCoTests/testUserMessageBody` 在气泡与原文共用同一字号设置时，用同一段超过 400 字的原文比对宽、窄布局与 XXXL 字号，并校验含换行、表格和表情的原文写入隔离剪贴板。
- [实拍复核] #1029 按影响在 iPhone 或 iPad 选用 `PaiCoUITests/PaiCoUITests/testMessageReaderLight`、`testMessageReaderDark`。核对本人长消息、附件、失败与重试、短消息、字数和中英文入口不截断，独立阅读页选择正文、复制、滚至表尾、退出并比对原气泡位置。
- [自动] #1032 `PaiCoTests/WorkspaceDeltaStreamTests/testToolStepUpdates` 用真实消息解码和会话增量回放。同一轮的三步更新同一条内部记录，设备收发单行和终答各留原位。步骤不结束回复、不重复显示思考，头像干活，派出设备即恢复。错会话、畸形步骤、旧版本、重复消息不能污染当前行。`testBodyOnlyDeltasDoNotPublishWorkspace` 核对千条历史含旧步骤时，连续出字只更新流式气泡。
- [实拍复核] #1032 独立包串行运行 `PaiCoTests/HostSetupTests/testToolStepStream` 与 `PaiCoUITests/PaiCoUITests/testToolStepsLight`、`testToolStepsDark`。在受影响的设备检查工具执行过程中无进度行、结束后无工具摘要、设备收发单行原位展开和末行贴底。检查顶部头像、点击区域和深浅主题，不能显示工具参数、隐藏字段或重复气泡。

- [自动] #1020 `PaiCoTests/PaiCoTests/testMarkdownReplyLayout` 检查列表缩进、分节间距、数字列与隔离剪贴板原文。`testMarkdownReplyCursorWidth` 检查默认字号和 XXXL 的满行、窄行正文与行内代码，流式光标不得改变排版。`PaiCoTests/HostSetupTests/testMarkdownReplyStream` 在真实会话连续追加[长回复](../../fixtures/chat/markdown/reply.md)，核对贴底、回看锚点、气泡更新次数、结束高度变化不超过 2pt 和正式消息替换后的位置。对比冷启动时最慢一片的序号和间隔，检查警示段和收尾时有无停顿。
- [实拍复核] #1020 `PaiCoUITests/PaiCoUITests/testMarkdownReplyLight`、`testMarkdownReplyDark` 与 `testMarkdownReplyLarge` 检查浅深色和 XXXL，用户短消息保留原样。滑动核对标题、路径、列表、引用、多行代码，点按复制代码、复制整表、全屏横滑、关闭、展开及收起。`testMarkdownReplyLongHeader` 核对首个二级标题免线、超长表头不折行。复核行内代码圆角、长按选中文字、流式正文与横滑到代码末尾时的光标。

- [实拍复核] `PaiCoTests/testPublicStepScreenshots` 逐图检查第一、第二步共用一行摘要，展开只见可信标签与状态，无过渡正文、重复计时、参数或遮挡。终答仅一条。
- [自动] `WorkspaceDeltaStreamTests/testDeviceWork` 主人轮出现工具摘要后停止等待动画，仍可打断，正式终答单独显示。

- [人工必核] iPhone、iPad 的输入框上方待答和队列显隐、键盘升降及流式追加后，跟随最新或滑到最底时末条正文与时间行完整露在浮层上方；浏览历史不抢滚动，展开面板不挤压视口。
- [自动] `PaiCoTests/MemoryUpdateTests/testContextCompaction`、`testStreamPagingAndReconnect` 在主会话与话题只接收 system、显式 sent、summarized_messages 为正整数的整理消息。缺失、null、未知、零负数、小数、字符串、布尔、数组或对象错型、失败和正文仿冒不误显，携带整理字段的角色或状态错型不拖垮整页，同条携带记忆更新时优先按原记忆规则处理，旧消息不受影响。无状态的 message.created 仅触发回读，增量、重连和历史重叠按消息 ID 去重，等量不同 ID 按时间与 ID 排列，切会话切号隔离，保留活动轮次、流式正文、会话预览与未读。
- [实拍复核] 独立包 `SKIFF_BUNDLE_ID=com.paico.app.uitest.context896` 串行运行 `PaiCoTests/HostSetupTests/testMemoryUpdateAppearance`，逐图核对 iPhone、iPad 主会话与话题、中英深浅色和窄宽大字。完成后仅见「已整理较早对话上下文」或「Earlier context summarized」，与记忆胶囊同样居中柔灰，无数量、头像、时间、动作、动画、加载或顶部提示，换行完整，输入区无遮挡。
- [自动] `PaiCoTests/HostSetupTests/testContextCompactionScroll` 用长历史在底部和回看中插入整理消息，检查位置稳定、输入焦点和草稿保留。`PaiCoTests/MemoryUpdateTests/testMemoryInsertionDoesNotScrollOrDisableStreamFollow` 回放列表先高估胶囊再收缩，不补滚，后续回复增高仍跟随。
- [自动] 仅旧版横排标签回放。`PaiCoTests/PaiCoTests/testTopicSelectionOnWindowExpansion` 从话题 A 进入窄窗后切到 B，旧页面先退出或应用转后台时，展开仍显示 B 的草稿。关闭 B 后回到 A，其他派派和无选中标签的入口仍按原目标打开。
- [自动] `PaiCoTests/PaiCoTests/testRetiredStackCannotReplaceSelectedTopic` 窄窗 A 切 B，展开后旧窄页迟到的 A 同步不能盖掉 B。收窄后旧宽页也不能改回去，当前页仍能切换。设备复验需在键盘弹出时把工作台扩到 669 点再缩回，分别检查 B、A 的草稿。
- [实拍复核] `PaiCoTests/PaiCoTests/testChatWindowContinuity` 在 iPhone 和 iPad 同窗往返 740、390、740、510 pt，模拟内屏、外屏、展开及分屏。定位到第 20 条历史消息并输入草稿，切窗后仍在原话题同一段，不能跳到最新一条。尺寸模拟不代替 iPhone Duo 真机折叠、键盘与安全区检查。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testCompactInspectorBack` 核对同一工作台的原生派派详情，宽窗居中、窄窗底部。切换尺寸不关闭或重复弹出，二级跳转返回后草稿、会话和阅读位置仍在。
- [自动] `PaiCoTests/MemoryUpdateTests` 在隔离存储回放空正文记忆更新、乱序重复、翻页、重连与切号，核对中英单类、双类、三类文案、流式回复连续、未读与预览不变。失败、零计数、畸形数据、其他会话和旧事件不得生成提示，普通系统消息和历史引擎切换保持原行为。
- [自动] `PaiCoTests/HostWorkspaceTests/testFrozenHostVectors` 回放共享通知样例，若存在旧的 `memory.save.status` 帧，必须在解码时丢弃。核对派派详情刷新、流式回复及其余有效事件仍能正常识别。
- [实拍复核] `PaiCoTests/HostSetupTests/testMemoryUpdateAppearance` 在 iPhone、iPad 分栏逐图核对中英深浅色和大字，胶囊相对聊天列居中、三类或宽度不足时汇总并可换行，无截断、操作、顶部提示或遮挡输入框。
- [人工必核] 开启旁白读出窄屏汇总胶囊，确认依次报出完整的添加、更正和移除数量且没有按钮动作。上翻历史时收到更新，阅读位置不跳底，草稿与输入焦点不变。
- [自动] `PaiCoTests/WorkspaceDeltaStreamTests/testBodyOnlyDeltasDoNotPublishWorkspace` 与 `testDeviceWork` 验证连续 100 个流正文增量不触发工作台重刷、设备执行期无空头像与三点占位。
- [自动] `PaiCoTests/WorkspaceDeltaStreamTests/testThinkingTime` 和 `testThinkingScope` 用可控单调时钟回放排队、空快照、有效开始、重复帧、2.999 / 3 秒、整分与小时、断流和后台恢复、切话题与账号、首字后清空、失败、取消、完成、待确认和设备运行。仅有效开始至首字显示用时，缺开始信号或恢复时序号跳变不补算，卡片结束不恢复旧计时。
- [实拍复核] `PaiCoTests/HostSetupTests/testThinkingAppearance` 使用独立包 `SKIFF_BUNDLE_ID=com.paico.app.uitest.thinking886` 与合成消息，在 iPhone 和 iPad 逐图核对中英文深浅、窄窗大字和长名称。3 秒前仅有三点，计时与三点同排弱灰显示，换秒不改变高度，首字原位替换三点并撤掉用时，普通时间留在消息下方。
- [自动] `PaiCoTests/ChatReplyTests/testRetryAndAdmission`、`test710KeyLookupAndLegacyPaging` 与 `testEarlyAdmissionKeepsNewDraft` 验证精确查键对账、401 不重放及迟到回执不清除同文新稿。
- [自动] `PaiCoTests/ModelSettingsTests/testSourceSummary` 核对桌面和服务器按引擎与供应商区分同名渠道，同一模型跨 Codex、Pi 切换后读回独立身份，改名后仍按原渠道和模型匹配。优先采用生效记录的名称和思考强度，旧记录按唯一三元组回查目录再退回原始 ID，空能力时隐藏控件，提交不传。空目录及目录缺行时保留有效的派派或宿主继承名称，无生效记录时不展示失效配置。旧云端无编辑授权。
- [自动] `PaiCoTests/ModelSettingsTests/testPatchOnlyChatModelAndHostVersion` 核对旧云端缺少 managed_models 不可写，实体缺少引擎不可写，模型设置兼容旧思考字段但不回传旧键。空能力不传对应维度，派派和设备回执中的关闭与标准都按空能力确认。
- [自动] `PaiCoTests/ModelSettingsTests/testFastIcon`、`testModelBrand` 与 `HostSetupTests/testConcreteChatModel` 验证生效来源与模型 ID 的品牌匹配。自动、默认、空值和不支持快速的模型无闪电，明确生效快速才点亮，覆盖失效时禁止自动切换账号。
- [实拍复核] 独立包串行运行 `PaiCoTests/HostSetupTests/testModelAppearance`、`testConcreteChatModel`，逐图核对 iPhone 与 iPad 中英深浅、窄宽长名大字。首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。
- [自动] `PaiCoTests/PaiCoTests/testSendKeepsRichHistoryVisibleUntilFirstToken` 与 `testLocalMessageDates` 验证 48 条混排长历史在本地发送与等待首字时不白屏及本地跨日时间规则。`testSendsAreBoundToSessionAndKeepLaterDrafts` 验证同会话在途请求不可重复提交，确认后可排队，其他会话与后写草稿独立。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testInlineInspector` 与 `testPaiDetailsHistoryNavigation` 逐图核对横屏软键盘展开后左轨可滚至完整账号按钮、旋转后草稿、键盘上方流式尾行及历史选中态，关详情后仍可编辑，选话题后返回对应对话。
- [人工必核] iPad 分屏连续拖动跨过两档宽度，放大字号，接收长回复并切后台再返回；核对会话、在读消息、焦点和草稿保留，硬件键盘与旁白可返回。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testReplyDraftLight`、`testReplyDraftDark`、`test710ResendConfirmation`、`testExecutionCardActions` 与 `test652SendFromHistoryWithKeyboard` 在 iPhone 竖屏与 iPad 横屏确认引用草稿、红叹号对齐、展开触区与软键盘下翻历史后流尾可见。
- [实拍复核] `PaiCoTests/MessageResourceTests` 单选 `testMoveRetryThenConfirm` 及联调 `testLoopbackDownload` / `testLoopbackCancel`，核对资源版本号递增与回读一致。
- [人工必核] 在真机跨午夜保持会话打开及切后台返回，分别确认消息日期标签按本地时区刷新且不丢输入草稿。

## 会话标题（#858）

使用独立包名 `SKIFF_BUNDLE_ID=com.paico.app.uitest.title858`，按 [iOS 定向命令](../../../apps/mobile/ios/README.md#签名与测试) 串行运行。接口使用隔离 URLProtocol，交互使用离线预览。

- [自动] `PaiCoTests/SessionTitleTests/testDraft` 核对首尾空白、换行粘贴、原值、组合音标和组合表情的 60 / 61 码点边界，重生成后撤销恢复最近一次生成前的手改。
- [自动] `PaiCoTests/SessionTitleTests/testRequests` 与 `testCancel` 核对仅显式生成 POST 空对象、仅保存 PATCH 标题，防重、取消及手改实际停止 URL 加载，迟到候选不覆盖，不调用会话停止。
- [自动] `PaiCoTests/SessionTitleTests/testConflict`、`testErrors`、`testScope` 核对会话增量冲突、过期回执、切号、临时会话和删除边界，失败保留输入，列表顺序、已读、消息、草稿和当前会话不变。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testSessionTitle` 在 iPhone、iPad 逐图检查中英文、深浅主题、预填选中、生成和撤销、保存后原标题原位替换，英文大字号下生成按钮实测热区至少 44 pt，键盘与系统导航按钮无遮挡，编辑其他会话保持原选择。
- [人工必核] 窄屏与大字号下从会话行菜单、列表和记录长按、iPad 键盘焦点操作打开，确认语音播报、中文选词、拖下关闭，另一台设备同步改名后须显示新标题且仅明确覆盖才提交，原阅读位置和输入区草稿不变。

## 正文文件的异地预览与下载

- [自动] `PaiCoUITests/testChatImageZoom`：本人图片全屏双击放大、再次双击复位，捏合放大后关闭重开恢复原尺寸，按画面中的图片高度核验。
- [实拍复核] `PaiCoUITests/testChatImagePreview`：iPhone、iPad 深浅色逐张核对本人单图、横竖图并排及收到的图片。iPad 横屏进入话题后不滚动，首图中心紧贴顶栏控件下缘时，直接点中心仍须打开 photo-1。分别点 96 pt 方图中心、间隙、右侧空白，核对文件名与无操作。竖屏及手机导航、话题切换保持可用，命中用轻量断言。点聊天 Markdown 内嵌图，刷新后全屏仍在、标题与图片匹配，主动关闭回原会话与阅读位置，可再次打开。
- [人工必核] 深浅主题逐张核对 Markdown、图片、视频拖动、PDF 和代码全屏预览、超长日志截断提示及普通 HTML 静态隔离与 SVG 源码展示。不支持类型只给说明和下载，异地下载与原件一致。iPhone 与 iPad 核对横竖屏返回、原生保存和切后台再进入，不提供桌面定位。

## 作品画布

- [实拍复核] `MessageResourceTests/testStandaloneCard`，深浅色、宽窄屏核对文件链接按需打开独立预览，源码只读，切回预览不退页，外联被拦截。

- [自动] `MessageResourceTests/testCanvasBoundary`、`testCanvasDebounce`、`testCanvasHandoff`：原生受控沙箱渲染，非法作品回退；快拖合并，重试不替换已冻结状态。
- [实拍复核] `MessageResourceTests/testCanvasHostedCard`、`testCanvasViewer`、`testCanvasCore`：iPhone / iPad 逐张核对作品原卡、全屏预览与返回，深浅色按钮和整数滑杆不遮挡、选择保留。
- [人工必核] 隔离 Core 点按钮、拖整数滑杆后核 PUT 保存；下条消息自动携带 `canvas_states`，ACK 后不重送。

- [人工必核] iPhone 与 iPad 按影响抽查中英文、深浅或大字，手机保留系统返回与详情入口，从头像进入活动，进入对话隐藏底栏。宽屏列表浅灰圆角、整行选中，无投影或遮罩，右栏默认收起，左轨铃铛位于用户头像上方。检查 0/1/4/5+ 话题、原卡确认与背景回看、归档禁发、切号回执和键盘避让，操作热区至少 44 pt，引用操作按 0.01 pt 精度核对，防止坐标转换引入的浮点误报。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testTopicNavigation` 按需抽查手机聊天页。右上横向三点无内圈，读屏保留详情名称，点按直接进派派详情，返回仍选中原话题。按[共通用例](../checklist.md#主会话与话题)从空闲头像开会话，忙时头像和胶囊都开进行中。主会话置顶，长标题单行，管理可长按或用旁白操作，热区至少 44 pt。检查轻引用定位与取消，关面板再开保留草稿。
- [自动] 仅旧版横排标签回放。`PaiCoTests/TopicsTests/testTabHistory` 回放首次进入主会话、异步补齐四条、切回主会话、同名和第五项、跨派派、归档只读、关闭回最近或主会话、关闭全部后事件刷新、重新打开、切号清理。关闭标签保留草稿、未读和待办，不提交会话变更。
- [实拍复核] `testTopicNavigation` 派派主行、话题与归档行都不加草稿标记。仅其他带正文预览的记录可显示文字草稿前缀，纯空白和仅附件不显示。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testTopicNavigation` 按影响抽样手机或平板，主行和 # 话题标题左对齐，柔红需要你优先于橙环和绿色未读，无状态时留空，草稿按话题恢复。无横排话题占位，详情与通知可达。手机对话列表右上搜索、加号，通知在底栏第三项，搜索自动聚焦并能从结果返回。
- [人工必核] 在其他窗口归档或删除选中话题，核对回退主会话及会话页无旧项，重连后从会话末尾进入独立已归档页，打开仍只读，返回位置不变，恢复后回会话页且不抢选中。
- [自动] `PaiCoTests/TopicsTests` 验证主会话归属、归档补位、码点限制和跨窗口回执，`testAppearance` 核对原生列表、三种卡片、Webhook 表单和归档后无回复入口。

## 文件引用预览（#881）

- [实拍复核] #1084 `testReplyRaster`、`testStandaloneCard` 从正文图片和网页链接进入全屏预览，核对授权交互、源码、撤权回落、放大、原件下载与返回。传输确认独立保留。

从 [Apple 端命令](../../../apps/mobile/ios/README.md#签名与测试) 选 `PaiCoTests/MessageResourceTests` 下对应方法，独立包名 `SKIFF_BUNDLE_ID=com.paico.app.uitest.file881`，仅在获准后串行使用已有设备。

- [自动] `testFilesPreview` 和 `testFilePreviewPolicy` 核对旧文件卡经鉴权补读一次，未知类型、none 和未授权旧卡无预览，下载不加预览参数。HTML、SVG、XML 即使错误声明图片或 Markdown 也只按源码读取，完整 HTML 只允许无脚本的隔离预览，独立文件正文与 Markdown 不加载图片、链接或本地资源，UTF-8 尾端安全截断，大小、响应头或实际响应体超限任一命中均显示 1 MiB 提示。服务端误传全量文本时也只取首段，旧卡补读的设备不匹配或迟到结果不得开启预览。
- [自动] `testFilePreviewScope`、`testFilesCancellationAndLogout` 验证换文件、切号、离线、切会话、撤权和迟到回复清空内容、停止读取，重新打开须重新授权，响应类型不符或图片解码失败明确报错。视频仅接受带有正确 Content-Range、Content-Length 和 Accept-Ranges: bytes 的 206 分段。
- [实拍复核] `testFilePreviewScreens`、`testFilesBatchDownload` 逐图检查 iPhone、iPad 中英深浅色、分栏、大字下文件名保留扩展名、来源和大小清楚、触区至少 44 pt，无定位入口。iPad 用真实宿主窗口分别按 1210 × 834、834 × 1210 pt 渲染工作台分栏，断言窗口、预览宽高和草稿，不能只发起转屏请求。核对图像缩放、PDF 翻页和缩放（小尺寸 PDF 内容应按原比例铺满页面，避免居中缩成小块）、Markdown 标题列表代码、只读等宽文本、长文截断、离线与撤权状态，关闭后回到原窗口。
- [实拍复核] 启动 `python3 tests/chat/ui/ios-file-preview.py "$RUN_DIR"` 的本地静音视频服务，按输出设置测试变量，运行 `testFilePreviewVideo`。逐图复核全屏原生播放和关闭，核对播放、暂停、尚未完整缓冲时拖动到远处并跳段读取、离线清场，206 分片及 416 响应均可追溯，鉴权只在请求头中。
- [人工必核] iPad 横竖屏和窄分栏、iPhone 小屏大字下依次点击五类文件预览，双指缩放图片及 PDF，拖动视频后返回并核对会话、草稿、焦点和消息位置。切号、切换或归档话题、撤销授权后不保留正文和缩略图。

- [自动] `PaiCoTests/ModelSettingsTests/testEffectiveModelLabels` 核验仅声明 `priority` 的目录仍提供标准和快速，旧快速选择按 `fast` 读入。
- [人工必核] 历史快速配置配合只含旧快速别名的目录，核验显示快速、保存回读为 `fast`。切换模型默认标准，快速选中前后均能看到「快速模式会加快用量／额度消耗」。真实缺少能力时不能选择快速。
- [自动] `PaiCoTests/ChatTimelineFollowTests` 回放尺寸稳定后的底部偏移、图片重排与减速结束，确认回看时不补滚。
- [自动] `PaiCoTests/ChatTimelineFollowTests` 中的 `testDetailReturnPreservesReadingPoint`、`testDetailReturnYieldsToNewIntent` 和 `testSidebarResizePreservesHistoryUntilUserScroll` 回放长消息详情返回、先显示后收到首个有效宽度和收放列表后的行内位置。
- [自动] `testTopicReturnAfterLateMeasurement` 与 `testTopicReturnUsesMeasuredRow` 回放切话题后目标行离屏或同一条内换段，覆盖 2174、609、3007 pt 偏移，列表总高度相同也要复核行坐标。保住第 24 条原段落，用户拖动、切换会话或追加新消息后不能重放旧位置。`testOpeningSearchStartsAtResult` 验证已就绪的搜索在页面出现时直接定位，保留窗口用例 650 ms 和稳定值两次记录。
- [实拍复核] 用 `PaiCoUITests/PaiCoUITests/testMessageViewportAfterInformation` 在 iPhone、Duo 外屏和 iPad 连续往返三次，确认第 24 条仍可见且顶边偏差不超过 3 pt。返回后立即拖动、切话题、搜索或回到底部，旧位置不能抢回滚动。短消息及跟随最新也须复核。
- [自动] `PaiCoTests/ChatTimelineFollowTests` 检查 A → B → A 保留长消息内位置，新旧页换序不串话题，搜索优先且不同窗口互不写回。连续跨 599/600、613/614、959/960 pt 保持阅读或跟随意图。`testChatWindowContinuity` 首次定位保留 650 ms 原检查并单记稳定值，`testChatWindowBoundaries` 校准系统占用宽度后测两种滚动状态。
- [实拍复核] `testTopicViewportAfterInformation` 核对切话题回来仍在第 24 条同一段。用 `testGrowingTranscriptStaysVisibleWithKeyboardAndDoesNotPullHistoryDown` 在聊天顶栏下、输入栏上拖动正文，通过同一帧内的正文标记和视口检查回看不抢滚动、回底继续跟随。相同可用宽度及尺寸等级下，展开态对照 iPad，收起态对照窄窗 iPhone。尺寸模拟、系统分屏和铰链切屏分别记录。首次显示从首个可见聊天帧核起；保留 650 ms 和稳定值，超时采样不可当作按时通过。用 `testChatWindowWidthAndAppearanceSeparately` 对照原边界用例，固定外观与切换外观分别录制 382 → 669 pt，逐帧检查不能先显示尾部再回到历史。另跑 `testChatWindowMatchingFormerTranscriptWidth` 对照旧版实际正文 613 pt，两组分开保留。
- [自动] `PaiCoUITests/PaiCoUITests/testImageStreamBottom` 和 `testLargeImageStreamBottom` 在常规与大字号下连续多图后发送，检查思考行、流式尾行与输入区间距，回看不跳底，手动滑到底恢复跟随。配合 `testMainViewportAfterInformation` 和 `testMessageViewportAfterInformation` 验证信息页往返。
- [人工必核] 主会话和子话题在历史长消息、贴底和流式回复期间反复打开信息再返回，无须滑动即显示消息，历史位置不跳动，贴底继续跟随。

- [人工必核] 按[粘贴与长正文](../checklist.md#粘贴与长正文)分别验 2000 和 2001 码点、文件优先与键入长文。用系统粘贴菜单核对中文选区、撤销和焦点。只在排版受影响时按需取图，所取每张均目检。

- [自动] `PaiCoTests/TopicsTests/testHeaderMotion` 核对同派派跨会话执行优先、思考与空闲、其他派派与其他账号隔离，设备和协作关联的会话归属不符不得误触发，身份匹配、分层动画解码及单轮打盹被打断。
- [自动] `PaiCoTests/TopicsTests/testChatPortraitFraming` 在同一视窗用伞盖顶点核对挂机、打盹、思考、工作和设备停绘。减弱动态与静态图回退沿用同一取景和基线，含耳机撑宽画幅的自定义机位。饰品、触手和键盘外伸不改变主体比例。
- [人工必核] iPhone 竖屏 50 pt、紧凑横屏与 iPad 分栏分别切换中英文、模型可用性和忙闲。顶栏不显示「模型不可用」，也不为它占位或拦截点按；详情和模型选择仍提示失效，发送失败仍可查看。空闲点头像进会话，忙时头像和胶囊均进进行中；切态和回退不移动在读行，横拖与空白处竖滑不误开。
- [自动] `PaiCoTests/TopicsTests/testPortraitLayerOrder` 核对眼白高光、触手、镜框遮挡与帆尖。`PaiCoTests/TopicsTests/testCustomHeaderMotion` 用服务端默认耳机照验证自定义颜色、无饰品与八款饰品、三态时长、上扩及尺寸、并发任务与取消。设备派出、运行或等用户时都不触发工作，另有派派活跃轮次时仍按该轮判定。`PaiCoTests/TopicsTests/testLegacyPortraitIdentity` 核对珊瑚、芒果、旧文件名与别名直接使用同款工作态，非法照片与其他派派身份不得误用。已删除或归属不符的会话不触发工作。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testTopicNavigation`、`PaiCoTests/HostSetupTests/testThinkingAppearance` 检查顶栏头像居中，消息不重复显示双方头像和名称，保留来源、计时和下方操作。正文左缘、用户气泡右缘与输入框两端齐平，键盘出现时末行可见，输入框仅保留中性细边。
- [实拍复核] `PaiCoTests/HostSetupTests/testPortraitActivity` 按影响抽查配色、饰品和三态的伞盖、触手与饰品上沿，核对设备派出恢复成片。实际等待一分钟检查打盹。`PaiCoTests/HostSetupTests/testPortraitSamples` 保留耗时和驻留内存记录。
- [人工必核] 同一派派空闲打盹一轮后静止，思考或执行到来立即打断，切话题不中断；切派派、换账号、离线、减弱动态、退后台或遮挡后不串动画，自定义色与饰品保留。`PaiCoTests/HostSetupTests/testThinkingAppearance` 对照真实蓝色耳机照静止、另一话题执行的两个不同帧、iPhone 全局搜索遮挡恢复成片和结束后静止，工作时可见操作电脑。

- [实拍复核] `PaiCoTests/HostSetupTests/testContextCompactionScroll` 对照同尺寸浅深色和聚焦状态，输入框只有中性细边，聚焦略深，全程无投影，位置、按键及键盘避让不变。连续测 1、4、5 行、自动折行和删除回缩，第五行起在框内滚动，保留内容及可见光标。
- [实拍复核] `PaiCoTests/HostSetupTests/testThinkingAppearance` 读取服务端默认艾拉照片，比较静止、另一话题执行、恢复静止三帧，核对同一 3D 形象。

- [自动] `WorkspaceDeltaStreamTests.testConversationOrder`、`testThinkingScope`、`testDeviceWork` 覆盖未见旧轮、重连等待采样、后台设备不遮挡前台、跨轮原卡、按服务端位置排序、旧摘要与终态竞争、停止后不复活。
- [自动] `GlobalSearchTests.testAuthenticatedSearchAndUnloadedHistoryWireContract` 检查按原消息 ID 定位，窗口与最新消息独立，返回前不清除最新消息的未读标记。

## 存储与缓存

- [自动] #1093 `SessionCacheTests` 验证小图与轻量网页按账号和版本隔离、按容量及最近使用淘汰，退出、换号、撤权、断线补清不留旧副本。在途下载迟到不回填，清理前旧图滚入零正文请求，点按只取一次，之后新图滚入自动加载。
- [实拍复核] #1093 `PaiCoUITests/testSessionCacheLight`、`PaiCoUITests/testSessionCacheDark` 核对本机设备详情的「存储与缓存」入口、派派信息直达话题清单、按派派与话题选择、两种清理范围、全端确认、老图占位、点按后的「正在加载…」和来源离线提示、全屏更多菜单下载，覆盖中英深浅色与宽窄屏。iPhone、iPad 分别检查前后台切换、系统分享保存和本地受管目录，不能代删电脑文件。

## 排队与撤回

- [自动] 单测 `PaiCoTests/WorkspaceDeltaStreamTests/testQueueUndoRestoresOnlyTargetAndKeepsNewDraft` 和 `PaiCoTests/WorkspaceDeltaStreamTests/testQueueRESTAdmissionCancellationConflictAndStop`。先取 Alpha 全文，再撤回。仅 204 回填到原话题 Beta 前，保留当前附件、引用、组字和其他话题，刷新失败不丢失。503、202、409 都不回填。
- [实拍复核] iPhone 和 iPad 的 `PaiCoUITests/PaiCoUITests/testActivityControls`、`PaiCoUITests/PaiCoUITests/testChatQueueStopAndInterrupt`。单条直显，叠层只表示队列；多条标题带数量且整行可点，收起向右，展开向下，超过三条内滚。新增待发 ID 展开，仅减少且仍有多条保持收起。逐条更多内引导或撤回，协作来信只读。@ 选人时隐藏队列，检查待答、正文末尾、轻引用和键盘。上传附件和本机文件都计入排队摘要，撤回不带回文件。
