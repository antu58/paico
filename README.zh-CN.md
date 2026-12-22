<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./apps/web/public/icon-dark-192.png">
    <img src="./apps/web/public/icon-light-192.png" alt="派派协作图标" width="88" height="88">
  </picture>
  <h1>派派协作（PaiCo）</h1>
  <p><strong>你的 AI 团队，跨设备协作。</strong></p>
  <p>
    <a href="./LICENSE"><img src="https://img.shields.io/badge/License-MIT-5e6ad2" alt="MIT 许可证"></a>
    <a href="./docs/okf/services/多端客户端形态.md"><img src="https://img.shields.io/badge/Apps-Web%20%C2%B7%20Desktop%20%C2%B7%20Mobile-555" alt="网页、桌面和移动客户端"></a>
  </p>
  <p><a href="./README.md" lang="en">English</a> · 简体中文</p>
</div>

> 在手机上告诉派派要改什么，让它在你的电脑上跑测试，再回到同一段对话里看结果、做决定。

https://github.com/user-attachments/assets/2856eb54-689d-4698-9279-cdad7583d2a2

<p align="center"><sub>61 秒产品演示视频（1080p） · <a href="https://github.com/antu58/paico/releases/tag/media-assets">下载完整视频与竖版短片</a></sub></p>

## 为什么选派派协作

- **各司其职的派派。** 为每个派派设定独立角色，它们各有自己的会话。你可以为它们装配推荐技能，也可以编写自己的技能。
- **共享项目，记住习惯。** 参与同一项目的派派共享项目背景；每个派派也有自己的长期记忆，能跨项目沿用你的偏好和做事习惯。
- **[任务与动态](./docs/okf/data-models/个人工作台与项目模型.md#项目任务与动态)。** 不建项目也能跟进任务。关联、更换或解除项目，任务编号（如 `T-001`）不变。派派交办、设备执行和待确认事项都在任务下展示，回到原会话就能逐项决定。
- **让合适的设备做合适的事。** 在同一工作台调度 Mac 处理本地工作、GPU 主机承担重计算、Linux 服务器处理服务端任务。会话附件可跨端共享，文件也可以直发到已连接的电脑和移动设备。
- **对话和云执行分别选模型。** 管理员统一配置 OAuth 账号、API Key 和系统默认值。在派派「信息」里查看或更改当前对话来源、模型与思考强度。可调模型须选定档位。在「设备 → 云电脑」查看个人云空间、启停智能体、设置默认项或授权 GitHub 等工具。点智能体名称可单独调整模型与思考强度。全部停用后，云电脑不再接受新任务。云电脑在独立沙箱中运行 Pi，Google 登录使用 Agy。本机任务使用本机登录和[授权目录](./node-runner/README.md#本机工作文件夹授权)。
- **账号级远程 MCP 服务与技能并列。** 宽屏从主导航进入，手机从「我的 → 扩展」进入，没有云电脑也能管理。四端自动同步系统时区，已建定时任务保留原时区。
- **Token 统计。** 从设置查看今日、近 7 日或 30 日实际汇报的用量，按派派、设备和模型分组。云套餐剩余额度仅管理员可见。
- **全端同一个工作台。** 在 Web／PWA、Electron 桌面端（含 macOS）、iOS／iPadOS 或 Android 接着看会话、项目和待确认事项。为派派接入飞书、企微或 Webhook，也可以请它安排一次性或周期性任务。

<a name="本机快速启动"></a>

## 快速开始

### 启动本机服务

准备 Git、Python 3，以及支持 Compose v2、BuildKit 和 `volume-subpath` 的 Docker。服务栈直接从本仓库构建，首次构建会下载公开镜像和依赖。

```sh
git clone https://github.com/antu58/paico
cd paico
./deploy/local/up.sh
curl -fsS http://127.0.0.1:28130/__gateway/readyz
```

- [Web 工作台](http://127.0.0.1:28130/)：登录派派协作。
- [管理后台](http://127.0.0.1:28130/operations/)：先用[本机管理员](./deploy/local/README.md)登录工作台，从「账号中心 → 管理后台」开通账号。访客、普通用户和禁用账号直接收到 HTTP 404，不跳转登录页。
- [本机测试收件箱](http://127.0.0.1:28135/)：查看邮箱登录验证码。

管理员在 `/operations/` 添加[服务提供商](./docs/okf/services/云端模型与受控登录.md)，设置默认对话和云电脑执行模型。新用户无需登录模型账号。

### 预览 Web 工作台

使用 Node.js 22 或更高版本，以示例数据运行工作台：

```sh
npm --prefix apps/web ci
VITE_MODE=preview npm --prefix apps/web run dev
```

打开 [127.0.0.1:5173](http://127.0.0.1:5173/)。

### 本地配置

连接自己的部署时，将 [`skiff.config.example.json`](./skiff.config.example.json) 复制为 `skiff.local.json`，设置 HTTPS 源站和公开安装标识。macOS、iOS／iPadOS 和 Android 的默认安装标识为 `com.paico.app`。详见[客户端配置与分发](./docs/okf/services/多端客户端形态.md#应用标识与分发)。

[客户端更新](./docs/okf/services/多端客户端形态.md#登录前更新)由你手动发起。可在电脑上点「更新并重启」，也可从手机等其他设备进入「设备 → 目标电脑 → ··· → 客户端更新 → 检查并更新」。派派发起的更新每次都需你确认。

## 仓库结构

```text
apps/
  web/            React 网页应用、PWA 与运维台（@paico/web）
  desktop/        Electron 外壳与本机执行桥接（@paico/desktop）
  mobile/ios/     iPhone 与 iPad 的 SwiftUI 应用（PaiCo.xcodeproj）
  mobile/android/ Kotlin 与 Jetpack Compose 应用（com.paico.mobile）
server/           Go API、调度与 SSE 通知服务
node-runner/      电脑与云宿主的任务执行和文件传输
runtime/          派派对话运行时与受控 CLI 登录（paico-bot-runtime）
skills/           内置技能与推荐技能种子
packages/         共享协议、库与视觉资产
platform/         五个内置 Go 模块
  Identity/       登录与账号管理
  gateway/        API 网关
  file-platform/  文件存储与分发
  event-platform/ 事件工具与消息服务初始化
  push-platform/  消息推送
deploy/           本机与 HTTPS Docker Compose 部署
docs/okf/         产品、架构与部署知识包
```

## 架构与文档

```mermaid
flowchart LR
    client["客户端：Web / 桌面 / iOS / Android"]
    subgraph cloud["云端（可自建）"]
        core["控制面：鉴权与调度"]
        pai["派派大脑：对话与规划"]
        sandbox["隔离云电脑（可选执行）"]
        core <--> pai
        core <--> sandbox
    end
    local["你的电脑：轻量执行器与本地工程"]
    client <-->|消息与确认| core
    core <-->|派工与回报| local
```

| 你关心的问题 | 云端 | 你的电脑 |
| --- | --- | --- |
| 谁接收指令？ | 派派理解需求，控制面检查权限、分派任务。 | 轻量执行器 `node-runner` 主动连接云端接单。 |
| 代码在哪儿跑？ | 选云电脑时，在账号隔离的工作区运行。 | 选本机时，直接使用本地工程、工具和登录态。 |
| 会上传仓库吗？ | 接收会话、文件引用中的路径、进度和结果摘要。 | 接入不会自动上传仓库。所选 CLI 可能向模型服务发送代码片段。 |
| 发文件会怎样？ | 会话图片存云端；网页和手机发送的其他文件默认存云电脑。 | 也可指定在线电脑直收文件。桌面端引用本机非图片文件或目录时只发路径等信息。 |

开发或评审 UI／UE 前先读 [DESIGN.md](./DESIGN.md)，复用各端 Design Tokens。

- [产品与架构知识包（OKF）](./docs/okf/index.md) · [系统架构](./docs/okf/decisions/架构选型与一期边界.md) · [设计规范](./DESIGN.md) · [派派协作设计技能](./skills/recommended-seeds/paico-design/SKILL.md)
- [本机 Docker 部署](./deploy/local/README.md) · [HTTPS 部署](./deploy/dev/README.md) · [云端模型与受控登录](./docs/okf/services/云端模型与受控登录.md)
- 客户端指南：[Web](./apps/web/README.md) · [桌面](./apps/desktop/README.md) · [移动端](./apps/mobile/README.md) · [iOS／iPadOS](./apps/mobile/ios/README.md) · [Android](./apps/mobile/android/README.md)

## 许可证

派派协作以 [MIT 许可证](./LICENSE)开源。第三方组件遵循各自的许可证；内置推荐技能 [Video Shotcraft](./skills/recommended-seeds/video-shotcraft/SKILL.md) 遵循 [Apache-2.0](./skills/recommended-seeds/video-shotcraft/references/LICENSE-APACHE-2.0.txt)。
