package com.paico.mobile

import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.combinedClickable
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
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
    val state = session.ringState()
    val unread = session.unread
    val color = state.color(linear)
    val dot = linear.success
    val label = state.label(model.display.english(), unread)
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
        if (state == SessionRingState.Running && unread) drawCircle(dot, 2.5.dp.toPx())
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
    model: AppModel, state: SessionRingState, modifier: Modifier = Modifier, unread: Boolean = false
) {
    val color = state.color(linear)
    val dot = linear.success
    val label = state.label(model.display.english(), unread)
    val angle = if (state == SessionRingState.Running) {
        val transition = rememberInfiniteTransition(label = "sidebar running")
        transition.animateFloat(0f, 360f,
            infiniteRepeatable(tween(1050, easing = LinearEasing)), label = "rotation")
    } else null
    Canvas(modifier.size(14.dp).semantics { contentDescription = label }) {
        when (state) {
            SessionRingState.Running -> {
                if (unread) drawCircle(dot, 2.dp.toPx())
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

internal val WorkspaceListWidth = 268.dp

internal fun Modifier.workspacePane() = fillMaxHeight().padding(vertical = 10.dp)

@Composable
internal fun Modifier.workspaceList() = workspacePane().clip(LinearTokens.xl).background(linear.workspaceList)

@Composable
internal fun Modifier.sidebarRow(wide: Boolean, selected: Boolean) =
    clip(if (wide) LinearTokens.workspaceRow else LinearTokens.md)
        .background(when {
            !selected -> Color.Transparent
            wide -> linear.workspaceSelection
            else -> linear.chatSelection
        })

@Composable
internal fun PanelToggle(model: AppModel, expanded: Boolean, details: Boolean = false, page: Page = Page.Bots, toggle: () -> Unit) {
    val label = if (page != Page.Bots) {
        val title = pageTitle(model, page)
        if (expanded) model.t("收起${title}列表", "Hide $title list") else model.t("展开${title}列表", "Show $title list")
    } else if (details) {
        if (expanded) model.t("收起派派详情", "Hide Pai Details") else model.t("展开派派详情", "Show Pai Details")
    } else {
        if (expanded) model.t("收起会话列表", "Hide conversations") else model.t("展开会话列表", "Show conversations")
    }
    val tag = when {
        details -> "tablet-member-details"
        page == Page.Bots -> "conversation-list-toggle"
        else -> "resource-list-toggle"
    }
    IconButton(toggle, Modifier.size(48.dp).testTag(tag)
        .semantics { contentDescription = label }) {
        val color = linear.secondary
        Canvas(Modifier.size(18.dp)) {
            val stroke = 1.5.dp.toPx()
            val inset = stroke / 2
            drawRoundRect(
                color, Offset(inset, inset), Size(size.width - stroke, size.height - stroke),
                CornerRadius(2.5.dp.toPx()), style = Stroke(stroke)
            )
            val divider = size.width * if (details) .66f else .34f
            drawLine(color, Offset(divider, inset), Offset(divider, size.height - inset), stroke)
        }
    }
}

@Composable
internal fun SessionTabStrip(model: AppModel, onSelect: (Selection) -> Unit) {
    val tabs = model.sessionTabs
    val main = model.topics.main(model.selection.bot)
    val topics = tabs.entries.filterNot { it.conversation == main?.id }
    if (topics.isEmpty()) return
    val fontScale = LocalDensity.current.fontScale
    @Composable fun tab(tab: Selection, row: Conversation, modifier: Modifier) {
        val active = tab == tabs.active
        val dark = linear.dark
        val tint = if (active) linear.tabSelected else linear.tabTint
        val title = sessionTitle(model, row)
        val pinned = row.isMain == true
        var menu by remember(tab) { mutableStateOf(false) }
        val close = model.t("关闭标签", "Close tab")
        Box(modifier.height(48.dp).widthIn(min = 48.dp).testTag("session-tab-${row.id}")
            .semantics {
                selected = active
                if (!pinned) customActions = listOf(CustomAccessibilityAction(close) { model.closeSessionTab(tab); true })
            }
            .drawWithCache {
                // Share the moving backdrop from chatTopEdge. Only the tab face is local.
                val height = 32.dp.toPx() * fontScale.coerceIn(1f, 1.35f)
                val top = (size.height - height) / 2 - 2.dp.toPx()
                val radius = CornerRadius(7.dp.toPx())
                val edge = 1.dp.toPx()
                val highlight = Color.White.copy(alpha = if (dark) .14f else .65f)
                val rim = Brush.linearGradient(listOf(highlight, Color.Black.copy(alpha = .06f), highlight.copy(alpha = highlight.alpha * .35f)))
                val stroke = Stroke(edge)
                onDrawBehind {
                    drawRoundRect(Color.Black.copy(alpha = .06f), Offset(0f, top + edge), Size(size.width, height), radius, style = stroke)
                    drawRoundRect(tint, Offset(0f, top), Size(size.width, height), radius)
                    drawRoundRect(rim, Offset(edge / 2, top + edge / 2), Size(size.width - edge, height - edge),
                        CornerRadius(radius.x - edge / 2), style = stroke)
                }
            }
            .combinedClickable(role = Role.Tab, onClick = { onSelect(tab) },
                onLongClickLabel = model.t("会话操作", "Conversation actions"),
                onLongClick = if (pinned) null else ({ menu = true }))
            .padding(start = 10.dp, end = 10.dp, bottom = 4.dp), contentAlignment = Alignment.Center) {
            Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis,
                fontSize = 13.sp, lineHeight = 18.sp, fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                color = if (active) linear.tabInk else linear.secondary)
            if (menu) LinearDropdownMenu(true, { menu = false }) {
                LinearDropdownItem(close, { menu = false; model.closeSessionTab(tab) },
                    Modifier.testTag("session-tab-close-${row.id}"))
                EditTitleItem(model, row) { menu = false }
            }
        }
    }
    BoxWithConstraints(Modifier.fillMaxWidth().padding(horizontal = 8.dp).padding(bottom = 4.dp)) {
        val limit = minOf(200.dp, maxWidth - if (main != null) 103.dp else 0.dp).coerceAtLeast(48.dp)
        Row(Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(3.dp, Alignment.CenterHorizontally)) {
            if (main != null) tab(Selection(main.botId, main.id), main, Modifier.widthIn(max = 100.dp))
            val state = key(model.selection.bot) { rememberLazyListState() }
            val viewport by remember(state) { derivedStateOf { state.layoutInfo.viewportSize.width } }
            val index = topics.indexOf(tabs.active)
            LaunchedEffect(state, tabs.active, index, viewport, fontScale) {
                if (index >= 0 && viewport > 0 && state.layoutInfo.visibleItemsInfo.none {
                        it.index == index && it.offset >= 0 && it.offset + it.size <= viewport
                    }) state.scrollToItem(index)
            }
            LazyRow(
                Modifier.weight(1f, fill = false).testTag("session-tabs-scroll"), state = state,
                horizontalArrangement = Arrangement.spacedBy(3.dp)
            ) {
                items(topics, key = { it.conversation }) { target ->
                    val row = model.topics.session(target.conversation) ?: model.draftRow(target) ?: return@items
                    tab(target, row, Modifier.widthIn(max = limit))
                }
            }
        }
    }
}
