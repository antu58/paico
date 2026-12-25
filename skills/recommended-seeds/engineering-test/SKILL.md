---
name: engineering-test
description: Maintain TESTING.md, tests/index.md and checklists by requirement, client and environment; run targeted regressions and release checks, turn bugs into replay tests, evaluate AI trajectories, and isolate local resources and run evidence across stacks.
license: MIT
metadata:
  version: "2.0.1"
  display_name: "工程测试"
  publisher: antu58
---

# 工程测试

先读项目约束、根 `TESTING.md` 和 `tests/index.md`，用实际差异、调用方和 CI 核对索引。沿用原生工具。仅计划或审查时只读；未经授权不改文件、不写业务数据、不调用外部服务、不发布。

`tests/<模块>/checklist.md` 是具体功能行为的活规格，需求变更先改清单与用例，不另维护详细 PRD。高层产品目标、核心信条与架构错题由 `engineering-arch` 记录在 `ARCHITECTURE.md`，不混入测试清单；环境管理与线上操作归 `engineering-ops`。

## 四条执行规则

1. **按索引定向回归。** 用户未另行指定时，从 `tests/index.md` 找到受影响需求模块，只跑能验证本次变化的相关项，单条足够就不跑整组。共享依赖或高风险改动追查调用方，补兼容、异常恢复和关键链路；影响不清先查契约，不盲跑全量。发版准出检查按总索引逐模块、逐适用端核完清单，再核目标环境的准出清单。
2. **测试先行。** 讨论或计划中的想法尚未确定落地时，不写入清单，也不提前写测试。新需求或变更确定进入开发后：先更新模块 `checklist.md` 或分端清单 → 更新对应测试用例或评测标准 → 再实现业务代码 → 定向测试 → 合并门禁 → 发版准出检查。同步变更的入口；清单写预期行为，不记本次结果。
3. **出 Bug 必扩清单。** 每个真实 Bug 都新增或细化对应清单项，优先补最小复现脚本和 `fixtures/` 脱敏回放样本，验证修前因该缺陷失败、修后通过，再测受影响链路。无法安全复现时记录缺口与补验步骤，不虚报修前证据。
4. **缺条件不减清单。** 执行前一次性列出缺口、受阻项和最小补齐步骤；保留 `BLOCKED`，先跑独立项。条件补齐后复检并补跑原项；不静默跳过，不用模拟、构建或其他通过项替代实测。

## 初始化与维护

获准初始化项目时，**必须先检查项目根 `AGENTS.md`**。不存在就新建精简文件；已存在则保留其他约束，原位补齐缺项，已有等效指引不重复添加。只写以下 2–3 行触发指引，不复制 `TESTING.md` 正文：

> 开发新需求、改需求、修 Bug、选测回归、更新测试清单或发版准出时，先加载 `engineering-test` Skill。
> 按 `TESTING.md` → `tests/index.md` 定向执行。开发开始时先更新清单与用例，再动业务代码；出 Bug 必扩清单。

按下表补缺，替换示例并核对真实入口，预检后引导补齐基础条件。已有原生测试留在源码工程旁，旧布局按需求建立导航，迁移前确认影响；不铺空目录。

| 位置与模板 | 职责 |
| --- | --- |
| [根 TESTING.md](assets/TESTING.md) | 80–150 行，只写快检、合并、发版准出与判定、补齐和清场流程，以及目录组织和总索引链接。不放业务用例、长命令。 |
| [tests/index.md](assets/tests-index.md) | 回链根章程，链接公共环境与各环境准出清单；按需求列目录、职责、清单和模块索引。 |
| [tests/shared/environment.md](assets/shared-environment.md) | 跨模块环境、设备、浏览器、本地栈与账号隔离；`shared/` 直属公共脚本在此或总索引逐一登记。 |
| [tests/模块/index.md](assets/module-index.md) | 模块专属前置、`.local/` 准备、脚本和原生测试定向命令；不复制公共配置。 |
| [tests/模块/checklist.md](assets/module-checklist.md) | 每项写可观察的预期，覆盖正常、边界、反例及少量有量化预算的关键非功能要求。 |

`tests/` 第一层按业务域分，模块内按需建 `api/`（协议）、`ui/`（界面）、`e2e/`（链路）、`evals/`（AI 评测）。

- **入口与辅助**：四层入口在模块索引或清单逐一引用。纯辅助放 `shared/` 或 `fixtures/`，也可用 `common.*`、`*.fixture.*`；这些文件、`__init__.py` 及已登记入口直接导入的同目录 Python/JS/TS 辅助文件免单列。其他依赖显式登记。
- **夹具与隔离**：`tests/fixtures/` 放跨模块或构建链路直接依赖的只读公共夹具；`tests/<模块>/fixtures/` 放专属合成样例和脱敏事故回放（Trace-to-Test）。本地账号配置、非公开大样例放模块 `.local/`，密钥走安全注入。单次产物只进 `tests/.runs/<ID>/`。

### 按项目复杂度选择清单

- **默认一份**：模块只需 `checklist.md`。少量差异可加适用端和环境，如 `[自动][all][local]`；不需要时不加标签、不建额外目录。
- **多端差异显著**：`checklist.md` 保留跨端行为和后端契约，差异拆到 `checklists/<client>.md`（[分端模板](assets/client-checklist.md)）。模块索引逐端登记链接和适用范围（共用、独立或不适用）；分端清单必须回链 `../index.md`，通用清单建议回链 `index.md`。没有共通项时可只保留分端清单，总索引的清单列链接模块索引的清单段。改一端只选该端及受影响的共通项；共享契约变化覆盖所有调用端。
- **多环境独立准出**：在总索引逐一登记 `tests/environments/<环境>.md`（[准出模板](assets/environment-checklist.md)），每份写明允许、禁止、必核。local 核隔离与回收，dev 核部署版本及专用账号联调，prod 仅经授权核验产物与只读线上结果，禁止写入、造数与破坏性验证。按阶段执行对应清单，前一环境通过不替代后一环境；发布后项不得预判。
- **组合选测**：按行为筛选适用端和目标环境，再加该阶段环境必核项；按端和环境分别报告状态，不重复抄写公共用例。

**清单格式**：`checklist.md`、`checklists/*.md`、`environments/*.md` 的每个 Markdown 列表项都算用例，一行一项且恰选一个覆盖标记。背景、前置与边界说明用普通段落或表格，不用无标记列表。

`[自动]` 和 `[实拍复核]` 必须写脚本路径或反引号包裹的命令/选择器；后者还须写逐张核图判据。`[人工必核]` 写操作和判据。链接相对文档；命令从项目根执行，`tests/...` 指仓库路径，模块内可简写 `api/文件`。

## 从行为到证据

- 按 `变更 → 行为与风险 → 清单项 → 断言与定向命令` 选测。纯规则跑原生单测；接口核响应和读回；跨组件验最终状态。UI 交互断言与真实截图复核分验，可用 `$ui-auto-test`。未完成人工复核不判通过。
- **Trace-to-Test**：线上事故只在授权环境提取必要事件顺序、输入和状态，替换身份与内容、移除凭据和私密字段，固定时钟与外部依赖。脱敏复审后才将最小样本存入 `fixtures/`，由回归用例加载并断言故障不再出现。原始追踪不入库，回放不触达生产。
- **AI 评测**：改提示词、工具定义或模型时跑相关 `evals/`。按样本预设允许与禁止的动作、参数、顺序约束及最终状态；记录脱敏轨迹（Trajectory），由判分器（Grader）验行为，不逐字比文本。固定模型版本、采样参数、独立次数 `k` 和阈值，逐次重置状态。`pass^k = k 次全过的样本数 / 总样本数`，不是任一次通过；缺次不报达标，越权等硬红线单次触发即失败。
- 预检版本、服务、设备、账号角色、数据、写入和费用边界，只查可用性。可直接问：“缺〈条件〉，〈用例〉BLOCKED。请〈最小步骤或授权〉，勿发送凭据。我先跑〈独立项〉，就绪后补验。”
- 核对收集数、跳过项、退出码、业务断言和预算。零命中不算通过；保留首次失败的脱敏证据，区分产品、测试与环境问题，重跑通过也报告波动。
- 按 `版本/端/环境/运行 ID｜清单项与命令｜预期/实测｜证据路径｜状态与下一步` 汇报。`PASS` 证据符合；`FAIL` 实测违背；`PARTIAL` 仅部分有结论；`BLOCKED` 缺必要条件；`SKIP` 仅不适用或明确豁免并注明依据。汇总各状态计数、缺口与风险，必测未通过不放行。发布后另获授权才验证实际版本与关键结果，单列证据。

## 离线校验与运行记录

在目标 Git 根用 Python 3.9+ 直接调用已安装的 `$SKILL_DIR/scripts/runs.py` 与 `$SKILL_DIR/scripts/validate_tests.py`（`SKILL_DIR` 为本文件所在绝对目录）。**禁止复制 Skill 脚本到业务仓，包括 `tests/shared/`。** 索引或脚本变化后及合并前运行 [一致性校验](scripts/validate_tests.py)，不代替实跑。

已有总调度器（如 `tests/run.py`）时只由一层管理记录：`verify` → `start` → 传 `RUN_DIR` 给子任务 → 所有写入进程退出后在 `finally` 中 `finish`，保留测试退出码。子任务复用目录，不重复分配。

```sh
runs() { python3 "${SKILL_DIR:?}/scripts/runs.py" "$@"; }
runs init                         # 仅获准初始化时，幂等补根 .gitignore 并验证
runs verify                       # 只读；每次管理记录也自动校验
python3 "$SKILL_DIR/scripts/validate_tests.py" --strict  # 默认仅错误失败，严格模式警告也失败
RUN_DIR=$(runs start) || exit 1
export RUN_DIR
ID=${RUN_DIR##*/}
# 逐个设置工具输出到 "$RUN_DIR/工具名/" 后运行；环境变量不会自动重定向
runs finish "$ID"                  # 所有写入进程退出后标记结束，不代表通过
runs list
runs clean "$ID"                   # 只预览
# runs clean "$ID" --yes           # 确认无人使用且获准后才删除该次记录
```

[runs.py](scripts/runs.py) 要求根 `.gitignore` 精确包含 `/tests/.runs/` 和 `tests/**/.local/`，实际生效且无 Git 跟踪项。不忽略整个 `tests/`，不强制添加隔离文件或自动改索引。隔离验证失败、非 Git 或工具无法重定向时不落盘，只继续安全的无落盘项，无法取证标 `BLOCKED`。日志、报告、截图、追踪等采集前脱敏，不自动提升为基线。中断后先核实进程退出，按原 ID 结束；默认保留，不按时间或通配符删除。
