# 工作台、派派成员、实时同步与通知 · 共通清单

- [自动] #1104 `TestWorkspaceSearch`：中英文子串、多词、通配字符按字面检索，权限卡可按公开状态和编号命中且不重复。短语优先、同档新到旧和脱敏后准确总数不变，跨账号、已删、已清空内容不返回。
- [自动] #1108 `TestDeleteOrphanChain`：保留另一方历史；最后一派删除后无依赖终态链清零，脱钩请求不进快照。`TestCollaborationTopicPreview`、`Handoff.test.tsx`：冷刷新、增量和展开交接方向一致，侧栏不显示普通正文。

[模块索引与各端清单](index.md) · [测试总索引](../index.md)

本清单覆盖跨端共通的工作台同步、首派创建、通知语义与事件总线契约；四端 UI 与平台交互差异见分端清单。

- [自动] #1084 `TestWorkerRuntimeStop`。同话题按设备合并在跑和排队工作，只停止当前所见，晚到命令不影响另一次派工、其他话题或待答原卡。多台语义不明须先问。
- [实拍复核] #1084 `tests/tasks/ui/worker-cancel-browser.audit.cjs`、`PaiCoUITests/testCurrentConversationWorkAndBlankTap` 与 `ChatActivityUiTest`。按[聊天共通清单](../chat/checklist.md)从头像或「进行中」胶囊打开，核对设备去重台数、协作与待发队列并存、桌面居中弹窗、手机底部面板、名称、运行时长与停止按钮。停止一台保留另一台，零台隐藏设备计数，工作区靠事件刷新。

- [自动] #1040 `TestStreamProxyAbort` 和 `TestSSEIdleWriteDeadline` 用回环 HTTP 代理中途断流、空闲超过单帧写入期限后再发心跳。已开流不得追加 JSON 或第二个响应头，空闲等帧不触发写超时。`App.test.tsx` 回放窗口可见且连接完好时反复聚焦、后台恢复和离线重连，只有恢复时重开订阅。`page-server.test.cjs` 用真实桌面转发器中断已开流的网关响应，页面读取立即失败，不能等到看门狗超时。
- [实拍复核] #1010 `PaiCoUITests/GlobalSearchUITests/testRiverEmptyAndNoMatches` 打开派派信息，核对名称和简介、单行对话模型、点详情头像拍照及取消。各端派派信息内技能、连接器、设备等添加都用同色纯加号配「新建」，无框、底或投影，移除另有独立热区，读屏分别点名对象。核对未选会话、空通知、无搜索结果的沿河插画和主题切换。手机无派派时只显示一张插画，桌面列表和详情各一张。Android 平板核对中英文模型和档位、主会话空态，无话题加载错误。
- [人工必核] 定稿按[设备页](../../DESIGN.md#设备存储与更新)验空列表和已有设备，列表顶栏只留标题，空态的接入引导和列表末尾可用的「添加设备」及已授权扩展独立可达。旧版 `c5ee4149` 的派派信息更多菜单拍照与 iOS 非空设备列表顶栏加号仅供该版回放。
- [自动] `TestJellyFirstPai` 首派专用入口接受艾拉色照片，普通创建保留专属色限制，可用普通照片。
- [自动] `TestPaiBootstrapAndCleanup` 与 `tests/shared/test_e2e_harness.py`：普通建派要求用途和幂等键，重放复用原派，初始化失败不开始对话；清场仅回收本次资源。首派仍走独立入口。
- [自动] `TestNotificationSummary`、`TestNoticeGroupingAndTwoMinuteFallback` 校验普通正文不生成提醒，重要结果与原卡同轮合并，校验首段、Markdown、中文与组合 emoji 截断、图片和文件、空白与敏感信息回退，推送、桌面和重连摘要一致，待决卡优先。
- [自动] `tests/workspace/api/check_contract.py` 离线校验事件主题、版本与契约声明一致，无漂移。
- [自动] `tests/workspace/e2e/verify.py` 在独立本机栈验证首次登录首派创建、单条预写欢迎语（零模型消耗）、27 张保护头像与短时 PNG 下载、禁止跨账号删除首派。
- [自动] `TestPaiUpdateProfile`、`TestHostValidationRoutes`、`TestToolGrantCeiling`：仅主人工作台直发可更新当前派派人设或简介，未传字段保留，净变更只递增一次版本并产生 `bot.updated`；拒绝指定派派、空值、超长和明文凭据，参数错误返回 `INVALID_ARGUMENT` 和可纠正的原因，凭据命中 `unsafe_profile`，不回显正文。
- [自动] `TestProfileHostGuard` 禁止将设备密钥和私有记忆写回资料，保留原有职责可增补。`TestHostManagedLoop`、`TestContextAnchors`、`TestToolPolicyHostProjection`、`Audit866HostToolParity`：本机与云端同一动作契约，提交后原轮完成、宿主 `SOUL.md` 原子刷新，续轮读取新人设；工作台增量可见新简介。
- [自动] #1045 `TestDeletePaiConfirm`、`TestDeletePaiInvalidation`、`TestDeletePaiRace`、`TestCreatePaiAuthorizationAndValidation`：只许主人直发按明确目标提案，普通答复、旧许可、自删、重名、活跃任务、非本人目标、转发与回执均不出卡。确认与手删共用清理，锁内复核并原子结算，核对版本、过期、换代、已删、并发取消、重试与零回调。
- [自动] #1045 `TestDeletePaiOwnerCommand`、`TestDeletePaiLegacyFields`：完整中英文删派请求、重名用显式 ID 可提交；保留句中的 ID、中文长名称前缀、否定、提问、删消息和移出组均不出卡。旧名称、简介、本地化描述、设备显示名命中敏感校验时不出卡、不写入对话或回显。未展示字段也不得明文复制入私有快照。
- [自动] #1045 `PaiProposal.test.tsx`、`ApprovalContractTest`、`testPaiProposalIsNotApproval`：删派不预览、不回传目标；待办只列未结算卡，创建仍须预览。
- [实拍复核] #1045 四端打开删除原卡（Web：`SKIFF_QA_CASE=1440x900-dark-delete python3 tests/run.py tests/workspace/ui/remote-surfaces.audit.js`），核对名称、简介、设备、不可撤销提示与红色确认、取消；原位显示已删除、已取消、目标已不存在或失效，无空泡、跳页或底栏变化。
- [自动] #1042 `TestCreatePaiApprovalBindsTurnAndProfile`、`TestCreatePaiBoundary`、`TestHostPaiBoundary`、`TestHostPaiSources`：本人直发才可提案，旧许可/回执/换参不得创建；同意图一次出卡即收轮，核对离线重试、过期、版本、并发确认取消、结果幂等与零回调。公开职责重合可交付，私有材料和转义密钥不得离机，可纠正拒绝只回安全枚举。
- [自动] #1042 `TestHostPaiBoundary`、`TestCreatePaiBoundary` 校验支付密钥、云访问标识、Webhook、短键值、带密码地址和转义凭据：下发脱敏，本机零工具请求，无模型或日志回显。单字及仅重复当轮答复不能作岗位模板；有上下文的 QA、开发、Android 开发工程师可以提案。
- [自动] #1042 `App.test.tsx` 回放建派确认遇设备离线、智能体不可用、存储、超时与暂停，按受信错误码提示，未知错误不回显；原卡恢复后只建一次。
- [实拍复核] #1042 `SKIFF_QA_CASE=1440x900-dark-proposal python3 tests/run.py tests/workspace/ui/remote-surfaces.audit.js` 定点检查 Web 设备错误与原卡重试，四端同一张创建卡，核对名称、简介、实际设备；未展开加载完整职责不可确认。跨端确认后就地打开新对话，取消、失效与设备错误不误建；纯卡无空答和思考秒数。
- [自动] `TestPaisCreateHost`：主人直发建派缺省沿用当前宿主，精确 ID 优先，账号内唯一名称或别名忽略大小写和首尾空白；原卡和批准落库绑定同一真实 ID。重名只列匹配候选，未知、离线、不支持或引擎不可用分码且不出卡。
- [自动] `tests/workspace/e2e/verify_events.py` 在隔离 Docker 栈验证 JetStream 业务事实事件初始化与幂等消费，重复运行无副作用。
- [自动] `tests/workspace/api/verify_notifications.py` 与 `tests/workspace/api/verify_browser_presence.py` 验证独立 SSE 事件流、按 `notice_id` 去重及 Web/桌面 60 秒真人活跃看屏静默租约。
- [自动] `tests/workspace/api/verify_push.py` 验证推送设备注册/心跳/注销、角色隔离（200/403/401）及禁用态合成密钥无明文回显。
- [自动] `TestWorkspaceWindow` 冷启动指定其他会话时，未加载历史的会话仅附带本会话仍有效的待决原卡，保留 `history_pending`。原卡可从通知定位，处理后重读不再携带，不夹带普通历史或已失效卡。
- [自动] `TestNoticeGroupingAndTwoMinuteFallback` 待处理原卡与主人可见派派消息同轮合并且卡优先，静默卡两分钟仍待决只向手机补推一次。
- [自动] `TestVisibilityLeaseRejectsOldSceneAndIdleInput` 旧场景与超 60 秒未活跃租约被拒绝，不能静默真实待决提醒。
- [自动] `TestBotAvatarWritesAndSequentialAllocation`、`TestEllaCreatePaiInOwnerTurn`、`TestOrdinaryPaiCreatesAfterApproval`、`TestPaiBootstrapAndCleanup`：首派、手建与 `pais.create` 省略头像持久化立体成片，保留顺序、历史别名、删除复用及显式头像，初始化失败重试后成片不变。
- [自动] `TestAvatarSeedAssetsAndPermissions` 与 `TestRetiredAvatarsAreReadOnly` 验证头像文件私有鉴权、越权拦截及历史预设只读保护。
- [自动] `packages/flat-avatars/verify-assets.mjs`、`TestAvatarCatalogReadinessAndPool` 核对 32 款 E 机位立体成片、20 个旧别名、服务端种子和客户端副本一致，拒绝旧平面图。
- [自动] `SoftAvatarTests/testHeaderMotionStreamEnd`、`TopicsTests/testHeaderMotion` 验证标题头像按当前派派汇总。回复取消、失败和完成均应结束思考，旧结束事件不影响新轮，设备作业只在「进行中」显示，不能维持工作动画。
- [自动] `SoftAvatarTests/testMissingPresetPNGsUseMatchingBundledThumbnail`、`SoftAvatarCatalogTest` 和 `npm --prefix apps/web test -- src/App.test.tsx -t "legacy coral"` 验证两种尺寸失效仍能恢复对应立体预设。
- [人工必核] 混排 mascot:design、mascot:product、旧别名、空值、缺参数和自定义耳机。预置旧文件缓存，检查冷启、重连、断网、资源失败、编辑取消与历史引用。列表、聊天、任务、搜索、详情、选择与通知同色同饰品，用户照片、上传图和品牌不变。
- [人工必核] 在隔离双设备环境下确认工作台与节点列表全程由独立 SSE 驱动、无前端 `setInterval` 轮询；同号第二节点两轮上下线后四次增量完整无闪烁。
- [人工必核] 四端用已登录快照冷启，延迟身份、节点登记与首个增量；直接进主台，无启动硬墙。首载无缓存失败可重试，同身份旧数据不清空，恢复后自动接续 SSE。
- [人工必核] 切后台再回前台并模拟断流、慢握手、等值与变化增量：用量条、设备、会话和已授权的横幅静默对账，清空、闪烁、主视图或浮层重挂均为 0，焦点与草稿保留。仅 401、退出或切号清身份缓存；撤权立即移除对应数据，未确认零写，拒绝迟到回包。
- [人工必核] 原会话收到系统通知后切换到另一个话题；点击通知并让前台 SSE ready 抢先，按原 `session_id` 定向回读 `history_id`，展示原会话及最新回复，不跳其他话题、不重复导航。

- [人工必核] 在话题内触发主会话来信、乱序 session.updated、message.created update 和重连，按消息 ID 覆盖原卡，定向刷新对应派派的最近话题，不切换当前阅读目标，不重复显示主会话。

## 聊天顶栏的派派形象

- [自动] `npm --prefix apps/web test -- PaiMotion` 验证三套可换色身体与八组独立贴片。逐帧核对时长、原点与上扩，伞盖和触手同源着色，恢复眼白高光与电脑原色。圆镜遮眼，工作屏幕遮镜框，实心处换体色不漏色。
- [人工必核] Electron 1291×872、2 倍屏同帧原图及 1:1 裁切核对细节和整窗中点，另查 1 倍与高密度、深浅主题、切话题、隐藏、离线、减少动态与实播节奏。
- [自动] `PaiMotion.test.tsx`、`TopicsTests/testHeaderMotion` 与 `PaiMotionTest` 核对同派派各话题。协作、公开工具步骤与本派派后台轮次优先，首个正文前思考，首字或同轮设备派发后退出思考。单独的设备排队、运行、等决定、待收回执与已删除或归属不符的会话均不触发工作。
- [实拍复核] `tests/chat/ui/topics.audit.cjs`、`HostSetupTests/testPortraitActivity`、`ThinkingTimeUiTest#headerMotion` 在 Chrome、Electron、iPhone、iPad 和 Android 手机的深浅主题中，检查预设和拍照形象的思考、工作与空闲打盹。核对紫、橙、蓝、绿、粉和纯黑的触手，耳机头梁、圆镜镜腿和惊醒时帆尖完整不漂，派出设备后立刻恢复原照。滚动时首条与末条完整可点。
- [人工必核] 对照默认派派与不同颜色、饰品、角度的头像，切换账号、离线与回前台，确认只在形象可用且可见时播放，低性能、减少动态效果与解码失败时仍能辨认本派派。
- [人工必核] 大屏从非首页或聊天草稿打开通知和我的，一级点空白退出，二级点空白保持，返回恢复页面、侧栏、选中话题、滚动与草稿。切换二级项目不重复移动，处理待办直达原卡。核对深浅色、中英文、大字、窄分屏及设备、模型、派派详情的操作与确认。

- [自动] `python3 -B scripts/sync-platform-base.py --check` 校验平台快照。用 `go -C platform/push-platform test -overlay ../../tests/workspace/fixtures/apns.json ./internal/push -run '^TestSummaryAlert$'` 验证派派推送的标题、正文和原会话深链完整进入 APNs 载荷。
- [自动] `TestRedisPublisher` 验证连续 100 次发布只建一条连接，订阅独立。失败丢弃坏连接，未确认事件保留原重放语义，取消等待不发布。

- [实拍复核] 对生产包用 Chrome 查看登录页和工作台资源请求。登录页不加载工作台和管理面板，进入工作台不加载未打开的搜索、设置、定时与设备详情。首次打开后检查焦点、关闭和数据回读。用 `SKIFF_QA_CASE=1440x900-dark-model-save` 定点运行 `tests/workspace/ui/remote-surfaces.audit.js`，全组须显式选 `all`。
- [实拍复核] `apps/desktop/scripts/package-mac.cjs` 签名包实开检查深浅窗口和两种分辨率托盘图标。Android `HostFlowUiTest#chatIdentity` 按可见的联网状态、主题、长名称截图，不按固定时间猜测页面就绪。
- [自动] `apps/desktop/test/app-icon.test.cjs` 校验 Windows 任务栏使用当前 EXE 的图标和带引号的启动路径，升级后应用标识不变。
- [人工必核] Windows 保留同应用标识的失效旧快捷方式，换目录启动新版，核对任务栏图标和重新启动的程序路径。

## 清空记录与离线补清

- [人工必核] #1093 两台设备断线期间清空同一会话两次再发新消息。验证增量、过期游标转全量、删除话题或派派、同名重建、已归档和切号，清掉旧历史与缓存并保留新消息。部分列表未返回的会话不得误判删除，迟到响应不得复活已删消息、预览或搜索结果。核对本机设备详情、浏览器账号中心入口唯一，断线和统计失败不误报为零。
