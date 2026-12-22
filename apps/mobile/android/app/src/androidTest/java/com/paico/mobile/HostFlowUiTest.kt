package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.material3.Text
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
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

/** Restore through AuthClient and a real local SSE connection. All data and credentials are synthetic. */
class HostFlowUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    private val events = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).apply { soTimeout = 10_000 }
    private var stream: Socket? = null

    @After fun close() {
        events.close()
        stream?.close()
    }

    private fun connect() {
        stream?.close()
        val socket = events.accept()
        stream = socket
        val lines = socket.getInputStream().bufferedReader()
        assertEquals("GET /notifications/stream HTTP/1.1", lines.readLine())
        while (lines.readLine().isNotEmpty()) Unit
        socket.getOutputStream().write(("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n" +
            "event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n").toByteArray())
    }

    private fun shot(scene: String) {
        compose.waitForIdle()
        captureUxScreenshot("host-flow-$scene")
    }

    private fun render(model: AppModel, content: @androidx.compose.runtime.Composable () -> Unit) = compose.setContent {
        val dark = model.display.appearance == Appearance.dark
        SideEffect {
            val bars = compose.activity.window.insetsController
            val light = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
            bars?.setSystemBarsAppearance(if (dark) 0 else light, light)
        }
        LinearTheme(dark) { content() }
    }

    private val legacyRequests = mutableListOf<String>()

    private fun restoredModel(endpoint: Endpoint, extensions: HostExtensions = HostExtensions()): AppModel {
        val gateway = Gateway("http://127.0.0.1:" + events.localPort, "fixture")
        val storage = AppStorage.current(compose.activity)
        storage.settings().edit().putString("language", "zh").putString("appearance", "light").commit()
        SecureSession(storage).write(TokenSession("fake-access", "fixture@example.test", System.currentTimeMillis() + 3_600_000,
            gateway.transport, gateway.clientId, "fake-refresh", Long.MAX_VALUE))
        val transport = Transport { path, method, body, _ ->
            if (listOf("/cloud/", "cloud_setup", "token-usage", "chat-resources").any { it in path }) legacyRequests += path
            HttpReply(endpoint.request(path, method, body?.let { JsonParser.parseString(it).asJsonObject }))
        }
        return compose.runOnUiThread {
            val app = compose.activity.application
            ViewModelProvider(compose.activity, viewModelFactory {
                initializer { AppModel(app, gateway, transport, extensions) }
            })[AppModel::class.java]
        }
    }

    /** Exercise the list itself even when an empty account normally opens the connection guide. */
    @Test fun nodeListBanner() {
        val cases = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject
        }
        var empty = true
        var grant = true
        var details = true
        val preview = PreviewEndpoint(false)
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.substringBefore('?') !in setOf("/api/v1/workspace", "/api/v1/workspace/delta"))
                    return preview.request(path, method, body)
                return cases.obj(if (empty) "zero" else "first")!!.obj("body")!!.deepCopy().apply {
                    val setup = obj("onboarding")!!
                    setup.add("extensions", json("node.list.banner" to grant, "node_detail" to details))
                    if (!empty) {
                        val managed = cases.obj("managed")!!.obj("body")!!.rows("nodes").single().deepCopy()
                        managed.addProperty("owned", true)
                        getAsJsonArray("nodes").add(managed)
                        setup.getAsJsonArray("configured_host_node_ids").add("host-3")
                        setup.getAsJsonArray("ready_host_node_ids").add("host-3")
                    }
                }
            }
        }
        val visible = mutableStateOf(true)
        val applicable = mutableStateOf(true)
        val model = restoredModel(endpoint, HostExtensions(
            mapOf(HostSlot.NodeListBanner to { if (visible.value) Text("设备提示") }),
            managedAgents = { node ->
                if (node.id == "host-3" && applicable.value) ({ Text("设备附加信息") }) else null
            }
        ))
        connect()
        compose.waitUntil(10_000) { model.signedIn && model.hosts?.sync?.current != null }
        compose.runOnIdle { model.page = Page.Nodes }
        render(model) { AppShell(model) }
        val banner = compose.onNodeWithText("设备提示")
        val row = compose.onNodeWithTag("node-row-desk-1")
        banner.assertIsDisplayed()
        row.assertDoesNotExist()
        shot("banner-empty")
        compose.runOnIdle { empty = false; model.refreshHosts() }
        compose.waitUntil(10_000) { model.workspace.nodes.isNotEmpty() }
        compose.onAllNodesWithText("设备提示").assertCountEquals(1)
        val bounds = banner.getUnclippedBoundsInRoot()
        check(bounds.top >= compose.onNodeWithTag("host-add").getUnclippedBoundsInRoot().bottom)
        check(bounds.bottom <= row.getUnclippedBoundsInRoot().top)
        check(bounds.right <= row.getUnclippedBoundsInRoot().right)
        shot("banner-list")
        compose.runOnIdle { visible.value = false }
        banner.assertDoesNotExist()
        val noContent = row.getUnclippedBoundsInRoot()
        compose.runOnIdle { grant = false; visible.value = true; model.refreshHosts() }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.onboarding?.extensions == setOf(HostSlot.NodeDetail) }
        banner.assertDoesNotExist()
        assertEquals(noContent, row.getUnclippedBoundsInRoot())
        shot("banner-revoked")
        compose.onNodeWithTag("node-row-host-3").performClick()
        val custom = compose.onNodeWithText("设备附加信息")
        val summary = compose.onNodeWithText("平台智能体")
        custom.assertIsDisplayed()
        summary.assertDoesNotExist()
        compose.onNodeWithText("智能体").assertDoesNotExist()
        compose.onNodeWithText("设备信息").assertIsDisplayed()
        shot("managed-custom")
        compose.runOnIdle { applicable.value = false }
        custom.assertDoesNotExist()
        summary.assertIsDisplayed()
        compose.runOnIdle { applicable.value = true }
        custom.assertIsDisplayed()
        compose.runOnIdle { details = false; model.refreshHosts() }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.onboarding?.extensions?.isEmpty() == true }
        custom.assertDoesNotExist()
        summary.assertIsDisplayed()
        compose.onNodeWithText("智能体").assertIsDisplayed()
        shot("managed-revoked")
        assertEquals(emptyList<String>(), legacyRequests)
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
                path == "/api/v1/workspace/streams" -> json("streams" to emptyList<String>())
                path.startsWith("/api/v1/workspace") -> response(stage).apply {
                    if (stage == "first") {
                        val desk = response("complete").rows("nodes").single().apply { remove("host_bot_ids") }
                        add("nodes", gson.toJsonTree(listOf(desk)))
                    }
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
        val model = restoredModel(endpoint)
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.signedIn && !model.busy && model.hosts?.sync?.current != null }
        assertEquals(false, model.preview)
        compose.onNodeWithText("自己的电脑").assertIsDisplayed()
        shot("guide")
        compose.runOnIdle { stage = "first" }
        compose.onNodeWithText("刷新状态").performScrollTo().performClick()
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.onboarding?.canCreateFirst == true }
        compose.onNodeWithText("创建派派").assertIsNotEnabled()
        compose.onNode(hasSetTextAction()).performClick().performTextInput("小禾")
        compose.onNode(hasSetTextAction()).assertIsFocused()
        compose.runOnIdle { compose.activity.window.insetsController?.show(android.view.WindowInsets.Type.ime()) }
        compose.waitUntil(5_000) {
            compose.activity.window.decorView.rootWindowInsets?.isVisible(android.view.WindowInsets.Type.ime()) == true
        }
        shot("keyboard")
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
            offline = false
            model.reconnectRealtime()
        }
        connect()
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
        compose.onNodeWithText("派派详情").assertDoesNotExist()
        shot("memory")
        stream?.close()
        compose.waitUntil(10_000) { model.hosts!!.sync.current == null }
        compose.onNodeWithText(content).assertDoesNotExist()
        compose.onNodeWithText("正在确认设备状态…").assertExists()
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
            model.page = Page.Nodes
        }
        connect()
        compose.waitUntil(10_000) { model.hosts!!.sync.current != null && model.display.english() }
        compose.onNodeWithTag("node-row-desk-1").assertIsDisplayed()
        compose.onNodeWithText("Personal Cloud Space").assertDoesNotExist()
        compose.onNodeWithText("Token Usage").assertDoesNotExist()
        assertEquals("", model.workspace.defaultUploadNodeId)
        shot("devices")
        compose.onNodeWithTag("host-add").performClick()
        compose.onNodeWithText("Your own server").performClick()
        compose.onNodeWithText("Connect a server").assertIsDisplayed()
        shot("server")
        compose.runOnIdle { model.error?.let { throw it } }
        assertEquals(emptyList<String>(), legacyRequests)
    }
}
