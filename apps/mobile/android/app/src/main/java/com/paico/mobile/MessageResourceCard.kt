package com.paico.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.*

private enum class ArtifactIcon(val path: String) {
    Document("M6 2H14L19 7V22H5V2Z M14 2V7H19 M9 12H15 M9 16H15"),
    Eye("M2 12Q12 -2 22 12Q12 26 2 12Z M9 12A3 3 0 1 0 15 12A3 3 0 1 0 9 12"),
    Source("M7 7L2 12L7 17 M17 7L22 12L17 17 M14 4L10 20"),
    Download("M12 3V16 M7 11L12 16L17 11 M4 20H20"),
    Expand("M4 10V4H10 M4 4L10 10 M20 14V20H14 M20 20L14 14"),
    Close("M5 5L19 19 M19 5L5 19"),
    Chevron("M6 9L12 15L18 9")
}

@Composable
private fun ArtifactGlyph(icon: ArtifactIcon, enabled: Boolean = true) {
    val path = remember(icon) { PathParser().parsePathString(icon.path).toPath() }
    val tint = if (enabled) linear.secondary else linear.weak
    Canvas(Modifier.size(20.dp)) {
        scale(size.width / 24f, pivot = androidx.compose.ui.geometry.Offset.Zero) {
            drawPath(path, tint, style = Stroke(1.9f, cap = StrokeCap.Round, join = StrokeJoin.Round))
        }
    }
}

@Composable
private fun ArtifactAction(icon: ArtifactIcon, label: String, tag: String, enabled: Boolean, click: () -> Unit) {
    IconButton(click, Modifier.size(48.dp).testTag(tag).semantics { contentDescription = label }, enabled) {
        ArtifactGlyph(icon, enabled)
    }
}

@Composable
internal fun MessageResourceCard(model: AppModel, session: String, card: MessageResource, body: String?, message: Message? = null) {
    if (card.status == "cleared") return ClearedFile(model, card.items.last().name)
    val context = LocalContext.current
    val request = model.resourceJobs[session to card.id]
    val busy = request != null
    val tap = Modifier.heightIn(min = 48.dp)
    var active by remember(card.rev) { mutableStateOf(card.items.last()) }
    val candidate = message?.takeIf { it.canvasEligible && card.kind == "artifact" && active == card.items.last() && active.canvas != null }
    val host = if (candidate != null) model.canvasFor(session) else null
    val inline = host != null && canvasMode(active.canvas) == "standalone"
    val shell = if (inline) Modifier.fillMaxWidth() else Modifier.widthIn(max = 520.dp).fillMaxWidth()
        .clip(LinearTokens.lg).background(linear.raised).padding(horizontal = 12.dp, vertical = 4.dp)
    Column(shell.testTag("resource-${card.id}")) {
        if (card.kind == "transfer") {
            TransferContent(model, session, card, busy)
            return@Column
        }
        var menu by remember { mutableStateOf(false) }
        var preview by remember(card.rev) { mutableStateOf<ResourceItem?>(null) }
        var content by remember(card.rev) { mutableStateOf(ResourcePreview()) }
        val errors = remember(card.rev) { mutableStateMapOf<ResourceItem, Pair<String, String>>() }
        fun inspect(item: ResourceItem) {
            if (preview == item) {
                preview = null
                content = ResourcePreview()
                return
            }
            model.resourceRequest(session, card) { client ->
                errors.remove(item)
                preview = null
                try {
                    content = withContext(Dispatchers.IO) { client.preview(card, item) }
                    preview = item
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    errors[item] = resourceError(e)
                    throw e
                }
            }
        }
        fun download(items: List<ResourceItem>) {
            model.resourceRequest(session, card) { client ->
                val publisher = DownloadPublisher(context, model.storage)
                val job = currentCoroutineContext()
                for (item in items) {
                    job.ensureActive()
                    errors.remove(item)
                    try {
                        withContext(Dispatchers.IO) {
                            client.read(card, item) { input ->
                                job.ensureActive()
                                publisher.saveResource(item.filename) { output ->
                                    copyResource(input, output, item.size_bytes)
                                    job.ensureActive()
                                }
                            }
                        }
                    } catch (e: CancellationException) { throw e }
                    catch (e: SessionExpired) { throw e }
                    catch (e: Exception) { errors[item] = resourceError(e) }
                }
                val n = items.count { it in errors }
                if (n == 0) model.showOperationToast("已保存到下载目录", "Saved to Downloads")
                else model.showOperationToast("${items.size - n} 项已保存，$n 项失败", "${items.size - n} saved, $n failed", true)
            }
        }
        val size = card.items.size
        if (card.kind == "files") {
            key(model.filePreviewEpoch, model.draftAccountScope, model.workspace.account?.user_id, session, card, model.fileClient) {
                FileReferences(model, session, card, busy, errors, ::download)
            }
        } else {
            @Composable fun Versions() {
                Box {
                    Row(Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp).testTag("resource-versions")
                        .clickable(enabled = !busy && size > 1, role = androidx.compose.ui.semantics.Role.Button) { menu = true },
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.Center) {
                        Text("v${active.version}", color = linear.secondary, style = MaterialTheme.typography.bodyMedium)
                        if (size > 1) ArtifactGlyph(ArtifactIcon.Chevron)
                    }
                    LinearDropdownMenu(menu, { menu = false }) {
                        card.items.asReversed().forEach { item ->
                            LinearDropdownItem("v${item.version}", {
                                menu = false
                                if (active != item) {
                                    val showingSource = preview != null
                                    active = item
                                    preview = null
                                    content = ResourcePreview()
                                    if (item.mime_type != "text/html" || (showingSource && item.canvas == null)) inspect(item)
                                }
                            }, selected = item == active)
                        }
                    }
                }
            }
            if (!inline) Row(verticalAlignment = Alignment.CenterVertically) {
                ArtifactGlyph(ArtifactIcon.Document)
                Column(Modifier.weight(1f).padding(horizontal = 8.dp)) {
                    if (card.title.isNotBlank() && card.title.trim() != body?.trim() && card.title != active.name) {
                        Text(card.title, color = linear.ink, style = MaterialTheme.typography.titleSmall,
                            maxLines = 2, overflow = TextOverflow.Ellipsis)
                    }
                    Text(active.name, style = MaterialTheme.typography.bodyMedium, color = linear.ink,
                        maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                }
                Versions()
            }
            key(active) {
                val item = active
                val info = listOf(item.device_name, fileSizeLabel(item.size_bytes)).filter { it.isNotBlank() }
                val error = errors[item] ?: item.error_code.takeIf { it.isNotBlank() }?.let(::resourceError)
                error?.let { Text(model.t(it.first, it.second), color = linear.danger, style = MaterialTheme.typography.labelMedium) }
                var closed by remember(host, item) { mutableStateOf(false) }
                var full by remember { mutableStateOf(false) }
                val html = item.mime_type == "text/html"
                val surface = if (candidate != null && !closed && preview == null) host?.mountedSurface(candidate, item) else null
                val doc = surface?.doc
                Row(verticalAlignment = Alignment.CenterVertically) {
                    if (inline) {
                        Text(card.title.takeUnless { it.isBlank() || it == item.name } ?: model.t("预览", "Preview"),
                            Modifier.weight(1f), color = linear.ink, style = MaterialTheme.typography.titleSmall,
                            maxLines = 1, overflow = TextOverflow.Ellipsis)
                        if (size > 1) Versions()
                    } else Text(info.joinToString(" · "), Modifier.weight(1f), style = MaterialTheme.typography.labelMedium, color = linear.muted)
                    if (candidate != null && host != null && (closed || preview != null)) {
                        ArtifactAction(ArtifactIcon.Eye, model.t("返回预览", "Back to preview"), "canvas-return", !busy) {
                            if (preview != null) inspect(item)
                            closed = false
                        }
                    }
                    if (preview == null) {
                        ArtifactAction(if (html) ArtifactIcon.Source else ArtifactIcon.Eye,
                            if (html) model.t("查看源码", "View source") else model.t("预览", "Preview"),
                            "preview-${item.id}", !busy) { inspect(item) }
                    }
                    ArtifactAction(ArtifactIcon.Download, model.t("下载", "Download"), "download-${item.id}", !busy) {
                        download(listOf(item))
                    }
                    if (doc != null || preview == item) {
                        val viewport = rememberImageViewport(surface?.key, doc?.hash)
                        ArtifactAction(ArtifactIcon.Expand, model.t("全屏", "Full screen"),
                            if (doc != null) "canvas-expand" else "resource-expand", !busy) {
                            if (surface != null && doc != null) model.canvasWindow = CanvasWindow(surface.key, doc.hash, viewport)
                            else full = true
                        }
                        if (!inline) ArtifactAction(ArtifactIcon.Close, model.t("关闭预览", "Close preview"), "resource-close", !busy) {
                            if (preview == item) inspect(item)
                            closed = true
                        }
                    }
                }
                if (doc != null && surface != null) CanvasPanel(model, surface, item)
                else if (html && preview == null && !closed && !busy) {
                    if (surface?.loading == true) LinearProgressIndicator(Modifier.fillMaxWidth())
                    else if (surface != null) LinearTextButton(surface::reload) {
                        Text(model.t("安全预览失败，重试", "Safe preview failed. Retry"))
                    } else Text(model.t("安全预览不可用，可查看源码", "Safe preview unavailable. Source available."),
                        style = MaterialTheme.typography.labelMedium, color = linear.muted)
                }
                if (preview == item) key(item) {
                    val viewport = rememberImageViewport(session, card.id, item)
                    val image = content.bitmap?.asImageBitmap()
                    val source = content.text.ifEmpty { model.t("空文件", "Empty file") }
                    val blocks = remember(source) { resourceTextBlocks(source) }
                    val compact = rememberLazyListState()
                    val expanded = rememberLazyListState()
                    if (image == null) Text(if (html) model.t("只读源码", "Read-only source") else model.t("纯文本预览", "Plain text preview"),
                        color = linear.muted, style = MaterialTheme.typography.labelMedium)
                    @Composable fun Source(fullscreen: Boolean) {
                        LazyColumn((if (fullscreen) Modifier.fillMaxSize() else Modifier.fillMaxWidth().heightIn(max = 160.dp)
                            .background(linear.canvas, LinearTokens.md)).testTag(if (fullscreen) "resource-full-source" else "resource-source"),
                            state = if (fullscreen) expanded else compact, contentPadding = PaddingValues(8.dp)) {
                            items(blocks) { block -> Text(block, style = LinearTokens.mono, color = linear.ink) }
                        }
                    }
                    if (image == null) Source(false)
                    else Image(image, item.name, Modifier.fillMaxWidth().heightIn(min = 48.dp, max = 240.dp)
                        .testTag("resource-bitmap")
                        .clickable { full = true })
                    if (full) ResourceFullscreen(if (inline) card.title else item.filename, model.t("退出全屏", "Exit full screen"), { full = false }) {
                        if (image == null) Source(true) else ZoomableImage(image, item.name, viewport)
                    }
                }
            }
        }
        if (request != null) LinearTextButton({ request.cancel() }, tap) {
            Text(model.t("取消读取", "Cancel request"))
        }
    }
}

@Composable
private fun TransferContent(model: AppModel, session: String, card: MessageResource, busy: Boolean) {
    var ask by remember(card.rev) { mutableStateOf(false) }
    val move = card.operation == "move"
    val entries = if (card.status == "pending") card.items.filter { it.status == "pending" } else card.items
    val operation = if (move) model.t("移动", "Move") else model.t("复制", "Copy")
    val target = card.target_name + model.t(" · 接收目录", " · Receiving folder")
    fun status(value: String) = when (value) {
        "pending" -> model.t("待确认", "Pending")
        "running" -> model.t("传输中", "Transferring")
        "completed" -> model.t("已完成", "Completed")
        "partial" -> model.t("部分失败", "Partially failed")
        "failed" -> model.t("失败", "Failed")
        else -> model.t("已取消", "Canceled")
    }
    Column(Modifier.padding(vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(5.dp)) {
        Text("$operation · ${status(card.status)}", style = MaterialTheme.typography.titleSmall, color = linear.ink)
        Text("→ $target", color = linear.secondary, style = MaterialTheme.typography.bodyMedium)
        entries.forEach { item ->
            Text(item.name, color = linear.ink, style = MaterialTheme.typography.bodyMedium)
            val detail = item.error_code.takeIf { it.isNotBlank() }?.let { resourceError(it) }
                ?.let { model.t(it.first, it.second) } ?: status(item.status)
            val amount = if (item.status == "running") "${fileSizeLabel(item.bytes_done)} / " else ""
            Text("${item.device_name} · $amount${fileSizeLabel(item.size_bytes)} · $detail",
                color = when {
                    item.error_code == "SOURCE_RETAINED" -> linear.warning
                    item.status == "failed" -> linear.danger
                    else -> linear.muted
                }, style = MaterialTheme.typography.labelMedium)
            if (item.status == "running" && item.size_bytes > 0) LinearProgressIndicator(
                progress = { item.bytes_done.toFloat() / item.size_bytes }, modifier = Modifier.fillMaxWidth(),
                color = linear.runningInk, trackColor = linear.border)
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            for (action in card.actions) {
                val tap = Modifier.heightIn(min = 48.dp).testTag("resource-$action")
                when (action) {
                    "confirm" -> LinearPrimaryButton({ if (move) ask = true else model.transferAction(session, card, action) },
                        tap, !busy && entries.isNotEmpty()) { Text(if (move) model.t("移动…", "Move…") else model.t("确认复制", "Confirm copy")) }
                    "cancel" -> LinearTextButton({ model.transferAction(session, card, action) }, tap, !busy) { Text(model.t("取消", "Cancel")) }
                    "retry" -> LinearSecondaryButton({ model.transferAction(session, card, action) }, tap, !busy) { Text(model.t("重试", "Retry")) }
                }
            }
        }
    }
    if (ask) LinearDialog(
        onDismissRequest = { ask = false },
        title = { Text(model.t("确认移动？", "Confirm move?")) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                Text(model.t("移动到 $target。校验成功后删除对应源文件。", "Move to $target. Each source file will be deleted after verification."))
                entries.forEach { Text("${it.device_name} · ${it.name}") }
            }
        },
        confirmButton = {
            LinearDangerButton({ ask = false; model.transferAction(session, card, "confirm") },
                Modifier.heightIn(min = 48.dp).testTag("resource-move"), !busy) { Text(model.t("确认移动", "Confirm move")) }
        },
        dismissButton = { LinearTextButton({ ask = false }) { Text(model.t("返回", "Back")) } }
    )
}
