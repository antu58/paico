package com.skiff.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class AgentConfigurationTest {
    @Test fun nodeDetailsOnlyShowBuiltinOrEnabledAgentsWhileManagementCanReenable() = runBlocking {
        val repository = Repository(PreviewEndpoint(true), "preview")
        suspend fun current() = repository.load().nodes.single { it.node_id == "demo-mac" }
        val initial = current()
        val codex = initial.agents.single { it.engine == "codex" }
        assertTrue(initial.detailAgents.contains(codex))
        repository.toggleAgent(initial, "codex", false)
        val disabled = current()
        assertFalse(disabled.detailAgents.any { it.engine == "codex" })
        assertFalse(disabled.agents.single { it.id == codex.id }.enabled)
        assertTrue(disabled.detailAgents.any(disabled::isBuiltin))
        assertTrue(disabled.detailAgents.any { it.engine == "agy" && !it.ready })
        assertEquals(AgentAvailability.Available, disabled.agentAvailability("codex"))
        repository.toggleAgent(disabled, "codex", true)
        assertTrue(current().detailAgents.any { it.engine == "codex" && it.enabled })
        val builtinDisabled = initial.copy(agents = initial.agents.map { it.copy(enabled = false) })
        assertEquals(listOf("pi"), builtinDisabled.detailAgents.map { it.engine })
        val cloud = Node("cloud", "Cloud", true, listOf("pi"), agents = listOf(
            NodeAgent(engine = "pi", enabled = false), NodeAgent(engine = "codex", enabled = false)))
        assertEquals(listOf("pi"), cloud.detailAgents.map { it.engine })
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
        assertTrue(runCatching { repo.toggleAgent(mac, "claude", true) }.isFailure)
        repo.toggleAgent(mac, "codex", false)
        assertEquals(Call("/api/v1/nodes/demo-mac/agents/codex", "PATCH", json("enabled" to false)), endpoint.lastWrite())
        assertFalse(node("demo-mac").detailAgents.any { it.engine == "codex" })
        repo.toggleAgent(node("demo-mac"), "codex", true)
        assertEquals(Call("/api/v1/nodes/demo-mac/agents", "POST", json("engine" to "codex", "enabled" to true)), endpoint.lastWrite())
        assertTrue(node("demo-mac").detailAgents.any { it.engine == "codex" })
        assertTrue(runCatching { repo.toggleAgent(node("demo-mac"), "pi", true) }.isFailure)
        assertTrue(node("demo-mac").agents.any { it.engine == "pi" && it.builtIn })
        repo.deleteAgent(mac.node_id, mac.externalAgent("codex")!!)
        repo.toggleAgent(node("demo-mac"), "codex", true)
        assertTrue(node("demo-mac").detailAgents.any { it.engine == "codex" && it.ready })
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
        val bot = Bot.from(json("id" to "b", "name" to "Bot", "default_engine" to null,
            "last_engine" to "agy", "last_node_id" to "d", "worker_model" to "custom/model", "worker_thinking" to "max"))
        assertEquals("", bot.default_engine)
        assertEquals("agy", bot.last_engine)
        assertEquals("d", bot.last_node_id)
        assertEquals("custom/model", bot.worker_model)
        assertEquals("max", bot.worker_thinking)
        val oldBot = Bot.from(json("id" to "b"))
        assertEquals("", oldBot.default_engine)
        assertEquals("", oldBot.worker_model)
        assertEquals("", oldBot.worker_thinking)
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
        val builtin = node.agents.first { it.builtIn }
        assertEquals(listOf("codex", "agy"), node.defaultWorkerCandidates.map { it.engine })
        assertTrue(runCatching { repo.setDefaultWorker(node, builtin.engine) }.isFailure)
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

    @Test fun managedCatalogAndBuiltinPatchesAreStrictForBothDesktopAndCloud() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        val catalog = repo.managedModels()
        assertEquals("/api/v1/llm/v1/models", endpoint.calls.last().path)
        assertEquals("preview/default", catalog.defaultModel)
        assertEquals(listOf("preview/default", "preview/alternative"), catalog.ids)
        assertEquals(listOf("preview/default", "preview/alternative"), managedModelOptions(catalog, false).map { it.first })
        assertEquals("preview/default", managedModelOptions(catalog, true).first().second)
        for (node in repo.load().nodes.filter { it.node_id in setOf("demo-mac", "cloud") }) {
            val agent = node.agents.single { node.isBuiltin(it) }
            repo.saveAgent(node.node_id, agent.copy(name = "not sent", command = "not sent", enabled = false,
                model = "preview/alternative", thinking = "max"))
            assertEquals(Call("/api/v1/nodes/${node.node_id}/agents/${agent.id}", "PATCH",
                json("model" to "preview/alternative", "thinking" to "max")), endpoint.lastWrite())
            val updated = repo.load().nodes.single { it.node_id == node.node_id }.agents.single { it.id == agent.id }
            assertEquals(agent.name, updated.name)
            assertEquals(agent.engine, updated.engine)
            assertTrue(updated.enabled)
            assertEquals(agent.command, updated.command)
            assertEquals("preview/alternative", updated.model)
            assertEquals("max", updated.thinking)
            repo.saveAgent(node.node_id, updated.copy(model = "", thinking = ""))
            assertEquals(json("model" to "", "thinking" to ""), endpoint.lastWrite().body)
            assertTrue(runCatching { repo.deleteAgent(node.node_id, agent) }.isFailure)
        }
        val manual = NodeAgent(name = "Claude", engine = "claude", command = "description", model = "external/model", thinking = "xhigh")
        repo.saveAgent("demo-mac", manual)
        assertEquals(Call("/api/v1/nodes/demo-mac/agents", "POST", json("name" to "Claude", "engine" to "claude",
            "command" to "description", "enabled" to true, "model" to "external/model", "thinking" to "xhigh")), endpoint.lastWrite())
        val saved = repo.load().nodes.single { it.node_id == "demo-mac" }.agents.single { it.engine == "claude" }
        repo.saveAgent("demo-mac", saved.copy(model = "", thinking = "off"))
        assertEquals("PATCH", endpoint.lastWrite().method)
        assertEquals("", endpoint.lastWrite().body!!.str("model"))
        assertEquals("off", endpoint.lastWrite().body!!.str("thinking"))
        assertEquals(listOf("off", "minimal", "low", "medium", "high", "xhigh", "max"), thinkingOptions(true).map { it.first })
    }

    @Test fun cloudExternalAgentsHaveIndependentPreferencesAndCannotBeManaged() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        suspend fun current() = repo.load().nodes.single { it.isCloud }
        val cloud = current()
        val builtin = cloud.agents.single(cloud::isBuiltin)
        val agy = cloud.agents.single { it.engine == "agy" }
        assertEquals(listOf("pi", "agy"), cloud.detailAgents.map { it.engine })
        assertEquals(listOf(agy), cloud.defaultWorkerCandidates)
        // Legacy servers can omit is_builtin on the cloud Pi; it is still the built-in.
        assertEquals(listOf(agy), cloud.copy(agents = listOf(builtin.copy(is_builtin = false), agy)).defaultWorkerCandidates)
        assertTrue(cloud.copy(agents = listOf(builtin, agy.copy(enabled = false))).defaultWorkerCandidates.isEmpty())
        assertFalse(cloud.canManageExternalAgents())
        assertTrue(runCatching { repo.setDefaultWorker(cloud, "pi") }.isFailure)
        repo.setDefaultWorker(cloud, "agy")
        assertEquals(Call("/api/v1/nodes/cloud", "PATCH", json("default_worker_engine" to "agy")), endpoint.lastWrite())
        assertEquals("agy", current().default_worker_engine)
        val managed = repo.managedModels()
        assertEquals(managed, agentCatalog(cloud, builtin, managed))
        val external = agentCatalog(cloud, agy, managed)
        assertEquals(listOf("gemini-3", "claude-sonnet-4.6"), external!!.ids)
        assertEquals("gemini-3", effectiveModel(external, null))
        assertEquals(listOf("low", "high"), supportedThinking(external, "gemini-3", true).map { it.first })
        assertEquals(listOf("medium", "high"), supportedThinking(external, "claude-sonnet-4.6", true).map { it.first })
        for (engine in listOf("codex", "claude", "agy", "zcode")) {
            val capability = ModelCapability("$engine-model", supported_thinking_levels = listOf("high"))
            val node = cloud.copy(agent_probes = listOf(AgentProbe(engine, true, true, models = listOf(capability))))
            assertEquals(listOf(capability), agentCatalog(node, NodeAgent(engine = engine), managed)!!.models)
            assertNull(agentCatalog(cloud.copy(agent_probes = emptyList()), NodeAgent(engine = engine), managed))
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
        assertEquals(listOf("pi", "agy"), current().detailAgents.map { it.engine })
    }

    @Test fun managedCatalogOnlyConsumesPublicIdsAndDefault() = runBlocking {
        val repo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                assertEquals("/api/v1/llm/v1/models", path)
                return json("data" to listOf(json("id" to "provider/model", "owned_by" to "Provider", "metadata" to "ignored"),
                    json("id" to "provider/model"), json("id" to ""), json("name" to "missing id")),
                    "default_model" to "provider/model")
            }
        }, "test")
        assertEquals(ManagedModels(listOf("provider/model"), "provider/model", listOf(ModelCapability("provider/model"))), repo.managedModels())
    }

    @Test fun memberPatchExcludesWorkerOverridesAndExecutionMemory() = runBlocking {
        val endpoint = RecordingEndpoint()
        val repo = Repository(endpoint, "test@preview")
        val member = repo.load().bots.single { it.id == "bot-1" }
        repo.saveBot(member.copy(name = "New name", summary = "Updated intro", default_engine = "codex",
            default_node_id = "demo-mac", worker_model = "external/model", worker_thinking = "off",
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
        val builtin = mac.agents.first { it.builtIn }
        repo.saveAgent(mac.node_id, builtin.copy(model = "preview/default", thinking = "low"))
        val session = repo.createConversation("bot-1")
        repo.chat("bot-1", "Review release notes", session.id, execute = true)
        val choice = repo.conversationMessages(session.id).last().execution_route!!
        assertEquals("select_node", choice.status)
        assertTrue(choice.options!!.none { it.id in setOf("demo-ios", "browser-preview") })
        val picked = ExecutionConfirmation("demo-mac", engine = "agy", model = "not-sent", thinking = "max")
        val route = repo.confirmExecution(session.id, picked)!!
        assertEquals(Call("/api/v1/sessions/${session.id}/execution", "POST",
            json("confirm" to true, "node_id" to "demo-mac")), endpoint.lastWrite())
        assertEquals("agent_unavailable", route.status)
        assertEquals("pi", route.engine)
        assertEquals("preview/default", route.model)
        assertEquals("low", route.thinking)
        val optimistic = SessionBook(listOf(session)).executionQuestion(session.id, route).sessions.single()
        assertTrue(optimistic.needsYou)
        assertEquals(route, optimistic.messages.last().execution_route)
        val codex = mac.agents.single { it.engine == "codex" }
        repo.saveAgent(mac.node_id, codex.copy(model = "external/model", thinking = "off"))
        repo.setDefaultWorker(repo.load().nodes.single { it.node_id == mac.node_id }, "codex")
        assertNull(repo.confirmExecution(session.id, ExecutionConfirmation("demo-mac")))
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
        assertEquals("pi", route.engine)
    }

    @Test fun usageIsOptionalReadOnlyAndUsesLongCountsAndLocalizedErrors() = runBlocking {
        val usage = json("subject" to "s", "user_id" to "u", "llm_usage" to json("today_tokens" to 3_000_000_000L,
            "month_tokens" to 4_000_000_000L, "daily_token_limit" to null, "monthly_token_limit" to 6_000_000_000L, "enabled" to false))
            .decode<Account>().llm_usage!!
        assertEquals(3_000_000_000L, usage.today_tokens)
        assertEquals(4_000_000_000L, usage.month_tokens)
        assertNull(usage.daily_token_limit)
        assertEquals(6_000_000_000L, usage.monthly_token_limit)
        assertFalse(usage.enabled)
        assertNull(json("subject" to "s", "user_id" to "u").decode<Account>().llm_usage)
        assertNull(json("subject" to "s", "llm_usage" to null).decode<Account>().llm_usage)
        assertNotNull(Repository(PreviewEndpoint(true), "v").load().account!!.llm_usage)
        val disabled = ApiFailure(403, json("code" to "LLM_ACCESS_DISABLED"))
        assertEquals("云端托管模型访问已禁用，请联系管理员。", llmFailureText(disabled, false))
        assertEquals("Cloud-managed model access is disabled. Contact your administrator.", llmFailureText(disabled, true))
        val quota = ApiFailure(429, json("code" to "LLM_TOKEN_QUOTA_EXCEEDED", "window" to "daily", "used_tokens" to 12, "limit_tokens" to 10))
        assertEquals("云端托管模型今日 Token 用量已达上限。 (12 / 10)", llmFailureText(quota, false))
        assertEquals("Daily cloud-managed model token quota reached. (12 / 10)", llmFailureText(quota, true))
        val delegate = PreviewEndpoint(true)
        var tokens: Long? = 14
        val refreshing = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement =
                if (path == "/api/me") json("subject" to "s", "user_id" to "u",
                    "llm_usage" to tokens?.let { LlmUsage(it, it, enabled = true) })
                else delegate.request(path, method, body)
        }, "test")
        assertEquals(14L, refreshing.load().account!!.llm_usage!!.today_tokens)
        tokens = 22
        assertEquals(22L, refreshing.load().account!!.llm_usage!!.today_tokens)
        tokens = null
        assertNull(refreshing.load().account!!.llm_usage)
    }

    @Test fun builtinStatusNeverShowsCredentialInstructionsAndRespectsNodePresence() {
        val agent = NodeAgent(engine = "builtin_pi", is_builtin = true, ready = true)
        val node = Node("desktop", "Desktop", true, listOf("builtin_pi"))
        assertEquals("Default · Ready", builtinAgentStatus(node, agent, true))
        assertEquals("默认 · 已就绪", builtinAgentStatus(node, agent, false))
        assertEquals("Default · Offline", builtinAgentStatus(node.copy(online = false), agent, true))
        assertEquals("默认 · 离线", builtinAgentStatus(node.copy(online = false), agent, false))
        assertEquals("Default · Unavailable", builtinAgentStatus(node, agent.copy(ready = false), true))
        assertEquals("默认 · 暂不可用", builtinAgentStatus(node, agent.copy(ready = false), false))
    }
}
