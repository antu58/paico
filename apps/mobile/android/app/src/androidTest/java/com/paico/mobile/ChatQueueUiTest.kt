package com.paico.mobile

import android.view.WindowInsets
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class ChatQueueUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)
    @Test fun darkChinese() = verify(Language.zh, Appearance.dark)
    @Test fun lightEnglish() = verify(Language.en, Appearance.light)

    private fun verify(language: Language, appearance: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val english = language == Language.en
        fun t(zh: String, en: String) = if (english) en else zh
        val prefix = "chat-queue-${appearance.name}-${language.name}"
        val preview = PreviewEndpoint(english, chatDelayMillis = 120_000)
        val input = compose.onNodeWithTag("composer-input")
        val stop = compose.onNodeWithTag("composer-stop")
        val send = compose.onNodeWithTag("composer-send")
        val interrupt = compose.onNodeWithTag("composer-interrupt")
        val history = compose.onNodeWithTag("chat-history")
        fun session() = model.book.sessions.single { it.id == "s-3" }
        fun shot(name: String) {
            compose.runOnIdle { compose.activity.window.insetsController?.hide(WindowInsets.Type.ime()) }
            compose.waitForIdle()
            captureUxScreenshot("$prefix-$name")
        }
        fun submit(text: String) {
            input.performTextInput(text)
            send.assertIsEnabled().performClick()
        }
        fun messageId(text: String) = session().messages.single { it.role == "user" && it.text == text }.id
        val first = t("请整理这份设计方案", "Review this design")
        val canceled = t("这条先取消", "Cancel this message")
        val jump = t("先给出简短结论", "Start with a short conclusion")
        val direct = t("现在调整方向", "Change direction now")

        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-3") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-3" && !model.busy }

        // The existing device tasks are still running, but there is no chat turn.
        assertEquals("running", session().status)
        assertNull(session().activeTurnId)
        stop.assertDoesNotExist()
        compose.onNodeWithTag("chat-activity").assertIsDisplayed()
        submit(first)
        compose.waitUntil(10_000) { session().activeTurnId != null }
        val firstTurn = requireNotNull(session().activeTurnId)
        stop.assertDoesNotExist()
        input.performTextInput(canceled)
        send.assertIsEnabled()
        interrupt.assertDoesNotExist()
        compose.onNodeWithContentDescription(t("添加附件", "Add attachments")).assertIsEnabled()
        shot("generating")
        compose.onNodeWithTag("composer-queue").performClick()
        compose.waitUntil(10_000) { session().messages.any { it.text == canceled && it.status == "queued" } }
        compose.onNodeWithTag("runtime-queue").assertDoesNotExist()
        compose.onNodeWithTag("queue-more-${messageId(canceled)}").assertIsDisplayed()
        // Simulate another device adding two drafts while generation continues.
        // Remove one through the real composer, send the other with the queue item.
        compose.runOnIdle {
            runBlocking {
                preview.uploadAttachment("bot-1", "s-3", "demo-mac", "brief.txt", "text/plain", "Brief".toByteArray(), "brief")
                preview.uploadAttachment("bot-1", "s-3", "demo-mac", "discard.txt", "text/plain", "Discard".toByteArray(), "discard")
            }
            model.refresh()
        }
        compose.waitUntil(10_000) { model.drafts("s-3").size == 2 && !model.busy }
        compose.onNodeWithContentDescription(t("移除附件 discard.txt", "Remove attachment discard.txt"))
            .assertIsEnabled().performClick()
        compose.waitUntil(10_000) { model.drafts("s-3").size == 1 }
        input.performTextInput(jump)
        compose.onNodeWithTag("composer-queue").performClick()
        compose.waitUntil(10_000) { session().messages.any { it.text == jump && it.status == "queued" } }
        val canceledId = messageId(canceled)
        val jumpId = messageId(jump)
        assertEquals("brief.txt", session().messages.single { it.id == jumpId }.attachments.single().filename)
        assertTrue(model.drafts("s-3").isEmpty())
        compose.onNodeWithTag("message-$jumpId").assertDoesNotExist()
        compose.onNodeWithTag("queue-more-$jumpId").performClick()
        compose.onNodeWithTag("queue-send-now-$jumpId").assertIsDisplayed().assertTextEquals(t("引导", "Steer"))
        compose.onNodeWithTag("queue-cancel-$jumpId").assertIsDisplayed().assertTextEquals(t("撤回", "Withdraw"))
        shot("queued")

        compose.onNodeWithTag("message-$canceledId").assertDoesNotExist()
        input.performTextInput("Beta")
        compose.onNodeWithTag("queue-more-$canceledId").performClick()
        compose.onNodeWithTag("queue-cancel-$canceledId").assertIsEnabled().performClick()
        compose.waitUntil(10_000) { session().messages.none { it.id == canceledId } }
        compose.onNodeWithTag("message-$jumpId").assertDoesNotExist()
        input.assertTextContains("$canceled\nBeta")
        input.performTextClearance()
        compose.onNodeWithTag("queue-more-$jumpId").performClick()
        compose.onNodeWithTag("queue-send-now-$jumpId").performClick()
        compose.waitUntil(10_000) {
            session().activeTurnId != null && session().activeTurnId != firstTurn &&
                session().messages.any { it.id == jumpId && it.status == "sending" } &&
                session().messages.any { it.interrupted && it.turnId == firstTurn }
        }
        // The original 409 must not restore the accepted old draft or mark it failed.
        assertTrue(session().messages.none { it.status == "failed" })
        assertEquals(1, session().messages.count { it.id == jumpId })
        input.assertTextContains(t("发消息", "Message"))
        val secondTurn = requireNotNull(session().activeTurnId)
        input.performTextInput(direct)
        send.assertIsEnabled().performClick()
        compose.waitUntil(10_000) { session().activeTurnId != null && session().activeTurnId != secondTurn &&
            session().messages.any { it.text == direct && it.status == "sending" } }
        val active = requireNotNull(session().activeTurnId)
        shot("steered")
        compose.onNodeWithTag("stop-$active").assertIsEnabled().performClick()
        compose.waitUntil(10_000) { session().activeTurnId == null &&
            session().messages.count { it.interrupted } == 3 }
        stop.assertDoesNotExist()

        val stopped = session().messages.last { it.interrupted }
        assertTrue(stopped.text.isNotBlank())
        history.performScrollToKey(stopped.id)
        compose.onNodeWithTag("stopped-${stopped.id}").assertIsDisplayed()
        compose.onNodeWithTag("chat-activity").assertIsDisplayed()
        assertEquals("running", session().status)
        assertTrue(model.workspace.workers.any { it.session_id == "s-3" && it.active })
        shot("stopped")
    }
}
