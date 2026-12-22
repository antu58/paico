package com.paico.mobile

import kotlinx.coroutines.*
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.*
import org.junit.Test
import java.io.IOException
import java.util.concurrent.atomic.AtomicInteger

class AuthRenewalTest {
    private val gateway = Gateway("https://fixture.example")
    private fun saved(token: String = "old", expires: Long = System.currentTimeMillis() + 600_000) =
        TokenSession(token, "a@b", expires, gateway.transport, gateway.clientId, "r0",
            System.currentTimeMillis() + 30L * 24 * 60 * 60 * 1000)

    @Test fun rejectedChatDoesNotRefreshAndReplay() = runBlocking {
        val store = MemorySessionStore().apply { value = saved() }
        val paths = mutableListOf<String>()
        val auth = AuthClient(gateway, store, Transport { path, _, _, _ ->
            paths += path
            throw ApiFailure(401)
        })
        auth.restore()
        val path = "/api/v1/bots/one/chat"
        val failure = runCatching { auth.request(path, "POST", json("client_message_id" to "one")) }.exceptionOrNull()
        assertEquals(401, (failure as ApiFailure).status)
        assertEquals(listOf(path), paths)
    }

    @Test fun rejectedPreferenceWritesAreNotReplayed() = runBlocking {
        val store = MemorySessionStore().apply { value = saved() }
        val paths = mutableListOf<String>()
        val auth = AuthClient(gateway, store, Transport { path, method, _, headers ->
            assertEquals("PATCH", method)
            assertEquals("no-store", headers["Cache-Control"])
            paths += path
            throw ApiFailure(401)
        })
        auth.restore()
        val writes = mapOf("/api/v1/me/profile" to json("preferred_timezone" to "Europe/Paris"),
            "/api/v1/bots/one" to json("chat" to null), "/api/v1/cloud/preferences" to json("exec" to null))
        writes.forEach { (path, body) ->
            assertEquals(401, (runCatching { auth.request(path, "PATCH", body) }.exceptionOrNull() as ApiFailure).status)
        }
        assertEquals(writes.keys.toList(), paths)
    }

    @Test fun requestUsesCurrentLanguagePreference() = runBlocking {
        var language = "en-US"
        val store = MemorySessionStore().apply { value = saved() }
        val auth = AuthClient(gateway, store, Transport { _, _, _, headers ->
            assertEquals(language, headers["Accept-Language"])
            assertEquals("android", headers["X-Skiff-Client"])
            HttpReply(json())
        }) { language }
        auth.restore()
        auth.request("/api/me")
        language = "zh-CN"
        auth.request("/api/me")
        Unit
    }

    @Test fun concurrentRestAndSseRejectionsRotateExactlyOnceAndRetainBinding() = runBlocking {
        val store = MemorySessionStore().apply { value = saved() }
        val refreshed = AtomicInteger()
        val requests = AtomicInteger()
        val auth = AuthClient(gateway, store, Transport { path, _, body, headers ->
            when (path) {
                "/oauth2/token" -> {
                    assertTrue(body!!.contains("refresh_token=r0"))
                    assertTrue(body.contains("client_id=skiff-client"))
                    delay(50)
                    refreshed.incrementAndGet()
                    HttpReply(json("access_token" to "new", "refresh_token" to "r1", "expires_in" to 900))
                }
                "/api/me" -> {
                    requests.incrementAndGet()
                    if (headers["Authorization"] == "Bearer old") throw ApiFailure(401)
                    assertEquals("Bearer new", headers["Authorization"])
                    HttpReply(json("ok" to true))
                }
                else -> error("unexpected path $path")
            }
        })
        auth.restore()
        coroutineScope {
            val calls = List(6) { async { auth.request("/api/me") } }
            val stream = async { auth.renewRejectedToken("old") }
            assertEquals("new", stream.await())
            calls.awaitAll()
        }
        assertEquals(1, refreshed.get())
        assertTrue(requests.get() in 6..12)
        assertEquals("r1", store.value!!.refresh)
        assertTrue(store.value!!.matches(gateway))
        assertTrue(store.value!!.refreshExpiresAt > System.currentTimeMillis() + 29L * 24 * 60 * 60 * 1000)
    }

    @Test fun restoreProactiveRefreshButTransientFailurePreservesSessionUntilExplicitRevocation() = runBlocking {
        val original = saved(expires = System.currentTimeMillis() + 90_000)
        val store = MemorySessionStore().apply { value = original }
        var state = 0
        val auth = AuthClient(gateway, store, Transport { path, _, _, _ ->
            assertEquals("/oauth2/token", path)
            when (state) {
                0 -> throw IOException("offline")
                1 -> throw ApiFailure(401, json("error" to "temporarily_unavailable"))
                else -> throw ApiFailure(400, json("error" to "invalid_grant"))
            }
        })
        assertEquals(original, auth.restore())
        assertEquals(original, store.value)
        state = 1
        assertTrue(runCatching { auth.renewRejectedToken("old") }.exceptionOrNull() is ApiFailure)
        assertEquals(original, store.value)
        state = 2
        assertTrue(runCatching { auth.renewRejectedToken("old") }.exceptionOrNull() is SessionExpired)
        assertNull(store.value)
    }

    @Test fun maintenancePausesInBackgroundButFinishesAnInFlightRotation() = runBlocking {
        val store = MemorySessionStore().apply { value = saved(expires = System.currentTimeMillis() + 60_000) }
        val started = CompletableDeferred<Unit>()
        val reply = CompletableDeferred<Unit>()
        var requests = 0
        val auth = AuthClient(gateway, store, Transport { _, _, _, _ ->
            if (++requests == 1) throw IOException("offline during restore")
            started.complete(Unit)
            reply.await()
            HttpReply(json("access_token" to "new", "refresh_token" to "r1", "expires_in" to 900))
        })
        auth.restore()
        val foreground = MutableStateFlow(true)
        val job = launch { auth.maintain(foreground) }
        try {
            delay(100)
            foreground.value = false
            delay(1100)
            assertEquals(1, requests)
            foreground.value = true
            withTimeout(3000) { started.await() }
            foreground.value = false
            delay(100)
        } finally {
            reply.complete(Unit)
            job.cancelAndJoin()
        }
        assertEquals("r1", store.value?.refresh)
        assertEquals(2, requests)
    }

    @Test fun restRetriesOnlyOnceAndLogoutRevokesThenClears() = runBlocking {
        val store = MemorySessionStore().apply { value = saved() }
        var calls = 0
        var updates = 0
        var loggedOut = false
        val auth = AuthClient(gateway, store, Transport { path, method, _, headers ->
            when (path) {
                "/oauth2/token" -> { updates++; HttpReply(json("access_token" to "new", "refresh_token" to "r1", "expires_in" to 900)) }
                "/api/logout" -> {
                    assertEquals("POST", method)
                    assertEquals("Bearer new", headers["Authorization"])
                    loggedOut = true
                    HttpReply(json())
                }
                else -> { calls++; throw ApiFailure(401) }
            }
        })
        auth.restore()
        assertEquals(401, (runCatching { auth.request("/api/me") }.exceptionOrNull() as ApiFailure).status)
        assertEquals(2, calls)
        assertEquals(1, updates)
        assertEquals("r1", store.value!!.refresh)
        auth.logout()
        assertTrue(loggedOut)
        assertNull(store.value)
    }

    @Test fun snapshotSyncDoesNotPollWhenIdle() = runBlocking {
        val invalidations = SnapshotInvalidations()
        var calls = 0
        val job = launch { invalidations.run(20, onError = { throw it }) { calls++ } }
        try {
            delay(80)
            assertEquals(0, calls)
            invalidations.request()
            delay(180)
            assertEquals(1, calls)
            delay(80)
            assertEquals(1, calls)
        } finally { job.cancelAndJoin() }
    }
}
