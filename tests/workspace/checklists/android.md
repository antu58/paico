# 工作台、派派成员、实时同步与通知 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，须分别在手机竖屏与平板双形态验收，不可用平板替代手机窄屏。

- [自动] `WorkspaceLayoutTest` 覆盖手机与折叠外屏横放、平展内屏、599/600 dp 分屏、短窗和竖向/横向铰链。只有可用空间足够的平板或内屏显示左轨，分隔处不跨栏，手机对话、任务、设备、通知、我的五项底栏随详情显隐。核验浅深色外壳和选中态令牌。
- [实拍复核] `SessionTabsUiTest#tabletResizeKeepsConversationAndDraft` 逐图核对宽窄往返、双屏和桌面姿态下输入区与列表不跨铰链，选中会话和草稿不变。
- [人工必核] 折叠真机在对话、任务、设备和搜索页展开再合拢，核验外屏横竖均为手机路由、底栏随详情显隐，内屏菜单可切页，铰链不盖住操作，草稿与阅读位置、返回路径不变，切换尺寸不重复请求。横屏切到系统三键导航，右侧导航栏不挤窄左轨热区。
- [自动] `HostSyncTest.foregroundResumeCache` 与 `HostSyncTest.stableDisplayDuringReconnect` 验证回前台与重连期间缓存原位更新、不闪烁、撤权即清。
- [自动] `PushIntegrationTest` 验证通知点击后在 SSE ready 竞态下准确路由回原 `session_id` 并拉取最新回复。
- [自动] `GatewayIntegrationTest` 在独立本机栈结合 `tests/fixtures/chat/chat-queue-device-fixture.go` 验证新账号 Host v1 绑定、首派创建与同意图重放。
- [实拍复核] `MemberProfileUiTest#rotateAvatarEditor`、`SidebarB2UiTest#busyLightAndDark` 与 `PaiInformationUiTest#phonePaiInformation` 采集手机和平板深浅截图，核对转屏头像编辑、侧栏对齐与派派信息页。
- [实拍复核] `LauncherAssetsUiTest` 在手机和平板密度下核对三只彩色水母分离、单色伞盖空心与双眼实心。
- [人工必核] 在 Android 最低支持版本与当前版本实机或隔离模拟器核验从首次接入到首聊、同号另端免刷新与跨端头像更新回读。
- [实拍复核] `SessionTabsUiTest#primaryRailSelection` 与 `#widePaiDetailsToggleUsesLocalizedAccessibilityLabels` 在平板逐图核对深浅中英、切页及右栏开合。状态栏背后与左轨同底，白色工作区仅左上小圆角、右下贴边，保留页内画布和会话选中。左轨仅当前项浅灰底加粗线框，无侧线，读屏选中且触区至少 48dp。
- [实拍复核] `SessionTabsUiTest#adaptiveChatWindow` 在手机和窄分屏逐图核对原生底栏及进入聊天时隐藏，返回恢复，无左轨、灰底或圆角。
- [自动] `NotificationCenterTest.primaryRoutesAndDetailNavigation`、`SchedulesTest` 验证第四项为通知，搜索与聊天详情隐藏底栏，平板沿用左轨。
- [实拍复核] `GlobalSearchUiTest#lightChinese`、`GlobalSearchUiTest#darkEnglish` 逐图检查手机对话首页右上搜索、加号顺序，搜索自动聚焦、键盘、筛选、结果跳转与返回恢复。核对底栏第四项通知的绿色待处理点、独立页面的真实列表，打开不误清，处理后消失。英文窄屏大字放不下 Notifications 时改用 Alerts，页标题和读屏仍是 Notifications；宽屏仅在左轨头像上方显示铃铛。
- [实拍复核] `GlobalSearchUiTest#foldResizeKeepsSearchAndPosition` 逐图核对搜索跨宽窄窗口、任务返回与铰链避让。切换 599/600 dp 时同一次搜索只请求一次，筛选、列表位置与返回页面不变。
