package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp

internal fun scheduleFailure(raw: String, english: Boolean): String {
    val lower = raw.lowercase()
    if (("模型" in lower || "model" in lower) && ("不可用" in lower || "unavailable" in lower)) {
        return if (english) "Model service unavailable. Try again later." else "模型服务暂时不可用，请稍后重试。"
    }
    if ("超时" in lower || "timeout" in lower || "timed out" in lower) {
        return if (english) "The run timed out. Try again later." else "执行超时，请稍后重试。"
    }
    val reason = raw.split(" / ").map { it.trim() }.firstOrNull { part ->
        part.length in 1..90 && part.none { it in "{}_/\n\r" } && part.any { it in '一'..'鿿' } != english
    }
    if (reason != null) return reason + if (english) " · Try again later." else " · 请稍后重试。"
    return if (english) "Run failed. Check the task settings and retry." else "执行失败，请检查任务设置后重试。"
}

@Composable
internal fun ScheduleScreen(model: AppModel, wide: Boolean) {
    val snapshot = model.workspace.scheduleSnapshot
    var pendingDeleteId by rememberSaveable { mutableStateOf<String?>(null) }
    val pendingDelete = snapshot.schedules.firstOrNull { it.id == pendingDeleteId }
    fun resolveDeletion(confirmed: Boolean) {
        val id = confirmedScheduleDeletion(pendingDeleteId, confirmed, model.workspace.schedules)
        pendingDeleteId = null
        id?.let(model::deleteSchedule)
    }
    LaunchedEffect(pendingDeleteId, pendingDelete) {
        if (pendingDeleteId != null && pendingDelete == null) pendingDeleteId = null
    }
    ReportDetailVisibility(!wide)
    Column(Modifier.fillMaxSize().background(linear.canvas).testTag("schedule-screen")) {
        PageTopBar(
            model, pageTitle(model, Page.Schedules), back = { model.page = Page.Tasks },
            bell = false,
            actions = {
                Text(
                    "${snapshot.activeCount} / ${snapshot.limits.max_active}",
                    modifier = Modifier.padding(end = 10.dp).testTag("schedule-active-count").semantics {
                        contentDescription = model.t("活跃任务", "Active tasks")
                    },
                    style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
                    color = linear.secondary
                )
            }
        )
        if (snapshot.schedules.isEmpty()) {
            EmptyState(scheduleEmptyText(model.display.english()), Modifier.weight(1f).testTag("schedule-empty"))
        } else {
            Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
                LazyColumn(
                    Modifier.widthIn(max = 920.dp).fillMaxWidth().testTag("schedule-list"),
                    contentPadding = PaddingValues(horizontal = if (wide) 24.dp else 14.dp, vertical = if (wide) 20.dp else 14.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp)
                ) {
                    items(snapshot.schedules, key = { it.id }) { task ->
                        ScheduleCard(model, task, wide) { pendingDeleteId = task.id }
                    }
                }
            }
        }
    }
    if (pendingDelete != null) {
        LinearDialog(
            onDismissRequest = { resolveDeletion(false) },
            modifier = Modifier.testTag("schedule-delete-dialog"),
            title = { Text(model.t("删除定时任务？", "Delete scheduled task?")) },
            text = { Text(model.t("删除后将不再自动执行此任务。", "This task will no longer run automatically.")) },
            confirmButton = {
                LinearDangerButton(
                    onClick = { resolveDeletion(true) }, enabled = !model.busy,
                    modifier = Modifier.testTag("schedule-delete-confirm")
                ) { Text(model.t("删除", "Delete")) }
            },
            dismissButton = {
                LinearTextButton(
                    onClick = { resolveDeletion(false) },
                    modifier = Modifier.testTag("schedule-delete-cancel")
                ) { Text(model.t("取消", "Cancel")) }
            }
        )
    }
}

@Composable
private fun ScheduleCard(model: AppModel, task: ScheduledTask, wide: Boolean, requestDelete: () -> Unit) {
    val english = model.display.english()
    Surface(
        shape = LinearTokens.lg, border = linearBorder, color = linear.panel, tonalElevation = 0.dp,
        modifier = Modifier.fillMaxWidth().testTag("schedule-card-${task.id}")
    ) {
        Column(
            Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 14.dp, bottom = 8.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                Text(task.content, Modifier.weight(1f), style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold), color = linear.ink)
                if (wide) ScheduleStatusLabel(model, task)
                if (task.canToggle) {
                    LinearSwitch(
                        checked = task.enabled,
                        onCheckedChange = { model.toggleSchedule(task.id, it) },
                        enabled = !model.busy,
                        modifier = Modifier.testTag("schedule-switch-${task.id}").semantics {
                            contentDescription = model.t("启用定时任务", "Enable schedule")
                        }
                    )
                }
            }
            if (!wide) ScheduleStatusLabel(model, task)
            Text(
                task.frequencyText(english) + if (task.schedule_kind in setOf("cron", "once")) " · ${task.timezone}" else "",
                style = MaterialTheme.typography.bodySmall, color = linear.ink
            )
            val nextRun = scheduleTime(task.next_run_at, task.timezone, english)
            Text(
                if (nextRun != null) model.t("下次执行 · $nextRun", "Next run · $nextRun") + if (task.schedule_kind == "interval") " · ${task.timezone}" else ""
                else model.t("下次执行 · —", "Next run · —"),
                style = MaterialTheme.typography.labelSmall, color = linear.secondary
            )
            FlowRow(horizontalArrangement = Arrangement.spacedBy(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(model.t("执行 · ", "Executor · ") + model.memberName(task.executor_bot_id, task.executor_bot_name), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
                Text(model.t("创建 · ", "Creator · ") + model.memberName(task.creator_bot_id.orEmpty(), task.creator_bot_name), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
            }
            if (task.displayStatus != ScheduleStatus.Running && task.last_error.isNotBlank()) {
                var expanded by remember(task.id, task.last_error) { mutableStateOf(false) }
                Text(model.t("最近失败 · ", "Last failure · ") + scheduleFailure(task.last_error, english),
                    color = linear.danger, style = MaterialTheme.typography.labelSmall)
                LinearTextButton(
                    onClick = { expanded = !expanded },
                    modifier = Modifier.heightIn(min = 44.dp).testTag("schedule-failure-"+task.id),
                    contentPadding = PaddingValues(0.dp)
                ) {
                    Text(if (expanded) model.t("收起详情", "Hide details") else model.t("查看详情", "Details"))
                }
                if (expanded) Text(task.last_error, color = linear.secondary, style = MaterialTheme.typography.labelSmall)
            }
            task.task_id?.let { ScheduleHistory(model, task, it) }
            HorizontalDivider(color = linear.border)
            FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.End)) {
                val padding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)
                LinearTextButton(
                    onClick = { model.runSchedule(task.id) }, enabled = !model.busy && task.canRun,
                    modifier = Modifier.testTag("schedule-run-${task.id}"), contentPadding = padding
                ) { Text(model.t("立即执行一次", "Run once"), style = MaterialTheme.typography.labelMedium) }
                if (!task.session_id.isNullOrBlank()) {
                    LinearTextButton(
                        onClick = { model.openScheduleConversation(task) }, enabled = !model.busy,
                        modifier = Modifier.testTag("schedule-chat-${task.id}"), contentPadding = padding
                    ) { Text(model.t("查看会话", "View chat"), style = MaterialTheme.typography.labelMedium) }
                }
                LinearTextButton(
                    onClick = requestDelete, enabled = !model.busy,
                    modifier = Modifier.testTag("schedule-delete-${task.id}"), contentPadding = padding,
                    colors = ButtonDefaults.textButtonColors(contentColor = linear.danger, disabledContentColor = linear.weak)
                ) { Text(model.t("删除", "Delete"), style = MaterialTheme.typography.labelMedium) }
            }
        }
    }
}

@Composable
private fun ScheduleStatusLabel(model: AppModel, task: ScheduledTask) {
    when (task.displayStatus) {
        ScheduleStatus.Running -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            CircularProgressIndicator(Modifier.size(12.dp), color = linear.running, strokeWidth = 2.dp)
            Text(model.t("运行中", "Running"), style = MaterialTheme.typography.labelSmall, color = linear.runningInk)
        }
        ScheduleStatus.Active -> LinearStatus(model.t("已启用", "Enabled"), linear.success, dot = true)
        ScheduleStatus.Paused -> LinearStatus(model.t("已暂停", "Paused"), linear.secondary, dot = true)
        ScheduleStatus.Completed -> LinearStatus(model.t("已完成", "Completed"), linear.secondary, dot = true)
    }
}

@Composable
private fun ScheduleHistory(model: AppModel, task: ScheduledTask, id: String) {
    var open by rememberSaveable(id) { mutableStateOf(false) }
    LinearTextButton(onClick = { open = !open }) { Text(model.t("运行记录", "Run history")) }
    if (!open) return
    var cursor by remember(id, task.updated_at) { mutableLongStateOf(0) }
    var rows by remember(id, task.updated_at) { mutableStateOf(emptyList<HandoffCard>()) }
    var more by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf(false) }
    LaunchedEffect(id, task.updated_at, cursor) {
        try {
            val page = model.loadCards(id, cursor)
            rows = rows + page
            more = page.size == 50
            error = false
        } catch (e: kotlin.coroutines.cancellation.CancellationException) { throw e }
          catch (_: Exception) { error = true }
    }
    if (error) Text(model.t("读取失败", "Failed to load"))
    rows.groupBy { it.created_at.take(10) }.forEach { (day, cards) ->
        var expanded by remember(day) { mutableStateOf(false) }
        LinearTextButton(onClick = { expanded = !expanded }) { Text("$day · ${cards.size}") }
        if (expanded) cards.forEach { card -> HandoffRow(model, card, task.session_id.orEmpty()) }
    }
    if (more && rows.isNotEmpty()) LinearTextButton(onClick = { cursor = rows.last().created_seq }) {
        Text(model.t("更早", "Earlier"))
    }
}
