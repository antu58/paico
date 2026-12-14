@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.skiff.mobile

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.DragInteraction
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.conflate
import kotlinx.coroutines.launch

@Composable
fun BotScreen(model: AppModel, wide: Boolean) {
    val restoredRealText = rememberSaveable(model.workspace.account?.subject,
        saver = listSaver<List<String>, String>(save = { model.exportRealComposerText() }, restore = { it })) {
        emptyList<String>()
    }
    LaunchedEffect(restoredRealText) { model.importRealComposerText(restoredRealText) }
    var phoneChat by rememberSaveable { mutableStateOf(false) }
    var expandedIds by rememberSaveable { mutableStateOf(listOf(model.selection.bot).filter(String::isNotBlank)) }
    val pushNavigation = model.pushNavigationVersion
    var detailsMemberId by rememberSaveable(pushNavigation) { mutableStateOf("") }
    var wideProfileVisible by remember(pushNavigation) { mutableStateOf(false) }
    var createMember by rememberSaveable(pushNavigation) { mutableStateOf(false) }
    var pendingDelete by remember(pushNavigation) { mutableStateOf<Conversation?>(null) }
    var pendingCloseTab by remember(pushNavigation) { mutableStateOf<Selection?>(null) }
    var deleteMember by remember(pushNavigation) { mutableStateOf<Bot?>(null) }
    fun requestDelete(session: Conversation) {
        if (session.needsDeleteConfirmation || model.hasDraftContent(Selection(session.botId, session.id))) pendingDelete = session
        else model.deleteConversation(session.id)
    }
    fun requestCloseTab(tab: Selection) {
        if (model.sessionDraft(tab) != null) { model.closeSessionTab(tab); return }
        val session = model.book.sessions.find { it.id == tab.conversation && it.botId == tab.bot } ?: return
        if (session.needsCloseConfirmation) pendingCloseTab = tab
        else model.closeSessionTab(tab)
    }
    LaunchedEffect(model.chatNavigation) {
        if (model.chatNavigation < 0) {
            phoneChat = false
            detailsMemberId = ""
            model.consumeChatNavigation()
        } else if (model.chatNavigation > 0) {
            phoneChat = true
            detailsMemberId = ""
            if (!model.preservePaiExpansion) {
                expandedIds = (expandedIds + model.selection.bot).filter(String::isNotBlank).distinct()
            }
            model.consumeChatNavigation()
        }
    }
    val bot = model.workspace.bots.find { it.id == model.selection.bot }
    val detailMember = model.workspace.bots.find { it.id == detailsMemberId }
    val details = detailMember != null
    val realConversation = model.book.sessions.find { it.id == model.selection.conversation && it.botId == bot?.id }
    val conversation = realConversation ?: model.activeSessionDraft?.render()
    fun open(id: String, session: String) {
        model.selectSession(id, session)
        expandedIds = (expandedIds + id).distinct()
        if (!wide) detailsMemberId = ""
        phoneChat = true
    }
    LaunchedEffect(bot?.id) {
        if (wide && detailsMemberId.isNotBlank()) detailsMemberId = bot?.id.orEmpty()
    }
    val chatVisible = (wide || phoneChat) && bot != null
    ReportDetailVisibility(!wide && phoneChat)
    BackHandler(wide && details) { detailsMemberId = "" }
    fun backToList() {
        model.leaveComposer()
        phoneChat = false
    }
    BackHandler(!wide && phoneChat) { if (details) detailsMemberId = "" else backToList() }
    val membersState = rememberLazyListState()

    BoxWithConstraints(Modifier.fillMaxSize().background(linear.canvas)) {
        val listWidth = when {
            maxWidth >= 1100.dp -> 268.dp
            maxWidth >= 900.dp -> 244.dp
            else -> 236.dp
        }
        // On portrait tablets trade the member list for details before shrinking the conversation.
        val detailsWidth = (maxWidth * 0.32f).coerceIn(284.dp, 324.dp)
        val minChatWidth = 420.dp * LocalDensity.current.fontScale.coerceIn(1f, 1.3f)
        val showMemberList = when {
            !wide -> !phoneChat
            !details -> true
            else -> maxWidth >= listWidth + detailsWidth + minChatWidth + 2.dp
        }
        val conversationVisible = chatVisible && (wide || !details)
        DisposableEffect(conversationVisible, realConversation?.id) {
            model.viewConversation(if (conversationVisible) realConversation?.id.orEmpty() else "")
            onDispose { model.viewConversation("") }
        }
        Row(Modifier.fillMaxSize()) {
            if (showMemberList) {
                Box(
                    if (wide) Modifier.width(listWidth).fillMaxHeight().background(linear.navigation)
                    else Modifier.fillMaxSize().background(linear.canvas)
                ) {
                    MemberList(
                        model, wide, expandedIds, { expandedIds = it }, open = ::open,
                        create = { createMember = true }, listState = membersState
                    )
                }
                if (wide) VerticalDivider(Modifier.fillMaxHeight().testTag("member-list-divider"), color = linear.border)
            }
            if (chatVisible && (wide || !details)) {
                Column(Modifier.weight(1f).fillMaxHeight().background(linear.canvas)) {
                    if (wide) SessionTabBar(
                        model, bot, details,
                        onSelect = { open(it.bot, it.conversation) },
                        onClose = ::requestCloseTab,
                        onDetails = { detailsMemberId = if (details) "" else bot.id }
                    )
                    Row(Modifier.weight(1f).fillMaxWidth()) {
                        Box(Modifier.weight(1f).fillMaxHeight().testTag("chat-pane")) {
                            Chat(
                                model, bot, conversation, wide,
                                onBack = if (!wide) ::backToList else null,
                                onDetails = { detailsMemberId = if (details) "" else bot.id },
                                details = details,
                                profileVisible = wide && details && wideProfileVisible,
                                input = model.composerText(model.selection),
                                updateDraft = { id, value -> model.updateComposerText(Selection(bot.id, id), value) },
                                submitDraft = { id, submitted, interrupt ->
                                    model.submitComposerText(Selection(bot.id, id), submitted, interrupt)
                                }
                            )
                        }
                        if (wide && detailMember != null) {
                            VerticalDivider(Modifier.fillMaxHeight().testTag("member-details-divider"), color = linear.border)
                            Box(
                                Modifier.width(detailsWidth).fillMaxHeight()
                                    .background(linear.floating)
                                    .testTag("member-details-sidebar")
                            ) {
                                MemberDetails(
                                    model, detailMember, { deleteMember = detailMember },
                                    ::requestDelete, { detailsMemberId = "" },
                                    select = {
                                        expandedIds = (expandedIds + detailMember.id).distinct()
                                        open(detailMember.id, it)
                                    },
                                    showHeader = false,
                                    onInfoVisibility = { wideProfileVisible = it }
                                )
                            }
                        }
                    }
                }
            } else if ((wide || phoneChat) && !details) {
                EmptyState(model.t("选择或新建派派", "Choose or create a Pai"), Modifier.weight(1f))
            }
        }
        if (detailMember != null && !wide) Column(Modifier.fillMaxSize().background(linear.canvas)) {
            PageTopBar(model, model.memberName(detailMember), back = { detailsMemberId = "" })
            Box(Modifier.weight(1f)) {
                MemberDetails(
                    model, detailMember, { deleteMember = detailMember },
                    ::requestDelete, { detailsMemberId = "" },
                    select = { open(detailMember.id, it) },
                    showHeader = false
                )
            }
        }
    }
    if (createMember) {
        var description by rememberSaveable { mutableStateOf("") }
        FormDialog(
            model, model.t("新建派派", "New Pai"), { createMember = false }, description.isNotBlank(),
            saveLabel = model.t("创建", "Create"), save = {
                createMember = false
                model.createMember(description.trim())
            }
        ) {
            LinearInput(
                description, { description = it }, Modifier.fillMaxWidth(), minLines = 4, maxLines = 7,
                placeholder = {
                    Text(
                        model.t(
                            "描述你想创建什么样的派派，例如：帮我做全栈开发和排查线上部署",
                            "Describe the Pai you want to create, e.g., full-stack development and deployment debugging"
                        ),
                        color = linear.secondary
                    )
                }
            )
        }
    }
    pendingCloseTab?.let { tab ->
        model.book.sessions.find { it.id == tab.conversation }?.let { session ->
            val warning = (sessionWarnings(model, session) + model.t(
                "关闭后，该会话将从左侧列表中收起，仍可在派派历史会话中找回。",
                "Closing hides this conversation from the Pai list. You can reopen it from the Pai's conversation history."
            )).joinToString("\n")
            LinearDialog(
                onDismissRequest = { pendingCloseTab = null },
                title = { Text(model.t("关闭会话？", "Close conversation?")) },
                text = { Text(warning) },
                confirmButton = {
                    LinearPrimaryButton(onClick = { model.closeSessionTab(tab); pendingCloseTab = null }) {
                        Text(model.t("确认", "Confirm"))
                    }
                },
                dismissButton = { LinearTextButton(onClick = { pendingCloseTab = null }) { Text(model.t("取消", "Cancel")) } }
            )
        }
    }
    pendingDelete?.let { initial ->
        val session = model.book.sessions.find { it.id == initial.id } ?: initial
        val hasAttachments = session.hasAttachments || model.drafts(session.id).any { it.attachment != null || it.sourceUri != null }
        val title = sessionTitle(model, session)
        val warning = (sessionWarnings(model, session) + listOfNotNull(
            model.t("删除「$title」后，对话记录无法恢复。", "“$title” will be permanently deleted. Its messages can’t be recovered."),
            if (hasAttachments) model.t("会话附件也将删除，并释放云空间。", "Conversation attachments will also be deleted, freeing cloud storage.") else null
        )).joinToString("\n")
        LinearDialog(
            onDismissRequest = { pendingDelete = null },
            title = { Text(model.t("删除会话？", "Delete conversation?")) },
            text = { Text(warning) },
            confirmButton = {
                LinearDangerButton(onClick = {
                    model.deleteConversation(session.id)
                    pendingDelete = null
                }, enabled = !model.busy) { Text(model.t("删除", "Delete")) }
            },
            dismissButton = { LinearTextButton(onClick = { pendingDelete = null }) { Text(model.t("取消", "Cancel")) } }
        )
    }
    deleteMember?.let { member ->
        DeleteMemberDialog(model, member, close = { deleteMember = null }, deleted = {
            phoneChat = false
            detailsMemberId = ""
        })
    }
}

private fun sessionWarnings(model: AppModel, session: Conversation) = listOfNotNull(
    if (session.status == "running") model.t("该会话正在进行中。", "This conversation is running.") else null,
    if (session.unread) model.t("该会话包含未读回复。", "This conversation contains unread replies.") else null,
    if (session.needsYou) model.t("该会话仍需要你处理。", "This conversation needs your attention.") else null
)

/** Nested conversation headers share the crisp Skiff single-tier height without redundant status-bar inset. */
@Composable
private fun MemberTopBar(
    title: @Composable () -> Unit,
    wide: Boolean = false,
    navigationIcon: @Composable () -> Unit = {},
    actions: @Composable RowScope.() -> Unit = {}
) {
    LinearTopBar(
        title = title,
        navigationIcon = navigationIcon,
        containerColor = if (wide) linear.navigation else linear.canvas,
        height = if (wide) 48.dp else navigationBarHeight,
        showDivider = true,
        actions = actions
    )
}

internal enum class MemberIndicator {
    NewChat, Expanded, Collapsed
}

internal fun memberIndicator(sessions: List<Conversation>, expanded: Boolean) = when {
    sessions.isEmpty() -> MemberIndicator.NewChat
    expanded -> MemberIndicator.Expanded
    else -> MemberIndicator.Collapsed
}

internal fun clickMember(
    memberId: String, sessions: List<Conversation>, expandedIds: List<String>,
    openNew: (String) -> Unit
): List<String> = when (memberIndicator(sessions, memberId in expandedIds)) {
    MemberIndicator.NewChat -> {
        openNew(memberId)
        expandedIds
    }
    MemberIndicator.Expanded -> expandedIds - memberId
    MemberIndicator.Collapsed -> expandedIds + memberId
}

internal fun memberFoldCount(sessions: List<Conversation>, expanded: Boolean): Int? =
    sessions.size.takeIf { !expanded && it > 0 }

// Both row trailing slots share the top bar right inset and center line.
private val SidebarSlot = 44.dp
// List outer inset (8dp) + this inset (6dp) matches LinearTopBar title.
private val SidebarLeadingInset = 6.dp
private val SidebarTreeGap = 12.dp

@Composable
private fun MemberList(
    model: AppModel, wide: Boolean, expandedIds: List<String>, onExpandedChange: (List<String>) -> Unit,
    open: (String, String) -> Unit, create: () -> Unit, listState: LazyListState
) {
    val avatarSize = if (wide) 32.dp else 36.dp
    val treeAxis = SidebarLeadingInset + avatarSize / 2
    val treeColor = if (linear.dark) Color(0xFF26282E) else Color(0xFFDFE2E8)
    Column(Modifier.fillMaxSize()) {
        MemberTopBar(title = { Text(pageTitle(model, Page.Bots)) }, wide = wide, actions = {
            if (!wide) {
                NotificationBell(model)
            }
            LinearIconAction(
                glyph = "+",
                description = model.t("新建派派", "New Pai"),
                onClick = create,
                modifier = Modifier.size(SidebarSlot).testTag("create-pai"),
                enabled = !model.busy
            )
        })
        if (model.workspace.bots.isEmpty()) {
            EmptyState(model.t("暂无派派", "No Pais"), Modifier.weight(1f).testTag("member-list-empty"))
        } else {
            LazyColumn(
                Modifier.weight(1f).fillMaxWidth().testTag("member-list"),
                state = listState,
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(2.dp)
            ) {
                items(model.workspace.bots.sortedByDescending { it.kind == "secretary" }, key = { it.id }) { member ->
                    val sessions = model.conversationRows(member.id, sidebar = true)
                    val pending = model.resumableChat(member.id)
                    val resumeDraft = pending != null && (!wide || model.selection != pending)
                    val expanded = member.id in expandedIds
                    val count = memberFoldCount(sessions, expanded)
                    val expandLabel = if (resumeDraft) model.t("打开草稿", "Open draft") else if (sessions.isEmpty()) model.t("开启新会话", "New conversation")
                        else if (expanded) model.t("收起会话", "Collapse conversations")
                        else model.t("展开会话", "Expand conversations")
                    val expansionState = if (expanded) model.t("已展开", "Expanded") else model.t("已收起", "Collapsed")
                    val deleting = member.deletingAt.isNotEmpty()
                    val toggle = {
                        if (resumeDraft) open(member.id, pending.conversation)
                        else onExpandedChange(clickMember(member.id, sessions, expandedIds, model::openSidebarDraft))
                    }
                    Column(Modifier.fillMaxWidth()) {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = 48.dp)
                                .clip(LinearTokens.md),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Row(
                                Modifier.weight(1f).heightIn(min = 48.dp)
                                    .testTag("member-row-${member.id}")
                                    .clickable(enabled = sessions.isNotEmpty() || !deleting,
                                        onClickLabel = expandLabel, onClick = toggle)
                                    .semantics {
                                        if (sessions.isNotEmpty()) stateDescription = expansionState
                                    }
                                    .padding(start = SidebarLeadingInset, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Avatar(model, member.name, member.avatarId, member.avatar_file_id, member.avatar_filename,
                                    size = avatarSize, modifier = Modifier.testTag("pai-avatar-${member.id}"))
                                Spacer(Modifier.width(10.dp))
                                Row(Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(
                                        model.memberName(member),
                                        modifier = Modifier.weight(1f, fill = false),
                                        style = MaterialTheme.typography.bodyMedium.copy(
                                            fontSize = if (wide) 14.sp else 14.5.sp,
                                            fontWeight = FontWeight.SemiBold
                                        ),
                                        color = linear.ink,
                                        maxLines = 1, overflow = TextOverflow.Ellipsis
                                    )
                                    count?.let {
                                        Text(it.toString(),
                                            modifier = Modifier.testTag("member-fold-count-${member.id}"),
                                            style = MaterialTheme.typography.labelSmall.copy(
                                                fontSize = 11.sp, fontWeight = FontWeight.Medium),
                                            color = linear.weak, maxLines = 1)
                                    }
                                }
                            }
                            val penTint = if (deleting) linear.weak.copy(alpha = 0.45f) else linear.secondary
                            Box(
                                Modifier.size(SidebarSlot).clip(LinearTokens.sm)
                                    .testTag("compose-${member.id}")
                                    .clickable(enabled = !deleting, role = Role.Button) { model.openSidebarDraft(member.id) }
                                    .semantics {
                                        contentDescription = model.t("与${model.memberName(member)}开启新会话",
                                            "New conversation with ${model.memberName(member)}")
                                    },
                                contentAlignment = Alignment.Center
                            ) {
                                Canvas(Modifier.size(16.dp)) {
                                    val u = size.width / 16f
                                    drawPath(Path().apply {
                                        moveTo(2f * u, 14f * u)
                                        lineTo(3.2f * u, 10.1f * u)
                                        lineTo(11.8f * u, 1.5f * u)
                                        lineTo(14.5f * u, 4.2f * u)
                                        lineTo(5.9f * u, 12.8f * u)
                                        close()
                                    }, penTint, style = Stroke(1.4.dp.toPx(), cap = StrokeCap.Round))
                                    drawLine(penTint, Offset(10.1f * u, 3.2f * u), Offset(12.8f * u, 5.9f * u),
                                        1.4.dp.toPx(), StrokeCap.Round)
                                }
                            }
                        }
                        if (expanded && sessions.isNotEmpty()) {
                            Box(Modifier.fillMaxWidth().padding(top = 2.dp, bottom = 6.dp)) {
                                Column(
                                    Modifier.fillMaxWidth().padding(start = treeAxis + SidebarTreeGap),
                                    verticalArrangement = Arrangement.spacedBy(2.dp)
                                ) {
                                    sessions.forEach { session ->
                                        SidebarConversationRow(model, session,
                                            selected = model.selection.conversation == session.id,
                                            open = { open(member.id, session.id) })
                                    }
                                }
                                // 1dp guide centered under the avatar; it spans just the visible shortcuts.
                                Box(Modifier.matchParentSize()) {
                                    Box(Modifier.offset(x = treeAxis - 0.5.dp).width(1.dp)
                                        .fillMaxHeight().background(treeColor)
                                        .testTag("member-tree-${member.id}"))
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun DraftPreview(model: AppModel, text: String, compact: Boolean) {
    val prefixColor = linear.draftPrefix
    Text(
        buildAnnotatedString {
            withStyle(SpanStyle(color = prefixColor, fontWeight = FontWeight(550))) {
                append(model.t("[草稿]", "[Draft]"))
            }
            append(" ")
            append(text.trim().lineSequence().joinToString(" ") { it.trim() })
        },
        style = if (compact) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.labelSmall,
        color = linear.secondary, fontWeight = FontWeight.Normal,
        maxLines = 1, overflow = TextOverflow.Ellipsis
    )
}

@Composable
private fun SidebarConversationRow(model: AppModel, session: Conversation, selected: Boolean, open: () -> Unit) {
    val state = sidebarRingState(session, model.workspace)
    val emphasized = selected || state != SessionRingState.CompletedRead
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(LinearTokens.md)
            .background(if (selected) linear.selectionBg else Color.Transparent)
            .testTag("conversation-row-${session.id}").clickable(onClick = open)
            .padding(start = 8.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Column(Modifier.weight(1f).padding(vertical = 4.dp)) {
            val draft = model.composerText(Selection(session.botId, session.id))
            if (draft.isNotBlank()) DraftPreview(model, draft, compact = true)
            else Text(sessionTitle(model, session), maxLines = 1, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.bodyMedium.copy(
                    fontWeight = if (emphasized) FontWeight.Medium else FontWeight.Normal
                ), color = if (emphasized) linear.ink else linear.secondary)
            val origin = model.workspace.bots.firstOrNull { it.id == session.sourceBotId }?.let(model::memberName)
            val source = listOfNotNull(sourceLabel(model, session),
                origin?.let { model.t("来自 $it", "From $it") }).joinToString(" · ")
            if (source.isNotBlank()) {
                Text(source, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.labelSmall, color = linear.secondary)
            }
        }
        Box(Modifier.size(SidebarSlot).testTag("sidebar-status-slot-${session.id}"),
            contentAlignment = Alignment.Center) {
            if (state != SessionRingState.CompletedRead) {
                SidebarStatusGlyph(model, state, Modifier.testTag("session-ring-${session.id}"))
            }
        }
    }
}

@Composable
private fun ConversationRow(
    model: AppModel, session: Conversation, selected: Boolean, open: () -> Unit,
    read: (() -> Unit)?, delete: (() -> Unit)?, manage: Boolean = false, compact: Boolean = false
) {
    Column(
        Modifier.fillMaxWidth()
            .clip(LinearTokens.sm)
            .background(if (selected) linear.selectionBg else Color.Transparent)
            .testTag("conversation-row-${session.id}")
            .clickable(onClick = open)
            .padding(
                start = 10.dp,
                end = if (delete != null) 2.dp else 10.dp,
                top = if (compact) 4.dp else 6.dp,
                bottom = if (compact) 4.dp else 6.dp
            )
    ) {
        Row(
            Modifier.heightIn(min = if (compact) 30.dp else 38.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp)
        ) {
            SessionStatusRing(model, session)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                    Text(
                        sessionTitle(model, session), Modifier.weight(1f, fill = false),
                        maxLines = 1, overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.bodyMedium.copy(
                            fontWeight = when {
                                session.unread -> FontWeight.SemiBold
                                selected -> FontWeight.Medium
                                else -> FontWeight.Normal
                            }
                        ),
                        color = if (selected || session.unread) linear.ink else linear.muted
                    )
                    ConnectorSource(model, session)
                }
                val summary = session.preview.ifBlank { session.realMessages.lastOrNull()?.text.orEmpty() }.trim()
                val source = model.workspace.bots.firstOrNull { it.id == session.sourceBotId }?.let(model::memberName)
                val draft = model.composerText(Selection(session.botId, session.id))
                if (draft.isNotBlank()) {
                    DraftPreview(model, draft, compact = false)
                } else if (source != null) {
                    Text(
                        model.t("来自 $source", "From $source"),
                        maxLines = 1, overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall, color = linear.secondary
                    )
                } else if (summary.isNotBlank()) {
                    Text(
                        summary,
                        maxLines = 1, overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall, color = linear.secondary
                    )
                }
            }
            if (delete != null) {
                IconButton(
                    onClick = delete, enabled = !model.busy,
                    modifier = Modifier.size(48.dp).testTag("session-delete-${session.id}").semantics {
                        contentDescription = model.t("删除会话", "Delete conversation") + " · " + sessionTitle(model, session)
                    }
                ) {
                    Icon(painterResource(R.drawable.ic_delete_conversation), contentDescription = null, tint = linear.secondary)
                }
            }
        }
        if (read != null || manage) FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            val actionPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp)
            if (read != null && session.unread) {
                LinearTextButton(read, enabled = !model.busy, contentPadding = actionPadding) {
                    Text(model.t("已读", "Mark read"), style = MaterialTheme.typography.labelSmall)
                }
            }
            if (manage && session.connectorKind.isNotEmpty() && session.closedAt.isEmpty()) {
                LinearTextButton(
                    onClick = { model.closeSessionTab(Selection(session.botId, session.id)) },
                    enabled = !model.busy, contentPadding = actionPadding,
                    modifier = Modifier.testTag("close-session-${session.id}")
                ) { Text(model.t("关闭会话", "Close conversation"), style = MaterialTheme.typography.labelSmall) }
            }
            if (manage && session.needsYou) {
                LinearTextButton(
                    onClick = { model.resetConversation(session.id, clearNeeds = true) },
                    enabled = !model.busy, contentPadding = actionPadding
                ) { Text(model.t("标记已处理", "Mark handled"), style = MaterialTheme.typography.labelSmall) }
            }
        }
    }
}

internal fun sessionTitle(model: AppModel, s: Conversation) =
    if (s.title.isBlank() || s.title in listOf("新会话", "当前会话", "New conversation")) model.t("新会话", "New conversation") else s.title

@Composable
private fun Chat(
    model: AppModel, member: Bot, conversation: Conversation?, wide: Boolean, onBack: (() -> Unit)?,
    onDetails: () -> Unit, details: Boolean, input: String, updateDraft: (String, String) -> Unit,
    submitDraft: (String, String, Boolean) -> Unit, profileVisible: Boolean
) {
    val hasDraft = model.hasDraftContent(model.selection)
    val pending = model.activeSessionDraft != null || model.pendingNewChat(member.id) == model.selection
    val drafts = model.drafts(conversation?.id.orEmpty())
    val list = key(conversation?.id) { rememberLazyListState() }
    val scope = rememberCoroutineScope()
    var highlighted by remember(conversation?.id) { mutableStateOf<String?>(null) }
    val highlightPulse = remember(conversation?.id) { Animatable(1f) }
    LaunchedEffect(highlighted) {
        highlightPulse.snapTo(1f)
        if (highlighted != null) {
            repeat(2) {
                highlightPulse.animateTo(0.55f, tween(300))
                highlightPulse.animateTo(1f, tween(300))
            }
        }
    }
    val live = conversation?.id?.let(model.liveChatStreams::message)
    val messages = chatTimeline(conversation?.messages.orEmpty(), live)
    val tasksById = remember(model.workspace.workers) { model.workspace.workers.associateBy { it.id } }
    val workerRows = remember(conversation, tasksById) { conversation?.workerRows(tasksById).orEmpty() }
    val linkedWorkerIds = messages.flatMapTo(mutableSetOf()) { it.linkedWorkerIds }
    // A pending decision may already show this device and task. Keep rows with any extra progress or errors.
    messages.forEach { message ->
        if (!message.pendingWorkerDecision) return@forEach
        val decision = message.question_card?.worker_decision ?: return@forEach
        val worker = workerRows[decision.worker_id] ?: return@forEach
        val task = tasksById[worker.id] ?: return@forEach
        if (worker.status == "waiting_user" && worker.summary.isBlank() && worker.error.isBlank() &&
            task.node_id == decision.node_id && task.task == decision.title && task.log_summary.isBlank()
        ) linkedWorkerIds += worker.id
    }
    val unlinkedWorkers = workerRows.values.filterNot { it.id in linkedWorkerIds }
    val observedTurn = conversation?.id?.let { model.liveChatStreams.entries[it] }
        ?.takeUnless { it.ended }?.stream?.turnId
    val thinking = (observedTurn ?: conversation?.activeTurnId)?.let { turn ->
        messages.none { it.role == "assistant" && !it.isApproval && it.turnId == turn && it.text.isNotBlank() }
    } == true
    val bottomIndex = messages.size + unlinkedWorkers.size + if (thinking) 1 else 0
    val searchTarget = model.searchMessageTarget?.takeIf { it.sessionId == conversation?.id }
    val searchIndex = searchTarget?.let { target -> messages.indexOfFirst { it.id == target.messageId } } ?: -1
    var followBottom by remember(conversation?.id) { mutableStateOf(searchTarget == null) }
    LaunchedEffect(searchTarget, searchIndex) {
        if (searchTarget != null && searchIndex >= 0) {
            followBottom = false
            list.animateScrollToItem(searchIndex)
            highlighted = searchTarget.messageId
            delay(1800)
            if (highlighted == searchTarget.messageId) highlighted = null
            model.consumeSearchMessageTarget(searchTarget)
        }
    }
    LaunchedEffect(list, conversation?.id) {
        list.interactionSource.interactions.collect {
            when (it) {
                is DragInteraction.Start -> followBottom = false
                is DragInteraction.Stop, is DragInteraction.Cancel -> followBottom = !list.canScrollForward
            }
        }
    }
    LaunchedEffect(list, conversation?.id) {
        snapshotFlow { list.canScrollForward }.collect { if (!it && model.searchMessageTarget == null) followBottom = true }
    }
    val latestBottomIndex by rememberUpdatedState(bottomIndex)
    val latestStreamText by rememberUpdatedState(live?.text)
    LaunchedEffect(list, conversation?.id) {
        // A keyboard resize and a burst of stream events can land together.
        // Merge them without restarting the window on every token.
        snapshotFlow { Triple(latestBottomIndex, latestStreamText, list.layoutInfo.viewportSize) }
            .conflate().collect {
                delay(100)
                val lastIndex = latestBottomIndex
                if (followBottom && lastIndex > 0 && list.canScrollForward &&
                    list.layoutInfo.totalItemsCount == lastIndex + 1 &&
                    model.searchMessageTarget?.sessionId != conversation?.id) {
                    list.requestScrollToItem(lastIndex)
                }
            }
    }
    Column(Modifier.fillMaxSize().background(linear.canvas)) {
        if (!wide) MemberTopBar(
            title = {
                val source = conversation?.let { sourceLabel(model, it) }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                    Text(
                        model.memberName(member),
                        Modifier.weight(1f, fill = false),
                        style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold),
                        maxLines = 1, overflow = TextOverflow.Ellipsis
                    )
                    source?.let { LinearStatus(it) }
                }
            },
            wide = false,
            navigationIcon = {
                if (onBack != null) LinearIconAction("‹", model.t("返回列表", "Back to list"), onBack)
            },
            actions = {
                if (pending && hasDraft) {
                    LinearIconAction("×", model.t("关闭草稿", "Close draft"), { model.closeSessionTab(model.selection) })
                }
                LinearIconAction(
                    glyph = "+",
                    description = model.t("新建会话", "New conversation"),
                    onClick = model::addConversation
                )
                LinearTextButton(onClick = onDetails, contentPadding = PaddingValues(horizontal = 6.dp, vertical = 4.dp)) {
                    Text(if (details) model.t("收起", "Close") else model.t("详情", "Details"), style = MaterialTheme.typography.bodySmall)
                }
                NotificationBell(model)
            }
        )
        if (conversation == null) {
            CenteredEmptyContent(Modifier.weight(1f).testTag("chat-empty-guide"), contentTag = "chat-empty-guide-content") {
                val name = model.memberName(member)
                Text(
                    model.t("和 $name 开始对话", "Start a conversation with $name"),
                    style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center
                )
                Box(Modifier.testTag("chat-guide-avatar")) {
                    Avatar(model, name, member.avatarId, member.avatar_file_id, member.avatar_filename, size = 56.dp)
                }
                Text(
                    model.t("告诉派派你想完成什么，开始协作。", "Tell your Pai your goal and start collaborating."),
                    color = linear.secondary, style = MaterialTheme.typography.bodySmall,
                    textAlign = TextAlign.Center, modifier = Modifier.widthIn(max = 340.dp)
                )
                LinearPrimaryButton(
                    onClick = model::addConversation,
                    modifier = Modifier.testTag("guide-new-chat")
                ) {
                    Text(model.t("新建会话", "New chat"), color = if (model.busy) linear.weak else Color.White)
                }
            }
            return@Column
        }
        if (messages.isEmpty() && unlinkedWorkers.isEmpty() && !thinking) {
            EmptyState(model.t("开启新对话", "Start a conversation"), Modifier.weight(1f).testTag("chat-history-empty"))
        } else {
            LazyColumn(
                Modifier.weight(1f).fillMaxWidth().testTag("chat-history"),
                state = list,
                contentPadding = PaddingValues(
                    horizontal = if (wide) 24.dp else 14.dp,
                    vertical = if (wide) 20.dp else 16.dp
                ),
                verticalArrangement = Arrangement.spacedBy(16.dp),
                horizontalAlignment = Alignment.CenterHorizontally
            ) {
                itemsIndexed(messages, key = { index, message -> message.id.ifBlank { "local-$index" } }) { _, message ->
                    Box(Modifier.widthIn(max = 756.dp).fillMaxWidth()) {
                        if (message.role == "system") {
                            Row(
                                Modifier.fillMaxWidth().testTag("system-message"),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp)
                            ) {
                                HorizontalDivider(Modifier.weight(1f), color = linear.border)
                                Text(
                                    message.text, color = linear.secondary,
                                    style = MaterialTheme.typography.labelSmall, textAlign = TextAlign.Center
                                )
                                HorizontalDivider(Modifier.weight(1f), color = linear.border)
                            }
                            return@Box
                        }
                        val user = message.role == "user"
                        val active = conversation.pendingConfirmation(message)
                        message.question_card?.collaboration?.let { embedded ->
                            val current = model.workspace.collaborations.firstOrNull { it.id == embedded.id } ?: embedded
                            Column(Modifier.padding(start = 36.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Surface(
                                    border = if (highlighted == message.id) BorderStroke(1.5.dp, linear.link.copy(alpha = highlightPulse.value)) else null,
                                    shape = LinearTokens.md, color = Color.Transparent,
                                    modifier = Modifier.testTag(if (highlighted == message.id) "search-message-highlight-${message.id}" else "message-${message.id}")
                                ) {
                                    CollaborationCard(model, current)
                                }
                                MessageTimestamp(message.id, message.createdAt)
                            }
                            return@Box
                        }
                        val messageTag = if (highlighted == message.id) "search-message-highlight-${message.id}" else "message-${message.id}"
                        if (user) {
                            // Skiff Web user bubble: right-aligned soft surface + hairline border.
                            Column(
                                Modifier.fillMaxWidth().padding(start = 16.dp),
                                horizontalAlignment = Alignment.End,
                                verticalArrangement = Arrangement.spacedBy(4.dp)
                            ) {
                                message.source?.label(model.display.english())?.let { src ->
                                    Text(src, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                                }
                                Surface(
                                    shape = LinearTokens.lg,
                                    color = linear.panel,
                                    border = if (highlighted == message.id) BorderStroke(1.5.dp, linear.link.copy(alpha = highlightPulse.value))
                                    else BorderStroke(1.dp, linear.hairline),
                                    tonalElevation = 0.dp,
                                    modifier = Modifier.widthIn(max = if (wide) 580.dp else 320.dp).testTag(messageTag)
                                ) {
                                    Column(
                                        Modifier.padding(horizontal = 12.dp, vertical = 9.dp),
                                        verticalArrangement = Arrangement.spacedBy(6.dp)
                                    ) {
                                        if (message.text.isNotBlank()) SharedMarkdown(message.text)
                                        MessageAttachments(model, conversation.id, message.attachments)
                                        message.localFiles.forEach { DeviceFileChip(model, it) }
                                        MessageStatusFooter(model, conversation, message, user = true)
                                    }
                                }
                                MessageTimestamp(message.id, message.createdAt)
                            }
                        } else {
                            val workerOnly = message.isWorkerOnly
                            // Pure device activity attaches to the reading flow without a second Pai header.
                            Row(
                                Modifier.fillMaxWidth()
                                    .then(
                                        if (highlighted == message.id) Modifier.clip(LinearTokens.md)
                                            .border(1.5.dp, linear.link.copy(alpha = highlightPulse.value), LinearTokens.md)
                                            .padding(8.dp)
                                        else Modifier
                                    )
                                    .testTag(messageTag),
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                                verticalAlignment = Alignment.Top
                            ) {
                                if (workerOnly) Spacer(Modifier.width(26.dp))
                                else Avatar(model, member.name, member.avatarId, member.avatar_file_id, member.avatar_filename, size = 26.dp)
                                AssistantMessageContent(message, Modifier.weight(1f)) {
                                    if (!workerOnly) Text(
                                        model.memberName(member),
                                        style = MaterialTheme.typography.titleSmall,
                                        color = linear.ink
                                    )
                                    if (!message.isApproval && message.text.isNotBlank()) SharedMarkdown(message.text)
                                    MessageAttachments(model, conversation.id, message.attachments)
                                    message.localFiles.forEach { DeviceFileChip(model, it) }
                                    MessageStatusFooter(model, conversation, message, user = false)
                                    message.question_card?.let { card ->
                                        when {
                                            message.isApproval -> ApprovalCard(model, conversation.id, message, card)
                                            card.workspace_action != null -> WorkspaceActionCard(
                                                model = model,
                                                sessionId = conversation.id,
                                                card = card,
                                                action = card.workspace_action,
                                                canSubmit = message.pendingWorkspaceAction && !model.isGenerating(conversation),
                                                status = message.card_status
                                            )
                                            card.kind == "worker-decision" -> card.worker_decision?.let { decision ->
                                                WorkerDecisionCard(model, conversation.id, message, decision, message.pendingWorkerDecision, message.card_status)
                                            } ?: LinearStatus(cardStatusText(model, "expired"))
                                            card.kind == "project-relation" -> ProjectRelationCard(
                                                model, conversation.id, card, active, message.card_status, message
                                            )
                                            else -> LegacyProjectCard(model, conversation.id, message, card, active, message.card_status)
                                        }
                                    }
                                    message.execution_route?.let { route ->
                                        ConversationExecutionCard(model, conversation.id, message, route, active, message.card_status)
                                    }
                                    message.item_id?.let { itemId ->
                                        val item = model.workspace.items.find { it.id == itemId }
                                        if (item != null) DecisionCard(model, item, message, conversation.pendingItem(message, item), message.card_status)
                                        else LinearStatus(cardStatusText(model, message.card_status ?: "expired"))
                                    }
                                    message.linkedWorkerIds.mapNotNull(workerRows::get).forEach { worker ->
                                        WorkerProgressCard(model, worker)
                                    }
                                    message.created_project_id?.takeIf { id -> model.workspace.projects.any { it.id == id } }?.let { id ->
                                        LinearSecondaryButton(onClick = { model.openProject(id, "project") }) {
                                            Text(model.t("打开项目", "Open project"))
                                        }
                                    }
                                    message.created_group_id?.takeIf { id -> model.workspace.groups.any { it.id == id } }?.let { id ->
                                        LinearSecondaryButton(onClick = { model.openProject(id, "project_group") }) {
                                            Text(model.t("打开项目组", "Open project group"))
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
                items(unlinkedWorkers, key = { "worker-${it.id}" }) { worker ->
                    Column(Modifier.widthIn(max = 756.dp).fillMaxWidth().padding(start = 36.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        WorkerProgressCard(model, worker)
                        MessageTimestamp("worker-${worker.id}", worker.updated_at)
                    }
                }
                if (thinking) item(key = "chat-thinking") {
                    Row(
                        Modifier.widthIn(max = 756.dp).fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        Avatar(model, member.name, member.avatarId, member.avatar_file_id, member.avatar_filename, size = 28.dp)
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(model.memberName(member), color = linear.ink,
                                style = MaterialTheme.typography.bodySmall.copy(fontWeight = FontWeight.SemiBold))
                            ChatThinkingLabel(model.t("正在思考", "Thinking"))
                        }
                    }
                }
                item(key = "chat-bottom") { Spacer(Modifier.height(2.dp)) }
            }
        }
        ChatComposer(model, conversation, input, { updateDraft(conversation.id, it) }, drafts, focusCard = { messageId ->
            val index = messages.indexOfFirst { it.id == messageId }
            if (index >= 0) scope.launch {
                followBottom = false
                list.animateScrollToItem(index)
                highlighted = messageId
                delay(1400)
                if (highlighted == messageId) highlighted = null
            }
        }) { interrupt ->
            submitDraft(conversation.id, input, interrupt)
        }
    }
}

@Composable
private fun AssistantMessageContent(message: Message, modifier: Modifier, body: @Composable ColumnScope.() -> Unit) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Column(Modifier.testTag("message-body-${message.id}"),
            verticalArrangement = Arrangement.spacedBy(if (message.isWorkerOnly) 5.dp else 7.dp),
            content = body)
        MessageTimestamp(message.id, message.createdAt)
    }
}

private val messageClock = DateTimeFormatter.ofPattern("HH:mm", Locale.ROOT)

internal fun messageTime(value: String, zone: ZoneId = ZoneId.systemDefault()): String? {
    if (value.isBlank()) return null
    return runCatching { messageClock.format(Instant.parse(value).atZone(zone)) }.getOrNull()
}

@Composable
private fun MessageTimestamp(id: String, value: String) {
    val time = remember(value) { messageTime(value) } ?: return
    Text(time, Modifier.testTag("message-time-$id"), color = linear.weak, maxLines = 1,
        style = MaterialTheme.typography.bodySmall.copy(fontSize = 11.sp, lineHeight = 14.sp, fontFeatureSettings = "tnum"))
}

@Composable
private fun MessageStatusFooter(model: AppModel, conversation: Conversation, message: Message, user: Boolean) {
    if (message.status == "failed") {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(model.t("发送失败", "Send failed"), color = linear.danger, style = MaterialTheme.typography.labelMedium)
            if (message.error.isNotBlank()) Text(message.error, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
            if (message.canRetryDelivery) {
                LinearSecondaryButton(
                    onClick = { model.retryMessage(conversation.id, message.id) },
                    modifier = Modifier.testTag("retry-${message.id}"),
                    enabled = !model.isGenerating(conversation) && message.id.isNotBlank()
                ) { Text(model.t("重试", "Retry")) }
            }
        }
    } else if (user && message.status == "queued") {
        val enabled = message.id !in model.chatControlsInFlight
        FlowRow(
            Modifier.testTag("queued-${message.id}"),
            horizontalArrangement = Arrangement.spacedBy(10.dp),
            itemVerticalAlignment = Alignment.CenterVertically
        ) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                val tint = linear.secondary
                Canvas(Modifier.size(14.dp)) {
                    val stroke = 1.4.dp.toPx()
                    drawCircle(tint, size.minDimension / 2 - stroke, style = Stroke(stroke))
                    drawLine(tint, center, Offset(center.x, size.height * 0.28f), stroke, StrokeCap.Round)
                    drawLine(tint, center, Offset(size.width * 0.66f, size.height * 0.6f), stroke, StrokeCap.Round)
                }
                Text(model.t("排队中", "Queued"), style = MaterialTheme.typography.bodySmall, color = tint)
            }
            if (message.canManageQueue) Row {
                LinearTextButton(
                    onClick = { model.interruptQueuedMessage(conversation.id, message.id) },
                    enabled = enabled, modifier = Modifier.testTag("queue-send-now-${message.id}"),
                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp),
                    colors = ButtonDefaults.textButtonColors(contentColor = linear.link, disabledContentColor = linear.weak)
                ) { Text(model.t("立即发送", "Send now")) }
                LinearTextButton(
                    onClick = { model.cancelQueuedMessage(conversation.id, message.id) },
                    enabled = enabled, modifier = Modifier.testTag("queue-cancel-${message.id}"),
                    contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp)
                ) { Text(model.t("取消", "Cancel")) }
            }
        }
    } else if (message.status == "sending") {
        Text(model.t("发送中", "Sending"), color = linear.secondary, style = MaterialTheme.typography.bodySmall)
    }
    if (!user && message.interrupted) {
        Text(model.t("已停止", "Stopped"), Modifier.testTag("stopped-${message.id}"),
            color = linear.secondary, style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
private fun MemberDetails(
    model: AppModel, member: Bot, deleteMember: () -> Unit,
    removeSession: (Conversation) -> Unit, close: () -> Unit, select: (String) -> Unit,
    showHeader: Boolean = true, onInfoVisibility: (Boolean) -> Unit = {}
) {
    var info by rememberSaveable(member.id) { mutableStateOf(false) }
    DisposableEffect(info, member.id) {
        onInfoVisibility(info)
        onDispose { onInfoVisibility(false) }
    }
    var addSkill by remember(member.id) { mutableStateOf(false) }
    val (conversationScroll, infoScroll) = key(member.id) { rememberScrollState() to rememberScrollState() }
    Column(
        Modifier.fillMaxSize().background(linear.floating).testTag("member-details"),
        verticalArrangement = Arrangement.spacedBy(0.dp)
    ) {
        if (showHeader) {
            Box(Modifier.padding(horizontal = 14.dp, vertical = 10.dp)) {
                Heading(model.memberName(member)) {
                    LinearTextButton(onClick = close, contentPadding = PaddingValues(horizontal = 6.dp)) {
                        Text(model.t("收起", "Close"))
                    }
                }
            }
        }
        LinearUnderlineTabs(
            tabs = listOf(model.t("会话", "Conversations"), model.t("信息", "Info")),
            selectedIndex = if (info) 1 else 0,
            onSelect = { info = it == 1 },
            modifier = Modifier.testTag("member-details-top-bar"),
            height = 46.dp
        )
        val sessions = model.conversationRows(member.id)
        if (!info && sessions.isEmpty()) {
            EmptyState(model.t("暂无会话", "No conversations"), Modifier.weight(1f).testTag("member-history-empty"))
        } else {
            Column(
                Modifier.fillMaxWidth().weight(1f)
                    .verticalScroll(if (info) infoScroll else conversationScroll)
                    .padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(if (info) 14.dp else 4.dp)
            ) {
                if (!info) {
                    sessions.forEach { session ->
                        val local = model.sessionDraft(Selection(member.id, session.id)) != null
                        ConversationRow(
                            model, session, session.id == model.selection.conversation,
                            { select(session.id) },
                            if (local) null else ({ model.markRead(session.id) }),
                            if (local) null else ({ removeSession(session) }),
                            manage = !local
                        )
                    }
                } else {
                    MemberProfileFields(model, member, deleteMember)
                    HorizontalDivider(color = linear.border)
                    MemberConnectors(model, member)
                    HorizontalDivider(color = linear.border)
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Heading(model.t("技能", "Skills")) {
                            LinearIconAction(
                                glyph = "+",
                                description = model.t("添加技能", "Add skills"),
                                onClick = { addSkill = true },
                                enabled = !model.busy,
                                modifier = Modifier.size(34.dp).testTag("add-member-skills")
                            )
                        }
                        val rows = model.workspace.userSkills.filter { it.id in member.skills }
                        if (rows.isEmpty()) SectionEmptyState(model.t("暂无技能", "No skills"))
                        rows.forEach { skill ->
                            Row(
                                Modifier.fillMaxWidth().padding(vertical = 2.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Text(skill.name, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = linear.ink)
                                LinearTextButton(
                                    onClick = { model.removeBotSkill(member.id, skill.id) },
                                    modifier = Modifier.testTag("unmount-skill-${skill.id}"),
                                    enabled = !model.busy,
                                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp)
                                ) { Text(model.t("移除", "Remove"), style = MaterialTheme.typography.labelSmall) }
                            }
                        }
                    }
                    HorizontalDivider(color = linear.border)
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Heading(model.t("参与的项目", "Projects"))
                        if (member.project_relations.isEmpty()) SectionEmptyState(model.t("暂无关联项目", "No linked projects"))
                        member.project_relations.forEach { relation ->
                            Surface(
                                shape = LinearTokens.md, color = linear.panel, border = linearBorder, tonalElevation = 0.dp,
                                modifier = Modifier.fillMaxWidth().clickable { close(); model.openProject(relation.entity_id, relation.kind) }
                            ) {
                                Column(Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                        LinearStatus(relation.code)
                                        Text(
                                            relation.name, Modifier.weight(1f), maxLines = 1,
                                            overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall.copy(fontWeight = FontWeight.Medium)
                                        )
                                        LinearChevronRight(color = linear.secondary, size = 13.dp)
                                    }
                                    if (relation.relation_description.isNotBlank()) {
                                        Text(relation.relation_description, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    if (addSkill) AddMemberSkillsDialog(model, member) { addSkill = false }
}

@Composable
internal fun workspaceActionHeading(model: AppModel, card: QuestionCard, action: WorkspaceAction): String {
    val node = model.workspace.nodes.firstOrNull { n ->
        n.agents.any { it.id == action.target_id || "${n.node_id}:${it.engine}" == action.target_id }
    }
    val agent = node?.agents?.firstOrNull { it.id == action.target_id || "${node.node_id}:${it.engine}" == action.target_id }
    val skill = model.workspace.skills.firstOrNull { it.id == action.target_id }
    val sourceText = card.worker_decision?.summary?.ifBlank { card.description } ?: card.description
    val quoted = remember(sourceText) { Regex("「([^」]+)」").findAll(sourceText).map { it.groupValues[1] }.toList() }
    val target = when (action.action) {
        "disable_device_agent" -> listOfNotNull(
            node?.let(model::nodeDisplayName) ?: quoted.getOrNull(0),
            agent?.name?.ifBlank { agent.engine } ?: quoted.getOrNull(1)
        ).filter(String::isNotBlank).joinToString(" · ")
        else -> skill?.name?.ifBlank { null } ?: quoted.getOrNull(0).orEmpty()
    }
    val verb = when (action.action) {
        "update_skill" -> model.t("修改技能", "Update skill")
        "delete_skill" -> model.t("删除技能", "Delete skill")
        else -> model.t("关停设备智能体", "Disable device agent")
    }
    return if (target.isNotBlank()) "$verb · $target" else verb
}

@Composable
private fun ApprovalCard(model: AppModel, sessionId: String, message: Message, card: QuestionCard) {
    var now by remember(message.id) { mutableStateOf(Instant.now()) }
    LaunchedEffect(message.id, card.expires_at, message.card_status) {
        val deadline = card.deadline ?: return@LaunchedEffect
        if (!message.isPendingCard) return@LaunchedEffect
        delay((deadline.toEpochMilli() - System.currentTimeMillis()).coerceAtLeast(0) + 1)
        now = Instant.now()
        model.refreshApproval(sessionId, message)
    }
    val phase = message.approvalState(model.approvalsOnline && sessionId.isNotBlank(),
        message.id in model.approvalRequests, maxOf(now, Instant.now()))
    val operation = when (card.operation) {
        "command" -> model.t("执行命令", "Run command")
        "file" -> model.t("文件操作", "File access")
        "permissions" -> model.t("访问权限", "Permissions")
        "tool" -> model.t("调用工具", "Use tool")
        else -> null
    }
    val target = when (card.target) {
        "workspace" -> model.t("工作区", "Workspace")
        "network" -> model.t("网络", "Network")
        "external" -> model.t("外部资源", "External resources")
        "skiff" -> model.t("派派协作", "PaiCo")
        else -> null
    }
    val caption = when (phase) {
        ApprovalState.Pending -> null
        ApprovalState.Submitting -> model.t("正在提交…", "Submitting…")
        ApprovalState.Allowed -> model.t("已允许", "Allowed")
        ApprovalState.Denied -> model.t("已拒绝", "Denied")
        ApprovalState.Expired -> model.t("已超时，请重新发起申请", "Expired. Request permission again.")
        ApprovalState.Offline -> model.t("离线，连接后再试", "Offline. Reconnect to respond.")
        ApprovalState.Invalid -> model.t("申请无效，请重新发起", "Invalid request. Request permission again.")
    }
    Panel {
        Text(card.title.ifBlank { model.t("权限申请", "Permission request") }, style = MaterialTheme.typography.titleSmall)
        if (card.description.isNotBlank()) Text(card.description, style = MaterialTheme.typography.bodyMedium)
        val scope = listOfNotNull(operation, target).joinToString(" · ")
        if (scope.isNotEmpty()) Text(scope, color = linear.secondary, style = MaterialTheme.typography.labelMedium)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            LinearPrimaryButton(onClick = { model.answerApproval(sessionId, message, "allow") },
                enabled = phase == ApprovalState.Pending, modifier = Modifier.heightIn(min = 48.dp).testTag("approval-allow-${message.id}")) {
                Text(model.t("允许", "Allow"))
            }
            LinearSecondaryButton(onClick = { model.answerApproval(sessionId, message, "deny") },
                enabled = phase == ApprovalState.Pending, modifier = Modifier.heightIn(min = 48.dp).testTag("approval-deny-${message.id}")) {
                Text(model.t("拒绝", "Deny"))
            }
        }
        if (caption != null) Text(caption, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
private fun WorkspaceActionCard(
    model: AppModel, sessionId: String, card: QuestionCard, action: WorkspaceAction,
    canSubmit: Boolean, status: String?
) {
    val settledStatus = status?.takeUnless { it == "pending" }
    val scope = rememberCoroutineScope()
    var pending by remember(action.proposal_id) { mutableStateOf<String?>(null) }
    var error by remember(action.proposal_id) { mutableStateOf("") }
    val inFlight = pending != null || action.proposal_id in model.workspaceActionsInFlight
    val heading = workspaceActionHeading(model, card, action)
    val answer: (String) -> Unit = { choice ->
        if (!inFlight && settledStatus == null && canSubmit && !model.busy) {
            pending = choice
            error = ""
            scope.launch {
                try {
                    val failure = model.answerWorkspaceAction(sessionId, action.proposal_id, choice)
                    if (!failure.isNullOrBlank()) error = failure
                } finally {
                    pending = null
                }
            }
        }
    }
    Panel {
        Column(Modifier.fillMaxWidth().testTag("workspace-action-${action.proposal_id}"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                    itemVerticalAlignment = Alignment.CenterVertically
                ) {
                    Text(heading, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                    settledStatus?.let { LinearStatus(cardStatusText(model, it)) }
                }
                if (action.affected_members.isNotEmpty()) {
                    Text(
                        model.t("涉及的派派：", "Affected Pais: ") + action.affected_members.joinToString(model.t("、", ", ")),
                        style = MaterialTheme.typography.bodySmall,
                        color = linear.muted
                    )
                }
                if (settledStatus == null && action.action == "disable_device_agent") {
                    Text(
                        model.t("其他派派或定时任务可能无法再使用此智能体。", "Other Pais or scheduled tasks may lose access to this agent."),
                        style = MaterialTheme.typography.bodySmall,
                        color = linear.secondary
                    )
                }
                if (settledStatus == null && action.action == "delete_skill") {
                    Text(
                        model.t("将从所有派派移除，已开始的任务保留原版本。", "Removed from all Pais. Running tasks keep their version."),
                        style = MaterialTheme.typography.bodySmall,
                        color = linear.secondary
                    )
                }
            }
            if (settledStatus == null) {
                val buttonsEnabled = canSubmit && !model.busy && !inFlight
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    LinearPrimaryButton(
                        onClick = { answer("confirm") },
                        enabled = buttonsEnabled,
                        modifier = Modifier.testTag("workspace-action-confirm-${action.proposal_id}")
                    ) {
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (pending == "confirm") CircularProgressIndicator(Modifier.size(13.dp), strokeWidth = 1.6.dp, color = Color.White)
                            Text(model.t("确认", "Confirm"))
                        }
                    }
                    LinearSecondaryButton(
                        onClick = { answer("cancel") },
                        enabled = buttonsEnabled,
                        modifier = Modifier.testTag("workspace-action-cancel-${action.proposal_id}")
                    ) {
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (pending == "cancel") CircularProgressIndicator(Modifier.size(13.dp), strokeWidth = 1.6.dp, color = linear.secondary)
                            Text(model.t("取消", "Cancel"))
                        }
                    }
                }
                if (error.isNotBlank()) {
                    Text(
                        error,
                        color = linear.danger,
                        style = MaterialTheme.typography.bodySmall,
                        modifier = Modifier.testTag("workspace-action-error-${action.proposal_id}")
                    )
                }
            }
        }
    }
}

/** Keep short choices together, giving the leading action its own line on narrow cards. */
@Composable
private fun <T> MessageChoices(
    options: List<T>,
    compactLast: Boolean = false,
    content: @Composable (T, Modifier) -> Unit
) {
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        val scale = LocalDensity.current.fontScale.coerceAtLeast(1f)
        val columns = when {
            maxWidth >= 360.dp * scale -> 3
            maxWidth >= 184.dp * scale -> 2
            else -> 1
        }
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
            maxItemsInEachRow = columns
        ) {
            options.forEachIndexed { index, option ->
                val leading = index == 0 && options.size == 3 && columns == 2
                val modifier = when {
                    leading -> Modifier.fillMaxWidth()
                    compactLast && index == options.lastIndex && columns == 2 -> Modifier.widthIn(min = 80.dp)
                    else -> Modifier.weight(1f)
                }
                content(option, modifier.heightIn(min = 48.dp))
            }
        }
    }
}

private val messageButtonPadding = PaddingValues(horizontal = 8.dp, vertical = 6.dp)

@Composable
private fun WorkerDecisionCard(model: AppModel, sessionId: String, message: Message, decision: WorkerDecision, active: Boolean, status: String?) {
    val permission = decision.kind == "permission"
    var customInput by rememberSaveable(sessionId, decision.worker_id, decision.question_id) { mutableStateOf("") }
    val enabled = active && !model.busy
    Panel {
        Column(Modifier.fillMaxWidth().testTag("worker-decision-${decision.question_id}"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
                itemVerticalAlignment = Alignment.CenterVertically
            ) {
                val badge = if (active) {
                    if (permission) model.t("权限受阻", "Permission blocked") else model.t("需要决策", "Decision required")
                } else if (permission) model.t("设备权限", "Device permission") else model.t("决策", "Decision")
                Text(badge, style = MaterialTheme.typography.labelMedium,
                    color = if (!active) linear.secondary else if (permission) linear.warning else linear.link)
                val node = model.nodeDisplayName(decision.node_id, decision.node_name)
                if (!node.isNullOrBlank()) Text(node, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
            }
            if (decision.title.isNotBlank()) Text(decision.title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            if (decision.summary.isNotBlank() && decision.summary != decision.title) {
                Text(decision.summary, color = linear.muted, style = MaterialTheme.typography.bodyMedium)
            }
            if (permission && (decision.blocked_path != null || decision.guide != null)) {
                Surface(
                    Modifier.fillMaxWidth(), shape = LinearTokens.sm,
                    color = linear.warningSurface, border = BorderStroke(1.dp, linear.warningBorder), tonalElevation = 0.dp
                ) {
                    Column(Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        decision.blocked_path?.let {
                            Text(model.t("受阻路径", "Blocked path"), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
                            Text(it, style = LinearTokens.mono, color = linear.ink)
                        }
                        decision.guide?.let { Text(it, style = MaterialTheme.typography.labelSmall, color = linear.muted) }
                    }
                }
            }
            if (active) {
                if (decision.allow_custom_input) Field(
                    customInput, { customInput = it }, model.t("补充说明（选填）", "Additional note (optional)"),
                    enabled = enabled, modifier = Modifier.fillMaxWidth().testTag("worker-decision-input")
                )
                val options = decision.optionsWithCancellation(model.t("取消任务", "Cancel task"))
                MessageChoices(options) { option, slot ->
                    val submit = { model.submitWorkerDecision(sessionId, message, option.id, customInput) }
                    val modifier = slot.testTag("worker-decision-option-${option.id}")
                    val canSubmit = enabled && option.id.isNotBlank()
                    when (option.style) {
                        "primary" -> LinearPrimaryButton(submit, modifier, canSubmit, messageButtonPadding) {
                            Text(option.label, textAlign = TextAlign.Center)
                        }
                        "danger" -> LinearTextButton(
                            submit, modifier, canSubmit,
                            colors = ButtonDefaults.textButtonColors(contentColor = linear.danger, disabledContentColor = linear.weak),
                            contentPadding = messageButtonPadding
                        ) { Text(option.label, textAlign = TextAlign.Center) }
                        else -> LinearSecondaryButton(submit, modifier, canSubmit, messageButtonPadding) {
                            Text(option.label, textAlign = TextAlign.Center)
                        }
                    }
                }
            } else LinearStatus(cardStatusText(model, status?.takeUnless { it == "pending" } ?: "expired"))
        }
    }
}

@Composable
private fun ProjectRelationCard(
    model: AppModel, sessionId: String, card: QuestionCard, active: Boolean, status: String?, message: Message
) {
    val proposal = card.relation ?: return
    val possible = when (proposal.action) {
        "link_existing" -> listOf("link_existing", "create_and_link", "skip")
        "create_and_link" -> listOf("create_and_link", "skip")
        "unlink" -> listOf("unlink", "skip")
        else -> emptyList()
    }
    val serverChoices = card.fields.find { it.id == "choice" }?.options?.map { it.id }.orEmpty()
    val choices = possible.filter { serverChoices.isEmpty() || it in serverChoices }
    Panel {
        val heading = model.t("确认项目关系", "Confirm project relationship")
        if (message.text.trim().trimEnd('.', '。') != heading) {
            Text(heading, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
        }
        if (proposal.code.isNotBlank() || proposal.existing_name.isNotBlank()) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (proposal.code.isNotBlank()) LinearStatus(proposal.code)
                Text(proposal.existing_name, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
            }
        }
        if (proposal.relation_description.isNotBlank()) Text(proposal.relation_description, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
        if ("create_and_link" in choices && proposal.name.isNotBlank()) Text(model.t("拟新建：", "New project: ") + proposal.name, style = MaterialTheme.typography.bodySmall)
        if (!active) LinearStatus(cardStatusText(model, status))
        else MessageChoices(choices, compactLast = choices.lastOrNull() == "skip") { choice, slot ->
            val label = when (choice) {
                "link_existing" -> model.t("关联到已有项目", "Link existing project")
                "create_and_link" -> model.t("新建并关联", "Create and link")
                "unlink" -> model.t("解除关联", "Unlink")
                else -> if (proposal.action == "unlink") model.t("取消", "Cancel") else model.t("暂不关联", "Skip")
            }
            val submit = { model.confirmProjectRelation(sessionId, message, choice) }
            when (choice) {
                choices.first() -> LinearPrimaryButton(submit, slot, !model.busy, messageButtonPadding) {
                    Text(label, textAlign = TextAlign.Center)
                }
                "skip" -> LinearTextButton(submit, slot, !model.busy, contentPadding = messageButtonPadding) {
                    Text(label, textAlign = TextAlign.Center)
                }
                else -> LinearSecondaryButton(submit, slot, !model.busy, messageButtonPadding) {
                    Text(label, textAlign = TextAlign.Center)
                }
            }
        }
    }
}

@Composable
private fun LegacyProjectCard(model: AppModel, sessionId: String, message: Message, card: QuestionCard, active: Boolean, status: String?) {
    if (card.kind !in setOf("project-bootstrap", "group-bootstrap")) return
    val group = card.kind == "group-bootstrap"
    var name by remember(card) { mutableStateOf(card.name) }
    var description by remember(card) { mutableStateOf(card.description) }
    var projectIds by remember(card) { mutableStateOf(card.fields.find { it.id == "project_ids" }?.default.orEmpty().toSet()) }
    Panel {
        Text(
            if (group) model.t("确认创建项目组", "Confirm new project group") else model.t("确认创建项目", "Confirm new project"),
            style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold
        )
        if (!active || !group) {
            Text(card.name)
            LinearStatus(cardStatusText(model, status))
        } else {
            Field(name, { name = it }, model.t("名称", "Name"), enabled = !model.busy)
            Field(description, { description = it }, model.t("描述", "Description"), 3, enabled = !model.busy)
            if (group) model.workspace.standaloneProjects.forEach { project ->
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Checkbox(
                        project.id in projectIds,
                        { checked -> projectIds = if (checked) projectIds + project.id else projectIds - project.id },
                        enabled = !model.busy
                    )
                    Text(project.name)
                }
            }
            LinearPrimaryButton(onClick = {
                val payload = json("name" to name.trim(), "description" to description.trim())
                if (group) payload.add("project_ids", gson.toJsonTree(projectIds))
                model.answerQuestion(sessionId, message, payload)
            }, enabled = !model.busy && (name.isNotBlank() || group && projectIds.isNotEmpty())) { Text(model.t("确认创建", "Confirm creation")) }
            LinearTextButton(onClick = { model.cancelQuestion(sessionId, message) }, enabled = !model.busy) { Text(model.t("取消", "Cancel")) }
        }
    }
}

@Composable
private fun ConversationExecutionCard(model: AppModel, sessionId: String, message: Message, route: ExecutionRoute, active: Boolean, status: String?) {
    var nodeId by remember(route) { mutableStateOf(route.node_id.orEmpty()) }
    var path by remember(route) { mutableStateOf("") }
    val nodes = route.options.orEmpty().filter { it.online }.map { option ->
        option.id to (model.nodeDisplayName(option.id, option.name).orEmpty() + if (option.recommended) model.t("（推荐）", " (recommended)") else "")
    }
    val candidates = if (route.status == "ready" && route.node_id != null && nodes.none { it.first == route.node_id })
        listOf(route.node_id to (model.nodeDisplayName(route.node_id, route.node_name) ?: route.node_id)) + nodes else nodes
    Panel {
        Text(model.t("确认执行设备", "Confirm device"), style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
        if (!active) {
            model.nodeDisplayName(route.node_id, route.node_name)?.let { Text(it) }
            LinearStatus(cardStatusText(model, status))
        } else {
            if (candidates.size == 1 && candidates.single().first == nodeId) Text(candidates.single().second)
            else if (candidates.isEmpty()) Text(model.t("暂无可用设备", "No available devices"), color = linear.danger)
            else Choice(model.t("设备", "Device"), nodeId, candidates, { nodeId = it; path = "" }, enabled = !model.busy)
            if (nodeId.isNotBlank() && nodeId !in setOf("cloud", "node-cloud")) {
                Field(path, { path = it }, model.t("执行目录（选填）", "Execution directory (optional)"), enabled = !model.busy)
            }
            if (route.status in setOf("agent_unavailable", "node_offline")) {
                LinearTextButton(onClick = { model.page = Page.Nodes }) { Text(model.t("检查设备", "Check devices")) }
            }
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                LinearPrimaryButton(onClick = {
                    model.confirmExecution(sessionId, message, ExecutionConfirmation(nodeId, localPath = path.trim().ifBlank { null }))
                }, enabled = !model.busy && candidates.any { it.first == nodeId }) { Text(model.t("确认执行", "Confirm execution")) }
                LinearTextButton(onClick = { model.cancelExecution(sessionId, message) }, enabled = !model.busy) { Text(model.t("取消", "Cancel")) }
            }
        }
    }
}

@Composable
private fun DecisionCard(model: AppModel, item: WorkItem, message: Message, active: Boolean, status: String?) {
    var decision by remember(item.id, item.decision) { mutableStateOf(item.decision) }
    Panel {
        Text(item.title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
        if (item.description.isNotBlank()) Text(item.description, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
        if (active && item.status in setOf("needs-you", "blocked")) {
            val card = item.question_card
            if (card != null && card.fields.isNotEmpty()) {
                val answers = remember(item.id, card) {
                    mutableStateMapOf<String, List<String>>().apply { card.fields.forEach { put(it.id, it.default) } }
                }
                val custom = remember(item.id, card) { mutableStateMapOf<String, String>() }
                if (card.title.isNotBlank() && card.title != item.title) Text(card.title, fontWeight = FontWeight.Medium)
                if (card.description.isNotBlank() && card.description != item.description) Text(card.description, style = MaterialTheme.typography.bodySmall)
                card.fields.forEach { field ->
                    Text(field.label, style = MaterialTheme.typography.labelMedium)
                    field.options.forEach { option ->
                        val selected = option.id in answers[field.id].orEmpty()
                        val single = field.mode == "single"
                        val choice = if (single) Modifier.selectable(selected, enabled = !model.busy, role = Role.RadioButton) {
                            answers[field.id] = listOf(option.id)
                        } else Modifier.toggleable(selected, enabled = !model.busy, role = Role.Checkbox) { checked ->
                            answers[field.id] = if (checked) answers[field.id].orEmpty() + option.id else answers[field.id].orEmpty() - option.id
                        }
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(LinearTokens.md)
                                .background(if (selected) linear.selected else Color.Transparent)
                                .then(choice).padding(horizontal = 10.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp)
                        ) {
                            if (single) RadioButton(selected, onClick = null, enabled = !model.busy)
                            else Checkbox(selected, onCheckedChange = null, enabled = !model.busy)
                            Text(option.label, Modifier.weight(1f))
                        }
                    }
                    if (field.custom_input) Field(
                        custom[field.id].orEmpty(), { custom[field.id] = it },
                        model.t("其他（选填）", "Other (optional)"), enabled = !model.busy
                    )
                }
                val hasAnswer = card.fields.any { answers[it.id].orEmpty().isNotEmpty() || custom[it.id].orEmpty().isNotBlank() }
                LinearPrimaryButton(onClick = {
                    val text = card.fields.joinToString("\n") { field ->
                        val selected = answers[field.id].orEmpty().map { id -> field.options.firstOrNull { it.id == id }?.label ?: id }
                        field.label + ": " + (selected + custom[field.id].orEmpty()).filter(String::isNotBlank).joinToString(model.t("、", ", "))
                    }
                    model.updateItem(item, "done", text, message)
                }, enabled = !model.busy && hasAnswer) { Text(model.t("确认决策", "Confirm decision")) }
            } else if (item.options.isNotEmpty()) {
                item.options.forEach { option ->
                    LinearSecondaryButton(
                        onClick = { model.updateItem(item, "done", option, message) }, enabled = !model.busy,
                        modifier = Modifier.fillMaxWidth()
                    ) { Text(option) }
                }
            } else {
                Field(decision, { decision = it }, model.t("决策", "Decision"), 2, enabled = !model.busy)
                LinearPrimaryButton(onClick = { model.updateItem(item, "done", decision.trim(), message) }, enabled = !model.busy && decision.isNotBlank()) {
                    Text(model.t("确认决策", "Confirm decision"))
                }
            }
        } else {
            if (item.decision.isNotBlank()) Text(item.decision)
            LinearStatus(cardStatusText(model, status))
        }
    }
}

private fun cardStatusText(model: AppModel, status: String?) = when (status) {
    "confirmed" -> model.t("已确认", "Confirmed")
    "canceled", "cancelled" -> model.t("已取消", "Canceled")
    "expired" -> model.t("已失效", "Expired")
    else -> model.t("已处理", "Handled")
}

@Composable
internal fun CollaborationCard(model: AppModel, card: BotCollaboration) {
    val member = model.workspace.bots.find { it.id == card.to_bot_id }
    val name = member?.let(model::memberName) ?: model.t("派派", "Pai")
    Surface(
        onClick = { model.openChat(card.to_bot_id, card.target_session_id) },
        modifier = Modifier.fillMaxWidth().testTag("collaboration-${card.id}"),
        shape = LinearTokens.md, color = linear.panel, border = linearBorder, tonalElevation = 0.dp
    ) {
        Column(Modifier.padding(horizontal = 12.dp, vertical = 10.dp), verticalArrangement = Arrangement.spacedBy(5.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                Avatar(model, name, member?.avatarId.orEmpty(), member?.avatar_file_id.orEmpty(), member?.avatar_filename.orEmpty(), size = 22.dp)
                Text(name, Modifier.widthIn(max = 76.dp), maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium)
                Text(card.title, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodySmall)
                val label = if (card.status == "waiting_user") model.t("去确认", "Review") else statusText(model, card.status)
                WorkStatusLabel(card.status, label)
                if (card.status in setOf("queued", "running")) {
                    LinearIconAction(
                        glyph = "×",
                        description = model.t("取消协作", "Cancel collaboration"),
                        onClick = { model.cancelCollaboration(card.id) },
                        modifier = Modifier.size(30.dp)
                    )
                }
            }
            val summary = card.result_summary.ifBlank { card.error_message.ifBlank { card.progress_note } }
            if (summary.isNotBlank()) Text(summary, maxLines = 3, overflow = TextOverflow.Ellipsis, color = linear.secondary, style = MaterialTheme.typography.labelSmall)
        }
    }
}

@Composable
private fun WorkStatusLabel(status: String, label: String) {
    val (symbol, color) = when (status) {
        "completed", "succeeded" -> "✓" to linear.success
        "waiting_user" -> "○" to linear.danger
        "failed" -> "•" to linear.danger
        "running" -> "◔" to linear.running
        "canceled" -> "–" to linear.secondary
        else -> "•" to linear.secondary
    }
    Text("$symbol $label", color = color, style = MaterialTheme.typography.labelSmall)
}

internal fun thinkingDots(frame: Int) = frame % 3 + 1

@Composable
private fun ChatThinkingLabel(title: String) {
    var dots by remember { mutableIntStateOf(3) }
    LaunchedEffect(Unit) {
        if (!android.animation.ValueAnimator.areAnimatorsEnabled()) return@LaunchedEffect
        var frame = 0
        while (android.animation.ValueAnimator.areAnimatorsEnabled()) {
            dots = thinkingDots(frame)
            delay(450)
            frame = (frame + 1) % 3
        }
        dots = 3
    }
    Row(Modifier.testTag("chat-thinking").clearAndSetSemantics { contentDescription = title }) {
        Text(title, color = linear.secondary, style = MaterialTheme.typography.bodyMedium)
        Box {
            val style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace)
            Text("...", color = Color.Transparent, style = style)
            Text(".".repeat(dots), color = linear.secondary, style = style)
        }
    }
}

internal val Message.isWorkerOnly get() =
    role == "assistant" && text.isBlank() && linkedWorkerIds.isNotEmpty() &&
        question_card == null && execution_route == null && item_id == null &&
        created_project_id == null && created_group_id == null &&
        attachments.isEmpty() && !interrupted && status == "sent"

@Composable
internal fun WorkerProgressCard(model: AppModel, worker: SessionWorker) {
    val task = model.workspace.workers.firstOrNull { it.id == worker.id }
    val node = model.workspace.nodes.firstOrNull { it.node_id == task?.node_id }
    Panel {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp),
                    itemVerticalAlignment = Alignment.CenterVertically) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                        if (node != null) NodeTypeIcon(node, Modifier.size(16.dp))
                        Text(
                            node?.let(model::nodeDisplayName) ?: model.t("设备任务", "Task"),
                            maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.titleSmall
                        )
                    }
                    WorkStatusLabel(worker.status, statusText(model, worker.status))
                }
                if (!task?.task.isNullOrBlank()) Text(
                    task.task, maxLines = 2, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.bodySmall, color = linear.secondary
                )
            }
            if (worker.canCancel) {
                LinearTextButton(
                    onClick = { model.cancelWorker(worker.id) },
                    modifier = Modifier.testTag("cancel-worker-${worker.id}"),
                    enabled = worker.id !in model.cancelingWorkers,
                    colors = ButtonDefaults.textButtonColors(contentColor = linear.danger, disabledContentColor = linear.weak),
                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 2.dp)
                ) { Text(model.t("取消任务", "Cancel"), style = MaterialTheme.typography.labelMedium) }
            }
        }
        val summary = worker.error.ifBlank { worker.summary.ifBlank { task?.log_summary.orEmpty() } }
        if (summary.isNotBlank()) Text(
            summary, maxLines = 3, overflow = TextOverflow.Ellipsis,
            style = MaterialTheme.typography.labelSmall,
            color = if (worker.status == "failed") linear.danger else linear.secondary
        )
    }
}

fun statusText(model: AppModel, status: String) = when (status) {
    "needs-you", "waiting_user" -> model.t("待你确认", "Needs you")
    "todo" -> model.t("待办", "To do")
    "doing", "running" -> model.t("进行中", "In progress")
    "blocked" -> model.t("阻塞", "Blocked")
    "done", "succeeded", "completed" -> model.t("已完成", "Completed")
    "queued" -> model.t("排队中", "Queued")
    "failed" -> model.t("失败", "Failed")
    "cancelled", "canceled" -> model.t("已取消", "Canceled")
    "connected" -> model.t("已连接", "Connected")
    "configured" -> model.t("已配置", "Configured")
    "disabled" -> model.t("已禁用", "Disabled")
    "unconfigured" -> model.t("未配置", "Unconfigured")
    "starting" -> model.t("启动中", "Starting")
    "connecting" -> model.t("连接中", "Connecting")
    "reconnecting" -> model.t("重新连接中", "Reconnecting")
    "disconnected" -> model.t("已断开", "Disconnected")
    "error" -> model.t("连接异常", "Connection error")
    else -> model.t("状态未知", "Unknown status")
}

internal data class SubmittedDraft(val sessionId: String, val text: String, val revision: Long?) {
    fun clear(drafts: Map<String, String>) = drafts - sessionId
    fun restore(drafts: Map<String, String>, currentRevision: Long?) =
        if (currentRevision == revision && sessionId !in drafts && text.isNotEmpty()) drafts + (sessionId to text) else drafts
}
