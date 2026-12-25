# 身份、账号安全与系统设置 · iOS / iPadOS

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，使用隔离测试目标 `PaiCoTests` / `PaiCoUITests` 执行。

- [自动] `PaiCoTests/PaiCoTests/test686SystemZoneSync` 验证 iOS/iPadOS 自动差异同步系统时区且 `profile.updated` 不触发反写。
- [自动] `PaiCoTests/AppUpdateTests` 验证客户端更新状态解析、双通道比较与手动确认门禁。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testAccountSignOutAndDeletionSafety` 与 `testAccountDeletionPhrase` 采集 iPhone / iPad 深浅截图，确认退出与注销分区清晰、错短语禁用提交。
- [实拍复核] `PaiCoUITests/PhoneAuthUITests/testLinkAndChangePhoneWithCodes` 确认联系方式已验证值无多余圆点、长值单行省略且保留无障碍状态。
- [人工必核] 在真机或隔离模拟器完成退出登录后触发系统返回手势并切后台重入，确认停留在登录页且不闪现受保护会话或旧账号资料。

## Token 用量显示

- [自动] `PaiCoTests/AccountUsageTests` 和 `PaiCoTests/TokenUsageTests` 验证账号用量、空值与溢出保护，按原数汇总和排序。独立页在前台首次加载和刷新均须实际读到合成数据。999 保留整数，1000、1050、999949、999950、1050000 依次显示 1.0K、1.1K、999.9K、1.0M、1.1M，大值仍用 M。
- [实拍复核] `AccountUsageTests/testProfileAndDetails` 与 `TokenUsageTests/testUsage` 在 iPhone、iPad 逐张核对中英文深浅主题，累计、周期总量、对话、执行、派派、设备和长模型名对应数字完整，额度不缩写。
