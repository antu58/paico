package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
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
import androidx.compose.ui.draw.drawBehind
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

internal class TaskNavigation {
    // Each opening owns its dismissal, even when a later screen displays the same task.
    class Target(val task: Task, val activityId: String? = null, val fromMessage: Boolean = false)
    var target by mutableStateOf<Target?>(null)
        private set

    fun show(task: Task?, activityId: String? = null) {
        target = task?.let { Target(it, activityId) }
    }

    fun openMessage(task: Task) {
        if (target == null) target = Target(task, fromMessage = true)
    }

    fun dismiss(owner: Target) {
        if (target === owner) target = null
    }
}

internal fun taskStatusLabel(model: AppModel, status: String): String = when (status) {
    "planned" -> model.t("待规划", "Backlog")
    "todo" -> model.t("待办", "Todo")
    "doing" -> model.t("进行中", "In Progress")
    "needs-you" -> model.t("待你处理", "Needs You")
    "blocked" -> model.t("受阻", "Blocked")
    "done" -> model.t("已完成", "Done")
    "canceled" -> model.t("已取消", "Canceled")
    else -> model.t("未知", "Unknown")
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
        val stroke = (if (status == "doing") 1.75f else 1.9f) * s
        val center = Offset(12f * s, 12f * s)
        val radius = (if (status == "doing") 10f else 9.2f) * s
        val dash = if (status == "planned") PathEffect.dashPathEffect(floatArrayOf(3 * s, 2.5f * s)) else null
        drawCircle(color, radius, center, style = Stroke(stroke, pathEffect = dash))
        when (status) {
            "doing" -> {
                val r = 7.35f * s
                drawArc(color, -90f, 180f, true, center - Offset(r, r), Size(2 * r, 2 * r))
            }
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
private fun TaskProgress(model: AppModel, task: Task, reviews: List<TaskActivity>) {
    val active = task.activities.filter { it.current(task) && (it.status == "queued" || it.status == "running") }
    val returning = active.count { it.activity_type == "receipt" }
    val delegated = active.size - returning
    val labels = buildList {
        if (reviews.isNotEmpty()) add(model.t("${reviews.size} 项待确认", "${reviews.size} to review"))
        if (delegated > 0) add(model.t("$delegated 项进行中", "$delegated in progress"))
        if (returning > 0) add(model.t("$returning 项交接中", if (returning == 1) "1 handoff pending" else "$returning handoffs pending"))
    }
    if (labels.isNotEmpty()) Text(labels.joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
    reviews.forEach { item ->
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).clickable(role = Role.Button) { model.openActivity(item) },
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(item.summary.ifBlank { model.t("查看原消息", "View original message") }, Modifier.weight(1f),
                maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium)
            Text(model.t("去处理", "Review"), color = linear.warning, style = MaterialTheme.typography.bodySmall)
            LinearChevronRight(size = 12.dp)
        }
    }
}

private fun TaskActivity.peer(model: AppModel): String {
    if (activity_type == "device_run" || node_id != null)
        return model.nodeDisplayName(node_id, node_alias?.ifBlank { null } ?: node_name).orEmpty().ifBlank { model.t("设备", "Device") }
    val receipt = activity_type == "receipt"
    return model.memberName((if (receipt) source_bot_id else target_bot_id).orEmpty(),
        (if (receipt) source_bot_name else target_bot_name).orEmpty()).ifBlank { model.t("派派", "Pai") }
}

@Composable
private fun TaskTimeline(model: AppModel, task: Task, member: String, activityId: String?, inSheet: Boolean) {
    val rows = task.activities.sortedWith(compareBy(
        { runCatching { Instant.parse(it.created_at.ifBlank { it.updated_at }) }.getOrNull() },
        { it.created_seq }, { it.reply_to_card_id != null }))
    val line = if (inSheet) linear.hairline else linear.border
    Column(Modifier.padding(horizontal = if (inSheet) 10.dp else 12.dp).testTag("task-timeline")) {
        Text(model.t("动态", "Activity"), Modifier.padding(vertical = 16.dp), style = MaterialTheme.typography.titleMedium,
            color = if (inSheet) linear.muted else Color.Unspecified)
        (listOf(null) + rows).forEachIndexed { index, item ->
            val waiting = item?.reviewable(task) == true
            val issue = when (item?.channel_status) {
                "undelivered" -> model.t("请求未送达", "Request not delivered")
                "disconnected" -> model.t("连接中断", "Connection lost")
                "timeout" -> model.t("调用超时", "Call timed out")
                "interrupted" -> model.t("执行通道异常", "Execution channel error")
                "receipt_error" -> model.t("回执整理中断", "Reply processing interrupted")
                else -> null
            }
            val ring = when {
                item?.channel_status == "returned" -> linear.success
                issue != null -> linear.danger
                waiting -> linear.warning
                else -> linear.weak
            }
            val title = when {
                item == null -> model.t("$member 创建了任务", "$member created the task")
                issue != null -> (if (item.activity_type == "receipt") "← " else "→ ") + issue + " · " + item.peer(model)
                item.activity_type == "schedule" -> model.t("发起定时任务", "Scheduled request")
                item.activity_type == "needs_you" -> if (waiting) model.t("等待你的确认", "Awaiting your decision")
                    else model.t("发起确认", "Requested a decision")
                else -> handoffText(if (item.activity_type == "receipt") item.receipt_source else "out",
                    item.peer(model), item.action_title, model.display.english())
            }
            val linked = item != null && !item.session_id.isNullOrBlank() && !item.bot_id.isNullOrBlank() &&
                (item.activity_type != "needs_you" || item.id != task.id)
            val source = if (linked) {
                Modifier.testTag("task-activity-${item.activity_type}-${item.id}")
                    .clickable(role = Role.Button, onClickLabel = model.t("查看原消息", "View original message")) {
                        model.openActivity(item)
                    }
            } else Modifier
            val expanded = item != null && item.id == activityId
            val focus = if (expanded) {
                val target = remember { BringIntoViewRequester() }
                LaunchedEffect(activityId) {
                    withFrameNanos { }
                    target.bringIntoView()
                }
                Modifier.bringIntoViewRequester(target).background(linear.workspaceSelection, LinearTokens.md)
            } else Modifier
            Row(Modifier.fillMaxWidth().then(focus).then(source).heightIn(min = 48.dp).drawBehind {
                val center = Offset(9.dp.toPx(), size.height / 2)
                val gap = 8.dp.toPx()
                if (index != 0) drawLine(line, Offset(center.x, 0f), Offset(center.x, center.y - gap), 1.dp.toPx())
                if (index != rows.size) drawLine(line, Offset(center.x, center.y + gap), Offset(center.x, size.height), 1.dp.toPx())
                drawCircle(ring, 4.25.dp.toPx(), center, style = Stroke(1.5.dp.toPx()))
            }.padding(start = 27.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (expanded) {
                    Column(Modifier.weight(1f).padding(vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(title, style = MaterialTheme.typography.bodyMedium)
                        Text(markdownSummary(item.summary).ifBlank { taskTime(model, item.created_at.ifBlank { item.updated_at }) },
                            Modifier.testTag("task-expanded-${item.id}"), style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                    }
                } else Text(title, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium,
                    maxLines = if (inSheet && issue != null) Int.MAX_VALUE else 1,
                    overflow = TextOverflow.Ellipsis, color = if (waiting) linear.warning else linear.secondary)
                if (linked && waiting) Text(model.t("去处理", "Review"), style = MaterialTheme.typography.bodySmall, color = linear.warning)
                Text(messageTime(item?.created_at?.ifBlank { item.updated_at } ?: task.created_at).orEmpty(),
                    style = MaterialTheme.typography.bodySmall, color = linear.weak, softWrap = false)
                if (linked) LinearChevronRight(size = 12.dp)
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
internal fun TaskCard(
    model: AppModel,
    task: Task,
    surfaceColor: Color,
    openSource: (String, String) -> Unit,
    activityId: String? = null,
    close: (() -> Unit)? = null,
    inSheet: Boolean = false,
    open: (() -> Unit)? = null
) {
    val detail = open == null
    val compact = !detail && LocalWide.current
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
    val member = model.memberName(task.bot_id.orEmpty(), task.bot_name).ifBlank { model.t("未分配", "Unassigned") }
    var editDescription by remember(task.id) { mutableStateOf(task.description) }
    val inFlight = busy || task.id in model.taskActionsInFlight
    val reviews = task.reviews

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

    fun edit(status: String) {
        editStatus = status
        editTitle = task.title
        editDescription = task.description
        editSummary = task.summary
        error = ""
        dialog = "edit"
    }

    val canOpen = !task.bot_id.isNullOrBlank() && !task.session_id.isNullOrBlank()
    @Composable
    fun MoreActions() {
        Box {
            LinearIconAction(
                glyph = "⋯",
                description = model.t("任务操作", "Task actions") + " · " + task.title,
                enabled = !inFlight,
                modifier = Modifier.size(48.dp).testTag("task-more-${task.id}")
            ) { menu = true }
            LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                if (canOpen) {
                    LinearDropdownItem(model.t("查看对话", "Open chat"), onClick = {
                        menu = false
                        openSource(task.bot_id!!, task.session_id!!)
                    })
                }
                if (!detail && task.planned) {
                    LinearDropdownItem(model.t("开始执行", "Start task"), onClick = {
                        menu = false
                        run { model.startTask(task) }
                    })
                }
                if (task.active) {
                    LinearDropdownItem(
                        text = model.t("标记完成", "Mark complete"),
                        modifier = Modifier.testTag("task-action-complete-${task.id}"),
                        onClick = {
                            menu = false
                            run { model.completeTask(task) }
                        }
                    )
                    LinearDropdownItem(
                        text = model.t("编辑标题/摘要", "Edit title / summary"),
                        modifier = Modifier.testTag("task-action-edit-${task.id}"),
                        onClick = {
                            menu = false
                            edit(task.status)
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
                            run { model.reopenTask(task) }
                        }
                    )
                }
            }
        }
    }

    Surface(
        modifier = Modifier.fillMaxWidth().testTag("structured-task-${task.id}"),
        shape = if (inSheet) androidx.compose.ui.graphics.RectangleShape else LinearTokens.md,
        color = surfaceColor
    ) {
        Column(Modifier.fillMaxWidth()) {
            if (detail) {
                if (inSheet && close != null) {
                    Row(Modifier.fillMaxWidth().padding(start = 20.dp, end = 8.dp), verticalAlignment = Alignment.CenterVertically) {
                        Text(task.code, Modifier.weight(1f), style = LinearTokens.mono, color = linear.secondary,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                        MoreActions()
                        LinearIconAction("×", model.t("关闭", "Close"), Modifier.testTag("task-detail-close"), onClick = close)
                    }
                    if (error.isNotBlank() && dialog == null) {
                        Text(error, Modifier.padding(horizontal = 20.dp), color = linear.danger, style = MaterialTheme.typography.bodySmall)
                    }
                } else if (close != null) TaskDetailBar(model, "task", close, { TaskCode(task.code) }) { MoreActions() }
                val scroll = if (close == null) Modifier else Modifier.verticalScroll(rememberScrollState())
                Column(Modifier.widthIn(max = 760.dp).fillMaxWidth().align(Alignment.CenterHorizontally)
                    .then(scroll).padding(horizontal = 10.dp, vertical = 8.dp)) {
                    Column(Modifier.padding(horizontal = 10.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        if (inSheet) Text(task.title, style = MaterialTheme.typography.headlineMedium, color = linear.ink)
                        else TaskDetailTitle(task.title)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(16.dp),
                            itemVerticalAlignment = Alignment.CenterVertically) {
                            if (task.active) StatusPicker(model, task.status, TaskFilter.activeGroups,
                                Modifier.testTag("task-state"), enabled = !inFlight, select = ::edit)
                            else Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                TaskStatusGlyph(task.status)
                                Text(taskStatusLabel(model, task.status), style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                            }
                            val owner = if (inSheet && canOpen) Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp).clickable(
                                role = Role.Button, onClickLabel = model.t("查看对话", "Open chat")
                            ) { openSource(task.bot_id!!, task.session_id!!) } else Modifier
                            Row(owner, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                model.workspace.bots.find { it.id == task.bot_id }?.let { Avatar(model, it, size = 16.dp) }
                                Text(member, style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                            }
                            if (task.planned) LinearTextButton(onClick = { run { model.startTask(task) } },
                                modifier = Modifier.heightIn(min = 48.dp).testTag("task-start-${task.id}")) {
                                Text(model.t("开始执行", "Start task"))
                            }
                        }
                        TaskProgress(model, task, reviews)
                        val body = if (inSheet) LinearTokens.body else MaterialTheme.typography.bodyMedium
                        val ink = if (inSheet) linear.muted else Color.Unspecified
                        if (task.description.isNotBlank()) Text(task.description, style = body, color = ink)
                        if (task.done_means.isNotBlank()) Text(model.t("完成标准：", "Done when: ") + task.done_means, style = body, color = ink)
                        if (task.summary.isNotBlank() && task.summary != task.description)
                            Text(task.summary, style = body, color = linear.secondary)
                        task.terminalNote?.let { note ->
                            val label = if (task.status == "done") model.t("完成说明：", "Completion note: ") else model.t("取消原因：", "Cancellation reason: ")
                            Text(label + note, style = body, color = ink)
                        }
                        HorizontalDivider(Modifier.padding(top = if (inSheet) 10.dp else 0.dp),
                            color = if (inSheet) linear.floatingDivider else linear.border)
                    }
                    TaskTimeline(model, task, member, activityId, inSheet)
                }
            } else {
                Row {
                    TaskListEntry(task.title, Modifier.weight(1f).testTag("structured-task-link-${task.id}"),
                        open = requireNotNull(open), glyph = { TaskStatusGlyph(task.status, 16.dp) }) {
                        TaskCode(task.code)
                        if (!compact || (reviews.isEmpty() && task.status != "blocked")) {
                            model.workspace.bots.find { it.id == task.bot_id }?.let { Avatar(model, it, size = 14.dp) }
                            Text(member, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis,
                                style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                        }
                        if (reviews.isNotEmpty()) Text(model.t("${reviews.size} 项待确认", "${reviews.size} to review"),
                            style = MaterialTheme.typography.labelSmall, color = linear.warning)
                        if (task.status == "blocked") Text(taskStatusLabel(model, task.status),
                            style = MaterialTheme.typography.labelSmall, color = linear.danger)
                        if (!compact) Text(taskTime(model, task.updated_at), style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                    }
                    MoreActions()
                }
            }
            if (!inSheet && error.isNotBlank() && dialog == null) {
                Text(
                    error,
                    color = linear.danger,
                    style = MaterialTheme.typography.labelSmall,
                    modifier = Modifier.padding(start = 10.dp, end = 10.dp, bottom = 8.dp)
                )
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
                    onClick = { run { model.editTask(observed, editTitle, editSummary, editStatus.takeIf { it != observed.status }, editDescription) } },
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
                    onClick = { run { model.cancelTask(observed) } },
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
private fun StatusPicker(model: AppModel, status: String, options: List<TaskFilter>,
    modifier: Modifier = Modifier, enabled: Boolean = true, select: (String) -> Unit) {
    var menu by remember { mutableStateOf(false) }
    Box {
        LinearTextButton(onClick = { menu = true }, enabled = enabled,
            modifier = modifier.heightIn(min = 48.dp).background(if (menu) linear.surfaceHoverSoft else Color.Transparent, LinearTokens.md),
            contentPadding = PaddingValues(horizontal = 4.dp)) {
            TaskStatusGlyph(status)
            Text(taskStatusLabel(model, status), Modifier.padding(horizontal = 6.dp))
            LinearChevronDown(size = 12.dp)
        }
        LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            options.forEach { option ->
                LinearDropdownItem(model.t(option.zh, option.en), selected = option.wire == status, leadingIcon = { TaskStatusGlyph(option.wire, 14.dp) },
                    onClick = { menu = false; select(option.wire) })
            }
        }
    }
}

@Composable
internal fun NewPlanDialog(model: AppModel, close: () -> Unit) {
    var status by remember { mutableStateOf("planned") }
    val scope = rememberCoroutineScope()
    var title by remember { mutableStateOf("") }
    var description by remember { mutableStateOf("") }
    var error by remember { mutableStateOf<String?>(null) }
    val requestId = remember(title, description, status) { java.util.UUID.randomUUID().toString() }
    var busy by remember { mutableStateOf(false) }
    LinearFormPage(
        model = model, dismissEnabled = !busy,
        onDismissRequest = { if (!busy) close() },
        title = { Text(model.t("新建任务", "New task")) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                StatusPicker(model, status, listOf(TaskFilter.Planned, TaskFilter.Todo)) { status = it }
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
                    error = model.createTask(title, description, status, requestId)
                    busy = false
                    if (error == null) close()
                }
            }) { Text(model.t("新建", "Create")) }
        }
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun MessageTaskSheet(model: AppModel, initial: Task, close: () -> Unit) {
    val pane = LocalDialogPane.current ?: PaddingValues()
    // On a horizontal fold the half-height anchor can land directly on the hinge.
    val tabletop = pane.calculateTopPadding() > 0.dp || pane.calculateBottomPadding() > 0.dp
    val state = rememberModalBottomSheetState(skipPartiallyExpanded = tabletop)
    val scope = rememberCoroutineScope()
    ModalBottomSheet(
        onDismissRequest = close,
        sheetState = state,
        modifier = Modifier.padding(pane).testTag("message-task-sheet"),
        sheetMaxWidth = BottomSheetDefaults.SheetMaxWidth,
        containerColor = linear.floating,
        contentWindowInsets = { WindowInsets.safeDrawing }
    ) {
        ToastDialogHost()
        TaskDetail(model, initial, showHeader = false, inSheet = true) {
            scope.launch {
                state.hide()
                if (!state.isVisible) close()
            }
        }
    }
}

@Composable
internal fun TaskDetail(model: AppModel, initial: Task, showHeader: Boolean, activityId: String? = null,
                        inSheet: Boolean = false, close: () -> Unit) {
    val live = model.workspace.tasks.find { it.id == initial.id && (it.version ?: 0) >= (initial.version ?: 0) }
    if (showHeader) BackHandler { close() }
    var wasLive by remember(initial) { mutableStateOf(live != null) }
    LaunchedEffect(initial, live) {
        if (wasLive && live == null || !initial.active && live != null ||
            activityId != null && (live ?: initial).handoffActivity(activityId) == null) close()
        if (live != null) wasLive = true
    }
    val frame = if (inSheet) Modifier.fillMaxWidth() else Modifier.fillMaxSize().navigationBarsPadding()
    Column(frame.testTag("task-detail")) {
        TaskCard(model, live ?: initial, if (inSheet) linear.floating else linear.canvas,
            model::openSourceConversation, activityId = activityId, close = close, inSheet = inSheet)
    }
}

@Composable
internal fun ColumnScope.TaskDetailBar(model: AppModel, prefix: String, close: () -> Unit,
    title: @Composable () -> Unit, actions: @Composable RowScope.() -> Unit = {}) {
    val wide = LocalWide.current
    Box(Modifier.widthIn(max = 760.dp).fillMaxWidth().align(Alignment.CenterHorizontally)) {
        LinearTopBar(
            title = title,
            navigationIcon = { if (!wide) LinearIconAction("‹", model.t("返回", "Back"), close) },
            actions = {
                actions()
                if (wide) LinearIconAction("×", model.t("关闭", "Close"),
                    modifier = Modifier.testTag("$prefix-detail-close"), onClick = close)
            }
        )
    }
}

@Composable
internal fun TaskDetailTitle(title: String) {
    Text(title, style = MaterialTheme.typography.titleMedium, fontSize = 18.sp, lineHeight = 26.sp,
        fontWeight = FontWeight.SemiBold, color = linear.ink)
}

@Composable
internal fun TaskListEntry(title: String, modifier: Modifier, open: () -> Unit,
    glyph: @Composable () -> Unit, meta: @Composable RowScope.() -> Unit) {
    Row(modifier.clickable(role = Role.Button, onClick = open).padding(start = 8.dp, top = 12.dp, bottom = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Box(Modifier.padding(top = 3.dp)) { glyph() }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            val titleStyle = if (LocalWide.current) MaterialTheme.typography.titleSmall.copy(fontSize = 14.sp, lineHeight = 23.sp)
                else LinearTokens.body
            Text(title, style = titleStyle, fontWeight = FontWeight.Medium, maxLines = 2, overflow = TextOverflow.Ellipsis)
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(7.dp),
                verticalAlignment = Alignment.CenterVertically, content = meta)
        }
    }
}

@Composable
internal fun TaskTabs(model: AppModel) {
    Row {
        for (page in listOf(Page.Tasks, Page.Schedules)) {
            val current = model.page == page
            Box(Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                .testTag(if (page == Page.Tasks) "tab-tasks" else "tab-schedules")
                .selectable(current, role = Role.Tab) { model.page = page }, contentAlignment = Alignment.CenterStart) {
                Text(if (page == Page.Tasks) pageTitle(model, page) else model.t("定时", "Scheduled"),
                    Modifier.padding(end = 6.dp), fontSize = 17.sp, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    fontWeight = if (current) FontWeight.SemiBold else FontWeight.Normal,
                    color = if (current) linear.ink else linear.secondary)
            }
        }
    }
}

@Composable
internal fun TaskSearch(model: AppModel, prefix: String, query: String, change: (String) -> Unit, hint: String,
    filter: String, active: Boolean, options: @Composable ColumnScope.(dismiss: () -> Unit) -> Unit) {
    var menu by remember { mutableStateOf(false) }
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    LinearInput(query, change, modifier = Modifier.fillMaxWidth().testTag("$prefix-query"), singleLine = true,
        placeholder = {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                PageGlyph(Page.Search, 16.dp, linear.secondary)
                Text(hint, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        },
        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
        keyboardActions = KeyboardActions(onSearch = { keyboard?.hide(); focus.clearFocus() }),
        trailingIcon = {
            Box {
                Row(Modifier.sizeIn(minHeight = 48.dp, minWidth = 48.dp).testTag("$prefix-filter")
                    .semantics { contentDescription = model.t("筛选 · $filter", "Filter · $filter") }
                    .clickable(role = Role.Button) { focus.clearFocus(); menu = true }.padding(horizontal = 8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally)) {
                    if (active) Text(filter, style = MaterialTheme.typography.bodySmall, color = linear.ink)
                    FilterGlyph(linear.secondary)
                }
                LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
                    options { menu = false }
                }
            }
        })
}

@Composable
internal fun AllTasksScreen(model: AppModel, wide: Boolean) {
    var selectedId by rememberSaveable { mutableStateOf<String?>(null) }
    var initial by remember { mutableStateOf<Task?>(null) }
    val close = { selectedId = null; initial = null }
    var creating by remember { mutableStateOf(false) }
    if (creating) NewPlanDialog(model) { creating = false }
    var filter by rememberSaveable { mutableStateOf(TaskFilter.Open) }
    var query by rememberSaveable { mutableStateOf("") }

    val open = model.workspace.tasks
    val openIDs = open.mapTo(HashSet()) { it.id }
    val focus = LocalFocusManager.current
    val closed = filter == TaskFilter.Done || filter == TaskFilter.Canceled
    val status = when {
        closed -> filter.wire
        filter == TaskFilter.Open && open.isEmpty() && query.isBlank() -> "all"
        else -> null
    }
    val revision = model.taskHistoryRevision
    var remote by remember(model.workspaceAccount, status) { mutableStateOf<List<Task>?>(null) }
    var error by remember(status, revision) { mutableStateOf(false) }
    LaunchedEffect(model.workspaceAccount, status, revision, model.foreground, model.toolNetworkAvailable) {
        if (status == null || !model.foreground || !model.toolNetworkAvailable) return@LaunchedEffect
        error = false
        try { remote = recoverMobileRead { model.loadTasks(status) } }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { error = remote == null }
    }
    val rows = (remote ?: open).filter {
        filter.includes(it) && it.matches(query) && (!closed || it.id !in openIDs)
    }
    val selected = initial ?: (remote ?: open).find { it.id == selectedId }
    Split(model, wide, selected != null, close, list = {
        Column(Modifier.fillMaxSize().imePadding().padding(horizontal = 8.dp, vertical = 6.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp)) {
            TaskSearch(model, "tasks", query, { query = it }, model.t("搜索编号或标题", "Search code or title"),
                model.t(filter.zh, filter.en), filter != TaskFilter.Open) { dismiss ->
                TaskFilter.entries.forEach { option ->
                    LinearDropdownItem(model.t(option.zh, option.en), modifier = Modifier.testTag("tasks-filter-${option.wire}"),
                        selected = option == filter,
                        leadingIcon = { if (option != TaskFilter.Open) TaskStatusGlyph(option.wire, 14.dp) },
                        onClick = { filter = option; dismiss() })
                }
            }
            when {
                error -> Text(model.t("无法加载任务", "Couldn't load tasks"), color = linear.muted)
                status != null && remote == null -> LinearProgressBar()
                rows.isEmpty() && status == "all" -> RiverEmpty(model, River.Summit,
                    if (remote.isNullOrEmpty()) model.t("暂无任务", "No tasks yet")
                    else model.t("暂无未完成的任务", "No open tasks"),
                    Modifier.weight(1f).testTag("tasks-empty"))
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
                else -> LazyColumn(Modifier.testTag("all-tasks")) {
                    val groups = if (filter == TaskFilter.Open) TaskFilter.activeGroups else listOf(filter)
                    groups.forEach { group ->
                        val grouped = if (group == TaskFilter.Planned) rows.planQueue() else rows.filter(group::includes)
                        if (rows.size > 1 && grouped.isNotEmpty() && filter == TaskFilter.Open) {
                            item {
                                Row(Modifier.padding(start = 8.dp, top = 10.dp, bottom = 2.dp), horizontalArrangement = Arrangement.spacedBy(7.dp),
                                    verticalAlignment = Alignment.CenterVertically) {
                                    Text(model.t(group.zh, group.en), style = MaterialTheme.typography.labelLarge,
                                        fontSize = 13.sp, fontWeight = FontWeight.SemiBold, color = linear.secondary)
                                    Text(grouped.size.toString(), style = MaterialTheme.typography.labelMedium, color = linear.muted)
                                }
                            }
                        }
                        items(grouped, key = { it.id }) { task ->
                            TaskCard(model, task, if (selected?.id == task.id) linear.workspaceSelection else Color.Transparent,
                                model::openSourceConversation) { focus.clearFocus(); initial = task; selectedId = task.id }
                            if (task.id != grouped.last().id) HorizontalDivider(Modifier.padding(start = 34.dp), color = linear.border)
                        }
                    }
                }
            }
        }
    }, detail = {
        selected?.let { task -> key(task.id) { TaskDetail(model, task, wide, close = close) } }
    }, detailTitle = null, page = Page.Tasks, listTitle = { TaskTabs(model) }, actions = {
        if (wide || selected == null) {
            LinearIconAction("+", model.t("新建任务", "New task"), modifier = Modifier.testTag("new-task")) { creating = true }
        }
    }, emptyDetail = {
        RiverEmpty(model, River.Lookout, if (rows.isEmpty()) model.t("未选择任务", "No task selected")
            else model.t("选择一个任务", "Select a task"))
    })
}
