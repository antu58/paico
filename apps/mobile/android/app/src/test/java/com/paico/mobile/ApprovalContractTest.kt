package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class ApprovalContractTest {
    @Test fun nullableProjectionMoveAndUnlinkKeepGlobalNumber() = runBlocking {
        val fixture = PreviewEndpoint(true)
        var sent: JsonObject? = null
        val repo = Repository(object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (method == "PATCH") sent = body
                return fixture.request(path, method, body)
            }
        }, "preview")
        val task = repo.createProjectTask(null, "Review")
        assertNull(task.project_id)
        assertNull(task.project_code)
        assertNull(task.project_name)
        var snapshot = repo.load()
        assertEquals(listOf(task), snapshot.personalTasks)
        val one = repo.linkTask(task.code, "p-1").task
        snapshot = snapshot.withProjectTask(one)
        assertTrue(snapshot.personalTasks.isEmpty())
        assertEquals(1, snapshot.activeTaskRows.count { it.id == task.id })
        val two = repo.linkTask(task.id, "p-3").task
        snapshot = snapshot.withProjectTask(two)
        assertTrue(snapshot.projects.single { it.id == "p-1" }.resolvedActiveTasks(snapshot).none { it.id == task.id })
        assertEquals(two, snapshot.projects.single { it.id == "p-3" }.resolvedActiveTasks(snapshot).single { it.id == task.id })
        val unlinked = repo.linkTask(task.code, null).task
        assertTrue(sent!!.get("project_id").isJsonNull)
        assertNull(unlinked.project_id)
        assertEquals(task.code, unlinked.code)
        assertEquals(task.id, unlinked.id)
        assertEquals("doing", repo.startTask(task.code).task.status)
        assertEquals("done", repo.completeTask(task.code).task.status)
        assertTrue(repo.load().personalTasks.isEmpty())
        assertEquals(task.code, repo.reopenProjectTask(task.id).task.code)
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
                if (path.endsWith("/messages")) reads++
                return fixture.request(path, method, body)
            }
        }, "preview")
        val workspace = repo.load()
        val task = workspace.personalTasks.single()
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
                if (path.endsWith("/workspace-action") || path.endsWith("/group-question") || path.endsWith("/items/i-1"))
                    writes.add(requireNotNull(body))
                return fixture.request(path, method, body)
            }
        }, "preview")
        val workspace = repo.load()
        val item = workspace.items.single { it.id == "i-1" }
        val card = workspace.sessions.flatMap { it.messages }.single { it.item_id == item.id }
        repo.updateItem(item, "done", "Yes", card)
        val group = workspace.sessions.single { it.id == "s-audit-group" }
        val groupCard = group.messages.single { it.question_card?.kind == "group-bootstrap" }
        repo.answerQuestion(group.id, groupCard, json("name" to "Team", "project_ids" to emptyList<String>()))
        val action = workspace.sessions.single { it.id == "session-workspace-stage2" }
        val actionCard = action.messages.single { it.pendingWorkspaceAction }
        repo.answerWorkspaceAction(action.id, actionCard, "cancel")
        assertEquals(3, writes.size)
        listOf(card, groupCard, actionCard).forEachIndexed { index, message ->
            assertEquals(message.id, writes[index].str("activity_id"))
            assertEquals(message.decisionTaskId, writes[index].str("task_id"))
        }
        assertEquals(item.id, writes[0].str("task_id"))
    }
}
