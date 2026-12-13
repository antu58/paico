# 派派协作 · 原生移动端

| 客户端 | 技术与最低系统 | 构建、运行与测试 |
| --- | --- | --- |
| iPhone / iPad | SwiftUI，iOS / iPadOS 17+ | [iOS / iPadOS 指南](ios/README.md) |
| Android 手机 / 平板 | Kotlin、Jetpack Compose、Material 3，Android 11+（API 30） | [Android 指南](android/README.md) |

默认网关 `https://paico.example.com` 仅为示例。Android 读取仓库根目录 `skiff.local.json`；iOS 可用 `python3 apps/mobile/ios/scripts/import-local-config.py` 从同一文件生成本地 `Config/Local.xcconfig`。详见[本地配置](../../README.md#本地配置)。

Apple Bundle ID 与 Android `applicationId` 默认均为 `com.paico.app`。iOS 测试目标追加 `.tests` / `.uitests`，通过 TestFlight/App Store 分发正式应用。Android UI 测试隔离包与 Instrumentation APK 分别追加 `.uitest`、`.test`；`namespace=com.skiff.mobile` 与源码路径保持不变。

双方与 Web/Electron 共用账号、独立派派会话、共享项目与项目组、技能、设备及后端 SSE 实时事件。两端在「派派详情 → 信息 → 连接器」管理飞书（无需填写 chat_id）、企业微信智能机器人和自定义 Webhook。会话列表显示来源，关闭后可在派派历史中查看。派派资料以只读名称、简介和更多操作菜单展示，输入区只保留消息相关操作；历史引擎切换标记仅保留在数据层。移动端采用系统导航，支持中英文、深浅主题以及手机/平板自适应布局。

- 对话顶栏提供全局搜索，iPad 支持 Cmd+K。搜索跨派派消息、会话、项目和项目组，可按范围、派派及来源筛选；点击消息定位原会话气泡，点击项目进入对应详情，兼容历史和已关闭连接器会话。
- 个人电脑可在未安装任何 CLI 时上线。在设备详情的「智能体」区点「+」，查看支持的 Codex、Claude Code、Gemini CLI、Agy、ZCode、GitHub Copilot CLI、Cursor CLI 和 Kimi Code CLI。设备的原生用量与账号的云空间分别展示。
- 个人云端模型模式下，首次设置依次登录智能体、选择对话模型、选择云端执行模型；后续在「设备 → 云电脑」修改模型和管理登录。平台统一配置时，两项模型只读，物理电脑智能体继续在各自设备页配置。[云端模型与受控登录契约](../../docs/okf/services/云端模型与受控登录.md)
- 项目列表显示活动任务摘要，详情列出全部；主人可完成、取消或编辑活跃任务，也可重开历史任务，任务状态变更不隐式停止设备执行。点有来源会话的任务即可进入对应派派的原对话，输入框上方居中悬浮的全圆角胶囊可打开运行或待确认清单。
- **对话侧栏**：左侧三角独立展开快捷会话，无快捷会话时保位隐藏；派派主行仅显示头像、名称与简介及行尾常驻写信笔（44pt/dp 热区）。写信笔直接打开或复用草稿并聚焦输入框，四态集中于展开的二级会话行尾，与侧栏顶栏 `＋`、写信笔同轴；详情历史及顶部 Tab 保留状态圆环。
- **新会话草稿**：同一派派重复新建复用内存草稿，首条消息幂等提交或有效附件上传单飞准备真实会话，成功落库后原地转为真实会话并进入历史与 SSE 同步。未使用草稿关闭、退出账号或重启即丢弃，取消文件选择不创建会话；服务端保守隐藏无业务引用的历史纯空壳。详见[统一会话交互规则](../../docs/okf/services/多端客户端形态.md#统一工作台交互规则)。

- 回复期间可继续输入、管理附件和发送。普通消息与渠道转达可在排队时取消或立即发送。跨派派来信标出来源派派，撤回由原协作单处理。停止生成保留部分回复并显示「已停止」，不影响后台设备任务和协作，队列状态由 SSE 同步。
- 对话附件上传到真实会话的云空间，已上传草稿可跨端恢复；单个最多 20 MiB，每条最多 5 个，图片合计最多 40 MiB。任务派工先确认设备，结果回到原会话。
- 移动端本机仅提供 P2P 文件收发，不在手机上执行智能体或探测外部 CLI；可根据非云执行设备上报的探测清单管理可用智能体。在线电脑/服务器具备对应能力时才可开启终端和远程桌面；直传不经过云空间，不承诺后台挂起后的持续连接。
- 四端统一展示 24 款扁平派派头像（无边框 24% 圆角方）；按需记忆保存通过 `memory.save.status` 在来源会话显示瞬态轻提示，不落盘、不进通知中心。
- 移动端通过账户级工作台快照与独立通知 SSE 同步，不以定时轮询代替实时更新。

协议与业务边界见 [多端客户端形态](../../docs/okf/services/多端客户端形态.md) 和 [服务端接口](../../server/README.md)。

## 消息推送

iOS/iPadOS 的 APNs 客户端与 Android 官方厂商通道适配入口已接入 network-base 本地 SDK，使用派派协作 OAuth2 Access Token 访问同源 `/push`（不传用户 ID）。真实登录登记安装设备、退出解绑；通知点击经业务 REST 验证所属派派与会话，加载最新历史，失效回首页。Preview 不请求真实推送。SSE 保持在线同步的唯一业务事件通道。

Apple 真机须为新 Bundle ID 启用 Push Notifications 签名能力；Android 真机需要按新应用包名打包相应官方厂商 SDK/适配器及客户端配置。逻辑推送 `app_id="skiff"` 与 `skiff://` 深链不变，正式切换新包推送时须在 `/operations/#push-panel` 切换 APNs Bundle ID 与厂商包名并安排切换窗口（单 channel 单 topic）。详见 [iOS](ios/README.md)、[Android](android/README.md) 与 [推送配置](../../deploy/dev/README.md#消息推送配置)。
