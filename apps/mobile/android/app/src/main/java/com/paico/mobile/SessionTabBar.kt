package com.paico.mobile

import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.selection.selectable
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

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

/**
 * Tablet single-member multi-session tab bar matching Skiff Web `.workspace-titlebar-center`:
 * No avatars inside tabs — crisp status ring + title + close × + new chat + & member details drawer toggle.
 */
@Composable
internal fun SessionTabBar(
    model: AppModel, member: Bot, details: Boolean, visibleRing: String? = null,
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
        containerColor = linear.navigation,
        actions = {
            Box(Modifier.padding(horizontal = 6.dp).width(1.dp).height(20.dp).background(linear.border))
            LinearIconAction(
                glyph = "+",
                description = model.t("新建会话", "New conversation"),
                onClick = model::addConversation,
                modifier = Modifier.testTag("tablet-new-chat")
            )
            Spacer(Modifier.width(2.dp))
            MemberDetailsToggle(model, details = details, onClick = onDetails)
        },
        title = {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                if (tabs.entries.isEmpty()) {
                    Text(
                        model.memberName(member),
                        Modifier.weight(1f).padding(horizontal = 8.dp),
                        style = MaterialTheme.typography.titleMedium,
                        color = linear.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                } else {
                    val edge = linear.navigation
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
                            val draft = model.sessionDraft(tab)
                            val session = sessions[tab.conversation] ?: draft?.render() ?: return@itemsIndexed
                            val active = tab == tabs.active
                            val ring = sessionRingState(session.status, session.needsYou, session.unread)
                            val read = draft == null && ring == SessionRingState.CompletedRead
                            val readLabel = SessionRingState.CompletedRead.label(model.display.english())
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                if (index > 0 && !active && tabs.entries[index - 1] != tabs.active) {
                                    Box(Modifier.width(1.dp).height(16.dp).background(linear.hairline))
                                }
                                Row(
                                    Modifier.widthIn(min = 112.dp, max = 204.dp)
                                        .heightIn(min = 48.dp)
                                        .clip(LinearTokens.md)
                                        .background(if (active) linear.selectionBg else Color.Transparent)
                                        .testTag("session-tab-${session.id}")
                                        .semantics { if (read) stateDescription = readLabel }
                                        .selectable(selected = active, onClick = { onSelect(tab) }, role = Role.Tab)
                                        .padding(start = 9.dp, end = 3.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp)
                                ) {
                                    if (draft == null && ring.showsInTab(active, visibleRing == session.id)) {
                                        SessionStatusRing(model, session)
                                    }
                                    Row(
                                        Modifier.weight(1f),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(5.dp)
                                    ) {
                                        Text(
                                            sessionTitle(model, session),
                                            Modifier.weight(1f, fill = false),
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                            style = MaterialTheme.typography.labelMedium.copy(
                                                fontWeight = when {
                                                    session.unread -> FontWeight.SemiBold
                                                    active -> FontWeight.Medium
                                                    else -> FontWeight.Normal
                                                }
                                            ),
                                            color = if (active || session.unread) linear.ink else linear.secondary
                                        )
                                        sourceLabel(model, session)?.let {
                                            Text(
                                                it,
                                                style = MaterialTheme.typography.labelSmall,
                                                color = linear.weak,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis
                                            )
                                        }
                                    }
                                    // Foundation clickable avoids Material3 parent/child semantics invalidation on removal.
                                    Box(
                                        Modifier.size(48.dp).clip(LinearTokens.sm)
                                            .testTag("session-tab-close-${session.id}")
                                            .clickable(role = Role.Button, onClick = { onClose(tab) })
                                            .semantics {
                                                contentDescription = model.t("关闭会话：", "Close conversation: ") + sessionTitle(model, session)
                                            },
                                        contentAlignment = Alignment.Center
                                    ) {
                                        val closeTint = if (active) linear.secondary else linear.weak
                                        Canvas(Modifier.size(13.dp)) {
                                            val stroke = 1.4.dp.toPx()
                                            drawLine(closeTint, Offset(size.width * 0.2f, size.height * 0.2f), Offset(size.width * 0.8f, size.height * 0.8f), stroke, StrokeCap.Round)
                                            drawLine(closeTint, Offset(size.width * 0.8f, size.height * 0.2f), Offset(size.width * 0.2f, size.height * 0.8f), stroke, StrokeCap.Round)
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    )
}

@Composable
private fun MemberDetailsToggle(model: AppModel, details: Boolean, onClick: () -> Unit) {
    IconButton(
        onClick = onClick,
        modifier = Modifier.size(48.dp).testTag("tablet-member-details").semantics {
            contentDescription = if (details) model.t("收起派派详情", "Hide Pai Details")
            else model.t("展开派派详情", "Show Pai Details")
        }
    ) {
        val color = if (details) linear.ink else linear.secondary
        Canvas(Modifier.size(18.dp)) {
            val stroke = 1.5.dp.toPx()
            val inset = stroke / 2
            drawRoundRect(
                color, Offset(inset, inset), Size(size.width - stroke, size.height - stroke),
                CornerRadius(2.5.dp.toPx()), style = Stroke(stroke)
            )
            val divider = size.width * 0.64f
            drawLine(color, Offset(divider, inset), Offset(divider, size.height - inset), stroke)
            if (details) drawRoundRect(
                color.copy(alpha = 0.20f),
                Offset(divider, inset), Size(size.width - divider - inset, size.height - stroke),
                CornerRadius(1.dp.toPx())
            )
        }
    }
}
