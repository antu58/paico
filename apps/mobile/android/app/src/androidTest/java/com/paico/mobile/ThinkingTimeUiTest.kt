package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import android.view.View
import android.view.ViewGroup
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.core.view.WindowCompat
import androidx.test.platform.app.InstrumentationRegistry
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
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

    private fun texture(): JellyTexture? {
        fun find(view: View): JellyTexture? {
            if (view is JellyTexture) return view
            if (view is ViewGroup) for (index in 0 until view.childCount) {
                find(view.getChildAt(index))?.let { return it }
            }
            return null
        }
        return compose.runOnUiThread { find(compose.activity.window.decorView) }
    }

    @Test fun portraitSamples() {
        var look by mutableStateOf(PaiAppearance(0x6068DE, 0))
        var motion by mutableStateOf<PaiMotion?>(null)
        var active by mutableStateOf(true)
        var dark by mutableStateOf(false)
        var failed by mutableStateOf(false)
        val timeline = JellyTimeline(null)
        compose.setContent {
            LinearTheme(dark) {
                Box(Modifier.fillMaxSize().background(linear.canvas), contentAlignment = Alignment.Center) {
                    key(look) {
                        val diameter = with(LocalDensity.current) { 46.dp.toPx() }
                        AndroidView(factory = { JellyTexture(it, look, timeline) { failed = true } },
                            modifier = Modifier.size(88.dp)) { it.update(motion, active, diameter) }
                    }
                }
            }
        }
        val colors = listOf(0x6068DE, 0xF3892E, 0x388DE4, 0x138883, 0xEA86AE, 0)
        for (id in 0..8) {
            compose.runOnIdle { look = PaiAppearance(colors[id % colors.size], id); dark = id % 2 != 0 }
            compose.waitUntil(8_000) { failed || (texture()?.frames ?: 0) >= 2 }
            check(!failed)
            val renderer = checkNotNull(texture())
            for (mode in listOf(null, PaiMotion.Ponder, PaiMotion.Work)) {
                compose.runOnIdle { motion = mode }
                val count = renderer.frames
                val start = System.nanoTime()
                compose.waitUntil(8_000) { failed || renderer.frames >= count + 24 }
                check(!failed)
                android.util.Log.i("PaiPortrait", "look=$id motion=$mode swaps=${renderer.frames - count} " +
                    "elapsedUs=${(System.nanoTime()-start)/1000} pssKiB=${android.os.Debug.getPss()}")
            }
            compose.runOnIdle { active = false }
            compose.waitUntil(4_000) { renderer.parked }
            val stopped = renderer.frames
            val pose = timeline.time
            repeat(4) { compose.waitForIdle() }
            assertEquals(stopped, renderer.frames)
            assertEquals(pose, timeline.time, 0f)
            compose.runOnIdle { active = true }
            compose.waitUntil(4_000) { renderer.frames > stopped }
            assertTrue(timeline.time >= pose)
            assertEquals(0f, timeline.swim, 0f)
        }
    }

    @Test fun headerMotion() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val fixture = PreviewEndpoint(false)
        var collaboration = false
        var device = false
        var thinking = false
        var captureBlack by mutableStateOf(false)
        var black by mutableStateOf("")
        var dark by mutableStateOf(false)
        val lines = listOf("周末想去看展，顺便逛一下附近的书店。", "先去市美术馆看水彩展，午饭后沿河散步，最后到书店休息。",
            "美术馆几点开门？", "周六上午九点开门。建议从南门入馆，二层是常设展，三层是临时展厅。",
            "把上午的安排再放慢一点。", "那就十点出发，先看水彩展。午餐可以选河边的小店，书店放在下午三点。")
        val history = List(24) { Message(if (it % 2 == 0) "user" else "assistant", lines[it % lines.size], "plan-$it") }
        val original = defaultEllaPhoto()
        check(original.startsWith("jelly:"))
        var avatar = original
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                fixture.request(path, method, body).also { result ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        result.asJsonObject.rows("bots").first { it.str("id") == "secretary" }.addProperty("avatar", avatar)
                        val jobs = if (!device) emptyList() else listOf(Worker("visit", "secretary", "整理周末参观计划",
                            "running", "demo-mac", "codex", session_id = "main"))
                        result.asJsonObject.add("workers", gson.toJsonTree(jobs))
                        val main = Conversation("main", "secretary", isMain = true, beforeCursor = "",
                            messages = history, runtimeActivity = RuntimeActivity(device, false, jobs.size, 0, 0, 0))
                        val other = Conversation("other", "secretary", "会议记录", beforeCursor = "",
                            runtimeActivity = RuntimeActivity(collaboration || thinking, thinking,
                                0, if (collaboration) 1 else 0, 0, 0))
                        result.asJsonObject.add("sessions", gson.toJsonTree(listOf(main.wire(), other.wire())))
                    }
                }
        }
        compose.setContent {
            SideEffect {
                val window = compose.activity.window
                WindowCompat.getInsetsController(window, window.decorView).isAppearanceLightStatusBars = !dark
            }
            LinearTheme(dark) {
                AuthStateContent(model)
                if (captureBlack) MemberAvatarEditor(model, checkNotNull(model.workspace.secretary),
                    onDraft = { black = it }) { captureBlack = false }
            }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.openChat("secretary", "main") }
        fun await(clip: String, shot: String = clip) {
            compose.waitUntil(8_000) { (texture()?.frames ?: 0) > 0 &&
                compose.onAllNodesWithTag("pai-motion-$clip", true).fetchSemanticsNodes().isNotEmpty() }
            compose.onNodeWithTag("pai-motion-$clip", true).assertIsDisplayed()
            android.util.Log.i("PaiPortrait", "state=$shot swaps=${texture()?.frames}")
        }
        compose.onNodeWithTag("pai-header").assertIsDisplayed()
        fun idle(phase: String) {
            compose.waitUntil(6_000) { !model.busy && compose.onAllNodesWithTag("pai-motion-Work", true).fetchSemanticsNodes().isEmpty() }
            assertEquals(avatar, model.workspace.secretary?.avatarId)
            compose.onNodeWithTag("pai-motion-Ponder", true).assertDoesNotExist()
            await(if (device) "Device" else "Idle", phase)
            if (device) {
                val view = checkNotNull(texture())
                compose.waitUntil(6_000) { view.parked }
                compose.onNodeWithTag("pai-still", true).assertDoesNotExist()
                compose.onNodeWithTag("chat-thinking", true).assertDoesNotExist()
            }
        }
        idle("before")
        compose.runOnIdle { device = true; model.refresh() }
        idle("dispatched")
        compose.runOnIdle { collaboration = true; model.refresh() }
        await("Work", "active")
        val originalView = checkNotNull(texture())
        val start = originalView.frames
        compose.waitUntil(6_000) { originalView.frames > start + 2 }
        compose.runOnIdle { collaboration = false; model.refresh() }
        idle("after")
        assertEquals(originalView, texture())
        val settled = originalView.frames
        repeat(4) { compose.waitForIdle() }
        assertEquals(settled, originalView.frames)
        compose.onNodeWithTag("pai-header").performTouchInput { swipeLeft() }
        compose.waitUntil(6_000) { originalView.frames > settled && originalView.parked }
        compose.onNodeWithTag("chat-panel").assertDoesNotExist()
        compose.onNodeWithTag("chat-activity").assertIsDisplayed()
        compose.onNodeWithTag("pai-header").performClick()
        compose.onNodeWithTag("chat-panel-Running").assertIsSelected()
        compose.onNodeWithTag("stop-device-demo-mac").assertIsDisplayed()
        compose.waitUntil(4_000) { originalView.parked }
        val coveredFrames = originalView.frames
        compose.closeChatPanel()
        compose.waitUntil(4_000) { originalView.frames > coveredFrames }
        assertEquals(originalView, texture())
        compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent("1", "chat.stream.start", "other",
                json("session_id" to "other", "bot_id" to "secretary", "turn_id" to "reply", "seq" to 0)))
        }
        check(originalView === texture())
        await("Ponder")
        val node = compose.onNodeWithTag("pai-motion-Ponder", true).fetchSemanticsNode().id
        compose.runOnIdle { model.openChat("secretary", "other") }
        assertEquals(node, compose.onNodeWithTag("pai-motion-Ponder", true).fetchSemanticsNode().id)
        compose.onNodeWithTag("chat-thinking", true).assertIsDisplayed()
        compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent("2", "chat.stream.delta", "other",
                json("session_id" to "other", "bot_id" to "secretary", "turn_id" to "reply", "seq" to 1, "delta" to "已")))
        }
        await("Device", "after-first-token")
        compose.waitUntil(6_000) { originalView.parked }
        assertEquals(originalView, texture())
        compose.onNodeWithTag("chat-thinking", true).assertDoesNotExist()
        compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent("3", "chat.stream.end", "other",
                json("session_id" to "other", "bot_id" to "secretary", "turn_id" to "reply", "seq" to 2, "status" to "completed")))
        }
        compose.runOnIdle { device = false; model.refresh() }
        idle("device-finished")
        val idleFrames = originalView.frames
        compose.waitUntil(6_000) { originalView.frames > idleFrames + 2 }
        compose.runOnIdle { device = true; collaboration = true; model.refresh() }
        await("Work")
        compose.runOnIdle { model.setActive(false) }
        compose.onNodeWithTag("pai-motion-Work", true).assertDoesNotExist()
        compose.waitUntil(6_000) { originalView.parked }
        assertEquals(originalView, texture())
        compose.runOnIdle {
            avatar = "mascot:lion"
            model.setActive(true)
            model.refresh()
        }
        compose.waitUntil(6_000) { model.workspaceBots.first { it.id == "secretary" }.avatarId == "mascot:lion" }
        compose.onNodeWithTag("pai-header").assertIsDisplayed()
        await("Work", "legacy-lion")
        for (preset in listOf("product", "design")) {
            compose.runOnIdle { collaboration = false; avatar = "mascot:$preset"; model.refresh() }
            idle("legacy-$preset")
            compose.runOnIdle { collaboration = true; model.refresh() }
            await("Work", "legacy-$preset-working")
        }

        val custom = defaultPhoto("mascot:panda")
        check(custom.startsWith("jelly:1:388DE4:1:"))
        compose.runOnIdle { collaboration = false; avatar = custom; model.refresh() }
        compose.waitUntil(6_000) { !model.busy && model.workspace.secretary?.avatarId == custom }
        compose.runOnIdle { model.openChat("secretary", "main") }
        idle("headphones-before")
        compose.runOnIdle { collaboration = true; model.refresh() }
        await("Work", "headphones-active")
        val header = compose.onNodeWithTag("pai-motion-Work", true)
        val instance = header.fetchSemanticsNode().id
        val view = checkNotNull(texture())
        val first = view.frames
        compose.waitUntil(6_000) { view.frames > first + 2 }
        compose.runOnIdle { model.openChat("secretary", "other") }
        assertEquals(instance, header.fetchSemanticsNode().id)
        check(view === texture())
        compose.runOnIdle { collaboration = false; model.refresh() }
        idle("headphones-after")
        compose.runOnIdle { model.openChat("secretary", "main") }
        fun scrollToFade() {
            val historyNode = compose.onNodeWithTag("chat-history")
            val header = compose.onNodeWithTag("pai-header")
            val pill = compose.onNodeWithTag("chat-activity").assertIsDisplayed()
            historyNode.performScrollToIndex(0)
            val first = compose.onNodeWithTag("message-plan-0").assertIsDisplayed()
            assertTrue(first.fetchSemanticsNode().boundsInRoot.top >= pill.fetchSemanticsNode().boundsInRoot.bottom)
            historyNode.performScrollToIndex(11)
            val before = historyNode.fetchSemanticsNode().config[androidx.compose.ui.semantics.SemanticsProperties.VerticalScrollAxisRange].value()
            header.performTouchInput { swipeDown() }
            compose.onNodeWithTag("chat-panel").assertDoesNotExist()
            val after = historyNode.fetchSemanticsNode().config[androidx.compose.ui.semantics.SemanticsProperties.VerticalScrollAxisRange].value()
            assertTrue(after < before)
            historyNode.performScrollToIndex(11)
            historyNode.performSemanticsAction(SemanticsActions.ScrollBy) {
                it(0f, with(compose.density) { 22.dp.toPx() })
            }
        }
        compose.runOnIdle { captureBlack = true }
        compose.awaitJellyEditor()
        compose.editorScript("""
            window.ellaOpen('jelly:1:000000:7:-3300:-1600:', 'zh', true).then(() => {
              document.getElementById('capture').click()
              document.getElementById('save').click()
            })
        """.trimIndent())
        compose.waitUntil(10_000) { !captureBlack && black.startsWith("jelly:1:000000:7:") }
        for (id in listOf("ella", "visual-orange", "panda", "lion", "rabbit", "black")) {
            fun preview(clip: String) {
                for (night in listOf(false, true)) {
                    compose.runOnIdle { dark = night }
                    await(clip, "${if (night) "dark" else "light"}-$id-$clip")
                }
            }
            compose.runOnIdle {
                avatar = if (id == "black") black else defaultPhoto("mascot:$id")
                thinking = true
                device = false
                model.refresh()
            }
            compose.waitUntil(6_000) { !model.busy && model.workspace.secretary?.avatarId == avatar }
            preview("Ponder")
            compose.runOnIdle { thinking = false; collaboration = true; model.refresh() }
            preview("Work")
            compose.runOnIdle { collaboration = false; device = true; model.refresh() }
            compose.waitUntil(6_000) { !model.busy && compose.onAllNodesWithTag("pai-motion-Work", true).fetchSemanticsNodes().isEmpty() }
            preview("Device")
            scrollToFade()
            compose.onNodeWithTag("chat-history").assertIsDisplayed()
        }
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
                        if (fold == null) AuthStateContent(model) else AppShell(model, fold)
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
        compose.openChatHistory()
        compose.activitySession("main").assertHasClickAction()
        compose.activitySession("s-1").assertIsSelected()
        compose.closeChatPanel()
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
