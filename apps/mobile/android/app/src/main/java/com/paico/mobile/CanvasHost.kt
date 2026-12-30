package com.paico.mobile

import android.view.ContextThemeWrapper
import android.view.ViewGroup
import android.webkit.*
import android.widget.FrameLayout
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import com.google.gson.JsonObject
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import java.util.UUID
import kotlin.math.roundToInt

// Only presentation metadata crosses activity recreation. The replacement surface needs its own GET.
internal class CanvasWindow(val key: CanvasKey, val player: MediaPlayhead? = null) { var hash: String? = null }

// A host is tied to one authenticated repository, owner and conversation. It never accepts document bytes.
internal class CanvasHost(parent: CoroutineScope, private val client: CanvasClient,
                          private val owner: String, val state: CanvasSession,
                          private val validateWindow: (CanvasKey, String?) -> Unit, private val media: MediaStore? = null,
                          val current: () -> Boolean) {
    private val scope = CoroutineScope(parent.coroutineContext + SupervisorJob(parent.coroutineContext[Job]))
    private val surfaces = mutableMapOf<String, Surface>()
    private val slots = Semaphore(2)

    fun acquire(message: Message, item: ResourceItem, reply: String? = null): Surface {
        val key = CanvasKey(state.account, state.session, message.id, item.version, reply)
        val existing = surfaces[message.id]
        if (existing?.key == key && existing.matches(message, item)) {
            existing.references++
            return existing
        }
        val surface = Surface(key, message, item)
        surfaces.put(message.id, surface)?.stop()
        surface.load()
        return surface
    }

    fun detach(surface: Surface) {
        if (--surface.references == 0 && surfaces[surface.key.message] === surface) {
            surface.flush()
            // Keep only the small ledger and its lease while a lazy row is off screen.
            // An SSE invalidation must still refresh an undelivered edit before the next chat.
            if (surface.detach()) return
            surfaces.remove(surface.key.message)
        }
    }

    fun invalidate(event: WorkspaceEvent? = null) {
        if (event == null) surfaces.values.toList().forEach { it.load() }
        else if (event.payload.str("session_id") == state.session) {
            val surface = surfaces[event.payload.str("message_id")]
            if (surface != null && event.payload.str("version").toLongOrNull() == surface.key.version) surface.load()
        }
    }

    fun reconcile(chat: Conversation) {
        state.keys().forEach { key ->
            val message = key.row(chat)
            if (message?.canvasEligible != true || message.resource?.items?.lastOrNull()?.version != key.version) {
                surfaces[key.message]?.takeIf { it.key == key }?.let { surfaces.remove(key.message)?.stop() }
                state.revoke(key.message)
            }
        }
    }

    fun close() {
        scope.cancel()
        delayed.clear()
        surfaces.values.forEach { it.stop() }
        surfaces.clear()
        state.close()
    }

    private val delayed = mutableMapOf<CanvasKey, Job>()
    private fun schedule(key: CanvasKey) {
        delayed.remove(key)?.cancel()
        delayed[key] = scope.launch {
            delay(310)
            delayed.remove(key)
            if (!current()) return@launch
            val edit = state.due(key) ?: return@launch
            val body = edit.wire().apply { remove("message_id"); remove("version") }
            try {
                val ack = client.request(key, body).canvasReceipt(edit)
                state.saved(edit, ack)
                if (state.needsSave(key)) schedule(key)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                if (!state.writing(edit)) return@launch
                state.saved(edit, null)
                val surface = surfaces[key.message]
                when ((e as? ApiFailure)?.status) {
                    401, 403, 404, 410 -> { state.revoke(key.message); surface?.stop(); validateWindow(key, null) }
                    409 -> { state.conflict(key); surface?.load() }
                    else -> surface?.unsaved = true
                }
            }
        }
    }

    fun drain() {
        check(current())
        surfaces.values.forEach { check(it.flush()) }
    }

    inner class Surface(val key: CanvasKey, private val message: Message, private val item: ResourceItem) {
        private val mode = requireNotNull(canvasMode(item.canvas))
        private val row = message.wire().apply { addProperty("session_id", key.session) }
        private var grant: CanvasGrant? = null
        private var reading: Job? = null
        private var expiry: Job? = null
        private var coalesce: Job? = null
        private var sequence = 0L
        var doc by mutableStateOf<CanvasDocument?>(null)
            private set
        var loading by mutableStateOf(false)
            private set
        var selection by mutableStateOf(JsonObject())
            private set
        var unsaved by mutableStateOf(false)
        var conflict by mutableStateOf(false)
            private set

        var page: WebView? = null
        var pageFailed by mutableStateOf(false)

        fun releasePage() {
            page?.let {
                (it.parent as? ViewGroup)?.removeView(it)
                it.destroy()
            }
            page = null
        }

        var references = 1
        private val mounted get() = references > 0
        fun matches(row: Message, resource: ResourceItem) = mounted && row == message && item == resource

        fun detach(): Boolean {
            releasePage()
            if (grant != null && current()) {
                grant = null
                doc = null
                coalesce?.cancel()
                return true
            }
            stop()
            return false
        }

        fun stop() {
            releasePage()
            reading?.cancel()
            loading = false
            expiry?.cancel()
            coalesce?.cancel()
            doc = null
            grant = null
        }

        fun reload() {
            pageFailed = false
            state.revoke(key.message)
            selection = JsonObject()
            conflict = false
            unsaved = false
            load()
        }

        fun load() {
            reading?.cancel()
            loading = false
            if (!current() || surfaces[key.message] !== this || !message.canvasEligible ||
                message.resource?.items?.last() != item || !key.candidate(row, mode)) return
            loading = true
            reading = scope.launch {
                try {
                    val token = media?.generation
                    val data = slots.withPermit {
                        withTimeout(5000) {
                            val raw = client.request(key)
                            withContext(Dispatchers.Default) {
                                raw.canvasDocument(key, owner, item, System.currentTimeMillis(), client.expires)
                            }
                        }
                    }
                    ensureActive()
                    if (!current() || surfaces[key.message] !== this@Surface) return@launch
                    check(data.expires > System.currentTimeMillis() && (doc == null || doc?.hash == data.hash))
                    if (data.html != null && media != null && media.generation == token) {
                        val ref = MediaRef(key.session, requireNotNull(message.resource), item)
                        media.load(ref, true) { data.html.encodeToByteArray() }
                        if (!current() || surfaces[key.message] !== this@Surface) return@launch
                    }
                    val fresh = CanvasGrant(key, this@Surface, UUID.randomUUID().toString(), "core", mode, data.expires)
                    if (mode == "isolated") {
                        flush()
                        val opened = state.open(fresh, 1, row, data.revision, data.state, data.edit)
                        conflict = state.conflicted(key)
                        check(opened || conflict)
                        if (mounted) grant = fresh
                        state.watermarks(key, data.revision, data.delivered, data.edit, data.at)
                        selection = checkNotNull(canvasState(checkNotNull(state.restore(key))))
                        if (!state.needsSave(key)) unsaved = false
                    } else state.revoke(key.message)
                    validateWindow(key, data.hash)
                    if (mounted) doc = data
                    expiry?.cancel()
                    expiry = scope.launch {
                        delay(data.expires - System.currentTimeMillis())
                        state.revoke(key.message)
                        validateWindow(key, null)
                        releasePage()
                        grant = null
                        doc = null
                        if (!mounted) surfaces.remove(key.message, this@Surface)
                    }
                } catch (e: CancellationException) {
                    if (e !is TimeoutCancellationException || !isActive) throw e
                    validateWindow(key, null)
                    releasePage()
                    grant = null
                    doc = null
                } catch (e: Exception) {
                    if (e !is java.io.IOException) state.revoke(key.message)
                    validateWindow(key, null)
                    releasePage()
                    grant = null
                    doc = null
                } finally {
                    if (isActive) loading = false
                }
            }
        }

        // Native input only. Keep the last frame locally even during a fast drag.
        fun change(block: CanvasBlock, value: Int? = null) {
            val lease = grant ?: return
            if (!mounted || conflict || !current() || lease.expires <= System.currentTimeMillis() ||
                doc?.blocks?.any { it === block } != true || surfaces[key.message] !== this) return
            val next = when {
                block.kind == "button" -> block.state ?: return
                block.kind == "range" && value != null && value in block.min..block.max ->
                    selection.deepCopy().apply { addProperty(block.key, value) }
                else -> return
            }
            if (next == selection || canvasState(next.toString()) == null) return
            selection = next
            if (coalesce?.isActive != true) coalesce = scope.launch { delay(36); flush() }
        }

        fun flush(): Boolean {
            val lease = grant ?: return true
            if (!current() || surfaces[key.message] !== this || lease.expires <= System.currentTimeMillis()) return false
            if (state.restore(key)?.let(::canvasState) == selection) return true
            if (!state.change(key, this, lease.instance, lease.origin, ++sequence, true, true, selection.toString())) return false
            unsaved = false
            schedule(key)
            return true
        }
    }
}

// The conversation owns the surface even if its message row scrolls off screen.
@Composable
internal fun CanvasHost.mountedSurface(message: Message, item: ResourceItem, reply: String?): CanvasHost.Surface? {
    var surface by remember(this, message, item, reply) { mutableStateOf<CanvasHost.Surface?>(null) }
    DisposableEffect(this, message, item, reply) {
        val held = acquire(message, item, reply)
        surface = held
        onDispose { detach(held) }
    }
    return surface
}

@Composable
internal fun CanvasOverlay(model: AppModel, chat: Conversation) {
    val window = model.canvasWindow?.takeIf { it.key.session == chat.id && it.key.account == model.draftAccountScope } ?: return
    val host = model.canvasFor(chat.id) ?: return
    val message = window.key.row(chat) ?: return
    val item = message.resource?.items?.lastOrNull()?.takeIf { it.version == window.key.version && it.canvas != null } ?: return
    val held = host.mountedSurface(message, item, window.key.reply) ?: return
    val doc = held.doc
    var source by remember(window) { mutableStateOf(false) }
    ResourceFullscreen(item.filename, model.t("关闭", "Close"), { model.canvasWindow = null }, actions = {
        ResourceDownload(model, chat.id, ChatResult(message.resource, item, window.key.reply))
        if (item.isHTML) LinearTextButton({ source = !source }, Modifier.testTag("resource-source-toggle")) {
            Text(if (source) model.t("预览", "Preview") else model.t("源码", "Source"))
        }
    }) {
        val single = doc?.blocks?.singleOrNull()
        when {
            source || (doc == null && !held.loading) -> {
                var text by remember { mutableStateOf<String?>(doc?.html) }
                var error by remember { mutableStateOf(false) }
                if (text == null) LaunchedEffect(window) {
                    try {
                        text = withContext(Dispatchers.IO) { requireNotNull(model.fileClient).preview(message.resource, item, model.media, chat.id).text }
                    } catch (e: CancellationException) { throw e }
                    catch (_: Exception) { error = true }
                }
                if (error) Text(model.t("读取失败", "Could not read file"))
                else text?.let { FileDocument(model, FileText(it, false), html = !source && item.isHTML) } ?: FileLoading()
            }
            doc == null -> FileLoading()
            doc.html != null -> Column(Modifier.fillMaxSize()) {
                ArtifactPage(model, held, doc.html, Modifier.fillMaxWidth().weight(1f))
                window.player?.let { Box(Modifier.padding(horizontal = 16.dp)) { TimelineControls(model, it, page = true) } }
            }
            single?.bitmap != null -> ZoomableImage(single.bitmap.asImageBitmap(), single.text, remember { ImageViewport() })
            else -> Column {
                if (held.conflict) LinearTextButton(held::reload) { Text(model.t("载入新版", "Reload")) }
                else if (held.unsaved) Text(model.t("更改未保存", "Changes not saved"))
                CanvasContent(held, Modifier.fillMaxSize())
            }
        }
    }
}

@Composable
private fun CanvasContent(surface: CanvasHost.Surface, modifier: Modifier) {
    val doc = surface.doc ?: return
    val view = LocalView.current
    var visible by remember { mutableStateOf(false) }
    Column(modifier.testTag("canvas-view").onGloballyPositioned { visible = !it.boundsInWindow().isEmpty }
        .verticalScroll(rememberScrollState()).padding(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        doc.blocks.forEachIndexed { index, block ->
            val tag = Modifier.testTag("canvas-block-$index")
            when (block.kind) {
                "text", "heading" -> resourceTextBlocks(block.text).forEach {
                    Text(it, tag, color = linear.ink, style = if (block.kind == "heading")
                        MaterialTheme.typography.titleMedium else MaterialTheme.typography.bodyMedium)
                }
                "image" -> Image(block.bitmap!!.asImageBitmap(), block.text, tag.fillMaxWidth().heightIn(max = 1024.dp).aspectRatio(
                    block.bitmap.width.toFloat() / block.bitmap.height))
                "button" -> LinearSecondaryButton({
                    if (visible && view.isShown && view.hasWindowFocus()) surface.change(block)
                }, tag.heightIn(min = 48.dp), !surface.conflict) {
                    Text((if (surface.selection == block.state) "✓ " else "") + block.text)
                }
                "range" -> {
                    val position = surface.selection.get(block.key)?.toString()?.toDoubleOrNull()
                        ?.takeIf { it >= block.min && it <= block.max }?.roundToInt() ?: block.value
                    Text(block.text + "  " + position, color = linear.ink)
                    Slider(position.toFloat(), {
                        if (visible && view.isShown && view.hasWindowFocus()) surface.change(block, it.roundToInt())
                    }, tag, enabled = !surface.conflict, valueRange = block.min.toFloat()..block.max.toFloat())
                }
            }
        }
    }
}

// A data: document has an opaque origin. Keep it attached to just one slot at a time.
@Suppress("SetJavaScriptEnabled", "DEPRECATION")
// No canvas authority: disable script, external navigation, file access and network loads.
@Composable
internal fun StaticPage(html: String) {
    AndroidView(modifier = Modifier.fillMaxSize().clipToBounds().testTag("artifact-page"), factory = { context ->
        WebView(context).apply {
            settings.allowFileAccess = false
            settings.allowContentAccess = false
            settings.blockNetworkLoads = true
            settings.setSupportMultipleWindows(true)
            setOnLongClickListener { true }
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true
            }
            val policy = """<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'"><meta name="viewport" content="width=device-width">"""
            loadDataWithBaseURL(null, policy + html, "text/html", "UTF-8", null)
        }
    }, onRelease = { it.destroy() })
}

@Composable
private fun ArtifactPage(model: AppModel, surface: CanvasHost.Surface, html: String, modifier: Modifier) {
    if (surface.pageFailed) {
        LinearTextButton(surface::reload) { Text(model.t("安全预览失败，重试", "Safe preview failed. Retry")) }
        return
    }
    val theme = if (linear.dark) android.R.style.Theme_Material_NoActionBar else android.R.style.Theme_Material_Light_NoActionBar
    val player = model.canvasWindow?.player
    fun showMinute(view: WebView?) {
        if (player != null && view != null && view === surface.page)
            view.evaluateJavascript("window.postMessage({paicoMinute:${player.minute}}, '*')", null)
    }
    LaunchedEffect(player?.minute) { showMinute(surface.page) }
    AndroidView(modifier = modifier.testTag("artifact-page"), factory = { context ->
        FrameLayout(context).apply {
            val page = surface.page ?: WebView(ContextThemeWrapper(context, theme)).apply {
                settings.apply {
                    allowFileAccess = false
                    allowContentAccess = false
                    allowFileAccessFromFileURLs = false
                    allowUniversalAccessFromFileURLs = false
                    blockNetworkLoads = true
                    domStorageEnabled = false
                    cacheMode = WebSettings.LOAD_NO_CACHE
                    javaScriptCanOpenWindowsAutomatically = false
                    setSupportMultipleWindows(true)
                    setGeolocationEnabled(false)
                    javaScriptEnabled = true
                }
                importantForAutofill = android.view.View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS
                setOnLongClickListener { true }
                setDownloadListener { _, _, _, _, _ -> }
                val prefix = """
                    <!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
                    <meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'; worker-src 'none'">
                    <script>for(const k of ['RTCPeerConnection','webkitRTCPeerConnection','open','alert','prompt','confirm'])Object.defineProperty(window,k,{value:undefined,writable:false,configurable:false})</script>
                """.trimIndent()
                val initial = "data:text/html;base64," + java.util.Base64.getEncoder().encodeToString((prefix + html).toByteArray())
                webViewClient = object : WebViewClient() {
                    override fun onPageFinished(view: WebView, url: String) { showMinute(view) }
                    override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest) = true
                    override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest) =
                        if (request.isForMainFrame && request.url.toString() == initial) null else WebResourceResponse("text/plain", "utf-8", 403, "Blocked", emptyMap(), null)
                    override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
                        if (view === surface.page) {
                            surface.releasePage()
                            surface.pageFailed = true
                        }
                        return true
                    }
                    override fun onReceivedError(view: WebView, request: WebResourceRequest, error: WebResourceError) {
                        if (request.isForMainFrame && view === surface.page) {
                            surface.releasePage()
                            surface.pageFailed = true
                        }
                    }
                }
                surface.page = this
                loadUrl(initial)
            }
            (page.parent as? ViewGroup)?.removeView(page)
            addView(page, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
        }
    }, onRelease = { it.removeAllViews() })
}
