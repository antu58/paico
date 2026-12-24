package com.paico.mobile

import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import kotlin.math.roundToInt

internal enum class River(val light: Int, val dark: Int, val scale: Float = 1f) {
    Call(R.drawable.river_call_light, R.drawable.river_call_dark, 1.045f),
    Summit(R.drawable.river_summit_light, R.drawable.river_summit_dark),
    Crossing(R.drawable.river_crossing_light, R.drawable.river_crossing_dark, .94f),
    Lookout(R.drawable.river_lookout_light, R.drawable.river_lookout_dark),
    Drift(R.drawable.river_drift_light, R.drawable.river_drift_dark, 1.045f)
}

internal fun AppModel.workspaceEmptyTitle(empty: String) = when {
    preview -> empty
    !toolNetworkAvailable -> t("当前离线", "You're offline")
    hosts?.failed == true -> t("暂时无法加载", "Couldn’t load")
    hosts?.sync?.baseline == null -> t("正在加载…", "Loading…")
    else -> empty
}

/** Artwork is cropped to its visible bounds. Measure the actual copy and actions first. */
@Composable
internal fun RiverEmpty(
    model: AppModel, scene: River, title: String, modifier: Modifier = Modifier, subtitle: String? = null,
    action: @Composable () -> Unit = {}
) {
    if (!model.preview && !model.toolNetworkAvailable && scene != River.Call && scene != River.Crossing) {
        EmptyState(model.t("当前离线，请检查网络连接", "You're offline. Check your connection."), modifier)
        return
    }
    val picture = painterResource(if (linear.dark) scene.dark else scene.light)
    val ime = WindowInsets.ime
    Layout(modifier = modifier.fillMaxSize(), content = {
        Image(picture, null, Modifier.testTag("river-${scene.name}"))
        Column(Modifier.verticalScroll(rememberScrollState()).widthIn(max = 360.dp).padding(horizontal = 16.dp),
            horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(title, style = MaterialTheme.typography.titleLarge, color = linear.ink, textAlign = TextAlign.Center)
            if (subtitle != null) Text(subtitle, style = MaterialTheme.typography.bodyMedium,
                color = linear.secondary, textAlign = TextAlign.Center)
            action()
        }
    }) { children, bounds ->
        val w = bounds.maxWidth
        val h = bounds.maxHeight
        val copy = children[1].measure(bounds.copy(minWidth = 0, minHeight = 0))
        val keyboard = ime.getBottom(this) > 0
        val small = w < 300.dp.toPx() || h < 290.dp.toPx()
        val compact = keyboard || h < 410.dp.toPx()
        val limit = when {
            small -> 136.dp
            compact -> 166.dp
            w < 480.dp.toPx() -> 216.dp
            w < 600.dp.toPx() -> 224.dp
            else -> 248.dp
        }
        val gap = when { small -> 12.dp; compact -> 16.dp; else -> 22.dp }.roundToPx()
        val ratio = picture.intrinsicSize.width / picture.intrinsicSize.height
        val target = minOf(limit.toPx(), w * (if (small) .72f else .553f),
            h * when { small -> .54f; compact -> .53f; else -> .46f }) * scene.scale
        val width = minOf(target, w - 32.dp.toPx(), (h - copy.height - gap - 36.dp.toPx()) * ratio)
        val art = if (w >= 176.dp.toPx() && h >= 182.dp.toPx() && width >= 114.dp.toPx())
            children[0].measure(Constraints.fixed(width.roundToInt(), (width / ratio).roundToInt())) else null
        val head = if (art == null) 0 else art.height + gap
        layout(w, h) {
            val top = ((h - copy.height - head) * (if (keyboard) .44f else .423f)).roundToInt()
            art?.placeRelative((w - art.width) / 2, top)
            copy.placeRelative((w - copy.width) / 2, top + head)
        }
    }
}
