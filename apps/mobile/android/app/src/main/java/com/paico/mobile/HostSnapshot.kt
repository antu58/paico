package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject

internal enum class HostStage { host_required, first_pai_required, complete }
internal enum class PaiAvailability {
    ready, host_offline, host_initializing, storage_unavailable, agent_unavailable, model_unavailable, moving
}

internal data class HostOnboarding(
    val stage: HostStage, val everConfigured: Boolean, val setupHostNodeId: String?,
    val configuredHostNodeIds: List<String>, val readyHostNodeIds: List<String>,
    val firstBotId: String?, val firstSessionId: String?, val canCreateFirst: Boolean,
    val extensions: Set<HostSlot>
)

internal data class HostAgent(
    val id: String, val engine: String, val name: String, val enabled: Boolean, val ready: Boolean,
    val authStatus: String, val model: String, val thinking: String
)
internal data class HostProbe(
    val engine: String, val managed: Boolean, val found: Boolean, val available: Boolean, val runnable: Boolean,
    val status: String, val supportsChat: Boolean, val defaultModel: String, val models: List<ModelCapability>
)

internal data class HostCapabilities(
    val chat: Boolean, val memoryRead: Boolean, val worker: Boolean, val manageCli: Boolean,
    val probeAgents: Boolean, val configureAgents: Boolean, val configureChat: Boolean,
    val move: Boolean, val registerModels: Boolean = false
)

internal data class HostNode(
    val id: String, val name: String, val alias: String, val deviceType: String, val owned: Boolean,
    val protocol: Long?, val attached: Boolean, val configured: Boolean, val online: Boolean,
    val ready: Boolean, val allAgentsDisabled: Boolean, val revision: String, val botIds: List<String>?,
    val capabilities: HostCapabilities, val defaultChatEngine: String?, val defaultWorkerEngine: String?,
    val agents: List<HostAgent>, val probes: List<HostProbe>, val engines: List<String>,
    val supportsAgents: Boolean, val supportsFileTransfer: Boolean, val supportsTerminal: Boolean,
    val supportsRemoteDesktop: Boolean, val selfUpdate: Boolean,
    val modelCatalog: List<ModelOption>? = null, val defaultChatModel: ModelSelection? = null,
    val defaultWorkerModel: ModelSelection? = null, val managedModels: Boolean = false,
    val cloud: Boolean = deviceType == "cloud", val readyForBots: Boolean? = null,
    val configuredAgent: Boolean? = null, val effectiveChatModel: EffectiveModel? = null,
    val effectiveWorkerModel: EffectiveModel? = null, val workerSelectionRequired: Boolean = false,
    val workerEnabled: Boolean? = null
) {
    val hasAgent get() = cloud || (configuredAgent ?: agents.any { it.enabled && it.ready &&
        it.authStatus in setOf("authenticated", "not_required") })
    val canCreate get() = owned && attached && online && capabilities.chat && !allAgentsDisabled &&
        hasAgent && (readyForBots ?: firstReady)
    val hasModels get() = modelCatalog != null || defaultChatModel != null || defaultWorkerModel != null
    val displayName get() = alias.trim().ifBlank { name.trim().ifBlank { id } }
    val canWork get() = owned && online && deviceType in setOf("desktop", "server", "cloud") &&
        (if (attached) capabilities.worker else supportsAgents && deviceType != "cloud")
    val chatChoices get() = if (capabilities.configureChat) chatAgents else emptyList()
    private val chatAgents get() = if (!owned || !attached || !online || !ready || allAgentsDisabled ||
        !capabilities.chat || deviceType == "cloud") emptyList() else agents.filter { agent ->
        agent.enabled && agent.ready && agent.authStatus in setOf("authenticated", "not_required") &&
            probes.any { it.engine == agent.engine && it.managed && it.found && it.available && it.runnable &&
                it.supportsChat && it.status in setOf("ready", "update_available") }
    }
    // Summary projections omit the catalog. Detailed physical hosts must also prove chat readiness.
    private val firstReady get() = ready && (cloud || chatAgents.isNotEmpty())
}

internal data class HostChat(val engine: String, val model: String, val thinking: String, val source: String?) {
    fun validIn(host: HostNode): Boolean {
        if (host.chatChoices.none { it.engine == engine }) return false
        if (model.isEmpty()) return thinking.isEmpty()
        val entry = host.probes.single { it.engine == engine }.models.singleOrNull { it.id == model } ?: return false
        val levels = entry.supported_thinking_levels
        return if (levels.isEmpty()) thinking.isEmpty() else thinking in declaredLevels(levels)
    }

    fun summary(host: HostNode, english: Boolean): String {
        val name = host.agents.find { it.engine == engine }?.name.orEmpty().ifBlank { engine }
        val title = host.probes.find { it.engine == engine }?.models?.find { it.id == model }?.name.orEmpty().ifBlank { model }
        val effort = thinkingLabel(thinking, english).takeUnless { it == "—" }
        return listOfNotNull(name, title.takeIf { it.isNotBlank() }, effort).joinToString(" · ")
    }
}
internal data class HostPai(
    val id: String, val name: String, val kind: String, val hostId: String, val epoch: Long, val hostOnline: Boolean,
    val online: Boolean, val availability: PaiAvailability, val chat: HostChat?, val effectiveChat: HostChat?,
    val chatModel: ModelSelection? = null, val hasChatModel: Boolean = false,
    val effectiveChatModel: EffectiveModel? = null, val setupStatus: String? = null,
    val setupError: String? = null, val memorySummary: JsonObject? = null
)

internal data class HostSnapshot(
    val cursor: String, val onboarding: HostOnboarding, val nodes: Map<String, HostNode>,
    val bots: Map<String, HostPai>, val showGuide: Boolean? = null
) {
    val creationDevices get() = nodes.values.filter { it.owned && it.deviceType in setOf("cloud", "desktop", "server") }
        .sortedBy { when {
            it.cloud -> 0
            it.canCreate -> 1
            it.hasAgent -> 2
            else -> 3
        } }

    fun canChat(botId: String): Boolean {
        val pai = bots[botId] ?: return false
        // Only the current grant controls submission. Core returns the host's acceptance status.
        return (pai.setupStatus == null || pai.setupStatus == "ready") && nodes[pai.hostId]?.capabilities?.chat == true
    }
}

internal val hostRecordId = Regex("[0-9a-f]{32}")
private val nodeId = Regex("[A-Za-z0-9_-]{1,64}")
internal fun validHostNodeId(id: String) = id.matches(nodeId) && !id.startsWith("browser-")
private fun JsonElement.stringValue(): String {
    require(isJsonPrimitive && asJsonPrimitive.isString)
    return asString
}
private fun JsonObject.text(key: String) = requireNotNull(get(key)).stringValue().also { require(it.isNotBlank()) }
private fun JsonObject.optional(key: String) = get(key)?.takeUnless { it.isJsonNull }?.stringValue()
private fun JsonObject.nullable(key: String): String? {
    require(has(key))
    return optional(key)?.also { require(it.isNotBlank()) }
}
private fun JsonObject.number(key: String): Long {
    val field = requireNotNull(get(key))
    require(field.isJsonPrimitive && field.asJsonPrimitive.isNumber)
    return requireNotNull(field.asString.toLongOrNull())
}
private fun JsonObject.flag(key: String): Boolean {
    val field = requireNotNull(get(key))
    require(field.isJsonPrimitive && field.asJsonPrimitive.isBoolean)
    return field.asBoolean
}
private fun JsonObject?.allows(key: String) = this?.get(key)?.let {
    it.isJsonPrimitive && it.asJsonPrimitive.isBoolean && it.asBoolean
} == true
internal fun JsonObject.hostStreamReady() = runCatching {
    number("protocol_version") == 1L && flag("requires_snapshot")
}.getOrDefault(false)
private fun JsonObject.array(key: String) = requireNotNull(get(key)).asJsonArray
private fun JsonObject.ids(key: String) = array(key).map { it.stringValue() }.also { require(it.size == it.toSet().size) }
private fun <T, K> List<T>.unique(key: (T) -> K) = associateBy(key).also { require(it.size == size) }

private fun JsonObject.onboarding(): HostOnboarding {
    val extensions = obj("extensions")
    return HostOnboarding(HostStage.valueOf(text("stage")), flag("ever_configured"), nullable("setup_host_node_id"),
        ids("configured_host_node_ids"), ids("ready_host_node_ids"), nullable("first_bot_id"), nullable("first_session_id"),
        flag("can_create_first"), HostSlot.entries.filterTo(mutableSetOf()) { extensions.allows(it.permission) })
}

internal fun JsonObject.selection(key: String) = obj(key)?.let {
    ModelSelection(it.text("provider"), it.text("model"), it.optional("thinking")?.ifEmpty { null },
        modelSpeed(it.optional("speed")), it.optional("engine"), it.optional("permission"))
}

private fun JsonObject.effectiveModel(key: String): EffectiveModel? {
    val row = obj(key) ?: return null
    val provider = row.str("provider").trim().ifEmpty { return null }
    val model = row.str("model").trim().ifEmpty { return null }
    val thinking = row.str("thinking").ifBlank { row.str("reasoning").ifBlank { row.str("reasoning_effort") } }
    return EffectiveModel(ModelSelection(provider, model, thinking.ifBlank { null },
        modelSpeed(row.optional("speed")), row.optional("engine"), row.optional("permission")), row.str("inherited_from").ifBlank { null }.takeIf { row.allows("inherited") },
        row.optional("provider_label"), row.optional("model_label"))
}

internal fun JsonObject.modelOption() = ModelOption(text("provider"), optional("provider_label").orEmpty(),
    text("model"), optional("model_label").orEmpty(), declaredLevels(ids("thinking_levels")),
    if (has("speed_levels") && ids("speed_levels").any { modelSpeed(it) == "fast" }) listOf("standard", "fast") else emptyList(),
    flag("supports_chat"), flag("supports_worker"), optional("engine"), optional("thinking"), modelSpeed(optional("speed")),
    allows("custom_provider"), get("permissions")?.asJsonArray?.map {
        val mode = it.asJsonObject
        PermissionMode(mode.text("key"), mode.text("label"), mode.text("label_en"), mode.allows("default"))
    }.orEmpty(), optional("agent"))

internal fun JsonObject.catalog(): List<ModelOption>? =
    get("model_catalog")?.takeUnless { it.isJsonNull }?.asJsonArray?.map { it.asJsonObject.modelOption() }
        ?.also { models -> models.unique { Triple(it.provider, it.engine, it.model) } }

private fun JsonObject.hostNode(): HostNode {
    val id = text("node_id")
    val type = text("device_type")
    val attached = allows("host_attached")
    val protocol = if (has("host_protocol")) number("host_protocol") else null
    val configured = if (attached) flag("host_configured") else allows("host_configured")
    val online = flag("online")
    val ready = if (attached) flag("host_ready") else allows("host_ready")
    val disabled = if (attached) flag("all_agents_disabled") else allows("all_agents_disabled")
    val editable = attached && type != "cloud"
    if (attached) {
        val summary = protocol == null && !has("owned") && !has("capabilities")
        require(validHostNodeId(id) && (summary || protocol == 1L) &&
            type in setOf("desktop", "server", "cloud") && !allows("ephemeral"))
    } else require(protocol != 1L && !ready && !disabled && !configured)
    require(!ready || (online && configured && !disabled))
    val caps = obj("capabilities").takeIf { attached && protocol == 1L && allows("owned") }
    val managed = type == "cloud" && allows("managed_models") && caps.allows("configure_chat")
    val capabilities = HostCapabilities(caps.allows("chat"), caps.allows("memory_read"), caps.allows("worker"),
        editable && caps.allows("manage_cli"), editable && caps.allows("probe_agents"),
        editable && caps.allows("configure_agents"), editable && caps.allows("configure_chat"),
        caps.allows("move"), editable && caps.allows("register_models"))
    val agents = if (!attached) emptyList() else rows("agents").map {
        HostAgent(it.text("id").also { key -> require(key.matches(hostRecordId)) }, it.text("engine"), it.str("name"),
            it.flag("enabled"), it.flag("ready"), it.str("auth_status"), if (editable) it.str("model") else "",
            if (editable) it.str("thinking") else "")
    }
    agents.unique { it.id }
    agents.unique { it.engine }
    val probes = if (!editable) emptyList() else rows("agent_probes").map {
        val models = it.rows("models").map(ModelCapability::from)
        models.unique { model -> model.id.also { key -> require(key.isNotBlank()) } }
        HostProbe(it.text("engine"), it.allows("managed"), it.allows("found"), it.allows("available"),
            it.allows("runnable"), it.str("status"), it.allows("supports_chat"), it.str("default_model"), models)
    }
    probes.unique { it.engine }
    if (type == "cloud" && attached) require(agents.all { it.engine == "managed" })
    return HostNode(id, str("name"), str("alias"), type, allows("owned"), protocol, attached, configured, online,
        ready, disabled, if (attached) text("host_revision") else str("host_revision"),
        if (has("host_bot_ids")) ids("host_bot_ids") else null, capabilities,
        optional("default_chat_engine")?.takeIf { attached && (editable || it == "managed") },
        optional("default_worker_engine"), agents, probes, strings("engines"), allows("supports_agents"),
        allows("supports_file_transfer"), allows("supports_terminal"), allows("supports_remote_desktop"),
        type == "desktop" && obj("node_update").allows("self_update"),
        if (caps != null) catalog() else null,
        if (caps != null) selection("default_chat_model") else null,
        if (caps != null) selection("default_worker_model") else null, managed,
        if (has("is_cloud_pc")) flag("is_cloud_pc") else type == "cloud",
        if (has("ready_for_bots")) flag("ready_for_bots") else null,
        if (has("has_configured_agent")) flag("has_configured_agent") else null,
        if (caps != null) effectiveModel("effective_chat_model") else null,
        if (caps != null) effectiveModel("effective_worker_model") else null, allows("worker_selection_required"),
        if (managed && has("worker_enabled")) flag("worker_enabled") else null).also { node ->
        if (type == "cloud") require(node.modelCatalog.orEmpty().none { it.engine != null } &&
            node.defaultChatModel?.engine == null && node.defaultWorkerModel?.engine == null)
    }
}

private fun JsonObject.chat(key: String): HostChat? {
    val row = requireNotNull(get(key)).takeUnless { it.isJsonNull }?.asJsonObject ?: return null
    val source = if (key == "effective_chat") row.text("source").also { require(it in setOf("host_default", "bot")) } else null
    return HostChat(row.text("engine"), row.str("model"), row.str("thinking"), source)
}

internal fun JsonObject.hostPai(): HostPai {
    val id = text("id")
    val epoch = number("host_epoch")
    val availability = PaiAvailability.valueOf(text("availability"))
    val online = flag("online")
    require(id.matches(hostRecordId) && epoch > 0 && online == (availability == PaiAvailability.ready))
    val hasModel = get("chat_model")?.let { it.isJsonObject || it.isJsonNull } == true
    return HostPai(id, str("name"), paiKind(), text("host_node_id"), epoch, flag("host_online"),
        online, availability,
        if (hasModel && !has("chat")) null else chat("chat"),
        if (hasModel && !has("effective_chat")) null else chat("effective_chat"),
        selection("chat_model"), hasModel, effectiveModel("effective_chat_model"),
        optional("setup_status"), optional("setup_error"),
        get("memory_updated_at")?.let { JsonObject().apply { add("updated_at", it) } })
}

internal val JsonObject.showGuide: Boolean?
    get() = get("show_onboarding_guide")?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isBoolean }?.asBoolean

internal fun JsonObject.hostSnapshot(previous: HostSnapshot?, forceDomains: Boolean, delta: Boolean,
                                     reuse: Boolean = true, pending: Set<String> = emptySet()): HostSnapshot {
    require(number("host_schema_version") == 1L && (!has("resync_required") || !flag("resync_required")))
    val cursor = text("cursor")
    if (delta && !forceDomains && !has("nodes") && !has("bots") && !has("onboarding"))
        return requireNotNull(previous).copy(cursor = cursor, showGuide = showGuide)
    val setup = requireNotNull(obj("onboarding")).onboarding()
    val nodes = array("nodes").map { it.asJsonObject.hostNode() }.unique { it.id }
    val bots = array("bots").map {
        val bot = it.asJsonObject.hostPai()
        if (nodes[bot.hostId]?.deviceType != "cloud") bot else {
            require(bot.chat == null && bot.chatModel?.engine == null)
            bot.copy(effectiveChat = bot.effectiveChat?.let { effective ->
                require(effective.engine == "managed" && effective.source == "host_default")
                effective.copy(model = "", thinking = "")
            })
        }
    }.unique { it.id }
    val configured = setup.configuredHostNodeIds
    val ready = setup.readyHostNodeIds
    require(configured.toSet() == nodes.values.filter { it.configured }.map { it.id }.toSet())
    require(ready.toSet() == nodes.values.filter { it.ready }.map { it.id }.toSet())
    require(setup.setupHostNodeId == configured.firstOrNull() && (configured.isEmpty() || setup.everConfigured))
    require(!setup.canCreateFirst || (setup.firstBotId == null && ready.isNotEmpty()))
    require(setup.firstSessionId == null || (setup.firstBotId != null && setup.firstSessionId.matches(hostRecordId)))
    require(setup.firstBotId == null || setup.firstBotId in bots)
    require(bots.values.none { it.kind == "secretary" && it.id != setup.firstBotId })
    require(when (setup.stage) {
        HostStage.host_required -> configured.isEmpty() && bots.isEmpty()
        HostStage.first_pai_required -> configured.isNotEmpty() && bots.isEmpty()
        HostStage.complete -> !setup.canCreateFirst && (setup.firstBotId != null || bots.isEmpty())
    })
    for (bot in bots.values) {
        val host = requireNotNull(nodes[bot.hostId])
        require(host.attached && host.configured && host.online == bot.hostOnline && (!bot.online || host.ready))
        require(host.botIds == null || bot.id in host.botIds)
        previous?.bots?.get(bot.id)?.let { require(bot.epoch > it.epoch || bot.epoch == it.epoch && bot.hostId == it.hostId) }
    }
    nodes.values.forEach { node -> node.botIds?.forEach { require(bots[it]?.hostId == node.id) } }
    return HostSnapshot(cursor, setup,
        nodes.mapValues { (id, row) -> previous?.nodes?.get(id)?.takeIf { reuse && "n:$id" !in pending && it == row } ?: row },
        bots.mapValues { (id, row) -> previous?.bots?.get(id)?.takeIf { reuse && "b:$id" !in pending && it == row } ?: row }, showGuide)
}

internal data class MemoryLease(
    val account: HostAccount, val paiId: String, val hostId: String, val epoch: Long, val revision: String,
    val connection: Long, val generation: Long, val invalidation: Long, val entryId: String?, val summary: JsonObject? = null
) {
    val path get() = "/api/v1/bots/$paiId/memory" + (entryId?.let { "?entry_id=$it" } ?: "")

    fun content(reply: JsonObject): String {
        require(reply.text("host_node_id") == hostId && reply.number("host_epoch") == epoch &&
            reply.text("host_revision") == revision)
        if (entryId == null) return requireNotNull(reply.optional("content"))
        val entry = reply.rows("entries").single()
        require(entry.text("entry_id") == entryId && entry.number("revision") > 0)
        return requireNotNull(entry.optional("body"))
    }
}
