# 身份、账号安全与系统设置 · 共通清单

[模块索引与各端清单](index.md) · [测试总索引](../index.md)

- [自动] #1057 `App.test.tsx` 核对设置与移动网页「我的」都从「派派协作」打开关于页，Web 只报网页版本，桌面端展示安装版本和构建号，关闭后仍能查看隐私政策。
- [实拍复核] `tests/auth/ui/settings-polish-browser.audit.cjs`、`PaiCoUITests/testDisplaySettingsWithoutAppIconPicker`、`DisplaySettingsUiTest#settingsKeepAppearanceButNotAnIconPicker` 核对手机我的和宽屏设置只列语言、外观与字号两项偏好。主页无预览，语言搜索 en、中文及无结果，选择后勾选唯一，跟随系统可恢复。手机「我的」保留头像、昵称和联系方式，已装配且获授权的用量与账号同卡独立可点，撤权无占位。扩展、偏好设置、关于各行只显示图标、标题和箭头，累计用量、语言、外观、字号和版本进详情查看。320 dp 手机和 320 CSS px 网页放大英文时可换行、不横向溢出，行高至少 48。外观切换和四档字号共用双向会话，返回不丢设置、桌面不叠弹窗。宽屏保留偏好摘要和关于行的实际版本，详情保留彩标。
- [实拍复核] #1057 `apps/web/src/components/Updates.audit.cjs`、`PaiCoUITests/testUpdateSettingsNavigation`、`TransferSettingsUiTest`：四端在偏好设置的「外观与字号」逐档切换消息字号，立即核对样例、双方正文与全文；重启保留，标准档可恢复。深浅色和窄屏下「关于 → 派派协作」品牌、版本构建号、检查与结果可读；登录前强更不依赖进入设置。
- [人工必核] 在支持手机号登录的端切换邮箱和手机号，验证区号选择、号码输入分别命中，读屏能区分，英文倒计时不溢出。再从账号中心手机号行分别检查未绑定、未验证与已验证。已验证仅显示单行值与箭头，读屏报告已验证。按账号已有权限展开绑定或更换，区号与号码分开。窄屏放大字体、键盘弹起后核对焦点、验证码倒计时、失败保留输入、取消与保存回读。

本清单覆盖跨端共通的身份契约、会话边界、时区同步与更新准入；各客户端差异行为见模块索引登记的分端清单。

- [自动] `TestDeletedAccountFencesBackgroundWork` 注销后待发结论清空，重放不恢复。
- [自动] `tests/auth/api/verify_refresh.py` 在独立本机栈验证访问令牌刷新、过期拒绝与跨用户会话隔离，不泄漏原令牌。
- [自动] `TestRegionalWorkspace` 系统时区仅在差异变化时上报，时区变化通知在线主机，相同值不重发全量主机同步或 `profile.updated` 事件，已建定时任务保留原时区。
- [自动] `TestLosAngelesScheduleTransitions` 跨夏令时切换窗口下定时任务按既有原时区正确计算下次触发时刻。
- [自动] `apps/web/src/api/systemZone.test.ts` 验证时区同步并发去重、换号与失败恢复以及回读不反写。
- [自动] `apps/web/src/api/browserUpdates.test.ts` 校验双通道版本比对、同版本构建号优先序及乱序/部分失败处理。
- [人工必核] 候选真实 SSO 管理员可进入规范后台；仅一次性隔离账号可验证注销成功且只提交一次，旧会话立即失效。
- [人工必核] 四端分别进入工具箱智能体和 GitHub 授权，点击遮罩、Esc、系统返回或下滑均不关闭；仅显式取消退出。切后台、断流或进度刷新不误关，取消后旧回包不重开，成功后稳定父视图仅提示一次。
- [人工必核] 账号中心退出后旧会话失效；注销必须精确输入当前语言确认短语，取消、空值、错字均零提交。用访客、普通账号、退出后的浏览器直达 `/operations`、尾斜杠、子路径和私有资源，均直返同正文 404，无 Location、no-store。

- [自动] `go test -race -count=1 ./server -run '^TestSeat'` 启用席位时按可信会话族串行计数，同族多标签与桌面节点去重；仅 PAT 和托管云不占位（两台实体在线同时运行一台托管云，used 仍为 2、已登录端正常，候选没有云设备），缺头、伪造头、满额业务、通知、推送、节点、续票和远程一次票拒绝，未启用不改变准入。
- [自动] `go test -race -count=1 ./server -run '^TestSeat'` 推荐只含有效空闲占位，离线移动/Web、在线移动/Web、离线桌面依次按最久未用取三；直换和排空只吊销选中族，幂等回执，升级及三页取消恢复旧机且迟到回执无效；掉线预约超时恢复，释放与重登通知不串代。

## 满额登录与会话隔离

- [人工必核] Web 同浏览器多标签、桌面、手机和平板分别用隔离登录验证，先核身份再进工作台。无席位字段兼容旧服务，非法身份不启动，待接入时无工作台、设备注册、推送或通知流，普通请求返回 423 seat_pending 保留登录且不重放。
- [人工必核] 分别验证 2、4、20 台、推荐不足三台与乱序数据，按服务端标记和顺序展示，无自动退出。忙机等待时原任务不中断，空闲换入、排空、正式升级只有本次登录和接入请求的有效成功回执能进工作台一次。断线重连、前台恢复、跨标签和重复首帧不误入。
- [人工必核] 满额、选择和等待页均能取消登录。普通返回与确认框取消零提交。撤销失败仅原次可重试，已提交则退出当前登录，不回滚旧机。迟到响应不能干扰新登录。旧机被退出或收到 401 后停止重连。
- [自动] `apps/web/src/api/seats.test.ts` 用每个测试页面自己的存储验证身份、工作台隔离、席位流、回读、换入与撤销竞态。错误响应不放行，首读成功只启动一次，换号后旧撤销失败不覆盖新请求，撤销失败刷新后仍只能重试，已激活忽略旧取消帧并沿用已核实身份，非席位 423 不触发门禁，冲突后退出失败仍仅能重试撤销，拒绝重复设备和超过三项的推荐组。
- [实拍复核] `tests/auth/ui/seat-login.audit.cjs` 按动作选单一 Chrome 或隔离 Electron 渲染进程，复核关键画面。完整验收覆盖深浅宽窄、中英、短屏安全区、末行、忙机确认、等待与底部取消的可见性和边界，验证真实工作台挂载时机。
- [自动] `apps/web/src/api/seats.test.ts` 验证订阅路径缺省拒绝，仅精确方法与同源路径匹配，拒绝别名、相似路径、跨源、查询和片段。取消后旧代次授权失效。订阅槽的注册不依赖主机或工作台。设备及数量只取席位快照，不合并工作台主机。

## 注册策略与邀请码

- [自动] `apps/web/src/App.test.tsx` 的 `remote browser silent SSO` 覆盖静默授权失败与回调重放。每次返回登录页只查询一次同源登录选项，不换令牌、不读工作台、不重复跳转。`LoginScreen.test.tsx` 核对只开第三方登录时，回调和跳转失败仍显示错误，不暴露服务端详情。

- [自动] 在一次性 PostgreSQL、Redis、NATS 上运行 Identity 的 `TestRegistrationPolicyFallbackPersistenceAndAuthorization`、`TestInviteRaceLastSlotAndTicketReplay` 等注册、邀请码与第三方登录用例。覆盖首次环境默认、保存后跨实例生效、旧账号免扣、未注册先验身份、错码重填、限流、过期、并发抢最后一次、收紧到零和永久作废。由 000012 升级 000013 后原账号可登录。
- [自动] `TestIdentityRegistrationBoundary` 核对 Core 不接管身份和运营入口。用 `tests/auth/api/invite_gateway_test.go` 在隔离网关验证注册策略、邀请码、使用明细、个人码和激活原样到达 Identity，保留 Cookie、Bearer 和 Retry-After，匿名运营页和私有资源均为 404。核对正式客户端允许已启用的 Google、Apple 和本地登录，CLI 保持本地登录。用 `serviceWorker.test.ts` 确认离线缓存不收录邀请链接和激活凭证。
- [实拍复核] `tests/auth/ui/invite-registration.audit.cjs`、`InviteRegistrationTests/testScreens` 和 `InviteRegistrationUiTest#login`、`InviteRegistrationUiTest#account`。从邀请链接进入四端，老账号直登，新账号验证后才见预填框。输错可重填，429 按返回秒数提示，过期或取消可重新登录，成功只换一次授权。账号中心无名额且无记录时隐藏，有名额时按需领码、复制码或链接、核对使用记录。停用、收紧、用尽或作废后只读，切号不残留。
