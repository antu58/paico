---
type: Deployment
title: "dev 服务器部署与统一登录"
description: "skiff-dev Compose、云电脑宿主安全边界、HTTPS 网关路由和统一登录。"
tags: [部署, SSO, OIDC, Docker, dev]
status: draft
sources:
  - id: probe
    resource: "本仓库 platform/Identity/internal/app/admin_session.go、platform/Identity/internal/app/server.go、deploy/dev/nginx.conf.tmpl、deploy/dev/docker-compose.yml"
    title: "内部管理员会话探测与边缘路由"
  - id: dev
    resource: "https://github.com/antu58/paico/tree/main/deploy/dev"
    title: "dev Compose 和部署脚本"
  - id: web
    resource: "https://github.com/antu58/paico/tree/main/apps/web"
    title: "Web 单点登录及构建配置"
  - id: desktop
    resource: "https://github.com/antu58/paico/tree/main/apps/desktop"
    title: "Electron 内置网关与系统代理"
  - id: mobile
    resource: "https://github.com/antu58/paico/tree/main/apps/mobile"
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
  - id: uploads
    resource: "本仓库 deploy/dev/ops/symmetric-file-uploads.psql、deploy/dev/ops/task-codes-and-planned.psql、deploy/dev/ops/more-cli-agents.psql、server/migrations/001_initial.sql、deploy/dev/docker-compose.yml、node-runner/shared_host.go"
    title: "上传偏好迁移和云节点内部访问"
generated:
  by: "pi/gpt-6.3-astra"
  at: "2026-12-13T09:50:25Z"
---

# 部署形态与路由

开源默认使用[云端模型与受控登录](../services/云端模型与受控登录.md)。Runtime 与云节点分别以读写、只读方式挂载 `user-cli-homes` 到 `/data/user-cli-homes`（UID 1000、0700），两边保持一致的受控 CLI 版本。单独备份和保护该卷，禁止作为共享工作区或日志导出。存量数据库按 [Core 升级说明](../../../server/README.md#云端模型与受控登录)停写并执行 `deploy/dev/ops/user-cli-auth.psql`。[^dev]

独立 Compose 项目 `skiff-dev` 面向 `linux/amd64`。示例入口为 [https://paico.example.com/](https://paico.example.com/)。`render.py` 和 `register_user.py` 优先读取 `SKIFF_PUBLIC_ORIGIN`，其次读取仓库根目录 `skiff.local.json` 的 `deploy_public_origin`。使用自己的 HTTPS 源站与匹配的 TLS 证书，已有部署不自动更换 issuer。[^dev]

边缘 Nginx 监听 443 与 8443。NAT 转发保留原始 Host，公开端口不匹配时一般以 302 跳转至配置的源站，运维路径先鉴权。站内重定向使用相对路径（`absolute_redirect off; port_in_redirect off;`），日志记录监听端口、Host 和无查询参数的 URI。[^dev]

| 派派协作域名 HTTPS 路径 | 承载服务 |
| --- | --- |
| `/`、`/callback`、`/skiff/callback` | `skiff-web`（工作台和 OIDC 回调；旧书签 `/skiff`、`/skiff/` 以 308 跳到 `/`） |
| `/login/`、`/account/`、`/operations/` | `skiff-web`（邮箱验证码登录、内嵌账号中心、管理员专属运维台：用户管理、云存储、云端智能体、推荐技能、消息推送） |
| `POST /login`、`/login/codes` | `gateway` → `identity-provider` |
| `/oauth2`、`/.well-known`、`/admin`、`/identity-api/api`、`/identity-api/oauth2`（去掉 `/identity-api`）、`/api/me/personal-access-tokens` | `gateway` → `identity-provider` |
| `/api/v1/admin` | `gateway`（系统路由透传管理员 Bearer 令牌）→ `skiff-server`（云空间、推荐技能、云端模型模式及对话、执行预设，实时核验 Identity `is_admin=true` 及 `admin:read`/`admin:write`，普通用户严格 `403`） |
| `/push/v1/devices/*` | Gateway（派派协作资源 Bearer + `skiff.access`，剥离 `/push`）→ `push-service` |
| `/push/v1/admin/*` | Gateway（Identity account Bearer）→ Core 管理员代理 → `push-service` |
| `/api/v1/webhooks/inbound/` | `gateway`（免 OAuth 直通）→ `skiff-server`（由派派 Webhook 入站签名与限流独立鉴权） |
| `/api/me`、`/api/v1`、`/ws`、`/notifications`、`/__gateway` | `gateway` → `skiff-server`、`skiff-notification`（配套 `file-service`、`skiff-bot-runtime`、`skiff-cloud-node`） |

边缘 Nginx 对 `/operations`、`/skiff/operations` 及其子路径先执行 `auth_request /_internal/ops-auth`，通过 Compose 后端网络访问 `identity-provider:18082`。`IDENTITY_INTERNAL_ADDR=:18082` 不映射到宿主机，不注册 Gateway 路由；发行方监听 `:18081` 不挂载探测接口。私网 `GET` / `HEAD /internal/admin-session` 只读校验 SSO、浏览器会话及当前账号，启用的管理员返回 204；无效会话 401、普通或禁用账号 403 均由边缘层映射成无跳转的 HTTP 404。存储错误由探测端返回 503，边缘不放行。`IDENTITY_ADDITIONAL_ACCOUNT_FRONTEND_URLS` 登记 `/operations/` 的完整 URL。[^dev][^probe]

`/account/` 跳转到工作台并打开账号中心。管理员先在工作台登录，再从账号中心进入管理后台；运维台使用独立的 OIDC 授权码 + PKCE 和 `prompt=none` 静默复用 SSO，授权失败显示中性 404，凭据仅在页面内存中使用；管理接口逐请求校验权限。默认仅提供派派协作站点，未知 Host 返回 404。运维可通过忽略的 `deploy/dev/nginx.extra.conf` 注入独立的 `server` 块；[离线测试](../../../deploy/dev/verify-nginx.py)验证主站、额外域名及两者的路由隔离。[^dev]

Core 与派派运行时共享 `bot-workspaces`。云电脑编排器独占 `worker-workspaces` 的完整视图，按用户向 Core 上报绝对占用。运行时和节点共用外部 CLI 安装目录，个人登录按用户与引擎隔离。私密材料由部署机保管，密钥文件权限为 `0600`。[^dev]

部署脚本预构建用户基础镜像。只有 `skiff-cloud-node` 需要 Docker Socket，Linux 按 Socket 的 GID 设置 `SKIFF_DOCKER_SOCKET_GID`。该权限等同宿主管理权，禁止将 Socket 或完整登录源卷转挂给账号容器。`user-tool-homes` 工具卷由 Runtime 读写、编排器只读；[第三方工具](../services/设备节点与Agent执行器.md#第三方工具登录)只读挂载本用户子目录。Worker 卷及可选 `SKIFF_CLOUD_USER_CONTAINER_HOST_ROOT` 换算与[本机部署](本机后端MVP部署与验收.md#云电脑卷映射)一致；dev 用 `SKIFF_CLOUD_USER_CONTAINER_HOST_AGENTS` 指定宿主外部 CLI 根，只将 `bin` 子目录只读挂给[用户容器](../services/设备节点与Agent执行器.md#云电脑独立容器)。[^dev]

`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。[^dev]

# 离线推送

内置 `platform/push-platform` 在隔离 `push` 库运行。Compose 依次完成 DB 角色与库、平台迁移、skiff 应用初始化；持久密钥 `PUSH_MASTER_KEY` 与独立库需共同备份。通知服务持 `PUSH_SKIFF_SERVICE_TOKEN`（应用范围仅 skiff），通过私网 Go SDK 分发。受信任 Gateway 与 Core 管理代理分别固定为 `172.31.57.10/32`、`172.31.57.12/32`。运维台使用同域 `/push/v1/admin/`，由 Gateway 验证 Identity account 凭据并经 Core 管理员校验，写入需 `admin:write`；设备接口使用派派协作资源令牌。[^dev]

管理员进入 `/operations/#push-panel`，选择 skiff 官方通道 APNs，填 Bundle ID、Team ID、Key ID、完整 `.p8` 私钥与签名环境后启用，平台加密保存凭据。四端客户端集成使用本地 SDK；Apple 签名真机自动登记 APNs Token，Android 真机需打包对应官方厂商 SDK/适配器并配置厂商凭据。Web/Electron 使用在线通知及活跃心跳。推送库不影响业务库迁移；SSE 分发规则见 [工作台事件广播与通知服务](../services/工作台事件广播与通知服务.md)。[^dev]

正式切换新包推送时，在同一面板将 APNs Bundle ID 和 Android 厂商包名改为实际签名包的标识（开源默认均为 `com.paico.app`），并使用对应凭据。单 channel 单 topic，新旧包无法在同一通道分别使用各自的 topic，应安排客户端发布、通道配置和新包设备登记的切换窗口。逻辑应用 `app_id="skiff"`、原生端 OIDC `/skiff/callback`、`skiff://` 深链不变。[^push-cutover]

# 统一单点登录与准入

- **服务端开户准入**：`IDENTITY_AUTO_REGISTRATION_ENABLED=false`，管理员在 `/operations/` 运维控制台或通过 `deploy/dev/register_user.py` 预开通账号，登录验证码复用真实邮件/短信发码通道。[^dev]
- **Web 静默单点登录（SSO）、邮箱验证码登录与内嵌账号中心**：派派协作网页以 `VITE_BASE_PATH=/` 构建，启动时若本地无有效会话且未在本页主动退出，自动发起一次带 PKCE S256 与 `prompt=none` 的 `/oauth2/authorize` 静默探测（含防重入保护，Service Worker 放行 `/callback`）：浏览器已有认证网关 SSO 会话时经 `/callback` 直接换票无缝进入工作台；无 SSO 会话时静默清理回调地址并展示站内邮箱与验证码登录表单。站内登录通过同源网关 `/oauth2/authorize`（`prompt=login`）取得 OIDC PKCE 挑战，调用 `/login/codes` 发码、`POST /login`（携带凭据 Cookie 同步建立网关 SSO 会话）校验，再经 `/oauth2/token` 兑换资源绑定 Bearer 令牌。公开客户端 `skiff-client` 与 `skiff-local-cli` 开启 `allow_account_center_self_service: true`、允许 `account:read` / `account:write` 并配置 `session_idle_timeout_seconds=2592000`（独立 30 天闲置滚动续期）。业务刷新与账号中心专用 Bearer 兑换（`resource=<origin>/api/me`）共用同一串行刷新队列与最新 `refresh_token`，全端通过 `/identity-api/...` 在应用内完成 30 天免登自服务账号管理，不跳转外部网页。[^web]
- **浏览器统一 SSO 活跃续期**：Web 恢复登录态、切回可见前台与成功刷新 OAuth2 token 时非阻塞调用同源 `POST /oauth2/browser-session`，携带 Cookie，由 Gateway 将 `/oauth2` 原路径交给 Identity，延续独立 12 小时浏览器会话；同页并发共用请求、仅 `protocol_version=1` 且 `active=true` 作为成功并节流至少 5 分钟，10 秒超时。隐藏页、Electron 与 Preview 跳过；明确返回 401 时清除当前登录态，网络失败不清除。Web 管理员在账号中心凭 Identity 个人资料标记打开运维入口；PWA 不缓存运维路径。[^dev][^web]
- **桌面端与移动端直连**：Electron、iOS 与 Android 使用构建时配置的网关，默认 `https://paico.example.com`（`skiff-client`）并使用系统代理。Web 通过同源网关访问。登录页右上角仅提供语言切换；语言与主题默认跟随系统。[^web][^desktop][^mobile]

# 部署与巡检入口

新库使用 `001_initial.sql`。存量库在备份并停写后依照 [部署升级索引](../../../deploy/dev/README.md#单基线数据库与升级索引)核对校验和：`symmetric-file-uploads.psql` 登记接收设备偏好，`task-codes-and-planned.psql` 为历史事项补齐永久编号并加入计划状态，`more-cli-agents.psql` 扩展八种引擎的约束并以关闭状态登记三个新开关。确认基线校验和后再切换 Core，重新生成网关合同。[^uploads]

联动更新云节点与 Core，保持 `CLOUD_NODE_SECRET` 一致，仅在内部网络开放编排器 8091。确认 [账号容器](../services/设备节点与Agent执行器.md#上传目录)可读上传路径、工作台返回接收设备、`cloud_storage.updated` 刷新 Worker 用量。[^uploads]

Web 与 Core Docker 构建以仓库根目录为 context：Web 将 `apps/web/`、`packages/flat-avatars/` 与 `packages/soft-avatars/` 保持相对目录结构，产物包含 `/flat-avatars/` 和保留的 `/soft-avatars/`；Core 使用 `server/Dockerfile` 复制 `server/` 与 `packages/`，编译时嵌入普通 24 张及艾拉专属共 25 张扁平 PNG 与规范 ID 映射。构建前运行 `node packages/flat-avatars/verify-assets.mjs` 校验服务端和移动端资产与权威源一致。头像初始化及旧派派引用回填在服务启动时幂等完成，艾拉专属默认头像一次性升级且保留其他合法已选头像，数据库基线保持不变。[^avatars]

仅更新派派协作公开客户端策略时，`python3 deploy/dev/render.py --public-clients` 输出公开注册 JSON；使用临时只读挂载运行 `identity-bootstrap up`（`--no-deps`，禁用 confidential-client 与初始管理员 bootstrap），无需重启 Identity 或改写密钥文件。既有登录按原授权期限，新登录才应用新策略。[^dev]

数据库只维护 `server/migrations/001_initial.sql` 一份终态基线。升级前备份、停写，按[校验和索引](../../../deploy/dev/README.md#单基线数据库与升级索引)逐步迁移；入口在同一事务中校验来源并登记目标版本。[^dev]

用户头像工作负载由完整 `render.py` 注册配置生成（私有文件 workload 与独立只读目录 workload），已有库按 [部署手册](../../../deploy/dev/README.md#单基线数据库与升级索引) 执行幂等 bootstrap，保留文件服务及 Identity 的既有账号权限。[^dev]

公测定向冒烟按 [scripts/README.md](../../../scripts/README.md) 使用隔离账号与专用执行设备，验证真实记忆、任务及动态生命周期和 SSE 补同步。[^beta-smoke]

完整部署命令、镜像导入与开户方式见 [deploy/dev/README.md](../../../deploy/dev/README.md)。日常巡检核对 `skiff-dev` 容器健康、公开端口纠偏、相对跳转和多站点隔离、`/__gateway/readyz`、`/login/`、`/account/`、`/operations/`（含「消息推送」及派派协作「云存储」「推荐技能」「云端智能体」三页及 7 项初始化种子技能）、`/` 与 `/callback` 静默 SSO、25 张受保护 PNG 头像初始化与派派规范 ID 回填及平台默认对话引擎、默认执行模型与 5 GiB 配额生效状态。

[^collaboration-upgrade]: `deploy/dev/ops/arch-hardening-p0-p1.psql`、`deploy/dev/ops/arch-hardening-p0-p1.sql`、`deploy/dev/ops/collaboration-expect-reply.sql` 与 `server/migrations/001_initial.sql`。
[^dev]: `deploy/dev/public_config.py`、`deploy/dev/render.py`、`deploy/dev/nginx.conf.tmpl`、`deploy/dev/ops/user-profile-avatar.sql`、`deploy/user_avatar_env.py`、`deploy/dev/ops/project-tasks-activities.sql`、`deploy/dev/ops/chat-queue-interrupt.sql`、`deploy/dev/docker-compose.yml`、`deploy/dev/render.py`、`deploy/dev/nginx.conf.tmpl`、`deploy/dev/up.sh`、`deploy/dev/web.Dockerfile`、`apps/web/src/operations/`、`deploy/dev/register_user.py`。
[^probe]: `handleAdminSession`、Nginx `auth_request` 及 Gateway 系统路由白名单。
[^web]: `apps/web/src/api/auth.ts`、`apps/web/src/api/remote.ts`、`apps/web/src/components/WorkspaceDialogs.tsx`、`apps/web/src/components/AccountCenter.tsx`、`apps/web/public/sw.js`、`apps/web/vite.config.ts`。
[^desktop]: `apps/desktop/src/main.ts`、`apps/desktop/src/server-settings.ts`。
[^mobile]: `apps/mobile/ios/`、`apps/mobile/android/`。
[^avatars]: `deploy/dev/web.Dockerfile`、`server/Dockerfile`、`apps/web/vite.config.ts`、`packages/flat-avatars/verify-assets.mjs`、`server/avatar_files.go`。

[^beta-smoke]: [正式接口冒烟脚本](../../../scripts/README.md)及 `scripts/beta-lifeline-smoke.mjs`。
[^push-cutover]: [dev 消息推送配置](../../../deploy/dev/README.md#消息推送配置)，iOS 工程与 Android Gradle 应用标识配置。
[^uploads]: `deploy/dev/ops/symmetric-file-uploads.psql`、`deploy/dev/ops/task-codes-and-planned.psql`、`deploy/dev/ops/more-cli-agents.psql`、`server/migrations/001_initial.sql`、`deploy/dev/docker-compose.yml`、`node-runner/shared_host.go`。
