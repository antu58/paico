package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.google.gson.JsonObject
import java.time.Instant

data class MemoryUpdate(val added: Int, val edited: Int, val removed: Int) {
    private val total get() = added.toLong() + edited + removed
    internal val allKinds get() = added > 0 && edited > 0 && removed > 0

    internal fun label(english: Boolean) = buildList {
        if (added > 0) add(if (english) "$added added" else "已添加 $added 项")
        if (edited > 0) add(if (english) "$edited edited" else "已更正 $edited 项")
        if (removed > 0) add(if (english) "$removed removed" else "已移除 $removed 项")
    }.joinToString(if (english) ", " else "、", if (english) "Memory updated · " else "记忆已更新 · ")

    internal fun summary(english: Boolean) = if (english) "Memory updated · $total ${if (total == 1L) "change" else "changes"}"
        else "记忆已更新 · 共变更 $total 项"

    companion object {
        internal fun from(row: JsonObject): MemoryUpdate? {
            fun count(key: String) = row[key]?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isNumber }
                ?.asString?.toIntOrNull()?.takeIf { it >= 0 }
            return MemoryUpdate(count("added") ?: return null, count("edited") ?: return null,
                count("removed") ?: return null).takeIf { it.total > 0 }
        }
    }
}

// Never retain free text or card fields from a memory event.
internal fun JsonObject.sessionMessages(key: String, session: String) = rows(key).mapNotNull { row ->
    if (row.str("role") != "system" || row["memory_update"]?.isJsonNull != false) return@mapNotNull Message.from(row)
    val id = row.str("id")
    val time = row.str("created_at")
    if (session.isBlank() || row.str("session_id") != session || id.isBlank() || row.str("status") != "sent" ||
        row.str("content", "invalid").isNotEmpty() || row["engine_switch"]?.isJsonNull == false ||
        runCatching { Instant.parse(time) }.isFailure) return@mapNotNull null
    val update = row.obj("memory_update")?.let(MemoryUpdate::from) ?: return@mapNotNull null
    Message("system", "", id, createdAt = time, memoryUpdate = update)
}

internal fun List<Message>.onlyMemoryInserted(previous: List<Message>, addedRows: Int) =
    addedRows > 0 && size == previous.size + addedRows &&
        count { it.memoryUpdate == null } == previous.count { it.memoryUpdate == null }

@Composable
internal fun MemoryUpdatePill(update: MemoryUpdate, english: Boolean) {
    val full = update.label(english)
    val style = MaterialTheme.typography.bodySmall.copy(fontSize = 12.sp, lineHeight = 18.sp)
    val measurer = rememberTextMeasurer()
    val inset = with(LocalDensity.current) { 11.dp.roundToPx() }
    BoxWithConstraints(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
        val compact = update.allKinds || measurer.measure(full, style).size.width + 2 * inset > constraints.maxWidth
        Text(if (compact) update.summary(english) else full,
            Modifier.background(if (linear.dark) linear.border else linear.surfaceHoverSoft, LinearTokens.pill)
                .padding(horizontal = 11.dp, vertical = 4.dp)
                .clearAndSetSemantics { contentDescription = full },
            color = if (linear.dark) Color(0xFFB4BAC4) else linear.secondary, style = style, textAlign = TextAlign.Center)
    }
}
