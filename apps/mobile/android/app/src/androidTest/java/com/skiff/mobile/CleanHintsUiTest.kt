package com.skiff.mobile

import android.os.ParcelFileDescriptor
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** Verify the user-visible entry point and capture actual emulator windows with offline fixtures. */
@RunWith(AndroidJUnit4::class)
class CleanHintsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    private val instrumentation get() = InstrumentationRegistry.getInstrumentation()
    private val viewport get() = (InstrumentationRegistry.getArguments().getString("viewport") ?: "phone")
        .replace(Regex("[^a-zA-Z0-9_-]"), "_")

    private fun capture(theme: String, scene: String) {
        compose.waitForIdle()
        runCatching { instrumentation.uiAutomation.waitForIdle(120, 2500) }
        fun shell(command: String) = ParcelFileDescriptor.AutoCloseInputStream(instrumentation.uiAutomation.executeShellCommand(command)).use {
            it.readBytes().toString(Charsets.UTF_8).trim()
        }
        val path = "/sdcard/Download/skiff-lock-url"
        shell("mkdir -p $path")
        val destination = "$path/$viewport-$theme-$scene.png"
        shell("screencap -p $destination")
        check((shell("stat -c %s $destination").toLongOrNull() ?: 0) > 1000)
    }

    @Test fun loginAndMainPagesInBothThemes() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun ready() = compose.waitUntil(10_000) { !model.loading && !model.busy }
        ready()
        for ((theme, appearance) in listOf("dark" to Appearance.dark, "light" to Appearance.light)) {
            if (model.signedIn) {
                compose.runOnIdle { model.logout() }
                ready()
            }
            compose.runOnIdle {
                model.changeLanguage(Language.zh)
                model.changeAppearance(appearance)
            }
            compose.onNodeWithText("派派协作").assertIsDisplayed()
            compose.onNodeWithText("语言").assertIsDisplayed()
            compose.onNodeWithText("服务器", substring = true).assertDoesNotExist()
            compose.onNodeWithText("邮箱").assertIsDisplayed()
            compose.onNodeWithText("验证码").assertIsDisplayed().assertIsNotEnabled()
            compose.onNodeWithText("发送验证码").assertIsDisplayed().assertIsNotEnabled()
            compose.onNodeWithText("登录").assertIsDisplayed().assertIsNotEnabled()
            for (noise in listOf("Skiff · 轻舟", "欢迎使用轻舟", "登录你的个人工作台", "仅限服务端",
                "预览", "语言:", "语言：", "主题", model.gateway.transport)) {
                compose.onNodeWithText(noise, substring = true).assertDoesNotExist()
            }
            capture(theme, "login")
            compose.onNodeWithText("邮箱").performTextInput("preview@example.test")
            compose.onNodeWithText("发送验证码").assertIsEnabled()
            compose.onNodeWithText("登录").assertIsNotEnabled()
            capture(theme, "login-keyboard")
            compose.onNode(hasText("邮箱") and hasSetTextAction()).performTextClearance()
            compose.runOnIdle {
                androidx.core.view.WindowCompat.getInsetsController(compose.activity.window, compose.activity.window.decorView)
                    .hide(androidx.core.view.WindowInsetsCompat.Type.ime())
            }
            compose.onNodeWithText("语言").performClick()
            compose.onNodeWithText("跟随系统").assertIsDisplayed()
            compose.onNodeWithText("简体中文").assertIsDisplayed()
            capture(theme, "language")
            compose.onNodeWithText("English").performClick()
            compose.onNodeWithText("PaiCo").assertIsDisplayed()
            compose.onNodeWithText("Sign in").assertIsDisplayed()
            capture(theme, "login-en")
            compose.onNodeWithText("Explore preview").assertDoesNotExist()
            compose.onNodeWithText("Appearance", substring = true).assertDoesNotExist()
            compose.onNodeWithText("Server", substring = true).assertDoesNotExist()
            compose.onNodeWithText("Language").performClick()
            compose.onNodeWithText("简体中文").performClick()

            // This test-only hook is the same one used by the existing Instrumentation suite.
            // The login surface does not expose a preview entry.
            compose.enterPreviewIfSignedOut(model)
            compose.waitUntil(10_000) { model.signedIn && model.preview && !model.busy }
            capture(theme, "members")
            compose.runOnIdle { model.page = Page.Projects }
            compose.onNodeWithText("P-002").assertIsDisplayed()
            capture(theme, "projects")
            compose.runOnIdle { model.page = Page.Skills }
            compose.onNodeWithText("交付检查").assertIsDisplayed()
            capture(theme, "skills")
            compose.onNodeWithText("交付检查").performClick()
            compose.waitUntil(10_000) {
                compose.onAllNodesWithTag("skill-markdown").fetchSemanticsNodes().isNotEmpty()
            }
            compose.onNodeWithTag("skill-markdown").performScrollTo().assertIsDisplayed()
            compose.onNodeWithText("使用派派").performScrollTo().assertIsDisplayed()
            capture(theme, "skill-detail")
            compose.runOnIdle { model.page = Page.Nodes }
            compose.onNodeWithText("派派引擎").assertDoesNotExist()
            capture(theme, "nodes")
            compose.onNodeWithText("Mac Studio").performClick()
            compose.onNodeWithText("设备信息").assertIsDisplayed()
            capture(theme, "node-detail")
            compose.runOnIdle { model.page = Page.Me }
            compose.onNodeWithText("语言: 简体中文").assertIsDisplayed()
            val appearanceLabel = if (appearance == Appearance.dark) "深色" else "浅色"
            compose.onNodeWithText("主题: $appearanceLabel").assertIsDisplayed()
            compose.onNodeWithText("服务器", substring = true).assertDoesNotExist()
            compose.onNodeWithText("OIDC Client ID").assertDoesNotExist()
            compose.onNodeWithText(model.gateway.transport).assertDoesNotExist()
            capture(theme, "settings")
            compose.onNodeWithText("语言: 简体中文").performClick()
            compose.onNodeWithText("English").performClick()
            compose.onNodeWithText("Language: English").assertIsDisplayed()
            compose.onNodeWithText("Server", substring = true).assertDoesNotExist()
            compose.onNodeWithText("Language: English").performClick()
            compose.onNodeWithText("简体中文").performClick()
            compose.onNodeWithText("主题: $appearanceLabel").performClick()
            compose.onNodeWithText("跟随系统").performClick()
            compose.onNodeWithText("主题: 跟随系统").assertIsDisplayed()
            compose.runOnIdle { check(model.signedIn && model.preview) }
        }
        compose.runOnIdle { model.logout() }
        ready()
        compose.runOnIdle {
            model.changeLanguage(Language.system)
            model.changeAppearance(Appearance.system)
        }
    }
}
