package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

class ChatPanelTest {
    private val main = Conversation("m", "b", userId = "u", isMain = true)
    private val worker = Worker("w", "b", "Build", "running", "node", "engine", session_id = "m", stop_id = "attempt")
    private val order = BotCollaboration("c", "Review", "running", "peer", "m", "other")

    @Test fun onlyThisConversationsBackgroundWorkOpensActivity() {
        val idle = main.copy(activeTurnId = "thinking", needsYou = true, messages = listOf(Message("user", "Later", "q", status = "queued")))
        for (workspace in listOf(Workspace(), Workspace(workers = listOf(worker.copy(session_id = "other"))),
                Workspace(collaborations = listOf(order.copy(expect_reply = false))),
                Workspace(workers = listOf(worker.copy(status = "waiting_user"))))) {
            assertEquals(ChatSection.Sessions, idle.backgroundWork(workspace).opening)
        }
        for (workspace in listOf(Workspace(workers = listOf(worker)), Workspace(collaborations = listOf(order))))
            assertEquals(ChatSection.Running, idle.backgroundWork(workspace).opening)
    }

    @Test fun aConfirmationNeverStopsAReplacementAttempt() {
        val others = listOf(worker.copy(id = "new", stop_id = "second"), worker.copy(id = "parallel", node_id = "other"))
        val latest = main.backgroundWork(Workspace(workers = others + worker))
        assertEquals(2, latest.devices.size)
        val original = main.backgroundWork(Workspace(workers = listOf(worker))).devices.single()
        assertEquals(listOf("attempt"), original.remaining(latest))
        assertTrue(original.remaining(main.backgroundWork(Workspace(workers = others))).isEmpty())
        val confirm = order.copy(activity_id = "first")
        assertFalse(confirm.stillRunning(main.backgroundWork(Workspace(collaborations = listOf(order.copy(activity_id = "next"))))))
        assertTrue(confirm.stillRunning(main.backgroundWork(Workspace(collaborations = listOf(confirm)))))
    }

    @Test fun offlinePreviewDrivesTheSameEntriesAndTaskHistory() = kotlinx.coroutines.runBlocking {
        val repo = Repository(PreviewEndpoint(true).apply { seedActivityControls() }, "test")
        val workspace = repo.load()
        val history = repo.tasks("all").tasks
        for (name in listOf("idle", "queue", "reply", "stream", "device", "collab", "multi")) {
            val chat = workspace.sessions.single { it.id == "controls-$name" }
            val busy = name in listOf("device", "collab", "multi")
            assertEquals(if (busy) ChatSection.Running else ChatSection.Sessions, chat.backgroundWork(workspace).opening)
        }
        assertEquals(listOf("controls-current", "controls-complete"),
            chatTasks("controls-multi", workspace.tasks, history).map { it.id })
        assertEquals(listOf("controls-other"), chatTasks("controls-idle", workspace.tasks, history).map { it.id })
    }

    @Test fun taskHistoryOnlyAddsCompletedRowsForTheCurrentSession() {
        val current = Task("1", session_id = "m", title = "Open", status = "doing")
        val done = current.copy(id = "2", status = "done")
        val other = done.copy(id = "3", session_id = "other")
        val archived = listOf(done, done.copy(id = "1"), other, current.copy(id = "stale"))
        assertEquals(listOf(current, done), chatTasks("m", listOf(current, other), archived))
        assertTrue(chatTasks(null, listOf(current.copy(session_id = null)), archived).isEmpty())
    }
}
