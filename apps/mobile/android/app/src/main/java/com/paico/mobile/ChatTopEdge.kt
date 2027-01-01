package com.paico.mobile

import android.graphics.BlendMode
import android.graphics.LinearGradient
import android.graphics.RenderEffect
import android.graphics.Shader
import android.os.Build
import android.view.accessibility.AccessibilityManager
import androidx.annotation.RequiresApi
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.rememberGraphicsLayer

import androidx.compose.ui.graphics.asComposeRenderEffect
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.layout.AlignmentLine
import androidx.compose.ui.layout.HorizontalAlignmentLine
import androidx.compose.ui.layout.SubcomposeLayout
import androidx.compose.ui.layout.layout
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.offset
import kotlin.math.abs
import kotlin.math.roundToInt

// Resolve alignment lines in the chat column, not the window. System insets,
// notices and either side of a hinge do not change the length of the effect.
// The source, when present, is the last fixed row. The pill contributes
// only to the visual lines below, never to this transcript anchor.
private val controlBottom = HorizontalAlignmentLine(::maxOf)
private val controlCenter = HorizontalAlignmentLine(::maxOf)
private val pillCenter = HorizontalAlignmentLine(::maxOf)
private val pillBottom = HorizontalAlignmentLine(::maxOf)
internal val PillTarget = 48.dp
internal val PillBody = 28.dp
internal val PillMargin = 4.dp
private val PillFeather = 6.dp
private val SampleBelow = 8.dp

internal fun Modifier.chatControl(activity: Boolean = false) = layout { measurable, constraints ->
    val row = measurable.measure(constraints)
    val lines: Map<AlignmentLine, Int> = if (activity) mapOf(pillCenter to row.height / 2, pillBottom to row.height)
        else mapOf(controlCenter to row.height / 2, controlBottom to row.height)
    layout(row.width, row.height, lines) { row.place(0, 0) }
}

internal data class ChatEdge(
    val extent: Dp = 0.dp, val overlap: Dp = extent, val overlay: Dp = 0.dp, val padding: Dp = extent
) {
    // One clearance, even when idle. Round each margin just as the pill's Row
    // does, and leave room for the larger of the hit target and scaled label.
    fun contentTop(density: Density, lineHeight: TextUnit, wide: Boolean): Dp = with(density) {
        val body = maxOf(PillBody.roundToPx(), lineHeight.roundToPx())
        val visual = (body + 2 * PillMargin.roundToPx()).toDp()
        padding + maxOf(PillTarget + PillMargin, visual + 16.dp) + if (wide) 4.dp else 0.dp
    }
}

internal fun chatBlurEnabled(sdk: Int, hardware: Boolean, highContrast: Boolean) =
    sdk >= 31 && hardware && !highContrast

internal fun chatEdgeGeometry(
    header: Int, controlsBottom: Int, center: Int, pill: Int, scale: Float, blur: Boolean
): ChatEdge {
    val anchor = controlsBottom.takeIf { it in 1..header } ?: header
    val origin = if (blur && center in 1 until anchor) center else anchor
    val overlap = ((header - origin) / scale).dp
    val padding = ((anchor - origin) / scale).dp
    if (origin == anchor) return ChatEdge(overlap = overlap)
    if (pill !in (center + 1) until header || pill + 6f * scale >= header)
        return ChatEdge(overlap, padding = padding)
    // Half light at the measured center + 6 dp. Detail recovers separately
    // so the filter never changes the size of the interactive strip.
    val start = maxOf(center, (2f * (pill + 6f * scale) - header).roundToInt())
    val extent = ((header - start) / scale).dp
    return ChatEdge(extent, overlap, overlay = extent, padding = padding)
}

// Measure before composing the transcript: a post-layout height callback would
// publish the new viewport with the old inset for one frame.
@Composable
internal fun ChatColumn(
    modifier: Modifier, gestures: Modifier, header: @Composable (Boolean) -> Unit, pane: @Composable (ChatEdge) -> Unit
) {
    val hardware = LocalView.current.isHardwareAccelerated
    val blur = chatBlurEnabled(Build.VERSION.SDK_INT, hardware, hardware && highContrastText())
    SubcomposeLayout(modifier) { constraints ->
        val bar = subcompose("header") { header(blur) }.single().measure(constraints.copy(minHeight = 0))
        // The independent 48 dp target borrows the gap before the first row.
        // Neither it nor the shadow changes the measured visual boundary.
        val bottom = bar[pillBottom].takeIf { it in 1..bar.height } ?: bar.height
        val edge = chatEdgeGeometry(bottom, bar[controlBottom], bar[controlCenter], bar[pillCenter], density, blur)
        val paneTop = bottom - edge.overlay.roundToPx()
        val chat = subcompose("pane") { pane(edge) }.single().measure(constraints.offset(vertical = -paneTop))
        // Catch swipes in empty space only above the exposed transcript. A
        // scrollable on the whole header eats taps meant for its sibling.
        val blank = subcompose("blank") { Spacer(gestures) }.single().measure(Constraints.fixed(bar.width, paneTop))
        layout(chat.width, paneTop + chat.height) {
            blank.place(0, 0)
            chat.place(0, paneTop)
            bar.place(0, 0, zIndex = 1f)
        }
    }
}

@Composable
private fun highContrastText(): Boolean {
    if (Build.VERSION.SDK_INT < 36) return false
    val context = LocalContext.current
    val manager = context.getSystemService(AccessibilityManager::class.java) ?: return false
    var enabled by remember(manager) { mutableStateOf(manager.isHighContrastTextEnabled) }
    DisposableEffect(manager) {
        val listener = AccessibilityManager.HighContrastTextStateChangeListener { enabled = it }
        manager.addHighContrastTextStateChangeListener(context.mainExecutor, listener)
        onDispose { manager.removeHighContrastTextStateChangeListener(listener) }
    }
    return enabled
}

// Record only the transcript. Its interactive top strip is painted once
// through the filter, never as a sharp duplicate under the filtered layer.
@Composable
internal fun Modifier.chatTopEdge(geometry: ChatEdge, list: LazyListState): Modifier {
    val viewport = Modifier.clipToBounds().layout { measurable, constraints ->
        val extra = geometry.overlap.roundToPx() - geometry.overlay.roundToPx()
        val content = measurable.measure(constraints.offset(vertical = extra))
        layout(content.width, content.height - extra) { content.place(0, -extra) }
    }
    if (Build.VERSION.SDK_INT < 31 || geometry.extent <= 0.dp) return then(viewport)
    val messages = rememberGraphicsLayer()
    return drawWithCache {
        val fade = geometry.extent.roundToPx()
        if (size.isEmpty() || fade == 0) return@drawWithCache onDrawWithContent { drawContent() }
        val start = geometry.overlap.roundToPx() - fade
        val top = geometry.overlay.roundToPx() - fade
        val sample = IntSize(size.width.toInt(), fade + SampleBelow.roundToPx())
        // Reuse the existing sample below the pill. Its last 2 dp are already
        // the unfiltered source on both sides of the clip. Idle stays above y=0.
        val bottom = if (geometry.overlay > 0.dp) minOf(size.height, sample.height.toFloat()) else 0f
        val edge = obtainGraphicsLayer().apply {
            clip = true
            renderEffect = progressiveBlur(fade.toFloat(), density, geometry.overlay.value).asComposeRenderEffect()
        }
        onDrawWithContent {
            if (!list.canScrollBackward) return@onDrawWithContent drawContent()
            clipRect(top = bottom) { this@onDrawWithContent.drawContent() }
            edge.record(size = sample) { translate(top = -start.toFloat()) { drawLayer(messages) } }
            translate(top = top.toFloat()) {
                clipRect(bottom = bottom - top) { drawLayer(edge) }
            }
        }
    }.then(viewport).drawWithContent {
        if (!list.canScrollBackward) return@drawWithContent drawContent()
        messages.record { this@drawWithContent.drawContent() }
        drawLayer(messages)
    }
}

// Blend adjacent detail levels in premultiplied color. The sum of their
// weights also fades the light from an image behind dark navigation icons.
// y=1 is the header bottom: full opacity, but not yet full detail under a pill.
internal fun edgeWeight(y: Float, level: Int, overlay: Float = 0f): Float {
    fun smooth(value: Float): Float {
        val t = value.coerceIn(0f, 1f)
        return t * t * (3f - 2f * t)
    }
    val visible = smooth(y)
    val blur = if (overlay > 0f) {
        val margin = minOf(PillMargin.value, overlay / 2)
        val remaining = (1f - y) * overlay + PillFeather.value
        1f - smooth(y * 2f) + smooth(remaining / (margin + PillFeather.value))
    } else 2f * smooth((1f - y) / .6f)
    val opacity = if (overlay > 0f) visible else visible * visible
    return opacity * (1f - abs(blur - level)).coerceAtLeast(0f)
}

@RequiresApi(31)
private fun progressiveBlur(height: Float, density: Float, overlay: Float): RenderEffect {
    val reach = if (overlay > 0f) 1f + PillFeather.value / overlay else 1f
    return floatArrayOf(0f, 3f, 8.5f).mapIndexed { level, radius ->
        val input = if (level == 0) RenderEffect.createOffsetEffect(0f, 0f)
            else RenderEffect.createBlurEffect(radius * density, radius * density, Shader.TileMode.CLAMP)
        val alpha = IntArray(33) { (255f * edgeWeight(reach * it / 32f, level, overlay)).roundToInt() shl 24 }
        val mask = LinearGradient(0f, 0f, 0f, height * reach, alpha, null, Shader.TileMode.CLAMP)
        RenderEffect.createBlendModeEffect(input, RenderEffect.createShaderEffect(mask), BlendMode.DST_IN)
    }.reduce { a, b -> RenderEffect.createBlendModeEffect(a, b, BlendMode.PLUS) }
}
