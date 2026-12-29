package com.paico.mobile

import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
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

private enum class ScheduleFilter(val zh: String, val en: String) {
    All("全部", "All"), Active("已启用", "Enabled"), Paused("已暂停", "Paused"), Completed("已完成", "Completed")
}

private val ScheduledTask.availability get() = when {
    completed -> ScheduleFilter.Completed
    enabled -> ScheduleFilter.Active
    else -> ScheduleFilter.Paused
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
    var query by rememberSaveable { mutableStateOf("") }
    var filter by rememberSaveable { mutableStateOf(ScheduleFilter.All) }
    var selectedId by rememberSaveable { mutableStateOf<String?>(null) }
    val selected = snapshot.schedules.find { it.id == selectedId }
    val close = { selectedId = null }
    val focus = LocalFocusManager.current
    val rows = snapshot.schedules.filter {
        (filter == ScheduleFilter.All || it.availability == filter) && it.content.contains(query.trim(), ignoreCase = true)
    }
    val title = pageTitle(model, Page.Schedules)
    Split(model, wide, selected != null, close, list = {
        Column(Modifier.fillMaxSize().imePadding().padding(horizontal = 8.dp, vertical = 6.dp).testTag("schedule-screen"),
            verticalArrangement = Arrangement.spacedBy(6.dp)) {
            TaskSearch(model, "schedule", query, { query = it }, model.t("搜索定时任务", "Search schedules"),
                model.t(filter.zh, filter.en), filter != ScheduleFilter.All) { dismiss ->
                ScheduleFilter.entries.forEach { option ->
                    LinearDropdownItem(model.t(option.zh, option.en), selected = filter == option,
                        modifier = Modifier.testTag("schedule-filter-${option.name.lowercase()}"),
                        onClick = { filter = option; dismiss() })
                }
            }
            when {
                snapshot.schedules.isEmpty() -> EmptyState(scheduleEmptyText(model.display.english()),
                    Modifier.weight(1f).testTag("schedule-empty"))
                rows.isEmpty() -> RiverEmpty(model, River.Drift, model.t("没有符合条件的任务", "No matching tasks"), Modifier.weight(1f)) {
                    LinearSecondaryButton({ query = ""; filter = ScheduleFilter.All; focus.clearFocus() }, Modifier.heightIn(min = 48.dp)) {
                        Text(model.t("清除搜索和筛选", "Clear search and filters"))
                    }
                }
                else -> LazyColumn(Modifier.testTag("schedule-list")) {
                    items(rows, key = { it.id }) { task ->
                        val state = task.availability
                        val english = model.display.english()
                        val timing = task.frequencyText(english, compact = true)
                        val next = if (task.schedule_kind == "interval") scheduleTime(task.next_run_at, task.timezone, english, compact = true) else null
                        Surface(shape = LinearTokens.md, color = if (task == selected) linear.workspaceSelection else Color.Transparent) {
                            TaskListEntry(task.content, Modifier.fillMaxWidth().testTag("schedule-row-${task.id}"),
                                open = { focus.clearFocus(); selectedId = task.id },
                                glyph = { PageGlyph(Page.Schedules, 16.dp, linear.secondary) }) {
                                Text(if (next == null) timing else "$timing · $next", Modifier.weight(1f), maxLines = 2,
                                    overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                                if (task.running) CircularProgressIndicator(Modifier.size(12.dp), color = linear.running, strokeWidth = 2.dp)
                                Text(model.t(state.zh, state.en), Modifier.padding(end = 8.dp),
                                    style = MaterialTheme.typography.bodySmall, color = if (task.active) linear.success else linear.secondary)
                            }
                        }
                        if (task.id != rows.last().id) HorizontalDivider(Modifier.padding(start = 34.dp), color = linear.border)
                    }
                }
            }
        }
    }, detail = {
        selected?.let { task ->
            key(task.id) {
                Column(Modifier.fillMaxSize().testTag("schedule-detail")) {
                    if (wide) TaskDetailBar(model, "schedule", close, { Text(title, style = MaterialTheme.typography.titleSmall) })
                    ScheduleDetail(model, task) { pendingDeleteId = task.id }
                }
            }
        }
    }, page = Page.Schedules, detailTitle = title, listTitle = { TaskTabs(model) }, actions = {
        if (wide || selected == null) Text(
            "${snapshot.activeCount} / ${snapshot.limits.max_active}",
            modifier = Modifier.padding(end = 10.dp).testTag("schedule-active-count").semantics {
                contentDescription = model.t("活跃任务", "Active tasks")
            },
            style = MaterialTheme.typography.bodySmall.copy(fontFeatureSettings = "tnum"),
            color = linear.secondary
        )
    }, emptyDetail = {
        RiverEmpty(model, River.Lookout, if (rows.isEmpty()) model.t("未选择任务", "No task selected")
            else model.t("选择一个任务", "Select a task"))
    })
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
private fun ColumnScope.ScheduleDetail(model: AppModel, task: ScheduledTask, requestDelete: () -> Unit) {
    val english = model.display.english()
    Column(
        Modifier.widthIn(max = 760.dp).fillMaxWidth().align(Alignment.CenterHorizontally)
            .verticalScroll(rememberScrollState()).padding(horizontal = 20.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        TaskDetailTitle(task.content)
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            ScheduleStatusLabel(model, task)
            Spacer(Modifier.weight(1f))
            if (task.canToggle) {
                LinearSwitch(
                    checked = task.enabled,
                    onCheckedChange = { model.toggleSchedule(task.id, it) },
                    enabled = !model.busy,
                    modifier = Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp).testTag("schedule-switch-${task.id}").semantics {
                        contentDescription = model.t("启用定时任务", "Enable schedule")
                    }
                )
            }
        }
        Text(
            model.t("定时 · ", "Schedule · ") + task.frequencyText(english) +
                if (task.schedule_kind in setOf("cron", "once")) " · ${task.timezone}" else "",
            style = MaterialTheme.typography.bodyMedium, color = linear.ink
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
                modifier = Modifier.heightIn(min = 48.dp).testTag("schedule-failure-"+task.id),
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
                modifier = Modifier.heightIn(min = 48.dp).testTag("schedule-run-${task.id}"), contentPadding = padding
            ) { Text(model.t("立即执行一次", "Run once"), style = MaterialTheme.typography.labelMedium) }
            if (!task.session_id.isNullOrBlank()) {
                LinearTextButton(
                    onClick = { model.openScheduleConversation(task) }, enabled = !model.busy,
                    modifier = Modifier.heightIn(min = 48.dp).testTag("schedule-chat-${task.id}"), contentPadding = padding
                ) { Text(model.t("查看会话", "View chat"), style = MaterialTheme.typography.labelMedium) }
            }
            LinearTextButton(
                onClick = requestDelete, enabled = !model.busy,
                modifier = Modifier.heightIn(min = 48.dp).testTag("schedule-delete-${task.id}"), contentPadding = padding,
                colors = ButtonDefaults.textButtonColors(contentColor = linear.danger, disabledContentColor = linear.weak)
            ) { Text(model.t("删除", "Delete"), style = MaterialTheme.typography.labelMedium) }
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
    LinearTextButton(onClick = { open = !open }, modifier = Modifier.heightIn(min = 48.dp)) { Text(model.t("运行记录", "Run history")) }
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
        LinearTextButton(onClick = { expanded = !expanded }, modifier = Modifier.heightIn(min = 48.dp)) { Text("$day · ${cards.size}") }
        if (expanded) cards.forEach { card -> HandoffRow(model, card, task.session_id.orEmpty()) }
    }
    if (more && rows.isNotEmpty()) LinearTextButton(onClick = { cursor = rows.last().created_seq }, modifier = Modifier.heightIn(min = 48.dp)) {
        Text(model.t("更早", "Earlier"))
    }
}
