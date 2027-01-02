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
class DisplaySettingsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun settingsKeepAppearanceButNotAnIconPicker() {
        assertEquals(EXPECTED_UI_TEST_APP_ID, compose.activity.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        assertEquals(AuthUiState.SignedOut, compose.detectAuthState())
        val saved = AppStorage.current(compose.activity).settings()
        val themes = listOf(Appearance.light, Appearance.dark)
        val languages = listOf(Language.en, Language.zh)
        for (theme in themes) for (language in languages) {
            compose.runOnIdle { model.changeAppearance(theme); model.changeLanguage(language) }
            compose.onNodeWithTag("brand-icon-${theme.name}").assertIsDisplayed()
            val opposite = if (theme == Appearance.light) Appearance.dark else Appearance.light
            compose.onNodeWithTag("brand-icon-${opposite.name}").assertDoesNotExist()
            captureUxScreenshot("display-${language.name}-${theme.name}-login")
        }

        compose.enterPreviewIfSignedOut(model)
        val wide = compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()
        assertEquals(InstrumentationRegistry.getArguments().getString("viewport") == "tablet", wide)
        for (theme in themes) for (language in languages) {
            compose.runOnIdle { model.changeAppearance(theme); model.changeLanguage(language) }
            val en = language == Language.en
            if (wide) {
                compose.onNodeWithTag("tablet-user-menu-trigger").performClick()
                compose.onNodeWithTag("tablet-user-Settings").performClick()
                compose.onNodeWithTag("tablet-settings-dialog").assertIsDisplayed()
            } else {
                compose.onNodeWithTag("nav-Me").performClick()
            }

            val appearance = compose.onNodeWithText(if (en) "Appearance and text size" else "外观与字号")
            if (!wide) {
                appearance.performScrollTo().assertTextEquals(model.t("外观与字号", "Appearance and text size"))
                compose.onNodeWithText(model.t("语言", "Language")).assertTextEquals(model.t("语言", "Language"))
                compose.onNodeWithTag("settings-updates").assertTextEquals(model.t("派派协作", "PaiCo"))
                compose.onNodeWithTag("usage-entry").assertTextEquals(model.t("Token 用量", "Token usage"))
            }
            appearance.assertIsDisplayed()
            compose.onNodeWithText("App Icon", useUnmergedTree = true).assertDoesNotExist()
            compose.onNodeWithText("应用图标", useUnmergedTree = true).assertDoesNotExist()
            compose.onNodeWithTag("app-icon-controls", useUnmergedTree = true).assertDoesNotExist()
            captureUxScreenshot("display-${language.name}-${theme.name}-settings")

            compose.onNodeWithTag("message-size").assertDoesNotExist()
            appearance.performClick()
            fun back() = compose.onNodeWithContentDescription(if (wide) model.t("返回设置", "Back to settings")
                else model.t("返回", "Back")).performClick()
            val slider = compose.onNodeWithTag("message-size")
            slider.performScrollTo()
            for (index in listOf(0, 1, 2, 3, 1)) {
                slider.performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.SetProgress) { it(index.toFloat()) }
                compose.runOnIdle {
                    assertEquals(listOf(90, 100, 115, 130)[index], model.messageSize)
                    assertEquals(model.messageSize, saved.getInt("messageSize", -1))
                }
                if (index == 3) {
                    slider.performScrollTo().assertIsDisplayed()
                    captureUxScreenshot("display-${language.name}-${theme.name}-large")
                }
            }
            if (en) {
                val next = if (theme == Appearance.light) Appearance.dark else Appearance.light
                compose.onNodeWithText(if (next == Appearance.dark) "Dark" else "Light").performClick()
                compose.runOnIdle {
                    assertEquals(next, model.display.appearance)
                    assertEquals(next.name, saved.getString("appearance", null))
                }
            }
            back()
            compose.onNodeWithTag("settings-updates").performScrollTo().performClick()
            compose.onNodeWithTag("brand-icon-${model.display.appearance.name}", useUnmergedTree = true).assertIsDisplayed()
            captureUxScreenshot("display-${language.name}-${theme.name}-about")
            back()
            compose.onNodeWithText(model.t("语言", "Language")).performScrollTo().performClick()
            compose.onNodeWithText(if (en) "English" else "简体中文").assertIsSelected()
            captureUxScreenshot("display-${language.name}-${theme.name}-choices")
            if (!en) {
                compose.onNodeWithText("跟随系统").performClick()
                compose.runOnIdle { assertEquals(Language.system, model.display.language) }
            }
            val query = compose.onNodeWithTag("language-query")
            query.performTextInput("zzz")
            compose.onNodeWithText(model.t("未找到语言", "No languages found")).assertIsDisplayed()
            query.performTextReplacement("en")
            compose.onNodeWithText("English").assertIsDisplayed()
            compose.onNodeWithText("简体中文").assertDoesNotExist()
            compose.onNodeWithText("English").performClick().assertIsSelected()
            compose.runOnIdle {
                assertEquals(Language.en, model.display.language)
                assertEquals("en", saved.getString("language", null))
            }
            captureUxScreenshot("display-${language.name}-${theme.name}-language")
            back()
            if (wide) {
                compose.onNodeWithContentDescription(model.t("关闭设置", "Close settings")).performClick()
            } else {
                compose.onNodeWithTag("nav-Bots").performClick()
            }
        }
    }
}
