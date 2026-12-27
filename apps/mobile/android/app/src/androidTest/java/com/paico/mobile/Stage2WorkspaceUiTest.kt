package com.paico.mobile

import android.graphics.Bitmap
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.content.FileProvider
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.util.UUID

@RunWith(AndroidJUnit4::class)
class Stage2WorkspaceUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private fun openPreview(): AppModel {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.signedIn && !model.busy && model.preview }
        return model
    }
    private fun ready(model: AppModel, predicate: () -> Boolean = { true }) {
        compose.waitUntil(10_000) { !model.busy && predicate() }
    }

    @Test fun independentMembersRecentSessionsAndDetails() {
        val model = openPreview()
        compose.onNodeWithText("To-do").assertDoesNotExist()
        compose.onAllNodesWithText("Coordinator").onFirst().assertIsDisplayed()
        compose.onNodeWithTag("member-row-bot-1").assertHasClickAction()
        compose.onNodeWithContentDescription("Expand conversations").assertDoesNotExist()
        compose.onNodeWithTag("member-list").performScrollToNode(hasText("Requirements review"))
        compose.onNodeWithText("Archived design").assertDoesNotExist()
        compose.onNodeWithText("Requirements review").performClick()
        ready(model) { model.selection.conversation == "s-2" }
        compose.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("message-body-m-3"))).performTextReplacement("Proceed with development")
        compose.runOnIdle {
            androidx.core.view.WindowCompat.getInsetsController(compose.activity.window, compose.activity.window.decorView)
                .hide(androidx.core.view.WindowInsetsCompat.Type.ime())
        }
        compose.onNode(hasText("Confirm") and !isToggleable()).assertIsEnabled().performClick()
        ready(model) {
            val chat = model.book.sessions.single { it.id == "s-2" }
            chat.messages.first().card_status == "confirmed" && !chat.needsYou
        }
        compose.openChatHistory()
        compose.onNodeWithTag("member-details").assertIsDisplayed()
        compose.onNodeWithText("Chat history").assertIsSelected()
        compose.onNode(hasText("Mobile planning") and hasAnyAncestor(hasTestTag("member-details"))).performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Archived design").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Info").performClick()
        compose.onNodeWithTag("member-profile-summary").assertTextEquals("Plans work and reviews delivery").assertIsDisplayed()
        compose.onNodeWithTag("add-member-skills").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("MEMORY.md").assertDoesNotExist()
        compose.onNodeWithText("SOUL.md").assertDoesNotExist()
        compose.closeChatMemberDetails()
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
    }

    @Test fun createMemberUsesDescriptionAndOpensNewConversation() {
        val model = openPreview()
        compose.onNodeWithContentDescription("New Pai").performClick()
        compose.onNodeWithTag("pai-name").performTextInput("Documentation assistant")
        compose.onNodeWithTag("pai-purpose").performTextInput("Review documentation")
        captureUxScreenshot("new-pai-en-dark")
        compose.onNodeWithText("Create").performClick()
        ready(model) { model.workspace.bots.any { it.name == "Documentation assistant" } }
        compose.runOnIdle {
            val member = model.workspace.bots.single { it.name == "Documentation assistant" }
            assertEquals(member.id, model.selection.bot)
            assertEquals(member.id, model.activeSessionDraft!!.key.botId)
            assertTrue(model.book.sessions.none { it.botId == member.id })
            assertFalse(member.protected)
            assertTrue(model.workspace.tasks.none { it.bot_id == member.id })
        }
        compose.onNodeWithText("Start a conversation").assertIsDisplayed()
    }

    @Test fun detailsShowOnlyTheSelectedTaskInASharedConversation() {
        val model = openPreview()
        compose.runOnIdle { model.page = Page.Tasks }
        compose.onNodeWithTag("structured-task-link-task-preview-release").performClick()
        compose.onNodeWithTag("task-detail").assertIsDisplayed()
        compose.onNodeWithTag("task-timeline").assertIsDisplayed()
        assertEquals("T-001", model.taskDetail?.code)
        assertEquals("session-workspace-stage2", model.taskDetail?.session_id)
        assertTrue(model.workspace.tasks.count { it.session_id == model.taskDetail?.session_id } > 1)
        captureUxScreenshot("task-details-en-dark")
    }

    @Test fun pickerMenuAttachmentOnlySendImagePreviewCancelAndDeleteReleaseSpace() {
        val model = openPreview()
        compose.runOnIdle { model.openChat("bot-3", "s-audit-markdown") }
        ready(model) { model.selection.bot == "bot-3" && model.selection.conversation == "s-audit-markdown" }
        compose.onNodeWithContentDescription("Add attachments").assertIsDisplayed().performClick()
        compose.onNodeWithText("Photo library").assertIsDisplayed()
        compose.onNodeWithText("Take photo").assertIsDisplayed()
        compose.onNodeWithText("Files").assertIsDisplayed()
        // Exercise the same result-handling path with real Android content URIs.
        // This avoids relying on a particular emulator's system picker layout.
        androidx.test.espresso.Espresso.pressBack()
        ready(model) { model.selection.conversation.isNotBlank() }
        val session = model.selection.conversation
        compose.onNodeWithContentDescription("Add attachments").assertIsDisplayed()
        val folder = File(model.storage.attachments, "stage2-test-${UUID.randomUUID()}").apply { mkdirs() }
        val jpeg = File(folder, "photo.png")
        Bitmap.createBitmap(48, 32, Bitmap.Config.ARGB_8888).apply {
            eraseColor(android.graphics.Color.rgb(90, 115, 215))
            jpeg.outputStream().use { compress(Bitmap.CompressFormat.PNG, 100, it) }
            recycle()
        }
        val note = File(folder, "note.txt").apply { writeText("Fixture note") }
        fun uri(file: File) = FileProvider.getUriForFile(compose.activity, compose.activity.packageName + ".attachments", file)
        try {
            compose.runOnIdle { model.addAttachments(listOf(uri(note), uri(jpeg))) }
            ready(model) { model.drafts(session).size == 2 && model.drafts(session).all { it.attachment != null || it.deviceFile != null } }
            assertEquals(listOf("note.txt", "photo.png"), model.drafts(session).map { it.filename })
            compose.onNodeWithContentDescription("Remove attachment photo.png").assertIsDisplayed()
            try {
                compose.onNodeWithContentDescription("Remove attachment note.txt").assertIsDisplayed().performClick()
            } catch (failure: AssertionError) {
                compose.onRoot().printToLog("Stage2AttachmentHierarchy")
                throw failure
            }
            ready(model) { model.drafts(session).singleOrNull()?.attachment?.kind == "image" &&
                model.drafts(session).single().attachment?.size_bytes == jpeg.length() }
            compose.onNodeWithContentDescription("Send").assertIsEnabled().performClick()
            ready(model) { model.book.sessions.single { it.id == session }.messages.any { it.attachments.isNotEmpty() } }
            compose.onNodeWithContentDescription("Preview image photo.png").assertIsDisplayed().performClick()
            compose.onNodeWithContentDescription("Close image").assertIsDisplayed().performClick()
            for (batch in 1..2) {
                val photos = (1..3).map { jpeg.copyTo(File(folder, "batch-$batch-$it.png")) }
                compose.runOnIdle { model.addAttachments(photos.map(::uri)) }
                ready(model) { model.drafts(session).size == 3 && model.drafts(session).all { it.attachment != null } }
                compose.onNodeWithText(photos[1].name).assertDoesNotExist()
                captureUxScreenshot("draft-$batch")
                compose.onNodeWithContentDescription("Remove attachment " + photos[1].name).performClick()
                ready(model) { model.drafts(session).size == 2 }
                compose.onNodeWithContentDescription("Send").assertIsEnabled().performClick()
                ready(model) { model.book.sessions.single { it.id == session }.messages.count { it.attachments.size == 2 } == batch }
                compose.onNodeWithTag("chat-history").performTouchInput { swipeUp() }
                compose.onNodeWithContentDescription("Preview image " + photos.last().name).assertIsDisplayed()
                captureUxScreenshot("sent-$batch")
            }
            // Topic menus now archive. Exercise attachment cleanup through the preview repository.
            compose.runOnIdle { model.deleteConversation(session) }
            ready(model) { model.book.sessions.none { it.id == session } }
            assertTrue(model.drafts(session).isEmpty())
        } finally { folder.deleteRecursively() }
    }
}
