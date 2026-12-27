# 派派协作开发规范

**极简最少代码原则**：开发和评审时逐行问：「删了这行，功能和安全边界还能成立吗？」如果能，就删掉；不堆砌局部特判，不套无用封装，不重复裁决。

- 用户可见的软件名统一为派派协作（PaiCo），业务文案和提示词直接使用定稿品牌名，AI 协作角色统一称派派（Pai / Pais），设备执行引擎（Agent / Worker）及人类用户、账号、管理员称谓不变。开源仓库为 `antu58/paico`，Go 模块为 `github.com/antu58/paico`。容器与服务名、数据库表及字段、API 路由保留既有标识。
- 工程包名为 `@paico/web`、`@paico/desktop`、`paico-bot-runtime`。macOS 输出 `apps/desktop/dist-app/派派协作.app`，保留已有 `userData`、Keychain 服务名、会话分区和 IPC 通道。
- iOS 工程 `apps/mobile/ios/PaiCo.xcodeproj`，Scheme 与主模块 `PaiCo`，测试目标 `PaiCoTests`、`PaiCoUITests`。Android 工程 `PaiCo`，`namespace=com.paico.mobile`，源码位于 `apps/mobile/android/app/src/{main,test,androidTest}/java/com/paico/mobile/`。
- Apple 全端 Bundle ID 默认 `com.paico.app`（iOS 单测 `.tests`、UI 测试 `.uitests`），Android 默认 `applicationId=com.paico.app`（隔离 UI 测试 `.uitest`、Instrumentation `.test`），FileProvider 使用 `${applicationId}.attachments`。iOS/iPadOS 分发见[签名与测试](apps/mobile/ios/README.md#签名与测试)；macOS 通过 Developer ID 签名和公证分发，保留本机节点执行能力，不启用 App Sandbox。逻辑推送 `app_id="skiff"`、OIDC `/skiff/callback`、`skiff://` 深链不改；正式切新包推送在 `/operations/#push-panel` 安排切换窗口。
- 以 `skiff.config.example.json` 为模板，网关、安装标识与部署地址只在忽略的 `skiff.local.json` 或构建参数中覆盖。iOS 用可选 `apps/mobile/ios/Config/Local.xcconfig`，额外反代用 `deploy/dev/nginx.extra.conf`。不得提交私有域名、内网地址、签名身份、Team 或凭据。

## UI 极简与文案红线（搭配 `paico-design`）

- 开发或评审 UI／UE 前先读根目录 [DESIGN.md](DESIGN.md)，复用各端 Design Tokens。界面只展示用户需要的状态、数据和操作。
- 禁止将后台实现规则、路由优先级、权限限制或数据级联细节作为常驻灰色说明；禁止「即将支持 / Coming soon」空区块和开发者内部状态枚举的堆叠。
- 危险操作的后果只在二次确认弹窗中说明，主页面保留精准入口。Web/Electron 改动必须用真实 Chrome 截图，原生 iOS/Android 改动必须用模拟器或真机截图，检查深浅主题、不同视口、浮层边界和上述噪音。

## 底座原则

- 边界守门，内部绿灯。IM 与 Webhook 只认 `connectors.trust_mode` 和入站策略版本。默认 `require_approval` 一请求一主人会话、一任务一原卡，待批不调用模型、工具、记忆或设备。原卡批准后走限任务、限代次的派派轮次；未知受限来源默认拒绝。仅在该请求真正终态时，向仍有效的原目标回发安全结论。
- `bot_judged` 可处理或提问，禁止任意外发和借子工作提权。`full_trust` 只对已验证的本人独占私聊有效。策略、凭据或目标变化不得沿用旧授权；诊断不执行。
- 派派信息页只显示记忆最后更新时间。主人在对话中让派派记住、查找、更正或忘掉。准入后统一读写本派派长期记忆，不按来源或轮次降权，严禁写入明文凭据。入口执行、密钥授权和外发分别裁决。记忆只按已提交的版本同步，不探测外部 CLI 私有转录。设备按 `secret_refs` 本机注入环境变量，IM 和 Webhook 不授予密钥操作或挂载权；设备密钥原文不回流模型，不写入持久作业。
- 系统提醒只认服务端 `notification_intents`：待处理原卡和主人可见的重要派派结果同轮合并，卡优先，纯卡允许空正文。四端仅在实际查看对应会话时静默，Web/桌面还须 60 秒内真人活跃；静默卡两分钟仍待决只补推手机一次。按 `notice_id` 去重，其他变化走 SSE。
- 主人直发与已准入工作在授权范围内直接执行。主人名下在线就绪设备天然可用；长期记忆记录偏好，不扩大权限。保留账号、显式禁用、系统权限、物理外发目标绑定和破坏性配置确认。
- 象棋原则：只定规则，不教下棋。内核、工具、事件和内置技能只给身份、基础规则、客观状态、契约和安全红线，不写操作顺序或话术模板。面向用户与派派称设备执行、云电脑和个人云空间，不暴露内部执行单元名。
- 首版固定前只维护 `server/migrations/001_initial.sql`；存量 dev 数据库使用仓库外一次性受控升级，停写、备份、核验后同步校验和，不累积 002+ 迁移链。

## 架构、测试与运维

新需求立项、重大改动、生产与消费核查、减法巡检或推翻旧设计时，先加载 `engineering-arch` Skill。
先读 [ARCHITECTURE.md](ARCHITECTURE.md) 的产品目标、核心信条与架构错题本，按七条铁律评审；拆旧或拦下错误设计后补记错题。

开发新需求、改需求、修 Bug、选测回归、补用例或发版准出时，先加载 `engineering-test` Skill。
按 [TESTING.md](TESTING.md) → [tests/index.md](tests/index.md) 定向执行。界面用例按[界面定点选测](tests/shared/environment.md#界面定点选测)指定单个状态。未确定落地的计划不入清单、不提前写测试；开发开始时先更新模块清单与测试用例，再实现业务代码；修缺陷补反例与脱敏回放，单条足够不跑整组。

连接环境、排障、备份升级、配置变更、漂移核对或发布回退时，先加载 `engineering-ops` Skill。
按 [OPS.md](OPS.md) → [ops/index.md](ops/index.md) 执行；默认只读，写操作先授权。运维与测试记录分开，只用已安装的 Skill 脚本，不复制进仓库。

## 密钥安全共责与提示词边界

- 用户主责，系统提供极简原语。主人通过设备详情或 API 在在线设备新建环境变量，对话只传代号。本人在工作台主动直贴并要求 `secrets.save` 时，可在指定设备新建本派派专用变量。直贴进入原消息和本轮模型输入，保存时隐藏来源；长期记忆只记代号。设备密钥不提供原文读取或导出。
- 工具清晰自述输入、权限、输出和副作用。派派（Bot）与 Worker 提示词只定规则，不教下棋，不注入密钥值、固定操作顺序或话术。

## 实时同步红线

- 禁止前端 `setInterval` 定时轮询工作台、节点、文件、会话等业务列表。所有跨端实时更新统一由独立 `skiff-notification` SSE 长连接事件驱动；连接就绪、恢复前台或事件触发时按需补同步。

## 任务与动态

- `items` 是任务（Task）的权威表。重开任务保留全局永久编号（如 `T-001`）。同一会话可并行推进多条任务。
- 任务写工具仅限主人直发与受控内部轮次；派派只更新自己的任务。定向来信优先使用 `target_task_id`，外部来源不得提升授权。单次设备执行或协作完成不得自动结束父任务，主人结项不隐式停止设备进程。
- 主人决策、跨派派协作与设备执行按 `task_id + activity_id` 绑定。客户端读取 `tasks[].activities` 和会话的权威 `needs_you`，按原卡提交决定。工作台按独立 `tasks` 域同步未完成任务，历史按需查询。

## 云空间与外部 CLI

- `skiff-server` 统一核算派派和 Worker 占用、协调短写租约并发布 `cloud_storage.updated`。`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。
- 开源与商业共用服务提供商池。OAuth、API Key、系统对话与执行默认及套餐额度仅由管理员在 `/operations/` 管理；普通用户接口不返回云端额度或凭据。对话仅按单派派「信息」覆盖、平台默认两层解析，清空 `chat` 即跟随平台；云电脑执行只用本人启用的就绪来源，首次可继承平台默认，显式全关后禁止新任务回落；会话仅记录实际选择。云电脑中 Google 登录用 Agy，其余 OAuth 和全部 Key 用原生 Pi，单作业内存授权，不下发刷新票。
- 「设备 → 云电脑」仅含个人云空间、智能体（每次只写一个 `agent` 动作）和 GitHub 等按设备授权的第三方工具，不调用实体机托管 CLI、探测或智能体写接口。账号级远程 MCP 与技能同级（宽屏主导航，手机「我的 → 扩展」），不依赖云节点。
- 四端自动差异同步系统时区，`profile.updated` 只触发回读；相同值不再发事件，已建定时任务保留原时区。设置不提供个人对话模型或手动时区入口。
- 物理节点独立登录。Codex、Agy、Claude Code、Gemini CLI 只运行本机托管版本，其他适配器按设备配置和探测启用。设备零引擎也可上线；客户端不得合成引擎、代理推理或注入供应商密钥。[实体设备执行](node-runner/README.md#本机原生执行)按系统账号权限原地修改，缺省从用户家目录启动。停止不回滚；文件外发单独授权，受限对话与云端容器保持隔离。
- Core 通过 `policyMatrix` 下发 `allowed_tools`，回调复核同一策略。实时审批只对原请求有效，`full_auto` 不绕过业务确认。派派禁止通过 `set_device_defaults` 覆盖执行配置。
