package com.paico.mobile

import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test
import com.google.gson.JsonObject

class Stage3Test {
    @Test fun businessAndAccountRefreshUseSameRotatingCredentialWithoutMixingBearers() = runBlocking {
        val gateway = Gateway("https://fixture.example")
        val store = MemorySessionStore().apply {
            value = TokenSession("business", "a@b", System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId,
                "r0", System.currentTimeMillis() + 2_592_000_000)
        }
        val calls = mutableListOf<String>()
        val auth = AuthClient(gateway, store, Transport { path, _, body, headers ->
            when (path) {
                "/identity-api/oauth2/token" -> {
                    assertTrue(body!!.contains("refresh_token=r0"))
                    assertTrue(body.contains("scope=account%3Aread%20account%3Awrite"))
                    assertTrue(body.contains("api%2Fme"))
                    delay(30); calls += "account"
                    HttpReply(json("access_token" to "account", "refresh_token" to "r1", "expires_in" to 900))
                }
                "/oauth2/token" -> {
                    assertEquals("business", store.value!!.token)
                    assertTrue(body!!.contains("refresh_token=r1"))
                    assertTrue(body.contains("api%2Fskiff"))
                    calls += "business"
                    HttpReply(json("access_token" to "business2", "refresh_token" to "r2", "expires_in" to 900))
                }
                "/identity-api/api/me" -> {
                    assertEquals("Bearer account", headers["Authorization"])
                    HttpReply(json("name" to "Nick"))
                }
                "/api/me" -> {
                    assertEquals("Bearer business2", headers["Authorization"])
                    HttpReply(json())
                }
                else -> error(path)
            }
        })
        auth.restore()
        coroutineScope {
            val account = async(start = CoroutineStart.UNDISPATCHED) { auth.accountRequest("/api/me", "GET", null) }
            val business = async { auth.renewRejectedToken("business") }
            assertEquals("Nick", account.await().str("name"))
            assertEquals("business2", business.await())
        }
        assertEquals(listOf("account", "business"), calls)
        assertEquals("business2", store.value!!.token)
        assertEquals("r2", store.value!!.refresh)
        auth.accountRequest("/api/me", "GET", null)
        auth.request("/api/me")
        assertEquals(2, calls.size)
    }

    @Test fun accountDeletionCannotRetryWithAnotherLogin() = runBlocking {
        val gateway = Gateway("https://fixture.example")
        val session = TokenSession("business", "a@b", System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId, "r0")
        val store = MemorySessionStore().apply { value = session }
        val pending = CompletableDeferred<Unit>()
        var attempts = 0
        val auth = AuthClient(gateway, store, Transport { path, _, _, _ ->
            when (path) {
                "/identity-api/oauth2/token" -> HttpReply(json("access_token" to "account", "expires_in" to 900))
                "/identity-api/api/me/deletion" -> {
                    attempts++
                    pending.await()
                    throw ApiFailure(401)
                }
                else -> error(path)
            }
        })
        auth.restore()
        val result = async(start = CoroutineStart.UNDISPATCHED) {
            runCatching { auth.accountRequest("/api/me/deletion", "POST", json()) }
        }
        auth.clearSession()
        store.value = session.copy(email = "other@example.test")
        auth.restore()
        pending.complete(Unit)
        assertTrue(result.await().exceptionOrNull() is CancellationException)
        assertEquals(1, attempts)
        assertEquals("other@example.test", store.value!!.email)
    }

    @Test fun accountPermissionFailureDoesNotSignOutOrOverwriteBusinessToken() = runBlocking {
        val gateway = Gateway("https://fixture.example")
        val store = MemorySessionStore().apply {
            value = TokenSession("business", "a@b", System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId, "r0")
        }
        val auth = AuthClient(gateway, store, Transport { _, _, _, _ -> throw ApiFailure(403, json("error" to "invalid_scope")) })
        auth.restore()
        assertTrue(runCatching { auth.accountRequest("/api/me", "GET", null) }.isFailure)
        assertEquals("business", store.value!!.token)
        assertEquals("r0", store.value!!.refresh)
    }

    @Test fun accountRefreshRevocationClearsSessionButMissingRefreshDoesNot() = runBlocking {
        val gateway = Gateway("https://fixture.example")
        val session = TokenSession("business", "a@b", System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId)
        val store = MemorySessionStore().apply { value = session }
        val auth = AuthClient(gateway, store, Transport { _, _, _, _ -> error("must not request without refresh") })
        auth.restore()
        assertEquals(400, (runCatching { auth.accountRequest("/api/me", "GET", null) }.exceptionOrNull() as ApiFailure).status)
        assertEquals(session, store.value)
        store.value = session.copy(refresh = "r0")
        val revoked = AuthClient(gateway, store, Transport { path, _, _, _ ->
            assertEquals("/identity-api/oauth2/token", path)
            throw ApiFailure(400, json("error" to "invalid_grant"))
        })
        revoked.restore()
        assertTrue(runCatching { revoked.accountRequest("/api/me", "GET", null) }.exceptionOrNull() is SessionExpired)
        assertNull(store.value)
    }

    @Test fun recentAuthenticationReplaysExactMutationOnce() = runBlocking {
        val paths = mutableListOf<String>()
        val preview = PreviewAccountEndpoint()
        val mutation = AccountMutations { path, method, body -> paths += path; preview.request(path, method, body) }
        val path = "/api/me/personal-access-tokens"
        assertNull(mutation.write(path, "POST", json("name" to "Test", "expires_in_days" to 30)))
        mutation.sendCode()
        assertTrue(runCatching { mutation.verifyAndReplay("bad") }.isFailure)
        assertEquals(1, paths.count { it == path })
        val result = mutation.verifyAndReplay("123456")
        assertTrue(result.str("token").isNotBlank())
        assertEquals("Test", result.str("name"))
        assertEquals(2, paths.count { it == path })
        assertTrue(runCatching { mutation.verifyAndReplay("123456") }.isFailure)
    }

    @Test fun previewContactChangeUsesContactTypeAndRequiresBothCodesBeforeBinding() {
        val endpoint = PreviewAccountEndpoint()
        val root = "/api/me/contact-changes"
        assertTrue(runCatching { endpoint.request(root, "POST", json("action" to "bind", "contact_type" to "phone",
            "verification_contact" to "preview@skiff.test")) }.isFailure)
        val start = endpoint.request(root, "POST", json("action" to "bind", "contact_type" to "phone",
            "verification_contact" to "email"))
        val path = "$root/${start.str("id")}"
        val target = json("identifier" to "+8613900000000")
        assertTrue(runCatching { endpoint.request("$path/target-code", "POST", target) }.isFailure)
        val code = json("verification_code" to "123456")
        endpoint.request("$path/verify-existing", "POST", code)
        endpoint.request("$path/target-code", "POST", target)
        assertEquals("+8613900000000", endpoint.request("$path/confirm", "POST", code).str("phone"))
        val unlink = endpoint.request(root, "POST", json("action" to "unbind", "contact_type" to "phone"))
        val unlinkPath = "$root/${unlink.str("id")}"
        endpoint.request("$unlinkPath/verify-existing", "POST", code)
        assertEquals("false", endpoint.request("$unlinkPath/confirm", "POST", json()).str("phone_verified"))
        assertTrue(runCatching { endpoint.request(root, "POST", json("action" to "unbind", "contact_type" to "email")) }.isFailure)
    }

    @Test fun modelCapabilitiesFilterAndTranslateAndRemotePatchOnlyChangesModelAndThinking() = runBlocking {
        val preview = PreviewEndpoint(true)
        val calls = mutableListOf<Triple<String,String,JsonObject?>>()
        val repo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                calls += Triple(path, method, body)
                return preview.request(path, method, body)
            }
        }, "preview")
        val node = repo.load().nodes.first { it.node_id == "demo-mac" }
        val agent = node.agents.first { it.engine == "codex" }
        val catalog = agentCatalog(node, agent)
        val first = effectiveModel(catalog, null)
        assertEquals("gpt-5.4", first)
        assertEquals("medium", effectiveThinking(catalog, first, null))
        assertEquals(listOf("低", "中", "高", "极高"), supportedThinking(catalog, first, false).map { it.second })
        assertEquals(listOf("Low", "Medium"), supportedThinking(catalog, "gpt-5.4-mini", true).map { it.second })
        assertEquals("xhigh", effectiveThinking(catalog, "gpt-5.4-mini", "xhigh"))
        assertEquals("low", effectiveThinking(catalog, "gpt-5.4-mini", null))
        val known = listOf("off", "minimal", "low", "medium", "high", "xhigh", "max")
        assertEquals(listOf("关闭", "极低", "低", "中", "高", "极高", "最大"), known.map { thinkingLabel(it, false) })
        assertEquals(listOf("Off", "Minimal", "Low", "Medium", "High", "Extra High", "Max"), known.map { thinkingLabel(it, true) })
        val before = calls.size
        assertTrue(runCatching { repo.configureAgent(node.copy(owned = false), agent, "gpt-5.4-mini", "low") }
            .exceptionOrNull() is IllegalArgumentException)
        assertEquals(before, calls.size)
        repo.configureAgent(node, agent, "gpt-5.4-mini", "low")
        assertEquals(Triple("/api/v1/nodes/demo-mac/agents/codex", "PATCH", json("model" to "gpt-5.4-mini", "thinking" to "low")), calls.last())
    }

    @Test fun agentThreeStatesAndSwitchPayloads() = runBlocking {
        val preview = PreviewEndpoint(true)
        val calls = mutableListOf<Triple<String,String,JsonObject?>>()
        val repo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                calls += Triple(path, method, body)
                return preview.request(path, method, body)
            }
        }, "preview")
        suspend fun current() = repo.load().nodes.single { it.node_id == "demo-mac" }
        val node = current()
        assertEquals(AgentAvailability.Available, node.agentAvailability("codex"))
        assertEquals(AgentAvailability.Unavailable, node.agentAvailability("claude"))
        assertEquals(AgentAvailability.NotInstalled, node.agentAvailability("zcode"))
        assertTrue(runCatching { repo.toggleAgent(node, "claude", true) }.isFailure)
        repo.toggleAgent(node, "codex", false)
        assertEquals(Triple("/api/v1/nodes/demo-mac/agents/codex", "PATCH", json("enabled" to false)), calls.last())
        assertFalse(current().agents.first { it.engine == "codex" }.enabled)
        repo.toggleAgent(current(), "codex", true)
        assertEquals(Triple("/api/v1/nodes/demo-mac/agents", "POST", json("engine" to "codex", "enabled" to true)), calls.last())
        assertTrue(current().agents.single { it.engine == "codex" }.enabled)
    }
}
