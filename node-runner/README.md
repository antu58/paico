# `node-runner/` — Go 设备节点执行器（Sidecar / 独立守护进程）

可执行设备的后台任务（内部 Worker） 使用本机配置好的 Agent 引擎（如 `codex`、`claude`、`agy`、`zcode`、`pi`）承接派派派发的任务。支持 macOS、Linux 和 Windows 基础适配。

- 自动维护 `state_dir/router-bot/`（每轮原子刷新六条执行规则 `AGENTS.md` 与 `CLAUDE.md`，持久保留两层设备记忆，切换引擎共用）；
- 直接依赖操作系统原生目录权限执行任务（不要求手工配置目录白名单；保护根目录 `/`、节点 `state_dir` 和凭据）；显式目标先经安全校验，本机 Codex/Agy 自动对齐已有原生项目主目录；
- 逐个校验 Skill 版本和哈希。Pi 通过 `--skill` 加载快照，外部 CLI 从当轮提示读取只读缓存路径。用户工作目录中不创建技能链接。执行器在当前授权范围内完成任务并汇总结果；
- 遇真实的操作系统权限不足（`Operation not permitted` / `EACCES` / `Permission denied` / `Read-only file system`）或需人工决策时，通过固定结构化 `worker_question` 挂起并直通原会话弹卡片，收到 `worker_resume`/`worker_cancel` 后直接续跑或取消；内置文件护栏拒绝不视为系统权限不足，不触发权限卡片；
- 桌面端由 Electron 内置自动拉起，无头 Linux 服务器可直接单文件裸跑。
- 桌面与云节点随包提供 Pi，统一使用引擎名 `pi`。

## Worker 生命周期与结果

- Worker 执行过程、工具调用与 stdout/stderr 留在节点本地。节点通过 `worker_running` 告知开始运行，每 15 秒随 `heartbeat` 上报 `active_worker_ids`（含等待用户确认中的任务；空数组表示空闲），遇权限或决策卡点上报固定结构化 `worker_question` 挂起并等待 `worker_resume`/`worker_cancel`，结束时以 `worker_result` 上报 `succeeded` / `failed` / `canceled` 和精炼终态摘要。
- 进展观察器随原有流式扫描提取 Codex、Agy、Claude、Pi 的步骤和通用 CLI 文本，在节点连接内存保留阶段、1-based 排队位次、最近活动与静默时间、待确认摘要、最多 12 条精炼事件及最多 2 KiB 文本尾部。凭据脱敏，UTF-8 安全截断，单次 RPC 回包最多 4 KiB。注册声明 `worker_live_progress_supported`；仅收到 `worker_progress_read` 时短协程回复 `worker_progress_result`（回显 RequestID、Worker ID），没有记录时返回 `not_found`。终态及取消立即清除，连接结束释放内存；最多保留 512 个最近待确认快照。进展查询不读会话文件、不暂停或重启执行器，不主动上传日志。
- Pi提取最终 assistant 文本，Codex 提取最终 `agent_message`，Agy（Antigravity CLI 1.5.25）通过 `--output-format stream-json` 的终态 `result` 提取最终答复，ZCode 非交互适配器通过 stdout 单行 JSON `{"type":"worker_result","summary":"最终答复"}` 标识结果。未提供有效最终答复时报告失败（不伪报成功）；仅当结构化工具失败还未解决，或进程非零退出/明确报告失败且诊断包含权限错误时，转为权限卡片；成功摘要引用权限错误原文不发卡。摘要上限 8 KiB，过滤已知登录凭据、Agent 环境密钥和常见凭据格式；失败仅提供简短错误原因。

设计文档见 [设备节点与Agent执行器](../docs/okf/services/设备节点与Agent执行器.md)。

## 独立运行

从仓库根目录构建：`go build -o bin/node-runner ./node-runner`。
配置文件只在设备本地保留（示例值需替换为实际用户 ID 和目录）：

```json
{
  "server": "http://127.0.0.1:28130",
  "user_id": "11111111111111111111111111111111",
  "node_id": "mac-studio",
  "name": "Mac Studio",
  "state_dir": "/Users/example/.skiff",
  "engines": {
    "pi": {"executable": "pi"},
    "codex": {"executable": "codex"}
  }
}
```

```bash
python3 deploy/local/login.py node-owner@skiff.test --output deploy/local/.local/access.token
SKIFF_TOKEN="$(cat deploy/local/.local/access.token)" ./bin/node-runner -config /path/to/node.json
```

桌面与独立服务器节点自动发现已安装的标准 Agent；启用和就绪由服务端授权，启动配置中的 `engines` 用于本机显式适配器设置（优先于自动发现）。即使启动时仅配置 Pi，收到合法派工也可直接使用本机发现的 Codex、Claude、Agy、ZCode，无需重启或修改配置；未安装、不可执行及非标准名称仍被拒绝。注册和心跳上报本机探测清单 `detected_engines` 及真实系统版本 `os_version`。任务默认在 `state_dir/router-bot/` 内启动，依操作系统原生权限访问目录；显式路径（包括决策卡确认的路径）经根目录、节点状态和凭据目录安全校验后用于确定执行器工作目录。执行器产生的修改、未跟踪文件、Git 忽略文件和已有历史在原目录保留；框架不创建隔离副本、不代替用户提交或推送，任务结束和取消只清理运行器自己的会话与技能引用。历史 `state_dir/worktrees/` 中已有的副本和成果保留，用户可自行取回，不自动删除。设备只发起出站 WebSocket；非本机地址必须使用 HTTPS/WSS。

Skill 缓存目录为 `state_dir/skill-cache/<skill_id>/<version>/SKILL.md`，目录 0500、文件 0400，缓存命中仍重新验证哈希。删除/升级后由服务端通知回收；每个 Worker 的版本引用与退休记录持久化，等待用户确认及重连时仍保留，任务终态或取消后释放。文件权限不是同 UID 的硬沙箱，Codex 保留 `workspace-write` 原生沙箱，不传实际具有可写含义的 `--add-dir`，避免令 Skill 共享缓存变成可写目录。Pi 与内置 Pi 禁用内置工具、自动加载的扩展/MCP/技能/提示模板，显式加载 runner 编译内置的文件护栏扩展及本次已校验的技能。仅提供受控普通文本读取、写入、编辑、单文件删除、列举与搜索，不提供通用 shell 或子进程工具。按系统权限正常访问桌面、文稿、项目与挂载卷；拒绝状态目录（仅路由记忆读写、AGENTS.md/CLAUDE.md 与精确挂载的技能快照只读）、认证配置、常见敏感凭据目录与文件及系统根目录破坏性操作。路径别名经规范化与真实路径校验，防护常规文件误操作、静态软链、越界路径及节点状态、缓存和敏感凭据目录。读取与已有文件权限继承均基于已打开并核验身份的句柄；新文件默认 0600，已有文件以同目录临时文件同步后原子替换并保留普通读写执行权限。Linux 锚定父目录句柄执行子路径操作，macOS 保持父目录句柄并反复核验目录身份，Windows 重新核验父目录路径身份。改名和单文件删除受 Node fs 系统调用语义限制，最终身份核验与目录项变更无法做到同一原子操作；护栏不构成独立操作系统用户沙箱，不防御同 UID 恶意进程并发换链竞争。Agy 内置 Antigravity CLI 1.5.25 非交互参数，不需要手工配置 `args`；ZCode 如需自定义非交互参数，由本机所有者验证对应版本及执行安全策略。Agy 在已校验的工作目录执行，续跑仅对已确认的目标目录传 `--add-dir`，不扩大共享 Skill 缓存或节点状态目录权限。Windows 进程组适配按平台实现。Electron 在内存更新登录凭据后，经私有 stdin 写入一行 JSON `{ "token": "…" }`；runner 原子替换 Bearer、调用 `/api/v1/nodes/{nodeId}/renew-connection` 延长同一 WS 鉴权期限，后续 REST 和 WS 重连均使用当前令牌。托管 Pi 的短期本地回环中转仅限模型 API 与当前 job 能力凭据，每次请求使用最新 Bearer，无上游密钥或网关令牌落盘。

云电脑在独立目录暂存作业，发布时才获取账户写入租约并按实际净增量复核配额。内置 Pi 限工作目录内的文件读写和检索，需要执行脚本时应改选支持命令的引擎或设备。终态文本或代码块中的有效 `worker_question` 转为待确认；明确缺少命令执行能力时报告失败。权限提示只显示可确认的工作区相对位置，未知位置不推断为根目录。

## 本机 Codex/Agy 原生项目归属

由 `node-runner/project_root.go` 负责批准路径与原生项目根的匹配；Core 只校验设备绝对路径语法，实际存在性和授权由目标设备校验。

- Codex 只读查找 `$HOME/.codex/config.toml` 中登记的项目目录，按最深有效目录匹配批准路径；未命中时取最近含 `.git` 的项目根。
- Agy 只读查找 `$HOME/.gemini/config/projects/*.json` 的有效资源目录（含多目录与 `file://` URI），按最深命中根启动；首次会话传 `--project <id>`，无匹配时采用最近 Git 根或有效批准目录并传 `--new-project`。已有会话只按持久化原生 ID `--resume`，不重复创建项目。
- 项目根经真实路径校验，排除系统根、家目录本身、过宽的系统临时目录根、隐藏目录和运行状态目录；这些目录不触发新原生项目注册。若归根到批准目录的父级，提示附上本轮实际子目录焦点。配置损坏或不可读时安全降级；云电脑始终使用原沙箱工作目录，不读取宿主项目配置或向上查找宿主项目根。发现一批候选项目时，先列清单请主人选择。

## 两层设备记忆

- `router-bot/MEMORY.md` 是启动时载入的核心事实索引（上限 64 KiB）；一行一事实，带 `YYYY-MM-DD` 日期，新事实在前，及时清理过时条目。
- `router-bot/memory/<topic>.md` 是按需读写的详细笔记。runner 自动建立权限 0700 的真实目录，现有索引和主题笔记不随规则刷新覆盖。两层均只记录本机项目路径、环境依赖、排障经验，严禁保存密钥、令牌或凭据。
- Pi 文件护栏仅允许列举/搜索记忆目录，读写、编辑、搜索和单文件删除的主题名须匹配 `^[a-z0-9][a-z0-9_-]{0,47}\.md$`；拒绝子目录、隐藏文件、父级路径穿越、软链接及非普通单链接文件。核心索引不可删除，托管规则及本轮技能只读，其余状态文件不可访问。Pi 拒绝记忆中已知凭据值及常见凭据格式；外部 CLI 依原生权限及自身沙箱运行。

## 内置默认 Agent 与 Worker 模型

`pi` 由桌面或独立服务器节点按本地配置启用后广播，是否就绪由服务端根据连接及托管模型可用性确认。每次 Worker 启动前从服务端读取受鉴权的模型目录并校验任务模型；临时独立 Pi profile 写入中转地址、模型元信息和 Bearer 环境变量名，不含任何密钥值或登录令牌。内置 Pi 子进程保留真实 HOME，通过 PI_CODING_AGENT_DIR 与 PI_CODING_AGENT_SESSION_DIR 隔离认证配置和历史；仅子进程环境传入短期中转能力（独立测试直连时为登录令牌），继承设备配置的代理；每轮退出后回收认证 profile。上游 API Key 永不出服务端。

本机同时执行最多 2 个 Worker；有界队列按顺序等待空槽，排队任务纳入心跳活跃集。带命令标识的 `worker_resume` / `worker_cancel` 先原子写入 `state_dir/worker-state/`，接单与取消生效后回复 `worker_command_ack`；断线补投相同命令或决定只重发 ACK，不重复执行。已 ACK 但未开工的续跑在重连后先通过 worker_reconcile 按命令及决定 ID 与服务端对账，期间仍纳入活跃集，只有收到 proceed 才恢复执行，否则丢弃；开工时 worker_running 携带命令及决定 ID。若进程崩溃时执行已开始、无法确认是否完成，则明确报中断而不盲目重跑。取消支持排队、刚接单、运行与挂起状态；停止进程后释放技能及会话，不删除任务目录或历史工作副本。Pi 历史位于 `state_dir/worker-sessions/<workerID>/`，具体会话文件名持久化到 `worker-sessions/<workerID>.json`，换目录续跑传 `--session` 打开原历史并在已确认目标目录执行。Codex/Claude/Agy 的会话 ID 在同一侧文件记录；Agy 从 CLI 的 `init/result` 事件捕获会话 ID，续跑传 `--resume` 精确恢复原会话（不使用最近会话），由 Agy 校验其原生会话历史。目录不存在或无权限时，若引擎尚未启动，先发预启动目录/权限卡并持久化标记；确认有效目录后首次启动，不尝试恢复尚未生成的会话。Codex/Claude/Pi 续跑前以有界内存流式校验转录确含真实对话历史，跳过超大单行工具记录；已有会话的记录或历史缺失、历史仅有头部或元数据时明确返回恢复失败，不启动 CLI；终态或取消后清理运行器记录。退出码为 0 但无有效最终答复仍报失败；有真实失败证据且未解决的目录权限错误发权限卡。在 Codex 路由工作目录遇到外部写入受限时，由用户确认具体目录后作为工作目录执行；确认后按原生项目归根规则确定工作目录及续跑授权，不授予共享状态或技能缓存写入范围。

模型与思考强度由调度下发：空值沿用托管服务或独立 CLI 默认，Agy 家族变体按探测目录还原。Codex 的 `off` 映射为 `none`，`max` 映射为 `xhigh`。Agy 将探测到的档位变体（如 `gemini-4-neon-low` / `gemini-4-neon-high`）合并为家族 `gemini-4-neon`，清理显示名并按 `low`、`medium`、`high`、`xhigh`、`max` 顺序上报实际支持的档位，默认变体同时确定家族和强度。无档位后缀模型支持全档位；Orchestrator 模型保留原 ID 和显示名、不支持思考强度。执行按同账户最新模型缓存还原原始 `--model` ID 和匹配 `--effort`，使用 `--print=<prompt>`。带档位后缀的配置兼容原档位及已探测的同族切换；无缓存则透传模型（后缀与 effort 匹配），Orchestrator 不传 `--effort`。

## 设备能力

`engines` 可以为空对象，设备仍然完成注册。默认类型为 server，Electron 使用 desktop，另可在本地 JSON 中指定 `device_type`。设备能力注册与三项用户主动发起的操作复用现有出站 WebSocket，远程桌面默认关闭。

| 环境变量 | 本地 JSON 配置 | 默认值 |
| --- | --- | --- |
| `SKIFF_RECEIVED_DIR` | `received_dir` | 用户主目录下 `Downloads` |
| `SKIFF_STUN_URLS` | — | 逗号分隔 STUN URLs；默认 `stun:stun.miwifi.com:3478,stun:stun.cloudflare.com:3478`，空值仅 host candidate |
| `SKIFF_ENABLE_TERMINAL` | `disable_terminal`（反向开关） | true |
| `SKIFF_ENABLE_REMOTE_DESKTOP` | `enable_remote_desktop` | false |
| `SKIFF_VNC_ADDR` | `vnc_addr` | `127.0.0.1:5900`，仅允许回环 IP |

- 文件经 WebRTC DataChannel 直达本机（Pion WebRTC v4，显式启用 mDNS 查询兼容 Safari `.local` 候选）；服务端在内存转发 SDP/Trickle ICE、活跃进度与终态。流式写接收目录临时文件，验证 SHA-256 后以同文件系统原子发布并同名加序号；自动保存，无需确认。ICE 建连 25 秒超时或连接失败即失败，不走 TURN 或云中转。
- `node-runner -probe-agents` 并发扫描当前 PATH 及常见本机安装目录，返回 codex、claude、agy、pi、zcode 的安装、就绪状态与版本、模型及思考强度能力。`-probe-agents -probe-local-only` 只读取本地安装、凭据和模型配置，不运行任何 Agent 子进程，版本留空。
- 节点先以本地探测、快速硬件指标和 Codex 本地配额注册；收到 `registered` 后在后台补全 CLI 版本、模型、GPU 指标及 Agy 分组配额，完成即发送一次心跳，后续每 15 秒的保活心跳不等待探测完成。Agy 识别新版 `~/.gemini/antigravity-cli/antigravity-oauth-token`、旧版 Gemini 凭据及 API Key，优先读取新版设置；已有本地凭据时联网超时不影响就绪状态，明确未登录错误除外。后台复用 5 分钟内存模型列表缓存，凭据变化或显式完整扫描立即刷新；`agy usage` 的剩余百分比换算为已用百分比，分别呈现模型组的 5 小时与 7 天窗口，零值重置时间省略。注册及心跳不上传凭据、安装路径或命令参数。
- 非云 runner 注册声明 `probe_agents_supported`；收到 `probe_agents_request` 后后台执行有界完整扫描（最多 4 个并发请求、每次 12 秒超时），回复同 `request_id` 的 `probe_agents_result` 及最新探测清单。连接内维护线程安全的本机可执行路径缓存，派工时重新校验已缓存路径，并在未命中时即时本机查找；迟到的后台探测不会覆盖较新的探测结果。探测不会阻塞任务调度，不接收远程命令、路径或参数。
- Codex 重置卡按需调用本机已安装的 `codex app-server`（stdio v2 JSON-RPC），沿用 `CODEX_HOME` 及代理环境。查询读取重置卡及额度；兑换携带单次幂等键，收到结果后复读额度。官方额度快照立即用于 RPC 响应和后续心跳，早于快照的 rollout 不能覆盖它。单次调用最多 20 秒，结束时关闭 stdin 并回收子进程。

- 终端采用 go-pty 打开当前本机用户 shell（Unix `SHELL` 或 `/bin/sh`，Windows 为 ComSpec/CMD），按实际屏幕尺寸转发，关闭会话时回收 PTY 及 shell。环境仅传递必要的终端环境变量。
- 远程桌面需在本机设置 `SKIFF_ENABLE_REMOTE_DESKTOP=true`，并开启本机屏幕共享/VNC 服务。未开启时，远程会话返回清晰的提示。所有 RFB/VNC 数据经当前已认证节点连接流转。

REST 与 WebSocket 协议及本机验证入口见 [server/README.md](../server/README.md#统一设备节点与用户主动操作-v1)。

## 共享云宿主

`skiff-cloud-node` 与电脑、服务器运行同一执行器和节点协议。云节点使用独立的 `worker-workspaces` 持久卷，不挂载派派的 `bot-workspaces`；按账号独立保存设备记忆与任务目录。

云电脑不声明远程探测能力、不使用个人设备的 PATH 自动回退。共享宿主显式配置 Pi 与只读管理员 CLI 挂载 `/data/cloud-agents/bin` 中的标准适配器，可由本机运营配置 `SKIFF_AGENT_CONFIG` 覆盖外部适配器；统一模式须通过平台开放校验。两种模式都使用原有任务沙箱。

云节点声明 `user_cli_supported=true`。个人模式下 Core 按用户的执行选择派工，任务及续跑命令携带 `auth_kind=cli_login`，不从管理员登录状态推断个人可用性。按 [Runtime 安装说明](../runtime/bot-runtime/README.md#用户登录目录与安装)预装 codex、claude、gemini、agy、zcode。云节点以只读方式挂载 `SKIFF_USER_CLI_HOMES_DIR`（默认 `/data/user-cli-homes`），核验用户、引擎与目录后复制该引擎白名单文件到本轮私有 HOME。子进程不可读源卷或相邻账户目录，发布续跑状态前清理认证文件。Gemini CLI 使用 stream-json、指定模型和受支持的思考强度。删除凭据或切换模式后，尚未启动的任务须重新通过 Core 准入。

设置 CORE_SERVICE_URL、RESOURCE_SERVICE_URL、CLOUD_NODE_SECRET 和 WORKER_WORKSPACES_DIR 后启动 node-runner。宿主为每个账号建立一条标准节点 WebSocket 连接。每个任务使用独立的 jobs/<worker_id>/workspace，节点状态、技能缓存和任务目录均位于对应用户根目录。执行器只能读取本次授权的技能文件。Linux 文件系统沙箱限制任务的可见目录。两层设备记忆持久化于各账号根目录的 `router-bot/`，与任务临时状态分离，并纳入账号云空间计量。沙箱保持规则目录只读，单独授权主题目录读写；云 Pi 复用本机文件护栏，并经当轮回环写入能力按配额和原索引内容校验后原子替换 `MEMORY.md`，无需授权规则目录写入。外部 CLI 的索引写入依原生文件行为。与派派个人记忆完全独立，其规则、记忆和技能访问权限见[设备节点与Agent执行器](../docs/okf/services/设备节点与Agent执行器.md#两层设备记忆)。

Core 根据已派发任务核验用户并代申请 Pi 燃料，节点直接访问资源服务推理。宿主在派单执行前预检、每次 CLI 运行在临时目录处理产物。退出后先检查产物的真实增量，再替换持久工作区并报告文件字节。超额时保留上一轮已提交的文件。终态清理临时运行状态，删除任务记录时通过带确认的节点消息回收工作目录。
