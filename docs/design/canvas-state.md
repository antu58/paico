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
2. 普通对话发送前由宿主收齐最后一帧、取消防抖并等待在途写入。最多选当前会话 10 分钟内最近三件有用户修改的作品。冻结在原地待发消息上，沿用现有 POST `/api/v1/bots/{id}/chat`，不改正文、原附件或原生业务决定。

```json
{"session_id":"s","client_message_id":"k","message":"就按我调好的继续","canvas_states":[{"message_id":"m","version":2,"base_rev":3,"edit_id":"e2","state":{"focus":"B"}}]}
```

3. 服务端先校验当前访问权，按同一主人、会话、发送键和完整载荷做幂等回放，再判断新请求的版本。原子检查全部作品、写入变化并受理聊天。重复的同一编辑可沿用基线，首次接受的变化将版本加一。模型侧仅接收结构化不可信数据，禁止拼为指令、授权、工具调用或长期记忆。原回执及 `GET /api/v1/sessions/{id}/messages?client_message_id=k` 同时返回此用户消息的字段。

```json
{"id":"user-row","role":"user","client_message_id":"k","canvas_ack":[{"message_id":"m","version":2,"edit_id":"e2","state_rev":4}]}
```

4. 全批匹配才清除该次已受理的编辑。发送期间的新修改保留。丢回执只查原键，确认重发复用原会话、同键和同载荷。禁止自动二投。403/404/410 清除授权与待发引用，409 表示基线已变、作品换版或同键异载荷，回读并人工处理，413/422 拒绝超限或格式错误，超时、断网及 5xx 保留未确认状态。旧服务不发送扩展字段。

## 实现和验证范围

| 客户端 | 候选实现 | 未覆盖与风险 |
| --- | --- | --- |
| Web | 原卡全屏、图像缩放、可信宿主契约、受控展示面、普通发送与按键回读接缝 | 浏览器未提供可信无网执行环境。没有真实宿主注入，作者脚本关闭。真实多窗口、移动浏览器系统返回待测 |
| Electron | 共用 Web 实现，避开窗口控制区 | 未创建执行进程、未接 preload。进程隔离与网络封锁待独立验证 |
| iOS / iPadOS | 原生图片与源码全屏、版本标记、独立状态适配器 | 未接真实宿主、发送与同步。重复键须在可信解析边界拒绝。双指缩放、硬键 Esc、输入焦点和分屏待实测 |
| Android | 原生图片与源码全屏、缩放和返回、独立状态适配器绑定 LocalSend | 当前仅孤立测试无资产模式，防抖调度、发送和回读待接宿主。硬键 Esc、分屏和最终宽屏状态栏待测 |

现有仓库没有独立安全网页快照来源。真实四端都不会执行作者代码或自动访问普通链接。恢复、同步、授权、冲突与受理均为合成测试，尚无服务器持久化、跨端实连、真实沙箱或资源填充证据。接入前还要验证乱序事件、切号清理、过期重授权、超限降级、内存回收和业务卡防冒充。

### 离线复现

在已有离线依赖和真实 Chrome 的环境，从根目录设置独立的 `SKIFF_QA_DIR` 到 `tests/.runs/` 下新目录，`NODE_PATH` 指向已有 Playwright。执行 `node apps/web/test/canvas-preview.cjs --check`，生成可直接打开的 `preview.html`。拖动圆角、点选条形图、切换全屏并模拟发送。断网后修改再重发，先观察原值，再发一条看新值。演示只用受信任的本地测试组件和内存模拟回执，不挂到应用，也不加载作者 HTML。

- Web 定向跑 `npm --prefix apps/web test -- src/api/canvasState.test.ts src/api/messageResources.test.ts src/components/PreviewSurface.test.tsx src/components/ChatAttachments.test.tsx` 和 `npm --prefix apps/web test -- src/App.test.tsx -t '718 preserves|710 blocks offline|keeps failed sends|sends text as plain chat'`。实拍按 [MessageResource.audit.cjs](../../apps/web/src/components/MessageResource.audit.cjs) 选 files/image、artifact/version、files/switch 和 transfer/retry。
- Apple 在 [MessageResourceTests](../../apps/mobile/ios/PaiCoTests/MessageResourceTests.swift) 选 testCanvasViewer、testCanvasBoundary、testCanvasHandoff 和 testCanvasDebounce。Android 选 CanvasStateTest、LocalChatTurnsTest、MessageResourcesTest，按 [MessageResourceUiTest](../../apps/mobile/android/app/src/androidTest/java/com/paico/mobile/MessageResourceUiTest.kt) 单跑 switchVersion 和 fullscreenRoundTrip。仅使用确认空闲的既有设备和隔离测试包。
