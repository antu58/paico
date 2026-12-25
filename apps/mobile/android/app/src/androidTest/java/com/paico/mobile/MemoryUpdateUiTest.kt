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

    @Test fun conversationPills() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val fixture = PreviewEndpoint(false)
        var dark by mutableStateOf(false)
        var scale by mutableFloatStateOf(1f)
        var update: JsonObject? = null
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                fixture.request(path, method, body).also { response ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        val ask = Message("user", "以后写周报，请先列三条结论。", "ask", turnId = "turn")
                        val rows = listOfNotNull(ask.wire(), update, update)
                        response.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }.apply {
                            add("messages", gson.toJsonTree(rows))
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
        for (english in listOf(false, true)) for (large in listOf(false, true)) {
            val counts = if (large) MemoryUpdate(1, 0, 2) else if (english) MemoryUpdate(0, 1, 1) else MemoryUpdate(1, 0, 0)
            compose.runOnIdle {
                dark = english
                scale = if (large) 2f else 1f
                model.changeLanguage(if (english) Language.en else Language.zh)
                update = json("id" to "memory", "session_id" to "s-1", "role" to "system", "content" to "",
                    "created_at" to "2026-12-25T09:00:00Z", "status" to "sent", "memory_update" to counts)
                model.refresh()
            }
            compose.waitUntil(10_000) { !model.busy && model.book.sessions.single { it.id == "s-1" }
                .messages.lastOrNull()?.memoryUpdate == counts }
            val pill = compose.onNodeWithContentDescription(counts.label(english)).assertIsDisplayed().assertHasNoClickAction()
            val history = compose.onNodeWithTag("chat-history").fetchSemanticsNode().boundsInRoot
            assertEquals(history.center.x, pill.fetchSemanticsNode().boundsInRoot.center.x, 1f)
            compose.onNodeWithText(reply).assertIsDisplayed()
            assertTrue(model.notificationCenter.toasts.isEmpty())
            captureUxScreenshot("memory-${if (dark) "dark-en" else "light-zh"}-$scale")
        }
        open("s-2")
        val label = MemoryUpdate(1, 0, 2).label(true)
        compose.onNodeWithContentDescription(label).assertDoesNotExist()
        open("s-1")
        compose.onNodeWithContentDescription(label).assertIsDisplayed()
    }
}
