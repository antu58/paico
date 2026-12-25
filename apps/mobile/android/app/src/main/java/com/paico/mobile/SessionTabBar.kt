package com.paico.mobile

import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.clickable
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

/** Shared 15dp indicator for history and running bookmarks. */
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

// Sidebar glyphs are deliberately separate from the shared 15dp history rings.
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
            SessionRingState.CompletedUnread -> drawCircle(color, 3.5.dp.toPx())
            else -> Unit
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
    model: AppModel, details: Boolean, expand: (() -> Unit)?,
    onSelect: (Selection) -> Unit, onDetails: () -> Unit
) {
    LinearTopBar(
        tag = "session-tab-bar",
        expandedHeight = 52.dp,
        navigationIcon = { if (expand != null) ConversationListToggle(model, false, expand) },
        actions = {
            LinearIconAction(
                glyph = "ⓘ",
                description = if (details) model.t("收起派派详情", "Hide Pai Details")
                    else model.t("展开派派详情", "Show Pai Details"),
                modifier = Modifier.testTag("tablet-member-details"),
                onClick = onDetails
            )
        },
        title = { SessionTabStrip(model, phone = false, onSelect) }
    )
}

@Composable
internal fun SessionTabStrip(model: AppModel, phone: Boolean, onSelect: (Selection) -> Unit) {
    val tabs = model.sessionTabs
    val main = model.topics.main(model.selection.bot)
    val topics = tabs.entries.filterNot { it.conversation == main?.id }
    if (phone && topics.isEmpty()) return
    val selection = linear.chatSelection
    val fontScale = LocalDensity.current.fontScale
    @Composable fun tab(tab: Selection, row: Conversation, modifier: Modifier, closeVisible: Boolean = false) {
        val active = tab == tabs.active
        val title = sessionTitle(model, row)
        val pinned = row.isMain == true
        Row(modifier.height(48.dp).drawBehind {
            if (active) {
                val height = (34.dp.toPx() * fontScale.coerceIn(1f, 1.35f))
                drawRoundRect(selection, Offset(0f, (size.height - height) / 2), Size(size.width, height),
                    CornerRadius(8.dp.toPx()))
            }
        }, verticalAlignment = Alignment.CenterVertically) {
            Box(
                Modifier.weight(1f, fill = false).height(48.dp).widthIn(min = 48.dp)
                    .testTag("session-tab-${row.id}").semantics { selected = active }
                    .clickable(role = Role.Tab) { onSelect(tab) }
                    .padding(start = 10.dp, end = if (pinned) 10.dp else 0.dp),
                contentAlignment = Alignment.Center
            ) {
                Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis,
                    fontSize = 13.sp, lineHeight = 18.sp, fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                    color = if (active) linear.ink else linear.secondary)
            }
            if (closeVisible) LinearIconAction("×", model.t("关闭标签 $title", "Close tab $title"),
                Modifier.testTag("session-tab-close-${row.id}")) { model.closeSessionTab(tab) }
            else if (!pinned) Spacer(Modifier.width(48.dp))
        }
    }
    Row(Modifier.fillMaxWidth().padding(horizontal = if (phone) 8.dp else 0.dp),
        horizontalArrangement = Arrangement.spacedBy(3.dp)) {
        if (main != null) tab(Selection(main.botId, main.id), main, Modifier.widthIn(max = 100.dp))
        if (topics.isEmpty()) return@Row
        val state = key(model.selection.bot) { rememberLazyListState() }
        val viewport by remember(state) { derivedStateOf { state.layoutInfo.viewportSize.width } }
        val limit = with(LocalDensity.current) { if (viewport > 0) minOf(200.dp, viewport.toDp()) else 200.dp }
        val index = topics.indexOf(tabs.active)
        LaunchedEffect(state, tabs.active, index, viewport, fontScale) {
            if (index >= 0 && viewport > 0 && state.layoutInfo.visibleItemsInfo.none {
                    it.index == index && it.offset >= 0 && it.offset + it.size <= viewport
                }) state.scrollToItem(index)
        }
        val minTargets = with(LocalDensity.current) { 96.dp.roundToPx() }
        LazyRow(
            Modifier.weight(1f).testTag("session-tabs-scroll"), state = state,
            horizontalArrangement = Arrangement.spacedBy(3.dp)
        ) {
            items(topics, key = { it.conversation }) { target ->
                val row = model.topics.session(target.conversation) ?: model.draftRow(target) ?: return@items
                // Don't expose a detached close button at a clipped edge. Reserve its width while scrolling.
                val closeVisible by remember(state, target, minTargets) {
                    derivedStateOf {
                        val layout = state.layoutInfo
                        layout.visibleItemsInfo.firstOrNull { it.key == target.conversation }?.let {
                            it.offset + it.size in minOf(it.size, minTargets)..layout.viewportEndOffset
                        } == true
                    }
                }
                tab(target, row, Modifier.widthIn(max = limit), closeVisible)
            }
        }
    }
    if (phone) HorizontalDivider(Modifier.padding(bottom = 6.dp), color = linear.hairline)
}
