# 派派协作 · 桌面端

桌面端用 Electron 打开与 Web 相同的工作台，还能把这台电脑接入派派协作。登录后，轻量执行器 `node-runner` 可以在本地工程里运行任务，让你从手机查看结果、确认操作。

宽屏导航依次是搜索、对话、设备、任务、技能、MCP 服务。按 ⌘K 或 Ctrl+K 搜索消息、会话和任务。输入完整 T 编号可查看已完成或已取消的任务，关闭详情后回到原搜索位置。

桌面既是客户端，也是本人派派的宿主。登录后在「设备」安装并登录托管智能体，选择就绪宿主创建首派。账号级 MCP 服务与技能并列。

主进程以网关和认证的 `user_id` 选择独立目录。节点身份、宿主状态、缓存、接收设置和配置提示随账号恢复。关闭窗口后本机设备继续运行。选择托盘或菜单栏「退出派派协作」会停止本机工作并等待执行器进程树退出。主进程异常退出时，直属执行器也会停止。控制连接暂时断开允许重连；附着无父管道的旧实例时，由临时管道监测主进程消失，断连后退出也只重新认证并停止原实例。仅版本交接等待排空，不能用任务空闲或网络注销作退出条件；退出登录、切换账号、撤销设备授权或手动停止会结束本机执行，不删除本地派派。托管登录使用账号目录下的 `cli-home`，Codex 使用其中的 `.codex`，不导入系统用户的 `~/.codex`。应用内分区不能隔离同一操作系统用户主动授予的共享文件、浏览器或系统凭据；多人共机请使用独立系统账号。

会话使用 Web 的[发送和重试逻辑](../../docs/okf/services/前台会话排队与打断.md)。尚未确认的消息保留本机文件引用，重试复用原发送键和附件，不重新选择或上传文件。

## 三步运行

准备 Node.js 22.12+ 和 Go 1.26，从仓库根目录执行。

1. **安装依赖**：`npm --prefix apps/web ci && npm --prefix apps/desktop ci`。
2. **设置地址**：`cp -n skiff.config.example.json skiff.local.json`。填写 HTTPS 源站 `gateway_origin`、公开客户端标识 `oidc_client_id` 和可选的 `apple_bundle_id`。请勿提交本机配置。
3. **编译执行器并启动桌面端**：

   ```sh
   go build -o ./build/node-runner ./node-runner
   SKIFF_RUNNER_BINARY="$PWD/build/node-runner" npm --prefix apps/desktop run dev
   ```

只看界面可跳过配置和编译，直接执行 `VITE_MODE=preview npm --prefix apps/desktop run dev`。连接[本机服务栈](../../deploy/local/README.md)时，在第 3 步启动前设置 `export SKIFF_GATEWAY_URL=http://127.0.0.1:28130 SKIFF_OIDC_CLIENT_ID=skiff-local-cli`。

## 常用功能

- 本地和远程更新均只从签名应用内置的 HTTPS 源站取包，检查 SHA-256、版本和签名。主人可从其他设备手动发起，派派发起时须逐次在原卡确认。设备在线更新时，执行程序摘要、版本和构建号须匹配。排空中的旧实例只完成在途工作，退出后再启动目标实例。桌面只在当前控制连接有效、未撤权、未排空且已取得 Core 注册代次时确认健康。
- 安装助手先等旧主进程退出，最多约 30 秒。新主进程启动后，macOS 最多检查 450 次，间隔 200 毫秒，Windows 使用 90 秒截止时间。排空和重连共用这段窗口。只有收到新进程自身的健康回执才清除备份，超时则恢复旧版。长任务可能使更新回退，待设备空闲后可重试。
- macOS 更新包须与已安装应用同团队且签名证书一致。Windows 正式更新包须先用同一发布证书签名 PaiCo.exe 和 resources/node-runner.exe，再对整个程序目录生成 SHA-256 文件目录（`New-FileCatalog -CatalogVersion 2.0`），将同证书签名的目录文件放入 `resources/paico.cat` 后压缩。未签名的便携构建不接受原位替换。
- 启动时和每隔 4 小时匿名检查版本，不下载更新包。「设置 → 更新」可主动检查，默认只查正式版。开启「接收 Beta 版更新」后同时查两条渠道，版本号优先、同版比较构建号，两者相同优先正式版。关闭后不会降级。登录页、通知中心、设置、菜单和托盘共用检查结果。开发环境、未签名便携版或缺少匹配 ZIP 时只提供官网手动下载。
- 页面无法打开时，从 macOS 应用菜单或 macOS / Windows 托盘选择「检查更新…」。点击系统更新通知也会打开原生更新框。强制更新仍须手动确认；检查或安装失败可重试或[前往官网下载](../../docs/okf/services/多端客户端形态.md#登录前更新)。

- 新手首聊可选「配置本机」，也可稍后从「设备」继续。安装、更新与登录使用[本机托管工具箱](../../node-runner/README.md#本机托管工具箱)，没有可用智能体时电脑仍可上线。
- 在实体电脑详情点「智能体」旁的「＋」安装新工具。进度显示在智能体列表，失败后可从「＋」重试。从「第三方工具 → ＋」添加 GitHub。环境变量等分组的说明见标题旁的「？」。
- 设备详情右上角「··· → 客户端更新 → 检查并更新」可更新目标电脑，智能体行尾「···」可更新、退出登录、卸载或查看 Codex 重置卡。有更新时对应入口显示紫蓝小点。
- 实体电脑与个人服务器按设备运行账号的系统权限原地执行。`local_path` 可为绝对路径或 `~/` 路径；省略时在 `PAICO_WORKSPACES_DIR`（默认 `~/.paico/workspaces`）下按 `task_id` 创建独立空目录，同任务复用；无任务才按 `worker_id` 分配。解析目录自身的软链后直接启动，不扫描目录树、不复制或回写。修改立即生效，停止只中断进程并清理运行器私有状态，不回滚用户文件。
- 桌面客户端在「设备 → 本机 → 存储空间 → ⋯」查看技能缓存容量，确认后清理未使用的缓存。仅本机 Mac 在存储下方显示「macOS 系统权限」。按账号、设备和位置保留最近检查结果，未知卷身份不复用历史。只有主动检查才可能触发系统询问，实际访问仍由系统授权。
- 附件发到当前派派所在的电脑，离线时不改投。同机只引用原件，跨机保存托管副本。文件夹只支持同机引用。
- 处理目录访问请求、接收直传文件，或从其他设备打开本机终端。

## 工作台与本机执行

桌面端复用 [Web 会话视图](../web/README.md#常用功能)，共享消息排序与会话内记忆更新提示。「全部停止」由 Core 按会话执行，不停止本机节点服务。界面定稿按[聊天顶部与活动](../../DESIGN.md#聊天顶部与活动)区分设备、协作与待发队列。

主进程通过 [page-server.ts](src/page-server.ts) 启动应用级回环服务，提供 Web 页面并转发 API 和 SSE。服务按请求读取网关与代理设置，生产环境仅允许同源终端和远程桌面会话升级 WebSocket。设备执行仍由 Core 调度 `node-runner`。

## 测试与打包

```sh
npm --prefix apps/desktop run typecheck && npm --prefix apps/desktop test
# 仅测更新：双通道竞争、切换竞态、设置和菜单、通知、HTTP 426、签名与官网兜底、校验和替换回滚
npm --prefix apps/desktop run build && node --test apps/desktop/test/{app-updater,native-updates,account-agent-ipc}.test.cjs
# macOS，需 Xcode 26 或更新版本
npm --prefix apps/desktop run package:mac
open "apps/desktop/dist-app/派派协作.app"
```

打包会编译 Web、Electron 和本机架构的执行器，并写入网关配置。改地址后重新打包。无证书时仅做本机临时签名；正式分发使用 Developer ID 签名并另行公证。签名身份仅在本机指定。

### macOS 分发

按锁文件安装依赖，使用原生 Electron、官方独立版 Node.js 24 和 Go。打包会复制 Node 可执行文件，不支持依赖外部 libnode 的构建。用 `SKIFF_MAC_SIGN_IDENTITY` 指定发布团队的 Developer ID Application 证书指纹。

```sh
# 签名并生成 ZIP，不提交公证
npm --prefix apps/desktop run package:mac -- --distribution
# 仅在获准提交 Apple 且 PAICO_NOTARY_PROFILE 已指定本机 notarytool 钥匙串配置时运行
npm --prefix apps/desktop run package:mac -- --notarize
```

分别设置 `PAICO_MAC_ARCH=x64` 和 `PAICO_MAC_ARCH=arm64` 生成两套包，默认使用当前 Node 架构。交叉构建核对目标 Electron 和 Node 的 SHA-256，按目标架构编译执行器。分发应用位于 `apps/desktop/dist-app/<arch>/派派协作.app`，ZIP 默认写入 `apps/desktop/release/signed/`，公证、装订票据和 Gatekeeper 检查通过后重新归档到 `apps/desktop/release/notarized/`。可用 `PAICO_RELEASE_DIR` 覆盖 ZIP 目录。

用 `node --test apps/desktop/test/mac-signing.test.cjs` 验证身份选择和错误配置。用系统归档实用工具解压后，为同一命令设置目标 `PAICO_MAC_ARCH`、ZIP 绝对路径 `PAICO_TEST_MAC_ZIP` 和应用绝对路径 `PAICO_TEST_MAC_APP`，复验框架元数据、架构和签名。仅本机架构执行 Node 和 Electron 自检；发布前还要在对应 Mac 上验证启动和设备执行。

在 Python 3.11+ 虚拟环境安装 `dmgbuild==2.0.0`。从仓库根目录执行 `python apps/desktop/scripts/package-dmg.py "$app" "$dmg"`，输入为复验后的解压应用，输出为待独立签名、公证和装订的镜像。只读挂载，核对 700 × 460 窗口、普通和 Retina 拖拽指引、Applications 链接、签名及票据。

### Windows x64 免安装版

在 macOS、Linux 或 Windows 上完成前两步，另备 Python 3（Windows 用 `python`，其余用 `python3`），执行：

```sh
npm --prefix apps/desktop run package:win
```

打包从官方 ICO 原图生成小尺寸 32 位位图和 256px PNG，把浅色图标写入主程序并逐帧回读。窗口使用随系统切换的 ICO，托盘使用专用彩色图标，左上角品牌使用本地 Web 的浅深 SVG。打包后可用 `node --test apps/desktop/test/{app-icon,package-win,runner-profile}.test.cjs` 复核生成逻辑与账号隔离。

默认生成 `apps/desktop/release/PaiCo-<version>-Windows-x64.zip`，可用 `PAICO_RELEASE_DIR` 和 `PAICO_PACKAGE_VERSION` 指定输出目录和文件名中的版本。完整解压后运行 `PaiCo/PaiCo.exe`。此包未做发布者签名，Windows 可能显示 SmartScreen 提示。

应用隔离、分发和设备权限见[客户端契约](../../docs/okf/services/多端客户端形态.md)与[设备执行器](../../docs/okf/services/设备节点与Agent执行器.md)。
