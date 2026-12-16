package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

class ApprovalUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun chineseLight() = verify(Language.zh, Appearance.light)
    @Test fun englishDark() = verify(Language.en, Appearance.dark)

    private fun verify(language: Language, theme: Appearance) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun tag(id: String) = compose.onNodeWithTag(id, useUnmergedTree = true)
        fun await(id: String) = compose.waitUntil(10_000) {
            compose.onAllNodesWithTag(id, useUnmergedTree = true).fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
        }
        fun shot(scene: String) {
            compose.waitForIdle()
            captureUxScreenshot("approval-${language.name}-${theme.name}-$scene")
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(theme)
            model.enterPreview(PreviewEndpoint(language == Language.en).apply { seedApprovals() })
        }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        compose.runOnIdle { model.page = Page.Tasks }
        await("structured-task-personal")
        tag("structured-task-personal").assertIsDisplayed()
        shot("tasks")
        tag("task-more-personal").performClick()
        tag("task-link-personal").performClick()
        await("task-target-p-1")
        shot("picker")
        tag("task-target-p-1").performClick()
        compose.waitUntil(10_000) { model.workspace.personalTasks.isEmpty() }
        tag("tasks-result-personal").assertExists()
        val task = model.workspace.activeTaskRows.single { it.id == "personal" }
        assertEquals("p-1", task.project_id)
        assertEquals("T-010", task.code)
        compose.waitUntil(8_000) { model.notificationCenter.toasts.isEmpty() }
        compose.runOnIdle { model.openSourceConversation("bot-1", "approval-session") }
        fun status(index: Int) = model.book.sessions.first { it.id == "approval-session" }.messages[index].card_status
        val deny = "approval-deny-approval-1"
        val allow = "approval-allow-approval-2"
        await(deny)
        tag(deny).assertIsEnabled()
        shot("pending")
        tag(deny).performClick()
        compose.waitUntil(8_000) { status(0) == "denied" }
        tag(deny).assertIsNotEnabled()
        tag(allow).assertIsEnabled().performClick()
        compose.waitUntil(8_000) { status(1) == "allowed" }
        tag(allow).assertIsNotEnabled()
        shot("settled")
    }
}
