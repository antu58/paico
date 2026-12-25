# 工作台、派派成员、实时同步与通知 · iOS / iPadOS

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，须分别覆盖 iPhone 竖屏窄布局与 iPad 分栏宽布局，不可互相替代。

- [自动] `PaiCoTests/PaiCoTests/testInitialSnapshotRecoveryAndSessionBoundary` 验证冷启身份/快照短断后保持工作台可见、自动补拉接续 SSE、换号取消旧请求。
- [自动] `PaiCoTests/HostWorkspaceTests/testForegroundResumeCache` 与 `testStableDisplayDuringReconnect` 验证前后台往返与三轮断连期间缓存零闪烁且不复用撤权态。
- [自动] `PaiCoTests/MobileExperienceTests/testNotificationClickCompletesOnMainAndRoutesAfterRestoreAndBusy` 验证通知点击抢先回前台 SSE ready 后仍准确定位原会话。
- [自动] `PaiCoTests/PaiCoTests/testAppIconAssetsAndBundleMetadata` 与 `testBrandIconFollowsColorScheme` 验证应用图标元数据与主题切换。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testSoftAvatarPickerThemeMatrix`、`testSidebarAlwaysVisibleComposeAndStatusAlignment` 与 `testEmptyPaiBindings` 在 iPhone 与 iPad 采集深浅截图，确认头像边缘、44pt 按钮热区及空绑定触区符合 DESIGN.md。
- [实拍复核] `PaiCoUITests/GlobalSearchUITests/testJumpToMessageInMiddleOfHistory` 确认历史搜索结果定位到中间消息且滚动位置正确。
- [人工必核] 在 iOS/iPadOS 最低支持系统（17.0）与当前系统分别核验首派创建、拍照编辑头像、取消保存与转屏重开无丢稿。
