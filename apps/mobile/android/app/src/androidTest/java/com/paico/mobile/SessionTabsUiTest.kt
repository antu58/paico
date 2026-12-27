package com.paico.mobile

import android.app.UiAutomation
import android.content.res.Configuration
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import kotlin.math.abs

@RunWith(AndroidJUnit4::class)
class SessionTabsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @OptIn(ExperimentalTestApi::class)
    @Test fun railOverlay() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(model.display.english())
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle {
            model.openChat("bot-1", "s-1")
            model.updateComposerText(model.selection, "draft")
            model.receiveNotification(WorkspaceEvent("fixture", "notification.created", "notice",
                json("id" to "notice", "status" to "pending", "title" to "处理失败", "title_en" to "Request failed")))
        }
        fun tag(id: String) = compose.onNodeWithTag(id)
        tag("tablet-member-details").performClick()
        val user = tag("tablet-user-menu-trigger")
        val bell = tag("notification-bell")
        fun card(id: String) {
            tag("tablet-user-menu").assertDoesNotExist()
            tag("notification-center").assertDoesNotExist()
            val node = tag(id).assertIsDisplayed().assert(hasAnyAncestor(isDialog())).fetchSemanticsNode()
            val screen = compose.activity.window.decorView
            val center = node.positionOnScreen + androidx.compose.ui.geometry.Offset(node.size.width / 2f, node.size.height / 2f)
            assertEquals(screen.width / 2f, center.x, 2f)
            assertEquals(screen.height / 2f, center.y, with(compose.density) { 32.dp.toPx() })
            assertTrue(node.size.width < screen.width && node.size.height < screen.height)
        }
        user.performMouseInput { enter(center) }
        tag("tablet-user-Settings").assertIsDisplayed().assertTouchTarget()
        tag("tablet-user-Account").assertIsDisplayed().assertTouchTarget().assertTextEquals(model.t("账号", "Account"))
        tag("tablet-user-profile").assertDoesNotExist()
        tag("tablet-user-SignOut").assertDoesNotExist()
        tag("rail-Bots").assertIsDisplayed()
        captureUxScreenshot("rail-me")
        bell.performMouseInput { moveTo(center) }
        compose.mainClock.advanceTimeBy(500)
        tag("notice-entry-notice").assertIsDisplayed().performMouseInput { moveTo(center) }
        compose.mainClock.advanceTimeBy(500)
        tag("tablet-user-menu").assertDoesNotExist()
        tag("notice-entry-notice").assertIsDisplayed()
        tag("rail-menu-outside").performMouseInput { moveTo(center) }
        // The Activity's handoff delay can outlive the test frame clock.
        compose.waitUntil(2_000) { model.railMenu == null }
        tag("notification-center").assertDoesNotExist()
        user.performTouchInput { click() }
        tag("rail-menu-outside").performTouchInput { click(topRight) }
        tag("tablet-user-menu").assertDoesNotExist()
        user.performClick()
        tag("tablet-user-Settings").performKeyInput { pressKey(androidx.compose.ui.input.key.Key.Escape) }
        tag("tablet-user-menu").assertDoesNotExist()
        fun unread(id: String) = model.book.sessions.single { it.id == id }.unread
        var another = ""
        for ((button, entry) in listOf("notification-bell" to "notice-entry-notice", "tablet-user-menu-trigger" to "tablet-user-Settings")) {
            val news = button == "notification-bell"
            tag(button).assertTouchTarget().performTouchInput { click() }
            val menu = tag(if (news) "notification-center" else "tablet-user-menu").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
            val anchor = tag(button).fetchSemanticsNode().boundsInRoot
            assertTrue(menu.left >= anchor.right && menu.top < anchor.bottom && menu.bottom >= anchor.center.y)
            captureUxScreenshot("rail-$button")
            tag(entry).performTouchInput { click() }
            card(if (news) "notification-dialog" else "tablet-settings-dialog")
            captureUxScreenshot("detail-$button")
            if (!news) {
                tag("me-identity").assertDoesNotExist()
                tag("usage-entry").assertDoesNotExist()
                tag("account-signout").assertDoesNotExist()
                tag("updates-check").performScrollTo().assertIsDisplayed()
                tag("tablet-settings-privacy").performScrollTo().assertIsDisplayed()
                compose.onNodeWithContentDescription(model.t("关闭设置", "Close settings")).performClick()
                user.performClick()
                tag("tablet-user-Account").performClick()
                card("account-center")
                captureUxScreenshot("rail-account")
                tag("account-signout").performScrollTo().performClick()
                compose.onNodeWithText(model.t("退出登录？", "Sign Out?")).assertIsDisplayed()
                captureUxScreenshot("rail-signout")
                compose.onNodeWithText(model.t("取消", "Cancel")).performClick()
                tag("account-center").assertIsDisplayed()
                compose.runOnIdle {
                    assertFalse(unread("s-1"))
                    assertEquals("s-1", preview.receivePreviewIM("c-1", "chat-team", "Review complete"))
                    another = preview.receivePreviewIM("c-1", "other-chat", "Other update")
                    model.refresh()
                }
                compose.waitUntil(10_000) { !model.busy && model.book.sessions.any { it.id == another } }
                tag("account-center").assertIsDisplayed()
                compose.runOnIdle {
                    assertTrue(unread("s-1"))
                    assertTrue(unread(another))
                }
            }
            androidx.test.espresso.Espresso.pressBack()
            compose.onNode(isDialog()).assertDoesNotExist()
            tag("member-details-sidebar").assertIsDisplayed()
            tag("composer-input").assertTextContains("draft")
            compose.runOnIdle { assertEquals("s-1", model.selection.conversation) }
        }
        compose.waitUntil(10_000) { !model.busy && !unread("s-1") }
        compose.runOnIdle { assertTrue(unread(another)) }
        captureUxScreenshot("rail-returned")
    }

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
            val frame = compose.onNodeWithTag("composer-frame").fetchSemanticsNode().boundsInRoot
            val pixels = compose.onRoot().captureToImage().toPixelMap()
            assertEquals("No composer shadow", palette.canvas, pixels[frame.center.x.toInt(), frame.bottom.toInt() + 1])
            input.performClick().assertIsFocused()
            input.performTextInput("Status update for visual review")
            send.assertIsEnabled()
            assertColor(circle, palette.composerSendBg)
            captureUxScreenshot("workspace-theme-${appearance.name}-focused")
        }
        fun measure(text: String, name: String): Float {
            input.performTextReplacement(text)
            compose.waitForIdle()
            input.assertTextContains(text).assertIsFocused()
            captureUxScreenshot("composer-$name")
            val node = input.fetchSemanticsNode()
            assertEquals(text.length, node.config[SemanticsProperties.TextSelectionRange].end)
            val results = mutableListOf<TextLayoutResult>()
            input.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(results) }
            val layout = results.single()
            val last = minOf(layout.lineCount, 4) - 1
            assertTrue("Clipped line in $name", node.boundsInRoot.height >= layout.getLineBottom(last) - 1f)
            return node.boundsInRoot.height
        }
        val one = measure("One", "one")
        val lines = "One\nTwo\nThree\nFour"
        val four = measure(lines, "four")
        val five = measure("$lines\nFive", "five")
        val wrapped = measure("自动折行 ".repeat(110), "wrap")
        val shrunk = measure("One", "shrunk")
        assertTrue(four > one)
        assertEquals(four, five, 1f)
        assertEquals(four, wrapped, 1f)
        assertEquals(one, shrunk, 1f)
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
            val palette = if (english) LinearDark else LinearLight
            assertListEdges(palette, "member-list")
            val sidebar = compose.onNodeWithTag("member-details-sidebar").fetchSemanticsNode().boundsInRoot
            val x = sidebar.left.toInt()
            val y = sidebar.center.y.toInt()
            val pixels = compose.onRoot().captureToImage().toPixelMap()
            assertEquals(palette.canvas, pixels[x - 1, y])
            assertEquals(palette.inspectorLine, pixels[x, y])
            assertEquals(palette.canvas, pixels[x + 1, y])
            assertEquals(palette.canvas, pixels[x, sidebar.top.toInt() + 1])
            toggle.performClick()
            compose.onNodeWithTag("member-details-sidebar").assertDoesNotExist()
            captureUxScreenshot("pai-closed-${language.name}")
        }
    }

    @Test fun draftEditsReuseShortcutsAndKeepPreviewLive() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        val input = compose.onNodeWithTag("composer-input")
        input.performTextReplacement("你")
        val rows = compose.runOnIdle { model.memberShortcuts("bot-1") }
        input.performTextReplacement("你好")
        compose.runOnIdle {
            assertSame(rows, model.memberShortcuts("bot-1"))
            assertEquals("你好", model.composerText(model.selection))
        }
        val row = compose.onNodeWithTag("conversation-row-s-1")
        row.assertTextContains("你好", substring = true)
        input.performTextReplacement("  ")
        compose.runOnIdle { assertFalse(model.hasDraftContent(model.selection)) }
        row.assert(hasText("你好", substring = true).not())
    }

    @Test fun primaryRailSelection() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val pages = listOf(Page.Bots, Page.Nodes, Page.Tasks, Page.Skills, Page.Mcp)
        val entries = listOf("global-search-open") + pages.map { "rail-$it" } +
            listOf("notification-bell", "tablet-user-menu-trigger")
        val bounds = entries.map { compose.onNodeWithTag(it).assertTouchTarget().fetchSemanticsNode().boundsInRoot }
        assertTrue(bounds.zipWithNext().all { (a, b) -> a.bottom <= b.top })
        val window = compose.activity.window.decorView
        val bottom = window.rootWindowInsets.getInsets(android.view.WindowInsets.Type.systemBars()).bottom
        assertEquals(window.height - bottom - 10 * compose.density.density, bounds.last().bottom, 1f)
        compose.onNodeWithTag("global-search-open").performClick()
        compose.onNodeWithTag("global-search-query").assertIsFocused()
        compose.runOnIdle { model.globalSearchOpen = false }
        for (page in pages) {
            val dark = page == Page.Skills || page == Page.Nodes
            compose.runOnIdle {
                model.changeLanguage(if (dark) Language.en else Language.zh)
                model.changeAppearance(if (dark) Appearance.dark else Appearance.light)
            }
            compose.onNodeWithTag("rail-$page").assertTouchTarget().performClick()
            compose.waitUntil(10_000) { model.page == page && !model.busy }
            for (entry in pages) {
                val item = compose.onNodeWithTag("rail-$entry").assertTouchTarget()
                if (entry == page) item.assertIsSelected() else item.assertIsNotSelected()
            }
            compose.onNodeWithTag("primary-bottom-nav").assertDoesNotExist()
            captureUxScreenshot("rail-$page")
        }
    }

    private fun assertListEdges(palette: LinearPalette, tag: String) {
        val bounds = compose.onNodeWithTag(tag).fetchSemanticsNode().boundsInRoot
        val pixels = compose.onRoot().captureToImage().toPixelMap()
        val y = bounds.center.y.toInt()
        val left = bounds.left.toInt()
        val right = bounds.right.toInt()
        assertEquals(palette.canvas, pixels[left - 2, y])
        assertEquals(palette.workspaceList, pixels[left + 1, y])
        assertEquals(palette.workspaceList, pixels[right - 2, y])
        assertEquals(palette.canvas, pixels[right + 1, y])
    }

    @Test fun sparseWorkspace() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(false)
        val photo = defaultEllaPhoto()
        var count = 1
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                preview.request(path, method, body).also { response ->
                    if (path.substringBefore('?') == "/api/v1/workspace") response.asJsonObject.apply {
                        for (key in listOf("bots", "nodes")) add(key, gson.toJsonTree(rows(key).take(count)))
                        rows("bots").first().addProperty("avatar", photo)
                        val main = Conversation("main", "secretary", isMain = true, beforeCursor = "",
                            messages = listOf(Message("user", "请整理会议记录。", "request"), Message("assistant", "会议记录已整理。", "reply")))
                        add("sessions", gson.toJsonTree(listOf(main.wire())))
                    }
                }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun bounds(id: String) = tag(id).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        for (page in listOf(Page.Bots, Page.Nodes)) {
            val chat = page == Page.Bots
            val list = if (chat) "member-list" else "resource-list"
            val row = if (chat) "member-row-secretary" else "node-row-demo-mac"
            val detail = if (chat) "member-details-sidebar" else "resource-detail-pane"
            val layouts = listOf(1, 2, 4).map { size ->
                val dark = size == 4
                compose.runOnIdle {
                    count = size
                    model.changeAppearance(if (dark) Appearance.dark else Appearance.light)
                    model.page = page
                    model.refresh()
                }
                compose.waitUntil(10_000) { !model.busy && model.workspaceBots.size == size && model.workspace.nodes.size == size }
                if (size == 1) {
                    // Select through accessibility actions so a touch ripple cannot tint the sampled row.
                    tag(row).performSemanticsAction(SemanticsActions.OnClick)
                    if (chat) tag("tablet-member-details").performSemanticsAction(SemanticsActions.OnClick)
                }
                val layout = bounds(list) to bounds(detail)
                captureUxScreenshot("sparse-$page-$size")
                val palette = if (dark) LinearDark else LinearLight
                assertListEdges(palette, list)
                val selected = bounds(row)
                val pixels = compose.onRoot().captureToImage().toPixelMap()
                assertEquals(palette.workspaceSelection, pixels[selected.left.toInt() + 3, selected.center.y.toInt()])
                layout
            }
            assertEquals(1, layouts.distinct().size)
        }
    }

    @Test fun resourcePanels() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(english = true)
        kotlinx.coroutines.runBlocking {
            repeat(24) { preview.request("/api/v1/skills", "POST", json("name" to "Reference $it", "content" to "Review")) }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun bounds(name: String) = tag(name).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        for (page in listOf(Page.Nodes, Page.Skills, Page.Mcp)) {
            compose.runOnIdle {
                model.changeAppearance(if (page == Page.Skills) Appearance.dark else Appearance.light)
                model.changeLanguage(if (page == Page.Nodes) Language.zh else Language.en)
                model.page = page
            }
            val row = when (page) {
                Page.Nodes -> "node-row-demo-mac"
                Page.Skills -> "personal-skill-${model.workspace.userSkills.last().id}"
                else -> "mcp-add"
            }
            if (page != Page.Mcp) tag(row).performScrollTo().performClick()
            val origin = bounds(row)
            val start = bounds("resource-list-toggle")
            val detail = bounds("resource-detail-pane")
            assertTrue(bounds("resource-list").right <= detail.left)
            captureUxScreenshot("panel-$page")
            assertListEdges(if (page == Page.Skills) LinearDark else LinearLight, "resource-list")
            tag("resource-list-toggle").assertTouchTarget().performClick()
            tag("resource-list").assertDoesNotExist()
            val toggle = bounds("resource-list-toggle")
            assertEquals(start.center.x, toggle.center.x, 1f)
            assertEquals(start.center.y, toggle.center.y, 1f)
            assertTrue(toggle.right <= bounds("resource-detail-pane").left)
            assertTrue(bounds("resource-detail-pane").width > detail.width)
            captureUxScreenshot("panel-$page-collapsed")
            tag("resource-list-toggle").assertTouchTarget().performClick()
            assertEquals(origin, bounds(row))
            assertEquals(detail, bounds("resource-detail-pane"))
            if (page == Page.Skills) tag("skill-detail").assertIsDisplayed()
        }
    }

    @Test fun foldDeviceKeepsDetail() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val width = mutableStateOf(1200.dp)
        compose.runOnIdle {
            model.page = Page.Nodes
            compose.activity.setContent {
                LinearTheme(dark = false) {
                    Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(model) }
                }
            }
        }
        compose.onNodeWithTag("node-row-demo-mac").performClick()
        val tools = compose.runOnIdle { requireNotNull(model.deviceTools.presentation) }
        compose.onNodeWithTag("resource-list-toggle").performClick()
        compose.runOnIdle { assertSame(tools, model.deviceTools.presentation) }
        for (size in listOf(360, 1200, 360)) {
            compose.runOnIdle { width.value = size.dp }
            compose.onNodeWithTag("resource-detail-pane").assertIsDisplayed()
            val rail = compose.onNodeWithTag("rail-Nodes")
            if (size == 360) {
                rail.assertDoesNotExist()
                compose.onNodeWithTag("resource-list-toggle").assertDoesNotExist()
            } else {
                rail.assertIsSelected()
                compose.onNodeWithTag("resource-list").assertDoesNotExist()
                compose.onNodeWithTag("resource-list-toggle").performClick()
                compose.onNodeWithTag("node-row-demo-mac").assertIsDisplayed()
            }
            compose.onNodeWithTag("primary-bottom-nav").assertDoesNotExist()
            compose.runOnIdle { assertSame(tools, model.deviceTools.presentation) }
            captureUxScreenshot("device-$size")
        }
        compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        compose.onNodeWithTag("nav-Nodes").assertIsSelected()
    }

    @Test fun foldInspectorRoundTrip() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(english = true)
        repeat(24) { preview.receivePreviewIM("c-1", "chat-team", "Review note $it") }
        val reads = java.util.concurrent.atomic.AtomicInteger()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                if (path.endsWith("/bots/bot-1/connectors")) reads.incrementAndGet()
                return preview.request(path, method, body)
            }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.changeLanguage(Language.en); model.enterPreview(fixture) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val width = mutableStateOf(1200.dp)
        val large = mutableStateOf(true)
        compose.runOnIdle {
            compose.activity.setContent {
                LinearTheme(dark = false) {
                    Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(model, null, isLargeDisplay = large.value) }
                }
            }
            model.openChat("bot-1", "s-1")
            model.updateComposerText(model.selection, "Unsaved fold draft")
        }
        fun resize(dp: Int, inner: Boolean) = compose.runOnIdle { width.value = dp.dp; large.value = inner }
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun back() = compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        val anchor = compose.onNodeWithText("Review note 2")
        tag("chat-history").performScrollToIndex(6)
        anchor.assertIsDisplayed()
        tag("tablet-member-details").performClick()
        compose.waitUntil(10_000) { reads.get() > 0 && !model.busy }
        resize(360, false)
        tag("member-details").assertIsDisplayed()
        tag("primary-bottom-nav").assertDoesNotExist()
        tag("rail-Bots").assertDoesNotExist()
        captureUxScreenshot("outer-info")
        resize(1200, true)
        tag("member-details-sidebar").assertIsDisplayed()
        anchor.assertIsDisplayed()
        compose.onNodeWithText("Topics").performClick()
        resize(520, true)
        compose.onNodeWithText("Topics").assertIsSelected()
        resize(1200, true)
        compose.onNodeWithText("Topics").assertIsSelected()
        captureUxScreenshot("inner-history")
        resize(700, false)
        tag("rail-Bots").assertDoesNotExist()
        back()
        tag("composer-input").assertTextContains("Unsaved fold draft")
        anchor.assertIsDisplayed()
        tag("primary-bottom-nav").assertDoesNotExist()
        back()
        tag("primary-bottom-nav").assertIsDisplayed()
        tag("nav-Bots").assertIsSelected()
        captureUxScreenshot("outer-list")
        resize(1200, true)
        tag("rail-Bots").assertIsSelected()
        resize(360, false)
        tag("primary-bottom-nav").assertIsDisplayed()
        tag("member-list").assertIsDisplayed()
        assertEquals(1, reads.get())
    }

    @Test fun tabletResizeKeepsConversationAndDraft() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        val width = mutableStateOf(1200.dp)
        val fold = mutableStateOf<WorkspaceFold?>(null)
        compose.runOnIdle {
            compose.activity.setContent {
                LinearTheme(dark = false) {
                    Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(model, fold.value) }
                }
            }
        }
        org.junit.Assume.assumeTrue(compose.onAllNodesWithTag("rail-Bots").fetchSemanticsNodes().isNotEmpty())
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        val draft = "Compare the release notes. 保留这段未发送的草稿。"
        val input = compose.onNodeWithTag("composer-input")
        fun tag(name: String) = compose.onNodeWithTag(name)
        val toggle = tag("conversation-list-toggle")
        tag("member-list").assertIsDisplayed()
        toggle.performClick()
        tag("member-list").assertDoesNotExist()
        toggle.performClick()
        input.performClick().performTextReplacement(draft)
        input.assertIsFocused()
        if (InstrumentationRegistry.getArguments().getString("ime") == "true") {
            val view = compose.activity.window.decorView
            compose.waitUntil(5_000) { view.rootWindowInsets.isVisible(android.view.WindowInsets.Type.ime()) }
            tag("rail-Nodes").performScrollTo().assertIsDisplayed()
            val button = tag("tablet-user-menu-trigger").assertIsDisplayed().fetchSemanticsNode().boundsInWindow
            captureUxScreenshot("rail-ime")
            assertTrue(button.bottom <= view.height - view.rootWindowInsets.getInsets(android.view.WindowInsets.Type.ime()).bottom)
        }
        compose.runOnIdle { width.value = 800.dp }
        input.assertIsFocused()
        compose.onNodeWithTag("tablet-member-details").performClick()
        compose.onNodeWithTag("member-list").assertDoesNotExist()
        compose.onNodeWithTag("chat-pane").assertWidthIsAtLeast(400.dp)
        compose.onNodeWithTag("member-details-sidebar").assertIsDisplayed()
        compose.onNodeWithTag("tablet-member-details").performClick()
        toggle.performClick()
        tag("member-list").assertIsDisplayed()
        tag("member-list").assertIsDisplayed()
        toggle.performClick()
        tag("member-list").assertDoesNotExist()
        for (next in listOf(640.dp, 600.dp, 599.dp, 360.dp, 800.dp, 1200.dp)) {
            compose.runOnIdle { width.value = next }
            if (next < 600.dp) compose.onNodeWithTag("session-tab-bar").assertDoesNotExist()
            else compose.onNodeWithTag("session-tab-bar").assertIsDisplayed()
            input.assertIsDisplayed().assertTextContains(draft)
            compose.onNodeWithTag("composer-send").assertIsDisplayed().assertIsEnabled()
            compose.onNodeWithTag("chat-history").assertIsDisplayed()
            compose.runOnIdle { assertEquals("s-1", model.viewedConversation) }
        }
        compose.runOnIdle {
            compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime())
            width.value = 860.dp
            fold.value = WorkspaceFold(true, 420.dp, 440.dp)
        }
        val scale = compose.density.density
        val origin = tag("rail-Bots").fetchSemanticsNode().boundsInRoot.center.x - RailWidth.value / 2 * scale
        assertTrue(tag("member-list").fetchSemanticsNode().boundsInRoot.right <= origin + 420 * scale + 1)
        for (name in listOf("chat-pane", "chat-composer", "session-tab-bar")) {
            assertTrue(tag(name).fetchSemanticsNode().boundsInRoot.left >= origin + 440 * scale - 1)
        }
        input.assertTextContains(draft)
        compose.waitForIdle()
        captureUxScreenshot("dual")
        compose.runOnIdle { fold.value = WorkspaceFold(false, 420.dp, 440.dp) }
        assertTrue(tag("chat-composer").fetchSemanticsNode().boundsInRoot.bottom <= 420 * scale + 1)
        input.assertTextContains(draft)
    }

    @Test fun rotateOpenChat() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(english = true)
        repeat(24) { preview.receivePreviewIM("c-1", "chat-team", "Review note $it") }
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?) =
                preview.request(path, method, body).also {
                    if (path.substringBefore('?') == "/api/v1/workspace")
                        it.asJsonObject.getAsJsonArray("sessions").add(
                            Conversation("main", "bot-1", isMain = true, beforeCursor = "").wire())
                }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        val input = compose.onNodeWithTag("composer-input")
        compose.runOnIdle { model.updateComposerText(model.selection, "Unsaved rotation draft") }
        val history = compose.onNodeWithTag("chat-history")
        history.performScrollToIndex(6)
        val anchor = compose.onNodeWithText("Review note 2").assertIsDisplayed()
        captureUxScreenshot("reading-start")
        val toggle = compose.onNodeWithTag("conversation-list-toggle")
        toggle.performClick()
        compose.waitForIdle()
        android.os.SystemClock.sleep(500)
        captureUxScreenshot("reading-toggle")
        anchor.assertIsDisplayed()
        toggle.performClick()
        val automation = InstrumentationRegistry.getInstrumentation().uiAutomation
        try {
            for ((angle, orientation) in listOf(
                UiAutomation.ROTATION_FREEZE_90 to Configuration.ORIENTATION_PORTRAIT,
                UiAutomation.ROTATION_FREEZE_0 to Configuration.ORIENTATION_LANDSCAPE
            )) {
                check(automation.setRotation(angle))
                compose.waitUntil(10_000) { compose.activity.resources.configuration.orientation == orientation }
                input.assertIsDisplayed().assertTextContains("Unsaved rotation draft")
                compose.onNodeWithTag("session-tab-s-1").assertIsSelected()
                compose.onNodeWithTag("session-tab-main").assertIsDisplayed().assertHasClickAction()
                if (orientation == Configuration.ORIENTATION_PORTRAIT) compose.onNodeWithTag("member-list").assertDoesNotExist()
                else compose.onNodeWithTag("member-list").assertIsDisplayed()
                // The system compositor can still be displaying the pre-rotation image.
                automation.waitForIdle(500, 5_000)
                captureUxScreenshot("rotation-$angle")
                anchor.assertIsDisplayed()
            }
            val main = compose.onNodeWithTag("session-tab-main")
            main.performClick()
            main.assertIsSelected()
            captureUxScreenshot("rotation-main")
            compose.onNodeWithTag("session-tab-s-1").performClick()
            input.assertTextContains("Unsaved rotation draft")
        } finally {
            automation.setRotation(UiAutomation.ROTATION_UNFREEZE)
        }
    }

    @Test fun adaptiveChatWindow() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh) }
        val preview = PreviewEndpoint(false)
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    result.asJsonObject.getAsJsonArray("sessions").single { it.asJsonObject.str("id") == "s-1" }
                        .asJsonObject.addProperty("title", "移动端设计评审和本周发布计划 · Mobile design review")
                }
                return result
            }
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(fixture) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-1" && !model.busy }
        fun tag(name: String) = compose.onNodeWithTag(name)
        val viewport = InstrumentationRegistry.getArguments().getString("viewport") ?: "phone"
        val phone = viewport in listOf("phone", "split")
        val pinned = viewport == "tablet"
        if (phone) {
            tag("rail-Bots").assertDoesNotExist()
            tag("session-tab-bar").assertDoesNotExist()
        } else {
            tag("global-search-open").assertIsDisplayed()
            val tab = tag("session-tab-s-1").assertIsSelected().assertIsDisplayed()
            tag("session-tab-close-s-1").assertDoesNotExist()
            tab.assertHeightIsEqualTo(48.dp).assertWidthIsAtLeast(48.dp)
            tab.assert(SemanticsMatcher.keyIsDefined(androidx.compose.ui.semantics.SemanticsActions.OnLongClick))
            if (pinned) tag("member-list").assertIsDisplayed() else tag("member-list").assertDoesNotExist()
        }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            compose.waitForIdle()
            captureUxScreenshot("chat-${theme.name}")
        }
        if (phone) {
            compose.onNodeWithContentDescription("返回列表").performClick()
            tag("member-list").assertIsDisplayed()
            tag("primary-bottom-nav").assertIsDisplayed()
            return
        }
        val toggle = tag("conversation-list-toggle")
        toggle.performClick()
        if (pinned) tag("member-list").assertDoesNotExist() else tag("member-list").assertIsDisplayed()
        captureUxScreenshot("toggle")
        toggle.performClick()
        tag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-s-2"))
        tag("session-tab-s-2").performClick().assertIsSelected()
        tag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-s-1"))
        tag("session-tab-s-1").performClick().assertIsSelected()
        tag("session-tab-s-1").performTouchInput { longClick() }
        tag("session-tab-close-s-1").performClick()
        compose.waitUntil(10_000) { "s-1" in model.sessionShelf.hidden }
        assertTrue(model.book.sessions.any { it.id == "s-1" })
        assertNotEquals("s-1", model.selection.conversation)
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
                if (path.substringBefore('?') == "/api/v1/workspace") {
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
            compose.onNodeWithTag("member-row-$id").assertHasClickAction()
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
            .assertDoesNotExist()
        compose.onAllNodes(hasAnyAncestor(hasTestTag("member-list")) and
            (hasText("ⓘ") or hasContentDescription("Pai Details:", substring = true)),
            useUnmergedTree = true).assertCountEquals(0)
        member("bot-1")
        member("bot-2")
        compose.onNodeWithTag("member-tree-bot-1", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("member-fold-count-bot-1", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("member-tree-bot-2", useUnmergedTree = true).assertDoesNotExist()
        compose.onNodeWithTag("member-fold-count-bot-2", useUnmergedTree = true).assertDoesNotExist()
        reveal(hasTestTag("member-row-bot-1"))
        compose.onNodeWithTag("new-chat-bot-1").assertDoesNotExist()
        val firstRow = compose.onNode(row("s-2"))
        assertTrue(compose.onNodeWithTag("member-row-bot-1").fetchSemanticsNode().boundsInRoot.bottom <=
            firstRow.fetchSemanticsNode().boundsInRoot.top)
        val pen = compose.onNodeWithTag("compose-bot-1").assertWidthIsEqualTo(48.dp).assertHeightIsEqualTo(48.dp).fetchSemanticsNode().boundsInRoot
        val plus = compose.onNodeWithTag("create-pai").fetchSemanticsNode().boundsInRoot
        val trailing = if (wide) compose.onNodeWithTag("conversation-list-toggle").fetchSemanticsNode().boundsInRoot else plus
        if (wide) assertTrue(plus.right <= trailing.left)
        assertEquals(pen.center.x, trailing.center.x, 1f)
        assertEquals(pen.width, plus.width, 1f)
        compose.onAllNodes(hasAnyAncestor(hasTestTag("member-list")) and
            (hasText("Unread") or hasText("Recent") or hasText("Running") or hasText("Completed, read") or hasText("Completed, unread") or hasText("Needs you") or
                hasText("Chat history")), useUnmergedTree = true).assertCountEquals(0)
        for ((id, label, title, state) in listOf(
            RingFixture("s-2", "Needs you", "Requirements review", SessionRingState.NeedsYou),
            RingFixture("s-3", "Running", "Review in progress", SessionRingState.Running),
            RingFixture("s-1", "Completed, read", "Mobile planning", SessionRingState.CompletedRead))) {
            reveal(row(id))
            val text = compose.onNode(hasText(title) and hasAnyAncestor(row(id)), useUnmergedTree = true)
            val avatar = compose.onNodeWithTag("pai-avatar-bot-1", useUnmergedTree = true)
            assertEquals(avatar.fetchSemanticsNode().boundsInRoot.left, text.fetchSemanticsNode().boundsInRoot.left, 2f)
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
            compose.onNodeWithText("Info").assertIsSelected()
            compose.onNodeWithTag("add-member-skills").performScrollTo().assertIsDisplayed()
            return
        }

        fun tab(id: String) = compose.onNodeWithTag("session-tab-$id")
        fun closeTab(id: String): SemanticsNodeInteraction {
            tab(id).performTouchInput { longClick() }
            return compose.onNodeWithTag("session-tab-close-$id")
        }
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
        compose.onNodeWithText("Topics").performClick()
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
        val user = bounds("tablet-user-menu-trigger")
        val toggle = bounds("tablet-member-details")
        val bell = bounds("notification-bell")
        assertTrue(bell.right <= tabs.left && bell.bottom <= user.top + 1f)
        aligned(bell.center.x, user.center.x)
        aligned(chat.left, tabs.left)
        aligned(chat.right, tabs.right)
        aligned(chat.top, tabs.bottom)
        for (id in listOf("chat-history", "chat-composer")) {
            aligned(chat.left, bounds(id).left)
            aligned(chat.right, bounds(id).right)
        }
        aligned(chat.center.x, bounds("pai-header").center.x)
        compose.onNodeWithTag("member-list-divider").assertDoesNotExist()
        compose.onNodeWithTag("member-details-divider").assertDoesNotExist()
        compose.onAllNodesWithTag("tablet-member-details").assertCountEquals(1)
        if (expanded) {
            val sidebar = bounds("member-details-sidebar")
            assertTrue(chat.right <= sidebar.left && toggle.left >= sidebar.left && toggle.right <= sidebar.right)
            compose.onNodeWithTag("tablet-member-details").assertContentDescriptionEquals("Hide Pai Details")
        } else {
            compose.onNodeWithTag("member-details-top-bar").assertDoesNotExist()
            compose.onNodeWithTag("tablet-member-details").assertContentDescriptionEquals("Show Pai Details")
            assertTrue(tabs.right - toggle.right < toggle.width)
        }
        assertCompactComposer()
    }

    @Test fun hiddenTabLifecycleAndProtectedHistoryDeletion() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        val preview = PreviewEndpoint(english = true)
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        var unread = ""
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && predicate() }
        ready { model.preview }
        val wide = compose.onAllNodesWithTag("session-tab-bar").fetchSemanticsNodes().isNotEmpty()
        fun open(bot: String, session: String = "") {
            compose.runOnIdle { model.openChat(bot, session) }
            ready { model.selection == Selection(bot, session) }
        }
        fun closeTab(id: String) {
            compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-$id"))
            compose.onNodeWithTag("session-tab-$id").performTouchInput { longClick() }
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
            compose.onNodeWithTag("session-actions-$id").performScrollTo().performClick()
            compose.onNodeWithTag("session-delete-$id").performClick()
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
            compose.openChatHistory()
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
            // An archived webhook is read-only. Deliver a fresh offline preview message instead.
            compose.runOnIdle {
                unread = preview.receivePreviewIM("c-1", "unread-test", "New activity")
                model.refresh()
            }
            ready { model.book.sessions.any { it.id == unread && it.unread } }
            confirmClose(unread, "This conversation contains unread replies.")
            open("bot-2", "s-5")
            confirmClose("s-5", "This conversation needs your attention.")
            open("bot-1", "s-1")
        }

        compose.openChatHistory()
        compose.onNodeWithText("All conversations").assertDoesNotExist()
        compose.onNodeWithText("Topics").assertIsSelected()
        protectedDelete("s-2", "This conversation contains unread replies.", "This conversation needs your attention.")
        protectedDelete("s-1", "Conversation attachments will also be deleted")
        if (!wide) protectedDelete("s-3", "This conversation is running.")
        if (wide) protectedDelete(unread, "This conversation contains unread replies.")
        else protectedDelete("s-4", "“Archived design”")
        compose.closeChatMemberDetails()
        open("bot-3", "s-audit-draft")
        compose.openChatHistory()
        protectedDelete("s-audit-draft", "Conversation attachments will also be deleted")
    }

    @Test fun fourRingsOnMemberRowsDetailsAndTabletTabs() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(Language.en)
            model.changeAppearance(Appearance.dark)
        }
        val preview = PreviewEndpoint(english = true)
        val unread = preview.receivePreviewIM("c-1", "unread-test", "Review finished")
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(preview) } }
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && predicate() }
        ready { model.signedIn && model.preview }
        val wide = compose.onAllNodesWithTag("session-tab-bar").fetchSemanticsNodes().isNotEmpty()
        fun session(id: String) = model.book.sessions.single { it.id == id }

        compose.runOnIdle { model.selectSession("bot-1", "s-1") }
        // Pin the read fixture in the shortlist alongside the preview's other priority rows.
        compose.runOnIdle { model.updateComposerText(Selection("bot-1", "s-1"), "Planning notes") }
        ready { session(unread).unread && !session(unread).needsYou && session(unread).status != "running" }
        ready { model.selection.conversation == "s-1" && (!wide || model.viewedConversation == "s-1") }

        val fixtures = listOf(
            unread to SessionRingState.CompletedUnread,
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
                if (state == SessionRingState.CompletedRead) {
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
                val avatarSize = 30.dp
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
                .assertDoesNotExist()
            member.assertHasClickAction()
            assertRings("member-list", palette, english = language == Language.en)
            list.performScrollToNode(hasTestTag("member-row-bot-1"))
            screenshot("flat-$suffix")
        }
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
            compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-$unread"))
            screenshot("four-rings-tabs-dark")
            switchTheme(Language.zh, Appearance.light)
            assertRings("session-tab-bar", LinearLight, english = false)
            compose.onNodeWithTag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-$unread"))
            screenshot("four-rings-tabs-light")
            switchTheme(Language.en, Appearance.dark)
        }

        compose.openChatHistory()
        assertRings("member-details", LinearDark, english = true)
        compose.onNode(row(unread, "member-details")).performScrollTo()
        screenshot("four-rings-details-dark")
        // Settings are outside the conversation screen: dismiss details before changing language.
        compose.closeChatMemberDetails()
        switchTheme(Language.zh, Appearance.light)
        compose.openChatHistory("详情")
        assertRings("member-details", LinearLight, english = false)
        compose.onNode(row(unread, "member-details")).performScrollTo()
        screenshot("four-rings-details-light")
        // The exact same ring changes to gray as soon as its reply is marked read.
        compose.onNode(hasText("已读") and hasAnyAncestor(row(unread, "member-details"))).performClick()
        ready { !session(unread).unread }
        compose.onNode(row(unread, "member-details")).performScrollTo()
        assertColor(ring(unread, row(unread, "member-details")).assertContentDescriptionEquals("已完成，已读"),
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
