# 设备节点、托管智能体、原生执行与本机密钥 · 共通清单

- [自动] `TestHostChatInstalled` 用隔离的四种真实 CLI 回放本地拒绝，校验失败回执仅含允许的字段和脱敏诊断，文件内容不外发。
- [自动] #1040 macOS `TestMacWritableVolumes` 回放只读系统快照和可写数据卷、普通可写外置盘、只读安装镜像与可写磁盘镜像。只报一块系统盘，真实外置盘即使同名或空间耗尽也保留，不上传设备路径。
- [自动] #1040 `NodeView.test.tsx` 和 `HostDevices.test.tsx` 核对设备操作入口。商业组合复核详情操作可见、主包不提前引入整个设备页。
- [自动] `managed-web.test.mjs` 读 GitHub Issue 只取原帖。作者名与公开主页一致才返回，缺失或不一致仍返回正文和发布日期，评论不参与。首次断连可恢复，连续断连只试两次。代理隧道拒绝归为网络失败，和 HTTP 拒绝、跳转、元数据错误一样不重试。
- [自动] `apps/desktop/test/mac-signing.test.cjs` 拒绝非法架构和缺失签名或公证配置。分别传入 arm64、x64 的 `PAICO_TEST_MAC_APP` 与 `PAICO_TEST_MAC_ZIP`，核对应用签名、架构和压缩包内无 AppleDouble 文件。
- [人工必核] 正式分发前按[桌面说明](../../apps/desktop/README.md)核对两架构公证票据、DMG 拖拽安装和目标机器启动。交叉编译不能替代真机启动。
- [自动] #1022 `web.test.mjs`、`managed-web.test.mjs` 和 `TestAgentProxyEnvironment` 验证本机托管 Pi 通过代理按域名建隧道，直连仅对公网域名的 DNS 应答放行 TUN Fake-IP（`198.18.0.0/15`）。字面保留地址、内网、元数据、混合私网应答、越界凭据与跳转仍拒绝。桌面 `server-settings.test.cjs` 和 `runner-config-ipc.test.cjs` 核对分协议代理和 `NO_PROXY`。
- [实拍复核] #1067 设备详情智能体与存储空间同宽、同底色、同圆角与左右留白，无外描边或投影。Web / Electron 运行 `HostWorkspace.audit.cjs --agent-surface`（`SKIFF_QA_CASE=chrome-light-1280`，可改为 electron、dark、390），桌面端同屏对照 macOS 权限组，原生运行 `PaiCoUITests/testAgentSurface`、`NodeScreenUiTest#agentSurface`。深浅色逐图看单卡、多卡、窄屏长名、额度、重置时间和更多菜单，检查空态与托管状态。
- [实拍复核] #1010 `DeviceToolsUiTest#deviceWork` 在本机和远程详情点「更多 → 暂停使用」，列表、详情均显示「已暂停使用」，恢复后按连接显示在线或离线。检查标题只有更多按钮，切换不启停本机进程，手机设备、未获权设备不提供此项。智能体、工具、环境变量用带名称的加号。
- [自动] `DevicePreferencesTests/testPhysicalNativeModelClearsOldStrength` 回放设备模型从旧档位切换到不支持档位的模型。旧值被拒绝，按选择器清空后可保存并回读。
- [自动] #1007 `TestPiWebGuard` 核对可选搜索实现只接收获准的公开查询，未签发、私有记忆及转义后的密钥均在本地拦截，结果原样回读。
- [自动] #1008 `managed-web.test.mjs` 经隔离 HTTPS 代理读取 GitHub Issue 原帖正文与发布日期，缺失或错配元数据、内网地址、跨源跳转、文件及克隆请求均拒绝。错误只向宿主提供固定分类。
- [自动] #999 托管 Pi 新旧槽位、工具箱登录与设备执行共用只读联网扩展。主人和定时轮按授权调用 web_search、fetch_content，拒绝未授权来源、文件、克隆、混合 DNS 和跳往回环或元数据的重定向。见 `TestPiWeb`、`TestPiWebGuard`、`TestPiWebPolicy` 和 `node --test runtime/bot-runtime/{host-pi,web,managed-web}.test.mjs`。
- [自动] `TestGitHubDeviceFlow`、`TestDeviceToolsWebSocket` 和各端 DeviceTools 测试回放先返回 pending、再因网络、限流或授权失败结束。仅展示可重试的本地提示，未知诊断、设备码和授权链接不进入失败响应或事件。退出后可重新授权。
- [自动] `TestDeviceThinkingCatalog` 从设备目录核对可选档位。默认 medium 时单次派工 max，缺档明确拒绝，两种情况均不改变默认。
- [自动] `TestWorkerPermissionBoundary`、`TestResolvedPermissionRetry`、`TestZeroExitRequiresValidCompletion`：临时目录失败后换命令成功、受保护路径失败但任务成功、重试后另因失败、未重试但终帧明确另因失败均不得残留 `approval_required`；仅仍阻塞任务的本机受保护目录拒绝才提示 macOS 文件夹授权。临时目录、只读文件系统、其他用户和系统路径不弹卡，持续拒绝仍可重试或取消。
- [自动] `TestDeviceWorkOwner` 覆盖 desktop、server 新旧注册默认接单，只有设备主人通过交互客户端可改，云电脑和手机无字段且拒改。其他账号、派派、设备、个人令牌、内部工具均不能切换，动作目录不提供开关。
- [自动] `HostWorkspaceTests/testApplicationResources`、`AppEditionTest` 分别验证两个移动端的独立应用入口。公开入口原样读取工作台，空注册不授予能力。验证账号切换、详情撤权和旧快照失效，应用包可加载 三套分层动作与八组独立饰品，深浅色沿用画布和选中语义色。原生系统标签栏只保留可见名称时，手机仍能进入「我的」和账号中心。
- [自动] `TestGitHubDeviceFlow`、`TestGitHubManagedToolbox` 与收件回读用例覆盖设备工具登录、取消、禁用、同名冲突和单链接文件校验。宿主独立指定工具及文件边界，不能因复用传输而取得设备权限。
- [自动] `TestDeviceWorkPause`、`TestDeviceWorkFiles`、`TestDeviceWorkServerHost` 验证暂停不掉线，重连和心跳不恢复接单，派工、文件预览和双向传输、终端、设备工具、宿主操作被拒，派派收到带设备名、恢复办法的 device_paused。主人恢复后原连接可继续使用。暂停前后均不能通过旧接口读写记忆。
- [自动] `TestNodeAgentWorkerDefaults` 暂停前签发的执行卡在暂停时提交即失效，恢复后重放也不派工。带单次模型覆盖的请求同样拒绝，恢复后原默认选择不变。
- [自动] `TestWorkerCodexDeliveryEvidence`、`TestWorkerPermissionBoundary`、`TestWorkerPermissionLifecycle`、`TestPermissionStopsWithTool` 和 `TestWorkerDecisionConversationLifecycle` 验证无关警告不改成功、失败进程不留待批卡，原生批准须绑定有效期内的原进程、原请求和原连接。
- [自动] `TestHostModelSelection`、`TestNativePermissionCodex`、`TestNativePermissionClaude`、`TestHostWorkerNative/permissions`、`TestWorkerDecisionConversationLifecycle`：按探测保存实体执行权限，对话、未知模式和丢失能力不放宽。原生请求只在当前连接、当前作业的原卡允许本次或拒绝，不重启执行；拒绝后不得另弹系统目录权限卡；取消、超时及断线不留进程或可重放授权。
- [人工必核] Web、桌面、iOS 和 Android 用相同目录切换引擎与用途，权限仅列所选执行适配器声明的档位，保存重开一致；检查深浅色、窄屏、长名和原卡命令与路径。

[模块索引与各端清单](index.md) · [测试总索引](../index.md)

- [自动] `TestWorkerExecutionTimeout`：实体执行的标准输出、错误流或心跳事件持续到达时跨越空闲阈值仍成功；静默 10 分钟或累计 1 小时均以 execution_timeout 结束，节点在线不替子进程续期。
- [自动] `TestWorkerDecisionConversationLifecycle`、`TestReauditWorkerReconcile`、`TestDispatchTaskOfflineResumeCancel`：设备离线时原卡答复入队可取消，未开始不显示执行中，ACK 不等于开跑；重连按原命令对账，已开始断线、已确认或已开工但 ACK 丢失后持续缺报仍可回收，不重复派工。
- [自动] `TestHostDispatchRoute`：多设备无偏好泛指 device 返回 select_node、仅候选 node_id 和名称，不建单或猜设备；精确 ID 和别名可派发，错名与缺原生能力分别报 permission_denied 和 device_update_required，诊断不含设备名和参数。
- [自动] `TestHostManagedModelSelection` 与 `TestManagedCatalogEvents` 用真实连接核对托管宿主忽略遗留实体机执行模型、引擎与重选标记，平台默认预览和派发一致，托管目录变更只通知一次、无变化心跳不重写，云端来源停用后拒绝新任务、同名换源的旧卡过期、实际派工不接受客户端覆盖，派派对话覆盖和平台默认只记录本次有效值。远程重试回执必须匹配原决定编号，缺失编号不得结算。命令即使已确认送达，旧结果也不能结算，当前编号的空白成功结果必须记为失败。
- [自动] `TestHostV1Frames`、`TestModelChannel`、`TestHostModelChannel`、`TestHostManagedModelSelection`：旧注册帧缺省字段原样往返；真实渠道名与稳定 ID 经重探测、节点与派派读回后保持一致；按引擎、渠道、模型隔离档位。拒绝伪造来源、标签越界、跨渠道档位与未经托管宿主确认的选择，不回显凭据。
- [自动] #1015 `TestWorkerPrivateInput`、`TestWorkerTaskOnly`、`TestWorkerWorkspacesDir`、`TestSessionCacheWorkerTemp`、`managed-agent.test.cjs` 和 `pi-worker.test.mjs`：桌面保留节点覆盖，本机执行只接收任务、按需技能和续跑答复，根目录只传给执行环境；实体执行按系统用户家目录或显式根注入 `PAICO_WORKSPACES_DIR`，不随托管 HOME 或会话临时目录切换。临时 Git 工作树只放在 `<根>/<repo>/<name>`，不得散落在主仓旁；清会话后工作树仍可用。
- [自动] `TestWorkerPrivateInput`：八种本机引擎及保留适配器通过 stdin 收到长任务的只读说明引用，执行中能读回含引号、换行、前导短横线的超 40 KiB 原文；进程参数不含敏感片段。首跑、续跑保留沙箱和会话绑定。
- [自动] `TestWorkerUsage`、`TestWorkerSteerUsage`、`TestWorkerLifecycleHeartbeat`：仅累计 Pi 助手结束和 OpenCode 步骤结束，Qwen、Kimi 只认有效原生统计，Codex 多次追加累计量只上报差额；未启用或非当前作业不收帧。
- [自动] `TestTaskWorkspace` 验证默认根、自定义根及合法根软链、权限、同任务跨执行复用，拒绝不合法 ID 和软链逃逸。

本清单覆盖 Host v1 协议、设备密钥安全、原生执行与托管 CLI 后端契约；四端 UI 与平台能力差异见分端清单。

- [自动] `TestWorkerCodexDeliveryEvidence`：同一执行目录的相对路径写失败后，绝对路径重试成功可结清；另一目录的同名文件不能抹掉失败。

- [自动] `npm --prefix apps/web test -- App.test.tsx HostSetup.test.tsx -t 'granted third choice|connection notice|renames personal devices'` 核对有缓存断流时保留入口但不沿用授权、撤权清除、无缓存断网仅提示一次，设备菜单保留操作和改名。
- [自动] `tests/devices/api/secrets_cases.py` 经 `python3 tests/run.py api --case S-1` 与 `--case S-2` 验证 API 建密钥、对话只传代号、直贴保存隐藏来源与长期记忆仅记代号。
- [自动] `tests/devices/api/secrets_cases.py` 经 `python3 tests/run.py api --case S-3` 与 `--case S-4` 验证同名替换、删除不回显及删后派工返回 202 但设备以缺失代号拒绝执行。
- [自动] `tests/devices/api/test_secret_replay.py` 加载脱敏回放样本 `tests/devices/fixtures/secret-masking-replay.json` 验证无合成金丝雀原文回流、响应头含 `no-store` 及删后终态为 `failed`。
- [自动] `tests/devices/api/verify_nodes.py` 在独立本机栈验证节点上线、能力发现与跨账号隔离。
- [自动] `TestCodexChatProbeCache` 计数同一安装的版本、帮助、功能进程，冷启动 3 次，热态 0 次。登录与权限仍实时查询，槽切换、文件替换、失权及版本回退拒用旧证明。
- [自动] `TestAgyChat`、`TestHostAgySelection`：托管 Agy 就绪后可同时选作对话与执行；复核公开 PLANNER_RESPONSE 首字、工具续轮、含缓存用量、叫停与未登录分类，缺启动参数或档位失效不回退。`host-images.test.mjs` 用真机 Codex 回环验证终态前流式首字，Agy 本地回环验证 1,999 码点和图片像素、无原路径、单轮复用与累计缓存读。`TestAgyWorkerUsage` 与 `host-usage.test.mjs` 核对外置缓存只加一次、空缓存不丢用量、输出含思考；离线核对只续传新结果，取消或超时须回收进程。
- [自动] `TestAgyProbeNetworkFailureKeepsLocalReadiness` 区分目录读取超时、一般失败和明确要求重新登录。前两者保留本地就绪，要求登录时立即停用，均不影响其他引擎。
- [自动] `TestRuntimeReconnect`、`TestManagedCLIWindows`、`TestHiddenCommand`（Windows）、`runtime/bot-runtime/host.test.mjs`：含空格路径、重连不重复自检、失败不假报对话能力、后台进程无控制台；无符号链接特权的隔离登录可发起对话。
- [自动] `TestPiChatProbeCache`、`TestPiHostPool`：托管 Pi 同槽并发与连续聊天只探测一次版本及能力；换槽、替换、失去权限与不合格版本均不得借用旧就绪结果；账号切换销毁热进程。
- [自动] `TestManagedCLIPiChatCapabilities` 与 `TestHostRunner`：托管 Pi 切换后不沿用旧槽对话授权，返回 `HOST_AGENT_UNAVAILABLE`；桌面撤销时推理进程退出，服务节点整理仅用宿主记忆工具。
- [自动] `go test -race -count=1 ./node-runner ./packages/host -run 'TestDesktop(Drain|Control)'`：仅通过已鉴权的本机控制通道查询版本与活跃工作；排空拒接新派工和新会话，既有执行、待决、在跑轮次及传输保留至终态；失去控制连接不取消任务，显式停止和设备撤权立即清场。
- [自动] `TestHostProtocolAdmission` 与 `TestHostDesktopReregistration` 验证旧协议以 WS 1008 拒绝、重复预登记保留节点与协议且拒绝冒充设备类型。
- [自动] `TestNativeReadReplay`、`TestNativeResume`：[本机回放](../tasks/fixtures/native-917.md)省略起始目录直接读隐藏文件和软链，歧义只澄清一次，同会话答复后读取，无只读索权；引导不扩权，密钥和运行状态不外泄，未完成报失败，纯问答可成功。
- [自动] `TestNative917`、`TestNativeHomeCancel`、`TestNativeBinding` #917：合成 ~/.orca/bots/bot-5 含根内绝对、相对软链，实体机原地读写且无重复授权卡或 workspace_unsafe；省略路径按任务分配独立空目录，同任务复用，无任务按执行隔离，显式 state/toolbox 和凭据根拒绝，取消不删原件；云容器绝对链接仍受控。
- [自动] `TestManagedCLICodexFirstLogin` 与 `TestHostChatVersions` 验证隔离登录和本机对话协议版本。
- [自动] `TestDeviceSecrets`、`TestSecretInjectionAndBurn` 与 `TestSecretEncodedVariants` 验证设备端加密隔离、环境变量单次注入及编码变体输出脱敏。
- [自动] `TestNodeTelemetryHeartbeatAndWorkspace` 与 `TestNodeUpdateConfirmationAndDrain` 验证本地多盘遥测去重与远程手动更新确认门禁；心跳不再传目录表。
- [自动] `TestNodeUpdateOrdering` 验证安装与排空双向乱序、空闲回执、升级及回滚。桌面 `apps/desktop/test/app-updater.test.cjs` 覆盖同版和异版排空、非目标版本或构建、未注册、重连及健康窗口超时保留回退能力。`apps/desktop/test/skill-cache.test.cjs` 在默认并行测试中等到首帧再退出 Electron，关窗保留任务，托盘退出回收忙碌实例，异版交接保留在途会话至完成。
- [人工必核] 零引擎可上线；隔离测试设备核六款受管引擎原生参数，已装版本核首轮、续跑、跨目录搜索、原地写与停止；macOS 启动零批量探测，未检查不显示拒绝。
- [人工必核] 物理设备通过统一「＋」工具箱管理第三方工具与智能体；智能体卡无开关，用「…」菜单禁用、从「＋」重新启用，不重装或退出。移除托管 GitHub 后系统 PATH 中的 `gh` 登录保持，重新添加可用。
- [人工必核] 下载期间逐帧核对按钮引用、禁用状态和样式，零闪烁、零重挂，未确认节点不可写；多盘按 `metrics.disks` 分盘显示已用与剩余两段，热插拔不重复计量。
- [人工必核] 已确认空列表和非空列表均显示「环境变量 ⓘ / ＋」，与第三方工具一致，帮助独立可点，添加按钮保留读屏名。短断流保布局不写；断网与设备离线分开，离线页只有必要状态和操作，无重复说明，撤权或切号清敏感数据。

- [自动] `go test -race -count=1 ./node-runner -run '^TestSeat'` 换机排空可撤销，不触发更新，不接受新工作，旧代次不能撤销新排空；踢出通知停止重连。
- [自动] `TestSeatTransfer` 浏览器作为文件发送端或手机作为接收端，传输期间不可推荐；排空阻止新传输，原任务结束自动交接。

- [自动] `go test ./packages/host ./server -run 'Native|WorkerDecision|DispatchTask'`：新旧 Core × 实体节点四格，仅双向声明原生能力且作业带标记可在 HOME 首发、恢复。重连丢弃旧恢复，取消、状态与升级仍可用。
- [自动] `go test -race ./node-runner -run ResourceReveal`：两张独立揭示票并发兑换各一次，过期、重放、换号、文件替换均不得返回路径。
- [人工必核] 四端选在线实体机，留空起始目录仍可确认，粘贴含空格的长路径时随宽度折行且不插入换行符，切换设备不沿用旧路径。旧目录申请和畸形卡只读，不引导重试、不出现确认入口或待处理提醒，正常技能、更新、禁用与提问卡仍可操作。
- [自动] `TestNodeAgentWorkerDefaults`：设备默认配置与实际派工帧、持久作业一致，派派对话设置不覆盖执行参数。核对禁用、重新启用与删除后默认引擎和来源的有效性。
- [自动] `TestNodeAgentWorkerDefaults`、`TestTaskDirectoryBoundariesAndLegacyAllowedRepos`：旧配置可读，设备不上传目录白名单；新增和修改智能体忽略旧空命令，拒绝非空命令，响应不含命令。

- [自动] `TestP2PTransferEndToEnd`：真实接收端注册后，传输完成通知的目标与标题使用本次登记的设备名；macOS 系统名覆盖配置名时仍须核对进度、完成和保存路径。
- [自动] `TestMacComputerName`、`apps/desktop/test/os-version.test.cjs`、`TestDeviceAliasLifecycle` 核对 macOS 首次上报和重连优先使用 ComputerName，排除 bogon、localhost，重新注册更新原名称并保留用户别名。
- [自动] `go test -race ./server ./node-runner -run 'Test(ModelSpeed|ModelCatalogArguments)'` 校验双向新旧能力、重连、显式快速覆盖和缺省标准，拒绝不支持的快速和非法值，核验命令行参数。`TestHostModelSelection`、`TestHostManagedModelSelection` 核验旧库的 `priority` 在设备执行、实体与托管对话中读回为 `fast`，缺省对话为标准。同一模型的思考档位失效或速度非法时，不得静默继承快速默认值。
- [人工必核] Web、桌面、iOS、Android 的设备对话与执行、派派覆盖，以及管理后台两类默认模型，分别在浅深色与窄屏切换模型，检查标准默认、快速前后额度提示、保存回读及无能力时隐藏快速。跨宿主迁移后抓取隔离上游请求确认档位。
- [自动] `TestChatTextPage` 从真实接收目录按码点读取当前轮托管文本，核验末尾、篡改和跨会话拒绝。

### 实体设备智能体登录
- [自动] `TestLoginProxyPassword`、`TestLoginProxyPasswordStream` 验证登录 PTY 单独回显的 1～5 字节、6 字节及更长代理密码、UTF-8、编码变体与完整地址均被遮蔽，任意字节切分不提前泄露，结束刷新保留普通文本，空密码不参与匹配。`TestLoginProxyAuthority` 覆盖无协议代理与单字符密码，任何分片不泄漏单独回显、不破坏正常授权链接。
- [自动] `TestLoginProxy`、`TestLoginRefresh`、`TestLoginPrompt`、`TestManagedCLILoginAndDispatch` 验证仅主人设备代理在下一次登录覆盖同名大小写进程变量，删除后回退，派派专属、任务引用与危险变量隔离，交互输出不回显代理。
- [自动] `TestLoginPTY`、`TestLoginStatusEvidence`、`TestLoginFrame`、`TestLoginClose` 验证登录子进程退出原因不被 PTY 的 EOF 覆盖；零退出、明确 HTTP 403、未知非零、取消、超时、启动失败与旧节点错误，关闭帧只携带安全原因。
- [人工必核] Web、Electron、iOS、Android 用本地登录夹具验证授权可继续，失败后断连不覆盖原因，旧节点无错误时提示查看状态，重试清空旧原因。

### 托管登录收尾与 Linux 分盘
- [自动] `TestLoginProbeOutcome` 与 `TestLoginPTYExit` 验证登录成功探测与终端正常结束无论先后，始终不闪失败，成功只提示一次。非零退出、探测未就绪或无结束帧断连可见失败。取消后迟到事件不影响新会话，重试可成功。
- [自动] `TestLinuxMounts` 和 `TestServerDiskInventory` 验证 Linux 根卷与任意目录下的真实数据卷分别计量。覆盖映射设备、转义路径、长挂载记录、同标识异盘、绑定挂载、子卷与单点读取失败，不计内存盘、循环设备和虚拟层，不上报路径。
- [实拍复核] `PaiCoUITests/DeviceToolsUITests/testManagedLogin` 采集手机授权成功到登录卡关闭期间不得出现会话结束或连接失败，断连后可重新发起登录。

### 设备详情分组

- [实拍复核] `HostWorkspace.audit.cjs --device-detail`、`DeviceToolsUITests/testOfflineDeviceToolsMatrix` 和 `DeviceToolsUiTest#offlineDeviceToolsMatrix`。桌面设备与无头服务器的两项默认设置只从设备目录选择，空目录不可提交。依次检查智能体、第三方工具、环境变量。空白副标题不占高，额度保留。工具为空仅显示标题、帮助与添加，失败仍可见。

### 智能体与模型
- [自动] `ModelPicker.test.tsx` 验证默认执行和对话保存时，自己的登记回推不报「设置已变化」；真实外部版本冲突阻止覆盖。见[选模清单](../chat/checklist.md)。
- [自动] `TestDeclaredThinking`、`TestModelCatalogArguments`、`TestNodeModelCapabilities`、`TestCodexMaxExec`、`TestNativePermissionCodex`：只认具体来源、模型和用途上报的档位。七档、未知合法标识与 CLI 启动参数逐字相同，超长、过量、注入、跨来源、跨用途及未声明的档位不能通过。真实回环 exec、resume、原生审批的上游请求均须为所选 max，不能降档。
- [自动] `TestNodeAgentWorkerDefaults`、`TestHostModelSelection`：仅从未选过且本人启用的就绪候选唯一才自动选。明确选择的引擎或来源失效后保留意图，原卡拒绝换设备、引擎、来源、模型、档位或权限，恢复原选择或由主人重选才可用。单次换引擎、来源和模型不改默认或权限，非法组合不建作业。
- [自动] `ModelPicker.test.tsx -t unified` 同智能体单来源直列，多来源按稳定来源 ID 分组，同名模型按来源保存，改名保持身份，失效来源禁止提交。云端目录声明的智能体可见，纯对话无执行权限，切换模型按能力刷新思考、快速与权限。已知档位翻译，合法新档位按标识区分，隐藏非法选项。云端只编辑默认执行。派派原有覆盖能恢复为平台或设备默认，目录移除后仍能撤回。失效执行来源保留原名并提示重选，显式清空后不改投。预览和正式界面同验。iOS `testDeclaredEffortsAndStaleApproval` 和 `ModelSettingsTests`，Android `AgentConfigurationTest` 和 `ModelPickerTest` 同验失效与重选。
- [人工必核] 四端深浅色及窄屏逐一查看实体、无头及云端设备和派派详情。核对智能体彩标、长模型名、仅歧义显示来源、非默认强度及快速闪电。工具与环境变量均为加号且读屏可辨。切换宿主、继承和覆盖后核对回读与实际路由，来源删除不得换账号，能力缺失不得扩大权限。

## Linux 无头 Server

- [自动] `TestServerSessionProcess` 用回环身份与节点服务验证首次登录、重启、续期轮换、换包后同一账号和节点恢复、并发排他、暂时断网、撤销、登出及重置。输出不含验证码或票据。
- [自动] `TestServerSessionFiles` 验证服务账号独占目录、文件类型、权限、属主、链接、损坏、中断及原子替换失败。

- [自动] `TestWorkerEnginePriority`、`TestExecutionRoutePreference`、`TestWorkerSelectionIntent`、`TestNodeAgentWorkerDefaults` 覆盖未选、手动清空、唯一与多个候选、失效重连、旧卡变更、明确重选后的回执。`TestDispatchReadinessBatch` 对照多引擎的 SQL 次数，旧连接或未经授权的引擎不入选。
- [自动] `TestManagedChatNeverUsesNodeDefault` 校验托管对话只取派派覆盖和平台默认，忽略存量节点偏好。个人设备与无头服务器仍可使用设备默认。
- [自动] `TestCatalogHeartbeat`、`TestCatalogWrites`、`TestCatalogDelivery` 计数真实连接中的目录与 PG16 列更新。重连、登录变化、显式空目录各发送一次，重复与乱序快照不重写；失败未送达的目录可重试，伪造修订不能隐藏退出，心跳仍续期并上报活跃作业。
- [自动] `TestCloudFileRefs` 验证入口提供的设备名与归属不混用。GitHub 设备登录和分块接收复用同一套协议，认证开关、安装和落盘目录仍由各宿主决定。
- [自动] #1024 `TestHostManagedModelSelection` 云电脑只在主人当前派工指定思考档位。核对原来源、版本、目录和次轮默认值，拒绝换来源、未开放档位和旧宿主静默回落。
- [人工必核] #1024 计时派工核对设备执行记录、回执和结果。工具请求格式错误时不得猜测命令、重放已执行动作或绕过权限。即使拆题后只收到一次回执，也要确认执行是否真的成功。
