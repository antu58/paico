package com.skiff.mobile

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

internal enum class MemorySavePhase {
    Saving,
    Saved
}

internal data class MemorySaveHint(
    val sessionId: String,
    val botId: String = "",
    val phase: MemorySavePhase,
    val count: Int = 0,
    val summary: String = ""
) {
    fun label(english: Boolean): String = when (phase) {
        MemorySavePhase.Saving -> if (english) "Saving memory…" else "正在保存记忆…"
        MemorySavePhase.Saved -> if (english) "Memory saved" else "已保存记忆"
    }

    fun accessibilityLabel(english: Boolean): String {
        val base = label(english)
        val detail = summary.trim()
        return if (phase == MemorySavePhase.Saved && detail.isNotEmpty()) {
            if (english) "$base: $detail" else "$base：$detail"
        } else {
            base
        }
    }
}

internal sealed interface MemorySaveUpdate {
    val sessionId: String

    data class Show(val hint: MemorySaveHint) : MemorySaveUpdate {
        override val sessionId: String get() = hint.sessionId
    }

    data class Clear(override val sessionId: String) : MemorySaveUpdate
}

internal fun parseMemorySaveEvent(event: WorkspaceEvent): MemorySaveUpdate? {
    if (event.type != MEMORY_SAVE_EVENT_TYPE) return null
    if (event.resourceType.isNotBlank() && event.resourceType != "session") return null
    val payload = event.payload
    val payloadSession = payload.str("session_id").trim()
    val resourceSession = event.resourceId.trim()
    if (payloadSession.isNotBlank() && resourceSession.isNotBlank() && payloadSession != resourceSession) {
        return null
    }
    val sessionId = payloadSession.ifBlank { resourceSession }
    if (sessionId.isBlank()) return null

    val botId = payload.str("bot_id").trim()
    val status = payload.str("status").trim().lowercase()
    val changed = payload.get("changed")
        ?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isBoolean }
        ?.asBoolean == true
    val count = payload.get("count")
        ?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isNumber }
        ?.asInt?.coerceAtLeast(0) ?: 0
    val summary = payload.str("summary").trim()

    return when (status) {
        "saving" -> MemorySaveUpdate.Show(
            MemorySaveHint(
                sessionId = sessionId,
                botId = botId,
                phase = MemorySavePhase.Saving
            )
        )
        "saved" -> if (changed) {
            MemorySaveUpdate.Show(
                MemorySaveHint(
                    sessionId = sessionId,
                    botId = botId,
                    phase = MemorySavePhase.Saved,
                    count = count,
                    summary = summary
                )
            )
        } else {
            MemorySaveUpdate.Clear(sessionId)
        }
        "idle" -> MemorySaveUpdate.Clear(sessionId)
        else -> null
    }
}

internal fun memorySaveStatusEvent(
    sessionId: String,
    status: String,
    changed: Boolean = status == "saved",
    botId: String = "",
    count: Int = 0,
    summary: String = "",
    id: String = "0"
): WorkspaceEvent {
    val payload = json(
        "bot_id" to botId,
        "session_id" to sessionId,
        "status" to status,
        "changed" to changed
    ).apply {
        if (count > 0) addProperty("count", count)
        if (summary.isNotBlank()) addProperty("summary", summary)
    }
    return WorkspaceEvent(
        id = id,
        type = MEMORY_SAVE_EVENT_TYPE,
        resourceId = sessionId,
        payload = payload,
        resourceType = "session"
    )
}

internal const val MEMORY_SAVE_EVENT_TYPE = "memory.save.status"

/**
 * Purely in-memory transient tracker for `memory.save.status` SSE events.
 * Scoped per session, never persisted locally, and never routed to NotificationCenter.
 */
internal class MemorySaveStatusTracker(
    private val scope: CoroutineScope,
    private val savingFallbackMillis: Long = SAVING_FALLBACK_MILLIS,
    private val savedAutoClearMillis: Long = SAVED_AUTO_CLEAR_MILLIS,
    private val onStateChanged: (Map<String, MemorySaveHint>) -> Unit
) {
    private val lock = Any()
    private val hints = LinkedHashMap<String, MemorySaveHint>()
    private val timers = HashMap<String, Job>()
    private val generations = HashMap<String, Long>()
    private var nextGeneration = 0L

    val current: Map<String, MemorySaveHint>
        get() = synchronized(lock) { hints.toMap() }

    fun accept(event: WorkspaceEvent): Boolean {
        val update = parseMemorySaveEvent(event) ?: return false
        when (update) {
            is MemorySaveUpdate.Show -> show(update.hint)
            is MemorySaveUpdate.Clear -> clearSession(update.sessionId)
        }
        return true
    }

    fun show(hint: MemorySaveHint, autoClearMillis: Long? = null) {
        val sessionId = hint.sessionId.trim()
        if (sessionId.isBlank()) return
        val normalized = hint.copy(sessionId = sessionId)
        val timeoutMillis = autoClearMillis ?: when (normalized.phase) {
            MemorySavePhase.Saving -> savingFallbackMillis
            MemorySavePhase.Saved -> savedAutoClearMillis
        }
        val snapshot: Map<String, MemorySaveHint>
        val generation: Long
        synchronized(lock) {
            timers.remove(sessionId)?.cancel()
            generation = ++nextGeneration
            generations[sessionId] = generation
            hints[sessionId] = normalized
            snapshot = hints.toMap()
        }
        onStateChanged(snapshot)

        if (timeoutMillis > 0L) {
            val job = scope.launch {
                delay(timeoutMillis)
                val expiredSnapshot = synchronized(lock) {
                    if (generations[sessionId] != generation) return@synchronized null
                    timers.remove(sessionId)
                    generations.remove(sessionId)
                    if (hints.remove(sessionId) != null) hints.toMap() else null
                }
                if (expiredSnapshot != null) {
                    onStateChanged(expiredSnapshot)
                }
            }
            synchronized(lock) {
                if (generations[sessionId] == generation) {
                    timers[sessionId] = job
                } else {
                    job.cancel()
                }
            }
        }
    }

    fun clearSession(sessionId: String) {
        val id = sessionId.trim()
        if (id.isBlank()) return
        val snapshot = synchronized(lock) {
            timers.remove(id)?.cancel()
            generations.remove(id)
            if (hints.remove(id) != null) hints.toMap() else null
        }
        if (snapshot != null) {
            onStateChanged(snapshot)
        }
    }

    fun clearAll() {
        val snapshot = synchronized(lock) {
            timers.values.forEach { it.cancel() }
            timers.clear()
            generations.clear()
            if (hints.isNotEmpty()) {
                hints.clear()
                emptyMap<String, MemorySaveHint>()
            } else {
                null
            }
        }
        if (snapshot != null) {
            onStateChanged(snapshot)
        }
    }

    companion object {
        const val SAVING_FALLBACK_MILLIS = 90_000L
        const val SAVED_AUTO_CLEAR_MILLIS = 3_000L
    }
}
