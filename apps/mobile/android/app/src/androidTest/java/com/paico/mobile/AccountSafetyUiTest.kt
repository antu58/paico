package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.Density
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class AccountSafetyUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()
    private val wide get() = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
    private fun tag(value: String) = compose.onNodeWithTag(value)
    private fun text(value: String) = compose.onNodeWithText(value)
    private fun shot(name: String) {
        compose.waitForIdle()
        // Window and keyboard animations run outside the Compose test clock.
        android.os.SystemClock.sleep(if (name.endsWith("keyboard")) 1500 else 700)
        compose.waitForIdle()
        captureUxScreenshot("account-$name")
    }

    private fun preview(): AppModel {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnUiThread {
            check(BuildConfig.UI_TEST_STORAGE && !model.signedIn && !model.retryRestore)
            model.changeLanguage(Language.en)
            model.enterPreview()
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        return model
    }

    @OptIn(ExperimentalTestApi::class)
    @Test fun routesAndConfirmation() {
        val model = preview()
        compose.runOnUiThread { model.page = Page.Me }
        compose.setContent {
            val dark = model.display.dark(false)
            SideEffect {
                val light = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
                compose.activity.window.insetsController?.setSystemBarsAppearance(if (dark) 0 else light, light)
            }
            LinearTheme(dark) { AuthStateContent(model) }
        }
        assertEquals(wide, compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty())
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark,
            Language.zh to Appearance.dark, Language.en to Appearance.light)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            fun t(zh: String, en: String) = if (language == Language.en) en else zh
            fun capture(name: String) = shot("${language.name}-${appearance.name}-$name")
            val cancel = text(t("取消", "Cancel"))
            tag("account-signout").assertDoesNotExist()
            text(t("退出登录", "Sign Out")).assertDoesNotExist()
            tag("me-identity").performScrollTo()
            capture("settings")
            tag("me-identity").performClick()
            tag("account-delete").performScrollTo().assertTouchTarget()
            tag("account-signout").assertTouchTarget()
            capture("center")
            tag("account-signout").performClick()
            tag("delete-phrase").assertDoesNotExist()
            capture("signout")
            cancel.performClick()
            assertTrue(model.signedIn)
            tag("account-delete").performClick()
            val warning = compose.onNodeWithText(t("你电脑上的本地项目文件不受影响。", "Local project files on your computer won’t be affected."), substring = true)
            warning.assertIsDisplayed()
            capture("warning")
            val input = tag("delete-phrase")
            val send = text(t("发送验证码", "Send code"))
            val phrase = t("我确认注销账号", "I confirm account deletion")
            val identifier = text(t("已验证的邮箱或手机号", "Verified email or phone"))
            input.performTextReplacement(phrase)
            send.assertIsNotEnabled()
            cancel.performClick()
            tag("account-delete").performClick()
            input.assertTextEquals("")
            identifier.performTextReplacement("linfeng@example.com")
            send.assertIsNotEnabled()
            input.performTextReplacement(phrase)
            send.assertIsEnabled().performClick()
            val code = text(t("六位验证码", "Six-digit code"))
            val confirm = tag("delete-confirm")
            confirm.assertIsNotEnabled()
            code.performScrollTo().performTextReplacement("123456")
            for (invalid in listOf("", phrase.dropLast(1), phrase + "!", " $phrase", "$phrase ", phrase.uppercase() + t("错", ""))) {
                input.performTextReplacement(invalid)
                confirm.assertIsNotEnabled()
            }
            input.performTextReplacement(phrase.dropLast(1))
            input.performImeAction()
            code.performScrollTo()
            capture("disabled")
            input.performTextReplacement(phrase)
            input.performImeAction()
            confirm.assertIsEnabled()
            capture("enabled")
            input.performTextReplacement("$phrase ")
            confirm.assertIsNotEnabled()
            input.performTextReplacement(phrase)
            input.performScrollTo().performClick()
            if (appearance == Appearance.dark) {
                capture("keyboard")
                warning.performScrollTo().assertIsDisplayed()
                identifier.performScrollTo().assertIsDisplayed()
                input.performScrollTo().assertIsDisplayed()
                code.performScrollTo().assertIsDisplayed()
                cancel.assertIsDisplayed()
                confirm.assertIsDisplayed()
                capture("keyboard-code")
            }
            input.performImeAction()
            input.performClick().performKeyInput { pressKey(Key.Enter) }
            cancel.performClick()
            assertTrue(model.signedIn)
            tag("account-delete").performClick()
            input.assertTextEquals("")
            cancel.performClick()
            compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
        }
        if (wide) {
            compose.runOnIdle { model.page = Page.Nodes }
            for (route in listOf("Settings", "Account", "SignOut")) {
                tag("tablet-user-menu-trigger").performClick()
                tag("tablet-user-$route").performClick()
                if (route == "Settings") {
                    tag("account-signout").assertDoesNotExist()
                    tag("me-identity").performClick()
                    tag("tablet-settings-dialog").assertDoesNotExist()
                }
                if (route != "SignOut") tag("account-signout").performClick()
                text("Sign Out?").assertIsDisplayed()
                text("Cancel").performClick()
                if (route == "Account") tag("rail-overlay-back").performClick()
                if (route == "Settings") compose.onNodeWithContentDescription("Back").performClick()
                if (route == "Settings") compose.onNodeWithContentDescription("Close settings").performClick()
                if (route == "SignOut") tag("rail-overlay-close").performClick()
            }
            compose.runOnIdle { model.page = Page.Me }
        }
        tag("me-identity").performScrollTo().performClick()
        tag("account-signout").performClick()
        text("Confirm").performClick()
        compose.waitUntil(10_000) { !model.signedIn && !model.busy }
        tag(AuthUiState.SignedOut.tag).assertIsDisplayed()
        assertNull(model.workspace.account)
    }

    @Test fun failureAndReentry() {
        val model = preview()
        var unavailable = true
        var deletes = 0
        val finish = CompletableDeferred<Unit>()
        val request: AccountRequest = { path, method, body ->
            if (unavailable) throw ApiFailure(400, json("error" to "account_session_unavailable"))
            if (path.startsWith("/api/me/deletion")) assertEquals("我确认注销账号", body?.str("confirmation"))
            if (path == "/api/me/deletion") {
                deletes++
                finish.await()
                throw ApiFailure(400, json("error" to "invalid_verification_code"))
            }
            check(model.preview)
            model.accountRequest(path, method, body)
        }
        compose.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, 1.4f)) {
                LinearTheme(false) { AccountCenter(model, wide, request) {} }
            }
        }
        tag("account-delete").assertDoesNotExist()
        tag("account-signout").performClick()
        text("Cancel").performClick()
        compose.runOnIdle { unavailable = false }
        text("Retry").performClick()
        tag("account-delete").performScrollTo().performClick()
        shot("large-warning")
        val input = tag("delete-phrase")
        val phrase = "I confirm account deletion"
        input.performScrollTo().performTextReplacement(phrase)
        compose.runOnIdle { model.changeLanguage(Language.zh) }
        input.assertDoesNotExist()
        compose.runOnIdle { model.changeLanguage(Language.en) }
        tag("account-delete").performClick()
        input.assertTextEquals("")
        text("Verified email or phone").performScrollTo().performTextReplacement("linfeng@example.com")
        input.performScrollTo().performTextReplacement(phrase)
        text("Send code").performClick()
        text("Six-digit code").performScrollTo().performTextReplacement("123456")
        val confirm = tag("delete-confirm")
        confirm.assertIsEnabled()
        shot("large-code")
        val click = confirm.fetchSemanticsNode().config[SemanticsActions.OnClick].action!!
        compose.runOnIdle { click(); click() }
        confirm.assertIsNotEnabled()
        compose.runOnIdle { assertEquals(1, deletes); finish.complete(Unit) }
        text("Incorrect code. Try again.").performScrollTo().assertIsDisplayed()
        confirm.assertIsEnabled()
        text("Cancel").performClick()
        assertEquals(1, deletes)
        tag("account-delete").performClick()
        input.performTextReplacement(phrase)
        compose.runOnIdle { check(model.preview); model.logout() }
        compose.waitUntil(10_000) { !model.signedIn }
        input.assertDoesNotExist()
    }

    @Test fun onboardingExitRemainsAvailable() {
        var exits = 0
        compose.setContent {
            LinearTheme(false) {
                HostAccessGuide(false, remember { HostSync(HostAccount("test", "owner", 1)) },
                    refreshing = true, refreshFailed = true, refresh = {}) { exits++ }
            }
        }
        text("自己的电脑").performClick()
        androidx.test.espresso.Espresso.pressBack()
        text("自建 Server").performClick()
        compose.runOnIdle { assertEquals(0, exits) }
        text("暂不").assertIsDisplayed().performClick()
        compose.runOnIdle { assertEquals(1, exits) }
    }
}
