package com.paico.mobile

import com.google.gson.JsonNull
import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.async
import kotlinx.coroutines.yield
import org.junit.Assert.*
import org.junit.Test
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer

class CloudModelsTest {
    @Test fun personalQuota660() {
        val account = CloudAccount.from(com.google.gson.JsonParser.parseString(
            """{"id":"oauth_openai-codex","provider":"openai-codex","status":"ready","quota":{"windows":[{"name":"5小时窗口","used_percent":22},{"name":"7天窗口","used_percent":0,"resets_at":"2020-01-01T00:00:00Z"}]}}"""
        ).asJsonObject)
        assertEquals(listOf(78.0), account.quota?.remainingWindows(true, java.time.Instant.now())?.map { it.remaining })
    }

    private fun newRepo(mode: CloudPreviewMode) = Repository(PreviewEndpoint(true, cloudMode = mode), "preview@example.invalid")

    @Test fun directoryCoalescesPerRevisionAndExpires() = runBlocking {
        var clock = 0L
        var reads = 0
        val fixture = PreviewEndpoint(true, cloudMode = CloudPreviewMode.Managed)
        fixture.modelResponse = { reads++; kotlinx.coroutines.yield(); null }
        val repo = Repository(fixture, "preview@example.invalid")
        val cache = CloudDirectory(this) { clock }
        val key = repo.cloudAgents().accounts.first { it.ready }.directoryKey
        val first = async { cache.models(repo, key) }
        val second = async { cache.models(repo, key) }
        assertEquals(first.await(), second.await())
        cache.models(repo, key)
        assertEquals(1, reads)
        assertNull(cache.snapshot(key.copy(revision = "new")))
        clock = 60_000
        assertFalse(cache.fresh(requireNotNull(cache.snapshot(key))))
        cache.models(repo, key)
        assertEquals(2, reads)
        clock += 300_000
        assertNull(cache.snapshot(key))
        cache.reset()
    }

    @Test fun workspaceProjectionKeepsAbsentCloudSetupAndClearsExplicitNull() = runBlocking {
        val initial = newRepo(CloudPreviewMode.Onboarding).load()
        val setup = requireNotNull(initial.cloudSetup)
        assertTrue(setup.needsSetup)
        assertEquals(setup, mergeWorkspace(initial, json("cursor" to "next")).cloudSetup)
        val cleared = mergeWorkspace(initial, JsonObject().apply { add("cloud_setup", JsonNull.INSTANCE) })
        assertNull(cleared.cloudSetup)
        assertNull(mergeWorkspace(initial, json(), full = true).cloudSetup)
    }

    @Test fun loginMethodsPendingCancellationAndTerminalSecrets() = runBlocking {
        val repo = newRepo(CloudPreviewMode.Onboarding)
        assertEquals(listOf("ChatGPT", "Claude", "GitHub Copilot", "Kimi Code", "xAI", "OpenRouter", "Google"),
            repo.cloudAgents().accounts.map { it.title })
        val device = repo.startCloudLogin("oauth_openai-codex", "device_code")
        assertNotNull(device.deviceCode)
        assertFalse(device.toString().contains(device.deviceCode!!))
        assertNull(repo.cancelCloudLogin(device.id).deviceCode)
        val code = repo.startCloudLogin("oauth_anthropic", "copy_code")
        assertEquals(CloudLoginSession.Flow.CopyCode, code.flow)
        val completed = repo.submitCloudCallback(code.id, "fixture#state")
        assertNull(completed.authUrl)
        assertEquals(CloudLoginSession.Status.Completed, completed.status)
        assertTrue(repo.load().cloudSetup!!.needsSetup)
        assertTrue(repo.cloudModels("oauth_anthropic").last().thinking.isEmpty())
    }

    @Test fun keyOnlyAndGoogleAreIndependent() = runBlocking {
        val repo = newRepo(CloudPreviewMode.Onboarding)
        val first = repo.saveKey(null, json("name" to "first", "provider" to "google", "model" to "one", "api_key" to "synthetic")).str("id")
        val second = repo.saveKey(null, json("name" to "other", "provider" to "google", "model" to "one", "api_key" to "synthetic")).str("id")
        assertNotEquals(first, second)
        assertTrue(repo.chatResources().accounts.none { it.title.contains("synthetic") })
        repo.saveCloud(CloudSelection(first, "one"))
        assertNull(repo.cloudAgents().exec)
        repo.saveCloud(CloudSelection(second, "one"), exec = true)
        assertEquals(second, repo.cloudAgents().exec?.account_id)
        assertEquals(first, repo.cloudAgents().chat?.account_id)
        assertFalse(repo.load().cloudSetup!!.needsSetup)
        repo.testKey(first)
        repo.saveKey(first, json("name" to "new"))
        assertEquals("new", repo.cloudAgents().accounts.first { it.id == first }.name)
        try { repo.removeCloudAgent(first, null); fail() } catch (e: CloudFailure) { assertEquals(CloudCode.ConfirmLast, e.code) }
        try { repo.removeCloudAgent(first, "stale"); fail() } catch (_: CloudFailure) {}
        repo.removeCloudAgent(first, "preview")
        assertTrue(repo.load().cloudSetup!!.needsSetup)
        assertEquals(first, repo.cloudAgents().chat?.account_id)
    }

    @Test fun patchBodiesOmitExecutionAndClearOverridesWithNull() = runBlocking {
        val requests = mutableListOf<Pair<String, JsonObject?>>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                assertEquals("PATCH", method)
                requests += path to body
                return json()
            }
        }, "fixture")
        repo.saveCloud(CloudSelection("oauth_google", "one"))
        repo.saveCloud(null, bot = "bot")
        repo.saveCloud(null, session = "chat")
        assertEquals(listOf("/api/v1/cloud/preferences" to json("chat" to json("account_id" to "oauth_google", "model" to "one")),
            "/api/v1/bots/bot" to json("chat" to null), "/api/v1/sessions/chat/state" to json("chat" to null)), requests)
    }

    @Test fun cloudErrorsUseOnlyDedicatedCodeNotBackendText() {
        assertEquals(CloudCode.SetupRequired, CloudCode.from(ApiFailure(409, json("code" to "CLOUD_AGENT_SETUP_REQUIRED", "error" to "ignored"))))
        assertNull(CloudCode.from(ApiFailure(409, json("error" to "LAST_CLOUD_AGENT_CONFIRM_REQUIRED"))))
    }

    @Test fun onlyBoundAccountsAndExplicitMethods() {
        fun account(status: String, added: Boolean = false) = CloudAccount.from(json(
            "provider" to "openai-codex", "id" to "oauth_openai-codex", "status" to status, "added" to added,
            "methods" to listOf("browser", "unknown", "device_code")))
        assertFalse(account("disconnected").linked)
        assertFalse(account("unavailable").linked)
        assertTrue(account("unavailable", true).linked)
        assertTrue(account("reauth").linked)
        assertTrue(account("ready").linked)
        assertEquals(listOf("device_code", "browser"), account("ready").loginMethods)
    }

    @Test fun closingBeforeLoginStartsCancelsLateSession() = runBlocking {
        val preview = PreviewEndpoint(true, cloudMode = CloudPreviewMode.Onboarding)
        val gate = CompletableDeferred<Unit>()
        var canceled = false
        val repo = Repository(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                if (path.endsWith("/start")) gate.await()
                if (path.endsWith("/cancel")) canceled = true
                return preview.request(path, method, body).asJsonObject
            }
        }, "fixture")
        val state = CloudLoginState(repo, this) { true }
        state.start("oauth_google", "browser", { fail() }, { fail() }, { fail() })
        yield()
        state.close()
        gate.complete(Unit)
        yield()
        assertTrue(canceled)
        assertNull(state.session)
    }

    @Test fun staleDevicePollCannotCompleteReplacementOrCanceledLogin() = runBlocking {
        val preview = PreviewEndpoint(true, cloudMode = CloudPreviewMode.Onboarding)
        val gate = CompletableDeferred<Unit>()
        var starts = 0
        val repo = Repository(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                if (path.endsWith("/start")) starts++
                if (method == "GET") {
                    gate.await()
                    return json("session_id" to path.substringAfterLast('/'), "status" to "completed",
                        "expires_at" to java.time.Instant.now().plusSeconds(20).toString())
                }
                return preview.request(path, method, body).asJsonObject
            }
        }, "fixture")
        val state = CloudLoginState(repo, this) { true }
        fun start() = state.start("oauth_openai-codex", "device_code", { state.accept(it) { fail() } }, { fail() }, { fail() })
        fun poll() = launch(start = CoroutineStart.UNDISPATCHED) {
            state.poll({ state.accept(it) { fail() } }, { fail() }, { fail() })
        }
        start(); start(); yield()
        assertEquals(1, starts)
        poll().cancelAndJoin()
        val pending = poll()
        state.reset()
        start(); yield()
        val replacement = state.session!!
        gate.complete(Unit)
        pending.join()
        assertSame(replacement, state.session)
        state.close()
        state.accept(CloudLoginSession(replacement.id, CloudLoginSession.Status.Completed, replacement.expiresAt)) { fail() }
        assertNull(state.session)
    }

    @Test fun resumedPollShowsPersistentFailureAndRecoversAfterRetry() = runBlocking {
        val preview = PreviewEndpoint(true, cloudMode = CloudPreviewMode.Onboarding)
        var failures = 2
        val repo = Repository(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                if (method == "GET" && failures-- > 0) throw java.io.IOException()
                return preview.request(path, method, body).asJsonObject
            }
        }, "fixture")
        val state = CloudLoginState(repo, this) { true }
        val session = repo.startCloudLogin("oauth_google", "browser")
        state.accept(session) { fail() }
        suspend fun resume() {
            launch(start = CoroutineStart.UNDISPATCHED) {
                state.poll({ state.accept(it) { fail() } }, { fail() }, { fail() })
            }.cancelAndJoin()
        }
        resume() // Starts with a delay. Foreground resumes check immediately.
        repeat(2) { resume() }
        assertEquals(CloudLoginState.Issue.Poll, state.issue)
        resume()
        assertNull(state.issue)
        assertEquals(session.id, state.session?.pendingId)
        state.close()
    }

    @Test fun discoverUsesConfirmedTargetAndNeverReplays() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val gateway = Gateway(server.url("/").toString())
            val auth = AuthClient(gateway, object : SessionStore {
                override fun read() = TokenSession("synthetic", "test@example.invalid", System.currentTimeMillis() + 600_000,
                    gateway.transport, gateway.clientId)
                override fun write(session: TokenSession) {}
                override fun clear() {}
            })
            assertNotNull(auth.restore())
            val repo = Repository(auth, "fixture")
            val url = "https://api.example.invalid/v1"
            val saved = CloudAccount("key_one", "openai-completions", "ready", emptyList(), base_url = url, revision = "version")
            assertTrue(runCatching { repo.discoverModels(saved, "$url/other", "") }.exceptionOrNull() is IllegalArgumentException)
            assertTrue(runCatching { repo.discoverModels(saved.copy(status = "disabled"), url, "") }.exceptionOrNull() is IllegalArgumentException)
            assertEquals(0, server.requestCount)
            server.enqueue(MockResponse().setResponseCode(307).setHeader("Location", "/unexpected"))
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
            server.enqueue(MockResponse().setBody("""{"models":[{"id":"one"},{"id":"two"}]}"""))
            repeat(2) {
                val error = runCatching { repo.discoverModels(null, url, "synthetic") }.exceptionOrNull()
                assertEquals(CloudCode.Unavailable, CloudCode.from(requireNotNull(error)))
                assertEquals(it + 1, server.requestCount)
                val request = server.takeRequest()
                assertEquals("POST", request.method)
                assertEquals("/api/v1/cloud/agents/discover", request.path)
                assertEquals("no-store", request.getHeader("Cache-Control"))
                assertTrue(request.body.readUtf8().contains("synthetic"))
            }
            assertEquals(listOf("one", "two"), repo.discoverModels(saved, url, ""))
            val edit = com.google.gson.JsonParser.parseString(server.takeRequest().body.readUtf8()).asJsonObject
            assertEquals("version", edit.str("revision"))
            assertEquals(saved.id, edit.str("account_id"))
            assertEquals(url, edit.str("base_url"))
            assertFalse(edit.has("api_key"))
        }
    }
}
