# 工作台、派派成员、实时同步与通知 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，须分别在手机竖屏与平板双形态验收，不可用平板替代手机窄屏。

- [人工必核] #1178 Android 搜索、常用表单输入和提示、手机派派与任务列表主标题按 16/24 sp 排版，按钮标签 14/20 sp。窄屏叠加大字，核对搜索清空、输入聚焦、长标题与行尾菜单独立可点，任务标题仍最多两行。
- [自动] `WorkspaceLayoutTest` 只按扣除安全区后的可用宽度分栏。普通字号 613 dp 单栏、614 dp 并排（轨 50、列表 204、含内边距正文 360）。669、834、1000 dp 对照 50/204、56/236、60/256，510 dp 单栏。大字提高最小可读宽度，短窗及键盘高度不改变模式，竖向和横向铰链不跨栏。核验浅深色外壳和选中态令牌。
- [实拍复核] `SessionTabsUiTest#tabletResizeKeepsConversationAndDraft` 与 `#adaptiveChatWindow` 逐图核对长标题、深浅色、键盘、大字、列表收放、宽窄往返和折痕避让。收放重排正文，无抽屉或遮罩。详情仅一份，普通字号 1100 dp 起可开合右栏，614–1099 dp 居中弹窗，更窄底部面板，跨尺寸保持当前页；返回或下滑关闭后核对所选派派、话题、草稿、阅读位置与跟随最新。
- [人工必核] 折叠真机在对话、任务、设备和搜索页展开再合拢，核验窄窗为手机路由、底栏随详情显隐，内屏菜单可切页，铰链不盖住操作，草稿与阅读位置、返回路径不变，切换尺寸不重复请求。横屏切到系统三键导航，右侧导航栏不挤窄左轨热区。
- [自动] `HostFlowUiTest#paiLifecycle` 重试初始化后断流，实时快照失效，保留已确认的初始化状态和「正在配置派派…」，无操作入口。重连确认就绪后进入该派派的主会话，核对英文深色模型摘要，再验证删除流程。
- [自动] `HostSyncTest.foregroundResumeCache` 与 `HostSyncTest.stableDisplayDuringReconnect` 验证回前台与重连期间缓存原位更新、不闪烁、撤权即清。
- [自动] `PushIntegrationTest` 验证通知点击后在 SSE ready 竞态下准确路由回原 `session_id` 并拉取最新回复。
- [自动] `GatewayIntegrationTest` 在独立本机栈结合 `tests/fixtures/chat/chat-queue-device-fixture.go` 验证新账号 Host v1 绑定、首派创建与同意图重放。手机和每台模拟电脑分别登录，复用同一设备时才恢复原登录。普通派派带用途和幂等键创建，等初始化完成后编辑。删除技能后仍能上传并回读附件。撤销默认执行配置后，旧卡返回 409 并过期，不派发任务。重新发起再确认，按新设备配置执行。没有未完成任务时可删除最后一位派派。
- [自动] `SoftAvatarCatalogTest.allRealAssetsAndMappingsAreComplete` 解码两种尺寸，旧名仍命中同一头像，停用款只读。
- [实拍复核] `MemberProfileUiTest#rotateAvatarEditor`、`SidebarB2UiTest#busyLightAndDark` 与 `PaiInformationUiTest#phonePaiInformation` 采集手机和平板深浅截图，核对转屏头像编辑、侧栏对齐与派派信息页。手机、平板与折叠屏切换宽度时，技能和连接器空态与已有绑定均用无框同色「＋ 新建 / New」，窄屏大字完整。确认具体读屏名称、至少 48dp 热区、忙时技能禁用、技能选择和连接器菜单。
- [实拍复核] `LauncherAssetsUiTest` 在手机和平板密度下核对三只彩色水母分离、单色伞盖空心与双眼实心。
- [人工必核] 在 Android 最低支持版本与当前版本实机或隔离模拟器核验从首次接入到首聊、同号另端免刷新与跨端头像更新回读。
- [实拍复核] `SessionTabsUiTest#primaryRailSelection` 与 `#widePaiDetailsToggleUsesLocalizedAccessibilityLabels` 在平板按搜索、对话、设备、任务、技能、MCP 服务依次核对位置与实际入口，通知在头像上方。逐图核对深浅中英、切页、居中详情弹窗、完成和系统返回。状态栏、左轨、对话同白或同深底，保留页内画布和会话选中，右栏默认收起，打开后只在左缘显示浅竖线，收起时不留线和空位。左轨仅当前项浅灰底加粗线框，无侧线，读屏选中且触区至少 48dp。
- [实拍复核] `SessionTabsUiTest#adaptiveChatWindow` 在手机和窄分屏逐图核对原生底栏及进入聊天时隐藏，返回恢复，无左轨、灰底或圆角。
- [自动] `NotificationCenterTest.primaryRoutesAndDetailNavigation`、`SchedulesTest` 验证第三项为通知，搜索、任务列表、定时任务与聊天详情隐藏底栏，平板沿用左轨。
- [实拍复核] `GlobalSearchUiTest#lightChinese`、`GlobalSearchUiTest#darkEnglish` 逐图检查手机对话首页右上搜索、加号顺序，搜索自动聚焦、键盘、筛选、结果跳转与返回恢复。核对底栏第三项通知的绿色待处理点、独立页面的真实列表，打开不误清，处理后消失。英文窄屏大字放不下 Notifications 时改用 Alerts，页标题和读屏仍是 Notifications；宽屏仅在左轨头像上方显示铃铛。
- [实拍复核] `GlobalSearchUiTest#foldResizeKeepsSearchAndPosition` 逐图核对搜索跨宽窄窗口、任务返回与铰链避让。切换 613/614 dp 时同一次搜索只请求一次，筛选、列表位置与返回页面不变。
- [实拍复核] `GlobalSearchUiTest#lightChinese`、`#darkEnglish`、`#emptyWorkspace` 检查手机「我的 → 扩展」首行任务与原列表「待你处理」状态一致，空态无提示，打开后不清除；详情返回保留筛选与滚动，列表再返回我的，宽屏不重复展示。
- [实拍复核] `GlobalSearchUiTest#foldResizeKeepsSearchAndPosition` 在任务与通知页跨 613/614 dp 逐图检查列表、所选项和返回路径，展开后「我的」不再重复任务、技能和 MCP。
- [自动] `TaskCodesUiTest#taskTabs`、`Stage4ScheduleUiTest#phoneAndTabletScheduleManagement` 检查任务和定时任务往返、原会话定位；`PushIntegrationTest` 和 `HostSyncTest.readCannotReturnAfterLogoutOrUseCache` 覆盖冷启动、重连及退出后旧会话不可复用。
- [实拍复核] `HostFlowUiTest#settingsRevokeExtensionsWithoutRedirectingFiles` 检查无用量卡与收回账号扩展后任务行仍在；`HostFlowUiTest#restoredTaskDoesNotCoverHomeLink` 冷启恢复后从任务详情接收首页深链，不残留遮挡。前台重连保留任务筛选，退出并切号后无旧账号任务状态。
- [实拍复核] `GlobalSearchUiTest#shortRailWithKeyboard` 横屏短窗弹出软键盘，铃铛和头像固定在键盘上方并完整可点，上方六项可滚动访问，无重叠、遮挡。
- [实拍复核] `GlobalSearchUiTest#rotateTaskDetail` 在手机任务详情横竖旋转，核对同一详情、列表滚动位置及「我的」选中；转横后按可用空间决定左轨显隐。
- [实拍复核] `HostFlowUiTest#concreteChatModel` 逐图核对派派信息页继承、改选及设备回退后的模型、强度与速度。显示和读屏均无渠道、图标占位或前置分隔符，窄屏允许换行。建派仅选设备，不增加模型设置。

- [实拍复核] `SessionTabsUiTest#railOverlay` 检查平板左下通知与我的悬停即弹出小菜单，移入菜单不消失，指针移动至菜单外部工作台空白后自动收起，核对切换入口、Esc、外部点击与触屏点按。菜单不隐藏图标、不虚化工作台。普通项点开后菜单消失，平板头像菜单仅账号、设置，通知、设置和账号中心为居中卡片，关闭后保留话题、草稿和侧栏。卡片遮挡时两会话收到消息均未读，关闭后只确认当前会话已读。`TopicsUiTest#navigation` 在折叠内屏核对通知菜单不跨铰链。`NotificationNavigationUiTest#deletionNoticeAndPrivacyBrandInBothLanguages` 核对中英深浅色的通知重试、忽略及手机独立页。

- [自动] `WorkspaceLayoutTest.inspectorFitsAfterReservingChatAndList` 检查 1099/1100 dp 边界。大字或折痕使右侧空间不足时，先退为居中弹窗，再按轨、列表与正文最小宽度退为手机导航。收起列表不改变模式。
- [自动] `WorkspaceLayoutTest.resourceListSharesChatWidthAndReservesDetailSpace` 检查宽窗列表与对话同宽，614 dp 临界宽度仍给详情保留至少 360 dp。
- [实拍复核] `SessionTabsUiTest#resourcePanels` 和 `#foldDeviceKeepsDetail` 检查平板设备、技能与 MCP 列表采用同款浅灰或对应深底及选中反馈，无边框、投影和分栏竖线，收放按钮锚点固定，收起后不遮详情，展开后保留列表位置、所选项目及设备操作上下文，窄窗保持原生返回。
- [实拍复核] `SessionTabsUiTest#sparseWorkspace` 对照平板 1、2、4 个派派和设备。左列表与标题共用不透明底（浅色 #F8F9FB，深色 #101114）、16 dp 圆角，派派、话题和设备整行选中底 #EEF0F4 或 #1D2026、7 dp 圆角，标题加深加粗，无竖条、描边和阴影，保留独立悬停和键盘焦点反馈，配合 `TopicsUiTest#navigation` 核对多话题，内容增减不改变列表与正文位置。
