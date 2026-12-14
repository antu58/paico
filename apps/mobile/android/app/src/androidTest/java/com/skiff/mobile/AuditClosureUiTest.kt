package com.skiff.mobile

import android.os.ParcelFileDescriptor
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.time.Instant

@RunWith(AndroidJUnit4::class)
class AuditClosureUiTest {
    @get:Rule val compose = createAndroidComposeRule<MainActivity>()
    private val instrumentation get() = InstrumentationRegistry.getInstrumentation()

    private fun init(appearance: Appearance = Appearance.dark, language: Language = Language.en): AppModel {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(appearance)
        }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.signedIn && !model.busy && model.preview }
        return model
    }
    private fun ready(model: AppModel, predicate: () -> Boolean = { true }) =
        compose.waitUntil(10_000) { !model.busy && predicate() }
    private fun chat(model: AppModel, botId: String, sessionId: String) {
        compose.runOnIdle { model.openChat(botId, sessionId) }
        ready(model) { model.selection.conversation == sessionId }
    }
    private fun hideKeyboard() = compose.runOnIdle {
        androidx.core.view.WindowCompat.getInsetsController(compose.activity.window, compose.activity.window.decorView)
            .hide(androidx.core.view.WindowInsetsCompat.Type.ime())
    }
    private fun capture(theme: String, scene: String) {
        compose.waitForIdle()
        runCatching { instrumentation.uiAutomation.waitForIdle(100, 2500) }
        val viewport = (InstrumentationRegistry.getArguments().getString("viewport") ?: "phone").replace(Regex("[^a-zA-Z0-9_-]"), "_")
        fun shell(cmd: String) = ParcelFileDescriptor.AutoCloseInputStream(instrumentation.uiAutomation.executeShellCommand(cmd))
            .use { it.readBytes().toString(Charsets.UTF_8).trim() }
        val path = "/sdcard/Download/skiff-audit-fix-android"
        shell("mkdir -p $path")
        val destination = "$path/$viewport-$theme-$scene.png"
        shell("screencap -p $destination")
        check((shell("stat -c %s $destination").toLongOrNull() ?: 0) > 1000)
    }

    @Test fun followUpDoesNotLockItemAndPendingCardsCanBeCanceled() {
        val model = init()
        chat(model, "bot-1", "s-2")
        compose.runOnIdle { model.send("Could you explain the requirement?", false) }
        ready(model) { model.book.sessions.single { it.id == "s-2" }.messages.size >= 3 }
        compose.onNodeWithTag("chat-history").performScrollToIndex(0)
        compose.onNodeWithText("Decision").performTextReplacement("Approve the requirement")
        hideKeyboard()
        compose.onNodeWithText("Confirm decision").assertIsEnabled().performClick()
        ready(model) { model.workspace.items.single { it.id == "i-1" }.status == "done" }

        chat(model, "bot-2", "s-5")
        compose.onNodeWithText("Skip").performScrollTo().performClick()
        ready(model) { model.book.sessions.single { it.id == "s-5" }.messages.first().card_status == "canceled" }

        chat(model, "bot-3", "s-audit-group")
        compose.onNodeWithText("Cancel").performScrollTo().performClick()
        ready(model) { model.book.sessions.single { it.id == "s-audit-group" }.messages.first().card_status == "canceled" }

        compose.runOnIdle { model.addConversation() }
        ready(model) { model.selection.conversation != "s-audit-group" }
        val sessionId = model.selection.conversation
        compose.runOnIdle { model.send("Preview execution", true) }
        ready(model) { model.book.sessions.any { it.id == sessionId && it.messages.any { m -> m.execution_route != null } } }
        compose.onNodeWithText("Cancel").performScrollTo().performClick()
        ready(model) { model.book.sessions.single { it.id == sessionId }.messages.any { it.card_status == "canceled" } }
    }

    @Test fun serverDraftsRetryAndVisibleSkillUseAuthoritativeState() {
        val model = init()
        chat(model, "bot-3", "s-audit-draft")
        compose.onNodeWithText("Deletion incomplete; retry").assertIsDisplayed()
        compose.onNodeWithContentDescription("Send").assertIsNotEnabled()
        compose.onNodeWithContentDescription("Remove attachment deleting.txt").performClick()
        ready(model) { model.drafts("s-audit-draft").size == 1 }
        compose.onNodeWithContentDescription("Send").assertIsEnabled().performClick()
        ready(model) { model.book.sessions.single { it.id == "s-audit-draft" }.messages.any { it.attachments.isNotEmpty() } }
        assertTrue(model.drafts("s-audit-draft").isEmpty())

        chat(model, "bot-3", "s-audit-failed")
        val failed = model.book.sessions.single { it.id == "s-audit-failed" }.messages.single()
        compose.onNodeWithText("Send failed").assertIsDisplayed()
        compose.onNodeWithText("Retry").performClick()
        ready(model) { model.book.sessions.single { it.id == "s-audit-failed" }.messages.size == 2 }
        val saved = model.book.sessions.single { it.id == "s-audit-failed" }.messages.first()
        assertEquals(failed.id, saved.id)
        assertEquals(failed.attachments, saved.attachments)
        assertEquals("sent", saved.status)

        chat(model, "secretary", "")
        compose.openChatMemberDetails()
        compose.onNodeWithText("Info").performClick()
        compose.onNodeWithText("project-bootstrap").assertDoesNotExist()
        compose.onNodeWithText("Remove").assertDoesNotExist()

        chat(model, "bot-1", "s-1")
        val profile = model.workspace.bots.single { it.id == "bot-1" }
        compose.runOnIdle { model.saveSkill(Skill("", "Audit test skill", content = "# Test")) }
        ready(model) { model.workspace.skills.any { it.name == "Audit test skill" } }
        val skillId = model.workspace.skills.single { it.name == "Audit test skill" }.id
        compose.openChatMemberDetails()
        compose.onNodeWithText("Info").performClick()
        compose.onNodeWithTag("add-member-skills").performScrollTo().performClick()
        compose.onNodeWithTag("mount-skill-$skillId").performClick()
        compose.onNodeWithText("Save").performClick()
        ready(model) { skillId in model.workspace.bots.single { it.id == "bot-1" }.skills }
        val mounted = model.workspace.bots.single { it.id == "bot-1" }
        assertEquals(profile.name, mounted.name)
        assertEquals(profile.summary, mounted.summary)
        compose.onNodeWithTag("unmount-skill-$skillId").performScrollTo().performClick()
        ready(model) { skillId !in model.workspace.bots.single { it.id == "bot-1" }.skills }
    }

    @Test fun ordinaryReadNeedsConfirmation() = checkHistoryDelete(Language.en)
    @Test fun ordinaryReadNeedsConfirmationInChinese() = checkHistoryDelete(Language.zh)

    private fun checkHistoryDelete(language: Language) {
        val model = init(language = language)
        val zh = language == Language.zh
        chat(model, "bot-1", "s-4")
        compose.openChatMemberDetails(if (zh) "详情" else "Details")
        val delete = compose.onNodeWithTag("session-delete-s-4")
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            delete.performScrollTo().assertIsDisplayed()
            capture("${language.name}-${theme.name}", "history")
            delete.performClick()
            compose.onNodeWithText(if (zh) "删除会话？" else "Delete conversation?").assertIsDisplayed()
            compose.onNodeWithText(if (zh) "「归档设计」" else "“Archived design” will be permanently deleted", substring = true).assertIsDisplayed()
            compose.onNodeWithText(if (zh) "无法恢复" else "can’t be recovered", substring = true).assertIsDisplayed()
            capture("${language.name}-${theme.name}", "confirm")
            compose.onNodeWithText(if (zh) "取消" else "Cancel").performClick()
            assertTrue(model.book.sessions.any { it.id == "s-4" })
        }
        delete.performClick()
        compose.onNodeWithText(if (zh) "删除" else "Delete").performClick()
        ready(model) { model.book.sessions.none { it.id == "s-4" } }
    }

    @Test fun auditScreenshotsInBothThemes() {
        for ((theme, appearance) in listOf("dark" to Appearance.dark, "light" to Appearance.light)) {
            val model = init(appearance, Language.zh)
            chat(model, "bot-3", "s-audit-worker")
            compose.onNodeWithText("已检查全部共享资料。").assertIsDisplayed()
            compose.onNodeWithText("设备连接中断。").assertIsDisplayed()
            compose.onNodeWithText("已取消").assertIsDisplayed()
            capture(theme, "worker-complete")
            chat(model, "bot-1", "s-3")
            compose.onAllNodesWithText("进行中").onFirst().assertExists()
            capture(theme, "worker-running")
            chat(model, "bot-3", "s-audit-failed")
            compose.onNodeWithText("发送失败").assertIsDisplayed()
            capture(theme, "failed-message")
            chat(model, "bot-3", "s-audit-markdown")
            compose.onNodeWithText("会议记录").assertIsDisplayed()
            capture(theme, "markdown")
            chat(model, "bot-3", "s-audit-draft")
            compose.onNodeWithText("删除未完成，可重试").assertIsDisplayed()
            capture(theme, "restored-drafts")


        }
    }
}

@RunWith(AndroidJUnit4::class)
class ConversationHistoryUiTest {
    @get:Rule val compose = createComposeRule()

    @Test fun oldHistoryFillsFourShortcutsWithoutAnyNetworking() {
        val sessions = (1..6).map { Conversation("local-$it", "b", lastMessageAt = Instant.now().minusSeconds(90000L * it).toString()) }
        compose.setContent {
            Text(visibleConversations(sessions.reversed()).joinToString { it.id })
        }
        compose.onNodeWithText("local-1, local-2, local-3, local-4").assertExists()
    }
}
