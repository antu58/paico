package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.core.view.WindowCompat
import androidx.test.platform.app.InstrumentationRegistry
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

class ThinkingTimeUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun waitingForReply() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        var dark by mutableStateOf(false)
        var fold by mutableStateOf<WorkspaceFold?>(null)
        val longName = "Ella · Meeting notes and follow-up coordinator"
        var scale by mutableFloatStateOf(1f)
        val fixture = PreviewEndpoint(false)
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                fixture.request(path, method, body).also { response ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        if (scale > 1f) response.asJsonObject.rows("bots").first { it.str("id") == "secretary" }
                            .addProperty("name", longName)
                        val ask = Message("user", "帮我整理一下会议记录。", "ask", turnId = "turn")
                        response.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }.apply {
                            addProperty("bot_id", "secretary")
                            addProperty("connector_kind", "")
                            addProperty("title", "会议记录")
                            addProperty("active_turn_id", "turn")
                            addProperty("status", "running")
                            add("messages", gson.toJsonTree(listOf(ask.wire())))
                            addProperty("next_before_cursor", "")
                        }
                    }
                }
        }
        compose.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale)) {
                SideEffect {
                    val window = compose.activity.window
                    WindowCompat.getInsetsController(window, window.decorView).isAppearanceLightStatusBars = !dark
                }
                LinearTheme(dark) {
                    NotificationToastHost(compose.activity, model) {
                        if (fold == null) AuthStateContent(model) else AppShell(model, fold, isLargeDisplay = true)
                    }
                }
            }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle {
            if (InstrumentationRegistry.getArguments().getString("viewport") == "fold-wide")
                fold = WorkspaceFold(true, 420.dp, 440.dp)
            model.changeLanguage(Language.zh)
            model.openChat("secretary", "s-1")
        }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        fun stream(type: String, seq: Int, delta: String = "") = compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent(seq.toString(), "chat.stream.$type", "s-1",
                json("session_id" to "s-1", "bot_id" to "secretary", "turn_id" to "turn", "seq" to seq, "delta" to delta)))
        }
        val dots = compose.onNodeWithTag("chat-thinking", useUnmergedTree = true)
        val timer = compose.onNodeWithTag("chat-thinking-time", useUnmergedTree = true)
        stream("start", 0)
        val before = dots.assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        timer.assertDoesNotExist()
        captureUxScreenshot("thinking-before")
        compose.waitUntil(8_000) { compose.onAllNodesWithTag("chat-thinking-time", useUnmergedTree = true)
            .fetchSemanticsNodes().isNotEmpty() }
        // Check the same chat layout before changing locale (AM/PM affects earlier timestamps).
        assertEquals(before, dots.fetchSemanticsNode().boundsInRoot)
        for (english in listOf(false, true)) for (night in listOf(false, true)) {
            compose.runOnIdle {
                model.changeLanguage(if (english) Language.en else Language.zh)
                dark = night
            }
            timer.assertIsDisplayed()
            dots.assertIsDisplayed()
            captureUxScreenshot("thinking-${if (night) "dark" else "light"}-${if (english) "en" else "zh"}")
        }
        compose.runOnIdle { scale = 1.6f; model.refresh() }
        compose.waitUntil(10_000) { !model.busy && model.workspace.secretary?.name == longName }
        timer.assertIsDisplayed()
        captureUxScreenshot("thinking-large")
        val reply = "Here are the meeting notes."
        stream("delta", 1, reply)
        compose.onNodeWithText(reply, substring = true, useUnmergedTree = true).assertIsDisplayed()
        timer.assertDoesNotExist()
        dots.assertDoesNotExist()
        captureUxScreenshot("thinking-reply")
    }
}
