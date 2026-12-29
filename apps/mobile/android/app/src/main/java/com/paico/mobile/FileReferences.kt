package com.paico.mobile

import android.graphics.BitmapFactory
import androidx.compose.foundation.clickable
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
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.*
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream

@Composable
internal fun FileReferences(model: AppModel, session: String, card: MessageResource, busy: Boolean,
                            errors: Map<ResourceItem, Pair<String, String>>, download: (List<ResourceItem>) -> Unit) {
    val (cleared, items) = card.items.partition { it.status == "cleared" }
    cleared.forEach { ClearedFile(model, it.filename, it.mime_type.startsWith("image/")) }
    if (items.isEmpty()) return
    var open by remember { mutableStateOf(false) }
    var preview by remember { mutableStateOf<ResourceItem?>(null) }
    val client = model.fileClient
    val current = model.viewedConversation == session && model.foreground
    val online = model.toolNetworkAvailable && model.approvalsOnline
    val tap = Modifier.heightIn(min = 48.dp)
    val count = items.size
    val single = items.singleOrNull()
    fun offline(item: ResourceItem) = !online || model.workspace.nodes.any { it.node_id == item.node_id && !it.online }
    @Composable fun Source(item: ResourceItem) {
        val disconnected = offline(item)
        val prefix = if (disconnected) model.t("离线 · ", "Offline · ") else ""
        Text("$prefix${fileSizeLabel(item.size_bytes)} · ${item.device_name}", color = if (disconnected) linear.warning else linear.muted,
            style = MaterialTheme.typography.labelMedium, maxLines = if (open) 2 else 1, overflow = TextOverflow.Ellipsis)
    }
    if (single == null) Row(Modifier.fillMaxWidth().clickable(role = Role.Button) { open = !open }.then(tap)
        .testTag("resource-files-${card.id}").padding(vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
        FileGlyph()
        Text(model.t("$count 个文件", "$count files"), Modifier.weight(1f).padding(start = 10.dp), color = linear.ink)
        Text(if (open) model.t("收起", "Collapse") else model.t("展开", "Expand"), color = linear.secondary)
    }
    var refreshed by remember { mutableStateOf<MessageResource?>(null) }
    if (single == null && !open) return
    if (client != null && current && online && refreshed == null && items.any { it.preview_kind == null }) {
        var failure by remember { mutableStateOf<Pair<String, String>?>(null) }
        LaunchedEffect(card) {
            try {
                refreshed = card.withPreviewTypes(client.update(card, null))
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) { failure = resourceError(e) }
        }
        if (failure == null) LinearProgressIndicator(Modifier.fillMaxWidth())
        failure?.let { Text(model.t(it.first, it.second), color = linear.danger) }
    }
    val authorized = refreshed ?: card
    if (single == null) LinearTextButton({ download(items) }, tap, !busy && online) {
        Text(model.t("全部下载", "Download all"))
    }
    items.forEach { item ->
        val file = authorized.items.first { it.id == item.id }
        val enabled = file.previewKind != null && client != null && current && !offline(item)
        Row(verticalAlignment = Alignment.CenterVertically) {
            FileGlyph()
            Column(Modifier.weight(1f).then(tap)
                .then(if (file.previewKind != null) Modifier.testTag("preview-${item.id}") else Modifier)
                .clickable(enabled = enabled, role = Role.Button) { preview = file }.padding(horizontal = 8.dp),
                verticalArrangement = Arrangement.Center) {
                Text(item.filename, maxLines = 1, overflow = TextOverflow.MiddleEllipsis,
                    style = MaterialTheme.typography.bodyMedium, color = if (enabled) linear.link else linear.secondary,
                    textDecoration = if (enabled) androidx.compose.ui.text.style.TextDecoration.Underline else null)
                Source(item)
            }
            LinearTextButton({ download(listOf(item)) }, tap.testTag("download-${item.id}"), !busy && !offline(item)) {
                Text(model.t("下载", "Download"))
            }
        }
        (errors[item] ?: item.error_code.takeIf { it.isNotBlank() }?.let(::resourceError))?.let {
            Text(model.t(it.first, it.second), color = linear.danger, style = MaterialTheme.typography.labelMedium)
        }
    }
    if (!current || client == null) {
        SideEffect { preview = null }
        return
    }
    preview?.let { file ->
        key(file) {
            val node = model.workspace.nodes.find { it.node_id == file.node_id }
            var previous by remember { mutableStateOf(node) }
            val blocked = filePreviewBlock(previous, node, online)
            if (blocked == null && previous != node) SideEffect { previous = node }
            ResourceFullscreen(file.filename, model.t("退出全屏", "Exit full screen"), { preview = null }) {
                FileReader(model, client, authorized, file, blocked)
            }
        }
    }
}

@Composable
private fun FileReader(model: AppModel, client: ResourceClient, card: MessageResource, file: ResourceItem, blocked: String?) {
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
    when (file.previewKind) {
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

private suspend fun ResourceClient.previewBitmap(cache: File, card: MessageResource, file: ResourceItem): android.graphics.Bitmap {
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
            while (maxOf(options.outWidth, options.outHeight) / options.inSampleSize > 4096) options.inSampleSize *= 2
            return requireNotNull(BitmapFactory.decodeFileDescriptor(stream.fd, null, options))
        }
    } finally { temp.delete() }
}
