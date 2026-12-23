package com.paico.mobile

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CancellationException
import java.io.IOException

internal class StaleHostRead : IOException()

internal enum class FirstState { Idle, Sending, Checking, Rejected, AgentUnavailable }

/** One per login. Uses the repository's serialized read, never a second workspace stream. */
internal class HostClient(val sync: HostSync, val endpoint: Endpoint, val extensions: HostExtensions) {
    // Bound to this login. An adapter must persist only the requested field and verify the revision.
    var writeDefault: (suspend (HostNode, Boolean, ModelSelection) -> Unit)? = { host, worker, value ->
        require(sync.current?.nodes?.get(host.id) == host && host.owned && host.attached && host.online &&
            !failed && !refreshing && host.deviceType in setOf("desktop", "server") && value.engine != null &&
            (if (worker) host.capabilities.configureAgents else host.capabilities.configureChat) &&
            host.modelCatalog?.forUse(worker)?.any { it.accepts(value) } == true)
        val field = if (worker) "default_worker_model" else "default_chat_model"
        val saved = endpoint.request("/api/v1/nodes/${host.id}", "PATCH", json(field to value.wire())).asJsonObject
        if (saved.str("node_id") != host.id || saved.selection(field) != value) throw ApiFailure(409)
    }
    var authorizeManagedModel: ((HostNode, HostPai) -> Boolean)? = null
    val selectedNode = mutableStateOf("")
    var firstHost by mutableStateOf<String?>(null)
    var firstName by mutableStateOf("")
    var firstAvatar by mutableStateOf("")
    var first by mutableStateOf(FirstState.Idle)
        private set
    var failed by mutableStateOf(false)
        private set
    var refreshing by mutableStateOf(false)
        private set
    var welcome by mutableStateOf(false)
        private set

    suspend fun load(identity: Account, old: Workspace?, nodes: Boolean, profile: Boolean,
                     forcedDomains: Set<String>, sessions: Set<String>): Workspace {
        require(identity.user_id == sync.account.userId)
        if (sync.baseline?.cursor != old?.cursor) sync.resync()
        refreshing = true
        try {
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
                    sync.finish(ticket, null)
                    if (delta && e is ApiFailure && e.status == 404) {
                        sync.resync()
                        continue
                    }
                    throw e
                }
                val base = if (delta) requireNotNull(old).copy(account = identity)
                    else Workspace(account = identity, sessions = old?.sessions.orEmpty(), tasks = old?.tasks.orEmpty())
                val decoded = runCatching { mergeWorkspace(base, reply, full = !delta) }
                val before = sync.baseline?.onboarding?.stage
                when (sync.finish(ticket, reply.takeIf { decoded.isSuccess })) {
                    HostResult.Resync -> continue
                    HostResult.Stale -> throw StaleHostRead()
                    HostResult.Failed -> {
                        // Legacy history is readable, but never a source of onboarding or capabilities.
                        failed = true
                        if (old != null) return old.copy(canvasEnabled = false)
                        val empty = Workspace(account = identity)
                        val history = decoded.getOrDefault(empty)
                        return history.copy(canvasEnabled = false, cursor = null, defaultUploadNodeId = "", nodes = emptyList())
                    }
                    HostResult.Applied -> Unit
                }
                val snapshot = requireNotNull(sync.baseline)
                val merged = decoded.getOrThrow()
                if (before != null && before != HostStage.complete && snapshot.onboarding.stage == HostStage.complete) {
                    firstAvatar = ""
                    welcome = true
                    first = FirstState.Idle
                }
                failed = false
                return merged.copy(defaultUploadNodeId = snapshot.defaultUploadNodeId.orEmpty(),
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

    fun consumeWelcome() { welcome = false }

    suspend fun createFirst(hostId: String, input: String) {
        val state = sync.current ?: return
        val name = input.trim()
        if (first == FirstState.Sending || first == FirstState.Checking || !state.onboarding.canCreateFirst ||
            hostId !in state.firstTargets || !validPaiName(name)) return
        first = FirstState.Sending
        try {
            val input = json("name" to name, "host_node_id" to hostId)
            if (firstAvatar.isNotEmpty()) input.addProperty("avatar", firstAvatar)
            val result = endpoint.request("/api/v1/bots/first", "POST", input).asJsonObject
            require(result.obj("bot")?.hostPai()?.hostId == hostId)
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (e is ApiFailure && (e.status == 400 || e.body.str("code") in setOf("HOST_NOT_FOUND",
                    "HOST_UNSUPPORTED", "PAI_HOST_OFFLINE", "HOST_AGENT_UNAVAILABLE"))) {
                first = if (e.body.str("code") == "HOST_AGENT_UNAVAILABLE") FirstState.AgentUnavailable else FirstState.Rejected
                sync.resync()
                return
            }
        } finally {
            if (first == FirstState.Sending) {
                first = FirstState.Checking
                sync.resync()
            }
        }
    }

    fun canEditModel(host: HostNode, pai: HostPai) =
        host.owned && host.attached && host.capabilities.chat && host.id == pai.hostId &&
            pai.availability != PaiAvailability.moving && pai.hasChatModel &&
            if (host.deviceType == "cloud") authorizeManagedModel?.invoke(host, pai) == true
            else host.capabilities.configureChat

    suspend fun saveModel(host: HostNode, pai: HostPai, value: ModelSelection?) {
        val snapshot = sync.current
        if (snapshot?.nodes?.get(host.id) != host || snapshot.bots[pai.id] != pai || refreshing || failed)
            throw ApiFailure(409)
        require(host.online && canEditModel(host, pai))
        require(host.deviceType != "cloud" || value?.engine == null)
        val options = requireNotNull(host.modelCatalog).forUse(false)
        val model = value?.let { choice ->
            require(options.singleOrNull { it.accepts(choice) } != null)
            choice.wire()
        }
        val saved = (endpoint as AuthClient).saveHostChat(pai, host.revision, json("chat_model" to model))
        if (saved.id != pai.id || saved.hostId != host.id || saved.epoch != pai.epoch ||
            !saved.hasChatModel || saved.chatModel != value) throw ApiFailure(409)
    }

    suspend fun saveChat(snapshot: HostSnapshot, botId: String, choice: HostChat?) {
        require(sync.current === snapshot)
        val pai = snapshot.bots.getValue(botId)
        val host = snapshot.nodes.getValue(pai.hostId)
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
