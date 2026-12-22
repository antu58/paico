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

/** The caller invalidates the read on every change of session, ownership or memory, including reconnects. */
@Composable
internal fun PaiHostMemory(
    english: Boolean, accountScope: String, paiId: String, hostId: String, hostName: String, online: Boolean?,
    readGeneration: Long, back: () -> Unit, read: suspend () -> String
) = key(accountScope, paiId, hostId, readGeneration, online) {
    fun t(zh: String, en: String) = if (english) en else zh
    HostPage(t("长期记忆", "Long-term memory"), english, back) {
        PaiOrigin(english, hostName, online)
        if (online != true) {
            Text(if (online == false) t("所在电脑离线，暂无法查看本机记忆。", "The host is offline. Its memory is unavailable.")
                else t("正在确认设备状态…", "Checking device status…"), color = linear.secondary)
            return@HostPage
        }
        var attempt by remember { mutableIntStateOf(0) }
        var memory by remember { mutableStateOf<String?>(null) }
        var failed by remember { mutableStateOf(false) }
        LaunchedEffect(attempt) {
            try {
                val result = read()
                ensureActive()
                memory = result
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                ensureActive()
                failed = true
            }
        }
        val text = memory
        when {
            failed -> {
                Text(t("无法读取本机记忆。", "Couldn’t read the memory on this device."),
                    Modifier.semantics { liveRegion = LiveRegionMode.Polite }, color = linear.danger)
                LinearSecondaryButton({ failed = false; attempt++ }) { Text(t("重试", "Retry")) }
            }
            text == null -> LinearProgressBar()
            text.isBlank() -> Text(t("还没有长期记忆。", "No long-term memory yet."), color = linear.secondary)
            else -> ProfileCard(t("只读", "Read only")) {
                Text(text, Modifier.padding(16.dp), color = linear.ink)
            }
        }
    }
}
