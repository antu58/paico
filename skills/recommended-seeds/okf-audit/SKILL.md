---
name: okf-audit
description: Audit and optionally refine a Chinese-first Open Knowledge Format (OKF) v0.3 documentation bundle (and companion READMEs) for code-to-doc drift, concise positive phrasing, removal of historical/process noise and one-off acceptance diaries, preservation of critical architectural/security redlines, and cross-file consistency. Part 3 of the OKF v0.3 suite alongside okf-generate (write/validate) and okf-consume (read-only Q&A). Use when asked to review documentation quality, check whether docs drifted from code, clean up verbose or AI-generated docs, or enforce team writing standards.
license: MIT
metadata:
  version: "0.3.0"
  spec: "OKF v0.3"
  publisher: antu58
---

# OKF v0.3 项目文档质量与一致性检验

本 Skill 是 OKF v0.3 三件套的第三部分，负责检验项目文档的**内容质量、表达清晰度与代码一致性**，补齐格式校验脚本无法判断的语义与风格盲区。

- **三件套分工**：
  - `okf-generate`：创建、更新、迁移与结构合规校验（管“格式对不对”）
  - `okf-consume`：只读检索与带可信度/时效的问答（管“怎么查”）
  - `okf-audit`：内容偏移、过程噪音、红线保护与跨文件一致性检验（管“写得好不好、和代码对不对得上”）
- 检验细则与改写范例：[references/rubric.md](references/rubric.md)
- 默认使用**简体中文**输出巡检结论与改写结果（用户明确要求其他语言时除外）。

## 核心检验原则

1. **以当前事实为准，防偏移**：文档必须反映仓库当前真实的代码、配置、部署路径与产品形态；未落地的远期规划必须明确标注为规划，不与现状混写。
2. **正向描述目标与能力，去过程噪音**：直接说清“是什么、做什么、怎么运作”，清除“以前怎样/现在改为怎样”“本次重构删除了 XX”“兼容旧版接口”等历史包袱，以及一次性日期验收流水账和阶段性汇报口吻。
3. **只清噪音，绝不误删核心红线**：必须严格区分“无用逆向废话”和“必须强调的硬性红线”（安全准入、数据保护、架构边界、禁止旁路或破坏性操作），红线要保留且表达直白有力。
4. **结论先行，精炼紧凑**：开篇直奔定位与核心契约，同一事实在权威概念文档写清，其余文件用链接引用，避免跨文件重复或互相矛盾。
5. **诚实联动 OKF 元数据**：不伪造 `verified`；仅在实质修改语义时更新 `generated`，纯排版与措辞精简不无故篡改原署名；保持 `index.md` 摘要与概念 `description` 一致。

## 两种工作模式

- **巡检报告模式（默认，只读）**：当用户要求“检查一下文档有没有偏移/问题”“做一次文档质量评审”时，**不修改文件**，输出分级问题清单与明确改法。
- **检验并修复模式（读写）**：当用户明确要求“检查并修正”“顺手把文档精简对齐”时，按本 Skill 标准直接修改，同步更新受影响的 `index.md`、`README.md` 和 `log.md`，并完成校验后汇报。

## 执行步骤

### 1. 明确范围与现状基线

1. 定位目标 OKF 知识包根目录（默认 `docs/okf/`）以及配套入口文档（仓库根目录 `README.md`、各客户端或子模块 `README.md`）。
2. 快速盘点代码与配置现状（如目录结构、关键路由/配置、部署编排、最近核心提交），作为检验文档是否偏移的真实基线。

### 2. 运行自动初筛脚本

从本 Skill 目录运行轻量启发式扫描脚本，快速收集客观信号：

```bash
python3 "$SKILL_DIR/scripts/audit.py" "$BUNDLE_ROOT" --repo-root "$REPO_ROOT"
```

可选参数：`--json` 输出结构化结果；`--strict` 在出现高/中优先级问题时返回非零退出码。

若同环境存在 `okf-generate` 的 `validate.py`，同时执行一次严格规范校验，把结构问题纳入同一份巡检结论：

```bash
python3 "$OKF_GENERATE_DIR/scripts/validate.py" --strict "$BUNDLE_ROOT"
```

### 3. 五维度人工语义复核

结合脚本线索与仓库真实代码，按以下五个维度逐项核查（细则与范例见 [references/rubric.md](references/rubric.md)）：

1. **代码与文档一致性（防偏移）**
   - 新增的核心能力、端口、认证方式、默认地址、配置项或客户端行为是否漏记；
   - 已移除或改名的入口、脚本、模块是否还残留在正文、表格或 README 导航中；
   - 架构关键原则（如调度链路、权限边界、单点事实源）是否清晰固化，防止后续开发写偏。
2. **正向表达与去过程噪音（防流水账）**
   - 清理“原方案 / 以前 / 此前 / 本次重构 / 相比上一版 / 兼容旧服务端”等演进包袱；
   - 清理正文中的一次性验收日志（如具体某天的测试通过条数、临时排查经过、阶段性剩余待办）；历史变更统一归入 `log.md`。
   - 对每处否定句做“红线甄别”：属于安全、权限、数据保护、架构底线的保留；属于对旧实现碎碎念的删除或改写为正向描述。
3. **目标清晰与边界分明**
   - 首段是否在 1~3 句内讲清概念定位与核心职责；
   - 「已落地能力」与「未来规划」是否明确分区或标注，不存在把规划写成现状的误导。
4. **结构精炼与跨文件一致**
   - 根目录 `index.md` 与各子目录 `index.md` 的条目简介是否与目标文档 `description` 一致；
   - 概念文件是否全部被对应目录 `index.md` 收录，仓库 `README.md` 是否准确指向核心文档；
   - 同一契约或配置是否在多篇文档重复拷贝并产生数值/口径漂移；单篇文档是否因堆砌过程细节而过于冗长。
5. **元数据与来源规范联动**
   - 检查 `status`（`draft` / 缺省 `stable` / `deprecated`）、`sources` 与正文 `[^id]` 脚注绑定是否完整；
   - 检查是否存在刚改写语义却未提醒重新核验的 `verified` 过期文档。

### 4. 输出巡检结论（或完成修复与复验）

- **巡检报告模式**：结论先行，按 **高（偏移/误导/硬错误）→ 中（过程噪音/流水账/摘要漂移）→ 低（精简建议）** 分级列出问题，每条给清「文件路径 + 问题说明 + 建议改法」。
- **检验并修复模式**：
  1. 逐项修正高/中优先级问题，精简冗余表述，保持红线完整；
  2. 同步更新变动目录的 `index.md`、必要的 `README.md` 与 `log.md`（倒序置顶、简洁一行）；
  3. 重新运行 `audit.py` 与 `validate.py --strict`，确认高/中优先级问题清零、结构校验 `0 errors / 0 warnings`；
  4. 用精炼中文汇总发现的偏移与修正点、校验结果及任何待人工确认的边界。
