package com.paico.mobile

import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Surface
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class TaskCodesUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun taskTabs() = taskActivity(Language.zh)
    @Test fun englishTaskActivity() = taskActivity(Language.en)

    private fun taskActivity(language: Language) {
        val english = language == Language.en
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun tag(id: String) = compose.onNodeWithTag(id, useUnmergedTree = true)
        fun shot(scene: String, theme: Appearance) {
            compose.waitForIdle()
            captureUxScreenshot("${if (english) "en-" else ""}$scene-${theme.name}")
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language) }
        compose.startPostLoginFlow {
            compose.runOnIdle { model.enterPreview(PreviewEndpoint(english).apply { seedApprovals() }) }
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        val wide = compose.onAllNodesWithTag("rail-Bots").fetchSemanticsNodes().isNotEmpty()
        val tabs = if (wide) listOf("Bots", "Nodes", "Tasks", "Skills", "Mcp")
            else listOf("Bots", "Nodes", "Notifications", "Me")
        fun openTasks() {
            if (!wide) tag("nav-Me").performClick()
            tag(if (wide) "rail-Tasks" else "me-entry-Tasks").performScrollTo().performClick()
            if (tag("task-detail").isDisplayed()) {
                if (wide) tag("task-detail-close").performClick() else androidx.test.espresso.Espresso.pressBack()
            }
        }
        val prefix = if (wide) "rail-" else "nav-"
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            val positions = tabs.map {
                val b = tag(prefix + it).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
                if (wide) b.top else b.left
            }
            assertEquals(positions.sorted(), positions)
            openTasks()
            tag("structured-task-personal").assertIsDisplayed()
            if (wide) tag("river-Lookout").assertIsDisplayed()
            shot("tasks", theme)
            tag("task-timeline").assertDoesNotExist()
            tag("structured-task-link-task-preview-release").performClick()
            tag("task-timeline").assertIsDisplayed()
            if (wide) {
                val left = tag("all-tasks").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
                val right = tag("resource-detail-pane").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
                check(left.right <= right.left)
            }
            val origin = "task-activity-device_run-w-stage2-run"
            tag(origin).assertHasClickAction().assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(240.dp)
            compose.onNodeWithText(if (english) "View chat ›" else "查看对话 ›").assertDoesNotExist()
            shot("timeline", theme)
            tag(origin).performScrollTo().performClick()
            fun await(id: String) = compose.waitUntil(10_000) {
                compose.onAllNodesWithTag(id, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty()
            }
            await("runtime-device")
            tag("attention-bookmark").assertDoesNotExist()
            shot("chat", theme)
            tag("runtime-device").performClick()
            await("device-demo-mac")
            shot("running", theme)
            androidx.test.espresso.Espresso.pressBack()
            if (!tag("activity-task-w-stage2-run").isDisplayed())
                tag("activity-toggle-w-stage2-run").performScrollTo().performClick()
            tag("activity-task-w-stage2-run").performScrollTo().performClick()
            await("task-detail")
            shot("drawer", theme)
            tag(origin).performScrollTo().performClick()
            await("search-message-highlight-m-stage2-req")
            tag("task-detail").assertDoesNotExist()
            assertEquals("session-workspace-stage2", model.selection.conversation)
            shot("source", theme)
            if (!wide) compose.onNodeWithContentDescription(if (english) "Back to list" else "返回列表").performClick()
            if (english) continue
            openTasks()
            tag("tasks-filter").performClick()
            shot("filter", theme)
            tag("tasks-filter-planned").performClick()
            tag("structured-task-link-task-preview-plan").assertIsDisplayed()
            shot("backlog", theme)
            tag("tasks-filter").performClick()
            tag("tasks-filter-active").performClick()
            if (!wide) {
                androidx.test.espresso.Espresso.pressBack()
                tag("nav-Me").assertIsSelected()
                tag("me-entry-Skills").performScrollTo().assertIsDisplayed()
                tag("me-entry-Mcp").performScrollTo().assertIsDisplayed()
                compose.onNodeWithText("通知中心").assertDoesNotExist()
                shot("me", theme)
            }
        }
    }

    @Test fun timelineStatesAndWrapping() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        for (language in listOf(Language.zh, Language.en)) {
            compose.runOnIdle { model.changeLanguage(language) }
            val time = "2026-12-06T08:30:00Z"
            val done = TaskActivity("checked", "device_run", "failed", "FAIL / NO-GO",
                bot_id = "bot", session_id = "chat", node_name = "Studio", updated_at = time, channel_status = "returned")
            val failed = done.copy(id = "offline", channel_status = "disconnected", session_id = null,
                action_title = model.t("检查导航和多语言布局", "Check navigation and multilingual layouts"),
                summary = model.t("无法连接设备，请检查网络。", "The device could not connect. Please check the network. ") + "longtext".repeat(7))
            val decision = TaskActivity("question", "needs_you", "waiting_user",
                model.t("是否继续执行？", "Continue the review?"), updated_at = time)
            val task = Task("review", title = model.t("界面验收", "UI review"),
                bot_name = model.t("开发派派", "Developer"), status = "doing", created_at = time,
                activities = listOf(done, failed, decision))
            for (dark in listOf(false, true)) {
                compose.runOnIdle {
                    compose.activity.setContent {
                        LinearTheme(dark) {
                            Surface(Modifier.fillMaxSize(), color = linear.canvas) {
                                Column(Modifier.windowInsetsPadding(WindowInsets.safeDrawing)
                                    .verticalScroll(rememberScrollState()).padding(16.dp)) {
                                    TaskCard(model, task, linear.canvas, { _, _ -> })
                                }
                            }
                        }
                    }
                }
                compose.onNodeWithText(failed.summary).assertDoesNotExist()
                compose.onNodeWithText("FAIL / NO-GO").assertDoesNotExist()
                compose.onNodeWithText(model.t("连接中断", "Connection lost"), substring = true).assertIsDisplayed().assertHasNoClickAction()
                compose.onNodeWithText(decision.summary).assertDoesNotExist()
                compose.onNodeWithTag("task-activity-device_run-checked").assertHasClickAction()
                captureUxScreenshot("matrix-${language.name}-${if (dark) "dark" else "light"}")
            }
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
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(theme)
            model.enterPreview(PreviewEndpoint(en))
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        val workers = model.workspace.workers

        compose.runOnIdle { model.page = Page.Tasks }
        val start = "task-start-task-preview-plan"
        tag("all-tasks").performScrollToKey("task-preview-plan")
        tag("structured-task-link-task-preview-plan").performScrollTo().performClick()
        tag(start).assertIsDisplayed()
        if (has("resource-list")) compose.onNode(hasText("T-006") and hasAnyAncestor(hasTestTag("task-detail")), useUnmergedTree = true).assertIsDisplayed()
        else compose.onNodeWithText("T-006").assertIsDisplayed()
        shot("plan")
        tag(start).performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.any { it.code == "T-006" && it.status == "doing" } }
        assertEquals(workers, model.workspace.workers)
        tag(start).assertDoesNotExist()
        compose.onAllNodesWithContentDescription(if (en) "Back" else "返回").onLast().performClick()

        compose.runOnIdle { model.page = Page.Tasks }
        tag("tasks-filter").performClick()
        tag("tasks-filter-planned").performClick()
        tag("tasks-query").performTextInput("t-007")
        tag("tasks-query").performImeAction()
        await("structured-task-link-task-preview-notes")
        tag("structured-task-link-task-preview-notes").assertIsDisplayed()
        shot("filter")
        tag("structured-task-link-task-preview-notes").performClick()
        await("task-detail")
        compose.onNode(hasTestTag("task-more-task-preview-notes") and hasAnyAncestor(hasTestTag("task-detail"))).performClick()
        tag("task-action-cancel-task-preview-notes").performClick()
        compose.waitUntil(5_000) { has("task-cancel-dialog") && tag("task-cancel-dialog").isDisplayed() }
        shot("confirm")
        tag("task-cancel-confirm-task-preview-notes").performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.none { it.code == "T-007" } }

        compose.waitUntil(10_000) { !has("task-detail") }
        if (!has("rail-Bots")) { back(); tag("nav-Bots").performClick() }
        tag("global-search-open").performClick()
        tag("global-search-query").performTextReplacement("t-007")
        tag("global-search-query").performImeAction()
        await("search-hit-task-task-preview-notes")
        tag("search-hit-task-task-preview-notes").performClick()
        await("structured-task-task-preview-notes")
        assertEquals("canceled", model.taskDetail?.status)
        tag("structured-task-task-preview-notes").assertIsDisplayed()
        assertFalse(has("task-timeline"))
        shot("history")

        back()
        await("search-hit-task-task-preview-notes")
        tag("search-hit-task-task-preview-notes").assertIsSelected()
        tag("global-search-query").performTextReplacement("t-005")
        tag("global-search-query").performImeAction()
        await("search-hit-task-task-preview-history")
        tag("search-hit-task-task-preview-history").performClick()
        await("task-more-task-preview-history")
        tag("task-more-task-preview-history").performScrollTo().performClick()
        tag("task-action-reopen-task-preview-history").performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.any { it.code == "T-005" && it.status == "doing" } }
        compose.waitUntil(10_000) { model.taskDetail == null }
        if (has("rail-Bots")) androidx.test.espresso.Espresso.pressBack() else {
            back()
            tag("nav-Me").performClick()
        }
        tag(if (has("rail-Bots")) "rail-Tasks" else "me-entry-Tasks").performClick()
        tag("tasks-query").performTextClearance()
        tag("tasks-filter").performClick()
        tag("tasks-filter-active").performClick()
        tag("new-task").performClick()
        tag("new-plan-save").assertIsNotEnabled()
        compose.onNodeWithContentDescription(if (en) "Cancel" else "取消").assertIsDisplayed()
        compose.waitUntil(8_000) { model.notificationCenter.toasts.isEmpty() }
        shot("new-plan")
        tag("new-plan-title").performTextInput(if (en) "Review new delivery" else "复核交付计划")
        tag("new-plan-save").performClick()
        compose.waitUntil(10_000) { model.workspace.tasks.any { it.code == "T-011" } }
        val created = model.workspace.tasks.single { it.code == "T-011" }
        tag("all-tasks").performScrollToKey(created.id)
        tag("structured-task-link-${created.id}").performScrollTo().assertIsDisplayed()
        tag("structured-task-link-${created.id}").assert(hasClickAction())
        compose.onNodeWithText("T-011", useUnmergedTree = true).assertIsDisplayed()
        shot("created")
    }
}
