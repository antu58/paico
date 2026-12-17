# 派派协作（PaiCo）Go 服务：个人工作台 REST / WebSocket 契约

## 认证与部署

Gateway 统一对接 network-base OIDC 邮箱验证码登录。Identity 设置 `IDENTITY_AUTO_REGISTRATION_ENABLED=false`，管理员通过运维台「用户管理」或 `python3 deploy/local/register_user.py <email> [--name "..."]` 预开通邮箱；已开通用户收码登录，未知邮箱的验证码请求仅通用受理且不投递。开户脚本使用本机 Mailpit 和引导管理员，不输出令牌或验证码。请求持 `Authorization: Bearer <access_token>`（scope `skiff.access`）；Gateway 向 Go 透传真正的用户身份。首次访问 `GET /api/me` 返回 `{"subject":"usr_…","user_id":"32位十六进制ID","cloud_storage":{"bot_used_bytes":…,"worker_used_bytes":…,"used_bytes":…,"free_bytes":…,"quota_bytes":…}}`，事务内初始化默认派派、云电脑、系统技能与设备加入订阅（推荐技能不自动复制到个人库）。建档按首次认证请求的 `Accept-Language` 选择名称、简介与自我认知：中文为「艾拉 / 云电脑 / 默认」，其他语言为「Ella / Cloud Computer / Default」，无有效语言头时采用部署默认语言。新账号同时收到一条艾拉的未读欢迎会话：按 `X-Skiff-Client`（desktop、ios、android、web，缺省或无效按 web）提示其他设备如何配合，并邀请主人选择是否引导。客户端来源仅用于文案。再次登录不重写资料，已关闭或删除的欢迎会话也不会重建。每位用户独立。HTTP 200/201/202 为 JSON，204 无正文；错误返回 `code`、本地化 `message` 和兼容 `error`，没有业务码时使用 `HTTP_<状态码>`。401 未登录、403 无权限、404 不存在、409 冲突、413 云空间不足、400 参数无效、503 模型或服务不可用。

除 `/api/me`、内部工具与 WebSocket 外，以下 REST 路径统一前缀 **`/api/v1`**。资源 ID 为服务端生成 32 位十六进制，设备 ID 为设备声明的 1–64 位字母数字、下划线或横线，云节点固定 `cloud`。列表默认 JSON 数组，明确标明 `{items:[…]}` 的例外。PATCH 只更新提供字段；可空关联用 JSON null。完整操作列表可执行 `go run ./server contract` 获取 Gateway 合同。

## Core 接单与恢复

迁移后用独立 PostgreSQL 连接获取会话锁 `4075141`，与平台配置更新的事务锁 `4075140` 分离。切换版本先停止在用 Core，避免两个实例同时接单。等待上限由 `CORE_LOCK_WAIT` 控制，默认 30 秒。持锁后才恢复运行状态、启动消费者并接单。每秒检查锁，连接失效或失锁时停止接单并关闭服务。HTTP 开始监听后并发校验项目记忆投影，失败账号稍后重试。设备成功后异步合并派派偏好，写前核对最新完成记录。

排查异步失败时，在 Core、Runtime、云电脑和通知服务的标准日志中按 `event`、`class` 和关联 ID 定位，再核对 `attempt`、`elapsed_ms`。区分存储繁忙、超额、服务不可用、模型超时、空答复及会话失效；不记录正文、凭据、租约值或物理路径。

前台队列按账号轮转，每账号最多占用一个后台领取槽位，同一会话保持顺序。轮次每 20 秒续期，90 秒未续期后由回收器核对轮次和回复记录。模型生成完成后按固定消息 ID 查重并至多尝试四次写库，不自动重跑模型。协作与设备回执失败后间隔 2、4 秒重试；用尽次数或引擎不可用时，设备回执按真实终态和脱敏摘要兜底。每 10 秒检查最多 32 条超龄设备终态监听（`WORKER_RECEIPT_RECONCILE_AGE` 默认 45 秒），按原事实 ID 复用同一路由事务。已消费但仍残留的监听仅告警。

## 工作台快照

设备连接、回调凭据和按账号的文件写入分别加锁。附件远端分块传输期间释放数据库事务。个人记忆写入在事务前核算一次目录用量，按文件增量校验并上报。Resource 暂不可用时，工作台与设备读取可复用最近用量，新增写入仍须通过额度检查。

`GET /api/v1/workspace` 返回当前用户的完整工作台快照，含 `cursor`、`bots`、`projects`、`groups`、`skills`、`nodes`、`items`、`tasks`、`activities`、`workers`、`sessions`、`notifications`、`schedules` 与 `schedule_limits`。各资源列表为数组。`Bot` 附带 `connectors` 和 `skill_ids:string[]`，记忆正文按需读取 `GET /api/v1/bots/{id}/memory`。任务由顶层 `tasks` 按 `project_id` 关联，项目的 `active_tasks` 只投影活跃设备执行；Skill 附带最新版本 `content`；Session 附带 `messages`（按时间排序）、`worker_ids`、`workers`、`draft_attachments`；Connector 附带 `bindings`（含有效状态）、`configured` 与 `status`，不返回凭据。节点结构与 GET /nodes 一致。首次加载、账号切换或游标失效时使用全量接口；平时按下文增量同步。单资源 CRUD 与消息历史接口保持独立。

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

模型使用[按轮裁剪的六个入口](../runtime/bot-runtime/README.md#mcp-工具契约)。下文 `域.动作` 是已注册的公开动作键。`find_actions` 在本地按本轮授权发现独立 Schema；其余入口都经 `/internal/tools/use_action` 传 `{action,input}`。Core 用[共用合同](../runtime/bot-runtime/actions/catalog.json)拒绝未知键、字段、类型和无效组合，解析账号内名称，再进入原有业务处理器。下表使用兼容回调字段，模型侧用 `activity`、`device`、`pai` 等公开词汇。

Core 用 [tool_policy.go](tool_policy.go) 的唯一策略表 `policyMatrix` 生成本轮 `allowed_tools: string[]`（后端操作名）。Runtime 按此白名单投影 MCP 工具及动作，缺失或格式错误时不开放工具。Core 回调再按同一策略校验，并复核资源归属与轮次租约。`has_connectors` 和 `has_received_collaborations` 是策略输入，不能单独授权。

## 派派个人记忆

主人工作台与后台整理加载派派自己的只读 `MEMORY.md`。普通对话和兼容工具对话共用同一记忆视图。主人长期偏好和派派经验写在个人索引，项目共享事实写入 `projects.context_note`。项目编号区块、最近设备和跳过位置行由 Core 维护。主题正文按需读取。

| Core 记忆接口 | 契约 |
| --- | --- |
| `save_memory` | 主人直发轮次提交记忆要点：`note` 必填，首页事实最多 400 个 Unicode 码点，专题每篇最多 64 KiB；`action` 为 `remember`（默认）、`update` 或 `forget`；`topic` 可选主题 slug，`old_text` 在专题内精确替换。同步返回 `{saved,async:false,queued:false,save_id,status,topic,count,summary,id?,rev?}`，重放相同写入返回原 ID 与 `noop`，不重复变更。 |
| `remember_fact` | `fact` 必填。保留传入的有效日期，缺省按个人时区（回退部署时区）当日将单行事实置顶，忽略日期、空白及英文大小写去重，无变化返回 `deduplicated:true`。可用 `topic,detail` 追加日期小节，后台 `replace_topic:true` 仅适用于原稿不超过 400 字节且未锁定的短主题，覆盖前写入月度归档。新主题省略正文时使用事实本身。索引自动关联主题。 |
| `demote_fact` | `fact` 或非空 `facts` 数组精确匹配个人原行或去日期文本，批量无损移入 `topic`，保留原日期；任一行无匹配或不唯一则整批不改。目标不能是 `archive` 或 `archive-*`。无现有指针时自动添加；`keep_pointer:true` 可保留一条简短指针。 |
| `forget_fact` | `fact` 精确匹配整行或完整去日期文本，子串只用于多条候选提示。`matched:0` 表示未命中，多条返回 `matched,candidates` 等待选择。后台整理退役与 `replacement` 更正写入冷归档；与主人主动 `save_memory` 撤回分开。传 `topic` 和 `delete_topic:true` 或 `archive_to:"archive"` 退役主题（均留档），并移除或改写相关索引指针。归档卷只读。 |
| `list_memory_topics` | 按更新时间倒序返回 `topics`，`offset` 分页，归档除外。 |
| `update_session_title` | 仅后台整理且来源会话符合当轮列表时开放；参数 `session_id,title`，标题 1–60 字，建议 6–18 字简洁概括主题。 |
| `read_memory_index` | 默认返回 `MEMORY.md` 热索引和专题目录；`scope=all_current` 或 `query` 按 `offset` 查询全部有效条目，每页 20 项；受当前轮次的私人记忆权限约束 |
| `read_memory_topic` | `topic` 单独使用返回小节目录；`query` 返回命中摘录，`section_id` 取单节。每页最多 12 节，按 `next_offset` 续查，快照与版本不一致返回 409。 |

`MEMORY.md` 个人区按新到旧加载，最多 150 条、24 KiB；更早条目可按需检索，受管区内联上限 8 KiB。每条新增事实最多 400 个 Unicode 码点。主题名匹配 `^[a-z0-9][a-z0-9_-]{0,47}$`，不限篇数、每篇最多 64 KiB。按个人时区（回退部署时区）当前月写入 `memory/archive-YYYY-MM.md`，满卷续写 `-2.md`、`-3.md`；旧卷和新卷都不参与常规检索或读取。配额不足返回 HTTP 413 和 `CLOUD_STORAGE_QUOTA_EXCEEDED`。公测期个人记忆保留正常工程绝对路径、接口路径和技术约定原文，按需保存脱敏凭据字段、密钥与令牌；拒绝 NUL、平台受管标记、当前轮次回调凭据、服务端运行密钥和私有根目录，写入、摘录及摘要脱敏已知运行时值与配置中的确切服务凭据值。禁止主动保存真实凭据。设备用途短备注、账户检索及外部渠道各自执行独立的凭据保护契约。原子文件替换与派派用量上报、增量摘要和工作台事件由同一写入流程协调。

主人工作台直发可读写个人记忆。主人来源的设备结果、内部协作和有效定时执行可核实索引、阅读专题并用 `memory(op=add)` 追加事实。Core 复核账号、派派、活跃会话、队列或定时认领；设备发起原话用来核实保存条件，不要求存在额外的派发回单。失败或取消默认返回 `rejected`、`reason:"insufficient_evidence"`。仅失败且原派发指令单独明确允许记录故障教训时例外；授权在设备活动创建时固定，保存时再次核对原文；重试短句、后续发言或设备输出不算授权。授权限于完整肯定句（如“请记录失败教训。”或“Save failure lessons”），否定或附加条件不授予例外。

直发、定时和协作来信轮在输入消息的 `queue_input.memory_devices` 绑定活动 ID；设备和协作回执轮没有用户输入消息，绑定在当前认领的队列行。派发、消费终态监听或未认领回执与绑定同事务提交，不能唯一定位本轮输入则回滚。`save_memory` 按账号、派派和会话逐项核实回执本身及本轮新增关联；缺失、未决、取消或未获授权的失败均拒绝。未消费的其他回执不影响独立成功回执。拒绝时记录设备状态，不占用后续成功的保存键。

设备关联轮仅为主人直发的独立、无条件偏好单句保留追加例外。原话须明确要求记住，事实须逐字匹配限定声明（如“请记住我喜欢喝茶。”）；条件、否定、括号、混合指令和不确定表达均不豁免，也不能借此更正、遗忘或写专题。没有设备关联的普通直发不受这项句式限制。

常驻 `memory` 支持 `find/add/update/forget`。`find` 可取专题目录、用 `query` 查所有有效条目或按 `topic` 定向查阅。独立 `memory_upkeep` 租约允许后台整理。原通道、只读项目和转达不加载私人记忆。受控入口轮次按授权隔离受众和原生历史；只有经校验的本人独占入口可按本人请求长期写入。

按需保存由 Core 在用户写锁和存储租约内执行。事实按日期置顶；有 `topic` 时先写主题正文，再维护首页短索引。`update` 用 `previous` 精确匹配完整旧事实，`forget` 用 `note` 精确匹配旧事实。专题局部替换允许单节内的唯一 `old_text` 匹配。按版本更正或撤回使用 `read_memory_topic` 返回的 `section_id` 或 `entry_id` 和 `expected_revision`，冲突返回 409 及当前修订号。`memory_revisions` 按条目保留单一 current 版本，被替换或撤回的旧内容登记规范化指纹，重新记入要求更晚的主人明确原话。逻辑遗忘不删除既有审计和备份。普通直发不自动锁定，明确锁定的条目不可由后台改动。主动保存与后台整理开关独立。`bot_memory_save_requests` 同事务记录脱敏依据与终态，只有实际变更写入 `bot_memory_events`。新请求不进入整理队列，不调用第二个模型；仅升级前未完成的请求继续按旧租约处理。

定期整理校验个人正文摘要。受管区单独变化不影响整理。个人正文已更新时，允许重新去重后追加，拒绝更正、删除、降级和整篇覆盖。每轮退役上限为 `max(1, floor(启动个人条数/4))`。先同步归档及主题，再原子替换首页，最后移除旧主题。提交确认丢失时核对变更记录再决定是否恢复文件，加载缺失主题时显示暂不可用。

`bot_memory_events` 每派派保留最近 100 条。`memory_seen_seq` 与检查点随正式回复提交，事件摘要不作为模型补丁。首次全量投影热层；原生历史、受众、模型、代次与已确认检查点都匹配时，只发送热层变化，无变化不传正文。历史缺失、压缩、游标缺口、逻辑遗忘或不可靠恢复均重建。详见[运行时](../runtime/bot-runtime/README.md#个人记忆)。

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

定期复盘以最近一次已到达的每日指定小时为窗口起点。派派最近复盘早于窗口（或从未复盘）且存在未消费的可信主人对话或最近 30 天的结项、取消摘要时，空闲巡检自动认领并补跑；个人区达到压力阈值且冷却期结束也可提前整理。同一压力指纹没有新资料时不重复整理。任一前台活动轮次或按需记忆保存占用该派派时延后检查。任务事件按代次取最多 16 条、4 KiB 摘要，成功时推进独立游标，不写日志文件。对话只采样可靠主人直发的已发送消息及对应回复，热索引、主题预览与摘录合计目标为 48 KiB，受管区较大时仍保留对话证据空间，按时间从最早未处理的消息开始，时间戳相同的消息同组处理，仅推进实际纳入的游标。后台回复不进入会话；复盘成功推进 `last_memory_upkeep_at` 与 `last_memory_upkeep_message_at`，调用失败后退避。定期复盘按实际纳入摘录的最新主人消息所属会话选择模型，无有效来源配置时依次使用派派和平台默认。后台整理可顺手优化关联会话的泛化标题；`PATCH /api/v1/sessions/{id}`（兼容 `/state`）手动改名在事务内设置 `title_customized=true`，后台工具仅能修改认领时列出的当前账户和派派的未删除会话，并在写入时再次确认未手动改名与租约有效。自动改名不改变标记，经现有 session.updated/SSE 增量同步。旧基线无法追溯是否手动改名，升级保护已有使用或编辑历史的标题，仅原始空壳和升级后未手动改名的会话参与优化。定期复盘不新增会话消息；按需保存的状态见下文 [SSE 事件契约](#派派个人记忆保存轻提示)。

Core 使用 `BOT_RUNTIME_URL`（默认 `http://skiff-bot-runtime:8090`）与 `BOT_RUNTIME_SECRET` 调用独立的派派运行时。每轮指定外部 CLI，模型能力来自对应探针。

## 云端模型与受控登录

开源默认 `user_managed_models=true`（`user_cli`）。工作台全量和增量的 `cloud_setup` 决定是否引导。主人通过 `GET /api/v1/cloud/agents` 读取服务器已安装的 CLI，受控登录后按个人目录一次提交 `PATCH /api/v1/cloud/preferences` 的 `chat`、`exec` 和 `complete_onboarding:true`。普通查询只读登录文件和缓存；`?engine=codex` 等参数只刷新目标引擎，保存只校验所选引擎。入库和执行不预扫 CLI；未完成引导或任一引擎缺失时聊天与云电脑派工返回 409 `CLOUD_AGENT_SETUP_REQUIRED`。删除最后一个登录须显式确认；个人登录不依赖平台开放策略，保留云空间计量与配额。完整路径、字段、状态、错误和跨端同步见[云端模型与受控登录](../docs/okf/services/云端模型与受控登录.md)。

`SKIFF_CLOUD_AUTH_MODE` 仅初始化未配置的部署，默认 `user_cli`。首次启动指定 `platform_managed` 但模型不可用时保持个人模式；之后以 `platform_settings` 的持久开关和双模型为准。关闭用户自管前须同时有可用的对话、执行目标。统一模式保护正在使用的模型与云端智能体，拒绝切空（409 `PLATFORM_MODEL_REQUIRED`），普通用户无需引导。

新库使用 `migrations/001_initial.sql`。运行服务前校验基线摘要。`users.cloud_preferences` 只存偏好与确认标记，`workers.auth_kind` 固定任务来源。登录材料仅保存在[专用卷](../runtime/bot-runtime/README.md#用户登录目录与安装)。

## 云电脑外部智能体

基线 `001_initial.sql` 定义平台级开关 `platform_cloud_agents`，平台的 Codex、Claude Code、Gemini CLI、Agy、ZCode、GitHub Copilot CLI、Cursor CLI、Kimi Code CLI 默认关闭。Core 启动时及每 60 秒向派派对话服务的 `/cloud-agents/probe` 读取对话引擎、模型和共享用量（`quota.scope="shared"`）。云 Worker 宿主通过节点连接独立上报本机 CLI 状态和模型。平台外部开关只约束统一模式的云电脑执行，派派对话使用独立的对话配置。

管理员接口（`/api/v1/admin/cloud-agents`，写操作需 `admin:write`）：

- GET：返回 `{scanned_at,runtime_reachable,agents,chat_defaults,exec_defaults,user_managed_models}`，外部引擎含平台开关、探测状态、模型能力及共享用量。
- POST `/rescan`：立即重新探测派派对话服务并重新应用平台策略。派派对话服务不可达时返回 `runtime_reachable:false`。
- PATCH `/{engine}`：显式 `{enabled:boolean}`；仅已安装且可用的外部引擎可以开放，否则 409 `CLOUD_AGENT_UNAVAILABLE`。
- DELETE `/{engine}`：不支持删除。

云节点的 `agents` 与 `default_worker_engine` 只投影执行选择，`set_device_defaults` 不能覆盖云模型。排队任务启动前检查模式、任务归属与所选引擎，个人模式与已保存的执行选择比对。个人电脑配置不受切换影响。


<a id="平台默认-bot-对话配置"></a>

## 平台默认派派对话配置

运维台 `/operations/#skiff-cloud-agents-panel` 分别设置平台默认对话和执行目标。`platform_settings` 的 `platform_chat_defaults`、`platform_exec_defaults` 均保存 `{engine,model,thinking}`；无配置时须选择已就绪的 CLI。管理员保存后热更新，只有统一模式采用这些配置。

同步执行时，登录失效、缺少二进制、模型不可用和额度不足分别返回 HTTP 409 `CLI_AUTH_REQUIRED`、`CLI_NOT_FOUND`、`CLI_MODEL_UNAVAILABLE`、`CLI_QUOTA_EXHAUSTED`。已异步入库的消息通过权威投影显示失败原因，不自动重试。

Agy 探测目录以家族 ID、干净显示名与独立思考档位呈现。Core 在当前对应探测目录存在且支持后缀档位时，将存量和提交的 `gemini-4-neon-high` 规范为 `gemini-4-neon` + `high`（显式指定的其他合法档位保持不变）；配置展示、后台目标解析和设备路由均使用规范化值，已有数据无需迁移。精确匹配仍上报原始 ID 的节点按原目录处理；非法模型/档位及权限校验保持独立。

| 接口 | 契约 |
| --- | --- |
| `GET /api/v1/admin/cloud-agents`、`POST /api/v1/admin/cloud-agents/rescan`、`PATCH /api/v1/admin/cloud-agents/{engine}` | 顶层新增 `chat_defaults:{engine,model,thinking,effective_engine,effective_model,effective_thinking,available}`，展示当前配置值（Agy 变体按目录规范化）和实际生效值。 |
| `PATCH /api/v1/admin/cloud-chat-defaults` | 管理员 `admin:write`；独立提交 `{"user_managed_models":true}`、`{"exec":{"engine":"codex","model":"","thinking":""}}` 或对话配置  `{"engine":"codex","model":"","thinking":""}`，engine 为 codex/claude/gemini/agy/zcode/copilot/cursor/kimi，省略或空模型/思考强度表示跟随默认。返回 200 与完整云端智能体目录；未认证 401、非管理员/缺写作用域 403、非法引擎/模型/思考 400、未就绪 409。 |
| `GET /api/v1/chat-resources` | 两种模式都返回 `agents` 数组、`user_managed_models` 和只读 `chat_defaults`，个人未选时默认配置为 null。 |
| `PATCH /api/v1/bots/{id}/chat-defaults` | 已认证用户固定返回 409 `CHAT_DEFAULTS_PLATFORM_MANAGED`（对话引擎与模型已由平台管理控制台统一配置）。 |
| `GET /api/v1/workspace`、`GET /api/v1/bots/{id}` | 保留 `Bot` 和会话的 chat_* 快照字段；各轮按当前模式解析对话目标。物理节点仍使用 default_worker_engine 与 agents[].model、thinking 配置设备任务。 |

外部引擎须运行时可达、已安装且就绪，空 model 跟随探针默认模型；空 thinking 使用探针默认值或模型支持的默认档位。显式模型须命中已上报的模型清单（外部引擎没有清单时允许指定），显式思考强度须为所选模型支持的档位。当前配置失效时返回 `SESSION_ENGINE_UNAVAILABLE`，不改选其他引擎、不暴露运行时诊断。

新派派、新会话保存配置快照；实际认领工作台、FIFO、重试、连接器 IM、跨派派协作或 Webhook 对话时，在会话行锁内重新解析有效目标。同引擎更新模型与思考强度，只复用当前受众的原生会话标识。跨引擎在原会话静默写入新引擎与模型，清空原生会话标识，有历史时递增代数并记录待交接（`DividerMessageID` 为空），空白会话无需交接。第一次实际生成前置同一受众最近 200 条已完成、脱敏的真实消息（背景段最多 96 KiB UTF-8；CLI 参数预算可进一步截断），成功落库后消费交接，失败或停止保留。管理员保存不修改任何在途轮次；下一次认领才切换，旧回复按认领时的代数完成，不污染新引擎。后台个人记忆整理优先从来源会话解析目标，临时轮次不修改来源会话、不参与会话交接。定时任务与业务事件的新会话继承执行派派配置（未设时用平台默认），已有定时会话沿用实际配置和原生历史。

静默切换随会话状态提交产生既有 `session.updated`；不写入 `role=system` / `engine_switch` 分割线消息。既有历史系统消息仍可读取，四端按现有 SSE 工作台增量替换会话，不需要轮询。四端派派信息和输入区分别保留派派资料及对话操作，隐藏派派模型设置、输入框模型标识及历史系统分割线；设备执行设置独立保留。

## 定时任务与业务事件订阅

用户改语言只切换内置技能的打包版本，保留挂载关系、个人副本和既有会话内容。推送服务与通知服务配套部署；无个人语言时，通知服务通过 `template_vars` 传入固定双语标题和正文，推送服务按设备挑选后才调用供应商，不下发备选文案。旧版推送服务不支持按设备选择。

新建任务按显式 `timezone`、个人偏好、部署默认依次选用时区，已保存任务不随偏好变化。夜间整理按个人时区或部署时区计算。

定时规则 `schedules.*` 维持原有主人授权、周期、配额、失败熔断和重叠防护。同派派在有效工作台会话创建的任务直接绑定当前 `scheduled_tasks.session_id`，跨派派或无来源保持空值；第一次执行或原会话删除后创建执行派派的新会话并持久绑定。绑定会话忙或有待处理消息/确认时保留待执行请求，不占全局并发槽；认领后的竞争也会短暂退回队列，空闲后在原会话执行。

执行时以 `executor_bot_id` 创建 `doing` 任务，永久编号随 `scheduled_task` 事件传入。会话消息记录规则、认领、发生 ID 和任务 ID。执行失败的进行中任务转 `needs-you`。单次自动重试和恢复复核原绑定、指令摘要及副作用，在同一任务上重试；证据缺失或已有写操作尝试时暂停，交主人核对。取消在账号锁内撤销对应单次重试并中断精确匹配的轮次，不停止独立设备进程。主人手动再运行和下个周期属于新的一次执行。

业务事件为普通派派提供自主可配置订阅：

| REST | Core 工具接口 |
| --- | --- |
| GET /bots/{id}/event-subscriptions | `list_event_subscriptions` |
| POST /bots/{id}/event-subscriptions | `create_event_subscription` |
| PATCH /bots/{id}/event-subscriptions/{subscriptionId} | `update_event_subscription` |
| DELETE /bots/{id}/event-subscriptions/{subscriptionId} | `delete_event_subscription` |

创建参数 `event_type`（`device.joined/device.offline/device.online`）、`filters?`（REST/Core 用 `filters.device_types` 和 `filters.node_ids`，公开 MCP 用 `filters.device_types` 和 `filters.device_ids`，不接受 `node_ids`；均为字符串数组，省略或空数组不限，条件 AND）、`instruction?`、`enabled?`；设备类型限定 desktop/server/ios/android/cloud。列表返回订阅、支持类型及筛选契约；修改允许部分字段，工具修改及删除用 `subscription_id`。REST 仅本人账户；MCP 增删改仅当前派派的有效主人工作台直发轮次，其他源头及派生链不可写。

普通派派默认无订阅；新账户艾拉预置 desktop 的 device.joined。订阅可正常编辑、停用、删除；重启不会恢复已删除订阅。WebSocket 首次携带初始探针时同事务原子设置 `agent_nodes.joined_notified_at` 并写入 `domain_event_outbox`；移动设备使用已认证在线登记。重连、重启不重复加入；硬删除后新登记可再次触发。上线/离线真实状态转换排队，按订阅与设备默认 5 分钟冷却（`DEVICE_EVENT_COOLDOWN`），持久记录冷却时间。

部署中，Core 在业务事务写入事实快照，Relay 在收到 JetStream PubAck 后标记 `published_at`，失败保留记录并退避重试。Core 内置 `server/eventrouter` 使用独立的 NATS 身份绑定唯一 durable；Inbox、监听消费与对话入队一并提交后唤醒本进程调度器并 ACK。不按账号或派派创建 Broker 资源，亦不经 `skiff-notification` 路由。仅未配置 `EVENT_NATS_URL` 时使用 PostgreSQL 本地路由。凭据、信封与重放边界见[业务事件传输合同](../docs/okf/services/业务事实投递.md)。

后台匹配同账号有效订阅，合并同一派派匹配指令，在普通会话持久排队；艾拉的桌面加入事件优先续接 15 分钟内仍打开、仅含初始欢迎消息的会话，其他情况新建会话，复用前台对话队列、正常模型、技能、工具授权和会话未读/SSE 同步。事件消息包含类型、设备名称、系统版本、已发现/已启用 Agent 概况与订阅指令；设备元数据作为资料，归因 `business_event`，不提升主人写权限。后续主人直接对话仍适用统一记忆与标题机制。`device-onboarding` 默认挂载给艾拉。`user-onboarding` 随初始化或内置技能刷新进入新老账号的个人库，默认不挂载给任何派派。主人同意后才挂载，完成或跳过引导即卸载；两者均为普通内置技能，不授予特殊执行或记忆权限。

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
| GET /projects；GET /projects/{id} | `id,user_id,code,name,description,group_id,created_at,context_note,bot_ids[],members[],node_relations[],tasks[],activities[],active_tasks[]`，`node_ids:[]`、`default_node_id:null` |
| POST /projects | `{name,description?,context_note?,group_id?,bot_ids?,member_relations?}`；201 Project，名称必填，不生成派派 |
| POST /projects/bootstrap | 同建项参数；返回 Project 及 `project_id,bot_id,session_id,text` |
| PATCH /projects/{id} | `{name?,description?,context_note?,group_id?,bot_ids?,link_bot_ids?,unlink_bot_ids?,member_relations?}`；200 Project |
| DELETE /projects/{id} | 204，标记关联派派记忆中的编号已删除，保留派派与会话；有活动 Worker 返回 409 ACTIVE_WORKERS_EXIST；有未完成任务（含计划中）返回 409，需先完成或取消。删除项目后已关闭任务解除关联，保留编号和历史 |
| GET /projects/{id}/nodes | 用途备注数组 `[{project_id,node_id,node_name,relation_description}]`；不参与设备路由 |
| PATCH /projects/{id}/nodes/{nodeId} | `{relation_description:"一句话"}`；200 返回备注行，空字符串清空备注，未有关系时 upsert |
| POST/DELETE /projects/{id}/nodes[/nodeId] | 410 PROJECT_NODES_REMOVED；不提供设备绑定/解绑式路由 |
| GET /project-groups；GET /project-groups/{id} | `id,user_id,code,name,description,created_at,updated_at,project_ids[],direct_bot_ids[],bot_ids[],members[],context_note`（聚合去重），`manager_bot_id:null` |
| POST /project-groups | `{name?,description?,context_note?,project_ids?,bot_ids?,member_relations?}`；201 Group；合并项目时可省略名称，空组名称必填 |
| POST /project-groups/bootstrap | 同参数；返回 Group 及 `group_id,bot_id,session_id,text` |
| PATCH /project-groups/{id} | `{name?,description?,context_note?,bot_ids?,link_bot_ids?,unlink_bot_ids?,member_relations?}`；派派关系为直接关联，项目通过 PATCH Project.group_id 移入移出 |
| DELETE /project-groups/{id} | 204；派派记忆标记已删除；子项目恢复独立 |
| GET /bots；GET /bots/{id} | 独立派派：`id,user_id,kind,role_kind,role_type,is_protected,name,summary,persona,avatar,avatar_file_id,avatar_filename,deleted_at,project_relations[]`；旧归属与配置字段不用于执行 |
| POST /bots | `{description}` 生成名称、简介和初始工作方式；也支持 `{name,summary?,persona?,avatar?,role_type?,project_id?}`；201 `Bot` |
| PATCH /bots/{id} | `{name?,summary?,persona?,avatar?}`；200 `Bot` |
| DELETE /bots/{id} | 204；艾拉受保护；存在活动 Worker 返回 409 ACTIVE_WORKERS_EXIST；未完成的任务须先完成或取消，否则 409；清理派派会话及关系，项目保留 |
| GET /bots/{id}/memory | `{content,content_hash}` |
| POST /bots/{id}/memory | `{content}`；追加记忆并返回内容/哈希 |
| PUT /bots/{id}/memory | `{content,content_hash,confirm:true}`；当前哈希匹配后创建备份 |
| GET /bots/{id}/collaborators?query=&role=&scope= | `{resolved_scope,items:[{bot_id,name,summary,kind,project_codes[]}]}` |

编号按账户及前缀原子递增，`P-001`、`PG-001` 分别独立编号；终身不可变、删除不复用。`members[]` 含 `bot_id,name,summary,relation_description,updated_at`（组聚合额外 `direct`，间接关系描述为空）；`member_relations[]` 写入/upsert `{bot_id,relation_description}`，可在关联时提供（1000 字内），`bot_ids` 为兼容的全量关系替换。派派 `project_relations[]` 含 `entity_id,kind,project_id,group_id,code,name,relation_description,updated_at`。`context_note` 自由 Markdown（1 MiB 内），不含密钥密码。关系保存在 `project_bots` 与 `project_group_bots`，项目与设备相互独立。旧建项字段 `bot_templates`,`custom_bots`,`node_ids` 不生成派派或关联设备。用户信任上下文提供工具身份。

| Core 会话工具接口 | 参数与行为 |
| --- | --- |
| `update_self_profile` | `name?`（1..60 字）、`summary?`（<=120 字）、`persona?`、`avatar?`（系统预设），至少一项；仅当前派派的自身资料 |
| `create_pai` | `name`（1..60 字）、`summary`（1..120 字）、`persona`（非空第一人称正文）、`role_type?`、`avatar?`、`project_id?`；仅艾拉的主人工作台直发写轮次，201 Bot |
| `lookup_projects` | `query?` 或 `code?`，项目及组的编号、名称、描述、共享信息、归属组与关联派派（含关系描述） |
| `create_project` | `name`（1..80 字）、`description?`、`context_note?`、`group_code?`、`link_self?`（默认 true）、`relation_description?` |
| `update_project` | `code` 或 `project_id`、`name?`、`description?`、`context_note?`、`relation_description?`（自身已有关系）；仅可编辑已关联项目，直接加入/离开返回 409 PROJECT_RELATION_CONFIRMATION_REQUIRED，提示调用 propose_project_relation |
| `propose_project_relation` | `action:link_existing/create_and_link/unlink`、`code?`、`name?`、`description?`、`context_note?`、`relation_description?`；只存当前会话提议，确认后执行 |

`POST /api/v1/sessions/{id}/project-relation`：`{task_id,activity_id,proposal_id,choice}`，choice 为 `link_existing`,`create_and_link`,`unlink`,`skip`，仅处理当前用户当前待确认会话提议；成功返回 `{session_id,code,entity_id,text}`，choice=skip/cancel 或 confirm:false 可取消；重复或过期确认 409。目标项目删除时确认自动失效并重算 needs_you，返回 409 PROJECT_RELATION_EXPIRED。消息 `question_card.kind=project-relation`，`relation={proposal_id,action,code?,existing_name?,name?,description?,context_note?,relation_description}`，`fields[0].options` 为允许选项。

项目变更通过受控 `MEMORY.md` 区块同步不变编号条目；解绑及删除写入非有效标记，普通记忆保留。事务事件通知所有客户端。

## 项目任务（Task）与动态（Activity）

`items` 是任务权威表，`project_id` 可空。闲聊和即时问答不建任务；派工、跨派派协作、主人决策或明确跟踪目标时创建或复用任务。一个会话可以并行推进多个任务。主人手建任务不发起对话或派工。关联、改挂、解除项目不改变任务编号。

任务按 `done_means` 验收，完成或取消可写 `completion_note`、`cancel_reason`。编辑、改挂和状态命令传入所见的 `expected_version`，版本冲突返回 409 和 `current_version`，客户端刷新后由主人核对。显式重开增加 `epoch`；`GET /tasks?task_code=T-001&after=0` 返回追加式 `task_events`，按 `seq` 续读。

`items.code` 由数据库序列 `task_number` 全局分配，从 T-001 递增，允许跳号，超过三位不截断；删除、取消、重开均不复用或重编号。以下任务路径的 `{id}` 可用任务 ID 或完整编号（大小写不敏感）。查询及工具以 `task_id` 或 `task_code` 定位，两者同时传必须一致，否则 400。编号须符合 `^[Tt]-[0-9]+$`，保留前导零。

| 方法/路径（均以 /api/v1 开头，需 skiff.access） | 请求和响应 |
| --- | --- |
| GET /tasks | 可选 `project_id,bot_id,session_id,task_id,task_code,status`；默认 active（所有未完成），in_progress 仅查 doing、needs-you 和历史 blocked，all 含历史；可单查 planned/todo/doing/needs-you/done/canceled/blocked，返回 `{tasks:[],activities:[]}` |
| GET /projects/{id}/tasks | 项目归属校验，同上（项目由路径指定） |
| POST /tasks（未关联）或 /projects/{id}/tasks | 主人新建 `{title,description?,status?,client_request_id?}`，默认 planned，也可 todo 或 doing；同账号同键重放返回同一任务，改变项目或内容返回 409；201 Task |
| PATCH /tasks/{id} | `{title?,description?,summary?,status?,project_id?}`；传项目 ID 关联或改挂，null 解除，省略不变；200 Task。标题必填时非空，标题、描述、摘要分别最多 120、8000、4000 个 Unicode 码点 |
| POST /tasks/{id}/start | planned 或 todo 置 doing，已 doing 时幂等，其余状态 409；不派工 |
| POST /tasks/{id}/complete | 可选 `{summary}`；200 Task，置 done 和 closed_at |
| POST /tasks/{id}/cancel | 可选 `{summary}`；200 Task，置 canceled 和 closed_at，响应 `has_active_workers` 标识尚在执行的设备动态；不停止设备进程 |
| POST /tasks/{id}/reopen | 可选 `{summary}`；200 权威 Task（含 `has_active_workers`），将已关闭任务置 doing，已 doing 时幂等返回；保留原任务及动态 |

Task 字段：`id,code,project_id,project_code,project_name,bot_id,bot_name,session_id,session_title,title,description,summary,status,done_means,version,epoch,completion_note,cancel_reason,last_activity_at,created_at,updated_at,closed_at,activities[]`。未完成状态为 planned（计划中）、todo、doing、needs-you、blocked；已关闭为 done、canceled。任务按更新时间倒序；默认查询不包含已关闭任务，历史可用 status=all/done/canceled。动态包括 `device_run,collaboration,needs_you` 三类，字段为 `id,activity_id,task_id,decision_kind,approval_id,expires_at,activity_type,status,summary,node_id,node_name,node_alias,target_bot_id,target_bot_name,updated_at,bot_id,session_id`；不适用字段为 null。每个父任务保留全部待决卡和最近 50 条其他动态。未关联项目时项目三字段为 null。取消后仍可用 status=canceled 查询关联动态及显式 worker 取消接口停止设备。

工作台顶层 `tasks[]` 含全部未完成任务，项目只聚合已关联任务。动态在 `tasks[].activities`，外层 `activities` 为空数组。项目的 `active_tasks[]`、`GET /projects/{id}/active-tasks` 和 Core `list_project_active_tasks` 只投影活跃 Worker。任务与动态变更通过 `task.updated` 或 `project.updated` 触发 SSE 增量同步。重开保留原 ID 和动态，清空 `closed_at`；结项、取消或重开都不隐式停止或重启设备进程。

| Core 任务接口 | 参数与约束 |
| --- | --- |
| list_project_tasks | `project_code?,project_id?,bot_id?,status?,session_id?,current_session_only?,task_id?,task_code?`；status 同 GET /tasks；`current_session_only:true` 使用当前授权会话，和显式 session_id 不一致返回 400。IM 和 Webhook 不授予此操作；只读项目仅返回绑定项目任务的 id、code 和 status |
| create_project_task | `project_code?,title,description?,summary?,status?`；201 Task，负责派派、会话来自当前 Core 授权；默认 doing，可选 planned 或 todo 排队 |
| update_project_task | `task_id` 或 `task_code`，另可给 `title,description,summary,status,project_code` 或 `unlink_project:true`；仅负责派派，blocked 只读，终态只能由主人通过 reopen 命令重开 |
| ask_project_task | `task_id` 或 `task_code`、`question`、可选 `options` 与 `expected_version`，返回带原卡活动的 Task |
| run_on_node / dispatch_worker | 可带 `task_id` 或 `task_code`；省略时优先沿用可信延续轮绑定的任务，否则新建。只能关联 doing，须先开始 |
| send_to_bot | `task_id` 或 `task_code` 关联本次协作的父任务（同样须先开始）；`target_task_id?` 定向到接单派派的原任务会话，可省略 `to_bot_id`；新单依次使用显式父任务、定向任务，作为父任务必须处于 doing；两者都没有才创建任务；`expect_reply?` 默认为 `true`，单向交办传 `false` |
| forward_to_session / route_to_active_task_session | `target_task_id?` 或原 `target_session_id/target_worker_id`；转达给同派派另一原会话，父任务活跃即可命中，无需活跃 Worker |

IM 和 Webhook 统一使用 [入口信任](../docs/okf/integrations/连接器与飞书机器人.md#入口信任)。旧 `auto_dispatch`、`analyze_only` 以及未知值均为 `require_approval`：一请求一主人会话，原卡批准前不运行派派。`bot_judged` 可读合规记忆、回答或提问；`full_trust` 仅限已验证的本人私聊。批准与本人独占入口可在所绑定的任务、代次和时限内开展工作。原地址与策略版本复验通过才回发公开终态，不把内部消息作为外发正文。

### 会话决策

三类动态共用 `task_id + activity_id`。主人决策取 `session_messages.id`，派派间协作取 `bot_collaborations.id`，设备执行取 `workers.id`。设备执行中的决策有独立消息 ID，不用 Worker ID 代替。客户端从原消息 `question_card` 取两个标识，执行确认也可从 `execution_route` 取同一对 ID。会话的 `needs_you` 是权威待办汇总，不是授权或卡片标识。

[activity_transitions.go](activity_transitions.go) 在账号锁与业务事务内同步执行、协作、原消息和会话待办；[session_pending.go](session_pending.go) 逐卡登记、锁定与结算。提议参数只保存在 Core 私有的 `session_messages.decision_payload`，结算写 `card_status` 并清空载荷。同一会话可有多张同类卡。独立决策可创建 `decision_only` 任务，满足条件时随卡关闭；单次执行、协作或决策不能自动关闭已有父任务。

带 `turn_id` 且 `task_write_allowed=true` 的 Codex `plain_chat` 轮次走 `app-server --stdio`。内部设备执行、记忆和任务动作免通用审批，仍受 Core 授权校验。中间决策卡不占正式回复槽。已提交的卡片可作为完整答复，正文可空。默认 `prompt` 下，需审批的操作由 Runtime 用本轮能力调用 `POST /internal/v1/approvals`，本地工具须另传 `action`、`args_digest` 和 `item_digest`。Core 绑定原轮次和卡片，按规范参数摘要原子消费一次；只保存摘要，不在卡片或日志中复制参数。外发另附连接器和目标会话 ID，展示目标名称，发送前复查绑定。其他引擎的可写工作台轮由 MCP 桥按实际动作发起审批。非本地工具审批仅传 `operation`（`command/file/permissions/tool`）、`target`（`workspace/network/external/skiff`）和等待秒数。`agent-approval` 卡保留原始枚举，`engine_name` 取本轮引擎。`full_auto` 不扩大 Core 业务权限。见 [Runtime 配置](../runtime/bot-runtime/README.md#交互审批)。

主人通过 `POST /api/v1/sessions/{id}/approvals/{approval_id}` 提交 `{task_id,activity_id,decision:"allow"|"deny"}`。Core 校验账号、活跃轮次、有效期和卡片，提交后唤醒原请求；重复或失效提交返回 409。有效期默认 150 秒且不超过轮次授权期限。若等锁跨过截止时间，Core 不建卡，直接向 Runtime 返回 HTTP 409 `APPROVAL_EXPIRED`；已建卡后超时则返回 `status:"expired"`。两种超时均终止轮次并撤销授权，原消息记录失败，同步对话返回 HTTP 409 `APPROVAL_EXPIRED`，已打开的 NDJSON 流用终止错误帧携带同一状态和代码。断连、停止或重启后不得续用审批。

Webhook 的 `bot.send` 入队返回 202，并非已送达。审批绑定账号、派派、连接器、目标 URL、HTTP 方法、签名头及凭据版本；队列内部 `_skiff_approval` 同时绑定脱敏后的规范载荷。消费者使用实际投递的配置快照复核，移除内部字段后才签名和发送。目标变化、载荷不符或旧记录缺少证明时不投递、不自动重试，写入待处理通知 `WEBHOOK_APPROVAL_REQUIRED`，须主人重新确认新发送。

## 对话式工作台配置

Core 签发 `root_origin`、`workspace_write_mode`（`direct/continuation/ingress/none`）与数据库认定的 `is_secretary`。设备和协作按持久化来源核实；主人设置的定时工作须匹配执行派派、会话、任务和有效认领时间，派生的设备及协作保持主人可信来源。缺证据的旧记录、外部消息和转达内容不能自行提升权限。

| 来源 | 可用工作台写操作（Core 独立复核，越权 403；MCP 同步隐藏） |
| --- | --- |
| `owner_workbench` 主人直发 | 任务、记忆、设备执行、协作、项目查询与维护、定时任务和事件订阅、搜索、连接器；危险操作由主人确认 |
| 主人来源的设备、跨派派协作或有效定时执行 | 管理自己的任务、核实与追加记忆、更新参与项目笔记 |
| `external_im/external_webhook/memory_upkeep/business_event` 及派生链 | 无工作台配置写权限 |
| 转达、无有效认领的定时来源 | 不授予工作台写权限 |

| Core 兼容业务处理器（非模型工具） | 参数与效果 |
| --- | --- |
| `list_skill_library` | `query?`，查询个人库已有技能和普通可挂载内置技能（不要求已挂载） |
| `read_skill` | `skill_id`，按账号读取个人库可见技能的当前版本和正文 |
| `mount_skill/unmount_skill` | `skill_id`，仅当前派派；挂载返回最新 name、description、version、content，当轮可用；移除挂载不删除库资产 |
| `create_skill/update_skill/delete_skill` | 创建：`name,content,description?,scope?`；修改：`skill_id` 与可选上述字段；删除：`skill_id`。独占/无人挂载的修改直接生效；任何删除或他人也挂载的修改返回 202 确认卡 |
| `install_recommended_skill` | 复制平台推荐到个人库，`mount_self:true` 可同步挂载自身；不接受其他派派身份 |
| `rename_device` | `node_id,alias` |
| `set_device_defaults` | `node_id,default_worker_engine?,engine?,model?,thinking?`，模型/思考可显式选择引擎，未选则使用设备默认值或唯一就绪引擎；仅影响后续新任务。云电脑返回 409 `CLOUD_AGENT_ADMIN_MANAGED` |
| `disable_device_agent` | `node_id,engine`；有 queued/running/waiting_user 任务返回 409，管理员管控拒绝；否则 202 确认卡，确认时再校验 |
| `rename_session/close_session` | `session_id?`（省略为当前会话）、改名需 `title`；仅当前派派的单条会话。关闭有在途任务、待确认、排队输入或其他正在生成的会话返回 409；当前轮请求关闭时仅在答复成功并重新确认空闲后设置 closed_at |
| `create_project_group/move_project_to_group` | 创建：`name,description?,context_note?`；移动：`project_code,group_code?`，省略/空组编号移出项目组 |
| `list_project_node_relations/update_project_node_relation` | `project_code` 查询；写入需 `node_id,relation_description`；200 Unicode 码点内、单行、拒绝凭据。项目必须为当前派派已关联项目（艾拉沿用账户项目访问范围） |

资料、技能挂载、设备配置和会话管理由客户端维护。模型工具不提供账号安全操作或后台整理开关。

### 艾拉创建派派

四端「新建派派」使用中英文固定前缀向受保护的艾拉提交主人直发委托。Core 核实原始消息，使用没有历史、记忆或工具的独立轮次草拟 `name/summary/persona`，在账户事务锁内再验身份和活跃输入，按来源消息去重。普通聊天回复不触发建档；其他来源、派派和通用模型回调无创建权限。

名称、完整简介（不拼接前缀、不截断）、第一人称工作方式分别保存于 `bots.name/summary/persona` 及 `SOUL.md`；缺省角色按 `inferRole` 推断（`secretary` 为保留角色），缺省头像分配首个未用普通预设，非法或艾拉专属 `mascot:ella` 返回 400。REST 建档的可选已有 `project_id` 必须属于当前账户，创建时关联项目并同步 `MEMORY.md`。与 REST 创建共用 `insertBot`，在建档短写入租约和账户事务锁内检查配额、挂载适用技能、创建文件；失败回滚新行及文件。事务触发器发布用户级 `bot.created`（关联项目另有 `project.updated`）并记录工作台 change log；客户端通过 SSE 驱动 delta 刷新侧栏，不轮询业务列表。

### 配置确认卡

配置确认与设备决策、引擎审批使用不同的卡片类型及接口，均须绑定[原决策消息](#会话决策)。

技能修改、删除及关停设备智能体的提议返回 `{status:"needs_you",proposal_id,question_card}`。卡片 `question_card.kind="workspace-action"`，`workspace_action={proposal_id,action,target_id,affected_members}`。仅通过 `POST /api/v1/sessions/{id}/workspace-action` 提交 `{task_id,activity_id,proposal_id,choice:"confirm"|"cancel"}`。

主人确认时在同一事务校验会话、指定卡片及提议、受影响派派/技能版本及设备在途执行，再执行；拒绝只取消；已变化的技能或目标令卡片失效（409 + expired），关停出现新的执行任务则 409 并保留待确认。响应 `{session_id,proposal_id,status:"confirmed"|"canceled"|"expired",text}`。重复确认 409；卡片随消息持久化，失败或重启不会丢失。SSE `question.updated` / `message.created` / `session.updated` 通知补同步，处理后重算 needs_you。四端均使用专用确认卡和端点，提供设备用途备注入口并保留历史卡终态。

<a id="成员档案与三层项目知识"></a>

### 派派档案与三层项目知识

创建、读取旧资料及修改名称/简介时，Core 原子刷新 `SOUL.md` 开头 `<!-- skiff:profile:start -->` 到 `<!-- skiff:profile:end -->` 的最新名称与自我介绍，保持下方自我认知和工作方式正文；明确编辑 persona 才替换正文。名称/简介实际变更推进 `bots.profile_seq`，既有会话下次生成时仅附固定的资料变更提示，成功后更新 `bot_sessions.profile_seen_seq`。最新名称与自定义简介通过单行 JSON 资料传入，不拼接进可信内核。新会话从当前序号起步，派派自己通过工具编辑的来源会话立即消费自己的变更。派派始终以第一人称「我」与主人交流，自身资料调整后自然说明新的介绍或工作方式。

项目共享 `context_note` 是共享 project.md；派派-项目职责是 `project_bots.relation_description`，单向同步派派记忆；设备-项目用途是 `project_nodes.relation_description`，通过项目 `node_relations[]`、GET/PATCH 及受控查询读取，不创建设备-项目长 Markdown 文件、不会影响执行路由。主人直发任务先核对已有项目；明确独立且无同名或疑似关联的项目直接 调用 `projects.create` 并传 `link_self:true`，归属不确定或发现多个候选工程先向主人确认。可信延续轮可更新参与项目的共享笔记和自身职责，提出关系确认仅限主人直发。派工优先从共享档案或个人记忆取目标设备的项目主目录，传入 `local_path`。

## 用户个人资料与自定义头像

Core 按登录用户托管个人资料，不改动 Identity 账号资料以及派派系统预设。以下接口均要求 Gateway 校验 `skiff.access`，且当前仅本人可读写（路径中的用户 ID 是 Core 的 `user_id`，不是 Identity subject）。

| 接口 | 契约 |
| --- | --- |
| `GET /api/v1/me/profile` | 返回 `user_id`、`avatar_url`、`avatar_sha256`、`avatar_updated_at`、`preferred_locale`、`preferred_timezone`、`default_locale`、`default_timezone`，无头像或偏好时对应字段为 null。 |
| `PATCH /api/v1/me/profile` | 本人更新 `preferred_locale`（BCP-47）、`preferred_timezone`（IANA），省略保留、null 清除。通过 `profile.updated` 同步。请求语言按有效 `Accept-Language`、个人偏好、部署默认依次选择；离线决策推送优先采用个人偏好；未指定时按推送设备登记语言选择，设备缺失语言则使用部署默认。 |
| `PUT /api/v1/me/avatar` | 单个 multipart `file` 或二进制 PNG/JPEG/WebP，原图 ≤2 MiB，宽高分别 ≤4096、≤16777216 像素；中心正方形裁切、最大 256×256，不放大，重新编码 PNG（≤512 KiB），剥离所有元数据。非法图像 400，超大请求 413；同规范化内容幂等返回当前 profile（200）。 |
| `DELETE /api/v1/me/avatar` | 清空头像并返还 profile（200）；重复清空幂等；客户端恢复文字头像。 |
| `GET/HEAD /api/v1/users/{userId}/avatar/{sha256}` | 只接受本人当前 64 位小写 SHA-256 指纹；其他用户、旧指纹、无头像返回 404。鉴权及当前指纹校验后读取 Core 代理；`Cache-Control: private, max-age=31536000, immutable`、`Vary: Authorization`、带引号 ETag、`If-None-Match` 匹配 304、`nosniff`、`Content-Security-Policy: sandbox`。HEAD 无正文。 |

`user_profiles` 为独立资料表，保存文件身份、规范化指纹、MIME 与时间。专属 workload `skiff-user-avatars` 使用既有 OAuth2 File Platform control/data 面，在独立 namespace `skiff-user-avatars` 完成分片校验及永久 retain（holder `user-avatar:<userId>:<sha256>`）。客户端从不接触文件 ID、内部地址或读取票据。Core LRU 最多 64 项/16 MiB，以账号及指纹为键，换图、删除后失效；命中仍校验当前资料，未命中才兑换私有短时读凭据并校验实际字节哈希。每账号单头像独立 512 KiB 上限，不计入项目/会话工作空间配额；旧对象清理未完成时不接收新的变更上传。

同一账户锁串行头像读写；上传声明后、永久保留前独立落下 `user_avatar_cleanup` 清理意图，资料提交时原子移除新对象意图，并由触发器持久记录旧对象。事务失败、换图、删除及 Core 账号级联删除均通过精确文件身份 release + delete；文件服务失败时保留意图供后台幂等重试，而不恢复已清空的资料。身份账号删除由 Identity 负责：后台仅针对有头像账号通过独立只读目录 workload（`identity.directory.read`）查询精确 subject，确认 `404 user_not_found` 后清空资料并清理对象；停用、退出登录、无权或服务异常均不视为删除，不触碰其他业务数据。

`profile.updated` 在资料事务内写入 outbox，使用 `resource_type=profile`、`resource_id=user_id`、payload.operation，仅发送本账号 SSE；`GET /api/v1/workspace` 总是含 `profile`，按游标的 delta 对应返回该对象（包括 null 头像字段）。四端 UI 接入及对其他用户的可读策略由后续阶段实现。

## 系统头像文件契约

`avatar` 为逻辑预设 ID `mascot:<id>`，24 个普通扁平派派头像及顺序以 [权威资产清单](../packages/flat-avatars/manifest.json) 为准，艾拉专属 `mascot:ella` 单列，新账号默认分配。目录返回 25 款，专属项标记 `exclusive_to: "ella"`；仅受保护默认派派可选择该 ID，普通派派提交该 ID 返回 400。新派派优先使用当前账号首个未用头像，用尽后按未删除派派数对 24 取模轮询。POST/PATCH 接受规范 ID 和 [20 个旧 ID 别名](../packages/soft-avatars/legacy-mapping.json)，写入时统一为规范 ID，非法值返回 400。派派同时保存 `avatar_file_id`（File Platform UUID）与 `avatar_filename`（`<id>-<64位小写sha256>.png`，如 `cloudlet-<sha256>.png`），不保存真实磁盘路径或签名 URL。

| 方法/路径 | 契约 |
| --- | --- |
| GET /bot-avatars | Bearer；24 条规范 ID，数组 `{id,file_id,filename,protected:true}`；创建/选择头像使用 |
| POST /bot-avatar-files/{fileId}/download | Bearer；200 `{url:"/api/v1/bot-avatar-content/<ticket>",expires_at,filename}`，短期只读下载票据，url 为 Gateway 相对路径 |
| GET /bot-avatar-content/{ticket} | 无需 Bearer，票据自身为短期读取能力；200 image/png（已留存的历史 PNG/WebP 可继续读取），最大 256 KiB，校验内容格式和 SHA-256，nosniff、sandbox、Cache-Control private,max-age=300；过期无效返回 403 |
| DELETE /bot-avatar-files/{fileId}；DELETE /bot-avatars/{id} | 403 或 405 AVATAR_PROTECTED；无公开写入或覆盖接口 |

客户端可按规范逻辑 ID 使用随应用打包的扁平派派资源；通过服务端下载时仅使用派派自身的 avatar_file_id 和 avatar_filename，按**文件名**查持久字节缓存，未命中才 POST 兑换随后 GET 图片并缓存，换头像后文件名自动变化。旧客户端若只接受 WebP，需升级到支持 PNG 和新 ID 的版本。

权威扁平资产位于 `packages/flat-avatars/`，服务端 256px PNG 种子位于 `server/assets/flat-bot-avatars/`（随 Go 服务嵌入，SHA-256 与权威包一致）。服务启动使用真实 network-base Identity client_credentials workload，通过私有 File Platform control/data API 初始化，按内容哈希与文件名查重、分片校验、完成批次并永久 retain。全部 25 张文件就绪后，单个事务统一回填所有派派（含软删除）的逻辑 ID 和文件引用，旧默认艾拉的 `mascot:cloudlet`、`mascot:A1` 与空/未知旧值升级为 `mascot:ella`，保留其他已选头像。通过现有 `platform_settings` 的 `ella_avatar_v1` 一次性标记保证重启不覆盖后来主动选回云朵的艾拉；普通派派未知旧 ID 回退 `mascot:cloudlet`。已正确的记录不重复更新，不改已部署数据库迁移；健康检查待回填完成才就绪。旧 3D PNG 和 WebP 永久留存，不进入可选目录。File Platform 只在 skiff-local 内网，控制面不开放用户路由，私有权限端点仅接受 file-service 内部凭据；系统头像初始化 workload 仅有 upload/retain 权限，禁止 manage/delete；没有释放系统持久绑定的用户接口。短期读取由 File Platform 签发 read credential，Go 只代理受保护的小型头像文件，客户端不会获得底层存储路径或长期权限。

协作者查找：caller 为路径中的 `bot_id`（派派 ID）；query 按名称、role 按名称/人设匹配，scope 默认自动晋升。所有独立派派按直接共同项目 project → 同组 project_group → 账户 global 自动晋升，显式 global 可跨项目查找。返回不变项目编号 project_codes；派派名称非全局唯一。共享项目 `read_only` 会话限定固定项目及允许的派派，禁止自动晋升，`devices.list` / `devices.list_agents` 返回 403。当前派派连接器的会话权限见[派派连接器](../docs/okf/integrations/连接器与飞书机器人.md)。

## 对话、提问卡片与执行路由

| 方法/路径 | 请求和响应 |
| --- | --- |
| GET /bots/{id}/sessions | `{items:BotSession[]}` |
| POST /bots/{id}/sessions | `{title?,session_id?}`；可用 32 位小写十六进制会话 ID 单飞准备首个附件上传的会话；201 创建、200 同账户同派派纯空壳复用，其他 ID 占用返回 409 `SESSION_ID_CONFLICT` |
| GET /sessions/{id}/messages | `{items:SessionMessage[],draft_attachments:Attachment[]}` |
| POST /sessions/{id}/read | 200 BotSession（清未读，保留 needs_you） |
| PATCH /sessions/{id}/state | `{title?,status?:"idle"|"running",has_unread?,needs_you?}`；状态按运行中的工作和原卡重算，打断使用 `POST /sessions/{id}/stop`；200 BotSession |
| DELETE /sessions/{id} | 204；同步清理会话所有附件底层对象，并发旧回复不会重建会话；存在活动 Worker 返回 409 ACTIVE_WORKERS_EXIST；须先完成或取消来源于此会话的未完成任务，否则 409 |
| POST /sessions/{id}/retry | `{message_id}`；按失败的原用户消息重新请求模型（含纯文本），复用已绑定附件，成功响应为 ChatReply；已成功重试返回已有回复，并发 409 |
| POST /bots/{id}/chat | `{message,session_id?,new_session_id?,client_message_id?,attachment_ids?:string[],local_files?:LocalFileRef[],delivery?:"queue"或"interrupt",execute?:boolean,node_id?,engine?,model?,thinking?}`；个人模式默认入队返回 200 `{session_id,message_id,queued,session,message}`；平台模式带键、懒创建或忙碌入队返回 202 同结构，无键空闲保留同步 200 ChatReply。指定 interrupt 则停止旧轮次并优先执行新消息，返回 202。`new_session_id` 与非空 `session_id` 互斥，首条消息事务创建并入队；同会话与非空 `client_message_id` 重放返回同一权威消息。省略两种会话 ID 时服务端自动分配 |
| POST /sessions/{id}/stop | 默认或 `scope:"turn"` 只停止生成，`cancel_queued:true` 可一并取消前台队列及附件。`scope:"all"` 同时停止当前轮次、取消前台队列和本会话未终态 Worker、清除监听与待处理回执、终止本会话接单；对要求回执的发单递归终止关联协作轮次和设备执行，保留目标会话中无关的工作。可选 `turn_id` 不匹配时不执行。200 `{session,stopped_turn_id,interrupted_message_id,canceled_queued,canceled_workers}`，无对应 ID 时返回空字符串。 |
| DELETE /sessions/{id}/queue/{messageId} | 取消仍为 queued 的用户消息，释放已绑定附件；成功 204，消息已开始执行返回 409、附件清理失败返回 503 可重试 |
| POST /sessions/{id}/queue/{messageId}/interrupt | 立即中止当前回复并优先认领指定 queued 消息，其它排队项仍按原顺序保留；202 `{session_id,message_id,queued:false,session,message}`，消息已开始执行返回 409 |
| POST /sessions/{id}/question | 410 `PROJECT_BOOTSTRAP_REMOVED`；项目关系确认使用 `/sessions/{id}/project-relation` |
| POST /sessions/{id}/worker-decision | `{task_id,activity_id,worker_id,question_id,option_id,custom_input?}`；仅处理本会话当前 `waiting_user` 问题，服务器核验设备归属、任务和原卡；已失效返回 409 |
| POST /sessions/{id}/group-question | GroupInput + `task_id,activity_id,confirm:true`；201 `{session_id,group_id,text}`；`confirm:false` 或 `cancel:true` 取消，200 `{session_id,text,canceled:true}` |
| GET /bots/{id}/execution-route?project_id=&node_id=&engine=&model=&thinking= | ExecutionRoute（账户内设备）；显式 node_id 也可匹配节点名 |
| POST /sessions/{id}/execution | `{task_id,activity_id,confirm:true,node_id?,local_path?}`；202 `{session_id,worker_id,text}`；实际提交前再次检查节点与 Agent，未就绪返回 409 并使原卡过期；新 `execution_route` 保留 `task_id`，须按新 `activity_id` 选择设备并确认；`confirm:false` 或 `cancel:true` 取消，200 `{session_id,text,canceled:true}` |
| POST /bots/{id}/workers | `{task,task_id?,task_code?,project_id?,node_id?,engine?,model?,thinking?,local_path?}`；202 `{worker_id,task_id,user_id,bot_id,project_id,node_id,engine,model?,thinking?}`；显式任务提交入口 |
| GET /workers；GET /workers/{id} | Worker 记录含 `user_id,id,task_id,bot_id,user_subject,session_id?,message_id?,project_id,node_id,engine,model,thinking,task,local_path,status,log_summary,created_at,updated_at,skills`；`log_summary` 仅保存终态答复或失败原因（最多 8 KiB），运行中为空 |
| POST /workers/{id}/cancel | 无需请求体；仅账户所有者。取消 queued/running/waiting_user Worker，200 `{worker_id,status:"canceled",session_id}`；已终态 409。同步取消未处理决策卡，在线物理节点补投取消命令，云端先中止运行，再异步回收运行文件。 |
| GET /workers/{id}/skills/{skill}/{version} | text/plain；X-Content-SHA256；仅活动任务当前设备所有者 |

BotSession: `id,user_id,bot_id,title,status,runtime_activity,active_turn_id,unread_count,has_unread,needs_you,last_read_at,last_message_at,last_message_preview,created_at,updated_at`。SessionMessage: `id,session_id,role:"user"|"assistant"|"system",content,thinking,created_at,attachments?:Attachment[],local_files:LocalFileRef[],question_card?,execution_route?,created_project_id?,created_group_id?,engine_switch?`（可空字段 JSON null）。会话及消息附带 `worker_ids:string[]` 与 `workers`；设备动态卡含 `id,activity_id,task_id,status,summary,error,updated_at`，执行状态为 `queued/running/waiting_user/succeeded/failed/canceled`。待决卡的 `card_status` 为 null，处理后按类型记录 `confirmed/canceled/expired/allowed/denied`。`needs_you` 汇总待决卡、待确认的设备执行、需回执且等待主人的协作单及关联待办事项。

工作台快照、会话增量及 `session.updated.payload` 提供 `runtime_activity`：`active_turn` 表示有活跃生成，`running_workers` 统计本会话排队、运行或等待确认的设备任务，`active_collaborations` 统计相同状态的接单和要求回执的发单，`pending_receipts` 包含未认领回执及已终态尚未路由的一次性监听，`queued_messages` 统计未开始取消的前台队列项。`running` 为上述任一项活跃，普通进行中任务不算运行。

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

`collaborations.send`（`POST /internal/tools/send_to_bot`）接受可选布尔值 `expect_reply`：新单默认 `true`，追加省略时沿用原值，显式传入时原子更新；`null` 等同省略，其他非布尔值返回 400。`false` 时成功或失败均更新原卡结果并解除下游依赖，但不新增原会话回执、不唤醒发起派派，也不因来信等待占用发起会话或阻塞其父协作。接单会话照常处理及提醒主人。

消息 `question_card.kind=bot-collaboration` 的 `collaboration` 对象包含目标派派、`target_session_id`、标题、状态、进度、结果和 `expect_reply`。新接单会话携带 `source_bot_id` 和 `collaboration_id`。待确认时从原卡进入接单会话。工作台增量中的 `collaborations` 是该账号此域的完整投影。变化触发 `collaboration.updated` 和相应会话或消息事件。

本人工作台会话可发起与查询协作。有活跃接单或本轮接单时可通过 `collaborations.reply` 提交结果；设备进度和终态使用任务动态与原会话回执。独立活动管理、转达和取消操作不向模型签发。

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

ExecutionRoute：`status` 为 ready/select_node/agent_unavailable/node_offline/cloud_agent_setup_required，含目标设备、引擎、模型、强度与提示。根据显式指定、唯一设备或最近成功设备选择；无匹配时请求确认。云电脑使用当前模式的 `exec_selection`；物理节点使用 `default_worker_engine` 和节点 Agent 配置。不读取派派或请求的遗留配置；不可用或离线时 options 返回可在线执行的目标设备，卡内改选后重新确认。`local_path` 是本次任务的设备目录提示，Core 按 POSIX 或 Windows 绝对路径语法核验，设备独立校验存在性与原生权限，并按原生项目主目录执行；云电脑保留沙箱隔离。

## Skills、Items、连接器

| 方法/路径 | 契约 |
| --- | --- |
| GET/POST /skills；GET/PATCH/DELETE /skills/{id} | Skill：`id,skill_id,user_id,name,description,scope,builtin,recommended_roles,tags,version,content_hash,source_type,source_ref,created_at`。POST name 必填，content 或 source_ref 二选一；scope bot/worker/both，PATCH 元信息或来源/正文；DELETE 已挂载时需 ?confirm=true，409 返回引用 bots |
| GET /skills/{id}/versions；GET /skills/{id}/versions/{version} | 版本列表（不含正文）/版本记录含 content；source_type manual/external |
| GET/POST /bots/{id}/skills；DELETE /bots/{id}/skills/{skill} | GET 当前挂载 Skill 列表；POST `{skill_id}`，DELETE 204 |
| POST /notifications/visibility | 本人 SSE 可见性租约。JSON 字段 `installation, scene, generation, seq, visible_session_id, idle_ms`；空会话撤销，成功或过时序号返回 204 |
| GET /notifications | 默认返回全部待处理通知与 `pending_count`；`status=all` 仅返回最近 100 条历史，计数仍指全部待处理通知 |
| POST /items；PATCH/DELETE /items/{id} | 写入 `items` 表，含 `id,code,project_id,title,description,status,decision,question_card,bot_id,session_id,summary,created_at,updated_at,closed_at`。POST 默认 `todo`；PATCH 提交 `decision` 时必须带匹配的 `task_id,activity_id`，失效返回 409；旧事项取消将原卡标记为 canceled、决定标记为 revoked。任务改挂或解绑使用 `PATCH /tasks/{id}`。DELETE 仅限独立旧事项，成功 204；已绑定派派、会话、来源轮次、决定或设备/协作记录的任务返回 409，请使用任务操作 |
| GET/POST /bots/{id}/connectors | 查询或创建派派名下的飞书、企业微信、Webhook 连接器 |
| PATCH/DELETE /bots/{id}/connectors/{connectorId} | 修改设置或删除连接器 |
| GET /bots/{id}/connectors/{connectorId}/status | 当前状态、最近测试时间与结果 |
| POST /bots/{id}/connectors/{connectorId}/test | IM 凭据或心跳、Webhook 出站投递或纯入站签名自检 |
| POST /bots/{id}/connectors/{connectorId}/rotate-secret | 轮换入站密钥并一次性返回明文 |
| POST /webhooks/inbound/{publicId} | 按来源协议验签、限流并受理外部事件 |
| POST /sessions/{id}/close | 关闭会话，保留历史，解除 IM 活跃窗口映射 |
| POST /bots/{id}/tool-chat | `{message,project_id?}`；无活动会话与逐次审批卡，仅签发只读工具；旧 `full` 仅表示主人读取范围，不开放配置、派发或其他写入 |

角色 Skill 池：推荐元数据 recommended_roles 和 tags 为字符串数组，角色 project_manager/group_manager/developer/design/product/qa/ops/growth/general 等。新派派依据角色、职责文本匹配自动挂载（内置与用户自有）；后续可手工调整，艾拉必挂建项 Skill。内置不可改删。Skill 内容版本不可变，Worker 按版本/hash 快照缓存。

接入字段、会话切换和主动推送契约见[派派连接器](../docs/okf/integrations/连接器与飞书机器人.md)。

## 统一设备节点与用户主动操作 v1

设备投影的 `name` 为原始上报名称，`alias` 为账户自定义别名（未设为空字符串）；所有派生展示名优先使用非空别名。派派工具 `devices.list` 的 `name` 为有效显示名，`original_name` 为上报名称，并返回 `alias`。

| 方法/路径 | 契约 |
| --- | --- |
| GET /nodes | Node[]：`user_id,node_id,name,alias,kind:"cloud"|"device",online,last_seen,created_at,device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,owned,engines:string[],agents:NodeAgent[],agent_probes?,tools?:DeviceTool[],default_worker_engine?,metrics?`；云电脑另含 `storage_used_bytes,storage_quota_bytes`，在线浏览器带 `ephemeral:true,device_type:"browser"`，四项远程能力均 false |
| POST /nodes/register-device | `{node_id,name,device_type:"desktop"|"server"|"ios"|"android",supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities?}`；200 Node，不含 engines/agents/owned；同账户同 ID 刷新上报名称且保留别名，桌面在线依 WS，移动 90s 未刷新显示离线 |
| PATCH /nodes/{nodeId} | `{alias?: string,default_worker_engine?: string|null}`；200 Node，两字段独立可选。别名 trim 后 0–60 Unicode 字，禁止控制字符及换行，空字符串清除；当前账户持久节点均可修改，临时浏览器不可修改。默认引擎 null/空字符串清空默认项，指定引擎必须是节点已登记且启用的 Agent，禁用或删除时重置。提交后发 `node.updated`，若有活动项目任务同时发 `project.updated`。 |
| DELETE /nodes/{nodeId} | 204；云节点保护，禁止删除有活动任务/传输的节点；允许在线硬删 |
| GET/POST /nodes/{nodeId}/agents；PATCH/DELETE /nodes/{nodeId}/agents/{agentId} | `{id,user_id,node_id,engine,name,enabled,auth_status,ready,model?,thinking?,quota?}`。物理节点每种引擎唯一，启用前检查节点在线、安装状态与就绪状态。模型与思考档位由探针提供，停用或删除时清空相关默认选择。云电脑反映当前执行选择。 |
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

[DeviceTool](../packages/protocol/device_tools.go) 仅含安装、登录、显示账号与能力信息。Core 清洗快照后写入既有 `agent_nodes.metrics.tools`，对外作为 `nodes[].tools` 返回，覆盖工作台全量与增量。实体电脑经注册、心跳和扫描更新，云电脑连接或收到 Runtime 内部完成通知时刷新。状态变化沿用 `node.updated`；挑战、授权链接和 CLI 输出不得进入数据库、事件或日志。

### 节点与 Agent 用量快照

重置卡操作仅限当前账户所有者、在线节点及已启用的 Codex Agent；通过对应连接的有界 RPC 执行，不保存卡片或凭据。节点失联、忙碌、不可用及超时分别返回 `CODEX_RESET_OFFLINE`、`CODEX_RESET_BUSY`、`CODEX_RESET_UNAVAILABLE`、`CODEX_RESET_TIMEOUT`。成功取得官方快照时更新现有 Agent 额度字段，发出 `node.agent.updated` 和 `node.updated` 事件；各客户端按需同步。

`GET /api/v1/nodes` 与 `GET /api/v1/workspace` 的 `nodes` 返回相同的可选字段（数值为 JSON number，时间为 RFC3339）。旧客户端及未升级 runner 可以忽略：

- `metrics?: {cpu_percent?, gpu_percent?, gpu_name?, gpu_memory_used_mb?, gpu_memory_total_mb?, disk_used_bytes?, disk_total_bytes?, memory_used_bytes?, memory_total_bytes?, scope?: "shared"|"user", sampled_at?}`。使用率 0–100；容量按字节（GPU 显存按 MiB）。desktop/server 每 30 秒随原有心跳采集 CPU、runner 状态目录所在分区容量与内存；Linux/Windows 可用 NVIDIA GPU 每 60 秒缓存查询最忙的卡。iOS/Android 与浏览器不返回硬件指标。云电脑不返回宿主机指标；个人云空间单列 `storage_used_bytes/storage_quota_bytes`（默认 5 GiB）。
- `agents[].quota?: {scope?: "shared"|"user",label?,windows?: [{name,group?,used_percent,resets_at?}],summary?,updated_at?}`。`group` 为可选模型分组名（去除首尾空白后不超过 128 字节），`name` 为窗口名，如 `7天窗口`；无分组则省略 `group`。旧快照中的 `模型分组 · 窗口名` 自动拆分。百分比表示已使用的额度，0 是有效测量值；到期窗口和未取得有效数据的 Agent 省略。Codex 每 60 秒从本机最新 rollout `rate_limits` 读取仍有效的窗口；Agy 每 5 分钟执行带 5 秒超时的 `agy usage`，按模型分组上报窗口并换算官方剩余比例为已用比例。其他 Agent 暂无已验证余额来源，保持无 `quota` 字段。

### WebSocket

- `GET /ws/node`：Bearer 认证，首消息 `{type:"register",user_id,node_id,name,engines:string[],detected_engines:string[],capabilities:{device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities}}`。user_id 必须与认证一致；响应 registered（user_id,node_id），heartbeat、dispatch（job）、retire_skill；Worker worker_running/worker_result、transfer_signal/transfer_status、terminal_*、desktop_* 详见 [协议结构](../packages/protocol/protocol.go)。注册与心跳的 detected_engines 是本机实时探测的五类外部引擎，`agent_probes:[{engine,found,runnable,reason?}]` 区分安装与执行适配器就绪（Agy/ZCode 须有本机审核过的参数），engines 是已启用且配置的执行能力；不自动写入手动 Agent 表。
- 按需扫描：个人电脑注册声明 `probe_agents_supported: true`；Core 向当前连接发送 `probe_agents_request`，按 32 位小写十六进制 `request_id` 等待 `probe_agents_result`，15 秒超时。成功结果需含 `detected_engines` 和 `agent_probes`（显式空数组表示无结果）；完整探测清单为权威，清洗后按连接代次、归属及消息顺序更新，不改变启用开关或云电脑管控。未匹配/过期的结果不落库，不传本机路径、命令参数或凭据。
- Worker 生命周期：节点启动执行发送 `worker_running`（Worker ID，续跑附命令和决定 ID），15 秒心跳附带 `active_worker_ids`（空数组表示当前无活跃 Worker，省略表示未声明活跃集）；服务端仅更新当前账户、节点及连接代次的运行记录存活时间。任务结束发送 `worker_result`（Worker ID、终态及 `log` 精炼摘要），服务端将摘要写入 `log_summary`；空成功摘要收敛为 failed。执行过程、工具调用与 stdout/stderr 留在节点本地，过程帧不落库、不广播。
- 按需实时进展：有 `worker_live_progress_supported` 注册能力且在线的在途 Worker 通过 `worker_progress_read` / `worker_progress_result` 按 RequestID 和 Worker ID 关联，5 秒内读取单次有界快照。成功返回 `live_source=node_live` 与 `live_progress`；离线、未声明能力、超时或节点无记录返回 `live_source=database`、当前状态、`log_summary` 和 `live_note`。终态直接读取数据库，不请求节点；响应前重新校验归属和终态。快照不写数据库、不发 SSE，不触发任务派发、续跑或取消。
- Worker 续跑与取消：物理节点的 `worker_resume` / `worker_cancel` 携带顶层 `command_id`、`decision_id` 和 `worker_id`。当前节点持久接单后返回匹配的 `worker_command_ack`，确认送达并剥离载荷；实际执行由 `worker_running` 或 `worker_question` 确认。断线或服务重启保留未开工续跑，已开工任务收敛为失败。重连先通过 `worker_reconcile` 对账本地排队命令（每批最多 256 项），服务端回 `worker_reconcile_result`，逐项返回 `proceed`（可继续）、`canceled`（已取消）或 `drop`（不再执行）；未 ACK 的有效续跑及取消命令仍会补投。
- 云节点与普通电脑共用派单、决策、取消及重连协议。节点支持进度消息时上报准备技能、启动和生成结果三个阶段。云端终态与删除动作登记清理请求，收到节点确认后移除请求。
- Worker 失联收敛：连续明确的活跃集合均缺少该 Worker、且距最后活动已满 45 秒时标记失败；节点 45 秒未收到心跳、断连或换代时关闭对应在途任务并记录简洁原因，但有未确认续跑命令的 Worker 保留可恢复状态。状态变化由事务 outbox 产生 `worker.updated`。
- `register` 和 `heartbeat` 可携带 `metrics` 与 `agent_quotas: { [engine]: quota | null }`（按已广播 engine 对应已启用的登记 Agent）；null 表示此次探测无有效额度并清除旧快照。15 秒保活不变，每隔一次心跳携带硬件快照，额度仅缓存刷新时上报。快照绑定账户、节点及当前连接代次并持久化；普通保活不覆盖已有数据。
- `GET /ws/terminal/{nodeId}` 和 `GET /ws/desktop/{nodeId}`：Bearer 或 query ticket（短效一次性、节点和类别绑定）。终端 JSON terminal_input/terminal_resize/terminal_close，回 terminal_output/terminal_close；data base64、rows/cols。桌面二进制 RFB/VNC，关闭连接回收会话。只允许登录用户持有、在线且声明能力的节点，最多每节点四个活动会话。

## 工作台事件广播与通知流（四端共用）

独立 Go 进程 `skiff-notification` 在内网监听 :8080，通过 network-base Gateway 的独立路由 `GET /notifications/stream` 对外服务，健康检查为容器内 `GET /healthz`（Redis 订阅和 PostgreSQL 均就绪才返回 200）。`skiff-server` 持有业务事实；Core 与 PostgreSQL 投影触发器在业务事务中写入精简变更信封，回滚不产生广播；outbox 分发器以 Redis Pub/Sub 频道 `skiff:workspace-events:v1` 发布已提交事件，成功后移除 outbox 行，错误重试。发布成功但删除前崩溃可能重发同一 ID。通知服务每实例一个 Redis 订阅，按精确 user_id 广播到该用户的每个 SSE 连接，慢客户端队列满会断开重同步。Redis 不保存可供客户端回放的历史。基线 `001_initial.sql` 定义的触发器在 outbox 插入时同事务写入精简 `workspace_change_log`，独立保留增量对账索引；不包含正文、凭据或完整事件载荷。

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

`memory.save.status` 为同账户瞬态 SSE，`resource_type:"session"`、`resource_id:session_id`，payload 为 `{bot_id,session_id,status,changed,count,summary}`。`saved` 表示变更已提交（`changed:true,count:1`）；`noop` 无变化，`rejected` 未满足条件（均为 `changed:false,count:0`），`summary` 给出短说明。旧批次兼容 `saving` 和 `idle`，定期复盘静默。

轻提示直接通过 Redis Pub/Sub 发布，不进入 `event_outbox`、增量索引或通知中心，不触发手机或桌面离线推送。记忆文件更新由持久变更和会话检查点同步。轻提示无离线回放，前端按会话短时展示即可。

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
| session.updated | session | 增改删、消息摘要、未读/已读/进行中/需要你；bot_id、status、has_unread、unread_count、needs_you |
| collaboration.updated | collaboration | 协作状态或进度更新，载荷为 `operation`、来源 `session_id` 与 `expect_reply`。 |
| message.created | message | 消息新增、状态/卡片修改或删除；operation、session_id、role（不广播正文） |
| attachment.updated | attachment | 上传、绑定、草稿/排队消息删除或级联清理；operation、session_id；补同步受影响会话与云空间 |
| cloud_storage.updated | workspace | 会话/派派/项目运行文件清理完成；重新读取云空间快照 |
| question.updated | session / item | 决策消息事件携带 `task_id,activity_id,status`，按原卡刷新；事项事件按事项重新读取 |
| transfer.updated / transfer.signal | transfer | 内存会话创建、状态、字节进度和信令可读；source_node_id、target_node_id、file_name、status、file_size、bytes_transferred |
| worker.updated / item.updated / skill.updated / connector.updated | worker / item / skill / connector | 工作台其他持久变更 |

持久化变更 payload 含 operation（insert/update/delete），不包含凭据、消息正文、文件系统路径或完整业务对象。多个行同事务变更可能产生多个事件；客户端合并失效通知并读取局部权威快照。对话临时分片是单独的显式启用事件，不属于持久化变更。

## 本机验证

公测定向验收使用 [scripts/beta-lifeline-smoke.mjs](../scripts/beta-lifeline-smoke.mjs) 和[运行说明](../scripts/README.md)，通过真实网关 REST/SSE 验证记忆、任务、原生项目归属、确认卡、停止生成和重连补偿；仅使用隔离测试账号及专用执行设备。

```sh
go test -race ./...
./deploy/local/up.sh
curl -fsS http://127.0.0.1:28130/__gateway/readyz
python3 deploy/local/verify.py
python3 deploy/local/verify_quota_registration.py # 隔离测试用户的管理员开户及空间配额
python3 deploy/local/verify_sessions.py
python3 deploy/local/verify_nodes.py
python3 deploy/local/verify_notifications.py
# 启动 remote-mode Vite preview（默认验收端口 5194）后：
python3 deploy/local/verify_notifications_browser.py
```

`verify_all.py` 将 API 验收脚本在同一进程执行，共享本机管理员会话；启动 preview 与 remote Web 服务后可加 `--browser` 检查所有浏览器流程。对话回归仅在配置测试 CLI 的隔离栈执行；通过 `SKIFF_PORT`、`SKIFF_MAIL_PORT`、`SKIFF_BACKEND_SUBNET`、`SKIFF_GATEWAY_IP` 和验收脚本的 `SKIFF_COMPOSE_PROJECT` 区分并行测试栈。新库由唯一基线 `server/migrations/001_initial.sql` 初始化，启动迁移以校验和确认已应用基线；见[基线校验](../deploy/dev/README.md#单基线数据库)。

附件回归使用 `node --test runtime/bot-runtime/attachments.test.mjs` 和 `go test ./server -run Attachment`。

`devices.list`（`project_id?,online_only?`） 仅返回当前账户执行节点精简字段，不含凭据、命令或目录。未绑定来源的兼容事项 `needs-you`/`blocked` 在派派会话生成决策消息，处理后重算需要你；共享项目只读工具禁止跨项目查找。


## 离线消息推送

`notification_intents` 是 App 和本地提醒的共同依据。只有新建可操作待决卡、主人可见且已提交的非空派派消息进入判定。按账号、会话和逻辑轮去重，卡优先，实时阻塞审批不等轮次结束。Redis 唤醒与数据库补扫共用行锁认领，发送前核实版本、有效期和会话。移动推送与桌面 SSE 分开记账，按 `notice_id` 幂等，TTL 3600 秒。摘要限安全派派名和固定本地化文案，点击进入 `skiff://bot/{bot}/session/{session}`。无推送服务时保留 SSE。

SSE 请求头 `X-Skiff-View: installation:scene:generation` 使用三个 32 位小写十六进制标识；`X-Skiff-Notification-Features` 可声明 `notice-v1` 以补收最近 30 秒的有效提醒。仅有效连接可续约。手机前台未锁屏，或 Web / 桌面窗口聚焦可见且最近 60 秒有交互，正在看同一会话才静默。静默的卡创建满两分钟仍待决时只补推手机一次。详见[四端契约](../docs/okf/services/工作台事件广播与通知服务.md#离线消息推送)。

环境：`PUSH_SERVICE_URL`（可空），`PUSH_APP_ID`（默认 skiff），鉴权优先 `PUSH_K8S_TOKEN_FILE`（SDK 热读轮换文件）、其次 `PUSH_APP_KEY`、再其次 `PUSH_SERVICE_TOKEN`。Compose 使用应用作用域固定的服务 Bearer Token。

设备端契约：持现有派派协作 OAuth2 Bearer（资源 `<origin>/api/skiff`，`skiff.access`），同源调用 `POST /push/v1/devices/register`、`POST /push/v1/devices/{deviceId}/heartbeat?app_id=skiff`、`DELETE /push/v1/devices/{deviceId}?app_id=skiff`。注册携带 `app_id=skiff`、稳定设备 ID、platform/vendor/channel、push_token（`web_local` 可空）、sandbox、app_version、locale；身份由可信网关注入的 Identity subject 决定，客户端不传用户 ID。管理员使用运维台 Identity account Bearer 经 Core 的管理员代理访问 `/push/v1/admin/*`；写入需要 `admin:write`。四端已提供客户端 SDK 接入、退出注销及通知深链；设备心跳不再作为业务提醒的静默条件；真机送达需对应签名、厂商 SDK 和平台凭据。推送库独立于业务库基线。
