# 派派协作（PaiCo）· 模块地图

## 从用户操作追到结果

用户在 [Web](apps/web/)、[桌面](apps/desktop/) 或 [iOS / Android](apps/mobile/) 发消息。边缘把请求送到 [Gateway](platform/gateway/)，由 [Identity](platform/Identity/) 提供身份；[Core](server/main.go) 校验资源归属，写入会话，交给派派当前的宿主。

1. **理解与执行**：[Core](server/host_turn.go) 按模型窗口投影历史，同一连接分片交付；[宿主](packages/host/) 带上本轮工具和技能索引，[运行时](runtime/bot-runtime/) 按需读取正文。成功答复才推进整理边界，记忆由宿主落盘。
2. **协作与叫停**：[任务](server/tasks.go) 绑定话题、派派和决策卡。需要设备时，[派工](server/dispatch_task.go) 通过 Host v1 交给 [node-runner](node-runner/)，回执按任务代次与执行尝试结算。短断线保留 45 秒对账，重连续接存活执行、补交未确认结果；叫停撤销排队项并停进程树。
3. **回到屏幕**：临时文字经 Redis 广播；正式消息、任务状态与待发布事件同事务写入 PostgreSQL。[独立通知服务](server/notification/) 经 SSE 按账号推送。各端按轮次和序号合并为一条主答复，断线向 [Core 补读增量](server/workspace_delta.go)，不用定时器轮询业务列表。

## 状态归属与改动入口

| 要改什么 | 权威落点与影响 | 定向验证 |
| --- | --- | --- |
| 身份与工作台 | [Core](server/workspace.go) 按账号投影设备、派派、会话和可用性；登录凭据由客户端隔离 | [鉴权](tests/auth/index.md) · [工作台与 SSE](tests/workspace/index.md) |
| 消息、话题与附件 | [消息](server/messages.go) 与 [话题](server/topics.go) 管归属；[文件服务](platform/file-platform/) 管内容，预览仍需授权 | [聊天](tests/chat/index.md) · [话题路由](arch/reviews/topic-routing.md) |
| 对话建派与删派 | 主人直发生成不可改的提案。删派只指向同账号另一位派派；确认时复核快照、代次和占用，删除与结算原卡同事务，提交后同步宿主 | [工作台](tests/workspace/index.md) |
| 上下文与记忆 | [分片交付](server/context_delivery.go) 由 Core 对账；[宿主记忆](packages/host/memory.go) 保存在派派自己的目录，客户端只读更新时间 | [记忆](tests/memory/index.md) |
| 多派协作、确认与取消 | Core 管原任务、回执和卡片；设备管实际进程，二者按[执行边界](arch/reviews/worker-runtime.md)对账 | [任务](tests/tasks/index.md) · [跨端场景](tests/scenarios/index.md) |
| 设备与托管宿主 | [共享协议](packages/protocol/) 定义能力；宿主上报模型目录和运行状态。开源端只提供受信接入契约 | [设备](tests/devices/index.md) |
| 技能与 MCP | [推荐种子](server/assets/skills/recommended-seeds/) → [平台目录](server/platform_skills.go) → 个人版本 → 派派挂载。节点缓存只读；安装与挂载分开 | [扩展](tests/extensions/index.md) |
| IM、Webhook 和密钥 | [入口](server/ingress.go) 核验来源与准入；[密钥](server/secrets/) 按授权引用，外发另验权限 | [外部入口](tests/ingress/index.md) |
| 发布与外部服务 | [部署](deploy/) 装配数据库、Redis、事件、文件、推送和网关；[平台快照](platform/) 由[同步脚本](scripts/sync-platform-base.py)核对路径、模式与内容 | [运维](tests/operations/index.md) · [止损](OPS.md) |

跨模块细节见[边界](arch/boundaries.md)，历史反例按需查[分域记录](arch/lessons/index.md)。改协议时从生产者追到各端实际消费与恢复路径。
