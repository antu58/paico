package com.paico.mobile

import android.os.ParcelFileDescriptor
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** Captures actual emulator frames, not synthetic previews. The fixture never calls a remote model. */
@RunWith(AndroidJUnit4::class)
class Stage2ScreenshotUiTest {
    @get:Rule val compose = createAndroidComposeRule<MainActivity>()
    private val instrumentation get() = InstrumentationRegistry.getInstrumentation()
    private val viewport get() = (InstrumentationRegistry.getArguments().getString("viewport") ?: "phone")
        .replace(Regex("[^a-zA-Z0-9_-]"), "_")

    private fun capture(theme: String, scene: String) {
        compose.waitForIdle()
        // Wait for the real window to settle (sheet, keyboard and popup transitions).
        runCatching { instrumentation.uiAutomation.waitForIdle(120, 2500) }
        val path = "$screenshotRoot/skiff-stage2"
        fun shell(command: String) = ParcelFileDescriptor.AutoCloseInputStream(instrumentation.uiAutomation.executeShellCommand(command)).use {
            it.readBytes().toString(Charsets.UTF_8).trim()
        }
        shell("mkdir -p $path")
        val destination = "$path/$viewport-$theme-$scene.png"
        // UiAutomation executes argv rather than interpreting shell operators.
        shell("screencap -p $destination")
        check((shell("stat -c %s $destination").toLongOrNull() ?: 0) > 1000) { "Screenshot failed: $destination" }
    }

    @Test fun screenshotChineseDarkAndLightWorkspaceStates() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        for ((theme, appearance) in listOf("dark" to Appearance.dark, "light" to Appearance.light)) {
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(appearance)
                model.page = Page.Bots
            }
            compose.enterPreviewIfSignedOut(model)
            compose.waitUntil(10_000) { model.signedIn && model.preview && !model.busy }
            // Revisit the list without resetting the authenticated workspace between themes.
            if (compose.onAllNodesWithContentDescription("返回列表").fetchSemanticsNodes().isNotEmpty()) {
                compose.onNodeWithContentDescription("返回列表").performClick()
            }
            compose.onAllNodesWithText("艾拉").onFirst().assertIsDisplayed()
            compose.onAllNodesWithText("项目协调员").onFirst().assertIsDisplayed()
            compose.onNodeWithTag("member-list").performScrollToNode(hasTestTag("conversation-row-s-2"))
            compose.onAllNodesWithText("需求确认").onFirst().assertExists()
            compose.onNodeWithText("归档设计").assertDoesNotExist()
            capture(theme, "members")

            compose.runOnIdle { model.openChat("bot-2", "s-5") }
            compose.waitUntil(10_000) { !model.busy && model.selection.conversation == "s-5" }
            compose.onNodeWithTag("approval-deny-m-5").assertIsDisplayed()
            capture(theme, "delivery-approval")

            compose.runOnIdle { model.openChat("bot-1", "s-1") }
            compose.waitUntil(10_000) { !model.busy && model.selection.conversation == "s-1" }
            compose.openChatMemberDetails("详情")
            compose.onNodeWithText("会话").assertIsSelected()
            compose.onNode(hasText("移动端规划") and hasAnyAncestor(hasTestTag("member-details"))).performScrollTo().assertIsDisplayed()
            capture(theme, "member-sessions")
            compose.onNodeWithText("信息").performClick()
            compose.onNodeWithTag("add-member-skills").performScrollTo().assertIsDisplayed()
            capture(theme, "member-info")
            compose.runOnIdle { model.openChat("bot-1", "s-1") }
            compose.waitUntil(10_000) { !model.busy && model.selection.conversation == "s-1" }
            compose.onNodeWithContentDescription("预览图片 design.png").assertIsDisplayed().performClick()
            compose.onNodeWithContentDescription("关闭图片").assertIsDisplayed()
            capture(theme, "image-preview")
            compose.onNodeWithContentDescription("关闭图片").performClick()
            compose.onNodeWithContentDescription("添加附件").performClick()
            compose.onNodeWithText("相册").assertIsDisplayed()
            capture(theme, "attachment-menu")
            androidx.test.espresso.Espresso.pressBack()

            compose.runOnIdle { model.page = Page.Projects }
            compose.onNodeWithText("P-002").assertIsDisplayed()
            compose.onNodeWithText("PG-001").assertIsDisplayed()
            compose.onNodeWithText("P-003").assertDoesNotExist()
            capture(theme, "project-grid")
            compose.runOnIdle { model.openProject("p-1", "project") }
            compose.onNodeWithTag("project-detail-code").assertTextEquals("P-003")
            compose.onNodeWithTag("project-info-tab").performClick()
            compose.onNodeWithText("共享信息").assertIsDisplayed()
            capture(theme, "project-detail")
            compose.onNodeWithContentDescription("返回").performClick()
        }
    }
}
