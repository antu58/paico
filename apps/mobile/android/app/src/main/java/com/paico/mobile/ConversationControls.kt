package com.paico.mobile

import androidx.compose.animation.core.*
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp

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

@Composable
internal fun Modifier.workspaceList() = fillMaxHeight().padding(vertical = 10.dp)
    .clip(LinearTokens.xl).background(linear.workspaceList)

@Composable
internal fun Modifier.sidebarRow(wide: Boolean, selected: Boolean) =
    clip(if (wide) LinearTokens.workspaceRow else LinearTokens.md)
        .background(when {
            !selected -> Color.Transparent
            wide -> linear.workspaceSelection
            else -> linear.chatSelection
        })

@Composable
internal fun PanelToggle(model: AppModel, expanded: Boolean, page: Page = Page.Bots, details: Boolean = false, toggle: () -> Unit) {
    val label = if (details) {
        if (expanded) model.t("收起派派详情", "Hide Pai Details") else model.t("展开派派详情", "Show Pai Details")
    } else if (page != Page.Bots) {
        val title = pageTitle(model, page)
        if (expanded) model.t("收起${title}列表", "Hide $title list") else model.t("展开${title}列表", "Show $title list")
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
