package com.paico.mobile

import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.Dp
import androidx.window.layout.FoldingFeature
import androidx.window.layout.WindowInfoTracker
import kotlinx.coroutines.flow.map

/** Window coordinates, relative to the safe drawing area used by AppShell. */
internal data class WorkspaceFold(val vertical: Boolean, val start: Dp, val end: Dp)

@Composable
internal fun workspaceFold(): WorkspaceFold? {
    val activity = LocalActivity.current ?: return null
    val fold by remember(activity) {
        WindowInfoTracker.getOrCreate(activity).windowLayoutInfo(activity).map { layout ->
            layout.displayFeatures.filterIsInstance<FoldingFeature>().firstOrNull { it.isSeparating }
        }
    }.collectAsState(null)
    val feature = fold ?: return null
    val bounds = feature.bounds
    val insets = WindowInsets.safeDrawing
    return with(LocalDensity.current) {
        if (feature.orientation == FoldingFeature.Orientation.VERTICAL) {
            val left = insets.getLeft(this, LocalLayoutDirection.current)
            WorkspaceFold(true, (bounds.left - left).toDp(), (bounds.right - left).toDp())
        } else {
            val top = insets.getTop(this)
            WorkspaceFold(false, (bounds.top - top).toDp(), (bounds.bottom - top).toDp())
        }
    }
}
