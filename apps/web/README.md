# 派派协作 · Web / PWA

这是派派协作的浏览器工作台，也是桌面端共用的 React 界面。你可以在浏览器里与派派对话、管理任务和设备，也可以把它安装为 PWA。

## 三步运行

准备 Node.js 22 或更高版本，从仓库根目录开始。

1. **安装依赖**：`cd apps/web && npm ci`。
2. **选择数据源**：只看示例数据时执行 `export VITE_MODE=preview`。连接真实部署时改用以下命令，把示例换成自己的 HTTPS 源站；[本机服务栈](../../deploy/local/README.md)使用 `http://127.0.0.1:28130`。

   ```sh
   export VITE_MODE=remote VITE_API_BASE=/
   export VITE_GATEWAY_URL=https://gateway.example.org
   ```

3. **启动**：`npm run dev`，打开 <http://127.0.0.1:5173/>。改动环境变量后重启开发服务器。

## 客户端更新

「设置 → 更新」显示当前 Web 包版本。浏览器无法读取已安装客户端版本。手动检查时按通道读取同源 HTTPS 的 `/release/v1/public/apps/paico/releases`，每个通道最多取 1000 条。默认只查正式版，开启 Beta 后同时检查两个通道。同等版本与构建号优先正式版。只有与当前平台匹配的通用包可自动选中，其他架构由用户选择。点击下载后校验同源制品地址、大小和 SHA-256，再交给浏览器保存。离开更新页会取消未完成的网页下载。桌面端由主进程维护设置、通知和安装进度。

在 `apps/web` 单独验收。实拍脚本需要 Chrome、`apps/desktop` 的 Electron 和可由 Node 加载的 Playwright。脚本启动临时本地服务，使用独立用户目录、合成发布数据和桌面接口，输出目录默认为系统临时目录，可通过 `SKIFF_QA_DIR` 指定已有目录。

```sh
npm test -- src/api/browserUpdates.test.ts src/components/{SettingsDialog,NotificationCenter,LoginScreen}.test.tsx
npm test -- src/App.test.tsx -t 'central settings dialog|Updates from mobile Me|regular Web settings dialog|installed desktop version'
node src/components/Updates.audit.cjs
```

## 宿主协议隔离验收

在 `apps/web` 验证 Host v1 解析、记忆摘要、空工作台、新建派派、初始化、删除和设备权限。

认证后工作台先挂载，首份工作台快照返回前也能切页。仅顶层 `show_onboarding_guide: true` 可打开教学，设备接入不结束教学。浏览器支持添加设备，桌面端仅展示本机工具箱。设备就绪后点「新建派派」进入统一表单。子页返回不写入，主动关闭或完成调用 `PATCH /api/v1/workspace/onboarding`。跨端 `false` 立即收起，已提交的新建请求按回执独立跟踪。

启动和重连选测 `npm test -- src/App.test.tsx src/api/remote.test.ts -t 'desktop cold boot|desktop runner boot|remote browser silent SSO'`。执行下方界面回环时加 `--guide` 可只验教学和创建。真实预加载脚本另用 `node ../../tests/ui/devices/runner-reopen.audit.cjs`，先分别构建 Web 和桌面端，并将 `ELECTRON_PATH` 指向 Electron 可执行文件，沿用隔离截图目录。

派派生命周期选测 `npm test -- src/api/hostCommands.test.ts src/components/{HostSetup,HostAcquisition,ModelPicker}.test.tsx` 和 `npm test -- src/App.test.tsx -t 'hosted Pai|ambiguous creation|strong member deletion|granted acquisition|removes a Pai'`。下方界面回环覆盖可跳过引导、未配置设备拦截、同键重试、初始化失败恢复、先于回执的事件、最后一位派派删除和切号。详情仅显示授权范围内的记忆更新时间，摘要缺失时显示暂不可用。

```sh
npx vitest run src/api/host*.test.ts src/components/Host*.test.tsx src/api/{workspacePrivacy,notifications,deviceFiles}.test.ts
```

账号用量卡选测 `npm test -- src/components/AccountUsage.test.tsx src/components/HostExtensions.test.tsx`。检查未注册或未授权时没有占位，断流期间已挂载卡片保留显示并暂停新读取，切换周期、撤权和重新登录不会串用结果。

只改设备入口或首建预览时，选测 `npm test -- src/components/{HostSetup,HostAcquisition,HostDevices,HostExtensions}.test.tsx src/api/serviceWorker.test.ts` 和 `npm test -- src/App.test.tsx -t 'empty device list|authorized list banner|routes the list action|granted acquisition'`。检查浏览器引导第三行仅在注册并授权后显示，Electron 即使获权也不展示设备选择卡，设备操作随列表滚动至末尾，撤权后无占位。确认首建只展示本地静态图，取消拍照不提交头像。

设备离线选测 `npm test -- src/App.test.tsx src/components/HostDevices.test.tsx -t "shows one connection notice|offline shell, initial check|stream interruption|local permission error"`。核对宽窄屏只提示一次，单台离线、断网、断流和撤权各自独立，恢复后原位可用。

设备默认和派派对话模型选测 `npm test -- ModelPicker.test hostCommands.test hostSnapshot.test`。核对两个默认值分别保存、同名模型按来源区分、档位独立显隐，以及单派派覆盖的请求正文和版本头。下述实拍脚本加 `--models` 验证生效配置预选、档位翻译、改选保存、失效回退与空目录。

完整界面回环需要已安装的 Chrome、桌面端 Electron 和可由 Node 加载的 Playwright。先将 `SKIFF_QA_DIR` 设为当前任务新建的 `tests/.runs/` 子目录绝对路径。以下命令在该目录生成站点和截图，使用独立浏览器目录、本机临时端口、合成登录和模拟桌面 IPC，不需要个人凭据。

```sh
VITE_MODE=remote VITE_API_BASE="" npx vite build --outDir "$SKIFF_QA_DIR/site"
node src/components/HostWorkspace.audit.cjs
```

派派头像与会话顶栏选测在上述回环命令末尾追加 `--presence`，检查同一派派在线、离线、断流与恢复，覆盖消息、长名名片、侧栏和草稿。收展侧栏后首枚标签距中栏左边缘 8px，标签前不重复显示派派名，手机导航标题保留。另检查标签新建、切换、关闭及桌面拖窗区域。分组悬停、命中和键盘测试见[侧栏脚本](../../tests/ui/workspace/sidebar-pattern-b-browser.audit.cjs)，使用本机隔离预览。

## 搜索与空态验收

在 `apps/web` 选测 `npm test -- src/App.test.tsx -t 'global workspace search|river empties|empty device list'` 和 `npm test -- src/api/search.test.ts src/components/HostDevices.test.tsx`。核对已完成任务、加载失败、离线设备不会被当成新账号空列表。

按[搜索验收脚本](../../tests/ui/workspace/global-search-browser.audit.cjs)准备本机预览。用 `SKIFF_QA_MATRIX=chrome-light-zh-390` 选手机窄屏，用 `electron-dark-en-960` 选桌面小窗。检查筛选与关闭都在输入框上方，选中条件可撤销，打开历史消息再回到搜索时保留关键词和位置。

## 常用功能

Web 和 Electron 共用[会话时间线与停止契约](../../docs/okf/services/前台会话排队与打断.md)。发送时本地气泡即时显示文本和附件，按 `client_message_id` 与回执或事件补读合并。网络失败可原键重试或删除本地气泡，明确拒绝则恢复草稿。输入框的停止生成只中断当前回复；运行条的「全部停止」使用 `scope:"all"`，空闲时整条隐藏。记忆变更随系统消息保留在原会话，只显示添加、更正和移除的数量，不计未读或推送。

- 在「设备」查看本人电脑和服务器，点「＋」添加智能体或第三方工具。登录时可复制设备码并打开授权页，返回后自动检查。退出智能体用「··· → 退出登录」，无需卸载。
- 在派派「信息」查看宿主和可用的对话引擎。
- 在「信息」或创建派派时点击头像，选预设或调色、换饰品、拖动旋转。点「拍照」定格后可重拍，点「保存」才应用。新建时头像跟随表单提交。再次打开时保留颜色和饰品，视角回到默认机位。
- 在宽屏主导航或手机「我的 → 扩展」中，账号级 MCP 服务与技能并列。
- 自动同步系统时区，已建定时任务保留原时区。
- 搜索消息、会话和任务，按派派筛选。渠道只筛选消息和会话。用完整编号（如 T-005）查已完成或已取消的任务，关闭详情后回到原结果。用 ⌘K 或 Ctrl+K 回到搜索。
- 手机从「我的 → 任务」进入，宽屏从左侧「任务」进入。默认显示未完成的任务，可按编号或标题搜索。用筛选查看历史，重新打开后保留编号和动态。
- 给派派添加技能，接入飞书、企业微信或 Webhook。
- 选择在线设备接收文件，按设备能力打开终端或远程桌面。

## 统一登录与运维台

部署后从 `/` 登录工作台，使用管理员预先开通的账号。管理员从「账号中心 → 管理后台」进入 `/operations/`；未授权访问直接返回 404。管理后台请通过实际部署的网关访问。

桌面侧栏、手机运行明细与设备维护见[客户端契约](../../docs/okf/services/多端客户端形态.md)。

## 工作文件夹授权卡（766）

在 `apps/web` 执行 `npm test -- src/api/workspaceAction.test.ts src/components/NodeView.test.tsx src/api/remote.test.ts src/App.test.tsx -t 'folder grant|all paths|working folders|workspace action|dedicated workspace configuration'`。检查 20 项完整纯文本、异常字段、从任务定位原卡、版本与提交白名单、丢响应只回读，以及 Electron 编辑期间合并目录变化和清空。真实联调只用隔离账号和临时目录。异端同意后，保持桌面本机设备页打开，检查目录自动出现，撤销到最后一项时列表清空，拒绝或写入失败时不增加目录。

## 测试与构建

在 `apps/web/` 下执行：

```sh
npm run typecheck && npm test
VITE_MODE=remote VITE_API_BASE=/ VITE_GATEWAY_URL='' npm run build
```

头像编辑器由 Vite 从 `packages/jelly-avatar/editor.html` 原样打包，Web 和桌面共用，列表只显示静态图。改动头像后可在 `apps/web` 运行 `npm test -- src/api/avatars.test.ts src/App.test.tsx src/api/hostCommands.test.ts`。#730 写后回读用 `npm test -- src/api/remote.test.ts -t '730 avatar'`，核对 Web 和桌面收到 `bot.updated` 后只重读一次、不重复提交，换号或结果不符不报成功。用真实浏览器检查拍照、断网、重拍与取消时，按 [头像验收脚本](../../tests/ui/members/soft-avatars-browser.audit.cjs) 中的构建和运行说明操作。

生产构建默认连接同源网关，输出在 `dist/`。部署、回调和接口见[部署与统一登录](../../docs/okf/deployment/dev服务器部署与统一登录.md)和[服务接口](../../server/README.md)。
