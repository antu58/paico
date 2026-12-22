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
import okhttp3.Request
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import org.junit.Assume.assumeTrue
import androidx.compose.ui.test.*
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
 * canvasArtifact / canvasSnapshot — verify the same hosted native view survives fullscreen and Back.
 * fullscreenRoundTrip (wide) — double tap, Back, retained zoom and no second read, zoom.png, zoom-closed.png.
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
        val bitmap = instrumentation.uiAutomation.takeScreenshot()
        instrumentation.targetContext.openFileOutput("$scene.png", 0).use {
            check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
        bitmap.recycle()
    }

    private fun open(kind: String, items: List<ResourceItem>, dark: Boolean = false, status: String = "",
                     binary: Map<String, ByteArray> = emptyMap()) {
        val fixture = PreviewEndpoint(dark)
        val card = MessageResource("res", 1, kind, if (dark) "Design" else "设计稿", items, "move", "cloud", "Cloud", status)
        val row = Message("assistant", if (dark) "Review" else "请查看", "res", resource = card).wire()
        val endpoint = object : Endpoint by fixture, ResourceClient {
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
                actions.add(action to card.rev)
                val state = if (action == "retry") "pending" else "running"
                return card.copy(rev = card.rev + 1, status = state, items = card.items.map {
                    if (it.status == "completed") it else it.copy(status = state, error_code = "", retryable = false, bytes_done = if (state == "running") 20 else 0)
                })
            }
        }
        start(endpoint, dark)
    }

    private fun start(endpoint: Endpoint, dark: Boolean) {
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
        assertTrue(reads.isEmpty())
    }

    @Test fun canvasArtifact() = hosted("isolated")
    @Test fun canvasSnapshot() = hosted("snapshot")

    private fun hosted(mode: String) {
        val marker = json("schema" to 1, "kind" to if (mode == "snapshot") mode else "html",
            "mode" to mode, "complete" to true, "assets" to emptyList<String>())
        open("artifact", listOf(ResourceItem("demo.html", 128, "text/html", version = 1, canvas = marker)))
        lateinit var widget: android.widget.Button
        lateinit var ledger: CanvasSession
        var presentations = 0
        var bound = false
        compose.runOnIdle {
            ledger = CanvasSession(model.draftAccountScope, "s-1") { 1L }
            model.installCanvas(object : CanvasHost {
                override val state = ledger
                override fun drain() {}
                override fun authorize(key: CanvasKey, mode: String, bytes: Long): CanvasSurface {
                    presentations++
                    widget = android.widget.Button(compose.activity).apply { text = "A · B"; isEnabled = mode == "isolated" }
                    return object : CanvasSurface {
                        override val view = widget
                        override val grant = CanvasGrant(key, widget, "fixture", "test", mode)
                        override val revision = 0L
                        override val initial = """{"focus":"A"}"""
                        override fun bind(restored: String, report: (Long, Boolean, String) -> Boolean) {
                            bound = true
                            widget.text = restored
                            widget.setOnClickListener { if (report(1, true, """{"focus":"B"}""")) widget.text = "B" }
                        }
                        override fun close() { widget.setOnClickListener(null) }
                    }
                }
            })
        }
        tag("canvas-expand").performScrollTo().performClick()
        tag("resource-fullscreen").assertIsDisplayed()
        compose.runOnIdle {
            assertTrue(widget.isShown)
            if (bound) widget.performClick()
        }
        androidx.test.espresso.Espresso.pressBack()
        tag("resource-fullscreen").assertDoesNotExist()
        compose.runOnIdle {
            assertTrue(widget.isShown)
            assertEquals(1, presentations)
            assertEquals(mode == "isolated", bound)
            val restored = ledger.restore(CanvasKey(model.draftAccountScope, "s-1", "res", 1))
            assertEquals(if (bound) """{"focus":"B"}""" else null, restored)
            assertTrue(reads.isEmpty())
        }
    }

    @Test fun offlineCollapsed() {
        open("files", listOf(item.copy(node_id = "demo-linux", device_name = "Linux", name = "项目报告".repeat(150) + ".pdf")))
        compose.onNodeWithText("离线 · Linux", substring = true).assertIsDisplayed()
        tag("preview-a").assertDoesNotExist()
        assertTrue(reads.isEmpty())
        shot("offline")
    }

    @Test fun previewFile() {
        open("files", listOf(item))
        tag("preview-a").assertDoesNotExist()
        shot("collapsed")
        tag("resource-files-res").performClick()
        tag("preview-a").performClick()
        compose.waitUntil(5_000) { compose.onAllNodesWithText(source).fetchSemanticsNodes().isNotEmpty() }
        compose.onNodeWithText(source).assertIsDisplayed()
        assertEquals(listOf("/api/v1/message-resources/res/files/a"), reads)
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
        open("files", bytes.map { (name, data) -> item.copy(name = "Sample.$name", id = name, size_bytes = data.size.toLong()) },
            binary = bytes)
        tag("resource-files-res").performClick()
        bytes.keys.forEach { name ->
            tag("preview-$name").performClick()
            compose.waitUntil(5000) { model.resourceJobs.isEmpty() }
            tag("resource-bitmap").assertIsDisplayed()
            shot(name)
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
        open("files", listOf(item.copy(name = "Study.png", size_bytes = bytes.size.toLong())),
            dark = true, binary = mapOf("a" to bytes))
        tag("resource-files-res").performClick()
        tag("preview-a").performClick()
        compose.waitUntil(5000) { model.resourceJobs.isEmpty() }
        tag("resource-expand").performClick()
        tag("resource-zoom").performTouchInput { doubleClick() }
        tag("resource-zoom").assert(hasStateDescription("200%"))
        shot("zoom")
        androidx.test.espresso.Espresso.pressBack()
        tag("resource-fullscreen").assertDoesNotExist()
        tag("resource-bitmap").performClick()
        tag("resource-zoom").assert(hasStateDescription("200%"))
        compose.onNodeWithContentDescription("Exit full screen").performClick()
        tag("resource-bitmap").assertIsDisplayed()
        assertEquals(1, reads.size)
        shot("zoom-closed")
    }

    @Test fun downloadBatch() {
        open("files", listOf(item, item.copy(id = "b", device_name = "Offline PC", name = "Notes.txt")), dark = true)
        tag("resource-files-res").performClick()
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
        }, status = "partial")
        for (detail in listOf("送达未确认，请先核对接收目录", "已送达，源文件保留", "设备忙，请稍后重试", "存储空间不足", "已完成")) {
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
        tag("preview-").performClick()
        compose.waitUntil(5000) { model.resourceJobs.isEmpty() }
        tag("resource-source").performScrollToIndex(14)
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

    @Test fun switchVersion() {
        open("artifact", (1L..2L).map { item.copy(version = it, id = "", device_name = "") })
        tag("preview-").performClick()
        compose.waitUntil(5_000) { compose.onAllNodesWithText(source).fetchSemanticsNodes().isNotEmpty() }
        tag("resource-versions").performClick()
        compose.onNodeWithText("v1").performClick()
        compose.waitUntil(5_000) { reads.size == 2 && model.resourceJobs.isEmpty() }
        assertEquals(listOf("2", "1"), reads.map { it.substringAfterLast("/") })
        tag("resource-expand").performClick()
        tag("resource-full-source").assertIsDisplayed()
        compose.onAllNodesWithText(source).assertCountEquals(2)
        shot("version-full")
        compose.onNodeWithContentDescription("退出全屏").performClick()
        compose.onNodeWithText(source).assertIsDisplayed()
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
        val cards = messages.mapNotNull { Message.from(it).resource }
        assertEquals(4, cards.size)
        val target = cards.single { it.kind == kind && (kind == "files" || it.operation == "move") }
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
        tag("chat-history").performScrollToKey(target.id)
        tag("resource-${target.id}").assertIsDisplayed()
        return target
    }

    @Test fun fixtureDownload() {
        val files = fixtureCard("files")
        val entry = files.items.first()
        tag("resource-files-${files.id}").performClick()
        tag("download-${entry.id}").performScrollTo().performClick()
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
