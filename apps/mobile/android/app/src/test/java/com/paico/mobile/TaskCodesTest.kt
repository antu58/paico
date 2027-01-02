package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class TaskCodesTest {
    @Test fun messageTaskNavigation() {
        val navigation = TaskNavigation()
        val task = Task("one", title = "整理访谈", code = "T-031")
        navigation.openMessage(task)
        val sheet = requireNotNull(navigation.target)
        assertTrue(sheet.fromMessage)
        navigation.openMessage(task)
        assertSame(sheet, navigation.target)
        navigation.dismiss(sheet)
        assertNull(navigation.target)

        navigation.show(task)
        val ordinary = requireNotNull(navigation.target)
        assertFalse(ordinary.fromMessage)
        navigation.openMessage(task.copy(id = "late"))
        navigation.dismiss(sheet)
        assertSame(ordinary, navigation.target)
        navigation.show(task, activityId = "activity")
        assertEquals("activity", navigation.target?.activityId)
        assertFalse(requireNotNull(navigation.target).fromMessage)
        navigation.show(null)
        navigation.openMessage(task)
        navigation.dismiss(sheet)
        assertTrue(requireNotNull(navigation.target).fromMessage)
    }

    @Test fun messageTaskLabelsResolveTheSameHistoryItem() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val source = "[T-005](task:T-005) · [T-005 访谈](task:t-005) · [网页](https://example.org)"
        val block = messageBlocks(source).single()
        val codes = generateSequence(block.firstChild) { it.next }.filterIsInstance<org.commonmark.node.Link>()
            .mapNotNull { markdownTaskCode(it.destination) }.toList()
        assertEquals(listOf("T-005", "T-005"), codes)
        assertTrue(repo.tasks("active").tasks.none { it.code in codes })
        val history = repo.tasks("all", taskCode = codes.first()).tasks.single()
        assertEquals("task-preview-history", history.id)
        assertTrue(repo.tasks("all", taskCode = "T-999").tasks.isEmpty())
    }

    @Test fun markdownLink() {
        assertEquals("T-0021", markdownTaskCode("TaSk:t-0021"))
        assertNull(safeMarkdownUrl("task:T-021"))
        for (url in listOf("task:T-2#x", "task://host/T-021", "task:T-2?q", "task:T-１", "tasK:T-021", "javascript:alert"))
            assertNull(markdownTaskCode(url))
    }

    @Test fun handoffActivity() {
        val first = TaskActivity("a", "device_run", "done", action_title = "same")
        val second = first.copy(id = "b", activity_type = "receipt")
        val task = Task("t", title = "same", activities = listOf(first, second))
        val notice = json("id" to "a", "activity_id" to "b", "kind" to "receipt").decode<HandoffCard>()
        assertEquals(second, task.handoffActivity(notice.activity_id.orEmpty()))
        assertEquals(first, task.handoffActivity("a"))
        assertNull(task.handoffActivity(""))
        assertNull(task.handoffActivity("missing"))
        for (wrong in listOf(first.copy(activity_id = "b"), first.copy(task_id = "other"), first.copy(activity_type = "needs_you"))) {
            assertNull(task.copy(activities = listOf(wrong)).handoffActivity("a"))
        }
        assertNull(task.copy(activities = listOf(first, first)).handoffActivity("a"))
    }

    @Test fun actionableHandoffs() {
        val question = TaskActivity("decision", "needs_you", "needs-you", bot_id = "b", session_id = "s", message_id = "card")
        val device = TaskActivity("run", "device_run", "waiting_user")
        val task = Task("t", title = "Review", status = "doing", activities = listOf(question, device))
        assertTrue(TaskFilter.NeedsYou.includes(task))
        assertFalse(TaskFilter.Doing.includes(task))
        assertTrue(TaskFilter.Doing.includes(task.copy(status = "blocked", activities = emptyList())))
        assertTrue(TaskFilter.Doing.includes(task.copy(status = "needs-you", activities = listOf(question.copy(task_epoch = 2)))))
        assertFalse(TaskFilter.NeedsYou.includes(task.copy(activities = listOf(question.copy(expires_at = "2020-01-01T00:00:00Z")))))
        val row = TaskActivity.from(json("id" to "a", "activity_type" to "device_run", "status" to "failed",
            "channel_status" to "returned", "summary" to "FAIL / NO-GO", "created_at" to "2026-12-29T09:12:00Z", "created_seq" to 4))
        assertEquals("returned", row.channel_status)
        assertEquals(4L, row.created_seq)
        assertEquals("2026-12-29T09:12:00Z", row.created_at)
        assertNull(device.channel_status)
        assertTrue(TaskFilter.Doing.includes(task.copy(activities = listOf(device, question.copy(status = "expired")))))
    }

    @Test fun terminalNote() {
        val task = Task("t", title = "Review", summary = "Checked", status = "blocked", completion_note = " Ready ", cancel_reason = "Changed")
        assertNull(task.terminalNote)
        assertEquals("Ready", task.copy(status = "done").terminalNote)
        assertNull(task.copy(status = "done", completion_note = " ").terminalNote)
        assertEquals("Changed", task.copy(status = "canceled").terminalNote)
        assertNull(task.copy(status = "canceled", cancel_reason = " Checked ").terminalNote)
    }

    @Test fun blockedOwnerActions() = runBlocking {
        for (status in listOf("doing", "done", "canceled")) {
            val repo = Repository(PreviewEndpoint(true), "preview")
            val blocked = repo.tasks(status = "blocked").tasks.single()
            val edited = repo.patchTask(blocked.id, title = "Changed", version = blocked.version).task
            assertEquals("blocked", edited.status)
            assertEquals("Changed", edited.title)
            val stale = runCatching { repo.completeTask(blocked.id, blocked.version) }.exceptionOrNull()
            assertEquals(409, (stale as ApiFailure).status)
            when (status) {
                "doing" -> repo.patchTask(edited.id, status = status, version = edited.version)
                "done" -> repo.completeTask(edited.id, edited.version)
                else -> repo.cancelTask(edited.id, edited.version)
            }
            val current = repo.tasks("all", taskId = blocked.id).tasks.single()
            assertEquals(status, current.status)
            assertEquals(blocked.summary, current.summary)
        }
    }

    @Test fun taskCommandsPreserveObservedVersionAndCreationIntent() = runBlocking {
        val writes = mutableListOf<com.google.gson.JsonObject>()
        val endpoint = object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                writes.add(requireNotNull(body))
                return json("id" to "task", "title" to "Review", "version" to 7)
            }
        }
        val repo = Repository(endpoint, "preview")
        val task = repo.createTask("Review", requestId = "draft-one")
        assertEquals("draft-one", writes.first().str("client_request_id"))
        repo.patchTask(task.id, title = "Revised", version = task.version)
        repo.startTask(task.id, task.version)
        repo.completeTask(task.id, task.version)
        repo.reopenTask(task.id, version = task.version)
        repo.cancelTask(task.id, task.version)
        assertEquals(6, writes.size)
        writes.drop(1).forEach { assertEquals(7L, it["expected_version"].asLong) }
    }

    @Test fun activityMessageAnchorsAreOptional() {
        val record = json("id" to "w", "activity_type" to "device_run", "session_id" to "s")
        assertNull(TaskActivity.from(record).message_id)
        record.addProperty("message_id", "m")
        assertEquals("m", TaskActivity.from(record).message_id)
    }

    @Test fun decodesSevenStatesAndKeepsOldRows() {
        val rows = listOf("planned", "todo", "doing", "needs-you", "blocked", "done", "canceled").map { state ->
            Task.from(json("id" to "stable", "status" to state,
                "code" to "T-001", "title" to "Deploy preview"))
        }
        assertEquals(listOf("needs-you", "doing", "todo", "planned"), TaskFilter.activeGroups.map { it.wire })
        assertEquals(listOf(0, 3, 1, 1), TaskFilter.activeGroups.map { rows.count(it::includes) })
        assertEquals(5, rows.count { it.active })
        assertEquals(3, rows.count { it.inProgress })
        assertEquals(1, rows.count { it.planned })
        assertTrue(rows.first().matches(" t-001 "))
        assertTrue(rows.first().matches("PREVIEW"))
        assertFalse(rows.first().matches("t-1"))
        val old = Task.from(json("id" to "legacy", "title" to "Old", "status" to "future"))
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

    @Test fun taskOwnerAndCollaborationSurviveEdits() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val original = repo.tasks(taskCode = "T-001").tasks.single()
        assertEquals("bot-2", original.activities.single { it.activity_type == "collaboration" }.target_bot_id)
        val task = repo.patchTask(original.id, title = "Review UI", version = original.version).task
        assertEquals(original.code, task.code)
        assertEquals(original.bot_id, task.bot_id)
        assertEquals(original.activities, task.activities)
        assertEquals(task, repo.load().tasks.single { it.id == task.id })
        assertEquals(task.id, repo.search(SearchOptions(task.code, SearchScope.Tasks, task.bot_id)).tasks.single().id)
    }

    @Test fun personalTodoKeepsRequestKeyAndVersion() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val task = repo.createTask("Review", status = "todo", requestId = "intent")
        assertNull(task.bot_id)
        assertEquals("todo", task.status)
        assertEquals(task, repo.createTask("Review", status = "todo", requestId = "intent"))
        val duplicate = runCatching { repo.createTask("Other", status = "todo", requestId = "intent") }.exceptionOrNull()
        assertEquals(409, (duplicate as ApiFailure).status)
        val changed = repo.patchTask(task.id, title = "Updated", version = task.version).task
        val stale = runCatching { repo.completeTask(task.id, task.version) }.exceptionOrNull()
        assertEquals(409, (stale as ApiFailure).status)
        assertEquals(changed, repo.tasks(taskId = task.id).tasks.single())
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
        val hit = repo.search(SearchOptions("t-007", SearchScope.Tasks)).tasks.single()
        assertEquals("code", hit.matchedField)
        assertEquals("T-007", hit.code)
        val exact = repo.tasks("all", taskCode = hit.code, taskId = hit.id)
        assertEquals(listOf(canceled.task), exact.tasks)
        assertEquals(canceled.task, repo.tasks(status = "all", taskId = canceled.task.id).tasks.single())

        val created = repo.createTask("  Validate launch  ", "Optional context")
        assertEquals("T-011", created.code)
        assertEquals("Validate launch", created.title)
        assertTrue(created.planned)
        assertTrue(created.bot_id.isNullOrEmpty() && created.session_id.isNullOrEmpty())
        assertEquals("T-011", repo.patchTask(created.id, description = "Updated").task.code)
        assertFalse(repo.cancelTask(created.id).hasActiveWorkers)
        assertEquals(created.id, repo.tasks(status = "all", taskCode = created.code).tasks.single().id)
        assertEquals("T-012", repo.createTask("Second", status = "doing").code)
        val reopened = repo.reopenTask("t-005")
        assertEquals("T-005", reopened.task.code)
        assertEquals("doing", reopened.task.status)
        assertNull(reopened.task.closed_at)
        val release = repo.cancelTask("t-001")
        assertTrue(release.hasActiveWorkers)
        assertTrue(taskCanceledNotice(release.hasActiveWorkers).str("title_en").contains("Device runs continue"))
        assertTrue(taskCanceledNotice(release.hasActiveWorkers).str("title").contains("设备仍在执行"))
        assertEquals("5000", taskCanceledNotice(release.hasActiveWorkers).str("duration_ms"))
        assertEquals("Task canceled", taskCanceledNotice(canceled.hasActiveWorkers).str("title_en"))
        val after = initial.withTask(release.task)
        assertFalse(after.tasks.orEmpty().any { it.id == release.task.id })
        assertEquals("running", repo.load().workers.single { it.id == "w-stage2-run" }.status)
    }
}
