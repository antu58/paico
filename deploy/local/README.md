# 本机 Docker 联调

运行 `./deploy/local/up.sh` 启动 `skiff-local`。用 `admin@skiff.test` 登录 [Web 工作台](http://127.0.0.1:28130/)，在[本机测试收件箱](http://127.0.0.1:28135/) 查看验证码。从「账号中心 → [管理后台](http://127.0.0.1:28130/operations/) → 用户管理」开通普通账号。

准备 Python 3、Docker Compose v2 和 BuildKit（支持 `volume-subpath`）。默认从仓库 `platform/` 与公开依赖构建。可通过 `NETWORK_BASE_DIR` 指向兼容源码，或通过 `IDENTITY_IMAGE`、`GATEWAY_IMAGE`、`FILE_SERVICE_IMAGE`、`PUSH_SERVICE_IMAGE` 复用指定镜像。配置保存在本目录忽略的 `.env` 和 `.local/` 中；不要提交。仅在[预检](../../tests/shared/environment.md#预检与补齐)确认可丢弃栈、临时开户及写入授权并设 `PAICO_E2E_ISOLATED=1` 后，执行 `python3 tests/run.py e2e/workspace/verify.py` 验收（验收脚本另需 Git、Go 和 Node.js）。

首次登录只建账号和内置资源。接入本人[桌面或 Server](../../node-runner/README.md)，确认本机对话就绪后以 `POST /api/v1/bots/first` 指定名称和 `host_node_id`。Core 不需要云模型账号、推理容器或 Docker Socket。

新装时由渲染器生成独立的 `PAICO_SOURCE_SECRET`，只交给 Core 做来源脱敏。存量环境须受控沿用原来源标签密钥；缺失时停止切换，不能随机重置或回退到空密钥。`WORKSPACE_ROOT` 保留技能等业务文件，不是记忆盘。

新库使用唯一的 `001_initial.sql`；已有库须先备份、停写并核对校验和。

## 业务事实与 JetStream

`up.sh` 从内置 `platform/event-platform/tools` 构建 eventctl。本机、dev 共用 [Manifest v1 清单](../events/skiff-events.json) 与相同的 eventctl 初始化流程。四个独立随机密码仅写入模式 0600 的本机 `.env`；保留 `event-data`。Identity 发布者、Core 内的 Relay 与路由消费者使用各自服务身份，无需额外常驻服务。检查配置无需启动全栈：

```sh
python3 tests/run.py e2e/workspace/verify.py --event-contract
python3 tests/run.py e2e/events/verify.py --race
```

第一条命令离线检查事件契约。第二条需要 Docker 和 Go，创建独立 Compose 项目并使用回环端口，在新库执行迁移，两次初始化事件服务，验证 Broker 投递与恢复，再运行 Core 竞态测试。结束时只清理该测试项目的资源，不连接既有 local/dev 数据库。

## 连发排队、停止与打断验收

隔离 PostgreSQL 16、Redis 7.4 和 Node 24 下运行 `go test -race -count=1 ./server -run '^Test(HostLoop|HostWorkerRevoke|ForegroundQueueFIFOAttachmentsAndRecovery|ForegroundStopInterruptFenceAndPreserveWork)$'`。验证双节点执行、按会话排队、原代取消与断线后不重放。

## 自建离线推送与运维台

前端由 `skiff-web` 统一提供，管理员在 `/operations/` 管理账号、推荐技能与消息推送。`/operations`、历史 `/skiff/operations` 及各自子路径均由边缘 Nginx 先验证 Identity SSO。访客、非管理员和禁用账号直接收到 HTTP 404，无跳转、无后台 HTML。管理员通过 `prompt=none` 静默授权；管理 API 仍独立校验权限。

Nginx 通过内部位置 `/_internal/ops-auth` 直连 `identity-provider:18082/internal/admin-session`。`IDENTITY_INTERNAL_ADDR=:18082` 只在 Compose 后端网络侦听，不发布到宿主机，不注册 Gateway 路由；公开发行方监听 `:18081` 不挂载该探测接口。

`/login/` 提供统一登录，`POST /login` 与 `/login/codes` 和 `/login/activate` 保留为 API；`/account/` 打开 `/#account`。Web 回调使用 `/callback`，原生客户端继续使用 `/skiff/callback`。旧书签 `/skiff` 与 `/skiff/` 跳转到 `/`。安装 Chrome 并确保 Node 可解析 Playwright 后，可在独立测试栈运行 `python3 tests/run.py ui/operations/verify_operations_browser.cjs`；它会创建一个普通测试用户，截图归入本次运行目录。

升级注册功能时，先对 **Identity 独立数据库**执行 `identity-migrate up`，确认版本为 `000013` 且没有未完成的迁移，再启动新 Identity 与客户端。无需修改派派协作业务库。首次初始化沿用 `IDENTITY_AUTO_REGISTRATION_ENABLED`，默认关闭，之后以管理员在 `/operations/#registration-panel` 保存的策略为准。邀请码模式下普通用户邀请名额默认是 0，仅管理员可发码。重新生成并应用 Identity 的公共客户端配置后，`skiff-client` 可使用管理员已启用的 Google 和 Apple，未配置提供商时仍只显示本地登录，`skiff-local-cli` 只允许本地登录。邀请链接使用站点根目录加 `?invite=`，不要把完整链接、验证码或登录凭证写入日志。

独立 PostgreSQL `push` 库、应用 skiff 及服务密钥由部署自动初始化，不修改派派协作业务库。APNs 配置步骤见 [dev 消息推送配置](../dev/README.md#消息推送配置)。

按新包验证真实通道时使用签名包实际的 APNs Bundle ID 与 Android 厂商包名（[开源默认值](../../README.zh-CN.md#本地配置)均为 `com.paico.app`）；逻辑推送 `app_id="skiff"`、原生端 OIDC `/skiff/callback` 与 `skiff://` 深链保持不变。正式切包时在 `/operations/#push-panel` 安排单 channel 单 topic 的配置切换窗口，本机夹具验收不修改 dev 配置。

运行 `python3 tests/run.py api/notifications/verify_push.py` 在隔离本机栈验证真实管理员、普通用户及未登录请求（200/403/401）、管理员写入、派派协作设备注册/心跳/注销与 Identity subject。隔离空白测试栈可加 `--credential-fixture` 验证禁用的 APNs 合成密钥保存与无明文回显。使用独立测试项目和本机端口；自定义后端网段时同步设置 `SKIFF_GATEWAY_IP`、`SKIFF_EDGE_IP`、`SKIFF_PUSH_PROXY_IP` 与 `SKIFF_BACKEND_IP_RANGE`（渲染默认统一推导）。改变既有 Compose 网络配置时先执行本项目的 `docker compose down`（不加 `-v`）再启动以保留数据卷。

记忆、任务重开、原生项目归属与 SSE 重连的公测定向验收见 [编号 API](../../tests/index.md) 和[工作台验收](../../tests/workspace/e2e/verify.py)；使用独立测试账号和专用设备。
