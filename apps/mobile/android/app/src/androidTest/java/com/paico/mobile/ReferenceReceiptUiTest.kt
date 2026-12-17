package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Rule
import org.junit.Test

class ReferenceReceiptUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun deviceAndPeerReferences() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val raw = "### Evidence\n[file](file:///fixture)\n" + "| cell |\n".repeat(80)
        val device = HandoffCard("device", "receipt", "T-136", "task", "MacBook Pro", "Ella", "device", "pai",
            "source", raw, raw, "", 2, "done", null, "running", null, null, false)
        val peer = device.copy(id = "peer", from_kind = "pai", from_name = "Orange", outcome = "failed",
            reason = "Permission denied", description = "", created_seq = 3)
        val messages = listOf(device, peer).map { json("id" to it.id, "role" to "assistant", "content" to "", "task_card" to it) }
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when {
                path == "/api/v1/workspace" -> preview.request(path, method, body).asJsonObject.apply {
                    add("sessions", gson.toJsonTree(listOf(json("id" to "s-1", "bot_id" to "bot-1",
                        "title" to "Review", "status" to "idle", "messages" to messages))))
                }
                path == "/api/v1/sessions/s-1/messages" -> json("items" to messages)
                path == "/api/v1/tasks?task_id=task&before_card=0&card_id=peer" ->
                    json("cards" to listOf(peer.copy(description = "Original evidence")))
                else -> preview.request(path, method, body)
            }
        }
        compose.waitUntil(10000) { !model.loading && !model.busy }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10000) { model.viewedConversation == "s-1" && !model.busy }
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            compose.onNodeWithText("### Evidence", substring = true).assertDoesNotExist()
            compose.onNodeWithText("Permission denied").assertIsDisplayed()
            val entry = if (language == Language.zh) "查看报告" else "View report"
            compose.onAllNodesWithText(entry, substring = true).assertCountEquals(2)
            captureUxScreenshot("receipt-${language.name}")
            compose.onAllNodesWithText(entry, substring = true)[1].performClick()
            compose.waitUntil(5000) { compose.onAllNodesWithText("Original evidence").fetchSemanticsNodes().isNotEmpty() }
            compose.onNodeWithText("Original evidence").assertIsDisplayed()
            captureUxScreenshot("report-${language.name}")
            compose.onNodeWithText(if (language == Language.zh) "关闭" else "Close").performClick()
            compose.waitForIdle()
        }
    }
}
