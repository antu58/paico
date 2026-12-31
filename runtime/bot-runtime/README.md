# 派派对话运行时

开源入口为 Node 24 的 `host.mjs`，由 [node-runner](../../node-runner/README.md) 在每轮独立目录中通过 stdio 调用，不开 HTTP 端口。CLI 只输出文本或结构化工具请求；本地主本写入由宿主校验证据，业务工具必须经 Core `tool.call` 授权。镜像构建仅将 `actions/` 的纯契约交给 Go 服务。

Codex 对话按指定模型生成轮次私有的 `model_catalog_json`，不继承模型预设的代码执行、协作工具与编程指令，不改变设备执行。只接受成功结束的 JSONL 轮次。警告和自动重连期间的 `error` 不算原生操作。`turn.failed`、缺少成功终帧、原生工具调用或异常退出都不得交付结果。交互轮次收到完成帧后排空尾部通知，等待子进程退出。

CLI 按行读取 JSON，每帧最多 2 MiB，分隔用的 LF 或 CRLF 不计入。Pi 仅对本轮用户图片回显另计字节。终答原文须小于 128 KiB，编码后的 Host 帧最多 256 KiB。超限进度可跳过，超限终答以 `answer_too_large` 明确失败。

一次推理只接收一个公开回答。隐藏、脱敏和中间说明条目不占用这个位置。实时进度和终答按事件自己的消息编号和块序号排除隐藏内容，省略编号的更新沿用当前消息。没有块序号时，合并连续的隐藏文本再核对重放，分片位置不影响公开回答。超长说明只保留首尾，单词的一部分与短答相同不算重放。

`turn.finish` 诊断只含固定分类、阶段、耗时、退出码或信号、帧数和字节数。非交互命令只写半行就退出时，解析失败与可确认的登录、额度或限流分类分别保留。本机在账号宿主目录的 `turn-failures.jsonl` 按轮次记录（256 KiB 轮转一次），Codex 原生操作仅追加白名单 `tool_kind`。正文、凭据和标准错误不进日志。

## Host 与远程 MCP

Core 按 `policyMatrix` 签发 `allowed_tools`，Host 仅投影获准的[动作契约](actions/catalog.json)。Pi 将建派、删派和拆题等低频动作列在 `find_actions`，用 `query` 一次查 1–4 个逗号分隔的动作名，查参数后直调或用 `use_action` 提交 `{action,input}`。其他引擎仅建派按需发现，查后直调 `pais.create`。个人记忆和受控联网在宿主侧处理，其他操作经 `tool.call` 回 Core 复核当前授权、对象归属与轮次。

托管 Pi 的主人对话和定时任务沿用结构化工具请求。宿主实载 `pi-web-access` 后，Core 按轮次签发 `web_search(query)` 和 `fetch_content(url)`，宿主在校验凭据和私有记忆后本地执行。设备端 Pi 登录与执行通过显式扩展调用同一入口。每次请求只允许一个查询或网址，独立缓存，请求结束即删。扩展子进程只读随包代码和临时配置，只写缓存，不拿模型凭据、浏览器 Cookie、命令、克隆或本地文件权限。只读公网 URL，正文仅允许同源跳转。

本机托管 Pi 通过环境代理时由代理解析目标域名。直连（含 `NO_PROXY`）校验全部 DNS 应答并固定连接地址，只有公网域名的应答可使用 TUN 的 `198.18.0.0/15`。直接输入该网段的 IP 仍被拒绝。租户只经受控 HTTPS 隧道访问公网，禁止 Fake-IP。

[远程 MCP](../../server/README.md#账号级远程-mcp) 仅在获准时通过 `remote.find` 和 `remote.call` 发现与调用，Core 核对工具版本并代理请求。服务地址和认证头不下发。

主人可在客户端或工作台直发对话中管理技能库与挂载。本轮只收到适用的挂载技能目录。`skills.read` 以 `skill_id`、`version` 读取正文，`path` 只允许清单内参考文件，正文按 `next_offset` 继续。目录过长时将 `next_list_offset` 传给 `list_offset` 翻页，省略技能编号和版本查挂载目录，带上两者查参考文件目录。技能内容不能改变授权。

设备活动按需生成唯一 `my_device_result` 回执，任务编号、设备、活动和状态与 `untrusted_device_output` 分开。读取任务、报告或会话不消费回执。

## 个人记忆

宿主按账号、节点、派派和代次核对轮次。创建和同步时用[同一模板](actions/agents.txt)管理 `AGENTS.md`、`CLAUDE.md`。模型只能查看记忆目录；原生 CLI 无任意路径、命令和外部工具权限。记忆变更先暂存，已准入的对话和续跑轮次在 Core 确认该轮成功提交后落盘。更正前的规范化指纹阻止旧快照另建条目或后台整理回填；主人仍可按原 ID 明确改回。遗忘后全部历史指纹进入墓碑。

`read_memory_index` 查搜、`remember_fact` 归纳事实、`forget_fact` 按 `entry_id` 更正（传 `replacement`）或显式撤回。热页每行一个带 ID 和日期的事实，最新在前，超过 32 KiB 自动归档。普通轮次只发简短引导和一份 SOUL，首次对话、重连和换模型均不自动投射记忆正文。可用 `memory` 按需搜索热页、冷归档、长笔记和月度流水。

所有已准入的派派轮次均可读写本派派记忆。正文可用多行 Markdown，统一 LF 并去首尾空白后为 1–8192 个 UTF-8 字节，不得含明文凭据。索引展示首行（最多 256 字符），用 `entry_id` 或 `query` 取全文。后台整理使用单独租约。

`secrets.list` 只列[在线设备](../../docs/okf/services/密钥库与设备注入.md)可用的环境变量名和备注。仅主人工作台直发可用 `secrets.save` 在设备新建本派派专用变量；两者缺省使用派派宿主，也可传 `node_id`。设备派工只传 `secret_refs` 名称，启动时由目标设备本机注入。

`root_origin` 与 `workspace_write_mode` 仅由 Core 生成。定时规则、设备和内部协作要复核活跃来源；IM 可使用后台暂存通道，不具备定时身份。

主人直发可管理定时任务。`search.workspace` 按 `all/messages/sessions/tasks` 检索，完整任务号可定位历史任务。连接器发送与外部准入保留原目标和审批约束。仅主人工作台直发和可信内部延续的任务和卡片工具成功回显保留工程路径；转达、只读、外部和定时轮次仍遮盖路径。私密运行目录和凭据始终遮盖。主人工作台直发可用 `pais.update_profile` 更新当前派派的人设与简介。名称、头像、设备配置和会话管理通过客户端维护。主人直发可委托派派管理个人技能与账号级远程 HTTPS MCP 服务，认证头值不回传。主人工作台直发轮次可用 `pais.create` 申请新建普通派派，或用 `pais.delete` 提议删除本轮明确指向的另一位派派。两者都以专用确认卡结束本轮。详见 [Core 契约](../../server/README.md#对话式工作台配置)。

在仓库根目录用 Node 24 运行 `node --test --test-concurrency=1 runtime/bot-runtime/*.test.mjs`。Linux 上 Pi RPC 使用同目录编译的 `external-sandbox`，隔离探针见 `linux/`。

## 任务与动态

模型用 `cards.send` 发卡，Core 按目标映射到已签发的内部操作，复核账号、父卡、目标与活轮次。`to="owner"` 是进入待主人处理的提问入口。实体设备的 `local_path` 仅指定可选起始目录，不是读取授权，缺省由设备按任务分配工作目录，修改即时生效。

`cards.send(to="owner")` 可附最多 8 个不重复的 `options` 文本和从 0 起的 `recommended` 下标。推荐不代表批准。主人按原卡选择 `choice-N` 或自填，回执带 `option_id`、`option_label` 和 `answer`；无选项仍可引用回复。

`tasks.wait_once` 仅等待独立任务的 `task.done`。绑定目标任务当前代次，在完成或 RFC3339 `deadline` 到达时唤醒一次。主人直发轮可以用 `dependent_activities` 绑定本轮本派派派出的设备活动。只有到期续轮可停指定活动的原版本。完成唤醒和未登记活动不授予停单权。普通回调和定时任务独立处理。

`tasks.list` 支持单项状态与 `active/in_progress/all` 筛选，`blocked` 仅由系统标记。

`tasks.create` 默认 `doing`，可显式创建 `planned` 或 `todo`。排队任务需先开始。`cards.send` 需要 `to` 与 `description`，目标为 `owner`、`pai:名称`、`device` 或 `device:名称`。主人目标仅能提交本轮允许的提问或准入提案。`cards.send` 提供完整参数，`cards.finish` 仅结算当前持有的请求；自然返回和显式结算共用终态检查。

`items` 为任务权威表，主人决策、派派协作与设备执行均以 `task_id + activity_id` 绑定。任务重开保留账号内编号。闲聊不建任务。协作只转交目标或当前任务的明确输入，不附带派派私密记忆或其他在途工作。

## 交互审批

Core 按本轮权限、动作和参数核验审批。`full_auto` 仍须确认 `connectors.send` 的实际目标和建派、删派原卡上的目标，派派不能代替主人确认。外发正文和派派工作方式不随审批请求发送。
