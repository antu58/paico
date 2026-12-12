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
class CodexResetCardsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    @Test fun defaultCodexMenuAndResetCardBothThemes() {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark); model.page = Page.Nodes }
        compose.onNodeWithTag("node-row-demo-mac").performScrollTo().performClick()
        fun menu() = compose.onNodeWithTag("agent-menu-codex", useUnmergedTree = true).performScrollTo().assertIsEnabled().performClick()
        menu()
        compose.onNodeWithText("Set as default").performClick()
        compose.waitUntil(10_000) {
            !model.busy && model.workspace.nodes.first { it.node_id == "demo-mac" }.default_worker_engine == "codex"
        }
        for ((lang, theme) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            val en = lang == Language.en
            fun t(zh: String, enText: String) = if (en) enText else zh
            compose.runOnIdle { model.changeLanguage(lang); model.changeAppearance(theme) }
            compose.onNode(hasText(t("默认执行", "Default")) and hasTestTag("agent-badge"), useUnmergedTree = true).assertIsDisplayed()
            menu()
            compose.onNodeWithText(t("设为默认", "Set as default")).assertDoesNotExist()
            compose.onNodeWithText(t("重置卡", "Reset cards")).assertIsDisplayed()
            captureUxScreenshot("codex-default-menu-${lang.name}-${theme.name}")
            compose.onNodeWithText(t("重置卡", "Reset cards")).performClick()
            compose.waitUntil(10_000) { compose.onAllNodesWithText(t("使用", "Use")).fetchSemanticsNodes().size == 2 }
            captureUxScreenshot("codex-reset-cards-${lang.name}-${theme.name}")
            if (en) {
                compose.onAllNodesWithText("Use")[0].performClick()
                compose.waitUntil(10_000) { compose.onAllNodesWithTag("reset-cards-notice").fetchSemanticsNodes().isNotEmpty() }
                compose.onNodeWithText("Reset card used. Codex quota has been reset.").assertIsDisplayed()
            }
            compose.onNodeWithText(t("关闭", "Close")).performClick()
        }
        compose.waitUntil(10_000) {
            model.workspace.nodes.first { it.node_id == "demo-mac" }.agents.first { it.engine == "codex" }.quota?.windows?.all { it.used_percent == 0.0 } == true
        }
    }
}
