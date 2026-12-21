package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class AgentConfigurationTest {
    @Test fun managedCLITransitions() = runBlocking {
        val probe = AgentProbe.from(json("engine" to "codex", "managed" to true, "status" to "not_installed"))
        assertEquals("install", probe.primaryAction)
        assertEquals("cancel", probe.copy(progress = CLIProgress("install")).primaryAction)
        assertEquals("login", probe.copy(status = "needs_login").primaryAction)
        assertEquals("update", probe.copy(status = "update_required").primaryAction)
        assertEquals("toggle", probe.copy(status = "update_available").primaryAction)
        assertEquals("install", probe.copy(status = "unavailable", reason = "self_test").primaryAction)
        val endpoint = RecordingEndpoint(PreviewEndpoint(true, managedProbes = listOf(probe)))
        val repo = Repository(endpoint, "preview")
        suspend fun mac() = repo.load().nodes.single { it.node_id == "demo-mac" }
        repo.manageCLI(mac(), "codex", "install")
        assertEquals("login", mac().agent_probes.single().primaryAction)
        repo.manageCLI(mac(), "codex", "uninstall")
        assertEquals(Call("/api/v1/nodes/demo-mac/cli/codex", "POST", json("action" to "uninstall")), endpoint.lastWrite())
        assertEquals("install", mac().agent_probes.single().primaryAction)
        assertTrue(runCatching { repo.manageCLI(mac().copy(online = false), "codex", "install") }.isFailure)
    }

    @Test fun nodeDetailsShowOnlyEnabledExternalAgents() = runBlocking {
        val repository = Repository(PreviewEndpoint(true), "preview")
        suspend fun current() = repository.load().nodes.single { it.node_id == "demo-mac" }
        val initial = current()
        val codex = initial.agents.single { it.engine == "codex" }
        assertTrue(initial.detailAgents.contains(codex))
        repository.toggleAgent(initial, "codex", false)
        val disabled = current()
        assertFalse(disabled.detailAgents.any { it.engine == "codex" })
        assertFalse(disabled.agents.single { it.id == codex.id }.enabled)
        assertTrue(disabled.detailAgents.any { it.engine == "agy" && !it.ready })
        assertEquals(AgentAvailability.Available, disabled.agentAvailability("codex"))
        repository.toggleAgent(disabled, "codex", true)
        assertTrue(current().detailAgents.any { it.engine == "codex" && it.enabled })
        val allDisabled = initial.copy(agents = initial.agents.map { it.copy(enabled = false) })
        assertTrue(allDisabled.detailAgents.isEmpty())
        assertEquals(setOf("codex", "agy"), allDisabled.externalRegistrations.map { it.engine }.toSet())
        val empty = repository.load().nodes.single { it.node_id == "demo-no-cli" }
        assertTrue(empty.online && empty.canManageExternalAgents())
        assertTrue(empty.detailAgents.isEmpty())
        assertNull(empty.readyWorkerEngine)
        assertEquals(listOf("codex", "claude", "gemini", "agy", "zcode", "copilot", "cursor", "kimi"), externalAgents.map { it.first })
        assertTrue(externalAgents.all { empty.agentAvailability(it.first) == AgentAvailability.NotInstalled })
    }

    private data class Call(val path: String, val method: String, val body: JsonObject?)
    private class RecordingEndpoint(private val delegate: Endpoint = PreviewEndpoint(true)) : Endpoint {
        val calls = mutableListOf<Call>()
        override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
            calls += Call(path, method, body?.deepCopy())
            return delegate.request(path, method, body)
        }
        fun lastWrite() = calls.last { it.method != "GET" }
    }

    @Test fun scanAndManageUseNodeApiAndRespectDeviceEligibility() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "preview")
        suspend fun node(id: String) = repo.load().nodes.single { it.node_id == id }
        val mac = node("demo-mac")
        val offline = node("demo-linux")
        assertTrue(mac.canManageExternalAgents())
        assertTrue(offline.canManageExternalAgents())
        assertTrue(mac.copy(owned = null).canManageExternalAgents())
        assertFalse(mac.copy(owned = false).canManageExternalAgents())
        assertFalse(mac.copy(supports_agents = false).canManageExternalAgents())
        assertFalse(node("cloud").canManageExternalAgents())
        assertFalse(node("demo-ios").canManageExternalAgents())
        val probes = repo.probeAgents(mac)
        assertEquals(Call("/api/v1/nodes/demo-mac/probe-agents", "POST", null), endpoint.lastWrite())
        assertEquals(externalAgents.map { it.first }, probes.map { it.engine })
        assertEquals(mac.agent_probes.associateBy { it.engine }, probes.associateBy { it.engine })
        assertEquals(probes, node("demo-mac").agent_probes)
        assertEquals(AgentAvailability.Available, offline.agentAvailability("codex"))
        assertTrue(runCatching { repo.probeAgents(offline) }.isFailure)
        assertTrue(runCatching { repo.toggleAgent(offline, "codex", true) }.isFailure)
        assertEquals(AgentAvailability.Unavailable, mac.agentAvailability("claude"))
        val previous = endpoint.calls.size
        assertTrue(runCatching { repo.toggleAgent(mac, "claude", true) }.isFailure)
        assertEquals("An unauthenticated CLI cannot be enabled", previous, endpoint.calls.size)
        repo.toggleAgent(mac, "codex", false)
        assertEquals(Call("/api/v1/nodes/demo-mac/agents/codex", "PATCH", json("enabled" to false)), endpoint.lastWrite())
        assertFalse(node("demo-mac").detailAgents.any { it.engine == "codex" })
        repo.toggleAgent(node("demo-mac"), "codex", true)
        assertEquals(Call("/api/v1/nodes/demo-mac/agents", "POST", json("engine" to "codex", "enabled" to true)), endpoint.lastWrite())
        assertTrue(node("demo-mac").detailAgents.any { it.engine == "codex" })
        repo.deleteAgent(mac.node_id, mac.externalAgent("codex")!!)
        repo.toggleAgent(node("demo-mac"), "codex", true)
        assertTrue(node("demo-mac").detailAgents.any { it.engine == "codex" && it.ready })
    }

    @Test fun nativeModelsDropStaleThinkingAndCanBeSaved() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "preview")
        suspend fun mac() = repo.load().nodes.single { it.node_id == "demo-mac" }
        for (engine in listOf("copilot", "cursor", "kimi")) {
            repo.toggleAgent(mac(), engine, true)
            val node = mac()
            val agent = requireNotNull(node.externalAgent(engine))
            val catalog = agentCatalog(node, agent)
            val model = if (engine == "kimi") "default" else "auto"
            assertEquals(EffectiveAgentConfig(model, ""), effectiveAgentConfig(catalog, agent.copy(thinking = "high")))
            assertFalse(validAgentSelection(catalog, model, "high"))
            assertTrue(validAgentSelection(catalog, model, ""))
            repo.configureAgent(node, agent, model, "")
            assertEquals(json("model" to model, "thinking" to ""), endpoint.lastWrite().body)
            repo.toggleAgent(mac(), engine, false)
            assertFalse(mac().detailAgents.any { it.engine == engine })
        }
    }

    @Test fun optionalFieldsDecodeAndEmptySettingsInheritOnOlderServers() {
        val node = Node.from(json("node_id" to "d", "name" to "Desktop", "engines" to listOf("codex"),
            "default_worker_engine" to "codex", "agents" to listOf(json("engine" to "codex", "name" to "Codex",
                "model" to "runner-model", "thinking" to "xhigh"))))
        assertEquals("codex", node.default_worker_engine)
        assertEquals("runner-model", node.agents.single().model)
        assertEquals("xhigh", node.agents.single().thinking)
        assertNull(Node.from(json("node_id" to "d", "default_worker_engine" to null)).default_worker_engine)
        assertNull(Node.from(json("node_id" to "d", "default_worker_engine" to "")).default_worker_engine)
        assertNull(Node.from(json("node_id" to "d")).default_worker_engine)
        val legacy = NodeAgent.from(json("engine" to "codex"))
        assertNull(legacy.model)
        assertNull(legacy.thinking)
        assertEquals("", NodeAgent.from(json("engine" to "codex", "model" to "", "thinking" to "")).thinking)
        val bot = Bot.from(json("id" to "b", "name" to "Bot", "last_engine" to "agy", "last_node_id" to "d"))
        assertEquals("agy", bot.last_engine)
        assertEquals("d", bot.last_node_id)
        val oldBot = Bot.from(json("id" to "b"))
        assertNull(oldBot.last_engine)
        assertNull(oldBot.last_node_id)
        val worker = json("id" to "w", "bot_id" to "b", "task" to "Task", "status" to "queued", "node_id" to "d",
            "engine" to "agy", "model" to "runner/model", "thinking" to "minimal").decode<Worker>()
        assertEquals("runner/model", worker.model)
        assertEquals("minimal", worker.thinking)
        assertNull(json("id" to "w").decode<Worker>().model)
        assertNull(json("id" to "w", "thinking" to null).decode<Worker>().thinking)
    }

    @Test fun defaultWorkerUsesOnlyEnabledManualAgentsAndClearsWithExplicitNull() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        suspend fun current() = repo.load().nodes.single { it.node_id == "demo-mac" }
        var node = current()
        assertEquals(listOf("codex", "agy"), node.defaultWorkerCandidates.map { it.engine })
        assertTrue(runCatching { repo.setDefaultWorker(node, "gemini") }.isFailure)
        repo.setDefaultWorker(node, "codex")
        assertEquals(Call("/api/v1/nodes/demo-mac", "PATCH", json("default_worker_engine" to "codex")), endpoint.lastWrite())
        node = current()
        assertEquals("codex", node.default_worker_engine)
        repo.setDefaultWorker(node, "")
        assertEquals(Call("/api/v1/nodes/demo-mac", "PATCH", json("default_worker_engine" to null)), endpoint.lastWrite())
        assertNull(current().default_worker_engine)
        repo.setDefaultWorker(current(), "agy")
        val agy = current().agents.first { it.engine == "agy" }
        repo.saveAgent(node.node_id, agy.copy(enabled = false))
        node = current()
        assertNull(node.default_worker_engine)
        assertFalse(node.defaultWorkerCandidates.any { it.engine == "agy" })
        assertTrue(runCatching { repo.setDefaultWorker(node, "agy") }.isFailure)
        repo.saveAgent(node.node_id, NodeAgent(engine = "claude", name = "Claude", model = "m", thinking = "low"))
        assertTrue(current().defaultWorkerCandidates.any { it.engine == "claude" }) // configured but not ready is valid
    }

    @Test fun desktopModelEditSendsOnlyConfigurationFromItsProbe() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "preview")
        val node = repo.load().nodes.single { it.node_id == "demo-mac" }
        val codex = requireNotNull(node.externalAgent("codex"))
        val catalog = requireNotNull(agentCatalog(node, codex))
        assertEquals("gpt-5.4", catalog.defaultModel)
        assertEquals(listOf("gpt-5.4", "gpt-5.4-mini"), catalog.ids)
        assertEquals(listOf("low", "medium"), supportedThinking(catalog, "gpt-5.4-mini", true).map { it.first })
        repo.configureAgent(node, codex, "gpt-5.4-mini", "low")
        assertEquals(Call("/api/v1/nodes/demo-mac/agents/codex", "PATCH",
            json("model" to "gpt-5.4-mini", "thinking" to "low")), endpoint.lastWrite())
        assertEquals(codex.copy(model = "gpt-5.4-mini", thinking = "low"),
            repo.load().nodes.single { it.node_id == node.node_id }.externalAgent("codex"))
    }

    @Test fun cloudExternalAgentsHaveIndependentPreferencesAndCannotBeManaged() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        suspend fun current() = repo.load().nodes.single { it.isCloud }
        val cloud = current()
        val codex = cloud.agents.single { it.engine == "codex" }
        val agy = cloud.agents.single { it.engine == "agy" }
        assertEquals(listOf("codex", "agy"), cloud.detailAgents.map { it.engine })
        assertEquals(listOf(codex, agy), cloud.defaultWorkerCandidates)
        assertTrue(cloud.copy(agents = cloud.agents.map { it.copy(enabled = false) }).defaultWorkerCandidates.isEmpty())
        assertFalse(cloud.canManageExternalAgents())
        assertTrue(runCatching { repo.setDefaultWorker(cloud, "gemini") }.isFailure)
        repo.setDefaultWorker(cloud, "agy")
        assertEquals(Call("/api/v1/nodes/cloud", "PATCH", json("default_worker_engine" to "agy")), endpoint.lastWrite())
        assertEquals("agy", current().default_worker_engine)
        assertEquals("codex/standard", agentCatalog(cloud, codex)?.defaultModel)
        val external = agentCatalog(cloud, agy)
        assertEquals(listOf("gemini-3", "claude-sonnet-4.6"), external!!.ids)
        assertEquals("gemini-3", effectiveModel(external, null))
        assertEquals(listOf("low", "high"), supportedThinking(external, "gemini-3", true).map { it.first })
        assertEquals(listOf("medium", "high"), supportedThinking(external, "claude-sonnet-4.6", true).map { it.first })
        for ((engine, _) in externalAgents) {
            val capability = ModelCapability("$engine-model", supported_thinking_levels = listOf("high"))
            val node = cloud.copy(agent_probes = listOf(AgentProbe(engine, true, true, models = listOf(capability))))
            assertEquals(listOf(capability), agentCatalog(node, NodeAgent(engine = engine))!!.models)
            assertNull(agentCatalog(cloud.copy(agent_probes = emptyList()), NodeAgent(engine = engine)))
        }
        repo.configureAgent(cloud, agy, "claude-sonnet-4.6", "medium")
        assertEquals(Call("/api/v1/nodes/cloud/agents/cloud-agy", "PATCH",
            json("model" to "claude-sonnet-4.6", "thinking" to "medium")), endpoint.lastWrite())
        assertEquals(agy.copy(model = "claude-sonnet-4.6", thinking = "medium"),
            current().agents.single { it.engine == "agy" })
        repo.saveAgent("cloud", agy.copy(name = "ignored", enabled = false, model = "gemini-3", thinking = "low"))
        assertEquals(json("model" to "gemini-3", "thinking" to "low"), endpoint.lastWrite().body)
        assertEquals(agy.copy(model = "gemini-3", thinking = "low"), current().agents.single { it.engine == "agy" })
        assertEquals("agy", current().default_worker_engine)
        assertTrue(runCatching { repo.deleteAgent("cloud", agy) }.isFailure)
        assertTrue(runCatching { repo.toggleAgent(cloud, "agy", false) }.isFailure)
        assertTrue(runCatching { repo.saveAgent("cloud", NodeAgent(engine = "codex")) }.isFailure)
        val forbiddenWrites = listOf(
            Triple("/api/v1/nodes/cloud/agents/cloud-agy", "DELETE", null),
            Triple("/api/v1/nodes/cloud/agents/cloud-agy", "PATCH", json("enabled" to false)),
            Triple("/api/v1/nodes/cloud/agents", "POST", json("engine" to "codex"))
        )
        for ((path, method, body) in forbiddenWrites) {
            assertEquals(409, (runCatching { endpoint.request(path, method, body) }.exceptionOrNull() as ApiFailure).status)
        }
        repo.setDefaultWorker(current(), null)
        assertEquals(json("default_worker_engine" to null), endpoint.lastWrite().body)
        assertNull(current().default_worker_engine)
        assertEquals(listOf("codex", "agy"), current().detailAgents.map { it.engine })
    }

    @Test fun probeCatalogKeepsUniqueModelIdsAndValidDefault() {
        val models = listOf(ModelCapability("provider/model", is_default = true), ModelCapability("provider/model"), ModelCapability(""))
        val node = Node("d", "Desktop", true, listOf("codex"),
            agent_probes = listOf(AgentProbe("codex", true, true, models = models, default_model = "stale")))
        val catalog = requireNotNull(agentCatalog(node, NodeAgent(engine = "codex")))
        assertEquals(listOf("provider/model"), catalog.ids)
        assertEquals("provider/model", catalog.defaultModel)
    }

    @Test fun memberPatchExcludesWorkerOverridesAndExecutionMemory() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        val member = repo.load().bots.single { it.id == "bot-1" }
        repo.saveBot(member.copy(name = "New name", summary = "Updated intro",
            last_engine = "agy", last_node_id = "demo-mac"), member)
        val payload = endpoint.lastWrite().body!!
        assertEquals(json("name" to "New name", "summary" to "Updated intro"), payload)
        val saved = repo.load().bots.single { it.id == member.id }
        assertEquals("Updated intro", saved.summary)
        assertEquals("New name", saved.name)
    }

    @Test fun executionConfirmsOnlyNodeAndUsesNodeDefaultAfterConflict() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        val mac = repo.load().nodes.single { it.node_id == "demo-mac" }
        val codex = requireNotNull(mac.externalAgent("codex"))
        repo.toggleAgent(mac, "codex", false)
        val session = repo.createConversation("bot-1")
        repo.chat("bot-1", "Review release notes", session.id, execute = true)
        val message = repo.conversationMessages(session.id).last()
        val choice = message.execution_route!!
        assertEquals("select_node", choice.status)
        assertTrue(choice.options!!.none { it.id in setOf("demo-ios", "browser-preview", "demo-no-cli") })
        val picked = ExecutionConfirmation("demo-mac", engine = "agy", model = "not-sent", thinking = "max")
        val route = repo.confirmExecution(session.id, message, picked)!!
        assertEquals(Call("/api/v1/sessions/${session.id}/execution", "POST",
            json("confirm" to true, "node_id" to "demo-mac", "task_id" to message.decisionTaskId,
                "activity_id" to message.id)), endpoint.lastWrite())
        assertEquals("agent_unavailable", route.status)
        assertNull(route.engine)
        assertNull(route.model)
        assertNull(route.thinking)
        val refreshed = repo.load().sessions.single { it.id == session.id }
        assertTrue(refreshed.needsYou)
        assertEquals("expired", refreshed.messages.single { it.id == message.id }.card_status)
        assertEquals(message.decisionTaskId, refreshed.messages.last().decisionTaskId)
        assertNotEquals(message.id, refreshed.messages.last().id)
        repo.saveAgent(mac.node_id, codex.copy(model = "external/model", thinking = "off"))
        repo.setDefaultWorker(repo.load().nodes.single { it.node_id == mac.node_id }, "codex")
        assertNull(repo.confirmExecution(session.id, repo.conversationMessages(session.id).last(), ExecutionConfirmation("demo-mac")))
        val final = repo.load()
        assertFalse(final.sessions.single { it.id == session.id }.needsYou)
        assertEquals("codex", final.bots.single { it.id == "bot-1" }.last_engine)
    }

    @Test fun explicitDeviceDispatchNeverWritesPerMemberEngineOverride() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        val chosen = selectedAgent(repo.load().agents, "demo-mac:codex")!!
        val node = repo.load().nodes.single { it.node_id == "demo-mac" }
        repo.deleteAgent(node.node_id, node.agents.single { it.engine == "codex" })
        val selectedAfterRefresh = selectedAgent(repo.load().agents, chosen.key)!!
        val session = repo.createConversation("bot-1")
        repo.chat("bot-1", "Review release notes", session.id, true, selectedAfterRefresh)
        assertFalse(endpoint.lastWrite().body!!.has("engine"))
        assertEquals("demo-mac", endpoint.lastWrite().body!!.str("node_id"))
        val route = repo.conversationMessages(session.id).last().execution_route!!
        assertEquals("agent_unavailable", route.status)
        assertNull(route.engine)
    }

    @Test fun cloudStorageUsageIsOptionalAndRefreshesFromAccount() = runBlocking {
        assertNull(json("subject" to "s", "user_id" to "u").decode<Account>().cloud_storage)
        val delegate = PreviewEndpoint(true)
        var used: Long? = 3_000_000_000L
        val refreshing = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement =
                if (path == "/api/me") json("subject" to "s", "user_id" to "u",
                    "cloud_storage" to used?.let { CloudUsage(6_000_000_000L, it - 1, 1, it, 6_000_000_000L - it) })
                else delegate.request(path, method, body)
        }, "test")
        assertEquals(3_000_000_000L, refreshing.load().account!!.cloud_storage!!.used_bytes)
        used = 4_000_000_000L
        assertEquals(4_000_000_000L, refreshing.load().account!!.cloud_storage!!.used_bytes)
        used = null
        assertNull(refreshing.load().account!!.cloud_storage)
    }
}
