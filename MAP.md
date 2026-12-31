# 派派协作（PaiCo）· 模块地图

## 从用户操作追到结果

用户在 [Web](apps/web/)、[桌面](apps/desktop/) 或 [iOS / Android](apps/mobile/) 发消息。边缘把请求送到 [Gateway](platform/gateway/)，由 [Identity](platform/Identity/) 提供身份；[Core](server/main.go) 校验资源归属，写入会话，交给派派当前的宿主。

1. **理解与执行**：[Core](server/host_turn.go) 按模型窗口投影历史，同一连接分片交付；[宿主](packages/host/) 带上本轮工具和技能索引，[运行时](runtime/bot-runtime/) 按需读取正文。成功答复才推进整理边界，记忆由宿主落盘。
2. **协作与叫停**：[任务](server/tasks.go) 绑定话题、派派和决策卡。需要设备时，[派工](server/dispatch_task.go) 通过 Host v1 交给 [node-runner](node-runner/)，Core 按任务代次和执行尝试结算。[短断线](decisions/worker-reconnect.md)保留 45 秒对账，重连续接存活执行、补交未确认结果；叫停撤销排队项并停进程树。
3. **回到屏幕**：临时文字经 Redis 广播；正式消息、任务状态与待发布事件同事务写入 PostgreSQL。[独立通知服务](server/notification/) 经 SSE 按账号推送。各端按轮次和序号合并为一条主答复，断线向 [Core 补读增量](server/workspace_delta.go)，不用定时器轮询业务列表。

## 状态归属与改动入口

| 要改什么 | 权威落点与影响 | 定向验证 |
| --- | --- | --- |
| 身份与工作台 | [Core](server/workspace.go) 按账号投影设备、派派、会话和可用性；登录凭据由客户端隔离 | [鉴权](tests/auth/index.md) · [工作台与 SSE](tests/workspace/index.md) |
| 消息、话题与附件 | [消息](server/messages.go) 在[话题](server/topics.go)内按 [`position`](decisions/message-order.md) 排序；[文件服务](platform/file-platform/)管内容。转题引用原消息附件，预览仍按原件鉴权 | [聊天](tests/chat/index.md) · [拆题](tests/chat/checklist.md#主会话与话题) |
| 对话建派与删派 | 主人直发生成不可改的提案。删派只指向同账号另一位派派；确认时复核快照、代次和占用，删除与结算原卡同事务，提交后同步宿主 | [工作台](tests/workspace/index.md) |
| 上下文与记忆 | Core 对账[分片交付](server/context_delivery.go)，确认对话轮次成功后，[宿主](packages/host/memory.go)才向本派目录提交记忆。只读已提交版本，不从历史恢复已撤回内容 | [记忆](tests/memory/index.md) |
| 多派协作 | [定向交接](server/bot_collaborations.go) 按 `target_task_id` 回到目标任务；否则主会话对主会话，话题按同源键复用活跃副本。回执沿同代原卡返回 | [协作话题](tests/tasks/checklist.md#协作话题) · [跨端场景](tests/scenarios/index.md) |
| 任务与决定 | Core 以 `items` 为准，派派只改自己的任务。`needs_you` 只汇总待办，决定按[原卡](server/README.md#会话决策)的 `task_id + activity_id` 提交。单次执行完成不自动关闭显式父任务，结项不等于停进程 | [任务](tests/tasks/index.md) |
| 设备与托管宿主 | 宿主按[共享协议](packages/protocol/)上报模型目录和运行状态，客户端不推断能力。[暂停接单](server/device_work.go)不断开连接，重连不恢复接单。开源端只提供受信托管接入契约 | [设备](tests/devices/index.md) |
| 技能与 MCP | [推荐种子](server/assets/skills/recommended-seeds/) → [平台目录](server/platform_skills.go) → 个人版本 → 派派挂载。节点缓存只读；安装与挂载分开 | [扩展](tests/extensions/index.md) |
| IM 与 Webhook | [入口](server/ingress.go)逐请求裁决[准入](docs/okf/integrations/连接器与飞书机器人.md#入口信任)，默认待批不执行。话题落点不授予主人权限；回发公开终态前复核原目标和策略版本 | [外部入口](tests/ingress/index.md) |
| 发布与外部服务 | [部署](deploy/) 装配数据库、Redis、事件、文件、推送和网关；[平台快照](platform/) 由[同步脚本](scripts/sync-platform-base.py)核对路径、模式与内容 | [运维](tests/operations/index.md) · [止损](OPS.md) |

## 容易混淆的跨端边界

- **准入与授权**：Core 用同一套[工具策略](server/tool_policy.go)签发和复核 `allowed_tools`。协作、回执和记忆不能扩大授权。资源另验归属和代次，外发另验目标。实时批准只对原请求有效，`full_auto` 不跳过业务确认。
- **实体与托管**：[实体机原地执行](decisions/native-execution.md)与本机对话、云端隔离。[托管宿主](server/README.md#受信托管宿主可选)的模型目录和默认值来自受信服务，不走本机探测；关闭执行或选定来源失效时拒绝新派工。
- **密钥与作业**：[密钥](server/secrets/)只按 `secret_refs` 在[目标设备的执行子进程](docs/okf/services/密钥库与设备注入.md#派派与设备执行)中注入，原值不回传模型、不写入作业或记忆。IM 和 Webhook 不授予密钥操作或挂载权。
- **同步与提醒**：SSE 触发补读，系统提醒只认 Core 写入的 `notification_intents`。[推送](server/notification/push_dispatcher.go)按 `notice_id` 去重，同轮待决卡优先于重要结果，普通进度不推送。

改协议时从生产者追到各端实际消费与恢复路径。
