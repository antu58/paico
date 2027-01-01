# 身份、账号安全与系统设置 · Android

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，使用隔离测试包 `.uitest` 与独立 `runId` 采集截图。

- [自动] #1178 `PhoneAuthUiTest#narrowCodeAndCountdown` 用隔离回放核对 320 dp 窄屏、135% 字号下手机号与区号各自可点，英文倒计时不溢出，六位输入可提交。
- [自动] #1178 `PhoneAuthUiTest#doubleSizePhoneAndCountdown` 在 320 dp、200% 英文字号下从号码中间插入一位，光标移到末尾后转去输入验证码。失焦后核对区号、完整号码首尾都可见，保留系统字号、电话键盘完成动作和倒计时。
- [自动] #1178 `PhoneNumberTest#rejectedEditsAndBlurDoNotChangePhone` 和 `PhoneAuthUiTest` 的 `narrowPhoneNewline`、`doubleSizePhoneNewline`、`doubleSizePhoneEnter`、`phoneCrLfPaste` 对照普通输入。号码末尾拒绝换行后按完成，发送模拟验证码，点 Code 切焦，原号码和验证仍有效，能输入六位验证码。真改号或切换区号后验证失效，倒计时不重置。
- [人工必核] #1178 设置主项用 16/24 sp，长值可换行。切换四档后核对外观预览和双方正文，再恢复标准档。
- [自动] #1178 `ChatReplyUiTest#messagePreviewTextScale` 核对预览双方字号、行高和特大档恢复标准档。
- [自动] `AuthRenewalTest.rejectedChatDoesNotRefreshAndReplay` 与 `SystemZoneTest` 验证鉴权 401 不盲目重放写请求，系统时区仅差异上报。
- [自动] `AppUpdateTest` 验证更新通道判定与版本比较契约。
- [自动] `NotificationCenterTest#tabletMenuRoutesAndPrivacyBackStaySeparateFromPhoneNavigation` 验证平板用户菜单只有账号、设置，手机导航保持不变。
- [实拍复核] `SessionTabsUiTest#railOverlay` 和 `TransferSettingsUiTest` 逐图核对平板左下只留账号、设置，悬停和触控均可直达。设置页可滚动，可进入「语言」「外观与字号」和关于详情。点派派协作查看版本与更新，无重复头像和退出入口。退出取消保留账号页；返回工作台保留会话、草稿和侧栏。
- [实拍复核] `AccountSafetyUiTest` 与 `PhoneAuthUiTest#linksAndChangesPhoneAfterExistingContactVerification` 在手机与平板采集深浅截图，确认退出/注销边界与手机号换绑状态无截断。平板左下菜单点账号直达账号中心，退出需确认，取消后仍在账号页且账号仍登录，设置、账号中心卡片可独立关闭。
- [实拍复核] `TransferSettingsUiTest#preloginUpdateGate` 与 `TransferSettingsUiTest#updateNotificationsAndBetaPreference` 以当前构建号为基线，核对登录前强更门禁与正式、测试版先后胜出。手机可忽略更新通知，平板从通知详情返回后保留更新。
- [人工必核] 在真机或隔离模拟器执行退出登录并按系统返回键，确认不可回到受保护工作台且进程重开后保持未登录状态。

## Token 用量显示

- [自动] `AccountUsageTest/aConfirmedReadIsReusedUntilNewUsageOrReconnect`、`HostFlowUiTest#accountUsage` 核对同一登录下往返页面、切换周期和权限复核不重取成功结果。收到用量变更或通知连接重新就绪后，当前展示项各补读一次。失联时保留同账号成功值，旧请求迟到和撤权后不能回填。

- [自动] `AccountUsageTest`：瞬时 502、断网按退避重读，失败不占用成功缓存；离开、撤权或切号不接收迟到读数。

- [自动] `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.AccountUsageTest --tests com.paico.mobile.TokenUsageTest` 验证原数汇总、空值与溢出保护。999 保留整数，1000、1050、999949、999950、1050000 依次显示 1.0K、1.1K、999.9K、1.0M、1.1M，大值仍用 M。
- [实拍复核] `HostFlowUiTest#accountUsage` 与 `TokenUsageUiTest#usage` 在手机和平板逐张核对中英文深浅主题，累计、周期总量、对话、执行、派派、设备和长模型名对应数字完整，额度不缩写。账号卡位于头像和手机「扩展」或平板账号中心「退出登录」之间，撤权后不留占位。

## 登录设备上限

- [自动] `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.SeatLoginTest` 校验合法身份与存量无席位、待登录隔离、423 两种字段不重试业务、Android 请求标识、不缓存、服务端推荐顺序、换机确认、忙机等待、首帧与断流恢复、前台补读、同次激活去重、取消后迟到回执、原凭据重试与 401/409 分支（409 后退出失败仅允许原次重试）、被退出后停流。
- [实拍复核] `SeatLoginUiTest` 在隔离手机、平板分别核对中英文深浅主题，测试 Activity 与主入口同步两条系统栏的明暗，合成升级槽与无槽样例单独标明。品牌插画与权益完整，短屏操作栏不压正文或系统栏，推荐与其他组有序且无总数角标，最高档直接进入列表且能滑至末项，低档从列表返回及关闭确认均不提交，等待页明确任务不中断，全宽取消可达。未注入升级入口时仍可选设备和取消，注入后关闭不激活，确认只触发回读，迟到确认无效。
- [人工必核] 独立网关完成登录，核对待登录时未注册设备、未监听通知、未进入工作台；确认空闲设备或忙机自然结束、正式订阅确认后只启动一次真实工作台，旧端提示退出并停连。后台恢复、断线、取消失败重试、重登和切换账号均不串用旧登录结果。
- [自动] `SeatLoginUiTest#seatPostIsNeverReplayed` 在设备上验证席位 POST 遇到 503 与 Retry-After: 0 只发送一次。
- [自动] `SeatLoginTest` 用合成请求验证发行版静态授权默认为空，仅精确匹配大写方法和规范绝对路径；错误方法、前后缀、查询、片段、路径别名、跨源和取消后晚到回执均拒绝。
- [实拍复核] `SeatLoginUiTest#subscription` 确认注入槽从宿主 ViewModelStore 取得同一 AppModel，关闭返回原页、重新打开后确认只回读席位，页面不混入工作台主机。
- [自动] `SeatLoginTest#seatPostIsNeverReplayed` 验证席位写入收到带立即重试提示的 503 时只发送一次。订阅确认也走禁止重放的网络通道，已准入会话的常规请求不依赖待登录界面。

- [实拍复核] `InviteRegistrationUiTest#login` 和 `InviteRegistrationUiTest#account`。在隔离测试包打开邀请深链，核对登录页、验证码或外部身份验证后的邀请输入、错码重填和系统返回，确认账号内复制、用尽与收紧记录在深浅色、宽窄屏可达。
