@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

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
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.interaction.collectIsHoveredAsState
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.semantics.Role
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
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.input.key.onPreviewKeyEvent
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import android.view.KeyEvent as HardwareKey
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.dropShadow
import androidx.compose.ui.graphics.shadow.Shadow
import androidx.compose.ui.unit.DpOffset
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
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.selected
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
    val rows = workerRows(authoritative)
    return ConversationBackgroundWork(
        rows.values.filter { it.canCancel }.sortedBy { it.id },
        workspace.collaborations.filter {
            it.origin_session_id == id && it.expect_reply && (it.status == "queued" || it.status == "running")
        }
    )
}

internal fun Conversation.attentionMessages(workspace: Workspace): List<Message> {
    val collaborations = workspace.collaborations.associateBy { it.id }
    return messages.filter { message ->
        val card = message.question_card?.collaboration
        when {
            card != null -> (collaborations[card.id] ?: card).let { it.expect_reply && it.status == "waiting_user" }
            else -> message.pendingWorkspaceAction || message.pendingWorkerDecision || pendingConfirmation(message)
        }
    }.distinctBy { it.activityId ?: it.id }
}

private val mentionBoundary = Regex("""\p{P}""")

internal fun mentionQuery(text: String, cursor: Int): String? {
    val at = text.lastIndexOf('@', cursor - 1)
    if (at < 0) return null
    if (at > 0) {
        val prev = text[at - 1]
        if (prev == '@' || (!prev.isWhitespace() && !mentionBoundary.matches(prev.toString()))) return null
    }
    return text.substring(at + 1, cursor).takeUnless { it.any(Char::isWhitespace) }
}

internal fun mentionMatches(bots: List<Bot>, current: String, query: String, english: Boolean) =
    bots.filter { it.displayName(english).contains(query, true) || it.name.contains(query, true) || it.id.contains(query, true) }
        .sortedBy { it.id == current }

@Composable
private fun MentionPanel(model: AppModel, rows: List<Bot>, choose: (Bot) -> Unit, modifier: Modifier) {
    LazyColumn(modifier.fillMaxWidth().activitySurface().clip(RoundedCornerShape(10.dp)).padding(4.dp)) {
        items(rows, key = { it.id }) { member ->
            val name = model.memberName(member)
            Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(RoundedCornerShape(7.dp))
                .background(if (member == rows.first()) linear.selectionBg else Color.Transparent)
                .testTag("mention-" + member.id).clickable { choose(member) }.padding(horizontal = 10.dp),
                horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                Avatar(model, member, size = 20.dp)
                Text(name, color = linear.ink, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium,
                    maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

internal enum class ComposerAction { Idle, Send, Stop }

internal fun composerAction(replying: Boolean, text: String, hasAttachments: Boolean) = when {
    text.isNotBlank() || hasAttachments -> ComposerAction.Send
    replying -> ComposerAction.Stop
    else -> ComposerAction.Idle
}

internal enum class ComposerKey { Send, Queue, Newline }

internal fun composerKey(key: Int, shift: Boolean, ctrl: Boolean, alt: Boolean, meta: Boolean,
    hardware: Boolean, composing: Boolean, canSend: Boolean, replying: Boolean): ComposerKey? {
    if (!hardware || composing) return null
    if (key == HardwareKey.KEYCODE_TAB) return if (replying && canSend && !shift && !ctrl && !alt && !meta) ComposerKey.Queue else null
    if (key != HardwareKey.KEYCODE_ENTER && key != HardwareKey.KEYCODE_NUMPAD_ENTER) return null
    if (shift || meta || (ctrl && alt)) return ComposerKey.Newline
    if (ctrl || alt) return if (replying && canSend) ComposerKey.Queue else ComposerKey.Newline
    return if (canSend) ComposerKey.Send else null
}

@Composable
internal fun ColumnScope.ChatComposer(
    model: AppModel, conversation: Conversation, drafts: List<AttachmentDraft>,
    history: @Composable () -> Unit, onSubmit: () -> Unit
) {
    val target = Selection(conversation.botId, conversation.id)
    val input = model.composerText(target)
    fun send(interrupt: Boolean, queue: Boolean = false) {
        if (!model.canSubmitChat(conversation.botId)) return
        onSubmit()
        model.submitComposerText(target, input, interrupt, queue)
    }
    val workspace = model.workspace
    val running = remember(conversation, workspace.collaborations, workspace.workers) {
        conversation.backgroundWork(workspace)
    }
    val memoryHint = model.memorySaveHintFor(conversation.id)
    val draft = model.sessionDraft(target)
    val sending = model.outbox.sending(conversation.id)
    val submitting = draft != null && model.outbox.has(conversation.id)
    val preparing = draft?.preparingAttachments == true || model.uploadingFiles(conversation.id)
    val turn = remember(conversation.id, conversation.messages, conversation.activeTurnId, model.streamRow(conversation.id), draft == null) {
        if (draft == null) model.liveChatStreams.foregroundTurn(conversation) else null
    }
    val reply = model.replyDraft(conversation.id)
    val replying = turn != null && reply?.question != true
    val action = composerAction(replying, input, drafts.isNotEmpty())
    val canSend = action == ComposerAction.Send && !sending && conversation.closedAt.isEmpty() && conversation.deletingAt.isEmpty() &&
        !submitting && !preparing && model.canSendAttachments(conversation.id) &&
        (model.preview || model.hosts?.sync?.deviceDisplay?.canChat(conversation.botId) == true)
    val focusRequester = remember(target) { FocusRequester() }
    val editorInteraction = remember(target) { MutableInteractionSource() }
    val editorFocused by editorInteraction.collectIsFocusedAsState()
    val composerBorder by animateColorAsState(
        if (editorFocused) linear.strongBorder else linear.border, tween(150), label = "composer border"
    )
    var editor by remember(target) { mutableStateOf(TextFieldValue(input, TextRange(input.length))) }
    val value = if (editor.text == input) editor else TextFieldValue(input, TextRange(input.length))
    var dismissed by remember(target) { mutableStateOf(false) }
    fun change(next: TextFieldValue) {
        if (value.text != next.text || value.selection != next.selection) {
            dismissed = next.text.length < value.text.length && next.text.getOrNull(next.selection.start - 1) == '@'
        }
        editor = next
        if (input != next.text) model.updateComposerText(target, next.text)
    }
    val query = if (editorFocused && !dismissed && value.selection.collapsed)
        mentionQuery(input, value.selection.start) else null
    val candidates = query?.let { mentionMatches(workspace.bots, conversation.botId, it, model.display.english()) }.orEmpty()
    fun choose(member: Bot) {
        val end = value.selection.start
        val start = end - (query ?: return).length - 1
        val replacement = "@" + model.memberName(member) + " "
        change(TextFieldValue(input.replaceRange(start, end, replacement), TextRange(start + replacement.length)))
        focusRequester.requestFocus()
    }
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

    val gutter = if (LocalWide.current) 24.dp else 14.dp
    BoxWithConstraints(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.BottomCenter) {
        history()
        val mentionRows = ((maxHeight - 8.dp) / 48.dp).toInt().coerceIn(1, 5)
        Column(
            Modifier.padding(horizontal = gutter).widthIn(max = 756.dp).fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(8.dp)
        ) {
            if (memoryHint != null) {
                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { MemorySaveHintPill(model, memoryHint) }
            }
            if (draft == null) ActivityBar(model, conversation, running, candidates.isNotEmpty())
            if (candidates.isNotEmpty()) {
                MentionPanel(model, candidates, ::choose, Modifier.heightIn(max = (mentionRows * 48 + 8).dp))
            }
        }
    }
    BoxWithConstraints(
        Modifier.fillMaxWidth().background(linear.canvas).testTag("chat-composer")
            .imePadding().padding(horizontal = gutter, vertical = 8.dp),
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
            Surface(
                Modifier.fillMaxWidth().testTag("composer-frame"),
                shape = RoundedCornerShape(16.dp),
                color = linear.composerBg,
                border = BorderStroke(1.dp, composerBorder),
                tonalElevation = 0.dp
            ) {
                Column(Modifier.padding(3.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    if (reply != null) {
                        val source = reply.source(conversation)
                        Row(Modifier.fillMaxWidth().padding(horizontal = 6.dp).testTag("reply-draft"),
                            verticalAlignment = Alignment.CenterVertically) {
                            QuoteLink(model, MessageQuote(reply.id, source?.role, source?.draftQuoteText), Modifier.weight(1f))
                            IconButton({ model.setReply(conversation.id, null) }, Modifier.size(48.dp).testTag("cancel-reply")
                                .semantics { contentDescription = model.t("取消引用", "Cancel reply") }) {
                                Text("×", color = linear.secondary)
                            }
                        }
                    }
                    model.uploadError(conversation.id)?.let {
                        Text(it, Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 3.dp)
                            .testTag("chat-file-upload-error"), color = linear.danger, style = MaterialTheme.typography.bodySmall)
                    }
                    DraftAttachmentStrip(model, conversation.id, drafts)
                    key(target) {
                        BasicTextField(
                            value = value, onValueChange = ::change,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 32.dp)
                                .onPreviewKeyEvent { event ->
                                    val key = event.nativeKeyEvent
                                    if (key.action != HardwareKey.ACTION_DOWN) return@onPreviewKeyEvent false
                                    if (candidates.isNotEmpty() && key.hasNoModifiers() && value.composition == null &&
                                        key.deviceId >= 0 && key.flags and HardwareKey.FLAG_SOFT_KEYBOARD == 0 &&
                                        key.keyCode in listOf(HardwareKey.KEYCODE_ENTER, HardwareKey.KEYCODE_NUMPAD_ENTER, HardwareKey.KEYCODE_TAB)) {
                                        if (key.repeatCount == 0) choose(candidates.first())
                                        return@onPreviewKeyEvent true
                                    }
                                    val action = composerKey(key.keyCode, key.isShiftPressed, key.isCtrlPressed,
                                        key.isAltPressed, key.isMetaPressed, key.deviceId >= 0 && key.flags and HardwareKey.FLAG_SOFT_KEYBOARD == 0,
                                        value.composition != null, canSend, replying) ?: return@onPreviewKeyEvent false
                                    if (key.repeatCount == 0) when (action) {
                                        ComposerKey.Send -> send(replying)
                                        ComposerKey.Queue -> send(false, queue = true)
                                        ComposerKey.Newline -> {
                                            val pos = value.selection.min
                                            change(TextFieldValue(input.replaceRange(pos, value.selection.max, "\n"), TextRange(pos + 1)))
                                        }
                                    }
                                    true
                                }
                                .focusRequester(focusRequester).testTag("composer-input").semantics(mergeDescendants = true) {},
                            interactionSource = editorInteraction,
                            maxLines = maxDraftLines,
                            textStyle = inputStyle.copy(color = linear.ink),
                            cursorBrush = SolidColor(linear.ink),
                            decorationBox = { field ->
                                Box(Modifier.fillMaxWidth().padding(start = 11.dp, end = 11.dp, top = 9.dp), contentAlignment = Alignment.CenterStart) {
                                    if (input.isBlank()) {
                                        Text(
                                            if (reply != null) model.t("输入回复", "Reply") else model.t("输入消息", "Message"),
                                            color = linear.secondary,
                                            style = inputStyle
                                        )
                                    }
                                    field()
                                }
                            }
                        )
                    }
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.Bottom,
                        horizontalArrangement = Arrangement.spacedBy(4.dp)
                    ) {
                        AttachmentPicker(model, enabled = !submitting && !preparing && !model.busy)
                        Spacer(Modifier.weight(1f))
                        if (replying && action == ComposerAction.Send) TextButton(onClick = { send(false, queue = true) }, enabled = canSend,
                            modifier = Modifier.testTag("composer-queue"), contentPadding = PaddingValues(4.dp)) {
                            Text(model.t("排队", "Queue"), color = linear.secondary, style = MaterialTheme.typography.labelMedium)
                        }
                        if (!sending && turn != null && action == ComposerAction.Stop) {
                            val label = model.t("停止回复", "Stop response")
                            TooltipBox(
                                positionProvider = TooltipDefaults.rememberTooltipPositionProvider(TooltipAnchorPosition.Above),
                                tooltip = { PlainTooltip { Text(label) } }, state = rememberTooltipState()
                            ) {
                                IconButton(
                                    onClick = { model.stopChat(conversation.id, turn) },
                                    enabled = "stop:$turn" !in model.chatControlsInFlight,
                                    modifier = Modifier.size(48.dp).testTag("stop-$turn").semantics { contentDescription = label }
                                ) {
                                    Box(Modifier.size(33.dp).background(linear.composerControlBg, CircleShape), contentAlignment = Alignment.Center) {
                                        Box(Modifier.size(10.dp).background(linear.ink, RoundedCornerShape(2.dp)))
                                    }
                                }
                            }
                        } else IconButton(
                            onClick = { send(replying) },
                            enabled = canSend,
                            modifier = Modifier.size(48.dp).testTag("composer-send")
                                .semantics { contentDescription = model.t("发送", "Send") }
                        ) {
                            val tint = if (canSend) Color.White else linear.composerSendDisabledFg
                            Box(
                                Modifier.size(33.dp)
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

}

@Composable
private fun Modifier.activitySurface(tab: Color? = null): Modifier {
    val dark = linear.dark
    val ink = if (dark) Color.Black else Color(0xFF0F172A)
    val shape = RoundedCornerShape(if (tab == null) 10.dp else 7.dp)
    val shadows = if (tab != null) this
    else dropShadow(shape, Shadow(20.dp, ink.copy(alpha = if (dark) .26f else .06f), (-6).dp, DpOffset(0.dp, 10.dp)))
        .dropShadow(shape, Shadow(12.dp, ink.copy(alpha = if (dark) .36f else .11f), (-3).dp, DpOffset(0.dp, 5.dp)))
        .dropShadow(shape, Shadow(3.dp, ink.copy(alpha = if (dark) .26f else .05f), offset = DpOffset(0.dp, 1.dp)))
    return shadows.background(tab ?: if (dark) Color(0xFF1E2028) else Color.White, shape)
        .border(.5.dp, if (dark) Color.White.copy(alpha = .08f) else ink.copy(alpha = .06f), shape)
}

@Composable
private fun ActivityBar(model: AppModel, chat: Conversation, work: ConversationBackgroundWork, mentioning: Boolean) {
    val reserved = model.localSends(chat).filter { it.failed && it.canvas != null }.map { it.key }
    val queue = remember(chat.messages, reserved) { chat.waitingQueue.filterNot { it.clientMessageId in reserved } }
    val questions = remember(chat.messages) { chat.messages.filter { it.pendingAnswer } }
    if (queue.isEmpty() && work.isEmpty() && questions.isEmpty()) return
    val ids = queue.mapTo(mutableSetOf()) { it.id }
    var previous by remember(chat.id) { mutableStateOf(ids) }
    var active by remember(chat.id) { mutableStateOf(if (queue.isEmpty()) "" else "queue") }
    LaunchedEffect(ids) {
        if (!previous.containsAll(ids)) active = "queue"
        previous = ids
    }
    val phone = !LocalWide.current && LocalConfiguration.current.smallestScreenWidthDp < 600
    var showingWork by rememberSaveable(chat.id, phone, work.isEmpty()) { mutableStateOf(false) }
    val items = buildList {
        work.workers.forEach { worker ->
            val record = model.workspace.workers.find { it.id == worker.id }
            val node = model.workspace.nodes.find { it.node_id == record?.node_id }
            val device = node?.let(model::nodeDisplayName) ?: model.t("设备", "Device")
            val task = model.workspace.tasks.find { it.id == worker.task_id || it.activities.any { a -> a.id == worker.id } }
            val title = task?.title ?: record?.task ?: markdownSummary(worker.summary).ifBlank { model.t("设备任务", "Device task") }
            add(ActivityControl(worker.id, "device", device, title, worker.status, node = node, pending = worker.id in model.cancelingWorkers, open = {
                if (task != null) model.taskDetail = task
                else model.openActivity(TaskActivity(worker.id, "device_run", worker.status, bot_id = chat.botId, session_id = chat.id))
            }) { model.cancelWorker(worker.id) })
        }
        work.collaborations.forEach { order ->
            val peer = model.workspace.bots.find { it.id == order.to_bot_id }
            val name = peer?.let(model::memberName) ?: model.t("派派", "Pai")
            add(ActivityControl(order.id, "collaboration", name, order.title, order.status, peer = peer, open = {
                if (chat.messages.any { it.question_card?.collaboration?.id == order.id })
                    model.openActivity(TaskActivity(order.id, "collaboration", order.status, bot_id = chat.botId, session_id = chat.id))
                else model.openChat(order.to_bot_id, order.target_session_id)
            }) { model.cancelCollaboration(order.id) })
        }
    }
    if (phone && showingWork && items.isNotEmpty()) RunningSheet(model, items) { showingWork = false }
    val rows = if (phone) emptyList() else items.filter { it.kind == active }
    val queued = if (active == "queue") queue else emptyList()
    LaunchedEffect(active, rows.isEmpty(), queued.isEmpty()) {
        if (active.isNotEmpty() && rows.isEmpty() && queued.isEmpty()) active = ""
    }
    val dark = linear.dark
    Column(Modifier.fillMaxWidth().testTag("session-runtime"), verticalArrangement = Arrangement.spacedBy(5.dp)) {
        if (!mentioning && (rows.isNotEmpty() || queued.isNotEmpty())) {
            Column(Modifier.fillMaxWidth().heightIn(max = 192.dp).activitySurface().clip(RoundedCornerShape(10.dp))
                .verticalScroll(rememberScrollState()).padding(start = 12.dp)) {
                val line = if (dark) Color.White.copy(alpha = .075f) else Color(0xFF0F172A).copy(alpha = .07f)
                rows.forEachIndexed { index, item ->
                    if (index > 0) HorizontalDivider(Modifier.padding(end = 12.dp), thickness = .5.dp, color = line)
                    ControlRow(model, item)
                }
                queued.forEachIndexed { index, message ->
                    if (rows.isNotEmpty() || index > 0) HorizontalDivider(Modifier.padding(end = 12.dp), thickness = .5.dp, color = line)
                    val enabled = message.id !in model.chatControlsInFlight
                    Row(Modifier.heightIn(min = 48.dp).testTag("queued-${message.id}"), verticalAlignment = Alignment.CenterVertically) {
                        Text("↳  ", color = linear.secondary)
                        message.source?.label(model.display.english())?.let {
                            Text(it, Modifier.widthIn(max = 94.dp).padding(end = 4.dp), color = linear.secondary,
                                maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelSmall)
                        }
                        Text(message.text.ifBlank { model.t("附件", "Attachment") }, Modifier.weight(1f), maxLines = 1,
                            overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                        if (message.canManageQueue) {
                            TextButton(onClick = { model.interruptQueuedMessage(chat.id, message.id) }, enabled = enabled,
                                modifier = Modifier.testTag("queue-send-now-${message.id}"), contentPadding = PaddingValues(4.dp)) {
                                Text(model.t("引导", "Steer"), color = linear.link)
                            }
                            val cancel = model.t("取消排队", "Cancel queued message")
                            IconButton(onClick = { model.cancelQueuedMessage(chat.id, message.id) }, enabled = enabled,
                                modifier = Modifier.testTag("queue-cancel-${message.id}").semantics { contentDescription = cancel }) {
                                Text("×", color = linear.secondary)
                            }
                        }
                    }
                }
            }
        }
        val idle = if (dark) Color(0xFF1C2029) else Color(0xFFF1F2F6)
        val compact = queue.isNotEmpty() && work.workers.isNotEmpty() &&
            work.collaborations.isNotEmpty() && LocalConfiguration.current.screenWidthDp < 500
        val labelStyle = if (compact) MaterialTheme.typography.labelSmall else MaterialTheme.typography.labelMedium
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(if (compact) 4.dp else 6.dp),
            verticalAlignment = Alignment.CenterVertically) {
            if (questions.isNotEmpty()) {
                var previousQuestion by remember(model.workspace.account?.subject, chat.id) { mutableStateOf<String?>(null) }
                val count = questions.size
                val label = model.t("需要你", "Needs you")
                Row(Modifier.testTag("pending-replies")
                    .clickable(role = Role.Button, onClickLabel = model.t("定位待回复问题", "Find unanswered question")) {
                        val next = questions[(questions.indexOfFirst { it.id == previousQuestion } + 1) % count]
                        previousQuestion = next.id
                        if (!model.hasDraftContent(model.selection)) model.setReply(chat.id, next, focus = false)
                        model.locateMessage(next.id)
                    }.padding(vertical = 10.dp).background(idle, RoundedCornerShape(7.dp))
                    .heightIn(min = 28.dp).padding(horizontal = 9.dp), verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Box(Modifier.size(6.dp).background(linear.unreadDot, CircleShape))
                    Text("$label · $count", color = linear.secondary, style = labelStyle)
                }
            }
            val tabs = buildMap {
                if (queue.isNotEmpty()) put("queue", model.t("排队中", "Queued") + " · " + queue.size)
                if (work.workers.isNotEmpty()) put("device", model.t("设备运行中", "Devices running") + " · " + work.workers.size)
                if (work.collaborations.isNotEmpty()) put("collaboration", model.t("协作中", "Collaborating") + " · " + work.collaborations.size)
            }
            tabs.forEach { (kind, title) ->
                val selected = active == kind
                val tint = when (kind) {
                    "device" -> linear.warning
                    "collaboration" -> linear.link
                    else -> linear.ink
                }
                val color = if (selected) tint else linear.secondary
                val fill = when {
                    !selected -> idle
                    kind == "device" -> if (dark) Color(0xFF2D2214) else Color(0xFFFCF1E3)
                    kind == "collaboration" -> if (dark) Color(0xFF20243D) else Color(0xFFEBEEFE)
                    else -> if (dark) Color(0xFF272C38) else Color(0xFFE2E5EE)
                }
                Row(Modifier.testTag("runtime-$kind").semantics { this.selected = selected }.clickable(role = Role.Button) {
                    if (phone && kind != "queue") showingWork = true
                    else active = if (selected) "" else kind
                }
                    .padding(vertical = 10.dp).activitySurface(fill).heightIn(min = 28.dp).padding(horizontal = if (compact) 4.dp else 8.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(if (compact) 2.dp else 5.dp)) {
                    if (kind != "queue") ActivitySpinner()
                    Text(title, color = color, style = labelStyle)
                    Canvas(Modifier.size(10.dp)) {
                        val y = size.height * if (selected) .65f else .35f
                        val mid = Offset(center.x, size.height - y)
                        for (x in listOf(.18f, .82f)) drawLine(color.copy(alpha = .7f), Offset(size.width * x, y), mid, 1.3.dp.toPx(), StrokeCap.Round)
                    }
                }
            }
        }
    }
}

@Composable
internal fun ActivitySpinner() {
    val color = linear.running
    val rotation = if (android.animation.ValueAnimator.areAnimatorsEnabled()) {
        rememberInfiniteTransition(label = "activity").animateFloat(
            0f, 360f, infiniteRepeatable(tween(850, easing = LinearEasing)), label = "rotation"
        )
    } else null
    Canvas(Modifier.size(12.dp)) {
        val stroke = 1.5.dp.toPx()
        drawArc(color, (rotation?.value ?: 0f) + 40f, 280f, false, Offset(stroke / 2, stroke / 2),
            Size(size.width - stroke, size.height - stroke), style = Stroke(stroke, cap = StrokeCap.Round))
    }
}

private data class ActivityControl(
    val id: String, val kind: String, val name: String, val title: String, val status: String,
    val node: Node? = null, val peer: Bot? = null,
    val pending: Boolean = false, val open: () -> Unit, val stop: () -> Unit
)

@Composable
private fun RunningSheet(model: AppModel, items: List<ActivityControl>, close: () -> Unit) {
    val sheet = rememberModalBottomSheetState(skipPartiallyExpanded = LocalConfiguration.current.screenHeightDp < 480)
    ModalBottomSheet(onDismissRequest = close, sheetState = sheet, containerColor = linear.navigation, tonalElevation = 0.dp) {
        ToastDialogHost()
        Box(Modifier.fillMaxWidth().padding(horizontal = 12.dp), contentAlignment = Alignment.Center) {
            Text(model.t("正在运行", "Running"), Modifier.padding(horizontal = 48.dp).semantics { heading() },
                style = MaterialTheme.typography.titleMedium, color = linear.ink)
            LinearIconAction("×", model.t("关闭", "Close"), Modifier.align(Alignment.CenterEnd).testTag("running-close"), onClick = close)
        }
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp).padding(bottom = 20.dp)) {
            items.groupBy { it.kind }.forEach { (kind, group) ->
                Text(if (kind == "device") model.t("设备执行", "Device execution") else model.t("派派协作", "Pai collaboration"),
                    Modifier.padding(top = 14.dp, bottom = 8.dp).semantics { heading() },
                    style = MaterialTheme.typography.labelMedium, color = linear.muted)
                Column(Modifier.clip(RoundedCornerShape(16.dp)).background(linear.floating).padding(start = 14.dp, end = 4.dp)) {
                    group.forEachIndexed { index, item ->
                        if (index > 0) HorizontalDivider(Modifier.padding(start = 36.dp, end = 10.dp), color = linear.hairline)
                        ControlRow(model, item, close)
                    }
                }
            }
        }
    }
}

@Composable
private fun ControlRow(model: AppModel, item: ActivityControl, close: (() -> Unit)? = null) {
    val device = item.kind == "device"
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        if (close == null) ActivitySpinner()
        Row(Modifier.weight(1f).heightIn(min = if (close == null) 48.dp else 68.dp)
            .testTag(if (device) "running-worker-${item.id}" else "running-collaboration-${item.id}")
            .clickable(role = Role.Button) { close?.invoke(); item.open() },
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
            if (close == null) {
                Text("${item.name} · ${item.title}", maxLines = 1, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            } else {
                if (device) NodeTypeIcon(item.node ?: Node("", "", false, emptyList(), "desktop"), Modifier.size(26.dp))
                else Avatar(model, item.peer, size = 26.dp)
                val status = if (!device && item.status == "running") model.t("协作中", "Collaborating")
                    else taskActivityStatusLabel(model, item.status)
                Column(Modifier.weight(1f).padding(vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(item.title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, color = linear.ink)
                    Text("${item.name} · $status", style = MaterialTheme.typography.bodySmall, color = linear.muted)
                }
                Text("›", color = linear.muted)
            }
        }
        val label = if (device) model.t("停止 ${item.name} 执行", "Stop ${item.name} execution")
            else model.t("停止与${item.name}的协作", "Stop collaboration with ${item.name}")
        StopControl(item.id, label, !item.pending, item.stop)
    }
}

@Composable
private fun StopControl(id: String, label: String, enabled: Boolean, stop: () -> Unit) {
    val interaction = remember { MutableInteractionSource() }
    val pressed by interaction.collectIsPressedAsState()
    val hovered by interaction.collectIsHoveredAsState()
    val tint = when {
        pressed || hovered -> linear.ink
        linear.dark -> Color(0xFF8D94A3)
        else -> Color(0xFF6B7280)
    }
    val fill = if (linear.dark) Color.White.copy(alpha = if (pressed) .18f else .12f)
        else Color(0xFF0F172A).copy(alpha = if (pressed) .14f else .09f)
    TooltipBox(
        positionProvider = TooltipDefaults.rememberTooltipPositionProvider(TooltipAnchorPosition.Above),
        tooltip = { PlainTooltip { Text(label) } },
        state = rememberTooltipState()
    ) {
        Box(Modifier.size(48.dp).testTag("stop-$id").semantics { contentDescription = label }
            .clickable(interaction, indication = null, enabled = enabled, role = Role.Button, onClick = stop),
            contentAlignment = Alignment.Center) {
            Box(Modifier.size(24.dp).background(if (pressed || hovered) fill else Color.Transparent, CircleShape),
                contentAlignment = Alignment.Center) {
                Box(Modifier.size(8.5.dp).background(tint, RoundedCornerShape(1.8.dp)))
            }
        }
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
