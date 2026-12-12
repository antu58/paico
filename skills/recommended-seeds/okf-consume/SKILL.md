---
name: okf-consume
description: Read, search, and answer questions from an Open Knowledge Format (OKF) v0.3 documentation bundle (or compatible v0.1/v0.2 bundle), reporting provenance, trust tier, freshness, status, and attestation verdicts for every concept used. Use when asked to look up architecture, service, API, table, policy, runbook, or metric knowledge from an OKF directory, audit stale/deprecated/unverified docs, or resolve conflicting docs; responds in Chinese by default unless the user requests another language. Read-only—use okf-generate to create, edit, migrate, repair, or record verifications.
license: MIT
metadata:
  version: "0.3.1"
  spec: "OKF v0.3"
  publisher: antu58
---

# OKF v0.3 项目文档检索与审查

本 Skill **只读** OKF 知识包，用于基于文档包精准问答、盘点文档健康度，并明确告知每条结论的可信程度与时效性。

- **需要创建、修改、修复、迁移文档包或登记人工核验时，请停止并改用 `okf-generate`**。
- **需要专项检验文档与代码是否偏移、精简过程噪音或核对跨文件一致性时，请改用 `okf-audit`**。
- 规范来源：[OKF v0.3 SPEC.md](https://github.com/open-knowledge-format/open-knowledge-format/blob/main/SPEC.md)
- 判定细则：[references/trust.md](references/trust.md)（可信层级、状态、过期、冲突裁决、核验闸门、路径与值处理）
- **默认使用简体中文作答**（用户另有语言要求时按要求输出）。

## 核心规则

1. **严格基于知识包作答**：知识包未覆盖的部分要明确指出盲区；如补充通用背景知识，必须明确标注“通用知识（非文档包内容）”。
2. **必须汇报可信度与时效**：对每一篇用到的概念文档，标明其可信层级、生命周期状态及是否过期。
3. **不擅自改写可核验计算**：当问题涉及 `Attested Computation` 定义的数值时，仅传入声明参数并严格按 `executor` 与 `attester` 执行，严禁自行重写或“顺手修补”查询语句。
4. **宽容读取，不因小瑕疵拒读**：即使概念存在未知字段、未知 `type`、缺少可选字段或局部断链，也应继续提取有效信息（§11.2）。
5. **严禁修改知识包**：本 Skill 绝不改动目标知识包中的任何文件。

## 执行步骤

### 1. 定位知识包根目录

1. 查找带有 Frontmatter 的 `index.md`（即使知识包位于大仓库的子目录如 `docs/okf/` 下，它也标志根目录）。
2. 读取其 `okf_version`、`title` 与 `description`；若存在多个知识包，依据 `description` 选定目标包。
3. 若缺少根 `index.md`，取最上层包含 `type` Frontmatter `.md` 文件的目录作为根目录。
4. 若 `okf_version` 不是 `"0.3"`（如 `"0.1"`、`"0.2"` 或未声明），按尽力而为原则读取并启用文末「兼容读取旧版知识包」的回退规则。

### 2. 精准检索相关概念（禁止整包全读）

优先使用以下任一方式缩小范围，再按需打开目标文档：

- **扫描脚本（推荐）**：从本 Skill 目录运行：

  ```bash
  python3 "$SKILL_DIR/scripts/scan.py" "$BUNDLE_ROOT"
  ```

  脚本只解析 Frontmatter（`--grep` 时检索全文），支持组合过滤：`--type`、`--tag`、`--grep`、`--current`、`--stale`、`--deprecated`、`--unverified`、`--now <RFC3339>`、`--json`。
- **目录索引**：先读根 `index.md`，再按需进入相关子目录的 `index.md`；无索引时列出目录文件并仅读 Frontmatter。

作答前，建议用 `scan.py --grep` 检查同主题是否还有其他概念文档，防止遗漏冲突定义。

### 3. 阅读目标概念

1. 只把 Frontmatter 含非空 `type` 的 `.md` 当作概念；跳过 `index.md`、`log.md`、无 `type` 的文件以及 `.` 开头的隐藏路径。
2. 先看 Frontmatter：`type`、`title`、`description`、`resource`、`tags` 以及来源/可信/状态/保鲜字段。
3. 再读正文及相关链接（如依赖服务、关联表、策略或计算文档）。
4. 按 [references/trust.md](references/trust.md#路径解析) 解析链接与路径字段；禁止读取解析到知识包根目录之外的本地文件；断链视为知识缺失，不作为报错中止。

### 4. 评估可信度、状态与时效

对每篇引用的概念依次核对：

1. **可信层级（Trust tier）**：仅统计 `verified[].at >= generated.at`（或无 `generated` 时全部）的当前有效核验事件：
   - 无当前有效核验 -> **未核验（`unverified`）**
   - 仅有非 `human:` 核验（如 `team:`、`process:`、工具名）-> **程序确认（`machine-confirmed`）**
   - 至少有一条 `human:` 核验 -> **人工已核验（`human-reviewed`）**
   - 若存在核验记录但全部早于 `generated.at`，需明确说明“该文档在最近一次语义修改后尚未重新核验”。
2. **生命周期状态（Status）**：缺省即 `stable`。
   - `draft`：可用，但明确提示为草稿、待审。
   - `deprecated`：不得作为当前有效结论呈现；沿 `superseded_by`（缺省时在正文/链接中查找）跳转到替代文档并告知用户。
   - 其他未知状态：按非当前有效处理，原样展示状态值。
3. **保鲜期（Freshness）**：当前时间达到或超过 `stale_after`（纯日期按当日 UTC 00:00 算）即判定为**已过期（stale）**，需标明过期日期；`stale_after` 无法解析时按过期处理并提示格式异常。注意：“过期”表示需要复核，不等于内容必然错误。
4. **来源信号（Sources）**：存在分歧时参考 `author`（权威性）、`usage_count` + `usage_window`（活跃度，只比数量级）、`last_modified`（源文档更新时间）。

### 5. 处理多文档冲突

若两篇概念文档存在矛盾，按以下顺序逐级裁决（第一项出现差异即定胜负），并向用户明确说明冲突与取舍依据：

1. 当前有效状态（`stable` 或 `draft`）优先于已废弃或未知状态；
2. 更高可信层级优先：`human-reviewed` > `machine-confirmed` > `unverified`；
3. 未过期优先于已过期；
4. 较新的 `generated.at` 优先。

若上述条件仍无法决出，并列展示双方说法及各自出处。

### 6. 处理可核验计算（仅在查询指标数值且存在 `Attested Computation` 时）

1. 加载 `runtime`、`parameters`、`executor`、`attester` 及计算逻辑（`computation` 字段指向的文件，或 `# Computation` / `# 计算逻辑` 章节内首个代码块）；缺失则声明不可核验。
2. 仅填声明参数（必填参数不明时询问用户），严禁修改计算逻辑或追加筛选条件。
3. 严格按 `executor.resource` 执行并收集 `executor.receipt`，再运行 `attester.resource` 获取 `{ ok, reason }` 判定。
4. 严格遵守 [references/trust.md](references/trust.md#可核验计算闸门)：
   - 校验未通过：禁止以任何形式展示计算结果，只输出失败原因；
   - 缺少 `runtime` 或 `attester`：绝不能称结果已核验（标为 `not attested`）；
   - 无法执行（如缺凭据/缺执行器）：展示绑定参数后的计算语句并说明未执行、`not attested`；
   - 区分报告：`verified` 证明定义经确认，`attested` 证明本次执行严格使用了权威计算。

### 7. 组织输出

**结论先行**，随后附上简明核验清单（保留 OKF 规范英文词便于精确核对，附直观中文说明）：

- **引用概念**：列出每个概念 ID、可信层级（`human-reviewed` / `machine-confirmed` / `unverified`）、状态（`stable` / `draft` / `deprecated`）与时效状态；若含可核验计算，同时标注 `attested` 或 `not attested`。
- **来源依据**：列出支撑结论的 `[^id]` 对应 `sources` 条目的 `title` 与 `resource`。
- **知识盲区**：点出文档包未覆盖或需要进一步核实的部分。

## 兼容读取旧版知识包（v0.1 / v0.2）

面对声明 `okf_version` 为 `"0.2"`、`"0.1"` 或未声明版本的文档包，自动启用以下回退：

- Frontmatter 路径字段缺少前导 `/` 且在当前目录找不到时，回退到从知识包根目录解析；
- 缺少 `generated` 时，回退读取 `timestamp` 作为最近更新时间；
- 缺少 `sources` 时，回退读取正文中的 `# 引用` 或 `# Citations` 列表；
- 没有核验字段的概念视为 `unverified`，仍可正常读取使用。
