package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class NewPaiDelegationUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun createPaiDelegatesToEllaAndRefreshesList() {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark)) {
            val en = language == Language.en
            val description = if (en) "Design assistant" else "设计助手"
            val scene = if (en) "en-dark" else "zh-light"
            compose.runOnIdle {
                model.changeLanguage(language)
                model.changeAppearance(appearance)
                model.enterPreview()
            }
            compose.waitUntil(10_000) { model.preview && !model.busy }
            val oldIds = model.book.sessions.map { it.id }.toSet()
            val oldBots = model.workspace.bots.map { it.id }.toSet()
            compose.onNodeWithContentDescription(if (en) "New Pai" else "新建派派").performClick()
            compose.onNodeWithText(if (en) "Create" else "创建").assertIsNotEnabled()
            captureUxScreenshot("new-pai-$scene-dialog")
            compose.onNode(hasSetTextAction()).performTextInput(description)
            compose.onNodeWithText(if (en) "Create" else "创建").performClick()
            compose.waitUntil(10_000) { model.selection.bot == "secretary" && model.selection.conversation !in oldIds && model.selection.conversation.isNotBlank() }
            compose.onNodeWithTag("chat-pane").assertIsDisplayed()
            compose.onNodeWithText(if (en) "Create" else "创建").assertDoesNotExist()
            val sessionId = model.selection.conversation
            compose.waitUntil(20_000) {
                model.workspace.bots.any { it.id !in oldBots && it.name == description } &&
                    model.book.sessions.any { it.id == sessionId && it.messages.any { m -> m.role == "assistant" && m.text.contains(description) } }
            }
            val session = model.book.sessions.single { it.id == sessionId }
            assertEquals(NewPaiDelegation.message(description, en), session.messages.first { it.role == "user" }.text)
            compose.waitForIdle()
            compose.onNodeWithText(if (en) "I've created the Pai" else "已为你新建派派", substring = true).assertIsDisplayed()
            captureUxScreenshot("new-pai-$scene-chat")
            val back = compose.onAllNodesWithContentDescription(if (en) "Back to list" else "返回列表")
            if (back.fetchSemanticsNodes().isNotEmpty()) back.onFirst().performClick()
            val created = model.workspace.bots.single { it.id !in oldBots }
            compose.onNodeWithTag("member-list").performScrollToNode(hasTestTag("member-row-${created.id}"))
            compose.onNodeWithTag("member-row-${created.id}").assertIsDisplayed()
            captureUxScreenshot("new-pai-$scene-list")
        }
    }
}
