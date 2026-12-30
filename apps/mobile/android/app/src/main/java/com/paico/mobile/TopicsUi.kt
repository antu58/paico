package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

@Composable
internal fun ObserveTopics(model: AppModel, bot: String, archived: Boolean = false) {
    val topics = model.topics
    LaunchedEffect(topics, bot, archived, topics.revision(bot)) { topics.load(bot, archived) }
}

@Composable
internal fun TopicPageStatus(model: AppModel, bot: String, archived: Boolean) {
    val topics = model.topics
    val key = topics.key(bot, archived)
    val list = topics.list(bot, archived)
    when {
        key in topics.pending -> ActivitySpinner()
        key in topics.failures && list == null -> Text(model.t("无法加载话题", "Couldn’t load topics"), color = linear.muted)
        list?.more == true -> LinearTextButton({ topics.load(bot, archived, next = true) }, Modifier.testTag("topic-more")) {
            Text(model.t("加载更多", "Load more"))
        }
        list?.ids?.isEmpty() == true -> Text(
            if (archived) model.t("暂无已归档话题", "No archived topics") else model.t("暂无进行中的话题", "No active topics"),
            color = linear.secondary, style = MaterialTheme.typography.bodyMedium
        )
    }
}

@Composable
internal fun ColumnScope.TopicsPanel(
    model: AppModel, bot: String, archiveSelection: MutableState<Boolean>, listState: LazyListState,
    select: (String) -> Unit, cleanup: (String, SessionCleanup) -> Unit
) {
    var archived by archiveSelection
    val topics = model.topics
    ObserveTopics(model, bot, archived)
    Row(Modifier.fillMaxWidth().padding(start = 14.dp, end = 6.dp, top = 6.dp), verticalAlignment = Alignment.CenterVertically) {
        FlowRow(Modifier.weight(1f)) {
            for (history in listOf(false, true)) {
                val active = archived == history
                LinearTextButton({ archived = history }, Modifier.heightIn(min = 48.dp).semantics { selected = active }) {
                    Text(if (history) model.t("已归档", "Archived") else model.t("进行中", "Active"),
                        color = if (active) linear.ink else linear.secondary,
                        fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal)
                }
            }
        }
        LinearIconAction("+", model.t("新建话题", "New topic"), Modifier.testTag("topic-add")) {
            topics.failures.remove("create")
            topics.editor = TopicEditor(bot)
        }
    }
    key(bot, archived) {
        val rows = topics.rows(bot, archived)
        LazyColumn(Modifier.fillMaxWidth().weight(1f), state = listState, contentPadding = PaddingValues(10.dp)) {
            items(rows, key = { it.id }) { session ->
                ConversationRow(model, session, model.selection.conversation == session.id, cleanup) { select(session.id) }
                TopicError(model, session.id)
            }
            item {
                val space = if (rows.isEmpty()) Modifier.fillParentMaxHeight().padding(bottom = 48.dp)
                            else Modifier.padding(vertical = 16.dp)
                Box(space.fillMaxWidth(), contentAlignment = Alignment.Center) {
                    TopicPageStatus(model, bot, archived)
                }
            }
        }
    }
}

@Composable
private fun TopicError(model: AppModel, key: String) {
    if (key in model.topics.failures) Text(model.t("操作未完成，请重试。", "Couldn’t complete this action. Try again."),
        Modifier.testTag("topic-error").semantics { liveRegion = LiveRegionMode.Polite },
        color = linear.danger, style = MaterialTheme.typography.bodySmall)
}

@Composable
internal fun ArchivedTopicFooter(model: AppModel, row: Conversation) {
    Column(Modifier.fillMaxWidth().padding(12.dp), horizontalAlignment = Alignment.CenterHorizontally) {
        FlowRow(verticalArrangement = Arrangement.Center, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(model.t("已归档", "Archived"), Modifier.padding(vertical = 12.dp), color = linear.muted)
            LinearSecondaryButton({ model.topics.archive(row) }, Modifier.heightIn(min = 48.dp).testTag("topic-reactivate"),
                enabled = row.id !in model.topics.pending) { Text(model.t("重新激活", "Reactivate")) }
        }
        TopicError(model, row.id)
    }
}

@Composable
internal fun TopicEditorDialog(model: AppModel, edit: TopicEditor) {
    val topics = model.topics
    val card = edit.split
    val creating = card == null
    val busy = creating && "create" in topics.pending
    val label = if (creating) model.t("新建话题", "New topic") else model.t("微调话题标题", "Edit topic title")
    var input by rememberSaveable(edit, stateSaver = TextFieldValue.Saver) {
        mutableStateOf(TextFieldValue(card?.let { topics.edits[it.proposal] ?: it.title }.orEmpty()))
    }
    val title = input.text.titleTrim()
    val count = title.titleLength()
    fun close() { if (!busy) topics.editor = null }
    LinearDialog(onDismissRequest = ::close, title = { Text(label) }, text = {
        Column(Modifier.verticalScroll(rememberScrollState())) {
            OutlinedTextField(input, { input = it }, Modifier.fillMaxWidth().testTag("topic-title")
                .semantics { contentDescription = label }, singleLine = true, readOnly = busy,
                colors = OutlinedTextFieldDefaults.colors(focusedBorderColor = linear.strongBorder, unfocusedBorderColor = linear.border),
                isError = count > 60, supportingText = { Text(if (count > 60)
                    model.t("标题不能超过 60 个字符", "Use 60 characters or fewer") else "$count/60") })
            if (creating) TopicError(model, "create")
        }
    }, confirmButton = {
        LinearPrimaryButton({
            if (card != null) {
                topics.edits[card.proposal] = title
                close()
            } else topics.create(edit, title)
        }, Modifier.heightIn(min = 48.dp).testTag("topic-confirm"), enabled = !busy && input.composition == null && count in 1..60) {
            if (busy) ActivitySpinner()
            else Text(if (creating) model.t("创建", "Create") else model.t("保存", "Save"))
        }
    }, dismissButton = {
        LinearTextButton(::close, Modifier.heightIn(min = 48.dp), enabled = !busy) { Text(model.t("取消", "Cancel")) }
    })
}

@Composable
internal fun TopicMessageCard(model: AppModel, row: Conversation, card: TopicCard, content: String) {
    val topics = model.topics
    val surface = Modifier.fillMaxWidth().background(linear.userBubble, RoundedCornerShape(16.dp)).padding(16.dp)
    val action = Modifier.heightIn(min = 48.dp)
    when (card) {
        is TopicCard.Context -> Column(surface, verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(model.t("来自主会话 · 背景摘要", "From Main · Context"), style = MaterialTheme.typography.labelMedium, color = linear.muted)
            Text(card.summary, style = MaterialTheme.typography.bodyMedium, color = linear.ink)
            if (topics.main(row.botId)?.id == card.source) {
                LinearTextButton({
                    model.openChat(row.botId, card.source)
                    model.locateMessage(card.proposal)
                }, action.testTag("topic-source")) { Text(model.t("回看原对话", "View original messages")) }
            }
        }
        is TopicCard.Directed -> Column(surface, verticalArrangement = Arrangement.spacedBy(6.dp)) {
            val source = model.workspaceBots.singleOrNull { it.id == card.bot }?.let(model::memberName) ?: model.t("其他派派", "Another Pai")
            Text(if (card.ask) model.t("来自 $source 的提问", "Question from $source")
                else model.t("来自 $source 的结论", "Conclusion from $source"), style = MaterialTheme.typography.labelMedium, color = linear.muted)
            (card.conclusion ?: content).takeIf { it.isNotBlank() }?.let { Text(it, style = MaterialTheme.typography.bodyMedium, color = linear.ink) }
            if (model.book.sessions.any { it.id == card.source && it.botId == card.bot && it.deletingAt.isEmpty() })
                LinearTextButton({ model.openSourceConversation(card.bot, card.source) }, action) { Text(model.t("查看来源", "View source")) }
        }
        is TopicCard.Split -> {
            val id = card.proposal
            val enabled = id !in topics.pending
            if (card.status == "expired") {
                Text(model.t("拆分建议已失效", "Topic suggestion expired"), style = MaterialTheme.typography.bodySmall, color = linear.muted)
            } else if (card.status == "declined") {
                Text(model.t("已留在主会话", "Kept in Main"), style = MaterialTheme.typography.bodySmall, color = linear.muted)
            } else if (card.sessionId != null) {
                val title = model.book.sessions.find { it.id == card.sessionId && it.botId == row.botId && it.isMain == false }
                    ?.title?.takeIf { it.isNotBlank() } ?: card.title
                val key = "link:${card.sessionId}"
                Column {
                    LinearTextButton({ topics.openTopic(row.botId, card.sessionId) }, action.testTag("topic-jump"),
                        enabled = key !in topics.pending) {
                        Text(model.t("已拆分为话题：$title →", "Topic created: $title →"))
                    }
                    TopicError(model, key)
                }
            } else Column(surface, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(model.t("要拆成一个独立话题吗？", "Start a separate topic?"), style = MaterialTheme.typography.labelLarge, color = linear.secondary)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(topics.edits[id] ?: card.title, Modifier.weight(1f, fill = false), color = linear.ink,
                        fontSize = 17.sp, fontWeight = FontWeight.SemiBold)
                    LinearIconAction("✎", model.t("微调话题标题", "Edit topic title"), Modifier.testTag("topic-tweak"),
                        enabled = enabled) { topics.editor = TopicEditor(row.botId, card) }
                }
                Text(card.summary, color = linear.secondary, style = MaterialTheme.typography.bodyMedium)
                TopicError(model, id)
                if (id in topics.uncertain) {
                    LinearSecondaryButton({ topics.checkDecision(row, id) }, action, enabled) {
                        Text(model.t("重新确认状态", "Check status"))
                    }
                } else FlowRow(Modifier.padding(top = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    LinearPrimaryButton({ topics.decide(row, card, true) }, action.testTag("topic-accept"), enabled) {
                        if (!enabled) ActivitySpinner() else Text(model.t("拆为话题", "Create topic"))
                    }
                    LinearSecondaryButton({ topics.decide(row, card, false) }, action.testTag("topic-decline"), enabled) {
                        Text(model.t("留在主会话", "Keep in Main"))
                    }
                }
            }
        }
    }
}

internal data class SessionCleanup(val repo: Repository, val id: String, val deleting: Boolean, val bytes: Long,
                                  val estimated: Boolean, val version: String)

@Composable
internal fun SessionActions(model: AppModel, session: Conversation, onCleanup: ((String, SessionCleanup) -> Unit)? = null) {
    val details = onCleanup != null
    var menu by remember(session.id) { mutableStateOf(false) }
    var cleanup by remember(model.draftAccountScope, session.id) { mutableStateOf<SessionCleanup?>(null) }
    val title = sessionTitle(model, session)
    fun preview(deleting: Boolean) {
        menu = false
        model.requestSessionCleanup(session, deleting) { if (onCleanup != null) onCleanup(title, it) else cleanup = it }
    }
    Box {
        val tag = if (details) "session-actions" else "session-cache-menu"
        LinearIconAction("⋯", model.t("会话操作", "Conversation actions") + " · " + title,
            Modifier.testTag("$tag-${session.id}"), enabled = !model.busy, tint = linear.muted) { menu = true }
        LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            if (details) {
                EditTitleItem(model, session) { menu = false }
                if (session.unread) LinearDropdownItem(model.t("标记已读", "Mark read"),
                    { menu = false; model.markRead(session.id) }, enabled = !model.busy)
                val active = session.topicStatus == "active"
                LinearDropdownItem(if (active) model.t("归档", "Archive") else model.t("重新激活", "Reactivate"),
                    { menu = false; model.topics.archive(session) },
                    Modifier.testTag("topic-archive-${session.id}"), enabled = session.id !in model.topics.pending)
            }
            LinearDropdownItem(model.clearCacheLabel(), { preview(false) })
            if (session.isMain == false && session.topicStatus == "active") LinearDropdownItem(model.t("删除话题", "Delete topic"), { preview(true) }, danger = true)
        }
    }
    SessionCleanupDialog(model, title, cleanup) { cleanup = null }
}

internal fun AppModel.clearCacheLabel() = t("清理会话缓存", "Clear chat cache")

@Composable
internal fun SessionCleanupDialog(model: AppModel, title: String, cleanup: SessionCleanup?, dismiss: () -> Unit) {
    cleanup?.let { request ->
        val size = fileSizeLabel(request.bytes)
        val sizeText = if (request.estimated) model.t("预计可释放", "Estimated space") else model.t("可释放空间", "Space to free")
        val action = if (request.deleting)
            model.t("将永久删除「$title」的聊天记录、上传的附件和生成的临时文件，保留记忆。",
                "Messages, uploads and temporary files in “$title” will be permanently deleted. Memory will stay.")
        else model.t("仅清理「$title」中上传的附件和生成的临时文件，保留聊天记录和记忆。",
            "Only uploads and temporary files in “$title” will be cleared. Messages and memory will stay.")
        LinearDialog(dismiss, title = { Text(if (request.deleting) model.t("删除话题", "Delete topic") else model.clearCacheLabel()) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text("$sizeText $size", color = linear.ink, fontWeight = FontWeight.SemiBold)
                    Text(action + model.t("不影响项目代码和另存到其他位置的文件。", " Project code and files saved elsewhere are unaffected."))
                    if (request.estimated) Text(model.t("离线设备将在上线后自动清理。", "Files will be cleared when the device reconnects."))
                }
            }, confirmButton = {
                LinearDangerButton({ dismiss(); model.confirmSessionCleanup(request) },
                    Modifier.testTag("session-cleanup-confirm"), enabled = !model.busy) {
                    Text(if (request.deleting) model.t("确认删除", "Delete") else model.t("确认清理", "Clear"))
                }
            }, dismissButton = { LinearTextButton(dismiss) { Text(model.t("取消", "Cancel")) } })
    }
}
