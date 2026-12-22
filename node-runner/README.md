# `node-runner/` — Go 设备节点执行器（Sidecar / 独立守护进程）

可执行设备的后台任务（内部 Worker） 使用本机配置好的 Agent 引擎（`codex`、`claude`、`gemini`、`agy`、`zcode`、`copilot`、`cursor`、`kimi`）承接派派派发的任务。支持 macOS、Linux 和 Windows 基础适配。

- 自动维护 `state_dir/router-bot/`（执行规则只在任务输入提供一次，清空旧的自动加载副本，持久保留两层设备记忆，切换引擎共用）；
- 实体机任务遵循[工作文件夹授权](#本机工作文件夹授权)、入口校验和工具沙箱限制，同时保留操作系统权限、根目录、节点 `state_dir` 和凭据保护；
- 逐个校验 Skill 版本和哈希。外部 CLI 从当轮提示读取只读缓存路径。用户工作目录中不创建技能链接。执行器在当前授权范围内完成任务并汇总结果；
- 遇真实的操作系统权限不足（`Operation not permitted` / `EACCES` / `Permission denied` / `Read-only file system`）或需人工决策时，通过固定结构化 `worker_question` 挂起并直通原会话弹卡片，收到 `worker_resume`/`worker_cancel` 后直接续跑或取消；内置文件护栏拒绝不视为系统权限不足，不触发权限卡片；
- 桌面端由 Electron 内置自动拉起，无头 Linux 服务器可直接单文件裸跑。
- 桌面与云电脑均可零引擎上线。个人设备首次报告就绪的引擎自动纳入候选，显式禁用优先。Agy 1.5.31 的统一登录主文件与零字节会话标志必须成对且均为单链接常规文件；残缺状态不能由旧凭据或模型缓存兜底。

支持 `self_update` 的桌面节点只转发当前连接代次的 `trigger_update`。主人可[远程手动更新](../docs/okf/services/设备节点与Agent执行器.md#设备配置与客户端更新)，派派发起须经原卡确认。下载、校验和重启由桌面端完成。

## Worker 生命周期与结果

- Worker 执行过程、工具调用与 stdout/stderr 留在节点本地。节点通过 `worker_running` 告知开始运行，每 15 秒随 `heartbeat` 上报 `active_worker_ids`（含等待用户确认中的任务；空数组表示空闲），遇权限或决策卡点上报固定结构化 `worker_question` 挂起并等待 `worker_resume`/`worker_cancel`，结束时以 `worker_result` 上报 `succeeded` / `failed` / `canceled` 和精炼终态摘要。
- 进展观察器随原有流式扫描提取 Codex、Agy、Claude 的步骤和通用 CLI 文本，在节点连接内存保留阶段、1-based 排队位次、最近活动与静默时间、待确认摘要、最多 12 条精炼事件及最多 2 KiB 文本尾部。凭据脱敏，UTF-8 安全截断，单次 RPC 回包最多 4 KiB。注册声明 `worker_live_progress_supported`；仅收到 `worker_progress_read` 时短协程回复 `worker_progress_result`（回显 RequestID、Worker ID），没有记录时返回 `not_found`。终态及取消立即清除，连接结束释放内存；最多保留 512 个最近待确认快照。进展查询不读会话文件、不暂停或重启执行器，不主动上传日志。
- `copilot`、`cursor-agent`、`kimi` 使用账号配置的私有副本。Cursor 仅在完整扫描核对 `agent --help` 特征后接受通用别名，不运行同名编辑器。GitHub Copilot CLI 和 Kimi Code CLI 使用设备授权，Cursor CLI 使用浏览器验证链接。云端模型登录见[受控登录](../runtime/bot-runtime/README.md)；实体电脑先在本机完成原生登录。仅保存在系统钥匙串的凭据不能复制到云端。
- 三者分别读取 Copilot JSONL、Cursor stream-json 和 Kimi assistant 消息。仅使用本任务记录的会话标识续跑；Kimi 首轮以任务 ID 指定会话。独立 HOME 中的 stdio MCP 只提供设备规则，不继承派派授权；无 Node 的实体电脑仍通过任务提示接收规则。
- Codex 提取最终 `agent_message`，Agy（Antigravity CLI 1.5.31）通过 `--output-format stream-json` 的终态 `result` 提取最终答复，ZCode 非交互适配器通过 stdout 单行 JSON `{"type":"worker_result","summary":"最终答复"}` 标识结果。未提供有效最终答复时报告失败（不伪报成功）；仅当结构化工具失败还未解决，或进程非零退出/明确报告失败且诊断包含权限错误时，转为权限卡片；成功摘要引用权限错误原文不发卡。摘要上限 8 KiB，过滤已知登录凭据、Agent 环境密钥和常见凭据格式；失败通过 `failure` 提供安全的 `code`、`reason` 和 `suggested_action`，与派工拒绝、回执、任务动态口径一致。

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
  "engines": {}
}
```

```bash
python3 deploy/local/login.py node-owner@skiff.test --output deploy/local/.local/access.token
SKIFF_TOKEN="$(cat deploy/local/.local/access.token)" ./bin/node-runner -config /path/to/node.json
```

### Server 与桌面共用的派派宿主

Server 是自有 Linux、macOS 或 Windows 上的常驻客户端，只需出站 HTTPS/WSS，不需要图形桌面、数据库或 Docker。保留稳定的 `node_id` 和私有持久 `state_dir`，在上述配置里增加 `"device_type":"server"`、`"host_node"`（同捆 Node 24 可执行文件绝对路径）和 `"host_module"`（同版 `runtime/bot-runtime/host.mjs` 绝对路径）。这两个路径只由本机管理员配置，文件须来自受信套件，不能放在可交给 Worker 改写的工作目录。编译可用 `CGO_ENABLED=0 go build -o bin/node-runner ./node-runner`。

本人在该机独立登录。以同一配置执行 `node-runner -config <路径> -local-cli install -agent claude`，将 install 换为 login、probe 可在本机交互登录、核验。由本机服务管理器守护 `node-runner -config <路径>`，通过受保护的环境注入设备票、私有标准输入续票，不写进配置、日志或启动链接。在线后可用同样的 `-local-cli enable -agent claude` 和本人票显式启用。首次就绪可在设备列表核对归属并命名首派。未配运行时只按原节点能力工作。

受限聊天仅启用就绪的托管 Claude Code（2.1.0 起）、Codex 0.179.0 和 Gemini CLI 0.74.1。Claude Code 清空工具和 MCP、关闭斜线命令；Codex 忽略用户配置与规则，禁用内建命令、图像、插件和子代理；Gemini CLI 使用独立配置目录、空工具集和拒绝全部调用的管理策略。Agy 1.6.2 的计划模式与终端沙箱不能证明任意文件读取已禁用，只用于 Worker。未经验证的 Codex、Gemini CLI 版本同样不声明 `supports_chat`。更新后按实际版本重新核对，不能改用 PATH 或别的引擎。

工作文件夹不是聊天前提。限本机受保护的守护进程 stdin 每行一个 JSON，例如 `{"folders":{"id":"11111111111111111111111111111111","action":"add","paths":["/absolute/project"]}}`；list 查询，remove 撤销单根。读取对应的 `SKIFF_FOLDERS` 回执；绝不把该输入代理给远端。撤销会重验队列并停止关联执行，不能依靠协议上报的目录授权。

桌面与 Server 同用 `packages/host`。Go 只在收到当代预留对应的 start 后启动单轮 stdio 进程，不给对话原生文件、命令或 MCP 权限。记忆保存在 `state_dir/hosts/<服务账号节点摘要>/<派派ID>/memory.sqlite`，独占写入，`MEMORY.md` 可再生。缺盘或代次不符时停止接手，勿用新空目录重建。账号时区默认 03:00 在线空闲整理明确的记忆证据，不外发、不派工。

## 本机托管工具箱

在设备详情安装 Codex、Claude Code、Gemini CLI 和 Agy，登录后可启用或禁用。实体电脑只执行托管版本，忽略这四款工具的 PATH、`engines` 和 `SKIFF_AGENT_CONFIG` 路径。桌面端的支持清单只取工具仓适配当前系统和架构的托管工具。注册、心跳和操作结束时自动核实状态，进入设备、配置本机和回前台时通过已连接的本机进程读取安装与进度。独立服务器对其他适配器保留配置和自动发现。体检区分未安装、需登录、就绪和有更新；有更新的就绪版本仍可执行。云电脑使用独立的 Pi 或 Agy 执行环境。

工具箱位于桌面应用用户数据或独立节点 `state_dir` 下的 `cli-toolbox/`。Codex 校验官方发布的 SHA-256，Agy 校验官方清单的 SHA-512；Claude Code 平台包和 Gemini CLI 校验 npm integrity，使用校验过 SHA-256 的私有 Node 24 离线安装，禁用包脚本。版本自检通过才切换 `current`，保留回退版本和运行中的版本。安装、更新和卸载按工具跨进程互斥。重试只清理可确认归属的暂存包、仅含对应下载文件的旧版暂存目录及格式有效的临时指针，保留不明内容和无标记的旧版本。无法识别当前或回退版本时，跳过旧版本清理。卸载不清除官方登录目录。登录使用设备终端；Gemini 根据所选认证方式检查本地 OAuth 凭据或环境密钥，不发起计费请求。

注册和心跳上报本机探测清单 `detected_engines` 及真实系统版本 `os_version`。实体机任务的显式路径（含续跑、决策卡）必须位于本机已授权工作文件夹内，否则返回 `GRANT_REQUIRED`。没有目标路径的任务只在独立的 `state_dir/empty-work/<worker_id>/` 中启动。执行器产生的修改、未跟踪文件、Git 忽略文件和已有历史在原目录保留；框架不创建隔离副本、不代替用户提交或推送，任务结束和取消只清理运行器自己的会话与技能引用。历史 `state_dir/worktrees/` 中已有的副本和成果保留，用户可自行取回，不自动删除。设备只发起出站 WebSocket；非本机地址必须使用 HTTPS/WSS。

Skill 缓存目录为 `state_dir/skill-cache/<skill_id>/<version>/SKILL.md`，目录 0500、文件 0400，缓存命中仍重新验证哈希。删除/升级后由服务端通知回收；每个 Worker 的版本引用与退休记录持久化，等待用户确认及重连时仍保留，任务终态或取消后释放。文件权限不是同 UID 的硬沙箱，Codex 保留 `workspace-write` 原生沙箱，不传实际具有可写含义的 `--add-dir`，避免令 Skill 共享缓存变成可写目录。

云电脑在独立目录暂存作业，发布时才获取账户写入租约并按实际净增量复核配额。终态文本或代码块中的有效 `device_question`（兼容 `worker_question`）转为待确认；明确缺少命令执行能力时报告失败。权限提示只显示可确认的工作区相对位置，未知位置不推断为根目录。

## 本机工作文件夹授权

仅桌面端「设备 → 本机电脑」的原生选择器可添加目录。授权按服务、账号、设备隔离，保存在 `state_dir/working-folders/`，不继承历史任务、记忆、`allowed_repos` 或 macOS 系统权限。远端仅向本人展示最近上报的列表。移除时终止关联进程树、拒绝排队和待决工作，保留用户目录中的文件。消息资源使用同一授权边界；主动选择的单文件仅对当前运行器会话中的原文件有效，收件目录不是通用读取授权。

本机新建与续跑使用 Codex `workspace-write`、Agy `--sandbox`（不支持则提示升级）、Claude Code 内置沙箱配置和 macOS 上的 Gemini CLI Seatbelt。Gemini 其他平台仅用应用层目录检查，不自动启动容器。工具、系统和依赖决定实际写入限制，不提供同用户进程间的读取隔离。

### 本机 Codex/Agy 原生项目归属

由 `node-runner/project_root.go` 负责批准路径与原生项目根的匹配；Core 只校验设备绝对路径语法，实际存在性和授权由目标设备校验。

- Codex 只读查找 `$HOME/.codex/config.toml` 中登记的项目目录，按最深有效目录匹配批准路径；未命中时取最近含 `.git` 的项目根。
- Agy 只读查找 `$HOME/.gemini/config/projects/*.json` 的单根资源目录（支持 `file://` URI，忽略多根项目），按最深命中根启动；首次会话传 `--project <id>`，无匹配时采用最近 Git 根或有效批准目录并传 `--new-project`。已有会话只按持久化原生 ID `--resume`，不重复创建项目。
- 项目根和 Git 向上查找均止于授权目录，真实路径校验排除系统根、家目录本身、过宽的系统临时目录根、隐藏目录和运行状态目录；这些目录不触发新原生项目注册。若归根到批准目录的父级，提示附上本轮实际子目录焦点。配置损坏或不可读时安全降级；云电脑始终使用原沙箱工作目录，不读取宿主项目配置或向上查找宿主项目根。启动前不扫描桌面或挂载卷。

## 两层设备记忆

- `router-bot/MEMORY.md` 是启动时载入的核心事实索引（上限 64 KiB）；一行一事实，带 `YYYY-MM-DD` 日期，新事实在前，及时清理过时条目。
- `router-bot/memory/<topic>.md` 是按需读写的详细笔记。runner 自动建立权限 0700 的真实目录，现有索引和主题笔记不随规则刷新覆盖。两层均只记录本机项目路径、环境依赖、排障经验，严禁保存密钥、令牌或凭据。

## 外部 CLI 与 Worker 模型

本机同时执行最多 2 个 Worker；有界队列按顺序等待空槽，排队任务纳入心跳活跃集。带命令标识的 `worker_resume` / `worker_cancel` 先原子写入 `state_dir/worker-state/`，接单与取消生效后回复 `worker_command_ack`；断线补投相同命令或决定只重发 ACK，不重复执行。已 ACK 但未开工的续跑在重连后先通过 worker_reconcile 按命令及决定 ID 与服务端对账，期间仍纳入活跃集，只有收到 proceed 才恢复执行，否则丢弃；开工时 worker_running 携带命令及决定 ID。若进程崩溃时执行已开始、无法确认是否完成，则明确报中断而不盲目重跑。取消支持排队、刚接单、运行与挂起状态；停止进程后释放技能及会话，不删除任务目录或历史工作副本。

模型与思考强度由调度下发：空值沿用对应 CLI 默认，Agy 家族变体按探测目录还原。Codex 的 `off` 映射为 `none`，`max` 映射为 `xhigh`。Agy 将探测到的档位变体（如 `gemini-4-neon-low` / `gemini-4-neon-high`）合并为家族 `gemini-4-neon`，清理显示名并按 `low`、`medium`、`high`、`xhigh`、`max` 顺序上报实际支持的档位，默认变体同时确定家族和强度。无档位后缀模型支持全档位；Orchestrator 模型保留原 ID 和显示名、不支持思考强度。执行按同账户最新模型缓存还原原始 `--model` ID 和匹配 `--effort`，使用 `--print=<prompt>`。带档位后缀的配置兼容原档位及已探测的同族切换；无缓存则透传模型（后缀与 effort 匹配），Orchestrator 不传 `--effort`。

## 第三方工具

实体电脑在 PATH 中安装 Git 与 GitHub CLI（`gh`）。注册只检查安装情况，后台心跳及远程扫描再用 `gh auth status` 检查 github.com；只在确认已登录但缺少公开用户名时读取 Git 全局用户名。Git 身份本身不代表登录。探测器不读取凭据文件、SSH 私钥，不要求 CLI 显示令牌。

主人发起时只运行固定的 `gh auth login --hostname github.com --git-protocol https --web`，5 分钟超时，取消或断线终止进程组。成功后用 `gh auth setup-git` 生成独立 Git include，仅补缺失的提交身份。退出执行 `gh auth logout` 并移除受管 include，保留原有 Git 身份。工具操作不依赖远程终端。

云电脑基础镜像预装 Git 与 `gh`；自定义镜像也须安装这两个命令。运行时负责登录，编排器不执行登录命令。每轮校验当前账号工具子目录，已发布的 GitHub 配置通过 `GH_CONFIG_DIR` 和 `GIT_CONFIG_GLOBAL` 生效。首次登录和退出后按需重建挂载不同的容器；不挂载其他账号或登录暂存目录。

## 设备能力

`engines` 可以为空对象，设备仍然完成注册。默认类型为 server，Electron 使用 desktop，另可在本地 JSON 中指定 `device_type`。设备能力注册与三项用户主动发起的操作复用现有出站 WebSocket，远程桌面默认关闭。

| 环境变量 | 本地 JSON 配置 | 默认值 |
| --- | --- | --- |
| `SKIFF_RECEIVED_DIR` | `received_dir` | 用户主目录下 `Downloads` |
| `SKIFF_STUN_URLS` | — | 仅旧服务端未下发 `ice_servers` 时使用的逗号分隔 STUN URLs；默认 `stun:stun.miwifi.com:3478,stun:stun.cloudflare.com:3478`，空值仅 host candidate |
| `SKIFF_ENABLE_TERMINAL` | `disable_terminal`（反向开关） | true |
| `SKIFF_ENABLE_REMOTE_DESKTOP` | `enable_remote_desktop` | false |
| `SKIFF_VNC_ADDR` | `vnc_addr` | `127.0.0.1:5900`，仅允许回环 IP |

- 文件经 WebRTC DataChannel 直达本机（Pion WebRTC v4，显式启用 mDNS 查询兼容 Safari `.local` 候选）；服务端在内存转发 SDP/Trickle ICE、活跃进度与终态。流式写接收目录临时文件，验证 SHA-256 后以同文件系统原子发布并同名加序号；自动保存，无需确认。优先使用服务端下发的 `ice_servers`（含短期 TURN 凭据），由 ICE 优先直连、必要时经 TURN 转发加密数据包。25 秒建连超时，不通过 HTTP 中转文件。
- `node-runner -probe-agents` 为独立诊断入口，检查桌面工具仓的托管版本（可用 `SKIFF_DESKTOP_DATA` 指定应用数据目录）。追加 `-probe-local-only` 只核对安装，不执行智能体。桌面应用不启动这个命令。
- 节点先以本地探测和快速硬件指标注册；收到 `registered` 后在后台补全 CLI 版本、模型、GPU 指标及 Agy 分组配额，完成即发送一次心跳，后续每 15 秒的保活心跳不等待探测完成。Agy 识别新版 `~/.gemini/antigravity-cli/antigravity-oauth-token`、Gemini 凭据及 API Key，优先读取新版设置；托管 Agy 还须成功获取模型列表才能就绪。后台复用 5 分钟内存模型列表缓存，凭据变化或显式完整扫描立即刷新；`agy usage` 的剩余百分比换算为已用百分比，分别呈现模型组的 5 小时与 7 天窗口，零值重置时间省略。注册及心跳不上传凭据、安装路径或命令参数。
- 非云 runner 注册声明 `probe_agents_supported`；收到 `probe_agents_request` 后后台执行有界完整扫描（最多 4 个并发请求、每次 12 秒超时），回复同 `request_id` 的 `probe_agents_result` 及最新探测清单。托管工具派工时锁定当前版本，其余工具在路径缓存未命中时重新查找；迟到的后台探测不会覆盖较新的探测结果。探测不会阻塞任务调度，不接收远程命令、路径或参数。
- 实体电脑和服务器注册后，后台通过托管 `codex app-server` 调用 `account/rateLimits/read`（`excludeResetCreditDetails: true`，8 秒超时），只采 5 小时和 7 天窗口。缓存 5 分钟，任务结束或窗口重置可提前刷新。失败退避 1 分钟，快照最长保留 10 分钟，换号或权威空结果清除。
- Codex 重置卡按需调用同一 `codex app-server`（stdio v2 JSON-RPC），沿用 `CODEX_HOME` 及代理环境。查询读取重置卡及额度；兑换携带单次幂等键，收到结果后复读额度。官方额度快照立即用于 RPC 响应和后续心跳，无官方数据时省略额度，不扫描本地转录。单次调用最多 20 秒，结束时关闭 stdin 并回收子进程。

- 终端采用 go-pty 打开当前本机用户 shell（Unix `SHELL` 或 `/bin/sh`，Windows 为 ComSpec/CMD），按实际屏幕尺寸转发，关闭会话时回收 PTY 及 shell。环境仅传递必要的终端环境变量。
- 远程桌面需在本机设置 `SKIFF_ENABLE_REMOTE_DESKTOP=true`，并开启本机屏幕共享/VNC 服务。未开启时，远程会话返回清晰的提示。所有 RFB/VNC 数据经当前已认证节点连接流转。

REST 与 WebSocket 协议及本机验证入口见 [server/README.md](../server/README.md#统一设备节点与用户主动操作-v1)。

## 共享云宿主

`skiff-cloud-node` 是受信任的编排器。用 `CORE_SERVICE_URL`、`CLOUD_NODE_SECRET`、`WORKER_WORKSPACES_DIR` 启动后，它为每个账号保持独立的 `/ws/node` 连接，处理注册、心跳、派工、取消、实时进度、写入租约和用量报告。用户容器休眠时，云节点仍然在线。云端不使用个人设备的 PATH 回退，不接受远程选择可执行文件；Docker 模式只在编排器内读取安装元数据，不在持有 Docker Socket 的进程空间运行外部 CLI。

### 每用户轻容器

Compose 的 `up.sh` 先构建 `skiff-user-cloud` 镜像，不启动常驻用户实例。首个已获 Core 准入的任务触发创建 `skiff-user-cloud-<hash>`；运行中复用 `docker exec`，空闲后 `docker stop`，下次 `docker start`。不同账号并行，同一账号一次只有一个写入者，其余任务排队。取消会终止本轮容器内进程组并清理残留子进程；无法回收时仅停止该账号容器。宿主正常退出回收受管实例，重启时按 Worker 根目录锁与专属标签清理上次中断的实例。不要让多个编排器共管同一份 Worker 数据。

| 环境变量 | 默认值及用途 |
| --- | --- |
| `SKIFF_CLOUD_USER_CONTAINER_MODE` | Compose 为 `docker`。单独启动发现 Docker CLI 时使用 Docker；明确选择 Docker 或已提供引擎但不可用时不降级。`local` 仅供可信本地测试，沿用 Linux `skiff-sandbox`，没有容器级隔离。 |
| `SKIFF_CLOUD_USER_CONTAINER_IMAGE` | 裸跑 `skiff-user-cloud:local`；Compose 为 `<project>-user-cloud:local`，需预先构建，不在派工时拉取。 |
| `SKIFF_CLOUD_USER_CONTAINER_CPUS`、`SKIFF_CLOUD_USER_CONTAINER_MEMORY`、`SKIFF_CLOUD_USER_CONTAINER_PIDS` | 每账号 `2` CPU、`2g` 内存、`256` 个进程。 |
| `SKIFF_CLOUD_USER_CONTAINER_IDLE_SECONDS` | 最后一轮清理完成后 `900` 秒。 |

**安全边界**：Docker Socket 等同宿主控制权，仅编排器挂载。Linux 的 `up.sh` 读取 Socket 所属组，可通过 `SKIFF_DOCKER_SOCKET_GID` 指定。用户镜像只含基础开发工具，UID/GID 为 `1000:1000`、只读根文件系统，启用 `--cap-drop=ALL` 与 `--security-opt=no-new-privileges:true`。用户容器不挂载 Socket、其他用户目录、登录源卷、`bot-workspaces` 或编排器的配置。只使用受信任的本地 Docker 引擎和镜像，不向容器网络暴露 Docker API。

### 卷映射与配额

编排器看到的 Worker 根为 `WORKER_WORKSPACES_DIR`（Compose：`/data/worker-workspaces`）。默认复用 `<project>_worker-workspaces` 命名卷，Docker 必须支持 `volume-subpath`；只挂子目录，不把整卷交给用户。改用 bind 时，`SKIFF_CLOUD_USER_CONTAINER_HOST_ROOT` 必须是 **Docker 守护进程所在宿主机上同一 Worker 根的绝对路径**，预先准备好 UID/GID 1000 可写目录。例：设为 `/srv/worker-data` 时，编排器的 `/data/worker-workspaces/.sandboxes/<user>/workspace` 对应宿主的 `/srv/worker-data/.sandboxes/<user>/workspace`。切换挂载前先停写、备份并迁移已有数据，设置变量不会搬运旧卷。

| 来源 | 用户容器内路径 | 权限与生命周期 |
| --- | --- | --- |
| Worker 根下 `.sandboxes/<user>/workspace` | `/workspace` | 可读写的工作区副本，默认工作目录；`uploads/` 与普通工作文件同样计量。 |
| `.sandboxes/<user>/runtime`、`tmp` | `/run/skiff`、`/tmp` | 本轮私有 HOME、设备记忆索引与主题、临时文件；回合结束移出或清除。 |
| `.sandboxes/<user>/skills` | `/run/skills` | 本轮已验证技能，只读，提示词使用 `SKIFF_TASK_SKILL_*` 绑定。 |
| `SKIFF_CLOUD_USER_CONTAINER_TOOLS_VOLUME`（默认编排卷 `<project>_user-tool-homes`）的 `<user>` 子目录 | `/data/user-tool-home` | 只读；无登录时使用 Worker 根下空的 `user-tool-homes/<user>` 占位。 |
| 本地 `<project>_cloud-agents` 卷的 `bin` 子目录，或 dev 的 `SKIFF_CLOUD_USER_CONTAINER_HOST_AGENTS` 下的 `bin` | `/data/cloud-agents/bin` | 只读公共适配器；工具及依赖应包含在该目录或镜像中。 |

按 [Runtime 安装说明](../runtime/bot-runtime/README.md#用户登录目录与安装)准备 Google 登录的 Agy。云节点声明 `user_cli_supported=true`。Google 登录的云任务携带 `auth_kind=cli_login`；编排器从只读 `SKIFF_USER_CLI_HOMES_DIR`（默认 `/data/user-cli-homes`）中的服务提供商命名空间复制 Agy 白名单文件到当前用户的隔离环境。启动前按账号、模型和引擎复核准入，持久化续跑状态前清除登录文件。

其余登录和 API Key 由用户沙箱内的 Pi 执行。编排器按镜像标签上报 `pi_worker_supported`，不将 Pi 注册为实体机 CLI。任务与续跑只携带非敏感账号绑定；开工准入后经 `docker exec -i` 将单账号快照交给内存凭据库，不交付刷新票，不写工作区、登录目录或工具环境。

编排器仅在内部网络的 8091 端口接受 Core 持 `CLOUD_NODE_SECRET` 发起的 `POST /internal/cloud-uploads`。文件在账号容器锁下原子写入 `<user>/workspace/uploads/<session_id>/`，同名不覆盖；热容器同步独立副本，冷启动从持久工作区载入。活跃轮次期间拒绝并发发布，不向别处改投。详见[上传目录](../docs/okf/services/设备节点与Agent执行器.md#上传目录)。

账号已提交的工作区、[两层设备记忆](../docs/okf/services/设备节点与Agent执行器.md#两层设备记忆)和任务状态分别在 Worker 根下的 `<user>/workspace`、`<user>/router-bot`、`<user>/jobs/<worker>/state`。每轮从已提交版本准备副本，CLI 退出后在 Core 短写租约内按净增量复核配额，原子替换并上报绝对占用；超额保留旧版本，临时副本不重复计量。对外只显示虚拟根 `/`。删除任务不会删除共享的账号文件；升级前已有的 `jobs/<worker>/workspace` 仍按原任务续跑和清理。

### 个人云电脑执行回归

从仓库根目录验证（使用未占用的临时镜像标签、合成 CLI 和隔离目录；Pi 实跑使用容器回环代理和模拟上游）：

```sh
docker build -t skiff-user-cloud:fixture -f node-runner/user-sandbox.Dockerfile runtime/bot-runtime
docker run --rm --network none --init --read-only --cap-drop ALL --security-opt=no-new-privileges:true --tmpfs /tmp \
  -v "$PWD/runtime/bot-runtime/pi-worker.test.mjs:/opt/pi/pi-worker.test.mjs:ro" skiff-user-cloud:fixture node --test /opt/pi/pi-worker.test.mjs
SKIFF_TEST_USER_CONTAINER_IMAGE=skiff-user-cloud:fixture go test -race -count=1 -run TestDockerUserContainerLifecycle ./node-runner
docker image rm skiff-user-cloud:fixture
```
