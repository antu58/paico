package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import org.junit.Rule
import org.junit.Test

class SecretsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun chineseLight() = verify(Language.zh, Appearance.light)
    @Test fun englishDark() = verify(Language.en, Appearance.dark)

    private fun verify(language: Language, theme: Appearance) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun tag(id: String) = compose.onNodeWithTag(id, useUnmergedTree = true)
        fun await(id: String) = compose.waitUntil(10_000) {
            compose.onAllNodesWithTag(id, useUnmergedTree = true).fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
        }
        fun shot(name: String) {
            compose.waitForIdle()
            captureUxScreenshot("m4-${language.name}-$name")
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(theme)
            model.enterPreview(PreviewEndpoint(language == Language.en))
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        compose.runOnIdle { model.page = Page.Me }
        await("secrets-entry")
        tag("secrets-entry").performScrollTo().performClick()
        await("secret-create")
        tag("secret-create").performClick()
        await("secret-editor")
        tag("secret-name").performTextInput(model.t("发布签名", "Release signing"))
        tag("secret-handle").performTextInput("release-signing")
        tag("secret-env").performTextInput("RELEASE_KEY")
        tag("secret-value").performTextInput("test-only")
        tag("secret-purpose").performTextInput(model.t("为候选版本签名", "Sign release candidates"))
        tag("secret-editor").performTouchInput { click(androidx.compose.ui.geometry.Offset(width / 2f, 15f)) }
        tag("secret-name").performScrollTo()
        shot("form")
        compose.onAllNodesWithTag("secret-grant", useUnmergedTree = true).onFirst().performScrollTo().performClick()
        tag("secret-save").performClick()
        await("secret-row")
        tag("secret-row").assertIsDisplayed()
        compose.waitUntil(6_000) { compose.onAllNodesWithText(model.t("密钥已保存", "Secret saved")).fetchSemanticsNodes().isEmpty() }
        shot("list")
        tag("secret-row").performClick()
        await("secret-editor")
        tag("secret-enabled").performScrollTo().performClick()
        tag("secret-save").performClick()
        compose.onNodeWithText(model.t("停用", "Disable")).assertIsDisplayed()
        shot("confirm")
        compose.onNodeWithText(model.t("停用", "Disable")).performClick()
        compose.onNodeWithText(model.t("已停用", "Disabled")).assertIsDisplayed()
    }
}
