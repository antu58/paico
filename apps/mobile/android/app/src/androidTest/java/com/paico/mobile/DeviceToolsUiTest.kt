package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class DeviceToolsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private fun tryImplicitDismiss() {
        val ui = InstrumentationRegistry.getInstrumentation().uiAutomation
        for (gesture in listOf("tap 16 410", "swipe 32 440 32 1100 200")) {
            android.os.ParcelFileDescriptor.AutoCloseInputStream(ui.executeShellCommand("input $gesture")).use { it.readBytes() }
        }
        androidx.test.espresso.Espresso.pressBack()
    }

    @Test fun deviceWork() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.enterPreview(PreviewEndpoint(false)) }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
        compose.onNodeWithTag("device-accept-work").assertDoesNotExist()
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(theme) }
            for (paused in listOf(true, false)) {
                compose.onNodeWithTag("node-more-menu").performClick()
                val action = compose.onNodeWithText(if (paused) "暂停使用" else "允许使用").assertIsDisplayed()
                captureUxScreenshot("device-menu-$theme-$paused")
                action.performClick()
                compose.waitUntil(10_000) { !model.busy && model.workspace.nodes.single { it.node_id == "demo-mac" }.workPaused == paused }
                val status = if (paused) "已暂停使用" else "设备在线"
                compose.onNode(hasText(status) and hasAnyAncestor(hasTestTag("resource-detail-pane"))).assertIsDisplayed()
                if (paused && compose.onAllNodesWithTag("resource-list").fetchSemanticsNodes().isNotEmpty()) {
                    compose.onNode(hasText(status) and hasAnyAncestor(hasTestTag("resource-list"))).assertIsDisplayed()
                }
                captureUxScreenshot("device-work-$theme-$paused")
            }
        }
    }

    @Test fun loginLayout() {
        val probes = mutableListOf(AgentProbe("codex", true, false, status = "needs_login", managed = true))
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.clipboard = TestClipboard()
            model.enterPreview(PreviewEndpoint(false, managedProbes = probes))
        }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        fun tag(id: String) = compose.onNodeWithTag(id)
        tag("node-row-demo-mac").performScrollTo().performClick()
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            var reference = emptyList<androidx.compose.ui.geometry.Rect>()
            for (agent in listOf(false, true)) {
                val prefix = if (agent) "agent-login" else "device-tool"
                tag(if (agent) "agent-login-codex" else "device-tool-sign-in").performScrollTo().performClick()
                compose.waitUntil(5_000) { compose.onAllNodesWithTag("$prefix-code").fetchSemanticsNodes().isNotEmpty() }
                val cancel = compose.onNodeWithText(if (language == Language.zh) "取消登录" else "Cancel sign-in")
                val scene = "$prefix-${language.name}-${appearance.name}"
                val buttons = listOf(tag("$prefix-code"), tag("$prefix-copy"), tag("$prefix-authorize"), cancel)
                val bounds = buttons.map { it.fetchSemanticsNode().boundsInWindow }
                android.util.Log.i("LoginLayout", "$scene $bounds")
                captureUxScreenshot(scene)
                if (agent) assertEquals(reference, bounds) else reference = bounds
                cancel.assertIsDisplayed().performClick()
                tag("$prefix-code").assertDoesNotExist()
            }
        }
        tag("agent-login-codex").performScrollTo().performClick()
        tag("agent-login-code").assertIsDisplayed()
        compose.runOnIdle {
            probes[0] = AgentProbe("codex", true, true, status = "ready", managed = true)
            model.refresh()
        }
        compose.waitUntil(5_000) { compose.onAllNodesWithText("Signed in to Codex").fetchSemanticsNodes().size == 1 }
        tag("agent-login-code").assertDoesNotExist()
        compose.onNodeWithText("Signed in to Codex").assertIsDisplayed()
        captureUxScreenshot("codex-success")
    }

    @Test fun managedLogin() {
        val clipboard = TestClipboard()
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.clipboard = clipboard
            model.enterPreview(PreviewEndpoint(false, managedProbes = listOf(
                AgentProbe("codex", true, true, status = "ready", managed = true))))
        }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
        compose.onNodeWithTag("cli-menu-codex").performScrollTo().performClick()
        captureUxScreenshot("tools-logout")
        compose.onNodeWithText("退出登录").performClick()
        compose.waitUntil(10_000) { compose.onAllNodesWithTag("agent-login-codex").fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithTag("agent-login-codex").performScrollTo().performClick()
        compose.onNodeWithTag("agent-login-code").assertTextEquals("DEMO-12345")
        compose.onNodeWithText("Ctrl+C").assertDoesNotExist()
        compose.onNodeWithText("命令").assertDoesNotExist()
        compose.onNodeWithTag("agent-login-authorize").assertIsDisplayed()
        captureUxScreenshot("tools-codex")
        tryImplicitDismiss()
        compose.onNodeWithTag("agent-login-copy").performClick()
        assertEquals("DEMO-12345", clipboard.text)
        compose.onNodeWithTag("agent-login-authorize").performClick()
        compose.onNodeWithText("取消登录").assertIsDisplayed().performClick()
        compose.onNodeWithTag("agent-login-code").assertDoesNotExist()
    }

    @Test fun offlineDeviceToolsMatrix() {
        val instrument = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrument.targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }

        fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
        fun enter(node: String) = tag("node-row-$node").performScrollTo().performClick()
        fun back(english: Boolean) {
            if (compose.onAllNodesWithTag("node-row-demo-mac").fetchSemanticsNodes().isEmpty())
                compose.onNodeWithContentDescription(if (english) "Back" else "返回").performClick()
        }
        fun waitTag(value: String) = compose.waitUntil(5_000) { compose.onAllNodesWithTag(value, useUnmergedTree = true).fetchSemanticsNodes().isNotEmpty() }
        fun assertStatus(label: String) { tag("device-tool-github-status").assertIsDisplayed().assertTextEquals(label) }
        fun signIn() = tag("device-tool-sign-in").performScrollTo().performClick()
        fun disconnect() = tag("device-tool-disconnect").performScrollTo().performClick()
        fun confirm() = tag("device-tool-disconnect-confirm").performClick()
        fun authorize() {
            tag("device-tool-authorize").performClick()
            waitTag("device-tool-disconnect")
            tag("device-tool-code").assertDoesNotExist()
        }

        for (lang in listOf(Language.zh, Language.en)) for (theme in listOf(Appearance.light, Appearance.dark)) {
            val english = lang == Language.en
            val signedOut = if (english) "Signed out" else "未登录"
            val suffix = "tools-${lang.name}-${theme.name}"
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme) }
            compose.runOnIdle { model.page = Page.Nodes }
            enter("demo-no-cli")
            tag("device-tool-disconnect").performScrollTo(); assertStatus("@octo-preview")
            captureUxScreenshot("$suffix-signed-in")
            disconnect()
            tag("device-tool-disconnect-confirm").assertIsDisplayed()
            captureUxScreenshot("$suffix-disconnect")
            tag("device-tool-close").performClick(); assertStatus("@octo-preview")
            disconnect(); confirm(); waitTag("device-tool-sign-in"); assertStatus(signedOut)
            // Restore the preview fixture for the next theme/language pair.
            signIn(); waitTag("device-tool-code"); authorize(); back(english)

            compose.runOnIdle { model.page = Page.Nodes }
            enter("demo-mac")
            tag("device-tool-sign-in").performScrollTo(); assertStatus(signedOut)
            signIn(); waitTag("device-tool-code")
            tag("device-tool-code").assertTextEquals("DEMO-390A")
            captureUxScreenshot("$suffix-device-code")
            tryImplicitDismiss()
            tag("device-tool-code").assertExists()
            tag("device-tool-close").performClick()
            tag("device-tool-code").assertDoesNotExist(); assertStatus(signedOut)
            signIn(); waitTag("device-tool-code"); authorize(); assertStatus("@octo-preview")
            compose.onNodeWithText(if (english) "Signed in to GitHub" else "GitHub 登录成功").assertIsDisplayed()
            captureUxScreenshot("$suffix-connected")
            tag("device-tool-more").performScrollTo().performClick()
            tag("device-tool-remove").performClick()
            captureUxScreenshot("$suffix-remove")
            tag("device-tool-remove-confirm").performClick()
            waitTag("device-tools-heading")
            tag("device-tools-heading").performScrollTo()
            tag("device-tools-empty").assertDoesNotExist()
            tag("device-tool-github-status").assertDoesNotExist()
            captureUxScreenshot("$suffix-empty")
            tag("device-tool-add").performScrollTo().performClick()
            tag("device-tool-install").assertIsDisplayed()
            captureUxScreenshot("$suffix-picker")
            tag("device-tool-install").performClick()
            waitTag("device-tool-sign-in")
            tag("device-tool-sign-in").performScrollTo(); assertStatus(signedOut)
            captureUxScreenshot("$suffix-added")
            back(english)

            enter("demo-linux")
            tag("device-tools-heading").performScrollTo()
            tag("device-tools-empty").assertDoesNotExist()
            tag("device-tool-github-status").assertDoesNotExist()
            tag("device-tool-sign-in").assertDoesNotExist(); tag("device-tool-disconnect").assertDoesNotExist()
            captureUxScreenshot("$suffix-not-installed")
            back(english)
            enter("demo-ios"); tag("device-tools-heading").assertDoesNotExist(); back(english)
            tag("node-row-browser-preview").assertDoesNotExist()
        }
    }

    @Test fun repeatGitHubCodeCopy() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val clipboard = TestClipboard()
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.clipboard = clipboard }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        fun tag(name: String) = compose.onNodeWithTag(name)
        tag("node-row-demo-mac").performScrollTo().performClick()
        tag("device-tool-sign-in").performScrollTo().performClick()
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("device-tool-code").fetchSemanticsNodes().isNotEmpty() }
        repeat(2) { tag("device-tool-copy").assertIsEnabled().performTouchInput { click() } }
        compose.onNodeWithText("Copied").assertIsDisplayed()
        assertEquals(2, clipboard.writes)
        assertEquals("DEMO-390A", clipboard.text)
        androidx.test.espresso.Espresso.pressBack()
        tag("device-tool-code").assertExists()
        tag("device-tool-close").performClick()
        tag("device-tool-code").assertDoesNotExist()
        tag("device-tool-github-status").assertTextEquals("Signed out")
    }
}
