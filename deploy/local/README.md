# 本机 Docker 联调

运行 `./deploy/local/up.sh` 启动 `skiff-local`。用 `admin@skiff.test` 登录 [Web 工作台](http://127.0.0.1:28130/)，在[本机测试收件箱](http://127.0.0.1:28135/) 查看验证码。从「账号中心 → [管理后台](http://127.0.0.1:28130/operations/) → 用户管理」开通普通账号。管理员在「服务提供商」添加 OAuth 账号或 API Key，并选好系统默认对话、执行模型及思考强度。

准备 Python 3、Docker Compose v2 和 BuildKit（支持 `volume-subpath`）。默认从仓库 `platform/` 与公开依赖构建。可通过 `NETWORK_BASE_DIR` 指向兼容源码，或通过 `IDENTITY_IMAGE`、`GATEWAY_IMAGE`、`FILE_SERVICE_IMAGE`、`PUSH_SERVICE_IMAGE` 复用指定镜像。配置保存在本目录忽略的 `.env` 和 `.local/` 中；不要提交。仅在[预检](../../TESTING.md#预检与补齐)确认可丢弃栈、临时开户及写入授权并设 `PAICO_E2E_ISOLATED=1` 后，执行 `python3 tests/run.py e2e/workspace/verify.py` 验收（验收脚本另需 Git、Go 和 Node.js）。

Core 通过 `BOT_RUNTIME_URL` 和 `BOT_RUNTIME_SECRET` 访问派派运行时，以 `CLOUD_NODE_SECRET` 校验共享节点。

`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。

`skiff-bot-runtime` 与 `skiff-cloud-node` 共用外部 CLI 安装卷和Google 授权卷；用户工作区独立，详见[运行时](../../runtime/bot-runtime/README.md)。未安装 CLI 时仍可启动和接入设备。用 `docker compose -p skiff-local --env-file deploy/local/.env -f deploy/local/docker-compose.yml ps` 查看健康状态。

Google 与设备 CLI 需要出站代理时，启动前导出 `SKIFF_OUTBOUND_PROXY`，使用运行时和用户容器均可访问的地址。未设置时分别沿用 `HTTP_PROXY`、`HTTPS_PROXY`；`ALL_PROXY` 独立透传。默认绕过内部服务和回环地址；如用 `SKIFF_OUTBOUND_NO_PROXY` 覆盖，请保留 `skiff-server` 和回环地址。代理配置对任务进程可见，请勿包含凭据。

数据库新库由 `skiff-migrate` 应用单一校验基线；既有库先核对基线摘要。云端对话审批默认 `CLOUD_CLI_APPROVAL_MODE=prompt`、`CLOUD_CLI_APPROVAL_SECONDS=150`；切换 `full_auto` 后重建 Runtime 容器。引擎审批不替代业务确认，过期请求须重新发起。见[交互审批](../../runtime/bot-runtime/README.md#交互审批)。

## 业务事实与 JetStream

`up.sh` 从内置 `platform/event-platform/tools` 构建 eventctl。本机、dev 共用 [Manifest v1 清单](../events/skiff-events.json) 与相同的 eventctl 初始化流程。四个独立随机密码仅写入模式 0600 的本机 `.env`；保留 `event-data`。Identity 发布者、Core 内的 Relay 与路由消费者使用各自服务身份，无需额外常驻服务。检查配置无需启动全栈：

```sh
python3 tests/run.py e2e/workspace/verify.py --event-contract
python3 tests/run.py e2e/events/verify.py --race
```

第一条命令离线检查事件契约。第二条需要 Docker 和 Go，创建独立 Compose 项目并使用回环端口，在新库执行迁移，两次初始化事件服务，验证 Broker 投递与恢复，再运行 Core 竞态测试。结束时只清理该测试项目的资源，不连接既有 local/dev 数据库。

## 连发排队、停止与打断验收

仅在隔离的本机 Compose 项目和测试账号上执行。云端对话需配置支持测试响应的隔离模型；[chat-cli-fixture.cjs](../../tests/fixtures/chat/chat-cli-fixture.cjs) 仅用于模拟设备 Codex，不能充当派派对话入口。运行时协议、授权子集、续跑、取消和文件隔离使用 `bash runtime/bot-runtime/test-linux.sh` 离线验证。

- `SKIFF_COMPOSE_PROJECT=<测试项目> python3 tests/run.py e2e/chat/verify_chat_queue.py`：真实网关 REST、附件、部分回复、队列状态与双 SSE 订阅验证。
- 按 Web README 启动连接该网关的远程模式前端后，设置 `SKIFF_WEB_URL` 为前端地址，重跑上述命令即可驱动两个隔离的真实 Chrome 上下文验证同一会话。可设置 `SKIFF_GATEWAY_ELECTRON=1`，将第二个 Chrome 上下文替换为已构建的本机 Electron（独立测试用户目录）。浏览器脚本使用可解析的 `playwright` 包（可通过 `NODE_PATH` 指向其安装目录）及本机 Chrome，截图归入本次运行目录。


## 自建离线推送与运维台

前端由 `skiff-web` 统一提供，管理员在 `/operations/` 管理账号、云存储、服务提供商、推荐技能与消息推送。`/operations`、历史 `/skiff/operations` 及各自子路径均由边缘 Nginx 先验证 Identity SSO。访客、非管理员和禁用账号直接收到 HTTP 404，无跳转、无后台 HTML。管理员通过 `prompt=none` 静默授权；管理 API 仍独立校验权限。

Nginx 通过内部位置 `/_internal/ops-auth` 直连 `identity-provider:18082/internal/admin-session`。`IDENTITY_INTERNAL_ADDR=:18082` 只在 Compose 后端网络侦听，不发布到宿主机，不注册 Gateway 路由；公开发行方监听 `:18081` 不挂载该探测接口。

`/login/` 提供统一登录，`POST /login` 与 `/login/codes` 保留为 API；`/account/` 打开 `/#account`。Web 回调使用 `/callback`，原生客户端继续使用 `/skiff/callback`。旧书签 `/skiff` 与 `/skiff/` 跳转到 `/`。安装 Chrome 并确保 Node 可解析 Playwright 后，可在独立测试栈运行 `python3 tests/run.py ui/operations/verify_operations_browser.cjs`；它会创建一个普通测试用户，截图归入本次运行目录。

独立 PostgreSQL `push` 库、应用 skiff 及服务密钥由部署自动初始化，不修改派派协作业务库。APNs 配置步骤见 [dev 消息推送配置](../dev/README.md#消息推送配置)。

按新包验证真实通道时使用签名包实际的 APNs Bundle ID 与 Android 厂商包名（[开源默认值](../../README.zh-CN.md#本地配置)均为 `com.paico.app`）；逻辑推送 `app_id="skiff"`、原生端 OIDC `/skiff/callback` 与 `skiff://` 深链保持不变。正式切包时在 `/operations/#push-panel` 安排单 channel 单 topic 的配置切换窗口，本机夹具验收不修改 dev 配置。

运行 `python3 tests/run.py api/notifications/verify_push.py` 在隔离本机栈验证真实管理员、普通用户及未登录请求（200/403/401）、管理员写入、派派协作设备注册/心跳/注销与 Identity subject。隔离空白测试栈可加 `--credential-fixture` 验证禁用的 APNs 合成密钥保存与无明文回显。使用独立测试项目和本机端口；自定义后端网段时同步设置 `SKIFF_GATEWAY_IP`、`SKIFF_EDGE_IP`、`SKIFF_PUSH_PROXY_IP` 与 `SKIFF_BACKEND_IP_RANGE`（渲染默认统一推导）。改变既有 Compose 网络配置时先执行本项目的 `docker compose down`（不加 `-v`）再启动以保留数据卷。

记忆、任务重开、原生项目归属与 SSE 重连的公测定向验收见 [正式接口冒烟脚本](../../tests/e2e/lifeline/README.md)；使用独立测试账号和专用设备。
