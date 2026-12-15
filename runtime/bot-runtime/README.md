# `runtime/bot-runtime/` — 派派对话运行时镜像与扩展

派派对话运行时按 Core 授权调用已就绪的外部 CLI：`codex`、`claude`、`gemini`、`agy`、`zcode`、`copilot`、`cursor`、`kimi`。详见[云端大脑与调度服务](../../docs/okf/services/云端大脑与调度服务.md)。

运行时在 Compose 私有网络监听 8090。Core 默认使用 `BOT_RUNTIME_URL=http://skiff-bot-runtime:8090` 与 `BOT_RUNTIME_SECRET` 调用。会话按用户、派派与上下文隔离，文件保存在派派数据卷。Worker 由独立的 Go 节点运行。

云空间由 Core按用户策略分配，设备点对点文件传输不计入云空间。前后台轮次均在独立目录推理和流式输出，沿用各自的工具权限与历史受众。发布时短暂取得用户写入租约，复核文件净增量后先安装历史、再发布答复缓存；失败时清理暂存。超额返回 `CLOUD_STORAGE_QUOTA_EXCEEDED`。普通模型会话请求以会话当前活动轮次 ID 作为 `turn_id`，以原用户消息 ID 作为可选 `message_id` 保存成功答复缓存（旧请求未提供 `message_id` 时仍使用 `turn_id`）。缓存计入云空间；响应丢失后重新请求同一消息返回原答复而非重复模型调用。租约与 Go 写入串行协调，不阻塞仅查询或派发工具。

Core 校验会话和所有权后传入图片或文本附件，运行时按外部 CLI 的原生能力构造输入，临时文件不会跨用户共享。未声明长度或超过 8 MiB 的请求逐个接收和解码。

### MCP 工具契约

主人工作台直发通常提供 12 个工具：`memory`、`search_workspace`、`devices`、`device_tasks`、`projects`、`project_tasks`、`pais`、`collaborations`、`schedules`、`event_subscriptions`、`skills`、`sessions`。有启用连接器或在获准 IM 轮次才提供 `connectors`。文中“域.动作”表示传入 `action`，如 `device_tasks.inspect` 即 `device_tasks(action="inspect",worker_id=…)`。独立检索工具不传 action。

Core 通过 `policyMatrix` 下发本轮 `allowed_tools`（后端操作名数组）。缺失或格式错误时，Runtime 不开放工具。回调由 Core 复用同一策略校验，再核对归属与轮次租约。`tools/list` 仅公布本轮允许的动作及相应字段，`tools/call` 拒绝未公开名称、动作或不属于所选动作的字段。门面将有效调用映射到单个 Core 接口；`projects.propose_relation` 的 `relation_action` 和 `memory.save` 的 `save_action` 转成后端 `action`。接单轮次或仍有活跃接单时，已有协作权限才可见 `collaborations.reply/progress`。Webhook 的 `webhook_needs_attention`、整理记忆的 `update_session_title`、full 的 `update_item` 不进入普通主人直发轮次。

ZCode 在独立临时 HOME 的 `.zcode/cli/config.json` 启用 HTTP MCP，使用 `guarded` 模式，将本轮获准工具映射为 `mcp__skiff__*` 下的具体名称。它与其他适配器使用同一套授权工具和动作，不依赖引擎交互审批。

主人接受上手引导时，派派用 `skills.list_library` 查找个人库中的 `user-onboarding`，按需挂载。所有可挂载技能都在 `skills.mount` 成功时返回最新正文，当轮即可使用；下一轮读取原生挂载。完成引导或主人跳过时用 `skills.unmount` 移除，不影响个人技能库，也不改变工具授权。

派发后用一两句交代对象与任务即结束本轮，不轮询等待。原会话活跃轮次通过 `device_tasks.list` 或 `inspect` 实际读到 `succeeded`、`failed`、`canceled` 时，Core 与路由器共用账号锁，消费该 Worker 的一次性监听或未认领回执。未读终态、其他会话观察和已认领回执不受影响。

### 个人记忆

主人个人工作台和记忆整理轮次从 `bot-workspace/MEMORY.md` 读取热索引（个人事实从最新起最多 150 条、24 KiB，每条最多 400 Unicode 码点），只读快照权限为 `0400`；主题笔记 `memory/<topic>.md` 不限篇数、每篇 64 KiB，系统受管区完整加载。退役原文按月自动分卷；历史 `memory/archive.md` 仍可读取。项目档案保存在共享 `context_note`。主人工作台直发轮次通过 `memory.save` 同步保存长期记忆要点（`note` 1–400 Unicode 码点，`save_action` 默认 `remember`，可选 `update`、`forget`；`topic` 为可选主题 slug），同步返回 `saved`、`noop` 或 `rejected` 以及说明，`async` 和 `queued` 均为 false。更正时用 `previous` 指定完整旧事实或以 `topic`、`note` 提交完整主题新版；遗忘需给出完整旧事实。用 `memory.list_topics` 和 `memory.read_topic` 按需取回较长笔记。普通工程路径、API 路由与 token/api_key 等技术约定照实保留；记忆工具拒绝平台受管标记、NUL、当轮回调凭据、运行时服务密钥和平台私有根目录；脱敏已知服务凭据值，不以一般技术词或普通工程路径判定凭据。禁止主动保存真实凭据。工具通过同一回环 MCP 调用 Core。外部通道与检索仍执行各自脱敏规则。

Core 传入 `memory_audience`，运行时结合来源、渠道和权限限制读取范围。外部 IM、Webhook、项目受限会话、跨派派协作、外部来源设备回执和普通定时任务的私人记忆快照为空，无法列出或读取私人主题及归档。主人直发派工且仅回到主人个人工作台的回执沿用该受众。外部轮次只接续 Core 标记为同一受众的记录。同一会话按渠道和 `audience_key` 隔离工作区、原生历史和回复缓存，不带入主人的跨引擎历史。

Core 核实主人的直发消息。其个人会话内的设备回执须能追溯到发起派工的主人原话，才额外开放 `memory.save`；该回执只可追加核实后的事实，不开放配置或搜索权限。飞书、企业微信、Webhook、转达与普通定时任务隐藏全部记忆写动作。按需保存不再启动复核模型；定期复盘由内部 `POST /memory-upkeep` 启动独立的临时轮次，开放 `memory.list_topics`、`memory.read_topic`、`memory.remember`、`memory.demote`、`memory.forget`（设备资料核实批次仅允许读和追加），Core 提供 `session_title_write=true` 时额外开放 `update_session_title(session_id,title)`；模型优先跟随本轮最新来源会话实际配置，退出后丢弃临时会话。后台外部 CLI 的临时 HOME 只复制该引擎的登录凭据，工具配置由本轮生成。后续工作台对话中的变更提醒由 Core 按会话游标生成；后台只整理可核实的主人直发资料，不把记忆要点及对话摘录当作当前指令。[Core 记忆契约](../../server/README.md#派派个人记忆)

普通会话通过派派协作内部 MCP Server（`skiff-mcp.mjs`）统一开放按当前用户与会话权限裁剪后的系统工具。Core 随可信请求传入 `root_origin`（`owner_workbench/external_im/external_webhook/schedule/memory_upkeep/business_event`）、`workspace_write_mode` 与数据库认定的 `is_secretary`。缺少来源、来源非主人或受限项目的轮次隐藏全部工作台写工具；主人直发 `direct` 开放受控配置工具；同一主人源头的跨派派协作 `self_skills` 仅开放自身 `skills.mount/unmount`。飞书/企微获准来信、自动派工 Webhook 可以在已有权限内派工或向其他派派转达，派生链继承外部根源，不能获得配置权限。仅分析 Webhook 不派工或委托。非主人共享项目只读会话只查获准项目及派派。

主人直发可用 `event_subscriptions` 的 list/create/update/delete 动作管理自身业务事件订阅（列表附支持类型和 filters）；来源是业务事件、定时、外部或协作时隐藏写订阅工具。业务事件会话走普通 `/chat`，沿用统一记忆、技能和未读机制。定时任务沿用绑定会话的模型，只续接相同受众的原生历史。主人直发可查询个人技能库、创建/编辑/删除个人技能、管理自身名称/自我介绍/工作方式/预设头像、设备别名与个人设备执行默认配置、关闭个人设备智能体、管理自身会话、建组与移动项目，以及设置设备-项目用途备注；共享技能修改、任何技能删除与关闭智能体先等待会话确认卡。禁止代他人修改自身配置；通过 `collaborations.send` 交由目标派派自主处理。项目派派关系加入/离开采用 `projects.propose_relation` 确认，设备回执及其他后台来信仅汇报新线索，等待主人直接提出配置。项目共享事实存 `context_note`，派派职责描述投影受管记忆，设备用途为结构化短备注，不建立额外 Markdown。账号安全操作、不可逆删除和记忆整理开关不提供派派工具。完整参数、确认与 SSE 契约见 [Core 对话式工作台配置](../../server/README.md#对话式工作台配置)。

仅 `is_secretary=true` 且 `plain_chat/full`、`root_origin=owner_workbench`、`workspace_write_mode=direct` 的非后台、非外部/项目受限轮次开放 `pais.create`；外部 IM、Webhook、定时任务、记忆整理、协作及转达轮次均不可发现或调用。艾拉根据主人明确的创建要求或新建派派入口委托直接拟定名称、120 字内自然完整的第一人称自我介绍及职责边界、工作习惯、表达风格（`persona`），调用工具后汇报结果，不重复要求确认。普通派派引导主人直接找艾拉。详见 [Core 创建契约](../../server/README.md#艾拉创建派派)。

`pais.update_self` 调整自己的名字、自我介绍、工作方式或头像；派派始终以第一人称「我」与主人交流，调整后自然说明（如「我把自己的介绍整理了一下」），不将自己当成外部配置对象。

在仓库根目录运行 `bash runtime/bot-runtime/test-linux.sh`，构建一次性 Linux 镜像并在禁用外网的容器中运行全套 Node 测试和沙箱探针。需要 Docker、Landlock ABI 3 及以上和可用的 `/proc/thread-self/children`。脚本结束时清理测试容器和镜像。已有本机沙箱时可直接运行 `node --test runtime/bot-runtime/*.test.mjs`。

Codex 非交互 `exec` 和 `full_auto` 仅对本轮 `tools/list` 中的 `skiff` 工具逐项设置 `approval_mode="approve"`。动作、参数、轮次与业务确认仍由 MCP 和 Core 校验。用日志里的随机 `correlation_id` 串联同一轮的 `external_cli`、`skiff_mcp` 与 `chat_failure`；区分 MCP 传输状态 `http_status`、工具结果 `tool_status` 和实际回调 `callback_status`。

## 项目任务与动态

派派执行具体目标前用 `projects.list` 核对已有项目，并用 `project_tasks(action="list",status="all",current_session_only=true)` 查本会话任务及已关闭历史（也可指定 `session_id`）。主人直发任务明确指向一个没有同名或疑似相关项目的独立新项目时，直接 `projects(action="create",link_self=true)`；归属不确定先通过 `projects.propose_relation` 或提问确认，发现多个目录候选先列清单请主人选择。后台来信仅汇报位置线索，不扩大配置写权限。派工优先将共享 `context_note` 或个人记忆里的目标设备项目主目录传入 `local_path`。

获准主人轮次用 `project_tasks(action="create",project_code?,title,description?,summary?,status?)` 建任务，默认 `doing`。多步计划用 `planned` 排队，向主人报出返回的永久 `code`（如 T-001）。`project_tasks.list` 默认查未完成，可按 `planned` 或 `in_progress` 分开查询。每步先 `project_tasks(action="update",task_code="T-001",status="doing")`，完成置 `done` 或取消置 `canceled`。主人同会话补充、返工或追问原任务时重开原任务为 `doing`；无关新事项另建任务。多个任务可共用会话。查询、更新、`device_tasks.dispatch` 和 `collaborations.send` 均可用 `task_id` 或 `task_code` 指定任务。计划项需先开始再关联动态；单次动态完成不结束父任务。相关来信用 `collaborations.send` 或 `collaborations.forward` 的 `target_task_id` 定向送达原活跃任务会话，即使无活跃设备。`collaborations.send` 的 `expect_reply` 默认 `true`；单向移交或补充任务动态且无需回报时传 `false`。追加沿用原设置，也可显式切换。Core 通过 `allowed_tools` 限定 MCP 会话范围，只有有效主人直发或主人源受控协作/回执开放任务写工具；外部源只按授权读、转发、派工。Core 独立复核账号、项目、负责派派和当前轮次。[接口契约](../../server/README.md#项目任务task与动态activity)。

`items` 为任务权威表，主人决策、派派协作与设备执行均以 `task_id + activity_id` 绑定。项目归属可后补。`project_tasks.update` 传 `project_code` 关联或改挂，传 `unlink_project:true` 解除，全局编号不变。闲聊不建任务。无项目协作仅转交该任务的明确输入，不附带派派私密记忆或其他项目材料。

## 交互审批

Codex 仅在 `plain_chat`、`task_write_allowed=true` 且有 `turn_id` 时使用 `app-server --stdio`。默认 `CLOUD_CLI_APPROVAL_MODE=prompt`，`CLOUD_CLI_APPROVAL_SECONDS=150`（1–180）。命令、文件、权限与无需填写字段的 MCP 确认交给主人单次允许或拒绝。只传操作类别与目标枚举 `workspace/network/external/skiff`，不传命令、参数或路径。其余七种适配器声明 `interactive_approval:false`，不模拟暂停。

审批只在当前请求内有效。超时返回 HTTP 409 `APPROVAL_EXPIRED`；已开始输出的 NDJSON 流在终止错误帧中携带相同状态和代码。超时、断连或子进程退出后须重新发起，不保留可续跑的授权。诊断只记录类别、结果、关联标识与耗时。

需全自动时将模式改为 `full_auto` 并重建 Runtime 容器。Codex 在现有容器和 Landlock 边界内自动执行，Core 仍复核每次业务操作；切回 `prompt` 同样重建容器。派派不能代表主人确认。

## 云电脑第三方工具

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

- 主人工作台会话通过 `collaborations.send` 发问、委托或在原单补充，通过 `collaborations.list` 与 `device_tasks.list` 找到在途任务，再调用 `device_tasks(action="inspect",worker_id)` 按需只读查看设备实时进展。获准 IM 会话也可查询本派派设备任务。托管规则引导派派先查最近动作和静默时间再汇报，不为查进度打断或重派。通过 `collaborations.cancel` 取消协作；接单派派用 `collaborations.progress` 更新进展，用 `collaborations.reply` 提交回执。
- 协作轮次走内部 `POST /collaboration-chat`。运行时在独立暂存目录推理，开始和提交时回调 `collaboration_turn_valid` 校验当前会话轮次，在短写入租约内发布结果。其他会话可以同时响应主人。取消可向 `/chat/abort` 传 `user_id`、`session_key` 和精确的 `turn_id`。
- 已校验 Skill 正文及参考文件来自本用户本轮授权的只读版本缓存。云端 Codex、Agy、Claude 在临时 `ext-home/` 中分别通过 `.codex/skills/`、`.gemini/skills/`、`.claude/skills/` 读取指向缓存的链接，派派运行时按本轮技能快照装载；设备执行器另按设备侧契约装载技能。链接随本轮结束或中止清理，用户项目目录不写入任何技能文件。

- `POST /chat` 要求 engine 为 `codex`、`claude`、`gemini`、`agy`、`zcode`、`copilot`、`cursor`、`kimi`。外部引擎采用本轮模型和思考档位，保存原生会话标识 `external_session_id` 与白名单历史，续聊时校验该标识；ZCode 的原生续聊取决于其 print 适配器是否提供会话标识。Core 在跨引擎时分配独立代数的 session_key（代数 0 与存量键相同），主人轮次首次生成的 message 前置有界的脱敏历史背景，背景不是指令。handoff_context_bytes 标记背景段字节数；外部 CLI 在单参数接近系统限制时只裁减较早历史，不裁减当前消息。精确中止使用认领时的 session_key 与 turn_id。
- 派派在会话自己的 `bot-workspace/` 启动，不进入设备的 `router-bot/` 或工程目录。平台原子刷新只读的派派工作规范 `AGENTS.md`（`CLAUDE.md` 引用 `@AGENTS.md`）、`SOUL.md`、`MEMORY.md`；SOUL 采用 Core 提供的最新名字、自我介绍头块及原始工作方式正文。Core 给已有会话注入一次性自我介绍变更提示；运行时按当前许可注入来源、Webhook 策略、技能和附件。外部 CLI 的整个派派目录与技能快照由 OS 沙箱强制只读，图片验证后保存在 `attachments/` 并计入配额；只有本轮隔离的 `ext-home/` 可写，结束后删除。
- 回环 MCP 使用随机端口和 Streamable HTTP，各引擎通过原生配置连接。子进程只获得短期 MCP 授权，不接收 Core 回调能力；轮次结束即撤销。工程任务先查询在线设备，再由 `device_tasks.dispatch` 派发。
- 默认返回 JSON（外部引擎含 `text`、`thinking`、`external_session_id`）。业务服务对外部 CLI 使用 `Accept: application/x-ndjson` 接收脱敏后的真实助手文本 `delta`/`snapshot`，以 `result` 或 `error` 终态收口；只投影原生文本事件，不合成假流或转发工具/思考记录。外部对话请求带 `Accept: text/event-stream` 时输出已脱敏的助手答复增量及终态事件（不转发 CLI 日志或工具原始记录）。`POST /chat/abort` 使用 `user_id`、`session_key`、`turn_id` 精确中止对应的外部 CLI 轮次，不影响同一会话之后的轮次。运行时拒绝之后到达的已取消轮次，并立即停止输出其流式增量、撤销本轮工具调用租约。取消、超时和连接断开均终止外部 CLI 进程树并清理隔离 HOME。Linux 沙箱只允许 `setpgid(0,0)` 自建进程组；监管父进程作为 subreaper，退出前终止并回收跨组后代。成功消息依 `message_id`（旧请求使用 `turn_id`）幂等返回；`/scheduled-chat` 同样支持外部引擎并在配额、有效性检查后提交暂存历史。
