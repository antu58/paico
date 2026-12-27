package com.paico.mobile

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import java.util.Locale

internal fun storageSize(bytes: Long): String {
    val units = listOf("B", "KiB", "MiB", "GiB", "TiB")
    var n = bytes.toDouble()
    var unit = 0
    while (n >= 1024 && unit < units.lastIndex) {
        n /= 1024
        unit++
    }
    return String.format(Locale.ROOT, "%.2f", n).trimEnd('0').trimEnd('.') + " " + units[unit]
}

@Composable
internal fun DeviceDisks(node: Node, english: Boolean, confirmed: Boolean) {
    val disks = if (confirmed) node.storageDisks(english) else emptyList()
    DeviceGroup {
        val title = if (english) "Storage" else "存储空间"
        if (disks.isEmpty()) StorageTitle(english, title) else Heading(title)
        disks.forEach { disk ->
            if (disk.valid) StorageUsage(english, disk.name, disk.total_bytes!!, disk.used_bytes!!)
            else StorageTitle(english, disk.name)
        }
        if (disks.any { it.valid }) StorageLegend(english)
    }
}

@Composable
internal fun StorageBreakdown(
    english: Boolean, totalBytes: Long?, usedBytes: Long?, paiBytes: Long?,
    online: Boolean, calculating: Boolean = false, header: @Composable () -> Unit = {}
) {
    val title = if (english) "Storage" else "存储空间"
    DeviceGroup {
        header()
        when {
            online && calculating -> StorageTitle(english, title, if (english) "Calculating…" else "计算中…")
            !online || totalBytes == null || totalBytes < 0 || usedBytes == null || usedBytes < 0 ->
                StorageTitle(english, title)
            else -> StorageUsage(english, title, totalBytes, usedBytes, split = true,
                pai = paiBytes?.takeIf { it in 0..usedBytes })
        }
    }
}

@Composable
private fun StorageTitle(english: Boolean, title: String, value: String = if (english) "Unavailable" else "暂不可用") {
    FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Text(title, Modifier.padding(end = 10.dp).align(Alignment.CenterVertically),
            style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold, color = linear.ink)
        Text(value, Modifier.align(Alignment.CenterVertically), style = MaterialTheme.typography.bodySmall,
            textAlign = TextAlign.End, color = linear.secondary)
    }
}

@Composable
private fun StorageUsage(english: Boolean, title: String, total: Long, used: Long, split: Boolean = false, pai: Long? = null) {
    val usedText = storageSize(used)
    val free = (total - used).coerceAtLeast(0)
    val freeText = storageSize(free)
    val summary = if (english) "Used $usedText / ${storageSize(total)}" else "已使用 $usedText / ${storageSize(total)}"
    StorageTitle(english, title, summary)
    val scale = maxOf(used, total).toDouble()
    val showBar = total > 0 && (!split || pai != null)
    val labelStyle = MaterialTheme.typography.bodySmall
    val measure = rememberTextMeasurer()
    val colors = linear
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        val fraction = if (showBar) (free / scale).toFloat() else 0f
        val labelWidth = measure.measure(freeText, labelStyle).size.width
        val fits = constraints.maxWidth * fraction >= labelWidth + with(LocalDensity.current) { 12.dp.toPx() }
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            if (showBar) {
                Box(Modifier.fillMaxWidth().heightIn(min = 21.dp).clip(LinearTokens.xs)
                    .testTag("storage-breakdown").background(colors.strongBorder).drawBehind {
                        val end = size.width * (used / scale).toFloat()
                        val first = size.width * ((pai ?: used) / scale).toFloat()
                        drawRect(LinearTokens.accent, size = Size(first, size.height))
                        if (end > first) drawRect(colors.secondary, Offset(first, 0f), Size(end - first, size.height))
                        fun separate(x: Float) = drawLine(colors.panel, Offset(x, 0f), Offset(x, size.height), 1f)
                        if (first > 1 && end - first > 1) separate(first)
                        if (end > 1 && size.width - end > 1) separate(end)
                    }, contentAlignment = Alignment.CenterEnd) {
                    if (fits) Text(freeText, Modifier.fillMaxWidth(fraction), textAlign = TextAlign.Center,
                        color = colors.ink, style = labelStyle)
                }
            }
            if (split) StorageLegend(english, true, pai, pai?.let { used - it }, freeText.takeUnless { fits })
            else if (!fits) Text(if (english) "$freeText free" else "剩余 $freeText", Modifier.align(Alignment.End),
                style = labelStyle, color = colors.secondary)
            if (used > total) Text(if (english) "Over by ${storageSize(used - total)}" else "已超出 ${storageSize(used - total)}",
                color = colors.warning, style = labelStyle)
        }
    }
}

@Composable
private fun StorageLegend(english: Boolean, split: Boolean = false, pai: Long? = null, other: Long? = null, free: String? = null) {
    @Composable fun item(color: Color, label: String, value: String? = null) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
            Box(Modifier.size(8.dp).background(color, CircleShape))
            Text(label, style = MaterialTheme.typography.bodySmall, color = linear.secondary)
            if (value != null) Text(value, style = MaterialTheme.typography.bodySmall, color = linear.ink)
        }
    }
    FlowRow(horizontalArrangement = Arrangement.spacedBy(14.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        if (split) {
            item(LinearTokens.accent, if (english) "Pais" else "派派占用", pai?.let(::storageSize) ?: "—")
            item(linear.secondary, if (english) "Other" else "其他", other?.let(::storageSize) ?: "—")
        } else item(LinearTokens.accent, if (english) "Used" else "已用")
        item(linear.strongBorder, if (english) "Free" else "剩余", free)
    }
}
