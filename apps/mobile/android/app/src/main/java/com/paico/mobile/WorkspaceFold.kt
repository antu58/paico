package com.paico.mobile

import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.window.layout.FoldingFeature
import androidx.window.layout.WindowInfoTracker
import kotlinx.coroutines.flow.map

/** Window coordinates, relative to the safe drawing area used by AppShell. */
internal data class WorkspaceFold(val vertical: Boolean, val start: Dp, val end: Dp, val separating: Boolean = true)

internal data class WorkspaceLayout(
    val rail: Boolean, val wide: Boolean, val dual: WorkspaceFold?, val singlePane: PaddingValues,
    val railFold: WorkspaceFold?
)

internal fun workspaceLayout(width: Dp, height: Dp, isLargeDisplay: Boolean, fold: WorkspaceFold?, page: Page): WorkspaceLayout {
    val feature = fold?.takeIf {
        it.start > 0.dp && it.start <= it.end && it.end < (if (it.vertical) width else height)
    }
    val hinge = feature?.takeIf { it.separating }
    val pane = when {
        hinge == null -> PaddingValues()
        !hinge.vertical -> if (hinge.start >= height - hinge.end) PaddingValues(bottom = height - hinge.start)
            else PaddingValues(top = hinge.end)
        hinge.start >= width - hinge.end -> PaddingValues(end = width - hinge.start)
        else -> PaddingValues(start = hinge.end)
    }
    val paneWidth = if (hinge?.vertical == true) maxOf(hinge.start, width - hinge.end) else width
    val paneHeight = height - pane.calculateTopPadding() - pane.calculateBottomPadding()
    val spread = hinge?.takeIf { it.vertical && it.start >= 300.dp && width - it.end >= 320.dp }
    // A phone search tab stays in one pane. Search opened from a rail uses the existing dialog.
    val rail = (isLargeDisplay || feature != null) && paneHeight >= 480.dp &&
        if (spread != null) page != Page.Search && (page == Page.Bots || paneWidth >= RailWidth + 320.dp)
        else paneWidth >= 600.dp
    val dual = spread?.takeIf { rail && page == Page.Bots }
    return WorkspaceLayout(rail, rail && (dual != null || paneWidth >= 600.dp), dual, pane, spread.takeIf { rail })
}

// The maximum window's short edge distinguishes a landscape cover from a resized tablet.
@Composable
internal fun largeDisplay(): Boolean {
    val activity = LocalActivity.current ?: return LocalConfiguration.current.smallestScreenWidthDp >= 600
    val bounds = remember(activity, LocalConfiguration.current) { activity.windowManager.maximumWindowMetrics.bounds }
    return with(LocalDensity.current) { minOf(bounds.width(), bounds.height()) >= 600.dp.roundToPx() }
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
