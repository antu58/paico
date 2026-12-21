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
 * Full-page visual acceptance suite for the Skiff Web-aligned Android redesign.
 * Covers phone and tablet viewports in both light and dark themes using isolated test storage.
 */
@RunWith(AndroidJUnit4::class)
class WebStyleRedesignScreenshotUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun captureAllRedesignScreensInLightAndDark() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val wide = instrumentation.argumentsCompat() == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }

        fun shot(theme: String, scene: String) {
            compose.waitForIdle()
            Thread.sleep(300)
            captureUxScreenshot("redesign-$theme-$scene")
        }
        fun ready(predicate: () -> Boolean = { true }) =
            compose.waitUntil(10_000) { !model.busy && predicate() }

        // 1. Login screen (light + dark) before entering preview
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
        compose.onNodeWithTag(AuthUiState.SignedOut.tag).assertIsDisplayed()
        shot("light", "01-login")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        shot("dark", "01-login")

        // Enter offline preview fixture (no network calls, isolated storage)
        compose.enterPreviewIfSignedOut(model)
        ready { model.signedIn && model.preview }

        for ((theme, appearance) in listOf("light" to Appearance.light, "dark" to Appearance.dark)) {
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(appearance)
                model.page = Page.Bots
            }
            compose.waitForIdle()

            // 2. Chats list & chat window
            if (!wide) {
                if (compose.onAllNodesWithContentDescription("返回列表").fetchSemanticsNodes().isNotEmpty()) {
                    compose.onNodeWithContentDescription("返回列表").performClick()
                }
                compose.onNodeWithTag("member-list").performScrollToNode(hasTestTag("conversation-row-s-1"))
                compose.onNodeWithTag("primary-bottom-nav").assertIsDisplayed()
                shot(theme, "02-chats-list")
            }

            compose.runOnIdle { model.openChat("bot-1", "s-1") }
            ready { model.selection.conversation == "s-1" }
            if (wide) {
                compose.onNodeWithTag("session-tab-bar").assertIsDisplayed()
                compose.onNodeWithTag("rail-Skills").assertIsDisplayed()
                compose.onNodeWithTag("rail-Tasks").assertIsDisplayed()
            } else {
                compose.onNodeWithTag("primary-bottom-nav").assertDoesNotExist()
            }
            shot(theme, "03-chat-window")

            // 3. Member details & connectors
            compose.openChatMemberDetails("详情")
            compose.onNodeWithTag("member-details").assertIsDisplayed()
            shot(theme, "04-member-sessions")
            compose.onNodeWithText("信息").performClick()
            compose.onNodeWithTag("member-profile").assertIsDisplayed()
            shot(theme, "05-member-info-connectors")
            compose.closeChatMemberDetails("收起")

            // 4. Projects grid & project detail with active tasks
            compose.runOnIdle { model.page = Page.Projects }
            compose.waitForIdle()
            shot(theme, "06-projects-grid")
            compose.runOnIdle { model.openProject("p-1", "project") }
            compose.waitForIdle()
            shot(theme, "07-project-detail")
            compose.onNodeWithContentDescription("返回").performClick()

            // 5. Devices: cloud storage 3-color bar + Mac Studio 3-col quota + Codex reset cards dialog
            compose.runOnIdle { model.page = Page.Nodes }
            compose.waitForIdle()
            if (!wide) shot(theme, "08-devices-list")
            compose.runOnIdle { model.page = Page.Me }
            compose.onNodeWithTag("pai-engine").performClick()
            compose.onNodeWithTag("storage-breakdown").assertIsDisplayed()
            shot(theme, "09-device-cloud")
            if (!wide) compose.onNodeWithContentDescription("返回").performClick()

            compose.runOnIdle { model.page = Page.Nodes }
            compose.onAllNodesWithText("Mac Studio").onFirst().performClick()
            compose.waitForIdle()
            shot(theme, "10-device-worknode")

            // Open Codex reset cards dialog
            compose.onNodeWithTag("agent-menu-codex").performScrollTo().performClick()
            compose.onNodeWithText("查看重置卡").performClick()
            compose.onNodeWithTag("reset-cards-dialog").assertIsDisplayed()
            shot(theme, "11-codex-reset-cards")
            compose.onNodeWithTag("reset-close").performClick()
            if (!wide) compose.onNodeWithContentDescription("返回").performClick()

            // 6. Skills, Schedules & Me / Tablet settings
            compose.runOnIdle { model.page = Page.Skills }
            compose.waitForIdle()
            shot(theme, "12-skills")

            compose.runOnIdle { model.page = Page.Schedules }
            compose.waitForIdle()
            shot(theme, "13-schedules")

            if (!wide) {
                compose.runOnIdle { model.page = Page.Me }
                compose.waitForIdle()
                shot(theme, "14-me")
            } else {
                compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
                compose.onNodeWithTag("tablet-user-Settings").assertIsDisplayed()
                shot(theme, "14-tablet-user-menu")
                compose.onNodeWithTag("tablet-user-Settings").performClick()
                compose.onNodeWithTag("tablet-settings-dialog").assertIsDisplayed()
                shot(theme, "15-tablet-settings")
                compose.onNodeWithContentDescription("关闭设置").performClick()
            }

            // 7. Global search (phone bottom tab / tablet modal)
            if (!wide) {
                compose.runOnIdle { model.page = Page.Search }
                compose.onNodeWithTag("global-search-screen").assertIsDisplayed()
                compose.onNodeWithTag("global-search-query").performTextReplacement("规划")
                compose.waitUntil(5_000) { compose.onAllNodesWithTag("search-results").fetchSemanticsNodes().isNotEmpty() }
                compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
                shot(theme, "16-global-search")
            } else {
                compose.runOnIdle { model.globalSearchOpen = true }
                compose.onNodeWithTag("global-search-dialog").assertIsDisplayed()
                compose.onNodeWithTag("global-search-query").performTextInput("规划")
                compose.waitUntil(5_000) { compose.onAllNodesWithTag("search-results").fetchSemanticsNodes().isNotEmpty() }
                compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
                shot(theme, "16-global-search")
                compose.onNodeWithContentDescription("关闭搜索").performClick()
            }
        }
    }

    private fun android.app.Instrumentation.argumentsCompat() =
        InstrumentationRegistry.getArguments().getString("viewport")
}
