package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.SideEffect
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import androidx.test.espresso.Espresso
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import com.google.gson.JsonParser
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

/** Production session and navigation, only the endpoint and SSE connection signal are synthetic. */
class HostFlowUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    private fun shot(scene: String) {
        compose.waitForIdle()
        captureUxScreenshot("host-flow-$scene")
    }

    @OptIn(ExperimentalTestApi::class)
    @Test fun firstPaiThenMemoryAndDevices() {
        val cases = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject
        }
        fun response(key: String) = cases.obj(key)!!.obj("body")!!.deepCopy()
        val session = "c".repeat(32)
        var stage = "zero"
        var submissions = 0
        val attempts = mutableListOf<JsonObject>()
        val lookups = mutableListOf<String>()
        val bot = response("bot").str("id")
        var messages = emptyList<Message>()
        var offline = false
        var allowed = true
        val preview = PreviewEndpoint(false)
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when {
                path == "/api/v1/bots/$bot/connectors" && method == "GET" -> com.google.gson.JsonArray()
                path == "/api/v1/bots/$bot/chat" -> {
                    assertEquals("POST", method)
                    attempts += requireNotNull(body)
                    if (offline) throw ApiFailure(409, json("code" to "PAI_HOST_OFFLINE", "accepted" to false))
                    messages = listOf(Message("user", body.str("message"), "sent", clientMessageId = body.str("client_message_id")))
                    throw java.io.IOException("Receipt lost")
                }
                path.substringBefore('?') == "/api/v1/sessions/$session/messages" -> {
                    assertEquals("GET", method)
                    if ("client_message_id=" in path) lookups += path.substringAfter("client_message_id=")
                    json("items" to messages.map { it.wire() })
                }
                path.startsWith("/api/v1/workspace") -> response(stage).apply {
                    if (offline) {
                        rows("nodes").single().apply {
                            addProperty("online", false)
                            addProperty("host_ready", false)
                            obj("capabilities")!!.addProperty("chat", allowed)
                        }
                        obj("onboarding")!!.add("ready_host_node_ids", com.google.gson.JsonArray())
                        rows("bots").single().apply {
                            addProperty("online", false)
                            addProperty("host_online", false)
                            addProperty("availability", "host_offline")
                            add("effective_chat", com.google.gson.JsonNull.INSTANCE)
                        }
                    }
                    if (stage == "complete") add("sessions", gson.toJsonTree(listOf(
                        Conversation(id = session, botId = bot, title = "你好", messages = messages).wire()
                    )))
                }
                path == cases.obj("create_first")!!.str("path") -> {
                    assertEquals("POST", method)
                    assertEquals(cases.obj("create_first")!!.obj("request"), body)
                    submissions++
                    stage = "complete"
                    response("create_first")
                }
                path == cases.obj("memory")!!.str("path") -> response("memory")
                else -> preview.request(path, method, body)
            }
        }
        val model = compose.runOnUiThread {
            val app = compose.activity.application
            ViewModelProvider(compose.activity, viewModelFactory {
                initializer { AppModel(app, Gateway("http://127.0.0.1:19011"), hostV1 = true) }
            })[AppModel::class.java]
        }
        compose.setContent {
            val dark = model.display.appearance == Appearance.dark
            SideEffect {
                val bars = compose.activity.window.insetsController
                val light = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
                bars?.setSystemBarsAppearance(if (dark) 0 else light, light)
            }
            LinearTheme(dark) { AuthStateContent(model) }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.changeAppearance(Appearance.light)
            model.enterPreview(endpoint)
        }
        compose.waitUntil(10_000) { model.signedIn && !model.busy }
        compose.onNodeWithText("自己的电脑").assertIsDisplayed()
        shot("guide")
        compose.runOnIdle {
            model.hosts!!.sync.connectionReady(true)
            stage = "first"
        }
        compose.onNodeWithText("刷新状态").performScrollTo().performClick()
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.onboarding?.canCreateFirst == true }
        compose.onNodeWithText("创建派派").assertIsNotEnabled()
        compose.onNode(hasSetTextAction()).performTextInput("小禾")
        compose.onNode(hasSetTextAction()).assertIsFocused()
        Espresso.closeSoftKeyboard()
        shot("first")
        compose.onNodeWithText("创建派派").performScrollTo().performClick()
        compose.waitUntil(10_000) { model.selection.conversation == session }
        assertEquals(1, submissions)
        compose.onAllNodesWithText("来自 书房电脑 · 在线").onFirst().assertIsDisplayed()
        shot("chat")
        val input = compose.onNodeWithTag("composer-input")
        val send = compose.onNodeWithTag("composer-send")
        assertEquals(bot, model.selection.bot)
        compose.runOnIdle { offline = true; model.refreshHosts() }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.bots?.get(bot)?.hostOnline == false }
        input.performTextInput("整理本周的笔记")
        Espresso.closeSoftKeyboard()
        send.assertIsEnabled().performClick()
        compose.waitUntil(10_000) { model.outbox.rows.singleOrNull()?.failure == LocalSend.Failure.HostOffline }
        shot("offline")
        input.performTextInput("草稿")
        Espresso.closeSoftKeyboard()
        compose.runOnIdle { allowed = false; model.refreshHosts() }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.canChat(bot) == false }
        send.assertIsNotEnabled()
        compose.onNodeWithTag("local-failed").performClick()
        compose.onNodeWithTag("local-retry").assertIsNotEnabled()
        compose.onNodeWithText("取消").performClick()
        compose.runOnIdle {
            model.hosts!!.sync.connectionReady(false)
            offline = false
            model.hosts!!.sync.connectionReady(true)
            model.refreshHosts()
        }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.canChat(bot) == true }
        input.assertTextContains("草稿")
        assertEquals(1, attempts.size)
        compose.onNodeWithTag("local-failed").performClick()
        shot("confirm")
        compose.onNodeWithTag("local-retry").assertIsEnabled().performClick()
        compose.waitUntil(10_000) { attempts.size == 2 && model.outbox.rows.isEmpty() }
        assertEquals(attempts.first(), attempts.last())
        assertEquals(listOf(attempts.first().str("client_message_id")), lookups)
        input.assertTextContains("草稿")
        compose.openChatMemberDetails("详情")
        compose.onNodeWithText("信息").performClick()
        compose.onNodeWithTag("host-chat").performScrollTo().performClick()
        compose.onNodeWithText("跟随设备", substring = true).assertIsDisplayed().performClick()
        compose.onNodeWithText("Codex").performClick()
        compose.onNodeWithText("跟随智能体", substring = true).performClick()
        compose.onNodeWithText("A").performClick()
        compose.onNodeWithText("保存").assertIsNotEnabled()
        val modelPicker = compose.onNodeWithText("模型: A")
        // Start keyboard navigation before requesting focus on a touch-mode device.
        InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_TAB)
        modelPicker.performSemanticsAction(SemanticsActions.RequestFocus)
        modelPicker.assertIsFocused().performKeyInput { pressKey(Key.Tab) }
        compose.onNodeWithText("选择强度", substring = true).assertIsFocused().performKeyInput { pressKey(Key.Enter) }
        compose.onNodeWithText("低").performClick()
        compose.onNodeWithText("保存").assertIsEnabled()
        shot("model")
        compose.onNodeWithText("取消").performClick()
        compose.onNodeWithTag("host-memory").performScrollTo().performClick()
        val content = response("memory").str("content")
        compose.onNodeWithText(content).assertIsDisplayed()
        shot("memory")
        compose.runOnIdle { model.hosts!!.sync.connectionReady(false) }
        compose.onNodeWithText(content).assertDoesNotExist()
        compose.onNodeWithText("正在确认设备状态…").assertExists()
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
            model.hosts!!.sync.connectionReady(true)
            model.refreshHosts()
            model.page = Page.Nodes
        }
        compose.waitUntil(10_000) { model.hosts!!.sync.current != null }
        compose.onNodeWithTag("node-row-desk-1").assertIsDisplayed()
        shot("devices")
        compose.onNodeWithTag("host-add").performClick()
        compose.onNodeWithText("Your own server").performClick()
        compose.onNodeWithText("Connect a server").assertIsDisplayed()
        shot("server")
        compose.runOnIdle { model.error?.let { throw it } }
    }
}
