# 身份、账号安全与系统设置 · iOS / iPadOS

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，使用隔离测试目标 `PaiCoTests` / `PaiCoUITests` 执行。

- [实拍复核] `PaiCoUITests/PaiCoUITests/testTabletFocusMenu` 与 `testTabletAvatarMenuAccountAndCancelLogout` 在 iPad 检查头像菜单仅含账号、设置两项，无个人资料、分隔、右箭头或直接退出。账号直达账号中心，保留获授权的账号扩展、联系方式、令牌与退出确认，取消不退出。偏好设置显示语言、外观与字号两行，关于分组显示派派协作与隐私政策，点派派协作检查更新，返回保留会话与草稿。手机「我的」扩展首行是任务。
- [自动] `PaiCoTests/PaiCoTests/test686SystemZoneSync` 验证 iOS/iPadOS 自动差异同步系统时区且 `profile.updated` 不触发反写。
- [自动] `PaiCoTests/AppUpdateTests` 验证客户端更新状态解析、双通道比较与手动确认门禁。
- [实拍复核] `PaiCoUITests/PaiCoUITests/testAccountSignOutAndDeletionSafety` 与 `testAccountDeletionPhrase` 采集 iPhone / iPad 深浅截图，确认退出与注销分区清晰、错短语禁用提交。
- [实拍复核] `PaiCoUITests/PhoneAuthUITests/testLinkAndChangePhoneWithCodes` 确认联系方式已验证值无多余圆点、长值单行省略且保留无障碍状态。
- [人工必核] 在真机或隔离模拟器完成退出登录后触发系统返回手势并切后台重入，确认停留在登录页且不闪现受保护会话或旧账号资料。

## Token 用量显示

- [自动] `PaiCoTests/AccountUsageTests/testTransientRecovery` 验证 502 后自动恢复、请求合并、保留成功快照与撤权清理。重连和回前台后重新读取可见统计。

- [自动] `PaiCoTests/AccountUsageTests` 和 `PaiCoTests/TokenUsageTests` 验证账号用量、空值与溢出保护，按原数汇总和排序。独立页在前台首次加载和刷新均须实际读到合成数据。999 保留整数，1000、1050、999949、999950、1050000 依次显示 1.0K、1.1K、999.9K、1.0M、1.1M，大值仍用 M。
- [实拍复核] `AccountUsageTests/testProfileAndDetails` 与 `TokenUsageTests/testUsage` 在 iPhone、iPad 逐张核对中英文深浅主题，累计、周期总量、对话、执行、派派、设备和长模型名对应数字完整，额度不缩写。

## 登录设备名额

- [自动] `PaiCoTests/SeatAdmissionTests`、`PaiCoTests/SeatLoginTests` 和 `testInitialSnapshotRecoveryAndSessionBoundary` 验证身份非法拒绝、无名额字段和初始已准入兼容、待准入只请求身份及名额、业务 423 回读身份且不重发、带认证的首帧、前台恢复、冲突回读、同次准入幂等、忙机等待、取消失败与重试、跨次迟到和旧端退出。
- [实拍复核] `SeatLoginTests/testScreens` 在 iPhone 和 iPad 逐张检查中英文深浅外观、窄屏与分栏布局、最高档直达选择、等待态和安全区，底部取消登录完整可见，列表最后一行可达且推荐顺序不变。2 台无扩展时保留设备选择，4 台挂接扩展后显示升级权益与入口。检查插画中心的派派图像已加载，设备列表仅取席位快照。
- [人工必核] 隔离账号联调正式订阅入口、关闭、升级确认回读与旧回调隔离。普通返回与确认页取消不结束登录，取消登录关闭流并撤销原凭据。忙机任务完成后及空闲换入只进入一次真实工作台，原设备被替换后停止重连并提示。
- [自动] `SeatAdmissionTests/testDeviceOrderAndWaiting` 和 `SeatAdmissionTests/testMalformedSnapshots` 验证忙机等待后迟到的普通待登录快照不恢复选择，超过三条推荐、重复或空白设备编号不展示，空白登录编号即使有准入回执也不启动工作台。
- [自动] `SeatAdmissionTests/testSubscriptionRequests` 验证待准入时订阅请求默认拒绝，仅允许静态注册的精确方法和路径。错误方法、相似路径、跨源地址、路径别名、查询和片段不得放行，取消后拒绝迟到响应。

- [实拍复核] `InviteRegistrationTests/testScreens` 验证码和外部身份登录后才显示邀请码，检查深链预填、错码重试、取消、过期、领码、复制与停用记录，按手机和平板分别核对深浅主题及键盘边界。
