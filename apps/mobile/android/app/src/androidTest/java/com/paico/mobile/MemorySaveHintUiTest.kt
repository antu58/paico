package com.paico.mobile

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

    @Test fun activityControls() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(english = false).apply { seedActivityControls() }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            for (scene in listOf("idle", "typing", "reply", "stream", "queue", "multi", "decision")) {
                val decision = scene == "decision"
                val id = if (decision) "s-worker-decision" else "controls-$scene"
                compose.runOnIdle {
                    model.changeLanguage(Language.zh)
                    model.changeAppearance(theme)
                    model.page = Page.Bots
                    model.openChat(if (decision) "bot-3" else "secretary", id)
                    if (scene == "stream") preview.emitActivityText()
                    if (scene == "typing") model.updateComposerText(Selection("secretary", id), "按优先级排序")
                }
                compose.waitUntil(8_000) { model.viewedConversation == id && !model.busy }
                compose.onNodeWithTag("runtime-reply").assertDoesNotExist()
                if (scene in listOf("reply", "stream", "multi", "queue")) {
                    compose.onNodeWithTag("stop-$id").assertIsDisplayed()
                    compose.onNodeWithTag("composer-send").assertDoesNotExist()
                }
                if (scene == "idle") compose.onNodeWithTag("composer-send").assertIsNotEnabled()
                if (scene == "typing") {
                    compose.onNodeWithTag("composer-send").assertIsEnabled()
                    compose.onNodeWithTag("composer-queue").assertIsDisplayed()
                }
                if (scene in listOf("reply", "typing", "multi", "queue")) compose.onNodeWithTag("chat-thinking").assertIsDisplayed()
                else compose.onNodeWithTag("chat-thinking").assertDoesNotExist()
                if (scene == "stream") compose.onNodeWithText("接下来会逐项核对发布清单。").assertIsDisplayed()
                if (scene == "queue") {
                    compose.onNodeWithTag("queued-next-queue").assertIsDisplayed()
                }
                if (scene == "queue" || scene == "multi") compose.onNodeWithTag("session-runtime").assertIsDisplayed()
                else if (!decision) compose.onNodeWithTag("session-runtime").assertDoesNotExist()
                if (scene == "multi") {
                    compose.onNodeWithTag("queued-next-multi").assertIsDisplayed()
                    compose.onNodeWithTag("message-next-multi").assertDoesNotExist()
                    val history = compose.onNodeWithTag("chat-history")
                    history.performScrollToIndex(12)
                    fun bounds(tag: String) = compose.onNodeWithTag(tag).fetchSemanticsNode().boundsInRoot
                    val viewport = bounds("chat-history")
                    val anchor = bounds("message-ask-5")
                    captureUxScreenshot("${theme.name}-thinking")
                    compose.onNodeWithTag("runtime-queue").performClick()
                    compose.onNodeWithTag("queued-next-multi").assertDoesNotExist()
                    assertEquals(viewport, bounds("chat-history"))
                    assertEquals(anchor, bounds("message-ask-5"))
                    captureUxScreenshot("${theme.name}-tabs")
                    compose.onNodeWithTag("runtime-device").performClick()
                    assertEquals(viewport, bounds("chat-history"))
                    assertEquals(anchor, bounds("message-ask-5"))
                    compose.onNodeWithTag("stop-work-controls-multi").assertIsDisplayed()
                    captureUxScreenshot("${theme.name}-device")
                    if (compose.onAllNodesWithTag("running-close").fetchSemanticsNodes().isEmpty())
                        compose.onNodeWithTag("runtime-collaboration").performScrollTo().performClick()
                    compose.onNodeWithTag("stop-order-controls-multi").assertIsDisplayed()
                }
                if (decision) {
                    compose.onNodeWithTag("worker-decision-submit").assertIsNotEnabled()
                    compose.onNodeWithTag("worker-decision-option-summary").performClick()
                    compose.onNodeWithTag("worker-decision-submit").assertIsEnabled()
                }
                compose.waitForIdle()
                captureUxScreenshot("${theme.name}-$scene")
                if (scene == "idle") {
                    compose.onNodeWithTag("chat-avatar-default").assertIsDisplayed()
                    val field = compose.onNodeWithTag("composer-input")
                    field.performClick().performTextInput("@")
                    compose.onNodeWithTag("mention-bot-1").assertIsDisplayed()
                    compose.waitForIdle()
                    captureUxScreenshot("$theme-mention")
                    field.performTextInput("开")
                    compose.onNodeWithTag("mention-bot-1").assertDoesNotExist()
                    val dev = compose.onNodeWithTag("mention-bot-2").assertIsDisplayed()
                    captureUxScreenshot("$theme-filter")
                    dev.performClick()
                    field.assertIsFocused().assertTextEquals("@开发助手 ")
                    dev.assertDoesNotExist()
                    captureUxScreenshot("$theme-insert")
                    field.performTextReplacement("@开")
                    compose.onNodeWithTag("mention-bot-2").assertIsDisplayed()
                    field.performTextReplacement("@")
                    compose.onNodeWithTag("mention-bot-2").assertDoesNotExist()
                    field.performTextClearance()
                    compose.runOnIdle { compose.activity.currentFocus?.clearFocus() }
                }
                if (scene == "reply" && compose.onAllNodesWithTag("tablet-member-details").fetchSemanticsNodes().isNotEmpty()) {
                    val tabRing = compose.onNode(hasTestTag("session-ring-$id") and
                        hasAnyAncestor(hasTestTag("session-tab-$id")), useUnmergedTree = true)
                    compose.onNodeWithTag("sidebar-status-slot-$id", useUnmergedTree = true).assertIsDisplayed()
                    tabRing.assertDoesNotExist()
                    compose.onNodeWithTag("tablet-member-details").performClick()
                    if (compose.onAllNodesWithTag("member-list-divider").fetchSemanticsNodes().isEmpty()) {
                        tabRing.assertIsDisplayed()
                        captureUxScreenshot("${theme.name}-folded")
                    }
                    compose.onNodeWithTag("tablet-member-details").performClick()
                    compose.waitForIdle()
                    tabRing.assertDoesNotExist()
                }
                if (scene == "multi") {
                    if (theme == Appearance.dark) {
                        compose.onNodeWithTag("stop-order-controls-multi").performClick()
                        compose.waitUntil(6_000) { model.workspace.collaborations.none { it.id == "order-controls-multi" && it.active } }
                        if (compose.onAllNodesWithTag("running-close").fetchSemanticsNodes().isEmpty())
                            compose.onNodeWithTag("runtime-device").performClick()
                        compose.onNodeWithTag("stop-work-controls-multi").performClick()
                        compose.waitUntil(6_000) { compose.onAllNodesWithTag("runtime-device").fetchSemanticsNodes().isEmpty() }
                    }
                }
                if (decision) {
                    if (theme == Appearance.light) compose.onNodeWithTag("worker-decision-option-summary").performClick()
                    else {
                        compose.onNodeWithTag("worker-decision-input").performTextInput("请保留附件。")
                        compose.onNodeWithTag("worker-decision-submit").performScrollTo().performClick()
                        compose.waitUntil(6000) { compose.onAllNodesWithTag("worker-decision-submit").fetchSemanticsNodes().isEmpty() }
                        compose.onNodeWithText("请保留附件。").assertIsDisplayed()
                        captureUxScreenshot("dark-done")
                        compose.runOnIdle { model.changeAppearance(Appearance.light) }
                        compose.waitForIdle()
                        captureUxScreenshot("light-done")
                    }
                }
            }
        }
    }

    @Test fun timelineAndStopActivities() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(english = false).apply { seedTimeline() }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        for ((theme, appearance) in listOf("light" to Appearance.light, "dark" to Appearance.dark)) {
            compose.runOnIdle {
                model.changeLanguage(if (theme == "light") Language.zh else Language.en)
                model.changeAppearance(appearance)
                if (theme == "dark") preview.seedTimeline(english = true)
                model.page = Page.Bots
                model.openChat("secretary", "preview-timeline")
            }
            compose.waitUntil(10_000) {
                model.viewedConversation == "preview-timeline" && !model.busy &&
                    model.workspace.workers.any { it.session_id == "preview-timeline" && it.active }
            }
            compose.onNodeWithTag("stop-follow-up").assertIsDisplayed()
            compose.runOnIdle {
                repeat(14) { preview.emitMemorySaveStatus("preview-timeline", "saved", count = 1, summary = "已保存长期记忆") }
            }
            compose.onNodeWithText(model.t("已保存 14 条长期记忆", "14 long-term memories saved")).assertIsDisplayed()
            captureUxScreenshot("timeline-active-$theme")
            compose.waitUntil(5_000) { model.memorySaveHintFor("preview-timeline") == null }
            if (theme == "light") {
                compose.runOnIdle {
                    preview.emitMemorySaveStatus("preview-timeline", "rejected", summary = "还没有收到设备的成功回执")
                }
                compose.onNodeWithText("长期记忆未写入：还没有收到设备的成功回执").assertIsDisplayed()
                captureUxScreenshot("timeline-rejected-light")
                compose.runOnIdle { preview.emitMemorySaveStatus("preview-timeline", "idle") }
            }
            compose.onNodeWithTag("stop-follow-up").performClick()
            compose.waitUntil(6_000) { compose.onAllNodesWithTag("stop-follow-up").fetchSemanticsNodes().isEmpty() }
            compose.onNodeWithTag("runtime-device").performClick()
            compose.onNodeWithTag("stop-timeline-running").performClick()
            compose.waitUntil(8_000) {
                val chat = model.book.sessions.single { it.id == "preview-timeline" }
                chat.runtimeActivity?.running == false && chat.messages.mapNotNull { it.task_card?.status } == listOf("succeeded", "canceled")
            }
            compose.onNodeWithTag("session-runtime").assertDoesNotExist()
            compose.waitForIdle()
            captureUxScreenshot("timeline-idle-$theme")
        }
    }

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
            compose.onNodeWithText("已保存 2 条长期记忆").assertIsDisplayed()
            compose.onNodeWithContentDescription("已保存 2 条长期记忆：新增：长期规则；更正：旧偏好").assertIsDisplayed()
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

        // Switching back must not resurrect an old status.
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        compose.onNodeWithTag("memory-save-hint").assertDoesNotExist()

        // Saved copy in English + idle cleanup
        compose.runOnIdle {
            preview.emitMemorySaveStatus("s-1", status = "saved", changed = true, count = 1, summary = "Long-term preference")
        }
        compose.waitUntil(5_000) {
            compose.onAllNodesWithText("1 long-term memory saved").fetchSemanticsNodes().isNotEmpty()
        }
        compose.onNodeWithContentDescription("1 long-term memory saved: Long-term preference").assertIsDisplayed()
        compose.runOnIdle { preview.emitMemorySaveStatus("s-1", status = "idle", changed = false) }
        compose.waitUntil(5_000) {
            compose.onAllNodesWithTag("memory-save-hint").fetchSemanticsNodes().isEmpty()
        }
    }
}
