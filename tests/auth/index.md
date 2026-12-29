# 身份、账号安全与系统设置（auth）

[总索引](../index.md) · [公共环境](../shared/environment.md) · [共通测试清单](checklist.md)

覆盖统一登录与 SSO、令牌刷新、退出与注销安全、账号联系方式变更、macOS 钥匙串隔离、桌面节能与基础设置以及四端系统时区差异同步。会话中间件或鉴权变更须复测全部受保护业务入口。

## 各端清单

| 适用端 | 清单入口 | 差异范围 |
| --- | --- | --- |
| 全端共通 | [共通契约](checklist.md) | 令牌刷新、会话隔离、系统时区差异同步、账号退出/注销安全后端契约 |
| Web / Electron | [浏览器与桌面](checklists/web-desktop.md) | 锁定源站、桌面登录策略、手机登录、macOS 钥匙串隔离、桌面节能与设置润色 |
| iOS / iPadOS | [Apple 端](checklists/ios.md) | 退出与注销双语短语、手机号换绑验证码、系统时区同步与 OIDC 回调 |
| Android | [Android](checklists/android.md) | 账号安全页退出/注销、手机号换绑、令牌刷新竞态与系统时区同步 |

## 专属前置

- 统一登录与刷新联调使用独立本机栈并设 `PAICO_E2E_ISOLATED=1`；macOS 钥匙串实测需在独立测试用户数据目录下进行，禁止读取或覆写开发者正式 Keychain 条目。
- 涉及多角色或测试手机号/邮箱映射时，按公共环境隔离规则存放到 `tests/auth/.local/accounts.json`（仅记录角色与外部凭据引用，不存明文口令），落盘前先验证 `runs verify` 通过。
- 浏览器与桌面 UI 审计仅使用本机回环预览（`SKIFF_QA_URL`）与合成身份，不能代替候选环境真实 SSO 验收。

## Token 用量显示

用合成数据在账号扩展挂载组件，未注册或未授权时不显示。Web / Electron 选 `apps/web/src/components/AccountUsage.test.tsx`，Apple 选 `PaiCoTests/AccountUsageTests` 和 `PaiCoTests/TokenUsageTests`，Android 选 `AccountUsageTest`、`TokenUsageTest`、`HostFlowUiTest#accountUsage` 和 `TokenUsageUiTest#usage`。原生端另测保留的分组统计视图。

## 定向入口

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 令牌刷新接口 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/auth/api/verify_refresh.py` | 校验令牌刷新、失效拒绝与会话边界 |
| 个人访问令牌复制 | `SKIFF_QA_CASE=webkit-light node apps/web/src/components/AccountCenter.audit.cjs` | 用 Playwright 1.57.0（WebKit 26.0 可复现）回环 `build:preview`，设 `SKIFF_QA_URL`、`SKIFF_QA_DIR`，选 `webkit` / `chrome` 与 `light` / `dark`，核对提示布局和消失 |
| 退出与注销界面 | `SKIFF_QA_CASE=mobile-en-dark python3 tests/run.py tests/auth/ui/account-safety.audit.cjs` | 退出与注销分离、错短语零提交、切号清场 |
| 桌面登录策略 | `python3 tests/run.py tests/auth/ui/desktop-login-policy-browser.audit.cjs` | 校验正式构建与开发态登录源站策略边界 |
| 桌面手机认证 | `SKIFF_QA_CASE=chrome-dark-zh-1440 python3 tests/run.py tests/auth/ui/desktop-phone-auth-browser.audit.cjs` | 校验桌面端手机号登录、验证与回退流 |
| 源站锁定 | `SKIFF_QA_CASE=login-light-zh-CN-1440 SKIFF_QA_URL=http://127.0.0.1:4664/ python3 tests/run.py tests/auth/ui/lock-url-browser.audit.js` | 登录和设置不暴露服务器配置，核语言切换与目录重置 |
| 设置润色与桌面节能 | `SKIFF_QA_CASE=light-zh python3 tests/run.py tests/auth/ui/settings-polish-browser.audit.cjs` 与 `python3 tests/run.py tests/auth/ui/desktop-power-save-browser.audit.cjs` | 核对设置页深浅双语、桌面托盘与防休眠开关 |
| macOS 钥匙串隔离 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/auth/e2e/keychain-mac.audit.cjs` 与 `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/auth/e2e/keychain-bundle-id-mac.audit.cjs` | 核对 `com.paico.app` Keychain 服务名与 Bundle ID 隔离 |
| 时区与定时原生单测 | `go test -count=1 ./server -run '^Test(RegionalWorkspace\|LosAngelesScheduleTransitions\|ScheduleCron\|SchedulesPostgres\|ScheduledReceiptAggregation)$'` | 差异上报、重复值不发事件、夏令时与已建任务时区不变 |
| Web / 桌面原生单测 | `npm --prefix apps/web test -- AccountCenter.test.tsx LoginScreen.test.tsx SettingsDialog.test.tsx systemZone.test.ts browserUpdates.test.ts` | 覆盖账号联系方式、退出清场、时区同步与客户端更新（源码位于 `apps/web/src/`） |
| 桌面更新器单测 | `npm --prefix apps/desktop run build && node --test apps/desktop/test/app-updater.test.cjs apps/desktop/test/native-updates.test.cjs` | 校验手动更新确认、签名检查与回滚 |
| 工具箱授权 | `apps/web/src/components/HostWorkspace.audit.cjs --agent-login`、`DeviceToolsUITests/testManagedLogin`、`DeviceToolsUiTest#managedLogin` | GitHub、智能体取消与成功回执隔离，返回前台不误关 |

## 满额登录

Web 与 Electron 共用界面。运行 `npm --prefix apps/web test -- seats.test.ts SeatGate.test.tsx`。本地执行 `npm --prefix apps/web run build`，按需安装桌面端锁定依赖。定点执行 `SKIFF_QA_CASE=chrome-390-busy python3 tests/run.py tests/auth/ui/seat-login.audit.cjs`。短屏末行选 `chrome-320-end`，桌面忙机选 `electron-1120-busy`，由脚本隔离合成登录与席位事件。原生及候选包另按分端清单和共通清单验证。

Apple 端选择 `PaiCoTests/SeatAdmissionTests`、`PaiCoTests/SeatLoginTests`（含 `testScreens`）。Android 选择 `com.paico.mobile.SeatLoginTest`、`com.paico.mobile.SeatLoginUiTest`，设备测试仅使用隔离安装与独立数据。

## 注册与邀请

在独立数据库及缓存上从 `platform/Identity` 执行 `go test -race -count=1 ./...`，从根执行 `go test -race -count=1 ./server -run '^Test(IdentityRegistrationBoundary|AdminAuthIdentityScopes|RejectUntrustedGateway)$'`。Web 与桌面共用 `npm --prefix apps/web test -- auth.test.ts serviceWorker.test.ts LoginScreen.test.tsx AccountCenter.test.tsx`。管理员发码和作废见[运营清单](../operations/checklist.md)。

Apple 原生选 `PaiCoTests/InviteRegistrationTests`，Android JVM 选 `com.paico.mobile.InviteRegistrationTest`，设备定点选 `InviteRegistrationUiTest#login` 或 `InviteRegistrationUiTest#account`。部署路由选 `python3 -B -m unittest discover -s deploy -p 'test_contract_checks.py' -k RegistrationGateway`。桌面代理选 `npm --prefix apps/desktop run build && node --test apps/desktop/test/page-server.test.cjs`。

真实联调只用本机一次性环境。先导出 `PAICO_E2E_ISOLATED=1`、`SKIFF_QA_URL`（网关）、`SKIFF_QA_MAIL_URL`（Mailpit），两个地址仅允许本机回环 `http://127.0.0.1:端口`。若本地网关使用 HTTPS，地址仍须为 `127.0.0.1`，并将 `NODE_EXTRA_CA_CERTS` 指向本次测试自签证书的 PEM 公钥文件。运行 `go test -race -count=1 tests/auth/api/invite_gateway_test.go` 检查放行、CORS、限流与 404。构建 Web 和桌面后，定点运行 `SKIFF_QA_CASE=chrome-light python3 tests/run.py tests/auth/ui/invite-registration.audit.cjs`。其余可选 `chrome-dark`、`electron-light`、`electron-dark`。该脚本用本地引导管理员邮箱，会切换注册策略、创建用户、领码和作废，禁止连接共享环境。每例独立初始化测试数据，避免触发管理员发信冷却。
