package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class CloudPreferencesUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private val model get() = ViewModelProvider(compose.activity)[AppModel::class.java]
    private fun waitForTag(tag: String) = compose.waitUntil(8_000) {
        compose.onAllNodesWithTag(tag).fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
    }
    private fun enter(mode: CloudPreviewMode, language: Language, appearance: Appearance, expire: Boolean = false, count: Int = 8) {
        val state = model
        compose.waitUntil(10_000) { !state.loading && !state.busy }
        compose.runOnIdle {
            state.changeLanguage(language)
            state.changeAppearance(appearance)
            state.enterPreview(PreviewEndpoint(language == Language.en, cloudMode = mode, expireNextLogin = expire, previewAgentCount = count))
        }
        compose.waitUntil(10_000) { state.signedIn && state.preview && !state.busy }
    }
    private fun openCloud() {
        val state = model
        compose.runOnIdle { state.page = Page.Nodes }
        waitForTag("node-row-cloud")
        compose.onNodeWithTag("node-row-cloud").performScrollTo().performClick()
    }

    private fun assertActions(step: Int, row: String, zh: Boolean) {
        compose.onNodeWithTag("cloud-step").assertDoesNotExist()
        compose.onNodeWithTag(if (step == 1) "cloud-back" else "cloud-sign-out").assertDoesNotExist()
        val secondary = compose.onNodeWithTag(if (step == 1) "cloud-sign-out" else "cloud-back")
        val primary = compose.onNodeWithTag("cloud-next")
        fun t(chinese: String, english: String) = if (zh) chinese else english
        secondary.assertIsEnabled().assertTextEquals(if (step == 1) t("退出登录", "Sign out") else t("上一步", "Back"))
        primary.assertTextEquals(if (step == 3) t("开始使用", "Get Started") else t("下一步", "Next"))
        val left = secondary.assertHeightIsAtLeast(48.dp).getUnclippedBoundsInRoot()
        val right = primary.assertHeightIsAtLeast(48.dp).getUnclippedBoundsInRoot()
        val card = compose.onNodeWithTag(row).getUnclippedBoundsInRoot()
        assertEquals(left.top, right.top)
        assertEquals(left.bottom, right.bottom)
        assertTrue(left.top > card.bottom)
        val page = compose.onNodeWithTag("cloud-onboarding").getUnclippedBoundsInRoot()
        val wide = page.right - page.left >= 600.dp
        if (step > 1 && wide) {
            val viewport = compose.onNodeWithTag("cloud-agent-scroll").getUnclippedBoundsInRoot()
            val form = compose.onNodeWithTag("cloud-model-card").getUnclippedBoundsInRoot()
            assertTrue(form.top >= viewport.top && form.bottom <= viewport.bottom)
        }
        val inset = if (step != 1) -20f else if (wide) 70f else 0f
        assertEquals(card.left.value + inset, left.left.value, 1f)
        val edge = if (step == 1) compose.onNodeWithTag("cloud-engine-claude").getUnclippedBoundsInRoot() else card
        assertEquals(edge.right.value - inset, right.right.value, 1f)
        if (wide) assertEquals(if (step == 1) 420f else 440f, (right.right - left.left).value, 1f)
        if (step == 1) {
            secondary.assertIsDisplayed()
            primary.assertIsDisplayed()
            assertTrue(right.bottom <= page.bottom)
            if (wide) {
                assertEquals(275f, (card.right - card.left).value, 1f)
                assertEquals(54f, (card.bottom - card.top).value, 1f)
                assertEquals(10f, (edge.left - card.right).value, 1f)
                assertEquals(card.top, edge.top)
                assertEquals((card.right - card.left).value, (edge.right - edge.left).value, 1f)
                assertTrue(card.right <= edge.left)
                compose.onNodeWithTag("cloud-engine-kimi").assertIsDisplayed()
            } else {
                assertEquals(52f, (card.bottom - card.top).value, 1f)
                assertEquals(8f, (edge.top - card.bottom).value, 1f)
            }
        }
        assertEquals(12f, (right.left - left.right).value, 1f)
        assertEquals(1.38f * (left.right - left.left).value, (right.right - right.left).value, 2f)
    }

    @Test fun agentCountChangesTheTabletGridAtFour() {
        for (count in listOf(3, 4)) {
            enter(CloudPreviewMode.Onboarding, Language.zh, Appearance.light, count = count)
            waitForTag("cloud-engine-claude")
            val fourth = compose.onNodeWithTag("cloud-engine-agy")
            if (count == 4) fourth.assertExists() else fourth.assertDoesNotExist()
            val first = compose.onNodeWithTag("cloud-engine-codex").getUnclippedBoundsInRoot()
            val second = compose.onNodeWithTag("cloud-engine-claude").getUnclippedBoundsInRoot()
            val page = compose.onNodeWithTag("cloud-onboarding").getUnclippedBoundsInRoot()
            val wide = page.right - page.left >= 600.dp
            val grid = wide && count == 4
            assertEquals(grid, first.top == second.top)
            if (wide) assertEquals(if (grid) 275f else 440f, (first.right - first.left).value, 1f)
            if (!grid) assertEquals(first.left, compose.onNodeWithTag("cloud-sign-out").getUnclippedBoundsInRoot().left)
        }
    }

    @Test fun codexDialogDismissesAfterForegroundReturn() {
        val state = model
        for ((language, theme) in listOf(Language.en to Appearance.light, Language.zh to Appearance.dark)) {
            enter(CloudPreviewMode.Onboarding, language, theme)
            waitForTag("cloud-engine-codex")
            compose.onNodeWithTag("cloud-engine-codex").performClick()
            waitForTag("cloud-device-code")
            captureUxScreenshot("codex-pending-${theme.name}")
            compose.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
            compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
            compose.waitUntil(10_000) { state.workspace.cloudSetup?.loggedInCount == 1 }
            compose.onNodeWithTag("cloud-browser").assertDoesNotExist()
            compose.onNodeWithTag("cloud-next").assertIsEnabled()
            captureUxScreenshot("codex-signed-in-${theme.name}")
        }
    }

    @Test fun onboardingAndManagementThemeLanguageMatrix() {
        val state = model
        for ((language, theme) in listOf(Language.en to Appearance.light, Language.zh to Appearance.dark,
            Language.en to Appearance.dark, Language.zh to Appearance.light)) {
            val suffix = "${language.name}-${theme.name}"
            enter(CloudPreviewMode.Onboarding, language, theme)
            waitForTag("cloud-engine-claude")
            val next = compose.onNodeWithTag("cloud-next")
            val zh = language == Language.zh
            val title = compose.onNodeWithText(if (zh) "登录你要使用的智能体" else "Sign in to the agent you want to use")
            val subtitle = compose.onNodeWithText(if (zh) "与派派对话或者云端执行任务时使用" else "Used for chatting with Pai and running cloud tasks.")
            title.assertIsDisplayed()
            subtitle.assertIsDisplayed()
            assertActions(1, "cloud-engine-codex", zh)
            next.assertIsNotEnabled()
            for ((id, name) in externalAgents) {
                compose.onNodeWithTag("cloud-engine-$id").assertTextContains(name).assertTextContains(if (zh) "登录" else "Sign in")
            }
            captureUxScreenshot("cloud-step1-$suffix")
            if (suffix == "en-light") {
                val initial = next.getUnclippedBoundsInRoot()
                compose.onNodeWithTag("cloud-engine-kimi").performScrollTo().assertIsDisplayed()
                title.assertIsDisplayed()
                subtitle.assertIsDisplayed()
                assertEquals(initial, next.getUnclippedBoundsInRoot())
                captureUxScreenshot("cloud-scrolled-$suffix")
                compose.onNodeWithTag("cloud-engine-codex").performScrollTo()
            }
            if (suffix == "en-light") {
                compose.onNodeWithTag("cloud-engine-codex").performTouchInput { click(centerLeft + androidx.compose.ui.geometry.Offset(25.dp.toPx(), 0f)) }
                waitForTag("cloud-device-code")
                captureUxScreenshot("cloud-device-$suffix")
                compose.onNodeWithTag("cloud-cancel-login").performClick()
                next.assertIsNotEnabled()
            }
            compose.onNodeWithTag("cloud-engine-claude").performClick()
            waitForTag("cloud-callback")
            captureUxScreenshot("cloud-callback-$suffix")
            if (suffix == "zh-light") {
                compose.onNodeWithTag("cloud-cancel-login").performClick()
                compose.onNodeWithTag("cloud-engine-codex").performClick()
                waitForTag("cloud-device-code")
            } else {
                if (suffix == "en-light") {
                    compose.onNodeWithTag("cloud-callback").performTextInput("invalid")
                    compose.onNodeWithTag("cloud-submit-callback").performClick()
                    compose.onNodeWithText("Check the callback link or authorization code, then try again.").assertIsDisplayed()
                    captureUxScreenshot("cloud-auth-failure-$suffix")
                    compose.onNodeWithTag("cloud-callback").performTextReplacement("demo")
                } else compose.onNodeWithTag("cloud-callback").performTextInput("demo")
                compose.onNodeWithTag("cloud-submit-callback").performClick()
            }
            compose.waitUntil(12_000) { state.workspace.cloudSetup?.loggedInCount == 1 }
            subtitle.assertIsDisplayed()
            val signed = if (suffix == "zh-light") "cloud-engine-codex" else "cloud-engine-claude"
            compose.onNodeWithTag(signed).assertIsSelected().assertTextContains(if (zh) "已登录" else "Signed in")
            next.assertIsDisplayed().assertIsEnabled()
            captureUxScreenshot("cloud-signed-$suffix")
            val actionY = next.getUnclippedBoundsInRoot().top
            next.performClick()
            assertActions(2, "cloud-chat-model", zh)
            assertEquals(actionY, next.getUnclippedBoundsInRoot().top)
            compose.onNodeWithText("Swift").assertIsDisplayed()
            captureUxScreenshot("cloud-step2-$suffix")
            next.performClick()
            assertActions(3, "cloud-exec-model", zh)
            assertEquals(actionY, next.getUnclippedBoundsInRoot().top)
            compose.onNodeWithText("Pro").assertIsDisplayed()
            captureUxScreenshot("cloud-step3-$suffix")
            if (suffix == "en-light") {
                compose.onNodeWithTag("cloud-back").performClick()
                compose.onNodeWithTag("cloud-chat-model").assertExists()
                compose.onNodeWithTag("cloud-back").performClick()
                subtitle.assertIsDisplayed()
                compose.onNodeWithTag("cloud-sign-out").assertExists()
                next.assertIsDisplayed().performClick()
                next.performClick()
            }
            next.performClick()
            compose.waitUntil(8_000) { state.workspace.cloudSetup?.needsSetup == false && state.selection.conversation == "preview-cloud-welcome" }
            compose.onNodeWithText(if (language == Language.zh) "你好，我是艾拉。" else "Hi, I’m Ella.").assertIsDisplayed()
            openCloud()
            waitForTag("cloud-chat-model")
            compose.onNodeWithTag("cloud-chat-model").performScrollTo()
            captureUxScreenshot("cloud-management-$suffix")
            if (suffix == "en-light") {
                compose.onNodeWithTag("cloud-add-agent").performScrollTo().performClick()
                waitForTag("cloud-engine-gemini")
                compose.onNodeWithTag("cloud-engine-claude").assertDoesNotExist()
                compose.onNodeWithTag("cloud-cancel-login").performClick()
                compose.onNodeWithTag("cloud-chat-model").performScrollTo().performClick()
                compose.onNodeWithText("Mini").performClick()
                compose.waitUntil(8_000) { state.workspace.cloudSetup?.chat?.model == "preview-simple" }
                compose.onNodeWithTag("cloud-chat-thinking").assertIsNotEnabled()
                val menu = compose.onNodeWithTag("cloud-actions-claude")
                menu.performScrollTo().performClick()
                compose.onNodeWithTag("cloud-remove-claude").performClick()
                waitForTag("cloud-confirm-remove")
                captureUxScreenshot("cloud-last-remove-$suffix")
                compose.onNodeWithText("Cancel").performClick()
                menu.performClick()
                compose.onNodeWithTag("cloud-remove-claude").performClick()
                compose.onNodeWithTag("cloud-confirm-remove").performClick()
                waitForTag("cloud-sign-out")
                title.assertIsDisplayed()
            }
        }
    }

    @Test fun nativeCliLoginRetryAndCrossEngineChoices() {
        val state = model
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun login(engine: String, code: Boolean) {
            tag("cloud-engine-$engine").performScrollTo().performClick()
            waitForTag("cloud-browser")
            tag("cloud-callback").assertDoesNotExist()
            tag("cloud-submit-callback").assertDoesNotExist()
            for (item in listOf("cloud-device-code", "cloud-copy-code")) {
                if (code) tag(item).assertIsDisplayed() else tag(item).assertDoesNotExist()
            }
            captureUxScreenshot("cloud-sign-in-$engine")
        }
        fun choose(role: String, engine: String) {
            tag("cloud-$role-engine").performScrollTo().performClick()
            compose.onNode(hasText(engine) and hasAnyAncestor(isPopup()), useUnmergedTree = true).performClick()
            if (compose.onAllNodesWithTag("cloud-$role-thinking").fetchSemanticsNodes().isNotEmpty()) {
                tag("cloud-$role-thinking").assertIsNotEnabled()
            }
        }
        enter(CloudPreviewMode.Onboarding, Language.en, Appearance.dark, expire = true)
        waitForTag("cloud-engine-cursor")
        tag("cloud-engine-cursor").performScrollTo().performClick()
        waitForTag("cloud-retry-login")
        captureUxScreenshot("cloud-expired-en-dark")
        tag("cloud-retry-login").performClick()
        waitForTag("cloud-browser")
        tag("cloud-device-code").assertDoesNotExist()
        tag("cloud-copy-code").assertDoesNotExist()
        tag("cloud-callback").assertDoesNotExist()
        captureUxScreenshot("cloud-sign-in-cursor")
        compose.waitUntil(12_000) { state.workspace.cloudSetup?.loggedInCount == 1 }
        login("copilot", true)
        tag("cloud-cancel-login").performClick()
        login("kimi", true)
        compose.waitUntil(12_000) { state.workspace.cloudSetup?.loggedInCount == 2 }
        tag("cloud-next").assertIsDisplayed().performClick()
        tag("cloud-chat-model").assertTextContains("default")
        choose("chat", "Cursor CLI")
        tag("cloud-chat-model").assertTextContains("auto")
        captureUxScreenshot("cloud-auto-en-dark")
        tag("cloud-next").performClick()
        tag("cloud-exec-model").assertTextContains("default")
        tag("cloud-exec-thinking").assertDoesNotExist()
        tag("cloud-next").performClick()
        compose.waitUntil(8_000) { state.workspace.cloudSetup?.needsSetup == false }
        openCloud()
        waitForTag("cloud-chat-model")
        tag("cloud-chat-model").assertTextContains("auto")
        tag("cloud-exec-model").assertTextContains("default")
        tag("cloud-actions-copilot").assertDoesNotExist()
        choose("chat", "Kimi Code CLI")
        compose.waitUntil(8_000) { state.workspace.cloudSetup?.chat == CloudSelection("kimi", "default", "") }
        choose("exec", "Cursor CLI")
        compose.waitUntil(8_000) { state.workspace.cloudSetup?.exec == CloudSelection("cursor", "auto", "") }
        captureUxScreenshot("cloud-cross-engine-en-dark")
    }

    @Test fun platformModeHasNoPersonalControls() {
        enter(CloudPreviewMode.Platform, Language.en, Appearance.light)
        compose.onNodeWithTag("cloud-onboarding").assertDoesNotExist()
        openCloud()
        waitForTag("cloud-platform-models")
        compose.onNodeWithTag("cloud-platform-models").assertIsDisplayed()
        compose.onNodeWithText("preview-fast").assertIsDisplayed()
        compose.onNodeWithText("preview-pro").assertIsDisplayed()
        org.junit.Assert.assertEquals("codex", model.workspace.cloudSetup?.chat?.engine)
        org.junit.Assert.assertEquals("agy", model.workspace.cloudSetup?.exec?.engine)
        compose.onNodeWithTag("cloud-add-agent").assertDoesNotExist()
        compose.onNodeWithTag("cloud-chat-model").assertDoesNotExist()
        captureUxScreenshot("cloud-platform-en-light")
    }
}
