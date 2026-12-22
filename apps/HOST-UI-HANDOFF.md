# 713 旧云界面移交单

按 `b0175e4f` 盘点，路径从各端源码目录算起。开发橙接收下列专有内容和相应的隔离用例。清单记录交接范围，接收、双构建验收和清退均未发生。W1 保留旧发行入口，W2 接线，W3 验证挂载后切换，W4 在替代用例通过后按引用清退。旧版可编辑预制智能体、旧云默认值及旧选择器只供核对迁移范围。

## 静态接入点

组件须在构建时注册，并且当次已确认快照 `onboarding.extensions` 对应位为真。缺省不渲染。服务端不提供组件、脚本或跳转目标。扩展位不代替接口鉴权。

| 插槽 | 授权位 | 页面与边界 |
| --- | --- | --- |
| `host.acquire` | `host_acquisition` | 入门和设备共用的接入选项，允许零宿主。保留自己的电脑与自建 Server。 |
| `node.detail` | `node_detail` | 指定设备的额外详情。保留机名、在线状态、只读摘要和通用能力。 |
| `account.extensions` | `account_extensions` | 账号扩展。通用账号管理、远程 MCP、技能和登录独立保留。 |
| `file.destinations` | `file_destinations` | 额外文件目标。保留设备选择、本机权限、普通附件及历史文件卡。未选目标不能自动改投。 |
| `operations.panels` | `operations_panels` | 仅网页管理端，另需管理员身份。账号、推送及推荐技能管理保留。 |

Web 和 Electron 用 `components/HostExtensions.tsx`，Apple 用 `HostWorkspace.swift` 的 `HostExtensions`，Android 用 `HostExtensions.kt`。入门选项已在独立视图接入，其余为可静态调用的渲染入口，待新路由组合。各端开源注册表为空。下列截图名是既有脚本输出索引，未把旧云用例列为本轮联验。

## Web 与 Electron

根目录为 `apps/web/src/`，两端共用渲染层。

| 入口 | 交接视图、类型及状态 | 保留与拆分位置 |
| --- | --- | --- |
| 登录后旧配置、设备详情 → 智能体 | `api/{cloudAgents,cloudDirectory,previewCloud}.ts` 的 CloudSetup、CloudAccount、CloudCatalog、CloudSelection、CloudDirectory、CloudLoginSession、目录缓存和预览。交 `components/{CloudAgentList,CloudLogin,CloudModels,UserModels,ChatGPTLogin}.tsx` 的列表、启停、来源、登录与模型弹窗 | `App.tsx`、`api/{bootstrap,index,models,remote,workspaceSync,preview,seed}.ts` 的 cloud_setup、目录过期与 SSE 分支，`NodeView.CloudModelSettings`、`BotView.ChatOverride`。保留派派信息、本机智能体、工具箱、设备更新。 |
| 设备 → 个人云空间、设置 → 文件默认保存位置 | `api/cloudStorage.ts`、`components/CloudStorage.tsx`、CloudUsage、旧容量提示、云上传回执和预览路径 | `api/{clientErrors,deviceFiles,nodeCapabilities,previewAttachments}.ts`、`components/{SettingsDialog,ChatAttachments,ChatLocalFiles,MessageResource,DeleteMemberDialog,DeviceToolsSection,NodeActions,NodeTelemetry}.tsx` 中专有分支。保留普通传输、文件夹授权、RAM 指标、历史资源、真实设备工具。 |
| 设置 → Token 统计 | `components/TokenUsagePanel.tsx`、TokenUsage、TokenUsageGroup、`token_usage.updated` 引发的专有刷新 | `App.tsx`、`SettingsDialog.tsx` 的入口及 `api/remote.ts` 请求。保留通用偏好和设备管理。 |
| 运营台 → 云存储、服务提供商 | `operations/SkiffCloud{Agents,Storage}Panel.tsx` 和专属请求、表单、样式 | `operations/{IdentityPage.tsx,api.ts,operations.css}` 中 `#skiff-cloud-storage-panel`、`#skiff-cloud-agents-panel`。不改运营系统或基础计量。 |
| 桌面授权弹窗 | `apps/desktop/src/cloud-callback.ts`、`main.ts` 和 `preload.ts` 的 cloud-callback、close-cloud-callback、open-cloud-authorization，`apps/web/src/desktop.ts` 对应声明 | `apps/desktop/test/cloud-callback.test.cjs` 单独接收。保留本机登录、Keychain、会话分区、通用 IPC 与 `claimSetupHint`。 |

同时核对 `api/{nodeNames,memberNames,avatars}.ts`、`components/{SessionList,WindowControls,WorkspaceDialogs,WorkspaceSidebar,ui}.tsx` 的专有名称和图标分支。样式移交 `components/{chatgpt-login,cloud-agent-list,cloud-models,cloud-onboarding,token-usage}.css`，从 `styles.css`、`components/device-tools.css` 逐规则拆分。按引用核对 `ServiceMark.tsx`、`service-marks/{chatgpt,google,github}.svg`，共享品牌资源保留。

- 单测索引包括 `api/{cloudAgents,cloudStorage,deviceFiles,preview,remote}.test.ts`、`components/{CloudAgentList,CloudModels,NodeView,SettingsDialog}.test.tsx`、`operations/{SkiffCloudAgentsPanel,IdentityPage}.test.tsx` 和 `operations/api.test.ts`。混合用例只接收专有断言。
- 从仓库根目录查 `tests/ui/accounts/` 下 `user-cloud-browser.audit.cjs` 的 settings、models、thinking、empty，`cloud-switch-browser.audit.cjs` 的 defaults、loading、failed、empty、unsupported、exec，`cloud-agents-browser.audit.cjs` 的 list、detail、picker、replacement、last、all-off。保留 mcp、no-cloud-mcp 和普通设备用例。`tests/ui/operations/providers-browser.audit.cjs` 的 page、expanded、chat、statuses、narrow 及同目录运营入口和表单脚本按面板拆分。

## Apple

根目录为 `apps/mobile/ios/PaiCo/`。同步核对 `PaiCo.xcodeproj/project.pbxproj` 源文件、资源与测试引用。

| 入口 | 交接内容 | 共用文件内的拆分点 |
| --- | --- | --- |
| 派派信息、设备详情、来源与执行选择 | `CloudViews.swift` 的 CloudPanel、CloudChoice、CloudPicker，`CloudAgentList.swift`，`CloudModels.swift` 的 CloudSetup、CloudSelection、CloudCatalog、ExecutionDirectory、CloudDirectory 缓存及 PreviewCloudClient | `BotViews.swift`、`DeviceViews.swift`、`AppState.swift` 与 `AppState+{Account,Chat,Devices,Members,Sync}.swift` 中的选择、读取和换号失效。保留普通档案与设备能力。 |
| 设备容量、设置中的保存位置及 Token 统计 | `TokenUsage.swift`、`PaiCoApp.swift` 的 TokenUsageCard、个人云空间选项，`DeviceViews.swift` 容量段、`Preferences.swift` 专有错误 | `AppState+{Attachments,Drafts}.swift`、`{DeviceTools,DeviceTransfers,MessageResourceView,WorkbenchViews}.swift`。保留草稿、历史附件、文件卡、设备工具及跨电脑派工。 |
| 数据投影、预览及标识 | `{Models,Network,RemoteWorkspaceRepository,WorkspaceRepository,PreviewRepository,PreviewRepository+Fixtures}.swift` 内云目录、额度、默认目标及预览样本 | `{Editors,SoftAvatarCatalog}.swift`、`Assets.xcassets/Service{ChatGPT,Google,GitHub}.imageset` 按引用拆分。保留通用头像与本机引擎图标。 |

- 单测见 `PaiCoTests/{PaiCoTests,TokenUsageTests}.swift` 的 CloudProjection、CloudVisibility、CloudStorage、CloudPreferences、TokenUsage。UI 索引见 `PaiCoUITests/PaiCoUITests.swift` 的 `testCloudComputerNavigation`（devices、cloud、replacement、confirm、cancelled、picker、saved、settings）、`testModelPickerStates`（picker-主题-failed、unsupported）、`testTokenUsageFromSettings`（token-usage-settings）。另查 665-pai-model、691-chat-menu、691-filtered。保留设备、MCP 和通用偏好对照图。

## Android

根目录为 `apps/mobile/android/app/src/main/java/com/paico/mobile/`。

| 入口 | 交接内容 | 共用文件内的拆分点 |
| --- | --- | --- |
| 派派信息和设备详情 → 来源、模型、授权 | `{CloudAgentList,CloudDirectory,CloudForm,CloudModels,CloudScreens}.kt`，CloudSetup、CloudSelection、ExecutionDirectory、CloudCatalog、CloudRead、PreviewCloud 及内存缓存 | `BotScreen.kt` 的 CloudChoice、`Resources.kt` 的 CloudPanel，`{AppModel,Auth,MemberProfileUi,Notifications,PreviewEndpoint,Workspace}.kt` 的账号过期、云请求和旧投影。 |
| 个人云空间、保存位置和 Token 统计 | `TokenUsage.kt`、`MainActivity.kt` 的入口与旧默认选项，`NodeScreens.kt` 的容量卡 | `{ChatAttachments,ChatDeviceFiles,DeviceToolsSection,MessageResourceCard,MessageResources,NodeTelemetry,P2pPeer,Transfers}.kt`。保留本地传输、文件授权、会话、头像、附件和消息卡。 |
| 专有状态和资源 | 核对 `{ClientUpdate,CodexResetCards,LocalChatTurns,SoftAvatarCatalog}.kt` 中涉及云节点的条件 | `EngineBrand.kt` 与 `main/res/drawable/ic_{openai,google,github}.xml` 按实际引用拆分。保留更新、本机 CLI、重置卡与发送状态机。 |

- 同包 `test/` 下 `CloudModelsTest.kt`、`TokenUsageTest.kt`，`androidTest/` 下 `CloudPreferencesUiTest.kt`（682-empty、691-pai-model、691-pai-source、698-exec、691-key-draft）、`CloudAgentListUiTest.kt`（698-agents-*）、`NodeScreenUiTest.kt`（686-主题-detail、replacement、models、empty）、`TokenUsageUiTest.kt`（token-usage-light、dark）。保留普通节点和无云 MCP 场景。

## 双语与验收边界

逐处核对上述组件中内联中英文及错误映射，包含「个人云空间 / Personal Cloud Space」「Token 统计 / Token Usage」「云存储 / Cloud storage」「服务提供商 / Service providers」、来源授权、容量不足与默认位置选项。「云电脑 / Cloud Computer」作为通用设备名可以保留。各端名为 `01-cloudlet` 的头像资源不随云功能清退。

专有目录缓存仅移交实现与合成样本，不能复制用户数据、登录状态或凭据。接收方应在独立构建中验收注册与授权四种组合、断流或撤权后消失、无目标不改投、只读节点无物理命令。开源回归保留普通设备、账号、任务、历史文件和手动更新。消息发送、对账、气泡及重试仍归 710。
