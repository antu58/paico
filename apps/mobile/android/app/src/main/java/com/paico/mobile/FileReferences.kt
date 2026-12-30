package com.paico.mobile

import android.graphics.BitmapFactory
import androidx.compose.foundation.Image
import androidx.compose.foundation.clickable
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.unit.sp
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.*
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream

@Composable
internal fun ResultPage(model: AppModel, session: String, result: ChatResult,
                        gallery: List<ChatResult>, select: (ChatResult) -> Unit, close: () -> Unit) {
    val (card, item) = result
    val client = model.fileClient
    ResourceFullscreen(item.filename, model.t("退出全屏", "Exit full screen"), close, actions = {
        key(result) { ResourceDownload(model, session, result) }
    }) {
        if (client == null || !model.foreground || model.viewedConversation != session) {
            SideEffect { close() }
        } else if (card.kind == "artifact") {
            var preview by remember { mutableStateOf<ResourcePreview?>(null) }
            var failure by remember { mutableStateOf<Pair<String, String>?>(null) }
            LaunchedEffect(result) {
                try { preview = withContext(Dispatchers.IO) { client.preview(card, item) } }
                catch (e: CancellationException) { throw e }
                catch (e: Exception) { failure = resourceError(e) }
            }
            failure?.let { Text(model.t(it.first, it.second), color = linear.danger) }
                ?: preview?.let { page ->
                    if (page.bitmap != null) ZoomableImage(page.bitmap.asImageBitmap(), item.name, remember { ImageViewport() })
                    else FileDocument(model, FileText(page.text, false), html = item.isHTML, staticOnly = canvasMode(item.canvas) == "standalone")
                } ?: FileLoading()
        } else key(result) {
            val node = model.workspace.nodes.find { it.node_id == item.node_id }
            val previous = remember { node }
            val blocked = filePreviewBlock(previous, node, model.toolNetworkAvailable && model.approvalsOnline)
            val at = gallery.indexOf(result)
            fun move(delta: Int) { gallery.getOrNull(at + delta)?.let(select) }
            Box(Modifier.fillMaxSize()) {
                FileReader(model, client, card, item, blocked, if (gallery.size > 1) ::move else null)
                if (gallery.size > 1) Row(Modifier.align(Alignment.BottomCenter).padding(bottom = 12.dp)
                    .background(linear.canvas.copy(alpha = .92f), RoundedCornerShape(50)), verticalAlignment = Alignment.CenterVertically) {
                    LinearIconAction("‹", model.t("上一张", "Previous"), Modifier.testTag("media-prev"), at > 0) { move(-1) }
                    Text("${at + 1} / ${gallery.size}", fontSize = 13.sp, color = linear.ink)
                    LinearIconAction("›", model.t("下一张", "Next"), Modifier.testTag("media-next"), at < gallery.lastIndex) { move(1) }
                }
            }
        }
    }
}

@Composable
internal fun ResultImage(model: AppModel, result: ChatResult, alt: String, ratio: Float? = null, radius: Int = 12,
                         player: MediaPlayhead? = null, open: () -> Unit) {
    val (card, item) = result
    val client = model.fileClient
    val node = model.workspace.nodes.find { it.node_id == item.node_id }
    val previous = remember(result) { node }
    val online = model.foreground && model.toolNetworkAvailable && model.approvalsOnline
    var visible by remember { mutableStateOf(false) }
    val cache = LocalContext.current.cacheDir
    val title = alt.takeUnless { it == "\uFFFC" } ?: item.filename
    Box(Modifier.onGloballyPositioned { visible = !it.boundsInWindow().isEmpty }
        .fillMaxWidth().heightIn(min = 48.dp), contentAlignment = Alignment.Center) {
        val readable = filePreviewBlock(previous, node, online) == null && result.isPhoto
        // Keep the last authorized frame on screen during a seek, never across a grant or account change.
        var loaded by remember(player ?: result, client, readable, model.filePreviewEpoch) {
            mutableStateOf<Pair<ChatResult, android.graphics.Bitmap>?>(null)
        }
        var failed by remember(result, client, readable, model.filePreviewEpoch) { mutableStateOf(false) }
        if (visible && readable && loaded?.first != result && !failed && client != null) LaunchedEffect(result, client, model.filePreviewEpoch) {
            try { loaded = result to withContext(Dispatchers.IO) { client.previewBitmap(cache, card, item, 1536) } }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { failed = true }
        }
        val image = loaded?.second
        val action = Modifier.heightIn(max = 760.dp)
            .aspectRatio(ratio ?: image?.let { it.width.toFloat() / it.height } ?: 1.8f)
            .clip(RoundedCornerShape(radius.dp)).background(linear.panel).clickable(role = Role.Button, onClick = open)
        if (!readable || failed || client == null) {
            Box(action, contentAlignment = Alignment.Center) { Text("$title ↗", color = linear.link, fontSize = 12.sp) }
        } else if (image == null) Box(action)
        else {
            val current = loaded?.first == result
            Image(image.asImageBitmap(), title, if (current) action.testTag("result-image-${item.id}") else action,
                contentScale = if (ratio == null) ContentScale.Fit else ContentScale.Crop)
            if (!current && player?.playing == false) LinearProgressIndicator(Modifier.fillMaxWidth().align(Alignment.BottomCenter))
        }
    }
}

@Composable
private fun FileReader(model: AppModel, client: ResourceClient, original: MessageResource, item: ResourceItem, blocked: String?, move: ((Int) -> Unit)?) {
    var refreshed by remember { mutableStateOf<MessageResource?>(null) }
    val card = refreshed ?: original
    val file = card.items.first { it.id == item.id }
    var error by remember { mutableStateOf<Pair<String, String>?>(null) }
    if (blocked != null) SideEffect { error = resourceError(blocked) }
    val failure = blocked?.let(::resourceError) ?: error
    if (failure != null) {
        Box(Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Text(model.t(failure.first, failure.second), Modifier.testTag("file-error"), color = linear.danger)
        }
        return
    }
    fun fail(e: Exception) {
        if (error == null) error = when {
            e is ApiFailure && e.body.has("code") -> resourceError(e)
            e is ApiFailure && e.status in 401..403 -> resourceError("ACCESS_REVOKED")
            e is java.io.IOException -> resourceError("INTERRUPTED")
            else -> resourceError("UNSUPPORTED")
        }
    }
    if (file.preview_kind == null && refreshed == null) {
        LaunchedEffect(original) {
            try { refreshed = original.withPreviewTypes(client.update(original, null)) }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { fail(e) }
        }
        return FileLoading()
    }
    when (file.previewKind) {
        null -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            Text(model.t("暂不支持预览，请下载查看", "Download to view this file"), Modifier.testTag("file-unsupported"))
        }
        "video", "pdf" -> {
            val ranges = remember { PreviewRanges(client, card, file) }
            DisposableEffect(ranges) { onDispose { ranges.close() } }
            if (file.previewKind == "video") FileVideo(model, ranges, ::fail)
            else FilePdf(model, ranges, ::fail)
        }
        "image" -> {
            val cache = LocalContext.current.cacheDir
            var bitmap by remember { mutableStateOf<android.graphics.Bitmap?>(null) }
            LaunchedEffect(file) {
                try {
                    bitmap = withContext(Dispatchers.IO) { client.previewBitmap(cache, card, file) }
                } catch (e: CancellationException) { throw e }
                catch (e: Exception) { fail(e) }
            }
            bitmap?.let { ZoomableImage(it.asImageBitmap(), file.filename, remember { ImageViewport() }, move) } ?: FileLoading()
        }
        else -> {
            var content by remember { mutableStateOf<FileText?>(null) }
            LaunchedEffect(file) {
                try { content = client.previewText(card, file) }
                catch (e: CancellationException) { throw e }
                catch (e: Exception) { fail(e) }
            }
            content?.let { FileDocument(model, it, file.previewKind == "markdown", file.isHTML && !it.truncated) } ?: FileLoading()
        }
    }
}

@Composable
internal fun FileLoading() {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        CircularProgressIndicator(Modifier.testTag("file-loading"))
    }
}

internal val ResourceItem.isHTML get() = name.endsWith(".html", true) || name.endsWith(".htm", true)

@Composable
internal fun FileDocument(model: AppModel, value: FileText, markdown: Boolean = false, html: Boolean = false, staticOnly: Boolean = false) {
    if (html) {
        var source by remember { mutableStateOf(false) }
        Column {
            LinearTextButton({ source = !source }, Modifier.testTag("resource-source-toggle")) {
                Text(if (source) model.t("预览", "Preview") else model.t("源码", "Source"))
            }
            if (source) FileDocument(model, value)
            else {
                if (staticOnly) Text(model.t("静态预览", "Static preview"), color = linear.muted)
                StaticPage(value.text)
            }
        }
        return
    }
    val blocks = remember(value) { resourceTextBlocks(value.text.ifEmpty { model.t("空文件", "Empty file") }) }
    Column(Modifier.fillMaxSize(), horizontalAlignment = Alignment.CenterHorizontally) {
        if (value.truncated) Text(model.t("已截断，仅展示前 1 MiB，可下载查看完整文件",
            "Truncated. Showing the first 1 MiB. Download to view the full file."),
            Modifier.testTag("file-truncated").padding(horizontal = 16.dp, vertical = 8.dp),
            style = MaterialTheme.typography.labelLarge, color = linear.warning)
        LazyColumn(Modifier.widthIn(max = 800.dp).fillMaxSize().testTag(if (markdown) "file-markdown" else "file-source"),
            contentPadding = PaddingValues(16.dp)) {
            items(blocks) { block ->
                if (markdown) {
                    val nodes = remember(block) { runCatching { fileMarkdown(block) }.getOrNull() }
                    if (nodes != null) {
                        Column(Modifier.padding(bottom = 10.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                            nodes.forEach { MarkdownBlock(model, it, true, false) }
                        }
                        return@items
                    }
                }
                Text(block, style = LinearTokens.mono, color = linear.ink)
            }
        }
    }
}

private suspend fun ResourceClient.previewBitmap(cache: File, card: MessageResource, file: ResourceItem, edge: Int = 4096): android.graphics.Bitmap {
    val temp = File.createTempFile("preview", null, cache)
    try {
        FileInputStream(temp).use { stream ->
            FileOutputStream(temp).use { output ->
                check(temp.delete()) // Anonymous descriptor, including on cancellation or process death.
                readPreview(card, file, null) { input, _ -> copyResource(input, output, file.size_bytes) }
            }
            currentCoroutineContext().ensureActive()
            val options = BitmapFactory.Options().apply { inJustDecodeBounds = true; inSampleSize = 1 }
            BitmapFactory.decodeFileDescriptor(stream.fd, null, options)
            require(options.outWidth > 0 && options.outHeight > 0)
            options.inJustDecodeBounds = false
            while (maxOf(options.outWidth, options.outHeight) / options.inSampleSize > edge) options.inSampleSize *= 2
            return requireNotNull(BitmapFactory.decodeFileDescriptor(stream.fd, null, options))
        }
    } finally { temp.delete() }
}
