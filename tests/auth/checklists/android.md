# 身份、账号安全与系统设置 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，使用隔离测试包 `.uitest` 与独立 `runId` 采集截图。

- [自动] `AuthRenewalTest.rejectedChatDoesNotRefreshAndReplay` 与 `SystemZoneTest` 验证鉴权 401 不盲目重放写请求，系统时区仅差异上报。
- [自动] `AppUpdateTest` 验证更新通道判定与版本比较契约。
- [实拍复核] `AccountSafetyUiTest` 与 `PhoneAuthUiTest#linksAndChangesPhoneAfterExistingContactVerification` 在手机与平板采集深浅截图，确认退出/注销边界与手机号换绑状态无截断。
- [实拍复核] `TransferSettingsUiTest#preloginUpdateGate` 与 `TransferSettingsUiTest#updateNotificationsAndBetaPreference` 确认登录前强更门禁与测试版通道开关表现正常。
- [人工必核] 在真机或隔离模拟器执行退出登录并按系统返回键，确认不可回到受保护工作台且进程重开后保持未登录状态。
