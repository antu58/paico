package com.paico.mobile

import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.ViewModelProvider
import androidx.test.espresso.Espresso
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class Stage4ScheduleUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun scheduleActionLabels() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.enterPreviewIfSignedOut(model)
        compose.runOnIdle { model.page = Page.Schedules }
        compose.onNodeWithTag("schedule-row-schedule-1").performScrollTo().performClick()
        for (action in listOf("run", "chat", "delete")) {
            val tag = "schedule-$action-schedule-1"
            compose.onNodeWithTag(tag).performScrollTo().assertIsDisplayed()
            val layouts = mutableListOf<TextLayoutResult>()
            val text = compose.onNode(hasAnyAncestor(hasTestTag(tag)) and
                SemanticsMatcher.keyIsDefined(SemanticsActions.GetTextLayoutResult), useUnmergedTree = true)
            text.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
            val label = layouts.single()
            assertEquals(action, 14.sp, label.layoutInput.style.fontSize)
            assertEquals(action, 20.sp, label.layoutInput.style.lineHeight)
            // FlowRow can leave a wider paragraph than the measured label. Check the lines themselves.
            val node = text.fetchSemanticsNode()
            val visible = node.boundsInRoot.translate(-node.positionInRoot)
            assertFalse(action, label.didOverflowHeight)
            assertEquals(action, label.layoutInput.text.length, label.getLineEnd(label.lineCount - 1))
            for (line in 0 until label.lineCount) {
                assertFalse(action, label.isLineEllipsized(line))
                assertTrue("$action line $line outside $visible",
                    label.getLineLeft(line) >= visible.left && label.getLineRight(line) <= visible.right &&
                    label.getLineTop(line) >= visible.top && label.getLineBottom(line) <= visible.bottom)
            }
        }
        compose.onNodeWithTag("schedule-delete-schedule-1").performClick()
        compose.onNodeWithTag("schedule-delete-dialog").assertIsDisplayed()
        compose.onNodeWithTag("schedule-delete-cancel").performClick()
        compose.onNodeWithTag("schedule-delete-dialog").assertDoesNotExist()
        compose.runOnIdle { assertTrue(model.workspace.schedules.any { it.id == "schedule-1" }) }
    }

    @Test fun taskViews() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val title = "建议创建一名专职 Android 开发派派，负责原生应用开发、架构设计、性能优化、问题排查、自动化测试与版本交付。"
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                if (path == "/api/v1/tasks?task_id=daily&before_card=0") {
                    json("cards" to listOf(json("id" to "run", "kind" to "request", "task_id" to "daily",
                        "description" to "今日进展已整理", "from_kind" to "schedule", "to_kind" to "pai",
                        "created_at" to "2026-12-22T01:00:00Z", "created_seq" to 1, "status" to "done")))
                } else preview.request(path, method, body).also { data ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        data.asJsonObject.rows("schedules").first { it.str("id") == "schedule-1" }.addProperty("task_id", "daily")
                        data.asJsonObject.rows("tasks").first { it.str("id") == "task-preview-release" }.addProperty("title", title)
                    }
                }
        }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun tap(id: String) = tag(id).assertIsDisplayed().performClick()
        fun back() = compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        compose.waitUntil(10_000) { !model.busy && !model.loading }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(endpoint) }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        val wide = compose.onAllNodesWithTag("rail-Tasks").fetchSemanticsNodes().isNotEmpty()
        if (!wide) tap("nav-Me")
        tap(if (wide) "rail-Tasks" else "me-entry-Tasks")
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            fun shot(name: String) {
                compose.waitForIdle()
                captureUxScreenshot("tasks-${theme.name}-$name")
            }
            compose.runOnIdle { model.changeAppearance(theme) }
            tag("tasks-query").performTextClearance()
            tag("tasks-query").performImeAction()
            tap("tasks-filter")
            tap("tasks-filter-active")
            tag("all-tasks").performScrollToIndex(0)
            tag("tasks-filter").assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
            tag("tab-schedules").assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
            shot("list")
            tap("tasks-filter")
            tag("tasks-filter-periodic").assertDoesNotExist()
            shot("filter")
            tap("tasks-filter-doing")
            tag("tasks-query").performTextReplacement("T-001")
            tag("tasks-query").performImeAction()
            val row = tag("structured-task-link-task-preview-release")
            row.assertTextContains(title)
            shot("single")
            row.performClick()
            tag("task-detail").assertIsDisplayed()
            if (wide) {
                val close = tag("task-detail-close").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
                val more = compose.onNode(hasTestTag("task-more-task-preview-release") and hasAnyAncestor(hasTestTag("task-detail")))
                    .fetchSemanticsNode().boundsInRoot
                assertTrue(close.left >= more.right)
            }
            shot("detail")
            tap("task-state")
            shot("status")
            compose.onNode(hasText("进行中") and hasAnyAncestor(isPopup())).performClick()
            tag("task-edit-dialog").assertIsDisplayed()
            shot("edit")
            compose.onNodeWithContentDescription("取消").performClick()
            if (!wide) back()
            tap("tab-schedules")
            tag("new-task").assertDoesNotExist()
            tag("schedule-active-count").assertTextEquals("1 / 20")
            shot("schedule-list")
            for (id in 1..3) {
                tap("schedule-row-schedule-$id")
                tag("schedule-detail").assertIsDisplayed()
                if (wide) tag("schedule-detail-close").assertIsDisplayed().assertHasClickAction()
                if (id == 1) {
                    compose.onNodeWithText("运行记录").performClick()
                    compose.waitUntil(5_000) { compose.onAllNodesWithText("2026-12-22 · 1").fetchSemanticsNodes().isNotEmpty() }
                    compose.onNodeWithText("2026-12-22 · 1").performClick()
                    compose.onNodeWithText("今日进展已整理").assertIsDisplayed()
                }
                shot("schedule-$id")
                if (!wide) back()
            }
            tag("schedule-query").performTextReplacement("共享")
            tag("schedule-query").performImeAction()
            tap("schedule-filter")
            tap("schedule-filter-paused")
            tag("schedule-row-schedule-1").assertDoesNotExist()
            tag("schedule-row-schedule-2").assertIsDisplayed()
            shot("schedule-filtered")
            tap("tab-tasks")
            tag("tasks-query").assertTextContains("T-001")
            tag("tasks-filter").assertTextContains("进行中")
            if (wide) tag("task-detail").assertIsDisplayed()
            tap("tab-schedules")
            tag("schedule-filter").assertTextContains("已暂停")
            tag("schedule-query").assertTextContains("共享").performTextClearance()
            tag("schedule-query").performImeAction()
            tap("schedule-filter")
            tap("schedule-filter-all")
            tap("tab-tasks")
        }
    }

    @Test fun phoneAndTabletScheduleManagement() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && !model.loading && predicate() }
        fun node(tag: String) = compose.onNodeWithTag(tag)
        fun reveal(tag: String): SemanticsNodeInteraction {
            node(tag).performScrollTo()
            return node(tag).assertIsDisplayed()
        }
        fun openSchedules() {
            if (model.page != Page.Tasks) {
                if (!wide) node("nav-Me").performClick()
                node(if (wide) "rail-Tasks" else "me-entry-Tasks").assertIsDisplayed().performClick()
            }
            node("tab-schedules").performClick()
            if (!wide && compose.onAllNodesWithTag("schedule-detail").fetchSemanticsNodes().isNotEmpty()) Espresso.pressBack()
            node("schedule-screen").assertIsDisplayed()
        }
        ready()
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            val english = language == Language.en
            fun t(zh: String, en: String) = if (english) en else zh
            fun shot(name: String) {
                compose.waitForIdle()
                captureUxScreenshot("stage4-${if (english) "en-dark" else "zh-light"}-$name")
            }
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            compose.enterPreviewIfSignedOut(model)
            ready { model.signedIn && model.preview && model.workspace.schedules.size == 3 }
            if (wide) {
                node("rail-Schedules").assertDoesNotExist()
                node("primary-bottom-nav").assertDoesNotExist()
            } else {
                node("nav-Me").performClick()
                node("primary-bottom-nav").assertIsDisplayed()
                primaryPages.forEach { node("nav-${it.name}").assertIsDisplayed() }
                node("nav-Schedules").assertDoesNotExist()
                node("me-entry-Schedules").assertDoesNotExist()
                compose.onNodeWithText(t("扩展", "Extensions")).assertIsDisplayed()
                shot("me")
            }
            node(if (wide) "rail-Tasks" else "me-entry-Tasks").performClick()
            node("tasks-filter").performClick()
            node("tasks-filter-planned").performClick()
            node("tasks-query").performTextReplacement("T-")
            node("tasks-query").performImeAction()
            openSchedules()
            Espresso.pressBack()
            node("tasks-query").assertTextContains("T-")
            node("tasks-filter").assertTextContains(t("待规划", "Backlog"))
            openSchedules()
            compose.onAllNodesWithTag("page-top-bar").assertCountEquals(1)
            node("primary-bottom-nav").assertDoesNotExist()
            if (wide) {
                node("tab-tasks").assertIsDisplayed()
            } else {
                compose.onNodeWithContentDescription(t("返回", "Back")).assertIsDisplayed()
                compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
                node("primary-bottom-nav").assertDoesNotExist()
                node("tasks-filter").assertTextContains(t("待规划", "Backlog"))
                openSchedules()
            }
            node("schedule-active-count").assertTextEquals("1 / 20")
            shot("list")
            reveal("schedule-row-schedule-1").performClick()
            compose.onNode(hasText(t("整理每日进展", "Summarize daily progress")) and hasAnyAncestor(hasTestTag("schedule-detail"))).assertIsDisplayed()
            compose.onNodeWithText(t("执行 · 开发助手", "Executor · Developer")).assertIsDisplayed()
            compose.onNode(hasText(t("创建 · 艾拉", "Creator · Ella")) and
                hasAnyAncestor(hasTestTag("schedule-detail"))).assertIsDisplayed()
            shot("detail")
            if (!wide) Espresso.pressBack()
            reveal("schedule-row-schedule-2").performClick()
            reveal("schedule-failure-schedule-2")
            compose.onNodeWithText(t("最近失败 · 模型服务暂时不可用，请稍后重试。", "Last failure · Model service unavailable. Try again later.")).assertIsDisplayed()
            shot("failure")
            node("schedule-failure-schedule-2").performClick()
            compose.onNodeWithText(t("模型暂不可用", "Model temporarily unavailable")).assertExists()
            shot("failure-expanded")
            node("schedule-failure-schedule-2").performClick()
            if (!wide) Espresso.pressBack()
            reveal("schedule-row-schedule-3").performClick()
            node("schedule-switch-schedule-3").assertDoesNotExist()
            compose.onNode(hasText(t("已完成", "Completed")) and hasAnyAncestor(hasTestTag("schedule-detail"))).assertIsDisplayed()
            shot("completed")

            if (!wide) Espresso.pressBack()
            reveal("schedule-row-schedule-1").performClick()
            reveal("schedule-switch-schedule-1").assertIsOn().performClick()
            ready { model.workspace.schedules.first { it.id == "schedule-1" }.status == "paused" }
            node("schedule-switch-schedule-1").assertIsOff()
            if (!wide) Espresso.pressBack()
            node("schedule-active-count").assertTextEquals("0 / 20")
            if (!wide) reveal("schedule-row-schedule-1").performClick()
            node("schedule-switch-schedule-1").performClick()
            ready { model.workspace.schedules.first { it.id == "schedule-1" }.active }
            node("schedule-switch-schedule-1").assertIsOn()
            val lastRun = model.workspace.schedules.first { it.id == "schedule-1" }.last_run_at
            reveal("schedule-run-schedule-1").assertIsEnabled().performClick()
            ready { model.workspace.schedules.first { it.id == "schedule-1" }.last_run_at != lastRun }
            node("notification-toast").assertExists()
            shot("run-requested")
            // Two toggles and Run can have separate, sequential notices.
            val lifetime = compose.runOnIdle { model.notificationCenter.toasts.sumOf { it.durationMillis } }
            compose.mainClock.advanceTimeBy(lifetime + 1_000)
            compose.waitForIdle()
            node("notification-toast").assertDoesNotExist()

            reveal("schedule-delete-schedule-1").performClick()
            node("schedule-delete-dialog").assertIsDisplayed()
            compose.onNodeWithText(t("删除定时任务？", "Delete scheduled task?")).assertIsDisplayed()
            shot("delete-confirm")
            node("schedule-delete-cancel").performClick()
            assertEquals(3, model.workspace.schedules.size)
            reveal("schedule-chat-schedule-1").performClick()
            ready { model.page == Page.Bots && model.selection.bot == "bot-2" &&
                model.selection.conversation == "s-schedule-1" }
            node("chat-pane").assertIsDisplayed()
            compose.onNode(hasText(t("【预览】任务已执行。", "[Preview] Task completed.")) and
                hasAnyAncestor(hasTestTag("chat-pane"))).assertIsDisplayed()
            shot("conversation")

            if (!wide) {
                Espresso.pressBack()
                compose.waitForIdle()
            }
            openSchedules()
            for (id in listOf("schedule-1", "schedule-2", "schedule-3")) {
                reveal("schedule-row-$id").performClick()
                reveal("schedule-delete-$id").performClick()
                node("schedule-delete-confirm").performClick()
                ready { model.workspace.schedules.none { it.id == id } }
            }
            node("schedule-empty").assertIsDisplayed()
            compose.onNodeWithText(scheduleEmptyText(english)).assertIsDisplayed()
            node("schedule-active-count").assertTextEquals("0 / 20")
            shot("empty")
            assertTrue(model.book.sessions.any { it.id == "s-schedule-1" })
            compose.runOnIdle { model.logout() }
            ready { !model.signedIn }
        }
    }
}
