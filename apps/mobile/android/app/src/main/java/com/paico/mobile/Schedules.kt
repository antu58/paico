package com.paico.mobile

import com.google.gson.JsonObject
import java.time.Instant
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.util.Locale

data class ScheduleLimits(val max_active: Int = 20, val min_interval_hours: Int = 12) {
    companion object {
        fun from(row: JsonObject?) = ScheduleLimits(
            row?.str("max_active")?.toIntOrNull()?.takeIf { it > 0 } ?: 20,
            row?.str("min_interval_hours")?.toIntOrNull()?.takeIf { it > 0 } ?: 12)
    }
}

data class ScheduledTask(
    val id: String, val user_id: String = "", val creator_bot_id: String? = null,
    val creator_bot_name: String = "", val executor_bot_id: String = "", val executor_bot_name: String = "",
    val session_id: String? = null, val schedule_kind: String = "interval", val cron_expr: String = "",
    val interval_seconds: Long = 0, val timezone: String = ZoneId.systemDefault().id, val run_at: String? = null,
    val content: String = "", val enabled: Boolean = false, val status: String = "",
    val next_run_at: String? = null, val last_run_at: String? = null, val last_run_status: String = "",
    val last_error: String = "", val consecutive_failures: Int = 0, val running_at: String? = null,
    val created_at: String = "", val updated_at: String = "", val task_id: String? = null
) {
    val running get() = !running_at.isNullOrBlank()
    val active get() = enabled && status == "active"
    val completed get() = status == "completed"
    val canToggle get() = !completed
    val canRun get() = !running
    companion object {
        fun from(row: JsonObject) = ScheduledTask(
            row.str("id"), row.str("user_id"), row.str("creator_bot_id").ifBlank { null },
            row.str("creator_bot_name"), row.str("executor_bot_id"), row.str("executor_bot_name"),
            row.str("session_id").ifBlank { null }, row.str("schedule_kind"), row.str("cron_expr"),
            row.str("interval_seconds").toLongOrNull() ?: 0, row.str("timezone").ifBlank { ZoneId.systemDefault().id },
            row.str("run_at").ifBlank { null }, row.str("content"), row.str("enabled") == "true",
            row.str("status"), row.str("next_run_at").ifBlank { null }, row.str("last_run_at").ifBlank { null },
            row.str("last_run_status"), row.str("last_error"), row.str("consecutive_failures").toIntOrNull() ?: 0,
            row.str("running_at").ifBlank { null }, row.str("created_at"), row.str("updated_at"), row.str("task_id").ifBlank { null })
    }
}

data class ScheduleSnapshot(val schedules: List<ScheduledTask>, val limits: ScheduleLimits) {
    val activeCount get() = schedules.count { it.active }
    companion object {
        fun from(row: JsonObject, limitsKey: String = "limits") =
            ScheduleSnapshot(row.rows("schedules").map(ScheduledTask::from), ScheduleLimits.from(row.obj(limitsKey)))
    }
}

internal fun scheduleEmptyText(english: Boolean) = if (english)
    "No scheduled tasks yet. Ask a Pai in chat to create one."
else "暂无定时任务，可在对话中让派派为你创建"

internal enum class ScheduleStatus { Running, Active, Paused, Completed }
internal val ScheduledTask.displayStatus get() = when {
    running -> ScheduleStatus.Running
    completed -> ScheduleStatus.Completed
    enabled -> ScheduleStatus.Active
    else -> ScheduleStatus.Paused
}

/** Confirmation is tied to an existing task ID, never to a list position. */
internal fun confirmedScheduleDeletion(pendingId: String?, confirmed: Boolean, tasks: List<ScheduledTask>): String? =
    pendingId?.takeIf { confirmed && tasks.any { task -> task.id == it } }

internal fun scheduleTime(value: String?, timezone: String, english: Boolean, compact: Boolean = false): String? {
    if (value.isNullOrBlank()) return null
    val zone = runCatching { ZoneId.of(timezone) }.getOrDefault(ZoneOffset.UTC)
    return runCatching {
        val pattern = when {
            compact -> if (english) "MMM d HH:mm" else "M月d日 HH:mm"
            english -> "MMM d, yyyy, HH:mm"
            else -> "yyyy年M月d日 HH:mm"
        }
        DateTimeFormatter.ofPattern(pattern, if (english) Locale.ENGLISH else Locale.SIMPLIFIED_CHINESE)
            .withZone(zone).format(Instant.parse(value))
    }.getOrNull()
}

internal fun ScheduledTask.frequencyText(english: Boolean, compact: Boolean = false): String {
    fun t(zh: String, en: String) = if (english) en else zh
    return when (schedule_kind) {
        "interval" -> {
            if (interval_seconds <= 0) return t("定期执行", "Recurring")
            var remaining = interval_seconds
            val parts = listOf(86400L to ("天" to "day"), 3600L to ("小时" to "hour"),
                60L to ("分钟" to "minute"), 1L to ("秒" to "second")).mapNotNull { (seconds, unit) ->
                val count = remaining / seconds
                remaining %= seconds
                if (count == 0L) null else t("$count ${unit.first}", "$count ${unit.second}${if (count == 1L) "" else "s"}")
            }
            t("每 ${parts.joinToString(" ")}", "Every ${parts.joinToString(" ")}")
        }
        "once" -> scheduleTime(run_at, timezone, english, compact)?.let { t("单次 · $it", "Once · $it") }
            ?: t("单次执行", "Once")
        "cron" -> cronFrequency(cron_expr, english)
        else -> t("定时执行", "Scheduled")
    }
}

/** Parse the numeric lists/ranges/steps used in the server's five-field cron. */
private fun cronValues(raw: String, min: Int, max: Int): List<Int>? {
    val values = sortedSetOf<Int>()
    for (part in raw.split(",")) {
        val base = part.substringBefore('/')
        val stepped = '/' in part
        val step = if (stepped) part.substringAfter('/').toIntOrNull() ?: return null else 1
        if (step !in 1..(max - min + 1)) return null
        val start = if (base == "*") min else base.substringBefore('-').toIntOrNull() ?: return null
        val end = when {
            base == "*" -> max
            '-' in base -> base.substringAfter('-').toIntOrNull() ?: return null
            stepped -> max
            else -> start
        }
        if (start !in min..max || end !in start..max) return null
        values.addAll(start..end step step)
    }
    return values.toList()
}

private fun cronFrequency(expression: String, english: Boolean): String {
    fun t(zh: String, en: String) = if (english) en else zh
    val fallback = if (expression.isBlank()) t("定期执行", "Recurring") else t("自定义周期 · $expression", "Custom schedule · $expression")
    val fields = expression.trim().split(Regex("\\s+"))
    if (fields.size != 5) return fallback
    val (minutes, hours, day, month, weekday) = fields
    val mins = cronValues(minutes, 0, 59) ?: return fallback
    val hrs = cronValues(hours, 0, 23) ?: return fallback
    val days = cronValues(day, 1, 31) ?: return fallback
    val months = cronValues(month, 1, 12) ?: return fallback
    val weekdays = cronValues(weekday, 0, 7)?.map { it % 7 }?.distinct()?.sorted() ?: return fallback
    // Avoid huge, unreadable time lists for unusual expressions.
    if (mins.size * hrs.size > 8) return fallback
    val times = hrs.flatMap { h -> mins.map { m -> String.format(Locale.ROOT, "%02d:%02d", h, m) } }.joinToString(t("、", ", "))
    val zhWeek = listOf("周日", "周一", "周二", "周三", "周四", "周五", "周六")
    val enWeek = listOf("Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat")
    val week = weekdays.joinToString(t("、", ", ")) { if (english) enWeek[it] else zhWeek[it] }
    val dayLabel = days.joinToString(t("、", ", "))
    val monthNames = listOf("Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec")
    val monthLabel = if (month == "*") "" else months.joinToString(t("、", ", ")) { t("${it}月", monthNames[it - 1]) }
    val date = when {
        day == "*" && weekday == "*" -> t("每天", "Every day")
        day == "*" -> t("每$week", "Every $week")
        weekday == "*" -> t("每月 ${dayLabel}日", "Day $dayLabel of each month")
        // The server uses OR when both date fields are restricted. Wildcard
        // steps use AND; describe that distinction rather than guessing.
        else -> {
            val and = day.contains('*') || weekday.contains('*')
            t("每月 ${dayLabel}日${if (and) "且" else "或"}$week",
                "Day $dayLabel of each month ${if (and) "and" else "or"} $week")
        }
    }
    val restriction = if (monthLabel.isEmpty()) "" else t(" · $monthLabel", " · $monthLabel")
    return t("$date $times$restriction", "$date at $times$restriction")
}
