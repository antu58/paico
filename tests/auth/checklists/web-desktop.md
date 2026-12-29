# 身份、账号安全与系统设置 · Web / Electron

[模块索引与前置](../index.md) · [测试总索引](../../index.md)

仅列 Web 与 Electron 桌面端差异行为；共通契约按主清单执行。

- [自动] `SettingsDialog.test.tsx` 核对大屏悬停菜单仅账号、设置，账号页保留退出确认和扩展；设置无重复身份或套卡，语言、外观、文字大小可达，关于中的派派协作打开独立版本与更新页，本机项保留防止电脑休眠与文件接收目录，不读取技能缓存、不列出或订阅 macOS 目录权限，快捷入口及重复打开都不触发。
- [实拍复核] `tests/auth/ui/account-safety.audit.cjs` 选 `SKIFF_QA_CASE=mobile-en-dark` 等单例，确认退出登录与注销账号入口分离、双语确认短语严格校验、失败保留上下文且切号彻底清场。
- [实拍复核] `tests/auth/ui/desktop-login-policy-browser.audit.cjs` 与 `tests/auth/ui/lock-url-browser.audit.js` 核对登录语言（`login-light-zh-CN-1440`）、Web 账号（`web-dark-en-US-390`）和桌面策略（`desktop-dark-zh-CN-1440`）。任一页都不应出现服务器配置。
- [实拍复核] `tests/auth/ui/desktop-phone-auth-browser.audit.cjs` 选 `SKIFF_QA_CASE=chrome-light-zh-375` 核对验证码失败重试、展开手机号后绑定与更换、保存后回读和回退状态。
- [实拍复核] `tests/auth/ui/settings-polish-browser.audit.cjs` 与 `tests/auth/ui/desktop-power-save-browser.audit.cjs` 核对设置页深浅双语布局、桌面托盘和防休眠状态同步。
- [自动] `tests/auth/e2e/keychain-mac.audit.cjs` 验证 macOS Electron 凭据读写走独立测试用户目录且不污染日常 Keychain。
- [自动] `tests/auth/e2e/keychain-bundle-id-mac.audit.cjs` 验证 `com.paico.app` Bundle ID 与 Keychain 服务名绑定一致。
- [自动] `apps/web/src/components/AccountCenter.test.tsx` 验证联系方式折叠展开、旧方式校验、长值单行省略与无障碍读屏标签，以及创建个人访问令牌后仅复制原值、提示不带令牌。
- [实拍复核] `apps/web/src/components/AccountCenter.audit.cjs`：用 WebKit 和 Chrome 深浅主题创建预览令牌并复制。`Copied` 须在顶部居中、单行紧凑，不得拉伸或盖住弹窗，超时消失后令牌仍可见。
- [自动] `apps/desktop/test/app-updater.test.cjs` 与 `apps/desktop/test/native-updates.test.cjs` 验证检查不自动下载、旧 `auto_update` 读回 false、坏包拒绝与确认安装。
- [人工必核] 使用真实旧签名桌面包在干净环境验证匿名冷启、断网、强更提示、坏包拒绝与菜单检查兜底，升级后旧本地数据可读。

## Token 用量显示

- [自动] `AccountUsage.test.tsx`、`App.test.tsx`：502 后静默补读，保留原用量、离线工作台与任务历史，恢复连接不依赖手动刷新或重试按钮。

- [自动] `npm --prefix apps/web test -- src/components/AccountUsage.test.tsx` 验证账号累计和今日、近 7 天、近 30 天的总量、对话、执行、模型按原数相加和排序，即使缩写相同也按原数排序，越界或缺数据不显示零。999 保留整数，1000、1050、999949、999950、1050000 依次显示 1.0K、1.1K、999.9K、1.0M、1.1M，大值仍用 M。
- [人工必核] 在 Chrome 和 Electron 用合成授权挂载 `AccountUsage`，核对中英文、深浅、宽窄屏的长模型名、悬浮精确值、读屏和弹窗边界，额度保持原显示。

## 登录设备已满

- [自动] `npm --prefix apps/web test -- src/components/SeatGate.test.tsx` 验证 2、4 台展示当前权益，未挂接订阅仍能选设备和取消，挂接后关闭、确认及迟到回调隔离，20 台直接选择且返回不露升级。
- [自动] `apps/web/src/components/SeatGate.test.tsx` 验证只按服务端标记和顺序分组，离线设备与 Web 可选，确认返回不退出，忙机须明确等待任务结束，失效的选择不得提交，取消失败只可重试取消。
- [人工必核] 在隔离 Chrome 和 Electron 核对满额首页、选择、确认和等待的深浅双语、宽窄屏与短屏安全区。检查列表末行可达、底部取消登录按钮全宽可点、选择页无总数、返回恢复滚动与焦点。

- [自动] `auth.test.ts`、`LoginScreen.test.tsx`、`AccountCenter.test.tsx` 验证 202 先停在输入框、片段凭证只进内存、保留原回调和 PKCE、账号名额和复制状态。恶意重启地址不得重定向，邀请信息不写会话令牌或泄露给第三方。
- [实拍复核] `tests/auth/ui/invite-registration.audit.cjs` 选 `SKIFF_QA_CASE=chrome-light` 或 `electron-dark`。用隔离 Chrome 与 Electron 核对宽窄、深浅的登录、错误态及账号分组，取消不请求激活，成功回到原工作台，桌面链接不使用回环页面地址。
