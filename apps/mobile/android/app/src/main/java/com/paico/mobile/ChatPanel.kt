@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.*
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalWindowInfo
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.Instant
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay

internal enum class ChatSection { Sessions, Running, Tasks }
internal val ConversationBackgroundWork.opening get() = if (isEmpty()) ChatSection.Sessions else ChatSection.Running

internal fun chatTasks(id: String?, live: List<Task>, history: List<Task>): List<Task> {
    if (id.isNullOrBlank()) return emptyList()
    val known = live.mapTo(hashSetOf()) { it.id }
    return live.filter { it.session_id == id } + history.filter { it.session_id == id && !it.active && known.add(it.id) }
}

internal fun DeviceWork.remaining(latest: ConversationBackgroundWork): List<String> {
    val current = latest.devices.find { it.id == id } ?: return emptyList()
    return activities.filter { it in current.activities }
}

internal fun BotCollaboration.stillRunning(latest: ConversationBackgroundWork) = latest.collaborations.any {
    it.id == id && it.activity_id == activity_id && it.to_bot_id == to_bot_id && it.target_session_id == target_session_id
}

@Composable
internal fun ChatHeader(
    model: AppModel, member: Bot, conversation: Conversation?, wide: Boolean, paused: Boolean,
    translucent: Boolean, gestures: Modifier, inspector: Boolean?, back: (() -> Unit)?, onDetails: () -> Unit, select: (String) -> Unit
) {
    val workspace = model.workspace
    val work = remember(conversation, workspace.workers, workspace.collaborations) {
        conversation?.backgroundWork(workspace) ?: ConversationBackgroundWork(emptyList(), emptyList())
    }
    var section by rememberSaveable(member.id, model.topics, model.pushNavigationVersion) { mutableStateOf<ChatSection?>(null) }
    val busy = work.isNotEmpty()
    val label = if (busy) model.t("查看进行中的活动", "View activity") else model.t("切换会话", "Switch conversation")
    val open = { section = work.opening }
    val source = conversation?.let { sourceLabel(model, it) }
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
        Box(Modifier.fillMaxWidth().height(54.dp).then(gestures).chatControl().testTag("page-top-bar"), contentAlignment = Alignment.Center) {
            if (back != null) Box(Modifier.align(Alignment.CenterStart).padding(start = 4.dp)) {
                if (wide) PanelToggle(model, false, toggle = back)
                else LinearIconAction("‹", model.t("返回列表", "Back to list"), tint = linear.ink, onClick = back)
            }
            PaiHeaderAvatar(model, member, paused || section != null, action = label, open = open)
            Box(Modifier.align(Alignment.CenterEnd).padding(end = 4.dp)) {
                if (inspector != null) PanelToggle(model, inspector, details = true, toggle = onDetails)
                else LinearIconAction("⋯", model.t("详情", "Details"),
                    Modifier.testTag(if (wide) "tablet-member-details" else "phone-member-details"),
                    tint = linear.ink, onClick = onDetails)
            }
        }

        if (source != null) Text(source, Modifier.chatControl().padding(horizontal = 12.dp), maxLines = 1,
            overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelSmall, color = linear.muted)
        if (busy) ActivityPill(model, !paused && section == null, translucent, gestures, open)
    }
    section?.let { current ->
        ChatPanel(model, member.id, conversation, work, wide, current, { section = it },
            close = { section = null }, select = { id -> section = null; select(id) })
    }
}

@Composable
private fun ActivityPill(model: AppModel, active: Boolean, translucent: Boolean, gestures: Modifier, open: () -> Unit) {
    val animate = active && model.foreground && LocalWindowInfo.current.isWindowFocused && portraitMotionEnabled()
    val alpha = if (animate) rememberInfiniteTransition(label = "activity").animateFloat(
        1f, .55f, infiniteRepeatable(tween(1350), RepeatMode.Reverse), label = "activity pulse") else null
    Box(Modifier.sizeIn(minWidth = PillTarget, minHeight = PillTarget).then(gestures)
        .testTag("chat-activity").clickable(role = Role.Button, onClick = open),
        contentAlignment = Alignment.TopCenter) {
        Row(Modifier.chatControl(activity = true).padding(horizontal = 6.dp, vertical = PillMargin)
            .shadow(4.dp, CircleShape)
            .background(if (translucent) linear.floating.copy(alpha = .94f) else linear.floating, CircleShape)
            .heightIn(min = PillBody).padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
            Text(model.t("进行中", "In progress"), maxLines = 1, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.labelMedium, color = linear.ink, fontSize = 13.sp, fontWeight = FontWeight.Medium)
            Spacer(Modifier.size(7.dp).graphicsLayer { this.alpha = alpha?.value ?: 1f }.background(linear.success, CircleShape))
        }
    }
}

@Composable
private fun ChatPanel(
    model: AppModel, bot: String, chat: Conversation?, work: ConversationBackgroundWork, wide: Boolean,
    section: ChatSection, change: (ChatSection) -> Unit, close: () -> Unit, select: (String) -> Unit
) {
    val list = rememberLazyListState()
    val archiveList = rememberLazyListState()
    val revealed = rememberSaveable(bot) { mutableStateOf<String?>(null) }
    var archived by rememberSaveable(bot) { mutableStateOf(false) }
    var restoring by rememberSaveable(bot, archived) { mutableStateOf<String?>(null) }
    val topics = model.topics
    restoring?.let { id ->
        LaunchedEffect(id, id in topics.pending) {
            if (id in topics.pending) return@LaunchedEffect
            if (id !in topics.failures && topics.session(id)?.topicStatus == "active") archived = false
            restoring = null
        }
    }
    var cleanup by remember(model.activeRepository) { mutableStateOf<SessionCleanup?>(null) }
    val closeButton = @Composable {
        LinearIconAction("×", model.t("关闭活动", "Close activity"), Modifier.testTag("chat-panel-close"), onClick = close)
    }
    val content = @Composable {
        Column(Modifier.fillMaxSize().padding(horizontal = 12.dp).testTag("chat-panel")) {
            if (archived || !wide) Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                if (archived) {
                    BackHandler { archived = false }
                    LinearIconAction("‹", model.t("返回会话", "Back to chats"), Modifier.testTag("activity-archive-back")) {
                        archived = false
                    }
                } else Spacer(Modifier.width(48.dp))
                Text(if (archived) model.t("已归档", "Archived") else model.t("活动", "Activity"),
                    Modifier.weight(1f).testTag("chat-panel-title").semantics { heading() },
                    style = MaterialTheme.typography.titleMedium, color = linear.ink, maxLines = 1,
                    overflow = TextOverflow.Ellipsis, textAlign = androidx.compose.ui.text.style.TextAlign.Center)
                closeButton()
            }
            if (!archived) Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Row(Modifier.weight(1f).clip(LinearTokens.md).background(linear.composerControlBg)) {
                    ChatSection.entries.forEach { tab ->
                        val label = when (tab) {
                            ChatSection.Sessions -> model.t("会话", "Chats")
                            ChatSection.Running -> model.t("进行中", "In progress")
                            ChatSection.Tasks -> model.t("任务", "Tasks")
                        }
                        Box(Modifier.weight(1f).heightIn(min = 48.dp).padding(2.dp).clip(LinearTokens.sm)
                            .background(if (tab == section) linear.floating else Color.Transparent)
                            .testTag("chat-panel-$tab").selectable(tab == section, role = Role.Tab) { change(tab) }
                            .heightIn(min = 48.dp).padding(horizontal = 3.dp), contentAlignment = Alignment.Center) {
                            Text(label, style = MaterialTheme.typography.labelLarge,
                                color = if (tab == section) linear.ink else linear.secondary,
                                maxLines = 2, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
                if (wide) closeButton()
            }
            when (section) {
                ChatSection.Sessions -> TopicsPanel(model, bot, if (archived) archiveList else list,
                    select, { cleanup = it }, close, archived, openArchive = { archived = true },
                    changeStatus = { row ->
                        if (archived) restoring = row.id
                        topics.archive(row)
                    }, revealed = revealed)
                ChatSection.Running -> if (chat == null || work.isEmpty())
                    PanelHint(model.t("暂无进行中的活动", "No activity"))
                else key(chat.id) { RunningPanel(model, chat, work, close) }
                ChatSection.Tasks -> ChatTasks(model, chat, close)
            }
        }
    }
    if (wide) RailDialog("chat-panel-dialog", close, maxWidth = 520.dp, shape = MaterialTheme.shapes.extraLarge) {
        Box(Modifier.fillMaxSize().padding(vertical = 12.dp)) { content() }
    } else ModalBottomSheet(
        onDismissRequest = close, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        modifier = Modifier.padding(LocalDialogPane.current ?: PaddingValues()),
        sheetMaxWidth = androidx.compose.ui.unit.Dp.Unspecified, containerColor = linear.floating
    ) {
        ToastDialogHost()
        Box(Modifier.fillMaxWidth().fillMaxHeight(.78f)) { content() }
    }
    cleanup?.let { SessionCleanupDialog(model, it) { cleanup = null } }
}

@Composable
private fun PanelHint(text: String) {
    Text(text, Modifier.fillMaxWidth().padding(20.dp), color = linear.secondary, style = MaterialTheme.typography.bodyMedium,
        textAlign = androidx.compose.ui.text.style.TextAlign.Center)
}

@Composable
private fun ChatTasks(model: AppModel, chat: Conversation?, close: () -> Unit) {
    val id = chat?.id
    val revision = model.taskHistoryRevision
    var history by remember(id, model.activeRepository) { mutableStateOf<List<Task>?>(null) }
    var failed by remember(id, revision) { mutableStateOf(false) }
    var retry by remember { mutableIntStateOf(0) }
    val online = model.preview || model.toolNetworkAvailable
    LaunchedEffect(id, model.activeRepository, revision, model.foreground, online, retry) {
        if (id == null || !model.foreground || !online) return@LaunchedEffect
        failed = false
        try {
            val rows = recoverMobileRead { model.loadTasks("all") }
            if (revision == model.taskHistoryRevision) history = rows.filter { it.session_id == id && !it.active }
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { failed = true }
    }
    val tasks = chatTasks(id, model.workspace.tasks, history.orEmpty())
    LazyColumn(Modifier.fillMaxSize().testTag("chat-tasks")) {
        if (chat != null) item { Text(sessionTitle(model, chat), Modifier.padding(12.dp), maxLines = 1,
            overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium, color = linear.muted) }
        items(tasks, key = { it.id }) { task ->
            TaskCard(model, task, Color.Transparent, { bot, session -> close(); model.openSourceConversation(bot, session) }) {
                close()
                model.taskDetail = task
            }
        }
        item {
            when {
                failed -> LinearTextButton({ retry++ }, Modifier.heightIn(min = 48.dp)) {
                    Text(model.t("无法加载任务，重试", "Couldn't load tasks. Retry"))
                }
                id != null && history == null && !online -> PanelHint(model.t("恢复连接后可查看历史任务", "Reconnect to see past tasks"))
                id != null && history == null -> LinearProgressBar()
                tasks.isEmpty() -> PanelHint(model.t("当前会话还没有任务", "No tasks in this conversation"))
            }
        }
    }
}

private class StopRequest(val label: String, val confirm: (ConversationBackgroundWork) -> Unit)

@Composable
private fun RunningPanel(model: AppModel, chat: Conversation, work: ConversationBackgroundWork, close: () -> Unit) {
    var stopping by remember { mutableStateOf<StopRequest?>(null) }
    var expanded by rememberSaveable { mutableStateOf<String?>(null) }

    @Composable
    fun links(id: String, taskId: String?, activity: String) {
        val task = model.workspace.tasks.firstOrNull { it.id == taskId }
        val message = chat.realMessages.lastOrNull {
            it.task_card?.id == id || it.task_card?.activity_id == activity || it.question_card?.collaboration?.id == id ||
                it.question_card?.worker_decision?.worker_id == id
        }
        FlowRow {
            if (task != null) LinearTextButton({
                close()
                if (task.handoffActivity(activity) != null) model.openChatActivity(task, activity)
                else model.taskDetail = task
            }, Modifier.heightIn(min = 48.dp).testTag("running-task-$id")) { Text(model.t("查看任务", "View task")) }
            if (message != null) LinearTextButton({
                close()
                model.locateMessage(message.id)
            }, Modifier.heightIn(min = 48.dp).testTag("running-message-$id")) { Text(model.t("定位原消息", "Show message")) }
        }
    }
    val count = work.devices.size
    LazyColumn(Modifier.fillMaxSize().testTag("chat-running"), contentPadding = PaddingValues(vertical = 8.dp)) {
        if (work.collaborations.isNotEmpty()) item { SectionHeading(model.t("协作派派", "Pais")) }
        items(work.collaborations, key = { "order:${it.id}" }) { order ->
            val name = model.memberName(order.to_bot_id, model.t("派派", "Pai"))
            val label = model.t("停止与${name}的协作", "Stop collaboration with $name")
            Row(verticalAlignment = Alignment.CenterVertically) {
                WorkButton(name, order.title, "running-collaboration-${order.id}", Modifier.weight(1f)) {
                    expanded = "order:${order.id}".takeUnless { it == expanded }
                }
                StopControl("activity-${order.id}", label, !model.busy) {
                    stopping = StopRequest(label) { latest -> if (order.stillRunning(latest)) model.cancelCollaboration(order.id) }
                }
            }
            if (expanded == "order:${order.id}") {
                if (order.progress_note.isNotBlank()) Text(order.progress_note, Modifier.padding(horizontal = 8.dp),
                    style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                links(order.id, order.task_id, order.activity_id ?: order.id)
                if (order.target_session_id.isNotBlank()) LinearTextButton({
                    close()
                    model.openSourceConversation(order.to_bot_id, order.target_session_id)
                }, Modifier.heightIn(min = 48.dp)) { Text(model.t("查看协作会话", "View collaboration")) }
            }
        }
        if (count > 0) item {
            SectionHeading(model.t("$count 台设备在工作", if (count == 1) "1 device at work" else "$count devices at work"))
        }
        items(work.devices, key = { "device:${it.id}" }) { device ->
            val name = model.nodeDisplayName(device.id) ?: model.t("设备", "Device")
            val label = model.t("停止 $name 执行", "Stop $name execution")
            val single = device.workers.singleOrNull()
            fun title(worker: SessionWorker) = model.workspace.tasks.find { it.id == worker.task_id }?.title?.takeIf { it.isNotBlank() }
                ?: worker.summary.takeIf { it.isNotBlank() } ?: model.workspace.workers.find { it.id == worker.id }?.task.orEmpty()
            Row(verticalAlignment = Alignment.CenterVertically) {
                WorkButton(name, single?.let(::title).orEmpty(), "device-${device.id}", Modifier.weight(1f)) {
                    expanded = "device:${device.id}".takeUnless { it == expanded }
                }
                val start = device.start
                if (start != null) {
                    val elapsed by produceState(0L, start, model.foreground) {
                        while (model.foreground) {
                            value = (Instant.now().epochSecond - start.epochSecond).coerceAtLeast(0)
                            delay(1000)
                        }
                    }
                    Text(android.text.format.DateUtils.formatElapsedTime(elapsed), style = MaterialTheme.typography.labelMedium, color = linear.secondary)
                } else if (device.workers.all { it.status == "queued" }) {
                    Text(model.t("排队中", "Queued"), style = MaterialTheme.typography.labelMedium, color = linear.secondary)
                }
                StopControl("device-${device.id}", label, device.activities.none { it in model.cancelingWorkers }) {
                    stopping = StopRequest(label) { latest -> model.cancelWorkers(chat.id, device.remaining(latest)) }
                }
            }
            if (expanded == "device:${device.id}") for (worker in device.workers) {
                Text(worker.summary.ifBlank { title(worker) }.ifBlank { name }, Modifier.padding(horizontal = 8.dp),
                    style = MaterialTheme.typography.bodyMedium, color = linear.secondary)
                links(worker.id, worker.task_id, worker.id)
            }
        }
    }
    stopping?.let { target ->
        LinearDialog({ stopping = null }, title = { Text(model.t("停止工作？", "Stop work?")) },
            text = { Text(target.label) },
            confirmButton = {
                TextButton({
                    stopping = null
                    if (model.selection == Selection(chat.botId, chat.id))
                        model.topics.session(chat.id)?.let { target.confirm(it.backgroundWork(model.workspace)) }
                }, Modifier.testTag("confirm-activity-stop")) { Text(model.t("停止", "Stop"), color = linear.danger) }
            }, dismissButton = {
                LinearTextButton({ stopping = null }, Modifier.testTag("cancel-activity-stop")) { Text(model.t("取消", "Cancel")) }
            })
    }
}

@Composable
private fun SectionHeading(label: String) {
    Text(label, Modifier.padding(start = 8.dp, top = 12.dp, bottom = 4.dp), style = MaterialTheme.typography.labelMedium, color = linear.muted)
}

@Composable
private fun WorkButton(title: String, subtitle: String, tag: String, modifier: Modifier, open: () -> Unit) {
    Column(modifier.heightIn(min = 48.dp).testTag(tag).clickable(role = Role.Button, onClick = open).padding(8.dp),
        verticalArrangement = Arrangement.Center) {
        Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleSmall, color = linear.ink)
        if (subtitle.isNotBlank()) Text(subtitle.trim().lineSequence().filter { it.isNotBlank() }.joinToString(" "),
            maxLines = if (LocalWide.current) 1 else 2, overflow = TextOverflow.Ellipsis,
            style = MaterialTheme.typography.bodySmall, color = linear.secondary)
    }
}
