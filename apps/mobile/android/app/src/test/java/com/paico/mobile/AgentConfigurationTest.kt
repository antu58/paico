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
        val catalog = externalAgents.map { (engine, _) ->
            AgentProbe(engine, engine == "codex", false, managed = true)
        }
        assertEquals(listOf("codex"), initial.copy(agent_probes = catalog).detailCLIs.map { it.engine })
        val hidden = allDisabled.copy(agent_probes = catalog)
        assertTrue(hidden.detailCLIs.isEmpty())
        assertEquals(externalAgents.size, hidden.agent_probes.size)
        assertEquals(setOf("codex", "agy"), allDisabled.externalRegistrations.map { it.engine }.toSet())
        val empty = repository.load().nodes.single { it.node_id == "demo-no-cli" }
        assertTrue(empty.online && empty.canManageExternalAgents())
        assertTrue(empty.detailAgents.isEmpty())
        assertNull(empty.readyWorkerEngine)
        assertEquals(listOf("codex", "claude", "gemini", "agy", "zcode", "copilot", "cursor", "kimi", "pi-agent", "opencode", "qwen"), externalAgents.map { it.first })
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
        assertFalse(mac.copy(kind = "cloud").canManageExternalAgents())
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

    @Test fun nativeModelsRequireExplicitResetOfWithdrawnThinking() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "preview")
        suspend fun mac() = repo.load().nodes.single { it.node_id == "demo-mac" }
        for (engine in listOf("copilot", "cursor", "kimi")) {
            repo.toggleAgent(mac(), engine, true)
            val node = mac()
            val agent = requireNotNull(node.externalAgent(engine))
            val catalog = agentCatalog(node, agent)
            val model = if (engine == "kimi") "default" else "auto"
            assertEquals(model, effectiveModel(catalog, agent.model))
            assertEquals("high", effectiveThinking(catalog, model, "high"))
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
        val bot = Bot.from(json("kind" to "member", "id" to "b", "name" to "Bot", "last_engine" to "agy", "last_node_id" to "d"))
        assertEquals("agy", bot.last_engine)
        assertEquals("d", bot.last_node_id)
        val oldBot = Bot.from(json("kind" to "member", "id" to "b"))
        assertNull(oldBot.last_engine)
        assertNull(oldBot.last_node_id)
        val worker = json("id" to "w", "bot_id" to "b", "task" to "Task", "status" to "queued", "node_id" to "d",
            "engine" to "agy", "model" to "runner/model", "thinking" to "minimal").decode<Worker>()
        assertEquals("runner/model", worker.model)
        assertEquals("minimal", worker.thinking)
        assertNull(json("id" to "w").decode<Worker>().model)
        assertNull(json("id" to "w", "thinking" to null).decode<Worker>().thinking)
    }

    @Test fun declaredThinkingIsModelLocalAndUnknownLabelsRemainDistinct() {
        val levels = listOf("medium", "low", "high", "xhigh", "max", "ultra", "persistent", "new_v1", "new_v2")
        val invalid = listOf("x y", "-flag", "upperCase", "x\n", "é", "a".repeat(33))
        val models = listOf(ModelCapability("first", supported_thinking_levels = levels + invalid + levels),
            ModelCapability("second", supported_thinking_levels = (0..32).map { "x" + it }))
        val catalog = AgentModelCatalog(models.map { it.id }, "first", models, "medium")
        assertEquals(levels, supportedThinking(catalog, "first", true).map { it.first })
        assertEquals(32, supportedThinking(catalog, "second", true).size)
        assertEquals(listOf("超高", "持续", "new_v1", "new_v2"), levels.takeLast(4).map { thinkingLabel(it, false) })
        assertTrue(validAgentSelection(catalog, "first", "persistent"))
        assertFalse(validAgentSelection(catalog, "second", "persistent"))
        assertFalse(validAgentSelection(catalog, "second", "x32"))
        invalid.forEach { assertFalse(validAgentSelection(catalog, "first", it)) }
        assertEquals("retired", effectiveThinking(catalog, "first", "retired"))
    }

    @Test fun staleApprovalRequiresNewCardBeforeLaunching() = runBlocking {
        val repo = Repository(RecordingEndpoint(), "preview")
        val mac = repo.load().nodes.single { it.node_id == "demo-mac" }
        val session = repo.createConversation("bot-1")
        repo.chat("bot-1", "Run a check", session.id, true, selectedAgent(repo.load().agents, "demo-mac:codex"))
        val old = repo.conversationMessages(session.id).last()
        assertEquals("codex", old.execution_route?.engine)
        repo.configureAgent(mac, requireNotNull(mac.externalAgent("codex")), "gpt-5.4", "xhigh")
        val count = repo.load().workers.size
        val retry = repo.confirmExecution(session.id, old, ExecutionConfirmation(mac.node_id))
        assertEquals("xhigh", retry?.thinking)
        assertEquals(count, repo.load().workers.size)
        val refreshed = repo.conversationMessages(session.id)
        assertEquals("expired", refreshed.single { it.id == old.id }.card_status)
        assertNotEquals(old.id, refreshed.last().id)
        assertNull(repo.confirmExecution(session.id, refreshed.last(), ExecutionConfirmation(mac.node_id)))
        assertEquals(count + 1, repo.load().workers.size)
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
        assertNull(current().readyWorkerEngine)
        repo.setDefaultWorker(current(), "agy")
        val agy = current().agents.first { it.engine == "agy" }
        repo.saveAgent(node.node_id, agy.copy(enabled = false))
        node = current()
        assertEquals("agy", node.default_worker_engine)
        assertNull(node.readyWorkerEngine)
        assertFalse(node.defaultWorkerCandidates.any { it.engine == "agy" })
        assertTrue(runCatching { repo.setDefaultWorker(node, "agy") }.isFailure)
        repo.saveAgent(node.node_id, NodeAgent(engine = "claude", name = "Claude", model = "m", thinking = "low"))
        assertFalse(requireNotNull(endpoint.lastWrite().body).has("command"))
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

    @Test fun cloudProjectionRejectsDeviceWritesBeforeAnyRequest() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        val cloud = repo.load().nodes.single { it.node_id == "demo-mac" }.copy(
            node_id = "managed", device_type = "cloud", kind = "cloud",
            agent_probes = listOf(AgentProbe("codex", true, true, models = listOf(ModelCapability("codex/standard", is_default = true))),
                AgentProbe("agy", true, true, models = listOf(
                    ModelCapability("gemini-3", is_default = true, supported_thinking_levels = listOf("low", "high")),
                    ModelCapability("claude-sonnet-4.6", supported_thinking_levels = listOf("medium", "high"))))))
        val codex = cloud.agents.single { it.engine == "codex" }
        val agy = cloud.agents.single { it.engine == "agy" }
        assertEquals(listOf("codex", "agy"), cloud.detailAgents.map { it.engine })
        assertEquals(listOf(codex, agy), cloud.defaultWorkerCandidates)
        assertTrue(cloud.copy(agents = cloud.agents.map { it.copy(enabled = false) }).defaultWorkerCandidates.isEmpty())
        assertFalse(cloud.canManageExternalAgents())
        assertTrue(runCatching { repo.setDefaultWorker(cloud, "gemini") }.isFailure)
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
        endpoint.calls.clear()
        assertTrue(runCatching { repo.configureAgent(cloud, agy, "claude-sonnet-4.6", "medium") }.isFailure)
        assertTrue(runCatching { repo.saveAgent("cloud", agy) }.isFailure)
        assertTrue(runCatching { repo.deleteAgent("cloud", agy) }.isFailure)
        assertTrue(runCatching { repo.toggleAgent(cloud, "agy", false) }.isFailure)
        assertTrue(runCatching { repo.setDefaultWorker(cloud, null) }.isFailure)
        assertTrue(runCatching { repo.setDefaultWorker(cloud, "agy") }.isFailure)
        assertTrue(runCatching { repo.manageCLI(cloud, "agy", "install") }.isFailure)
        assertTrue(runCatching { repo.probeAgents(cloud) }.isFailure)
        assertTrue(runCatching { repo.updateClient(cloud) }.isFailure)
        assertTrue(endpoint.calls.isEmpty())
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
        assertEquals("codex", route.engine)
        assertNull(route.model)
        assertNull(route.thinking)
        val refreshed = repo.load().sessions.single { it.id == session.id }
        assertTrue(refreshed.needsYou)
        assertEquals("expired", refreshed.messages.single { it.id == message.id }.card_status)
        assertEquals(message.decisionTaskId, refreshed.messages.last().decisionTaskId)
        assertNotEquals(message.id, refreshed.messages.last().id)
        repo.saveAgent(mac.node_id, codex.copy(model = "external/model", thinking = "off"))
        repo.setDefaultWorker(repo.load().nodes.single { it.node_id == mac.node_id }, "codex")
        val retry = repo.confirmExecution(session.id, repo.conversationMessages(session.id).last(), ExecutionConfirmation("demo-mac"))
        assertEquals("ready", retry?.status)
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
        assertEquals("codex", route.engine)
    }
}
