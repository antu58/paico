package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.*
import androidx.compose.ui.Modifier
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class TopicsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun navigation() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val fixture = PreviewEndpoint(false)
        val mains = (1..3).map { Conversation("m$it", "bot-$it", userId = "preview", isMain = true, beforeCursor = "") } +
            Conversation("sec", "secretary", userId = "preview", isMain = true, beforeCursor = "")
        val rows = (1..5).map {
            Conversation("t$it", "bot-1", if (it <= 2) "日程" else "跨团队沟通与项目进度汇报及后续安排 $it",
                userId = "preview", isMain = false, topicStatus = "active", beforeCursor = "",
                unreadCount = if (it == 1) 0 else 1, needsYou = it == 4, status = if (it >= 3) "running" else "idle",
                messages = if (it != 1) emptyList() else (1..40).map { n -> Message("assistant", "- 项目进展 $n\n- 评审记录 $n", "msg-$n") })
        } + Conversation("single", "bot-2", "行程", userId = "preview", isMain = false, topicStatus = "active", beforeCursor = "")
        val writes = mutableListOf<String>()
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.contains("/topics?")) {
                    val id = path.split('/')[4]
                    val limit = path.substringAfter("limit=").substringBefore('&').toInt()
                    val offset = path.substringAfter("offset=").toInt()
                    val items = rows.filter { it.botId == id && path.contains("status=active") }
                    return json("main_session" to mains.single { it.botId == id }.wire(),
                        "items" to items.drop(offset).take(limit).map { it.wire() }, "has_more" to (offset + limit < items.size))
                }
                if (path.startsWith("/api/v1/sessions/") && method != "GET") {
                    writes.add(path)
                    return json()
                }
                return fixture.request(path, method, body).also {
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        it.asJsonObject.add("sessions", gson.toJsonTree((mains + rows).map { row -> row.wire() }))
                    }
                }
            }
        }
        var dark by mutableStateOf(false)
        var outer by mutableStateOf(false)
        var fold by mutableStateOf<WorkspaceFold?>(null)
        compose.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, if (dark) 1.4f else 1f)) {
                LinearTheme(dark) {
                    SideEffect {
                        val window = compose.activity.window
                        androidx.core.view.WindowCompat.getInsetsController(window, window.decorView).isAppearanceLightStatusBars = !dark
                    }
                    if (!model.preview) AuthStateContent(model) else {
                        Box(Modifier.wrapContentWidth().widthIn(max = if (outer) 320.dp else Dp.Infinity)) { AppShell(model, fold) }
                    }
                }
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(endpoint) }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun exists(id: String) = compose.onAllNodesWithTag(id).fetchSemanticsNodes().isNotEmpty()
        fun await(id: String) = compose.waitUntil(10_000) { exists(id) }
        fun shot(id: String) {
            compose.waitForIdle()
            android.os.SystemClock.sleep(350)
            captureUxScreenshot("navigation-$id")
        }
        fun bounds(id: String) = tag(id).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        fun ids() = model.sessionTabs.entries.map { it.conversation }
        fun openTab(id: String) = tag("session-tabs-scroll").performScrollToNode(hasTestTag("session-tab-$id"))
        await("conversation-row-t4")
        val wide = exists("rail-Bots")
        tag("conversation-row-t5").assertDoesNotExist()
        if (wide) {
            assertTrue(bounds("notification-bell").bottom <= bounds("tablet-user-menu-trigger").top + 1f)
            tag("notification-bell").performClick()
            tag("notification-center").assertIsDisplayed()
            shot("notices")
            compose.runOnIdle { model.notificationOpen = false }
        }
        shot("list")
        tag("member-row-bot-1").performClick()
        await("session-tab-m1")
        tag("primary-bottom-nav").assertDoesNotExist()
        assertEquals(listOf("m1", "t1", "t2", "t3", "t4"), ids())
        val x = bounds("session-tab-m1").left
        tag("session-tab-m1").assertIsSelected()
        tag("session-tab-close-m1").assertDoesNotExist()
        tag("session-title-menu").assertDoesNotExist()
        shot("main")
        compose.runOnIdle { model.updateComposerText(model.selection, "主行草稿") }
        tag("session-tab-t1").performClick()
        if (wide) tag("member-row-bot-1").assert(hasText("草稿").not())
        tag("chat-history").performScrollToIndex(8)
        tag("message-msg-9").assertIsDisplayed()
        if (!wide) {
            assertTrue(bounds("chat-history").top - bounds("session-tab-m1").bottom >= 4 * compose.density.density)
            shot("list-scroll")
            tag("phone-member-details").assertContentDescriptionEquals("详情").assertTouchTarget().performClick()
            await("member-details")
            shot("details")
            compose.closeChatMemberDetails("收起")
            await("session-tab-t1")
            tag("session-tab-t1").assertIsSelected()
            tag("message-msg-9").assertIsDisplayed()
            shot("returned")
        }
        compose.runOnIdle { model.updateComposerText(model.selection, "草稿内容") }
        tag("session-tab-m1").performClick()
        tag("composer-input").assertTextContains("主行草稿")
        if (wide) tag("conversation-row-t1").assertTextContains("草稿")
        if (!wide) {
            val offset = bounds("session-tab-t1").width
            tag("session-tabs-scroll").performSemanticsAction(SemanticsActions.ScrollBy) { it(offset, 0f) }
            tag("session-tab-close-t1").assertDoesNotExist()
        }
        tag("session-tabs-scroll").performTouchInput { swipeLeft() }
        assertEquals(listOf("m1", "t1", "t2", "t3", "t4"), ids())
        assertEquals(x, bounds("session-tab-m1").left, 1f)
        openTab("t4")
        tag("session-tab-t4").performClick()
        tag("session-tab-t4").assertIsSelected()
        tag("session-tab-close-t4").assertDoesNotExist()
        val width = bounds("session-tab-t4").width / compose.density.density
        println("selected width $width dp, main x ${x / compose.density.density} dp")
        assertTrue(width <= 201f)
        tag("session-tab-t4").assertTouchTarget()
        assertEquals(x, bounds("session-tab-m1").left, 1f)
        shot("scrolled")
        if (wide) {
            val row = tag("conversation-row-t4").assertIsSelected().fetchSemanticsNode().boundsInRoot
            val pixels = compose.onRoot().captureToImage().toPixelMap()
            for (x in listOf(row.left.toInt() + 3, row.right.toInt() - 3)) {
                assertEquals(LinearLight.workspaceSelection, pixels[x, row.center.y.toInt()])
            }
        }
        openTab("t1")
        tag("session-tab-t1").performClick()
        tag("composer-input").assertTextContains("草稿内容")
        tag("message-msg-9").assertIsDisplayed()
        val before = writes.toList()
        tag("session-tabs-scroll").performScrollToIndex(1)
        tag("session-tab-t2").performTouchInput { longClick() }
        tag("session-tab-close-t2").assertTouchTarget().performClick()
        assertEquals("t1", model.selection.conversation)
        assertEquals(before, writes)
        tag("session-tabs-scroll").performScrollToIndex(0)
        tag("session-tab-t1").performTouchInput { longClick() }
        tag("session-tab-close-t1").assertTouchTarget().performClick()
        assertEquals("t4", model.selection.conversation)
        tag("session-tab-m1").performClick()
        for (id in listOf("t3", "t4")) {
            tag("session-tabs-scroll").performScrollToIndex(0)
            tag("session-tab-$id").performTouchInput { longClick() }
            tag("session-tab-close-$id").assertTouchTarget().performClick()
        }
        compose.runOnIdle { model.topics.receive(null); model.selectBot("bot-1") }
        compose.waitUntil(5_000) { model.topics.list("bot-1")?.revision == model.topics.revision("bot-1") }
        assertEquals(listOf("m1"), ids())
        tag("session-tab-m1").assertDoesNotExist()
        shot("closed")
        compose.openChatHistory("详情")
        await("topic-more")
        tag("topic-more").performScrollTo().performClick()
        compose.waitUntil(10_000) { model.topics.list("bot-1")?.ids?.lastOrNull() == "t5" }
        val fifth = compose.onNode(hasTestTag("conversation-row-t5") and hasAnyAncestor(hasTestTag("member-details")))
        fifth.performScrollTo().performClick()
        if (exists("member-details")) compose.closeChatMemberDetails("收起")
        await("session-tab-t5")
        tag("session-tab-t5").assertIsSelected()
        assertEquals(rows.take(4).map { it.id }, model.memberShortcuts("bot-1").map { it.id })
        compose.runOnIdle { dark = true; model.changeLanguage(Language.en) }
        shot("dark")
        if (wide) {
            compose.runOnIdle {
                model.updateComposerText(model.selection, "Outer")
                outer = true
            }
            await("page-top-bar")
            tag("session-tab-t5").assertIsSelected()
            tag("composer-input").assertTextContains("Outer")
            shot("outer")
            compose.runOnIdle { model.notificationOpen = true }
            await("notification-center")
            tag("nav-Notifications").assertIsSelected()
            shot("outer-notification")
            val pane = (compose.activity.windowManager.currentWindowMetrics.bounds.width() / compose.density.density / 2 - 6).dp
            compose.runOnIdle { outer = false; fold = WorkspaceFold(true, pane, pane + 12.dp) }
            await("notification-bell")
            tag("rail-Bots").assertIsDisplayed()
            await("notification-center")
            assertTrue(bounds("notification-center").right <= with(compose.density) { pane.toPx() } + 1f)
            tag("primary-bottom-nav").assertDoesNotExist()
            shot("inner-notification")
            compose.runOnIdle { model.notificationOpen = false }
            tag("session-tab-t5").assertIsSelected()
            tag("composer-input").assertTextContains("Outer")
            shot("inner")
            compose.runOnIdle { fold = null }
        } else {
            compose.onNodeWithContentDescription("Back to list").performClick()
            tag("nav-Notifications").performClick()
            tag("notification-center").assertIsDisplayed()
            tag("nav-Notifications").assert(hasContentDescription("Notifications") or hasText("Notifications"))
            shot("large-notification")
            androidx.test.espresso.Espresso.pressBack()
            await("member-list")
            tag("nav-Bots").assertIsSelected()
        }
        tag("conversation-row-t1").performClick()
        tag("composer-input").assertTextContains("草稿内容")
        assertEquals(listOf("m1", "t5", "t1"), ids())
        compose.runOnIdle { model.openChat("bot-2") }
        await("session-tab-single")
        assertEquals(listOf("m2", "single"), ids())
        compose.runOnIdle { model.openChat("bot-3") }
        await("composer-input")
        assertEquals(listOf("m3"), ids())
        tag("session-tabs-scroll").assertDoesNotExist()
        tag("session-tab-m3").assertDoesNotExist()
        shot("empty")
        compose.runOnIdle { model.logout() }
        compose.waitUntil(10_000) { !model.signedIn && !model.busy }
        assertTrue(ids().isEmpty())
        assertEquals("", model.composerText(Selection("bot-1", "t1")))
    }

    @Test fun transferAttachments() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val fixture = PreviewEndpoint(false)
        val data = "设备执行记录\n检查通过".toByteArray()
        var screenshot = byteArrayOf()
        val file = Attachment("log", "检查记录.txt", "text/plain", data.size.toLong(), "file", "/api/v1/attachments/log/content")
        fun files() = if (screenshot.isEmpty()) emptyList() else listOf(
            Attachment("png", "会话截图.png", "image/png", screenshot.size.toLong(), "image", "/api/v1/attachments/png/content"), file)
        val split = TopicCard.Split("p", "pending", "交付检查", "继续核对截图和设备记录。", null)
        val accepted = split.copy(status = "accepted", sessionId = "new")
        val running = RuntimeActivity(true, false, 1, 0, 0, 0)
        var resolved = false
        var relay = false
        fun main() = Conversation("main", "bot-1", userId = "preview", isMain = true, beforeCursor = "",
            runtimeActivity = if (resolved) running.copy(running = false, running_workers = 0) else running,
            messages = listOf(Message("user", "请在新话题里继续检查。", "ask", attachments = files()),
                Message("assistant", "", "p", topicCard = if (resolved) accepted else split, activityTurnId = "split")))
        fun topic() = Conversation("new", "bot-1", split.title, userId = "preview", isMain = false, topicStatus = "active",
            beforeCursor = "", runtimeActivity = running, messages = if (relay) listOf(
                Message("assistant", "请查收交付材料。", "relay", attachments = files(),
                    topicCard = TopicCard.Directed("main", "bot-1", false, null))
            ) else listOf(Message("assistant", "", "context", attachments = files(),
                topicCard = TopicCard.Context("main", "p", split.summary))))
        val endpoint = object : Endpoint by fixture {
            override suspend fun attachmentContent(path: String) = when (path) {
                file.content_url -> data
                "/api/v1/attachments/png/content" -> screenshot
                else -> throw ApiFailure(404)
            }
            override suspend fun attachmentRange(path: String, size: Long, range: LongRange) =
                attachmentContent(path).copyOfRange(range.first.toInt(), range.last.toInt() + 1)
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.endsWith("/topic-split")) {
                    assertFalse(resolved)
                    assertEquals("accept", body?.str("decision"))
                    resolved = true
                    return json("session" to topic().wire(), "session_id" to "new",
                        "topic_split" to main().messages.last().wire().obj("topic_split"))
                }
                val items = if (resolved) listOf(topic().wire()) else emptyList()
                if (path.contains("/bots/bot-1/topics?"))
                    return json("main_session" to main().wire(), "items" to items, "has_more" to false)
                if (path.endsWith("/read")) return json()
                return fixture.request(path, method, body).also {
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        it.asJsonObject.add("sessions", gson.toJsonTree(listOf(main().wire()) + items))
                        val job = Worker("job", "bot-1", "核对交付截图", "running", "demo-mac", "codex",
                            session_id = if (resolved) "new" else "main", task_id = "t179")
                        it.asJsonObject.add("workers", gson.toJsonTree(listOf(job)))
                    }
                }
            }
        }
        var dark by mutableStateOf(false)
        compose.setContent { LinearTheme(dark) { AuthStateContent(model) } }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(endpoint) }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "main") }
        val accept = compose.onNodeWithTag("topic-accept")
        accept.assertIsDisplayed()
        compose.onNodeWithTag("runtime-device").assertIsDisplayed()
        screenshot = java.io.ByteArrayOutputStream().use {
            compose.onNodeWithTag("chat-history").captureToImage().asAndroidBitmap().compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            it.toByteArray()
        }
        compose.runOnIdle { model.refresh() }
        compose.waitUntil(10_000) { !model.busy && model.book.sessions.first { it.id == "main" }.messages.first().attachments.size == 2 }
        accept.performClick()
        compose.waitUntil(10_000) { model.viewedConversation == "new" }
        compose.runOnIdle { model.refresh() }
        compose.waitUntil(10_000) { !model.busy && model.book.sessions.first { it.id == "main" }.runtimeActivity?.running_workers == 0 }
        assertEquals(1, model.book.sessions.first { it.id == "new" }.runtimeActivity?.running_workers)
        assertEquals("new", model.workspace.workers.single().session_id)
        compose.onNodeWithTag("runtime-device").assertIsDisplayed()
        runBlocking(Dispatchers.Main) {
            assertNull(model.attachmentBytes("unrelated", file))
            assertArrayEquals(data, model.attachmentRange("main", file, 0L until file.size_bytes))
            assertArrayEquals(data, model.attachmentRange("new", file, 0L until file.size_bytes))
            assertFalse(model.storage.attachments.walkTopDown().any { it.name == file.filename })
            assertArrayEquals(screenshot, model.attachmentBytes("new", files().first()))
        }
        val preview = compose.onNodeWithContentDescription("预览图片 会话截图.png")
        preview.assertIsDisplayed()
        compose.onNodeWithText(file.filename).assertIsDisplayed()
        captureUxScreenshot("topic-context")
        preview.performClick()
        compose.onNodeWithContentDescription("关闭图片").assertIsDisplayed()
        captureUxScreenshot("topic-preview")
        compose.onNodeWithContentDescription("关闭图片").performClick()
        compose.runOnIdle { dark = true; relay = true; model.refresh() }
        compose.waitUntil(10_000) { !model.busy && model.book.sessions.first { it.id == "new" }.messages.first().id == "relay" }
        compose.onNodeWithText("请查收交付材料。").assertIsDisplayed()
        preview.assertIsDisplayed()
        compose.onNodeWithText(file.filename).assertIsDisplayed()
        accept.assertDoesNotExist()
        captureUxScreenshot("topic-relay")
    }

    @Test fun mainAndTopics() {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val fixture = PreviewEndpoint(false)
        var dark by mutableStateOf(false)
        var scale by mutableFloatStateOf(1f)
        var split = "pending"
        var proposalId = "p"
        var title = "客户回访计划"
        val gate = CompletableDeferred<Unit>()
        var calls = 0
        var offline = false
        val topics = (1..5).map { Conversation("t$it", "bot-1", if (it < 3) "采购清单" else "本周进度 $it",
            userId = "preview", isMain = false, topicStatus = "active", unreadCount = if (it == 2) 1 else 0, beforeCursor = "") }.toMutableList()
        val summary = "整理需回访的客户和下次联系时间。"
        fun proposal() = json("proposal_id" to proposalId, "status" to split, "title" to title, "context_summary" to summary,
            "session_id" to "new".takeIf { split == "accepted" })
        fun main(bot: String) = Conversation("main-$bot", bot, userId = "preview", isMain = true, beforeCursor = "").wire().apply {
            if (bot == "bot-1") add("messages", gson.toJsonTree(listOf(
                Message("user", "这周联系哪些客户？", "ask", source = MessageSource("forward", "feishu")).wire(),
                Message("assistant", "我会先汇总上周的反馈。", "reply").wire(),
                json("id" to proposalId, "role" to "assistant", "content" to "compatibility", "topic_split" to proposal())
            )))
        }
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.contains("/topics?")) {
                    val bot = path.split('/')[4]
                    val status = path.substringAfter("status=").substringBefore('&')
                    val limit = path.substringAfter("limit=").substringBefore('&').toInt()
                    val offset = path.substringAfter("offset=").toInt()
                    val items = topics.filter { it.botId == bot && it.topicStatus == status }
                    return json("main_session" to main(bot), "items" to items.drop(offset).take(limit).map { it.wire() },
                        "has_more" to (offset + limit < items.size))
                }
                if (path.endsWith("/topic-split")) {
                    calls++
                    val request = checkNotNull(body)
                    if (proposalId == "p3") {
                        split = "accepted"
                        throw ApiFailure(409, json("code" to "TOPIC_SPLIT_RESOLVED"))
                    }
                    if (proposalId == "p4") throw java.net.SocketTimeoutException()
                    if (request.str("decision") == "decline") {
                        assertFalse(request.has("title"))
                        split = "declined"
                        return json("topic_split" to proposal())
                    }
                    if (calls == 1) throw ApiFailure(400, json("code" to "INVALID_SESSION_TITLE"))
                    title = request.str("title")
                    val created = topics.first().copy(id = "new", title = title, messages = listOf(Message.from(
                        json("id" to "context", "role" to "assistant", "content" to "compatibility", "topic_context" to
                            json("source_session_id" to "main-bot-1", "proposal_id" to "p", "context_summary" to summary)))))
                    topics.add(0, created)
                    split = "accepted"
                    gate.await()
                    return json("topic_split" to proposal(), "session_id" to "new", "session" to created.wire())
                }
                if (path.endsWith("/topic")) {
                    val id = path.split('/')[4]
                    val index = topics.indexOfFirst { it.id == id }
                    topics[index] = topics[index].copy(topicStatus = checkNotNull(body).str("status"))
                    return topics[index].wire()
                }
                if (path.endsWith("/topics")) {
                    val created = topics.first().copy(id = "manual", title = checkNotNull(body).str("title"), messages = emptyList())
                    topics.add(0, created)
                    return created.wire()
                }
                if (path.startsWith("/api/v1/sessions/main-bot-1/messages?")) {
                    if (offline) throw ApiFailure(403)
                    // Only the explicit read resolves this timeout. A concurrent workspace
                    // refresh must not consume the fixture before the user checks status.
                    if (proposalId == "p4") split = "declined"
                    return json("items" to main("bot-1").rows("messages"))
                }
                if (path.endsWith("/read")) return json()
                return fixture.request(path, method, body).also {
                    if (path.substringBefore('?') == "/api/v1/workspace") it.asJsonObject.apply {
                        add("sessions", gson.toJsonTree(topics.map { row -> row.wire() } + (1..3).map { n -> main("bot-$n") }))
                    }
                }
            }
        }
        compose.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale)) {
                SideEffect {
                    val window = compose.activity.window
                    androidx.core.view.WindowCompat.getInsetsController(window, window.decorView).isAppearanceLightStatusBars = !dark
                }
                LinearTheme(dark) { NotificationToastHost(compose.activity, model) { AuthStateContent(model) } }
            }
        }
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun exists(id: String) = compose.onAllNodesWithTag(id).fetchSemanticsNodes().isNotEmpty()
        fun await(id: String) = compose.waitUntil(10_000) { exists(id) }
        fun shot(id: String) {
            compose.waitForIdle()
            // System UI animates icon contrast independently after dialogs and theme changes.
            android.os.SystemClock.sleep(650)
            captureUxScreenshot("topics-$id")
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        if (!exists("member-list")) tag("conversation-list-toggle").performClick()
        await("conversation-row-t4")
        tag("conversation-row-t5").assertDoesNotExist()
        tag("compose-bot-1").assertDoesNotExist()
        tag("tablet-new-chat").assertDoesNotExist()
        shot("list")
        tag("member-row-bot-1").performClick()
        await("topic-accept")
        compose.onNodeWithText("compatibility").assertDoesNotExist()
        shot("pending")
        compose.runOnIdle { model.updateComposerText(model.selection, "原草稿") }
        tag("topic-tweak").performClick()
        tag("topic-title").performTextReplacement("😀".repeat(61))
        tag("topic-confirm").assertIsNotEnabled()
        tag("topic-title").performTextReplacement("  续约计划  ")
        tag("topic-confirm").performClick()
        tag("topic-accept").performClick()
        await("topic-error")
        compose.onNodeWithText("续约计划").assertIsDisplayed()
        tag("topic-accept").performClick()
        compose.waitUntil(10_000) { calls == 2 }
        compose.runOnIdle {
            model.topics.receive(WorkspaceEvent("one", "message.created", proposalId,
                json("operation" to "update", "session_id" to "main-bot-1", "role" to "assistant"), "message"))
        }
        await("topic-jump")
        assertEquals("main-bot-1", model.selection.conversation)
        gate.complete(Unit)
        await("topic-source")
        assertEquals("new", model.selection.conversation)
        assertEquals(2, calls)
        compose.onNodeWithText("compatibility").assertDoesNotExist()
        shot("context")
        tag("topic-source").performClick()
        await("topic-jump")
        tag("composer-input").assertTextContains("原草稿")
        shot("accepted")
        tag("topic-jump").performClick()
        await("topic-source")
        compose.openChatHistory("详情")
        await("session-actions-new")
        compose.onNodeWithText("compatibility").assertDoesNotExist()
        compose.onNode(hasText(summary) and hasAnyAncestor(hasTestTag("member-details"))).assertIsDisplayed()
        shot("details")
        tag("topic-more").performClick()
        compose.waitUntil(10_000) { model.topics.list("bot-1")?.ids?.lastOrNull() == "t5" }
        tag("session-actions-new").performClick()
        tag("topic-archive-new").performClick()
        compose.waitUntil(10_000) { model.book.sessions.first { it.id == "new" }.topicStatus == "archived" }
        val history = compose.onNode(hasText("已归档") and hasAnyAncestor(hasTestTag("member-details")))
        history.assertIsNotSelected().assertHeightIsAtLeast(48.dp).performClick()
        history.assertIsSelected()
        tag("topic-add").assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
        compose.waitUntil(10_000) { model.topics.list("bot-1", archived = true)?.ids == listOf("new") }
        compose.runOnIdle { assertEquals("main-bot-1", model.selection.conversation) }
        tag("conversation-row-new").assertIsDisplayed().performClick()
        if (exists("member-details")) compose.closeChatMemberDetails("收起")
        await("topic-reactivate")
        tag("composer-input").assertDoesNotExist()
        shot("archived")
        tag("topic-reactivate").performClick()
        await("composer-input")
        compose.openChatHistory("详情")
        tag("topic-add").performClick()
        tag("topic-title").performTextReplacement("  手动话题  ")
        tag("topic-confirm").performClick()
        compose.waitUntil(10_000) { model.selection.conversation == "manual" }
        assertEquals("手动话题", topics.first().title)
        compose.runOnIdle {
            dark = true
            scale = 1.35f
            model.changeLanguage(Language.en)
            proposalId = "p2"
            split = "pending"
            model.refresh()
            model.openChat("bot-1")
        }
        await("topic-decline")
        shot("dark-large")
        tag("topic-decline").performClick()
        compose.onNodeWithText("Kept in Main").assertIsDisplayed()
        shot("declined")
        assertEquals(3, calls)
        assertEquals("main-bot-1", model.selection.conversation)
        compose.runOnIdle { proposalId = "p3"; split = "pending"; model.refresh() }
        await("topic-accept")
        tag("topic-accept").performClick()
        await("topic-jump")
        assertEquals("main-bot-1", model.selection.conversation)
        compose.runOnIdle { proposalId = "p4"; split = "pending"; offline = true; model.refresh() }
        await("topic-accept")
        tag("topic-accept").performClick()
        await("topic-error")
        tag("topic-accept").assertDoesNotExist()
        compose.runOnIdle { offline = false }
        compose.onNodeWithText("Check status").performClick()
        compose.onNodeWithText("Kept in Main").assertIsDisplayed()
        assertEquals(5, calls)
        assertEquals("main-bot-1", model.selection.conversation)
    }
}
