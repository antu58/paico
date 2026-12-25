package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/**
 * End-to-end visual & interaction acceptance test for Android Stage 2:
 * - Workspace configuration confirmation cards (confirm, cancel, 409 active-worker conflict)
 * - Structured Tasks & nested/independent Activities + on-demand history
 * - Owner task edit, complete, and cancel (with has_active_workers notice & non-stopping device run)
 * Runs on the isolated uiTest package in both light and dark themes (phone + tablet).
 */
@RunWith(AndroidJUnit4::class)
class Stage2TasksWorkspaceUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun blockedOwnerActions() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val id = "task-preview-api"
        fun tag(key: String) = compose.onNodeWithTag(key)
        fun current() = model.workspace.tasks.firstOrNull { it.id == id }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        for (next in listOf("doing", "done", "canceled")) {
            compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(PreviewEndpoint(false)) }
            compose.waitUntil(10_000) { !model.busy && current()?.status == "blocked" }
            compose.runOnIdle { model.page = Page.Tasks }
            tag("all-tasks").performScrollToKey(id)
            tag("task-more-$id").performScrollTo().performClick()
            val summary = current()!!.summary
            when (next) {
                "doing" -> {
                    tag("task-action-edit-$id").performClick()
                    tag("task-edit-title").performTextReplacement("复查接口")
                    tag("task-edit-save").performClick()
                    compose.waitUntil(10_000) { current()?.title == "复查接口" }
                    assertEquals("blocked", current()?.status)
                    tag("task-more-$id").performScrollTo().performClick()
                    tag("task-action-edit-$id").performClick()
                    compose.onNode(hasText("受阻") and hasAnyAncestor(hasTestTag("task-edit-dialog")) and hasClickAction()).performClick()
                    compose.onNode(hasText("进行中") and hasAnyAncestor(isPopup()) and hasClickAction()).performClick()
                    tag("task-edit-save").performClick()
                    compose.waitUntil(10_000) { current()?.status == "doing" }
                    assertEquals(summary, current()?.summary)
                }
                "done" -> tag("task-action-complete-$id").performClick()
                else -> {
                    tag("task-action-cancel-$id").performClick()
                    tag("task-cancel-confirm-$id").performClick()
                }
            }
            if (next != "doing") compose.waitUntil(10_000) { current() == null }
        }
    }

    @Test fun startingDirectory() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val session = "session-workspace-stage2"
        val route = ExecutionRoute("ready", "", "demo-mac", task_id = "task", activity_id = "path")
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                preview.request(path, method, body).also { data ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        val rows = data.asJsonObject.getAsJsonArray("sessions")
                        val messages = rows.single { it.asJsonObject.str("id") == session }.asJsonObject.getAsJsonArray("messages")
                        messages.set(0, Message("assistant", "", id = "path", execution_route = route).wire())
                    }
                }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(endpoint) }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", session) }
        val field = compose.onNodeWithText("起始目录（选填）")
        val path = "/Project-Long-Name/Notes".repeat(5)
        field.performClick()
        android.os.SystemClock.sleep(600) // Wait for the system keyboard animation.
        field.performTextReplacement(path)
        compose.waitForIdle()
        captureUxScreenshot("starting-directory")
        field.assertIsDisplayed().assertTextContains(path)
        compose.onNodeWithText("确认执行").assertIsDisplayed()
    }

    @Test fun verifyStage2LightAndDarkWithScreenshots() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }

        fun ready(predicate: () -> Boolean = { true }) =
            compose.waitUntil(10_000) { !model.busy && predicate() }

        fun shot(theme: String, scene: String) {
            compose.waitForIdle()
            Thread.sleep(250)
            captureUxScreenshot("stage2-$theme-$scene")
        }

        // First run: Light theme (full screenshots + interactive verification on fresh PreviewEndpoint)
        // Second run: Dark theme (fresh PreviewEndpoint so all pending cards/tasks are visible for dark screenshots!)
        for ((theme, appearance) in listOf("light" to Appearance.light, "dark" to Appearance.dark)) {
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(appearance)
                model.enterPreview(PreviewEndpoint(false))
            }
            ready { model.signedIn && model.preview }

            // 1. Workspace configuration confirmation card in chat
            compose.runOnIdle { model.openChat("bot-1", "session-workspace-stage2") }
            ready { model.viewedConversation == "session-workspace-stage2" }
            compose.onNodeWithTag("workspace-action-wa-preview-update").assertIsDisplayed()
            compose.onNodeWithText("修改技能 · ", substring = true).assertIsDisplayed()
            compose.onNodeWithText("工作台配置确认").assertDoesNotExist()
            compose.onNodeWithText("涉及的派派：协调员、研究助手", substring = true).assertIsDisplayed()
            compose.onNodeWithTag("workspace-action-confirm-wa-preview-update").assertIsEnabled()
            compose.onNodeWithTag("workspace-action-cancel-wa-preview-update").assertIsEnabled()
            shot(theme, "01-workspace-action-card")

            // 2. Disable device agent 409 conflict keeps card active with human-readable error
            compose.runOnIdle { model.openChat("bot-1", "s-workspace-stage2-agent") }
            ready { model.viewedConversation == "s-workspace-stage2-agent" }
            compose.onNodeWithTag("workspace-action-confirm-wa-preview-disable").performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("workspace-action-error-wa-preview-disable").fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNodeWithText("设备智能体仍有任务执行", substring = true).assertIsDisplayed()
            compose.onNodeWithTag("workspace-action-confirm-wa-preview-disable").assertIsEnabled()
            shot(theme, "02-workspace-action-conflict")

            // 3. Cancel delete_skill card settles to 已取消 without deleting skill-2
            compose.runOnIdle { model.openChat("bot-1", "s-workspace-stage2-delete") }
            ready { model.viewedConversation == "s-workspace-stage2-delete" }
            compose.onNodeWithTag("workspace-action-cancel-wa-preview-delete").assertIsEnabled()
            compose.onNodeWithTag("attention-bookmark").assertDoesNotExist()
            compose.onNodeWithTag("session-runtime").assertDoesNotExist()
            shot(theme, "pending-only")
            compose.onNodeWithTag("workspace-action-cancel-wa-preview-delete").performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("workspace-action-confirm-wa-preview-delete").fetchSemanticsNodes().isEmpty()
            }
            compose.onNodeWithText("已取消").assertIsDisplayed()
            assertTrue(model.workspace.skills.any { it.id == "skill-2" })

            compose.runOnIdle { model.page = Page.Tasks }
            compose.onNodeWithTag("all-tasks").performScrollToKey("task-preview-release")
            compose.onNodeWithTag("structured-task-task-preview-release").assertIsDisplayed()
            compose.onNodeWithText("发布前界面验收").assertIsDisplayed()
            compose.onNodeWithTag("task-activity-device_run-w-stage2-run").assertDoesNotExist()
            shot(theme, "04-tasks")

            // 6. Expand Past tasks (on-demand history)
            compose.onNodeWithTag("tasks-filter").performClick()
            compose.onNodeWithTag("tasks-filter-done").performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("structured-task-task-preview-history").fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNodeWithTag("structured-task-task-preview-history").performScrollTo().assertIsDisplayed()
            compose.onNodeWithTag("task-more-task-preview-history").assertIsEnabled()
            shot(theme, "05-history")

            compose.onNodeWithTag("tasks-filter").performClick()
            compose.onNodeWithTag("tasks-filter-active").performClick()
            compose.onNodeWithTag("all-tasks").performScrollToKey("task-preview-docs")
            // 8. Task actions: Edit, Complete, Cancel (with has_active_workers confirmation dialog)
            compose.onNodeWithTag("task-more-task-preview-docs").performScrollTo().performClick()
            compose.onNodeWithTag("task-action-edit-task-preview-docs").performClick()
            compose.onNodeWithTag("task-edit-dialog").assertIsDisplayed()
            compose.onNodeWithContentDescription("取消").assertIsDisplayed()
            compose.waitUntil(8_000) { model.notificationCenter.toasts.isEmpty() }
            shot(theme, "edit-task")
            compose.onNodeWithTag("task-edit-title").performTextReplacement("整理上线核对单")
            compose.onNodeWithTag("task-edit-save").performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("task-edit-dialog").fetchSemanticsNodes().isEmpty()
            }
            compose.onNodeWithText("整理上线核对单").performScrollTo().assertIsDisplayed()

            compose.onNodeWithTag("task-more-task-preview-docs").performScrollTo().performClick()
            compose.onNodeWithTag("task-action-complete-task-preview-docs").performClick()
            compose.waitUntil(10_000) {
                model.workspace.tasks
                    .none { it.id == "task-preview-docs" }
            }

            compose.onNodeWithTag("task-more-task-preview-release").performScrollTo().performClick()
            compose.onNodeWithTag("task-action-cancel-task-preview-release").performClick()
            compose.onNodeWithTag("task-cancel-dialog").assertIsDisplayed()
            shot(theme, "08-task-cancel-dialog")
            compose.onNodeWithTag("task-cancel-confirm-task-preview-release").performClick()
            compose.waitUntil(10_000) {
                model.workspace.tasks
                    .none { it.id == "task-preview-release" }
            }
            // Device run continues uninterrupted after task cancellation
            assertEquals("running", model.workspace.workers.single { it.id == "w-stage2-run" }.status)
            compose.waitForIdle()

            // 9. Confirm update_skill workspace action card settles to 已确认
            compose.runOnIdle { model.openChat("bot-1", "session-workspace-stage2") }
            ready { model.viewedConversation == "session-workspace-stage2" }
            compose.onNodeWithTag("workspace-action-confirm-wa-preview-update").performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("workspace-action-confirm-wa-preview-update").fetchSemanticsNodes().isEmpty()
            }
            compose.onNodeWithText("已确认").assertIsDisplayed()
        }

        // Bilingual English sanity check
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.light)
            model.enterPreview(PreviewEndpoint(true))
        }
        ready { model.signedIn && model.preview }
        compose.runOnIdle { model.openChat("bot-1", "session-workspace-stage2") }
        ready { model.viewedConversation == "session-workspace-stage2" }
        compose.onNodeWithText("Update skill · ", substring = true).assertIsDisplayed()
        compose.onNodeWithText("Affected Pais: Coordinator, Researcher").assertIsDisplayed()
        compose.runOnIdle { model.page = Page.Tasks }
        compose.onNodeWithTag("all-tasks").assertIsDisplayed()
        compose.onNodeWithTag("tasks-filter").performClick()
        compose.onNodeWithTag("tasks-filter-done").assertIsDisplayed()
        compose.onNodeWithTag("tasks-filter-canceled").assertIsDisplayed()
    }
}
