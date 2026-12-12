---
name: flow-closure-audit
description: Independent page-by-page read-only business-flow closure audit, evidence-backed staged remediation, and documentation feedback loop across Web, Desktop, Mobile, Backend, and Docs. Use when asked to audit every page's actual features and end-to-end workflows against overall requirements, uncover broken feedback loops, state conflicts, legacy leftovers, cross-platform drift, or doc-to-code drift, and then fix real issues and sync documentation.
license: MIT
metadata:
  version: "1.0.0"
  display_name: "业务逻辑闭环审查"
  publisher: antu58
---

# 业务逻辑闭环审查（独立只读体检 → 实证修复 → 文档反哺）

本 Skill 用于在阶段性大改、架构重构或上线验收前，对全栈多端项目做一次**不带预设偏见的独立业务闭环审查**，专门揪出单元测试容易漏掉的流程断链、状态打架、异常边界和跨端不一致。

完整审查维度、分级标准与报告模板见：[references/audit-checklist.md](references/audit-checklist.md)。

---

## 一、核心原则

1. **先查后改，严格分阶段**：第一阶段必须**严格只读，不改动任何业务代码**；只有先看清全局真相，才能避免修东漏西或为了改而改。
2. **零问题就果断收口**：若逐页核对后确实没有真实缺口，直接输出清晰的逐页核对通过结论，绝不画蛇添足制造无谓改动。
3. **证据驱动，拒绝凑数**：每一条问题都必须能指向真实页面入口、调用链或文档位置，明确说明“用户实际操作会发生什么后果”，不写空泛建议。

---

## 二、三阶段执行流程

### 阶段一：独立只读逐页审查（不改一行代码）
按端与模块（Web/桌面、iOS/iPadOS、Android、后端/运行时、文档）并行独立只读核查：
1. **自底向上逐页盘点**：按菜单和路由逐页列出当前实际有哪些按钮、表单、弹窗、状态徽标与操作入口；
2. **逐条走通端到端业务流**：从触发动作 → 权限与校验 → 异步/后台执行 → 取消/失败/重试 → 结果回流与状态收敛，完整追踪每一条主流程与异常支线；
3. **对照整体需求专查 6 类真实隐患**：
   - **P0 流程断链与死胡同**：派发出去没回流、状态卡死无恢复入口、静默失败不给提示、删除级联漏清关联资源；
   - **P0/P1 状态机与权限打架**：未读/进行中/需要你不同步、工具调用绕过前端确认卡、越权访问；
   - **P1 异常与重试边界**：网络中断丢草稿、重试重复扣配额或产生脏数据、跨设备刷新状态失联、表单失败误关闭弹窗；
   - **P1 多端行为不一致**：A 端有删除/状态/重试，B 端漏实现或行为相反；
   - **P2 旧架构与废话残留**：已废弃接口/向导卡片未清、假装可用但无适配器的选项、过时文案；
   - **DOC 文档漂移**：架构文档、API 说明、README 与实际代码实现不一致。
4. **输出归并报告**：按 `P0 / P1 / P2 / DOC` 分级归并去重，附精确代码/页面引用与建议修复边界。

### 阶段二：按实证精准闭环修复（有真问题才执行）
1. **先固契约再并行改端**：
   - **批 1（后端 / 协议 / 共享 Web / 文档）**：先把后端接口契约、状态机、权限校验与数据迁移收敛到位，跑通隔离数据库全量竞态测试，并输出精确 API 变更契约；
   - **批 2（各客户端按目录严格隔离并行）**：iOS、Android、桌面端按最终契约严格目录隔离并行修复，零文件冲突；
2. **逐条核销与回归验收**：对照阶段一报告 ID 逐条核销，配合 `$ui-auto-test` 跑通全端自动化回归与真实截图目视复核。

### 阶段三：正向精简反哺文档
1. 将最终修复后的真实架构、接口契约、端能力边界与保护红线同步反哺回项目文档（如 OKF 文档与各端 README）；
2. 文档只写**正向现状与核心红线**，去掉“以前怎样/这次修了什么”的历史过程噪音；若项目使用 OKF 文档，配合 `$okf-audit` / `$okf-generate` 完成双严格校验（0 error / 0 warning）。
