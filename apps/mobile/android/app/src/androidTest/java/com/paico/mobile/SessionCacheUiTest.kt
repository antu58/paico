package com.paico.mobile

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import com.google.gson.JsonParser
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
        var deletes = 0
        fun main() = Conversation("main", "bot-1", userId = "preview", isMain = true, beforeCursor = "",
            messages = JsonParser.parseString("""[
              {"id":"design","role":"user","content":"帮我把活动海报做成网页。","status":"sent","attachments":[
                {"id":"poster","filename":"冬日市集海报.png","kind":"image","size_bytes":39000,"mime_type":"image/png","cleared":true},
                {"id":"notes","filename":"十二月冬季创意市集活动策划及展位安排.pdf","kind":"file","size_bytes":310,"mime_type":"application/pdf","cleared":${deletes > 0}}],
                "local_files":[{"node_id":"desk","device_name":"电脑","name":"排版.py","path":"","size_bytes":30,"cleared":true}]},
              {"id":"web","role":"assistant","content":"活动页已做好。","status":"sent",
                "resource_card":{"id":"web","kind":"artifact","schema":1,"title":"活动页","rev":2,"status":"cleared",
                  "versions":[{"version":1,"name":"冬日市集.html","mime_type":"text/html","size_bytes":90,
                  "canvas":{"schema":1,"kind":"html","mode":"standalone","complete":true,"assets":[]}}]}}]""")
                .asJsonArray.map { Message.from(it.asJsonObject) })
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.contains("/topics?")) {
                    val bot = path.split('/')[4]
                    return json("main_session" to main().copy(id = if (bot == "bot-1") "main" else "other-$bot", botId = bot).wire(),
                        "items" to if (bot == "bot-1" && path.contains("status=active")) listOf(topic.wire()) else emptyList<JsonObject>(),
                        "has_more" to false)
                }
                if (path.substringBefore('?') in listOf("/api/v1/sessions/main/cache", "/api/v1/sessions/plan/cache")) {
                    if (method == "DELETE") {
                        assertEquals("/api/v1/sessions/main/cache?version=v1", path)
                        deletes++
                        return json("pending" to false)
                    }
                    return json("size_bytes" to 1572864, "version" to "v1")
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
        await("session-cache-menu-plan")
        tag("session-cache-menu-main").assertDoesNotExist()
        tag("session-cache-menu-plan").performClick()
        compose.onNodeWithText("删除话题").performClick()
        await("session-cleanup-confirm")
        shot("delete")
        compose.onNodeWithText("取消").performClick()
        tag("member-row-bot-1").performClick()
        compose.openChatMemberDetails("详情")
        tag("member-more").performClick()
        compose.onNodeWithText("删除话题").assertDoesNotExist()
        compose.onNodeWithText("清理会话缓存").assertIsDisplayed()
        shot("menu")
        compose.onNodeWithText("清理会话缓存").performClick()
        await("session-cleanup-confirm")
        compose.onNodeWithText("1.5 MiB", substring = true).assertIsDisplayed()
        shot("confirm")
        tag("session-cleanup-confirm").performClick()
        compose.waitUntil(10_000) { !model.busy && deletes == 1 }
        compose.closeChatMemberDetails("收起")
        await("session-cleared-file")
        compose.waitUntil(10_000) { compose.onAllNodesWithTag("session-cleared-file").fetchSemanticsNodes().size == 4 }
        compose.onAllNodesWithTag("session-cleared-file").assertAll(hasClickAction().not())
        compose.onNodeWithText("帮我把活动海报做成网页。").assertIsDisplayed()
        // The Compose tree can precede the platform navigation transition.
        androidx.test.platform.app.InstrumentationRegistry.getInstrumentation().uiAutomation.waitForIdle(800, 5000)
        shot("cleared")
        assertEquals(1, deletes)
    }
}
