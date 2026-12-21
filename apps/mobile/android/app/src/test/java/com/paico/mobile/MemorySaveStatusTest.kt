package com.paico.mobile

import com.sun.net.httpserver.HttpServer
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.*
import org.junit.Test
import java.net.InetSocketAddress
import java.util.concurrent.atomic.AtomicInteger

class MemorySaveStatusTest {
    @Test fun operationAndProvenance() = runBlocking {
        val tracker = MemorySaveStatusTracker(this) {}
        for ((op, zh, en) in listOf(Triple("add", "已保存 1 条长期记忆", "1 long-term memory saved"),
            Triple("update", "已更新长期记忆", "Memory updated"), Triple("forget", "已移除长期记忆", "Memory removed"))) {
            val event = memorySaveStatusEvent("s", "saved", count = 1, summary = "Memory saved.")
            event.payload.addProperty("operation", op)
            tracker.accept(event)
            assertEquals(zh, tracker.current["s"]?.label(false))
            assertEquals(en, tracker.current["s"]?.accessibilityLabel(true))
        }
        tracker.accept(memorySaveStatusEvent("s", "saved", count = 1, summary = "Long-term memory removed."))
        assertEquals("2 memories removed", tracker.current["s"]?.label(true))
        tracker.clearAll()
        fun change(source: String) = Bot.from(json("memory_change" to json("at" to "2026-12-20T02:00:00.123456+00:00", "source" to source))).memory_change!!
        assertTrue(change("chat").label(false)!!.endsWith("对话保存"))
        assertTrue(change("upkeep").label(true)!!.endsWith("Auto-organized"))
        assertNull(change("device").label(true))
        assertNull(Bot.from(json()).memory_change)
    }

    @Test fun burstMergesMatchingSuccessesOnlyAndKeepsReasonsTransient() = runBlocking {
        val tracker = MemorySaveStatusTracker(this) {}
        repeat(14) { tracker.accept(memorySaveStatusEvent("s", "saved", count = 1, summary = "已保存长期记忆")) }
        assertEquals("已保存 14 条长期记忆", tracker.current["s"]?.label(false))
        tracker.accept(memorySaveStatusEvent("s", "saved", count = 1, summary = "已更新长期记忆"))
        assertEquals(1, tracker.current["s"]?.count)
        assertEquals("Memory updated", tracker.current["s"]?.label(true))
        tracker.accept(memorySaveStatusEvent("s", "noop", summary = "内容相同"))
        assertEquals("内容相同", tracker.current["s"]?.label(false))
        tracker.accept(memorySaveStatusEvent("s", "rejected", summary = "等待结果"))
        assertEquals("长期记忆未写入：等待结果", tracker.current["s"]?.label(false))
        tracker.clearSession("s")
        assertTrue(tracker.current.isEmpty())
    }


    @Test fun savingThenSavedAutoClearsAndRetainsAccessibilitySummary() = runBlocking {
        assertEquals(90_000L, MemorySaveStatusTracker.SAVING_FALLBACK_MILLIS)
        assertEquals(3_000L, MemorySaveStatusTracker.SAVED_AUTO_CLEAR_MILLIS)

        var state = emptyMap<String, MemorySaveHint>()
        val tracker = MemorySaveStatusTracker(
            scope = this,
            savingFallbackMillis = 500L,
            savedAutoClearMillis = 120L,
            onStateChanged = { state = it }
        )

        assertTrue(tracker.accept(memorySaveStatusEvent("s-1", "saving", changed = false, botId = "bot-1", id = "1")))
        val saving = state["s-1"]
        assertNotNull(saving)
        assertEquals(MemorySavePhase.Saving, saving!!.phase)
        assertEquals("正在保存记忆…", saving.label(false))
        assertEquals("Saving memory…", saving.label(true))
        assertEquals("正在保存记忆…", saving.accessibilityLabel(false))
        assertEquals("Saving memory…", saving.accessibilityLabel(true))

        assertTrue(
            tracker.accept(
                memorySaveStatusEvent(
                    sessionId = "s-1",
                    status = "saved",
                    changed = true,
                    botId = "bot-1",
                    count = 2,
                    summary = "新增：长期规则；更正：旧偏好",
                    id = "2"
                )
            )
        )
        val saved = state["s-1"]
        assertNotNull(saved)
        assertEquals(MemorySavePhase.Saved, saved!!.phase)
        assertEquals(2, saved.count)
        assertEquals("已保存 2 条长期记忆", saved.label(false))
        assertEquals("2 long-term memories saved", saved.label(true))
        assertEquals("已保存 2 条长期记忆：新增：长期规则；更正：旧偏好", saved.accessibilityLabel(false))
        assertEquals("2 long-term memories saved", saved.accessibilityLabel(true))

        delay(220L)
        assertTrue(state.isEmpty())
        assertTrue(tracker.current.isEmpty())
    }

    @Test fun savedWithChangedFalseClearsImmediatelyLikeIdle() = runBlocking {
        var state = emptyMap<String, MemorySaveHint>()
        val tracker = MemorySaveStatusTracker(
            scope = this,
            savingFallbackMillis = 1_000L,
            savedAutoClearMillis = 1_000L,
            onStateChanged = { state = it }
        )

        tracker.accept(memorySaveStatusEvent("s-1", "saving", changed = false, botId = "bot-1", id = "1"))
        assertEquals(MemorySavePhase.Saving, state["s-1"]?.phase)

        tracker.accept(memorySaveStatusEvent("s-1", "saved", changed = false, botId = "bot-1", id = "2"))
        assertNull(state["s-1"])
        assertTrue(state.isEmpty())
    }

    @Test fun savingThenIdleClearsImmediatelyAndCancelsPendingTimer() = runBlocking {
        var state = emptyMap<String, MemorySaveHint>()
        val tracker = MemorySaveStatusTracker(
            scope = this,
            savingFallbackMillis = 150L,
            savedAutoClearMillis = 150L,
            onStateChanged = { state = it }
        )

        tracker.accept(memorySaveStatusEvent("s-1", "saving", changed = false, botId = "bot-1", id = "1"))
        assertEquals(MemorySavePhase.Saving, state["s-1"]?.phase)

        tracker.accept(memorySaveStatusEvent("s-1", "idle", changed = false, botId = "bot-1", id = "2"))
        assertTrue(state.isEmpty())

        // Re-entering saving before the old 150ms window finishes must not be cleared by the canceled timer.
        delay(80L)
        tracker.show(MemorySaveHint("s-1", "bot-1", MemorySavePhase.Saving), autoClearMillis = 400L)
        delay(100L)
        assertEquals(MemorySavePhase.Saving, state["s-1"]?.phase)
        tracker.clearAll()
        assertTrue(state.isEmpty())
    }

    @Test fun savingFallbackExpiresWhenNoTerminalEventArrives() = runBlocking {
        var state = emptyMap<String, MemorySaveHint>()
        val tracker = MemorySaveStatusTracker(
            scope = this,
            savingFallbackMillis = 120L,
            savedAutoClearMillis = 120L,
            onStateChanged = { state = it }
        )

        tracker.accept(memorySaveStatusEvent("s-stuck", "saving", changed = false, botId = "bot-1", id = "1"))
        assertEquals(MemorySavePhase.Saving, state["s-stuck"]?.phase)

        delay(220L)
        assertNull(state["s-stuck"])
        assertTrue(state.isEmpty())
    }

    @Test fun crossSessionIsolationAndPayloadValidation() = runBlocking {
        var state = emptyMap<String, MemorySaveHint>()
        val tracker = MemorySaveStatusTracker(
            scope = this,
            savingFallbackMillis = 500L,
            savedAutoClearMillis = 120L,
            onStateChanged = { state = it }
        )

        tracker.accept(memorySaveStatusEvent("s-1", "saving", changed = false, botId = "bot-1", id = "1"))
        tracker.accept(memorySaveStatusEvent("s-2", "saved", changed = true, botId = "bot-2", count = 1, summary = "偏好", id = "2"))

        assertEquals(MemorySavePhase.Saving, state["s-1"]?.phase)
        assertEquals(MemorySavePhase.Saved, state["s-2"]?.phase)
        assertNull(state["s-3"])

        // Mismatched resource_id vs payload.session_id or wrong resource_type are ignored.
        assertFalse(
            tracker.accept(
                WorkspaceEvent(
                    id = "3",
                    type = MEMORY_SAVE_EVENT_TYPE,
                    resourceId = "s-1",
                    payload = json("session_id" to "s-2", "status" to "idle", "changed" to false),
                    resourceType = "session"
                )
            )
        )
        assertFalse(
            tracker.accept(
                WorkspaceEvent(
                    id = "4",
                    type = MEMORY_SAVE_EVENT_TYPE,
                    resourceId = "s-1",
                    payload = json("session_id" to "s-1", "status" to "idle", "changed" to false),
                    resourceType = "project"
                )
            )
        )
        assertEquals(MemorySavePhase.Saving, state["s-1"]?.phase)

        // s-2 saved auto-clears without affecting s-1 saving.
        delay(220L)
        assertNull(state["s-2"])
        assertEquals(MemorySavePhase.Saving, state["s-1"]?.phase)

        // Clearing s-1 does not affect a newly added s-3.
        tracker.accept(memorySaveStatusEvent("s-3", "saving", changed = false, botId = "bot-3", id = "5"))
        tracker.accept(memorySaveStatusEvent("s-1", "idle", changed = false, botId = "bot-1", id = "6"))
        assertNull(state["s-1"])
        assertEquals(MemorySavePhase.Saving, state["s-3"]?.phase)
        tracker.clearAll()
    }

    @Test fun sseDecodingNeverInvalidatesWorkspaceOrNotificationCenterAndClearsOnReconnect() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val attempt = AtomicInteger()
        val firstBatchDelivered = CompletableDeferred<Unit>()
        val reconnected = CompletableDeferred<Unit>()
        server.createContext("/notifications/stream") { exchange ->
            exchange.use {
                val n = attempt.incrementAndGet()
                exchange.responseHeaders.set("Content-Type", "text/event-stream; charset=utf-8")
                exchange.sendResponseHeaders(200, 0)
                if (n == 1) {
                    val data = json(
                        "event_id" to "101",
                        "user_id" to "owner",
                        "type" to "memory.save.status",
                        "resource_type" to "session",
                        "resource_id" to "s-1",
                        "payload" to json(
                            "bot_id" to "bot-1",
                            "session_id" to "s-1",
                            "status" to "saving",
                            "changed" to false
                        )
                    ).toString()
                    exchange.responseBody.write(
                        ("event: ready\ndata: {\"protocol_version\":1}\n\n" +
                            "id: 101\nevent: memory.save.status\ndata: $data\n\n").toByteArray()
                    )
                    exchange.responseBody.flush()
                    // Hold stream briefly until client receives the saving frame, then EOF to simulate disconnect.
                    runBlocking { withTimeout(3_000) { firstBatchDelivered.await() } }
                } else {
                    exchange.responseBody.write("event: ready\ndata: {\"protocol_version\":1}\n\n".toByteArray())
                    exchange.responseBody.flush()
                    runBlocking { withTimeout(3_000) { reconnected.await() } }
                }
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

            var hints = emptyMap<String, MemorySaveHint>()
            val tracker = MemorySaveStatusTracker(this, onStateChanged = { hints = it })
            var notifications = NotificationCenterState()
            var workspaceInvalidations = 0
            var disconnectedSeen = false
            var readyCount = 0

            val job = launch {
                WorkspaceNotifications(auth, "owner").subscribe(
                    onConnection = { connected ->
                        if (!connected) {
                            disconnectedSeen = true
                            tracker.clearAll()
                        }
                    },
                    onEvent = { event ->
                        if (event == null) {
                            readyCount++
                            tracker.clearAll()
                            if (readyCount == 2) reconnected.complete(Unit)
                        } else {
                            notifications = notifications.event(event)
                            if (event.type == MEMORY_SAVE_EVENT_TYPE) {
                                tracker.accept(event)
                                firstBatchDelivered.complete(Unit)
                            }
                            if (event.invalidatesWorkspace()) workspaceInvalidations++
                        }
                    },
                    onUnauthorized = { error("Unexpected 401") }
                )
            }
            try {
                withTimeout(5_000) { firstBatchDelivered.await() }
                assertEquals(MemorySavePhase.Saving, hints["s-1"]?.phase)
                assertEquals(0, workspaceInvalidations)
                assertFalse(notifications.hasPending)
                assertTrue(notifications.pending.isEmpty())
                assertTrue(notifications.toasts.isEmpty())

                withTimeout(8_000) { reconnected.await() }
                assertTrue(disconnectedSeen)
                assertTrue(hints.isEmpty())
            } finally {
                job.cancelAndJoin()
                tracker.clearAll()
            }
        } finally {
            server.stop(0)
        }
    }
}
