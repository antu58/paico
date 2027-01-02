package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import org.commonmark.ext.gfm.tables.TablesExtension
import org.commonmark.renderer.html.HtmlRenderer
import org.junit.Assert.*
import org.junit.Test

class SyncDeltaTest {
    @Test fun activitySnapshotOutranksALateWorker() {
        val idle = RuntimeActivity(false, false, 0, 0, 0, 0)
        val session = Conversation("s", "bot", revision = 12, unreadCount = 1, runtimeActivity = idle)
        val stale = Workspace(workers = listOf(Worker("w", "bot", "", "running", "", "", session_id = "s")))
        assertEquals(SessionRingState.CompletedUnread, sidebarRingState(session, stale))
        val busy = session.copy(runtimeActivity = idle.copy(running = true, running_workers = 1))
        assertEquals(SessionRingState.Running, sidebarRingState(busy, Workspace()))
        assertEquals(SessionRingState.NeedsYou, sidebarRingState(busy.copy(needsYou = true), stale))
    }

    @Test fun singleConversationStatus() {
        for (topic in listOf(null, "active", "archived")) {
            val busy = Conversation("s", "bot", isMain = topic == null, topicStatus = topic,
                status = "running", revision = 5, unreadCount = 2)
            val workspace = Workspace(sessions = listOf(busy))
            fun label(row: Conversation, english: Boolean = true) =
                sidebarRingState(row, workspace).label(english)
            assertEquals("Needs you", label(busy.copy(needsYou = true)))
            assertEquals("Running", label(busy))
            assertEquals("进行中", label(busy, false))
            val done = busy.copy(status = "idle", revision = 6)
            assertEquals("Completed, unread", label(done))
            val read = SessionBook(workspace.sessions).read(busy.id).sessions.single()
            assertEquals("Running", label(read))
            val stopped = read.copy(status = "idle", revision = 7)
            val after = mergeWorkspace(Workspace(sessions = listOf(stopped)),
                json("sessions" to listOf(done.wire())))
            assertEquals(SessionRingState.CompletedRead, sidebarRingState(after.sessions.single(), after))
            assertFalse(after.sessions.single().unread)
        }
    }

    @Test fun conversationOrder() {
        val newer = session("s").apply { addProperty("revision", 8); addProperty("title", "now") }
        val old = session("s").apply { addProperty("revision", 4); addProperty("title", "before") }
        val initial = Workspace(sessions = listOf(Conversation.from(newer)))
        assertEquals("now", mergeWorkspace(initial, json("sessions" to listOf(old))).sessions.single().title)
        fun row(id: String, position: Long) = Message.from(json("role" to if (id == "question") "user" else "assistant",
            "id" to id, "position" to position))
        assertEquals(listOf("question", "reply"), chatTimeline(listOf(row("reply", 4), row("question", 2)), null).map { it.id })
    }

    @Test fun aChangedCardDoesNotMoveTheLiveTailOrReopenAnOldDecision() {
        val target = Message("assistant", "Confirm", "target", position = 3)
        val tail = Message("assistant", "Latest", "latest", position = 3000)
        val window = MessageWindow(listOf(target), "p2", "p6")
        val session = Conversation("s", "b", messages = listOf(tail), window = window, revision = 3020)
        fun delta(before: Conversation, revision: Long, rows: List<Message>): Conversation {
            val patch = before.copy(messages = rows, revision = revision).wire()
            patch.add("changed_message_ids", gson.toJsonTree(listOf("target")))
            return mergeWorkspace(Workspace(sessions = listOf(before)), json("sessions" to listOf(patch))).sessions.single()
        }
        val settled = delta(session, 3021, listOf(target.copy(card_status = "denied")))
        assertEquals("denied", settled.message("target")?.card_status)
        assertEquals(listOf(tail), settled.messages)
        assertEquals(settled, delta(settled, 3020, listOf(target)))
        assertTrue(delta(settled, 3022, emptyList()).visibleMessages.isEmpty())
    }

    @Test fun oldStreamsCannotReplaceTheCurrentTurn() {
        val start = event("start", 0).apply { payload.addProperty("turn_revision", 8); payload.addProperty("waiting_ms", 4400) }
        val active = LiveChatStreams().accept(start, 20_000)
        assertEquals(15_600L, active.entries["s"]?.thinkingSince)
        val restored = requireNotNull(LiveChatStream.from(start.payload))
        assertEquals(15_600L, LiveChatStreams().restore(listOf(restored), emptyMap(), 20_000).entries["s"]?.thinkingSince)
        assertNull(LiveChatStream.from(start.payload.deepCopy().apply { addProperty("waiting_ms", -1) }))
        val stale = event("snapshot", 12, text = "old", turn = "old").apply { payload.addProperty("turn_revision", 4) }
        val other = event("start", 0, turn = "next").apply { payload.addProperty("turn_revision", 9); payload.addProperty("bot_id", "other") }
        for (frame in listOf(stale, other, event("start", 0, turn = "legacy"))) assertEquals(active, active.accept(frame))
        val live = active.accept(event("delta", 1, "body").apply {
            payload.addProperty("turn_revision", 8)
            payload.addProperty("thinking_ms", 4600)
        })
        assertEquals("4600", live.message("s")?.wire()?.str("thinking_ms"))
        val end = event("end", 2).apply {
            payload.addProperty("turn_revision", 8)
            payload.addProperty("status", "completed")
            payload.addProperty("message_id", "reply")
        }
        val chat = Conversation("s", "b", turnRevision = 8, activeTurnId = "t")
        assertEquals("body", live.accept(end).entryFor(chat)?.stream?.text)
        assertNull(live.accept(end).foregroundTurn(chat))
        val closed = Conversation.from(session("s").apply { addProperty("turn_revision", 8) })
        assertNull(live.reconcile(listOf(closed), emptyMap()).message("s"))
        val canceled = live.accept(event("end", 2).apply {
            payload.addProperty("turn_revision", 8)
            payload.addProperty("status", "canceled")
        })
        assertNull(canceled.accept(start).message("s"))
    }

    @Test fun windowedDeltaPreservesHistoryAndRemovesOnlyExplicitIds() {
        val sent = Message("user", "Hi", "sent", turnId = "claimed")
        val row = Conversation("s", "b", messages = listOf(sent), beforeCursor = "older")
        fun patch(ids: List<String>, messages: List<JsonObject> = emptyList()) =
            mergeWorkspace(Workspace(sessions = listOf(row)), json("sessions" to listOf(
                session("s", messages).apply { add("changed_message_ids", gson.toJsonTree(ids)) }
            ))).sessions.single()
        assertEquals(listOf(sent), patch(emptyList()).messages)
        assertEquals("older", patch(emptyList()).beforeCursor)
        assertEquals(listOf(sent), patch(listOf("sent"), listOf(sent.copy(status = "queued").wire())).messages)
        assertTrue(patch(listOf("sent")).messages.isEmpty())
    }

    @Test fun devicesResumeAndCoalesceWithRealtimeEvents() = runBlocking {
        assertTrue((null as WorkspaceEvent?).refreshesNodes())
        for (type in listOf("node.updated", "node.deleted")) {
            assertTrue(WorkspaceEvent("1", type, "n", json(), "").refreshesNodes())
        }
        val changes = SnapshotInvalidations()
        var snapshots = 0
        var running = false
        val worker = launch {
            changes.run(100, { throw it }) {
                assertFalse(running)
                running = true
                delay(30)
                snapshots++
                running = false
            }
        }
        repeat(2) { round ->
            repeat(3) { changes.request() }
            withTimeout(1000) { while (snapshots == round) delay(5) }
            delay(150)
            assertEquals(round + 1, snapshots)
        }
        worker.cancelAndJoin()
    }

    private fun session(id: String, messages: List<JsonObject> = emptyList(), engine: String? = null) =
        json("id" to id, "bot_id" to "b", "messages" to messages, "chat_engine" to engine)

    @Test fun partialRequestsKeepOtherSessionsAndDomainsAndFallbackOnExpiredCursor() = runBlocking {
        val calls = mutableListOf<String>()
        var expire = false
        val endpoint = object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                calls += path
                return when {
                    path == "/api/me" -> json("subject" to "subject", "user_id" to "account")
                    path.substringBefore('?') == "/api/v1/workspace" -> json("cursor" to "c1",
                        "nodes" to listOf(json("node_id" to "node", "name" to "Device", "device_type" to "desktop", "online" to false)),
                        "sessions" to listOf(session("a"), session("b", engine = "codex")))
                    path == "/api/v1/workspace/delta?since=c1&message_limit=48&domains=nodes" ->
                        json("cursor" to "c2", "nodes" to listOf(json("node_id" to "node", "name" to "Device", "device_type" to "desktop", "online" to true)))
                    path == "/api/v1/workspace/delta?since=c2&message_limit=48&session_ids=a" ->
                        json("cursor" to "c3", "session_ids" to listOf("a"), "sessions" to listOf(session("a", listOf(json("id" to "message", "role" to "assistant", "content" to "Answer")), "agy")))
                    path == "/api/v1/workspace/delta?since=c3&message_limit=48&session_ids=b" ->
                        if (expire) json("resync_required" to true)
                        else json("cursor" to "c4", "session_ids" to listOf("b"), "sessions" to emptyList<Any>())
                    else -> error("Unexpected path: $path")
                }
            }
        }
        val repo = Repository(endpoint, "test@example.test")
        val initial = repo.load()
        val online = repo.load(initial, refreshNodes = true, refreshIdentity = false)
        assertEquals(initial.sessions, online.sessions)
        assertTrue(online.nodes.single().online)
        val updated = repo.load(online, sessionIds = setOf("a"), refreshIdentity = false)
        assertEquals("Answer", updated.sessions.single { it.id == "a" }.messages.single().text)
        assertEquals("agy", updated.sessions.single { it.id == "a" }.chatEngine)
        assertEquals("codex", updated.sessions.single { it.id == "b" }.chatEngine)
        assertEquals(initial.sessions.single { it.id == "b" }, updated.sessions.single { it.id == "b" })
        assertEquals(online.nodes, updated.nodes)
        assertEquals(listOf("/api/me", "/api/v1/workspace?message_limit=48", "/api/v1/workspace/delta?since=c1&message_limit=48&domains=nodes",
            "/api/v1/workspace/delta?since=c2&message_limit=48&session_ids=a"), calls)
        assertEquals(listOf("a"), repo.load(updated, sessionIds = setOf("b"), refreshIdentity = false).sessions.map { it.id })
        expire = true
        assertEquals(initial, repo.load(updated, sessionIds = setOf("b"), refreshIdentity = false))
        assertEquals(2, calls.count { it == "/api/v1/workspace?message_limit=48" })
    }

    private fun event(type: String, seq: Int, delta: String? = null, text: String? = null, turn: String = "t") =
        WorkspaceEvent("1", "chat.stream.$type", "s", json("session_id" to "s", "bot_id" to "b",
            "turn_id" to turn, "seq" to seq, "delta" to delta, "text" to text), "session")

    @Test fun streamParserRetainsClosedNodesAndResetsOnRewrite() {
        val parser = StreamingMarkdown()
        val first = parser.blocks("段落\n\n").single()
        var source = "段落\n\n"
        repeat(100) {
            source += "正文 $it\n\n"
            val next = parser.blocks(source)
            assertTrue(first === next.first())
            assertEquals(it + 2, next.size)
        }
        assertTrue(first !== parser.blocks("改写").single())
        assertEquals(1, parser.blocks("```\ncode\n\ncode\n```").size)
        val report = "# 标题\n\n- **列表**\n  - 子项\n\n```sh\nls\n\npwd\n```\n\n"
        val closed = parser.blocks(report + "说明")
        assertEquals(4, closed.size)
        repeat(100) {
            val next = parser.blocks(report + "说明\n\n|A|B|\n|---|---|\n|1|$it|")
            assertTrue(closed.take(3).indices.all { i -> closed[i] === next[i] })
            assertEquals(5, next.size)
        }
        val label = "[see][target]\n\n"
        parser.blocks(label)
        assertTrue(parser.blocks(label + "[target]: https://example.org").first().firstChild is org.commonmark.node.Link)
    }

    @Test fun streamParserMatchesEachPrefix() {
        val source = "- 第一项\n\n- 第二项\n\n  - 子项\n\n1. 起点\n\n2. 终点\n\n" +
            "> 引用\n\n> 继续\n\n```sh\nls\n\npwd\n```\n\n正文\n\n| A | B |\n|---|---|\n|1|2|\n\n" +
            "[链接][target]\n\n[target]: https://example.org"
        val parser = StreamingMarkdown()
        val renderer = HtmlRenderer.builder().extensions(listOf(TablesExtension.create())).build()
        for (length in 1..source.length) {
            val text = source.take(length)
            assertEquals(text, renderer.render(parseMarkdown(text)), parser.blocks(text).joinToString("") { renderer.render(it) })
        }
    }

    @Test fun thinkingTime() {
        val chat = Conversation("s", "b", status = "running", activeTurnId = "t")
        val start = event("start", 0)
        val empty = LiveChatStreams()
        val snapshot = LiveChatStream("s", "b", "t", 0, "")
        fun LiveChatStreams.label(now: Long, english: Boolean = false, session: String = "s") =
            entries[session]?.thinkingSince?.let { thinkingLabel(now - it, english) }
        assertNull(empty.label(9_000)) // A queued message or active_turn_id alone supplies no origin.
        assertNull(empty.accept(start, null).label(9_000))
        assertNull(empty.restore(listOf(snapshot), emptyMap()).accept(start, 20).label(9_000))
        val running = empty.accept(start, 1_000)
        assertNull(running.label(3_999))
        assertEquals("已思考 3 秒", running.accept(start, 3_000).label(4_000))
        assertEquals("Thinking · 4s", running.label(5_000, true))
        assertEquals("已思考 1 分", running.label(61_000))
        assertEquals("已思考 1 分 23 秒", running.label(84_000))
        assertEquals("Thinking · 1h 2m 3s", running.label(3_724_000, true))
        assertNull(running.label(5_000, session = "topic"))
        val paused = running.pauseThinking(3_500).pauseThinking(60_000)
        assertNull(paused.label(99_000))
        val recovered = paused.restore(listOf(snapshot), paused.entries)
        assertNull(recovered.label(100_000)) // Stream read succeeded but cards have not refreshed yet.
        fun LiveChatStreams.confirm(session: Conversation = chat) =
            reconcile(listOf(session), emptyMap(), recovered = paused.entries, now = 100_000)
        val resumed = recovered.confirm()
        assertNull(recovered.pauseThinking(99_000).confirm().label(100_500))
        assertNull(recovered.confirm(chat.copy(activeTurnId = "other")).label(100_500))
        assertNull(resumed.label(100_499))
        assertEquals("已思考 3 秒", resumed.label(100_500))
        assertNull(paused.restore(listOf(snapshot.copy(seq = 2)), paused.entries).confirm().label(109_000))
        assertNull(paused.restore(emptyList(), paused.entries).confirm().label(109_000))
        assertNull(running.accept(event("delta", 1, "好")).accept(event("snapshot", 2, text = "")).label(9_000))
        for (status in listOf("failed", "completed", "canceled")) {
            assertNull(running.accept(event("end", 1).apply { payload.addProperty("status", status) }).label(9_000))
        }
        val turn = running.accept(event("start", 0, turn = "next"), 6_500).accept(start, 6_999)
        assertNull(turn.label(9_000))
        for (kind in listOf("item-decision", "agent-approval", "worker-decision")) {
            val card = Message("assistant", "", "card", QuestionCard(kind, "", "", "", emptyList()), activityTurnId = "t")
            val waiting = chat.copy(messages = listOf(card))
            assertNull(recovered.confirm(waiting).label(100_500))
            val blocked = running.reconcile(listOf(waiting), emptyMap())
            assertNull(blocked.reconcile(listOf(chat), emptyMap()).label(9_000))
        }
        assertNull(running.reconcile(listOf(chat), emptyMap()) { true }.label(9_000))
    }

    private fun tools(count: Int, status: String = "running") = json("id" to "group", "session_id" to "s",
        "activity_turn_id" to "t", "role" to "system", "status" to "sent", "content" to "",
        "created_at" to "2026-12-28T11:00:00Z", "position" to 1002,
        "tool_steps" to (1..count).map { json("id" to "op-$it", "label" to "查看设备", "label_en" to "Checking devices",
            "status" to if (it == count) status else "succeeded", "args" to "private-marker") })

    @Test fun toolStepsRequestOnlyTheAffectedConversation() {
        val cursor = EventCursor("me")
        val frame = SseFrame("message.created", "20", json("event_id" to "20", "type" to "message.created",
            "user_id" to "me", "resource_type" to "message", "resource_id" to "group",
            "payload" to json("session_id" to "s", "role" to "system", "operation" to "update")).toString())
        val change = requireNotNull(cursor.accept(frame))
        assertTrue(change.invalidatesWorkspace())
        assertEquals("s", change.payload.str("session_id"))
        assertTrue(change.workspaceDomains().isEmpty())
        assertNull(cursor.accept(frame))
        assertEquals(setOf("tasks"), change.copy(payload = json("role" to "assistant")).workspaceDomains())
    }

    @Test fun toolStepsReplaceOneRowDuringTheLiveTurn() {
        val initial = Conversation("s", "b", activeTurnId = "t", messages =
            (1L..1000L).map { Message("assistant", "历史", "old-$it", position = it) } +
                Message("user", "查设备", "u", turnId = "t", position = 1001))
        fun update(chat: Conversation, revision: Int, row: JsonObject): Conversation {
            val patch = json("id" to "s", "bot_id" to "b", "active_turn_id" to "t", "revision" to revision,
                "changed_message_ids" to listOf("group"), "messages" to listOf(row))
            return mergeWorkspace(Workspace(sessions = listOf(chat)), json("sessions" to listOf(patch))).sessions.single()
        }
        val streams = LiveChatStreams().accept(event("start", 0), 1000)
        fun motion(chat: Conversation) = paiMotion("b", null, listOf(chat), Workspace()) { streams }
        assertEquals(PaiMotion.Ponder, motion(initial))
        var chat = initial
        for (count in 1..3) {
            chat = update(chat, count, tools(count))
            assertEquals(1002, chatTimeline(chat.messages, null).size)
            assertTrue(initial.messages.indices.all { initial.messages[it] === chat.messages[it] })
            val group = chat.messages.last()
            assertEquals("group", group.id)
            assertEquals(count, group.wire().rows("tool_steps").size)
            assertFalse(group.wire().toString().contains("private-marker"))
            assertEquals("t", streams.foregroundTurn(chat))
            assertNull(streams.waitingRow(chat))
            assertNull(streams.reconcile(listOf(chat), emptyMap()).entries["s"]?.thinkingSince)
            assertEquals(PaiMotion.Work, motion(chat))
        }
        val prefix = streams.accept(event("delta", 1, "已核对"))
        assertEquals(PaiMotion.Work, paiMotion("b", null, listOf(chat), Workspace()) { prefix })
        chat = update(chat, 4, tools(3, "succeeded"))
        assertEquals(PaiMotion.Work, motion(chat))
        assertNull(paiMotion("b", null, listOf(chat), Workspace()) { prefix })
        assertEquals(chat, update(chat, 2, tools(2)))
        assertEquals(chat.messages, Conversation.from(chat.wire()).messages)
        assertNull(streams.waitingRow(chat))
        val transition = Message("assistant", "已核对，正在安排任务。", "note", activityTurnId = "t", position = 1003)
        val request = json("kind" to "request", "to_kind" to "device", "status" to "running").decode<HandoffCard>()
        val device = Message("assistant", "", "card", task_card = request, activityTurnId = "t", position = 1004)
        val dispatched = chat.copy(messages = chat.messages + transition + device)
        assertNull(motion(dispatched))
        assertEquals(listOf("group", "note", "card"), chatTimeline(dispatched.messages, null).takeLast(3).map { it.id })
        assertEquals(PaiMotion.Ponder, paiMotion("b", null, listOf(dispatched.copy(activeTurnId = "new")), Workspace()))
    }

    @Test fun toolStepsStayWithTheirTurnWhenLegacyRowsCrossAQueuedFollowUp() {
        val group = json("items" to listOf(tools(1, "succeeded"))).sessionMessages("items", "s").single()
            .copy(position = null, createdAt = "")
        val rows = listOf(Message("user", "查设备", "before", turnId = "t"),
            Message("user", "还有呢？", "next", turnId = "other"), group,
            Message("assistant", "Mac 在线。", "note", activityTurnId = "t"),
            Message("assistant", "已派发。", "reply", turnId = "t"))
        assertEquals(listOf("before", "group", "note", "reply", "next"), chatTimeline(rows, null).map { it.id })
    }

    @Test fun toolStepsRejectMalformedOrForeignMessages() {
        fun read(row: JsonObject) = json("items" to listOf(row)).sessionMessages("items", "s")
        for (status in listOf("running", "succeeded", "failed", "canceled")) {
            val step = read(tools(1, status)).single().toolSteps!!.single()
            assertEquals("查看设备", step.label)
            assertEquals("Checking devices", step.label_en)
        }
        for (status in listOf("succeeded", "failed", "canceled"))
            assertEquals(status, read(tools(1, status)).single().wire().rows("tool_steps").single().str("status"))
        val invalid = listOf(tools(0), tools(13), tools(2, "unknown"),
            tools(1).apply { addProperty("session_id", "peer") }, tools(1).apply { remove("activity_turn_id") },
            tools(1).apply { addProperty("activity_turn_id", true) },
            tools(1).apply { addProperty("content", "private-marker") }, tools(1).apply { remove("status") },
            tools(1).apply { add("tool_steps", gson.toJsonTree(listOf(1))) },
            tools(2).apply { rows("tool_steps").first().addProperty("status", "running") },
            tools(2).apply { rows("tool_steps").last().addProperty("id", "op-1") },
            tools(1).apply { rows("tool_steps").single().addProperty("label", "长".repeat(17)) })
        invalid.forEach { assertTrue(it.toString(), read(it).isEmpty()) }
    }

    @Test fun deviceWork() {
        val chat = Conversation("s", "b", status = "running", activeTurnId = "t")
        val card = Message("assistant", "", "confirm", QuestionCard("item-decision", "", "", "", emptyList()), activityTurnId = "t")
        var state = LiveChatStreams().accept(event("snapshot", 1, text = " "))
        val step = chat.copy(messages = listOf(Message("assistant", "first", "one", activityTurnId = "t")))
        assertNull(state.waitingRow(step))
        assertEquals("t", state.foregroundTurn(step))
        assertNull(state.waitingRow(chat.copy(messages = listOf(card))))
        val unrelated = Message.from(json("role" to "assistant", "id" to "handoff", "activity_turn_id" to "previous",
            "task_card" to json("id" to "w", "kind" to "request", "to_kind" to "device", "status" to "running")))
        assertNotNull(state.waitingRow(chat.copy(messages = listOf(unrelated))))
        assertNull(state.waitingRow(chat.copy(messages = listOf(unrelated.copy(activityTurnId = "t")))))
        assertEquals("t", state.foregroundTurn(chat))
        state = state.accept(event("delta", 2, "正文"))
        assertEquals(" 正文", state.message("s")?.text)
        state = state.restore(emptyList(), state.entries)
        assertNull(state.foregroundTurn(chat))
        assertNotNull(state.waitingRow(chat.copy(activeTurnId = "receipt")))
        assertNull(state.waitingRow(Conversation("other", "b")))
    }

    @Test fun firstDeltaWithoutStartReplacesWaitingRow() {
        val chat = Conversation("s", "b", activeTurnId = "t")
        var state = LiveChatStreams()
        val waiting = requireNotNull(state.waitingRow(chat))
        assertEquals("assistant", waiting.role)
        state = state.accept(event("delta", 1, "好"))
        assertEquals(waiting.id, state.message("s")?.id)
        assertEquals("好", state.message("s")?.text)
        assertFalse(state.entries.getValue("s").needsRecovery)
        assertNull(state.waitingRow(chat))
        state = state.accept(event("snapshot", 2, text = ""))
        assertNull(state.waitingRow(chat))
        state = state.accept(event("end", 3))
        assertNull(state.foregroundTurn(chat))
        assertNull(state.waitingRow(chat))
    }

    @Test fun streamRecoveryAndAuthoritativeReplacementAreOrderedAndDeduplicated() {
        var state = LiveChatStreams().accept(event("start", 0)).accept(event("delta", 2, "world"))
        assertTrue(state.entries.getValue("s").needsRecovery)
        assertNull(state.message("s"))
        val previous = state.entries
        state = state.restore(listOf(LiveChatStream("s", "b", "t", 1, "hello ")), previous)
        assertEquals("hello world", state.message("s")?.text)
        assertEquals(state, state.accept(event("delta", 2, "world")))
        assertEquals(state, state.accept(event("delta", 4, "old", turn = "foreign-turn")))
        assertEquals("hello world", state.restore(listOf(LiveChatStream("s", "b", "t", 0, "")), previous).message("s")?.text)
        state = state.accept(event("snapshot", 3, text = "new answer"))
        assertEquals("new answer", state.message("s")?.text)
        val noReply = event("end", 4).apply { payload.addProperty("status", "completed") }
        assertNull(state.accept(noReply).message("s"))
        state = state.accept(event("end", 4))
        assertNotNull(state.message("s"))
        assertEquals(state, state.reconcile(emptyList(), emptyMap()))
        val persisted = Conversation(id = "s", botId = "b", messages = listOf(Message("assistant", "new answer", "persisted", turnId = "t")))
        val finished = state.reconcile(listOf(persisted), state.terminalTurns)
        assertNull(finished.message("s"))
        assertEquals(finished, finished.accept(event("delta", 5, "late")))
        val missed = LiveChatStreams().accept(event("start", 0)).accept(event("delta", 1, "partial"))
        assertNotNull(missed.reconcile(emptyList(), emptyMap(), missed.activeTurns, emptySet()).message("s"))
        assertNull(missed.reconcile(listOf(Conversation(id = "s", botId = "b")), emptyMap(), missed.activeTurns, setOf("s")).message("s"))
        assertFalse(event("delta", 1, "test").invalidatesWorkspace())
        assertTrue(WorkspaceEvent("2", "node.updated", "node", json(), "node").refreshesNodes())
    }

    @Test fun successorStartsBeforeCanceledEndWithoutClearingNewPartialText() {
        var state = LiveChatStreams().accept(event("start", 0, turn = "first"))
            .accept(event("delta", 1, delta = "old partial", turn = "first"))
            .accept(event("start", 0, turn = "second"))
            .accept(event("delta", 1, delta = "new partial", turn = "second"))
        assertEquals("new partial", state.message("s")?.text)
        val current = state
        state = state.accept(event("end", 2, turn = "first"))
        assertEquals(current, state)
        val authoritative = Conversation(id = "s", botId = "b", activeTurnId = "second", status = "running",
            messages = listOf(Message("assistant", "old partial", "persisted", turnId = "first", interrupted = true)))
        state = state.reconcile(listOf(authoritative), mapOf("s" to "first"), state.activeTurns, setOf("s"))
        assertEquals("new partial", state.message("s")?.text)
        assertEquals("second", state.activeTurns["s"])
    }

    @Test fun explicitDeltaOmissionHidesUsedAttachmentShellWithoutTouchingLocalDraft() {
        val attached = Conversation(id = "used", botId = "b",
            draft_attachments = listOf(Attachment("a", "file.txt", "text/plain", 5, "file", "")))
        val other = Conversation(id = "keep", botId = "b")
        val old = Workspace(sessions = listOf(attached, other), cursor = "before")
        val (drafts, draft) = NewSessionDrafts().getOrCreate(SessionDraftKey("account", "b"))
        val next = mergeWorkspace(old, json("cursor" to "after", "session_ids" to listOf("used"),
            "sessions" to emptyList<Any>()))
        assertEquals(setOf("used"), next.sessionChanges)
        assertEquals(listOf(other), next.sessions)
        assertFalse(SessionShelf().reopen(attached).reconcile(next.sessions).reopened.contains("used"))
        assertEquals(draft, drafts.find(draft.selection))
    }

}
