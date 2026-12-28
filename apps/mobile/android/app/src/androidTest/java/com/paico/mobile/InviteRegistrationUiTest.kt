package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.view.WindowCompat
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import androidx.test.espresso.Espresso
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonParser
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class InviteRegistrationUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()
    private val gateway = Gateway("https://127.0.0.1:1")
    private val clipboard = TestClipboard()

    private fun show(transport: Transport, content: @Composable (AppModel) -> Unit): AppModel {
        val app = compose.activity.application
        val model = compose.runOnUiThread {
            ViewModelProvider(compose.activity, viewModelFactory { initializer { AppModel(app, gateway, transport) } })[AppModel::class.java]
                .apply { changeAppearance(Appearance.light); changeLanguage(Language.zh); clipboard = this@InviteRegistrationUiTest.clipboard }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.setContent {
            val dark = model.display.dark(false)
            SideEffect {
                val window = compose.activity.window
                WindowCompat.getInsetsController(window, window.decorView).apply {
                    isAppearanceLightStatusBars = !dark
                    isAppearanceLightNavigationBars = !dark
                }
            }
            LinearTheme(dark) { content(model) }
        }
        return model
    }

    private fun capture(model: AppModel, scene: String) {
        Espresso.closeSoftKeyboard()
        for (appearance in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(appearance) }
            compose.waitForIdle()
            captureUxScreenshot("invite-$scene-$appearance")
        }
    }

    @Test fun login() {
        var state = ""
        var sends = 0
        var attempts = 0
        var grants = 0
        val pending = HttpReply(json("status" to "invite_required",
            "pending_invite_ticket" to "fixture-ticket", "expires_in" to 600), 202)
        val model = show(Transport { path, _, body, _ ->
            when (path.substringBefore('?')) {
                "/oauth2/login-options" -> HttpReply(json("registration_mode" to "invite_only",
                    "login_options" to listOf("self", "google", "apple").map { json("type" to it, "provider_id" to it) }))
                "/oauth2/providers/google/id-token/transactions" ->
                    HttpReply(json("transaction_id" to "fixture-transaction", "nonce" to "fixture-nonce"), 201)
                "/oauth2/providers/google/id-token", "/login" -> pending
                "/oauth2/authorize" -> {
                    state = path.substringAfter("state=").substringBefore('&')
                    HttpReply(json("login_challenge" to "fixture"))
                }
                "/login/codes" -> { sends++; HttpReply(json("status" to "accepted")) }
                "/login/activate" -> {
                    attempts++
                    if (attempts == 1) throw ApiFailure(429, retryAfter = 30, path = path)
                    if (JsonParser.parseString(body).asJsonObject.str("invite_code") != "DEMA7TEST2")
                        throw ApiFailure(400, json("error" to "invalid_invite_code"), path = path)
                    HttpReply(json("redirect_uri" to gateway.redirect, "response_parameters" to mapOf("code" to "fixture", "state" to state)))
                }
                "/oauth2/token" -> { grants++; HttpReply(json("access_token" to "fixture-access", "expires_in" to 900)) }
                "/api/me" -> HttpReply(json("subject" to "fixture", "user_id" to "fixture"))
                else -> throw ApiFailure(404)
            }
        }) { AuthStateContent(it) }
        val link = "skiff://login?invite=dema%207wra2g"
        compose.runOnIdle { model.receiveLoginLink(link) }
        val field = compose.onNodeWithTag("invite-input")
        val submit = compose.onNodeWithText("完成注册")
        field.assertDoesNotExist()
        compose.onNodeWithText("使用 Google 登录").assertExists()
        compose.onNodeWithText("使用 Apple 登录").assertExists()
        capture(model, "login")
        compose.runOnIdle { model.loginWithProvider("google") { nonce ->
            assertEquals("fixture-nonce", nonce)
            "fixture-id-token"
        } }
        compose.waitUntil(10_000) { !model.busy && model.inviteExpiresAt != null }
        field.assertTextContains("DEMA7WRA2G")
        submit.performScrollTo().performClick()
        compose.waitUntil(10_000) { !model.busy && model.inviteRetryAt > 0 }
        compose.onNodeWithText("尝试次数过多", substring = true).assertIsDisplayed()
        submit.assertIsNotEnabled()
        compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        field.assertDoesNotExist()
        assertTrue(model.invitePrefill.isEmpty())
        assertEquals(0L, model.inviteRetryAt)
        assertEquals(0, grants)
        compose.runOnIdle { model.receiveLoginLink(link) }
        compose.onNodeWithText("邮箱").performTextInput("qa@example.test")
        compose.onNodeWithText("发送验证码").performScrollTo().performClick()
        compose.waitUntil(10_000) { !model.busy && model.challengeIdentifier.isNotBlank() }
        compose.onNodeWithText("验证码").performTextInput("123456")
        compose.onNodeWithText("登录").performScrollTo().performClick()
        compose.waitUntil(10_000) { !model.busy && model.inviteExpiresAt != null }
        compose.onNodeWithText("输入邀请码完成注册").assertIsDisplayed()
        field.assertTextContains("DEMA7WRA2G")
        assertNull(model.activeRepository)
        assertEquals(1, attempts)
        submit.performScrollTo().performClick()
        compose.waitUntil(10_000) { !model.busy && model.error is ApiFailure }
        field.assertTextContains("DEMA7WRA2G")
        compose.onNodeWithText("邀请码无效", substring = true).assertIsDisplayed()
        capture(model, "error")
        assertEquals(0, grants)
        field.performTextReplacement("dema 7test2")
        compose.runOnIdle { model.setActive(false) } // No real notification stream in this isolated fixture.
        submit.performScrollTo().performClick()
        compose.waitUntil(10_000) { model.signedIn && !model.busy }
        assertNotNull(model.hosts)
        assertEquals(1, sends)
        assertEquals(3, attempts)
        assertEquals(1, grants)
        field.assertDoesNotExist()
    }

    @Test fun account() {
        var claims = 0
        var status = "disabled"
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val request: AccountRequest = { path, method, body ->
            when (path.substringBefore('?')) {
                "/api/me" -> json("id" to "fixture", "name" to "林然", "email" to "ran@example.test", "email_verified" to true)
                "/api/me/personal-access-tokens" -> json("personal_access_tokens" to emptyList<String>())
                "/api/me/invite-code" -> {
                    assertNull(body)
                    if (method == "POST") claims++
                    val issued = claims > 0
                    val uses = if (!issued) emptyList() else listOf(json("invited_user_id" to "user-2345", "used_at" to "2026-05-01T00:00:00Z"))
                    val quota = when (status) { "disabled" -> 0; "exhausted" -> 1; else -> 5 }
                    val active = status == "active"
                    json("enabled" to (quota > 0), "registration_mode" to "invite_only", "user_invite_quota" to quota,
                        "used_count" to uses.size, "remaining_uses" to if (active) quota - uses.size else 0,
                        "invite_code" to if (issued) json("status" to status,
                            "active" to active, "code" to if (active) "DEMA7TEST2" else null) else null,
                        "uses" to uses, "total" to uses.size, "offset" to 0)
                }
                else -> error("Unexpected path")
            }
        }
        val model = show(Transport { _, _, _, _ -> error("Unexpected network request") }) {
            Box(Modifier.fillMaxSize().safeDrawingPadding()) { AccountCenter(it, wide, request) {} }
        }
        fun click(text: String) = compose.onNodeWithText(text).performScrollTo().performClick()
        fun resume(next: String) {
            compose.runOnIdle { status = next; model.setActive(false) }
            compose.runOnIdle { model.setActive(true) }
        }
        compose.onNodeWithText("我的邀请码").assertDoesNotExist()
        resume("active")
        compose.onNodeWithText("我的邀请码").assertExists()
        assertEquals(0, claims)
        click("领取邀请码")
        compose.onNodeWithText("DEMA7TEST2").assertExists()
        compose.onNodeWithText("user-2345").performScrollTo().assertIsDisplayed()
        capture(model, "account")
        click("复制邀请码")
        assertEquals("DEMA7TEST2", clipboard.text)
        click("复制邀请链接")
        assertEquals(gateway.canonical + "/?invite=DEMA7TEST2", clipboard.text)
        for ((next, label) in listOf("exhausted" to "名额已用完", "disabled" to "已停用", "revoked" to "已作废")) {
            resume(next)
            compose.onNodeWithText(label).assertExists()
            if (next == "disabled") compose.onNodeWithText("已邀请 1 人").assertExists()
            compose.onNodeWithText("复制邀请码").assertDoesNotExist()
            compose.onNodeWithText("复制邀请链接").assertDoesNotExist()
            compose.onNodeWithText("user-2345").assertExists()
        }
        assertEquals(1, claims)
    }
}
