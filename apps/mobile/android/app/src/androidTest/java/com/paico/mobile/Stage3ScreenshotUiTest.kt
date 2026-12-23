package com.paico.mobile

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
class Stage3ScreenshotUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun repeatCreatedTokenCopy() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val clip = TestClipboard()
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.clipboard = clip; model.changeLanguage(Language.en) }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Me }
        compose.onNodeWithTag("me-identity").performClick()
        compose.onNodeWithTag("account-create-token").performScrollTo().performClick()
        compose.onNodeWithText("Name").performTextInput("Test")
        compose.onNodeWithText("Create").performClick()
        compose.onNodeWithText("Six-digit code").performTextInput("123456")
        compose.onNodeWithText("Verify").performClick()
        repeat(2) {
            compose.onNodeWithText("Copy").performTouchInput { click() }
            compose.onNodeWithText("Copied").assertIsDisplayed()
            compose.onNodeWithText("Access token created").assertIsDisplayed()
        }
        assertEquals(2, clip.writes)
        assertTrue(clip.text.startsWith("preview_"))
        compose.onNodeWithText("Done").performClick()
        compose.onNodeWithText("Access token created").assertDoesNotExist()
        compose.onNodeWithText("Copied").assertIsDisplayed()
    }

    @Test fun stage3PhoneAndTabletScreens() {
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        assertEquals(EXPECTED_UI_TEST_APP_ID, instrumentation.targetContext.packageName)
        val wide = instrumentation.argumentsCompat() == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh) }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        fun route(page: Page) { compose.runOnIdle { model.page = page }; compose.waitForIdle() }
        fun back() { androidx.test.espresso.Espresso.pressBack(); compose.waitForIdle() }
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            val english = language == Language.en
            fun t(zh: String, en: String) = if (english) en else zh
            fun click(zh: String, en: String) = compose.onAllNodesWithText(t(zh, en)).onLast().performClick()
            fun shot(name: String) { compose.waitForIdle(); captureUxScreenshot("stage3-${if (english) "en-dark" else "zh-light"}-$name") }
            route(Page.Me)
            compose.onNodeWithTag("me-identity").performClick()
            compose.onNodeWithTag("account-center").assertIsDisplayed()
            compose.waitUntil(5_000) { compose.onAllNodesWithTag("account-nickname").fetchSemanticsNodes().isNotEmpty() }
            if (!wide) compose.onNodeWithTag("primary-bottom-nav").assertDoesNotExist()
            compose.onNodeWithTag("account-edit-email").assertTouchTarget()
            compose.onNodeWithTag("account-edit-phone").assertTouchTarget()
            shot("account-profile")
            compose.onNodeWithTag("account-edit-email").performClick()
            compose.onNodeWithTag("account-change-email").performClick()
            click("发送验证码", "Send code")
            compose.onNodeWithText(t("六位验证码", "Six-digit code")).assertIsDisplayed()
            shot("contact-code")
            compose.onNodeWithText(t("六位验证码", "Six-digit code")).performTextInput("123456")
            click("确认", "Confirm")
            compose.onNodeWithText(t("新邮箱", "New email")).assertIsDisplayed()
            shot("contact-target")
            click("取消", "Cancel")
            compose.onNodeWithTag("account-delete").performScrollTo().performClick()
            shot("account-deletion")
            compose.onNodeWithText(t("已验证的邮箱或手机号", "Verified email or phone")).performTextInput("linfeng@example.com")
            compose.onNodeWithTag("delete-phrase").performTextInput(t("我确认注销账号", "I confirm account deletion"))
            click("发送验证码", "Send code")
            compose.onNodeWithText(t("六位验证码", "Six-digit code")).assertIsDisplayed()
            shot("deletion-code")
            click("取消", "Cancel")
            compose.onNodeWithTag("account-create-token").assertTouchTarget()
            shot("account-pats")
            compose.onNodeWithTag("account-create-token").performClick()
            compose.onNodeWithText(t("名称", "Name")).performTextInput("Stage 3")
            click("创建", "Create")
            compose.waitUntil(5_000) { compose.onAllNodesWithText(t("验证身份", "Verify your identity")).fetchSemanticsNodes().isNotEmpty() ||
                compose.onAllNodesWithText(t("访问令牌已创建", "Access token created")).fetchSemanticsNodes().isNotEmpty() }
            if (compose.onAllNodesWithText(t("验证身份", "Verify your identity")).fetchSemanticsNodes().isNotEmpty()) {
                shot("recent-auth")
                if (english) {
                    compose.onNodeWithText("Six-digit code").performTextInput("123456")
                    click("验证", "Verify")
                    compose.onNodeWithText("Access token created").assertIsDisplayed()
                    shot("token-created")
                    click("完成", "Done")
                } else click("取消", "Cancel")
            } else click("完成", "Done")
            compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
            route(Page.Nodes)
            if (!wide && compose.onAllNodesWithContentDescription(t("返回", "Back")).fetchSemanticsNodes().isNotEmpty()) back()
            compose.onAllNodesWithText("Mac Studio").onFirst().performClick()
            compose.onNodeWithContentDescription(t("管理智能体", "Manage agents")).performScrollTo().performClick()
            compose.onNodeWithText(t("请先在本机登录", "Sign in on this device first")).assertIsDisplayed()
            compose.onAllNodes(hasText(t("未检测到", "Not detected")) and hasAnyAncestor(isDialog()))
                .onFirst().assertIsDisplayed()
            compose.onNodeWithTag("agent-switch-codex").assertIsEnabled()
            compose.onNodeWithTag("agent-switch-claude").assertIsNotEnabled()
            shot("manage-agents")
            click("完成", "Done")
            compose.onNodeWithTag("agent-menu-codex").performScrollTo().performClick()
            click("模型设置", "Model")
            compose.onNodeWithText(t("模型: gpt-5.4", "Model: gpt-5.4")).assertIsDisplayed()
            click("思考: 中", "Thinking: Medium")
            compose.onNodeWithText(t("极高", "Extra High")).assertIsDisplayed()
            compose.onNodeWithText(t("思考: 跟随默认", "Thinking: Default")).assertDoesNotExist()
            shot("remote-model")
            click("极高", "Extra High")
            click("模型: gpt-5.4", "Model: gpt-5.4")
            compose.onNodeWithText("gpt-5.4-mini").performClick()
            compose.onNodeWithText(t("思考: 低", "Thinking: Low")).assertIsDisplayed()
            click("思考: 低", "Thinking: Low")
            compose.onNodeWithText(t("极高", "Extra High")).assertDoesNotExist()
            shot("model-filtered")
            click("低", "Low")
            compose.onNodeWithContentDescription(t("取消", "Cancel")).performClick()
            route(Page.Bots)
            compose.runOnIdle { model.receiveNotification(WorkspaceEvent("stage3-notice", "notification.created", "stage3-notice",
                json("id" to "stage3-notice", "status" to "pending", "title" to "请求待处理", "title_en" to "Request pending"))) }
            compose.onNodeWithTag("notification-pending-dot", useUnmergedTree = true).assertExists()
            if (!wide && compose.onAllNodesWithContentDescription(t("返回列表", "Back to list")).fetchSemanticsNodes().isNotEmpty()) back()
            compose.onNodeWithContentDescription(t("新建派派", "New Pai")).performClick()
            compose.onNodeWithText(t("描述你想创建什么样的派派，例如：帮我做全栈开发和排查线上部署",
                "Describe the Pai you want to create, e.g., full-stack development and deployment debugging")).assertIsDisplayed()
            shot("new-member")
            compose.onNodeWithContentDescription(t("取消", "Cancel")).performClick()
            if (!wide) {
                compose.onNodeWithTag("primary-bottom-nav").assertIsDisplayed()
                compose.onAllNodesWithTag("page-top-bar").assertCountEquals(1)
                shot("phone-nav")
            }
            compose.runOnIdle { model.openChat("bot-1", "s-1") }
            compose.waitUntil(10_000) { !model.busy && model.selection.conversation == "s-1" }
            compose.openChatMemberDetails(t("详情", "Details"))
            if (wide) {
                val bell = compose.onNodeWithTag("notification-bell").fetchSemanticsNode().boundsInRoot
                val tabs = compose.onNodeWithTag("session-tab-bar").fetchSemanticsNode().boundsInRoot
                val add = compose.onNodeWithTag("tablet-new-chat").fetchSemanticsNode().boundsInRoot
                val toggle = compose.onNodeWithTag("tablet-member-details").fetchSemanticsNode().boundsInRoot
                val details = compose.onNodeWithTag("member-details-top-bar").fetchSemanticsNode().boundsInRoot
                assertTrue(bell.left >= tabs.left && bell.right <= add.left && add.right <= toggle.left + 1f)
                val divider = compose.onNodeWithTag("member-details-divider").fetchSemanticsNode().boundsInRoot
                val side = compose.onNodeWithTag("member-details-sidebar").fetchSemanticsNode().boundsInRoot
                assertEquals(tabs.bottom, divider.top, 2f)
                assertEquals(tabs.bottom, details.top, 2f)
                assertEquals(tabs.right, side.right, 2f)
                assertTrue(tabs.right - toggle.right < toggle.width)
            }
            shot("three-panes")
            compose.closeChatMemberDetails(t("收起", "Close"))
        }
        // Actual preview writes: no real account, code delivery, or credentials involved.
        route(Page.Me)
        compose.onNodeWithTag("me-identity").performClick()
        compose.onNodeWithTag("account-nickname").performClick()
        compose.onAllNodesWithText("Nickname").onLast().performTextClearance()
        compose.onAllNodesWithText("Nickname").onLast().performTextInput("Stage 3 Preview")
        compose.onNodeWithText("Save").performClick()
        compose.onNodeWithText("Stage 3 Preview").assertIsDisplayed()
        compose.onNodeWithTag("account-edit-phone").performClick()
        compose.onNodeWithTag("account-change-phone").performClick()
        compose.onNodeWithText("Send code").performClick()
        compose.onNodeWithText("Six-digit code").performTextInput("123456")
        compose.onNodeWithText("Confirm").performClick()
        compose.onNodeWithTag("phone-number").performTextInput("+8613900000000")
        compose.onNodeWithTag("send-phone-target-code").performClick()
        compose.onNodeWithText("Six-digit code").performTextInput("123456")
        compose.onNodeWithText("Confirm").performClick()
        compose.onNodeWithText("13900000000").assertIsDisplayed()
        compose.onNodeWithTag("account-edit-phone").performClick()
        compose.onNodeWithTag("account-unlink-phone").assertTouchTarget().performClick()
        compose.onNodeWithText("Send code").performClick()
        compose.onNodeWithText("Six-digit code").performTextInput("123456")
        compose.onNodeWithText("Confirm").performClick()
        compose.onNodeWithText("Confirm unlink").performClick()
        compose.onNodeWithText("Not linked").assertIsDisplayed()
        compose.onNodeWithText("Unlink").assertDoesNotExist()
        compose.onAllNodesWithText("Revoke").onLast().performClick()
        compose.onAllNodesWithText("Revoke").onLast().performClick()
        compose.onNodeWithText("Stage 3").assertDoesNotExist()
        compose.onNodeWithTag("account-delete").performScrollTo().performClick()
        compose.onNodeWithText("Verified email or phone").performTextInput("linfeng@example.com")
        compose.onNodeWithTag("delete-phrase").performTextInput("I confirm account deletion")
        compose.onNodeWithText("Send code").performClick()
        compose.onNodeWithText("Six-digit code").performTextInput("123456")
        compose.onNodeWithTag("delete-confirm").performClick()
        compose.waitUntil(10_000) { !model.signedIn }
        compose.onNodeWithTag(AuthUiState.SignedOut.tag).assertIsDisplayed()
    }
    private fun android.app.Instrumentation.argumentsCompat() = InstrumentationRegistry.getArguments().getString("viewport")
}
