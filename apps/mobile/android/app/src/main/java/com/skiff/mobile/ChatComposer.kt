@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.skiff.mobile

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

internal data class ConversationBackgroundWork(
    val workers: List<SessionWorker>,
    val collaborations: List<BotCollaboration>
) {
    val size get() = workers.size + collaborations.size
    fun isEmpty() = size == 0
    fun isNotEmpty() = !isEmpty()
}

internal fun Conversation.backgroundWork(workspace: Workspace): ConversationBackgroundWork {
    val authoritative = workspace.workers.associateBy { it.id }
    val rows = workerRows(authoritative).filterTo(mutableMapOf()) { (id, _) ->
        authoritative[id]?.session_id.let { it == null || it == this.id }
    }
    workspace.workers.filter { it.session_id == id }.forEach { worker ->
        rows.putIfAbsent(worker.id, SessionWorker(worker.id, worker.status, worker.log_summary))
    }
    return ConversationBackgroundWork(
        rows.values.filter { it.canCancel }.sortedBy { it.id },
        workspace.collaborations.filter {
            it.origin_session_id == id && it.expect_reply && (it.status == "queued" || it.status == "running")
        }
    )
}

internal fun Conversation.attentionMessages(workspace: Workspace): List<Message> {
    val collaborations = workspace.collaborations.associateBy { it.id }
    val items = workspace.items.associateBy { it.id }
    return messages.filter { message ->
        val card = message.question_card?.collaboration
        when {
            card != null -> (collaborations[card.id] ?: card).let { it.expect_reply && it.status == "waiting_user" }
            message.pendingWorkspaceAction || message.pendingWorkerDecision || pendingConfirmation(message) -> true
            else -> items[message.item_id]?.let { pendingItem(message, it) } == true
        }
    }.distinctBy { it.activityId ?: it.id }
}

@Composable
internal fun ChatComposer(
    model: AppModel, conversation: Conversation, input: String, update: (String) -> Unit,
    drafts: List<AttachmentDraft>, focusCard: (String) -> Unit, send: (Boolean) -> Unit
) {
    val workspace = model.workspace
    val running = remember(conversation, workspace.collaborations, workspace.workers) {
        conversation.backgroundWork(workspace)
    }
    val attention = remember(conversation, workspace.collaborations, workspace.items) {
        conversation.attentionMessages(workspace)
    }
    val memoryHint = model.memorySaveHintFor(conversation.id)
    var showAttention by remember(conversation.id, model.pushNavigationVersion) { mutableStateOf(false) }
    val hasContent = input.isNotBlank() || drafts.any { it.attachment != null || it.deviceFile != null }
    val draft = model.sessionDraft(Selection(conversation.botId, conversation.id))
    val submitting = draft != null && model.outbox.has(conversation.id)
    val preparing = draft?.preparingAttachments == true || model.uploadingFiles(conversation.id)
    val canSend = hasContent && !submitting && !preparing && model.canSendAttachments(conversation.id)
    val target = Selection(conversation.botId, conversation.id)
    val focusRequester = remember(target) { FocusRequester() }
    val editorInteraction = remember(target) { MutableInteractionSource() }
    val editorFocused by editorInteraction.collectIsFocusedAsState()
    val composerBorder by animateColorAsState(
        if (editorFocused) linear.strongBorder else linear.border, tween(150), label = "composer border"
    )
    val keyboard = LocalSoftwareKeyboardController.current
    val request = model.composerFocusRequest?.takeIf { it.target == target }
    LaunchedEffect(target, request?.token) {
        if (request != null) {
            // Wait until the input is attached, especially when opening from the phone list.
            withFrameNanos { }
            if (model.composerFocusRequest == request && model.selection == target) {
                if (!submitting && focusRequester.requestFocus()) keyboard?.show()
                model.consumeComposerFocus(request)
            }
        }
    }

    BoxWithConstraints(
        Modifier.fillMaxWidth().background(linear.canvas).testTag("chat-composer")
            .imePadding().padding(horizontal = if (LocalWide.current) 24.dp else 14.dp, vertical = 8.dp),
        contentAlignment = Alignment.Center
    ) {
        // Use the actual pane after IME and system insets. Long drafts scroll inside the field.
        val inputStyle = MaterialTheme.typography.bodyLarge
        val lineHeight = with(LocalDensity.current) { inputStyle.lineHeight.toDp() }
        val maxDraftLines = ((maxHeight * 0.24f) / lineHeight).toInt().coerceIn(1, 5)
        Column(
            Modifier.widthIn(max = 756.dp).fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            if (attention.isNotEmpty() || memoryHint != null) {
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                    itemVerticalAlignment = Alignment.CenterVertically
                ) {
                    if (attention.isNotEmpty()) {
                        val tint = linear.danger
                        ActivityPill(
                            model.t("${attention.size} 项待处理", "${attention.size} awaiting action"),
                            "attention-bookmark", linear.dangerSurface, tint,
                            onClick = { showAttention = true }
                        ) {
                            Canvas(Modifier.size(13.dp)) {
                                drawArc(tint, -90f, 285f, false, style = Stroke(1.7.dp.toPx(), cap = StrokeCap.Round))
                            }
                        }
                    }
                    if (memoryHint != null) {
                        MemorySaveHintPill(model, memoryHint)
                    }
                }
            }
            if (draft == null) ActivityBar(model, conversation, running)
            Surface(
                Modifier.fillMaxWidth().testTag("composer-frame").shadow(
                    3.dp, LinearTokens.xl, clip = false,
                    ambientColor = linear.composerShadow, spotColor = linear.composerShadow
                ),
                shape = LinearTokens.xl,
                color = linear.composerBg,
                border = BorderStroke(1.dp, composerBorder),
                tonalElevation = 0.dp
            ) {
                Column(Modifier.padding(3.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    model.uploadError(conversation.id)?.let {
                        Text(it, Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 3.dp)
                            .testTag("chat-file-upload-error"), color = linear.danger, style = MaterialTheme.typography.bodySmall)
                    }
                    DraftAttachmentStrip(model, conversation.id, drafts)
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.Bottom,
                        horizontalArrangement = Arrangement.spacedBy(4.dp)
                    ) {
                        AttachmentPicker(model, enabled = !submitting && !preparing && !model.busy)
                        key(target) {
                            BasicTextField(
                                value = input, onValueChange = update,
                                modifier = Modifier.weight(1f).heightIn(min = 48.dp)
                                    .focusRequester(focusRequester).testTag("composer-input").semantics(mergeDescendants = true) {},
                                interactionSource = editorInteraction,
                                maxLines = maxDraftLines,
                                textStyle = inputStyle.copy(color = linear.ink),
                                cursorBrush = SolidColor(linear.ink),
                                decorationBox = { field ->
                                    Box(Modifier.fillMaxWidth().padding(vertical = 9.dp, horizontal = 2.dp), contentAlignment = Alignment.CenterStart) {
                                        if (input.isBlank()) {
                                            Text(
                                                model.t("输入消息", "Message"),
                                                color = linear.secondary,
                                                style = inputStyle
                                            )
                                        }
                                        field()
                                    }
                                }
                            )
                        }
                        IconButton(
                            onClick = { send(false) },
                            enabled = canSend,
                            modifier = Modifier.size(48.dp).testTag("composer-send")
                                .semantics { contentDescription = model.t("发送", "Send") }
                        ) {
                            val tint = if (canSend) Color.White else linear.composerSendDisabledFg
                            Box(
                                Modifier.size(30.dp)
                                    .shadow(
                                        if (canSend) 3.dp else 0.dp, CircleShape, clip = false,
                                        ambientColor = linear.composerSendShadow, spotColor = linear.composerSendShadow
                                    )
                                    .clip(CircleShape)
                                    .background(
                                        if (canSend) linear.composerSendBg
                                        else linear.composerSendDisabledBg
                                    )
                                    // Draw in the circle's own layer so a theme
                                    // switch cannot leave the child glyph undrawn.
                                    .drawBehind {
                                        val iconSize = 20.dp.toPx()
                                        val x = size.width / 2
                                        val top = size.height / 2 - iconSize * 0.28f
                                        val bottom = size.height / 2 + iconSize * 0.28f
                                        val stroke = 1.65.dp.toPx()
                                        drawLine(tint, Offset(x, bottom), Offset(x, top), stroke, StrokeCap.Round)
                                        drawLine(tint, Offset(x, top), Offset(x - iconSize * 0.26f, size.height / 2), stroke, StrokeCap.Round)
                                        drawLine(tint, Offset(x, top), Offset(x + iconSize * 0.26f, size.height / 2), stroke, StrokeCap.Round)
                                    }
                                    .testTag("composer-send-circle")
                            )
                        }
                    }
                }
            }
        }
    }

    if (showAttention && attention.isNotEmpty()) {
        ModalBottomSheet(
            onDismissRequest = { showAttention = false },
            containerColor = linear.floating,
            tonalElevation = 0.dp,
            dragHandle = { androidx.compose.material3.BottomSheetDefaults.DragHandle() }
        ) {
            ToastDialogHost()
            LinearSheetTopBar(model, model.t("待处理项", "Needs your attention"), "attention-top-bar") { showAttention = false }
            Column(
                Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp)
            ) {
                LazyColumn(
                    Modifier.fillMaxWidth().heightIn(max = 400.dp).testTag("attention-sheet"),
                    contentPadding = PaddingValues(bottom = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp)
                ) {
                    items(attention, key = { it.id }) { message ->
                        val c = message.question_card?.collaboration
                        val title = when {
                            c != null -> c.title
                            message.question_card?.kind == "workspace-action" && message.question_card.workspace_action != null ->
                                workspaceActionHeading(model, message.question_card, message.question_card.workspace_action)
                            else -> message.question_card?.worker_decision?.title
                                ?: message.question_card?.title?.takeIf { it.isNotBlank() }
                                ?: model.workspace.items.firstOrNull { it.id == message.item_id }?.title
                                ?: message.execution_route?.message ?: message.text
                        }
                        Surface(
                            onClick = {
                                showAttention = false
                                if (c != null) model.openChat(c.to_bot_id, c.target_session_id) else focusCard(message.id)
                            },
                            modifier = Modifier.fillMaxWidth().testTag("attention-${message.id}"),
                            shape = LinearTokens.md, color = linear.panel, border = linearBorder, tonalElevation = 0.dp
                        ) {
                            Row(
                                Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp)
                            ) {
                                Box(Modifier.size(7.dp).clip(CircleShape).background(linear.danger))
                                Text(title, Modifier.weight(1f), maxLines = 2, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium)
                                LinearChevronRight(color = linear.secondary, size = 14.dp)
                            }
                        }
                    }
                }
            }
        }
    }
    LaunchedEffect(attention.isEmpty()) { if (attention.isEmpty()) showAttention = false }

}

@Composable
private fun ActivityPill(
    label: String, tag: String, surface: Color, ink: Color,
    onClick: () -> Unit, icon: @Composable () -> Unit
) {
    Surface(
        shape = CircleShape,
        color = surface,
        shadowElevation = 0.dp,
        tonalElevation = 0.dp
    ) {
        Row(
            Modifier.testTag(tag).clickable(onClick = onClick)
                .heightIn(min = 48.dp).padding(horizontal = 11.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp)
        ) {
            icon()
            Text(label, color = ink, style = MaterialTheme.typography.labelMedium, maxLines = 1)
        }
    }
}

@Composable
private fun ActivityBar(model: AppModel, chat: Conversation, work: ConversationBackgroundWork) {
    val live = model.liveChatStreams.entries[chat.id]?.takeUnless { it.ended }?.stream
    val turn = live?.turnId ?: chat.activeTurnId?.takeIf { it.isNotBlank() }
    val count = work.size + if (turn == null) 0 else 1
    if (count == 0) return
    var expanded by remember(chat.id, count > 1, model.pushNavigationVersion) { mutableStateOf(false) }
    val items = buildList {
        if (turn != null) {
            val name = model.workspace.bots.find { it.id == chat.botId }?.let(model::memberName) ?: model.t("派派", "Pai")
            val label = if (live?.text.isNullOrEmpty()) model.t("正在思考…", " is thinking…") else model.t("正在回复…", " is replying…")
            add(ActivityControl(turn, model.t("回复", "Reply"), name + label, pending = "stop:$turn" in model.chatControlsInFlight) {
                model.stopChat(chat.id, turn)
            })
        }
        work.workers.forEach { worker ->
            val record = model.workspace.workers.find { it.id == worker.id }
            val device = model.workspace.nodes.find { it.node_id == record?.node_id }?.let(model::nodeDisplayName) ?: model.t("设备", "Device")
            val task = model.workspace.activeTaskRows.find { it.id == worker.task_id || it.activities.any { a -> a.id == worker.id } }
            val title = task?.title ?: record?.task ?: worker.summary.ifBlank { model.t("设备任务", "Device task") }
            add(ActivityControl(worker.id, model.t("设备", "Device"), "$device · $title", pending = worker.id in model.cancelingWorkers, open = {
                if (task != null) model.taskDetail = task
                else model.openActivity(ProjectActivity(worker.id, "device_run", worker.status, bot_id = chat.botId, session_id = chat.id))
            }) { model.cancelWorker(worker.id) })
        }
        work.collaborations.forEach { order ->
            val name = model.workspace.bots.find { it.id == order.to_bot_id }?.let(model::memberName) ?: model.t("派派", "Pai")
            val label = name + model.t("协作中 · ", " collaborating · ") + order.title
            add(ActivityControl(order.id, model.t("协作", "Collaboration"), label, collaboration = true, open = {
                if (chat.messages.any { it.question_card?.collaboration?.id == order.id })
                    model.openActivity(ProjectActivity(order.id, "collaboration", order.status, bot_id = chat.botId, session_id = chat.id))
                else model.openChat(order.to_bot_id, order.target_session_id)
            }) { model.cancelCollaboration(order.id) })
        }
    }
    val all = ActivityControl(chat.id, "", model.t("$count 项活动进行中", "$count activities") + "  ▴",
        pending = "all:${chat.id}" in model.chatControlsInFlight, open = { expanded = true }) { model.stopAll(chat.id) }
    Row(Modifier.fillMaxWidth().testTag("session-runtime"), verticalAlignment = Alignment.CenterVertically) {
        SidebarStatusGlyph(model, SessionRingState.Running, Modifier.size(14.dp))
        ControlRow(model, items.singleOrNull() ?: all, false)
    }
    if (expanded) ModalBottomSheet(onDismissRequest = { expanded = false },
        containerColor = linear.floating, tonalElevation = 0.dp) {
        LazyColumn(Modifier.fillMaxWidth().padding(horizontal = 16.dp), contentPadding = PaddingValues(bottom = 16.dp)) {
            items(items, key = { it.kind + it.id }) { item ->
                Row(verticalAlignment = Alignment.CenterVertically) {
                    ControlRow(model, item, true) { expanded = false }
                }
            }
        }
    }
}

private data class ActivityControl(
    val id: String, val kind: String, val title: String, val collaboration: Boolean = false,
    val pending: Boolean = false, val open: (() -> Unit)? = null, val stop: () -> Unit
)

@Composable
private fun RowScope.ControlRow(model: AppModel, item: ActivityControl, detail: Boolean, dismiss: () -> Unit = {}) {
    val all = item.kind.isEmpty()
    if (detail) Text(item.kind, Modifier.background(linear.navigation, LinearTokens.sm).padding(6.dp, 3.dp),
        style = MaterialTheme.typography.labelSmall, color = linear.secondary)
    Box(Modifier.weight(1f).heightIn(min = 48.dp).then(if (item.open != null)
        Modifier.testTag("running-bookmark").clickable { dismiss(); item.open.invoke() } else Modifier).padding(horizontal = 6.dp),
        contentAlignment = Alignment.CenterStart) {
        Text(item.title, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium, color = linear.secondary)
    }
    TextButton(onClick = item.stop, enabled = !item.pending,
        modifier = Modifier.heightIn(min = 48.dp).testTag(if (all) "stop-all" else "stop-${item.id}"),
        contentPadding = PaddingValues(horizontal = 6.dp), colors = ButtonDefaults.textButtonColors(contentColor = linear.ink)) {
        Box(Modifier.size(9.dp).background(linear.ink, RoundedCornerShape(2.dp)))
        Spacer(Modifier.width(5.dp))
        Text(when {
            all -> model.t("全部停止", "Stop all")
            item.collaboration -> model.t("发送终止", "Send stop")
            else -> model.t("停止", "Stop")
        }, style = MaterialTheme.typography.labelMedium)
    }
}

@Composable
private fun MemorySaveHintPill(model: AppModel, hint: MemorySaveHint) {
    val english = model.display.english()
    AnimatedContent(
        targetState = hint,
        transitionSpec = { fadeIn(tween(150)) togetherWith fadeOut(tween(120)) },
        contentKey = { it.phase },
        label = "Memory save hint"
    ) { current ->
        val saved = current.phase == MemorySavePhase.Saved
        val surface = if (saved) linear.successSurface else linear.panel
        val ink = if (saved) linear.muted else linear.secondary
        val iconColor = if (saved) linear.success else linear.secondary
        val trackColor = linear.secondary.copy(alpha = if (linear.dark) 0.24f else 0.20f)
        val rotation = if (current.phase == MemorySavePhase.Saving) {
            val transition = rememberInfiniteTransition(label = "memory save ring")
            transition.animateFloat(
                initialValue = 0f,
                targetValue = 360f,
                animationSpec = infiniteRepeatable(tween(1100, easing = LinearEasing)),
                label = "memory save rotation"
            )
        } else null

        Surface(
            shape = CircleShape,
            color = surface,
            shadowElevation = 0.dp,
            tonalElevation = 0.dp,
            modifier = Modifier
                .testTag("memory-save-hint")
                .semantics(mergeDescendants = true) {
                    contentDescription = current.accessibilityLabel(english)
                    liveRegion = LiveRegionMode.Polite
                }
        ) {
            Row(
                Modifier
                    .testTag("memory-save-hint-${current.phase.name.lowercase()}")
                    .heightIn(min = 28.dp)
                    .padding(horizontal = 10.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp)
            ) {
                Canvas(Modifier.size(12.dp)) {
                    if (saved) {
                        val s = size.minDimension / 12f
                        val check = Path().apply {
                            moveTo(2.4f * s, 6.3f * s)
                            lineTo(5.0f * s, 8.9f * s)
                            lineTo(9.8f * s, 3.5f * s)
                        }
                        drawPath(
                            check,
                            color = iconColor,
                            style = Stroke(width = 1.55.dp.toPx(), cap = StrokeCap.Round, join = StrokeJoin.Round)
                        )
                    } else if (rotation == null) {
                        val s = size.minDimension / 12f
                        drawCircle(iconColor, radius = 5.2f * s, style = Stroke(1.2f * s))
                        drawCircle(iconColor, 0.8f * s, Offset(6 * s, 3.7f * s))
                        drawLine(iconColor, Offset(6 * s, 6 * s), Offset(6 * s, 8.4f * s), 1.3f * s, StrokeCap.Round)
                    } else {
                        val stroke = 1.45.dp.toPx()
                        val inset = stroke / 2f
                        val diameter = size.minDimension - stroke
                        drawCircle(trackColor, radius = diameter / 2f, style = Stroke(stroke))
                        drawArc(
                            color = iconColor,
                            startAngle = -90f + rotation.value,
                            sweepAngle = 235f,
                            useCenter = false,
                            topLeft = Offset(inset, inset),
                            size = Size(diameter, diameter),
                            style = Stroke(width = stroke, cap = StrokeCap.Round)
                        )
                    }
                }
                Text(
                    current.label(english),
                    color = ink,
                    style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.Medium)
                )
            }
        }
    }
}
