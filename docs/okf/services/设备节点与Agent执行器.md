---
type: Service
title: "设备节点与Agent执行器"
description: "Host v1 接入、受信托管宿主、账号隔离工具箱、工作文件夹申请、工作区隔离与执行回执。"
tags: [节点执行器, Go, Agents, Worker, 远程协作]
status: draft
sources:
  - { id: seats, resource: "本仓库 server/seats.go、server/seat_services.go、server/seats_test.go、node-runner/seat.go", title: "席位准入与排空交接" }
  - id: model-selection
    resource: "本仓库 packages/protocol/model.go、node-runner/model_catalog.go、node-runner/model_channel.go、server/remote_agent_probe.go、node-runner/model_catalog_test.go、server/model_selection.go、server/model_selection_test.go、server/host_projection.go、server/routing.go"
    title: "模型目录、宿主双默认、派派继承与来源隔离"
  - id: managed-host
    resource: "本仓库 server/managed_host.go、server/workers.go、server/host_projection.go、server/device_tools.go、server/devices.go、server/routing.go、server/cloud_uploads.go、server/workspace.go、server/managed_host_test.go"
    title: "托管授权、只读投影、节点派工与扩展隔离测试"
  - id: host
    resource: "本仓库 packages/host、packages/protocol/host.go、packages/protocol/testdata/host-v1、server/host_state.go、server/host_link.go、server/host_turn.go、server/host_projection.go、server/host_api.go、node-runner/host.go、node-runner/host_pi.go、runtime/bot-runtime/host.mjs、node-runner/host_chat_test.go、tests/fixtures/chat/restricted-cli.mjs"
    title: "节点连接、宿主协议样本与独立判定"
  - id: maintenance
    resource: "本仓库 runtime/bot-runtime/actions/catalog.json、runtime/bot-runtime/skiff-mcp.mjs、server/working_folders_mcp_test.go、server/sessions.go、server/session_pending.go、node-runner/workspace_plan.go、node-runner/toolbox.go、node-runner/working_folders.go、packages/protocol/working_folders.go、server/working_folders.go、server/workers.go、server/node_lookup.go、server/tool_policy.go、server/bot_collaboration_queue.go、server/migrations/001_initial.sql、node-runner/project_root.go、node-runner/main.go、node-runner/codex_reset_credits.go、server/node_update.go、server/workspace_config.go、server/devices.go、server/telemetry.go、apps/desktop/src/node-update.ts、packages/protocol/worker_failure.go"
    title: "本机托管、工作目录授权、额度、更新与失败协议"
  - id: foundation
    resource: "本仓库 node-runner/agy_profile.go"
    title: "Agy 登录对校验与执行隔离"
  - id: transfer-ice
    resource: "本仓库 server/transfer_ice.go、server/transfers.go、server/notifications.go、server/p2p_transfer_test.go、node-runner/transfers.go、apps/web/src/api/nodeCapabilities.ts、apps/mobile/ios/PaiCo/DeviceTransfers.swift、apps/mobile/android/app/src/main/java/com/paico/mobile/P2pPeer.kt"
    title: "传输 ICE 凭据、信令、客户端配置与中继测试"
  - id: devices
    resource: "https://github.com/antu58/paico/tree/main/server"
    title: "服务端节点、Agent、传输与设备会话实现"
  - id: runner
    resource: "https://github.com/antu58/paico/tree/main/node-runner"
    title: "Go 设备节点执行器"
  - id: notify
    resource: "/services/工作台事件广播与通知服务.md"
    title: "实时节点广播与生命周期同步"
  - id: live-progress
    resource: "本仓库 packages/protocol/protocol.go、node-runner/worker_live_progress.go、node-runner/worker_summary.go、server/worker_live_progress.go"
    title: "设备实时进度快照协议与观察器"
  - id: device-tools
    resource: "本仓库 packages/protocol/device_tools.go、server/device_tools.go、node-runner/device_tools.go、node-runner/github_toolbox.go、apps/web/src/components/DeviceToolsSection.tsx、apps/mobile/ios/PaiCo/DeviceTools.swift、apps/mobile/android/app/src/main/java/com/paico/mobile/DeviceTools.kt"
    title: "第三方工具注册表、主人接口与受控授权"
  - id: desktop-catalog
    resource: "本仓库 node-runner/agent_discovery.go、node-runner/toolbox_source.go、node-runner/toolbox_operations.go、node-runner/toolbox_logout.go、node-runner/model_catalog.go、apps/desktop/src/main.ts、apps/web/src/components/useDesktopInstalls.ts"
    title: "桌面工具仓清单与安装状态核实"
  - id: agent-probe
    resource: "本仓库 node-runner/account_cli.go、node-runner/worker_mcp.go、node-runner/user_cli.go、server/remote_agent_probe.go、server/agent_probe.go、server/devices.go、server/workers.go、packages/protocol/protocol.go"
    title: "设备远程扫描与引擎就绪契约"
  - id: agy-models
    resource: "本仓库 node-runner/agent_probe.go、node-runner/main.go、packages/protocol/agy.go、server/agy_preferences.go、server/devices.go、server/routing.go"
    title: "Agy 家族模型探测、Worker 参数还原及设备配置规范化"
generated: { by: "openai-codex/gpt-6.3-astra", at: "2026-12-25T12:19:51.707Z" }
---

# 节点体系与生命周期

电脑注册为节点（Node），可以作为派派的宿主（Host）。接到异步派工时，目标节点启动一个智能体执行实例（Worker）。同一节点可同时运行多个 Worker，派派的宿主和执行节点可以不同。

`node-runner` 通过 `packages/host` 注册、续票和发送心跳。Worker 状态与活跃列表共用连接写锁，节点管理进程、工作目录授权与命令持久化。[^host][^runner]

桌面、无头 Server 和受信云宿主在 `/ws/node` 注册时必须声明 `host_protocol=1`。缺失或小于 1 时，Core 在写入 `agent_nodes` 前以 WS 1008 `HOST_PROTOCOL_UPGRADE_REQUIRED` 关闭连接；iOS 和 Android 文件传输不声明宿主协议。[^managed-host]

登记、曾经配置、全部停用与当前就绪相互独立；浏览器、手机和未声明 Host v1 的节点不能托管派派。Core 按同代连接、有效登录、运行时与对话 Agent 判定就绪，派派另验主本状态。工作台与节点详情共用能力投影，节点或派派变化同步失效 nodes、bots、onboarding。[^host]

`turn.offer` 只预留三秒，不带正文；提交后才发 `turn.start`。Go 管理进程组，Node 24 通过私有 stdio 调用托管 CLI。受限对话的最低版本是 Codex 0.179.0、Claude Code 2.1.0、Gemini CLI 0.74.1 和 Pi Agent 1.11.0，不限制下载目标。体检和启动对话时，节点均检查当前可执行文件的必需参数，Codex 还核对禁用功能的实际状态。缺少能力或探测失败时不提供对话，保留符合条件的任务执行。Pi 只读静态认证和模型配置，禁用扩展、项目上下文与原生工具，拒绝命令式凭据。聊天中关闭命令、文件和原生 MCP 工具。Agy、OpenCode、Qwen Code、Kimi Code CLI 不能证明已禁用原生文件访问，仅作 Worker。跨节点执行必须经 Core 核验 `tool.call`，再交目标设备复核目录授权。断线使原代授权和未执行队列失效，收据可查但不自动重发。[^host]

Pi 按可执行文件身份缓存版本和能力，不缓存授权。首次聊天启动 RPC，同账号、派派、会话、权限、模型档位和工作区才可复用；每次推理使用独立上下文。节点最多保留两个进程，默认空闲 12 分钟回收。只常驻核心契约，其余已授权动作按名称经 `find_actions` 查询。完整成功正文可在 `message_end` 发布，工具请求需等成功终态且仍受原授权约束。[^host]

对话记忆由宿主暂存，Core 持久化回复后复核来源。只有当前连接、归属、会话、轮次和请求全部匹配，且 `turn.committed` 成功、带消息 ID 和 `memory_write:true` 时，宿主才按原消息证据提交。该字段缺失、撤权、取消或超时均不写。设备回执只读，不能将设备输出用作主人证据。[^host]

派派协作将可执行或协同的终端统一呈现为**「设备 / Devices」**（内部节点模型），设备登录即自动加入账户列表，并经 [工作台事件广播与通知服务](工作台事件广播与通知服务.md) 同步给同账号其他在线端：[^devices][^notify]

- **设备节点（`desktop` / `server` / `ios` / `android`）**：桌面端与独立服务器通过出站 WebSocket（`node-runner`）维持在线态；iOS / Android 登录或回前台自动注册为移动设备节点；原生客户端通过同一节点 WS 信令契约实现 P2P 收发。桌面/服务器与移动设备断线保留登记。
- **在线浏览器（`device_type=browser, ephemeral=true`）**：纯 Web 的 SSE 会话附浏览器 ID 与展示名，由通知服务与内存 presence 维护；15 秒服务端保活，断连 3 秒宽限，45 秒超时自动删除。远程能力均为 false，不能删除或作为传输目标，PostgreSQL 不保存记录，也不支持修改设备名称。
- **移除设备**：个人设备若未承载派派，且无活动 Worker 或未完成传输，均可随时硬删除（同步清理节点 Agent）；若该设备后续重新登录，则按全新节点记录重新注册并生成新的 `created_at`，其他在线端实时可见。

## 在线设备席位

可选[席位服务](../../../server/README.md#在线设备席位可选)按交互会话族计数，同族多标签和桌面执行器共用席位。签名托管宿主和显式 PAT 不计数。满额时只接受用户选择，不静默踢出设备。忙机保留原工作并阻断新派工；账号锁内复核预约、实时权益和忙闲后再交接。取消或升级释放预约，旧回执不能激活已取消的登录。[^seats]

## 受信托管宿主

Core 默认拒绝托管注册。受信签发服务与 Core 单独配置 `PAICO_TRUSTED_MANAGED_HOST_SECRET`。仅 `/internal/v1/managed-host` 接受一次性 `X-Pai-Managed-Host`，绑定有效账号、主体、设备、类型和最长 15 分钟的签发窗口，续期再绑定连接代次。账号注销立即断开；普通设备与用户接口仍要求网关身份。详见[签发格式](../../../server/README.md#受信托管宿主可选)。节点名或固定 ID 不构成授权。[^managed-host]

`cloud` 宿主只用 `engines:["managed"]` 或空数组上报可用性。心跳省略不改，重连重验。受信注册可用 `managed_models:true` 声明独立选模；该模式不创建 `node_agents`，由受信服务提供目录、解析双默认并复核每次派派覆盖。未声明时派派使用只读默认项。CLI、探测、Agent 和引擎管理受 `409 HOST_MANAGED` 保护。对话、记忆读取和双向跨节点 Worker 复用 Host v1 权限与任务绑定。本人可使用同代设备工具，会话附件绑定当前派派的宿主机，离线不改投。[^managed-host]

`PAICO_ONBOARDING_EXTENSIONS` 按账号控制中性扩展槽：`host_acquisition`、`node_detail`、`account_extensions`、`operations_panels` 和 `node.list.banner`。缺省关闭，显示入口不替代业务授权。[^managed-host]

## 第三方工具登录

主人在四端的桌面电脑或服务器详情查看 `nodes[].tools`。「第三方工具 → ＋」添加 GitHub；只显示已添加项，已有安装和连接自动识别。支持管理的设备接受 `POST /github/install` 或 `POST /github/uninstall`（相对下述入口）。实体电脑移除 GitHub 时删除托管副本和受管 Git 配置引用，停止探测，保留系统程序与个人登录；重新添加才恢复识别。实体电脑以 `gh auth status` 为准，Git 全局用户名只补充已验证的登录；扫描不读取凭据文件。工具不作为派派、Webhook 或 IM 操作开放。[^device-tools]

统一入口 `/api/v1/nodes/{node_id}/tools`。登录从 `POST /github/login/start` 开始，同一挑战内重复开始复用原会话，短时查询 `GET /login/{session_id}`。云电脑详情可用 `GET /login/current` 恢复。客户端只在弹窗中接收官方授权链接和设备码，浏览器授权返回前台后补查原会话，确认成功自动关闭弹窗并刷新工具状态；主动取消时 `POST /login/{session_id}/cancel`，会话 5 分钟超时。GitHub 不接收回调输入。确认退出调用 `DELETE /github`。工作台以 `node.updated` 补同步，数据库只存公开工具快照、会话标识和过期时间，不保留挑战。[^device-tools][^notify]

实体与受信托管设备均通过当前 WebSocket 连接处理工具请求。Core 在请求和回执时核对账号、节点和连接代次。[^device-tools]

## 设备配置与客户端更新

主人可修改设备别名、个人设备的默认对话与默认执行模型。派派可以查看和使用设备，不能通过模型工具改配置或停用引擎。[^devices]

主人在任一端的设备详情点「··· → 客户端更新 → 检查并更新」，直接调用 `POST /api/v1/nodes/{nodeId}/update`，请求体为空或 `{}`，不接收 URL、版本或强制参数。Core 核对本人归属、在线连接代次和桌面自更新能力，受理返回 202 `{node_id,status:"checking"}`，不代表安装成功。非法请求 400、非主人 403、找不到本人设备 404、离线、不支持或正在更新 409。客户端按设备事件回读进展和重连后的更新或回滚结果。[^maintenance]

派派调用 `devices.trigger_update` 时，主人须在原会话逐次确认，即使电脑空闲也不例外。确认后复核连接代次，和手动入口一样只向当前连接下发 `trigger_update`。旧客户端的 `PATCH` 仍接受布尔值 `auto_update`，不保存；电脑节点始终返回 `false`，历史值不授权更新。[^maintenance]

## 设备别名

所有持久节点（电脑、服务器和移动设备）保存账户自己的 `agent_nodes.alias`，字符串默认空；`name` 始终保留设备上报的原名。注册、重连和心跳仅更新上报信息，不覆盖别名。REST 节点投影同时返回 `name` 和 `alias`，有效名为 `alias.trim() || name`。[^devices]

`PATCH /api/v1/nodes/{nodeId}` 支持可选字符串 `alias`，去除首尾空白后长度为 0–60 个 Unicode 字符，禁止控制字符及换行；空字符串清除别名。允许与 `default_worker_engine` 独立或在同一事务写入。浏览器临时节点及其他账户节点不可修改。保存后提交 `node.updated`，设备显示名变化同时为关联任务提交 `task.updated`。执行路由、决策与确认卡、文件传输显示名及任务动态均采用有效名；`devices.list` 使用有效名 `name`、设备原名 `original_name` 和 `alias` 辅助派派识别及称呼。[^devices][^notify]

# 节点 Agent 与执行环境

- **执行器**：桌面和独立服务器共用 `node-runner`。无 CLI 也可保持设备在线，但不能接收对话。[^devices][^runner]
- **桌面安装状态**：目标电脑的工具仓按系统与架构提供托管清单。注册时只核对安装，后台再核实版本、登录、模型与额度，通过心跳上报。进入本机详情、打开「配置本机」或回到前台时，桌面端向当前账号和节点的运行进程读取安装与进度，不启动发现命令，也不提供手动扫描入口。对外的 `agent_probes` 不含本机路径。[^desktop-catalog][^agent-probe]
- **启用与切换**：首次上报已验证就绪的个人设备引擎自动登记；重新扫描不会覆盖显式禁用。Electron 管理本机开关，手机根据电脑或服务器上报的探测结果远程管理，不在手机上执行。未安装或未就绪返回 409（`AGENT_NOT_INSTALLED` 或 `AGENT_UNAVAILABLE`）。模型、思考档位变更触发 `node.agent.updated`，从后续派工生效。[^devices]
- **设备默认**：`PATCH /api/v1/nodes/{nodeId}` 可独立写入 `default_chat_model`、`default_worker_model`，省略保留、null 恢复自动选择。设备启用或目录变化时，按可用引擎和目录默认项分别补齐并保存。`is_cloud_pc`、`has_configured_agent` 用于排序，`ready_for_bots` 表示当前能建派。[^model-selection]
- **托管工具箱**：实体电脑按需安装 Codex、Agy、Claude Code、Gemini CLI、Pi Agent、OpenCode、Qwen Code 和 Kimi Code CLI，启用安装、手动体检和更新均查询官方最新稳定版。GitHub Release 资产按平台和 ID 校验 SHA-256，Agy 清单和 npm 包校验 SHA-512。拒绝预发布与降级，版本自检成功才切换当前账号节点 `state_dir/cli-toolbox/` 中的程序；运行中的任务固定版本。登录在设备本地完成，不从云端接收模型登录票据。真实探测区分 `not_installed`、`needs_login`、`ready`、`update_available`，有更新仍可运行，启用状态另计。桌面端忽略系统路径中的工具，卸载只作用于托管目录。禁止远端指定命令、路径或参数。[^maintenance][^desktop-catalog]
- **登录与退出**：Codex 没有可用缓存时，由托管程序的 `debug models --bundled` 提供内置可见目录，不发推理请求。就绪后由 Core 补齐两项默认。智能体菜单「退出登录」只清理该账号节点 `cli-home` 中对应工具的登录态，保留安装，复检后失效默认改选其他就绪模型，无候选则清空。[^desktop-catalog][^model-selection]
- **自定义渠道**：本人在线实体设备同时具备 `configure_agents`、`register_models` 时，可 `PUT /api/v1/nodes/{nodeId}/models` 登记本机已有渠道。传 `engine,provider,provider_name,model` 和可选 `thinking,speed`。重扫只接受已授权的自定义来源和真实档位，不创建端点、不传凭据、不覆盖官方名称。渠道名改动保留来源键，收到 `node.updated` 后回读目录和生效摘要。[^model-selection]
- **实体五段、托管四段**：`model_catalog` 和 `effective_*_model` 提供只读 `provider_label,model_label`；目录档位是建议，生效摘要才是当前值。`model_catalog` 按 `supports_chat`、`supports_worker` 过滤。以 `provider,model,thinking,speed` 表达选择，实体宿主另须 `engine` 区分同一供应商在不同 CLI 的登录。`reasoning` 与 `thinking` 同义。不支持调整的维度回显 `off`、`standard`，不传给 CLI。Pi 按登录目录解析模型与档位，OpenCode 使用 `provider/model`，Codex 服务档位以每个模型的声明为准。[^model-selection]
- **派派覆盖**：`PATCH /api/v1/bots/{id}` 带 `X-Pai-Host-Epoch` 和 `X-Pai-Host-Revision`。非空 `chat_model` 整项覆盖，null 跟随宿主默认。执行只用目标设备的配置，已派发任务续跑保留原选择。失效覆盖跟随设备默认，以 `inherited` 和 `effective_chat_model` 为准。[^model-selection]
- **账号 CLI 隔离**：Cursor 优先 `cursor-agent`；完整扫描核验 `agent --help`，快速扫描不执行通用别名。Copilot、Cursor 使用任务私有 HOME、凭据白名单和本任务会话标识。Pi Agent、OpenCode、Qwen Code、Kimi Code CLI 的登录与执行共用该账号节点的 `cli-home/`，不读取系统安装的配置。进度与结果只提取原生结构化消息并脱敏；本地 stdio MCP 只读设备规则，不获得派派的 HTTP 授权。[^agent-probe]
- **Agy 1.5.31**：本机快扫与个人执行均识别统一登录对。文件必须为单链接常规文件，主文件有效、会话标志恰好零字节；残缺或损坏时不能用旧凭据或模型缓存兜底。个人凭据隔离复制，启动前比对源摘要，结束清理。进度增量不作为最终答复，交互认证等待触发中止。[^foundation]
- **Agy 家族模型**：按模型 ID 的 `-low`、`-medium`、`-high`、`-xhigh`、`-max` 后缀（不区分大小写）归并为家族，移除显示名尾部的对应括号；`supported_thinking_levels` 按上述顺序列出探测到的档位。默认变体拆为 `default_model` 与 `default_thinking`；其他家族优先配置的档位，其次 `medium`、`high` 或首个支持档位。无后缀模型支持全档位；`gemini-pro-orchestrator*` 保留原模型和显示名，不传 `--effort`。同账户最新探测缓存用于执行时还原原始 `--model` 与对应 `--effort`；带后缀模型仍可执行及切换到已探测的同族档位，无缓存时透传模型与合法档位。Core 在对应节点目录支持后缀档位时规范化存量设备配置和执行路由。[^agy-models]

## 执行目录、排队与恢复

- **接单**：所有派工必须经过 Core，本机也不例外。Worker 使用目标节点的默认引擎和模型，在 `router-bot/` 维护设备记忆。执行规则与当前路径边界在输入中提供一次，自动加载文件避免重复注入，既有记忆保留。[^runner]
- **目录权限**：禁止上报本机登录凭据。无目标目录的实体机任务在 `state_dir/empty-work/<worker_id>/` 启动；显式路径受下述[三层检查](#本机原生项目归属)约束。[^maintenance]
- **保护用户文件**：有目标目录的本机 Worker 默认在独立副本中执行，保留依赖、未跟踪文件和 Git 忽略文件。macOS 优先 APFS 克隆，Linux 优先 OverlayFS 或 fuse-overlayfs，再尝试 reflink；不可用时独立复制。待决不发布，失败、取消或撤权丢弃；成功时按授权根复核基线，逐文件原子回写，冲突则保留变更与清单、在回执和报告中列出，节点不代为提交或推送。跨卷、超出预检规模或遇到管道、套接字时，有独立托管主目录和受支持沙箱的执行器可按授权根互斥直连本次目录；写入立即生效，失败或取消不回滚。[^runner]
- **排队**：最大工作占用默认 85%，限 50%–90%，托管宿主由部署端锁定。CPU 或可读 GPU 达到阈值时排队，约每秒复测，回落后按序放行；不按数量限流。Linux 优先使用容器 CPU 配额。排队项计入活跃心跳且可取消。同一任务在途去重，无法确认进程退出时不重启，连续三次启动异常后熔断。[^runner][^host]
- **续跑**：按 Worker 保存会话引用。仅使用本任务保存的标识和 CLI 公开事件，不读取厂商转录。公开标识首次出现即持久化。主人直发轮可查看、取消或引导本会话设备执行。排队时合并，运行时只中断当前步骤，保留工作区和上下文；首次标识到达前沿用任务和已有进展。原卡决策续跑仍校验本地引用。Unix 和 Windows 分别管理进程组。[^runner]

有效 `device_question`（兼容 `worker_question`） 即使混在正文或代码块中也转待确认；明确缺少执行能力则报失败。权限诊断仅在确认工作目录根本身受限时显示 `/`。[^runner]

## 远程按需扫描与启用

电脑和服务器以当前连接的完整探测结果判断就绪，启用列表单独维护。桌面电脑只上报工具仓支持的托管项；独立服务器还可配置或发现 `zcode`、`copilot`、`cursor`。引擎必须满足 `found=true` 且（`available=true` 或 `runnable=true`），主人方可远程启用并派工。[^agent-probe]

`POST /api/v1/nodes/{nodeId}/probe-agents` 无需请求体，仅本人在线个人电脑/服务器且声明 `supports_agents` 和注册能力 `probe_agents_supported` 时可调用。Core 在当前 WS 发送 `probe_agents_request`，用 32 位小写十六进制 `request_id` 匹配 `probe_agents_result`，等待上限 15 秒。成功为 200 `{node_id,agent_probes}`，其中探测清单可为空数组；错误为：[^agent-probe]

| HTTP 状态 | 含义 |
| --- | --- |
| 404 | 设备不存在或不属于当前账户 |
| 403 | 非设备所有者或非账户所有者 |
| 409 HOST_MANAGED | 受信托管节点不接受个人配置 |
| 409 | 离线（`AGENT_PROBE_OFFLINE`）、节点不支持探测（`AGENT_PROBE_UNSUPPORTED`）、无 Agent 能力（`AGENT_PROBE_UNAVAILABLE`）或正在扫描（`AGENT_PROBE_BUSY`） |
| 504 | `AGENT_PROBE_TIMEOUT`，节点或服务端等待超时 |
| 502 | `AGENT_PROBE_UNAVAILABLE`，其他扫描失败或结果无效 |

有效成功结果按连接顺序清洗并在同一事务更新 `agent_nodes.agent_probes` 和 `node_agents.ready`。发现列表按探测顺序提取 `found=true` 的引擎，与可运行、启用及在线就绪分开判断；保持原启用开关，变化通过 `node.updated`、`node.agent.updated` 与 SSE 增量同步。未匹配、重复、过期及旧连接结果不能更新当前设备；不传本机路径、任意命令、参数或凭据。[^agent-probe][^notify]

## 本机原生项目归属

主人直发轮次按设备提供 `user_home` 与 `working_folders`。`~` 由目标设备的用户主目录展开，不指向托管工具私有的 `cli-home/`。执行时只使用本次批准的目录，工具配置和凭据保持隔离。[^host][^maintenance]

主人直发时，skiff MCP 的 `find_actions` 可按「桌面」「添加目录」等词发现 `working_folders.request_grant`，由 `use_action` 调用。Host v1 直接提供 `request_folder_grant`。每次只为一台本人在线电脑或自建服务器申请 1–20 个已有目录，接受绝对路径和 `~/` 路径。外部 IM、Webhook、定时任务和回执不能申请。[^host][^maintenance]

原轮生成期间即可同意或拒绝文件夹申请，首个有效决定生效。主人在原卡确认后，原连接上的节点核实真实路径，跳过已授权目录，其余一次写入；拒绝或任一目录不合规时整批不添加。节点先上报授权列表，再回应成功。原轮释放会话后再处理回执；派工提交前已有终态回执时撤去过时正文。主人工作台同派派、同会话的嵌套设备回执由最后一个有效分支展示一次结论，父任务不自动结项。`node.updated` 触发设备列表同步。[^maintenance][^notify]

实体机采用三层轻护栏，限制工作范围，不承诺隔离同一系统用户下的所有读取。[^maintenance]

1. **本机授权**。桌面原生选择器支持多选添加、逐项移除，按服务、账号、设备隔离。主人也可在工作台直发会话中确认派派提交的[多目录申请](../../../server/README.md#工作文件夹申请)。历史工作、记忆、系统权限不能代替授权。
2. **入口校验**。Core 在派工前校验 `local_path` 的绝对路径和当前授权根，节点按真实路径和授权代次核对派工、排队开工、决策续跑和消息资源。主动选择单文件只授权当次运行器会话中的原文件。撤销拒绝排队与待决工作，停止关联在途进程树，保留用户文件。Codex 和 Agy 不因已登记项目或 Git 根扩大本次目录，禁止借父级 `.git` 或多根项目扩权；Agy 仅识别单根，续跑沿用原生会话 ID。禁止扫描未授权宿主目录。
3. **工具沙箱**。启动和续跑固定 Codex `workspace-write`、Agy `--sandbox`、Claude Code 内置沙箱，macOS 的 Gemini CLI、Qwen Code 使用 Seatbelt，其他系统不自动拉起容器。Pi Agent 限制可用工具，OpenCode 和 Kimi 不追加自动批准；均不承诺工作区外访问隔离。实际能力受系统和工具支持约束。详见[节点配置](../../../node-runner/README.md#本机工作文件夹授权)。[^maintenance]

## 两层设备记忆

电脑和服务器在 `state_dir/router-bot/` 保存设备记忆，与派派的明文记忆目录分开。[^runner]

- `MEMORY.md` 是启动时载入的事实索引（上限 64 KiB），一行一事实、带 `YYYY-MM-DD` 日期、新事实在前，及时清理过时条目。
- `memory/<topic>.md` 是按需读写的详细笔记，目录权限 0700；索引及主题内容不随规则刷新覆盖。两层只记录本机项目路径、环境依赖与排障经验，严禁保存密钥、令牌或凭据。

# Worker 生命周期、挂起决策与结果

每次设备执行在任务下记为一条 `device_run` 动态，`activity_id` 为 Worker ID；结束执行不自动关闭父任务。`worker-decision` 是另一条动态，确认时向 `POST /api/v1/sessions/{id}/worker-decision` 提交原卡的 `task_id`、`activity_id`（消息 ID）、`worker_id`、`question_id`、`option_id` 和可选 `custom_input`。Core 校验设备归属与当前待决问题。该续跑协议独立于[云端实时审批](云端大脑与调度服务.md#云端实时审批)。[^devices]

Worker 执行过程、工具调用和 stdout/stderr 留在节点本地。云端通过以下生命周期消息和 15 秒节点心跳感知 Worker 状态：[^devices][^runner]

| 消息 | 契约 |
| --- | --- |
| `worker_running` | Worker ID（续跑开工时附带 `command_id`/`decision_id`），标志着任务已从排队真正开始执行并写入服务端 `started_at` |
| `worker_question` | 固定结构化权限或决策挂起请求（`kind=permission/decision`、`title`、`summary`、`guide?`、`blocked_path?`、`options`、`allow_custom_input?`、`session_ref?`），`node-runner` 在工具/输出层逐行检测未解决的真实系统权限错误（`Operation not permitted`/`EACCES`/`Permission denied`/`Read-only file system`；内置文件护栏拒绝与成功摘要引用错误文本均不发权限卡；有未解决的结构化工具失败或真实失败证据才转为权限卡片）；服务端发卡前校验 32 轮上限后写入原会话 `worker-decision` 卡片并置 `waiting_user` |
| `worker_resume` / `worker_cancel` / `worker_command_ack` / `worker_reconcile` | 主人直发轮的追加引导与原卡决定共用至多 32 条有序历史，待决时只允许主人决定或取消。用户在原会话点选待决卡或通过 `POST /api/v1/workers/{id}/cancel` 取消排队/运行/待决任务后，服务端在同一事务写入 `worker_commands`（含外键级联清理与 `started_at`），提交后推送节点；原卡确认后的续跑先记为 `queued`，仍可取消。节点先持久化接单再回 `worker_command_ack`，服务端收到当前代次合法 ACK 后标记 `delivered_at` 并剥离载荷；仅 ACK 不算开工，收到运行帧才记为 `running`。断线或服务重启豁免尚未开工（`started_at IS NULL`）的排队续跑，节点重连后先发 `worker_reconcile` 按命令与决定 ID 对账，仅收到 `worker_reconcile_result` 的 `proceed` 才执行，收到 `canceled`/`drop` 立即丢弃，保证双端按命令及决定 ID 对账；已开工期间进程崩溃则明确回报中断而不盲目重跑 |
| `heartbeat` | `active_worker_ids`：当前活跃 Worker ID 集合（含排队中与等待用户确认中的任务）；空数组表示空闲 |
| `worker_report_chunk` | 长结果从执行引擎最终正文提取、脱敏后按 UTF-8 边界分块，每帧正文最多 32 KiB，携带总字节数和字节偏移。Core 按账户预留空间，复核连接、执行、任务代次和连续性。 |
| `worker_result` | 设备执行终态与脱敏摘要（最多 1,600 字符），空答复不能报成功。长报告核对字节数、SHA-256 和敏感内容后随终态原子发布。总量受存储配额和实际资源约束，未能保存时保留执行结果并提示报告不可用。[^runner][^devices] |
| `worker_progress_read` / `worker_progress_result` | 支持方注册声明 `worker_live_progress_supported=true`。服务端按需读取，通过顶层 RequestID 与 Worker ID 匹配回复；节点独立短协程读取内存快照。 |

服务端按账户、节点和连接代次刷新运行记录。连续明确心跳均缺少该 Worker 且距离最后活动满 45 秒，或节点心跳中断 45 秒、连接断开或换代时，除受重连对账保护的未开工续跑外，未结束执行收敛为失败并触发 `worker.updated`。节点侧仅从结构化最终答复提取文本，过滤已知凭据和常见凭据格式；失败只回传安全摘要。

派工拒绝返回 `code`、`reason`、`suggested_action`；执行失败通过 `worker_result.failure`、回执与 `tasks.list` 的设备活动传递同一结构。授权缺失或被撤销为 `folder_grant_required`，与主动取消分开。主人直发的派工拒绝可返回请求的目标绝对路径和可用的申请动作。错误详情不含凭据或原始日志。当前设备回报失败或取消时，只撤销该执行的待决问题，并重算会话待办；其他决定和父任务保留。[^maintenance]

## 按需查看实时进展

只读查询不申请存储写入租约。节点繁忙、超时或断开时返回数据库状态与提示，不中断任务。节点随现有流式扫描维护有界快照：`queued`（实时 1-based 队列位次）、`skills`、`launch`、`running`、`waiting_user`（待确认摘要）和 `finishing`。记录引擎、节点接单时间、已用时间、最近活动时间、静默秒数、当前动作、最多 12 条带时间和类别的精炼事件、最多 2 KiB 最近文本。凭据脱敏并按 UTF-8 边界截断，单次回包最多 4 KiB。终态或取消清除记录；连接结束释放快照，待确认记录超过 512 个时淘汰最早一项，无记录返回 `not_found`。观察不改变执行器生命周期、终态摘要及持久化协议，仅在派派查询时传输，不落库、不广播 SSE。[^live-progress]

# 节点负载与 Agent 套餐

`GET /api/v1/nodes` 与 `GET /api/v1/workspace` 的节点结构一致，支持以下可选字段（时间为 RFC3339；百分比 0–100）：[^devices][^runner]

| 字段 | 契约与来源 |
| --- | --- |
| `os_version?` | 设备真实操作系统版本（`server/migrations/001_initial.sql` 持久化至 `agent_nodes.os_version`）：`node-runner` 启动缓存采集 macOS/Linux/Windows 版本并随 `register`/`heartbeat` 上报，桌面端/iOS/Android 在设备注册上报，纯 Web 浏览器经 SSE `X-Skiff-Browser-OS` 透传至内存 presence；客户端接口与 `devices.list` 一并返回。 |
| `metrics?` | `cpu_percent?`、`gpu_percent?`、`gpu_name?`、`gpu_memory_used_mb?`、`gpu_memory_total_mb?`、`disk_used_bytes?`、`disk_total_bytes?`、`memory_used_bytes?`、`memory_total_bytes?`、`scope?`、`sampled_at?`。电脑/服务器每 30 秒随既有心跳采样 CPU、状态目录分区与内存；NVIDIA 探测每 60 秒缓存最忙卡数据。移动设备、浏览器省略。 |
| `agents[].quota?` | `scope?`、`label?`、`windows?: [{group?,name,used_percent,resets_at?}]`、`summary?`、`updated_at?`；scope 为 `user` 或 `shared`。`group?` 为通用模型分组名（无分组如 Codex 省略；Agy 按 `Gemini Models`/`Claude and GPT models` 分组并配标准 `7天窗口`/`5小时窗口`）。实体电脑和服务器注册后异步调用托管 Codex 的 `account/rateLimits/read`，仅取 5 小时和 7 天窗口，排除重置卡明细，不读取私有转录。通常缓存 5 分钟，任务结束或重置时可提前刷新，失败时最多沿用 10 分钟。迟到的后台读不能覆盖换号或手动重置结果[^runner]；Agy 每 5 分钟以 5 秒超时获取 `agy usage` 官方剩余比例并换算。未取得真实有效数据的字段或窗口省略。 |

`register`/`heartbeat` 通过 `metrics`、按 engine 映射的 `agent_quotas` 上报快照；服务端仅为当前账户节点、连接代次及已启用且广播的 Agent 持久化，显式空快照清除旧值。

## Codex 重置卡

| REST（前缀 `/api/v1`） | 契约 |
| --- | --- |
| `GET /nodes/{nodeId}/agents/{agentId}/reset-credits` | `{available_count,credits,quota?}`；卡片含 `id,title,description,status,reset_type,granted_at,expires_at`，时间为 Unix 秒，`credits:null` 表示仅知张数。 |
| `POST /nodes/{nodeId}/agents/{agentId}/reset-credits/consume` | 可空 `credit_id`、可省略 `idempotency_key`（服务端生成 UUID）；返回 `{outcome,available_count?,credits?,quota?}`，结果为 `reset`、`nothingToReset`、`noCredit`、`alreadyRedeemed`。 |

仅账户所有者可操作在线节点已启用的 Codex。Core 用 `request_id` 在当前连接匹配 `codex_reset_credits_read` / `codex_reset_credits_consume` 与 `codex_reset_credits_result`；节点经独立的 `codex app-server` stdio v2 JSON-RPC 查询、兑换并复读额度，继承 `CODEX_HOME` 和代理环境，20 秒超时并回收子进程。卡片实时查询，不落库；连接代次、Agent 归属和启用状态约束额度写入，官方额度变化产生 `node.agent.updated` 和 `node.updated`。凭据与账户标识始终留在节点。[^devices][^runner]

# 远程协作能力

| 优先级 | 能力 | 核心机制 |
| --- | --- | --- |
| **1** | **WebRTC 点对点文件传输** | 发送端通过 DataChannel 连接在线接收节点，优先直连，必要时经 coturn 转发加密数据包；Core 只处理信令与状态，不提供 HTTP 文件中转。默认使用 STUN 组合（`stun.miwifi.com:3478`、`stun.cloudflare.com:3478`），接收端启用 mDNS 查询兼容 Safari `.local` 候选并对单条异常候选容错；25 秒握手超时，自动保存、SHA-256 校验与同名防覆盖，成功推轻量 Toast、非主动取消失败写入持久化通知中心。 |
| **2** | **远程交互终端** | 对在线且声明终端能力的自有设备签发单次短效 WebSocket 票据，直连本机 PTY（Go `go-pty`），Web / Electron 采用 `xterm.js`，移动端采用原生实时终端视图。 |
| **3** | **应急远程桌面** | 按需在目标设备显式开启（`SKIFF_ENABLE_REMOTE_DESKTOP=true`），经认证的二进制 WebSocket 隧道桥接本机回环 VNC 服务，四端统一通过内置 `noVNC` 查看与操控。 |

## 文件传输协议

- 发送方通过 `POST /api/v1/transfers` 创建会话（file_name、file_size、sha256、target_node_id、可选 source_node_id；Web 来源为空且显示 Web），目标须有在线节点 WS 且声明 supports_file_transfer。
- 创建、查询活跃会话与接收端 WS offer 的传输记录携带 `ice_servers: [{urls, username?, credential?}]`。各端保留 host、srflx 和 relay 候选，由 ICE 优先选择直连；显式空数组仅使用本机候选，旧服务端缺省该字段时才使用客户端原有 STUN。凭据不进入 SSE、持久化通知或终态记录。[^transfer-ice]
- Core 的 `SKIFF_STUN_URLS` 默认使用上述两台 STUN，空值禁用 STUN。`SKIFF_TURN_URLS` 为逗号分隔的 `turn:` / `turns:` 地址（如 `turns:turn.example.com:5349?transport=tcp`），须同时设置与 coturn 共用的 `SKIFF_TURN_SECRET`。通过 `use-auth-secret` 验证临时用户名（Unix 到期秒数与随机标记）及 Base64 编码的 HMAC-SHA1；`SKIFF_TURN_TTL_SECONDS` 默认 600 秒。密钥不下发，双方时钟须同步；未启用 TURN 时仍可直连。[^transfer-ice]
- 发送方 `POST /api/v1/transfers/{id}/signals` 发送 offer 与 ice_candidate（安全忽略空结束候选），目标节点通过 `transfer_signal` WS 消息接收并返回 answer/ICE；发送方由 `transfer.signal` SSE 即时唤醒并辅以 300ms fallback 轮询按 seq 游标 GET 同一路径。DataChannel `skiff-file` 有序可靠：metadata JSON、最大 64 KiB 二进制消息、end JSON；接收端每 250ms 或 256 KiB 回报进度，校验后报告 completed 与 saved_path，或将权限/校验/连接真实原因报 failed。
- `connecting → transferring → completed/failed` 状态、文件名/大小、方向、进度、保存路径与失败原因由 `transfer.updated` SSE 和会话查询获取；服务端会话及信令仅内存存储，终态最多保留 2 分钟，无持久化传输表。完成时服务端推送 `toast` SSE（`kind=transfer.completed`）；发送方 `POST /api/v1/transfers/{id}/fail` 支持 `canceled` 与 `reason`（主动取消仅收敛不打扰，真实失败/超时/断连持久化写入 `user_notifications` 的 `transfer.failed` 点亮小铃铛红点）。服务端将 `connection_failed` 和旧客户端英文错误归一化为中英双语通知；客户端按当前语言显示。本机文件自动保存到系统下载目录或用户在桌面设置中指定的目录。
- 原生移动端实现相同 WS 与 DataChannel 契约、自动保存和提醒，iOS 保存到系统「文件」可见的 App Documents（也可选择授权目录），Android 使用公共 Downloads/Skiff 或 SAF 授权目录；系统挂起应用时不保证持续接收。

[^transfer-ice]: `server/transfer_ice.go`、`server/transfers.go`、`server/notifications.go`、`server/p2p_transfer_test.go`、`node-runner/transfers.go` 及各端传输实现。
[^agy-models]: `node-runner/agent_probe.go`、`node-runner/main.go`、`packages/protocol/agy.go`、`server/agy_preferences.go`、`server/devices.go`、`server/routing.go`。
[^devices]: `server/devices.go`、`server/worker_commands.go`、`server/worker_decisions.go`、`server/host_projection.go`、`server/managed_host.go`、`server/codex_reset_credits.go`。
[^managed-host]: `server/managed_host.go` 校验签名并核销授权；`server/managed_host_test.go` 覆盖双连接、只读门禁、工具与扩展位。
[^host]: `packages/host/connection.go`、`packages/host/worker.go`、`packages/protocol/host.go`、`packages/protocol/testdata/host-v1/`、`server/host_state.go`、`server/host_link.go`、`server/host_turn.go`、`node-runner/host.go`、`node-runner/host_pi.go`、`runtime/bot-runtime/host.mjs`。
[^runner]: `node-runner/telemetry.go`、`node-runner/codex_reset_credits.go`、`node-runner/worker_report.go`、`server/task_reports.go`、`node-runner/worker_commit.go`、`node-runner/cloud_paths.go`、`node-runner/worker_summary.go`、`node-runner/project_root.go`、`node-runner/codex_reset_credits.go`、`node-runner/telemetry.go`、`node-runner/shared_host.go`、`node-runner/main.go`、`node-runner/router_bot.go`、`node-runner/worker_sessions.go`、`node-runner/worker_queue.go`、`node-runner/worker_state.go`、`node-runner/worker_skills.go`、`node-runner/proc_unix.go`、`node-runner/proc_windows.go`、`packages/protocol/protocol.go`、`packages/protocol/worker_question.go`、`packages/protocol/telemetry/`。
[^notify]: [工作台事件广播与通知服务](工作台事件广播与通知服务.md)。
[^live-progress]: `packages/protocol/protocol.go`、`node-runner/worker_live_progress.go`、`node-runner/worker_summary.go` 与 `server/worker_live_progress.go`。
[^device-tools]: `packages/protocol/device_tools.go`、`server/device_tools.go`、`node-runner/device_tools.go`、`apps/web/src/components/DeviceToolsSection.tsx`、iOS `DeviceTools.swift`、Android `DeviceTools.kt`。
[^desktop-catalog]: 设备进程确定支持项，Electron 主进程校验本机身份，设备详情与新手配置共用状态读取逻辑。
[^agent-probe]: `server/remote_agent_probe.go`、`server/agent_probe.go`、`server/devices.go`、`server/workers.go`、`packages/protocol/protocol.go`。
[^model-selection]: 目录与参数映射、设备配置和单派覆盖的正反例，以及合成供应商回环测试。
[^maintenance]: 托管版本和探测状态、工作文件夹授权与撤销、执行参数、客户端更新的接收条件及安全原因分类。
[^foundation]: `node-runner/agy_profile.go`，Agy 登录对校验与执行隔离。
