package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class ApprovalContractTest {
    @Test fun paiProposalNeverResubmitsProfile() = runBlocking {
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                assertEquals("/api/v1/sessions/s/pai-create", path)
                assertEquals(setOf("activity_id", "task_id", "decision", "expected_revision"), body!!.keySet())
                assertEquals(1, body["expected_revision"].asInt)
                return json("persona" to "full profile")
            }
        }, "preview")
        val card = QuestionCard.from(json("kind" to "pai-create", "activity_id" to "a", "task_id" to "t",
            "device" to "Desk", "revision" to 1))
        val row = Message("assistant", "", "a", question_card = card)
        assertTrue(row.isPendingCard && !row.isApproval)
        assertEquals("Desk", card.device)
        val conversation = Conversation(botId = "bot", messages = listOf(row, row.copy(id = "b", card_status = "confirmed")))
        assertEquals(listOf(row), conversation.attentionMessages(Workspace()))
        assertEquals("full profile", repo.paiDecision("s", row, "preview"))
        assertTrue(runCatching { repo.paiDecision("s", row.copy(id = "b"), "confirm") }.isFailure)
    }

    @Test fun deletionSubmitsOnlyTheOriginalDecision() = runBlocking {
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                assertEquals("/api/v1/sessions/s/pai-delete", path)
                assertEquals(setOf("activity_id", "task_id", "decision", "expected_revision"), body!!.keySet())
                assertEquals("confirm", body["decision"].asString)
                return json("deleted" to true)
            }
        }, "preview")
        val card = QuestionCard.from(json("kind" to "pai-delete", "activity_id" to "a", "task_id" to "t",
            "target_id" to "b", "revision" to 1, "device" to "Desk"))
        val row = Message("assistant", "", "a", question_card = card)
        val chat = Conversation(botId = "bot", messages = listOf(row, row.copy(id = "b", card_status = "confirmed")))
        assertTrue(row.isPendingCard && !row.isApproval)
        assertEquals(listOf(row), chat.attentionMessages(Workspace()))
        assertTrue(runCatching { repo.paiDecision("s", row, "preview") }.isFailure)
        repo.paiDecision("s", row, "confirm")
        Unit
    }

    @Test fun unassignedTaskPreservesGlobalNumber() = runBlocking {
        val fixture = PreviewEndpoint(true)
        var sent: JsonObject? = null
        val repo = Repository(object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (method == "POST") sent = body
                return fixture.request(path, method, body)
            }
        }, "preview")
        val task = repo.createTask("Review")
        assertEquals(setOf("title", "client_request_id", "status"), sent!!.keySet())
        assertNull(task.bot_id)
        assertNull(task.session_id)
        assertEquals(task, repo.load().tasks.single { it.id == task.id })
        assertEquals("doing", repo.startTask(task.code).task.status)
        assertEquals("done", repo.completeTask(task.code).task.status)
        assertTrue(repo.load().tasks.none { it.id == task.id })
        assertEquals(task.code, repo.reopenTask(task.id).task.code)
        assertEquals("canceled", repo.cancelTask(task.code).task.status)
    }

    @Test fun approvalDuringStreamBindsOneActivityAndNeverReplaysConflict() = runBlocking {
        val fixture = PreviewEndpoint(true).apply { seedApprovals() }
        val writes = mutableListOf<Pair<String, JsonObject>>()
        var reads = 0
        val repo = Repository(object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.contains("/approvals/")) {
                    assertEquals("POST", method)
                    writes.add(path to requireNotNull(body))
                }
                if (method == "GET" && path.substringBefore('?').endsWith("/messages")) reads++
                return fixture.request(path, method, body)
            }
        }, "preview")
        val workspace = repo.load()
        val task = workspace.tasks.single { it.id == "personal" }
        val session = workspace.sessions.single { it.id == task.session_id }
        val first = session.messages.first()
        val second = session.messages.last()
        assertEquals("agent-approval", task.activities.first().decision_kind)
        assertEquals(first.id, task.activities.first().activity_id)
        assertEquals(first.question_card?.approval_id, task.activities.first().approval_id)
        assertEquals(2, session.attentionMessages(workspace).size)
        val stream = Message("assistant", "…", "partial", turnId = session.activeTurnId)
        assertTrue(stream in chatTimeline(session.messages, stream))
        assertEquals("denied", repo.answerApproval(session.id, first, "deny"))
        val remaining = repo.load().sessions.single { it.id == session.id }
        assertEquals(listOf(second), remaining.attentionMessages(workspace))
        assertEquals("allowed", repo.answerApproval(session.id, second, "allow"))
        assertEquals("denied", repo.answerApproval(session.id, first, "allow"))
        assertEquals(3, writes.size)
        assertEquals(1, reads)
        assertEquals("/api/v1/sessions/${session.id}/approvals/request-1", writes.first().first)
        assertEquals(json("task_id" to task.id, "activity_id" to first.id, "decision" to "deny"), writes[0].second)
        assertEquals(json("task_id" to task.id, "activity_id" to second.id, "decision" to "allow"), writes[1].second)
    }

    @Test fun terminalEventIsScopedAndExpiryIsFailClosed() {
        val request = Message.from(json("id" to "m", "question_card" to json("kind" to "agent-approval",
            "task_id" to "task", "activity_id" to "m", "approval_id" to "a", "expires_at" to "2031-01-01T00:00:00.123Z")))
        val deadline = Instant.parse("2031-01-01T00:00:00.123Z")
        val before = deadline.minusMillis(1)
        assertEquals(ApprovalState.Pending, request.approvalState(true, false, before))
        assertEquals(ApprovalState.Offline, request.approvalState(false, false, before))
        assertEquals(ApprovalState.Submitting, request.approvalState(true, true, before))
        assertEquals(ApprovalState.Expired, request.approvalState(true, false, deadline))
        val invalid = request.copy(question_card = request.question_card!!.copy(activity_id = null))
        assertEquals(ApprovalState.Invalid, invalid.approvalState(true, false, before))
        assertThrows(IllegalArgumentException::class.java) { invalid.decisionFields("agent-approval", json()) }
        assertEquals(request, request.settleDecision("other", "m", "allowed"))
        assertEquals(request, request.settleDecision("task", "other", "allowed"))
        val settled = request.settleDecision("task", "m", "allowed")
        assertEquals(settled, settled.settleDecision("task", "m", "needs-you"))
        assertEquals(ApprovalState.Allowed, settled.approvalState(false, false, deadline))
    }

    @Test fun itemGroupAndWorkspaceDecisionsUseOriginalIds() = runBlocking {
        val fixture = PreviewEndpoint(true)
        val writes = mutableListOf<JsonObject>()
        val repo = Repository(object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.endsWith("/workspace-action") || path.endsWith("/tasks/i-1"))
                    writes.add(requireNotNull(body))
                return fixture.request(path, method, body)
            }
        }, "preview")
        val workspace = repo.load()
        val card = workspace.sessions.flatMap { it.messages }.single { it.decisionTaskId == "i-1" }
        repo.answerTask(card, "done", "Yes")
        val action = workspace.sessions.single { it.id == "session-workspace-stage2" }
        val actionCard = action.messages.single { it.pendingWorkspaceAction }
        repo.answerWorkspaceAction(action.id, actionCard, "cancel")
        assertEquals(2, writes.size)
        listOf(card, actionCard).forEachIndexed { index, message ->
            assertEquals(message.id, writes[index].str("activity_id"))
            assertEquals(message.decisionTaskId, writes[index].str("task_id"))
        }
        assertEquals("1", writes[0].str("expected_version"))
    }
}
