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
- [实拍复核] `SessionTabsUiTest#foldInspectorRoundTrip` 在 1280×800dp 依次模拟外屏、内屏和窄窗。右栏展开时往返，逐图核对详情单页与并排布局、记录标签、阅读位置、草稿和原生返回层级，连接器只加载一次。外屏已返回列表时展开再合拢仍停在列表。用 `#tabletResizeKeepsConversationAndDraft`、`#rotateOpenChat` 逐图核对横竖屏、分隔铰链、键盘焦点与输入区不越界。
- [人工必核] 用真实折叠机在编辑草稿、浏览历史和展开信息时折叠并展开，检查系统姿态上报、内外屏交接、手势导航和键盘，外屏与同尺寸手机布局一致，返回会话不重发请求。

## 会话标题

- [实拍复核] 用 `SessionTitleUiTest#darkEnglish` 的 360 dp 手机和 1.3 倍字号复核 Feishu 来源与派派名分行可见，顶栏更多菜单不能把派派名挤成单个省略号。
- [自动] 在 Android 工程运行 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.SessionTitleTest`，核对首尾去空白、换行、组合表情按码点计数、1/60/61 边界、未改动禁保存、未创建和删除中的会话无入口。重生成后可撤销，取消、手改、关闭时回环服务读到断开，迟到结果和身份变化不能回填。生成只发空对象，保存只发标题，两者不重放，错误保留输入。
- [实拍复核] 用 [隔离包](../../../apps/mobile/android/README.md#定向截图) 分别运行 `SessionTitleUiTest#lightChinese`、`SessionTitleUiTest#darkEnglish`，以可见快捷会话和另一条待处理会话为样本，手机和平板逐张核对列表长按不跳转、原生顶栏、单行输入、计数与键盘无遮挡，生成时橙环和取消清晰，候选可微调，冲突保留输入和最新标题，保存后仍在原会话。
- [人工必核] 以隔离账号从列表长按、记录菜单、当前会话更多、平板后台标签长按编辑，检查 TalkBack 动作和播报、窄屏大字和中文输入法选词。另端改名后核对同步原位刷新，显式覆盖前不写入；删除、撤权或换账号后旧请求不可写回。比较消息、未读、滚动、草稿、标签及顺序均不变。
