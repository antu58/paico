package com.paico.mobile

import android.graphics.BlendMode
import android.graphics.LinearGradient
import android.graphics.RenderEffect
import android.graphics.Shader
import android.os.Build
import android.view.accessibility.AccessibilityManager
import androidx.annotation.RequiresApi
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
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.offset
import kotlin.math.abs
import kotlin.math.roundToInt

// Resolve alignment lines in the chat column, not the window. System insets,
// notices and either side of a hinge do not change the length of the effect.
private val toolbarBottom = HorizontalAlignmentLine(::minOf)
private val controlCenter = HorizontalAlignmentLine(::maxOf)
private val pillCenter = HorizontalAlignmentLine(::maxOf)

internal fun Modifier.chatControl(activity: Boolean = false) = layout { measurable, constraints ->
    val row = measurable.measure(constraints)
    val lines: Map<AlignmentLine, Int> = if (activity) mapOf(pillCenter to row.height / 2)
        else mapOf(controlCenter to row.height / 2, toolbarBottom to row.height)
    layout(row.width, row.height, lines) { row.place(0, 0) }
}

internal data class ChatEdge(val extent: Dp = 0.dp, val fade: Dp = extent, val leading: Dp = 0.dp) {
    // The extra header rows scroll away as a keyed leading item. For every
    // other key the list origin is header - overlap + padding = toolbar bottom.
    val overlap get() = maxOf(extent, leading)
    val padding get() = overlap - leading
}

internal fun chatBlurEnabled(sdk: Int, hardware: Boolean, highContrast: Boolean) =
    sdk >= 31 && hardware && !highContrast

internal fun chatEdgeGeometry(
    header: Int, toolbar: Int, control: Int, pill: Int, scale: Float, blur: Boolean
): ChatEdge {
    val leading = if (toolbar in 1..header) ((header - toolbar) / scale).dp else 0.dp
    if (!blur || control !in 1 until header) return ChatEdge(leading = leading)
    if (pill !in (control + 1) until header) return ChatEdge(((header - control) / scale).dp, leading = leading)
    // At center + 6 dp only a trace of the medium blur remains. Leave the
    // remainder of the hit area clear, even when the line height grows.
    val start = maxOf(control.toFloat(), pill - 14f * scale)
    val end = minOf(header.toFloat(), pill + 10f * scale)
    return ChatEdge(((header - start) / scale).dp, ((end - start) / scale).dp, leading)
}

// Measure before composing the transcript: a post-layout height callback would
// publish the new viewport with the old inset for one frame.
@Composable
internal fun ChatColumn(
    modifier: Modifier, header: @Composable (Boolean) -> Unit, pane: @Composable (ChatEdge) -> Unit
) {
    val hardware = LocalView.current.isHardwareAccelerated
    val blur = chatBlurEnabled(Build.VERSION.SDK_INT, hardware, hardware && highContrastText())
    SubcomposeLayout(modifier) { constraints ->
        val bar = subcompose("header") { header(blur) }.single().measure(constraints.copy(minHeight = 0))
        val edge = chatEdgeGeometry(bar.height, bar[toolbarBottom], bar[controlCenter], bar[pillCenter], density, blur)
        val chat = subcompose("pane") { pane(edge) }.single().measure(constraints.offset(vertical = -bar.height))
        layout(chat.width, bar.height + chat.height) {
            chat.place(0, bar.height)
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

// Keep the touch viewport below the controls. Only the measured blur sample can paint above it.
@Composable
internal fun Modifier.chatTopEdge(geometry: ChatEdge, list: LazyListState): Modifier {
    if (geometry.overlap <= 0.dp) return this
    val viewport = Modifier.clipToBounds().layout { measurable, constraints ->
        val extra = geometry.overlap.roundToPx()
        val content = measurable.measure(constraints.offset(vertical = extra))
        layout(content.width, content.height - extra) { content.place(0, -extra) }
    }
    if (Build.VERSION.SDK_INT < 31 || geometry.extent <= 0.dp) return then(viewport)
    val messages = rememberGraphicsLayer()
    return drawWithCache {
        val limit = geometry.extent.roundToPx()
        if (size.isEmpty() || limit == 0) return@drawWithCache onDrawWithContent { drawContent() }
        // The kernel can sample across the seam but cannot paint below it.
        val sample = IntSize(size.width.toInt(), limit + 8.dp.roundToPx())
        val edge = obtainGraphicsLayer().apply {
            clip = true
            renderEffect = progressiveBlur(geometry.fade.toPx(), density).asComposeRenderEffect()
        }
        onDrawWithContent {
            drawContent()
            if (!list.canScrollBackward) return@onDrawWithContent
            val start = geometry.overlap.roundToPx() - limit
            edge.record(size = sample) { translate(top = -start.toFloat()) { drawLayer(messages) } }
            translate(top = -limit.toFloat()) {
                clipRect(bottom = limit.toFloat()) { drawLayer(edge) }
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
internal fun edgeWeight(y: Float, level: Int): Float {
    fun smooth(value: Float): Float {
        val t = value.coerceIn(0f, 1f)
        return t * t * (3f - 2f * t)
    }
    val visible = smooth(y)
    val blur = 2f * smooth((1f - y) / .6f)
    return visible * visible * (1f - abs(blur - level)).coerceAtLeast(0f)
}

@RequiresApi(31)
private fun progressiveBlur(height: Float, density: Float): RenderEffect {
    return floatArrayOf(0f, 3f, 8.5f).mapIndexed { level, radius ->
        val input = if (level == 0) RenderEffect.createOffsetEffect(0f, 0f)
            else RenderEffect.createBlurEffect(radius * density, radius * density, Shader.TileMode.CLAMP)
        val alpha = IntArray(33) { (255f * edgeWeight(it / 32f, level)).roundToInt() shl 24 }
        val mask = LinearGradient(0f, 0f, 0f, height, alpha, null, Shader.TileMode.CLAMP)
        RenderEffect.createBlendModeEffect(input, RenderEffect.createShaderEffect(mask), BlendMode.DST_IN)
    }.reduce { a, b -> RenderEffect.createBlendModeEffect(a, b, BlendMode.PLUS) }
}
