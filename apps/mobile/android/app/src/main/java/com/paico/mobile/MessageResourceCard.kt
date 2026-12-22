package com.paico.mobile

import androidx.compose.foundation.Image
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
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.*

@Composable
internal fun MessageResourceCard(model: AppModel, session: String, card: MessageResource, body: String?, message: Message? = null) {
    val context = LocalContext.current
    val request = model.resourceJobs[session to card.id]
    val busy = request != null
    val tap = Modifier.heightIn(min = 48.dp)
    Column(Modifier.widthIn(max = 520.dp).fillMaxWidth().clip(LinearTokens.lg).background(linear.raised)
        .testTag("resource-${card.id}").padding(horizontal = 12.dp, vertical = 4.dp)) {
        if (card.kind == "transfer") {
            TransferContent(model, session, card, busy)
            return@Column
        }
        val artifact = card.kind == "artifact"
        var open by remember { mutableStateOf(artifact) }
        var menu by remember { mutableStateOf(false) }
        var active by remember(card.rev) { mutableStateOf(card.items.last()) }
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
        if (!artifact) {
            val item = card.items.first()
            val devices = card.items.map { it.device_name }.distinct()
            val offline = model.workspace.nodes.any { it.node_id == item.node_id && !it.online }
            Row(Modifier.fillMaxWidth().clickable(role = Role.Button) { open = !open }.then(tap)
                .testTag("resource-files-${card.id}"), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(if (size == 1) item.name else model.t("$size 个文件", "$size files"),
                        style = MaterialTheme.typography.titleSmall, color = linear.ink,
                        maxLines = if (open && size == 1) Int.MAX_VALUE else 1, overflow = TextOverflow.MiddleEllipsis)
                    val source = if (size == 1) "${item.device_name} · ${cloudStorageBytes(item.size_bytes)}"
                        else devices.singleOrNull() ?: model.t("${devices.size} 台设备", "${devices.size} devices")
                    Text(if (offline) model.t("离线", "Offline") + " · " + source else source,
                        style = MaterialTheme.typography.labelMedium, color = if (offline) linear.warning else linear.muted,
                        maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                Text(if (open) model.t("收起", "Collapse") else model.t("展开", "Expand"),
                    color = linear.secondary, style = MaterialTheme.typography.labelLarge)
            }
        } else {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(card.title.takeUnless { it.isBlank() || it.trim() == body?.trim() || it == active.name } ?: model.t("作品", "Artifact"), Modifier.weight(1f), color = linear.ink,
                    style = MaterialTheme.typography.titleSmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
                Box {
                    LinearTextButton({ menu = true }, tap.testTag("resource-versions"), !busy && size > 1) {
                        Text(if (size > 1) "v${active.version} ▾" else "v${active.version}")
                    }
                    LinearDropdownMenu(menu, { menu = false }) {
                        card.items.asReversed().forEach { item ->
                            LinearDropdownItem("v${item.version}", {
                                menu = false
                                if (active != item) { active = item; inspect(item) }
                            }, selected = item == active)
                        }
                    }
                }
            }
        }
        if (open) {
            if (!artifact && size > 1) LinearTextButton({ download(card.items) }, tap, !busy) {
                Text(model.t("全部下载", "Download all"))
            }
            for (item in if (artifact) listOf(active) else card.items) {
                if (artifact || size > 1) {
                    Text(item.name, Modifier.padding(top = 4.dp), style = MaterialTheme.typography.bodyMedium, color = linear.ink)
                    val info = listOf(item.device_name, cloudStorageBytes(item.size_bytes)).filter { it.isNotBlank() }
                    Text(info.joinToString(" · "), style = MaterialTheme.typography.labelMedium, color = linear.muted)
                }
                val error = errors[item] ?: item.error_code.takeIf { it.isNotBlank() }?.let(::resourceError)
                error?.let { Text(model.t(it.first, it.second), color = linear.danger, style = MaterialTheme.typography.labelMedium) }
                val host = model.canvasFor(session)
                var original by remember(host, item) { mutableStateOf(false) }
                val surface = if (host != null && item == card.items.last() && item.canvas != null &&
                    message?.canvasEligible == true && !original && preview == null) {
                    remember(host, message, item) { host.attach(message, item) }
                } else null
                FlowRow {
                    if (surface != null) LinearTextButton({ original = true }, tap) {
                        Text(model.t("原件", "Original"))
                    }
                    if (original && preview == null) LinearTextButton({ original = false }, tap) {
                        Text(model.t("返回预览", "Back to preview"))
                    }
                    if (surface == null) LinearTextButton({ inspect(item) }, tap.testTag("preview-${item.id}"), !busy) {
                        Text(if (preview == item) model.t("关闭预览", "Close preview") else model.t("预览", "Preview"))
                    }
                    LinearTextButton({ download(listOf(item)) }, tap.testTag("download-${item.id}"), !busy) {
                        Text(model.t("下载", "Download"))
                    }
                }
                if (surface != null) CanvasPanel(model, surface, item)
                if (preview == item) key(item) {
                    var full by remember { mutableStateOf(false) }
                    val viewport = remember { ImageViewport() }
                    val image = content.bitmap?.asImageBitmap()
                    val source = content.text.ifEmpty { model.t("空文件", "Empty file") }
                    val blocks = remember(source) { resourceTextBlocks(source) }
                    val compact = rememberLazyListState()
                    val expanded = rememberLazyListState()
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(if (image == null) model.t("纯文本预览", "Plain text preview") else model.t("图片", "Image"),
                            Modifier.weight(1f), color = linear.muted, style = MaterialTheme.typography.labelMedium)
                        LinearTextButton({ full = true }, tap.testTag("resource-expand")) {
                            Text(model.t("全屏", "Full screen"))
                        }
                    }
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
                    if (full) ResourceFullscreen(item.filename, model.t("退出全屏", "Exit full screen"), { full = false }) {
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
            val amount = if (item.status == "running") "${cloudStorageBytes(item.bytes_done)} / " else ""
            Text("${item.device_name} · $amount${cloudStorageBytes(item.size_bytes)} · $detail",
                color = when {
                    item.error_code == "SOURCE_RETAINED" -> linear.warning
                    item.status == "failed" -> linear.danger
                    else -> linear.muted
                }, style = MaterialTheme.typography.labelMedium)
            if (item.status == "running" && item.size_bytes > 0) LinearProgressIndicator(
                progress = { item.bytes_done.toFloat() / item.size_bytes }, modifier = Modifier.fillMaxWidth(),
                color = linear.running, trackColor = linear.border)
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
