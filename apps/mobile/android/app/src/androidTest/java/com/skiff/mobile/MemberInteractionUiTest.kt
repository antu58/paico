package com.skiff.mobile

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

internal fun captureUxScreenshot(scene: String) {
    val instrumentation = InstrumentationRegistry.getInstrumentation()
    val viewport = (InstrumentationRegistry.getArguments().getString("viewport") ?: "phone")
        .replace(Regex("[^a-zA-Z0-9_-]"), "_")
    fun shell(command: String) = ParcelFileDescriptor.AutoCloseInputStream(
        instrumentation.uiAutomation.executeShellCommand(command)).use { it.readBytes().toString(Charsets.UTF_8).trim() }
    runCatching { instrumentation.uiAutomation.waitForIdle(120, 2500) }
    val folder = "/sdcard/Download/skiff-android-ux"
    shell("mkdir -p $folder")
    val file = "$folder/$viewport-$scene.png"
    shell("screencap -p $file")
    check((shell("stat -c %s $file").toLongOrNull() ?: 0) > 1000)
}

@RunWith(AndroidJUnit4::class)
class MemberInteractionUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun independentExpansionDetailsAndExplicitNewConversations() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        compose.enterPreviewIfSignedOut(model)
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && predicate() }
        ready { model.signedIn && model.preview }
        fun reveal(matcher: SemanticsMatcher): SemanticsNodeInteraction {
            compose.onNodeWithTag("member-list").performScrollToNode(matcher)
            return compose.onNode(matcher)
        }
        fun member(id: String) = reveal(hasTestTag("member-row-$id"))
        fun verifyExpansion(id: String, expanded: Boolean) {
            member(id).assert(SemanticsMatcher.expectValue(
                androidx.compose.ui.semantics.SemanticsProperties.StateDescription,
                if (expanded) "Expanded" else "Collapsed"))
            compose.onNodeWithTag("member-indicator-$id", useUnmergedTree = true).assertDoesNotExist()
            val count = compose.onNodeWithTag("member-fold-count-$id", useUnmergedTree = true)
            if (expanded) {
                count.assertDoesNotExist()
                compose.onNodeWithTag("member-tree-$id", useUnmergedTree = true).assertExists()
            } else {
                count.assertTextEquals(model.memberShortcuts(id).size.toString())
                compose.onNodeWithTag("member-tree-$id", useUnmergedTree = true).assertDoesNotExist()
            }
        }
        val wide = compose.onAllNodesWithTag("session-tab-bar").fetchSemanticsNodes().isNotEmpty()
        fun backToList() {
            compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
            if (!wide) compose.onNodeWithContentDescription("Back to list").performClick()
        }
        val initial = model.selection

        member("secretary").assertTextContains("Ella")
        compose.onNodeWithTag("member-indicator-secretary", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("new-chat-secretary").assertDoesNotExist()
        compose.onNodeWithTag("member-fold-count-secretary", useUnmergedTree = true).assertDoesNotExist()
        verifyExpansion("bot-1", false)
        compose.onAllNodes(hasAnyAncestor(hasTestTag("member-list")) and
            (hasText("ⓘ") or hasContentDescription("Pai Details:", substring = true)),
            useUnmergedTree = true).assertCountEquals(0)
        member("bot-1").performClick()
        verifyExpansion("bot-1", true)
        compose.onNodeWithTag("new-chat-bot-1").assertDoesNotExist()
        reveal(hasText("Requirements review")).assertIsDisplayed()
        member("bot-2").performClick()
        verifyExpansion("bot-2", true)
        reveal(hasText("Project relationship")).assertIsDisplayed()
        reveal(hasText("Requirements review")).assertIsDisplayed()
        assertEquals(initial, model.selection)
        compose.waitForIdle()
        captureUxScreenshot("members-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        compose.waitForIdle()
        captureUxScreenshot("members-light")

        member("bot-1").performClick()
        verifyExpansion("bot-1", false)
        verifyExpansion("bot-2", true)
        reveal(hasText("Project relationship")).assertIsDisplayed()
        compose.onAllNodesWithText("Requirements review").assertCountEquals(0)
        assertEquals(initial, model.selection)

        // Open a concrete session, then use the only member-details entry in the chat header.
        member("bot-1").performClick()
        reveal(hasTestTag("conversation-row-s-1")).performClick()
        ready { model.selection == Selection("bot-1", "s-1") }
        compose.onNodeWithTag("composer-input").assertIsNotFocused()
        assertNull(model.composerFocusRequest)
        compose.openChatMemberDetails()
        compose.onNodeWithTag("member-details").assertIsDisplayed()
        compose.onNodeWithText("Conversations").assertIsSelected()
        compose.onNodeWithText("Archived design").performScrollTo().assertIsDisplayed()
        assertEquals(Selection("bot-1", "s-1"), model.selection)
        compose.onNodeWithText("Info").performClick()
        compose.onNodeWithTag("add-member-skills").performScrollTo().assertIsDisplayed()
        compose.waitForIdle()
        captureUxScreenshot("details-light")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        compose.waitForIdle()
        captureUxScreenshot("details-dark")
        compose.closeChatMemberDetails()

        backToList()
        reveal(hasText("Project relationship")).assertIsDisplayed()

        // Explicit new-conversation action on an expanded member.
        val prior = model.book.sessions.map { it.id }.toSet()
        reveal(hasText("Project relationship")).assertIsDisplayed()
        // The first member can be collapsed without affecting the second's compose action.
        member("bot-1").performClick()
        reveal(hasTestTag("compose-bot-2")).performClick()
        compose.onNodeWithTag("composer-input").assertIsFocused()
        ready { model.selection.bot == "bot-2" && model.selection.conversation !in prior }
        assertNotNull(model.activeSessionDraft)
        assertEquals(prior, model.book.sessions.map { it.id }.toSet())
        backToList()
        verifyExpansion("bot-2", true)
        verifyExpansion("bot-1", false)
        reveal(hasTestTag("compose-bot-1")).performClick()
        ready { model.activeSessionDraft?.key?.botId == "bot-1" }
        val collapsedDraft = model.selection
        compose.onNodeWithTag("composer-input").assertIsFocused().performTextInput("draft marker")
        compose.waitUntil(5_000) {
            compose.activity.window.decorView.rootWindowInsets?.isVisible(android.view.WindowInsets.Type.ime()) == true
        }
        captureUxScreenshot("pattern-b-pen-focus")
        backToList()
        verifyExpansion("bot-1", false)
        compose.onNodeWithTag("conversation-row-s-1").assertDoesNotExist()
        reveal(hasTestTag("compose-bot-1")).performClick()
        ready { model.selection == collapsedDraft && model.composerFocusRequest == null }
        compose.onNodeWithTag("composer-input").assertIsFocused().assertTextContains("draft marker")
        assertEquals(prior, model.book.sessions.map { it.id }.toSet())
        backToList()

        // No sessions: the member row opens a new conversation without a duplicate plus.
        member("secretary").assertTextContains("Ella")
        compose.onNodeWithTag("member-indicator-secretary", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("new-chat-secretary").assertDoesNotExist()
        compose.onNodeWithTag("member-fold-count-secretary", useUnmergedTree = true).assertDoesNotExist()
        assertTrue(model.book.sessions.none { it.botId == "secretary" })
        member("secretary").performClick()
        ready { model.selection.bot == "secretary" && model.selection.conversation.isNotBlank() }
        assertNotNull(model.activeSessionDraft)
        compose.onNodeWithTag("composer-input").assertIsFocused()
        assertTrue(model.book.sessions.none { it.botId == "secretary" })
        val first = model.selection.conversation
        compose.openChatMemberDetails()
        compose.onNodeWithTag("member-details").assertIsDisplayed()
        compose.onNodeWithText("Conversations").assertIsSelected()
        assertEquals(first, model.selection.conversation)
        compose.closeChatMemberDetails()
        if (wide) compose.onNodeWithTag("tablet-new-chat").performClick()
        else compose.onNodeWithContentDescription("New conversation").performClick()
        ready { model.selection.bot == "secretary" && model.selection.conversation == first }
        backToList()

        // Active workers protect their sessions from deletion. Settle them before
        // removing the visible history (the production deletion guard stays intact).
        model.book.sessions.filter { it.botId == "bot-1" }.flatMap { it.workers }
            .filter { it.canCancel }.distinctBy { it.id }.forEach { worker ->
                compose.runOnIdle { model.cancelWorker(worker.id) }
                ready { model.book.sessions.flatMap { it.workers }.none { it.id == worker.id && it.active } }
            }
        // After ordinary recent, unread and running sessions are gone, only 72-hour-old history remains.
        model.book.sessions.filter { it.botId == "bot-1" && it.id != "s-4" }.map { it.id }.forEach { id ->
            compose.runOnIdle { model.deleteConversation(id) }
            ready { model.book.sessions.none { it.id == id } }
        }
        member("bot-1").assertIsDisplayed()
        compose.onNodeWithTag("member-indicator-bot-1", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("member-fold-count-bot-1", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("new-chat-bot-1").assertDoesNotExist()
        member("bot-1").performClick()
        ready { model.selection.bot == "bot-1" && model.selection.conversation !in setOf("", "s-4") }
        assertTrue(model.book.sessions.any { it.id == "s-4" })
        assertNotNull(model.activeSessionDraft)
        assertTrue(model.book.sessions.none { it.id == model.selection.conversation })
        compose.openChatMemberDetails()
        compose.onNodeWithText("Archived design").performScrollTo().assertIsDisplayed()
    }
}
