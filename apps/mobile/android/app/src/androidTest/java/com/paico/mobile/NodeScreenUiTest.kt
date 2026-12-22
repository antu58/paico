package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.text.TextLayoutResult
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class NodeScreenUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun agentHelp667() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.enterPreview(PreviewEndpoint(false, cloudMode = CloudPreviewMode.Managed)) }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
        for (zh in listOf(true, false)) {
            compose.runOnIdle {
                model.changeLanguage(if (zh) Language.zh else Language.en)
                model.changeAppearance(if (zh) Appearance.light else Appearance.dark)
            }
            val theme = if (zh) "zh-light" else "en-dark"
            compose.onAllNodesWithText(if (zh) "工作文件夹授权" else "Working folders").assertCountEquals(1)
            for ((label, text, name) in listOf(
                Triple(if (zh) "工作文件夹使用说明" else "About working folders", if (zh) "受系统保护" else "system permissions", "folders"),
                Triple(if (zh) "第三方工具使用说明" else "About third-party tools", if (zh) "授权的范围" else "permissions you grant", "tools")
            )) {
                compose.onNodeWithContentDescription(label).performScrollTo().performClick()
                compose.onNode(hasAnyAncestor(isDialog()) and hasText(text, substring = true)).assertIsDisplayed()
                captureUxScreenshot("700-$name-$theme")
                compose.onNodeWithText(if (zh) "关闭" else "Close").performClick()
                compose.onNode(isDialog()).assertDoesNotExist()
            }
            val title = compose.onNodeWithText(if (zh) "智能体有什么用？" else "What do agents do?")
            title.assertDoesNotExist()
            compose.onNodeWithContentDescription(if (zh) "智能体使用说明" else "About agents").performScrollTo().performClick()
            title.assertIsDisplayed()
            compose.onNode(hasAnyAncestor(isDialog()) and hasText(
                if (zh) "添加对应的工作文件夹" else "add the relevant work folder", substring = true
            )).assertIsDisplayed()
            captureUxScreenshot("667-help-$theme")
            compose.onNodeWithText(if (zh) "关闭" else "Close").performClick()
            title.assertDoesNotExist()
            compose.onNodeWithTag("manage-agents").assertIsDisplayed()
            captureUxScreenshot("667-detail-$theme")
        }
    }

    @Test fun cloudComputerNavigation() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(false, cloudMode = CloudPreviewMode.Pool)
        val empty = java.util.concurrent.atomic.AtomicBoolean(false)
        val noCloud = java.util.concurrent.atomic.AtomicBoolean(false)
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                val result = preview.request(path, method, body)
                if (path == "/api/me") result.asJsonObject.getAsJsonObject("cloud_storage").apply {
                    val quota = 10L * 1024 * 1024 * 1024
                    addProperty("quota_bytes", quota)
                    addProperty("free_bytes", quota - get("used_bytes").asLong)
                }
                if (path.substringBefore('?') == "/api/v1/workspace" && empty.get()) result.asJsonObject.apply {
                    val nodes = getAsJsonArray("nodes")
                    add("nodes", com.google.gson.JsonArray().apply {
                        nodes.filter { !noCloud.get() && it.asJsonObject.str("node_id") == "cloud" }.forEach { add(it) }
                    })
                }
                return result
            }
        }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(fixture) }
        compose.waitUntil(10_000) { model.preview && model.workspace.cloudSetup != null && !model.busy }
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun shot(theme: Appearance, page: String) {
            compose.waitForIdle()
            captureUxScreenshot("686-${theme.name}-$page")
        }
        val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
        for ((theme, language) in listOf(Appearance.light to Language.zh, Appearance.dark to Language.en)) {
            val en = language == Language.en
            compose.runOnIdle { model.changeAppearance(theme); model.changeLanguage(language); model.page = Page.Nodes }
            tag("node-row-demo-mac").assertIsDisplayed()
            tag("node-row-cloud").assertIsDisplayed().assertTextContains(if (en) "used" else "已用", substring = true)
            tag("node-row-browser-preview").assertDoesNotExist()
            tag("node-status-cloud").assertDoesNotExist()
            tag("node-quick-cloud").assertDoesNotExist()
            shot(theme, "devices")
            tag("node-row-cloud").performClick()
            compose.waitUntil(8_000) { compose.onAllNodesWithTag("cloud-edit-oauth_google").fetchSemanticsNodes().isNotEmpty() }
            tag("storage-breakdown").assertIsDisplayed()
            tag("cloud-chat").assertDoesNotExist()
            tag("manage-agents").assertDoesNotExist()
            tag("node-more-menu").assertDoesNotExist()
            tag("me-entry-Mcp").assertDoesNotExist()
            shot(theme, "detail")
            tag("storage-view").assertDoesNotExist()
            tag("storage-breakdown").assertHasNoClickAction()
            compose.onNode(hasAnyAncestor(hasTestTag("storage-breakdown")) and hasClickAction()).assertDoesNotExist()
            compose.onNode(hasAnyAncestor(hasTestTag("storage-breakdown")) and
                hasText(if (en) "used" else "已用", substring = true)).assertIsDisplayed()
            compose.onNodeWithContentDescription(if (en) "About third-party tools" else "第三方工具使用说明")
                .performScrollTo().performClick()
            compose.onNode(hasAnyAncestor(isDialog()) and hasText(if (en) "permissions you grant" else "授权的范围", substring = true)).assertIsDisplayed()
            shot(theme, "tools-help")
            compose.onNodeWithText(if (en) "Close" else "关闭").performClick()
            compose.onNode(isDialog()).assertDoesNotExist()
            tag("cloud-switch-oauth_google").performScrollTo().performClick()
            compose.onNodeWithText(if (en) "Switch and disable" else "切换并停用").assertIsNotEnabled()
            compose.onNode(hasAnyAncestor(isDialog()) and hasText("OpenAI")).performClick()
            shot(theme, "replacement")
            compose.onNodeWithText(if (en) "Cancel" else "取消").performClick()
            tag("cloud-switch-oauth_google").assertIsOn()
            shot(theme, "cancelled")
            tag("cloud-edit-oauth_google").performScrollTo().performClick()
            tag("cloud-source").assertDoesNotExist()
            tag("cloud-model-oauth_google-gemini-pro").performClick()
            tag("thinking-high").performClick()
            shot(theme, "models")
            tag("cloud-close").performClick()
            if (wide) {
                tag("rail-Mcp").assertIsDisplayed()
                tag("tablet-user-menu-trigger").performClick()
                tag("tablet-user-Settings").performClick()
            } else {
                compose.onNodeWithContentDescription(if (en) "Back" else "返回").performClick()
                tag("nav-Me").performClick()
                tag("me-entry-Mcp").assertIsDisplayed()
            }
            tag("pai-engine").assertDoesNotExist()
            compose.onNodeWithText(if (en) "Time zone" else "时区").assertDoesNotExist()
            tag("secrets-entry").assertIsDisplayed()
            shot(theme, "me")
            if (wide) compose.onNodeWithContentDescription(if (en) "Close settings" else "关闭设置").performClick()
            tag(if (wide) "rail-Mcp" else "me-entry-Mcp").performClick()
            tag("mcp-add").assertIsDisplayed()
            shot(theme, "mcp")
        }
        empty.set(true)
        compose.runOnIdle { model.page = Page.Nodes; model.refresh() }
        compose.waitUntil(10_000) { !model.busy && model.workspace.nodes.none { it.isPhysical } }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            tag("node-row-cloud").assertIsDisplayed()
            tag("node-empty-content").assertDoesNotExist()
            shot(theme, "empty")
        }
        noCloud.set(true)
        compose.runOnIdle { model.refresh() }
        compose.waitUntil(10_000) { !model.busy && model.workspace.nodes.isEmpty() }
        tag("node-row-cloud").assertDoesNotExist()
        tag("cloud-edit-oauth_google").assertDoesNotExist()
        if (!wide) tag("nav-Me").performClick()
        tag(if (wide) "rail-Mcp" else "me-entry-Mcp").performClick()
        tag("mcp-add").assertIsDisplayed()
    }

    @Test fun deviceCardMenus() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        fun quick(id: String) = compose.onNodeWithTag("node-quick-demo-" + id).performClick()
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(theme)
                model.page = Page.Nodes
            }
            fun shot(scene: String) {
                compose.waitForIdle()
                captureUxScreenshot("android-" + theme.name + "-" + scene)
            }
            compose.onNodeWithText("正在执行").assertIsDisplayed()
            compose.onAllNodesWithText("待命").onFirst().assertIsDisplayed()
            compose.onNodeWithText("离线").assertIsDisplayed()
            shot("list")
            quick("linux")
            compose.onNodeWithText("发文件").assertDoesNotExist()
            compose.onNodeWithText("打开 SSH").assertDoesNotExist()
            compose.onNodeWithText("重命名").assertIsDisplayed()
            compose.onNodeWithText("移除设备").assertIsDisplayed()
            shot("offline")
            androidx.test.espresso.Espresso.pressBack()
            quick("mac")
            compose.onNodeWithText("发文件").assertIsEnabled()
            compose.onNodeWithText("打开 SSH").assertIsDisplayed()
            compose.onNodeWithTag("node-more-menu").assertDoesNotExist()
            shot("online")
            compose.onNodeWithText("打开 SSH").performClick()
            compose.onNodeWithText("断开").assertIsDisplayed()
            shot("terminal")
            compose.onNodeWithText("断开").performClick()
            quick("mac")
            compose.onNodeWithText("发文件").performClick()
            val ui = InstrumentationRegistry.getInstrumentation().uiAutomation
            compose.waitUntil(5_000) { ui.rootInActiveWindow?.packageName?.toString()?.endsWith("documentsui") == true }
            ui.waitForIdle(350, 3000)
            captureUxScreenshot("android-" + theme.name + "-file")
            ui.executeShellCommand("input keyevent BACK").close()
            compose.waitUntil(5_000) { compose.activity.hasWindowFocus() }
            compose.onNodeWithTag("node-row-demo-mac").assertIsDisplayed()
        }
    }

    @Test fun deviceListHasOnlyNotifications() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(theme)
                model.page = Page.Nodes
            }
            compose.onNodeWithTag("node-row-cloud").assertIsDisplayed()
            compose.onNodeWithTag("node-row-demo-mac").assertIsDisplayed()
            compose.onNodeWithTag("notification-bell").assertIsDisplayed()
            compose.onAllNodes(hasSetTextAction()).assertCountEquals(0)
            for (name in listOf("筛选", "过滤", "搜索", "刷新", "Filter", "Search", "Refresh")) {
                compose.onAllNodes((hasContentDescription(name) or hasText(name)) and hasClickAction()).fetchSemanticsNodes().let { buttons ->
                    // The separate Search tab is part of the bottom navigation.
                    assertTrue(buttons.all { it.boundsInRoot.top > compose.activity.resources.displayMetrics.heightPixels / 2 })
                }
            }
            captureUxScreenshot("devices-" + theme.name)
        }
    }

    @Test fun manualClientUpdate() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(false)
        var updates = 0
        val reconnect = kotlinx.coroutines.CompletableDeferred<Unit>()
        val endpoint = object : Endpoint {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                if (path == "/api/v1/nodes/demo-mac/update") {
                    assertEquals("POST", method)
                    assertEquals(json(), body)
                    updates++
                }
                assertFalse(method == "PATCH" && path == "/api/v1/nodes/demo-mac")
                val result = preview.request(path, method, body)
                if (updates == 1 && path.startsWith("/api/v1/workspace?")) {
                    reconnect.await()
                    val row = result.asJsonObject.rows("nodes").first { it.str("node_id") == "demo-mac" }
                    row.remove("update_status")
                    row.obj("node_update")!!.addProperty("result", "rolled_back")
                }
                return result
            }
        }
        compose.runOnIdle { model.enterPreview(endpoint) }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
        fun mac() = model.workspace.nodes.first { it.node_id == "demo-mac" }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            val en = theme == Appearance.dark
            compose.runOnIdle { model.changeAppearance(theme); model.changeLanguage(if (en) Language.en else Language.zh) }
            compose.onNodeWithTag("node-auto-update").assertDoesNotExist()
            compose.onNodeWithTag("node-more-menu").performClick()
            compose.onNodeWithTag("node-action-Update").assertIsDisplayed()
            captureUxScreenshot("node-update-menu-${theme.name}")
            compose.onNodeWithTag("node-action-Update").performClick()
            compose.onNodeWithTag("node-auto-update").assertDoesNotExist()
            compose.onNodeWithTag("check-update").assertIsEnabled()
            assertEquals(0, updates)
            compose.onNodeWithText("2.4.8").assertIsDisplayed()
            compose.onNodeWithText(if (en) "Updated" else "已更新").assertDoesNotExist()
            captureUxScreenshot("node-update-${theme.name}")
            if (en) {
                compose.onNodeWithTag("check-update").performClick()
                compose.waitUntil(10_000) { mac().update_status == "checking" }
                compose.onNodeWithTag("check-update").assertIsNotEnabled()
                compose.onNodeWithText("Client updated").assertDoesNotExist()
                captureUxScreenshot("node-checking")
                reconnect.complete(Unit)
                compose.waitUntil(10_000) { mac().node_update?.result == "rolled_back" }
                compose.onAllNodesWithText("Update incomplete.", substring = true).onLast().assertIsDisplayed()
                captureUxScreenshot("node-rollback")
                assertEquals(1, updates)
            }
            compose.onNodeWithTag("update-close").performClick()
            compose.onNodeWithText("/Users/demo/Projects").performScrollTo().assertIsDisplayed()
        }
    }

    @Test fun clientUpdateConflict() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        var updates = 0
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                if (path.endsWith("/update")) {
                    updates++
                    throw ApiFailure(409, json("error" to "device disconnected"))
                }
                return preview.request(path, method, body)
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.dark); model.enterPreview(endpoint) }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
        compose.onNodeWithTag("node-more-menu").performClick()
        compose.onNodeWithTag("node-action-Update").performClick()
        compose.onNodeWithTag("check-update").performClick()
        compose.onNodeWithText("设备已断开，请重新连接后再试").assertIsDisplayed()
        compose.onNodeWithTag("node-auto-update").assertDoesNotExist()
        assertEquals(1, updates)
        captureUxScreenshot("node-update-conflict")
    }

    @Test fun desktopWithoutCLIAndAuthenticationFailure() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        for ((lang, theme) in listOf(Language.en to Appearance.light, Language.zh to Appearance.dark)) {
            val en = lang == Language.en
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme); model.page = Page.Nodes }
            compose.onNodeWithTag("node-row-demo-no-cli").performScrollTo().performClick()
            compose.onNodeWithTag("device-agents-empty").performScrollTo().assertIsDisplayed()
            compose.onNodeWithText(if (en) "No agents installed" else "未安装智能体").assertIsDisplayed()
            compose.onNodeWithText(if (en) "Tap + to view supported CLI tools" else "点按 + 查看可用的命令行工具").assertIsDisplayed()
            captureUxScreenshot("desktop-no-cli-${lang.name}-${theme.name}")
            compose.onNodeWithTag("manage-agents").performScrollTo().performClick()
            for ((engine, title) in externalAgents) {
                compose.onNodeWithTag("agent-switch-$engine", useUnmergedTree = true).performScrollTo().assertIsNotEnabled()
                compose.onNodeWithText(title).assertIsDisplayed()
            }
            captureUxScreenshot("desktop-cli-catalog-${lang.name}-${theme.name}")
            compose.onNodeWithText(if (en) "Done" else "完成").performClick()
            if (!wide) compose.onNodeWithContentDescription(if (en) "Back" else "返回").performClick()
            compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
            compose.onNodeWithTag("manage-agents").performScrollTo().performClick()
            compose.onNodeWithTag("agent-switch-claude", useUnmergedTree = true).assertIsNotEnabled()
            compose.onNodeWithText(if (en) "Sign in on this device first" else "请先在本机登录").assertIsDisplayed()
            captureUxScreenshot("desktop-cli-auth-failure-${lang.name}-${theme.name}")
            compose.onNodeWithText(if (en) "Done" else "完成").performClick()
            if (!wide) compose.onNodeWithContentDescription(if (en) "Back" else "返回").performClick()
        }
    }

    @Test fun storageBreakdownUsesPaiTerminologyInBothLanguages() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        for ((language, appearance) in listOf(Language.en to Appearance.dark, Language.zh to Appearance.light)) {
            val english = language == Language.en
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance); model.page = Page.Nodes }
            compose.onNodeWithTag("node-row-cloud").performScrollTo().performClick()
            compose.onNodeWithTag("storage-breakdown").assertIsDisplayed()
            compose.onNodeWithText(if (english) "Pais " else "派派 ", substring = true).assertIsDisplayed()
            compose.onNodeWithText(if (english) "Tasks " else "任务 ", substring = true).assertIsDisplayed()
            captureUxScreenshot("pai-storage-${language.name}")
            if (InstrumentationRegistry.getArguments().getString("viewport") != "tablet") {
                compose.onNodeWithContentDescription(if (english) "Back" else "返回").performClick()
            }
        }
    }

    @Test fun stageThreeNodesStorageAndReadOnlyBotSettings() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        for ((lang,theme) in listOf(Language.en to Appearance.dark, Language.zh to Appearance.light)) {
            val en = lang == Language.en
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme); model.page = Page.Nodes }
            compose.onNodeWithTag("node-row-cloud").assertIsDisplayed()
            captureUxScreenshot("stage3-${theme.name}-nodes")
            compose.onNodeWithTag("node-row-cloud").performClick()
            compose.onNodeWithTag("storage-breakdown").assertIsDisplayed()
            compose.onNodeWithText(if (en) "Pais " else "派派 ", substring = true).assertIsDisplayed()
            compose.onNodeWithText(if (en) "Tasks " else "任务 ", substring = true).assertIsDisplayed()
            captureUxScreenshot("stage3-${theme.name}-storage")
            if (InstrumentationRegistry.getArguments().getString("viewport") != "tablet") {
                compose.onNodeWithContentDescription(if (en) "Back" else "返回").performClick()
            }
            compose.runOnIdle { model.openChat("bot-1","s-1") }
            compose.openChatMemberDetails(if (en) "Details" else "详情")
            compose.onNodeWithText(if (en) "Info" else "信息").performClick()
            compose.onNodeWithText(if (en) "Agent: " else "智能体: ", substring = true).assertDoesNotExist()
            captureUxScreenshot("stage3-${theme.name}-member")
            compose.closeChatMemberDetails(if (en) "Close" else "收起")
        }
    }

    @Test fun temporaryBrowserOfflineDeviceCloudAndAgentMenusUseMinimalLayout() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        fun backToList() {
            if (!wide) compose.onNodeWithContentDescription("Back").performClick()
        }
        compose.waitUntil(5_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(5_000) { model.signedIn && model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithText("Pai Engine").assertDoesNotExist()
        compose.onNodeWithText("My Devices").assertDoesNotExist()
        compose.onNodeWithText("Safari · iPad").assertDoesNotExist()
        compose.onNodeWithText("Online").assertDoesNotExist()
        compose.onNodeWithText("Offline").assertIsDisplayed()
        compose.onNodeWithTag("node-row-cloud").performClick()
        compose.onNode(hasTestTag("storage-breakdown") and
            hasAnyAncestor(hasTestTag("resource-detail-pane"))).assertIsDisplayed()
        compose.onNodeWithText("CPU", substring = true).assertDoesNotExist()
        compose.onNodeWithText("Delete device").assertDoesNotExist()
        compose.onNodeWithTag("node-more-menu").assertDoesNotExist()
        compose.onNodeWithTag("manage-agents").assertDoesNotExist()
        backToList()
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithText("Linux").performClick()
        compose.onNodeWithText("Device offline").assertIsDisplayed()
        compose.onNodeWithText("CPU", substring = true).assertDoesNotExist()
        compose.onNodeWithTag("node-more-menu").performClick()
        compose.onNodeWithText("Delete device").assertIsDisplayed()
        compose.onNodeWithText("Send file").assertDoesNotExist()
        compose.onNodeWithText("Open terminal").assertDoesNotExist()
        compose.onNodeWithText("Remote desktop").assertDoesNotExist()
        androidx.test.espresso.Espresso.pressBack()
        backToList()
        compose.onNodeWithText("Mac Studio").performClick()
        compose.onNodeWithText("Agents").performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("agent-name-codex").assertTextEquals("Codex")
        compose.onNodeWithText("Coming soon", substring = true).assertDoesNotExist()
        compose.onNodeWithText("MCP", substring = true).assertDoesNotExist()
        compose.onNodeWithText("Transfers / This device's inbox").assertDoesNotExist()
        compose.onNodeWithTag("agent-menu-codex").performScrollTo().performClick()
        compose.onNodeWithText("Model").assertIsDisplayed()
        compose.onNodeWithText("Delete").assertIsDisplayed()
        compose.onNodeWithText("Set as default").assertDoesNotExist()
        compose.onNodeWithText("Model").performClick()
        compose.onNodeWithText("Model").assertIsDisplayed()
        compose.onNodeWithContentDescription("Cancel").performClick()
        compose.onNodeWithTag("agent-menu-agy").performScrollTo().performClick()
        compose.onNodeWithText("Delete").assertIsDisplayed()
        compose.onNodeWithText("Set as default").assertIsDisplayed().performClick()
        compose.waitUntil(5_000) { model.workspace.nodes.single { it.node_id == "demo-mac" }.default_worker_engine == "agy" }
        compose.onNodeWithTag("agent-menu-codex").performScrollTo().performClick()
        compose.onNodeWithText("Set as default").assertIsDisplayed().performClick()
        compose.waitUntil(5_000) { model.workspace.nodes.single { it.node_id == "demo-mac" }.default_worker_engine == "codex" }
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
    }

    @Test fun screenshotNodesAndQuotaOnPhoneAndTablet() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        // Restore the example's original long hardware name to keep testing ellipsis.
        compose.runOnIdle { model.renameNode(model.workspace.nodes.single { it.node_id == "demo-ios" }, "") }
        compose.waitUntil(10_000) { !model.busy && model.workspace.nodes.single { it.node_id == "demo-ios" }.alias.isEmpty() }
        fun route() { compose.runOnIdle { model.page = Page.Nodes }; compose.waitForIdle() }
        fun text(value: String) = compose.onNodeWithText(value, useUnmergedTree = true)
        fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
        fun select(id: String) {
            tag("node-row-$id").performScrollTo().performClick()
            compose.waitForIdle()
        }
        fun back(english: Boolean) {
            if (!wide) compose.onNodeWithContentDescription(if (english) "Back" else "返回").performClick()
        }
        fun line(node: SemanticsNodeInteraction, ellipsized: Boolean?) {
            node.assertIsDisplayed()
            val layouts = mutableListOf<TextLayoutResult>()
            node.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
            assertEquals(1, layouts.single().lineCount)
            if (ellipsized != null) assertEquals(ellipsized, layouts.single().isLineEllipsized(0))
        }
        for ((lang, mode) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            val english = lang == Language.en
            val theme = if (english) "en-dark" else "zh-light"
            fun t(zh: String, en: String) = if (english) en else zh
            fun shot(scene: String) { compose.mainClock.advanceTimeBy(500); compose.waitForIdle(); captureUxScreenshot("nodes-$theme-$scene") }
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(mode) }
            route()
            tag("node-row-demo-mac").assertIsDisplayed()
            text(t("桌面", "Desktop")).assertDoesNotExist()
            text(t("3 智能体", "3 Agent")).assertDoesNotExist()
            text("CPU 18%").assertDoesNotExist()
            tag("node-name-demo-ios").performScrollTo()
            line(tag("node-name-demo-ios"), true)
            tag("node-status-demo-ios").assertIsDisplayed()
            assertTrue(tag("node-status-demo-ios").fetchSemanticsNode().boundsInRoot.top >=
                tag("node-name-demo-ios").fetchSemanticsNode().boundsInRoot.bottom)
            shot("list")

            select("demo-mac")
            text("macOS 15.4").assertIsDisplayed()
            text(t("设备在线", "Device online")).assertIsDisplayed()
            text("CPU 18%").assertIsDisplayed()
            val sections = listOf(t("设备信息", "Device Info"), t("智能体", "Agents"))
            val sectionNodes = compose.onAllNodes(sections.map { hasText(it) }.reduce { a, b -> a or b },
                useUnmergedTree = true).fetchSemanticsNodes()
            text(t("工作目录", "Working directories")).assertDoesNotExist()
            text(t("授权工作目录", "Authorized working directories")).assertDoesNotExist()
            assertEquals(sections, sectionNodes.mapNotNull { it.config.getOrNull(SemanticsProperties.Text)?.firstOrNull()?.text })
            shot("detail-top")
            tag("agent-quota-codex").performScrollTo().assertIsDisplayed()
            val codex = hasAnyAncestor(hasTestTag("agent-quota-codex"))
            for (v in listOf("5h", "7d", "78%", "46%")) line(compose.onNode(hasText(v) and codex, useUnmergedTree = true), false)
            tag("agent-quota-default").assertDoesNotExist()
            tag("agent-quota-agy").assertExists()
            compose.onNode(hasText(t("默认执行", "Default")) and hasTestTag("agent-badge"), useUnmergedTree = true).assertExists()
            shot("quota")
            compose.onNode(hasTestTag("quota-window-7d") and codex, useUnmergedTree = true).performTouchInput { longClick() }
            text(t("7天剩余 46%", "7-day remaining: 46%") + " · " + t("4天17小时后重置", "Resets in 4d 17h"))
                .assertIsDisplayed()
            shot("quota-tooltip")
            androidx.test.espresso.Espresso.pressBack()
            tag("agent-name-agy").performScrollTo()
            line(tag("agent-name-agy"), if (wide) null else true)
            val badge = compose.onNode(hasText(t("未登录", "Not signed in")) and
                hasAnyAncestor(hasTestTag("agent-card-agy")), useUnmergedTree = true)
            badge.assertIsDisplayed()
            tag("agent-menu-agy").assertIsDisplayed()
            assertTrue(badge.fetchSemanticsNode().boundsInRoot.right <
                tag("agent-menu-agy").fetchSemanticsNode().boundsInRoot.left)
            shot("long-agent")
            text(t("设备能力", "Capabilities")).assertDoesNotExist()
            tag("delete-device").assertDoesNotExist()
            shot("detail-bottom")
            back(english)

            select("demo-linux")
            text("Ubuntu 24.04 LTS").assertIsDisplayed()
            text(t("设备离线", "Device offline")).assertIsDisplayed()
            text("CPU 85%").assertDoesNotExist()
            shot("offline")
            back(english)
            tag("node-row-browser-preview").assertDoesNotExist()
            select("demo-ios")
            text("iOS 18.4").assertIsDisplayed()
            shot("ios")
            back(english)
            val local = model.workspace.nodes.single { it.device_type == "android" }
            select(local.node_id)
            text("Android 15").assertIsDisplayed()
            tag("manage-agents").assertDoesNotExist()
            tag("node-more-menu").performClick()
            text(t("选择接收目录", "Receive folder")).assertIsDisplayed()
            text(t("开启终端", "Open terminal")).assertDoesNotExist()
            androidx.test.espresso.Espresso.pressBack()
            shot("android")
            back(english)
            if (wide) {
                // Reset the wide detail by navigating away and back to Nodes.
                compose.runOnIdle { model.page = Page.Projects }
                compose.waitForIdle()
                route()
            }
        }
    }

    @Test fun groupedQuotaCardsAndFullDetailsInBothLanguagesAndThemes() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
        tag("node-row-demo-mac").performScrollTo().performClick()
        fun inside(scope: String, matcher: SemanticsMatcher) =
            compose.onNode(matcher and hasAnyAncestor(hasTestTag(scope)), useUnmergedTree = true)
        fun singleLine(node: SemanticsNodeInteraction) {
            node.assertIsDisplayed()
            val layouts = mutableListOf<TextLayoutResult>()
            node.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
            assertEquals(1, layouts.single().lineCount)
            assertFalse(layouts.single().isLineEllipsized(0))
        }
        val card = "agent-quota-agy"
        val codex = "agent-quota-codex"
        val gemini = "quota-group-Gemini Models"
        val other = "quota-group-Claude and GPT models"
        val groups = listOf(gemini, other)
        fun bounds(node: SemanticsNodeInteraction) = node.fetchSemanticsNode().boundsInRoot
        for (lang in listOf(Language.zh, Language.en)) for (theme in listOf(Appearance.light, Appearance.dark)) {
            val english = lang == Language.en
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme) }
            tag("agent-card-agy").performScrollTo().assertIsDisplayed()
            tag("agent-card-codex").assertIsDisplayed()
            for (name in listOf("Gemini Models", "Claude and GPT models")) {
                singleLine(inside(card, hasText(name)))
                inside(codex, hasText(name)).assertDoesNotExist()
            }
            assertTrue(bounds(tag(gemini)).bottom < bounds(tag(other)).top)
            val rows = listOf(Triple(gemini, "7d", "89%"), Triple(gemini, "5h", "96%"),
                Triple(other, "7d", "100%"), Triple(other, "5h", "100%"),
                Triple(codex, "5h", "78%"), Triple(codex, "7d", "46%"))
            val left = bounds(inside(gemini, hasText("7d"))).left
            val progress = bounds(inside(gemini, hasTestTag("quota-progress-7d")))
            for ((group, label, percent) in rows) {
                val row = inside(group, hasTestTag("quota-window-$label"))
                row.assertIsDisplayed()
                val labelNode = inside(group, hasText(label))
                val percentNode = compose.onNode(hasText(percent) and hasAnyAncestor(
                    hasTestTag("quota-window-$label") and hasAnyAncestor(hasTestTag(group))),
                    useUnmergedTree = true)
                singleLine(labelNode); singleLine(percentNode)
                assertEquals(left, bounds(labelNode).left, 1f)
                val progressNode = inside(group, hasTestTag("quota-progress-$label"))
                assertEquals(progress.left, bounds(progressNode).left, 1f)
                assertEquals(progress.right, bounds(progressNode).right, 1f)
                val menuRight = bounds(tag(if (group == codex) "agent-menu-codex" else "agent-menu-agy")).right
                assertEquals(menuRight, bounds(percentNode).right, 1f)
                val reset = inside(group, hasTestTag("quota-reset-$label"))
                if (group == other && label == "5h") reset.assertDoesNotExist()
                else {
                    singleLine(reset)
                    assertEquals(bounds(progressNode).left, bounds(reset).left, 1f)
                    assertTrue(bounds(progressNode).bottom <= bounds(reset).top)
                }
            }
            // No heading or blank inset is inserted above Codex's first window.
            assertEquals(bounds(tag(codex)).top, bounds(inside(codex, hasTestTag("quota-window-5h"))).top, 1f)
            assertEquals(groups.size, compose.onAllNodes(hasTestTag(gemini) or hasTestTag(other),
                useUnmergedTree = true).fetchSemanticsNodes().size)
            tag("node-more-menu").assertIsDisplayed()
            tag("manage-agents").assertIsDisplayed()
            val right = bounds(tag("agent-menu-agy")).right
            assertEquals(right, bounds(tag("node-more-menu")).right, 1f)
            assertEquals(right, bounds(tag("manage-agents")).right, 1f)
            compose.onNodeWithText(if (english) "Capabilities" else "设备能力").assertDoesNotExist()
            compose.onNodeWithText(if (english) "File transfer" else "文件传输").assertDoesNotExist()
            tag("delete-device").assertDoesNotExist()
            val scene = "quota-group-${lang.name}-${theme.name}"
            captureUxScreenshot(scene)
            tag("node-more-menu").performClick()
            val menuItems = listOf("node-action-SendFile", "node-action-Terminal", "node-action-Desktop", "node-action-Rename", "delete-device")
            menuItems.forEach { tag(it).assertIsDisplayed() }
            for ((before, after) in menuItems.zipWithNext()) assertTrue(bounds(tag(before)).bottom <= bounds(tag(after)).top)
            captureUxScreenshot("$scene-more")
            tag("delete-device").performClick()
            compose.onNodeWithText(if (english) "Delete this device?" else "删除此设备？").assertIsDisplayed()
            compose.onNodeWithText(if (english) "Cancel" else "取消").performClick()
            tag("manage-agents").performClick()
            compose.onNodeWithTag("agent-switch-codex").assertIsDisplayed()
            compose.onNodeWithText(if (english) "Done" else "完成").performClick()
            // Press either a window or the surrounding quota block: both open all groups.
            if (english) tag(card).performTouchInput { longClick() }
            else inside(gemini, hasTestTag("quota-window-7d")).performTouchInput { longClick() }
            val popup = "quota-details-agy"
            val heading1 = inside(popup, hasText("Gemini Models"))
            val heading2 = inside(popup, hasText("Claude and GPT models"))
            heading1.assertIsDisplayed(); heading2.assertIsDisplayed()
            val details = if (english) listOf(
                "7-day remaining: 89% · Resets in 6d 8h", "5-hour remaining: 96% · Resets in 3h 25m",
                "7-day remaining: 100% · Resets in 6d 6h", "5-hour remaining: 100%"
            ) else listOf(
                "7天剩余 89% · 6天8小时后重置", "5小时剩余 96% · 3小时25分钟后重置",
                "7天剩余 100% · 6天6小时后重置", "5小时剩余 100%"
            )
            // Preview reset countdowns may advance by a minute during the full test.
            val descriptions = details.map { description ->
                val prefix = description.substringBefore(" · ")
                inside(popup, hasText(prefix, substring = true)).assertIsDisplayed()
            }
            assertTrue(bounds(heading1).bottom <= bounds(descriptions[0]).top)
            assertTrue(bounds(descriptions[1]).bottom <= bounds(heading2).top)
            assertTrue(bounds(heading2).bottom <= bounds(descriptions[2]).top)
            captureUxScreenshot("$scene-details")
            androidx.test.espresso.Espresso.pressBack()
            tag(popup).assertDoesNotExist()
        }
        // Preview exercises both existing operation destinations without contacting a real node.
        tag("node-more-menu").performClick()
        tag("node-action-Terminal").performClick()
        compose.onNodeWithText("Terminal").assertIsDisplayed()
        compose.onNodeWithText("[Preview] PaiCo> ", substring = true).assertIsDisplayed()
        compose.onNodeWithContentDescription("Back").performClick()
        tag("node-more-menu").performClick()
        tag("node-action-Desktop").performClick()
        compose.onNodeWithText("Remote desktop").assertIsDisplayed()
        compose.onNodeWithText("Disconnect").performClick()
        tag("agent-card-codex").assertIsDisplayed()
    }
}
