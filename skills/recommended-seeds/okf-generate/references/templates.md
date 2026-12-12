# OKF v0.3 中文研发文档模板

按需选用模板，替换 `<占位符>`，**删除没有来源支撑的字段与空章节**。所有模板均遵循 v0.3 规则：时间戳与 actor 加引号、Frontmatter 路径字段以 `/` 开头、正文链接用相对路径、关键论断配 `[^source-id]` 脚注。

## 1. 项目概览（`Project`）

````markdown
---
type: Project
title: <项目名称>
description: <一句话说明项目定位、核心业务价值与系统边界。>
tags: [项目概览, <领域标签>]
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
sources:
  - id: repo-readme
    resource: <仓库 README 链接或说明，如 仓库根目录 README.md>
    title: <项目说明文档>
---

<1~3 段概述系统目标、服务对象、核心能力与明确的非目标边界。>[^repo-readme]

# 系统架构

```mermaid
flowchart LR
  A[客户端] --> B[业务网关]
  B --> C[核心服务]
```

# 核心模块

- [用户服务](services/用户服务.md) - 负责账号认证与权限管理。

[^repo-readme]: <项目说明文档>
````

## 2. 服务 / 模块（`Service`）

````markdown
---
type: Service
title: <服务名称>
description: <一句话说明该服务的职责边界与拥有的数据/能力。>
resource: <代码目录或部署标识，如 https://github.com/org/repo/tree/main/services/user>
tags: [后端, <模块标签>]
x-owner: <负责团队或角色，若无来源可删除>
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
sources:
  - id: user-svc-src
    resource: <源码路径描述或 URL>
    title: <服务入口与核心实现源码>
---

<1~2 段说明服务的业务职责、部署形态与关键约束。>[^user-svc-src]

# 职责

- <核心职责 1>[^user-svc-src]

# 依赖

- 依赖 [认证网关](../integrations/认证网关.md) 完成令牌校验。
- 读写 [用户表](../tables/用户表.md)。

# 对外接口

- [获取当前用户信息](../apis/获取当前用户信息.md)

# 运维与约束

- <关键配置、限流、幂等或容错约束>[^user-svc-src]

[^user-svc-src]: <服务入口与核心实现源码>
````

## 3. API 接口（`API Endpoint`）

````markdown
---
type: API Endpoint
title: <接口中文名>
description: <一句话说明接口用途与核心副作用。>
resource: <方法与路径，如 https://api.example.com/v1/orders 或 路由说明>
tags: [接口, <业务域>]
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
sources:
  - id: order-api
    resource: <控制器源码或 OpenAPI 说明/URL>
    title: <接口实现源码 / OpenAPI 定义>
---

<一句话交代调用方、业务前提与幂等性说明。>[^order-api]

# 契约

- 方法与路径：`POST /api/v1/orders`
- 所属服务：[订单服务](../services/订单服务.md)

# 鉴权

- <Bearer Token / 角色权限 / 租户隔离规则>[^order-api]

# 请求参数

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `item_id` | string | 是 | 商品唯一标识 |

# 响应结构

```json
{
  "order_id": "ord_123456",
  "status": "created"
}
```

# 错误码

| HTTP / 业务码 | 触发条件 | 处理建议 |
| --- | --- | --- |
| `409` / `DUPLICATE_ORDER` | 重复提交同一幂等键 | 返回已创建订单或提示用户刷新 |

[^order-api]: <接口实现源码 / OpenAPI 定义>
````

## 4. 数据表 / 模型（`Table` / `Data Model`）

````markdown
---
type: Table
title: <表中文名>（`<table_name>`）
description: <一句话说明每行数据代表什么业务事实（粒度）。>
resource: <库表 URI，如 postgresql://prod/app/orders>
tags: [数据库, <业务域>]
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
sources:
  - id: orders-migration
    resource: <迁移脚本路径描述或 URL>
    title: <数据库建表迁移文件>
---

<说明表粒度、数据生命周期、软删策略及分库分表/索引注意事项。>[^orders-migration]

# 结构

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | `uuid` | PK | 订单主键 |
| `status` | `varchar(32)` | NOT NULL | 订单状态 |

# 关系与读写方

- 写入方：[订单服务](../services/订单服务.md)
- 关联表：[用户表](用户表.md)（通过 `user_id` 关联）

[^orders-migration]: <数据库建表迁移文件>
````

## 5. 异步事件（`Event`）

````markdown
---
type: Event
title: <事件名>（`OrderCreated`）
description: <一句话说明事件在何时发布及承载的业务事实。>
tags: [事件, <业务域>]
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
sources:
  - id: event-schema
    resource: <事件定义源码描述或 URL>
    title: <事件 Schema 定义>
---

<说明触发时机、顺序保障与消费幂等要求。>[^event-schema]

# 载荷

```json
{
  "event_id": "evt_001",
  "order_id": "ord_123456",
  "occurred_at": "2026-12-04T09:00:00+08:00"
}
```

# 生产者与消费者

- 生产者：[订单服务](../services/订单服务.md)
- 消费者：[通知服务](../services/通知服务.md)

# 重试与死信

- <重试退避策略、幂等键与死信队列处理方式>[^event-schema]

[^event-schema]: <事件定义源码描述或 URL>
````

## 6. 运维排障手册（`Runbook`）

````markdown
---
type: Runbook
title: <故障场景或操作任务>
description: <一句话说明何时启用本手册及预期恢复目标。>
tags: [运维, 排障]
stale_after: "<仅在有明确复审周期时填写，如 2027-06-01>"
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
sources:
  - id: ops-doc
    resource: <告警配置或运维记录说明/URL>
    title: <告警规则与排障记录>
---

# 触发条件

- <告警名称、阈值或用户侧故障现象>[^ops-doc]

# 影响范围

- <受影响服务、接口与用户范围>

# 排查检查

1. <只读检查命令或日志/监控指标确认步骤>

# 处置步骤

1. <可执行恢复步骤>

# 回滚与升级

- 回滚条件与方式：<说明>
- 升级联系人：<仅在有明确来源时填写>

[^ops-doc]: <告警规则与排障记录>
````

## 7. 架构决策（`Architecture Decision`）

````markdown
---
type: Architecture Decision
title: ADR-<编号>：<决策主题>
description: <一句话概括核心决策与取舍。>
tags: [架构决策, <技术域>]
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
sources:
  - id: adr-source
    resource: <评审纪要 / PR 链接 / 设计文档>
    title: <架构评审记录>
---

# 背景

- <驱动本次决策的业务约束、性能/成本/合规背景>[^adr-source]

# 决策

- <最终选定的方案及适用边界>[^adr-source]

# 备选方案

- 方案 A：<简述及未采纳原因>

# 影响与后续

- 正面收益：<说明>
- 已知代价与约束：<说明>

[^adr-source]: <架构评审记录>
````

## 8. 废弃 / 改名迁移占位（`status: deprecated`）

````markdown
---
type: Service
title: <旧概念名称>
description: 该概念已废弃，已被<新概念名称>替代。
status: deprecated
superseded_by: /services/<新概念名称>.md
generated: { by: "<tool>/<model>", at: "<YYYY-MM-DDTHH:MM:SS+08:00>" }
---

本概念已废弃，请改看 [<新概念名称>](<新概念名称>.md)。<简述废弃或迁移原因。>
````

## 9. 根目录 `index.md`（仅根索引带 Frontmatter）

````markdown
---
okf_version: "0.3"
title: <项目知识库名称>
description: <一句话说明本知识包的覆盖范围与适用查询场景。>
---

# <项目知识库名称>

* [项目概览](项目概览.md) - 系统目标、边界与总体架构。
* [服务模块](services/index.md) - 核心微服务与模块职责。
* [接口契约](apis/index.md) - 对外与内部接口说明。
* [数据表](tables/index.md) - 核心持久化表结构与关系。
* [运维手册](runbooks/index.md) - 故障排查与发布应急流程。
* [架构决策](decisions/index.md) - 关键技术选型与取舍记录。
````

## 10. 子目录 `index.md`（无 Frontmatter）

````markdown
# 服务模块

* [用户服务](用户服务.md) - 负责账号认证、会话令牌与权限校验。
* [订单服务](订单服务.md) - 负责订单创建、状态流转与对账。
````

## 11. `log.md`（无 Frontmatter，最新日期置顶）

````markdown
# 文档更新日志

## 2026-12-04

* **新增**：基于服务端源码初始化 [用户服务](services/用户服务.md) 与 [用户表](tables/用户表.md)。
* **废弃**：将 [旧认证接口](apis/旧认证接口.md) 标记为 `deprecated`，指向新版 OAuth2 接口。
````
