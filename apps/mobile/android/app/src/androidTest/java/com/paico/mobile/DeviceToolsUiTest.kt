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

    @Test fun offlineDeviceToolsMatrix() {
        val instrument = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrument.targetContext.packageName)
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }

        fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
        fun enter(node: String) = tag("node-row-$node").performScrollTo().performClick()
        fun back(english: Boolean) { if (!wide) compose.onNodeWithContentDescription(if (english) "Back" else "返回").performClick() }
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
            tag("node-row-cloud").performScrollTo().performClick()
            tag("device-tool-disconnect").performScrollTo(); assertStatus("@octo-preview")
            captureUxScreenshot("$suffix-cloud")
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
            tag("device-tool-close").performClick()
            tag("device-tool-code").assertDoesNotExist(); assertStatus(signedOut)
            signIn(); waitTag("device-tool-code"); authorize(); assertStatus("@octo-preview")
            disconnect(); confirm(); waitTag("device-tool-sign-in"); back(english)

            enter("demo-linux")
            tag("device-tool-github-status").performScrollTo()
            assertStatus(if (english) "Not installed · Install GitHub CLI (gh)" else "未安装 · 请安装 GitHub CLI (gh)")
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
        tag("device-tool-code").assertDoesNotExist()
        tag("device-tool-github-status").assertTextEquals("Signed out")
    }
}
