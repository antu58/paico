---
name: okf-generate
description: Create, update, migrate, repair, or validate a Chinese-first Open Knowledge Format (OKF) v0.3 project documentation bundle, including recording provenance, lifecycle status, and human verifications. Use when asked to write, bootstrap, enrich, refactor, migrate, or check architecture docs, service/API/data/event/runbook/ADR documentation, or knowledge-base bundles; Chinese is the default unless the user or existing documentation requires another language. Use okf-consume instead for read-only Q&A and trust/staleness audits.
license: MIT
metadata:
  version: "0.3.1"
  spec: "OKF v0.3"
  publisher: antu58
---

# OKF v0.3 项目文档生成与维护

本 Skill 用于按 **OKF v0.3** 规范创建、更新、迁移、修复和校验项目知识包（纯 Markdown + YAML Frontmatter，不生成 `viewer.html`）。

- 规范来源：[OKF v0.3 SPEC.md](https://github.com/open-knowledge-format/open-knowledge-format/blob/main/SPEC.md)
- 字段速查：[references/frontmatter.md](references/frontmatter.md)
- 中文研发模板：[references/templates.md](references/templates.md)
- 旧版迁移指南：[references/migration.md](references/migration.md)
- 可核验计算规范：[references/attested-computations.md](references/attested-computations.md)
- **仅查文档、做问答或巡检可信度/过期状态时，请改用 `okf-consume`**。
- **需要专项审查文档与代码偏移、历史过程噪音、流水账或跨文件一致性时，请配合 `okf-audit`**。

## 基本概念与语言约定

- **知识包结构**：一个根目录（默认 `docs/okf/`，或沿用用户/项目既有根目录）下的 Markdown 目录树。
  - **概念文档**：带有合法 YAML Frontmatter 且 `type` 非空的 `.md` 文件；一个文件只聚焦一个概念。
  - **保留文件名**：每级目录的 `index.md`（导航索引）与 `log.md`（倒序变更日志）。
  - **非概念文件**：无 frontmatter 或无 `type` 的 `.md`（如 `README.md`）不是概念；非 `.md` 文件视为资产（asset）；以 `.` 开头的隐藏路径不属于知识包。
- **中文优先**：默认使用**简体中文**撰写正文、标题、摘要、索引和日志（除非用户明确要求其他语言，或既有文档集明显采用英文等其他语言）。
- **文件与标识命名**：
  - 新建非保留概念文件默认使用简洁中文文件名（如 `用户服务.md`、`创建订单接口.md`、`登录故障排查.md`），不产生仅大小写不同的路径。
  - 保留既有文件路径、保留文件名（`index.md`、`log.md`），以及代码标识符、路由路径、配置键名、协议名与既定产品名原文。
  - `type` 字段建议使用简明英文分类（如 `Project`、`Service`、`API`、`API Endpoint`、`Database`、`Table`、`Data Model`、`Event`、`Integration`、`Deployment`、`Observability`、`Security Control`、`Runbook`、`Metric`、`Architecture Decision`、`Reference`、`Attested Computation`），保持跨工具检索一致；复用既有文档包中的 `type` 命名。
- **克制范围**：局部文档修改不得擅自重构整个文档包。

## 核心规则

1. **有据可依**：只写源码、接口契约、配置、运行证据或用户材料支持的事实。不编造字段、接口、负责人、阈值、指标口径或审核日期；缺乏依据时如实省略或显式标注待确认。
2. **记录来源（Provenance）**：在 `sources` 列出依据来源，并用与 `sources[].id` 同名的脚注（如 `[^user-ctrl]`）绑定关键论断；不再使用 `[^1]` 纯数字脚注或仅靠正文末尾 `# 引用` 列表。
3. **诚实署名（Authorship）**：创建或修改语义时，设置 `generated: { by: "<tool>/<model>", at: "<RFC 3339 时间戳>" }`（如 `codex/gpt-5`、`antigravity/gemini`；时间带时区偏移，如 `+08:00` 或 `Z`）。仅修正排版、空白或失效链接时，不要改动原有 `generated`。
4. **严禁伪造核验（Verification）**：不得为本次刚生成或改写的内容自动写入 `verified`。只有当具体人员明确确认内容、要求记入核验并给出身份标识时，才追加 `human:<id>` 记录；不得根据系统用户名或 Git 配置自行推断身份 ID。
5. **严禁自编可核验计算**：仅在拥有经审批/权威来源的 SQL、脚本或模型时才编写 `Attested Computation`，原文照搬并标注出处；没有权威计算源时仅做文字定义并说明缺口。
6. **保留非己所有内容**：更新已有文档时，保留未知字段（及 `x-*` 扩展键）、既有 `verified` 历史与人工撰写的有效正文，不无故重排未改动的值。

## 执行步骤

### 1. 明确范围与证据源

1. 确定知识包根目录（默认 `docs/okf/`）；若已存在，先读根目录 `index.md` 和 `log.md`，确认其 `okf_version` 与既有目录/命名风格。
2. 盘点当前可读的证据源（源码、OpenAPI、数据库迁移、配置、现有文档、用户说明等），如实告知不可读或缺失的来源。
3. 仅在缺失关键来源或存在重大范围分歧时向用户确认；常规分类与章节结构直接从上下文推断。

### 2. 规划目录树

1. 一个概念对应一个 `.md` 文件；概念 ID 为相对于根目录去掉 `.md` 的路径。
2. 按项目实际需要选择子目录（不要创建空目录），研发项目常用目录：`services/`、`apis/`、`data-models/`、`tables/`、`events/`、`integrations/`、`deployment/`、`observability/`、`security/`、`runbooks/`、`decisions/`、`metrics/`、`computations/`、`references/`。优先沿用既有目录名。
3. 本次计划新建超过 10 个概念文件时，先向用户展示目录规划再落盘。

### 3. 编写概念文档

1. 首行与 Frontmatter 结束行必须严格为 `---`，符合 YAML 1.2 核心规范，禁止重复键与自定义 YAML 标签。
2. 必填 `type`，推荐填写 `title`、一句话 `description`、`tags`（必须写成 YAML 列表，如 `[后端, 身份认证]`）以及对应的 `resource`（有实体资产时填写规范 URI 或路径）。
3. 时间戳、actor 标识以及易被解析成数字/布尔的值一律加引号（如 `okf_version: "0.3"`、`at: "2026-12-04T09:00:00+08:00"`）。详细语法见 [references/frontmatter.md](references/frontmatter.md)。
4. 正文开头用 1~3 段概括概念定位、边界/粒度、使用方式与注意事项；按需选用中文章节（如 `# 职责`、`# 契约`、`# 结构`、`# 载荷`、`# 触发条件`、`# 步骤`、`# 决策`、`# 示例`），用表格表达契约，用 Mermaid 图表达复杂流程/关系。模板参考 [references/templates.md](references/templates.md)。

### 4. 链接与路径规范

1. **正文链接用相对路径**：正文里引用同包其他概念时，使用相对当前文件的标准 Markdown 链接（如 `../tables/用户表.md`），确保 GitHub 与本地编辑器均可直接跳转。同一章节内首次提及链接一次，不在标题或代码块内加链接。
2. **Frontmatter 路径字段以 `/` 开头**：`resource`、`sources[].resource`、`superseded_by`、`computation`、`executor.resource`、`attester.resource` 引用包内文件时以 `/` 开头表示从知识包根目录解析（如 `/services/用户服务.md`）。不以 `/` 开头的路径字段在 v0.3 中按当前文件所在目录解析。
3. 路径中包含空格时编码为 `%20`；只链接已存在或本次同步创建的概念。

### 5. 写入来源、可信与生命周期字段

1. **来源与脚注**：在 `sources` 中为每条来源填写稳定 `id`、必填 `resource`（URL、包内 `/路径`、源码相对/仓库路径或范围描述）及可读 `title`；仅在掌握真实值时填写 `author`、`last_modified` 或 `usage_count`（配 `usage_window`）。正文用 `[^<id>]` 标注，并在文末定义 `[^<id>]: 来源说明`。
2. **署名与核验**：语义新增或变更时更新 `generated: { by, at }`；保留原有 `verified` 列表。注意：语义变更使 `generated.at` 晚于旧 `verified[].at` 时，原有核验不再计入当前可信层级，需在交付汇报中提醒用户重新核验。
3. **状态与废弃**：
   - 正常生效文档省略 `status`（缺省即 `stable`）；
   - 未完善或待负责人确认的文档设 `status: draft`；
   - 废弃或改名迁移的文档保留原文件与历史，设 `status: deprecated` 并用 `superseded_by: /新路径.md` 指向替代文档，在正文说明原因；纯移动/改名未改语义时保留原有 `generated` 和 `verified`。
4. **保鲜期**：仅在来源存在明确复审/刷新周期时填写 `stale_after`，不要凭空猜测日期。

### 6. 编写索引与日志

1. 更新所有变动目录的 `index.md`，按主题分组，条目格式为 `* [标题](相对路径.md) - 一句话简介`（与目标概念的 `description` 保持一致）。
2. **仅根目录 `index.md` 允许写 Frontmatter**：声明 `okf_version: "0.3"`、`title`、`description`（一句话说明本知识包覆盖范围及适用场景，供 Agent 选择知识包），已知协议时可写 `license`。更新根索引时保留其既有 Frontmatter。子目录 `index.md` 不得写 Frontmatter。
3. 更新 `log.md`（不得写 Frontmatter）：使用 `## YYYY-MM-DD` 标题，**最新日期置顶**，简洁记录本次新增、修改、废弃或迁移事项。

### 7. 校验与交付

完成 Markdown 修改后，从本 Skill 目录运行校验脚本：

```bash
python3 "$SKILL_DIR/scripts/validate.py" "$BUNDLE_ROOT"
```

可选参数：`--json` 输出结构化 JSON；`--strict` 将 warning 视为失败；`--now <RFC3339>` 指定校验时间。

1. 必须修复所有 **error**（规范一致性的硬性失败）。
2. 逐条审视 **warning** 并尽量修复；确需保留的（例如根目录 `README.md` 触发 `W120`）向用户说明原因。
3. 关注 **info** 提示（如 `I201` 已过保鲜期、`I204` 旧核验因内容变更而失效）。
4. 交付汇报需简明列出：新建/修改的文件链接、标为 `draft`/`deprecated` 的概念、需要重新人工核验的文档、无法佐证的待确认事项，以及实际校验结果。

## 迁移旧版文档包

需要将 v0.1 或 v0.2 知识包升级到 v0.3 时，按 [references/migration.md](references/migration.md) 执行；未明确要求迁移时，对既有旧包做局部增量更新需保持前后兼容并说明版本差异。
