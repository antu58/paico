# 派派对话运行时

开源入口为 Node 24 的 `host.mjs`，由 [node-runner](../../node-runner/README.md) 在每轮独立目录中通过 stdio 调用，不开 HTTP 端口。CLI 只输出文本或结构化工具请求；本地主本写入由宿主校验证据，业务工具必须经 Core `tool.call` 授权。镜像构建仅将 `actions/` 的纯契约交给 Go 服务。

## MCP 工具契约

常驻入口最多五个：`tasks` 管理任务，`send_card` 向主人、派派或设备交接，`memory` 直接读写个人记忆，`find_actions` 按中英文意图或动作键查找授权 Schema，`use_action` 提交 `{action,input}`。发现不调用模型或 CLI。个人记忆不依赖先发现动作。

工具返回超过 2 MiB 时，桥返回完整的 `result_too_large` 错误和 `isError:true`，不返回截断的文档。启动前若单个 CLI 参数超过 96 KiB，Runtime 返回 HTTP 422 `cli_input_too_large`。Core 以 `CLI_INPUT_TOO_LARGE` 提示分段发送，不截断新消息。

仅在 Core 授权时，`find_actions` 合并账号下[远程 MCP](../../server/README.md#账号级远程-mcp) 的缓存命中，返回 `action`、`server`、`description` 和 `inputSchema`。服务地址、认证头和完整工具目录不随轮次下发。远程动作键为 `mcp.<服务 id>.<工具名>`，参数原样交给 Core 代理，不套用内置动作字段映射。

发现结果每页至多 4 项，按 `next_query` 继续。任务查询可按单项状态、`active`、`in_progress` 或 `all` 筛选；创建必填标题，仅允许 planned、todo、doing；更新须指定任务，另可写 needs-you、done、canceled。历史 blocked 只读。

Core 按 `policyMatrix` 签发 `allowed_tools`；缺失或格式错误时不开放工具。Runtime 与 Core 共用 [动作合同](actions/catalog.json)，分别校验闭合字段、类型和参数组合。Core 在 `/internal/tools/use_action` 复核当前授权、资源归属、租约和业务确认。模型使用 `activity`、`device`、`pai`，已有 HTTP 字段和数据表不变。操作键由 MCP 请求 ID 派生，创建任务、设备使用、委托按原始消息去重。

主人可在客户端或工作台直发对话中管理技能库与挂载。Runtime 按本轮快照只读加载技能，技能内容不能改变授权。

设备活动按需生成唯一 `my_device_result` 回执，任务编号、设备、活动和状态与 `untrusted_device_output` 分开。读取任务、报告或会话不消费回执。

## 个人记忆

宿主按账号、节点、派派和代次核对轮次。`memory.sqlite` 是唯一可写主本，提交后生成 `MEMORY.md`；会话目录与只读投影都不能反写主本。
`memory` 的 `find` 无参查看条目索引，`query` 搜索全部有效条目，`id` 取全文。`add` 单条最多 4,000 码点、16 KiB；`update` 用 `id + rev + text` 原地更正，超限旧文不得继续扩大；`forget` 按 ID 或唯一完整文本撤回，旧值受指纹保护。24 KiB 热页按置顶、最近修订排序，长条目显示首行摘要和 ID。

主人工作台、可信协作和有效定时执行正常读写；设备回执仅限成功结果追加。外部原通道默认无个人记忆。独立入口轮次中，替我判断和一般审批使用 `read_only`；仅经确认的本人独占请求可读写。后台整理使用单独租约。

`secrets.list` 只返回本派派获授权的可用代号、类型和用途。主人工作台直发与已验证的本人独占入口还可使用 `secrets.save` 新建并授权、`secrets.export_card` 生成[凭据交接卡](../../docs/okf/services/密钥库与设备注入.md#会话交接)。解密只在主人客户端与服务端之间进行。`send_card` 与 `cards.send` 的设备目标只接受 `secret_refs` 代号，不接收密钥值。Core 核实本轮执行权限与派派授权后才向设备发送一次性加密包；入口批准不改变长期记忆写权。

`root_origin` 与 `workspace_write_mode` 仅由 Core 生成。定时规则、设备和内部协作要复核活跃来源；IM 可使用后台暂存通道，不具备定时身份。

主人直发可管理定时任务，按授权查询、创建和更新项目。可信延续轮可维护本账号项目描述和笔记。派派通过任务参与项目，协作卡附项目编号、名称和描述，仅携带当前项目的在途工作。连接器发送与外部准入保留原目标和审批约束。仅主人工作台直发和可信内部延续的任务、卡片和项目工具成功回显保留工程路径；转达、只读、外部和定时轮次仍遮盖路径。私密运行目录和凭据始终遮盖。资料、设备配置和会话管理通过客户端维护。主人直发可委托派派管理个人技能与账号级远程 HTTPS MCP 服务，认证头值不回传。主人工作台直发轮次的任一派派可用 `pais.create` 申请新建普通派派。详见 [Core 契约](../../server/README.md#对话式工作台配置)。

在仓库根目录运行 `bash runtime/bot-runtime/test-linux.sh`，构建一次性 Linux 镜像并在禁用外网的容器中运行全套 Node 测试和沙箱探针。需要 Docker、Landlock ABI 3 及以上和可用的 `/proc/thread-self/children`。脚本结束时清理测试容器和镜像。已有本机沙箱时可直接运行 `node --test runtime/bot-runtime/*.test.mjs`。

## 项目任务与动态

项目可选。用 `tasks` 按永久编号查询、创建和更新任务。`tasks.list` 支持 `planned/todo/doing/needs-you/done/canceled` 及旧 `blocked`，也支持 `active/in_progress/all`。需要会话、项目等组合筛选时用 `find_actions` 获取完整参数。

为兼容不接受顶层 `oneOf` 的 CLI，`tools/list` 中的混合 `tasks` 用 `action` 和 `status` 枚举列出本轮授权分支与状态并集，用描述标注各分支约束。并集不是可写状态表。只有单一动作时，Schema 同时限定该动作的字段及必填项。执行时 MCP 按动作目录再次校验，Core 独立复核：list 不接收 title，create 必填 title 且不接收 task，update 必填 task；`blocked/active/in_progress/all` 只用于查询。

`tasks.create` 默认 `doing`，可显式创建 `planned` 或 `todo`。排队任务需先开始。`send_card` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。

`items` 为任务权威表，主人决策、派派协作与设备执行均以 `task_id + activity_id` 绑定。项目归属可后补。`tasks.update` 传 `project_code` 关联或改挂，传 `unlink_project:true` 解除，全局编号不变。闲聊不建任务。无项目协作仅转交该任务的明确输入，不附带派派私密记忆或其他项目材料。

## 交互审批

MCP 桥按授权动作、请求标识和参数摘要向 Core 申请审批，超时即撤销授权并停轮。`full_auto` 仍须确认 `connectors.send` 的实际目标和 `pais.create` 的名称与简介，派派不能代替主人确认。外发正文和派派工作方式不随审批请求发送。