package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import android.graphics.Bitmap
import java.io.ByteArrayOutputStream
import java.util.concurrent.atomic.AtomicInteger
import androidx.test.espresso.Espresso.pressBack
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

class SessionCacheUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun light() = history(false)
    @Test fun dark() = history(true)

    private fun history(dark: Boolean) {
        val model = compose.runOnUiThread { ViewModelProvider(compose.activity)[AppModel::class.java] }
        val preview = PreviewEndpoint(false)
        val topic = Conversation("plan", "bot-1", "冬季活动", userId = "preview", isMain = false, topicStatus = "active", beforeCursor = "")
        val archived = topic.copy(id = "old-plan", title = "夏季活动总结和后续安排".repeat(4), topicStatus = "archived")
        val png = ByteArrayOutputStream().also { out ->
            val image = Bitmap.createBitmap(480, 208, Bitmap.Config.ARGB_8888)
            image.eraseColor(0xff4658ae.toInt())
            android.graphics.Canvas(image).drawText("WINTER", 40f, 128f, android.graphics.Paint().apply {
                color = android.graphics.Color.WHITE
                textSize = 64f
            })
            check(image.compress(Bitmap.CompressFormat.PNG, 100, out))
            image.recycle()
        }.toByteArray()
        val reads = AtomicInteger()
        var offline = false
        var newer = false
        var deletes = 0
        fun image(id: String, position: Long) = Message("assistant", "![冬日市集](/api/v1/attachments/$id/content)", "m-$id",
            attachments = listOf(Attachment(id, "冬日市集.png", "image/png", png.size.toLong(), "image", "/api/v1/attachments/$id/content")),
            position = position)
        val row = Conversation("main", "bot-1", userId = "preview", isMain = true, beforeCursor = "",
            messages = listOf(Message("user", "帮我把活动海报做成网页。", "design"), image("poster", 2)), revision = 2)
        fun main() = when {
            deletes > 0 -> row.copy(messages = emptyList(), revision = 4, historyClearedThrough = 4)
            newer -> row.copy(messages = row.messages + image("new", 3), revision = 3)
            else -> row
        }
        val endpoint = object : Endpoint by preview {
            override suspend fun attachmentContent(path: String): ByteArray {
                reads.incrementAndGet()
                if (offline) throw ApiFailure(503, json("code" to "NODE_OFFLINE"))
                return png
            }
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.contains("/topics?")) {
                    val bot = path.split('/')[4]
                    val item = if (path.contains("status=active")) topic else archived
                    return json("main_session" to main().copy(id = if (bot == "bot-1") "main" else "other-$bot", botId = bot).wire(),
                        "items" to if (bot == "bot-1") listOf(item.wire()) else emptyList<JsonObject>(),
                        "has_more" to false)
                }
                if (path.substringBefore('?') == "/api/v1/sessions/main/history") {
                    if (method == "DELETE") {
                        assertEquals("/api/v1/sessions/main/history?version=v1", path)
                        deletes++
                        return json("pending" to true, "history_cleared_through" to 4)
                    }
                    return json("version" to "v1")
                }
                if (path.startsWith("/api/v1/sessions/main/messages?")) return json("items" to main().wire().rows("messages"))
                return preview.request(path, method, body).also {
                    if (path.substringBefore('?') == "/api/v1/workspace")
                        it.asJsonObject.add("sessions", gson.toJsonTree(listOf(main().wire(), topic.wire())))
                }
            }
        }
        compose.setContent {
            LinearTheme(dark) {
                if (!model.preview) AuthStateContent(model) else AppShell(model)
            }
        }
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun await(name: String) = compose.waitUntil(15_000) {
            compose.onAllNodesWithTag(name).fetchSemanticsNodes().isNotEmpty()
        }
        fun shot(scene: String) {
            compose.waitForIdle()
            captureUxScreenshot((if (dark) "dark-" else "light-") + scene)
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(Language.zh); model.enterPreview(endpoint) }
        await("member-row-bot-1")
        tag("member-row-bot-1").performClick()
        await("chat-markdown-image")
        compose.waitUntil(10_000) { model.media.bytes == png.size.toLong() }
        val local = compose.runOnIdle { model.page = Page.Nodes; requireNotNull(model.nodeOperations).localNode }
        await("node-row-$local")
        tag("node-row-$local").performScrollTo().performClick()
        await("storage-entry")
        tag("storage-entry").performScrollTo()
        shot("entry")
        tag("storage-entry").performClick()
        await("storage-clear")
        shot("home")
        val before = reads.get()
        tag("storage-clear").performClick()
        compose.waitUntil(10_000) { model.media.bytes == 0L }
        tag("storage-clear").assertIsNotEnabled()
        tag("storage-member-bot-1").performScrollTo().performClick()
        await("storage-topic-main")
        await("storage-topic-old-plan")
        tag("storage-topic-main").assertHeightIsEqualTo(48.dp).assertTextContains("主会话")
        tag("storage-topic-old-plan").assertHeightIsEqualTo(48.dp).assertTextContains(archived.title).assertTextContains("已归档")
        shot("topics")
        tag("storage-topic-main").performClick()
        await("storage-files")
        tag("storage-files").assertIsNotEnabled()
        shot("detail")
        repeat(3) { pressBack(); compose.waitForIdle() }
        compose.runOnIdle { model.page = Page.Bots; model.openChat("bot-1", "main") }
        await("picture-reload")
        assertEquals(before, reads.get())
        shot("manual")
        offline = true
        compose.onAllNodesWithTag("picture-reload").onFirst().performClick()
        compose.waitUntil(10_000) { compose.onAllNodesWithText("重试").fetchSemanticsNodes().isNotEmpty() }
        shot("offline")
        compose.runOnIdle { offline = false; newer = true; model.refresh() }
        compose.waitUntil(15_000) { !model.busy && model.book.sessions.first { it.id == "main" }.revision == 3L }
        await("chat-markdown-image")
        await("picture-reload")
        shot("mixed")
        compose.onAllNodesWithTag("picture-reload").onFirst().performClick()
        compose.waitUntil(10_000) { model.media.bytes == 2L * png.size }
        compose.onAllNodesWithTag("chat-markdown-image").onLast().performTouchInput { click() }
        await("resource-zoom")
        await("resource-download")
        tag("resource-download").performClick()
        await("download-file")
        shot("download")
        InstrumentationRegistry.getInstrumentation().sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK)
        compose.waitUntil(5000) { compose.onAllNodesWithTag("download-file").fetchSemanticsNodes().isEmpty() }
        pressBack()
        compose.openChatMemberDetails("详情")
        tag("member-more").performClick()
        await("storage-manage")
        shot("menu")
        tag("storage-manage").performClick()
        await("storage-topic-main")
        tag("storage-topic-main").performClick()
        await("storage-history")
        tag("storage-history").performClick()
        await("session-cleanup-confirm")
        shot("confirm")
        compose.onNodeWithText("取消").performClick()
        assertEquals(0, deletes)
        tag("storage-history").performClick()
        await("session-cleanup-confirm")
        tag("session-cleanup-confirm").performClick()
        compose.waitUntil(10_000) { !model.busy && deletes == 1 && model.media.bytes == 0L }
        compose.onNodeWithText("暂无聊天记录").assertIsDisplayed()
        shot("cleared")
        repeat(2) { pressBack(); compose.waitForIdle() }
        compose.closeChatMemberDetails("收起")
        compose.openChatHistory()
        await("session-actions-plan")
        tag("session-actions-main").assertDoesNotExist()
        tag("session-actions-plan").performClick()
        compose.onNodeWithText("删除话题").performClick()
        await("session-cleanup-confirm")
        shot("delete")
        compose.onNodeWithText("取消").performClick()
        assertEquals(1, deletes)
    }
}
