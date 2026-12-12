# 可核验计算（Attested Computation）编写指南

本参考对应 OKF v0.3 SPEC.md §10。**仅当你拥有经审批/权威来源的计算逻辑（如正式 SQL、dbt 模型、已评审统计脚本）时**，才编写 `Attested Computation`；严禁 AI 自行编造计算代码冒充权威口径。

## 编写要点

1. 单独建概念文件，设 `type: Attested Computation`（通常放在 `computations/` 目录）。
2. 必填 `runtime`（如 `postgres`、`bigquery`、`python`、`dbt`）。
3. 在 `parameters` 中声明允许外部传入的参数列表 `{ name, type, required }`（`name` 和 `type` 必填，`required` 默认 `false`；常用类型：`string`、`integer`、`number`、`boolean`、`date`、`timestamp`）。
4. 计算正文二选一：
   - 方式 A：在正文 `# Computation`（或 `# 计算逻辑`）章节内放**唯一一个** fenced 代码块；
   - 方式 B：用 `computation: /路径/脚本.sql` 指向包内脚本文件，此时正文不再放代码块。
5. 若存在执行器与确定性校验器，填写：
   - `executor: { resource: /references/..., receipt: [job_id, executed_sql, result] }`
   - `attester: { resource: /references/...py }`（确定性程序，不得调用 LLM，返回 `{ ok, reason }`）
6. 若尚无执行器或校验器，省略对应字段，并在正文与汇报中明确说明“目前暂不可核验（not attested）”，不得指向不存在的文件。
7. 在引用该指标的 `Metric` 等概念中用相对链接指向此计算概念。

## 示例

````markdown
---
type: Attested Computation
title: 月度活跃设备统计
description: 按自然月统计产生有效上报的去重设备数。
tags: [指标, 统计]
runtime: postgres
parameters:
  - { name: month, type: string, required: true }
generated: { by: "codex/gpt-5", at: "2026-12-04T09:00:00+08:00" }
sources:
  - id: bi-sql
    resource: https://github.com/org/repo/blob/main/sql/monthly_active_devices.sql
    title: 经评审的月活设备 SQL
---

# Computation

```sql
SELECT COUNT(DISTINCT device_id) AS active_devices
FROM device_telemetry
WHERE to_char(reported_at, 'YYYY-MM') = :month
  AND is_valid = TRUE;
```

统计口径与源码保持逐字一致；当前未配置 `attester`，执行结果暂标为 `not attested`。[^bi-sql]

[^bi-sql]: 经评审的月活设备 SQL
````
