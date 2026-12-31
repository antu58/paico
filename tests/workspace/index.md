# 工作台、派派成员、实时同步与通知（workspace）

[总索引](../index.md) · [公共环境](../shared/environment.md) · [界面定点选测](../shared/environment.md#界面定点选测) · [共通测试清单](checklist.md)

覆盖个人工作台快照与增量同步、首派创建与引导教学、派派详情与软头像、全局搜索、独立 `skiff-notification` SSE 长连接、在屏静默与两分钟补推、JetStream 业务事实事件总线及三端品牌图标资源。同步或事件契约变更须联动回归 `chat/`、`tasks/`、`devices/`。

## 各端清单

| 适用端 | 清单入口 | 差异范围 |
| --- | --- | --- |
| 全端共通 | [共通契约](checklist.md) | 工作台全量/增量契约、首派与保护、SSE 通知合并与补推、事件平台契约、水母头像与文件权限 |
| Web / Electron | [浏览器与桌面](checklists/web-desktop.md) | 前台恢复零闪烁矩阵、侧栏 Pattern B2、全局搜索、桌面窗体/图标与通知定位 |
| iOS / iPadOS | [Apple 端](checklists/ios.md) | 冷启快照恢复、iPad 侧栏与导航、软头像拍摄矩阵、推送点击原会话定位与品牌图标 |
| Android | [Android](checklists/android.md) | 独立网关多设备登录、建派与执行切换、断线重连稳态展示、侧栏与手机触控热区、头像旋转编辑、推送定位与启动图标 |

## 专属前置

- 工作台 E2E 与通知验证需独立本机栈并设置 `PAICO_E2E_ISOLATED=1`；事件平台验证 `e2e/verify_events.py` 需本机 Docker，自带随机项目名与临时端口并自动清场。
- 图标资源一致性验证 `ui/verify-icon-pack.py` 用 Python 3.11、Pillow 12.3.0 与 resvg-py 0.5.0，先以 `scripts/build-icon-pack.py` 输出至临时目录再只读比对。macOS 菜单栏单独使用 `apps/desktop/assets/trayTemplate.svg`，Android 继续使用 `jelly-template.svg`。
- 如本机使用自定义测试域名或通知代理映射，配置存入 `tests/workspace/.local/targets.json`（不存凭据），执行前先过 `runs verify`。

## 定向入口

聊天顶部使用 `npm --prefix apps/web test -- PaiMotion` 核验动作资源、触手颜色与身份隔离，用 `SKIFF_QA_CASE=chrome-1280-light-zh python3 tests/run.py tests/chat/ui/topics.audit.cjs` 定向拍摄[话题矩阵](../chat/ui/topics.audit.cjs)。平台可换成 electron，主题可换成 dark。Apple 选 `HostSetupTests/testPortraitActivity`，Android 选 `ThinkingTimeUiTest#headerMotion`。

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 旧标签分块恢复 | `npm --prefix apps/web test -- src/main.test.tsx` | 分块失效单次自动刷新、重复失败手动恢复、业务错误隔离 |
| 本机引导与建派 | `npm --prefix apps/web test -- HostAcquisition.test.tsx App.test.tsx -t 'local setup\|device setup'`、`SKIFF_QA_CASE=light python3 tests/run.py tests/workspace/ui/local-onboarding.audit.cjs`（另选 `dark`） | 先构建 Web 和桌面，设置 `ELECTRON_PATH`。回放同账号跨端关闭、重装和两个新建入口 |
| 事件契约离线校验 | `python3 tests/run.py tests/workspace/e2e/verify.py --event-contract`（内部调用 `tests/workspace/api/check_contract.py`） | 离线检查事件主题、消费契约与字段定义 |
| 工作台全链路 E2E | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/workspace/e2e/verify.py`（批量套件见 `tests/workspace/e2e/verify_all.py`） | 首派欢迎、27 头像、永久编号任务、隔离设备派工与删除保护 |
| 业务事实事件平台 | `python3 tests/workspace/e2e/verify_events.py --race`（编排见 `tests/workspace/e2e/test-compose.yml`） | 独立 Docker 栈验证 JetStream 幂等投递与重连 |
| 桌面通知转发 | `npm --prefix apps/desktop run build && node --test apps/desktop/test/page-server.test.cjs` | ready 后网关断流立即通知页面 |
| 通知流与代理 | `go test -race -count=1 ./server ./server/notification -run '^Test(StreamProxyAbort\|SSEIdleWriteDeadline\|SSEIsolationHeartbeatAndDisconnect\|ChatStreamOptInAndSlowClients)$'` | 空闲期、异常结束、账号隔离与慢订阅者。聚焦与恢复跑 `npm --prefix apps/web test -- App.test.tsx -t "foreground workspace recovery"` |
| 实时通知与推送 API | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/workspace/api/verify_notifications.py`、`tests/workspace/api/verify_browser_presence.py`、`tests/workspace/api/verify_push.py` | 校验 SSE 推送、60 秒真人活跃静默租约与设备注册 |
| 通知浏览器实测 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/workspace/ui/verify_notifications_browser.py` | 真实浏览器验证多标签在屏状态与通知到达 |
| 品牌与图标资源 | `node packages/flat-avatars/verify-assets.mjs`、`python3 tests/run.py tests/workspace/ui/verify-icon-pack.py "$ICON_PACK"`、`tests/workspace/ui/brand-browser.audit.cjs`、`tests/workspace/ui/desktop-app-icon-browser.audit.cjs` | 核对 27 款立体水母头像和 5 款历史成片、三只水母彩稿、单色轮廓及桌面 Dock/菜单栏 |
| 派派创建与成员界面 | `tests/workspace/ui/pai-creation-browser.audit.cjs`、`tests/workspace/ui/soft-avatars-browser.audit.cjs`、`tests/workspace/ui/rail-and-member-panel.audit.js`、`tests/workspace/ui/web-member-panel.audit.js` | 核对首派静态预览、拍照重拍取消、详情分栏与侧轨切换 |
| 工作台核心与布局 UI | `tests/workspace/ui/workspace-live-browser.audit.cjs`、`tests/workspace/ui/sidebar-pattern-b-browser.audit.cjs`、`tests/workspace/ui/sidebar-b2-scenes-browser.audit.cjs`、`tests/workspace/ui/global-search-browser.audit.cjs`、`tests/workspace/ui/empty-center-browser.audit.cjs`、`tests/workspace/ui/mobile-touch-browser.audit.cjs`、`tests/workspace/ui/mobile-nav.audit.cjs` | 覆盖实时增量同步、侧栏分组、历史编号全局搜索、空态与手机触区 |
| 窗口、浮层与润色 UI | `tests/workspace/ui/desktop-boot-browser.audit.cjs`、`tests/workspace/ui/desktop-window-audit.cjs`、`tests/workspace/ui/workspace-titlebar.audit.js`、`tests/workspace/ui/browser-rail-polish.audit.js`、`tests/workspace/ui/layout-hierarchy-browser.audit.cjs`、`tests/workspace/ui/verify_decoupled_layout.cjs`、`tests/workspace/ui/overlay-browser.audit.js`、`tests/workspace/ui/remote-surfaces.audit.js`、`tests/workspace/ui/forms-feedback-browser.audit.cjs`、`tests/workspace/ui/core-audit-browser.audit.cjs`、`tests/workspace/ui/milestone-browser.audit.cjs`、`tests/workspace/ui/stage1-closure.audit.js` | 覆盖桌面冷启、拖窗与标题栏、浮层边界、表单反馈与核心工作台闭环 |
| 服务端通知与同步单测 | `go test -race -count=1 ./server ./server/notification -run '^Test(NoticeGroupingAndTwoMinuteFallback\|PushDispatchPostgresMapping\|VisibilityLeaseRejectsOldSceneAndIdleInput\|WorkspaceWindow\|WorkspaceDelta.*\|AvatarSeedAssetsAndPermissions\|AttachmentFileAuthorization)$'` | 校验提醒合并、两分钟仅补推手机一次、窗口增量与头像文件鉴权 |
| 对话建派与删派 | `go test -race -count=1 ./server -run '^Test(DeletePai\|CreatePai\|ToolPolicyHostProjection)'`、`(cd runtime/bot-runtime && node --test host-pi.test.mjs)` | 原卡提交、拒绝、清理与单轮封口 |
| 对话修改派派自身资料 | `go test -race -count=1 ./server ./packages/host -run '^Test(PaiUpdateProfile\|ProfileHostGuard\|HostValidationRoutes\|ToolGrantCeiling\|HostManagedLoop\|ContextAnchors\|ToolPolicyHostProjection\|WorkspaceProfileProjectionAndNotice)$'`、`(cd runtime/bot-runtime && node --test host.test.mjs)` | 核对主人直发、双宿主资料同步、续轮读取与拒绝反例 |
| 头像与首派原生单测 | `go test -count=1 ./server -run '^Test(Jelly.*\|NormalizeBotAvatarID\|Avatar.*\|BotAvatarWritesAndSequentialAllocation\|RetiredAvatarsAreReadOnly\|PaiBootstrapAndCleanup)$'` | 校验 27 张头像分配、旧编号只读、异常图拒绝与首派初始化 |
| 前端实时同步与组件单测 | `npm --prefix apps/web test -- notifications.test.ts workspaceSync.test.ts avatars.test.ts PaiMotion.test.tsx serviceWorker.test.ts HostSetup.test.tsx HostAcquisition.test.tsx` | 覆盖 SSE 重连、工作台差量合入、头像写后回读与首派引导（源码位于 `apps/web/src/`） |
| 桌面图标原生单测 | `node --test apps/desktop/test/app-icon.test.cjs apps/desktop/test/mac-app-icon.test.cjs apps/desktop/test/package-win.test.cjs` | 校验桌面打包图标资源与摘要 |

推送摘要使用 Go 的 `-overlay` 将[本产品用例](fixtures/testdata/summary_test.go)仅在测试进程映射到平台包。执行 `go -C platform/push-platform test -race -count=1 -overlay ../../tests/workspace/fixtures/apns.json ./internal/push -run '^TestSummaryAlert$'`，导入树不包含本地测试。发布连接执行 `go test -race -count=1 ./server/eventbus -run TestRedisPublisher`。
