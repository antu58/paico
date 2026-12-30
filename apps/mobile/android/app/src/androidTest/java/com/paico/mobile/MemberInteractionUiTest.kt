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
        ready { model.memberShortcuts("bot-1").size == 4 && model.memberShortcuts("bot-2").isNotEmpty() }
        val initial = model.selection

        member("secretary").assertTextContains("Ella")
        verifyHeading("secretary")
        verifyHeading("bot-1")
        compose.onNodeWithTag("compose-bot-1").assertDoesNotExist()
        compose.onAllNodes(hasAnyAncestor(hasTestTag("member-list")) and
            (hasText("ⓘ") or hasContentDescription("Pai Details:", substring = true)),
            useUnmergedTree = true).assertCountEquals(0)
        verifyHeading("bot-2")
        reveal(hasText("Delivery review")).assertIsDisplayed()
        reveal(hasText("Review in progress")).assertIsDisplayed()
        assertEquals(initial, model.selection)
        captureUxScreenshot("members-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        compose.waitForIdle()
        captureUxScreenshot("members-light")

        // Topic shortcuts are capped at four. Connector sessions stay out of the list.
        compose.onNodeWithTag("conversation-row-s-1").assertDoesNotExist()
        reveal(hasTestTag("conversation-row-s-3")).performClick()
        ready { model.selection == Selection("bot-1", "s-3") }
        compose.onNodeWithTag("composer-input").assertIsNotFocused()
        compose.openChatHistory()
        compose.onNodeWithText("Topics").assertIsSelected()
        compose.onNodeWithTag("topic-add").assertIsDisplayed()
        assertEquals(Selection("bot-1", "s-3"), model.selection)
        compose.onNodeWithText("Info").performClick()
        compose.onNodeWithTag("add-member-skills").performScrollTo().assertIsDisplayed()
        captureUxScreenshot("details-light")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        compose.waitForIdle()
        captureUxScreenshot("details-dark")
        compose.closeChatMemberDetails()

        // Opening a Pai always selects Main. Only the explicit + creates a topic.
        backToList()
        member("bot-1").performClick()
        ready { model.selection.conversation == "preview-main-bot-1" }
        val prior = model.book.sessions.map { it.id }.toSet()
        compose.openChatHistory()
        compose.onNodeWithTag("topic-add").performClick()
        compose.onNodeWithTag("topic-title").performTextReplacement("Layout review")
        compose.onNodeWithTag("topic-confirm").performClick()
        ready { model.selection.bot == "bot-1" && model.selection.conversation !in prior }
        if (compose.onAllNodesWithTag("member-details").fetchSemanticsNodes().isNotEmpty()) compose.closeChatMemberDetails()
        val topic = model.selection
        compose.onNodeWithTag("composer-input").performClick().performTextInput("draft marker")
        compose.onNodeWithTag("composer-input").assertTextContains("draft marker")
        compose.waitForChatKeyboard()
        captureUxScreenshot("topic-draft")
        backToList()
        member("secretary").performClick()
        ready { model.selection.conversation == "preview-main-secretary" }
        assertTrue(model.memberShortcuts("secretary").isEmpty())
        backToList()
        member("bot-1").performClick()
        ready { model.selection.conversation == "preview-main-bot-1" }
        compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-${topic.conversation}"))
        compose.onNodeWithTag("session-tab-${topic.conversation}").performClick()
        ready { model.selection == topic }
        compose.onNodeWithTag("composer-input").assertTextContains("draft marker")
        backToList()

        // Settle only the selected worker sessions before deleting those topics.
        val runs = model.workspace.workers.filter { it.bot_id == "bot-1" && it.active }.groupBy { it.session_id }
        assertEquals(2, runs.size)
        for ((id, workers) in runs) {
            val session = requireNotNull(id)
            compose.runOnIdle { model.openChat("bot-1", session) }
            ready { model.viewedConversation == session }
            compose.runOnIdle { model.cancelWorkers(session, workers.map { it.stop_id ?: it.id }) }
            ready { model.workspace.workers.none { it.session_id == session && it.active } }
            compose.runOnIdle { model.deleteConversation(session) }
            ready { model.book.sessions.none { it.id == session } }
        }
        compose.runOnIdle { model.openChat("bot-1") }
        ready { model.selection.conversation == "preview-main-bot-1" }
        assertTrue(model.book.sessions.any { it.id == "s-4" })
        assertTrue(model.book.sessions.any { it.id == topic.conversation })
    }
}
