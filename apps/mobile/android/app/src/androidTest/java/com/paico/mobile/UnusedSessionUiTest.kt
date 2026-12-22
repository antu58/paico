package com.paico.mobile

import android.view.WindowInsets
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.content.FileProvider
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

@RunWith(AndroidJUnit4::class)
class UnusedSessionUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private fun open(endpoint: Endpoint): AppModel {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        ready(model) { model.preview }
        return model
    }

    private fun ready(model: AppModel, predicate: () -> Boolean = { true }) =
        compose.waitUntil(15_000) { !model.busy && predicate() }

    private fun plus(wide: Boolean) =
        if (wide) compose.onNodeWithTag("tablet-new-chat") else compose.onNodeWithContentDescription("New conversation")

    private fun shot(scene: String) {
        compose.runOnIdle { compose.activity.window.insetsController?.hide(WindowInsets.Type.ime()) }
        compose.waitUntil(5_000) {
            compose.activity.window.decorView.rootWindowInsets?.isVisible(WindowInsets.Type.ime()) != true
        }
        Thread.sleep(250)
        compose.waitForIdle()
        captureUxScreenshot("unused-$scene")
    }

    @Test fun exactIntentRecoveryAndExplicitRejections() {
        val preview = PreviewEndpoint(true)
        val reject = CompletableDeferred<Unit>()
        val released = CompletableDeferred<Unit>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.endsWith("/chat")) {
                    when (body?.str("message")) {
                        "setup" -> {
                            reject.await()
                            throw ApiFailure(409, json("code" to "CLOUD_AGENT_SETUP_REQUIRED"))
                        }
                        "conflict" -> throw ApiFailure(409, json("code" to "SESSION_ID_CONFLICT"))
                        "lost" -> {
                            preview.request(path, method, body)
                            throw java.net.SocketTimeoutException()
                        }
                        "cancel" -> throw kotlinx.coroutines.CancellationException()
                        "same" -> released.await()
                    }
                }
                return preview.request(path, method, body)
            }
        }
        val model = open(endpoint)
        compose.runOnIdle { model.openNewConversation("secretary") }
        ready(model) { model.activeSessionDraft != null }
        val original = model.selection
        fun send(input: String) {
            model.updateComposerText(model.selection, input)
            model.submitComposerText(model.selection, input, false)
        }
        compose.runOnIdle {
            send("setup")
            model.updateComposerText(original, "later")
            send("later")
            assertEquals(1, model.outbox.rows.size)
            reject.complete(Unit)
        }
        ready(model) { model.outbox.rows.isEmpty() }
        assertEquals("later", model.composerText(original))
        compose.runOnIdle { send("conflict") }
        ready(model) { model.outbox.rows.isEmpty() }
        assertEquals(original, model.selection)
        val next = model.selection
        assertEquals("conflict", model.composerText(next))
        compose.runOnIdle { model.clearError(); send("lost") }
        ready(model) { model.outbox.rows.isEmpty() && model.activeSessionDraft == null }
        assertEquals(1, model.book.sessions.single { it.id == next.conversation }.messages.count { it.role == "user" })
        compose.runOnIdle { send("cancel") }
        ready(model) { model.outbox.rows.singleOrNull()?.failed == true }
        compose.runOnIdle { model.discardSend(model.outbox.rows.single().key) }
        compose.runOnIdle {
            assertTrue(model.outbox.rows.isEmpty())
            send("same")
            send("same")
            assertEquals(2, model.outbox.rows.map { it.key }.distinct().size)
            released.complete(Unit)
        }
        ready(model) { model.outbox.rows.isEmpty() && model.book.sessions.single { it.id == next.conversation }.messages.count { it.role == "user" } == 3 }
    }

    @Test fun optimisticSendFailureRetryAndTargetedRefresh() {
        val preview = PreviewEndpoint(true, cloudMode = CloudPreviewMode.Managed)
        val posts = mutableListOf<JsonObject>()
        val refreshes = mutableListOf<String>()
        var gate = CompletableDeferred<Unit>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.startsWith("/api/v1/cloud/agents?")) refreshes.add(path)
                if (path.endsWith("/chat")) {
                    posts.add(requireNotNull(body).deepCopy())
                    if (posts.size % 2 == 1) {
                        gate.await()
                        throw ApiFailure(409, json("code" to "PAI_HOST_OFFLINE"))
                    }
                    return preview.request(path, method, body).asJsonObject.apply { addProperty("queued", false) }
                }
                return preview.request(path, method, body)
            }
        }
        val model = open(endpoint)
        fun tag(id: String) = compose.onNodeWithTag(id)
        for (dark in listOf(false, true)) {
            gate = CompletableDeferred()
            val theme = if (dark) "dark" else "light"
            val message = if (dark) "Summarize this week’s project updates and list the remaining tasks." else "帮我整理本周的项目进展"
            compose.runOnIdle {
                model.changeAppearance(if (dark) Appearance.dark else Appearance.light)
                model.changeLanguage(if (dark) Language.en else Language.zh)
                model.openNewConversation("secretary")
            }
            ready(model) { model.activeSessionDraft != null }
            val target = model.selection
            compose.runOnIdle { model.updateComposerText(target, message) }
            tag("composer-send").performClick()
            ready(model) { model.outbox.rows.size == 1 }
            tag("local-sending").assertIsDisplayed()
            assertEquals("", model.composerText(target))
            shot("outbox-$theme-sending")
            gate.complete(Unit)
            ready(model) { model.outbox.rows.singleOrNull()?.failed == true }
            val icon = tag("local-failed").assertIsDisplayed().assertWidthIsEqualTo(48.dp).assertHeightIsEqualTo(48.dp)
                .fetchSemanticsNode().boundsInRoot
            val bubble = tag("message-local-" + model.outbox.rows.single().key).fetchSemanticsNode().boundsInRoot
            assertTrue(icon.right <= bubble.left && kotlin.math.abs(icon.center.y - bubble.center.y) <= 1f)
            tag("local-retry").assertDoesNotExist()
            val count = posts.size
            shot("outbox-$theme-failed")
            tag("local-failed").performClick()
            compose.onNodeWithText(if (dark) "This Pai’s device is offline. Resend when it’s online."
                else "派派所在的设备已离线，请在设备上线后重发。").assertIsDisplayed()
            shot("outbox-$theme-confirm")
            tag("local-cancel").performClick()
            compose.runOnIdle { model.setToolNetworkAvailable(false) }
            tag("local-failed").performClick()
            tag("local-retry").performClick()
            compose.runOnIdle {
                assertTrue(model.notificationCenter.toasts.any { it.isError && it.title.contains("网络未连接") })
                model.setToolNetworkAvailable(true)
            }
            ready(model) { model.notificationCenter.toasts.isEmpty() }
            tag("local-failed").performClick()
            assertEquals(count, posts.size)
            tag("local-retry").performClick()
            ready(model) { model.outbox.rows.isEmpty() && model.sessionDraft(target) == null }
            tag("local-failed").assertDoesNotExist()
            assertEquals(posts.last(), posts[posts.lastIndex - 1])
            assertEquals(1, model.book.sessions.single { it.id == target.conversation }.messages.count { it.role == "user" })
            shot("outbox-$theme-confirmed")
        }
        compose.runOnIdle { model.page = Page.Nodes }
        tag("node-row-cloud").performScrollTo().performClick()
        ready(model) { compose.onAllNodesWithTag("cloud-edit-oauth_google").fetchSemanticsNodes().isNotEmpty() }
        for (dark in listOf(true, false)) {
            compose.runOnIdle {
                model.changeAppearance(if (dark) Appearance.dark else Appearance.light)
                model.changeLanguage(if (dark) Language.en else Language.zh)
            }
            tag("cloud-edit-oauth_google").performScrollTo().performClick()
            ready(model) { compose.onAllNodesWithTag("cloud-model-oauth_google-gemini-pro").fetchSemanticsNodes().isNotEmpty() }
            assertEquals("/api/v1/cloud/agents?account_id=oauth_google", refreshes.last())
            shot("outbox-cloud-$dark")
            tag("cloud-close").performClick()
        }
        assertEquals(2, refreshes.size)
    }

    @Test fun draftPreviewAppearsInRowsOnly() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "phone")
        val model = open(PreviewEndpoint(true))
        for (language in listOf(Language.en, Language.zh)) for (appearance in listOf(Appearance.dark, Appearance.light)) {
            val zh = language == Language.zh
            val label = if (zh) "草稿" else "Draft"
            val text = if (zh) "帮我把移动端 Toast 高度统一下，再对比两种主题下的显示效果" else "Align mobile toast position across devices and compare both themes"
            val scene = "preview-${language.name}-${appearance.name}"
            compose.runOnIdle {
                model.changeLanguage(language)
                model.changeAppearance(appearance)
                model.openChat("bot-1", "s-1")
            }
            ready(model) { model.viewedConversation == "s-1" }
            val input = compose.onNodeWithTag("composer-input")
            input.performTextReplacement(text)
            compose.onNodeWithText(label).assertDoesNotExist()
            shot("$scene-chat")
            compose.openChatMemberDetails(if (zh) "详情" else "Details")
            compose.onNodeWithText("[$label] $text").assertIsDisplayed()
            shot("$scene-history")
            compose.closeChatMemberDetails(if (zh) "收起" else "Close")
            compose.onNodeWithContentDescription(if (zh) "返回列表" else "Back to list").performClick()
            compose.onNodeWithText(label).assertDoesNotExist()
            val row = compose.onNodeWithText("[$label] $text")
            row.assertIsDisplayed()
            shot("$scene-list")
            row.performClick()
            input.performTextClearance()
            compose.openChatMemberDetails(if (zh) "详情" else "Details")
            compose.onAllNodesWithText("[$label]", substring = true).assertCountEquals(0)
            compose.closeChatMemberDetails(if (zh) "收起" else "Close")
        }
    }

    @Test fun blankComposerNeverResumesAndOldHistoryIsTheDefault() {
        val model = open(PreviewEndpoint(true))
        compose.runOnIdle {
            model.closeSessionTab(Selection("bot-2", "s-5"))
            model.openChat("bot-2")
        }
        ready(model) { model.selection == Selection("bot-2", "s-schedule-1") }
        assertNull(model.activeSessionDraft)
        compose.runOnIdle { model.openNewConversation("bot-2") }
        val blank = model.selection
        val marker = if (InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
            hasTestTag("member-row-bot-2") and hasText("Draft") else hasText("Draft")
        val input = compose.onNodeWithTag("composer-input")
        input.performTextReplacement("   ")
        compose.onAllNodes(marker).assertCountEquals(0)
        assertNull(model.resumableChat("bot-2"))
        shot("blank-dark")
        compose.runOnIdle { model.selectBot("bot-1"); model.selectBot("bot-2") }
        assertNull(model.sessionDraft(blank))
        assertEquals("s-schedule-1", model.selection.conversation)
        compose.runOnIdle { model.changeAppearance(Appearance.light); model.addConversation() }
        val draft = model.selection
        input.performTextReplacement("x")
        assertEquals(draft, model.resumableChat("bot-2"))
        compose.onAllNodes(marker).assertCountEquals(0)
        compose.openChatMemberDetails()
        compose.onNode(hasText("[Draft] x") and hasAnyAncestor(hasTestTag("member-details"))).assertIsDisplayed()
        compose.closeChatMemberDetails()
        shot("typed-light")
        compose.runOnIdle { model.selectBot("bot-1"); model.selectBot("bot-2") }
        assertEquals(draft, model.selection)
        input.performTextClearance()
        compose.onAllNodes(marker).assertCountEquals(0)
        assertNull(model.resumableChat("bot-2"))
    }

    @Test fun allEntrancesReuseLocalDraftAndFirstSendPromotesThenQueues() {
        val preview = PreviewEndpoint(true, chatDelayMillis = 120_000)
        val model = open(preview)
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val input = compose.onNodeWithTag("composer-input")
        val history = model.book.sessions.map { it.id }.toSet()
        compose.runOnIdle { model.openNewConversation("secretary") }
        compose.onNodeWithTag("chat-composer").assertExists()
        assertNull(model.resumableChat("secretary"))
        ready(model) { model.activeSessionDraft != null }
        val first = model.selection
        assertTrue(first.conversation.matches(Regex("[0-9a-f]{32}")))
        repeat(3) { plus(wide).performClick() }
        assertEquals(first, model.selection)
        input.performTextInput("draft-only marker 226")
        assertEquals("draft-only marker 226", model.composerText(first))
        assertEquals(history, model.book.sessions.map { it.id }.toSet())
        assertFalse(model.sessionShelf.reopened.contains(first.conversation))
        assertEquals("", model.viewedConversation)
        val repo = Repository(preview, "test")
        runBlocking {
            assertTrue(runCatching { repo.conversationHistory(first.conversation) }.isFailure)
            assertTrue(repo.search(SearchOptions("draft-only marker 226")).hits(SearchScope.All).isEmpty())
        }
        compose.openChatMemberDetails()
        compose.onNode(hasText("[Draft] draft-only marker 226") and hasAnyAncestor(hasTestTag("member-details"))).assertIsDisplayed()
        compose.onNodeWithTag("session-delete-${first.conversation}").assertDoesNotExist()
        compose.closeChatMemberDetails()
        if (!wide) compose.onNodeWithContentDescription("Back to list").performClick()
        val localRow = compose.onNodeWithTag("conversation-row-${first.conversation}")
        localRow.assertTextContains("[Draft] draft-only marker 226").performClick()
        input.assertTextContains("draft-only marker 226")
        fun member(id: String) {
            if (!wide) compose.onNodeWithContentDescription("Back to list").performClick()
            compose.onNodeWithTag("member-list").performScrollToNode(hasTestTag("compose-$id"))
            compose.onNodeWithTag("compose-$id").performClick()
        }
        // The sidebar new-chat entry and phone/tablet top entry must use a second,
        // per-Pai draft, never change the first one's text or history.
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        ready(model) { model.viewedConversation == "s-1" }
        if (!wide) compose.onNodeWithContentDescription("Back to list").performClick()
        compose.onNodeWithTag("member-list").performScrollToNode(hasTestTag("compose-bot-1"))
        compose.onNodeWithTag("compose-bot-1").performClick()
        ready(model) { model.activeSessionDraft?.key?.botId == "bot-1" }
        val second = model.selection
        input.performTextInput("second draft")
        compose.runOnIdle {
            model.openChat("bot-1", "s-1")
            model.updateComposerText(model.selection, "  history\ntext  ")
            model.openChat("secretary")
            model.openChat("bot-1")
        }
        ready(model) { model.selection == second }
        input.assertTextContains("second draft")
        for (page in listOf(Page.Projects, Page.Nodes, Page.Search, Page.Me)) {
            compose.runOnIdle { model.page = page }
            compose.runOnIdle { model.page = Page.Bots }
            input.assertTextContains("second draft")
        }
        assertEquals("  history\ntext  ", model.composerText(Selection("bot-1", "s-1")))
        repeat(2) { plus(wide).performClick() }
        assertEquals(second, model.selection)
        if (wide) {
            compose.onNodeWithTag("session-tab-${first.conversation}").assertDoesNotExist()
            compose.onNodeWithTag("session-tab-${second.conversation}").assertIsSelected()
        }
        member("secretary")
        ready(model) { model.selection == first }
        input.assertTextContains("draft-only marker 226")
        member("bot-1")
        ready(model) { model.selection == second }
        input.assertTextContains("second draft")
        member("secretary")
        ready(model) { model.selection == first }
        if (wide) compose.onNodeWithTag("session-tab-${second.conversation}").assertDoesNotExist()
        for (language in listOf(Language.en, Language.zh)) for (appearance in listOf(Appearance.dark, Appearance.light)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            compose.onNodeWithTag("composer-model-status").assertDoesNotExist()
            if (wide) compose.onNodeWithTag("session-tab-${first.conversation}").assertIsSelected()
            shot("${language.name}-${appearance.name}-draft")
        }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        if (wide) {
            compose.onNodeWithTag("session-tab-close-${first.conversation}").performClick()
            compose.onNodeWithText("Close conversation?").assertDoesNotExist()
            compose.onNodeWithTag("chat-composer").assertDoesNotExist()
            plus(true).performClick()
            ready(model) { model.activeSessionDraft != null }
            assertNotEquals(first, model.selection)
            assertEquals("", model.composerText(model.selection))
        } else {
            member("secretary")
            ready(model) { model.selection == first }
            input.assertTextContains("draft-only marker 226")
        }
        val chosen = model.selection
        input.performTextReplacement("accepted first 226")
        compose.onNodeWithTag("composer-send").performClick()
        ready(model) { model.activeSessionDraft == null && model.viewedConversation == chosen.conversation &&
            model.book.sessions.any { it.id == chosen.conversation && it.messages.any { m -> m.text == "accepted first 226" } } }
        assertEquals(chosen, model.selection)
        assertEquals(history.size + 1, model.book.sessions.size)
        assertEquals("codex", model.book.sessions.single { it.id == chosen.conversation }.chatEngine)
        assertEquals("", model.composerText(chosen))
        compose.openChatMemberDetails()
        compose.onAllNodesWithText("[Draft] accepted first 226").assertCountEquals(0)
        compose.closeChatMemberDetails()
        ready(model) { model.book.sessions.any { it.id == chosen.conversation && it.activeTurnId != null } }
        input.performTextInput("queued second 226")
        compose.onNodeWithTag("composer-queue").assertIsEnabled().performClick()
        ready(model) { model.book.sessions.any { it.id == chosen.conversation &&
            it.messages.any { m -> m.text == "queued second 226" && m.status == "queued" } } }
        assertEquals(2, model.book.sessions.single { it.id == chosen.conversation }.messages.count { it.role == "user" })
        shot("promoted")
        compose.runOnIdle {
            model.closeSessionTab(second)
            model.selectBot("bot-1")
        }
        assertEquals(Selection("bot-1", "s-1"), model.selection)
        val historyTarget = model.selection
        assertEquals("  history\ntext  ", model.composerText(historyTarget))
        compose.runOnIdle { model.addConversation() }
        val fresh = model.selection
        assertNotEquals(second, fresh)
        assertNotNull(model.sessionDraft(fresh))
        compose.runOnIdle { model.logout() }
        ready(model) { !model.signedIn }
        assertNull(model.sessionDraft(fresh))
        assertEquals("", model.composerText(historyTarget))
        assertNull(model.activeSessionDraft)
    }

    @Test fun invalidPickerDoesNotCreateAndAttachmentPromotesOnceThenDisappears() {
        val preview = PreviewEndpoint(true)
        val posts = mutableListOf<Pair<String, JsonObject>>()
        val admitted = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val attachmentAdmitted = CompletableDeferred<Unit>()
        val releaseAttachment = CompletableDeferred<Unit>()
        var reject = false
        var hold = false
        var priorVisible = emptySet<String>()
        var cursor = 0
        var hidAttachmentByDelta = false
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.startsWith("/api/v1/workspace/delta?") || path.substringBefore('?') == "/api/v1/workspace") {
                    val snapshot = preview.request("/api/v1/workspace", "GET", null).asJsonObject
                    val visible = snapshot.rows("sessions").map { it.str("id") }.toSet()
                    snapshot.addProperty("cursor", "fixture-${++cursor}")
                    if (path.contains("/delta?")) {
                        val removed = priorVisible - visible
                        if (removed.isNotEmpty()) hidAttachmentByDelta = true
                        snapshot.add("session_ids", gson.toJsonTree(priorVisible + visible))
                    }
                    priorVisible = visible
                    return snapshot
                }
                if (method == "POST" && (path.endsWith("/sessions") || path.endsWith("/chat"))) {
                    posts.add(path to requireNotNull(body).deepCopy())
                }
                if (path.endsWith("/chat") && reject) {
                    reject = false
                    throw ApiFailure(503, json("code" to "CHAT_ENGINE_UNAVAILABLE"))
                }
                if (method == "POST" && path.endsWith("/sessions") && attachmentAdmitted.complete(Unit)) {
                    releaseAttachment.await()
                }
                val result = preview.request(path, method, body)
                if (path.endsWith("/chat") && hold) {
                    admitted.complete(Unit)
                    release.await()
                }
                return result
            }
        }
        val model = open(endpoint)
        compose.runOnIdle { model.openNewConversation("secretary") }
        ready(model) { model.activeSessionDraft != null }
        val selected = model.selection
        compose.onNodeWithContentDescription("Add attachments").performClick()
        compose.onNodeWithText("Files").assertIsDisplayed()
        androidx.test.espresso.Espresso.pressBack()
        assertTrue(posts.isEmpty())
        val root = File(model.storage.attachments, "unused-session-ui").apply { mkdirs() }
        val empty = File(root, "empty.txt").apply { writeText("") }
        val valid = File(root, "valid.png").apply {
            writeBytes(android.util.Base64.decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jbc0AAAAASUVORK5CYII=", android.util.Base64.DEFAULT))
        }
        fun uri(file: File) = FileProvider.getUriForFile(compose.activity, compose.activity.packageName + ".attachments", file)
        try {
            compose.runOnIdle { model.addAttachments(listOf(uri(empty))) }
            ready(model) { model.uploadError(selected.conversation) != null }
            assertTrue(posts.isEmpty())
            assertEquals(selected, model.selection)
            assertFalse(model.book.sessions.any { it.id == selected.conversation })
            compose.runOnIdle { model.clearError(); model.updateComposerText(selected, "retained text") }
            compose.runOnIdle { model.addAttachments(listOf(uri(valid))) }
            compose.waitUntil(10_000) { attachmentAdmitted.isCompleted }
            compose.runOnIdle { model.addAttachments(listOf(uri(valid))) }
            releaseAttachment.complete(Unit)
            ready(model) { model.error != null || (model.activeSessionDraft == null && model.drafts(selected.conversation).singleOrNull()?.attachment != null) }
            assertNull("Valid attachment upload failed: ${model.error?.stackTraceToString()}", model.error)
            assertEquals(1, posts.count { it.first.endsWith("/sessions") })
            assertEquals(selected.conversation, posts.single().second.str("session_id"))
            assertEquals("retained text", model.composerText(selected))
            compose.runOnIdle { model.openChat("bot-1"); model.selectBot("secretary"); model.addConversation() }
            assertEquals(selected, model.selection)
            // Removing the final unbound attachment hides the used row again.
            compose.onNodeWithContentDescription("Remove attachment valid.png").performClick()
            ready(model) { model.book.sessions.none { it.id == selected.conversation } && model.activeSessionDraft != null }
            assertFalse(model.sessionShelf.reopened.contains(selected.conversation))
            assertTrue(hidAttachmentByDelta)
            assertEquals("retained text", model.composerText(model.selection))
            val retry = model.selection
            val retryKey = model.activeSessionDraft!!.clientMessageId
            compose.runOnIdle { reject = true }
            compose.onNodeWithTag("composer-send").performClick()
            ready(model) { model.outbox.rows.singleOrNull()?.failed == true && model.activeSessionDraft?.submitting == false }
            assertEquals(retry, model.selection)
            assertEquals("", model.composerText(retry))
            assertEquals("retained text", model.outbox.rows.single().text)
            assertEquals(retryKey, model.outbox.rows.single().key)
            val failed = posts.last().second
            assertEquals(retry.conversation, failed.str("new_session_id"))
            assertFalse(failed.has("session_id"))
            compose.runOnIdle { model.clearError(); hold = true }
            compose.onNodeWithTag("local-failed").performClick()
            compose.onNodeWithTag("local-retry").performClick()
            compose.waitUntil(10_000) { admitted.isCompleted }
            assertTrue(model.activeSessionDraft!!.submitting)
            compose.runOnIdle { model.openNewConversation("secretary"); model.openChat("bot-1", "s-1") }
            ready(model) { model.viewedConversation == "s-1" }
            // A workspace projection can arrive before the delayed receipt.
            compose.runOnIdle { model.refresh() }
            ready(model) { model.book.sessions.any { it.id == retry.conversation } }
            assertNull(model.sessionDraft(retry))
            assertEquals(Selection("bot-1", "s-1"), model.selection)
            compose.runOnIdle { hold = false; release.complete(Unit) }
            compose.waitForIdle()
            assertEquals(Selection("bot-1", "s-1"), model.selection)
            assertEquals(failed.str("client_message_id"), posts.last().second.str("client_message_id"))

            // An uploaded draft must send over the normal session_id route.
            compose.runOnIdle { model.openNewConversation("secretary") }
            val attached = model.selection
            compose.runOnIdle { model.addAttachments(listOf(uri(valid))) }
            ready(model) { model.activeSessionDraft == null && model.drafts(attached.conversation).singleOrNull()?.attachment != null }
            assertEquals(attached, model.pendingNewChat(attached.bot))
            compose.onNodeWithTag("composer-send").performClick()
            ready(model) { model.book.sessions.any { it.id == attached.conversation && it.messages.any { m -> m.attachments.isNotEmpty() } } }
            assertEquals(attached.conversation, posts.last().second.str("session_id"))
            assertFalse(posts.last().second.has("new_session_id"))

            compose.runOnIdle { model.createMember("Unused session fixture") }
            ready(model) { model.workspace.bots.any { it.name == "Unused session fixture" } }
            val created = model.workspace.bots.single { it.name == "Unused session fixture" }
            compose.runOnIdle { model.openNewConversation(created.id) }
            ready(model) { model.activeSessionDraft?.key?.botId == created.id }
            val fresh = model.selection
            assertFalse(model.book.sessions.any { it.botId == fresh.bot })
            compose.runOnIdle { model.deleteBot(fresh.bot) }
            ready(model) { model.workspace.bots.none { it.id == fresh.bot } }
            assertNull(model.sessionDraft(fresh))
        } finally {
            releaseAttachment.complete(Unit)
            release.complete(Unit)
            root.deleteRecursively()
        }
    }
}
