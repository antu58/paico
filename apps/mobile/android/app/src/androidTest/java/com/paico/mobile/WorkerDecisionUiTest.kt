package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class WorkerDecisionUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun canceledHistoryBeforeNextMessage() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        var sent = false
        fun messages() = buildList {
            add(Message("user", "Start", "start", createdAt = "2025-01-01T00:00:00Z").wire())
            add(json("id" to "original", "role" to "assistant", "content" to "", "created_at" to "2025-01-02T00:00:00Z",
                "task_card" to json("id" to "left", "kind" to "request", "from_kind" to "pai", "to_kind" to "device",
                    "description" to "Run", "status" to "canceled", "created_seq" to 1, "created_at" to "2025-01-02T00:00:00Z")))
            if (sent) add(Message("user", "Next", "next", createdAt = "2025-01-03T00:00:00Z").wire())
        }
        val workers = listOf("left", "right").map {
            Worker(it, "bot-1", it, "canceled", "demo-mac", "codex", session_id = "s-1")
        }
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                val session = json("id" to "s-1", "is_main" to true, "bot_id" to "bot-1", "status" to "idle", "messages" to messages())
                return when (path.substringBefore('?')) {
                    "/api/v1/workspace" -> preview.request(path, method, body).asJsonObject.apply {
                        addProperty("cursor", "before")
                        add("sessions", gson.toJsonTree(listOf(session)))
                        add("workers", gson.toJsonTree(workers))
                    }
                    "/api/v1/workspace/delta" -> json("cursor" to "after", "sessions" to listOf(session), "workers" to workers, "session_ids" to listOf("s-1"))
                    "/api/v1/sessions/s-1/messages" -> json("items" to messages())
                    else -> preview.request(path, method, body)
                }
            }
        }
        compose.waitUntil(10000) { !model.loading && !model.busy }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        compose.waitUntil(10000) { model.viewedConversation == "s-1" && !model.busy }
        compose.onNodeWithTag("activity-toggle-left").assertIsDisplayed()
        compose.runOnIdle { sent = true; model.refresh() }
        compose.waitUntil(10000) { compose.onAllNodesWithText("Next").fetchSemanticsNodes().isNotEmpty() }
        val next = compose.onNodeWithText("Next").fetchSemanticsNode().boundsInRoot
        val card = compose.onNodeWithTag("activity-toggle-left").assertIsDisplayed()
        assertTrue(card.fetchSemanticsNode().boundsInRoot.bottom <= next.top)
        compose.onNodeWithTag("activity-toggle-right").assertDoesNotExist()
        captureUxScreenshot("canceled-history")
    }

    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)

    private fun verify(language: Language, appearance: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val wide = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val english = language == Language.en
        fun t(zh: String, en: String) = if (english) en else zh
        fun shot(name: String) { compose.waitForIdle(); captureUxScreenshot("worker-${appearance.name}-$name") }
        fun ready(predicate: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && predicate() }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        compose.enterPreviewIfSignedOut(model)
        ready { model.preview }
        compose.runOnIdle { model.page = Page.Nodes }
        compose.waitForIdle()
        assertEquals(wide, compose.onAllNodesWithTag("tablet-user-menu-trigger").fetchSemanticsNodes().isNotEmpty())
        compose.onNodeWithTag("node-row-demo-mac", useUnmergedTree = true).performScrollTo().performClick()
        compose.onNodeWithText("macOS 15.4").assertIsDisplayed()
        compose.onNodeWithText(t("工作目录", "Working directories")).assertDoesNotExist()
        compose.onNodeWithText(t("授权工作目录", "Authorized working directories")).assertDoesNotExist()
        compose.onNodeWithText("/Users/demo/Projects/skiff").assertDoesNotExist()
        shot("node-top")
        fun currentNode() = model.workspace.nodes.single { it.node_id == "demo-mac" }
        val manage = compose.onNodeWithContentDescription(t("管理智能体", "Manage agents"))
        val codexSwitch = compose.onNodeWithTag("agent-switch-codex")
        val codexCard = compose.onNodeWithTag("agent-card-codex")
        fun done() = compose.onNodeWithText(t("完成", "Done")).performClick()
        manage.performScrollTo().performClick()
        codexSwitch.assertIsOn().performClick()
        ready { currentNode().agents.any { it.engine == "codex" && !it.enabled } }
        codexSwitch.assertIsOff().assertIsEnabled()
        shot("manage-disabled")
        done()
        codexCard.assertDoesNotExist()
        compose.onNodeWithTag("agent-card-agy").performScrollTo().assertIsDisplayed()
        shot("node-agent-disabled")
        manage.performScrollTo().performClick()
        codexSwitch.assertIsOff().performClick()
        ready { currentNode().agents.any { it.engine == "codex" && it.enabled } }
        done()
        codexCard.performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("node-more-menu").performClick()
        compose.onNodeWithTag("delete-device").assertIsDisplayed()
        compose.onNodeWithText(t("设备能力", "Capabilities")).assertDoesNotExist()
        shot("node-bottom")
        androidx.test.espresso.Espresso.pressBack()
        if (!wide) compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
        for (kind in listOf("permission", "decision")) {
            val id = "s-worker-$kind"
            compose.runOnIdle { model.openChat("bot-3", id) }
            ready { model.viewedConversation == id && model.selection.conversation == id }
            val card = compose.onNodeWithTag("worker-decision-q-$kind-preview")
            card.assertIsDisplayed()
            compose.onNodeWithText(if (kind == "permission") t("权限受阻", "Permission blocked") else t("？ 需要决策", "?  Decision required")).assertIsDisplayed()
            compose.onNode(hasText("Mac Studio") and hasAnyAncestor(hasTestTag("worker-decision-q-$kind-preview")))
                .assertIsDisplayed()
            if (kind == "permission") {
                compose.onNodeWithText("/Users/demo/Projects/skiff").assertIsDisplayed()
                compose.onNodeWithText(t("在 Mac Studio 上检查目录权限，然后选择重试。", "Check folder access on Mac Studio, then retry.")).assertIsDisplayed()
                compose.onNodeWithTag("worker-decision-input").assertDoesNotExist()
            } else {
                compose.onNodeWithTag("worker-decision-input").assertIsDisplayed()
                compose.onNodeWithTag("worker-decision-option-full").assertIsDisplayed()
                val decision = model.book.sessions.single { it.id == id }.messages.single().question_card!!.worker_decision!!
                assertTrue(decision.options.none { it.isCancellation })
            }
            compose.onAllNodesWithText("Mac Studio").assertCountEquals(1)
            val cancel = compose.onNodeWithTag("worker-decision-option-cancel")
            cancel.assertIsDisplayed().assertIsEnabled()
            compose.onNodeWithText(t("取消任务", "Cancel task")).assertIsDisplayed()
            // Exercise the original cancel option in the permission card and
            // the synthesized action in a decision card, while preserving
            // coverage for normal decision submission with a typed note.
            val cancelTask = kind == "permission" || english
            val option = if (cancelTask) cancel else compose.onNodeWithTag("worker-decision-option-summary")
            option.assertIsDisplayed().assertIsEnabled()
            shot(kind)
            if (!cancelTask) {
                compose.onNodeWithTag("worker-decision-input").performTextInput("Include links")
                compose.activity.runOnUiThread {
                    val manager = compose.activity.getSystemService(android.content.Context.INPUT_METHOD_SERVICE) as android.view.inputmethod.InputMethodManager
                    manager.hideSoftInputFromWindow(compose.activity.window.decorView.windowToken, 0)
                }
            }
            option.performClick()
            if (!cancelTask) compose.onNodeWithTag("worker-decision-submit").performScrollTo().performClick()
            val status = if (cancelTask) "canceled" else "confirmed"
            ready { model.book.sessions.single { it.id == id }.messages.single().card_status == status }
            option.assertDoesNotExist()
            compose.onNodeWithText(if (cancelTask) t("已取消", "Canceled") else t("✓  已完成决策", "✓  Decision submitted")).assertIsDisplayed()
            shot("$kind-settled")
        }
    }
}
