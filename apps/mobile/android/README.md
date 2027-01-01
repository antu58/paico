# 派派协作 · Android

应用使用 `app/src/` 中的公共源码和 `app/edition/{main,test,androidTest}/` 对应的目标源码。每个目标直接编译一个 `AppEdition`，负责账号入口、工作台路由和设备扩展。缺工厂或重复定义都会编译失败。

这是用 Kotlin 和 Jetpack Compose 编写的手机和平板客户端，支持 Android 11（API 30）及以上。你可以继续电脑上的会话，跟进任务，或在收到提醒后直接确认下一步操作。

## 三步运行

准备 Android Studio、配套 JDK 和 Android SDK 36.1。从仓库根目录开始，命令行构建需设置 `JAVA_HOME` 和 `ANDROID_HOME`，也可用本地 `local.properties` 指定 SDK 路径。

1. **复制配置**：`cp -n skiff.config.example.json skiff.local.json`。填写设备能访问的 HTTPS 源站 `gateway_origin`，按需修改 `android_application_id`（默认 `com.paico.app`）。
2. **打开工程**：在 Android Studio 打开 `apps/mobile/android/`（工程 `PaiCo`，源码命名空间 `com.paico.mobile`），启动模拟器或连接测试设备。使用命令行时执行 `cd apps/mobile/android`。
3. **安装启动**：点击 **Run**，或执行 `./gradlew installDebug` 后打开派派协作，按当前服务提供的方式登录。换地址后重新构建。

只改一次构建可用 `./gradlew assembleDebug -PskiffGatewayOrigin=https://gateway.example.org -PskiffApplicationId=org.example.paico`，输出在 `app/build/outputs/apk/debug/app-debug.apk`。Debug 使用调试签名；正式签名和厂商推送配置须匹配实际包名，私有配置不要提交。

## 常用功能

下列[界面定稿](../../../DESIGN.md#聊天顶部与活动)用于验收，具体入口以所用构建为准。手机、折叠屏和平板都从聊天头像打开活动；派派详情只保留资料与管理。

- 启动时匿名检查更新。登录前可直接前往商店或下载页，登录后可在通知中心查看，定稿从「关于 → 派派协作」手动检查。默认仅检查正式版，开启「接收 Beta 版更新」后取两个通道中更高的版本，版本与构建号相同时优先正式版。点「下载更新」后才下载 APK，校验通过后保存到系统下载目录，由你确认安装。没有匹配的 APK 时可前往 Google Play 或官网下载页。必须更新时，可从升级页打开[官网下载页](../../../docs/okf/services/多端客户端形态.md#登录前更新)。

- 手机在对话列表右上角搜索消息、会话和任务，底栏第三项查看通知，按定稿从「我的 → 扩展 → 任务」打开任务列表。平板左轨依次为搜索、对话、设备、任务、技能和 MCP 服务，头像上方的铃铛打开通知。用完整编号（如 `t-001`）可查到已完成或已取消的任务。返回后保留筛选和阅读位置。
- 在任务页新建任务、跟进同一会话里的多条任务，查看派派协作与设备动态，回原会话逐卡确认。重新打开任务后编号不变，设备执行可单独停止。
- 开通云电脑后，可在设备详情查看个人云空间、设置默认对话和执行模型、管理环境变量与 GitHub 授权。
- 点派派进入主会话，下方按最近消息列至多四个进行中话题。在聊天顶部点头像打开「会话」，可切换、新建和管理话题，末尾查看已归档。当前会话有设备或协作工作时，点头像或「进行中」胶囊都直接查看工作。待发队列与待答留在输入框上方，「任务」仅列当前会话，含历史。
- 派派信息定稿点详情头像拍照，添加用同色纯加号配「新建」。绑定或更换手机号从账号中心手机号行进入。设备列表顶栏只留标题。
- 派派离线时头像变灰，只有详情的「信息」名片在名称后标注「离线」。恢复在线后，头像自动恢复原色。名片下方显示所属设备。主人在对话中让派派维护记忆。信息页仅显示最后更新时间，设备离线或授权失效后隐藏时间。
- 在设备详情查看默认对话和默认执行。派派详情「信息」直接显示并预选生效的对话模型，改选保存只影响该派派。思考强度和速度只在模型提供相应档位时显示。
- 账号级 MCP 服务与技能并列，无需云节点。手机从「我的 → 扩展」进入，平板宽屏从主导航进入。
- 自动同步系统时区，已建定时任务保留原时区。
- 管理在线电脑的执行工具。
- 发送图片和文件，为其他设备直传过来的文件选择保存目录。

## 测试

按[界面定点选测](../../../tests/shared/environment.md#界面定点选测)只选直接受影响的场景，抽样叠加极端态。下列设备、主题和截图名供选测，按需取图，执行者逐张目检。渐隐与模糊只由人在真机滚动体验，不自动截图或按像素判定。命中、焦点、读屏和性能保留独立检查。定稿例见[聊天清单](../../../tests/chat/checklist.md)。

按[测试导航](../../../tests/shared/environment.md#预检与补齐)选测，在 `apps/mobile/android/` 中执行：

```sh
./gradlew :app:testDebugUnitTest --tests com.paico.mobile.ModelPickerTest
```

界面选测见[定向截图](#定向截图)，例如 `McpUiTest#addFormDarkEnglish`。

联调[本机服务栈](../../../deploy/local/README.md)时可运行 `SKIFF_GATEWAY_INTEGRATION=1 ./gradlew testDebugUnitTest assembleDebug --rerun-tasks`。若服务栈在另一工作树，设置 `SKIFF_LOCAL_DEPLOY_DIR` 指向它的 `deploy/local`。

测试隔离、推送和接口见[客户端契约](../../../docs/okf/services/多端客户端形态.md)与[服务接口](../../../server/README.md)。

### 客户端更新

在 Android 工程运行 `./gradlew :app:testDebugUnitTest --tests com.paico.mobile.AppUpdateTest`，覆盖通道竞争、强制更新、来源和文件校验。在下文的定向截图命令中指定 HTTPS 回环网关和独立测试包，分别选 `TransferSettingsUiTest#updateNotificationsAndBetaPreference`、`#updateSwitchRejectsLateResponse`、`#updateRejectsInstalledBuildAndDoesNotPublishIt`、`#preloginUpdateGate`，核对中英文、开关持久化、过期返回、下载中禁用切换和失败重试。用例注入发布数据和下载状态，不触发真实下载、商店或系统通知。

### 派派头像

构建时 Gradle 自动把 [共享编辑器](../../../packages/jelly-avatar/editor.html) 打入 APK。编辑器使用系统 WebView 离线渲染，加载失败时关闭编辑器并提示重试，保留原头像。历史编号与文件名只用于识别同款立体预设。列表优先显示已保存的照片，预设图片缺失时尝试另一尺寸和同款缩略图。[聊天头像](../../../packages/jelly-avatar/README.md#聊天顶部动画)按派派汇总会话。聊天顶栏单独用透明 TextureView 和 OpenGL ES 绘制编辑器同源网格、体色、饰品与相机，不在列表创建渲染器。仅设备忙时不播放工作动作。离线、低内存、省电、关闭动画或图形初始化失败时用本地立体成片，保留活动入口。

用 `./gradlew :app:testDebugUnitTest --tests com.paico.mobile.JellyPhotoTest --tests com.paico.mobile.SoftAvatarCatalogTest --tests com.paico.mobile.HostClientTest` 检查照片边界、旧 ID 与新建派派请求。按下面的截图步骤，选 `MemberProfileUiTest#jellyPhotoRequiresConfirmationAndCanRetryOrRestore` 验证实拍、重试、取消、重开和渲染失败保留原照并提示重试；手机竖屏选 `MemberProfileUiTest#rotateAvatarEditor` 检查横竖屏切换时的布局、视角和饰品；选 `HostFlowUiTest#firstAvatarIsDraftUntilCreation` 验证提交前仅保存草稿。两项均使用隔离测试数据。

### 定向截图

消息回复使用 [ChatReplyUiTest](app/src/androidTest/java/com/paico/mobile/ChatReplyUiTest.kt) 的隔离消息数据。按 [MessageResourceUiTest](app/src/androidTest/java/com/paico/mobile/MessageResourceUiTest.kt) 文件头准备独立包和只读模拟器，替换类名、方法和截图名。选择 `ChatReplyUiTest#cycleAndLocate` 核对多问轮换、草稿和双向定位，读取测试包 `files/{draft,sent,jump}.png`。选 `retrySameIntent` 验证失败后原键重试，`conflictPreservesDraft` 验证冲突不会改投其他问题，`ordinaryCannotApprove` 验证聊天不能批准授权。请求字段单测可用 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.ChatReplyTest.retryOriginalVersion`。消息数据由测试提供，真实服务读写需另验。

从仓库根目录执行，连接唯一隔离测试设备，传入独立 `runId`，只拉取本轮截图。按需替换末尾的类名或 `类名#方法`。单动作示例只验列表失败重试；空表单用 `McpUiTest#addFormDarkEnglish`。核对报告中该方法通过 1 条、本轮目标图 1 张，零命中不通过。

```sh
RUN_DIR=$(python3 tests/run.py --start) || exit 1
(cd apps/mobile/android && ./gradlew :app:connectedUiTestAndroidTest \
  -Pandroid.testInstrumentationRunnerArguments.runId="${RUN_DIR##*/}" \
  -Pandroid.testInstrumentationRunnerArguments.class=com.paico.mobile.McpUiTest#retryEmptyLightChinese) || exit 1
adb pull "/sdcard/Download/paico-tests/${RUN_DIR##*/}" "$RUN_DIR/android"
```

### 退出登录和注销账号

手机、平板分别按上方隔离截图步骤选 `AccountSafetyUiTest`，传入 `viewport=phone` 或 `viewport=tablet`。仅使用临时存储、预览身份和模拟请求。核对设置根页、各账号入口、退出确认与取消、教学子页返回和暂不、注销两步取消、口令严格匹配、验证码失败和防重复提交。截图为 `skiff-android-ux/<viewport>-account-*.png`。用 `./gradlew :app:testUiTestUnitTest --tests 'com.paico.mobile.Stage3Test.*ccount*'` 检查切换登录后旧请求不能用新账号重试。

### 邀请注册

`./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.InviteRegistrationTest` 验证邮箱和手机共用的登录流程、原生 ID Token 授权、系统浏览器回调、原授权续接、名额变化及切号隔离。Google 和 Apple 入口由登录选项决定，使用系统浏览器。浏览器里的邀请码验证完成后，经 `/skiff/callback` 交回授权码。登录深链 `skiff://login?invite=…` 只预填，不自动提交。

沿用定向截图的独立测试包，分别运行 `InviteRegistrationUiTest#login` 和 `InviteRegistrationUiTest#account`。前者核对登录页、原生凭据限流后返回、错码重填与一次验证码进入工作台，后者核对「我的邀请码」按需出现、领取、复制、历史、收紧及作废。两项只使用合成响应、临时存储和内存剪贴板，深浅色原图位于 `skiff-android-ux/<viewport>-invite-*.png`。

### 派派分组与详情

验证账号后直接进入工作台，设备注册、状态检查和首次同步在后台进行。首次教学可随时点「暂不」，之后可在「设备 → 添加设备」查看接入方法，或点对话列表的「+」填写名称、用途和所属设备。配置成功后打开会话，配置失败时在原派派上重试。删除最后一位派派后保留工作台。

沿用上面的隔离环境，按影响选用 `TopicsUiTest#navigation` 和 `HostFlowUiTest#chatIdentity`，平板传 `viewport=tablet`。前者核对侧栏主会话和话题状态、阅读位置与草稿、顶部头像居中与方向拖动，另用 `TopicsUiTest#mainAndTopics` 核对拆分、归档与恢复。后者用回环连接核对派派在线、离线、断流与恢复时的头像和读屏状态，确认聊天正文不重复头像，英文长名仅在详情显示离线文字。查看 `skiff-android-ux/` 中的 `host-flow-welcome` 和 `host-flow-info` 系列截图。用 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.HostSyncTest.offlineAvatarRequiresConfirmedMatchingHost` 核对首次待确认、连续同步及切换账号或宿主的隔离。断线撤权和离线拒收分别选 `HostAccessUiTest#memorySummaryRequiresLivePermission`、`HostFlowUiTest#firstPaiThenMemoryAndDevices`。

### 搜索与空列表

按上面的隔离截图步骤选 [GlobalSearchUiTest](app/src/androidTest/java/com/paico/mobile/GlobalSearchUiTest.kt) 的单条用例。手机或平板选 `lightChinese`、`darkEnglish` 验证筛选、清除、分类计数和打开历史消息、会话、任务。手机另验四个底栏入口的顺序与触区、通知待处理角标、右上角搜索自动聚焦及切页返回后的搜索状态。需要实测软键盘时，先确认模拟器已开启硬件键盘下显示输入法，再传 `-e ime true`。用 `emptyWorkspace` 核对空对话、设备、任务和已全部完成的任务，用 `staleAndMissingCachedHistoryAndCancellation` 验证旧请求取消和结果失效。宽屏选 `foldResizeKeepsSearchAndPosition` 检查从任务详情返回的位置、模拟铰链。599/600 dp 只作窗口变化样本，分栏判定见[核心工作台](../../../DESIGN.md#核心工作台--workspace)。接口、分页计数及高亮用 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.GlobalSearchTest`。

### 任务与动态

`./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.Stage2TasksWorkspaceTest --tests com.paico.mobile.TaskCodesTest --tests com.paico.mobile.TaskReopenTest --tests com.paico.mobile.WorkerTasksTest` 覆盖任务域替换、同会话多任务、创建去重、版本冲突、重开和设备独立停止。检查游标与切号另选 `SyncDeltaTest`、`HostSyncTest` 和 `HostClientTest`。

沿用上面的独立测试包，单独运行 `TaskCodesUiTest#chineseLight`、`#englishDark` 检查新建、筛选、取消、编号直达与返回。用 `TaskReopenUiTest#lightChinese` 验证重开失败后重试，`Stage2TasksWorkspaceUiTest#verifyStage2LightAndDarkWithScreenshots` 验证原卡决定与设备执行，`WorkerTasksUiTest#missingSourceSessionLoadsById` 检查回到未缓存的会话。上述为离线合成数据。真实网关联调另选 `GatewayIntegrationTest`，仅使用独立本机测试栈和合成身份。

### 设备更新与重置卡（672）

沿用上面的独立包与只读模拟器。用合成设备运行 `NodeScreenUiTest#manualClientUpdate` 和 `#clientUpdateConflict`，核对仅点击后提交、断线和回滚。本机更新提醒与强制门禁见[客户端更新](#客户端更新)。用 `ManageAgentsUiTest#managedCLI` 和 `CodexResetCardsUiTest` 验证菜单、查看和取消零兑换、确认单次、切号关闭、超时仅重查。手机窄屏放大字体，平板指定 `-e viewport tablet`，完成后恢复设置。JVM 选 `NodeTelemetryTest.manualClientUpdateEligibility` 和 `CodexResetCardsTest`。

### 设备默认和派派对话模型

用 `./gradlew :app:testDebugUnitTest --tests com.paico.mobile.ModelPickerTest --tests com.paico.mobile.HostClientTest.onlyModelOrExplicitNullIsPatchedOnCurrentHost` 验证目录与用途过滤、同名来源、旧值失效、版本头和显式恢复继承。沿用定向截图的独立包运行 `ModelPickerUiTest`，按 `phone`、`phone-en`、`tablet`、`tablet-en` 验证四种档位组合、分开保存、取消与冲突。设备默认写入使用合成回调。

### MCP 和设备工具

沿用上面的独立测试包和回环网关。选 `DeviceToolsUiTest#loginLayout` 实拍中英文和明暗弹窗，对比 GitHub 与 Codex 的码区、复制、授权和取消按钮。选 `DeviceToolsUiTest#managedLogin` 核对退出后再次登录、防误关、复制和显式取消。选 `ManagedLoginUiTest` 在本机回环 WebSocket 验证分帧解析、键盘焦点、切出返回、仅网址、过期与单次关闭。回执为合成数据，不访问外部授权页。JVM 选 `DeviceToolsTest.managedLoginUsesOnlyTrustedChallenges`、`DeviceCapabilitiesTest.terminalWireAndSplitUTF8AndControls`。

沿用定向截图步骤，选 `McpUiTest#lightChinese` 验证独立管理，`DeviceToolsUiTest#offlineDeviceToolsMatrix` 验证模拟 GitHub 授权。JVM 选 `AgentConfigurationTest`、`TokenUsageTest` 和 `SchedulesTest`，验证设备配置、用量和已有任务时区保留。

### 连续复制与顶部提示（664）

沿用上面的隔离包、只读模拟器和本轮截图目录。注入内存剪贴板，禁止测试包调用系统剪贴板。按入口单独传入 `-e class com.paico.mobile.类名#方法`，宽屏另传 `-e viewport tablet`。

- `ChatReplyUiTest#repeatMessageCopy` 验证双方消息写入、覆盖、切换与键盘草稿。截图在测试包 `files/repeat-chat.png` 和 `files/repeat-keyboard.png`。引用回归用 `ChatReplyUiTest#ordinaryReplies`。
- `DeviceToolsUiTest#repeatGitHubCodeCopy`、`MemberConnectorsUiTest#repeatWebhookCopy`、`Stage3ScreenshotUiTest#repeatCreatedTokenCopy` 分别验证设备工具、接收地址与密钥、账号中心嵌套弹窗。JVM 单测用 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.NotificationCenterTest.repeatCopyReplacesOnlyCopyFeedbackAndIgnoresStaleDismissals`。

### 对话工作台与折叠屏

复用一台空闲的现有只读模拟器。按 [MessageResourceUiTest](app/src/androidTest/java/com/paico/mobile/MessageResourceUiTest.kt) 文件头配置独立包、回环网关和 `ANDROID_SERIAL`，用 `am instrument` 传入 `-e runId "${RUN_DIR##*/}" -e viewport tablet -e class com.paico.mobile.SessionTabsUiTest#方法名`。每次只选目标方法，检查 `OK (1 test)`，从本轮截图目录的 `skiff-android-ux` 拉取图片。若临时调整尺寸、密度或旋转，结束后恢复原值。

- `railOverlay` 核对平板通知和头像菜单的悬停与点按。头像菜单只含账号和设置，从账号页查看用量和扩展、取消退出，偏好设置看语言、外观与字号，更新见关于。返回原话题后核对草稿和侧栏状态。竖向铰链允许双栏时，详情放在右半屏。
- 离线运行 `./gradlew --offline :app:testUiTestUnitTest --tests com.paico.mobile.PaiMotionTest --tests com.paico.mobile.JellySceneTest`，检查体色、饰品与拍摄角度、四腕绑定、状态优先级、切换、打盹、隐藏及唤醒调度。
- 单独交接设备后，在开启动画的隔离包用 `ThinkingTimeUiTest#headerMotion` 和 `#portraitSamples` 记录实际提交帧数；分辨连续、约 20 帧挂机与停止，不把测试时钟或目标帧率当实测。仅剩设备时，同一 3D 头像从工作或思考收回原姿，保留机位、体色和饰品；提交帧数稳定，跨过一分钟不打盹。横拖回正再停，点头像可查看及停止设备；另题追问有等待反馈，本轮派工后不添空行。最后一台结束后才开始计时打盹。另测同派切话题、流式首字、换装、后台、六色和八饰品。手动看游入、托腮轻点两次、打字与打盹。工作态每 1.776 秒交替八击，第一、五、八拍抬腕，四次摆头，抬眼后换侧起手；另验 46 dp 原大、侧转和切态，轻拖回正、纵滑、键盘、读屏、关闭动画和省电回退。
- `ChatReplyUiTest#activityReleaseAtTop` 上划一个胶囊高度后不松手，单向切换忙闲，拖回至距顶 1 px、回顶按住、松手，分别核对滚动值、前两条消息、长首行、首条日期与输入区的窗口坐标。另从顶部只滚 1 px，切换一次后回滚 1 px。两个方向都须使用同一顶部间距，首行不进胶囊热区，空闲不留按钮或拦截点击。
- `ChatReplyUiTest#activityNearTop` 在胶囊高度及首行间距边界前后双向开关设备，持指切换后继续拖动，比较同一前两条消息未裁剪的纵坐标。两项都用 1080×2400、420 dpi 手机和 860×820、160 dpi 竖铰链（后者传 `-e viewport fold`）。
- `ChatReplyUiTest#activityKeepsReadingPosition` 在 1080×2400、420 dpi 的 38 条消息主会话开关设备，核对中段同条消息和输入区的窗口坐标、回顶首行、跟随末条、拖动与流式回复。切换前后不能只比滚动值。
- `MessageResourceUiTest#activityEdgesAndAttachment` 用实际触点打开胶囊上下边缘，检查水母与胶囊各自至少 48 dp、互不覆盖。把图片滚到胶囊旁，点上缘能打开原图，纵划仍滚动消息。手动慢滚明暗底的高反差折线、细网格和带下划线文件名，胶囊旁不透清晰线条或半字，首行和输入区不受热区扩展影响。
- `ChatTopEdgeTest` 验证工具栏、来源行及胶囊的相对坐标、失焦过渡和降级。首次打开及回到首项时首行完整清晰；滚动长消息、浅图和深图，检查胶囊中心下方约 6 dp 还有轻微失焦，往上逐渐淡净。浅深色各慢滚一行密集文字，让同一笔画跨过胶囊下沿再滚回；清晰度连续变化，无横切、重影或整条底色，返回键清楚。手动对照浅深色、字号、横竖屏、折叠与分栏。用同台设备、同一长会话和滑动路径分别采基线及候选的帧耗时；没有基线不作提速结论。
- `adaptiveChatWindow` 验证长标题、热区、切换与历史保留，或手机返回列表。按当前窗口传 `viewport`，例如 1280×800dp 用 `tablet`、800×1200 用 `portrait`、720×800 用 `fold`、520×800 用 `split`、360×800 用 `phone`。
- `tabletResizeKeepsConversationAndDraft` 用横屏 1280×800dp，连续改变宿主宽度，核对焦点、草稿、详情和侧栏，注入水平和竖直分隔位置，核对包含 `pai-header` 的会话栏和输入区都在竖铰链右侧。铰链硬件上报需另测。自然方向为横屏且自动旋转开启时，`rotateOpenChat` 验证真实旋转并返回。
- `ChatActivityUiTest#activityControls`、`TopicsUiTest#navigation` 与 `SessionTabsUiTest#ringRowsAndViewportSpecificSessionTabs` 按手机、分栏、折叠和大字选测。空闲点头像打开会话；当前会话有协作或设备时头像及绿色灯胶囊都开进行中，不计纯思考、待答或队列。核对独立查看与单项停止确认，取消和并发新工作不误停；检查任务含已完成、选中露出、长按或菜单管理、单行标题不带草稿或摘要，切换保留草稿、阅读位置与焦点。离线单测 `ChatPanelTest`、`SessionTabsTest`、`TopicsTest`。

### Android 宿主 v1 隔离验证

使用隔离 `uiTest` 构建、独立包名和回环网关。不要连接真实账号。测试 APK 单独加载 `packages/protocol/testdata/host-v1`，正式应用不打包向量。

在本目录运行 `./gradlew :app:testUiTestUnitTest --tests 'com.paico.mobile.Host*Test' --tests com.paico.mobile.NotificationsTest --tests com.paico.mobile.SyncDeltaTest`。其中 `HostClientTest` 覆盖回环 SSE、断线失效、新建派派丢响应复用原请求键、重试初始化与删除路径、版本校验以及保存位置清空。

首次教学只读工作台顶层布尔值 `show_onboarding_guide`。接入设备后，等设备满足建派条件再显示「使用教学」。仅主动退出或成功创建后提交 `PATCH /api/v1/workspace/onboarding`。单测选 `HostClientTest.guideRequiresExplicitBooleanAndNeverReopensFromOlderReads` 和 `HostClientTest.guideDismissalIsSingleFlightAndScopedToItsLogin`，覆盖缺字段、离线云电脑、迟到快照、账号隔离、写入去重和重登回读。

沿用上面的唯一隔离设备、临时存储和截图步骤。定向选 `HostFlowUiTest` 中的 `workspaceBeforeDevicesAndNoGuessedGuide`、`dismissGuideAndReenter`、`cloudInviteAndRemoteCreation`、`remoteDismissalWinsAcrossReconnect`、`closeWhileCreatingNeverNavigates` 和 `creationEventBeforeResponseKeepsSetup`，检查注册慢和读取失败时仍能切页、返回和退出、跨端收起教学、迟到回调不抢导航，以及建派事件先于请求回执时继续跟踪初始化。选 `HostFlowUiTest#firstPaiThenMemoryAndDevices`，按共享 HTTP 样本注入工作台和连接状态。核对接入后确认建派、新建完成直达会话、离线拒收与手动重发、模型菜单、断流保留已确认的记忆时间及英文深色设备接入，截图见 `<viewport>-host-flow-*.png`。另选 `HostFlowUiTest#paiLifecycle`，用回环事件验证空态引导、设备排序、动态选择、重复提交、失败重试、重连、取消删除、删除失败和删完最后一位派派。用 `HostSyncTest#setupNeedsLiveOwnedDeviceAndReadyStatus` 和 `HostSyncTest#effectiveModelIsReadOnlyAndMemoryNeverUsesPaiUpdateTime` 验证迟到结果和显式拒绝。用 `HostAccessUiTest#memorySummaryRequiresLivePermission` 验证时间行不可点击、撤权后隐藏时间。上述合成场景不代表真实宿主联验。

设备接入界面改动时，手机和宽屏分别选 `HostAccessUiTest#guideAndRefresh`、`HostAccessUiTest#extensionRequiresLiveGrant`、`HostFlowUiTest#nodeListBanner`。校验引导原生行与内缩分隔、空态、列表末尾的「添加设备」和可选扩展行、撤权和空实现无占位。接入回调另选 `HostFlowUiTest#acquireAfterSseKeepsNameDraft` 和 `HostFlowUiTest#bannerWaitsForExactNodeAndHonorsNavigation`，检查切页失效与迟到回调去重。用 `HostFlowUiTest#firstAvatarIsDraftUntilCreation` 比对 `first-preview`、`jelly-pai` 与 `jelly-draft` 三张截图，首建静态图来自共享资源 `packages/jelly-avatar/first-pai.png`，未拍照时不向创建请求写入头像字段。

账号用量选 `./gradlew :app:testUiTestUnitTest --tests com.paico.mobile.AccountUsageTest`。按定向截图步骤在隔离包选 `HostFlowUiTest#accountUsage`，分别传 `-e viewport phone` 和 `-e viewport tablet`。以合成登录和测试注册核对空槽、同宽与行高、按需分段、迟到结果、显示身份更换和实际撤权。断流仅切换组件的实时授权输入，宿主槽跨重连的持续挂载须与宿主同步改动合验。

### 电脑存储

运行 `./gradlew :app:testDebugUnitTest --tests com.paico.mobile.StorageBreakdownTest --tests com.paico.mobile.NodeTelemetryTest`。按定向截图步骤在手机、平板选择 `HostFlowUiTest#deviceDetailOrder`，核对设备信息、存储、默认模型、智能体、第三方工具及环境变量，远端设备不提供本机清理和授权。另选 `StorageBreakdownUiTest#volumesAndQuota`、`NodeScreenUiTest#deviceNavigation`。检查多盘同名、极小用量、接近满额、超额、部分缺失、拔盘和离线。仅使用合成快照，不扫描设备。

### 环境变量

在电脑详情查看变量名、说明和更新时间。添加前核对是否同名，更新时输入新值，删除时确认电脑和变量名。当前权限待确认时暂停操作，设备离线后隐藏旧列表。

运行 `./gradlew :app:testDebugUnitTest --tests com.paico.mobile.SecretsApiTest --tests com.paico.mobile.HostSyncTest.deviceSecretsRequireCurrentOwnership` 核对来源、路径、空白字符、失效登录、撤权和写入不重试。按定向截图步骤使用独立测试包和回环网关，选 `HostFlowUiTest#deviceSecrets`、`NodeScreenUiTest#deviceNavigation`，分别传入手机和平板视口，验证添加、更新、删除、瞬断、离线及 MCP 导航。只使用合成样本，禁止留存输入、请求体或输入过程截图。
