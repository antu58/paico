@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.SystemClock
import android.view.ActionMode
import android.view.Window
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.ui.draw.rotate
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.ui.draw.alpha
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.semantics.text
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.ui.semantics.selected
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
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
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.ui.Alignment
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.graphics.BlendMode
import androidx.compose.ui.graphics.CompositingStrategy
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.SubcomposeLayout
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.DialogWindowProvider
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
internal fun BotScreen(model: AppModel, layout: WorkspaceLayout) {
    val wide = layout.wide
    val dual = layout.dual
    val canInspect = layout.inspectorWidth > 0.dp
    val hosts = model.hosts
    val restoredRealText = rememberSaveable(model.workspaceAccount?.subject,
        saver = listSaver<List<String>, String>(save = { model.exportRealComposerText() }, restore = { it })) {
        emptyList<String>()
    }
    LaunchedEffect(restoredRealText) { model.importRealComposerText(restoredRealText) }
    var phoneChat by rememberSaveable { mutableStateOf(wide) }
    var collapsed by rememberSaveable { mutableStateOf(false) }
    val pushNavigation = model.pushNavigationVersion
    var detailsOpen by rememberSaveable(pushNavigation) { mutableStateOf(false) }
    var createMember by remember(hosts, pushNavigation) { mutableStateOf(false) }
    fun startCreation() {
        hosts?.waitingFor = null
        hosts?.startCreation()
        createMember = true
    }
    val chatState = key(model.topics) { rememberSaveableStateHolder() }
    var deleteMember by remember(pushNavigation) { mutableStateOf<Bot?>(null) }
    LaunchedEffect(model.chatNavigation) {
        if (model.chatNavigation < 0) {
            phoneChat = false
            detailsOpen = false
            model.consumeChatNavigation()
        } else if (model.chatNavigation > 0) {
            phoneChat = true
            detailsOpen = false
            model.consumeChatNavigation()
        }
    }
    val bot = model.workspaceBots.find { it.id == model.selection.bot }
    val waiting = hosts?.waitingFor
    val selectedSetup = bot?.id?.takeIf { (wide || phoneChat) && hosts?.preparing(it) == true }
    val setupId = waiting ?: selectedSetup
    val detailMember = bot?.takeIf { setupId == null && detailsOpen }
    val details = detailMember != null
    LaunchedEffect(details, bot?.id) {
        if (!details) detailsOpen = false
        if (bot == null) phoneChat = false
    }
    val realConversation = model.book.sessions.find { it.id == model.selection.conversation && it.botId == bot?.id }
    val conversation = realConversation ?: model.draftRow(model.selection)
    fun open(id: String, session: String) {
        hosts?.waitingFor = id.takeIf { hosts?.preparing(id) == true }
        if (model.selection != Selection(id, session)) model.selectSession(id, session)
        if (!canInspect) detailsOpen = false
        phoneChat = true
    }
    val chatVisible = (wide || phoneChat) && bot != null
    if (chatVisible && setupId == null) ObserveTopics(model, bot.id)
    ReportDetailVisibility(!wide && (phoneChat || waiting != null))
    fun backToList() {
        hosts?.waitingFor = null
        model.leaveComposer()
        phoneChat = false
        if (model.searchConversation == model.selection) model.page = Page.Search
    }
    BackHandler(wide && !details && model.searchConversation == model.selection) {
        model.globalSearchOpen = true
        model.searchConversation = null
    }
    BackHandler(!wide && !details && (phoneChat || waiting != null), onBack = ::backToList)
    val membersState = rememberLazyListState()

    val covered = details && !canInspect
    val listWidth = layout.listWidth
    val showMemberList = if (wide) bot == null || !collapsed else !phoneChat && waiting == null
    val reading = setupId == null && chatVisible
    DisposableEffect(reading, realConversation?.id) {
        model.viewConversation(if (reading) realConversation?.id.orEmpty() else "")
        onDispose { model.viewConversation("") }
    }
    Row(Modifier.fillMaxSize().background(linear.canvas)) {
        if (showMemberList) {
            Box(if (wide) Modifier.width(listWidth).workspaceList() else Modifier.fillMaxSize()) {
                MemberList(
                    model, wide, open = ::open, create = ::startCreation, listState = membersState,
                    collapse = if (!wide || bot == null) null else ({ collapsed = true })
                )
            }
        }
        if (dual != null) Spacer(Modifier.width(dual.end - dual.start + if (showMemberList) 0.dp else listWidth))
        if (hosts != null && setupId != null) {
            Column(Modifier.weight(1f).fillMaxHeight()) {
                val title = model.t("新建派派", "New Pai")
                if (!wide) PageTopBar(model, title, back = ::backToList)
                else LinearTopBar(title = { Text(title) }, expandedHeight = 52.dp, navigationIcon = {
                    if (!showMemberList) PanelToggle(model, false) { collapsed = false }
                }, actions = {
                    if (waiting != null && waiting != selectedSetup)
                        LinearIconAction("×", model.t("关闭", "Close")) { hosts.waitingFor = null }
                })
                key(setupId) { PaiSetup(model, hosts, setupId) }
            }
        } else if (chatVisible) {
            Column(Modifier.weight(1f).fillMaxHeight()) {
                var topEdge by remember { mutableStateOf(0.dp) }
                Column(Modifier.chatHeaderEdge { topEdge = it }
                    .then(if (wide) Modifier.testTag("session-tab-bar").padding(top = 4.dp) else Modifier)) {
                    ChatHeader(model, bot, conversation, wide, paused = covered || model.canvasWindow != null,
                        inspector = if (canInspect) details else null,
                        back = if (!wide) ::backToList else if (showMemberList) null else ({ collapsed = false }),
                        onDetails = { phoneChat = true; detailsOpen = !details })
                    SessionTabStrip(model) { open(it.bot, it.conversation) }
                }
                Box(Modifier.weight(1f).fillMaxWidth().testTag("chat-pane")) {
                    chatState.SaveableStateProvider(conversation?.id ?: "main:${bot.id}") {
                        Chat(model, bot, conversation, wide, topEdge, covered = covered)
                    }
                }
            }
        } else if (wide || phoneChat) {
            if (wide && model.workspaceBots.isEmpty()) EmptyPais(model, Modifier.weight(1f), ::startCreation)
            else RiverEmpty(model, River.Call, model.t("选择一个派派", "Select a Pai"), Modifier.weight(1f))
        }
        // Keep one composition slot across all three presentations, including secondary editors.
        if (detailMember != null) key(detailMember.id) {
            MemberDetails(model, detailMember, layout, deleteMember != null,
                deleteMember = { deleteMember = detailMember }, close = { detailsOpen = false },
                select = { open(detailMember.id, it) })
        }
    }
    when {
        createMember -> PaiForm(model) { createMember = false }
        hosts?.guide == GuideStep.Device -> HostAccessGuide(model.display.english(), hosts.sync, hosts.refreshing,
            hosts.failed, model::refreshHosts, hosts.extensions) { model.finishGuide(hosts) }
        hosts?.guide == GuideStep.Invite -> {
            fun skip() = model.finishGuide(hosts)
            LinearDialog(onDismissRequest = ::skip,
                title = { Text(model.t("使用教学", "Getting started")) },
                text = { Text(model.t("要创建第一位派派吗？", "Create your first Pai?")) },
                confirmButton = { LinearPrimaryButton(hosts::startCreation, Modifier.testTag("pai-guide-create")) {
                    Text(model.t("新建派派", "New Pai"))
                } },
                dismissButton = { LinearTextButton(::skip) { Text(model.t("暂不", "Not now")) } })
        }
        hosts?.guide == GuideStep.Create -> PaiForm(model, guided = true) { model.finishGuide(hosts) }
    }
    model.titleEditor?.let { SessionTitleSheet(model, it) }
    model.topics.editor?.let { TopicEditorDialog(model, it) }
    deleteMember?.let { member ->
        if (!model.busy && model.workspaceBots.none { it.id == member.id && it.name == member.name }) {
            LaunchedEffect(member.id) {
                deleteMember = null
                phoneChat = false
                detailsOpen = false
            }
        } else DeleteMemberDialog(model, member, close = { deleteMember = null }, deleted = {
            phoneChat = false
            detailsOpen = false
        })
    }
}

// Both row trailing slots share the top bar right inset and center line.
private val SidebarSlot = 48.dp
// List outer inset (8dp) + this inset (8dp) matches LinearTopBar title.
private val SidebarLeadingInset = 8.dp

@Composable
private fun EmptyPais(model: AppModel, modifier: Modifier, create: () -> Unit) {
    val title = model.workspaceEmptyTitle(model.t("还没有派派", "No Pais yet"))
    RiverEmpty(model, River.Call, title, modifier.testTag("member-list-empty")) {
        LinearTextButton(create, Modifier.testTag("empty-new-pai"), enabled = !model.busy) {
            Text(model.t("新建派派", "New Pai"))
        }
    }
}

@Composable
private fun MemberList(
    model: AppModel, wide: Boolean,
    open: (String, String) -> Unit, create: () -> Unit, listState: LazyListState,
    collapse: (() -> Unit)?
) {
    Column(Modifier.fillMaxSize()) {
        LinearTopBar(title = {
            if (wide) Text(pageTitle(model, Page.Bots), fontSize = 17.sp, fontWeight = FontWeight.Bold,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            else Text(pageTitle(model, Page.Bots))
        }, expandedHeight = if (wide) 56.dp else navigationBarHeight,
            containerColor = Color.Transparent,
            navigationIcon = { if (collapse != null) PanelToggle(model, true, toggle = collapse) }, actions = {
            if (!wide) GlobalSearchAction(model)
            LinearIconAction(
                glyph = "+",
                description = model.t("新建派派", "New Pai"),
                onClick = create,
                modifier = Modifier.testTag("create-pai"),
                enabled = !model.busy
            )
        })
        if (model.workspaceBots.isEmpty()) {
            if (wide) RiverEmpty(model, River.Drift, model.workspaceEmptyTitle(model.t("暂无派派", "No Pais")), Modifier.weight(1f))
            else EmptyPais(model, Modifier.weight(1f), create)
        } else {
            LazyColumn(
                Modifier.weight(1f).fillMaxWidth().testTag("member-list"),
                state = listState,
                contentPadding = PaddingValues(start = 8.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                items(model.workspaceBots.sortedByDescending { it.kind == "secretary" }, key = { it.id }) { member ->
                    val preparing = model.hosts?.preparing(member.id) == true
                    if (!preparing && member.deletingAt.isEmpty()) ObserveTopics(model, member.id)
                    val main = model.topics.main(member.id)
                    val active = main != null && main.id == model.selection.conversation
                    val sessions = if (preparing) emptyList() else model.memberShortcuts(member.id)
                    val deleting = member.deletingAt.isNotEmpty()
                    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Row(
                            Modifier.fillMaxWidth().heightIn(min = SidebarSlot).sidebarRow(wide, active),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Row(
                                Modifier.weight(1f).heightIn(min = SidebarSlot)
                                    .testTag("member-row-${member.id}").semantics { heading(); selected = active }
                                    .clickable(enabled = !deleting, role = Role.Button,
                                        onClickLabel = model.t("打开主会话", "Open Main")) {
                                        open(member.id, if (preparing) "" else main?.id.orEmpty())
                                    }
                                    .padding(start = SidebarLeadingInset, top = 4.dp, bottom = 4.dp),
                                verticalAlignment = Alignment.CenterVertically
                            ) {
                                Avatar(model, member, size = 30.dp, modifier = Modifier.testTag("pai-avatar-${member.id}"))
                                Spacer(Modifier.width(7.dp))
                                Text(model.memberName(member), Modifier.weight(1f).paiStatus(model, member),
                                    style = if (wide) MaterialTheme.typography.bodyMedium.copy(fontSize = 15.sp) else LinearTokens.body,
                                    fontWeight = if (wide && active) FontWeight.Bold else FontWeight.SemiBold,
                                    color = if (wide && !active) linear.muted else linear.ink,
                                    maxLines = 1, overflow = TextOverflow.Ellipsis)
                                if (main != null && !preparing) SidebarIndicator(model, main, active)
                            }
                            if (preparing) {
                                val failed = model.hosts?.failedSetup(member.id) != null
                                Text(if (failed) model.t("配置失败", "Setup failed") else model.t("配置中", "Setting up"),
                                    Modifier.padding(end = 8.dp), style = MaterialTheme.typography.labelSmall,
                                    color = if (failed) linear.danger else linear.secondary)
                                return@Row
                            }
                        }
                        sessions.forEach { session ->
                            SidebarConversationRow(model, session, wide,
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

private fun Conversation.topicPreview(model: AppModel): String {
    val card = messages.lastOrNull()?.takeIf { it.text.isBlank() }?.task_card
    if (card == null) return markdownSummary(preview).takeIf { it != sessionTitle(model, this) }.orEmpty()
    val incoming = card.incoming(botId)
    val peer = if (incoming) card.from_name else card.to_name
    return card.line(peer.orEmpty(), model.display.english(), incoming).label
}

@Composable
private fun SidebarConversationRow(model: AppModel, session: Conversation, wide: Boolean, selected: Boolean, open: () -> Unit) {
    val state = sidebarRingState(session, model.workspace)
    val emphasized = selected || state != SessionRingState.CompletedRead
    val compact = wide && session.topicStatus != null
    val stackLabel = compact && (state == SessionRingState.NeedsYou || session.id in model.textDraftIds) &&
        LocalWorkspaceListWidth.current < 105.dp + with(LocalDensity.current) { 13.sp.toDp() * 10 }
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).sidebarRow(wide, selected)
            .semantics { this.selected = selected }
            .testTag("conversation-row-${session.id}").combinedClickable(
                onClick = open, onLongClickLabel = model.titleLabel(),
                onLongClick = if (model.canEditTitle(session)) ({ model.editTitle(session) }) else null)
            .padding(start = SidebarLeadingInset),
        verticalAlignment = Alignment.CenterVertically
    ) {
        if (wide) Spacer(Modifier.width(30.dp)) else Text("#", Modifier.width(30.dp).clearAndSetSemantics {}, textAlign = TextAlign.Center, fontSize = 16.sp,
            color = linear.weak)
        Spacer(Modifier.width(7.dp))
        Row(Modifier.weight(1f), horizontalArrangement = Arrangement.spacedBy(5.dp),
            verticalAlignment = Alignment.CenterVertically) {
            val title = Modifier.weight(1f, fill = false)
            Column(title) {
                Text(sessionTitle(model, session), maxLines = 1, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.bodyMedium, fontSize = 14.sp,
                    fontWeight = when {
                        !selected -> FontWeight.Normal
                        wide -> FontWeight.SemiBold
                        else -> FontWeight.Medium
                    }, color = if (emphasized) linear.ink else linear.secondary)
                if (session.collaborationId != null || session.handoffPreview || session.messages.lastOrNull()?.task_card != null) {
                    val preview = session.topicPreview(model)
                    if (preview.isNotEmpty()) Text(preview, maxLines = 1, overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                }
                if (wide) ConnectorSource(model, session)
                if (stackLabel) SidebarIndicator(model, session, selected, state, compact = true)
            }
            if (!wide) ConnectorSource(model, session)
        }
        if (!stackLabel) SidebarIndicator(model, session, selected, state, compact)
    }
}

@Composable
private fun SidebarIndicator(
    model: AppModel, session: Conversation, selected: Boolean, state: SessionRingState = sidebarRingState(session, model.workspace),
    compact: Boolean = false
) {
    val mark = Modifier.testTag("session-ring-${session.id}")
    val slot = if (compact) Modifier else Modifier.widthIn(min = SidebarSlot).height(SidebarSlot)
    Box(slot.testTag("sidebar-status-slot-${session.id}"),
        contentAlignment = Alignment.Center) {
        when {
            state == SessionRingState.NeedsYou -> Text(state.label(model.display.english()),
                mark.padding(horizontal = if (compact) 0.dp else 8.dp).background(linear.dangerSurface, CircleShape).padding(horizontal = 7.dp, vertical = 2.dp),
                maxLines = 1, style = MaterialTheme.typography.labelSmall, color = linear.danger)
            state != SessionRingState.CompletedRead -> SidebarStatusGlyph(model, state, if (compact) mark.padding(start = 6.dp) else mark, unread = session.unread)
            !selected && session.isMain == false && session.id in model.textDraftIds ->
                Text(model.t("草稿", "Draft"), Modifier.padding(horizontal = if (compact) 0.dp else 8.dp), style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight(550), color = linear.draftPrefix)
        }
    }
}

@Composable
internal fun ConversationRow(
    model: AppModel, session: Conversation, selected: Boolean, cleanup: (SessionCleanup) -> Unit, open: () -> Unit
) {
    val reveal = remember { BringIntoViewRequester() }
    LaunchedEffect(session.id, selected) { if (selected) reveal.bringIntoView() }
    Row(
        Modifier.fillMaxWidth().bringIntoViewRequester(reveal)
            .semantics { this.selected = selected }
            .clip(LinearTokens.sm)
            .background(if (selected) linear.selectionBg.copy(alpha = .55f) else Color.Transparent)
            .testTag("conversation-row-${session.id}")
            .clickable(role = Role.Button, onClick = open)
            .padding(start = 10.dp, end = 0.dp, top = 4.dp, bottom = 4.dp)
            .heightIn(min = 48.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp)
    ) {
        val title = sessionTitle(model, session)
        Column(Modifier.weight(1f).heightIn(min = 40.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                Text(
                    title, Modifier.weight(1f),
                    style = MaterialTheme.typography.bodyMedium, color = linear.ink,
                    fontWeight = if (session.unread || selected) FontWeight.SemiBold else FontWeight.Normal
                )
                ConnectorSource(model, session)
                if (session.ringState() != SessionRingState.CompletedRead) SessionStatusRing(model, session)
                messageTime(session.lastMessageAt, today = LocalDate.now(), compact = true)?.let {
                    Text(it.substringBefore(' '), style = MaterialTheme.typography.labelSmall, color = linear.muted)
                }
            }
            val last = session.realMessages.lastOrNull()
            val summary = when (val card = last?.topicCard) {
                is TopicCard.Context -> card.summary
                is TopicCard.Directed -> card.conclusion.orEmpty()
                is TopicCard.Split -> card.title
                null -> session.topicPreview(model).ifBlank { last?.text.orEmpty() }
            }.trim()
            val source = model.workspaceBots.firstOrNull { it.id == session.sourceBotId }?.let(model::memberName)
            if (session.id in model.textDraftIds) {
                DraftPreview(model, session, compact = false)
            } else if (source != null && (summary.isBlank() || summary == title)) {
                Text(
                    model.t("来自 $source", "From $source"),
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.labelSmall, color = linear.secondary
                )
            } else if (summary.isNotBlank() && summary != title) {
                Text(
                    summary,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.labelSmall, color = linear.secondary
                )
            }
        }
        SessionActions(model, session, cleanup)
    }
}

internal fun sessionTitle(model: AppModel, s: Conversation) = when {
    s.isMain == true -> model.t("主会话", "Main")
    s.title.isBlank() || s.topicStatus == null && s.title in listOf("新会话", "当前会话", "New conversation") ->
        model.t("新会话", "New conversation")
    else -> s.title
}

@Composable
private fun ChatHeader(model: AppModel, member: Bot, conversation: Conversation?, wide: Boolean, paused: Boolean, inspector: Boolean?, back: (() -> Unit)?, onDetails: () -> Unit) {
    val source = conversation?.let { sourceLabel(model, it) }
    CenterAlignedTopAppBar(
        modifier = Modifier.testTag("page-top-bar"),
        expandedHeight = if (source == null) 63.dp else 63.dp + 20.dp * LocalDensity.current.fontScale,
        windowInsets = WindowInsets(0, 0, 0, 0),
        colors = TopAppBarDefaults.topAppBarColors(
            containerColor = Color.Transparent, scrolledContainerColor = Color.Transparent, titleContentColor = linear.ink,
            navigationIconContentColor = linear.secondary, actionIconContentColor = linear.secondary
        ),
        title = {
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                PaiHeaderAvatar(model, member, paused)
                source?.let { Text(it, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelSmall, color = linear.muted) }
            }
        },
        navigationIcon = {
            if (back != null) {
                if (wide) PanelToggle(model, false, toggle = back)
                else LinearIconAction("‹", model.t("返回列表", "Back to list"), back)
            }
        },
        actions = {
            if (inspector != null) PanelToggle(model, inspector, details = true, toggle = onDetails)
            else LinearIconAction("⋯", model.t("详情", "Details"),
                Modifier.testTag(if (wide) "tablet-member-details" else "phone-member-details").rotate(90f),
                onClick = onDetails)
        }
    )
}

@Composable
private fun Chat(
    model: AppModel, member: Bot, conversation: Conversation?, wide: Boolean, topEdge: Dp, covered: Boolean
) {
    val drafts = model.drafts(conversation?.id.orEmpty())
    if (conversation != null && conversation.isMain == false && conversation.connectorKind.isBlank()) {
        val topics = model.topics
        LaunchedEffect(topics, conversation.id, topics.selectedRevision) { topics.checkSelected(conversation) }
    }
    val scope = rememberCoroutineScope()
    var highlighted by remember(conversation?.id) { mutableStateOf<String?>(null) }
    val highlightPulse = remember(conversation?.id) { Animatable(1f) }
    LaunchedEffect(highlighted) {
        highlightPulse.snapTo(1f)
        if (highlighted != null) {
            delay(650)
            highlightPulse.animateTo(0f, tween(850))
            highlighted = null
        }
    }
    val result = remember(conversation?.id, model.filePreviewEpoch, model.activeRepository, model.media.generation) { mutableStateOf<Pair<ChatResult, MediaPlayhead?>?>(null) }
    val visibleReplies = remember(conversation?.id, conversation?.historyClearedThrough, model.activeRepository, model.media.generation) { mutableMapOf<String, String>() }
    val window = conversation?.window
    val slot = conversation?.takeIf { window == null }?.let { chat ->
        model.streamRow(chat.id)?.takeIf { model.liveChatStreams.entryFor(chat) != null }
    }
    val live = remember(slot) {
        slot?.takeIf { it.visible }?.let { Message("assistant", "", "stream-${it.turn}", turnId = it.turn, thinkingMillis = it.thinkingMillis) }
    }
    val local = conversation?.takeIf { window == null }?.let(model::localSends).orEmpty().filter {
        it.failed || !it.explicitQueue
    }
    val waiting = remember(slot, conversation) {
        if (live == null && conversation != null)
            model.liveChatStreams.waitingRow(conversation)
        else null
    }
    val reserved = local.filter { it.canvas != null }.map { it.key }
    val messages = remember(conversation?.visibleMessages, conversation?.activeTurnId, live, waiting, reserved) {
        val queued = conversation?.waitingQueue.orEmpty().mapTo(mutableSetOf()) { it.id }
        chatTimeline(conversation?.visibleMessages.orEmpty(), live ?: waiting).filterNot { it.toolSteps != null || it.id in queued || it.role == "user" && it.clientMessageId in reserved }
    }
    val answers = remember(messages) {
        messages.filter { it.role == "user" && it.quote?.content != null }
            .associate { it.quote!!.message_id to it.id }
    }
    val bottomIndex = messages.size + local.size
    val searchTarget = model.searchMessageTarget?.takeIf { it.sessionId == conversation?.id }
    val list = key(conversation?.id) { rememberLazyListState(if (searchTarget == null) bottomIndex else 0) }
    val searchIndex = searchTarget?.let { target ->
        messages.indexOfFirst { it.id == target.messageId }.takeIf { it >= 0 }
    } ?: -1
    var followBottom by rememberSaveable(conversation?.id) { mutableStateOf(searchTarget == null) }
    LaunchedEffect(list, conversation?.id, conversation?.earlierCursor, searchTarget) {
        val row = conversation ?: return@LaunchedEffect
        if (searchTarget != null) {
            if (searchIndex < 0) model.loadHistory(row.id, target = searchTarget.messageId)
            return@LaunchedEffect
        }
        val before = row.earlierCursor?.takeIf { it.isNotEmpty() } ?: return@LaunchedEffect
        snapshotFlow { !followBottom && list.isScrollInProgress && list.firstVisibleItemIndex == 0 }
            .collect { if (it) model.loadHistory(row.id, before = before) }
    }
    LaunchedEffect(conversation?.id, followBottom, window != null, searchTarget, covered) {
        conversation?.let { model.setReadingEarlier(it.id, covered || !followBottom || window != null || searchTarget != null) }
    }
    LaunchedEffect(searchTarget, searchIndex) {
        if (searchTarget != null && searchIndex >= 0) {
            followBottom = false
            highlighted = null
            list.animateScrollToItem(searchIndex)
            highlighted = searchTarget.messageId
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
    val latestMessages by rememberUpdatedState(messages)
    LaunchedEffect(list, conversation?.id) {
        fun layout() = with(list.layoutInfo) {
            // A new line can consume bottom padding while chat-bottom is still visible.
            val tail = visibleItemsInfo.lastOrNull { it.index == totalItemsCount - 2 }
            Triple(totalItemsCount, latestContent, viewportSize to tail?.size)
        }
        var previous = layout()
        var previousMessages = latestMessages
        // A scroll away from the bottom without a layout change also covers wheel and accessibility scrolling.
        snapshotFlow { layout() to list.canScrollForward }.conflate().collect { (current, canScroll) ->
            val count = current.first
            if (count > 0 && model.searchMessageTarget?.sessionId != conversation?.id) {
                when {
                    !canScroll -> followBottom = true
                    current == previous || (count == previous.first && current.third.second == null) -> followBottom = false
                    followBottom && count > 1 && !latestMessages.onlyPillsInserted(previousMessages, count - previous.first) ->
                        list.requestScrollToItem(count - 1)
                }
            }
            previousMessages = latestMessages
            previous = current
        }
    }
    Column(Modifier.fillMaxSize().background(linear.canvas)) {
        if (conversation == null) {
            Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                TopicPageStatus(model, member.id, false)
            }
            return@Column
        }
        val transcript = @Composable {
            if (messages.isEmpty() && local.isEmpty()) {
                RiverEmpty(model, River.Call, model.t("开启新对话", "Start a conversation"), Modifier.fillMaxSize().testTag("chat-history-empty"))
            } else {
                LazyColumn(
                    Modifier.fillMaxSize().testTag("chat-history").chatTopEdge(topEdge, linear.canvas),
                    state = list,
                    contentPadding = PaddingValues(
                        start = if (wide) 24.dp else 14.dp, end = if (wide) 24.dp else 14.dp,
                        top = topEdge + (if (wide) 20.dp else 16.dp), bottom = 52.dp
                    ),
                    verticalArrangement = Arrangement.spacedBy(16.dp),
                    horizontalAlignment = Alignment.CenterHorizontally
                ) {
                    itemsIndexed(messages, key = { index, message ->
                        message.clientMessageId?.takeIf { message.role == "user" && it.isNotBlank() }?.let { "intent:$it:${message.quote?.message_id.orEmpty()}" }
                            ?: message.id.ifBlank { "local-$index" }
                    }, contentType = { _, message ->
                        when {
                            message === live || message === waiting -> "live"
                            message.topicCard != null -> "topic"
                            message.task_card != null -> "task"
                            message.question_card != null || message.execution_route != null -> "decision"
                            else -> message.role
                        }
                    }) { _, message ->
                        Box(Modifier.widthIn(max = 756.dp).fillMaxWidth()) {
                            val card = message.topicCard
                            if (card != null && (card !is TopicCard.Split || conversation.isMain == true) &&
                                (card !is TopicCard.Context || conversation.isMain == false)) {
                                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                                    TopicMessageCard(model, conversation, card, message.text)
                                    MessageAttachments(model, conversation.id, message.attachments, message)
                                    message.localFiles.forEach { DeviceFileChip(model, it) }
                                }
                                return@Box
                            }
                            if (message.hasSystemPill) {
                                SystemMessagePill(message, model.display.english())
                                return@Box
                            }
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
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalAlignment = Alignment.Top
                                ) {
                                    val turn = message.turnId
                                    var liveText by remember(visibleReplies, message.id, message.fullTextLength) {
                                        mutableStateOf(if (message.fullTextLength != null && turn != null) visibleReplies[turn] else null)
                                    }
                                    val provisional = liveText?.let {
                                        !it.startsWith(message.text) || it.codePointCount(0, it.length) != message.fullTextLength
                                    } == true
                                    var retrySync by remember(visibleReplies, message.id) { mutableStateOf(false) }
                                    if (provisional && turn != null && !retrySync) LaunchedEffect(visibleReplies, message.id) {
                                        val full = model.loadOriginal(conversation.id, message.id) {
                                            visibleReplies.remove(turn)
                                            liveText = null
                                        }
                                        if (full != null) {
                                            visibleReplies[turn] = full
                                            liveText = full
                                        } else if (liveText != null) retrySync = true
                                    }
                                    val text = liveText ?: message.transcriptText
                                    AssistantMessageContent(model, message, Modifier.weight(1f),
                                        copyText = text.takeIf { (message.fullTextLength == null || liveText != null && !provisional) && message.id != live?.id && message.id != waiting?.id && message.isSettled }) {
                                        if (message.isQuestion && message.card_status == "confirmed") ReplyBadge(model, message, answers[message.id])
                                        if (message.question_card?.receipt_failed == true)
                                            Text(model.t("答复后续处理已中断", "Follow-up interrupted"), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
                                        message.task_card?.let { card ->
                                            HandoffRow(model, card, conversation.id, model::locateMessage)
                                            return@AssistantMessageContent
                                        }
                                        message.question_card?.collaboration?.let { embedded ->
                                            CollaborationCard(model, model.workspace.collaborations.firstOrNull { it.id == embedded.id } ?: embedded)
                                            return@AssistantMessageContent
                                        }
                                        message.quote?.let { QuoteLink(model, it, session = conversation) }
                                        message.thinkingMillis?.takeIf { message.activityTurnId == null && message.question_card == null && message.task_card == null }?.let { thinkingLabel(it, model.display.english(), complete = true) }?.let {
                                            Text(it, color = linear.secondary, style = MaterialTheme.typography.labelSmall)
                                        }
                                        if (message.id == waiting?.id) {
                                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                                                ChatThinkingLabel(model.t("正在思考", "Thinking"))
                                                if (slot != null && slot.turn == conversation.activeTurnId &&
                                                    model.liveChatStreams.entries[conversation.id]?.stream?.botId == member.id &&
                                                    "stop:${slot.turn}" !in model.chatControlsInFlight && "all:${conversation.id}" !in model.chatControlsInFlight &&
                                                    model.hosts?.sync?.isOffline(member) != true)
                                                    slot.thinkingSince?.let { ChatThinkingTime(it, model.display.english()) }
                                            }
                                        } else if (message.id == live?.id && slot != null) LiveReply(model, slot, visibleReplies)
                                        else if (message.pendingAnswer && message.replyTarget != null && text != null) {
                                            Box(Modifier.clickable(role = Role.Button, onClickLabel = model.t("回复", "Reply")) {
                                                model.setReply(conversation.id, message)
                                            }.heightIn(min = 48.dp), contentAlignment = Alignment.CenterStart) {
                                                CompositionLocalProvider(LocalPictureMessage provides message) {
                                                    MessageTypography(model) { SharedMarkdown(model, text, reply = message.role == "assistant") }
                                                }
                                            }
                                        }
                                        else if (text != null && (text != message.resource?.title || message.resource.kind == "transfer"))
                                            MessageTypography(model) {
                                                val links = remember(message, result) {
                                                    if (message.resourceLinks.isEmpty()) null else ResultLinks(message.results, reveal = { anchor ->
                                                        followBottom = false
                                                        scope.launch { withFrameNanos { }; anchor.bringIntoView() }
                                                    }) { file, player ->
                                                        followBottom = false
                                                        result.value = file to player
                                                    }
                                                }
                                                CompositionLocalProvider(LocalResultLinks provides links, LocalPictureMessage provides message) {
                                                    if (message.fullTextLength != null && liveText == null)
                                                        MessageBody(model, conversation.id, message, text)
                                                    else SharedMarkdown(model, text, reply = message.role == "assistant")
                                                }
                                            }
                                        if (retrySync) TextButton(onClick = { retrySync = false }) {
                                            Text(model.t("重试同步", "Retry sync"))
                                        }
                                        message.resource?.let { card ->
                                            key(model.activeRepository, model.workspaceAccount?.user_id, conversation.id, conversation.topicStatus, card.id) {
                                                MessageResourceCard(model, conversation.id, card) { result.value = it to null }
                                            }
                                        }
                                        MessageAttachments(model, conversation.id, message.attachments, message)
                                        message.localFiles.forEach { DeviceFileChip(model, it) }
                                        MessageStatusFooter(model, conversation, message, user = false)
                                        message.question_card?.takeUnless { message.isQuestion }?.let { card ->
                                            when {
                                                card.kind == "workspace-action" && (!card.validAction || !message.bound || message.execution_route != null) ->
                                                    Text(model.t("无法处理此申请。", "This request is unavailable."), color = linear.secondary)
                                                message.isPaiProposal -> PaiProposalCard(model, conversation.id, message, card)
                                                message.isApproval -> ApprovalCard(model, conversation.id, message, card)
                                                card.kind == "workspace-action" && card.workspace_action != null -> WorkspaceActionCard(
                                                    model = model,
                                                    sessionId = conversation.id,
                                                    message = message,
                                                    card = card,
                                                    action = card.workspace_action,
                                                    canSubmit = message.pendingWorkspaceAction && !model.isGenerating(conversation) && !model.busy,
                                                    status = message.card_status
                                                )
                                                card.kind == "worker-decision" -> card.worker_decision?.let { decision ->
                                                    WorkerDecisionCard(model, conversation.id, message, decision, message.pendingWorkerDecision, message.card_status)
                                                } ?: LinearStatus(cardStatusText(model, "expired"))
                                                card.kind == "item-decision" -> DecisionCard(model, card, message, conversation.botId, active, message.card_status)
                                            }
                                        }
                                        message.execution_route?.takeUnless { message.question_card?.kind == "workspace-action" }?.let { route ->
                                            ConversationExecutionCard(model, conversation.id, message, route, active, message.card_status) { followBottom = false }
                                        }
                                    }
                                }
                            }
                        }
                    }
                    items(local, key = { "intent:${it.key}:${it.reply?.id.orEmpty()}" }, contentType = { "user" }) { turn ->
                        UserMessageBubble(model, conversation, turn.bubble, wide, turn = turn)
                    }
                    item(key = "chat-bottom") { Spacer(Modifier.height(2.dp)) }
                }
            }
        }
        fun latest() {
            searchTarget?.let(model::consumeSearchMessageTarget)
            highlighted = null
            scope.launch {
                if (window != null) model.loadHistory(conversation.id, latest = true)
                if (model.viewedConversation != conversation.id || model.book.sessions.any { it.id == conversation.id && it.window != null }) return@launch
                followBottom = true
                list.requestScrollToItem(list.layoutInfo.totalItemsCount.coerceAtLeast(1) - 1)
            }
        }
        val history = @Composable {
            if (window == null) transcript() else Column(Modifier.fillMaxSize()) {
                Box(Modifier.weight(1f)) { transcript() }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.Center) {
                    if (window.before.isNotEmpty()) TextButton({
                        scope.launch { model.loadHistory(conversation.id, before = window.before) }
                    }) { Text(model.t("更早", "Earlier")) }
                    if (window.after.isNotEmpty()) TextButton({
                        scope.launch { model.loadHistory(conversation.id, after = window.after) }
                    }) { Text(model.t("后续", "Newer")) }
                    TextButton(::latest, Modifier.testTag("chat-latest")) {
                        val count = if (conversation.unread) " · " + conversation.unreadCount else ""
                        Text(model.t("回到最新", "Back to latest") + count)
                    }
                }
            }
        }
        result.value?.let { (file, player) ->
            val (card, item, reply) = file
            val row = conversation.message(reply ?: card.id)
            val key = CanvasKey(model.draftAccountScope, conversation.id, card.id, item.version, reply)
            when {
                row == null || (if (reply == null) row.resource != card else row.results[card.path(item)] != file) ->
                    SideEffect { result.value = null }
                item.canvas != null && item == card.items.last() && model.canvasFor(conversation.id) != null &&
                    key.row(conversation) != null -> SideEffect {
                    model.canvasWindow = CanvasWindow(key, player)
                    result.value = null
                }
                else -> {
                    val gallery = if (reply != null && file.isPhoto) row.results.values.filter { it.isPhoto } else emptyList()
                    ResultPage(model, conversation.id, file, gallery, { result.value = it to null }) { result.value = null }
                }
            }
        }
        CanvasOverlay(model, conversation)
        val repo = model.activeRepository
        var linkedCode by remember(repo, conversation.id) { mutableStateOf<String?>(null) }
        LaunchedEffect(linkedCode, repo, conversation.id) {
            val code = linkedCode ?: return@LaunchedEffect
            val account = model.workspaceAccount?.user_id ?: return@LaunchedEffect
            if (!model.signedIn || repo == null) return@LaunchedEffect
            val task = model.workspace.tasks.firstOrNull { it.code == code } ?: try {
                model.loadTasks("all", code = code).singleOrNull { it.code == code }
            } catch (e: kotlin.coroutines.cancellation.CancellationException) { throw e }
            catch (_: Exception) { null }
            if (repo !== model.activeRepository || model.workspaceAccount?.user_id != account || linkedCode != code) return@LaunchedEffect
            linkedCode = null
            if (task != null) model.taskDetail = task
            else model.showOperationToast("任务不存在或无法查看", "Task not found or unavailable", error = true)
        }
        CompositionLocalProvider(LocalMessageDay provides messageDay(model.foreground), LocalTaskLink provides { linkedCode = it }) {
            if (conversation.topicStatus == "archived") {
                Box(Modifier.fillMaxWidth().weight(1f)) { history() }
                ArchivedTopicFooter(model, conversation)
            } else ChatComposer(model, conversation, drafts, history, ::latest)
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
        if (message.question_card?.collaboration == null && message.task_card?.from_kind !in listOf("pai", "device")) {
            MessageTimestamp(model, message.id, message.createdAt, copyText, message = message)
        }
    }
}

@Composable
private fun ReplyBadge(model: AppModel, message: Message, answer: String?, replyLabel: String? = null) {
    val pending = replyLabel != null
    val action = if (answer != null) Modifier.clickable(role = Role.Button,
        onClickLabel = model.t("查看回答", "View answer")) { model.locateMessage(answer) } else Modifier
    Text(replyLabel ?: model.t("已回复", "Replied"),
        Modifier.testTag("reply-status-${message.id}").then(action)
            .background(if (pending) linear.dangerSurface else linear.composerControlBg, RoundedCornerShape(5.dp))
            .padding(horizontal = 6.dp, vertical = 2.dp),
        color = if (!pending) linear.secondary else if (linear.dark) linear.danger else linear.dangerStrong,
        style = MaterialTheme.typography.labelSmall)
}

@Composable
private fun LiveReply(model: AppModel, row: AppModel.StreamRow, visible: MutableMap<String, String>) {
    val text = row.text
    SideEffect { if (text.isNotEmpty()) visible[row.turn] = text }
    MessageTypography(model) { SharedMarkdown(model, row.text, streaming = !row.ended, reply = true) }
}

@Composable
internal fun QuoteLink(model: AppModel, quote: MessageQuote, modifier: Modifier = Modifier, session: Conversation? = null) {
    val editing = session == null
    val available = quote.content != null && quote.role != null &&
        (session == null || session.window != null || !session.beforeCursor.isNullOrEmpty() || session.message(quote.message_id) != null)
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
    get() = if (replyFailed || question_card?.kind == "workspace-action") null
    else if (isQuestion) listOf(text, question_card?.description, question_card?.worker_decision?.summary,
        question_card?.title).firstOrNull { !it.isNullOrBlank() }
    else text.takeIf { it.isNotBlank() && (role == "user" ||
        (task_card == null && question_card?.collaboration == null && !isApproval && !isPaiProposal && it != question_card?.worker_decision?.summary)) }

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
    // Keep the time outside both 48 dp targets. Only the icons move closer.
    val paired = canReply && copyText != null
    val leading = when {
        user -> 0.dp
        paired -> 32.dp
        canReply || copyText != null -> 17.dp
        else -> 0.dp
    }
    Row(modifier.testTag("message-time-$id").offset(x = -leading),
        verticalAlignment = Alignment.CenterVertically) {
        if (copyText != null) MessageAction("message-copy-$id", model.t("复制", "Copy"), R.drawable.ic_copy, if (paired) 15.dp else 0.dp) {
            model.copyText(copyText)
        }
        if (canReply) MessageAction("message-reply-$id", model.t("回复", "Reply"), R.drawable.ic_message_reply,
            if (paired) (-3).dp else 0.dp, badge = if (message.pendingAnswer) {
                { label -> ReplyBadge(model, message, null, label) }
            } else null) {
            model.setReply(model.selection.conversation, message)
        }
        if (time != null) Text(time, Modifier.weight(1f, fill = false), color = linear.weak, maxLines = 1,
            style = MaterialTheme.typography.bodySmall.copy(fontSize = 11.sp, lineHeight = 14.sp, fontFeatureSettings = "tnum"))
    }
}

@Composable
private fun MessageAction(tag: String, label: String, icon: Int, inset: Dp,
                          badge: (@Composable (String) -> Unit)? = null, action: () -> Unit) {
    TooltipBox(positionProvider = TooltipDefaults.rememberTooltipPositionProvider(TooltipAnchorPosition.Above),
        tooltip = { PlainTooltip { Text(label) } }, state = rememberTooltipState()) {
        if (badge != null) {
            Box(Modifier.testTag(tag).clip(RoundedCornerShape(6.dp))
                .clickable(role = Role.Button, onClickLabel = label, onClick = action)
                .sizeIn(minWidth = 48.dp, minHeight = 48.dp).padding(horizontal = 6.dp),
                contentAlignment = Alignment.Center) { badge(label) }
        } else IconButton(action, Modifier.size(48.dp).testTag(tag)) {
            val size = if (icon == R.drawable.ic_copy) 10.5.dp else 12.dp
            Icon(painterResource(icon), label, Modifier.size(size).offset(x = inset), tint = linear.weak)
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
                if (turn?.failed == true && conversation.topicStatus != "archived") SendFailureIndicator(model, turn)
                Surface(
                    shape = RoundedCornerShape(16.dp, 16.dp, 5.dp, 16.dp),
                    color = if (highlighted) androidx.compose.ui.graphics.lerp(linear.userBubble, linear.selectionBg, pulse) else linear.userBubble,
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
                        if (text != null) {
                            CompositionLocalProvider(LocalPictureMessage provides message) {
                                MessageTypography(model) {
                                    if (message.source == null) MessageBody(model, conversation.id, message, text) else SharedMarkdown(model, text)
                                }
                            }
                        }
                        MessageAttachments(model, conversation.id, message.attachments, message)
                        message.localFiles.forEach { DeviceFileChip(model, it) }
                        MessageStatusFooter(model, conversation, message, user = true)
                    }
                }
            }
            val sending = turn?.failed == false || message.status == "queued" || (message.status == "sending" && message.turnId.isNullOrBlank())
            MessageTimestamp(model, message.id, message.createdAt, text.takeIf { turn == null && message.isSettled && message.fullTextLength == null }, user = true,
                message = message, modifier = if (sending) Modifier.testTag("local-sending")
                .semantics { stateDescription = model.t("发送中", "Sending") } else Modifier)
        }
    }
}

@Composable
internal fun MessageTypography(model: AppModel, body: @Composable () -> Unit) {
    val density = LocalDensity.current
    CompositionLocalProvider(LocalChatMarkdown provides model, LocalDensity provides androidx.compose.ui.unit.Density(
        density.density, density.fontScale * model.messageSize / 100f), content = body)
}

private suspend fun AppModel.loadOriginal(session: String, message: String, revoked: () -> Unit = {}): String? {
    val repo = activeRepository ?: return null
    return try {
        repo.messageFullText(session, message).takeIf { repo === activeRepository }
    } catch (e: kotlin.coroutines.cancellation.CancellationException) { throw e }
    catch (e: Exception) {
        if (repo !== activeRepository) return null
        if (e is ApiFailure && e.status in listOf(403, 404, 410)) revoked()
        if (e is ApiFailure && e.body.str("code") == "NODE_OFFLINE")
            showOperationToast("派派所在电脑当前离线，连上后可查看完整内容", "This Pai’s computer is offline. Reconnect to read the full message.")
        else showOperationToast("暂时无法读取全文，请稍后重试。", "Cannot load the full message. Try again later.", error = true)
        null
    }
}

@Composable
private fun MessageBody(model: AppModel, session: String, message: Message, content: String) {
    val total = message.fullTextLength
    val repo = model.activeRepository
    var original by remember(repo, session, message.id) { mutableStateOf<String?>(null) }
    var loading by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    fun open() {
        if (total == null) { original = content; return }
        if (loading || repo == null) return
        loading = true
        scope.launch {
            try { original = model.loadOriginal(session, message.id) }
            finally { loading = false }
        }
    }
    val blocks = remember(content) { messageBlocks(content) }
    val reply = message.role == "assistant"
    val messageDensity = LocalDensity.current
    // Allow half a line for fallback fonts and per-line rounding at large font scales.
    val lines = rememberTextMeasurer(cacheSize = 1).measure("\n".repeat(7), if (reply) LinearTokens.replyBody else LinearTokens.body)
    val previewHeight = with(messageDensity) { lines.getLineBottom(5).toDp() }
    // Resolve the visible branch during measurement, before the history anchors this row.
    SubcomposeLayout { constraints ->
        val body = subcompose("body") { Box { MarkdownDocument(model, blocks, reply = reply) } }.single().measure(constraints)
        val visible = if (total == null && body.height <= lines.size.height + lines.getLineBottom(0) / 2) body else subcompose("preview") {
            Column {
                Box(Modifier.height(previewHeight).clipToBounds().clearAndSetSemantics {}
                    .graphicsLayer { compositingStrategy = CompositingStrategy.Offscreen }
                    .drawWithCache {
                        val mask = Brush.verticalGradient(0.62f to Color.Black, 1f to Color.Transparent)
                        onDrawWithContent { drawContent(); drawRect(mask, blendMode = BlendMode.DstIn) }
                    }) {
                    Box(Modifier.wrapContentHeight(Alignment.Top, unbounded = true)) { MarkdownDocument(model, blocks.take(6), reply = reply) }
                    // Keep links, code and table controls inside the clipped document out of the hit path.
                    Spacer(Modifier.matchParentSize().clickable { open() })
                }
                val count = total ?: remember(content) { content.codePointCount(0, content.length) }
                Text(model.t(if (total == null) "查看全文（$count 字）" else "查看全文（共 $count 字）", "Read more ($count characters)"),
                    Modifier.testTag("message-read-more").clickable(role = Role.Button) { open() }
                        .heightIn(min = 48.dp).wrapContentHeight(),
                    style = LinearTokens.buttonLabel, color = linear.link)
            }
        }.single().measure(constraints)
        layout(visible.width, visible.height) { visible.placeRelative(0, 0) }
    }
    val full = original ?: return
    ResourceFullscreen(model.t("消息全文", "Full message"), model.t("关闭", "Close"), { original = null }, actions = {
        val focus = LocalFocusManager.current
        // Compose may release the selection handles while Android still owns a floating action mode.
        val window = (LocalView.current.parent as DialogWindowProvider).window
        var selection by remember(window) { mutableStateOf<ActionMode?>(null) }
        DisposableEffect(window) {
            val original = window.callback
            window.callback = object : Window.Callback by original {
                override fun onActionModeStarted(mode: ActionMode) {
                    original.onActionModeStarted(mode)
                    if (mode.type == ActionMode.TYPE_FLOATING) selection = mode
                }
                override fun onActionModeFinished(mode: ActionMode) {
                    if (selection === mode) selection = null
                    original.onActionModeFinished(mode)
                }
            }
            onDispose { window.callback = original }
        }
        IconButton({
            if (model.copyText(full)) {
                focus.clearFocus()
                selection?.finish()
            }
        }) {
            Icon(painterResource(R.drawable.ic_copy), model.t("复制全文", "Copy full text"), Modifier.size(19.dp))
        }
    }) {
        Box(Modifier.testTag("message-reader").verticalScroll(rememberScrollState()).padding(20.dp),
            contentAlignment = Alignment.TopCenter) {
            val openTask = LocalTaskLink.current
            // The dialog has its own Compose root. Reuse the scaled density without applying the preference twice.
            CompositionLocalProvider(LocalDensity provides messageDensity,
                LocalTaskLink provides { code -> original = null; openTask?.invoke(code) }) {
                Box(Modifier.widthIn(max = 780.dp).fillMaxWidth()) { MarkdownDocument(model, remember(full) { messageBlocks(full) }, reply = true) }
            }
        }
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
                turn.failure == LocalSend.Failure.Rejected -> model.t("消息未发送，要重发吗？", "Message not sent. Resend?")
                turn.failure == LocalSend.Failure.Offline -> model.t("发送时网络未连接，要重发吗？", "You were offline. Resend this message?")
                turn.failure == LocalSend.Failure.HostOffline -> model.t("派派所在的设备已离线，请在设备上线后重发。", "This Pai’s device is offline. Resend when it’s online.")
                else -> model.t("未能确认消息是否送达，要重发吗？", "Delivery couldn’t be confirmed. Resend this message?")
            })
        },
        dismissButton = {
            TextButton({ confirming = false }, Modifier.testTag("local-cancel")) { Text(model.t("取消", "Cancel")) }
        },
        confirmButton = {
            TextButton({ confirming = false; model.retrySend(turn.key) }, Modifier.testTag("local-retry"), enabled = model.preview || model.hosts?.sync?.deviceDisplay?.canChat(turn.target.bot) == true) {
                Text(model.t("重新发送", "Resend"))
            }
        }
    )
}

@Composable
private fun MessageStatusFooter(model: AppModel, conversation: Conversation, message: Message, user: Boolean) {
    if (message.replyFailed || message.canRetryDelivery) {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            val reason = message.error.ifBlank {
                if (user) model.t("发送失败", "Delivery failed")
                else message.text.ifBlank { model.t("回复失败，请重试", "The reply failed. Try again.") }
            }
            val hint = deviceFailureHint(reason)?.let { model.t(it.first, it.second) } ?: reason
            Text(hint, color = linear.danger, style = MaterialTheme.typography.labelMedium)
            if (message.allowsRetry && conversation.topicStatus != "archived") {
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
    model: AppModel, member: Bot, layout: WorkspaceLayout, deleting: Boolean,
    deleteMember: () -> Unit, close: () -> Unit, select: (String) -> Unit
) {
    val wide = layout.wide
    val inline = layout.inspectorWidth > 0.dp
    // Keep navigation and reads above the native windows. Only one destination owns a window.
    val client = model.hosts
    val pai = client?.sync?.baseline?.bots?.get(member.id)
    val picker = remember(client, pai?.epoch, pai?.hostId) { mutableStateOf(false) }
    val connectors = remember(model.activeRepository) { MemberConnectorRoutes() }
    connectors.loadOnce(model, member)
    val infoScroll = rememberScrollState()
    // The old window may still be disposing when the new pane first composes.
    val archived = rememberSaveable { mutableStateOf(false) }
    val topicScroll = key(archived.value) { rememberLazyListState() }
    var info by rememberSaveable { mutableStateOf(true) }
    var editor by remember(model.activeRepository) { mutableStateOf<MemberEditor?>(null) }
    var cleanup by remember(model.activeRepository) { mutableStateOf<SessionCleanup?>(null) }
    fun dismissEditor() { editor = null }
    val child = when {
        deleting || model.titleEditor != null || model.topics.editor != null -> Unit
        cleanup?.let { it.session == model.topics.session(it.session.id) } == true ->
            SessionCleanupDialog(model, requireNotNull(cleanup)) { cleanup = null }
        editor == MemberEditor.Storage -> StorageScreen(model, member.id, ::dismissEditor)
        connectors.Editor(model, member) -> Unit
        picker.value && client != null -> HostInfo(model, client, member.id, picker)
        editor == MemberEditor.Skills -> AddMemberSkillsDialog(model, member, ::dismissEditor)
        editor == MemberEditor.Name || editor == MemberEditor.Summary ->
            MemberProfileEditDialog(model, member, editor == MemberEditor.Name, ::dismissEditor)
        editor == MemberEditor.Avatar && member.deletingAt.isEmpty() -> MemberAvatarEditor(model, member, close = ::dismissEditor)
        else -> null
    }
    if (child != null && !inline) return
    BackHandler(inline && child == null && model.railMenu == null, onBack = close)

    val content = @Composable {
        Column(Modifier.fillMaxSize().testTag("member-details")) {
            if (!inline) LinearTopBar(
                title = { Text(model.t("派派详情", "Pai Details"), maxLines = 1, overflow = TextOverflow.Ellipsis) },
                containerColor = Color.Transparent, tag = "member-details-top-bar",
                actions = {
                    LinearTextButton(close, Modifier.heightIn(min = 48.dp).testTag("member-details-close")) {
                        Text(model.t("完成", "Done"), color = linear.link)
                    }
                }
            )
            PrimaryTabRow(selectedTabIndex = if (info) 0 else 1,
                containerColor = Color.Transparent, contentColor = linear.ink,
                divider = { HorizontalDivider(color = linear.hairline) }) {
                listOf(model.t("信息", "Info"), model.t("话题", "Topics")).forEachIndexed { index, title ->
                    Tab(selected = info == (index == 0), onClick = { info = index == 0 },
                        selectedContentColor = linear.ink, unselectedContentColor = linear.muted,
                        text = { Text(title) })
                }
            }
            if (!info) {
                TopicsPanel(model, member.id, archived, topicScroll, select) { cleanup = it }
            } else Column(
                Modifier.fillMaxWidth().weight(1f).verticalScroll(infoScroll).padding(14.dp),
                verticalArrangement = Arrangement.spacedBy(14.dp)
            ) {
                val profile = @Composable {
                    MemberProfileFields(model, member, deleteMember) { editor = it }
                }
                val skills = @Composable { MemberSkillRows(model, member) { editor = MemberEditor.Skills } }
                if (!wide) {
                    ProfileCard { profile() }
                    ProfileCard {
                        if (client != null && !picker.value) HostInfo(model, client, member.id, picker)
                        skills()
                        ProfileDivider(icon = true)
                        connectors.Rows(model, member)
                    }
                } else {
                    profile()
                    HorizontalDivider(color = linear.border)
                    if (client != null && !picker.value) HostInfo(model, client, member.id, picker)
                    val compact = member.connectors.isEmpty() && member.skills.isEmpty()
                    Column(verticalArrangement = Arrangement.spacedBy(if (compact) 0.dp else 14.dp)) {
                        if (compact) skills()
                        connectors.Rows(model, member)
                        if (!compact) {
                            HorizontalDivider(color = linear.border)
                            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) { skills() }
                        }
                    }
                }
            }
        }
    }
    if (inline) {
        Row(Modifier.width(layout.inspectorWidth).fillMaxHeight().testTag("member-details-sidebar")) {
            VerticalDivider(
                Modifier.padding(top = 64.dp, bottom = 10.dp).testTag("member-details-divider"),
                color = linear.inspectorLine
            )
            Box(Modifier.weight(1f).padding(top = 10.dp)) { content() }
        }
    } else if (wide) RailDialog("member-details-dialog", close, maxWidth = 500.dp, shape = MaterialTheme.shapes.extraLarge) {
        val window = (LocalView.current.parent as? DialogWindowProvider)?.window
        SideEffect { window?.setDimAmount(.22f) }
        content()
    } else ModalBottomSheet(
        onDismissRequest = close, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        modifier = Modifier.padding(LocalDialogPane.current ?: PaddingValues()).testTag("member-details-sheet"),
        sheetMaxWidth = Dp.Unspecified, scrimColor = Color.Black.copy(alpha = .22f), containerColor = ProfileStyle.canvas
    ) {
        ToastDialogHost()
        Box(Modifier.fillMaxWidth().fillMaxHeight(.78f).dismissKeyboardOnBlankTap()) { content() }
    }
}

@Composable
private fun MemberSkillRows(model: AppModel, member: Bot, add: () -> Unit) {
    val phone = !LocalWide.current
    val rows = model.workspace.userSkills.filter { it.id in member.skills }
    val title = model.t("技能", "Skills")
    val label = model.t("添加技能", "Add skills")
    if (phone || rows.isEmpty()) {
        MemberAddRow(title, { PageGlyph(Page.Skills, 20.dp, linear.ink) }) {
            MemberAddButton(label, "add-member-skills", if (rows.isEmpty()) model.bindingStatus(member) else null, !model.busy, add)
        }
    } else Heading(title) {
        LinearIconAction(glyph = "+", description = label, onClick = add, enabled = !model.busy, modifier = Modifier.testTag("add-member-skills"))
    }
    rows.forEach { skill ->
        if (phone) ProfileDivider(icon = true)
        Row(
            Modifier.fillMaxWidth().padding(vertical = 2.dp).padding(start = if (phone) 47.dp else 0.dp, end = if (phone) 10.dp else 0.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Text(skill.name, Modifier.weight(1f), style = MaterialTheme.typography.bodySmall, color = linear.ink)
            LinearIconAction("×", model.t("移除技能 ${skill.name}", "Remove skill ${skill.name}"),
                Modifier.testTag("unmount-skill-${skill.id}"), enabled = !model.busy, tint = linear.weak
            ) { model.removeBotSkill(member.id, skill.id) }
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
        "disable_device_agent" -> model.t("关停设备智能体", "Disable device agent")
        else -> return model.t("无法识别此申请", "Unrecognized request")
    }
    return if (target.isNotBlank()) "$verb · $target" else verb
}

@Composable
private fun PaiProposalCard(model: AppModel, session: String, message: Message, card: QuestionCard) {
    var persona by remember(session, message.id, card.revision) { mutableStateOf("") }
    val deleting = card.kind == "pai-delete"
    val ready = model.approvalsOnline && message.bound && card.revision == 1L && card.device.isNotBlank() &&
        (!deleting || card.target_id.isNotBlank() && card.title.isNotBlank() && card.description.isNotBlank()) &&
        card.deadline?.isAfter(Instant.now()) == true && message.id !in model.approvalRequests
    fun submit(choice: String) = model.paiDecision(session, message, choice) { persona = it }
    Panel {
        Text((if (deleting) model.t("删除派派", "Delete Pai") else model.t("创建派派", "Create Pai")) + " · " + card.title, style = MaterialTheme.typography.titleSmall)
        Text(card.description, style = MaterialTheme.typography.bodyMedium)
        Text(model.t("所属设备", "Device") + " · " + card.device, color = linear.secondary, style = MaterialTheme.typography.labelMedium)
        val status = message.card_status ?: if (card.deadline?.isAfter(Instant.now()) == true) null else "expired"
        when (status) {
            "confirmed" -> if (deleting) LinearStatus(model.t("已删除", "Deleted"))
            else if (card.bot_id != null && model.workspace.bots.any { it.id == card.bot_id }) {
                TextButton(onClick = { model.openChat(card.bot_id) }) { Text(model.t("已创建 · 打开对话", "Created · Open chat")) }
            } else LinearStatus(model.t("已创建 · 暂不可用", "Created · Unavailable"))
            null -> {
                if (deleting) Text(model.t("将清理该派派及相关会话、任务数据，不可撤销。", "This removes the Pai and related chat and task data. This cannot be undone."),
                    color = linear.danger, style = MaterialTheme.typography.bodySmall)
                else TextButton(enabled = ready, onClick = { if (persona.isEmpty()) submit("preview") else persona = "" }) {
                    Text(if (persona.isEmpty()) model.t("查看完整人设", "View full profile") else model.t("收起人设", "Hide profile"))
                }
                if (persona.isNotEmpty()) Text(persona, style = MaterialTheme.typography.bodyMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (deleting) TextButton(onClick = { submit("confirm") }, enabled = ready,
                        colors = ButtonDefaults.textButtonColors(containerColor = linear.dangerSurface,
                            contentColor = if (linear.dark) linear.danger else linear.dangerStrong)) {
                        Text(model.t("确认删除", "Confirm deletion"))
                    } else LinearPrimaryButton(onClick = { submit("confirm") }, enabled = ready && persona.isNotEmpty()) {
                        Text(model.t("确认创建", "Confirm creation"))
                    }
                    LinearSecondaryButton(style = SecondaryStyle.Ghost, onClick = { submit("cancel") }, enabled = ready) {
                        Text(model.t("取消", "Cancel"))
                    }
                }
            }
            "missing" -> LinearStatus(model.t("该派派已不存在", "This Pai no longer exists"))
            else -> LinearStatus(cardStatusText(model, status))
        }
    }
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
    val phase = message.approvalState((model.approvalsOnline || model.hosts?.sync?.deviceDisplay != null) && sessionId.isNotBlank(),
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
    val owner = model.activeRepository
    val error = model.workspaceActionErrors[action.proposal_id to card.revision]
    val inFlight = message.id in model.workspaceActionsInFlight
    val heading = workspaceActionHeading(model, card, action)
    val answer: (String) -> Unit = { choice -> model.answerWorkspaceAction(owner, sessionId, message, choice) }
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
                    if (settledStatus != null) LinearStatus(cardStatusText(model, settledStatus))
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
                val enabled = canSubmit && !inFlight
                FlowRow(Modifier.padding(top = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    LinearSecondaryButton(style = SecondaryStyle.Ghost,
                        onClick = { answer("cancel") }, enabled = enabled,
                        modifier = Modifier.sizeIn(minWidth = 78.dp, minHeight = 48.dp).testTag("workspace-action-cancel-${action.proposal_id}")
                    ) { Text(model.t("取消", "Cancel")) }
                    LinearPrimaryButton(
                        onClick = { answer("confirm") }, enabled = enabled,
                        modifier = Modifier.sizeIn(minWidth = 78.dp, minHeight = 48.dp).testTag("workspace-action-confirm-${action.proposal_id}")
                    ) { Text(model.t("确认", "Confirm")) }
                    if (inFlight) CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 1.6.dp, color = linear.secondary)
                }
            }
            if (error != null && (settledStatus == null || settledStatus == "confirmed")) {
                Text(error, color = linear.danger, style = MaterialTheme.typography.bodySmall,
                    modifier = Modifier.testTag("workspace-action-error-${action.proposal_id}"))
            }
        }
    }
}

@Composable
private fun DecisionNote(
    value: String, onChange: (String) -> Unit, hint: String, enabled: Boolean,
    modifier: Modifier = Modifier.fillMaxWidth()
) {
    LinearInput(value, onChange, modifier = modifier, enabled = enabled, singleLine = true,
        placeholder = {
            Text(hint, maxLines = 1, overflow = TextOverflow.Ellipsis)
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
                    decision.live -> model.t("权限申请", "Permission request")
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
            val summary = if (decision.live) decision.summary else remember(decision.summary) { markdownSummary(decision.summary) }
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
private fun ConversationExecutionCard(model: AppModel, sessionId: String, message: Message, route: ExecutionRoute, active: Boolean, status: String?, onEdit: () -> Unit) {
    var nodeId by remember(route) { mutableStateOf(route.node_id.orEmpty()) }
    var path by remember(route) { mutableStateOf("") }
    val snapshot = model.hosts?.sync?.deviceDisplay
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
            val allowPath = if (model.preview) model.workspace.nodes.any { it.node_id == nodeId && it.isPhysical }
                else snapshot?.nodes?.get(nodeId)?.let { it.canWork && it.deviceType in setOf("desktop", "server") } == true
            if (allowPath) {
                LinearInput(path, { value -> path = value.filterNot { it == '\r' || it == '\n' } },
                    Modifier.fillMaxWidth().onFocusChanged { if (it.isFocused) onEdit() }, enabled = !model.busy, maxLines = 3,
                    label = { Text(model.t("起始目录（选填）", "Starting directory (optional)")) })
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
    model: AppModel, id: String, line: HandoffLine, taskId: String?, activityId: String?, peer: Bot? = null,
    target: HandoffPeer? = null, device: Boolean = false, locate: (() -> Unit)? = null,
    stop: (() -> Unit)? = null, enabled: Boolean = true, detail: @Composable ColumnScope.() -> Unit
) {
    var expanded by rememberSaveable(id) { mutableStateOf(false) }
    Column {
        Row(Modifier.fillMaxWidth().testTag("activity-toggle-$id")
            .clickable(role = Role.Button, onClickLabel = if (expanded) model.t("收起", "Collapse") else model.t("展开", "Expand")) {
                expanded = !expanded
            }.heightIn(min = 48.dp).clearAndSetSemantics { text = AnnotatedString(line.label) },
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(line.verb, color = linear.secondary, fontSize = 14.sp, maxLines = 1)
            if (peer != null && !line.system) Avatar(model, peer, size = 20.dp)
            else DeviceIcon(if (line.system) "server" else if (device) "desktop" else "cloud", Modifier.size(18.dp), linear.secondary)
            Text(line.name, Modifier.widthIn(max = 156.dp), color = linear.ink, fontSize = 14.sp, fontWeight = FontWeight.SemiBold,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (line.subject.isNotEmpty()) Text(line.subject, Modifier.weight(1f, fill = false), maxLines = 1,
                overflow = TextOverflow.Ellipsis, fontSize = 14.sp, color = linear.secondary)
            Box(Modifier.rotate(if (expanded) 90f else 0f)) { LinearChevronRight(linear.secondary) }
        }
        AnimatedVisibility(expanded) {
            val rule = linear.border
            Column(Modifier.fillMaxWidth().padding(bottom = 8.dp)
                .drawBehind { drawLine(rule, Offset.Zero, Offset(0f, size.height), 1.dp.toPx()) }.padding(start = 14.dp),
                verticalArrangement = Arrangement.spacedBy(5.dp)) {
                CompositionLocalProvider(LocalContentColor provides linear.ink) {
                    ProvideTextStyle(MaterialTheme.typography.bodyMedium) { detail() }
                }
                val live = model.workspace.tasks.singleOrNull {
                    if (taskId != null) it.id == taskId else it.handoffActivity(activityId.orEmpty()) != null
                }
                val revision = model.taskHistoryRevision
                var past by remember(taskId, activityId, revision, live == null) { mutableStateOf<Task?>(null) }
                if (live == null && !taskId.isNullOrBlank() && !activityId.isNullOrBlank()) {
                    LaunchedEffect(taskId, activityId, revision) {
                        past = try {
                            model.loadTasks("all", taskId).singleOrNull { it.id == taskId }
                        } catch (e: kotlin.coroutines.cancellation.CancellationException) { throw e }
                        catch (_: Exception) { null }
                    }
                }
                val linked = live ?: past
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    val link = ButtonDefaults.textButtonColors(contentColor = linear.link)
                    if (locate != null) LinearTextButton(onClick = locate, modifier = Modifier.testTag("activity-locate-$id")) {
                        val ink = LocalContentColor.current
                        Canvas(Modifier.size(15.dp)) {
                            val width = 1.4.dp.toPx()
                            repeat(4) { rotate(90f * it) {
                                drawLine(ink, Offset(2.dp.toPx(), 5.dp.toPx()), Offset(2.dp.toPx(), 2.dp.toPx()), width, StrokeCap.Round)
                                drawLine(ink, Offset(2.dp.toPx(), 2.dp.toPx()), Offset(5.dp.toPx(), 2.dp.toPx()), width, StrokeCap.Round)
                            } }
                            drawCircle(ink, 2.dp.toPx(), style = Stroke(width))
                        }
                        Spacer(Modifier.width(5.dp))
                        Text(model.t("定位原消息", "Locate original message"))
                    }
                    if (activityId != null && linked?.handoffActivity(activityId) != null) LinearTextButton(onClick = { model.openChatActivity(linked, activityId) },
                        modifier = Modifier.testTag("activity-task-$id"), colors = link) {
                        Text(model.t("查看动态详情", "View activity details"), Modifier.weight(1f, fill = false))
                        Spacer(Modifier.width(6.dp))
                        LinearChevronRight(LocalContentColor.current)
                    }
                    if (target != null && peer != null && !line.system) LinearTextButton(
                        onClick = { model.openSourceConversation(peer.id, target.session_id, target.message_id) },
                        modifier = Modifier.testTag("activity-peer-$id"), colors = link) {
                        Text(model.t("切到", "Switch to ") + line.name + " ⇄")
                    }
                    if (stop != null) LinearTextButton(onClick = stop, modifier = Modifier.testTag("activity-stop-$id"),
                        enabled = enabled, colors = link) {
                        Text(model.t("停止", "Stop"))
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
    val title = remember(card.title) { markdownSummary(card.title) }
    ActivityDisclosure(model, card.id, HandoffLine("out", name, title, model.display.english()), card.task_id, card.activity_id ?: card.id, member) {
        Text(title)
        TextButton(onClick = { model.openChat(card.to_bot_id, card.target_session_id) },
            modifier = Modifier.testTag("collaboration-${card.id}")) { Text(model.t("查看协作会话", "View conversation")) }
    }
}

@Composable
internal fun HandoffRow(model: AppModel, card: HandoffCard, sessionId: String, jump: ((String) -> Unit)? = null) {
    val attempt = if (card.active && card.to_kind == "device") model.workspace.workers.firstOrNull {
        it.session_id == sessionId && it.id == card.id && (it.status == "queued" || it.status == "running")
    }?.let { it.stop_id ?: it.id } else null
    val stop: (() -> Unit)? = when {
        attempt != null -> { { model.cancelWorkers(sessionId, listOf(attempt)) } }
        card.active && card.from_kind == "pai" && card.to_kind == "pai" -> { { model.cancelCollaboration(card.id) } }
        else -> null
    }
    if (jump != null && card.from_kind in listOf("device", "pai")) {
        val current = model.book.sessions.firstOrNull { it.id == sessionId }?.botId
        val device = card.to_kind == "device" || card.from_kind == "device"
        val me = model.workspace.bots.firstOrNull { it.id == current }
        val incoming = card.incoming(current, me?.name)
        val peerId = if (incoming) card.from_bot_id else card.to_bot_id
        val raw = if (incoming) card.from_name else card.to_name
        val peer = if (device) null else model.workspace.bots.firstOrNull { it.id == peerId && it.deletingAt.isEmpty() }
        val name = peer?.let(model::memberName) ?: raw ?: if (device) model.t("设备", "Device") else model.t("派派", "Pai")
        val english = model.display.english()
        val line = card.line(name, english, incoming)
        ActivityDisclosure(model, card.id, line, card.task_id, card.activity_id, peer, card.peer, device,
            locate = if (incoming && card.receipt && !line.system) card.reply_to_message_id?.let { message -> { jump(message) } } else null,
            stop = if (incoming) null else stop, enabled = if (attempt != null) attempt !in model.cancelingWorkers else !model.busy) {
            val local = me?.let(model::memberName) ?: (if (incoming) card.to_name else card.from_name) ?: model.t("派派", "Pai")
            val route = if (incoming) "${line.name} → $local" else "$local → ${line.name}"
            if (!card.receipt && card.description.isNotBlank()) {
                Text(remember(card.description) { markdownSummary(card.description) }, color = linear.ink)
            }
            if (card.isReference || card.to_kind == "pai" && card.description.isBlank()) {
                ReferenceDetail(model, card, sessionId)
            } else {
                HandoffFiles(model, card, sessionId)
            }
            val duration = card.elapsed_ms?.let { model.t("用时 ", "Took ") + durationLabel(maxOf(1L, it / 1000), english) }
            val time = remember(card.created_at) {
                runCatching { Instant.parse(card.created_at).atZone(ZoneId.systemDefault()).format(DateTimeFormatter.ofPattern("HH:mm:ss")) }.getOrNull()
            }
            Text(listOfNotNull(route, time, duration, card.executionLabel(english)).joinToString(" · "), color = linear.secondary, fontSize = 12.sp)
        }
        return
    }
    Surface(shape = LinearTokens.md, border = BorderStroke(1.dp, linear.border), color = Color.Transparent) {
        Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (card.receipt && card.receipt_source == "reply" && jump != null && card.reply_to_message_id != null) {
                    Text(model.t("定位原消息", "Locate original message"), color = linear.link,
                        modifier = Modifier.clickable { jump(card.reply_to_message_id) }, style = MaterialTheme.typography.labelMedium)
                } else Text(card.task_code.orEmpty(), style = MaterialTheme.typography.labelMedium)
            }
            val sender = card.from_name ?: if (card.from_kind == "schedule") model.t("定时", "Schedule") else model.t("主人", "Owner")
            Text(sender + " → " + (card.to_name ?: model.t("派派", "Pai")), color = linear.secondary, style = MaterialTheme.typography.labelMedium)
            Text(card.description, style = MaterialTheme.typography.bodyMedium)
            if (card.active) {
                card.progress_note?.takeIf { it.isNotBlank() }?.let { Text(it) }
                if (stop != null) LinearTextButton(onClick = stop) { Text(model.t("停止", "Stop")) }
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
                        .let { if (card.receipt || card.description.isBlank()) it.description else it.referenceBody }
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
        if (file.managed_copy) Text(file.display_name, style = MaterialTheme.typography.bodySmall)
        else if (file.kind == "report") LinearTextButton(onClick = { open(file, 0) }) { Text(file.display_name) }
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

private fun durationLabel(seconds: Long, english: Boolean) = buildList {
    if (seconds >= 3600) add("${seconds / 3600}" + if (english) "h" else " 小时")
    if (seconds / 60 % 60 != 0L) add("${seconds / 60 % 60}" + if (english) "m" else " 分")
    if (seconds % 60 != 0L) add("${seconds % 60}" + if (english) "s" else " 秒")
}.joinToString(" ")

internal fun thinkingLabel(elapsed: Long, english: Boolean, complete: Boolean = false): String? {
    val seconds = elapsed / 1000
    if (seconds < 3) return null
    val time = durationLabel(seconds, english)
    return when {
        !english -> "已思考 $time"
        complete -> "Thought for $time"
        else -> "Thinking · $time"
    }
}

@Composable
private fun ChatThinkingTime(since: Long, english: Boolean) {
    var elapsed by remember(since) { mutableLongStateOf(SystemClock.elapsedRealtime() - since) }
    LaunchedEffect(since) {
        while (true) {
            delay(maxOf(3000 - elapsed, 1000 - elapsed % 1000))
            elapsed = SystemClock.elapsedRealtime() - since
        }
    }
    val label = thinkingLabel(elapsed, english) ?: return
    Text(label, Modifier.testTag("chat-thinking-time").clearAndSetSemantics {}, color = linear.weak, maxLines = 1,
        style = MaterialTheme.typography.labelSmall.copy(fontSize = 11.sp, lineHeight = 14.sp, fontFeatureSettings = "tnum"))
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

fun statusText(model: AppModel, status: String) = when (status) {
    "planned", "todo", "doing", "needs-you", "blocked", "done", "canceled" -> taskStatusLabel(model, status)
    "waiting_user" -> taskStatusLabel(model, "needs-you")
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
