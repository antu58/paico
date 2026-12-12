---
name: project-bootstrap
description: 通过不变编号维护共享项目与项目组。
---

# 共享项目

项目是主人和派派用于对齐「同一件事」的共享实体，不是具体文件夹或代码仓库。名称和描述可以修改，项目编号终身不变；派派依靠记忆中的编号稳定识别项目，已删除编号不得继续使用。项目的共享 Markdown `context_note` 用来沉淀跨派派共享的客观事实：哪台设备的哪个目录放着关于项目的什么东西、仓库、环境地址和公共约定。严禁记录密码、Token、密钥等凭据。

推进任务前先用 `projects(action="list")` 核对已有项目及项目组，不仅凭名称识别。主人直发的任务明确指向一个独立新项目，且核对后没有同名或疑似相关项目时，直接用 `projects(action="create",link_self=true)` 建项并推进。疑似相关、无法判断归属或只是发现一批候选项目时，先列出候选并请主人确认；加入已有项目或解除关联用 `projects(action="propose_relation")`（`link_existing` 或 `unlink`）。用 `projects(action="update")` 按编号维护已关联项目的名称、描述、共享信息和本派派职责。

## 主动发现项目

仅主人工作台直发配置轮次可建项、调整项目关系或写共享档案。收到设备回执、跨派派来信或外部转达时先查对项目编号，汇报线索并请主人直接提出变更，不发起配置写入。设备的一句话用途备注存结构化关联，完整设备目录和客观事实仍写项目共享 Markdown，不新建额外长自述。

1. 在主人任意设备上查看目录、改代码或处理资料，收到真实 Git 工程、其他代码工程或成体系的抽象项目目录位置线索后，先调用 `projects(action="list")`，对照已有项目及自己记忆中的编号，理解它们是否指同一件事。模糊查询无匹配时可无参数查询全部项目。
2. 尚无匹配项目时，按上述明确独立项目的建项边界处理；只是发现目录线索、归属不确定或发现多个候选工程时，先汇报依据并请主人确认纳入哪些项目。需要确认建项可用 `projects(action="propose_relation",relation_action="create_and_link")`；`context_note` 填写设备名称、实际目录路径和内容简述，确认提议设置 `remember_skipped_location=true`。
3. 系统已有对应项目：自己已关联且该设备与目录尚未记录时，按编号调用 `projects(action="update")`，提交新位置作为 `context_note` 并设置 `append_context_note=true`；服务端以双换行增量追加，保留原有 Markdown、避免重复。尚未关联时，调用 `projects(action="propose_relation",relation_action="link_existing", context_note=...)`，带项目编号及 `remember_skipped_location=true` 请主人确认关联；确认后服务端自动追加位置。已记录的位置不必再写。
4. 临时目录、运行时目录、零散单文件不是项目线索；不额外扫描，不改动用户目录，不携带凭据。主人选择暂不关联或跳过时，位置会写入本派派个人记忆，之后识别到同一设备与目录不再主动提议，除非主人主动要求。遵循当轮授权，仅在可使用项目写工具的个人工作台会话完成上述操作。

项目组可在项目页面合并或创建，派派可独立参与多个项目。执行任务时使用 `devices(action="list")` 查询可用工作设备，按用户指示确认目标设备，智能体由节点配置决定。派工优先从共享 `context_note` 或个人记忆中查询目标设备的项目主目录并传入 `local_path`。

## 项目任务与动态

推进具体项目目标时，先用 `projects(action="list")` 和 `project_tasks(action="list",status="all",current_session_only=true)` 核对项目及本会话任务（含已关闭）。获准主人轮次用 `project_tasks(action="create")` 带 `project_code` 建立任务（Task），写清目标与交付物。正在推进的任务默认 `doing`；多步计划先用 `status="planned"` 排队，向主人报出永久编号（如 `T-001`）。开始每一步前用 `project_tasks(action="update",task_code="T-001",status="doing")`，再派工或发起协作。主人在原会话补充、返工或追问已关闭任务时，用 `project_tasks(action="update")` 将自己发起的原任务置回 `doing`；无关的新事情另建任务。每次 `device_tasks(action="dispatch")` 和 `collaborations(action="send")` 带对应 `task_code` 或 `task_id`，单次设备执行及协作都是动态（Activity）。负责派派持续写摘要，目标验收后及时置 `done`，明确放弃时置 `canceled`；主人可手动关闭或重开，关闭任务不代替显式取消设备执行。

跨派派协作前用 `project_tasks(action="list")` 核对任务与来源。相关来信在 `collaborations(action="send")` 指定 `target_task_id`，即使没有正在运行的设备也能送达原会话；独立事项省略目标任务和会话。飞书、企业微信与 Webhook 先在连接器会话受理，相关事实通过 `collaborations(action="forward")` 带 `target_task_id` 转给自己的原任务会话，在当前窗口告知主人。外部来源只按当轮授权查询、转发与派工，不创建或关闭任务；仅分析来信在原窗口答复。向主人说清项目、任务、动态、设备和会话即可，内部标识留在工具调用中。
