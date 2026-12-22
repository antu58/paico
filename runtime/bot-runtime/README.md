# `runtime/bot-runtime/` — 派派对话运行时镜像与扩展

派派按 Core 授权使用 Pi 1.10.0 单轮 RPC 或 Google 登录对应的 Agy。设备执行仍由独立节点负责。详见[模型账号与受控登录](../../docs/okf/services/云端模型与受控登录.md)。

运行时在 Compose 私有网络监听 8090。Core 默认使用 `BOT_RUNTIME_URL=http://skiff-bot-runtime:8090` 与 `BOT_RUNTIME_SECRET` 调用。会话按用户、派派与上下文隔离，文件保存在派派数据卷。Worker 由独立的 Go 节点运行。

云空间由 Core按用户策略分配，设备点对点文件传输不计入云空间。前后台轮次均在独立目录推理和流式输出，沿用各自的工具权限与历史受众。发布时短暂取得用户写入租约，复核文件净增量后先安装历史、再发布答复缓存；失败时清理暂存。超额返回 `CLOUD_STORAGE_QUOTA_EXCEEDED`。普通模型会话请求以会话当前活动轮次 ID 作为 `turn_id`，以原用户消息 ID 作为可选 `message_id` 保存成功答复缓存（旧请求未提供 `message_id` 时仍使用 `turn_id`）。缓存计入云空间；响应丢失后重新请求同一消息返回原答复而非重复模型调用。租约与 Go 写入串行协调，不阻塞仅查询或派发工具。

Core 校验会话和所有权后传入图片或文本附件，运行时按外部 CLI 的原生能力构造输入，临时文件不会跨用户共享。未声明长度或超过 8 MiB 的请求逐个接收和解码。

Pi 使用固定系统内核和按本轮授权装配的资料、技能与记忆，不开放内置工具、用户插件、项目配置或本地文件读取。Agy 沿用只读快照、流式输出与单参数 96 KiB 预算。

### MCP 工具契约

常驻入口最多五个：`tasks` 管理任务，`send_card` 向主人、派派或设备交接，`memory` 直接读写个人记忆，`find_actions` 按中英文意图或动作键查找授权 Schema，`use_action` 提交 `{action,input}`。发现不调用模型或 CLI。个人记忆不依赖先发现动作。

工具返回超过 2 MiB 时，桥返回完整的 `result_too_large` 错误和 `isError:true`，不返回截断的文档。启动前若单个 CLI 参数超过 96 KiB，Runtime 返回 HTTP 422 `cli_input_too_large`。Core 以 `CLI_INPUT_TOO_LARGE` 提示分段发送，不截断新消息。

Pi 与 Google Agy 共用同一发现与调用入口。仅在 Core 授权时，`find_actions` 合并账号下[远程 MCP](../../server/README.md#账号级远程-mcp) 的缓存命中，返回 `action`、`server`、`description` 和 `inputSchema`。服务地址、认证头和完整工具目录不随轮次下发。远程动作键为 `mcp.<服务 id>.<工具名>`，参数原样交给 Core 代理，不套用内置动作字段映射。

发现结果每页至多 4 项，按 `next_query` 继续。任务查询可按单项状态、`active`、`in_progress` 或 `all` 筛选；创建必填标题，仅允许 planned、todo、doing；更新须指定任务，另可写 needs-you、done、canceled。历史 blocked 只读。

Core 按 `policyMatrix` 签发 `allowed_tools`；缺失或格式错误时不开放工具。Runtime 与 Core 共用 [动作合同](actions/catalog.json)，分别校验闭合字段、类型和参数组合。Core 在 `/internal/tools/use_action` 复核当前授权、资源归属、租约和业务确认。模型使用 `activity`、`device`、`pai`，已有 HTTP 字段和数据表不变。操作键由 MCP 请求 ID 派生，创建任务、设备使用、委托按原始消息去重。

技能库与挂载由客户端管理。Runtime 按本轮快照只读加载技能，技能内容不能改变授权。

设备活动按需生成唯一 `my_device_result` 回执，任务编号、设备、活动和状态与 `untrusted_device_output` 分开。读取任务、报告或会话不消费回执。

### 个人记忆

两条对话路径共用 `memory_sync`。首轮发送最多 24 KiB 的完整热页；原生引用、受众、模型、代次、两端启动标识与已确认水位匹配时，同版不传正文、不覆盖只读快照。变化时 `memory_delta` 按上版从 0 起的行号提供 `{at,remove,lines}`，仅含最新可见行。遗忘不强制换代。

原生历史只搬运隔离目录白名单，发布前检查文件边界并清除已知凭据。Pi 只校验本会话 JSONL 的引用、分支、模型协议和完整性，换模型前按目标窗口与 `contextUsage` 预检。压缩成功保留原生档，下轮重发完整记忆页；压缩失败不重置记忆游标。缺页返回 `memory_need_full`，丢档、协议不符或换模型超预算返回 `history_need_handoff`。两者都在发送提示前返回，Core 每轮最多补发一次。只有回复事务提交才按 `memory_ack` 推进游标。

`memory` 的 `find` 无参查看条目索引及工作台聚焦项目，`query` 搜索全部有效条目，`id` 取全文。`add` 单条最多 4,000 码点、16 KiB；`update` 用 `id + rev + text` 原地更正，超限旧文不得继续扩大；`forget` 按 ID 或唯一完整文本撤回，旧值受指纹保护。24 KiB 热页按置顶、最近修订排序，长条目显示首行摘要和 ID。

主人工作台、可信协作和有效定时执行正常读写；设备回执仅限成功结果追加。外部原通道默认无个人记忆。独立入口轮次中，替我判断和一般审批使用 `read_only`；仅经确认的本人独占请求可读写。后台整理使用单独租约。

`secrets.list` 只返回本派派获授权的可用代号、类型和用途。主人工作台直发与已验证的本人独占入口还可使用 `secrets.save` 新建并授权、`secrets.export_card` 生成[凭据交接卡](../../docs/okf/services/密钥库与设备注入.md#会话交接)。解密只在主人客户端与服务端之间进行。`send_card` 与 `cards.send` 的设备目标只接受 `secret_refs` 代号，不接收密钥值。Core 核实本轮执行权限与派派授权后才向设备发送一次性加密包；入口批准不改变长期记忆写权。

`root_origin` 与 `workspace_write_mode` 仅由 Core 生成。定时规则、设备和内部协作要复核活跃来源；IM 可使用后台暂存通道，不具备定时身份。

主人直发可管理定时任务，按授权查询、创建和更新项目。可信延续轮可维护本账号项目描述、笔记及本人已有职责。成员关系决定默认聚焦，项目协作卡附编号、名称和描述。连接器发送与外部准入保留原目标和审批约束。仅主人工作台直发和可信内部延续的任务、卡片和项目工具成功回显保留工程路径；转达、只读、外部和定时轮次仍遮盖路径。私密运行目录和凭据始终遮盖。资料、设备配置、技能、会话管理与项目关系通过客户端维护。主人工作台直发轮次的任一派派可用 `pais.create` 申请新建普通派派。详见 [Core 契约](../../server/README.md#对话式工作台配置)。

在仓库根目录运行 `bash runtime/bot-runtime/test-linux.sh`，构建一次性 Linux 镜像并在禁用外网的容器中运行全套 Node 测试和沙箱探针。需要 Docker、Landlock ABI 3 及以上和可用的 `/proc/thread-self/children`。脚本结束时清理测试容器和镜像。已有本机沙箱时可直接运行 `node --test runtime/bot-runtime/*.test.mjs`。

## 项目任务与动态

项目可选。用 `tasks` 按永久编号查询、创建和更新任务。`tasks.list` 支持 `planned/todo/doing/needs-you/done/canceled` 及旧 `blocked`，也支持 `active/in_progress/all`。需要会话、项目等组合筛选时用 `find_actions` 获取完整参数。

为兼容不接受顶层 `oneOf` 的 CLI，`tools/list` 中的混合 `tasks` 用 `action` 和 `status` 枚举列出本轮授权分支与状态并集，用描述标注各分支约束。并集不是可写状态表。只有单一动作时，Schema 同时限定该动作的字段及必填项。执行时 MCP 按动作目录再次校验，Core 独立复核：list 不接收 title，create 必填 title 且不接收 task，update 必填 task；`blocked/active/in_progress/all` 只用于查询。

`tasks.create` 默认 `doing`，可显式创建 `planned` 或 `todo`。排队任务需先开始。`send_card` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。

`items` 为任务权威表，主人决策、派派协作与设备执行均以 `task_id + activity_id` 绑定。项目归属可后补。`tasks.update` 传 `project_code` 关联或改挂，传 `unlink_project:true` 解除，全局编号不变。闲聊不建任务。无项目协作仅转交该任务的明确输入，不附带派派私密记忆或其他项目材料。

## 交互审批

默认 `CLOUD_CLI_APPROVAL_MODE=prompt`。MCP 桥按授权动作、请求标识和参数摘要向 Core 申请审批，超时即撤销授权并停轮。`full_auto` 仍须确认 `connectors.send` 的实际目标和 `pais.create` 的名称与简介，派派不能代替主人确认。外发正文和派派工作方式不随审批请求发送。

## 派派引擎第三方工具

Core 通过内部鉴权的 `POST /internal/user-cli/device-tools` 发送主人 ID 和固定操作。设备工具授权与模型登录独立。GitHub 使用镜像内预装的 Git 和 GitHub CLI（`gh`），不继承宿主账号、密钥或调试开关。每用户只允许一个待授权会话，5 分钟超时；只回传官方设备页和一次性设备码，取消与失败清理暂存目录。

`SKIFF_USER_TOOL_HOMES_DIR` 默认 `/data/user-tool-homes`，目录 `0700`。在挂载给 Worker 的账号目录外完成授权和 Git 配置后，原子发布到 `<user_id>/github/`。其中 `gh/` 是独立配置，`.gitconfig` 使用 gh 凭据助手及用户名、noreply 提交邮箱，`account` 只记录已验证显示名。成功后只用用户 ID 通知 Core 刷新。退出清空该账号的 `github/`。Runtime 读写工具卷，编排器只读，账号容器仅只读挂载该用户子目录。

## 用户登录目录与安装

Compose 为 Runtime 和云节点挂载同一 `user-cli-homes` 卷。默认 `SKIFF_USER_CLI_HOMES_DIR=/data/user-cli-homes`，根、保留的服务提供商命名空间和引擎目录属 UID 1000、权限 0700；只有 Runtime 可写。不要把卷放入工作区、静态目录或版本库。登录管理器使用单个 Runtime 进程，重启后应重新发起未完成的会话。

镜像按 lock 安装 Pi 1.10.0。管理员管理的六个登录槽使用 ModelRuntime，凭据和多条 API Key 由 Core 独立密封。需单 Runtime 实例，`/run/paico-pi` 使用 512 MiB 私有 tmpfs，UID 1000、0700。每轮仅在独立 HOME 物化一个账号，使用固定依赖树和清空后的环境，结束即销毁。启动前核对模型、档位、会话 ID，等待本轮 MCP 握手；只有最终助手消息成功且 `agent_settled` 未取消才接受回复。

Pi SDK 登录、换票和刷新由主进程的 Undici 环境代理处理；Pi RPC（含连接测试）使用同一组容器代理设置。配置 `HTTP_PROXY`、`HTTPS_PROXY` 时，合并 `NO_PROXY` 和 `no_proxy`，补齐回环、Compose 内部服务及 `SKIFF_CALLBACK_URL`、`SKIFF_CORE_URL`、`CORE_URL` 的主机名。`*` 保持全直连。

### Pi 公网工具

有 MCP 工具授权的 `plain_chat` / `full` 回合额外开放 `web_search`、`fetch_content`、`get_search_content`。连接测试、无工具对话和记忆维护不加载。镜像按 lock 安装 MIT 版 `pi-web-access@0.48.0`，固定 `linkedom@0.18.15` 以使用修复版 CSS 解析器。运行时保持 `PI_OFFLINE=1`，不安装或更新扩展。

- 搜索默认使用本轮已登录的 ChatGPT 订阅（仅 `openai-codex` OAuth），没有订阅或遇到可回退错误时依次尝试免 Key 的 Exa 和 DuckDuckGo。查询会发给搜索源。网页只用 HTTP(S) 读取，PDF 由 unpdf 本地解析；不转交第三方提取服务。
- `web/extension.mjs` 只注册白名单参数。扩展在受限 Node 子进程运行，不继承 MCP、服务密钥或模型 API Key；订阅搜索只按需经 IPC 取本轮访问令牌，仅发送到固定的 ChatGPT HTTPS 接口，拒绝凭据重定向。无命令执行、浏览器 Cookie、仓库克隆、视频或本地文件工具。
- 配置在本轮 `agent/web/web-search.json`，仅 `agent/web/cache` 可写。插件不向 Pi 追加缓存日志；Node 权限模式禁用文件描述符改权时，原生缓存回退至回合内存。进程和临时目录随回合销毁，跨回合不能用旧 responseId。
- 继承容器的 `HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY`，回环、内部服务和回调地址直连。扩展原生 DNS 预检不固定连接地址，故另在传输层拒绝单标签主机和非公网 IP，校验全部 DNS 结果，直连与代理隧道均连接已校验的 IP。代理需支持按 IP 建隧道；本地 DNS 不可用或返回保留地址时拒绝请求。网页重定向仅限同源，逐跳校验。

Agy 1.5.31 从共享授权目录的 `.gemini/antigravity-cli/` 成对读取非空的 `antigravity-oauth-token-unified` 和零字节的 `antigravity-oauth-token-unified-session`。只复制验证过的文件，不补造标记。登录或显式探测时可经 `login --status` 核验统一登录，若凭据轮换则重新核验，派发前复查账号和凭据摘要。登录材料缺失或出现交互授权等待时，返回 `cli_auth_required`，不记录授权链接或原始输出。

## 服务器对话引擎

独立的宿主探测使用 `/data/cloud-agents/bin` 和私有 `home`。`POST /cloud-agents/probe` 仅探测 Agy 的登录、模型和共享用量。安装卷由对话与设备执行共享，禁止按单方目录清理。云电脑的 [Pi 执行](../../node-runner/README.md#个人云电脑执行回归)在用户容器内运行，使用单作业内存凭据。

## 云上派派对话

- 设备、派派及主人提问共用 `send_card`。回执不能要求回调；派派不能自行设置来源或授权。
- 协作轮次走内部 `POST /collaboration-chat`。运行时在独立暂存目录推理，开始和提交时回调 `collaboration_turn_valid` 校验当前会话轮次，在短写入租约内发布结果。其他会话可以同时响应主人。取消可向 `/chat/abort` 传 `user_id`、`session_key` 和精确的 `turn_id`。
- `POST /chat` 仅接受 `pi` 与 `agy`。Pi 在固定空配置工作目录执行，父进程只注入本轮版本化技能及文本引用。Agy 使用只读派派工作区和临时 HOME。
- 成功后只保存清洗过的白名单历史、原生标识和幂等结果。Pi 续跑要求唯一的 JSONL、精确会话头 ID 和 cwd；不兼容时由 Core 交接已完成的同受众历史。
- 回环 MCP 使用随机端口和 Streamable HTTP，各引擎通过原生配置连接。子进程只获得短期 MCP 授权，不接收 Core 回调能力；轮次结束即撤销。`send_card` 选择 `device` 且未指定设备时只匹配在线且就绪的候选。
- 默认返回 JSON（外部引擎含 `text`、`thinking`、`external_session_id`）。业务服务对外部 CLI 使用 `Accept: application/x-ndjson` 接收脱敏后的真实助手文本 `delta`/`snapshot`，以 `result` 或 `error` 终态收口；只投影原生文本事件，不合成假流或转发工具/思考记录。外部对话请求带 `Accept: text/event-stream` 时输出已脱敏的助手答复增量及终态事件（不转发 CLI 日志或工具原始记录）。`POST /chat/abort` 使用 `user_id`、`session_key`、`turn_id` 精确中止对应的外部 CLI 轮次，不影响同一会话之后的轮次。运行时拒绝之后到达的已取消轮次，并立即停止输出其流式增量、撤销本轮工具调用租约。取消、超时和连接断开均终止外部 CLI 进程树并清理隔离 HOME。Linux 沙箱只允许 `setpgid(0,0)` 自建进程组；监管父进程作为 subreaper，退出前终止并回收跨组后代。成功消息依 `message_id`（旧请求使用 `turn_id`）幂等返回；`/scheduled-chat` 同样支持外部引擎并在配额、有效性检查后提交暂存历史。
