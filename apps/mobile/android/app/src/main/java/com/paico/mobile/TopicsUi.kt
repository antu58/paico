package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsHoveredAsState
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextOverflow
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
        key in topics.failures -> LinearTextButton({ topics.load(bot, archived, next = list?.more == true) },
            Modifier.testTag("topic-retry")) { Text(model.t("无法加载话题，重试", "Couldn't load topics. Retry")) }
        list?.more == true -> LinearTextButton({ topics.load(bot, archived, next = true) }, Modifier.testTag("topic-more")) {
            Text(model.t("加载更多", "Load more"))
        }
        list?.ids?.isEmpty() == true -> Text(
            if (archived) model.t("暂无已归档话题", "No archived topics") else model.t("暂无进行中的话题", "No active topics"),
            color = linear.secondary, style = MaterialTheme.typography.bodyMedium
        )
    }
}

/** The panel is a projection, not a second navigation history. A deep-linked
 * selection can be outside the first page. Never promote it to a sidebar shortcut. */
internal fun activityRows(bot: String, owner: String?, main: Conversation?, topics: List<Conversation>,
                          current: Conversation?, draft: Conversation?): List<Conversation> =
    (listOfNotNull(main) + topics + listOfNotNull(current, draft)).filter {
        it.botId == bot && it.deletingAt.isEmpty() && it.topicStatus != "archived" &&
            (it.userId.isEmpty() || it.userId == owner) && (it.isMain != true || it.id == main?.id)
    }.distinctBy { it.id }

@Composable
internal fun ColumnScope.TopicsPanel(
    model: AppModel, bot: String, listState: LazyListState, select: (String) -> Unit,
    cleanup: (SessionCleanup) -> Unit, close: () -> Unit, archive: MutableState<Boolean>
) {
    val topics = model.topics
    val rows = model.activitySessions(bot)
    val current = model.selection.conversation
    val selectedArchive = topics.session(current)?.takeIf { it.topicStatus == "archived" && it.botId == bot }
    var archived by archive
    if (archived) ObserveTopics(model, bot, archived = true)
    val old = if (archived) (topics.rows(bot, true) + listOfNotNull(selectedArchive)).distinctBy { it.id } else emptyList()
    val index = if (selectedArchive == null) rows.indexOfFirst { it.id == current }
        else if (archived) rows.size + 2 + old.indexOfFirst { it.id == current } else -1
    LaunchedEffect(listState, current, index) {
        if (index >= 0 && listState.layoutInfo.visibleItemsInfo.none {
                it.index == index && it.offset >= 0 && it.offset + it.size <= listState.layoutInfo.viewportEndOffset
            }) listState.scrollToItem(index)
    }
    LazyColumn(Modifier.fillMaxWidth().weight(1f).testTag("activity-sessions"), state = listState,
        contentPadding = PaddingValues(vertical = 8.dp)) {
        fun androidx.compose.foundation.lazy.LazyListScope.entries(items: List<Conversation>) {
            items(items, key = { it.id }) { row ->
                ActivitySession(model, row, current == row.id, cleanup) { select(row.id) }
                TopicError(model, row.id)
            }
        }
        entries(rows)
        item {
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                val page = topics.list(bot)
                if (page == null || page.more || topics.key(bot, false) in topics.failures)
                    TopicPageStatus(model, bot, false)
            }
        }
        item {
            LinearTextButton({ archived = !archived }, Modifier.fillMaxWidth().heightIn(min = 48.dp)
                .testTag("activity-archive").semantics { selected = archived }) {
                Text(model.t("已归档", "Archived"), color = linear.secondary)
            }
        }
        if (archived) {
            entries(old)
            item { Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { TopicPageStatus(model, bot, true) } }
        }
    }
    LinearIconAction("+", model.t("新建话题", "New topic"),
        Modifier.align(Alignment.End).testTag("topic-add"), tint = linear.link) {
        close()
        topics.failures.remove("create")
        topics.editor = TopicEditor(bot)
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ActivitySession(
    model: AppModel, session: Conversation, selected: Boolean, cleanup: (SessionCleanup) -> Unit, open: () -> Unit
) {
    val status = sidebarRingState(session, model.workspace)
    val manageable = session.isMain == false && session.topicStatus != null
    val menu = remember(session.id) { mutableStateOf(false) }
    val interaction = remember { MutableInteractionSource() }
    val source = model.workspaceBots.firstOrNull { it.id == session.sourceBotId }?.let(model::memberName)
    Row(Modifier.fillMaxWidth().clip(LinearTokens.sm)
        .background(if (selected) linear.selectionBg else Color.Transparent),
        verticalAlignment = Alignment.CenterVertically) {
        Row(Modifier.weight(1f).heightIn(min = 48.dp).testTag("activity-session-${session.id}")
            .semantics {
                this.selected = selected
                if (source != null) stateDescription = model.t("来自 $source", "From $source")
            }
            .combinedClickable(role = Role.Button, onClick = open, interactionSource = interaction,
                onLongClickLabel = model.t("话题操作", "Topic actions"),
                onLongClick = if (manageable && !model.busy) ({ menu.value = true }) else null)
            .padding(horizontal = 10.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Box(Modifier.weight(1f)) {
                val title = sessionTitle(model, session)
                val hovered by interaction.collectIsHoveredAsState()
                var overflow by remember(title) { mutableStateOf(false) }
                val tooltip = rememberTooltipState()
                LaunchedEffect(hovered, overflow, menu.value) {
                    if (hovered && overflow && !menu.value) tooltip.show() else tooltip.dismiss()
                }
                // The row owns long press. The full title remains in Text semantics.
                TooltipBox(positionProvider = TooltipDefaults.rememberTooltipPositionProvider(TooltipAnchorPosition.Above),
                    tooltip = { PlainTooltip { Text(title) } }, state = tooltip, enableUserInput = false) {
                    Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis,
                        onTextLayout = { overflow = it.hasVisualOverflow },
                        style = MaterialTheme.typography.bodyLarge, color = linear.ink,
                        fontWeight = if (session.unread || selected) FontWeight.SemiBold else FontWeight.Normal)
                }
            }
            ConnectorSource(model, session)
            SidebarIndicator(model, session, selected, status, compact = true, showDraft = false)
        }
        if (manageable) SessionActions(model, session, menu, cleanup)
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

internal data class SessionCleanup(val repo: Repository, val session: Conversation, val version: String? = null)

@Composable
private fun SessionActions(
    model: AppModel, session: Conversation, menuState: MutableState<Boolean>, cleanup: (SessionCleanup) -> Unit
) {
    var menu by menuState
    Box {
        LinearIconAction("⋯", model.t("话题操作", "Topic actions") + " · " + sessionTitle(model, session),
            Modifier.testTag("session-actions-${session.id}"), enabled = !model.busy, tint = linear.muted) { menu = true }
        LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            EditTitleItem(model, session) { menu = false }
            if (session.unread) LinearDropdownItem(model.t("标记已读", "Mark read"),
                { menu = false; model.markRead(session.id) }, enabled = !model.busy)
            val active = session.topicStatus == "active"
            LinearDropdownItem(if (active) model.t("归档", "Archive") else model.t("重新激活", "Reactivate"),
                { menu = false; model.topics.archive(session) },
                Modifier.testTag("topic-archive-${session.id}"), enabled = session.id !in model.topics.pending)
            if (session.isMain == false && active) LinearDropdownItem(model.t("删除话题", "Delete topic"), {
                menu = false
                model.activeRepository?.let { cleanup(SessionCleanup(it, session)) }
            }, danger = true)
        }
    }
}

@Composable
internal fun SessionCleanupDialog(model: AppModel, request: SessionCleanup, dismiss: () -> Unit) {
    val row = request.session
    val member = model.workspaceBots.find { it.id == row.botId && it.deletingAt.isEmpty() } ?: return
    if (request.repo !== model.activeRepository || row != model.topics.session(row.id)) return
    val name = model.memberName(member)
    val title = sessionTitle(model, row)
    val delete = request.version == null
    LinearDialog(dismiss, title = { Text(if (delete) model.t("删除话题？", "Delete topic?") else model.t("清空聊天记录？", "Clear chat history?")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(model.t("$name ·「$title」", "$name · “$title”"), color = linear.ink, fontWeight = FontWeight.SemiBold)
                Text(if (delete) model.t("将删除该话题，同步清空所有设备上该话题的聊天记录和相应缓存，无法恢复。离线设备下次上线时补清。保留其他话题和${name}的长期记忆。",
                    "This permanently deletes the topic, its messages and cached files on all devices, including offline devices when they reconnect. Other topics and $name’s long-term memory will stay.")
                else model.t("所有设备上这个话题的聊天记录和相应缓存都会清空，无法恢复。离线设备下次上线时补清。保留该话题和${name}的长期记忆。",
                    "Messages and cached files will be permanently cleared on all devices, including offline devices when they reconnect. The topic and $name’s long-term memory will stay."))
            }
        }, confirmButton = {
            TextButton({ dismiss(); model.confirmSessionCleanup(request) }, Modifier.testTag("session-cleanup-confirm"), enabled = !model.busy) {
                Text(if (delete) model.t("删除话题", "Delete topic") else model.t("清空记录", "Clear history"), color = linear.danger)
            }
        }, dismissButton = { LinearTextButton(dismiss) { Text(model.t("取消", "Cancel")) } })
}
