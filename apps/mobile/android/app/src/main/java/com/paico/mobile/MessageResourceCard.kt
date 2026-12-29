package com.paico.mobile

import androidx.compose.foundation.Canvas
import androidx.compose.ui.graphics.vector.PathParser
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.scale
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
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
    Download("M12 3V16 M7 11L12 16L17 11 M4 20H20"),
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
    val shell = Modifier.widthIn(max = 520.dp).fillMaxWidth()
    Column(shell.testTag("resource-${card.id}")) {
        if (card.kind == "transfer") {
            TransferContent(model, session, card, busy)
            return@Column
        }
        var menu by remember { mutableStateOf(false) }
        var preview by remember(card.rev) { mutableStateOf<ResourcePreview?>(null) }
        val errors = remember(card.rev) { mutableStateMapOf<ResourceItem, Pair<String, String>>() }
        fun inspect() {
            val item = active
            if (host != null) {
                model.canvasWindow = CanvasWindow(CanvasKey(model.draftAccountScope, session, card.id, item.version))
                return
            }
            model.resourceRequest(session, card) { client ->
                errors.remove(item)
                try { preview = withContext(Dispatchers.IO) { client.preview(card, item) } }
                catch (e: CancellationException) { throw e }
                catch (e: Exception) { errors[item] = resourceError(e); throw e }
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
                                active = item
                            }, selected = item == active)
                        }
                    }
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                ArtifactGlyph(ArtifactIcon.Document)
                Text(active.name, Modifier.weight(1f).testTag("resource-open-${card.id}")
                    .clickable(enabled = !busy, onClick = ::inspect).padding(horizontal = 8.dp, vertical = 14.dp),
                    style = MaterialTheme.typography.bodyMedium, color = linear.link,
                    textDecoration = androidx.compose.ui.text.style.TextDecoration.Underline,
                    maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                if (size > 1) Versions()
                ArtifactAction(ArtifactIcon.Download, model.t("下载", "Download"), "download-${active.id}", !busy) {
                    download(listOf(active))
                }
            }
            errors[active]?.let { Text(model.t(it.first, it.second), color = linear.danger) }
            preview?.let { value ->
                ResourceFullscreen(active.filename, model.t("关闭", "Close"), { preview = null }) {
                    val image = value.bitmap
                    if (image != null) ZoomableImage(image.asImageBitmap(), active.name, remember { ImageViewport() })
                    else FileDocument(model, FileText(value.text, false), html = active.isHTML)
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
