# 会话对话、排队打断、引用待答、附件与画布 · iOS / iPadOS

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，重点覆盖流正文隔离、长历史键盘交互与跨日刷新。

- [实拍复核] `PaiCoTests/PaiCoTests/testChatWindowContinuity` 与 `PaiCoUITests/PaiCoUITests/testCompactInspectorBack` 逐图核对 iPad 同窗宽窄往返、窄窗独立信息页返回，确认当前会话、在读历史消息和草稿保留，列表、聊天和并排信息栏共用一处左上圆角，收起左轨后不留缺口。
- [自动] `PaiCoTests/WorkspaceDeltaStreamTests/testBodyOnlyDeltasDoNotPublishWorkspace` 与 `testDeviceWork` 验证连续 100 个流正文增量不触发工作台重刷、设备执行期无空头像与三点占位。
- [自动] `PaiCoTests/ChatReplyTests/testRetryAndAdmission`、`test710KeyLookupAndLegacyPaging` 与 `testEarlyAdmissionKeepsNewDraft` 验证精确查键对账、401 不重放及迟到回执不清除同文新稿。
- [自动] `PaiCoTests/ModelSettingsTests/testFastIcon`、`testModelBrand` 与 `HostSetupTests/testConcreteChatModel` 验证八品牌矢量标与快速闪电显示契约。
- [自动] `PaiCoTests/PaiCoTests/testSendKeepsRichHistoryVisibleUntilFirstToken` 与 `testLocalMessageDates` 验证 48 条混排长历史发送零白屏及本地跨日时间规则。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testInlineInspector` 与 `testPaiDetailsHistoryNavigation` 逐图核对旋转后草稿、键盘上方流式尾行及历史选中态，点击聊天不收起并排栏。
- [人工必核] iPad 分屏连续拖动跨过两档宽度，放大字号，接收长回复并切后台再返回；核对会话、在读消息、焦点和草稿保留，硬件键盘与旁白可返回。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testReplyDraftLight`、`testReplyDraftDark`、`test710ResendConfirmation`、`testExecutionCardActions` 与 `test652SendFromHistoryWithKeyboard` 在 iPhone 竖屏与 iPad 横屏确认引用草稿、红叹号对齐、展开触区与软键盘下翻历史后流尾可见。
- [实拍复核] `PaiCoTests/MessageResourceTests` 单选 `testMoveRetryThenConfirm` 及联调 `testLoopbackDownload` / `testLoopbackCancel`，核对资源版本号递增与回读一致。
- [人工必核] 在真机跨午夜保持会话打开及切后台返回，分别确认消息日期标签按本地时区刷新且不丢输入草稿。
