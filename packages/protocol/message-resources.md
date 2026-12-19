# 消息资源 v1

会话消息（含工作台）新增可空 `resource_card`，仅 assistant。`message.id == resource_card.id` 为稳定键，`rev` 为卡内严格递增整数；同 ID 只应用更大 rev，不追加新消息。沿用 `message.created` / `session.updated` SSE 触发会话增量和重连补同步，不轮询。无卡、未知 kind / schema 回退普通 `content`。示例 ID 缩写，实际为不透明字符串。

```json
{"id":"a","role":"assistant","content":"报告","resource_card":{"schema":1,"id":"a","rev":1,"kind":"files","title":"报告","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf"}]}}
```
```json
{"schema":1,"id":"b","rev":3,"kind":"transfer","title":"报告","operation":"copy","target_node_id":"cloud","target_name":"云电脑","status":"running","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf","status":"running","bytes_done":512,"retryable":false}]}
```
```json
{"schema":1,"id":"c","rev":2,"kind":"artifact","title":"设计稿","versions":[{"version":1,"name":"design.html","mime_type":"text/html","size_bytes":200},{"version":2,"name":"design.html","mime_type":"text/html","size_bytes":300}]}
```

均使用现有主人登录鉴权，基址 `/api/v1/message-resources/{id}`。GET 基址返回卡对象。GET `/files/{item_id}` 或 `/versions/{version}` 返回原始字节，强制 attachment、no-store；客户端主动点击后带鉴权 fetch，不使用裸 URL / 路径 / cookie 直开。预览与下载共用，取消即中止请求；批量逐项有限并发，各自报错。源文件按需读取，非云盘副本。每批同源 1–10 项，每项 ≤20 MiB。错误 HTTP 非 2xx，`{code,error}`，识别 NODE_OFFLINE / FILE_CHANGED / NOT_FOUND / ACCESS_REVOKED / TOO_LARGE / UNSUPPORTED / CONFLICT / INTERRUPTED / CANCELED / BUSY / CLOUD_STORAGE_QUOTA_EXCEEDED，其他作通用失败；传输中断或长度不符不保留半份。

传输 `operation=copy|move`，目标为指定设备接收目录，不覆盖；只由主人针对该卡 POST `/confirm` 后执行，移动须明确告知校验后删除对应源文件。POST `/cancel` 取消待确认或运行中，仅批次 failed / partial / canceled 且有 `retryable:true` 的失败或取消项时允许 POST `/retry`，缺省 false。copy 直接运行；move 先回 pending，仅展示本轮 pending 子集与目标，必须由主人再次明确 POST `/confirm` 新 rev 才运行；三者 body 均为 `{"rev":3}`，返回新卡对象，409 刷新原卡，禁止自动重发。完成位置只显示 `target_name` 与本地化“接收目录”，不推断路径或打开能力。批次状态 pending / running / completed / partial / failed / canceled，逐项同上无 partial，`bytes_done` 实际已传字节（缺省 0），可选 `error_code` 同上或 SOURCE_RETAINED（目标已保存但源保留，不重传）或 DELIVERY_UNKNOWN（结果不明，不重传）。例如 `{"status":"partial","items":[{"status":"completed","retryable":false},{"status":"failed","error_code":"NODE_OFFLINE","retryable":true}]}`；移动重试仅第二项进入 pending，第一项保持原结果。无文件卡到传输卡的隐式操作。仅支持具有资源能力的来源和目标，云电脑同等校验；老节点不可用。

作品每卡最多 50 版，每版 ≤64 KiB UTF-8，支持 HTML、SVG、Markdown 和纯文本。`versions` 升序，末项当前，预览、下载均绑定版本号。HTML/SVG 均视为不可信代码：隔离、无脚本、无同源、无网络/导航、无宿主桥接/文件权限，不向宿主 DOM 注入；不具备隔离能力只展示纯文本源码。勿以 MIME 或扩展名作为信任依据。文件预览同理。
