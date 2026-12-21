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
        repo.saveCloud(exec, exec = true)
        assertEquals(exec, repo.cloudAgents().exec)
        assertEquals(chat, repo.cloudAgents().chat)
        repo.saveCloud(exec)
        assertFalse(repo.cloudAgents().chatInherited)
        repo.saveCloud(null)
        assertTrue(repo.cloudAgents().chatInherited)
        assertEquals(chat, repo.cloudAgents().chat)
        assertTrue(CloudCatalog.from(json("accounts" to listOf(json("id" to "private", "status" to "disabled")))).accounts.isEmpty())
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
        repo.saveCloud(null)
        assertEquals(listOf("/api/v1/cloud/preferences" to json("chat" to json("account_id" to "oauth_google", "model" to "one")),
            "/api/v1/bots/bot" to json("chat" to null), "/api/v1/cloud/preferences" to json("chat" to null)), requests)
    }

    @Test fun cloudErrorsUseOnlyDedicatedCodeNotBackendText() {
        assertEquals(CloudCode.SetupRequired, CloudCode.from(ApiFailure(409, json("code" to "CLOUD_AGENT_SETUP_REQUIRED", "error" to "ignored"))))
        assertNull(CloudCode.from(ApiFailure(409, json("error" to "LAST_CLOUD_AGENT_CONFIRM_REQUIRED"))))
    }

}
