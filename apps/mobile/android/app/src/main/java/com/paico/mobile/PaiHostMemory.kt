package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.*
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.ensureActive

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
        if (lease == null) {
            Text(when {
                host?.online == false -> t("工作电脑离线，暂时无法查看记忆", "The computer is offline. Memory is unavailable.")
                snapshot == null -> t("正在确认设备状态…", "Checking device status…")
                else -> t("暂时无法查看记忆。", "Memory is unavailable.")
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
                Text(t("无法读取记忆。", "Couldn’t read the memory on this device."),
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
