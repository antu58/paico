package com.paico.mobile

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.DialogWindowProvider
import androidx.core.view.WindowCompat

/** The dialog owns focus and back handling. Leave the transcript and its text editor mounted. */
@Composable
internal fun ResourceFullscreen(title: String, closeLabel: String, close: () -> Unit,
                                actions: @Composable RowScope.() -> Unit = {}, content: @Composable () -> Unit) {
    KeyboardDismissDialog(onDismissRequest = close,
        properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        val view = LocalView.current
        val dark = linear.dark
        SideEffect {
            val window = (view.parent as? DialogWindowProvider)?.window ?: return@SideEffect
            WindowCompat.getInsetsController(window, view).apply {
                isAppearanceLightStatusBars = !dark
                isAppearanceLightNavigationBars = !dark
            }
        }
        val focus = remember { FocusRequester() }
        Column(Modifier.fillMaxSize().background(linear.canvas).safeDrawingPadding()
            .testTag("resource-fullscreen").onPreviewKeyEvent {
                if (it.key != Key.Escape) false else {
                    if (it.type == KeyEventType.KeyDown) close()
                    true
                }
            }) {
            LinearTopBar(
                tag = "attachment-top-bar",
                title = { Text(title, maxLines = 1, overflow = TextOverflow.MiddleEllipsis) },
                navigationIcon = { LinearIconAction("×", closeLabel, Modifier.focusRequester(focus), onClick = close) },
                actions = actions
            )
            Box(Modifier.fillMaxWidth().weight(1f), propagateMinConstraints = true) { content() }
        }
        LaunchedEffect(focus) { focus.requestFocus() }
    }
}

/** Fractions of the viewport keep a resize from stranding the image off-screen. */
internal class ImageViewport {
    var scale by mutableFloatStateOf(1f)
    var pan by mutableStateOf(Offset.Zero)
}

@Composable
internal fun rememberImageViewport(vararg identity: Any?) = rememberSaveable(*identity,
    saver = listSaver<ImageViewport, Float>(
        save = { listOf(it.scale, it.pan.x, it.pan.y) },
        restore = { ImageViewport().apply { scale = it[0]; pan = Offset(it[1], it[2]) } }
    )) { ImageViewport() }

@Composable
internal fun ZoomableImage(image: ImageBitmap, title: String, viewport: ImageViewport, move: ((Int) -> Unit)? = null) {
    Image(image, title, Modifier.fillMaxSize().clipToBounds().testTag("resource-zoom")
        .semantics { stateDescription = "${(viewport.scale * 100).toInt()}%" }
        .pointerInput(viewport, image, move != null) {
            if (move != null) awaitEachGesture {
                val down = awaitFirstDown(false, PointerEventPass.Initial)
                var swipe = viewport.scale == 1f
                var event: androidx.compose.ui.input.pointer.PointerEvent
                do {
                    event = awaitPointerEvent(PointerEventPass.Initial)
                    if (event.changes.size != 1) swipe = false
                } while (event.changes.any { it.pressed })
                val delta = event.changes.first().position - down.position
                if (swipe && kotlin.math.abs(delta.x) > maxOf(56.dp.toPx(), kotlin.math.abs(delta.y))) move(if (delta.x < 0) 1 else -1)
            }
        }
        .pointerInput(viewport) {
            detectTapGestures(onDoubleTap = {
                viewport.scale = if (viewport.scale > 1f) 1f else 2f
                viewport.pan = Offset.Zero
            })
        }
        .pointerInput(viewport, image) {
            detectTransformGestures { center, delta, zoom, _ ->
                val scale = (viewport.scale * zoom).coerceIn(1f, 6f)
                val fit = minOf(size.width.toFloat() / image.width, size.height.toFloat() / image.height)
                fun shift(current: Float, anchor: Float, drag: Float, length: Int, pixels: Int): Float {
                    val limit = ((pixels * fit * scale / length - 1) / 2).coerceAtLeast(0f)
                    return (current + drag / length + (current + .5f - anchor / length) *
                        (scale / viewport.scale - 1)).coerceIn(-limit, limit)
                }
                viewport.pan = Offset(shift(viewport.pan.x, center.x, delta.x, size.width, image.width),
                    shift(viewport.pan.y, center.y, delta.y, size.height, image.height))
                viewport.scale = scale
            }
        }
        .graphicsLayer {
            scaleX = viewport.scale
            scaleY = viewport.scale
            translationX = viewport.pan.x * size.width
            translationY = viewport.pan.y * size.height
        })
}
