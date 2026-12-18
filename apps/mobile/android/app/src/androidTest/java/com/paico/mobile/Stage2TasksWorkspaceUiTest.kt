package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/**
 * End-to-end visual & interaction acceptance test for Android Stage 2:
 * - Workspace configuration confirmation cards (confirm, cancel, 409 active-worker conflict)
 * - Project structured Tasks & nested/independent Activities + on-demand history
 * - Owner task edit, complete, and cancel (with has_active_workers notice & non-stopping device run)
 * - Project <-> Device one-line purpose notes (add, edit, clear)
 * Runs on the isolated uiTest package in both light and dark themes (phone + tablet).
 */
@RunWith(AndroidJUnit4::class)
class Stage2TasksWorkspaceUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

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
            compose.onNodeWithText("涉及的派派：项目协调员、研究助手", substring = true).assertIsDisplayed()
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

            // 4. Projects grid with overview without nested tasks
            compose.runOnIdle { model.page = Page.Projects }
            compose.waitForIdle()
            compose.onNodeWithTag("project-tile-p-3").assertIsDisplayed()
            compose.onNodeWithTag("structured-task-task-preview-api", useUnmergedTree = true).assertDoesNotExist()
            shot(theme, "03-projects-grid")

            // 5. Project detail (p-1 Skiff): structured tasks, nested activities, independent activity
            compose.runOnIdle { model.openProject("p-1", "project") }
            compose.waitForIdle()
            compose.onNodeWithTag("project-detail-p-1").assertIsDisplayed()
            compose.onNodeWithTag("structured-task-task-preview-release").assertIsDisplayed()
            compose.onNodeWithText("发布前界面验收").assertIsDisplayed()
            compose.onNodeWithTag("project-activity-device_run-w-stage2-run").assertDoesNotExist()
            shot(theme, "04-project-detail-tasks")

            // 6. Expand Past tasks (on-demand history)
            compose.onNodeWithTag("project-task-history-p-1").performScrollTo().performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("structured-task-task-preview-history").fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNodeWithTag("structured-task-task-preview-history").performScrollTo().assertIsDisplayed()
            compose.onNodeWithTag("task-more-task-preview-history").assertIsEnabled()
            shot(theme, "05-project-history")

            compose.onNodeWithTag("project-info-tab").performClick()
            // 7. Scroll to Devices section & verify purpose note + dialog
            compose.onNodeWithTag("project-device-relation-demo-mac").performScrollTo().assertIsDisplayed()
            compose.onNodeWithText("界面开发与发布前视觉验收").assertIsDisplayed()
            shot(theme, "06-project-devices")

            compose.onNodeWithTag("project-add-device-purpose").performScrollTo().performClick()
            compose.onNodeWithTag("project-device-purpose-dialog").assertIsDisplayed()
            compose.onNodeWithContentDescription("取消").assertIsDisplayed()
            compose.waitUntil(8_000) { model.notificationCenter.toasts.isEmpty() }
            shot(theme, "07-device-purpose-dialog")
            compose.onNodeWithTag("device-purpose-input").performTextInput("移动端构建验证")
            compose.onNodeWithTag("device-purpose-save").performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("project-device-purpose-dialog").fetchSemanticsNodes().isEmpty()
            }
            compose.onNodeWithText("移动端构建验证").performScrollTo().assertIsDisplayed()

            // Edit and clear purpose note with ""
            val addedNodeId = model.workspace.projects.single { it.id == "p-1" }.node_relations
                .first { it.relation_description == "移动端构建验证" }.node_id
            compose.onNodeWithTag("project-edit-device-purpose-$addedNodeId").performScrollTo().performClick()
            compose.onNodeWithTag("device-purpose-input").performTextClearance()
            compose.onNodeWithTag("device-purpose-save").performClick()
            compose.waitUntil(10_000) {
                model.workspace.projects.single { it.id == "p-1" }.node_relations
                    .firstOrNull { it.node_id == addedNodeId }?.relation_description == ""
            }

            compose.onNodeWithTag("project-tasks-tab").performClick()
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
                model.workspace.projects.single { it.id == "p-1" }.resolvedActiveTasks(model.workspace)
                    .none { it.id == "task-preview-docs" }
            }

            compose.onNodeWithTag("task-more-task-preview-release").performScrollTo().performClick()
            compose.onNodeWithTag("task-action-cancel-task-preview-release").performClick()
            compose.onNodeWithTag("task-cancel-dialog").assertIsDisplayed()
            shot(theme, "08-task-cancel-dialog")
            compose.onNodeWithTag("task-cancel-confirm-task-preview-release").performClick()
            compose.waitUntil(10_000) {
                model.workspace.projects.single { it.id == "p-1" }.resolvedActiveTasks(model.workspace)
                    .none { it.id == "task-preview-release" }
            }
            // Device run continues uninterrupted after task cancellation
            assertEquals("running", model.workspace.workers.single { it.id == "w-stage2-run" }.status)
            compose.onNodeWithContentDescription("返回").performClick()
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
        compose.onNodeWithText("Affected Pais: Project lead, Researcher").assertIsDisplayed()
        compose.runOnIdle { model.openProject("p-1", "project") }
        compose.waitForIdle()
        compose.onNodeWithText("Tasks").assertIsDisplayed()
        compose.onNodeWithText("Past tasks").performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("project-info-tab").performClick()
        compose.onNodeWithText("Devices").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Add purpose").assertIsDisplayed()
    }
}
