<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="./apps/web/public/icon-dark-192.png">
    <img src="./apps/web/public/icon-light-192.png" alt="PaiCo logo" width="88" height="88">
  </picture>
  <h1>PaiCo</h1>
  <p><strong>Your AI team, at work across your devices.</strong></p>
  <p>
    <a href="./LICENSE"><img src="https://img.shields.io/badge/License-MIT-5e6ad2" alt="MIT License"></a>
    <a href="./docs/okf/services/多端客户端形态.md"><img src="https://img.shields.io/badge/Apps-Web%20%C2%B7%20Desktop%20%C2%B7%20Mobile-555" alt="Web, desktop, and mobile apps"></a>
  </p>
  <p>English · <a href="./README.zh-CN.md" lang="zh-CN">简体中文</a></p>
</div>

> From your phone, ask a Pai to make a change and run tests on your computer. Review the results in the same conversation.

https://github.com/user-attachments/assets/d7915512-2bca-4181-a2a2-c8fc6f46c036

<p align="center"><sub>61s Product Demo (1080p) · <a href="https://github.com/antu58/paico/releases/tag/media-assets">Download full video &amp; vertical clips</a></sub></p>

## Why PaiCo

- **A team of specialists.** Give each Pai a distinct role and its own conversations. Equip it with recommended skills or ones you write yourself.
- **Shared projects, lasting memory.** Pais working on the same project share its context. Each Pai also remembers your preferences and working habits across projects through its own long-term memory.
- **[Tasks and activities](./docs/okf/data-models/个人工作台与项目模型.md#项目任务与动态).** Start without a project and link, move, or unlink the task later. Its number (e.g. `T-001`) stays the same. Track handoffs, device runs, and decisions together. Answer each request in the original conversation.
- **The right machine for each job.** Use a single workspace to run tasks locally on your Mac, compute-intensive jobs on a GPU workstation, and server-side tasks on Linux. Access conversation attachments across clients and send files directly to connected computers and mobile devices.
- **Choose models separately.** Administrators manage OAuth accounts, API keys and platform defaults. View or change the current chat provider, model, and thinking level in each Pai’s information panel. Adjustable models require a level. In **Devices → Cloud Computer**, check storage, enable agents, choose a default, and manage tools such as GitHub. Select an agent’s name to change its model and thinking level. Turning off all agents blocks new cloud tasks. Your isolated cloud computer runs Pi, or Agy for Google sign-in. Local jobs use your own CLI sign-ins and [approved folders](./node-runner/README.md#本机工作文件夹授权).
- **Manage remote MCP services alongside Skills.** Use the main navigation on wide screens or **Me → Extensions** on phones, even without a cloud computer. Clients sync the system time zone automatically; existing schedules keep their saved time zones.
- **Token Usage.** In Settings, review reported tokens by Pai, device and model for today or the last 7 or 30 days. Only administrators see cloud plan balances.
- **One workspace across platforms.** Pick up conversations, projects, and approvals on the web (including PWA), desktop (Electron), iOS/iPadOS, or Android. Connect a Pai to Feishu, WeCom, or a webhook, and schedule one-off or recurring tasks.

<a name="本机快速启动"></a>

## Quick Start

### Run the local stack

Use Git, Python 3, and Docker with Compose v2, BuildKit, and `volume-subpath` support. The stack builds from this repository and downloads public images and dependencies on the first build.

```sh
git clone https://github.com/antu58/paico
cd paico
./deploy/local/up.sh
curl -fsS http://127.0.0.1:28130/__gateway/readyz
```

- [Web workspace](http://127.0.0.1:28130/) — Sign in to PaiCo.
- [Operations](http://127.0.0.1:28130/operations/) — Sign in to the workspace as the [local administrator](./deploy/local/README.md), then choose **Account Center → Operations**. Guests, non-admins and disabled accounts receive HTTP 404, not a login redirect.
- [Local test inbox](http://127.0.0.1:28135/) — Retrieve email sign-in codes.

For chat and cloud execution, add a [provider](./docs/okf/services/云端模型与受控登录.md) in `/operations/` and set both system defaults. New users can start without a provider sign-in.

### Preview the web app

Run the workspace with sample data using Node.js 22 or newer:

```sh
npm --prefix apps/web ci
VITE_MODE=preview npm --prefix apps/web run dev
```

Open [127.0.0.1:5173](http://127.0.0.1:5173/).

<a name="本地配置"></a>

### Local client configuration

For your own deployment, copy [`skiff.config.example.json`](./skiff.config.example.json) to `skiff.local.json` and set your HTTPS origin and public application identifiers. The default installation ID for macOS, iOS/iPadOS, and Android is `com.paico.app`. See [client configuration and distribution](./docs/okf/services/多端客户端形态.md#应用标识与分发).

[Client updates](./docs/okf/services/多端客户端形态.md#登录前更新) require a click. Choose **Update and restart** on your computer, or use **Devices → … → Client update → Check and update** from another device. Requests from a Pai always require your confirmation.

## Repository Structure

```text
apps/
  web/            React web app, PWA, and operations console (@paico/web)
  desktop/        Electron shell and local execution bridge (@paico/desktop)
  mobile/ios/     SwiftUI app for iPhone and iPad (PaiCo.xcodeproj)
  mobile/android/ Kotlin and Jetpack Compose app (com.paico.mobile)
server/           Go API, scheduler, and SSE notification service
node-runner/      Execution and file transfer for computers and cloud hosts
runtime/          Pai chat runtime and managed CLI sign-in (paico-bot-runtime)
skills/           Built-in skills and recommended skill seeds
packages/         Shared protocols, libraries, and visual assets
platform/         Five bundled Go modules
  Identity/       Sign-in and account management
  gateway/        API gateway
  file-platform/  File storage and delivery
  event-platform/ Event tooling and broker setup
  push-platform/  Push notifications
deploy/           Local and HTTPS Docker Compose deployments
docs/okf/         Product, architecture, and deployment knowledge base
```

## Architecture & Docs

```mermaid
flowchart LR
    client["Clients: Web / Desktop / iOS / Android"]
    subgraph cloud["Cloud (self-hostable)"]
        core["Control plane: access and dispatch"]
        pai["Pai: chat and planning"]
        sandbox["Isolated cloud computer (optional)"]
        core <--> pai
        core <--> sandbox
    end
    local["Your computer: lightweight runner and project files"]
    client <-->|Messages and approvals| core
    core <-->|Jobs and results| local
```

| Question | Cloud | Your computer |
| --- | --- | --- |
| Who handles a request? | A Pai plans the work. The control plane checks permissions and dispatches it. | A lightweight `node-runner` connects out to pick up jobs. |
| Where does code run? | Choose the cloud computer to work in an isolated workspace for your account. | Choose your computer to use its project files, tools, and CLI sign-ins. |
| Is my repo uploaded? | PaiCo receives messages, referenced file paths, progress, and result summaries. | Connecting does not upload your repo. Your CLI may send code snippets to its model provider. |
| Where do files go? | Chat images are stored in the cloud. Other files from Web and mobile go to the cloud computer by default. | You can send those files directly to an online computer instead. Desktop references local non-image files and folders by path and metadata only. |

Read [DESIGN.md](./DESIGN.md) and reuse the platform Design Tokens when developing or reviewing UI and UX.

- [Product & architecture knowledge base (OKF)](./docs/okf/index.md) · [System architecture](./docs/okf/decisions/架构选型与一期边界.md) · [Design system](./DESIGN.md) · [PaiCo design skill](./skills/recommended-seeds/paico-design/SKILL.md)
- [Local Docker](./deploy/local/README.md) · [HTTPS deployment](./deploy/dev/README.md) · [Cloud providers & model defaults](./docs/okf/services/云端模型与受控登录.md)
- Client guides: [Web](./apps/web/README.md) · [Desktop](./apps/desktop/README.md) · [Mobile](./apps/mobile/README.md) · [iOS / iPadOS](./apps/mobile/ios/README.md) · [Android](./apps/mobile/android/README.md)

## License

PaiCo is open source under the [MIT License](./LICENSE). Third-party components retain their respective licenses; the bundled recommended skill [Video Shotcraft](./skills/recommended-seeds/video-shotcraft/SKILL.md) is licensed under [Apache-2.0](./skills/recommended-seeds/video-shotcraft/references/LICENSE-APACHE-2.0.txt).
