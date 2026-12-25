# 设备节点、托管智能体、工作文件夹与本机密钥 · iOS / iPadOS

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，移动端不运行本机托管 CLI，重点核对远端查看、密钥与授权原卡。

- [自动] `PaiCoTests/HostWorkspaceTests/testNodeProgressKeepsDisplayWithoutReusingGrants` 与 `ModelSettingsTests/testDeviceModelsSurviveSiblingChangeWithoutReusingAuthorization` 验证进度刷新不闪确认中、同号他机上下线不撤销当前授权。
- [自动] `PaiCoTests/DeviceSecretsTests/testSecureFieldAndRevocation` 与 `DeviceStorageTests/testConfirmedReadingDuringUpdates` 验证密钥输入框保持与失权清场、存储分盘读数稳定。
- [实拍复核] `PaiCoUITests/DeviceSecretsUITests/testDeviceSecrets` 与 `DeviceToolsUITests/testManagedAgentMenu`、`testManagedLogin` 在 iPhone 与 iPad 核对密钥单行添加、智能体菜单与登录状态。
- [实拍复核] `PaiCoUITests/WorkingFolderGrantTests`、`PaiCoUITests/PaiCoUITests/test667AgentHelp` 与 `testManualClientUpdate`、`testCodexResetCardsAfterDefaultInBothThemes` 核对流式文件夹授权原卡、帮助浮层、手动更新与重置卡。
- [人工必核] 在 iPhone 与 iPad 分别确认切换账号或节点离线后，设备详情内环境变量、待确认模型草稿与授权操作立即禁写并清场。
