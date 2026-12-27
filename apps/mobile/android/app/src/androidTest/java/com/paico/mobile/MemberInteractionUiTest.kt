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

internal val screenshotRoot by lazy {
    val id = InstrumentationRegistry.getArguments().getString("runId") ?: java.util.UUID.randomUUID().toString()
    require(id.matches(Regex("[A-Za-z0-9_-]{1,80}")))
    "/sdcard/Download/paico-tests/$id"
}

internal fun captureUxScreenshot(scene: String) {
    val instrumentation = InstrumentationRegistry.getInstrumentation()
    val viewport = (InstrumentationRegistry.getArguments().getString("viewport") ?: "phone")
        .replace(Regex("[^a-zA-Z0-9_-]"), "_")
    runCatching { instrumentation.uiAutomation.waitForIdle(120, 2500) }
    val folder = "$screenshotRoot/skiff-android-ux"
    require(scene.matches(Regex("[A-Za-z0-9_.-]+")))
    val file = "$folder/$viewport-$scene.png"
    fun read(fd: ParcelFileDescriptor) = ParcelFileDescriptor.AutoCloseInputStream(fd)
        .use { it.readBytes().toString(Charsets.UTF_8).trim() }
    val automation = instrumentation.uiAutomation
    val size = if (android.os.Build.VERSION.SDK_INT >= 31) {
        // executeShellCommand(String) invokes Runtime.exec, not a shell. Feed sh via stdin.
        val (output, input) = automation.executeShellCommandRw("sh")
        output.use {
            ParcelFileDescriptor.AutoCloseOutputStream(input).use {
                it.write("mkdir -p $folder && screencap -p $file && stat -c %s $file\nexit\n".toByteArray())
            }
            read(output)
        }
    } else {
        fun shell(command: String) = read(automation.executeShellCommand(command))
        shell("mkdir -p $folder")
        check(shell("stat -c %s $file").isEmpty()) { "Use a fresh runId" }
        shell("screencap -p $file")
        shell("stat -c %s $file")
    }.toLongOrNull()
    check(size != null && size > 1000) { "Screenshot failed: $scene" }
}

@RunWith(AndroidJUnit4::class)
class MemberInteractionUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun headingDetailsAndExplicitNewConversations() {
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
        fun verifyHeading(id: String) {
            member(id).assertHasClickAction()
            compose.onNodeWithTag("member-fold-count-$id", useUnmergedTree = true).assertDoesNotExist()
            compose.onNodeWithTag("member-tree-$id", useUnmergedTree = true).assertDoesNotExist()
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
        verifyHeading("bot-1")
        compose.onAllNodes(hasAnyAncestor(hasTestTag("member-list")) and
            (hasText("ⓘ") or hasContentDescription("Pai Details:", substring = true)),
            useUnmergedTree = true).assertCountEquals(0)
        verifyHeading("bot-1")
        compose.onNodeWithTag("new-chat-bot-1").assertDoesNotExist()
        reveal(hasText("Requirements review")).assertIsDisplayed()
        verifyHeading("bot-2")
        reveal(hasText("Delivery review")).assertIsDisplayed()
        reveal(hasText("Requirements review")).assertIsDisplayed()
        assertEquals(initial, model.selection)
        compose.waitForIdle()
        captureUxScreenshot("members-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        compose.waitForIdle()
        captureUxScreenshot("members-light")

        verifyHeading("bot-1")
        verifyHeading("bot-2")
        reveal(hasText("Delivery review")).assertIsDisplayed()
        reveal(hasText("Requirements review")).assertIsDisplayed()
        assertEquals(initial, model.selection)

        // Open a concrete session, then use the only member-details entry in the chat header.
        assertTrue(model.memberShortcuts("bot-1").size > 4)
        compose.onNodeWithTag("conversation-row-s-1").assertDoesNotExist()
        reveal(hasTestTag("conversation-row-s-2")).performClick()
        ready { model.selection == Selection("bot-1", "s-2") }
        compose.onNodeWithTag("composer-input").assertIsNotFocused()
        assertNull(model.composerFocusRequest)
        compose.openChatHistory()
        compose.onNodeWithTag("member-details").assertIsDisplayed()
        compose.onNodeWithText("Chat history").assertIsSelected()
        compose.onNodeWithText("Archived design").performScrollTo().assertIsDisplayed()
        assertEquals(Selection("bot-1", "s-2"), model.selection)
        compose.onNodeWithText("Info").performClick()
        compose.onNodeWithTag("add-member-skills").performScrollTo().assertIsDisplayed()
        compose.waitForIdle()
        captureUxScreenshot("details-light")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        compose.waitForIdle()
        captureUxScreenshot("details-dark")
        compose.closeChatMemberDetails()

        backToList()
        reveal(hasText("Delivery review")).assertIsDisplayed()

        // Explicit new-conversation action on a member with history.
        val prior = model.book.sessions.map { it.id }.toSet()
        reveal(hasText("Delivery review")).assertIsDisplayed()
        reveal(hasTestTag("compose-bot-2")).performClick()
        compose.onNodeWithTag("composer-input").assertIsFocused()
        ready { model.selection.bot == "bot-2" && model.selection.conversation !in prior }
        assertNotNull(model.activeSessionDraft)
        assertEquals(prior, model.book.sessions.map { it.id }.toSet())
        backToList()
        verifyHeading("bot-2")
        verifyHeading("bot-1")
        reveal(hasTestTag("compose-bot-1")).performClick()
        ready { model.activeSessionDraft?.key?.botId == "bot-1" }
        val pendingDraft = model.selection
        compose.onNodeWithTag("composer-input").assertIsFocused().performTextInput("draft marker")
        compose.waitUntil(5_000) {
            compose.activity.window.decorView.rootWindowInsets?.isVisible(android.view.WindowInsets.Type.ime()) == true
        }
        captureUxScreenshot("pattern-b-pen-focus")
        backToList()
        verifyHeading("bot-1")
        reveal(hasTestTag("conversation-row-s-2")).assertIsDisplayed()
        reveal(hasTestTag("compose-bot-1")).performClick()
        ready { model.selection == pendingDraft && model.composerFocusRequest == null }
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
        compose.openChatHistory()
        compose.onNodeWithTag("member-details").assertIsDisplayed()
        compose.onNodeWithText("Chat history").assertIsSelected()
        assertEquals(first, model.selection.conversation)
        compose.closeChatMemberDetails()
        if (wide) compose.onNodeWithTag("tablet-new-chat").performClick()
        else compose.onNodeWithContentDescription("New conversation").performClick()
        ready { model.selection.bot == "secretary" && model.selection.conversation == first }
        backToList()

        // Active workers protect their sessions from deletion. Settle them before
        // removing the visible history (the production deletion guard stays intact).
        model.workspace.workers.filter { it.bot_id == "bot-1" && it.active }.forEach { worker ->
                compose.runOnIdle { model.cancelWorker(worker.id) }
                ready { model.workspace.workers.none { it.id == worker.id && it.active } }
            }
        // A deliberately closed connector remains in history, not the default shortcuts.
        model.book.sessions.filter { it.botId == "bot-1" && it.id != "s-4" }.map { it.id }.forEach { id ->
            compose.runOnIdle { model.deleteConversation(id) }
            ready { model.book.sessions.none { it.id == id } }
        }
        member("bot-1").assertIsDisplayed()
        compose.runOnIdle {
            model.closeSessionTab(pendingDraft)
            model.openChat("bot-1")
        }
        ready { model.selection.bot == "bot-1" && model.activeSessionDraft != null }
        assertNull(model.pendingNewChat("bot-1"))
        assertTrue(model.book.sessions.any { it.id == "s-4" })
        compose.openChatHistory()
        compose.onNodeWithText("Archived design").performScrollTo().assertIsDisplayed()
    }
}
