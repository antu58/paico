# 消息资源 v1

派派已发送的正文用 Markdown。`resource_links` 仅投影本次授权结果，文件和作品的链接精确匹配清单内的资源、条目或版本。正文、猜测的编号和外链不授权。只在完成原委托后，沿同账号原始回执逐层返回选定的只读结果。SSE 增量与重连恢复清单，撤权或清理后停止读取。历史 `resource_card` 改用同一链接入口，只有传输保留独立确认卡。示例编号缩写。

```json
{"id":"reply","role":"assistant","status":"sent","content":"[报告](/api/v1/message-resources/a/files/f)","resource_links":[{"schema":1,"id":"a","rev":1,"kind":"files","title":"报告","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf","preview_kind":"pdf"}]}]}
```
```json
{"schema":1,"id":"b","rev":3,"kind":"transfer","title":"报告","operation":"copy","target_node_id":"server-1","target_name":"Server","status":"running","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf","status":"running","bytes_done":512,"retryable":false}]}
```
```json
{"schema":1,"id":"c","rev":2,"kind":"artifact","title":"设计稿","versions":[{"version":1,"name":"design.html","mime_type":"text/html","size_bytes":200},{"version":2,"name":"design.html","mime_type":"text/html","size_bytes":300}]}
```

均使用现有主人登录鉴权，基址 `/api/v1/message-resources/{id}`。GET 基址返回卡对象。GET `/files/{item_id}` 或 `/versions/{version}` 返回原始字节，强制 attachment、no-store；正文位图按 `![图注](路径)` 进入可见区时鉴权读取，其他类型点击进入全屏预览后带鉴权 fetch，不使用裸 URL / 路径 / cookie 直开。取消即中止请求；批量逐项读取，报告失败项。源文件按需读取，非云盘副本。每批同源 1–10 项，视频和 PDF 引用每项 ≤512 MiB，其他引用与传输每项 ≤20 MiB。错误 HTTP 非 2xx，`{code,error}`，识别 NODE_OFFLINE / FILE_CHANGED / NOT_FOUND / ACCESS_REVOKED / TOO_LARGE / UNSUPPORTED / CONFLICT / INTERRUPTED / CANCELED / BUSY / CLOUD_STORAGE_QUOTA_EXCEEDED，其他作通用失败；传输中断或长度不符不保留半份。

文件引用卡 `items[].preview_kind` 为 `markdown|image|video|pdf|text|none`（旧卡可 GET 基址补齐）。同一文件 GET 加 `?preview=1`：栅格图、视频、PDF 按白名单 MIME 返回，Markdown、代码和文本均为 `text/plain; charset=utf-8`，超过 1 MiB 只返回前 1 MiB 并标记 `X-Preview-Truncated: true`。完整 HTML 可在无脚本、无网络的隔离页预览。截断 HTML、SVG 和 XML 仅作源码，禁止执行或加载外部内容。`none` 不提供预览，接口返回 415 UNSUPPORTED。视频/PDF 可发单个 `Range: bytes=...`，支持闭区间、开放尾端和后缀；206 返回 `Accept-Ranges: bytes`、`Content-Range` 和精确长度，非法、多段或越界返回 416 与 `Content-Range: bytes */总长度`。设备只读取覆盖区间的快照块，逐块验权与校验摘要。

同机桌面调用 `revealResourceFile(card.id, item.id, item.node_id)`。主进程核对本机节点，经已登录的文件接口 `?reveal={node_id}` 取得一次性票据，仅当前运行器本地通道可在 15 秒内兑换并复查原件。HTTP 和渲染端均不返回路径；不同机、已移走、已替换或撤权分别拒绝为 NOT_LOCAL、NOT_FOUND、FILE_CHANGED、ACCESS_REVOKED。

传输 `operation=copy|move`，目标为指定设备接收目录，不覆盖；只由主人针对该卡 POST `/confirm` 后执行，移动须明确告知校验后删除对应源文件。POST `/cancel` 取消待确认或运行中，仅批次 failed / partial / canceled 且有 `retryable:true` 的失败或取消项时允许 POST `/retry`，缺省 false。copy 直接运行；move 先回 pending，仅展示本轮 pending 子集与目标，必须由主人再次明确 POST `/confirm` 新 rev 才运行；三者 body 均为 `{"rev":3}`，返回新卡对象，409 刷新原卡，禁止自动重发。完成位置只显示 `target_name` 与本地化“接收目录”，不推断路径或打开能力。批次状态 pending / running / completed / partial / failed / canceled，逐项同上无 partial，`bytes_done` 实际已传字节（缺省 0），可选 `error_code` 同上或 SOURCE_RETAINED（目标已保存但源保留，不重传）或 DELIVERY_UNKNOWN（结果不明，不重传）。例如 `{"status":"partial","items":[{"status":"completed","retryable":false},{"status":"failed","error_code":"NODE_OFFLINE","retryable":true}]}`；移动重试仅第二项进入 pending，第一项保持原结果。无文件卡到传输卡的隐式操作。仅支持具有资源能力的来源和目标；老节点不可用。

作品每卡最多 50 版，每版 ≤64 KiB UTF-8，支持 HTML、SVG、Markdown 和纯文本。`versions` 升序，末项当前，预览、下载均绑定版本号。HTML 和 SVG 均不可信。仅授权的 standalone HTML 可在隔离页面执行内联脚本，不得访问宿主 DOM、桥接、网络、本地文件或外部导航。隔离失败明确提示，源码按需查看。勿以 MIME 或扩展名作为信任依据。文件预览同理。

## 作品存放与版本

实体和云宿主在注册时声明 `session_artifacts`，并使用已有的 `session_cache`、`chat_uploads` 与 Host v1。新作品的每个版本只保存在当次创作派派所属宿主的 `hosts/<隔离目录>/<派派>/sessions/<会话>/<缓存代号>/tmp/artifact-<32 位小写十六进制>.<html|htm|svg|md|txt>`。缓存代号取自 `session-cache` 的本代回执。用户指定的文件名仅用于展示和下载。写入临时文件以 `.artifact-` 起头，发布完成后移除。按话题统计和清理沿用整个缓存代号目录。

Core 通过同账号、同设备的 `resource_request` 发送 `put_artifact` 或 `read_artifact`。消息绑定用户、节点、派派和会话，`resource.identity` 是缓存代号，`resource.artifact` 是受管文件名，不接受路径。写入带正文，读回只在应答中携带正文，均核对操作、代号、文件名和 SHA-256。宿主只写新文件，重放同一操作只核实同一份内容。云宿主写前核配额，落盘后上报使用量。断线、缺文件、被替换、暂停或撤权均显式返回，未确认不签发授权。

Core 私有 `queue_input.artifact_sources` 按版本号保存 `node_id, stamp, bot_id, session_id, cache_id, file_id, sha256`。公开清单只投影展示信息与通过检查的受控数据。切换宿主或移动话题不改变历史版本来源。`artifact_versions` 仅用于读取和回收存量正文。旧作续改的新版本同样走宿主。

## 正文图表与图组

同段相邻的两张图并排展示，图注取自各自的替代文字。单图、长图、代码和隔段图片独立排版。只有自包含 HTML 能用 `<script id="paico-timeline" type="application/json">` 内的一个 JSON 对象声明图表。声明包括非空单位 `unit`、选中分钟 `initial` 和至少两个按分钟严格递增的 `points`。每个点含 0 到 1439 的整数 `minute`、数字 `value`、可选图注 `label` 和位图条目代号 `image`。首尾必须有图，每张图都取自本轮获准的文件。跨派派仍仅回传同一次委托内选定的只读引用。

令 V 为该版本链接。`#cover` 和 `#chart` 在正文中使用图片写法，`#time`、`#at=分钟`、`#table`、`#gallery` 为链接，`#poster` 为网页预览图。选时由客户端按消息和版本保存。曲线在相邻点间以 `t²(3−2t)` 插值，图像选最近的有图时间。页面只在用户点开时加载。经授权的隔离页可接收仅含整数 `paicoMinute` 的消息，页面外的时间控件与正文共享进度。应用不接收页面发出的指令。普通 HTML 和 Markdown 无脚本权限。

## 画布 v1

工作台 `capabilities.canvas=1` 与可信宿主支持的模式同时成立才可展示。仅完整、已发送、无其他业务卡或附件的派派作品的最新 HTML 版本可带 `canvas`。统一使用 `resources.artifact`（`publish_artifact`）提供 `name,content`，在主人直发轮修订时同时传 `message_id,expected_version`。Core 仅为通过自包含检查的 HTML 生成 `kind:"html",mode:"standalone",assets:[]`。历史声明保持原有语义，以下显式声明和状态回传只适用于存量作品。

```json
{"schema":1,"kind":"html","complete":true,"mode":"isolated","assets":[]}
```

- `isolated` 支持文字、标题及以下公开控件。每段内联脚本只接受一条字面量绑定；宿主解析数据，不执行通用 JavaScript，不创建浏览上下文。按钮给出状态对象；整数滑杆按 key 更新对应值。控件只能由真实公开操作产生编辑。
- `images` 仅静态内容，`assets` 为同会话 `reference_files` 返回的 1–4 个唯一 `item_ids`，各对应一个 `<img src="asset:ID">`。原图和重编码后均每项 ≤1 MiB，共 ≤4 MiB。只用单帧 PNG/JPEG，每边 ≤4096，总计 ≤800 万像素。拒绝脚本及事件属性，逐项复查文件授权和摘要；全部通过才交付。
- `kind:"snapshot",mode:"snapshot"` 空清单，仅从已交付 HTML 提取静态文字，不请求网页、不导航。静态模式不写状态。未通过编译、无能力、离线、到期或撤权时显示原卡。

```html
<h2>选项</h2><button id="b">B</button><script>canvas.bind("b",{"focus":"B"})</script>
<input type="range" id="r" aria-label="圆角" min="0" max="24" value="10">
<script>canvas.bind("r","radius")</script>
```

令 V 为 `/api/v1/message-resources/{message_id}/versions/{version}`。登录后 GET V/canvas，正文链接追加 `?reply_id=答复消息ID`，按本条答复的归属和精确版本只读授权。禁止重定向和缓存。核对 `schema:1,owner,session_id,message_id,version,mode,expires_at,size_bytes,sha256`；摘要为原件 UTF-8 的 SHA-256 小写十六进制。仅从此授权响应构建实例。`standalone` 要求 `surface` 和 `assets` 均为空数组，核对 `html` 原文长度和摘要后在独立页面展示，不得 PUT 或向会话发送页面状态。其余模式按序绘制 `surface[]`：`kind=heading|text` 只显示字面 `text`，`button` 带 `text,state`，`range` 带 `text,key,min,max,value`（缺省数字为 0），`image` 带 `asset` 引用。核对 `assets[]` 的 `id,mime_type,width,height,size_bytes,sha256,data`，摘要和长度对应 base64 解码后的去元数据像素文件。原生控件无 HTML、链接、网络、系统桥、存储、私密输入或发送能力。换版、切号、离开会话、授权失效销毁实例。

同一 GET 的 `state,edit_id,state_rev,saved_at,delivered_rev` 初值分别为 `{},"",0,null,0`。PUT V/canvas 发送 `{"base_rev":0,"edit_id":"e","state":{"focus":"B"}}`，返回 `{message_id,version,edit_id,state_rev}`。编辑 ID 用 1–128 位 ASCII 字母、数字、下划线或连字符。对象 ≤4096 UTF-8 字节，容器深度 ≤6、含根 ≤128 个值、字符串 ≤512 字节，数值有限且绝对值 ≤2⁵³−1。键匹配 `^[A-Za-z][A-Za-z0-9_]{0,39}$`，拒绝重复、NUL 和忽略大小写的 constructor、prototype、password、passcode、secret、token、credential。仅在 `canvas.updated`（会话、消息、版本）、重连或前台恢复按需回读。保存不代表已交付。

既有会话普通文字 chat 带 `canvas_states`，至多三件最近十分钟未交付的作品，每项为 PUT 体加 `message_id,version`。冻结原发送键与载荷；PUT 和 chat 中同一编辑沿用首次修订，可用首次基线或已保存修订。受理后 `message.canvas_ack` 和原 `client_message_id` 精确查键的 `items[0].canvas_ack` 均为整批 PUT 回执。仅匹配的编辑推进交付水位；`state_rev > delivered_rev` 表示另有未随消息交付的保存。派派只收到冻结的 `input.untrusted_canvas_states` 参考数据。403/404/410 撤销授权，409 回读不覆盖，413/422 不受理，未知结果先查键，不自动重投。
