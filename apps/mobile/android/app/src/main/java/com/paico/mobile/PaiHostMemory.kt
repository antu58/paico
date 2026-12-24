package com.paico.mobile

import androidx.compose.foundation.layout.*
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.SideEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.google.gson.JsonObject
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

internal fun memorySummaryText(english: Boolean, summary: JsonObject?): String {
    val updated = summary?.get("updated_at")
    if (updated?.isJsonNull == true) return if (english) "None yet" else "暂无"
    val date = runCatching { Instant.parse(updated?.asString).atZone(ZoneId.systemDefault()) }.getOrNull()
        ?: return if (english) "Unavailable" else "暂不可用"
    return date.format(DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm"))
}

@Composable
internal fun MemorySummaryRow(english: Boolean, client: HostClient, pai: HostPai) {
    val lease = client.sync.memoryLease(pai.id, null)
    val last = remember(client, pai, client.sync.deviceDisplay?.nodes?.get(pai.hostId)?.capabilities) { mutableStateOf<JsonObject?>(null) }
    val summary = if (lease != null) client.extensions.memorySummary(lease) else last.value
    SideEffect { last.value = summary }
    val value = when {
        !pai.hostOnline -> if (english) "Device offline" else "设备离线"
        else -> memorySummaryText(english, summary)
    }
    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).testTag("host-memory")
        .padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(if (english) "Long-term memory" else "长期记忆")
        Text(value, Modifier.weight(1f), color = linear.secondary, textAlign = TextAlign.End)
    }
}
