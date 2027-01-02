package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class BotCollaborationUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = exercise(false, Appearance.light)
    @Test fun darkChinese() = exercise(false, Appearance.dark)
    @Test fun lightEnglish() = exercise(true, Appearance.light)
    @Test fun darkEnglish() = exercise(true, Appearance.dark)

    private fun exercise(en: Boolean, appearance: Appearance) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(en)
        val language = if (en) Language.en else Language.zh
        fun t(zh: String, english: String) = if (en) english else zh
        val request = t("整理设计稿", "Review the design")
        val progress = t("正在核对附件。", "Checking the attachments.")
        val receipt = t("附件核对完成。", "Attachment review complete.")
        val inquiry = t("设备进展如何？", "How is the device task going?")
        val answer = t("设备正在核对附件。", "The device is checking the attachments.")
        val c = BotCollaboration("c", request, "queued", "bot-2", "s-1", "s-5", progress_note = progress)
        var status = "queued"
        var workerDone = false
        var expectReply = true
        var asked: Message? = null
        var fullReads = 0
        fun collaboration() = c.copy(status = status, result_summary = if (status == "completed") receipt else "", expect_reply = expectReply)
        val decisionTitle = t("核对资料目录", "Review the folder")
        fun messages() = buildList {
            add(json("id" to "local-card", "role" to "assistant", "content" to "",
                "card_status" to if (workerDone) "confirmed" else null, "question_card" to json(
                    "kind" to "worker-decision", "title" to decisionTitle, "worker_decision" to json(
                        "worker_id" to "w", "question_id" to "review", "kind" to "decision", "title" to decisionTitle, "summary" to ""))))
            add(json("id" to "card", "role" to "assistant", "content" to "", "question_card" to json("kind" to "bot-collaboration", "collaboration" to collaboration())))
            asked?.let {
                add(it.wire())
                add(json("id" to "answer", "role" to "assistant", "content" to answer))
            }
            if (workerDone) add(json("id" to "receipt", "role" to "assistant", "content" to receipt))
        }
        fun workers() = listOf(
            Worker("w", "bot-1", request, if (workerDone) "succeeded" else "running", "demo-mac", "codex", session_id = "s-1"),
            Worker("other", "bot-2", request, if (workerDone) "succeeded" else "queued", "demo-mac", "codex", session_id = "s-5"))
        fun sessions() = listOf(
            json("id" to "s-1", "bot_id" to "bot-1", "title" to request, "status" to if (workerDone) "idle" else "running",
                "needs_you" to (expectReply && status == "waiting_user"), "messages" to messages()),
            json("id" to "s-5", "bot_id" to "bot-2", "user_id" to "preview", "is_main" to false, "topic_status" to "active", "source_bot_id" to "bot-1", "collaboration_id" to "c", "title" to request,
                "status" to if (workerDone) "idle" else "running", "needs_you" to (status == "waiting_user"),
                "last_message_at" to java.time.Instant.now().toString()))
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                return when {
                    path.startsWith("/api/v1/bots/bot-2/topics?") -> json(
                        "main_session" to Conversation("main", "bot-2", userId = "preview", isMain = true).wire(),
                        "items" to listOf(sessions().last()), "has_more" to false)
                    path.substringBefore('?') == "/api/v1/workspace" -> preview.request(path, method, body).asJsonObject.apply {
                        fullReads++
                        addProperty("cursor", "c1")
                        add("sessions", gson.toJsonTree(sessions()))
                        add("workers", gson.toJsonTree(workers()))
                        add("collaborations", gson.toJsonTree(listOf(collaboration())))
                    }
                    path.startsWith("/api/v1/workspace/delta?") -> json("cursor" to "c2", "sessions" to sessions(), "workers" to workers(),
                        "session_ids" to listOf("s-1", "s-5"), "collaborations" to listOf(collaboration()))
                    path.substringBefore('?') == "/api/v1/sessions/s-1/messages" -> json("items" to messages())
                    path == "/api/v1/bots/bot-1/chat" && method == "POST" -> {
                        assertEquals("s-1", body?.str("session_id")); assertEquals(inquiry, body?.str("message")); assertFalse(workerDone)
                        val sent = Message("user", inquiry, "ask", clientMessageId = requireNotNull(body).str("client_message_id"))
                        asked = sent
                        json("session_id" to "s-1", "message_id" to sent.id, "message" to sent.wire(), "text" to answer)
                    }
                    path == "/api/v1/collaborations/c/cancel" && method == "POST" -> { status = "canceled"; json("id" to "c") }
                    else -> preview.request(path, method, body)
                }
            }
        }
        compose.waitUntil(10000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10000) { model.viewedConversation == "s-1" && !model.busy }
        val prefix = "bot-collaboration-${appearance.name}-${language.name}"
        fun capture(stage: String) {
            val automation = InstrumentationRegistry.getInstrumentation().uiAutomation
            compose.waitUntil(10_000) {
                automation.rootInActiveWindow?.packageName == compose.activity.packageName
            }
            captureUxScreenshot("$prefix-$stage")
        }
        for (stage in listOf("queued", "completed", "failed", "canceled", "running", "waiting_user")) {
            compose.runOnIdle { status = stage; model.refresh() }
            compose.waitUntil(10000) { !model.busy && model.workspace.collaborations.single().status == stage }
            compose.onNodeWithTag("activity-toggle-c").assertIsDisplayed()
            compose.onNodeWithTag("activity-toggle-c").assertTextContains(t("发给", "To"), substring = true)
            capture(stage)
        }
        val attention = compose.onNodeWithTag("attention-bookmark")
        attention.assertDoesNotExist()
        compose.onNodeWithText(decisionTitle).performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("activity-toggle-c").performScrollTo().performClick()
        compose.onNodeWithTag("collaboration-c").performScrollTo().performClick()
        compose.waitUntil(10000) { model.viewedConversation == "s-5" && !model.busy }
        assertEquals("bot-1", model.book.sessions.single { it.id == "s-5" }.sourceBotId)
        compose.openChatHistory()
        val source = model.memberName(model.workspace.bots.first { it.id == "bot-1" })
        compose.waitUntil(10_000) { model.topics.rows("bot-2").any { it.id == "s-5" } }
        compose.activitySession("s-5").assert(hasStateDescription(t("来自 $source", "From $source")))
        capture("source")
        compose.closeChatPanel()
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10000) { model.viewedConversation == "s-1" && !model.busy }
        compose.runOnIdle { status = "queued"; model.refresh() }
        compose.waitUntil(10000) { !model.busy }
        compose.onNodeWithTag("chat-activity").performClick()
        compose.onNodeWithTag("device-demo-mac").assertIsDisplayed()
        compose.onNodeWithText(t("1 台设备在工作", "1 device at work")).assertIsDisplayed()
        capture("bookmark")
        androidx.test.espresso.Espresso.pressBack()
        compose.onNodeWithTag("pai-header").performClick()
        compose.onNodeWithTag("running-collaboration-c").performClick()
        compose.onNodeWithTag("running-message-c").performClick()
        if (!compose.onNodeWithTag("collaboration-c").isDisplayed())
            compose.onNodeWithTag("activity-toggle-c").assertIsDisplayed().performClick()
        compose.onNodeWithTag("collaboration-c").performScrollTo().performClick()
        compose.waitUntil(10000) { model.viewedConversation == "s-5" && !model.busy }
        compose.runOnIdle { status = "waiting_user"; model.openChat("bot-1", "s-1"); model.refresh() }
        compose.waitUntil(10000) { !model.busy && model.viewedConversation == "s-1" && model.workspace.collaborations.single().status == "waiting_user" }
        val input = compose.onNodeWithTag("composer-input")
        input.performTextInput(inquiry)
        compose.runOnIdle { model.openChat("bot-2", "s-5") }
        compose.waitUntil(10000) { model.viewedConversation == "s-5" }
        val otherDraft = t("留给另一个会话", "Draft for the other conversation")
        input.performTextInput(otherDraft)
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10000) { model.viewedConversation == "s-1" }
        input.assertTextContains(inquiry)
        compose.onNodeWithTag("composer-send").assertIsEnabled().performClick()
        compose.waitUntil(10000) { asked != null && !model.busy && model.book.sessions.single { it.id == "s-1"}.messages.any { it.text == answer} }
        attention.assertDoesNotExist()
        compose.runOnIdle { status = "completed"; workerDone = true; model.refresh() }
        compose.waitUntil(10000) { !model.busy && model.book.sessions.single { it.id == "s-1"}.messages.last().text == receipt }
        assertEquals("s-1", model.viewedConversation)
        attention.assertDoesNotExist()
        compose.runOnIdle { model.openChat("bot-2", "s-5") }
        compose.waitUntil(10000) { model.viewedConversation == "s-5" }
        input.assertTextContains(otherDraft)
        compose.runOnIdle { expectReply = false; status = "waiting_user"; model.openChat("bot-1", "s-1"); model.refresh() }
        compose.waitUntil(10000) { !model.busy && model.viewedConversation == "s-1" && !model.workspace.collaborations.single().expect_reply }
        compose.onNodeWithTag("chat-history").performScrollToNode(hasTestTag("activity-toggle-c"))
        compose.onNodeWithTag("activity-toggle-c").assertIsDisplayed()
        attention.assertDoesNotExist()
        compose.onNodeWithTag("local-failed").assertDoesNotExist()
        compose.onAllNodesWithText(inquiry, useUnmergedTree = true).assertCountEquals(1)
        capture("one-way")
        assertEquals(1, fullReads)
    }
}
