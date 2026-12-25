package com.paico.mobile

import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class SessionTitleUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = exercise(false)
    @Test fun darkEnglish() = exercise(true)

    private fun exercise(english: Boolean) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val fixture = PreviewEndpoint(english)
        val pause = CompletableDeferred<Unit>()
        var title = if (english) "Mobile planning" else "移动端规划"
        val proposed = if (english) "Release plans" else "发布计划"
        var saves = 0
        var calls = 0
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.contains("/topics?")) {
                    val bot = path.split('/')[4]
                    val main = Conversation("main-$bot", bot, userId = "preview", isMain = true)
                    val items = if (bot == "bot-1" && path.contains("status=active")) listOf(
                        Conversation("s-1", bot, title, userId = "preview", isMain = false, topicStatus = "active"),
                        Conversation("s-2", bot, if (english) "Requirements review" else "需求确认",
                            userId = "preview", isMain = false, topicStatus = "active")
                    ) else emptyList()
                    return json("main_session" to main.wire(), "items" to items.map { it.wire() }, "has_more" to false)
                }
                if (path == "/api/v1/sessions/s-1/title/generate") {
                    if (++calls == 1) pause.await()
                    return json("title" to proposed)
                }
                if (path == "/api/v1/sessions/s-1/state") {
                    saves++
                    title = checkNotNull(body).str("title")
                    return json("id" to "s-1", "bot_id" to "bot-1", "title" to title)
                }
                return fixture.request(path, method, body).also { result ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        val rows = result.asJsonObject.getAsJsonArray("sessions")
                        rows.asList().removeIf { it.asJsonObject.str("id") !in setOf("s-1", "s-2", "s-3", "s-4") }
                        result.asJsonObject.rows("sessions").filter { it.str("id") in setOf("s-1", "s-2") }.forEach {
                            it.addProperty("is_main", false)
                            it.addProperty("topic_status", "active")
                            if (it.str("id") == "s-1") {
                                it.addProperty("title", title)
                                it.remove("connector_kind")
                                it.remove("connector_id")
                                it.remove("external_chat_id")
                            }
                        }
                    }
                }
            }
        }
        fun tag(name: String) = compose.onNodeWithTag("session-title-$name")
        fun shot(name: String) {
            compose.waitForIdle()
            captureUxScreenshot("session-title-${if (english) "en" else "zh"}-$name")
        }
        fun session() = model.book.sessions.first { it.id == "s-1" }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(if (english) Language.en else Language.zh)
            model.changeAppearance(if (english) Appearance.dark else Appearance.light)
            model.enterPreview(endpoint)
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        if (compose.onAllNodesWithTag("member-list").fetchSemanticsNodes().isNotEmpty()) {
            val selected = compose.runOnIdle { model.selection }
            compose.waitUntil(5_000) { model.memberShortcuts("bot-1").isNotEmpty() }
            compose.onNodeWithTag("member-list").performScrollToNode(hasTestTag("conversation-row-s-1"))
            compose.onNodeWithTag("conversation-row-s-1").performTouchInput { longClick() }
            tag("input").assertTextContains(title)
            tag("cancel").performClick()
            compose.runOnIdle { assertEquals(selected, model.selection) }
        }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        if (english && compose.onAllNodesWithTag("session-tab-bar").fetchSemanticsNodes().isEmpty()) {
            shot("header")
            fun header(text: String): TextLayoutResult {
                val layouts = mutableListOf<TextLayoutResult>()
                compose.onNode(hasText(text) and hasAnyAncestor(hasTestTag("page-top-bar")), useUnmergedTree = true)
                    .assertIsDisplayed().performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
                return layouts.single()
            }
            compose.onNodeWithTag("session-tab-s-1").assertIsSelected()
            assertTrue(header("Coordinator").getLineEnd(0, visibleEnd = true) > 0)
        }
        compose.onNodeWithTag("composer-input").performTextReplacement("draft")
        val messages = compose.runOnIdle { session().messages }
        tag("menu").assertDoesNotExist()
        compose.openChatHistory(if (english) "Details" else "详情")
        compose.onNodeWithTag("session-actions-s-1").performScrollTo().performClick()
        tag("edit-s-1").performClick()
        val input = tag("input")
        input.assertIsDisplayed().assertTextContains(title)
        tag("save").assertIsNotEnabled()
        shot("edit")
        input.performTextReplacement("👩🏽‍💻".repeat(16))
        tag("save").assertIsNotEnabled()
        input.performTextReplacement("draft")
        input.performImeAction()
        assertEquals(0, saves)
        tag("generate").performClick()
        tag("save").assertIsNotEnabled()
        shot("generating")
        tag("stop").performClick()
        tag("generate").performClick()
        input.assertTextContains(proposed)
        shot("candidate")
        tag("undo").performClick()
        input.assertTextContains("draft")
        tag("generate").performClick()
        input.performTextReplacement("$proposed 2")
        compose.runOnIdle { title = if (english) "Other plan" else "其他计划"; model.refresh() }
        compose.waitUntil(10_000) { session().title == title && !model.busy }
        tag("overwrite").assertIsDisplayed()
        input.assertTextContains("$proposed 2")
        shot("conflict")
        assertEquals(0, saves)
        tag("overwrite").performClick()
        compose.waitUntil(10_000) { session().title == "$proposed 2" }
        assertEquals(1, saves)
        compose.onNodeWithTag("session-actions-s-2").performScrollTo().performClick()
        tag("edit-s-2").performClick()
        input.assertTextContains(if (english) "Requirements review" else "需求确认")
        tag("cancel").performClick()
        compose.closeChatMemberDetails(if (english) "Close" else "收起")
        compose.onNodeWithTag("composer-input").assertTextContains("draft")
        compose.runOnIdle {
            assertEquals("s-1", model.selection.conversation)
            assertEquals(messages, session().messages)
            assertEquals(1, saves)
        }
    }
}
