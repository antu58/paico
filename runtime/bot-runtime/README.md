# 派派对话运行时

开源入口为 Node 24 的 `host.mjs`，由 [node-runner](../../node-runner/README.md) 在每轮独立目录中通过 stdio 调用，不开 HTTP 端口。CLI 只输出文本或结构化工具请求；本地主本写入由宿主校验证据，业务工具必须经 Core `tool.call` 授权。镜像构建仅将 `actions/` 的纯契约交给 Go 服务。

Codex 对话只接受成功结束的 JSONL 轮次。警告和自动重连期间的 `error` 不是原生操作；`turn.failed`、缺少成功终帧、原生工具调用或异常退出都不得交付结果。诊断仅以固定分类、阶段、耗时和退出码进入 `turn.finish`；本机按轮次保留在账号宿主目录的 `turn-failures.jsonl`（256 KiB 轮转一次），不保留 CLI 原文。

## MCP 工具契约

常驻入口最多八个：`tasks` 管理任务，`send_card` 向主人、派派或设备交接，`memory`、`memory.remember`、`memory.forget` 维护个人记忆，`suggest_topic_split` 仅在主人主会话提议拆分，`find_actions` 按中英文意图或动作键查找授权 Schema，`use_action` 提交 `{action,input}`。发现不调用模型或 CLI。个人记忆不依赖先发现动作。同主人内部会话的 `topics.list`、`topics.read`、`topics.send` 见[话题契约](../../server/README.md#主会话与话题)。

工具返回超过 2 MiB 时，桥返回完整的 `result_too_large` 错误和 `isError:true`，不返回截断的文档。启动前若单个 CLI 参数超过 96 KiB，Runtime 返回 HTTP 422 `cli_input_too_large`。Core 以 `CLI_INPUT_TOO_LARGE` 提示分段发送，不截断新消息。

仅在 Core 授权时，`find_actions` 合并账号下[远程 MCP](../../server/README.md#账号级远程-mcp) 的缓存命中，返回 `action`、`server`、`description` 和 `inputSchema`。服务地址、认证头和完整工具目录不随轮次下发。远程动作键为 `mcp.<服务 id>.<工具名>`，参数原样交给 Core 代理，不套用内置动作字段映射。

发现结果每页至多 4 项，按 `next_query` 继续。任务查询可按单项状态、`active`、`in_progress` 或 `all` 筛选；创建必填标题，仅允许 planned、todo、doing；更新须指定任务，另可写 needs-you、done、canceled。历史 blocked 只读。

Core 按 `policyMatrix` 签发 `allowed_tools`；缺失或格式错误时不开放工具。Runtime 与 Core 共用 [动作合同](actions/catalog.json)，分别校验闭合字段、类型和参数组合。Core 在 `/internal/tools/use_action` 复核当前授权、资源归属、租约和业务确认。模型使用 `activity`、`device`、`pai`，已有 HTTP 字段和数据表不变。操作键由 MCP 请求 ID 派生，创建任务、设备使用、委托按原始消息去重。

主人可在客户端或工作台直发对话中管理技能库与挂载。Runtime 按本轮快照只读加载技能，技能内容不能改变授权。

设备活动按需生成唯一 `my_device_result` 回执，任务编号、设备、活动和状态与 `untrusted_device_output` 分开。读取任务、报告或会话不消费回执。

## 个人记忆

宿主按账号、节点、派派和代次核对轮次。创建和同步时用[同一模板](actions/agents.txt)管理 `AGENTS.md`、`CLAUDE.md`。模型只能查看记忆目录；原生 CLI 无任意路径、命令和外部工具权限。文件变更先暂存，主人轮次仅在 Core 确认提交并授权后落盘。更正前的规范化指纹阻止旧快照另建条目或后台整理回填；主人仍可按原 ID 明确改回。遗忘后全部历史指纹进入墓碑。

`read_memory_index` 查搜、`remember_fact` 归纳事实、`forget_fact` 按 `entry_id` 更正（传 `replacement`）或显式撤回。热页每行一个带 ID 和日期的事实，最新在前，超过 32 KiB 自动归档。首轮、换模型或重连注入完整热页；同会话已提交版本不变时不发送热页，变化时只发送新增、更正及撤下的 ID。按需搜索冷归档、长笔记和月度流水。

主人工作台直发可读写；协作、设备回执和定时执行只读。外部原通道默认无个人记忆。独立入口轮次中，替我判断和一般审批使用 `read_only`；仅经确认的本人独占请求可读写。后台整理使用单独租约。

`secrets.list` 只列[在线设备](../../docs/okf/services/密钥库与设备注入.md)可用的环境变量名和备注。仅主人工作台直发可用 `secrets.save` 在设备新建本派派专用变量；两者缺省使用派派宿主，也可传 `node_id`。设备派工只传 `secret_refs` 名称，启动时由目标设备本机注入。

`root_origin` 与 `workspace_write_mode` 仅由 Core 生成。定时规则、设备和内部协作要复核活跃来源；IM 可使用后台暂存通道，不具备定时身份。

主人直发可管理定时任务。`search.workspace` 按 `all/messages/sessions/tasks` 检索，完整任务号可定位历史任务。连接器发送与外部准入保留原目标和审批约束。仅主人工作台直发和可信内部延续的任务和卡片工具成功回显保留工程路径；转达、只读、外部和定时轮次仍遮盖路径。私密运行目录和凭据始终遮盖。资料、设备配置和会话管理通过客户端维护。主人直发可委托派派管理个人技能与账号级远程 HTTPS MCP 服务，认证头值不回传。主人工作台直发轮次的任一派派可用 `pais.create` 申请新建普通派派。详见 [Core 契约](../../server/README.md#对话式工作台配置)。

在仓库根目录运行 `bash runtime/bot-runtime/test-linux.sh`，构建一次性 Linux 镜像并在禁用外网的容器中运行全套 Node 测试和沙箱探针。需要 Docker、Landlock ABI 3 及以上和可用的 `/proc/thread-self/children`。脚本结束时清理测试容器和镜像。已有本机沙箱时可直接运行 `node --test runtime/bot-runtime/*.test.mjs`。

## 任务与动态

Host v1 的 stdio 入口从同一目录按已签发操作裁剪 `tasks.create/update`、`schedules.*`、`cards.send/finish/milestone`。发卡目标分别绑定 `ask_task`、`send_to_bot` 或 `dispatch_worker`，Core 复核原目标和活轮次。原有 `dispatch_worker(node_id,task)` 仍可用。

`cards.send(to="owner")` 可附最多 8 个不重复的 `options` 文本和从 0 起的 `recommended` 下标。推荐不代表批准。主人按原卡选择 `choice-N` 或自填，回执带 `option_id`、`option_label` 和 `answer`；无选项仍可引用回复。

`resources.lease` 以账号、设备和命名资源为互斥范围，绑定当前派派、会话和任务代次。获取、续期需 `ttl_seconds`（1–86400），续期和归还核对 `lease_id`。忙时返回持有人和期限。`cards.send` 设备派工可携带租约，此时状态以执行退出为准，断线或超时本身不解锁。未声明资源的执行和设备外部进程不受仲裁。

`tasks.wait_once` 在原任务登记一个事实和 RFC3339 `deadline`：`task.done` 指定另一任务，`milestone` 指定本任务的原卡与键，`resource.released` 指定设备和资源。事实时间不晚于截止时返回 `event`，否则返回 `timeout`；原会话忙或宿主不可用时延后领取，任务结项或换代后不再领取。等待不占用推理轮次，也不取消原执行或预留资源。

`cards.milestone` 只发布当前可回调请求的冻结事实（`card_id`、`milestone_key`、正整数 `version`、64 位小写十六进制 `digest`、最多 240 字的 `summary`）。同键同版同摘要幂等，低版或冲突拒收，每项活动最多 16 条。仅主人来源、任务仍在执行且代次匹配时唤醒原请求会话；该轮只能在原任务范围内委派，既不是授权也不是最终结论。上游继续执行，成功或失败时仍单独回执。

用 `tasks` 按永久编号查询、创建和更新任务。`tasks.list` 支持 `planned/todo/doing/needs-you/done/canceled` 及旧 `blocked`，也支持 `active/in_progress/all`。需要会话、派派等组合筛选时用 `find_actions` 获取完整参数。

为兼容不接受顶层 `oneOf` 的 CLI，`tools/list` 中的混合 `tasks` 用 `action` 和 `status` 枚举列出本轮授权分支与状态并集，用描述标注各分支约束。并集不是可写状态表。只有单一动作时，Schema 同时限定该动作的字段及必填项。执行时 MCP 按动作目录再次校验，Core 独立复核：list 不接收 title，create 必填 title 且不接收 task，update 必填 task；`blocked/active/in_progress/all` 只用于查询。

`tasks.create` 默认 `doing`，可显式创建 `planned` 或 `todo`。排队任务需先开始。`send_card` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。

`items` 为任务权威表，主人决策、派派协作与设备执行均以 `task_id + activity_id` 绑定。任务重开保留全局编号。闲聊不建任务。协作只转交目标或当前任务的明确输入，不附带派派私密记忆或其他在途工作。

## 交互审批

MCP 桥按授权动作、请求标识和参数摘要向 Core 申请审批，超时即撤销授权并停轮。`full_auto` 仍须确认 `connectors.send` 的实际目标和 `pais.create` 的名称与简介，派派不能代替主人确认。外发正文和派派工作方式不随审批请求发送。