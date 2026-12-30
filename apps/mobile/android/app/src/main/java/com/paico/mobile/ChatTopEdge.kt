package com.paico.mobile

import android.graphics.BlendMode
import android.graphics.LinearGradient
import android.graphics.RenderEffect
import android.graphics.Shader
import android.os.Build
import android.view.accessibility.AccessibilityManager
import androidx.annotation.RequiresApi
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.draw.drawWithCache
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.drawscope.translate
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asComposeRenderEffect
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.layout.layout
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInWindow
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.offset
import androidx.compose.ui.zIndex

@Composable
internal fun Modifier.chatHeaderEdge(onHeight: (Dp) -> Unit): Modifier {
    val density = LocalDensity.current
    val safe = WindowInsets.safeDrawing.getTop(density)
    val enabled = Build.VERSION.SDK_INT >= 31 && LocalView.current.isHardwareAccelerated && !highContrastText()
    return zIndex(1f).onGloballyPositioned { bar ->
        // Don't extend through a workspace notice or across a horizontal fold.
        val status = if (bar.positionInWindow().y <= safe + 1) safe else 0
        onHeight(if (enabled) with(density) { (bar.size.height + status).toDp() } else 0.dp)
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

// Only pixels extend under the header. Scroll-to, accessibility and taps use the unobscured viewport.
@Composable
internal fun Modifier.chatTopEdge(height: Dp, canvas: Color): Modifier {
    if (Build.VERSION.SDK_INT < 31 || height <= 0.dp) return this
    val messages = rememberGraphicsLayer()
    return drawWithCache {
        val limit = height.roundToPx()
        val fade = limit + 12.dp.toPx()
        val sample = IntSize(size.width.toInt(), limit + 24.dp.roundToPx())
        val wash = Brush.verticalGradient(listOf(canvas, canvas.copy(alpha = 0f)), endY = fade)
        val edge = obtainGraphicsLayer().apply {
            clip = true
            renderEffect = progressiveBlur(fade, density).asComposeRenderEffect()
        }
        onDrawWithContent {
            drawContent()
            edge.record(size = sample) {
                drawRect(canvas)
                drawLayer(messages)
                drawRect(wash)
            }
            translate(top = -limit.toFloat()) {
                clipRect(bottom = limit.toFloat()) { drawLayer(messages) }
                drawLayer(edge)
            }
        }
    }.clipToBounds().layout { measurable, constraints ->
        val extra = height.roundToPx()
        val list = measurable.measure(constraints.offset(vertical = extra))
        layout(list.width, list.height - extra) { list.place(0, -extra) }
    }.drawWithContent {
        messages.record { this@drawWithContent.drawContent() }
        drawLayer(messages)
    }
}

@RequiresApi(31)
private fun progressiveBlur(height: Float, density: Float): RenderEffect {
    fun band(radius: Float, start: Float, end: Float): RenderEffect {
        val blur = RenderEffect.createBlurEffect(radius * density, radius * density, Shader.TileMode.CLAMP)
        val mask = LinearGradient(0f, height * start, 0f, height * end,
            intArrayOf(0xff000000.toInt(), 0xd9000000.toInt(), 0x80000000.toInt(), 0x26000000, 0),
            null, Shader.TileMode.CLAMP)
        return RenderEffect.createBlendModeEffect(blur, RenderEffect.createShaderEffect(mask), BlendMode.DST_IN)
    }
    val lower = RenderEffect.createBlendModeEffect(
        band(3f, .85f, 1f), band(7f, .52f, .9f), BlendMode.SRC_OVER)
    return RenderEffect.createBlendModeEffect(lower, band(14f, 0f, .55f), BlendMode.SRC_OVER)
}
