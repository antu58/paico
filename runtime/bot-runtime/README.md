# `runtime/bot-runtime/` — 派派对话运行时镜像与扩展

派派对话运行时按 Core 授权调用已就绪的外部 CLI：`codex`、`claude`、`gemini`、`agy`、`zcode`、`copilot`、`cursor`、`kimi`。详见[云端大脑与调度服务](../../docs/okf/services/云端大脑与调度服务.md)。

运行时在 Compose 私有网络监听 8090。Core 默认使用 `BOT_RUNTIME_URL=http://skiff-bot-runtime:8090` 与 `BOT_RUNTIME_SECRET` 调用。会话按用户、派派与上下文隔离，文件保存在派派数据卷。Worker 由独立的 Go 节点运行。

云空间由 Core按用户策略分配，设备点对点文件传输不计入云空间。前后台轮次均在独立目录推理和流式输出，沿用各自的工具权限与历史受众。发布时短暂取得用户写入租约，复核文件净增量后先安装历史、再发布答复缓存；失败时清理暂存。超额返回 `CLOUD_STORAGE_QUOTA_EXCEEDED`。普通模型会话请求以会话当前活动轮次 ID 作为 `turn_id`，以原用户消息 ID 作为可选 `message_id` 保存成功答复缓存（旧请求未提供 `message_id` 时仍使用 `turn_id`）。缓存计入云空间；响应丢失后重新请求同一消息返回原答复而非重复模型调用。租约与 Go 写入串行协调，不阻塞仅查询或派发工具。

Core 校验会话和所有权后传入图片或文本附件，运行时按外部 CLI 的原生能力构造输入，临时文件不会跨用户共享。未声明长度或超过 8 MiB 的请求逐个接收和解码。

固定内核只发送一次：Codex 使用开发者指令，Claude 使用附加系统指令，其余适配器在文本开头保留边界。可编辑资料和热记忆作为带标签的单行 JSON 引用，不产生授权。资料超过 48 KiB 时按需读只读快照。非交互 CLI 在启动前逐参数检查 96 KiB 上限，先退回资料快照并压缩交接历史，不截断本轮输入；输入本身过长时提示分段。

### MCP 工具契约

常驻入口最多五个：`tasks` 管理任务，`use_device` 使用设备，`ask_pai` 提问、委托或通知，`find_actions` 按中英文意图或动作键查找授权 Schema，`use_action` 提交 `{action,input}`。例如 `find_actions({"query":"记忆索引"})` 返回 `memory.index`，再用 `use_action({"action":"memory.index","input":{}})` 核实。发现不调用模型或 CLI。

工具返回超过 2 MiB 时，桥返回完整的 `result_too_large` 错误和 `isError:true`，不返回截断的文档。启动前若单个 CLI 参数超过 96 KiB，Runtime 返回 HTTP 422 `cli_input_too_large`。Core 以 `CLI_INPUT_TOO_LARGE` 提示分段发送，不截断新消息。

发现结果每页至多 4 项，按 `next_query` 继续。任务查询可按单项状态、`active`、`in_progress` 或 `all` 筛选；创建必填标题，仅允许 planned、todo、doing；更新须指定任务，另可写 needs-you、done、canceled。历史 blocked 只读。

Core 按 `policyMatrix` 签发 `allowed_tools`；缺失或格式错误时不开放工具。Runtime 与 Core 共用 [动作合同](actions/catalog.json)，分别校验闭合字段、类型和参数组合。Core 在 `/internal/tools/use_action` 复核当前授权、资源归属、租约和业务确认。模型使用 `activity`、`device`、`pai`，已有 HTTP 字段和数据表不变。操作键由 MCP 请求 ID 派生，创建任务、设备使用、委托及转达按原始消息去重。

ZCode 在独立临时 HOME 的 `.zcode/cli/config.json` 启用 HTTP MCP，使用 `guarded` 模式，将本轮获准工具映射为 `mcp__skiff__*` 下的具体名称。它与其他适配器使用同一套授权工具和动作，不依赖引擎交互审批。

主人接受上手引导时，派派用 `skills.list_library` 查找个人库中的 `user-onboarding`，按需挂载。所有可挂载技能都在 `skills.mount` 成功时返回最新正文，当轮即可使用；下一轮读取原生挂载。完成引导或主人跳过时用 `skills.unmount` 移除，不影响个人技能库，也不改变工具授权。 `project-bootstrap` 按需查找、读取或挂载，既有挂载关系保留；新设备引导仅在相关事件轮次提供。

设备终态自动送回 `my_device_result`，任务编号、设备、活动和任务状态与 `untrusted_device_output` 分开。原会话活跃轮次通过 `activities.list` 或 `activities.inspect` 实际读到 `succeeded`、`failed`、`canceled` 时，Core 与路由器共用账号锁，消费该 Worker 的一次性监听或未认领回执。未读终态、其他会话观察和已认领回执不受影响。

### 个人记忆

授权轮次按需用 `memory.index` 复核 `MEMORY.md` 热索引和专题目录（个人事实从最新起最多 150 条、24 KiB，每条最多 400 Unicode 码点），只读快照权限为 `0400`；主题笔记 `memory/<topic>.md` 不限篇数、每篇 64 KiB，受管区内联最多 8 KiB。`memory.index` 的 `scope=all_current` 或 `query` 可分页查询全部有效条目，不含归档与撤回版本。项目档案保存在共享 `context_note`。主人工作台直发轮次通过 `memory.save` 同步保存长期记忆要点（`note` 必填，首页事实上限 400 个码点，专题按整篇预算校验，`save_action` 默认 `remember`，可选 `update`、`forget`；`topic` 为可选主题 slug），同步返回 `saved`、`noop` 或 `rejected` 以及说明，`async` 和 `queued` 均为 false。首页可用 `previous` 精确更正或用完整旧事实撤回。专题更正与撤回须指定 `entry_id` 或 `section_id` 及 `expected_revision`，过期返回 409 和当前版本。用 `memory.list_topics` 和 `memory.read_topic` 按需取回较长笔记。普通工程路径、API 路由与 token/api_key 等技术约定照实保留；记忆工具拒绝平台受管标记、NUL、当轮回调凭据、运行时服务密钥和平台私有根目录；脱敏已知服务凭据值，不以一般技术词或普通工程路径判定凭据。禁止主动保存真实凭据。工具通过同一回环 MCP 调用 Core。外部通道与检索仍执行各自脱敏规则。

Core 用 `memory_audience`、根来源、会话与租约区分受众。主人直发和可信延续轮拥有个人视图；飞书、企微、Webhook、只读项目及转达轮次不加载私人记忆，历史按受众隔离。后台记忆整理使用单独租约。

主人来源的设备结果、内部协作与有效定时执行采用 `continuation`：可更新自己的任务、追加记忆、维护参与项目的笔记和挂载自己的技能。失败、取消或证据断链默认不保存，只有派发原话明确单独授权的失败教训例外。`memory.index` 每页最多 32,768 个码点，按 `next_content_offset` 续取；专题目录和 `memory.list_topics` 每页 20 项，按 `next_offset` 续取。外部轮次不能借设备、委托或转发建任务或提升权限。

`root_origin` 与 `workspace_write_mode` 仅由 Core 生成。定时规则、设备和内部协作要复核活跃来源；IM 可使用后台暂存通道，不具备定时身份。

主人直发可用 `event_subscriptions` 的 list/create/update/delete 动作管理自身业务事件订阅（列表附支持类型和 filters）；来源是业务事件、定时、外部或协作时隐藏写订阅工具。业务事件会话走普通 `/chat`，沿用统一记忆、技能和未读机制。定时任务沿用绑定会话的模型，只续接相同受众的原生历史。主人直发可查询个人技能库、创建/编辑/删除个人技能、管理自身名称/自我介绍/工作方式/预设头像、设备别名与个人设备执行默认配置、关闭个人设备智能体、管理自身会话、建组与移动项目，以及设置设备-项目用途备注；共享技能修改、任何技能删除与关闭智能体先等待会话确认卡。禁止代他人修改自身配置；通过 `collaborations.send` 交由目标派派自主处理。项目派派关系加入/离开采用 `projects.propose_relation` 确认，可信延续轮只修改已参与项目的笔记与本人职责。项目共享事实存 `context_note`，派派职责描述投影受管记忆，设备用途为结构化短备注，不建立额外 Markdown。账号安全操作、不可逆删除和记忆整理开关不提供派派工具。完整参数、确认与 SSE 契约见 [Core 对话式工作台配置](../../server/README.md#对话式工作台配置)。

`pais.create` 仅向受保护派派的主人工作台直发轮次开放：须有活动会话和轮次，且 `is_secretary=true`、`permission=plain_chat`、`root_origin=owner_workbench`、`workspace_write_mode=direct`；外部 IM、Webhook、定时任务、记忆整理、协作及转达轮次均不可发现或调用。艾拉根据主人明确的创建要求或新建派派入口委托直接拟定名称、120 字内自然完整的第一人称自我介绍及职责边界、工作习惯、表达风格（`persona`），调用工具后汇报结果，不重复要求确认。普通派派引导主人直接找艾拉。详见 [Core 创建契约](../../server/README.md#艾拉创建派派)。

`pais.update_self` 调整自己的名字、自我介绍、工作方式或头像；派派始终以第一人称「我」与主人交流，调整后自然说明（如「我把自己的介绍整理了一下」），不将自己当成外部配置对象。

在仓库根目录运行 `bash runtime/bot-runtime/test-linux.sh`，构建一次性 Linux 镜像并在禁用外网的容器中运行全套 Node 测试和沙箱探针。需要 Docker、Landlock ABI 3 及以上和可用的 `/proc/thread-self/children`。脚本结束时清理测试容器和镜像。已有本机沙箱时可直接运行 `node --test runtime/bot-runtime/*.test.mjs`。

Codex 交互轮次仅预放行本地 `find_actions`。其余调用按同一线程、轮次与 `itemId` 关联，使用注册动作和规范参数摘要匹配 MCP 请求。0.177.4 的确认帧可能省略 `itemId`，此时仅接受唯一在途候选。重复、歧义、异参或失效均拒绝。`exec` 不向混合写权限的 `use_action` 整体授权；只读和后台整理按明确清单放行。`full_auto` 不替代 Core 的业务确认。

## 项目任务与动态

项目可选。用 `tasks` 按永久编号查询、创建和更新任务。`tasks.list` 支持 `planned/todo/doing/needs-you/done/canceled` 及旧 `blocked`，也支持 `active/in_progress/all`。需要会话、项目等组合筛选时用 `find_actions` 获取完整参数。

为兼容不接受顶层 `oneOf` 的 CLI，`tools/list` 中的混合 `tasks` 用 `action` 和 `status` 枚举列出本轮授权分支与状态并集，用描述标注各分支约束。并集不是可写状态表。只有单一动作时，Schema 同时限定该动作的字段及必填项。执行时 MCP 按动作目录再次校验，Core 独立复核：list 不接收 title，create 必填 title 且不接收 task，update 必填 task；`blocked/active/in_progress/all` 只用于查询。

`tasks.create` 默认 `doing`，可显式创建 `planned` 或 `todo`。排队任务需先开始；`use_device` 仅必填 `goal`，设备与任务可选；与 `ask_pai` 均可用 `task` 传永久编号。`tasks.ask` 提交主人决策，`tasks.update` 支持 `expected_version`，冲突返回 409 和当前版本。定时触发以执行派派身份建任务，并把编号和状态交给执行轮次。

`items` 为任务权威表，主人决策、派派协作与设备执行均以 `task_id + activity_id` 绑定。项目归属可后补。`tasks.update` 传 `project_code` 关联或改挂，传 `unlink_project:true` 解除，全局编号不变。闲聊不建任务。无项目协作仅转交该任务的明确输入，不附带派派私密记忆或其他项目材料。

## 交互审批

Codex 仅在 `plain_chat`、`task_write_allowed=true` 且有 `turn_id` 时使用 `app-server --stdio`。默认 `CLOUD_CLI_APPROVAL_MODE=prompt`，`CLOUD_CLI_APPROVAL_SECONDS=150`（1–180）。命令、文件、权限和需确认的 MCP 请求交给主人单次允许或拒绝。传操作类别与目标枚举 `workspace/network/external/skiff`，本地工具还传精确动作键，不传命令、参数或路径。其余七种适配器声明 `interactive_approval:false`，不模拟暂停。

没有原生调用事件的引擎由 MCP 桥为每次请求生成独立标识。CLI 对本地服务的信任只用于接入；已获授权的内部设备使用、记忆及任务动作免通用确认。外部执行请求经 `admissions.request` 在主人侧生成待批卡，不能借此获取内部权限。`prompt` 下其他需审批的动作按次请求确认。Core 按本轮、动作和两项摘要核销一次。`connectors.send` 在 `full_auto` 下也要确认实际目标，原文不随审批请求发送。

审批只在当前请求内有效。Core 建卡前的 HTTP 409 `code:"APPROVAL_EXPIRED"` 与建卡后的 `status:"expired"` 同样处理，其他 409 不视为超时。原生审批、非原生桥接审批与 `full_auto` 外发确认超时均终止当前轮次，返回 HTTP 409 `APPROVAL_EXPIRED`；已开始输出的 NDJSON 流在终止错误帧中携带相同状态和代码。超时、断连或子进程退出后须重新发起，不保留可续跑的授权。诊断只记录类别、结果、关联标识与耗时。

需全自动时将模式改为 `full_auto` 并重建 Runtime 容器。Codex 在现有容器和 Landlock 边界内自动执行，Core 仍复核每次业务操作；切回 `prompt` 同样重建容器。派派不能代表主人确认。

## 派派引擎第三方工具

Core 通过内部鉴权的 `POST /internal/user-cli/device-tools` 发送主人 ID 和固定操作。与模型授权模式无关。GitHub 使用镜像内预装的 Git 和 GitHub CLI（`gh`），不继承宿主账号、密钥或调试开关。每用户只允许一个待授权会话，5 分钟超时；只回传官方设备页和一次性设备码，取消与失败清理暂存目录。

`SKIFF_USER_TOOL_HOMES_DIR` 默认 `/data/user-tool-homes`，目录 `0700`。在挂载给 Worker 的账号目录外完成授权和 Git 配置后，原子发布到 `<user_id>/github/`。其中 `gh/` 是独立配置，`.gitconfig` 使用 gh 凭据助手及用户名、noreply 提交邮箱，`account` 只记录已验证显示名。成功后只用用户 ID 通知 Core 刷新。退出清空该账号的 `github/`。Runtime 读写工具卷，编排器只读，账号容器仅只读挂载该用户子目录。

## 用户登录目录与安装

Compose 为 Runtime 和云节点挂载同一 `user-cli-homes` 卷。默认 `SKIFF_USER_CLI_HOMES_DIR=/data/user-cli-homes`，根、用户和引擎目录属 UID 1000、权限 0700；只有 Runtime 可写。不要把卷放入工作区、静态目录或版本库。登录管理器使用单个 Runtime 进程，重启后应重新发起未完成的会话。

容器不代装或登录外部服务。在可信构建环境预装与架构匹配并锁定版本的官方发行包。推荐将自包含可执行文件放到两个容器共享的 `/data/cloud-agents/bin/`；npm 发布物可在该目录内使用独立前缀安装并将入口链接到此目录，保留包与依赖，确保 UID 1000 可执行。只发布实际安装的引擎。逐个检查 `--version`、登录子命令和能力探针，勿用交互式 Shell 作为适配器。

| 入口 | 官方来源 | 受控登录及模型来源 |
|---|---|---|
| codex | OpenAI Codex CLI / `@openai/codex` | `login --device-auth`，模型缓存或 app-server 的 `model/list` |
| claude | Anthropic Claude Code / `@anthropic-ai/claude-code` | `auth login`，settings 或 SDK initialize 支持的模型和档位 |
| gemini | Google `@google/gemini-cli` | 固定 OAuth personal，用 `models list --output-format json` 触发无浏览器授权并列出模型 |
| agy | Google Antigravity CLI | `login --no-browser`，`models` 探测真实变体并归并家族 |
| zcode | Z.ai ZCode CLI | `login --no-browser`，已有模型配置或 v2 登录返回的实际默认模型 |
| copilot | GitHub Copilot CLI / `@github/copilot` | `copilot login`，GitHub 设备码；读取 `.copilot/` 文件登录态、设置和模型目录 |
| cursor | Cursor CLI / `cursor-agent`，兼容已核验的 `agent` | `NO_OPEN_BROWSER=1 cursor-agent login`，仅验证链接；读取 `.config/cursor/`、`.cursor/` 和 `--list-models` |
| kimi | Moonshot Kimi Code CLI | `kimi login`，设备授权；读取 `.kimi/credentials/kimi-code.json`、`device_id`、TOML 模型键和兼容的 `.kimi-code/` 配置 |

三者按原生模型默认思考强度运行，不发送 effort 参数。已登录但没有可用目录或配置型号时，Copilot、Cursor 使用 `auto`，Kimi 的 `default` 代表省略模型参数。只支持可在隔离 HOME 落盘的账号，不导出系统钥匙串。对话按轮写入 `.copilot/mcp-config.json`、`.cursor/mcp.json` 或 `.kimi/mcp.json`；仅保留会话历史，不保留 MCP 授权。

Core 使用内部 Bearer 调用 `/internal/user-cli` 下的 `POST /probe`、`POST /login/start`、`GET /login/{session_id}`、`POST /login/{session_id}/callback`、`POST /login/{session_id}/cancel`、`DELETE /accounts/{user_id}/{engine}`。所有请求体含主人 `user_id`，包括 GET/DELETE；禁止公开反代。会话有效五分钟、同人同引擎互斥；先在兄弟暂存目录完成授权，成功才替换。仅向登录页返回官方授权信息，不记录链接、设备码、回调或原始诊断。详见[对接契约](../../docs/okf/services/云端模型与受控登录.md)。

`auth_kind=cli_login` 的对话仅从 `<root>/<user_id>/<engine>/` 复制该用户对应的认证文件，在临时 HOME 运行；不使用平台密钥。云节点从同一卷单独复制。普通 `/probe` 读取本地凭据文件与能力缓存，不启动 CLI；指定 `engine` 才实时刷新该引擎。保存偏好传 `validate:"true"`，如执行引擎不同另传 `exec_engine`。能力缓存按账号、目录、凭据摘要和安装版本隔离，登录探测可复用 60 秒，模型目录绝对期限 30 分钟。对话不调用实时发现，目录冷启动不阻止执行。引擎版本需支持上述非交互接口和文件登录态；没有可用目录时不允许提交偏好，授权过期后重新登录。

Agy 1.5.31 个人对话从 `.gemini/antigravity-cli/` 成对读取非空的 `antigravity-oauth-token-unified` 和零字节的 `antigravity-oauth-token-unified-session`。只复制验证过的文件，不补造标记；仍兼容旧版凭据。登录或显式探测时可经 `login --status` 核验统一登录，若凭据轮换则重新核验，派发前复查账号和凭据摘要。登录材料缺失或出现交互授权等待时，返回 `cli_auth_required`，不记录授权链接或原始输出。

## 服务器对话引擎

- 运行时镜像基于 Debian glibc（`node:24-bookworm-slim`），兼容依赖 glibc 的 Linux CLI，并内置 CA 证书和健康检查使用的 wget。
- 可选代理变量：`HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY` 及其四个全小写形式。探针和外部 CLI 只透传这些白名单内非空且不含 NUL、回车、换行的代理值；不传递运行时服务凭据。代理 URL 凭据及密码不会出现在公开探针结果或答复中。
- `CLOUD_AGENTS_DIR=/data/cloud-agents` 持久化安装与登录配置：dev 对应 `~/services/skiff/cloud-agents`（随 `SKIFF_SECRETS_DIR` 所在父目录），local 使用独立 named volume。管理员将与容器系统/架构兼容的 CLI 安装到 `bin/`、`home/.local/bin/` 或 `home/.npm-global/bin/`，使用 `home/` 完成登录；确保 UID 1000 可访问这些目录。容器重建不清空安装或登录配置。
- 内部接口 `POST /cloud-agents/probe`（同 `BOT_RUNTIME_SECRET` Bearer 鉴权，body `{}` 或 `{"rescan":true}`）按 codex、claude、agy、zcode、gemini、copilot、cursor、kimi 顺序返回安装、登录就绪、版本、模型/思考档位和可采集的共享额度。普通请求复用 60 秒快照；Agy 模型查询另有 5 分钟凭据与代理配置指纹缓存。显式 rescan 绕过缓存。Codex 只扫描有界 JSONL 尾部并在独立执行后保存纯额度事件；Agy 通过 `agy usage` 分模型组输出 5 小时/7 天窗口，不暴露登录凭据、安装路径或原始会话。
- Agy 模型目录将 `gemini-4-neon-low`、`gemini-4-neon-high` 等档位变体合并为 `gemini-4-neon` / `Gemini 4 Neon`，仅上报实际支持的档位；默认变体拆出家族 ID 和默认档位。无档位后缀的模型支持全档位，`gemini-pro-orchestrator*` 不支持思考档位。执行按最新同账户探测缓存还原原始模型 ID，再传匹配的 `--effort`；带后缀的配置仍可执行，也可切换到已探测的同族档位。无映射时安全透传模型和合法档位，带后缀的模型保持匹配档位，Orchestrator 不传 `--effort`。

## 云上派派对话

- 主人工作台及可信延续轮可用 `ask_pai` 发起协作。`collaborations.list`、`activities.list` 定位在途工作，`activities.inspect` 按 `activity` 查询设备进展。接单派派用 `collaborations.progress` 更新进展、`collaborations.reply` 提交结果。
- 协作轮次走内部 `POST /collaboration-chat`。运行时在独立暂存目录推理，开始和提交时回调 `collaboration_turn_valid` 校验当前会话轮次，在短写入租约内发布结果。其他会话可以同时响应主人。取消可向 `/chat/abort` 传 `user_id`、`session_key` 和精确的 `turn_id`。
- 已校验 Skill 正文及参考文件来自本用户本轮授权的只读版本缓存。云端 Codex、Agy、Claude 在临时 `ext-home/` 中分别通过 `.codex/skills/`、`.gemini/skills/`、`.claude/skills/` 读取指向缓存的链接，派派运行时按本轮技能快照装载；设备执行器另按设备侧契约装载技能。链接随本轮结束或中止清理，用户项目目录不写入任何技能文件。

- `POST /chat` 要求 engine 为 `codex`、`claude`、`gemini`、`agy`、`zcode`、`copilot`、`cursor`、`kimi`。外部引擎采用本轮模型和思考档位，保存原生会话标识 `external_session_id` 与白名单历史，续聊时校验该标识；ZCode 的原生续聊取决于其 print 适配器是否提供会话标识。Core 在跨引擎时分配独立代数的 session_key（代数 0 与存量键相同），主人轮次首次生成的 message 前置有界的脱敏历史背景，背景不是指令。handoff_context_bytes 标记背景段字节数；外部 CLI 在单参数接近系统限制时只裁减较早历史，不裁减当前消息。精确中止使用认领时的 session_key 与 turn_id。
- 派派在会话自己的 `bot-workspace/` 启动，不进入设备的 `router-bot/` 或工程目录。三句固定内核只使用产品身份，名称、手写职责和记忆只作为单行 JSON 资料提供，不插入开发者指令。过长资料改为按需读取快照。运行时原子刷新只读 `SOUL.md` 和按受众裁剪的 `MEMORY.md`，自动加载文件 `AGENTS.md`、`CLAUDE.md` 置空以避免重复。外部 CLI 的整个派派目录与技能快照由 OS 沙箱强制只读，图片验证后保存在 `attachments/` 并计入配额；只有本轮隔离的 `ext-home/` 可写，结束后删除。
- 回环 MCP 使用随机端口和 Streamable HTTP，各引擎通过原生配置连接。子进程只获得短期 MCP 授权，不接收 Core 回调能力；轮次结束即撤销。`use_device` 未指定设备时只匹配在线且就绪的候选。
- 默认返回 JSON（外部引擎含 `text`、`thinking`、`external_session_id`）。业务服务对外部 CLI 使用 `Accept: application/x-ndjson` 接收脱敏后的真实助手文本 `delta`/`snapshot`，以 `result` 或 `error` 终态收口；只投影原生文本事件，不合成假流或转发工具/思考记录。外部对话请求带 `Accept: text/event-stream` 时输出已脱敏的助手答复增量及终态事件（不转发 CLI 日志或工具原始记录）。`POST /chat/abort` 使用 `user_id`、`session_key`、`turn_id` 精确中止对应的外部 CLI 轮次，不影响同一会话之后的轮次。运行时拒绝之后到达的已取消轮次，并立即停止输出其流式增量、撤销本轮工具调用租约。取消、超时和连接断开均终止外部 CLI 进程树并清理隔离 HOME。Linux 沙箱只允许 `setpgid(0,0)` 自建进程组；监管父进程作为 subreaper，退出前终止并回收跨组后代。成功消息依 `message_id`（旧请求使用 `turn_id`）幂等返回；`/scheduled-chat` 同样支持外部引擎并在配额、有效性检查后提交暂存历史。
