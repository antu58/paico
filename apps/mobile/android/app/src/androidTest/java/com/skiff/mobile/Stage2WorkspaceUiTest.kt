package com.skiff.mobile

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
    @get:Rule val compose = createAndroidComposeRule<MainActivity>()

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

    @Test fun independentMembersRecentSessionsDetailsAndProjectRelation() {
        val model = openPreview()
        compose.onNodeWithText("To-do").assertDoesNotExist()
        compose.onAllNodesWithText("Project lead").onFirst().assertIsDisplayed()
        compose.onAllNodesWithText("Plans work and reviews delivery").onFirst().assertIsDisplayed()
        compose.onAllNodesWithContentDescription("Expand conversations").onFirst().performClick()
        compose.onNodeWithText("Mobile planning").assertExists()
        compose.onNodeWithText("Archived design").assertDoesNotExist()
        compose.onNodeWithText("Requirements review").performClick()
        ready(model) { model.selection.conversation == "s-2" }
        compose.onNodeWithText("Decision").performTextReplacement("Proceed with development")
        compose.runOnIdle {
            androidx.core.view.WindowCompat.getInsetsController(compose.activity.window, compose.activity.window.decorView)
                .hide(androidx.core.view.WindowInsetsCompat.Type.ime())
        }
        compose.onNodeWithText("Confirm decision").assertIsEnabled().performClick()
        try {
            ready(model) { model.workspace.items.single { it.id == "i-1" }.status == "done" &&
                !model.book.sessions.single { it.id == "s-2" }.needsYou }
        } catch (failure: Exception) {
            compose.onRoot().printToLog("Stage2DecisionHierarchy")
            compose.runOnIdle {
                android.util.Log.e("Stage2DecisionHierarchy", "item=${model.workspace.items.single { it.id == "i-1" }} session=${model.book.sessions.single { it.id == "s-2" }.needsYou} error=${model.error}")
            }
            throw failure
        }
        compose.openChatMemberDetails()
        compose.onNodeWithTag("member-details").assertIsDisplayed()
        compose.onNodeWithText("Conversations").assertIsSelected()
        compose.onNodeWithText("Archived design").performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Info").performClick()
        compose.onNodeWithTag("add-member-skills").performScrollTo().assertExists()
        compose.onNodeWithText("MEMORY.md").assertDoesNotExist()
        compose.onNodeWithText("SOUL.md").assertDoesNotExist()
        compose.onNodeWithText("Owns delivery planning").performScrollTo().assertIsDisplayed()
        compose.closeChatMemberDetails()
        compose.runOnIdle { model.openChat("bot-2", "s-5") }
        ready(model) { model.selection.conversation == "s-5" }
        compose.onNodeWithText("Link existing project").assertIsDisplayed().performClick()
        ready(model) { model.workspace.bots.single { it.id == "bot-2" }.project_relations.any { it.code == "P-002" } }
        compose.onNode(hasText("Link existing project") and hasClickAction()).assertDoesNotExist()
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
    }

    @Test fun createMemberUsesDescriptionAndOpensNewConversation() {
        val model = openPreview()
        compose.onNodeWithContentDescription("New Pai").performClick()
        compose.onNodeWithText("Describe the Pai you want to create", substring = true).performTextInput("Documentation assistant")
        captureUxScreenshot("new-pai-en-dark")
        compose.onNodeWithText("Create").performClick()
        ready(model) { model.workspace.bots.any { it.name == "Documentation assistant" } }
        compose.runOnIdle {
            val member = model.workspace.bots.single { it.name == "Documentation assistant" }
            assertEquals(member.id, model.selection.bot)
            assertEquals(member.id, model.activeSessionDraft!!.key.botId)
            assertTrue(model.book.sessions.none { it.botId == member.id })
            assertFalse(member.protected)
            assertTrue(member.project_relations.isEmpty())
        }
        compose.onNodeWithText("Start a conversation").assertIsDisplayed()
    }

    @Test fun mixedGridGroupDrilldownAndEditableSharedInformation() {
        val model = openPreview()
        compose.runOnIdle { model.page = Page.Projects }
        compose.onNodeWithText("P-002").assertIsDisplayed()
        compose.onNodeWithText("PG-001").assertIsDisplayed()
        compose.onNodeWithText("P-003").assertDoesNotExist()
        compose.onNodeWithText("PG-001").performClick()
        compose.onNodeWithText("P-003").performScrollTo().performClick()
        compose.onNodeWithText("P-003").assertIsDisplayed()
        compose.onNodeWithTag("project-info-tab").performClick()
        compose.onNodeWithText("Link Pais").performScrollTo().assertIsDisplayed()
        captureUxScreenshot("project-link-pais-en-dark")
        compose.onNodeWithText("Edit shared information").performScrollTo().performClick()
        compose.onNode(hasText("Shared information") and hasSetTextAction()).performTextReplacement("# Shared reference\n- Test note")
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.projects.single { it.id == "p-1" }.context_note.contains("Test note") }
        compose.onAllNodesWithText("Shared reference", substring = true).onFirst().performScrollTo().assertIsDisplayed()
        compose.onNodeWithText("Owns delivery planning").performScrollTo().assertIsDisplayed()
        compose.onAllNodesWithContentDescription("Manage relationship").onFirst().performScrollTo().performClick()
        compose.onNodeWithText("Edit relationship").performClick()
        compose.onNodeWithText("Relationship description").performTextReplacement("Updated responsibility")
        compose.onNodeWithText("Save").performClick()
        ready(model) { model.workspace.projects.single { it.id == "p-1" }.members.any { it.relation_description == "Updated responsibility" } }
        assertEquals("P-003", model.workspace.projects.single { it.id == "p-1" }.code)
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
    }

    @Test fun pickerMenuAttachmentOnlySendImagePreviewCancelAndDeleteReleaseSpace() {
        val model = openPreview()
        val baseline = model.workspace.nodes.single { it.isCloud }.storage_used_bytes!!
        compose.runOnIdle { model.openNewConversation("bot-3") }
        ready(model) { model.selection.bot == "bot-3" && model.selection.conversation.isNotBlank() }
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
                model.workspace.nodes.single { it.isCloud }.storage_used_bytes == baseline + jpeg.length() + note.length() }
            compose.onNodeWithContentDescription("Send").assertIsEnabled().performClick()
            ready(model) { model.book.sessions.single { it.id == session }.messages.any { it.attachments.isNotEmpty() } }
            compose.onNodeWithContentDescription("Preview image photo.png").assertIsDisplayed().performClick()
            compose.onNodeWithContentDescription("Close image").assertIsDisplayed().performClick()
            compose.openChatMemberDetails()
            compose.onNodeWithTag("session-delete-$session").performScrollTo().performClick()
            compose.onNodeWithText("Conversation attachments will also be deleted, freeing cloud storage.", substring = true).assertIsDisplayed()
            compose.onNodeWithText("Delete").performClick()
            ready(model) { model.book.sessions.none { it.id == session } && model.workspace.nodes.single { it.isCloud }.storage_used_bytes == baseline + note.length() }
            assertTrue(model.drafts(session).isEmpty())
        } finally { folder.deleteRecursively() }
    }
}
