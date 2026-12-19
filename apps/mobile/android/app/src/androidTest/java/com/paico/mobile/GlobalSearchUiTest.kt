package com.paico.mobile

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
            awaitTag("primary-bottom-nav")
        }
        tag("nav-Search").assertIsDisplayed().performClick()
        awaitTag("global-search-screen")
        tag("global-search-screen").assertIsDisplayed()
        tag("primary-bottom-nav").assertIsDisplayed()
        compose.onAllNodesWithContentDescription(if (english) "Close search" else "关闭搜索").assertCountEquals(0)
        tag("global-search-open").assertDoesNotExist()
    }
    private fun query(value: String) {
        tag("global-search-query").performTextReplacement(value)
        tag("global-search-query").performImeAction()
    }
    private fun resetFilters() {
        tag("search-scope-all").performScrollTo().performClick()
        tag("search-filter-member").performScrollTo().assertTouchTarget().performClick()
        tag("search-member-all").performClick()
        tag("search-filter-channel").performScrollTo().assertTouchTarget().performClick()
        tag("search-channel-all").performClick()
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
        if (phone) {
            awaitTag("primary-bottom-nav")
            val expectedOrder = listOf(Page.Bots, Page.Tasks, Page.Nodes, Page.Search, Page.Me)
            assertEquals(expectedOrder, primaryPages)
            val bounds = expectedOrder.map {
                compose.onNodeWithTag("nav-${it.name}").assertIsDisplayed().fetchSemanticsNode().boundsInRoot.left
            }
            assertEquals(bounds.sorted(), bounds)
            val expectedLabels = if (english) listOf("Chats", "Tasks", "Devices", "Search", "Me")
            else listOf("对话", "任务", "设备", "搜索", "我的")
            expectedOrder.zip(expectedLabels).forEach { (page, label) ->
                compose.onNodeWithTag("nav-${page.name}").assertTextEquals(label)
            }
            // Phone Chats list top bar must NOT have a global search button.
            tag("global-search-open").assertDoesNotExist()
            captureUxScreenshot("global-search-$suffix-chats-list")
            // Tasks & Devices phone top bars must also NOT have a global search button.
            tag("nav-Tasks").performClick()
            compose.waitForIdle()
            tag("global-search-open").assertDoesNotExist()
            tag("nav-Nodes").performClick()
            compose.waitForIdle()
            tag("global-search-open").assertDoesNotExist()
            tag("nav-Bots").performClick()
            compose.waitForIdle()
        }
        openSearch()
        captureUxScreenshot("global-search-$suffix-tab-empty")
        val emptyHeight = tag("global-search-query").fetchSemanticsNode().boundsInRoot.height
        tag("global-search-query").performClick().assertIsFocused()
        captureUxScreenshot("global-search-$suffix-focused")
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
        compose.onNodeWithTag("search-filter-member").assertTextContains(if (english) "All Pais" else "全部派派")
        tag("search-filter-member").performScrollTo().assertTouchTarget().performClick()
        tag("search-member-bot-2").performClick()
        tag("search-filter-channel").performScrollTo().assertTouchTarget().performClick()
        tag("search-channel-manual").performClick()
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
        if (phone) resetFilters()
        query("搜索 Search")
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
        query("搜索 Search") // project hits include shared notes and group context
        tag("search-scope-projects").performScrollTo().performClick()
        awaitTag("search-hit-project-p-1")
        captureUxScreenshot("global-search-$suffix-project-result")
        tag("search-hit-project-p-1").performClick()
        compose.waitUntil(10_000) { m.page == Page.Projects && !m.globalSearchOpen }
        awaitTag("project-detail-p-1")
        compose.onNodeWithText(if (english) "PaiCo" else "派派协作").assertIsDisplayed()
        compose.onNodeWithTag("project-detail-code").assertIsDisplayed().assertTextEquals("P-003")
        compose.onNodeWithText("PG-001").assertDoesNotExist()
        captureUxScreenshot("global-search-$suffix-project-detail")
    }

    @Test fun staleAndMissingCachedHistoryAndCancellation() {
        val m = model
        val preview = PreviewEndpoint(true)
        val requests = mutableListOf<String>()
        var slowCanceled = false
        var deleteOnOpen = false
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                requests += "$method $path"
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    val snapshot = preview.request(path, method, body).asJsonObject
                    snapshot.add("sessions", gson.toJsonTree(snapshot.rows("sessions").filterNot { it.str("id") == "s-search-history" }))
                    return snapshot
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
        query("slow")
        compose.waitUntil(10_000) { requests.any { it.startsWith("GET /api/v1/search?q=slow") } }
        query("搜索 Search")
        awaitTag("search-hit-message-m-search-history")
        assertTrue(slowCanceled)
        tag("search-hit-message-m-search-history").performClick()
        compose.waitUntil(10_000) { m.page == Page.Bots && m.selection.conversation == "s-search-history" && !m.busy }
        assertTrue(requests.any { it == "GET /api/v1/bots/bot-2/sessions" })
        assertTrue(requests.any { it == "GET /api/v1/sessions/s-search-history/messages" })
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
        tag("search-scope-projects").performScrollTo().performClick()
        awaitTag("search-hit-group-g-1")
        tag("search-hit-group-g-1").performClick()
        compose.waitUntil(10_000) { m.page == Page.Projects && !m.globalSearchOpen }
        awaitTag("project-detail-g-1")
        compose.onNodeWithTag("project-detail-code").assertIsDisplayed().assertTextEquals("PG-001")
    }
}
