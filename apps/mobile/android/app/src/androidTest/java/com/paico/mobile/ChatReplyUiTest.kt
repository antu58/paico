package com.paico.mobile

import android.graphics.Bitmap
import android.os.Debug
import android.os.SystemClock
import android.view.Choreographer
import android.view.MotionEvent
import androidx.activity.compose.setContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import java.io.IOException
import java.util.concurrent.atomic.AtomicBoolean

/** Real Compose host with isolated synthetic messages. See README for single-action selectors. */
class ChatReplyUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    private val model by lazy { ViewModelProvider(compose.activity)[AppModel::class.java] }
    private val posts = mutableListOf<JsonObject>()
    private var account = "first"
    private var rows = listOf<Message>()
    private var admission: kotlinx.coroutines.CompletableDeferred<Unit>? = null
    private var fail = 0
    private var reads = 0
    private var historyPage: ((String) -> JsonObject)? = null
    private val lookups = mutableListOf<String>()
    private val time = "2026-01-01T08:01:00Z"
    private fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
    private fun click(value: String) = tag(value).performClick()
    private fun waitFor(condition: () -> Boolean) = compose.waitUntil(10_000, condition)
    private fun shot(scene: String) {
        compose.waitForIdle()
        val host = InstrumentationRegistry.getInstrumentation()
        val bitmap = host.uiAutomation.takeScreenshot()
        host.targetContext.openFileOutput("$scene.png", 0).use {
            check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
        bitmap.recycle()
    }

    private val note = Attachment("f", "Notes.txt", "text/plain", 20, "file", "")

    private fun open(dark: Boolean = false, attachments: List<Attachment> = emptyList(), history: Boolean = false, timestamps: Boolean = false, failures: List<Message> = emptyList(),
                     table: String? = null, english: Boolean = dark, workspace: ((JsonObject) -> Unit)? = null) {
        val fixture = PreviewEndpoint(english)
        val card = QuestionCard("item-decision", "Review", "", "", emptyList(), version = 9)
        fun line(id: String, zh: String, en: String, user: Boolean = false) =
            Message(if (user) "user" else "assistant", if (english) en else zh, id, createdAt = time, replyKind = "message")
        rows = listOf(line("q1", "周几安排访谈？", "Which day for the interview?").copy(replyKind = "question", question_card = card)) +
            (if (history) (1..14).map { line("a$it", "备忘 $it", "Note $it") } else emptyList()) +
            listOf(line("u", "下午有空。", "Afternoons work.", true),
                line("p", "我记下了。", "I’ve made a note."),
                line("q2", "预计留多长时间？", "How much time should we allow?").copy(replyKind = "question"))
        if (timestamps) {
            val now = java.time.ZonedDateTime.now()
            rows = rows.map { row ->
                val date = when (row.id) {
                    "q1" -> now.minusYears(1)
                    "u" -> now.minusDays(1)
                    else -> now
                }
                row.copy(createdAt = date.toInstant().toString(),
                    text = if (row.id != "p") row.text else if (dark)
                        "**Interview plan**\nAllow time for introductions, a walkthrough of the prototype and open discussion. I’ll send a short summary afterwards."
                    else "**访谈安排**\n先介绍原型，再请参与者试用新版会话列表，最后留出时间讨论体验。我会把建议整理好，在明天的例会上同步。")
            }
        }
        if (table != null) rows = listOf(line("table", table, table))
        if (failures.isNotEmpty()) rows = listOf(rows.first { it.id == "u" }) + failures
        val drafts = attachments.toMutableList()
        val endpoint = object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (method == "DELETE" && path.startsWith("/api/v1/attachments/")) {
                    check(drafts.removeAll { it.id == path.substringAfterLast('/') })
                    return JsonObject()
                }
                if (path == "/api/v1/sessions/s-1/retry") {
                    posts.add(requireNotNull(body))
                    return JsonObject()
                }
                if (path == "/api/v1/bots/bot-1/chat") {
                    val post = requireNotNull(body)
                    posts.add(post)
                    admission?.await()
                    if (fail == 409) {
                        rows = rows.map { if (it.id == "q1") it.copy(card_status = "confirmed") else it }
                        throw ApiFailure(409)
                    }
                    if (fail == 503) throw IOException()
                    if (fail == 710) throw ApiFailure(409, json("code" to "PAI_HOST_OFFLINE", "error" to "VERSION_CONFLICT"))
                    val target = rows.find { it.id == post.str("quoted_message_id") }
                    val sent = Message("user", post.str("message"), "sent${posts.size}", createdAt = if (timestamps) java.time.Instant.now().toString() else time,
                        clientMessageId = post.str("client_message_id"), replyKind = "message",
                        quote = target?.let { MessageQuote(it.id, it.role, it.text, it.pendingAnswer) })
                    rows = rows.map { if (it == target && it.pendingAnswer) it.copy(card_status = "confirmed") else it } + sent
                    if (fail == 504) throw IOException()
                    return json("session_id" to "s-1", "message_id" to sent.id, "message" to sent.wire())
                }
                if (path.startsWith("/api/v1/sessions/s-1/messages?client_message_id=")) {
                    assertEquals("GET", method)
                    lookups += path.substringAfter("client_message_id=")
                }
                if (path.substringBefore('?') == "/api/v1/sessions/s-1/messages")
                    return historyPage?.invoke(path) ?: json("items" to rows.map { it.wire() }, "draft_attachments" to drafts)
                val response = fixture.request(path, method, body)
                if (path == "/api/me") response.asJsonObject.apply {
                    addProperty("user_id", account)
                    addProperty("subject", account)
                }
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    response.asJsonObject.getAsJsonObject("profile").addProperty("user_id", account)
                    reads++
                    if (timestamps) response.asJsonObject.rows("sessions").forEach {
                        when (it.str("id")) {
                            "s-1" -> it.addProperty("source_bot_id", "bot-2")
                            "s-5" -> it.addProperty("title", if (dark) "Review delivery dates and next week’s schedule" else "核对各团队本周交付时间与下周的评审安排")
                        }
                    }
                    response.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }.apply {
                        add("messages", gson.toJsonTree(rows.map { it.wire() }))
                        add("draft_attachments", gson.toJsonTree(drafts))
                        addProperty("needs_you", rows.any { it.pendingAnswer })
                    }
                    workspace?.invoke(response.asJsonObject)
                }
                return response
            }
        }
        val app = model
        waitFor { !app.loading && !app.busy }
        compose.runOnIdle {
            app.changeLanguage(if (english) Language.en else Language.zh)
            app.changeAppearance(if (dark) Appearance.dark else Appearance.light)
            app.enterPreview(endpoint)
        }
        waitFor { app.preview && app.signedIn && !app.busy }
        compose.runOnIdle { app.openChat("bot-1", "s-1") }
        waitFor { app.viewedConversation == "s-1" && !app.busy }
        if (table == null && failures.isEmpty() && workspace == null) tag("pending-replies").assertIsDisplayed()
    }

    private val markdown by lazy {
        InstrumentationRegistry.getInstrumentation().context.assets.open("reply.md").bufferedReader().use { it.readText() }
    }

    private fun openReport(dark: Boolean, live: Boolean = false) = open(dark) { snapshot ->
        val running = live && rows.none { it.id == "reply" }
        rows = listOf(Message("user", "请核对 `CODE_1020` 并列出明细。", "ask", createdAt = time))
        if (!running) rows += Message("assistant", markdown, "reply", createdAt = time, turnId = "review")
        snapshot.rows("sessions").first { it.str("id") == "s-1" }.apply {
            if (running) {
                addProperty("active_turn_id", "review")
                addProperty("status", "running")
            }
            addProperty("needs_you", false)
            add("messages", gson.toJsonTree(rows.map { it.wire() }))
        }
    }

    @Test fun attachmentRemovalTargets() {
        open(attachments = listOf(Attachment("img", "Photo.png", "image/png", 3_000_000, "image", ""), note))
        fun remove(name: String) = compose.onNodeWithContentDescription("移除附件 $name")
            .assertIsDisplayed().assertHasClickAction().assertWidthIsAtLeast(48.dp).assertHeightIsAtLeast(48.dp)
        val image = remove("Photo.png")
        val file = remove("Notes.txt")
        assertTrue(image.fetchSemanticsNode().touchBoundsInRoot.right <= file.fetchSemanticsNode().touchBoundsInRoot.left)
        image.performTouchInput { click(centerLeft.copy(x = 2.dp.toPx())) }
        waitFor { model.drafts("s-1").map { it.attachment?.id } == listOf("f") }
        remove("Notes.txt").performTouchInput { click(centerLeft.copy(x = 2.dp.toPx())) }
        waitFor { model.drafts("s-1").isEmpty() }
    }

    @Test fun attachmentRemovalCorners() {
        val photo = Attachment("img", "Photo.png", "image/png", 3_000_000, "image", "")
        val files = listOf(photo, note, photo.copy(id = "img2", filename = "Second.png"),
            note.copy(id = "f2", filename = "Second.txt"), note.copy(id = "f3", filename = "Third.txt"))
        open(attachments = files)
        fun remove(file: Attachment) = compose.onNodeWithContentDescription("移除附件 ${file.filename}")
            .assertIsDisplayed().assertHasClickAction().assertWidthIsAtLeast(48.dp).assertHeightIsAtLeast(48.dp)
        fun remaining() = model.drafts("s-1").map { it.attachment?.id }
        val strip = compose.onNode(hasAnyAncestor(hasTestTag("composer-frame")) and
            SemanticsMatcher.keyIsDefined(SemanticsActions.ScrollToIndex), useUnmergedTree = true)
        val scroll = strip.fetchSemanticsNode().config[SemanticsProperties.HorizontalScrollAxisRange]
        remove(note).performTouchInput { swipe(center, center.copy(x = -40.dp.toPx()), durationMillis = 300) }
        compose.runOnIdle {
            if (scroll.maxValue() > 0) assertTrue(scroll.value() > 0)
            assertEquals(files.map { it.id }, remaining())
        }
        strip.performScrollToIndex(0)
        val expected = files.map { it.id }.toMutableList()
        fun tap(file: Attachment, x: Int, y: Int) {
            remove(file).performTouchInput { click(Offset(x.dp.toPx(), y.dp.toPx())) }
            expected.remove(file.id)
            waitFor { remaining() == expected }
        }
        // Start with the second item so an accidental removal of the first is observable.
        tap(note, 47, 1)
        tap(photo, 47, 1)
        tap(files[3], 43, 5)
        tap(files[2], 43, 5)
        tap(files[4], 39, 9)
    }

    @Test fun messagePreviewTextScale() {
        compose.runOnIdle { model.changeLanguage(Language.zh) }
        compose.enterPreviewIfSignedOut(model)
        if (compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty()) {
            tag("tablet-user-menu-trigger").performClick()
            tag("tablet-user-Settings").performClick()
        } else tag("nav-Me").performClick()
        compose.onNodeWithText("外观与字号").performScrollTo().performClick()
        for (size in listOf(130, 100)) {
            compose.runOnIdle { model.changeMessageSize(size) }
            for ((text, height) in listOf("傍晚去哪儿散步" to 24.sp, "去河边吧" to 26.sp)) {
                val input = layout(text).layoutInput
                assertEquals(16.sp, input.style.fontSize)
                assertEquals(height, input.style.lineHeight)
                assertEquals(compose.density.fontScale * size / 100f, input.density.fontScale, .001f)
            }
        }
    }

    @Test fun messageTextScale() {
        val long = (1..9).joinToString("\n") { "第${it}行" }
        open { snapshot ->
            rows = listOf(Message("user", "下午有空。", "u", createdAt = time),
                Message("assistant", "我记下了。", "p", createdAt = time), Message("user", long, "long"))
            snapshot.rows("sessions").first { it.str("id") == "s-1" }.apply {
                addProperty("needs_you", false)
                add("messages", gson.toJsonTree(rows.map { it.wire() }))
            }
        }
        val system = compose.density.fontScale
        for (size in listOf(90, 100, 115, 130)) {
            compose.runOnIdle { model.changeMessageSize(size) }
            for ((id, text) in listOf("u" to "下午有空。", "p" to "我记下了。")) {
                tag("chat-history").performScrollToNode(hasTestTag("message-time-$id"))
                val input = layout(text).layoutInput
                assertEquals(16.sp, input.style.fontSize)
                assertEquals(if (id == "u") 24.sp else 26.sp, input.style.lineHeight)
                assertEquals(system * size / 100f, input.density.fontScale, .001f)
                assertEquals(system, tag("message-time-$id").fetchSemanticsNode().layoutInfo.density.fontScale, .001f)
            }
            val hint = layout("发消息").layoutInput
            assertEquals(16.sp, hint.style.fontSize)
            assertEquals(24.sp, hint.style.lineHeight)
            assertEquals(system, hint.density.fontScale, .001f)
        }
        tag("chat-history").performScrollToNode(hasTestTag("message-read-more"))
        tag("message-read-more").performScrollTo().performClick()
        val reader = compose.onNode(hasAnyAncestor(hasTestTag("message-reader")) and hasText(long))
        val layouts = mutableListOf<TextLayoutResult>()
        reader.performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(layouts) }
        val input = layouts.single().layoutInput
        assertEquals(16.sp, input.style.fontSize)
        assertEquals(26.sp, input.style.lineHeight)
        assertEquals(system * 1.3f, input.density.fontScale, .001f)
    }

    @Test fun messageReaderLight() = messageReader(false)
    @Test fun messageReaderDark() = messageReader(true)

    private fun messageReader(dark: Boolean) {
        val source = "请逐项复核，标明需要补充的材料。🧭\n\n" + markdown
        val eight = "周一\n校对说明\n整理截图\n更新清单\n\n周二\n复现问题\n核对结果"
        val nine = eight + "\n确认交付 🧭"
        val clipboard = TestClipboard()
        compose.runOnIdle { model.clipboard = clipboard }
        open(dark) { snapshot ->
            rows = listOf(Message("user", eight, "eight"),
                Message("user", nine, "nine", status = "failed", attachments = listOf(Attachment("f", "Notes.txt", "text/plain", 32, "file", ""))),
                Message("user", source, "mine", createdAt = time, replyKind = "message"),
                Message("assistant", model.t("我会把缺少的样本和复查结果分开列出。", "I’ll list missing samples and review results separately."), "ack", createdAt = time))
            snapshot.rows("sessions").first { it.str("id") == "s-1" }.apply {
                addProperty("needs_you", false)
                add("messages", gson.toJsonTree(rows.map { it.wire() }))
            }
        }
        fun shotPart(name: String) = shot("reader-$name")
        fun trigger(text: String): SemanticsNodeInteraction {
            val count = text.codePointCount(0, text.length)
            return compose.onNodeWithText(model.t("查看全文（$count 字）", "Read more ($count characters)"))
        }
        val reader = hasAnyAncestor(hasTestTag("message-reader"))
        fun inside(value: String) = compose.onNode(reader and hasText(value))
        val history = tag("chat-history")
        val action = trigger(source)
        if (!action.isDisplayed()) history.performScrollToNode(hasTestTag("message-copy-mine"))
        action.performScrollTo().assertTouchTarget()
        val y = action.fetchSemanticsNode().positionInRoot.y
        shotPart("bubble")
        action.performTouchInput { click() }
        val title = inside("交付检查记录").assertIsDisplayed()
        shotPart("top")
        val automation = InstrumentationRegistry.getInstrumentation().uiAutomation
        title.performTouchInput { longClick() }
        automation.waitForIdle(500, 3000)
        compose.onAllNodes(isPopup()).assertCountEquals(2)
        shotPart("selected")
        compose.onNodeWithContentDescription(model.t("复制全文", "Copy full text")).assertIsDisplayed().performTouchInput { click() }
        assertEquals(source, clipboard.text)
        compose.onNodeWithText(model.t("已复制", "Copied")).assertIsDisplayed()
        automation.waitForIdle(500, 3000)
        compose.onAllNodes(isPopup()).assertCountEquals(0)
        shotPart("copied")
        waitFor { model.notificationCenter.toasts.none { it.isCopy } }
        inside("bash").performScrollTo().assertIsDisplayed()
        val full = compose.onNode(reader and hasContentDescription(model.t("全屏查看表格", "View table full screen")))
        full.performScrollTo()
        inside("历史").assertDoesNotExist()
        shotPart("code")
        full.performClick()
        compose.onNodeWithText("历史").assertExists()
        shotPart("table")
        androidx.test.espresso.Espresso.pressBack()
        inside(model.t("展开全部 12 行", "Show all 12 rows")).performScrollTo().performClick()
        inside("历史").assertExists()
        compose.onNode(reader and hasText("模块并更新报告。", substring = true)).performScrollTo().assertIsDisplayed()
        shotPart("end")
        androidx.test.espresso.Espresso.pressBack()
        tag("message-reader").assertDoesNotExist()
        assertEquals(y, action.fetchSemanticsNode().positionInRoot.y, 2f)
        click("message-copy-mine")
        assertEquals(2, clipboard.writes)
        assertEquals(source, clipboard.text)
        waitFor { model.notificationCenter.toasts.none { it.isCopy } }
        history.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, -48f) }
        history.performScrollToIndex(0)
        trigger(eight).assertDoesNotExist()
        compose.onNodeWithText(eight).assertIsDisplayed()
        shotPart("boundary")
        history.performScrollToNode(hasTestTag("retry-nine"))
        tag("message-copy-nine").assertDoesNotExist()
        tag("retry-nine").performScrollTo().assertIsDisplayed().assertIsEnabled()
        compose.onNodeWithText("Notes.txt", substring = true).assertIsDisplayed()
        shotPart("retry")
        trigger(nine).performScrollTo().performClick()
        inside(nine).assertIsDisplayed()
        shotPart("plain")
        compose.onNodeWithContentDescription(model.t("关闭", "Close")).performClick()
        tag("retry-nine").performScrollTo().assertIsDisplayed().performTouchInput { click() }
        waitFor { posts.isNotEmpty() }
        assertEquals("nine", posts.single().str("message_id"))
    }

    @Test fun messageTaskSheet() {
        val title = "整理春季访谈的观察记录和分组建议".repeat(4)
        val links = "[T-003](task:T-003) · [T-001 访谈](task:T-001) · [失效](task:T-999)"
        open(failures = List(18) { i ->
            Message("assistant", if (i == 9) links else "记录 $i", "note$i", createdAt = time)
        }) { snapshot ->
            snapshot.rows("tasks").first { it.str("code") == "T-001" }.apply {
                addProperty("title", title)
                addProperty("description", "访谈笔记和待核实的要点。\n".repeat(70))
            }
        }
        draft("下次再补充")
        androidx.test.espresso.Espresso.closeSoftKeyboard()
        tag("chat-history").performScrollToIndex(8)
        fun link() = compose.onNodeWithText("T-001 访谈", substring = true, useUnmergedTree = true)
        fun follow(code: String) = link().performFirstLinkClick {
            (it.item as? androidx.compose.ui.text.LinkAnnotation.Clickable)?.tag == code
        }
        val y = link().assertIsDisplayed().fetchSemanticsNode().positionInRoot.y
        fun checkReturn() {
            waitFor { model.taskDetail == null }
            tag("message-task-sheet").assertDoesNotExist()
            assertEquals("s-1", model.selection.conversation)
            assertEquals(y, link().assertIsDisplayed().fetchSemanticsNode().positionInRoot.y, 1f)
            tag("composer-input").assertTextContains("下次再补充")
        }
        follow("T-003")
        val sheet = tag("message-task-sheet").assertIsDisplayed().fetchSemanticsNode()
        assertTrue(sheet.size.width <= with(compose.density) { 640.dp.roundToPx() })
        tag("task-state").assertHasClickAction()
        shot("message-task-short-light")
        click("task-more-task-preview-docs")
        click("task-action-edit-task-preview-docs")
        tag("task-edit-dialog").assertIsDisplayed()
        androidx.test.espresso.Espresso.pressBack()
        tag("task-edit-dialog").assertDoesNotExist()
        tag("task-detail-close").assertIsDisplayed()
        androidx.test.espresso.Espresso.pressBack()
        checkReturn()

        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        follow("T-001")
        tag("message-task-sheet").assertIsDisplayed()
        assertTrue(layout(title).lineCount > 1)
        val close = tag("task-detail-close").assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
        tag("message-task-sheet").performTouchInput { swipeUp() }
        shot("message-task-long-dark")
        val top = close.fetchSemanticsNode().positionInRoot.y
        tag("task-activity-device_run-w-stage2-run").performScrollTo().assertIsDisplayed()
        assertEquals(top, close.assertIsDisplayed().fetchSemanticsNode().positionInRoot.y, 1f)
        close.performClick()
        checkReturn()
        follow("T-999")
        waitFor { model.notificationCenter.toasts.any { it.isError && it.title == "任务不存在或无法查看" } }
        checkReturn()
    }

    @Test fun markdownReplyLight() = markdownReply(false)
    @Test fun markdownReplyDark() = markdownReply(true)

    private fun layout(part: String): TextLayoutResult {
        val results = mutableListOf<TextLayoutResult>()
        compose.onNodeWithText(part, substring = true, useUnmergedTree = true)
            .performSemanticsAction(SemanticsActions.GetTextLayoutResult) { it(results) }
        return results.single()
    }

    private fun tableEnd(scope: SemanticsMatcher) {
        val horizontal = SemanticsProperties.HorizontalScrollAxisRange
        val grid = compose.onNode(scope and SemanticsMatcher.keyIsDefined(horizontal), useUnmergedTree = true)
        val axis = grid.fetchSemanticsNode().config[horizontal]
        if (axis.maxValue() > 0f) grid.performSemanticsAction(SemanticsActions.ScrollBy) { it(axis.maxValue(), 0f) }
        compose.waitForIdle()
        assertEquals(axis.maxValue(), axis.value())
    }

    @Test fun markdownFirstHeading() {
        val label = "各个模块完成全部测试后的离线复验通过率和剩余待检查内容"
        open(dark = true, table = "## 复验结果\n\n| $label | 比例 |\n|---|---|\n| 完成 | **90％** |\n| 跟进 | `-1.5%` |")
        val heading = compose.onNodeWithText("复验结果").assertIsDisplayed().fetchSemanticsNode()
        assertEquals(tag("message-body-table").fetchSemanticsNode().positionInRoot.y, heading.positionInRoot.y)
        assertEquals(1, layout(label).lineCount)
        assertFalse(layout(label).hasVisualOverflow)
        for (value in listOf("90％", "-1.5%")) {
            val number = layout(value)
            assertEquals(TextAlign.Right, number.layoutInput.style.textAlign)
            assertEquals(1, number.lineCount)
            assertFalse(number.hasVisualOverflow)
        }
        tableEnd(hasAnyDescendant(hasText("比例")))
        compose.onNodeWithText("-1.5%", substring = true).assertIsDisplayed()
        shot("markdown-first-heading")
    }

    private fun markdownReply(dark: Boolean) {
        val theme = if (dark) "dark" else "light"
        val clipboard = TestClipboard()
        compose.runOnIdle { model.clipboard = clipboard }
        openReport(dark)
        fun text(part: String) = compose.onNodeWithText(part, substring = true, useUnmergedTree = true)
        val history = tag("chat-history")
        fun show(part: String, scene: String) {
            val y = text(part).fetchSemanticsNode().positionInRoot.y - history.fetchSemanticsNode().positionInRoot.y
            history.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, y - with(compose.density) { 24.dp.toPx() }) }
            text(part).assertIsDisplayed()
            shot("markdown-$theme-$scene")
        }
        tag("message-reply").assertExists()
        // Disengage auto-follow while the bottom spacer is still visible, then jump to the user.
        history.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, with(compose.density) { -12.dp.toPx() }) }
        history.performScrollToIndex(0)
        tag("message-ask").assertIsDisplayed()
        // The semantics tree can reach the top one frame before the screenshot surface.
        val committed = AtomicBoolean()
        compose.runOnIdle {
            val view = compose.activity.window.decorView
            view.viewTreeObserver.registerFrameCommitCallback { committed.set(true) }
            view.invalidate()
        }
        waitFor { committed.get() }
        shot("markdown-$theme-top")
        val user = layout("请核对").layoutInput.style
        assertEquals(16.sp, user.fontSize)
        assertEquals(24.sp, user.lineHeight)
        val body = layout("本轮核对了").layoutInput.style
        assertEquals(16.sp, body.fontSize)
        assertEquals(26.sp, body.lineHeight)
        assertEquals(16.sp, layout("阅读与交互").layoutInput.style.fontSize)
        assertEquals(16.sp, layout("长路径换行").layoutInput.style.fontSize)
        assertEquals(26.sp, layout("长路径换行").layoutInput.style.lineHeight)
        assertFalse(layout("reports/mobile/").hasVisualOverflow)
        assertTrue(layout("reports/mobile/").lineCount > 1)
        show("报告保存在", "path")
        show("一、检查范围", "list")
        show("二、复验步骤", "code")
        val copy = compose.onNodeWithContentDescription(model.t("复制代码", "Copy code"))
        copy.assertIsDisplayed().performClick()
        assertEquals(markdown.substringAfter("```bash\n").substringBefore("\n```"), clipboard.text)
        if (InstrumentationRegistry.getArguments().getString("viewport") == "large") {
            val horizontal = SemanticsProperties.HorizontalScrollAxisRange
            val code = compose.onNode(SemanticsMatcher.keyIsDefined(horizontal) and
                hasAnyDescendant(hasText("for target", substring = true)), useUnmergedTree = true)
            code.performTouchInput { swipeLeft() }
            assertTrue(code.fetchSemanticsNode().config[horizontal].value() > 0f)
            shot("markdown-$theme-code-end")
        }
        waitFor { model.notificationCenter.toasts.none { it.isCopy } }
        show("三、模块明细", "table")
        assertEquals(TextAlign.Right, layout("88.9%").layoutInput.style.textAlign)
        assertEquals("tnum", layout("128").layoutInput.style.fontFeatureSettings)
        val last = compose.onNodeWithText("历史")
        last.assertDoesNotExist()
        compose.onNodeWithContentDescription(model.t("全屏查看表格", "View table full screen")).performClick()
        tag("resource-fullscreen").assertIsDisplayed()
        last.assertExists()
        shot("markdown-$theme-full")
        val inFull = hasAnyAncestor(hasTestTag("resource-fullscreen"))
        tableEnd(inFull)
        compose.onNode(hasText("负责人") and inFull).assertIsDisplayed()
        shot("markdown-$theme-end")
        compose.onNodeWithContentDescription(model.t("关闭", "Close")).performClick()
        compose.onNodeWithContentDescription(model.t("复制表格", "Copy table")).performClick()
        assertEquals(13, clipboard.text.lines().size)
        assertEquals("历史\t101\t100%\t返回阅读位置\t小陈", clipboard.text.lines().last())
        waitFor { model.notificationCenter.toasts.none { it.isCopy } }
        compose.onNodeWithText(model.t("展开全部 12 行", "Show all 12 rows")).performScrollTo().performClick()
        val collapse = compose.onNodeWithText(model.t("收起", "Collapse")).performScrollTo()
        last.assertIsDisplayed()
        shot("markdown-$theme-expanded")
        collapse.performClick()
        last.assertDoesNotExist()
        history.performScrollToKey("chat-bottom")
        shot("markdown-$theme-bottom")
    }

    private inner class ActivityChat {
        val messages = List(38) { i ->
            val title = if (i == 0) "第 0 条校验基线，首行经过进行中位置" else "第 $i 项评审记录。"
            Message("assistant", "$title\n\n确认后把检查结果补进下周的计划。", "item$i", createdAt = time)
        }
        val worker = Worker("visit", "bot-1", "整理计划", "running", "demo-mac", "codex", session_id = "s-1")
        var device = false
        var turn: String? = null
        init {
            open { snapshot ->
                val main = Conversation("s-1", "bot-1", isMain = true, beforeCursor = "", messages = messages,
                    activeTurnId = turn, runtimeActivity = RuntimeActivity(device || turn != null, turn != null,
                        if (device) 1 else 0, 0, 0, 0))
                snapshot.add("sessions", gson.toJsonTree(listOf(main.wire())))
                snapshot.add("workers", gson.toJsonTree(listOfNotNull(worker.takeIf { device })))
            }
        }
        val history = tag("chat-history")
        val pill = tag("chat-activity")
        fun bounds(name: String) = tag(name).assertIsDisplayed().fetchSemanticsNode().boundsInWindow
        fun toggle() {
            val composer = bounds("chat-composer")
            val previous = reads
            compose.runOnIdle { device = !device; model.refresh() }
            waitFor { reads > previous && !model.busy }
            if (device) pill.assertIsDisplayed() else pill.assertDoesNotExist()
            assertEquals(composer, bounds("chat-composer"))
        }
        fun delta(seq: Int) = compose.runOnIdle {
            turn = "follow"
            model.receiveLiveStream(WorkspaceEvent(seq.toString(), "chat.stream.delta", "s-1",
                json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to turn, "seq" to seq,
                    "delta" to "核对第 $seq 项。\n\n".repeat(4))))
        }

        fun useRequestedHinge() {
            if (InstrumentationRegistry.getArguments().getString("viewport") == "fold") {
                compose.runOnIdle {
                    compose.activity.setContent {
                        LinearTheme(false) { AppShell(model, WorkspaceFold(true, 420.dp, 440.dp)) }
                    }
                }
                waitFor { model.viewedConversation == "s-1" }
                val origin = bounds("workspace-rail").left
                assertTrue(bounds("member-list").right <= origin + 420 * compose.density.density + 1)
                assertTrue(bounds("chat-pane").left >= origin + 440 * compose.density.density - 1)
            }
        }

        val pillHeight get() = with(compose.density) { (PillBody.roundToPx() + 2 * PillMargin.roundToPx()).toFloat() }
    }

    @Test fun activityReleaseAtTop() = with(ActivityChat()) {
        useRequestedHinge()
        history.performScrollToIndex(0)
        val rows = listOf("message-item0", "message-item1", "message-body-item0", "message-time-item0")
        fun top(name: String): Float {
            val row = tag(name)
            val node = if (name == "message-time-item0") row.onChildren().filterToOne(hasText(":", substring = true)) else row
            return node.assertIsDisplayed().fetchSemanticsNode().positionInWindow.y
        }
        val origin = rows.associateWith { top(it) }
        val input = bounds("chat-composer")
        fun checkReading(phase: String, offset: Float) {
            val scroll = history.fetchSemanticsNode().config[SemanticsProperties.VerticalScrollAxisRange].value()
            assertEquals(phase, offset, scroll, 0f)
            val hitBottom = if (device && offset <= 1f) bounds("chat-activity").bottom else null
            for ((name, y) in origin) {
                val actual = top(name)
                assertEquals("$phase $name device=$device", y - offset, actual, 0f)
                if (hitBottom != null) assertTrue("$phase $name behind activity", actual >= hitBottom)
            }
            assertEquals(input, bounds("chat-composer"))
        }

        val slop = android.view.ViewConfiguration.get(compose.activity).scaledTouchSlop
        repeat(2) {
            history.performTouchInput {
                down(center)
                moveBy(Offset(0f, -slop - pillHeight))
            }
            checkReading("dragging", pillHeight)
            // Switch only once without lifting the finger. The last pixel
            // reaches scroll zero before the gesture has finished.
            toggle()
            checkReading("switched", pillHeight)
            history.performTouchInput { moveBy(Offset(0f, pillHeight - 1f)) }
            checkReading("held one pixel away", 1f)
            history.performTouchInput { moveBy(Offset(0f, 1f)) }
            checkReading("held at top", 0f)
            history.performTouchInput { advanceEventTime(200); up() }
            checkReading("released at top", 0f)
        }
        repeat(2) {
            history.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, 1f) }
            checkReading("one pixel away", 1f)
            toggle()
            checkReading("one pixel after switch", 1f)
            history.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, -1f) }
            checkReading("one pixel back", 0f)
        }
    }

    @Test fun activityNearTop() = with(ActivityChat()) {
        useRequestedHinge()
        // A clipped rectangle follows the mask, not the message. Compare the
        // actual layout positions of both rows, even when the first is partly hidden.
        fun positions() = List(2) { i ->
            tag("message-item$i").assertIsDisplayed().fetchSemanticsNode().positionInWindow.y
        }
        fun checkPosition(expected: List<Float>) {
            val actual = positions()
            for (i in actual.indices) assertEquals("item$i device=$device", expected[i], actual[i], 1f)
        }
        fun cycle() {
            val before = positions()
            repeat(2) { toggle(); checkPosition(before) }
        }
        history.performScrollToIndex(0)
        val start = positions()
        toggle()
        assertEquals(start, positions())
        assertTrue(start[0] >= bounds("chat-activity").bottom)
        // Previously the placeholder also owned the inter-item gap, but
        // not the wide pane's additional outer padding.
        val gap = with(compose.density) { 16.dp.roundToPx().toFloat() }
        repeat(2) {
            val boundary = if (device) pillHeight + gap else gap
            for (distance in listOf(1f, pillHeight - 1, pillHeight, pillHeight + 2, boundary - 1, boundary, boundary + 1)) {
                history.performScrollToIndex(0)
                checkPosition(start)
                history.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, distance) }
                checkPosition(start.map { it - distance })
                cycle()
            }
            history.performScrollToIndex(0)
            val drag = pillHeight + android.view.ViewConfiguration.get(compose.activity).scaledTouchSlop
            history.performTouchInput {
                down(Offset(width * .75f, height * .69f))
                moveBy(Offset(0f, -drag))
            }
            val held = positions()
            assertTrue(held[1] < start[1])
            cycle()
            val step = with(compose.density) { 8.dp.roundToPx().toFloat() }
            history.performTouchInput { moveBy(Offset(0f, -step)) }
            checkPosition(held.map { it - step })
            history.performTouchInput { advanceEventTime(200); up() }
            history.performScrollToIndex(0)
            toggle()
        }
        checkPosition(start)
    }

    @Test fun activityKeepsReadingPosition() = with(ActivityChat()) {
        fun y() = bounds("message-item15").top
        history.performScrollToKey("item13")
        val reading = y()
        toggle()
        assertEquals(reading, y(), 1f)
        toggle()
        assertEquals(reading, y(), 1f)
        history.performTouchInput { down(center); moveBy(Offset(0f, -42.dp.toPx())) }
        val dragging = y()
        assertTrue(dragging < reading)
        toggle()
        assertEquals(dragging, y(), 1f)
        history.performTouchInput { moveBy(Offset(0f, -26.dp.toPx())); advanceEventTime(200); up() }
        val moved = y()
        assertTrue(moved < dragging)
        delta(1)
        assertEquals(moved, y(), 1f)
        toggle()
        delta(2)
        assertEquals(moved, y(), 1f)
        history.performScrollToIndex(0)
        val first = bounds("message-item0")
        toggle()
        assertTrue(bounds("message-item0").top >= bounds("chat-activity").bottom)
        toggle()
        assertEquals(first, bounds("message-item0"))
        history.performScrollToKey("chat-bottom")
        val tail = bounds("message-stream-follow").bottom
        toggle()
        assertEquals(tail, bounds("message-stream-follow").bottom, 1f)
        delta(3)
        assertEquals(tail, bounds("message-stream-follow").bottom, 1f)
        toggle()
        assertEquals(tail, bounds("message-stream-follow").bottom, 1f)
    }

    @Test fun thousandMessageHistory() {
        val markdown = "## 周报\n\n" + "记录 **设备任务** 的回执和 `状态`，核对本轮变更。\n\n".repeat(5) +
            "```kotlin\n" + "println(\"完成检查\")\n".repeat(12) + "```"
        fun batch(low: Int, high: Int) = (low + 1..high).map { i ->
            val text = when (i % 8) {
                0 -> markdown
                3 -> "- 检查设备\n- 执行测试\n- 核对结果"
                else -> "本次检查已完成。"
            }
            Message(if (i % 4 == 1) "user" else "assistant", "第 $i 条\n\n$text", "h$i", createdAt = time,
                position = i.toLong()).wire().apply { addProperty("session_id", "s-1") }
        }
        var pages = 0
        historyPage = { path ->
            check(path.contains("message_limit=48"))
            val high = path.substringAfter("before_cursor=").toInt()
            val low = maxOf(0, high - 48)
            pages++
            json("items" to batch(low, high), "next_before_cursor" to low.takeIf { it > 0 }?.toString().orEmpty())
        }
        open { snapshot ->
            snapshot.rows("sessions").first { it.str("id") == "s-1" }.apply {
                addProperty("active_turn_id", "history")
                addProperty("status", "running")
                addProperty("needs_you", false)
                addProperty("next_before_cursor", "970")
                add("messages", gson.toJsonTree(batch(970, 1000)))
            }
        }
        fun chat() = model.book.sessions.single { it.id == "s-1" }
        fun delta(seq: Int) = model.receiveLiveStream(WorkspaceEvent(seq.toString(), "chat.stream.delta", "s-1",
            json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to "history", "seq" to seq, "delta" to "进度$seq ")))
        val history = tag("chat-history")
        assertEquals(30, chat().messages.size)
        val initial = Debug.getPss()
        val initialReads = reads
        compose.runOnIdle { delta(1) }
        waitFor { reads > initialReads }
        tag("message-stream-history").assertIsDisplayed()
        repeat(21) {
            val cursor = checkNotNull(chat().earlierCursor)
            runBlocking(Dispatchers.Main) { model.loadHistory("s-1", before = cursor) }
            compose.waitForIdle()
        }
        assertEquals(21, pages)
        assertEquals(1000, chat().messages.size)
        assertEquals("", chat().earlierCursor)
        val loaded = Debug.getPss()
        history.performScrollToKey("h505")
        tag("message-h506").assertIsDisplayed()
        val node = history.fetchSemanticsNode()
        val position = node.config[SemanticsProperties.VerticalScrollAxisRange]
        val bounds = node.boundsInRoot
        val view = compose.activity.window.decorView
        val records = mutableListOf<String>()
        fun sample(phase: String, step: (Int) -> Unit) {
            val done = AtomicBoolean()
            var index = 0
            compose.runOnUiThread {
                val clock = Choreographer.getInstance()
                clock.postFrameCallback(object : Choreographer.FrameCallback {
                    override fun doFrame(time: Long) {
                        if (index == 180) return done.set(true)
                        step(index++)
                        records += "$phase,$time,${position.value()},${node.children.size}"
                        clock.postFrameCallback(this)
                    }
                })
            }
            compose.waitUntil(30_000) { done.get() }
        }
        var down = 0L
        val before = position.value()
        sample("scroll") { i ->
            val move = i % 45
            val now = SystemClock.uptimeMillis()
            val action = when (move) {
                0 -> { down = now; MotionEvent.ACTION_DOWN }
                44 -> MotionEvent.ACTION_UP
                else -> MotionEvent.ACTION_MOVE
            }
            val y = bounds.top + bounds.height * (0.82f - move * .014f)
            val event = MotionEvent.obtain(down, now, action, bounds.center.x, y, 0)
            view.dispatchTouchEvent(event)
            event.recycle()
        }
        compose.waitForIdle()
        assertTrue(position.value() > before)
        history.performScrollToKey("h505")
        val anchor = tag("message-h506").assertIsDisplayed().fetchSemanticsNode()
        val y = anchor.positionInRoot.y
        sample("reading") { delta(it + 2) }
        assertEquals(y, tag("message-h506").assertIsDisplayed().fetchSemanticsNode().positionInRoot.y, 1f)
        shot("thousand-reading")
        history.performScrollToKey("chat-bottom")
        sample("stream") { delta(it + 182) }
        tag("message-stream-history").assertIsDisplayed()
        assertTrue(model.streamRow("s-1")?.text?.endsWith("进度361 ") == true)
        val end = Debug.getPss()
        InstrumentationRegistry.getInstrumentation().targetContext.openFileOutput("thousand.csv", 0).bufferedWriter().use { file ->
            file.appendLine("pssKiB,$initial,$loaded,$end")
            file.appendLine("phase,frameNs,scrollValue,children")
            records.forEach { file.appendLine(it) }
        }
        shot("thousand-tail")
        assertEquals("Follow streaming text past one viewport", position.maxValue(), position.value(), 1f)
    }

    @Test fun markdownStream() {
        // Short introductory text fits entirely on a tablet. Start with scrollable content on both layouts.
        val report = markdown.replaceFirst("## 一、检查范围",
            (1..20).joinToString("\n\n", postfix = "\n\n## 一、检查范围") { "第 $it 组的检查记录。" })
        val prefix = report.substringBefore("```bash")
        val chunks = report.removePrefix(prefix).chunked(5)
        openReport(false, live = true)
        fun delta(seq: Int, value: String) = model.receiveLiveStream(WorkspaceEvent(seq.toString(), "chat.stream.delta", "s-1",
            json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to "review", "seq" to seq, "delta" to value)))
        compose.runOnIdle { delta(1, prefix) }
        tag("chat-history").performTouchInput { swipeDown() }.performScrollToIndex(0)
        val scroll = tag("chat-history").fetchSemanticsNode().config[SemanticsProperties.VerticalScrollAxisRange]
        assertTrue("Reader has left the tail", scroll.value() < scroll.maxValue())
        val title = compose.onNodeWithText("交付检查记录")
        val anchor = title.assertIsDisplayed().fetchSemanticsNode()
        val reply = tag("message-stream-review").fetchSemanticsNode()
        val stream = layout("本轮核对了").layoutInput.style
        assertEquals(16.sp, stream.fontSize)
        assertEquals(26.sp, stream.lineHeight)
        val before = anchor.positionInRoot.y
        val frames = mutableListOf<Triple<Long, Float, Int>>()
        val done = AtomicBoolean()
        compose.runOnUiThread {
            val clock = Choreographer.getInstance()
            clock.postFrameCallback(object : Choreographer.FrameCallback {
                override fun doFrame(time: Long) {
                    if (frames.size == chunks.size) return done.set(true)
                    delta(frames.size + 2, chunks[frames.size])
                    frames += Triple(time, anchor.positionInRoot.y, reply.size.height)
                    clock.postFrameCallback(this)
                }
            })
        }
        compose.waitUntil(30_000) { done.get() }
        InstrumentationRegistry.getInstrumentation().targetContext.openFileOutput("markdown-stream.csv", 0).bufferedWriter().use { file ->
            file.appendLine("frameNs,anchorY,height")
            frames.forEach { (time, y, height) -> file.appendLine("$time,$y,$height") }
        }
        assertTrue(frames.map { it.third }.distinct().size > 10)
        assertTrue(frames.all { it.second == before })
        assertEquals(before, title.assertIsDisplayed().fetchSemanticsNode().positionInRoot.y)
        assertEquals(report, model.streamRow("s-1")?.text)
        compose.onAllNodesWithText("补齐离线样本后", substring = true).assertCountEquals(1)
        shot("markdown-stream-reading")
        compose.runOnIdle {
            rows += Message("assistant", report, "reply", createdAt = time, turnId = "review")
            model.receiveLiveStream(WorkspaceEvent("end", "chat.stream.end", "s-1",
                json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to "review", "seq" to chunks.size + 2,
                    "message_id" to "reply", "status" to "completed")))
        }
        waitFor { model.streamRow("s-1") == null }
        tag("message-reply").assertExists()
        assertEquals(before, title.assertIsDisplayed().fetchSemanticsNode().positionInRoot.y)
        shot("markdown-stream-settled")
        tag("chat-history").performScrollToKey("chat-bottom")
        compose.onNodeWithText("补齐离线样本后", substring = true).assertIsDisplayed()
        shot("markdown-stream-tail")
    }

    @Test fun wideTableLight() = wideTable(false)
    @Test fun wideTableDark() = wideTable(true)

    private fun wideTable(dark: Boolean) {
        val rows = (1..12).map { index ->
            val note = if (index == 3) "切换到窄屏后仍可横向滚动查看全部内容，并保留原始列顺序。" else "核对第 $index 项更新"
            "| T-${index.toString().padStart(3, '0')} | ${if (index == 3) "待确认" else "通过"} | 全端 | $note | 12 月 |"
        }
        val table = (listOf("| 编号 | 判定 | 涉及端 | 说明 | 计划 |", "| --- | --- | --- | --- | --- |") + rows).joinToString("\n")
        val clipboard = TestClipboard()
        compose.runOnIdle { model.clipboard = clipboard }
        open(dark = dark, table = table)
        val theme = if (dark) "dark" else "light"
        val expand = compose.onNodeWithText(model.t("展开全部 12 行", "Show all 12 rows"))
        val full = compose.onNodeWithContentDescription(model.t("全屏查看表格", "View table full screen"))
        val last = compose.onNodeWithText("T-012")
        last.assertDoesNotExist()
        full.performScrollTo().assertIsDisplayed()
        shot("table-$theme-folded")
        full.performClick()
        tag("resource-fullscreen").assertIsDisplayed()
        last.assertExists()
        shot("table-$theme-full")
        if (InstrumentationRegistry.getArguments().getString("viewport") == "phone") {
            val end = compose.onNode(hasText("计划") and hasAnyAncestor(hasTestTag("resource-fullscreen")))
            end.assertIsNotDisplayed()
            end.performScrollTo().assertIsDisplayed()
            shot("table-$theme-end")
        }
        compose.onNodeWithContentDescription(model.t("关闭", "Close")).performClick()
        compose.onNodeWithContentDescription(model.t("复制表格", "Copy table")).performClick()
        assertTrue(clipboard.text.orEmpty().lines().last().startsWith("T-012\t"))
        expand.performScrollTo().performClick()
        last.performScrollTo().assertIsDisplayed()
        shot("table-$theme-expanded")
    }

    @Test fun publicSteps() {
        val first = "第一张图是 640 × 480。"
        val second = "第二张图是 1280 × 960。"
        open { snapshot ->
            snapshot.rows("sessions").first { it.str("id") == "s-1" }.apply {
                addProperty("active_turn_id", "review")
                addProperty("status", "running")
                val steps = listOf(Message("user", "帮我检查这两张图的尺寸。", "u", turnId = "review"),
                    Message("assistant", first, "one", activityTurnId = "review"),
                    Message("assistant", second, "two", activityTurnId = "review"))
                add("messages", gson.toJsonTree(steps.map { it.wire() }))
            }
        }
        for (body in listOf(first, second))
            compose.onNodeWithText(body, substring = true, useUnmergedTree = true).assertIsDisplayed()
        tag("chat-thinking").assertDoesNotExist()
        tag("stop-review").assertIsDisplayed()
        shot("steps")
    }

    @Test fun toolStepsLight() = toolSteps(false)
    @Test fun toolStepsDark() = toolSteps(true)

    private fun toolSteps(dark: Boolean) {
        val english = InstrumentationRegistry.getArguments().getString("language") == "en"
        val theme = if (dark) "dark" else "light"
        val question = if (english) "Check the latest report on my Mac." else "按之前的要求，检查 Mac 上的最新报告。"
        val intro = if (english) "I’ll check your instructions and find the device." else "我先核对之前的要求，看看哪台设备可用。"
        val progress = if (english) "Your Mac is online. I’ll send the task now." else "Mac 在线，我这就派发任务。"
        val labels = listOf("搜索记忆" to "Searching memory", "读取技能" to "Reading a skill", "查看设备" to "Checking devices")
        val summary = if (english) "3 steps" else "共 3 步"
        var count = 0
        var done = false
        var sent = false
        open(dark, english = english) { snapshot ->
            // The preview also has two pending collaborations for this Pai in a different chat.
            snapshot.add("collaborations", com.google.gson.JsonArray())
            val messages = mutableListOf(Message("user", question, "u", turnId = "review", createdAt = time).wire())
            if (count > 0) {
                messages += Message("assistant", intro, "intro", activityTurnId = "review", createdAt = time).wire()
                messages += json("id" to "group", "role" to "system", "status" to "sent",
                    "activity_turn_id" to "review", "content" to "", "created_at" to time,
                    "tool_steps" to labels.take(count).mapIndexed { i, (zh, en) ->
                        json("id" to "step-$i", "label" to zh, "label_en" to en,
                            "status" to if (!done && i == count - 1) "running" else "succeeded")
                    })
            }
            if (sent) {
                snapshot.add("workers", gson.toJsonTree(listOf(Worker("mac", "bot-1", question, "running", "demo-mac",
                    "codex", session_id = "s-1"))))
                messages += Message("assistant", progress, "note", activityTurnId = "review", createdAt = time).wire()
                val card = HandoffCard("mac", "request", "T-1032", "review", null, "Mac", "pai", "device",
                    null, question, null, time, 1, null, null, "running", null, null, true,
                    title = if (english) "Review latest report" else "检查最新报告")
                messages += Message("assistant", "", "card", task_card = card, activityTurnId = "review", createdAt = time).wire()
                messages += Message("assistant", if (english) "T-1032 is running on Mac." else "Mac 已开始执行 T-1032。",
                    "result", turnId = "review", createdAt = time).wire()
            }
            snapshot.rows("sessions").first { it.str("id") == "s-1" }.apply {
                addProperty("active_turn_id", if (sent) null else "review")
                addProperty("needs_you", false)
                addProperty("status", "running")
                messages.forEachIndexed { index, row ->
                    row.addProperty("position", index + 1)
                    row.addProperty("session_id", "s-1")
                }
                add("messages", gson.toJsonTree(messages))
            }
        }
        fun text(value: String) = compose.onNodeWithText(value, substring = true, useUnmergedTree = true)
        fun refresh() {
            val before = reads
            compose.runOnIdle { model.refresh() }
            waitFor { reads > before && !model.busy }
            tag("chat-thinking").assertDoesNotExist()
            if (!sent) compose.onAllNodesWithText(intro, substring = true, useUnmergedTree = true).assertCountEquals(1)
        }
        fun stream(seq: Int, value: String) = compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent(seq.toString(), "chat.stream.snapshot", "s-1",
                json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to "review", "seq" to seq, "text" to value)))
        }
        stream(1, intro)
        text(intro).assertIsDisplayed()
        stream(2, "")
        for ((zh, en) in labels) {
            count++
            refresh()
            text(if (english) en else zh).assertDoesNotExist()
            tag("stop-review").assertIsDisplayed()
        }
        if (InstrumentationRegistry.getArguments().getString("motion") == "true")
            waitFor { compose.onAllNodesWithTag("pai-motion-Work").fetchSemanticsNodes().isNotEmpty() }
        shot("tool-steps-$theme-running")
        done = true
        refresh()
        text(summary).assertDoesNotExist()
        labels.forEach { (zh, en) -> text(if (english) en else zh).assertDoesNotExist() }
        stream(3, progress.take(6))
        text(progress.take(6)).assertIsDisplayed()
        stream(4, progress)
        text(progress).assertIsDisplayed()
        stream(5, "")
        sent = true
        refresh()
        val positions = listOf(text(intro), text(progress), tag("activity-toggle-mac"), text("T-1032"))
            .map { it.assertIsDisplayed().fetchSemanticsNode().positionInRoot.y }
        assertTrue(positions.zipWithNext().all { (a, b) -> a < b })
        tag("chat-activity").assertIsDisplayed()
        tag("stop-review").assertDoesNotExist()
        tag("pai-motion-Work").assertDoesNotExist()
        shot("tool-steps-$theme-device")
    }

    @Test fun deviceLight() = device(false)
    @Test fun deviceDark() = device(true)

    private fun device(dark: Boolean) {
        var count = 0
        var turn: String? = "dispatch"
        val task = if (dark) "Check project folder" else "检查项目目录"
        val result = if (dark) "Review complete." else "检查完毕。"
        val question = Message("user", task, "source", createdAt = time)
        open(dark) { snapshot ->
            val workers = (1..count).map { Worker("mac-$it", "bot-1", task, "running", "demo-mac", "codex", session_id = "s-1") }
            snapshot.add("workers", gson.toJsonTree(workers))
            snapshot.rows("sessions").first { it.str("id") == "s-1" }.apply {
                addProperty("active_turn_id", turn)
                addProperty("status", if (turn != null || count > 0) "running" else "idle")
                add("messages", gson.toJsonTree(rows.map { it.wire() }))
            }
        }
        fun stage(name: String, dots: Boolean = false, text: String? = null) {
            val before = reads
            compose.runOnIdle { model.refresh() }
            waitFor { reads > before && !model.busy }
            if (text != null) compose.runOnIdle {
                model.receiveLiveStream(WorkspaceEvent("1", "chat.stream.snapshot", "s-1",
                    json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to turn, "seq" to 1, "text" to text)))
            }
            if (dots) tag("chat-thinking").assertIsDisplayed() else tag("chat-thinking").assertDoesNotExist()
            if (turn == null) tag("composer-send").assertExists() else tag("stop-$turn").assertIsDisplayed()
            if (count > 0) {
                tag("chat-activity").assertIsDisplayed().performClick()
                tag("chat-panel-Running").assertIsSelected()
                compose.onNodeWithText(if (dark) "1 device at work" else "1 台设备在工作", useUnmergedTree = true).assertIsDisplayed()
                tag("stop-device-demo-mac").assertIsDisplayed()
                compose.closeChatPanel()
            } else tag("chat-activity").assertDoesNotExist()
            if (text != null) compose.onNodeWithText(text, substring = true, useUnmergedTree = true).assertIsDisplayed()
            shot("device-$name")
        }
        rows = listOf(question)
        stage("thinking", dots = true)
        fun devices(n: Int) {
            count = n
            rows = listOf(question) + (1..2).map { i ->
                val card = HandoffCard("mac-$i", "request", null, null, null, "Mac $i", "pai", "device",
                    null, task, null, time, i.toLong(), null, null, if (i <= count) "running" else if (i == 2) "canceled" else "done",
                    if (count == 1 && i == 1) model.t("已追加引导", "Guidance added") else null, null, true)
                Message("assistant", "", "card-$i", createdAt = time, task_card = card, activityTurnId = "dispatch")
            }
        }
        devices(2)
        stage("parallel")
        devices(1)
        stage("remaining")
        compose.onNodeWithText(model.t("已取消", "Canceled"), substring = true, useUnmergedTree = true).assertDoesNotExist()
        tag("activity-toggle-mac-1").performClick()
        compose.onNodeWithText(model.t("已追加引导", "Guidance added"), substring = true, useUnmergedTree = true).assertDoesNotExist()
        tag("activity-toggle-mac-1").performClick()
        stage("progress", text = if (dark) "I updated the original task." else "已在原任务中追加要求。")
        compose.runOnIdle {
            model.receiveLiveStream(WorkspaceEvent("2", "chat.stream.end", "s-1",
                json("session_id" to "s-1", "bot_id" to "bot-1", "turn_id" to turn, "seq" to 2, "status" to "completed")))
        }
        turn = null
        stage("async")
        devices(0)
        turn = "receipt"
        stage("wake", dots = true)
        stage("reply", text = result)
        turn = null
        rows = rows + Message("assistant", result, "final", turnId = "receipt", createdAt = time)
        stage("final")
        compose.onAllNodesWithText(result, substring = true, useUnmergedTree = true).assertCountEquals(1)
    }

    @Test fun rejectedAttachmentStaysWithOriginal() {
        open(attachments = listOf(note))
        fail = 409
        val gate = kotlinx.coroutines.CompletableDeferred<Unit>()
        admission = gate
        draft("first")
        click("composer-send")
        waitFor { posts.size == 1 }
        draft("next")
        gate.complete(Unit)
        waitFor { !model.outbox.sending("s-1") }
        tag("composer-input").assertTextContains("next")
        assertFalse(model.hasDrafts("s-1"))
        val failed = model.outbox.rows.single()
        assertEquals("first", failed.text)
        assertEquals("f", failed.attachments.single().id)
        click("local-failed")
        click("local-retry")
        waitFor { posts.size == 2 && !model.outbox.sending("s-1") }
        assertEquals(posts.first(), posts.last())
        tag("composer-input").assertTextContains("next")
        assertFalse(model.hasDrafts("s-1"))
    }

    @Test fun archivedFailure() {
        open(failures = listOf(Message("assistant", "Unavailable", "failed", status = "failed", createdAt = time))) {
            it.rows("sessions").first { row -> row.str("id") == "s-1" }.addProperty("topic_status", "archived")
        }
        compose.onNodeWithText("Unavailable").assertIsDisplayed()
        tag("retry-failed").assertDoesNotExist()
    }

    @Test fun failureLight() = failure(false)
    @Test fun failureDark() = failure(true)

    private fun failure(dark: Boolean) {
        val reasons = if (dark) listOf("Model request timed out. Try again.", "The model returned no reply.")
            else listOf("模型请求超时，请重试", "模型未返回答复")
        open(dark, failures = reasons.mapIndexed { i, reason ->
            Message("assistant", if (i == 0) "" else reason, "failed$i", status = "failed",
                error = reason, replyToMessageId = "u", retryable = true, createdAt = time)
        } + Message("user", if (dark) "Send the notes" else "发送会议记录", "queued", status = "failed", createdAt = time))
        tag("retry-queued").assertIsDisplayed().assertIsEnabled()
        reasons.forEachIndexed { i, reason ->
            compose.onAllNodesWithText(reason, useUnmergedTree = true).assertCountEquals(1)
            tag("retry-failed$i").assertIsDisplayed().assertIsEnabled()
        }
        shot(if (dark) "failure-dark" else "failure-light")
    }

    private fun draft(text: String) = tag("composer-input").performTextReplacement(text)
    private fun accepted(count: Int = 1) = waitFor { posts.size == count && !model.outbox.has("s-1") &&
        model.replyDraft("s-1") == null && model.composerText(model.selection).isEmpty() }

    @Test fun timestampsLight() = timestamps(false)
    @Test fun timestampsDark() = timestamps(true)

    private fun timestamps(dark: Boolean) {
        open(dark = dark, timestamps = true)
        val draftText = if (dark) "Confirm tomorrow" else "明天上午确认"
        compose.runOnIdle { model.updateComposerText(Selection("bot-1", "s-2"), draftText) }
        val session = tag("conversation-row-s-1")
        if (session.isDisplayed()) {
            assertEquals("bot-2", model.book.sessions.single { it.id == "s-1" }.sourceBotId)
            session.assert(hasAnyDescendant(hasText(if (dark) "From " else "来自 ", substring = true)).not())
        }
        val draftRow = tag("conversation-row-s-2")
        if (draftRow.isDisplayed()) draftRow.assert(hasText(draftText, substring = true).not())
        shot("timestamps")
        for (id in listOf("u", "p")) {
            tag("chat-history").performScrollToNode(hasTestTag("message-time-$id"))
            val copy = compose.onNodeWithTag("message-copy-$id").assertTouchTarget()
                .assertContentDescriptionEquals(if (dark) "Copy" else "复制")
            val reply = compose.onNodeWithTag("message-reply-$id").assertTouchTarget()
                .assertContentDescriptionEquals(if (dark) "Reply" else "回复")
            assertTrue(copy.fetchSemanticsNode().touchBoundsInRoot.right <= reply.fetchSemanticsNode().touchBoundsInRoot.left)
            val stamp = tag("message-time-$id").onChildren().filterToOne(hasText("", substring = true)).fetchSemanticsNode().boundsInRoot
            assertTrue(reply.fetchSemanticsNode().touchBoundsInRoot.right <= stamp.left + 1)
            if (id == "u") assertEquals(tag("message-u").fetchSemanticsNode().boundsInRoot.right, stamp.right, 1f)
            reply.performTouchInput { click() }
            tag("quote-$id").assertIsDisplayed()
            if (id == "u") {
                click("cancel-reply")
                androidx.test.espresso.Espresso.closeSoftKeyboard()
            }
        }
        draft(if (dark) "OK" else "好")
        click("composer-send")
        accepted()
        assertEquals("p", posts.single().str("quoted_message_id"))
        compose.runOnIdle { compose.activity.window.insetsController?.hide(android.view.WindowInsets.Type.ime()) }
        tag("chat-history").performScrollToNode(hasTestTag("message-sent1"))
        val quote = tag("quote-p").assertTouchTarget()
        val bounds = quote.getUnclippedBoundsInRoot()
        assertTrue((bounds.right - bounds.left).value <= 241)
        val speaker = model.memberName(model.selection.bot)
        quote.assert(hasAnyDescendant(hasContentDescription(speaker)))
        quote.assert(hasAnyDescendant(hasText(speaker)).not())
        val summary = markdownSummary(rows.single { it.id == "p" }.text)
        quote.assert(hasAnyDescendant(hasText(summary)))
        assertFalse(summary.contains("**") || summary.contains('\n'))
        shot("sent-short")
        quote.performTouchInput { click() }
        waitFor { compose.onAllNodesWithTag("search-message-highlight-p").fetchSemanticsNodes().isNotEmpty() }
        val clipboard = TestClipboard()
        compose.runOnIdle { model.clipboard = clipboard }
        for (id in listOf("u", "p", "sent1")) {
            tag("chat-history").performScrollToNode(hasTestTag("message-time-$id"))
            val copy = tag("message-copy-$id")
            copy.performTouchInput { click() }
            compose.onNodeWithText(if (dark) "Copied" else "已复制").assertIsDisplayed()
            assertEquals(rows.single { it.id == id }.text, clipboard.text)
        }
    }

    @Test fun repeatMessageCopy() {
        val clip = TestClipboard()
        compose.runOnIdle { model.clipboard = clip }
        open(dark = true)
        val ids = mutableListOf<String>()
        for (id in listOf("u", "p")) {
            tag("chat-history").performScrollToNode(hasTestTag("message-time-$id"))
            val copy = tag("message-copy-$id")
            repeat(3) { index ->
                if (index == 1) clip.value = android.content.ClipData.newPlainText("B", "B")
                copy.assertIsEnabled().performTouchInput { click() }
                compose.runOnIdle {
                    assertEquals(rows.single { it.id == id }.text, clip.text)
                    ids += model.notificationCenter.toasts.single().id
                }
            }
        }
        assertEquals(6, clip.writes)
        assertTrue(clip.value!!.description.extras!!.getBoolean("android.content.extra.IS_SENSITIVE"))
        shot("repeat-chat")
        assertEquals(6, ids.distinct().size)
        tag("composer-input").performClick().performTextInput("Draft")
        tag("chat-history").performScrollToNode(hasTestTag("message-time-p"))
        tag("message-copy-p").performTouchInput { click() }
        compose.onNodeWithText("Copied").assertIsDisplayed()
        assertEquals(7, clip.writes)
        tag("composer-input").assertTextContains("Draft")
        shot("repeat-keyboard")
    }

    @Test fun ordinaryReplies() {
        open()
        for ((index, id) in listOf("u", "p").withIndex()) {
            tag("chat-history").performScrollToNode(hasTestTag("message-time-$id"))
            val copy = tag("message-copy-$id").getUnclippedBoundsInRoot()
            val reply = tag("message-reply-$id").getUnclippedBoundsInRoot()
            assertTrue(copy.right <= reply.left && (reply.right - reply.left).value >= 47 && (copy.right - copy.left).value >= 47)
            click("message-reply-$id")
            tag("quote-$id").assertIsDisplayed()
            draft("收到")
            click("composer-send")
            accepted(index + 1)
            assertEquals(id, posts.last().str("quoted_message_id"))
            assertFalse(posts.last().has("expected_version"))
            assertEquals(2, rows.count { it.pendingAnswer })
        }
        shot("ordinary")
    }

    @Test fun pendingLight() = pendingReply(false)
    @Test fun pendingDark() = pendingReply(true)

    private fun pendingReply(dark: Boolean) {
        open(dark = dark)
        val reply = tag("message-reply-q2").assertTouchTarget()
        val badge = tag("reply-status-q2").assertTextEquals(if (dark) "Reply" else "回复")
        badge.assert(hasAnyAncestor(hasTestTag("message-reply-q2")))
        val bounds = reply.fetchSemanticsNode().touchBoundsInRoot
        assertTrue(tag("message-copy-q2").fetchSemanticsNode().touchBoundsInRoot.right <= bounds.left)
        val stamp = tag("message-time-q2").onChildren().filterToOne(hasText("", substring = true)).fetchSemanticsNode().boundsInRoot
        assertTrue(bounds.right <= stamp.left + 1)
        assertEquals(stamp.center.y, badge.fetchSemanticsNode().boundsInRoot.center.y, 1f)
        shot("pending")
        reply.performTouchInput { click() }
        tag("quote-q2").assertIsDisplayed()
        tag("composer-input").assertIsFocused()
        draft(if (dark) "One hour" else "一小时")
        click("cancel-reply")
        tag("composer-input").assertTextContains(if (dark) "One hour" else "一小时")
        assertNull(model.replyDraft("s-1"))
        assertTrue(posts.isEmpty())
        click("message-reply-q2")
        val gate = kotlinx.coroutines.CompletableDeferred<Unit>()
        admission = gate
        val send = tag("composer-send").assertIsEnabled()
        shot("ready")
        val pixels = tag("composer-send-circle").captureToImage().toPixelMap()
        val fill = pixels[pixels.width / 4, pixels.height / 2]
        assertTrue(fill.blue - fill.red > 0.35f)
        try {
            send.performTouchInput { repeat(5) { click() } }
            waitFor { posts.isNotEmpty() }
            assertEquals(1, posts.size)
            send.assertIsNotEnabled()
            assertTrue(model.composerText(model.selection).isEmpty())
            assertNull(model.replyDraft("s-1"))
            shot("locked")
        } finally { gate.complete(Unit) }
        accepted()
        assertEquals("q2", posts.single().str("quoted_message_id"))
        assertEquals("q1", rows.single { it.pendingAnswer }.id)
        tag("message-reply-q2").assertDoesNotExist()
        tag("reply-status-q2").assertTextEquals(if (dark) "Replied" else "已回复")
        shot("answered")
    }

    @Test fun cycleAndLocate() {
        open(dark = true, history = true)
        click("pending-replies")
        tag("quote-q1").assertIsDisplayed()
        draft("Tuesday")
        click("pending-replies")
        tag("quote-q1").assertIsDisplayed()
        tag("composer-input").assertTextContains("Tuesday")
        shot("draft")
        click("composer-send")
        accepted()
        assertEquals(9L, posts.single()["expected_version"].asLong)
        assertEquals("queue", posts.single().str("delivery"))
        assertEquals(1, rows.count { it.pendingAnswer })
        waitFor { model.book.sessions.first { it.id == "s-1" }.messages.first().card_status == "confirmed" }
        tag("quote-q1").assertIsDisplayed()
        val pill = tag("pending-replies").getUnclippedBoundsInRoot()
        val bubble = tag("message-sent1").getUnclippedBoundsInRoot()
        assertTrue(pill.top >= bubble.bottom || pill.right <= bubble.left)
        shot("sent")
        click("quote-q1")
        waitFor { compose.onAllNodesWithTag("search-message-highlight-q1").fetchSemanticsNodes().isNotEmpty() }
        tag("reply-status-q1").assertTextEquals("Replied")
        shot("jump")
        click("reply-status-q1")
        waitFor { compose.onAllNodesWithTag("search-message-highlight-sent1").fetchSemanticsNodes().isNotEmpty() }
    }

    @Test fun cancelWithAttachment() {
        open(attachments = listOf(note))
        click("message-reply-q2")
        draft("30 分钟")
        click("composer-send")
        compose.onNodeWithText("回答仅支持文字", substring = true).assertIsDisplayed()
        shot("attachment")
        click("cancel-reply")
        tag("reply-draft").assertDoesNotExist()
        tag("composer-input").assertTextContains("30 分钟")
        assertTrue(model.hasDrafts("s-1"))
        assertTrue(posts.isEmpty())
    }

    @Test fun retrySameIntent() {
        open(dark = true)
        fail = 503
        click("message-reply-q2")
        draft("An hour")
        click("composer-send")
        waitFor { model.outbox.rows.singleOrNull()?.failed == true }
        assertEquals(1, posts.size)
        assertEquals(2, rows.count { it.pendingAnswer })
        tag("composer-input").assertTextContains("An hour")
        compose.onAllNodesWithTag("quote-q2", useUnmergedTree = true).assertCountEquals(2)
        shot("retry")
        fail = 710
        click("local-failed")
        click("local-retry")
        waitFor { posts.size == 2 && model.outbox.rows.singleOrNull()?.failed == true }
        assertEquals(LocalSend.Failure.HostOffline, model.outbox.rows.single().failure)
        fail = 0
        click("local-failed")
        click("local-retry")
        accepted(3)
        assertEquals(listOf(posts.first().str("client_message_id")), lookups)
        assertTrue(posts.all { it == posts.first() })
        assertFalse(posts.first().has("expected_version"))
        assertEquals(1, rows.count { it.id == "sent3" })
    }

    @Test fun conflictPreservesDraft() {
        open()
        fail = 409
        click("pending-replies")
        draft("周四")
        val before = reads
        click("composer-send")
        waitFor { reads > before && !model.outbox.has("s-1") }
        click("pending-replies")
        tag("composer-input").assertTextContains("周四")
        assertEquals("q1", model.replyDraft("s-1")!!.id)
        click("composer-send")
        compose.waitForIdle()
        assertEquals(1, posts.size)
        shot("conflict")
    }

    @Test fun lostReceipt() {
        open()
        fail = 504
        click("message-reply-q2")
        draft("两小时")
        click("composer-send")
        accepted()
        assertEquals(listOf(posts.single().str("client_message_id")), lookups)
        assertEquals(1, model.book.sessions.first { it.id == "s-1" }.messages.count { it.id == "sent1" })
    }

    @Test fun sessionAndAccount() {
        open(dark = true)
        click("pending-replies")
        draft("Friday")
        compose.runOnIdle { model.openChat("bot-1", "s-2") }
        waitFor { model.viewedConversation == "s-2" }
        tag("reply-draft").assertDoesNotExist()
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        waitFor { model.viewedConversation == "s-1" }
        tag("quote-q1").assertIsDisplayed()
        tag("composer-input").assertTextContains("Friday")
        compose.runOnIdle { account = "second"; model.refresh() }
        waitFor { model.workspace.account?.subject == "second" && !model.busy }
        assertNull(model.replyDraft("s-1"))
        assertTrue(model.composerText(Selection("bot-1", "s-1")).isEmpty())
    }

    @Test fun reconnectRedaction() {
        open()
        compose.runOnIdle {
            rows = rows + Message("user", "周三", "sent", createdAt = time, quote = MessageQuote("q1"))
            model.reconnectRealtime()
        }
        waitFor { model.book.sessions.first { it.id == "s-1" }.messages.last().id == "sent" }
        tag("quote-q1").assertIsNotEnabled()
        compose.onNodeWithText("原文不可用").assertIsDisplayed()
        shot("unavailable")
        assertTrue(posts.isEmpty())
    }

    @Test fun invalidVersionRefresh() {
        open()
        compose.runOnIdle {
            rows = rows.map { if (it.id == "q1") it.copy(question_card = it.question_card!!.copy(version = null)) else it }
            model.refresh()
        }
        waitFor { !model.busy }
        click("pending-replies")
        draft("周五")
        val before = reads
        click("composer-send")
        waitFor { reads > before }
        tag("composer-input").assertTextContains("周五")
        compose.runOnIdle {
            rows = rows.map { if (it.id == "q1") it.copy(question_card = it.question_card!!.copy(version = 10)) else it }
            model.refresh()
        }
        waitFor { !model.busy }
        click("composer-send")
        compose.waitForIdle()
        assertTrue(posts.isEmpty())
        assertNull(model.replyDraft("s-1")!!.version)
    }

    @Test fun ordinaryCannotApprove() {
        open()
        val card = QuestionCard("agent-approval", "权限申请", "", "访问文件", emptyList(),
            task_id = "task", activity_id = "approval", approval_id = "id",
            expires_at = java.time.Instant.now().plusSeconds(240).toString(), operation = "file", target = "workspace")
        compose.runOnIdle {
            rows = rows + Message("assistant", "", "approval", card, createdAt = time)
            model.refresh()
        }
        waitFor { !model.busy }
        tag("approval-allow-approval").assertExists()
        tag("message-reply-approval").assertDoesNotExist()
        draft("同意")
        click("composer-send")
        accepted()
        assertFalse(posts.single().has("quoted_message_id"))
        assertEquals(2, rows.count { it.pendingAnswer })
        assertNull(rows.single { it.id == "approval" }.card_status)
        tag("chat-history").performScrollToNode(hasTestTag("approval-allow-approval"))
        shot("approval")
    }
}
