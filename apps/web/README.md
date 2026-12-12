# 派派协作（PaiCo） · Web / PWA

基于 React + TypeScript + Vite + Tailwind CSS 的共享前端底座，同时服务于浏览器 Web、手机 PWA 与 Electron 桌面端，视觉统一遵循根目录 [DESIGN.md](../../DESIGN.md)（Linear 深浅双主题体系）。

在「派派详情 → 信息 → 连接器」添加飞书（首次交互识别窗口，无需填写 chat_id）、企业微信智能机器人或自定义 Webhook。Webhook 可单独接收、单独发送或双向收发。会话列表和标签显示来源渠道。关闭标签后仍可从派派历史打开原会话，下一条飞书或企微消息会新开会话。

## 本地开发与构建

```bash
cd apps/web
npm ci

# 连接本地网关（需先启动 deploy/local/up.sh）
VITE_MODE=remote VITE_API_BASE=/ VITE_GATEWAY_URL=http://127.0.0.1:28130 npm run dev

# 离线预览模式（无需后端即可体验全部界面交互）
VITE_MODE=preview npm run dev
```

默认开发地址：<http://127.0.0.1:5173>（本机开发收件箱：<http://127.0.0.1:28135>）。

```bash
npm run typecheck
npm test

# 真实网关生产构建与预览
VITE_MODE=remote VITE_API_BASE=/ VITE_GATEWAY_URL=http://127.0.0.1:28130 npm run build
VITE_GATEWAY_URL=http://127.0.0.1:28130 npm run preview

# 独立离线预览构建
VITE_MODE=preview npm run build
```

生产部署支持路径前缀（默认 `/`），例如 `VITE_MODE=remote VITE_BASE_PATH=/skiff/ VITE_API_BASE=/ VITE_OIDC_CLIENT_ID=skiff-client npm run build`。静态站须为 `/skiff/callback` 提供 SPA 回退；HTTPS 同源反代 `/api`、`/oauth2`、`POST /login`、`/login/codes`、`/notifications` 与 `/ws` 至网关，`/login/` 与 `/account/` 保留统一身份页面；`/skiff/operations/` 优先代理至运维静态服务，PWA Service Worker 不接管运维及回调路径。远程模式默认展示邮箱验证码登录，也可切换到手机号登录。手机号登录与账号中心的绑定、换绑均可搜索国家或地区区号。登录仍通过 Authorization Code + PKCE 兑换资源绑定令牌，保留旧回调路由。登录页右上角仅提供语言切换（跟随系统 / 简体中文 / English），登录后可从账号菜单进入设置，切换语言和主题。页面内品牌图标随当前应用主题切换；浏览器标签页图标默认浅色，随系统亮暗实时切换，不受应用主题影响。PWA 安装和 Apple Touch 图标仍提供官方浅色回退。历史图标偏好不再生效。主题与语言默认跟随系统；Web 使用同源网关，Electron 使用[打包时的网关](../desktop/README.md#服务器与代理)与系统代理。预览模式不依赖真实账号。见 [dev 部署](../../deploy/dev/README.md)。

## 公开下载页

`/skiff/download` 与 `/skiff/download/` 使用 Vite 独立入口 `download/index.html`，在本机默认前缀下为 `/download/`。页面不加载工作台身份初始化或 Service Worker，自动跟随浏览器深浅主题，复用品牌图标、普通 24 款扁平头像及艾拉专属紫色云耳；首屏模拟工作台采用方案 B2 对话侧栏（大头像单行、折叠轻数字、中轴树线、已读留白及三态关注标记）；交互预览只修改浏览器内存中的示例状态。

进入页面时匿名读取 `/release/v1/public/apps/skiff/check`（含平台、架构、通道、`current_version=0.0.0` 与 `current_build=0`）。在运维台 `/skiff/operations/#release-panel` 发布或撤回版本，访客下次加载自动获取实际版本、链接、包体积和校验信息。未发布或请求失败不会生成下载链接。可用渠道的二维码在浏览器内生成。

静态发布清单 [release-manifest.json](src/download/release-manifest.json) 的 `schemaVersion` 为 1，`overrides` 默认留空（以发布服务为准）。确认外部商店或正式安装包有效后，可按目标 ID 设置显式 HTTPS 覆盖：

| 目标 ID | 对应渠道 |
| --- | --- |
| `mac-arm` / `mac-x64` | macOS Apple Silicon / Intel |
| `win-x64` / `win-arm` | Windows x64 / ARM64 |
| `android` | Android ARM64 APK |
| `ios-stable` / `ipados-stable` | App Store |
| `ios-beta` / `ipados-beta` | TestFlight |

每项为对象，必填 `url`，可选 `version`、`filename`、`size_bytes`、`sha256`、`sha512`。iOS/iPadOS 仅接受对应官方 App Store / TestFlight 域名。移除覆盖项即可恢复动态发布结果；静态清单变更需要重新构建 Web。相关契约见 [公开下载页](../../docs/okf/services/公开下载页.md)。Chrome 验收脚本为 `test/download-browser.audit.cjs`，通过 `SKIFF_QA_URL`、`SKIFF_QA_DIR` 指定地址和截图目录；`SKIFF_QA_FIXTURE=1` 仅用于本机模拟已发布包。

## 设备第三方工具

Web 与桌面在云电脑、桌面电脑和服务器详情中共用「第三方工具」专栏。GitHub 支持未安装提示、登录和带确认的断开。登录时在本机浏览器打开 GitHub 官方授权页并输入设备码；离开设备页、关闭弹窗或窗口隐藏时取消待授权会话。只在弹窗内短时查询当前会话，列表通过 `node.updated` 跨端同步。授权材料不写入工作台、本地存储或通知。

离线预览中云电脑初始已登录，研发 Mac 可模拟登录，Linux Server 展示未安装。模拟会话在内存中完成，不访问 GitHub。验收可运行 `npm test -- src/components/DeviceToolsSection.test.tsx`。

## 核心体验与能力

- **自适应多端布局**：桌面与 iPad（≥768px）采用对话三栏工作台与可折叠派派详情；手机竖屏（<768px）采用底部「对话 / 项目 / 设备 / 搜索 / 我的」五栏导航；支持深色/浅色/跟随系统与中英文即时切换。
- **个人工作台与实时同步**：登录后通过 `GET /api/v1/workspace` 拉取全量快照，并经 `GET /notifications/stream`（Bearer SSE）毫秒级同步新设备登录加节点、设备删除重登、项目/项目组、派派、会话与文件传输变更；完整接口契约见 [server/README.md](../../server/README.md)。
- **全局搜索**：桌面端通过左侧放大镜或 `Cmd+K` / `Ctrl+K`、手机端通过底部导航栏「搜索」Tab 打开搜索面板，按消息、会话、项目及派派、来源渠道筛选；上下键选择，Enter 打开，Esc 关闭。查询去首尾空白后按 1–200 Unicode 码点验证，225ms 防抖并取消旧请求；调用 `GET /api/v1/search`，按服务端分组计数和码点区间渲染纯文本高亮。点击消息直接打开原派派会话并短暂描边定位，包含超过 24 小时及已关闭的连接器会话；项目与项目组直接打开原详情。命中已移除时刷新搜索结果。预览可用「飞书 release」体验含 emoji 的历史会话、分组筛选及共享档案。
- **独立派派与会话（方案 B2）**：艾拉（Ella）置顶，一级大头像与名称单行左对齐（桌面 32px / 14px semibold，窄屏与触屏 36px / 14.5px semibold；头像 24% 圆角、无边框、中性灰底），简介可悬停查看及在派派详情编辑。折叠且有可见快捷会话时名称右侧显示轻数字，一级不显示聚合状态点与角标。独立展开/折叠，无会话时点主行打开草稿；写信笔在鼠标悬停/键盘聚焦时淡入、触屏常驻 44px 热区，独立点击打开或复用草稿并聚焦输入框。展开区 1px 淡树线对准头像中轴，选中块位于树线右侧约 12px；普通已读行尾留白，仅执行中旋转橙环、待你处理红点外晕、完成未读绿点与写信笔及顶栏最右操作同轴（Web 折叠按钮，Electron/手机 `+`）。详情历史与顶部会话 Tab 保留状态圆环；普通已读仅保留最近 24 小时，未读、需要你、进行中始终优先显示。一句话新建派派。
- **新会话草稿**：已有会话输入按账号与会话保存在内存中。每个派派的新建入口复用一个草稿；即使为空或已经上传附件，仍可点派派或「草稿」标签切回。首条消息送达或关闭草稿后释放占用。未使用草稿关闭、退出账号或重启即丢弃，取消文件选择不创建会话；服务端保守隐藏无业务引用的历史纯空壳。详见[统一会话交互规则](../../docs/okf/services/多端客户端形态.md#统一工作台交互规则)。

- **连发与停止**：回复生成中仍可输入、添加附件和 Enter 发送（Shift+Enter 换行）；默认排队，可取消或立即发送以打断当前回复。停止保留已生成内容并显示「已停止」，不影响后台设备任务和协作。队列随 SSE 实时同步。
- **对话附件**：网页用 `+` 多选、拖入文件或粘贴截图。PNG/JPEG/WebP/GIF 仍可预览、识图；非图片由「设置 → 通用 → 文件上传默认接收设备」决定去向。云电脑接收至 `/uploads/<session_id>/` 并计入 Worker 空间；实体电脑走 WebRTC 直传。失败只在输入区提示，不改用其他设备。消息引用对应设备和路径，移除引用不会删除原件。桌面本机文件和目录直接发路径。
- **项目网格**：按创建时间混排独立项目与项目组，卡片展示不变编号、名称、简介、关联派派和两项未完成任务（执行和待处理优先）；项目详情按「进行中 / 待处理」和「计划中」分组，可新建计划、开始执行、取消或展开历史任务。项目页切换「任务」查看跨项目列表，按状态、任务编号、标题或项目过滤。全局搜索输入完整 `T-001` 可定位任务（含历史）。任务标题前显示永久编号，Task ID 是卡片主键，点击带来源的卡片直达派派原会话。设备执行、协作和待确认以「动态」嵌套展示，独立活跃动态单列。活跃任务菜单可标记完成、取消或编辑标题/摘要；已完成或已取消的历史任务可通过更多菜单重新打开（原任务 ID、摘要和动态保留，状态回到进行中，清除结项时间）。取消或重新打开 Task 均不改变设备执行状态。SSE task.updated/project.updated 驱动增量同步，历史按需查询。可关联已有派派并填写职责描述、添加或编辑设备的一句话用途备注（200 字以内，可清空）、编辑共享 Markdown 信息、移入移出组、合并或升级项目组；关联/新建/解绑的会话确认卡片由服务端原子处理。
- **会话来源与状态**：协作来信标明发起派派，撤回从原协作卡片操作。转发消息标明渠道，排队时可立即发送或取消。输入框上方的全圆角状态胶囊居中悬浮排列，点击可查看当前会话运行中的设备任务及等待回执的协作，或查看待确认事项。同账号 SSE 瞬态事件 `memory.save.status` 按会话在输入区上方展示轻量胶囊提示（「正在保存记忆…」/「已保存记忆」，3 秒自动淡出、90 秒超时兜底，不持久化且不进通知中心）；预览模式支持 `?preview_memory_save=saving|saved` 验证样式。
- **会话决策**：无独立事项导航，待决策项目、组、节点与事项卡片均在对应派派会话内处理，未读与需要你承接提醒。工作台配置确认卡识别 workspace_action，显示受影响派派，通过专用 workspace-action 端点确认或取消；配置失效显示已失效，设备执行冲突保留待确认卡。
- **扁平派派头像**：24 款普通扁平派派与艾拉专属头像由 Vite 直接从 `packages/flat-avatars/` 打包；列表和消息使用 256px PNG，详情及选择器使用 SVG，512px PNG 为备用。普通派派可选 24 款；艾拉可使用专属头像并切换其他 24 款，再切回专属。默认/选中行灰阶底色、24% 圆角、无边框、无内边距。失败时仅使用校验匹配的扁平服务端文件或包内默认头像；原 `packages/soft-avatars/` 与 WebGL 渲染器保留，不进入首屏预缓存。
- **云电脑模型**：个人模式首次配置依次登录智能体、选择对话模型、选择执行模型，随后打开已有的艾拉欢迎会话。以后在「设备 → 云电脑」调整两种模型、添加或移除智能体；移除最后一个需确认。平台模式只显示生效模型。物理设备仍可配置本节点的默认执行智能体及其模型和思考强度。见[云端模型与受控登录](../../docs/okf/services/云端模型与受控登录.md)。
- **三大设备能力**：支持向在线真实客户端节点发起 WebRTC 点对点文件发送、`xterm.js` 实时远程终端与 `noVNC` 应急远程桌面，并可配置已有节点智能体。

图标资产与桌面端共用 M3 四形抱团收心全平台官方规范定稿交付包 `v3.0.0`。应用内 SVG 使用 SwiftUI 原生连续曲率圆角轮廓；PWA 清单分别声明 192/512px `any`（透明圆角 RGBA）和 `maskable`（不透明 RGB，主体位于 80% 安全圆内），Apple Touch 使用 180px 不透明 RGB。Service Worker 外壳缓存为 `skiff-shell-v15`，预缓存上述图标与透明扁平头像，激活时清理旧版本外壳缓存，不接管运维、公开下载页、回调或鉴权 API。从仓库根目录执行 `npm --prefix apps/desktop run icons:mac -- /path/to/skiff-app-icon-final`，按 `manifest.json` 校验并同步 SVG、PNG、PWA 与 Favicon；运维台 Favicon 按 [运维叠加层](../../deploy/operations-overlay/README.md) 同步。

## 端到端验收

`src/api/auth.test.ts` 和 `test/lock-url-browser.audit.js` 的网关夹具默认使用 `https://paico.example.com`，可用 `SKIFF_GATEWAY_URL` 覆盖；这不会更改生产 Web 的同源策略。

运维入口与浏览器 SSO 故障隔离：按 `/skiff/` remote 模式构建后，在可解析 Playwright 的 Node 环境运行 `node apps/web/test/operations-entry-browser.audit.cjs`；使用独立 Chrome 上下文和模拟 Identity，不接触真实账号，断言管理员入口、普通账号隐藏、宽窄屏中英文深浅主题及 401 不退出派派协作。

macOS 本机目录权限面板的真实 Chrome 视觉与交互回归见 [folder-permissions-browser.audit.cjs](test/folder-permissions-browser.audit.cjs)。构建 Preview 后启动隔离预览服务（端口 41879），设置 `SKIFF_QA_DIR` 为临时截图目录，在能解析 Playwright 的 Node 环境执行脚本；注入 macOS 桌面模拟桥接，覆盖深浅主题、中英文、宽屏及最小桌面窗口，不触发真实系统权限弹窗。

全局搜索的 Chrome / Electron 交互与视觉回归使用 `apps/web/test/global-search-browser.audit.cjs`，在隔离的预览环境运行。例如从仓库根目录启动 `VITE_MODE=preview npm --prefix apps/web run dev -- --port 45381 --strictPort`，构建桌面端，以能解析 Playwright 的 Node 环境执行脚本。在 `SKIFF_QA_DIR` 指定目录归档双主题、双语言和宽窄视口截图。

对话侧栏的 Chrome / Electron 双主题及触屏实拍回归可复用隔离 Preview 服务，在可解析 Playwright 的 Node 环境运行 `SKIFF_QA_URL=http://127.0.0.1:45381/ node apps/web/test/sidebar-pattern-b-browser.audit.cjs`；按需设置 `SKIFF_QA_DIR` 保存截图；[B2 场景验收](test/sidebar-b2-scenes-browser.audit.cjs)覆盖空旷/繁忙、桌面/手机、双主题及下载页。

云电脑离线预览支持 `?previewCloud=onboarding`（首登）、`?previewCloud=personal`（已配置）、`?previewCloud=platform`（平台统一）、`?previewCloud=empty`（未安装）。回调流程可输入 `preview-code`；不连接授权供应商，模拟登录与模型选择只保存在当前页面内存中。以能解析 Playwright 的 Node 环境运行 [user-cloud-browser.audit.cjs](test/user-cloud-browser.audit.cjs)，指定本地 `SKIFF_QA_URL` 和临时截图目录 `SKIFF_QA_DIR`，验证 Chrome 宽窄屏、双主题和中英文。

除 `npm run typecheck` 与 `npm test` 外，可在启动 remote-mode 前端服务后运行浏览器端到端验收脚本：`deploy/local/verify_projects_browser.py`、`deploy/local/verify_nodes_browser.py` 与 `deploy/local/verify_notifications_browser.py`。

- **文件传输**：节点详情只显示活跃收发、进度，成功/失败用瞬时 Toast，无历史和独立文件页。纯 Web 通过 SSE 注册仅在线临时浏览器设备，无接收或执行能力；传输不占云空间，不做 TURN 或云端文件中转。可通过构建变量 `VITE_STUN_URLS`（逗号分隔）配置 STUN。
- 云电脑、电脑和服务器共用一份节点列表。节点详情中的默认执行智能体、模型与思考强度只用于本节点的 Worker。云电脑详情以三色条展示派派、任务和闲置空间，同时列出各段大小及总配额。 所有持久设备支持在详情更多菜单修改别名，清空恢复上报原名；临时浏览器不支持。Codex 智能体菜单可查询和兑换重置卡，额度随 SSE 同步。节点更多菜单按设备能力提供文件传输、终端、远程桌面和删除入口。在线电脑和服务器展示硬件负载。智能体卡片按模型展示配额，Electron 本机节点支持启停和管理智能体。
- 派派信息和输入区专注派派资料及交流，历史引擎切换标记保留在数据层。派派名称与简介只读展示，同行更多菜单打开居中编辑弹窗或删除确认；默认派派艾拉（Ella）不提供删除入口。头像选择格使用同心圆角与贴合图片的选中描边。顶部会话标签仅展示当前派派会话的状态、标题、渠道和关闭入口，无重复派派头像。
- **登录续签**：派派协作专用公开客户端采用独立 30 天闲置续期（新登录的授权）；浏览器持久化服务器绑定的 refresh_token 与过期时间；提前两分钟单飞续期、REST/SSE 401 重试，凭据明确失效才回登录，主动登出清理并调用身份服务。真实远程 Web 在登录态恢复、切回可见前台与 refresh_token 兑换成功时，非阻塞调用同源 `POST /oauth2/browser-session` 延续统一 12 小时 Identity Cookie 会话（10 秒超时、并发合并、成功后节流 5 分钟，隐藏页、Electron 与 Preview 跳过；明确返回 401 时重新登录，其他失败保留应用登录态）。业务列表由 SSE 驱动，等价快照保留原状态引用。
- **添加 Agent**：仅 Electron 查看自身节点时展示实时扫描入口；纯 Web 可修改已有智能体的模型、思考档位、默认执行选择，删除本机或服务器的外部智能体；不提供添加或本机扫描清单。

- **项目与工作台回归**：四端均提供任务/动态、工作台配置确认及设备用途备注界面。隔离 Preview 内置同会话跨项目并行任务、嵌套与独立动态、历史任务、确认/取消卡和用途备注。真实 Chrome/Electron 深浅色、中英文的隔离 Preview 回归入口为 [stage2-projects-browser.audit.cjs](test/stage2-projects-browser.audit.cjs)，使用本地预览地址与独立测试用户目录。任务编号与计划操作的 Chrome 回归入口为 [task-codes-browser.audit.cjs](test/task-codes-browser.audit.cjs)，使用 `playwright-core` 和本地 `SKIFF_QA_URL`。历史任务重新打开的定向回归入口为 [task-reopen-browser.audit.cjs](test/task-reopen-browser.audit.cjs)，覆盖真实 Chrome 宽窄屏及 Electron 的深浅主题、中英文。
- **运维入口**：真实 Web 的账号中心根据 Identity 个人资料的 `is_admin=true` 展示运维控制台链接，打开 `/skiff/operations/`；普通账号、Electron、Preview 无此入口。管理权限由 Identity 与运维服务独立校验。

## 消息推送

远程登录后通过本地 network-base Push SDK 注册稳定的 `web_local` 设备（`platform=web`），使用现有派派协作 Access Token 访问同源 `/push`。页面可见且聚焦时每 20 秒报告活跃心跳，切后台或关闭停止；退出登录显式解绑。在线 SSE 的关键提醒使用 Web Notification（权限由用户手势申请），窗口已聚焦且正在查看同一会话时不重复通知。点击后校验派派与会话归属、拉取最新历史并导航，目标失效返回对话首页。Preview 不注册、不发送心跳、不弹真实推送。

SDK 来源为 `third_party/network-base-push-desktop-web`（`hoewo/network-base@227d669`），`src/vendor/network-base-push` 是本地源码投影，供现有只复制 Web 目录的 Docker 构建使用，无私有 Git 依赖。


## 客户端更新

桌面壳内的 Web 界面在「设置 → 关于」及登录页展示当前版本与「检查更新」，托盘触发同一个更新弹窗。启动静默检查仅在发现更新时显示提示；强制更新不能关闭。安装包的下载、取消、进度、完整性校验及打开操作通过桌面主进程完成。独立浏览器中不展示桌面安装包更新入口，随服务端页面部署刷新。

`npm run build:preview` 显式生成本地预览构建；`npm run preview` 可用于 Chrome 显示及自动化验收。

设备页只展示真实启用的外部 CLI，空列表可从管理入口扫描或启用。模型及思考强度来自设备探测。云端个人模式先受控登录，再分别选择对话与执行模型；平台统一模式只显示生效配置。
