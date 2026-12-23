package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class Stage2TasksWorkspaceTest {
    @Test fun ui07PreviewDeviceRunLinksToOriginalConversationAndTask() = runBlocking {
        val state = Repository(PreviewEndpoint(true), "preview@test").load()
        val chat = state.sessions.single { it.id == "session-workspace-stage2" }
        assertEquals("task-preview-release", chat.backgroundWork(state).workers.single { it.id == "w-stage2-run" }.task_id)
    }

    @Test fun workspaceActionContractConfirmCancelExpiredAndActiveWorkerConflict() = runBlocking {
        val preview = PreviewEndpoint(true)
        val requests = mutableListOf<Pair<String, String>>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                requests += method to path
                return preview.request(path, method, body)
            }
        }
        val repo = Repository(endpoint, "preview@test")
        val initial = repo.load()
        val updateSession = initial.sessions.single { it.id == "session-workspace-stage2" }
        val updateMsg = updateSession.messages.single { it.question_card?.workspace_action != null }
        assertTrue(updateMsg.pendingWorkspaceAction)
        assertFalse(updateMsg.pendingWorkerDecision)
        assertEquals(updateMsg, Message.from(updateMsg.wire()))
        assertTrue(updateSession.attentionMessages(initial).any { it.id == updateMsg.id })

        assertEquals("task-preview-config", updateMsg.decisionTaskId)
        val card = requireNotNull(updateMsg.question_card)
        for (invalid in listOf(updateMsg.copy(question_card = card.copy(task_id = "other")),
            updateMsg.copy(id = "wrong", question_card = card.copy(activity_id = "wrong")))) {
            val failure = runCatching { repo.answerWorkspaceAction(updateSession.id, invalid, "cancel") }.exceptionOrNull()
            assertEquals(409, (failure as ApiFailure).status)
        }
        // Confirm update_skill via dedicated workspace-action endpoint (never worker cancel)
        val beforeVersion = initial.skills.single { it.id == "skill-1" }.version
        repo.answerWorkspaceAction(updateSession.id, updateMsg, "confirm")
        assertTrue(requests.any { it == ("POST" to "/api/v1/sessions/${updateSession.id}/workspace-action") })
        assertTrue(requests.none { it.second.contains("/workers/") && it.second.endsWith("/cancel") })
        val afterUpdate = repo.load()
        assertEquals(beforeVersion + 1, afterUpdate.skills.single { it.id == "skill-1" }.version)
        val settledUpdate = afterUpdate.sessions.single { it.id == updateSession.id }
        assertEquals("confirmed", settledUpdate.messages.single { it.id == updateMsg.id }.card_status)
        assertFalse(settledUpdate.needsYou)

        // Cancel delete_skill preserves skill and settles card as canceled
        repo.answerWorkspaceAction("s-workspace-stage2-delete", initial.sessions.single { it.id == "s-workspace-stage2-delete" }
                .messages.single { it.pendingWorkspaceAction }, "cancel")
        val afterCancel = repo.load()
        assertTrue(afterCancel.skills.any { it.id == "skill-2" })
        assertEquals("canceled", afterCancel.sessions.single { it.id == "s-workspace-stage2-delete" }
            .messages.single { it.question_card?.workspace_action != null }.card_status)

        // disable_device_agent conflict (409 ACTIVE_WORKERS_EXIST) keeps card pending
        val conflict = runCatching {
            repo.answerWorkspaceAction("s-workspace-stage2-agent", initial.sessions.single { it.id == "s-workspace-stage2-agent" }
                .messages.single { it.pendingWorkspaceAction }, "confirm")
        }.exceptionOrNull() as ApiFailure
        assertEquals(409, conflict.status)
        assertEquals("ACTIVE_WORKERS_EXIST", conflict.body.str("code"))
        assertTrue(workspaceActionErrorText(conflict, false).contains("仍在任务执行").not())
        assertTrue(workspaceActionErrorText(conflict, false).contains("设备智能体仍有任务执行"))
        assertTrue(workspaceActionErrorText(conflict, true).contains("still running tasks"))
        val stillPending = repo.load().sessions.single { it.id == "s-workspace-stage2-agent" }
            .messages.single { it.question_card?.workspace_action != null }
        assertTrue(stillPending.pendingWorkspaceAction)
        assertNull(stillPending.card_status)

        // Expired 409 maps to human-readable message
        val expiredFailure = ApiFailure(409, json("status" to "expired", "error" to "workspace action expired"))
        assertTrue(workspaceActionErrorText(expiredFailure, false).contains("已失效"))
        assertTrue(workspaceActionErrorText(expiredFailure, true).contains("expired"))
    }

    @Test fun switchingAccountsDiscardsTasksAndDoesNotSendThePreviousCursor() = runBlocking {
        val old = Workspace(account = Account("old", "a"), tasks = listOf(Task("old", title = "private")), cursor = "old")
        val repo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?) = when (path) {
                "/api/me" -> json("user_id" to "b", "subject" to "new")
                "/api/v1/workspace?message_limit=48" -> json("cursor" to "new")
                else -> error(path)
            }
        }, "test")
        assertTrue(repo.load(old).tasks.isEmpty())
        assertTrue(runCatching { mergeWorkspace(old, json("profile" to json("user_id" to "b"))) }.isFailure)
    }

    @Test fun activityAliasReflectsRename() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview@test")
        val mac = repo.load().nodes.single { it.node_id == "demo-mac" }
        repo.renameNode(mac, "Dev Mac")
        val run = repo.load().tasks.single { it.code == "T-001" }.activities.single { it.node_id == mac.node_id }
        assertEquals("Dev Mac", run.node_alias)
    }

    @Test fun structuredTasksActivitiesHistoryManualActionsAndDeltaSync() = runBlocking {
        val preview = PreviewEndpoint(true)
        val repo = Repository(preview, "preview@test")
        val initial = repo.load()
        val releaseTask = initial.tasks.single { it.id == "task-preview-release" }
        val apiTask = initial.tasks.single { it.id == "task-preview-api" }
        assertEquals(releaseTask.session_id, apiTask.session_id)
        assertEquals(listOf("device_run", "collaboration"), releaseTask.activities.map { it.activity_type })

        // On-demand history query returns closed tasks
        val all = repo.tasks("all")
        assertTrue(all.tasks.any { it.id == "task-preview-history" && it.status == "done" })

        // Edit task title & summary
        val edited = repo.patchTask("task-preview-docs", "  Updated checklist  ", "  Synced final items  ").task
        assertEquals("Updated checklist", edited.title)
        assertEquals("Synced final items", edited.summary)

        // Complete task without active workers
        val completed = repo.completeTask("task-preview-docs")
        assertEquals("done", completed.task.status)
        assertFalse(completed.hasActiveWorkers)
        assertEquals(409, (runCatching { repo.cancelTask("task-preview-docs") }.exceptionOrNull() as ApiFailure).status)

        // Cancel task with active worker reports has_active_workers == true AND keeps worker running!
        val canceled = repo.cancelTask("task-preview-release")
        assertEquals("canceled", canceled.task.status)
        assertTrue(canceled.hasActiveWorkers)
        val afterCancel = repo.load()
        assertEquals("running", afterCancel.workers.single { it.id == "w-stage2-run" }.status)
        assertTrue(afterCancel.tasks.none { it.id == "task-preview-release" })
        assertTrue(repo.tasks("all").tasks.any { it.id == "task-preview-release" && it.status == "canceled" })

        val replacement = mergeWorkspace(initial, json("cursor" to "new", "tasks" to listOf(releaseTask)))
        assertEquals(listOf(releaseTask), replacement.tasks)
        assertEquals(replacement.tasks, mergeWorkspace(replacement, json("cursor" to "later")).tasks)
        assertTrue(mergeWorkspace(replacement, json("cursor" to "last", "tasks" to emptyList<Task>())).tasks.isEmpty())

        // SSE events & delta domain query
        assertTrue(WorkspaceEvent("1", "task.updated", "t-1", json(), "task").invalidatesWorkspace())
        fun domains(event: String) = WorkspaceEvent("1", event, "id", json()).workspaceDomains()
        assertEquals(setOf("tasks"), domains("task.updated"))
        assertEquals(setOf("tasks"), domains("item.updated"))
        assertEquals(setOf("bots", "tasks"), domains("bot.updated"))
        assertEquals(setOf("workers"), domains("worker.updated"))
        assertEquals(setOf("collaborations"), domains("collaboration.updated"))
        assertTrue(domains("node.updated").isEmpty())

        val calls = mutableListOf<String>()
        val deltaRepo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                calls += path
                return when {
                    path == "/api/me" -> json("subject" to "sub", "user_id" to "u1")
                    path.substringBefore('?') == "/api/v1/workspace" -> json("cursor" to "c1", "tasks" to emptyList<Any>())
                    path == "/api/v1/workspace/delta?since=c1&message_limit=48&domains=tasks" -> json("cursor" to "c2",
                        "tasks" to listOf(json("id" to "t-delta", "title" to "Delta task", "status" to "doing")),
                        "bots" to listOf(json("id" to "b", "kind" to "member")))
                    else -> error("Unexpected: $path")
                }
            }
        }, "test@example.test")
        val base = deltaRepo.load()
        val synced = deltaRepo.load(base, forcedDomains = setOf("tasks"), refreshIdentity = false)
        assertEquals(listOf("t-delta"), synced.tasks.map { it.id })
        assertEquals("b", synced.bots.single().id)
        assertTrue(calls.contains("/api/v1/workspace/delta?since=c1&message_limit=48&domains=tasks"))

        assertTrue(taskErrorText(ApiFailure(409), false).contains("已变化"))
        assertTrue(taskErrorText(ApiFailure(404), true).contains("no longer exists"))
        assertTrue(taskErrorText(ApiFailure(400), false).contains("标题和摘要"))
    }
}
