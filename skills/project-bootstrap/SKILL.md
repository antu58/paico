---
name: project-bootstrap
description: 按不变编号维护共享项目
---

## 主动发现项目

用 `find_actions` 查找下列动作，通过 `use_action` 调用。按编号核对 `projects.list` 的结果与已有记忆，区分同名项目、项目组与个人任务。没有项目也能推进任务。

- 主人明确交办独立新项目且查无相关记录时，用 `projects.create` 建档并设 `link_self=true`。从设备输出发现目录只是线索；归属不明时，先核实。
- 加入已有项目或确认建档用 `projects.propose_relation`（`relation_action` 为 `link_existing` 或 `create_and_link`）。主人跳过的位置仅在获准时用 `remember_skipped_location` 记录。
- 已参与项目新增设备目录时，用 `projects.update` 提交 `code` 和新增的 `context_note`，设 `append_context_note=true` 保留原笔记。

## 任务

用 `tasks` 核对永久编号。计划用 planned 或 todo，开始时改为 doing。用 `use_device` 时通过 task 指定编号，local_path 选目标设备上已确认的目录。用 `ask_pai` 委托，定向来信用 `collaborations.send` 指定 target_task_id。按整体目标判断是否结项，单次设备或协作完成不代表任务完成。
