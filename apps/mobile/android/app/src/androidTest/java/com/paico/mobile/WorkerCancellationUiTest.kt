package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.launch
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class WorkerCancellationUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = verify(Language.zh, Appearance.light)
    @Test fun darkEnglish() = verify(Language.en, Appearance.dark)

    @Test fun cancellationIsNotBlockedByHistoryLoading() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(true)
        val historyStarted = CompletableDeferred<Unit>()
        val releaseHistory = CompletableDeferred<Unit>()
        val cancelReceived = CompletableDeferred<Unit>()
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/sessions/s-3/messages") {
                    // Hold the old response while the cancellation request updates the server fixture.
                    historyStarted.complete(Unit)
                    releaseHistory.await()
                }
                if (path == "/api/v1/sessions/s-3/workers/cancel" && method == "POST") cancelReceived.complete(Unit)
                return result
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        try {
            compose.runOnIdle { model.openChat("bot-1", "s-3") }
            compose.waitUntil(10_000) { model.viewedConversation == "s-3" && !model.busy }
            val history = compose.runOnIdle { model.viewModelScope.launch { model.loadHistory("s-3") } }
            compose.waitUntil(10_000) { historyStarted.isCompleted }
            compose.onNodeWithTag("chat-activity").performClick()
            compose.onNodeWithTag("stop-device-demo-linux").assertIsDisplayed().assertIsEnabled().performClick()
            compose.onNodeWithTag("confirm-activity-stop").performClick()
            compose.waitUntil(10_000) { cancelReceived.isCompleted }
            assertTrue(history.isActive)
            releaseHistory.complete(Unit)
            compose.waitUntil(10_000) { history.isCompleted }
        } finally {
            releaseHistory.complete(Unit)
        }
        compose.waitUntil(10_000) {
            !model.busy && model.workspace.workers
                .single { it.id == "w-queued" }.status == "canceled"
        }
        compose.onNodeWithTag("stop-device-demo-linux").assertDoesNotExist()
        compose.onNodeWithTag("stop-device-demo-mac").assertIsEnabled()
    }

    private fun verify(language: Language, appearance: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val english = language == Language.en
        val label = if (english) " execution" else " 执行"
        fun shot(scene: String) {
            compose.waitForIdle()
            captureUxScreenshot("worker-cancel-${appearance.name}-$scene")
        }
        fun session() = model.book.sessions.single { it.id == "s-3" }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-3") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-3" && !model.busy }

        val memberName = model.memberName(model.workspace.bots.single { it.id == "bot-1" })
        compose.onNodeWithTag("message-m-3-worker").assertIsDisplayed()
        compose.onAllNodes(hasText(memberName) and hasAnyAncestor(hasTestTag("message-m-3-worker")), useUnmergedTree = true).assertCountEquals(0)
        compose.onNodeWithTag("activity-toggle-w-running").assertTextContains(if (english) "To Mac Studio" else "发给 Mac Studio", substring = true)
        compose.onNodeWithText(if (english) "I'll follow up on the document review." else "我会跟进资料检查的进展。").assertIsDisplayed()
        val queued = compose.onNodeWithTag("stop-device-demo-linux")
        val running = compose.onNodeWithTag("stop-device-demo-mac")
        var axis: Float? = null
        for (id in listOf("request", "reply", "next", "worker", "worker-reply")) {
            val user = id == "request" || id == "next"
            val copy = compose.onNodeWithTag("message-copy-m-3-$id")
            if (id == "worker") copy.assertDoesNotExist() else {
                copy.assertContentDescriptionEquals(if (english) "Copy" else "复制")
                    .assertTouchTarget()
            }
            if (id == "worker") {
                compose.onNodeWithTag("message-time-m-3-$id", useUnmergedTree = true).assertDoesNotExist()
                continue
            }
            val tag = if (user) "message-m-3-$id" else "message-body-m-3-$id"
            val body = compose.onNodeWithTag(tag, useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            val time = compose.onNodeWithTag("message-time-m-3-$id", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            android.util.Log.i("MessageTime", "$appearance $id body=$body time=$time")
            assertEquals(4 * compose.density.density, time.top - body.bottom, 1f)
            assertEquals(if (user) body.right else body.left, if (user) time.right else time.left, 1f)
            if (!user) {
                assertEquals(axis ?: time.left, time.left, 1f)
                axis = time.left
            }
        }
        shot("active")
        val id = if (english) "m-3-next" else "m-3-worker-reply"
        val clipboard = TestClipboard()
        compose.runOnIdle { model.clipboard = clipboard }
        compose.onNodeWithTag("message-copy-$id").performClick()
        compose.onNodeWithText(if (english) "Copied" else "已复制").assertIsDisplayed()
        assertEquals(session().messages.single { it.id == id }.text, clipboard.text)
        shot("copied")
        compose.onNodeWithTag("chat-activity").performClick()
        queued.assertIsDisplayed().assertIsEnabled().assert(hasContentDescription(label, substring = true))
        running.assertIsDisplayed().assertIsEnabled().assert(hasContentDescription(label, substring = true))
        shot("devices")
        queued.performClick()
        compose.onNodeWithTag("confirm-activity-stop").performClick()
        compose.waitUntil(10_000) { model.workspace.workers.single { it.id == "w-queued" }.status == "canceled" }
        queued.assertDoesNotExist()
        running.assertIsDisplayed().assertIsEnabled()
        assertEquals("running", session().status)
        compose.onNodeWithText(if (english) "1 device at work" else "1 台设备在工作").assertIsDisplayed()
        shot("remaining")
        running.performClick()
        compose.onNodeWithTag("confirm-activity-stop").performClick()
        compose.waitUntil(10_000) { session().status == "idle" && model.workspace.workers.filter { it.session_id == "s-3" }.all { it.status == "canceled" } }
        running.assertDoesNotExist()
        compose.onNodeWithTag("chat-activity").assertDoesNotExist()
        compose.closeChatPanel()
        assertEquals(2, session().messages.count { it.task_card?.status == "canceled" })
        shot("settled")

        compose.runOnIdle { model.openChat("bot-3", "s-audit-worker") }
        compose.waitUntil(10_000) { model.viewedConversation == "s-audit-worker" && !model.busy }
        compose.onAllNodesWithContentDescription(label).assertCountEquals(0)
        compose.onNodeWithTag("chat-activity").assertDoesNotExist()
        compose.onNodeWithText(if (english) "Shared documents reviewed." else "已检查全部共享资料。", substring = true).assertDoesNotExist()
        compose.onNodeWithTag("activity-toggle-w-preview").performClick()
        compose.onNodeWithText(if (english) "Shared documents reviewed." else "已检查全部共享资料。").assertIsDisplayed()
        shot("legacy")
    }
}
