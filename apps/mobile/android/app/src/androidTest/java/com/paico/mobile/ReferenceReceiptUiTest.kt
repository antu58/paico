package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class ReferenceReceiptUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun deviceAndPeerReferences() = verify(false)
    @Test fun executionCardActions() = verify(true)

    private fun verify(actions: Boolean) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val raw = "### Evidence\n[file](file:///fixture)\n" + "| cell |\n".repeat(80)
        val device = HandoffCard("device", "receipt", "T-137", "task", "MacBook Pro", "Ella", "device", "pai",
            "run", raw, raw, "", 2, "done", null, "running", null, null, false)
        val peer = device.copy(id = "peer", from_kind = "pai", from_name = "开发派派", outcome = "failed", reply_to_message_id = "send",
            reason = "没有访问权限", description = "", created_seq = 3)
        val summary = listOf("核对本周更新与发布记录，确认安装包版本一致。", "已复核桌面端和手机端的下载入口。",
            "两端均能在断网后继续查看历史记录。", "已补充升级步骤和兼容性说明。", "文案校对完成，可以安排发布。").joinToString("\n")
        val request = HandoffCard("receive", "request", "T-137", "task", "艾拉", "开发派派", "pai", "pai", null,
            "### 交接要点\n- **说明** [文档](file:///fixture)\n\n| 平台 | 状态 |\n|---|---|\n| 桌面 | 通过 |\n\n" + summary,
            null, "", 1, null, null, "running", null, null, true, title = "复核发布说明", from_bot_id = "secretary", to_bot_id = "bot-2", request_preview = "### 交接要点")
        val run = request.copy(id = "run", to_kind = "device", model = "gpt-6.3-astra", thinking = "max", to_bot_id = null, to_name = "MacBook Pro",
            title = "整理本周发布资料，复核各端安装包版本和更新说明并汇总测试结果", description = "正在核对更新记录，检查各端发布说明。")
        fun messages(vararg cards: HandoffCard) = cards.map {
            json("id" to it.id, "role" to "assistant", "content" to "", "task_card" to it, "created_at" to "2026-12-17T03:30:00Z")
        }
        val outgoing = messages(run, request.copy(id = "send"), device, peer.copy(from_bot_id = "bot-2"),
            device.copy(id = "reply-failed", status = "failed", outcome = "failed", phase = "succeeded", created_seq = 4))
        val incoming = messages(request)
        val activity = TaskActivity(request.id, "collaboration", "running", summary, task_id = "task",
            bot_id = "bot-2", session_id = "s-2", message_id = request.id, target_bot_name = "艾拉", updated_at = "2026-12-17T03:30:00Z")
        val task = Task("task", bot_id = "bot-2", session_id = "s-2", title = "复核发布说明",
            status = "doing", activities = listOf(activity), code = "T-137", created_at = "2026-12-17T03:20:00Z")
        val cancel = CompletableDeferred<Unit>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when {
                path == "/api/v1/workers/run/cancel" && method == "POST" -> {
                    cancel.await()
                    json()
                }
                path.substringBefore('?') == "/api/v1/workspace" -> preview.request(path, method, body).asJsonObject.apply {
                    getAsJsonArray("bots").first { it.asJsonObject.str("id") == "bot-2" }.asJsonObject.addProperty("name", "开发派派")
                    add("tasks", gson.toJsonTree(listOf(task)))
                    add("sessions", gson.toJsonTree(listOf(
                        json("id" to "s-1", "bot_id" to "secretary", "title" to "发布准备", "status" to "idle", "messages" to outgoing),
                        json("id" to "s-2", "bot_id" to "bot-2", "title" to task.title, "status" to "idle", "messages" to incoming))))
                }
                path.substringBefore('?') == "/api/v1/sessions/s-1/messages" -> json("items" to outgoing)
                path.substringBefore('?') == "/api/v1/sessions/s-2/messages" -> json("items" to incoming)
                path == "/api/v1/tasks?task_id=task&before_card=0&card_id=peer" ->
                    json("cards" to listOf(peer.copy(description = "发布目录暂时无法读取，已完成其余条目的校对。")))
                else -> preview.request(path, method, body)
            }
        }
        compose.waitUntil(10000) { !model.loading && !model.busy }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10000) { model.preview && !model.busy }
        fun open(bot: String, session: String) {
            compose.runOnIdle { model.openChat(bot, session) }
            compose.waitUntil(10000) { model.viewedConversation == session && !model.busy }
        }
        fun toggle(id: String) = compose.onNodeWithTag("activity-toggle-$id")
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.zh to Appearance.dark, Language.en to Appearance.dark)) {
            val zh = language == Language.zh
            val scene = "cards-${language.name}-${appearance.name}"
            compose.runOnIdle { model.taskDetail = null; model.changeLanguage(language); model.changeAppearance(appearance) }
            open("secretary", "s-1")
            toggle("run").assertTextContains(if (zh) "调用 MacBook Pro" else "Using MacBook Pro", substring = true)
            if (actions) {
                toggle("run").performClick()
                compose.onNodeWithText(if (zh) "gpt-6.3-astra · 最大" else "gpt-6.3-astra · Max").performScrollTo().assertIsDisplayed()
                val details = compose.onNodeWithTag("activity-task-run").performScrollTo()
                captureUxScreenshot("$scene-execution")
                val stop = compose.onNodeWithTag("activity-stop-run").assertTouchTarget()
                val a = details.assertTouchTarget().fetchSemanticsNode().touchBoundsInRoot
                val b = stop.fetchSemanticsNode().touchBoundsInRoot
                assertEquals(a.center.y, b.center.y, 1f)
                assertEquals(a.height, b.height, 1f)
                assertTrue(b.left - a.right >= 8 * compose.density.density)
                if (!zh) {
                    try {
                        stop.performClick()
                        compose.waitUntil(5000) { model.cancelingWorkers == setOf("run") }
                        stop.assertIsNotEnabled()
                        details.assertIsEnabled()
                    } finally { cancel.complete(Unit) }
                    compose.waitUntil(5000) { model.cancelingWorkers.isEmpty() }
                    return
                }
                details.performClick()
                compose.runOnIdle {
                    assertEquals(task.id, model.taskDetail?.id)
                    assertTrue(model.cancelingWorkers.isEmpty())
                    model.taskDetail = null
                }
                if (details.isDisplayed()) toggle("run").performClick()
                continue
            }
            toggle("send").assertTextContains(if (zh) "艾拉 → 开发派派" else "Ella → 开发派派", substring = true)
            toggle("device").assertTextContains(if (zh) "收到 MacBook Pro 回执" else "Update from MacBook Pro", substring = true)
            compose.onNodeWithText("### Evidence", substring = true).assertDoesNotExist()
            captureUxScreenshot("$scene-send")
            toggle("reply-failed").performClick()
            compose.onNodeWithText(if (zh) "重新整理" else "try again", substring = true).performScrollTo().assertIsDisplayed()
            captureUxScreenshot("$scene-reply-failed")
            toggle("reply-failed").performClick()
            toggle("peer").performClick()
            compose.waitUntil(5000) { compose.onAllNodesWithText("发布目录暂时无法读取，已完成其余条目的校对。").fetchSemanticsNodes().isNotEmpty() }
            compose.onNodeWithText("发布目录暂时无法读取，已完成其余条目的校对。").performScrollTo().assertIsDisplayed()
            captureUxScreenshot("$scene-receipt")
            toggle("peer").performClick()
            open("bot-2", "s-2")
            toggle("receive").assertTextContains(if (zh) "艾拉 → 开发派派 · T-137" else "Ella → 开发派派 · T-137", substring = true)
                .assertTextContains("复核发布说明").assertTextContains("交接要点")
            val details = compose.onNodeWithTag("activity-task-receive")
            details.assertDoesNotExist()
            captureUxScreenshot("$scene-receive")
            toggle("receive").performClick()
            details.assertIsDisplayed()
            compose.onNodeWithText("file://", substring = true).assertDoesNotExist()
            captureUxScreenshot("$scene-expanded")
            details.performClick()
            val more = compose.onNodeWithTag("timeline-toggle-receive")
            more.assertTextEquals(if (zh) "展开" else "Expand").assertIsDisplayed()
            captureUxScreenshot("$scene-timeline")
            more.performClick()
            more.assertTextEquals(if (zh) "收起" else "Collapse")
            captureUxScreenshot("$scene-full")
            more.performClick()
            more.assertTextEquals(if (zh) "展开" else "Expand")
            compose.onNodeWithTag("task-activity-collaboration-receive").performClick()
            compose.waitUntil(5000) { model.taskDetail == null }
            toggle("receive").assertIsDisplayed()
            if (details.isDisplayed()) toggle("receive").performClick()
        }
    }
}
