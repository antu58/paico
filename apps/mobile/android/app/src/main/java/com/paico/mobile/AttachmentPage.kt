package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import kotlinx.coroutines.*
import java.io.OutputStream

@Composable
internal fun AttachmentDownload(model: AppModel, name: String, write: (OutputStream) -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var job by remember { mutableStateOf<Job?>(null) }
    if (job != null) {
        LinearTextButton({ job?.cancel() }) { Text(model.t("取消", "Cancel")) }
        return
    }
    DownloadMenu(model) {
        job = scope.launch {
            try {
                withContext(Dispatchers.IO) {
                    val task = currentCoroutineContext()
                    DownloadPublisher(context, model.storage).saveResource(safeFileName(name)) {
                        write(it)
                        task.ensureActive()
                    }
                }
                model.showOperationToast("已保存到下载目录", "Saved to Downloads")
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { model.showOperationToast("下载失败，请重试", "Download failed. Try again.", true) }
            finally { job = null }
        }
    }
}

@Composable
internal fun AttachmentPage(model: AppModel, session: String, file: Attachment, close: () -> Unit) {
    val ext = file.filename.substringAfterLast('.', "").lowercase()
    val html = ext in setOf("html", "htm")
    val type = file.mime_type.substringBefore(';')
    val video = type in setOf("video/mp4", "video/quicktime", "video/webm") || ext in setOf("mp4", "mov", "webm")
    fun ranges() = PreviewRanges(file.size_bytes) { model.attachmentRange(session, file, it) }
    ResourceFullscreen(file.filename, model.t("关闭", "Close"), close, actions = {
        AttachmentDownload(model, file.filename) { output ->
            ranges().use { stream ->
                val data = ByteArray(256 shl 10)
                var offset = 0L
                while (offset < stream.size) {
                    val count = stream.read(offset, data, 0, data.size)
                    output.write(data, 0, count)
                    offset += count
                }
            }
        }
    }) {
        var failed by remember { mutableStateOf(false) }
        when {
            failed -> Text(model.t("读取失败", "Could not read file"), Modifier.testTag("file-error"))
            video || type == "application/pdf" || ext == "pdf" -> {
                val stream = remember(file) { ranges() }
                DisposableEffect(stream) { onDispose { stream.close() } }
                if (video) FileVideo(model, stream) { failed = true } else FilePdf(model, stream) { failed = true }
            }
            type.startsWith("text/") || html || ext in setOf("md", "txt", "csv", "json", "log") -> {
                val text by produceState<FileText?>(null, file) {
                    try {
                        val end = minOf(file.size_bytes, 1L shl 20)
                        suspend fun read() = if (end == 0L) byteArrayOf() else model.attachmentRange(session, file, 0L until end)
                        val data = if (html && file.size_bytes == end) model.media.load(MediaRef(session, "a/" + file.id), true, ::read) else read()
                        value = withContext(Dispatchers.Default) { data.inputStream().readFileText(end < file.size_bytes) }
                    } catch (e: CancellationException) { throw e }
                    catch (_: Exception) { failed = true }
                }
                text?.let {
                    if ('\u0000' in it.text) Text(model.t("不支持此预览", "Preview unavailable"))
                    else FileDocument(model, it, ext == "md", html && !it.truncated)
                } ?: FileLoading()
            }
            else -> Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                Text(model.t("暂不支持预览，请下载查看", "Download to view this file"), Modifier.testTag("file-unsupported"))
            }
        }
    }
}
