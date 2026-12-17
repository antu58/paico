package com.paico.mobile

import androidx.compose.ui.unit.dp
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class ProjectActiveTasksTest {
    @Test fun overviewGridBreakpoints() {
        assertEquals(listOf(1, 1, 2, 2, 2, 2, 2, 3, 3),
            listOf(390, 599, 600, 673, 720, 840, 959, 960, 1280).map { projectColumns(it.dp) })
    }

    @Test fun snapshotDetailAndTerminalDelta() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val initial = repo.load()
        assertEquals(1, initial.projects.single { it.id == "p-1" }.archived_task_count)
        val project = initial.projects.single { it.id == "p-3" }
        assertEquals(listOf("waiting_user", "running", "queued"), project.active_tasks.map { it.status })
        assertEquals(project.active_tasks, repo.projectActiveTasks(project.id))
        assertTrue(repo.projectActiveTasks("p-2").isEmpty())
        assertEquals(404, (runCatching { repo.projectActiveTasks("missing") }.exceptionOrNull() as ApiFailure).status)
        assertTrue(WorkspaceEvent("9", "project.updated", project.id, json()).invalidatesWorkspace())
        assertTrue(WorkspaceEvent("8", "worker.updated", "w-running", json()).invalidatesWorkspace())
        val unrelated = mergeWorkspace(initial, json("cursor" to "1", "workers" to emptyList<Worker>()))
        assertEquals(initial.projects, unrelated.projects)
        repo.cancelWorker("w-running")
        val delta = json("cursor" to "2", "projects" to repo.load().projects)
        val updated = mergeWorkspace(unrelated, delta).projects.single { it.id == project.id }
        assertEquals(listOf("w-project-review", "w-queued"), updated.active_tasks.map { it.worker_id })
        val legacy = Project.from(json("id" to "old", "name" to "Legacy project"))
        assertTrue(legacy.active_tasks.isEmpty())
        assertNull(ProjectActiveTask.from(json("worker_id" to "unlinked", "session_id" to null)).session_id)
    }

    @Test fun directedSourcesAndQueueOwnership() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val messages = repo.conversationMessages("s-project-review")
        val collab = messages.single { it.source?.kind == "collaboration" }
        val forward = messages.single { it.source?.kind == "forward" }
        assertEquals("From Project lead", collab.source!!.label(true))
        assertFalse(collab.canManageQueue)
        assertFalse(collab.copy(status = "failed").canRetryDelivery)
        assertTrue(forward.copy(status = "failed").canRetryDelivery)
        val delivered = forward.copy(status = "sent", turnId = "attempt")
        val failure = Message("assistant", "Unavailable", "failure", status = "failed", replyToMessageId = delivered.id)
        assertFalse(delivered.canRetryDelivery)
        assertTrue(failure.replyFailed && !failure.canRetryDelivery && failure.canRetryReply)
        assertFalse(Message.from(failure.copy(retryable = false).wire()).allowsRetry)
        assertEquals(409, (runCatching { repo.cancelQueuedMessage("s-project-review", collab.id) }.exceptionOrNull() as ApiFailure).status)
        assertEquals(409, (runCatching { repo.interruptQueuedMessage("s-project-review", collab.id) }.exceptionOrNull() as ApiFailure).status)
        assertTrue(forward.canManageQueue)
        repo.cancelQueuedMessage("s-project-review", forward.id)
        val remaining = repo.conversationMessages("s-project-review")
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
