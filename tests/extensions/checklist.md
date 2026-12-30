# 技能资产与账号级远程 MCP · 测试清单

- [自动] #1032 `TestChatSkillPull`、`TestMountedSkillPages`、`TestHostLoop` 挂载三个技能和超帧正文，首帧仅含本派派、本范围的轻目录，人设正文仅在 SOUL，`TestHostManagedLoop` 核对独立简介更新后下一轮仍可见。按需分页读正文及引用，显式 offset=0 也返回引用目录，长目录翻页重验挂载，极端转义路径不超帧，换版、卸载、其他派派、设备专用和越界路径拒读。
- [实拍复核] #1010 `McpUiTest#retryEmptyLightChinese` 空 MCP 服务和技能库核对列表与详情各自的沿河插画、唯一添加操作、深浅主题。挂载技能用加号，解除挂载用带对象名的图标，确认后回读。
- [自动] `TestAuditDeletedSkillRetainedUntilLastWorkerTerminal` 核对已删除技能由最后一个执行保留，过期重试回执不释放文件，当前代次结束才回收。
- [自动] `TestWorkerRoundTrips` 同一批派工固定最新技能版本、内容摘要及引用，排除内置、已删、未挂载和仅对话技能。

[模块索引与前置](index.md) · [测试总索引](../index.md)

本清单覆盖技能资产、节点缓存与账号级远程 MCP 的接口契约、独立账本验证及四端扩展界面。

- [自动] `SkillCacheSetting.test.tsx`、`NodeView.test.tsx` 验证仅已核对本机身份且具备读写能力的桌面详情按需读取技能缓存。确认后清理、取消无写入，保留占用提示、失败重试和清理后容量。无能力、远程、云设备及普通网页不展示本机操作。
- [自动] `tests/extensions/api/skills_cases.py` 经 `python3 tests/run.py api --case SK-1` 验证原会话技能换版立即命中新码，未挂载派派及卸载后新会话均不泄漏旧码。
- [自动] `tests/extensions/api/mcp_cases.py` 经 `python3 tests/run.py api --case MCP-1`（需独立账本与观测器）验证发现不调用、单次随机回执与账本逐行匹配、停用与删除后旧动作返回 404 且账本无新增行。
- [自动] `tests/extensions/api/test_draw.py` 使用 `tests/fixtures/mcp/draw.py` 离线验证 MCP 协议握手、错授权 401、短窗口批次单次限制及未尝试拒绝反例。
- [自动] #1084 `TestPaicoDesignRecommendedPackage`、`TestPaicoDesignSeedUpgrade` 验证内置设计技能只推荐实际开放的 Markdown 成果工具，升级仅命中原装种子，管理员改稿和已安装副本保持原样。
- [自动] `TestRecommendedSkillRoots` 从仓根和 server/ 读取同一推荐种子，并核对显式目录；`TestRegionalWorkspace` 验证账号初始化和切换语言后八个内置模板的正文。
- [自动] `TestRecommendedSkillSeeds`、`TestSkillTagsRecommendedSearch` 验证新库八项推荐的中英文元数据、标签检索和落盘清单；`TestRecommendedEngineeringPackages` 离线核对工程三件套正文、脚本和模板，所有推荐包均无个人路径和凭据。
- [自动] `TestPaicoDesignSeedUpgrade`、`TestPaicoDesignRecommendedPackage` 验证旧设计种子原位更新至 2.2.0，保留个人副本、管理员编辑、停用和删除状态。
- [自动] `TestRetiredRecommendedSkills` 验证重启只清理退场内置推荐和平台文件，同名手工记录、已装个人副本及其引用仍可读；工程种子的管理员改稿不得删除。
- [自动] `TestRecommendedSkillSeeds`、`TestRetiredRecommendedSkills`、`TestPlatformSkillsIsolationAndCopy` 联查中英推荐清单与公开列表，撤下的运维技能不复活，用户安装的副本保留，管理员停用或删除后重启不覆盖。
- [自动] `TestOwnerSkillActions`、`TestPlatformSkillsIsolationAndCopy` 与 `TestSkillReferenceCache` 验证三层技能隔离、个人副本版本递增及节点只读缓存一致性。
- [自动] `TestMCPResourceAndActions` 与 `runtime/bot-runtime/host-pi.test.mjs` 验证跨账号同名 MCP 隔离、认证头不回显、撤权旧审批失效及 Host 授权范围内的精确动作发现。
- [自动] `apps/web/src/components/McpPage.test.tsx` 验证列表加载失败隐藏上游诊断、重试恢复空态且不依赖云节点。
- [实拍复核] `tests/extensions/ui/mcp-browser.audit.cjs` 覆盖 `retry`、`add`、`refresh`、`toggle`、`delete` 单动作，核对拒绝本机地址、刷新失败保留旧工具与二次确认移除。
- [自动] `apps/web/src/api/remote.test.ts` 与 `apps/web/src/App.test.tsx` 的 `personal skill scope` 验证 Web 和桌面端普通技能默认同时适用于派派和设备执行，三种范围新建、编辑后回读一致，单改其他字段不提交范围，兼容旧快照和本地预览缓存。
- [人工必核] Chrome 和 Electron 中新建个人技能，分别选择派派、设备执行、两者，保存后重开详情看范围，切换中英文和深浅主题，确认窄屏表单可滚动、提交按钮可达。
- [实拍复核] `tests/extensions/ui/skills-browser.audit.cjs`、`tests/extensions/ui/skill-detail-browser.audit.cjs`、`tests/extensions/ui/member-skills-browser.audit.cjs` 与 `tests/extensions/ui/skill-cache-browser.audit.cjs` 核对技能详情、派派绑定页（`info`）与缓存状态视觉。
- [实拍复核][iOS/Android][local] Apple `PaiCoUITests/MCPServersUITests/testManagement`（含 `testAddFormDarkEnglish`）与 Android `McpUiTest#retryEmptyLightChinese`、`McpUiTest#addFormDarkEnglish` 核对空表单禁提、宽屏分栏与手机返回路径。
- [人工必核] 变更远程 MCP 发现或调用链时，须在获准公网测试端点核实独立账本唯一调用记录与停用反证，结束后立即通知撤除一次性端点与授权，严禁以模型自述代替账本证据。
- [自动] `TestPaiBootstrapAndCleanup`：新建派派初始化只挂载用户已添加且可用的技能，不自动复制或挂载系统推荐技能；空目录启动、重启均零挂载。
- [人工必核] 四端 MCP 为与技能同级的独立主页面，宽屏从主导航、手机从「我的 → 扩展」进入。专属空态与技能页对齐，只留一个新增入口；无云节点仍可管理，换号不沿用旧列表。
- [实拍复核][Android][local] `SessionTabsUiTest#primaryRailSelection` 逐图核对技能与 MCP 服务主导航切页沿用统一左轨、分栏与选中项；窄屏从「我的」进入并按原路径返回。

- [自动] `go test ./server -run 'MCPResource|HostMCP'`：Host 仅按授权发现缓存动作，发现不外呼；单次调用一条回执，停用或目标变化后旧调用失效；写删各产生一次不含敏感值的账号目录失效。
- [自动] `go test ./server -run 'Recommended|SkillTags'`：`TestRecommendedEngineeringUpgrade` 验证仅退场整包指纹匹配的旧架构和测试种子（含历史正文与引用修订），保留改过正文或引用的推荐、手工条目和个人副本。
- [自动] `go test ./server -run '^Test(WorkerDecisionConversationLifecycle|HostManagedLoop)$'`：实体和托管执行仅冻结 worker、both 范围，恢复沿用原版本；托管连接只能读取本机活动任务已冻结的文件。
- [自动] `TestMCPResultBudget` 用独立回环 TLS 测试文本和结构化响应的容量边界，超预算只发本轮只读引用，按码点还原全文，不重放，撤权或换轮拒读。
