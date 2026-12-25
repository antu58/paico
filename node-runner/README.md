# `node-runner/` — Go 设备节点执行器（Sidecar / 独立守护进程）

电脑作为节点（Node）接入，可托管派派（Host）。接到异步派工后，节点使用本机配置的 Agent 引擎（`codex`、`claude`、`gemini`、`agy`、`zcode`、`copilot`、`cursor`、`kimi`、`pi-agent`、`opencode`、`qwen`）启动执行实例（Worker）。支持 macOS、Linux 和 Windows 基础适配。

- 自动维护 `state_dir/router-bot/`（执行规则只在任务输入提供一次，清空旧的自动加载副本，持久保留两层设备记忆，切换引擎共用）；
- [设备环境变量密钥](../docs/okf/services/密钥库与设备注入.md)按网关、账号、设备保存在 `state_dir/.secrets-<scope>/`，不在工作目录。只在 Worker 启动时解析 `secret_refs`，本机注入并脱敏；缺失则拒绝执行。备份需保护整个私有目录。
- 实体机任务遵循[工作文件夹授权](#本机工作文件夹授权)、入口校验和工具沙箱限制，同时保留操作系统权限、根目录、节点 `state_dir` 和凭据保护；
- 逐个校验 Skill 版本和哈希。外部 CLI 从当轮提示读取只读缓存路径。用户工作目录中不创建技能链接。执行器在当前授权范围内完成任务并汇总结果；
- 遇真实的操作系统权限不足（`Operation not permitted` / `EACCES` / `Permission denied` / `Read-only file system`）或需人工决策时，通过固定结构化 `worker_question` 挂起并直通原会话弹卡片，收到 `worker_resume`/`worker_cancel` 后直接续跑或取消；内置文件护栏拒绝不视为系统权限不足，不触发权限卡片；
- 桌面端由 Electron 内置自动拉起，无头 Linux 服务器可直接单文件裸跑。
- 桌面与无头 Server均可零引擎上线。个人设备首次报告就绪的引擎自动纳入候选，显式禁用优先。Agy 1.5.31 的统一登录主文件与零字节会话标志必须成对且均为单链接常规文件；残缺状态不能由旧凭据或模型缓存兜底。

支持 `self_update` 的桌面节点只转发当前连接代次的 `trigger_update`。主人可[远程手动更新](../docs/okf/services/设备节点与Agent执行器.md#设备配置与客户端更新)，派派发起须经原卡确认。下载、校验和重启由桌面端完成。

桌面端以 `-desktop-control` 独立启动。每个 `userData` 只允许一个实例，原子写入私有 `runner-instance.json`（0600）。回环控制连接双向核验每次启动的随机凭据、实例记录与目录，账号和节点绑定一致后才可续票；不按文件中的 PID 发信号。控制连接断开不影响云端连接。排空时拒绝新派工和新轮次，保留待决、续跑、结果与文件传输；支持远程更新的设备还须收到当前连接的 `update_idle`。显式停止与撤权不等待排空。

## Worker 生命周期与结果

- 协商支持里程碑且未挂载设备密钥时，执行器可在独立助手消息中提交 [冻结事实](../runtime/bot-runtime/README.md#任务与动态)：`type=worker_milestone`，仅含 `milestone_key/version/digest/summary`。节点绑定连接代次、作业和递增序号，不解析工具日志猜测进度。里程碑不挂起进程，也不替代终态。
- Worker 执行过程、工具调用与 stdout/stderr 留在节点本地。节点通过 `worker_running` 告知开始运行，每 15 秒随 `heartbeat` 上报 `active_worker_ids`（含等待用户确认中的任务；空数组表示空闲），遇权限或决策卡点上报固定结构化 `worker_question` 挂起并等待 `worker_resume`/`worker_cancel`，结束时以 `worker_result` 上报 `succeeded` / `failed` / `canceled` 和精炼终态摘要。
- 进展观察器随原有流式扫描提取 Codex、Agy、Claude 的步骤和通用 CLI 文本，在节点连接内存保留阶段、1-based 排队位次、最近活动与静默时间、待确认摘要、最多 12 条精炼事件及最多 2 KiB 文本尾部。凭据脱敏，UTF-8 安全截断，单次 RPC 回包最多 4 KiB。注册声明 `worker_live_progress_supported`；仅收到 `worker_progress_read` 时短协程回复 `worker_progress_result`（回显 RequestID、Worker ID），没有记录时返回 `not_found`。终态及取消立即清除，连接结束释放内存；最多保留 512 个最近待确认快照。进展查询不读会话文件、不暂停或重启执行器，不主动上传日志。
- `copilot`、`cursor-agent` 使用账号配置的私有副本。Cursor 仅在完整扫描核对 `agent --help` 特征后接受通用别名，不运行同名编辑器。GitHub Copilot CLI 和 Kimi Code CLI 使用设备授权，Cursor CLI 使用浏览器验证链接。
- 分别读取 Copilot JSONL、Cursor stream-json 和 Kimi assistant 消息。仅使用本任务记录的会话标识续跑；托管 Kimi 使用原生 `session.resume_hint` 中的 ID。独立 HOME 中的 stdio MCP 只提供设备规则，不继承派派授权；无 Node 的实体电脑仍通过任务提示接收规则。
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

受限聊天仅使用已就绪且通过能力探测的托管 CLI。对话最低版本为 Codex 0.179.0、Claude Code 2.1.0、Gemini CLI 0.74.1 和 Pi Agent 1.11.0。体检与启动对话时都核对实际可执行文件的版本和必需参数。探测失败或缺少参数时不声明 `supports_chat`，不影响已就绪的任务执行，也不改用 PATH 或别的引擎。

Pi 的版本和能力探测只缓存成功结果，换槽或文件变化后重验。受限对话按需启动 RPC，单个节点进程最多保留两个热进程，优先回收最久未用的空闲进程。默认空闲 12 分钟，可用 `PAICO_PI_IDLE_TTL` 设置正时长（如 `10m`）。按账号、派派、会话、权限、模型档位与工作区隔离；取消、失败或撤权即销毁。复用进程不复用对话记录，每个独立上下文只注入一份获准的当前记忆热页和固定规则。

[设备双默认与派派选模](../server/README.md#设备与派派选模)固定引擎、供应商和模型。Pi 用隔离的 `PI_CODING_AGENT_DIR` 读取已登录模型，`--list-models` 与只读 RPC 的 `thinkingLevelMap` 共同决定思考档位；对话和任务均传 `--provider`、`--model` 及可选 `--thinking`。OpenCode 只列本机已连接供应商的 `provider/model`，有明确变体才传 `#variant`。Codex 只按模型目录中声明的档位传 `model_reasoning_effort` 和 `service_tier`，不把“标准”拼成未经支持的 CLI 参数。

Codex 忽略用户配置与规则，使用只读沙箱、禁审批和禁搜索策略，并通过 `features list` 核实命令、图像、插件和子代理等开关。Claude Code 清空工具和 MCP、关闭斜线命令；Gemini CLI 使用独立配置目录、空工具集和拒绝全部调用的管理策略；Pi 禁用工具与扩展。Agy 的计划模式和终端沙箱不能证明已禁止文件读取，仅用于任务执行。

工作文件夹不是聊天前提。本机受保护的控制通道（独立 Server 用 stdin）每行一个 JSON，例如 `{"folders":{"id":"11111111111111111111111111111111","action":"add","paths":["/absolute/project"]}}`；list 查询，remove 撤销单根。读取对应的 `SKIFF_FOLDERS` 回执；绝不把该输入代理给远端。撤销会重验队列并停止关联执行，不能依靠协议上报的目录授权。

桌面与 Server 共用 `packages/host`。受限对话进程没有任意文件、命令或 MCP 权限；宿主统一维护 `AGENTS.md` 与 `CLAUDE.md`。模型仅用 `remember_fact` 和 `forget_fact` 更新记忆，`read_memory_index` 只读 `state_dir/hosts/<服务账号节点摘要>/<派派ID>/` 内的 `SOUL.md`、`MEMORY.md`、`memory/archive.md`、笔记和月度流水。用户工作文件夹仍需单独授权。

每个目录独占写锁，提交时校验修订或内容哈希，临时文件同步后原子替换。旧主本只读导出后保留 `memory.sqlite.migrated.bak`。缺盘或代次不符时停止接手，不重建空目录。恢复误写可在宿主停止后用 `.snapshots/` 中核对过的热页替换 `MEMORY.md`，保留 `.tombstones` 和 `.state.json`。

账号时区默认 03:00 后空闲且有素材时，宿主调用设备默认对话模型整理；休眠后重连或唤醒补跑，当日成功后不重复，不外发、不派工。

## 本机托管工具箱

在设备详情点「启用」按需下载 Codex、Claude Code、Gemini CLI、Agy、Pi Agent、OpenCode、Qwen Code 或 Kimi Code CLI。安装包不含第三方 CLI。清单内工具忽略 PATH、`engines` 和 `SKIFF_AGENT_CONFIG` 路径。桌面端的支持清单只取工具仓适配当前系统和架构的托管工具。注册、心跳和操作结束时自动核实状态，进入设备、配置本机和回前台时通过已连接的本机进程读取安装与进度。独立服务器对其他适配器保留配置和自动发现。体检区分未安装、需登录、就绪和有更新；有更新的就绪版本仍可执行。

「启用」和「更新」均重新查询官方稳定版，不使用后台版本缓存。手动体检刷新版本；后台体检成功后缓存 6 小时，失败后 10 分钟可再查。仅接受正式三段版本号，拒绝预发布、低于兼容下限或比已装版本更旧的包。同版更新不重复下载，显式安装仍可修复同版程序。独立 Server 使用 `-local-cli install|update|probe -agent <标识>`，`enable` 仅切换账号启用状态。

程序位于当前节点的 `state_dir/cli-toolbox/`；桌面按网关、账号隔离，不读取旧的跨账号共享安装，原用户须重新启用。桌面登录目录为同级 `cli-home/`。独立 Server 的 Pi Agent、OpenCode、Qwen Code、Kimi Code CLI 也使用该私有目录，其余工具沿用运行用户环境。Codex、Pi Agent 和 OpenCode 从对应仓库的 GitHub 最新正式 Release 精确匹配平台资产，按资产 ID 下载并校验 SHA-256。Agy 按官方平台清单核对版本、文件名与 SHA-512。Claude Code、Gemini CLI、Qwen Code 和 Kimi Code CLI 读取官方 npm `latest`；Claude Code 取同版本平台包。校验 npm SHA-512 integrity 后由私有 Node 24（官方 24.x 最新版，SHA-256）离线安装，禁用包脚本。版本自检通过才切换 `current`，保留回退版本和运行中的版本。安装、更新和卸载按工具跨进程互斥。重试只清理可确认归属的暂存包、仅含对应下载文件的旧版暂存目录及格式有效的临时指针，保留不明内容和无标记的旧版本。无法识别当前或回退版本时，跳过旧版本清理。卸载不清除官方登录目录。登录复用设备终端连接，授权引导只显示校验过的链接与设备码。Codex 无模型缓存时读取同版本内置可见目录。退出登录只清理当前账号节点 `cli-home` 下对应工具的登录态，拒绝沿用操作系统用户目录，随后重新探测；Gemini 根据所选认证方式检查本地 OAuth 凭据或环境密钥，不发起计费请求。

Windows 上 Codex 直接执行官方归档的 `bin/codex.exe`，Pi Agent 执行 ZIP 根目录的 `pi.exe`。脚本型工具通过私有 Node 24 直接启动入口，不经系统 npm 或命令行脚本。安装失败时 `progress.error`、复检失败时 `reason` 仅传固定诊断码，区分无法启动、权限、缺文件、异常退出、超时和版本错误，不包含原始输出或路径。单测 `TestManagedCLIWindows` 用原生替身验证八个工具入口、含空格路径、私有 PATH、彩色输出和对话选项。

离线回归：`go test -race -count=1 ./node-runner -run '^Test(ManagedCLI|HostRestrictedChat|HostChatCapabilities)'`。覆盖伪造来源、预发布、摘要篡改、旧包、同版重试、失败回退及 Pi 参数移除。实装核验用独立空 HOME 和 `state_dir`，逐项比对 `probe` 的 `version`、`latest_version` 与官方元数据，未登录应为 `needs_login`。

受限对话实测：在 macOS 或 Linux 将上述四款对话 CLI 和 Agy 安装到同一个独立测试 `state_dir`，确保 PATH 中是 Node 24。运行 `PAICO_TEST_CHAT_STATE=/绝对路径/测试目录 go test -race -count=1 -v ./node-runner -run '^TestHostChatInstalled$'`。只用新建的隔离工具箱，不用日常账号。测试调用实际适配器和本地回环模型，分别验证正常文本、伪造原生工具调用、文件未被读取或写入、命令未执行，以及 Agy 不获对话资格。

### 自定义提供商与执行边界

下列路径相对于该账号的 `cli-home/`。在目标设备的托管登录终端输入凭据，不要放入派派对话、任务参数或工程配置。体检只确认本地配置或登录状态，不保证余额、有效期或远端可达。独立 Server 使用上述 `-local-cli login`，`-agent` 分别填表内标识。

| 工具 | 登录与模型 | 任务执行 |
| --- | --- | --- |
| [Pi Agent](https://github.com/earendil-works/pi) · `pi-agent` | 输入 `/login deepseek`，选择 API Key，再用 `/model` 选 DeepSeek 模型。其他提供商可用 OAuth；自定义兼容端点见 [models.json](https://github.com/earendil-works/pi/blob/main/packages/coding-agent/docs/models.md)，目录 `.pi/agent/`。 | `--mode json --print`，仅启用 read、edit、write、grep、find、ls，禁用扩展、MCP 和项目配置。无原生路径沙箱。与云端 `pi` 不共用凭据或适配器。 |
| [OpenCode](https://github.com/anomalyco/opencode) · `opencode` | 托管终端打开 `auth login`，选择 DeepSeek 和 API Key，按提示保存；支持 OAuth 的提供商可改选 OAuth。在 `.config/opencode/opencode.json` 将 `model` 设为实际可用的 `deepseek/<模型 ID>`。自建端点按[官方提供商配置](https://opencode.ai/docs/providers/)填写 `providers`，凭据由登录命令保存至 `.local/share/opencode/`，不用系统后台服务。 | `run --standalone --format json`，不传 `--auto`。权限规则不是系统沙箱。 |
| [Qwen Code](https://github.com/QwenLM/qwen-code) · `qwen` | `/auth` 选择订阅账号或 API Key；体检读取 `.qwen/settings.json` 的认证选择和本地密钥，或相应 OAuth 文件。 | `--safe-mode --approval-mode default`，macOS 显式 `--sandbox sandbox-exec`，其他系统不自动运行容器。 |
| [Kimi Code CLI](https://github.com/MoonshotAI/kimi-code) · `kimi` | `/login` 选择 Kimi Code OAuth 或 Moonshot API Key，`/model` 选模型。只认 `.kimi-code/`，不导入旧版 `.kimi/`。 | 2.11.0 起使用 `-p --stdin --output-format stream-json`，不额外授权目录、不传 `--auto` 或 `--yolo`。非交互模式仍有原生工具，无可核实的工作区硬沙箱。 |

Pi 受限对话只载入静态提供商数据和默认模型，使用临时配置、`--no-tools` 和 `--no-session`，拒绝命令式凭据及原生工具事件。OpenCode、Qwen、Kimi 仅供任务执行。工作副本和登录目录按账号分开，不等于同一系统用户下的强制访问隔离。MiniMax Code 的原生 SQLite 依赖要求额外安装脚本；ZCode 的公开 Release 仅含桌面应用，两者未加入托管清单。

注册和心跳上报本机探测清单 `detected_engines` 及真实系统版本 `os_version`。实体机任务的显式路径（含续跑、决策卡）必须位于本机已授权工作文件夹内，否则返回 `GRANT_REQUIRED`。没有目标路径的任务只在独立的 `state_dir/empty-work/<worker_id>/` 中启动。有目标目录的执行默认在私有副本中进行，成功后才回写差异；下述互斥直连例外。普通文件夹和 Git 项目采用同一路径，保留依赖、未跟踪文件和 Git 忽略文件；节点不代替用户提交或推送。历史 `state_dir/worktrees/` 中已有的副本和成果保留，用户可自行取回，不自动删除。设备只发起出站 WebSocket；非本机地址必须使用 HTTPS/WSS。

Skill 缓存目录为 `state_dir/skill-cache/<skill_id>/<version>/SKILL.md`，目录 0500、文件 0400，缓存命中仍重新验证哈希。删除/升级后由服务端通知回收；每个 Worker 的版本引用与退休记录持久化，等待用户确认及重连时仍保留，任务终态或取消后释放。文件权限不是同 UID 的硬沙箱，Codex 保留 `workspace-write` 原生沙箱，不传实际具有可写含义的 `--add-dir`，避免令 Skill 共享缓存变成可写目录。

终态文本或代码块中的有效 `device_question`（兼容 `worker_question`）转为待确认；明确缺少命令执行能力时报告失败。权限提示只显示可确认的工作区相对位置，未知位置不推断为根目录。

## 本机工作文件夹授权

桌面端可从「设备 → 本机电脑」原生选择器添加目录。本人也可在工作台直发对话中确认派派提交的[工作文件夹申请](../server/README.md#工作文件夹申请)。授权按服务、账号、设备隔离，保存在 `state_dir/working-folders/`，不继承历史任务、记忆、`allowed_repos` 或 macOS 系统权限。远端仅向本人展示最近上报的列表。移除时终止关联进程树、拒绝排队和待决工作，保留用户目录中的文件。消息资源使用同一授权边界；主动选择的单文件仅对当前运行器会话中的原文件有效，收件目录不是通用读取授权。

实体电脑与自建服务器上报运行用户的 `user_home` 与已授权绝对路径 `working_folders`。目录参数中的 `~` 以该用户主目录为准。桌面托管 CLI 仍用私有 `HOME` 和配置目录；Worker 只以本次批准的目录为执行范围。

实体电脑与自建服务器在注册时声明 `folder_grant_supported`。节点只从当前认证连接接收 `grant_working_folders`，核对账号、节点、连接代次、决策 ID、有效期和路径。申请路径须与真实目录一致，不跟随符号链接改授其他目标。整批复用本机授权锁与原子写入；同一目录不换代，任一路径无效、重叠或超出 64 根上限则不添加。节点先通过心跳同步授权列表，再以 `grant_working_folders_result` 回应成功，不开放远程撤销或通用 stdin 转发。

本机新建与续跑使用 Codex `workspace-write`、Agy `--sandbox`（不支持则提示升级）、Claude Code 内置沙箱配置和 macOS 上的 Gemini CLI Seatbelt。Gemini 其他平台仅用应用层目录检查，不自动启动容器。工具、系统和依赖决定实际写入限制，不提供同用户进程间的读取隔离。

### 隔离、回写与冲突

- 副本模式在 `state_dir/worker-work/<worker_id>/merged` 执行。macOS 优先 APFS 克隆，Linux 优先 OverlayFS、fuse-overlayfs，再尝试 FICLONE；固定的容器绑定目录直接尝试克隆。不可克隆时独立复制，Windows 使用复制。实际模式见 `worker_result.payload.isolation_mode`（`apfs_cow`、`overlay`、`fuse-overlayfs`、`reflink_cow` 或 `copy_fallback`）。Linux 不为挂载提权。Overlay 的只读底层指向原目录，其他写者的更改可能在读取时可见。
- 先比较卷，再分批检查元数据。跨卷、超出 2 万项、512 MiB 或深度边界，或发现套接字、命名管道时，具备独立托管主目录及原生写沙箱的 Codex、Agy、Claude Code 和 macOS Gemini CLI 可在本次授权目录互斥直连（`direct_locked`），不复制、哈希或发布整棵目录。直连与同授权根的快照、回写及其他直连互斥；写入立即生效，失败或取消不回滚。权限错误、已识别的越界链接和撤权不触发降级。
- 副本单次扫描最多 25 万个条目、32 GiB、128 层；拒绝越界链接、外部 Git 目录指针及设备、管道等特殊文件。扫描成本随条目数和内容字节数增长。工作区隔离不是同用户恶意进程的系统级访问控制。
- 副本以 SHA-256、文件类型、权限和链接目标记录基线。待决期间保留私有副本，失败、取消或撤权不发布。默认成功时按授权根加锁，对全部变更复核授权和基线，再逐文件原子替换，出错回滚；不是整个目录的崩溃原子事务。冲突时不覆盖，回执与完整报告列出冲突，节点保留 `state_dir/worker-conflicts/<evidence>/manifest.json` 和 `files/` 供人工合并。
- macOS / Linux 物理节点可选 `delivery_mode:"review_only"`，必须指定授权目录；不允许降级直连。成功后在 `state_dir/worker-reviews/<worker_id>` 封存增量，七天内可由主人[查看、合入或丢弃](../server/README.md#对话提问卡片与执行路由)。合入复用原锁、冲突检查和逐文件回滚，整包拒绝含 `.git` 元数据的变更。未处置包过期后在连接或每小时清理。隔离交付只是不自动回写原目录，**不禁止工具向远端推送**。
- 选测：`go test -race -count=1 ./node-runner ./packages/host -run '^Test(WorkerIsolation.*|WorkerLoadAdmission|WorkerUnconfirmedExit|WorkerLaunchCircuit|WorkerProcessTreeCancellation|Workspace.*|Linux.*|MaxWorkLoadPercent|QuotaCPU|WorkingFoldersRevoke)$'`。Linux 另在非 root、去除全部能力和禁止提升权限的容器中验回退。

### 本机 Codex/Agy 原生项目归属

由 `node-runner/project_root.go` 负责批准路径与原生项目根的匹配；Core 只校验设备绝对路径语法，实际存在性和授权由目标设备校验。

- Codex 使用本次批准的确切目录，不因上级项目登记或 Git 根扩大范围。
- Agy 只读查找 `$HOME/.gemini/config/projects/*.json` 的单根资源目录（支持 `file://` URI，忽略多根项目），仅匹配本次批准目录本身。首次会话在副本内传 `--new-project`，不传指向原目录的项目 ID。已有会话只按持久化原生 ID `--resume`，不重复创建项目。
- 项目根和 Git 向上查找均止于授权目录，真实路径校验排除系统根、家目录本身、过宽的系统临时目录根、隐藏目录和运行状态目录；这些目录不触发新原生项目注册。配置损坏或不可读时仍使用本次批准目录。

## 两层设备记忆

- `router-bot/MEMORY.md` 是核心事实索引（本机启动时只带前 8 KiB 和全文位置，云端上限 64 KiB）；一行一事实，带 `YYYY-MM-DD` 日期，新事实在前，及时清理过时条目。
- `router-bot/memory/<topic>.md` 是按需读写的详细笔记。runner 自动建立权限 0700 的真实目录，现有索引和主题笔记不随规则刷新覆盖。两层均只记录本机项目路径、环境依赖、排障经验，严禁保存密钥、令牌或凭据。

## 外部 CLI 与 Worker 模型

本机任务通过标准输入提交，Agy 使用 `--input-format=stream-json` 的单行 user 事件。用量只取当前进程实际报告的完成事件；未上报时不估算，也不读取 CLI 私有转录。

**最大工作占用**默认 85%，硬范围 50%–90%（越界钳位，0 不关闭）。桌面与独立 Server 可在本机配置中设置 `max_work_load_percent`，未设时使用部署参数 `PAICO_MAX_WORK_LOAD_PERCENT`。托管宿主或设置 `PAICO_WORK_LOAD_LOCKED=1` 时只用部署值。CPU 或可读取的 GPU 占用达到阈值时，新任务按序排队，约每秒复测；低于阈值不按派派或 Worker 数量限流。Linux 优先按 cgroup v2/v1 CPU 配额计算，无限额时采样系统 CPU；缺少 GPU 指标不阻塞。

同一任务（无任务 ID 时按 Worker ID）只允许一份在途执行。连续三次启动异常后该任务熔断，节点进程内跨重连保留；成功启动重置连续计数。异常退出留下的 `state_dir/worker-active/<任务标识的 SHA-256>` 不按超时回收，须先人工确认旧进程退出再清理对应标记和残留沙箱，已挂载的目录必须先卸载。

追加引导沿用原执行和工作区。排队时原位合并；运行时只中断本步，等待进程退出后携带累计引导继续。CLI 公开会话标识首次出现即写入本任务私有记录；标识出现前的引导沿用原任务、现有进展和工作文件。须复核工作目录与授权，不从引导读取权限或会话标识。原卡决定的续跑仍要求匹配本地记录。

排队任务纳入心跳活跃集。带命令标识的 `worker_resume` / `worker_cancel` 先原子写入 `state_dir/worker-state/`，接单与取消生效后回复 `worker_command_ack`；断线补投相同命令或决定只重发 ACK，不重复执行。已 ACK 但未开工的续跑在重连后先通过 worker_reconcile 按命令及决定 ID 与服务端对账，期间仍纳入活跃集，只有收到 proceed 才恢复执行，否则丢弃；开工时 worker_running 携带命令及决定 ID。若进程崩溃时执行已开始、无法确认是否完成，则明确报中断而不盲目重跑。取消支持排队、刚接单、运行与挂起状态；停止进程后释放技能及会话，不删除任务目录或历史工作副本。

模型与思考强度由调度下发：空值沿用对应 CLI 默认，Agy 家族变体按探测目录还原。Codex 的 `off` 映射为 `none`，`max` 映射为 `xhigh`。Agy 将探测到的档位变体（如 `gemini-4-neon-low` / `gemini-4-neon-high`）合并为家族 `gemini-4-neon`，清理显示名并按 `low`、`medium`、`high`、`xhigh`、`max` 顺序上报实际支持的档位，默认变体同时确定家族和强度。无档位后缀模型支持全档位；Orchestrator 模型保留原 ID 和显示名、不支持思考强度。执行按同账户最新模型缓存还原原始 `--model` ID 和匹配 `--effort`，使用 `--print=<prompt>`。带档位后缀的配置兼容原档位及已探测的同族切换；无缓存则透传模型（后缀与 effort 匹配），Orchestrator 不传 `--effort`。

## 第三方工具

实体电脑需安装 Git。第三方工具箱自动识别 PATH 中的 GitHub CLI（`gh`）；未安装时从官方 `cli/cli` Release 下载对应平台资产并校验 SHA-256。移除只清理托管副本和受管 Git 引用，不执行 `gh auth logout`。保留系统安装和个人登录，重新添加前停止探测。注册只检查安装情况，后台心跳及远程扫描再用 `gh auth status` 检查 github.com；只在确认已登录但缺少公开用户名时读取 Git 全局用户名。Git 身份本身不代表登录。探测器不读取凭据文件、SSH 私钥，不要求 CLI 显示令牌。

主人发起时只运行固定的 `gh auth login --hostname github.com --git-protocol https --web`，5 分钟超时，取消或断线终止进程组。成功后用 `gh auth setup-git` 生成独立 Git include，仅补缺失的提交身份。退出执行 `gh auth logout` 并移除受管 include，保留原有 Git 身份。工具操作不依赖远程终端。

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
- `node-runner -probe-agents` 为独立诊断入口，检查桌面工具仓的托管版本（用 `SKIFF_DESKTOP_DATA` 指定目标账号的 `state_dir`）。追加 `-probe-local-only` 只核对安装，不执行智能体。桌面应用不启动这个命令。
- 节点先以本地探测和快速硬件指标注册；收到 `registered` 后在后台补全 CLI 版本、模型、GPU 指标及 Agy 分组配额，完成即发送一次心跳，后续每 15 秒的保活心跳不等待探测完成。Agy 识别新版 `~/.gemini/antigravity-cli/antigravity-oauth-token`、Gemini 凭据及 API Key，优先读取新版设置；托管 Agy 还须成功获取模型列表才能就绪。后台复用 5 分钟内存模型列表缓存，凭据变化或显式完整扫描立即刷新；`agy usage` 的剩余百分比换算为已用百分比，分别呈现模型组的 5 小时与 7 天窗口，零值重置时间省略。注册及心跳不上传凭据、安装路径或命令参数。
- 个人 runner 注册声明 `probe_agents_supported`；收到 `probe_agents_request` 后后台执行有界完整扫描（最多 4 个并发请求、每次 12 秒超时），回复同 `request_id` 的 `probe_agents_result` 及最新探测清单。托管工具派工时锁定当前版本，其余工具在路径缓存未命中时重新查找；迟到的后台探测不会覆盖较新的探测结果。探测不会阻塞任务调度，不接收远程命令、路径或参数。
- 实体电脑和服务器注册后，后台通过托管 `codex app-server` 调用 `account/rateLimits/read`（`excludeResetCreditDetails: true`，8 秒超时），只采 5 小时和 7 天窗口。缓存 5 分钟，任务结束或窗口重置可提前刷新。失败退避 1 分钟，快照最长保留 10 分钟，换号或权威空结果清除。
- Codex 重置卡按需调用同一 `codex app-server`（stdio v2 JSON-RPC），沿用 `CODEX_HOME` 及代理环境。查询读取重置卡及额度；兑换携带单次幂等键，收到结果后复读额度。官方额度快照立即用于 RPC 响应和后续心跳，无官方数据时省略额度，不扫描本地转录。单次调用最多 20 秒，结束时关闭 stdin 并回收子进程。

- 终端采用 go-pty 打开当前本机用户 shell（Unix `SHELL` 或 `/bin/sh`，Windows 为 ComSpec/CMD），按实际屏幕尺寸转发，关闭会话时回收 PTY 及 shell。环境仅传递必要的终端环境变量。
- 远程桌面需在本机设置 `SKIFF_ENABLE_REMOTE_DESKTOP=true`，并开启本机屏幕共享/VNC 服务。未开启时，远程会话返回清晰的提示。所有 RFB/VNC 数据经当前已认证节点连接流转。

REST 与 WebSocket 协议及本机验证入口见 [server/README.md](../server/README.md#统一设备节点与用户主动操作-v1)。
