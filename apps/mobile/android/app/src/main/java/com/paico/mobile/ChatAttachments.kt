@file:OptIn(androidx.compose.material3.ExperimentalMaterial3Api::class)
package com.paico.mobile

import android.content.ClipData
import android.content.Intent
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.FileProvider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File

private const val attachmentAuthoritySuffix = ".attachments"

@Composable
internal fun AttachmentPicker(model: AppModel, enabled: Boolean) {
    val context = LocalContext.current
    var menu by remember { mutableStateOf(false) }
    var cameraPath by rememberSaveable { mutableStateOf("") }
    var cameraUri by rememberSaveable { mutableStateOf("") }
    fun picked(uris: List<Uri>, imageOnly: Boolean = false) {
        val target = model.attachmentPickerTarget
        model.attachmentPickerTarget = null
        if (uris.isNotEmpty() && target != null) model.addAttachments(uris, target, imageOnly)
    }
    val photos = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(maxItems = 5)) { uris ->
        picked(uris, imageOnly = true)
    }
    val files = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
        picked(uris)
    }
    val camera = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { success ->
        val file = cameraPath
        val uri = cameraUri
        cameraPath = ""; cameraUri = ""
        val target = model.attachmentPickerTarget
        model.attachmentPickerTarget = null
        if (success && uri.isNotBlank() && target != null) model.addAttachments(listOf(Uri.parse(uri)), target, imageOnly = true)
        else if (file.isNotBlank()) File(file).delete()
    }

    Box(contentAlignment = Alignment.Center) {
        Box(Modifier.size(33.dp).background(linear.composerControlBg,
            androidx.compose.foundation.shape.CircleShape))
        LinearIconAction(
            glyph = "+",
            description = model.t("添加附件", "Add attachments"),
            onClick = {
                model.ensureAttachmentSession {
                    menu = true
                }
            },
            enabled = enabled,
            modifier = Modifier.size(48.dp)
        )
        LinearDropdownMenu(expanded = menu, onDismissRequest = { menu = false }) {
            LinearDropdownItem(text = model.t("相册", "Photo library"), onClick = {
                menu = false
                photos.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
            })
            LinearDropdownItem(text = model.t("拍照", "Take photo"), onClick = {
                menu = false
                runCatching {
                    val folder = File(model.storage.attachments, "camera").apply { mkdirs() }
                    val file = File.createTempFile("photo-", ".jpg", folder)
                    cameraPath = file.absolutePath
                    val uri = FileProvider.getUriForFile(context, context.packageName + attachmentAuthoritySuffix, file)
                    cameraUri = uri.toString()
                    camera.launch(uri)
                }.onFailure {
                    if (cameraPath.isNotBlank()) File(cameraPath).delete()
                    cameraPath = ""; cameraUri = ""
                    model.showOperationToast("无法打开相机", "Camera unavailable", error = true)
                }
            })
            LinearDropdownItem(text = model.t("文件", "Files"), onClick = {
                menu = false
                runCatching { files.launch(arrayOf("*/*")) }.onFailure {
                    model.showOperationToast("无法打开文件选择器", "File picker unavailable", error = true)
                }
            })
        }
    }
}

@Composable
internal fun FileGlyph(download: Boolean = false, image: Boolean = false, code: Boolean = false) {
    val tint = linear.secondary
    Canvas(Modifier.size(if (download) 17.dp else 20.dp)) {
        val unit = size.width / 20f
        val outline = Stroke(1.5f * unit, cap = StrokeCap.Round, join = StrokeJoin.Round)
        val icon = Path().apply {
            if (image) {
                addRoundRect(androidx.compose.ui.geometry.RoundRect(2 * unit, 3 * unit, 18 * unit, 17 * unit,
                    androidx.compose.ui.geometry.CornerRadius(2 * unit)))
                moveTo(2 * unit, 14 * unit)
                lineTo(7 * unit, 9 * unit)
                lineTo(11 * unit, 13 * unit)
                lineTo(14 * unit, 10 * unit)
                lineTo(18 * unit, 14 * unit)
            } else if (code) {
                moveTo(6 * unit, 6 * unit)
                lineTo(2 * unit, 10 * unit)
                lineTo(6 * unit, 14 * unit)
                moveTo(14 * unit, 6 * unit)
                lineTo(18 * unit, 10 * unit)
                lineTo(14 * unit, 14 * unit)
                moveTo(12 * unit, 3 * unit)
                lineTo(8 * unit, 17 * unit)
            } else if (download) {
                moveTo(10 * unit, 2 * unit)
                lineTo(10 * unit, 13 * unit)
                moveTo(5 * unit, 8 * unit)
                lineTo(10 * unit, 13 * unit)
                lineTo(15 * unit, 8 * unit)
                moveTo(3 * unit, 17 * unit)
                lineTo(17 * unit, 17 * unit)
            } else {
                moveTo(4 * unit, 2 * unit)
                lineTo(11 * unit, 2 * unit)
                lineTo(16 * unit, 7 * unit)
                lineTo(16 * unit, 18 * unit)
                lineTo(4 * unit, 18 * unit)
                close()
                moveTo(11 * unit, 2 * unit)
                lineTo(11 * unit, 7 * unit)
                lineTo(16 * unit, 7 * unit)
                moveTo(7 * unit, 11 * unit)
                lineTo(13 * unit, 11 * unit)
                moveTo(7 * unit, 14 * unit)
                lineTo(11 * unit, 14 * unit)
            }
        }
        if (image) drawCircle(tint, 1.4f * unit, androidx.compose.ui.geometry.Offset(13.5f * unit, 7 * unit))
        drawPath(icon, tint, style = outline)
    }
}

@Composable
internal fun DraftAttachmentStrip(model: AppModel, sessionId: String, drafts: List<AttachmentDraft>) {
    if (drafts.isEmpty()) return
    LazyRow(
        Modifier.fillMaxWidth().padding(horizontal = 4.dp, vertical = 2.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        items(drafts, key = { it.localId }) { draft ->
            val remove: @Composable (Modifier) -> Unit = { modifier ->
                LinearIconAction(
                    glyph = "×",
                    description = model.t("移除附件 ", "Remove attachment ") + draft.filename,
                    onClick = { model.cancelAttachment(draft.localId) },
                    enabled = model.canCancelAttachment(draft.localId),
                    modifier = modifier.size(32.dp)
                )
            }
            val image = draft.attachment?.takeIf { it.kind == "image" }
            if (draft.error == null && draft.attachment?.deleting != true &&
                (image != null || (draft.uploading && draft.sourceUri != null))) {
                Box(Modifier.size(64.dp).clip(LinearTokens.md).background(linear.raised)) {
                    if (image != null) AttachmentImage(model, sessionId, image, Modifier.fillMaxSize())
                    else draft.sourceUri?.let { LocalDraftImage(it, Modifier.fillMaxSize()) }
                    remove(Modifier.align(Alignment.TopEnd).background(linear.raised, androidx.compose.foundation.shape.CircleShape))
                }
                return@items
            }
            Surface(shape = LinearTokens.md, color = linear.raised, tonalElevation = 0.dp) {
                Row(
                    Modifier.widthIn(min = 147.dp, max = if (draft.deviceFile == null) 168.dp else 189.dp)
                        .padding(start = 6.dp, top = 5.dp, bottom = 5.dp, end = 2.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    if (draft.previewBytes != null) {
                        var open by remember(sessionId, draft.localId) { mutableStateOf(false) }
                        Column(Modifier.weight(1f).testTag("paste-preview").clickable { open = true }) {
                            Text(draft.filename, maxLines = 1, overflow = TextOverflow.MiddleEllipsis, style = MaterialTheme.typography.labelMedium)
                            Text(fileSizeLabel(draft.sizeBytes), style = MaterialTheme.typography.labelSmall, color = linear.secondary)
                        }
                        if (open) AlertDialog(onDismissRequest = { open = false },
                            title = { Text(draft.filename, maxLines = 1, overflow = TextOverflow.MiddleEllipsis) },
                            text = {
                                val text = remember(draft) { draft.previewBytes.decodeToString() }
                                LazyColumn { items((text.length + 4095) / 4096) { page ->
                                    fun edge(i: Int) = if (text.getOrNull(i)?.isLowSurrogate() == true) i - 1 else minOf(i, text.length)
                                    Text(text.substring(edge(page * 4096), edge((page + 1) * 4096)))
                                } }
                            },
                            confirmButton = { TextButton(onClick = { open = false }) { Text(model.t("关闭", "Close")) } })
                    } else if (draft.deviceFile != null) {
                        DeviceFileChip(model, draft.deviceFile, Modifier.weight(1f), embedded = true)
                    } else {
                        Box(Modifier.size(36.dp).clip(LinearTokens.sm).background(linear.raised), contentAlignment = Alignment.Center) {
                            if (draft.uploading) CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = LinearTokens.accent)
                            else FileGlyph()
                        }
                        Column(Modifier.weight(1f)) {
                            Text(draft.filename, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium, color = linear.ink)
                            Text(
                                when {
                                    draft.error != null -> draft.error
                                    draft.attachment?.deleting == true -> model.t("删除未完成，可重试", "Deletion incomplete; retry")
                                    draft.uploading -> model.t("上传中", "Uploading") + if (draft.sizeBytes > 0) " · " + fileSizeLabel(draft.sizeBytes) else ""
                                    else -> fileSizeLabel(draft.sizeBytes)
                                },
                                maxLines = 2, overflow = TextOverflow.Ellipsis,
                                style = MaterialTheme.typography.labelSmall,
                                color = if (draft.error != null) linear.danger else linear.secondary
                            )
                        }
                    }
                    remove(Modifier)
                }
            }
        }
    }
}

@Composable
internal fun ClearedFile(model: AppModel, name: String, image: Boolean = false) {
    Row(Modifier.widthIn(max = 260.dp).fillMaxWidth().clip(LinearTokens.md)
        .background(linear.surfaceHoverSoft).testTag("session-cleared-file").semantics(mergeDescendants = true) {}
        .padding(horizontal = 12.dp, vertical = 9.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        val ext = name.substringAfterLast('.', "").lowercase()
        Box(Modifier.size(32.dp).background(linear.secondary.copy(alpha = 0.10f), LinearTokens.sm),
            contentAlignment = Alignment.Center) {
            FileGlyph(image = image || ext in listOf("png", "jpg", "jpeg", "webp", "gif", "heic"),
                code = ext in listOf("py", "js", "ts", "sh", "html", "css", "sql"))
        }
        Column(Modifier.weight(1f)) {
            Text(name, style = MaterialTheme.typography.bodyMedium, color = linear.muted,
                maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            Text(model.t("文件已清理", "File cleared"), color = linear.secondary, style = MaterialTheme.typography.labelSmall)
        }
    }
}

@Composable
internal fun DeviceFileChip(model: AppModel, file: DeviceFileRef, modifier: Modifier = Modifier, embedded: Boolean = false) {
    if (file.cleared == true) return ClearedFile(model, file.name)
    val label = model.nodeDisplayName(file.node_id, file.device_name)
    val outline = if (embedded) modifier else modifier.clip(LinearTokens.md).background(linear.canvas)
        .then(Modifier.padding(7.dp))
    Row(outline.testTag("device-file-chip").semantics(mergeDescendants = true) {},
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(7.dp)) {
        FileGlyph()
        Column(Modifier.weight(1f, fill = false)) {
            Text(file.name, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelMedium, color = linear.ink)
            Text("$label · ${fileSizeLabel(file.size_bytes)}", maxLines = 1, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.labelSmall, color = linear.secondary)
            Text(file.path, maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.labelSmall, color = linear.secondary)
        }
    }
}

/** Decode bounded-size bitmap data; untrusted image dimensions cannot allocate a full-size thumbnail. */
private fun bitmapSample(width: Int, height: Int, maxPixels: Int): Int {
    var sample = 1
    while (maxOf(width, height) / sample > maxPixels && sample < (1 shl 28)) sample *= 2
    return sample
}

@Composable
private fun LocalDraftImage(uri: Uri, modifier: Modifier) {
    val context = LocalContext.current
    val bitmap by produceState<ImageBitmap?>(null, uri) {
        value = withContext(Dispatchers.IO) {
            runCatching {
                val resolver = context.contentResolver
                if (resolver.getType(uri)?.substringBefore(';') !in setOf("image/jpeg", "image/png", "image/webp", "image/gif", "image/heic", "image/heif"))
                    return@runCatching null
                val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
                if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return@runCatching null
                val options = BitmapFactory.Options().apply { inSampleSize = bitmapSample(bounds.outWidth, bounds.outHeight, 240) }
                resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, options)?.asImageBitmap() }
            }.getOrNull()
        }
    }
    Box(modifier, contentAlignment = Alignment.Center) {
        bitmap?.let { Image(it, null, Modifier.fillMaxSize(), contentScale = ContentScale.Crop) }
            ?: CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = LinearTokens.accent)
    }
}

private fun decodeAttachmentBitmap(bytes: ByteArray, maxPixels: Int): ImageBitmap? {
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds)
    if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return null
    val config = BitmapFactory.Options().apply { inSampleSize = bitmapSample(bounds.outWidth, bounds.outHeight, maxPixels) }
    return BitmapFactory.decodeByteArray(bytes, 0, bytes.size, config)?.asImageBitmap()
}

@Composable
private fun AttachmentImage(model: AppModel, sessionId: String, attachment: Attachment, modifier: Modifier, viewport: ImageViewport? = null) {
    val large = viewport != null
    var failed by remember(attachment.id, large) { mutableStateOf(false) }
    val bitmap by produceState<ImageBitmap?>(null, model.workspace.account?.user_id, sessionId, attachment.id, large) {
        value = null
        failed = false
        try {
            val bytes = model.attachmentBytes(sessionId, attachment)
            value = bytes?.let { withContext(Dispatchers.IO) { decodeAttachmentBitmap(it, if (large) 2560 else 480) } }
            failed = value == null
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { failed = true }
    }
    Box(modifier, contentAlignment = Alignment.Center) {
        val decoded = bitmap
        if (decoded != null && viewport != null) ZoomableImage(decoded, attachment.filename, viewport)
        else if (decoded != null) Image(decoded, attachment.filename, Modifier.fillMaxSize(), contentScale = ContentScale.Crop)
        else if (failed) Text(
            if (large) model.t("无法加载图片", "Unable to load image") else "▧",
            color = linear.secondary, style = MaterialTheme.typography.bodySmall
        )
        else CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = LinearTokens.accent)
    }
}

@Composable
internal fun ChatMarkdownImage(model: AppModel, source: String, alt: String) {
    val path = chatImagePath(source, model.gateway.canonical)
    val session = model.viewedConversation
    if (path == null || session.isEmpty()) {
        if (alt != "\uFFFC") Text(alt)
        return
    }
    val title = if (alt == "\uFFFC") path.substringAfterLast('/') else alt
    val file = if (path.endsWith("/content")) model.book.sessions.find { it.id == session }?.visibleMessages
        ?.asSequence()?.flatMap { it.attachments }?.firstOrNull {
            it.content_url == path && it.kind == "image" && !it.cleared && !it.deleting
        } ?: return Text(title) else null
    key(model.accountSession, session, path, file) {
        val bitmap by produceState<ImageBitmap?>(null) {
            try {
                val bytes = if (file == null) model.chatImageBytes(path) else model.attachmentBytes(session, file)
                if (bytes != null && isChatImage(bytes)) {
                    value = withContext(Dispatchers.IO) { decodeAttachmentBitmap(bytes, 2048) }
                }
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { /* Leave the alternative text visible. */ }
        }
        val image = bitmap
        if (image == null) Text(title) else {
            var selected by remember { mutableStateOf(false) }
            Image(image, title, Modifier.sizeIn(maxWidth = 320.dp, maxHeight = 144.dp)
                .aspectRatio(image.width.toFloat() / image.height).testTag("chat-markdown-image")
                .clickable { selected = true })
            if (selected) ResourceFullscreen(title, model.t("关闭图片", "Close image"), { selected = false }) {
                ZoomableImage(image, title, rememberImageViewport(path))
            }
        }
    }
}

@Composable
internal fun MessageAttachments(model: AppModel, sessionId: String, attachments: List<Attachment>) {
    if (attachments.isEmpty()) return

    val context = LocalContext.current
    Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        attachments.forEach { attachment ->
            if (attachment.cleared) ClearedFile(model, attachment.filename, attachment.kind == "image")
            else if (attachment.kind == "image" && attachment.mime_type in setOf("image/png", "image/jpeg", "image/webp", "image/gif")) {
                val owner = model.workspace.account?.user_id
                var selected by rememberSaveable(owner, sessionId, attachment.id) { mutableStateOf(false) }
                val viewport = rememberImageViewport(owner, sessionId, attachment.id)
                Surface(
                    shape = LinearTokens.md, color = linear.canvas, tonalElevation = 0.dp,
                    modifier = Modifier.size(96.dp)
                        .clickable { selected = true }
                        .semantics { contentDescription = model.t("预览图片 ", "Preview image ") + attachment.filename }
                ) {
                    AttachmentImage(model, sessionId, attachment, Modifier.fillMaxSize())
                }
                if (selected) ResourceFullscreen(attachment.filename, model.t("关闭图片", "Close image"), { selected = false }) {
                    AttachmentImage(model, sessionId, attachment, Modifier.fillMaxSize(), viewport)
                }
            } else {
                var selected by remember(sessionId, attachment.id) { mutableStateOf(false) }
                Row(Modifier.widthIn(max = 260.dp).clickable { selected = true }
                    .heightIn(min = 48.dp).padding(horizontal = 8.dp), verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    FileGlyph()
                    Text(attachment.filename, maxLines = 1, overflow = TextOverflow.MiddleEllipsis, color = linear.link,
                        textDecoration = androidx.compose.ui.text.style.TextDecoration.Underline)
                }
                if (selected) {
                    var file by remember { mutableStateOf<File?>(null) }
                    var failed by remember { mutableStateOf(false) }
                    LaunchedEffect(attachment) {
                        try { file = model.downloadAttachment(sessionId, attachment) ?: error("Missing attachment") }
                        catch (e: CancellationException) { throw e }
                        catch (_: Exception) { failed = true }
                    }
                    ResourceFullscreen(attachment.filename, model.t("关闭", "Close"), { selected = false }, actions = {
                        file?.let { local ->
                            LinearTextButton({
                                val uri = FileProvider.getUriForFile(context, context.packageName + attachmentAuthoritySuffix, local)
                                val intent = Intent(Intent.ACTION_SEND).apply {
                                    type = "application/octet-stream"
                                    putExtra(Intent.EXTRA_STREAM, uri)
                                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                                    clipData = ClipData.newRawUri(attachment.filename, uri)
                                }
                                context.startActivity(Intent.createChooser(intent, model.t("共享文件", "Share file")))
                            }) { Text(model.t("共享", "Share")) }
                        }
                    }) {
                        val local = file
                        when {
                            failed -> Text(model.t("读取失败", "Could not read file"))
                            local == null -> FileLoading()
                            attachment.filename.endsWith(".pdf", true) -> FilePdf(model, null, { failed = true }, local)
                            else -> {
                                val text by produceState<FileText?>(null, local) {
                                    try {
                                        value = withContext(Dispatchers.IO) {
                                            local.inputStream().use { it.readFileText(local.length() > (1 shl 20)) }
                                        }
                                    } catch (e: CancellationException) { throw e }
                                    catch (_: Exception) { failed = true }
                                }
                                text?.let {
                                    val ext = attachment.filename.substringAfterLast('.').lowercase()
                                    if ('\u0000' in it.text) Text(model.t("不支持此预览", "Preview unavailable"))
                                    else FileDocument(model, it, ext == "md", ext in setOf("html", "htm") && !it.truncated)
                                } ?: FileLoading()
                            }
                        }
                    }
                }
            }
        }
    }
}
