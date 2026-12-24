package com.paico.mobile

import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.referentialEqualityPolicy
import androidx.compose.runtime.setValue
import com.google.gson.JsonObject

internal data class HostAccount(val service: String, val userId: String, val authEpoch: Long)

internal class HostRequest(val account: HostAccount, val generation: Long, val cursor: String?, val force: Boolean, val change: Long) {
    val path get() = if (cursor == null) "/api/v1/workspace?message_limit=30"
        else "/api/v1/workspace/delta?since=${enc(cursor)}" +
            (if (force) "&domains=onboarding,nodes,bots" else "") + "&message_limit=30"
}

internal enum class HostResult { Applied, Stale, Resync, Failed }

/** One main-thread instance per authenticated login. Never restore a workspace cursor from disk. */
internal class HostSync(val account: HostAccount, private val now: () -> Long = { System.nanoTime() / 1_000_000 }) {
    companion object { const val ACQUISITION_MS = 30_000L }
    // A re-confirmed page is a new write lease even when every field is identical.
    var baseline by mutableStateOf<HostSnapshot?>(null, referentialEqualityPolicy())
        private set
    private var request: HostRequest? = null
    private var generation by mutableLongStateOf(0L)
    private var forceFull = true
    var retired = false
        private set
    private var connected = false
    private var foreground = false
    private var connection = 0L
    private var invalidations by mutableStateOf(emptyMap<String, Long>())
    private var confirmed by mutableStateOf(false)
    private var change = 0L
    private var pending by mutableStateOf(emptyMap<String, Long>())
    private var leases by mutableStateOf(emptyMap<String, Long>())
    // Keep the last confirmed device display, never its command or memory lease.
    private var presented by mutableStateOf(false)
    val deviceDisplay by derivedStateOf { baseline?.takeIf { presented } }
    val current by derivedStateOf {
        val page = baseline?.takeIf { confirmed } ?: return@derivedStateOf null
        if (pending.isEmpty()) page else page.copy(
            nodes = page.nodes.filterKeys { "n:$it" !in pending },
            bots = page.bots.filterValues { "b:${it.id}" !in pending && "n:${it.hostId}" !in pending })
    }

    // Presentation only. An unconfirmed refresh cannot change colour or grant access.
    private var offlineHosts by mutableStateOf(emptyMap<String, String>())
    fun isOffline(member: Bot) = offlineHosts[member.id] == member.host_node_id

    // A live slot can disappear on SSE invalidation before the extension finishes.
    // Bind to this login and navigation instead of the composition lifetime.
    var acquisitionId by mutableLongStateOf(0L)
        private set
    private var projection = 0L
    private data class Acquisition(val id: String, val before: Long, val expires: Long)
    private var acquisition by mutableStateOf<Acquisition?>(null)
    val awaitingAcquisition get() = acquisition != null

    fun cancelAcquisition() {
        acquisitionId++
        acquisition = null
    }

    fun showsEntry(slot: HostSlot) = slot in deviceDisplay?.onboarding?.extensions.orEmpty()

    fun canAcquire(slot: HostSlot) = (slot == HostSlot.Acquire || slot == HostSlot.NodeListBanner) &&
        current?.onboarding?.extensions?.contains(slot) == true

    fun acquisitionContext(slot: HostSlot, refresh: () -> Unit): HostAcquisitionContext? {
        if (!canAcquire(slot)) return null
        val operation = acquisitionId
        return HostAcquisitionContext(now) { id ->
            if (!retired && operation == acquisitionId && !awaitingAcquisition && validHostNodeId(id)) {
                acquisition = Acquisition(id, projection, now() + ACQUISITION_MS)
                if (request?.force != true) refresh()
            }
        }
    }

    sealed interface Arrival {
        data object Workspace : Arrival
        data class Detail(val id: String) : Arrival
    }

    fun takeAcquisition(workspace: Workspace): Arrival? {
        val intent = acquisition ?: return null
        val snapshot = current ?: return null
        if (intent.before == projection || workspace.cursor != snapshot.cursor) return null
        val node = snapshot.nodes[intent.id]
        val row = workspace.nodes.find { it.node_id == intent.id }
        val route = when {
            now() >= intent.expires || workspace.account?.user_id != account.userId -> null
            node == null -> return null
            !node.attached || !node.owned || node.protocol != 1L -> null
            row == null || row.device_type != node.deviceType -> return null
            row.owned != true || row.isTemporary -> null
            snapshot.bots.isNotEmpty() && workspace.bots.isNotEmpty() -> Arrival.Detail(intent.id)
            snapshot.bots.isEmpty() && workspace.bots.isEmpty() -> Arrival.Workspace
            else -> return null
        }
        cancelAcquisition()
        return route
    }

    private fun invalidate() {
        generation = ++change
        leases = emptyMap()
        confirmed = false
    }

    private fun clearProjection() {
        cancelAcquisition()
        presented = false
        baseline = null
        offlineHosts = emptyMap()
        forceFull = true
        invalidations = emptyMap()
        pending = emptyMap()
    }

    fun close() {
        retired = true
        request = null
        clearProjection()
        invalidate()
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
            "profile.updated" -> invalidate()
            "bot.created", "bot.updated", "bot.deleted", "node.registered", "node.updated", "node.agent.updated", "node.deleted" -> {
                val node = event.type.startsWith("node.")
                val id = if (event.type == "node.agent.updated") event.payload.str("node_id") else event.resourceId
                if (id.isBlank()) return resync()
                val version = ++change
                pending = pending + ((if (node) "n:$id" else "b:$id") to version)
                val page = baseline ?: return
                if (node && id in page.nodes) leases = leases + (id to version)
                val affected = page.bots.filterValues { if (node) it.hostId == id else it.id == id }.keys
                invalidations = invalidations + affected.associateWith { version }
                if (event.type.endsWith(".deleted")) {
                    request = null
                    baseline = page.copy(nodes = if (node) page.nodes - id else page.nodes, bots = page.bots - affected)
                    offlineHosts = offlineHosts - affected
                    if (node && acquisition?.id == id) cancelAcquisition()
                }
            }
            "canvas.updated", "session.updated", "message.created", "task.updated", "worker.updated", "question.updated",
            "notice.ready", "notice.closed", "notification.created", "notification.updated", "toast",
            "chat.stream.start", "chat.stream.delta", "chat.stream.snapshot", "chat.stream.end",
            "transfer.updated", "transfer.completed", "transfer.failed", "transfer.signal",
            "attachment.updated", "schedule.updated", "connector.updated", "skill.updated", "item.updated", "collaboration.updated", "token_usage.updated", "cloud_storage.updated",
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
        return HostRequest(account, generation, baseline?.cursor.takeUnless { forceFull }, force || current == null || pending.isNotEmpty(), change)
            .also { request = it }
    }

    fun discard(ticket: HostRequest) {
        if (request === ticket) request = null
    }

    /** A null reply is a transport failure. Resync requests one full read, never a retry loop. */
    fun finish(ticket: HostRequest, reply: JsonObject?, denied: Boolean = false): HostResult {
        if (ticket !== request) return HostResult.Stale
        request = null
        if (ticket.generation != generation || ticket.account != account ||
            ticket.cursor != baseline?.cursor.takeUnless { forceFull }) return HostResult.Stale
        val snapshot = reply?.let { runCatching { it.hostSnapshot(baseline, ticket.force, ticket.cursor != null, confirmed, pending.keys) }.getOrNull() }
        if (snapshot == null) {
            if (denied) clearProjection()
            invalidate()
            if (reply != null) forceFull = true
            return if (reply != null && ticket.cursor != null) HostResult.Resync else HostResult.Failed
        }
        forceFull = false
        invalidations = invalidations.filterKeys { it in snapshot.bots }
        if (reply.has("onboarding")) projection++
        val previous = baseline
        baseline = snapshot
        pending = pending.filterValues { it > ticket.change }
        leases = leases.filterKeys { it in snapshot.nodes }
        confirmed = foreground && connected
        if (confirmed) presented = true
        offlineHosts = if (confirmed) snapshot.bots.filterValues { !it.hostOnline }.mapValues { it.value.hostId }
            else offlineHosts.filterKeys { snapshot.bots[it]?.epoch == previous?.bots?.get(it)?.epoch }
        return HostResult.Applied
    }

    fun lease(id: String) = (leases[id] ?: generation).takeIf { current?.nodes?.containsKey(id) == true }

    fun secretLease(node: Node): Long? {
        val host = current?.nodes?.get(node.node_id) ?: return null
        return lease(host.id)?.takeIf { host.owned && host.online && host.deviceType == node.device_type &&
            node.owned == true && node.online && !node.isTemporary }
    }

    fun memoryLease(paiId: String, entryId: String?): MemoryLease? {
        val snapshot = current ?: return null
        val pai = snapshot.bots[paiId] ?: return null
        val host = snapshot.nodes[pai.hostId] ?: return null
        if (!host.owned || !pai.hostOnline || !host.capabilities.memoryRead ||
            pai.availability !in setOf(PaiAvailability.ready, PaiAvailability.agent_unavailable, PaiAvailability.model_unavailable) ||
            (entryId != null && !entryId.matches(hostRecordId) && !entryId.matches(Regex("m_[a-f0-9]{6,16}")))) return null
        return MemoryLease(account, paiId, host.id, pai.epoch, host.revision, connection,
            generation, invalidations[paiId] ?: 0L, entryId, pai.memorySummary)
    }
}
