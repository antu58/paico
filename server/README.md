# 派派协作（PaiCo）Go 服务：个人工作台 REST / WebSocket 契约

## 认证与部署

Gateway 统一对接 network-base OIDC 邮箱验证码登录。Identity 设置 `IDENTITY_AUTO_REGISTRATION_ENABLED=false`，管理员通过运维台「用户管理」或 `python3 deploy/local/register_user.py <email> [--name "..."]` 预开通邮箱；已开通用户收码登录，未知邮箱的验证码请求仅通用受理且不投递。开户脚本使用本机 Mailpit 和引导管理员，不输出令牌或验证码。请求持 `Authorization: Bearer <access_token>`（scope `skiff.access`）；Gateway 向 Go 透传真正的用户身份。首次访问 `GET /api/me` 返回 `{"subject":"usr_…","user_id":"32位十六进制ID","cloud_storage":{"bot_used_bytes":…,"worker_used_bytes":…,"used_bytes":…,"free_bytes":…,"quota_bytes":…}}`，事务内初始化默认派派、云电脑、系统技能与设备加入订阅（推荐技能不自动复制到个人库）。建档按首次认证请求的 `Accept-Language` 选择名称、简介与自我认知：中文为「艾拉 / 云电脑 / 默认」，其他语言为「Ella / Cloud Computer / Default」，无有效语言头时采用部署默认语言。新账号同时收到一条艾拉的未读欢迎会话：按 `X-Skiff-Client`（desktop、ios、android、web，缺省或无效按 web）提示其他设备如何配合，并邀请主人选择是否引导。客户端来源仅用于文案。再次登录不重写资料，已关闭或删除的欢迎会话也不会重建。每位用户独立。HTTP 200/201/202 为 JSON，204 无正文；错误返回 `code`、本地化 `message` 和兼容 `error`，没有业务码时使用 `HTTP_<状态码>`。401 未登录、403 无权限、404 不存在、409 冲突、413 云空间不足、400 参数无效、503 模型或服务不可用。

除 `/api/me`、内部工具与 WebSocket 外，以下 REST 路径统一前缀 **`/api/v1`**。资源 ID 为服务端生成 32 位十六进制，设备 ID 为设备声明的 1–64 位字母数字、下划线或横线，云节点固定 `cloud`。列表默认 JSON 数组，明确标明 `{items:[…]}` 的例外。PATCH 只更新提供字段；可空关联用 JSON null。完整操作列表可执行 `go run ./server contract` 获取 Gateway 合同。

## 宿主协议 v1

隔离新库以唯一 `migrations/001_initial.sql` 初始化。设置 `SKIFF_HOST_V1=1` 后新账号只初始化内置资源，不预建云电脑、派派或上传目标。未启用时保留上面的旧开户流程；下文旧云模型和 Core 个人记忆写入只适用于未绑定宿主的派派。两条路径不为同一派派双写，不能靠重登、改主或断线切换。

- 本人设备在 `/ws/node` 注册 `host_protocol:1`，接收 `host.sync` 后回 `host.state`。当前连接、票、主本、探测与显式启用状态共同决定可用性。`GET /workspace` 和 `/workspace/delta?since=…&domains=nodes,bots,onboarding` 同组返回 `host_schema_version:1`、节点、派派、引导四态。`GET /nodes?hosts_only=true` 和 `GET /nodes/{nodeId}` 复用含 owned、host_revision、capabilities 的节点投影。
- `POST /bots/first` 只传 name、host_node_id。预留成功后一个事务写入首派、欢迎会话、消息和原意图收据。初建 201；同意图 200、replayed 为真；异意图 409 FIRST_PAI_EXISTS，按 first_bot_id 回读。后续 `POST /bots` 指定宿主。派派 chat 覆盖或 null 需带 `X-Pai-Host-Epoch` 和 `X-Pai-Host-Revision`，过期 409 HOST_CHANGED，不允许 PATCH 改主。
- `POST /bots/{id}/chat` 先验原收据，后做 3 秒接手预检；离线 409 PAI_HOST_OFFLINE，超时 504 HOST_TIMEOUT，均为 accepted:false。事务提交才接收，回 202 后才执行。丢 ACK 以原 client_message_id 和相同正文重查；掉线后已提交的排队项转失败，不跨代开工。仅用户显式调用 `POST /sessions/{id}/retry` 重试可重试项。工具按 Core 发放的本轮 grant 复核；创建派派的原卡含目标节点。
- `GET /bots/{id}/memory` 可带 entry_id，仅在线本人请求、5 秒超时，回包复核归属与权限，private, no-store。写入返回 405；停用最后一个 Agent 不删除历史，在线仍可读记忆。SSE `bot.memory.changed` 仅带空对象，撤下旧页后按需重读；node 与 bot 事件合并刷新三域。个人记忆与夜间游标只在[宿主](../node-runner/README.md#独立运行)。

## Core 接单与恢复

迁移后用独立 PostgreSQL 连接获取会话锁 `4075141`，与平台配置更新的事务锁 `4075140` 分离。切换版本先停止在用 Core，避免两个实例同时接单。等待上限由 `CORE_LOCK_WAIT` 控制，默认 30 秒。持锁后才恢复运行状态、启动消费者并接单。每秒检查锁，连接失效或失锁时停止接单并关闭服务。HTTP 开始监听后并发校验项目记忆投影，失败账号稍后重试。设备成功后异步合并派派偏好，写前核对最新完成记录。

排查异步失败时，在 Core、Runtime、云电脑和通知服务的标准日志中按 `event`、`class` 和关联 ID 定位，再核对 `attempt`、`elapsed_ms`。区分存储繁忙、超额、服务不可用、模型超时、空答复及会话失效；不记录正文、凭据、租约值或物理路径。

前台队列按账号轮转，每账号最多占用一个后台领取槽位，同一会话保持顺序。轮次每 20 秒续期，90 秒未续期后由回收器核对轮次和回复记录。模型生成完成后按固定消息 ID 查重并至多尝试四次写库，不自动重跑模型。可安全重试的卡片轮次间隔 2、4 秒重试；已有写入尝试或引擎不可用时保留原卡与失败摘要，不自动重派。

## 工作台快照

设备连接、回调凭据和按账号的文件写入分别加锁。附件远端分块传输期间释放数据库事务。个人记忆写入在事务前核算一次目录用量，按文件增量校验并上报。Resource 暂不可用时，工作台与设备读取可复用最近用量，新增写入仍须通过额度检查。

`GET /api/v1/workspace` 返回当前用户的完整工作台快照，含 `cursor`、`bots`、`projects`、`groups`、`skills`、`nodes`、`tasks`、`workers`、`sessions`、`notifications`、`schedules` 与 `schedule_limits`。各资源列表为数组。`Bot` 附带 `connectors` 和 `skill_ids:string[]`，记忆正文按需读取 `GET /api/v1/bots/{id}/memory`。任务由顶层 `tasks` 按 `project_id` 关联，项目的 `active_tasks` 只投影活跃设备执行；Skill 附带最新版本 `content`；Session 附带 `messages`（按时间排序）、`draft_attachments`；Connector 附带 `bindings`（含有效状态）、`configured` 与 `status`，不返回凭据。节点结构与 GET /nodes 一致。首次加载、账号切换或游标失效时使用全量接口；平时按下文增量同步。单资源 CRUD 与消息历史接口保持独立。

Identity 发布的 `user.deleted` 由 [Core 账号生命周期消费者](../docs/okf/services/业务事实投递.md#账号注销) 按签发方和主体匹配。停用后拒绝新连接、外部入站和执行；共享宿主通过 `GET /internal/cloud-node/users` 的 `ETag` 感知清单变化，无变化时返回 304。

<a id="跨成员--跨会话全局搜索"></a>

## 跨派派 / 跨会话全局搜索

`GET /api/v1/search`（`searchWorkspace`，OAuth2 `skiff.access`）仅查询可信账户内未删除的资源，包括已关闭和超过 24 小时的历史连接器会话。参数：

- `q`：必填，去首尾空白后 1–200 Unicode 码点，空白分词 AND，英文大小写不敏感；`%`、`_`、`\` 为字面字符。
- `scope`：`all`（默认）/ `messages` / `sessions` / `projects`（含项目组）；`bot_id` 限定派派，项目含直接与组关联。
- `connector_kind`：`manual` / `feishu` / `wechat` / `webhook`，仅过滤消息和会话，`manual` 返回 `connector_kind:null`。
- `limit`：每个启用分组 1–50 条，默认 20；非法参数返回 400。无需筛选时省略可选参数。

200 响应为 `{query,terms,scope,messages:[],sessions:[],projects:[],counts:{messages,sessions,projects},has_more:{messages,sessions,projects}}`。`counts` 为满足条件的脱敏后总数，`has_more` 为总数大于返回条数；未请求分组为空、计数 0、has_more=false。

| 分组 | 条目字段 | 检索与排序 |
| --- | --- | --- |
| messages | `message_id,session_id,session_title,bot_id,bot_name,role,connector_kind,closed_at,snippet,highlights,created_at` | 消息正文；完整短语优先，其次 `created_at DESC,id ASC` |
| sessions | `session_id,title,bot_id,bot_name,connector_kind,closed_at,last_message_preview,last_message_at,highlights` | 会话标题；标题前缀 > 完整短语 > 分词匹配，其次 `last_message_at DESC,id ASC` |
| projects | `kind,id,code,name,description,matched_field,snippet,highlights,updated_at`，kind=project/group，matched_field=code/name/description/context_note/task_code；完整任务编号（如 t-001）命中所属项目，摘录为任务编号和标题，包含历史任务 | 精确编号/名称 > 部分编号/名称 > 简介 > 共享档案，其次 `updated_at DESC,id ASC`；词可跨字段，摘录取最高优先级命中字段。普通项目无更新时间列，以 `created_at` 作为 `updated_at`；项目组为真实 `updated_at`。 |

时间为 RFC3339；`closed_at` 与 `connector_kind` 可为 null。摘录与最近消息预览最多 160 Unicode 码点（摘录省略号计入长度）；`highlights` 是相对返回的 `snippet`（会话条目相对 `title`）的 `[{start,end}]`，从 0 开始、左闭右开，以 Unicode 码点计数。重叠区间合并，截断命中保留可见区间；例如 `😀飞书` 中「飞书」为 `{start:1,end:3}`。JS 使用 `Array.from(text)`、Swift 使用 `unicodeScalars`、Kotlin 使用 `offsetByCodePoints` 换算，不能直接用 UTF-16 或字形索引。命中与返回文本沿用凭据脱敏，脱敏占位符不参与检索，系统分割线、内部密钥、原生会话标识、排队数据、思考和附件正文不参与检索。

消息跳转用 `bot_id/session_id/message_id`，读取 `GET /api/v1/bots/{id}/sessions` 和 `GET /api/v1/sessions/{id}/messages`，在消息列表中定位 ID；会话结果用 `bot_id/session_id`；项目按 `kind,id` 打开 `/projects/{id}` 或 `/project-groups/{id}`。Web/Electron 也可对工作台增量接口按 `session_ids` 及 `domains` 主动补同步，读取同一权威投影并核对目标是否存在。搜索摘录不替代原消息或项目档案。

`search.workspace` 为只读动作，参数 `query,scope?,pai_id?,limit?`，默认及每组上限 10；返回同分组结构，项目简介最多 160 码点。仅主人直接手动会话的活动人工输入轮次可用，外部连接器、Webhook、项目受限、转发、定时或后台协作轮次均返回 403。运行时额外脱敏改变高亮目标字符串时清空该项高亮。

<a id="成员个人记忆"></a>

## MCP 领域工具与 Core 回调

模型使用[按轮裁剪的五个入口](../runtime/bot-runtime/README.md#mcp-工具契约)。下文 `域.动作` 是已注册的公开动作键。`find_actions` 在本地按本轮授权发现内置动作，同时按需检索 Core 的远程 MCP 缓存；其余入口都经 `/internal/tools/use_action` 传 `{action,input}`。Core 用[共用合同](../runtime/bot-runtime/actions/catalog.json)拒绝未知键、字段、类型和无效组合，解析账号内名称，再进入原有业务处理器。下表使用兼容回调字段，模型侧用 `activity`、`device`、`pai` 等公开词汇。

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

个人记忆的权威来源是 `memory_revisions`。新增每条最多 4,000 个 Unicode 码点且不超过 16 KiB，超限旧文按 ID 和版本原地修订时不可继续扩大。Core 先选主人置顶条目，再按最新修订时间生成 24 KiB 的 `MEMORY.md`；超过 400 码点的条目展示首行摘要与 ID。热页外的条目仍可全文检索。设备偏好只认平台标记，同名前缀的普通事实可正常撤回。整页替换先核对磁盘哈希及数据库投影的内容和顺序。项目名称、说明、共享笔记和关系说明校验已知凭据、受管路径和账号来源标签，普通主人原话可直接保存。记忆、项目查询、协作和整理在投给模型前复核来源标签。

| Core 记忆接口 | 契约 |
| --- | --- |
| `read_memory_index` | 默认返回有效条目摘要与当前工作台派派的聚焦项目；`query` 搜索全部有效条目，按 `next_offset` 每页最多 20 条；`id` 读取单条全文。 |
| `save_memory` | `remember` 用 `note` 新增，`update` 用 `entry_id,expected_revision,note` 原地更正，`forget` 按 ID 或唯一完整文本撤回。返回 `status,id?,rev?,save_id`，重放不重复写入，版本冲突返回 409 和当前修订号。 |
| `remember_fact`、`forget_fact` | 后台按 `fact` 补漏、去重或退役；提供 `replacement` 时更正或合并。 |
| `update_session_title` | 仅在本次整理的来源会话范围内开放；`session_id,title`，标题 1–60 字。 |

主人工作台、主人内部协作和有效定时轮次可读写；设备回执仅限成功结果追加。外部默认无私人记忆，替我判断和一般审批的 `read_only` 仅能读取，只有经校验的本人独占入口可按本人请求长期写入。后台整理校验租约、首页摘要和版本，不能改写主人锁定条目；每轮退役上限为 `max(1, floor(启动时热页条数/4))`。

按需保存不依赖后台整理开关。Core 在用户锁和短写租约内核对配额、来源与版本，同步登记幂等结果，原子替换热页；事务失败恢复原文件。拒写凭据、受管路径及伪造平台标记。更正和撤回登记旧值指纹，只有更新的主人明确原话可重新记入；审计与备份保留。

工作台全量、增量及派派列表、详情不返回记忆正文、`memory_change` 或 `last_memory_upkeep_at`。本人按需读取 `GET /api/v1/bots/{id}/memory`（`Cache-Control: private, no-store`），其中 `memory_change` 返回最近一次对话保存或自动整理的变更时间与来源（`{at,source:"chat"|"upkeep"}`），无记录为 null。设备偏好和项目位置分别标记 `change_refs.source=device|project`，不计入个人变更。每轮整理结束只记派派标识摘要、触发原因、耗时、实际提交的增改撤和改名数、结果与原因码。

`bot_memory_events` 每派派保留最近 100 条。`memory_seen_seq` 初始为空，0 是有效版本。首次、换引擎或模型、上下文丢失和版本缺口发送最新热页。同版不发正文，有变更时合并到最新可见行；遗忘不强制更换会话代次。运行时确认的水位随成功回复同事务提交。详见[运行时](../runtime/bot-runtime/README.md#个人记忆)。

主人通过 `GET /api/v1/me/memory-upkeep` 查询有效设置，通过 `PATCH` 提交 `{"enabled":false}` 或 `{"enabled":true}`。响应保留 `enabled`、`interval_minutes`（巡检周期，分钟）和 `active_bots_eligible`（开启整理时未删除、未进入删除流程的派派数），并返回 `schedule_mode:"nightly"`、`nightly_hour`、`timezone`。

| 配置 | 默认值 | 含义 |
| --- | --- | --- |
| `MEMORY_UPKEEP_ENABLED` | true | 全局后台整理开关。 |
| `PAICO_DEFAULT_LOCALE` | zh-CN | 部署默认 BCP-47 语言；中文用简体，其他语言用英文。Core 与通知服务保持一致。 |
| `PAICO_DEFAULT_TIMEZONE` | Asia/Shanghai | 部署默认 IANA 时区。美区示例：`en-US` 和 `America/Los_Angeles`。两项独立设置，非法值阻止启动。 |
| `MEMORY_UPKEEP_TIMEZONE` | Asia/Shanghai | 兼容旧配置，仅在未提供新时区变量时作为默认时区。 |
| `MEMORY_UPKEEP_HOUR` | 3 | 当地时间复盘小时（0–23）。 |
| `MEMORY_UPKEEP_CHECK_INTERVAL` | 15m | 后台巡检周期；未设置时读取 `MEMORY_UPKEEP_INTERVAL` 的显式值。 |
| `MEMORY_UPKEEP_COOLDOWN` | 6h | 模型失败退避与容量压力提前整理的冷却期。 |
| `MEMORY_UPKEEP_PRESSURE_RATIO` | 0.85 | 个人区条数或字节压力阈值。 |

定期复盘以最近一次已到达的每日指定小时为窗口起点。派派最近复盘早于窗口（或从未复盘）且存在未消费的可信主人对话或最近 30 天的结项、取消摘要时，空闲巡检自动认领并补跑；个人区达到压力阈值且冷却期结束也可提前整理。同一压力指纹没有新资料时不重复整理。任一前台活动轮次或按需记忆保存占用该派派时延后检查。任务事件按代次取最多 16 条、4 KiB 摘要，成功时推进独立游标，不写日志文件。对话只采样可靠主人直发的已发送消息及对应回复，热页与摘录合计目标为 48 KiB，受管区较大时仍保留对话证据空间，按时间从最早未处理的消息开始，时间戳相同的消息同组处理，仅推进实际纳入的游标。后台回复不进入会话；复盘成功推进 `last_memory_upkeep_at` 与 `last_memory_upkeep_message_at`，调用失败后退避。定期复盘使用该派派的对话模型，未指定时使用平台推荐。后台整理可顺手优化关联会话的泛化标题；`PATCH /api/v1/sessions/{id}`（兼容 `/state`）手动改名在事务内设置 `title_customized=true`，后台工具仅能修改认领时列出的当前账户和派派的未删除会话，并在写入时再次确认未手动改名与租约有效。自动改名不改变标记，经现有 session.updated/SSE 增量同步。旧基线无法追溯是否手动改名，升级保护已有使用或编辑历史的标题，仅原始空壳和升级后未手动改名的会话参与优化。定期复盘不新增会话消息；按需保存的状态见下文 [SSE 事件契约](#派派个人记忆保存轻提示)。

Core 使用 `BOT_RUNTIME_URL`（默认 `http://skiff-bot-runtime:8090`）与 `BOT_RUNTIME_SECRET` 调用独立的派派运行时。每轮按已锁定的模型账号和受众执行。

## 云端模型与受控登录

开源和商业部署共用[服务提供商目录](../docs/okf/services/云端模型与受控登录.md)。管理员通过 `/operations/#skiff-cloud-agents-panel` 管理 OAuth、API Key、连接测试、额度和系统默认值。未授权访问运维台返回 404。API 前缀 `/api/v1`，管理员写操作要求 `admin:write`。

| 接口 | 契约 |
| --- | --- |
| `/admin/cloud-providers` | 管理账号、授权、目录与连接测试。凭据只写不返，授权会话只在管理端可查。 |
| `PATCH /admin/cloud-providers/defaults` | 分别保存系统 `chat`、`exec`，每项含 `account_id,model`。有可选档位时必传目录内的 `thinking`（含允许的 `off`）；不可调时省略。目录核验失败不写入，成功 204。 |
| `GET /cloud/agents`、`GET /chat-resources` | 保留 `chat`、`exec` 和继承标志。另返回安全来源、`default_exec`、`catalog_revision` 与[生效摘要](../docs/okf/services/云端模型与受控登录.md#生效摘要与缓存)。带 `bot_id` 只读本人派派的对话目标；带 `account_id` 读取模型、档位及省略档位时的对话和执行解析。 |
| `GET /cloud/agents?view=execution` | 本人就绪来源 `{all_disabled,agents:[{id,kind,display_name,enabled,is_default,model,thinking,status}]}`；选模用原 `?account_id=…` 目录。 |
| `PATCH /cloud/preferences` | `agent:{account_id,…}` 只提交一个[启停、默认或模型动作](../docs/okf/services/云端模型与受控登录.md#云电脑智能体)，成功 204。旧 `exec:{account_id,model,thinking?}` 选择已启用来源，`exec:null` 恢复继承但不改变开关。忽略旧 `chat`。 |
| `PATCH /bots/{id}` | 仅覆盖该派派的 `chat:{account_id,model,thinking?}`；`chat:null` 跟随平台推荐。 |

前台、定时、协作与回执均优先使用单派派选择，否则使用平台推荐。会话只记录实际模型与绑定。云电脑仅用个人启用的指定或默认来源；显式全关阻断新云任务，不影响在途任务或物理节点。管理员禁用、删除或换绑清除受影响的选择并取消对应云任务。无可用目标时明确报错。

`users.cloud_preferences` 中的 `shared` 只读取个人执行偏好及绑定，忽略历史对话偏好。独立的不可登录主体保存系统默认、Google 绑定和 `cloud_model_accounts` 密文；不自动引入存量个人凭据。离线提升指定账号须先检查授权和备份，按[存量授权说明](../docs/okf/services/云端模型与受控登录.md#会话与平台设置)试跑并核对绑定。工作区、原生会话、记忆和 Token 统计按实际用户归属。Google 使用[专用授权卷](../runtime/bot-runtime/README.md#用户登录目录与安装)。

同步执行时，登录失效、缺少二进制、模型不可用和额度不足分别返回 HTTP 409 `CLI_AUTH_REQUIRED`、`CLI_NOT_FOUND`、`CLI_MODEL_UNAVAILABLE`、`CLI_QUOTA_EXHAUSTED`。已异步入库的消息通过权威投影显示失败原因，不自动重试。

Agy 探测目录以家族 ID、干净显示名与独立思考档位呈现。Core 在当前对应探测目录存在且支持后缀档位时，将存量和提交的 `gemini-4-neon-high` 规范为 `gemini-4-neon` + `high`（显式指定的其他合法档位保持不变）；配置展示、后台目标解析和设备路由均使用规范化值，已有数据无需迁移。精确匹配仍上报原始 ID 的节点按原目录处理；非法模型/档位及权限校验保持独立。

保存时按就绪账号的目录验证模型和思考档位。缺少有效选择返回 `CLOUD_AGENT_SETUP_REQUIRED`。同一有效账号和绑定下，Agy 或已核验同协议、窗口足够的单一接收方 Pi 换模型沿用原生档，刷新完整记忆页。更换账号、绑定或切换无法确认兼容的路由时换代；丢档或换模型预检超预算时在原会话重建。冷交接仅含同受众最多 200 条、96 KiB 的脱敏历史，可含附件名与类型及已完成的设备、协作短结论，成功后消费交接。沿用 `session.updated`，不插入系统分割线。

## 定时任务

用户改语言只切换内置技能的打包版本，保留挂载关系、个人副本和既有会话内容。推送服务与通知服务配套部署；无个人语言时，通知服务通过 `template_vars` 传入固定双语标题和正文，推送服务按设备挑选后才调用供应商，不下发备选文案。

新建任务按显式 `timezone`、最近同步的设备系统时区、部署默认依次选用时区。已保存任务保留原时区。夜间整理按最近同步的时区或部署默认计算。

`scheduled_tasks` 是 `items` 的一对一扩展。创建时分配永久任务号，同派派可绑定当前会话，否则为执行派派新建专用会话。触发只推进时间并新增一张免回调请求卡，按规则、修订和 UTC 发生时间去重；手动触发使用独立请求 ID。统一领取器在绑定会话执行，按卡重试，结果写回运行摘要。定时根卡或直接派生的设备回执在本轮结项时，只向原会话写入一次完整结论。未结项的运行摘要、内部协作和空结论保持静默；原卡提问和主人可见消息沿用通知意图。

保留一次性、Cron 和间隔规则。重叠触发记为 `skipped_overlap`，连续失败三次、单次失败或登录失效自动暂停。结项停止未来触发，重开不自动启用。结束任务不隐式杀掉设备进程。

设备与执行事实保留 `domain_event_outbox` 和 Inbox 去重契约，不再驱动模型。工作台的 `event_outbox`、增量游标和通知意图独立运行。

## 云端空间配额

`SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES` 只在 `skiff-server` 首次初始化 `platform_settings.default_cloud_storage_quota_bytes` 时生效，未设置为 5 GiB（5368709120 字节），范围 64 MiB 至 10 TiB。重启或修改环境变量不会覆盖已保存值。管理员在 `/operations/#skiff-cloud-storage-panel` 修改默认容量或单用户覆盖。单用户调容和恢复默认均须严格大于该用户当前已用空间；下调全局默认不删除文件，超额用户可先释放空间。

- `GET /api/v1/admin/cloud-storage?q=...`：按 subject 或用户 ID 查询，返回 `default_quota_bytes`、`users`。每行含自定义、生效、派派、Worker、总计及剩余字节。派派占用含运行文件、会话附件和保留的私有技能版本。设备点对点文件不占云空间。
- `PATCH /api/v1/admin/cloud-storage/default`：`{"default_quota_bytes":5368709120}`。仅通知跟随默认值的用户。
- `PATCH /api/v1/admin/cloud-storage/users/{user_id}`：`{"quota_bytes":10737418240}`，传 `null` 恢复默认。生效值小于等于当前用量时返回 HTTP 400 `QUOTA_BELOW_USED`。成功后与 `cloud_storage.updated` Outbox 事件同事务提交。
- 三个接口均使用 Identity 管理员鉴权。绝对字节上报按用户、来源、修订号去重；同用户写入串行，远程租约超时回收。

服务端在项目/组/派派初始化、人设及记忆写入、Skill 正文创建/更新、附件上传、云对话和 Worker 派发前校验新增字节；记忆替换含保留备份。同用户的 Core、运行时与共享节点写入通过内部租约串行协调，运行时预检持久文件增量并在模型失败或输出超过配额时回退本次新增会话内容。关联记忆先汇总增量预检，在同一用户写租约下更新，事务失败恢复原文件。新增字节不够返回 HTTP 413：`{"error":"…","code":"CLOUD_STORAGE_QUOTA_EXCEEDED","used_bytes":…,"quota_bytes":…}`。删除项目、派派、会话或待发附件后实时重新计量。设备点对点文件传输的会话与有界信令仅保留在进程内存，不占用云空间。

<a id="项目项目组bot"></a>

## 项目、项目组、派派

| 方法/路径（均以 /api/v1 开头） | 请求和响应 |
| --- | --- |
| GET /projects；GET /projects/{id} | `id,user_id,code,name,description,group_id,created_at,context_note,bot_ids[],members[],node_relations[],tasks[],active_tasks[]` |
| POST /projects | `{name,description?,context_note?,group_id?,bot_ids?,member_relations?}`；201 Project，名称必填，不生成派派 |
| PATCH /projects/{id} | `{name?,description?,context_note?,group_id?,bot_ids?,link_bot_ids?,unlink_bot_ids?,member_relations?}`；200 Project |
| DELETE /projects/{id} | 204，从派派的项目聚焦列表移除，保留派派与会话；有活动 Worker 返回 409 ACTIVE_WORKERS_EXIST；有未完成任务（含计划中）返回 409，需先完成或取消。删除项目后已关闭任务解除关联，保留编号和历史 |
| GET /projects/{id}/nodes | 用途备注数组 `[{project_id,node_id,node_name,relation_description}]`；不参与设备路由 |
| PATCH /projects/{id}/nodes/{nodeId} | `{relation_description:"一句话"}`；200 返回备注行，空字符串清空备注，未有关系时 upsert |
| POST/DELETE /projects/{id}/nodes[/nodeId] | 410 PROJECT_NODES_REMOVED；不提供设备绑定/解绑式路由 |
| GET /project-groups；GET /project-groups/{id} | `id,user_id,code,name,description,created_at,updated_at,project_ids[],direct_bot_ids[],bot_ids[],members[],context_note`（聚合去重） |
| POST /project-groups | `{name?,description?,context_note?,project_ids?,bot_ids?,member_relations?}`；201 Group；合并项目时可省略名称，空组名称必填 |
| PATCH /project-groups/{id} | `{name?,description?,context_note?,bot_ids?,link_bot_ids?,unlink_bot_ids?,member_relations?}`；派派关系为直接关联，项目通过 PATCH Project.group_id 移入移出 |
| DELETE /project-groups/{id} | 204；派派记忆标记已删除；子项目恢复独立 |
| GET /bots；GET /bots/{id} | 独立派派：`id,user_id,kind,role_type,name,summary,persona,avatar,avatar_file_id,avatar_filename,deleted_at,project_relations[]`；`kind=secretary` 表示受保护，项目归属按关系读取 |
| POST /bots | `{description}` 生成名称、简介和初始工作方式；也支持 `{name,summary?,persona?,avatar?,role_type?,project_id?}`；201 `Bot` |
| PATCH /bots/{id} | `{name?,summary?,persona?,avatar?}`；200 `Bot` |
| DELETE /bots/{id} | 204；艾拉受保护；存在活动 Worker 返回 409 ACTIVE_WORKERS_EXIST；未完成的任务须先完成或取消，否则 409；清理派派会话及关系，项目保留 |
| GET /bots/{id}/memory | 默认 `{content,content_hash}`；主人按 `?entry_id=…` 读取该派派有效条目的 `entries:[{entry_id,revision,body,owner_locked}]`，未命中或已撤回返回空数组 |
| POST /bots/{id}/memory | `{content}`；追加记忆并返回内容/哈希 |
| PUT /bots/{id}/memory | `{content,content_hash,confirm:true}`；当前哈希匹配后创建备份 |
| GET /bots/{id}/collaborators?query=&role=&scope= | `{resolved_scope,items:[{bot_id,name,summary,kind,project_codes[]}]}` |

编号按账户及前缀原子递增，`P-001`、`PG-001` 分别独立编号；终身不可变、删除不复用。`members[]` 含 `bot_id,name,summary,relation_description,updated_at`（组聚合额外 `direct`，间接关系描述为空）；`member_relations[]` 写入/upsert `{bot_id,relation_description}`，可在关联时提供（1000 字内），`bot_ids` 为兼容的全量关系替换。派派 `project_relations[]` 含 `entity_id,kind,project_id,group_id,code,name,relation_description,updated_at`。`context_note` 自由 Markdown（1 MiB 内），不含密钥密码。`project_bots` 每行只关联项目或项目组之一，项目与设备相互独立。旧建项字段 `bot_templates`,`custom_bots`,`node_ids` 不生成派派或关联设备。用户信任上下文提供工具身份。

| Core 会话工具接口 | 参数与行为 |
| --- | --- |
| `lookup_projects` | `query?` 或 `code?`，项目及组的编号、名称、描述、共享信息、归属组与关联派派（含关系描述） |
| `create_project` | `name`（1..80 字）、`description?`、`context_note?`、`group_code?`、`link_self?`（默认 true）、`relation_description?` |
| `update_project` | `code` 或 `project_id`、`name?`、`description?`、`context_note?`、`relation_description?`（自身已有关系）；直接加入/离开返回 409 PROJECT_RELATION_CONFIRMATION_REQUIRED，由主人在工作台管理关系 |

`POST /api/v1/sessions/{id}/project-relation`：`{task_id,activity_id,proposal_id,choice}`，choice 为 `link_existing`,`create_and_link`,`unlink`,`skip`，仅处理当前用户当前待确认会话提议；成功返回 `{session_id,code,entity_id,text}`，choice=skip/cancel 或 confirm:false 可取消；重复或过期确认 409。目标项目删除时确认自动失效并重算 needs_you，返回 409 PROJECT_RELATION_EXPIRED。消息 `question_card.kind=project-relation`，`relation={proposal_id,action,code?,existing_name?,name?,description?,context_note?,relation_description}`，`fields[0].options` 为允许选项。

内部派派可查本账号全部项目，更新项目说明、建任务和派工不要求成员身份。`is_member` 标记直接关联或项目组继承，决定默认聚焦，不改写个人文件。项目协作卡附编号、名称和描述；共享只读会话限定绑定项目，外部准入限定原任务。事务事件通知所有客户端。

## 项目任务（Task）与动态（Activity）

`items` 是任务权威表，`project_id` 可空。闲聊和即时问答不建任务；派工、跨派派协作、主人决策或明确跟踪目标时创建或复用任务。一个会话可以并行推进多个任务。主人手建任务不发起对话或派工。关联、改挂、解除项目不改变任务编号。

任务按 `done_means` 验收，完成或取消可写 `completion_note`、`cancel_reason`。编辑、改挂和状态命令传入所见的 `expected_version`，版本冲突返回 409 和 `current_version`，客户端刷新后由主人核对。显式重开增加 `epoch`；`GET /tasks?task_code=T-001&after=0` 返回追加式 `task_events`，按 `seq` 续读。

`items.code` 由数据库序列 `task_number` 全局分配，从 T-001 递增，允许跳号，超过三位不截断；删除、取消、重开均不复用或重编号。以下任务路径的 `{id}` 可用任务 ID 或完整编号（大小写不敏感）。查询及工具以 `task_id` 或 `task_code` 定位，两者同时传必须一致，否则 400。编号须符合 `^[Tt]-[0-9]+$`，保留前导零。

| 方法/路径（均以 /api/v1 开头，需 skiff.access） | 请求和响应 |
| --- | --- |
| GET /tasks | 可选 `project_id,bot_id,session_id,task_id,task_code,status`；默认 active（所有未完成），in_progress 仅查 doing、needs-you 和历史 blocked，all 含历史；可单查 planned/todo/doing/needs-you/done/canceled/blocked，返回 `{tasks:[]}` |
| POST /tasks | 主人新建 `{title,project_id?,description?,status?,client_request_id?}`，默认 planned，也可 todo 或 doing；同账号同键重放返回同一任务，改变项目或内容返回 409；201 Task |
| PATCH /tasks/{id} | `{title?,description?,summary?,status?,project_id?,expected_version?}`；传项目 ID 关联或改挂，null 解除，省略不变；200 Task。标题必填时非空，标题、描述、摘要分别最多 120、8000、4000 个 Unicode 码点 |
| POST /tasks/{id}/start | planned 或 todo 置 doing，已 doing 时幂等，其余状态 409；不派工 |
| PATCH /tasks/{id} 结项 | `status=done` 或 `canceled`，可选 `summary`；写入 closed_at，响应 `has_active_workers` 标识尚在执行的设备动态；不停止设备进程 |
| PATCH /tasks/{id} 回答主人任务卡 | `item-decision` 原卡提交 `{task_id,activity_id,expected_version,status,decision}`；done 需非空回答，canceled 撤销。过期或重复提交返回 409；普通结项不代表同意 |
| POST /tasks/{id}/reopen | 可选 `{summary}`；200 权威 Task（含 `has_active_workers`），将已关闭任务置 doing，已 doing 时幂等返回；保留原任务及动态 |

Task 字段：`id,code,project_id,project_code,project_name,bot_id,bot_name,session_id,session_title,title,description,summary,status,done_means,version,epoch,completion_note,cancel_reason,last_activity_at,created_at,updated_at,closed_at,activities[]`。未完成状态为 planned（计划中）、todo、doing、needs-you、blocked；已关闭为 done、canceled。任务按更新时间倒序；默认查询不包含已关闭任务，历史可用 status=all/done/canceled。动态包括 `device_run,collaboration,needs_you` 三类，字段为 `id,activity_id,task_id,decision_kind,approval_id,expires_at,activity_type,status,summary,node_id,node_name,node_alias,target_bot_id,target_bot_name,updated_at,bot_id,session_id`；不适用字段为 null。每个父任务保留全部待决卡和最近 50 条其他动态。未关联项目时项目三字段为 null。取消后仍可用 status=canceled 查询关联动态及显式 worker 取消接口停止设备。

工作台顶层 `tasks[]` 含全部未完成任务，项目只聚合已关联任务。动态在 `tasks[].activities`。项目的 `active_tasks[]`、`GET /projects/{id}/active-tasks` 和 Core `list_project_active_tasks` 只投影活跃 Worker。任务与动态变更通过 `task.updated` 或 `project.updated` 触发 SSE 增量同步。重开保留原 ID 和动态，清空 `closed_at`；结项、取消或重开都不隐式停止或重启设备进程。

| Core 任务接口 | 参数与约束 |
| --- | --- |
| list_project_tasks | `project_code?,project_id?,bot_id?,status?,session_id?,current_session_only?,task_id?,task_code?`；status 同 GET /tasks；`current_session_only:true` 使用当前授权会话，和显式 session_id 不一致返回 400。IM 和 Webhook 不授予此操作；只读项目仅返回绑定项目任务的 id、code 和 status |
| create_project_task | `project_code?,title,description?,summary?,status?`；201 Task，负责派派、会话来自当前 Core 授权；默认 doing，可选 planned 或 todo 排队 |
| update_project_task | `task_id` 或 `task_code`，另可给 `title,description,summary,status,project_code` 或 `unlink_project:true`；仅负责派派，blocked 只读，终态只能由主人通过 reopen 命令重开 |
| ask_project_task | `task_id` 或 `task_code`、`question`、可选 `options` 与 `expected_version`，返回带原卡活动的 Task |
| run_on_node / dispatch_worker | 可带 `task_id` 或 `task_code`；省略时优先沿用可信延续轮绑定的任务，否则新建。只能关联 doing，须先开始 |
| send_to_bot | `task_id` 或 `task_code` 关联本次协作的父任务（同样须先开始）；`target_task_id?` 定向到接单派派的原任务会话，可省略 `to_bot_id`；新单依次使用显式父任务、定向任务，作为父任务必须处于 doing；两者都没有才创建任务；`expect_reply?` 默认为 `true`，单向交办传 `false` |
| forward_to_session / route_to_active_task_session | `target_task_id?` 或原 `target_session_id/target_worker_id`；转达给同派派另一原会话，父任务活跃即可命中，无需活跃 Worker |

IM 和 Webhook 统一使用 [入口信任](../docs/okf/integrations/连接器与飞书机器人.md#入口信任)。旧 `auto_dispatch`、`analyze_only` 以及未知值均为 `require_approval`：一请求一主人会话，原卡批准前不运行派派。`bot_judged` 可读合规记忆、回答或提问；`full_trust` 仅限已验证的本人私聊。批准与本人独占入口可在所绑定的任务、代次和时限内开展工作。向设备挂载 `secret_refs` 另需本派派的有效[密钥授权](../docs/okf/services/密钥库与设备注入.md)；替我判断或未获批准的请求返回 403。原地址与策略版本复验通过才回发公开终态，不把内部消息作为外发正文。

### 消息引用与待答

`POST /bots/{id}/chat` 原请求体可加 `quoted_message_id`，须指定原 `session_id` 和稳定 `client_message_id`，不可搭配 `execute`。只传原消息 ID，不提交引文、任务或选项。示例：`{"session_id":"<sid>","client_message_id":"<key>","quoted_message_id":"<mid>","message":"改用蓝色"}`。

- 消息 `reply_kind: "message" | "question" | null` 由服务端裁定。普通引用走原对话，不结算任何问题；仅显式引用有 `quote: {message_id,role,content}`，预览最多 160 字，原文不可见或原问题已过期、取消时只留 ID。`reply_to_message_id` 仍是模型回合关联，不能作引文。
- `question` 仅在 `card_status` 为空时待答。提交非空正文、默认 queue、不附文件。派派问题按原任务和代次续轮，设备自由文本问题按原问题恢复执行（最多 4096 字节），均不授予权限。仅手建任务 `question_card.kind="item-decision"` 另传顶层 `expected_version=question_card.version`，沿用原文本结项。授权、目录选择、创建派派、移动文件等仍走各自确认入口。
- 200/202 表示已受理，重读会话和任务，`card_status="confirmed"` 的答案用用户消息 `quote.message_id` 定位；旧记录保留原卡结果。同键同体重试返回原 `message_id` 与当前投影，不重复续轮。同键换正文、目标或版本，异键抢答、过期、原文不可用返回 409。断网保留键和原请求，冲突重新同步，不按正文消待答。
- 服务沿用原卡、回执和会话消息，无新增迁移。旧客户端仍可通过原卡接口提交；不返回 `reply_kind` 的旧服务不能接收显式引用。

### 会话决策

三类动态共用 `task_id + activity_id`。主人决策取 `session_messages.id`，派派间协作取 `task_cards.id`，设备执行取 `workers.id`。设备执行中的决策有独立消息 ID，不用 Worker ID 代替。客户端从原消息 `question_card` 取两个标识，执行确认也可从 `execution_route` 取同一对 ID。会话的 `needs_you` 是权威待办汇总，不是授权或卡片标识。

[activity_transitions.go](activity_transitions.go) 在账号锁与业务事务内同步执行、协作、原消息和会话待办；[session_pending.go](session_pending.go) 逐卡登记、锁定与结算。`session_messages` 只锚定时间线。`decisions` 保存原卡、公开执行路线和私有提议，结算一次写入状态与答案。客户端只读公开卡片、路线和结果，不能获取私有参数。同一会话可有多张同类卡。独立决策可创建 `decision_only` 任务，满足条件时随卡关闭；单次执行、协作或决策不能自动关闭已有父任务。

需要确认的派派对话操作由 MCP 桥发起单次审批。内部设备执行、记忆和任务动作免通用审批，仍受 Core 授权校验。中间决策卡不占正式回复槽。已提交的卡片可作为完整答复，正文可空。默认 `prompt` 下，需审批的操作由 Runtime 用本轮能力调用 `POST /internal/v1/approvals`，本地工具须另传 `action`、`args_digest` 和 `item_digest`。Core 绑定原轮次和卡片，按规范参数摘要原子消费一次；不在卡片或日志中复制完整参数。创建派派另附名称与简介，建档时校验预览。外发另附连接器和目标会话 ID，展示目标名称，发送前复查绑定。非本地工具审批仅传 `operation`（`command/file/permissions/tool`）、`target`（`workspace/network/external/skiff`）和等待秒数。`agent-approval` 卡保留原始枚举，`engine_name` 取本轮引擎。`full_auto` 不扩大 Core 业务权限。见 [Runtime 配置](../runtime/bot-runtime/README.md#交互审批)。

主人通过 `POST /api/v1/sessions/{id}/approvals/{approval_id}` 提交 `{task_id,activity_id,decision:"allow"|"deny"}`。Core 校验账号、活跃轮次、有效期和卡片，提交后唤醒原请求；重复或失效提交返回 409。有效期默认 150 秒且不超过轮次授权期限。若等锁跨过截止时间，Core 不建卡，直接向 Runtime 返回 HTTP 409 `APPROVAL_EXPIRED`；已建卡后超时则返回 `status:"expired"`。两种超时均终止轮次并撤销授权，原消息记录失败，同步对话返回 HTTP 409 `APPROVAL_EXPIRED`，已打开的 NDJSON 流用终止错误帧携带同一状态和代码。断连、停止或重启后不得续用审批。

Webhook 的 `bot.send` 入队返回 202，并非已送达。审批绑定账号、派派、连接器、目标 URL、HTTP 方法、签名头及凭据版本；队列内部 `_skiff_approval` 同时绑定脱敏后的规范载荷。消费者使用实际投递的配置快照复核，移除内部字段后才签名和发送。目标变化、载荷不符或旧记录缺少证明时不投递、不自动重试，写入待处理通知 `WEBHOOK_APPROVAL_REQUIRED`，须主人重新确认新发送。

## 对话式工作台配置

Core 签发 `root_origin` 和 `workspace_write_mode`（`direct/continuation/ingress/none`）。设备和协作按持久化来源核实；主人设置的定时工作须匹配执行派派、会话、任务和有效认领时间，派生的设备及协作保持主人可信来源。缺证据的旧记录、外部消息和转达内容不能自行提升权限。

| 来源 | 可用工作台写操作（Core 独立复核，越权 403；MCP 同步隐藏） |
| --- | --- |
| `owner_workbench` 主人直发 | 任务、记忆、设备执行、协作、项目查询与维护、定时任务、搜索、连接器；危险操作由主人确认 |
| 主人来源的设备、跨派派协作或有效定时执行 | 管理自己的任务、核实与追加记忆、更新本账号项目描述和笔记 |
| `external_im/external_webhook/memory_upkeep/business_event` 及派生链 | 无工作台配置写权限 |
| 转达、无有效认领的定时来源 | 不授予工作台写权限 |

资料、技能挂载、设备配置和会话管理由客户端维护。模型工具不提供账号安全操作或后台整理开关。

### 对话创建派派

四端「新建派派」向艾拉发送普通消息。主人工作台直发时，任一派派都可通过 `pais.create` 申请建档。必填 `name`（1–60 字）、`summary`（1–120 字）、`persona`，可选 `role_type`、`avatar`、`project_code` 和 `project_id`。Core 只在主人允许后于原轮次核销一次 `agent-approval`，按来源消息和操作 ID 去重。拒绝或超时不建档。

名称、完整简介（不拼接前缀、不截断）、第一人称工作方式分别保存于 `bots.name/summary/persona` 及 `SOUL.md`；缺省角色按 `inferRole` 推断（`secretary` 为保留角色），缺省头像分配首个未用普通预设，非法或艾拉专属 `mascot:ella` 返回 400。REST 建档的可选已有 `project_id` 必须属于当前账户，创建时关联项目。与 REST 创建共用 `insertBot`，在建档短写入租约和账户事务锁内检查配额、挂载适用技能、创建文件；失败回滚新行及文件。事务触发器发布用户级 `bot.created`（关联项目另有 `project.updated`）并记录工作台增量；客户端通过 SSE 驱动 delta 刷新侧栏，不轮询业务列表。

### 配置确认卡

配置确认与设备决策、引擎审批使用不同的卡片类型及接口，均须绑定[原决策消息](#会话决策)。

已发出的技能修改、删除和停用设备引擎确认卡保留原协议： `question_card.kind="workspace-action"`，`workspace_action={proposal_id,action,target_id,affected_members}`。仅通过 `POST /api/v1/sessions/{id}/workspace-action` 提交 `{task_id,activity_id,proposal_id,choice:"confirm"|"cancel"}`。

主人确认时在同一事务校验会话、指定卡片及提议、受影响派派/技能版本及设备在途执行，再执行；拒绝只取消；已变化的技能或目标令卡片失效（409 + expired），关停出现新的执行任务则 409 并保留待确认。响应 `{session_id,proposal_id,status:"confirmed"|"canceled"|"expired",text}`。重复确认 409；消息关联持久化决策，失败或重启不会丢失。SSE `question.updated` / `message.created` / `session.updated` 通知补同步，处理后重算 needs_you。四端均使用专用确认卡和端点，提供设备用途备注入口并保留历史卡终态。

<a id="成员档案与三层项目知识"></a>

### 派派档案与三层项目知识

创建、读取旧资料及修改名称/简介时，Core 原子刷新 `SOUL.md` 开头 `<!-- skiff:profile:start -->` 到 `<!-- skiff:profile:end -->` 的最新名称与自我介绍，保持下方自我认知和工作方式正文；明确编辑 persona 才替换正文。名称/简介实际变更推进 `bots.profile_seq`，既有会话下次生成时仅附固定的资料变更提示，成功后更新 `bot_sessions.profile_seen_seq`。最新名称与自定义简介通过单行 JSON 资料传入，不拼接进可信内核。新会话从当前序号起步，派派自己通过工具编辑的来源会话立即消费自己的变更。派派始终以第一人称「我」与主人交流，自身资料调整后自然说明新的介绍或工作方式。

项目共享 `context_note` 是共享 project.md；派派-项目职责是 `project_bots.relation_description`，按成员关系查询；设备-项目用途是 `project_nodes.relation_description`，通过项目 `node_relations[]`、GET/PATCH 及受控查询读取，不创建设备-项目长 Markdown 文件、不会影响执行路由。主人直发任务先核对已有项目；明确独立且无同名或疑似关联的项目直接 调用 `projects.create` 并传 `link_self:true`，归属不确定或发现多个候选工程先向主人确认。可信延续轮可更新参与项目的共享笔记和自身职责，提出关系确认仅限主人直发。派工优先从共享档案或个人记忆取目标设备的项目主目录，传入 `local_path`。

## 用户个人资料与自定义头像

Core 按登录用户托管个人资料，不改动 Identity 账号资料以及派派系统预设。以下接口均要求 Gateway 校验 `skiff.access`，且当前仅本人可读写（路径中的用户 ID 是 Core 的 `user_id`，不是 Identity subject）。

| 接口 | 契约 |
| --- | --- |
| `GET /api/v1/me/token-usage?days=7&tz=Asia%2FShanghai` | 仅主人。按 IANA 时区取含今天的 1、7 或 30 个自然日。省略 `tz` 时使用最近同步的设备系统时区或部署默认；显式无效值返回 400。返回 `total_tokens`、`input_tokens`、`output_tokens` 和 `bots`、`nodes` 两组，每项含 `id,name,total_tokens,models[{series,model,total_tokens}]`。未收到计数时仅返回两个空数组。按段首份快照归日，保留 90 天，与上游剩余配额无关。[计量与保留](../docs/okf/data-models/个人工作台与项目模型.md#token-统计) |
| `GET /api/v1/me/profile` | 返回 `user_id`、`avatar_url`、`avatar_sha256`、`avatar_updated_at`、`preferred_locale`、`preferred_timezone`、`default_locale`、`default_timezone`，无头像或偏好时对应字段为 null。 |
| `PATCH /api/v1/me/profile` | 本人更新 `preferred_locale`（BCP-47）、`preferred_timezone`（IANA），省略保留、null 清除。客户端启动或回前台时仅在系统时区与资料不同时上报 `preferred_timezone`；重复上报同一时区不触发 `profile.updated`。请求语言按有效 `Accept-Language`、个人偏好、部署默认依次选择；离线决策推送优先采用个人偏好；未指定时按推送设备登记语言选择，设备缺失语言则使用部署默认。 |
| `PUT /api/v1/me/avatar` | 单个 multipart `file` 或二进制 PNG/JPEG/WebP，原图 ≤2 MiB，宽高分别 ≤4096、≤16777216 像素；中心正方形裁切、最大 256×256，不放大，重新编码 PNG（≤512 KiB），剥离所有元数据。非法图像 400，超大请求 413；同规范化内容幂等返回当前 profile（200）。 |
| `DELETE /api/v1/me/avatar` | 清空头像并返还 profile（200）；重复清空幂等；客户端恢复文字头像。 |
| `GET/HEAD /api/v1/users/{userId}/avatar/{sha256}` | 只接受本人当前 64 位小写 SHA-256 指纹；其他用户、旧指纹、无头像返回 404。鉴权及当前指纹校验后读取 Core 代理；`Cache-Control: private, max-age=31536000, immutable`、`Vary: Authorization`、带引号 ETag、`If-None-Match` 匹配 304、`nosniff`、`Content-Security-Policy: sandbox`。HEAD 无正文。 |

`user_profiles` 为独立资料表，保存文件身份、规范化指纹、MIME 与时间。专属 workload `skiff-user-avatars` 使用既有 OAuth2 File Platform control/data 面，在独立 namespace `skiff-user-avatars` 完成分片校验及永久 retain（holder `user-avatar:<userId>:<sha256>`）。客户端从不接触文件 ID、内部地址或读取票据。Core LRU 最多 64 项/16 MiB，以账号及指纹为键，换图、删除后失效；命中仍校验当前资料，未命中才兑换私有短时读凭据并校验实际字节哈希。每账号单头像独立 512 KiB 上限，不计入项目/会话工作空间配额；旧对象清理未完成时不接收新的变更上传。

同一账户锁串行头像读写；上传声明后、永久保留前独立落下 `user_avatar_cleanup` 清理意图，资料提交时原子移除新对象意图，并由触发器持久记录旧对象。事务失败、换图、删除及 Core 账号级联删除均通过精确文件身份 release + delete；文件服务失败时保留意图供后台幂等重试，而不恢复已清空的资料。身份账号删除由 Identity 负责：后台仅针对有头像账号通过独立只读目录 workload（`identity.directory.read`）查询精确 subject，确认 `404 user_not_found` 后清空资料并清理对象；停用、退出登录、无权或服务异常均不视为删除，不触碰其他业务数据。

`profile.updated` 在资料事务内写入 outbox，使用 `resource_type=profile`、`resource_id=user_id`、payload.operation，仅发送本账号 SSE；`GET /api/v1/workspace` 总是含 `profile`，按游标的 delta 对应返回该对象（包括 null 头像字段）。四端 UI 接入及对其他用户的可读策略由后续阶段实现。

## 系统头像文件契约

`avatar` 为逻辑预设 ID `mascot:<id>`，26 个普通静态派派头像及顺序以 [权威资产清单](../packages/flat-avatars/manifest.json) 为准，艾拉专属 `mascot:ella` 单列，新账号默认分配。目录返回 27 款，专属项标记 `exclusive_to: "ella"`；仅受保护默认派派可选择该 ID，普通派派提交该 ID 返回 400。新派派优先使用当前账号首个未用头像，用尽后按未删除派派数对 26 取模轮询。POST/PATCH 接受可选规范 ID 和映射到可选项的[旧别名](../packages/soft-avatars/legacy-mapping.json)，写入时统一为规范 ID。退役头像及其别名只读，新选或提交非法值返回 400。派派同时保存 `avatar_file_id`（File Platform UUID）与 `avatar_filename`（`<id>-<64位小写sha256>.png`，如 `cloudlet-<sha256>.png`），不保存真实磁盘路径或签名 URL。

| 方法/路径 | 契约 |
| --- | --- |
| GET /bot-avatars | Bearer；27 条规范 ID，数组 `{id,file_id,filename,protected:true}`；创建/选择头像使用 |
| POST /bot-avatar-files/{fileId}/download | Bearer；200 `{url:"/api/v1/bot-avatar-content/<ticket>",expires_at,filename}`，短期只读下载票据，url 为 Gateway 相对路径 |
| GET /bot-avatar-content/{ticket} | 无需 Bearer，票据自身为短期读取能力；200 image/png（已留存的历史 PNG/WebP 可继续读取），最大 256 KiB，校验内容格式和 SHA-256，nosniff、sandbox、Cache-Control private,max-age=300；过期无效返回 403 |
| DELETE /bot-avatar-files/{fileId}；DELETE /bot-avatars/{id} | 403 或 405 AVATAR_PROTECTED；无公开写入或覆盖接口 |

客户端可按规范逻辑 ID 使用随应用打包的静态派派资源；通过服务端下载时仅使用派派自身的 avatar_file_id 和 avatar_filename，按**文件名**查持久字节缓存，未命中才 POST 兑换随后 GET 图片并缓存，换头像后文件名自动变化。旧客户端若只接受 WebP，需升级到支持 PNG 和新 ID 的版本。

权威静态资产位于 `packages/flat-avatars/`，服务端 256px PNG 种子位于 `server/assets/flat-bot-avatars/`（随 Go 服务嵌入，SHA-256 与权威包一致）。服务启动使用真实 network-base Identity client_credentials workload，通过私有 File Platform control/data API 初始化，按内容哈希与文件名查重、分片校验、完成批次并永久 retain。全部 27 张可选头像就绪后发布目录。服务启动只加载历史文件索引，不修改已有派派的头像 ID、文件引用或其他资料。旧 3D PNG 和 WebP 永久留存，不进入可选目录。File Platform 只在 skiff-local 内网，控制面不开放用户路由，私有权限端点仅接受 file-service 内部凭据；系统头像初始化 workload 仅有 upload/retain 权限，禁止 manage/delete；没有释放系统持久绑定的用户接口。短期读取由 File Platform 签发 read credential，Go 只代理受保护的小型头像文件，客户端不会获得底层存储路径或长期权限。

协作者查找：caller 为路径中的 `bot_id`（派派 ID）；query 按名称、role 按名称/人设匹配，scope 默认自动晋升。所有独立派派按直接共同项目 project → 同组 project_group → 账户 global 自动晋升，显式 global 可跨项目查找。返回不变项目编号 project_codes；派派名称非全局唯一。共享项目 `read_only` 会话限定固定项目及允许的派派，禁止自动晋升，`devices.list` / `devices.list_agents` 返回 403。当前派派连接器的会话权限见[派派连接器](../docs/okf/integrations/连接器与飞书机器人.md)。

## 对话、提问卡片与执行路由

| 方法/路径 | 请求和响应 |
| --- | --- |
| GET /bots/{id}/sessions | `{items:BotSession[]}` |
| POST /bots/{id}/sessions | `{title?,session_id?}`；可用 32 位小写十六进制会话 ID 单飞准备首个附件上传的会话；201 创建、200 同账户同派派纯空壳复用，其他 ID 占用返回 409 `SESSION_ID_CONFLICT` |
| GET /sessions/{id}/messages | `{items:SessionMessage[],draft_attachments:Attachment[]}` |
| GET /sessions/{id}/messages?client_message_id=… | 仅对账，返回 `{items:SessionMessage[],has_more:false}`（零或一条）。键为 1–128 字节，无首尾空白或 NUL；非法、重复或与 `before_cursor`、`message_limit` 同用返回 400。会话不存在或不可访问返回 404。未命中不自动重发。 |
| POST /sessions/{id}/read | 200 BotSession（清未读，保留 needs_you） |
| PATCH /sessions/{id}/state | `{title?,status?:"idle"|"running",has_unread?,needs_you?}`；状态按运行中的工作和原卡重算，打断使用 `POST /sessions/{id}/stop`；200 BotSession |
| DELETE /sessions/{id} | 204；同步清理会话所有附件底层对象，并发旧回复不会重建会话；存在活动 Worker 返回 409 ACTIVE_WORKERS_EXIST；须先完成或取消来源于此会话的未完成任务，否则 409 |
| POST /sessions/{id}/retry | `{message_id}`；按失败的原用户消息重新请求模型（含纯文本），复用已绑定附件，成功响应为 ChatReply；已成功重试返回已有回复，并发 409 |
| POST /bots/{id}/chat | `{message,session_id?,new_session_id?,client_message_id?,quoted_message_id?,expected_version?,attachment_ids?:string[],local_files?:LocalFileRef[],delivery?:"queue"或"interrupt",execute?:boolean,node_id?,account_id?,engine?,model?,thinking?}`；带键、懒创建或忙碌入队返回 202 `{session_id,message_id,queued,session,message}`，无键空闲保留同步 200 ChatReply。指定 interrupt 则停止旧轮次并优先执行新消息，返回 202。`new_session_id` 与非空 `session_id` 互斥，首条消息事务创建并入队；同会话与非空 `client_message_id` 重放返回同一权威消息。省略两种会话 ID 时服务端自动分配 |
| POST /sessions/{id}/stop | 默认或 `scope:"turn"` 只停止生成，`cancel_queued:true` 可一并取消前台队列及附件。`scope:"all"` 同时停止当前轮次、取消前台队列和本会话未终态 Worker、撤销待处理回执、终止本会话接单；对要求回执的发单递归终止关联协作轮次和设备执行，保留目标会话中无关的工作。可选 `turn_id` 不匹配时不执行。200 `{session,stopped_turn_id,interrupted_message_id,canceled_queued,canceled_workers}`，无对应 ID 时返回空字符串。 |
| DELETE /sessions/{id}/queue/{messageId} | 取消仍为 queued 的用户消息，释放已绑定附件；成功 204，消息已开始执行返回 409、附件清理失败返回 503 可重试 |
| POST /sessions/{id}/queue/{messageId}/interrupt | 立即中止当前回复并优先认领指定 queued 消息，其它排队项仍按原顺序保留；202 `{session_id,message_id,queued:false,session,message}`，消息已开始执行返回 409 |
| POST /sessions/{id}/question | 410 `PROJECT_BOOTSTRAP_REMOVED`；项目关系确认使用 `/sessions/{id}/project-relation` |
| POST /sessions/{id}/worker-decision | `{task_id,activity_id,worker_id,question_id,option_id,custom_input?}`；仅处理本会话当前 `waiting_user` 问题，服务器核验设备归属、任务和原卡；已失效返回 409 |
| GET /bots/{id}/execution-route?project_id=&node_id=&account_id= | ExecutionRoute（账户内设备）；显式 node_id 也可匹配节点名 |
| POST /sessions/{id}/execution | `{task_id,activity_id,confirm:true,node_id?,account_id?,local_path?}`；202 `{session_id,worker_id,text}`；实际提交前再次检查节点与 Agent，未就绪返回 409 并使原卡过期；新 `execution_route` 保留 `task_id`，须按新 `activity_id` 选择设备并确认；`confirm:false` 或 `cancel:true` 取消，200 `{session_id,text,canceled:true}` |
| POST /bots/{id}/workers | `{task,task_id?,task_code?,project_id?,node_id?,account_id?,engine?,model?,thinking?,local_path?,secret_refs?}`；202 `{worker_id,task_id,user_id,bot_id,project_id,node_id,engine,model?,thinking?}`；显式任务提交入口 |
| GET /workers；GET /workers/{id} | Worker 记录含 `user_id,id,task_id,bot_id,user_subject,session_id?,message_id?,project_id,node_id,engine,model,thinking,task,local_path,status,log_summary,created_at,updated_at,skills`；`log_summary` 仅保存终态答复或失败原因（最多 8 KiB），运行中为空 |
| POST /workers/{id}/cancel | 无需请求体；仅账户所有者。取消 queued/running/waiting_user Worker，200 `{worker_id,status:"canceled",session_id}`；已终态 409。同步取消未处理决策卡，在线物理节点补投取消命令，云端先中止运行，再异步回收运行文件。 |
| GET /workers/{id}/skills/{skill}/{version} | text/plain；X-Content-SHA256；仅活动任务当前设备所有者 |

BotSession: `id,user_id,bot_id,title,status,runtime_activity,active_turn_id,unread_count,needs_you,last_read_at,last_message_at,last_message_preview,created_at,updated_at`。SessionMessage: `id,session_id,role:"user"|"assistant"|"system",content,thinking,created_at,attachments?:Attachment[],local_files:LocalFileRef[],question_card?,task_card?,execution_route?,created_project_id?,created_group_id?,engine_switch?`（可空字段 JSON null）。未读由 `unread_count>0` 派生。按会话和活动 ID 关联工作台 `workers`；执行状态为 `queued/running/waiting_user/succeeded/failed/canceled`。待决卡的 `card_status` 为 null，处理后按类型记录 `confirmed/canceled/expired/allowed/denied`。`needs_you` 汇总待决卡、待确认的设备执行、需回执且等待主人的协作单及关联待办事项。

工作台快照、会话增量及 `session.updated.payload` 提供 `runtime_activity`：`active_turn` 表示有活跃生成，`running_workers` 统计本会话排队、运行或等待确认的设备任务，`active_collaborations` 统计相同状态的接单和要求回执的发单，`pending_receipts` 包含待处理的回执卡，`queued_messages` 统计未开始取消的前台队列项。`running` 为上述任一项活跃，普通进行中任务不算运行。

时间线按 `created_at`（保留微秒）稳定升序。同轮回复用 `reply_to_message_id`，动态卡用 `activity_turn_id` 对应用户消息的 `turn_id`。只有后续用户消息先于本轮产物落库时，才将跨过该消息的同轮产物按时间移到它之前；无轮次标识的旧设备或协作卡仅在跨队列回复区间推断归属。流式占位与中断回复遵循相同规则，独立回执不前移。

消息 `status` 为 queued/sending/failed/sent，失败返回简短 `error`；`turn_id` 标识实际生成轮次，尚未认领时为空。正常和停止后的助手消息可通过 `reply_to_message_id` 关联用户消息。停止时原用户消息为 sent，非空部分助手回复标记 `interrupted:true`，无文本时不新增助手消息。同会话排队消息以 `created_at,id` FIFO 认领，重启恢复仍未认领的消息；已开始而实际失败的原用户消息与附件保留供重试。停止生成以 `active_turn_id` 为准，不能使用会话 status 推断（设备任务或派派协作仍可使会话 running）。已持久化的项目关系提议在失败、复位、重启后仍可确认或取消。侧栏排序与快捷位见[四端交互规则](../docs/okf/services/多端客户端形态.md#会话草稿与确认)。

未使用新会话由客户端内存草稿持有，首发复用预生成 ID 和消息幂等键（最多 128 字节），有效附件先准备会话再上传；列表、工作台全量/增量及搜索按 `bot_sessions.activated_at IS NOT NULL` 判断可见性。仅由附件激活的会话清空附件后可再次隐藏，不物理删除；详见[会话历史可见性](../docs/okf/data-models/个人工作台与项目模型.md#会话历史可见性)及[附件契约](../docs/okf/data-models/会话附件模型.md)。

前台连发、取消、停止与跨端接入详见 [前台会话排队与打断](../docs/okf/services/前台会话排队与打断.md)。入队、认领、取消和停止均沿用 session.updated/message.created 事件的权威增量同步；`chat.stream.end` 状态 canceled 只结束对应轮次，不影响新轮次。

<a id="成员协作"></a>

### 派派协作

| 方法和路径 | 请求与响应 |
| --- | --- |
| GET /api/v1/collaborations | 当前账号的协作列表，返回 `{items:[…]}`。支持 `bot_id`、`direction=sent/received/all`、`project_code`、`collaboration_id` 和 `active_only=true`。 |
| POST /api/v1/collaborations/{id}/cancel | 停止排队、执行或等待确认的协作单和下游任务，返回更新后的协作行。 |

`task_cards` 是异步交接的唯一记录。`items` 持有永久任务号，`workers` 记录设备执行事实，`decisions` 保留只能在原卡回答的决定，`admissions` 约束外部来源与授权。服务端解析发起方、接收方、任务代次、来源与父链。`pending` 等待领取，`running` 执行或等待相关子卡，终态为 `done`、`failed`、`canceled`。

首次成功或失败且 `need_callback=true` 时，同一事务插入一张反向回执。`reply_to_card_id` 在账号内唯一，回执不能要求回调。主人停止只取消对应分支，无回执；晚到结果不能覆盖终态。回执轮再委派继承原链，不能重访祖先；每条根链最多三层、16 张请求卡，超过 24 小时拒绝新委派。

`send_card` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。

`GET /api/v1/tasks?task_id=…&before_card=0` 返回最近 50 张卡；取最后一条 `created_seq` 作排他游标，或以 `card_id` 精确定位。主人凭任务 ID、`report_id` 和 `offset` 分块读取已提交报告，下一块使用 `next_offset`。消息的 `task_card` 来自只读投影，旧消息仍可读。只把引用写入卡，不复制报告正文、密钥或审批私有载荷。

### 消息资源

[消息资源 v1：三类样例、接口与预览隔离](../packages/protocol/message-resources.md)。按需发现 `resources.files`、`resources.artifact`、`resources.transfer`，只接受当前主人工作台直发轮次。主人设备结果回执也可发引用和作品，不可发传输提案。创建、更新以工具操作 ID 去重；传输由主人在消息卡上确认，工具本身不能执行。

文件每批同源 1–10 个，每个 ≤20 MiB。Core 只保存引用与指纹：来源限本会话主人选定的单个文件或已成功设备执行的工作目录（`activity`），不接受目录打包。下载和跨设备复制复用已认证的设备 WebSocket 与接收器，按 64 KiB 分块校验和转发，不在 Core 落盘；既有 WebRTC 由发送客户端发起，不具备远端按引用读取能力。云电脑仅在明确作为目的地时写入本会话接收目录并计入云空间。移动逐项要求目标回读校验、授权仍有效、源文件身份和内容未变；提交结果不明不会重放或补删。作品版本独立存储，每版上限 64 KiB、每卡 50 版，计入个人云空间。

**隔离接口回归**（仓库根目录，Go 1.26 及模块缓存、Node 22.12+、本地 Docker 缓存 `postgres:16-alpine`）：

- `sh server/test-message-resources.sh test`：断言 MCP 授权和重放、原始字节与版本、跨账号与撤权、混合批次同卡增量、取消、掉线重试、移动二次确认与源保护、重启不重传、云电脑隔离。Core 与设备 Go 测试交叉编译后在临时 Linux 容器内运行；本机 MCP 桥接回放使用同一容器的独立临时库和合成文件；无真实移动、模型或共享服务。关注实际收集数、跳过和退出码。
- `sh server/test-message-resources.sh preview`：本机 Go 服务对接独立 Docker 数据库，仅联调，**不能替代断言回归**。终端输出 5 分钟有效的回环随机端口和完整会话消息 URL；读取 `items`，同源调用资源路由，重新 GET 按 rev 对比。测试代理只转发这两类路径，Host 为目标回环地址，不携带 Origin、Cookie、Authorization；测试层注入固定合成身份，不开放跨域或生产调试入口。四端 UI、真实网关登录及通知链路需另验。
- 两种模式均自动回收本次容器、schema 和文件。重启脚本即重建样例；异常退出仅对终端显示的本次临时容器执行 `docker stop <ID>`，不清理其他实例。

### 会话附件

`Attachment = {id, filename, mime_type, size_bytes, kind:"image"|"file", content_url, deleting?}`；`content_url` 为 `/api/v1/attachments/{id}/content`，不含访问令牌。所有接口须当前账户 Bearer 鉴权。

| 方法/路径（均以 /api/v1 开头） | 请求和响应 |
| --- | --- |
| PATCH /account/upload-target | 主人提交 `{node_id}`；可选 `cloud` 或支持传输的本人桌面/服务器。200 返回 `{default_upload_node_id}`，工作台顶层及 profile 增量同名字段；删除所选设备事务内恢复 `cloud`，变更发 `profile.updated`。 |
| POST /cloud/uploads | 主人提交 multipart `file`（非空，≤20 MiB）、`session_id`、可选 `bot_id` 和 `client_upload_id`（同账号、会话和标识复用成功回执，文件名或内容不同返回 409）。持租约检查配额，云节点落盘、上报 Worker 用量后 201 返回 LocalFileRef。超限 413、繁忙 429、服务不可用 503、磁盘满 507。 |
| POST /attachments | multipart/form-data `file`（单文件 ≤20 MiB）、必填真实 `session_id`、可选匹配该会话的 `bot_id`、可选 `client_upload_id`（同会话幂等上传，同键不同文件 409）；201 Attachment；文件或云空间超限 413。 |
| GET /attachments/{id}/content | 200 真实字节，跨用户 404；`X-Content-Type-Options: nosniff`、`Cache-Control: private, max-age=3600`、`Vary: Authorization`，非图片 `Content-Disposition: attachment`。 |
| DELETE /attachments/{id} | 204 取消未发草稿并立即释放空间；已绑定消息 409。 |

`attachment_ids` 最多 5 个、图片总量 ≤40 MiB；`message` 可空，但至少有文字、附件或设备文件引用。草稿必须匹配该真实会话/派派；所有附件与该用户消息一次事务绑定（排队时即绑定，认领后读取原件），拒绝跨账户、跨会话或重复绑定。模型回复 `messages` 包含已存的本轮用户、助手消息；`attachments` 为本轮提交附件元数据。若模型失败但附件已绑定，响应携带 `session_id,message_id`；客户端同步失败消息与错误，使用 retry 入口重新调用模型，不重复上传附件或创建消息；成功结果已保存时重复 retry 返回原答复。服务端草稿 `draft_attachments` 可跨端恢复/撤销，删除时以权威草稿与已发附件为准。运行时在会话工作区暂存 PNG/JPEG/WebP/GIF；UTF-8 文本/代码最多 64 KiB 并附文件名和截断标记，其余二进制提供安全元信息；原件按会话生命周期保留供多轮追问。

**设备文件引用** `LocalFileRef = {node_id?, device_name, name, path, size_bytes, is_directory}`：`local_files` 最多 10 条，按设备 ID 和路径联合去重。桌面本机或 P2P 接收文件使用设备绝对路径，不占云空间；云电脑使用 `node_id="cloud"` 和 `/uploads/<session_id>/<filename>`，不允许目录，计入 Worker 空间。移除引用不删除设备原件。引用存入用户消息的 `queue_input`，与文字和附件 ID 一起参与幂等检查，接单回执与历史均返回 `local_files`（无引用为 `[]`）。派派收到带设备和路径的元数据，按用户请求委派到对应设备原地处理；文件信息不代表授权。

基线 `001_initial.sql` 定义与 `bot_sessions` 关联的附件表。原件经私有 `skiff-chat-attachments` workload 完成校验并永久 retain；取消未认领排队消息或删除会话、派派、草稿时按具体对象身份 release + delete，404 幂等，不写 TTL、不定时自动删除，不向客户端或模型交付底层文件服务凭据。先持久化删除状态，成功单个对象独立收敛，远端清理失败返回 503、保留剩余待清理记录供幂等重试（File Platform 与 PostgreSQL 无分布式事务）。运行中会话删除立即释放原件并阻断旧回复，RPC 结算后清理可能尚在写入的运行历史。系统头像的独立 workload 保持受保护。私有附件不直接触发 Worker 派工；设备引用仅按主人授权委派。

QuestionCard 支持 `kind,title,name,description,fields`；字段 `mode` 为 single 或 multiple，`options` 可选 `reason/online/agent_count`，`custom_input` 可补充输入。事项与明确执行在对应会话确认。建组通过 `projects.create_group` 或 REST `POST /api/v1/project-groups` 发起，普通对话不按关键词触发建组。

ExecutionRoute：`status` 为 ready/select_node/agent_unavailable/node_offline/cloud_agent_setup_required/update_required/updating，含目标设备、引擎、模型、强度与提示。根据显式指定、唯一设备或最近成功设备选择；无匹配时请求确认。云电脑使用已启用的默认来源；路由预览及派工指定 `node_id:"cloud"` 时可加 `account_id`，停用、未就绪或全关时拒绝派工（409 `CLOUD_AGENT_SETUP_REQUIRED`）；物理节点使用 `default_worker_engine` 和节点 Agent 配置。不读取派派或请求的遗留配置；不可用或离线时 options 返回可在线执行的目标设备，卡内改选后重新确认。`local_path` 是本次任务的设备目录提示，Core 按 POSIX 或 Windows 绝对路径语法核验，设备独立校验存在性与原生权限，并按原生项目主目录执行；云电脑保留沙箱隔离。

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

角色 Skill 池：推荐元数据 recommended_roles 和 tags 为字符串数组，角色 project_manager/group_manager/developer/design/product/qa/ops/growth/general 等。新派派依据角色、职责文本匹配自动挂载（内置与用户自有）；后续可手工调整，艾拉必挂建项 Skill。内置不可改删。Skill 内容版本不可变，Worker 按版本/hash 快照缓存。

接入字段、会话切换和主动推送契约见[派派连接器](../docs/okf/integrations/连接器与飞书机器人.md)。

## 统一设备节点与用户主动操作 v1

设备投影的 `name` 为原始上报名称，`alias` 为账户自定义别名（未设为空字符串）；所有派生展示名优先使用非空别名。派派工具 `devices.list` 的 `name` 为有效显示名，`original_name` 为上报名称，并返回 `alias`。

| 方法/路径 | 契约 |
| --- | --- |
| GET /nodes | Node[]：`user_id,node_id,name,alias,kind:"cloud"|"device",online,last_seen,created_at,device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,owned,engines:string[],agents:NodeAgent[],agent_probes?,tools?:DeviceTool[],default_worker_engine?,metrics?`；云电脑另含 `storage_used_bytes,storage_quota_bytes`，在线浏览器带 `ephemeral:true,device_type:"browser"`，四项远程能力均 false |
| POST /nodes/register-device | `{node_id,name,device_type:"desktop"|"server"|"ios"|"android",supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities?}`；200 Node，不含 engines/agents/owned；同账户同 ID 刷新上报名称且保留别名，桌面在线依 WS，移动 90s 未刷新显示离线 |
| PATCH /nodes/{nodeId} | `{alias?: string,default_worker_engine?: string|null,auto_update?: boolean}`；200 Node，各字段独立可选。旧客户端仍可为本人支持 `self_update` 的桌面提交 `auto_update`，服务端只校验，不保存或触发更新。别名 trim 后 0–60 Unicode 字，禁止控制字符及换行，空字符串清除；当前账户持久节点均可修改，临时浏览器不可修改。默认引擎 null/空字符串清空默认项，指定引擎必须是节点已登记且启用的 Agent，禁用或删除时重置。配置变更后发 `node.updated`，若有活动项目任务同时发 `project.updated`。 |
| DELETE /nodes/{nodeId} | 204；云节点保护，禁止删除有活动任务/传输的节点；允许在线硬删 |
| GET/POST /nodes/{nodeId}/agents；PATCH/DELETE /nodes/{nodeId}/agents/{agentId} | `{id,user_id,node_id,engine,name,enabled,auth_status,ready,model?,thinking?,quota?}`。物理节点每种引擎唯一，启用前检查节点在线、安装状态与就绪状态。模型与思考档位由探针提供，停用或删除时清空相关默认选择。云电脑反映当前执行选择。 |
| GET /nodes/{nodeId}/cli/{tool} | 读取本人在线实体电脑的单项托管探测结果，含版本和可选的下载进度或失败原因。 |
| POST /nodes/{nodeId}/cli/{tool} | 仅接受 `{"action":"install"}`、`update`、`cancel`、`uninstall`，工具限 `codex`、`agy`、`claude`、`gemini`。设备声明 `managed_cli_supported`，通过 `/ws/node` 的 `manage_cli` 接单后返回 202；进度及完成结果随 `agent_probes` 和 `node.updated` 同步。默认或执行任务中的工具不能卸载。登录复用终端票据和 `login` 工具名，不接受自定义命令。 |
| POST /nodes/{nodeId}/probe-agents | 本人在线电脑/服务器远程按需扫描 Agent，无需请求体；设备须声明 supports_agents 和 probe_agents_supported。200 `{node_id,agent_probes:AgentProbeStatus[],tools:DeviceTool[]}`，清洗后的探测结果和外部 Agent 就绪状态同事务更新，由既有节点事件跨端同步；404 不存在，403 非所有者或云电脑，409 离线、能力不支持或忙，504 超时，502 其他扫描失败。 |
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

设备删除为硬删除，不拉黑设备 ID，同步删除该设备智能体；项目与设备独立。在线设备也可删除，但云节点、活动 Worker 和未完成传输（NODE_BUSY）受保护。旧 WS 登录自动重连不能使节点复活（仅在其令牌有效期内保留重连标记，过期或显式注册即清除）；下次登录调用 register-device，即使用同 ID，也创建全新记录和 `created_at`（GET /nodes、register-device 返回此字段）。原设备本地文件不受影响。实时订阅端会先收到 node.deleted，再在注册成功后收到 node.registered。

### 第三方工具

仅网关认证的工作台主人可操作名下电脑，不提供派派、IM 或 Webhook 工具。统一前缀 `/api/v1/nodes/{node_id}/tools`，`node_id` 取 `cloud` 或实体设备 ID。响应均为 `no-store`。

| 方法及相对路径 | 结果 |
| --- | --- |
| GET 根路径 | `{node_id,tools:DeviceTool[]}` |
| POST `/{tool}/login/start` | 无请求体，返回登录会话。首批 `tool=github`。 |
| GET `/login/{session_id}` | 查询本次会话；只有 pending 可能返回授权链接和设备码。 |
| POST `/login/{session_id}/callback` | 保留给回调型工具；GitHub 返回 409 `DEVICE_TOOL_CALLBACK_UNSUPPORTED`，不接收回调。 |
| POST `/login/{session_id}/cancel` | 无请求体，取消并返回会话状态。 |
| DELETE `/{tool}` | 退出该设备上的工具，返回最新工具列表。 |

会话为 `{session_id,node_id,tool,status,flow,expires_at,auth_url?,user_code?,tools?}`。状态为 `pending/completed/failed/expired/canceled`，有效期 5 分钟；GitHub 使用 `device_code`。起始响应可能尚无挑战。仅接受完整的 GitHub 官方设备页和一次性设备码，完成后读取 `tools`。离线或忙返回 409，会话不存在返回 404，节点异常返回 502/504，运行时不可用返回 503。

实体电脑通过 `/ws/node` 注册 `client_version`、`build_number`、`protocol_version`、`self_update`。协议最低 1，客户端最低 1.0.1、推荐 1.0.2；缺失或无效版本按需更新处理。设备与 `devices.list` 返回 `node_update.compatibility`（compatible / update_available / update_required），不兼容只拦新执行，云电脑不参与。版本快照与更新阶段按连接代次记录在 `agent_nodes.metrics`。电脑节点的兼容字段 `auto_update` 固定返回 `false`，历史值不参与授权。

主人可直接调用 `POST /api/v1/nodes/{nodeId}/update`（空请求体或 `{}`），向支持 `self_update` 的在线桌面发送更新指令，不生成会话确认卡。成功返回 202 `{"node_id":"<nodeId>","status":"checking"}`；请求无效返回 400，设备不存在或不属于本人返回 404，离线、不支持、连接失效或正在更新返回 409 `{"error":"..."}`。

仅主人直发轮次可调用 `devices.trigger_update`，唯一输入 `node_id`。每次都须在原会话的 workspace-action 卡确认，重连后旧卡失效。Linux 无头设备须在本机手动更新。指令不携带下载参数。通过 `update_status` 和重连后的 `node_update.result` 查看进度与结果。draining / installing 拒绝新执行及传输，现有任务和文件传输结束后才替换。

[DeviceTool](../packages/protocol/device_tools.go) 仅含安装、登录、显示账号与能力信息。Core 清洗快照后写入既有 `agent_nodes.metrics.tools`，对外作为 `nodes[].tools` 返回，覆盖工作台全量与增量。实体电脑经注册、心跳和扫描更新，云电脑连接或收到 Runtime 内部完成通知时刷新。状态变化沿用 `node.updated`；挑战、授权链接和 CLI 输出不得进入数据库、事件或日志。

### 节点与 Agent 用量快照

重置卡操作仅限当前账户所有者、在线节点及已启用的 Codex Agent；通过对应连接的有界 RPC 执行，不保存卡片或凭据。节点失联、忙碌、不可用及超时分别返回 `CODEX_RESET_OFFLINE`、`CODEX_RESET_BUSY`、`CODEX_RESET_UNAVAILABLE`、`CODEX_RESET_TIMEOUT`。成功取得官方快照时更新现有 Agent 额度字段，发出 `node.agent.updated` 和 `node.updated` 事件；各客户端按需同步。

`GET /api/v1/nodes` 与 `GET /api/v1/workspace` 的 `nodes` 返回相同的可选字段（数值为 JSON number，时间为 RFC3339）。旧客户端及未升级 runner 可以忽略：

- `metrics?: {cpu_percent?, gpu_percent?, gpu_name?, gpu_memory_used_mb?, gpu_memory_total_mb?, disk_used_bytes?, disk_total_bytes?, memory_used_bytes?, memory_total_bytes?, scope?: "shared"|"user", sampled_at?}`。使用率 0–100；容量按字节（GPU 显存按 MiB）。desktop/server 每 30 秒随原有心跳采集 CPU、runner 状态目录所在分区容量与内存；Linux/Windows 可用 NVIDIA GPU 每 60 秒缓存查询最忙的卡。iOS/Android 与浏览器不返回硬件指标。云电脑不返回宿主机指标；个人云空间单列 `storage_used_bytes/storage_quota_bytes`（默认 5 GiB）。
- `agents[].quota?: {scope?: "shared"|"user",label?,windows?: [{name,group?,used_percent,resets_at?}],summary?,updated_at?}`。`group` 为可选模型分组名（去除首尾空白后不超过 128 字节），`name` 为窗口名，如 `7天窗口`；无分组则省略 `group`。旧快照中的 `模型分组 · 窗口名` 自动拆分。百分比表示已使用的额度，0 是有效测量值；到期窗口和未取得有效数据的 Agent 省略。实体电脑和服务器在注册后通过托管 Codex 的 `account/rateLimits/read` 后台读取 5 小时和 7 天窗口（`excludeResetCreditDetails: true`），通常缓存 5 分钟，不读本地转录；Agy 每 5 分钟执行带 5 秒超时的 `agy usage`，按模型分组上报窗口并换算官方剩余比例为已用比例。其他 Agent 暂无已验证余额来源，保持无 `quota` 字段。

### WebSocket

- `GET /ws/node`：Bearer 认证，首消息 `{type:"register",user_id,node_id,name,engines:string[],detected_engines:string[],capabilities:{device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities}}`。user_id 必须与认证一致；响应 registered（user_id,node_id），heartbeat、dispatch（job）、retire_skill；Worker worker_running/worker_result、transfer_signal/transfer_status、terminal_*、desktop_* 详见 [协议结构](../packages/protocol/protocol.go)。注册与心跳的 detected_engines 是本机实时探测的五类外部引擎，`agent_probes:[{engine,found,runnable,reason?}]` 区分安装与执行适配器就绪（Agy/ZCode 须有本机审核过的参数），engines 是已启用且配置的执行能力；不自动写入手动 Agent 表。
- 按需扫描：个人电脑注册声明 `probe_agents_supported: true`；Core 向当前连接发送 `probe_agents_request`，按 32 位小写十六进制 `request_id` 等待 `probe_agents_result`，15 秒超时。成功结果需含 `detected_engines` 和 `agent_probes`（显式空数组表示无结果）；完整探测清单为权威，清洗后按连接代次、归属及消息顺序更新，不改变启用开关或云电脑管控。未匹配/过期的结果不落库，不传本机路径、命令参数或凭据。
- Worker 生命周期：节点启动执行发送 `worker_running`（Worker ID，续跑附命令和决定 ID），15 秒心跳附带 `active_worker_ids`（空数组表示当前无活跃 Worker，省略表示未声明活跃集）；服务端仅更新当前账户、节点及连接代次的运行记录存活时间。任务结束发送 `worker_result`（Worker ID、终态、`log` 精炼摘要及可选 `failure`）。派工拒绝向派派返回 `code`、`reason`、`suggested_action`；失败回执和 `tasks.list` 的设备活动通过 `failure` 提供同一结构。失败报告保留引用，不自动展开。服务端将摘要写入 `log_summary`；空成功摘要收敛为 failed。执行过程、工具调用与 stdout/stderr 留在节点本地，过程帧不落库、不广播。
- 按需实时进展：有 `worker_live_progress_supported` 注册能力且在线的在途 Worker 通过 `worker_progress_read` / `worker_progress_result` 按 RequestID 和 Worker ID 关联，5 秒内读取单次有界快照。成功返回 `live_source=node_live` 与 `live_progress`；离线、未声明能力、超时或节点无记录返回 `live_source=database`、当前状态、`log_summary` 和 `live_note`。终态直接读取数据库，不请求节点；响应前重新校验归属和终态。快照不写数据库、不发 SSE，不触发任务派发、续跑或取消。
- Worker 续跑与取消：物理节点的 `worker_resume` / `worker_cancel` 携带顶层 `command_id`、`decision_id` 和 `worker_id`。当前节点持久接单后返回匹配的 `worker_command_ack`，确认送达并剥离载荷；实际执行由 `worker_running` 或 `worker_question` 确认。断线或服务重启保留未开工续跑，已开工任务收敛为失败。重连先通过 `worker_reconcile` 对账本地排队命令（每批最多 256 项），服务端回 `worker_reconcile_result`，逐项返回 `proceed`（可继续）、`canceled`（已取消）或 `drop`（不再执行）；未 ACK 的有效续跑及取消命令仍会补投。
- 云节点与普通电脑共用派单、决策、取消及重连协议。节点支持进度消息时上报准备技能、启动和生成结果三个阶段。云端终态与删除动作登记清理请求，收到节点确认后移除请求。
- Worker 失联收敛：连续明确的活跃集合均缺少该 Worker、且距最后活动已满 45 秒时标记失败；节点 45 秒未收到心跳、断连或换代时关闭对应在途任务并记录简洁原因，但有未确认续跑命令的 Worker 保留可恢复状态。状态变化由事务 outbox 产生 `worker.updated`。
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
- 支持流式响应的外部 CLI 的真实助手文本分片统一经内部 NDJSON 接口送入业务服务；脱敏投影保留可能跨分片的凭据/路径前缀，替换式原生消息使用 snapshot，忽略工具和思考诊断；引擎未提供中间文本时只提交权威结果。分片在业务服务中约 60 ms 合批直接发布 Redis，不进入 outbox 或增量索引（数据库约束拒绝 `chat.stream.*` 写入 outbox）；不等待网络或慢客户端完成。广播仅面向同一 `user_id` 的订阅者；外部 Webhook 对话在终态脱敏后才展示权威回复。
- `chat.stream.start` / `chat.stream.delta` / `chat.stream.snapshot` / `chat.stream.end` 的 `resource_type=session`、`resource_id=session_id`，payload 包含 `session_id`、`bot_id`、`turn_id`、单调 `seq`。`start` 序号 0；`delta` 含 `delta` 文本；`snapshot` 含 `text` 完整前缀；`end` 含 `status`（`completed` / `failed` / `canceled`）及落库助手消息 ID（如有）。终态由权威会话和落库消息接管；停止或打断时仅清除 canceled 轮次的临时前缀，由实际存在的 interrupted 助手消息接管。
- `GET /api/v1/workspace/streams` 返回 `{streams:[{session_id,bot_id,turn_id,seq,text}]}`，只包含当前账号活跃且未被删除/重置的 turn，供 SSE 建连或序号缺口恢复前缀；客户端按 turn 与序号合并，不在本地消息历史重复保存临时气泡。会话的 `active_turn_id` 对齐活跃 turn，结束后及时释放临时状态。

<a id="成员个人记忆保存轻提示"></a>

### 派派个人记忆保存轻提示

`memory.save.status` 为同账户瞬态 SSE，`resource_type:"session"`、`resource_id:session_id`。仅传 `{bot_id,session_id,status,changed,count,operation}`。`operation` 为 `add`、`update` 或 `forget`；`saved` 表示已提交，`noop` 表示无变化，`rejected` 表示未满足条件。通知服务过滤旧版本的摘要和其他自由文本，兼容 `saving` 和 `idle`。定期复盘静默。

轻提示直接通过 Redis Pub/Sub 发布，不进入 `event_outbox`、增量索引或通知中心，不触发手机或桌面离线推送。记忆文件更新由持久变更和会话水位同步。轻提示无离线回放，前端按会话短时展示即可。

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
| project.created / project.updated / project.deleted | project | 增改删、派派关系及归属组变化 |
| notice.ready / notice.closed | session | 展示或关闭本地提醒，以 payload.notice_id 幂等；ready 另含 bot_id、session_id、title、body、needs_you |
| task.updated | task | 任务增改删、关联动态变化；project.updated 同步项目投影，不新增离线推送 |
| project_group.created / project_group.updated / project_group.deleted | project_group | 增改删 |
| bot.created / bot.updated / bot.deleted | bot | 增改删、头像/技能挂载变更 |
| profile.updated | profile | 本人资料、头像更新/清空；operation；补同步 profile |
| session.updated | session | 增改删、消息摘要、未读/已读/进行中/需要你；bot_id、status、unread_count、needs_you |
| collaboration.updated | collaboration | 协作状态或进度更新，载荷为 `operation`、来源 `session_id` 与 `expect_reply`。 |
| message.created | message | 消息新增、状态/卡片修改或删除；operation、session_id、role（不广播正文） |
| attachment.updated | attachment | 上传、绑定、草稿/排队消息删除或级联清理；operation、session_id；补同步受影响会话与云空间 |
| token_usage.updated | token_usage | 仅刷新已打开的 Token 统计页 |
| cloud_storage.updated | workspace | 会话/派派/项目运行文件清理完成；重新读取云空间快照 |
| question.updated | session | 决策消息事件携带 `task_id,activity_id,status`，按原卡刷新 |
| transfer.updated / transfer.signal | transfer | 内存会话创建、状态、字节进度和信令可读；source_node_id、target_node_id、file_name、status、file_size、bytes_transferred |
| worker.updated / item.updated / skill.updated / connector.updated | worker / item / skill / connector | 工作台其他持久变更 |

持久化变更 payload 含 operation（insert/update/delete），不包含凭据、消息正文、文件系统路径或完整业务对象。多个行同事务变更可能产生多个事件；客户端合并失效通知并读取局部权威快照。对话临时分片是单独的显式启用事件，不属于持久化变更。

## 本机验证

仅在[预检](../TESTING.md#预检与补齐)确认独立栈、测试账号和写入授权后设 `PAICO_E2E_ISOLATED=1`；开户、模型费用和部署另需授权。

公测定向验收使用 [tests/e2e/lifeline/beta-lifeline-smoke.mjs](../tests/e2e/lifeline/beta-lifeline-smoke.mjs) 和[运行说明](../tests/e2e/lifeline/README.md)，通过真实网关 REST/SSE 验证记忆、任务、原生项目归属、确认卡、停止生成和重连补偿；仅使用隔离测试账号及专用执行设备。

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

附件回归使用 `node --test runtime/bot-runtime/attachments.test.mjs` 和 `go test ./server -run Attachment`。

`devices.list`（`project_id?,online_only?`） 仅返回当前账户执行节点精简字段，不含凭据、命令或目录。未绑定来源的兼容事项 `needs-you`/`blocked` 在派派会话生成决策消息，处理后重算需要你；共享项目只读工具禁止跨项目查找。


## 离线消息推送

`notification_intents` 是 App 和本地提醒的共同依据。只有新建可操作待决卡、主人可见且已提交的非空派派消息进入判定。按账号、会话和逻辑轮去重，卡优先，实时阻塞审批不等轮次结束。Redis 唤醒与数据库补扫共用行锁认领，发送前核实版本、有效期和会话。移动推送与桌面 SSE 分开记账，按 `notice_id` 幂等，TTL 3600 秒。摘要限安全派派名和固定本地化文案，点击进入 `skiff://bot/{bot}/session/{session}`。无推送服务时保留 SSE。

SSE 请求头 `X-Skiff-View: installation:scene:generation` 使用三个 32 位小写十六进制标识；`X-Skiff-Notification-Features` 可声明 `notice-v1` 以补收最近 30 秒的有效提醒。仅有效连接可续约。手机前台未锁屏，或 Web / 桌面窗口聚焦可见且最近 60 秒有交互，正在看同一会话才静默。静默的卡创建满两分钟仍待决时只补推手机一次。详见[四端契约](../docs/okf/services/工作台事件广播与通知服务.md#离线消息推送)。

环境：`PUSH_SERVICE_URL`（可空），`PUSH_APP_ID`（默认 skiff），鉴权优先 `PUSH_K8S_TOKEN_FILE`（SDK 热读轮换文件）、其次 `PUSH_APP_KEY`、再其次 `PUSH_SERVICE_TOKEN`。Compose 使用应用作用域固定的服务 Bearer Token。

设备端契约：持现有派派协作 OAuth2 Bearer（资源 `<origin>/api/skiff`，`skiff.access`），同源调用 `POST /push/v1/devices/register`、`POST /push/v1/devices/{deviceId}/heartbeat?app_id=skiff`、`DELETE /push/v1/devices/{deviceId}?app_id=skiff`。注册携带 `app_id=skiff`、稳定设备 ID、platform/vendor/channel、push_token（`web_local` 可空）、sandbox、app_version、locale；身份由可信网关注入的 Identity subject 决定，客户端不传用户 ID。管理员使用运维台 Identity account Bearer 经 Core 的管理员代理访问 `/push/v1/admin/*`；写入需要 `admin:write`。四端已提供客户端 SDK 接入、退出注销及通知深链；设备心跳不再作为业务提醒的静默条件；真机送达需对应签名、厂商 SDK 和平台凭据。推送库独立于业务库基线。
