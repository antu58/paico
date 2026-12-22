package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive

@Composable
internal fun PaiOrigin(english: Boolean, hostName: String, online: Boolean?, modifier: Modifier = Modifier) {
    val status = when (online) {
        true -> if (english) "Online" else "在线"
        false -> if (english) "Offline" else "离线"
        null -> if (english) "Checking…" else "确认中…"
    }
    Row(modifier.semantics(mergeDescendants = true) {}, verticalAlignment = Alignment.CenterVertically) {
        Text(if (english) "From $hostName" else "来自 $hostName", Modifier.weight(1f, fill = false),
            color = linear.secondary, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        LinearStatus(status, if (online == true) linear.success else linear.secondary, dot = true)
    }
}

@Composable
internal fun PaiHostMemory(
    english: Boolean, sync: HostSync, paiId: String, endpoint: Endpoint, back: () -> Unit, entryId: String? = null
) {
    fun t(zh: String, en: String) = if (english) en else zh
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    var resumed by remember(lifecycle) { mutableStateOf(lifecycle.currentState == Lifecycle.State.RESUMED) }
    DisposableEffect(lifecycle, sync) {
        val observer = LifecycleEventObserver { _, event ->
            resumed = lifecycle.currentState == Lifecycle.State.RESUMED
            if (event == Lifecycle.Event.ON_PAUSE) sync.foreground(false)
        }
        lifecycle.addObserver(observer)
        onDispose { lifecycle.removeObserver(observer) }
    }
    val snapshot = sync.current
    val pai = snapshot?.bots?.get(paiId)
    val host = pai?.let { snapshot.nodes[it.hostId] }
    val lease = if (resumed) sync.memoryLease(paiId, entryId) else null
    HostPage(t("长期记忆", "Long-term memory"), english, back) {
        if (host != null) PaiOrigin(english, host.displayName, host.online)
        if (lease == null) {
            Text(when {
                host?.online == false -> t("宿主机离线，暂不可查看", "The host is offline. Its memory is unavailable.")
                snapshot == null -> t("正在确认设备状态…", "Checking device status…")
                else -> t("暂无法查看本机记忆。", "Memory is unavailable.")
            }, color = linear.secondary)
        } else key(sync, lease, endpoint) {
            MemoryContent(english, sync, lease, endpoint)
        }
    }
}

@Composable
private fun MemoryContent(english: Boolean, sync: HostSync, lease: MemoryLease, endpoint: Endpoint) {
    fun t(zh: String, en: String) = if (english) en else zh
    var attempt by remember { mutableIntStateOf(0) }
    key(attempt) {
        var memory by remember { mutableStateOf<String?>(null) }
        var failed by remember { mutableStateOf(false) }
        fun current() = sync.memoryLease(lease.paiId, lease.entryId) == lease
        LaunchedEffect(Unit) {
            if (!current()) return@LaunchedEffect
            try {
                val result = endpoint.request(lease.path).asJsonObject
                ensureActive()
                if (current()) memory = lease.content(result)
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                ensureActive()
                if (current()) failed = true
            }
        }
        val text = memory
        when {
            failed -> {
                Text(t("无法读取本机记忆。", "Couldn’t read the memory on this device."),
                    Modifier.semantics { liveRegion = LiveRegionMode.Polite }, color = linear.danger)
                LinearSecondaryButton({ attempt++ }) { Text(t("重试", "Retry")) }
            }
            text == null -> LinearProgressBar()
            text.isBlank() -> Text(t("还没有长期记忆。", "No long-term memory yet."), color = linear.secondary)
            else -> ProfileCard(t("只读", "Read only")) {
                Text(text, Modifier.padding(16.dp), color = linear.ink)
            }
        }
    }
}
