# 派派协作测试

从仓库根目录执行。先看差异和调用方，列出 **变更 → 受影响行为与风险 → 最小可靠用例和断言**。分组只用来找入口，按需打开对应小节或脚本，不按模块数决定测试量。单条足够就只跑该条。

- 改共享依赖、鉴权、协议或数据模型，沿调用链补测兼容、拒绝、恢复和关键旅程。例如改权限对照主人与受限入站（I-2）；改 SSE 在受影响端各抽一条保存 → 同步 → 重开。
- 范围不清就说明疑点，补查调用方和契约再选测，列出剩余风险。真实线上或集成 Bug 必须[追加独立编号](tests/api/README.md#追加回归条款)，确认修前失败、修后通过，不重排旧编号。

## 预检与补齐

- 连接环境前按 [OPS.md](OPS.md) 核对目标、授权和 `.ops.local/` 清单。脚本要求仓库外文件时仍用受控外部路径，不能直接传入仓内副本。运维记录留在 `ops/.runs/`，测试另用 `tests/.runs/`。
- 只查所选用例的版本、服务、设备、样例和授权。共享 dev 只做获准的[单条只读检查](tests/api/README.md#平台接口选测)或[专用账号定向问答](tests/api/README.md#dev-定向问答)，允许正常通知；个人账号仅按需切换只读或反馈排查。破坏性、跨号写入、真实回调与设备故障必须独占隔离，不碰生产。
- 写入、跨号或设备操作按[隔离实跑](tests/api/README.md#隔离实跑)确认 HTTPS 网关 `/__gateway/readyz` 就绪、仓库外授权文件和指定宿主就绪，再设 `PAICO_E2E_ISOLATED=1`。按编号核对[记忆、计量与设备条件](tests/api/README.md#怎样读成绩单)。UI 用独立存储，确认驱动、构建与截图能力。
- 条件不足时，**主动一次列出缺口、受阻用例和推荐补法**，只询问必要信息或授权，敏感值由用户安全注入，不索取或展示。必测项保留 `BLOCKED`，独立项继续；补齐后复检并补跑原项。

## 常用命令

[项目入口](tests/run.py)需 Python 3.9+。以下只查范围和契约，单测使用回环模拟，不访问业务服务。确认环境后才去掉 `--dry-run` 实跑。单独脚本用 `python3 tests/run.py <模式/业务/脚本>`。

```sh
python3 tests/run.py api --suite platform --list
python3 tests/run.py api-read --case P-2 --dry-run
python3 tests/run.py api --case P-7 --dry-run
(cd tests && python3 -B -m unittest api.test_e2e_harness api.test_draw api.test_dev)
python3 tests/run.py api --case M-1 --dry-run
python3 tests/run.py e2e/lifeline/beta-lifeline-smoke.mjs --case C1 --dry-run
```

直接断言与问答分开：独占临时 PostgreSQL 已就绪时 `go test -count=1 -v ./server -run '^TestMCPResourceAndActions$'`；dev 只读预检 `python3 tests/run.py api/chat/verify.py check`。核对实际命中、断言和跳过数，不只看退出码。

## Host v1

宿主展示与撤权（#764）：Web / Electron 选 `HostDevices.test.tsx -t "keeps the origin"`、`hostSnapshot.test.ts`；Apple 选 `HostWorkspaceTests/testStableDisplayDuringReconnect`；Android 选 `HostSyncTest.stableDisplayDuringReconnect`、`HostClientTest.modelWriteBoundToVersionAndLiveCatalog`。同一账号分别以在线、离线投影回放三轮断连、ready、宿主事件及缺域增量；来源行和只读账号槽不重挂，断流不得读记忆、写配置或沿用旧代授权。删除、拒绝访问、退出或换号立即清除。

设备模型（#771）：Web / Electron 选 `HostDevices.test.tsx -t "keeps physical model|keeps managed secrets"`；Apple 选 `ModelSettingsTests/testDeviceModelsSurviveSiblingChangeWithoutReusingAuthorization`；Android 选 `HostSyncTest.managedModelsStayMountedWithoutAWriteGrantDuringSiblingUpdates`。同账号另一台设备上下线期间，模型行与未提交的选择保持原位，重新确认权限前不可保存，删除或切号后撤下。

新建与删除派派（#778）选测 Web 的 `hostCommands.test.ts` 和 `HostWorkspace.audit.cjs`、Apple 的 `HostSetupTests/testPaiLifecycleAppearance`、`HostWorkspaceTests/testFailedSetupRetriesOnlyExistingPaiAndDeletesLast`、`PaiCoUITests/testPaiLifecycle`，以及 Android 的 `HostClientTest`、`HostFlowUiTest`。核对最后一位删除、空态只引导一次、设备选择、同次创建复用请求标识、失败仅重试配置、断流和切号后不误跳转。用合成数据检查详情、会话记录左右边距和长期记忆静态行。

设备入口与新建预览选测 Web 的 `HostSetup.test.tsx`、`HostDevices.test.tsx`、`HostAcquisition.test.tsx`、`App.test.tsx -t "authorized list banner|routes the list action|empty device list"`，以及下方宿主 v1 的双端浏览器脚本、Apple `HostSetupTests` 和 Android `HostAccessUiTest`、`HostFlowUiTest`。对照默认构建和静态注册的测试行，核对引导第三行、列表末尾、空态、滚动、撤权和切号。新建只展示静态预览，未选图提交不带照片。

四段选模：独占 PostgreSQL 16 和 Node 24 下运行 `go test -race -count=1 ./server ./node-runner -run '^Test(HostModelSelection|HostManagedModelSelection|ModelCatalogArguments|OpenCodeProviderCatalog|PiDualProviderLoopback)$'`。设置 `PAICO_TEST_PI` 为独立 Pi ≥ 1.11.0 可执行文件绝对路径，验证同一临时目录两个合成供应商的同名模型、不同思考档位在对话和任务中均命中对应回环凭据；未设置会跳过。另用隔离托管工具箱的 `PAICO_TEST_CHAT_STATE` 跑 `TestHostChatInstalled` 核验原生工具拒绝。

按 `node_id` 核对电脑及宿主连接，按 `worker_id` 核对每次异步执行的排队、启动和终态。宿主路由和撤权用例模拟空闲负载，启动后撤权并检查私有副本没有回写。实际采样、压力排队与熔断另跑 `go test -race -count=1 ./packages/host ./node-runner -run '^Test(WorkLoadSample|WorkerLoadAdmission|WorkerLaunchCircuit|MaxWorkLoadPercent|QuotaCPU)$'`。

使用独占 PostgreSQL 16、Redis 7.4 和 Node 24。定向检查不能代替全量 race。双 WS 用隔离托管 CLI 替身，不能作为真实供应商登录证明。

```sh
go test -race -count=1 ./packages/host ./node-runner ./server -run '^Test(Host.*|CoreWithoutCloud|LegacySourceTags|WorkspaceBaselineFreshAndIdempotent|WorkspaceMemoryBoundary|ForegroundQueueFIFOAttachmentsAndRecovery|ForegroundStopInterruptFenceAndPreserveWork|ChatIntentReceipt)$'
go test -race -count=1 ./server -run '^Test(ActionBridgeReplay|AuditCoreSessionClosure|ChatStreamHTTPAuthoritativeCommitAndAccountIsolation|PlatformSkillsIsolationAndCopy|DurableTaskLifecycleReceiptPermissions|TargetedCollaboration.*|WorkerDecisionConversationLifecycle|671DispatchRejection)$'
GOFLAGS=-timeout=40m go test -race -count=1 ./packages/... ./server/... ./node-runner/...
node --test runtime/bot-runtime/host.test.mjs
npm --prefix apps/desktop run typecheck && npm --prefix apps/desktop test
python3 -m unittest discover -s deploy
```

[受信托管宿主](server/README.md#受信托管宿主可选)：隔离 PostgreSQL 16 跑 `go test -race -count=1 -v ./server -run '^Test(HostProtocolAdmission|HostManaged.*|HostOnboardingSamples|DeviceToolsWebSocket|RemoteAgentProbeRPC|ManageNodeCLI)$'`。检查旧宿主注册以 WS 1008 拒绝且不写节点、Host v1 和手机文件通道正常续期。合成签发检查默认拒绝、身份与设备绑定、重放和同代续期、心跳与重连、只读门禁、设备工具登录/退出、附件宿主、扩展位逐项隔离；双 WS 检查首建、后续建派、对话记忆、离线拒收、双向派工与任务终态。不使用真实账号或密钥。

检查未知 CLI、版本变更、原生读写与命令请求被拒；宿主断线后 409、同键重放、队列失效、在线只读记忆不进工作台，以及 H1 派工到 E2 后撤销文件夹授权。`TestSessionAttachmentsPostgres` 验证本轮附件只传引用、重试复用及删除撤销；`TestFoundationAdmissionAndAgyRouting` 验证原卡授权和独立设备派工。`TestCoreWithoutCloud` 反查开户、表列、API 和内部代理。

**#721 并发回执**：在 APFS 临时目录、Node 24 和独占 PostgreSQL 16 下运行 `go test -race -count=1 -v ./server -run '^Test(HostConcurrentDesktopWorkers|WorkerLifecycleHeartbeat|InspectWorkerProgressRPC)$'`。同一桌面连接分别验证旧协商的 `worker_usage → worker_result` 和默认不发用量，2 / 4 个托管 Codex 替身并发写回，冲突只保留本任务副本，连接代次不变。

### 本机网关与文件服务

- 水母头像改动先跑 `node packages/flat-avatars/verify-assets.mjs`，再用隔离 PostgreSQL 跑 `go test -count=1 ./server -run '^Test(Jelly.*|NormalizeBotAvatarID|Avatar.*|BotAvatarWritesAndSequentialAllocation|RetiredAvatarsAreReadOnly)$'`。核对首建重试、拒绝异常图片、跨账号保护、工作台增量、旧编号和历史文件。端侧按 [Web 与桌面](apps/web/README.md)、[iOS](apps/mobile/ios/README.md) 及 Android 的 `MemberProfileUiTest`、`HostFlowUiTest` 复测实拍、重拍、失败重试、取消、保存和重开。
- 用 `go test -count=1 ./server -run '^Test(AvatarSeedAssetsAndPermissions|AttachmentFileAuthorization)$'` 检查文件回调的私有认证和逐项权限。独立[本机栈](deploy/local/README.md)确认 27 张头像就绪、健康检查成功，网关对该回调返回 404。
- Android 外部联调仅用干净的本机测试栈（网关 28130、收件箱 28135），需 Go 编译[回环宿主](tests/fixtures/chat/chat-queue-device-fixture.go)。在 Android 工程设置 `SKIFF_LOCAL_DEPLOY_DIR` 指向该栈的 `deploy/local`，以 `SKIFF_GATEWAY_INTEGRATION=1 ./gradlew :app:testDebugUnitTest --tests com.paico.mobile.GatewayIntegrationTest --rerun` 验证。新账号从无派派开始，按 Host v1 绑定、首建并验证同意图重放；设备请求按会话回读决策卡。
- 在根目录另起 `sh server/test-message-resources.sh preview`，用本次回环地址设置 `RESOURCE_SNAPSHOT`，运行 `:app:testDebugUnitTest --tests com.paico.mobile.MessageResourcePreviewTest --rerun`。取消会更新资源版本，每次写验收均重建样本。两组环境条件不齐时的跳过不算通过。

## 分组索引

### API 与真实问答

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| 桌面切号与宿主隔离 | `go test -race -count=1 ./packages/host ./node-runner -run '^Test(HostAccountRoundTrip\|DesktopAccountProfile\|HostRestrictedChat\|WorkerProcessTreeCancellation)$'`；构建桌面后 `node --test apps/desktop/test/runner-config-ipc.test.cjs`。同一隔离目录 A → B → A，核对身份、停止旧进程、拒绝旧配置、工作文件夹、提示、CLI 登录目录和本地记忆恢复。 |
| 编号接口 | [记忆 M-1](tests/api/memory/cases.py) · [任务 T-1](tests/api/tasks/cases.py) · [入站 I-1](tests/api/ingress/cases.py) · [密钥 S-1](tests/api/secrets/cases.py) · [模型 / 对话 / 联网 Q-1～4](tests/api/chat/cases.py) · [技能 SK-1](tests/api/skills/cases.py) · [MCP-1](tests/api/mcp/cases.py) |
| 手工 API / 真实问答 | [公共步骤](tests/api/README.md#手工验收)、[Skill](tests/api/README.md#skill-加载)、[记忆](tests/api/README.md#记忆)、[MCP](tests/api/README.md#mcp) |
| 运维台与设备更新 | [P-1、P-8、P-9](tests/api/README.md#平台接口选测)：匿名 404、无效更新拒绝与合成设备接单。回环自检：`(cd tests && python3 -B -m unittest api.test_e2e_harness api.test_dev)`。 |
| 会话附件 | 隔离 PostgreSQL：`go test -race -count=1 ./server ./node-runner -run '^Test(P2PTransferEndToEnd\|ChatUploadCleanup\|SessionAttachmentsPostgres\|LocalFileRefsAdmissionQueueRetryAndHistory)$'`。检查跨机落盘、删会话、离线重连、原件保护、越界拒绝与配额回收。 |

### 单测与集成：服务、引擎和设备

建派、双默认与 GitHub 登录恢复：`go test -race -count=1 ./server ./node-runner -run '^Test(PaiBootstrapAndCleanup|HostModelSelection|NodeAgentWorkerDefaults|DeviceToolsWebSocket|GitHubDeviceFlow)$'`（隔离 PostgreSQL）。删除最后一位后核对空工作台及重连清理；生成失败同 ID 重试，检查技能、MCP、双语简介和 SSE。iOS 单测 `DeviceToolsTests/testCloudLoginRestoresAfterHostRefreshAndForeground` 验证回前台续查。

宿主 v1：仅在一次性回环 PostgreSQL 16 设置 `SKIFF_TEST_DATABASE_URL`，Node 24 在 PATH，使用已缓存的 Go 模块。单项可直接按名称选跑：

```bash
go test -race -count=1 ./server -run '^TestHost(FirstLostHeaders|Loop|WorkerRevoke)$' -v
go test -race -count=1 ./packages/host ./node-runner -run '^Test(Host.*|ServerEnableAgent|WorkingFoldersRevoke|WorkingFoldersWaitingAfterReconnect)$' -v
```

分别检查 HTTP 提交后未出响应头的重投、独立客户端同/异意图争用、四种节点读取的完整能力、断链与旧代、记忆失效及双节点真实派工撤权。Worker 集成用隔离 HOME 和合成托管 CLI，非真实服务商登录。缺 PG 或 Node 24 导致的 skip 不计通过。全量 race 含千次调度，可设 `GOFLAGS=-timeout=40m`。

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| 宿主协议与消息对账 | `go test -race -count=1 ./packages/host ./packages/protocol ./server/... ./node-runner -run '^Test(Host.*\|ExactClientMessage\|WorkspaceMemoryBoundary\|LegacySourceTags\|MemorySaveStatusSSEOnly\|ConnectTwoStageRegisterAndHeartbeat)$'`。隔离 PostgreSQL 16 验证只读对账、工作台与 SSE 记忆隔离；[共用样本](packages/protocol/testdata/host-v1) 覆盖帧、HTTP、错误和事件，未接通的宿主路径仅验契约。 |
| Go / Node 单测 | [服务](server) / [设备](node-runner) / [协议](packages/protocol) 按 Go 包和 `-run`；[对话运行时](runtime/bot-runtime) / [桌面](apps/desktop/test) 用 `--test-name-pattern` |
| 客户端单测 | [Web](apps/web/src) 用文件名和 `-t`；[Apple](apps/mobile/ios/PaiCoTests) 用 `-only-testing`，[Android](apps/mobile/android/app/src/test) 用 `--tests` |
| 设备回执与交接 | 隔离 PostgreSQL：`go test -race -count=1 ./server -run '^Test(SessionHandoffHistoryBudget\|DeviceHandoffReceiptHistory\|HandoffHistoryBoundaries\|ReceiptBindingPreservesUntrustedText\|ReceiptConsumesSiblingDevice)$'`。核对回执原请求、交错消息、私密来源、断线终态、并行设备与只读记忆授权。 |
| 系统时区与定时任务（#685） | 独占 PostgreSQL：`go test -count=1 ./server -run '^Test(RegionalWorkspace\|LosAngelesScheduleTransitions\|ScheduleCron\|SchedulesPostgres\|ScheduledReceiptAggregation)$'`。Web / Electron `src/api/systemZone.test.ts`、`src/api/remote.test.ts`；Apple `test686SystemZoneSync`、`testScheduleRESTManagementContract`；Android `AuthRenewalTest`、`SchedulesTest`、`SystemZoneTest`。检查仅差异上报、并发去重、换号与失败恢复、`profile.updated` 不反写、重复值不发事件、Token 自然日、已建任务时区不变与夏令时。 |
| 工作文件夹申请（759） | 独占 PostgreSQL 16、Node 24、macOS APFS：`go test -race -count=1 ./packages/protocol ./node-runner ./server -run '^Test(WorkingFolderGrant.*\|HostConcurrentDesktopWorkers\|ActionBridgeReplay\|IngressMemoryAndSecretGrants)$'`，`node --test runtime/bot-runtime/skiff-mcp.test.mjs`。核对单根、三根、原子失败、重放与撤销、越权、离线、回执和立即派工。 |
| 实体机额度（660） | `go test -race ./node-runner -run '^Test(CodexQuota.*\|CodexResetCredit.*\|ConnectTwoStageRegisterAndHeartbeat)$'`；隔离 PostgreSQL：`go test -race ./server -run '^Test(660.*\|NodeTelemetryHeartbeatAndWorkspace)$'`；`node --test --test-name-pattern=660 runtime/bot-runtime/{pi-rpc,user-cli}.test.mjs`。检查官方只读 `account/rateLimits/read` 非阻塞、缓存与换号清除。 |
| 用量计量 | `go test ./node-runner -run '^TestWorkerUsage'`；检查实际报告、续跑和取消。 |
| 托管工具扩充（736） | `go test -race -count=1 ./node-runner ./packages/protocol ./server -run '^Test(ManagedCLIReleaseAssets|ManagedCLIPrivateAdapters|HostRestrictedChat|ExternalEngineCapabilities|ManagedToolboxExpansion)$'`（隔离 PostgreSQL），Node 24 跑 `node --test runtime/bot-runtime/host.test.mjs`。独立临时 HOME 和空 `state_dir` 下用 [本机托管工具箱](node-runner/README.md#本机托管工具箱) 的 `-local-cli install`、`probe` 逐项验证版本与 `needs_login`；不得使用日常登录。四端复测下列设备用例。 |
| 实体电脑托管 CLI（658） | `go test -race -count=1 ./node-runner -run '^TestManagedCLI'`（未安装、需登录、就绪、有更新四态；本地模拟源、校验、取消、版本保护、登录与派工）；隔离 PostgreSQL：`go test -count=1 ./server -run '^Test(ManageNodeCLI\|ManagedProbeSanitization\|RemoteEnableDiscoveredAgentAndDispatch)$'`。Web NodeView「managed CLI」、Electron `runner-config-ipc.test.cjs`、iOS `testManagedCLITransitions`、Android `AgentConfigurationTest.managedCLITransitions` 和 `ManageAgentsUiTest#managedCLI`。 |
| 本机工作文件夹授权（670） | `go test -race -count=1 ./node-runner -run '^Test(WorkingFolders.*\|.*NativeProject.*\|WorkerProcessTreeCancellation\|ResourceSourceIdentity)$'`；隔离 PostgreSQL：`go test -race ./server -run '^Test(WorkingFoldersReadOnly\|NodeTelemetryHeartbeatAndWorkspace\|WorkerDecisionConversationLifecycle\|MessageResourceIntegration)$'`。桌面构建后跑 `runner-config-ipc.test.cjs` 和 `chat-files.test.cjs`，Web NodeView「working folders」，Apple `testManualClientUpdate` 和 Android `NodeScreenUiTest#manualClientUpdate`。核验多选、逐项移除与跨号隔离，拦截父级 Git、多根、链接和续跑越界，检查各 CLI 沙箱参数、撤销停进程及远端只读；与 671 联跑，未授权与撤销须在回执和任务列表返回 `folder_grant_required`，不混同普通取消。 |
| 设备环境变量密钥（758） | 隔离 PostgreSQL 16、Node 24：`go test -race -count=1 ./packages/devicesecrets ./packages/host ./node-runner ./server/... -run '^Test(LocalSecrets|HostSecretSaveMasksTurn|SecretInjectionAndBurn|DeviceSecrets|SecretActions|IngressMemoryAndSecretGrants|ActionBridgeReplay|MCPResourceAndActions|CloudEnvelopeIsolation)$'`。覆盖本机加密与隔离、在线增改删查、离线拒绝、整组授权、实际子进程及输出脱敏、外部入口拒绝与远程 MCP 认证。 |
| 设备派工与执行失败（671） | `go test -race -count=1 ./node-runner ./packages/protocol -run '^Test(671.*\|CloudWorkspaceErrorFrame\|SecretInjectionAndBurn\|PiWorkerContainerAdmission\|ContainerAgyUnifiedProfileAtLaunch\|FailureConclusionPreservesEvidence)$'`；独占 PostgreSQL：`go test -race -count=1 ./server -run '^Test(671.*\|AsyncDeviceReport\|ScheduledReceiptAggregation\|CollaborationRequestFailureAfterDispatch)$'`；`node --test runtime/bot-runtime/{skiff-mcp,pi-worker}.test.mjs`（Pi 需依赖和 OpenSSL）。离线设备接口 T-12。 |
| 设置 → 更新（757） | [Web 与 Electron 界面](apps/web/README.md#客户端更新)、[桌面更新器](apps/desktop/README.md)、[Apple](apps/mobile/ios/README.md)、[Android](apps/mobile/android/README.md#客户端更新)。合成双通道，核对同版本构建号、正式版优先、乱序与部分失败、通知和商店链接。仅隔离身份，不发真实通知、不下载安装正式包。 |
| 手动更新（674、704） | 隔离 PostgreSQL：`go test -race -count=1 ./server ./node-runner -run '^Test(NodeVersionGate\|NodeUpdateHTTP\|NodeUpdateConfirmationAndDrain\|ConnectTwoStageRegisterAndHeartbeat)$'`；`npm --prefix apps/desktop run build && node --test apps/desktop/test/app-updater.test.cjs`。核对旧 `auto_update` 读回 false、旧值为 true 时仍需确认、远程直调只发一次、检查不下载、签名校验与回滚。Web 选 NodeView「remote update」、LoginScreen、NotificationCenter、SettingsDialog 的更新用例；Apple `AppUpdateTests`、`testManualClientUpdate`；Android `AppUpdateTest`、`NodeScreenUiTest#manualClientUpdate`、`TransferSettingsUiTest#updateNotificationsAndBetaPreference` 和 `#preloginUpdateGate`（HTTPS 回环）。 |
| ChatGPT 登录（649） | `go test ./server -run '^Test649ChatGPTCallback$'`；Pi `node --test --test-name-pattern='608-3\|649-3' runtime/bot-runtime/pi-rpc.test.mjs`；管理员设备码见上面的浏览器隔离预览。只使用合成挑战，不采集真实回调。 |
| Pi 环境代理（650） | Node 24 + OpenSSL：`node --test runtime/bot-runtime/{proxy,web}.test.mjs`。本地 TLS 代理验证设备码、轮询与换票，Core 和回环直连；另验网页 DNS、代理隧道与重定向拦截。 |
| 手机派派信息（682） | iPhone `PaiCoUITests/PaiCoUITests/testPhonePaiInformation`、`testMemberInformationAvatarAndSkillSheetNativeControls`，Android 手机 `PaiInformationUiTest#phonePaiInformation`，本机静态 Web 构建用 `node tests/ui/skills/member-skills-browser.audit.cjs info`。隔离预览检查明暗、空配置与已添加、添加入口、切换历史后旧响应不覆盖当前资料、窄屏重试。 |
| 派派明文记忆 | Node 24 下 `go test -race -count=1 ./packages/host ./node-runner -run '^TestHost(Memory.*\|Night\|Primary\|ConcurrentMemoryAndWithdrawal\|LegacyMemory\|Runner)$'`。核对目录权限、原子写与快照、归档、迁移、增量、撤回指纹、设备密钥和读写越界，隔离 CLI 替身验证夜间对话工具链与 09:00 补跑；不代表真实供应商效果。 |
| 记忆来源、撤回与并发 | `go test -race -count=1 ./packages/host ./server -run '^Test(Host.*\|SecretSourceCrossTurnProtection\|OwnerTurnSecondSecretAfterRedaction\|MemoryReadOnlyIngressBoundToActiveTurn\|WorkspaceMemoryBoundary)$'`。检查同轮密钥处理后才授权落盘、旧代与重复提交拒绝、并发版本冲突、撤回不复活、夜间游标、非 GET 405 和工作台零正文。 |
| 定时结项与设备回执（653） | 独占 PostgreSQL：`go test -count=1 -v ./server -run '^Test(653.*\|ScheduledReceiptAggregation\|SchedulesPostgres\|DeviceHandoffReceiptHistory\|CollaborationRequestFailureAfterDispatch)$'`；Node 24：`node --test runtime/bot-runtime/{external-chat,skiff-mcp}.test.mjs`。核对同轮结项、撤权、静默与唯一完整结论。 |

### UI 与交互回归

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| [界面](#ui) | 交互和视觉分判。Web / Electron [按业务找脚本](tests/ui)；移动端按类或方法筛选 |
| 设备密钥（768） | Web 选 `nodeSecrets.test.ts`、`HostDevices.test.tsx` 和[浏览器及桌面实拍](tests/ui/README.md#设备密钥)，Apple 选 `DeviceSecretsTests`、`DeviceSecretsUITests/testDeviceSecrets`，Android 选 `SecretsApiTest`、`HostFlowUiTest#deviceSecrets`。仅用隔离合成数据，验证条件新增冲突保留输入（409 `secret_exists`）、更新不传 `create_only`、空白、掩码、取消删除、拒绝重放、瞬断、离线、撤权、切号和迟到回执。禁采输入值、请求体或调试跟踪。 |
| 设置与账号级 MCP | [Chrome / Electron](tests/ui/mcp/mcp-browser.audit.cjs)；Apple `DevicePreferencesTests`、`MCPServersUITests/testManagement`；Android `NodeScreenUiTest#deviceNavigation`、`McpUiTest`。核对账号级扩展不依赖设备。 |
| 退出登录与注销账号（761） | Web `src/components/AccountCenter.test.tsx`、`App.test.tsx -t 'keeps five mobile nav\|stays signed out\|clears on sign-out'`，Chrome 与桌面用 [本机预览](tests/ui/account/account-safety.audit.cjs)（`VITE_MODE=preview`、本机 `SKIFF_QA_URL`、`SKIFF_QA_DIR`）。[Apple](apps/mobile/ios/README.md) 选 `testAccountSignOutAndDeletionSafety`、`testAccountDeletionPhrase`， [Android](apps/mobile/android/README.md#退出登录和注销账号) 选 `AccountSafetyUiTest`。仅用隔离合成身份，核对退出与注销分离、严格双语确认、验证失败和切号。 |
| 账号中心联系方式（681） | Apple `PhoneAuthUITests/testLinkAndChangePhoneWithCodes`，Android `PhoneAuthUiTest#linksAndChangesPhoneAfterExistingContactVerification`，Web / 桌面 `src/components/AccountCenter.test.tsx -t 'falls back to the email\|expands just one mobile contact\|verifies the old contact'`。浅深色检查已验证值前无圆点、长值单行省略、读屏保留验证状态，未绑定时仍能点入绑定。 |
| macOS 系统权限（692） | Web `npm --prefix apps/web test -- src/components/{NodeView,SettingsDialog}.test.tsx`，桌面构建后 `node --test apps/desktop/test/folder-permissions.test.cjs`。Chrome / Electron [权限和配置本机](tests/ui/README.md#本机新手提示与智能体帮助)：刷新只列出上次结果，单项检查不改工作文件夹，批量请求被拒绝。 |
| 桌面安装与设备帮助（697、700、705） | [隔离安装与分区帮助](tests/ui/README.md#本机新手提示与智能体帮助)跑 `desktop-installs`、`local-setup`、`section-help`。检查工具仓清单、静默核实、「＋」安装进度、失败重进、新手配置、每个标题仅一个问号。构建后 `node --test apps/desktop/test/{runner-config-ipc,account-agent-ipc}.test.cjs` 验证账号与节点隔离。Apple 在 iPhone、iPad 串行跑 `test667AgentHelp`；Android 手机、平板跑 `NodeScreenUiTest#agentHelp667`、`#deviceNavigation`。清单、安装互斥、重试清理与外部工具保护：`go test -race -count=1 ./node-runner -run '^Test(DesktopToolboxCatalog\|ManagedCLI)'`。 |
| 本机新手提示和智能体帮助（667） | Web `npm --prefix apps/web test -- src/components/NodeView.test.tsx -t '667\|managed CLI'`，桌面构建后 `node --test --test-name-pattern=667 apps/desktop/test/desktop-settings.test.cjs`。Chrome / Electron [隔离首屏](tests/ui/README.md#本机新手提示与智能体帮助)。Apple `test667AgentHelp`、Android `NodeScreenUiTest#agentHelp667`。 |
| 设备详情更新与重置卡（672） | Web / 桌面 `npm --prefix apps/web test -- src/components/NodeView.test.tsx src/api/remote.test.ts -t 'remote update\|manual node update\|managed CLI\|Codex reset cards'`。本机 Vite 用 `VITE_MODE=preview`，设置 `SKIFF_QA_URL`、`NODE_PATH` 后跑 [Chrome / Electron 脚本](tests/ui/devices/update-reset.audit.cjs)。Apple `testClientUpdateReceiptAndReconnect`、`testManualClientUpdate`、`testCodexResetCardsAfterDefaultInBothThemes`，Android `NodeScreenUiTest#manualClientUpdate`、`#clientUpdateConflict`、`CodexResetCardsUiTest`。仅合成数据，核对两个「···」入口的紫蓝点、设置和详情无自动更新开关、测试版渠道、桌面通知和设置更新页手动更新、重连回滚、查看与取消零兑换、确认单次、自动关闭、顶部反馈和超时重查。 |
| 对话头像与派派分组 | Web `App.test.tsx -t 'keeps Pai presence\|current first shortcut\|skips deleting chats\|narrow drawer on first'`，Apple `HostSetupTests/testChatIdentity`、`testSidebarB2SparseReadOnlyAppearance`、`testSidebarAlwaysVisibleComposeAndStatusAlignment`，Android `HostFlowUiTest#chatIdentity`、`MemberInteractionUiTest#headingDetailsAndExplicitNewConversations`。核对 36 头像、长名和状态点、读屏在线与断线、工作电脑仅在信息页，以及空组新建、草稿与排序首条、行尾独立。 |
| 派派详情与会话记录 | Web `App.test.tsx -t 'real history times\|phone history actions'`，Apple `testPaiDetailsHistoryNavigation`、`testHistoryDeleteRequiresConfirmationAfterReading`、`HostWorkspaceTests/testMemoryAccessAndRevocation`，Android `HostFlowUiTest#chatIdentity`。实点信息和记录、打开第二条并返回、取消删除，核对记忆离线或撤权后无正文。 |
| 桌面右栏与手机运行面板 | `npm --prefix apps/web test -- src/App.test.tsx -t 'resets desktop Pai details\|starts member details'`，切派派与重开时「信息」排第一且选中；[预览](#ui) `python3 tests/run.py ui/chat/chat-queue-browser.audit.cjs running`，Apple `testRunningBookmarkAndSendButtonInBothAppearances`、Android `RunningBookmarkUiTest#rotatePhoneSheet`；检查设备与协作分组、关闭、单项停止和阅读位置。 |
| 连续复制与顶部提示（664） | [隔离预览与反例](tests/ui/README.md#连续复制与顶部提示) · Web / 桌面 `Toast.test.tsx`、`DeviceToolsSection.test.tsx` · Apple `PaiCoTests/test664RepeatCopy`、`test664RepeatToastRefreshesDeadline`，`test664MessageCopy` · Android `NotificationCenterTest`、`ChatReplyUiTest#repeatMessageCopy`。 |
| 连续输入与草稿预览 | Web / 桌面 `npm --prefix apps/web test -- src/App.test.tsx -t 'without sorting sessions'`；Apple `-only-testing:PaiCoTests/PaiCoTests/testDraftEditsPublishOnlyPresenceToWorkspace`；Android 平板 `SessionTabsUiTest#draftEditsReuseShortcutsAndKeepPreviewLive`。检查首字、续写、清空及列表预览；性能对照用 20 会话、4 标签、2 / 100 条消息，首字与其后 12 键分开统计。 |
| 接入自动同步（#750） | Web `App.test.tsx`、`HostSetup.test.tsx`、`HostAcquisition.test.tsx`；Apple `HostWorkspaceTests`、`testForegroundAndNetworkRecoveryRestartStreamAndSnapshotWithinOneSecond`；Android `SyncDeltaTest`、`NotificationsTest`、`HostAccessUiTest`、`HostFlowUiTest`。等待时静置 30 秒无工作台轮询；异端接入、断线恢复按 SSE 追平，失效立即撤权但不闪错误页，400 不自旋，失败重试不重放写操作。 |
| 宿主 v1（#713、#714） | 对照[共用样本](packages/protocol/testdata/host-v1)，按 [Web / Electron](apps/web/README.md#宿主协议隔离验收) 跑宿主单测、`src/components/BotView.test.tsx`（静态渲染无宿主授权）、`HostWorkspace.audit.cjs` 和 `HostSetup.audit.cjs`；[Apple](apps/mobile/ios/README.md#签名与测试) 跑 `HostWorkspaceTests`、`HostSetupTests`；[Android](apps/mobile/android/README.md#android-宿主-v1-隔离验证) 跑 `Host*Test` 单测、`HostFlowUiTest`、`HostAccessUiTest`。检查简例无授权、首建冲突或丢回执只回读、断流撤下记忆、扩展默认隐藏。联跑 #657、#711；真实离线拒收、原键重发与查键另用隔离 Core、网关、通知和 WS 宿主验证。 |
| 失败气泡与手动重发（#711） | [四端夹具与界面](tests/ui/README.md#消息发送失败与重发710)，另跑 Web `src/App.test.tsx -t 'platform-unavailable'`、Apple `testUnusedDraftWireAdmissionRetryAndEarlyStream`。隔离 PostgreSQL 16 跑 `go test -race -count=1 ./server -run '^Test(ExactClientMessage\|ChatIntentReceipt\|ForegroundAdmissionFact\|ForegroundQueueEventsReachBothNotificationClients\|Quoted.*)$'`。核对丢回执只读查键、两端事件乱序、等待接手与排队、同键同引用版本重发；宿主离线拒收另验。 |
| 直发、真增量与历史窗口 | 独占 PostgreSQL：`go test -count=1 -v ./server -run '^Test(Foreground.*\|ChatIntentReceipt\|WorkspaceWindow\|WorkspaceDelta.*)$'`；Apple `testMessageWindowChanges`、`testIdleReceiptKeepsBubbleUntilClaimWithoutOpeningQueue`；Android `SyncDeltaTest`、`ChatQueueTest`；Web / 桌面 `src/api/workspaceSync.test.ts`、`src/App.test.tsx -t 'mid-generation\|foreground workspace recovery'`。比较同一游标 20 会话 140 条的字节数，检查待接手、真实排队、改写、删除和等时分页。 |
| 流正文隔离 | Apple `WorkspaceDeltaStreamTests/testBodyOnlyDeltasDoNotPublishWorkspace`、`testStreamBlocksReuseClosedParagraphs`；Web / 桌面 `src/api/chatStreams.test.ts`；Android `SyncDeltaTest`。首片后连续 100 个正文增量只通知同轮气泡；校验跨轮迟到事件、断序恢复、改写重置与终态交接。 |
| Apple #648 长历史发送白屏 | `-only-testing:PaiCoTests/PaiCoTests/testSendKeepsRichHistoryVisibleUntilFirstToken`：48 条高低混排消息，检查发送前、本地气泡与首字等待时消息区截图像素。另在 iPad、iPhone 跑键盘与搜索用例。 |
| Apple #652 键盘下翻历史后发送 | `-only-testing:PaiCoUITests/PaiCoUITests/test652SendFromHistoryWithKeyboard`：iPhone 竖屏、iPad 横屏打开软键盘，连发后拖回历史再发送，检查消息区连续截图和流尾可见性。 |
| 长历史会话切换 | Apple `PaiCoTests/PaiCoTests/testVisibleConversationDoesNotRepublishUnchangedState`、`PaiCoUITests/PaiCoUITests/testGrowingTranscriptStaysVisibleWithKeyboardAndDoesNotPullHistoryDown`、`PaiCoUITests/GlobalSearchUITests/testJumpToMessageInMiddleOfHistory`；Web / 桌面 `npm --prefix apps/web test -- src/components/components.test.tsx -t 'chat Markdown'`；Android `ChatReplyUiTest#sessionAndAccount`。20 会话、4 标签、每会话 80 条混合消息，分列首切与往返的主线程 CPU、行构建和解析次数；另验草稿、引用、未读和吸底。 |
| 消息引用与待答 | [契约](server/README.md#消息引用与待答) · [四端单动作](tests/ui/README.md#消息引用与待答) · 隔离 PostgreSQL `go test -count=1 -v ./server -run '^Test(Quoted.*\|WorkerDecisionConversationLifecycle\|MessageResourceIntegration)$'` · [Q-4 与授权 dev reply](tests/api/README.md#dev-定向问答) |
| [画布 v1](packages/protocol/message-resources.md#画布-v1) | 独占 PostgreSQL 16 和 Redis：`go test -race -count=1 -v ./packages/canvas ./packages/host ./server -run '^Test(Canvas.*\|ContractMatchesHandlers)$'`。验证静态像素、越权、版本冲突、PUT 与 chat 交错、原键查证、交付水位和冻结输入。Node 24：`node --test --test-name-pattern=canvas runtime/bot-runtime/host.test.mjs`；边缘隔离：`python3 tests/security/gateway/verify-nginx.py`。 |
| 消息资源 | [文件、传输与作品契约](packages/protocol/message-resources.md) · [隔离服务回归](server/README.md#消息资源) · [四端单动作与本机联调](tests/ui/README.md#消息资源) |

### E2E、恢复与专项

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| 跨功能 E2E | [记忆与设备](tests/e2e/lifeline/README.md)（Node 20+，M1–M4、C1–C6 不同于 API 编号）· [本机工作台](deploy/local/README.md) · [排队与打断](deploy/local/README.md#连发排队停止与打断验收) · [事件](tests/e2e/events/verify.py) |
| 隔离恢复与稳定性 | [升级、账号隔离、重连、配额、并发与调度](tests/api/README.md#隔离与恢复选测) |
| 专项 | [网关与钥匙串](tests/security) · [Linux 沙箱](runtime/bot-runtime/test-linux.sh) · [部署契约](deploy/test_contract_checks.py) · [平台同步](scripts/test_sync_platform_base.py) · [图标](tests/ui/branding/README.md)。容器、数据库和 macOS 测试用户须隔离 |

## MCP 选测示例

**只改 Web 列表加载失败提示**：选[组件测试](apps/web/src/components/McpDialog.test.tsx)一条，核对不显示上游诊断、重试后显示空态。界面改动另按 [UI](#ui) 看目标状态截图；只改排版就只看受影响端的视觉，不测工具调用。

```sh
npm --prefix apps/web test -- src/components/McpDialog.test.tsx -t 'retries list failures'
```

**技能、远程 MCP 与任务**：隔离 PostgreSQL 下运行 `go test -race -count=1 ./server -run '^Test(OwnerSkillActions|MCPResourceAndActions|ToolGrantCeiling|HostLoop|WorkspaceSearch|WorkspaceDeltaCommittedLocalProjections|TaskCollaborationContextIsolation|RestrictedTaskAccessDenied|IngressGrantRevocation|TaskReopenSSE|EllaCreatePaiInOwnerTurn)$'`。覆盖直发授权、跨账号拒绝、凭据保护、超限提示、历史编号检索、任务增量、重开与协作隔离；动作契约用 Node 24 执行 `node --test runtime/bot-runtime/{host,skiff-mcp}.test.mjs`。

**改共享 `findActions` 分页**：选[运行时测试](runtime/bot-runtime/skiff-mcp.test.mjs)两条，覆盖内置动作排序与翻页、远程 MCP 混排与停用，不跑管理界面。

```sh
node --test --test-name-pattern='discover live account MCP|discovery pages bounded' runtime/bot-runtime/skiff-mcp.test.mjs
```

桥接模拟不证明第三方调用。发现或调用链变更还要按 [MCP 真实问答](tests/api/README.md#mcp)核对启用、实际调用随机码和停用反证；影响技能装载时再补 [Skill 问答](tests/api/README.md#skill-加载)。两端都改，用 UI 创建、停用同一服务，接口回读。

## UI

- 独立任务与搜索（744）见[客户端选测](tests/ui/README.md#任务与历史搜索)。本地真实栈按[隔离要求](#预检与补齐)跑 `python3 tests/run.py e2e/workspace/verify.py` 和 `python3 tests/run.py ui/tasks/verify_tasks_browser.py`。夹具另用 `node --test tests/e2e/lifeline/beta-lifeline-smoke.test.mjs`。

按 [DESIGN.md](DESIGN.md) 用真实 Chrome、模拟器或真机看深浅色、宽窄屏和浮层边界。交互另验操作前后、失败重试与重开。拦截或预览样例不证明后端生效。

- Web / Electron：按脚本开头准备本机预览、`SKIFF_QA_URL` 和能解析 Playwright 的 `NODE_PATH`。入口：[技能挂载](tests/ui/skills/member-skills-browser.audit.cjs) · [任务编号](tests/ui/tasks/task-codes-browser.audit.cjs) · [入站](tests/ui/ingress/member-connectors-browser.audit.cjs) · [会话与模型](tests/ui/chat/session-switch-browser.audit.cjs)。
- [单动作与定点截图](tests/ui/README.md)：`python3 tests/run.py ui/mcp/mcp-browser.audit.cjs chrome dark refresh`。按业务 → 页面 → 动作在启动前选定，只跑受影响端、主题和视口；共用组件再补代表调用方。
- [iOS / iPadOS](apps/mobile/ios/README.md#签名与测试)：把单测参数替换为 `-only-testing:PaiCoUITests/MCPServersUITests/testAddFormDarkEnglish`。
- [Android 定向截图](apps/mobile/android/README.md#定向截图)：选 `McpUiTest#retryEmptyLightChinese`、`MemorySaveHintUiTest#captureAndVerifyMemorySaveHintsInLightAndDark` 或 `HostFlowUiTest#deviceSecrets`。

## 记录与验收

- 项目入口按次分配 Git 忽略的 `tests/.runs/<ID>/`，也可接入个人 `engineering-test` 的活动 `RUN_DIR`。其他工具先 `OUT=$(python3 tests/run.py --start) || exit 1`，将脱敏报告、截图写入 `"$OUT"`。
- 不存原始日志或敏感内容，不能隔离就停止采集。默认保留记录，获准才按 ID 清理，审定的脱敏基线另存。只回收本轮测试资源并恢复偏好。
- 记录版本、环境、运行 ID、命令、用例、预期与实测、证据和补跑计划。`PASS` 要有实证，断言失败记 `FAIL`，部分验证记 `PARTIAL`；`SKIP` 须注明不适用或豁免原因。零命中、模拟、dry-run 不替代实跑，必测未验完不报全绿。
- **发布**：仅正式发版准备或负责人、开发者明确要求时按门禁跑全量；`--suite all` 只覆盖对应套件。发布后另获授权，在隔离栈核对目标版本、网关健康及实际模型，跑 M-1 与受影响核心旅程，单列结果，不替代发布前验收。
