@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.ui.draw.rotate
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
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
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.ui.Alignment
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import java.time.Instant
import java.time.LocalDate
import java.time.ZonedDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.conflate
import kotlinx.coroutines.launch

@Composable
internal fun BotScreen(model: AppModel, wide: Boolean, dual: WorkspaceFold? = null) {
    val hosts = model.hosts
    if (hosts != null && model.workspace.bots.isEmpty()) {
        HostFirst(model, hosts)
        return
    }
    val restoredRealText = rememberSaveable(model.workspace.account?.subject,
        saver = listSaver<List<String>, String>(save = { model.exportRealComposerText() }, restore = { it })) {
        emptyList<String>()
    }
    LaunchedEffect(restoredRealText) { model.importRealComposerText(restoredRealText) }
    var phoneChat by rememberSaveable { mutableStateOf(false) }
    var collapsed by rememberSaveable { mutableStateOf(false) }
    var drawer by remember { mutableStateOf(false) }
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
            drawer = false
            phoneChat = true
            detailsMemberId = ""
            model.consumeChatNavigation()
        }
    }
    val bot = model.workspace.bots.find { it.id == model.selection.bot }
    val detailMember = model.workspace.bots.find { it.id == detailsMemberId }
    val details = detailMember != null
    val realConversation = model.book.sessions.find { it.id == model.selection.conversation && it.botId == bot?.id }
    val conversation = realConversation ?: model.draftRow(model.selection)
    fun open(id: String, session: String) {
        drawer = false
        model.selectSession(id, session)
        if (!wide) detailsMemberId = ""
        phoneChat = true
    }
    LaunchedEffect(wide, bot?.id) {
        if (wide) {
            phoneChat = bot != null
            if (detailsMemberId.isNotBlank()) detailsMemberId = bot?.id.orEmpty()
        }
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
    var visibleRing by remember { mutableStateOf<String?>(null) }

    BoxWithConstraints(Modifier.fillMaxSize().background(linear.canvas)) {
        val pinned = dual != null || maxWidth + RailWidth >= 960.dp
        val listWidth = dual?.let { it.start - RailWidth } ?: 280.dp
        val chatWidth = dual?.let { maxWidth + RailWidth - it.end } ?: maxWidth
        val detailsWidth = (chatWidth * 0.32f).coerceIn(284.dp, 324.dp)
        val minChatWidth = 400.dp * LocalDensity.current.fontScale.coerceIn(1f, 1.3f)
        val inlineDetails = chatWidth >= detailsWidth + minChatWidth + 1.dp
        val roomForList = !details || dual != null || maxWidth >= listWidth + detailsWidth + minChatWidth + 2.dp
        val showMemberList = if (wide) bot == null || (pinned && !collapsed && roomForList) else !phoneChat
        val overlay = wide && !pinned && drawer && !showMemberList
        LaunchedEffect(pinned, wide) { drawer = false }
        BackHandler(overlay) { drawer = false }
        val members = @Composable {
            MemberList(
                model, wide, open = ::open, create = { createMember = true }, listState = membersState,
                collapse = if (!wide || bot == null) null else ({ if (pinned) collapsed = true else drawer = false }),
                onRing = { id, visible -> if (visible) visibleRing = id else if (visibleRing == id) visibleRing = null }
            )
        }
        val conversationVisible = chatVisible && (!details || (wide && inlineDetails))
        DisposableEffect(conversationVisible, realConversation?.id) {
            model.viewConversation(if (conversationVisible) realConversation?.id.orEmpty() else "")
            onDispose { model.viewConversation("") }
        }
        Row(Modifier.fillMaxSize()) {
            if (showMemberList) {
                Box(if (wide) Modifier.width(listWidth).fillMaxHeight() else Modifier.fillMaxSize()) { members() }
                if (wide && dual == null) VerticalDivider(Modifier.testTag("member-list-divider"), color = linear.hairline)
            }
            if (dual != null) Spacer(Modifier.width(dual.end - dual.start + if (showMemberList) 0.dp else listWidth))
            if (chatVisible && (wide || !details)) {
                Column(Modifier.weight(1f).fillMaxHeight().background(linear.canvas)) {
                    if (wide) SessionTabBar(
                        model, bot, details, visibleRing = visibleRing.takeIf { showMemberList },
                        expand = if (showMemberList || overlay) null else ({
                            if (pinned) {
                                if (!roomForList) detailsMemberId = ""
                                collapsed = false
                            } else drawer = true
                        }),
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
                                profileVisible = wide && details && wideProfileVisible
                            )
                        }
                        if (wide && inlineDetails && detailMember != null) {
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
        if (overlay) {
            Box(Modifier.fillMaxSize().background(Color.Black.copy(alpha = .24f))
                .clickable(onClickLabel = model.t("收起会话列表", "Hide conversations")) { drawer = false })
            Surface(Modifier.width(listWidth).fillMaxHeight(), color = linear.canvas) { members() }
        }
        if (detailMember != null && (!wide || !inlineDetails)) Column(
            Modifier.align(Alignment.CenterEnd).width(chatWidth).fillMaxHeight().background(linear.canvas)
        ) {
            MemberDetails(
                model, detailMember, { deleteMember = detailMember },
                ::requestDelete, { detailsMemberId = "" },
                select = { detailsMemberId = ""; open(detailMember.id, it) }
            )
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
            if (hasAttachments) model.t("会话附件也将删除。", "Conversation attachments will also be deleted.") else null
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

// Both row trailing slots share the top bar right inset and center line.
private val SidebarSlot = 48.dp
// List outer inset (8dp) + this inset (8dp) matches LinearTopBar title.
private val SidebarLeadingInset = 8.dp

@Composable
private fun MemberList(
    model: AppModel, wide: Boolean,
    open: (String, String) -> Unit, create: () -> Unit, listState: LazyListState,
    collapse: (() -> Unit)?, onRing: (String, Boolean) -> Unit
) {
    Column(Modifier.fillMaxSize()) {
        LinearTopBar(title = {
            if (wide) Text(pageTitle(model, Page.Bots), fontSize = 17.sp, fontWeight = FontWeight.Bold)
            else Text(pageTitle(model, Page.Bots))
        }, expandedHeight = if (wide) 52.dp else navigationBarHeight, actions = {
            if (!wide) {
                NotificationBell(model)
            }
            LinearIconAction(
                glyph = "+",
                description = model.t("新建派派", "New Pai"),
                onClick = create,
                modifier = Modifier.testTag("create-pai"),
                enabled = !model.busy
            )
            if (collapse != null) ConversationListToggle(model, true, collapse)
        })
        if (model.workspace.bots.isEmpty()) {
            EmptyState(model.t("暂无派派", "No Pais"), Modifier.weight(1f).testTag("member-list-empty"))
        } else {
            LazyColumn(
                Modifier.weight(1f).fillMaxWidth().testTag("member-list"),
                state = listState,
                contentPadding = PaddingValues(start = 8.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                items(model.workspace.bots.sortedByDescending { it.kind == "secretary" }, key = { it.id }) { member ->
                    val sessions = model.conversationRows(member.id, sidebar = true, wide = wide)
                    val deleting = member.deletingAt.isNotEmpty()
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = SidebarSlot).clip(LinearTokens.md),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            val heading = if (sessions.isEmpty()) {
                                Modifier.clickable(enabled = !deleting, role = Role.Button,
                                    onClickLabel = model.t("开启新会话", "New conversation")) {
                                    model.openNewConversation(member.id)
                                }
                            } else Modifier.semantics(mergeDescendants = true) { heading() }
                            Row(
                                Modifier.weight(1f).heightIn(min = SidebarSlot)
                                    .testTag("member-row-${member.id}").then(heading)
                                    .padding(start = SidebarLeadingInset, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Avatar(model, member.name, member.avatarId, member.avatar_file_id, member.avatar_filename,
                                    size = 24.dp, modifier = Modifier.testTag("pai-avatar-${member.id}"))
                                Spacer(Modifier.width(7.dp))
                                Column(Modifier.weight(1f)) {
                                    Text(model.memberName(member),
                                        style = MaterialTheme.typography.bodyMedium.copy(fontSize = 15.sp, fontWeight = FontWeight.Normal),
                                        color = linear.paiHeading, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    HostLabel(model, member.id)
                                }
                            }
                            val penTint = if (deleting) linear.weak.copy(alpha = 0.45f) else linear.secondary
                            Box(
                                Modifier.size(SidebarSlot).clip(LinearTokens.sm)
                                    .testTag("compose-${member.id}")
                                    .clickable(enabled = !deleting, role = Role.Button) { model.openNewConversation(member.id) }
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
                        sessions.forEach { session ->
                            SidebarConversationRow(model, session, onRing = onRing,
                                selected = model.selection.conversation == session.id,
                                open = { open(member.id, session.id) })
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun DraftPreview(model: AppModel, session: Conversation, compact: Boolean, modifier: Modifier = Modifier) {
    val text by remember(model, session.botId, session.id) {
        derivedStateOf { model.composerText(Selection(session.botId, session.id)) }
    }
    val prefixColor = linear.draftPrefix
    Text(
        buildAnnotatedString {
            withStyle(SpanStyle(color = prefixColor, fontWeight = FontWeight(550))) {
                append(model.t("[草稿]", "[Draft]"))
            }
            append(" ")
            append(text.trim().lineSequence().joinToString(" ") { it.trim() })
        },
        modifier = modifier,
        style = if (compact) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.labelSmall,
        color = linear.secondary, fontWeight = FontWeight.Normal,
        maxLines = 1, overflow = TextOverflow.Ellipsis
    )
}

@Composable
private fun SidebarConversationRow(model: AppModel, session: Conversation, selected: Boolean, onRing: (String, Boolean) -> Unit, open: () -> Unit) {
    val state = sidebarRingState(session, model.workspace)
    val emphasized = selected || state != SessionRingState.CompletedRead
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).clip(LinearTokens.md)
            .background(if (!selected) Color.Transparent else if (LocalWide.current) linear.chatSelection else linear.selectionBg)
            .testTag("conversation-row-${session.id}").clickable(onClick = open)
            .padding(start = 8.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically) {
            val title = Modifier.weight(1f, fill = false)
            if (session.id in model.textDraftIds) DraftPreview(model, session, compact = true, modifier = title)
            else Text(sessionTitle(model, session), title, maxLines = 1, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.bodyMedium.copy(
                    fontSize = 15.sp, fontWeight = FontWeight.Normal
                ), color = if (emphasized) linear.ink else linear.secondary)
            ConnectorSource(model, session)
        }
        Box(Modifier.size(SidebarSlot).testTag("sidebar-status-slot-${session.id}"),
            contentAlignment = Alignment.Center) {
            if (state != SessionRingState.CompletedRead) {
                val mark = Modifier.testTag("session-ring-${session.id}")
                if (selected && state == SessionRingState.Running) {
                    DisposableEffect(session.id) { onDispose { onRing(session.id, false) } }
                    SidebarStatusGlyph(model, state, mark.onGloballyPositioned {
                        onRing(session.id, !it.boundsInWindow().isEmpty)
                    })
                } else SidebarStatusGlyph(model, state, mark)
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
                if (session.id in model.textDraftIds) {
                    DraftPreview(model, session, compact = false)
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
    onDetails: () -> Unit, details: Boolean, profileVisible: Boolean
) {
    val hasDraft = model.hasDraftContent(model.selection)
    val pending = model.draftRow(model.selection) != null || model.pendingNewChat(member.id) == model.selection
    val drafts = model.drafts(conversation?.id.orEmpty())
    val scope = rememberCoroutineScope()
    var highlighted by remember(conversation?.id) { mutableStateOf<String?>(null) }
    val highlightPulse = remember(conversation?.id) { Animatable(1f) }
    LaunchedEffect(highlighted) {
        highlightPulse.snapTo(1f)
        if (highlighted != null) {
            delay(650)
            highlightPulse.animateTo(0f, tween(850))
        }
    }
    val slot = conversation?.id?.let(model::streamRow)
    val live = remember(slot) {
        slot?.takeIf { it.visible }?.let { Message("assistant", "", "stream-${it.turn}", turnId = it.turn) }
    }
    val tasksById = remember(model.workspace.workers) { model.workspace.workers.associateBy { it.id } }
    val workerRows = remember(conversation, tasksById) { conversation?.workerRows(tasksById).orEmpty() }
    val local = conversation?.let(model::localSends).orEmpty().filter {
        it.failed || !it.explicitQueue
    }
    val waiting = remember(slot, conversation?.messages, conversation?.activeTurnId) {
        if (live == null) conversation?.let(model.liveChatStreams::waitingRow) else null
    }
    val reserved = local.filter { it.canvas != null }.map { it.key }
    val messages = remember(conversation?.messages, conversation?.activeTurnId, live, waiting, reserved) {
        val queued = conversation?.waitingQueue.orEmpty().mapTo(mutableSetOf()) { it.id }
        chatTimeline(conversation?.messages.orEmpty(), live ?: waiting).filterNot { it.id in queued || it.role == "user" && it.clientMessageId in reserved }
    }
    val answers = remember(messages) {
        messages.filter { it.role == "user" && it.quote?.content != null }
            .associate { it.quote!!.message_id to it.id }
    }
    val linkedWorkerIds = messages.mapNotNullTo(mutableSetOf()) { it.task_card?.takeIf { c -> c.to_kind == "device" }?.id }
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
    val bottomIndex = messages.size + unlinkedWorkers.size + local.size
    val searchTarget = model.searchMessageTarget?.takeIf { it.sessionId == conversation?.id }
    val list = key(conversation?.id) { rememberLazyListState(if (searchTarget == null) bottomIndex else 0) }
    val searchIndex = searchTarget?.let { target ->
        messages.indexOfFirst { it.id == target.messageId }.takeIf { it >= 0 }
            ?: unlinkedWorkers.indexOfFirst { it.id == target.messageId }.takeIf { it >= 0 }?.plus(messages.size)
    } ?: -1
    var followBottom by rememberSaveable(conversation?.id) { mutableStateOf(searchTarget == null) }
    LaunchedEffect(list, conversation?.id, conversation?.beforeCursor, searchTarget) {
        val row = conversation ?: return@LaunchedEffect
        val before = row.beforeCursor?.takeIf { it.isNotEmpty() } ?: return@LaunchedEffect
        if (searchTarget != null && searchIndex < 0) model.loadEarlier(row.id, before, searchTarget.messageId)
        else snapshotFlow { !followBottom && list.isScrollInProgress && list.firstVisibleItemIndex == 0 }
            .collect { if (it) model.loadEarlier(row.id, before) }
    }
    LaunchedEffect(searchTarget, searchIndex) {
        if (searchTarget != null && searchIndex >= 0) {
            followBottom = false
            highlighted = null
            list.animateScrollToItem(searchIndex)
            highlighted = searchTarget.messageId
            delay(1500)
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
    val latestContent by rememberUpdatedState(local)
    LaunchedEffect(list, conversation?.id) {
        fun layout() = Triple(list.layoutInfo.totalItemsCount, latestContent, list.layoutInfo.viewportSize to list.layoutInfo.visibleItemsInfo.lastOrNull()?.size)
        var previous = layout()
        // A scroll away from the bottom without a layout change also covers wheel and accessibility scrolling.
        snapshotFlow { layout() to list.canScrollForward }.conflate().collect { (current, canScroll) ->
            val count = current.first
            if (count > 0 && model.searchMessageTarget?.sessionId != conversation?.id) {
                when {
                    !canScroll -> followBottom = true
                    current == previous -> followBottom = false
                    followBottom && count > 1 -> list.requestScrollToItem(count - 1)
                }
            }
            previous = current
        }
    }
    Column(Modifier.fillMaxSize().background(linear.canvas)) {
        if (!wide) LinearTopBar(
            title = {
                val source = conversation?.let { sourceLabel(model, it) }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                    Text(
                        model.memberName(member),
                        Modifier.weight(1f, fill = false),
                        maxLines = 1, overflow = TextOverflow.Ellipsis
                    )
                    source?.let { LinearStatus(it) }
                }
            },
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
                TextButton(onClick = onDetails) {
                    Text(if (details) model.t("收起", "Close") else model.t("详情", "Details"), style = MaterialTheme.typography.bodySmall)
                }
                NotificationBell(model)
            }
        )
        HostLabel(model, member.id, Modifier.padding(horizontal = 16.dp, vertical = 4.dp))
        if (conversation == null) {
            CenteredEmptyContent(Modifier.weight(1f).testTag("chat-empty-guide"), contentTag = "chat-empty-guide-content") {
                val name = model.memberName(member)
                Text(
                    model.t("和 $name 开始对话", "Start a conversation with $name"),
                    style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center
                )
                Box(Modifier.testTag("chat-guide-avatar")) {
                    Avatar(model, name, member.avatarId, member.avatar_file_id, member.avatar_filename, size = 56.dp, variant = AvatarVariant.Circle)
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
        val history = @Composable {
            if (messages.isEmpty() && unlinkedWorkers.isEmpty() && local.isEmpty()) {
                EmptyState(model.t("开启新对话", "Start a conversation"), Modifier.fillMaxSize().testTag("chat-history-empty"))
            } else {
                LazyColumn(
                    Modifier.fillMaxSize().testTag("chat-history").padding(top = if (wide) 8.dp else 0.dp),
                    state = list,
                    contentPadding = PaddingValues(
                        start = if (wide) 24.dp else 14.dp, end = if (wide) 24.dp else 14.dp,
                        top = if (wide) 12.dp else 16.dp, bottom = 52.dp
                    ),
                    verticalArrangement = Arrangement.spacedBy(16.dp),
                    horizontalAlignment = Alignment.CenterHorizontally
                ) {
                    itemsIndexed(messages, key = { index, message ->
                        message.clientMessageId?.takeIf { message.role == "user" && it.isNotBlank() }?.let { "intent:$it:${message.quote?.message_id.orEmpty()}" }
                            ?: message.id.ifBlank { "local-$index" }
                    }) { _, message ->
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
                            val messageTag = if (highlighted == message.id) "search-message-highlight-${message.id}" else "message-${message.id}"
                            if (user) {
                                UserMessageBubble(model, conversation, message, wide,
                                    highlighted = highlighted == message.id, pulse = highlightPulse.value)
                            } else {
                                Row(
                                    Modifier.fillMaxWidth()
                                        .then(
                                            if (highlighted == message.id) Modifier.background(
                                                linear.selectionBg.copy(alpha = .65f * highlightPulse.value), LinearTokens.md)
                                            else Modifier
                                        )
                                        .testTag(messageTag),
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    verticalAlignment = Alignment.Top
                                ) {
                                    Avatar(model, member.name, member.avatarId, member.avatar_file_id, member.avatar_filename, size = 28.dp, variant = AvatarVariant.Circle)
                                    val text = message.transcriptText
                                    AssistantMessageContent(model, message, Modifier.weight(1f),
                                        copyText = text.takeIf { message.id != live?.id && message.id != waiting?.id && message.isSettled }) {
                                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                                            Text(model.memberName(member), Modifier.weight(1f, fill = false),
                                                maxLines = 1, overflow = TextOverflow.Ellipsis,
                                                style = MaterialTheme.typography.labelMedium, color = linear.muted)
                                            if (message.isQuestion) ReplyBadge(model, message, answers[message.id])
                                        }
                                        message.task_card?.let { card ->
                                            HandoffRow(model, card, conversation.id) { id ->
                                                val index = messages.indexOfFirst { it.id == id }
                                                if (index >= 0) scope.launch {
                                                    followBottom = false
                                                    list.animateScrollToItem(index)
                                                    highlighted = id
                                                    delay(1400)
                                                    if (highlighted == id) highlighted = null
                                                }
                                            }
                                            return@AssistantMessageContent
                                        }
                                        message.question_card?.collaboration?.let { embedded ->
                                            CollaborationCard(model, model.workspace.collaborations.firstOrNull { it.id == embedded.id } ?: embedded)
                                            return@AssistantMessageContent
                                        }
                                        message.quote?.let { QuoteLink(model, it, session = conversation) }
                                        if (message.id == waiting?.id) ChatThinkingLabel(model.t("正在思考", "Thinking"))
                                        else if (message.id == live?.id && slot != null) LiveReply(slot)
                                        else if (message.pendingAnswer && text != null) {
                                            Box(Modifier.clickable(role = Role.Button, onClickLabel = model.t("回复", "Reply")) {
                                                model.setReply(conversation.id, message)
                                            }.heightIn(min = 48.dp), contentAlignment = Alignment.CenterStart) { SharedMarkdown(text) }
                                        }
                                        else if (text != null) SharedMarkdown(text)
                                        message.resource?.let { card ->
                                            key(model.cloudRepository, model.workspace.account?.user_id, conversation.id, card.id) {
                                                MessageResourceCard(model, conversation.id, card, text, message)
                                            }
                                        }
                                        MessageAttachments(model, conversation.id, message.attachments)
                                        message.localFiles.forEach { DeviceFileChip(model, it) }
                                        MessageStatusFooter(model, conversation, message, user = false)
                                        message.secret_export_card?.let { SecretHandoff(model, it) }
                                        message.question_card?.takeUnless { message.isQuestion }?.let { card ->
                                            when {
                                                message.isApproval -> ApprovalCard(model, conversation.id, message, card)
                                                card.kind == "workspace-action" && card.workspace_action != null -> WorkspaceActionCard(
                                                    model = model,
                                                    sessionId = conversation.id,
                                                    message = message,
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
                                                card.kind == "item-decision" -> DecisionCard(model, card, message, conversation.botId, active, message.card_status)
                                            }
                                        }
                                        message.execution_route?.let { route ->
                                            ConversationExecutionCard(model, conversation.id, message, route, active, message.card_status)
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
                        Row(Modifier.widthIn(max = 756.dp).fillMaxWidth()
                            .then(if (highlighted == worker.id) Modifier.border(1.dp, linear.link.copy(alpha = highlightPulse.value), LinearTokens.md) else Modifier),
                            horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                            Avatar(model, member.name, member.avatarId, member.avatar_file_id, member.avatar_filename, size = 28.dp, variant = AvatarVariant.Circle)
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(7.dp)) {
                                Text(model.memberName(member), style = MaterialTheme.typography.labelMedium, color = linear.muted)
                                WorkerProgressCard(model, worker)
                                MessageTimestamp(model, "worker-${worker.id}", worker.updated_at)
                            }
                        }
                    }
                    items(local, key = { "intent:${it.key}:${it.reply?.id.orEmpty()}" }) { turn ->
                        UserMessageBubble(model, conversation, turn.bubble, wide, turn = turn)
                    }
                    item(key = "chat-bottom") { Spacer(Modifier.height(2.dp)) }
                }
            }
        }
        CompositionLocalProvider(LocalMessageDay provides messageDay(model.foreground)) {
            ChatComposer(model, conversation, drafts, history) {
                searchTarget?.let(model::consumeSearchMessageTarget)
                highlighted = null
                followBottom = true
            }
        }
    }
}

@Composable
private fun AssistantMessageContent(model: AppModel, message: Message, modifier: Modifier, copyText: String?,
                                    body: @Composable ColumnScope.() -> Unit) {
    Column(modifier, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Column(Modifier.testTag("message-body-${message.id}"),
            verticalArrangement = Arrangement.spacedBy(7.dp),
            content = body)
        MessageTimestamp(model, message.id, message.createdAt, copyText, message = message)
    }
}

@Composable
private fun ReplyBadge(model: AppModel, message: Message, answer: String?) {
    val pending = message.pendingAnswer
    if (!pending && message.card_status != "confirmed") return
    val action = if (answer != null && !pending) Modifier.clickable(role = Role.Button,
        onClickLabel = model.t("查看回答", "View answer")) { model.locateMessage(answer) } else Modifier
    Text(if (pending) model.t("待回复", "Awaiting reply") else model.t("已回复", "Replied"),
        Modifier.testTag("reply-status-${message.id}").then(action)
            .background(if (pending) linear.dangerSurface else linear.composerControlBg, RoundedCornerShape(5.dp))
            .padding(horizontal = 6.dp, vertical = 2.dp),
        color = if (pending) linear.danger else linear.secondary, style = MaterialTheme.typography.labelSmall)
}

@Composable
private fun LiveReply(row: AppModel.StreamRow) {
    SharedMarkdown(row.text, streaming = !row.ended)
}

@Composable
internal fun QuoteLink(model: AppModel, quote: MessageQuote, modifier: Modifier = Modifier, session: Conversation? = null) {
    val editing = session == null
    val available = quote.content != null && quote.role != null &&
        (session == null || !session.beforeCursor.isNullOrEmpty() || session.messages.any { it.id == quote.message_id })
    val speaker = if (quote.role == "user") model.t("我", "Me") else model.memberName(model.selection.bot)
    val text = when {
        !available -> model.t("原文不可用", "Original unavailable")
        editing -> quote.content.orEmpty()
        else -> remember(quote.content) { markdownSummary(quote.content.orEmpty()) }
    }
    Row(modifier.then(if (editing) Modifier else Modifier.widthIn(min = 48.dp, max = 240.dp))
        .testTag("quote-${quote.message_id}")
        .clickable(enabled = available, role = Role.Button, onClickLabel = model.t("查看原文", "View original")) {
            model.locateMessage(quote.message_id)
        }.heightIn(min = 48.dp)
        .then(if (editing) Modifier.background(linear.panel, LinearTokens.md).padding(horizontal = 8.dp) else Modifier),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        Icon(painterResource(if (editing) R.drawable.ic_reply else R.drawable.ic_message_reply),
            speaker.takeIf { available && !editing }, tint = linear.secondary)
        if (editing && available) Text(speaker, Modifier.widthIn(max = 96.dp), maxLines = 1, overflow = TextOverflow.Ellipsis,
            color = linear.ink, style = MaterialTheme.typography.labelMedium)
        Text(text,
            maxLines = 1, overflow = TextOverflow.Ellipsis, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
    }
}

private fun startOfToday() = LocalDate.now().atStartOfDay(ZoneId.systemDefault())
private val LocalMessageDay = compositionLocalOf { startOfToday() }

@Composable
private fun messageDay(foreground: Boolean): ZonedDateTime {
    val context = LocalContext.current
    var today by remember(foreground) { mutableStateOf(startOfToday()) }
    DisposableEffect(context, foreground) {
        val receiver = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) { today = startOfToday() }
        }
        context.registerReceiver(receiver, IntentFilter().apply {
            addAction(Intent.ACTION_DATE_CHANGED)
            addAction(Intent.ACTION_TIME_CHANGED)
            addAction(Intent.ACTION_TIMEZONE_CHANGED)
        })
        onDispose { context.unregisterReceiver(receiver) }
    }
    return today
}

private val messageClock = DateTimeFormatter.ofPattern("HH:mm", Locale.ROOT)
private enum class MessageDate(short: String, full: String) {
    Chinese("M月d日", "yyyy年M月d日"), English("MMM d", "MMM d, yyyy"), Compact("M/d", "yyyy/M/d");

    val monthDay = DateTimeFormatter.ofPattern(short, Locale.ENGLISH)
    val yearMonthDay = DateTimeFormatter.ofPattern(full, Locale.ENGLISH)
}

internal fun messageTime(value: String, zone: ZoneId = ZoneId.systemDefault(), today: LocalDate? = null,
                         english: Boolean = false, compact: Boolean = false): String? {
    if (value.isBlank()) return null
    val date = runCatching { Instant.parse(value).atZone(zone) }.getOrNull() ?: return null
    val time = messageClock.format(date)
    if (today == null || date.toLocalDate() == today) return time
    val format = when {
        compact -> MessageDate.Compact
        english -> MessageDate.English
        else -> MessageDate.Chinese
    }
    return date.format(if (date.year == today.year) format.monthDay else format.yearMonthDay) + " " + time
}

internal val Message.transcriptText: String?
    get() = if (isQuestion) listOf(text, question_card?.description, question_card?.worker_decision?.summary,
        question_card?.title).firstOrNull { !it.isNullOrBlank() }
    else text.takeIf { it.isNotBlank() && (role == "user" ||
        (task_card == null && question_card?.collaboration == null && !isApproval && it != question_card?.worker_decision?.summary)) }

internal val Message.isSettled: Boolean
    get() = !interrupted && (status == "sent" || status == "completed")

@Composable
private fun MessageTimestamp(model: AppModel, id: String, value: String, copyText: String? = null, user: Boolean = false,
                             modifier: Modifier = Modifier, message: Message? = null) {
    val day = LocalMessageDay.current
    val english = model.display.english()
    val compact = LocalConfiguration.current.run { screenWidthDp < 360 * fontScale }
    val time = remember(value, day, english, compact) { messageTime(value, day.zone, day.toLocalDate(), english, compact) }
    val canReply = message?.replyTarget != null
    if (time == null && copyText == null && !canReply) return
    // The glyphs move inward, while the two buttons retain separate 48 dp targets.
    val inset = if (canReply && copyText != null) 8.dp else 0.dp
    val edge = if (inset != 0.dp) 24.dp else if (canReply || copyText != null) 17.dp else 0.dp
    Row(modifier.testTag("message-time-$id").offset(x = if (user) edge else -edge),
        verticalAlignment = Alignment.CenterVertically) {
        @Composable fun stamp() {
            if (time != null) Text(time, Modifier.weight(1f, fill = false).offset(x = if (user) inset else -inset),
                color = linear.weak, maxLines = 1,
                style = MaterialTheme.typography.bodySmall.copy(fontSize = 11.sp, lineHeight = 14.sp, fontFeatureSettings = "tnum"))
        }
        if (user) stamp()
        if (copyText != null) MessageAction("message-copy-$id", model.t("复制", "Copy"), R.drawable.ic_copy, inset) {
            model.copyText(copyText)
        }
        if (canReply) MessageAction("message-reply-$id", model.t("回复", "Reply"), R.drawable.ic_message_reply, -inset) {
            model.setReply(model.selection.conversation, message)
        }
        if (!user) stamp()
    }
}

@Composable
private fun MessageAction(tag: String, label: String, icon: Int, inset: Dp, action: () -> Unit) {
    TooltipBox(positionProvider = TooltipDefaults.rememberTooltipPositionProvider(TooltipAnchorPosition.Above),
        tooltip = { PlainTooltip { Text(label) } }, state = rememberTooltipState()) {
        IconButton(action, Modifier.size(48.dp).testTag(tag)) {
            Icon(painterResource(icon), label, Modifier.offset(x = inset, y = 1.dp), tint = linear.weak)
        }
    }
}

@Composable
private fun UserMessageBubble(model: AppModel, conversation: Conversation, message: Message, wide: Boolean,
                              highlighted: Boolean = false, pulse: Float = 1f, turn: LocalSend? = null) {
    Row(Modifier.widthIn(max = 756.dp).fillMaxWidth().padding(start = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(9.dp), verticalAlignment = Alignment.Top) {
        Column(
            Modifier.weight(1f),
            horizontalAlignment = Alignment.End,
            verticalArrangement = Arrangement.spacedBy(4.dp)
        ) {
            val text = message.transcriptText
            message.source?.label(model.display.english())?.let { src ->
                Text(src, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (turn?.failed == true) SendFailureIndicator(model, turn)
                Surface(
                    shape = LinearTokens.lg,
                    color = if (highlighted) androidx.compose.ui.graphics.lerp(linear.userBubble, linear.selectionBg, pulse) else linear.userBubble,
                    border = BorderStroke(1.dp, linear.hairline),
                    tonalElevation = 0.dp,
                    modifier = Modifier.widthIn(max = if (wide) 580.dp else 320.dp).testTag(if (highlighted) "search-message-highlight-${message.id}" else "message-${message.id}")
                ) {
                    Column(
                        Modifier.padding(horizontal = 12.dp, vertical = 9.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        val quote = message.quote ?: turn?.reply?.let {
                            val source = it.source(conversation)
                            MessageQuote(it.id, source?.role, source?.draftQuoteText)
                        }
                        quote?.let { QuoteLink(model, it, session = conversation) }
                        if (text != null) SharedMarkdown(text)
                        MessageAttachments(model, conversation.id, message.attachments)
                        message.localFiles.forEach { DeviceFileChip(model, it) }
                        MessageStatusFooter(model, conversation, message, user = true)
                    }
                }
            }
            val sending = turn?.failed == false || message.status == "queued" || (message.status == "sending" && message.turnId.isNullOrBlank())
            MessageTimestamp(model, message.id, message.createdAt, text.takeIf { turn == null && message.isSettled }, user = true,
                message = message, modifier = if (sending) Modifier.testTag("local-sending")
                .semantics { stateDescription = model.t("发送中", "Sending") } else Modifier)
        }
        UserAvatar(model, size = 28.dp, fallbackInitial = model.profileNickname.firstOrNull()?.uppercase(),
            tagPrefix = "chat-avatar")
    }
}

@Composable
private fun SendFailureIndicator(model: AppModel, turn: LocalSend) {
    val title = model.t("发送失败", "Send failed")
    var confirming by remember(turn.key) { mutableStateOf(false) }
    IconButton({ confirming = true }, Modifier.size(48.dp).testTag("local-failed").semantics { contentDescription = title }) {
        val danger = linear.danger
        Canvas(Modifier.size(18.dp)) {
            val unit = size.width / 18
            drawCircle(danger)
            drawLine(Color.White, Offset(center.x, 4.4f * unit), Offset(center.x, 9.8f * unit), 1.9f * unit, StrokeCap.Round)
            drawCircle(Color.White, 1.1f * unit, Offset(center.x, 13.1f * unit))
        }
    }
    if (confirming) AlertDialog(
        onDismissRequest = { confirming = false },
        title = { Text(title) },
        text = {
            Text(when {
                !model.toolNetworkAvailable -> model.t("网络未连接，请联网后重发。", "You’re offline. Reconnect before resending.")
                turn.failure == LocalSend.Failure.Offline -> model.t("发送时网络未连接，要重发吗？", "You were offline. Resend this message?")
                turn.failure == LocalSend.Failure.HostOffline -> model.t("派派所在的设备已离线，请在设备上线后重发。", "This Pai’s device is offline. Resend when it’s online.")
                else -> model.t("未能确认消息是否送达，要重发吗？", "Delivery couldn’t be confirmed. Resend this message?")
            })
        },
        dismissButton = {
            TextButton({ confirming = false }, Modifier.testTag("local-cancel")) { Text(model.t("取消", "Cancel")) }
        },
        confirmButton = {
            TextButton({ confirming = false; model.retrySend(turn.key) }, Modifier.testTag("local-retry"), enabled = model.canSubmitChat(turn.target.bot)) {
                Text(model.t("重新发送", "Resend"))
            }
        }
    )
}

@Composable
private fun MessageStatusFooter(model: AppModel, conversation: Conversation, message: Message, user: Boolean) {
    if (message.replyFailed) {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            val reason = message.error.ifBlank { message.text }.ifBlank { model.t("回复失败，请重试", "The reply failed. Try again.") }
            val hint = deviceFailureHint(reason)?.let { model.t(it.first, it.second) }
                ?: if (cliHint(reason.trimEnd('。'), false) != null) model.t("请检查设备上的智能体。", "Check the agent on the device.") else reason
            Text(hint, color = linear.danger, style = MaterialTheme.typography.labelMedium)
            if (message.allowsRetry) {
                LinearSecondaryButton(
                    onClick = { model.retryMessage(conversation.id, message.id) },
                    modifier = Modifier.testTag("retry-${message.id}"),
                    enabled = !model.isGenerating(conversation) && message.id.isNotBlank()
                ) { Text(model.t("重试", "Retry")) }
            }
        }
    } else if (!user && message.status == "sending" && message.turnId.isNullOrBlank()) {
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
    val phone = !LocalWide.current
    var info by rememberSaveable(member.id) { mutableStateOf(false) }
    DisposableEffect(info, member.id) {
        onInfoVisibility(info)
        onDispose { onInfoVisibility(false) }
    }
    val client = model.hosts
    var memory by remember(member.id, client, model.selection) { mutableStateOf(false) }
    if (memory && client != null) {
        PaiHostMemory(model.display.english(), client.sync, member.id, client.endpoint, back = { memory = false })
        return
    }
    var addSkill by remember(member.id) { mutableStateOf(false) }
    val (conversationScroll, infoScroll) = key(member.id) { rememberScrollState() to rememberScrollState() }
    Column(
        Modifier.fillMaxSize().background(if (phone) ProfileStyle.canvas else linear.floating).testTag("member-details"),
        verticalArrangement = Arrangement.spacedBy(0.dp)
    ) {
        if (showHeader) PageTopBar(model, if (phone) model.t("派派详情", "Pai Details") else model.memberName(member),
            back = close, containerColor = if (phone) ProfileStyle.canvas else linear.canvas)
        val tabs = listOf(model.t("会话", "Conversations"), model.t("信息", "Info"))
        if (phone) {
            SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth().padding(horizontal = 16.dp).testTag("member-details-top-bar")) {
                tabs.forEachIndexed { index, title ->
                    SegmentedButton(selected = info == (index == 1), onClick = { info = index == 1 },
                        shape = SegmentedButtonDefaults.itemShape(index, tabs.size), icon = {},
                        border = BorderStroke(0.dp, Color.Transparent),
                        colors = SegmentedButtonDefaults.colors(activeContainerColor = ProfileStyle.card,
                            inactiveContainerColor = ProfileStyle.subtle, activeContentColor = linear.ink,
                            inactiveContentColor = linear.secondary)) { Text(title) }
                }
            }
        } else LinearUnderlineTabs(
            tabs = tabs,
            selectedIndex = if (info) 1 else 0,
            onSelect = { info = it == 1 },
            modifier = Modifier.testTag("member-details-top-bar"),
            height = 48.dp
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
                        val local = model.draftRow(Selection(member.id, session.id)) != null
                        ConversationRow(
                            model, session, session.id == model.selection.conversation,
                            { select(session.id) },
                            if (local) null else ({ model.markRead(session.id) }),
                            if (local) null else ({ removeSession(session) }),
                            manage = !local
                        )
                    }
                } else if (phone) {
                    ProfileCard { MemberProfileFields(model, member, deleteMember) }
                    ProfileCard {
                        if (client != null) {
                            HostInfo(model, client, member.id) { memory = true }
                        } else if (model.cloudRepository != null) {
                            CloudChoice(model, member.id)
                            ProfileDivider(icon = true)
                        }
                        MemberAddRow(model.t("技能", "Skills"), { PageGlyph(Page.Skills, 20.dp, linear.ink) }) {
                            MemberAddButton(model, model.t("添加技能", "Add skills"), "add-member-skills", !model.busy) { addSkill = true }
                        }
                        MemberSkillRows(model, member)
                        ProfileDivider(icon = true)
                        MemberConnectors(model, member)
                    }
                    MemberProjects(model, member, close)
                } else {
                    MemberProfileFields(model, member, deleteMember)
                    HorizontalDivider(color = linear.border)
                    if (client != null) HostInfo(model, client, member.id) { memory = true }
                    else {
                        Heading(model.t("对话模型", "Chat model"))
                        CloudChoice(model, member.id)
                        HorizontalDivider(color = linear.border)
                    }
                    MemberConnectors(model, member)
                    HorizontalDivider(color = linear.border)
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Heading(model.t("技能", "Skills")) {
                            LinearIconAction(
                                glyph = "+",
                                description = model.t("添加技能", "Add skills"),
                                onClick = { addSkill = true },
                                enabled = !model.busy,
                                modifier = Modifier.testTag("add-member-skills")
                            )
                        }
                        MemberSkillRows(model, member)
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
private fun MemberSkillRows(model: AppModel, member: Bot) {
    val phone = !LocalWide.current
    val rows = model.workspace.userSkills.filter { it.id in member.skills }
    if (!phone && rows.isEmpty()) SectionEmptyState(model.t("暂无技能", "No skills"))
    rows.forEach { skill ->
        if (phone) ProfileDivider(icon = true)
        Row(
            Modifier.fillMaxWidth().padding(vertical = 2.dp).padding(start = if (phone) 47.dp else 0.dp, end = if (phone) 10.dp else 0.dp),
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

@Composable
private fun MemberProjects(model: AppModel, member: Bot, close: () -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        val groups = member.project_relations.count { it.kind == "project_group" }
        val count = member.project_relations.size - groups
        val suffix = if (groups == 0) "" else model.t(" · 项目组 ", " · Groups ") + groups
        Text(model.t("参与的项目", "Projects") + "  " + count + suffix,
            Modifier.padding(start = 5.dp), color = linear.secondary, fontSize = 14.sp)
        ProfileCard {
            if (member.project_relations.isEmpty()) SectionEmptyState(model.t("暂无关联项目", "No linked projects"))
            member.project_relations.forEachIndexed { index, relation ->
                if (index > 0) ProfileDivider()
                Row(Modifier.fillMaxWidth().heightIn(min = 55.dp)
                    .clickable { close(); model.openProject(relation.entity_id, relation.kind) }
                    .padding(horizontal = 16.dp, vertical = 12.dp), verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f).padding(end = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(relation.name, Modifier.weight(1f, fill = false), fontSize = 16.sp, fontWeight = FontWeight.Medium,
                                maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Text(relation.code, color = linear.secondary, fontSize = 12.sp)
                        }
                        if (relation.relation_description.isNotBlank()) {
                            Text(relation.relation_description, fontSize = 13.sp, color = linear.secondary,
                                maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                    LinearChevronRight(color = linear.weak, size = 14.dp)
                }
            }
        }
    }
}

@Composable
internal fun workspaceActionHeading(model: AppModel, card: QuestionCard, action: WorkspaceAction): String {
    val node = model.workspace.nodes.firstOrNull { n ->
        n.agents.any { it.id == action.target_id || "${n.node_id}:${it.engine}" == action.target_id }
    }
    val agent = node?.agents?.firstOrNull { it.id == action.target_id || "${node.node_id}:${it.engine}" == action.target_id }
    val skill = model.workspace.skills.firstOrNull { it.id == action.target_id }
    val sourceText = card.description
    val quoted = remember(sourceText) { Regex("「([^」]+)」").findAll(sourceText).map { it.groupValues[1] }.toList() }
    if (action.action == "trigger_update") return model.t("更新并重启设备", "Update and restart device")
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
            LinearSecondaryButton(style = SecondaryStyle.Ghost, onClick = { model.answerApproval(sessionId, message, "deny") },
                enabled = phase == ApprovalState.Pending, modifier = Modifier.heightIn(min = 48.dp).testTag("approval-deny-${message.id}")) {
                Text(model.t("拒绝", "Deny"))
            }
        }
        if (caption != null) Text(caption, color = linear.secondary, style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
private fun WorkspaceActionCard(
    model: AppModel, sessionId: String, message: Message, card: QuestionCard, action: WorkspaceAction,
    canSubmit: Boolean, status: String?
) {
    val settledStatus = status?.takeUnless { it == "pending" }
    val scope = rememberCoroutineScope()
    var pending by remember(action.proposal_id) { mutableStateOf<String?>(null) }
    var error by remember(action.proposal_id) { mutableStateOf("") }
    val inFlight = pending != null || message.id in model.workspaceActionsInFlight
    val heading = workspaceActionHeading(model, card, action)
    val answer: (String) -> Unit = { choice ->
        if (!inFlight && settledStatus == null && canSubmit && !model.busy) {
            pending = choice
            error = ""
            scope.launch {
                try {
                    val failure = model.answerWorkspaceAction(sessionId, message, choice)
                    if (!failure.isNullOrBlank()) error = failure
                } finally {
                    pending = null
                }
            }
        }
    }
    Surface(shape = LinearTokens.lg, color = linear.panel) {
        Column(Modifier.fillMaxWidth().testTag("workspace-action-${action.proposal_id}").padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp)) {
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
                if (settledStatus == null && action.action == "trigger_update") {
                    Text(card.description, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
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
                FlowRow(Modifier.padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    LinearPrimaryButton(
                        onClick = { answer("confirm") },
                        enabled = buttonsEnabled,
                        modifier = Modifier.sizeIn(minWidth = 78.dp, minHeight = 48.dp).testTag("workspace-action-confirm-${action.proposal_id}")
                    ) {
                        Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                            if (pending == "confirm") CircularProgressIndicator(Modifier.size(13.dp), strokeWidth = 1.6.dp, color = Color.White)
                            Text(model.t("确认", "Confirm"))
                        }
                    }
                    LinearSecondaryButton(style = SecondaryStyle.Subtle,
                        onClick = { answer("cancel") },
                        enabled = buttonsEnabled,
                        modifier = Modifier.widthIn(min = 78.dp).testTag("workspace-action-cancel-${action.proposal_id}")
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
private fun DecisionNote(
    value: String, onChange: (String) -> Unit, hint: String, enabled: Boolean,
    modifier: Modifier = Modifier.fillMaxWidth()
) {
    LinearInput(value, onChange, modifier = modifier, enabled = enabled, singleLine = true,
        placeholder = {
            Text(hint, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        })
}

@Composable
private fun DecisionOptionRow(
    model: AppModel, index: Int, label: String, description: String?, recommended: Boolean, selected: Boolean,
    enabled: Boolean, modifier: Modifier = Modifier, toggle: (Boolean) -> Unit
) {
    val accent = linear.composerSendBg
    val shape = RoundedCornerShape(11.dp)
    Row(modifier.fillMaxWidth().heightIn(min = 48.dp).clip(shape)
        .background(if (selected) accent.copy(alpha = .12f) else if (linear.dark) Color(0xFF1E222C) else Color.White)
        .then(if (selected) Modifier.border(1.5.dp, accent, shape) else Modifier)
        .toggleable(selected, enabled = enabled, onValueChange = toggle)
        .padding(11.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(9.dp)) {
        Box(Modifier.size(20.dp).background(if (selected) accent else linear.navigation, CircleShape), contentAlignment = Alignment.Center) {
            Text(if (selected) "✓" else (index + 1).toString(), color = if (selected) Color.White else linear.secondary,
                style = MaterialTheme.typography.labelSmall)
        }
        Column(Modifier.weight(1f)) {
            Text(label, color = linear.ink, style = MaterialTheme.typography.bodyMedium)
            description?.let { Text(it, color = linear.secondary, style = MaterialTheme.typography.bodySmall) }
        }
        if (recommended) Text(model.t("推荐", "Recommended"),
            Modifier.background(accent.copy(alpha = .1f), RoundedCornerShape(5.dp)).padding(4.dp),
            color = linear.link, style = MaterialTheme.typography.labelSmall)
    }
}

@Composable
private fun WorkerDecisionCard(model: AppModel, sessionId: String, message: Message, decision: WorkerDecision, active: Boolean, status: String?) {
    val permission = decision.kind == "permission"
    var customInput by rememberSaveable(sessionId, decision.worker_id, decision.question_id) { mutableStateOf("") }
    val enabled = active && !model.busy
    var selection by rememberSaveable(sessionId, decision.question_id) { mutableStateOf("") }
    Surface(Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp),
        color = if (linear.dark) Color(0xFF171A21) else Color(0xFFF8F9FB)) {
        Column(Modifier.fillMaxWidth().padding(14.dp).testTag("worker-decision-${decision.question_id}"), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                val done = status == "confirmed"
                val badge = when {
                    done -> model.t("✓  已完成决策", "✓  Decision submitted")
                    !active -> cardStatusText(model, status?.takeUnless { it == "pending" } ?: "expired")
                    permission -> model.t("权限受阻", "Permission blocked")
                    else -> model.t("？ 需要决策", "?  Decision required")
                }
                Text(badge, style = MaterialTheme.typography.labelMedium,
                    color = if (done) linear.success else if (!active) linear.secondary else if (permission) linear.warning else linear.link)
                Spacer(Modifier.weight(1f))
                val node = model.nodeDisplayName(decision.node_id, decision.node_name)
                if (!node.isNullOrBlank()) Text(node, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
            }
            if (decision.title.isNotBlank()) Text(decision.title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            val summary = remember(decision.summary) { markdownSummary(decision.summary) }
            if (active && summary.isNotBlank() && summary != decision.title) {
                Text(summary, color = linear.muted, style = MaterialTheme.typography.bodyMedium)
            }
            if (active && permission && (decision.blocked_path != null || decision.guide != null)) {
                Surface(
                    Modifier.fillMaxWidth(), shape = LinearTokens.sm,
                    color = linear.warningSurface, tonalElevation = 0.dp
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
                val options = decision.optionsWithCancellation(model.t("取消任务", "Cancel task"))
                options.filterNot { it.isCancellation }.forEachIndexed { index, option ->
                    DecisionOptionRow(model, index, option.label, option.description, option.recommended, selection == option.id,
                        enabled, Modifier.testTag("worker-decision-option-${option.id}")) { selection = if (it) option.id else "" }
                }
                if (decision.allow_custom_input) DecisionNote(
                    customInput, { customInput = it }, if (permission) model.t("补充说明（选填）", "Additional note (optional)")
                        else model.t("补充说明，或直接输入你的决定（可选）…", "Add a note or enter your own decision…"),
                    enabled = enabled, modifier = Modifier.fillMaxWidth().testTag("worker-decision-input")
                )
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    val cancel = options.first { it.isCancellation }
                    TextButton({ model.submitWorkerDecision(sessionId, message, cancel.id) },
                        modifier = Modifier.testTag("worker-decision-option-${cancel.id}"), enabled = enabled) {
                        Text(model.t("取消任务", "Cancel task"), color = linear.secondary)
                    }
                    Spacer(Modifier.weight(1f))
                    LinearPrimaryButton({ model.submitWorkerDecision(sessionId, message, selection, customInput) },
                        modifier = Modifier.testTag("worker-decision-submit"),
                        enabled = enabled && (selection.isNotBlank() || !permission && decision.allow_custom_input && customInput.isNotBlank())) {
                        Text(model.t("确认提交", "Confirm"))
                    }
                }
            } else if (status == "confirmed") {
                decision.answer?.let { answer ->
                    if (answer.option_label.isNotBlank()) Text(answer.option_label)
                    if (answer.custom_input.isNotBlank()) Text(answer.custom_input, color = linear.secondary)
                }
            }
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
private fun ConversationExecutionCard(model: AppModel, sessionId: String, message: Message, route: ExecutionRoute, active: Boolean, status: String?) {
    var nodeId by remember(route) { mutableStateOf(route.node_id.orEmpty()) }
    var path by remember(route) { mutableStateOf("") }
    val snapshot = model.hosts?.sync?.current
    fun available(id: String) = model.preview || snapshot?.nodes?.get(id)?.canWork == true
    val nodes = route.options.orEmpty().filter { it.online && available(it.id) }.map { option ->
        option.id to (model.nodeDisplayName(option.id, option.name).orEmpty() + if (option.recommended) model.t("（推荐）", " (recommended)") else "")
    }
    val candidates = if (route.status == "ready" && route.node_id != null && available(route.node_id) && nodes.none { it.first == route.node_id })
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
            val allowPath = if (model.preview) nodeId.isNotBlank() && nodeId !in setOf("cloud", "node-cloud")
                else snapshot?.nodes?.get(nodeId)?.capabilities?.workingFolders == true
            if (allowPath) {
                Field(path, { path = it }, model.t("执行目录（选填）", "Execution directory (optional)"), enabled = !model.busy)
            }
            if (route.status in setOf("agent_unavailable", "node_offline")) {
                LinearTextButton(onClick = { model.page = Page.Nodes }) { Text(model.t("检查设备", "Check devices")) }
            }
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                LinearPrimaryButton(onClick = {
                    model.confirmExecution(sessionId, message, ExecutionConfirmation(nodeId, localPath = path.trim().takeIf { allowPath && it.isNotBlank() }))
                }, enabled = !model.busy && candidates.any { it.first == nodeId }) { Text(model.t("确认执行", "Confirm execution")) }
                LinearTextButton(onClick = { model.cancelExecution(sessionId, message) }, enabled = !model.busy) { Text(model.t("取消", "Cancel")) }
            }
        }
    }
}

@Composable
private fun DecisionCard(model: AppModel, card: QuestionCard, message: Message, botId: String, active: Boolean, status: String?) {
    val done = status == "confirmed"
    val bot = model.workspace.bots.find { it.id == botId }
    Surface(Modifier.fillMaxWidth(), shape = RoundedCornerShape(12.dp),
        color = if (linear.dark) Color(0xFF171A21) else Color(0xFFF8F9FB)) {
        Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(when {
                    active -> model.t("？ 需要决策", "?  Decision required")
                    done -> model.t("✓  已完成决策", "✓  Decision submitted")
                    else -> cardStatusText(model, status)
                }, color = if (done) linear.success else linear.link, style = MaterialTheme.typography.labelMedium)
                Spacer(Modifier.weight(1f))
                if (bot != null) Text(model.memberName(bot), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
            }
            Text(card.title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            if (active) {
                if (card.description.isNotBlank()) Text(card.description, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
                val fields = card.fields.ifEmpty {
                    listOf(QuestionField("item", "", "single", listOf(QuestionOption("yes", model.t("确认", "Confirm")))))
                }
                val answers = remember(message.id, fields) {
                    mutableStateMapOf<String, List<String>>().apply { fields.forEach { put(it.id, it.default) } }
                }
                var note by rememberSaveable(message.id) { mutableStateOf("") }
                fields.forEach { field ->
                    if (field.label.isNotBlank()) Text(field.label, style = MaterialTheme.typography.labelMedium)
                    field.options.forEachIndexed { index, option ->
                        val ids = answers[field.id].orEmpty()
                        DecisionOptionRow(model, index, option.label, option.reason, option.recommended, option.id in ids,
                            !model.busy && option.online != false) { checked ->
                            answers[field.id] = when {
                                !checked -> ids - option.id
                                field.mode == "multiple" -> ids + option.id
                                else -> listOf(option.id)
                            }
                        }
                    }
                }
                DecisionNote(note, { note = it }, model.t("补充说明，或直接输入你的决定（可选）…", "Add a note or enter your own decision…"), enabled = !model.busy)
                val text = (fields.mapNotNull { field ->
                    val labels = field.options.filter { it.id in answers[field.id].orEmpty() }.map { it.label }
                    if (labels.isEmpty()) null else (if (field.label.isBlank()) "" else field.label + model.t("：", ": ")) +
                        labels.joinToString(model.t("、", ", "))
                } + note.trim()).filter(String::isNotBlank).joinToString("\n")
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    TextButton({ model.answerTask(message, "canceled", "") }, enabled = !model.busy) {
                        Text(model.t("取消任务", "Cancel task"), color = linear.secondary)
                    }
                    Spacer(Modifier.weight(1f))
                    LinearPrimaryButton({ model.answerTask(message, "done", text) }, enabled = !model.busy && text.isNotBlank()) {
                        Text(model.t("确认提交", "Confirm"))
                    }
                }
            } else if (card.decision.isNotBlank()) Text(card.decision)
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
private fun ActivityDisclosure(
    model: AppModel, id: String, heading: String, status: String, taskId: String?,
    device: Boolean = false, peer: Bot? = null, node: Node? = null,
    detail: @Composable ColumnScope.() -> Unit
) {
    var expanded by rememberSaveable(id) { mutableStateOf(false) }
    val label = when (status) {
        "running" -> if (device) model.t("执行中", "Running") else model.t("协作中", "Collaborating")
        "waiting_user" -> model.t("去确认", "Review")
        else -> statusText(model, status)
    }
    Surface(Modifier.fillMaxWidth(), shape = LinearTokens.md, border = if (device) null else linearBorder, color = linear.panel) {
        Column {
            Row(Modifier.fillMaxWidth().testTag("activity-toggle-$id")
                .clickable(role = Role.Button, onClickLabel = if (expanded) model.t("收起", "Collapse") else model.t("展开", "Expand")) {
                    expanded = !expanded
                }.heightIn(min = if (device) 52.dp else 48.dp).padding(horizontal = 12.dp),
                verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                if (device) NodeTypeIcon(node ?: Node("", "", false, emptyList(), "desktop"), Modifier.size(16.dp))
                else Avatar(model, peer?.let(model::memberName) ?: model.t("派派", "Pai"), peer?.avatarId.orEmpty(),
                    peer?.avatar_file_id.orEmpty(), peer?.avatar_filename.orEmpty(), size = 16.dp)
                Text(heading, Modifier.weight(1f), maxLines = if (device) 2 else 1, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.labelLarge, color = linear.ink)
                WorkStatusLabel(status, label)
                Box(Modifier.rotate(if (expanded) 180f else 0f)) { LinearChevronDown() }
            }
            AnimatedVisibility(expanded) {
                Column(Modifier.fillMaxWidth().padding(start = 12.dp, end = 12.dp, bottom = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(5.dp)) {
                    CompositionLocalProvider(LocalContentColor provides linear.secondary) {
                        ProvideTextStyle(MaterialTheme.typography.bodySmall) { detail() }
                    }
                    val linked = (model.workspace.tasks.orEmpty() + model.workspace.projects.flatMap { it.tasks.orEmpty() })
                        .find { task -> if (taskId != null) task.id == taskId else task.activities.any { it.id == id } }
                    if (linked != null) TextButton(onClick = { model.taskDetail = linked }, modifier = Modifier.testTag("activity-task-$id")) {
                        Text(model.t("查看任务详情", "View task details"))
                    }
                }
            }
        }
    }
}

@Composable
internal fun CollaborationCard(model: AppModel, card: BotCollaboration) {
    val member = model.workspace.bots.find { it.id == card.to_bot_id }
    val name = member?.let(model::memberName) ?: model.t("派派", "Pai")
    val note = card.result_summary.ifBlank { card.error_message.ifBlank { card.progress_note } }
    val title = remember(card.title) { markdownSummary(card.title) }
    ActivityDisclosure(model, card.id, model.t("交办给 ", "Delegated to ") + name + " · " + title, card.status, card.task_id, peer = member) {
        Text(title)
        if (note.isNotBlank()) Text(remember(note) { markdownSummary(note) })
        TextButton(onClick = { model.openChat(card.to_bot_id, card.target_session_id) },
            modifier = Modifier.testTag("collaboration-${card.id}")) { Text(model.t("查看协作会话", "View conversation")) }
    }
}

@Composable
internal fun HandoffRow(model: AppModel, card: HandoffCard, sessionId: String, jump: ((String) -> Unit)? = null) {
    if (jump != null && card.from_kind in listOf("device", "pai")) {
        val current = model.book.sessions.firstOrNull { it.id == sessionId }?.botId
        val device = card.to_kind == "device" || card.from_kind == "device"
        val incoming = !device && !card.receipt && current != null && (card.to_bot_id?.let { it == current }
            ?: model.workspace.bots.any { it.id == current && it.name == card.to_name })
        val source = card.receipt || incoming
        val peerId = if (source) card.from_bot_id else card.to_bot_id
        val raw = if (source) card.from_name else card.to_name
        val peer = if (device) null else model.workspace.bots.firstOrNull { if (peerId != null) it.id == peerId else it.name == raw }
        val name = peer?.let(model::memberName) ?: raw ?: if (device) model.t("设备", "Device") else model.t("派派", "Pai")
        val title = remember(card.title) { markdownSummary(card.title.orEmpty()) }
        val action = when {
            card.receipt -> model.t("收到 $name 回执", "Update from $name")
            incoming -> model.t("收到 $name 的协作", "Received from $name")
            device -> model.t("调用 $name", "Using $name")
            else -> model.t("交办给 $name", "Delegated to $name")
        }
        val suffix = if (source) card.task_code.orEmpty() else title
        ActivityDisclosure(model, card.id, listOf(action, suffix).filter { it.isNotBlank() }.joinToString(" · "),
            card.displayStatus, card.task_id, device, peer) {
            if (title.isNotBlank()) Text(title, fontWeight = FontWeight.Medium)
            if (!card.receipt) {
                Text(remember(card.description) { markdownSummary(card.description) })
                card.progress_note?.takeIf { it.isNotBlank() }?.let { Text(remember(it) { markdownSummary(it) }) }
            }
            if (card.isReference) {
                Text(card.referenceHint(model.display.english()))
                ReferenceDetail(model, card, sessionId)
            } else {
                card.result_summary?.takeIf { it.isNotBlank() }?.let { Text(remember(it) { markdownSummary(it) }) }
                HandoffFiles(model, card, sessionId)
            }
            if (card.receipt && card.reply_to_message_id != null) {
                TextButton(onClick = { jump(card.reply_to_message_id) }) { Text(model.t("回应 ", "Reply to ") + card.task_code.orEmpty()) }
            }
            if (card.active && !incoming) LinearTextButton(onClick = {
                if (device) model.cancelWorker(card.id) else model.cancelCollaboration(card.id)
            }) { Text(model.t("停止", "Stop")) }
        }
        return
    }
    Surface(shape = LinearTokens.md, border = BorderStroke(1.dp, linear.border), color = Color.Transparent) {
        Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (card.receipt && jump != null && card.reply_to_message_id != null) {
                    Text(model.t("回应 ", "Reply to ") + card.task_code.orEmpty(), color = linear.link,
                        modifier = Modifier.clickable { jump(card.reply_to_message_id) }, style = MaterialTheme.typography.labelMedium)
                } else Text(card.task_code.orEmpty(), style = MaterialTheme.typography.labelMedium)
                Spacer(Modifier.weight(1f))
                WorkStatusLabel(card.displayStatus, statusText(model, card.displayStatus))
            }
            val sender = card.from_name ?: if (card.from_kind == "schedule") model.t("定时", "Schedule") else model.t("主人", "Owner")
            Text(sender + " → " + (card.to_name ?: model.t("派派", "Pai")), color = linear.secondary, style = MaterialTheme.typography.labelMedium)
            Text(card.description, style = MaterialTheme.typography.bodyMedium)
            if (card.active) {
                card.progress_note?.takeIf { it.isNotBlank() }?.let { Text(it) }
                if (card.from_kind == "pai") LinearTextButton(onClick = {
                    if (card.to_kind == "device") model.cancelWorker(card.id) else model.cancelCollaboration(card.id)
                }) { Text(model.t("停止", "Stop")) }
            } else if (!card.receipt) card.result_summary?.takeIf { it.isNotBlank() }?.let { Text(it) }
            if (card.receipt || !card.need_callback || card.active) HandoffFiles(model, card, sessionId)
        }
    }
}

@Composable
private fun ReferenceDetail(model: AppModel, card: HandoffCard, sessionId: String) {
    var offset by remember { mutableLongStateOf(0L) }
    var attempt by remember { mutableIntStateOf(0) }
    var text by remember(offset, attempt) { mutableStateOf("") }
    var next by remember(offset, attempt) { mutableStateOf<Long?>(null) }
    var failed by remember(offset, attempt) { mutableStateOf(false) }
    LaunchedEffect(offset, attempt) {
        try {
            if (card.output_report_id != null) {
                val file = HandoffFile("report", card.output_report_id, "", 0, card.task_id)
                val page = model.loadReport(file, offset)
                text = page.text
                next = page.next_offset.takeIf { it < page.report_chars }
            } else {
                text = card.referenceBody.ifEmpty {
                    model.loadCards(requireNotNull(card.task_id), 0, card.id)
                        .first { it.id == card.id && it.task_id == card.task_id }
                        .let { it.referenceBody.ifEmpty { it.description } }
                }
            }
            failed = text.isEmpty()
        } catch (e: kotlin.coroutines.cancellation.CancellationException) { throw e }
          catch (_: Exception) { failed = true }
    }
    when {
        failed -> TextButton(onClick = { attempt++ }) { Text(model.t("读取失败，重试", "Failed to load. Retry")) }
        text.isEmpty() -> CircularProgressIndicator()
        else -> SelectionContainer { Text(remember(text) { markdownSummary(text) }) }
    }
    next?.let { cursor -> TextButton(onClick = { offset = cursor }) { Text(model.t("下一页", "Next page")) } }
    HandoffFiles(model, card, sessionId)
}

@Composable
private fun HandoffFiles(model: AppModel, card: HandoffCard, sessionId: String) {
    val scope = rememberCoroutineScope()
    var page by remember(card.id) { mutableStateOf<ReportPage?>(null) }
    var failed by remember(card.id) { mutableStateOf(false) }
    var selected by remember(card.id) { mutableStateOf<HandoffFile?>(null) }
    fun open(file: HandoffFile, offset: Long) {
        selected = file
        scope.launch {
            try {
                val result = model.loadReport(file, offset)
                if (selected == file) page = result
                failed = false
            } catch (e: kotlin.coroutines.cancellation.CancellationException) { throw e }
              catch (_: Exception) { failed = true }
        }
    }
    card.attachments.orEmpty().filterNot { it.ref == card.output_report_id }.forEach { file ->
        if (file.kind == "report") LinearTextButton(onClick = { open(file, 0) }) { Text(file.display_name) }
        else MessageAttachments(model, sessionId, listOf(Attachment(file.ref, file.display_name,
            "application/octet-stream", file.size, "file", "/api/v1/attachments/${file.ref}/content")))
    }
    if (failed) Text(model.t("附件无法读取", "Cannot read attachment"))
    page?.let { report ->
        Text(report.text, style = MaterialTheme.typography.bodySmall)
        if (report.next_offset < report.report_chars) LinearTextButton(onClick = {
            selected?.let { open(it, report.next_offset) }
        }) { Text(model.t("下一页", "Next page")) }
        LinearTextButton(onClick = { page = null }) { Text(model.t("收起", "Close")) }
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

@Composable
private fun ChatThinkingLabel(title: String) {
    val animation = rememberInfiniteTransition(label = "thinking")
    val phase by animation.animateFloat(0f, 1f, infiniteRepeatable(tween(1200, easing = LinearEasing)), label = "dots")
    val ink = linear.secondary
    Canvas(Modifier.testTag("chat-thinking").clearAndSetSemantics { contentDescription = title }
        .background(linear.panel, LinearTokens.lg).size(46.dp, 24.dp)) {
        repeat(3) { index ->
            val wave = if (!android.animation.ValueAnimator.areAnimatorsEnabled()) 0f else kotlin.math.sin((phase - index * .14f) * 2 * Math.PI).toFloat().coerceAtLeast(0f)
            drawCircle(ink.copy(alpha = .45f + .55f * wave), 2.5.dp.toPx(),
                Offset(center.x + (index - 1) * 9.dp.toPx(), center.y - wave * 3.dp.toPx()))
        }
    }
}

@Composable
internal fun WorkerProgressCard(model: AppModel, worker: SessionWorker) {
    val task = model.workspace.workers.firstOrNull { it.id == worker.id }
    val node = model.workspace.nodes.firstOrNull { it.node_id == task?.node_id }
    val note = worker.error.ifBlank { worker.summary.ifBlank { task?.log_summary.orEmpty() } }
    val title = remember(task?.task) { markdownSummary(task?.task.orEmpty()) }
    val name = node?.let(model::nodeDisplayName) ?: model.t("设备", "Device")
    val heading = model.t("调用 $name", "Using $name") + if (title.isBlank()) "" else " · $title"
    ActivityDisclosure(model, worker.id, heading, worker.status, worker.task_id ?: task?.task_id, device = true, node = node) {
        if (title.isNotBlank()) Text(title)
        if (note.isNotBlank()) Text(remember(note) { markdownSummary(note) })
        else if (title.isEmpty()) Text(statusText(model, worker.status))
    }
}

fun statusText(model: AppModel, status: String) = when (status) {
    "planned", "todo", "doing", "needs-you", "blocked", "done", "canceled" -> projectTaskStatusLabel(model, status)
    "waiting_user" -> projectTaskStatusLabel(model, "needs-you")
    "running" -> model.t("进行中", "In Progress")
    "succeeded", "completed" -> model.t("已完成", "Completed")
    "queued" -> model.t("排队中", "Queued")
    "failed" -> model.t("失败", "Failed")
    "cancelled" -> model.t("已取消", "Canceled")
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
