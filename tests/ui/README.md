# 单动作与定点截图

从根目录执行。先按[变更影响](../../TESTING.md)选业务脚本，局部改动只运行目标平台、视口和状态。预览和拦截只验交互，后端写入、真实问答另按[接口选测](../api/README.md)核对。改公共组件补代表调用方，不用全量后过滤截图。新增高频路径或修复问题时，在原脚本增加可独立选择的断言和失败反例。

## 消息发送失败与重发（710）

仅用隔离夹具。Web 和 Electron 预览运行 `node tests/ui/chat/chat-queue-browser.audit.cjs resend`，实拍中英深浅、键盘取消、重发和新草稿。正式 Web 构建按 [回环脚本](workspace/workspace-live-browser.audit.cjs) 文件头准备，用 `SKIFF_QA_OUTBOX_ONLY=1` 或 `SKIFF_QA_DRAFT_ONLY=1` 各跑一次。Web 单测选 `npm --prefix apps/web test -- src/App.test.tsx src/api/remote.test.ts -t '710 |chat reply|keeps failed sends|queues real rows'`。

Apple 选 `PaiCoUITests/test710ResendConfirmation`、`PaiCoTests/testOptimisticOutboxNativeScreens` 和 `ChatReplyTests/testRetryAndAdmission`。Android 选 `UnusedSessionUiTest#optimisticSendFailureRetryAndTargetedRefresh`、`ChatReplyUiTest#retrySameIntent` 和 `LocalChatTurnsTest`。手机和平板分别核对红色感叹号与气泡中心对齐、确认框、取消、断线重连不自发、同键单次重发。宿主离线用合成 409 验证，实际服务准入需另验。

精确对账选 Web 的 `710 reads only the matching admission` 和 `710 never replays`，Apple 的 `ChatReplyTests/test710KeyLookupAndLegacyPaging` 和 `test710ChatDoesNotReplayOn401`，Android 的 `LocalChatTurnsTest.exactAdmissionAndLegacyPaging`、`AuthRenewalTest.rejectedChatDoesNotRefreshAndReplay`、`ChatReplyUiTest#lostReceipt`。检查原会话原键、忽略过滤的旧服务、游标重复、空结果、404 和 401。只读查询和分页参数互斥，不得触发聊天 POST。

## 聊天中展开的执行卡（813）

用下文的本机 Vite 预览和隔离桌面环境运行 `node tests/ui/chat/first-person-cards.audit.cjs --actions`，设置 `SKIFF_QA_DIR` 指向本轮截图目录，`ONLY=web|narrow|electron` 可单选。检查详情和停止同高、分隔、键盘焦点、按压、窄屏大字换行、详情任务号和停止对象。用 `npm --prefix apps/web test -- src/components/Handoff.test.tsx` 核对停止防重、状态更新、收到的协作和无操作卡片。

原生隔离预览选 `PaiCoUITests/PaiCoUITests/testExecutionCardActions` 与 `ReferenceReceiptUiTest#executionCardActions`，手机和平板检查展开后的两处触区、详情和停止。只用合成消息。

## 手机对话运行状态

用隔离预览和下文的 Playwright 环境执行 `node tests/ui/chat/chat-queue-browser.audit.cjs running`。设 `SKIFF_QA_SURFACE=chrome` 或 `electron` 可单选。检查两组活动、草稿引用、选区、滚动位置、逐项停止和宽窄切换。窄窗口 Electron 仍用浮层。触控跳转另选 `tests/ui/tasks/task-return-browser.audit.cjs`。

iPhone 与 iPad 选 `PaiCoUITests/testCurrentConversationWorkAndBlankTap`、`testActivityControls`。Android 选 `RunningBookmarkUiTest#lightEnglish`、`MemorySaveHintUiTest#activityControls`，手机横屏另选 `RunningBookmarkUiTest#rotatePhoneSheet`。

## Web / Electron

使用真实 Chrome，提供能解析 Playwright 的 `NODE_PATH`。按脚本头启动本机隔离预览并设置 `SKIFF_QA_URL`；Electron 另需已构建的桌面端及依赖。脚本使用独立上下文和临时用户目录。

```sh
python3 tests/run.py ui/mcp/mcp-browser.audit.cjs chrome dark refresh
python3 tests/run.py ui/chat/session-switch-browser.audit.cjs mobile light temporary-chat
```

后三项为 `chrome|mobile|electron`、`light|dark`、动作。`mobile` 是窄屏 Chrome，不是原生端。单条需命中一个场景和一张图，不能同时传 `SKIFF_QA_TARGET`。

| 页面 | 动作与必要断言 |
| --- | --- |
| [MCP](mcp/mcp-browser.audit.cjs) | `retry` 断线后重试为空；`add` 拒绝本机地址、不外发；`refresh` 失败保留旧工具、重试清除过期提示；`toggle` 版本与关闭状态；`delete` 二次确认后列表移除 |
| [会话与模型](chat/session-switch-browser.audit.cjs) | `chat` 只显示当前会话正文；`info` 信息只读；`temporary-chat` 连点不重复落库；`device-model` 设备的模型与思考选项 |

仅需整个模块时，省略后三项。例如 `SKIFF_QA_TARGET=electron python3 tests/run.py ui/mcp/mcp-browser.audit.cjs`；同时省略目标平台才是该脚本原完整矩阵。旧[空态布局](workspace/empty-center-browser.audit.cjs)按 `SKIFF_QA_CASE=web-light-zh-390` 筛视口，仍覆盖多个空态，不是单动作。无精确入口时先拆目标或定点手测，不传猜测参数。`python3 -B -m unittest discover -s tests/ui -p test_selection.py` 检查空选、错选和零命中。

## 设备密钥

构建 Web 和桌面端，设置 `NODE_PATH` 解析 Playwright，`ELECTRON_PATH` 指向桌面依赖的 Electron 可执行文件。运行 `DEVICE_CASE=phone-dark python3 tests/run.py ui/devices/device-secrets.audit.cjs`。可选 `chrome|phone|tablet|electron` 配 `light|dark`，省略则跑全部八组。可用 `DEVICE_LANG=zh` 或 `DEVICE_LANG=en` 单独选语言。使用正式渲染代码、模拟工作台、桌面隔离预加载与合成样本，验证账号菜单、MCP 认证头、设备变量的确认与掩码、同名和空白拦截、失败、待确认及离线。禁止开启请求记录和调试追踪。

## 连续复制与顶部提示

先用 `VITE_MODE=preview npm --prefix apps/web run dev -- --host 127.0.0.1 --port 4664 --strictPort` 启动预览。按上文准备 Playwright，桌面先跑 `npm --prefix apps/desktop run build`。每次选 `chrome|electron` 和 `light|dark` 各一项。

```sh
SKIFF_QA_URL=http://127.0.0.1:4664/ python3 tests/run.py ui/chat/repeat-copy.audit.cjs chrome light
SKIFF_QA_URL=http://127.0.0.1:4664/ python3 tests/run.py ui/chat/repeat-copy.audit.cjs electron dark
```

浅色中文、深色英文，Chrome 深色用窄屏。独立用户目录和内存剪贴板只验应用行为。双方正文和代码块连点三次，中间覆盖后读回原文，失败再试。检查一条提示、上沿不动、点击穿透、选区、草稿和引用。移动端仅用隔离包，Apple 使用独立命名剪贴板，Android 注入测试剪贴板。设备工具和凭据另选 `DeviceToolsUiTest#repeatGitHubCodeCopy`、`MemberConnectorsUiTest#repeatWebhookCopy`、`Stage3ScreenshotUiTest#repeatCreatedTokenCopy`。不打开厂商网页，不读写人工剪贴板。

## 消息引用与待答

按下节构建，使用[引用驱动](../../apps/web/src/components/ChatReply.audit.cjs)的回环样例。单选平台、主题、宽度、语言和动作，核对完整用例名、通过 1、跳过 0 与截图。

```sh
python3 tests/run.py ui/chat/reply.audit.cjs chrome light 390 zh question
python3 tests/run.py ui/chat/reply.audit.cjs electron dark 1152 en retry
```

- `race` 核对连点五次只有一次 POST、即时清稿、灰态锁定和 SSE 先于 HTTP；`receipt` 核对丢回执、按键查到回答但增量仍中断时原问题消退。Android `ChatReplyUiTest#pendingLight` / `#pendingDark` 加验 `files/ready.png`、`files/locked.png`；Apple `ChatReplyTests/testEarlyAdmissionKeepsNewDraft` 保证同文新稿不被迟到回执清除。
- `question` 核对「需要你」胶囊显示待答状态、问题底部「回复 / Reply」替换箭头、点击引用、桌面键盘与取消保稿、确认后回跳。原生选 Apple `testReplyDraftLight` / `testReplyDraftDark` 和 Android `ChatReplyUiTest#pendingLight` / `#pendingDark`，Android 查看 `files/pending.png`、`files/answered.png`。
- 换末项：`plain` 普通发送不消待答，`cycle` 逐问定位，`lost` 丢回执，`conflict` 抢答保稿，`boundary` 不代授权或资源操作，`legacy` 旧卡。
- [iOS 隔离命令](../../apps/mobile/ios/PaiCoTests/PaiCoTests.swift)单选 `PaiCoUITests/PaiCoUITests/testReplyDraftLight`（草稿、点击区、双向回跳）或 `testReplyHistory`；[Android](../../apps/mobile/android/app/src/androidTest/java/com/paico/mobile/ChatReplyUiTest.kt) 单选 `ChatReplyUiTest#cycleAndLocate` 或 `#retrySameIntent`，核对各 1 项。
- iPad 侧栏选 `PaiCoUITests/PaiCoUITests/testSidebarAlwaysVisibleComposeAndStatusAlignment`：标题、加号、折叠从左到右垂直居中，按钮热区至少 44 × 44 pt 且不重叠；点加号打开新建派派，写信笔与四种会话状态同列。折展与横竖屏切换另选 `testChatSidebarAndTabTargets`。
- 移动端侧栏与消息操作单选 Apple `PaiCoUITests/PaiCoUITests/testMessageTimestamps`、`testReplyToPai` 或 `testReplyToSelf`，Android `ChatReplyUiTest#timestampsLight` 或 `#timestampsDark`。平板核对带来源的会话与普通行等高、草稿保留，宽窄屏核对两侧复制和回复互不重叠、已发引用只显示一行摘要且可点回原文。Android 截图在隔离包的 `files/timestamps.png` 和 `files/sent-short.png`。
- 跨日单测选 Apple `PaiCoTests/PaiCoTests/testLocalMessageDates` 或 Android `WorkerCancellationTest.localMessageDates`。本地今天只显示时间，其他日加月日，跨年再加年。另在午夜保持会话打开、切后台后返回，各验一次日期刷新。
- 上述合成响应不证明真实落库。服务事务、重放和设备恢复见[选测](../../TESTING.md)，真实续轮按 [Q-4](../api/README.md#dev-定向问答) 单独授权验证。

## 消息资源

[Web / Electron 驱动](../../apps/web/src/components/MessageResource.audit.cjs)自带回环预览，无需 `SKIFF_QA_URL`。按上文准备 Chrome、Playwright 和依赖，先构建 Web，测 Electron 再构建桌面端。每次指定 `chrome|electron light|dark 组/动作`，核对完整动作名、通过 1、跳过 0；操作前后可有多张截图。

```sh
VITE_MODE=remote VITE_API_BASE=/ npm --prefix apps/web run build
npm --prefix apps/desktop run build
python3 tests/run.py ui/chat/message-resource.audit.cjs chrome light transfer/retry
python3 tests/run.py ui/chat/message-resource.audit.cjs electron dark artifact/version
```

样例分别验移动只重试失败项且重新确认、恶意 SVG 仅展示源码。联调另开终端运行 [`sh server/test-message-resources.sh preview`](../../server/README.md#消息资源)，把本次 `Synthetic message snapshot` 完整回环 URL 导出为 `RESOURCE_SNAPSHOT`。仅用合成身份和文件，每次写操作使用新实例。核对外层脚本退出码和临时容器回收；预览不含真实登录、通知链路，也不替代 `sh server/test-message-resources.sh test`。

- 同一入口换为 `live/download`（逐字节比对）、`live/version`（旧版源码）、`live/partial`（部分失败）或 `live/move`（二次确认、原卡完成，通知为模拟）。
- [iOS](../../apps/mobile/ios/PaiCoTests/MessageResourceTests.swift) 按文件头单选 `testMoveRetryThenConfirm` 或联调 `testLoopbackDownload`、`testLoopbackVersion`、`testLoopbackCancel`。核对原卡取消后 rev 增大且读回一致。
- [Android](../../apps/mobile/android/app/src/androidTest/java/com/paico/mobile/MessageResourceUiTest.kt) 按文件头单选 `retryMove`、`switchVersion` 或联调 `fixtureDownload`、`fixtureCancel`，核对保存长度与原卡更新，撤销本次端口转发。鉴权请求、旧 rev 冲突与回读见 [JVM 联调](../../apps/mobile/android/app/src/test/java/com/paico/mobile/MessageResourcePreviewTest.kt)。

## 原生与视觉

- [iOS / iPadOS](../../apps/mobile/ios/README.md#签名与测试)：选一个现有目标，`-only-testing:PaiCoUITests/MCPServersUITests/testAddFormDarkEnglish` 验空表单不可提交；`testEmptyLightChinese` 验空态；`testManagement` 保留双主题流程。看 xcresult 实际方法和附件。
- [Android](../../apps/mobile/android/README.md#定向截图)：使用独立测试包、唯一设备和新 `runId`；`McpUiTest#retryEmptyLightChinese` 验重试次数与空态，`McpUiTest#addFormDarkEnglish` 验保存禁用。按类或方法运行，不用旧截图补命中。
- 自动断言和视觉分别验收。核对实际通过名称、数量、无跳过，再查看当次目标图的主题、文案、截断、浮层边界与控件状态。原生选择器即便退出 0，零命中也不通过。截图只留在本轮记录目录。

### 本机新手提示与智能体帮助

从根目录构建正式 Web 和桌面端，无需启动服务或设置预览开关。设置 `NODE_PATH` 让 Node 能解析 Playwright，`ELECTRON_PATH` 指向桌面依赖的 Electron 可执行文件。使用本机已安装的 Chrome。

```sh
npm --prefix apps/web run build && npm --prefix apps/desktop run build
OUT=$(python3 tests/run.py --start) || exit 1
SKIFF_QA_DIR="$OUT/browser" node tests/ui/devices/local-setup.audit.cjs
SKIFF_QA_DIR="$OUT/folders" node tests/ui/devices/folder-permissions-browser.audit.cjs
SKIFF_QA_DIR="$OUT/installs" node tests/ui/devices/desktop-installs.audit.cjs
SKIFF_QA_DIR="$OUT/help" node tests/ui/devices/section-help.audit.cjs
SKIFF_QA_DIR="$OUT/reopen" node tests/ui/devices/runner-reopen.audit.cjs
```

设备详情智能体菜单（829）可单跑 `SKIFF_QA_DIR="$OUT/agent-menu" node tests/ui/devices/desktop-installs.audit.cjs --agent-menu`。在 Chrome 和 Electron 检查「… → 禁用」后从「＋ → … → 启用」恢复同一智能体，断言没有调用安装或退出登录。失败重试和防重复选 `NodeView.test.tsx -t "managed activation"`。原生隔离预览选 `DeviceToolsUITests/testManagedAgentMenu` 和 `ManageAgentsUiTest#managedCLI`。

桌面智能体启用（697、734）可单跑第三个脚本，检查工具箱清单、零发现请求、前台自动核实、启用按钮、进度、失败重试、待登录、空态、重启活跃任务及普通 Web 对照。首次电脑引导另在 apps/web 下运行 `SKIFF_QA_DIR="$OUT" node src/components/HostSetup.audit.cjs`，核对中英文启用与登录按钮、窄屏边界。组件选测 `npm --prefix apps/web test -- src/components/NodeView.test.tsx -t "697|667|managed CLI"`，临时目录假工具、假安装源和并发清理用 `go test -race -count=1 ./node-runner -run "^Test(DesktopToolbox|ManagedCLI|ConnectTwoStageRegisterAndHeartbeat)"`。启动和本机身份隔离用 `node --test apps/desktop/test/{runner-config-ipc,account-agent-ipc}.test.cjs`。

桌面零智能体重开（734）可单跑 runner-reopen。使用同一隔离目录重开真实 Electron，模拟账号、接口、事件流和启动 IPC，核对连续注册冲突、重复点击、等待连接、超时、切号、退出登录、设备页重试和 Chrome 网页对照。单测选跑 `npm --prefix apps/web test -- src/api/remote.test.ts src/App.test.tsx -t "desktop runner boot|desktop cold boot"`。

设备标题帮助（700）可单跑第四个脚本。检查工作文件夹、智能体、第三方工具各有一个问号。核对热区、键盘操作、焦点返回、浮层边界和权限及连接请求没有增加。原生端单选 Apple `test667AgentHelp`、Android `NodeScreenUiTest#agentHelp667`。

工作文件夹与 macOS 系统权限（692）可单跑第二个脚本。确认进入、折叠和刷新没有目录访问请求，点击单项后只检查对应位置，系统允许访问不改变工作文件夹。Chrome 模拟 Mac 与 Windows 桌面桥，Electron 使用正式 preload 和合成 IPC 返回值。

浏览器使用临时存储，拦截请求，读取本地正式构建并返回合成业务数据。Electron 测试外壳使用独立目录、真实 preload 与偏好存储函数，重启时更换端口。验收首屏、关闭跳过、直接发送、草稿、恢复前台、弹层切号、重启、旧会话、离线、从设备继续、问号键盘操作和浮层边界。工作文件夹使用正式组件，模拟多选、取消、失败重试、失效和移除返回值。不运行正式主进程、访问个人凭据或调用系统目录选择器。模拟结果不能证明真实授权、工具安装、登录或派工成功。

## 任务与历史搜索

用独立测试目录和真实 Chrome，`NODE_PATH` 指向安装 Playwright 的目录，`SKIFF_QA_URL` 指向回环预览，先构建桌面端。以下脚本均可通过 `python3 tests/run.py ui/目录/脚本` 单独运行。

- `tasks/task-layout.audit.cjs` 核对深浅宽窄、任务分组计数、长标题、键盘和详情边界。`tasks/task-lifecycle.audit.cjs` 验编辑、结项、设备独立执行及技能确认原卡。`tasks/task-reopen-browser.audit.cjs` 验重开和动态。
- `workspace/global-search-browser.audit.cjs` 验消息、会话、任务筛选、空态、历史编号、摘录高亮和返回。`workspace/mobile-touch-browser.audit.cjs` 验手机扩展与菜单热区。
- `workspace/workspace-live-browser.audit.cjs` 用远程构建搭配本地模拟网关，`SKIFF_QA_TASKS_ONLY=1` 单测两个窗口对同一任务的实时更新、缺域保留和空域清除。
- `tasks/verify_tasks_browser.py` 需要独占的完整本机栈、登录和设备夹具，`SKIFF_WEB_URL` 指向该栈的远程模式网页。`quota/verify_quota_browser.py` 单独检查账号准入。`quota/quota-group-browser.audit.cjs` 在 Vite 预览下用 Host v1 夹具检查额度分组、窗口、提示浮层和设备操作。
