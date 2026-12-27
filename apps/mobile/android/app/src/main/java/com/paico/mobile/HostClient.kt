package com.paico.mobile

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import java.io.IOException

internal enum class GuideStep { Pending, Device, Invite, Create, Closed, Exited }

internal class StaleHostRead : IOException()

/** One per login. Uses the repository's serialized read, never a second workspace stream. */
internal class HostClient(val sync: HostSync, val endpoint: Endpoint, val extensions: HostExtensions) {
    // Bound to this login. An adapter must persist only the requested field and verify the revision.
    var writeDefault: (suspend (HostNode, Boolean, ModelSelection) -> Unit)? = { host, worker, value ->
        require(sync.current?.nodes?.get(host.id) == host && host.owned && host.attached && host.online &&
            !failed && host.deviceType in setOf("desktop", "server") && value.engine != null &&
            (if (worker) host.capabilities.configureAgents else host.capabilities.configureChat) &&
            host.modelCatalog?.forUse(worker, host.deviceType)?.option(value)?.accepts(value) == true)
        val field = if (worker) "default_worker_model" else "default_chat_model"
        val saved = endpoint.request("/api/v1/nodes/${host.id}", "PATCH", json(field to value.wire())).asJsonObject
        val choice = saved.selection(field) ?: throw ApiFailure(409)
        if (saved.str("node_id") != host.id || choice.copy(
            thinking = choice.thinking.takeUnless { it == "off" && value.thinking == null },
            speed = choice.speed.takeUnless { it == "standard" && value.speed == null }) != value) throw ApiFailure(409)
    }
    suspend fun registerModel(host: HostNode, value: ModelSelection, name: String): ModelOption {
        fun current() = !failed && sync.current?.nodes?.get(host.id) === host
        require(current() && value.engine in host.registrationEngines && validProviderName(name))
        require(validProviderKey(value.provider) && validModelKey(value.model))
        val entries = host.modelCatalog.orEmpty()
        require(entries.customSource(value.source))
        val item = entries.option(value)
        require(item?.accepts(value) ?: (value.thinking == null && value.speed == null))
        val body = value.wire().apply { addProperty("provider_name", name.trim()) }
        val row = endpoint.request("/api/v1/nodes/${host.id}/models", "PUT", body).asJsonObject.modelOption()
        fun valid(level: String?, suggestion: String?, levels: List<String>, fallback: String) =
            (level == null || level in levels && (suggestion == null || level == suggestion)) &&
                (suggestion == null || suggestion in levels || levels.isEmpty() && suggestion == fallback)
        // An early node.updated retires the write lease, not this PUT receipt.
        check(!failed && sync.current != null && value.engine in sync.baseline?.nodes?.get(host.id)?.registrationEngines.orEmpty() &&
            row.custom_provider && row.source == value.source && row.model == value.model && row.provider_label == name.trim() &&
            valid(value.thinking, row.thinking, row.thinking_levels, "off") &&
            valid(value.speed, row.speed, row.speed_levels, "standard"))
        return row
    }

    var authorizeManagedModel: ((HostNode, HostPai) -> Boolean)? = null
    val selectedNode = mutableStateOf("")
    var guide by mutableStateOf(GuideStep.Pending)
        private set
    private var pendingDismissal = false
    private var saving = false

    // A missing delta field preserves an existing guide. Only the server may start one.
    fun updateGuide(canPresent: Boolean) {
        val snapshot = sync.baseline ?: return
        if (snapshot.showGuide == false) pendingDismissal = false
        if (guide == GuideStep.Closed || guide == GuideStep.Exited) return
        if (snapshot.showGuide == false || snapshot.bots.isNotEmpty() || !canPresent) {
            if (guide != GuideStep.Pending) sync.cancelAcquisition()
            guide = GuideStep.Closed
            return
        }
        if (guide == GuideStep.Pending && snapshot.showGuide == true) guide = GuideStep.Device
        if (guide == GuideStep.Device && sync.current?.creationDevices?.any { it.canCreate } == true)
            guide = GuideStep.Invite
    }

    fun startCreation() {
        when (guide) {
            GuideStep.Pending -> guide = GuideStep.Closed
            GuideStep.Invite -> guide = GuideStep.Create
            else -> Unit
        }
    }

    fun closeGuide(created: String? = null) {
        if (guide == GuideStep.Pending || guide == GuideStep.Exited) return
        // A server close can precede our create response. Only a user exit abandons that response.
        if (created != null) waitingFor = created
        if (guide == GuideStep.Closed) return
        guide = if (created == null) GuideStep.Exited else GuideStep.Closed
        sync.cancelAcquisition()
        pendingDismissal = true
    }

    suspend fun saveDismissal() {
        if (!pendingDismissal || saving || sync.retired) return
        saving = true
        try {
            val result = endpoint.request("/api/v1/workspace/onboarding", "PATCH", json("dismissed" to true))
            check(result.asJsonObject.showGuide == false)
            pendingDismissal = false
        } finally {
            saving = false
        }
    }

    private var hasSnapshot = false
    var waitingFor by mutableStateOf<String?>(null)
    var retryingSetup by mutableStateOf<String?>(null)
    fun preparing(id: String) = sync.baseline?.bots?.get(id)?.setupStatus?.let { it != "ready" } == true
    fun failedSetup(id: String) = sync.deviceDisplay?.bots?.get(id)?.takeIf {
        it.setupStatus == "failed" && retryingSetup != id
    }
    var failed by mutableStateOf(false)
        private set
    var refreshing by mutableStateOf(false)
        private set
    suspend fun load(identity: Account, old: Workspace?, nodes: Boolean, profile: Boolean,
                     forcedDomains: Set<String>, sessions: Set<String>, register: suspend () -> Unit, canCommit: () -> Boolean = { true }): Workspace {
        require(identity.user_id == sync.account.userId)
        if (sync.baseline?.cursor != old?.cursor) sync.resync()
        refreshing = true
        try {
            register()
            while (true) {
                val ticket = sync.begin(workspace = true, force = nodes) ?: throw IOException()
                val delta = ticket.cursor != null
                val domains = buildSet {
                    if (ticket.force) addAll(listOf("onboarding", "nodes", "bots"))
                    if (profile) add("profile")
                    addAll(forcedDomains)
                }
                val path = if (!delta) ticket.path else buildString {
                    append("/api/v1/workspace/delta?since=").append(enc(ticket.cursor!!)).append("&message_limit=30")
                    if (domains.isNotEmpty()) append("&domains=").append(domains.joinToString(","))
                    if (sessions.isNotEmpty()) append("&session_ids=").append(sessions.sorted().joinToString(",") { enc(it) })
                }
                val reply = try {
                    endpoint.request(path).asJsonObject
                } catch (e: Exception) {
                    sync.finish(ticket, null, denied = e is ApiFailure && (e.status == 401 || e.status == 403))
                    if (delta && e is ApiFailure && e.status == 404) {
                        sync.resync()
                        continue
                    }
                    throw e
                }
                if (!canCommit()) {
                    sync.discard(ticket)
                    throw StaleHostRead()
                }
                val base = if (delta) requireNotNull(old).copy(account = identity)
                    else Workspace(account = identity, sessions = old?.sessions.orEmpty(), tasks = old?.tasks.orEmpty())
                val decoded = runCatching { mergeWorkspace(base, reply, full = !delta) }
                when (sync.finish(ticket, reply.takeIf { decoded.isSuccess })) {
                    HostResult.Resync -> continue
                    HostResult.Stale -> throw StaleHostRead()
                    HostResult.Failed -> {
                        // Legacy history is readable, but never a source of onboarding or capabilities.
                        failed = true
                        if (hasSnapshot && old != null) return old.copy(canvasEnabled = false)
                        hasSnapshot = decoded.isSuccess
                        val empty = Workspace(account = identity)
                        val history = decoded.getOrDefault(empty)
                        return history.copy(canvasEnabled = false, cursor = null, nodes = emptyList())
                    }
                    HostResult.Applied -> Unit
                }
                hasSnapshot = true
                val snapshot = requireNotNull(sync.baseline)
                val merged = decoded.getOrThrow()
                failed = false
                return merged.copy(
                    sessions = merged.sessions.filter { it.botId in snapshot.bots },
                    nodes = merged.nodes.map { node ->
                        val host = snapshot.nodes.getValue(node.node_id)
                        val managed = host.deviceType == "cloud"
                        node.copy(name = host.name.ifBlank { host.id }, owned = host.owned, supports_agents = host.supportsAgents,
                            kind = if (managed) "cloud" else "device",
                            supports_file_transfer = host.supportsFileTransfer && !managed,
                            supports_terminal = host.supportsTerminal && !managed,
                            supports_remote_desktop = host.supportsRemoteDesktop && !managed,
                            agent_probes = if (managed) emptyList() else node.agent_probes,
                            agents = if (managed) emptyList() else node.agents,
                            node_update = node.node_update?.takeIf { host.selfUpdate && host.owned })
                    })
            }
        } catch (e: StaleHostRead) {
            throw e
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failed = true
            sync.resync()
            throw e
        } finally {
            refreshing = false
        }
    }

    fun canEditModel(host: HostNode, pai: HostPai) =
        host.owned && host.attached && host.capabilities.chat && host.id == pai.hostId &&
            pai.availability != PaiAvailability.moving && pai.hasChatModel &&
            if (host.deviceType == "cloud") host.managedModels && authorizeManagedModel?.invoke(host, pai) == true
            else host.capabilities.configureChat

    suspend fun saveModel(host: HostNode, pai: HostPai, value: ModelSelection?) {
        val snapshot = sync.current
        if (snapshot?.nodes?.get(host.id) != host || snapshot.bots[pai.id] != pai || failed)
            throw ApiFailure(409)
        require(host.online && canEditModel(host, pai))
        require(host.deviceType != "cloud" || value?.engine == null)
        val model = value?.let { choice ->
            val options = requireNotNull(host.modelCatalog).forUse(false, host.deviceType)
            require(choice.permission == null && options.singleOrNull { it.accepts(choice) } != null)
            choice.wire()
        }
        val saved = (endpoint as AuthClient).saveHostChat(pai, host.revision, json("chat_model" to model))
        if (saved.id != pai.id || saved.hostId != host.id || saved.epoch != pai.epoch ||
            !saved.hasChatModel || saved.chatModel != value) throw ApiFailure(409)
    }

    suspend fun saveChat(snapshot: HostSnapshot, botId: String, choice: HostChat?) {
        val pai = snapshot.bots.getValue(botId)
        val host = snapshot.nodes.getValue(pai.hostId)
        require(sync.current?.bots?.get(botId) === pai && sync.current?.nodes?.get(host.id) === host)
        require(pai.availability != PaiAvailability.moving && host.chatChoices.isNotEmpty())
        val chat = choice?.let {
            require(it.validIn(host))
            json("engine" to it.engine, "model" to it.model, "thinking" to it.thinking)
        }
        try {
            val saved = (endpoint as AuthClient).saveHostChat(pai, host.revision, json("chat" to chat))
            require(saved.id == pai.id && saved.hostId == pai.hostId && saved.epoch == pai.epoch)
        } finally {
            if (sync.current === snapshot) sync.resync()
        }
    }
}

internal fun validPaiName(value: String) = value.trim().let {
    it.codePointCount(0, it.length) in 1..60 && it.none(Char::isISOControl)
}
