@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

internal fun projectTaskStatusLabel(model: AppModel, status: String): String = when (status) {
    "planned" -> model.t("待规划", "Backlog")
    "todo" -> model.t("待办", "Todo")
    "doing" -> model.t("进行中", "In Progress")
    "needs-you" -> model.t("待你处理", "Needs You")
    "blocked" -> model.t("受阻", "Blocked")
    "done" -> model.t("已完成", "Done")
    "canceled" -> model.t("已取消", "Canceled")
    else -> model.t("未知", "Unknown")
}

internal fun projectActivityStatusLabel(model: AppModel, status: String): String = when (status) {
    "queued" -> model.t("排队中", "Queued")
    "running" -> model.t("执行中", "Running")
    "waiting_user", "needs-you" -> model.t("待你处理", "Needs You")
    "allowed" -> model.t("已允许", "Allowed")
    "denied" -> model.t("已拒绝", "Denied")
    "expired" -> model.t("已过期", "Expired")
    "confirmed" -> model.t("已确认", "Confirmed")
    "succeeded", "completed", "done" -> model.t("已完成", "Completed")
    "failed" -> model.t("失败", "Failed")
    "canceled", "cancelled" -> model.t("已取消", "Canceled")
    "delivered" -> model.t("已送达", "Delivered")
    "blocked" -> model.t("受阻", "Blocked")
    else -> model.t("已更新", "Updated")
}

@Composable
internal fun TaskStatusGlyph(status: String, size: Dp = 15.dp) {
    val color = when (status) {
        "doing" -> linear.running
        "needs-you", "blocked" -> linear.danger
        "done" -> linear.success
        else -> linear.secondary
    }
    val check = linear.canvas
    Canvas(Modifier.size(size)) {
        val s = this.size.width / 24f
        val stroke = 1.9f * s
        val center = Offset(12f * s, 12f * s)
        val radius = 9.2f * s
        val dash = if (status == "planned") PathEffect.dashPathEffect(floatArrayOf(3 * s, 2.5f * s)) else null
        drawCircle(color, radius, center, style = Stroke(stroke, pathEffect = dash))
        when (status) {
            "doing" -> drawArc(color, -90f, 180f, true, Offset(5*s, 5*s), Size(14*s, 14*s))
            "needs-you" -> {
                drawLine(color, Offset(12f * s, 7.6f * s), Offset(12f * s, 13.0f * s), stroke, StrokeCap.Round)
                drawCircle(color, 1.25f * s, Offset(12f * s, 16.4f * s))
            }
            "blocked" -> drawLine(color, Offset(8.2f * s, 12f * s), Offset(15.8f * s, 12f * s), stroke, StrokeCap.Round)
            "done" -> {
                drawCircle(color, radius, center)
                val path = Path().apply {
                    moveTo(8.0f * s, 12.2f * s)
                    lineTo(10.8f * s, 15.0f * s)
                    lineTo(16.2f * s, 9.4f * s)
                }
                drawPath(path, check, style = Stroke(stroke, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
            "canceled" -> {
                drawLine(color, Offset(9.0f * s, 9.0f * s), Offset(15.0f * s, 15.0f * s), stroke, StrokeCap.Round)
                drawLine(color, Offset(15.0f * s, 9.0f * s), Offset(9.0f * s, 15.0f * s), stroke, StrokeCap.Round)
            }
        }
    }
}

@Composable
private fun ActivityTypeGlyph(type: String, color: Color = linear.secondary, size: Dp = 13.dp) {
    Canvas(Modifier.size(size)) {
        val s = this.size.width / 24f
        val stroke = 1.8f * s
        when (type) {
            "device_run" -> {
                drawRoundRect(color, Offset(3f * s, 4f * s), Size(18f * s, 12f * s), CornerRadius(2.2f * s), style = Stroke(stroke))
                drawLine(color, Offset(12f * s, 16f * s), Offset(12f * s, 20f * s), stroke, StrokeCap.Round)
                drawLine(color, Offset(8f * s, 20f * s), Offset(16f * s, 20f * s), stroke, StrokeCap.Round)
            }
            "collaboration" -> {
                drawCircle(color, 3.3f * s, Offset(9.5f * s, 8.2f * s), style = Stroke(stroke))
                drawArc(color, 195f, 150f, false, Offset(3.5f * s, 14f * s), Size(12f * s, 8f * s), style = Stroke(stroke, cap = StrokeCap.Round))
                drawCircle(color, 2.5f * s, Offset(16.8f * s, 9.2f * s), style = Stroke(stroke))
                drawArc(color, 210f, 120f, false, Offset(13.5f * s, 14.5f * s), Size(7.5f * s, 7f * s), style = Stroke(stroke, cap = StrokeCap.Round))
            }
            else -> {
                drawCircle(color, 9.2f * s, Offset(12f * s, 12f * s), style = Stroke(stroke))
                drawLine(color, Offset(12f * s, 7.6f * s), Offset(12f * s, 13.0f * s), stroke, StrokeCap.Round)
                drawCircle(color, 1.25f * s, Offset(12f * s, 16.4f * s))
            }
        }
    }
}

@Composable
private fun PencilGlyph(color: Color = linear.secondary, size: Dp = 15.dp) {
    Canvas(Modifier.size(size)) {
        val s = this.size.width / 24f
        val stroke = 1.75f * s
        val path = Path().apply {
            moveTo(16.8f * s, 4.2f * s)
            lineTo(19.8f * s, 7.2f * s)
            lineTo(8.4f * s, 18.6f * s)
            lineTo(4.2f * s, 19.8f * s)
            lineTo(5.4f * s, 15.6f * s)
            close()
        }
        drawPath(path, color, style = Stroke(stroke, join = StrokeJoin.Round, cap = StrokeCap.Round))
    }
}

private fun taskTime(model: AppModel, value: String): String = runCatching {
    val instant = Instant.parse(value)
    val minutes = (Instant.now().epochSecond - instant.epochSecond) / 60
    when {
        minutes < 1 -> model.t("刚刚", "Now")
        minutes < 60 -> model.t("$minutes 分钟前", "${minutes}m ago")
        else -> instant.atZone(ZoneId.systemDefault()).format(DateTimeFormatter.ofPattern("MM-dd"))
    }
}.getOrDefault("")

@Composable
private fun TaskTimeline(model: AppModel, task: ProjectTask, member: String) {
    val rows = listOf(null) + task.activities.sortedBy { runCatching { Instant.parse(it.updated_at) }.getOrNull() }
    val line = linear.border
    Column(Modifier.padding(horizontal = 12.dp).testTag("task-timeline")) {
        Text(model.t("动态", "Activity"), Modifier.padding(vertical = 16.dp), style = MaterialTheme.typography.titleMedium)
        rows.forEachIndexed { index, item ->
            val status = item?.status.orEmpty()
            val done = status in listOf("completed", "succeeded", "done", "confirmed", "allowed", "delivered")
            val waiting = status in listOf("needs-you", "waiting_user")
            val running = status in listOf("running", "queued")
            val ring = when {
                done -> linear.success
                waiting -> linear.warning
                status == "failed" -> linear.danger.copy(alpha = .8f)
                else -> linear.weak.copy(alpha = .7f)
            }
            val badge = when {
                done -> model.t("节点完成", "Completed")
                waiting -> model.t("待确认", "Pending")
                running -> model.t("处理中", "Processing")
                else -> projectActivityStatusLabel(model, status)
            }
            val action = when (item?.activity_type) {
                null -> model.t("创建了任务", "created the task")
                "device_run" -> {
                    val device = model.nodeDisplayName(item.node_id, item.node_alias?.ifBlank { null } ?: item.node_name)
                        .orEmpty().ifBlank { model.t("设备", "device") }
                    val title = item.action_title ?: model.t("任务", "a task")
                    model.t("使用 $device 执行$title", "ran $title on $device")
                }
                "collaboration" -> {
                    val target = model.memberName(item.target_bot_id.orEmpty(), item.target_bot_name.orEmpty())
                    model.t("与 $target 协作", "worked with $target")
                }
                else -> if (waiting) model.t("等待你的确认", "requested confirmation") else model.t("收到你的决定", "received your decision")
            }
            val linked = item != null && !item.session_id.isNullOrBlank() && !item.bot_id.isNullOrBlank() &&
                (item.activity_type != "needs_you" || item.id != task.id)
            val source = if (linked) {
                Modifier.testTag("project-activity-${item.activity_type}-${item.id}")
                    .clickable(role = Role.Button, onClickLabel = model.t("查看原消息", "View original message")) {
                        model.openActivity(item)
                    }
            } else Modifier
            Column(Modifier.fillMaxWidth().then(source).heightIn(min = 48.dp).drawBehind {
                val center = Offset(9.dp.toPx(), 24.dp.toPx())
                val gap = 8.dp.toPx()
                if (index != 0) drawLine(line, Offset(center.x, 0f), Offset(center.x, center.y - gap), 1.dp.toPx())
                if (index != rows.lastIndex) drawLine(line, Offset(center.x, center.y + gap), Offset(center.x, size.height), 1.dp.toPx())
                drawCircle(ring, 4.25.dp.toPx(), center, style = Stroke(1.5.dp.toPx()))
            }.padding(start = 27.dp, top = 14.dp, bottom = 14.dp), verticalArrangement = Arrangement.spacedBy(5.dp)) {
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    val actor = SpanStyle(color = linear.ink, fontWeight = FontWeight.SemiBold)
                    Text(buildAnnotatedString {
                        withStyle(actor) { append(member.ifBlank { model.t("你", "You") }) }
                        append(" $action")
                        if (item != null && !(waiting && item.activity_type == "needs_you")) append(" · $badge")
                    }, Modifier.weight(1f).alignByBaseline(), style = MaterialTheme.typography.bodyMedium,
                        color = if (waiting) linear.warning else linear.secondary)
                    if (linked && waiting) {
                        Text(model.t("去处理", "Review"), Modifier.alignByBaseline(),
                            style = MaterialTheme.typography.bodySmall, color = linear.warning)
                    }
                    Text(messageTime(item?.updated_at ?: task.created_at).orEmpty(), Modifier.alignByBaseline(),
                        style = MaterialTheme.typography.bodySmall, color = linear.weak, softWrap = false)
                    if (linked) LinearChevronRight(size = 12.dp)
                }
                if (item != null && item.summary.isNotBlank() && item.summary != item.action_title) {
                    key(task.id, item.activity_type, item.id) {
                        var expanded by rememberSaveable { mutableStateOf(false) }
                        var overflow by remember { mutableStateOf(false) }
                        Text(item.summary, style = MaterialTheme.typography.bodyMedium, color = linear.secondary,
                            maxLines = if (expanded) Int.MAX_VALUE else 3, overflow = TextOverflow.Ellipsis,
                            onTextLayout = { overflow = it.hasVisualOverflow || it.lineCount > 3 })
                        if (overflow) {
                            TextButton(onClick = { expanded = !expanded }, modifier = Modifier.testTag("timeline-toggle-${item.id}")) {
                                Text(if (expanded) model.t("收起", "Collapse") else model.t("展开", "Expand"))
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun TaskCode(value: String) {
    Text(value,
        style = LinearTokens.mono.copy(fontSize = MaterialTheme.typography.labelSmall.fontSize), color = linear.secondary, maxLines = 1)
}

@Composable
internal fun ProjectTaskCard(
    model: AppModel,
    task: ProjectTask,
    surfaceColor: Color,
    openSource: (String, String) -> Unit,
    jump: ProjectTaskJump? = null,
    showProject: Boolean = false,
    detail: Boolean = false
) {
    val scope = rememberCoroutineScope()
    var menu by remember { mutableStateOf(false) }
    var dialog by remember(task.id) { mutableStateOf<String?>(null) }
    // Bind a dialog to the version the owner saw, even if SSE refreshes the row.
    val observed = remember(task.id, dialog) { task }
    var editStatus by remember(task.id) { mutableStateOf(task.status) }
    var editTitle by remember(task.id) { mutableStateOf(task.title) }
    var editSummary by remember(task.id) { mutableStateOf(task.summary) }
    var busy by remember(task.id) { mutableStateOf(false) }
    var error by remember(task.id) { mutableStateOf("") }
    val member = model.memberName(task.bot_id.orEmpty(), task.bot_name)
    var editDescription by remember(task.id) { mutableStateOf(task.description) }
    val inFlight = busy || task.id in model.taskActionsInFlight

    fun run(block: suspend () -> String?) {
        if (inFlight) return
        busy = true
        error = ""
        scope.launch {
            try {
                val failure = block()
                if (failure == null) dialog = null else error = failure
            } finally {
                busy = false
            }
        }
    }

    val bringIntoView = remember { BringIntoViewRequester() }
    var highlighted by remember(task.id) { mutableStateOf(false) }
    LaunchedEffect(jump) {
        if (jump?.taskId == task.id) {
            highlighted = true
            withFrameNanos { }
            bringIntoView.bringIntoView()
            model.consumeTaskJump(jump)
        }
    }
    Surface(
        modifier = Modifier.fillMaxWidth().bringIntoViewRequester(bringIntoView).testTag("structured-task-${task.id}"),
        shape = LinearTokens.md,
        color = surfaceColor,
        border = if (detail || showProject) null else if (highlighted) BorderStroke(1.dp, linear.link) else linearBorder,
        tonalElevation = 0.dp
    ) {
        Column(Modifier.fillMaxWidth()) {
            Row(
                Modifier.fillMaxWidth().padding(vertical = 8.dp).then(if (showProject) Modifier else Modifier.padding(start = 10.dp, end = 4.dp)),
                horizontalArrangement = Arrangement.spacedBy(4.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                val canOpen = !task.bot_id.isNullOrBlank() && !task.session_id.isNullOrBlank()
                if (detail) {
                    Row(Modifier.weight(1f).heightIn(min = 48.dp).clickable(enabled = task.active) {
                        editStatus = task.status
                        editTitle = task.title
                        editSummary = task.summary
                        editDescription = task.description
                        dialog = "edit"
                    }, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        TaskStatusGlyph(task.status)
                        Text(projectTaskStatusLabel(model, task.status), style = MaterialTheme.typography.bodyMedium)
                        if (task.active) Text("⌄", color = linear.secondary)
                    }
                    if (task.planned) LinearTextButton(onClick = { run { model.startProjectTask(task) } },
                        modifier = Modifier.testTag("task-start-${task.id}")) { Text(model.t("开始执行", "Start task")) }
                } else {
                    Row(Modifier.weight(1f).heightIn(min = 48.dp).testTag("structured-task-link-${task.id}")
                        .clickable(role = Role.Button) { model.taskDetail = task }.padding(2.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Box(Modifier.padding(top = 3.dp)) { TaskStatusGlyph(task.status) }
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(task.title, style = MaterialTheme.typography.titleSmall, fontSize = 15.sp, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(5.dp), verticalAlignment = Alignment.CenterVertically) {
                                TaskCode(task.code)
                                task.project_id?.let { id ->
                                    val project = model.workspace.projects.find { it.id == id }
                                    Text("·", color = linear.muted)
                                    Box(Modifier.widthIn(max = 84.dp).then(if (showProject) Modifier.testTag("tasks-result-${task.id}").clickable { model.openTaskProject(task) } else Modifier)) {
                                        TaskCode(project?.code ?: task.project_code ?: project?.name.orEmpty())
                                    }
                                }
                                model.workspace.bots.find { it.id == task.bot_id }?.let {
                                    Avatar(model, it.name, it.avatarId, it.avatar_file_id, it.avatar_filename, size = 14.dp)
                                }
                                Text(member, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis,
                                    style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                                if (task.status == "blocked") Text(projectTaskStatusLabel(model, task.status),
                                    style = MaterialTheme.typography.labelSmall, color = linear.danger)
                                Text(taskTime(model, task.updated_at), style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                            }
                        }
                    }
                }
                Box {
                    LinearIconAction(
                        glyph = "⋯",
                        description = model.t("任务操作", "Task actions") + " · " + task.title,
                        enabled = !inFlight,
                        modifier = Modifier.size(48.dp).testTag("task-more-${task.id}")
                    ) { menu = true }
                    LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                        if (showProject && canOpen) {
                            LinearDropdownItem(model.t("查看对话", "Open chat"), onClick = {
                                menu = false
                                openSource(task.bot_id!!, task.session_id!!)
                            })
                        }
                        if (!detail && task.planned) {
                            LinearDropdownItem(model.t("开始执行", "Start task"), onClick = {
                                menu = false
                                run { model.startProjectTask(task) }
                            })
                        }
                        if (task.active) {
                            if (model.workspace.projects.any { it.id != task.project_id }) {
                                LinearDropdownItem(
                                    text = if (task.project_id == null) model.t("关联项目", "Link to project")
                                        else model.t("更换项目", "Move to project"),
                                    modifier = Modifier.testTag("task-link-${task.id}"),
                                    onClick = { menu = false; dialog = "move" }
                                )
                            }
                            if (task.project_id != null) {
                                LinearDropdownItem(text = model.t("解除关联", "Unlink project"),
                                    onClick = { menu = false; run { model.linkTask(task, null) } })
                            }
                            LinearDropdownItem(
                                text = model.t("标记完成", "Mark complete"),
                                modifier = Modifier.testTag("task-action-complete-${task.id}"),
                                onClick = {
                                    menu = false
                                    run { model.completeProjectTask(task) }
                                }
                            )
                            LinearDropdownItem(
                                text = model.t("编辑标题/摘要", "Edit title / summary"),
                                modifier = Modifier.testTag("task-action-edit-${task.id}"),
                                onClick = {
                                    menu = false
                                    editStatus = task.status
                                    editTitle = task.title
                                    editDescription = task.description
                                    editSummary = task.summary
                                    error = ""
                                    dialog = "edit"
                                }
                            )
                            HorizontalDivider(Modifier.padding(vertical = 4.dp), color = linear.floatingDivider)
                            LinearDropdownItem(
                                text = model.t("取消任务", "Cancel task"),
                                danger = true,
                                modifier = Modifier.testTag("task-action-cancel-${task.id}"),
                                onClick = {
                                    menu = false
                                    error = ""
                                    dialog = "cancel"
                                }
                            )
                        } else {
                            LinearDropdownItem(
                                text = model.t("重新打开", "Reopen"),
                                modifier = Modifier.testTag("task-action-reopen-${task.id}"),
                                enabled = !inFlight,
                                onClick = {
                                    menu = false
                                    run { model.reopenProjectTask(task) }
                                }
                            )
                        }
                    }
                }
            }
            if (detail) {
                Column(Modifier.padding(horizontal = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text(task.title, Modifier.padding(top = 8.dp), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        model.workspace.bots.find { it.id == task.bot_id }?.let {
                            Avatar(model, it.name, it.avatarId, it.avatar_file_id, it.avatar_filename, size = 16.dp)
                        }
                        Text(member, style = MaterialTheme.typography.labelMedium, color = linear.secondary)
                        if (task.project_id != null) LinearTextButton(onClick = { model.taskDetail = null; model.openTaskProject(task) }) {
                            Text(task.project_code ?: task.project_name ?: model.t("项目", "Project"))
                        }
                    }
                    if (task.description.isNotBlank()) Text(task.description, style = MaterialTheme.typography.bodyMedium)
                    if (task.summary.isNotBlank() && task.summary != task.description)
                        Text(task.summary, style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                    HorizontalDivider(color = linear.border)
                }
                TaskTimeline(model, task, member)
            }
            if (error.isNotBlank() && dialog == null) {
                Text(
                    error,
                    color = linear.danger,
                    style = MaterialTheme.typography.labelSmall,
                    modifier = Modifier.padding(start = 10.dp, end = 10.dp, bottom = 8.dp)
                )
            }
        }
    }

    if (dialog == "move") {
        ModalBottomSheet(
            onDismissRequest = { dialog = null },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = linear.floating,
            tonalElevation = 0.dp
        ) {
            ToastDialogHost()
            LinearSheetTopBar(model, model.t("选择项目", "Choose project"), "task-project-top-bar") { dialog = null }
            LazyColumn(Modifier.fillMaxWidth().heightIn(max = 360.dp), contentPadding = PaddingValues(vertical = 8.dp)) {
                items(model.workspace.projects.filter { it.id != task.project_id }, key = { it.id }) { project ->
                    LinearDropdownItem(text = project.name, enabled = !inFlight,
                        modifier = Modifier.testTag("task-target-${project.id}"),
                        onClick = { dialog = null; run { model.linkTask(observed, project.id) } })
                }
            }
        }
    }
    if (dialog == "edit") {
        val trimmedTitle = editTitle.trim()
        val valid = trimmedTitle.isNotEmpty() &&
            trimmedTitle.codePointCount(0, trimmedTitle.length) <= 120 &&
            editSummary.codePointCount(0, editSummary.length) <= 4000
        LinearFormPage(
            model = model, dismissEnabled = !inFlight,
            onDismissRequest = { if (!inFlight) dialog = null },
            title = { Text(model.t("编辑任务", "Edit task")) },
            text = {
                Column(Modifier.fillMaxWidth().testTag("task-edit-dialog"), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    StatusPicker(model, editStatus, TaskFilter.activeGroups) { editStatus = it }
                    LinearInput(
                        value = editTitle,
                        onValueChange = { if (it.codePointCount(0, it.length) <= 120) editTitle = it },
                        modifier = Modifier.fillMaxWidth().testTag("task-edit-title"),
                        enabled = !inFlight,
                        singleLine = true,
                        label = { Text(model.t("标题", "Title")) }
                    )
                    LinearInput(value = editDescription, onValueChange = { if (it.codePointCount(0,it.length) <= 8000) editDescription = it },
                        modifier = Modifier.fillMaxWidth().testTag("task-edit-description"), enabled = !inFlight,
                        minLines = 2, maxLines = 6, label = { Text(model.t("描述", "Description")) })
                    LinearInput(
                        value = editSummary,
                        onValueChange = { if (it.codePointCount(0, it.length) <= 4000) editSummary = it },
                        modifier = Modifier.fillMaxWidth().testTag("task-edit-summary"),
                        enabled = !inFlight,
                        minLines = 3,
                        maxLines = 6,
                        label = { Text(model.t("进展摘要", "Progress summary")) }
                    )
                    if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = {
                TextButton(
                    onClick = { run { model.editProjectTask(observed, editTitle, editSummary, editStatus.takeIf { it != observed.status }, editDescription) } },
                    enabled = !inFlight && valid,
                    modifier = Modifier.testTag("task-edit-save")
                ) { Text(if (inFlight) model.t("保存中…", "Saving…") else model.t("保存", "Save")) }
            }
        )
    }

    if (dialog == "cancel") {
        LinearDialog(
            onDismissRequest = { if (!inFlight) dialog = null },
            title = { Text(model.t("取消任务？", "Cancel task?")) },
            text = {
                Column(Modifier.fillMaxWidth().testTag("task-cancel-dialog"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        model.t(
                            "任务将移入历史。仍在设备上运行的执行任务不会停止。",
                            "The task will move to history. Existing device runs will not stop."
                        )
                    )
                    if (error.isNotBlank()) Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall)
                }
            },
            confirmButton = {
                LinearDangerButton(
                    onClick = { run { model.cancelProjectTask(observed) } },
                    enabled = !inFlight,
                    modifier = Modifier.testTag("task-cancel-confirm-${task.id}")
                ) { Text(model.t("取消任务", "Cancel task")) }
            },
            dismissButton = {
                LinearTextButton(onClick = { if (!inFlight) dialog = null }, enabled = !inFlight) {
                    Text(model.t("返回", "Go back"))
                }
            }
        )
    }
}

@Composable
internal fun ProjectTasksSection(
    model: AppModel,
    project: Project,
    compact: Boolean = false,
    openAll: (() -> Unit)? = null
) {
    val tasks = project.resolvedActiveTasks(model.workspace)
    val plans = tasks.planQueue()
    val pending = tasks.filterNot { it.planned }
    val visible = if (compact) (pending + plans).take(2) else pending
    val cardSurface = if (compact) linear.panel else linear.canvas
    val jump = model.taskJump?.takeIf { !compact && it.projectId == project.id }
    var expanded by remember(project.id) { mutableStateOf(false) }
    var creating by remember(project.id) { mutableStateOf(false) }
    LaunchedEffect(jump) { if (jump?.past == true) expanded = true }
    var history by remember(project.id) { mutableStateOf<List<ProjectTask>?>(null) }
    var historyFailed by remember(project.id) { mutableStateOf(false) }
    var retryTick by remember(project.id) { mutableIntStateOf(0) }
    val visibleHistory = history?.let { visiblePastProjectTasks(it, tasks) }

    LaunchedEffect(expanded, project.id, model.projectHistoryRevision, project.tasks, retryTick) {
        if (!expanded) return@LaunchedEffect
        historyFailed = false
        try {
            history = model.loadProjectHistoryTasks(project.id)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            historyFailed = true
        }
    }

    Column(Modifier.fillMaxWidth().testTag("project-tasks-${project.id}"), verticalArrangement = Arrangement.spacedBy(7.dp)) {
        if (compact) {
            if (tasks.isNotEmpty()) TaskSectionLabel(model.t("任务", "Tasks"))
            visible.forEach { task ->
                key(task.id) { ProjectTaskCard(model, task, cardSurface, model::openSourceConversation, jump) }
            }
        } else {
            LinearTextButton(onClick = { creating = true }, modifier = Modifier.heightIn(min = 48.dp).testTag("new-plan-${project.id}")) {
                Text(model.t("新建任务", "New task"), maxLines = 1)
            }
            TaskFilter.activeGroups.forEach { group ->
                val grouped = if (group == TaskFilter.Planned) plans else pending.filter(group::includes)
                if (grouped.isNotEmpty()) TaskSectionLabel(model.t(group.zh, group.en))
                grouped.forEach { task ->
                    key(task.id) { ProjectTaskCard(model, task, cardSurface, model::openSourceConversation, jump) }
                }
            }
        }
        if (compact && visible.size < tasks.size) {
            val remaining = tasks.size - visible.size
            Text(
                model.t("还有 $remaining 项任务", "$remaining more"),
                style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.Medium),
                color = linear.secondary,
                modifier = Modifier
                    .clip(LinearTokens.xs)
                    .then(if (openAll != null) Modifier.clickable(role = Role.Button, onClick = openAll) else Modifier)
                    .testTag("project-tasks-more-${project.id}")
                    .padding(vertical = 2.dp)
            )
        }
        Row(
            Modifier.clip(LinearTokens.xs)
                .testTag("project-task-history-${project.id}")
                .clickable(role = Role.Button) { expanded = !expanded }
                .heightIn(min = 48.dp)
                .padding(vertical = 3.dp, horizontal = 2.dp),
            horizontalArrangement = Arrangement.spacedBy(4.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            if (expanded) LinearChevronDown(color = linear.secondary, size = 12.dp)
            else LinearChevronRight(color = linear.secondary, size = 12.dp)
            Text(
                model.t("历史任务", "Past tasks"),
                style = MaterialTheme.typography.labelMedium,
                color = linear.secondary
            )
        }
        if (expanded) {
            when {
                historyFailed -> Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    Text(
                        model.t("无法加载历史任务，请重试。", "Could not load past tasks. Try again."),
                        color = linear.danger,
                        style = MaterialTheme.typography.labelSmall,
                        modifier = Modifier.weight(1f)
                    )
                    LinearTextButton(
                        onClick = { retryTick++ },
                        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp)
                    ) { Text(model.t("重试", "Retry"), style = MaterialTheme.typography.labelSmall) }
                }
                visibleHistory == null -> Text(
                    model.t("加载中…", "Loading…"),
                    color = linear.secondary,
                    style = MaterialTheme.typography.labelSmall
                )
                visibleHistory.isEmpty() -> Text(
                    model.t("暂无历史任务", "No past tasks"),
                    color = linear.secondary,
                    style = MaterialTheme.typography.labelSmall
                )
                else -> Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    visibleHistory.forEach { task ->
                        key(task.id) {
                            ProjectTaskCard(model, task, cardSurface, model::openSourceConversation, jump)
                        }
                    }
                }
            }
        }
    }
    if (creating) NewPlanDialog(model, project.id) { creating = false }
}

@Composable
private fun TaskSectionLabel(title: String) {
    Text(title, style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.Medium), color = linear.secondary)
}

@Composable
private fun StatusPicker(model: AppModel, status: String, options: List<TaskFilter>, select: (String) -> Unit) {
    var menu by remember { mutableStateOf(false) }
    Box {
        LinearTextButton(onClick = { menu = true }, modifier = Modifier.heightIn(min = 48.dp)) {
            TaskStatusGlyph(status)
            Text(projectTaskStatusLabel(model, status), Modifier.padding(horizontal = 6.dp))
            LinearChevronDown(size = 12.dp)
        }
        LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            options.forEach { option ->
                LinearDropdownItem(model.t(option.zh, option.en), leadingIcon = { TaskStatusGlyph(option.wire) },
                    onClick = { menu = false; select(option.wire) })
            }
        }
    }
}

@Composable
internal fun NewPlanDialog(model: AppModel, projectId: String?, close: () -> Unit) {
    var status by remember { mutableStateOf("planned") }
    var project by remember { mutableStateOf(projectId) }
    var menu by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    var title by remember { mutableStateOf("") }
    var description by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    val requestId = remember(project, title, description, status) { java.util.UUID.randomUUID().toString() }
    var busy by remember { mutableStateOf(false) }
    LinearFormPage(
        model = model, dismissEnabled = !busy,
        onDismissRequest = { if (!busy) close() },
        title = { Text(model.t("新建任务", "New task")) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    StatusPicker(model, status, listOf(TaskFilter.Planned, TaskFilter.Todo)) { status = it }
                    if (projectId == null) Box {
                        val personal = model.t("个人任务", "Personal task")
                        LinearTextButton(onClick = { menu = true }) {
                            Text(model.workspace.projects.find { it.id == project }?.name ?: personal, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            LinearChevronDown(size = 12.dp)
                        }
                        LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                            LinearDropdownItem(personal, onClick = { project = null; menu = false })
                            model.workspace.projects.forEach { item ->
                                LinearDropdownItem(item.name, onClick = { project = item.id; menu = false })
                            }
                        }
                    }
                }
                LinearInput(title, { if (it.codePointCount(0, it.length) <= 120) title = it },
                    modifier = Modifier.fillMaxWidth().testTag("new-plan-title"), singleLine = true, enabled = !busy,
                    label = { Text(model.t("标题", "Title")) })
                LinearInput(description, { if (it.codePointCount(0, it.length) <= 8000) description = it },
                    modifier = Modifier.fillMaxWidth(), minLines = 2, maxLines = 4, enabled = !busy,
                    label = { Text(model.t("说明（可选）", "Description (optional)")) })
                error?.let { Text(it, color = linear.danger, style = MaterialTheme.typography.bodySmall) }
            }
        },
        confirmButton = {
            TextButton(enabled = title.isNotBlank() && !busy, modifier = Modifier.heightIn(min = 48.dp).testTag("new-plan-save"), onClick = {
                if (busy) return@TextButton
                busy = true
                scope.launch {
                    error = model.createProjectTask(project, title, description, status, requestId)
                    busy = false
                    if (error == null) close()
                }
            }) { Text(model.t("新建", "Create")) }
        }
    )
}

@Composable
internal fun AllProjectTasksScreen(model: AppModel) {
    ReportDetailVisibility(false)
    var creating by remember { mutableStateOf(false) }
    if (creating) NewPlanDialog(model, null) { creating = false }
    var filter by rememberSaveable { mutableStateOf(TaskFilter.Open) }
    var query by rememberSaveable { mutableStateOf("") }
    var menu by remember { mutableStateOf(false) }

    var retries by remember { mutableIntStateOf(0) }
    val open = model.workspace.activeTaskRows
    val openIDs = open.mapTo(HashSet()) { it.id }
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    val closed = filter == TaskFilter.Done || filter == TaskFilter.Canceled
    val status = when {
        closed -> filter.wire
        filter == TaskFilter.Open && open.isEmpty() && query.isBlank() -> "all"
        else -> null
    }
    val revision = model.projectHistoryRevision
    var remote by remember(status, revision, retries) { mutableStateOf<List<ProjectTask>?>(null) }
    var error by remember(status, revision, retries) { mutableStateOf(false) }
    LaunchedEffect(status, revision, retries) {
        if (status == null) return@LaunchedEffect
        try { remote = model.loadTasks(status) }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { error = true }
    }
    val rows = (remote ?: open).filter {
        filter.includes(it) && it.matches(query) && (!closed || it.id !in openIDs)
    }
    Column(Modifier.fillMaxSize().background(linear.canvas)) {
        PageTopBar(model, model.t("任务", "Tasks")) {
            LinearIconAction("+", model.t("新建任务", "New task"), modifier = Modifier.testTag("new-task")) { creating = true }
        }
        Column(Modifier.widthIn(max = 750.dp).fillMaxWidth().align(Alignment.CenterHorizontally).weight(1f).imePadding()
            .padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            LinearInput(query, { query = it }, modifier = Modifier.fillMaxWidth().testTag("tasks-query"), singleLine = true,
                placeholder = { Text(model.t("搜索编号或标题", "Search code or title")) },
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(onSearch = { keyboard?.hide(); focus.clearFocus() }))
            Box {
                LinearTextButton(onClick = { menu = true }, modifier = Modifier.heightIn(min = 48.dp).testTag("tasks-filter")) {
                    if (filter != TaskFilter.Open) {
                        TaskStatusGlyph(filter.wire)
                        Spacer(Modifier.width(6.dp))
                    }
                    Text(model.t(filter.zh, filter.en))
                    Spacer(Modifier.width(6.dp))
                    LinearChevronDown(size = 12.dp)
                }
                LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                    TaskFilter.entries.forEach { option ->
                        LinearDropdownItem(text = model.t(option.zh, option.en), modifier = Modifier.testTag("tasks-filter-${option.wire}"),
                            leadingIcon = { if (option != TaskFilter.Open) TaskStatusGlyph(option.wire) },
                            onClick = { filter = option; menu = false })
                    }
                    HorizontalDivider(color = linear.border)
                    LinearDropdownItem(text = pageTitle(model, Page.Schedules), modifier = Modifier.testTag("tasks-filter-periodic"),
                        leadingIcon = { PageGlyph(Page.Schedules) }, onClick = {
                            menu = false
                            model.page = Page.Schedules
                        })
                }
            }
            when {
                error -> LinearTextButton(onClick = { retries++ }) { Text(model.t("无法加载任务，重试", "Couldn't load tasks. Retry")) }
                status != null && remote == null -> LinearProgressBar()
                rows.isEmpty() && status == "all" -> RiverEmpty(model, River.Summit,
                    if (remote.isNullOrEmpty()) model.t("暂无任务", "No tasks yet")
                    else model.t("暂无未完成的任务", "No open tasks"),
                    Modifier.weight(1f).testTag("tasks-empty"),
                    model.t("点右上角的 ＋ 新建任务", "Tap + to create a task"))
                rows.isEmpty() -> RiverEmpty(model, River.Drift,
                    if (query.isNotBlank()) model.t("没有找到相关任务", "No tasks found")
                    else model.t("没有符合条件的任务", "No matching tasks"), Modifier.weight(1f)) {
                    LinearSecondaryButton({
                        query = ""; filter = TaskFilter.Open; focus.clearFocus()
                    }, Modifier.heightIn(min = 48.dp).testTag("tasks-clear")) {
                        Text(when {
                            filter == TaskFilter.Open -> model.t("清除搜索", "Clear search")
                            query.isBlank() -> model.t("清除筛选", "Clear filters")
                            else -> model.t("清除搜索和筛选", "Clear search and filters")
                        })
                    }
                }
                else -> LazyColumn(Modifier.testTag("all-project-tasks")) {
                    val groups = if (filter == TaskFilter.Open) TaskFilter.activeGroups else listOf(filter)
                    groups.forEach { group ->
                        val grouped = if (group == TaskFilter.Planned) rows.planQueue() else rows.filter(group::includes)
                        if (grouped.isNotEmpty() && filter == TaskFilter.Open) {
                            item {
                                Row(Modifier.padding(top = 14.dp, bottom = 2.dp), horizontalArrangement = Arrangement.spacedBy(7.dp),
                                    verticalAlignment = Alignment.CenterVertically) {
                                    Text(model.t(group.zh, group.en), style = MaterialTheme.typography.labelLarge,
                                        fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = linear.secondary)
                                    Text(grouped.size.toString(), style = MaterialTheme.typography.labelMedium, color = linear.muted)
                                }
                            }
                        }
                        items(grouped, key = { it.id }) { task ->
                            ProjectTaskCard(model, task, Color.Transparent, model::openSourceConversation, showProject = true)
                            if (task.id != grouped.last().id) HorizontalDivider(Modifier.padding(start = 25.dp), color = linear.border)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun ProjectDevicesSection(model: AppModel, project: Project) {
    val scope = rememberCoroutineScope()
    val relations = project.node_relations
    val available = model.workspace.nodes.filter { node ->
        node.owned == true && !node.isTemporary && relations.none { it.node_id == node.node_id }
    }
    var editing by remember(project.id) { mutableStateOf(false) }
    var nodeId by remember(project.id) { mutableStateOf("") }
    var value by remember(project.id) { mutableStateOf("") }
    var busy by remember(project.id) { mutableStateOf(false) }
    var error by remember(project.id) { mutableStateOf("") }

    fun start(id: String, description: String) {
        nodeId = id
        value = description
        error = ""
        editing = true
    }

    Panel {
        Heading(model.t("设备", "Devices")) {
            if (available.isNotEmpty()) {
                LinearTextButton(
                    onClick = { start(available.first().node_id, "") },
                    enabled = !model.busy,
                    modifier = Modifier.testTag("project-add-device-purpose")
                ) { Text(model.t("添加用途", "Add purpose")) }
            }
        }
        if (relations.isEmpty()) {
            SectionEmptyState(model.t("暂无设备用途备注", "No device purposes"), Modifier.testTag("project-devices-empty"))
        } else {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                relations.forEach { relation ->
                    key(relation.node_id) {
                        val node = model.workspace.nodes.firstOrNull { it.node_id == relation.node_id }
                        val displayName = model.nodeDisplayName(relation.node_id, relation.node_name).orEmpty().ifBlank { relation.node_id }
                        Row(
                            Modifier.fillMaxWidth()
                                .clip(LinearTokens.sm)
                                .testTag("project-device-relation-${relation.node_id}")
                                .padding(vertical = 4.dp),
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Surface(
                                shape = LinearTokens.sm,
                                color = linear.canvas,
                                tonalElevation = 0.dp,
                                modifier = Modifier.size(34.dp)
                            ) {
                                Box(contentAlignment = Alignment.Center) {
                                    if (node != null) NodeTypeIcon(node, Modifier.size(18.dp))
                                    else ActivityTypeGlyph("device_run", color = linear.secondary, size = 17.dp)
                                }
                            }
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    displayName,
                                    style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.Medium),
                                    color = linear.ink,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                                if (relation.relation_description.isNotBlank()) {
                                    Text(
                                        relation.relation_description,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = linear.secondary
                                    )
                                }
                            }
                            Box(
                                Modifier.size(34.dp)
                                    .clip(LinearTokens.sm)
                                    .testTag("project-edit-device-purpose-${relation.node_id}")
                                    .clickable(enabled = !model.busy, role = Role.Button) {
                                        start(relation.node_id, relation.relation_description)
                                    }
                                    .semantics { contentDescription = model.t("编辑用途", "Edit purpose") + " · " + displayName },
                                contentAlignment = Alignment.Center
                            ) {
                                PencilGlyph(color = if (model.busy) linear.weak else linear.secondary, size = 15.dp)
                            }
                        }
                    }
                }
            }
        }
    }

    if (editing) {
        val existing = relations.any { it.node_id == nodeId }
        val valid = validNodePurpose(value)
        val existingName = model.nodeDisplayName(
            nodeId,
            relations.firstOrNull { it.node_id == nodeId }?.node_name
        ).orEmpty().ifBlank { nodeId }
        LinearFormPage(
            model = model, dismissEnabled = !busy,
            onDismissRequest = { if (!busy) editing = false },
            title = {
                Text(
                    if (existing) model.t("编辑设备用途", "Edit device purpose")
                    else model.t("添加设备用途", "Add device purpose")
                )
            },
            text = {
                Column(Modifier.fillMaxWidth().testTag("project-device-purpose-dialog"), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    if (existing) {
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(model.t("设备", "Device"), style = MaterialTheme.typography.labelMedium, color = linear.secondary)
                            Text(existingName, style = MaterialTheme.typography.bodyMedium.copy(fontWeight = FontWeight.SemiBold), color = linear.ink)
                        }
                    } else {
                        Choice(
                            model.t("设备", "Device"),
                            nodeId,
                            available.map { it.node_id to model.nodeDisplayName(it) },
                            { nodeId = it },
                            enabled = !busy
                        )
                    }
                    LinearInput(
                        value = value,
                        onValueChange = { value = it; error = "" },
                        modifier = Modifier.fillMaxWidth().testTag("device-purpose-input"),
                        enabled = !busy,
                        singleLine = true,
                        isError = !valid,
                        label = { Text(model.t("用途备注", "Purpose")) },
                        placeholder = { Text(model.t("一句话描述用途", "Describe its purpose")) }
                    )
                    if (!valid) {
                        Text(
                            model.t("用途备注限 200 字，且只能填写一行。", "Use one line, up to 200 characters."),
                            color = linear.danger,
                            style = MaterialTheme.typography.bodySmall,
                            modifier = Modifier.testTag("device-purpose-error")
                        )
                    }
                    if (error.isNotBlank()) {
                        Text(
                            error,
                            color = linear.danger,
                            style = MaterialTheme.typography.bodySmall,
                            modifier = Modifier.testTag("device-purpose-error")
                        )
                    }
                }
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        if (!busy && nodeId.isNotBlank() && valid) {
                            busy = true
                            error = ""
                            scope.launch {
                                try {
                                    val failure = model.saveProjectNodeRelation(project.id, nodeId, value)
                                    if (failure == null) editing = false else error = failure
                                } finally {
                                    busy = false
                                }
                            }
                        }
                    },
                    enabled = !busy && nodeId.isNotBlank() && valid,
                    modifier = Modifier.testTag("device-purpose-save")
                ) { Text(if (busy) model.t("保存中…", "Saving…") else model.t("保存", "Save")) }
            }
        )
    }
}
