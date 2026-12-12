# 派派协作（PaiCo） · iOS / iPadOS

原生 SwiftUI 通用 App（iOS / iPadOS 17.0+），遵循根目录 [DESIGN.md](../../../DESIGN.md) 的 Linear 视觉体系。文件直连使用 SwiftPM 固定版本 `WebRTC 158.0.0`（原生 XCFramework，首次构建由 SwiftPM 下载并校验）；远程桌面内置随 App 打包的 `@novnc/novnc@1.7.0`（MPL-2.0 许可证与源码包随工程保留）。

## 打开与运行

```bash
open apps/mobile/ios/Skiff.xcodeproj
```

选择 **Skiff** Scheme 和已有 iPhone 或 iPad 模拟器按 `⌘R`。工程的 Debug / Release 都使用 [Config/Defaults.xcconfig](Config/Defaults.xcconfig)，无本地文件即可编译。默认 Bundle ID 为 `com.paico.app`，测试目标追加 `.tests`、`.uitests`。生产 Keychain service 取实际应用 Bundle ID。

在仓库根目录复制 `cp -n skiff.config.example.json skiff.local.json`，填写 `apple_bundle_id` 与 `gateway_origin` 后执行 `python3 apps/mobile/ios/scripts/import-local-config.py`。此命令只创建一次，不覆盖已有文件。也可手动新建 `apps/mobile/ios/Config/Local.xcconfig`，复制下列两行并替换为自己的值：

```xcconfig
SKIFF_BUNDLE_ID = org.example.paico
SKIFF_GATEWAY_ORIGIN = https:/$()/gateway.example.org
```

Xcode 直接读取该文件，不在构建时读取 JSON；后续修改本地文件并重新构建。用 `/$()/` 转义双斜杠，避免 URL 被当作注释。真机签名团队仅在本地配置；组织的 TestFlight/App Store 发布与签名配置保留在私有仓库，不提交到此工程。

- **内置网关**：`SkiffGatewayOrigin` 来自构建配置，缺失或无效时回退到 `https://paico.example.com`；OIDC Client ID 为 `skiff-client`。仅限服务端已开通账号登录。
- 网络使用系统默认代理，不提供服务器或代理设置。登录前右上角可切换语言；默认语言和主题均跟随系统。
- 主屏幕图标由系统选择：主图标 `AppIcon` 默认浅色，系统启用暗色图标时使用深色外观槽。应用内品牌图标实时随 SwiftUI 当前配色变化；系统启动画面保持原生空白，恢复登录态时由 SwiftUI 显示当前标记。
- **本机联调**：Debug/XCTest 通过 AppState 构造参数注入本机网关（`http://127.0.0.1:28130`、`skiff-local-cli`），不保存为用户偏好。本机开发验证码收件箱为 `http://127.0.0.1:28135`。
- **离线预览**：仅通过 Debug 启动参数 `--preview` 进入离线测试工作台；正式登录页不显示预览入口。离线预览复用包内普通 24 款扁平派派与艾拉专属头像供选择测试。追加 `--preview-stage2` 可完整体验同会话跨两项目并行任务、三类嵌套动态、独立动态、历史任务按需展开、完成/取消/编辑/重新打开、设备用途备注及工作台配置确认卡（含 409 失效与关停冲突）。追加 `--preview-project-tasks` 可验证旧服务 `active_tasks` 兼容投影、来源消息以及单个和成组的状态胶囊。追加 `--preview-global-search` 可搜索包含 emoji 的「飞书 12小时 / Feishu release」历史消息、已关闭飞书会话及项目共享档案。追加 `--preview-memory-hint` 可验证会话输入区正上方的记忆保存中与已保存极轻提示胶囊及跨会话隔离。

### 自动化验收存储与登录态

- XCTest 宿主启动时自动选择一次性测试空间，使用内存会话、独立偏好与文件目录；不读取或清理正式账号存储。
- 登录后流程的模拟器 UI 验收使用启动参数 `--ui-testing`（或 `SKIFF_TEST_MODE=persistent`），复用独立的 `<Bundle ID>.uitests` Keychain 和偏好。先检测无视觉元素的 accessibility identifier：`skiff-auth-state-signed-in-isolated` 直接进入工作台验收，`skiff-auth-state-signed-out-isolated` 才执行测试账号登录，`skiff-auth-state-loading-isolated` 等待恢复完成。正常用户界面使用相同状态标识但不带 `-isolated`，自动化辅助拒绝继续在该模式执行测试。
- 登录页、登录失败及登出专项验收使用 `--ui-testing-fresh`（或 `SKIFF_TEST_MODE=fresh`），每次创建独立空白空间；`--preview` 也始终使用一次性空间。无需卸载应用、重置模拟器或清理正常用户数据。

## 核心能力

- 视觉与组件统一对齐派派协作 Web / 桌面端设计体系（`SkiffTheme` 深浅双主题 token、`1pt` 极细描边与统一卡片/输入框/按钮/弹层组件）。登录页采用居中窄卡片与右上角语言切换；iPhone 提供单层顶栏与底部四入口（对话、项目、设备、我的），进入聊天与二级详情自动隐藏底栏；iPad 采用与 Web 一致的左侧 52pt 窄图标导航栏（顶置派派协作图标、五模块入口、底置通知铃铛与圆形头像菜单）、可折叠侧栏、顶部单行当前派派会话 Tab 栏与右侧悬浮派派抽屉，非对话主页面通顶衔接，详情页提供全局搜索入口。两端支持深浅主题与中英文切换。
- **身份与实时同步**：采用 OIDC Authorization Code + PKCE（S256）登录，支持邮箱与短信验证码。账号中心绑定或更换手机号前须验证已有联系方式。Keychain 以网关和 Client ID 绑定保存 access token、30 天滚动 refresh token 和 access token 到期时间；提前两分钟单飞续签，REST/SSE 401 时静默续签重试一次，只有明确凭据失效才退出，主动退出调用 `/api/logout`。通过 `GET /api/v1/workspace` 拉取快照并订阅 `GET /notifications/stream`，ready、恢复前台、网络恢复和业务事件驱动补同步；前台或网络恢复立即取消旧流和同步任务、清除退避、重新建立长连接并发起快照请求；原生 SSE 不携带浏览器标识头，空闲不轮询列表。
- **独立派派与会话（方案 B2）**：艾拉（Ella）置顶，支持自定义名称和头像；大头像及名称左对齐单行展示（iPad 32pt / 14pt semibold，iPhone 36pt / 14.5pt semibold；头像 24% 圆角、无边框、中性灰底），简介在派派详情查看和编辑。主行在切回派派时优先打开待续写的草稿；其他时候展开/折叠快捷会话，无快捷会话时打开新草稿。仅折叠且有可见快捷会话时在名称右侧显示轻数字，一级无聚合状态点或角标。右侧常驻 44pt 热区写信笔，独立点击打开或复用草稿并聚焦输入框。展开区 1pt 竖线对准头像中轴，选中块位于树线右侧约 12pt，普通已读行尾留白，仅执行中旋转橙环、待你处理红点外晕、完成未读绿点与侧栏顶栏 `+`、写信笔同轴；右侧详情历史与顶部 Tab 保留状态圆环。一句描述创建派派并进入新会话。未读、需要你、运行中始终可见，普通已读会话仅展示 24 小时内记录，本地计算下次到期后更新列表；派派详情「会话 / 信息」双 Tab 保留全部历史、状态恢复、独立编辑个人资料和挂载技能及参与项目。事项、项目关系、执行、建组与工作台配置确认（`question_card.workspace_action`，展示受影响派派及风险说明并调用 `POST /api/v1/sessions/{id}/workspace-action`，纳入「需要你」统计，409 失效置终态「已失效」，设备关停冲突保留待确认卡并清晰提示）在对应会话内处理，历史卡只读，Worker 状态及结果回到原消息；排队或执行中的任务可直接取消，待你确认的任务可在决策卡中取消。原消息发送失败可直接重试。
- **全局搜索**：对话顶栏的系统放大镜（外接键盘 ⌘K）打开原生搜索抽屉。按全部、消息、会话、项目范围及派派和来源渠道筛选；输入防抖与取消过期请求，按服务端 Unicode 码点区间原生高亮，直接打开历史/已关闭会话并定位目标消息，或进入项目、项目组详情。
- **派派协作**：原会话卡片显示目标派派、状态、进度或回执，点卡片进入接单会话查看详情和处理确认。接单会话显示来源派派。输入框上方居中悬浮显示「正在运行中」和「需要你」胶囊。前者按会话去重，后者可定位本地确认卡，或打开其他派派的待确认会话。有后台 Worker 或待确认时仍可发消息。协作卡、状态胶囊与会话提醒随 SSE 触发的工作台增量原地更新。后台异步保存个人记忆期间，SSE 瞬态事件 `memory.save.status` 按 `session_id` 在对应激活会话输入区正上方展示极轻胶囊提示（「正在保存记忆…」90 秒兜底过期，「已保存记忆」3 秒自动收起），不落盘且不进入通知中心，SSE 重连或登出即清理。
- 从派派详情的「信息 → 连接器」添加飞书（首次交互识别窗口，无需填写 chat_id）、企业微信智能机器人或 Webhook。派派可以设置允许的发送者、启停连接器并查看连接状态及最近测试结果。
- **技能库**：平台内部技能不进入个人技能库或派派技能选择器。个人技能可编辑、删除与自由挂载；个人库为空时直接展示可一键复制的推荐技能；iPad 未选中个人技能时右侧始终显示推荐目录。「添加技能」默认打开平台推荐目录，支持搜索、正文与参考文件预览、一键复制到个人技能库，删除副本后可再次添加。自定义技能保留 Markdown 正文、文件导入及公开 HTTPS 链接。
- **共享项目**：项目组和独立项目按创建时间混排，使用服务端不变编号 P-xxx / PG-xxx，派派可多对多关联，编辑关系描述与 Markdown 共享信息。项目创建、组升级/合并/解散不自动创建或删除派派，不绑定设备。项目详情提供与「关联派派」视觉对称的「设备」用途备注区，按 `node_id` 合并设备实时别名，经 `GET/PATCH /api/v1/projects/{id}/nodes` 添加、编辑或清空单行用途备注（≤ 200 Unicode 码点）。项目列表卡片、项目组子项目及项目详情统一展示结构化「任务 / 动态」（优先 `projects[].tasks` / `activities`，兼容顶层投影与旧服务 `active_tasks`），四态状态圆环呈现任务进展、紧凑嵌套设备执行/派派协作/待确认动态并单列独立动态，点击直达来源会话并按需加载未缓存历史与定位高亮消息；支持展开按需拉取历史已结项任务（`GET /api/v1/projects/{id}/tasks?status=all`），活跃任务 `...` 菜单提供标记完成、编辑标题/摘要与二次确认取消（不隐式停止设备执行并提示仍在运行的设备任务）；已完成或已取消的历史任务 `...` 菜单提供「重新打开 / Reopen」，调用 `POST /api/v1/tasks/{id}/reopen`（可选摘要），成功后用返回的任务对象同步项目和工作台的活跃任务与共享历史缓存，恢复进行中且清空结项时间，不改变关联设备执行；失败保留原状态并提示重试。由 `task.updated` / `project.updated` SSE 与 `workspace/delta` 实时增量刷新。对话内项目关系提议经用户明确确认后提交。
- **连发与停止**：回复期间输入栏仍可编辑、管理附件及默认排队发送；普通消息和飞书、企业微信、Webhook、其他会话转发的排队消息均可立即发送或取消。跨派派来信标出来源派派，由原协作卡管理撤回。可原生按钮一键停止生成，保留已停止的部分回复，并继续显示后台任务与协作。所有状态随 SSE 更新。
- **会话草稿**：切换派派、会话或底部标签不会清除未发送的文本。切回派派优先恢复标为「草稿」的新会话，其次恢复有未发送文本的最近编辑会话；直接选择历史会话始终打开指定会话。每位派派仅占用一个普通新草稿，反复新建会聚焦原输入框。附件上传可先生成真实会话，但不释放草稿占用；首条消息发出或主动关闭后才可另开。艾拉委托独立于普通草稿。退出或切换账号会清除草稿。详见[统一会话交互规则](../../../docs/okf/services/多端客户端形态.md#统一工作台交互规则)。

- **会话附件**：对话输入框左侧 + 支持相册、真机拍照、系统文件、粘贴与拖入；每条最多 5 个附件、单个 20 MiB、图片合计 40 MiB。上传使用真实会话和上传幂等键，服务端草稿可跨端恢复和撤销；图片经同源 Bearer 鉴权加载，其他文件通过系统共享打开。仅附件也可提交；删除会话/派派由服务端级联释放云空间。
- Webhook 可独立开启接收和发送，分别设置签名密钥。接收端支持七种来源适配器，最近投递可打开对应会话。发送端支持 HTTPS、POST/PUT、自定义签名头、回复回传与事件订阅。会话列表显示来源渠道，关闭后仍可从派派历史查看消息。
- **Markdown**：会话及共享信息使用 SwiftUI 原生块级排版，包括标题、列表、表格、代码与安全 HTTP(S) 链接，不执行 HTML。
- **扁平派派头像**：`Resources/FlatAvatars/` 内置 24 款普通与艾拉专属共 25 款双尺寸定稿扁平 PNG，所有派派头像按规范 ID 本地显示：24% 圆角、无边框、无内边距及深浅主题默认/选中底色。艾拉可切换专属及普通头像，其他派派可选普通 24 款。原 `Resources/SoftAvatars/`、旧 ID 映射、Metal 动态渲染器及 `BotAvatarCache.swift` 下载校验能力完整保留。
- 云电脑、电脑和服务器共用一份节点列表。节点详情中的默认执行智能体、模型与思考强度只用于本节点的 Worker。云电脑详情以三色条展示派派、任务和闲置空间，同时列出各段大小及总配额。 所有持久设备支持在详情更多菜单修改别名，清空恢复上报原名；临时浏览器不支持。Codex 智能体菜单可查询和兑换重置卡，额度随 SSE 同步。在线电脑和服务器展示硬件负载。浏览器只在在线时可见。智能体按模型分组展示剩余额度和重置时间，长按可看完整描述。云电脑可使用平台或个人配置的外部 CLI。未安装 CLI 的个人电脑仍可上线，在设备详情点「+」查看 Codex、Claude Code、Gemini、Agy 和 ZCode；iOS 本机不安装或扫描 CLI。
- 平台管理台统一配置对话引擎、模型与思考强度；派派信息和输入区专注派派资料及交流，历史引擎切换标记仅保留在数据层。平台默认对话引擎暂不可用时提示稍后重试或联系管理员，设备页独立保留执行智能体配置；HTTP 层透传 409 `SESSION_CLOSED`，供界面识别已关闭会话。派派名称与简介只读展示，同行更多菜单打开居中编辑弹窗或删除确认；默认派派艾拉（Ella）不提供删除入口。头像选择格贴合图片边缘，以圆角描边标出选中项。
- **原生节点连接**：登录后以当前 Bearer 建立 `GET /ws/node`，仅声明 iOS 文件传输能力，每 15 秒发送心跳。保留持久设备登记，后台/断线显示离线灰点；滚动令牌通过 `POST /api/v1/nodes/{nodeId}/renew-connection` 延长已登记连接代次，重连使用最新 Bearer。
- **P2P 文件**：在在线目标设备详情选择待发送文件，本机自动接收。WebRTC `skiff-file` 可靠有序 DataChannel 传输 metadata JSON、≤64 KiB 二进制块及 end JSON，接收端检查文件名、大小与 SHA-256，独占原子重命名保存，同名自动加序号。默认直存 App `Documents/`，在系统「文件」App → 我的 iPhone / iPad → **派派协作** 直接可见；可选安全作用域书签，将已验证文件复制到所选文件夹。
- **直连限制**：默认 STUN 为 `stun:stun.miwifi.com:3478` 和 `stun:stun.cloudflare.com:3478`，应用偏好 `transfer.stun`（字符串数组）可配置其他 STUN，非 STUN 项无效。无 TURN、无云端文件中转或存储。REST 仅创建/取消会话与交换有界信令；SSE `transfer.signal` 唤醒游标读取，`transfer.updated` 驱动活跃进度。25 秒建连失败即结束；仅相关节点详情显示活跃发送/接收，完成后移除并提示 Toast/系统通知，无独立文件页或历史记录。iOS 进入后台暂停节点连接，不承诺系统挂起后持续接收。
- **远程操作**：实际具备相应能力的在线节点支持单次票据终端及内置 `WKWebView/noVNC` 远程桌面。对话内派工确认选择设备，执行配置由目标节点默认智能体决定；不提交派派级引擎、模型、思考强度覆盖。

## 应用更新

iPhone 与 iPad 启动时匿名检查一次稳定渠道，登录后可在手机「我的 → 关于」或 iPad「设置 → 关于」手动检查。请求网关 `/release/v1/public/apps/skiff/check`，使用实际版本和构建号（历史两段版本 `1.0` 查询时补为 SemVer `1.0.0`）；iPad 优先查询 `ipados`，仅在 `latest=null` 时回退查询 `ios`。请求不携带令牌或 Cookie。新版本展示版本号、发布说明，强制更新不提供跳过入口。只通过系统打开无用户凭据的 HTTPS 外部链接（TestFlight / App Store），不下载或自行安装应用。

更新专项通过 `-only-testing:SkiffTests/AppUpdateTests` 验证匿名请求、iPad 回退、强更及外部链接校验；固定 iPhone 与 iPad 串行渲染实际设置页和更新弹窗，附带四种主题/语言截图，测完立即关机。Apple Silicon 上可追加 `ARCHS=arm64 ONLY_ACTIVE_ARCH=YES`，避免模拟器测试目标误编译 x86_64 与本地 Swift Package 架构不匹配。

## 主要代码结构

| 文件 | 职责 |
| --- | --- |
| `Skiff/AppUpdateService.swift` | 独立匿名检查更新、强更提示与 HTTPS 外部更新入口 |
| `Skiff/Network.swift` | OIDC PKCE 登录、Keychain 滚动令牌、单飞续签与统一 Bearer API 客户端 |
| `Skiff/Notifications.swift` | SSE 流增量解析、心跳超时与指数退避重连 |
| `Skiff/BotAvatarCache.swift` | 按 `avatar_filename` 的内存与磁盘头像缓存及短期票据兑换 |
| `Skiff/DeviceTransfers.swift`、`DeviceViews.swift` | 原生节点 WS、WebRTC DataChannel、SHA-256 原子落盘、活跃传输状态、目录书签、终端与 `noVNC` 视图 |
| `Skiff/Models.swift`、`AppState.swift` | 领域模型、24 小时会话收敛、项目关系、附件草稿、实时事件合并 |
| `Skiff/LinearStyle.swift`、`SkiffApp.swift`、`WorkbenchViews.swift`、`BotViews.swift`、`Editors.swift` | 派派协作双主题设计 Token（`SkiffTheme` / `LinearStyle`）、统一基础组件库与 iPhone/iPad 核心界面 |
| `Skiff/GlobalSearch.swift` | 全局搜索协议、Unicode 码点高亮、原生搜索抽屉与离线搜索 |
| `Skiff/MemberConnectorViews.swift` | 派派连接器原生表单、一次性密钥和投递记录 |

## 云电脑

个人模式下，首次登录后完成三步云电脑设置；以后可在「设备 → 云电脑」切换对话与执行模型、添加或移除智能体。授权会话只在登录页内使用，离开即请求取消；除了打开该会话时的状态检查，模型与账号变化通过工作台增量和 SSE 同步。平台模式只显示生效模型。

离线 UI 用例 `SkiffUITests/SkiffUITests/testCloudOnboardingAndManagementMatrix` 复用隔离 Preview，覆盖中英文、深浅主题、两种登录方式和最后一个账号的二次确认。手动使用 Debug 启动参数 `--preview --ui-testing-fresh --preview-cloud-onboarding`；把最后一个参数替换成 `--preview-cloud-managed` 或 `--preview-cloud-platform` 可直接查看对应详情页。替身回调输入 `demo`，不会打开外部浏览器。

## 构建与测试

更新 M3 四形抱团收心图标资产时，从仓库根目录执行 `swift apps/mobile/ios/scripts/generate-app-icons.swift /path/to/skiff-app-icon-final`，按 `v3.0.0` 交付包 `manifest.json` 校验 SHA-256 并逐字节同步主屏幕图标与应用内标记。主屏幕 `AppIcon` 的默认浅色和深色外观槽均使用 1024×1024、8-bit RGB、无 Alpha 的满画幅方图，由系统裁切；`BrandIconDark` / `BrandIconLight` 为 1024×1024、8-bit RGBA，原件已带 SwiftUI 原生连续曲率圆角与透明角，`SkiffMark` 直接显示，不再二次裁切。

```bash
# 通用 Simulator Debug 构建
xcodebuild -project apps/mobile/ios/Skiff.xcodeproj -scheme Skiff \
  -configuration Debug -sdk iphonesimulator \
  -destination 'generic/platform=iOS Simulator' \
  -derivedDataPath apps/mobile/ios/DerivedData CODE_SIGNING_ALLOWED=NO build

# 离线单元测试（包含实际本机 WebRTC DataChannel、Keychain、SSE 401 重试与双主题截图）
# 先等待指定模拟器启动完成，避免原生截图用例的 UIWindowScene 尚未连接。
xcrun simctl list devices available
# 选用本机已有设备，设置 SIMULATOR_ID 为其 UDID。
xcrun simctl bootstatus "${SIMULATOR_ID:?select an existing iOS simulator}" -b
xcodebuild -project apps/mobile/ios/Skiff.xcodeproj -scheme Skiff \
  -configuration Debug -destination "platform=iOS Simulator,id=$SIMULATOR_ID" \
  -derivedDataPath apps/mobile/ios/DerivedData \
  -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1 \
  CODE_SIGNING_ALLOWED=YES CODE_SIGN_IDENTITY=- -only-testing:SkiffTests test
xcrun simctl shutdown "$SIMULATOR_ID"

# 真实本机网关联调（需先启动 skiff-local；Identity 禁止自动开户）
# 每台模拟器、每轮测试使用独立前缀与三个预开通账号。
prefix="$(uuidgen | tr '[:upper:]' '[:lower:]')"
SKIFF_LOCAL_ENV_FILE=deploy/local/.env PYTHONPATH=deploy/local python3 -B -c 'import sys; from register_user import register; [register("ios-"+s+"-"+sys.argv[1]+"@example.test") for s in ("devices","sse","qa")]' "$prefix"
TEST_RUNNER_SKIFF_LIVE=1 TEST_RUNNER_SKIFF_LIVE_PREFIX="$prefix" xcodebuild -project apps/mobile/ios/Skiff.xcodeproj \
  -scheme Skiff -configuration Debug \
  -destination "platform=iOS Simulator,id=$SIMULATOR_ID" \
  -derivedDataPath apps/mobile/ios/DerivedData \
  -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1 test
xcrun simctl shutdown "$SIMULATOR_ID"
```

将 `SIMULATOR_ID` 改为已有 iPad 模拟器的 UDID 并重新预开通一组三个账号，即可跑 iPad 完整测试。验收仅复用这两台模拟器，禁止创建或克隆模拟器。真实网关联调覆盖独立派派、项目/项目组 CRUD、不变编号、关系描述、Markdown、会话项目关系确认、附件上传/鉴权读取/取消/仅附件发送/级联删除、真实 SSE 更新及原有节点、WebRTC、终端/noVNC 契约；截图附件由实际 SwiftUI 在两种主题和中英文环境渲染。原生 App 不使用浏览器模拟 UI。

连接器专项测试使用独立离线预览。固定 iPhone、iPad 按顺序运行 `-only-testing:SkiffUITests/SkiffUITests/testMemberConnectorFormsAndClose -only-testing:SkiffUITests/SkiffUITests/testMemberConnectorLifecycle -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1`。从 XCTest 结果导出界面截图，每台测试结束后立即关机。

云电脑智能体与共享用量专项验收使用 `-only-testing:SkiffTests/NodeQuotaTests -only-testing:SkiffUITests/NodeQuotaUITests -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1`，覆盖远端 API 契约夹具、离线预览、默认执行切换、模型目录和偏好保存、分组用量气泡及管理权限。按上述固定设备顺序串行执行，每台测试完成后立即关机；从 result bundle 导出中英文、深浅色真实截图。

全局搜索专项使用 `-only-testing:SkiffTests/GlobalSearchTests -only-testing:SkiffUITests/GlobalSearchUITests -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1`。固定 iPhone 与 iPad 串行运行，测试后立即关机，截图从 result bundle 导出。

工作台配置确认、设备用途备注与项目任务/动态专项使用 `-only-testing:SkiffUITests/Stage2TasksWorkspaceUITests -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1`（离线 `--preview-stage2` 样本），在固定 iPhone 与 iPad 上串行覆盖深浅主题与中英文实拍截图，每台测试后立即关机。

历史任务重开专项使用 `-only-testing:SkiffTests/ProjectTaskReopenTests`（接口夹具及离线预览）与 `-only-testing:SkiffUITests/ProjectTaskReopenUITests`（`--preview-stage2` 隔离预览，项目列表与详情菜单、历史区到活跃区回流、深浅主题及中英文截图）。复用固定 iPhone，禁用并行执行及模拟器克隆，测完立即关机。

异步记忆保存轻提示专项使用 `-only-testing:SkiffTests/MemorySaveHintTests -only-testing:SkiffUITests/MemorySaveHintUITests -parallel-testing-enabled NO -maximum-concurrent-test-simulator-destinations 1`（离线 `--preview-memory-hint` 样本），覆盖 `memory.save.status` 状态机、90 秒兜底、SSE 重连清理、跨会话隔离与 iPhone/iPad 深浅双色中英文实拍截图，每台测试后立即关机。

软键盘专项：在对应模拟器断开硬件键盘，设置 `TEST_RUNNER_SKIFF_SOFTWARE_KEYBOARD=1` 并运行 `-only-testing:SkiffUITests/SkiffUITests/testProfileAndComposerSoftwareKeyboard`，核验输入栏和派派名称/简介居中弹窗不被真实系统键盘遮住。其余验收可保留外接键盘模式（iPad 用于 ⌘K）。

完整服务端协议见 [server/README.md](../../../server/README.md)。

## APNs 消息推送

Xcode 本地 Swift Package `../../../third_party/network-base-push-apple` 来源为 `hoewo/network-base@227d669`。iPhone/iPad 登录后请求通知权限、接收 APNs Token，以稳定安装 UUID 登记 `ios` / `ipados`、`apple`、`apns`；Debug 使用 sandbox/development，Release 使用 production。退出前调用 SDK 注销。正在查看同一会话时静默刷新；其余远程通知正常展示。点击通知或 `skiff://bot/<botId>/session/<sessionId>` 通过 REST 校验会话归属并读取历史，目标不可用回对话首页。预览及隔离 UI 测试不注册真实 APNs。

自动签名须为实际应用 Bundle ID 启用 Push Notifications capability。正式切换新包推送时，在运维台 `/skiff/operations/#push-panel` 为逻辑应用 `app_id="skiff"` 将 APNs Bundle ID 切换为签名包的实际值，配置 Team ID、Key ID、完整 `.p8` 与签名环境后，可用签名真机验证；单 channel 单 topic，须安排切换窗口，私钥不打入客户端。无签名模拟器构建保持可用。
