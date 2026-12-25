package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.io.IOException

class SeatLoginTest {
    private val store = MemorySessionStore()
    private lateinit var auth: AuthClient
    private lateinit var login: SeatLogin
    private var activations = 0
    private var reason: String? = null
    private var seat = json("status" to "pending", "attempt_id" to "try-A", "used" to 2, "limit" to 2,
        "devices" to listOf(device("desk", true), device("browser", false)))
    private val active = json("status" to "active", "attempt_id" to "try-A", "activation_id" to "receipt")
    private var me = json("subject" to "subject", "user_id" to "user", "seat" to seat)
    private val paths = mutableListOf<String>()
    private var handle: suspend (String, String?) -> HttpReply = { _, _ -> error("Unexpected request") }

    private fun device(id: String, busy: Boolean) = json("seat_id" to id, "name" to id,
        "kind" to if (busy) "desktop" else "web", "seat_state" to "active",
        "recommended" to !busy, "connected" to busy, "busy" to busy, "last_used_at" to "2025-12-01T00:00:00Z")

    private suspend fun CoroutineScope.open(server: MockWebServer? = null) {
        val gateway = Gateway(server?.url("/")?.toString() ?: "https://fixture.example")
        if (store.value == null) store.value = TokenSession("fixture", "fixture@example.test",
            System.currentTimeMillis() + 900_000, gateway.transport, gateway.clientId)
        auth = AuthClient(gateway, store, Transport { path, method, body, headers ->
            paths += path
            assertEquals("android", headers["X-Skiff-Client"])
            assertEquals("Bearer fixture", headers["Authorization"])
            if (path.startsWith("/api/v1/seats")) {
                assertEquals("no-store", headers["Cache-Control"])
                assertEquals(if (body == null) "GET" else "POST", method)
            }
            when (path) {
                "/api/me" -> HttpReply(me)
                "/api/v1/seats" -> HttpReply(seat)
                else -> handle(path, body)
            }
        })
        auth.restore()
        login = SeatLogin(this, auth, { activations++ }, { reason = it })
        login.start(server != null)
    }

    private suspend fun until(condition: () -> Boolean) = withTimeout(4_000) { while (!condition()) delay(5) }

    @Test fun verifyIdentityBeforeAllowingLegacyAndActiveAccounts() = runBlocking {
        me.remove("seat")
        open()
        assertEquals(1, activations)
        login.foreground(false)
        login.foreground(true)
        yield()
        assertEquals(listOf("/api/me"), paths)
        login.close()
        me.add("seat", json("status" to "active"))
        open()
        assertEquals(2, activations)
        login.close()
        me.addProperty("subject", 7)
        assertTrue(runCatching { open() }.isFailure)
        assertEquals(2, activations)
    }

    @Test fun restrictedSessionNeverSendsBusinessAnd423DoesNotReplay() = runBlocking {
        open()
        assertTrue(runCatching { auth.request("/api/v1/workspace") }.isFailure)
        assertFalse(paths.contains("/api/v1/workspace"))
        login.close()
        for (field in listOf("code", "error")) {
            me.remove("seat")
            open()
            var blocked = false
            auth.onSeatRequired = { blocked = true }
            handle = { _, _ -> throw ApiFailure(423, json(field to "seat_pending")) }
            assertEquals(423, (runCatching { auth.request("/api/v1/test", "POST", json()) }.exceptionOrNull() as ApiFailure).status)
            assertTrue(blocked)
            assertNotNull(store.value)
            login.close()
        }
        assertEquals(2, paths.count { it == "/api/v1/test" })
    }

    @Test fun seatPostIsNeverReplayed() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
            server.enqueue(MockResponse().setResponseCode(204))
            val http = HttpTransport(Gateway(server.url("/").toString()))
            val failure = runCatching {
                http.send("$SEAT_PATH/cancel", "POST", "{}", mapOf("Cache-Control" to "no-store"))
            }.exceptionOrNull()
            assertEquals(503, (failure as ApiFailure).status)
            assertEquals(1, server.requestCount)
        }
    }

    @Test fun subscriptionUsesOnlyExactStaticMethodAndPath() = runBlocking {
        val route = "/api/example"
        val allowed = setOf("GET $route", "POST $route/check")
        assertTrue(seatSubscriptionRequests.isEmpty())
        assertTrue(allowed.permitsSubscription(route, "GET"))
        assertTrue(allowed.permitsSubscription("$route/check", "POST"))
        for (method in listOf("POST", "get", " GET", "GET ", "GET /api")) {
            assertFalse(allowed.permitsSubscription(route, method))
        }
        for (path in listOf("$route/other", "${route}2", "/api/Example", "/api/exam")) {
            assertFalse(allowed.permitsSubscription(path, "GET"))
        }
        for (path in listOf("//other.example/api/example", "https://other.example/api/example", "$route/",
            "/api//example", "/api/./example", "/api/path/../example", "/api/%65xample", "/api/\\example",
            "$route?q=1", "$route#fragment", "$route\n")) {
            assertFalse((allowed + "GET $path").permitsSubscription(path, "GET"))
        }
        open()
        assertTrue(runCatching { auth.request(route) }.isFailure)
        assertEquals(listOf("/api/me"), paths)
    }

    @Test fun subscriptionResponseCannotEscapeCancellation() = runBlocking {
        open()
        val started = CompletableDeferred<Unit>()
        val reply = CompletableDeferred<Unit>()
        val result = async {
            runCatching {
                login.whilePending {
                    started.complete(Unit)
                    reply.await()
                    json("ok" to true)
                }
            }
        }
        started.await()
        handle = { _, _ -> throw IOException("Offline") }
        login.cancel()
        reply.complete(Unit)
        assertTrue(result.await().exceptionOrNull() is CancellationException)
        assertTrue(runCatching { login.whilePending { error("Unexpected access") } }.exceptionOrNull() is CancellationException)
    }

    @Test fun swapWaitsForMatchingCommitOnlyAndRejectsOutOfOrderSnapshots() = runBlocking {
        open()
        val devices = login.snapshot!!.devices
        assertEquals(listOf("desk", "browser"), devices.map { it.id })
        assertEquals(listOf(false, true), devices.map { it.recommended })
        handle = { path, body ->
            assertEquals("/api/v1/seats/swap", path)
            assertEquals(json("attempt_id" to "try-A", "seat_id" to "desk").toString(), body)
            HttpReply(seat.deepCopy().apply {
                add("waiting", json("seat_id" to "desk", "name" to "desk", "reservation_id" to "ticket"))
            })
        }
        login.swap(devices.first())
        login.swap(devices.first())
        until { login.snapshot?.waiting == "desk" }
        assertEquals(1, paths.count { it.endsWith("/swap") })
        for (stale in listOf(active.deepCopy().apply { remove("activation_id") },
            active.deepCopy().apply { addProperty("attempt_id", "old") })) {
            seat = stale
            login.refresh()
            yield()
            assertEquals(0, activations)
        }
        seat = active
        login.refresh()
        until { activations == 1 }
        login.refresh()
        yield()
        assertEquals(1, activations)
    }

    @Test fun idleSwapActivatesWithoutAnotherTapAndConflictReadsBack() = runBlocking {
        open()
        val idle = login.snapshot!!.devices.last()
        handle = { _, _ -> throw ApiFailure(409) }
        val before = paths.size
        login.swap(idle)
        until { paths.size == before + 2 }
        assertEquals("/api/v1/seats", paths.last())
        assertEquals(0, activations)
        handle = { _, _ -> HttpReply(active) }
        login.swap(idle)
        until { activations == 1 }
    }

    @Test fun cancelStopsLateSwapsAndRetriesOnlyOriginalAttemptAfterRestart() = runBlocking {
        open()
        val sent = CompletableDeferred<Unit>()
        val receipt = CompletableDeferred<Unit>()
        handle = { path, body ->
            if (path.endsWith("/swap")) {
                sent.complete(Unit)
                withContext(NonCancellable) { receipt.await() }
                HttpReply(active)
            } else {
                assertEquals("/api/v1/seats/cancel", path)
                assertEquals(json("attempt_id" to "try-A").toString(), body)
                throw IOException("Offline")
            }
        }
        login.swap(login.snapshot!!.devices.last())
        sent.await()
        login.cancel()
        receipt.complete(Unit)
        until { login.failed }
        login.refresh()
        assertEquals(0, activations)
        assertTrue(login.cancelling)
        login.close()
        me.add("seat", active)
        open()
        assertTrue(login.cancelling)
        assertEquals(0, activations)
        handle = { path, _ ->
            assertTrue(path == "/api/v1/seats/cancel" || path == "/api/logout")
            HttpReply(json(), 204)
        }
        login.cancel()
        until { reason != null }
        assertNull(store.value)
        assertEquals(0, activations)
    }

    @Test fun cancelUnauthorizedAndAlreadyCommittedBothSignOut() = runBlocking {
        for (code in listOf(401, 409)) {
            reason = null
            open()
            handle = { path, _ ->
                if (path.endsWith("cancel")) throw ApiFailure(code)
                HttpReply(json(), 204)
            }
            login.cancel()
            until { reason != null }
            assertNull(store.value)
        }
        assertEquals(1, paths.count { it == "/api/v1/seats/logout" })
        assertEquals(0, activations)
    }

    @Test fun cancelConflictWithLogoutFailureKeepsOnlySameAttemptRetry() = runBlocking {
        open()
        var fail = true
        handle = { path, body ->
            if (path.endsWith("/cancel")) {
                assertEquals(json("attempt_id" to "try-A").toString(), body)
                throw ApiFailure(409)
            }
            assertEquals("$SEAT_PATH/logout", path)
            assertEquals("{}", body)
            throw ApiFailure(if (fail) 503 else 401)
        }
        login.cancel()
        until { login.failed }
        assertTrue(login.cancelling)
        assertNotNull(store.value)
        assertNull(reason)
        fail = false
        login.cancel()
        until { reason != null }
        assertNull(store.value)
        assertEquals(0, activations)
        assertEquals(2, paths.count { it == "$SEAT_PATH/logout" })
    }

    @Test fun compactIdentityLoadsOnlyTheSameAttemptAndNeverAutoSwaps() = runBlocking {
        me.add("seat", json("status" to "pending", "attempt_id" to "try-A"))
        seat = seat.deepCopy().apply { addProperty("attempt_id", "old") }
        open()
        assertNull(login.snapshot)
        assertTrue(login.failed)
        seat.addProperty("attempt_id", "try-A")
        login.refresh()
        until { login.snapshot != null }
        assertEquals(listOf("/api/me", SEAT_PATH, SEAT_PATH), paths)
        assertEquals(0, activations)
    }

    @Test fun lateActivationAfterReplacementLoginCannotActivateOrRevoke() = runBlocking {
        open()
        val old = login
        val sent = CompletableDeferred<Unit>()
        val reply = CompletableDeferred<Unit>()
        handle = { _, _ ->
            sent.complete(Unit)
            withContext(NonCancellable) { reply.await() }
            HttpReply(active)
        }
        old.swap(old.snapshot!!.devices.first())
        sent.await()
        old.close()
        open()
        reply.complete(Unit)
        old.cancel()
        old.refresh()
        yield()
        assertNotNull(login.snapshot)
        assertEquals(0, activations)
        assertEquals("/api/me", paths.last())
        assertNotNull(store.value)
    }

    @Test fun tabletHeaderAndRest401SignOutWithoutReplay() = runBlocking {
        val gateway = Gateway("https://fixture.example")
        store.value = TokenSession("fixture", "fixture@example.test", System.currentTimeMillis() + 900_000,
            gateway.transport, gateway.clientId)
        auth = AuthClient(gateway, store, Transport { path, _, _, headers ->
            paths += path
            assertEquals("tablet", headers["X-Skiff-Device-Kind"])
            if (path == "/api/me") HttpReply(me) else throw ApiFailure(401)
        }, tablet = true)
        auth.restore()
        login = SeatLogin(this, auth, { activations++ }, { reason = it })
        login.start(false)
        login.refresh()
        until { reason != null }
        assertEquals(listOf("/api/me", SEAT_PATH), paths)
        assertNull(store.value)
    }

    private fun stream(event: JsonObject) = MockResponse().setHeader("Content-Type", "text/event-stream")
        .setBody("event: seat\r\ndata: $event\r\n\r\n")

    @Test fun authenticatedFirstFrameReconnectAndEviction() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(stream(active))
            server.enqueue(stream(json("status" to "evicted", "reason" to "evicted_after_drain")))
            try {
                open(server)
                until { reason != null }
                assertEquals(1, activations)
                assertEquals("evicted_after_drain", reason)
                assertNull(store.value)
                assertEquals(2, server.requestCount)
                assertTrue(paths.contains("/api/v1/seats"))
                val request = server.takeRequest()
                assertEquals("/api/v1/seats/stream", request.path)
                assertEquals("no-store", request.getHeader("Cache-Control"))
                assertEquals("Bearer fixture", request.getHeader("Authorization"))
                assertEquals("android", request.getHeader("X-Skiff-Client"))
            } finally { login.close() }
        }
    }

    @Test fun foregroundReadsBackAndStopsOnStream401() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setResponseCode(401))
            try {
                open(server)
                login.foreground(false)
                seat = active
                login.foreground(true)
                until { reason != null }
                assertEquals(1, activations)
                assertNull(store.value)
            } finally { login.close() }
        }
    }
}
