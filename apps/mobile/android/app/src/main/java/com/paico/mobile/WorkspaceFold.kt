package com.paico.mobile

import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.window.layout.FoldingFeature
import androidx.window.layout.WindowInfoTracker
import kotlinx.coroutines.flow.map
import kotlin.math.round

/** Window coordinates, relative to the safe drawing area used by AppShell. */
internal data class WorkspaceFold(val vertical: Boolean, val start: Dp, val end: Dp, val separating: Boolean = true)

internal data class WorkspaceLayout(
    val railWidth: Dp, val listWidth: Dp, val dual: WorkspaceFold?, val singlePane: PaddingValues,
    val inspectorWidth: Dp = 0.dp
) {
    val rail get() = railWidth > 0.dp
    val wide get() = listWidth > 0.dp
}

internal fun workspaceLayout(width: Dp, height: Dp, textScale: Float, fold: WorkspaceFold?, page: Page, rtl: Boolean = false): WorkspaceLayout {
    val hinge = fold?.takeIf {
        it.separating && it.start > 0.dp && it.start <= it.end && it.end < (if (it.vertical) width else height)
    }?.let { if (rtl && it.vertical) it.copy(start = width - it.end, end = width - it.start) else it }
    val pane = when {
        hinge == null -> PaddingValues()
        !hinge.vertical -> if (hinge.start >= height - hinge.end) PaddingValues(bottom = height - hinge.start)
            else PaddingValues(top = hinge.end)
        hinge.start >= width - hinge.end -> PaddingValues(end = width - hinge.start)
        else -> PaddingValues(start = hinge.end)
    }
    // Keep touch targets and padding fixed. Reserve text space in both panes at the effective body size.
    val scale = textScale.coerceAtLeast(1f)
    val minList = 100.dp + 104.dp * scale
    val minBody = 48.dp + 312.dp * scale
    val minRail = 50.dp
    val vertical = hinge?.takeIf { it.vertical }
    val spread = vertical?.takeIf { it.start >= minRail + minList && width - it.end >= minBody }
    val dual = spread?.takeIf { page == Page.Bots }
    val available = vertical?.let { maxOf(it.start, width - it.end) } ?: width
    val room = dual?.start ?: (available - minBody)
    val split = room >= minRail + minList
    // Keep the existing rail for single-pane resource routes on a divided display.
    val railOnly = spread != null && page != Page.Search && available >= minRail + 320.dp
    if (!split && !railOnly) return WorkspaceLayout(0.dp, 0.dp, null, pane)

    val span = if (dual == null) available else width - (dual.end - dual.start)
    val rail = round(26 + span.value * .036f).dp.coerceIn(minRail, 60.dp)
        .coerceAtMost(if (split) room - minList else available - 320.dp)
    val list = when {
        dual != null -> dual.start - rail
        !split -> 0.dp
        else -> round(74 + span.value * .194f).dp.coerceAtMost(256.dp).coerceIn(minList, room - rail)
    }
    // The inspector is optional. Budget for the expanded list even when it is hidden.
    // In a spread the entire start pane is already reserved, including rail and list.
    val chatSpace = if (dual != null) width - dual.end else available - rail - list
    val inspector = 120.dp + 200.dp * scale // includes the vertical divider and fixed controls
    val fitsInspector = page == Page.Bots && span >= 1100.dp && chatSpace >= minBody + inspector
    return WorkspaceLayout(rail, list, dual, pane, if (fitsInspector) inspector else 0.dp)
}

@Composable
internal fun workspaceFold(): WorkspaceFold? {
    val activity = LocalActivity.current ?: return null
    val fold by remember(activity) {
        WindowInfoTracker.getOrCreate(activity).windowLayoutInfo(activity).map { layout ->
            layout.displayFeatures.filterIsInstance<FoldingFeature>().firstOrNull()
        }
    }.collectAsState(null)
    val feature = fold ?: return null
    val bounds = feature.bounds
    val insets = WindowInsets.safeDrawing
    return with(LocalDensity.current) {
        if (feature.orientation == FoldingFeature.Orientation.VERTICAL) {
            val left = insets.getLeft(this, LocalLayoutDirection.current)
            WorkspaceFold(true, (bounds.left - left).toDp(), (bounds.right - left).toDp(), feature.isSeparating)
        } else {
            val top = insets.getTop(this)
            WorkspaceFold(false, (bounds.top - top).toDp(), (bounds.bottom - top).toDp(), feature.isSeparating)
        }
    }
}
