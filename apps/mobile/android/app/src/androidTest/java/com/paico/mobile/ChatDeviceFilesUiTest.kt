package com.paico.mobile

import android.graphics.Bitmap
import android.graphics.Color
import android.view.WindowInsets
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.content.FileProvider
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

@RunWith(AndroidJUnit4::class)
class ChatDeviceFilesUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun longPaste() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(PreviewEndpoint(true, chatDelayMillis = 50)) } }
        compose.waitUntil(10_000) { !model.busy && model.preview }
        compose.runOnIdle { model.openNewConversation("bot-3") }
        compose.waitUntil(10_000) { !model.busy && model.selection.bot == "bot-3" }
        val input = compose.onNodeWithTag("composer-input", useUnmergedTree = true)
        input.performClick()
        compose.runOnIdle {
            compose.activity.getSystemService(android.content.ClipboardManager::class.java)
                .setPrimaryClip(android.content.ClipData.newPlainText("test", "文".repeat(2001)))
        }
        input.performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.PasteText)
        compose.waitUntil(10_000) { !model.busy && model.drafts(model.selection.conversation).any { it.deviceFile != null } }
        val draft = model.drafts(model.selection.conversation).single()
        assertEquals(6003L, draft.sizeBytes)
        val preview = compose.onNodeWithTag("paste-preview", useUnmergedTree = true)
        captureUxScreenshot("long-card")
        preview.performClick()
        compose.onNodeWithText("Close").assertExists()
        captureUxScreenshot("long-preview")
        compose.onNodeWithText("Close").performClick()
        compose.onNodeWithContentDescription("Remove attachment " + draft.filename).performClick()
        preview.assertDoesNotExist()
        captureUxScreenshot("long-remove")
    }

    @Test fun englishLight() = verify(Language.en, Appearance.light)
    @Test fun chineseDark() = verify(Language.zh, Appearance.dark)

    private fun verify(language: Language, theme: Appearance) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val en = language == Language.en
        fun t(zh: String, eng: String) = if (en) eng else zh
        fun tag(name: String) = compose.onNodeWithTag(name, useUnmergedTree = true)
        fun ready(condition: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && condition() }
        fun screenshot(scene: String) {
            compose.runOnIdle { compose.activity.window.insetsController?.hide(WindowInsets.Type.ime()) }
            captureUxScreenshot("files391-${language.name}-${theme.name}-$scene")
        }
        fun openSettings() {
            if (wide) {
                tag("tablet-user-menu-trigger").performClick()
                tag("tablet-user-Settings").performClick()
            } else tag("nav-Me").performClick()
        }
        fun closeSettings() {
            if (wide) compose.onNodeWithContentDescription(t("关闭设置", "Close settings")).performClick()
        }
        assertEquals(EXPECTED_UI_TEST_APP_ID, compose.activity.packageName)
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(theme) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(PreviewEndpoint(en, chatDelayMillis = 50)) } }
        ready { model.preview }
        val folder = File(model.storage.attachments, "files391").apply { mkdirs() }
        val file = File(folder, "Brief.txt").apply { writeText("Offline fixture") }
        val png = File(folder, "Sample.png")
        Bitmap.createBitmap(32, 24, Bitmap.Config.ARGB_8888).apply {
            eraseColor(Color.rgb(94, 106, 210))
            png.outputStream().use { compress(Bitmap.CompressFormat.PNG, 100, it) }
            recycle()
        }
        fun add(vararg files: File) {
            val uris = files.map { FileProvider.getUriForFile(compose.activity, compose.activity.packageName + ".attachments", it) }
            // Inject real content URI results, independent of the emulator's documents UI.
            compose.runOnIdle { model.addAttachments(uris, model.captureUploadSelection()) }
        }
        fun openDraft(bot: String): String {
            compose.runOnIdle { model.openNewConversation(bot) }
            ready { model.selection.bot == bot && model.selection.conversation.isNotBlank() }
            return model.selection.conversation
        }
        try {
            openSettings()
            screenshot("settings")
            closeSettings()
            val offline = openDraft("bot-2")
            add(file)
            ready { model.uploadError(offline) != null }
            tag("chat-file-upload-error").assertTextContains(t("已离线", "is offline"), substring = true)
            assertTrue(model.drafts(offline).isEmpty())
            screenshot("offline")
            val draft = openDraft("bot-3")
            add(file)
            ready { model.drafts(draft).any { it.deviceFile?.path == "/Downloads/Brief.txt" } }
            compose.onNodeWithContentDescription(t("移除附件 Brief.txt", "Remove attachment Brief.txt")).performClick()
            assertTrue(model.drafts(draft).isEmpty())
            add(file, png)
            ready { model.drafts(draft).count { it.attachment != null || it.deviceFile != null } == 2 }
            screenshot("mixed-draft")
            tag("composer-send").assertIsEnabled().performClick()
            ready { model.book.sessions.any { row -> row.id == draft && row.messages.any { it.localFiles.isNotEmpty() && it.attachments.isNotEmpty() } } }
            val user = model.book.sessions.single { it.id == draft }.messages.single { it.role == "user" }
            assertEquals("/Downloads/Brief (1).txt", user.localFiles.single().path)
            assertEquals("Sample.png", user.attachments.single().filename)
            tag("chat-history").performScrollToKey(user.clientMessageId?.takeIf { it.isNotBlank() }?.let { "intent:$it:${user.quote?.message_id.orEmpty()}" } ?: user.id)
            tag("device-file-chip").assertIsDisplayed()
            screenshot("mixed-history")
        } finally { folder.deleteRecursively() }
    }
}
