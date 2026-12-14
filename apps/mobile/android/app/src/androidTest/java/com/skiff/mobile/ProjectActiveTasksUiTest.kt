package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.espresso.Espresso
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class ProjectActiveTasksUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkChinese() = verify(Language.zh, Appearance.dark)
    @Test fun lightEnglish() = verify(Language.en, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)

    private fun legacyPreviewEndpoint(english: Boolean): Endpoint {
        val preview = PreviewEndpoint(english)
        fun stripStructured(root: JsonObject): JsonObject = root.apply {
            remove("tasks")
            remove("activities")
            rows("projects").forEach { it.remove("tasks"); it.remove("activities") }
        }
        return object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val res = preview.request(path, method, body)
                return if (path == "/api/v1/workspace" && res.isJsonObject) stripStructured(res.asJsonObject) else res
            }
        }
    }

    @Test fun missingSourceSessionLoadsById() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = legacyPreviewEndpoint(true)
        val requests = mutableListOf<String>()
        val id = "s-project-review"
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/workspace" || path.startsWith("/api/v1/workspace/delta?")) {
                    val snapshot = preview.request("/api/v1/workspace", "GET", null).asJsonObject
                    val sessions = snapshot.rows("sessions")
                    if (path == "/api/v1/workspace") return snapshot.apply {
                        addProperty("cursor", "c1")
                        add("sessions", gson.toJsonTree(sessions.filterNot { it.str("id") == id }))
                    }
                    requests.add(path)
                    return if (path.contains("session_ids=$id")) json("cursor" to "c2", "session_ids" to listOf(id),
                        "sessions" to sessions.filter { it.str("id") == id }) else json("cursor" to "c1")
                }
                if (path == "/api/v1/sessions/$id/messages") {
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
        compose.runOnIdle { model.page = Page.Projects }
        assertFalse(model.book.sessions.any { it.id == id })
        compose.onNodeWithTag("project-tile-p-3").performClick()
        compose.onNodeWithTag("active-task-w-project-review", useUnmergedTree = true).performClick()
        compose.waitUntil(10_000) { model.viewedConversation == id && !model.busy }
        assertTrue(requests.any { it.contains("session_ids=$id") })
        assertEquals("bot-3", model.selection.bot)
        val history = compose.onNodeWithTag("chat-history")
        history.performScrollToKey("m-project-collab")
        compose.onNodeWithTag("retry-m-project-collab").assertDoesNotExist()
        history.performScrollToKey("m-project-forward")
        compose.onNodeWithTag("retry-m-project-forward").assertIsDisplayed()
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
        fun task(id: String) = compose.onNodeWithTag("active-task-$id", useUnmergedTree = true)
        val running = compose.onNodeWithTag("running-bookmark")
        val attention = compose.onNodeWithTag("attention-bookmark")
        val frame = compose.onNodeWithTag("composer-frame")
        val density = compose.activity.resources.displayMetrics.density
        ready { !model.loading }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(legacyPreviewEndpoint(english)) } }
        ready { model.preview }
        compose.runOnIdle { model.page = Page.Projects }
        val tile = compose.onNodeWithTag("project-tile-p-3")
        tile.assertIsDisplayed()
        task("w-project-review").assertDoesNotExist()
        task("w-running").assertDoesNotExist()
        task("w-queued").assertDoesNotExist()
        shot("projects")
        tile.performClick()
        task("w-project-review").assertIsDisplayed()
        task("w-running").assertIsDisplayed()
        task("w-queued").assertExists()
        task("w-running").performClick()
        ready { model.viewedConversation == "s-3" }
        assertEquals("bot-1", model.selection.bot)
        attention.assertDoesNotExist()
        val single = running.assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        val input = frame.fetchSemanticsNode().boundsInRoot
        assertEquals(input.center.x, single.center.x, 1f)
        assertEquals(8 * density, input.top - single.bottom, 1f)
        shot("single")
        running.performClick()
        compose.onNodeWithTag("running-worker-w-running").assertIsDisplayed()
        shot("running-list")
        Espresso.pressBack()
        compose.runOnIdle { model.page = Page.Projects }
        if (compose.onAllNodesWithTag("project-tile-p-3").fetchSemanticsNodes().isNotEmpty()) tile.performClick()
        compose.onNodeWithText(t("任务", "Tasks")).assertIsDisplayed()
        task("w-queued").performScrollTo().assertIsDisplayed()
        task("w-project-review").performScrollTo()
        shot("detail")
        task("w-project-review").performClick()
        ready { model.viewedConversation == "s-project-review" }
        assertEquals("bot-3", model.selection.bot)
        val left = attention.assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        running.assertDoesNotExist()
        assertEquals(frame.fetchSemanticsNode().boundsInRoot.center.x, left.center.x, 1f)
        val history = compose.onNodeWithTag("chat-history")
        history.performScrollToKey("m-project-collab")
        compose.onNodeWithText(t("来自 项目协调员", "From Project lead")).assertIsDisplayed()
        compose.onNodeWithTag("queue-send-now-m-project-collab").assertDoesNotExist()
        compose.onNodeWithTag("queue-cancel-m-project-collab").assertDoesNotExist()
        history.performScrollToKey("m-project-forward")
        compose.onNodeWithText(t("来自飞书", "From Feishu")).assertIsDisplayed()
        compose.onNodeWithTag("queue-send-now-m-project-forward").assertIsEnabled()
        compose.onNodeWithTag("queue-cancel-m-project-forward").assertIsEnabled()
        shot("sources-double")
        attention.performClick()
        compose.onNodeWithTag("attention-m-project-question").assertIsDisplayed()
        shot("attention-list")
        compose.onNodeWithTag("attention-m-project-question").performClick()
        compose.onNodeWithTag("worker-decision-q-project-review").assertIsDisplayed()
        history.performScrollToKey("m-project-forward")
        compose.onNodeWithTag("queue-cancel-m-project-forward").performClick()
        ready { model.book.sessions.single { it.id == "s-project-review" }.messages.none { it.id == "m-project-forward" } }
        history.performScrollToKey("m-project-collab")
        compose.onNodeWithTag("queued-m-project-collab").assertIsDisplayed()

        compose.runOnIdle { model.cancelWorker("w-project-review") }
        ready { model.workspace.projects.single { it.id == "p-3" }.active_tasks.none { it.worker_id == "w-project-review" } }
        attention.assertDoesNotExist()
        compose.runOnIdle { model.page = Page.Projects }
        if (compose.onAllNodesWithTag("project-tile-p-3").fetchSemanticsNodes().isNotEmpty()) tile.performClick()
        task("w-project-review").assertDoesNotExist()
        task("w-queued").assertIsDisplayed()
    }
}
