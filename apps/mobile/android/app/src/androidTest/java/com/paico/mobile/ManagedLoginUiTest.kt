package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.espresso.Espresso
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.runBlocking
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import java.net.InetAddress
import java.util.Base64
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit

/** Real terminal socket, synthetic frames and readiness. Never opens an external URL. */
@OptIn(ExperimentalTestApi::class)
class ManagedLoginUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun deviceCode() = exercise("codex")
    @Test fun urlOnly() = exercise("claude")
    @Test fun expired() = exercise("kimi")

    private fun exercise(engine: String) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val clipboard = TestClipboard()
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.clipboard = clipboard
            model.changeLanguage(Language.en)
            model.enterPreview()
        }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val node = mutableStateOf(model.workspace.nodes.first { it.node_id == "demo-mac" }.copy(agent_probes = emptyList()))
        var closed = 0
        val showing = mutableStateOf(true)
        val peers = LinkedBlockingQueue<WebSocket>()
        val wire = LinkedBlockingQueue<String>()
        MockWebServer().use { server ->
            server.start(InetAddress.getByName("127.0.0.1"), 0)
            val gateway = Gateway("http://127.0.0.1:${server.port}")
            val auth = AuthClient(gateway, object : SessionStore {
                override fun read() = TokenSession("synthetic", "test@example.test", System.currentTimeMillis() + 600_000,
                    gateway.transport, gateway.clientId)
                override fun write(session: TokenSession) {}
                override fun clear() {}
            })
            runBlocking { assertNotNull(auth.restore()) }
            server.enqueue(MockResponse().setBody("""{"ticket":"fixture"}"""))
            server.enqueue(MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) { peers.add(webSocket) }
                override fun onMessage(webSocket: WebSocket, text: String) { wire.add(text) }
                override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                    webSocket.close(code, null)
                    wire.add("closed")
                }
            }))
            val api = DeviceApi(auth)
            compose.setContent {
                LinearTheme(false) {
                    if (showing.value) ManagedLoginDialog(model, api, node.value, engine) { showing.value = false; closed++ }
                }
            }
            val socket = requireNotNull(peers.poll(8, TimeUnit.SECONDS))
            assertEquals("/api/v1/nodes/demo-mac/session-ticket", server.takeRequest().path)
            assertEquals("/ws/terminal/demo-mac?ticket=fixture&login=$engine", server.takeRequest().path)
            assertEquals(TerminalProtocol.resize(24, 80), wire.poll(5, TimeUnit.SECONDS))
            fun output(text: String) {
                val data = Base64.getEncoder().encodeToString(text.toByteArray())
                check(socket.send(json("type" to "terminal_output", "data" to data).toString()))
            }
            fun tag(id: String) = compose.onNodeWithTag("agent-login-$id")
            fun waitTag(id: String) = compose.waitUntil(5_000) {
                compose.onAllNodesWithTag("agent-login-$id").fetchSemanticsNodes().isNotEmpty()
            }
            tag("close").assertIsDisplayed()
            Espresso.pressBack()
            tag("close").assertIsDisplayed()
            when (engine) {
                "codex" -> {
                    output("Welcome to Codex\r\n\u001b[94mhttps://auth.openai.com/\r\ncodex/device\u001b[0m\r\nDEMO-")
                    tag("authorize").assertDoesNotExist()
                    output("\r\n12345\r\n")
                    waitTag("code")
                    tag("code").assertTextEquals("DEMO-12345")
                    output("progress\r\n".repeat(2000))
                    compose.runOnIdle { model.setActive(false) }
                    tag("code").assertDoesNotExist()
                    tag("close").assertExists()
                    compose.runOnIdle { model.setActive(true) }
                    tag("code").assertTextEquals("DEMO-12345")
                    compose.onNodeWithText("Ctrl+C").assertDoesNotExist()
                    compose.onNodeWithText("Continue interactive sign-in").assertDoesNotExist()
                    InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_TAB)
                    tag("copy").performSemanticsAction(SemanticsActions.RequestFocus)
                    tag("copy").assertIsFocused().performKeyInput { pressKey(Key.Enter) }
                    assertEquals("DEMO-12345", clipboard.text)
                    tag("copy").performKeyInput { pressKey(Key.Tab) }
                    tag("authorize").assertIsFocused()
                    captureUxScreenshot("codex-focus")
                    tag("close").performClick()
                }
                "claude" -> {
                    output("https://claude.ai/oauth/authorize?client_id=test&redirect_uri=fixture\r\n")
                    waitTag("authorize")
                    tag("code").assertDoesNotExist()
                    tag("copy").assertDoesNotExist()
                    compose.onNodeWithText("Sign in using your browser, then return here.").assertIsDisplayed()
                    captureUxScreenshot("claude-url")
                    compose.runOnIdle { node.value = node.value.copy(agent_probes = listOf(AgentProbe("codex", true, true, status = "ready"))) }
                    tag("close").assertIsDisplayed()
                    compose.runOnIdle { node.value = node.value.copy(agent_probes = listOf(AgentProbe(engine, true, true, status = "ready"))) }
                }
                "kimi" -> {
                    output("https://www.kimi.com/device?user_code=DEMO-1234\r\n")
                    waitTag("code")
                    tag("code").assertTextEquals("DEMO-1234")
                    socket.send(json("type" to "terminal_close", "error" to "expired").toString())
                    compose.waitUntil(5_000) { compose.onAllNodesWithTag("agent-login-code").fetchSemanticsNodes().isEmpty() }
                    tag("authorize").assertDoesNotExist()
                    Espresso.pressBack()
                    captureUxScreenshot("kimi-expired")
                    tag("close").assertIsDisplayed().performClick()
                }
            }
            compose.waitUntil(5_000) { !showing.value }
            tag("close").assertDoesNotExist()
            assertEquals(1, closed)
            assertEquals(TerminalProtocol.close(), wire.poll(5, TimeUnit.SECONDS))
            assertEquals("closed", wire.poll(5, TimeUnit.SECONDS))
            assertEquals(2, server.requestCount)
            api.close()
        }
    }
}
