package com.paico.mobile

import android.graphics.Bitmap
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import java.io.IOException

/** Real Compose host with isolated synthetic messages. See README for single-action selectors. */
class ChatReplyUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    private val model by lazy { ViewModelProvider(compose.activity)[AppModel::class.java] }
    private val posts = mutableListOf<JsonObject>()
    private var account = "first"
    private var rows = listOf<Message>()
    private var fail = 0
    private var reads = 0
    private val time = "2026-01-01T08:01:00Z"
    private fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
    private fun click(value: String) = tag(value).performClick()
    private fun waitFor(condition: () -> Boolean) = compose.waitUntil(10_000, condition)
    private fun shot(scene: String) {
        compose.waitForIdle()
        val host = InstrumentationRegistry.getInstrumentation()
        val bitmap = host.uiAutomation.takeScreenshot()
        host.targetContext.openFileOutput("$scene.png", 0).use {
            check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
        bitmap.recycle()
    }

    private fun open(dark: Boolean = false, attachments: Boolean = false, history: Boolean = false) {
        val fixture = PreviewEndpoint(dark)
        val card = QuestionCard("item-decision", "Review", "", "", emptyList(), version = 9)
        fun line(id: String, zh: String, en: String, user: Boolean = false) =
            Message(if (user) "user" else "assistant", if (dark) en else zh, id, createdAt = time, replyKind = "message")
        rows = listOf(line("q1", "周几安排访谈？", "Which day for the interview?").copy(replyKind = "question", question_card = card)) +
            (if (history) (1..14).map { line("a$it", "备忘 $it", "Note $it") } else emptyList()) +
            listOf(line("u", "下午有空。", "Afternoons work.", true),
                line("p", "我记下了。", "I’ve made a note."),
                line("q2", "预计留多长时间？", "How much time should we allow?").copy(replyKind = "question"))
        val drafts = if (attachments) listOf(Attachment("f", "Notes.txt", "text/plain", 20, "file", "")) else emptyList()
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/bots/bot-1/chat") {
                    val post = requireNotNull(body)
                    posts.add(post)
                    if (fail == 409) {
                        rows = rows.map { if (it.id == "q1") it.copy(card_status = "confirmed") else it }
                        throw ApiFailure(409)
                    }
                    if (fail == 503) throw IOException()
                    val target = rows.find { it.id == post.str("quoted_message_id") }
                    val sent = Message("user", post.str("message"), "sent${posts.size}", createdAt = time,
                        clientMessageId = post.str("client_message_id"), replyKind = "message",
                        quote = target?.let { MessageQuote(it.id, it.role, it.text) })
                    rows = rows.map { if (it == target && it.pendingAnswer) it.copy(card_status = "confirmed") else it } + sent
                    if (fail == 504) throw IOException()
                    return json("session_id" to "s-1", "message_id" to sent.id, "message" to sent.wire())
                }
                if (path == "/api/v1/sessions/s-1/messages")
                    return json("items" to rows.map { it.wire() }, "draft_attachments" to drafts)
                val response = fixture.request(path, method, body)
                if (path == "/api/me") response.asJsonObject.apply {
                    addProperty("user_id", account)
                    addProperty("subject", account)
                }
                if (path == "/api/v1/workspace") {
                    reads++
                    response.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }.apply {
                        add("messages", gson.toJsonTree(rows.map { it.wire() }))
                        add("draft_attachments", gson.toJsonTree(drafts))
                        addProperty("needs_you", rows.any { it.pendingAnswer })
                    }
                }
                return response
            }
        }
        val app = model
        waitFor { !app.loading && !app.busy }
        compose.runOnIdle {
            app.changeLanguage(if (dark) Language.en else Language.zh)
            app.changeAppearance(if (dark) Appearance.dark else Appearance.light)
            app.enterPreview(endpoint)
        }
        waitFor { app.preview && app.signedIn && !app.busy }
        compose.runOnIdle { app.openChat("bot-1", "s-1") }
        waitFor { app.viewedConversation == "s-1" && !app.busy }
        tag("pending-replies").assertIsDisplayed()
    }

    private fun draft(text: String) = tag("composer-input").performTextReplacement(text)
    private fun accepted(count: Int = 1) = waitFor { posts.size == count && !model.outbox.has("s-1") &&
        model.replyDraft("s-1") == null && model.composerText(model.selection).isEmpty() }

    @Test fun ordinaryReplies() {
        open()
        for ((index, id) in listOf("u", "p").withIndex()) {
            tag("chat-history").performScrollToNode(hasTestTag("message-time-$id"))
            val copy = tag("message-copy-$id").getUnclippedBoundsInRoot()
            val reply = tag("message-reply-$id").getUnclippedBoundsInRoot()
            assertTrue(copy.right <= reply.left && (reply.right - reply.left).value >= 47 && (copy.right - copy.left).value >= 47)
            click("message-reply-$id")
            tag("quote-$id").assertIsDisplayed()
            draft("收到")
            click("composer-send")
            accepted(index + 1)
            assertEquals(id, posts.last().str("quoted_message_id"))
            assertFalse(posts.last().has("expected_version"))
            assertEquals(2, rows.count { it.pendingAnswer })
        }
        shot("ordinary")
    }

    @Test fun cycleAndLocate() {
        open(dark = true, history = true)
        click("pending-replies")
        tag("quote-q1").assertIsDisplayed()
        draft("Tuesday")
        click("pending-replies")
        tag("quote-q1").assertIsDisplayed()
        tag("composer-input").assertTextContains("Tuesday")
        shot("draft")
        click("composer-send")
        accepted()
        assertEquals(9L, posts.single()["expected_version"].asLong)
        assertEquals("queue", posts.single().str("delivery"))
        assertEquals(1, rows.count { it.pendingAnswer })
        waitFor { model.book.sessions.first { it.id == "s-1" }.messages.first().card_status == "confirmed" }
        tag("quote-q1").assertIsDisplayed()
        val pill = tag("pending-replies").getUnclippedBoundsInRoot()
        val bubble = tag("message-sent1").getUnclippedBoundsInRoot()
        assertTrue(pill.top >= bubble.bottom || pill.right <= bubble.left)
        shot("sent")
        click("quote-q1")
        waitFor { compose.onAllNodesWithTag("search-message-highlight-q1").fetchSemanticsNodes().isNotEmpty() }
        tag("reply-status-q1").assertTextEquals("Replied")
        shot("jump")
        click("reply-status-q1")
        waitFor { compose.onAllNodesWithTag("search-message-highlight-sent1").fetchSemanticsNodes().isNotEmpty() }
    }

    @Test fun cancelWithAttachment() {
        open(attachments = true)
        click("message-reply-q2")
        draft("30 分钟")
        click("composer-send")
        compose.onNodeWithText("回答仅支持文字", substring = true).assertIsDisplayed()
        shot("attachment")
        click("cancel-reply")
        tag("reply-draft").assertDoesNotExist()
        tag("composer-input").assertTextContains("30 分钟")
        assertTrue(model.hasDrafts("s-1"))
        assertTrue(posts.isEmpty())
    }

    @Test fun retrySameIntent() {
        open(dark = true)
        fail = 503
        click("message-reply-q2")
        draft("An hour")
        click("composer-send")
        waitFor { model.outbox.rows.singleOrNull()?.failed == true }
        assertEquals(1, posts.size)
        assertEquals(2, rows.count { it.pendingAnswer })
        tag("composer-input").assertTextContains("An hour")
        tag("quote-q2").assertIsDisplayed()
        shot("retry")
        fail = 0
        click("local-retry")
        accepted(2)
        assertEquals(posts.first(), posts.last())
        assertFalse(posts.first().has("expected_version"))
        assertEquals(1, rows.count { it.id == "sent2" })
    }

    @Test fun conflictPreservesDraft() {
        open()
        fail = 409
        click("pending-replies")
        draft("周四")
        val before = reads
        click("composer-send")
        waitFor { reads > before && !model.outbox.has("s-1") }
        click("pending-replies")
        tag("composer-input").assertTextContains("周四")
        assertEquals("q1", model.replyDraft("s-1")!!.id)
        click("composer-send")
        compose.waitForIdle()
        assertEquals(1, posts.size)
        shot("conflict")
    }

    @Test fun lostReceipt() {
        open()
        fail = 504
        click("message-reply-q2")
        draft("两小时")
        click("composer-send")
        accepted()
        assertEquals(1, model.book.sessions.first { it.id == "s-1" }.messages.count { it.id == "sent1" })
    }

    @Test fun sessionAndAccount() {
        open(dark = true)
        click("pending-replies")
        draft("Friday")
        compose.runOnIdle { model.openChat("bot-1", "s-2") }
        waitFor { model.viewedConversation == "s-2" }
        tag("reply-draft").assertDoesNotExist()
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        waitFor { model.viewedConversation == "s-1" }
        tag("quote-q1").assertIsDisplayed()
        tag("composer-input").assertTextContains("Friday")
        compose.runOnIdle { account = "second"; model.refresh() }
        waitFor { model.workspace.account?.subject == "second" && !model.busy }
        assertNull(model.replyDraft("s-1"))
        assertTrue(model.composerText(Selection("bot-1", "s-1")).isEmpty())
    }

    @Test fun reconnectRedaction() {
        open()
        compose.runOnIdle {
            rows = rows + Message("user", "周三", "sent", createdAt = time, quote = MessageQuote("q1"))
            model.reconnectRealtime()
        }
        waitFor { model.book.sessions.first { it.id == "s-1" }.messages.last().id == "sent" }
        tag("quote-q1").assertIsNotEnabled()
        compose.onNodeWithText("原文不可用").assertIsDisplayed()
        shot("unavailable")
        assertTrue(posts.isEmpty())
    }

    @Test fun invalidVersionRefresh() {
        open()
        compose.runOnIdle {
            rows = rows.map { if (it.id == "q1") it.copy(question_card = it.question_card!!.copy(version = null)) else it }
            model.refresh()
        }
        waitFor { !model.busy }
        click("pending-replies")
        draft("周五")
        val before = reads
        click("composer-send")
        waitFor { reads > before }
        tag("composer-input").assertTextContains("周五")
        compose.runOnIdle {
            rows = rows.map { if (it.id == "q1") it.copy(question_card = it.question_card!!.copy(version = 10)) else it }
            model.refresh()
        }
        waitFor { !model.busy }
        click("composer-send")
        compose.waitForIdle()
        assertTrue(posts.isEmpty())
        assertNull(model.replyDraft("s-1")!!.version)
    }

    @Test fun ordinaryCannotApprove() {
        open()
        val card = QuestionCard("agent-approval", "权限申请", "", "访问文件", emptyList(),
            task_id = "task", activity_id = "approval", approval_id = "id",
            expires_at = java.time.Instant.now().plusSeconds(240).toString(), operation = "file", target = "workspace")
        compose.runOnIdle {
            rows = rows + Message("assistant", "", "approval", card, createdAt = time)
            model.refresh()
        }
        waitFor { !model.busy }
        tag("approval-allow-approval").assertExists()
        tag("message-reply-approval").assertDoesNotExist()
        draft("同意")
        click("composer-send")
        accepted()
        assertFalse(posts.single().has("quoted_message_id"))
        assertEquals(2, rows.count { it.pendingAnswer })
        assertNull(rows.single { it.id == "approval" }.card_status)
        tag("chat-history").performScrollToNode(hasTestTag("approval-allow-approval"))
        shot("approval")
    }
}
