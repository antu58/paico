package com.paico.mobile

import android.os.ParcelFileDescriptor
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
class MemberConnectorsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    private val model get() = ViewModelProvider(compose.activity)[AppModel::class.java]
    private val args get() = InstrumentationRegistry.getArguments()
    private val english get() = args.getString("language") == "en"
    private val dark get() = args.getString("appearance") == "dark"
    private fun t(zh: String, en: String) = if (english) en else zh
    private fun tag(s: String) = compose.onNodeWithTag(s)
    private fun show(s: String) = tag(s).performScrollTo().assertIsDisplayed()
    private fun ready(check: () -> Boolean = { true }) =
        compose.waitUntil(12_000) { !model.busy && !model.loading && check() }
    private fun shot(scene: String) = captureUxScreenshot("connectors-${args.getString("language")}-${args.getString("appearance")}-$scene")
    private fun keyboard() {
        compose.waitForIdle()
        val automation = InstrumentationRegistry.getInstrumentation().uiAutomation
        val ime = ParcelFileDescriptor.AutoCloseInputStream(automation.executeShellCommand("dumpsys input_method"))
            .bufferedReader().use { it.readText() }
        if ("mInputShown=true" in ime) androidx.test.espresso.Espresso.pressBack()
        compose.waitForIdle()
    }
    private fun begin(info: Boolean = true) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, compose.activity.packageName)
        ready()
        compose.runOnIdle {
            model.changeLanguage(if (english) Language.en else Language.zh)
            model.changeAppearance(if (dark) Appearance.dark else Appearance.light)
        }
        compose.enterPreviewIfSignedOut(model)
        ready { model.preview }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.openChatMemberDetails(t("详情", "Details"))
        if (args.getString("viewport") == "tablet") tag("member-details-sidebar").assertIsDisplayed()
        else tag("primary-bottom-nav").assertDoesNotExist()
        if (info) {
            compose.onNodeWithText(t("信息", "Info")).performClick()
            show("add-connector")
            ready()
        }
    }
    private fun rows() = model.workspace.bots.first { it.id == "bot-1" }.connectors
    private fun add(kind: String) { show("add-connector").performClick(); tag("add-$kind").performClick() }
    private fun menu(id: String, option: String) {
        show("connector-menu-$id").performClick()
        tag(option).performClick()
    }

    @Test fun webhookUsesMainWithoutChangingExistingMode() {
        begin()
        val previous = rows().single { it.id == "c-2" }.config.str("session_mode")
        assertEquals("reuse", previous)
        menu("c-2", "edit-connector")
        show("inbound").assertIsOn()
        compose.onNodeWithText(t("会话模式", "Conversation:"), substring = true).assertDoesNotExist()
        tag("connector-name").performTextReplacement("Release hook")
        keyboard()
        compose.onNodeWithText(t("保存", "Save")).performClick()
        ready { rows().any { it.id == "c-2" && it.name == "Release hook" } }
        assertEquals(previous, rows().single { it.id == "c-2" }.config.str("session_mode"))
        add("webhook")
        show("inbound").assertIsOn()
        compose.onNodeWithText(t("会话模式", "Conversation:"), substring = true).assertDoesNotExist()
        shot("main-inbound")
    }

    @Test fun repeatWebhookCopy() {
        val clip = TestClipboard()
        compose.runOnIdle { model.clipboard = clip }
        begin()
        menu("c-2", "rotate-connector")
        tag("rotate-secret").performTextReplacement("synthetic-secret-123")
        keyboard()
        compose.onNodeWithText(t("轮换", "Rotate")).performClick()
        tag("secret-done").assertIsDisplayed()
        val copies = compose.onAllNodesWithText(t("复制", "Copy"))
        copies.onFirst().performClick()
        assertTrue(clip.text.startsWith("https://"))
        repeat(2) { copies.onLast().performClick() }
        assertEquals(3, clip.writes)
        assertEquals("synthetic-secret-123", clip.text)
        compose.onNodeWithText(t("已复制", "Copied")).assertIsDisplayed()
        tag("secret-done").performClick()
    }

    @Test fun imFormsAndWebhookDirections() {
        begin()
        show("add-connector").assertTouchTarget()
        show("connector-menu-c-2").assertTouchTarget()
        shot("member")
        for (kind in listOf("feishu", "wechat")) {
            add(kind)
            tag("connector-account").assertExists()
            compose.onNodeWithText("Corp ID").assertDoesNotExist()
            compose.onNodeWithText("Chat ID").assertDoesNotExist()
            shot(kind)
            tag("connector-name").performTextReplacement("Test $kind")
            tag("connector-account").performTextReplacement("account-$kind")
            tag("connector-secret").performTextReplacement("test-credential")
            keyboard()
            compose.onNodeWithText(t("创建", "Create")).performClick()
            ready { rows().any { it.name == "Test $kind" && it.configured } }
            val created = rows().first { it.name == "Test $kind" }
            menu(created.id, "edit-connector")
            tag("connector-name").performTextReplacement("Updated $kind")
            keyboard()
            compose.onNodeWithText(t("保存", "Save")).performClick()
            ready { rows().single { it.id == created.id }.let { it.name == "Updated $kind" && it.configured } }
        }
        add("webhook")
        tag("connector-name").performTextReplacement("Release")
        keyboard()
        show("inbound").assertIsOn()
        tag("connector-target").assertDoesNotExist()
        compose.onNodeWithText(t("入口信任: 需要审批", "Incoming requests: Require approval")).performScrollTo().performClick()
        compose.onNodeWithText(t("替我判断", "Let Pai decide")).performClick()
        compose.onNodeWithText(t("入口信任: 替我判断", "Incoming requests: Let Pai decide")).assertIsDisplayed()
        shot("inbound")
        show("inbound").performClick()
        compose.onNodeWithText(t("创建", "Create")).assertIsNotEnabled()
        show("outbound").performClick()
        show("connector-target").performTextReplacement("https://example.org/release")
        keyboard()
        show("outbound")
        shot("outbound")
        show("inbound").performClick()
        show("reply").assertIsDisplayed()
        show("inbound")
        shot("bidirectional")
        compose.onNodeWithText(t("创建", "Create")).performClick()
        ready { rows().any { it.name == "Release" } }
        tag("secret-done").assertIsDisplayed().performClick()
        val id = rows().first { it.name == "Release" }.id
        menu(id, "test-connector")
        ready { rows().first { it.id == id }.last_test_ok == true }
        show("connector-test-result")
        menu(id, "edit-connector")
        tag("connector-name").performTextReplacement("Delivery")
        keyboard()
        compose.onNodeWithText(t("保存", "Save")).performClick()
        ready { rows().any { it.id == id && it.name == "Delivery" } }
        show("connector-enabled-$id").performClick()
        ready { rows().single { it.id == id }.enabled == false }
        menu(id, "rotate-connector")
        tag("rotate-secret").performTextReplacement("provider-secret-123")
        keyboard()
        compose.onNodeWithText(t("轮换", "Rotate")).performClick()
        compose.onNodeWithText("provider-secret-123").assertIsDisplayed()
        tag("secret-done").performClick()
        menu(id, "delete-connector")
        tag("webhook-delete-name").performTextReplacement("Delivery")
        keyboard()
        tag("webhook-confirm-delete").performClick()
        ready { rows().none { it.id == id } }
        menu("c-2", "connector-history")
        tag("webhook-delivery-session").performClick()
        ready { model.selection.conversation == "s-4" }
    }

    @Test fun closeChannelConversationAndReadHistory() {
        begin(info = false)
        compose.onNodeWithText(t("会话记录", "Chat history")).performClick()
        show("session-actions-s-1").performClick()
        shot("history")
        tag("close-session-s-1").performClick()
        ready { model.book.sessions.single { it.id == "s-1" }.closedAt.isNotBlank() }
        val historyRow = compose.onNode(hasTestTag("conversation-row-s-1") and hasAnyAncestor(hasTestTag("member-details")))
        historyRow.performScrollTo().performClick()
        ready { model.selection.conversation == "s-1" }
        assertTrue(model.book.sessions.single { it.id == "s-1" }.messages.isNotEmpty())
        if (args.getString("viewport") == "tablet") compose.closeChatMemberDetails(t("收起", "Close"))
        compose.onAllNodesWithText(t("飞书 · 已关闭", "Feishu · Closed"), useUnmergedTree = true).onFirst().assertExists()
        shot("closed-header")
    }
}
