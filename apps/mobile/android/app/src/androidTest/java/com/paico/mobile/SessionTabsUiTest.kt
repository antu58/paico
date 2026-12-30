package com.paico.mobile

import android.app.UiAutomation
import android.content.res.Configuration
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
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
            model.openChat("bot-1", "s-3")
            model.updateComposerText(model.selection, "draft")
            model.receiveNotification(WorkspaceEvent("fixture", "notification.created", "notice",
                json("id" to "notice", "status" to "pending", "title" to "处理失败", "title_en" to "Request failed")))
        }
        fun tag(id: String) = compose.onNodeWithTag(id)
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
                tag("settings-updates").performScrollTo().assertIsDisplayed()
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
                    assertFalse(unread("s-3"))
                    // Preview IM now follows the configured topic, independent of the external chat ID.
                    another = preview.receivePreviewIM("c-1", "other-chat", "Other update")
                    kotlinx.coroutines.runBlocking {
                        preview.request("/api/v1/bots/bot-1/connectors/c-1", "PATCH", json("default_topic_id" to "s-3"))
                    }
                    assertEquals("s-3", preview.receivePreviewIM("c-1", "chat-team", "Review complete"))
                    model.refresh()
                }
                compose.waitUntil(10_000) { !model.busy && model.book.sessions.any { it.id == another } }
                tag("account-center").assertIsDisplayed()
                compose.runOnIdle {
                    assertTrue(unread("s-3"))
                    assertTrue(unread(another))
                }
            }
            androidx.test.espresso.Espresso.pressBack()
            compose.onNode(isDialog()).assertDoesNotExist()
            tag("member-list").assertIsDisplayed()
            tag("composer-input").assertTextContains("draft")
            compose.runOnIdle { assertEquals("s-3", model.selection.conversation) }
        }
        compose.waitUntil(10_000) { !model.busy && !unread("s-3") }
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

    // Flat test windows at default text size. Insets are in pixels, like the window bounds.
    private fun usableWidth(): Float {
        val metrics = compose.activity.windowManager.currentWindowMetrics
        val insets = metrics.windowInsets.getInsets(android.view.WindowInsets.Type.systemBars() or
            android.view.WindowInsets.Type.displayCutout())
        return (metrics.bounds.width() - insets.left - insets.right) / compose.density.density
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
            val chat = compose.onNodeWithTag("chat-pane").fetchSemanticsNode().boundsInRoot
            assertListEdges(if (english) LinearDark else LinearLight, "member-list")
            val inline = usableWidth() >= 1100
            val label = if (inline) model.t("展开派派详情", "Show Pai Details") else model.t("详情", "Details")
            toggle.assertContentDescriptionEquals(label).assertTouchTarget().performClick()
            if (inline) {
                toggle.assertContentDescriptionEquals(if (english) "Hide Pai Details" else "收起派派详情")
                compose.onNodeWithTag("member-details-sidebar").assertIsDisplayed()
                compose.onNode(isDialog()).assertDoesNotExist()
            } else {
                val dialog = compose.onNodeWithTag("member-details-dialog").assertIsDisplayed()
                    .assert(hasAnyAncestor(isDialog())).fetchSemanticsNode()
                val screen = compose.activity.window.decorView
                assertEquals(screen.width / 2f, dialog.positionOnScreen.x + dialog.size.width / 2f, 2f)
                assertEquals(screen.height / 2f, dialog.positionOnScreen.y + dialog.size.height / 2f, with(compose.density) { 32.dp.toPx() })
                assertEquals(chat, compose.onNodeWithTag("chat-pane").fetchSemanticsNode().boundsInRoot)
                compose.onNodeWithTag("member-details-close").assertTouchTarget()
            }
            captureUxScreenshot("pai-details-${language.name}")
            compose.closeChatMemberDetails(if (english) "Close" else "收起")
            toggle.assertContentDescriptionEquals(label)
            compose.onNodeWithTag("member-details").assertDoesNotExist()
            assertEquals(chat, compose.onNodeWithTag("chat-pane").fetchSemanticsNode().boundsInRoot)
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
            val detail = if (chat) "chat-pane" else "resource-detail-pane"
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
        val reads = java.util.concurrent.atomic.AtomicInteger()
        val model = startTopics(longTitle = true, reads = reads)
        val width = mutableStateOf(1200.dp)
        compose.runOnIdle {
            compose.activity.setContent {
                LinearTheme(dark = false) {
                    Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(model, null) }
                }
            }
            model.openChat("bot-1", "t0")
            model.updateComposerText(model.selection, "Unsaved fold draft")
        }
        fun resize(dp: Int) = compose.runOnIdle { width.value = dp.dp }
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun back() = compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        val anchor = tag("message-review-9")
        tag("chat-history").performScrollToIndex(8)
        anchor.assertIsDisplayed()
        tag("tablet-member-details").performClick()
        compose.waitUntil(10_000) { reads.get() > 0 && !model.busy }
        tag("member-more").performClick()
        compose.onNodeWithText("修改名称").performClick()
        compose.onAllNodes(isDialog()).assertCountEquals(1)
        tag("edit-member-name").performTextReplacement("Unsaved name")
        captureUxScreenshot("edit-sidebar")
        resize(834)
        tag("member-details").assertDoesNotExist()
        tag("edit-member-name").assertTextContains("Unsaved name")
        captureUxScreenshot("edit-dialog")
        resize(360)
        tag("edit-member-name").assertTextContains("Unsaved name")
        captureUxScreenshot("edit-sheet")
        compose.onNodeWithText("取消").performClick()
        tag("member-details").assertIsDisplayed()
        tag("primary-bottom-nav").assertDoesNotExist()
        tag("rail-Bots").assertDoesNotExist()
        captureUxScreenshot("outer-info")
        resize(1099)
        tag("member-details-dialog").assertIsDisplayed()
        anchor.assertIsDisplayed()
        compose.onNodeWithText("话题").performClick()
        compose.onNodeWithText("已归档").performClick().assertIsSelected()
        for (size in listOf(1100, 1099, 614, 613, 669, 1200)) {
            resize(size)
            tag(when {
                size >= 1100 -> "member-details-sidebar"
                size >= 614 -> "member-details-dialog"
                else -> "member-details-sheet"
            }).assertIsDisplayed()
            compose.onAllNodesWithTag("member-details").assertCountEquals(1)
            compose.onNodeWithText("话题").assertIsSelected()
            compose.onNodeWithText("已归档").assertIsSelected()
            anchor.assertIsDisplayed()
            tag("composer-input").assertTextContains("Unsaved fold draft")
        }
        captureUxScreenshot("inner-archived")
        compose.onNodeWithText("进行中").performClick()
        captureUxScreenshot("inner-history")
        resize(510)
        tag("rail-Bots").assertDoesNotExist()
        tag("member-details-sheet").assertIsDisplayed()
        pressSystemBack()
        compose.waitUntil(5000) { compose.onAllNodesWithTag("member-details").fetchSemanticsNodes().isEmpty() }
        tag("session-tab-t0").assertIsSelected()
        tag("composer-input").assertTextContains("Unsaved fold draft")
        anchor.assertIsDisplayed()
        tag("primary-bottom-nav").assertDoesNotExist()
        back()
        tag("primary-bottom-nav").assertIsDisplayed()
        tag("nav-Bots").assertIsSelected()
        captureUxScreenshot("outer-list")
        resize(1200)
        tag("rail-Bots").assertIsSelected()
        resize(360)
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
            if (usableWidth() >= 1200) {
                tag("tablet-member-details").performClick()
                tag("member-details-sidebar").assertIsDisplayed()
                input.assertIsFocused().assertTextContains(draft)
                assertTrue(view.rootWindowInsets.isVisible(android.view.WindowInsets.Type.ime()))
                captureUxScreenshot("inspector-ime")
                tag("tablet-member-details").performClick()
            }
            assertTrue(button.bottom <= view.height - view.rootWindowInsets.getInsets(android.view.WindowInsets.Type.ime()).bottom)
        }
        compose.runOnIdle { width.value = 800.dp }
        input.assertIsFocused()
        compose.onNodeWithTag("tablet-member-details").performClick()
        tag("member-list").assertIsDisplayed()
        tag("chat-pane").assertWidthIsAtLeast(400.dp)
        tag("member-details-dialog").assertIsDisplayed()
        tag("member-details-close").performClick()
        toggle.performClick()
        tag("member-list").assertDoesNotExist()
        for (next in listOf(640.dp, 614.dp, 613.dp, 360.dp, 800.dp, 1200.dp)) {
            compose.runOnIdle { width.value = next }
            if (next < 614.dp) compose.onNodeWithTag("session-tab-bar").assertDoesNotExist()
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
        toggle.performClick()
        val origin = tag("workspace-rail").fetchSemanticsNode().boundsInRoot.left
        assertTrue(tag("member-list").fetchSemanticsNode().boundsInRoot.right <= origin + 420 * scale + 1)
        for (name in listOf("chat-pane", "chat-composer", "session-tab-bar")) {
            assertTrue(tag(name).fetchSemanticsNode().boundsInRoot.left >= origin + 440 * scale - 1)
        }
        input.assertTextContains(draft)
        compose.waitForIdle()
        captureUxScreenshot("dual")
        if (usableWidth() >= 1120) {
            compose.runOnIdle { width.value = 1120.dp }
            tag("tablet-member-details").performClick()
            tag("member-details-sidebar").assertWidthIsEqualTo(320.dp)
            tag("chat-pane").assertWidthIsEqualTo(360.dp)
            captureUxScreenshot("dual-sidebar")
            compose.runOnIdle { width.value = 1119.dp }
            tag("member-details-sidebar").assertDoesNotExist()
            tag("member-details-dialog").assertIsDisplayed()
            captureUxScreenshot("dual-dialog")
            tag("member-details-close").performClick()
        }
        compose.runOnIdle { width.value = 860.dp; fold.value = WorkspaceFold(false, 420.dp, 440.dp) }
        assertTrue(tag("chat-composer").fetchSemanticsNode().boundsInRoot.bottom <= 420 * scale + 1)
        input.assertTextContains(draft)
    }

    @Test fun rotateOpenChat() {
        org.junit.Assume.assumeTrue(InstrumentationRegistry.getArguments().getString("viewport") == "tablet")
        val model = startTopics(longTitle = true)
        compose.runOnIdle { model.openChat("bot-1", "t0") }
        val input = compose.onNodeWithTag("composer-input")
        compose.runOnIdle { model.updateComposerText(model.selection, "Unsaved rotation draft") }
        val history = compose.onNodeWithTag("chat-history")
        history.performScrollToIndex(8)
        val anchor = compose.onNodeWithTag("message-review-9").assertIsDisplayed()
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
            val rotations = listOf(
                UiAutomation.ROTATION_FREEZE_90 to Configuration.ORIENTATION_PORTRAIT,
                UiAutomation.ROTATION_FREEZE_0 to Configuration.ORIENTATION_LANDSCAPE
            )
            fun wide() = usableWidth() >= 614
            for ((angle, orientation) in rotations) {
                check(automation.setRotation(angle))
                compose.waitUntil(10_000) { compose.activity.resources.configuration.orientation == orientation }
                input.assertIsDisplayed().assertTextContains("Unsaved rotation draft")
                compose.onNodeWithTag("session-tab-t0").assertIsSelected()
                compose.onNodeWithTag("session-tab-main-bot-1").assertIsDisplayed().assertHasClickAction()
                val list = compose.onNodeWithTag("member-list")
                if (wide()) list.assertIsDisplayed() else {
                    list.assertDoesNotExist()
                    compose.onNodeWithTag("phone-member-details").assertIsDisplayed()
                }
                // The system compositor can still be displaying the pre-rotation image.
                automation.waitForIdle(500, 5_000)
                captureUxScreenshot("rotation-$angle")
                anchor.assertIsDisplayed()
            }
            compose.openChatMemberDetails("详情")
            compose.onNodeWithText("话题").performClick()
            for ((angle, orientation) in rotations) {
                check(automation.setRotation(angle))
                compose.waitUntil(10_000) { compose.activity.resources.configuration.orientation == orientation }
                automation.waitForIdle(500, 5_000)
                compose.onNodeWithTag(when {
                    usableWidth() >= 1100 -> "member-details-sidebar"
                    wide() -> "member-details-dialog"
                    else -> "member-details-sheet"
                }).assertIsDisplayed()
                compose.onAllNodesWithTag("member-details").assertCountEquals(1)
                compose.onNodeWithText("话题").assertIsSelected()
                captureUxScreenshot("rotation-details-$angle")
            }
            compose.closeChatMemberDetails("收起")
            anchor.assertIsDisplayed()
            val main = compose.onNodeWithTag("session-tab-main-bot-1")
            main.performClick()
            main.assertIsSelected()
            captureUxScreenshot("rotation-main")
            compose.onNodeWithTag("session-tab-t0").performClick()
            input.assertTextContains("Unsaved rotation draft")
        } finally {
            automation.setRotation(UiAutomation.ROTATION_UNFREEZE)
        }
    }

    @Test fun widthAndTextScale() {
        val model = startTopics(longTitle = true)
        val width = mutableStateOf(1000.dp)
        val scale = mutableStateOf(1f)
        compose.runOnIdle {
            compose.activity.setContent {
                CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale.value)) {
                    LinearTheme(dark = scale.value > 1f) {
                        Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(model, null) }
                    }
                }
            }
            model.openChat("bot-1", "t0")
            model.updateComposerText(model.selection, "周三安排评审")
        }
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun bounds(name: String) = tag(name).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        fun resize(dp: Int, text: Float = 1f, split: Boolean = dp >= 614) {
            compose.runOnIdle { width.value = dp.dp; scale.value = text }
            tag("session-tab-t0").assertIsSelected().assertIsDisplayed()
            tag("composer-input").assertTextContains("周三安排评审")
            tag("message-review-24").assertIsDisplayed()
            if (split) {
                val rail = bounds("workspace-rail")
                val list = bounds("member-list")
                assertTrue(rail.right <= list.left && list.right <= bounds("chat-pane").left)
                tag("chat-pane").assertWidthIsAtLeast(360.dp)
                tag("conversation-row-t0").assertIsSelected()
                tag("session-cache-menu-t1").assertTouchTarget()
                compose.onNode(hasText("交付确认") and hasAnyAncestor(hasTestTag("conversation-row-t1")), useUnmergedTree = true)
                    .assertWidthIsAtLeast((50 * text).dp)
                tag("conversation-list-toggle").assertTouchTarget()
                tag("tablet-member-details").assertTouchTarget()
                if (text == 1f) {
                    val expected = when (dp) {
                        in 1000..1210 -> 60 to 256
                        834 -> 56 to 236
                        else -> 50 to 204
                    }
                    tag("workspace-rail").assertWidthIsEqualTo(expected.first.dp)
                    tag("member-list").assertWidthIsEqualTo(expected.second.dp)
                }
            } else {
                tag("member-list").assertDoesNotExist()
                tag("workspace-rail").assertDoesNotExist()
                tag("phone-member-details").assertTouchTarget()
            }
            captureUxScreenshot("width-$dp-$text")
        }
        for (dp in listOf(1210, 1100, 1099, 1000, 834, 669, 614, 613, 510)) resize(dp)
        resize(669, 1.5f, false)
        resize(1000, 1.5f)
        resize(669)
        tag("conversation-list-toggle").performClick()
        tag("member-list").assertDoesNotExist()
        tag("chat-pane").assertWidthIsAtLeast(560.dp)
        tag("message-review-24").assertIsDisplayed()
        tag("conversation-list-toggle").performClick()
        tag("conversation-row-t0").assertIsSelected()
        tag("message-review-24").assertIsDisplayed()
    }

    @Test fun inspectorInteraction() {
        org.junit.Assume.assumeTrue(usableWidth() >= 1210)
        val model = startTopics(longTitle = true)
        val width = mutableStateOf(1099.dp)
        val scale = mutableStateOf(1f)
        compose.runOnIdle {
            compose.activity.setContent {
                CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale.value)) {
                    LinearTheme(dark = scale.value > 1f) {
                        Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(model, null) }
                    }
                }
            }
            model.openChat("bot-1", "t0")
            model.updateComposerText(model.selection, "周三安排评审")
        }
        fun resize(dp: Int, text: Float = 1f) = compose.runOnIdle { width.value = dp.dp; scale.value = text }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun bounds(id: String) = tag(id).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        fun closed() {
            tag("member-details").assertDoesNotExist()
            tag("member-details-divider").assertDoesNotExist()
        }
        closed()
        resize(1100)
        closed()
        val full = bounds("chat-pane")
        val list = bounds("member-list")
        val toggle = tag("tablet-member-details")
        toggle.performClick()
        val side = bounds("member-details-sidebar")
        tag("member-details-sidebar").assertWidthIsEqualTo(320.dp)
        tag("member-details-divider").assertIsDisplayed()
        compose.onNode(isDialog()).assertDoesNotExist()
        assertEquals(list, bounds("member-list"))
        assertEquals(full.right, side.right, 1f)
        assertEquals(side.left, bounds("chat-pane").right, 1f)
        tag("chat-pane").assertWidthIsEqualTo(464.dp)
        tag("message-review-24").assertIsDisplayed()
        tag("conversation-list-toggle").performClick()
        tag("member-list").assertDoesNotExist()
        assertEquals(side, bounds("member-details-sidebar"))
        tag("chat-pane").assertWidthIsEqualTo(720.dp)
        captureUxScreenshot("inspector-list-hidden")
        resize(1099)
        tag("member-details-dialog").assertIsDisplayed()
        tag("member-details-sidebar").assertDoesNotExist()
        resize(1100)
        tag("conversation-list-toggle").performClick()
        assertEquals(list, bounds("member-list"))
        compose.onNodeWithText("话题").performClick()
        fun topic(parent: String, id: String) =
            compose.onNode(hasTestTag("conversation-row-$id") and hasAnyAncestor(hasTestTag(parent)))
        topic("member-details", "t1").performClick()
        tag("session-tab-t1").assertIsSelected()
        topic("member-list", "t0").performClick()
        tag("session-tab-t0").assertIsSelected()
        tag("composer-input").assertTextContains("周三安排评审")
        compose.onNodeWithText("话题").assertIsSelected()
        captureUxScreenshot("inspector-topics")
        resize(1100, 1.5f)
        tag("member-details-dialog").assertIsDisplayed()
        tag("member-list").assertIsDisplayed()
        captureUxScreenshot("inspector-large-dialog")
        resize(669, 1.5f)
        tag("member-details-sheet").assertIsDisplayed()
        tag("member-list").assertDoesNotExist()
        resize(1210)
        compose.onNodeWithText("话题").assertIsSelected()
        tag("member-details-sidebar").assertIsDisplayed()
        pressSystemBack()
        closed()
        resize(1099)
        closed()
        resize(1100)
        closed()
        assertEquals(full, bounds("chat-pane"))
        toggle.performClick()
        tag("member-details-sidebar").assertIsDisplayed()
        tag("member-row-bot-2").performClick()
        compose.runOnIdle { assertEquals("bot-2", model.selection.bot) }
        tag("member-profile-name").assertTextEquals(model.memberName(model.workspaceBots.single { it.id == "bot-2" }))
        topic("member-list", "t0").performClick()
        tag("member-details-sidebar").assertIsDisplayed()
        toggle.performClick()
        resize(613)
        closed()
        resize(1210)
        closed()
        tag("composer-input").assertTextContains("周三安排评审")
    }

    @Test fun adaptiveChatWindow() {
        val model = startTopics(longTitle = true)
        compose.runOnIdle { model.openChat("bot-1", "t0") }
        compose.waitUntil(10_000) { model.viewedConversation == "t0" && !model.busy }
        fun tag(name: String) = compose.onNodeWithTag(name)
        val viewport = InstrumentationRegistry.getArguments().getString("viewport") ?: "phone"
        val phone = viewport in listOf("phone", "split")
        if (phone) {
            tag("rail-Bots").assertDoesNotExist()
            tag("session-tab-bar").assertDoesNotExist()
        } else {
            tag("global-search-open").assertIsDisplayed()
            val tab = tag("session-tab-t0").assertIsSelected().assertIsDisplayed()
            tag("session-tab-close-t0").assertDoesNotExist()
            tab.assertHeightIsEqualTo(48.dp).assertWidthIsAtLeast(48.dp)
            tab.assert(SemanticsMatcher.keyIsDefined(androidx.compose.ui.semantics.SemanticsActions.OnLongClick))
            tag("member-list").assertIsDisplayed()
        }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            compose.waitForIdle()
            captureUxScreenshot("chat-${theme.name}")
            compose.openChatMemberDetails("详情")
            when {
                phone -> tag("member-details-sheet").assertIsDisplayed()
                compose.density.fontScale > 1f -> compose.assertWideMemberDetails()
                usableWidth() >= 1100 -> tag("member-details-sidebar").assertIsDisplayed()
                else -> tag("member-details-dialog").assertIsDisplayed()
            }
            compose.onAllNodesWithTag("member-details").assertCountEquals(1)
            captureUxScreenshot("details-${theme.name}")
            if (theme == Appearance.light) {
                compose.closeChatMemberDetails("收起")
                tag("session-tab-t0").assertIsSelected()
            }
        }
        if (phone) {
            tag("member-details-sheet").performTouchInput { swipeDown() }
            tag("member-details").assertDoesNotExist()
            compose.onNodeWithContentDescription("返回列表").performClick()
            tag("member-list").assertIsDisplayed()
            tag("primary-bottom-nav").assertIsDisplayed()
            return
        }
        compose.closeChatMemberDetails("收起")
        val toggle = tag("conversation-list-toggle")
        toggle.performClick()
        tag("member-list").assertDoesNotExist()
        captureUxScreenshot("toggle")
        toggle.performClick()
        tag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-t2"))
        tag("session-tab-t2").performClick().assertIsSelected()
        tag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-t0"))
        tag("session-tab-t0").performClick().assertIsSelected()
        tag("session-tab-t0").performTouchInput { longClick() }
        tag("session-tab-close-t0").performClick()
        compose.waitUntil(10_000) { model.sessionTabs.entries.none { it.conversation == "t0" } }
        assertTrue(model.book.sessions.any { it.id == "t0" })
        assertNotEquals("t0", model.selection.conversation)
    }

    // External messages in the general preview are deliberately not internal topics.
    private fun startTopics(longTitle: Boolean = false, reads: java.util.concurrent.atomic.AtomicInteger? = null): AppModel {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(english = !longTitle)
        val mains = listOf("bot-1", "bot-2", "bot-3", "secretary").map {
            Conversation("main-$it", it, userId = "preview", isMain = true, beforeCursor = "")
        }
        val titles = if (longTitle) listOf("移动端设计评审和本周发布计划 · Mobile design review", "交付确认", "工作记录", "需求整理")
            else listOf("Planning", "Review", "Notes", "Delivery")
        val topics = titles.mapIndexed { i, title ->
            Conversation("t$i", "bot-1", title, userId = "preview", isMain = false, topicStatus = "active",
                needsYou = i == 1, status = if (i == 2) "running" else "idle", unreadCount = if (i == 0) 0 else 1,
                messages = if (longTitle && i == 0) (1..24).map { n ->
                    Message("assistant", "第 ${n} 项评审记录已经补充到文档里，可以在会上逐项核对。", id = "review-$n")
                } else listOf(Message("assistant", "Update $i", id = "message-$i")), revision = 8, beforeCursor = "")
        }.toMutableList()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                if (path.endsWith("/bots/bot-1/connectors")) reads?.incrementAndGet()
                if (path.contains("/topics?")) {
                    val bot = path.split('/')[4]
                    val rows = topics.filter { it.botId == bot && path.contains("status=active") }
                    return json("main_session" to mains.single { it.botId == bot }.wire(),
                        "items" to rows.map { it.wire() }, "has_more" to false)
                }
                if (path.startsWith("/api/v1/sessions/t") && path.contains("/read")) {
                    require(path.endsWith("through_revision=8") && method == "POST")
                    val index = topics.indexOfFirst { it.id == path.split('/')[4] }
                    topics[index] = topics[index].copy(revision = 9, unreadCount = 0)
                    return topics[index].wire()
                }
                return preview.request(path, method, body).also {
                    if (path.substringBefore('?') == "/api/v1/workspace")
                        it.asJsonObject.add("sessions", gson.toJsonTree((mains + topics).map { row -> row.wire() }))
                }
            }
        }
        compose.runOnIdle { model.changeLanguage(if (longTitle) Language.zh else Language.en); model.changeAppearance(Appearance.dark) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(fixture) } }
        compose.waitUntil(10_000) { model.memberShortcuts("bot-1").size == 4 && !model.busy }
        return model
    }

    @Test fun ringRowsAndViewportSpecificSessionTabs() {
        val model = startTopics()
        fun tag(name: String) = compose.onNodeWithTag(name)
        val wide = compose.onAllNodesWithTag("rail-Bots").fetchSemanticsNodes().isNotEmpty()
        when (InstrumentationRegistry.getArguments().getString("viewport")) {
            "tablet" -> assertTrue(wide)
            "phone" -> assertFalse(wide)
        }
        tag("member-row-secretary").assertHasClickAction().assertTextContains("Ella")
        tag("member-row-bot-1").assertHasClickAction()
        tag("new-chat-bot-1").assertDoesNotExist()
        tag("compose-bot-1").assertDoesNotExist()
        tag("create-pai").assertTouchTarget()
        tag("member-fold-count-bot-1").assertDoesNotExist()
        val avatar = compose.onNodeWithTag("pai-avatar-bot-1", useUnmergedTree = true)
        avatar.assertWidthIsEqualTo(30.dp).assertHeightIsEqualTo(30.dp)
        val heading = tag("member-row-bot-1").fetchSemanticsNode().boundsInRoot
        assertTrue(heading.bottom <= tag("conversation-row-t0").fetchSemanticsNode().boundsInRoot.top)
        for ((theme, palette) in listOf(Appearance.dark to LinearDark, Appearance.light to LinearLight)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            compose.waitForIdle()
            android.os.SystemClock.sleep(350)
            val states = listOf(SessionRingState.CompletedRead, SessionRingState.NeedsYou,
                SessionRingState.Running, SessionRingState.CompletedUnread)
            for ((i, state) in states.withIndex()) {
                val row = hasTestTag("conversation-row-t$i")
                tag("member-list").performScrollToNode(row)
                val text = compose.onNode(hasText(model.memberShortcuts("bot-1")[i].title) and hasAnyAncestor(row), useUnmergedTree = true)
                assertEquals(avatar.fetchSemanticsNode().boundsInRoot.right + 7 * compose.density.density,
                    text.fetchSemanticsNode().boundsInRoot.left, 2f)
                val mark = compose.onNode(hasTestTag("session-ring-t$i") and hasAnyAncestor(row), useUnmergedTree = true)
                if (state == SessionRingState.CompletedRead) {
                    mark.assertDoesNotExist()
                    continue
                }
                mark.assertIsDisplayed()
                if (state == SessionRingState.NeedsYou) mark.assertTextEquals("Needs you")
                else mark.assertContentDescriptionEquals(if (i == 2) "Running, unread" else "Completed, unread")
                val statusBounds = mark.fetchSemanticsNode().boundsInRoot
                val titleBounds = text.fetchSemanticsNode().boundsInRoot
                assertTrue(statusBounds.left >= titleBounds.right || statusBounds.top >= titleBounds.bottom)
                assertSidebarColor(mark, state, palette)
                // The unread dot has a 2dp radius. Exclude antialiased edge pixels at mdpi.
                if (i == 2) assertColor(mark, palette.success, minPixels = (8 * compose.density.density * compose.density.density).toInt())
            }
            captureUxScreenshot("rings-$theme")
        }
        tag("conversation-row-t0").performClick()
        compose.waitUntil(10_000) { model.selection.conversation == "t0" }
        assertCompactComposer()
        assertEquals(listOf("main-bot-1", "t0", "t1", "t2", "t3"), model.sessionTabs.entries.map { it.conversation })
        tag("session-tab-t0").assertIsSelected()
        tag("session-tab-close-main-bot-1").assertDoesNotExist()
        compose.onAllNodes(hasTestTag("session-ring-t0") and hasAnyAncestor(hasTestTag("session-tabs-scroll")),
            useUnmergedTree = true).assertCountEquals(0)
        if (wide) assertTabletPaneLayout(expanded = false)
        else {
            tag("tablet-member-details").assertDoesNotExist()
            tag("phone-member-details").assertTouchTarget()
            tag("primary-bottom-nav").assertDoesNotExist()
        }
        compose.openChatHistory()
        if (wide) assertTabletPaneLayout(expanded = true)
        tag("member-details").assertIsDisplayed()
        compose.closeChatMemberDetails()
        tag("session-tab-t0").performTouchInput { longClick() }
        tag("session-tab-close-t0").performClick()
        compose.waitUntil(10_000) { model.selection.conversation == "main-bot-1" }
        tag("session-tab-t0").assertDoesNotExist()
        assertEquals("t0", model.memberShortcuts("bot-1").first().id)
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
        val inline = usableWidth() >= 1100
        compose.onAllNodesWithTag("member-details-divider").assertCountEquals(if (expanded && inline) 1 else 0)
        if (expanded) compose.assertWideMemberDetails() else compose.onNodeWithTag("member-details").assertDoesNotExist()
        compose.onNodeWithTag("tablet-member-details").assertContentDescriptionEquals(when {
            !inline -> "Details"
            expanded -> "Hide Pai Details"
            else -> "Show Pai Details"
        })
        assertTrue(tabs.right - toggle.right < toggle.width)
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
        val model = startTopics()
        compose.onNodeWithTag("conversation-row-t0").performClick()
        compose.openChatHistory()
        fun row(id: String) = hasTestTag("conversation-row-$id") and hasAnyAncestor(hasTestTag("member-details"))
        fun mark(id: String) = compose.onNode(hasTestTag("session-ring-$id") and hasAnyAncestor(row(id)), useUnmergedTree = true)
        fun read(id: String) {
            compose.onNode(row(id)).performScrollTo()
            compose.onNodeWithTag("session-actions-$id").performClick()
            compose.onNodeWithText("Mark read").performClick()
            compose.waitUntil(10_000) { model.topics.session(id)?.unread == false }
        }
        mark("t0").assertDoesNotExist()
        mark("t1").assertContentDescriptionEquals("Needs you")
        mark("t2").assertContentDescriptionEquals("Running, unread")
        mark("t3").assertContentDescriptionEquals("Completed, unread")
        captureUxScreenshot("rings-details")
        read("t3")
        mark("t3").assertDoesNotExist()
        read("t2")
        mark("t2").assertContentDescriptionEquals("Running")
        read("t1")
        mark("t1").assertContentDescriptionEquals("Needs you")
        assertEquals("t0", model.selection.conversation)
        assertEquals(listOf("t0", "t1", "t2", "t3"), model.memberShortcuts("bot-1").map { it.id })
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

    private fun assertColor(node: SemanticsNodeInteraction, color: Color, minPixels: Int = 13) {
        val pixels = node.captureToImage().toPixelMap()
        val colored = (0 until pixels.width).sumOf { x ->
            (0 until pixels.height).count { y ->
                val pixel = pixels[x, y]
                abs(pixel.red - color.red) < 0.10f && abs(pixel.green - color.green) < 0.10f &&
                    abs(pixel.blue - color.blue) < 0.10f
            }
        }
        assertTrue("Status ring must actually draw the expected color, found $colored pixels", colored >= minPixels)
    }

}
