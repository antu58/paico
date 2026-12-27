package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class MemoryUpdateTest {
    private fun update(id: String = "m", added: Any = 1, edited: Int = 0, removed: Int = 0) =
        json("id" to id, "session_id" to "s", "role" to "system", "status" to "sent", "content" to "",
            "created_at" to "2026-12-25T09:00:00Z",
            "memory_update" to json("added" to added, "edited" to edited, "removed" to removed))

    private fun compact(id: String = "m", count: Any? = 18) = update(id).apply {
        remove("memory_update")
        add("context_compaction", json("summarized_messages" to count))
    }

    private fun session(vararg rows: JsonObject) = json("id" to "s", "bot_id" to "b", "active_turn_id" to "t",
        "last_message_preview" to "hello", "messages" to rows)

    @Test fun copyAndAccessibility() {
        fun counts(vararg parts: Int) = Conversation.from(session(update(added = parts[0], edited = parts[1],
            removed = parts[2]))).messages.single().memoryUpdate!!
        assertEquals("记忆已更新 · 已添加 1 项", counts(1, 0, 0).label(false))
        assertEquals("Memory updated · 1 edited", counts(0, 1, 0).label(true))
        assertEquals("记忆已更新 · 已移除 2 项", counts(0, 0, 2).label(false))
        assertEquals("Memory updated · 1 added, 2 removed", counts(1, 0, 2).label(true))
        assertEquals("记忆已更新 · 已更正 1 项、已移除 2 项", counts(0, 1, 2).label(false))
        assertEquals("Memory updated · 1 change", counts(1, 0, 0).summary(true))
        assertEquals("记忆已更新 · 共变更 4 项", counts(1, 1, 2).summary(false))
        assertEquals("Memory updated · 1 added, 1 edited, 2 removed", counts(1, 1, 2).label(true))
    }

    @Test fun onlyValidatedSystemRowsSurvive() {
        val invalid = listOf(update(added = 0), update(added = -1), update(added = "1"), update(added = 0.3),
            update(added = true), update(id = ""), update().apply { addProperty("session_id", "other") },
            update().apply { addProperty("status", "failed") }, update().apply { remove("status") },
            update().apply { addProperty("content", "private-marker") },
            update().apply { addProperty("created_at", "invalid") },
            update().apply { obj("memory_update")!!.remove("edited") },
            update().apply { addProperty("memory_update", "malformed") })
        for (row in invalid) assertTrue(Conversation.from(session(row)).messages.isEmpty())
        val normal = update("user").apply { addProperty("role", "user"); addProperty("content", "hello") }
        val plain = Message("system", "Date", "date").wire()
        val valid = update().apply { obj("memory_update")!!.addProperty("summary", "private-marker") }
        val chat = Conversation.from(session(normal, plain, valid))
        assertEquals(listOf("hello", "Date", ""), chat.messages.map { it.text })
        assertEquals(1, chat.messages.count { it.memoryUpdate != null })
        assertFalse(chat.toString().contains("private-marker"))
        assertFalse(chat.wire().toString().contains("private-marker"))
        assertEquals(chat.messages, Conversation.from(chat.wire()).messages)
    }

    @Test fun contextCompletionRequiresExplicitSuccessAndInteger() {
        fun visible(row: JsonObject) = chatTimeline(Conversation.from(session(row)).messages, null)
        val bad = listOf(null, false, true, 0, -2, 1.5, "1", json(), json("unknown" to 18), listOf(1))
        val invalid = bad.map { compact(count = it) } +
            bad.map { compact().apply { add("context_compaction", gson.toJsonTree(it)) } } +
            listOf("status", "context_compaction").map { compact().apply { remove(it) } } +
            listOf("failed", "queued", "Sent", "unknown", "", null, listOf("sent")).map { compact().apply { add("status", gson.toJsonTree(it)) } } +
            compact().apply { addProperty("session_id", "other") }
        invalid.forEach { assertTrue(it.toString(), visible(it).isEmpty()) }
        for (role in listOf("user", "assistant", "unknown")) {
            val text = compact().apply { addProperty("role", role); addProperty("content", "hello") }
            assertEquals(Message.from(text), visible(text).single())
        }
        val plain = compact(count = true).apply { addProperty("content", "Earlier context summarized") }
        assertEquals(Message.from(plain), visible(plain).single())
        val note = compact().apply { addProperty("content", "private-marker"); addProperty("turn_id", "private-marker") }
        for (main in listOf(true, false)) {
            val chat = Conversation.from(session(compact(count = "bad"), note, compact("second"), update("memory"))
                .apply { addProperty("is_main", main) })
            assertFalse(chat.wire().toString().contains("private-marker"))
            val rows = chatTimeline(chat.messages, null)
            assertEquals(listOf("m", "memory", "second"), rows.map { it.id })
            assertTrue(rows.all { it.text.isEmpty() })
            assertEquals(MemoryUpdate(1, 0, 0), rows[1].memoryUpdate)
            assertEquals(chat.messages, Conversation.from(chat.wire()).messages)
        }
    }

    @Test fun engineSwitchAndMemoryTakePriority() {
        val engine = compact("switch").apply { add("engine_switch", gson.toJsonTree(EngineSwitch("codex", "agy", "legacy"))) }
        val memory = update().apply { add("context_compaction", compact()["context_compaction"]) }
        val rows = Conversation.from(session(engine, memory)).messages
        assertEquals(Message.from(engine), rows.first())
        assertEquals(Conversation.from(session(update())).messages, chatTimeline(rows, null))
    }

    @Test fun contextEventsOnlyInvalidateAndReadBack() {
        val payload = compact().apply {
            listOf("id", "content", "status").forEach { remove(it) }
            addProperty("operation", "insert")
        }
        val cursor = EventCursor("owner")
        val initial = session(Message("user", "hello", "u", turnId = "t").wire())
        var workspace = mergeWorkspace(Workspace(), json("sessions" to listOf(initial)), full = true)
        val start = LiveChatStreams().accept(WorkspaceEvent("40", "chat.stream.start", "s",
            json("session_id" to "s", "bot_id" to "b", "turn_id" to "t", "seq" to 0)), now = 1000)
        val live = start.accept(WorkspaceEvent("41", "chat.stream.delta", "s",
            json("session_id" to "s", "bot_id" to "b", "turn_id" to "t", "seq" to 1, "delta" to "typing")))
        for (id in listOf("42", "43")) {
            val frame = SseFrame("message.created", id, json("event_id" to id, "type" to "message.created",
                "user_id" to "owner", "resource_type" to "message", "resource_id" to "m", "payload" to payload).toString())
            assertNull(EventCursor("other").accept(frame))
            val event = cursor.accept(frame)!!
            assertTrue(event.invalidatesWorkspace())
            assertEquals("m", event.resourceId)
            assertEquals(NotificationCenterState(), NotificationCenterState().event(event))
            val changed = session(compact(), compact("a"), compact()).apply {
                add("changed_message_ids", gson.toJsonTree(listOf(event.resourceId, "a")))
            }
            workspace = mergeWorkspace(workspace, json("sessions" to listOf(changed), "session_ids" to listOf("s")))
            val chat = workspace.sessions.single()
            assertEquals("hello", chat.preview)
            assertFalse(chat.unread)
            assertEquals("t", chat.activeTurnId)
            assertEquals(1000L, start.reconcile(workspace.sessions, emptyMap(), start.activeTurns).entries["s"]?.thinkingSince)
            val reply = live.reconcile(workspace.sessions, emptyMap(), live.activeTurns).message("s")
            val rows = chatTimeline(chat.messages, reply)
            assertEquals(listOf("u", "a", "m", "stream-t"), rows.map { it.id })
            assertEquals("typing", rows.last().text)
        }
    }

    @Test fun mixedTiesAndEmptyRows() {
        val date = "2026-12-25T09:00:00Z"
        fun line(id: String) = Message("assistant", "hello", id, createdAt = date).wire()
        val empty = Message("system", "", "empty").wire().apply { add("memory_update", com.google.gson.JsonNull.INSTANCE) }
        val rows = Conversation.from(session(line("z"), line("b"), line("a"), empty)).messages
        assertEquals(listOf("z", "b", "a"), chatTimeline(rows, null).map { it.id })
        val note = Conversation.from(session(update("m"))).messages.single()
        assertEquals(listOf("a", "b", "m", "z"), chatTimeline(rows + note, null).map { it.id })
    }

    @Test fun preservePositionForMemoryOnlyInsertions() {
        val note = Conversation.from(session(update())).messages.single()
        val ask = Message("user", "hello", "u")
        val live = Message("assistant", "typing", "live")
        val before = listOf(ask, live)
        val after = listOf(ask, note, live)
        assertTrue(after.onlyPillsInserted(before, 1))
        val both = after + Conversation.from(session(compact("other"))).messages
        assertTrue(both.onlyPillsInserted(after, 1))
        assertTrue(both.onlyPillsInserted(before, 2))
        assertTrue(after.reversed().onlyPillsInserted(before, 1))
        assertFalse(after.onlyPillsInserted(before, 2))
        assertFalse(after.onlyPillsInserted(listOf(ask), 2))
        assertFalse(after.onlyPillsInserted(after, 0))
        assertFalse((before + live.copy(id = "reply")).onlyPillsInserted(before, 1))
    }

    @Test fun reconnectDeltaAndLiveTextCoexist() {
        val payload = update().apply { addProperty("operation", "insert") }
        val frame = SseFrame("message.created", "21", json("event_id" to "21", "type" to "message.created",
            "user_id" to "owner", "resource_id" to "m", "resource_type" to "message", "payload" to payload).toString())
        val cursor = EventCursor("owner")
        assertNull(EventCursor("other").accept(frame))
        val event = cursor.accept(frame)!!
        assertNull(cursor.accept(frame))
        assertEquals("21", cursor.lastEventId)
        assertTrue(event.invalidatesWorkspace())
        assertEquals("s", event.payload.str("session_id"))
        assertEquals("m", event.resourceId)
        assertFalse(event.payload.has("memory_update"))
        assertEquals(NotificationCenterState(), NotificationCenterState().event(event))
        val legacy = SseFrame("memory.save.status", "22", json("event_id" to "22", "type" to "memory.save.status",
            "user_id" to "owner", "resource_id" to "s", "payload" to json("status" to "saved")).toString())
        assertNull(cursor.accept(legacy))
        assertEquals("21", cursor.lastEventId)
        val user = Message("user", "hello", "u", turnId = "t").wire()
        val initial = json("sessions" to listOf(session(user)))
        val changed = session(update("z").apply { addProperty("created_at", "2026-12-25T09:01:00Z") }, update(),
            update("a"), update()).apply { add("changed_message_ids", gson.toJsonTree(listOf("a", "z", "m"))) }
        val delta = json("sessions" to listOf(changed), "session_ids" to listOf("s"))
        var workspace = mergeWorkspace(Workspace(), initial, full = true)
        repeat(2) { workspace = mergeWorkspace(workspace, delta) }
        val chat = workspace.sessions.single()
        assertFalse(chat.unread)
        assertEquals("hello", chat.preview)
        assertEquals("hello", chat.realMessages.single().text)
        val streams = LiveChatStreams().accept(WorkspaceEvent("20", "chat.stream.snapshot", "s",
            json("session_id" to "s", "bot_id" to "b", "turn_id" to "t", "seq" to 1, "text" to "Still typing")))
        val live = streams.reconcile(workspace.sessions, emptyMap(), streams.activeTurns).message("s")
        val timeline = chatTimeline(chat.messages, live)
        assertEquals(listOf("u", "a", "m", "z", "stream-t"), timeline.map { it.id })
        assertEquals("Still typing", timeline.last().text)
    }

    @Test fun overlappingHistoryAndAccountSwitch() = runBlocking {
        var owner = "first"
        val repo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?) = when {
                path == "/api/me" -> json("user_id" to owner, "subject" to owner)
                path.startsWith("/api/v1/workspace?") -> json("cursor" to owner, "sessions" to listOf(
                    if (owner == "first") session(update(), compact("context")) else session()))
                path.endsWith("&message_id=old") || path.endsWith("&before_cursor=prior") ->
                    json("items" to listOf(update("old").apply { addProperty("created_at", "2026-12-24T09:00:00Z") }, compact("context"), update()))
                path.startsWith("/api/v1/sessions/s/messages?") -> json("items" to listOf(compact("context"), update()), "next_before_cursor" to "prior")
                else -> error(path)
            }
        }, "preview")
        val first = repo.load()
        val history = repo.conversationHistory("s", through = "old").messages
        val recent = repo.conversationHistory("s")
        val earlier = repo.conversationHistory("s", before = recent.before)
        val combined = first.sessions.single().copy(messages = recent.messages).extendHistory(earlier, newer = false)
        assertEquals(history, combined.messages)
        assertEquals(listOf("old", "context", "m"), chatTimeline(history, null).map { it.id })
        assertEquals(first.sessions.single().messages.toSet(), history.drop(1).toSet())
        owner = "second"
        assertTrue(repo.load(first).sessions.single().messages.isEmpty())
    }
}
