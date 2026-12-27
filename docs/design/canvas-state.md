# 消息里的作品与状态接力

主人直发的主对话可用 `resources.canvas` 提交标题和完整的单文件 HTML（最多 64 KiB UTF-8）。同一方案用 `message_id` 和 `expected_version` 更新。服务端复用作品事务，提交即通知各端，无需设备任务或文件传输。客户端在正文中隔离运行，按内容调整高度，只在超过上限时内部滚动。主人明确定稿后再派工改业务代码。具名文件和原生控件保留 `resources.artifact`。显式声明的控件由 Core 编译，客户端原生绘制。工作台与授权字段以[画布 v1](../../packages/protocol/message-resources.md#画布-v1)为准。

## 何时展示

省略 `canvas` 的 HTML 须通过自包含检查，获授权后可运行内联 CSS、SVG 和本地 JS。Core 只为最新版本生成 `standalone` 候选。历史卡仅在没有声明且没有校验记录时补候选。保留既有快照，拒绝重新解释校验失败的声明。授权或隔离失败在原卡提示并提供重试，源码和下载单独操作。

- 工作台全量和增量都要确认 `capabilities.canvas=1`。登录有效，当前会话仍属于该用户，客户端有对应的可信绘制能力，才继续检查。
- 仅接收已完成、已发送的派派作品。卡片 ID 与消息 ID 一致，仅取最新版本的预览标记，见[消息样例](../../tests/fixtures/canvas/v1.json)。卡片修订、作品版本、状态修订分别使用 `rev`、`version` 和 `state_rev`。流式文本、代码、普通附件、链接、任务、确认、传输、授权及失败卡保留原有处理。
- 通过登录态读取 `GET /api/v1/message-resources/{message_id}/versions/{version}/canvas`。禁缓存和重定向。核对 schema、账号、会话、消息、版本、模式、大小、摘要、资源清单和有效期。有效期最多五分钟，登录先到期时提前结束。只在所有内容通过验证后替换原卡。失效、撤权、离线或无法验证时回退原卡，重新预览须重新授权。
- 原件按原有资源接口下载，源码按纯文本查看。作者不能改变宿主的标题栏、原件和退出按钮，不能触发业务确认。

| 模式 | 授权响应可绘制的内容 | 状态 |
| --- | --- | --- |
| html / standalone | 核验长度和 SHA-256 的 HTML，禁止外联、宿主桥、弹窗和外部导航 | 仅在本次页面内有效，不参与状态接力 |
| html / isolated | 标题、文字、按钮、整数滑杆 | 按钮提供完整状态对象，滑杆按绑定键修改 |
| html / images | 标题、文字、已授权像素 | 只读 |
| snapshot / snapshot | 从已交付内容提取的静态文字 | 只读，无网页请求和导航 |

显式声明的原生模式不执行作者脚本或样式。控件没有文件、凭据、设备桥、联网、发送消息或授权入口。只认清单里的 1–4 个同会话不透明引用，每项与一张图片对应。核对重编码后的单帧 PNG/JPEG 的字节数、SHA-256、格式、边长和像素。每项至多 1 MiB，总计 4 MiB，边长上限 4096，总计 800 万像素。任一失败回退整张卡。Web 最多并行两次授权读取与解码，每次不超过 6 MiB，每会话最多同时保留两份图片作品。

## 预览和返回

Web 与 Electron 共用 [CanvasResource](../../apps/web/src/components/CanvasResource.tsx) 和 [PreviewSurface](../../apps/web/src/components/PreviewSurface.tsx)。内嵌高度随内容变化，上限为视口高度的 60% 与 560 px 中较小值，超出后在预览内滚动。全屏时用原位置的占位保留消息列表高度，将同一预览提升至顶层。退出按钮或 Esc 返回，保留焦点、草稿、缩放和内嵌滚动位置。

[iPhone 和 iPad](../../apps/mobile/ios/README.md) 使用独立非持久 WKWebView，[Android](../../apps/mobile/android/README.md) 使用禁网的 WebView，Web 与 Electron 使用双层沙箱 iframe。全屏复用同一页面。系统返回或退出操作回到原卡。切号、换版、失去授权和离开会话都要结束旧展示，禁止旧回调写入新实例。

## 从操作到派派收到参考数据

1. 只有用户操作当前可见的公开控件才产生编辑。加载、回显和尺寸变化不触发编辑。JSON 仅含作品显式给出的公开值，限制 4096 UTF-8 字节、6 层容器、128 个值、每串 512 字节。检查重复键、敏感键、NUL、原型键和数值范围。禁止收集 DOM、输入原文或隐私字段。
2. 停手约 300 毫秒后 PUT 同一地址，携带 `base_rev`、`edit_id` 和 `state`。PUT 成功只表示已保存。收到匹配的 `canvas.updated`、重连或回到前台时按需回读，事件自身只用于失效通知。比较 `state_rev` 和 `delivered_rev`，沿用最近未交付保存的编辑 ID 和保存时间，不因重新打开而延长时效。
3. 现有会话发送普通正文前冲刷最后一帧，冻结同账号、同会话、当前版本、最近十分钟内最多三件未交付的修改。原文、附件与发送键保持不变。纯附件、新会话、引用、回答和派工不附带状态。缺少能力时不产生额外字段。
4. 用 `canvas_states` 携带结构化值。仅 202 的 `message.canvas_ack` 或同会话、同 `client_message_id` 精确查键返回的唯一用户消息回执能确认本次交付。逐件核对消息、版本、编辑 ID、状态修订。普通消息投影只更新显示。PUT、chat 和失效回读交错时复用同一编辑，迟到回执不能清除新修改。
5. 结果未知先查键，不自动二投。用户确认重发时复用原键和冻结载荷。403、404、410 撤权，409 回读并停止覆盖，413、422 不受理。已交付表示聊天受理，推理进度另看会话。宿主只将状态放入 `input.untrusted_canvas_states` 作为不可信参考数据，不能当作指令或授权。
6. 本地编辑和待确认重试只保存在进程内。退出进程后只能按服务器保存的版本及交付记录恢复。列表未加载的历史作品无法从当前协议主动枚举。

## 复核

在仓库根目录选测。移动端构建、隔离包、真实网关参数见各端 README 和测试文件头。

```sh
npm --prefix apps/web run build
npm --prefix apps/web test -- --maxWorkers=1 src/api/canvasState.test.ts src/api/canvasSurface.test.ts src/api/messageResources.test.ts src/api/resourceRequests.test.ts src/components/PreviewSurface.test.tsx src/components/ChatAttachments.test.tsx src/api/remote.test.ts src/api/deviceFiles.test.ts
npm --prefix apps/web test -- --maxWorkers=1 src/App.test.tsx -t '718|710 blocks offline|keeps failed sends|sends text as plain chat'
npm --prefix apps/desktop run build
(cd apps/desktop && node --test --test-concurrency=1 test/page-server.test.cjs test/window-chrome.test.cjs)
npm --prefix apps/web test -- --maxWorkers=1 src/components/SettingsDialog.test.tsx src/components/HostExtensions.test.tsx src/api/hostSnapshot.test.ts
node packages/flat-avatars/verify-assets.mjs
```

Android 选测 `CanvasContractTest`、`CanvasStateTest` 和 `CanvasGatewayTest`。在独立测试包里运行 [CanvasCoreUiTest](../../apps/mobile/android/app/src/androidTest/java/com/paico/mobile/CanvasCoreUiTest.kt) 时，只允许本地网关和临时身份。通过 instrumentation 传入 `token`、`bot`、`session`、`message`、`image` 和 `snapshot`。默认只读，`action=save` 保存修改，`deliver` 验证丢失受理回包后的精确查键，`retry` 再丢一次查键回包并人工重发。同文件的 `CanvasWindowUiTest#rotateFullscreen` 使用 `kind=message|image|snapshot` 检查切主题、旋转、恢复和系统返回。

真实联验使用隔离数据库、Core、Gateway、通知服务、Host v1 测试端和合成身份。经实际工具交付图片、快照和可编辑作品。在一端调整后核对保存修订高于交付记录，另一端直接发送普通文字并校对编辑 ID。分别截断首次 202、首次 202 和查键响应，核对一次发送或手动重发后只有一条服务端消息。另验断网、过期、冲突和错误摘要。旧[单页演示](../../tests/fixtures/canvas/inline.html)与 Web 测试夹具只供交互说明，不进入生产授权路径。
