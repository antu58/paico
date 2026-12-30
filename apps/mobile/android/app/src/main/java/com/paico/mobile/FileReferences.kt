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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.*
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream

@Composable
internal fun ResultPage(model: AppModel, session: String, result: ChatResult, close: () -> Unit) {
    val (card, item) = result
    val client = model.fileClient
    ResourceFullscreen(item.filename, model.t("退出全屏", "Exit full screen"), close, actions = {
        ResourceDownload(model, session, result)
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
                    else FileDocument(model, FileText(page.text, false), html = item.isHTML)
                } ?: FileLoading()
        } else {
            val node = model.workspace.nodes.find { it.node_id == item.node_id }
            val previous = remember { node }
            val blocked = filePreviewBlock(previous, node, model.toolNetworkAvailable && model.approvalsOnline)
            FileReader(model, client, card, item, blocked)
        }
    }
}

@Composable
internal fun ResultImage(model: AppModel, result: ChatResult, alt: String, open: () -> Unit) {
    val (card, item) = result
    val client = model.fileClient
    val node = model.workspace.nodes.find { it.node_id == item.node_id }
    val previous = remember(result) { node }
    val online = model.foreground && model.toolNetworkAvailable && model.approvalsOnline
    var visible by remember { mutableStateOf(false) }
    val cache = LocalContext.current.cacheDir
    val title = alt.takeUnless { it == "\uFFFC" } ?: item.filename
    Box(Modifier.onGloballyPositioned { visible = !it.boundsInWindow().isEmpty }
        .heightIn(min = 48.dp), contentAlignment = Alignment.CenterStart) {
        var bitmap by remember(result, client, model.filePreviewEpoch) { mutableStateOf<android.graphics.Bitmap?>(null) }
        val readable = filePreviewBlock(previous, node, online) == null && item.previewKind == "image" &&
            item.mime_type in setOf("image/png", "image/jpeg", "image/gif", "image/webp")
        if (visible && readable && bitmap == null && client != null) LaunchedEffect(result, client) {
            try { bitmap = withContext(Dispatchers.IO) { client.previewBitmap(cache, card, item, 1536) } }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { /* The link still opens the detailed error or download. */ }
        }
        val image = bitmap
        val action = Modifier.clickable(role = Role.Button, onClick = open)
        if (image == null || !readable) Text(title, action, color = linear.link)
        else Image(image.asImageBitmap(), title, action.widthIn(max = 540.dp).fillMaxWidth()
            .aspectRatio(image.width.toFloat() / image.height).testTag("result-image-${item.id}"))
    }
}

@Composable
private fun FileReader(model: AppModel, client: ResourceClient, original: MessageResource, item: ResourceItem, blocked: String?) {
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
            bitmap?.let { ZoomableImage(it.asImageBitmap(), file.filename, remember { ImageViewport() }) } ?: FileLoading()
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
internal fun FileDocument(model: AppModel, value: FileText, markdown: Boolean = false, html: Boolean = false) {
    if (html) {
        var source by remember { mutableStateOf(false) }
        Column {
            LinearTextButton({ source = !source }, Modifier.testTag("resource-source-toggle")) {
                Text(if (source) model.t("预览", "Preview") else model.t("源码", "Source"))
            }
            if (source) FileDocument(model, value)
            else StaticPage(value.text)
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
