# 派派协作 · iOS / iPadOS

Xcode 将 `PaiCo/` 和 `Application/` 编进同一应用。前者提供公共视图、语义色和资源，后者必须提供一个 `AppEdition`，负责当前目标的工作台路径和功能注册。测试夹具放在 `ApplicationTests/`。聊天头像和形象编辑共用随包模型，列表只显示静态照片。

这是用 SwiftUI 编写的 iPhone 和 iPad 客户端，支持 iOS / iPadOS 17 及以上。你可以在手机上确认电脑发来的操作请求，也可以在 iPad 上查看任务、会话和设备。

## 三步运行

在装有 Xcode 和 Python 3 的 Mac 上，从仓库根目录执行。首次构建需要联网下载 Swift Package 依赖。

1. **配置网关**：`cp -n skiff.config.example.json skiff.local.json`。在文件中设置 `gateway_origin`（设备可访问的 HTTPS 源站）和 `apple_bundle_id`（默认 `com.paico.app`）。
2. **首次导入**：`python3 apps/mobile/ios/scripts/import-local-config.py`。脚本只创建一次 `apps/mobile/ios/Config/Local.xcconfig`，不会覆盖它。以后直接编辑该文件，地址写成 `SKIFF_GATEWAY_ORIGIN = https:/$()/gateway.example.org`，然后重新构建。
3. **启动**：`open apps/mobile/ios/PaiCo.xcodeproj`。选择 **PaiCo** 和已有模拟器，按 ⌘R 登录。只看示例数据时，可跳过前两步，在 Debug Scheme 的启动参数中加入 `--preview`。

发布构建可在 `Config/Local.xcconfig` 或构建参数中设置 `PAICO_APP_STORE_ID`（纯数字）和 `PAICO_TESTFLIGHT_INVITE_CODE`（区分大小写）。正式版只接受与该 ID 匹配的 App Store 详情页，Beta 版只接受与邀请码匹配的 TestFlight 链接。未配置、链接缺失或不匹配时，提示链接不可用并提供网关下载页。

## 常用功能

下列[界面定稿](../../../DESIGN.md#聊天顶部与活动)用于验收，具体入口以所用构建为准。派派信息仍可从更多菜单拍照。

- 邀请码模式下，新用户完成身份验证后会看到「输入邀请码完成注册」。从 `skiff://login?invite=…` 打开 App 时会预填邀请码。已有账号直接登录。在「账号中心 → 我的邀请码」可领取个人码、复制分享链接和查看邀请记录。
- 启动时匿名检查更新，定稿从「关于 → 派派协作」主动检查。默认只查正式版。开启「接收 Beta 版更新」后同时查正式版与 Beta 版，先比较版本号，再比较构建号，相同时优先正式版。登录前可直接前往商店或下载页，登录后可在通知中心查看。必须更新时，可从升级页打开[官网下载页](../../../docs/okf/services/多端客户端形态.md#登录前更新)。

- 从列表点派派进入主会话，下方按最近消息列至多四个进行中话题。聊天空闲点头像进会话，右下新建，末尾进独立已归档页。话题和归档行只占一行，返回保留位置与草稿。忙时点头像或「进行中」胶囊查看设备与协作，待发队列留在输入框上方。
- 派派信息定稿点详情头像拍照，添加用同色纯加号配「新建」。绑定或更换手机号从账号中心手机号行进入。设备列表顶栏只留标题。
- iPhone 从聊天右上「···」进派派信息，iPad 宽窗用侧栏按钮。主会话里的拆分建议可先改标题，确认后会打开新话题，也可以留在主会话。
- 搜索消息、会话和任务，支持范围和派派筛选。渠道仅筛选消息与会话。输入完整任务编号（如 t-001）可以直达已完成或已取消的任务，返回时保留筛选和阅读位置。
- iPhone 和 iPad 窄窗按定稿从「我的 → 扩展 → 任务」进入列表，iPad 宽窗直接点左栏「任务」。有待办时，手机任务行显示「待你处理」。新建任务后可以暂不分派。在任务详情中查看动态，回到原会话逐卡确认。重新打开任务保留原编号。
- 开通云电脑后，可在设备详情查看个人云空间、设置默认对话和执行模型、管理环境变量与 GitHub 授权。
- 派派「信息」直接显示并预选生效的对话模型，改选保存只影响该派派。思考强度和速度只在模型提供相应档位时显示。
- 在手机「我的 → 扩展」或 iPad 主导航的「技能」下方管理账号级 MCP 服务，无需云节点。时区自动跟随系统，已指定时区的定时任务保持原设置。
- 查看在线电脑的可用工具。
- 发送图片、选择收文件的电脑，或在「文件」App 中打开收到的文件。

## 工作台数据

`AppState` 通过 [WorkspaceRepository](PaiCo/WorkspaceRepository.swift) 访问当前账号数据。[RemoteWorkspaceRepository](PaiCo/RemoteWorkspaceRepository.swift) 处理真实请求；[PreviewRepository](PaiCo/PreviewRepository.swift) 隔离每次预览的队列与状态，[Fixtures](PaiCo/PreviewRepository+Fixtures.swift) 提供示例数据。任务与决策分别见 [AppState+Tasks](PaiCo/AppState+Tasks.swift) 和 [AppState+Decisions](PaiCo/AppState+Decisions.swift)。

## 签名与测试

按[界面定点选测](../../../tests/shared/environment.md#界面定点选测)只选直接受影响的场景，抽样叠加极端态。下列设备、主题和截图名供选测，按需取图，执行者逐张目检。渐隐与模糊只由人在真机滚动体验，不自动截图或按像素判定。命中、焦点、读屏和性能保留独立检查。定稿例见[聊天清单](../../../tests/chat/checklist.md)。

- 聊天顶部：选 `TopicsTests/testChatHeaderFitting`、`TopicsTests/testChatEdgeGeometry`、`TopicsTests/testChatEdgeTransientGeometry`、`MobileExperienceTests/testChatPanelEntry`、`PaiCoUITests/testTopicNavigation`、`testTopicBarVisibility`、`testActivityControls`、`testChatPanelNewTopic`、`testTaskActivityLoop`、`testCompactChatDrawer`、`testInlineInspector`。iPhone 与 iPad 窄窗、分栏抽查中英文、深浅色和大字。54 pt 栏用 46 pt 水母上移 4 pt，空间受限时收为 44、42 或横屏 32 pt；忙时以胶囊可见中心下方约 6 pt 为失焦过渡，空闲无胶囊空位。冷启进入有胶囊的聊天，顶栏尚在屏外时渐变节点也应有序，日志无渐变顺序警告。点头像和胶囊应打开同一面板；横拖回正不误开、边角点空、从本体竖拖仍能滚动长消息。空闲点居中头像进「会话」，没有空行。忙时头像与「进行中」都开同一面板，确认绿灯、无数字箭头，输入区不再重复设备和协作。验证选中会话可见、主会话置顶、话题菜单、草稿、查看归档、新建、协作与设备分开停止、当前会话已完成任务详情；返回仍在原阅读位置。`testActivityControls` 在分栏的 `controls-multi` 分两次停协作和设备，逐次核对中段同一条正文；`TopicsTests/testChatPillReadingPosition` 在贴底和第 20 条切换单台设备，胶囊出现、消失都不推移正文。预览用 `--preview --ui-testing-fresh --preview-sidebar-pattern-b --preview-topic-navigation`，工作场景单独用 `--preview --ui-testing-fresh --preview-activities`。
- 分栏阅读接管：`PaiCoUITests/testChatSplitReadingProgress` 从竖屏中段转横屏，读到最新后转回，底距应与初次贴底相同。再从中段转横，停在另一条消息后转回，应保留新位置；切话题分别记忆，真正退出时释放会话。
- 竖横屏往返：用 `ChatTimelineFollowTests/testReadingAtTopSurvivesRotation`、`PaiCoUITests/testChatFirstRowOnRotation` 在 iPhone 和 iPad 打开 `controls-multi`，下拉到顶再转屏，第一问与胶囊的间距不变。另从正文中段和贴底各转一次，核对原消息、跟随最新和草稿；不要为保首行把中段拉回开头。
- iPhone 横屏分栏：用 `testChatLandscapeDetails` 从忙碌会话转横屏，核对右上详情和收栏后的左上按钮完整留在屏内，实点详情上部能打开；头像和胶囊保持居中。检查三点图标及玻璃圆边，不把系统导航栏的外框当作分栏按钮。
- 附件随会话转屏：选 `PaiCoUITests/testChatImagesAcrossSplit`。iPhone 打开有草稿的 Release notes，从竖屏转入分栏、转回再转横；实点首图、双图和 Markdown 图并核对全屏标题，空隙不能打开图片，草稿不变。灰色占位即便有正确的文件名也不算通过。
- 顶缘与附件合成回归：独立包串行选测 `PaiCoUITests/PaiCoUITests/testChatMarkdownImage` 和 `testChatImagePreview`。在 iPhone、iPad 分栏和窄窗中，把 Release notes 拖到顶部。`--preview-images` 分别带和不带 `--preview-markdown-image`：逐张看青色单图、橙紫双图和正文图，点各图中心进入对应全屏，再退出，确认原位可继续滚动。点单图右侧、双图 6 pt 间隙和右侧空白不得打开预览，`TopicsTests/testChatThumbnailHitArea` 覆盖圆角和边界。仅有空位或辅助功能节点不算显示。慢拖图文到顶再回退，首行停靠时完整清楚，导航下逐渐失焦、淡出，导航和头像不变糊；减少透明度时控件保持可读。
- `PaiCoTests/TopicsTests/testChatEdgeGeometry` 校验忙闲、紧凑横屏和分栏内的渐隐范围。忙时让长句和折线慢慢经过胶囊两侧，检查间隙是否只透色、不透字形和线条，尤其是同一行下半截不应突然变成锐利黑字；继续下拉到顶，首行不被染色或模糊。视觉效果不由几何测试判定。

真机调试在本机选择签名团队和可用的 Bundle ID。APNs 需要启用 Push Notifications；正式应用通过 TestFlight / App Store 分发。不要提交本机配置、签名身份或证书。

从仓库根目录[定点选测](../../../tests/shared/environment.md#界面定点选测)，示例只核对浅色中文空态。先用 `xcrun simctl list devices available` 找到已有模拟器，设置 `SIMULATOR_ID` 为它的 UDID。

```sh
(
  set -e
  : "${SIMULATOR_ID:?请选择已有模拟器}"
  RUN_DIR=$(python3 tests/run.py --start)
  if ! xcrun simctl list devices booted | grep -Fq "$SIMULATOR_ID"; then
    xcrun simctl boot "$SIMULATOR_ID"
    trap 'xcrun simctl shutdown "$SIMULATOR_ID"' EXIT
  fi
  xcrun simctl bootstatus "$SIMULATOR_ID"
  xcodebuild -project apps/mobile/ios/PaiCo.xcodeproj -scheme PaiCo \
    -configuration Debug -destination "platform=iOS Simulator,id=$SIMULATOR_ID" \
    -derivedDataPath "$RUN_DIR/DerivedData" -resultBundlePath "$RUN_DIR/tests.xcresult" -parallel-testing-enabled NO \
    -maximum-concurrent-test-simulator-destinations 1 -only-testing:PaiCoUITests/MCPServersUITests/testEmptyLightChinese \
    CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- test
)
```

只复用隔离测试设备，需重启核验的身份用例仍按各自步骤执行。测试存储、推送和接口见[客户端契约](../../../docs/okf/services/多端客户端形态.md)与[服务接口](../../../server/README.md)。

智能体登录选测使用独立包名 `SKIFF_BUNDLE_ID=com.paico.app.uitest.auth812`，串行运行 iPhone、iPad。选 `PaiCoTests/DeviceToolsTests/testManagedLoginChallenge` 和 `PaiCoTests/PaiCoTests/testTicketAndTerminalFrames` 检查网址、验证码、终端消息与模拟票据。选 `PaiCoUITests/DeviceToolsUITests/testManagedLogin` 实拍 GitHub 和 Codex 的中英、深浅及大字布局，比较按钮位置并检查下滑、切回、复制、取消和登录成功。选 `PaiCoUITests/DeviceToolsUITests/testManagedLoginURLOnlyAndExpiry` 检查 Claude 仅网址、过期和重试。UI 用例只在隔离预览内解析合成的终端输出并注入结果，不启动真实授权。

更新专项使用独立测试包名及离线数据。选择 `-only-testing:PaiCoTests/AppUpdateTests` 覆盖双通道竞争、同版本高构建、忽略与重查、乱序响应、平台与商店链接校验、通知状态、强制更新及设置页实拍。选择 `-only-testing:PaiCoUITests/PaiCoUITests/testUpdateSettingsNavigation` 检查设置跳转、手动检查失败、开关和返回后状态。预览模式不请求发行服务，不发真实通知。


邀请码选测 `-only-testing:PaiCoTests/InviteRegistrationTests`，用独立包名和模拟身份响应串行运行。覆盖预填、错码重试、限流、取消、第三方回调和个人码。`testScreens` 将登录页、错码提示和个人码的深浅色截图保存到 xcresult 附件。浏览器登录由同源网页处理激活，`/skiff/callback` 只将授权码或错误与本次 `paico-ios.` 开头的 `state` 送回 App。

恢复登录选测 `-only-testing:PaiCoTests/PaiCoTests/testRestoredDeviceChecksIDsWithManagedCloud`。托管云电脑不返回 `engines` 时，按 `node_id` 核对本机是否仍在列表中；已删除的本机不得自动重新注册。

首次使用教学选测用独立包名 `SKIFF_BUNDLE_ID=com.paico.app.uitest.guide785`。按上面的串行命令运行，使用隔离存储、模拟 HTTP 与通知事件，不连接真实设备或账号。

- `PaiCoTests/HostSetupTests/testGuideWorkspaceShell` 在 iPhone 和 iPad 实拍工作台先显示、空列表、添加设备、就绪后邀请、确认后新建、桌面建派后移动端收起教学。截图附在 xcresult，覆盖中英文和深浅主题。
- `PaiCoTests/HostWorkspaceTests/testGuideRequiresExplicitTrueAndClosesOnRemoteDismissal` 检查全量与增量的顶层 `show_onboarding_guide`、未知值、断流、离线、迟到和换号。`testGuidePatchAndLateCreation` 拦截 `PATCH /api/v1/workspace/onboarding`，检查关闭失败重试、同账号回读、主动退出后迟到的建派回执，以及成功时只进一次会话。
- `PaiCoUITests/PaiCoUITests/testManualDeviceGuideFromEmptyWorkspace` 通过空工作台手动添加设备，核对电脑和 Server 子页、原生返回、关闭与设备列表再次进入。iPhone 还从设备页下滑收起弹层，切回对话并再次手动打开。

宿主定向测试用独立包名 `SKIFF_BUNDLE_ID=com.paico.app.uitest.host713`，在空闲的 iPhone 和 iPad 模拟器上串行运行，使用合成数据，不连接真实宿主。

- `-only-testing:PaiCoTests/HostSetupTests` 检查新建静态预览资源、输入校验和同请求复用幂等键。单跑 `testPaiLifecycleAppearance` 实拍空态、创建、配置、详情、话题和生效模型，核对卡片左右各 16 pt 和 iPad 分栏。截图随测试结果保存。
- `-only-testing:PaiCoTests/TopicsTests` 使用隔离服务响应验证主会话、话题数据分页、归档、拆分回执、跨端更新及换号。按需用 `testAppearance` 抽查主会话、话题或卡片。
- `-only-testing:PaiCoTests/MemoryUpdateTests` 验证工作台、派派资料与通知不保留记忆正文和摘要，技能、会话与草稿不受影响。选测 `PaiCoTests/HostSetupTests/testMemoryUpdateAppearance` 在隔离包名 `SKIFF_BUNDLE_ID=com.paico.app.uitest.memory857` 下检查会话内更新提示。
- `-only-testing:PaiCoTests/ModelSettingsTests` 验证按来源和用途筛选目录、两项默认值互不覆盖、可选档位校验、恢复继承与派派请求版本。
- `-only-testing:PaiCoTests/HostWorkspaceTests` 读取共享 `host-v1` HTTP、SSE 和错误向量，以 URLProtocol 隔离回环检查会话恢复、断流重连、新建、配置重试、删除最后一位和回执丢失、草稿隔离、过期配置、扩展授权及记忆时间。信息页只显示记忆最后更新时间，主人在对话中让派派维护记忆。宿主 WebSocket 帧由节点端验证。
- `-only-testing:PaiCoUITests/PaiCoUITests/testPaiLifecycle` 使用独立预览数据，交互验证新建、进入会话、切换原生分段控件、取消删除、错误口令和确认删除。
- 在 Debug 构建中同时传入 `--ui-testing-fresh --host-v1` 可使用隔离存储和当前网关的真实宿主请求。请只配置本地隔离网关与测试账号。正式存储和发行入口均不开启此路径。

作品和网页快照按[画布 v1](../../../packages/protocol/message-resources.md#画布-v1)处理。`CoreCanvasHost` 对普通 HTML 核验授权、长度和摘要后用非持久 WKWebView 预览，显式画布继续使用原生控件。每个会话最多并发读取两份授权，单份回应最多 6 MiB，原生控件高 48–360 点，独立 HTML 高度随内容变化，最小 96 点，最大 560 点且不超过窗口的 60%，超出可滚动。全屏临时移动同一个视图，退出后放回原卡。网页状态随页面销毁。显式绑定的控件停止操作 300 毫秒后保存，已保存的修改由服务器交付水位决定是否随普通文字消息发送。进程退出会丢失未保存编辑及本地重试记录。

- 选测 `PaiCoTests/MessageResourceTests/testCanvasGrantAndHandoffWatermark`、`testCanvasImages`、`testCanvasBoundary`、`testCanvasHandoff`、`testCanvasDebounce` 和 `PaiCoTests/ChatReplyTests/test718CanvasRetryThroughChat`，分别检查授权与交付、图片、标记、状态、合并和同键重试。`testCanvasViewer` 覆盖普通图片和原件全屏。
- `-only-testing:PaiCoTests/MessageResourceTests/testCanvasCore` 只连本机隔离网关。使用独立包名，测试前设置前缀 `TEST_RUNNER_CANVAS_` 的环境变量 `PORT`、`TOKEN`、`OWNER`、`SUBJECT`、`SESSION`、`ACTION`，缺少环境时跳过。用合成身份准备一份只含文字的网页快照、一份图片作品和一份含 `radius` 滑杆（0–24）的交互作品。`read` 只读，`write` 调节滑杆并核对 PUT，`receive` 发送另一端已保存的编辑，`retry` 用隔离故障代理截断首次 chat 202 和首次成功查键响应，再手动重发并核对原键。截图保存在 xcresult 附件。写入模式只对接测试宿主，不使用个人账号。

派派头像沿用上述串行命令和隔离包名。Xcode 直接打包仓库的 `packages/jelly-avatar/editor.html`，无需额外复制或联网。历史编号和文件名只用于识别同款立体预设。列表优先显示已保存的照片，预设图片缺失时尝试另一尺寸和同款缩略图。聊天顶部直接读取同一份网格，在独立透明画布按派派跨话题汇总，工作优先于思考，其次为仅设备执行，最后才是空闲。仅设备执行时保留「进行中」和头像交互；同一 3D 模型回到原照角度、体色和饰品，停稳后不连续绘制、不打盹。设备结束后重新空闲满一分钟才打盹。离线身份、低电量和减弱动态都保留原照机位、体色与饰品，无键盘和托腮动作。单独减少透明度不关闭动画。后台或被遮挡停绘。没有可用的模型或渲染器时保留同款照片和面板入口。

- `testJellyGroove`、`testJellyRig`：检查 1.776 秒八连敲、第一五八拍抬腕、下一段换手、四拍摇头、托腮两点、腕根与伞盖尺度。逐个观察 46 pt 原大和放大：游入、敲嗨了抬眼、侧转时键盘接触、饰品跟随、切态不中断。产品不提供节奏选择。隔离预览用 `--preview --ui-testing-fresh` 配 `--preview-activity-cards` 看协作双方与耳机，配 `--preview-activities` 看同派派切话题及进行中面板，配 `--preview-sidebar-pattern-b --preview-topic-navigation` 看长消息、草稿与挂机。
- `testReducedMotionPhoto`、`testPortraitAccessibilitySettings`：非默认机位下分别切换减弱动态与减少透明度，再同时打开。核对四种状态、活动入口、停绘及恢复当前动作。
- `testHeaderMotionNap`、`testJellySchedulingAndInteraction`、`testChatPortraitGestures`、`testPortraitActivity`、`testPortraitSamples`：记录实际画布提交/完成次数与调度状态，检查切话题、流式回读、换装不重游，切派派才重新游入；挂机约 20 fps，熟睡只留一次唤醒，静止、离屏、面板遮挡和后台停绘，恢复不补时。用真机观察动画、失焦及手势，不以定时截图或像素差替代。

用隔离包串行选测 `PaiCoTests/TopicsTests/testHeaderMotion`、`testDeviceHeaderPriority`、`testDevicePortraitRest`、`testHeaderMotionNap` 和 `PaiCoTests/HostSetupTests/testThinkingAppearance` 核对同派派跨话题执行优先、单轮打盹中断、中文英文和大字。另选 `PaiCoTests/HostSetupTests/testPortraitActivity` 和 `testPortraitSamples` 按需抽查三态、多色触手和设备派发。iPad 选 `PaiCoUITests/PaiCoUITests/testTabletFocusMenu`、`testTopicNavigation` 和 `testInlineInspector` 核对通知、我的、返回后的草稿与详情栏。iPhone 选 `testTopicNavigation` 和 `testPhonePaiInformation` 核对话题菜单、原生返回及信息页。

- `-only-testing:PaiCoTests/TopicsTests/testLegacyPortraitIdentity`、`testCustomHeaderMotion`、`testHeaderMotion` 和 `PaiCoTests/SoftAvatarTests/testMissingPresetPNGsUseMatchingBundledThumbnail` 核对历史文件、随包网格和饰品、高密度屏与静态资源缺失。
- `-only-testing:PaiCoTests/HostSetupTests/testChatIdentity` 用合成照片和带耳机预设实拍列表、消息及信息名片。检查在线、离线、断流和恢复后的灰阶、长名、草稿和聊天顶部头像。消息不重复显示双方头像。选 `PaiCoTests/HostWorkspaceTests/testStableDisplayDuringReconnect` 核对断流回读、高频同步、重连、换宿主及换号。选 `PaiCoUITests/PaiCoUITests/testSidebarB2SparseReadOnlyAppearance` 与 `testSidebarAlwaysVisibleComposeAndStatusAlignment` 检查头像、名称、空白区进入主会话，话题状态和未读标记各自独立。
- `-only-testing:PaiCoTests/PaiCoTests/testJellyWebKitCaptureAndProfileReadback` 实拍并通过模拟接口检查保存、工作台回读和其他端改回预设。`testJellyWebKitRendererFailureFallsBackWithoutSaving` 检查渲染失败，`testJellyAvatarPhotoSaveAndCompatibility` 检查新建字段、专属色、损坏照片和过期编辑。
- `-only-testing:PaiCoTests/SoftAvatarTests/testBundleCatalogAndLegacyNormalization` 检查历史映射。`testJellyPortraitsAtListAndProfileSizes` 生成两套底色的 22、24、48 像素截图。
- `-only-testing:PaiCoUITests/PaiCoUITests/testJellyAvatarCaptureRetryAndCancel` 在 iPhone 浅色和 iPad 深色检查拖动、复位、拍照、重拍、失败重试、重开和取消。`testSoftAvatarPickerThemeMatrix` 检查中英文深浅色、原生取消、拍照键位置与 iPad 横竖屏。iPhone 开启软件键盘时同时检查色值输入与拍照键是否被遮挡。

其他隔离回归：

- `-only-testing:PaiCoUITests/MCPServersUITests/testManagement` 验证无云节点时仍可管理账号级 MCP。
- `-only-testing:PaiCoTests/NodeQuotaTests` 检查云电脑禁止实体机操作。`-only-testing:PaiCoTests/DevicePreferencesTests/test686SystemZoneSync` 检查时区同步去重和请求正文。
- `-only-testing:PaiCoTests/PaiCoTests/test664RepeatCopy` 和 `-only-testing:PaiCoUITests/PaiCoUITests/test664MessageCopy` 验证消息复制。

iPad 对话工作台定向回归复用空闲的既有模拟器，指定独立包名（如 `SKIFF_BUNDLE_ID=com.paico.app.uitest`），按需替换上面的 `-only-testing:PaiCoTests`。

- `-only-testing:PaiCoTests/PaiCoTests/testChatWindowContinuity` 在同一宿主窗口切换 1000、740、510、600、960 pt，检查当前会话、历史阅读位置和草稿，按需抽查长标题。
- `-only-testing:PaiCoUITests/NavigationIconUITests/testNavigationIconMatrix` 核对中英深浅主题下 iPhone 底栏仅有「对话、设备、通知、我的」，iPad 左栏依次为搜索、对话、设备、任务、技能、MCP 服务，通知在头像上方。核对选中图标与触区。用 `PaiCoTests/HostSetupTests/testInspectorLayout` 检查三栏、双栏和独立详情断点，用 `PaiCoUITests/PaiCoUITests/testInlineInspector` 和 `testCompactInspectorBack` 实拍横竖屏、草稿和返回。
- `-only-testing:PaiCoUITests/PaiCoUITests/testChatSidebarAndTabTargets` 在 iPad 横竖屏、明暗主题检查折展、头像热区、主会话与话题选中。`testCompactChatDrawer` 在隔离预览中限定 600 pt，验证浮层选取与草稿。
- 账号安全用隔离包名和离线预览，在 iPhone 和 iPad 串行选测 `-only-testing:PaiCoUITests/PaiCoUITests/testAccountSignOutAndDeletionSafety`。核对设置、账号中心、退出取消与确认、双语注销提醒和短语改错、二次取消及错误验证码。用 `-only-testing:PaiCoTests/PaiCoTests/testAccountDeletionPhrase` 和 `-only-testing:PaiCoTests/PaiCoTests/testStage3ContactChangeAndDeletionPreviewContract` 验证逐字匹配与模拟请求约定。
- `-only-testing:PaiCoUITests/PaiCoUITests/testTabletAvatarMenuAccountAndCancelLogout` 验证头像菜单、设置进入账号中心和取消退出。

原生工具栏和强调色复用上述隔离测试环境。

- `-only-testing:PaiCoTests/PaiCoTests/testLinearPaletteFollowsLightAndDarkAppearance` 检查构建产物的全局强调色和深浅色值。
- `-only-testing:PaiCoUITests/PaiCoUITests/testNativeChromeSheetsAndEdgeNavigation` 检查工具栏、通知、表单确认与取消、保存和侧滑返回。搭配下方空页面与筛选截图检查普通按钮跟随系统，筛选生效后显示强调色并更新读屏状态。

搜索和空页面使用同一套串行命令和隔离包名。界面用例使用离线预览数据，分别在 iPhone 和 iPad 上选跑。

- `-only-testing:PaiCoTests/GlobalSearchTests` 检查真实请求格式、分组计数、命中位置、空任务判断和插画尺寸。
- `-only-testing:PaiCoUITests/GlobalSearchUITests/testRiverEmptyAndNoMatches` 检查对话、任务、设备、搜索初始和无结果，包含软键盘与清空恢复。
- `-only-testing:PaiCoUITests/GlobalSearchUITests/testSearchFiltersChineseLight` 检查筛选热区、计数、逐项移除和保留关键词。按需将末尾换成 `ChineseDark`、`EnglishLight` 或 `EnglishDark`。
- `-only-testing:PaiCoUITests/GlobalSearchUITests/testJumpToMessageInMiddleOfHistory` 检查历史消息定位、任务打开、返回后的搜索条件和滚动位置。iPhone 另验重复点击、切换后返回与任务详情隐藏底栏。选 `PaiCoUITests/NavigationIconUITests/testNavigationIconMatrix` 核对单条系统底栏、中英文顺序和选中项。

设备详情维护使用上面的隔离包名和串行模拟器命令，按影响选择以下测试，全部使用模拟请求或离线预览。

- 存储空间用 `-only-testing:PaiCoTests/DeviceStorageTests` 选测多盘、同名、接入和移除、单盘缺值、旧指标回退、容量单位、同设备更新、断线和切号。配合 `-only-testing:PaiCoTests/PaiCoTests/testHardwareLoadVisibilityAndThresholds` 检查硬件信息不再重复显示容量。

- 环境变量（768）使用独立包名 `SKIFF_BUNDLE_ID=com.paico.app.uitest.secrets768`。选 `-only-testing:PaiCoTests/DeviceSecretsTests`，用本机 URLProtocol 模拟检查读写、拒绝同名、断线保留、撤权清空和迟到响应。选 `-only-testing:PaiCoUITests/DeviceSecretsUITests` 在 iPhone 和 iPad 检查中英明暗、只写表单、删除确认和离线提示。界面录制不输入密钥。入口与远程 MCP 回归选 `-only-testing:PaiCoUITests/PaiCoUITests/testDevicesSettingsAndMCPWithoutExtensions` 和 `-only-testing:PaiCoTests/MCPServersTests/testProtectedTransportAndAccountChange`。

- `-only-testing:PaiCoTests/PaiCoTests/testClientUpdateReceiptAndReconnect` 检查空请求体、登录失效、冲突、重入、断线和回滚。
- `-only-testing:PaiCoTests/PaiCoTests/testCodexResetCardsWireAndPreviewRefresh` 检查卡片选择、仅张数、失效卡和账号切换。`-only-testing:PaiCoTests/PaiCoTests/testManagedCLITransitions` 检查托管智能体状态。
- `-only-testing:PaiCoUITests/PaiCoUITests/testManualClientUpdate` 和 `-only-testing:PaiCoUITests/PaiCoUITests/testCodexResetCardsAfterDefaultInBothThemes` 检查中英文菜单、仅手动更新与进度、普通和托管 Codex 的查看、取消、确认与顶部提示。

- `-only-testing:PaiCoTests/TaskCodesTests` 和 `-only-testing:PaiCoTests/TaskReopenTests` 检查编号、版本、重开和设备执行独立性。
- `-only-testing:PaiCoTests/WorkspaceDeltaStreamTests/testTaskDeltaReplacementAndOmission` 检查顶层 `tasks` 出现即替换、空数组清空、缺失保留。历史查询不写入活动列表。
- `-only-testing:PaiCoUITests/PaiCoUITests/testTaskTabs` 检查「我的」任务行、筛选和详情返回。用 `PaiCoTests/HostSetupTests/testTaskWindowChanges` 检查 iPad 宽窄切换，`PaiCoUITests/PaiCoUITests/testTaskRailKeyboard` 检查软键盘展开时横竖屏左栏底部仍可达。
- `-only-testing:PaiCoUITests/TaskCodesUITests/testEnglishDark` 检查任务筛选、取消、历史编号直达、重开和手建任务。`-only-testing:PaiCoUITests/Stage2TasksWorkspaceUITests` 检查回到原卡、独立设备执行与冲突。

账号扩展用量组件选测 `-only-testing:PaiCoTests/AccountUsageTests`。复用上述串行命令并设置隔离包名。测试在内存中注入合成数据，检查未注册、无授权、首次读取、分段切换、重连去重、迟到响应、撤权与同账号重新登录。手机与平板的分组卡和系统详情 Sheet 截图保存在 xcresult 附件。默认构建不注册该组件。
