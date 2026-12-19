package com.paico.mobile

import com.google.gson.JsonParser
import kotlinx.coroutines.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.util.UUID

class McpApiTest {
    private val url = "https://tools.example.org/mcp"
    private val row = McpServer("mcp_1", "Weather", url, true, 2, listOf("Authorization"), "2026-01-01T00:00:00Z", emptyList())
    private fun body(name: String = row.name, target: String = url, headers: List<Pair<String, String>>? = null) =
        mcpBody(row, name, target, row.enabled, headers)

    @Test fun validateTargetAndHeaders() {
        for (target in listOf("http://example.org", "https://user@example.org", "https://example.org:8443", "$url?",
            "$url#", "$url/..", "$url/%2f", "https://127.0.0.1", "https://192.0.2.55", "https://198.51.100.22",
            "https://[::1]", "https://[2001:db8::1]", "https://[2002:1234::1]", "https://localhost", "https://a.local")) {
            assertThrows(ApiFailure::class.java) { body(target = target, headers = emptyList()) }
        }
        body(target = "https://example.org:443/a.b-_/~", headers = emptyList())
        body(target = "https://[2606:4700:4700::1111]", headers = emptyList())
        val value = UUID.randomUUID().toString()
        for (key in listOf("HOST", "sec-fetch", "mCp-foo", "Proxy-Auth", "X-Forwarded-For", "X-Http-Method-X", "Via", "A_B")) {
            assertThrows(ApiFailure::class.java) { body(headers = listOf(key to value)) }
        }
        for (fields in listOf(listOf("A" to ""), listOf("X" to "a\nb"), listOf("A" to value, "a" to value),
            List(9) { "X$it" to value }, listOf("X" to "x".repeat(4097)))) {
            assertThrows(ApiFailure::class.java) { body(headers = fields) }
        }
        assertEquals(413, assertThrows(ApiFailure::class.java) {
            body(headers = List(4) { "A$it" to "x".repeat(4096) })
        }.status)
        body(name = "🌤".repeat(80))
        assertThrows(ApiFailure::class.java) { body(name = "🌤".repeat(81)) }
        assertThrows(ApiFailure::class.java) { body(name = "") }
        assertThrows(ApiFailure::class.java) { body() }
        assertThrows(ApiFailure::class.java) { body(target = "$url/next") }
    }

    @Test fun delayedResponseAndStaleEditorAreBoundToLogin() = runBlocking {
        val gateway = Gateway("https://gateway.example.org")
        val store = MemorySessionStore()
        fun session() = TokenSession(UUID.randomUUID().toString(), "example@test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
        store.value = session()
        val received = CompletableDeferred<Unit>()
        val finish = CompletableDeferred<Unit>()
        var calls = 0
        val auth = AuthClient(gateway, store, Transport { _, _, _, _ ->
            calls++
            received.complete(Unit)
            finish.await()
            HttpReply(gson.toJsonTree(listOf(row)))
        })
        auth.restore()
        val old = McpApi(auth)
        val response = async { runCatching { old.list() } }
        received.await()
        auth.clearSession()
        store.value = session()
        auth.restore()
        finish.complete(Unit)
        assertTrue(response.await().exceptionOrNull() is SessionExpired)
        assertTrue(runCatching { old.save(row, body(name = "Changed")) }.exceptionOrNull() is SessionExpired)
        assertEquals(1, calls)
    }

    private suspend fun client(server: MockWebServer): McpApi {
        val gateway = Gateway(server.url("/").toString())
        val store = MemorySessionStore().apply {
            value = TokenSession(UUID.randomUUID().toString(), "example@test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
        }
        val auth = AuthClient(gateway, store)
        auth.restore()
        return McpApi(auth)
    }

    @Test fun retryAfterZeroRequiresManualRetryForEveryWrite() = runBlocking {
        MockWebServer().use { server ->
            val api = client(server)
            suspend fun checkWrite(method: String, suffix: String, success: Int, write: suspend () -> Unit) {
                val before = server.requestCount
                server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0")
                    .setBody("""{"code":"MCP_AUTH_UNAVAILABLE"}"""))
                server.enqueue(MockResponse().setResponseCode(success).setBody(if (success == 204) "" else gson.toJson(row)))
                val error = runCatching { write() }.exceptionOrNull()
                assertEquals("$method $suffix", before + 1, server.requestCount)
                assertEquals(503, (error as ApiFailure).status)
                assertEquals("MCP_AUTH_UNAVAILABLE", error.body.str("code"))
                assertEquals(0, error.retryAfter)
                write()
                assertEquals(before + 2, server.requestCount)
                repeat(2) {
                    val request = server.takeRequest()
                    assertEquals(method, request.method)
                    assertEquals("/api/v1/mcp-servers" + suffix, request.path)
                    assertEquals(method == "DELETE" || suffix.endsWith("/refresh"), request.bodySize == 0L)
                }
            }
            fun headers() = listOf("Authorization" to UUID.randomUUID().toString())
            checkWrite("POST", "", 201) { api.save(null, mcpBody(null, row.name, url, true, headers())) }
            checkWrite("PATCH", "/mcp_1", 200) { api.save(row, body(headers = headers())) }
            checkWrite("PATCH", "/mcp_1", 200) { api.save(row, mcpBody(row, row.name, url, false, null)) }
            checkWrite("POST", "/mcp_1/refresh", 200) { api.refresh(row.id) }
            checkWrite("DELETE", "/mcp_1", 204) { api.delete(row.id) }
        }
    }

    @Test fun retryPolicyPreservesReadsAndPositiveBackoff() = runBlocking {
        MockWebServer().use { server ->
            val api = client(server)
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
            server.enqueue(MockResponse().setBody("[]"))
            assertTrue(api.list().isEmpty())
            assertEquals(2, server.requestCount)
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "30"))
            val error = runCatching { api.refresh(row.id) }.exceptionOrNull() as ApiFailure
            assertEquals(503, error.status)
            assertEquals(30, error.retryAfter)
            assertEquals(3, server.requestCount)
        }
    }

    @Test fun protectedWireContract() = runBlocking {
        MockWebServer().use { server ->
            val api = client(server)
            val path = "/api/v1/mcp-servers"
            fun reply(status: Int = 200, payload: String = gson.toJson(row)) {
                server.enqueue(MockResponse().setResponseCode(status).setBody(payload))
            }
            fun request(method: String, suffix: String = "") = server.takeRequest().let {
                assertEquals(method, it.method)
                assertEquals(path + suffix, it.path)
                assertTrue(it.getHeader("Authorization")?.startsWith("Bearer ") == true)
                assertEquals("no-store", it.getHeader("Cache-Control"))
                if (it.bodySize == 0L) null else JsonParser.parseString(it.body.readUtf8()).asJsonObject
            }
            reply(payload = gson.toJson(listOf(row.copy(enabled = false))))
            assertFalse(api.list().single().enabled)
            assertNull(request("GET"))
            reply(201)
            api.save(null, mcpBody(null, row.name, url, true, null))
            assertEquals(setOf("name", "url", "enabled"), request("POST")!!.keySet())
            reply()
            api.save(row, body(name = "Other"))
            val patch = request("PATCH", "/mcp_1")!!
            assertEquals(setOf("name", "expected_version"), patch.keySet())
            assertEquals(2, patch["expected_version"].asInt)
            reply()
            val replacement = UUID.randomUUID().toString()
            api.save(row, body(target = "$url/new", headers = listOf("X-Key" to replacement)))
            assertTrue(request("PATCH", "/mcp_1")!!.getAsJsonObject("headers").str("X-Key") == replacement)
            reply()
            api.save(row, body(headers = emptyList()))
            assertEquals(0, request("PATCH", "/mcp_1")!!.getAsJsonObject("headers").size())
            reply()
            api.refresh(row.id)
            assertNull(request("POST", "/mcp_1/refresh"))
            reply(204, "")
            api.delete(row.id)
            assertNull(request("DELETE", "/mcp_1"))
            for (status in listOf(400, 401, 403, 404, 409, 413, 502, 503)) {
                reply(status, "<html>upstream</html>")
                val error = runCatching { api.save(row, body(name = "New")) }.exceptionOrNull() as ApiFailure
                assertEquals(status, error.status)
                assertFalse(error.mcpMessage { _, en -> en }.contains("upstream"))
                request("PATCH", "/mcp_1")
            }
        }
    }
}
