package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class WorkerTasksTest {
    @Test fun snapshotDetailAndTerminalDelta() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val initial = repo.load()
        assertTrue(initial.workers.filter { it.active }.map { it.status }.containsAll(listOf("queued", "running", "waiting_user")))
        assertTrue(WorkspaceEvent("8", "worker.updated", "w-running", json()).invalidatesWorkspace())
        val unrelated = mergeWorkspace(initial, json("cursor" to "1", "workers" to emptyList<Worker>()))
        assertEquals(initial.tasks, unrelated.tasks)
        assertEquals(1, repo.cancelWorkers(initial.workers.single { it.id == "w-stage2-run" }.session_id!!, listOf("w-stage2-run")))
        val updated = repo.load()
        assertFalse(updated.workers.any { it.id == "w-stage2-run" && it.active })
        val task = updated.tasks.single { it.code == "T-001" }
        assertEquals("doing", task.status)
        assertEquals("canceled", task.activities.single { it.id == "w-stage2-run" }.status)
    }

    @Test fun directedSourcesAndQueueOwnership() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val messages = repo.conversationMessages("s-review")
        val collab = messages.single { it.source?.kind == "collaboration" }
        val forward = messages.single { it.source?.kind == "forward" }
        assertEquals("From Coordinator", collab.source!!.label(true))
        assertFalse(collab.canManageQueue)
        assertFalse(collab.copy(status = "failed").canRetryDelivery)
        assertTrue(forward.copy(status = "failed").canRetryDelivery)
        val delivered = forward.copy(status = "sent", turnId = "attempt")
        val failure = Message("assistant", "Unavailable", "failure", status = "failed", replyToMessageId = delivered.id)
        assertFalse(delivered.canRetryDelivery)
        assertTrue(failure.replyFailed && !failure.canRetryDelivery && failure.canRetryReply)
        assertNull(failure.transcriptText)
        assertNull(failure.copy(text = "", error = "Unavailable").transcriptText)
        assertEquals("Unavailable", failure.copy(status = "sent", interrupted = true).transcriptText)
        assertEquals(forward.text, forward.copy(status = "failed").transcriptText)
        assertFalse(Message.from(failure.copy(retryable = false).wire()).allowsRetry)
        assertEquals(409, (runCatching { repo.cancelQueuedMessage("s-review", collab.id) }.exceptionOrNull() as ApiFailure).status)
        assertEquals(409, (runCatching { repo.interruptQueuedMessage("s-review", collab.id) }.exceptionOrNull() as ApiFailure).status)
        assertTrue(forward.canManageQueue)
        repo.cancelQueuedMessage("s-review", forward.id)
        val remaining = repo.conversationMessages("s-review")
        assertTrue(collab in remaining)
        assertTrue(remaining.none { it.id == forward.id })
        for ((channel, labels) in mapOf("feishu" to ("来自飞书" to "From Feishu"),
            "wechat" to ("来自企业微信" to "From WeCom"), "webhook" to ("来自 Webhook" to "From Webhook"),
            "session" to ("来自其他会话" to "From another chat"))) {
            val source = MessageSource("forward", channel)
            assertEquals(labels.first, source.label(false))
            assertEquals(labels.second, source.label(true))
        }
        val legacy = Message.from(json("role" to "user", "status" to "queued", "content" to "Follow up"))
        assertNull(legacy.source)
        assertTrue(legacy.canManageQueue)
    }
}
