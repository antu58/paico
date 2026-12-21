# 派派协作 dev 部署

示例入口：`https://paico.example.com/`，账号中心 `/account/`。独立 Compose 项目 `skiff-dev` 仅边缘 Nginx 对外监听 443、8443。请使用部署域名对应的 TLS 证书。

部署机上在仓库根目录复制 `cp -n skiff.config.example.json skiff.local.json`，设置 `deploy_public_origin`，或导出优先级更高的 `SKIFF_PUBLIC_ORIGIN`。仅填 HTTPS 源站（可带端口），不要附加路径。默认 `https://paico.example.com` 不提供实际服务。`render.py` 和 `register_user.py` 共用此值，开户也可传 `--origin`。已有部署须保持原公开地址及路径，渲染器不会静默迁移。运行 `python3 deploy/dev/render.py --public-clients` 可离线核对回调。

公网端口经 NAT 转发时以原始 Host 为准，缺少或不匹配公开端口时，首页、登录、账号、回调和协议入口跳转到配置的源站，其余路径直接返回 404。站内保持相对跳转（`absolute_redirect off; port_in_redirect off;`）。默认拒绝未知域名；需要额外站点时，由运维在忽略的 `deploy/dev/nginx.extra.conf` 中提供独立的完整 `server { ... }` 块（含独立域名、TLS 和访问控制），渲染时原样插入 `http` 作用域，缺省为空。使用 [Nginx 离线测试](../../tests/security/gateway/verify-nginx.py) 验证隔离。

## 首次准备

1. 将本仓（含 `platform/`）同步到 amd64 部署机 `~/services/skiff/source/`。默认使用内置后端源码；已有 `.env` 或环境中的 `NETWORK_BASE_DIR` 可指向兼容检出目录。登录、账号中心、工作台和运维台统一由 `skiff-web` 提供。
2. 在 `~/services/skiff/secrets/` 准备授权运维交付的以下文件；目录 0700、私密文件 0600：
   - `tls/fullchain.pem`、`tls/privkey.pem`：适用于部署域名的有效完整 TLS 链和私钥。
   - `notify-channels.env`：`EMAIL_PROVIDER`、`SMTP_HOST`、`SMTP_PORT`、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_FROM`、`SMS_ACCESS_KEY_ID`、`SMS_ACCESS_KEY_SECRET`、`SMS_SIGN_NAME`、`SMS_TEMPLATE_CODE`、`SMS_ENDPOINT`、`SMS_REGION_ID`。
3. 首次运行时通过环境变量指定实际管理员的已授权邮箱或手机号；后续重启复用原有数据库与初始化密钥。

```sh
cd ~/services/skiff/source
export IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER="admin@example.com" # 替换为有权使用的真实联系人
./deploy/dev/up.sh
```

若 dev 无法直接访问镜像仓库，可在有权访问的机器用 buildx 导出 `linux/amd64` 的镜像，再通过 SSH 将 tar 流导入 dev；使用 `IDENTITY_IMAGE`、`GATEWAY_IMAGE`、`FILE_SERVICE_IMAGE`、`PUSH_SERVICE_IMAGE` 指定已核对版本的本地镜像标签。Go 模块镜像可用 `GOPROXY` 指定。部署脚本在 dev 原生串行构建服务，生成公开 Client 注册文件和 Gateway runtime contract，不删除卷或清理任何其他项目。依赖仓库访问方式可能因网络而异。

## 云资源、对话和设备执行服务

`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。

Core 使用 `BOT_RUNTIME_URL` 和 `BOT_RUNTIME_SECRET` 访问派派运行时，使用 `CLOUD_NODE_SECRET` 校验共享节点。按[安装说明](../../runtime/bot-runtime/README.md)向运行时和云节点提供外部 CLI。管理员在 `/operations/` 添加 OAuth 或 API Key 服务提供商，设置全站默认对话和执行模型。

Google 与设备 CLI 需要出站代理时，启动前导出 `SKIFF_OUTBOUND_PROXY`，使用运行时和用户容器均可访问的地址。未设置时分别沿用 `HTTP_PROXY`、`HTTPS_PROXY`；`ALL_PROXY` 独立透传。默认绕过内部服务和回环地址；如用 `SKIFF_OUTBOUND_NO_PROXY` 覆盖，请保留 `skiff-server` 和回环地址。代理配置对任务进程可见，请勿包含凭据。

## 业务事实投递

`up.sh` 从 `platform/event-platform/tools` 只读构建 eventctl，用同一 `event-init` 镜像先 render（私有 `event-config` 卷，0600），再对健康 Broker 幂等 apply [事件清单](../events/skiff-events.json)。`event-broker` 固定 `nats:2.12.12-alpine`，存储卷 `event-data`，不发布宿主端口。例行部署不自动修改不兼容的流/订阅；调整保留期或重放前须单独审核范围。

`render.py` 首次生成、以后保留四份独立随机密码 `EVENT_ADMIN_PASSWORD`、`EVENT_SERVER_PASSWORD`、`EVENT_ROUTER_PASSWORD`、`EVENT_IDENTITY_PASSWORD`；仅初始化工具使用管理身份。Identity 只发布账号生命周期事件。Core 持有两个不同的受限连接，业务路由在进程内完成，不增加常驻路由容器或回调密钥。SSE 仍由独立通知服务处理。升级/恢复时保留数据库、Broker 卷与私密环境文件的同一备份点。

## 消息推送配置

`up.sh` 构建 `push-service` 原生镜像并通过 `push-db-init → push-migrate → push-app-init` 初始化独立 PostgreSQL `push` 库（独立 push 角色，仅该角色拥有库访问权限）；可在已有 PostgreSQL 卷上幂等执行，保留已有应用和凭据。`render.py` 在权限 0600 的 secrets/.env 自动补齐 `PUSH_DB_PASSWORD`、`PUSH_MASTER_KEY`、`PUSH_SKIFF_SERVICE_TOKEN`（服务 Token 只授权 skiff）。备份独立推送库和密钥，尤其保留 Master Key 才能解密通道凭据。业务库及基线无需迁移。

部署后登录同域 `/operations/#push-panel` → **消息推送** → APNs → 配置。选择 Production/Sandbox（须与客户端签名环境一致），填 Bundle ID、Apple Team ID、APNs Key ID 和完整 `.p8` 私钥内容，启用并保存。私钥由 push-service 加密存储；无证书时服务仍健康。需有已登记的目标设备才能测试真实送达。四端使用本地 SDK 注册、退出注销及通知深链；Web/Electron 前台活跃心跳用于抑制重复移动提醒，Android 真机需打包对应厂商 SDK 并配置凭据。

正式切换新包推送时，保持逻辑应用 `app_id="skiff"`、原生端 OIDC `/skiff/callback`、`skiff://` 深链不变。在上述面板将 APNs Bundle ID 和 Android 厂商包名切换为实际签名包的标识（开源默认值均为 `com.paico.app`）并使用对应凭据。每个 channel 仅支持一个 topic，同通道新旧包不能同时按各自 topic 送达；应协调客户端发布、通道变更与新包设备登记的切换窗口。

运维台使用同源 `/push/v1/admin/`。设备操作使用现有派派协作资源令牌直接由 Gateway 剥离 `/push` 转发至推送服务；运维管理请求用 Identity account Bearer，经 Gateway userinfo、Core 管理员鉴权和受信任单值身份上下文转发。推送服务仅信任 [Compose 固定的 Gateway 和 Core 管理代理地址](docker-compose.yml)（各自精确到 `/32`，不得扩展到整个子网），服务消息接口不公开。关闭离线分发可设置 `PUSH_SERVICE_URL=`，SSE 实时流继续工作。

## 单基线数据库

新库由 `skiff-migrate` 应用唯一基线。变更前备份并验证恢复，停止写入；比对数据库记录与 `sha256sum server/migrations/001_initial.sql`，构建配套镜像，经 `skiff-migrate` 校验基线（摘要不符立即停止，禁止手改校验和），`render.py --contract` 重新生成网关合同，再运行 `up.sh`。脚本仅在同一 Compose 项目中移除孤立容器，保留各持久卷，禁止 `down -v`。检查 Gateway、Core、资源、派派运行时、云节点及独立通知服务健康，验证云电脑上线、两类空间计量、会话原地切换及主人 `GET /api/v1/me/memory-upkeep`（全局开关、周期、冷却和压力阈值见 [Core 记忆契约](../../server/README.md#派派个人记忆)）。

云端对话审批默认 `CLOUD_CLI_APPROVAL_MODE=prompt`，`CLOUD_CLI_APPROVAL_SECONDS=150`。验证后可设为 `full_auto` 并重建 Runtime 容器；业务确认仍由主人决定。过期审批不能恢复，需重新发起。见[交互审批](../../runtime/bot-runtime/README.md#交互审批)。

需要回滚时重新停写，恢复同一备份点的数据库、工作区、镜像、密钥及合同；基线与服务版本必须配套。

启用会话附件时，`render.py --contract` 同时生成 `generated/attachment-client.json`（仅 workload 与环境变量引用）。已有部署一次性执行 Identity 幂等 bootstrap，不重启 Identity 或改写密钥文件：

```sh
docker compose -p skiff-dev -f deploy/dev/docker-compose.yml --env-file "$HOME/services/skiff/secrets/.env" run --rm --no-deps \
  -v "$HOME/services/skiff/generated/attachment-client.json:/etc/skiff/confidential-clients.json:ro" identity-bootstrap
```

独立附件 workload 使用既有服务端 `FILE_SEED_CLIENT_SECRET` 环境引用进行认证，系统头像 workload 权限不变；附件内容仅由派派协作 Bearer API 暴露。首次全量部署由正常 bootstrap 注册该客户端。

用户头像启用前运行完整 `render.py`（仅补齐缺失的独立 `USER_AVATAR_DIRECTORY_CLIENT_SECRET`）；渲染器生成 `generated/user-avatar-clients.json`，含专属文件 workload 与只读 Identity 目录 workload，文件 audience 和 scope 保持现有 `/api/files` / `file.seed`，目录仅获 `/api/directory` / `identity.directory.read`。首次部署正常 bootstrap 自动注册；已有部署在停写窗口使用以下幂等 bootstrap：

```sh
docker compose -p skiff-dev -f deploy/dev/docker-compose.yml --env-file "$HOME/services/skiff/secrets/.env" run --rm --no-deps \
  -v "$HOME/services/skiff/generated/user-avatar-clients.json:/etc/skiff/confidential-clients.json:ro" identity-bootstrap
```

不更改系统头像、附件 workload 或账号中心的注销路由。Core 通过只读目录对账清理已真正删除的 Identity 账号头像，不获账号管理权限；配合定期清理队列，故障恢复后幂等重试。验证 `GET /api/v1/me/profile` 和本人头像的读写、恢复默认及跨端 SSE/delta；客户端接入为后续阶段。

## 身份与验收

独立域名以 `/` 为工作台，`/login/` 为统一登录，`/account/` 打开 `/#account`。登录工作台后，管理员从「账号中心 → 管理后台」进入 `/operations/`。`IDENTITY_ADDITIONAL_ACCOUNT_FRONTEND_URLS` 登记对应完整 URL，管理后台通过 `prompt=none` 静默复用浏览器 SSO。

边缘 Nginx 只读挂载 [404 页面](../../apps/web/public/404.html)，与 Web 构建产物共用同一文件。浏览器缺页和未获准的后台请求都返回相同的 404 正文和 `Cache-Control: no-store`，API 客户端保留网关的错误响应。

边缘 Nginx 在任何跳转或静态响应前对 `/operations`、历史 `/skiff/operations` 及其子路径执行 `auth_request /_internal/ops-auth`，直连 `identity-provider:18082/internal/admin-session` 做只读探测。`IDENTITY_INTERNAL_ADDR=:18082` 只在 Compose 后端网络侦听，不映射到宿主机，不注册 Gateway 路由；发行方监听 `:18081` 不挂载此接口。只允许启用的管理员；访客、普通和禁用账号直接收到 HTTP 404。`POST /login`、`/login/codes` 和协议路径继续走 Gateway。

共享域名可设 `VITE_BASE_PATH=/skiff/` 构建 Web。需同步调整边缘路径与静态挂载（转发到根路径静态服务时去掉前缀）、账号跳转、Web 回调 `/skiff/callback` 和运维回调 `/skiff/operations/` 的登记，并在新前缀及兼容入口保留相同的访问检查。

Web 浏览器登录态初始化、恢复可见与成功刷新 OAuth2 令牌时，按需发起同源 `POST /oauth2/browser-session`（携带 Cookie、10 秒超时、并发合并、成功后至少间隔 5 分钟），延续 Identity 的 12 小时浏览器统一 SSO。隐藏页、Electron 与 Preview 不发此请求。浏览器续期明确返回 HTTP 401 时清除当前 OAuth2 登录态并重新登录；网络错误、超时、限流及其他非 401 响应保留登录态，下次活动重试。Web 管理员可从应用内账号中心打开运维台。

- Web 使用标准 OIDC Authorization Code + PKCE，通过站内邮箱验证码表单建立 SSO，启动时可静默复用已有 SSO。当前公开客户端闲置滚动续期为 30 天。Web 的 `skiff-client` 注册 `/callback`；`skiff-client` 和 `skiff-local-cli` 保留原生端 `/skiff/callback`、授权码/刷新/PAT grant 与 `/api/skiff` resource；登录客户端提前两分钟调用 `/oauth2/token` 的 refresh_token grant，保留滚动新令牌。
- 私有准入：管理员通过运维控制台预创建用户，或运行 `python3 deploy/dev/register_user.py --name "用户名" --email user@example.com`（通过 `--admin-identifier` 交互输入管理员验证码，或输入具备管理权限的最新账号中心访问令牌）。未知账号的验证码申请采用通用响应，不自动注册。
- 在派派协作域名核对 `/__gateway/readyz`、`/login/`、`/account/`、`/operations/`、`/`、`/callback`、`/skiff/callback`；核对未授权的后台路径及缺失的 JS 均直接返回 404，Web 活跃 SSO 续期不中断应用会话；登录后检查 27 张可选静态派派头像、既有派派规范 ID 与文件引用、SSE、外部 CLI、云空间配额。
- 使用部署域名检查 `/__gateway/readyz`；如有额外站点，确认双方路由相互隔离。所有密钥只保存在服务目录的私密路径，不进入 Git 或日志。

公测核心链路使用 [正式网关 REST/SSE 冒烟脚本](../../tests/e2e/lifeline/README.md)，按记忆或任务操控套件使用隔离测试账号与专用在线执行设备；不使用生产主人的账号或设备。
