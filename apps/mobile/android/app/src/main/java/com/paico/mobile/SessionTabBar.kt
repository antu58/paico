package com.paico.mobile

import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.combinedClickable
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

/** Shared 15dp indicator for history, tablet tabs and running bookmarks. */
@Composable
internal fun SessionStatusRing(model: AppModel, session: Conversation, modifier: Modifier = Modifier) {
    val state = sessionRingState(session.status, session.needsYou, session.unread)
    val color = state.color(linear)
    val label = state.label(model.display.english())
    val angle = if (state == SessionRingState.Running) {
        val transition = rememberInfiniteTransition(label = "session ring")
        transition.animateFloat(
            0f, 360f, infiniteRepeatable(tween(1050, easing = LinearEasing)),
            label = "rotation"
        )
    } else null
    Canvas(modifier.size(15.dp).testTag("session-ring-${session.id}").semantics { contentDescription = label }) {
        val stroke = 1.7.dp.toPx()
        val inset = stroke / 2
        val diameter = size.minDimension - stroke
        if (state.sweep == 360f) drawCircle(color, diameter / 2, style = Stroke(stroke))
        else drawArc(
            color, startAngle = -90f + (angle?.value ?: 0f), sweepAngle = state.sweep, useCenter = false,
            topLeft = Offset(inset, inset), size = Size(diameter, diameter), style = Stroke(stroke, cap = StrokeCap.Round)
        )
    }
}

// Sidebar glyphs are deliberately separate from the shared 15dp history/tab rings.
@Composable
internal fun SidebarStatusGlyph(
    model: AppModel, state: SessionRingState, modifier: Modifier = Modifier
) {
    val color = state.color(linear)
    val label = state.label(model.display.english())
    val angle = if (state == SessionRingState.Running) {
        val transition = rememberInfiniteTransition(label = "sidebar running")
        transition.animateFloat(0f, 360f,
            infiniteRepeatable(tween(1050, easing = LinearEasing)), label = "rotation")
    } else null
    Canvas(modifier.size(14.dp).semantics { contentDescription = label }) {
        when (state) {
            SessionRingState.Running -> {
                val stroke = 1.8.dp.toPx()
                val diameter = 11.dp.toPx() - stroke
                val origin = Offset((size.width - diameter) / 2, (size.height - diameter) / 2)
                drawArc(color, -90f + (angle?.value ?: 0f), 270f, false,
                    topLeft = origin, size = Size(diameter, diameter), style = Stroke(stroke, cap = StrokeCap.Round))
            }
            SessionRingState.NeedsYou, SessionRingState.CompletedUnread -> {
                if (state == SessionRingState.NeedsYou) drawCircle(color.copy(alpha = 0.22f), 6.5.dp.toPx())
                drawCircle(color, 3.5.dp.toPx())
            }
            SessionRingState.CompletedRead -> Unit
        }
    }
}

@Composable
internal fun ConversationListToggle(model: AppModel, expanded: Boolean, toggle: () -> Unit) {
    IconButton(onClick = toggle, modifier = Modifier.size(48.dp).testTag("conversation-list-toggle").semantics {
        contentDescription = if (expanded) model.t("收起会话列表", "Hide conversations")
            else model.t("展开会话列表", "Show conversations")
    }) {
        val color = linear.secondary
        Canvas(Modifier.size(18.dp)) {
            val stroke = 1.5.dp.toPx()
            val inset = stroke / 2
            drawRoundRect(
                color, Offset(inset, inset), Size(size.width - stroke, size.height - stroke),
                CornerRadius(2.5.dp.toPx()), style = Stroke(stroke)
            )
            val divider = size.width * .34f
            drawLine(color, Offset(divider, inset), Offset(divider, size.height - inset), stroke)
        }
    }
}

@Composable
internal fun SessionTabBar(
    model: AppModel, member: Bot, details: Boolean, visibleRing: String?, expand: (() -> Unit)?,
    onSelect: (Selection) -> Unit, onClose: (Selection) -> Unit, onDetails: () -> Unit
) {
    val tabs = model.sessionTabs
    val sessions = model.book.sessions.associateBy { it.id }
    val listState = rememberLazyListState()
    val viewportWidth by remember { derivedStateOf { listState.layoutInfo.viewportSize.width } }
    LaunchedEffect(tabs.active, tabs.entries, details, viewportWidth) {
        val index = tabs.entries.indexOf(tabs.active)
        if (index >= 0 && listState.layoutInfo.visibleItemsInfo.none {
                it.index == index &&
                    it.offset >= listState.layoutInfo.viewportStartOffset &&
                    it.offset + it.size <= listState.layoutInfo.viewportEndOffset
            }) {
            listState.animateScrollToItem(index)
        }
    }
    LinearTopBar(
        tag = "session-tab-bar",
        expandedHeight = 52.dp,
        navigationIcon = { if (expand != null) ConversationListToggle(model, false, expand) },
        actions = {
            NotificationBell(model)
            LinearIconAction(
                glyph = "+",
                description = model.t("新建会话", "New conversation"),
                onClick = model::addConversation,
                modifier = Modifier.testTag("tablet-new-chat")
            )
            LinearIconAction(
                glyph = "⋯",
                description = if (details) model.t("收起派派详情", "Hide Pai Details")
                    else model.t("展开派派详情", "Show Pai Details"),
                modifier = Modifier.testTag("tablet-member-details"),
                onClick = onDetails
            )
        },
        title = {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                if (tabs.entries.isEmpty() || model.hosts != null) {
                    Row(
                        (if (tabs.entries.isEmpty()) Modifier.fillMaxWidth() else Modifier.widthIn(max = 144.dp))
                            .padding(horizontal = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(5.dp, Alignment.CenterHorizontally)
                    ) {
                        Text(model.memberName(member), Modifier.weight(1f, fill = false),
                            style = MaterialTheme.typography.titleMedium, color = linear.ink,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                        HostLabel(model, member.id)
                    }
                }
                if (tabs.entries.isNotEmpty()) {
                    val edge = linear.canvas
                    val tabLimit = with(LocalDensity.current) {
                        viewportWidth.toDp().coerceIn(104.dp, 188.dp)
                    }
                    LazyRow(
                        Modifier.weight(1f).testTag("session-tabs-scroll").drawWithContent {
                            drawContent()
                            val fade = 14.dp.toPx()
                            if (listState.canScrollBackward) drawRect(
                                Brush.horizontalGradient(listOf(edge, Color.Transparent), endX = fade)
                            )
                            if (listState.canScrollForward) drawRect(
                                Brush.horizontalGradient(listOf(Color.Transparent, edge), startX = size.width - fade)
                            )
                        },
                        state = listState,
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(2.dp)
                    ) {
                        itemsIndexed(tabs.entries, key = { _, tab -> tab.conversation }) { index, tab ->
                            val draft = model.draftRow(tab)
                            val session = sessions[tab.conversation] ?: draft ?: return@itemsIndexed
                            val active = tab == tabs.active
                            val ring = sessionRingState(session.status, session.needsYou, session.unread)
                            val read = draft == null && ring == SessionRingState.CompletedRead
                            val readLabel = SessionRingState.CompletedRead.label(model.display.english())
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                if (index > 0 && !active && tabs.entries[index - 1] != tabs.active) {
                                    Box(Modifier.width(1.dp).height(16.dp).background(linear.hairline))
                                }
                                val selection = linear.chatSelection
                                val title = sessionTitle(model, session)
                                val close = model.t("关闭会话：", "Close conversation: ") + title
                                var menu by remember { mutableStateOf(false) }
                                Row(
                                    Modifier.widthIn(max = tabLimit).height(48.dp).drawBehind {
                                        if (active) drawRoundRect(
                                            selection, Offset(0f, 8.dp.toPx()), Size(size.width, 32.dp.toPx()),
                                            CornerRadius(8.dp.toPx())
                                        )
                                    },
                                    verticalAlignment = Alignment.CenterVertically
                                ) {
                                    Box(Modifier.weight(1f, fill = false)) {
                                        Row(
                                            Modifier.widthIn(min = 48.dp).height(48.dp)
                                                .testTag("session-tab-${session.id}")
                                                .semantics {
                                                    selected = active
                                                    if (read) stateDescription = readLabel
                                                }
                                                .combinedClickable(
                                                    role = Role.Tab, onClick = { onSelect(tab) },
                                                    onLongClickLabel = close, onLongClick = { menu = true }
                                                )
                                                .padding(start = 10.dp, end = if (active) 0.dp else 10.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(5.dp)
                                        ) {
                                            if (draft == null && ring.showsInTab(active, visibleRing == session.id)) {
                                                SessionStatusRing(model, session)
                                            }
                                            Text(
                                                title, Modifier.weight(1f, fill = false),
                                                maxLines = 1, overflow = TextOverflow.Ellipsis,
                                                fontSize = 13.sp, lineHeight = 18.sp, fontWeight = when {
                                                    session.unread -> FontWeight.SemiBold
                                                    active -> FontWeight.Medium
                                                    else -> FontWeight.Normal
                                                },
                                                color = if (active || session.unread) linear.ink else linear.secondary
                                            )
                                            sourceLabel(model, session)?.let {
                                                Text(it, Modifier.widthIn(max = 44.dp), style = MaterialTheme.typography.labelSmall,
                                                    color = linear.weak, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            }
                                        }
                                        // Closing an unread background tab must not mark it read first.
                                        LinearDropdownMenu(menu, { menu = false }) {
                                            DropdownMenuItem(
                                                text = { Text(model.t("关闭会话", "Close conversation")) },
                                                modifier = Modifier.testTag("tab-menu-close"),
                                                onClick = { menu = false; onClose(tab) }
                                            )
                                        }
                                    }
                                    if (active) LinearIconAction("×", close,
                                        modifier = Modifier.testTag("session-tab-close-${session.id}"),
                                        onClick = { onClose(tab) })
                                }
                            }
                        }
                    }
                }
            }
        }
    )
}
