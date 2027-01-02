package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class WorkerTasksUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkChinese() = verify(Language.zh, Appearance.dark)
    @Test fun lightEnglish() = verify(Language.en, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)

    @Test fun missingSourceSessionLoadsById() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(true)
        val requests = mutableListOf<String>()
        val id = "s-review"
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.substringBefore('?') == "/api/v1/workspace" || path.startsWith("/api/v1/workspace/delta?")) {
                    val snapshot = preview.request("/api/v1/workspace", "GET", null).asJsonObject
                    val sessions = snapshot.rows("sessions")
                    if (path.substringBefore('?') == "/api/v1/workspace") return snapshot.apply {
                        addProperty("cursor", "c1")
                        add("sessions", gson.toJsonTree(sessions.filterNot { it.str("id") == id }))
                    }
                    // A session delta can already carry the history, before any separate message read.
                    sessions.single { it.str("id") == id }.rows("messages").filter { it.obj("source") != null }.forEach {
                        it.addProperty("status", "failed")
                    }
                    requests.add(path)
                    return if (path.contains("session_ids=$id")) json("cursor" to "c2", "session_ids" to listOf(id),
                        "sessions" to sessions.filter { it.str("id") == id }) else json("cursor" to "c1")
                }
                if (path.substringBefore('?') == "/api/v1/sessions/$id/messages") {
                    val original = preview.request(path, method, body).asJsonObject
                    original.rows("items").filter { it.has("source") && it.obj("source") != null }.forEach {
                        it.addProperty("status", "failed")
                    }
                    return original
                }
                return preview.request(path, method, body)
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        assertFalse(model.book.sessions.any { it.id == id })
        compose.runOnIdle { model.openSourceConversation("bot-3", id) }
        compose.waitUntil(10_000) { model.viewedConversation == id && !model.busy }
        assertTrue(requests.any { it.contains("session_ids=$id") })
        assertEquals("bot-3", model.selection.bot)
        val history = compose.onNodeWithTag("chat-history")
        history.performScrollToKey("m-review-collab")
        compose.onNodeWithTag("retry-m-review-collab").assertDoesNotExist()
        history.performScrollToKey("m-review-forward")
        compose.onNodeWithTag("retry-m-review-forward").assertIsDisplayed()
    }

    private fun verify(language: Language, appearance: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val english = language == Language.en
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun t(zh: String, en: String) = if (english) en else zh
        fun ready(predicate: () -> Boolean) = compose.waitUntil(10_000) { !model.busy && predicate() }
        fun shot(scene: String) {
            compose.waitForIdle()
            captureUxScreenshot("active-tasks-${language.name}-${appearance.name}-$scene")
        }
        val running = compose.onNodeWithTag("chat-activity")
        val attention = compose.onNodeWithTag("attention-bookmark")
        val frame = compose.onNodeWithTag("composer-frame")

        ready { !model.loading }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(PreviewEndpoint(english)) } }
        ready { model.preview }
        assertEquals(setOf("queued", "running", "waiting_user"), model.workspace.workers.filter { it.active }.map { it.status }.toSet())
        compose.runOnIdle { model.openSourceConversation("bot-1", "s-3") }
        ready { model.viewedConversation == "s-3" }
        assertEquals("bot-1", model.selection.bot)
        attention.assertDoesNotExist()
        val single = running.assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        val input = frame.fetchSemanticsNode().boundsInRoot
        val header = compose.onNodeWithTag("pai-header").fetchSemanticsNode().boundsInRoot
        assertEquals(header.center.x, single.center.x, 1f)
        assertTrue(header.bottom <= single.top && single.bottom < input.top)
        shot("single")
        running.performClick()
        compose.onNodeWithTag("device-demo-mac").assertIsDisplayed()
        shot("running-list")
        androidx.test.espresso.Espresso.pressBack()
        compose.runOnIdle { model.openSourceConversation("bot-3", "s-review") }
        ready { model.viewedConversation == "s-review" }
        assertEquals("bot-3", model.selection.bot)
        attention.assertDoesNotExist()
        running.assertDoesNotExist()
        compose.onNodeWithTag("runtime-reply").assertDoesNotExist()
        compose.onNodeWithTag("chat-thinking").assertDoesNotExist()
        compose.onNodeWithText(t("来自 协调员", "From Coordinator")).assertIsDisplayed()
        compose.onNodeWithTag("queue-send-now-m-review-collab").assertDoesNotExist()
        compose.onNodeWithTag("queue-cancel-m-review-collab").assertDoesNotExist()
        compose.onNodeWithText(t("来自飞书", "From Feishu")).assertIsDisplayed()
        compose.onNodeWithTag("queue-more-m-review-collab").assertDoesNotExist()
        compose.onNodeWithTag("queue-more-m-review-forward").performClick()
        compose.onNodeWithTag("queue-send-now-m-review-forward").assertIsEnabled()
        compose.onNodeWithTag("queue-cancel-m-review-forward").assertIsEnabled()
        shot("sources-double")
        compose.onNodeWithTag("worker-decision-q-review").performScrollTo().assertIsDisplayed()
        compose.onNodeWithTag("queue-cancel-m-review-forward").performClick()
        ready { model.book.sessions.single { it.id == "s-review" }.messages.none { it.id == "m-review-forward" } }
        compose.onNodeWithTag("queued-m-review-collab").assertIsDisplayed()

        compose.runOnIdle { model.submitWorkerDecision("s-review", model.book.sessions.single { it.id == "s-review" }
            .messages.single { it.question_card?.worker_decision?.worker_id == "w-review" }, "cancel") }
        ready { model.workspace.workers.none { it.id == "w-review" && it.active } }
        attention.assertDoesNotExist()
        assertTrue(model.workspace.workers.any { it.id == "w-queued" && it.active })
    }
}
