# 设备节点、托管智能体、原生执行与本机密钥 · Android

- [自动] `DeviceCapabilitiesTest.deviceWork` 本人实体电脑和服务器默认接单，暂停状态与在线状态独立，恢复后可操作。云电脑、临时设备和他人设备隐藏开关。
- [人工必核] 深浅色和宽窄屏检查列表与详情的「已暂停使用」、切换失败保留原值和跨端回读。仅从「···」暂停或允许使用，暂停不停止桌面宿主。
[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/android/`，分别在手机与平板验证深浅主题与窄宽布局。

- [自动] `NodeTelemetryTest#detailOrderDoesNotDependOnViewportOrTelemetryAvailability` 验证本人实体电脑的存储区紧跟设备信息，离线和无遥测仍保留不可用状态，云设备、浏览器和手机不套用该分组。
- [实拍复核] `HostFlowUiTest#deviceDetailOrder` 手机与平板逐图核对设备信息、存储空间、多盘进度与图例、默认对话与默认执行、智能体、第三方工具和环境变量顺序，三个新增按钮同列且热区至少 48 dp。远端 Mac 不出现目录授权、本机清理和空更多菜单。
- [实拍复核] `ModelPickerUiTest#registrationOnlyOnDesktop` 核对默认执行下方无独立登记行及分隔，只有已授权的桌面设备在默认执行弹层内可登记，默认对话、服务器不展示入口。空目录仍可添加渠道，撤权后关闭旧表单。
- [自动] `HostSyncTest/managedWorkerSwitchKeepsAnExplicitFalse` 与 `ModelPickerUiTest/managedWorkerReconfirmsAReusedName` 验证托管执行明确关闭后仍保留原选择，同名新来源要手动重选，清空只恢复平台执行默认。

- [自动] `HostSyncTest.nodeProgressKeepsDisplayWithoutReusingGrants` 与 `HostSyncTest.managedModelsKeepTheirGrantDuringSiblingUpdates` 验证下载进度不重挂视图且不复用旧代授权。
- [自动] `SecretsApiTest`、`AgentConfigurationTest.managedCLITransitions` 与 `StorageBreakdownTest` 验证密钥条件新增 409、托管 CLI 四态转换与多盘占比核算。
- [实拍复核] `HostFlowUiTest#deviceSecrets`、`ManageAgentsUiTest#managedCLI`、`DeviceToolsUiTest` 与 `ManagedLoginUiTest` 在手机与平板核对设备密钥空态/删空、智能体启停与工具授权界面。
- [实拍复核] `NodeScreenUiTest#agentHelp667`、`NodeScreenUiTest#manualClientUpdate`、`StorageBreakdownUiTest#volumesAndQuota` 与 `CodexResetCardsUiTest` 核对起始目录、问号帮助、手动更新、存储与重置卡。
- [人工必核] 在真机或隔离模拟器核验两台同号设备同时在线时，仅目标设备离线/撤权清场且不影响另一台设备的模型显示与草稿。
- [实拍复核] `SessionTabsUiTest#foldDeviceKeepsDetail` 逐图核对同一台设备在平板分栏、外屏单页切换时不重新挂载工具区，返回列表后恢复手机底栏。
- [实拍复核] `ManageAgentsUiTest#managedCLI`、`#englishDark`、`ManagedLoginUiTest#deviceCode` 与 `ModelPickerUiTest#brandMatrix` 用隔离数据逐图核对设备详情、管理列表、授权弹窗的引擎标与厂商、模型标。中英深浅宽窄布局下原色清楚，标志与文字居中，未知引擎无假品牌，状态、系统图标与操作不受影响。
- [实拍复核] `ModelPickerUiTest#hostScope` 首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。
- [自动] `HostClientTest#registerDeviceModel`、`#writesDeviceDefaultsIndependently` 以合成数据核对设备模型登记仅发送引擎、供应商键、公开名称、模型、实际可选的思考与速度。已启用引擎下允许键入尚未同步的来源键和模型 ID，不发空值、建议值或额外字段。拒绝路径穿越、地址、超长 ID、非法字符和分段渠道键，模型 ID 可以包含合法单斜线。禁止未授权、离线、非本人、陈旧、云端及能力不匹配请求，拒绝错名、错键、非 200 与过期响应，登记不写默认值。`HostClientTest#registerModelNeverReplays` 回环核对 503 且 Retry-After 0 仍只发一次。
- [实拍复核] `ModelPickerUiTest#registerDeviceModel` 由合成快照赋予本人在线实体设备 configure_agents 和 register_models 两项能力，逐一撤销、遗漏或设为 false 时隐藏且旧表单失效。仅 custom_provider 严格为 true 的已有渠道能改名，同渠道跨模型名称一致，手填同键不得绕过内置渠道限制。逐图核对从默认执行弹层进入的已有渠道及各引擎的新渠道、目录内改名及目录外手填。已知模型空能力显示只读关闭和标准，目录外未确认时不臆测，登记不传空值或空能力档位。授权缺失、撤销、离线或换到托管宿主时入口消失，七类错误中英可读且不显示内部原文，失败保留输入，成功后按 200 返回模型名、思考和速度回显，重读后名称更新且两项默认选择不变。
- [自动] `HostSyncTest#effectiveModelIsReadOnlyAndMemoryNeverUsesPaiUpdateTime` 在目录未加载时，继承模型保留来源和旧版推理字段，摘要不臆测同名冲突或非默认档位，快速标记仍可见。
- [自动] `ModelPickerTest#registrationReadback` 验证回显优先取设备建议，其次用已提交的值，缺失不猜。云端共享组件保留原位置参数调用，云端目录与摘要均显示实际智能体。
- [自动] `ModelPickerUiTest#managedAuthorization` 保留托管共享组件的位置参数；无明确外层授权、重复目录或目录带引擎时不允许保存，不能取首条或发送引擎。
- [自动] `apps/web/src/components/HostSetup.audit.cjs` 离线对照 Pi、Cursor、OpenCode、GitHub Copilot 和 Grok 的 96 像素原色图稿与本端 PNG，拒绝灰阶底色、白标消失、像素或透明度不一致。原生界面另做实拍复核。
- [实拍复核] `Stage2TasksWorkspaceUiTest#startingDirectory` 在实体设备执行卡后还有一条技能确认时输入长路径，软键盘出现后输入框、光标和确认按钮仍在视口内，折行不改变原路径。
- [实拍复核] `ModelPickerUiTest#separateDefaultsAndResetDependentFields` 与 `#brandAndSpeed` 切换到仅可选速度的模型时默认标准，可以直接保存。快速选中前后均有消耗提示，切换默认对话不改变默认执行。
