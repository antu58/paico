package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.Density
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class MemoryUpdateUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun conversationPills() = conversation(longHistory = false)
    @Test fun contextPosition() = conversation(longHistory = true)

    private fun conversation(longHistory: Boolean) {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val fixture = PreviewEndpoint(false)
        var dark by mutableStateOf(false)
        var scale by mutableFloatStateOf(1f)
        var update: JsonObject? = null
        val earlier = if (longHistory) List(80) { Message("user", "Plan $it", "line-$it").wire() } else emptyList()
        val context = json("id" to "context", "session_id" to "s-1", "role" to "system", "status" to "sent",
            "content" to "", "created_at" to "2026-12-25T09:01:00Z", "context_compaction" to json("summarized_messages" to 18))
        var notes = emptyList<JsonObject>()
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                fixture.request(path, method, body).also { response ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        val ask = Message("user", "以后写周报，请先列三条结论。", "ask", turnId = "turn")
                        val rows = earlier + listOfNotNull(ask.wire(), update, update) + notes
                        response.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }.apply {
                            add("messages", gson.toJsonTree(rows))
                            addProperty("is_main", !longHistory)
                            if (longHistory) addProperty("topic_status", "active")
                            addProperty("active_turn_id", "turn")
                            addProperty("status", "running")
                            addProperty("next_before_cursor", "")
                        }
                    }
                }
        }
        compose.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale)) {
                LinearTheme(dark) { NotificationToastHost(compose.activity, model) { AuthStateContent(model) } }
            }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        fun open(id: String) {
            compose.runOnIdle { model.openChat("bot-1", id) }
            compose.waitUntil(10_000) { model.viewedConversation == id && !model.busy }
        }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        open("s-1")
        val reply = "好的，周报开头会先列出三条结论。"
        compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent("10", "chat.stream.snapshot", "s-1",
                json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to "turn", "seq" to 1, "text" to reply)))
        }
        compose.onNodeWithText(reply).assertIsDisplayed()
        val zh = "已整理较早对话上下文"
        val en = "Earlier context summarized"
        compose.onNodeWithContentDescription(zh).assertDoesNotExist()
        compose.onNodeWithContentDescription(en).assertDoesNotExist()
        if (longHistory) {
            val input = compose.onNodeWithTag("composer-input").performClick()
            input.performTextInput("draft")
            compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
            val list = compose.onNodeWithTag("chat-history")
            for ((index, text) in listOf(80 to "以后写周报，请先列三条结论。", 12 to "Plan 12")) {
                if (index == 12) list.performScrollToIndex(index)
                val anchor = compose.onNodeWithText(text).assertIsDisplayed()
                val bounds = anchor.fetchSemanticsNode().boundsInRoot
                compose.runOnIdle {
                    notes += context.deepCopy().apply { addProperty("id", "context-$index") }
                    model.refresh()
                }
                compose.waitUntil(10_000) { !model.busy && model.book.sessions.single { it.id == "s-1" }
                    .messages.any { it.id == "context-$index" } }
                assertEquals(bounds, anchor.fetchSemanticsNode().boundsInRoot)
                input.assertIsFocused().assertTextContains("draft")
                captureUxScreenshot("context-position-$index")
            }
            return
        }
        for (english in listOf(false, true)) for (night in listOf(false, true)) for (large in listOf(false, true)) {
            val counts = if (large) MemoryUpdate(1, 0, 2) else if (english) MemoryUpdate(0, 1, 1) else MemoryUpdate(1, 0, 0)
            compose.runOnIdle {
                dark = night
                notes = listOf(context, context)
                scale = if (large) 2f else 1f
                model.changeLanguage(if (english) Language.en else Language.zh)
                update = json("id" to "memory", "session_id" to "s-1", "role" to "system", "content" to "",
                    "created_at" to "2026-12-25T09:00:00Z", "status" to "sent", "memory_update" to counts)
                model.refresh()
            }
            compose.waitUntil(10_000) { !model.busy && model.book.sessions.single { it.id == "s-1" }
                .messages.any { it.memoryUpdate == counts } }
            val pill = compose.onNodeWithContentDescription(counts.label(english)).assertIsDisplayed().assertHasNoClickAction()
            val contextPill = compose.onNodeWithContentDescription(if (english) en else zh).assertIsDisplayed().assertHasNoClickAction()
            val history = compose.onNodeWithTag("chat-history").fetchSemanticsNode().boundsInRoot
            assertEquals(history.center.x, contextPill.fetchSemanticsNode().boundsInRoot.center.x, 1f)
            compose.onNodeWithTag("message-time-context").assertDoesNotExist()
            assertEquals(history.center.x, pill.fetchSemanticsNode().boundsInRoot.center.x, 1f)
            compose.onNodeWithText(reply).assertIsDisplayed()
            assertTrue(model.notificationCenter.toasts.isEmpty())
            captureUxScreenshot("memory-${if (dark) "dark" else "light"}-${if (english) "en" else "zh"}-$scale")
        }
        open("s-2")
        compose.onNodeWithContentDescription(en).assertDoesNotExist()
        val label = MemoryUpdate(1, 0, 2).label(true)
        compose.onNodeWithContentDescription(label).assertDoesNotExist()
        open("s-1")
        compose.onNodeWithContentDescription(label).assertIsDisplayed()
        compose.onNodeWithContentDescription(en).assertIsDisplayed()
    }
}
