# 工作台、派派成员、实时同步与通知 · iOS / iPadOS

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

- [自动] `PaiCoTests/testCompactActionBounds` 核紧凑按钮最小尺寸。定点复核外观预览与双方正文同档同字号，消息字号不影响输入、列表或按钮。抽查长名称和大字时主行与右侧操作不重叠，搜索清除不触发筛选，原生导航与弹层按钮保持系统尺寸。

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，须分别覆盖 iPhone 竖屏窄布局与 iPad 分栏宽布局，不可互相替代。

- [自动] `TopicsTests/testClearHistoryDropsOnlyItsWindowPositions`、`testHistoryClearAfterMissedEventsAndLateReceipt` 验证阅读旧消息后仅清本机缓存保留位置和草稿。清话题记录后，换窗、旧页迟到、反复进入和新消息均不恢复旧行，其他话题的位置与草稿不变。

- [自动] `HostSetupTests/testSetupPanel`、`HostSetupTests/testPaiLifecycleAppearance`、`PaiCoTests/testLifecycleNativeScreensInBothAppearances`、`PaiCoTests/testOptimisticOutboxNativeScreens` 在前台加载主会话和话题，重试不重复、显式草稿与主会话隔离，确认后本地气泡不重复。

- [自动] `PaiCoTests/PaiCoTests/testLinearPaletteFollowsLightAndDarkAppearance` 验证平板外壳、左轨选中底和图标的深浅色值，保留原有品牌强调色。
- [实拍复核] `PaiCoUITests/NodeQuotaUITests/testDevicesAndSkillsNavigationMatrix` 在 iPad 中英深浅下切换到非默认设备，收起列表后读屏找不到设备行、按钮位置固定且详情保持，重新展开仍是原设备，搜索及技能入口可用。
- [实拍复核] `PaiCoUITests/NavigationIconUITests/testNavigationIconMatrix` 逐图核对中英深浅下 iPad 系统状态栏和左轨同底，工作台浅色纯白、深色随主题，对话、设备、技能和 MCP 常驻左列表用不透明浅灰 16pt 圆角，无投影和玻璃，派派信息按可用宽度在右栏或原生弹窗中呈现，保留各页内部分组。左轨按搜索、对话、设备、任务、技能、MCP 服务依次可点，通知在头像上方。切换五个常驻页面，只有当前项为灰底加粗线框且读屏选中，触区至少 44pt，无侧线。iPhone 对照保留单条原生底栏、无左轨及灰色外壳。
- [实拍复核] `PaiCoTests/HostSetupTests/testInspectorLayout` 核对 510 至 1210 pt 的长名称与大字。窄窗按同一窗口、字号和尺寸等级独立呈现的原生空面板校准左右及底边，三边各允许 2 pt 误差。中窗居中，同一个原生弹窗跨两档保留。宽窗切为独立右栏，调整窗口不重复请求已加载的消息。
- [实拍复核] `PaiCoTests/HostSetupTests/testChatIdentity`、`PaiCoUITests/PaiCoUITests/testInlineInspector`、`testCompactInspectorBack`：iPad 1210 pt 正文 874 pt，打开右栏后 570 pt，收起恢复 874 pt。大字、转屏、键盘与缩窗往返不丢话题、草稿、阅读位置和详情层级。
- [实拍复核] iPhone 跑 `PaiCoUITests/PaiCoUITests/testPhonePaiInformation` 与 `testPaiDetailsHistoryNavigation`，逐图确认信息和记录共用底部弹窗，原生分段控件上下边缘（距中心约 22pt）均可切换，关闭或选会话后输入区可用。
- [自动] `PaiCoTests/PaiCoTests/testInitialSnapshotRecoveryAndSessionBoundary` 验证冷启身份/快照短断后保持工作台可见、自动补拉接续 SSE、换号取消旧请求。
- [自动] `PaiCoTests/HostWorkspaceTests/testForegroundResumeCache` 与 `testStableDisplayDuringReconnect` 验证前后台往返与三轮断连期间缓存零闪烁且不复用撤权态。
- [实拍复核] 隔离模拟器用 `xcrun simctl push` 注入合成 APNs 消息，核对派派名称、摘要和系统隐藏预览，点击定位原会话。
- [自动] `PaiCoTests/MobileExperienceTests/testNotificationClickCompletesOnMainAndRoutesAfterRestoreAndBusy` 验证通知点击抢先回前台 SSE ready 后仍准确定位原会话。
- [自动] `PaiCoTests/PaiCoTests/testAppIconAssetsAndBundleMetadata` 与 `testBrandIconFollowsColorScheme` 验证应用图标元数据与主题切换。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testSoftAvatarPickerThemeMatrix`、`testSidebarAlwaysVisibleComposeAndStatusAlignment` 与 `testEmptyPaiBindings` 按需目检头像边缘。技能、连接器无论是否已绑定都用纯加号配同色「新建 / New」，无框、底或投影。默认字号空态下两按钮右齐，iPhone 和 iPad 并排栏的中心距分别为 55 和 44 pt。窄窗大字允许换行，文字完整。添加与移除各自保留至少 44 pt 热区和具体读屏名称，点添加分别打开技能选择和连接器菜单。
- [实拍复核] `PaiCoUITests/GlobalSearchUITests/testJumpToMessageInMiddleOfHistory` 确认历史搜索结果定位到中间消息且滚动位置正确。
- [人工必核] 在 iOS/iPadOS 最低支持系统（17.0）与当前系统分别核验首派创建、拍照编辑头像、取消保存与转屏重开无丢稿。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testNativeDeviceToolbar` 在 iPhone 浅色无提醒、深色有提醒时逐图核对设备和我的标题居中，两页顶栏均无通知。定稿设备列表空或非空均只留标题，我的右上无占位或读屏按钮。旧版设备列表非空且顶栏显示原生加号时，另验点加号打开添加设备并关闭返回。底栏第三项可进入通知，打开不清除绿点，无待处理时不显示绿点。`PaiCoUITests/PaiCoUITests/testNotificationDismissClearsBadgeWithoutDeletingMember` 核对忽略后回到对话，绿点消失、派派仍在。
- [人工必核] iPhone 对话首页右上依次为搜索、新建派派。搜索自动聚焦，打开结果后返回保留筛选和位置。底栏仅对话、设备、通知、我的四项，聊天时隐藏。通知页沿用真实待处理列表，绿点随处理结果更新，打开页面不替用户做决定。iPad 左轨铃铛在头像上方，旋转和分栏不混淆搜索与通知。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testTaskTabs` 逐图检查手机「我的 → 扩展」首行可进任务，待处理标记与列表一致，无任务时入口仍在。打开筛选、详情，返回保留列表位置和筛选，再返回我的。`PaiCoTests/HostSetupTests/testTaskWindowChanges` 逐图检查分栏、窄窗切换保留任务页和详情，任务移出活动列表后只弹回一层，原筛选和搜索仍在。窗口高度缩至 360 pt 后，将侧栏滚到底，通知和头像中心仍可触达。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testTaskRailKeyboard` 在已断开硬件键盘的平板上设置 `TEST_RUNNER_SKIFF_SOFTWARE_KEYBOARD=1`，待软键盘完全展开后逐图检查平板横竖屏任务筛选、输入值保持；左轨可滚动，通知和头像触区在键盘上方，不能只依赖可点击断言。
- [人工必核] 任务、搜索与通知在 iPad 窄窗和分栏切换时沿用当前页面，聊天和搜索直达任务详情返回原来源。通知点击冷启等待会话恢复，断线重连不串号，退出或换号不带出原列表和详情。

- [实拍复核] `PaiCoUITests/PaiCoUITests/testTabletFocusMenu` 横屏深浅色下点按左轨头像和通知，在入口旁显示小菜单，保留图标轨，点外部收起，切换入口无重叠。点账号、设置或通知条目，隐私政策从设置打开，菜单收起并居中呈现原生卡片，设置页按内容收紧，保留纵向滚动，关闭后原话题、侧栏和草稿仍在。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testNativeNavigationAndNotificationCenterInBothAppearances` 在宽屏等待其他派派的话题加载，切换派派并打开历史话题后，点铃铛和通知项进入卡片，重试成功后提示、空列表和铃铛标记同步更新。
- [人工必核] iPad 接入指针时悬停即开，斜跨空隙移入菜单不闪退，离开收起，支持键盘焦点。横竖屏和大字下验证菜单、通知处理、隐私及账号设置、保存和取消、按 Esc 退出；横向压窄或全屏打开信息时无重叠，回到设备、任务或会话保持原选择和滚动位置。设备、技能和 MCP 列表收放控件固定在原锚点，收起后原详情和选中项保留，非聊天页无派派栏。
- [自动] `PaiCoTests/HostSetupTests/testChatIdentity` 与 `PaiCoTests/PaiCoTests/testLinearPaletteFollowsLightAndDarkAppearance` 核对浅深主题的列表、选中底和分隔线颜色。检查 1、2 和多项列表宽度稳定，派派、话题和设备整行浅色选中底 #EEF0F4、深色 #1D2026、圆角 7pt，文字略加粗，点击和焦点仍独立，左轨和正文同底，右栏默认关闭，打开仅浅竖线分隔，中窄窗复用原生 sheet。核对横屏信息首行空白处的亮度变化，深色中文在线、浅色英文离线均不得有高反差横纹。用 `PaiCoUITests/PaiCoUITests/testInspectorMaterial` 实拍展开、滚动和重开，检查两侧内缘无正文透字，头像与关闭按钮可操作。
- [自动] `PaiCoTests/PaiCoTests/testConversationLayoutUsesAvailableWindow` 和 `PaiCoUITests/PaiCoUITests/testCompactChatDrawer` 按安全区内可用宽度验收。普通字号轨道、列表、正文至少 50、204、360 pt，613 单栏，614 并排。669、834、1000 分别约 50/204、56/236、60/256，510 走手机导航。大字按内容预算收窄，展开列表不能遮挡正文，收放不换会话。
- [自动] `testWorkbenchFitsOnBothSidesOfReservedRegion` 用合成的竖向分隔区验证左右容纳、单侧不足、边缘遮挡与临时键盘高度变化。iPad 实测安全区内 1210 × 782 pt，系统另报贴左 32 × 834 pt 遮挡，不能把贴边条当成内部分隔，正文仍须 874 pt。实际分屏及折叠区另验。
- [自动] `testRetainedTranscriptRemeasuresDuringTabSwitch` 复放实测事件。第 24 条长回复手势结束后切话题，旧页仍在且没有重新出现事件，正文总高度与底部坐标同时增加 609 pt。沿用原页或进入详情再返回都应保留同段，允许误差 3 pt。主动滚动必须立即接管。
- [自动] `testChatWindowMatchingFormerTranscriptWidth` 在 382 pt 可用宽度后切到原 613 pt 正文，分别验安全区、真实内容和含安全区的滚动容器。侧边系统区不可算进正文，也不可再扣一次。原容差 1 pt。
- [自动] `testTopicNavigation` 仅在旧版显示横排话题标签时回放长按关闭，仅在详情有「话题」分页时回放该入口。保留系统返回、重新进入话题、详情跳转、草稿和键盘检查。系统按钮可能在侧面工具栏，不依赖导航栏的方向。
- [人工必核] 定稿从[活动面板](../../../DESIGN.md#聊天顶部与活动)选会话。系统返回后重开原话题，检查草稿和阅读位置，切换键盘不遮挡末行。
- [自动] `testDetailsUseSpaceAfterNavigationAndFolds`、`testDetailsHaveOnePresenterPerWindow` 验 613/614、1099/1100 pt 和字号、折痕的可用空间，切换时每窗最多一个详情，用户关掉后拉宽不重开。
- [实拍复核] `testInlineInspector`、`testInspectorLayout` 与 `testInspectorMaterial` 验 1210 pt 默认关闭、左右各自收放，展开时列表和聊天可点。614 pt 居中弹窗左右可见工作台，不能只按中心坐标判断。613、600、510 pt 及 740 pt 大字的底部面板与独立原生参照在窗口坐标系内比较。切到话题后缩窄再放宽，当前页、归档页锚点、草稿、阅读位置与跟随最新均保留。编辑中跨档不丢输入，取消后仅出现一个正确形态的详情，关闭后不反弹。按需抽样中英文、浅深、键盘与大字。
- [实拍复核] `testChatWindowDetailsContinuity` 同一窗口打开详情跨 1100/1099、614/613，验证选中会话、未发送草稿、历史定位或跟随最新及左右栏实际占用。用 `testDetailsPreserveEditorAcrossResize` 验姓名编辑器里的未提交内容。录屏需标明窗口模拟宽度，不能替代系统分屏、折叠或真机。
- [实拍复核] `testArchivedTopicsAcrossDetailModes` 复用预览账号归档另一话题。从会话末尾进独立已归档页，改变窗口宽度后仍只列归档项，返回恢复会话页锚点。关闭后不反弹，原会话和未发送草稿保留。
- [自动] `HostSetupTests/testInspectorBottomGeometry` 验证原生零间距和系统留白，额外悬空、左右或上下偏移、水平收窄、叠出第二层弹窗都必须失败。
- [自动] `testDetailsPresentationHost` 只允许在独立的原生弹窗容器中为并排详情使用常规尺寸等级，工作台和共享容器不得改变。用 `testInspectorLayout` 同时记录模拟窗口、实际场景、弹窗容器及实际详情的宽度和尺寸等级，回到单栏后核对底部面板，往返仍为同一弹窗。窄窗、中窗和右栏的临界值不因键盘改变。
- [自动] `testVisibleConversationPrecedesLoading` 在加载开始前就能读到可见会话，旧页异步任务不能重新认领或取消新会话。同话题换视图、跨话题切换均检查所有者、草稿与历史状态。
- [实拍复核] `testChatWindowBoundaries`、`testChatWindowDetailsContinuity` 从触发前挂显示层采样，分列首个可读帧、650 ms 时刻前后样本和稳定值。迟读不能算按时。1099 → 1100 时记录弹窗退出与正文宽度，保留原断言，延后恢复也算原时刻失败。保留原手势时首行位置记录。用 `testTopicFirstRowAfterScroll` 单独量滚到开头停稳后的首行。
- [自动] `testChatTopBarGeometry` 用同高按钮和同一正文对照上下排列与系统顶栏。分开记录滚动框、扣除系统内缩后的起点、首行相对按钮下缘的距离。后两项均至少 4 pt，滚动后按钮不移。
- [实拍复核] `testTopicBarVisibility` 复用多话题和 60 条评审记录，核对下滑前、第一次慢滑和两次到顶时的首行位置与命中。仅在聊天顶部横排话题标签的旧版中，回放标签固定和 `testTopicNavigation` 容器 4 pt 断言。顶缘质感另按[聊天共通清单](../../chat/checklist.md)人工滚动体验。
- [实拍复核] `testChatWindowFirstFrame` 和 `testChatWindowSceneFirstFrame` 分别从新进程进入模拟宽窗和场景原尺寸，触发前挂上显示采样。按同一单调时钟对齐录屏中的时间标记与读数，保留首个可辨正文帧、650 ms 前后相邻帧、模型实读和稳定复查。另跑 `testSameWindowHotEntry`，冷进后在同一窗口切往短会话，再次定位原第 20 条。分开记录宿主页离开、会话选中、目标正文出现与稳定时刻。标记缺失、跳帧或晚读均单列，不以稳定值替代。
