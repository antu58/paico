package com.paico.mobile

import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class GlobalSearchUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    private val model get() = ViewModelProvider(compose.activity)[AppModel::class.java]
    private fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
    private fun exists(value: String) = compose.onAllNodesWithTag(value, useUnmergedTree = true)
        .fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
    private fun awaitTag(value: String) = compose.waitUntil(10_000) { exists(value) }
    private fun isPhone(): Boolean = exists("primary-bottom-nav") || !exists("rail-Bots")
    private fun openSearch() {
        val english = model.display.english()
        if (exists("rail-Bots")) {
            tag("global-search-open").assertTouchTarget().performClick()
            tag("global-search-dialog").assertIsDisplayed()
            return
        }
        if (!exists("primary-bottom-nav")) {
            val backDesc = if (english) "Back to list" else "返回列表"
            if (compose.onAllNodesWithContentDescription(backDesc).fetchSemanticsNodes().isNotEmpty()) {
                compose.onNodeWithContentDescription(backDesc).performClick()
            } else {
                val back = if (english) "Back" else "返回"
                if (compose.onAllNodesWithContentDescription(back).fetchSemanticsNodes().isNotEmpty()) {
                    compose.onNodeWithContentDescription(back).performClick()
                }
            }
            if (exists("global-search-screen")) return
            awaitTag("primary-bottom-nav")
        }
        tag("global-search-open").assertIsDisplayed().performClick()
        awaitTag("global-search-screen")
        tag("global-search-screen").assertIsDisplayed()
        tag("primary-bottom-nav").assertDoesNotExist()
        compose.onAllNodesWithContentDescription(if (english) "Close search" else "关闭搜索").assertCountEquals(0)
        tag("global-search-open").assertDoesNotExist()
    }
    private fun query(value: String) {
        tag("global-search-query").performTextReplacement(value)
        tag("global-search-query").performImeAction()
    }
    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkChinese() = verify(Language.zh, Appearance.dark)
    @Test fun lightEnglish() = verify(Language.en, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)

    private fun verify(language: Language, theme: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val suffix = "${language.name}-${theme.name}"
        val english = language == Language.en
        val m = model
        compose.waitUntil(10_000) { !m.loading && !m.busy }
        compose.runOnIdle { m.changeLanguage(language); m.changeAppearance(theme) }
        compose.enterPreviewIfSignedOut(m)
        compose.waitUntil(10_000) { m.preview && !m.busy }
        val initialIds = m.book.sessions.map { it.id }.toSet()
        val phone = isPhone()
        val showIme = phone && InstrumentationRegistry.getArguments().getString("ime") == "true"
        if (phone) {
            awaitTag("primary-bottom-nav")
            val expectedOrder = listOf(Page.Bots, Page.Nodes, Page.Notifications, Page.Me)
            assertEquals(expectedOrder, primaryPages)
            val bounds = expectedOrder.map {
                compose.onNodeWithTag("nav-${it.name}").assertTouchTarget().fetchSemanticsNode().boundsInRoot.left
            }
            assertEquals(bounds.sorted(), bounds)
            tag("nav-Tasks").assertDoesNotExist()
            val expectedLabels = if (english) listOf("Chats", "Devices", "Notifications", "Me")
            else listOf("对话", "设备", "通知", "我的")
            expectedOrder.zip(expectedLabels).forEach { (page, label) ->
                val tab = compose.onNodeWithTag("nav-${page.name}")
                if (english && page == Page.Notifications) tab.assert(hasText(label) or hasContentDescription(label))
                else tab.assertTextEquals(label)
            }
            val layouts = mutableListOf<androidx.compose.ui.text.TextLayoutResult>()
            tag("nav-Notifications").assertIsDisplayed()
            compose.onNode((hasText(expectedLabels[2]) or hasText("Alerts")) and
                hasAnyAncestor(hasTestTag("nav-Notifications")), useUnmergedTree = true)
                .performSemanticsAction(androidx.compose.ui.semantics.SemanticsActions.GetTextLayoutResult) { it(layouts) }
            assertFalse(layouts.single().isLineEllipsized(0))
            assertTrue(tag("global-search-open").assertTouchTarget().fetchSemanticsNode().boundsInRoot.right <=
                tag("create-pai").fetchSemanticsNode().boundsInRoot.left)
            tag("notification-bell").assertDoesNotExist()
            compose.runOnIdle {
                m.receiveNotification(WorkspaceEvent("event", "notification.created", "failure",
                    json("id" to "failure", "kind" to "transfer.failed", "status" to "pending",
                        "title" to "文件传输失败", "title_en" to "File transfer failed")))
            }
            tag("notification-pending-dot").assertIsDisplayed()
            tag("nav-Notifications").performClick()
            tag("notification-center").assertIsDisplayed()
            tag("notification-pending-dot").assertIsDisplayed()
            captureUxScreenshot("notifications-$suffix")
            compose.runOnIdle {
                m.receiveNotification(WorkspaceEvent("resolved", "notification.updated", "failure",
                    json("id" to "failure", "status" to "dismissed")))
            }
            tag("notification-pending-dot").assertDoesNotExist()
            tag("nav-Bots").performClick()
            awaitTag("member-list")
            tag("notification-center").assertDoesNotExist()
            tag("nav-Bots").assertIsSelected()
            tag("global-search-open").assertIsDisplayed()
            compose.waitForIdle()
            captureUxScreenshot("global-search-$suffix-chats-list")
            // Tasks & Devices phone top bars must also NOT have a global search button.
            tag("nav-Me").performClick()
            val entry = compose.onNodeWithTag("me-entry-Tasks")
            val needsYou = if (english) "Needs You" else "待你处理"
            entry.assertTouchTarget().assertTextEquals(if (english) "Tasks" else "任务").assert(hasStateDescription(needsYou))
            assertTrue(tag("usage-entry").fetchSemanticsNode().boundsInRoot.bottom <= entry.fetchSemanticsNode().boundsInRoot.top)
            captureUxScreenshot("me-tasks-$suffix")
            entry.performClick()
            tag("primary-bottom-nav").assertDoesNotExist()
            tag("global-search-open").assertDoesNotExist()
            tag("tasks-filter").performClick()
            tag("tasks-filter-needs-you").performClick()
            val pending = tag("structured-task-link-task-preview-config")
            val top = pending.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top
            captureUxScreenshot("me-filtered-$suffix")
            pending.performClick()
            tag("task-detail").assertIsDisplayed()
            captureUxScreenshot("me-detail-$suffix")
            compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
            assertEquals(top, pending.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top, 1f)
            compose.onNodeWithTag("tasks-filter").assertTextContains(needsYou)
            compose.onNodeWithContentDescription(if (english) "Back" else "返回").performClick()
            tag("nav-Me").assertIsSelected()
            entry.assert(hasStateDescription(needsYou))
            captureUxScreenshot("me-return-$suffix")
            tag("nav-Nodes").performClick()
            compose.waitForIdle()
            tag("global-search-open").assertDoesNotExist()
            tag("nav-Bots").performClick()
            compose.waitForIdle()
        }
        openSearch()
        tag("search-filter-row").assertDoesNotExist()
        tag("search-scope-all").assertDoesNotExist()
        captureUxScreenshot("global-search-$suffix-tab-empty")
        val emptyHeight = tag("global-search-query").fetchSemanticsNode().boundsInRoot.height
        tag("global-search-query").assertIsFocused()
        if (showIme) {
            val window = compose.activity.window
            val ime = android.view.WindowInsets.Type.ime()
            compose.waitUntil(5_000) { window.decorView.rootWindowInsets.getInsets(ime).bottom > 120 * compose.density.density }
            compose.waitUntil(5_000) { tag("search-empty").fetchSemanticsNode().boundsInRoot.bottom <=
                window.decorView.height - window.decorView.rootWindowInsets.getInsets(ime).bottom + 1 }
            compose.waitForIdle()
        }
        captureUxScreenshot("global-search-$suffix-focused")
        if (showIme) {
            tag("global-search-query").performTextReplacement("搜索 Search")
            awaitTag("search-results")
            captureUxScreenshot("global-search-$suffix-typing")
        }
        query("river-no-match")
        awaitTag("search-no-results")
        captureUxScreenshot("global-search-$suffix-no-match")
        tag("global-search-clear").performClick()
        tag("search-empty").assertIsDisplayed()
        query("搜索 Search")
        awaitTag("search-results")
        tag("search-hit-message-m-search-recent").assertIsDisplayed()
        compose.onNodeWithTag("search-scope-all").assertTextContains(if (english) "All 7" else "全部 7")
        tag("global-search-clear").assertTouchTarget()
        assertEquals(emptyHeight, tag("global-search-query").fetchSemanticsNode().boundsInRoot.height, 0.5f)
        captureUxScreenshot("global-search-$suffix-results")
        SearchScope.entries.forEach { tag("search-scope-${it.wire}").performScrollTo().assertTouchTarget() }
        tag("search-scope-messages").performScrollTo()
        tag("search-scope-messages").performClick()
        awaitTag("search-hit-message-m-search-history")
        compose.onNodeWithTag("search-scope-messages").assertTextContains(if (english) "Messages 3" else "消息 3")
        tag("search-filters").assertTouchTarget().performClick()
        tag("search-member-bot-2").performScrollTo().performClick()
        tag("search-channel-manual").performScrollTo().performClick()
        tag("search-member-bot-2").assertIsSelected()
        tag("search-channel-manual").assertIsSelected()
        captureUxScreenshot("global-search-$suffix-filters")
        tag("search-apply").performScrollTo().performClick()
        awaitTag("search-hit-message-m-search-history")
        tag("search-hit-message-m-search-recent").assertDoesNotExist()
        tag("search-hit-message-m-search-feishu").assertDoesNotExist()
        captureUxScreenshot("global-search-$suffix-filtered")
        tag("search-hit-message-m-search-history").performClick()
        compose.waitUntil(10_000) { m.page == Page.Bots && m.selection.conversation == "s-search-history" && !m.globalSearchOpen }
        assertEquals("bot-2", m.selection.bot)
        if (phone) tag("global-search-open").assertDoesNotExist()
        awaitTag("search-message-highlight-m-search-history")
        tag("search-message-highlight-m-search-history").assertIsDisplayed()
        captureUxScreenshot("global-search-$suffix-history-jump")
        compose.waitUntil(10_000) { m.searchMessageTarget == null && !m.busy }
        openSearch()
        awaitTag("search-hit-message-m-search-history")
        tag("search-clear-member").performScrollTo().performClick()
        tag("search-clear-member").assertDoesNotExist()
        tag("search-clear-filters").performClick()
        tag("search-filter-row").assertDoesNotExist()
        awaitTag("search-results")
        compose.onNodeWithTag("search-scope-all").assertTextContains(if (english) "All 7" else "全部 7")
        captureUxScreenshot("global-search-$suffix-returned")
        tag("search-scope-sessions").performScrollTo().performClick()
        awaitTag("search-hit-session-s-search-feishu")
        tag("search-hit-session-s-search-feishu").performClick()
        compose.waitUntil(10_000) { m.page == Page.Bots && m.selection.conversation == "s-search-feishu" && !m.globalSearchOpen && !m.busy }
        assertTrue(m.book.sessions.single { it.id == m.selection.conversation }.closedAt.isNotBlank())
        if (phone) tag("global-search-open").assertDoesNotExist()
        tag("message-m-search-feishu").assertIsDisplayed()
        captureUxScreenshot("global-search-$suffix-closed-chat")
        assertEquals(initialIds, m.book.sessions.map { it.id }.toSet())
        openSearch()
        awaitTag("search-results")
        tag("search-scope-tasks").performScrollTo().performClick()
        val history = "search-hit-task-task-preview-history"
        awaitTag(history)
        captureUxScreenshot("global-search-$suffix-task-result")
        tag(history).performClick()
        awaitTag("task-detail")
        assertEquals("done", m.taskDetail?.status)
        assertFalse(m.workspace.tasks.any { it.code == "T-005" })
        compose.onNodeWithText("T-005").assertIsDisplayed()
        captureUxScreenshot("global-search-$suffix-task-detail")
        compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        awaitTag(history)
        tag(history).assertIsSelected().assertIsDisplayed()
        tag("search-scope-tasks").assertIsSelected()
        if (phone) {
            val top = tag(history).fetchSemanticsNode().boundsInRoot.top
            compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
            tag("nav-Me").performClick()
            tag("nav-Me").assertIsSelected()
            tag("nav-Bots").performClick()
            openSearch()
            tag("global-search-query").performImeAction()
            awaitTag(history)
            tag("search-scope-tasks").assertIsSelected()
            assertEquals(top, tag(history).assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top, 1f)
        }
        tag("global-search-query").assertTextContains("搜索 Search")
    }

    @Test fun foldResizeKeepsSearchAndPosition() {
        val m = model
        compose.waitUntil(10_000) { !m.loading && !m.busy }
        val preview = PreviewEndpoint(english = true)
        val reads = java.util.concurrent.atomic.AtomicInteger()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.startsWith("/api/v1/search?")) reads.incrementAndGet()
                return preview.request(path, method, body)
            }
        }
        compose.startPostLoginFlow { compose.runOnIdle { m.changeLanguage(Language.en); m.enterPreview(fixture) } }
        compose.waitUntil(10_000) { m.preview && !m.busy }
        val available = compose.activity.windowManager.currentWindowMetrics.bounds.width() / compose.density.density
        org.junit.Assume.assumeTrue(exists("rail-Bots") && available >= 660)
        val pane = (available - 12).dp / 2
        val width = mutableStateOf(344.dp)
        val fold = mutableStateOf<WorkspaceFold?>(null)
        compose.runOnIdle {
            compose.activity.setContent {
                LinearTheme(dark = false) {
                    Box(Modifier.wrapContentWidth().width(width.value)) { AppShell(m, fold.value) }
                }
            }
        }
        openSearch()
        query("搜索 Search")
        awaitTag("search-results")
        tag("search-results").performScrollToKey("task-task-preview-release")
        val task = tag("search-hit-task-task-preview-release")
        val y = task.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top
        task.performClick()
        awaitTag("task-detail")
        compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        awaitTag("search-results")
        assertEquals(y, task.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top, 2f)
        captureUxScreenshot("search-outer-return")
        for (size in listOf(613, 614, 344)) {
            compose.runOnIdle { width.value = size.dp }
            awaitTag(if (size < 614) "global-search-screen" else "global-search-dialog")
            awaitTag("search-results")
            tag("global-search-query").assertTextContains("搜索 Search")
            captureUxScreenshot("search-resize-$size")
        }
        compose.runOnIdle {
            width.value = available.dp
            fold.value = WorkspaceFold(true, pane, pane + 12.dp)
        }
        awaitTag("search-results")
        tag("global-search-screen").assertWidthIsEqualTo(pane)
        assertEquals(1, reads.get())
        compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        awaitTag("rail-Bots")
        tag("rail-Tasks").performClick()
        tag("rail-Tasks").assertIsSelected()
        openSearch()
        awaitTag("search-results")
        tag("global-search-dialog").assertWidthIsEqualTo(pane)
        captureUxScreenshot("search-inner")
        tag("search-filters").performClick()
        tag("search-apply").performScrollTo().assertIsDisplayed()
        captureUxScreenshot("search-fold-filters")
        tag("search-apply").performClick()
        compose.runOnIdle { fold.value = null; width.value = 344.dp }
        awaitTag("global-search-screen")
        awaitTag("search-results")
        tag("global-search-query").assertTextContains("搜索 Search")
        compose.runOnIdle { width.value = available.dp }
        awaitTag("global-search-dialog")
        compose.onNodeWithContentDescription("Close search").performClick()
        tag("rail-Tasks").assertIsSelected()
        tag("tasks-query").performTextReplacement("T-001")
        tag("tasks-query").performImeAction()
        tag("structured-task-link-task-preview-release").performClick()
        compose.runOnIdle { width.value = 344.dp }
        tag("task-detail").assertIsDisplayed()
        compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        tag("tasks-query").assertTextContains("T-001")
        tag("primary-bottom-nav").assertDoesNotExist()
        captureUxScreenshot("tasks-outer")
        compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
        tag("nav-Me").assertIsSelected()
        tag("me-entry-Tasks").performClick()
        compose.runOnIdle { width.value = available.dp }
        tag("rail-Tasks").assertIsSelected()
        tag("tasks-query").assertTextContains("T-001")
        tag("notification-bell").performClick()
        awaitTag("notification-center")
        compose.runOnIdle { width.value = 613.dp }
        awaitTag("nav-Notifications")
        tag("nav-Notifications").assertIsSelected()
        captureUxScreenshot("notifications-outer")
        compose.runOnIdle { width.value = 614.dp }
        awaitTag("notification-center")
        captureUxScreenshot("notifications-inner")
        compose.runOnIdle { m.notificationOpen = false }
        tag("rail-Tasks").assertIsSelected()
        tag("tasks-query").assertTextContains("T-001")
        compose.runOnIdle { m.page = Page.Me; fold.value = WorkspaceFold(true, pane, pane + 12.dp); width.value = available.dp }
        tag("rail-Tasks").assertIsDisplayed()
        for (page in listOf(Page.Tasks, Page.Skills, Page.Mcp)) tag("me-entry-$page").assertDoesNotExist()
    }

    @Test fun rotateTaskDetail() {
        val m = model
        compose.waitUntil(10_000) { !m.loading && !m.busy }
        compose.enterPreviewIfSignedOut(m)
        tag("nav-Me").performClick()
        tag("me-entry-Tasks").performClick()
        tag("all-tasks").performScrollToKey("task-preview-notes")
        val task = tag("structured-task-link-task-preview-notes")
        val top = task.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top
        task.performClick()
        val automation = InstrumentationRegistry.getInstrumentation().uiAutomation
        try {
            for (angle in listOf(android.app.UiAutomation.ROTATION_FREEZE_90, android.app.UiAutomation.ROTATION_FREEZE_0)) {
                check(automation.setRotation(angle))
                compose.waitUntil(10_000) { compose.activity.display?.rotation == angle }
                automation.waitForIdle(500, 5_000)
                tag("task-detail").assertIsDisplayed()
                compose.onNodeWithText("T-007").assertIsDisplayed()
                captureUxScreenshot("task-rotation-$angle")
            }
            compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
            tag("rail-Tasks").assertDoesNotExist()
            assertEquals(top, task.assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top, 1f)
            compose.runOnIdle { compose.activity.onBackPressedDispatcher.onBackPressed() }
            tag("nav-Me").assertIsSelected()
        } finally {
            automation.setRotation(android.app.UiAutomation.ROTATION_UNFREEZE)
        }
    }

    @Test fun shortRailWithKeyboard() {
        val m = model
        compose.waitUntil(10_000) { !m.loading && !m.busy }
        compose.enterPreviewIfSignedOut(m)
        awaitTag("rail-Tasks")
        tag("rail-Tasks").performScrollTo().performClick()
        tag("tasks-query").performClick().assertIsFocused()
        val window = compose.activity.window.decorView
        fun imeHeight() = window.rootWindowInsets.getInsets(android.view.WindowInsets.Type.ime()).bottom
        compose.waitUntil(5_000) { imeHeight() > 120 * compose.density.density }
        val tags = listOf("global-search-open", "rail-Bots", "rail-Nodes", "rail-Tasks", "rail-Skills", "rail-Mcp")
        val user = tag("tablet-user-menu-trigger")
        val bell = tag("notification-bell")
        for (id in tags) {
            val bounds = tag(id).performScrollTo().assertTouchTarget().fetchSemanticsNode().boundsInRoot
            val bottom = user.assertTouchTarget().fetchSemanticsNode().boundsInRoot.bottom
            assertTrue(bottom <= window.height - imeHeight() + 1)
            assertTrue(bounds.bottom <= bell.assertTouchTarget().fetchSemanticsNode().boundsInRoot.top)
            if (id == tags.first() || id == tags.last()) captureUxScreenshot("keyboard-$id")
        }
        user.performClick()
        tag("tablet-user-menu").assertIsDisplayed()
    }

    @Test fun emptyWorkspace() {
        val m = model
        val preview = PreviewEndpoint(false)
        var completed = false
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/tasks?status=all") return json("tasks" to
                    if (completed) listOf(json("id" to "done", "status" to "done")) else emptyList())
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    listOf("bots", "nodes", "sessions", "tasks", "connectors", "skills").forEach {
                        result.asJsonObject.add(it, com.google.gson.JsonArray())
                    }
                }
                return result
            }
        }
        compose.waitUntil(10_000) { !m.loading && !m.busy }
        compose.runOnIdle { m.enterPreview(endpoint) }
        compose.waitUntil(10_000) { m.preview && !m.busy }
        listOf(Language.zh to Appearance.light, Language.en to Appearance.dark).forEach { (language, theme) ->
            compose.runOnIdle { m.changeLanguage(language); m.changeAppearance(theme) }
            for ((page, scene) in listOf(Page.Bots to River.Call, Page.Nodes to River.Crossing, Page.Tasks to River.Summit)) {
                if (page == Page.Tasks && isPhone()) {
                    tag("nav-Me").performClick()
                    compose.onNodeWithTag("me-entry-Tasks").assertTextEquals(if (language == Language.en) "Tasks" else "任务")
                    captureUxScreenshot("me-without-pending-$theme")
                    tag("me-entry-Tasks").performClick()
                } else compose.runOnIdle { m.page = page }
                awaitTag("river-$scene")
                if (page == Page.Tasks && !isPhone()) {
                    compose.onNodeWithText(if (language == Language.en) "No task selected" else "未选择任务").assertIsDisplayed()
                }
                val panel = when (page) {
                    Page.Bots -> "member-list-empty"
                    Page.Nodes -> "node-list-empty"
                    else -> "tasks-empty"
                }
                val area = tag(panel).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
                val art = tag("river-$scene").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
                assertEquals(area.center.x, art.center.x, 2f)
                assertTrue(art.top > area.top && art.bottom < area.bottom)
                assertTrue(art.width / compose.density.density in 113f..260f)
                captureUxScreenshot("river-$scene-$theme")
            }
            compose.onNodeWithText(if (language == Language.en) "No tasks yet" else "暂无任务").assertIsDisplayed()
            tag("tasks-query").performTextReplacement("xyz")
            awaitTag("river-Drift")
            tag("tasks-clear").performClick()
            awaitTag("tasks-empty")
            if (isPhone()) androidx.test.espresso.Espresso.pressBack()
            compose.runOnIdle { m.page = Page.Skills }
            awaitTag("resource-empty-skill")
            tag("river-Summit").assertIsDisplayed()
            captureUxScreenshot("river-skills-$theme")
            if (isPhone()) {
                androidx.test.espresso.Espresso.pressBack()
                tag("nav-Notifications").performClick()
                awaitTag("river-Drift")
                captureUxScreenshot("river-notifications-$theme")
            }
        }
        completed = true
        compose.runOnIdle { m.page = Page.Nodes }
        compose.runOnIdle { m.page = Page.Tasks }
        awaitTag("tasks-empty")
        compose.onNodeWithText("No open tasks").assertIsDisplayed()
    }

    @Test fun staleAndMissingCachedHistoryAndCancellation() {
        val m = model
        val preview = PreviewEndpoint(true)
        val requests = mutableListOf<String>()
        var slowCanceled = false
        var failOnce = true
        var deleteOnOpen = false
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                requests += "$method $path"
                if (path == "/api/v1/tasks?status=all&task_id=task-preview-history") return json("tasks" to emptyList<Task>())
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    val snapshot = preview.request(path, method, body).asJsonObject
                    snapshot.add("sessions", gson.toJsonTree(snapshot.rows("sessions").filterNot { it.str("id") == "s-search-history" }))
                    return snapshot
                }
                if (path.startsWith("/api/v1/search?q=retry") && failOnce) {
                    failOnce = false
                    throw java.io.IOException()
                }
                if (path.startsWith("/api/v1/search?q=slow")) {
                    try { delay(5_000) } catch (e: CancellationException) { slowCanceled = true; throw e }
                }
                if (deleteOnOpen && path == "/api/v1/bots/bot-2/sessions") {
                    deleteOnOpen = false
                    preview.request("/api/v1/sessions/s-search-feishu", "DELETE", null)
                }
                return preview.request(path, method, body)
            }
        }
        compose.waitUntil(10_000) { !m.loading && !m.busy }
        compose.startPostLoginFlow { compose.runOnIdle { m.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { m.preview && !m.busy }
        assertFalse(m.book.sessions.any { it.id == "s-search-history" })
        openSearch()
        query("😀".repeat(201))
        tag("search-length-error").assertIsDisplayed()
        query("retry-no-match-737")
        awaitTag("search-retry")
        tag("search-no-results").assertDoesNotExist()
        tag("search-retry").performClick()
        awaitTag("search-no-results")
        query("slow")
        compose.waitUntil(10_000) { requests.any { it.startsWith("GET /api/v1/search?q=slow") } }
        query("搜索 Search")
        awaitTag("search-hit-message-m-search-history")
        assertTrue(slowCanceled)
        tag("search-hit-message-m-search-history").performClick()
        compose.waitUntil(10_000) { m.page == Page.Bots && m.selection.conversation == "s-search-history" && !m.busy }
        assertTrue(requests.any { it == "GET /api/v1/bots/bot-2/sessions" })
        assertTrue(requests.any { it == "GET /api/v1/sessions/s-search-history/messages?message_limit=48" })
        assertFalse(requests.any { it == "POST /api/v1/bots/bot-2/sessions" })
        compose.waitUntil(10_000) { m.searchMessageTarget == null }
        openSearch()
        query("搜索 Search")
        awaitTag("search-hit-message-m-search-feishu")
        deleteOnOpen = true
        tag("search-hit-message-m-search-feishu").performScrollTo().performClick()
        awaitTag("search-open-error")
        awaitTag("search-results")
        tag("search-hit-message-m-search-feishu").assertDoesNotExist()
        assertEquals("s-search-history", m.selection.conversation)
        tag("search-scope-tasks").performScrollTo().performClick()
        query("t-005")
        awaitTag("search-hit-task-task-preview-history")
        tag("search-hit-task-task-preview-history").performClick()
        awaitTag("search-open-error")
        assertTrue(requests.contains("GET /api/v1/tasks?status=all&task_id=task-preview-history"))
        assertNull(m.taskDetail)
        assertEquals("s-search-history", m.selection.conversation)
    }
}
