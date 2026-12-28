# 设备节点、托管智能体、原生执行与本机密钥 · iOS / iPadOS

- [自动] `DeviceToolsTests/testDeviceWork` 本人实体电脑和服务器默认接单，暂停状态与在线状态独立，恢复后可操作。云电脑、临时设备和他人设备隐藏开关。
- [自动] `DeviceToolsUITests/testDeviceWork` 在中文深浅色下分别从手机系统底栏的“设备”和平板侧栏进入，核对暂停与恢复。系统底栏只提供本地化标题时也能定位。
- [人工必核] 深浅色和宽窄屏检查列表与详情的「已暂停使用」、切换失败保留原值和跨端回读。仅从「···」暂停或允许使用，暂停不停止桌面宿主。
[模块索引与前置](../index.md) · [测试总索引](../../index.md)

原生工程位于 `apps/mobile/ios/PaiCo.xcodeproj`，移动端不运行本机托管 CLI，重点核对远端查看、密钥与授权原卡。

- [实拍复核] `PaiCoTests/HostSetupTests/testModelAppearance` 与 `PaiCoUITests/DeviceToolsUITests/testDeviceActionAlignment` 逐图核对 iPhone、iPad 中英深浅：设备名称、原名和系统负载后按盘显示用量、总量、剩余、进度与图例，远程端没有存储更多、本机清理和目录授权。默认对话和执行保留两行及图标，随后为智能体、第三方工具、环境变量，三个＋居中同列且热区至少 44 pt。默认执行下无独立模型链接或多余分隔，执行选择页可进入模型登记，无可用模型时仍可添加。
- [自动] `PaiCoTests/ModelSettingsTests/testModelRegistration` 设备默认配置只有两行，模型登记仅在具备能力的桌面设备默认执行选择页开放，对话、服务器和陈旧页面不开放。 在隔离传输下仅本人在线实体设备同时声明 configure_agents 与 register_models 时开放。已启用引擎下可手填渠道键和模型 ID，重命名仅限 custom_provider 为真。渠道键和模型 ID 按 ValidAgentModelID 接受下划线开头、内部加号和 @，最多 200 个字符。拒绝连续两点、URL、盘符路径和绝对路径，渠道键另禁斜杠。无匹配目录时 PUT 只带引擎、来源、公开名称与模型，已知只带可用档位。核对 200 回执身份与能力；拒绝无权、陈旧、云端、内置来源改名、无效公开名和错配回执。七类错误均本地化且无后台原文，不改默认模型。
- [自动] `ModelSettingsTests/testDeclaredModelLevelsAndWithdrawal` 验证托管执行可独立恢复平台默认。相同名称重新上架时，没有生效记录的旧选择须标为不可用，明确重选后才能保存。停用不抹去选择，实体设备继续保留独立默认。
- [实拍复核] `PaiCoTests/HostSetupTests/testModelAppearance` 核对中英深浅两端的模型登记表单，公开名称和模型字段输入后仍有标签，摘要和菜单的快速闪电在深浅背景均保持亮黄，标准无闪电，登记已知无能力模型时保留只读关闭和标准；失败提示不带后台原文、输入仍在、保存按钮不会重复提交。
- [自动] `PaiCoTests/ModelSettingsTests/testServiceMarks` 核对引擎、厂商和模型分别取标，未知及自定义来源不借用品牌，custom_provider 为真时即使来源键是 openai 也不显示品牌，彩色资源不走模板。
- [实拍复核] `PaiCoTests/HostSetupTests/testModelAppearance` 和 `PaiCoUITests/DeviceToolsUITests/testManagedLogin` 在 iPhone 与 iPad 逐图核对中英深浅的管理智能体、登录面板、默认对话与执行，首项按目录选择智能体，实体、无头和云端都显示原色图标。第二项直列模型，多来源按公开名称分组，按来源键选择和回读。设备和派派摘要统一显示智能体原色图标与模型名。仅同智能体不同来源的同名模型补来源名，非默认思考强度轻标，快速仅亮闪电。窄屏保留完整模型名和操作。核对改名回读、来源失效拒绝写入、切换后清除不支持的档位。
- [自动] `PaiCoTests/HostWorkspaceTests/testNodeProgressKeepsDisplayWithoutReusingGrants` 与 `ModelSettingsTests/testDeviceModelsSurviveSiblingChangeWithoutReusingAuthorization` 验证进度刷新不闪确认中、同号他机上下线不撤销当前授权。
- [自动] `PaiCoTests/DeviceSecretsTests/testSecureFieldAndRevocation` 与 `DeviceStorageTests/testConfirmedReadingDuringUpdates` 验证密钥输入框保持与失权清场、存储分盘读数稳定。
- [实拍复核] `PaiCoUITests/DeviceSecretsUITests/testDeviceSecrets` 与 `DeviceToolsUITests/testManagedAgentMenu`、`testManagedLogin` 在 iPhone 与 iPad 核对密钥单行添加、智能体菜单与登录状态。
- [实拍复核] `PaiCoUITests/PaiCoUITests/test667AgentHelp` 与 `testManualClientUpdate`、`testCodexResetCardsAfterDefaultInBothThemes` 核对起始目录、帮助浮层、手动更新与重置卡。
- [人工必核] 在 iPhone 与 iPad 分别确认切换账号或节点离线后，设备详情内环境变量、待确认模型草稿与授权操作立即禁写并清场。
- [自动] `apps/web/src/components/HostSetup.audit.cjs` 离线对照 Pi、Cursor、OpenCode、GitHub Copilot 和 Grok 的 96 像素原色图稿与本端 PNG，拒绝灰阶底色、白标消失、像素或透明度不一致。原生界面另做实拍复核。
- [自动] `PaiCoTests/PaiCoTests/testExecutionCandidateSelectionAndConflictRefresh` 验证起始目录随原卡提交，冲突后仅新卡可确认，不沿用旧智能体信息。
- [自动] `PaiCoTests/GlobalSearchTests/testStage2WorkspaceActionRemoteEndpointsAnd409Handling` 在当前会话提交禁用确认，忙碌时保留原卡，配置冲突后显示已失效。

- [人工必核] 设备信息卡在 iPad 横竖屏、窄屏与辅助字号下核对 CPU 靠左、内存与系统版本和原名称右边缘齐平。同排共用文字基线，宽度不足分行，GPU 和单项指标均可读。
- [人工必核] Host v1 工作台刷新后保留各智能体独立和共享额度，缺失或异常额度不影响其他智能体。窄屏及平板横竖屏、深浅主题和大字号下百分比对齐，重置时间可读。
- [实拍复核] `PaiCoTests/HostSetupTests/testHostViews` 在设备列表注入 502，保留已加载的设备。`PaiCoUITests/PaiCoUITests/testAutomaticDeviceRefresh` 核对手机与横屏平板深浅主题与大字号布局，标题下无刷新或重试按钮，详情仍显示额度。
