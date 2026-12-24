package com.paico.mobile

import com.google.gson.JsonObject
import java.time.Duration
import java.time.Instant
import java.time.format.DateTimeParseException
import java.util.Locale
import kotlin.math.roundToLong

data class DeviceDisk(val id: String, val name: String, val used_bytes: Long?, val total_bytes: Long?, val free_bytes: Long?) {
    val valid get() = used_bytes != null && total_bytes != null && free_bytes != null &&
        total_bytes > 0 && used_bytes in 0..total_bytes && total_bytes - used_bytes == free_bytes
}

/** All snapshot fields are optional; unknown or malformed fields do not erase valid siblings. */
data class NodeMetrics(
    val cpu_percent: Double? = null, val gpu_percent: Double? = null, val gpu_name: String? = null,
    val gpu_memory_used_mb: Long? = null, val gpu_memory_total_mb: Long? = null,
    val disk_used_bytes: Long? = null, val disk_total_bytes: Long? = null,
    val memory_used_bytes: Long? = null, val memory_total_bytes: Long? = null,
    val scope: String? = null, val sampled_at: String? = null, val disks: List<DeviceDisk>? = null
) {
    companion object {
        internal fun from(row: JsonObject) = NodeMetrics(
            row.number("cpu_percent"), row.number("gpu_percent"), row.string("gpu_name"),
            row.integer("gpu_memory_used_mb"), row.integer("gpu_memory_total_mb"),
            row.integer("disk_used_bytes").takeUnless { row.has("disks") },
            row.integer("disk_total_bytes").takeUnless { row.has("disks") },
            row.integer("memory_used_bytes"), row.integer("memory_total_bytes"),
            row.string("scope"), row.string("sampled_at"),
            row.get("disks")?.takeIf { it.isJsonArray }?.asJsonArray?.mapNotNull { element ->
                val disk = element.takeIf { it.isJsonObject }?.asJsonObject ?: return@mapNotNull null
                val id = disk.string("id")?.takeIf { it.isNotBlank() } ?: return@mapNotNull null
                DeviceDisk(id, disk.string("name").orEmpty().trim(), disk.integer("used_bytes"),
                    disk.integer("total_bytes"), disk.integer("free_bytes"))
            }?.distinctBy { it.id })
    }
}

data class QuotaWindow(
    val name: String, val used_percent: Double, val resets_at: String? = null, val group: String = ""
) {
    /** Older snapshots stored the model category in the window name instead of its own field. */
    internal fun normalized(): QuotaWindow {
        val category = group.orEmpty().trim()
        if (category.isNotEmpty()) return copy(group = category)
        val parts = name.split(" · ", limit = 2).map(String::trim)
        return if (parts.size == 2 && parts.all(String::isNotEmpty)) {
            copy(name = parts[1], group = parts[0])
        } else copy(group = "")
    }

    companion object {
        internal fun from(row: JsonObject): QuotaWindow? {
            val name = row.string("name") ?: return null
            val used = row.number("used_percent") ?: return null
            val reset = row.string("resets_at")
            if (row.has("resets_at") && !row.get("resets_at").isJsonNull && reset == null) return null
            return QuotaWindow(name, used, reset, row.string("group").orEmpty()).normalized()
        }
    }
}

data class AgentQuota(val scope: String? = null, val label: String? = null,
                      val windows: List<QuotaWindow> = emptyList(), val summary: String? = null,
                      val updated_at: String? = null) {
    companion object {
        internal fun from(row: JsonObject) = AgentQuota(row.string("scope"), row.string("label"),
            row.get("windows")?.takeIf { it.isJsonArray }?.asJsonArray
                ?.mapNotNull { it.takeIf { v -> v.isJsonObject }?.asJsonObject?.let(QuotaWindow::from) }.orEmpty(),
            row.string("summary"), row.string("updated_at"))
    }
}

private fun JsonObject.string(key: String): String? = get(key)?.takeIf { it.isJsonPrimitive }
    ?.asJsonPrimitive?.takeIf { it.isString }?.asString
private fun JsonObject.number(key: String): Double? = get(key)?.takeIf { it.isJsonPrimitive }
    ?.asJsonPrimitive?.takeIf { it.isNumber }?.asString?.toDoubleOrNull()
private fun JsonObject.integer(key: String): Long? = get(key)?.takeIf { it.isJsonPrimitive }
    ?.asJsonPrimitive?.takeIf { it.isNumber }?.asString?.toLongOrNull()

private fun percent(value: Double?) = value != null && value.isFinite() && value in 0.0..100.0
private fun capacity(used: Long?, total: Long?) = used != null && total != null && total > 0 && used in 0..total
private const val GIB = 1024L * 1024 * 1024
private fun gb(value: Long): String = if (value < GIB) String.format(Locale.ROOT, "%.1f", value.toDouble() / GIB)
    else (value.toDouble() / GIB).roundToLong().toString()
private fun sharedLabel(english: Boolean) = if (english) "Shared" else "共享"

internal val Node.hasDeviceStorage get() = isPhysical && owned == true && device_type in setOf("desktop", "server")

internal fun Node.storageDisks(english: Boolean): List<DeviceDisk> {
    if (!hasDeviceStorage || !online) return emptyList()
    val m = metrics ?: return emptyList()
    val fallback = if (english) "Disk" else "硬盘"
    val rows = m.disks ?: run {
        val used = m.disk_used_bytes ?: return emptyList()
        val total = m.disk_total_bytes ?: return emptyList()
        return listOf(DeviceDisk("", fallback, used, total, if (used in 0..total) total - used else null))
    }
    val names = rows.map { it.name.ifBlank { fallback } }
    val counts = names.groupingBy { it }.eachCount()
    val sequence = mutableMapOf<String, Int>()
    return rows.mapIndexed { i, disk ->
        val name = names[i]
        disk.copy(name = if (counts[name] == 1) name else "$name (${sequence.merge(name, 1, Int::plus)})")
    }
}

internal data class MetricPart(val text: String, val high: Boolean = false)
internal data class HardwareLine(val scope: String?, val parts: List<MetricPart>)

internal fun hardwareLine(node: Node, english: Boolean): HardwareLine? {
    if (!node.online || node.isCloud || node.isTemporary || node.device_type !in setOf("desktop", "server")) return null
    val m = node.metrics ?: return null
    val parts = buildList {
        m.cpu_percent?.takeIf { percent(it) }?.let { add(MetricPart("CPU ${it.roundToLong()}%", it >= 85)) }
        if (capacity(m.memory_used_bytes, m.memory_total_bytes)) {
            val used = m.memory_used_bytes!!
            val total = m.memory_total_bytes!!
            add(MetricPart("${if (english) "RAM" else "内存"} ${gb(used)}/${gb(total)} GB", used.toDouble()/total >= 0.9))
        }
        m.gpu_percent?.takeIf { percent(it) }?.let { add(MetricPart("GPU ${it.roundToLong()}%", it >= 85)) }
    }
    if (parts.isEmpty()) return null
    return HardwareLine(if (m.scope == "shared") sharedLabel(english) else null, parts)
}

internal fun fileSizeLabel(value: Long): String = when {
    value >= GIB -> String.format(Locale.ROOT, "%.1f GiB", value.toDouble() / GIB)
    value >= 1024 * 1024 -> String.format(Locale.ROOT, "%.1f MiB", value.toDouble() / (1024 * 1024))
    value >= 1024 -> String.format(Locale.ROOT, "%.1f KiB", value.toDouble() / 1024)
    else -> "$value B"
}

private val windowName = Regex(
    "^(\\d+)[\\s-]*(分钟|小时|天|周|星期|minutes?|hours?|days?|weeks?|m|h|d|w)(?:\\s*(?:窗口|window))?$",
    RegexOption.IGNORE_CASE)
private data class WindowDuration(val count: String, val unit: String)
private fun windowDuration(name: String): WindowDuration? = windowName.matchEntire(name.trim())?.let { match ->
    val unit = when (match.groupValues[2].lowercase(Locale.ROOT)) {
        "分钟", "minute", "minutes", "m" -> "m"
        "小时", "hour", "hours", "h" -> "h"
        "天", "day", "days", "d" -> "d"
        else -> "w"
    }
    WindowDuration(match.groupValues[1], unit)
}

internal fun shortQuotaWindowName(name: String): String =
    windowDuration(name)?.let { it.count + it.unit } ?: name.trim()

private fun fullQuotaWindowName(name: String, english: Boolean): String = windowDuration(name)?.let {
    val unit = when (it.unit) {
        "m" -> if (english) "minute" else "分钟"
        "h" -> if (english) "hour" else "小时"
        "d" -> if (english) "day" else "天"
        else -> if (english) "week" else "周"
    }
    it.count + (if (english) "-" else "") + unit
} ?: name.trim()

private fun parseReset(value: String): Instant? = try { Instant.parse(value) } catch (_: DateTimeParseException) { null }

internal fun quotaResetText(now: Instant, reset: Instant, english: Boolean): String? {
    if (!reset.isAfter(now)) return null
    val duration = Duration.between(now, reset)
    val minutes = duration.toMinutes() + if (duration.seconds % 60 != 0L || duration.nano != 0) 1 else 0
    val parts = buildList {
        if (minutes >= 1440) add((minutes / 1440).toString() + if (english) "d" else "天")
        if (minutes % 1440 >= 60) add((minutes % 1440 / 60).toString() + if (english) "h" else "小时")
        if (minutes % 60 != 0L) add((minutes % 60).toString() + if (english) "m" else "分钟")
    }.take(2).joinToString(if (english) " " else "")
    return if (english) "Resets in $parts" else "${parts}后重置"
}

internal fun AgentQuota.sharedQuotaLabel(english: Boolean): String? =
    if (scope == "shared") (if (english) "Shared quota" else "共享额度") else null

internal data class RemainingQuotaWindow(
    val label: String, val remaining: Double, val resetText: String?, val description: String,
    val group: String = ""
) {
    val fraction get() = (remaining / 100).toFloat()
    val percent get() = "${remaining.roundToLong()}%"
    val low get() = remaining <= 15.0
}

/** Only actual, unexpired windows are displayed. Clamp finite out-of-range readings. */
internal fun remainingQuotaWindows(agent: NodeAgent, english: Boolean, now: Instant = Instant.now()): List<RemainingQuotaWindow> {
    if (!agent.enabled) return emptyList()
    return agent.quota?.remainingWindows(english, now).orEmpty()
}

internal fun AgentQuota.remainingWindows(english: Boolean, now: Instant): List<RemainingQuotaWindow> {
    return windows.mapNotNull { rawWindow ->
        val window = rawWindow.normalized()
        if (window.name.isBlank() || !window.used_percent.isFinite()) return@mapNotNull null
        val reset = window.resets_at?.takeIf { it.isNotBlank() }?.let {
            parseReset(it) ?: return@mapNotNull null
        }
        if (reset != null && !reset.isAfter(now)) return@mapNotNull null
        val remaining = (100.0 - window.used_percent).coerceIn(0.0, 100.0)
        val resetText = reset?.let { quotaResetText(now, it, english) }
        val name = fullQuotaWindowName(window.name, english)
        val description = if (english) "$name remaining: ${remaining.roundToLong()}%" else "${name}剩余 ${remaining.roundToLong()}%"
        RemainingQuotaWindow(shortQuotaWindowName(window.name), remaining, resetText,
            description + (resetText?.let { " · $it" } ?: ""), window.group)
    }
}

/** groupBy retains the first appearance of each group and the order of windows within it. */
internal fun List<RemainingQuotaWindow>.byGroup(): Map<String, List<RemainingQuotaWindow>> = groupBy { it.group }

/** Refresh the local relative time only; never poll the server. */
internal fun nextQuotaChange(agent: NodeAgent, now: Instant): Instant? {
    if (!agent.enabled) return null
    return agent.quota?.nextChange(now)
}

internal fun AgentQuota.nextChange(now: Instant): Instant? {
    return windows.asSequence()
        .filter { it.name.isNotBlank() && it.used_percent.isFinite() }
        .mapNotNull { it.resets_at?.let(::parseReset) }
        .filter { it.isAfter(now) }
        .map { reset ->
            val duration = Duration.between(now, reset)
            val remainder = duration.minusMinutes(duration.toMinutes())
            if (remainder.isZero) now.plusSeconds(60) else now.plus(remainder)
        }
        .minOrNull()
}
