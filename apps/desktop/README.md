# 派派协作（PaiCo） · Electron 桌面端

轻量 Electron 桌面外壳，100% 复用 `apps/web` 前端界面，并在本机托管 `node-runner` 执行器与使用云端托管模型的内置「默认 Agent」。窗口关闭默认隐藏至系统托盘，保持本机设备持续在线。

云电脑、电脑和服务器共用一份节点列表。节点详情中的默认执行智能体、模型与思考强度只用于本节点的 Worker。云电脑详情以三色条展示派派、任务和闲置空间，同时列出各段大小及总配额。 所有持久设备支持在详情更多菜单修改别名，清空恢复上报原名；临时浏览器不支持。Codex 智能体菜单可查询和兑换重置卡，额度随 SSE 同步。

平台管理台统一配置对话引擎、模型与思考强度；派派信息和输入区专注派派资料及交流，历史引擎切换标记仅保留在数据层。平台默认对话引擎暂不可用时提示稍后重试或联系管理员，设备页独立保留执行智能体配置。派派名称与简介只读展示，同行更多菜单打开居中编辑弹窗或删除确认；默认派派艾拉（Ella）不提供删除入口。头像选择格使用同心圆角与贴合图片的选中描边。顶部会话标签仅展示当前派派会话的状态、标题、渠道和关闭入口，无重复派派头像。

在「派派详情 → 信息 → 连接器」添加飞书（首次交互识别窗口，无需填写 chat_id）、企业微信智能机器人或自定义 Webhook。Webhook 可单独接收、单独发送或双向收发。会话列表和标签显示来源渠道。关闭标签后仍可从派派历史打开原会话，下一条飞书或企微消息会新开会话。

**对话侧栏（方案 B2）**：单行大头像（键鼠态 32px、触屏态 36px；24% 圆角、无边框、中性灰底）与 semibold 名称（键鼠态 14px、触屏态 14.5px）与「对话」标题左对齐，简介通过悬停提示与派派详情查看。各派派独立展开/折叠，无会话时点主行打开草稿；仅折叠且有可见快捷会话时，名称右侧显示轻数字，一级无聚合状态点或角标。右侧写信笔悬停或键盘聚焦时淡入，触屏常驻 44px 热区，点击不改变展开状态并复用草稿、聚焦输入框。展开区 1px 树线对准头像中轴，选中块位于树线右侧约 12px；普通已读行尾留白，仅执行中橙环、待处理红晕、完成未读绿点与侧栏顶栏 `+`、写信笔同轴。详情历史与顶部 Tab 保留状态圆环。实拍回归复用 [Web 侧栏测试](../web/test/sidebar-pattern-b-browser.audit.cjs)。

**新会话草稿**：已有会话输入按账号与会话保存在内存中。每个派派的新建入口复用一个草稿；即使为空或已经上传附件，仍可点派派或「草稿」标签切回。首条消息送达或关闭草稿后释放占用。未使用草稿关闭、退出账号或重启即丢弃，取消文件选择不创建会话；服务端保守隐藏无业务引用的历史纯空壳。详见[统一会话交互规则](../../docs/okf/services/多端客户端形态.md#统一工作台交互规则)。

回复期间可继续输入、管理附件及按 Enter 排队发送，Shift+Enter 换行。普通消息和转发消息排队时可取消或立即发送。转发消息标明渠道，协作来信标明发起派派，撤回从原协作卡片操作。停止生成会保留部分回复，设备任务和协作继续运行。

项目卡片显示最近两项活跃任务与关联动态，详情列出全部任务并可展开历史；点有来源的卡片直达对应派派的原会话。任务菜单可标记完成、取消和编辑标题/摘要；历史已完成或已取消任务可重新打开，保留原任务和动态。取消或重开 Task 不改变在途设备执行。独立动态单列，设备名称优先显示别名。项目详情支持一行设备用途备注的添加、编辑和清空；会话内工作台配置确认卡显示受影响派派，使用专用确认端点。四端均提供任务/动态、工作台配置确认和设备用途备注。输入框上方居中悬浮的全圆角状态胶囊可展开运行中会话和待确认事项。桌面端通过 SSE 工作台增量更新任务与消息；共享 Web 的 `memory.save.status` 瞬态记忆保存轻提示，不落盘、不进通知中心。项目与工作台的 Chrome/Electron 实拍回归复用 [共享 renderer 测试](../web/test/stage2-projects-browser.audit.cjs)。

左侧搜索图标、对话顶栏搜索按钮或 `Cmd+K`（macOS）/ `Ctrl+K`（Windows、Linux）打开全局搜索，按消息、会话、项目、派派及来源渠道筛选；上下键选择，Enter 打开，Esc 关闭。桌面端复用 Web 搜索实现，消息命中直达原会话并短暂描边定位（包含历史及关闭会话），项目命中打开原详情。预览可输入「飞书 release」验证跨派派和共享档案，跨主题、语言、窗口宽度的实拍回归由 `apps/web/test/global-search-browser.audit.cjs` 使用隔离用户数据目录执行。

## 开发与运行

```bash
# 在仓库根目录安装依赖
npm --prefix apps/web ci
npm --prefix apps/desktop ci

# 离线预览模式（Web 端口 5175）
VITE_MODE=preview npm --prefix apps/desktop run dev

# 连接本机网关
SKIFF_GATEWAY_URL=http://127.0.0.1:28130 SKIFF_OIDC_CLIENT_ID=skiff-local-cli npm --prefix apps/desktop run dev

# 生产模式启动与校验
VITE_MODE=remote VITE_API_BASE=/ npm --prefix apps/web run build
npm --prefix apps/desktop run start
npm --prefix apps/desktop run typecheck && npm --prefix apps/desktop run build && npm --prefix apps/desktop test
```

## macOS 本机应用

在 macOS 安装 Node.js、Go 和 Xcode Command Line Tools 后，在仓库根目录执行：

```bash
npm --prefix apps/desktop ci
npm --prefix apps/desktop run package:mac
open "apps/desktop/dist-app/派派协作.app"
```

打包命令重新编译 Web 生产静态包、桌面主进程、当前机器架构的 `node-runner`，并内置默认 Agent 的运行依赖。macOS Bundle ID 与 iOS/iPadOS 默认均为 `com.paico.app`。正式 macOS 分发采用 Developer ID Application 签名与公证（不走 Mac App Store），不启用 App Sandbox，以保留本机节点执行能力；Electron renderer 自身的安全沙箱不变。本机打包优先使用 Developer ID Application 或 Apple Development 证书，可用 `SKIFF_MAC_SIGN_IDENTITY` 指定证书 SHA-1 指纹。没有有效证书时回退到 ad-hoc 本机签名，本机打包不自动公证。中文系统显示「派派协作」，英文系统显示 `PaiCo`。开发时直接运行 Electron 可以显示派派协作图标，但 Dock 悬停名称和系统菜单栏以原生应用包名称为准。

退出旧的开发版桌面端后再打开新应用；两者共享设置和单实例锁。默认继续使用 `~/Library/Application Support/@skiff/desktop`；若已有配置只在历史 `Skiff` 目录中则继续使用该目录。正式签名的派派协作使用与证书绑定的独立 macOS 钥匙串身份。同一证书签名的旧桌面端从 `com.skiff.desktop` 首次升级至新 Bundle ID 时，在系统钥匙串弹窗选择「始终允许」即可免重新登录（会话仍须有效）；拒绝时无法解密恢复，但旧密文原样保留。旧开发态 Electron 会话不迁入正式签名存储；开发态和 ad-hoc 构建只在内存中保留当前运行的登录会话，退出后需要重新登录。

桌面与 Web 使用 M3（四形抱团收心零缺角）全平台官方规范定稿交付包 `v3.0.0`，静态兜底为浅色（`#F8F9FD`），支持外观切换时可显示深色（`#12141E`）。应用内品牌图标随当前应用主题切换；Dock、窗口和托盘图标随系统亮暗，不受应用主题影响。历史图标偏好不再生效。

macOS 打包需 Xcode 26 或更新工具链。`actool` 将传统 `AppIcon.appiconset` 和同名 Icon Composer 图层编入 `Assets.car`。后者使用 Any（浅色）和 Dark（深色）两组 1024×1024 不透明满铺原件 `icon-fullbleed-{light,dark}.png` 和同色底，由系统统一裁出圆角和留白。Finder、Spotlight 和台前调度使用原生图标时按系统图标外观显示，无须启动应用；旧系统可回退到浅色 `icon.icns`。运行中的 Dock 则使用 `icon-{light,dark}.png`：按系统亮暗实时切换。

传统图标集、ICNS 与运行时 PNG 采用 1024×1024 画布内居中 824×824 的 SwiftUI 原生 `RoundedRectangle(style: .continuous)` 连续曲率圆角轮廓、标准柔和底影，无亮外描边；Windows ICO 内嵌 16/24/32/48/64/128/256px 七档高清 PNG 帧；Linux 使用 512px 透明圆角 PNG。macOS 托盘保留单云耳 Template 剪影，由系统适配明暗；Windows / Linux 托盘与窗口使用同套浅色／深色图标。执行 `npm --prefix apps/desktop run icons:mac -- /path/to/skiff-app-icon-final` 按交付包 `manifest.json` 校验并同步 Web / PWA 与桌面图标原件；打包时整个 `assets` 目录随应用复制。

## 服务器与代理

开发启动和 `npm run package:mac` 按字段读取：环境变量（`SKIFF_GATEWAY_URL` / `SKIFF_OIDC_CLIENT_ID` / `SKIFF_APPLE_BUNDLE_ID`）优先于仓库根目录 `skiff.local.json`（`gateway_origin` / `oidc_client_id` / `apple_bundle_id`），默认 `https://paico.example.com`、`skiff-client`、`com.paico.app`。从[示例](../../skiff.config.example.json)复制后填写，无需改源码。网关仅填 HTTPS 源站；HTTP 限本机回环，未指定 Client ID 时使用 `skiff-local-cli`。

macOS 打包会同步更新应用和 Helper 的 Bundle ID、Web 构建参数，并把上述三个公开值写入 `Contents/Resources/skiff-build-config.json`。已安装应用使用包内网关、系统代理和 `/skiff/callback`，不接受运行时环境变量改写，不提供配置界面，也不读取历史 `server-settings.json`。更换目标后重新打包。

Electron 动态解析系统代理，跳过 loopback，代理端口不可用时直连；启动 runner 与执行完整本机 Agent 扫描均同步注入代理环境变量，即使启动时仅启用 Pi 也保留外部 Agent 的本机登录与代理环境。网关直连、Agent 走代理时，将网关主机加入 `NO_PROXY`（默认包含 localhost、127.0.0.1、::1）。托管 Pi 执行仍隔离外部 Agent 密钥。启动登录恢复与本机节点拉起和主界面彻底解耦：本地存在未失效加密凭据时断网也直接进入主界面，结合 `powerMonitor`（`resume`/`unlock-screen`）与网络恢复信号自动续签自愈；`startRunner` 走纯本地快扫并支持失败降级，不阻塞工作台打开。默认主题与语言均跟随系统，登录页面右上角即可切换语言。

代理回归测试会启动独立临时用户数据目录的 Electron，使用本地 HTTP/SOCKS5 测试代理与直连验证页面加载，不依赖 Clash 或线上服务。Linux 无图形会话时请通过 `xvfb-run -a npm --prefix apps/desktop test` 运行。

## 防止电脑休眠

系统托盘和「设置 → 本机设备」均可即时开启或关闭「防止电脑休眠」，勾选与生效状态实时同步。该设置默认关闭，保存在 Electron 应用数据目录的 `desktop-settings.json`（`preventSleep`），启动时恢复。开启后主进程使用 `powerSaveBlocker` 的 `prevent-app-suspension` 模式阻止系统自动休眠，保持本机节点与网络在线，允许显示器正常息屏；应用退出时释放电源锁。合盖、主动休眠及系统强制电源策略仍由操作系统决定。

## macOS 本机目录权限

「设置 → 本机设备 → 本机目录权限」可提前检查桌面、文稿、下载和当前挂载的可见外置卷。打开设置仅列出标准目录及挂载卷，并显示本次应用运行期间已检测的结果；不会自动读取受保护目录或触发 macOS 授权弹窗。点击单条「检查 / 授权」或「一键预授权」才会尝试读取目录（不返回文件名），批量检查按顺序等待每个系统弹窗。没有授权时可直接打开系统「文件与文件夹」；亦可直达「完全磁盘访问权限」。

检测结果不会写入磁盘，也不代表永久授权；修改系统权限后可点「重新检测」，重新启动应用后从「未检测」开始。未配置时仍由 macOS 按需请求相应权限，不设置应用目录白名单，不改变本机节点的执行范围。Windows/Linux 不显示该面板，独立 Web Preview 使用演示状态。

## 本机节点与内置默认 Agent

联调本地 `node-runner` 时，先编译 Go 执行器并指定路径启动桌面端：

```bash
mkdir -p /tmp/skiff-local-bin
go build -o /tmp/skiff-local-bin/node-runner ./node-runner
SKIFF_RUNNER_BINARY=/tmp/skiff-local-bin/node-runner SKIFF_GATEWAY_URL=http://127.0.0.1:28130 SKIFF_OIDC_CLIENT_ID=skiff-local-cli npm --prefix apps/desktop run dev
```

- **登录即节点**：真实登录后自动注册本机桌面节点并拉起内置 `node-runner`，支持通过设备页手动增删改外部 Agent（如本机自装 `pi`、`codex`、`claude`、`agy`、`zcode`）。
- **内置「默认 Agent」**：桌面节点自带受保护的「默认 Agent」（`Default Agent`，独立内置 Pi），登录派派协作并连接后，由服务端托管模型可用性决定就绪状态。推理复用派派协作登录 Bearer 访问服务端中转接口，服务端模型列表确定默认模型，节点详情可选择托管模型和思考强度。上游 API Key 永不出服务端。手动安装的外部 Agent 使用独立配置。
- **三大远程能力**：启动 runner 时透传 `SKIFF_RECEIVED_DIR`（默认系统下载目录，可在账号菜单的「文件接收目录」中修改或恢复，写入 desktop-settings.json 后重启本机 runner）、`SKIFF_VNC_ADDR`（默认 `127.0.0.1:5900`）与 `SKIFF_ENABLE_REMOTE_DESKTOP`（默认关闭，开启本机屏幕共享后按需启用）。

## 安全桥接与磁盘缓存

`main.ts` 启用 context isolation 与 sandbox，经 `preload.ts` 暴露受限的 `window.skiffDesktop` 接口（只读连接配置、本机目录授权、runner 配置、头像缓存、防休眠状态读取/切换/订阅）；主进程用 Electron `safeStorage` 加密保存当前服务器的滚动 refresh_token 与账号摘要，启动静默续签，提前两分钟单飞刷新并经私有 stdin 热更新 runner；主动登出清除加密会话，runner 配置文件不保存令牌，派派头像默认使用 Web renderer 共用的 24 款普通扁平派派与艾拉专属头像本地资源及无边框圆角方容器；普通派派选择器不含艾拉专属头像，艾拉可随时切回专属。WebGL 动态渲染能力保留供专用场景。本地资源加载失败时，匹配定稿扁平资产的服务端头像按 `avatar_filename` 校验后持久化缓存在应用数据目录，跨重启与端口变化直接复用。

- **对话中的本机文件**：在输入区用 `+` 原生选择或拖入文件、文件夹。PNG/JPEG/WebP/GIF 与粘贴截图照常上传供预览；其余文件只发送设备、绝对路径等信息，不上传原件、不占云附件空间。点击来自本机的历史卡片可在文件管理器中定位。
- **文件传输**：节点详情仅显示正在进行的文件收发、字节进度；成功/失败触发系统通知和瞬时应用提示，不保留传输历史。接收成功的系统通知可定位到授权接收目录内的文件。
- **外部 Agent**：仅本机节点详情显示添加入口，通过 runner 实时扫描五种外部 CLI，只有已检测且未登记的引擎可添加。
- **开关兼容**：本机设置只保留最近一次服务端 Agent 开关快照；同一登录身份的配置更新不重启 runner、不影响在途任务。设备端可按服务端派工动态使用启动时未列出的标准外部 CLI；真正切换登录身份仍先停止旧 runner。

## 消息推送

Electron 使用内置 Web renderer 的 network-base Desktop-Web SDK，以 `platform=desktop` / `channel=web_local` 登记设备；同源本地代理转发 `/push`，窗口可见且聚焦时发 20 秒活跃心跳，隐藏或关闭窗口停止，退出登录解绑。在线 SSE 关键提醒通过受限 IPC 调用主进程原生 Notification，点击恢复并聚焦窗口，通过深链进行权威会话读取；同会话前台抑制。Preview 不进行真实登记或系统推送。SDK 由本地源码随 renderer 构建，无私有 Git/SSH 依赖。


## 检查更新

托盘菜单依次为「打开派派协作」「防止电脑休眠」「检查更新」「退出派派协作」。应用内「设置 → 关于」和登录页也可检查更新；本机设备启停仍在「设备 → 本机设备」详情中。

主进程使用配置公网网关的 `/release/v1/public/apps/skiff/check` 公开接口，不使用账号令牌或 Cookie。当前版本来自应用包的 `version`，构建号来自包清单 `build_number`（未设置时为 0）；发布时应与发布平台的版本、构建号一致。固定 stable 渠道，按平台和架构选择兼容主安装包。启动后静默检查一次，手动检查始终反馈结果。

安装包只能从同源发布平台下载；主进程以发布接口返回的 SHA-256 与字节数校验，失败或取消删除临时文件，成功后保留系统临时目录中的安装包并允许用户打开。不会自动运行安装包；再次打开前复查完整性。无兼容文件但发布提供 HTTPS 外部下载页时，可在系统浏览器打开。

真实浏览器审计（需能解析 Playwright，安装 Google Chrome；使用隔离 Electron 配置与本地模拟发布服务）：
- `npm --prefix apps/web run build:preview`，随后 `npm --prefix apps/web run preview -- --port 41877 --strictPort`
- 另起终端 `VITE_MODE=remote VITE_API_BASE=/ npm --prefix apps/web run dev -- --port 41878 --strictPort`
- `npm --prefix apps/desktop run build`；设置 `SKIFF_AUDIT_SCREENSHOT_DIR` 后运行 `node apps/desktop/test/updater-browser.audit.cjs`。
