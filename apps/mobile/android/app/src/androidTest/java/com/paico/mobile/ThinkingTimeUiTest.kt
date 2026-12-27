package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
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

internal fun defaultEllaPhoto() = defaultPhoto(SoftAvatarCatalog.ELLA_ID)

private fun defaultPhoto(id: String) = InstrumentationRegistry.getInstrumentation().context.assets.open("default-photos.json")
    .bufferedReader().use { gson.fromJson(it, JsonObject::class.java).str(id) }

class ThinkingTimeUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun messageWindowKeepsLiveTail() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        var dark by mutableStateOf(false)
        val fixture = PreviewEndpoint(true)
        val pages = java.util.concurrent.CopyOnWriteArrayList<String>()
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                if (path.startsWith("/api/v1/sessions/s-1/messages?")) {
                    pages.add(path.substringAfter('?'))
                    val id = when {
                        path.endsWith("&message_id=target") -> "target"
                        path.endsWith("&before_cursor=p4") -> "earlier"
                        path.endsWith("&after_cursor=p6") -> "later"
                        else -> error("Unexpected history request")
                    }
                    val row = json("session_id" to "s-1", "id" to id, "role" to "assistant", "content" to "Row $id")
                    return json("items" to listOf(row), "next_before_cursor" to if (id == "target") "p4" else "",
                        "next_after_cursor" to if (id == "target") "p6" else "")
                }
                return fixture.request(path, method, body).also { response ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        val row = response.asJsonObject.rows("sessions").single { it.str("id") == "s-1" }
                        row.addProperty("bot_id", "secretary")
                        row.addProperty("next_before_cursor", "p4000")
                        row.addProperty("title", "Review")
                        row.addProperty("unread_count", 0)
                        row.add("messages", gson.toJsonTree(listOf(Message("assistant", "Latest update", "latest").wire())))
                    }
                }
            }
        }
        compose.setContent {
            SideEffect {
                val window = compose.activity.window
                WindowCompat.getInsetsController(window, window.decorView).isAppearanceLightStatusBars = !dark
            }
            LinearTheme(dark) { AuthStateContent(model) }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.openChat("secretary", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        compose.runOnIdle { model.locateMessage("target") }
        fun visible(text: String) = compose.onNodeWithText(text, substring = true, useUnmergedTree = true).assertIsDisplayed()
        visible("Row target")
        compose.onNodeWithText("Latest update", useUnmergedTree = true).assertDoesNotExist()
        captureUxScreenshot("history-light")
        visible("Earlier").performClick()
        visible("Row earlier")
        visible("Newer").performClick()
        visible("Row later")
        compose.runOnIdle { dark = true }
        compose.waitForIdle()
        visible("Row later")
        captureUxScreenshot("history-dark")
        compose.onNodeWithTag("chat-latest").performClick()
        visible("Latest update")
        compose.onNodeWithTag("chat-latest").assertDoesNotExist()
        assertEquals(listOf("message_limit=48&message_id=target", "message_limit=48&before_cursor=p4",
            "message_limit=48&after_cursor=p6"), pages)
    }

    @Test fun headerMotion() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val fixture = PreviewEndpoint(false)
        var worker = false
        val original = defaultEllaPhoto()
        check(original.startsWith("jelly:"))
        var avatar = original
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                fixture.request(path, method, body).also { result ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        result.asJsonObject.rows("bots").first { it.str("id") == "secretary" }.addProperty("avatar", avatar)
                        val main = Conversation("main", "secretary", isMain = true, beforeCursor = "",
                            messages = listOf(Message("user", "核对清单", "request"), Message("assistant", "清单已更新。", "reply")))
                        val other = Conversation("other", "secretary", "会议记录", beforeCursor = "",
                            runtimeActivity = RuntimeActivity(worker, false, if (worker) 1 else 0, 0, 0, 0))
                        result.asJsonObject.add("sessions", gson.toJsonTree(listOf(main.wire(), other.wire())))
                    }
                }
        }
        compose.setContent { LinearTheme(false) { AuthStateContent(model) } }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("secretary", "main") }
        fun await(clip: String, shot: String = clip) {
            compose.waitUntil(6_000) { compose.onAllNodesWithTag("pai-motion-$clip").fetchSemanticsNodes().isNotEmpty() }
            compose.onNodeWithTag("pai-motion-$clip").assertIsDisplayed()
            captureUxScreenshot("motion-$shot")
        }
        compose.onNodeWithTag("pai-header").assertIsDisplayed()
        fun idle(phase: String) {
            compose.waitUntil(6_000) { !model.busy && compose.onAllNodesWithTag("pai-motion-Work").fetchSemanticsNodes().isEmpty() }
            assertEquals(avatar, model.workspace.secretary?.avatarId)
            compose.onNodeWithTag("pai-motion-Ponder").assertDoesNotExist()
            captureUxScreenshot("motion-$phase")
        }
        idle("before")
        compose.runOnIdle { worker = true; model.refresh() }
        await("Work", "active")
        compose.runOnIdle { worker = false; model.refresh() }
        idle("after")
        compose.mainClock.advanceTimeBy(60_100)
        await("Nap")
        compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent("1", "chat.stream.start", "other",
                json("session_id" to "other", "bot_id" to "secretary", "turn_id" to "reply", "seq" to 0)))
        }
        compose.onNodeWithTag("pai-motion-Nap").assertDoesNotExist()
        await("Ponder")
        val node = compose.onNodeWithTag("pai-motion-Ponder").fetchSemanticsNode().id
        compose.runOnIdle { model.openChat("secretary", "other") }
        assertEquals(node, compose.onNodeWithTag("pai-motion-Ponder").fetchSemanticsNode().id)
        compose.runOnIdle { worker = true; model.refresh() }
        await("Work")
        compose.runOnIdle { model.setActive(false) }
        compose.onNodeWithTag("pai-motion-Work").assertDoesNotExist()
        compose.runOnIdle {
            avatar = "mascot:lion"
            model.setActive(true)
            model.refresh()
        }
        compose.waitUntil(6_000) { model.workspaceBots.first { it.id == "secretary" }.avatarId == "mascot:lion" }
        compose.onNodeWithTag("pai-header").assertIsDisplayed()
        await("Work", "legacy-lion")
        for (preset in listOf("product", "design")) {
            compose.runOnIdle { worker = false; avatar = "mascot:$preset"; model.refresh() }
            idle("legacy-$preset")
            compose.runOnIdle { worker = true; model.refresh() }
            await("Work", "legacy-$preset-working")
        }

        val custom = defaultPhoto("mascot:panda")
        check(custom.startsWith("jelly:1:388DE4:1:"))
        compose.runOnIdle { worker = false; avatar = custom; model.refresh() }
        compose.waitUntil(6_000) { !model.busy && model.workspace.secretary?.avatarId == custom }
        compose.runOnIdle { model.openChat("secretary", "main") }
        idle("headphones-before")
        compose.runOnIdle { worker = true; model.refresh() }
        await("Work", "headphones-active")
        val header = compose.onNodeWithTag("pai-motion-Work")
        val instance = header.fetchSemanticsNode().id
        val first = header.captureToImage().asAndroidBitmap()
        compose.mainClock.advanceTimeBy(1_100)
        check(!first.sameAs(header.captureToImage().asAndroidBitmap()))
        captureUxScreenshot("motion-headphones-next")
        compose.runOnIdle { model.openChat("secretary", "other") }
        assertEquals(instance, header.fetchSemanticsNode().id)
        captureUxScreenshot("motion-headphones-topic")
        compose.runOnIdle { worker = false; model.refresh() }
        idle("headphones-after")
    }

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
                        response.asJsonObject.getAsJsonArray("sessions").add(
                            Conversation("main", "secretary", isMain = true, beforeCursor = "").wire())
                        val ask = Message("user", "帮我整理一下会议记录。", "ask", turnId = "turn")
                        response.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }.apply {
                            addProperty("bot_id", "secretary")
                            addProperty("connector_kind", "")
                            addProperty("connector_id", "")
                            addProperty("external_chat_id", "")
                            addProperty("is_main", false)
                            addProperty("topic_status", "active")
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
                json("session_id" to "s-1", "bot_id" to "secretary", "turn_id" to "turn", "seq" to seq, "delta" to delta,
                    "thinking_ms" to if (type == "delta") 5100 else null)))
        }
        val dots = compose.onNodeWithTag("chat-thinking", useUnmergedTree = true)
        val timer = compose.onNodeWithTag("chat-thinking-time", useUnmergedTree = true)
        compose.onNodeWithTag("session-tab-main").assertIsDisplayed().assertHasClickAction()
        compose.onNodeWithTag("session-tab-s-1").assertIsSelected()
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
        compose.onNodeWithText("Thought for 5s", useUnmergedTree = true).assertIsDisplayed()
        compose.onNodeWithText(reply, substring = true, useUnmergedTree = true).assertIsDisplayed()
        timer.assertDoesNotExist()
        dots.assertDoesNotExist()
        captureUxScreenshot("thinking-reply")
    }
}
