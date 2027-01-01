package com.paico.mobile

import android.app.Application
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.safeDrawing
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.lifecycle.ViewModel
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonParser
import kotlinx.coroutines.CompletableDeferred
import java.net.URLDecoder
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class PhoneAuthUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createComposeRule()
    private val models = ViewModelStore()
    private val gateway = Gateway("http://127.0.0.1:9")
    private val regionButton get() = compose.onNodeWithTag("phone-region-code")
    private val phoneField get() = compose.onNodeWithTag("phone-number")

    private fun model(transport: Transport): AppModel {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        lateinit var model: AppModel
        val app = ApplicationProvider.getApplicationContext<Application>()
        compose.runOnUiThread {
            val factory = object : ViewModelProvider.Factory {
                @Suppress("UNCHECKED_CAST")
                override fun <T : ViewModel> create(modelClass: Class<T>): T = AppModel(app, gateway, transport) as T
            }
            model = ViewModelProvider(models, factory)[AppModel::class.java]
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        return model
    }

    private fun shot(scene: String) {
        compose.waitForIdle()
        captureUxScreenshot("phone-auth-$scene")
    }

    @Test fun narrowCodeAndCountdown() = checkPhoneAndCountdown(1.35f)

    @Test fun doubleSizePhoneAndCountdown() = checkPhoneAndCountdown(2f)

    @Test fun narrowPhoneNewline() = checkPhoneAndCountdown(1.35f) { performTextInput("\n") }

    @Test fun doubleSizePhoneNewline() = checkPhoneAndCountdown(2f) { performTextInput("\n") }

    @OptIn(ExperimentalTestApi::class)
    @Test fun doubleSizePhoneEnter() = checkPhoneAndCountdown(2f) { performKeyInput { pressKey(Key.Enter) } }

    @Test fun phoneCrLfPaste() = checkPhoneAndCountdown(2f, switchRegion = true) { performTextInput("1\r\n2") }

    private fun checkPhoneAndCountdown(
        fontScale: Float,
        switchRegion: Boolean = false,
        beforeDone: SemanticsNodeInteraction.() -> Unit = {}
    ) {
        val model = model(Transport { path, _, _, _ ->
            when (path.substringBefore('?')) {
                "/oauth2/login-options" -> HttpReply(json("login_options" to listOf(json("provider_id" to "self", "type" to "self"))))
                "/oauth2/authorize" -> HttpReply(json("login_challenge" to "fixture"))
                "/login/codes" -> HttpReply(json("status" to "accepted"))
                else -> error("Unexpected request")
            }
        })
        try {
            lateinit var root: android.view.View
            val ime = android.view.WindowInsets.Type.ime()
            compose.setContent {
                root = LocalView.current.rootView
                CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, fontScale)) {
                    Box(Modifier.width(320.dp)) { LinearTheme(false) { LoginScreen(model) } }
                }
            }
            compose.onNodeWithText("Sign in with phone").performScrollTo().performClick()
            phoneField.performScrollTo().assertHeightIsAtLeast(48.dp).performTouchInput { click() }
            phoneField.assertIsFocused().performTextInput("1380138000")
            phoneField.performTextInputSelection(TextRange(4))
            phoneField.performTextInput("0")
            phoneField.assert(SemanticsMatcher.expectValue(SemanticsProperties.TextSelectionRange, TextRange(5)))
            phoneField.performTextInputSelection(TextRange(11))
            phoneField.assertIsFocused().assert(hasImeAction(ImeAction.Done))
            val keyboardShown = root.rootWindowInsets.isVisible(ime)
            phoneField.beforeDone()
            phoneField.assertTextContains("13800138000")
                .assert(SemanticsMatcher.expectValue(SemanticsProperties.TextSelectionRange, TextRange(11)))
                .performImeAction()
            compose.waitUntil(5_000) { !root.rootWindowInsets.isVisible(ime) && root.rootWindowInsets.getInsets(ime).bottom == 0 }
            assertTrue(regionButton.fetchSemanticsNode().touchBoundsInRoot.right <= phoneField.fetchSemanticsNode().touchBoundsInRoot.left)
            compose.onNodeWithText("Send code").performScrollTo().performTouchInput { click() }
            compose.waitUntil(10_000) { !model.busy && model.challengeIdentifier.isNotBlank() }
            val deadline = model.resendAt
            val code = compose.onNodeWithText("Code").performScrollTo().assertIsEnabled()
            // Touch the input below its label. Direct text injection misses the phone blur regression.
            code.performTouchInput { click(bottomCenter.copy(y = height - 15.dp.toPx())) }
            compose.runOnIdle { assertEquals("13800138000", model.challengeIdentifier) }
            code.assertIsEnabled().assertIsFocused()
            if (keyboardShown) compose.waitUntil(5_000) { root.rootWindowInsets.isVisible(ime) }
            code.performTextInput("123456")
            val resend = compose.onNodeWithText("Resend", substring = true).assertIsNotEnabled()
            assertTrue(code.fetchSemanticsNode().touchBoundsInRoot.right <= resend.fetchSemanticsNode().touchBoundsInRoot.left)
            val layouts = mutableListOf<TextLayoutResult>()
            compose.onNodeWithText("Resend", substring = true, useUnmergedTree = true)
                .performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
            assertFalse(layouts.single().hasVisualOverflow)
            assertEquals(14.sp, layouts.single().layoutInput.style.fontSize)
            assertEquals(20.sp, layouts.single().layoutInput.style.lineHeight)
            compose.onNodeWithText("Sign in").assertIsEnabled()
            phoneField.performScrollTo().assertIsNotFocused()
            regionButton.assertTextContains("+86")
            val numberLayouts = mutableListOf<TextLayoutResult>()
            phoneField.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(numberLayouts) }
            val layout = numberLayouts.single()
            assertEquals("13800138000", layout.layoutInput.text.text)
            assertEquals(16.sp, layout.layoutInput.style.fontSize)
            assertEquals(fontScale, layout.layoutInput.density.fontScale, 0.001f)
            assertFalse(layout.hasVisualOverflow)
            val field = phoneField.fetchSemanticsNode()
            if (SemanticsProperties.HorizontalScrollAxisRange in field.config) {
                assertEquals(0f, field.config[SemanticsProperties.HorizontalScrollAxisRange].value(), 0.01f)
            }
            val innerWidth = field.size.width - 2 * with(compose.density) { 12.dp.roundToPx() }
            for (index in layout.layoutInput.text.indices) {
                val digit = layout.getBoundingBox(index)
                assertTrue("Digit $index outside the field", digit.left >= 0 && digit.right <= innerWidth + 1 &&
                    digit.top >= 0 && digit.bottom <= field.size.height)
            }
            if (switchRegion) {
                regionButton.performScrollTo().performClick()
                compose.onNodeWithTag("phone-region-search").performTextInput("+44")
                compose.onNodeWithTag("phone-region-GB").performClick()
                regionButton.assertTextContains("+44")
            } else {
                phoneField.performTextReplacement("13800138001")
                phoneField.assertTextContains("13800138001")
            }
            compose.runOnIdle {
                assertTrue(model.challengeIdentifier.isEmpty())
                assertEquals(deadline, model.resendAt)
            }
            code.assertIsNotEnabled()
            resend.assertIsNotEnabled()
            compose.onNodeWithText("Sign in").assertIsNotEnabled()
        } finally {
            compose.runOnIdle { models.clear() }
        }
    }

    @Test fun phoneSignInUsesSelectedCountryAndHandlesWrongCodeBeforeSuccess() {
        val workspace = PreviewEndpoint(true)
        var state = ""
        var sends = 0
        var submissions = 0
        val finishSignIn = CompletableDeferred<Unit>()
        val model = model(Transport { path, method, rawBody, _ ->
            val body = rawBody?.takeIf { it.startsWith("{") }?.let { JsonParser.parseString(it).asJsonObject }
            when {
                path.startsWith("/oauth2/authorize?") -> {
                    state = URLDecoder.decode(path.substringAfter("state=").substringBefore('&'), Charsets.UTF_8.name())
                    HttpReply(json("login_challenge" to "phone-fixture"))
                }
                path == "/login/codes" -> {
                    assertEquals("+447700900123", body?.str("identifier"))
                    assertEquals("phone-fixture", body?.str("login_challenge"))
                    sends++
                    HttpReply(json("status" to "accepted"))
                }
                path == "/login" -> {
                    assertEquals("+447700900123", body?.str("identifier"))
                    assertEquals("phone-fixture", body?.str("login_challenge"))
                    submissions++
                    if (body?.str("verification_code") != "234567")
                        throw ApiFailure(400, json("error" to "invalid verification code"), path = path)
                    finishSignIn.await()
                    HttpReply(json("redirect_uri" to gateway.redirect,
                        "response_parameters" to mapOf("code" to "fixture-code", "state" to state)))
                }
                path == "/oauth2/token" -> HttpReply(json("access_token" to "fixture-token", "expires_in" to 900))
                else -> HttpReply(workspace.request(path, method, body))
            }
        })
        try {
            compose.setContent { LinearTheme(model.display.dark(false)) { AuthStateContent(model) } }
            compose.onNodeWithText("Sign in with phone").performClick()
            regionButton.assertTextContains("+86")
            phoneField.performTextInput("12")
            compose.onNodeWithText("Send code").performClick()
            compose.onNodeWithText("Enter a valid phone number.").assertIsDisplayed()
            assertEquals(0, sends)
            regionButton.performClick()
            compose.onNodeWithTag("phone-region-search").performTextInput("+44")
            compose.onNodeWithTag("phone-region-GB").assertIsDisplayed()
            shot("login-region-en-dark")
            compose.onNodeWithTag("phone-region-GB").performClick()
            phoneField.performTextReplacement("07700 900123")
            compose.onNodeWithText("Send code").performClick()
            compose.waitUntil(10_000) { !model.busy && model.challengeIdentifier.isNotBlank() }
            compose.onNodeWithText("Resend", substring = true).assertIsNotEnabled()
            compose.onNodeWithText("Code").performTextInput("123456")
            compose.onNodeWithText("Sign in").performClick()
            compose.waitUntil(10_000) { !model.busy && model.error != null }
            compose.onNodeWithText("Verification code is invalid or expired. Check it or request a new code.").assertIsDisplayed()
            shot("login-wrong-code-en-dark")
            compose.runOnIdle { model.changeAppearance(Appearance.light); model.changeLanguage(Language.zh) }
            compose.onNodeWithText("验证码错误或已过期，请核对后重试或重新获取。").assertIsDisplayed()
            shot("login-wrong-code-zh-light")
            regionButton.performClick()
            compose.onNodeWithTag("phone-region-search").performTextInput("中国")
            compose.onNodeWithTag("phone-region-CN").assertIsDisplayed()
            shot("login-region-zh-light")
            compose.onNodeWithText("取消").performClick()
            compose.onNodeWithText("验证码").performTextReplacement("234567")
            compose.onNodeWithText("登录").performClick().assertIsNotEnabled()
            finishSignIn.complete(Unit)
            compose.waitUntil(15_000) { !model.busy || model.signedIn }
            compose.onNodeWithTag(AuthUiState.SignedIn.tag).assertIsDisplayed()
            assertEquals(1, sends)
            assertEquals(2, submissions)
        } finally {
            compose.runOnIdle { models.clear() }
        }
    }

    @Test fun linksAndChangesPhoneAfterExistingContactVerification() {
        val model = model(Transport { path, _, _, _ -> error("Unexpected transport call: $path") })
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val profile = json("id" to "fixture", "name" to "Phone fixture", "email" to "long-address-for-account-center-preview@example.test",
            "email_verified" to true, "phone" to "", "phone_verified" to false)
        val finishLink = CompletableDeferred<Unit>()
        var stage = ""
        var target = ""
        var sent = 0
        var confirmations = 0
        val root = "/api/me/contact-changes"
        val request: AccountRequest = { path, _, body ->
            when (path) {
                "/api/me" -> profile.deepCopy()
                "/api/me/personal-access-tokens" -> json("personal_access_tokens" to emptyList<String>())
                root -> {
                    assertEquals("email", body?.str("verification_contact"))
                    assertEquals("phone", body?.str("contact_type"))
                    assertEquals("bind", body?.str("action"))
                    stage = "existing"
                    json("id" to "phone-change", "identifier" to "f***@example.test", "retry_after" to 30)
                }
                "$root/phone-change/verify-existing" -> {
                    assertEquals("existing", stage)
                    assertEquals("123456", body?.str("verification_code"))
                    stage = "verified"
                    json("stage" to stage)
                }
                "$root/phone-change/target-code" -> {
                    assertEquals("verified", stage)
                    target = body!!.str("identifier")
                    assertEquals(if (sent == 0) "+447700900123" else "13800138000", target)
                    sent++
                    stage = "target"
                    json("stage" to stage, "identifier" to if (sent == 1) "+44***0123" else "138***8000", "retry_after" to 30)
                }
                "$root/phone-change/confirm" -> {
                    confirmations++
                    assertEquals("target", stage)
                    if (body?.str("verification_code") != "234567")
                        throw ApiFailure(400, json("error" to "invalid_verification_code"))
                    finishLink.await()
                    stage = "done"
                    profile.addProperty("phone", target)
                    profile.addProperty("phone_verified", true)
                    profile.deepCopy()
                }
                else -> error("Unexpected contact request: $path")
            }
        }
        fun click(label: String) = compose.onNodeWithText(label).performClick()
        try {
            compose.setContent {
                LinearTheme(model.display.dark(false)) {
                    Box(Modifier.fillMaxSize().background(linear.canvas).windowInsetsPadding(WindowInsets.safeDrawing)) {
                        AccountCenter(model, wide, request) {}
                    }
                }
            }
            compose.onNodeWithTag("account-edit-email").assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "Verified"))
            compose.onNodeWithTag("account-edit-phone").assertTextContains("Not linked")
            shot("unlinked-en-dark")
            compose.onNodeWithTag("account-edit-phone").performClick()
            compose.onNodeWithText("Link phone number").assertIsDisplayed()
            phoneField.assertDoesNotExist()
            click("Send code")
            compose.onNodeWithText("Six-digit code").performTextInput("123456")
            click("Confirm")
            compose.onNodeWithText("Six-digit code").assertIsNotEnabled()
            regionButton.assertTextContains("+86").performClick()
            compose.onNodeWithTag("phone-region-search").performTextInput("United Kingdom")
            compose.onNodeWithTag("phone-region-GB").performClick()
            phoneField.performTextInput("123")
            compose.onNodeWithTag("send-phone-target-code").performClick()
            compose.onNodeWithText("Enter a valid phone number.").assertIsDisplayed()
            assertEquals(0, sent)
            phoneField.performTextReplacement("07700 900123")
            compose.onNodeWithTag("send-phone-target-code").performClick()
            compose.onNodeWithTag("send-phone-target-code").assertIsNotEnabled()
            compose.onNodeWithText("Code sent to +44***0123").assertIsDisplayed()
            compose.onNodeWithText("Six-digit code").performTextInput("123456")
            click("Confirm")
            compose.onNodeWithText("Incorrect code. Try again.").assertIsDisplayed()
            shot("bind-wrong-code-en-dark")
            compose.onNodeWithText("Six-digit code").performTextReplacement("234567")
            compose.onNodeWithText("Confirm").performClick().assertIsNotEnabled()
            finishLink.complete(Unit)
            compose.onNodeWithText("+447700900123").assertIsDisplayed()
            assertEquals(2, confirmations)

            compose.runOnIdle { model.changeLanguage(Language.zh); model.changeAppearance(Appearance.light) }
            compose.onNodeWithTag("account-edit-phone").assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "已验证"))
            shot("linked-zh-light")
            compose.onNodeWithTag("account-edit-phone").performClick()
            compose.onNodeWithTag("account-change-phone").performClick()
            compose.onNodeWithText("更换手机号").assertIsDisplayed()
            click("发送验证码")
            compose.onNodeWithText("六位验证码").performTextInput("123456")
            click("确认")
            regionButton.assertTextContains("+44")
            phoneField.performTextInput("+86 138 0013 8000")
            regionButton.assertTextContains("+86")
            compose.onNodeWithTag("send-phone-target-code").performClick()
            compose.onNodeWithText("验证码已发送至 138***8000").assertIsDisplayed()
            shot("change-code-zh-light")
            compose.onNodeWithText("六位验证码").performTextInput("234567")
            click("确认")
            compose.onNodeWithText("13800138000").assertIsDisplayed()
            shot("change-success-zh-light")
            assertEquals(2, sent)
            assertEquals(3, confirmations)
        } finally {
            compose.runOnIdle { models.clear() }
        }
    }
}
