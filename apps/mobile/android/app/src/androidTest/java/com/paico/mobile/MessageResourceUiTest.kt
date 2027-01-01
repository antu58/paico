package com.paico.mobile

import android.content.ContentUris
import android.graphics.Bitmap
import android.provider.MediaStore
import com.google.gson.JsonParser
import java.net.URI
import java.net.Proxy
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.*
import kotlinx.coroutines.runBlocking
import java.util.concurrent.TimeUnit
import okhttp3.Request
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import org.junit.Assume.assumeTrue
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.*
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import java.io.InputStream
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

/**
 * Run one action in apps/mobile/android using a single idle emulator (-read-only -no-snapshot),
 * a fresh test ID, ANDROID_SERIAL and a verified ignored, unique RUN_DIR. No real accounts.
 *   ./gradlew :app:assembleUiTest :app:assembleUiTestAndroidTest -PskiffApplicationId=com.paico.resource.case1 -PskiffGatewayOrigin=http://127.0.0.1:19011
 *   adb install -r app/build/outputs/apk/uiTest/app-uiTest.apk
 *   adb install -r app/build/outputs/apk/androidTest/uiTest/app-uiTest-androidTest.apk
 *   adb shell am instrument -w -e class com.paico.mobile.MessageResourceUiTest#previewFile com.paico.resource.case1.test/com.paico.mobile.IsolatedAndroidJUnitRunner
 *   adb exec-out run-as com.paico.resource.case1.uitest cat files/preview.png > "$RUN_DIR/preview.png"
 * Replace #previewFile and the PNG basename for other actions. Check OK (1 test), then inspect:
 * offlineCollapsed (wide) — confirmed offline source and visible extension, no read in offline.png.
 * previewFile (wide) — no read until tap, literal SVG, readable extension, collapsed.png and preview.png.
 * previewRaster (wide) — no MIME trust, bounded native PNG and JPEG decode in png.png and jpeg.png.
 * downloadBatch (wide) — one saved, one offline, top feedback and inline error in batch.png.
 * transferErrors (wide) — verify delivery warning, retained source, quota, busy and success without retry in errors.png.
 * fullArtifact (wide) — verify the last text at 64 KiB in full.png.
 * retryMove (phone) — retry excludes success, new rev needs confirmation, partial.png, confirm.png, running.png.
 * switchVersion (phone) — v2 then v1, fullscreen plain text and return in version-full.png, version.png.
 * CanvasCoreUiTest — use the isolated live Core to exercise native surface and Back.
 * fullscreenRoundTrip (wide) — double tap, Back, new authorization, zoom.png, zoom-closed.png.
 * fileReaders, fileFailures, videoRanges — pass -e dark true for English dark. For videoRanges first run:
 *   ffmpeg -f lavfi -i testsrc2=size=640x360:rate=24 -t 20 -an -c:v libx264 -g 24 -movflags +faststart "$RUN_DIR/clip.mp4"
 *   adb shell -T 'run-as com.paico.resource.case1.uitest sh -c "mkdir -p files && cat > files/clip.mp4"' < "$RUN_DIR/clip.mp4"
 * For the two actions below, use a fresh TestMessageResourcePreview and its RESOURCE_SNAPSHOT.
 * Set PORT to that local fixture port. No user tokens or cookies are forwarded.
 *   adb reverse tcp:$PORT tcp:$PORT
 *   adb shell am instrument -w -e snapshot "$RESOURCE_SNAPSHOT" -e class com.paico.mobile.MessageResourceUiTest#fixtureDownload com.paico.resource.case1.test/com.paico.mobile.IsolatedAndroidJUnitRunner
 *   adb reverse --remove tcp:$PORT
 * fixtureDownload — compare saved bytes to the fixture and check expanded source in saved.png.
 * fixtureCancel — check one card, changed rev and canceled state in initial.png and canceled.png.
 * Restore the original size and density and close the temporary emulator session.
 */
class MessageResourceUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private val model get() = ViewModelProvider(compose.activity)[AppModel::class.java]
    private val actions = mutableListOf<Pair<String?, Long>>()
    private val reads = mutableListOf<String>()
    private val source = "<svg onload='alert(1)'><image href='https://example.invalid/'/></svg>"
    private val item = ResourceItem("设计稿 · Version 2026 – review and approval.svg", source.length.toLong(),
        "image/svg+xml", "a", "desktop", "Design Mac")
    private fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
    private fun shot(scene: String) {
        compose.waitForIdle()
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        instrumentation.uiAutomation.waitForIdle(150, 5000)
        val bitmap = instrumentation.uiAutomation.takeScreenshot()
        instrumentation.targetContext.openFileOutput("$scene.png", 0).use {
            check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
        bitmap.recycle()
    }

    private val dark get() = InstrumentationRegistry.getArguments().getString("dark") == "true"
    private fun waitFor(id: String) {
        compose.waitUntil(10_000) { compose.onAllNodesWithTag(id, true).fetchSemanticsNodes().isNotEmpty() }
        tag(id).assertIsDisplayed()
    }

    private fun open(kind: String, items: List<ResourceItem>, dark: Boolean = false, status: String = "",
                     binary: Map<String, ByteArray> = emptyMap(), server: MockWebServer? = null, reply: String? = null) {
        val fixture = PreviewEndpoint(dark)
        val title = if (kind == "artifact") items.last().filename else if (dark) "Design" else "设计稿"
        val card = MessageResource("res", 1, kind, title, items, "move", "cloud", "Cloud", status)
        val row = if (reply == null) Message("assistant", title, "res", resource = card).wire()
            else Message("assistant", reply, "answer", resourceLinks = listOf(card)).wire()
        val client = server?.let {
            val gateway = Gateway("http://127.0.0.1:${it.port}")
            val auth = AuthClient(gateway, object : SessionStore {
                override fun read() = TokenSession("fixture", "", System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId)
                override fun write(session: TokenSession) = error("Unexpected write")
                override fun clear() = Unit
            })
            runBlocking { auth.restore() }
            auth.resourceClient()
        }
        val endpoint = object : Endpoint by fixture, ResourceClient {
            override suspend fun readPreview(card: MessageResource, item: ResourceItem, range: LongRange?, receive: (InputStream, Boolean) -> Unit) {
                if (client != null) return client.readPreview(card, item, range, receive)
                reads.add(card.path(item) + "?preview=1")
                receive(binary[item.id]?.inputStream() ?: source.byteInputStream(), false)
            }

            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val result = fixture.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") result.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }
                    .add("messages", gson.toJsonTree(listOf(row)))
                if (path.substringBefore('?') == "/api/v1/sessions/s-1/messages") return json("items" to listOf(row))
                return result
            }

            override suspend fun read(card: MessageResource, item: ResourceItem, receive: (InputStream) -> Unit) {
                reads.add(card.path(item))
                if (item.id == "b") throw ApiFailure(409, json("code" to "NODE_OFFLINE"))
                receive(binary[item.id]?.inputStream() ?: source.byteInputStream())
            }

            override suspend fun update(card: MessageResource, action: String?): MessageResource {
                if (client != null) return client.update(card, action)
                actions.add(action to card.rev)
                val state = if (action == "retry") "pending" else "running"
                return card.copy(rev = card.rev + 1, status = state, items = card.items.map {
                    if (it.status == "completed") it else it.copy(status = state, error_code = "", retryable = false, bytes_done = if (state == "running") 20 else 0)
                })
            }
        }
        start(endpoint, dark, idle = reply == null)
    }

    private fun start(endpoint: Endpoint, dark: Boolean, idle: Boolean = true) {
        val app = model
        compose.waitUntil(10_000) { !app.loading && !app.busy }
        compose.runOnIdle {
            app.changeLanguage(if (dark) Language.en else Language.zh)
            app.changeAppearance(if (dark) Appearance.dark else Appearance.light)
            app.enterPreview(endpoint)
        }
        compose.waitUntil(10_000) { app.preview && app.signedIn && !app.busy }
        compose.runOnIdle { app.openChat("bot-1", "s-1") }
        compose.waitUntil(10_000) { app.viewedConversation == "s-1" && !app.busy }
        if (idle) assertTrue(reads.isEmpty())
    }

    @Test fun replyLinksAndRaster() {
        val image = Bitmap.createBitmap(480, 240, Bitmap.Config.ARGB_8888)
        image.eraseColor(0xff354dce.toInt())
        android.graphics.Canvas(image).drawText("PaiCo", 48f, 140f, android.graphics.Paint().apply {
            textSize = 62f
            color = android.graphics.Color.WHITE
        })
        val png = java.io.ByteArrayOutputStream().also { check(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }.toByteArray()
        image.recycle()
        val html = "<body style='background:#d4f2ee'><h1>Studio</h1><script>document.body.innerHTML='WRONG'</script></body>".toByteArray()
        val link = "/api/v1/message-resources/res/files"
        open("files", listOf(
            item.copy(name = "Cover.png", id = "cover", mime_type = "image/png", size_bytes = png.size.toLong(), preview_kind = "image"),
            item.copy(name = "Studio.html", id = "web", mime_type = "text/html", size_bytes = html.size.toLong(), preview_kind = "text")),
            dark, binary = mapOf("cover" to png, "web" to html),
            reply = "主页的配图和网页预览都在这里。\n\n![封面]($link/cover)\n\n[网页预览]($link/web)\n\n[其他]($link/other)")
        tag("resource-res").assertDoesNotExist()
        waitFor("result-image-cover")
        assertEquals(listOf("$link/cover?preview=1"), reads)
        shot("reply-inline")
        tag("result-image-cover").assertHasClickAction().performTouchInput { click() }
        waitFor("resource-fullscreen")
        waitFor("resource-zoom")
        tag("resource-download").assertIsDisplayed()
        shot("reply-zoom")
        androidx.test.espresso.Espresso.pressBack()
        compose.onNodeWithText("网页预览 ↗", useUnmergedTree = true).performTouchInput { click(androidx.compose.ui.geometry.Offset(16f, center.y)) }
        waitFor("artifact-page")
        tag("resource-download").assertIsDisplayed()
        assertEquals("$link/web?preview=1", reads.last())
        Thread.sleep(400)
        shot("reply-web")
        tag("resource-source-toggle").performTouchInput { click() }
        waitFor("file-source")
        compose.onNodeWithText("WRONG", substring = true).assertIsDisplayed()
        tag("resource-source-toggle").performTouchInput { click() }
        waitFor("artifact-page")
        androidx.test.espresso.Espresso.pressBack()
        waitFor("result-image-cover")
    }

    @Test fun offlineCollapsed() {
        open("files", listOf(item.copy(node_id = "demo-linux", device_name = "Linux", name = "项目报告".repeat(150) + ".pdf")))
        tag("preview-a").performClick()
        waitFor("file-error")
        tag("resource-download").assertIsDisplayed()
        assertTrue(reads.isEmpty())
        shot("offline")
    }

    @Test fun previewFile() {
        open("files", listOf(item.copy(preview_kind = "text")))
        tag("preview-a").assertIsDisplayed()
        shot("link")
        tag("preview-a").performClick()
        compose.waitUntil(5_000) { compose.onAllNodesWithText(source).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText(source).assertIsDisplayed()
        assertEquals(listOf("/api/v1/message-resources/res/files/a?preview=1"), reads)
        shot("preview")
    }

    @Test fun previewRaster() {
        val bitmap = Bitmap.createBitmap(512, 256, Bitmap.Config.ARGB_8888)
        bitmap.eraseColor(android.graphics.Color.LTGRAY)
        val paint = android.graphics.Paint().apply { color = android.graphics.Color.DKGRAY }
        android.graphics.Canvas(bitmap).drawCircle(256f, 128f, 80f, paint)
        val bytes = listOf("png" to Bitmap.CompressFormat.PNG, "jpeg" to Bitmap.CompressFormat.JPEG).associate { (name, format) ->
            name to java.io.ByteArrayOutputStream().also { check(bitmap.compress(format, 80, it)) }.toByteArray()
        }
        bitmap.recycle()
        open("files", bytes.map { (name, data) -> item.copy(name = "Sample.$name", mime_type = "image/$name", preview_kind = "image", id = name, size_bytes = data.size.toLong()) },
            binary = bytes)
        bytes.keys.forEach { name ->
            tag("preview-$name").performClick()
            waitFor("resource-zoom")
            shot(name)
            androidx.test.espresso.Espresso.pressBack()
        }
    }

    @Test fun fullscreenRoundTrip() {
        val bitmap = Bitmap.createBitmap(480, 320, Bitmap.Config.ARGB_8888)
        bitmap.eraseColor(android.graphics.Color.LTGRAY)
        android.graphics.Canvas(bitmap).drawCircle(240f, 160f, 90f, android.graphics.Paint().apply {
            color = android.graphics.Color.DKGRAY
        })
        val bytes = java.io.ByteArrayOutputStream().also { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }.toByteArray()
        bitmap.recycle()
        open("files", listOf(item.copy(name = "Study.png", mime_type = "image/png", preview_kind = "image", size_bytes = bytes.size.toLong())),
            dark = true, binary = mapOf("a" to bytes))
        tag("preview-a").performClick()
        waitFor("resource-zoom")
        tag("resource-zoom").performTouchInput { doubleClick() }
        tag("resource-zoom").assert(hasStateDescription("200%"))
        shot("zoom")
        androidx.test.espresso.Espresso.pressBack()
        tag("resource-fullscreen").assertDoesNotExist()
        tag("preview-a").performClick()
        waitFor("resource-zoom")
        compose.onNodeWithContentDescription("Exit full screen").performClick()
        tag("resource-zoom").assertDoesNotExist()
        assertEquals(2, reads.size)
        shot("zoom-closed")
    }

    @Test fun activityEdgesAndAttachment() {
        val fixture = PreviewEndpoint(dark)
        val path = "/api/v1/attachments/chart/content"
        val image = Bitmap.createBitmap(320, 180, Bitmap.Config.ARGB_8888)
        image.eraseColor(android.graphics.Color.WHITE)
        val canvas = android.graphics.Canvas(image)
        val pen = android.graphics.Paint().apply { color = 0xffaaaaaa.toInt() }
        for (x in 0..320 step 16) canvas.drawLine(x.toFloat(), 0f, x.toFloat(), 180f, pen)
        for (y in 0..180 step 16) canvas.drawLine(0f, y.toFloat(), 320f, y.toFloat(), pen)
        pen.color = 0xff243480.toInt()
        pen.strokeWidth = 3f
        for (x in 0..320 step 64) {
            canvas.drawLine(x.toFloat(), 145f, x + 32f, 14f, pen)
            canvas.drawLine(x + 32f, 14f, x + 64f, 145f, pen)
        }
        val png = java.io.ByteArrayOutputStream().also { check(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }.toByteArray()
        image.recycle()
        val chart = Attachment("chart", "chart.png", "image/png", png.size.toLong(), "image", path)
        val note = Attachment("note", "复核清单 Notes.txt", "text/plain", 20, "file", "/api/v1/attachments/note/content")
        val rows = List(38) { i -> Message("assistant", "第 $i 项校验基线。\n\n逐项核对图片、文件和记录。", "item$i",
            attachments = if (i == 12) listOf(chart, note) else emptyList()).wire() }
        start(object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.substringBefore('?') == "/api/v1/sessions/s-1/messages") return json("items" to rows)
                return fixture.request(path, method, body).also { result ->
                    if (path.substringBefore('?') == "/api/v1/workspace") {
                        val main = Conversation("s-1", "bot-1", isMain = true, beforeCursor = "").wire()
                        main.add("messages", gson.toJsonTree(rows))
                        result.asJsonObject.add("sessions", gson.toJsonTree(listOf(main)))
                        result.asJsonObject.add("workers", gson.toJsonTree(listOf(
                            Worker("work", "bot-1", "复核", "running", "demo-mac", "codex", session_id = "s-1"))))
                    }
                }
            }
            override suspend fun attachmentContent(path: String) = png.also { check(path == chart.content_url) }
        }, dark)
        val history = tag("chat-history")
        val pill = tag("chat-activity")
        val avatar = tag("pai-header")
        fun bounds(name: String) = tag(name).assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        val hit = bounds("chat-activity")
        val minimum = with(compose.density) { 48.dp.roundToPx() }
        assertTrue(hit.height >= minimum && hit.width >= minimum)
        assertTrue(bounds("pai-header").bottom <= hit.top)
        avatar.assertTouchTarget()
        for (y in listOf(1f, hit.height - 2f)) {
            pill.performTouchInput { click(Offset(center.x, y)) }
            tag("chat-panel-Running").assertIsSelected()
            compose.closeChatPanel()
        }
        history.performScrollToIndex(0)
        assertTrue(bounds("message-item0").top >= hit.bottom)
        history.performScrollToKey("item11")
        waitFor("attachment-picture")
        val side = with(compose.density) { 30.dp.toPx() }
        val target = hit.top + side
        val scroll = bounds("attachment-picture").top - hit.top
        history.performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, scroll) }
        val picture = bounds("attachment-picture")
        val point = Offset(picture.center.x, target)
        assertTrue(point.x < hit.left && picture.contains(point))
        val pane = bounds("chat-history")
        history.performTouchInput { click(point - pane.topLeft) }
        waitFor("resource-zoom")
        androidx.test.espresso.Espresso.pressBack()
        tag("chat-panel").assertDoesNotExist()
        val before = bounds("message-item13").top
        history.performTouchInput {
            down(point - pane.topLeft)
            moveBy(Offset(0f, side * 2))
            advanceEventTime(200)
            up()
        }
        assertTrue(bounds("message-item13").top > before)
        tag("resource-zoom").assertDoesNotExist()
        tag("chat-panel").assertDoesNotExist()
    }

    @Test fun markdownImage() {
        val png = java.io.ByteArrayOutputStream().also { out ->
            Bitmap.createBitmap(160, 80, Bitmap.Config.ARGB_8888).apply {
                eraseColor(0xff1c8799.toInt())
                compress(Bitmap.CompressFormat.PNG, 100, out)
            }
        }.toByteArray()
        val path = "/api/v1/attachments/photo/content"
        val photo = Attachment("photo", "photo.png", "image/png", png.size.toLong(), "image", path)
        val rows = listOf(Message("user", "Photo", "first", attachments = listOf(photo)).wire(),
            Message("assistant", "Before ![QA sample]($path) after", "reply").wire())
        val fixture = PreviewEndpoint(dark)
        start(object : Endpoint by fixture {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.substringBefore('?') == "/api/v1/sessions/s-1/messages") return json("items" to rows)
                return fixture.request(path, method, body).also {
                    if (path.substringBefore('?') == "/api/v1/workspace") it.asJsonObject.rows("sessions")
                        .first { row -> row.str("id") == "s-1" }.add("messages", gson.toJsonTree(rows))
                }
            }
            override suspend fun attachmentContent(path: String): ByteArray {
                check(path == photo.content_url)
                return png
            }
        }, dark)
        waitFor("chat-markdown-image")
        val image = tag("chat-markdown-image")
        val bounds = image.fetchSemanticsNode().boundsInWindow
        assertEquals(2f, bounds.width / bounds.height, .05f)
        shot("markdown-image")
        image.performTouchInput { click() }
        waitFor("resource-zoom")
        shot("markdown-image-full")
        androidx.test.espresso.Espresso.pressBack()
        image.assertIsDisplayed()
    }

    @Test fun fileReaders() {
        val doc = android.graphics.pdf.PdfDocument()
        val pdf = try {
            (1..2).forEach { n ->
                val page = doc.startPage(android.graphics.pdf.PdfDocument.PageInfo.Builder(600, 800, n).create())
                page.canvas.drawText("Review $n", 300f, 400f, android.graphics.Paint().apply {
                    textSize = 40f
                    textAlign = android.graphics.Paint.Align.CENTER
                })
                doc.finishPage(page)
            }
            java.io.ByteArrayOutputStream().also(doc::writeTo).toByteArray()
        } finally { doc.close() }
        val md = "# Report\n\n- **Updated**\n- [Site](https://example.invalid) ![Local](file:///x)\n\n```\nprintln(42)\n```"
        val rows = listOf(
            item.copy(id = "md", name = "Review and approval ".repeat(12) + ".md", preview_kind = "markdown", mime_type = "text/markdown"),
            item.copy(id = "src", preview_kind = "text", size_bytes = 1048577),
            item.copy(id = "pdf", name = "Review.pdf", preview_kind = "pdf", mime_type = "application/pdf", size_bytes = pdf.size.toLong()),
            item.copy(id = "zip", name = "Review.zip", preview_kind = "none"),
            item.copy(id = "bin", name = "notes.txt", preview_kind = "other")
        )
        open("files", rows, dark, binary = mapOf("md" to md.toByteArray(), "pdf" to pdf))
        tag("preview-zip").performClick()
        waitFor("file-unsupported")
        tag("resource-download").assertIsDisplayed()
        androidx.test.espresso.Espresso.pressBack()
        tag("preview-bin").assertIsDisplayed()
        shot("files")
        tag("composer-input").performTouchInput { click() }.performTextReplacement("Draft")
        compose.waitForChatKeyboard()
        val link = tag("preview-md").performScrollTo()
        val node = link.fetchSemanticsNode()
        val bounds = node.boundsInWindow
        assertTrue(node.positionInRoot.y >= tag("chat-pane").fetchSemanticsNode().boundsInRoot.top - 1)
        assertEquals(node.size.height.toFloat(), bounds.height, 1f)
        assertFalse(tag("page-top-bar").fetchSemanticsNode().boundsInWindow.contains(bounds.center))
        link.performTouchInput { click() }
        waitFor("file-markdown")
        compose.onNodeWithText("Report").assertIsDisplayed()
        shot("markdown")
        androidx.test.espresso.Espresso.pressBack()
        tag("preview-src").performScrollTo().performClick()
        waitFor("file-truncated")
        compose.waitUntil(5_000) {
            android.view.inspector.WindowInspector.getGlobalWindowViews().any {
                it.hasWindowFocus() && it.rootWindowInsets?.isVisible(android.view.WindowInsets.Type.ime()) == false
            }
        }
        compose.onNodeWithText(source).assertIsDisplayed()
        shot("source")
        androidx.test.espresso.Espresso.pressBack()
        tag("preview-pdf").performScrollTo().performClick()
        waitFor("resource-zoom")
        shot("pdf-first")
        tag("pdf-next").performClick()
        compose.waitUntil(5000) { compose.onAllNodesWithText("2 / 2").fetchSemanticsNodes().isNotEmpty() }
        waitFor("resource-zoom")
        tag("resource-zoom").performTouchInput { doubleClick() }
        tag("resource-zoom").assert(hasStateDescription("200%"))
        shot("pdf")
        androidx.test.espresso.Espresso.pressBack()
        tag("composer-input").assertTextContains("Draft").assertIsFocused()
        tag("preview-src").performScrollTo().performClick()
        waitFor("file-truncated")
        compose.runOnIdle { model.setActive(false); model.setActive(true) }
        tag("resource-fullscreen").assertDoesNotExist()
        compose.onNodeWithText(source).assertDoesNotExist()
        tag("preview-src").performScrollTo().performClick()
        waitFor("file-truncated")
        compose.runOnIdle { model.enterPreview(PreviewEndpoint(!dark)) }
        compose.waitUntil(10_000) { model.signedIn && !model.busy && model.fileClient == null }
        tag("resource-fullscreen").assertDoesNotExist()
        compose.onNodeWithText(source).assertDoesNotExist()
    }

    @Test fun fileFailures() {
        MockWebServer().use { server ->
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            val fresh = MessageResource("res", 1, "files", "", listOf(item.copy(preview_kind = "text")), "", "", "", "")
            server.enqueue(MockResponse().setBody(fresh.wire().toString()))
            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"code":"ACCESS_REVOKED"}"""))
            server.enqueue(MockResponse().setBody(fresh.wire().toString()))
            server.enqueue(MockResponse().setHeader("Content-Type", "text/plain").setBody(source).setBodyDelay(2, TimeUnit.SECONDS))
            open("files", listOf(item), dark, server = server)
            waitFor("preview-a")
            assertEquals(0, server.requestCount)
            tag("preview-a").performClick()
            waitFor("file-error")
            assertEquals(fresh.path, server.takeRequest().path)
            compose.onNodeWithText(if (dark) "Access revoked" else "访问权限已撤销").assertIsDisplayed()
            shot("denied")
            androidx.test.espresso.Espresso.pressBack()
            tag("preview-a").performClick()
            waitFor("file-loading")
            compose.waitUntil(5000) { server.requestCount == 4 }
            shot("loading")
            compose.runOnIdle { model.setToolNetworkAvailable(false) }
            waitFor("file-error")
            shot("offline")
            compose.runOnIdle { model.openChat("bot-1", "s-2") }
            compose.waitUntil(5000) { model.viewedConversation == "s-2" }
            tag("resource-fullscreen").assertDoesNotExist()
            compose.onNodeWithText(source).assertDoesNotExist()
        }
    }

    @Test fun videoRanges() {
        val clip = compose.activity.openFileInput("clip.mp4").use { it.readBytes() }
        check(clip.size > 1 shl 20)
        val file = item.copy(name = "clip.mp4", mime_type = "video/mp4", preview_kind = "video", size_bytes = clip.size.toLong())
        val offsets = java.util.concurrent.CopyOnWriteArrayList<Int>()
        MockWebServer().use { server ->
            server.dispatcher = object : okhttp3.mockwebserver.Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    check(request.path == "/api/v1/message-resources/res/files/a?preview=1" && request.getHeader("Authorization") == "Bearer fixture")
                    val (start, end) = requireNotNull(request.getHeader("Range")).removePrefix("bytes=").split('-').map(String::toInt)
                    offsets.add(start)
                    return MockResponse().setResponseCode(206).setHeader("Content-Type", "video/mp4").setHeader("Accept-Ranges", "bytes")
                        .setHeader("Content-Range", "bytes $start-$end/${clip.size}")
                        .setBody(okio.Buffer().write(clip, start, end - start + 1)).setBodyDelay(100, TimeUnit.MILLISECONDS)
                }
            }
            server.start(java.net.InetAddress.getByName("127.0.0.1"), 0)
            open("files", listOf(file), dark, server = server)
            tag("preview-a").performClick()
            waitFor("video-play")
            tag("video-play").performClick()
            waitFor("video-pause")
            tag("video-pause").performClick()
            tag("video-seek").performTouchInput { swipe(center, centerRight * .85f) }
            compose.waitUntil(10_000) { offsets.any { it > clip.size / 2 } }
            check(offsets.zipWithNext().any { (a, b) -> b - a > 262144 })
            tag("video-play").performClick()
            compose.waitUntil(5_000) {
                compose.onAllNodesWithText("0:17 / 0:20").fetchSemanticsNodes().isNotEmpty()
            }
            compose.activity.openFileOutput("ranges.txt", 0).bufferedWriter().use {
                it.write("206 bytes, total ${clip.size}, starts $offsets")
            }
            shot("video")
            compose.runOnIdle { model.setToolNetworkAvailable(false) }
            waitFor("file-error")
            tag("video-play").assertDoesNotExist()
            androidx.test.espresso.Espresso.pressBack()
        }
    }

    @Test fun downloadBatch() {
        open("files", listOf(item.copy(preview_kind = "none"), item.copy(id = "b", device_name = "Offline PC", name = "Notes.txt")), dark = true)
        tag("preview-a").performClick()
        tag("resource-download").performClick()
        compose.onNodeWithText("Download all").performClick()
        compose.waitUntil(10_000) { compose.onAllNodesWithText("Source offline").fetchSemanticsNodes().isNotEmpty() }
        assertEquals(listOf("a", "b"), reads.map { it.substringAfterLast("/") })
        compose.onNodeWithText("Source offline").assertIsDisplayed()
        assertEquals("1 saved, 1 failed", model.notificationCenter.toasts.last().let { it.titleEn })
        shot("batch")
    }

    @Test fun transferErrors() {
        val states = listOf("DELIVERY_UNKNOWN", "SOURCE_RETAINED", "BUSY", "CLOUD_STORAGE_QUOTA_EXCEEDED", "")
        open("transfer", states.mapIndexed { index, code ->
            item.copy(id = "f$index", name = "文件 $index.txt", status = if (code.isEmpty()) "completed" else "failed",
                error_code = code, retryable = index < 2)
        }, dark = dark, status = "partial")
        val details = if (dark) listOf("Delivery unconfirmed", "Delivered, source retained", "Device busy", "Personal cloud storage is full", "Completed")
            else listOf("送达未确认，请先核对接收目录", "已送达，源文件保留", "设备忙，请稍后重试", "个人云空间不足，请清理文件后重试", "已完成")
        for (detail in details) {
            compose.onNodeWithText(detail, substring = true).assertIsDisplayed()
        }
        tag("resource-retry").assertDoesNotExist()
        assertTrue(actions.isEmpty())
        shot("errors")
    }

    @Test fun fullArtifact() {
        val content = "文".repeat(4094) + "é" + "a".repeat(53249) + "END"
        val versions = (1L..50L).map {
            item.copy(id = "", version = it, name = "notes.txt", size_bytes = 65536, mime_type = "text/plain")
        }
        open("artifact", versions, binary = mapOf("" to content.toByteArray()))
        tag("resource-open-res").performClick()
        waitFor("file-source")
        tag("file-source").performScrollToIndex(14)
        compose.onNodeWithText("END", substring = true).assertIsDisplayed()
        shot("full")
    }

    @Test fun retryMove() {
        open("transfer", listOf(item.copy(status = "failed", retryable = true, error_code = "NODE_OFFLINE"),
            item.copy(id = "b", name = "Sent.txt", status = "completed")), dark = true, status = "partial")
        shot("partial")
        tag("resource-retry").performClick()
        compose.onNodeWithText("Sent.txt").assertDoesNotExist()
        tag("resource-confirm").performClick()
        assertEquals(listOf("retry" to 1L), actions)
        shot("confirm")
        tag("resource-move").performClick()
        assertEquals(listOf("retry" to 1L, "confirm" to 2L), actions)
        tag("resource-confirm").assertDoesNotExist()
        compose.onNodeWithText("20 B /", substring = true).assertIsDisplayed()
        shot("running")
    }

    @Test fun standaloneCard() = standalone(false)
    @Test fun standaloneReply() = standalone(true)

    private fun standalone(linked: Boolean) {
        val html = """
            <!doctype html><html lang="zh"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><style>
            :root{color-scheme:light dark}body{margin:12px;font:16px system-ui;background:light-dark(#eef2fa,#101525)}
            main{padding:24px;border-radius:24px;background:#304acb;color:white;display:grid;gap:14px}
            main.on{background:#08765a}b{font-size:30px}button{border:0;background:white;color:#192749;border-radius:24px;padding:12px;font:bold 16px system-ui}
            @media(max-width:340px){main{padding:14px;border-radius:16px}b{font-size:23px}}
            </style></head><body><main><span>STUDIO / 01 · 设备状态</span><b>待机</b><span id="detail">任务已暂停</span><button>开始运行</button></main>
            <script>
            const card=document.querySelector('main'),button=document.querySelector('button');
            button.onclick=()=>{const on=card.classList.toggle('on');card.querySelector('b').textContent=on?'运行中':'待机';document.getElementById('detail').textContent=on?'正在同步 · 3 项':'任务已暂停';button.textContent=on?'暂停':'开始运行'}
            </script></body></html>
        """.trimIndent()
        val bytes = html.toByteArray()
        val marker = json("schema" to 1, "kind" to "html", "complete" to true, "mode" to "standalone", "assets" to listOf<String>())
        val entry = ResourceItem("sample.html", bytes.size.toLong(), "text/html", version = 1, canvas = marker)
        val reply = if (linked) "answer" else null
        open("artifact", listOf(entry), dark = dark, binary = mapOf("" to bytes),
            reply = if (linked) "作品 [Studio](/api/v1/message-resources/res/versions/1) 可预览。" else null)
        val client = object : CanvasClient {
            override val expires = System.currentTimeMillis() + 240000
            override suspend fun request(key: CanvasKey, body: JsonObject?): JsonObject {
                check(body == null && key.message == "res" && key.version == 1L && key.reply == reply)
                return json("schema" to 1, "owner" to "one", "session_id" to "s-1", "message_id" to "res",
                    "version" to 1, "mode" to "standalone", "size_bytes" to bytes.size, "html" to html,
                    "sha256" to java.security.MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { "%02x".format(it) },
                    "expires_at" to java.time.Instant.ofEpochMilli(expires).toString(), "assets" to emptyList<String>(),
                    "surface" to emptyList<String>(), "state" to JsonObject(), "state_rev" to 0, "delivered_rev" to 0,
                    "edit_id" to "").apply { add("saved_at", com.google.gson.JsonNull.INSTANCE) }
            }
        }
        // PreviewEndpoint intentionally has no authenticated canvas service. Install only in the test process.
        compose.runOnIdle {
            val field = AppModel::class.java.getDeclaredField("canvases").apply { isAccessible = true }
            @Suppress("UNCHECKED_CAST")
            val hosts = field.get(model) as MutableMap<String, CanvasHost>
            hosts["s-1"] = CanvasHost(kotlinx.coroutines.MainScope(), client, "one",
                CanvasSession(model.draftAccountScope, "s-1", System::currentTimeMillis), { _, _ -> }) { true }
        }
        tag("artifact-page").assertDoesNotExist()
        val link = if (linked) compose.onNodeWithText("作品 Studio ↗ 可预览。", useUnmergedTree = true) else tag("resource-open-res")
        if (linked) {
            tag("resource-res").assertDoesNotExist()
            shot("markdown")
            link.performTouchInput { click(center) }
        } else link.performClick()
        waitFor("artifact-page")
        val web = compose.runOnIdle {
            val key = CanvasKey(model.draftAccountScope, "s-1", "res", 1, reply)
            val msg = checkNotNull(key.row(model.book.sessions.first { it.id == "s-1" }))
            val host = checkNotNull(model.canvasFor("s-1"))
            val held = host.acquire(msg, msg.resource!!.items.last(), reply)
            checkNotNull(held.page).also { host.detach(held) }
        }
        fun js(script: String): String {
            val result = java.util.concurrent.CompletableFuture<String>()
            compose.runOnUiThread { web.evaluateJavascript(script) { result.complete(it) } }
            return result.get(4, TimeUnit.SECONDS)
        }
        fun verify(scene: String, active: Boolean) {
            compose.waitUntil(5000) { js("document.querySelector('b')?.textContent") == if (active) "\"运行中\"" else "\"待机\"" }
            assertEquals(if (active) "\"rgb(8, 118, 90)\"" else "\"rgb(48, 74, 203)\"",
                js("getComputedStyle(document.querySelector('main')).backgroundColor"))
            Thread.sleep(350)
            shot(scene)
        }
        tag("resource-fullscreen").assertIsDisplayed()
        verify("initial", false)
        assertEquals(dark.toString(), js("matchMedia('(prefers-color-scheme: dark)').matches"))
        js("document.querySelector('button').click()")
        verify("active", true)
        js("document.querySelector('button').click()")
        verify("paused", false)
        assertEquals("true", js("!window.Android && !window.open && !window.RTCPeerConnection && origin==='null'"))
        js("fetch('https://example.invalid/').then(()=>window.sent=true,()=>window.sent=false);void 0")
        compose.waitUntil(3000) { js("window.sent") == "false" }
        js("location.href='https://example.invalid/'")
        verify("blocked", false)
        tag("resource-source-toggle").performClick()
        waitFor("file-source")
        shot("source")
        tag("resource-source-toggle").performClick()
        waitFor("artifact-page")
        androidx.test.espresso.Espresso.pressBack()
        tag("resource-fullscreen").assertDoesNotExist()
        link.assertIsDisplayed()
    }

    @Test fun htmlWithoutGrantOffersSourceOnDemand() {
        open("artifact", listOf(item.copy(name = "device-status-card-redesign.html", mime_type = "text/html",
            version = 1L, id = "", device_name = "", size_bytes = 27000L)), dark = dark,
            binary = mapOf("" to "<h1>Devices</h1>".padEnd(27000).toByteArray()))
        tag("artifact-page").assertDoesNotExist()
        compose.onAllNodesWithText("device-status-card-redesign.html", useUnmergedTree = true).assertCountEquals(1)
        tag("resource-open-res").performClick()
        waitFor("artifact-page")
        Thread.sleep(400)
        shot("artifact-static")
        tag("resource-source-toggle").performClick()
        waitFor("file-source")
        shot("artifact-source")
        androidx.test.espresso.Espresso.pressBack()
        tag("file-source").assertDoesNotExist()
        assertEquals(1, reads.size)
    }

    @Test fun switchVersion() {
        open("artifact", (1L..2L).map { item.copy(version = it, id = "", device_name = "") })
        tag("resource-open-res").performClick()
        waitFor("file-source")
        androidx.test.espresso.Espresso.pressBack()
        tag("resource-versions").performClick()
        compose.onNodeWithText("v1").performClick()
        tag("resource-open-res").performClick()
        waitFor("file-source")
        assertEquals(listOf("2", "1"), reads.map { it.substringAfterLast("/") })
        compose.onNodeWithText(source).assertIsDisplayed()
        shot("version-full")
        androidx.test.espresso.Espresso.pressBack()
        tag("file-source").assertDoesNotExist()
        shot("version")
    }

    private fun fixtureCard(kind: String): MessageResource {
        val snapshot = InstrumentationRegistry.getArguments().getString("snapshot").orEmpty()
        assumeTrue(snapshot.isNotBlank())
        require(snapshot.matches(Regex("http://127[.]0[.]0[.]1:[0-9]+/api/v1/sessions/[a-zA-Z0-9_-]+/messages")))
        val origin = snapshot.removeSuffix(URI(snapshot).path)
        val http = OkHttpClient.Builder().proxy(Proxy.NO_PROXY).followRedirects(false)
            .followSslRedirects(false).retryOnConnectionFailure(false).build()
        fun get(url: String, post: JsonObject? = null) = http.newCall(Request.Builder().url(url).apply {
            if (post != null) post(post.toString().toRequestBody("application/json".toMediaType()))
        }.build()).execute()
        val messages = get(snapshot).use {
            require(it.isSuccessful)
            JsonParser.parseString(requireNotNull(it.body).string()).asJsonObject.rows("items")
        }
        val sessionId = URI(snapshot).path.substringBeforeLast('/').substringAfterLast('/')
        for (message in messages) {
            assertEquals(sessionId, message.str("session_id"))
            message.addProperty("session_id", "s-1")
        }
        val rows = messages.map { Message.from(it) }
        val reply = rows.single { it.results.size == 3 }
        val transfers = rows.mapNotNull { it.resource }
        assertEquals(listOf("transfer", "transfer"), transfers.map { it.kind })
        val target = if (kind == "files") reply.resourceLinks.single { it.kind == kind }
            else transfers.single { it.operation == "move" }
        require(target.path.matches(Regex("/api/v1/message-resources/[a-zA-Z0-9_-]+")))
        val fixture = PreviewEndpoint(false)
        val endpoint = object : Endpoint by fixture, ResourceClient {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.substringBefore('?') == "/api/v1/sessions/s-1/messages") return json("items" to messages)
                return fixture.request(path, method, body).also { value ->
                    if (path.substringBefore('?') == "/api/v1/workspace") value.asJsonObject.rows("sessions").first { it.str("id") == "s-1" }
                        .add("messages", gson.toJsonTree(messages))
                }
            }
            override suspend fun readPreview(card: MessageResource, item: ResourceItem, range: LongRange?, receive: (InputStream, Boolean) -> Unit) {
                require(card == target && kind == "files" && item in card.items && range == null)
                withContext(Dispatchers.IO) {
                    get(origin + card.path(item) + "?preview=1").use {
                        require(it.isSuccessful)
                        it.checkPreview(requireNotNull(item.previewKind), item.size_bytes, null)
                        receive(requireNotNull(it.body).byteStream(), false)
                    }
                }
            }
            override suspend fun read(card: MessageResource, item: ResourceItem, receive: (InputStream) -> Unit) {
                require(card == target && kind == "files")
                val path = card.path(item)
                require(path.matches(Regex("/api/v1/message-resources/[a-zA-Z0-9_-]+/files/[a-zA-Z0-9_-]+")))
                get(origin + path).use {
                    require(it.isSuccessful)
                    receive(requireNotNull(it.body).byteStream())
                }
            }
            override suspend fun update(card: MessageResource, action: String?) = withContext(Dispatchers.IO) {
                require(card == target && action == "cancel" && card.status == "pending")
                get(origin + card.path + "/cancel", json("rev" to card.rev)).use {
                    require(it.isSuccessful)
                    requireNotNull(MessageResource.parse(JsonParser.parseString(requireNotNull(it.body).string()).asJsonObject, card.id))
                }
            }
        }
        start(endpoint, false)
        waitFor("chat-history")
        tag("chat-history").performScrollToKey(if (kind == "files") reply.id else target.id)
        if (kind == "transfer") tag("resource-${target.id}").assertIsDisplayed()
        else tag("resource-${target.id}").assertDoesNotExist()
        return target
    }

    @Test fun fixtureDownload() {
        val files = fixtureCard("files")
        val entry = files.items.first()
        compose.onNodeWithText(entry.name + " ↗", useUnmergedTree = true).performScrollTo().performTouchInput {
            click(androidx.compose.ui.geometry.Offset(16f, center.y))
        }
        waitFor("file-markdown")
        tag("resource-download").performClick()
        compose.onNode(hasText("下载") and !hasTestTag("resource-download")).performClick()
        compose.waitUntil(10_000) { model.notificationCenter.toasts.any { it.titleEn == "Saved to Downloads" } }
        shot("saved")
        val resolver = compose.activity.contentResolver
        val dir = "Download/${model.storage.downloads}/"
        val downloads = MediaStore.Downloads.EXTERNAL_CONTENT_URI
        resolver.query(downloads, arrayOf(MediaStore.MediaColumns.SIZE, MediaStore.MediaColumns._ID),
            "${MediaStore.MediaColumns.RELATIVE_PATH}=?", arrayOf(dir), null)!!.use {
            assertEquals(1, it.count)
            assertTrue(it.moveToFirst())
            assertEquals(entry.size_bytes, it.getLong(0))
            val uri = ContentUris.withAppendedId(downloads, it.getLong(1))
            val expected = "示例文件 draft.md\n" + "x".repeat(70_000)
            assertArrayEquals(expected.toByteArray(), resolver.openInputStream(uri)!!.use { input -> input.readBytes() })
        }
    }

    @Test fun fixtureCancel() {
        val initial = fixtureCard("transfer")
        shot("initial")
        tag("resource-cancel").performScrollTo().performClick()
        fun current() = model.book.sessions.single { it.id == "s-1" }.messages.single { it.id == initial.id }.resource!!
        compose.waitUntil(10_000) { current().status == "canceled" }
        assertTrue(current().rev > initial.rev)
        tag("resource-cancel").assertDoesNotExist()
        tag("resource-${initial.id}").assertIsDisplayed()
        shot("canceled")
    }
}
