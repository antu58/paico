package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.espresso.Espresso
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class Stage4ScheduleUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun phoneAndTabletScheduleManagement() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && !model.loading && predicate() }
        fun node(tag: String) = compose.onNodeWithTag(tag)
        fun reveal(tag: String): SemanticsNodeInteraction {
            node("schedule-list").performScrollToNode(hasTestTag(tag))
            return node(tag).assertIsDisplayed()
        }
        fun openSchedules() {
            if (model.page != Page.Tasks) {
                if (!wide) node("nav-Me").performClick()
                node(if (wide) "rail-Tasks" else "me-entry-Tasks").assertIsDisplayed().performClick()
            }
            node("tasks-filter").performClick()
            node("tasks-filter-periodic").performScrollTo().performClick()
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
                compose.onNodeWithContentDescription(t("返回", "Back")).assertIsDisplayed()
            } else {
                compose.onNodeWithContentDescription(t("返回", "Back")).assertIsDisplayed()
                compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
                node("primary-bottom-nav").assertDoesNotExist()
                node("tasks-filter").assertTextContains(t("待规划", "Backlog"))
                openSchedules()
            }
            node("schedule-active-count").assertTextEquals("1 / 20")
            reveal("schedule-card-schedule-1")
            compose.onNodeWithText(t("整理每日进展", "Summarize daily progress")).assertIsDisplayed()
            compose.onNodeWithText(t("执行 · 开发助手", "Executor · Developer")).assertIsDisplayed()
            compose.onNode(hasText(t("创建 · 艾拉", "Creator · Ella")) and
                hasAnyAncestor(hasTestTag("schedule-card-schedule-1"))).assertIsDisplayed()
            shot("list")
            reveal("schedule-card-schedule-2")
            reveal("schedule-failure-schedule-2")
            compose.onNodeWithText(t("最近失败 · 模型服务暂时不可用，请稍后重试。", "Last failure · Model service unavailable. Try again later.")).assertIsDisplayed()
            shot("failure")
            node("schedule-failure-schedule-2").performClick()
            compose.onNodeWithText(t("模型暂不可用", "Model temporarily unavailable")).assertExists()
            shot("failure-expanded")
            node("schedule-failure-schedule-2").performClick()
            reveal("schedule-card-schedule-3")
            node("schedule-switch-schedule-3").assertDoesNotExist()
            compose.onNodeWithText(t("已完成", "Completed")).assertIsDisplayed()
            shot("completed")

            reveal("schedule-switch-schedule-1").assertIsOn().performClick()
            ready { model.workspace.schedules.first { it.id == "schedule-1" }.status == "paused" }
            node("schedule-switch-schedule-1").assertIsOff()
            node("schedule-active-count").assertTextEquals("0 / 20")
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
