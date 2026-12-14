package com.skiff.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class Stage2TasksWorkspaceTest {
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
        assertTrue(runCatching { repo.cancelQuestion(updateSession.id, updateMsg) }.exceptionOrNull() is IllegalArgumentException)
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

    @Test fun projectNodeRelationAddEditClearValidationAndLiveAliasMerge() = runBlocking {
        val preview = PreviewEndpoint(true)
        val repo = Repository(preview, "preview@test")
        val initial = repo.load()
        val p1 = initial.projects.single { it.id == "p-1" }
        assertEquals(1, p1.node_relations.size)
        assertEquals("demo-mac", p1.node_relations.single().node_id)
        assertEquals(p1.node_relations, repo.projectNodeRelations("p-1"))

        // Rename node -> project relation node_name reflects live alias
        val mac = initial.nodes.single { it.node_id == "demo-mac" }
        repo.renameNode(mac, "Dev Mac")
        assertEquals("Dev Mac", repo.projectNodeRelations("p-1").single { it.node_id == "demo-mac" }.node_name)

        // Add purpose for another persistent node, edit, and clear with empty string
        repo.saveProjectNodeRelation("p-1", "demo-linux", "  CI build runner  ")
        val withLinux = repo.projectNodeRelations("p-1")
        assertEquals("CI build runner", withLinux.single { it.node_id == "demo-linux" }.relation_description)
        repo.saveProjectNodeRelation("p-1", "demo-linux", "")
        assertEquals("", repo.projectNodeRelations("p-1").single { it.node_id == "demo-linux" }.relation_description)

        // Validation: <=200 Unicode code points, single line, no control chars
        assertTrue(validNodePurpose("😀".repeat(200)))
        assertFalse(validNodePurpose("😀".repeat(201)))
        assertFalse(validNodePurpose("line1\nline2"))
        assertFalse(validNodePurpose("line1\u2028line2"))
        assertEquals(400, (runCatching { repo.saveProjectNodeRelation("p-1", "demo-mac", "Bearer secret-token") }.exceptionOrNull() as ApiFailure).status)
        assertEquals(404, (runCatching { repo.saveProjectNodeRelation("missing", "demo-mac", "note") }.exceptionOrNull() as ApiFailure).status)
        // Deprecated POST/DELETE endpoints return 410
        assertEquals(410, (runCatching { preview.request("/api/v1/projects/p-1/nodes", "POST", json("node_id" to "demo-mac")) }.exceptionOrNull() as ApiFailure).status)
        assertEquals(410, (runCatching { preview.request("/api/v1/projects/p-1/nodes/demo-mac", "DELETE", null) }.exceptionOrNull() as ApiFailure).status)
        assertTrue(projectNodeRelationErrorText(ApiFailure(400), false).contains("200"))
        assertTrue(projectNodeRelationErrorText(ApiFailure(404), true).contains("no longer exists"))
    }

    @Test fun structuredTasksActivitiesHistoryManualActionsAndDeltaSync() = runBlocking {
        val preview = PreviewEndpoint(true)
        val repo = Repository(preview, "preview@test")
        val initial = repo.load()
        val p1 = initial.projects.single { it.id == "p-1" }
        val p3 = initial.projects.single { it.id == "p-3" }
        assertTrue(p1.hasStructuredTasks(initial))
        // Same session hosts parallel tasks across two different projects
        val releaseTask = p1.resolvedActiveTasks(initial).single { it.id == "task-preview-release" }
        val apiTask = p3.resolvedActiveTasks(initial).single { it.id == "task-preview-api" }
        assertEquals(releaseTask.session_id, apiTask.session_id)
        assertEquals(listOf("device_run", "collaboration"), releaseTask.activities.map { it.activity_type })
        assertTrue(p1.resolvedIndependentActivities(initial).any { it.id == "w-stage2-indep" && it.task_id == null })
        assertTrue(p3.resolvedIndependentActivities(initial).any { it.id == "collab-stage2-summary" && it.task_id == null })

        // On-demand history query returns closed tasks
        val allP1 = repo.projectTasks("p-1", "all")
        assertTrue(allP1.tasks.any { it.id == "task-preview-history" && it.status == "done" })

        // Edit task title & summary
        val edited = repo.updateTask("task-preview-docs", "  Updated checklist  ", "  Synced final items  ")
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
        assertTrue(afterCancel.projects.single { it.id == "p-1" }.resolvedActiveTasks(afterCancel).none { it.id == "task-preview-release" })
        assertTrue(repo.projectTasks("p-1", "all").tasks.any { it.id == "task-preview-release" && it.status == "canceled" })

        // Top-level projection fallback and legacy server compatibility
        val topLevelOnly = Workspace(
            projects = listOf(Project("p-top", "Top")),
            tasks = listOf(ProjectTask("t1", "p-top", title = "Top task", status = "doing")),
            activities = listOf(ProjectActivity("a1", "device_run", "running", project_id = "p-top", task_id = null))
        )
        assertTrue(topLevelOnly.projects.single().hasStructuredTasks(topLevelOnly))
        assertEquals(listOf("t1"), topLevelOnly.projects.single().resolvedActiveTasks(topLevelOnly).map { it.id })
        assertEquals(listOf("a1"), topLevelOnly.projects.single().resolvedIndependentActivities(topLevelOnly).map { it.id })

        val legacyWorkspace = Workspace(projects = listOf(Project("p-legacy", "Legacy")))
        assertFalse(legacyWorkspace.projects.single().hasStructuredTasks(legacyWorkspace))

        // SSE events & delta domain query
        assertTrue(WorkspaceEvent("1", "task.updated", "t-1", json(), "task").invalidatesWorkspace())
        assertTrue(WorkspaceEvent("1", "task.updated", "t-1", json(), "task").refreshesProjects())
        assertTrue(WorkspaceEvent("2", "project.updated", "p-1", json(), "project").refreshesProjects())
        assertFalse(WorkspaceEvent("3", "node.updated", "n-1", json(), "node").refreshesProjects())

        val calls = mutableListOf<String>()
        val deltaRepo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                calls += path
                return when {
                    path == "/api/me" -> json("subject" to "sub", "user_id" to "u1")
                    path == "/api/v1/workspace" -> json("cursor" to "c1", "projects" to emptyList<Any>())
                    path == "/api/v1/workspace/delta?since=c1&domains=projects" -> json("cursor" to "c2",
                        "tasks" to listOf(json("id" to "t-delta", "project_id" to "p-1", "title" to "Delta task", "status" to "doing")),
                        "activities" to emptyList<Any>())
                    else -> error("Unexpected: $path")
                }
            }
        }, "test@example.test")
        val base = deltaRepo.load()
        val synced = deltaRepo.load(base, refreshProjects = true, refreshIdentity = false)
        assertEquals(listOf("t-delta"), synced.tasks?.map { it.id })
        assertTrue(calls.contains("/api/v1/workspace/delta?since=c1&domains=projects"))

        assertTrue(projectTaskErrorText(ApiFailure(409), false).contains("已结项"))
        assertTrue(projectTaskErrorText(ApiFailure(404), true).contains("no longer exists"))
        assertTrue(projectTaskErrorText(ApiFailure(400), false).contains("标题和摘要"))
    }
}
