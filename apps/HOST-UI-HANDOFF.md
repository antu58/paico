# 原生 Token 统计未核销项

用量摘要尚未验证能等价覆盖按派派、设备和模型分组的明细、今日／7 日／30 日切换、独立统计页及刷新行为。保留以下实现与回归，默认工作台不因这些保留项发起统计请求。

- Apple 保留 `PaiCo/TokenUsage.swift`、`PaiCoApp.swift` 的 `TokenUsageCard`、`AppState.usageQuery`、`usageRefresh` 和 `PaiCoTests/TokenUsageTests.swift`。
- Android 保留 `TokenUsage.kt`、`MainActivity.kt` 的预览入口、`Workspace.kt` 的统计请求、`usageRefresh`、`TokenUsageTest.kt` 和 `TokenUsageUiTest.kt`。
