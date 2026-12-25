# 会话对话、排队打断、引用待答、附件与画布 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，须分别核验手机竖屏/横屏与平板形态。

- [自动] `LocalChatTurnsTest.exactAdmissionAndLegacyPaging` 与 `SyncDeltaTest.deviceWork` 验证原会话原键对账、分页互斥及思考占位边界。
- [自动] `ModelPickerTest#fastIcon` 与 `SessionTabsTest.fourRingStatesUseCorrectPrioritySweepAndThemeColors` 验证速度档位闪电标与浅深主题状态环色值。
- [自动] `MessageResourcePreviewTest` 联调验证资源鉴权请求、旧版本 rev 冲突与回读一致。
- [实拍复核] `ChatReplyUiTest#pendingLight`、`ChatReplyUiTest#pendingDark`、`ChatReplyUiTest#failureLight`、`ChatReplyUiTest#deviceLight` 与 `ChatReplyUiTest#repeatMessageCopy` 采集截图核对五击防重、待答消退、单条失败原因与连续复制提示。
- [实拍复核] `UnusedSessionUiTest#optimisticSendFailureRetryAndTargetedRefresh`、`ReferenceReceiptUiTest#executionCardActions` 与 `RunningBookmarkUiTest#rotatePhoneSheet` 核对失败重发、展开执行卡与手机横屏运行浮层。
- [实拍复核] `MessageResourceUiTest` 单选 `retryMove` / `switchVersion` 并联调 `fixtureDownload` / `fixtureCancel`，核对保存长度与原卡更新。
- [人工必核] 在 20 会话、每会话 80 条混合消息的隔离样本下切换会话与连续输入，确认列表预览实时更新、不重排会话且无明显卡顿。
