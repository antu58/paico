# 设备节点、托管智能体、原生执行与本机密钥（devices）

临时 Git 工作树：`go test -race -count=1 ./node-runner -run '^Test(WorkerPrivateInput|WorkerTaskOnly|TaskWorkspace|WorkerWorkspacesDir|SessionCacheWorkerTemp)$'`；桌面构建并安装运行时依赖后 `node --test apps/desktop/test/managed-agent.test.cjs runtime/bot-runtime/pi-worker.test.mjs`。

`go test -race -count=1 ./server ./node-runner -run '^Test(671FailureReceipt|WorkerFailureFacts|WorkerCodexDeliveryEvidence|WorkerPermissionBoundary|WorkerPermissionLifecycle|PermissionStopsWithTool|WorkerDecisionConversationLifecycle)$'` 在隔离 PostgreSQL 和本地设备回放。`TestWorkerCodexDeliveryEvidence`、`TestWorkerPermissionBoundary`、`TestWorkerDecisionConversationLifecycle` 验证无关警告不改成功、失败进程不留待批卡，原生批准须绑定有效期内的原进程、原请求和原连接。

接单开关按 [iPhone 和 iPad 用例](checklists/ios.md) 核对深浅色切换。托管粘贴文本的分段读取见[共通清单](checklist.md)。

[总索引](../index.md) · [公共环境](../shared/environment.md) · [界面定点选测](../shared/environment.md#界面定点选测) · [共通测试清单](checklist.md)

覆盖 Host v1 节点接入与重注册、托管 CLI 工具箱（Codex/Agy/Claude Code/Gemini CLI 等安装/登录/禁用/启用/升级）、本机原生执行、macOS 系统权限、设备环境变量密钥（`secret_refs` 本机注入与遮蔽）、存储遥测及节点手动更新。

入口回归选 iOS 的 `PaiCoTests/HostWorkspaceTests`、`PaiCoTests/ModelSettingsTests/testServiceMarks`、`PaiCoUITests/PaiCoUITests/testSettingsOpensAccountWithoutUsageRoute`、`PaiCoTests/SeatLoginTests` 与 Android 的 `HostClientTest`、`SeatLoginTest`，另核 `go test -race -count=1 ./node-runner ./packages/filerecv ./packages/githubtool -run "Test(GitHub|Transfer|Resource|Receive|RemoteICE|STUN|InvalidReceiver)"`。

## 各端清单

| 适用端 | 清单入口 | 差异范围 |
| --- | --- | --- |
| 全端共通 | [共通契约](checklist.md) | Host v1 接入与撤权、设备密钥 `S-1`–`S-4`、托管 CLI 生命周期、原生执行与脱敏故障回放 |
| Web / Electron | [浏览器与桌面](checklists/web-desktop.md) | 本机工具箱安装与菜单、桌面零智能体重开、原生执行与 macOS 权限、设备密钥界面、存储与重置卡 |
| iOS / iPadOS | [Apple 端](checklists/ios.md) | 移动端只读查看/管理设备密钥、智能体启用菜单、存储分盘展示与远程手动更新 |
| Android | [Android](checklists/android.md) | 设备密钥页、托管 CLI 状态转换、原生执行、存储空间与 Codex 重置卡 |

设备答复与续跑对账（独占 PostgreSQL）：`go test -race -count=1 ./server -run '^Test(WorkerDecisionConversationLifecycle|ReauditWorkerReconcile|ReauditStartupWorkerReconcile|ReauditDurableNodeACKAndTerminalResult|DispatchTaskOfflineResumeCancel)$'`。

托管 Pi 联网在 Node 24 下执行 `npm ci --prefix runtime/bot-runtime --ignore-scripts`、`go test -race ./packages/host ./node-runner ./server -run '^Test(PiWeb|AgentProxyEnvironment)'` 和 `node --test runtime/bot-runtime/{host-pi,web,managed-web}.test.mjs`。桌面代理用 `npm --prefix apps/desktop run build && node --test apps/desktop/test/{server-settings,runner-config-ipc}.test.cjs`。

## 专属前置

- 编号密钥套件 `S-1`–`S-4` 仅在独占隔离 HTTPS 栈运行（需 `PAICO_E2E_ISOLATED=1` 与在线就绪独占宿主 `PAICO_E2E_HOST`），仅使用随机合成值，严禁开启请求体记录或调试追踪。
- 物理机托管 CLI 集成测试须使用独立临时 `HOME`、空 `state_dir` 及 `PAICO_TEST_CHAT_STATE`（可选 `PAICO_TEST_CODEX_BIN` 指向隔离官方包），严禁读取个人 `~/.codex` 或日常登录态。
- 如本机使用多台隔离测试节点，节点 ID 与能力清单映射记入 `tests/devices/.local/nodes.json`（不含凭据与密钥值），执行前先过 `runs verify`。

- 原生权限回放：本机 Node 24、隔离 PostgreSQL 16、`PAICO_TEST_CODEX` 与 `PAICO_TEST_CLAUDE` 指向本地可执行文件。模型响应仅由回环 HTTP 夹具提供。用 `go test -race -count=1 ./node-runner ./server -run 'Test(NativePermission|HostModelSelection|HostWorkerNative|WorkerDecisionConversationLifecycle)'`；未设置 CLI 路径时，独立实机协议项跳过，宿主联调退为进程协议夹具。

登录协议单测用受控命令检查环境变量隔离，设备流测试还会校验登录取消、工具箱互斥和原有 Git 身份保留。

## 定向入口

在仓库根目录执行，产物统一归入 `tests/.runs/<ID>/`：

| 行为与脚本 | 命令或入口 | 核验要点 |
| --- | --- | --- |
| 托管来源与旧卡 | `go test -race -count=1 ./server -run '^Test(HostManagedModelSelection\|HostManagedLoop\|ManagedCatalogEvents)$'` | 同名换源、撤权、旧卡原目标、实际派工与对话回读 |
| 设备密钥编号套件 `S-1`–`S-4` | `python3 tests/run.py api --suite secrets --dry-run`（定义见 `tests/devices/api/secrets_cases.py`，单条如 `--case S-4`） | 本机建密钥、对话仅传代号、直贴保存遮蔽、删后派工拒绝 |
| 密钥遮蔽离线故障回放 | `(cd tests && python3 -B -m unittest devices.api.test_secret_replay -v)`（样本 `tests/devices/fixtures/secret-masking-replay.json`） | 脱敏回放断言无原文回流、`no-store` 响应头与删后拒绝码 |
| 节点接入本机栈接口 | `PAICO_E2E_ISOLATED=1 python3 tests/run.py tests/devices/api/verify_nodes.py` | 验证节点注册、心跳、能力上报与隔离 |
| 本机工具箱与权限 UI | `tests/devices/ui/local-setup.audit.cjs`（壳脚本 `tests/devices/ui/local-setup-electron.cjs`）、`tests/devices/ui/folder-permissions-browser.audit.cjs`（夹具 `tests/devices/ui/folder-permissions.fixture.cjs`）、`tests/devices/ui/desktop-installs.audit.cjs`、`tests/devices/ui/runner-reopen.audit.cjs`、`tests/devices/ui/section-help.audit.cjs` | 覆盖本机首屏、macOS 权限零主动扫描、工具箱禁用/启用、零智能体重开与帮助问号 |
| 设备密钥、卡片与更新 UI | `DEVICE_CASE=phone-dark python3 tests/run.py tests/devices/ui/device-secrets.audit.cjs`、`tests/devices/ui/update-reset.audit.cjs`、`tests/devices/ui/device-cards.audit.cjs`、`tests/devices/ui/device-alias-browser.audit.cjs`、`tests/devices/ui/agent-more-browser.audit.cjs`、`tests/devices/ui/desktop-receive-agent-browser.audit.cjs`、`tests/devices/ui/settings-p2p-browser.audit.cjs`、`tests/devices/ui/nodes-ui-browser.audit.cjs`、`tests/devices/ui/verify_nodes_browser.py`、`tests/devices/ui/verify_nodes_layout.cjs` | 覆盖密钥空行/掩码/撤权、手动更新与重置卡、别名、P2P 与节点布局 |
| 智能体、来源与档位 | `PAICO_TEST_CODEX="$(command -v codex)" go test -race -count=1 ./packages/protocol ./node-runner ./server -run '^Test(ExplicitSourceUnavailable\|ModelSpeedWorkerRequests\|ModelSpeedMigration\|ModelCatalogArguments\|ModelChannel.*\|HostModel.*\|HostManagedModelSelection)$'` | 隔离配置、数据库与回环宿主，核自动探测、目录、权限、读回与执行 |
| Host v1 与托管 CLI 单测 | `go test -race -count=1 ./packages/protocol ./packages/host ./node-runner ./server -run '^Test(HostProtocolAdmission\|HostDesktopReregistration\|HostManagedAdmission\|ManagedCLI.*\|ManageNodeCLI\|GitHub.*\|DeviceToolsWebSocket\|PublicDeviceTools\|HostChatVersions\|AgyChat\|HostAgySelection\|HostChatInstalled)$'` | 覆盖 Host v1 准入、托管四态、GitHub 设备流与本机对话 |
| 原生执行与密钥原生单测 | `go test -race -count=1 ./packages/devicesecrets ./packages/host ./packages/protocol ./node-runner ./server -run '^Test(Native917.*\|DeviceSecrets\|LocalSecrets\|HostSecretSaveMasksTurn\|SecretInjectionAndBurn\|SecretEncodedVariants\|P2PTransferEndToEnd)$'` | 覆盖原地执行、取消、子进程注入脱敏与 P2P 传输 |
| 桌面独立运行与排空 | `go test -race -count=1 ./node-runner ./packages/host -run 'TestDesktop(Drain\|Control)'`、`npm --prefix apps/desktop test` | 隔离临时目录、回环控制鉴权、更新重连与排空后换版、显式停止 |
| 存储遥测与手动更新单测 | `go test -race -count=1 ./packages/protocol/telemetry ./node-runner ./server -run '^Test(DiskGroups\|MacWritableVolumes\|DiskIdentityAndBounds\|HardwareSamplingAndCaching\|LocalDiskTelemetry\|StorageProjection\|NodeTelemetryHeartbeatAndWorkspace\|NodeVersionGate\|NodeUpdateHTTP\|NodeUpdateConfirmationAndDrain)$'` | 覆盖多盘去重、热插拔增量与节点确认式手动更新 |
| 前端与桌面 IPC 单测 | `npm --prefix apps/web test -- ModelPicker.test.tsx agentModels.test.ts preview.test.ts HostDevices.test.tsx NodeView.test.tsx DeviceToolsSection.test.tsx StorageMeter.test.tsx nodeSecrets.test.ts hostSnapshot.test.ts` 与 `node --test apps/desktop/test/runner-config-ipc.test.cjs apps/desktop/test/account-agent-ipc.test.cjs apps/desktop/test/folder-permissions.test.cjs` | 覆盖设备切号隔离、十帧下载不重挂、密钥冲突与桌面 IPC（前端源码位于 `apps/web/src/`） |
| 工具箱与进度 | `python3 tests/run.py tests/devices/ui/desktop-installs.audit.cjs --agent-menu`、`DeviceToolsUITests/testManagedAgentMenu`、`ManageAgentsUiTest#managedCLI` | 启停不重装、第三方工具独立；回环单测 `go test -count=1 ./node-runner -run '^TestGitHubDeviceFlow$'` |
| 本机密钥与文件边界 | `go test -race -count=1 ./packages/devicesecrets ./node-runner ./server -run '^Test(SecretReportAcrossWritesAndDecodedDeltas\|LocalFileRefsAdmissionQueueRetryAndHistory\|NativeHomeCancel\|NodeAgentWorkerDefaults)$'` | 断线、撤权、跨次输出与重试不泄漏 |

实体设备登录离线回归用 `go test -race -count=1 ./packages/devicesecrets ./packages/protocol ./node-runner ./server -run '^Test(ManagedCLILoginAndDispatch|Login.*|AgentProxyEnvironment|LocalSecrets|DeviceSecrets|SecretEncodedVariants|SecretReportAcrossWritesAndDecodedDeltas)$'`。四端消费见 Web（含 Electron）`ManagedLogin.test.ts`、iOS `DeviceToolsTests`、Android `DeviceToolsTest`。

登录终态实拍从 `apps/web` 在隔离的 `SKIFF_QA_DIR/site` 构建后运行 [登录审计](../../apps/web/src/components/HostWorkspace.audit.cjs)（参数 `--login-errors`），Chrome 与 Electron 分别覆盖中英、深浅、授权后关闭与重新打开。

离线回归（隔离 HOME）运行 `go test ./node-runner ./packages/protocol/telemetry -run '^Test(LoginPTYExit|LoginProbeOutcome|ManagedCLILoginAndDispatch|LinuxSources|LinuxMounts)$'` 和 `npm --prefix apps/web test -- ManagedLogin.test.ts`。Linux 挂载回放使用合成容量，可跨平台运行。
服务端分盘透传和所有者边界用 `go test ./server -run "^TestServerDiskInventory$"`，iOS 定向运行 `DeviceToolsTests/testManagedLoginEnd`，Android 运行 `DeviceToolsTest.loginCloseOrdering`。

## Linux 无头 Server

隔离 Linux 容器仅开回环，用空 HOME 与私有临时目录。将两次构建的 `go build ./node-runner` 产物分别放在 /testbin/runner 和 /testbin/replacement，在 /usr/local/bin/node 准备 Node 24，将 runtime/bot-runtime 下的 host.mjs、public.mjs、actions/catalog.json 按相对路径放入 /testbin，执行 `go test -count=1 -v ./node-runner -run '^TestServerSession'`。进程用例使用合成 OIDC 与 WebSocket 服务，核对注册身份和刷新顺序。文件属主反例需容器内 root。
