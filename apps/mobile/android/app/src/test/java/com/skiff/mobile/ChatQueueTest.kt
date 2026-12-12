package com.skiff.mobile

import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class ChatQueueTest {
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
            val attachment = repo.uploadAttachment("bot-1", "s-3", "notes.txt", "text/plain", "notes".toByteArray())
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
            assertTrue(session().workers.any { it.canCancel })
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
