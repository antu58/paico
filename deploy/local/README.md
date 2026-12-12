# 本机 Docker 联调

运行 `./deploy/local/up.sh` 生成私密配置并启动 `skiff-local`。Core 默认通过 `http://skiff-bot-runtime:8090` 访问派派对话运行时，`BOT_RUNTIME_SECRET` 优先，兼容旧 `PI_RUNTIME_SECRET`；渲染会原样补齐新变量并保留旧值。启动时只清理同一 Compose 项目中的孤立服务，保留所有持久卷；禁止 `down -v`。

`skiff-bot-runtime` 与 `skiff-cloud-node` 共享 `pi-proxy.env` 的外网代理及云端 CLI 配置（云节点只读挂载），内部服务与回环地址不走代理。云节点只在共享宿主模式提供 `127.0.0.1:8091/healthz`，成功鉴权并刷新 Core 用户清单后才就绪。

查看 `docker compose -p skiff-local --env-file deploy/local/.env -f deploy/local/docker-compose.yml ps`；使用 `python3 deploy/local/verify_pi.py` 验证真实 Pi 对话与云节点派工（确定性测试模型）。其余联调入口见 [本机后端 MVP 部署与验收](../../docs/okf/deployment/本机后端MVP部署与验收.md)。

数据库新库由 `skiff-migrate` 应用校验基线和后续增量迁移；既有库按[升级索引](../dev/README.md#单基线数据库与升级索引)匹配校验和，勿直接篡改迁移记录。

## 业务事实与 JetStream

准备 `NETWORK_BASE_DIR/event-platform/tools` 后运行 `up.sh`。本机、dev 共用 [Manifest v1 清单](../events/skiff-events.json) 与相同的 eventctl 初始化流程。三个随机密码仅写入模式 0600 的本机 `.env`；保留 `event-data`。Core 内的 Relay 与路由消费者使用各自服务身份，无需额外常驻服务。检查配置无需启动全栈：

```sh
python3 deploy/local/verify.py --event-contract
python3 deploy/events/verify.py --race
```

第二条命令创建独立随机 Compose 项目，只绑定回环临时端口。需要 Docker、Go、可读取旧基线的 Git 历史；验证 PG16 双次升级、真实 Broker 投递、事务回滚、重放幂等、停机恢复与 Core 回归后清理测试容器和卷。不会连接既有 local/dev 数据库。

## 连发排队、停止与打断验收

仅在独立本机 Compose 项目及测试账号执行。确定性模型提供长流回复，独立模拟设备经真实 WebSocket 报告后台任务状态，不执行本机命令。

- `SKIFF_COMPOSE_PROJECT=<测试项目> python3 deploy/local/verify_chat_queue.py`：真实网关 REST、附件、部分回复、队列状态与双 SSE 订阅验证。
- 按 Web README 启动连接该网关的远程模式前端后，设置 `SKIFF_WEB_URL` 为前端地址，重跑上述命令即可驱动两个隔离的真实 Chrome 上下文验证同一会话。可设置 `SKIFF_GATEWAY_ELECTRON=1`，将第二个 Chrome 上下文替换为已构建的本机 Electron（独立测试用户目录）。浏览器脚本使用可解析的 `playwright` 包（可通过 `NODE_PATH` 指向其安装目录）及本机 Chrome，截图写入 `SKIFF_TEST_SCREENSHOT_DIR` 指定目录。


## 自建离线推送与运维台

`NETWORK_BASE_DIR` 指向 network-base `fa0a456` 或兼容检出目录（含 web、design-system、push-platform 与 release-platform）；`up.sh` 只在临时副本叠加运维 UI。唯一公开入口仍是 `http://127.0.0.1:28130`（由本机 edge-nginx 代理），`/skiff/operations/#push-panel` 提供消息推送面板及三个派派协作面板；旧 `/operations` 与其子路径相对 308 跳转，Identity account frontend 登记新路径。独立 PostgreSQL `push` 库、应用 skiff 及服务密钥由部署自动初始化，不修改派派协作业务库。APNs 配置步骤见 [dev 消息推送配置](../dev/README.md#消息推送配置)。

按新包验证真实通道时使用签名包实际的 APNs Bundle ID 与 Android 厂商包名（[开源默认值](../../README.md#本地配置)均为 `com.paico.app`）；逻辑推送 `app_id="skiff"`、OIDC `/skiff/callback` 与 `skiff://` 深链保持不变。正式切包时在 `/skiff/operations/#push-panel` 安排单 channel 单 topic 的配置切换窗口，本机夹具验收不修改 dev 配置。

运行 `python3 deploy/local/verify_push.py` 在隔离本机栈验证真实管理员、普通用户及未登录请求（200/403/401）、管理员写入、派派协作设备注册/心跳/注销与 Identity subject。隔离空白测试栈可加 `--credential-fixture` 验证禁用的 APNs 合成密钥保存与无明文回显。使用独立测试项目和本机端口；自定义后端网段时同步设置 `SKIFF_GATEWAY_IP`、`SKIFF_EDGE_IP`、`SKIFF_PUSH_PROXY_IP` 与 `SKIFF_BACKEND_IP_RANGE`（渲染默认统一推导）。改变既有 Compose 网络配置时先执行本项目的 `docker compose down`（不加 `-v`）再启动以保留数据卷。

记忆、任务重开、原生项目归属与 SSE 重连的公测定向验收见 [正式接口冒烟脚本](../../scripts/README.md)；使用独立测试账号和专用设备。

## 版本发布联调

发布面板位于 `/skiff/operations/#release-panel`。独立发布库、应用、Gateway、File Platform 和密钥由部署初始化；共享用户文件与普通网关不改变。详见 [dev 版本发布](../dev/README.md#版本发布)。

仅在一次性本机测试栈运行 `python3 deploy/local/verify_release.py`：预置应用、管理员与普通账号鉴权、创建测试应用和两份草稿、23 MiB raw/110 MiB multipart 上传、发布、匿名检查、HEAD 与 Range SHA-256、撤回回滚和清理。不访问真实 Dev，测试应用使用随机 ID；测试栈仍需按本机约定回收。自定义网段时 release 三个固定 IP 默认从 Gateway IP +3/+4/+5 推导，可分别设置 `SKIFF_RELEASE_GATEWAY_IP`、`SKIFF_RELEASE_SERVICE_IP`、`SKIFF_RELEASE_FILE_IP`，渲染拒绝与现有固定地址或动态池冲突。`render.py --contract` 只重新生成本地 Gateway 与 runtime 合同。
