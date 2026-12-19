package com.paico.mobile

import com.google.gson.JsonNull
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.async
import org.junit.Assert.*
import org.junit.Test

class CloudModelsTest {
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
}
