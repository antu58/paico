# 派派协作 dev 部署

示例入口：`https://paico.example.com/skiff/`，账号中心 `/account/`。独立 Compose 项目 `skiff-dev` 仅边缘 Nginx 对外监听 443、8443。请使用部署域名对应的 TLS 证书。

部署机上在仓库根目录复制 `cp -n skiff.config.example.json skiff.local.json`，设置 `deploy_public_origin`，或导出优先级更高的 `SKIFF_PUBLIC_ORIGIN`。仅填 HTTPS 源站（可带端口），不要附加路径。默认 `https://paico.example.com` 不提供实际服务。`render.py` 和 `register_user.py` 共用此值，开户也可传 `--origin`；Compose 将解析结果传给 Identity Web 构建。已有部署须保持原公开地址及路径，渲染器不会静默迁移。运行 `python3 deploy/dev/render.py --public-clients` 可离线核对回调。

公网端口经 NAT 转发时以原始 Host 为准，缺少或不匹配公开端口时跳转到配置的源站。站内保持相对跳转（`absolute_redirect off; port_in_redirect off;`）。默认拒绝未知域名；需要额外站点时，由运维在忽略的 `deploy/dev/nginx.extra.conf` 中提供独立的完整 `server { ... }` 块（含独立域名、TLS 和访问控制），渲染时原样插入 `http` 作用域，缺省为空。使用 [Nginx 离线测试](../operations-overlay/README.md) 验证隔离。

## 首次准备

1. 在 amd64 dev 服务器的 `~/services/skiff/source/` 同步仓库源码，并在 `~/services/skiff/network-base/` 同步 network-base `fa0a456` 或兼容版本的 `web/`、`design-system/`、`push-platform/`、`release-platform/` 及支持 Manifest v1 的 `event-platform/tools/` 源码（不含 node_modules、dist 或密钥）。
2. 在 `~/services/skiff/secrets/` 准备授权运维交付的以下文件；目录 0700、私密文件 0600：
   - `tls/fullchain.pem`、`tls/privkey.pem`：适用于部署域名的有效完整 TLS 链和私钥。
   - `notify-channels.env`：`EMAIL_PROVIDER`、`SMTP_HOST`、`SMTP_PORT`、`SMTP_USERNAME`、`SMTP_PASSWORD`、`SMTP_FROM`、`SMS_ACCESS_KEY_ID`、`SMS_ACCESS_KEY_SECRET`、`SMS_SIGN_NAME`、`SMS_TEMPLATE_CODE`、`SMS_ENDPOINT`、`SMS_REGION_ID`。
3. 首次运行时通过环境变量指定实际管理员的已授权邮箱或手机号；后续重启复用原有数据库与初始化密钥。

```sh
cd ~/services/skiff/source
export IDENTITY_BOOTSTRAP_ADMIN_IDENTIFIER="admin@example.com" # 替换为有权使用的真实联系人
./deploy/dev/up.sh
```

若 dev 无法直接访问镜像仓库，可在有权访问的机器用 buildx 导出 `linux/amd64` 的镜像，再通过 SSH 将 tar 流导入 dev；使用 `IDENTITY_IMAGE`、`GATEWAY_IMAGE`、`FILE_SERVICE_IMAGE` 指定已核对版本的本地镜像标签。Go 模块镜像可用 `GOPROXY` 指定。部署脚本在 dev 原生串行构建服务，生成公开 Client 注册文件和 Gateway runtime contract，不删除卷或清理任何其他项目。依赖仓库访问方式可能因网络而异。

## 云资源、对话和设备执行服务

`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/skiff/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。

Core 使用 `BOT_RUNTIME_URL` 和 `BOT_RUNTIME_SECRET` 访问派派运行时，使用 `CLOUD_NODE_SECRET` 校验共享节点。按[安装说明](../../runtime/bot-runtime/README.md)向运行时和云节点提供外部 CLI。个人模式受控登录；平台模式需先配置可用对话与执行目标。

## 业务事实投递

`up.sh` 从 `NETWORK_BASE_DIR/event-platform/tools` 只读构建 eventctl，用同一 `event-init` 镜像先 render（私有 `event-config` 卷，0600），再对健康 Broker 幂等 apply [事件清单](../events/skiff-events.json)。`event-broker` 固定 `nats:2.12.12-alpine`，存储卷 `event-data`，不发布宿主端口。例行部署不自动修改不兼容的流/订阅；调整保留期或重放前须单独审核范围。

`render.py` 首次生成、以后保留三份独立随机密码 `EVENT_ADMIN_PASSWORD`、`EVENT_SERVER_PASSWORD`、`EVENT_ROUTER_PASSWORD`；仅初始化工具使用管理身份。Core 持有两个不同的受限连接，业务路由在进程内完成，不增加常驻路由容器或回调密钥。SSE 仍由独立通知服务处理。升级/恢复时保留数据库、Broker 卷与私密环境文件的同一备份点。

## 消息推送配置

`up.sh` 构建 `push-service` 原生镜像并通过 `push-db-init → push-migrate → push-app-init` 初始化独立 PostgreSQL `push` 库（独立 push 角色，仅该角色拥有库访问权限）；可在已有 PostgreSQL 卷上幂等执行，保留已有应用和凭据。`render.py` 在权限 0600 的 secrets/.env 自动补齐 `PUSH_DB_PASSWORD`、`PUSH_MASTER_KEY`、`PUSH_SKIFF_SERVICE_TOKEN`（服务 Token 只授权 skiff）。备份独立推送库和密钥，尤其保留 Master Key 才能解密通道凭据。业务库及基线无需迁移。

部署后登录同域 `/skiff/operations/#push-panel` → **消息推送** → 应用 skiff → 官方通道 → APNs → 配置通道。选择 Production/Sandbox（须与客户端签名环境一致），填 Bundle ID、Apple Team ID、APNs Key ID 和完整 `.p8` 私钥内容，启用并保存。私钥由 push-service 加密存储；无证书时服务仍健康。管理员可在测试与日志页查看结果，需有已登记的目标设备才能测试真实送达。四端使用本地 SDK 注册、退出注销及通知深链；Web/Electron 前台活跃心跳用于抑制重复移动提醒，Android 真机需打包对应厂商 SDK 并配置凭据。

正式切换新包推送时，保持逻辑应用 `app_id="skiff"`、OIDC `/skiff/callback`、`skiff://` 深链不变。在上述面板将 APNs Bundle ID 和 Android 厂商包名切换为实际签名包的标识（开源默认值均为 `com.paico.app`）并使用对应凭据。每个 channel 仅支持一个 topic，同通道新旧包不能同时按各自 topic 送达；应协调客户端发布、通道变更与新包设备登记的切换窗口。

`WEB_PUSH_ORIGIN=<派派协作公网 origin>/push` 构建入静态运维页面。设备操作使用现有派派协作资源令牌直接由 Gateway 剥离 `/push` 转发至推送服务；运维管理请求用 Identity account Bearer，经 Gateway userinfo、Core 管理员鉴权和受信任单值身份上下文转发。推送服务仅信任 Gateway `172.31.57.10/32` 与 Core 管理代理 `172.31.57.12/32`，服务消息接口不公开。关闭离线分发可设置 `PUSH_SERVICE_URL=`，SSE 实时流继续工作。

## 单基线数据库与升级索引

当前源码的校验基线 `server/migrations/001_initial.sql` SHA-256 为：

```text
b0afd40875393a3070fa014da9e40e5a1d52f95fdff59b41eb60b941e52a21cf
```

新库直接由 `skiff-migrate` 从唯一的 `001_initial.sql` 初始化。已有数据库在维护窗口等待在途工作结束、停止 Gateway 和全部业务写入，备份数据库、工作区卷、持久 CLI 目录及私密配置。以业务库所有者核对 `schema_migrations` 中 `001_initial.sql` 的校验和，从下表对应的来源校验和开始顺序执行后续 SQL（表内使用前 12 位定位，脚本校验完整 SHA-256）。每个脚本仅接受预期来源或本脚本目标，DDL 与基线校验和同事务提交；不手动篡改校验和，不跳级执行、不清空数据卷。

| 升级脚本（`deploy/dev/ops/`） | 来源 → 目标校验和前缀 | 内容 |
| --- | --- | --- |
| [stage1-resource.sql](ops/stage1-resource.sql) | `423cb3db2502` → `cd7dc229d961` | 历史账户资源结构 |
| [stage2-decouple.sql](ops/stage2-decouple.sql) | `cd7dc229d961` → `2fdbeb92c26d` | 派派对话与设备执行解耦、引擎标识和工作区拆分 |
| [connector-v2.sql](ops/connector-v2.sql) | `2fdbeb92c26d` → `c617084b4216` | 派派连接器归属与会话映射 |
| [chat-queue-interrupt.sql](ops/chat-queue-interrupt.sql) | `c617084b4216` → `6773319b443c` | 持久前台排队及精确打断 |
| [project-active-tasks.sql](ops/project-active-tasks.sql) | `6773319b443c` → `6e6ab33d4a8b` | 项目活动任务投影及定向路由 |
| [device-alias.sql](ops/device-alias.sql) | `6e6ab33d4a8b` → `f1eab7d15bb4` | 设备别名 |
| [session-engine-switch.sql](ops/session-engine-switch.sql) | `f1eab7d15bb4` → `8d9a919461ff` | 会话配置快照、跨引擎代数与上下文交接 |
| [bot-personal-memory.sql](ops/bot-personal-memory.sql) | `8d9a919461ff` → `412970305b11` | 两层个人记忆、摘要游标及后台整理 |
| [workspace-control-soul-sync.sql](ops/workspace-control-soul-sync.sql) | `412970305b11` → `971d8e5be070` | 设备用途备注、协作链根源、派派档案游标与配置确认卡 |
| [project-tasks-activities.sql](ops/project-tasks-activities.sql) | `971d8e5be070` → `5ecd78beaf0c` | 项目任务、Worker/协作动态关联及 SSE 投影 |
| [user-profile-avatar.sql](ops/user-profile-avatar.sql) | `5ecd78beaf0c` → `6534e953e0c8` | 用户资料、自定义头像清理队列、SSE 投影 |
| [event-subscriptions-and-session-titles.sql](ops/event-subscriptions-and-session-titles.sql) | `6534e953e0c8` → `98194561293f` | 持久设备订阅、会话标题与加入标记 |
| [worker-event-stream-cleanup.sql](ops/worker-event-stream-cleanup.sql) | `98194561293f` → `34c40c3db794` | 迁入待派设备事实与在途 Worker 监听 |
| [event-platform-outbox-inbox.sql](ops/event-platform-outbox-inbox.sql) | `34c40c3db794` → `3b8620c59cfa` | 保留待派事实及 Inbox 去重键，新增发布状态与退避索引 |
| [session-intent-receipts.sql](ops/session-intent-receipts.sql) | `3b8620c59cfa` → `0c5f87e847d5` | 保留历史消息，补齐发送意图回执 |
| [collaboration-expect-reply.sql](ops/collaboration-expect-reply.sql) | `0c5f87e847d5` → `57913caceff3` | 增加协作回执开关，同步卡片与会话状态；既有协作仍需回执 |
| [arch-hardening-p0-p1.psql](ops/arch-hardening-p0-p1.psql) | `57913caceff3` → `d54719aeb5f4` | 前台轮次到期、设备回执对账索引与逐项记忆保存请求 |
| [user-cli-auth.psql](ops/user-cli-auth.psql) | `d54719aeb5f4` → `1ed636e90620` | 个人受控登录与双模型偏好 |
| [retire-fuel-and-builtin-pi.psql](ops/retire-fuel-and-builtin-pi.psql) | `1ed636e90620` → `eef316c2823e` | 云存储内聚与外部 CLI 选择 |
| [symmetric-file-uploads.psql](ops/symmetric-file-uploads.psql) | `eef316c2823e` → `1ea6725a9cfb` | 账号接收设备偏好 |
| [task-codes-and-planned.psql](ops/task-codes-and-planned.psql) | `1ea6725a9cfb` → `b0afd4087539` | 任务永久编号、计划状态与事件投影 |

升级前备份并验证可恢复，停止旧版写入服务。任务编号升级按账号内创建时间、ID 顺序为缺号事项补号，保留已有编号与时间戳，并在有补号时刷新工作台同步代际。旧版上传偏好脚本若只加列未登记校验和，仍从表内对应的校验和重跑。退役旧模型脚本在同一事务中移除旧模型目录和用量表、清理失效选择、终止无法续跑的旧任务并登记新校验和。保留历史消息、任务记录及已有用户容量。缺少平台双选择时恢复个人配置模式。迁移后重新核对探测结果、登录及默认项，回退需配套恢复备份和旧程序。

执行方式（先设置 `SCRIPT` 为上述对应的文件名，并连接目标业务库）：

```sh
psql -X -v ON_ERROR_STOP=1 -f "deploy/dev/ops/$SCRIPT"
```

涉及对应升级阶段时，额外维护存量资源：

- 分卷升级：执行 `stage2-decouple.sql` 后，用 [split-stage2-workspaces.sh](ops/split-stage2-workspaces.sh) 将原卷拆分至派派与设备卷。参数依次为原 workspaces 卷、bot-workspaces 卷、worker-workspaces 卷；先核对实际卷名，要求目标为空，原卷只读挂载并保留以供回滚。原云任务与设备记忆归档在对应账户 Worker 卷的 legacy 目录。
- 运行时密钥：`render.py` 在新变量缺失时复制原有运行时密钥至 `BOT_RUNTIME_SECRET`，保留旧值用于回滚。

完成全部升级后，比对数据库记录与 `sha256sum server/migrations/001_initial.sql`，构建配套镜像，经 `skiff-migrate` 校验基线，`render.py --contract` 重新生成网关合同，再运行 `up.sh`。脚本仅在同一 Compose 项目中移除孤立容器，保留各持久卷，禁止 `down -v`。检查 Gateway、Core、资源、派派运行时、云节点及独立通知服务健康，验证云电脑上线、两类空间计量、会话原地切换及主人 `GET /api/v1/me/memory-upkeep`（全局开关、周期、冷却和压力阈值见 [Core 记忆契约](../../server/README.md#派派个人记忆)）。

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

运维控制台在 `/skiff/operations/`，Identity account frontend 的附加回调登记为同一地址。边缘 Nginx 将 `/operations`、`/operations/` 和其子路径以相对 Location 的 308 跳转到新路径，保留查询参数和公开端口；缺失静态资源直接返回 404。

Web 浏览器登录态初始化、恢复可见与成功刷新 OAuth2 令牌时，按需发起同源 `POST /oauth2/browser-session`（携带 Cookie、10 秒超时、并发合并、成功后至少间隔 5 分钟），延续 Identity 的 12 小时浏览器统一 SSO。隐藏页、Electron 与 Preview 不发此请求。浏览器续期明确返回 HTTP 401 时清除当前 OAuth2 登录态并重新登录；网络错误、超时、限流及其他非 401 响应保留登录态，下次活动重试。Web 管理员可从应用内账号中心打开运维台。

- Web 使用标准 OIDC Authorization Code + PKCE，通过站内邮箱验证码表单建立 SSO，启动时可静默复用已有 SSO。当前公开客户端闲置滚动续期为 30 天。公开 client `skiff-client` 或 `skiff-local-cli` 注册 `/skiff/callback`、授权码/刷新/PAT grant 与 `/api/skiff` resource；登录客户端提前两分钟调用 `/oauth2/token` 的 refresh_token grant，保留滚动新令牌。
- 私有准入：管理员通过运维控制台预创建用户，或运行 `python3 deploy/dev/register_user.py --name "用户名" --email user@example.com`（通过 `--admin-identifier` 交互输入管理员验证码，或输入具备管理权限的最新账号中心访问令牌）。未知账号的验证码申请采用通用响应，不自动注册。
- 在派派协作域名核对 `/__gateway/readyz`、`/login/`、`/account/`、`/skiff/operations/`、`/skiff/`、`/skiff/callback`；核对 `/operations/assets/example.js?x=1` 的 308 Location 为 `/skiff/operations/assets/example.js?x=1`，新路径不存在的 JS 返回 404，Web 活跃 SSO 续期不中断应用会话；登录后检查 24 张扁平派派头像、既有派派规范 ID 与文件引用、SSE、外部 CLI、云空间配额。
- 使用部署域名检查 `/__gateway/readyz`；如有额外站点，确认双方路由相互隔离。所有密钥只保存在服务目录的私密路径，不进入 Git 或日志。

公测核心链路使用 [正式网关 REST/SSE 冒烟脚本](../../scripts/README.md)，按记忆或任务操控套件使用隔离测试账号与专用在线执行设备；不使用生产主人的账号或设备。

## 版本发布

公开下载页 `/skiff/download`、`/skiff/download/` 直接由 `skiff-web` 的独立 HTML 提供，无需登录；现有边缘 Nginx的 `/skiff/` 和 `/release/v1/public/` 路由无需变化。发布页改动仅需重建 `skiff-web`，原地校验并热重载边缘 Nginx（刷新容器地址），保持其它容器和持久化数据不变。发布状态依据匿名检查实时更新，渠道清单及验收见 [Web README](../../apps/web/README.md#公开下载页)。

运维台 `/skiff/operations/#release-panel` 管理应用、版本草稿、安装包、发布和撤回。部署初始化独立 PostgreSQL `release` 库与应用 `skiff`，不修改业务库；`render.py` 仅补齐缺失的 release 密钥。发布管理走 `/release/v1/admin/*` → 专用 release-gateway → Core 管理员校验 → release-service；客户端匿名检查和 Range 下载走 `/release/v1/public/*` → release-gateway → release-service。共享 Gateway 原 22 MiB 限制不变，发布上传支持 1 GiB 制品及 multipart 开销。

发布服务使用独立 `release-file-service`（与现有 File Platform 同镜像，独立持久卷、OAuth audience、工作负载客户端及 Core 权限回调），保护用户头像和附件库不获得额外权限。安装包由服务流式写入 `release-staging` 私有卷再分片上传，须按并发上传量预留磁盘；`release-file-data` 是永久制品卷。保留两卷及 release 数据库备份，不对生产数据使用 `down -v`。升级与回滚均不修改业务迁移。
