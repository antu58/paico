package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.delay
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import java.time.Instant

class FolderGrantUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun chineseLight() = verify(false)
    @Test fun englishDark() = verify(true)

    private fun verify(english: Boolean) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val paths = listOf("/Work/Atlas  Design", "/Work/Atlas/docs", "D:\\Release\\**Review**")
        val failure = if (english) "No folders added. Folder missing." else "未添加任何工作文件夹，目录不存在。"
        val posts = mutableListOf<JsonObject>()
        var reads = 0
        fun card(id: String, roots: List<String>, seconds: Long = 600) = Message("assistant", "**duplicate**", id,
            QuestionCard("workspace-action", "", "", "", emptyList(), task_id = "task", activity_id = id,
                revision = 7, version = 99, expires_at = Instant.now().plusSeconds(seconds).toString(),
                target_id = "studio-04", target_kind = "working-folder-grant",
                workspace_action = WorkspaceAction(id, "grant_working_folders", "studio-04", node_name = "Mac Studio",
                    paths = roots, reason = if (english) "Review the Atlas release" else "核对 Atlas 发布素材")))
        var row = card("single", paths.take(1)).copy(turnId = "streaming")
        val base = PreviewEndpoint(english)
        val fixture = object : Endpoint by base {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/sessions/s-1/workspace-action") {
                    assertEquals("POST", method)
                    posts.add(requireNotNull(body))
                    val id = row.id
                    delay(250)
                    if (id == "conflict") throw ApiFailure(409, json("error" to "decision no longer active"))
                    row = row.copy(card_status = if (body.str("choice") == "confirm") "confirmed" else "denied")
                    val response = json("session_id" to "s-1", "proposal_id" to id, "status" to row.card_status)
                    if (id == "failed") throw ApiFailure(409, response.apply {
                        addProperty("status", "failed")
                        addProperty("text", failure)
                    })
                    return response
                }
                if (path.substringBefore('?') == "/api/v1/sessions/s-1/messages") return json("items" to listOf(row.wire()))
                val response = base.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    reads++
                    response.asJsonObject.rows("sessions").single { it.str("id") == "s-1" }.apply {
                        add("messages", gson.toJsonTree(listOf(row.wire())))
                        addProperty("needs_you", row.isPendingCard)
                        addProperty("active_turn_id", "streaming")
                    }
                }
                return response
            }
        }
        fun waitFor(ready: () -> Boolean) = compose.waitUntil(12_000, ready)
        fun tag(id: String) = compose.onNodeWithTag(id, useUnmergedTree = true)
        fun shot(name: String) {
            compose.waitForIdle()
            captureUxScreenshot("grant-${if (english) "en" else "zh"}-$name")
        }
        fun review(next: Message) {
            compose.runOnIdle { row = next; model.refresh() }
            waitFor { !model.busy && model.book.sessions.first { it.id == "s-1" }.messages.singleOrNull()?.id == next.id }
            tag("workspace-action-${row.id}").assertExists()
        }
        fun decide(choice: String) {
            val id = row.id
            val count = posts.size
            val before = reads
            val button = tag("workspace-action-$choice-$id")
            val session = model.book.sessions.single { it.id == "s-1" }
            assertTrue(model.isGenerating(session))
            assertFalse(session.messages.persistedTurn("streaming"))
            button.performScrollTo().assertIsEnabled().performClick()
            compose.runOnIdle { model.answerWorkspaceAction(model.activeRepository, "s-1", row, choice) }
            waitFor { reads > before && model.workspaceActionsInFlight.isEmpty() }
            button.assertDoesNotExist()
            assertEquals(count + 1, posts.size)
            assertEquals(json("task_id" to "task", "activity_id" to id, "choice" to choice,
                "proposal_id" to id, "expected_version" to 7), posts.last())
        }
        waitFor { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(if (english) Language.en else Language.zh)
            model.changeAppearance(if (english) Appearance.dark else Appearance.light)
            model.enterPreview(fixture)
        }
        waitFor { model.preview && model.signedIn && !model.busy }
        compose.runOnIdle { model.openChat("bot-1", "s-1") }
        waitFor { model.viewedConversation == "s-1" && !model.busy }
        compose.onNodeWithText("**duplicate**").assertDoesNotExist()
        compose.onNodeWithText(paths.first()).assertHasNoClickAction()
        shot("single")
        val original = row
        compose.runOnIdle {
            model.answerWorkspaceAction(Repository(base, "old"), "s-1", original, "confirm")
            model.answerWorkspaceAction(model.activeRepository, "s-2", original, "confirm")
            model.answerWorkspaceAction(model.activeRepository, "s-1", original.copy(
                question_card = original.question_card!!.copy(revision = 8)), "confirm")
        }
        assertTrue(posts.isEmpty())
        decide("confirm")
        shot("confirmed")
        review(card("three", paths))
        paths.forEach { compose.onNodeWithText(it).assertHasNoClickAction() }
        shot("three")
        decide("cancel")
        shot("denied")
        review(card("expired", paths.take(1), -1))
        tag("workspace-action-confirm-expired").assertDoesNotExist()
        shot("expired")
        review(card("conflict", paths.take(1)))
        decide("confirm")
        shot("conflict")
        review(card("failed", paths.take(1)))
        decide("confirm")
        compose.onNodeWithText(failure).performScrollTo().assertIsDisplayed()
        shot("failed")
        val many = (1..20).map { "/Work/Atlas/Review-$it".padEnd(if (it == 1) 2048 else 40, 'X') }
        review(card("many", many))
        many.forEach { compose.onNodeWithText(it).assertHasNoClickAction() }
        // A real drag releases the live transcript's follow-bottom mode.
        tag("chat-history").performTouchInput { swipeDown() }
        tag("chat-history").performScrollToIndex(0)
        compose.onNodeWithText(many.first()).assertIsDisplayed()
        shot("twenty-start")
        tag("workspace-action-confirm-many").performScrollTo().assertIsDisplayed()
        shot("twenty-end")
        assertEquals(4, posts.size)
    }
}
