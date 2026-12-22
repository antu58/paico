package com.paico.mobile

import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView

// No production implementation. The host owns verification, isolation and public gesture attribution.
// Only preverified native surfaces are handed to the client, never document bytes or URLs.
internal interface CanvasHost {
    val state: CanvasSession
    fun authorize(key: CanvasKey, mode: String, bytes: Long): CanvasSurface?
    fun drain()
}

internal interface CanvasSurface {
    val view: View
    val grant: CanvasGrant
    val revision: Long
    val initial: String
    val savedEditId: String? get() = null
    fun bind(restored: String, report: (sequence: Long, publicGesture: Boolean, raw: String) -> Boolean)
    fun close()
}

internal fun CanvasHost.attach(message: Message, item: ResourceItem): CanvasSurface? {
    val mode = canvasMode(item.canvas) ?: return null
    val key = CanvasKey(state.account, state.session, message.id, item.version)
    val row = message.wire().apply { addProperty("session_id", key.session) }
    if (!message.canvasEligible || message.resource?.items?.last() != item ||
        !key.candidate(row, mode)) return null
    val surface = runCatching { authorize(key, mode, item.size_bytes) }.getOrNull() ?: return null
    if (mode == "snapshot") state.revoke(key.message)
    return runCatching {
        val grant = surface.grant
        val view = surface.view
        check(grant.key == key && grant.mode == mode && grant.window === view && grant.eligible(1, row))
        if (mode == "isolated") {
            check(state.open(grant, 1, row, surface.revision, surface.initial, surface.savedEditId))
            surface.bind(checkNotNull(state.restore(key))) { seq, gesture, raw ->
                state.change(key, view, grant.instance, grant.origin, seq, view.isShown && view.hasWindowFocus() &&
                    view.getGlobalVisibleRect(android.graphics.Rect()), gesture, raw)
            }
        }
        surface
    }.getOrElse { surface.close(); null }
}

@Composable
internal fun CanvasPanel(model: AppModel, surface: CanvasSurface, item: ResourceItem) {
    var full by remember(surface) { mutableStateOf(false) }
    DisposableEffect(surface) { onDispose { surface.close() } }
    if (surface.grant.mode == "snapshot") Text(model.t("网页快照", "Page snapshot"))
    LinearTextButton({ full = true }, Modifier.heightIn(min = 48.dp).testTag("canvas-expand")) {
        Text(model.t("全屏", "Full screen"))
    }
    @Composable fun Mount(modifier: Modifier) {
        AndroidView(factory = { context -> FrameLayout(context).apply {
            val child = surface.view
            (child.parent as? ViewGroup)?.removeView(child)
            addView(child, -1, -1)
        } }, modifier = modifier.testTag("canvas-view"))
    }
    val slot = Modifier.fillMaxWidth().height(240.dp)
    if (full) {
        Spacer(slot)
        ResourceFullscreen(item.filename, model.t("退出全屏", "Exit full screen"), { full = false }) {
            Mount(Modifier.fillMaxSize())
        }
    } else Mount(slot)
}
