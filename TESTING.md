# 派派协作测试

从仓库根目录执行。先看差异和调用方，列出 **变更 → 受影响行为与风险 → 最小可靠用例和断言**。分组只用来找入口，按需打开对应小节或脚本，不按模块数决定测试量。单条足够就只跑该条。

- 改共享依赖、鉴权、协议或数据模型，沿调用链补测兼容、拒绝、恢复和关键旅程。例如改权限对照主人与受限入站（I-2）；改 SSE 在受影响端各抽一条保存 → 同步 → 重开。
- 范围不清就说明疑点，补查调用方和契约再选测，列出剩余风险。真实线上或集成 Bug 必须[追加独立编号](tests/api/README.md#追加回归条款)，确认修前失败、修后通过，不重排旧编号。

## 预检与补齐

- 连接环境前按 [OPS.md](OPS.md) 核对目标、授权和 `.ops.local/` 清单。脚本要求仓库外文件时仍用受控外部路径，不能直接传入仓内副本。运维记录留在 `ops/.runs/`，测试另用 `tests/.runs/`。
- 只查所选用例的版本、服务、设备、样例和授权。共享 dev 只做获准的[单条只读检查](tests/api/README.md#平台接口选测)或[专用账号定向问答](tests/api/README.md#dev-定向问答)，允许正常通知；个人账号仅按需切换只读或反馈排查。破坏性、跨号写入、真实回调与设备故障必须独占隔离，不碰生产。
- 写入、跨号或设备操作按[隔离实跑](tests/api/README.md#隔离实跑)确认 HTTPS 网关 `/__gateway/readyz` 就绪、仓库外授权文件和双引擎可用，再设 `PAICO_E2E_ISOLATED=1`。按编号核对[整理、计量与设备条件](tests/api/README.md#怎样读成绩单)。UI 用独立存储，确认驱动、构建与截图能力。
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

使用独占 PostgreSQL 16、Redis 7.4 和 Node 24。定向检查不能代替全量 race。双 WS 用隔离托管 CLI 替身，不能作为真实供应商登录证明。

```sh
go test -race -count=1 ./packages/host ./node-runner ./server -run '^Test(Host.*|CoreWithoutCloud|LegacySourceTags|WorkspaceBaselineFreshAndIdempotent|WorkspaceMemoryBoundary|ForegroundQueueFIFOAttachmentsAndRecovery|ForegroundStopInterruptFenceAndPreserveWork|ChatIntentReceipt)$'
node --test runtime/bot-runtime/host.test.mjs
npm --prefix apps/desktop run typecheck && npm --prefix apps/desktop test
python3 -m unittest discover -s deploy
```

检查未知 CLI、版本变更、原生读写与命令请求被拒；宿主断线后 409、同键重放、队列失效、在线只读记忆不进工作台，以及 H1 派工到 E2 后撤销文件夹授权。`TestSessionAttachmentsPostgres` 验证本轮附件只传引用、重试复用及删除撤销；`TestFoundationAdmissionAndAgyRouting` 验证原卡授权和独立设备派工。下方旧云服务与 Core 记忆写入用例仅供迁移对照，不代表当前接口。

## 分组索引

### API 与真实问答

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| 云电脑个人云空间（#698） | Web `npm --prefix apps/web test -- src/App.test.tsx -t '686 cloud computer\|syncs visible devices'`，[Chrome / Electron](tests/ui/README.md#云电脑与-chatgpt-登录) 加 `CLOUD_STORAGE_ONLY=1`。Apple `testCloudComputerNavigation`、Android `NodeScreenUiTest#cloudComputerNavigation`。检查容量为静态文字、分段条和图例齐全，点击不打开弹层，事件仍触发回读。 |
| 编号接口 | [记忆 M-1](tests/api/memory/cases.py) · [任务 T-1](tests/api/tasks/cases.py) · [入站 I-1](tests/api/ingress/cases.py) · [密钥 S-1](tests/api/secrets/cases.py) · [模型 / 对话 / 联网 Q-1～4](tests/api/chat/cases.py) · [技能 SK-1](tests/api/skills/cases.py) · [MCP-1](tests/api/mcp/cases.py) |
| 手工 API / 真实问答 | [公共步骤](tests/api/README.md#手工验收)、[Skill](tests/api/README.md#skill-加载)、[记忆](tests/api/README.md#记忆)、[MCP](tests/api/README.md#mcp) |
| 服务提供商与登录隔离 | [P-1～3、P-6、P-7](tests/api/README.md#平台接口选测)：运维台匿名 404、普通用户无云额度与提供商写权、管理员双默认与额度、云电脑 `exec` 和单派派 `chat` 独立覆盖与恢复。回环自测：`(cd tests && python3 -B -m unittest api.test_e2e_harness.Harness.test_platform_exec_and_pai_are_independent api.test_e2e_harness.Harness.test_platform_refuses_personal_chat_before_any_write)`。 |
| Token 与设备 | [P-4、P-5、P-8～10](tests/api/platform_checks/cases.py)：三周期分组合计与两账号隔离、`POST /api/v1/nodes/{nodeId}/update` 拒绝与合成桌面 202、云电脑 Pi 终态回读。离线派工原因另选 T-12。 |

### 单测与集成：服务、引擎和设备

宿主 v1：仅在一次性回环 PostgreSQL 16 设置 `SKIFF_TEST_DATABASE_URL`，Node 24 在 PATH，使用已缓存的 Go 模块。单项可直接按名称选跑：

```bash
go test -race -count=1 ./server -run '^TestHost(FirstLostHeaders|Loop|WorkerRevoke)$' -v
go test -race -count=1 ./packages/host ./node-runner -run '^Test(Host.*|ServerEnableAgent|WorkingFoldersRevoke|WorkingFoldersWaitingAfterReconnect)$' -v
```

分别检查 HTTP 提交后未出响应头的重投、独立客户端同/异意图争用、四种节点读取的完整能力、断链与旧代、记忆失效及双节点真实派工撤权。Worker 集成用隔离 HOME 和合成托管 CLI，非真实服务商登录。缺 PG 或 Node 24 导致的 skip 不计通过。全量 race 含千次调度，可设 `GOFLAGS=-timeout=40m`。

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| 宿主协议与消息对账 | `go test -race -count=1 ./packages/host ./packages/protocol ./server/... ./node-runner -run '^Test(Host.*\|ExactClientMessage\|WorkspaceMemoryBoundary\|NullableUploadTarget\|LegacySourceTags\|MemorySaveStatusSSEOnly\|ConnectTwoStageRegisterAndHeartbeat)$'`。隔离 PostgreSQL 16 验证只读对账、空值上传偏好、工作台与 SSE 记忆隔离；[共用样本](packages/protocol/testdata/host-v1) 覆盖帧、HTTP、错误和事件，未接通的宿主路径仅验契约。 |
| Go / Node 单测 | [服务](server) / [设备](node-runner) / [协议](packages/protocol) 按 Go 包和 `-run`；[对话运行时](runtime/bot-runtime) / [桌面](apps/desktop/test) 用 `--test-name-pattern` |
| 客户端单测 | [Web](apps/web/src) 用文件名和 `-t`；[Apple](apps/mobile/ios/PaiCoTests) 用 `-only-testing`，[Android](apps/mobile/android/app/src/test) 用 `--tests` |
| 方案 B：切模型续档与压缩（#687） | 隔离 PostgreSQL：`go test -race -count=1 ./server -run '^Test(SessionPiResume\|SessionEngineSwitchHandoff\|SessionHandoffHistoryBudget\|DeviceHandoffReceiptHistory\|HandoffHistoryBoundaries)$'`；`node --test runtime/bot-runtime/{pi-resume,pi-rpc,external-chat,memory-projection,token-usage}.test.mjs`。同绑定、同协议且窗口足够的 Pi 换模保留原生档，压缩成功保留摘要并重发记忆全页，失败不重置游标；换绑、丢档或超预算检查冷交接边界与缓存不重放。 |
| 离线提升（677） | `node --test --test-name-pattern='offline Google staging' runtime/bot-runtime/user-cli.test.mjs`；Node + 隔离 PostgreSQL：`go test -race -count=1 ./server -run '^TestProvider(OfflinePromotion\|LegacyGoogleThenCodex)$'`。仅合成登录文件，核对显式开关、源不变、检查回滚、跨用户分槽提交和拒绝覆盖。 |
| 共享服务提供商（665） | 隔离 PostgreSQL：`go test -race -count=1 ./server -run '^Test(Provider.*\|PrivateGoogleNotPublished\|SessionEngineSwitchHandoff\|SessionChatEngineLifecycle)$'`。Google 暂存 `node --test --test-name-pattern=665 runtime/bot-runtime/user-cli.test.mjs`；Web `npm --prefix apps/web test -- src/App.test.tsx -t '665'`；Chrome / Electron [隔离预览与管理台](tests/ui/README.md#云电脑与-chatgpt-登录)。Apple `CloudPreferencesTests`、`test663SavedChoices`、`test665PaiChoice`；Android `CloudModelsTest`、`CloudPreferencesUiTest`。核对无账号引导、默认生效摘要、独立覆盖及接口清空后回读。 |
| 云电脑智能体（#698） | Web `npm --prefix apps/web test -- src/components/CloudAgentList.test.tsx src/components/CloudModels.test.tsx src/api/cloudAgents.test.ts src/App.test.tsx`，另跑 [cloud-agents、cloud-switch、user-cloud](tests/ui/README.md#云电脑与-chatgpt-登录) 和 `section-help.audit.cjs`。iOS/iPadOS `CloudAgentListTests`、`CloudPreferencesTests`、`testCloudComputerNavigation`、`test663SavedChoices`、`testModelPickerStates`。Android `CloudModelsTest`、`CloudAgentListUiTest`、`CloudPreferencesUiTest`、`NodeScreenUiTest#cloudComputerNavigation`。检查个人云空间无查看入口、同名与停用项、固定来源编辑、停用默认和末项确认、取消零写、全关重开、撤权和草稿、事件回读与旧响应拒绝。 |
| 模型设置（#691） | Web `npm --prefix apps/web test -- src/components/CloudModels.test.tsx src/api/cloudAgents.test.ts`、`npm --prefix apps/web test -- src/App.test.tsx -t '686 cloud computer'`。Chrome / Electron 选 [cloud-agents、cloud-switch 和 engine](tests/ui/README.md#云电脑与-chatgpt-登录)。Apple `CloudPreferencesTests`、`test665PaiChoice`、`test663SavedChoices`、`testModelPickerStates`，Android `CloudModelsTest`、`CloudPreferencesUiTest`。核对生效来源、无清空入口、原位菜单、单选必填、显式关闭与不可调节省略、未知禁存、同名来源、缓存过期和切号、迟到响应、停用回退、冲突与失败保留草稿。 |
| 云电脑智能体（#702） | 隔离 PostgreSQL 16：`go test -race -count=1 ./server -run '^Test(ExecutionAgent.*\|ModelPickerReconnect\|PiWorkerPersonalDispatch\|ProviderInheritanceAndTenancy)$'`。核对跨实例并发、默认交接、显式全关与首次重启、按来源选模、旧偏好与撤权、本人 SSE、在途任务及实体机隔离。`TestExecutionAgentReconnect` 单测在线停用收到 `node.updated`（`resource_id=cloud`），断线期间全关，重连收到 `ready` 后回读仍全关。 |
| 管理台默认模型思考强度（#695） | 隔离 PostgreSQL 16：`go test -race -count=1 ./server/... -run '^Test(ProviderDefaultThinking\|ModelPickerContract\|ModelPickerReconnect)$'`；`npm --prefix apps/web test -- src/operations/SkiffCloudAgentsPanel.test.tsx`。Chrome 跑[服务提供商布局](tests/ui/README.md#运维台服务提供商)和 [engine](tests/ui/README.md#云电脑与-chatgpt-登录)。核对自定义名称、主题入口、按角色预选、可调必填与显式 off、不可调省略、未知重试、历史空值及个人覆盖兼容。 |
| 模型生效摘要与目录失效（#693） | 独占 PostgreSQL 16：`go test -race -count=1 ./server/... -run '^Test(ModelPicker.*\|ProviderInheritanceAndTenancy\|CloudLeaseRotation\|CloudDirectoryAccountAndLease\|ModelCatalogFlights\|PiWorkerPersonalDispatch\|GoogleWorkerPublicationFence)$'`。核对归属、显式同值、覆盖清理、来源脱敏、目录变化与 SSE 重连。档位对照 `node --test runtime/bot-runtime/{cloud-agents,pi-rpc,pi-worker,user-cli,external-chat}.test.mjs`、`go test ./node-runner -run '^TestAgy(PublishedThinking\|CachedVariantArguments)$'`。 |
| 云电脑归位设备、两层对话模型（#685） | 独占 PostgreSQL：`go test -race -count=1 ./server -run '^TestProviderInheritanceAndTenancy$'`。Web `npm --prefix apps/web test -- src/{App.test.tsx,api/{cloudAgents,remote}.test.ts,components/CloudModels.test.tsx}`；Apple `CloudPreferencesTests`、`NodeQuotaTests`、`PlatformChatDefaultsTests`、`test665PaiChoice`、`testModelPickerStates`；Android `CloudModelsTest`、`AgentConfigurationTest`、`CloudPreferencesUiTest`。验证无模型空态、同名来源、派派「信息」只写 `chat`、接口清空回退；云电脑按行只写 `agent`，保留旧 `exec` 兼容测试，不触发实体机 CLI、探测或智能体变更。 |
| 系统时区与定时任务（#685） | 独占 PostgreSQL：`go test -count=1 ./server -run '^Test(RegionalWorkspace\|LosAngelesScheduleTransitions\|ScheduleCron\|SchedulesPostgres\|ScheduledReceiptAggregation)$'`。Web / Electron `src/api/systemZone.test.ts`、`src/api/remote.test.ts`；Apple `test686SystemZoneSync`、`testScheduleRESTManagementContract`；Android `AuthRenewalTest`、`SchedulesTest`、`TokenUsageTest`。检查仅差异上报、并发去重、换号与失败恢复、`profile.updated` 不反写、重复值不发事件、Token 自然日、已建任务时区不变与夏令时。 |
| 云电脑原生 Pi / Agy（659） | 独占 PostgreSQL：`go test -count=1 ./server -run '^Test(PiWorkerPersonalDispatch\|GoogleWorkerPublicationFence\|UserCLIOnboardingAndDispatch\|PlatformModelPolicy)$'`；`go test ./node-runner -run 'TestPiWorkerContainerAdmission\|TestOuterSandboxRejectsUnverifiedExec'`；检查 Google 登录走 Agy，其他 OAuth 与全部 Key 走 Pi，不落盘、不交付刷新票；[沙箱实跑](node-runner/README.md#个人云电脑执行回归)；Web `src/App.test.tsx`、Apple `CloudPreferencesTests` / `test665PaiChoice`、Android `CloudModelsTest` / `CloudPreferencesUiTest`。 |
| 实体机与管理台额度（660） | `go test -race ./node-runner -run '^Test(CodexQuota.*\|CodexResetCredit.*\|ConnectTwoStageRegisterAndHeartbeat)$'`；隔离 PostgreSQL：`go test -race ./server -run '^Test(660.*\|NodeTelemetryHeartbeatAndWorkspace)$'`；`node --test --test-name-pattern=660 runtime/bot-runtime/{pi-rpc,user-cli}.test.mjs`。检查官方只读 `account/rateLimits/read` 非阻塞、缓存与换号清除；管理台有云额度，普通用户只有物理设备额度。 |
| Token 统计（662） | `node --test runtime/bot-runtime/{token-usage,external-chat,pi-rpc}.test.mjs`、`go test ./node-runner -run '^TestWorker(Usage.*\|SessionRefsForExternalAdapters)$'`、隔离 PostgreSQL `go test -count=1 ./server -run '^TestTokenUsage'`。Web / 桌面 `src/App.test.tsx -t 'Token Usage'`；Apple `TokenUsageTests/testUsage`、`PaiCoUITests/testTokenUsageFromSettings`，Android `TokenUsageTest`、`TokenUsageUiTest#usage`。[云电脑 Pi 隔离实跑](node-runner/README.md#个人云电脑执行回归)。核验派派与设备分模型总量、缺报不补零、缓存不单列、续跑、乱序、跨日、注销和独立刷新。 |
| 实体电脑托管 CLI（658） | `go test -race -count=1 ./node-runner -run '^TestManagedCLI'`（未安装、需登录、就绪、有更新四态；本地模拟源、校验、取消、版本保护、登录与派工）；隔离 PostgreSQL：`go test -count=1 ./server -run '^Test(ManageNodeCLI\|ManagedProbeSanitization\|RemoteEnableDiscoveredAgentAndDispatch)$'`。Web NodeView「managed CLI」、Electron `runner-config-ipc.test.cjs`、iOS `testManagedCLITransitions`、Android `AgentConfigurationTest.managedCLITransitions` 和 `ManageAgentsUiTest#managedCLI`。 |
| 本机工作文件夹授权（670） | `go test -race -count=1 ./node-runner -run '^Test(WorkingFolders.*\|.*NativeProject.*\|WorkerProcessTreeCancellation\|ResourceSourceIdentity)$'`；隔离 PostgreSQL：`go test -race ./server -run '^Test(WorkingFoldersReadOnly\|NodeTelemetryHeartbeatAndWorkspace\|WorkerDecisionConversationLifecycle\|MessageResourceIntegration)$'`。桌面构建后跑 `runner-config-ipc.test.cjs` 和 `chat-files.test.cjs`，Web NodeView「working folders」，Apple `testManualClientUpdate` 和 Android `NodeScreenUiTest#manualClientUpdate`。核验多选、逐项移除与跨号隔离，拦截父级 Git、多根、链接和续跑越界，检查各 CLI 沙箱参数、撤销停进程及远端只读；与 671 联跑，未授权与撤销须在回执和任务列表返回 `folder_grant_required`，不混同普通取消。 |
| 设备派工与执行失败（671） | `go test -race -count=1 ./node-runner ./packages/protocol -run '^Test(671.*\|CloudWorkspaceErrorFrame\|SecretInjectionAndBurn\|PiWorkerContainerAdmission\|ContainerAgyUnifiedProfileAtLaunch\|FailureConclusionPreservesEvidence)$'`；独占 PostgreSQL：`go test -race -count=1 ./server -run '^Test(671.*\|AsyncDeviceReport\|ScheduledReceiptAggregation\|CollaborationRequestFailureAfterDispatch)$'`；`node --test runtime/bot-runtime/{skiff-mcp,pi-worker}.test.mjs`（Pi 需依赖和 OpenSSL）。离线设备接口 T-12。 |
| 手动更新（674、704） | 隔离 PostgreSQL：`go test -race -count=1 ./server ./node-runner -run '^Test(NodeVersionGate\|NodeUpdateHTTP\|NodeUpdateConfirmationAndDrain\|ConnectTwoStageRegisterAndHeartbeat)$'`；`npm --prefix apps/desktop run build && node --test apps/desktop/test/app-updater.test.cjs`。核对旧 `auto_update` 读回 false、旧值为 true 时仍需确认、远程直调只发一次、检查不下载、签名校验与回滚。Web 选 NodeView「remote update」、LoginScreen、NotificationCenter、SettingsDialog 的更新用例；Apple `AppUpdateTests`、`testManualClientUpdate`；Android `AppUpdateTest`、`NodeScreenUiTest#manualClientUpdate`、`TransferSettingsUiTest#updateNotificationsAndBetaPreference` 和 `#preloginUpdateGate`（HTTPS 回环）。 |
| ChatGPT 登录（649） | `go test ./server -run '^Test649ChatGPTCallback$'`；Pi `node --test --test-name-pattern='608-3\|649-3' runtime/bot-runtime/pi-rpc.test.mjs`；管理员设备码见上面的浏览器隔离预览。只使用合成挑战，不采集真实回调。 |
| Pi 环境代理（650） | Node 24 + OpenSSL：`node --test runtime/bot-runtime/{proxy,web}.test.mjs`。本地 TLS 代理验证设备码、轮询与换票，Core 和回环直连；另验网页 DNS、代理隧道与重定向拦截。 |
| 手机派派信息（682） | iPhone `PaiCoUITests/PaiCoUITests/testPhonePaiInformation`、`test665PaiChoice`、`testMemberInformationAvatarAndSkillSheetNativeControls`，Android 手机 `CloudPreferencesUiTest#phonePaiInformation`、`#paiOverride665`，本机静态 Web 构建用 `node tests/ui/skills/member-skills-browser.audit.cjs info`。隔离预览检查明暗、空配置与已添加、生效模型、添加入口、切换会话、项目跳转和窄屏重试。 |
| 记忆来源与轻提示（657） | 隔离 PostgreSQL：`go test -count=1 ./server -run '^Test(SynchronousMemorySave\|MemoryChangeProvenance\|PersonalMemoryUpkeep\|MemoryPressureLeaseAndFailureBackoff)$'`；引擎 `node --test runtime/bot-runtime/{skiff-mcp,pi-rpc,external-chat}.test.mjs`。Web / 桌面 `src/App.test.tsx -t 'memory save status hint'`，Apple `MemorySaveHintTests`、`PaiCoUITests/testMemoryChangeInPaiInformation`，Android `MemorySaveStatusTest`、`MemberProfileUiTest#memberProfileOmitsMemoryChange`。 |
| 定时结项与设备回执（653） | 独占 PostgreSQL：`go test -count=1 -v ./server -run '^Test(653.*\|ScheduledReceiptAggregation\|SchedulesPostgres\|DeviceHandoffReceiptHistory\|CollaborationRequestFailureAfterDispatch)$'`；Node 24：`node --test runtime/bot-runtime/{external-chat,skiff-mcp}.test.mjs`。核对同轮结项、撤权、静默与唯一完整结论。 |

### UI 与交互回归

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| [界面](#ui) | 交互和视觉分判。Web / Electron [按业务找脚本](tests/ui)；移动端按类或方法筛选 |
| 设置精简与账号级 MCP（#685） | [Chrome / Electron 预览](tests/ui/README.md#云电脑与-chatgpt-登录)跑 `cloud-agents`、`cloud-switch` 和 [MCP](tests/ui/mcp/mcp-browser.audit.cjs)；Apple `testCloudComputerNavigation`、`MCPServersUITests/testManagement`；Android `NodeScreenUiTest#cloudComputerNavigation`、`McpUiTest`。核对设置无派派引擎和手动时区；MCP 与技能同级（宽屏主导航、手机「我的 → 扩展」），无云节点仍可管理。云电脑仅有个人云空间、智能体及按设备授权的第三方工具；检查容量事件回读。 |
| 账号中心联系方式（681） | Apple `PhoneAuthUITests/testLinkAndChangePhoneWithCodes`，Android `PhoneAuthUiTest#linksAndChangesPhoneAfterExistingContactVerification`，Web / 桌面 `src/components/AccountCenter.test.tsx -t 'falls back to the email\|expands just one mobile contact\|verifies the old contact'`。浅深色检查已验证值前无圆点、长值单行省略、读屏保留验证状态，未绑定时仍能点入绑定。 |
| macOS 系统权限（692） | Web `npm --prefix apps/web test -- src/components/{NodeView,SettingsDialog}.test.tsx`，桌面构建后 `node --test apps/desktop/test/folder-permissions.test.cjs`。Chrome / Electron [权限和配置本机](tests/ui/README.md#本机新手提示与智能体帮助)：刷新只列出上次结果，单项检查不改工作文件夹，批量请求被拒绝。 |
| 桌面安装与设备帮助（697、700、705） | [隔离安装与分区帮助](tests/ui/README.md#本机新手提示与智能体帮助)跑 `desktop-installs`、`local-setup`、`section-help`。检查工具仓清单、静默核实、「＋」安装进度、失败重进、新手配置、每个标题仅一个问号和云电脑智能体与工具帮助。构建后 `node --test apps/desktop/test/{runner-config-ipc,account-agent-ipc}.test.cjs` 验证账号与节点隔离。Apple 在 iPhone、iPad 串行跑 `test667AgentHelp`；Android 手机、平板跑 `NodeScreenUiTest#agentHelp667`、`#cloudComputerNavigation`。清单、安装互斥、重试清理与外部工具保护：`go test -race -count=1 ./node-runner -run '^Test(DesktopToolboxCatalog\|ManagedCLI)'`。 |
| 本机新手提示和智能体帮助（667） | Web `npm --prefix apps/web test -- src/components/NodeView.test.tsx -t '667\|managed CLI'`，桌面构建后 `node --test --test-name-pattern=667 apps/desktop/test/desktop-settings.test.cjs`。Chrome / Electron [隔离首屏](tests/ui/README.md#本机新手提示与智能体帮助)。Apple `test667AgentHelp`、Android `NodeScreenUiTest#agentHelp667`。 |
| 设备详情更新与重置卡（672） | Web / 桌面 `npm --prefix apps/web test -- src/components/NodeView.test.tsx src/api/remote.test.ts -t 'remote update\|manual node update\|managed CLI\|Codex reset cards'`。本机 Vite 用 `VITE_MODE=preview`，设置 `SKIFF_QA_URL`、`NODE_PATH` 后跑 [Chrome / Electron 脚本](tests/ui/devices/update-reset.audit.cjs)。Apple `testClientUpdateReceiptAndReconnect`、`testManualClientUpdate`、`testCodexResetCardsAfterDefaultInBothThemes`，Android `NodeScreenUiTest#manualClientUpdate`、`#clientUpdateConflict`、`CodexResetCardsUiTest`。仅合成数据，核对两个「···」入口的紫蓝点、设置和详情无自动更新开关、测试版渠道、桌面通知和关于页手动更新、重连回滚、查看与取消零兑换、确认单次、自动关闭、顶部反馈和超时重查。 |
| 桌面右栏与手机运行面板 | `npm --prefix apps/web test -- src/App.test.tsx -t 'resets desktop Pai details\|starts member details'`，切派派与重开时「信息」排第一且选中；[预览](#ui) `python3 tests/run.py ui/chat/chat-queue-browser.audit.cjs running`，Apple `testRunningBookmarkAndSendButtonInBothAppearances`、Android `RunningBookmarkUiTest#rotatePhoneSheet`；检查设备与协作分组、关闭、单项停止和阅读位置。 |
| 连续复制与顶部提示（664） | [隔离预览与反例](tests/ui/README.md#连续复制与顶部提示) · Web / 桌面 `Toast.test.tsx`、`DeviceToolsSection.test.tsx` · Apple `PaiCoTests/test664RepeatCopy`、`test664RepeatToastRefreshesDeadline`，`test664MessageCopy` · Android `NotificationCenterTest`、`ChatReplyUiTest#repeatMessageCopy`。 |
| 连续输入与草稿预览 | Web / 桌面 `npm --prefix apps/web test -- src/App.test.tsx -t 'without sorting sessions'`；Apple `-only-testing:PaiCoTests/PaiCoTests/testDraftEditsPublishOnlyPresenceToWorkspace`；Android 平板 `SessionTabsUiTest#draftEditsReuseShortcutsAndKeepPreviewLive`。检查首字、续写、清空及列表预览；性能对照用 20 会话、4 标签、2 / 100 条消息，首字与其后 12 键分开统计。 |
| 宿主 v1（#713、#714） | 对照[共用样本](packages/protocol/testdata/host-v1)，按 [Web / Electron](apps/web/README.md#宿主协议隔离验收) 跑宿主单测、`src/components/BotView.test.tsx`（静态渲染无宿主授权）、`HostWorkspace.audit.cjs` 和 `HostSetup.audit.cjs`；[Apple](apps/mobile/ios/README.md#签名与测试) 跑 `HostWorkspaceTests`、`HostSetupTests`；[Android](apps/mobile/android/README.md#android-宿主-v1-隔离验证) 跑 `Host*Test` 单测、`HostFlowUiTest`、`HostAccessUiTest`。检查简例无授权、首建冲突或丢回执只回读、断流撤下记忆、扩展默认隐藏。联跑 #657、#711；真实离线拒收、原键重发与查键另用隔离 Core、网关、通知和 WS 宿主验证。 |
| 失败气泡与手动重发（#711） | [四端夹具与界面](tests/ui/README.md#消息发送失败与重发710)，另跑 Web `src/App.test.tsx -t 'platform-unavailable'`、Apple `testUnusedDraftWireAdmissionRetryAndEarlyStream`。隔离 PostgreSQL 16 跑 `go test -race -count=1 ./server -run '^Test(ExactClientMessage\|ChatIntentReceipt\|ForegroundAdmissionFact\|ForegroundQueueEventsReachBothNotificationClients\|Quoted.*)$'`。核对丢回执只读查键、两端事件乱序、等待接手与排队、同键同引用版本重发；宿主离线拒收另验。 |
| 直发、真增量与历史窗口 | 独占 PostgreSQL：`go test -count=1 -v ./server -run '^Test(Foreground.*\|ChatIntentReceipt\|WorkspaceWindow\|WorkspaceDelta.*)$'`；Apple `testMessageWindowChanges`、`testIdleReceiptKeepsBubbleUntilClaimWithoutOpeningQueue`；Android `SyncDeltaTest`、`ChatQueueTest`；Web / 桌面 `src/api/workspaceSync.test.ts`、`src/App.test.tsx -t 'mid-generation\|foreground workspace recovery'`。比较同一游标 20 会话 140 条的字节数，检查待接手、真实排队、改写、删除和等时分页。 |
| 流正文隔离 | Apple `WorkspaceDeltaStreamTests/testBodyOnlyDeltasDoNotPublishWorkspace`、`testStreamBlocksReuseClosedParagraphs`；Web / 桌面 `src/api/chatStreams.test.ts`；Android `SyncDeltaTest`。首片后连续 100 个正文增量只通知同轮气泡；校验跨轮迟到事件、断序恢复、改写重置与终态交接。 |
| Apple #648 长历史发送白屏 | `-only-testing:PaiCoTests/PaiCoTests/testSendKeepsRichHistoryVisibleUntilFirstToken`：48 条高低混排消息，检查发送前、本地气泡与首字等待时消息区截图像素。另在 iPad、iPhone 跑键盘与搜索用例。 |
| Apple #652 键盘下翻历史后发送 | `-only-testing:PaiCoUITests/PaiCoUITests/test652SendFromHistoryWithKeyboard`：iPhone 竖屏、iPad 横屏打开软键盘，连发后拖回历史再发送，检查消息区连续截图和流尾可见性。 |
| 长历史会话切换 | Apple `PaiCoTests/PaiCoTests/testVisibleConversationDoesNotRepublishUnchangedState`、`PaiCoUITests/PaiCoUITests/testGrowingTranscriptStaysVisibleWithKeyboardAndDoesNotPullHistoryDown`、`PaiCoUITests/GlobalSearchUITests/testJumpToMessageInMiddleOfHistory`；Web / 桌面 `npm --prefix apps/web test -- src/components/components.test.tsx -t 'chat Markdown'`；Android `ChatReplyUiTest#sessionAndAccount`。20 会话、4 标签、每会话 80 条混合消息，分列首切与往返的主线程 CPU、行构建和解析次数；另验草稿、引用、未读和吸底。 |
| 消息引用与待答 | [契约](server/README.md#消息引用与待答) · [四端单动作](tests/ui/README.md#消息引用与待答) · 隔离 PostgreSQL `go test -count=1 -v ./server -run '^Test(Quoted.*\|WorkerDecisionConversationLifecycle\|MessageResourceIntegration)$'` · [Q-4 与授权 dev reply](tests/api/README.md#dev-定向问答) |
| 消息资源 | [文件、传输与作品契约](packages/protocol/message-resources.md) · [隔离服务回归](server/README.md#消息资源) · [四端单动作与本机联调](tests/ui/README.md#消息资源) |

### E2E、恢复与专项

| 变更与风险 | 最小选测与断言 |
| --- | --- |
| 跨功能 E2E | [记忆与设备](tests/e2e/lifeline/README.md)（Node 20+，M1–M4、C1–C6 不同于 API 编号）· [本机工作台](deploy/local/README.md) · [排队与打断](deploy/local/README.md#连发排队停止与打断验收) · [事件](tests/e2e/events/verify.py) |
| 隔离恢复与稳定性 | [升级、账号隔离、重连、配额、并发与调度](tests/api/README.md#隔离与恢复选测) |
| 专项 | [网关与钥匙串](tests/security) · [Linux 沙箱](runtime/bot-runtime/test-linux.sh) · [部署契约](deploy/test_contract_checks.py) · [平台同步](scripts/test_sync_platform_base.py) · [图标](tests/ui/branding/verify-icon-pack.py)。容器、数据库和 macOS 测试用户须隔离 |

## MCP 选测示例

**只改 Web 列表加载失败提示**：选[组件测试](apps/web/src/components/McpDialog.test.tsx)一条，核对不显示上游诊断、重试后显示空态。界面改动另按 [UI](#ui) 看目标状态截图；只改排版就只看受影响端的视觉，不测工具调用。

```sh
npm --prefix apps/web test -- src/components/McpDialog.test.tsx -t 'retries list failures'
```

**改共享 `findActions` 分页**：选[运行时测试](runtime/bot-runtime/skiff-mcp.test.mjs)两条，覆盖内置动作排序与翻页、远程 MCP 混排与停用，不跑管理界面。

```sh
node --test --test-name-pattern='discover live account MCP|discovery pages bounded' runtime/bot-runtime/skiff-mcp.test.mjs
```

桥接模拟不证明第三方调用。发现或调用链变更还要按 [MCP 真实问答](tests/api/README.md#mcp)核对启用、实际调用随机码和停用反证；影响技能装载时再补 [Skill 问答](tests/api/README.md#skill-加载)。两端都改，用 UI 创建、停用同一服务，接口回读。

## UI

按 [DESIGN.md](DESIGN.md) 用真实 Chrome、模拟器或真机看深浅色、宽窄屏和浮层边界。交互另验操作前后、失败重试与重开。拦截或预览样例不证明后端生效。

- Web / Electron：按脚本开头准备本机预览、`SKIFF_QA_URL` 和能解析 Playwright 的 `NODE_PATH`。入口：[技能挂载](tests/ui/skills/member-skills-browser.audit.cjs) · [任务编号](tests/ui/tasks/task-codes-browser.audit.cjs) · [入站](tests/ui/ingress/member-connectors-browser.audit.cjs) · [会话与模型](tests/ui/chat/session-switch-browser.audit.cjs)。
- [单动作与定点截图](tests/ui/README.md)：`python3 tests/run.py ui/mcp/mcp-browser.audit.cjs chrome dark refresh`。按业务 → 页面 → 动作在启动前选定，只跑受影响端、主题和视口；共用组件再补代表调用方。
- [iOS / iPadOS](apps/mobile/ios/README.md#签名与测试)：把单测参数替换为 `-only-testing:PaiCoUITests/MCPServersUITests/testAddFormDarkEnglish`。
- [Android 定向截图](apps/mobile/android/README.md#定向截图)：选 `McpUiTest#retryEmptyLightChinese`、`MemorySaveHintUiTest#captureAndVerifyMemorySaveHintsInLightAndDark` 或 `SecretsUiTest`。

## 记录与验收

- 项目入口按次分配 Git 忽略的 `tests/.runs/<ID>/`，也可接入个人 `engineering-test` 的活动 `RUN_DIR`。其他工具先 `OUT=$(python3 tests/run.py --start) || exit 1`，将脱敏报告、截图写入 `"$OUT"`。
- 不存原始日志或敏感内容，不能隔离就停止采集。默认保留记录，获准才按 ID 清理，审定的脱敏基线另存。只回收本轮测试资源并恢复偏好。
- 记录版本、环境、运行 ID、命令、用例、预期与实测、证据和补跑计划。`PASS` 要有实证，断言失败记 `FAIL`，部分验证记 `PARTIAL`；`SKIP` 须注明不适用或豁免原因。零命中、模拟、dry-run 不替代实跑，必测未验完不报全绿。
- **发布**：仅正式发版准备或负责人、开发者明确要求时按门禁跑全量；`--suite all` 只覆盖对应套件。发布后另获授权，在隔离栈核对目标版本、网关健康及实际模型，跑 M-1 与受影响核心旅程，单列结果，不替代发布前验收。
