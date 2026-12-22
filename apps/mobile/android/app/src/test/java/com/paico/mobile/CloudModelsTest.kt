package com.paico.mobile

import com.google.gson.JsonNull
import com.google.gson.JsonObject
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class CloudModelsTest {
    @Test fun executionSourceActions698() = runBlocking {
        val preview = PreviewEndpoint(true, cloudMode = CloudPreviewMode.Pool)
        val writes = mutableListOf<JsonObject>()
        val repo = Repository(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                if (method == "GET") assertEquals("/api/v1/cloud/agents?view=execution", path)
                else {
                    assertEquals("PATCH", method)
                    assertEquals("/api/v1/cloud/preferences", path)
                    assertEquals(setOf("agent"), body!!.keySet())
                    writes.add(body.obj("agent")!!)
                }
                return preview.request(path, method, body)
            }
        }, "fixture@example.invalid")
        val malformed = CloudModel.from(json("id" to "demo", "thinking" to listOf("future-level"),
            "exec_thinking" to json("state" to "auto", "value" to "off")), false)
        assertFalse(malformed.known)
        val first = repo.executionAgents()
        val active = first.agents.drop(1).map { it.id }
        repo.updateExecutionAgent(first.change(active, active.first()))
        assertEquals(json("account_id" to "oauth_google", "enabled" to false, "next_default_id" to active.first()), writes.single())
        repo.updateExecutionAgent(CloudSelection("oauth_google", "gemini-fast").wire())
        assertFalse(writes.last().has("thinking"))
        assertFalse(repo.executionAgents().agents.first().enabled)
        repo.updateExecutionAgent(repo.executionAgents().change(active.take(1), active.first()))
        repo.updateExecutionAgent(repo.executionAgents().change(emptyList(), null))
        assertTrue(writes.last()["confirm_disable_all"].asBoolean)
        val off = repo.executionAgents()
        assertNull(off.primary)
        val withdrawn = json("agents" to listOf(json("id" to "a", "kind" to "api_key", "display_name" to "Studio",
            "model" to "demo", "thinking" to json("state" to "unsupported"), "status" to "ready",
            "is_default" to false, "enabled" to false)), "all_disabled" to false)
        assertFalse(ExecutionDirectory.from(withdrawn).agents.single().enabled)
        repo.updateExecutionAgent(off.change(listOf("oauth_google"), "oauth_google"))
        assertEquals(setOf("account_id", "enabled"), writes.last().keySet())
        assertEquals("oauth_google", repo.executionAgents().primary)
        assertTrue(runCatching { ExecutionDirectory.from(json("accounts" to emptyList<String>())) }.isFailure)
    }

    private fun newRepo(mode: CloudPreviewMode) = Repository(PreviewEndpoint(true, cloudMode = mode), "preview@example.invalid")

    @Test fun workspaceProjectionKeepsAbsentCloudSetupAndClearsExplicitNull() = runBlocking {
        val initial = newRepo(CloudPreviewMode.Empty).load()
        val setup = requireNotNull(initial.cloudSetup)
        assertEquals(0, setup.loggedInCount)
        assertEquals(setup, mergeWorkspace(initial, json("cursor" to "next")).cloudSetup)
        val cleared = mergeWorkspace(initial, JsonObject().apply { add("cloud_setup", JsonNull.INSTANCE) })
        assertNull(cleared.cloudSetup)
        assertNull(mergeWorkspace(initial, json(), full = true).cloudSetup)
    }

    @Test fun sharedProviders665() = runBlocking {
        val repo = newRepo(CloudPreviewMode.Pool)
        val chat = repo.cloudAgents().chat
        val exec = CloudSelection("key_studio", "shared", "high")
        repo.saveCloud(exec)
        assertEquals(exec, repo.cloudAgents().exec)
        assertEquals(chat, repo.cloudAgents().chat)
        assertFalse(repo.cloudAgents().execInherited)
        repo.saveCloud(null)
        assertTrue(repo.cloudAgents().execInherited)
        assertEquals(chat, repo.cloudAgents().exec)
        assertTrue(repo.cloudAgents().chatInherited)
        assertEquals(chat, repo.cloudAgents().chat)
        assertTrue(CloudCatalog.from(json("accounts" to listOf(json("id" to "private", "status" to "disabled")))).accounts.isEmpty())
    }

    @Test fun onlyExecutionOrPerPaiOverridesCanBeWritten() = runBlocking {
        val requests = mutableListOf<Pair<String, JsonObject?>>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                assertEquals("PATCH", method)
                requests += path to body
                return json()
            }
        }, "fixture")
        repo.saveCloud(CloudSelection("oauth_google", "one"))
        repo.saveCloud(CloudSelection("key_studio", "shared", "high"), bot = "bot")
        repo.saveCloud(null, bot = "bot")
        repo.saveCloud(null)
        assertEquals(listOf("/api/v1/cloud/preferences" to json("exec" to json("account_id" to "oauth_google", "model" to "one")),
            "/api/v1/bots/bot" to json("chat" to json("account_id" to "key_studio", "model" to "shared", "thinking" to "high")),
            "/api/v1/bots/bot" to json("chat" to null), "/api/v1/cloud/preferences" to json("exec" to null)), requests)
    }

    @Test fun directoryReadsOnlyChosenSourceAndUsesSafeLabels() = runBlocking {
        val reads = mutableListOf<String>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                reads += path
                if (path.contains("bot_id")) return json("catalog_revision" to "v2",
                    "accounts" to listOf("a", "b").map { json("id" to it, "status" to "ready", "name" to "ignored",
                        "provider" to "google", "kind" to "api_key", "display_name" to "Studio · $it") },
                    "effective_bot_chat" to json("status" to "ready", "source_kind" to "api_key",
                        "source_display_name" to "Studio · b", "account_id" to "b", "model" to "shared",
                        "thinking" to json("state" to "explicit", "value" to "off")))
                return json("id" to "b", "models" to listOf(json("id" to "shared")))
            }
        }, "fixture")
        val data = repo.cloudAgents("pai")
        assertEquals(listOf("Studio · a", "Studio · b"), data.accounts.map { it.displayName })
        assertEquals(data.accounts.last(), data.effective?.source)
        assertEquals("off", data.effective?.selection?.thinking)
        assertEquals("shared", repo.cloudModels("b", chat = true, refresh = true).single().id)
        assertTrue(runCatching { repo.cloudModels("a", chat = true) }.exceptionOrNull() is CloudFailure)
        assertEquals(listOf("/api/v1/cloud/agents?bot_id=pai", "/api/v1/cloud/agents?account_id=b&refresh=1",
            "/api/v1/cloud/agents?account_id=a"), reads)
    }

    @Test fun effortIsRequiredAndSpecificToSourceModelAndPurpose() {
        val row = json("id" to "shared", "thinking" to listOf("medium", "off", "low", "high"),
            "chat_thinking" to CloudThinking("auto", "high"), "exec_thinking" to CloudThinking("auto", "low"))
        val chat = CloudModel.from(row, true)
        val exec = CloudModel.from(row, false)
        val old = EffectiveModel("ready", CloudAccount("a", "api_key", "Studio"), "shared", CloudThinking("explicit", "off"), false)
        assertEquals("off", chat.choose("a", old).wire().str("thinking"))
        assertEquals("high", chat.choose("b", old).thinking)
        assertEquals("high", chat.choose("a", old.copy(model = "different")).thinking)
        assertEquals("low", exec.choose("b", null).thinking)
        for (state in listOf("provider_default", "unknown")) {
            val noDefault = chat.copy(thinking = CloudThinking(state, ""))
            assertFalse(noDefault.accepts(noDefault.choose("a", null)))
            assertEquals(state == "provider_default", noDefault.accepts(old.selection))
        }
        assertEquals("", chat.choose("a", old.copy(status = "invalid")).thinking)
        assertEquals("", chat.choose("a", old.copy(thinking = CloudThinking("explicit", "max"))).thinking)
        assertEquals("", chat.choose("a", old.copy(thinking = CloudThinking("provider_default", ""))).thinking)
        for (state in listOf(CloudThinking("unsupported", ""), CloudThinking("auto", "off"))) {
            val fixed = CloudModel("shared", emptyList(), state)
            val choice = fixed.choose("a", old)
            assertTrue(fixed.accepts(choice))
            assertFalse(choice.wire().has("thinking"))
            assertFalse(fixed.accepts(old.selection))
        }
    }

    @Test fun cacheCoalescesReadsIgnoresLateResultsAndExpiresFailures() = runBlocking {
        var time = 0L
        val slot = CloudRead<String> { time }
        val gate = CompletableDeferred<String>()
        val first = launch(start = CoroutineStart.UNDISPATCHED) { slot.read { gate.await() } }
        val joined = launch(start = CoroutineStart.UNDISPATCHED) { slot.read { fail(); "wrong" } }
        gate.complete("old")
        joinAll(first, joined)
        time = 59_999
        slot.read { fail(); "wrong" }
        assertEquals("old", slot.value)
        time++
        slot.read { throw java.io.IOException() }
        assertTrue(slot.failed && !slot.verified)
        assertEquals("old", slot.value)
        time = 300_000
        assertNull(slot.value)
        val delayed = CompletableDeferred<Unit>()
        val stale = launch { slot.read { withContext(NonCancellable) { delayed.await() }; "retired" } }
        yield(); yield()
        slot.invalidate()
        slot.read { "new" }
        delayed.complete(Unit)
        stale.join()
        assertEquals("new", slot.value)
    }

    @Test fun isolatedTargetsRevalidateAfterEventsAndRevisionChange() {
        val directory = CloudDirectory()
        val chat = directory.summary("pai")
        val exec = directory.summary(null)
        val catalog = directory.models(true, "a", "1")
        assertNotSame(chat, CloudDirectory().summary("pai"))
        assertNotSame(chat, directory.summary("another"))
        assertNotSame(catalog, directory.models(false, "a", "1"))
        assertNotSame(catalog, directory.models(true, "b", "1"))
        directory.invalidate("pai")
        assertEquals(1, chat.generation)
        assertEquals(0, exec.generation)
        assertSame(catalog, directory.models(true, "a", "1"))
        directory.invalidate()
        assertEquals(1, exec.generation)
        assertEquals(1, catalog.generation)
        assertNotSame(catalog, directory.models(true, "a", "2"))
    }

    @Test fun systemZoneChangesOnlyTimeZoneAndChecksOwner() = runBlocking {
        val writes = mutableListOf<JsonObject?>()
        var zone = "Europe/London"
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                assertEquals("/api/v1/me/profile", path)
                if (method == "PATCH") {
                    writes += body
                    zone = requireNotNull(body).str("preferred_timezone")
                }
                return json("user_id" to "owner", "preferred_locale" to "en-US", "preferred_timezone" to zone)
            }
        }, "fixture")
        listOf("", "+08:00", "Invalid/City").forEach { assertNull(repo.syncZone("owner", it) { true }) }
        var owner = true
        assertNull(repo.syncZone("owner", "Asia/Shanghai") { owner.also { owner = false } })
        assertNull(repo.syncZone("other", "Asia/Shanghai") { true })
        assertNull(repo.syncZone("owner", "Asia/Shanghai") { false })
        assertTrue(writes.isEmpty())
        repeat(2) { assertEquals("Asia/Shanghai", repo.syncZone("owner", "Asia/Shanghai") { true }?.preferred_timezone) }
        assertEquals(listOf(json("preferred_timezone" to "Asia/Shanghai")), writes)
    }

    @Test fun cloudErrorsUseOnlyDedicatedCodeNotBackendText() {
        assertEquals(CloudCode.SetupRequired, CloudCode.from(ApiFailure(409, json("code" to "CLOUD_AGENT_SETUP_REQUIRED", "error" to "ignored"))))
        assertNull(CloudCode.from(ApiFailure(409, json("error" to "LAST_CLOUD_AGENT_CONFIRM_REQUIRED"))))
    }

}
