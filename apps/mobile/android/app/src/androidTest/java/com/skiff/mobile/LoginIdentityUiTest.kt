package com.skiff.mobile

import android.app.Application
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import androidx.lifecycle.ViewModel
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class LoginIdentityUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createComposeRule()

    @Test fun acceptedCodeAndServerCooldownAreVisibleInBothThemes() {
        val app = ApplicationProvider.getApplicationContext<Application>()
        val models = ViewModelStore()
        var limited = true
        val transport = Transport { path, _, _, _ ->
            when {
                path.startsWith("/oauth2/authorize?") -> HttpReply(json("login_challenge" to "fixture"))
                path == "/login/codes" -> {
                    if (limited) throw ApiFailure(429, json("error" to "too many requests"), 30, path)
                    HttpReply(json("status" to "accepted"))
                }
                else -> error("Unexpected login request: $path")
            }
        }
        lateinit var model: AppModel
        try {
            compose.runOnUiThread {
                val factory = object : ViewModelProvider.Factory {
                    @Suppress("UNCHECKED_CAST")
                    override fun <T : ViewModel> create(modelClass: Class<T>): T =
                        AppModel(app, Gateway("https://fixture.example"), transport) as T
                }
                model = ViewModelProvider(models, factory)[AppModel::class.java]
                model.changeLanguage(Language.en)
                model.changeAppearance(Appearance.dark)
            }
            compose.waitUntil(10_000) { !model.loading && !model.busy }
            compose.setContent {
                LinearTheme(model.display.dark(false)) { AuthStateContent(model) }
            }
            compose.onNodeWithText("Email").performTextInput("fixture@example.test")
            val before = System.currentTimeMillis()
            compose.onNodeWithText("Send code").performClick()
            compose.waitUntil(10_000) { !model.busy && model.error is ApiFailure }
            assertTrue(model.resendAt >= before + 30_000)
            compose.onNodeWithText("Too many requests. Try again in 30s.").assertIsDisplayed()
            compose.onNodeWithText("Resend", substring = true).assertIsNotEnabled()
            compose.waitForIdle()
            captureUxScreenshot("login-limited-dark")

            // Drive the next successful send with a fixture; no real email/account traffic.
            compose.runOnIdle { limited = false; model.sendCode("fixture@example.test") }
            compose.waitUntil(10_000) { !model.busy && model.challengeIdentifier.isNotBlank() }
            val hint = "If this email has an active account, a verification code has been sent."
            compose.onNodeWithText(hint).assertIsDisplayed()
            assertNull(model.error)
            compose.waitForIdle()
            captureUxScreenshot("login-accepted-dark")
            compose.runOnIdle { model.changeAppearance(Appearance.light); model.changeLanguage(Language.zh) }
            compose.onNodeWithText("若该邮箱已开通账号，验证码将发送至邮箱，请查收。").assertIsDisplayed()
            compose.waitForIdle()
            captureUxScreenshot("login-accepted-light")
        } finally {
            compose.runOnIdle { models.clear() }
        }
    }
}
