package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class NotificationCenterTest {
    private fun notice(id: String = "n", status: String = "pending", attempts: Int = 1) = json(
        "id" to id, "status" to status, "title" to "删除失败", "title_en" to "Deletion failed",
        "message" to "仍有任务", "message_en" to "Tasks running",
        "retry_action" to "bot.delete", "resource_type" to "bot", "resource_id" to "bot-1",
        "attempts" to attempts, "updated_at" to "2026-12-07T00:00:00Z")
    private fun event(type: String, payload: com.google.gson.JsonObject, id: String = "1") =
        WorkspaceEvent(id, type, payload.str("id"), payload)

    @Test fun repeatCopyReplacesOnlyCopyFeedbackAndIgnoresStaleDismissals() {
        val saved = ToastNotice("local:1", "已保存", "Saved", "", "")
        val old = ToastNotice("local:2", "已复制", "Copied", "", "", isCopy = true)
        val failed = old.copy(id = "local:3", title = "复制失败", titleEn = "Failed", isError = true)
        val latest = old.copy(id = "local:4")
        val repeated = saved.copy(id = "local:5")
        val state = NotificationCenterState().showToast(saved).showToast(old)
        assertEquals(listOf(failed, saved), state.showToast(failed).toasts)
        assertEquals(listOf(latest, repeated), state.showToast(failed).showToast(latest).showToast(repeated)
            .consumeToast(old.id).consumeToast(failed.id).consumeToast(saved.id).toasts)
    }

    @Test fun pendingSnapshotEventsAndToastQueue() {
        val initial = NotificationCenterState().snapshot(listOf(UserNotification.from(notice())))
        assertTrue(initial.hasPending)
        assertEquals("Deletion failed", initial.pending.single().title(true))
        val created = initial.event(event("notification.created", notice("other")))
        assertEquals(2, created.pending.size)
        val updated = created.event(event("notification.updated", notice(attempts = 2)))
        assertEquals(2, updated.pending.single { it.id == "n" }.attempts)
        val dismissed = updated.event(event("notification.updated", notice("other", "dismissed")))
        assertEquals(1, dismissed.pending.size)
        val toast = dismissed.event(event("toast", json("title" to "成功", "resolved_notification_id" to "n"), "2"))
            .event(event("toast", json("title_en" to "Success"), "3"))
        assertFalse(toast.hasPending)
        assertFalse(toast.event(event("notification.created", notice())).hasPending)
        assertEquals(listOf("2", "3"), toast.toasts.map { it.id })
        assertEquals("Success", toast.consumeToast("2").toasts.single().title(true))
        assertFalse(toast.snapshot(emptyList()).hasPending)
        assertEquals(2, toast.snapshot(emptyList()).toasts.size)
    }

    @Test fun acceptedAsyncDeleteDoesNotMeanSuccessAndRetryDismissUseNotificationContract() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "test@example.test")
        val initial = repo.load()
        val active = initial.bots.single { it.id == "bot-1" }
        assertEquals(409, (runCatching { repo.deleteConversation("s-3") }.exceptionOrNull() as ApiFailure).status)
        repo.deleteBotAsync(active)
        val failed = repo.load()
        assertTrue(failed.bots.any { it.id == active.id })
        val row = failed.notifications.single()
        assertEquals("ACTIVE_WORKERS_EXIST", row.errorCode)
        repo.retryNotification(row.id)
        assertEquals(2, repo.load().notifications.single().attempts)
        assertEquals("dismissed", repo.dismissNotification(row.id).status)
        assertTrue(repo.load().notifications.isEmpty())
        val idle = initial.bots.single { it.id == "bot-2" }
        repo.deleteBotAsync(idle)
        assertTrue(repo.load().bots.none { it.id == idle.id })
    }

    @Test fun transferFailuresWithoutRetryActionRemainPendingButCannotBeRetried() {
        val row = notice().apply { addProperty("kind", "transfer.failed"); remove("retry_action") }
        val state = NotificationCenterState().event(event("notification.created", row))
        assertTrue(state.hasPending)
        assertFalse(state.pending.single().canRetry)
        assertFalse(UserNotification.from(row.apply { addProperty("retry_action", "") }).canRetry)
        assertTrue(UserNotification.from(notice()).canRetry)
    }

    @Test fun tabletMenuRoutesAndPrivacyBackStaySeparateFromPhoneNavigation() {
        assertEquals(listOf(TabletUserAction.Account, TabletUserAction.Settings, TabletUserAction.SignOut), tabletUserActions)
        assertEquals(TabletSettingsPage.General, TabletSettingsPage.Privacy.back())
        assertNull(TabletSettingsPage.General.back())
        assertTrue(showBottomNavigation(false, Page.Me, false))
        assertFalse(showBottomNavigation(true, Page.Me, false))
    }

    @Test fun primaryRoutesAndDetailNavigation() {
        assertEquals(listOf(Page.Bots, Page.Nodes, Page.Notifications, Page.Me), primaryPages)
        primaryPages.forEach {
            assertTrue(showBottomNavigation(false, it, false))
            assertFalse(showBottomNavigation(false, it, true))
            assertFalse(showBottomNavigation(true, it, false))
        }
        listOf(Page.Tasks, Page.Skills, Page.Mcp, Page.Privacy, Page.Search, Page.Schedules).forEach {
            assertFalse(showBottomNavigation(false, it, false))
        }
    }
}
