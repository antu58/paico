package com.paico.mobile

import com.google.gson.JsonParser
import kotlinx.coroutines.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.util.UUID

class SecretsApiTest {
    private val row = json("name" to "MY_API_KEY", "description" to "Test", "updated_at" to "2026-01-01T00:00:00Z")

    @Test fun metadataOnlyAndExactValue() = runBlocking {
        val sample = " " + UUID.randomUUID() + "  "
        val node = "desk/一 ?#"
        val route = "/api/v1/nodes/desk%2F%E4%B8%80%20%3F%23/secrets"
        var calls = 0
        val api = DeviceSecretsApi(node) { path, method, body ->
            calls++
            if (method == "GET") {
                assertEquals(route, path)
                assertNull(body)
                HttpReply(json("node_id" to node, "online" to true, "secrets" to listOf(row)))
            } else {
                assertEquals("$route/MY_API_KEY", path)
                assertEquals("PUT", method)
                assertEquals(setOf("value", "description"), body!!.keySet())
                assertTrue(sample == body["value"].asString)
                assertEquals("Test", body.str("description"))
                HttpReply(row)
            }
        }
        val meta = api.list().single()
        assertEquals(meta, api.save(meta.name, sample, "Test"))
        assertFalse(meta.toString().contains(sample))
        for (bad in listOf("", "1A", "a", "A.B", "X/X", "X ", "X\n", "A-B")) {
            assertTrue(runCatching { api.save(bad, sample, "") }.isFailure)
            assertTrue(runCatching { api.delete(bad) }.isFailure)
        }
        assertTrue(variableName.matches("_2"))
        assertTrue(runCatching { api.save("A", "  ", "") }.isFailure)
        assertEquals(2, calls)
    }

    @Test fun rejectUnboundOrUnexpectedReplies() = runBlocking {
        fun client(node: String, online: Any, status: Int) = DeviceSecretsApi("desk") { _, method, _ ->
            HttpReply(if (method == "GET") json("node_id" to node, "online" to online, "secrets" to listOf(row)) else row, status)
        }
        assertTrue(runCatching { client("other", true, 200).list() }.isFailure)
        assertTrue(runCatching { client("desk", "true", 200).list() }.isFailure)
        assertTrue(runCatching { client("desk", false, 200).list() }.isFailure)
        assertTrue(runCatching { client("desk", true, 202).list() }.isFailure)
        val api = client("desk", true, 200)
        assertTrue(runCatching { api.save("OTHER", "dummy", "") }.isFailure)
        row.addProperty("value", "unexpected")
        assertTrue(runCatching { api.list() }.isFailure)
        assertTrue(runCatching { api.save("MY_API_KEY", "dummy", "") }.isFailure)
    }

    @Test fun noDeleteReplayAndBothEmptyResponses() = runBlocking {
        MockWebServer().use { server ->
            val gateway = Gateway(server.url("/").toString())
            val auth = AuthClient(gateway, MemorySessionStore().apply {
                value = TokenSession("fixture", "fixture@test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
            })
            auth.restore()
            val api = auth.deviceSecrets("desk") { true }
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0")
                .setBody("""{"code":"node_offline","message":"private-diagnostic"}"""))
            server.enqueue(MockResponse().setResponseCode(200))
            server.enqueue(MockResponse().setResponseCode(204))
            val error = runCatching { api.delete("A") }.exceptionOrNull() as ApiFailure
            assertEquals(503, error.status)
            assertEquals(json("code" to "node_offline"), error.body)
            assertEquals(1, server.requestCount)
            repeat(2) { api.delete("A") }
            assertEquals(3, server.requestCount)
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"code":"secret_exists","message":"private"}"""))
            val conflict = runCatching { api.save("A", UUID.randomUUID().toString(), "", createOnly = true) }.exceptionOrNull() as ApiFailure
            assertEquals(409, conflict.status)
            assertEquals(json("code" to "secret_exists"), conflict.body)
        }
    }

    @Test fun staleWritesAndRejectedCredentials() = runBlocking {
        val gateway = Gateway("http://127.0.0.1")
        val store = MemorySessionStore()
        fun session() = TokenSession(UUID.randomUUID().toString(), "fixture@test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
        store.value = session()
        var calls = 0
        val gate = CompletableDeferred<Unit>()
        val sample = UUID.randomUUID().toString()
        val auth = AuthClient(gateway, store, Transport { path, method, body, headers ->
            calls++
            assertEquals("PUT", method)
            assertEquals("/api/v1/nodes/desk/secrets/MY_API_KEY", path)
            assertEquals("no-store", headers["Cache-Control"])
            assertTrue(JsonParser.parseString(body).asJsonObject["value"].asString == sample)
            if (calls == 1) throw ApiFailure(401)
            gate.await()
            HttpReply(row)
        })
        auth.restore()
        var live = true
        val api = auth.deviceSecrets("desk") { live }
        suspend fun save() = runCatching { api.save("MY_API_KEY", sample, "") }
        assertTrue(save().exceptionOrNull() is ApiFailure)
        assertEquals(1, calls)
        live = false
        assertTrue(save().isFailure)
        live = true
        val stale = async(start = CoroutineStart.UNDISPATCHED) { save() }
        assertEquals(2, calls)
        auth.clearSession()
        store.value = session()
        auth.restore()
        gate.complete(Unit)
        assertTrue(stale.await().isFailure)
        assertTrue(save().isFailure)
        assertEquals(2, calls)
    }
}
