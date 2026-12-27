# 工作台、派派成员、实时同步与通知 · iOS / iPadOS

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，须分别覆盖 iPhone 竖屏窄布局与 iPad 分栏宽布局，不可互相替代。

- [自动] `HostSetupTests/testSetupPanel`、`HostSetupTests/testPaiLifecycleAppearance`、`PaiCoTests/testLifecycleNativeScreensInBothAppearances`、`PaiCoTests/testOptimisticOutboxNativeScreens` 在前台加载主会话和话题，重试不重复、显式草稿与主会话隔离，确认后本地气泡不重复。

- [自动] `PaiCoTests/PaiCoTests/testLinearPaletteFollowsLightAndDarkAppearance` 验证平板外壳、左轨选中底和图标的深浅色值，保留原有品牌强调色。
- [实拍复核] `PaiCoUITests/NodeQuotaUITests/testDevicesAndSkillsNavigationMatrix` 在 iPad 中英深浅下切换到非默认设备，收起列表后读屏找不到设备行、按钮位置固定且详情保持，重新展开仍是原设备，搜索及技能入口可用。
- [实拍复核] `PaiCoUITests/NavigationIconUITests/testNavigationIconMatrix` 逐图核对中英深浅下 iPad 系统状态栏和左轨同底，工作台浅色纯白、深色随主题，对话、设备、技能和 MCP 常驻左列表用不透明浅灰 16pt 圆角，无投影和玻璃，只有展开的派派信息左侧有单线，保留各页内部分组。左轨按搜索、对话、设备、任务、技能、MCP 服务依次可点，通知在头像上方。切换五个常驻页面，只有当前项为灰底加粗线框且读屏选中，触区至少 44pt，无侧线。iPhone 对照保留单条原生底栏、无左轨及灰色外壳。
- [实拍复核] `PaiCoTests/HostSetupTests/testInspectorLayout` 逐图核对 iPad 常规高度下 1000pt 起可显示三栏，720–999pt 先收列表，低于 720pt 走单页，暂收不覆盖手动偏好，调整窗口不重复请求已加载的消息。
- [实拍复核] `PaiCoTests/HostSetupTests/testChatIdentity`、`PaiCoUITests/PaiCoUITests/testInlineInspector`、`testCompactInspectorBack`：iPad 1210pt 右栏 304pt，聊天 874→570pt，顶栏、消息和输入区一起让位，无压暗；逐图核对转屏、大字、窄窗单页返回。
- [实拍复核] iPhone 跑 `PaiCoUITests/PaiCoUITests/testPhonePaiInformation` 与 `testPaiDetailsHistoryNavigation`，逐图确认信息和记录独占一页，原生分段控件上下边缘（距中心约 22pt）均可切换，原生返回或选会话后输入区可用。
- [自动] `PaiCoTests/PaiCoTests/testInitialSnapshotRecoveryAndSessionBoundary` 验证冷启身份/快照短断后保持工作台可见、自动补拉接续 SSE、换号取消旧请求。
- [自动] `PaiCoTests/HostWorkspaceTests/testForegroundResumeCache` 与 `testStableDisplayDuringReconnect` 验证前后台往返与三轮断连期间缓存零闪烁且不复用撤权态。
- [实拍复核] 隔离模拟器用 `xcrun simctl push` 注入合成 APNs 消息，核对派派名称、摘要和系统隐藏预览，点击定位原会话。
- [自动] `PaiCoTests/MobileExperienceTests/testNotificationClickCompletesOnMainAndRoutesAfterRestoreAndBusy` 验证通知点击抢先回前台 SSE ready 后仍准确定位原会话。
- [自动] `PaiCoTests/PaiCoTests/testAppIconAssetsAndBundleMetadata` 与 `testBrandIconFollowsColorScheme` 验证应用图标元数据与主题切换。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testSoftAvatarPickerThemeMatrix`、`testSidebarAlwaysVisibleComposeAndStatusAlignment` 与 `testEmptyPaiBindings` 在 iPhone 与 iPad 采集深浅截图，确认头像边缘、44pt 按钮热区及空绑定触区符合 DESIGN.md（技能和连接器入口右对齐，中心距 iPhone 55pt、iPad 并排栏 44pt，按整点量取允许 1pt 分隔误差）。
- [实拍复核] `PaiCoUITests/GlobalSearchUITests/testJumpToMessageInMiddleOfHistory` 确认历史搜索结果定位到中间消息且滚动位置正确。
- [人工必核] 在 iOS/iPadOS 最低支持系统（17.0）与当前系统分别核验首派创建、拍照编辑头像、取消保存与转屏重开无丢稿。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testNativeDeviceToolbar` 在 iPhone 浅色无提醒、深色有提醒时逐图核对设备和我的标题居中，两页顶栏均无通知。已有设备时仅原生＋可打开添加设备并关闭返回，我的右上无占位或读屏按钮。底栏第三项可进入通知，打开不清除绿点，无待处理时不显示绿点。`PaiCoUITests/PaiCoUITests/testNotificationDismissClearsBadgeWithoutDeletingMember` 核对忽略后回到对话，绿点消失、派派仍在。
- [人工必核] iPhone 对话首页右上依次为搜索、新建派派。搜索自动聚焦，打开结果后返回保留筛选和位置。底栏仅对话、设备、通知、我的四项，聊天时隐藏。通知页沿用真实待处理列表，绿点随处理结果更新，打开页面不替用户做决定。iPad 左轨铃铛在头像上方，旋转和分栏不混淆搜索与通知。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testTaskTabs` 逐图检查手机「我的」账号和用量后首行可进任务，待处理标记与列表一致，无任务时入口仍在。打开筛选、详情，返回保留列表位置和筛选，再返回我的。`PaiCoTests/HostSetupTests/testTaskWindowChanges` 逐图检查分栏、窄窗切换保留任务页和详情，任务移出活动列表后只弹回一层，原筛选和搜索仍在。窗口高度缩至 360 pt 后，将侧栏滚到底，通知和头像中心仍可触达。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testTaskRailKeyboard` 在已断开硬件键盘的平板上设置 `TEST_RUNNER_SKIFF_SOFTWARE_KEYBOARD=1`，待软键盘完全展开后逐图检查平板横竖屏任务筛选、输入值保持；左轨可滚动，通知和头像触区在键盘上方，不能只依赖可点击断言。
- [人工必核] 任务、搜索与通知在 iPad 窄窗和分栏切换时沿用当前页面，聊天和搜索直达任务详情返回原来源。通知点击冷启等待会话恢复，断线重连不串号，退出或换号不带出原列表和详情。

- [实拍复核] `PaiCoUITests/PaiCoUITests/testTabletFocusMenu` 横屏深浅色下点按左轨头像和通知，在入口旁显示小菜单，保留图标轨，点外部收起，切换入口无重叠。点账号、设置或通知条目，隐私政策从设置打开，菜单收起并居中呈现原生卡片，设置页按内容收紧，保留纵向滚动，关闭后原话题、侧栏和草稿仍在。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testNativeNavigationAndNotificationCenterInBothAppearances` 在宽屏等待其他派派的话题加载，切换派派并打开历史话题后，点铃铛和通知项进入卡片，重试成功后提示、空列表和铃铛标记同步更新。
- [人工必核] iPad 接入指针时悬停即开，斜跨空隙移入菜单不闪退，离开收起，支持键盘焦点。横竖屏和大字下验证菜单、通知处理、隐私及账号设置、保存和取消、按 Esc 退出；横向压窄或全屏打开信息时无重叠，回到设备、任务或会话保持原选择和滚动位置。设备、技能和 MCP 列表收放控件固定在原锚点，收起后原详情和选中项保留，非聊天页无派派栏。
- [自动] `PaiCoTests/HostSetupTests/testChatIdentity` 与 `PaiCoTests/PaiCoTests/testLinearPaletteFollowsLightAndDarkAppearance` 核对浅深主题的列表、选中底和分隔线颜色。检查 1、2 和多项列表宽度稳定，派派、话题和设备整行浅色选中底 #EEF0F4、深色 #1D2026、圆角 7pt，文字略加粗，点击和焦点仍独立，左轨和正文同底，展开时右栏同底且仅左缘一条内缩细线，收起后无残线。核对横屏信息首行空白处的亮度变化，深色中文在线、浅色英文离线均不得有高反差横纹。用 `PaiCoUITests/PaiCoUITests/testInspectorMaterial` 实拍展开、滚动和重开，检查两侧内缘无正文透字，头像与收放按钮可操作。
