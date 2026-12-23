package com.paico.mobile

import com.sun.net.httpserver.HttpServer
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.*
import org.junit.Test
import java.net.InetSocketAddress
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

class NotificationsTest {
    private fun event(id: String, user: String = "owner") = json(
        "event_id" to id, "user_id" to user, "type" to "node.registered",
        "resource_id" to "device", "payload" to json("operation" to "insert")
    ).toString()

    @Test fun parseCommentsMultilineAndDistinctNonmonotonicIds() {
        val parser = SseFrames()
        assertNull(parser.line(": keepalive\r"))
        assertNull(parser.line("\r"))
        assertNull(parser.line("event: node.registered\r"))
        assertNull(parser.line("id: 23"))
        assertNull(parser.line("data: first"))
        assertNull(parser.line("data: second"))
        assertEquals(SseFrame("node.registered", "23", "first\nsecond"), parser.line(""))
        assertNull(parser.line("event: ready"))
        assertNull(parser.line("data: {}"))
        assertEquals(SseFrame("ready", null, "{}"), parser.line(""))
        val cursor = EventCursor("owner")
        fun frame(id: String, user: String = "owner") = SseFrame("node.registered", id, event(id, user))
        assertEquals("23", cursor.accept(frame("23"))!!.id)
        assertNull(cursor.accept(frame("23")))
        assertNull(cursor.accept(frame("24", "other")))
        assertEquals("22", cursor.accept(frame("22"))!!.id)
        assertEquals("22", cursor.lastEventId)
    }

    @Test fun eofReconnectSendsLastEventIdAnd401ClearsSession() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val count = AtomicInteger()
        val lastIds = CopyOnWriteArrayList<String>()
        val authorization = CopyOnWriteArrayList<String>()
        val accept = CopyOnWriteArrayList<String>()
        server.createContext("/notifications/stream") { exchange ->
            exchange.use {
                lastIds += exchange.requestHeaders.getFirst("Last-Event-ID").orEmpty()
                authorization += exchange.requestHeaders.getFirst("Authorization").orEmpty()
                accept += exchange.requestHeaders.getFirst("Accept").orEmpty()
                val attempt = count.incrementAndGet()
                if (attempt > 2) { exchange.sendResponseHeaders(401, -1); return@createContext }
                exchange.responseHeaders.set("Content-Type", "text/event-stream; charset=utf-8")
                exchange.sendResponseHeaders(200, 0)
                val id = if (attempt == 1) "9" else "8"
                exchange.responseBody.write(("event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n" +
                    ": keepalive\n\n" + "id: $id\nevent: node.registered\ndata: ${event(id)}\n\n").toByteArray())
            }
        }
        server.start()
        try {
            val gateway = Gateway("http://127.0.0.1:${server.address.port}")
            val store = MemorySessionStore().apply {
                value = TokenSession("token", "test@skiff.test", System.currentTimeMillis() + 60_000, gateway.transport, gateway.clientId)
            }
            val auth = AuthClient(gateway, store)
            assertNotNull(auth.restore())
            val events = mutableListOf<String>()
            var ready = 0
            var unauthorized = false
            withTimeout(10_000) {
                WorkspaceNotifications(auth, "owner").subscribe({}, {
                    if (it == null) ready++ else events += it.id
                }, { unauthorized = true })
            }
            assertEquals(listOf("9", "8"), events)
            assertEquals(2, ready)
            assertEquals(listOf("", "9", "8"), lastIds)
            assertTrue(authorization.all { it == "Bearer token" })
            assertTrue(accept.all { it == "text/event-stream" })
            assertTrue(unauthorized)
            assertNull(store.value)
        } finally { server.stop(0) }
    }

    @Test fun sse401RefreshesAndReconnectsWithRotatedBearer() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val headers = CopyOnWriteArrayList<String>()
        server.createContext("/notifications/stream") { exchange ->
            exchange.use {
                val bearer = exchange.requestHeaders.getFirst("Authorization").orEmpty()
                headers += bearer
                if (bearer == "Bearer old") { exchange.sendResponseHeaders(401, -1); return@createContext }
                exchange.responseHeaders.set("Content-Type", "text/event-stream")
                exchange.sendResponseHeaders(200, 0)
                exchange.responseBody.write("event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n".toByteArray())
                exchange.responseBody.flush()
            }
        }
        server.start()
        try {
            val gateway = Gateway("http://127.0.0.1:${server.address.port}")
            val store = MemorySessionStore().apply {
                value = TokenSession("old", "test@skiff.test", System.currentTimeMillis() + 600_000,
                    gateway.transport, gateway.clientId, refresh = "r0")
            }
            val refreshes = AtomicInteger()
            val auth = AuthClient(gateway, store, Transport { path, _, body, _ ->
                assertEquals("/oauth2/token", path)
                assertTrue(body!!.contains("refresh_token=r0"))
                refreshes.incrementAndGet()
                HttpReply(json("access_token" to "new", "refresh_token" to "r1", "expires_in" to 900))
            })
            auth.restore()
            val ready = CompletableDeferred<Unit>()
            val stream = launch {
                WorkspaceNotifications(auth, "owner").subscribe({}, { if (it == null) ready.complete(Unit) },
                    { error("Valid refresh must retain authentication") })
            }
            try { withTimeout(8_000) { ready.await() } } finally { stream.cancelAndJoin() }
            assertEquals(listOf("Bearer old", "Bearer new"), headers.toList())
            assertEquals(1, refreshes.get())
            assertEquals("r1", store.value?.refresh)
        } finally { server.stop(0) }
    }

    @Test fun foregroundRestartCancelsStalledStreamAndReopensWithCursorImmediately() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val workers = Executors.newCachedThreadPool()
        val release = CountDownLatch(1)
        val cursors = CopyOnWriteArrayList<String>()
        server.executor = workers
        server.createContext("/notifications/stream") { exchange ->
            exchange.use {
                cursors += exchange.requestHeaders.getFirst("Last-Event-ID").orEmpty()
                exchange.responseHeaders.set("Content-Type", "text/event-stream")
                exchange.sendResponseHeaders(200, 0)
                exchange.responseBody.write(("event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n" +
                    "id: 9\nevent: node.registered\ndata: ${event("9")}\n\n").toByteArray())
                exchange.responseBody.flush()
                release.await(10, TimeUnit.SECONDS) // Simulate a socket stuck in a read.
            }
        }
        server.start()
        try {
            val gateway = Gateway("http://127.0.0.1:${server.address.port}")
            val auth = AuthClient(gateway, MemorySessionStore().apply {
                value = TokenSession("token", "test@skiff.test", System.currentTimeMillis() + 600_000,
                    gateway.transport, gateway.clientId)
            })
            auth.restore()
            val notifications = WorkspaceNotifications(auth, "owner")
            val received = CompletableDeferred<Unit>()
            val previous = launch { notifications.subscribe({}, { if (it != null) received.complete(Unit) }, {}) }
            try { withTimeout(2_000) { received.await() } } finally { withTimeout(1_000) { previous.cancelAndJoin() } }

            val ready = CompletableDeferred<Unit>()
            val resumed = launch { notifications.subscribe({}, { if (it == null) ready.complete(Unit) }, {}) }
            try {
                withTimeout(1_500) { ready.await() }
                assertEquals(listOf("", "9"), cursors.toList())
            } finally { resumed.cancelAndJoin() }
        } finally {
            release.countDown()
            server.stop(0)
            workers.shutdownNow()
        }
    }

    @Test fun permanentReadFailureWaitsForAnotherEvent() = runBlocking {
        val changes = SnapshotInvalidations()
        val calls = Channel<Unit>(Channel.UNLIMITED)
        val job = launch {
            changes.run(10, onError = {}) {
                calls.send(Unit)
                throw ApiFailure(400)
            }
        }
        try {
            repeat(2) {
                changes.request()
                withTimeout(2000) { calls.receive() }
                kotlinx.coroutines.delay(100)
                assertTrue(calls.tryReceive().isFailure)
            }
        } finally { job.cancelAndJoin() }
    }

    @Test fun invalidationDuringSnapshotIsNotLost() = runBlocking {
        val invalidations = SnapshotInvalidations()
        val started = Channel<Int>(Channel.UNLIMITED)
        val releaseFirst = CompletableDeferred<Unit>()
        var loads = 0
        val job = launch {
            invalidations.run(60_000, onError = { throw it }) {
                started.send(++loads)
                if (loads == 1) releaseFirst.await()
            }
        }
        try {
            withTimeout(5_000) {
                repeat(20) { invalidations.request() }
                assertEquals(1, started.receive())
                repeat(20) { invalidations.request() }
                releaseFirst.complete(Unit)
                assertEquals(2, started.receive())
            }
            assertEquals(2, loads)
        } finally { job.cancelAndJoin() }
    }

    @Test fun nodeDeletionProtectedAndPreviewDeletesUnreferencedNode() = runBlocking {
        val endpoint = PreviewEndpoint(false)
        val repo = Repository(endpoint, "preview")
        val before = repo.load()
        assertFalse(before.canDeleteNode(Node("managed", "Server", true, emptyList(), "cloud", owned = true)))
        assertTrue(before.canDeleteNode(before.nodes.single { it.node_id == "demo-mac" }))
        assertTrue(before.canDeleteNode(before.nodes.single { it.node_id == "demo-ios" }))
        val blocked = runCatching { repo.deleteNode("cloud") }.exceptionOrNull() as ApiFailure
        assertEquals("CLOUD_NODE_PROTECTED", blocked.body.str("code"))
        repo.deleteNode("demo-mac")
        assertTrue(repo.load().nodes.none { it.node_id == "demo-mac" })
        assertTrue(repo.load().tasks.any { it.code == "T-001" })
        repo.deleteNode("demo-ios")
        assertTrue(repo.load().nodes.none { it.node_id == "demo-ios" })
    }

    @Test fun presenceRefreshCannotResurrectAnObservedDeletedRegistration() {
        val original = Node("phone", "Phone", true, emptyList(), created_at = "first")
        val registration = DeviceRegistration(original.node_id, original.created_at)
        assertTrue(registration.reconcile(listOf(original)))
        assertFalse(registration.reconcile(emptyList()))
        assertFalse(registration.reconcile(listOf(original.copy(created_at = "second"))))
        // A snapshot that missed the deletion but sees a new incarnation also fences the old heartbeat.
        val missed = DeviceRegistration(original.node_id, original.created_at)
        assertFalse(missed.reconcile(listOf(original.copy(created_at = "second"))))
        val explicit = DeviceRegistration(original.node_id, original.created_at)
        explicit.remove()
        assertFalse(explicit.reconcile(listOf(original)))
    }
}
