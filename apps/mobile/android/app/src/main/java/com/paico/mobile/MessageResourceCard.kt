package com.paico.mobile

import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.*

@Composable
internal fun MessageResourceCard(model: AppModel, session: String, card: MessageResource, open: (ChatResult) -> Unit) {
    if (card.status == "cleared") return ClearedFile(model, card.items.last().name)
    Column(Modifier.fillMaxWidth().testTag("resource-${card.id}")) {
        if (card.kind == "transfer") {
            TransferContent(model, session, card, session to card.id in model.resourceJobs)
            return@Column
        }
        val artifact = card.kind == "artifact"
        var active by remember(card) { mutableStateOf(card.items.last()) }
        val items = if (artifact) listOf(active) else card.items
        for (item in items) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (item.status == "cleared") Box(Modifier.weight(1f, fill = false)) {
                    ClearedFile(model, item.filename, item.mime_type.startsWith("image/"))
                } else Text(item.filename, Modifier.weight(1f, fill = false)
                    .testTag(if (artifact) "resource-open-${card.id}" else "preview-${item.id}")
                    .clickable { open(ChatResult(card, item)) }.padding(vertical = 12.dp),
                    color = linear.link, textDecoration = androidx.compose.ui.text.style.TextDecoration.Underline,
                    maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                if (artifact && card.items.size > 1) Box {
                    var menu by remember { mutableStateOf(false) }
                    LinearTextButton({ menu = true }, Modifier.testTag("resource-versions")) { Text("v${active.version}") }
                    LinearDropdownMenu(menu, { menu = false }) {
                        card.items.asReversed().forEach { version ->
                            LinearDropdownItem("v${version.version}", { menu = false; active = version },
                                enabled = version.status != "cleared", selected = version == active)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun ResourceDownload(model: AppModel, session: String, result: ChatResult) {
    val context = LocalContext.current
    val (card, item, reply) = result
    var failure by remember(result) { mutableStateOf<Pair<String, String>?>(null) }
    val request = model.resourceJobs[session to card.id]
    if (request != null) {
        LinearTextButton({ request.cancel() }) { Text(model.t("取消", "Cancel")) }
        return
    }
    val all = if (card.kind == "files") card.items.filter { it.status != "cleared" } else listOf(item)
    fun download(items: List<ResourceItem>) {
        failure = null
        model.resourceRequest(session, card, reply) { client ->
            val publisher = DownloadPublisher(context, model.storage)
            var failed = 0
            for (entry in items) {
                currentCoroutineContext().ensureActive()
                try {
                    withContext(Dispatchers.IO) {
                        val job = currentCoroutineContext()
                        client.read(card, entry) { input ->
                            job.ensureActive()
                            publisher.saveResource(entry.filename) { output ->
                                copyResource(input, output, entry.size_bytes)
                                job.ensureActive()
                            }
                        }
                    }
                } catch (e: CancellationException) { throw e }
                catch (e: SessionExpired) { throw e }
                catch (e: Exception) { failed++; failure = resourceError(e) }
            }
            if (failed == 0) model.showOperationToast("已保存到下载目录", "Saved to Downloads")
            else model.showOperationToast("${items.size - failed} 项已保存，$failed 项失败", "${items.size - failed} saved, $failed failed", true)
        }
    }
    failure?.let { Text(model.t(it.first, it.second), color = linear.danger, style = MaterialTheme.typography.labelSmall) }
    DownloadMenu(model, all.takeIf { it.size > 1 }?.let { { download(it) } }) { download(listOf(item)) }
}

@Composable
internal fun DownloadMenu(model: AppModel, downloadAll: (() -> Unit)? = null, download: () -> Unit) {
    var menu by remember { mutableStateOf(false) }
    Box {
        LinearIconAction("⋯", model.t("更多", "More"), Modifier.testTag("resource-download")) { menu = true }
        LinearDropdownMenu(menu, { menu = false }) {
            LinearDropdownItem(model.t("下载", "Download"), { menu = false; download() }, Modifier.testTag("download-file"))
            if (downloadAll != null) LinearDropdownItem(model.t("全部下载", "Download all"), { menu = false; downloadAll() })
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
