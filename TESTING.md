# 派派协作测试

- **L1 改动快检**：从[分组索引](tests/SELECTORS.md)按差异和调用方选最小断言；真实缺陷保留修前失败和修后同条件反例。[编号 API](tests/api/README.md#追加回归条款)只追加、不重排。
- **L2 合并门禁**：K0 + 变更域原生测试 + 调用方真实边界。共享协议、授权、模型、头像和镜像变更跨发行版复验，覆盖拒绝、断线恢复与兼容；身份入口必跑 K3。
- **L3 发版放行**：先锁范围和责任人，逐项核 F0–F8。同 SHA、同产物可复用 L2 证据；重打包、路由或依赖变化重验受影响链。长租、整理窗口和最低系统提前排期。

**判定**：`PASS` 实收且断言符合；`FAIL` 断言失败或选择器零命中；`BLOCKED` 缺前提；`PARTIAL` 只验部分；`SKIP` 仅经确认不适用或显式豁免，记原因和复核人。保留首次失败、原因与复测，严禁以一次重跑抹平；模拟、构建和 dry-run 不代替实测。必测项未全 PASS、缺证据或仍有未解释波动，一律 **NO-GO**。

## 发版准出检查

页眉：提交 SHA（各发行版）｜版本、渠道、构建号｜镜像 digest、签名包 SHA-256｜环境、运行 ID｜值班与复核人｜回退点、停止阈值。每行填负责人、命令、实收/跳过数、预期与实测、脱敏证据路径、状态及补跑计划；安全和计量独立复核，发布负责人签字。

| 勾选 / 责任域 | 命令卡 | 人工放行条件（任一不符即停） |
| --- | --- | --- |
| □ F0 发布 | K0、K8 | 同批产物可追溯；核验升级、备份恢复演练和回退负责人。 |
| □ F1 构建与边缘 | K1、K2 | 最终镜像首建 PNG 可解码、编辑器可用、相邻未知资源 404；逐平台回读下载包、签名和摘要。 |
| □ F2 身份 | K3 | 候选真实 SSO：访客、普通用户、退出后后台直返 404，无跳转、不缓存；管理员可进。一次性账号注销错短语零提交，成功一次、旧会话失效。 |
| □ F3 接入与终端 | K4、K5 | 干净 Mac、Windows、自建 Server 接入到首聊；旧设备重开、同号另端免刷新。手机/平板首建与编辑头像、取消、保存、转屏重开无丢稿。 |
| □ F4 同步 | K4、K5 | 前后台往返、聚焦和 SSE 重连期间缓存画面零闪烁，等值不重建、差量原位合入；同号第二节点两轮上下线，四次增量齐；选模行和浮层不闪、不重建、草稿保留，权限未恢复零写，撤权即清。 |
| □ F5 模型与计量 | K4 | 对话/执行双默认、单派覆盖与清除路由正确；适用时实核托管宿主接入、同代保活、注销断连及独立账本，缺计量不算零。 |
| □ F6 核心业务 | K6 | 真问答、跨会话记忆与整理、技能换版、MCP 和联网有独立回执；同一任务重开保号、画布跨端保存只交付一次。宿主失败可追溯、无原文泄露，四端新旧失败仅展示一次。 |
| □ F7 数据与执行 | K7 | 两设备断线重连清副本不删原件；合成秘密不泄漏，外部入口不提权，原卡授权竞答只生效一次，撤销阻断排队和在跑。 |
| □ F8 升级 | K2、K5、K8 | 真实旧签名包匿名冷启、断网、强更、菜单兜底、坏包拒绝、确认安装或商店跳转，升级后旧数据可用。 |

## 预检与补齐

- 连接环境前按 [OPS.md](OPS.md) 核对目标、授权和 `.ops.local/` 清单。脚本要求仓库外文件时仍用受控外部路径，不能直接传入仓内副本。运维记录留在 `ops/.runs/`，测试另用 `tests/.runs/`。
- 只查所选用例的版本、服务、设备、样例和授权。共享 dev 只做获准的[单条只读检查](tests/api/README.md#平台接口选测)或[专用账号定向问答](tests/api/README.md#dev-定向问答)，允许正常通知；个人账号仅按需切换只读或反馈排查。破坏性、跨号写入、真实回调与设备故障必须独占隔离，不碰生产。
- 写入、跨号或设备操作按[隔离实跑](tests/api/README.md#隔离实跑)确认 HTTPS 网关 `/__gateway/readyz` 就绪、仓库外授权文件和指定宿主就绪，再设 `PAICO_E2E_ISOLATED=1`。按编号核对[记忆、计量与设备条件](tests/api/README.md#怎样读成绩单)。UI 用独立存储，确认驱动、构建与截图能力。
- 条件不足时，**主动一次列出缺口、受阻用例和推荐补法**，只询问必要信息或授权，敏感值由用户安全注入，不索取或展示。必测项保留 `BLOCKED`，独立项继续；补齐后复检并补跑原项。
- 从仓库根逐条执行，失败单列，不能只取末行退出码。Python 3.9+；[入口](tests/run.py)按次隔离记录，其他工具先 `OUT=$(python3 tests/run.py --start) || exit 1`，只存脱敏结果，不存凭据、会话或原始报文。只清本轮资源。
- 集成使用一次性 PostgreSQL 16、Redis 7.4、Go 1.26、Node 24；按[宿主选测](tests/SELECTORS.md#host-v1)配独立数据库、工具箱和依赖。Go 逐分支核对 RUN、PASS、SKIP，不能用兄弟用例命中代替。

## 命令卡

### 发版准出检查：跨端回归索引

以下为 F0–F7 对应的自动断言，按[独立 UI 选测](tests/ui/README.md)运行。记录实际设备、视口与截图；手机须确认竖屏窄布局，不能以平板替代。

| 责任域 | 独立入口 | 准出条件 |
| --- | --- | --- |
| F0 / K0 接口 | `deploy/test_contract_checks.py`、`deploy/verify_gateway_contract.py` | 运行中 Core 全部操作与 Gateway **容器内实际挂载**逐项相符，移除 `manageDeviceTool` 的反例必须失败。 |
| F3 / K4 登录与下载 | 下方工具箱、登录矩阵 | 切前台、短断流、取消后旧回包不能重开或误关；GitHub、Codex 成功由稳定父视图仅提示一次；下载进度不重挂按钮、不切换禁用态或逐帧闪色。 |
| F4 / K4、K5 前台恢复 | `HostWorkspace.audit.cjs --resume`、`HostDevices.test.tsx`、`HostWorkspaceTests/testForegroundResumeCache`、`DeviceStorageTests/testConfirmedReadingDuringUpdates`、`HostSyncTest.foregroundResumeCache` | 下方恢复矩阵逐项通过；首载、撤权与换号反例独立核。 |
| F4 / K4 设备 | `HostDevices.test.tsx`、`DEVICE_CASE=phone-dark node tests/ui/devices/device-secrets.audit.cjs` | 断网与设备离线分开；无缓存单提示，同身份仅保留安全数据，重连不闪。未确认首载无添加；已确认空列表为单行「环境变量、独立问号、＋ 添加」，非空只留加号及原操作，删空恢复单行。断流保留布局与按钮样式，点击不执行；离线、撤权或切号清场。Apple 选 `DeviceSecretsTests`、`DeviceSecretsUITests/testDeviceSecrets`，Android 选 `HostFlowUiTest#deviceSecrets`，手机和平板各核一次。 |
| F4 / K5 智能体 | `desktop-installs.audit.cjs --agent-menu`、`DeviceToolsUITests/testManagedAgentMenu`、`ManageAgentsUiTest#managedCLI` | 更多菜单禁用，＋中重新启用，不重装、不退出，第三方工具独立。 |
| F5 / K4 速度 | `HostWorkspace.audit.cjs --models`、`ModelPicker.test.tsx`、`ModelSettingsTests/testFastIcon`、`HostSetupTests/testConcreteChatModel`、`ModelPickerTest#fastIcon`、`HostFlowUiTest#concreteChatModel` | 标准 / Standard、快速 / Fast；仅支持的 `fast` 显黄闪电，标准无占位。 |
| F6 / K5 输入 | `ChatReplyUiTest#pendingLight`、`#pendingDark`、`PaiCoUITests/testReplyDraftLight`、`testReplyDraftDark` | 主色像素与启用态一致，五击只发一次；引用即刻清稿、失败可恢复，权威确认只收起目标待答。 |
| F6 / K6 回执 | `ChatReply.audit.cjs` 的 `race`、`receipt`、`question`，`ChatReplyTests/testRetryAndAdmission`、`TestQuotedQuestionRaceAndApprovalFence` | 重放不重复入队，旧回执不覆盖新稿，普通引用不能回答审批。 |
| F6 / K5 MCP 服务 | `mcp-browser.audit.cjs`、`MCPServersUITests/testManagement`、`McpUiTest` | 与技能同级，专属空态仅一个新增入口，分栏、返回与账号隔离正常。 |
| F4 / K5 通知定位 | `HostWorkspace.audit.cjs --notice`、`PushIntegrationTest`、`testNotificationClickCompletesOnMainAndRoutesAfterRestoreAndBusy` | 点击后让回前台 SSE ready 抢先到达；以原 `session_id` 定向回读 `history_id`，显示原会话及最新回复，不误选新会话。 |
| F5 / K5 已选模型 | `ModelPicker.test.tsx`、`HostWorkspace.audit.cjs --models`、`testConcreteChatModel`、`HostFlowUiTest#concreteChatModel` | 八品牌矢量标按生效模型显示；GPT 用 OpenAI 结形标而非立方体，快速闪电与图标并存，标准档无闪电，未知来源不冒用品牌。 |
| F6 / K5 设备引导 | `TestWorkerControl`、`TestWorkerSteer`、`TestDurableWorkerCommandAckAndQueuedReplay`、`TestDurableWorkerCancelBeforeStartAndRunning`、`skiff-mcp.test.mjs` 的 `device execution` 和下行各端用例 | 发版准出检查：查、停、引导限主人原会话，跨号跨派派拒绝，待决不越权，终态返回摘要。隔离 CLI 验证早存会话、保留工作区、连续追加串行及断线去重；同卡展示进度，取消移除运行标记。 |
| F6 / K5 思考占位 | `App.test.tsx -t 'device work'`、`ChatReply.audit.cjs` 的 `device`、`WorkspaceDeltaStreamTests/testDeviceWork`、`PaiCoTests/testDeviceWorkScreenshots`、`SyncDeltaTest.deviceWork`、`ChatReplyUiTest#deviceLight` 和 `#deviceDark` | 首轮三点 → 设备执行 2→1 或本轮待确认时无空头像与三点，真实正文立即可见；仅等回执不锁发送，停止回复只跟前台轮。全部结束后，唤醒轮三点 → 正文 → 落库单条。核对失败、停止、切会话和回前台不残留。 |
| F6 / K5 运行标记 | `App.test.tsx`、`testTaskTabs`、`testTaskActivityLoop`、`WorkerTasksUiTest` | 浅深小环和运行动态执行线分别用 `#FFA000`、`#FFBF37`，小字不染色。Web / Electron 聊天执行卡在 65% 时展开、收起均无底部 2px 进度线，下载、传输等真实进度保留。 |
| F7 / K7 执行与回执 | `TestWorkspacePlan`、`TestWorkspaceDirectSerial`、`Test671FailureReceipt`、`TestOwnerDeviceBranches`、`TestDeviceHandoffReceiptHistory` | 跨卷 EXDEV、大目录仅在满足沙箱条件时互斥直连，诊断码可追溯，权限错误不得降级。主人直发嵌套回执仅末支给一次最终结论，速败后不追加过时等待文字。 |
| F7 / K5 流式授权 | `TestWorkingFolderGrantMCP`、`ChatReply.audit.cjs` 的 grant / decline、`WorkingFolderGrantTests`、`FolderGrantUiTest` | 流式期工作文件夹原卡立即可同意或拒绝；双击只提交一次，跨端抢答仅一方成功，另一方回读；失效和离线不可提交。 |
| F7 / K7 工作文件夹 | `TestWorkingFolderGrantMCP`、`TestWorkingFoldersRevoke`、`TestManagedCLICodexFirstLogin`、`TestWorkerIsolationDiscard` | 真实发现、申请、原卡同意、授权落盘与心跳先于唤醒；目标设备主目录、托管探测隔离、拒绝越界和撤销后不可执行。 |

### 设备工具箱与登录

智能体授权对齐可单跑 Web、Electron 的 `HostWorkspace.audit.cjs --agent-login`（构建目录见脚本顶部），用本地合成回执核对 GitHub 与 Codex 的按钮位置、仅网址交互、切回、过期、取消和成功。解析反例见 `ManagedLogin.test.ts`。原生选 `DeviceToolsUITests/testManagedLogin`、`DeviceToolsUiTest` 和 `ManagedLoginUiTest`。

隔离 PostgreSQL 运行 `go test -race -count=1 ./packages/protocol ./node-runner ./server -run '^Test(GitHub.*|PublicDeviceTools|DeviceToolsWebSocket|ManagedCLI.*|ManageNodeCLI|HostModel.*|HostDefaultAndRevision)$'`。可选 `PAICO_TEST_CODEX_BIN` 指向隔离安装的官方 0.180.0，登录由夹具替代，验证空缓存目录、隐藏项过滤及对话能力。检查登录、退出、回退与重新登录，不读取个人配置。Web 和 Electron 运行 `HostWorkspace.audit.cjs --toolbox`，移动端选 `DeviceToolsTests` / `DeviceToolsUITests`、`DeviceToolsTest` / `DeviceToolsUiTest`。同组补跑 `DeviceToolsSection.test.tsx`，验证短暂离线保留会话、回前台复核、迟到的云端恢复回包不重开，完成只提示一次；移除时区分网关版本不匹配和工具忙。检查授权层不因遮罩、Esc、下滑、返回或进度更新而退出，取消和完成各自收口。移除已连接 GitHub 后重新添加；`TestManagedCLI` 覆盖另一包下载中移除，`TestGitHubDeviceFlow` 覆盖系统登录保留和同包冲突。进度刷新检查 Web/Electron 按钮引用、禁用属性与逐帧样式，原生选 `HostWorkspaceTests/testNodeProgressKeepsDisplayWithoutReusingGrants` 和 `HostSyncTest.nodeProgressKeepsDisplayWithoutReusingGrants`，同时验证显示稳定、待确认节点不可写。

### K0 离线索引和接口契约

`python3 -m unittest discover -s deploy -p test_contract_checks.py` 覆盖新增操作缺漏、路径方法与授权漂移；实际容器核验见 [OPS.md](OPS.md#备份升级与回退)。

```sh
python3 -B tests/check_release_exit.py
python3 tests/run.py api --list
python3 tests/run.py api-read --case P-1 --dry-run
python3 tests/run.py api --case P-8 --dry-run
(cd tests && python3 -B -m unittest api.test_e2e_harness api.test_draw api.test_dev)
```

### K1 真实 Web 镜像与边缘

`python3 tests/security/gateway/verify-nginx.py`：Docker 构建后从镜像提取站点，隔离测 local 和两种自托管入口的 200、image/png、字节与尺寸、同级 404。另在候选站点禁缓存核对浏览器解码和编辑保存回读。

### K2 更新与分发

```sh
npm --prefix apps/web test -- src/api/browserUpdates.test.ts src/components/SettingsDialog.test.tsx src/components/LoginScreen.test.tsx
npm --prefix apps/desktop run build && node --test apps/desktop/test/app-updater.test.cjs apps/desktop/test/native-updates.test.cjs
```

客户端断言不证明发布服务、旧包网络与实装。按 F1、F8 人工核对每一渠道、架构、大小及签名/公证。

### K3 真实登录与账号保护

[本机栈](deploy/local/README.md)限一次性环境，Chrome + Playwright，首条会开户，不能换源到 dev。第二条另需本机 preview 和 `SKIFF_QA_URL`，不能代替真实 SSO。

```sh
PAICO_E2E_ISOLATED=1 python3 tests/run.py ui/operations/verify_operations_browser.cjs
python3 tests/run.py ui/account/account-safety.audit.cjs
```

### K4 接入、选模与同步

**前台恢复矩阵**：按 `HostWorkspace.audit.cjs` 文件头构建隔离站点，运行 `node src/components/HostWorkspace.audit.cjs --resume`；手机、平板按 K5 复核。已登录且已加载时，依次隐藏/显示、失焦/聚焦、断流，延迟握手和 delta，重复等值、短失败、真实变化。逐帧及 DOM 变更记录检查会话、卡片、输入草稿、设备、CPU/内存、多盘、Codex 用量、工具箱、环境变量、模型浮层、MCP 及授权扩展入口：清态/加载、离线/重试、disabled/opacity 跳变、主视图及弹层卸载均为 0；仅目标实体改变。未确认零写，敏感字段不缓存。首载失败可重试，真实离线按快照显示，401、退出、切号、撤权即清，旧回包不能复活。

```sh
go test -race -count=1 -v ./server ./node-runner -run '^Test(HostProtocolAdmission|HostDesktopReregistration|HostManagedAdmission|HostModelSelection|HostManagedModelSelection|PaiBootstrapAndCleanup|NodeAgentWorkerDefaults|DeviceToolsWebSocket|GitHubDeviceFlow|PiDualProviderLoopback)$'
npm --prefix apps/web test -- src/components/HostDevices.test.tsx src/components/HostSetup.test.tsx src/components/ModelPicker.test.tsx src/api/hostCommands.test.ts src/api/hostSnapshot.test.ts
```

`PAICO_TEST_PI` 指向专用 Pi 可执行文件。回环双供应商不能证明真账号切换；另按 F4 实开两节点，F5 低额实测需费用授权。

Apple `PaiCoTests/PaiCoTests/testInitialSnapshotRecoveryAndSessionBoundary`：冷启身份、登记或快照短断后仍显示工作台，自动补拉、接续 SSE，换号取消。

用 HostWorkspace.audit.cjs、Apple HostSetupTests / HostWorkspaceTests / DeviceToolsTests、Android HostClientTest / HostSyncTest / HostFlowUiTest 核对同 ID 重试、删除失败立即重试、删空工作台、同设备 GitHub 会话恢复和记忆时间缺失、空值及更新。隔离宿主检查初始化写明文 SOUL.md、空 MEMORY.md、无新 SQLite，离线删除重连清理。

### K5 原生与实机

`node packages/flat-avatars/verify-assets.mjs` 后按 [Apple](apps/mobile/ios/README.md#签名与测试)、[Android](apps/mobile/android/README.md#定向截图) 的隔离设备命令跑 [UI 选测](tests/SELECTORS.md#ui)。Apple 选 `PaiCoUITests/PaiCoUITests/testSoftAvatarPickerThemeMatrix`，Android 选 `MemberProfileUiTest#rotateAvatarEditor`、`TransferSettingsUiTest#preloginUpdateGate`。iOS/iPadOS **17.0 最低**、18 回归点与当前系统分列，Android 最低与当前分列。真机或模拟器核深浅、宽窄、浮层；更新状态注入不证明匿名请求。

### K6 任务、画布与真实问答

- 回复失败：Node 24 单跑 `node --test runtime/bot-runtime/host.test.mjs`，按 Host v1 隔离条件跑 `go test -race -count=1 -v ./packages/host ./node-runner ./server -run '^Test(HostRunner|HostLoop|HostFailureReasons|HostTurnFailure|DeviceHandoffReceiptHistory|HostSecretSaveMasksTurn|HostDesktopReregistration)$'`，授权派工另选 `TestHostWorkerRevoke/codex`。Codex 0.180 警告、进度和重连中的 `error` 不阻断成功终帧，缺 `turn.completed` 不派工；真实原生动作拒绝，登录、超时、空答、异常退出按码结算，日志和终帧无原文。核对同代续期、断线换代、迟到终帧、已派发回执优先及禁止自动重放。
- 失败气泡：Web/Electron 选 `App.test.tsx -t 'retains the failure status'` 与 `ChatReply.audit.cjs` 的 `failure`，Apple 选 `PaiCoTests/testReplyFailureBelongsToAssistant`、`PaiCoTests/testReplyFailureScreenshots`，Android 选 `WorkerTasksTest.directedSourcesAndQueueOwnership`、`ChatReplyUiTest#failureLight` 和 `#failureDark`。核对新记录、旧双字段和仅旧正文都只有一条原因，重试遵循权限，发送原文、停止片段和任务卡不丢。

```sh
go test -race -count=1 -v ./server -run '^Test(Quoted.*|ChatIntentReceipt|ExactClientMessage)$'
PAICO_E2E_ISOLATED=1 python3 tests/run.py e2e/workspace/verify.py
PAICO_E2E_ISOLATED=1 python3 tests/run.py ui/tasks/verify_tasks_browser.py
go test -race -count=1 -v ./packages/canvas ./packages/host ./server -run '^Test(Canvas.*|TaskReopenSSE|ChatStreamHTTPAuthoritativeCommitAndAccountIsolation|HostConcurrentMemoryAndWithdrawal|HostMemory.*|HostNight|HostLegacyMemory|OwnerSkillActions|MCPResourceAndActions)$'
node --test runtime/bot-runtime/host.test.mjs runtime/bot-runtime/skiff-mcp.test.mjs runtime/bot-runtime/web.test.mjs
```

前两条用本机栈。另按[隔离实跑](tests/api/README.md#隔离实跑)准备 HTTPS、独立观测器、网络、费用和清理权限。单条如 `python3 tests/run.py api --case M-1`，按影响换 Q-2、M-2、M-7、SK-1、MCP-1、Q-3；全量走 K8，不重复计费。旧 lifeline 已退役。

### K7 文件、授权与工具

```sh
go test -race -count=1 -v ./node-runner ./server -run '^Test(WorkingFolderGrantMCP|WorkingFoldersRevoke|ManagedCLICodexFirstLogin|WorkerIsolationDiscard)$'
go test -race -count=1 -v ./server ./packages/devicesecrets ./packages/host ./packages/protocol ./node-runner -run '^Test(DeviceSecrets|LocalSecrets|HostSecretSaveMasksTurn|SecretInjectionAndBurn|SecretEncodedVariants|SecretReportAcrossWritesAndDecodedDeltas|IngressMemoryAndSecretGrants|WorkingFolderGrant.*|WorkingFoldersRevoke|HostWorkerRevoke|P2PTransferEndToEnd|ChatUploadCleanup|SessionAttachmentsPostgres|LocalFileRefsAdmissionQueueRetryAndHistory|SkillReferenceCache)$'
go test -race -count=1 -v ./node-runner -run '^Test(ManagedCLIReleaseAssets|ManagedCLIPrivateAdapters|HostRestrictedChat|HostChatInstalled)$'
python3 tests/run.py api --case S-4
```

只用专用 `PAICO_TEST_CHAT_STATE` 和临时文件。独占栈跑 S-4；逐平台核八款工具安装和能力，只有 Codex、Claude Code、Gemini CLI、Pi 支持受限对话。

### K8 全量与恢复

仅正式发布准备或明确授权后，按各项前提独立执行。API 全量含高成本整理，须先确认 [M-9 等专项](tests/api/README.md#怎样读成绩单)授权。另验独立 Go 模块、原生与 [Linux 沙箱](runtime/bot-runtime/test-linux.sh)。

```sh
GOFLAGS=-timeout=40m go test -race -count=1 -v ./packages/... ./server/... ./node-runner/...
npm --prefix apps/web test
npm --prefix apps/desktop test
python3 tests/run.py api --suite all
PAICO_E2E_ISOLATED=1 python3 tests/run.py e2e/upgrade/verify.py
```

升级脚本只验设备密钥旧基线，浅克隆缺历史对象记 BLOCKED。按 [OPS.md](OPS.md) 另做整套候选恢复演练。

## 上线后 dev 真实模型验收（另获授权、单列结果）

1. **只读**：独立客户端核目标版本、摘要和健康；按[专用账号说明](tests/api/README.md#dev-定向问答)配置授权、源站、宿主和已就绪的默认引擎/模型。例：`export PAICO_E2E_ENGINE=agy PAICO_E2E_MODEL="${NEON_MODEL_ID:?}"`（Google Gemini Neon 用当次目录的真实 ID，不写展示名）。`python3 tests/run.py api/chat/verify.py check` 会连接并换票，不是离线检查。
2. **写入**：获准费用与正常通知后，专用账号不覆写默认配置，核对新建派派初始化、无覆盖首聊和实际会话路由。独立执行记录就绪后逐项各一次：
   ```sh
   PAICO_DEV_ALLOW=ask PAICO_DEV_VERIFY_EXECUTION=1 python3 tests/run.py api/chat/verify.py ask
   PAICO_DEV_ALLOW=memory PAICO_DEV_VERIFY_EXECUTION=1 python3 tests/run.py api/chat/verify.py memory
   ```
3. **整理与清场**：核唯一回复、记忆提交和新会话召回，检查脚本逆序回收。短问答不证明整理；如另获准留置临时派派，人工跨正常整理窗口核 `memory_change.source=upkeep`、新版本与召回，再清本轮数据；未见提交记 PARTIAL。共享 dev 禁独占标记、改时钟、批量造数与故障注入，负载只在隔离栈验。
