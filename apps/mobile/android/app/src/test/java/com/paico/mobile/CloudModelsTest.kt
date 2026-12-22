package com.paico.mobile

import com.google.gson.JsonNull
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class CloudModelsTest {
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

    @Test fun directoryDistinguishesSameNamesAndDropsFailedOrStaleResponses() = runBlocking {
        val reads = mutableListOf<String>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonObject {
                reads += path
                val id = path.substringAfter("account_id=").substringBefore("&")
                return json("id" to if (id == "other") "wrong" else id, "models" to listOf(json("id" to "shared")))
            }
        }, "fixture")
        val accounts = listOf("key_a", "key_b", "other").map { CloudAccount(it, "google", "ready", "Studio") }
        val listing = repo.directory(accounts, refresh = true)
        assertTrue(listing.incomplete)
        assertEquals(listOf("shared · Studio 1", "shared · Studio 2"), listing.options.map { it.label(listing.options) })
        assertEquals("key_b", listing.options.single { it.matches(CloudSelection("key_b", "shared")) }.account.id)
        assertEquals(accounts.map { "/api/v1/cloud/agents?account_id=${it.id}&refresh=1" }, reads)
        repo.directory(accounts, refresh = false)
        assertEquals(6, reads.size)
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
