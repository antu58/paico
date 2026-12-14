package com.skiff.mobile

import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import kotlin.math.abs

@RunWith(AndroidJUnit4::class)
class SessionTabsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun workspaceThemeComposerStates() {
        assertEquals(EXPECTED_UI_TEST_APP_ID, compose.activity.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val input = compose.onNodeWithTag("composer-input")
        val send = compose.onNodeWithTag("composer-send")
        val circle = compose.onNodeWithTag("composer-send-circle", useUnmergedTree = true)
        for ((appearance, palette) in listOf(Appearance.light to LinearLight, Appearance.dark to LinearDark)) {
            compose.runOnIdle {
                model.changeAppearance(appearance)
                model.openChat("bot-1", "s-1")
            }
            input.assertIsDisplayed()
            input.performTextClearance()
            send.assertIsNotEnabled()
            assertColor(circle, palette.composerSendDisabledBg)
            captureUxScreenshot("workspace-theme-${appearance.name}-empty")
            input.performClick().assertIsFocused()
            input.performTextInput("Status update for visual review")
            send.assertIsEnabled()
            assertColor(circle, palette.composerSendBg)
            captureUxScreenshot("workspace-theme-${appearance.name}-focused")
        }
    }

    @Test fun widePaiDetailsToggleUsesLocalizedAccessibilityLabels() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        val toggle = compose.onNodeWithTag("tablet-member-details")
        for ((language, appearance) in listOf(Language.en to Appearance.dark, Language.zh to Appearance.light)) {
            val english = language == Language.en
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            toggle.assertContentDescriptionEquals(if (english) "Show Pai Details" else "展开派派详情").performClick()
            toggle.assertContentDescriptionEquals(if (english) "Hide Pai Details" else "收起派派详情")
            compose.onNodeWithTag("member-details-sidebar").assertIsDisplayed()
            captureUxScreenshot("pai-details-${language.name}")
            toggle.performClick()
            compose.onNodeWithTag("member-details-sidebar").assertDoesNotExist()
        }
    }

    @Test fun tabletResizeKeepsConversationAndDraft() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val width = mutableStateOf(1200.dp)
        compose.runOnIdle {
            compose.activity.setContent {
                LinearTheme(dark = false) {
                    Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(model) }
                }
            }
        }
        org.junit.Assume.assumeTrue(compose.onAllNodesWithTag("rail-Bots").fetchSemanticsNodes().isNotEmpty())
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        val draft = "Compare the release notes. 保留这段未发送的草稿。"
        val input = compose.onNodeWithTag("composer-input")
        input.performTextReplacement(draft)
        compose.runOnIdle { width.value = 800.dp }
        compose.onNodeWithTag("tablet-member-details").performClick()
        compose.onNodeWithTag("member-list").assertDoesNotExist()
        compose.onNodeWithTag("chat-pane").assertWidthIsAtLeast(400.dp)
        compose.onNodeWithTag("member-details-sidebar").assertIsDisplayed()
        compose.onNodeWithTag("tablet-member-details").performClick()
        compose.onNodeWithTag("member-list").assertIsDisplayed()
        for (next in listOf(640.dp, 360.dp, 800.dp, 1200.dp)) {
            compose.runOnIdle { width.value = next }
            if (next < 768.dp) compose.onNodeWithTag("session-tab-bar").assertDoesNotExist()
            else compose.onNodeWithTag("session-tab-bar").assertIsDisplayed()
            input.assertIsDisplayed().assertTextContains(draft)
            compose.onNodeWithTag("composer-send").assertIsDisplayed().assertIsEnabled()
            compose.onNodeWithTag("chat-history").assertIsDisplayed()
            compose.runOnIdle { assertEquals("s-1", model.viewedConversation) }
        }
    }

    @Test fun ringRowsAndViewportSpecificSessionTabs() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        // Keep this layout fixture independent of other previews that add priority rows.
        // More than four priority sessions hide the ordinary read conversation being measured.
        val preview = PreviewEndpoint(english = true)
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                val result = preview.request(path, method, body)
                if (path == "/api/v1/workspace") {
                    val sessions = result.asJsonObject.getAsJsonArray("sessions")
                    val ids = setOf("s-1", "s-2", "s-3", "s-4", "s-5")
                    for (i in sessions.size() - 1 downTo 0) {
                        if (sessions[i].asJsonObject.str("id") !in ids) sessions.remove(i)
                    }
                }
                return result
            }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(fixture) } }
        fun screenshot(scene: String) {
            compose.waitForIdle()
            // Wait for real-device ink/ripple drawing on RenderThread to settle.
            Thread.sleep(350)
            captureUxScreenshot(scene)
        }
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && predicate() }
        ready { model.signedIn && model.preview }
        val wide = compose.onAllNodesWithTag("session-tab-bar").fetchSemanticsNodes().isNotEmpty()
        when (InstrumentationRegistry.getArguments().getString("viewport")) {
            "tablet" -> assertTrue("Tablet must display the tab bar", wide)
            "phone" -> assertFalse("Phone must never display the tab bar", wide)
        }
        val list = compose.onNodeWithTag("member-list")
        fun row(id: String) = hasTestTag("conversation-row-$id") and hasAnyAncestor(hasTestTag("member-list"))
        fun reveal(matcher: SemanticsMatcher) {
            list.performScrollToNode(matcher)
        }
        fun member(id: String) {
            reveal(hasTestTag("member-row-$id"))
            compose.onNodeWithTag("member-row-$id").performClick()
        }
        fun clickRow(id: String) {
            reveal(row(id))
            compose.onNode(row(id)).performClick()
            ready { model.selection.conversation == id }
        }
        fun ring(id: String) = compose.onNode(hasTestTag("session-ring-$id") and hasAnyAncestor(row(id)), useUnmergedTree = true)


        reveal(hasTestTag("member-row-secretary"))
        compose.onNodeWithTag("member-row-secretary").assertTextContains("Ella")
        compose.onNodeWithTag("member-indicator-secretary", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("new-chat-secretary").assertDoesNotExist()
        reveal(hasTestTag("member-row-bot-1"))
        compose.onNodeWithTag("member-indicator-bot-1", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("member-fold-count-bot-1", useUnmergedTree = true)
            .assertTextEquals(model.memberShortcuts("bot-1").size.toString())
        compose.onAllNodes(hasAnyAncestor(hasTestTag("member-list")) and
            (hasText("ⓘ") or hasContentDescription("Pai Details:", substring = true)),
            useUnmergedTree = true).assertCountEquals(0)
        member("bot-1")
        member("bot-2")
        compose.onNodeWithTag("member-tree-bot-1", useUnmergedTree = true).assertExists()
        compose.onNodeWithTag("member-fold-count-bot-1", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("member-tree-bot-2", useUnmergedTree = true).assertExists()
        compose.onNodeWithTag("member-fold-count-bot-2", useUnmergedTree = true).assertDoesNotExist()
        reveal(hasTestTag("member-row-bot-1"))
        compose.onNodeWithTag("new-chat-bot-1").assertDoesNotExist()
        val firstRow = compose.onNode(row("s-2"))
        assertTrue(compose.onNodeWithTag("member-row-bot-1").fetchSemanticsNode().boundsInRoot.bottom <=
            firstRow.fetchSemanticsNode().boundsInRoot.top)
        val pen = compose.onNodeWithTag("compose-bot-1").assertWidthIsEqualTo(48.dp).assertHeightIsEqualTo(48.dp).fetchSemanticsNode().boundsInRoot
        val plus = compose.onNodeWithTag("create-pai").fetchSemanticsNode().boundsInRoot
        assertEquals(pen.center.x, plus.center.x, 1f)
        assertEquals(pen.width, plus.width, 1f)
        compose.onAllNodes(hasAnyAncestor(hasTestTag("member-list")) and
            (hasText("Unread") or hasText("Recent") or hasText("Running") or hasText("Completed, read") or hasText("Completed, unread") or hasText("Needs you") or
                hasText("Conversations")), useUnmergedTree = true).assertCountEquals(0)
        for ((id, label, title, state) in listOf(
            RingFixture("s-2", "Needs you", "Requirements review", SessionRingState.NeedsYou),
            RingFixture("s-3", "Running", "Review in progress", SessionRingState.Running),
            RingFixture("s-1", "Completed, read", "Mobile planning", SessionRingState.CompletedRead))) {
            reveal(row(id))
            val text = compose.onNode(hasText(title) and hasAnyAncestor(row(id)), useUnmergedTree = true)
            val avatar = compose.onNodeWithTag("pai-avatar-bot-1", useUnmergedTree = true)
            val tree = compose.onNodeWithTag("member-tree-bot-1", useUnmergedTree = true)
                .assertWidthIsEqualTo(1.dp).fetchSemanticsNode().boundsInRoot
            assertEquals(avatar.fetchSemanticsNode().boundsInRoot.center.x, tree.center.x, 2f)
            assertEquals(with(compose.density) { 12.dp.toPx() },
                compose.onNode(row(id)).fetchSemanticsNode().boundsInRoot.left - tree.center.x, 2f)
            val slot = compose.onNodeWithTag("sidebar-status-slot-$id", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            assertEquals(pen.width, slot.width, 1f)
            assertEquals(pen.center.x, slot.center.x, 1f)
            if (state == SessionRingState.CompletedRead) {
                ring(id).assertDoesNotExist()
            } else {
                val status = ring(id).assertIsDisplayed().assertContentDescriptionEquals(label)
                assertTrue(status.fetchSemanticsNode().boundsInRoot.left >= text.fetchSemanticsNode().boundsInRoot.right)
                assertEquals(pen.center.x, status.fetchSemanticsNode().boundsInRoot.center.x, 1f)
                assertSidebarColor(status, state, LinearDark)
            }
        }
        reveal(row("s-1"))
        reveal(hasTestTag("member-row-bot-1"))
        screenshot("rings-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        for ((id, state) in listOf("s-2" to SessionRingState.NeedsYou, "s-3" to SessionRingState.Running, "s-1" to SessionRingState.CompletedRead)) {
            reveal(row(id))
            if (state == SessionRingState.CompletedRead) ring(id).assertDoesNotExist()
            else assertSidebarColor(ring(id), state, LinearLight)
        }
        reveal(hasTestTag("member-row-bot-1"))
        screenshot("rings-light")
        clickRow("s-1")
        assertCompactComposer()

        if (!wide) {
            compose.onNodeWithTag("session-tab-bar").assertDoesNotExist()
            compose.onNodeWithTag("tablet-new-chat").assertDoesNotExist()
            compose.onNodeWithTag("tablet-member-details").assertDoesNotExist()
            compose.onNodeWithTag("member-list-divider").assertDoesNotExist()
            compose.onNodeWithTag("member-details-divider").assertDoesNotExist()
            compose.onNodeWithTag("member-details-top-bar").assertDoesNotExist()
            compose.onNodeWithText("Details").assertIsDisplayed()
            compose.onNodeWithContentDescription("New conversation").assertIsDisplayed()
            screenshot("chat-light")
            compose.runOnIdle { model.changeAppearance(Appearance.dark) }
            screenshot("chat-dark")
            compose.onNodeWithText("Details").performClick()
            compose.onNodeWithContentDescription("Back").assertIsDisplayed()
            compose.onNodeWithTag("member-details").assertIsDisplayed()
            compose.onNodeWithText("Conversations").assertIsSelected()
            compose.onNodeWithText("Info").performClick()
            compose.onNodeWithTag("add-member-skills").performScrollTo().assertIsDisplayed()
            return
        }

        fun tab(id: String) = compose.onNodeWithTag("session-tab-$id")
        fun closeTab(id: String) = compose.onNodeWithTag("session-tab-close-$id")
        val details = compose.onNodeWithTag("tablet-member-details").assertIsDisplayed()
        tab("s-1").assertIsSelected()
        assertTabletPaneLayout(expanded = false)
        assertEquals(model.memberShortcuts("bot-1").map { it.id }, model.sessionTabs.entries.map { it.conversation })
        assertTrue(model.sessionTabs.entries.map { it.conversation }.containsAll(listOf("s-1", "s-2", "s-3")))
        clickRow("s-5")
        tab("s-5").assertIsSelected()
        tab("s-1").assertDoesNotExist()
        clickRow("s-1")
        details.performClick()
        compose.onNodeWithTag("member-details-sidebar").assertIsDisplayed()
        assertTabletPaneLayout(expanded = true)
        compose.onNode(hasTestTag("conversation-row-s-4") and hasAnyAncestor(hasTestTag("member-details-sidebar")))
            .performScrollTo().performClick()
        ready { model.selection.conversation == "s-4" }
        tab("s-4").assertIsSelected()
        closeTab("s-4").performClick()
        ready { "s-4" in model.sessionShelf.hidden }
        tab("s-4").assertDoesNotExist()
    }

    private fun assertCompactComposer() {
        val composer = hasAnyAncestor(hasTestTag("chat-composer"))
        compose.onNode(hasContentDescription("Add attachments") and composer).assertIsDisplayed()
        compose.onNode(hasText("Message") and composer).assertIsDisplayed()
        compose.onNode(hasContentDescription("Send") and composer).assertIsDisplayed()
        compose.onAllNodes((hasText("Chat") or hasText("Dispatch")) and composer,
            useUnmergedTree = true).assertCountEquals(0)
    }

    private fun assertTabletPaneLayout(expanded: Boolean) {
        fun bounds(tag: String) = compose.onNodeWithTag(tag).assertExists().fetchSemanticsNode().boundsInRoot
        fun aligned(expected: Float, actual: Float) = assertEquals(expected, actual, 1f)
        val chat = bounds("chat-pane")
        val tabs = bounds("session-tab-bar")
        val listVisible = compose.onAllNodesWithTag("member-list-divider").fetchSemanticsNodes().isNotEmpty()
        val add = bounds("tablet-new-chat")
        val toggle = bounds("tablet-member-details")
        val bell = bounds("notification-bell")
        assertTrue(bell.right <= tabs.left && bell.top > tabs.bottom)
        assertTrue(add.right <= toggle.left + 2f)
        val history = bounds("chat-history")
        val composer = bounds("chat-composer")
        aligned(chat.left, tabs.left)
        aligned(chat.top, tabs.bottom)
        if (listVisible) {
            val leftDivider = bounds("member-list-divider")
            aligned(tabs.top, leftDivider.top)
            aligned(chat.bottom, leftDivider.bottom)
            aligned(chat.left, leftDivider.right)
            aligned(tabs.bottom, bounds("member-list").top)
        } else {
            assertTrue(expanded)
            compose.onNodeWithTag("member-list").assertDoesNotExist()
            compose.onNodeWithTag("chat-pane").assertWidthIsAtLeast(400.dp)
        }
        aligned(tabs.bottom, history.top)
        aligned(chat.left, history.left)
        aligned(chat.right, history.right)
        aligned(chat.left, composer.left)
        aligned(chat.right, composer.right)
        assertTrue(add.left >= tabs.left && add.right <= tabs.right)
        compose.onAllNodesWithTag("tablet-new-chat").assertCountEquals(1)
        compose.onAllNodesWithTag("tablet-member-details").assertCountEquals(1)
        val inTabs = hasAnyAncestor(hasTestTag("session-tab-bar"))
        compose.onNode(hasTestTag("tablet-new-chat") and inTabs).assertIsDisplayed()

        if (expanded) {
            val rightDivider = bounds("member-details-divider")
            val sidebar = bounds("member-details-sidebar")
            val detailHeader = bounds("member-details-top-bar")
            val detailBody = bounds("member-details")
            aligned(tabs.bottom, rightDivider.top)
            aligned(chat.bottom, rightDivider.bottom)
            aligned(chat.right, rightDivider.left)
            aligned(rightDivider.right, sidebar.left)
            aligned(sidebar.left, detailHeader.left)
            aligned(tabs.bottom, detailHeader.top)
            aligned(tabs.bottom, detailBody.top)
            aligned(tabs.right, sidebar.right)
            assertTrue(tabs.right - toggle.right < toggle.width)
            val inDetailHeader = hasAnyAncestor(hasTestTag("member-details-top-bar"))
            compose.onNode(hasTestTag("tablet-member-details") and inTabs)
                .assertContentDescriptionEquals("Hide Pai Details")
            compose.onAllNodes(hasClickAction() and inDetailHeader).assertCountEquals(2)
            compose.onNode(hasText("Close") and hasAnyAncestor(hasTestTag("member-details"))).assertDoesNotExist()
        } else {
            aligned(chat.right, tabs.right)
            compose.onNodeWithTag("member-details-divider").assertDoesNotExist()
            compose.onNodeWithTag("member-details-top-bar").assertDoesNotExist()
            compose.onNode(hasTestTag("tablet-member-details") and inTabs)
                .assertContentDescriptionEquals("Show Pai Details")
            assertTrue(toggle.left - add.right in 0f..8f)
            assertTrue(tabs.right - toggle.right < toggle.width)
        }
        assertCompactComposer()
    }

    @Test fun hiddenTabLifecycleAndProtectedHistoryDeletion() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        compose.enterPreviewIfSignedOut(model)
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && predicate() }
        ready { model.preview }
        val wide = compose.onAllNodesWithTag("session-tab-bar").fetchSemanticsNodes().isNotEmpty()
        fun open(bot: String, session: String = "") {
            compose.runOnIdle { model.openChat(bot, session) }
            ready { model.selection == Selection(bot, session) }
        }
        fun closeTab(id: String) {
            compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-$id"))
            compose.onNodeWithTag("session-tab-close-$id").assertIsDisplayed().performClick()
        }
        fun confirmClose(id: String, warning: String) {
            closeTab(id)
            compose.onNodeWithText("Close conversation?").assertIsDisplayed()
            compose.onNodeWithText(warning, substring = true).assertIsDisplayed()
            compose.onNodeWithText("conversation history", substring = true).assertIsDisplayed()
            assertTrue(model.sessionTabs.entries.any { it.conversation == id })
            compose.onNodeWithText("Cancel").performClick()
            assertTrue(model.sessionTabs.entries.any { it.conversation == id })
            closeTab(id)
            compose.onNodeWithText("Confirm").performClick()
            ready { id in model.sessionShelf.hidden && model.sessionTabs.entries.none { it.conversation == id } }
            assertTrue(model.book.sessions.any { it.id == id })
            assertFalse(model.memberListCandidates().any { it.id == id })
        }
        fun historyRow(id: String) = compose.onNode(hasTestTag("conversation-row-$id") and hasAnyAncestor(hasTestTag("member-details")))
        fun protectedDelete(id: String, vararg warnings: String) {
            compose.onNode(hasTestTag("session-delete-$id") and hasAnyAncestor(hasTestTag("member-details")))
                .performScrollTo().performClick()
            compose.onNodeWithText("Delete conversation?").assertIsDisplayed()
            warnings.forEach { compose.onNodeWithText(it, substring = true).assertIsDisplayed() }
            compose.onNodeWithText("permanently deleted", substring = true).assertIsDisplayed()
            compose.onNodeWithText("Cancel").performClick()
            assertTrue(model.book.sessions.any { it.id == id })
        }

        compose.runOnIdle {
            model.openChat("secretary")
            model.closeSessionTab(model.selection)
        }
        compose.onNodeWithTag("chat-composer").assertDoesNotExist()
        compose.onNodeWithTag("guide-new-chat").assertIsDisplayed()
        fun guideShot(name: String) {
            compose.waitForIdle()
            Thread.sleep(350)
            val button = compose.onNodeWithTag("guide-new-chat").assertTextContains("New chat")
            val pixels = button.captureToImage().toPixelMap()
            val whitePixels = (pixels.width / 6 until pixels.width * 5 / 6).sumOf { x ->
                (pixels.height / 6 until pixels.height * 5 / 6).count { y ->
                    val pixel = pixels[x, y]
                    pixel.red > .9f && pixel.green > .9f && pixel.blue > .9f
                }
            }
            assertTrue("The New chat label must actually be drawn in clean white", whitePixels > 20)
            captureUxScreenshot(name)
        }
        guideShot("empty-guide-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        guideShot("empty-guide-light")
        compose.onNodeWithTag("guide-new-chat").performClick()
        ready { model.selection.bot == "secretary" && model.selection.conversation.isNotBlank() }
        assertCompactComposer()
        open("bot-1", "s-1")

        if (wide) {
            open("bot-1", "s-3")
            closeTab("s-1")
            ready { "s-1" in model.sessionShelf.hidden }
            compose.onNodeWithText("Close conversation?").assertDoesNotExist()
            assertTrue(model.book.sessions.any { it.id == "s-1" })
            assertFalse(model.memberListCandidates().any { it.id == "s-1" })
            compose.runOnIdle { model.refresh() }
            ready()
            assertTrue("s-1" in model.sessionShelf.hidden)
            compose.openChatMemberDetails()
            historyRow("s-1").performScrollTo().performClick()
            ready { model.selection.conversation == "s-1" && "s-1" !in model.sessionShelf.hidden }
            compose.onNode(hasTestTag("conversation-row-s-1") and hasAnyAncestor(hasTestTag("member-list"))).assertExists()
            confirmClose("s-3", "This conversation is running.")
            historyRow("s-3").performScrollTo().assertIsDisplayed()
            protectedDelete("s-3", "This conversation is running.")
            compose.closeChatMemberDetails()
            compose.runOnIdle { model.resetConversation("s-3", idle = true) }
            ready { "s-3" in model.sessionShelf.hidden }
            assertFalse(model.memberListCandidates().any { it.id == "s-3" })
            assertTrue(model.sessionTabs.entries.none { it.conversation == "s-3" })
            // Receive a real preview reply while the app is inactive. Keep the unread tab in the background.
            compose.runOnIdle { model.setActive(false); model.selectSession("bot-1", "s-4") }
            ready { model.selection.conversation == "s-4" }
            compose.runOnIdle { model.send("New activity", execute = false) }
            ready { model.book.sessions.single { it.id == "s-4" }.unread }
            compose.runOnIdle { model.selectSession("bot-1", "s-1") }
            ready { model.selection.conversation == "s-1" }
            compose.runOnIdle { model.setActive(true) }
            ready()
            confirmClose("s-4", "This conversation contains unread replies.")
            open("bot-2", "s-5")
            confirmClose("s-5", "This conversation needs your attention.")
            open("bot-1", "s-1")
        }

        compose.openChatMemberDetails()
        compose.onNodeWithText("All conversations").assertDoesNotExist()
        compose.onNodeWithText("Conversations").assertIsSelected()
        protectedDelete("s-2", "This conversation contains unread replies.", "This conversation needs your attention.")
        protectedDelete("s-1", "Conversation attachments will also be deleted")
        if (!wide) protectedDelete("s-3", "This conversation is running.")
        if (wide) protectedDelete("s-4", "This conversation contains unread replies.")
        else protectedDelete("s-4", "“Archived design”")
        compose.closeChatMemberDetails()
        open("bot-3", "s-audit-draft")
        compose.openChatMemberDetails()
        protectedDelete("s-audit-draft", "Conversation attachments will also be deleted")
    }

    @Test fun fourRingsOnMemberRowsDetailsAndTabletTabs() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        compose.enterPreviewIfSignedOut(model)
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && predicate() }
        ready { model.signedIn && model.preview }
        val wide = compose.onAllNodesWithTag("session-tab-bar").fetchSemanticsNodes().isNotEmpty()
        fun session(id: String) = model.book.sessions.single { it.id == id }

        // Send from the background without displaying the thread. A tablet would otherwise
        // open it and enqueue a read receipt before the simulated reply arrives.
        compose.runOnIdle {
            model.setActive(false)
            model.selectSession("bot-1", "s-4")
            model.send("Review finished", execute = false)
            model.selectSession("bot-1", "s-1")
        }
        ready { session("s-4").unread && !session("s-4").needsYou && session("s-4").status != "running" }
        ready { model.selection.conversation == "s-1" && (!wide || model.viewedConversation == "s-1") }
        compose.runOnIdle { model.setActive(true) }
        ready()

        val fixtures = listOf(
            "s-4" to SessionRingState.CompletedUnread,
            "s-2" to SessionRingState.NeedsYou,
            "s-3" to SessionRingState.Running,
            "s-1" to SessionRingState.CompletedRead
        )
        val list = compose.onNodeWithTag("member-list")
        fun row(id: String, container: String) = hasTestTag("conversation-row-$id") and hasAnyAncestor(hasTestTag(container))
        fun reveal(id: String) = list.performScrollToNode(row(id, "member-list"))
        fun ring(id: String, ancestor: SemanticsMatcher) =
            compose.onNode(hasTestTag("session-ring-$id") and hasAnyAncestor(ancestor), useUnmergedTree = true)
        fun assertRings(container: String, palette: LinearPalette, english: Boolean) {
            for ((id, state) in fixtures) {
                val ancestor = if (container == "session-tab-bar") {
                    val tab = hasTestTag("session-tab-$id")
                    compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(tab)
                    tab
                } else {
                    val item = row(id, container)
                    if (container == "member-list") reveal(id) else compose.onNode(item).performScrollTo()
                    item
                }
                val node = ring(id, ancestor)
                if (container != "member-details" && state == SessionRingState.CompletedRead) {
                    node.assertDoesNotExist()
                    if (container == "session-tab-bar") {
                        compose.onNode(ancestor).assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, state.label(english)))
                    }
                    continue
                }
                node.assertIsDisplayed().assertContentDescriptionEquals(state.label(english))
                if (container == "member-list") {
                    val pen = compose.onNodeWithTag("compose-bot-1").fetchSemanticsNode().boundsInRoot
                    assertEquals(pen.center.x, node.fetchSemanticsNode().boundsInRoot.center.x, 1f)
                    assertSidebarColor(node, state, palette)
                } else assertColor(node, state.color(palette))
            }
        }
        fun screenshot(name: String) {
            compose.waitForIdle()
            Thread.sleep(350)
            captureUxScreenshot(name)
        }
        fun switchTheme(language: Language, appearance: Appearance) {
            compose.runOnIdle {
                model.changeLanguage(language)
                model.changeAppearance(appearance)
            }
            compose.waitForIdle()
        }

        list.performScrollToNode(hasTestTag("member-row-bot-1"))
        val member = compose.onNodeWithTag("member-row-bot-1")
        val aggregate = compose.onNodeWithTag("pai-aggregate-bot-1", useUnmergedTree = true)
        val avatar = compose.onNodeWithTag("pai-avatar-bot-1", useUnmergedTree = true)
        for (language in listOf(Language.en, Language.zh)) for (appearance in listOf(Appearance.dark, Appearance.light)) {
            switchTheme(language, appearance)
            val palette = if (appearance == Appearance.dark) LinearDark else LinearLight
            val suffix = "${language.name}-${appearance.name}"
            list.performScrollToNode(hasTestTag("member-row-bot-1"))
            fun assertCleanPaiRow() {
                aggregate.assertDoesNotExist()
                val avatarSize = if (wide) 32.dp else 36.dp
                avatar.assertWidthIsEqualTo(avatarSize).assertHeightIsEqualTo(avatarSize)
                compose.onNodeWithTag("member-indicator-bot-1", useUnmergedTree = true).assertDoesNotExist()
                compose.onNodeWithText(model.workspace.bots.single { it.id == "bot-1" }.summary, useUnmergedTree = true)
                    .assertDoesNotExist()
                val statusLabels = SessionRingState.entries.map { it.label(language == Language.en) }
                statusLabels.forEach { label ->
                    compose.onAllNodes(hasContentDescription(label) and hasAnyAncestor(hasTestTag("member-row-bot-1")),
                        useUnmergedTree = true).assertCountEquals(0)
                }
                compose.onNodeWithTag("compose-bot-1").assertIsDisplayed()
            }
            assertCleanPaiRow()
            compose.onNodeWithTag("member-fold-count-bot-1", useUnmergedTree = true)
                .assertTextEquals(model.memberShortcuts("bot-1").size.toString())
            fixtures.forEach { (id, _) -> compose.onNode(row(id, "member-list")).assertDoesNotExist() }
            screenshot("pattern-b-collapsed-$suffix")
            member.performClick()
            assertCleanPaiRow()
            compose.onNodeWithTag("member-fold-count-bot-1", useUnmergedTree = true).assertDoesNotExist()
            assertRings("member-list", palette, english = language == Language.en)
            list.performScrollToNode(hasTestTag("member-row-bot-1"))
            screenshot("pattern-b-expanded-$suffix")
            member.performClick()
        }
        member.performClick()
        switchTheme(Language.en, Appearance.dark)
        fun clickRow(id: String) {
            reveal(id)
            compose.onNode(row(id, "member-list")).performClick()
            ready { model.selection.conversation == id }
        }
        if (wide) {
            clickRow("s-3")
            clickRow("s-2")
        }
        clickRow("s-1")
        if (wide) {
            assertRings("session-tab-bar", LinearDark, english = true)
            // Show the unread indicator alongside a read tab with only its title.
            compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-s-4"))
            screenshot("four-rings-tabs-dark")
            switchTheme(Language.zh, Appearance.light)
            assertRings("session-tab-bar", LinearLight, english = false)
            compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-s-4"))
            screenshot("four-rings-tabs-light")
            switchTheme(Language.en, Appearance.dark)
        }

        compose.openChatMemberDetails()
        assertRings("member-details", LinearDark, english = true)
        compose.onNode(row("s-4", "member-details")).performScrollTo()
        screenshot("four-rings-details-dark")
        // Settings are outside the conversation screen: dismiss details before changing language.
        compose.closeChatMemberDetails()
        switchTheme(Language.zh, Appearance.light)
        compose.openChatMemberDetails("详情")
        assertRings("member-details", LinearLight, english = false)
        compose.onNode(row("s-4", "member-details")).performScrollTo()
        screenshot("four-rings-details-light")
        // The exact same ring changes to gray as soon as its reply is marked read.
        compose.onNode(hasText("已读") and hasAnyAncestor(row("s-4", "member-details"))).performClick()
        ready { !session("s-4").unread }
        compose.onNode(row("s-4", "member-details")).performScrollTo()
        assertColor(ring("s-4", row("s-4", "member-details")).assertContentDescriptionEquals("已完成，已读"),
            LinearLight.completedRead)
    }

    private fun assertSidebarColor(node: SemanticsNodeInteraction, state: SessionRingState, palette: LinearPalette) {
        val expected = listOf(state.color(palette))
        val pixels = node.captureToImage().toPixelMap()
        val colored = (0 until pixels.width).sumOf { x ->
            (0 until pixels.height).count { y ->
                val pixel = pixels[x, y]
                expected.any { abs(pixel.red - it.red) < 0.08f && abs(pixel.green - it.green) < 0.08f &&
                    abs(pixel.blue - it.blue) < 0.08f }
            }
        }
        assertTrue("Sidebar glyph must draw the expected color, found $colored pixels", colored > 6)
    }

    fun assertColor(node: SemanticsNodeInteraction, color: Color) {
        val pixels = node.captureToImage().toPixelMap()
        val colored = (0 until pixels.width).sumOf { x ->
            (0 until pixels.height).count { y ->
                val pixel = pixels[x, y]
                abs(pixel.red - color.red) < 0.10f && abs(pixel.green - color.green) < 0.10f &&
                    abs(pixel.blue - color.blue) < 0.10f
            }
        }
        assertTrue("Status ring must actually draw the expected color, found $colored pixels", colored > 12)
    }

    private data class RingFixture(val id: String, val label: String, val title: String, val state: SessionRingState)
}
