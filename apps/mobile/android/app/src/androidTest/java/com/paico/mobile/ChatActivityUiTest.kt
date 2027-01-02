package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class ChatActivityUiTest {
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
                val header = compose.onNodeWithTag("pai-header").assertTouchTarget()
                val activity = compose.onNodeWithTag("chat-activity")
                if (scene != "multi") activity.assertDoesNotExist()
                if (scene == "idle") {
                    header.performClick()
                    compose.onNodeWithTag("chat-panel-Sessions").assertIsSelected()
                    compose.activitySession(id).assertIsSelected()
                    compose.closeChatPanel()
                }
                if (scene in listOf("reply", "stream", "multi", "queue")) {
                    compose.onNodeWithTag("stop-$id").assertIsDisplayed()
                    compose.onNodeWithTag("composer-send").assertDoesNotExist()
                }
                if (scene == "idle") compose.onNodeWithTag("composer-send").assertIsNotEnabled()
                if (scene == "typing") {
                    compose.onNodeWithTag("composer-send").assertIsEnabled()
                    compose.onNodeWithTag("composer-queue").assertIsDisplayed()
                }
                if (scene == "multi" && theme == Appearance.dark)
                    compose.onNodeWithTag("chat-history").performScrollToNode(hasTestTag("chat-thinking"))
                if (scene in listOf("reply", "typing", "multi", "queue")) compose.onNodeWithTag("chat-thinking").assertIsDisplayed()
                else compose.onNodeWithTag("chat-thinking").assertDoesNotExist()
                if (scene == "stream") compose.onNodeWithText("接下来会逐项核对发布清单。").assertIsDisplayed()
                if (scene == "queue") {
                    compose.onNodeWithTag("queued-next-queue").assertIsDisplayed()
                    compose.onNodeWithTag("runtime-queue").assertDoesNotExist()
                }
                if (scene == "queue" || scene == "multi") compose.onNodeWithTag("session-runtime").assertIsDisplayed()
                else if (!decision) compose.onNodeWithTag("session-runtime").assertDoesNotExist()
                if (scene == "multi") {
                    compose.onNodeWithTag("queued-next-multi").assertIsDisplayed()
                    compose.onNodeWithTag("message-next-multi").assertDoesNotExist()
                    val history = compose.onNodeWithTag("chat-history")
                    fun bounds(tag: String) = compose.onNodeWithTag(tag).fetchSemanticsNode().boundsInRoot
                    history.performScrollToIndex(0)
                    assertTrue(bounds("message-ask-11").top >= bounds("chat-activity").bottom)
                    history.performScrollToIndex(12)
                    captureUxScreenshot("${theme.name}-thinking")
                    compose.onNodeWithTag("runtime-queue").assertTextContains("4", substring = true).performClick()
                    val viewport = bounds("chat-history")
                    val anchor = bounds("message-ask-5")

                    compose.onNodeWithTag("queued-next-multi").assertDoesNotExist()
                    val pill = activity.assertTouchTarget().assertTextEquals("进行中").fetchSemanticsNode().boundsInRoot
                    assertEquals(viewport.center.x, pill.center.x, 1f)
                    assertTrue(pill.top >= bounds("pai-header").bottom - 1f)
                    header.performClick()
                    compose.onNodeWithTag("chat-panel-Running").assertIsSelected()
                    compose.onNodeWithTag("stop-device-demo-mac").assertIsDisplayed()
                    compose.onNodeWithTag("stop-activity-order-controls-multi").assertIsDisplayed()
                    captureUxScreenshot("${theme.name}-running")
                    compose.onNodeWithTag("chat-panel-Tasks").performClick().assertIsSelected()
                    compose.onNodeWithTag("structured-task-controls-current").assertIsDisplayed()
                    compose.waitUntil(6_000) { compose.onAllNodesWithTag("structured-task-controls-complete").fetchSemanticsNodes().isNotEmpty() }
                    compose.onNodeWithTag("structured-task-controls-other").assertDoesNotExist()
                    compose.closeChatPanel()
                    assertEquals(viewport, bounds("chat-history"))
                    assertEquals(anchor, bounds("message-ask-5"))
                    activity.performClick()
                    compose.onNodeWithTag("chat-panel-Running").assertIsSelected()
                    compose.onNodeWithTag("running-collaboration-order-controls-multi").performClick()
                    compose.onNodeWithTag("running-message-order-controls-multi").assertIsDisplayed()
                    compose.onNodeWithTag("stop-activity-order-controls-multi").performClick()
                    compose.onNodeWithTag("cancel-activity-stop").performClick()
                    assertTrue(model.workspace.collaborations.any { it.id == "order-controls-multi" && it.active })
                }
                if (decision) {
                    compose.onNodeWithTag("worker-decision-submit").assertIsNotEnabled()
                    compose.onNodeWithTag("worker-decision-option-summary").performClick()
                    compose.onNodeWithTag("worker-decision-submit").assertIsEnabled()
                }
                compose.waitForIdle()
                captureUxScreenshot("${theme.name}-$scene")
                if (scene == "idle") {
                    compose.onNodeWithTag("chat-avatar-default").assertDoesNotExist()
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
                if (scene == "queue" && compose.onAllNodesWithTag("tablet-member-details").fetchSemanticsNodes().isNotEmpty()) {
                    compose.onNodeWithTag("chat-activity").assertDoesNotExist()
                    compose.onNodeWithTag("tablet-member-details").performClick()
                    compose.onNodeWithTag("member-list").assertIsDisplayed()
                    compose.assertWideMemberDetails()
                    compose.closeChatMemberDetails(if (model.display.english()) "Close" else "收起")
                    compose.waitForIdle()
                    compose.onNodeWithTag("chat-activity").assertDoesNotExist()
                }
                if (scene == "multi") {
                    if (theme == Appearance.dark) {
                        compose.onNodeWithTag("stop-activity-order-controls-multi").performClick()
                        compose.onNodeWithTag("confirm-activity-stop").performClick()
                        compose.waitUntil(6_000) { model.workspace.collaborations.none { it.id == "order-controls-multi" && it.active } }
                        compose.onNodeWithTag("stop-device-demo-mac").performClick()
                        compose.onNodeWithTag("confirm-activity-stop").performClick()
                        compose.waitUntil(6_000) { compose.onAllNodesWithTag("chat-activity").fetchSemanticsNodes().isEmpty() }
                        compose.onNodeWithTag("chat-panel-Running").assertIsSelected()
                    }
                    compose.closeChatPanel()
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
            captureUxScreenshot("timeline-active-$theme")
            compose.onNodeWithTag("stop-follow-up").performClick()
            compose.waitUntil(6_000) { compose.onAllNodesWithTag("stop-follow-up").fetchSemanticsNodes().isEmpty() }
            compose.onNodeWithTag("chat-activity").performClick()
            compose.onNodeWithTag("stop-device-demo-mac").performClick()
            compose.onNodeWithTag("confirm-activity-stop").performClick()
            compose.closeChatPanel()
            compose.waitUntil(8_000) {
                val chat = model.book.sessions.single { it.id == "preview-timeline" }
                chat.runtimeActivity?.running == false && chat.messages.mapNotNull { it.task_card?.status } == listOf("succeeded", "canceled")
            }
            compose.onNodeWithTag("session-runtime").assertDoesNotExist()
            compose.waitForIdle()
            captureUxScreenshot("timeline-idle-$theme")
        }
    }
}
