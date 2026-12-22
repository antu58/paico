# 作品预览与状态接力 · 718 候选方案

仅供 1.0.3 之后评估。真实环境仍然只展示原生资源卡、图片和只读源码。下面的接口是四端提案，服务端、隔离宿主和派派工具尚未实现。

## 消息和展示

沿用[消息资源 v1](../../packages/protocol/message-resources.md)。现有 `publish_artifact` 可写单个 HTML 文件，最多 50 版，每版 UTF-8 不超过 64 KiB。作品 ID 就是 `resource_card.id == message_id`，与文件项 ID 分开。卡的 `rev`、作品的 `version`、交互的 `state_rev` 各自递增。更新作品仍需 `message_id + expected_version`。通过 `message.created` 和 `session.updated` 增量回读原卡，旧版、半截流式文本、Markdown、普通 HTML 附件和网页链接都不触发执行。

建议对所有已获作品能力的派派开放同一声明。服务端保存并校验完毕后只在最新版本附加[明确标记](../../tests/fixtures/canvas/v1.json)。只接受完整的 assistant 已发送消息。混有确认、审批、任务、附件、转发、失败或传输信息的消息继续使用原组件。

| kind / mode | 资源 | 宿主允许的展示 |
| --- | --- | --- |
| html / isolated | 空清单 | 已验证的临时隔离实例，允许单文件内联脚本 |
| html / images | 1–4 个不透明 ID | 无脚本、无事件处理器的静态画面 |
| snapshot / snapshot | 空清单 | 宿主提供的安全网页快照，独立标题，无脚本、无跳转 |

宿主绘制作品标识、原件、全屏与退出操作，作者画面不能遮盖这些控件。只显示一张卡，失败、离线、超限、撤权或缺能力时回到原件。Web 内嵌高度由内容决定，上限为视口的 60% 和 560 px 中较小值，长内容内部滚动。全屏沿用原实例和滚动位置。手机用返回或退出，桌面用 Esc 或退出。作品内的确认最多更新状态，真正发送仍由输入框发起。

## 协商与宿主边界

服务端工作台声明 `capabilities.canvas=1`。还要由应用独立取得已验证宿主提供的相应模式和授权。两个条件缺一即关闭。消息字段、作者声明或环境开关均不能创建授权。旧客户端继续读取原卡，不认识新字段也不影响下载。

令 `V=/api/v1/message-resources/{message_id}/versions/{version}`。现有 GET V 保持鉴权、attachment、no-store 和禁止重定向。建议新增 GET V/canvas，返回登录账号、会话、消息、版本、模式、有效期、不可变内容摘要、授权资源清单与当前状态。宿主复核授权和实际字节，绑定上述身份及新实例，经独立可信通道交付展示面。只在用户明确预览或已协商内嵌能力时取资源。作者不能选择路径、URL 或其它会话。

- 每实例独立进程或等效可验证隔离。拒绝所有出站网络含 DNS、WebRTC、预取、重定向、CDN 和子资源，禁用共享 Cookie、登录态、存储、文件、剪贴板、设备权限、导航、新窗、表单提交、下载和系统桥。只允许受控画面与输入。CSP、普通 iframe、WebView 或作者自报标志均不足以提供该保证。
- 图片必须经授权清单逐项匹配。先核对类型、签名、长度和解码尺寸，限单帧 PNG/JPEG，每项 ≤1 MiB，每边 ≤4096，总计 ≤800 万像素。宿主剥离元数据并重编码，只提供像素。出错拒绝整个展示。现有客户端只校验授权描述或回退，真实字节处理待宿主实现。
- 建议每窗口最多两个活动实例，授权超时 5 秒，发送前最后一帧等待上限 1.5 秒。宿主限制 CPU、内存与绘制，卡片隐藏暂停，换版、移除、撤权、切号、会话结束销毁并清除缓存。主题只下发画布、文字、表面、弱文字、线条、主操作六种颜色。
- 来源、窗口、实例、作品版本、严格递增序号、可见性和实际公开操作由可信宿主判定。每秒最多 30 条，外层 ≤9 KiB。只识别 `{"type":"size","height":320}` 和 `{"type":"state","json":"{\"focus\":\"B\"}"}`，尺寸限制到 96–4096 px。拒绝命令。禁采集 DOM、键盘原文、密码、支付、令牌和其它私密输入。不能证明公开操作时禁用上报，单靠键名过滤无法保证隐私。

## 状态与普通消息

作品只上报最小 JSON 对象，例如 `{"width":144,"radius":12}` 或 `{"focus":"B"}`。UTF-8 最多 4096 字节，容器深度 6，含根共 128 个值，字符串 ≤512 字节，有限数绝对值 ≤2⁵³−1。键须匹配 `^[A-Za-z][A-Za-z0-9_]{0,39}$`，忽略大小写拒绝 constructor、prototype、password、passcode、secret、token、credential。生产解析须拒绝重复键。存储按认证账号、会话、消息和作品版本分区。初始读取和回显不产生待发送修改。

1. 停手 300 ms 后 PUT V/canvas，示例 `{"base_rev":2,"edit_id":"e","state":{"focus":"A"}}`。仅基线版本匹配才写，初始版本为 0。返回 `{"message_id":"m","version":2,"edit_id":"e","state_rev":3}`。保存不代表派派已收到。跨端只通过 `canvas.updated` 失效事件、重连或前台恢复触发 GET，干净副本回显，遇到本地修改和异端更新冲突停止覆盖。
2. 普通对话发送前由宿主收齐最后一帧、取消防抖。Web 等待在途写入，原生在准备消息时同步冻结，可能与在途写入交错。最多选当前会话 10 分钟内最近三件有用户修改的作品。冻结在原地待发消息上，沿用现有 POST `/api/v1/bots/{id}/chat`，不改正文、原附件或原生业务决定。

```json
{"session_id":"s","client_message_id":"k","message":"就按我调好的继续","canvas_states":[{"message_id":"m","version":2,"base_rev":3,"edit_id":"e2","state":{"focus":"B"}}]}
```

3. 服务端先校验当前访问权，按同一主人、会话、发送键和完整载荷做幂等回放，再判断新请求的版本。原子检查全部作品、写入变化并受理聊天。重复的同一编辑可沿用基线，首次接受的变化将版本加一。模型侧仅接收结构化不可信数据，禁止拼为指令、授权、工具调用或长期记忆。原回执及 `GET /api/v1/sessions/{id}/messages?client_message_id=k` 同时返回此用户消息的字段。

```json
{"id":"user-row","role":"user","client_message_id":"k","canvas_ack":[{"message_id":"m","version":2,"edit_id":"e2","state_rev":4}]}
```

4. 全批匹配才清除该次已受理的编辑。发送期间的新修改保留。丢回执只查原键，确认重发复用原会话、同键和同载荷。禁止自动二投。403/404/410 清除授权与待发引用，409 表示基线已变、作品换版或同键异载荷，回读并人工处理，413/422 拒绝超限或格式错误，超时、断网及 5xx 保留未确认状态。旧服务不发送扩展字段。

### 保存与交付分别确认

沿用上述提案，不增加路由。后端需要在同一认证账号、会话、消息和作品版本内记住已接受的编辑 ID、状态内容与首次写入的版本。PUT 和 chat 不管哪一个先到，首次接受变化只写一次。另一条路径的同 ID 同内容只能返回原版本，不能再写一次，不能恢复旧值。同 ID 异内容或无关基线冲突须拒绝。普通消息仍以发送键和完整载荷去重，重试已受理的消息返回当时的原回执。新消息引用已过期的旧编辑不能覆盖后来的修改。

| 场景 | 客户端应观察到的结果 |
| --- | --- |
| 从版本 2 写 e，PUT 先确认版本 3，随后冻结 | chat 带 e 和基线 3，只认 e 的版本 3 回执。PUT 仅表示保存 |
| 从版本 2 冻结 e，在途 PUT 与 chat 交错 | 两者都只认版本 3。晚到的回读和响应不能重复推进版本或产生新的编辑 |
| 等待 e 回执时又改为 f | 同键重发仍发 e。确认 e 后，f 保留给下一条消息。相同版本的旧回读不回写界面 |
| 只收到普通消息 ID、部分作品回执、错误编辑 ID 或版本 | 保留未确认，走原发送键查证。手动重发前重新检查当前授权和有效期，不移到别的会话，不自动重投 |

## 实现和验证范围

所有入口默认未安装宿主。标记只用于筛选候选，不能从消息构造生产授权。普通请求无额外字段。只接受已有会话的普通文字消息，排除首次建会话、引用回答和派工。快照没有状态上报、恢复或最后一帧回调。用于展示的测试代码只在测试目标，单文件样例见[内联演示](../../tests/fixtures/canvas/inline.html)。

| 端 | 已接入的客户端路径 | 仅适配或合成验证 | 待宿主与后续联验 |
| --- | --- | --- | --- |
| Web | App → BotView → CanvasResource，原资源卡回退。同一 dialog 升至顶层。普通消息冻结、查证、原键重发及受理 | 通过 createRemoteApi 的可选 canvas 工厂注入。真实 App 组件以本地受控节点覆盖作品、快照和拒绝。状态保存与回读走合成传输 | 无可信无网运行环境。需宿主验证身份、字节和手势，提供受限展示面。移动浏览器返回待测 |
| Electron | 共用上述渲染和发送路径，沿用桌面窗口控制区 | 仅共用组件测试。没有新增 preload 或 IPC | 未实测桌面壳。进程隔离、网络封锁、权限和窗口焦点待验证 |
| iOS / iPadOS | AppState.canvasHost → MessageResourceView → ResourceViewer，复用 UIView。beginSend、RemoteWorkspaceRepository、重发、直接及回读受理接入 | CanvasState 可注入保存函数。受控按钮及静态画面、URLProtocol 丢回执测试已写并通过类型检查。仅纯状态用例在 macOS 执行 | 未在设备运行。可信解析须拒绝重复键，需验证遮挡、键盘、焦点、分屏和视图重新挂载 |
| Android | AppModel.installCanvas → MessageResourceCard → ResourceFullscreen，复用 View。LocalSend、chatDelivery、重试、回读与合并接入 | 合成 Endpoint 验证请求和回执。宿主调度 due / saved。受控界面用例仅编译。单会话同时只保留一批待确认快照，后续新修改在上一批确认或丢弃前会阻止再次携带 | 需设备实测对话框、返回和焦点，接入一次性防抖调度、实际授权与回读 |

### 最小外部依赖

1. 服务端协商、完整作品标记、按账号会话授权的不可变版本和受控快照来源。现有普通网页链接不能代用。
2. 已认证的状态读取、条件写入、失效通知、chat 原子受理和按键回读，具备上述去重语义。未接入生产协商、跨端持久化和真实派派消费。
3. 可信宿主安装前验证能力、授权与隔离，负责资源解码、实例销毁、失效通知、最后一帧与真实手势。原生同步接口只接受已准备好的视图，不能在主线程等待网络。授权失效时须撤销状态并移除宿主。原生作品区当前高 240 pt/dp，内容自适应、内存回收和异步撤权仍需联验。图片清单模式只在 Web 有描述校验，原生回退原件。
4. 仓库没有可验证的任意作者脚本隔离或网页快照服务。四端均不载入作者代码，不自动访问普通链接。真实无网性、身份隔离、权限、恶意页面防冒充、跨端持久化和真机视觉尚未验收。

### 离线复现

在已有离线依赖和真实 Chrome 的环境，从根目录设置独立的 `SKIFF_QA_DIR` 到 `tests/.runs/` 下新目录，`NODE_PATH` 指向已有 Playwright。执行 `node apps/web/test/canvas-preview.cjs --check`，生成可直接打开的 `preview.html`。拖动圆角、点选条形图、切换全屏并模拟发送。断网后修改再重发，先观察原值，再发一条看新值。演示只用受信任的本地测试组件和内存模拟回执，不挂到应用，也不加载作者 HTML。

- Web 定向跑 `npm --prefix apps/web test -- src/api/canvasState.test.ts src/api/messageResources.test.ts src/components/PreviewSurface.test.tsx src/components/ChatAttachments.test.tsx` 和 `npm --prefix apps/web test -- src/App.test.tsx -t '718|710 blocks offline|keeps failed sends|sends text as plain chat'`。实拍按 [MessageResource.audit.cjs](../../apps/web/src/components/MessageResource.audit.cjs) 选 files/image、artifact/version、files/switch 和 transfer/retry。
- Apple 在 [MessageResourceTests](../../apps/mobile/ios/PaiCoTests/MessageResourceTests.swift) 选 testCanvasHostedCard、testCanvasViewer、testCanvasBoundary、testCanvasHandoff、testCanvasSavedAndDelivered、testCanvasDebounce 和 ChatReplyTests/test718CanvasRetryThroughChat。Android 选 CanvasStateTest、LocalChatTurnsTest、MessageResourcesTest，按 [MessageResourceUiTest](../../apps/mobile/android/app/src/androidTest/java/com/paico/mobile/MessageResourceUiTest.kt) 单跑 canvasArtifact、canvasSnapshot、switchVersion 和 fullscreenRoundTrip。仅使用确认空闲的既有设备和隔离测试包。
