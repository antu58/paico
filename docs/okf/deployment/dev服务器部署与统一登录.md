---
type: Deployment
title: "dev 服务器部署与统一登录"
description: "独立 skiff-dev Compose、公开源站与可选站点隔离、HTTPS 网关路由和统一登录。"
tags: [部署, SSO, OIDC, Docker, dev]
status: draft
sources:
  - id: dev
    resource: "https://github.com/antu58/skiff/tree/main/deploy/dev"
    title: "dev Compose 和部署脚本"
  - id: web
    resource: "https://github.com/antu58/skiff/tree/main/apps/web"
    title: "Web 单点登录及构建配置"
  - id: desktop
    resource: "https://github.com/antu58/skiff/tree/main/apps/desktop"
    title: "Electron 内置网关与系统代理"
  - id: mobile
    resource: "https://github.com/antu58/skiff/tree/main/apps/mobile"
    title: "iOS 与 Android 客户端源码"
  - id: avatars
    resource: "本仓库 deploy/dev/web.Dockerfile、server/Dockerfile、packages/flat-avatars/verify-assets.mjs、server/avatar_files.go"
    title: "头像资产构建、完整性校验与启动初始化"
  - id: collaboration-upgrade
    resource: "本仓库 deploy/dev/ops/arch-hardening-p0-p1.psql、deploy/dev/ops/arch-hardening-p0-p1.sql、deploy/dev/ops/collaboration-expect-reply.sql、server/migrations/001_initial.sql"
    title: "协作回执、会话恢复和记忆请求的单基线升级"
  - id: beta-smoke
    resource: "本仓库 scripts/beta-lifeline-smoke.mjs、scripts/beta-lifeline-smoke.test.mjs、scripts/README.md"
    title: "正式网关核心链路定向验收"
  - id: push-cutover
    resource: "本仓库 deploy/dev/README.md、apps/mobile/ios/Skiff.xcodeproj/project.pbxproj、apps/mobile/android/app/build.gradle.kts"
    title: "新包推送配置与切换窗口"
generated:
  by: "pi/gpt-6.3-astra"
  at: "2026-12-12T15:33:00Z"
---

# 部署形态与路由

开源默认使用[云端模型与受控登录](../services/云端模型与受控登录.md)。Runtime 与云节点分别以读写、只读方式挂载 `user-cli-homes` 到 `/data/user-cli-homes`（UID 1000、0700），两边保持一致的受控 CLI 版本。单独备份和保护该卷，禁止作为共享工作区或日志导出。存量数据库按 [Core 升级说明](../../../server/README.md#云端模型与受控登录)停写并执行 `deploy/dev/ops/user-cli-auth.psql`。[^dev]

独立 Compose 项目 `skiff-dev` 面向 `linux/amd64`。示例入口为 [https://paico.example.com/skiff/](https://paico.example.com/skiff/)。`render.py` 和 `register_user.py` 优先读取 `SKIFF_PUBLIC_ORIGIN`，其次读取仓库根目录 `skiff.local.json` 的 `deploy_public_origin`。使用自己的 HTTPS 源站与匹配的 TLS 证书，已有部署不自动更换 issuer。[^dev]

边缘 Nginx 监听 443 与 8443。NAT 转发保留原始 Host，公开端口不匹配时以 302 跳转至配置的源站，根路径进入 `/skiff/`。站内重定向使用相对路径（`absolute_redirect off; port_in_redirect off;`），日志记录监听端口、Host 和无查询参数的 URI。[^dev]

| 派派协作域名 HTTPS 路径 | 承载服务 |
| --- | --- |
| `/skiff/`、`/skiff/callback` | `skiff-web`（派派协作工作台静态站点与 SPA 回退） |
| `/skiff/download`、`/skiff/download/` | `skiff-web`（[公开下载页](../services/公开下载页.md)，独立 HTML，免登录） |
| `/release/v1/public/*` | `release-gateway` → `release-service`（匿名版本检查与制品下载） |
| `/login/`、`/account/`、`/skiff/operations/` | `identity-login`、`identity-account`（复用 `network-base` 统一登录、账号中心与派派协作定制运维控制台：在 `/skiff/operations/` 左侧注入「派派协作」分组含「模型配置」「推荐技能」「云端智能体」3 个 Fluent UI 页面，公共 `network-base` 源码零修改） |
| `/oauth2`、`/.well-known`、`/admin`、`/identity-api`（去前缀）、`/api/me/personal-access-tokens` | `gateway` → `identity-provider`（`v0.3.22`） |
| `/api/v1/admin/llm`、`/api/v1/llm/v1/*` | `gateway` → `skiff-resource`（托管模型运维配置、模型列表与兼容转发；管理员接口实时核验 Identity `is_admin=true`） |
| `/api/v1/admin` | `gateway`（系统路由透传管理员 Bearer 令牌）→ `skiff-server`（推荐技能、云端模型模式及对话、执行预设，实时核验 Identity `is_admin=true` 及 `admin:read`/`admin:write`，普通用户严格 `403`） |
| `/push/v1/devices/*` | Gateway（派派协作资源 Bearer + `skiff.access`，剥离 `/push`）→ `push-service` |
| `/push/v1/admin/*` | Gateway（Identity account Bearer）→ Core 管理员代理 → `push-service` |
| `/api/v1/webhooks/inbound/` | `gateway`（免 OAuth 直通）→ `skiff-server`（由派派 Webhook 入站签名与限流独立鉴权） |
| `/api/me`、`/api/v1`、`/ws`、`/notifications`、`/__gateway` | `gateway` → `skiff-server`、`skiff-notification`（配套 `file-service`、`skiff-bot-runtime`、`skiff-cloud-node` 与 `skiff-resource`） |

运维静态产物放在 `skiff/operations/`，边缘优先转发此子路径至 Identity 静态服务，缺失 JS 返回 404；`IDENTITY_ADDITIONAL_ACCOUNT_FRONTEND_URLS` 登记同一公开 URL。旧 `/operations` 与 `/operations/` 子路径以相对 308 跳转，保留子路径、查询参数与公网端口。[^dev]

默认仅提供派派协作站点，未知 Host 返回 404。运维可通过忽略的 `deploy/dev/nginx.extra.conf` 注入独立的 `server` 块；[离线测试](../../../deploy/operations-overlay/verify-nginx.py)验证主站、额外域名及两者的路由隔离。[^dev]

Core 和派派对话面共享专用 bot-workspaces 卷。skiff-cloud-node 独占 worker-workspaces，通过用户节点连接接单，使用短期燃料直接访问 skiff-resource。资源服务合并两端真实文件报告和 Core 的附件、技能元数据。分机时配置 Core 与资源服务的私网地址、共享宿主凭据，并在节点所在机器挂载 Worker 卷。[^dev]

所有业务容器运行在独立隔离网络并配置内存上限，TLS 私钥、发码凭据、运行时密钥与模型密钥统一存放在服务器 `~/services/skiff/secrets/`（权限 `0600`）。`skiff-bot-runtime` 基于 Debian glibc（`node:24-bookworm-slim`）构建，持久化挂载 `~/services/skiff/cloud-agents:/data/cloud-agents`（`bin/` 存放外部 CLI、`home/` 存放持久登录态，重建容器不丢登录），与 `skiff-cloud-node` 共用从私密 `pi-llm.env` 生成的 `pi-proxy.env`，配置可选代理环境变量（支持 8 项标准代理变量白名单透传，两个 `NO_PROXY` 均包含四个内部服务及回环地址，日志与探针结果自动脱敏）。Core 通过 `BOT_RUNTIME_URL`（默认 `http://skiff-bot-runtime:8090`）及 `BOT_RUNTIME_SECRET` 调用运行时。部署时保留已配置密钥。云节点仅在共享宿主模式启用回环健康检查：Core 鉴权与用户清单刷新成功才返回 200，失败或超时返回 503。[^dev]独立云资源服务 `skiff-resource` 读取托管模型种子与密钥并执行用户资源策略，Core 通过内部鉴权接口申请短期凭证；`generated/` 存放公开路由契约、Gateway 配置（22 MiB 请求上限）与附件 workload 注册文件。首次启用附件时需幂等注册独立 workload，增量刷新不改动密钥目录，操作见部署 README。

# 离线推送

network-base `227d669` 的 push-platform 在隔离 `push` 库运行。Compose 依次完成 DB 角色与库、平台迁移、skiff 应用初始化；持久密钥 `PUSH_MASTER_KEY` 与独立库需共同备份。通知服务持 `PUSH_SKIFF_SERVICE_TOKEN`（应用范围仅 skiff），通过私网 Go SDK 分发。受信任 Gateway 与 Core 管理代理分别固定为 `172.31.57.10/32`、`172.31.57.12/32`。运维台使用同域 `WEB_PUSH_ORIGIN=<origin>/push`，由 Gateway 验证 Identity account 凭据并经 Core 管理员校验，写入需 `admin:write`；设备接口使用派派协作资源令牌。[^dev]

管理员进入 `/skiff/operations/#push-panel`，选择 skiff 官方通道 APNs，填 Bundle ID、Team ID、Key ID、完整 `.p8` 私钥与签名环境后启用，平台加密保存凭据。四端客户端集成使用本地 SDK；Apple 签名真机自动登记 APNs Token，Android 真机需打包对应官方厂商 SDK/适配器并配置厂商凭据。Web/Electron 使用在线通知及活跃心跳。推送库不影响业务库迁移；SSE 分发规则见 [工作台事件广播与通知服务](../services/工作台事件广播与通知服务.md)。[^dev]

正式切换新包推送时，在同一面板将 APNs Bundle ID 和 Android 厂商包名改为实际签名包的标识（开源默认均为 `com.paico.app`），并使用对应凭据。单 channel 单 topic，新旧包无法在同一通道分别使用各自的 topic，应安排客户端发布、通道配置和新包设备登记的切换窗口。逻辑应用 `app_id="skiff"`、OIDC `/skiff/callback`、`skiff://` 深链不变。[^push-cutover]

# 统一单点登录与准入

- **服务端开户准入**：`IDENTITY_AUTO_REGISTRATION_ENABLED=false`，管理员在 `/skiff/operations/` 运维控制台或通过 `deploy/dev/register_user.py` 预开通账号，登录验证码复用真实邮件/短信发码通道。[^dev]
- **Web 静默单点登录（SSO）、邮箱验证码登录与内嵌账号中心**：派派协作网页以 `VITE_BASE_PATH=/skiff/` 构建，启动时若本地无有效会话且未在本页主动退出，自动发起一次带 PKCE S256 与 `prompt=none` 的 `/oauth2/authorize` 静默探测（含防重入保护，Service Worker 放行 `/callback`）：浏览器已有认证网关 SSO 会话（如已登录 `/skiff/operations/`）时经 `/skiff/callback` 直接换票无缝进入工作台；无 SSO 会话时静默清理回调地址并展示站内邮箱与验证码登录表单。站内登录通过同源网关 `/oauth2/authorize`（`prompt=login`）取得 OIDC PKCE 挑战，调用 `/login/codes` 发码、`POST /login`（携带凭据 Cookie 同步建立网关 SSO 会话）校验，再经 `/oauth2/token` 兑换资源绑定 Bearer 令牌。公开客户端 `skiff-client` 与 `skiff-local-cli` 开启 `allow_account_center_self_service: true`、允许 `account:read` / `account:write` 并配置 `session_idle_timeout_seconds=2592000`（独立 30 天闲置滚动续期）。业务刷新与账号中心专用 Bearer 兑换（`resource=<origin>/api/me`）共用同一串行刷新队列与最新 `refresh_token`，全端通过 `/identity-api/...` 在应用内完成 30 天免登自服务账号管理，不跳转外部网页。[^web]
- **浏览器统一 SSO 活跃续期**：Web 恢复登录态、切回可见前台与成功刷新 OAuth2 token 时非阻塞调用同源 `POST /oauth2/browser-session`，携带 Cookie，由 Gateway 将 `/oauth2` 原路径交给 Identity，延续独立 12 小时浏览器会话；同页并发共用请求、仅 `protocol_version=1` 且 `active=true` 作为成功并节流至少 5 分钟，10 秒超时。隐藏页、Electron 与 Preview 跳过；401 或网络失败不清除派派协作的 OAuth2 登录态。Web 管理员在账号中心凭 Identity 个人资料标记打开运维入口；PWA 不缓存运维路径。[^dev][^web]
- **桌面端与移动端直连**：Electron、iOS 与 Android 使用构建时配置的网关，默认 `https://paico.example.com`（`skiff-client`）并使用系统代理。Web 通过同源网关访问。登录页右上角仅提供语言切换；语言与主题默认跟随系统。[^web][^desktop][^mobile]

# 部署与巡检入口

Web 与 Core Docker 构建以仓库根目录为 context：Web 将 `apps/web/`、`packages/flat-avatars/` 与 `packages/soft-avatars/` 保持相对目录结构，产物包含 `/skiff/flat-avatars/` 和保留的 `/skiff/soft-avatars/`；Core 使用 `server/Dockerfile` 复制 `server/` 与 `packages/`，编译时嵌入普通 24 张及艾拉专属共 25 张扁平 PNG 与规范 ID 映射。构建前运行 `node packages/flat-avatars/verify-assets.mjs` 校验服务端和移动端资产与权威源一致。头像初始化及旧派派引用回填在服务启动时幂等完成，艾拉专属默认头像一次性升级且保留其他合法已选头像，数据库基线保持不变。[^avatars]

仅更新派派协作公开客户端策略时，`python3 deploy/dev/render.py --public-clients` 输出公开注册 JSON；使用临时只读挂载运行 `identity-bootstrap up`（`--no-deps`，禁用 confidential-client 与初始管理员 bootstrap），无需重启 Identity 或改写密钥文件。既有登录按原授权期限，新登录才应用新策略。[^dev]

数据库严守 `server/migrations/001_initial.sql` 唯一终态基线，当前 SHA-256 为 `d54719aeb5f4748e83f122083c2365a69ff8bbfea8175759ee0dd5dc56d9555a`。来源 `57913caceff3` 用 `psql -X -f deploy/dev/ops/arch-hardening-p0-p1.psql` 校验原基线、执行幂等 DDL 并同时更新迁移记录。来源 `0c5f87e847d5f9d843f65ffd86e01603e86ecc0ae244ee80a2719817588e981e` 执行 `deploy/dev/ops/collaboration-expect-reply.sql`，补齐回执开关和会话投影，既有协作保持回执行为。[^collaboration-upgrade]来源 `3b8620c59cfabde0c7415995888271e505b0d7a356d9e759bbe55c4186799659` 执行 `deploy/dev/ops/session-intent-receipts.sql`，原子补齐 Pi 开放记录和发送意图回执，保留现有托管开关及历史消息。来源 `34c40c3db79472b8bb7cfdb14f4a445fd4436cb47d71d9210573349a2235fb79` 执行 `deploy/dev/ops/event-platform-outbox-inbox.sql`，保留待派事实与去重键；更早来源须逐级升级。dev 与 local 共用[业务事实投递](../services/业务事实投递.md)清单，新增内部 Broker 与一次性 eventctl 初始化，业务消费者在 Core 内运行。来源 `412970305b113278f8f71f29f69dd88fdffa87a79ab59e12e000450f9ea02870` 的已有库应通过 `deploy/dev/ops/workspace-control-soul-sync.sql` 原子升级设备备注、协作根源与档案游标。来源 `971d8e5be070c5a9f0fb3a01df9ef0e79f7272267ae0489ce7a3f690cc1b2602` 使用 `deploy/dev/ops/project-tasks-activities.sql` 升级项目 Task/Activity 模型。来源 `5ecd78beaf0cd12f5638491e497a61368fa238e86627a6a25cb8fb2bcf228e8f` 使用 `deploy/dev/ops/user-profile-avatar.sql` 升级个人资料与头像清理、SSE 投影。来源 `6534e953e0c8f795031e1aef0b021ed543c952074a9b13b9665d2128ff80ff7e` 使用 `deploy/dev/ops/event-subscriptions-and-session-titles.sql` 新增事件订阅、持久设备加入标记、会话标题保护和普通内置技能挂载；存量节点回填加入标记、既有艾拉补齐默认桌面订阅。来源 `98194561293f48796cf648da65c64ec1a209a6df1fbb455138335c1a551a696d` 执行 `deploy/dev/ops/worker-event-stream-cleanup.sql`，迁入待派设备事件并为在途 Worker 补建监听，保留旧回执和历史消息。既有 `dev` 业务库需要结构升级时，遵循「停止业务写入 → 备份 → 以数据库所有者原子执行 `deploy/dev/ops/` 下对应幂等升级 SQL → 构建并经 `skiff-migrate` 校验基线哈希 → 执行 `render.py --contract` 刷新网关契约 → 滚动拉起全栈」标准流程，保留原数据卷与运行密钥。升级 SQL 的校验和链及分卷脚本见 [deploy/dev/README.md](../../../deploy/dev/README.md#单基线数据库与升级索引)，按现有校验和选取后续脚本。[^dev]

用户头像工作负载由完整 `render.py` 注册配置生成（私有文件 workload 与独立只读目录 workload），已有库按 [部署手册](../../../deploy/dev/README.md#单基线数据库与升级索引) 执行幂等 bootstrap，保留文件服务及 Identity 的既有账号权限。[^dev]

公测定向冒烟按 [scripts/README.md](../../../scripts/README.md) 使用隔离账号与专用执行设备，验证真实记忆、任务及动态生命周期和 SSE 补同步。[^beta-smoke]

完整部署命令、镜像导入与开户方式见 [deploy/dev/README.md](../../../deploy/dev/README.md)。日常巡检核对 `skiff-dev` 容器健康、公开端口纠偏、相对跳转和多站点隔离、`/__gateway/readyz`、`/login/`、`/account/`、`/skiff/operations/`（含「消息推送」及派派协作「模型配置」「推荐技能」「云端智能体」三页及 6 项初始化种子技能）、`/skiff/` 与 `/skiff/callback` 静默 SSO、25 张受保护 PNG 头像初始化与派派规范 ID 回填及平台默认对话引擎、托管默认模型与 5 GiB 配额生效状态。

[^collaboration-upgrade]: `deploy/dev/ops/arch-hardening-p0-p1.psql`、`deploy/dev/ops/arch-hardening-p0-p1.sql`、`deploy/dev/ops/collaboration-expect-reply.sql` 与 `server/migrations/001_initial.sql`。
[^dev]: `deploy/dev/public_config.py`、`deploy/dev/render.py`、`deploy/dev/nginx.conf.tmpl`、`deploy/dev/ops/user-profile-avatar.sql`、`deploy/user_avatar_env.py`、`deploy/dev/ops/project-tasks-activities.sql`、`deploy/dev/ops/chat-queue-interrupt.sql`、`deploy/dev/docker-compose.yml`、`deploy/dev/render.py`、`deploy/dev/nginx.conf.tmpl`、`deploy/dev/up.sh`、`deploy/dev/identity-web.Dockerfile`、`deploy/operations-overlay/`、`deploy/dev/register_user.py`。
[^web]: `apps/web/src/api/auth.ts`、`apps/web/src/api/remote.ts`、`apps/web/src/components/WorkspaceDialogs.tsx`、`apps/web/src/components/AccountCenter.tsx`、`apps/web/public/sw.js`、`apps/web/vite.config.ts`。
[^desktop]: `apps/desktop/src/main.ts`、`apps/desktop/src/server-settings.ts`。
[^mobile]: `apps/mobile/ios/`、`apps/mobile/android/`。
[^avatars]: `deploy/dev/web.Dockerfile`、`server/Dockerfile`、`apps/web/vite.config.ts`、`packages/flat-avatars/verify-assets.mjs`、`server/avatar_files.go`。

[^beta-smoke]: [正式接口冒烟脚本](../../../scripts/README.md)及 `scripts/beta-lifeline-smoke.mjs`。
[^push-cutover]: [dev 消息推送配置](../../../deploy/dev/README.md#消息推送配置)，iOS 工程与 Android Gradle 应用标识配置。
