package com.skiff.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class WorkerDecisionTest {
    @Test fun workerDecisionWireRoundTripAndPendingCardsAreIndependent() {
        val row = json("id" to "m", "role" to "assistant", "content" to "", "question_card" to json(
            "kind" to "worker-decision", "worker_decision" to json(
                "worker_id" to "w", "question_id" to "q", "kind" to "permission", "node_id" to "n",
                "node_name" to "Studio", "title" to "Access needed", "summary" to "Folder unavailable",
                "guide" to "Check access, then retry", "blocked_path" to "/project", "allow_custom_input" to true,
                "options" to listOf(json("id" to "retry", "label" to "Retry", "style" to "primary"),
                    json("id" to "later", "label" to "Later", "style" to "secondary"),
                    json("id" to "cancel", "label" to "Cancel", "style" to "danger"),
                    json("id" to "other", "label" to "Other")))),
            "workers" to listOf(json("id" to "w", "status" to "waiting_user")))
        val message = Message.from(row)
        val decision = message.question_card!!.worker_decision!!
        assertEquals(WorkerDecision("w", "q", "permission", "Access needed", "Folder unavailable", "n", "Studio",
            "Check access, then retry", "/project", listOf(WorkerDecisionOption("retry", "Retry", "primary"),
                WorkerDecisionOption("later", "Later", "secondary"), WorkerDecisionOption("cancel", "Cancel", "danger"),
                WorkerDecisionOption("other", "Other")), true), decision)
        assertEquals("waiting_user", message.workers.single().status)
        assertEquals(message, Message.from(message.wire()))
        val session = Conversation("s", "b", messages = listOf(message, Message("assistant", "Follow-up")), status = "running")
        assertTrue(session.messages.first().pendingWorkerDecision)
        assertFalse(session.pendingConfirmation(message))
        assertTrue(message.copy(card_status = "pending").pendingWorkerDecision)
        listOf("confirmed", "canceled", "expired").forEach { assertFalse(message.copy(card_status = it).pendingWorkerDecision) }
        val optional = WorkerDecision.from(json("worker_id" to "w", "question_id" to "q", "kind" to "decision",
            "title" to "Choose", "summary" to "Choose now", "options" to listOf(json("id" to "yes", "label" to "Yes"))))
        assertNull(optional.node_id)
        assertNull(optional.node_name)
        assertNull(optional.guide)
        assertNull(optional.blocked_path)
        assertFalse(optional.allow_custom_input)
        assertTrue(optional.actionable)
    }

    @Test fun customDecisionRequiresTextAndCannotBypassPermissions() {
        val question = WorkerDecision("w", "q", "decision", "Choose", "Choose now",
            options = listOf(WorkerDecisionOption("yes", "Continue")), allow_custom_input = true)
        assertEquals(json("worker_id" to "w", "question_id" to "q", "option_id" to "", "custom_input" to "Alternative"),
            question.submission("", " Alternative "))
        assertThrows(IllegalArgumentException::class.java) { question.submission("", " ") }
        assertThrows(IllegalArgumentException::class.java) { question.copy(kind = "permission").submission("", "Allow") }
        assertThrows(IllegalArgumentException::class.java) { question.copy(allow_custom_input = false).submission("", "Other") }
    }

    @Test fun everyActionableCardOffersCancellationWithoutDuplicateOrLabelHeuristics() {
        val question = WorkerDecision("w", "q", "decision", "Choose", "Choose now",
            options = listOf(WorkerDecisionOption("yes", "Continue", "primary")))
        assertEquals(listOf("yes", "cancel"), question.optionsWithCancellation("Cancel task").map { it.id })
        assertEquals(WorkerDecisionOption("cancel", "取消任务", "danger"), question.optionsWithCancellation("取消任务").last())
        assertEquals(json("worker_id" to "w", "question_id" to "q", "option_id" to "cancel"), question.submission("cancel"))
        assertFalse(runCatching { question.submission("unknown") }.isSuccess)
        for (option in listOf(WorkerDecisionOption("cancel", "Stop"),
            WorkerDecisionOption("REJECT", "Reject"), WorkerDecisionOption("deny_access", "Deny", "danger"),
            WorkerDecisionOption("reject_task", "Reject task", "danger"))) {
            val existing = question.copy(options = question.options + option)
            assertEquals(existing.options, existing.optionsWithCancellation("Cancel task"))
            assertEquals(option.id, existing.submission(option.id).str("option_id"))
        }
        val nonCancellation = question.copy(options = listOf(WorkerDecisionOption("erase", "Cancel", "danger")))
        assertEquals(listOf("erase", "cancel"), nonCancellation.optionsWithCancellation("Cancel task").map { it.id })
        val withoutOptions = question.copy(options = emptyList())
        assertTrue(withoutOptions.actionable)
        assertEquals(listOf("cancel"), withoutOptions.optionsWithCancellation("Cancel task").map { it.id })
        assertEquals("cancel", withoutOptions.submission("cancel").str("option_id"))
        assertFalse(runCatching { question.copy(question_id = "").submission("cancel") }.isSuccess)
    }

    @Test fun previewCanCancelWorkerWhoseOriginalOptionsOmitCancel() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val session = repo.load().sessions.single { it.id == "s-worker-decision" }
        val decision = session.messages.single().question_card!!.worker_decision!!
        assertTrue(decision.options.none { it.isCancellation })
        repo.submitWorkerDecision(session.id, session.messages.single(), "cancel")
        val settled = repo.load().sessions.single { it.id == session.id }
        assertEquals("canceled", settled.messages.single().card_status)
        assertEquals("canceled", settled.workers.single().status)
        assertFalse(settled.needsYou)
        assertFalse(settled.messages.single().pendingWorkerDecision)
    }

    @Test fun exactSubmissionBodiesAndPreviewStateRefresh() = runBlocking {
        val preview = PreviewEndpoint(true)
        var lastPath = ""
        var lastMethod = ""
        var lastBody: JsonObject? = null
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                lastPath = path; lastMethod = method; lastBody = body?.deepCopy()
                return preview.request(path, method, body)
            }
        }
        val repo = Repository(endpoint, "preview@test")
        val ws = repo.load()
        for (kind in listOf("decision", "permission")) {
            val session = ws.sessions.single { it.id == "s-worker-$kind" }
            val message = session.messages.single()
            val question = message.question_card!!.worker_decision!!
            assertTrue(message.pendingWorkerDecision)
            assertEquals("waiting_user", session.workers.single().status)
            assertEquals("waiting_user", ws.workers.single { it.id == question.worker_id }.status)
            val option = if (kind == "decision") "summary" else "cancel"
            repo.submitWorkerDecision(session.id, message, option, if (kind == "decision") "  Include links  " else "")
            assertEquals("/api/v1/sessions/${session.id}/worker-decision", lastPath)
            assertEquals("POST", lastMethod)
            assertEquals(json("task_id" to message.decisionTaskId, "activity_id" to message.id,
                "worker_id" to question.worker_id, "question_id" to question.question_id, "option_id" to option).apply {
                if (kind == "decision") addProperty("custom_input", "Include links")
            }, lastBody)
            val refreshed = repo.load()
            val settled = refreshed.sessions.single { it.id == session.id }
            val status = if (kind == "decision") "confirmed" else "canceled"
            assertEquals(status, settled.messages.single().card_status)
            assertFalse(settled.needsYou)
            assertFalse(settled.messages.single().pendingWorkerDecision)
            assertEquals(if (kind == "decision") "succeeded" else "canceled", settled.workers.single().status)
            assertEquals(settled.messages, repo.conversationMessages(session.id))
            assertEquals(409, (runCatching { repo.submitWorkerDecision(session.id, message, option) }.exceptionOrNull() as ApiFailure).status)
        }
    }
}
