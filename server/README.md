# 派派协作（PaiCo）Go 服务：个人工作台 REST / WebSocket 契约

## 认证与部署

Gateway 统一对接 network-base OIDC 邮箱验证码登录。Identity 设置 `IDENTITY_AUTO_REGISTRATION_ENABLED=false`，管理员通过运维台「用户管理」或 `python3 deploy/local/register_user.py <email> [--name "..."]` 预开通邮箱；已开通用户收码登录，未知邮箱的验证码请求仅通用受理且不投递。开户脚本使用本机 Mailpit 和引导管理员，不输出令牌或验证码。请求持 `Authorization: Bearer <access_token>`（scope `skiff.access`）；Gateway 向 Go 透传真正的用户身份。首次访问只创建账号和内置资源，欢迎会话在首次创建派派的事务中生成。登录、重连或刷新不重新创建。

除 `/api/me`与 WebSocket 外，以下 REST 路径统一前缀 **`/api/v1`**。资源 ID 为服务端生成 32 位十六进制，设备 ID 为设备声明的 1–64 位字母数字、下划线或横线。列表默认 JSON 数组，明确标明 `{items:[…]}` 的例外。PATCH 只更新提供字段；可空关联用 JSON null。完整操作列表可执行 `go run ./server contract` 获取 Gateway 合同。

### 在线设备席位（可选）

未配置席位服务时准入不变。启用时同时配置私网 `SEAT_LIMIT_URL`、`SEAT_REVOKE_URL` 和两个独立随机值 `SEAT_LIMIT_SECRET`、`SEAT_REVOKE_SECRET`（各至少 32 字节），令牌端点沿用 `FILE_IDENTITY_URL`。网关将通知与设备推送操作保留原路径交给 Core，通知服务只信任 Core 的来源地址。席位按网关认证的交互会话族合并；显式 PAT、签名托管宿主不占位。

`GET /api/me` 可返回 `seat`。满额登录为 `pending`，业务请求返回 423 `seat_pending`。通过 `GET /api/v1/seats` 回读，或订阅 `GET /api/v1/seats/stream` 的 `seat` 事件。向同一前缀下的 `POST /swap` 提交 `attempt_id` 与 `seat_id`；忙机以 `waiting.reservation_id` 绑定排空。新端按 `activation_id` 仅激活一次，旧端收到 `evicted_by_swap` 或 `evicted_after_drain` 后退出。`POST /cancel` 携带 `attempt_id` 撤销未完成登录，`POST /logout` 释放当前登录。

## 宿主协议 v1

开源 Core 只使用 Host v1。电脑以节点（Node）身份接入，可作为派派的宿主（Host）。`workers` 的每条记录对应一次异步派工的执行实例，不代表设备。隔离新库以唯一 `migrations/001_initial.sql` 初始化；`bots.host_node_id` 必填，必须引用同账号设备。新装时由渲染器生成独立的 `PAICO_SOURCE_SECRET`，只交给 Core 做来源脱敏。存量环境须受控沿用原来源标签密钥；缺失时停止切换，不能随机重置或回退到空密钥。`WORKSPACE_ROOT` 保留技能等业务文件，不是记忆盘。

- 教学不控制工作台准入。全量与有效增量快照的顶层 `show_onboarding_guide` 仅在从未成功创建派派、也未退出教学时为 `true`。接入、登录或移除设备不影响它。本人 `PATCH /api/v1/workspace/onboarding` 提交 `{"dismissed":true}`，幂等返回 200 `{"show_onboarding_guide":false}`；首次退出以 `profile.updated` 通知，建派成功沿用派派事件。删除全部派派不重置。回归：隔离 PostgreSQL 16 下执行 `go test -race ./server -run '^Test(WorkspaceOnboardingGuide|PaiBootstrapAndCleanup|WorkspaceDeltaCommittedLocalProjections)$'`。
- 本人设备在 `/ws/node` 注册 `host_protocol:1`，接收 `host.sync` 后回 `host.state`。当前连接、票、主本、探测与显式启用状态共同决定可用性。`GET /workspace` 和 `/workspace/delta?since=…&domains=nodes,bots,onboarding` 同组返回 `host_schema_version:1`、节点、派派、引导四态。`GET /nodes?hosts_only=true` 和 `GET /nodes/{nodeId}` 复用含 owned、host_revision、capabilities 的节点投影。
- `POST /bots/first` 必填 name、host_node_id，可选 avatar。预留成功后一个事务写入首派、欢迎会话、消息和原意图收据。初建 201；同意图 200、replayed 为真；异意图 409 FIRST_PAI_EXISTS，按 first_bot_id 回读。`POST /bots` 也可从空工作台创建。`PATCH /bots/{id}` 的 `chat_model` 覆盖或 null 需带 `X-Pai-Host-Epoch` 和 `X-Pai-Host-Revision`，过期 409 HOST_CHANGED，不允许 PATCH 改主。
- `POST /bots/{id}/chat` 先验原收据，后做 3 秒接手预检；离线 409 PAI_HOST_OFFLINE，超时 504 HOST_TIMEOUT，均为 accepted:false。事务提交才接收，回 202 后才执行。丢 ACK 以原 client_message_id 和相同正文重查；掉线后已提交的排队项转失败，不跨代开工。仅用户显式调用 `POST /sessions/{id}/retry` 重试可重试项。工具按 Core 发放的本轮 grant 复核；创建派派的原卡含目标节点。
- 工具参数校验失败（400/422）返回 `invalid_arguments`（`pais.update_profile` 为 `INVALID_ARGUMENT`）。Host 将 `result.reason` 和 `result.message` 随工具结果送入模型续轮。校验点直接给出分类。设备派工携带非空 `options` 返回 `forbidden_field`，附件类型错误可定位到 `attachments[0]`，长度或数量越界返回 `invalid_length`，枚举越界返回 `invalid_enum`。提示只含固定文案、契约字段和生成的数组下标。陌生字段报 `unknown_field`，提示列出当前契约对象的字段，不回显陌生键和值。`cards.send` 的参数错误都只列出必填字段及匹配目标的字段，回调后端必须获本轮授权并匹配目标。没有 `list_secrets` 时隐藏 `secret_refs`。移除提示只能点名本轮公开的契约字段。未分类错误与原始错误响应统一返回 `invalid_input`。日志只记固定事件、错误码和分类。
- 主人在对话中让派派记住、查找、更正或忘掉。信息页只显示最后更新时间，不提供独立的记忆读写接口。个人记忆与夜间整理游标仅保存在[宿主](../node-runner/README.md#独立运行)。
- 已准入轮次均可读写本派派记忆。宿主先暂存，Core 成功持久化回复或任务卡后以 `turn.committed` 确认消息或卡 ID 和 `memory_write:true`。宿主提交后回报净变更，Core 只更新一次时间与事件，不存正文。

### 设备与派派选模

`GET /nodes/{nodeId}`、节点列表和工作台的 `model_catalog` 按 `engine + provider + model` 区分来源。按 `supports_chat` 或 `supports_worker` 过滤，显示 `provider_label`、`model_label`。`thinking_levels`、`speed_levels` 只列可选值，空数组隐藏该维度。提交 `{engine,provider,model,thinking?,speed?}`，不提交名称、路径或凭据。

速度见[选模契约](../packages/protocol/README.md#宿主与执行设备)。缺省写入标准。历史快速别名仅在读入时兼容。非法速度返回 400，目标缺少所选能力或托管回执不匹配时返回 409。保存前复核宿主代次与版本。清空派派覆盖用 `chat_model: null`。

桌面与无头 Server 支持同一请求保存两个独立默认项。未传不改，`null` 清除。派派的 `chat_model` 为 null 时跟随宿主的 `default_chat_model`，否则整项覆盖。设备执行默认使用目标设备的 `default_worker_model`。首次启用与目录变化时补齐未绑定的默认；显式来源或档位失效停止派发。读 `inherited`、`effective_chat_model`。`reasoning` 与 `thinking` 同义，固定档位回显 `off`、`standard`。会话快照按轮次更新，已派发任务续跑保留原选择。

实体执行选项的 `permissions[]` 由适配器声明，含 `key,label,label_en,default`。仅 `default_worker_model.permission` 接受同一目录中的键；同引擎旧客户端省略时保留已选值。任务派发时冻结，能力缺失不降级。对话和云端不接受本机权限。带 `live_request` 的 `worker-decision` 原卡在当前设备连接上等待，主人答复提交后经 `worker_permission_result` 唤醒原调用，不创建恢复命令；取消或断线不放行。

### 受信托管宿主（可选）

默认不接受 `cloud` 或 `managed` 自报。启用时仅 Core 和受信签发服务持有独立的 `PAICO_TRUSTED_MANAGED_HOST_SECRET`（至少 32 字节随机密钥，按环境变量原始 UTF-8 字节使用，不解码）。签发服务须复核启用状态和节点归属。仅在隔离服务网络开放 `/internal/v1/managed-host`，跨机使用加密传输。单个 `X-Pai-Managed-Host` 只在该入口生效，不下发密钥或断言给节点和用户，不记录请求头。公共节点和用户接口仍由网关鉴权。

- 声明为 UTF-8 JSON 对象：`user_id`、`subject` 均须与同一未注销的已有 Core 账号一致；`node_id` 为合法设备 ID（非 `browser-` 前缀），`device_type` 固定 `"cloud"`；`iat` 和 `exp` 为 Unix 整秒，满足 `iat <= now < exp <= iat + 900`；`jti` 为每次独立随机 16 字节的小写十六进制。建连不带 `connection_id`。
- 令 `B = base64url(JSON)`，`S = base64url(HMAC-SHA256(key, "paico/managed-host/v1." + B))`，均不带填充，签名输入是前缀与 B 的 ASCII 字节。请求头值 `B.S` 最多 4096 字节。Core 在 Upgrade 前原子核销账号内的一次性 jti，防重放记录保留至 exp；即使握手或注册失败也须重签。签发未开启、验签失败、身份不匹配、过期或重放均返回 403。
- `GET /internal/v1/managed-host` 升级后首帧 `register` 必须带签发一致的 `user_id,node_id`、`name`、`host_protocol:1`、`capabilities:{"device_type":"cloud","supports_agents":true}` 和 `engines:["managed"]` 或 `engines:[]`。越权注册在已升级的连接上以 WS 1008 拒绝，不发 `registered`。注册不沿用旧代就绪态。沿用 `registered → host.sync → host.state`，每 15 秒心跳，45 秒超时。心跳省略 engines 保持原值，空数组停用就绪，不停用 Agent；不接受物理探测目录。到期自动断开，账号注销事件立即关闭连接。
- 受信连接用 `worker_skill` 帧按 `request_id,worker_id,skill_id,version` 取本机运行中任务的冻结版本；`path` 为空取 SKILL.md，否则只取清单内相对路径。同类型响应按请求与任务编号返回 `data`（base64）或 `error`。执行端校验摘要、引用长度及路径，不向任务提供连接凭据。
- 保活用全新断言调用 `POST /internal/v1/managed-host`，声明带当代 `connection_id`，无请求体，其他绑定不变。成功 204，仅延长未过期的同代连接。重连必须重新签发建连授权。
- 受信注册可声明 `managed_models:true`。Core 不创建 `node_agents`，由受信服务提供目录及平台默认。对话只认派派覆盖或平台默认。执行开启且无个人选择时跟随平台执行默认，明确选择失效或关闭执行时拒绝新派工。主人直发的单次派工可只指定当前模型支持的 `thinking`，不改变来源、模型、速度或默认值。宿主无法确认档位时拒绝执行。两者都忽略 Core 残留的实体机默认值和重选标记。`PATCH /bots/{id}` 的 `chat_model` 不带 `engine`，Core 校验归属、代次和格式后随轮次传递，受信服务复核模型并解析未覆盖的默认项。未声明时仅提供只读 `managed` 能力。实体机的 CLI、探测与引擎管理接口不对托管宿主开放。可另按既有协议在注册时声明 `tools` 并在心跳更新公开状态，工具登录与退出只走本人的同代 WS。文件接收另需 `capabilities.supports_file_transfer:true`。

工作台的 `onboarding.extensions` 由 Core 启动时读取的 `PAICO_ONBOARDING_EXTENSIONS` 配置，格式为按 Core user_id 索引的 JSON 对象，例如 `{"<user_id>":{"node_detail":true,"node.list.banner":true}}`。独立键为 `host_acquisition`、`node_detail`、`account_extensions`、`operations_panels`、`node.list.banner`（最后一项是带点的单个键）。未配置账号或缺失项均为 false。仅声明入口，不授予任何资源权限。

## Core 接单与恢复

迁移后用独立 PostgreSQL 连接获取会话锁 `4075141`，与平台配置更新的事务锁 `4075140` 分离。切换版本先停止在用 Core，避免两个实例同时接单。等待上限由 `CORE_LOCK_WAIT` 控制，默认 30 秒。持锁后才恢复运行状态、启动消费者并接单。每秒检查锁，连接失效或失锁时停止接单并关闭服务。设备成功后异步合并派派偏好，写前核对最新完成记录。

用 Core、设备与通知服务的关联 ID 核对失败轮次；日志、工作台与 SSE 不记录记忆正文或凭据。

前台排队按账号轮转并保持会话顺序。执行、取消与回调绑定连接代次和轮次 ID。断线或重启使旧预留和未执行队列失效，不能在重连时补发。

## 工作台快照

设备连接、回调凭据和按账号的文件写入分别加锁。附件远端分块传输期间释放数据库事务。

`GET /api/v1/workspace` 返回当前用户的完整工作台快照，含 `cursor`、`bots`、`skills`、`nodes`、`tasks`、`workers`、`sessions`、`notifications`、`schedules` 与 `schedule_limits`。各资源列表为数组。`Bot` 附带 `connectors` 和 `skill_ids:string[]`，长期记忆只提供 `memory_updated_at`。顶层 `tasks` 返回所有未完成任务；Skill 附带最新版本 `content`；Session 附带 `messages`（按时间排序）、`draft_attachments`；Connector 附带 `bindings`（含有效状态）、`configured` 与 `status`，不返回凭据。节点结构与 GET /nodes 一致。首次加载、账号切换或游标失效时使用全量接口；平时按下文增量同步。单资源 CRUD 与消息历史接口保持独立。

Identity 发布的 `user.deleted` 由 [Core 账号生命周期消费者](../docs/okf/services/业务事实投递.md#账号注销) 按签发方和主体匹配。停用后拒绝新连接、外部入站和执行。

<a id="跨成员--跨会话全局搜索"></a>

## 跨派派 / 跨会话全局搜索

`GET /api/v1/search`（`searchWorkspace`，OAuth2 `skiff.access`）仅查询可信账户内未删除的资源，包括已关闭和超过 24 小时的历史连接器会话。参数：

- `q`：必填，去首尾空白后 1–200 Unicode 码点，空白分词 AND，英文大小写不敏感；`%`、`_`、`\` 为字面字符。
- `scope`：`all`（默认）/ `messages` / `sessions` / `tasks`；`bot_id` 限定派派，任务按负责派派筛选。
- `connector_kind`：`manual` / `feishu` / `wechat` / `webhook`，仅过滤消息和会话，`manual` 返回 `connector_kind:null`。
- `limit`：每个启用分组 1–50 条，默认 20；非法参数返回 400。无需筛选时省略可选参数。

200 响应为 `{query,terms,scope,messages:[],sessions:[],tasks:[],counts:{messages,sessions,tasks},has_more:{messages,sessions,tasks}}`。`counts` 为满足条件的脱敏后总数，`has_more` 为总数大于返回条数；未请求分组为空、计数 0、has_more=false。

| 分组 | 条目字段 | 检索与排序 |
| --- | --- | --- |
| messages | `message_id,session_id,session_title,bot_id,bot_name,role,connector_kind,closed_at,snippet,highlights,created_at` | 消息正文；完整短语优先，其次 `created_at DESC,id ASC` |
| sessions | `session_id,title,bot_id,bot_name,connector_kind,closed_at,last_message_preview,last_message_at,highlights` | 会话标题；标题前缀 > 完整短语 > 分词匹配，其次 `last_message_at DESC,id ASC` |
| tasks | `id,code,title,status,bot_id,session_id,matched_field,snippet,highlights,updated_at`；`matched_field` 为 code/title/description/summary。完整编号仅精确定位该任务，包括 done/canceled | 精确编号或标题 > 部分编号或标题 > 描述 > 摘要，再按 `updated_at DESC,id ASC`。词可跨字段，摘录取最高优先级命中字段 |

时间为 RFC3339；`closed_at` 与 `connector_kind` 可为 null。摘录与最近消息预览最多 160 Unicode 码点（摘录省略号计入长度）；`highlights` 是相对返回的 `snippet`（会话条目相对 `title`）的 `[{start,end}]`，从 0 开始、左闭右开，以 Unicode 码点计数。重叠区间合并，截断命中保留可见区间；例如 `😀飞书` 中「飞书」为 `{start:1,end:3}`。JS 使用 `Array.from(text)`、Swift 使用 `unicodeScalars`、Kotlin 使用 `offsetByCodePoints` 换算，不能直接用 UTF-16 或字形索引。命中与返回文本沿用凭据脱敏，脱敏占位符不参与检索，系统分割线、内部密钥、原生会话标识、排队数据、思考和附件正文不参与检索。

消息跳转用 `bot_id/session_id/message_id`，用 `GET /api/v1/sessions/{id}/messages?message_id=…` 一次定位原件；会话结果用 `bot_id/session_id`；任务按 `id` 用 `/tasks?status=all&task_id={id}` 复核。Web/Electron 也可对工作台增量接口按 `session_ids` 及 `domains` 主动补同步，读取同一权威投影并核对目标是否存在。搜索摘录不替代原消息或任务详情。

`search.workspace` 为只读动作，参数 `query,scope?,pai_id?,limit?`，默认及每组上限 10；返回同分组结构。仅主人直接手动会话的活动人工输入轮次可用，外部连接器、Webhook、转发、定时或后台协作轮次均返回 403。运行时额外脱敏改变高亮目标字符串时清空该项高亮。

<a id="成员个人记忆"></a>

## MCP 领域工具与 Core 回调

`actions` 目录定义工具词汇与参数契约。Core 按当前来源、轮次和权限下发 `allowed_tools`，仅接受当代 WS 的 `tool.call`，再次核验授权和操作 ID。原 HTTP Runtime 回调不对外注册。

Core 用 [tool_policy.go](tool_policy.go) 的唯一策略表 `policyMatrix` 生成本轮 `allowed_tools: string[]`（后端操作名）。Runtime 按此白名单投影 MCP 工具及动作，缺失或格式错误时不开放工具。Core 回调再按同一策略校验，并复核资源归属与轮次租约。`has_connectors` 和 `has_received_collaborations` 是策略输入，不能单独授权。

### 账号级远程 MCP

主人通过 `/api/v1/mcp-servers` 管理服务。列表返回对象数组；创建、修改和刷新返回以下对象，永不回显认证值。工具描述与 Schema 均为外部数据，不授予任何权限。

```json
{"id":"mcp_0123456789abcdef0123456789abcdef","name":"天气","url":"https://example.org/mcp","enabled":true,"header_names":["Authorization"],"tools":[{"name":"forecast","description":"天气预报","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}}],"tools_synced_at":"2026-01-01T00:00:00Z","version":1,"created_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}
```

| 方法与相对路径 | 契约 |
|---|---|
| GET | 200，当前账号所有服务（含停用）。 |
| POST | `{name,url,headers?,enabled?}`，默认启用。名称去首尾空白后 1–80 字符，账号内忽略大小写唯一。先探测，成功返回 201。 |
| PATCH `/{id}` | 可改上述任一字段，可传 `expected_version`。地址变化或提交认证头时重新探测，成功返回 200。 |
| POST `/{id}/refresh` | 无需正文，重新探测并返回 200。 |
| DELETE `/{id}` | 删除服务及密文，204。 |

认证头是最多 8 项的字符串对象；省略保留，非空整包替换，`{}` 清空，`null` 无效。原有认证时更换规范化 URL 必须提供新认证头或 `{}`，不能沿用旧值。请求体上限 16 KiB。凭据由 `PAICO_SECRET_MASTER_KEY` 信封加密，列表仅展示 `header_names`。版本从 1 开始，修改和刷新成功各加 1，探测期间若版本已变化则拒绝覆盖。错误使用 `{code,message,error}`：

- 400：`MCP_INVALID_SERVER`、`MCP_INVALID_URL`、`MCP_INVALID_HEADERS`、`MCP_HEADERS_REQUIRED`（更换地址需更换或清空凭据），JSON、字段类型与版本格式错误使用 `HTTP_400`。
- 404 `MCP_NOT_FOUND`；409 `MCP_NAME_CONFLICT` 或 `VERSION_CONFLICT`（含 `current_version`）。
- 502 `MCP_REMOTE_ERROR`（连接、超时或协议错误）、`MCP_UNSAFE_RESPONSE`（敏感响应）；503 `MCP_AUTH_UNAVAILABLE`（凭据不可用）。网关认证及请求体超限按通用 HTTP 状态处理。

仅支持公网 HTTPS 默认端口、无用户信息/查询串/片段的 Streamable HTTP 端点，不跟随重定向。每次建连校验全部公网地址并锁定 IP，TLS 验证原主机。探测 15 秒、调用 60 秒，单响应最多 256 KiB。每服务最多缓存 64 个工具，描述最多 300 字符，参数 Schema 上限 4 KiB。

所有派派在主人工作台直发和可信内部延续轮可检索已启用服务。外源、共享和后台记忆轮无此权限。检索只读缓存，不向远端发送搜索词；`mcp.<服务 id>.<工具名>` 仅通过 `use_action` 调用。Core 复核归属、启用状态、工具清单和轮次租约；交互审批绑定动作、参数与服务版本。停用或删除后无需开启新会话。

## 派派个人记忆

每个派派有独立的宿主目录。派派只在获准轮次读写自己的记忆，提交后通过 `bot.updated` 刷新派派资料。工作台、派派列表和详情只提供 `memory_updated_at`，值为 RFC3339 时间或 `null`。Core 保留整理偏好并提供获准的增量上下文，不保存或转发记忆主本。模型选择来自宿主的已授权 Agent，Core 不持有推理账号，未启用时不回退到平台模型。

## 定时任务

用户改语言只切换内置技能的打包版本，保留挂载关系、个人副本和既有会话内容。推送服务与通知服务配套部署；无个人语言时，通知服务通过 `template_vars` 传入双语标题和正文，推送服务按设备挑选后才调用供应商，不下发备选文案。

新建任务按显式 `timezone`、最近同步的设备系统时区、部署默认依次选用时区。已保存任务保留原时区。夜间整理按最近同步的时区或部署默认计算。

`scheduled_tasks` 是 `items` 的一对一扩展。创建时分配永久任务号，同派派可绑定当前会话，否则为执行派派新建专用会话。触发只推进时间并新增一张免回调请求卡，按规则、修订和 UTC 发生时间去重；手动触发使用独立请求 ID。统一领取器在绑定会话执行，按卡重试，结果写回运行摘要。周期任务每次有正文的汇报都写入绑定会话并提醒，保留后续定时。空报或独立的 `NO_REPLY` 表示静默。周期根卡发出的主人问题独立等待原卡答复，不占下次运行。一次性定时的根卡或直接派生的设备回执在本轮结项时，只向原会话写入一次完整结论。内部协作和空结论保持静默。可操作待决卡即时进入提醒通道。主人可见、未中断的本轮结果仅在以下情形提醒：周期任务汇报，一次性定时任务结项，有明确验收条件的任务由派派在本轮结项，或同会话有验收条件或一次性定时的任务收到失败回执并提交可见阻塞结论。

工作台普通回执与等待唤醒在履行原续轮后按账号和会话暂存。最早 800 毫秒后由协作调度器释放，空闲补扫间隔两秒。活动轮次或前台队列优先。任一有效输入租约可延后独立释放，首条满 45 秒后忽略输入租约。主人直发不等待，Host 最多读取八条各 320 字的脱敏背景摘录作为不可信数据。答复提交时按序附上完整待发正文，插入与消费同事务。另可捎带 45 秒内同会话待续轮的普通设备或协作短结果。Host 仅在答复已覆盖时用 `reported_receipts` 指明本轮收到的回执锚点；成功提交后不再单发普通结论，原续轮、任务结算和重要提醒不变。提交后到达的结果另行合并，失败回滚保留，全部停止撤销。

`POST /api/v1/notifications/visibility` 可带布尔 `typing`，只绑定当前连接、场景与可见会话。仅接受递增序号，六秒失效，离开或上报 false 即释放。

保留一次性、Cron 和间隔规则。重叠触发记为 `skipped_overlap`，连续失败三次、单次失败或登录失效自动暂停。结项停止未来触发，重开不自动启用。结束任务不隐式杀掉设备进程。

设备与执行事实保留 `domain_event_outbox` 和 Inbox 去重契约，不再驱动模型。工作台的 `event_outbox`、增量游标和通知意图独立运行。

## 派派

| 方法/路径（均以 /api/v1 开头） | 请求和响应 |
| --- | --- |
| GET /bots；GET /bots/{id} | 独立派派：`id,user_id,host_node_id,host_epoch,kind,role_type,name,summary,persona,avatar,avatar_file_id,avatar_filename,deleted_at`；`kind=secretary` 标识首派 |
| POST /bots | 提交 `{name,purpose,host_node_id,idempotency_key,avatar?,temporary?}`。仅创建时可传布尔值 `temporary`，默认 false。201 Bot（setup_status=initializing），同键同内容 200，更换保留策略、node_offline、host_not_ready 为 409 |
| POST /bots/{id}/retry-setup | 仅 failed 原地重试，202 Bot。通过 bot.updated 回读 setup_status、setup_error、description、description_zh、description_en、mcp_server_ids |
| PATCH /bots/{id} | `{name?,summary?,persona?,avatar?,chat?}`；200 `Bot` |
| DELETE /bots/{id} | 204，含首派和最后一位。宿主离线则重连补清目录。存在活动 Worker 返回 409 ACTIVE_WORKERS_EXIST。未完成任务须先完成或取消，否则 409。删除会话后普通派派保留历史，仅创建时指定 `temporary:true` 的派派一并清除所属已结束任务和动态，编号不复用。 |
| GET /bots/{id}/collaborators?query=&role= | `{resolved_scope,items:[{bot_id,name,summary,kind}]}` |

`bots.kind` 仅有 `secretary`（首派）和 `member`（普通派派）。
协作按 `target_task_id` 定向，只附目标或当前任务的必要输入。外部准入限定原任务、代次和来源。

## 任务（Task）与动态（Activity）

`items` 是任务权威表。闲聊和即时问答不建任务；派工、跨派派协作、主人决策或明确跟踪目标时创建或复用任务。一个会话可以并行推进多个任务。主人手建任务不发起对话或派工。

任务按 `done_means` 验收，完成或取消可写 `completion_note`、`cancel_reason`。编辑和状态命令传入所见的 `expected_version`，版本冲突返回 409 和 `current_version`，客户端刷新后由主人核对。显式重开增加 `epoch`；`GET /tasks?task_code=T-001&after=0` 返回追加式 `task_events`，按 `seq` 续读。

`items.code` 由数据库按账号独立分配，新账号从 T-001 递增，允许跳号，超过三位不截断；删除、取消、重开均不复用或重编号。以下任务路径的 `{id}` 可用任务 ID 或完整编号（大小写不敏感）。查询及工具以 `task_id` 或 `task_code` 定位，两者同时传必须一致，否则 400。编号须符合 `^[Tt]-[0-9]+$`，保留前导零。

| 方法/路径（均以 /api/v1 开头，需 skiff.access） | 请求和响应 |
| --- | --- |
| GET /tasks | 可选 `bot_id,session_id,task_id,task_code,status`；默认 active（所有未完成），in_progress 仅查 doing、needs-you 和 blocked，all 含历史；可单查 planned/todo/doing/needs-you/done/canceled/blocked，返回 `{tasks:[]}` |
| POST /tasks | 主人新建 `{title,description?,done_means?,status?,client_request_id?}`，默认 planned，也可 todo 或 doing；同账号同键重放返回同一任务，改变内容返回 409；201 Task |
| PATCH /tasks/{id} | `{title?,description?,summary?,done_means?,status?,expected_version?}`；200 Task。标题必填时非空，标题、描述、摘要分别最多 120、8000、4000 个 Unicode 码点 |
| POST /tasks/{id}/start | planned 或 todo 置 doing，已 doing 时幂等，其余状态 409；不派工 |
| PATCH /tasks/{id} 结项 | `status=done` 或 `canceled`，可选 `summary`；写入 closed_at，响应 `has_active_workers` 标识尚在执行的设备动态；不停止设备进程 |
| PATCH /tasks/{id} 回答主人任务卡 | `item-decision` 原卡提交 `{task_id,activity_id,expected_version,status,decision}`；done 需非空回答，canceled 撤销。过期或重复提交返回 409；普通结项不代表同意 |
| POST /tasks/{id}/reopen | 可选 `{summary}`；200 权威 Task（含 `has_active_workers`），将已关闭任务置 doing，已 doing 时幂等返回；保留原任务及动态 |

Task 字段：`id,code,bot_id,bot_name,session_id,session_title,title,description,summary,status,done_means,version,epoch,completion_note,cancel_reason,last_activity_at,created_at,updated_at,closed_at,activities[]`。未完成状态为 planned（计划中）、todo、doing、needs-you、blocked；已关闭为 done、canceled。任务按更新时间倒序；默认查询不包含已关闭任务，历史可用 status=all/done/canceled。动态包括 `device_run,collaboration,needs_you` 三类，字段为 `id,activity_id,task_id,decision_kind,approval_id,expires_at,activity_type,status,summary,node_id,node_name,node_alias,target_bot_id,target_bot_name,updated_at,bot_id,session_id`；不适用字段为 null。每个父任务保留全部待决卡和最近 50 条其他动态。取消后仍可用 status=canceled 查询关联动态及显式 worker 取消接口停止设备。

工作台顶层 `tasks[]` 含全部未完成任务，动态在 `tasks[].activities`。`task.updated`、`item.updated` 和派派变更触发 `tasks` 域刷新，可用 `GET /api/v1/workspace/delta?since={cursor}&domains=tasks` 强制同步。返回时替换列表，缺省时保留。重开保留 ID 和动态，清空 `closed_at`；结项、取消或重开不隐式停止或重启设备进程。

| Core 任务接口 | 参数与约束 |
| --- | --- |
| list_tasks | `bot_id?,status?,session_id?,current_session_only?,task_id?,task_code?`；status 同 GET /tasks；`current_session_only:true` 使用当前授权会话，和显式 session_id 不一致返回 400。IM 和 Webhook 不授予此操作 |
| list_tasks 概览 | `overview:true` 可按派派、会话过滤，`limit` 默认 50、上限 100，以 `next_cursor` 续传 `cursor`。返回活跃任务及仍有设备执行、有效待决的任务，`total/running/queued/pending` 按授权全量统计，任务行列 `decision_ids`；单行证据过多按任务 ID 续页合并。只读，无正文，不按任务状态推断设备在跑。 |
| create_task | `title,description?,summary?,status?`；201 Task，负责派派、会话来自当前 Core 授权；默认 doing，可选 planned 或 todo 排队 |
| update_task | `task_id` 或 `task_code`，另可给 `title,description,summary,status`；仅负责派派，blocked 只读，终态只能由主人通过 reopen 命令重开 |
| cards.send(to="owner")（兼容 ask_task） | `task_id` 或 `task_code`、`description`（旧接口为 `question`）、可选 `options` 与 `expected_version`，返回带原卡活动的 Task |
| executions.list / executions.inspect | 主人直发轮查本会话的设备执行、任务、目标和实时进度。activity 为设备执行 ID |
| executions.cancel / executions.steer | 仅本账号、本派派、本会话。仅按本轮所见 `stop_id` 取消排队和运行中的工作。多设备或同名有歧义先问。引导仅限排队和执行，待决必须由主人处理原卡。已结束返回终态与安全摘要。引导不授予权限，不改变父任务、设备和工作区 |
| run_on_node / dispatch_worker | 可带 `task_id` 或 `task_code`；省略时优先沿用可信延续轮绑定的任务，否则新建。只能关联 doing，须先开始 |
| send_to_bot | `task_id` 或 `task_code` 关联本次协作的父任务（同样须先开始）；`target_task_id?` 定向到接单派派的原任务会话，可省略 `to_bot_id`；新单依次使用显式父任务、定向任务，作为父任务必须处于 doing；两者都没有才创建任务；`expect_reply?` 默认为 `true`，单向交办传 `false` |
| forward_to_session / route_to_active_task_session | `target_task_id?` 或原 `target_session_id/target_worker_id`；转达给同派派另一原会话，父任务活跃即可命中，无需活跃 Worker |

IM 和 Webhook 统一使用 [入口信任](../docs/okf/integrations/连接器与飞书机器人.md#入口信任)。旧 `auto_dispatch`、`analyze_only` 以及未知值均为 `require_approval`：一请求一主人会话，原卡批准前不运行派派。`bot_judged` 可读写合规记忆、回答或提问；`full_trust` 仅限已验证的本人私聊。批准与本人独占入口可在所绑定的任务、代次和时限内开展工作。IM 和 Webhook 均不授予密钥操作或 `secret_refs` 挂载权。原地址与策略版本复验通过才回发公开终态，不把内部消息作为外发正文。

### 消息引用与待答

`POST /bots/{id}/chat` 原请求体可加 `quoted_message_id`，须指定原 `session_id` 和稳定 `client_message_id`，不可搭配 `execute`。只传原消息 ID，不提交引文、任务或选项。示例：`{"session_id":"<sid>","client_message_id":"<key>","quoted_message_id":"<mid>","message":"改用蓝色"}`。

- 消息 `reply_kind: "message" | "question" | null` 由服务端裁定。普通引用走原对话，不结算任何问题；仅显式引用有 `quote: {message_id,role,content,answered}`，仅服务端确认的回答含 `answered:true`，可在收到回执或按键回读时就地更新对应原问题，不清其他待办；预览最多 160 字，原文不可见或原问题已过期、取消时只留 ID。`reply_to_message_id` 仍是模型回合关联，不能作引文。
- `question` 仅在 `card_status` 为空时待答。提交非空正文、默认 queue、不附文件。派派问题按原任务和代次续轮，设备自由文本问题按原问题恢复执行（最多 4096 字节），均不授予权限。仅手建任务 `question_card.kind="item-decision"` 另传顶层 `expected_version=question_card.version`，沿用原文本结项。授权、目录选择、创建派派、移动文件等仍走各自确认入口。
- 200/202 表示已受理，重读会话和任务，`card_status="confirmed"` 的答案用用户消息 `quote.message_id` 定位；旧记录保留原卡结果。同键同体重试返回原 `message_id` 与当前投影，不重复续轮。同键换正文、目标或版本，异键抢答、过期、原文不可用返回 409。断网保留键和原请求，冲突重新同步，不按正文消待答。
- 服务沿用原卡、回执和会话消息，无新增迁移。旧客户端仍可通过原卡接口提交；不返回 `reply_kind` 的旧服务不能接收显式引用。

### 会话决策

三类动态共用 `task_id + activity_id`。主人决策取 `session_messages.id`，派派间协作取 `task_cards.id`，设备执行取 `workers.id`。设备执行中的决策有独立消息 ID，不用 Worker ID 代替。客户端从原消息 `question_card` 取两个标识，执行确认也可从 `execution_route` 取同一对 ID。会话的 `needs_you` 是权威待办汇总，不是授权或卡片标识。

[activity_transitions.go](activity_transitions.go) 在账号锁与业务事务内同步执行、协作、原消息和会话待办；[session_pending.go](session_pending.go) 逐卡登记、锁定与结算。`session_messages` 只锚定时间线。`decisions` 保存原卡、公开执行路线和私有提议，结算一次写入状态与答案。客户端只读公开卡片、路线和结果，不能获取私有参数。同一会话可有多张同类卡。独立决策可创建 `decision_only` 任务，满足条件时随卡关闭；单次执行、协作或决策不能自动关闭显式父任务。

主人聊天中，显式创建和[派工自动创建](dispatch_task.go)的任务都由创建任务的派派调用 `tasks.update` 明确结项。设备回包只确认通信。服务器不根据正文、执行状态、重派成功或普通答复推断任务完成或受阻，也不因此发出结项提醒。仅当代自动单的设备执行全部取消、无其他在途活动且满足原有取消条件时，任务随之取消。显式接管的任务不随派工取消。原回包在聊天可见且整理超时或中断时，另以调度来源提示一次，原回包和设备执行状态保留。只有本代可答的原问题或有效审批进入待处理。

聊天与侧栏只记录交接。`receipt_source` 区分真实回包 `reply`、系统反馈 `dispatch` 和历史未知。任务动态的 `channel_status` 由 Core 独立投影。`returned` 表示有真实回包，业务结果可为未达成。`undelivered`、`disconnected`、`timeout`、`interrupted`、`receipt_error` 只表示通道异常。取消和证据不足不推断。

`POST /api/v1/sessions/{id}/workers/cancel` 和 `executions.cancel` 的 `activities` 仅接收该会话当前在跑或排队执行的 `stop_id`。重启或续跑后旧标识失效，未选设备和其他会话不受影响。

宿主通过 `tool.call` 申请业务操作。Core 复核原连接、轮次和工具授权。建派与删派用独立 `pai-create`、`pai-delete` 卡，不使用通用执行审批。工具步骤只投射同轮最多 12 个可信标签和状态；旧步骤正文仅消耗帧序号，不进入消息。卡片和日志不复制完整参数。`full_auto` 不扩大 Core 业务权限。 `turn.start` 整帧（含消息和已挂载技能）超过 256 KiB 时停止本轮并在原会话提示精简消息或卸载技能。

主人通过 `POST /api/v1/sessions/{id}/approvals/{approval_id}` 提交 `{task_id,activity_id,decision:"allow"|"deny"}`。Core 校验账号、活跃轮次、有效期和卡片，提交后唤醒原请求；重复或失效提交返回 409。有效期默认 150 秒且不超过轮次授权期限。若等锁跨过截止时间，Core 不建卡，直接向 Runtime 返回 HTTP 409 `APPROVAL_EXPIRED`；已建卡后超时则返回 `status:"expired"`。两种超时均终止轮次并撤销授权，原消息记录失败，同步对话返回 HTTP 409 `APPROVAL_EXPIRED`，已打开的 NDJSON 流用终止错误帧携带同一状态和代码。断连、停止或重启后不得续用审批。

Webhook 的 `bot.send` 入队返回 202，并非已送达。审批绑定账号、派派、连接器、目标 URL、HTTP 方法、签名头及凭据版本；队列内部 `_skiff_approval` 同时绑定脱敏后的规范载荷。消费者使用实际投递的配置快照复核，移除内部字段后才签名和发送。目标变化、载荷不符或旧记录缺少证明时不投递、不自动重试，写入待处理通知 `WEBHOOK_APPROVAL_REQUIRED`，须主人重新确认新发送。

## 对话式工作台配置

Core 签发 `root_origin` 和 `workspace_write_mode`（`direct/continuation/ingress/none`）。设备和协作按持久化来源核实；主人设置的定时工作须匹配执行派派、会话、任务和有效认领时间，派生的设备及协作保持主人可信来源。缺证据的旧记录、外部消息和转达内容不能自行提升权限。

| 来源 | 可用工作台写操作（Core 独立复核，越权 403；MCP 同步隐藏） |
| --- | --- |
| `owner_workbench` 主人直发 | 任务、记忆、设备执行、协作、定时任务、个人技能、远程 MCP 服务、搜索、连接器；危险操作由主人确认 |
| 主人来源的设备、跨派派协作或有效定时执行 | 管理自己的任务、核实与追加记忆 |
| `external_im/external_webhook/memory_upkeep/business_event` 及派生链 | 无工作台配置写权限 |
| 转达、无有效认领的定时来源 | 不授予工作台写权限 |

仅主人工作台直发可委托派派更新自身人设与简介、管理技能和远程 MCP 服务。名称、头像、设备配置和会话管理由客户端维护。模型工具不提供账号安全操作或后台整理开关。

- `skills.list/list_recommended/install_recommended/create/update/mount/unmount`：查询个人库、查询推荐库、安装个人副本、创建或更新个人技能、挂载或卸载。推荐安装不自动挂载。挂载目标默认为当前派派，可用 `pai_id` 指定本人其他派派。
- `mcp_servers.list/create/update/delete`：管理账号级公网 HTTPS 服务。更新 `enabled` 可启停；认证头只写，省略保留、空对象清除。更换地址须替换或清除原凭据。

### 对话创建派派

主人工作台直发时，任一派派都可通过 `pais.create` 申请建档。必填 `name`（1–60 字）、`summary`（1–120 字）、`persona`，可选 `role_type`、`avatar`、`host_node_id`。资料只采用主人本轮原文；三项同为岗位名时用内置职责模板。按来源消息去重，落不可变 `pai-create` 决定后结束推理，不发续办回执。

同源的 `pais.delete` 仅接收 `bot_id`。主人直发须为单条肯定删除命令，宾语为完整 ID、唯一全名或全名加括号内的匹配 ID。否定、提问、附带保留条件和删除其他资源不出卡。拒绝自删、跨账号、活跃任务与删除中的目标。Core 按建派规则校验名称、实际展示的简介和设备名，任一不安全则拒绝提案；私有快照仅存资料与设备代次的摘要。主人在 `POST /sessions/{id}/pai-delete` 只提交 `task_id,activity_id,expected_revision:1,decision:confirm|cancel`，不得改投。确认复用手删的账号锁、附件清理、宿主清理和事件；派派删除与原卡确认同事务提交。取消无回调，已删除目标按失效结算并显示不存在，已确认的重试只回读。

主人调用 `POST /sessions/{id}/pai-create`，仅提交 `task_id,activity_id,expected_revision:1,decision`。先以 `preview` 读取完整人设；`confirm` 锁外预留设备，锁内复核后建档并结算原卡，重复确认回读同一结果；`cancel` 仅撤销。临时设备故障保留待决，设备身份变化或到期失效。

名称、完整简介（不拼接前缀、不截断）、第一人称工作方式分别保存于 `bots.name/summary/persona`；缺省角色按 `inferRole` 推断（`secretary` 为保留角色），缺省头像分配首个未用普通预设，非法或艾拉专属 `mascot:ella` 返回 400。与 REST 创建共用 `insertBot`，预检目标宿主后在账户事务内挂载适用技能。事务触发器发布用户级 `bot.created`并记录工作台增量；客户端通过 SSE 驱动 delta 刷新侧栏，不轮询业务列表。

### 配置确认卡

配置确认与设备决策、引擎审批使用不同的卡片类型及接口，均须绑定[原决策消息](#会话决策)。

已发出的技能修改、删除和停用设备引擎确认卡保留原协议： `question_card.kind="workspace-action"`，`workspace_action={proposal_id,action,target_id,affected_members}`。仅通过 `POST /api/v1/sessions/{id}/workspace-action` 提交 `{task_id,activity_id,proposal_id,choice:"confirm"|"cancel"}`。

主人确认时在同一事务校验会话、指定卡片及提议、受影响派派/技能版本及设备在途执行，再执行；拒绝只取消；已变化的技能或目标令卡片失效（409 + expired），关停出现新的执行任务则 409 并保留待确认。响应 `{session_id,proposal_id,status:"confirmed"|"canceled"|"expired",text}`。重复确认 409；消息关联持久化决策，失败或重启不会丢失。SSE `question.updated` / `message.created` / `session.updated` 通知补同步，处理后重算 needs_you。四端均使用专用确认卡和端点，保留历史卡终态。

#### 实体设备起始目录

实体电脑与个人服务器按设备运行账号的系统权限原地执行。`local_path` 仅指定起始目录，不限制本机读取范围，可为绝对路径或 `~/` 路径；省略时在 `PAICO_WORKSPACES_DIR`（默认 `~/.paico/workspaces`）下按 `task_id` 创建独立空目录，同任务复用；无任务才按 `worker_id` 分配。解析目录自身的软链后直接启动，不扫描目录树、不复制或回写。修改立即生效，停止只中断进程并清理运行器私有状态，不回滚用户文件。主人直发轮次通过 `devices.list` 按需读取 `user_home`。旧显式审阅参数返回错误，不转为直写。

### 派派档案

主人工作台直发可用 `pais.update_profile` 修改本派派的 `persona`（全文，最多 8192 UTF-8 字节）、`summary`、`description_zh`、`description_en`（各最多 120 字）。至少一项，所传字段不得空白，不接受目标 ID 或明文凭据。未传 `summary` 时，所传简介作为展示摘要；双语齐备时按主人语言选择。

净变更推进一次 `profile_seq` 并触发 `bot.updated`。宿主按 `host.sync` 将人设原子写入 `SOUL.md`，下轮从本地文件读取。最新资料和版本在 `turn.start.profile` 中作为数据传入，不拼入可信规则。

## 用户个人资料与自定义头像

Core 按登录用户托管个人资料，不改动 Identity 账号资料以及派派系统预设。以下接口均要求 Gateway 校验 `skiff.access`，且当前仅本人可读写（路径中的用户 ID 是 Core 的 `user_id`，不是 Identity subject）。

| 接口 | 契约 |
| --- | --- |
| `GET /api/v1/me/profile` | 返回 `user_id`、`avatar_url`、`avatar_sha256`、`avatar_updated_at`、`preferred_locale`、`preferred_timezone`、`default_locale`、`default_timezone`，无头像或偏好时对应字段为 null。 |
| `PATCH /api/v1/me/profile` | 本人更新 `preferred_locale`（BCP-47）、`preferred_timezone`（IANA），省略保留、null 清除。客户端启动或回前台时仅在系统时区与资料不同时上报 `preferred_timezone`；重复上报同一时区不触发 `profile.updated`。请求语言按有效 `Accept-Language`、个人偏好、部署默认依次选择；离线决策推送优先采用个人偏好；未指定时按推送设备登记语言选择，设备缺失语言则使用部署默认。 |
| `PUT /api/v1/me/avatar` | 单个 multipart `file` 或二进制 PNG/JPEG/WebP，原图 ≤2 MiB，宽高分别 ≤4096、≤16777216 像素；中心正方形裁切、最大 256×256，不放大，重新编码 PNG（≤512 KiB），剥离所有元数据。非法图像 400，超大请求 413；同规范化内容幂等返回当前 profile（200）。 |
| `DELETE /api/v1/me/avatar` | 清空头像并返还 profile（200）；重复清空幂等；客户端恢复文字头像。 |
| `GET/HEAD /api/v1/users/{userId}/avatar/{sha256}` | 只接受本人当前 64 位小写 SHA-256 指纹；其他用户、旧指纹、无头像返回 404。鉴权及当前指纹校验后读取 Core 代理；`Cache-Control: private, max-age=31536000, immutable`、`Vary: Authorization`、带引号 ETag、`If-None-Match` 匹配 304、`nosniff`、`Content-Security-Policy: sandbox`。HEAD 无正文。 |

`user_profiles` 为独立资料表，保存文件身份、规范化指纹、MIME 与时间。专属 workload `skiff-user-avatars` 使用既有 OAuth2 File Platform control/data 面，在独立 namespace `skiff-user-avatars` 完成分片校验及永久 retain（holder `user-avatar:<userId>:<sha256>`）。客户端从不接触文件 ID、内部地址或读取票据。Core LRU 最多 64 项/16 MiB，以账号及指纹为键，换图、删除后失效；命中仍校验当前资料，未命中才兑换私有短时读凭据并校验实际字节哈希。每账号单头像独立 512 KiB 上限，不计入个人云空间配额；旧对象清理未完成时不接收新的变更上传。

同一账户锁串行头像读写；上传声明后、永久保留前独立落下 `user_avatar_cleanup` 清理意图，资料提交时原子移除新对象意图，并由触发器持久记录旧对象。事务失败、换图、删除及 Core 账号级联删除均通过精确文件身份 release + delete；文件服务失败时保留意图供后台幂等重试，而不恢复已清空的资料。身份账号删除由 Identity 负责：后台仅针对有头像账号通过独立只读目录 workload（`identity.directory.read`）查询精确 subject，确认 `404 user_not_found` 后清空资料并清理对象；停用、退出登录、无权或服务异常均不视为删除，不触碰其他业务数据。

`profile.updated` 在资料事务内写入 outbox，使用 `resource_type=profile`、`resource_id=user_id`、payload.operation，仅发送本账号 SSE；`GET /api/v1/workspace` 总是含 `profile`，按游标的 delta 对应返回该对象（包括 null 头像字段）。四端 UI 接入及对其他用户的可读策略由后续阶段实现。

## 系统头像文件契约

派派的 `avatar` 接受静态预设或 [水母拍照结果](../packages/jelly-avatar/README.md)。后者将参数和单帧透明 PNG 原子写在同一资料字段内，随 `bot.updated` 事件触发工作台增量同步。服务端校验版本、颜色、饰品、角度、48 KiB 总长及 128×128 RGBA PNG 内容。艾拉蓝紫色仅限首派。照片不进入公共头像目录，`avatar_file_id` 和 `avatar_filename` 保留对应的通用或艾拉预设作为旧版回退。首次创建携带头像时一并计入重试指纹，未携带时兼容原有两字段请求。

预设的 `avatar` 为逻辑 ID `mascot:<id>`，26 个普通静态派派头像及顺序以 [权威资产清单](../packages/flat-avatars/manifest.json) 为准，艾拉专属 `mascot:ella` 单列，显式首建时分配。目录返回 27 款，专属项标记 `exclusive_to: "ella"`；仅首派可选择该 ID，普通派派提交该 ID 返回 400。新派派优先使用当前账号首个未用头像，用尽后按未删除且未使用照片的派派数对 26 取模轮询。POST/PATCH 接受可选规范 ID 和映射到可选项的[旧别名](../packages/soft-avatars/legacy-mapping.json)，写入时统一为规范 ID。退役头像及其别名只读，新选或提交非法值返回 400。派派同时保存 `avatar_file_id`（File Platform UUID）与 `avatar_filename`（`<id>-<64位小写sha256>.png`，如 `cloudlet-<sha256>.png`），不保存真实磁盘路径或签名 URL。

| 方法/路径 | 契约 |
| --- | --- |
| GET /bot-avatars | Bearer；27 条规范 ID，数组 `{id,file_id,filename,protected:true}`；创建/选择头像使用 |
| POST /bot-avatar-files/{fileId}/download | Bearer；200 `{url:"/api/v1/bot-avatar-content/<ticket>",expires_at,filename}`，短期只读下载票据，url 为 Gateway 相对路径 |
| GET /bot-avatar-content/{ticket} | 无需 Bearer，票据自身为短期读取能力；200 image/png（已留存的历史 PNG/WebP 可继续读取），最大 256 KiB，校验内容格式和 SHA-256，nosniff、sandbox、Cache-Control private,max-age=300；过期无效返回 403 |
| DELETE /bot-avatar-files/{fileId}；DELETE /bot-avatars/{id} | 403 或 405 AVATAR_PROTECTED；无公开写入或覆盖接口 |

客户端优先使用有效的派派照片。内置头像按规范 ID 或旧别名读取随应用打包的 E 机位立体成片，历史文件名可用于识别缺失的预设。仅当文件名与当前成片的 ID 和内容哈希一致时，才可按**文件名**读取缓存或用对应的 avatar_file_id 申请下载。历史下载仍按原文件内容和哈希校验，旧图片不参与头像回退。

File Platform 通过服务内网向 Core 发起 `POST /internal/v1/authorization/check`，不经网关或运维契约。Core 仅在配置足长的 `FILE_AUTH_TOKEN` 后接受 `file-service` 身份，按签发方、工作负载与单项权限授权；头像种子仅限上传和留存。缺少配置或认证失败返回 404。

权威静态资产位于 `packages/flat-avatars/`，服务端 256px PNG 种子位于 `server/assets/flat-bot-avatars/`（随 Go 服务嵌入，SHA-256 与权威包一致）。服务启动使用真实 network-base Identity client_credentials workload，通过私有 File Platform control/data API 初始化，按内容哈希与文件名查重、分片校验、完成批次并永久 retain。全部 27 张可选头像就绪后发布目录。服务启动只加载历史文件索引，不修改已有派派的头像 ID、文件引用或其他资料。历史 PNG 和 WebP 永久留存，不进入可选目录。File Platform 只在 skiff-local 内网，控制面不开放用户路由，私有权限端点仅接受 file-service 内部凭据；系统头像初始化 workload 仅有 upload/retain 权限，禁止 manage/delete；没有释放系统持久绑定的用户接口。短期读取由 File Platform 签发 read credential，Go 只代理受保护的小型头像文件，客户端不会获得底层存储路径或长期权限。

协作者查找：caller 为路径中的 `bot_id`（派派 ID）；query 按名称、role 按名称/人设匹配。按账号查找，派派名称非全局唯一。当前派派连接器的会话权限见[派派连接器](../docs/okf/integrations/连接器与飞书机器人.md)。

## 主会话与话题

以下路径以 `/api/v1` 为前缀，Gateway 要求 `skiff.access`。主会话按派派惰性认领最近的主人会话，无则创建；外部线程、旧版独立入站审批会话、空草稿不参与。所有 Session 增加 `is_main`；下表的 Session 另有 `topic_status`（主会话 null、话题 active/archived），原 `status` 仍为 idle/running。标题去首尾空白后 1–60 码点。

| 方法与路径 | 请求、回执 |
| --- | --- |
| GET /bots/{id}/topics | `status=active\|archived`（默认 active），`limit` 默认 4、1–100，`offset` 默认 0。200 `{main_session,items,has_more}`，items 按最近消息倒序，同时间以 id 升序，空时为 [] |
| POST /bots/{id}/topics | `{title}` → 201 Session |
| PATCH /sessions/{id}/topic | `{status:"active"\|"archived"}` → 200 Session；归档沿用 closed_at |
| POST /sessions/{id}/topic-split | `{proposal_id,decision:"accept"\|"decline",title?}`。仅接受时可改标题；接受 → 200 `{topic_split,session_id,session}`，拒绝 → 200 `{topic_split}` |

消息仍为 assistant，旧端显示 content。主会话原卡 `topic_split:{proposal_id,status,title,context_summary,session_id?}` 的 proposal_id 等于消息 id。pending 原地变 accepted（带目标 session_id）、declined 或 expired。新主人消息、提议轮次停止或失败、同轮转贴使待决建议失效，失效不计入拒绝冷却。同轮的重复建议和迟到确认不能重开原卡。

接受后保留原消息，目标以 `topic_context:{proposal_id,source_session_id,context_summary}` 开场。优先接续本轮派工，没有时查找明确引用或紧邻的上一条主人消息。只移动同一派派、同一任务代次且无其他活跃分支的独立设备工作。排队和运行中的设备、尚未投递的回执跟随新话题，原卡保留最初的授权和来源，设备不重复执行。

仅发起端在 200 accepted 后用 session 及其最近一页直达。其他端按 `/notifications/stream` 的 `session.updated`、`message.created` 回读。原卡更新同样使用 message.created（payload.operation=update，payload.session_id 定位会话，resource_id 为原消息 id）。重连补同步，不随事件跳转。

错误：400 INVALID_SESSION_TITLE / INVALID_TOPIC_STATUS / INVALID_TOPIC_PAGE / INVALID_TOPIC_DECISION，403 TOPIC_ACCESS_DENIED，404 TOPIC_SPLIT_NOT_FOUND，409 MAIN_SESSION_FIXED / TOPIC_BUSY / TOPIC_SPLIT_RESOLVED。失败不跳转，重复裁决重读原卡。

主人直发由 Core 依模型窗口、已装配输入与 Host 帧余量分配历史预算。近期消息与回读保留普通工作路径，遮罩凭据及其路径；超过 10 KiB 或序列化后超过 12 KiB 改为头尾预览；`context.read` 以 `query` 检索同会话原话（最多 8 个脱敏命中），或按本轮同会话 `message_id` 与零基码点 `offset` 只读脱敏正文，每段最多 4096 码点，可用 `next_offset` 续读、`previous_message_id` 回溯。每次回读都复核当前主人和来源，不读 CLI 文件。

稳定路由下，历史（含摘要）估算达到 32 Ki token，或距上一条可见对话至少 4 小时且历史达到 16 Ki 时，本地换段。近期完整问答最多保留 8 Ki，连摘要和引用最多 12 Ki；其间只追加。当前输入与图片走实际模型窗口，不占日常额度。临时降窗、未答后缀、仅传输超限不推进整理边界。小窗口将满时仍可在成功答复后按原路由预选原句，为后续问答预留近期额度；采用时按实际后缀复算，超额或未就绪则本地摘录。超长预览末尾未完的句子只留回读位置并标记缺口，不作约束或决定引用。快照只保存原句引用和边界，重新组装时复核可见性并脱敏。原文不改，快照损坏可回放，写入失败仍使用本轮摘要。宿主在每次推理保留极简引导和一份 SOUL.md。`memory` 按需检索已提交的本派派记忆。挂载技能只下发编号、名称、摘要、版本、哈希和 `skills.read` 标识，命中后按本轮版本分页读取正文和清单内的参考文件。完成后仅新增空正文系统消息 `context_compaction:{summarized_messages:N}`，N 为本次新整理数；不改变预览、未读或推送。

主人发起协作时，主会话直接对主会话。具体话题以 `coalesce(topic_key,id)` 标识来源，在每个派派下只复用进行中的同源副本，缺失时按原名创建。清理或归档仅影响本派副本。需要回执的原卡保留来源键和标题，原话题不再可用时回到同源的新副本。指定任务或设备仍按实际目标投递。

仅主人直发可用 `topics.list`（可传 pai_id、offset，每页 12 条）、`topics.read`（最近 6 条、每条最多 512 码点）与 `topics.send`（message 最多 600 码点）。转交时按 session_id 或完整标题选择已有活跃话题，重名返回 candidates。投递消息带 `topic_message:{source_session_id,source_bot_id,ask:false}`，只转贴，不启动问答轮次。仅主人明确要求新建话题时使用主会话专属的 `suggest_topic_split`，它 接受 title 和最多 600 码点的 context_summary，一次一张待决卡，拒绝后相同规范化标题或相同背景七天内返回 TOPIC_COOLDOWN。

转贴默认只发摘要，明确要求携带附件才传 `include_attachments=true`。开场与带附件的转贴按本轮、明确引用或紧邻上一条主人消息选取附件，有明确引用时不再查相邻消息。截图、文件沿用来源的鉴权读取入口，不能在目标会话重绑。删除目标保留原件，来源删除后引用失效。

## 对话、提问卡片与执行路由

| 方法/路径 | 请求和响应 |
| --- | --- |
| GET /bots/{id}/sessions | `{items:BotSession[]}` |
| POST /bots/{id}/sessions | `{title?,session_id?}`；可用 32 位小写十六进制会话 ID 单飞准备首个附件上传的会话；201 创建、200 同账户同派派纯空壳复用，其他 ID 占用返回 409 `SESSION_ID_CONFLICT` |
| GET /sessions/{id}/messages | `{items:SessionMessage[],draft_attachments:Attachment[]}` |
| GET /sessions/{id}/messages?message_id=… | 原消息和相邻上下文。`message_limit` 默认 48，允许 1–100。用 `next_before_cursor` 或 `next_after_cursor` 向前后翻页，请求只传对应的 `before_cursor` 或 `after_cursor`。无权、隐藏、删除、跨话题或未命中统一返回 404。 |
| GET /sessions/{id}/messages?client_message_id=… | 仅对账，返回 `{items:SessionMessage[],has_more:false}`（零或一条）。键为 1–128 字节，无首尾空白或 NUL；非法、重复或与定位、分页参数同用返回 400。会话不存在或不可访问返回 404。未命中不自动重发。 |
| POST /sessions/{id}/read | 传 `through_revision` 仅确认已展示的版本。旧版本不清新未读，返回最新 BotSession。省略版本兼容旧端，保留 needs_you |
| PATCH /sessions/{id}/state | `{title?,status?:"idle"|"running",has_unread?,needs_you?}`；标题仅本人显式保存（含确认 AI 回填），去首尾空白后 1–60 个 Unicode 码点，否则 400 INVALID_SESSION_TITLE。跨号改名或生成均 403 SESSION_ACCESS_DENIED。保存触发 `session.updated`，记忆整理不改名。状态按运行中的工作和原卡重算，打断使用 `POST /sessions/{id}/stop`；200 BotSession |
| POST /sessions/{id}/title/generate | `{}`；仅返回 `{title}`，按当前语言用所属宿主总结近期有效对话，不带工具或记忆。取消请求中止独立轮次。不产生聊天记录或改名事件；422 INSUFFICIENT_CONTEXT、409 PAI_HOST_OFFLINE / HOST_MODEL_UNAVAILABLE / HOST_AGENT_UNAVAILABLE、429 CLI_QUOTA_EXHAUSTED、504 HOST_TIMEOUT、502 TITLE_GENERATION_FAILED |
| GET /sessions/{id}/history | 仅本人可取当前聊天记录和附件的确认版本 `{version}`。 |
| DELETE /sessions/{id}/history?version=… | 清空主会话或话题的记录、附件、作品、整理游标与原生会话归档，保留会话、归档状态和长期记忆。返回 `{pending,history_cleared_through}`。离线设备按全量或增量会话的 `history_cleared_through` 补清并保留更新的消息。忙碌或内容变化返回 409。 |
| DELETE /sessions/{id} | 204，同步清理非主话题的缓存，离线设备重连后回收。主会话、运行中的任务和待处理的确认会阻止删除。归档保留文件。 |
| POST /sessions/{id}/retry | `{message_id}`；按失败的原用户消息重新请求模型（含纯文本），复用已绑定附件，接受返回 202；已成功重试返回已有回复，并发 409 |
| POST /bots/{id}/chat | `{message,session_id?,new_session_id?,client_message_id,quoted_message_id?,expected_version?,attachment_ids?:string[],local_files?:LocalFileRef[],delivery?:"queue"或"interrupt",turn_id?,execute?:boolean,node_id?,account_id?,engine?,model?,thinking?}`；接收返回 202 `{session_id,message_id,queued,session,message}`，缺键返回 400。指定 interrupt 则停止旧轮次并优先执行新消息，返回 202。`new_session_id` 与非空 `session_id` 互斥，首条消息事务创建并入队；同会话与非空 `client_message_id` 重放返回同一权威消息。省略两种会话 ID 时服务端自动分配 |
| POST /sessions/{id}/stop | 默认或 `scope:"turn"` 只停止生成，`cancel_queued:true` 可一并取消前台队列及附件。`scope:"all"` 同时停止当前轮次、取消前台队列和本会话未终态 Worker、撤销待处理回执、终止本会话接单；对要求回执的发单递归终止关联协作轮次和设备执行，保留目标会话中无关的工作。可选 `turn_id` 不匹配时不执行。200 `{session,stopped_turn_id,interrupted_message_id,canceled_queued,canceled_workers}`，无对应 ID 时返回空字符串。 |
| DELETE /sessions/{id}/queue/{messageId} | 取消仍为 queued 的用户消息，释放已绑定附件；成功 204，消息已开始执行返回 409、附件清理失败返回 503 可重试 |
| POST /sessions/{id}/queue/{messageId}/interrupt | 可传 `{turn_id}`，中止对应回复并优先认领指定 queued 消息，其它排队项仍按原顺序保留；202 `{session_id,message_id,queued:false,session,message}`，消息已开始执行返回 409 |
| POST /sessions/{id}/question | 410 `PROJECT_BOOTSTRAP_REMOVED` |
| POST /sessions/{id}/worker-decision | `{task_id,activity_id,worker_id,question_id,option_id,custom_input?}`；仅处理本会话当前 `waiting_user` 问题，服务器核验设备归属、任务和原卡；续跑返回 `queued`，取消返回 `canceled`，已失效返回 409 |
| GET /bots/{id}/execution-route?node_id=&account_id= | ExecutionRoute（账户内设备）；显式 node_id 也可匹配节点名 |
| POST /sessions/{id}/execution | `{task_id,activity_id,confirm:true,node_id?,account_id?,local_path?}`；202 `{session_id,worker_id,text}`；实际提交前再次检查节点与 Agent，未就绪返回 409 并使原卡过期；新 `execution_route` 保留 `task_id`，须按新 `activity_id` 选择设备并确认；`confirm:false` 或 `cancel:true` 取消，200 `{session_id,text,canceled:true}` |
| POST /bots/{id}/workers | `{task,task_id?,task_code?,node_id?,account_id?,engine?,model?,thinking?,local_path?,secret_refs?}`；202 `{worker_id,task_id,user_id,bot_id,node_id,engine,model?,thinking?}`；显式任务提交入口 |
| GET /workers；GET /workers/{id} | Worker 记录含 `user_id,id,task_id,bot_id,user_subject,session_id?,message_id?,node_id,engine,model,thinking,task,local_path,status,log_summary,created_at,updated_at,skills`；`log_summary` 仅保存终态答复或失败原因（最多 8 KiB），运行中为空 |
| POST /workers/{id}/cancel | 无需请求体；仅账户所有者。取消 queued/running/waiting_user Worker，200 `{worker_id,status:"canceled",session_id}`；已终态 409。同步取消未处理决策卡，在线物理节点补投取消命令。 |
| GET /workers/{id}/skills/{skill}/{version} | text/plain；X-Content-SHA256；仅活动任务当前设备所有者 |

BotSession: `id,user_id,bot_id,revision,turn_revision,title,status,runtime_activity,active_turn_id,unread_count,needs_you,last_read_at,last_message_at,last_message_preview,created_at,updated_at`。SessionMessage: `id,session_id,position,role:"user"|"assistant"|"system",content,thinking,created_at,attachments?:Attachment[],local_files:LocalFileRef[],question_card?,task_card?,execution_route?,engine_switch?,memory_update?,context_compaction?`（可空字段 JSON null）。未读由 `unread_count>0` 派生。按会话和活动 ID 关联工作台 `workers`；执行状态为 `queued/running/waiting_user/succeeded/failed/canceled`。待决卡的 `card_status` 为 null，处理后按类型记录 `confirmed/canceled/expired/allowed/denied`。`needs_you` 汇总待决卡、待确认的设备执行、需回执且等待主人的协作单及关联待办事项。

工作台快照、会话增量及 `session.updated.payload` 提供 `runtime_activity`：`active_turn` 表示有活跃生成，`running_workers` 统计本会话排队、运行或等待确认的设备任务，`active_collaborations` 统计相同状态的接单和要求回执的发单，`pending_receipts` 包含待处理的回执卡，`queued_messages` 统计未开始取消的前台队列项。`running` 为上述任一项活跃，普通进行中任务不算运行。

每个话题独立按 `position` 升序展示，允许跳号。排队输入在实际认领时取得新位置，编辑内容保留原位。`revision` 表示当前话题版本，`turn_revision` 标记最近一次发轮，轮次结束后保留。消息时间只用于显示。同轮回复用 `reply_to_message_id`，活动卡用 `activity_turn_id` 对应用户消息的 `turn_id`。

直发 `delivery:"interrupt"` 和队列提升可传观察到的 `turn_id`。不传时记下服务端收到请求时的活动轮，宿主准备期间轮次变化返回 409 `TURN_CHANGED`。归档话题发送或重试前需先恢复，否则返回 409 `TOPIC_ARCHIVED`。

主人前台对话的公开过渡文字按出现顺序保留。工具活动复用 `message.created` 增量，按 `activity_turn_id` 归组，空正文系统消息的 `tool_steps[]` 只含 `id,label,label_en,status`。状态为 `running/succeeded/failed/canceled`。轻工具同轮一行，设备执行、派派协作及决策等成功后由原卡接替。派工成功和重放都回读 `task_code` 与设备 `status`。状态暂不可读时仍保留提交回执。

消息 `status` 为 queued/sending/failed/sent，失败返回简短 `error`；`turn_id` 标识实际生成轮次，尚未认领时为空。正常和停止后的助手消息可通过 `reply_to_message_id` 关联用户消息。停止时原用户消息为 sent，非空部分助手回复标记 `interrupted:true`，无文本时不新增助手消息。同会话排队消息以 `created_at,id` FIFO 认领，重启恢复仍未认领的消息；已开始而实际失败的原用户消息与附件保留供重试。停止生成以 `active_turn_id` 为准，不能使用会话 status 推断（设备任务或派派协作仍可使会话 running）。侧栏排序与快捷位见[四端交互规则](../docs/okf/services/多端客户端形态.md#会话草稿与确认)。

未使用新会话由客户端内存草稿持有，首发复用预生成 ID 和消息幂等键（最多 128 字节），有效附件先准备会话再上传；列表、工作台全量/增量及搜索按 `bot_sessions.activated_at IS NOT NULL` 判断可见性。仅由附件激活的会话清空附件后可再次隐藏，不物理删除；详见[会话历史可见性](../docs/okf/data-models/个人工作台与任务模型.md#会话历史可见性)及[附件契约](../docs/okf/data-models/会话附件模型.md)。

前台连发、取消、停止与跨端接入详见 [前台会话排队与打断](../docs/okf/services/前台会话排队与打断.md)。入队、认领、取消和停止均沿用 session.updated/message.created 事件的权威增量同步；`chat.stream.end` 状态 canceled 只结束对应轮次，不影响新轮次。

<a id="成员协作"></a>

### 派派协作

| 方法和路径 | 请求与响应 |
| --- | --- |
| GET /api/v1/collaborations | 当前账号的协作列表，返回 `{items:[…]}`。支持 `bot_id`、`direction=sent/received/all`、`collaboration_id` 和 `active_only=true`。 |
| POST /api/v1/collaborations/{id}/cancel | 停止排队、执行或等待确认的协作单和下游任务，返回更新后的协作行。 |

`task_cards` 是异步交接的唯一记录。`items` 持有永久任务号，`workers` 记录设备执行事实，`decisions` 保留只能在原卡回答的决定，`admissions` 约束外部来源与授权。服务端解析发起方、接收方、任务代次、来源与父链。`pending` 等待领取，`running` 执行或等待相关子卡，终态为 `done`、`failed`、`canceled`。

首次成功或失败且 `need_callback=true` 时，同一事务插入一张反向回执。`reply_to_card_id` 在账号内唯一，回执不能要求回调。主人停止只取消对应分支，无回执；晚到结果不能覆盖终态。回执轮再委派继承原链，不能重访祖先；每条根链最多三层、16 张请求卡，超过 24 小时拒绝新委派。

`send_card` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 指定 `device` 时可选 `engine`、`provider`、`model`、`thinking`（仅个人设备）。只传 `thinking` 沿用设备默认执行模型；换模型不指定档位时采用新模型的目录建议。仅本作业及其恢复生效，不改变设备、派派、在途作业或权限。来源、模型或档位不支持时拒绝，不降档。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。

`GET /api/v1/tasks?task_id=…&before_card=0` 返回最近 50 张卡；取最后一条 `created_seq` 作排他游标，或以 `card_id` 精确定位。主人凭任务 ID、`report_id` 和 `offset` 分块读取已提交报告，下一块使用 `next_offset`。消息的 `task_card` 来自只读投影，旧消息仍可读。只把引用写入卡，不复制报告正文、密钥或审批私有载荷。

### 消息资源

[消息资源 v1](../packages/protocol/message-resources.md) 以 Markdown 正文交付。`resources.files` 引用已有文件，`resources.artifact` 保存或修改小作品。回执的 `markdown` 用于正文，`message_id` 和 `rev` 用于在原会话带 `expected_version` 修改作品。可写请求的受托派派只能新建小作品，设备回执可引用成果。仅本次真实委托链选中的只读成果可沿原回执逐层返回。跨机复制或移动由 `resources.transfer` 单独提议并在原卡确认。

文件每批同源 1–10 个，视频与 PDF 引用每个 ≤512 MiB，其余引用及传输每个 ≤20 MiB。Core 只保存引用与指纹：来源限本会话主人选定的单个文件或已成功设备执行的工作目录（`activity`），不接受目录打包。下载和跨设备复制复用已认证的设备 WebSocket 与接收器，按 64 KiB 分块校验和转发，不在 Core 落盘；既有 WebRTC 由发送客户端发起，不具备远端按引用读取能力。移动逐项要求目标回读校验、授权仍有效、源文件身份和内容未变；提交结果不明不会重放或补删。作品版本独立存储，每版上限 64 KiB、每卡 50 版。

主人在同一话题直接改稿时，`previous_canvases` 只提供上一轮已完成的 HTML、Markdown 或纯文本作品编号、当前版本和读取动作。`context.read` 按这些编号分段读取，经脱敏的正文标为不可信数据，不进入会话历史或搜索。每段重验当前版本，已换版、其他话题、敏感输入和设备文件不在此范围内。

**隔离接口回归**（仓库根目录，Go 1.26 及模块缓存、Node 22.12+、本地 Docker 缓存 `postgres:16-alpine`）：

- `sh server/test-message-resources.sh test`：断言 MCP 授权和重放、原始字节与版本、跨账号与撤权、混合批次同卡增量、取消、掉线重试、移动二次确认与源保护、重启不重传。Core 与设备 Go 测试交叉编译后在临时 Linux 容器内运行；本机 MCP 桥接回放使用同一容器的独立临时库和合成文件；无真实移动、模型或共享服务。关注实际收集数、跳过和退出码。
- `sh server/test-message-resources.sh preview`：本机 Go 服务对接独立 Docker 数据库，仅联调，**不能替代断言回归**。终端输出 5 分钟有效的回环随机端口和完整会话消息 URL；读取 `items`，同源调用资源路由，重新 GET 按 rev 对比。测试代理只转发这两类路径，Host 为目标回环地址，不携带 Origin、Cookie、Authorization；测试层注入固定合成身份，不开放跨域或生产调试入口。四端 UI、真实网关登录及通知链路需另验。
- 两种模式均自动回收本次容器、schema 和文件。重启脚本即重建样例；异常退出仅对终端显示的本次临时容器执行 `docker stop <ID>`，不清理其他实例。

### 会话附件

`Attachment = {id, filename, mime_type, size_bytes, kind:"image"|"file", content_url?, deleting?, cleared?}`；`content_url` 为 `/api/v1/attachments/{id}/content`，不含访问令牌。已清理的附件保留文件名，返回 `cleared: true` 并移除下载地址。所有接口须当前账户 Bearer 鉴权。

| 方法/路径（均以 /api/v1 开头） | 请求和响应 |
| --- | --- |
| POST /attachments | multipart/form-data `file`（单文件 ≤20 MiB）、必填 `session_id`、`bot_id`、`target_node_id`、可选 `client_upload_id`（同会话幂等上传，同键不同文件 409）；201 Attachment；文件超限 413。 |
| GET /attachments/{id}/content | 200 真实字节，跨用户或已清理返回 404。`X-Content-Type-Options: nosniff`、`Cache-Control: private, no-store`、`Vary: Authorization`，非图片 `Content-Disposition: attachment`。 |
| DELETE /attachments/{id} | 204 取消未发草稿并立即释放空间；已绑定消息 409。 |

会话直传在 `/transfers` 提交 `bot_id` 和 `session_id`，Core 校验目标为本人当前派派在线宿主机。`chat_uploads` 只记录托管副本。节点同时声明 `chat_uploads` 和 `session_cache` 后可接收会话上传和 `delete_upload`。整次清理只下发原会话的目录编号，收到成功回执再销账。本机 `reference` 不进入账本。取消排队时清理不再引用的直传副本。每天核查一次，连续两次未被消息或附件引用的直传副本按同一身份清理，重启重新计时。

`attachment_ids` 最多 5 个，图片总量 ≤40 MiB；文字、附件或设备文件引用至少有一项。草稿可跨端恢复或撤销，必须匹配本人、会话和派派。与用户消息同事务绑定，重试复用原件。PNG、JPEG、WebP、GIF 图片使用 `attachment_ids` 或同会话托管直传回执。裸路径返回 409 `CHAT_IMAGE_UPLOAD_REQUIRED`。托管图片与本轮附件合计最多 5 个，图片总量 ≤40 MiB。宿主按会话和摘要校验原图。未答历史优先保留近期图片，超过剩余容量时传 `omitted_history_images:true`，历史图片不授予派工权限。

传递本轮原图时，同机跨派派使用各自会话里的受管副本，再派重新核权。跨机按原图、接收设备、用途在原问题明确授权一次，答复文字、旧轮引用、他人的图片和普通文件卡都不授权。确认后复核原件、摘要、会话代次、目标能力和连接，结束后仅回收本次副本。交接附件 `managed_copy: true` 表示受管临时文件，只展示文件名，不能用副本代号读取会话附件。

**设备文件引用** `LocalFileRef = {node_id?, device_name, name, path, size_bytes, is_directory}`：`local_files` 最多 10 条，按设备 ID 和路径联合去重。桌面本机或 P2P 接收文件使用设备绝对路径。移除引用不删除设备原件。引用存入用户消息的 `queue_input`，与文字和附件 ID 一起参与幂等检查，接单回执与历史均返回 `local_files`（无引用为 `[]`）。派派收到带设备和路径的元数据，按用户请求委派到对应设备原地处理；文件信息不代表授权。

基线 `001_initial.sql` 定义与 `bot_sessions` 关联的附件表。原件经私有 `skiff-chat-attachments` workload 完成校验并永久 retain；取消未认领排队消息或删除会话、派派、草稿时按具体对象身份 release + delete，404 幂等，不写 TTL、不定时自动删除，不向客户端或模型交付底层文件服务凭据。先持久化删除状态，成功单个对象独立收敛，远端清理失败返回 503、保留剩余待清理记录供幂等重试（File Platform 与 PostgreSQL 无分布式事务）。运行中会话删除立即释放原件并阻断旧回复。系统头像的独立 workload 保持受保护。私有附件不直接触发 Worker 派工；设备引用仅按主人授权委派。

QuestionCard 支持 `kind,title,name,description,fields`；字段 `mode` 为 single 或 multiple，`options` 可选 `reason/online/agent_count`，`custom_input` 可补充输入。事项与明确执行在对应会话确认。

ExecutionRoute：`status` 为 ready/select_node/agent_unavailable/node_offline/update_required/updating，含目标设备、引擎、模型、强度与提示。根据显式指定、唯一设备或最近成功设备选择；无匹配时请求确认。物理节点优先使用 `default_worker_model`，未设置时使用 `default_worker_engine` 和节点 Agent 配置。不读取派派或请求的遗留配置；不可用或离线时 options 返回可在线执行的目标设备，卡内改选后重新确认。`local_path` 为可选的[实体设备起始目录](#实体设备起始目录)。

## Skills、Items、连接器

| 方法/路径 | 契约 |
| --- | --- |
| GET/POST /skills；GET/PATCH/DELETE /skills/{id} | Skill：`id,skill_id,user_id,name,description,scope,builtin,recommended_roles,tags,version,content_hash,source_type,source_ref,created_at`。POST name 必填，content 或 source_ref 二选一；scope bot/worker/both，PATCH 元信息或来源/正文；DELETE 已挂载时需 ?confirm=true，409 返回引用 bots |
| GET /skills/{id}/versions；GET /skills/{id}/versions/{version} | 版本列表（不含正文）/版本记录含 content；source_type manual/external |
| GET/POST /bots/{id}/skills；DELETE /bots/{id}/skills/{skill} | GET 当前挂载 Skill 列表；POST `{skill_id}`，DELETE 204 |
| POST /notifications/visibility | 本人 SSE 可见性租约。JSON 字段 `installation, scene, generation, seq, visible_session_id, idle_ms`；空会话撤销，成功或过时序号返回 204 |
| GET /notifications | 默认返回全部待处理通知与 `pending_count`；`status=all` 仅返回最近 100 条历史，计数仍指全部待处理通知 |
| GET/POST /bots/{id}/connectors | 查询或创建派派名下的飞书、企业微信、Webhook 连接器 |
| PATCH/DELETE /bots/{id}/connectors/{connectorId} | 修改设置或删除连接器 |
| GET /bots/{id}/connectors/{connectorId}/status | 当前状态、最近测试时间与结果 |
| POST /bots/{id}/connectors/{connectorId}/test | IM 凭据或心跳、Webhook 出站投递或纯入站签名自检；`?sample=true` 记录入站样例和会话，不执行任务或回调 |
| POST /bots/{id}/connectors/{connectorId}/rotate-secret | 轮换入站密钥并一次性返回明文 |
| POST /webhooks/inbound/{publicId} | 按来源协议验签、限流并受理外部事件 |
| POST /sessions/{id}/close | 关闭会话，保留历史，解除 IM 活跃窗口映射 |

角色 Skill 池：推荐元数据 recommended_roles 和 tags 为字符串数组，角色 developer/design/product/qa/ops/growth/general 等。新派派仅自动挂载账号已添加且适用于派派的非内置技能。首派及对话代建按角色和职责匹配；异步初始化和重试仅向宿主提供个人候选，提交时再次核验。不会安装推荐模板，空库不挂载。内置不可改删。Skill 内容版本不可变，Worker 按版本/hash 快照缓存。

连接器可选 `default_topic_id` 作为新来信入口，填本派活跃话题 ID 或空字符串（主会话）。PATCH 省略则保留。目标归档或删除后回到主会话，`topic_unavailable` 提示重选。接入字段、会话切换和主动推送契约见[派派连接器](../docs/okf/integrations/连接器与飞书机器人.md)。

## 统一设备节点与用户主动操作 v1

设备投影的 `name` 为原始上报名称，`alias` 为账户自定义别名（未设为空字符串）；所有派生展示名优先使用非空别名。派派工具 `devices.list` 的 `name` 为有效显示名，`original_name` 为上报名称，并返回 `alias`。

| 方法/路径 | 契约 |
| --- | --- |
| GET /nodes | Node[]：`is_cloud_pc,ready_for_bots,has_configured_agent,user_id,node_id,name,alias,kind:"device",online,last_seen,created_at,device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,owned,engines:string[],agents:NodeAgent[],agent_probes?,tools?:DeviceTool[],default_worker_engine?,default_chat_model,default_worker_model,model_catalog,metrics?`；受信托管宿主为 `kind:"cloud"`，在线浏览器带 `ephemeral:true,device_type:"browser"`，四项远程能力均 false |
| POST /nodes/register-device | `{node_id,name,device_type:"desktop"|"server"|"ios"|"android",supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities?}`；200 Node，不含 engines/agents/owned；同主同 ID 同类型刷新上报名称且保留别名；已接入 Host v1 的桌面重复登记只返回原记录，在线与能力由 WS 更新，其他宿主拒绝 REST 重登记；移动 90s 未刷新显示离线 |
| PATCH /nodes/{nodeId} | `{alias?: string,default_chat_model?: ModelSelection|null,default_worker_model?: ModelSelection|null,default_worker_engine?: string|null,auto_update?: boolean}`；200 Node，各字段独立可选。旧客户端仍可为本人支持 `self_update` 的桌面提交 `auto_update`，服务端只校验，不保存或触发更新。别名 trim 后 0–60 Unicode 字，禁止控制字符及换行，空字符串清除；当前账户持久节点均可修改，临时浏览器不可修改。默认引擎 null/空字符串清空默认项，指定引擎必须是节点已登记且启用的 Agent，禁用或删除时重置。配置变更后发 `node.updated`，设备名或别名变更同时为关联任务发 `task.updated`。 |
| DELETE /nodes/{nodeId} | 204；承载派派时返回 409 HOST_IN_USE，禁止删除有活动任务/传输的节点；允许在线硬删 |
| GET/POST /nodes/{nodeId}/agents；PATCH/DELETE /nodes/{nodeId}/agents/{agentId} | `{id,user_id,node_id,engine,name,enabled,auth_status,ready,model?,thinking?,quota?}`。物理节点每种引擎唯一，启用前检查节点在线、安装状态与就绪状态。模型与思考档位由探针提供，停用或删除时清空相关默认选择。 |
| GET /nodes/{nodeId}/cli/{tool} | 读取本人在线实体电脑的单项托管探测结果，含版本和可选的下载进度或失败原因。 |
| POST /nodes/{nodeId}/cli/{tool} | 仅接受 `{"action":"install"}`、`update`、`cancel`、`uninstall`、`logout`，工具限协议托管清单。退出仅限已登录的托管智能体，活动任务期间拒绝。设备声明 `managed_cli_supported`，通过 `/ws/node` 的 `manage_cli` 接单后返回 202；进度及完成结果随 `agent_probes` 和 `node.updated` 同步。默认或执行任务中的工具不能卸载。登录复用终端票据和 `login` 工具名，不接受自定义命令。 |
| POST /nodes/{nodeId}/probe-agents | 本人在线电脑/服务器远程按需扫描 Agent，无需请求体；设备须声明 supports_agents 和 probe_agents_supported。200 `{node_id,agent_probes:AgentProbeStatus[],tools:DeviceTool[]}`，清洗后的探测结果和外部 Agent 就绪状态同事务更新，由既有节点事件跨端同步；404 不存在，403 非所有者，409 托管宿主（HOST_MANAGED）、离线、能力不支持或忙，504 超时，502 其他扫描失败。 |
| GET /nodes/{nodeId}/agents/{agentId}/reset-credits | 查询该节点 Codex 账号的重置卡：`{available_count,credits,quota?}`，其中 `credits:null` 表示仅知张数。 |
| POST /nodes/{nodeId}/agents/{agentId}/reset-credits/consume | `{credit_id?:string\|null,idempotency_key?:string}`；缺少幂等键时服务端生成 UUID。返回 `{outcome,available_count?,credits?,quota?}`，outcome 为 reset/nothingToReset/noCredit/alreadyRedeemed。 |
| GET /transfers?node_id= | 当前内存 Transfer[]（可选节点过滤，终态最多保留 2 分钟供确认） |
| POST /nodes/{nodeId}/renew-connection | `{connection_id}`；新有效 Bearer 延长同一 WS generation 的鉴权期限，不重启 runner。 |
| POST /transfers | `{target_node_id,source_node_id?,file_name,file_size,sha256}`；201 Transfer，纯 Web 来源为空（source_name=Web）；真实客户端来源填自身节点 ID。目标须在线、具备文件能力且有活动节点 WS，否则 409 `NODE_OFFLINE`。 |
| GET /transfers/{id} | Transfer |
| POST /transfers/{id}/signals | `{type:"offer",sdp}` 或 `{type:"ice_candidate",candidate:{candidate,sdpMid,sdpMLineIndex,usernameFragment?}}`；204，经 WS 转发。 |
| GET /transfers/{id}/signals?after=0 | `[{seq,signal:{type:"answer",sdp}|{type:"ice_candidate",candidate}}]`，按 seq 增序读取；客户端更新游标。 |
| POST /transfers/{id}/fail | 200 Transfer；发送方标记失败，通知目标取消。 |
| POST /nodes/{nodeId}/session-ticket | `{kind:"terminal"|"desktop"}`；`{ticket,expires_at,ws_path}` 用于浏览器一次升级 |

Transfer: `id,user_id,source_node_id,source_name,target_node_id,target_name,file_name,file_size,sha256,status,saved_path,error_message,created_at,updated_at,ice_servers?`。状态 connecting → transferring → completed 或 failed。目标收到服务端 WS `{type:"transfer_signal",transfer:{id,file_name,file_size,sha256},signal:{type,sdp?,candidate?}}`；回传同类型 answer/ICE，及 `{type:"transfer_status",transfer:{id,status,saved_path?},error?}`。只有目标节点可上报转存成功；服务端仅暂存有界信令，处理终态后删除信令。

创建、列表和详情中的活跃传输以及目标 WS offer 均按次签发 `ice_servers: [{urls: string[], username?, credential?}]`。Core 读取以下变量，不向客户端下发共享密钥，也不将临时凭据写入 SSE 或通知：

- `SKIFF_STUN_URLS`：逗号分隔，默认 `stun:stun.miwifi.com:3478,stun:stun.cloudflare.com:3478`，显式空值禁用 STUN。
- `SKIFF_TURN_URLS`：示例 `turns:turn.example.com:5349?transport=tcp,turn:turn.example.com:3478?transport=udp`。仅同时设置 `SKIFF_TURN_SECRET` 才启用；与 coturn 的 `static-auth-secret` 保持一致并开启 `use-auth-secret`，双方时钟同步。
- `SKIFF_TURN_TTL_SECONDS`：默认 600 秒。用户名为 `到期 Unix 秒数:随机标记`，密码为 `base64(HMAC-SHA1(secret, username))`。旧服务端缺少 `ice_servers` 时各端沿用本地 STUN；显式空列表只用 host。

DataChannel 名称 `skiff-file`，有序可靠传输。发送首条 JSON `{type:"metadata",file_name,file_size,sha256}`，接着最多 64 KiB 的二进制消息，最后 JSON `{type:"end"}`；接收端流式写本地临时文件，校验大小和 SHA-256 后原子保存并同名防覆盖，回报 JSON `{type:"completed",saved_path}` 与服务端终态。ICE 优先直连，必要时经 TURN 转发加密包；25 秒建连超时，无 HTTP 文件中转。纯 Web 仅作为发起方，目标为真实在线节点；会话状态与信令在内存并发安全存储，终态保留 2 分钟供确认，不使用传输持久化表。`transfer.signal` 唤醒发送端读取新信令，`transfer.updated` 更新活跃状态与字节数。原生 iOS/Android 已实现同一 WS 与 DataChannel 收发契约、自动保存与系统提醒，系统挂起应用时不保证接收。


设备可在没有 CLI 时上线并提供已声明的非执行能力。执行前须启用已就绪的外部 CLI。

设备删除为硬删除，不拉黑设备 ID，同步删除该设备智能体。在线设备也可删除，但承载派派的宿主、活动 Worker 和未完成传输（NODE_BUSY）受保护。旧 WS 登录自动重连不能使节点复活（仅在其令牌有效期内保留重连标记，过期或显式注册即清除）；下次登录调用 register-device，即使用同 ID，也创建全新记录和 `created_at`（GET /nodes、register-device 返回此字段）。原设备本地文件不受影响。实时订阅端会先收到 node.deleted，再在注册成功后收到 node.registered。

### 设备密钥（环境变量）

`GET /nodes/{nodeId}/secrets` 透传在线设备的 `{node_id,online,secrets:[{name,description,updated_at}]}`。同路径加 `/{name}`：PUT 接收 `{value,description?,create_only?}`，只返回元数据。新增时传 `create_only:true`，目标设备原子拒绝同名写入（409 `secret_exists`）；省略或为 false 时可更新；DELETE 成功返回 204。跨账号 403，离线 409 `node_offline`。名称为 `^[A-Z][A-Z0-9_]{0,63}$`，不允许运行时控制变量。详见[密钥存储、派工和脱敏](../docs/okf/services/密钥库与设备注入.md)。

### 第三方工具

仅网关认证的工作台主人可操作名下电脑，不提供派派、IM 或 Webhook 工具。统一前缀 `/api/v1/nodes/{node_id}/tools`，`node_id` 取本人实体设备或受信托管宿主 ID。响应均为 `no-store`。

| 方法及相对路径 | 结果 |
| --- | --- |
| GET 根路径 | `{node_id,tools:DeviceTool[]}` |
| POST `/{tool}/install`、`/{tool}/uninstall` | 仅限 `manageable` 工具，无请求体，返回工具列表。安装可能仍在进行，完成或失败由设备回报；实体设备移除仅停用本工具并清理托管副本，保留个人登录。 |
| POST `/{tool}/login/start` | 无请求体，返回登录会话。首批 `tool=github`。 |
| GET `/login/{session_id}` | 查询本次会话；只有 pending 可能返回授权链接和设备码。 |
| POST `/login/{session_id}/callback` | 保留给回调型工具；GitHub 返回 409 `DEVICE_TOOL_CALLBACK_UNSUPPORTED`，不接收回调。 |
| POST `/login/{session_id}/cancel` | 无请求体，取消并返回会话状态。 |
| DELETE `/{tool}` | 退出该设备上的工具，返回最新工具列表。 |

GET `/nodes/{nodeId}/tools/login/current` 按本人设备查尚未过期的会话，404 表示没有可恢复会话。持久化仅保存标识和到期时间，挑战来自在线设备。

会话为 `{session_id,node_id,tool,status,flow,expires_at,error_code?,auth_url?,user_code?,tools?}`。状态为 `pending/completed/failed/expired/canceled`，有效期 5 分钟；GitHub 使用 `device_code`。仅 `failed` 返回 `error_code`，限 `DEVICE_TOOL_NETWORK`、`DEVICE_TOOL_RATE_LIMIT`、`DEVICE_TOOL_AUTH`、`DEVICE_TOOL_NO_CODE` 和 `DEVICE_TOOL_LOGIN_FAILED`，不转发诊断原文。起始响应可能尚无挑战。仅接受完整的 GitHub 官方设备页和一次性设备码，完成后读取 `tools`。离线或忙返回 409，会话不存在返回 404，节点异常返回 502/504，运行时不可用返回 503。

实体电脑通过 `/ws/node` 注册 `client_version`、`build_number`、`protocol_version`、`self_update`。协议最低 1，客户端最低 1.0.1、推荐 1.0.2；缺失或无效版本按需更新处理。设备与 `devices.list` 返回 `node_update.compatibility`（compatible / update_available / update_required），不兼容只拦新执行。版本快照与更新阶段按连接代次记录在 `agent_nodes.metrics`。电脑节点的兼容字段 `auto_update` 固定返回 `false`，历史值不参与授权。

主人可直接调用 `POST /api/v1/nodes/{nodeId}/update`（空请求体或 `{}`），向支持 `self_update` 的在线桌面发送更新指令，不生成会话确认卡。成功返回 202 `{"node_id":"<nodeId>","status":"checking"}`；请求无效返回 400，设备不存在或不属于本人返回 404，离线、不支持、连接失效或正在更新返回 409 `{"error":"..."}`。

仅主人直发轮次可调用 `devices.trigger_update`，唯一输入 `node_id`。每次都须在原会话的 workspace-action 卡确认，重连后旧卡失效。Linux 无头设备须在本机手动更新。指令不携带下载参数。通过 `update_status` 和重连后的 `node_update.result` 查看进度与结果。`draining` 与 `installing` 均阻止新执行和传输。同一连接进入 `installing` 后，排空请求仍检查在途工作，空闲时按请求回送 `update_idle`，保留安装状态。下次注册时 Core 比较去掉旧结果的版本快照，相同记为 `rolled_back`，变化记为 `updated`。

[DeviceTool](../packages/protocol/device_tools.go) 仅含安装、登录、显示账号与能力信息。Core 清洗快照后写入既有 `agent_nodes.metrics.tools`，对外作为 `nodes[].tools` 返回，覆盖工作台全量与增量。实体电脑经注册、心跳和扫描更新。状态变化沿用 `node.updated`；挑战、授权链接和 CLI 输出不得进入数据库、事件或日志。

### 节点与 Agent 用量快照

重置卡操作仅限当前账户所有者、在线节点及已启用的 Codex Agent；通过对应连接的有界 RPC 执行，不保存卡片或凭据。节点失联、忙碌、不可用及超时分别返回 `CODEX_RESET_OFFLINE`、`CODEX_RESET_BUSY`、`CODEX_RESET_UNAVAILABLE`、`CODEX_RESET_TIMEOUT`。成功取得官方快照时更新现有 Agent 额度字段，发出 `node.agent.updated` 和 `node.updated` 事件；各客户端按需同步。

`GET /api/v1/nodes` 与 `GET /api/v1/workspace` 的 `nodes` 返回相同的可选字段（数值为 JSON number，时间为 RFC3339）。旧客户端及未升级 runner 可以忽略：

- `metrics?: {cpu_percent?, gpu_percent?, gpu_name?, gpu_memory_used_mb?, gpu_memory_total_mb?, disks?, disk_used_bytes?, disk_total_bytes?, storage?, memory_used_bytes?, memory_total_bytes?, scope?: "shared"|"user", sampled_at?}`。使用率 0–100；容量按整数字节（GPU 显存按 MiB）。desktop/server 注册时采样，后续复用 30 秒硬件缓存和原心跳；Linux/Windows 可用 NVIDIA GPU 每 60 秒缓存查询最忙的卡。iOS/Android 与浏览器不返回硬件指标。
- 本人 desktop/server 的 `metrics.disks[] = {id,name,total_bytes,used_bytes,free_bytes}` 按独立本地存储空间去重，含已挂载外接盘。只读挂载和容量信息，返回不透明标识、展示名和容量，已用为总量减可用量。旧 `disk_used_bytes/disk_total_bytes` 仅表示状态目录所在分区，不与数组叠加。
- 本人受信托管节点只上报配额快照 `metrics.storage = {quota_bytes,used_bytes,pai_bytes}`，不返回物理磁盘。其他占用为已用减派派占用，剩余为配额减已用且不小于零。两类存储未测得时省略，离线可保留上次有效值；变化由 `node.updated` 触发节点域增量同步，不进入 `host_revision`。
- `agents[].quota?: {scope?: "shared"|"user",label?,windows?: [{name,group?,used_percent,resets_at?}],summary?,updated_at?}`。`group` 为可选模型分组名（去除首尾空白后不超过 128 字节），`name` 为窗口名，如 `7天窗口`；无分组则省略 `group`。旧快照中的 `模型分组 · 窗口名` 自动拆分。百分比表示已使用的额度，0 是有效测量值；到期窗口和未取得有效数据的 Agent 省略。实体电脑和服务器在注册后通过托管 Codex 的 `account/rateLimits/read` 后台读取 5 小时和 7 天窗口（`excludeResetCreditDetails: true`），通常缓存 5 分钟，不读本地转录；Agy 每 5 分钟执行带 5 秒超时的 `agy usage`，按模型分组上报窗口并换算官方剩余比例为已用比例。其他 Agent 暂无已验证余额来源，保持无 `quota` 字段。

### WebSocket

- `GET /ws/node`：Bearer 认证，首消息 `{type:"register",user_id,node_id,name,engines:string[],detected_engines:string[],capabilities:{device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities}}`。桌面、Server 和受信云宿主须另带 `host_protocol:1`，缺失或小于 1 时以 WS 1008 `HOST_PROTOCOL_UPGRADE_REQUIRED` 关闭，不新增或更新 `agent_nodes`；iOS、Android 文件传输不带此字段。user_id 必须与认证一致；响应 registered（user_id,node_id），heartbeat、dispatch（job）、retire_skill；Worker worker_running/worker_result、transfer_signal/transfer_status、terminal_*、desktop_* 详见 [协议结构](../packages/protocol/protocol.go)。注册与心跳的 detected_engines 是本机实时探测的五类外部引擎，`agent_probes:[{engine,found,runnable,reason?}]` 区分安装与执行适配器就绪（Agy/ZCode 须有本机审核过的参数），engines 是已启用且配置的执行能力；不自动写入手动 Agent 表。
- 按需扫描：个人电脑注册声明 `probe_agents_supported: true`；Core 向当前连接发送 `probe_agents_request`，按 32 位小写十六进制 `request_id` 等待 `probe_agents_result`，15 秒超时。成功结果需含 `detected_engines` 和 `agent_probes`（显式空数组表示无结果）；完整探测清单为权威，清洗后按连接代次、归属及消息顺序更新，不改变启用开关或托管节点的只读边界。未匹配/过期的结果不落库，不传本机路径、命令参数或凭据。
- Worker 生命周期：节点启动执行发送 `worker_running`（Worker ID，续跑附命令和决定 ID），15 秒心跳附带 `active_worker_ids`（空数组表示当前无活跃 Worker，省略表示未声明活跃集）；服务端仅更新当前账户、节点及连接代次的运行记录存活时间。任务结束发送 `worker_result`（Worker ID、终态、`log` 精炼摘要及可选 `failure`）。派工拒绝向派派返回 `code`、`reason`、`suggested_action`；失败回执和 `tasks.list` 的设备活动通过 `failure` 提供同一结构。失败报告保留引用，不自动展开。服务端将摘要写入 `log_summary`；空成功摘要收敛为 failed。执行过程、工具调用与 stdout/stderr 留在节点本地，过程帧不落库、不广播。
- 按需实时进展：有 `worker_live_progress_supported` 注册能力且在线的在途 Worker 通过 `worker_progress_read` / `worker_progress_result` 按 RequestID 和 Worker ID 关联，5 秒内读取单次有界快照。成功返回 `live_source=node_live` 与 `live_progress`；离线、未声明能力、超时或节点无记录返回 `live_source=database`、当前状态、`log_summary` 和 `live_note`。终态直接读取数据库，不请求节点；响应前重新校验归属和终态。快照不写数据库、不发 SSE，不触发任务派发、续跑或取消。
- Worker 续跑与取消：物理节点的 `worker_resume` / `worker_cancel` 携带顶层 `command_id`、`decision_id` 和 `worker_id`。当前节点持久接单后返回匹配的 `worker_command_ack`，确认送达并剥离载荷；实际执行由 `worker_running` 或 `worker_question` 确认。断线或服务重启保留未开工续跑。已开工任务在租期内核实存活，禁止自动重跑。重连先通过 `worker_reconcile` 对账本地排队命令（每批最多 256 项），服务端回 `worker_reconcile_result`，逐项返回 `proceed`（可继续）、`canceled`（已取消）或 `drop`（不再执行）；仅补投未 ACK 且未开工的有效续跑及待送达取消命令。
- 节点支持进度消息时上报准备技能、启动和生成结果三个阶段。
- 普通 Worker 从最后的存活证明起有 45 秒重连期。当前节点注册时用活跃集合或待交卷记录证明同一次执行仍在，确认已消失记为 `host_lost`，断线过期记为 `disconnect_expired`。在线时要求连续两次明确缺报且已满 45 秒。主动停止、撤权、上游中止和任务旧代失效立即停工。
- 双方声明 `worker_runtime_v1` 后，Core 校验当前连接、所属任务代次及本次决定编号。终态事务提交后回 `worker_result_ack`，重复或失效交卷只确认。事务提交后记录 `worker_terminal`，用 `worker_id`、`attempt`、`epoch` 关联白名单诊断，不写任务内容和原始输出。
- `register` 和 `heartbeat` 可携带 `metrics` 与 `agent_quotas: { [engine]: quota | null }`（按已广播 engine 对应已启用的登记 Agent）；null 表示此次探测无有效额度并清除旧快照。15 秒保活不变，每隔一次心跳携带硬件快照，额度仅缓存刷新时上报。快照绑定账户、节点及当前连接代次并持久化；普通保活不覆盖已有数据。
- `GET /ws/terminal/{nodeId}` 和 `GET /ws/desktop/{nodeId}`：Bearer 或 query ticket（短效一次性、节点和类别绑定）。终端 JSON terminal_input/terminal_resize/terminal_close，回 terminal_output/terminal_close；data base64、rows/cols。桌面二进制 RFB/VNC，关闭连接回收会话。只允许登录用户持有、在线且声明能力的节点，最多每节点四个活动会话。

## 工作台事件广播与通知流（四端共用）

独立 Go 进程 `skiff-notification` 在内网监听 :8080，通过 network-base Gateway 的独立路由 `GET /notifications/stream` 对外服务，健康检查为容器内 `GET /healthz`（Redis 订阅和 PostgreSQL 均就绪才返回 200）。`skiff-server` 持有业务事实；Core 与 PostgreSQL 投影触发器在业务事务中写入精简变更信封，回滚不产生广播；outbox 分发器以 Redis Pub/Sub 频道 `skiff:workspace-events:v1` 发布已提交事件，成功后清空载荷（无增量路由则删行），错误重试。发布成功但确认前崩溃可能重发同一 ID。通知服务每实例一个 Redis 订阅，按精确 user_id 广播到该用户的每个 SSE 连接，慢客户端队列满会断开重同步。Redis 不保存可供客户端回放的历史。增量路由与发布信封共用 `event_outbox` 行，按事务可见性清理已发布的路由，保留未确认事件。

**协议（SSE v1）**

- 首先调用 `GET /api/me` 初始化/确认用户。随后通过 Gateway 发起 `GET /notifications/stream`，`Authorization: Bearer <access_token>`、`Accept: text/event-stream`。复用 OAuth resource `/api/skiff`、scope `skiff.access`；无需票据，不把令牌放 URL。服务端仅从可信 Gateway 上下文解析 subject 并查询 users.id，忽略任何客户端自报 user_id；错误/过期认证 401，订阅未就绪 503。
- `Content-Type: text/event-stream; charset=utf-8`，`Cache-Control: private, no-cache, no-transform`，关闭代理缓冲。先返回 `event: ready`、`data: {"protocol_version":1,"requires_snapshot":true}`，然后按事件 type 发 SSE 帧；每 15 秒发送 `: keepalive\n\n` 注释心跳，无需客户端回复。5 分钟或令牌过期时关闭连接，下一次通过 Gateway 重新认证；网络异常、Redis 中断、慢客户端同样断开。
- 纯 Web 附 `X-Skiff-Browser-Id`（每页面随机会话 ID）与 `X-Skiff-Browser-Name`，通知服务在建连与 15 秒 keepalive 发布内存 presence；断连 3 秒宽限，服务端 45 秒超时清理。浏览器在线即出现在个人节点列表，无 PostgreSQL 记录，禁止删除、挂载及作为文件传输目标。
- 客户端收到 ready、业务事件或切前台时，用最近一次权威快照的 `cursor` 请求增量；无游标或 `resync_required:true` 时执行一次 `GET /api/v1/workspace`。连接恢复时额外补同步节点、活跃流和活跃传输。合并短时间内多个事件，读取期间的新事件再触发一次同步。ID 是唯一十进制字符串（持久化事件使用 DB 序列，临时事件使用内存时间序列；可去重，不承诺严格提交顺序），`Last-Event-ID` 不做回放，不凭 ID 跳过较小的未见过事件。页面/应用回前台也同步。EOF、心跳超时（建议 40s）或 503 时指数退避（250ms 到 15s，带抖动），401 单飞续签并重试，仅刷新凭据明确失效时退出，退出登录取消订阅。
- Web/PWA、Electron 使用 streaming fetch（带 Bearer，增量解析 SSE）；Electron 内建代理与 Vite 均转发 /notifications。原生 iOS 使用 URLSession 长响应/bytes，Android 使用 OkHttp streaming ResponseBody/SSE；都在后台读取逐行、主线程合并状态；取消订阅时关闭任务/Call。断线期间仍使用现有 REST，设备 WS 分别承载任务指令和 P2P 信令。无后端预览不建立连接。

**局部同步契约**

- `GET /api/v1/workspace/delta?since=<cursor>&domains=nodes&session_ids=<id1,id2>`：`since` 为上次响应的不透明游标，后两项可选。按本账号提交变化自动选取资源域；`domains=nodes` 用于浏览器临时在线态、前台和重连补对齐；`session_ids` 可强制刷新指定会话。
- 成功返回 `{cursor,resync_required:false,...}`（资源字段与全量接口相同）。未出现的资源字段保持不变，出现的列表权威替换；`sessions` 若带 `session_ids`，仅删除/替换该 ID 集合并合并返回会话（会话删除返回 ID，无对应行）；未带 `session_ids` 则替换整个会话列表。每个修改的会话包含 `chat_engine`（会话最近写入的引擎快照）、`active_turn_id`、权威消息与附件，无需获取其他会话历史；外部原生 `external_session_id` 仅服务端内部持有。
- 游标有效期 15 分钟，最多补齐 512 条持久变更；游标缺失、过期、跨账号、代际不匹配或跨度超限返回 HTTP 200 `{"resync_required":true}`。游标加密认证并绑定账号和数据库代际，记录 PostgreSQL 事务可见性，而非 outbox ID 水位，确保先分配 ID 后提交的事务不会漏同步。历史索引按可见性检查点修剪，避免删除晚提交事务的对账证据。

**对话实时分片契约**

- 支持实时回复的客户端在 SSE 请求加入 `X-Skiff-Notification-Features: chat-stream-v1`；旧连接仍只接收持久业务失效通知及原有临时事件。
- 支持流式响应的外部 CLI 的真实助手文本分片统一经内部 NDJSON 接口送入业务服务；脱敏投影保留可能跨分片的凭据/路径前缀，替换式原生消息使用 snapshot，忽略工具和思考诊断；引擎未提供中间文本时只提交权威结果。首字立即唤醒发布器，其余分片在业务服务中约 60 ms 合批直接发布 Redis，不进入 outbox 或增量索引（数据库约束拒绝 `chat.stream.*` 写入 outbox）；不等待网络或慢客户端完成。广播仅面向同一 `user_id` 的订阅者；外部 Webhook 对话在终态脱敏后才展示权威回复。
- `chat.stream.start` / `chat.stream.delta` / `chat.stream.snapshot` / `chat.stream.end` 的 `resource_type=session`、`resource_id=session_id`，payload 包含 `session_id`、`bot_id`、`turn_id`、`turn_revision`、单调 `seq`。`start` 序号 0；`delta` 含 `delta` 文本；`snapshot` 含 `text` 完整前缀；`end` 含 `status`（`completed` / `failed` / `canceled`）及落库助手消息 ID（如有）。终态由权威会话和落库消息接管；停止或打断时仅清除 canceled 轮次的临时前缀，由实际存在的 interrupted 助手消息接管。
- `GET /api/v1/workspace/streams` 返回 `{streams:[{session_id,bot_id,turn_id,turn_revision,seq,text,started_at,waiting_ms?,thinking_ms?}]}`，只包含当前账号活跃且未被删除/重置的 turn，供 SSE 建连或序号缺口恢复前缀；客户端按 turn 与序号合并，不在本地消息历史重复保存临时气泡。会话的 `active_turn_id` 对齐活跃 turn，结束后及时释放临时状态。

- 先比较同话题的 `turn_revision`，仅在相同 `turn_id` 内比较 `seq`。流式载荷和恢复快照带服务端 `started_at`，首字前 `waiting_ms` 为已等毫秒数，首字后 `thinking_ms` 固定。此值衡量公开首字等待，不返回内部推理。
- 工作台直发的设备回执只合并同轮、同话题、同派派、同任务代次与同父卡的分工。各自原卡独立更新，最后一份结果到齐时认领一次续答。对话中断后，下一轮可参考未完成的上文，独立于已确认问答、记忆材料和设备授权。

<a id="成员个人记忆保存轻提示"></a>

### 派派个人记忆保存轻提示

记忆提交后，信息页随派派资料刷新最后更新时间。原会话的 `message.created` 只带净变更计数，失败、零净变更和后台整理不生成提示。

事件范例（空行结束帧）：

```text
id: 123
event: node.registered
data: {"event_id":"123","type":"node.registered","user_id":"0123456789abcdef0123456789abcdef","resource_type":"node","resource_id":"desktop-1","occurred_at":"2026-12-06T04:00:00+08:00","payload":{"operation":"insert","device_type":"desktop","online":false,"last_seen":"2026-12-06T04:00:00+08:00","created_at":"2026-12-06T04:00:00+08:00"}}

```

| 事件 type | resource_type | 触发与 payload 摘要 |
| --- | --- | --- |
| node.registered / node.updated / node.deleted | node | 新注册、名称/别名/状态/心跳/能力变更、硬删除；operation、device_type、online、last_seen、created_at、alias |
| node.agent.updated | node_agent | Agent 增改删、登录或就绪变化；node_id、engine、auth_status、ready |
| notice.ready / notice.closed | session | 展示或关闭本地提醒，以 payload.notice_id 幂等；ready 另含 bot_id、session_id、title、body、needs_you |
| task.updated | task | 任务增改删、关联动态变化，不新增离线推送 |
| bot.created / bot.updated / bot.deleted | bot | 增改删、头像、技能挂载或记忆更新时间变更 |
| profile.updated | profile | 本人资料、头像更新/清空；operation；补同步 profile |
| session.updated | session | 增改删、消息摘要、未读/已读/进行中/需要你；bot_id、status、unread_count、needs_you |
| collaboration.updated | collaboration | 协作状态或进度更新，载荷为 `operation`、来源 `session_id` 与 `expect_reply`。 |
| message.created | message | 消息新增、状态/卡片修改或删除；operation、session_id、role。记忆系统消息另含 created_at、[memory_update 净计数](../docs/okf/services/工作台事件广播与通知服务.md#派派记忆保存轻提示)；整理系统消息另含 created_at、context_compaction 本次计数（均不广播正文） |
| attachment.updated | attachment | 上传、绑定、草稿/排队消息删除或级联清理；operation、session_id；补同步受影响会话 |
| question.updated | session | 决策消息事件携带 `task_id,activity_id,status`，按原卡刷新 |
| transfer.updated / transfer.signal | transfer | 内存会话创建、状态、字节进度和信令可读；source_node_id、target_node_id、file_name、status、file_size、bytes_transferred |
| worker.updated / item.updated / skill.updated / connector.updated | worker / item / skill / connector | 工作台其他持久变更 |

除 `notice.ready` 携带脱敏提醒外，持久化变更 payload 含 operation（insert/update/delete），不包含凭据、消息正文、文件系统路径或完整业务对象。多个行同事务变更可能产生多个事件；客户端合并失效通知并读取局部权威快照。对话临时分片是单独的显式启用事件，不属于持久化变更。

## 本机验证

仅在[预检](../tests/shared/environment.md#预检与补齐)确认独立栈、测试账号和写入授权后设 `PAICO_E2E_ISOLATED=1`；开户、模型费用和部署另需授权。

公测定向验收使用 [开发环境清单](../tests/environments/dev.md)，通过真实网关 REST/SSE 验证记忆、任务、原生项目归属、确认卡、停止生成和重连补偿；仅使用隔离测试账号及专用执行设备。

```sh
go test -race ./...
./deploy/local/up.sh
curl -fsS http://127.0.0.1:28130/__gateway/readyz
python3 tests/run.py e2e/workspace/verify.py
python3 tests/run.py api/quota/verify_quota_registration.py # 隔离测试用户的管理员开户及空间配额
python3 tests/run.py api/chat/verify_sessions.py
python3 tests/run.py api/devices/verify_nodes.py
python3 tests/run.py api/notifications/verify_notifications.py
# 启动 remote-mode Vite preview（默认验收端口 5194）后：
python3 tests/run.py ui/notifications/verify_notifications_browser.py
```

`python3 tests/run.py e2e/workspace/verify_all.py` 将 API 验收脚本在同一进程执行，共享本机管理员会话；启动 preview 与 remote Web 服务后可加 `--browser` 检查所有浏览器流程。对话回归仅在配置测试 CLI 的隔离栈执行；通过 `SKIFF_PORT`、`SKIFF_MAIL_PORT`、`SKIFF_BACKEND_SUBNET`、`SKIFF_GATEWAY_IP` 和验收脚本的 `SKIFF_COMPOSE_PROJECT` 区分并行测试栈。新库由唯一基线 `server/migrations/001_initial.sql` 初始化，启动迁移以校验和确认已应用基线；见[基线校验](../deploy/dev/README.md#单基线数据库)。

附件回归使用 `go test ./server -run Attachment`。

`devices.list`（`online_only?`） 仅返回当前账户执行节点精简字段。就绪实体设备列出 `model_catalog[].{engine,provider,model,thinking_levels}` 与可用的 `default_worker_model`，单次覆盖不改默认。未绑定来源的兼容事项 `needs-you`/`blocked` 在派派会话生成决策消息，处理后重算需要你。


## 离线消息推送

`notification_intents` 是 App 和本地提醒的共同依据。只有新建可操作待决卡、主人可见且已提交的非空派派消息进入判定。按账号、会话和逻辑轮去重，卡优先，实时阻塞审批不等轮次结束。Redis 唤醒与数据库补扫共用行锁认领，发送前核实版本、有效期和会话。移动推送与桌面 SSE 分开记账，按 `notice_id` 幂等，TTL 3600 秒。标题沿用安全派派名，消息使用[脱敏摘要](../docs/okf/services/工作台事件广播与通知服务.md#离线消息推送)，待决卡保留本地化提示，点击进入 `skiff://bot/{bot}/session/{session}`。无推送服务时保留 SSE。

SSE 请求头 `X-Skiff-View: installation:scene:generation` 使用三个 32 位小写十六进制标识；`X-Skiff-Notification-Features` 可声明 `notice-v1` 以补收最近 30 秒的有效提醒。仅有效连接可续约。手机前台未锁屏，或 Web / 桌面窗口聚焦可见且最近 60 秒有交互，正在看同一会话才静默。静默的卡创建满两分钟仍待决时只补推手机一次。详见[四端契约](../docs/okf/services/工作台事件广播与通知服务.md#离线消息推送)。

环境：`PUSH_SERVICE_URL`（可空），`PUSH_APP_ID`（默认 skiff），鉴权优先 `PUSH_K8S_TOKEN_FILE`（SDK 热读轮换文件）、其次 `PUSH_APP_KEY`、再其次 `PUSH_SERVICE_TOKEN`。Compose 使用应用作用域固定的服务 Bearer Token。

设备端契约：持现有派派协作 OAuth2 Bearer（资源 `<origin>/api/skiff`，`skiff.access`），同源调用 `POST /push/v1/devices/register`、`POST /push/v1/devices/{deviceId}/heartbeat?app_id=skiff`、`DELETE /push/v1/devices/{deviceId}?app_id=skiff`。注册携带 `app_id=skiff`、稳定设备 ID、platform/vendor/channel、push_token（`web_local` 可空）、sandbox、app_version、locale；身份由可信网关注入的 Identity subject 决定，客户端不传用户 ID。管理员使用运维台 Identity account Bearer 经 Core 的管理员代理访问 `/push/v1/admin/*`；写入需要 `admin:write`。四端已提供客户端 SDK 接入、退出注销及通知深链；设备心跳不再作为业务提醒的静默条件；真机送达需对应签名、厂商 SDK 和平台凭据。推送库独立于业务库基线。
