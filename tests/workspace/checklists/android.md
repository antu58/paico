# 工作台、派派成员、实时同步与通知 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，须分别在手机竖屏与平板双形态验收，不可用平板替代手机窄屏。

- [自动] `HostSyncTest.foregroundResumeCache` 与 `HostSyncTest.stableDisplayDuringReconnect` 验证回前台与重连期间缓存原位更新、不闪烁、撤权即清。
- [自动] `PushIntegrationTest` 验证通知点击后在 SSE ready 竞态下准确路由回原 `session_id` 并拉取最新回复。
- [自动] `GatewayIntegrationTest` 在独立本机栈结合 `tests/fixtures/chat/chat-queue-device-fixture.go` 验证新账号 Host v1 绑定、首派创建与同意图重放。
- [实拍复核] `MemberProfileUiTest#rotateAvatarEditor`、`SidebarB2UiTest#busyLightAndDark` 与 `PaiInformationUiTest#phonePaiInformation` 采集手机和平板深浅截图，核对转屏头像编辑、侧栏对齐与派派信息页。
- [实拍复核] `LauncherAssetsUiTest` 在手机和平板密度下核对三只彩色水母分离、单色伞盖空心与双眼实心。
- [人工必核] 在 Android 最低支持版本与当前版本实机或隔离模拟器核验从首次接入到首聊、同号另端免刷新与跨端头像更新回读。
