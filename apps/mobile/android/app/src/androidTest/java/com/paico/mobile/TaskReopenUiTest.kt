package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** Isolated offline fixture: past-task menu, retry, immediate update and stable identity. */
@RunWith(AndroidJUnit4::class)
class TaskReopenUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkChinese() = verify(Language.zh, Appearance.dark)
    @Test fun lightEnglish() = verify(Language.en, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)

    private fun verify(language: Language, appearance: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val english = language == Language.en
        val preview = PreviewEndpoint(english)
        runBlocking { Repository(preview, "preview").cancelTask("task-preview-release") }
        var reopenRequests = 0
        val releaseReopen = CompletableDeferred<Unit>()
        val releaseRefresh = CompletableDeferred<Unit>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (method == "POST" && path.endsWith("/reopen")) {
                    reopenRequests++
                    if (reopenRequests == 1) throw ApiFailure(503)
                    if (reopenRequests == 2) releaseReopen.await()
                }
                if (path.substringBefore('?') == "/api/v1/workspace" && reopenRequests >= 2) releaseRefresh.await()
                return preview.request(path, method, body)
            }
        }
        val done = "task-preview-history"
        val canceled = "task-preview-release"
        val label = if (english) "Reopen" else "重新打开"
        fun active() = model.workspace.tasks
        fun menu(id: String) = compose.onNodeWithTag("task-more-$id").performScrollTo().performClick()
        fun reopen(id: String) = compose.onNodeWithTag("task-action-reopen-$id")
        fun shot(scene: String) {
            compose.waitForIdle()
            captureUxScreenshot("task-reopen-${appearance.name}-${language.name}-$scene")
        }

        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(appearance)
        }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Tasks }
        fun filter(value: String, id: String) {
            compose.onNodeWithTag("tasks-filter").performClick()
            compose.onNodeWithTag("tasks-filter-$value").performClick()
            compose.waitUntil(10_000) { compose.onAllNodesWithTag("structured-task-$id").fetchSemanticsNodes().isNotEmpty() }
        }
        filter("done", done)
        compose.waitUntil(10_000) {
            compose.onAllNodesWithTag("structured-task-$done").fetchSemanticsNodes().isNotEmpty()
        }

        try {
            menu(done)
            reopen(done).assertIsDisplayed().assertTextEquals(label)
            compose.onNodeWithTag("task-action-complete-$done").assertDoesNotExist()
            compose.onNodeWithTag("task-action-cancel-$done").assertDoesNotExist()
            shot("done-menu")
            reopen(done).performClick()
            val error = if (english) "Could not reopen task. Try again later." else "无法重新打开任务，请稍后重试。"
            compose.onNodeWithText(error).performScrollTo().assertIsDisplayed()
            assertTrue(active().none { it.id == done || it.id == canceled })
            compose.onNodeWithTag("task-more-$done").assertIsEnabled()
            shot("failure")

            menu(done)
            reopen(done).performClick()
            compose.waitUntil(10_000) { done in model.taskActionsInFlight }
            compose.onNodeWithTag("task-more-$done").assertIsNotEnabled()
            assertTrue(active().none { it.id == done })
            releaseReopen.complete(Unit)
            // Apply the mutation response without waiting for the blocked workspace refresh.
            compose.waitUntil(10_000) { active().any { it.id == done && it.status == "doing" && it.closed_at == null } }
            compose.onAllNodesWithTag("structured-task-$done").assertCountEquals(0)
            assertEquals(2, reopenRequests)
            releaseRefresh.complete(Unit)

            filter("canceled", canceled)
            menu(canceled)
            reopen(canceled).assertIsDisplayed().assertTextEquals(label)
            shot("canceled-menu")
            reopen(canceled).performClick()
            compose.waitUntil(10_000) { active().any { it.id == canceled && it.status == "doing" && it.closed_at == null } }
            compose.onAllNodesWithTag("structured-task-$canceled").assertCountEquals(0)
            filter("active", canceled)
            assertEquals("running", model.workspace.workers.single { it.id == "w-stage2-run" }.status)
            menu(canceled)
            reopen(canceled).assertDoesNotExist()
            compose.onNodeWithTag("task-action-complete-$canceled").assertIsDisplayed()
            shot("active-menu")

            androidx.test.espresso.Espresso.pressBack()
            assertEquals(2L, active().single { it.id == done }.epoch)
            compose.onNodeWithTag("structured-task-$done", useUnmergedTree = true).performScrollTo().assertIsDisplayed()
            compose.onNodeWithTag("structured-task-$canceled", useUnmergedTree = true).performScrollTo().assertIsDisplayed()
        } finally {
            releaseReopen.complete(Unit)
            releaseRefresh.complete(Unit)
        }
    }
}
