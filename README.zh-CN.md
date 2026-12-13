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

> 在派派，你拥有一支各司其职的 AI 团队。每个派派都是带着专属技能的职位专家——懂手头每个项目，跨项目记住你的习惯，既能彼此分工接力，也能直接调度你的每一台电脑动手干活。你只需提目标、做拍板，剩下的交给它们。

<!-- Demo Video（演示视频）：若后续拿到 GitHub user-attachments 链接，
     可用该链接单独一行替换下方区块，启用 GitHub 页内原生播放器。 -->
<p align="center">
  <a href="https://github.com/antu58/paico/releases/download/media-assets/paico-demo-61s-16x9.mp4">
    <img src="./docs/assets/demo-poster.jpg" alt="观看 61 秒派派协作（PaiCo）产品演示视频" width="100%">
  </a>
  <br>
  <sub>61 秒产品演示视频（1080p MP4） · <a href="https://github.com/antu58/paico/releases/tag/media-assets">全部宣传与竖版短片</a></sub>
</p>

## 为什么选派派协作

- **各司其职的派派。** 为每个派派设定独立角色，它们各有自己的会话。你可以为它们装配推荐技能，也可以编写自己的技能。
- **共享项目，记住习惯。** 参与同一项目的派派共享项目背景；每个派派也有自己的长期记忆，能跨项目沿用你的偏好和做事习惯。
- **异步接力，关键决策由你拍板。** 派派可以相互交办，在原会话汇报结果。「需要你」汇集待确认事项，等你拍板。
- **让合适的设备做合适的事。** 在同一工作台调度 Mac 处理本地工作、GPU 主机承担重计算、Linux 服务器处理服务端任务。会话附件可跨端共享，文件也可以直发到已连接的电脑和移动设备。
- **每个账号一台云电脑。** 每个账号拥有一台由轻量容器隔离的云电脑。向导支持受控登录已安装的 Codex、Claude Code、Gemini CLI、Agy 等 CLI。对话与云电脑执行可分别选择模型，也可在网页或桌面端授权登录 GitHub。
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

要使用对话和云电脑执行功能，请[安装受支持的 CLI](./runtime/bot-runtime/README.md#用户登录目录与安装)，再按向导完成登录。

### 预览 Web 工作台

使用 Node.js 22 或更高版本，以示例数据运行工作台：

```sh
npm --prefix apps/web ci
VITE_MODE=preview npm --prefix apps/web run dev
```

打开 [localhost:5173](http://localhost:5173/)。

### 本地配置

连接自己的部署时，将 [`skiff.config.example.json`](./skiff.config.example.json) 复制为 `skiff.local.json`，设置 HTTPS 源站和公开安装标识。macOS、iOS／iPadOS 和 Android 的默认安装标识为 `com.paico.app`。详见[客户端配置与分发](./docs/okf/services/多端客户端形态.md#应用标识与分发)。

## 仓库结构

```text
apps/
  web/            React 网页应用、PWA 与运维台
  desktop/        Electron 外壳与本机执行桥接
  mobile/ios/     iPhone 与 iPad 的 SwiftUI 应用
  mobile/android/ Kotlin 与 Jetpack Compose 应用
server/           Go API、调度与 SSE 通知服务
node-runner/      电脑与云宿主的任务执行和文件传输
runtime/          派派对话运行时与受控 CLI 登录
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

Go 核心服务管理工作台状态并调度任务，独立通知服务通过 SSE 保持各端同步。对话运行时和设备执行器分别调用已安装的 CLI 完成对话和执行。

[`platform/`](./platform/) 下的五个 Go 模块提供公共服务。[`apps/web`](./apps/web/README.md#统一登录与运维台) 统一提供 Web 工作台、登录页、账号中心与运维台。

- [产品与架构知识包（OKF）](./docs/okf/index.md) · [系统架构](./docs/okf/decisions/架构选型与一期边界.md) · [设计规范](./DESIGN.md)
- [本机 Docker 部署](./deploy/local/README.md) · [HTTPS 部署](./deploy/dev/README.md) · [云端模型与受控登录](./docs/okf/services/云端模型与受控登录.md)
- 客户端指南：[Web](./apps/web/README.md) · [桌面](./apps/desktop/README.md) · [iOS／iPadOS](./apps/mobile/ios/README.md) · [Android](./apps/mobile/android/README.md)

## 许可证

派派协作以 [MIT 许可证](./LICENSE)开源。第三方组件遵循各自的许可证；内置推荐技能 [Video Shotcraft](./skills/recommended-seeds/video-shotcraft/SKILL.md) 遵循 [Apache-2.0](./skills/recommended-seeds/video-shotcraft/references/LICENSE-APACHE-2.0.txt)。
