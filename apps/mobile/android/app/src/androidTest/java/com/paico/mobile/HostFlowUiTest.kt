package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.ui.Modifier
import androidx.lifecycle.viewModelScope
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import kotlinx.coroutines.CompletableDeferred
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.material3.Text
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.unit.dp
import androidx.compose.ui.semantics.SemanticsProperties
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
abstract class HostFlowFixture {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    private val events = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).apply { soTimeout = 10_000 }
    internal var stream: Socket? = null

    @After fun close() {
        events.close()
        stream?.close()
    }

    internal fun connect() {
        stream?.close()
        val socket = events.accept()
        stream = socket
        val lines = socket.getInputStream().bufferedReader()
        assertEquals("GET /notifications/stream HTTP/1.1", lines.readLine())
        while (lines.readLine().isNotEmpty()) Unit
        socket.getOutputStream().write(("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n" +
            "event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n").toByteArray())
    }

    internal fun shot(scene: String) {
        compose.waitForIdle()
        captureUxScreenshot("host-flow-$scene")
    }

    internal fun render(model: AppModel, content: @androidx.compose.runtime.Composable () -> Unit) = compose.setContent {
        val dark = model.display.appearance == Appearance.dark
        SideEffect {
            val bars = compose.activity.window.insetsController
            val light = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
            bars?.setSystemBarsAppearance(if (dark) 0 else light, light)
        }
        LinearTheme(dark) { content() }
    }

    internal val legacyRequests = mutableListOf<String>()

    internal fun restoredModel(endpoint: Endpoint, extensions: HostExtensions? = null): AppModel {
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

    internal class AcquisitionEndpoint(initial: String) : Endpoint by PreviewEndpoint(false) {
        val cases = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject
        }
        @Volatile var stage = initial
        @Volatile var guide: Boolean? = initial != "complete"
        @Volatile var dismissals = 0
        @Volatile var extra = false
        @Volatile var grant = true
        @Volatile var reads = 0
        private val preview = PreviewEndpoint(false)

        override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
            check(path != "/api/v1/bots/first")
            if (path == "/api/v1/workspace/onboarding") {
                assertEquals("PATCH", method)
                assertEquals(json("dismissed" to true), body)
                dismissals++
                guide = false
                return json("show_onboarding_guide" to false)
            }
            if (method == "GET" && path.endsWith("/connectors")) return com.google.gson.JsonArray()
            if (path.substringBefore('?') !in setOf("/api/v1/workspace", "/api/v1/workspace/delta"))
                return preview.request(path, method, body)
            assertEquals("GET", method)
            reads++
            fun response(key: String) = cases.obj(key)!!.obj("body")!!.deepCopy()
            return response(stage).apply {
                guide?.let { addProperty("show_onboarding_guide", it) }
                if (stage == "managed") rows("nodes").single().addProperty("owned", true)
                val setup = obj("onboarding")!!
                setup.add("extensions", json("host_acquisition" to grant, "node.list.banner" to grant))
                if (stage == "first") {
                    val desk = response("complete").rows("nodes").single().apply { remove("host_bot_ids") }
                    add("nodes", gson.toJsonTree(listOf(desk)))
                }
                if (extra) {
                    val other = response("managed").rows("nodes").single().apply {
                        addProperty("owned", true)
                        addProperty("name", "第二台设备")
                    }
                    getAsJsonArray("nodes").add(other)
                    setup.getAsJsonArray("configured_host_node_ids").add("host-3")
                    setup.getAsJsonArray("ready_host_node_ids").add("host-3")
                }
            }
        }
    }

}

class HostFlowUiTest : HostFlowFixture() {
    @Test fun deviceDetailOrder() {
        val page = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject.obj("complete")!!.obj("body")!!
        }
        val desk = page.rows("nodes").single()
        val gib = 1L shl 30
        desk.addProperty("name", "Mac Studio")
        desk.addProperty("alias", "Studio")
        desk.addProperty("os_version", "macOS 15.4")
        desk.add("metrics", gson.toJsonTree(NodeMetrics(cpu_percent = 22.0, memory_used_bytes = 8*gib, memory_total_bytes = 32*gib,
            disks = listOf(DeviceDisk("1", "System", 66*gib, 256*gib, 190*gib), DeviceDisk("2", "External", 80*gib, 128*gib, 48*gib)))))
        desk.add("tools", gson.toJsonTree(listOf(DeviceTool.preview(DeviceTool.State.NotInstalled))))
        val chat = ModelSelection("openai", "nova", engine = "codex")
        val row = ModelOption("openai", "OpenAI", "nova", "Nova", emptyList(), emptyList(), true, true, "codex")
        desk.add("model_catalog", gson.toJsonTree(listOf(row, row.copy(model = "atlas", model_label = "Atlas"))))
        desk.add("default_chat_model", chat.wire())
        desk.add("default_worker_model", chat.copy(model = "atlas").wire())
        val preview = PreviewEndpoint(false)
        val model = restoredModel(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when (path.substringBefore('?')) {
                "/api/v1/workspace", "/api/v1/workspace/delta" -> page.deepCopy()
                "/api/v1/nodes/desk-1/secrets" -> json("node_id" to "desk-1", "online" to true, "secrets" to emptyList<String>())
                else -> preview.request(path, method, body)
            }
        })
        connect()
        compose.waitUntil(12_000) { model.signedIn && model.hosts?.sync?.current != null }
        compose.runOnIdle { model.page = Page.Nodes; model.hosts!!.selectedNode.value = "desk-1" }
        render(model) { AppShell(model) }
        fun tag(id: String) = compose.onNodeWithTag(id)
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("secret-add").fetchSemanticsNodes().isNotEmpty() }
        compose.onAllNodesWithTag("storage-breakdown").assertCountEquals(2)
        compose.onNodeWithText("macOS 系统权限").assertDoesNotExist()
        compose.onNodeWithText("清理缓存").assertDoesNotExist()
        val actions = listOf("manage-agents", "device-tool-add", "secret-add").map(::tag)
        val order = listOf(compose.onNodeWithText("设备信息"), compose.onNodeWithText("存储空间"),
            compose.onNodeWithText("System"), compose.onNodeWithText("External"), tag("model-chat"), tag("model-worker")) + actions
        check(order.map { it.getUnclippedBoundsInRoot().top }.zipWithNext().all { (a, b) -> a < b })
        shot("detail-info")
        for (button in actions) {
            button.performScrollTo().assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
            assertEquals(actions.first().getUnclippedBoundsInRoot().right, button.getUnclippedBoundsInRoot().right)
        }
        shot("detail-actions")
        tag("model-worker").performScrollTo().performClick()
        tag("model-save").performScrollTo().assertIsDisplayed()
        shot("detail-worker")
        compose.onNodeWithText("取消").performClick()
        compose.runOnIdle { model.changeAppearance(Appearance.dark); model.changeLanguage(Language.en) }
        tag("secret-add").performScrollTo()
        shot("detail-actions-dark")
        compose.onNodeWithText("Device Info").performScrollTo()
        shot("detail-info-dark")
    }

    @Test fun deviceSecrets() {
        val page = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject.obj("complete")!!.obj("body")!!
        }
        val desk = page.rows("nodes").single()
        desk.addProperty("name", "Mac Studio")
        val probes = desk.getAsJsonArray("agent_probes")
        for (engine in listOf("claude", "agy", "gemini", "kimi", "pi-agent", "opencode", "qwen"))
            probes.add(json("engine" to engine, "managed" to true, "found" to false, "status" to "not_installed"))
        val preview = PreviewEndpoint(false)
        val route = "/api/v1/nodes/desk-1/secrets"
        val dummy = " " + java.util.UUID.randomUUID() + " "
        val variable = "MY_API_KEY"
        val meta = json("name" to variable, "description" to "Build", "updated_at" to "2026-01-02T03:04:05Z")
        var rows = emptyList<JsonObject>()
        var reads = 0
        var writes = 0
        var offline = false
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when {
                path.substringBefore('?') in setOf("/api/v1/workspace", "/api/v1/workspace/delta") -> page.deepCopy()
                path == route && method == "GET" -> {
                    reads++
                    if (offline) throw ApiFailure(503, json("code" to "node_offline"))
                    json("node_id" to "desk-1", "online" to true, "secrets" to rows)
                }
                path == "$route/$variable" && method == "PUT" -> {
                    check(body?.get("value")?.asString == dummy)
                    if (body?.get("create_only")?.asBoolean == true) {
                        if (rows.isNotEmpty()) throw ApiFailure(409, json("code" to "secret_exists"))
                    } else check(rows.isNotEmpty() && !body!!.has("create_only"))
                    if (++writes == 2) throw ApiFailure(500, json("message" to "internal diagnostic"))
                    rows = listOf(meta)
                    meta
                }
                path == "$route/$variable" && method == "DELETE" -> {
                    writes++
                    rows = emptyList()
                    json()
                }
                else -> preview.request(path, method, body)
            }
        }
        val model = restoredModel(endpoint)
        connect()
        compose.waitUntil(12_000) { model.signedIn && model.hosts?.sync?.current != null }
        val client = model.hosts!!
        compose.runOnIdle { model.page = Page.Nodes; client.selectedNode.value = "desk-1" }
        render(model) { AppShell(model) }
        fun tag(key: String) = compose.onNodeWithTag("secret-$key", useUnmergedTree = true)
        fun tap(key: String) { tag(key).performScrollTo().performClick() }
        fun confirm() {
            tag("next").performClick()
            compose.onNode(hasAnyAncestor(isDialog()) and hasText(variable)).assertExists()
            compose.onNode(hasAnyAncestor(isDialog()) and hasText("Mac Studio")).assertExists()
            tag("confirm").performClick()
        }
        fun edit(key: String) {
            tap(key)
            if (key == "add") tag("name").performTextInput(variable) else tag("name").assertDoesNotExist()
            val field = tag("value")
            val semantics = field.fetchSemanticsNode().config
            check(SemanticsProperties.Password in semantics && SemanticsActions.CopyText !in semantics)
            tag("next").assertIsNotEnabled()
            field.performTextInput(dummy)
            tag("next").assertIsEnabled()
        }
        tag("add").performScrollTo().assertIsEnabled().assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
        compose.onNodeWithText("＋ 添加").assertExists()
        compose.onNodeWithText("暂无环境变量").assertDoesNotExist()
        compose.onNodeWithText("环境变量").assertExists()
        repeat(6) {
            compose.runOnIdle { client.sync.connectionReady(false) }
            compose.onNodeWithText("＋ 添加").assertIsEnabled()
            tap("add")
            tag("value").assertDoesNotExist()
            compose.runOnIdle {
                client.sync.connectionReady(true)
                check(client.sync.finish(client.sync.begin()!!, page) == HostResult.Applied)
            }
            compose.onNodeWithText("＋ 添加").assertIsEnabled()
        }
        assertEquals(1, reads)
        assertEquals(0, writes)
        val help = compose.onNodeWithText("可添加 API Key、令牌等。值仅在这台设备上加密保存，执行任务时安全注入，不在云端存储。")
        help.assertDoesNotExist()
        compose.onNodeWithContentDescription("环境变量使用说明").performClick()
        help.assertExists()
        tag("value").assertDoesNotExist()
        shot("secrets-help")
        compose.onNodeWithText("关闭").performClick()
        shot("secrets-empty")
        compose.onNodeWithTag("manage-agents").performScrollTo()
        compose.onNodeWithText("Claude Code").assertDoesNotExist()
        compose.onNodeWithText("Codex").performScrollTo()
        shot("only-codex")
        // Capture metadata before opening any secure dialog, including the empty editor.
        compose.runOnIdle {
            rows = listOf(meta) + json("name" to "DATA_PIPELINE_RELEASE_AUTOMATION_KEY",
                "description" to "Automated tests · build and release", "updated_at" to "2026-01-01T00:00:00Z")
            client.selectedNode.value = ""
        }
        compose.runOnIdle { client.selectedNode.value = "desk-1" }
        for (language in listOf(Language.zh, Language.en)) for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(theme) }
            tag("delete-DATA_PIPELINE_RELEASE_AUTOMATION_KEY").performScrollTo()
            shot("secrets-${language.name}-${theme.name}")
        }
        compose.runOnIdle { client.selectedNode.value = ""; offline = true }
        compose.runOnIdle { client.selectedNode.value = "desk-1" }
        compose.onNodeWithText("Device offline. You can’t view or change environment variables on this device right now.").performScrollTo()
        tag("add").assertDoesNotExist()
        shot("secrets-offline")
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
        compose.onNodeWithText("设备离线，暂无法查看或修改本机环境变量").performScrollTo()
        shot("secrets-offline-zh")
        compose.runOnIdle { model.changeLanguage(Language.en) }
        compose.runOnIdle { client.selectedNode.value = ""; rows = emptyList(); offline = false }
        compose.runOnIdle { client.selectedNode.value = "desk-1" }
        edit("add")
        val editor = tag("value").fetchSemanticsNode().id
        repeat(10) { frame ->
            val revision = "download-$frame"
            compose.runOnIdle {
                desk.addProperty("host_revision", revision)
                probes[1].asJsonObject.add("progress", json("action" to "install", "bytes" to frame, "total" to 20))
            }
            repeat(4) { nodeEvent(model, "node.updated"); nodeEvent(model, "bot.updated") }
            compose.waitUntil(10_000) { client.sync.current?.nodes?.get("desk-1")?.revision == revision }
            assertEquals(editor, tag("value").fetchSemanticsNode().id)
            tag("next").assertIsEnabled()
        }
        compose.runOnIdle { rows = listOf(meta) }
        confirm()
        compose.onNodeWithText("This variable name already exists.").assertExists()
        tag("next").assertIsNotEnabled()
        tag("cancel").performClick()
        compose.runOnIdle { client.selectedNode.value = "" }
        compose.runOnIdle { client.selectedNode.value = "desk-1" }
        tag("update-$variable").assertExists()
        assertEquals(0, writes)
        edit("update-$variable")
        confirm()
        assertEquals(1, writes)
        edit("update-$variable")
        confirm()
        compose.onNodeWithText("internal diagnostic").assertDoesNotExist()
        assertEquals(2, writes)
        tap("add")
        tag("name").performTextInput(variable)
        tag("next").assertIsNotEnabled()
        tag("cancel").performClick()
        tap("delete-$variable")
        tag("cancel").performClick()
        assertEquals(2, writes)
        tap("delete-$variable")
        tag("confirm").performClick()
        compose.onNodeWithText("No environment variables yet").assertDoesNotExist()
        compose.onNodeWithText("＋ Add").assertIsEnabled()
        assertEquals(3, writes)
        edit("add")
        confirm()
        tag("update-$variable").assertExists()
        compose.onNodeWithText("＋ Add").assertDoesNotExist()
        assertEquals(4, writes)
        val count = reads
        compose.runOnIdle { client.sync.connectionReady(false) }
        tag("update-$variable").assertIsEnabled().performClick()
        tag("value").assertDoesNotExist()
        compose.onNodeWithText(variable).assertExists()
        compose.runOnIdle { client.sync.connectionReady(true); check(client.sync.finish(client.sync.begin()!!, page) == HostResult.Applied) }
        tag("add").assertIsEnabled()
        assertEquals(count, reads)
        edit("update-$variable")
        compose.runOnIdle { client.sync.finish(client.sync.begin()!!, null, denied = true) }
        tag("value").assertDoesNotExist()
        compose.onNodeWithText(variable).assertDoesNotExist()
        compose.onNodeWithText("You don’t have permission to manage environment variables on this device.").assertExists()
        assertEquals(4, writes)
    }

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
            acquisition = mapOf(HostSlot.NodeListBanner to { if (visible.value) NodeListAction("设备提示", { DeviceIcon("server") }) {} }),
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
        banner.assertIsDisplayed().assertHasClickAction().assertHeightIsAtLeast(48.dp)
        row.assertDoesNotExist()
        shot("banner-empty")
        compose.runOnIdle { empty = false; model.refreshHosts() }
        compose.waitUntil(10_000) { model.workspace.nodes.isNotEmpty() }
        compose.onAllNodesWithText("设备提示").assertCountEquals(1)
        val bounds = banner.getUnclippedBoundsInRoot()
        check(bounds.top >= row.getUnclippedBoundsInRoot().bottom)
        check(bounds.top >= compose.onNodeWithTag("node-row-host-3").getUnclippedBoundsInRoot().bottom)
        assertEquals(row.getUnclippedBoundsInRoot().left, bounds.left)
        banner.performClick()
        assertEquals("", model.hosts!!.selectedNode.value)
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

    private fun settingsModel(grant: () -> Boolean, extensions: HostExtensions): AppModel {
        val snapshot = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject.obj("complete")!!.obj("body")!!
        }
        val preview = PreviewEndpoint(false)
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.substringBefore('?') !in setOf("/api/v1/workspace", "/api/v1/workspace/delta"))
                    return preview.request(path, method, body)
                return snapshot.deepCopy().apply {
                    obj("onboarding")!!.add("extensions", json("account_extensions" to grant()))
                }
            }
        }
        val model = restoredModel(endpoint, extensions)
        connect()
        compose.waitUntil(10_000) { model.hosts?.sync?.current != null }
        return model
    }

    @Test fun accountUsage() {
        val live = mutableStateOf(true)
        var revision = 0L
        lateinit var store: AccountUsageStore
        val mounted = mutableStateOf(true)
        val large = mutableStateOf(false)
        val first = CompletableDeferred<UsageAllowance>()
        val week = CompletableDeferred<PeriodUsage>()
        val reads = mutableListOf<Int>()
        var summaries = 0
        var grant = true
        lateinit var model: AppModel
        model = settingsModel({ grant }, HostExtensions(mapOf(HostSlot.Account to {
            AccountUsageCard(model, store, { live.value }, {
                summaries++
                when (revision) {
                    0L -> first.await()
                    1L -> error("unavailable")
                    2L -> null
                    else -> UsageAllowance(1_234_567_890_123, 9_000_000_000_000)
                }
            }, { days ->
                reads += days
                when (days) {
                    1 -> PeriodUsage(0, 0, emptyMap())
                    7 -> week.await()
                    else -> PeriodUsage(999_949, 1_050, mapOf("Atlas-Research-Large-Context-2026-12" to 988_064, "Model B" to 12_935))
                }
            })
        })))
        store = AccountUsageStore(model.viewModelScope)
        val account = model.hosts!!.sync.account
        val profile = PreviewAccountEndpoint()
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        check((compose.activity.resources.configuration.screenWidthDp >= 600) == wide)
        render(model) {
            val density = LocalDensity.current
            CompositionLocalProvider(LocalDensity provides if (large.value) Density(density.density, 1.5f) else density) {
                if (mounted.value) {
                    if (wide) AccountCenter(model, true, profile::request) {} else Box(Modifier.systemBarsPadding()) { MeScreen(model) }
                }
            }
        }
        val card = compose.onNodeWithTag("account-usage")
        val sheet = compose.onNodeWithTag("account-usage-sheet")
        val next = if (wide) compose.onNodeWithTag("account-signout") else compose.onNodeWithText("扩展")
        card.assertDoesNotExist()
        val without = next.getUnclippedBoundsInRoot()
        assertEquals(null, HostExtensions().resolve(HostSlot.Account, model.hosts!!.sync))
        shot("usage-none")
        compose.runOnIdle { store.update(account) }
        card.assertHasClickAction().assertHeightIsAtLeast(48.dp)
        val initial = card.getUnclippedBoundsInRoot()
        val hero = compose.onNodeWithTag(if (wide) "account-profile" else "me-identity").getUnclippedBoundsInRoot()
        assertEquals(hero.left, initial.left)
        assertEquals(hero.right, initial.right)
        check(initial.top > hero.bottom)
        if (!wide) {
            check(initial.top - hero.bottom <= 2.dp)
            card.assertTextEquals("Token 用量")
        }
        fun homeSummary(value: String) {
            val label = compose.onNodeWithText(value)
            if (wide) label.assertIsDisplayed() else label.assertDoesNotExist()
        }
        val below = next.getUnclippedBoundsInRoot()
        check(below.top > initial.bottom)
        assertEquals(emptyList<Int>(), reads)
        shot("usage-loading")
        compose.runOnIdle { first.complete(UsageAllowance(0, 1_000_000)) }
        homeSummary("累计已用 0 / 额度 1,000,000")
        shot("usage-zero")
        repeat(3) {
            compose.runOnIdle { live.value = false }
            assertEquals(below, next.getUnclippedBoundsInRoot())
            compose.runOnIdle { live.value = true }
            assertEquals(below, next.getUnclippedBoundsInRoot())
        }
        compose.runOnIdle { mounted.value = false }
        card.assertDoesNotExist()
        compose.runOnIdle { mounted.value = true }
        homeSummary("累计已用 0 / 额度 1,000,000")
        assertEquals(1, summaries)
        card.performClick()
        if (!wide) compose.onNodeWithText("累计已用 0 / 额度 1,000,000").assertIsDisplayed()
        compose.onNodeWithText("周期总量").assertIsDisplayed()
        compose.runOnIdle { live.value = false }
        compose.onNodeWithText("近 7 天").performClick()
        compose.onNodeWithText("等待连接…").assertIsDisplayed()
        assertEquals(listOf(1), reads)
        compose.runOnIdle { live.value = true }
        compose.onNodeWithText("近 30 天").performClick()
        compose.onNodeWithText("近 7 天").performClick()
        compose.onNodeWithText("近 30 天").performClick()
        compose.runOnIdle { week.complete(PeriodUsage(70, 0, mapOf("Week" to 70))) }
        for (text in listOf("1.0M", "999.9K", "1.1K", "988.1K", "12.9K")) {
            compose.onNodeWithText(text).assertIsDisplayed()
        }
        compose.onNodeWithText("Week").assertDoesNotExist()
        assertEquals(listOf(1, 7, 30), reads)
        shot("usage-detail")
        val nextLogin = account.copy(authEpoch = account.authEpoch + 1)
        compose.runOnIdle { store.update(nextLogin) }
        sheet.assertDoesNotExist()
        assertEquals(2, summaries)
        compose.runOnIdle { revision++; store.update(nextLogin, revision) }
        homeSummary("用量暂时不可用")
        assertEquals(below, next.getUnclippedBoundsInRoot())
        shot("usage-error")
        compose.runOnIdle { revision++; store.update(nextLogin, revision) }
        homeSummary("暂无用量记录")
        assertEquals(below, next.getUnclippedBoundsInRoot())
        compose.runOnIdle { store.update(null) }
        assertEquals(without, next.getUnclippedBoundsInRoot())
        val other = account.copy(userId = "another")
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
            large.value = true
            store.update(other, revision)
        }
        val empty = card.getUnclippedBoundsInRoot()
        compose.runOnIdle { revision = 0; store.update(other, revision) }
        homeSummary("All-time used 0 / Limit 1,000,000")
        assertEquals(empty, card.getUnclippedBoundsInRoot())
        compose.runOnIdle { revision = 3; store.update(other, revision) }
        homeSummary("All-time used 1234567.9M / Limit 9,000,000,000,000")
        shot("usage-large")
        card.performClick()
        if (!wide) compose.onNodeWithText("All-time used 1234567.9M / Limit 9,000,000,000,000").assertIsDisplayed()
        compose.onNodeWithText("Last 30 days").performClick()
        for (text in listOf("1.0M", "999.9K", "1.1K", "988.1K", "12.9K")) {
            compose.onNodeWithText(text).assertIsDisplayed()
        }
        shot("usage-detail-large")
        compose.runOnIdle { grant = false; model.refreshHosts() }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.onboarding?.extensions?.isEmpty() == true }
        sheet.assertDoesNotExist()
        card.assertDoesNotExist()
        assertEquals(emptyList<String>(), legacyRequests)
    }

    @Test fun settingsRevokeExtensionsWithoutRedirectingFiles() {
        var grant = true
        val model = settingsModel({ grant }, HostExtensions(mapOf(
            HostSlot.Account to { Text("账号示例") }
        )))
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        if (!wide) compose.runOnIdle { model.page = Page.Me }
        val profile = PreviewAccountEndpoint()
        render(model) { if (wide) AccountCenter(model, true, profile::request) {} else AuthStateContent(model) }
        val account = compose.onNodeWithText("账号示例")
        account.assertIsDisplayed()
        compose.onNodeWithTag("usage-entry").assertDoesNotExist()
        val tasks = compose.onNodeWithTag("me-entry-Tasks")
        if (wide) tasks.assertDoesNotExist() else tasks.assertTouchTarget()
        shot("settings-enabled")
        compose.runOnIdle { grant = false; model.refreshHosts() }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.onboarding?.extensions?.isEmpty() == true }
        account.assertDoesNotExist()
        if (wide) tasks.assertDoesNotExist() else tasks.assertTouchTarget()
        shot("settings-revoked")
        assertEquals(emptyList<String>(), legacyRequests)
    }

    @Test fun restoredTaskDoesNotCoverHomeLink() {
        val model = settingsModel({ false }, HostExtensions())
        render(model) { AuthStateContent(model) }
        compose.runOnIdle {
            model.page = Page.Tasks
            model.taskDetail = Task("fixture", title = "原任务", code = "T-001")
        }
        compose.onNodeWithTag("task-detail").assertIsDisplayed()
        compose.runOnIdle { model.receivePushLink("skiff://home") }
        compose.waitUntil(10_000) { model.page == Page.Bots }
        compose.onNodeWithTag("task-detail").assertDoesNotExist()
        shot("push-home")
        compose.runOnIdle { model.page = Page.Tasks }
        val query = compose.onNodeWithTag("tasks-query")
        query.performTextReplacement("T-909")
        query.performImeAction()
        compose.runOnIdle { model.setActive(false); model.setActive(true) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.sync?.current != null }
        query.assertTextContains("T-909")
        shot("reconnected")
        compose.runOnIdle {
            model.taskDetail = Task("fixture", title = "原任务", code = "T-001")
            model.logout()
        }
        compose.waitUntil(10_000) { !model.signedIn && !model.busy }
        assertEquals(null, model.taskDetail)
        assertEquals(Page.Bots, model.page)
        compose.enterPreviewIfSignedOut(model)
        compose.runOnIdle { model.page = Page.Tasks }
        query.assertTextContains("")
        compose.onNodeWithTag("all-tasks").assertIsDisplayed()
        shot("other-account")
    }

    @Test fun workspaceBeforeDevicesAndNoGuessedGuide() {
        val api = AcquisitionEndpoint("zero").apply { guide = null }
        val release = CompletableDeferred<Unit>()
        var failing = true
        val model = restoredModel(object : Endpoint by api {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/nodes/register-device") release.await()
                if (path.startsWith("/api/v1/workspace?") && failing) throw ApiFailure(400)
                return api.request(path, method, body)
            }
        })
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.signedIn && !model.loading && !model.busy }
        compose.onNodeWithTag("create-pai").assertIsDisplayed().assertIsEnabled()
        compose.onNodeWithText("还没有派派").assertDoesNotExist()
        compose.onNode(isDialog()).assertDoesNotExist()
        shot("before-registration")
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithText("添加设备").assertIsDisplayed()
        release.complete(Unit)
        compose.waitUntil(10_000) { model.hosts!!.failed }
        compose.onNodeWithText("添加设备").performClick()
        compose.onNodeWithText("自己的电脑").assertIsDisplayed()
        compose.onNodeWithText("关闭").performClick()
        compose.runOnIdle { model.page = Page.Bots; failing = false }
        nodeEvent(model, "node.updated")
        compose.waitUntil(10_000) { model.hosts!!.sync.current != null }
        compose.onNode(isDialog()).assertDoesNotExist()
        compose.onNodeWithTag("empty-new-pai").performClick()
        compose.onNodeWithTag("pai-name").performTextInput("保留草稿")
        Espresso.closeSoftKeyboard()
        api.guide = false
        nodeEvent(model, "profile.updated")
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.showGuide == false }
        compose.onNodeWithTag("pai-name").assertTextContains("保留草稿")
        compose.onNodeWithContentDescription("取消").performClick()
        compose.onNodeWithTag("empty-new-pai").assertIsDisplayed()
        assertEquals(0, api.dismissals)
    }

    @Test fun dismissGuideAndReenter() {
        val api = AcquisitionEndpoint("zero")
        lateinit var callback: (String) -> Unit
        val model = restoredModel(api, HostExtensions(acquisition = mapOf(HostSlot.Acquire to { context ->
            SideEffect { callback = context.onHostAcquired }
        })))
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.guide == GuideStep.Device }
        fun shotFor(language: Language, appearance: Appearance) {
            compose.runOnIdle {
                model.changeAppearance(appearance)
                if (model.display.language != language) model.changeLanguage(language)
            }
            compose.waitUntil(10_000) { model.display.language == language && !model.busy }
            compose.onNodeWithText(if (language == Language.zh) "暂不" else "Not now").assertIsDisplayed()
            shot("guide-${language.name}-${appearance.name}")
        }
        shotFor(Language.zh, Appearance.light)
        shotFor(Language.zh, Appearance.dark)
        shotFor(Language.en, Appearance.dark)
        shotFor(Language.en, Appearance.light)
        compose.onNodeWithText("Your computer").performClick()
        Espresso.pressBack()
        compose.onNodeWithText("Your own server").assertIsDisplayed()
        assertEquals(0, api.dismissals)
        Espresso.pressBack()
        compose.onNode(isDialog()).assertDoesNotExist()
        compose.waitUntil(5_000) { api.dismissals == 1 }
        compose.runOnIdle { callback("desk-1"); check(!model.hosts!!.sync.awaitingAcquisition) }
        compose.runOnIdle { model.setActive(false); model.setActive(true) }
        connect()
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.showGuide == false }
        compose.onNode(isDialog()).assertDoesNotExist()
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithText("Add device").assertIsDisplayed().performClick()
        compose.onNodeWithText("Your own server").performClick()
        compose.onNodeWithText("Close").assertIsDisplayed().performClick()
        assertEquals(1, api.dismissals)
        shot("devices-empty")
    }

    @Test fun remoteDismissalWinsAcrossReconnect() {
        val api = AcquisitionEndpoint("zero")
        val model = restoredModel(api)
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.guide == GuideStep.Device }
        compose.onNodeWithText("自建 Server").performClick()
        stream?.close()
        compose.waitUntil(10_000) { model.hosts!!.sync.current == null }
        compose.onNodeWithText("接入自建 Server").assertIsDisplayed()
        assertEquals(0, api.dismissals)
        api.guide = false
        connect()
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.showGuide == false }
        compose.onNode(isDialog()).assertDoesNotExist()
        api.guide = true
        nodeEvent(model, "profile.updated")
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.showGuide == true }
        compose.onNode(isDialog()).assertDoesNotExist()
        assertEquals(0, api.dismissals)
    }

    @Test fun cloudInviteAndRemoteCreation() {
        val api = AcquisitionEndpoint("managed")
        val model = restoredModel(api)
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.guide == GuideStep.Invite }
        compose.onNodeWithText("使用教学").assertIsDisplayed()
        compose.onNodeWithTag("pai-name").assertDoesNotExist()
        shot("cloud-invite")
        compose.onNodeWithTag("pai-guide-create").performClick()
        compose.onNodeWithTag("pai-name").performTextInput("保留本地内容")
        Espresso.closeSoftKeyboard()
        stream?.close()
        compose.waitUntil(10_000) { model.hosts!!.sync.current == null }
        compose.onNodeWithTag("pai-name").assertTextContains("保留本地内容")
        compose.onNodeWithText("创建").assertIsNotEnabled()
        connect()
        compose.waitUntil(10_000) { model.hosts!!.sync.current != null }
        compose.onNodeWithTag("pai-name").assertTextContains("保留本地内容")
        api.stage = "complete"
        api.guide = false
        nodeEvent(model, "bot.created")
        compose.waitUntil(10_000) { model.hosts!!.guide == GuideStep.Closed && model.workspace.bots.size == 1 }
        compose.onNode(isDialog()).assertDoesNotExist()
        compose.onNodeWithTag("member-row-" + "b".repeat(32)).assertIsDisplayed()
        assertEquals(Page.Bots, model.page)
        assertEquals(0, model.chatNavigation)
        assertEquals(0, api.dismissals)
        assertEquals("保留本地内容", model.activeRepository!!.paiDraft.name)
        shot("remote-pai")
    }

    @Test fun closeWhileCreatingNeverNavigates() = delayedCreation(exit = true)
    @Test fun creationEventBeforeResponseKeepsSetup() = delayedCreation(exit = false)

    private fun delayedCreation(exit: Boolean) {
        val api = AcquisitionEndpoint("first")
        val released = CompletableDeferred<Unit>()
        var creates = 0
        val model = restoredModel(object : Endpoint by api {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/bots" && method == "POST") {
                    creates++
                    released.await()
                    api.stage = "complete"
                    return json("id" to "b".repeat(32), "setup_status" to "ready")
                }
                return api.request(path, method, body)
            }
        })
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.guide == GuideStep.Invite }
        compose.onNodeWithTag("pai-guide-create").performClick()
        compose.onNodeWithTag("pai-name").performTextInput("Orbit")
        compose.onNodeWithTag("pai-purpose").performTextInput("整理计划")
        Espresso.closeSoftKeyboard()
        compose.onNodeWithText("创建").performSemanticsAction(SemanticsActions.OnClick) { it(); it() }
        compose.waitUntil(5_000) { creates == 1 }
        if (exit) {
            compose.onNodeWithContentDescription("取消").assertIsEnabled().performClick()
            compose.onNode(isDialog()).assertDoesNotExist()
        }
        api.guide = false
        // A targeted invalidation replaces the live view without revoking unrelated devices.
        val previous = model.hosts!!.sync.current!!
        nodeEvent(model, "bot.created")
        compose.waitUntil(5_000) { model.hosts!!.sync.current !== previous }
        released.complete(Unit)
        compose.waitUntil(10_000) { !model.busy && model.workspace.bots.isNotEmpty() }
        assertEquals(1, creates)
        assertEquals(1, api.dismissals)
        if (exit) {
            compose.onNode(isDialog()).assertDoesNotExist()
            compose.onNodeWithTag("member-list").assertIsDisplayed()
            assertEquals(null, model.hosts!!.waitingFor)
        } else {
            assertEquals("b".repeat(32), model.hosts!!.waitingFor)
            compose.onNodeWithTag("pai-setup-content").assertIsDisplayed()
            compose.onNode(hasContentDescription("返回") or hasContentDescription("关闭")).assertIsDisplayed().performClick()
            assertEquals(null, model.hosts!!.waitingFor)
        }
    }

    @Test fun firstAvatarIsDraftUntilCreation() {
        val model = restoredModel(AcquisitionEndpoint("first"))
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.onboarding?.canCreateFirst == true }
        compose.onNodeWithTag("pai-guide-create").performClick()
        val avatar = compose.onNodeWithTag("first-avatar")
        assertEquals("", model.activeRepository!!.paiDraft.avatar)
        shot("first-preview")
        avatar.performScrollTo().performClick()
        compose.awaitJellyEditor()
        assertEquals("true", compose.editorScript("state.color==='#388DE4' && state.yaw===-33 && state.tilt===-16"))
        assertEquals("true", compose.editorScript("matchMedia('(max-height:736px)').matches === (innerHeight<=736)"))
        val close = compose.onNode(hasContentDescription("关闭") and hasAnyAncestor(hasTestTag("jelly-top-bar")))
        compose.editorScript("document.querySelector('[data-style=\"8\"]').click()")
        fun editorShot(name: String) {
            // DOM readiness can precede the WebView's first composited frame.
            close.assertIsDisplayed()
            val title = compose.onNodeWithText("调整头像").assertIsDisplayed()
            val (x, y) = compose.editorPoint("capture", 0.25f)
            compose.waitUntil(5_000) {
                val pixels = compose.onNodeWithTag("jelly-editor").captureToImage().toPixelMap()
                val color = pixels[(pixels.width * x).toInt(), (pixels.height * y).toInt()]
                val bar = title.captureToImage().toPixelMap()
                color.blue - color.red > 0.25f && (0 until bar.width).any { bar[it, bar.height / 2].red < 0.5f }
            }
            shot(name)
        }
        editorShot("jelly-pai")
        close.performClick()
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("jelly-editor").fetchSemanticsNodes().isEmpty() }
        assertEquals("", model.activeRepository!!.paiDraft.avatar)
        avatar.performScrollTo().performClick()
        compose.awaitJellyEditor()
        compose.editorScript("document.querySelector('[data-style=\"3\"]').click();$('capture').click()")
        assertEquals("", model.activeRepository!!.paiDraft.avatar)
        compose.editorScript("$('save').click()")
        compose.waitUntil(5_000) { model.activeRepository!!.paiDraft.avatar.startsWith("jelly:1:388DE4:3:-3300:-1600:") }
        val draft = model.activeRepository!!.paiDraft.avatar
        shot("jelly-draft")
        avatar.performScrollTo().performClick()
        compose.awaitJellyEditor()
        assertEquals("true", compose.editorScript("state.acc===3"))
        editorShot("jelly-reopened")
        Espresso.pressBack()
        assertEquals(draft, model.activeRepository!!.paiDraft.avatar)
        compose.onNodeWithText("创建").assertIsNotEnabled()
    }

    @Test fun acquireAfterSseKeepsNameDraft() {
        val api = AcquisitionEndpoint("zero")
        lateinit var callback: (String) -> Unit
        val model = restoredModel(api, HostExtensions(acquisition = mapOf(HostSlot.Acquire to { context ->
            SideEffect { callback = context.onHostAcquired }
            Text("接入示例")
        })))
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.signedIn && !model.busy && model.hosts?.sync?.current != null }
        compose.onNodeWithText("接入示例").assertExists()
        val client = model.hosts!!
        api.stage = "first"
        api.grant = false
        val event = json("event_id" to "111", "type" to "node.registered", "user_id" to client.sync.account.userId,
            "resource_id" to "desk-1", "resource_type" to "node")
        stream!!.getOutputStream().write("id: 111\nevent: node.registered\ndata: $event\n\n".toByteArray())
        compose.waitUntil(10_000) { client.sync.current?.onboarding?.canCreateFirst == true }
        compose.onNodeWithText("接入示例").assertDoesNotExist()
        compose.onNodeWithTag("pai-guide-create").performClick()
        compose.onNodeWithTag("pai-name").performTextInput("保留草稿")
        Espresso.closeSoftKeyboard()
        val before = api.reads
        compose.runOnIdle {
            callback("desk-1")
            callback("other")
        }
        compose.waitUntil(10_000) { api.reads > before && !client.sync.awaitingAcquisition }
        compose.onNodeWithTag("pai-name").assertTextContains("保留草稿")
        compose.runOnIdle { callback("desk-1") }
        assertEquals(before + 1, api.reads)
        assertEquals(emptyList<String>(), legacyRequests)
        shot("acquired-name")
    }

    private var nextEvent = 112
    private fun nodeEvent(model: AppModel, type: String) {
        val id = (nextEvent++).toString()
        val bot = type.startsWith("bot.")
        val event = json("event_id" to id, "type" to type, "user_id" to model.hosts!!.sync.account.userId,
            "resource_id" to if (bot) "b".repeat(32) else "desk-1", "resource_type" to if (bot) "bot" else "node")
        stream!!.getOutputStream().write("id: $id\nevent: $type\ndata: $event\n\n".toByteArray())
    }

    @Test fun bannerWaitsForExactNodeAndHonorsNavigation() {
        val api = AcquisitionEndpoint("complete")
        lateinit var callback: (String) -> Unit
        val model = restoredModel(api, HostExtensions(acquisition = mapOf(HostSlot.NodeListBanner to { context ->
            SideEffect { callback = context.onHostAcquired }
            Text("设备示例")
        })))
        connect()
        compose.waitUntil(10_000) { model.signedIn && !model.busy && model.hosts?.sync?.current != null }
        compose.runOnIdle { model.page = Page.Nodes }
        render(model) { AuthStateContent(model) }
        compose.onNodeWithText("设备示例").assertIsDisplayed()
        val client = model.hosts!!
        val abandoned = callback
        compose.runOnIdle {
            abandoned("host-3")
            model.page = Page.Me
            model.page = Page.Nodes
            abandoned("desk-1")
            check(!client.sync.awaitingAcquisition)
        }
        compose.waitForIdle()
        val accepted = callback
        val before = api.reads
        compose.runOnIdle {
            api.grant = false
            accepted("host-3")
            accepted("desk-1")
        }
        compose.waitUntil(10_000) { api.reads > before && client.sync.current?.onboarding?.extensions?.isEmpty() == true }
        compose.onNodeWithText("设备示例").assertDoesNotExist()
        compose.onNodeWithText("刷新设备状态").assertDoesNotExist()
        assertEquals("", client.selectedNode.value)
        shot("acquired-pending")
        api.extra = true
        nodeEvent(model, "node.updated")
        compose.waitUntil(10_000) { client.selectedNode.value == "host-3" && !client.sync.awaitingAcquisition }
        compose.onNodeWithTag("resource-detail-pane").assertIsDisplayed()
        compose.onNodeWithText("平台智能体").assertIsDisplayed()
        compose.runOnIdle { accepted("desk-1") }
        assertEquals("host-3", client.selectedNode.value)
        assertEquals(emptyList<String>(), legacyRequests)
        shot("acquired-detail")
    }

    @Test fun foldedCreationAndDetails() {
        val api = AcquisitionEndpoint("first")
        val model = restoredModel(api)
        connect()
        compose.waitUntil(10_000) { model.signedIn && model.hosts?.sync?.current != null && !model.busy }
        val pane = (compose.activity.windowManager.currentWindowMetrics.bounds.width() / compose.density.density - 12).dp / 2
        render(model) { AppShell(model, WorkspaceFold(true, pane, pane + 12.dp)) }
        compose.onNodeWithTag("pai-guide-create").assertIsDisplayed().performClick()
        val field = compose.onNodeWithTag("pai-name").assertIsDisplayed()
        field.performTextInput("Team planner")
        shot("folded-create")
        compose.onNodeWithContentDescription("取消").performClick()
        compose.onNodeWithTag("empty-new-pai").assertIsDisplayed()
        shot("folded-empty")
        api.stage = "complete"
        nodeEvent(model, "bot.created")
        compose.waitUntil(10_000) { model.workspace.bots.size == 1 }
        compose.openChatMemberDetails("详情")
        compose.onNodeWithText("所属设备").assertIsDisplayed()
        shot("folded-info")
        compose.runOnIdle { model.error?.let { throw it } }
    }

    private fun setupShot(scene: String, failed: Boolean = false) {
        val panel = compose.onNodeWithTag("pai-setup").fetchSemanticsNode().boundsInRoot
        val group = compose.onNodeWithTag("pai-setup-content").fetchSemanticsNode()
        val bounds = group.boundsInRoot
        assertEquals(panel.center.x, bounds.center.x, 1f)
        assertEquals(panel.center.y, bounds.center.y, 1f)
        assertEquals(group.size.height.toFloat(), bounds.height, 1f)
        if (!failed) {
            compose.onAllNodes(hasAnyAncestor(hasTestTag("pai-setup")) and hasClickAction(),
                useUnmergedTree = true).assertCountEquals(0)
            compose.onNodeWithTag("confirm-delete-member").assertDoesNotExist()
            compose.onNodeWithTag("tablet-member-details").assertDoesNotExist()
        }
        android.util.Log.i("PaiSetupBounds", "$scene $panel $bounds")
        shot(scene)
    }

    @Test fun setupReentry() {
        val api = AcquisitionEndpoint("complete")
        val name = "Orbit · Project planning, weekly updates and research"
        val error = "This device is running low on storage. Free up space on the device. ".repeat(3).trim()
        val bot = "b".repeat(32)
        var status = "pending"
        val model = restoredModel(object : Endpoint by api {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement =
                api.request(path, method, body).also { response ->
                    if (path.substringBefore('?') in setOf("/api/v1/workspace", "/api/v1/workspace/delta")) {
                        response.asJsonObject.rows("bots").single().apply {
                            addProperty("name", name)
                            addProperty("setup_status", status)
                            addProperty("setup_error", error)
                        }
                    }
                }
        })
        connect()
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.bots?.get(bot)?.setupStatus == status }
        val scale = mutableStateOf(1f)
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        render(model) {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale.value)) {
                AppShell(model)
            }
        }
        compose.onNodeWithTag("member-row-$bot").performClick()
        compose.onNodeWithText(error).assertDoesNotExist()
        setupShot("unknown")
        val toggle = compose.onNodeWithTag("conversation-list-toggle")
        if (compose.onAllNodesWithTag("member-list-divider").fetchSemanticsNodes().isNotEmpty()) {
            toggle.performClick()
            setupShot("collapsed")
            toggle.performClick()
        }
        status = "failed"
        nodeEvent(model, "bot.updated")
        compose.waitUntil(10_000) { model.hosts!!.failedSetup(bot) != null }
        compose.runOnIdle { scale.value = 1.7f }
        compose.onNode(hasText(name) and hasAnyAncestor(hasTestTag("pai-setup"))).assertIsDisplayed()
        shot("large-top")
        compose.onNodeWithText(error).performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Retry setup").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Delete Pai").performScrollTo().assertIsDisplayed()
        shot("large-bottom")
        compose.runOnIdle { scale.value = 1f; model.hosts!!.sync.connectionReady(false) }
        compose.onNodeWithText(error).assertDoesNotExist()
        compose.onNodeWithText("Checking setup…").assertIsDisplayed()
        setupShot("offline")
    }

    @Test fun paiLifecycle() {
        val api = AcquisitionEndpoint("first").apply { extra = true }
        val preview = PreviewEndpoint(false)
        var setup = ""
        var creates = 0
        var retries = 0
        val retry = CompletableDeferred<Unit>()
        var deletes = 0
        val bot = "b".repeat(32)
        val session = "c".repeat(32)
        val name = "Orbit · Project planning and research"
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when {
                path == "/api/v1/bots" -> {
                    assertEquals("POST", method)
                    assertEquals("desk-1", body!!.str("host_node_id"))
                    assertEquals(setOf("name", "purpose", "host_node_id", "idempotency_key"), body.keySet())
                    creates++
                    api.stage = "complete"
                    setup = "initializing"
                    json("id" to bot, "setup_status" to setup)
                }
                path == "/api/v1/bots/$bot/retry-setup" -> {
                    assertEquals("POST", method)
                    assertEquals(null, body)
                    retries++
                    retry.await()
                    setup = "initializing"
                    json("id" to bot, "setup_status" to setup)
                }
                path == "/api/v1/bots/$bot" && method == "DELETE" -> {
                    deletes++
                    if (deletes == 1) throw ApiFailure(409, json("code" to "ACTIVE_WORKERS_EXIST"))
                    api.stage = "first"
                    setup = ""
                    json()
                }
                path == "/api/v1/bots/$bot/connectors" -> com.google.gson.JsonArray()
                path.endsWith("/memory") -> error("Unexpected memory read")
                path.substringBefore('?') == "/api/v1/sessions/$session/messages" -> json("items" to emptyList<Message>())
                path == "/api/v1/workspace/streams" -> json("streams" to emptyList<String>())
                path == "/api/v1/workspace/onboarding" -> api.request(path, method, body)
                path.startsWith("/api/v1/workspace") -> api.request(path, method, body).asJsonObject.apply {
                    val unconfigured = rows("nodes").first().deepCopy().apply {
                        addProperty("node_id", "studio")
                        addProperty("name", "Studio")
                        addProperty("has_configured_agent", false)
                        remove("host_bot_ids")
                    }
                    getAsJsonArray("nodes").add(unconfigured)
                    obj("onboarding")!!.getAsJsonArray("configured_host_node_ids").add("studio")
                    obj("onboarding")!!.getAsJsonArray("ready_host_node_ids").add("studio")
                    rows("bots").singleOrNull()?.apply {
                        addProperty("name", name)
                        addProperty("setup_status", setup)
                        addProperty("memory_updated_at", "2026-04-07T12:30:00Z")
                        if (setup == "failed") addProperty("setup_error", "设备存储空间不足")
                        add("effective_chat_model", json("provider" to "Example", "model" to "Orbit 1",
                            "reasoning_effort" to "high", "speed" to "fast", "inherited" to true, "inherited_from" to "device"))
                    }
                    val sessions = if (setup == "ready") listOf(Conversation(session, bot, isMain = true,
                        messages = listOf(Message("assistant", "Welcome", id = "welcome"))).wire()) else emptyList()
                    add("sessions", gson.toJsonTree(sessions))
                }
                else -> preview.request(path, method, body)
            }
        }
        val model = restoredModel(endpoint)
        render(model) { AuthStateContent(model) }
        connect()
        fun tag(key: String) = compose.onNodeWithTag(key)
        fun text(label: String) = compose.onNodeWithText(label)
        fun ready(predicate: () -> Boolean) = compose.waitUntil(10_000) {
            model.hosts?.sync?.current != null && !model.busy && predicate()
        }
        ready { model.signedIn }
        shot("guide-once")
        tag("pai-guide-create").performClick()
        tag("pai-device-host-3").assertIsSelected()
        tag("pai-device-studio").performScrollTo().assertIsNotEnabled()
        tag("pai-device-desk-1").performScrollTo().performClick()
        tag("pai-name").performScrollTo().performTextInput(name)
        text("创建").assertIsNotEnabled()
        tag("pai-purpose").performTextInput("核对计划并汇总进展")
        Espresso.closeSoftKeyboard()
        val reads = api.reads
        nodeEvent(model, "node.updated")
        ready { api.reads > reads && model.hosts!!.sync.current!!.nodes.size == 3 }
        tag("pai-device-desk-1").assertIsSelected()
        shot("create")
        text("创建").performSemanticsAction(SemanticsActions.OnClick) { it(); it() }
        ready { model.hosts!!.waitingFor == bot && model.hosts!!.sync.current!!.showGuide == false }
        assertEquals(GuideStep.Closed, model.hosts!!.guide)
        setupShot("initializing")
        setup = "failed"
        nodeEvent(model, "bot.updated")
        ready { model.hosts!!.sync.current!!.bots[bot]?.setupStatus == "failed" }
        text("设备存储空间不足").assertIsDisplayed()
        setupShot("failed", failed = true)
        text("删除派派").performClick()
        tag("confirm-delete-member").assertIsNotEnabled()
        text("取消").performClick()
        assertEquals(0, deletes)
        text("重试初始化").performSemanticsAction(SemanticsActions.OnClick) { it(); it() }
        compose.waitUntil(5_000) { retries == 1 }
        text("正在配置派派…").assertIsDisplayed()
        setupShot("retry")
        retry.complete(Unit)
        ready { retries == 1 && model.hosts!!.sync.current!!.bots[bot]?.setupStatus == "initializing" }
        stream?.close()
        compose.waitUntil(10_000) { model.hosts!!.sync.current == null }
        assertEquals("initializing", model.hosts!!.sync.deviceDisplay?.bots?.get(bot)?.setupStatus)
        text("正在配置派派…").assertIsDisplayed()
        text("正在确认配置状态…").assertDoesNotExist()
        setupShot("checking")
        setup = "ready"
        connect()
        ready { model.hosts!!.waitingFor == null && model.selection.conversation == session }
        tag("pai-setup").assertDoesNotExist()
        tag("chat-pane").assertIsDisplayed()
        shot("ready")
        assertEquals(1, creates)
        assertEquals(1, retries)
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        compose.openChatMemberDetails("Details")
        text("Device").assertIsDisplayed()
        tag("host-memory").assertHasNoClickAction()
        tag("host-chat").assertContentDescriptionEquals("Orbit 1 · Fast")
        shot("effective-model")
        fun delete() {
            tag("member-more").performClick()
            text("Delete").performClick()
        }
        delete()
        text("Cancel").performClick()
        assertEquals(0, deletes)
        delete()
        tag("delete-member-phrase").performTextReplacement("I confirm deleting $name")
        Espresso.closeSoftKeyboard()
        shot("delete-last")
        tag("confirm-delete-member").performClick()
        ready { deletes == 1 }
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("confirm-delete-member").fetchSemanticsNodes().isNotEmpty() }
        shot("delete-failed")
        tag("confirm-delete-member").performClick()
        ready { deletes == 2 && model.workspace.bots.isEmpty() }
        assertEquals(Selection(), model.selection)
        assertEquals(1, api.dismissals)
        tag("member-details").assertDoesNotExist()
        tag("pai-guide-create").assertDoesNotExist()
        shot("empty-after-delete")
        tag("empty-new-pai").performClick()
        tag("pai-name").assertTextContains("")
        shot("create-dark")
        tag("pai-device-studio").performScrollTo().performClick()
        text("Enable an agent first").assertIsDisplayed()
        shot("device-warning")
        text("OK").performClick()
    }

    @Test fun concreteChatModel() {
        val snapshot = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject.obj("complete")!!.obj("body")!!
        }
        val bot = snapshot.rows("bots").single()
        val id = bot.str("id")
        val session = snapshot.obj("onboarding")!!.str("first_session_id")
        val node = snapshot.rows("nodes").single()
        val initial = ModelSelection("openai", "gpt-6.3-astra", "medium", "standard", "codex")
        val option = ModelOption("openai", "OpenAI", initial.model, initial.model, listOf("medium","high","ultra","persistent","next_v1","next_v2"),
            listOf("priority","fast","standard"), true, true, "codex")
        val choices = listOf(option, ModelOption("google", "Google", "neon", "Neon", listOf("high"), emptyList(), true, true, "agy"))
        node.add("model_catalog", gson.toJsonTree(choices))
        node.add("default_chat_model", initial.wire())
        bot.add("chat_model", com.google.gson.JsonNull.INSTANCE)
        fun resolve(choice: ModelSelection, inherited: Boolean) {
            bot.add("effective_chat_model", choice.wire().apply {
                addProperty("reasoning_effort", choice.thinking)
                addProperty("inherited", inherited)
                if (inherited) addProperty("inherited_from", "device")
            })
        }
        resolve(initial, true)
        val main = Conversation(session, id, "Notes", userId = "preview", isMain = true).wire()
        snapshot.add("sessions", gson.toJsonTree(listOf(main)))
        val preview = PreviewEndpoint(false)
        val writes = mutableListOf<ModelSelection?>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when (path.substringBefore('?')) {
                "/api/v1/workspace", "/api/v1/workspace/delta" -> snapshot.deepCopy()
                "/api/v1/bots/$id" -> {
                    check(method == "PATCH")
                    check(body?.has("chat_model") == true)
                    val choice = body?.selection("chat_model")
                    writes += choice
                    bot.add("chat_model", choice?.wire() ?: com.google.gson.JsonNull.INSTANCE)
                    if (choice == null) resolve(initial, true) else resolve(choice, false)
                    bot.deepCopy()
                }
                "/api/v1/bots/$id/connectors" -> com.google.gson.JsonArray()
                "/api/v1/bots/$id/topics" -> json("main_session" to main, "items" to emptyList<String>(), "has_more" to false)
                "/api/v1/sessions/$session/messages" -> json("items" to emptyList<String>())
                else -> preview.request(path, method, body)
            }
        }
        val model = restoredModel(endpoint)
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.sync?.current != null && !model.busy && !model.loading }
        compose.onNodeWithTag("member-row-$id").performClick()
        compose.openChatMemberDetails("详情")
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun verify(en: Boolean) {
            val phase = if (en) "fallback-en" else "initial-zh"
            tag("host-chat").performScrollTo().assertContentDescriptionEquals("Codex · ${initial.model} · " +
                if (en) "Medium" else "中")
            compose.onNodeWithText(if (en) "Couldn’t load topics" else "无法加载话题").assertDoesNotExist()
            shot("model-info-$phase")
            tag("host-chat").performClick()
            tag("model-inherit").assertDoesNotExist()
            tag("model-agent").assertTextContains("Codex").assertContentDescriptionEquals("Codex")
            tag("model-name").assertTextContains(initial.model)
            tag("model-thinking").assertTextContains(if (en) "Medium" else "中")
            tag("model-speed").assertIsOff()
            tag("model-save").assertIsNotEnabled()
            compose.onNodeWithTag("model-fast", useUnmergedTree = true).assertDoesNotExist()
            compose.onNodeWithText(if (en) "Fast mode uses quota faster" else "快速模式会加快用量／额度消耗").performScrollTo().assertIsDisplayed()
            shot("model-picker-$phase")
        }
        verify(false)
        tag("model-speed").performClick()
        tag("model-speed").assertIsOn()
        shot("model-picker-fast-zh")
        tag("model-save").assertIsEnabled().performClick()
        val changed = initial.copy(speed = "fast")
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.bots?.get(id)?.chatModel == changed }
        assertEquals(listOf(changed), writes)
        tag("host-chat").assertContentDescriptionEquals("Codex · ${initial.model} · 中 · 快速")
        compose.onNodeWithTag("model-fast", useUnmergedTree = true).assertIsDisplayed()
        shot("model-fast-zh")
        compose.runOnIdle {
            resolve(initial.copy(speed = "standard"), true)
            model.refreshHosts()
        }
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.bots?.get(id)?.effectiveChatModel?.value?.speed == "standard" }
        tag("host-chat").assertContentDescriptionEquals("Codex · ${initial.model} · 中")
        compose.onNodeWithTag("model-fast", useUnmergedTree = true).assertDoesNotExist()
        shot("model-standard-zh")
        compose.runOnIdle {
            node.add("model_catalog", gson.toJsonTree(listOf(option.copy(speed_levels = listOf("priority")))))
            resolve(initial, true)
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
            model.refreshHosts()
        }
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.bots?.get(id)?.effectiveChatModel?.value == initial && model.display.english() }
        verify(true)
        compose.onNodeWithText("Cancel").performClick()
        compose.runOnIdle {
            node.add("model_catalog", com.google.gson.JsonArray())
            bot.obj("effective_chat_model")!!.apply {
                addProperty("provider_label", "Live channel")
                addProperty("model_label", "Running model")
            }
            model.refreshHosts()
        }
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.nodes?.values?.single()?.modelCatalog?.isEmpty() == true }
        tag("host-chat").assertContentDescriptionEquals("Codex · Running model")
        shot("model-empty-effective")
        compose.runOnIdle {
            bot.remove("effective_chat_model")
            model.refreshHosts()
        }
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.bots?.get(id)?.effectiveChatModel == null }
        tag("host-chat").assertContentDescriptionEquals("Codex · " + initial.model + " · Unavailable")
        tag("host-chat").performClick()
        tag("model-agent").assertDoesNotExist()
        tag("model-save").assertIsNotEnabled()
        tag("model-reset").performScrollTo()
        shot("model-removed")
        tag("model-reset").performClick()
        assertEquals(1, writes.size)
        tag("model-save").assertIsEnabled().performClick()
        compose.waitUntil(10_000) { model.hosts?.sync?.current?.bots?.get(id)?.effectiveChatModel?.value == initial }
        assertEquals(listOf(changed, null), writes)
        tag("host-chat").assertContentDescriptionEquals("Codex · " + initial.model)
    }

    @Test fun chatIdentity() {
        val cases = InstrumentationRegistry.getInstrumentation().context.assets.open("http.json").reader().use {
            JsonParser.parseReader(it).asJsonObject
        }
        val snapshot = cases.obj("complete")!!.obj("body")!!
        val session = snapshot.obj("onboarding")!!.str("first_session_id")
        val pai = snapshot.rows("bots").single().apply { addProperty("name", "艾拉") }.str("id")
        val messages = listOf(Message("assistant", """你好，我是艾拉，你的全能助理。很高兴认识你！

我可以帮你梳理想法、安排计划，也可以一起处理具体的工作。比如整理会议记录，提取待办，或者把一份长文档变成清晰的摘要。

如果你有需要持续跟进的事，可以直接告诉我目标和时间。我会把进展放在这里，遇到需要你决定的地方再请你确认。

今天想先从哪件事开始？""", id = "welcome"), Message("user", "整理本周会议记录", id = "owner"))
        var offline = false
        var modelUnavailable = false
        val other = "a".repeat(32)
        val now = java.time.Instant.now()
        val rows = listOf(
            Conversation(session, pai, "你好", messages, userId = "preview", isMain = true, lastMessageAt = now.toString()),
            Conversation(other, pai, "整理本周项目会议记录和需要跟进的事项", listOf(Message("assistant", "会议纪要已经整理好。", id = "minutes")), userId = "preview", isMain = false, topicStatus = "active", lastMessageAt = now.minusSeconds(3600).toString()),
            Conversation("f".repeat(32), pai, "周末行程", userId = "preview", isMain = false, topicStatus = "active", preview = "周六下午去公园散步。", lastMessageAt = now.minusSeconds(86400).toString())
        )
        val preview = PreviewEndpoint(false)
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when (path.substringBefore('?')) {
                "/api/v1/workspace", "/api/v1/workspace/delta" -> snapshot.deepCopy().apply {
                    add("sessions", gson.toJsonTree(rows.map { it.wire() }))
                    if (offline) {
                        rows("nodes").single().apply {
                            addProperty("online", false)
                            addProperty("host_ready", false)
                        }
                        obj("onboarding")!!.add("ready_host_node_ids", com.google.gson.JsonArray())
                        rows("bots").single().apply {
                            addProperty("online", false)
                            addProperty("host_online", false)
                            addProperty("availability", "host_offline")
                            add("effective_chat", com.google.gson.JsonNull.INSTANCE)
                        }
                    } else if (modelUnavailable) rows("bots").single().apply {
                        addProperty("online", false)
                        addProperty("availability", "model_unavailable")
                        add("effective_chat", com.google.gson.JsonNull.INSTANCE)
                    }
                }
                "/api/v1/bots/$pai/memory" -> error("Unexpected memory read")
                "/api/v1/bots/$pai/connectors" -> com.google.gson.JsonArray()
                "/api/v1/bots/$pai/topics" -> json("main_session" to rows.first().wire(),
                    "items" to rows.drop(1).filter { path.contains("status=active") }.map { it.wire() }, "has_more" to false)
                "/api/v1/sessions/$session/messages", "/api/v1/sessions/$other/messages" -> {
                    val row = rows.single { path.startsWith("/api/v1/sessions/${it.id}/") }
                    json("items" to row.messages.map { it.wire() })
                }
                else -> preview.request(path, method, body)
            }
        }
        val model = restoredModel(endpoint)
        render(model) { AuthStateContent(model) }
        connect()
        compose.waitUntil(10_000) { model.hosts?.sync?.current != null && !model.busy && !model.loading }
        compose.onAllNodes(hasStateDescription("在线"), useUnmergedTree = true).onFirst().assertIsDisplayed()
        compose.onNodeWithText("在线", useUnmergedTree = true).assertDoesNotExist()
        shot("list")
        compose.onNodeWithTag("member-row-$pai").assertHasClickAction().performClick()
        compose.waitUntil(5_000) { compose.onNodeWithTag("message-welcome", useUnmergedTree = true).isDisplayed() }
        compose.onNodeWithText("书房电脑", substring = true, useUnmergedTree = true).assertDoesNotExist()
        compose.onNode(hasText("艾拉") and hasAnyAncestor(hasTestTag("page-top-bar")), useUnmergedTree = true)
            .assertDoesNotExist()
        shot("welcome")
        fun checkModelUnavailable() {
            val english = model.display.english()
            val pane = compose.onNodeWithTag("chat-pane")
            val before = pane.getUnclippedBoundsInRoot()
            fun change(value: Boolean) {
                compose.runOnIdle { modelUnavailable = value; model.refreshHosts() }
                val status = if (value) PaiAvailability.model_unavailable else PaiAvailability.ready
                compose.waitUntil(10_000) { model.hosts!!.sync.current?.bots?.get(pai)?.availability == status }
            }
            change(true)
            compose.onNodeWithTag("pai-header").assertHasClickAction()
                .assert(hasStateDescription(if (english) "Unavailable" else "暂不可用"))
            compose.onNodeWithText(if (english) "unavailable" else "不可用", substring = true,
                ignoreCase = true, useUnmergedTree = true).assertDoesNotExist()
            compose.onNodeWithTag("chat-activity").assertDoesNotExist()
            assertEquals(before, pane.getUnclippedBoundsInRoot())
            change(false)
        }
        checkModelUnavailable()
        fun setOffline(value: Boolean) {
            offline = value
            nodeEvent(model, "node.updated")
            compose.waitUntil(10_000) { model.hosts!!.sync.current?.bots?.get(pai)?.hostOnline == !value }
            val status = if (model.display.english()) {
                if (value) "Offline" else "Online"
            } else if (value) "离线" else "在线"
            val indicators = compose.onAllNodes(hasStateDescription(status) or hasText(status), useUnmergedTree = true)
            compose.waitUntil(5_000) { indicators.fetchSemanticsNodes().indices.any { indicators[it].isDisplayed() } }
        }
        val owner = compose.onNodeWithTag("chat-avatar-default", useUnmergedTree = true)
        owner.assertDoesNotExist()
        compose.openChatMemberDetails("详情")
        val info = compose.onNodeWithTag("member-details")
        info.assertIsDisplayed().assertHeightIsAtLeast(48.dp)
        compose.onNodeWithText("所属设备").assertIsDisplayed()
        compose.onNodeWithText("书房电脑").assertIsDisplayed()
        compose.onNode(hasStateDescription("在线") and hasTestTag("member-profile-name"), useUnmergedTree = true).assertIsDisplayed()
        shot("info")
        compose.onNodeWithTag("member-avatar").assertDoesNotExist()
        compose.onNodeWithText("离线").assertDoesNotExist()
        setOffline(true)
        val badge = compose.onNodeWithText("离线")
        badge.assertIsDisplayed()
        shot("info-offline")
        stream?.close()
        compose.waitUntil(10_000) { model.hosts!!.sync.current == null }
        badge.assertIsDisplayed()
        connect()
        compose.waitUntil(10_000) { model.hosts!!.sync.current != null }
        compose.closeChatMemberDetails("收起")
        badge.assertDoesNotExist()
        compose.onAllNodes(hasStateDescription("离线"), useUnmergedTree = true).onFirst().assertIsDisplayed()
        shot("welcome-offline")
        owner.assertDoesNotExist()
        setOffline(false)
        shot("welcome-restored")
        compose.openChatMemberDetails("详情")
        badge.assertDoesNotExist()
        compose.onNodeWithTag("member-avatar").assertDoesNotExist()
        shot("info-restored")
        val entry = compose.onNodeWithTag("host-memory").assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(220.dp)
        entry.assertHasNoClickAction()
        val updated = snapshot.rows("bots").single().str("memory_updated_at")
        compose.onNodeWithText(memorySummaryText(false, PaiMemorySummary(updated))).assertIsDisplayed()
        info.assertIsDisplayed()
        compose.closeChatMemberDetails("收起")
        compose.openChatHistory()
        compose.activitySession(other)
        shot("history")
        val detail = hasAnyAncestor(hasTestTag("chat-panel"))
        compose.onNode(hasTestTag("session-actions-$other") and detail).performClick()
        compose.onNodeWithTag("topic-archive-$other").assertIsDisplayed()
        shot("actions")
        Espresso.pressBack()
        compose.onNodeWithTag("topic-archive-$other").assertDoesNotExist()
        assertEquals(session, model.selection.conversation)
        compose.activitySession(other).performTouchInput { click() }
        compose.waitUntil(5_000) { model.selection.conversation == other }
        compose.onNodeWithTag("message-minutes", useUnmergedTree = true).assertIsDisplayed()
        shot("second")
        compose.onNodeWithTag("chat-panel").assertDoesNotExist()
        compose.openChatMemberDetails("详情")
        info.assertIsDisplayed()
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        compose.onNodeWithText("Device").assertIsDisplayed()
        compose.onNodeWithText("书房电脑").assertIsDisplayed()
        shot("info-dark")
        compose.closeChatMemberDetails()
        compose.openChatHistory()
        shot("history-dark")
        compose.activitySession(session).performClick()
        compose.waitUntil(5_000) { model.selection.conversation == session }
        compose.onAllNodes(hasStateDescription("Online"), useUnmergedTree = true).onFirst().assertIsDisplayed()
        shot("welcome-dark")
        checkModelUnavailable()
        val longName = "Ella · Product design and engineering research team"
        compose.runOnIdle { snapshot.rows("bots").single().addProperty("name", longName); model.refreshHosts() }
        compose.waitUntil(5_000) { model.workspace.bots.singleOrNull()?.name == longName }
        compose.onAllNodes(hasStateDescription("Online"), useUnmergedTree = true).onFirst().assertIsDisplayed()
        shot("long-name")
        setOffline(true)
        compose.onNodeWithText("Offline").assertDoesNotExist()
        shot("long-name-offline")
        compose.openChatMemberDetails()
        val name = compose.onNodeWithTag("member-profile-name").assertTextEquals(longName).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        val tag = compose.onNodeWithText("Offline").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        check(name.right < tag.left && tag.right < compose.onNodeWithTag("member-more").fetchSemanticsNode().boundsInRoot.left + 1f)
        shot("info-dark-offline")
        setOffline(false)
        compose.onNodeWithText("Offline").assertDoesNotExist()
        shot("info-dark-restored")
        compose.closeChatMemberDetails()
        shot("long-name-restored")
        stream?.close()
        compose.waitUntil(10_000) { model.hosts!!.sync.current == null }
        compose.onAllNodes(hasStateDescription("Checking…"), useUnmergedTree = true).assertCountEquals(0)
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
        var dismissals = 0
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
                path == "/api/v1/workspace/onboarding" -> {
                    assertEquals("PATCH", method)
                    assertEquals(json("dismissed" to true), body)
                    dismissals++
                    json("show_onboarding_guide" to false)
                }
                path.startsWith("/api/v1/workspace") -> response(stage).apply {
                    addProperty("show_onboarding_guide", stage != "complete")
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
                    if (stage == "complete") rows("bots").single().addProperty("setup_status", "ready")
                    if (stage == "complete") add("sessions", gson.toJsonTree(listOf(
                        Conversation(id = session, botId = bot, title = "你好", messages = messages).wire()
                    )))
                }
                path == "/api/v1/bots" -> {
                    assertEquals("POST", method)
                    assertEquals(setOf("name", "purpose", "host_node_id", "idempotency_key"), body!!.keySet())
                    submissions++
                    stage = "complete"
                    response("bot").apply { addProperty("setup_status", "ready") }
                }
                path.endsWith("/memory") -> error("Unexpected memory read")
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
        compose.onNodeWithText("刷新状态").assertDoesNotExist()
        nodeEvent(model, "node.registered")
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.onboarding?.canCreateFirst == true }
        compose.onNodeWithTag("pai-guide-create").performClick()
        compose.onNodeWithText("创建").assertIsNotEnabled()
        compose.onNodeWithTag("pai-name").performTextInput("小禾")
        compose.onNodeWithText("创建").assertIsNotEnabled()
        compose.onNodeWithTag("pai-purpose").performClick().performTextInput("组织会议")
        compose.onNodeWithTag("pai-purpose").assertIsFocused()
        compose.runOnIdle { compose.activity.window.insetsController?.show(android.view.WindowInsets.Type.ime()) }
        compose.waitUntil(5_000) {
            compose.activity.window.decorView.rootWindowInsets?.isVisible(android.view.WindowInsets.Type.ime()) == true
        }
        shot("keyboard")
        Espresso.closeSoftKeyboard()
        shot("first")
        compose.onNodeWithText("创建").performClick()
        compose.waitUntil(10_000) { model.selection.conversation == session }
        assertEquals(1, submissions)
        assertEquals(1, dismissals)
        compose.onAllNodes(hasStateDescription("在线"), useUnmergedTree = true).onFirst().assertIsDisplayed()
        shot("chat")
        val input = compose.onNodeWithTag("composer-input")
        val send = compose.onNodeWithTag("composer-send")
        assertEquals(bot, model.selection.bot)
        compose.runOnIdle { offline = true; model.refreshHosts() }
        compose.waitUntil(10_000) { model.hosts!!.sync.current?.bots?.get(bot)?.hostOnline == false }
        compose.onAllNodes(hasStateDescription("离线"), useUnmergedTree = true).onFirst().assertIsDisplayed()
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
        compose.onNodeWithTag("member-details").assertIsDisplayed()
        compose.onNodeWithTag("host-chat").performScrollTo().performClick()
        compose.onNodeWithText("跟随设备", substring = true).assertDoesNotExist()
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
        compose.onNodeWithTag("host-memory").performScrollTo().assertHasNoClickAction()
        stream?.close()
        compose.waitUntil(10_000) { model.hosts!!.sync.current == null }
        compose.onNodeWithText("确认中…").assertDoesNotExist()
        compose.onNodeWithTag("host-memory").assertExists()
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
        shot("devices")
        compose.runOnIdle { model.error?.let { throw it } }
        assertEquals(emptyList<String>(), legacyRequests)
    }
}
