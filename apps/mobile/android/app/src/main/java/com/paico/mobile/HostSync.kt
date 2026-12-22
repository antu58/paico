package com.paico.mobile

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.google.gson.JsonObject

internal data class HostAccount(val service: String, val userId: String, val authEpoch: Long)

internal class HostRequest(val account: HostAccount, val generation: Long, val cursor: String?, val force: Boolean) {
    val path get() = if (cursor == null) "/api/v1/workspace?message_limit=30"
        else "/api/v1/workspace/delta?since=${enc(cursor)}" +
            (if (force) "&domains=onboarding,nodes,bots" else "") + "&message_limit=30"
}

internal enum class HostResult { Applied, Stale, Resync, Failed }

/** One main-thread instance per authenticated login. Never restore a workspace cursor from disk. */
internal class HostSync(val account: HostAccount) {
    var baseline by mutableStateOf<HostSnapshot?>(null)
        private set
    private var request: HostRequest? = null
    private var generation by mutableLongStateOf(0L)
    private var forceFull = true
    private var retired = false
    private var connected = false
    private var foreground = false
    private var connection = 0L
    private var invalidations by mutableStateOf(emptyMap<String, Long>())
    var current by mutableStateOf<HostSnapshot?>(null)
        private set

    private fun invalidate() {
        generation++
        current = null
    }

    fun close() {
        retired = true
        invalidate()
        request = null
        baseline = null
        invalidations = emptyMap()
    }

    fun foreground(active: Boolean) {
        if (active != foreground) {
            foreground = active
            invalidate()
        }
    }

    fun connectionReady(ready: Boolean) {
        connected = ready
        connection++
        invalidate()
    }

    /** Called by the authenticated SSE subscription. Payloads can revoke, never grant. */
    fun event(event: WorkspaceEvent) {
        when (event.type) {
            "bot.memory.changed" -> {
                val id = event.resourceId
                if (current?.bots?.containsKey(id) == true)
                    invalidations = invalidations + (id to ((invalidations[id] ?: 0L) + 1L))
            }
            "bot.created", "bot.updated", "bot.deleted", "profile.updated", "node.registered",
            "node.updated", "node.deleted", "node.agent.updated" -> invalidate()
            "session.updated", "message.created", "task.updated", "worker.updated", "question.updated",
            "notice.ready", "notice.closed", "notification.created", "notification.updated", "toast",
            "chat.stream.start", "chat.stream.delta", "chat.stream.snapshot", "chat.stream.end",
            "transfer.updated", "transfer.completed", "transfer.failed", "transfer.signal",
            "attachment.updated", "schedule.updated", "connector.updated", "project.updated", "token_usage.updated", "cloud_storage.updated",
            MEMORY_SAVE_EVENT_TYPE -> Unit
            else -> {
                forceFull = true
                invalidate()
            }
        }
    }

    fun resync() {
        forceFull = true
        invalidate()
    }

    fun begin(workspace: Boolean = false, force: Boolean = false): HostRequest? {
        if (retired || (!workspace && (!connected || !foreground)) || request != null) return null
        return HostRequest(account, generation, baseline?.cursor.takeUnless { forceFull }, force || current == null)
            .also { request = it }
    }

    /** A null reply is a transport failure. Resync requests one full read, never a retry loop. */
    fun finish(ticket: HostRequest, reply: JsonObject?): HostResult {
        if (ticket !== request) return HostResult.Stale
        request = null
        if (ticket.generation != generation || ticket.account != account ||
            ticket.cursor != baseline?.cursor.takeUnless { forceFull }) return HostResult.Stale
        val snapshot = reply?.let { runCatching { it.hostSnapshot(baseline, ticket.force, ticket.cursor != null) }.getOrNull() }
        if (snapshot == null) {
            invalidate()
            if (reply != null) forceFull = true
            return if (reply != null && ticket.cursor != null) HostResult.Resync else HostResult.Failed
        }
        forceFull = false
        invalidations = invalidations.filterKeys { it in snapshot.bots }
        baseline = snapshot
        current = snapshot.takeIf { foreground && connected }
        return HostResult.Applied
    }

    fun memoryLease(paiId: String, entryId: String?): MemoryLease? {
        val snapshot = current ?: return null
        val pai = snapshot.bots[paiId] ?: return null
        val host = snapshot.nodes[pai.hostId] ?: return null
        if (!host.owned || !pai.hostOnline || !host.capabilities.memoryRead ||
            pai.availability !in setOf(PaiAvailability.ready, PaiAvailability.agent_unavailable, PaiAvailability.model_unavailable) ||
            (entryId != null && !entryId.matches(hostRecordId))) return null
        return MemoryLease(account, paiId, host.id, pai.epoch, host.revision, connection,
            generation, invalidations[paiId] ?: 0L, entryId)
    }
}
