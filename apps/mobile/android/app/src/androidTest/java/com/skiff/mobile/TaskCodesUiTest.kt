package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class TaskCodesUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun taskTabs() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun tag(id: String) = compose.onNodeWithTag(id, useUnmergedTree = true)
        fun shot(scene: String, theme: Appearance) {
            compose.waitForIdle()
            captureUxScreenshot("$scene-${theme.name}")
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh) }
        compose.startPostLoginFlow {
            compose.runOnIdle { model.enterPreview(PreviewEndpoint(false).apply { seedApprovals() }) }
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        val wide = compose.activity.resources.configuration.screenWidthDp >= 768
        val tabs = if (wide) listOf("Bots", "Tasks", "Projects", "Skills", "Nodes", "Schedules")
            else listOf("Bots", "Tasks", "Nodes", "Search", "Me")
        val prefix = if (wide) "rail-" else "nav-"
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            val positions = tabs.map {
                val b = tag(prefix + it).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
                if (wide) b.top else b.left
            }
            assertEquals(positions.sorted(), positions)
            tag(prefix + "Tasks").performClick()
            tag("structured-task-personal").assertIsDisplayed()
            shot("tasks", theme)
            tag("task-timeline").assertDoesNotExist()
            tag("structured-task-link-task-preview-release").performClick()
            tag("task-timeline").assertIsDisplayed()
            val origin = "project-activity-device_run-w-stage2-run"
            shot("timeline", theme)
            tag(origin).performScrollTo().performClick()
            fun await(id: String) = compose.waitUntil(10_000) {
                compose.onAllNodesWithTag(id, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty()
            }
            await("running-bookmark")
            tag("running-bookmark").performClick()
            await("running-worker-w-stage2-run")
            shot("running", theme)
            tag("running-worker-w-stage2-run").performClick()
            await("task-detail")
            shot("drawer", theme)
            tag(origin).performScrollTo().performClick()
            await("search-message-highlight-m-stage2-req")
            tag("task-detail").assertDoesNotExist()
            assertEquals("session-workspace-stage2", model.selection.conversation)
            shot("source", theme)
            if (!wide) compose.onNodeWithContentDescription("返回列表").performClick()
            tag(prefix + "Tasks").performClick()
            tag("tasks-filter").performClick()
            shot("filter", theme)
            tag("tasks-filter-planned").performClick()
            tag("tasks-result-task-preview-plan").assertIsDisplayed()
            shot("backlog", theme)
            tag("tasks-filter").performClick()
            tag("tasks-filter-active").performClick()
            if (wide) tag("rail-Projects").performClick() else {
                tag("nav-Me").performClick()
                tag("me-entry-Projects").performScrollTo().assertIsDisplayed()
                compose.onNodeWithText("通知中心").assertDoesNotExist()
                shot("me", theme)
                tag("me-entry-Projects").performClick()
            }
            tag("structured-task-personal").assertDoesNotExist()
            tag("project-tile-p-3").assertIsDisplayed()
            shot("projects", theme)
            tag("project-tile-p-3").performClick()
            tag("project-info-tab").assertIsDisplayed()
            shot("detail", theme)
            compose.onNodeWithContentDescription("返回").performClick()
            if (!wide) compose.onNodeWithContentDescription("返回").performClick()
        }
    }

    @Test fun chineseLight() = verify(Language.zh, Appearance.light)
    @Test fun chineseDark() = verify(Language.zh, Appearance.dark)
    @Test fun englishLight() = verify(Language.en, Appearance.light)
    @Test fun englishDark() = verify(Language.en, Appearance.dark)

    private fun verify(language: Language, theme: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val en = language == Language.en
        val suffix = "${language.name}-${theme.name}"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun tag(id: String) = compose.onNodeWithTag(id, useUnmergedTree = true)
        fun has(id: String) = compose.onAllNodesWithTag(id, useUnmergedTree = true)
            .fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
        fun await(id: String) = compose.waitUntil(10_000) { has(id) }
        fun shot(scene: String) { compose.waitForIdle(); captureUxScreenshot("task-codes-$suffix-$scene") }
        fun back() = compose.onNodeWithContentDescription(if (en) "Back" else "返回").performClick()
        fun openProject(id: String) {
            compose.runOnIdle { model.openProject(id, "project") }
            await("project-detail-$id")
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(theme)
            model.enterPreview(PreviewEndpoint(en))
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        val workers = model.workspace.workers

        openProject("p-1")
        val start = "task-start-task-preview-plan"
        tag("structured-task-link-task-preview-plan").performScrollTo().performClick()
        tag(start).assertIsDisplayed()
        compose.onNode(hasText("T-006") and hasAnyAncestor(hasTestTag("task-detail")), useUnmergedTree = true).assertIsDisplayed()
        shot("plan")
        tag(start).performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.orEmpty().any { it.code == "T-006" && it.status == "doing" } }
        assertEquals(workers, model.workspace.workers)
        tag(start).assertDoesNotExist()
        compose.onAllNodesWithContentDescription(if (en) "Back" else "返回").onLast().performClick()

        back()
        compose.runOnIdle { model.page = Page.Tasks }
        tag("tasks-filter").performClick()
        tag("tasks-filter-planned").performClick()
        tag("tasks-query").performTextInput("t-007")
        tag("tasks-query").performImeAction()
        await("tasks-result-task-preview-notes")
        tag("tasks-result-task-preview-notes").assertIsDisplayed()
        shot("filter")
        tag("tasks-result-task-preview-notes").performClick()
        await("project-detail-p-3")
        tag("task-more-task-preview-notes").performScrollTo().performClick()
        tag("task-action-cancel-task-preview-notes").performClick()
        compose.waitUntil(5_000) { has("task-cancel-dialog") && tag("task-cancel-dialog").isDisplayed() }
        shot("confirm")
        tag("task-cancel-confirm-task-preview-notes").performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.orEmpty().none { it.code == "T-007" } }

        back()
        if (has("rail-Bots")) tag("global-search-open").performClick() else tag("nav-Search").performClick()
        tag("global-search-query").performTextReplacement("t-007")
        tag("global-search-query").performImeAction()
        await("search-hit-project-p-3")
        tag("search-hit-project-p-3").performClick()
        await("structured-task-task-preview-notes")
        compose.waitUntil(10_000) { model.taskJump == null }
        tag("structured-task-task-preview-notes").assertIsDisplayed()
        assertFalse(has("task-timeline"))
        shot("history")

        openProject("p-1")
        tag("project-task-history-p-1").performScrollTo().performClick()
        await("task-more-task-preview-history")
        tag("task-more-task-preview-history").performScrollTo().performClick()
        tag("task-action-reopen-task-preview-history").performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.orEmpty().any { it.code == "T-005" && it.status == "doing" } }
        tag("new-plan-p-1").performScrollTo().performClick()
        tag("new-plan-save").assertIsNotEnabled()
        compose.onNodeWithContentDescription(if (en) "Cancel" else "取消").assertIsDisplayed()
        compose.waitUntil(8_000) { model.notificationCenter.toasts.isEmpty() }
        shot("new-plan")
        tag("new-plan-title").performTextInput(if (en) "Review new delivery" else "复核交付计划")
        tag("new-plan-save").performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.orEmpty().any { it.code == "T-011" } }
        val created = model.workspace.tasks.orEmpty().single { it.code == "T-011" }
        tag("structured-task-link-${created.id}").performScrollTo().assertIsDisplayed()
        tag("structured-task-link-${created.id}").assert(hasClickAction())
        compose.onNodeWithText("T-011", useUnmergedTree = true).assertIsDisplayed()
        shot("created")
    }
}
