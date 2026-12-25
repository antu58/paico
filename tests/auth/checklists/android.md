# 身份、账号安全与系统设置 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，使用隔离测试包 `.uitest` 与独立 `runId` 采集截图。

- [自动] `AuthRenewalTest.rejectedChatDoesNotRefreshAndReplay` 与 `SystemZoneTest` 验证鉴权 401 不盲目重放写请求，系统时区仅差异上报。
- [自动] `AppUpdateTest` 验证更新通道判定与版本比较契约。
- [实拍复核] `AccountSafetyUiTest` 与 `PhoneAuthUiTest#linksAndChangesPhoneAfterExistingContactVerification` 在手机与平板采集深浅截图，确认退出/注销边界与手机号换绑状态无截断。
- [实拍复核] `TransferSettingsUiTest#preloginUpdateGate` 与 `TransferSettingsUiTest#updateNotificationsAndBetaPreference` 确认登录前强更门禁与测试版通道开关表现正常。
- [人工必核] 在真机或隔离模拟器执行退出登录并按系统返回键，确认不可回到受保护工作台且进程重开后保持未登录状态。

## Token 用量显示

- [自动] `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.AccountUsageTest --tests com.paico.mobile.TokenUsageTest` 验证原数汇总、空值与溢出保护。999 保留整数，1000、1050、999949、999950、1050000 依次显示 1.0K、1.1K、999.9K、1.0M、1.1M，大值仍用 M。
- [实拍复核] `HostFlowUiTest#accountUsage` 与 `TokenUsageUiTest#usage` 在手机和平板逐张核对中英文深浅主题，累计、周期总量、对话、执行、派派、设备和长模型名对应数字完整，额度不缩写。账号卡位于头像和手机「扩展」或平板「通用」之间，撤权后不留占位。
