# 派派协作开发规范

- 用户可见的软件名统一为派派协作（PaiCo），业务文案和提示词直接使用定稿品牌名，AI 协作角色统一称派派（Pai / Pais），设备执行引擎（Agent / Worker）及人类用户、账号、管理员称谓不变。开源仓库为 `antu58/paico`，Go 模块为 `github.com/antu58/paico`。容器与服务名、数据库表及字段、API 路由保留既有标识。
- 工程包名为 `@paico/web`、`@paico/desktop`、`paico-bot-runtime`。macOS 输出 `apps/desktop/dist-app/派派协作.app`，保留已有 `userData`、Keychain 服务名、会话分区和 IPC 通道。
- iOS 工程 `apps/mobile/ios/PaiCo.xcodeproj`，Scheme 与主模块 `PaiCo`，测试目标 `PaiCoTests`、`PaiCoUITests`。Android 工程 `PaiCo`，`namespace=com.paico.mobile`，源码位于 `apps/mobile/android/app/src/{main,test,androidTest}/java/com/paico/mobile/`。
- Apple 全端 Bundle ID 默认 `com.paico.app`（iOS 单测 `.tests`、UI 测试 `.uitests`），Android 默认 `applicationId=com.paico.app`（隔离 UI 测试 `.uitest`、Instrumentation `.test`），FileProvider 使用 `${applicationId}.attachments`。iOS/iPadOS 通过 TestFlight/App Store 分发；macOS 通过 Developer ID 签名和公证分发，保留本机节点执行能力，不启用 App Sandbox。逻辑推送 `app_id="skiff"`、OIDC `/skiff/callback`、`skiff://` 深链不改；正式切新包推送在 `/operations/#push-panel` 安排切换窗口。
- 以 `skiff.config.example.json` 为模板，网关、安装标识与部署地址只在忽略的 `skiff.local.json` 或构建参数中覆盖。iOS 用可选 `apps/mobile/ios/Config/Local.xcconfig`，额外反代用 `deploy/dev/nginx.extra.conf`。不得提交私有域名、内网地址、签名身份、Team 或凭据。

## UI 极简与文案红线（搭配 skiff-design）

- 开发或评审 UI／UE 前先读根目录 [DESIGN.md](DESIGN.md)，复用各端 Design Tokens。界面只展示用户需要的状态、数据和操作。
- 禁止将后台实现规则、路由优先级、权限限制或数据级联细节作为常驻灰色说明；禁止「即将支持 / Coming soon」空区块和开发者内部状态枚举的堆叠。
- 危险操作的后果只在二次确认弹窗中说明，主页面保留精准入口。Web/Electron 改动必须用真实 Chrome 截图，原生 iOS/Android 改动必须用模拟器或真机截图，检查深浅主题、不同视口、浮层边界和上述噪音。

## 实时同步红线

- 禁止前端 `setInterval` 定时轮询工作台、节点、文件、会话等业务列表。所有跨端实时更新统一由独立 `skiff-notification` SSE 长连接事件驱动；连接就绪、恢复前台或事件触发时按需补同步。

## 任务与动态

- `items` 是任务（Task）的权威表。`project_id` 可空；关联、改挂、解除项目或重开任务都保留全局永久编号（如 `T-001`）。同一会话可并行推进多条任务。
- 任务写工具仅限主人直发与合法主人来源的受控轮次；派派只更新自己的任务。定向来信优先使用 `target_task_id`，外部来源不得提升授权。单次设备执行或协作完成不得自动结束父任务，主人结项不隐式停止设备进程。
- 主人决策、跨派派协作与设备执行按 `task_id + activity_id` 绑定。客户端读取 `tasks[].activities` 和会话的权威 `needs_you`，按原卡提交决定。项目 `active_tasks` 只投影活跃 Worker。

## 云空间与外部 CLI

- `skiff-server` 统一核算派派和 Worker 占用、协调短写租约并发布 `cloud_storage.updated`。`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。
- 对话和执行分别选用已安装且就绪的 `codex`、`claude`、`gemini`、`agy`、`zcode`、`copilot`、`cursor`、`kimi`。保留个人受控登录和平台统一模式；设备零引擎也可上线，客户端不得合成引擎、代理推理或注入供应商密钥。
- Core 通过 `policyMatrix` 下发 `allowed_tools`，回调复核同一策略。Codex 实时审批只对原请求有效，`full_auto` 不绕过业务确认。云电脑禁止通过 `set_device_defaults` 覆盖执行配置。
