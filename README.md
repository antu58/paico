# 派派协作（PaiCo）

> 独立派派、共享项目的多端个人 AI 工作台。

**派派协作（PaiCo）** 将云端大脑（艾拉 + 独立派派 + 共享项目 + 版本化 Skill 池 + 统一派派协作 MCP 能力层）与你的多台设备节点（云电脑、桌面电脑、服务器、手机、平板）连接成一个实时同步的个人工作台：在任意端发起对话、协同调度、点对点发送文件、开启远程终端或应急查看远程桌面。Web/PWA、Electron、原生 iOS/iPadOS（iOS 17+）和 Android（Android 11+）均支持会话图片与文件，附件计入个人云空间并随会话清理。设备点对点文件传输不占云空间；浏览器仅发送，移动设备可收发文件但不提供智能体、终端或桌面执行能力。

## 本地配置

本项目采用 [MIT 许可证](LICENSE)。第三方组件遵循各自的许可证。默认地址 `https://paico.example.com` 仅用于示例，编译和离线单测不需要私有配置。连接自己的部署时，在仓库根目录复制一次示例：

```sh
cp -n skiff.config.example.json skiff.local.json
```

在 `skiff.local.json` 填入自己的 HTTPS 源站（不带路径）与安装标识。文件由 Git 和 Docker 构建上下文忽略；这些值可能写入分发包，**不要放入密钥或签名凭据**。

| 目标 | 本地字段与覆盖方式 |
| --- | --- |
| [桌面](apps/desktop/README.md#服务器与代理) | `gateway_origin`、`oidc_client_id`、`apple_bundle_id`；开发和打包时环境变量优先，macOS 成品内置解析结果。 |
| [Android](apps/mobile/android/README.md) | `gateway_origin`、`android_application_id`；Gradle `-P` 参数优先。 |
| [iOS / iPadOS](apps/mobile/ios/README.md) | 执行 `python3 apps/mobile/ios/scripts/import-local-config.py`，从 `gateway_origin`、`apple_bundle_id` 创建可选 `Config/Local.xcconfig`，后续直接编辑该文件。 |
| [部署](deploy/dev/README.md) | `deploy_public_origin`，可用 `SKIFF_PUBLIC_ORIGIN` 覆盖；Web 默认同源。 |

## 当前架构

软件展示名为派派协作（PaiCo），AI 协作角色称派派（Pai / Pais）。开源仓库为 [`antu58/paico`](https://github.com/antu58/paico)，Go 模块为 `github.com/antu58/paico`；容器及服务名、数据库表与字段、API 路由及已有包名等底层技术标识沿用 `skiff` 等既有命名。桌面端 macOS 构建输出为 `apps/desktop/dist-app/派派协作.app`。

默认安装标识为 Apple（iOS/iPadOS 与 macOS Electron）Bundle ID `com.paico.app`、Android `applicationId=com.paico.app`；Android 源码 `namespace=com.skiff.mobile` 不变。Apple 移动端通过 TestFlight/App Store 分发，macOS 通过 Developer ID 签名和公证分发，不启用 App Sandbox，以保留本机节点执行能力。同证书签名的旧桌面端首次换 ID 升级时，在 macOS 钥匙串弹窗选择「始终允许」即可继续使用原登录态；拒绝访问时保留旧密文。逻辑推送 `app_id="skiff"`、OIDC `/skiff/callback` 和 `skiff://` 深链保持不变。正式切换新包推送时需在 `/skiff/operations/#push-panel` 安排通道配置切换窗口，详见 [消息推送配置](./deploy/dev/README.md#消息推送配置)。

Core Server（`skiff-server`）管理业务事实、派派规划、调度与云空间配额；`skiff-bot-runtime` 执行派派对话；电脑、服务器与 `skiff-cloud-node` 共用 `node-runner`。对话和执行可分别选用 `codex`、`claude`、`gemini`、`agy`、`zcode`。设备未安装 CLI 仍可接入。云空间默认 5 GiB，管理员可在运维台「云存储」按用户调容。

派派个人记忆分热索引、主题笔记与月度归档。主人直发或同会话可核实来源的设备回执可异步提交长期事实。保存请求入库后逐项处理，重启可接续。外部 IM、Webhook 与跨派派协作隔离个人索引、主题、归档和原生历史。后台原文降级细节、限量退役，默认每日北京时间 03:00 空闲复盘、错过窗口自动补跑；四端用瞬态 SSE 提示保存结果。设备保留自己的路径、环境和排障记忆。项目共享事实由 `projects.context_note` 保存。四端支持全局检索、连发、停止生成及未使用的新会话内存草稿。平台管理员统一配置对话引擎，下一轮认领时原地静默交接；设备执行配置独立。各端的业务列表只由独立 SSE 通知唤醒补同步。

Core 用 PostgreSQL 主锁保证同一时间只有一个实例接单。前台队列按账号轮转，已生成的回复保存失败时只重试写库。存量库升级见[部署手册](deploy/dev/README.md#单基线数据库与升级索引)。

开源部署默认由用户登录云端 CLI，分别选择派派对话和云电脑执行模型。管理员也可以在准备好两项可用模型后切换为平台统一配置。见[首登与双模型 API](./docs/okf/services/云端模型与受控登录.md)和[CLI 安装与持久卷](./runtime/bot-runtime/README.md#用户登录目录与安装)。

本文描述当前仓库源码。已实现的云端模型配置、派派配置工具、运维入口与 SSO 及任务/动态模型见[架构选型与一期边界](./docs/okf/decisions/架构选型与一期边界.md)。

## 仓库结构

```text
./
├── server/               # Go 云端业务服务（skiff-server）与独立 SSE 通知服务（skiff-notification）
├── node-runner/          # 桌面、独立电脑与共享云宿主共用的 Go 设备执行器
├── runtime/bot-runtime/  # 外部 CLI 对话、受控登录和内部 MCP
├── skills/               # 平台内部隐式技能与 6 项官方推荐技能种子
├── apps/
│   ├── web/              # Web / PWA 前端（React + Vite + Tailwind，派派协作设计规范）
│   ├── desktop/          # Electron 桌面壳（共享 apps/web + 内置 node-runner）
│   └── mobile/
│       ├── ios/          # 原生 SwiftUI 客户端（iPhone / iPadOS）
│       └── android/      # 原生 Kotlin + Jetpack Compose 客户端（手机 / 平板）
├── packages/
│   ├── protocol/         # 云端与设备节点共享通信协议
│   ├── flat-avatars/     # 24 款普通扁平派派与艾拉专属头像权威资产
│   └── soft-avatars/     # 保留的 3D 素材及渲染契约
├── platform/             # 五个内置 Go 后端模块，见 SYNC_MANIFEST.json
├── deploy/
│   ├── local/            # 本机开发 Docker Compose（skiff-local）与端到端验收脚本
│   └── dev/              # 公网 Docker Compose（skiff-dev）、HTTPS 与统一登录编排
├── scripts/              # 正式网关公测冒烟与离线契约测试
├── DESIGN.md             # Linear 视觉设计规范
└── docs/okf/             # OKF v0.3 产品与架构权威文档
```

## 部署入口示例

- 派派协作：[https://paico.example.com/skiff/](https://paico.example.com/skiff/)，统一登录与账号中心共用专属域名。
- 运维控制台：[https://paico.example.com/skiff/operations/](https://paico.example.com/skiff/operations/)（仅管理员：用户管理、云存储、云端智能体、推荐技能和消息推送）。
- 部署与巡检：[deploy/dev/README.md](./deploy/dev/README.md)。

## 文档入口

- **产品与架构知识包（OKF v0.3）**：[docs/okf/index.md](./docs/okf/index.md)
  - [产品定位与范围](./docs/okf/产品定位与范围.md)
  - [个人工作台与项目模型](./docs/okf/data-models/个人工作台与项目模型.md)
  - [派派协作与节点执行](./docs/okf/data-models/Bot协作与节点执行.md)
  - [技能资产与缓存模型](./docs/okf/data-models/技能资产与缓存模型.md)
  - [会话附件模型](./docs/okf/data-models/会话附件模型.md)
  - [云端大脑与调度服务](./docs/okf/services/云端大脑与调度服务.md)
  - [前台会话排队与打断](./docs/okf/services/前台会话排队与打断.md)
  - [设备节点与Agent执行器](./docs/okf/services/设备节点与Agent执行器.md)
  - [工作台事件广播与通知服务](./docs/okf/services/工作台事件广播与通知服务.md)
  - [多端客户端形态](./docs/okf/services/多端客户端形态.md)
  - [派派连接器](./docs/okf/integrations/连接器与飞书机器人.md)
  - [架构选型与系统边界](./docs/okf/decisions/架构选型与一期边界.md)
  - [本机后端部署与验收](./docs/okf/deployment/本机后端MVP部署与验收.md)
  - [dev 服务器部署与统一登录](./docs/okf/deployment/dev服务器部署与统一登录.md)
  - [双设备七步体验验收手册](./docs/okf/deployment/双设备七步体验验收手册.md)
- **接口与各端说明**：
  - 24 款普通扁平派派与艾拉专属头像：[权威资产包](./packages/flat-avatars/README.md)
  - 正式网关公测核心冒烟：[scripts/README.md](./scripts/README.md)
  - 服务端 REST / WebSocket / SSE 契约：[server/README.md](./server/README.md)
  - 设备执行器：[node-runner/README.md](./node-runner/README.md) · 派派对话运行时：[runtime/bot-runtime/README.md](./runtime/bot-runtime/README.md)
  - Web / PWA：[apps/web/README.md](./apps/web/README.md) · Electron：[apps/desktop/README.md](./apps/desktop/README.md)
  - iOS / iPadOS：[apps/mobile/ios/README.md](./apps/mobile/ios/README.md) · Android：[apps/mobile/android/README.md](./apps/mobile/android/README.md)

## 本机快速启动

准备支持 Compose v2、BuildKit 和 `volume-subpath` 的 Docker、Python 3 和 Git。首次构建需联网下载公开基础镜像及 Go、npm 依赖。默认使用本仓 `platform/`，无需外部仓库、私有镜像或设置 `NETWORK_BASE_DIR`。

```bash
git clone https://github.com/antu58/paico.git
cd paico
./deploy/local/up.sh
curl -fsS http://127.0.0.1:28130/__gateway/readyz
```

- 派派协作 Web 工作台：<http://127.0.0.1:28130/skiff/>
- 运维台（本机引导管理员 `admin@skiff.test`）：<http://127.0.0.1:28130/skiff/operations/>
- 本机验证码测试收件箱：<http://127.0.0.1:28135/>
- 完整验收命令见 [本机后端部署与验收](./docs/okf/deployment/本机后端MVP部署与验收.md)。

## 同步平台后端（仅维护者）

部署无需同步。维护者在已初始化子模块的本地上游仓库旁执行：

```sh
python3 scripts/sync-platform-base.py --source /path/to/network-base
python3 scripts/sync-platform-base.py --check
```

也可设置 `NETWORK_BASE_DIR` 代替 `--source`。脚本只读上游 HEAD 和固定的子模块提交，按白名单导出 Identity、gateway、file-platform、event-platform/tools、push-platform（不含 SDK），重写模块路径、脱敏并校验，再整体替换 `platform/`。不导入上游 Git 历史或工作区改动。请在同步脚本或 `scripts/platform-assets/` 中维护适配，直接编辑生成目录会被覆盖。核对 [同步清单](platform/SYNC_MANIFEST.json) 和差异后再提交；`--check` 仅检查本仓快照。
