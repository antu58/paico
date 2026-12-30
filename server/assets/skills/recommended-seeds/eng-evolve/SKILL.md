---
name: eng-evolve
description: 新建商业项目、接入已有项目、反复纠正同类选择或大版本精简规则时使用。搭好最小骨架，维护项目偏好、测试和统一检查入口。
license: MIT
metadata:
  version: "1.0.0"
  display_name: "工程初始化与精简"
  publisher: antu58
---

# 工程初始化与精简

按任务选一个入口。日常工作遵循项目根目录的 `AGENTS.md`，不另建流程文档。新建或合并时，按[模板](templates/AGENTS.md)直接写操作步骤、验证命令和授权边界，确保未安装外部技能的助手也能照做。

## 新项目：先起跑

用户说“我要做个……”就按具体需求起步，不做原则问卷。确认目标目录后，用 Python 3 运行[初始化脚本](scripts/init_project.py)。`SKILL_DIR` 指本文件所在目录，`PROJECT` 指目标工程。

```sh
python3 "${SKILL_DIR:?}/scripts/init_project.py" --dir "${PROJECT:?}"
make -C "$PROJECT" check
```

- 项目名默认取目录名，可传 `--name "项目名"`。重跑补缺，保留已有文件，在 `.gitignore` 最后一条 `!` 规则之后确保有 `.local/`。只有用户明确要求覆盖时才用 `--force`，它会重写本次选中的全部模板文件。
- 第一天只放一页工位指令、零条起步的[偏好表](templates/PREFERENCES.md)、[Makefile](templates/Makefile)、`scripts/check/`、`tests/{scenarios,guardrails,regressions}/` 和本地隔离区 `.local/`。聊需求、看小样时再记下确认的取舍。
- [结构检查](templates/check_eng_structure.py)也可直接运行：`python3 "$SKILL_DIR/templates/check_eng_structure.py" --dir "$PROJECT"`。它查篇幅、栏目、列表条数、忽略规则和入口。正文和列表跳过围栏代码与 HTML 注释；文件总大小上限为 `AGENTS.md`、`OPS.md` 各 6 KiB，`MAP.md` 10 KiB。把真实测试接进 `make check`，核对命中数，空骨架通过只说明结构合格。

## 满足条件再加文件

- 模块多到找不到入口时，追加 `--with-map`，用 1～2 页 [MAP.md](templates/MAP.md) 沿真实请求指路。
- 首次对外发布前拦停，追加 `--with-ops`，填实一页 [OPS.md](templates/OPS.md)。逐项核对发布、健康检查、一键停机、回滚和数据补救，演练恢复。空模板、缺演练或缺授权都不能发。
- 首次重大实验否决或不可逆转折才建 `decisions/`。按[决策模板](templates/decision.md)每篇最多半页。

## 老项目：先读，再接

1. 只读扫描现有约束、文档、测试入口和最近 20～30 次提交（如 `git log -25 --oneline`），追查修 Bug 的差异与反例。历史不足就用现有证据。
2. 起草四张薄卡：工位与红灯、项目取舍、模块指路、发布与恢复。复用已有权威页，后两张按上面的条件落盘。偏好初稿只选证据最强的 10～15 条，最多 15 条；证据不足就留少，不凑数。冲突给人看具体例子。
3. 获准后手动合并缺项，保留旧代码、测试目录和命令。在现有构建入口给原测试和结构检查套一层 `make check`，任一失败都返回非零。对比套壳前后的命中数和失败项。重复文档先从工位索引解绑，确认无引用且获准再删。

## 纠错和精简

- 单点边界进场景测试，真 Bug 进回归，关键指标进护栏，直接接入统一检查，不抄成文字。大方案否决按上面的决策模板留证。
- 同类隐式选择第二次被纠正，严重事故第一次，就优先写成 `scripts/check/` 里的检查或测试。实在不能自动判定的跨功能取舍才进偏好表。两区合计满 30 条，先改成自动检查、合并同类或删除过时项，再加新条。
- 每个大版本或觉得规则变钝时，选能区分好坏的旧任务，固定输入和判据，用两个全新上下文重做，一组保留原文，一组抽掉一条。结果相同就删这条，样本不足先留；提醒两遍仍失守就转脚本门禁。**低频高危的红灯权限边界始终保留，绝不参与抽删。**
