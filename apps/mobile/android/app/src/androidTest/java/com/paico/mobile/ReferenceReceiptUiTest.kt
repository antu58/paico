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
            "run", raw, raw, "", 2, "done", null, "running", null, null, false, receipt_source = "reply")
        val peer = device.copy(id = "peer", from_kind = "pai", from_name = "开发派派", outcome = "failed", reply_to_message_id = "send",
            reason = "没有访问权限", description = "", created_seq = 3)
        val summary = listOf("核对本周更新与发布记录，确认安装包版本一致。", "已复核桌面端和手机端的下载入口。",
            "两端均能在断网后继续查看历史记录。", "已补充升级步骤和兼容性说明。", "文案校对完成，可以安排发布。").joinToString("\n")
        val request = HandoffCard("receive", "request", "T-137", "task", "艾拉", "开发派派", "pai", "pai", null,
            "### 交接要点\n- **说明** [文档](file:///fixture)\n\n| 平台 | 状态 |\n|---|---|\n| 桌面 | 通过 |\n\n" + summary,
            null, "", 1, null, null, "running", null, null, true, title = "复核发布说明", from_bot_id = "secretary", to_bot_id = "bot-2", activity_id = "receive")
        val run = request.copy(id = "run", activity_id = "run", to_kind = "device", model = "gpt-6.3-astra", thinking = "max", to_bot_id = null, to_name = "MacBook Pro",
            title = "整理本周发布资料，复核各端安装包版本和更新说明并汇总测试结果", description = "正在核对更新记录，检查各端发布说明。")
        fun messages(vararg cards: HandoffCard) = cards.map {
            json("id" to it.id, "role" to "assistant", "content" to "", "task_card" to it, "created_at" to "2026-12-17T03:30:00Z")
        }
        val outgoing = messages(run, request.copy(id = "send", activity_id = "send"), device, peer.copy(from_bot_id = "bot-2"),
            device.copy(id = "reply-failed", activity_id = "receipt", task_id = "past", task_code = "T-138", status = "failed", receipt_source = "dispatch", created_seq = 4))
        val incoming = messages(request.copy(attachments = listOf(HandoffFile("file", "alias", "draft.png", 128, null, managed_copy = true))))
        val activity = TaskActivity(request.id, "collaboration", "running", summary, task_id = "task",
            bot_id = "bot-2", session_id = "s-2", message_id = request.id, target_bot_name = "艾拉", action_title = "复核发布说明", updated_at = "2026-12-17T03:30:00Z")
        val task = Task("task", bot_id = "bot-2", session_id = "s-2", title = "复核发布说明",
            status = "doing", activities = listOf(activity,
                activity.copy(id = "run", activity_type = "device_run", summary = run.description),
                activity.copy(id = "reply", activity_type = "receipt", status = "failed", channel_status = "returned", receipt_source = "reply", source_bot_name = "艾拉", summary = "FAIL / NO-GO"),
                activity.copy(id = "lost", activity_type = "receipt", status = "failed", channel_status = "disconnected", receipt_source = "dispatch", node_name = "Mac", node_id = "lost")), code = "T-137", created_at = "2026-12-17T03:20:00Z")
        val cancel = CompletableDeferred<Unit>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement = when {
                path == "/api/v1/sessions/s-1/workers/cancel" && method == "POST" -> {
                    assertEquals(json("activities" to listOf("attempt")), body)
                    cancel.await()
                    json("canceled_workers" to 1)
                }
                path.substringBefore('?') == "/api/v1/workspace" -> preview.request(path, method, body).asJsonObject.apply {
                    getAsJsonArray("bots").first { it.asJsonObject.str("id") == "bot-2" }.asJsonObject.addProperty("name", "开发派派")
                    add("tasks", gson.toJsonTree(listOf(task)))
                    add("workers", gson.toJsonTree(listOf(Worker("run", "secretary", "Review", "running", "demo-mac", "codex", session_id = "s-1", stop_id = "attempt"))))
                    add("sessions", gson.toJsonTree(listOf(
                        json("id" to "s-1", "bot_id" to "secretary", "title" to "发布准备", "status" to "idle", "messages" to outgoing),
                        json("id" to "s-2", "bot_id" to "bot-2", "title" to task.title, "status" to "idle", "messages" to incoming))))
                }
                path.substringBefore('?') == "/api/v1/sessions/s-1/messages" -> json("items" to outgoing)
                path.substringBefore('?') == "/api/v1/sessions/s-2/messages" -> json("items" to incoming)
                path == "/api/v1/tasks?status=all&task_id=past" ->
                    json("tasks" to listOf(task.copy(id = "past", code = "T-138", title = "校对下载地址", status = "done", activities = listOf(
                        TaskActivity("receipt", "receipt", "failed", "已归档")))))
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
            toggle("run").assertTextContains(if (zh) "发给 MacBook Pro" else "To MacBook Pro", substring = true)
            if (actions) {
                toggle("run").performClick()
                compose.onNodeWithText(if (zh) "gpt-6.3-astra · 最大" else "gpt-6.3-astra · Max", substring = true)
                    .assertTextContains("→ MacBook Pro", substring = true).performScrollTo().assertIsDisplayed()
                val details = compose.onNodeWithTag("activity-task-run").performScrollTo()
                details.assertTextContains(if (zh) "查看动态详情" else "View activity details")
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
                        compose.waitUntil(5000) { model.cancelingWorkers == setOf("attempt") }
                        stop.assertIsNotEnabled()
                        details.assertIsEnabled()
                    } finally { cancel.complete(Unit) }
                    compose.waitUntil(5000) { model.cancelingWorkers.isEmpty() }
                    return
                }
                details.performClick()
                compose.onNodeWithTag("task-expanded-run", useUnmergedTree = true).assertIsDisplayed()
                compose.onNodeWithTag("task-expanded-receive").assertDoesNotExist()
                compose.runOnIdle {
                    assertEquals(task.id, model.taskDetail?.id)
                    assertTrue(model.cancelingWorkers.isEmpty())
                    model.taskDetail = null
                }
                if (details.isDisplayed()) toggle("run").performClick()
                continue
            }
            toggle("send").assertTextContains(if (zh) "发给 开发派派" else "To 开发派派", substring = true)
            toggle("device").assertTextContains(if (zh) "来自 MacBook Pro" else "From MacBook Pro", substring = true)
            compose.onNodeWithText("### Evidence", substring = true).assertDoesNotExist()
            captureUxScreenshot("$scene-send")
            toggle("reply-failed").assertTextContains(if (zh) "来自 调度系统" else "From Dispatch", substring = true)
            toggle("reply-failed").performClick()
            compose.onNodeWithText(if (zh) "重新整理" else "try again", substring = true).assertDoesNotExist()
            captureUxScreenshot("$scene-reply-failed")
            val archived = compose.onNodeWithTag("activity-task-reply-failed")
            compose.waitUntil(5000) { archived.isDisplayed() || compose.onAllNodesWithTag("activity-task-reply-failed").fetchSemanticsNodes().isNotEmpty() }
            val position = archived.performScrollTo().fetchSemanticsNode().positionInRoot
            archived.performClick()
            compose.waitUntil(5000) { model.taskDetail?.id == "past" }
            compose.onNodeWithTag("task-expanded-receipt").assertIsDisplayed()
            compose.onNodeWithText("校对下载地址").assertIsDisplayed()
            compose.runOnIdle {
                assertFalse(model.workspace.tasks.any { it.id == "past" })
                model.taskDetail = null
            }
            assertEquals(position, archived.fetchSemanticsNode().positionInRoot)
            compose.onNodeWithTag("activity-locate-reply-failed").assertDoesNotExist()
            toggle("reply-failed").performScrollTo().performClick()
            toggle("peer").performClick()
            compose.waitUntil(5000) { compose.onAllNodesWithText("发布目录暂时无法读取，已完成其余条目的校对。").fetchSemanticsNodes().isNotEmpty() }
            compose.onNodeWithText("发布目录暂时无法读取，已完成其余条目的校对。").performScrollTo().assertIsDisplayed()
            compose.onNodeWithTag("activity-task-peer").assertDoesNotExist()
            captureUxScreenshot("$scene-receipt")
            compose.onNodeWithTag("activity-locate-peer").performScrollTo()
                .assertTextContains(if (zh) "定位原消息" else "Locate original message").performClick()
            compose.waitUntil(5000) { toggle("send").isDisplayed() }
            toggle("peer").performScrollTo().performClick()
            open("bot-2", "s-2")
            toggle("receive").assertTextContains(if (zh) "来自 艾拉 · 复核发布说明" else "From Ella · 复核发布说明", substring = true)
            compose.onNodeWithText("交接要点", substring = true).assertDoesNotExist()
            val details = compose.onNodeWithTag("activity-task-receive")
            details.assertDoesNotExist()
            captureUxScreenshot("$scene-receive")
            toggle("receive").performClick()
            details.assertIsDisplayed()
            compose.onNodeWithText("file://", substring = true).assertDoesNotExist()
            compose.onNodeWithText("draft.png").assertHasNoClickAction()
            captureUxScreenshot("$scene-expanded")
            details.performClick()
            compose.onNodeWithTag("task-expanded-receive", useUnmergedTree = true).assertIsDisplayed()
            compose.onNodeWithTag("task-activity-receipt-reply").assertTextContains(if (zh) "收到 艾拉 的回执" else "Reply from 艾拉", substring = true)
            compose.onNodeWithTag("task-activity-receipt-lost").assertTextContains(if (zh) "连接中断" else "Connection lost", substring = true)
            compose.onNodeWithText("FAIL / NO-GO", substring = true).assertDoesNotExist()
            captureUxScreenshot("$scene-timeline")
            compose.onNodeWithTag("task-activity-collaboration-receive").performClick()
            compose.waitUntil(5000) { model.taskDetail == null }
            toggle("receive").assertIsDisplayed()
            if (details.isDisplayed()) toggle("receive").performClick()
        }
    }
}
