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

@RunWith(AndroidJUnit4::class)
class NotificationNavigationUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun nativeNavigationCurrentBotTabsAndAsyncNotificationsInBothThemes() {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        check(BuildConfig.UI_TEST_STORAGE && context.packageName == EXPECTED_UI_TEST_APP_ID)
        verifyNavigation()
    }

    @Test fun deletionNoticeAndPrivacyBrandInBothLanguages() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            val english = language == Language.en
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance); model.page = Page.Me }
            compose.onNodeWithTag("me-entry-Privacy").performScrollTo().performClick()
            compose.onNodeWithText(if (english) "PaiCo privacy policy" else "派派协作隐私政策").assertIsDisplayed()
            captureUxScreenshot("pai-privacy-${language.name}")
            androidx.test.espresso.Espresso.pressBack()
            compose.runOnIdle { model.page = Page.Bots; model.deleteBot("bot-1") }
            compose.waitUntil(10_000) { !model.busy && model.notificationCenter.hasPending }
            compose.notificationEntry().performClick()
            val failure = model.notificationCenter.pending.single()
            val name = model.workspace.bots.single { it.id == "bot-1" }.name
            compose.onNodeWithText(if (english) "Could not delete Pai $name" else "删除派派「$name」失败").assertIsDisplayed()
            val wide = model.notificationOpen
            if (wide) {
                compose.onNodeWithTag("notice-entry-${failure.id}").performClick()
                compose.onNodeWithTag("notification-center").assertDoesNotExist()
                compose.onNodeWithTag("notification-dialog").assertIsDisplayed()
            }
            captureUxScreenshot("pai-deletion-notice-${language.name}")
            compose.onNodeWithTag("notification-retry-${failure.id}").performClick()
            compose.waitUntil(10_000) { !model.busy && model.notificationCenter.pending.single().attempts == 2 }
            compose.onNodeWithTag("notification-dismiss-${failure.id}").performClick()
            compose.waitUntil(10_000) { !model.notificationCenter.hasPending }
            if (wide) compose.waitUntil(5_000) { !model.notificationOpen }
            else androidx.test.espresso.Espresso.pressBack()
        }
    }

    private fun verifyNavigation() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
        compose.enterPreviewIfSignedOut(model)
        fun ready(condition: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && condition() }
        ready { model.preview }
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        fun shot(name: String) {
            compose.waitForIdle()
            Thread.sleep(350)
            captureUxScreenshot("stage2-$name")
        }
        fun route(page: Page) {
            compose.runOnIdle { model.page = page }
            compose.waitForIdle()
        }
        fun singleBar() = compose.onAllNodesWithTag("page-top-bar").assertCountEquals(1)
        fun phoneDetail() {
            if (!wide) {
                singleBar()
                compose.onNodeWithTag("primary-bottom-nav").assertDoesNotExist()
            }
        }
        fun primary() {
            singleBar()
            if (!wide) {
                compose.onNodeWithTag("primary-bottom-nav").assertIsDisplayed()
                val bounds = primaryPages.map { compose.onNodeWithTag("nav-${it.name}").assertIsDisplayed().fetchSemanticsNode().boundsInRoot.left }
                assertEquals(bounds.sorted(), bounds)
                compose.onNodeWithTag("brand-icon-dark", useUnmergedTree = true).assertDoesNotExist()
                compose.onNodeWithTag("brand-icon-light", useUnmergedTree = true).assertDoesNotExist()
            }
            compose.notificationEntry().assertIsDisplayed()
        }
        fun openChat(bot: String, id: String) {
            compose.runOnIdle { model.openChat(bot, id) }
            ready { model.selection == Selection(bot, id) }
        }
        fun back() { androidx.test.espresso.Espresso.pressBack(); compose.waitForIdle() }
        fun dismissSheet() {
            back()
            compose.waitUntil(5_000) { !model.notificationOpen }
        }
        fun bellLocation() {
            val bell = compose.onNodeWithTag("notification-bell").fetchSemanticsNode().boundsInRoot
            val user = compose.onNodeWithTag("tablet-user-menu-trigger").fetchSemanticsNode().boundsInRoot
            assertTrue(bell.bottom <= user.top + 1f)
            assertEquals(user.center.x, bell.center.x, 1f)
        }
        fun currentSessions() {
            val rows = model.activitySessions(model.selection.bot)
            assertTrue(rows.any { it.id == model.selection.conversation })
            assertTrue(rows.all { it.botId == model.selection.bot })
        }
        for ((name, appearance) in listOf("light" to Appearance.light, "dark" to Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(appearance) }
            route(Page.Bots)
            if (!wide && compose.onAllNodesWithContentDescription("返回列表").fetchSemanticsNodes().isNotEmpty()) back()
            if (!wide) { primary(); shot("$name-chats") }
            openChat("bot-1", "s-1")
            phoneDetail()
            compose.onNodeWithTag("chat-activity").assertDoesNotExist()
            compose.onNodeWithTag("composer-send").assertIsNotEnabled()
            val circle = compose.onNodeWithTag("composer-send-circle", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            assertEquals(circle.width, circle.height, 1f)
            openChat("bot-1", "s-3")
            compose.onNodeWithTag("chat-activity").assertIsDisplayed()
            shot("$name-current-running")
            openChat("bot-1", "s-1")
            compose.onNodeWithTag("composer-input").performTextInput("测试")
            compose.onNodeWithTag("composer-send").assertIsEnabled()
            compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
            shot("$name-composer-running")
            compose.onNodeWithTag("composer-input").performTextClearance()
            compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
            if (wide) {
                currentSessions()
                ready { model.activitySessions("bot-1").map { it.id }.containsAll(listOf("s-1", "s-2", "s-3")) && model.topics.main("bot-1") != null }
                bellLocation()
                shot("$name-tabs")
                openChat("bot-2", "s-5")
                currentSessions()
                compose.openChatHistory()
                compose.activitySession("s-5").assertIsSelected()
                compose.onNodeWithTag("activity-session-s-1").assertDoesNotExist()
                compose.closeChatPanel()
                openChat("bot-1", "s-1")
            } else shot("$name-chat")
            compose.openChatHistory()
            phoneDetail()
            if (wide) bellLocation()
            val history = hasAnyAncestor(hasTestTag("chat-panel"))
            compose.onNode(hasTestTag("session-actions-s-2") and history).assertIsDisplayed()
                .assert(hasContentDescription("话题操作", substring = true))
            shot("$name-history")
            if (wide && name == "light") {
                compose.activitySession("s-3").performClick()
                ready { model.selection.conversation == "s-3" }
                currentSessions()
                compose.openChatHistory()
                compose.activitySession("s-3").assertIsSelected()
                compose.activitySession("s-2").assertIsNotSelected()
                compose.onNodeWithTag("session-actions-s-1").assertDoesNotExist()
                assertTrue(model.book.sessions.any { it.id == "s-4" })
            }
            compose.closeChatPanel()
            if (!wide) back()
            route(Page.Tasks)
            if (wide) primary() else phoneDetail()
            if (!wide) shot("$name-tasks")
            compose.onNodeWithTag("structured-task-link-task-preview-release").performClick()
            phoneDetail()
            if (!wide) shot("$name-task-detail")
            back()
            route(Page.Nodes)
            primary()
            if (!wide) shot("$name-nodes")
            route(Page.Me)
            primary()
            if (!wide) {
                compose.onNodeWithTag("me-identity").performScrollTo().assertIsDisplayed()
                compose.onNodeWithText("扩展").assertIsDisplayed()
                compose.onNodeWithText("偏好设置").assertExists()
                compose.onNodeWithTag("me-entry-Skills").assertIsDisplayed()
                compose.onNodeWithTag("me-entry-Connectors").assertDoesNotExist()
                shot("$name-me")
                compose.onNodeWithTag("me-signout").assertDoesNotExist()
                compose.onNodeWithText("版本").performScrollTo().assertIsDisplayed()
                compose.onNodeWithTag("me-entry-Privacy").assertIsDisplayed()
                shot("$name-me-about")
                compose.onNodeWithTag("me-entry-Privacy").performClick()
                phoneDetail()
                compose.onNodeWithText("派派协作隐私政策").assertIsDisplayed()
                shot("$name-privacy")
                back()
                compose.onNodeWithTag("me-entry-Skills").performScrollTo().performClick()
                phoneDetail()
                back()
            }

            if (wide) { openChat("bot-1", "s-1"); bellLocation() }
            // An accepted deletion with an active worker is reported asynchronously.
            compose.runOnIdle { model.deleteBot("bot-1") }
            ready { model.notificationCenter.hasPending }
            assertTrue(model.workspace.bots.any { it.id == "bot-1" })
            compose.onNodeWithTag("notification-pending-dot", useUnmergedTree = true).assertExists()
            compose.notificationEntry().performClick()
            val failure = model.notificationCenter.pending.single()
            compose.onNodeWithText("仍有任务正在执行，请等待完成或停止后再重试。").assertIsDisplayed()
            if (wide) compose.onNodeWithTag("notice-entry-${failure.id}").performClick()
            compose.onNodeWithTag("notification-retry-${failure.id}").assertIsEnabled()
            shot("$name-notifications")
            compose.onNodeWithTag("notification-retry-${failure.id}").performClick()
            ready { model.notificationCenter.pending.single().attempts == 2 }
            compose.onNodeWithTag("notification-dismiss-${failure.id}").performClick()
            ready { !model.notificationCenter.hasPending }
            if (wide) {
                compose.waitUntil(5_000) { !model.notificationOpen }
                compose.notificationEntry().performClick()
            }
            compose.onNodeWithText("暂无待处理通知").assertIsDisplayed()
            shot("$name-notifications-empty")
            dismissSheet()
            compose.onNodeWithTag("notification-pending-dot", useUnmergedTree = true).assertDoesNotExist()
            // Replay a success SSE envelope through the same reducer used by production.
            compose.runOnIdle {
                model.receiveNotification(WorkspaceEvent("toast-$name", "toast", "fixture",
                    json("title" to "已删除「测试派派」", "title_en" to "Deleted test Pai",
                        "message" to "派派及其附件已清理。", "message_en" to "Pai and attachments removed.")))
            }
            compose.onNodeWithTag("notification-toast").assertIsDisplayed()
            shot("$name-toast")
            compose.waitUntil(5_000) { model.notificationCenter.toasts.isEmpty() }
        }
        // Fixture resets the authoritative session status; no running tabs may occupy space.
        compose.runOnIdle { model.resetConversation("s-3", idle = true) }
        ready { model.book.sessions.single { it.id == "s-3" }.status == "idle" }
        openChat("bot-1", "s-1")
        for ((name, appearance) in listOf("light" to Appearance.light, "dark" to Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(appearance) }
            compose.onNodeWithTag("chat-activity").assertDoesNotExist()
            compose.onNodeWithTag("composer-send").assertIsNotEnabled()
            shot("$name-composer-idle")
        }
        compose.runOnIdle { model.deleteBot("bot-2") }
        ready { model.workspace.bots.none { it.id == "bot-2" } }
        assertTrue(model.notificationCenter.toasts.isNotEmpty())
    }
}
