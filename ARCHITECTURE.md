# 派派协作（PaiCo）架构

## 产品目标

普通用户可以把一句话变成持续跟进的任务，开发者可以让派派在自己的电脑上改代码、跑验证。多位派派能分工、交接和复核；用户换一台设备也能接着看进度、作决定或叫停。

## 系统全景与核心链路

```text
Web / 桌面 / iOS / Android
  ├─ 请求与回读 ↔ 网关 ↔ Core（skiff-server）↔ PostgreSQL
  │                       ├─ 派工与回执 ↔ 实体电脑 node-runner
  │                       └─ 派工与回执 ↔ 派派空间（租户隔离容器）
  │                                        ↑ 分配与启停
  │                                  商业控制面（可选）
  └─ 实时更新 ← 网关 ← skiff-notification（SSE）← Redis ← Core
```

**从提问到交付。** 网关认证后，Core 把消息交给派派所在的宿主。Core 按实际模型窗口投影历史，长请求在同一连接分片传输。成功答复才提交整理边界和原文引用。宿主带上本轮工具和技能索引，派派按需检索记忆、读取技能正文。需要操作文件时，Core 派工到授权设备；执行结果沿原任务返回，需用户决定时回到原卡。对话建派、删派以不可变提案结束主人直发轮，无回调。删派只绑定同账号另一位派派；主人确认时复核目标快照、任务代次与占用，在手删事务内删除并结算原卡，提交后同步宿主。

**从派工到确认。** Core 按任务代次和执行尝试结算。设备短暂失联保留 45 秒对账窗口，重连只续接存活的执行和补交未确认的结果。取消或上游中止同时撤销关联排队项并停止进程树。[执行边界](arch/reviews/worker-runtime.md)

**从出字到同步。** 每轮至多一条主答复，工具仅留一组标签与状态。临时文字分片直接经 Redis 广播；正式消息和任务状态写入 PostgreSQL，同一事务记录待发布事件。独立通知服务按账号推送，四端按轮次和序号合并分片，断线后向 Core 补读，不轮询业务列表。

**双仓装配（Plan B）。** 开源仓可独立运行，提供受信托管宿主接口。商业仓只读装配锁定的开源提交，另接派派空间的租户分配、容器管理与用量计量。

## 核心模块地图

| 模块 | 职责 | 核心代码 | 边界与错题 |
| --- | --- | --- | --- |
| 对话与流式消息 | 隔离会话和草稿，合并实时正文与最终消息 | [apps/](apps/) · [server/notification/](server/notification/) | [流式反馈](arch/reviews/t096.md) · [任务与同步](arch/boundaries.md#任务与同步) · [错题](arch/lessons/chat-and-streaming.md) |
| 长期记忆 | 宿主在原生文件目录维护 `MEMORY.md` 和 `memory/`，成功提交后落盘 | [packages/host/memory.go](packages/host/memory.go) · [bot-runtime](runtime/bot-runtime/) | [读写](arch/reviews/memory-write.md) · [错题](arch/lessons/memory-and-context.md) |
| 任务与多派协作 | 按任务交接，确认卡绑定原任务和活动 | [server/tasks.go](server/tasks.go) · [dispatch_task.go](server/dispatch_task.go) | [协作](arch/boundaries.md#任务与同步) · [错题](arch/lessons/tasks-and-collaboration.md) |
| 设备与派派空间 | 按宿主选择模型、联网和工具，隔离本机与云端执行 | [node-runner/](node-runner/) · [packages/host/](packages/host/) | [设备与云电脑](arch/boundaries.md#设备与云电脑) · [云空间配额](arch/boundaries.md#云空间配额) · [错题](arch/lessons/devices-and-cloud.md) |
| 外部入口与密钥 | IM、Webhook 按信任策略准入；设备按授权引用注入密钥 | [server/ingress.go](server/ingress.go) · [secrets/](server/secrets/) | [准入与授权](arch/boundaries.md#准入与授权) · [错题](arch/lessons/ingress-and-security.md) |
| 双仓与平台快照 | 按提交装配，核验共享文件的路径、模式和内容 | [platform/](platform/) · [sync-platform-base.py](scripts/sync-platform-base.py) | [共享源](arch/reviews/shared-sources.md) · [错题](arch/lessons/platform-and-release.md) |

## 核心信条

1. **原生优先**：复用系统与 Agent 能力，直接在原工作区执行。
2. **事实闭环**：每种状态只有一个权威来源，验证到用户实际看到的结果。
3. **内核聚焦**：围绕记忆和任务协作，只给模型基础规则和本轮契约。
4. **单层守门**：入口验身份，资源层验归属；准入、密钥与外发分别授权。
5. **安静默认**：用户有明确意图才扫描、索权或唤醒设备。
6. **推翻清场**：拆净旧链路，保留安全拒绝与可复现的反例。

## 架构错题本索引

按需选读：[对话](arch/lessons/chat-and-streaming.md) · [记忆](arch/lessons/memory-and-context.md) · [任务](arch/lessons/tasks-and-collaboration.md) · [设备](arch/lessons/devices-and-cloud.md) · [入口](arch/lessons/ingress-and-security.md) · [平台](arch/lessons/platform-and-release.md)。另见[评审条件与合流裁决](arch/lessons/index.md)。
