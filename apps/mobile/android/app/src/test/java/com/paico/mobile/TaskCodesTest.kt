package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class TaskCodesTest {
    @Test fun taskCommandsPreserveObservedVersionAndCreationIntent() = runBlocking {
        val writes = mutableListOf<com.google.gson.JsonObject>()
        val endpoint = object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                writes.add(requireNotNull(body))
                return json("id" to "task", "title" to "Review", "version" to 7)
            }
        }
        val repo = Repository(endpoint, "preview")
        val task = repo.createProjectTask(null, "Review", requestId = "draft-one")
        assertEquals("draft-one", writes.first().str("client_request_id"))
        repo.patchTask(task.id, title = "Revised", version = task.version)
        repo.linkTask(task.id, null, task.version)
        repo.startTask(task.id, task.version)
        repo.completeTask(task.id, task.version)
        repo.reopenProjectTask(task.id, version = task.version)
        repo.cancelTask(task.id, task.version)
        assertEquals(7, writes.size)
        writes.drop(1).forEach { assertEquals(7L, it["expected_version"].asLong) }
    }

    @Test fun activityMessageAnchorsAreOptional() {
        val record = json("id" to "w", "activity_type" to "device_run", "session_id" to "s")
        assertNull(ProjectActivity.from(record).message_id)
        record.addProperty("message_id", "m")
        assertEquals("m", ProjectActivity.from(record).message_id)
    }

    @Test fun decodesSevenStatesAndKeepsOldRows() {
        val rows = listOf("planned", "todo", "doing", "needs-you", "blocked", "done", "canceled").map { state ->
            ProjectTask.from(json("id" to "stable", "project_id" to "p", "status" to state,
                "code" to "T-001", "title" to "Deploy preview"))
        }
        assertEquals(listOf("needs-you", "doing", "todo", "planned"), TaskFilter.activeGroups.map { it.wire })
        assertEquals(listOf(2, 1, 1, 1), TaskFilter.activeGroups.map { rows.count(it::includes) })
        assertEquals(5, rows.count { it.active })
        assertEquals(3, rows.count { it.inProgress })
        assertEquals(1, rows.count { it.planned })
        assertTrue(rows.first().matches(" t-001 "))
        assertTrue(rows.first().matches("PREVIEW"))
        assertFalse(rows.first().matches("t-1"))
        val old = ProjectTask.from(json("id" to "legacy", "project_id" to "p", "title" to "Old", "status" to "future"))
        assertEquals("legacy", old.id)
        assertEquals("", old.code)
        assertTrue(old.active)
        assertFalse(old.inProgress)
        assertFalse(old.planned)
        val plan = rows.first()
        assertEquals(listOf("c", "a", "b"), listOf(
            plan.copy(id = "b", created_at = "2026-12-12T10:00:00.1Z"),
            plan.copy(id = "a", created_at = "2026-12-12T10:00:00.1Z"),
            plan.copy(id = "c", created_at = "2026-12-12T10:00:00Z")
        ).planQueue().map { it.id })
    }

    @Test fun projectTaskOwnerAndCollaborationFollowMovesAndUnlink() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val original = repo.tasks(taskCode = "T-001").tasks.single()
        assertEquals("bot-2", original.activities.single { it.activity_type == "collaboration" }.target_bot_id)
        for (project in listOf("p-2", null, "p-1")) {
            val task = repo.linkTask(original.id, project).task
            assertEquals(original.code, task.code)
            assertEquals(original.bot_id, task.bot_id)
            assertEquals(original.activities, task.activities)
            val workspace = repo.load()
            val containers = workspace.projects.filter { it.resolvedActiveTasks(workspace).contains(task) }
            assertEquals(listOfNotNull(project), containers.map { it.id })
            assertEquals(project == null, workspace.personalTasks.contains(task))
            assertEquals(listOfNotNull(project),
                repo.search(SearchOptions(task.code, SearchScope.Projects, task.bot_id)).projects.map { it.id })
        }
    }

    @Test fun personalTodoKeepsCodeWhenLinked() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val task = repo.createProjectTask(null, "Review", status = "todo")
        assertNull(task.project_id)
        assertEquals("todo", task.status)
        val linked = repo.linkTask(task.id, "p-1").task
        assertEquals(task.code, linked.code)
        assertEquals("p-1", linked.project_id)
    }

    @Test fun previewTaskLifecycleSearchAndIndependentActivities() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val initial = repo.load()
        val open = repo.tasks()
        assertEquals(6, open.tasks.size)
        assertEquals(3, repo.tasks(status = "in_progress").tasks.size)
        for (state in listOf("todo", "doing", "needs-you", "blocked")) {
            assertEquals(listOf(state), repo.tasks(status = state).tasks.map { it.status })
        }
        assertEquals(listOf("T-007", "T-006"), repo.tasks(status = "planned").tasks.planQueue().map { it.code })
        assertTrue(open.tasks.any { it.activities.isNotEmpty() })
        val started = repo.startTask("t-006")
        assertEquals("doing", started.task.status)
        assertEquals("T-006", started.task.code)
        assertNull(started.task.closed_at)
        assertFalse(started.hasActiveWorkers)
        assertEquals(initial.workers, repo.load().workers)
        assertEquals(6, repo.tasks().tasks.size)
        assertEquals("doing", repo.startTask("T-003").task.status)
        assertEquals(409, (runCatching { repo.startTask("T-005") }.exceptionOrNull() as ApiFailure).status)

        val canceled = repo.cancelTask("T-007")
        assertEquals("canceled", canceled.task.status)
        assertNotNull(canceled.task.closed_at)
        assertFalse(canceled.hasActiveWorkers)
        val hit = repo.search(SearchOptions("t-007", SearchScope.Projects)).projects.single()
        assertEquals("task_code", hit.matchedField)
        assertEquals("T-007", hit.taskCode)
        val exact = repo.tasks(hit.id, "all", taskCode = hit.taskCode)
        assertEquals(listOf(canceled.task), exact.tasks)
        assertEquals(canceled.task, repo.tasks(status = "all", taskId = canceled.task.id).tasks.single())

        val created = repo.createProjectTask("p-2", "  Validate launch  ", "Optional context")
        assertEquals("T-011", created.code)
        assertEquals("Validate launch", created.title)
        assertTrue(created.planned)
        assertTrue(created.bot_id.isNullOrEmpty() && created.session_id.isNullOrEmpty())
        assertEquals("T-011", repo.patchTask(created.id, description = "Updated").task.code)
        assertFalse(repo.cancelTask(created.id).hasActiveWorkers)
        repo.delete("projects", "p-2")
        assertTrue(repo.tasks(status = "all", taskCode = created.code).tasks.isEmpty())
        assertEquals("T-012", repo.createProjectTask("p-3", "Second", status = "doing").code)
        val reopened = repo.reopenProjectTask("t-005")
        assertEquals("T-005", reopened.task.code)
        assertEquals("doing", reopened.task.status)
        assertNull(reopened.task.closed_at)
        val release = repo.cancelTask("t-001")
        assertTrue(release.hasActiveWorkers)
        assertTrue(taskCanceledNotice(release.hasActiveWorkers).str("title_en").contains("Device runs continue"))
        assertTrue(taskCanceledNotice(release.hasActiveWorkers).str("title").contains("设备仍在执行"))
        assertEquals("5000", taskCanceledNotice(release.hasActiveWorkers).str("duration_ms"))
        assertEquals("Task canceled", taskCanceledNotice(canceled.hasActiveWorkers).str("title_en"))
        val after = initial.withProjectTask(release.task)
        assertFalse(after.tasks.orEmpty().any { it.id == release.task.id })
        assertFalse(after.projects.single { it.id == release.task.project_id }.resolvedActiveTasks(after).any { it.id == release.task.id })
        assertEquals("running", repo.load().workers.single { it.id == "w-stage2-run" }.status)
    }
}
