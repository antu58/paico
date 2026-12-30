package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class WorkerCancellationTest {
    @Test fun copyOnlySettledMessageBodies() {
        val reply = Message("assistant", " **Notes** ")
        assertTrue(reply.isSettled)
        assertEquals(reply.text, reply.transcriptText)
        assertEquals(reply.text, reply.copy(role = "user").transcriptText)
        assertNull(reply.copy(text = "  ").transcriptText)
        assertFalse(reply.copy(interrupted = true).isSettled)
        for (status in listOf("queued", "sending", "failed", "streaming")) assertFalse(reply.copy(status = status).isSettled)
    }

    @Test fun localMessageDates() {
        val zone = java.time.ZoneOffset.ofHours(8)
        val day = java.time.LocalDate.of(2026, 12, 19)
        val before = "2026-12-18T15:59:00Z"
        assertEquals("23:59", messageTime(before, zone, day.minusDays(1)))
        assertEquals("12月18日 23:59", messageTime(before, zone, day))
        assertEquals("00:00", messageTime("2026-12-18T16:00:00Z", zone, day))
        assertEquals("Dec 18 23:59", messageTime(before, zone, day, english = true))
        assertEquals("2026年12月18日 23:59", messageTime(before, zone, day.plusYears(1)))
        assertEquals("Dec 18, 2026 23:59", messageTime(before, zone, day.plusYears(1), english = true))
        assertEquals("2026/12/18 23:59", messageTime(before, zone, day.plusYears(1), compact = true))
    }

    @Test fun messageTimestampSurvivesHistoryAndCache() {
        val raw = "2026-12-14T08:05:01.123456789+08:00"
        val message = Message.from(json("role" to "user", "created_at" to raw))
        assertEquals(raw, Message.from(message.wire()).createdAt)
        assertEquals("00:05", messageTime(message.createdAt, java.time.ZoneOffset.UTC))
        assertNull(messageTime(""))
        assertNull(messageTime("invalid"))
    }

    @Test fun exactPostRequestAndSessionConvergenceAcrossActiveWorkers() = runBlocking {
        val preview = PreviewEndpoint(true)
        val requests = mutableListOf<Triple<String, String, JsonObject?>>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                requests.add(Triple(path, method, body))
                return preview.request(path, method, body)
            }
        }
        val repo = Repository(endpoint, "preview")
        val initial = repo.load()
        val sessionId = "s-3"
        val session = initial.sessions.single { it.id == sessionId }
        assertEquals("running", session.status)
        assertEquals(setOf("queued", "running"), initial.workers.filter { it.session_id == sessionId }.map { it.status }.toSet())
        assertTrue(session.messages.last().text.isNotBlank())
        for ((id, remainingStatus) in listOf("w-queued" to "running", "w-running" to "idle")) {
            assertEquals(1, repo.cancelWorkers(sessionId, listOf(id)))
            assertEquals(Triple("/api/v1/sessions/$sessionId/workers/cancel", "POST", json("activities" to listOf(id))), requests.last())
            val snapshot = repo.load()
            val refreshed = snapshot.sessions.single { it.id == sessionId }
            assertEquals("canceled", snapshot.workers.single { it.id == id }.status)
            assertEquals(refreshed.messages, repo.conversationMessages(sessionId))
            assertEquals(remainingStatus, refreshed.status)
            assertFalse(refreshed.needsYou)
            assertEquals(initial.sessions.filterNot { it.id == sessionId }, snapshot.sessions.filterNot { it.id == sessionId })
        }
        assertTrue(repo.load().workers.filter { it.session_id == sessionId }.all { it.status == "canceled" })
        repo.deleteConversation(sessionId)
        assertFalse(repo.load().sessions.any { it.id == sessionId })
    }

    @Test fun waitingWorkerCancellationSettlesOnlyItsOwnPendingDecision() = runBlocking {
        val repo = Repository(PreviewEndpoint(false), "preview")
        val initial = repo.load()
        for (kind in listOf("permission", "decision")) {
            val session = initial.sessions.single { it.id == "s-worker-$kind" }
            val question = session.messages.single().question_card!!.worker_decision!!
            assertEquals("waiting_user", initial.workers.single { it.id == question.worker_id }.status)
            assertTrue(session.needsYou)
            assertEquals(0, repo.cancelWorkers(session.id, listOf(question.worker_id)))
            assertEquals(session, repo.load().sessions.single { it.id == session.id })
            repo.submitWorkerDecision(session.id, session.messages.single(), "cancel")
            val snapshot = repo.load()
            val settled = snapshot.sessions.single { it.id == session.id }
            assertEquals("canceled", snapshot.workers.single { it.id == question.worker_id }.status)
            assertEquals("canceled", settled.messages.single().card_status)
            assertFalse(settled.messages.single().pendingWorkerDecision)
            assertEquals("idle", settled.status)
            assertFalse(settled.needsYou)
            assertEquals(settled.messages, repo.conversationMessages(session.id))
            assertEquals(409, (runCatching { repo.submitWorkerDecision(session.id, session.messages.single(), "cancel") }.exceptionOrNull() as ApiFailure).status)
            if (kind == "permission") {
                assertEquals(initial.sessions.single { it.id == "s-worker-decision" },
                    snapshot.sessions.single { it.id == "s-worker-decision" })
            }
        }
    }

    @Test fun unknownOrTerminalWorkerDoesNotMutatePreview() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val initial = repo.load()
        assertEquals(0, repo.cancelWorkers("s-3", listOf("missing", "w-1", "w-stage2-run")))
        assertEquals(404, (runCatching { repo.cancelWorkers("missing", listOf("w-running")) }.exceptionOrNull() as ApiFailure).status)
        val after = repo.load()
        assertEquals(initial.workers, after.workers)
        assertEquals(initial.sessions, after.sessions)
    }

    @Test fun groupsDeviceWorkByNodeAndKeepsCurrentAttempts() {
        val a = Worker("run", "pai", "review", "running", "mac", "codex", session_id = "s",
            stop_id = "resume", started_at = "2026-01-03T00:00:00Z")
        val work = Conversation("s", "pai").backgroundWork(Workspace(workers = listOf(a,
            a.copy(id = "earlier", stop_id = "run2", started_at = "2026-01-02T00:00:00Z"),
            a.copy(id = "ask", status = "waiting_user"), a.copy(id = "other", session_id = "remote"),
            a.copy(id = "queued", status = "queued", node_id = "desktop", stop_id = null))))
        assertEquals(2, work.devices.size)
        val mac = work.devices.single { it.id == "mac" }
        assertEquals(setOf("resume", "run2"), mac.activities.toSet())
        assertEquals(java.time.Instant.parse("2026-01-02T00:00:00Z"), mac.start)
        val queued = work.devices.single { it.id == "desktop" }
        assertNull(queued.start)
        assertEquals(listOf("queued"), queued.activities)
    }

    @Test fun sessionIdIsEncodedAsAnIndividualPathSegment() = runBlocking {
        val endpoint = object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                assertEquals("/api/v1/sessions/a%2Fb%20c%3F/workers/cancel", path)
                assertEquals("POST", method)
                assertEquals(json("activities" to listOf("resume")), body)
                return json("canceled_workers" to 1)
            }
        }
        assertEquals(1, Repository(endpoint, "preview").cancelWorkers("a/b c?", listOf("resume")))
    }
}
