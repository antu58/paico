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

> With PaiCo, you lead a dedicated team of specialized AI teammates. Each PaiCo takes a clear role with its own skills—understanding every project at hand, carrying your preferences across projects, collaborating with one another, and running real work directly across all your machines. You set the goal and make the calls; they take it from there.

<!-- Demo Video: If a GitHub user-attachments URL becomes available, replace the
     block below with that URL on its own line for native playback on GitHub. -->
<p align="center">
  <a href="https://github.com/antu58/paico/releases/download/media-assets/paico-demo-61s-16x9.mp4">
    <img src="./docs/assets/demo-poster.jpg" alt="Watch the 61-second PaiCo product demo" width="100%">
  </a>
  <br>
  <sub>61s Product Demo (1080p MP4) · <a href="https://github.com/antu58/paico/releases/tag/media-assets">All promo &amp; vertical clips</a></sub>
</p>

## Why PaiCo

- **A team of specialists.** Give each Pai a distinct role and its own conversations. Equip it with recommended skills or skills you write yourself.
- **Shared projects, lasting memory.** Pais working on the same project share its context. Each Pai also carries your preferences and working habits across projects in its own long-term memory.
- **Async handoffs, decisions in your hands.** Pais delegate work to one another and report back in the original conversation. The **Needs you** view brings approvals and decisions to you.
- **The right machine for each job.** Use one workspace to run local work on your Mac, compute-heavy jobs on a GPU workstation, and server tasks on Linux. Share conversation attachments across clients and send files directly to connected computers and mobile devices.
- **A cloud computer for every account.** Each account gets a lightweight, isolated cloud computer. Guided sign-in supports installed CLIs such as Codex, Claude Code, Gemini CLI, and Agy. Choose models separately for chat and cloud execution, and authorize GitHub from the web or desktop app.
- **One workspace across platforms.** Pick up conversations, projects, and approvals on Web/PWA, Electron desktop (including macOS), iOS/iPadOS, or Android. Connect a Pai to Feishu, WeCom, or a webhook, and ask it to schedule one-off or recurring work.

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

For chat and cloud execution, [install a supported CLI](./runtime/bot-runtime/README.md#用户登录目录与安装) and complete guided sign-in.

### Preview the web app

Run the workspace with sample data using Node.js 22 or newer:

```sh
npm --prefix apps/web ci
VITE_MODE=preview npm --prefix apps/web run dev
```

Open [localhost:5173](http://localhost:5173/).

<a name="本地配置"></a>

### Local client configuration

For your own deployment, copy [`skiff.config.example.json`](./skiff.config.example.json) to `skiff.local.json` and set your HTTPS origin and public application identifiers. The default installation ID for macOS, iOS/iPadOS, and Android is `com.paico.app`. See [client configuration and distribution](./docs/okf/services/多端客户端形态.md#应用标识与分发).

## Repository Structure

```text
apps/
  web/            React web app, PWA, and operations console
  desktop/        Electron shell and local execution bridge
  mobile/ios/     SwiftUI app for iPhone and iPad
  mobile/android/ Kotlin and Jetpack Compose app
server/           Go API, scheduler, and SSE notification service
node-runner/      Execution and file transfer for computers and cloud hosts
runtime/          Pai chat runtime and managed CLI sign-in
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

The Go core manages workspace state and dispatches tasks. A dedicated service keeps clients in sync over SSE. The chat runtime and device runner use installed CLIs for conversation and execution.

The five Go modules in [`platform/`](./platform/) provide shared services. [`apps/web`](./apps/web/README.md#统一登录与运维台) serves the web workspace, sign-in, account center, and operations console.

- [Product & architecture knowledge base (OKF)](./docs/okf/index.md) · [System architecture](./docs/okf/decisions/架构选型与一期边界.md) · [Design system](./DESIGN.md)
- [Local Docker](./deploy/local/README.md) · [HTTPS deployment](./deploy/dev/README.md) · [Cloud models & guided sign-in](./docs/okf/services/云端模型与受控登录.md)
- Client guides: [Web](./apps/web/README.md) · [Desktop](./apps/desktop/README.md) · [iOS / iPadOS](./apps/mobile/ios/README.md) · [Android](./apps/mobile/android/README.md)

## License

PaiCo is open source under the [MIT License](./LICENSE). Third-party components retain their respective licenses; the bundled recommended skill [Video Shotcraft](./skills/recommended-seeds/video-shotcraft/SKILL.md) is licensed under [Apache-2.0](./skills/recommended-seeds/video-shotcraft/references/LICENSE-APACHE-2.0.txt).
