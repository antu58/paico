package com.skiff.mobile

import android.view.WindowInsets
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
 * Visual and behavioral acceptance suite for transient session-scoped memory save hints
 * across phone and tablet viewports in both light and dark themes.
 */
@RunWith(AndroidJUnit4::class)
class MemorySaveHintUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun captureAndVerifyMemorySaveHintsInLightAndDark() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }

        val preview = PreviewEndpoint(english = false)
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }

        fun shot(theme: String, scene: String) {
            compose.runOnIdle { compose.activity.window.insetsController?.hide(WindowInsets.Type.ime()) }
            compose.waitForIdle()
            Thread.sleep(220)
            captureUxScreenshot("memory-hint-$theme-$scene")
        }

        // Open s-1 (clean chat) and verify normal UI has no memory hint by default.
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.changeAppearance(Appearance.light)
            model.page = Page.Bots
            model.openChat("bot-1", "s-1")
        }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        if (wide) {
            compose.onNodeWithTag("session-tab-bar").assertIsDisplayed()
        } else {
            compose.onNodeWithTag("primary-bottom-nav").assertDoesNotExist()
        }
        compose.onNodeWithTag("memory-save-hint").assertDoesNotExist()

        for ((theme, appearance) in listOf("light" to Appearance.light, "dark" to Appearance.dark)) {
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(appearance)
                model.openChat("bot-1", "s-1")
            }
            compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }

            // 1. Saving state in s-1 (coexists cleanly with running bookmark; never blocks input or adds bell dot)
            compose.runOnIdle {
                preview.emitMemorySaveStatus("s-1", status = "saving", changed = false)
            }
            compose.waitUntil(5_000) {
                compose.onAllNodesWithTag("memory-save-hint-saving", useUnmergedTree = true)
                    .fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNodeWithTag("memory-save-hint").assertIsDisplayed()
            compose.onNodeWithText("正在保存记忆…").assertIsDisplayed()
            compose.onNodeWithTag("composer-input").assertIsEnabled()
            compose.onNodeWithTag("notification-pending-dot").assertDoesNotExist()
            assertFalse(model.notificationCenter.hasPending)
            assertTrue(model.notificationCenter.toasts.isEmpty())
            shot(theme, "saving")

            // 2. Saved state in s-1 (retains summary for accessibility, auto-clears after 3s)
            compose.runOnIdle {
                preview.emitMemorySaveStatus(
                    sessionId = "s-1",
                    status = "saved",
                    changed = true,
                    count = 2,
                    summary = "新增：长期规则；更正：旧偏好"
                )
            }
            compose.waitUntil(5_000) {
                compose.onAllNodesWithTag("memory-save-hint-saved", useUnmergedTree = true)
                    .fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNodeWithTag("memory-save-hint").assertIsDisplayed()
            compose.onNodeWithText("已保存记忆").assertIsDisplayed()
            compose.onNodeWithContentDescription("已保存记忆：新增：长期规则；更正：旧偏好").assertIsDisplayed()
            compose.onNodeWithTag("notification-pending-dot").assertDoesNotExist()
            shot(theme, "saved")

            // Verify auto-clear after 3s on light pass.
            if (appearance == Appearance.light) {
                compose.waitUntil(6_000) {
                    compose.onAllNodesWithTag("memory-save-hint").fetchSemanticsNodes().isEmpty()
                }
            } else {
                compose.runOnIdle {
                    preview.emitMemorySaveStatus("s-1", status = "idle", changed = false)
                }
                compose.waitUntil(5_000) {
                    compose.onAllNodesWithTag("memory-save-hint").fetchSemanticsNodes().isEmpty()
                }
            }
        }

        // 3. Cross-session isolation + English copy + non-blocking input check
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
            model.openChat("bot-1", "s-1")
            preview.emitMemorySaveStatus("s-1", status = "saving", changed = false)
        }
        compose.waitUntil(5_000) {
            compose.onAllNodesWithText("Saving memory…").fetchSemanticsNodes().isNotEmpty()
        }
        compose.onNodeWithTag("composer-input").performTextInput("Still editable while saving")
        compose.onNodeWithTag("composer-send").assertIsEnabled()

        // Switch to s-2 -> s-1's hint must not leak into s-2.
        compose.runOnIdle { model.openChat("bot-1", "s-2") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-2" && !model.busy }
        compose.onNodeWithTag("memory-save-hint").assertDoesNotExist()

        // Switch back to s-1 -> s-1's hint is still active until idle.
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        compose.onNodeWithText("Saving memory…").assertIsDisplayed()

        // Saved copy in English + idle cleanup
        compose.runOnIdle {
            preview.emitMemorySaveStatus("s-1", status = "saved", changed = true, count = 1, summary = "Long-term preference")
        }
        compose.waitUntil(5_000) {
            compose.onAllNodesWithText("Memory saved").fetchSemanticsNodes().isNotEmpty()
        }
        compose.onNodeWithContentDescription("Memory saved: Long-term preference").assertIsDisplayed()
        compose.runOnIdle { preview.emitMemorySaveStatus("s-1", status = "idle", changed = false) }
        compose.waitUntil(5_000) {
            compose.onAllNodesWithTag("memory-save-hint").fetchSemanticsNodes().isEmpty()
        }
    }
}
