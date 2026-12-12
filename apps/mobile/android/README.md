# 派派协作（PaiCo） · Android

原生 Kotlin + Jetpack Compose 客户端（Android 11 / API 30+），遵循根目录 [DESIGN.md](../../../DESIGN.md) 与派派协作 Web 同源的 Linear 深浅双主题体系（`LinearTheme.kt` 统一管理纯黑/极浅灰阶表面、`1dp` 极细描边、紧凑字阶与派派协作共享组件）。

回复期间输入栏仍可编辑、管理附件及默认排队发送；排队消息可以立即发送或取消，一键停止保留已生成的部分回复，后台任务和协作仍运行。队列状态由 SSE 实时同步。派派来信显示来源派派，排队操作由原协作单管理。转发消息标明飞书、企业微信、Webhook 或其他会话，排队时可立即发送或取消。输入框上方的运行中、待确认与当前会话的瞬态记忆保存轻提示胶囊并排居中（`memory.save.status` 按 `session_id` 隔离、不落盘且不进通知中心，`saving` 90 秒兜底过期、`saved` 且 `changed=true` 3 秒自动清理、`idle`/断线/重连/退出立即清理），不遮挡消息也不锁定输入。

## 打开与构建

在 Android Studio 中打开 `apps/mobile/android/`，或通过命令行构建：

```bash
cd apps/mobile/android
export JAVA_HOME="/Applications/Android Studio.app/Contents/jbr/Contents/Home"
export ANDROID_HOME="$HOME/Library/Android/sdk"
./gradlew testDebugUnitTest
./gradlew assembleDebug
```

Debug APK 输出位置：`app/build/outputs/apk/debug/app-debug.apk`。如需代理下载依赖，在命令行临时传入 `-Dhttp.proxyHost=127.0.0.1 -Dhttp.proxyPort=7897 -Dhttps.proxyHost=127.0.0.1 -Dhttps.proxyPort=7897`。

默认安装 `applicationId=com.paico.app`；保留 `namespace=com.skiff.mobile` 与源码路径、Activity/Runner 类名。FileProvider authority 使用 `${applicationId}.attachments`，各 variant 按实际应用 ID 隔离。

编译时分别按 `-PskiffGatewayOrigin` / `-PskiffApplicationId` → 仓库根目录 `skiff.local.json` 的 `gateway_origin` / `android_application_id` → 示例默认值解析。可复制[配置示例](../../../skiff.config.example.json)，或单次运行 `./gradlew assembleDebug -PskiffGatewayOrigin=https://gateway.example.org -PskiffApplicationId=org.example.paico`。网关写入 `BuildConfig.DEFAULT_GATEWAY_ORIGIN`；本地 SDK 路径仍使用忽略的 `local.properties`。

## 登录与实时同步

- **内置网关**：默认使用 `https://paico.example.com` 和 OIDC Client ID `skiff-client`，网络/代理遵循 Android 系统默认设置。语言与主题默认跟随系统；登录页右上角仅提供语言切换，手机「我的」和平板「设置」可调整语言与主题。应用内品牌图标随实际主题变化。桌面启动图标默认浅色（`#F8F9FD`），支持系统主题图标；沿用默认启动入口 `MainActivityIndigo`。覆盖升级时恢复 manifest 默认状态；若系统因强行停止而不派送升级通知，之前启用的入口仍可用同一浅色图标打开应用，首次打开时恢复默认入口。
- **本地测试**：单元测试与 Instrumentation 可以在代码中注入 `Gateway("http://10.0.2.2:28130", "skiff-local-cli")`（模拟器中的 OIDC origin 映射到宿主机 `http://127.0.0.1:28130`，开发收件箱 `http://127.0.0.1:28135`）；`AppModel(application, gateway)` 支持测试代码注入，正式 Activity 不读取任何自定义网关配置。Instrumentation 脱网界面测试通过 ViewModel 调用 `AppModel.enterPreview()`，登录页无预览入口。
- **登录与续签**：OIDC Authorization Code + PKCE（S256）邮箱或短信验证码登录。手机号登录、绑定和更换共用可搜索区号选择。AndroidKeyStore AES/GCM + AtomicFile 在禁止备份的应用目录加密保存 access token、30 天滚动 refresh_token、过期时间、服务器与 Client ID；提前两分钟单飞续签，REST/SSE 401 续签后重试一次。短时网络错误保留会话，明确 `invalid_grant` / 吊销才退出登录。主动退出调用 `POST /api/logout` 并清除本地密文；升级后忽略旧自定义服务器配置，不匹配官方 origin 或 Client ID 的旧登录态会被本地清除。
- **实时同步**：`GET /notifications/stream`（当前 Bearer，不携带浏览器临时设备标识）驱动工作区与活跃传输失效事件；连接 ready、恢复前台、业务事件时补同步，合并等价快照，不做空闲列表轮询。节点通过独立 `GET /ws/node` 注册真实 Android 设备，仅声明文件传输能力，15 秒心跳；续签后使用 `registered.connection_id` 调用 `POST /api/v1/nodes/{nodeId}/renew-connection` 延长当前 WS 代次。断线后登记保留并显示灰点，重连使用新 Bearer。应用进程存活期间保持连接；Android 系统暂停或结束进程后需等待应用恢复运行。


## 核心能力

- **手机与平板适配**：手机（`<768dp`）采用单层派派协作顶栏与底部「对话 / 项目 / 设备 / 我的」四项导航栏，进入聊天窗或任意二级详情页隐藏底栏并切换返回顶栏，「我的」以极细描边分组卡片收纳账号与用量、技能、定时任务、偏好设置、隐私政策与退出登录；平板宽屏（`>=768dp`）采用派派协作 Web 同源三栏壳层，最左固定 `52dp` 窄图标导航栏（顶置派派协作图标、搜索与对话/项目/设备/技能/定时任务五模块，底部收纳通知铃铛与头像菜单直达账号中心、居中设置弹窗和退出登录），对话页顶部提供当前派派多标签 Tab 栏（状态圆环 + 标题 + 关闭 + 新建与派派详情抽屉入口），非对话页直抵顶部。支持深色/浅色/跟随系统与中英文即时切换。
- **独立派派与会话（方案 B2）**：艾拉（Ella）置顶，大头像及名称左对齐单行展示（平板 32dp / 14sp semibold，手机 36dp / 14.5sp semibold；头像 24% 圆角、无边框、中性灰底），简介在派派详情查看和编辑。主行在切回派派时优先打开待续写的草稿；其他时候展开/折叠快捷会话，无快捷会话时打开新草稿。仅折叠且有可见快捷会话时名称右侧显示轻数字，一级无聚合状态点或角标。行尾常驻 44dp 热区写信笔，独立点击打开或复用草稿并聚焦输入框。展开区 1dp 竖线对准头像中轴，选中块位于树线右侧约 12dp，普通已读行尾留白，仅执行中旋转橙环、待你处理红点外晕、完成未读绿点与侧栏顶栏 `+`、写信笔同轴；详情历史与顶部 Tab 保留状态圆环。一句话创建派派，自动进入新会话。侧栏优先展示未读、需要你、进行中及最近 24 小时普通会话，同级按消息时间倒序、ID 升序，到期仅在本地刷新；派派详情「会话 / 信息」双 Tab 保留所有历史和个人资料、技能、参与项目。待决策事项、执行、建组、项目关系与工作台配置确认（`question_card.workspace_action`，展示受影响派派并调用 `POST /api/v1/sessions/{id}/workspace-action`，409 失效置终态、设备智能体关停冲突保留卡片并提示）在对应会话确认或取消；历史卡保留终态，执行进度、结果摘要和故障原因回到原消息。派派资料仅提交修改字段，技能独立挂载或卸载，所有用户自有技能均可挂载、卸载、编辑和删除；平台内部系统技能不在用户界面显示。
- **会话草稿**：切换派派、会话或底部标签不会清除未发送的文本。切回派派优先恢复标为「草稿」的新会话，其次恢复有未发送文本的最近编辑会话；直接选择历史会话始终打开指定会话。每位派派仅占用一个普通新草稿，反复新建会聚焦原输入框。附件上传可先生成真实会话，但不释放草稿占用；首条消息发出或主动关闭后才可另开。艾拉委托独立于普通草稿。退出或切换账号会清除草稿。详见[统一会话交互规则](../../../docs/okf/services/多端客户端形态.md#统一工作台交互规则)。

- **技能库**：从平台推荐目录搜索、预览正文和参考文件，一键添加独立的个人副本；删除个人副本后可再次添加。也可手动输入、导入文件或通过公开 HTTPS 链接创建；详情展示只读参考文件列表。主应用不提供平台管理入口。
- **全局搜索**：对话列表与会话顶栏、手机一级页顶栏和宽屏左侧 `52dp` 导航栏的放大镜入口打开派派协作搜索界面（手机全屏、平板居中弹窗）。按消息、会话、项目（含项目组）分组，并可按派派、工作台或连接器来源筛选。输入去首尾空白后须为 1–200 Unicode 码点，225ms 防抖；连续输入会取消旧请求。高亮由服务端的码点区间经 `offsetByCodePoints` 转换为安全的纯文本样式，异常区间回退普通文本。点按消息加载原会话并滚动高亮约 1.8 秒，会话或项目结果直接打开原详情，兼容折叠的历史和已关闭的连接器会话；若对象已删除或不可访问，提示并刷新搜索。按需请求 `GET /api/v1/search`，不轮询；离线 Preview 提供中文/英文多词、emoji、历史会话、已关闭飞书和共享档案样本。
- **共享项目**：独立项目与项目组按创建时间混排，展示服务端不变编号、简短描述与关联派派头像。项目列表与详情优先读取结构化「任务 / 动态」（`projects[].tasks`、`activities`，兼容顶层投影与旧 `active_tasks`）：列表卡片预览前两条活跃任务与剩余数量，详情列出全部；任务卡展示四态圆环、标题、进展摘要与归属派派，点击直达来源会话，下方紧凑嵌套 `device_run`/`collaboration`/`needs_you` 动态，独立动态单独呈现，支持折叠按需加载历史已结项任务（`GET /api/v1/projects/{id}/tasks?status=all`）；活跃任务菜单支持主人手动标记完成（`POST /api/v1/tasks/{id}/complete`）、取消（二次确认 + `POST /api/v1/tasks/{id}/cancel`，含活跃设备执行时明确提示且不隐式停机）与编辑标题/摘要（`PATCH /api/v1/tasks/{id}`）；历史已完成/已取消任务使用同一更多菜单重新打开（`POST /api/v1/tasks/{id}/reopen`），成功后立即恢复为进行中并移回活跃任务，项目卡片同步更新，原会话和关联动态保留，不会重启或停止设备执行；请求期间禁用重复操作，失败保留原状态并提示重试。变更由 SSE `task.updated`/`project.updated` 增量同步。项目详情「设备」区按 `node_id` 合并实时别名展示 `node_relations[]` 单行用途备注（≤200 Unicode 字符，经 `PATCH /api/v1/projects/{id}/nodes/{nodeId}` 添加、编辑或传空清空，不绑定设备路由）。详情与消息共用原生 Markdown 渲染，支持标题、列表、代码、表格与 HTTP(S) 链接，不执行 HTML；项目详情支持自由 Markdown 共享信息、多对多派派及关系描述、组内下钻、升级和移入/移出；项目不绑定设备，也不自动创建派派。
- **对话附件**：输入框左侧「+」支持系统相册多选、拍照及文件选取；真实会话使用幂等上传标识，服务端草稿可跨端恢复、撤销或仅附件发送；删除未完成的附件禁止读取与发送，可重试撤销。单个最多 20 MiB、每条最多 5 个、图片合计最多 40 MiB，按服务端 5 GiB 云空间配额结算。图片使用同源 Bearer 加载及高清预览，文件通过 FileProvider 交予系统打开；不会将令牌放入链接。撤销、删除会话或派派后回收云空间；已落库的失败消息原地重试并复用原附件。普通已读无附件会话直接删除，其余需要确认。
- **扁平派派头像**：`app/src/main/assets/flat-avatars/` 内置普通 24 款与艾拉专属共 25 款双尺寸定稿扁平 PNG 及清单；所有派派头像按规范 ID 本地显示，统一 24% 圆角、无边框、无内边距及深浅主题默认/选中底色。艾拉可切换专属及普通头像，其他派派可选普通 24 款。包内资源损坏时仅按文件名匹配的扁平服务端文件校验缓存，旧 3D `soft-avatars/`、OpenGL ES 动态渲染器及下载缓存能力保留。
- **文件直传**：在在线目标设备详情页选择「发送文件」，原生 WebRTC reliable ordered DataChannel `skiff-file` 按 metadata JSON → ≤64 KiB 二进制帧 → end JSON 传输，接收端核对大小及 SHA-256。REST 和节点 WS 只发送元数据、SDP/ICE、状态及字节进度，数据不经过服务器，不占用云空间，无 TURN。默认 STUN `stun:stun.miwifi.com:3478`、`stun:stun.cloudflare.com:3478`；本机详情 → 连接设置可配置 STUN（留空恢复默认）。25 秒直连未建立即失败。
- **自动接收**：已验证文件通过 `MediaStore.Downloads` 的待提交条目原子发布至系统公共「Downloads/Skiff」，同名按序号保存并防覆盖；可在本机设备详情选择经 SAF 授权的自定义接收目录，临时文档写入后重命名发布。活跃传输仅保留内存状态与必要的临时流式文件，结束后清除；仅相应设备详情展示正在收发的文件和进度，完成或失败通过 Toast 和系统通知短暂提示（Android 13+ 需通知权限），无独立文件页或持久历史。
- **设备能力**：在线电脑/服务器按实际能力提供单次票据终端、内置 WebView `noVNC 1.7.0` 远程桌面；手机仅显示文件传输；浏览器仅在线时临时展示，不可选为设备、不可删除或接收文件。移动端本机不安装或扫描外部智能体；对所属在线非云电脑或服务器，可按其上报的探测清单启停可用智能体。
- **节点默认执行配置与确认**：设备上的模型与思考强度来自其外部 CLI 探测。个人电脑没有安装 CLI 时仍可上线，可在设备详情的「智能体」区点「+」查看支持的 Codex、Claude Code、Gemini、Agy 和 ZCode。派工确认只选择设备和可选执行目录；409 冲突会刷新选择卡片。「我的」显示派派、任务和闲置云空间。
- 云电脑、电脑和服务器共用一份节点列表。节点详情中的默认执行智能体、模型与思考强度只用于本设备执行的任务。云电脑详情以三色条展示派派、任务和闲置空间，同时列出各段大小及总配额。 所有持久设备支持在详情更多菜单修改别名，清空恢复上报原名；临时浏览器不支持。Codex 智能体菜单可查询和兑换重置卡，额度随 SSE 同步。在线电脑和服务器展示有效硬件负载。智能体列表展示模型、思考强度和套餐用量，更多菜单支持配置默认执行器；设备「智能体」区管理远程非云电脑或服务器上已探测的外部智能体。
- 平台管理台统一配置对话引擎、模型与思考强度；派派信息和输入区专注派派资料及交流，历史引擎切换标记仅保留在数据层。平台默认对话引擎暂不可用时提示稍后重试或联系管理员，设备页独立保留执行智能体配置。派派名称与简介只读展示，同行更多菜单打开居中编辑弹窗或删除确认；默认派派艾拉（Ella）不提供删除入口。头像选择格贴合图片边缘，以圆角描边标出选中项。发送时立即清空该会话的输入框。消息入库前发送失败，且用户未继续编辑时，恢复原草稿。
- **连接器**：派派详情的「信息 → 连接器」管理飞书（无需填写 chat_id）、企业微信智能机器人和自定义 Webhook。Webhook 可单独开启接收或发送，也可双向启用。首次开通接收或轮换密钥时可复制明文，之后仅显示提示。连接器会话在列表和标题显示来源，关闭后仍可在派派历史查看。

## 应用更新

启动时匿名检查一次稳定渠道；登录后可在手机「我的 → 关于」或平板头像菜单「设置 → 关于」查看版本并手动检查。使用网关的 `/release/v1/public/apps/skiff/check`，按本机 ABI、版本和构建号匹配（历史两段版本 `1.0` 查询时补为 SemVer `1.0.0`）。检查不携带会话令牌或 Cookie；强制更新不提供忽略入口。

Android 优先选择兼容 APK，仅从同源公开制品路径流式下载到私有缓存，显示百分比并可取消。SHA-256 与大小校验通过后才授权系统安装器读取；未获得安装未知应用权限时先引导系统授权。不提供 APK 时只允许打开无用户凭据的 HTTPS 外部更新链接。

## 云电脑

个人模式下，首次登录后完成三步云电脑设置；以后可在「设备 → 云电脑」独立修改对话与执行模型、管理已登录智能体。平台模式仅显示生效模型。授权会话只在登录页内使用，离开即请求取消；工作台通过增量与 SSE 同步，不轮询账号列表。

`CloudPreferencesUiTest` 在隔离 `*.uitest` 应用中运行，不接触真实网关；替身回调输入 `demo`。同一 AVD 先用原生手机视口运行，再临时调整分辨率与密度到平板视口运行；测完恢复尺寸和密度并关闭 AVD。

## 测试

```bash
# 离线单元测试
./gradlew testDebugUnitTest

# 对话侧栏、会话、排队与头像定向测试（仅 app 模块）
./gradlew :app:testDebugUnitTest --tests com.skiff.mobile.MemberInteractionTest --tests com.skiff.mobile.SessionTabsTest --tests com.skiff.mobile.ConversationRulesTest --tests com.skiff.mobile.ChatQueueTest --tests com.skiff.mobile.SoftAvatarCatalogTest

# 包含真实本机网关联调的全量验证与 APK 构建（需先启动 skiff-local）
# 测试自动通过本地管理员创建隔离身份；若启动栈与 Android 位于不同 worktree，
# 设置 SKIFF_LOCAL_DEPLOY_DIR 为启动栈所在的 deploy/local 目录（含 .env）。
SKIFF_GATEWAY_INTEGRATION=1 ./gradlew testDebugUnitTest assembleDebug --rerun-tasks

# 检查更新定向单测（匿名接口、兼容 APK、下载进度、校验、取消）
./gradlew :app:testDebugUnitTest --tests com.skiff.mobile.AppUpdaterTest

# Compose UI 集成测试（需启动 Android 模拟器或连接测试设备）
./gradlew connectedDebugAndroidTest

# 手动构建并更新安装专用测试 APK（不安装、不清理正式 App）
./gradlew assembleDebugAndroidTest
adb install -r app/build/outputs/apk/uiTest/app-uiTest.apk
adb install -r app/build/outputs/apk/androidTest/uiTest/app-uiTest-androidTest.apk
# 覆盖 applicationId 后，请把下面的示例改为同一基础包名
app_id=com.paico.app
adb shell am instrument -w ${app_id}.test/com.skiff.mobile.IsolatedAndroidJUnitRunner

# 在当前手机视口验证派派连接器和会话关闭，可将 zh/light 换成 en/dark
adb shell am instrument -w -e class com.skiff.mobile.MemberConnectorsUiTest \
  -e viewport phone -e language zh -e appearance light \
  ${app_id}.test/com.skiff.mobile.IsolatedAndroidJUnitRunner

# 全局搜索、项目任务/工作台确认与全页视觉截图回归（手机/平板，测试类内涵盖深浅主题）
adb shell am instrument -w -e class com.skiff.mobile.GlobalSearchUiTest \
  -e viewport phone ${app_id}.test/com.skiff.mobile.IsolatedAndroidJUnitRunner
adb shell am instrument -w -e class com.skiff.mobile.Stage2TasksWorkspaceUiTest \
  -e viewport phone ${app_id}.test/com.skiff.mobile.IsolatedAndroidJUnitRunner
adb shell am instrument -w -e class com.skiff.mobile.ProjectTaskReopenUiTest \
  -e viewport phone ${app_id}.test/com.skiff.mobile.IsolatedAndroidJUnitRunner
adb shell am instrument -w -e class com.skiff.mobile.WebStyleRedesignScreenshotUiTest \
  -e viewport phone ${app_id}.test/com.skiff.mobile.IsolatedAndroidJUnitRunner
# 更新专项：同一测试包分别执行手机与平板视口，测试内覆盖深浅主题和中英文
adb shell am instrument -w -e class com.skiff.mobile.AppUpdateUiTest \
  -e viewport phone ${app_id}.test/com.skiff.mobile.IsolatedAndroidJUnitRunner
# 宽屏使用同一模拟器临时调整 wm size / wm density 后将 viewport 改为 tablet；
# 测完须恢复原始 size/density 并关闭模拟器。
```

默认 Instrumentation APK `com.paico.app.test` 仅针对 `com.paico.app.uitest`（独立 Android UID、Keystore、文件和偏好）；上述兼容 Gradle 任务实际构建/执行 `uiTest` variant，正式 Debug APK 为 `com.paico.app`。测试应用使用持久测试存储，登录后验收通过无视觉元素的 `skiff-auth-state-signed-in` / `skiff-auth-state-signed-out` 语义标识判断状态，已登录则复用；专门的登录、登出、加密会话测试使用一次性独立存储。禁止清理、卸载或重装正式 App 的数据；测试安装使用 `adb install -r`。

在 Android 项目目录运行 `python3 scripts/generate_app_icons.py /path/to/skiff-app-icon-final`，按 `v3.0.0` 交付包 `manifest.json` 校验 SHA-256 并逐字节同步原件（不依赖第三方库）；加 `--verify-only` 校验 20 个 PNG 目标及 Adaptive XML，可再加 `--apk /path/to/app.apk` 核对 APK 内 PNG。传统 Launcher 使用 8-bit RGB、无 Alpha、无预裁圆角的方图，由系统裁切。Adaptive Icon 使用 108dp 画布 / 72dp 可见区 / 66dp 中央安全圆：432px（xxxhdpi）RGBA 透明前景独立于 RGB 纯色背景，四形完整落在安全圆内；Monochrome 为四形黑色剪影（各有双眼透明镂空），通知小图标为 24dp 单云耳白色剪影（mdpi 至 xxxhdpi 五档，24/36/48/72/96px）。应用内 `ic_skiff_dark` / `ic_skiff_light` 使用 1024px RGBA 原件，已带 SwiftUI 原生连续曲率圆角，直接显示而不二次裁切。`LauncherAssetsUiTest` 验证唯一启动入口、升级迁移和图标资产；`DisplaySettingsUiTest` 在隔离测试包内验证手机和平板不再提供独立图标选项、品牌图标随主题变化。

单元测试覆盖信令 DTO、浏览器筛选、零空闲轮询、续签单飞/重试/吊销、文件帧和校验、独立派派与项目关系、资料脏字段、系统技能隔离与平台推荐技能复制、会话任务与确认终态、工作台配置确认卡与项目任务/动态及设备用途备注、历史任务重新打开（已完成/已取消、请求负载、即时投影、幂等与失败原状）、瞬态记忆保存状态机（`saving`/`saved`/`idle`/90 秒兜底/重连清理/跨会话隔离）、24 小时会话优先级与到期重绘、原生 Markdown 和链接安全、附件上传/服务端草稿/撤销/重试/级联清理、派派连接器、签名密钥轮换与会话关闭，以及真实 HTTP multipart 和同源鉴权加密会话。连接测试还覆盖 AndroidKeyStore、本地原生双 PeerConnection、Compose 派派/项目/决策/附件流程、会话记忆保存轻提示、设备与智能体界面。网关联调使用独立测试身份、真实 OAuth2 refresh_token、节点 WS 代次续期和信令游标；不需要真实用户文件。

完整服务端协议见 [server/README.md](../../../server/README.md)。

## Android 消息推送

通过本地 Gradle 模块 `../../../third_party/network-base-push-android/network-base-push` 集成 network-base Push SDK（`hoewo/network-base@227d669`），不依赖私有 AAR。登录后以稳定安装 ID、派派协作 Access Token 初始化客户端，创建默认通知渠道，Android 13+ 非阻塞申请通知权限。SDK 根据品牌选择可用的官方适配器并以真实 Token 登记；退出前注销，迟到的 Token 不允许重新绑定退出的账号。点击通知 Intent 或 `skiff://` 使用统一深链，冷/热启动均经 REST 校验派派、会话及历史。Preview 不发真实推送请求。

厂商 SDK 接入点为 `SkiffPushAdapters.register(PushChannelAdapter)` 或 Java ServiceLoader；上游提供 `FcmChannelAdapter`、`XiaomiPushAdapter`、`OppoPushAdapter`、`VivoPushAdapter`、`HonorPushAdapter`，由官方 SDK 的 `VendorSdkBridge` 提供实际 Token/注销实现及通知点击 Intent。默认离线包不包含这些厂商二进制，因而没有厂商 Token；真机需同时配置厂商客户端 SDK、实际安装包名 及运维台服务端凭据。逻辑推送 `app_id="skiff"` 不变，正式切新包推送须在 `/skiff/operations/#push-panel` 切换厂商包名及对应凭据，安排单 channel 单 topic 的切换窗口。
