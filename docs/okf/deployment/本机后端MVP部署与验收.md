---
type: Deployment
title: "本机后端 MVP 部署与验收"
description: "`skiff-local` 服务组成、启动方式、全链路验收与模块化回归。"
tags: [Docker, 后端, 联调, 验收]
status: draft
sources:
  - id: deploy
    resource: "https://github.com/antu58/paico/tree/main/deploy/local"
    title: "skiff-local Compose 编排与验收脚本"
  - id: snapshot
    resource: "本仓库 scripts/sync-platform-base.py、platform/SYNC_MANIFEST.json、deploy/build-platform.sh、apps/web/src/operations/IdentityPage.tsx"
    title: "平台源码同步、本地构建和前端入口"
  - id: avatars
    resource: "本仓库 server/Dockerfile、server/avatar_files.go、packages/flat-avatars/verify-assets.mjs、tests/e2e/workspace/verify.py"
    title: "头像构建、初始化及本机验收"
  - id: e2e
    resource: "本仓库 AGENTS.md、tests/api/README.md、tests/api/runner.py、tests/api/common.py"
    title: "模块化回归规范与隔离执行契约"
  - id: beta-smoke
    resource: "本仓库 tests/e2e/lifeline/beta-lifeline-smoke.mjs、tests/e2e/lifeline/beta-lifeline-smoke.test.mjs、tests/e2e/lifeline/README.md"
    title: "正式网关核心链路定向验收"
  - id: uploads
    resource: "本仓库 server/cloud_uploads.go、node-runner/shared_host.go、deploy/local/docker-compose.yml"
    title: "内部上传服务与挂载边界"
generated:
  by: "pi/gpt-6.3-astra"
  at: "2026-12-17T14:06:31Z"
---

# 本机服务栈（`skiff-local`）

准备 Docker Compose v2、BuildKit 和 Python 3。`platform/` 内置 Identity、gateway、file-platform、event-platform/tools、push-platform。部署只需本仓及公开依赖；`NETWORK_BASE_DIR` 可选。维护者用 `python3 scripts/sync-platform-base.py --source /path/to/network-base` 从已提交快照单向更新，`--check` 离线扫描。[^snapshot]

执行 `./deploy/local/up.sh` 生成配置并启动 `skiff-local`。`skiff-migrate` 成功校验数据库基线后才启动 Core。云端 Codex 默认逐次审批，配置见[交互审批](../../../runtime/bot-runtime/README.md#交互审批)。[^deploy]

- **工作台**：`edge-nginx` 统一接入，`skiff-web` 提供[工作台](http://127.0.0.1:28130/)、登录、账号中心与[管理后台](http://127.0.0.1:28130/operations/)。验证码见[本机收件箱](http://127.0.0.1:28135/)。本机 `render.py` 配置的 OAuth2 闲置期限为 `skiff-client` 12 小时、`skiff-local-cli` 30 天。[^deploy]
- **后台准入**：管理员先登录工作台，从「账号中心 → 管理后台」进入。`/operations`、`/skiff/operations` 及子路径先验证 SSO。访客、普通及禁用账号直接收到 HTTP 404，不跳转。[^deploy]
- **私网探测**：Nginx 只通过内部位置 `/_internal/ops-auth` 访问 `identity-provider:18082/internal/admin-session`。`IDENTITY_INTERNAL_ADDR=:18082` 不映射到宿主机，不经 Gateway 暴露。常规身份监听 `:18081` 不挂载探测接口。[^deploy]
- **核心业务与实时通知**：`skiff-server`（业务 API 与节点 WS）、`skiff-notification`（独立 SSE 实时与异步离线推送分发，路由 `/notifications/stream`）、`skiff-bot-runtime`（派派对话运行时，使用外部 CLI）、`skiff-cloud-node`（云电脑编排器）。
- **存储与基础服务**：`postgres`（PostgreSQL 16）、`redis`（事件广播总线）、`file-service`（`network-base` File Platform，永久保留 26 款普通与艾拉专属共 27 张受保护静态派派 PNG 头像、历史头像文件、私有用户头像及会话附件原件，用户头像和附件按显式生命周期清理）、`push-service`（独立 PostgreSQL push 库、自建离线推送）。

派派工作区与云节点任务工作区分别挂载 `bot-workspaces` 与 `worker-workspaces`，由 Core 统一计量。云节点回环 `/healthz` 在 Core 鉴权与用户列表刷新成功后返回 200，刷新失败或超时转为未就绪。[^deploy]

Core 通过内部网络调用 `http://skiff-cloud-node:8091/internal/cloud-uploads`，仅共享服务凭据，不挂载 Worker 卷。8091 不发布到宿主机。使用默认 Docker 账号容器模式；无账号工作区的本地执行模式不接收云上传。[^uploads]

## 云电脑卷映射

`up.sh` 单独构建 `skiff-user-cloud`，账号容器由 `skiff-cloud-node` 按需创建。默认 `SKIFF_CLOUD_USER_CONTAINER_MODE=docker`；Docker 引擎须支持 `volume-subpath`。编排器使用完整的 `<project>_worker-workspaces` 卷；[账号容器](../services/设备节点与Agent执行器.md#云电脑独立容器)只挂载该卷下 `.sandboxes/<user>/` 的 `workspace`、`runtime`、`tmp`、`skills`，分别映射为 `/workspace`、`/run/skiff`、`/tmp`、`/run/skills`。技能只读。Runtime 读写独立 `<project>_user-tool-homes` 卷，编排器在 `/data/user-tool-homes` 只读访问。账号容器只读挂载该卷的 `<user>` 子目录至 `/data/user-tool-home`（未登录时为空占位），以及 `<project>_cloud-agents` 卷的 `bin` 至 `/data/cloud-agents/bin`。[^deploy]

使用 bind 时，`SKIFF_CLOUD_USER_CONTAINER_HOST_ROOT` 是宿主机上与编排器 `/data/worker-workspaces` 对应的绝对目录，须允许 UID/GID 1000 读写；挂载给用户的源路径由此目录加相同用户子路径得到。切换前停写并迁移原卷，不能把编排器内部路径当作宿主路径。资源限制与本地回退见[执行器配置](../../../node-runner/README.md#每用户轻容器)。[^deploy]

# 账号开通与云端空间

管理员执行 `python3 deploy/local/register_user.py user@skiff.test --name "User"`，脚本使用客户端 ID `identity-account-frontend` 登录引导管理员 `admin@skiff.test` 并调用 `POST /admin/users`，重复开户为幂等成功。用户登录使用 `login.py <email> --output <token-file>`；验收脚本先预注册测试账号。默认每用户 5 GiB 云空间，`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 仅在首次初始化生效，后续在运维台按全局或用户调整。[^deploy]

# 标准验收命令

本机 Core 使用仓库根目录的 `server/Dockerfile` 编译并嵌入头像种子及逻辑 ID 映射。资产校验覆盖静态包 64 张 PNG、独立动态资源、清单、映射与 shader，服务端 32 张 PNG，以及 iOS、Android 对应资源副本；服务端种子目录仅含规范 PNG。启动健康检查等待 27 张可选头像永久保留完成，不回写派派资料。[^avatars]

```bash
# 1. 头像资产一致性校验及服务端单元测试（含并发竞态检测）
node packages/flat-avatars/verify-assets.mjs
go test -race ./...

# 2. 启动本机环境并检查网关就绪
./deploy/local/up.sh
curl -fsS http://127.0.0.1:28130/__gateway/readyz

# 3. 运行全链路端到端验收脚本
python3 tests/run.py api/quota/verify_quota_registration.py # 未开通邮箱拒绝登录、管理员开户、合并计量及配额拦截（隔离测试用户）
python3 tests/run.py e2e/workspace/verify.py               # 身份隔离、建项/建组、路由、协作、Skill 与系统头像
python3 tests/run.py api/chat/verify_sessions.py      # 会话归属、未读与待办独立性、状态复位与并发保护
python3 tests/run.py api/devices/verify_nodes.py         # 设备注册、点对点文件、PTY 终端与 noVNC 远程桌面
python3 tests/run.py api/notifications/verify_notifications.py # 跨客户端实时 SSE 推送、用户隔离与节点硬删重登
python3 tests/run.py api/notifications/verify_push.py          # 真实管理员权限与设备注册/心跳/注销
```

API 验收可执行 `python3 tests/run.py e2e/workspace/verify_all.py` 共享本机管理员会话；对话用例需独立测试 CLI。启动 preview 与 remote 前端服务后可加 `--browser`，覆盖云节点空间、登录提示与实时渲染；实时通知协议详见 [工作台事件广播与通知服务](../services/工作台事件广播与通知服务.md)。

用户个人资料与头像的后端用例使用独立 PostgreSQL 16、Redis 7.4 及文件控制/数据面 HTTP fixture，覆盖规范化、本人鉴权、内容指纹缓存、失败补偿与 SSE；部署渲染同时校验文件及 Identity 只读目录 workload。见[头像契约](../data-models/个人工作台与项目模型.md#用户资料与自定义头像)。[^deploy]

会话附件验收在独立测试栈进行。`python3 tests/run.py api/chat/verify_attachments.py` 覆盖文件保留、鉴权、配额与对象回收。CLI 附件格式和会话历史由运行时单元测试覆盖。

前台消息排队、精确停止、附件取消与重启续跑采用独立测试环境；网关契约由本机 `render.py` 生成，校验聊天、停止、取消排队及队列立即打断四个操作的 Core 上游与 `skiff.access` 鉴权。接口见 [前台会话排队与打断](../services/前台会话排队与打断.md)。[^deploy]

公测记忆与任务操控生命线通过 [tests/e2e/lifeline/beta-lifeline-smoke.mjs](../../../tests/e2e/lifeline/beta-lifeline-smoke.mjs) 调用正式网关 REST/SSE；隔离账号、专用设备、参数和验收条件见 [脚本说明](../../../tests/e2e/lifeline/README.md)。[^beta-smoke]

本机推送服务使用独立 push 角色、数据库和持久加密密钥；`/operations/#push-panel` 配证书，与 [dev 部署](dev服务器部署与统一登录.md) 使用相同推送接口和安全边界。[^deploy]

## 模块化端到端回归

日常只跑受影响的记忆、任务、入口或[密钥](../services/密钥库与设备注入.md)模块，例如 `python3 tests/run.py api --suite memory --case M-3`。每修复一个线上或集成 Bug，向对应模块追加编号用例。准备正式发版或负责人、开发者明确要求时才按需跑 `--suite all`。[^e2e]

`--list` 和 `--dry-run` 离线可用。实跑使用独立测试账号、隔离 HTTPS 网关和仓库外凭据，按例清理资源、结束时恢复改动的偏好。Markdown 成绩单区分通过、缺少实测证据和失败；离线检查不代替实跑。[^e2e]

[^e2e]: [使用说明](../../../tests/api/README.md)、`tests/api/runner.py`、`tests/api/common.py` 和根目录 `AGENTS.md`。
[^snapshot]: `scripts/sync-platform-base.py`、`platform/SYNC_MANIFEST.json`、`deploy/build-platform.sh` 和 `apps/web/src/operations/IdentityPage.tsx`。
[^deploy]: `deploy/local/render.py`、`deploy/local/nginx.conf`、`deploy/contract_checks.py`、`deploy/local/docker-compose.yml`、`deploy/local/up.sh`、`tests/{api,ui,e2e}/*/verify*.py`、`deploy/local/register_user.py`。
[^avatars]: `server/Dockerfile`、`server/avatar_files.go`、`packages/flat-avatars/verify-assets.mjs`、`tests/e2e/workspace/verify.py`。

[^beta-smoke]: [正式接口冒烟脚本](../../../tests/e2e/lifeline/README.md)及 `tests/e2e/lifeline/beta-lifeline-smoke.mjs`。
[^uploads]: `server/cloud_uploads.go`、`node-runner/shared_host.go`、`deploy/local/docker-compose.yml`。
