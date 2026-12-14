package com.skiff.mobile

import org.junit.Assert.*
import org.junit.Test

class BotCollaborationTest {
    private val collaboration = BotCollaboration("c", "Review", "queued", "b", "origin", "target")

    @Test fun deltaKeepsOriginalConversationAndTargetsOneBookmark() {
        val initial = Workspace(
            sessions = listOf(
                Conversation("origin", "a", status = "running"),
                Conversation("target", "b", sourceBotId = "a", collaborationId = "c")
            ),
            collaborations = listOf(collaboration)
        )
        assertEquals(listOf("c"), initial.sessions.first().backgroundWork(initial).collaborations.map { it.id })
        assertTrue(initial.sessions.last().backgroundWork(initial).isEmpty())

        val completed = collaboration.copy(status = "completed", result_summary = "Ready")
        val delta = mergeWorkspace(initial, json("cursor" to "next", "collaborations" to listOf(completed)))
        assertEquals("Ready", delta.collaborations.single().result_summary)
        assertEquals(initial.sessions, delta.sessions)
        assertEquals("a", Conversation.from(initial.sessions.last().wire()).sourceBotId)
    }

    @Test fun oneWayCollaborationOnlyAffectsTheReceivingConversation() {
        val oldWire = gson.toJsonTree(collaboration).asJsonObject.apply { remove("expect_reply") }
        assertTrue(BotCollaboration.from(oldWire).expect_reply)
        val oneWay = BotCollaboration.from(oldWire.apply { addProperty("expect_reply", false); addProperty("status", "waiting_user") })
        val card = json("kind" to "bot-collaboration", "collaboration" to oneWay)
        val origin = Conversation("origin", "a", messages = listOf(Message.from(json("role" to "assistant", "question_card" to card))))
        val target = Conversation("target", "b")
        val workspace = Workspace(collaborations = listOf(oneWay))
        assertEquals(SessionRingState.CompletedRead, sidebarRingState(origin, workspace))
        assertEquals(SessionRingState.CompletedRead, sidebarRingState(target, workspace))
        assertEquals(SessionRingState.NeedsYou, sidebarRingState(target.copy(needsYou = true), workspace))
        assertTrue(origin.attentionMessages(workspace).isEmpty())
    }

    @Test fun eachCollaborationStatusSurvivesMessageDecode() {
        for (status in listOf("queued", "running", "waiting_user", "completed", "failed", "canceled")) {
            val card = json("kind" to "bot-collaboration", "collaboration" to collaboration.copy(status = status))
            val message = Message.from(json("role" to "assistant", "question_card" to card))
            assertEquals(status, message.question_card?.collaboration?.status)
            assertFalse(message.isPendingCard)
        }
    }

    @Test fun workerIdOnlyMessagesFollowLiveWorkerStateAlongsideCollaboration() {
        val origin = Conversation("origin", "a", messages = listOf(Message("assistant", "", worker_ids = listOf("w"))),
            status = "running")
        val target = Conversation("target", "b")
        val worker = Worker("w", "a", "Scan", "queued", "mac", "codex")
        for (status in listOf("queued", "running", "waiting_user", "succeeded", "failed", "canceled")) {
            val live = worker.copy(status = status, log_summary = status)
            val projection = origin.workerRows(mapOf(live.id to live)).getValue("w")
            assertEquals(status, projection.status)
            assertEquals(status, projection.summary)
            val workspace = Workspace(collaborations = listOf(collaboration), workers = listOf(live))
            assertTrue(target.backgroundWork(workspace).isEmpty())
            assertEquals(if (projection.canCancel) 2 else 1, origin.backgroundWork(workspace).size)
        }
        val waiting = collaboration.copy(status = "waiting_user")
        val waitingWorker = worker.copy(status = "waiting_user")
        assertTrue(origin.backgroundWork(Workspace(collaborations = listOf(waiting), workers = listOf(waitingWorker))).isEmpty())
    }

    @Test fun oldWorkerMessagesRemainVisibleWithoutWorkspaceOrSessionProjection() {
        val embedded = SessionWorker("old", "failed", error = "Read failed")
        val message = Message("assistant", "", worker_ids = listOf("old"), workers = listOf(embedded))
        val session = Conversation("origin", "a", messages = listOf(message), workers = listOf(SessionWorker("other", "canceled")))
        assertEquals(listOf("old"), message.linkedWorkerIds)
        assertEquals(embedded, session.workerRows(emptyMap())["old"])
        assertEquals("canceled", session.workerRows(emptyMap())["other"]?.status)
    }

    @Test fun waitingCardFollowsDeltaEvenAsTheConversationGrows() {
        val card = json("kind" to "bot-collaboration", "collaboration" to collaboration)
        val message = Message.from(json("id" to "m", "role" to "assistant", "question_card" to card))
        val session = Conversation("origin", "a", messages = listOf(message, Message("user", "Progress?")))
        val waiting = Workspace(collaborations = listOf(collaboration.copy(status = "waiting_user")))
        assertEquals(listOf(message), session.attentionMessages(waiting))
        val done = waiting.copy(collaborations = listOf(collaboration.copy(status = "completed")))
        assertTrue(session.attentionMessages(done).isEmpty())
    }
}
