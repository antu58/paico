# 设备节点、托管智能体、工作文件夹与本机密钥 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，分别在手机与平板验证深浅主题与窄宽布局。

- [自动] `HostSyncTest.nodeProgressKeepsDisplayWithoutReusingGrants` 与 `HostSyncTest.managedModelsKeepTheirGrantDuringSiblingUpdates` 验证下载进度不重挂视图且不复用旧代授权。
- [自动] `SecretsApiTest`、`AgentConfigurationTest.managedCLITransitions` 与 `StorageBreakdownTest` 验证密钥条件新增 409、托管 CLI 四态转换与多盘占比核算。
- [实拍复核] `HostFlowUiTest#deviceSecrets`、`ManageAgentsUiTest#managedCLI`、`DeviceToolsUiTest` 与 `ManagedLoginUiTest` 在手机与平板核对设备密钥空态/删空、智能体启停与工具授权界面。
- [实拍复核] `FolderGrantUiTest`、`NodeScreenUiTest#agentHelp667`、`NodeScreenUiTest#manualClientUpdate`、`StorageBreakdownUiTest#volumesAndQuota` 与 `CodexResetCardsUiTest` 核对工作文件夹流式授权、问号帮助、手动更新、存储与重置卡。
- [人工必核] 在真机或隔离模拟器核验两台同号设备同时在线时，仅目标设备离线/撤权清场且不影响另一台设备的模型显示与草稿。
- [实拍复核] `SessionTabsUiTest#foldDeviceKeepsDetail` 逐图核对同一台设备在平板分栏、外屏单页切换时不重新挂载工具区，返回列表后恢复手机底栏。
