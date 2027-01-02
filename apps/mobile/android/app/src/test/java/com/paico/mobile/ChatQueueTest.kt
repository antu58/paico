package com.paico.mobile

import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class ChatQueueTest {
    @Test fun withdrawalPreservesCompositionAndForgetsStaleAccounts() {
        val target = Selection("b", "s")
        val drafts = mutableMapOf(target to "B", Selection("b", "other") to "Other")
        val restores = QueueRestores { id, text -> drafts[id] = mergeQueuedText(text, drafts.getValue(id)) }
        restores.begin(target)
        restores.accept(target, "Alpha")
        assertEquals("B", drafts[target])
        drafts[target] = "Beta"
        repeat(2) { restores.end(target) }
        assertEquals("Alpha\nBeta", drafts[target])
        assertEquals("Other", drafts[Selection("b", "other")])
        restores.begin(target)
        restores.accept(target, "Old")
        restores.clear()
        restores.end(target)
        assertEquals("Alpha\nBeta", drafts[target])
    }

    @Test fun withdrawLongTextOnlyAfterConfirmedDeletion() = runBlocking {
        val alpha = "Alpha" + "🌙长文".repeat(2000)
        val queued = Message("user", "Alpha", "q", status = "queued", fullTextLength = alpha.codePointCount(0, alpha.length))
        val session = Conversation("s", "b", messages = listOf(queued))
        for (scenario in listOf("success", "refresh", "short", "read", "history", "account", "claimed", "202", "409", "503")) {
            val gateway = Gateway("https://gateway.example.org")
            val store = MemorySessionStore().apply {
                value = TokenSession("fixture", "test@example.test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
            }
            var current: Conversation? = session
            var reads = 0
            var deletes = 0
            val auth = AuthClient(gateway, store, Transport { path, method, _, _ ->
                when (path) {
                    "/api/v1/sessions/s/messages/q/full-text" -> {
                        assertEquals("GET", method)
                        reads++
                        when (scenario) {
                            "read" -> throw ApiFailure(404)
                            "history" -> current = session.copy(historyClearedThrough = 42)
                            "claimed" -> current = session.copy(messages = listOf(queued.copy(status = "sending")))
                        }
                        HttpReply(json("content" to if (scenario == "short") "Alpha" else alpha))
                    }
                    "/api/v1/sessions/s/queue/q" -> {
                        assertEquals("DELETE", method)
                        assertEquals(1, reads)
                        deletes++
                        if (scenario == "account") current = null
                        if (scenario in listOf("409", "503")) throw ApiFailure(scenario.toInt())
                        HttpReply(json(), if (scenario == "202") 202 else 204)
                    }
                    else -> error("Unexpected request")
                }
            })
            auth.restore()
            val repo = Repository(auth, "")
            var draft = "Beta"
            val result = runCatching {
                val text = repo.withdrawQueuedText(session, "q") { current }
                if (text != null) {
                    current = session.copy(messages = emptyList())
                    draft = mergeQueuedText(text, draft)
                }
                if (scenario == "refresh") throw ApiFailure(503)
            }
            assertEquals(scenario, if (scenario in listOf("short", "read", "history", "claimed")) 0 else 1, deletes)
            assertEquals(scenario, if (scenario in listOf("success", "refresh")) "$alpha\nBeta" else "Beta", draft)
            assertEquals(scenario, scenario in listOf("short", "read", "202", "409", "503", "refresh"), result.isFailure)
            if (scenario in listOf("success", "refresh")) {
                assertNull(repo.withdrawQueuedText(current!!, "q") { current })
                assertEquals(1, deletes)
            }
        }
        assertEquals("Beta", mergeQueuedText("", "Beta"))
        assertEquals("Alpha", mergeQueuedText("Alpha", ""))
    }

    @Test fun idleReceiptKeepsBubbleUntilClaimWithoutOpeningQueue() {
        val head = Message("user", "Hello", "first", status = "queued", clientMessageId = "client")
        val chat = Conversation("s", "b", messages = listOf(head))
        assertTrue(chat.waitingQueue.isEmpty())
        val next = head.copy(id = "next", clientMessageId = "other")
        assertEquals(listOf(next), chat.copy(messages = listOf(head, next)).waitingQueue)
        assertTrue(chat.copy(activeTurnId = "turn").waitingQueue.isEmpty())
        assertFalse(head.copy(awaitingClaim = true).canManageQueue)
        assertEquals(1, chat.copy(messages = listOf(head.copy(awaitingClaim = false))).waitingQueue.size)
        assertEquals(1, chat.copy(messages = listOf(head.copy(clientMessageId = null))).waitingQueue.size)
    }

    @Test fun controlBarTracksOnlyActiveWorkInTheSelectedChat() = kotlinx.coroutines.runBlocking {
        val preview = PreviewEndpoint(false).apply { seedActivityControls() }
        val repo = Repository(preview, "test")
        val workspace = repo.load()
        val multi = workspace.sessions.single { it.id == "controls-multi" }
        assertEquals(2, multi.backgroundWork(workspace).size)
        assertNotNull(multi.activeTurnId)
        assertEquals(1, workspace.sessions.single { it.id == "controls-device" }.backgroundWork(workspace).size)
        assertTrue(workspace.sessions.single { it.id == "controls-reply" }.backgroundWork(workspace).isEmpty())
        repo.cancelCollaboration("order-controls-multi")
        assertEquals(1, multi.backgroundWork(repo.load()).size)
    }

    @Test fun chronologyPreservesCardsReceiptsAndStableMicrosecondTies() {
        fun row(id: String, time: String, role: String = "assistant") =
            Message(role, id, id, createdAt = "2026-12-12T$time")
        val user = row("u", "16:16:00Z", "user").copy(turnId = "a")
        val first = row("w1", "16:17:00Z").copy(activityTurnId = "a")
        val second = row("w2", "16:19:00Z").copy(activityTurnId = "a")
        val reply = row("r", "16:22:00Z").copy(replyToMessageId = "u", turnId = "a")
        val receipt = row("receipt", "16:22:49Z")
        val rows = listOf(reply, second, receipt, first, user, second).map { Message.from(it.wire()) }
        assertEquals("a", rows[1].activityTurnId)
        assertEquals(listOf("u", "w1", "w2", "r", "receipt"), chatTimeline(rows, null).map { it.id })
        val q1 = row("q1", "16:16:01Z", "user").copy(turnId = "b")
        val q2 = row("q2", "16:16:02Z", "user")
        val b = row("b", "16:23:00Z").copy(turnId = "b")
        assertEquals(listOf("u", "w1", "w2", "r", "q1", "b", "q2", "receipt"),
            chatTimeline(rows + listOf(q1, q2, b), reply).map { it.id })
        assertEquals(listOf("u", "w1", "w2", "r", "q1", "q2", "receipt"),
            chatTimeline(listOf(user, q1, q2, first, second, receipt), reply.copy(replyToMessageId = null)).map { it.id })
        val legacy = reply.copy(turnId = null)
        assertEquals(listOf("u", "r", "q1"), chatTimeline(listOf(user, q1, legacy), reply.copy(id = "live")).map { it.id })
        assertTrue(listOf(legacy.copy(replyToMessageId = null)).persistedTurn("a", messageId = "r"))
        val ties = listOf(row("z", "16:16:00.123457Z"), row("a", "17:16:00.123457+01:00"), row("b", "16:16:00.123456Z"))
        assertEquals(listOf("b", "z", "a"), chatTimeline(ties, null).map { it.id })
    }

    @Test fun runtimeActivityDelta() {
        val activity = RuntimeActivity(true, true, 2, 1, 3, 4)
        val delta = json("session_ids" to listOf("s"), "sessions" to listOf(
            json("id" to "s", "bot_id" to "b", "runtime_activity" to activity)))
        val result = mergeWorkspace(Workspace(), delta)
        assertEquals(activity, result.sessions.single().runtimeActivity)
        assertEquals("Pai is replying · 2 device tasks active · Collaborating · Results pending · Messages queued", activity.label(true))
    }

    @Test fun stopAllWireAndRuntimeProjection() = runBlocking {
        val preview = PreviewEndpoint(true)
        val events = mutableListOf<WorkspaceEvent>()
        preview.enableLiveChat(this) { events.add(it) }
        val repo = Repository(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                if (path.endsWith("/stop")) {
                    assertEquals("/api/v1/sessions/preview-timeline/stop", path)
                    assertEquals("POST", method)
                    assertEquals(json("scope" to "all"), body)
                }
                return preview.request(path, method, body)
            }
        }, "test")
        try {
            assertNull(repo.load().sessions.single { it.id == "s-1" }.runtimeActivity)
            preview.seedTimeline()
            val activity = RuntimeActivity(true, true, 1, 0, 0, 0)
            assertEquals(activity, repo.load().sessions.single { it.id == "preview-timeline" }.runtimeActivity)
            assertEquals(activity, events.last().runtimeActivity)
            repeat(2) {
                val session = repo.stopAll("preview-timeline")
                assertFalse(requireNotNull(session.runtimeActivity).running)
                assertNull(session.activeTurnId)
            assertEquals(listOf("succeeded", "canceled"), session.messages.mapNotNull { it.task_card?.status })
                assertEquals(session.runtimeActivity, events.last().runtimeActivity)
            }
        } finally { preview.disableLiveChat() }
    }

    @Test fun previewQueuesCancelsInterruptsAndStopsWithoutCancelingTasks() = runBlocking {
        val preview = PreviewEndpoint(true, chatDelayMillis = 60_000)
        val events = mutableListOf<WorkspaceEvent>()
        preview.enableLiveChat(this) { events.add(it) }
        val repo = Repository(preview, "test")
        suspend fun session() = repo.load().sessions.single { it.id == "s-3" }
        try {
            // A device task alone does not constitute an active foreground turn.
            assertEquals("running", session().status)
            assertEquals(SessionRingState.Running, sidebarRingState(session(), Workspace()))
            assertNull(session().activeTurnId)
            val first = async(start = CoroutineStart.UNDISPATCHED) {
                runCatching { repo.chatDelivery("bot-1", "First", "s-3") }
            }
            val firstTurn = requireNotNull(session().activeTurnId)
            val attachment = repo.uploadAttachment("bot-1", "s-3", "demo-mac", "notes.txt", "text/plain", "notes".toByteArray())
            val canceled = repo.chatDelivery("bot-1", "Cancel this", "s-3", attachmentIds = listOf(attachment.id))
            assertEquals("true", canceled.str("queued"))
            val canceledId = canceled.str("message_id")
            assertEquals("queued", session().messages.single { it.id == canceledId }.status)
            assertEquals(attachment.id, session().messages.single { it.id == canceledId }.attachments.single().id)
            val retained = repo.chatDelivery("bot-1", "Retain this", "s-3")
            val retainedId = retained.str("message_id")
            val immediately = repo.chatDelivery("bot-1", "Jump the queue", "s-3")
            val immediatelyId = immediately.str("message_id")
            repo.cancelQueuedMessage("s-3", canceledId)
            assertFalse(session().messages.any { it.id == canceledId })
            assertFalse(session().draft_attachments.any { it.id == attachment.id })
            val interruption = repo.interruptQueuedMessage("s-3", immediatelyId)
            assertEquals("false", interruption.str("queued"))
            assertEquals(immediatelyId, interruption.str("message_id"))
            val next = requireNotNull(session().activeTurnId)
            assertNotEquals(firstTurn, next)
            assertEquals("queued", session().messages.single { it.id == retainedId }.status)
            assertEquals("sending", session().messages.single { it.id == immediatelyId }.status)
            assertEquals("session was reset or deleted", (first.await().exceptionOrNull() as ApiFailure).body.str("error"))
            assertTrue(session().messages.any { it.interrupted && it.turnId == firstTurn && it.text.isNotBlank() })
            assertEquals("", repo.stopChat("s-3", firstTurn).str("stopped_turn_id"))
            assertEquals(next, session().activeTurnId)
            assertEquals(next, repo.stopChat("s-3", next).str("stopped_turn_id"))
            assertEquals("sending", session().messages.single { it.id == retainedId }.status)
            val third = requireNotNull(session().activeTurnId)
            val direct = repo.chatDelivery("bot-1", "Interrupt with draft", "s-3", interrupt = true)
            assertEquals("false", direct.str("queued"))
            assertTrue(session().messages.any { it.interrupted && it.turnId == third })
            repo.stopChat("s-3", requireNotNull(session().activeTurnId))
            assertNull(session().activeTurnId)
            assertEquals("running", session().status)
        assertTrue(repo.load().workers.any { it.session_id == "s-3" && it.status == "running" })
            assertTrue(events.any { it.type == "chat.stream.end" && it.payload.str("status") == "canceled" })
            assertTrue(events.any { it.type == "session.updated" })
        } finally { preview.disableLiveChat() }
    }

    @Test fun repliesStayWithTheUserMessageEvenWhenQueueItemsWereSavedFirst() {
        val first = Message("user", "First", "first", turnId = "t1")
        val queued = Message("user", "Later", "later", status = "queued")
        val partial = Message("assistant", "Partial", "stream-t1", turnId = "t1")
        assertEquals(listOf("first", "stream-t1", "later"), chatTimeline(listOf(first, queued), partial).map { it.id })
        val stopped = partial.copy(id = "persisted", replyToMessageId = "first", interrupted = true)
        assertEquals(listOf("first", "persisted", "later"), chatTimeline(listOf(first, queued, stopped), partial).map { it.id })
    }

    @Test fun firstLazyReceiptIsImmediateAndIdempotentThenNormalDeliveryQueues() = runBlocking {
        val preview = PreviewEndpoint(true, chatDelayMillis = 60_000)
        val calls = mutableListOf<com.google.gson.JsonObject>()
        val events = mutableListOf<WorkspaceEvent>()
        preview.enableLiveChat(this) { events.add(it) }
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                if (path.endsWith("/chat")) calls.add(requireNotNull(body))
                return preview.request(path, method, body)
            }
        }
        val repo = Repository(endpoint, "test")
        val id = newDraftSessionId()
        val clientId = newDraftSessionId()
        try {
            val first = repo.chatDelivery("secretary", "first", "", newSessionId = id, clientMessageId = clientId)
            assertEquals(id, first.str("session_id"))
            assertEquals("true", first.str("queued"))
            assertEquals("queued", first.obj("message")!!.str("status"))
            assertFalse(calls.first().has("session_id"))
            assertEquals(id, calls.first().str("new_session_id"))
            assertEquals(clientId, calls.first().str("client_message_id"))
            assertTrue(events.any { it.type == "session.updated" && it.resourceId == id })
            val replay = repo.chatDelivery("secretary", "first", "", newSessionId = id, clientMessageId = clientId)
            assertEquals(first, replay)
            assertEquals(1, repo.conversationMessages(id).size)
            val next = repo.chatDelivery("secretary", "second", id)
            assertEquals("true", next.str("queued"))
            assertEquals(id, calls.last().str("session_id"))
            assertFalse(calls.last().has("new_session_id"))
            assertTrue(calls.last().str("client_message_id").isNotBlank() && calls.last().str("client_message_id") != clientId)
            val retry = repo.chatDelivery("secretary","second",id,clientMessageId=calls.last().str("client_message_id"))
            assertEquals(next.str("message_id"),retry.str("message_id"))
            val independent = repo.chatDelivery("secretary","second",id)
            assertNotEquals(next.str("message_id"),independent.str("message_id"))
            assertEquals(listOf("first", "second","second"), repo.conversationMessages(id).map { it.text })
            val collision = runCatching { repo.chatDelivery("secretary", "different", "", newSessionId = id,
                clientMessageId = newDraftSessionId()) }.exceptionOrNull() as ApiFailure
            assertEquals(409, collision.status)
        } finally { preview.disableLiveChat() }
    }

    @Test fun rejectedLazyMessageLeavesNoSessionAndSameIdCanBeRetried() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "test")
        val id = newDraftSessionId()
        val client = newDraftSessionId()
        assertEquals(400, (runCatching {
            repo.chatDelivery("secretary", " ", "", newSessionId = id, clientMessageId = client)
        }.exceptionOrNull() as ApiFailure).status)
        assertFalse(repo.load().sessions.any { it.id == id })
        assertEquals(id, repo.chatDelivery("secretary", "valid", "", newSessionId = id,
            clientMessageId = client).str("session_id"))
    }

}
