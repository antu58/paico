package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class DeviceAliasUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun serverDesktopAndMobileRenameWithRestoreAndValidation() {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Nodes }
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
        fun node(id: String) = model.workspace.nodes.single { it.node_id == id }
        fun enter(id: String) = tag("node-row-$id").performScrollTo().performClick()
        fun back(english: Boolean) {
            if (!wide) compose.onNodeWithContentDescription(if (english) "Back" else "返回").performClick()
        }
        fun shot(scene: String) {
            compose.waitForIdle()
            // Android's IME animates independently of Compose's test clock.
            // Let the real transition finish before archiving the visual state.
            Thread.sleep(700)
            captureUxScreenshot(scene)
        }
        fun openRename() {
            tag("node-more-menu").assertIsDisplayed().performClick()
            tag("node-action-Rename").assertIsDisplayed().performClick()
        }
        fun save(english: Boolean, id: String, value: String) {
            compose.onNodeWithText(if (english) "Save" else "保存").performClick()
            compose.waitUntil(10_000) { !model.busy && node(id).alias == value }
            tag("device-alias-input").assertDoesNotExist()
        }
        for (lang in listOf(Language.zh, Language.en)) for (theme in listOf(Appearance.light, Appearance.dark)) {
            val english = lang == Language.en
            val suffix = "${lang.name}-${theme.name}"
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme) }
            enter("demo-linux")
            tag("node-more-menu").assertIsDisplayed().performClick()
            tag("node-action-Rename").assertIsDisplayed()
            tag("delete-device").assertIsDisplayed()
            shot("device-alias-$suffix-server-menu")
            tag("node-action-Rename").performClick()
            compose.onNodeWithText(if (english) "Rename device" else "修改设备名称").assertIsDisplayed()
            val name = if (english) "Linux workspace" else "我的 Linux"
            tag("device-alias-input").performTextReplacement(name)
            tag("device-alias-input").assertTextContains(name)
            compose.waitForIdle()
            shot("device-alias-$suffix-dialog")
            save(english, "demo-linux", name)
            tag("node-original-name").assertIsDisplayed()
            compose.onAllNodesWithText(name).onFirst().assertIsDisplayed()
            shot("device-alias-$suffix-saved")
            openRename()
            tag("device-alias-input").assertTextContains(name)
            tag("device-alias-input").performTextReplacement("🚀".repeat(61))
            compose.onNodeWithText(if (english) "Save" else "保存").assertIsNotEnabled()
            tag("device-alias-input").performTextReplacement("")
            save(english, "demo-linux", "")
            tag("node-original-name").assertDoesNotExist()
            assertEquals(node("demo-linux").name, node("demo-linux").displayName)
            shot("device-alias-$suffix-restored")
            back(english)
            tag("node-name-demo-linux").assertTextEquals(model.nodeDisplayName(node("demo-linux")))
        }
        enter("demo-mac")
        openRename()
        tag("device-alias-input").performTextReplacement(" Studio Desk ")
        save(true, "demo-mac", "Studio Desk")
        tag("node-original-name").assertTextEquals("Original name · Mac Studio")
        back(true)
        tag("node-name-demo-mac").assertTextEquals("Studio Desk")
        shot("device-alias-en-dark-list-saved")
        enter("demo-ios")
        openRename()
        tag("device-alias-input").assertTextContains("Personal iPhone")
        tag("device-alias-input").performTextReplacement("")
        save(true, "demo-ios", "")
        tag("node-original-name").assertDoesNotExist()
        back(true)
        tag("node-name-demo-ios").assertTextEquals(node("demo-ios").name)
        shot("device-alias-en-dark-list-restored")
        val local = model.workspace.nodes.single { it.device_type == "android" }
        enter(local.node_id)
        openRename()
        tag("device-alias-input").performTextReplacement("Android test phone")
        save(true, local.node_id, "Android test phone")
        back(true)
        tag("node-name-${local.node_id}").assertTextEquals("Android test phone")
        tag("node-row-browser-preview").assertDoesNotExist()
        compose.runOnIdle { model.openProject("p-1", "project") }
        compose.onNodeWithTag("project-info-tab").performClick()
        compose.onAllNodesWithText("Studio Desk", substring = true).onFirst().performScrollTo().assertIsDisplayed()
        shot("device-alias-en-dark-project")
    }
}
