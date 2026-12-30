# OKF v0.3 Frontmatter 与语法速查

本参考对应 [OKF v0.3 SPEC.md](https://github.com/open-knowledge-format/open-knowledge-format/blob/main/SPEC.md)。自定义扩展键建议以 `x-<producer>-<name>` 命名；消费端会保留未知键且不会因此拒读。

## YAML 语法规则（§4）

- 首行与结束行必须严格为 `---`，中间为 YAML 1.2 核心规范的 mapping。
- 禁止重复键；禁止自定义 YAML 标签（如 `!tag`）。
- 时间戳、actor、以及容易被解析成数字或布尔值的字符串必须加引号（如 `okf_version: "0.3"`）。
- 修改现有文档时，保留未改动字段的原始写法，不要无故重写。

## 核心字段（§4.1）

| 字段 | 要求 | 说明 |
| --- | --- | --- |
| `type` | 必填 | 简明概念类别（推荐英文稳定分类，如 `Project`、`Service`、`API Endpoint`、`Table`、`Event`、`Runbook`、`Architecture Decision`、`Metric`、`Reference`、`Attested Computation`）。缺少非空 `type` 的文件不是概念。 |
| `title` | 推荐 | 中文显示名称（缺省时消费端从文件名推导）。 |
| `description` | 推荐 | 一句话摘要，供索引、检索与预览复用。 |
| `resource` | 可选 | 对应实体资产的规范 URI 或路径（如代码仓库路径、接口地址、数据库表 URI）；抽象概念可省略。 |
| `tags` | 推荐 | YAML 字符串列表，如 `[后端, 订单]`。标量写法会被当作单个标签，不会按逗号拆分。 |

## 来源溯源字段（§5.1）

| 字段 | 要求 | 说明 |
| --- | --- | --- |
| `sources` | 推荐 | 来源条目列表。 |
| `sources[].resource` | 条目必填 | URL、知识包内 `/路径`、或范围说明（含空格的文本视为范围说明而非路径，如 `源码仓库 services/order 目录`）。 |
| `sources[].id` | 正文引用时必填 | 稳定标识，正文脚注 `[^id]` 与之对应（勿用纯数字 `[^1]`）。 |
| `sources[].title` | 推荐 | 来源可读名称。 |
| `sources[].author` | 可选 | 来源作者（actor 格式），用于反映权威性。 |
| `sources[].last_modified` | 可选 | 来源自身最后修改时间（非本文档生成时间）。 |
| `sources[].usage_count` | 可选 | 来源在 `usage_window` 内的使用次数（反映活跃度）。 |
| `usage_window` | 与 `usage_count` 同用 | `{ from, to }` 时间区间，可放在 `sources` 同级或单条来源内覆盖。 |

## 可信与核验字段（§5.2 ~ §5.3）

| 字段 | 要求 | 说明 |
| --- | --- | --- |
| `generated` | 推荐 | `{ by, at }`，记录当前内容的生成/修改署名。 |
| `generated.by` | `generated` 内必填 | actor 标识，如 `codex/gpt-5`、`antigravity/gemini`、`human:reviewer`。 |
| `generated.at` | 推荐 | 最近一次**语义变更**的 RFC 3339 日期时间（必须带时区偏移）。纯格式/空白/链接修复不更新此值。 |
| `verified` | 仅实际核验后填写 | `{ by, at }` 确认事件列表（两项均必填；单对象也视作单元素列表）。 |

**可信层级判定规则**：仅统计 `verified[].at >= generated.at`（或无 `generated` 时全部）的**当前有效核验事件**：

| 当前有效核验事件 | 可信层级 |
| --- | --- |
| 无 | `unverified`（未核验） |
| 仅有非 `human:` 开头（如 `team:`、`process:`、工具名） | `machine-confirmed`（程序/流程确认） |
| 至少有一条 `human:` 开头 | `human-reviewed`（人工已核验） |

## 生命周期与保鲜字段（§5.4 ~ §5.5）

| 字段 | 要求 | 说明 |
| --- | --- | --- |
| `status` | 可选 | `stable`（缺省默认）、`draft`（草稿/待审）、`deprecated`（已废弃）。其他未知值均视为非当前有效。 |
| `superseded_by` | 废弃时推荐 | 替代概念的包内路径（以 `/` 开头），仅在 `status: deprecated` 时生效。 |
| `stale_after` | 有复审周期时填写 | RFC 3339 时间或日期；当前时间达到或超过该值即判定为过期（需复核）；解析失败也按过期处理。 |

## 可核验计算字段（§10，仅 `type: Attested Computation`）

| 字段 | 要求 | 说明 |
| --- | --- | --- |
| `runtime` | 必填 | 运行环境，如 `postgres`、`bigquery`、`python`、`dbt`。 |
| `parameters` | 可选 | `{ name, type, required }` 列表，`required` 默认 `false`。 |
| `computation` | 可选 | 独立计算脚本的包内路径；缺省时取 `# Computation`（或 `# 计算逻辑`）章节内第一个代码块。 |
| `executor` | 可选 | `{ resource, receipt }`：执行器路径与预期回执字段列表。 |
| `attester` | 可选 | `{ resource }`：确定性校验脚本路径（不得含 LLM），返回 `{ ok, reason }`。 |

## 仅根目录 `index.md` 允许的字段（§8.1）

子目录 `index.md` 与所有 `log.md` 均不得写 Frontmatter。

| 字段 | 说明 |
| --- | --- |
| `okf_version` | 带引号的版本号，如 `"0.3"`。 |
| `title` | 知识包名称。 |
| `description` | 一句话说明本知识包的覆盖范围与适用场景，供 Agent 识别选用。 |
| `license` | 可选，SPDX 协议名（如 `MIT`、`CC-BY-4.0`）或包内协议文件路径。 |

## 研发常用扩展建议

如需记录业务研发元信息且不在上述标准字段中，推荐使用 `x-` 前缀，例如：
- `x-owner`: 负责团队或接口人
- `x-criticality`: `low` / `medium` / `high` / `critical`
- `x-system` / `x-service`: 所属系统或微服务

## 值格式速查

- **时间戳（§5）**：RFC 3339 日期时间带时区偏移（如 `"2026-12-04T09:00:00+08:00"` 或 `"2026-12-04T01:00:00Z"`）；`generated.at` 与 `verified[].at` 必须用带时区的完整日期时间，其他时间键允许纯日期（如 `"2026-12-31"`，按当天 UTC 00:00 解释）。
- **Actor（§7）**：工具/代理用 `<producer>/<version>`（如 `codex/gpt-5`、`antigravity/gemini`）；人/组织/流程用 `<scheme>:<id>`（`human:`、`team:`、`process:`）。
- **路径（§6）**：带协议头（如 `https://`）为外部 URL；`/` 开头从知识包根目录解析；其他从当前文件所在目录解析；空格编码为 `%20`；区分大小写。

## 与旧版本字段对照（§12.1）

| 旧版写法 | v0.3 标准写法 |
| --- | --- |
| `timestamp`（v0.1） | `generated: { by, at }` |
| 正文末尾 `# 引用` / `# Citations` 列表（v0.1） | `sources` 列表 + 正文 `[^id]` 脚注 |
| Frontmatter 路径字段无前导 `/` 却按根目录解析（v0.2） | 补上前导 `/`（如 `/services/用户服务.md`） |
| 正文链接用 `/services/...` 根目录路径（v0.1 习惯） | 正文链接改用相对路径（如 `../services/用户服务.md`），兼容 GitHub |
| `log.md` 带 Frontmatter（v0.2） | 移除 `log.md` 的 Frontmatter |
