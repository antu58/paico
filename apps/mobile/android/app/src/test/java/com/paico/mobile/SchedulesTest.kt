package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import org.junit.Assert.*
import org.junit.Test

class SchedulesTest {
    @Test fun systemZoneForNewTasksDoesNotRescheduleExistingOnes() {
        val zone = requireNotNull(systemZone())
        val snapshot = json("profile" to json("user_id" to "fixture", "preferred_timezone" to zone),
            "schedules" to listOf(json("id" to "current"), json("id" to "old", "timezone" to "America/Los_Angeles")))
        val loaded = mergeWorkspace(Workspace(), snapshot)
        assertEquals(listOf(zone, "America/Los_Angeles"), loaded.schedules.map { it.timezone })
        val changed = mergeWorkspace(loaded, json("profile" to json("user_id" to "fixture", "preferred_timezone" to "Europe/Paris")))
        assertEquals(loaded.schedules, changed.schedules)
    }

    @Test fun localizedFailureSummary() {
        val raw = "模型服务暂时不可用 / Model service unavailable"
        assertEquals("模型服务暂时不可用，请稍后重试。", scheduleFailure(raw, false))
        assertEquals("Model service unavailable. Try again later.", scheduleFailure(raw, true))
        assertFalse(scheduleFailure("No access / 无权限", true).contains("无权限"))
        assertFalse(scheduleFailure("ERR_UNKNOWN", false).contains("ERR"))
    }

    @Test fun frequenciesAndDatesInBothLanguages() {
        val task = ScheduledTask("task", interval_seconds = 43200, timezone = "Asia/Shanghai")
        assertEquals("每 12 小时", task.frequencyText(false))
        assertEquals("Every 12 hours", task.frequencyText(true))
        assertEquals("Every 1 day 12 hours", task.copy(interval_seconds = 129600).frequencyText(true))
        val daily = task.copy(schedule_kind = "cron", cron_expr = "0 9 * * *")
        assertEquals("每天 09:00", daily.frequencyText(false))
        assertEquals("Every day at 09:00", daily.frequencyText(true))
        val weekly = daily.copy(cron_expr = "30 8 * * 1-5")
        assertEquals("每周一、周二、周三、周四、周五 08:30", weekly.frequencyText(false))
        assertEquals("Every Mon, Tue, Wed, Thu, Fri at 08:30", weekly.frequencyText(true))
        assertEquals("Every day at 00:00, 12:00", daily.copy(cron_expr = "0 */12 * * *").frequencyText(true))
        assertEquals("每月 15日 09:00", daily.copy(cron_expr = "0 9 15 * *").frequencyText(false))
        val once = task.copy(schedule_kind = "once", run_at = "2026-12-08T01:00:00Z")
        assertEquals("单次 · 2026年12月8日 09:00", once.frequencyText(false))
        assertEquals("Once · Dec 8, 2026, 09:00", once.frequencyText(true))
        assertEquals("单次 · 12月8日 09:00", once.frequencyText(false, compact = true))
        assertEquals("Once · Dec 8 09:00", once.frequencyText(true, compact = true))
        assertEquals("Dec 8, 2026, 01:00", scheduleTime(once.run_at, "UTC", true))
        assertNull(scheduleTime(null, "UTC", true))
        assertNull(scheduleTime("invalid", "UTC", true))
    }

    @Test fun navigationStatusLimitsAndEmptyState() {
        assertEquals(listOf(Page.Bots, Page.Nodes, Page.Notifications, Page.Me), primaryPages)
        assertEquals(listOf(Page.Bots, Page.Nodes, Page.Tasks, Page.Skills, Page.Mcp, Page.Me), railPages)
        assertFalse(showBottomNavigation(false, Page.Schedules, false))
        assertFalse(showBottomNavigation(true, Page.Schedules, false))
        val active = ScheduledTask("active", enabled = true, status = "active")
        val paused = active.copy(id = "paused", enabled = false, status = "paused", last_error = "offline")
        val complete = paused.copy(id = "complete", schedule_kind = "once", status = "completed")
        val running = active.copy(id = "running", running_at = "2026-12-07T00:00:00Z")
        assertEquals(ScheduleStatus.Active, active.displayStatus)
        assertEquals(ScheduleStatus.Paused, paused.displayStatus)
        assertEquals(ScheduleStatus.Completed, complete.displayStatus)
        assertEquals(ScheduleStatus.Running, running.displayStatus)
        assertFalse(complete.canToggle)
        assertTrue(complete.canRun)
        assertFalse(running.canRun)
        assertEquals(2, ScheduleSnapshot(listOf(active, paused, complete, running), ScheduleLimits()).activeCount)
        val empty = ScheduleSnapshot.from(JsonObject(), "schedule_limits")
        assertTrue(empty.schedules.isEmpty())
        assertEquals(0, empty.activeCount)
        assertEquals(ScheduleLimits(20, 12), empty.limits)
        assertEquals("暂无定时任务，可在对话中让派派为你创建", scheduleEmptyText(false))
        assertEquals("No scheduled tasks yet. Ask a Pai in chat to create one.", scheduleEmptyText(true))
    }

    @Test fun previewContractToggleRunAndConfirmedDelete() = runBlocking {
        val preview = PreviewEndpoint(true)
        val calls = mutableListOf<Triple<String, String, JsonObject?>>()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                calls += Triple(path, method, body)
                return preview.request(path, method, body)
            }
        }
        val repo = Repository(fixture, "preview")
        val initial = repo.load()
        assertEquals(initial.scheduleSnapshot, repo.schedules())
        assertEquals(3, initial.schedules.size)
        assertEquals(1, initial.scheduleSnapshot.activeCount)
        val task = initial.schedules.single { it.id == "schedule-1" }
        assertNotEquals(task.creator_bot_id, task.executor_bot_id)
        val session = initial.sessions.single { it.id == task.session_id }
        assertEquals(task.executor_bot_id, session.botId)
        assertEquals("schedule-1", task.id)
        val paused = repo.toggleSchedule(task.id, false)
        assertEquals("paused", paused.status)
        assertNull(paused.next_run_at)
        assertEquals(Triple("/api/v1/schedules/schedule-1", "PATCH", json("enabled" to false)), calls.last())
        val enabled = repo.toggleSchedule(task.id, true)
        assertTrue(enabled.active)
        assertNotNull(enabled.next_run_at)
        repo.runSchedule(task.id)
        assertEquals("/api/v1/schedules/schedule-1/run" to "POST", calls.last().let { it.first to it.second })
        val refreshed = repo.load()
        val ran = refreshed.schedules.single { it.id == task.id }
        assertNotEquals(task.last_run_at, ran.last_run_at)
        assertEquals("succeeded", ran.last_run_status)
        assertEquals(task.session_id, ran.session_id)
        assertEquals(session.messages.size + 2, refreshed.sessions.single { it.id == ran.session_id }.messages.size)
        confirmedScheduleDeletion(task.id, false, refreshed.schedules)?.let { repo.deleteSchedule(it) }
        assertEquals(3, repo.schedules().schedules.size)
        assertNull(confirmedScheduleDeletion("missing", true, refreshed.schedules))
        confirmedScheduleDeletion(task.id, true, refreshed.schedules)?.let { repo.deleteSchedule(it) }
        assertEquals("/api/v1/schedules/schedule-1" to "DELETE", calls.last().let { it.first to it.second })
        assertFalse(repo.load().schedules.any { it.id == task.id })
        assertTrue(repo.load().sessions.any { it.id == session.id })
        refreshed.schedules.filter { it.id != task.id }.forEach { repo.deleteSchedule(it.id) }
        assertTrue(repo.load().schedules.isEmpty())
    }

    @Test fun scheduleUpdatedSseInvalidatesAuthoritativeSnapshotWithoutPolling() = runBlocking {
        val preview = PreviewEndpoint(false)
        val repo = Repository(preview, "preview")
        val initial = repo.load()
        assertTrue(initial.schedules.single { it.id == "schedule-1" }.active)
        val invalidations = SnapshotInvalidations()
        val snapshots = Channel<Workspace>(Channel.UNLIMITED)
        val worker = launch {
            invalidations.run(60_000, onError = { throw it }) { snapshots.send(repo.load()) }
        }
        try {
            repo.toggleSchedule("schedule-1", false) // A change on another client.
            assertNull(withTimeoutOrNull(250) { snapshots.receive() })
            val cursor = EventCursor("preview")
            val parser = SseFrames()
            val eventBody = json("event_id" to "42", "user_id" to "preview", "type" to "schedule.updated",
                "resource_id" to "schedule-1", "payload" to json("operation" to "update"))
            parser.line("id: 42")
            parser.line("event: schedule.updated")
            parser.line("data: $eventBody")
            val frame = requireNotNull(parser.line(""))
            val event = requireNotNull(cursor.accept(frame))
            assertTrue(event.invalidatesWorkspace())
            if (event.invalidatesWorkspace()) invalidations.request()
            val next = withTimeout(5_000) { snapshots.receive() }
            assertEquals("paused", next.schedules.single { it.id == "schedule-1" }.status)
            assertNull(cursor.accept(frame))
            assertNull(withTimeoutOrNull(250) { snapshots.receive() })
            assertTrue((null as WorkspaceEvent?).invalidatesWorkspace())
            assertFalse(WorkspaceEvent("43", "transfer.updated", "t", json()).invalidatesWorkspace())
        } finally {
            worker.cancelAndJoin()
        }
    }
}
