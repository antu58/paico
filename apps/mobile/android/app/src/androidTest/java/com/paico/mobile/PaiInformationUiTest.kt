package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class PaiInformationUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private val model get() = ViewModelProvider(compose.activity)[AppModel::class.java]
    private fun tag(id: String) = compose.onNodeWithTag(id)

    @Test fun phonePaiInformation() {
        val state = model
        compose.waitUntil(10_000) { !state.loading && !state.busy }
        compose.runOnIdle {
            state.changeLanguage(Language.zh)
            state.changeAppearance(Appearance.light)
            state.enterPreview()
        }
        compose.waitUntil(10_000) { state.signedIn && state.preview && !state.busy }
        compose.runOnIdle { state.openChat("bot-2", "s-5") }
        compose.openChatMemberDetails("详情")
        tag("member-details").assertIsDisplayed()
        tag("cloud-override").assertDoesNotExist()
        compose.onNodeWithText("此派派").assertDoesNotExist()
        compose.onNodeWithText("暂无技能").assertDoesNotExist()
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("add-connector").fetchSemanticsNodes().isNotEmpty() }
        for (id in listOf("add-member-skills", "add-connector")) {
            tag(id).assertTextEquals("新建").assertHasClickAction().assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
        }
        tag("member-avatar").assertDoesNotExist()
        tag("member-more").performClick()
        tag("member-avatar").assertTextEquals("更换头像")
        pressSystemBack()
        captureUxScreenshot("682-empty")
        compose.runOnIdle {
            state.changeLanguage(Language.en)
            state.changeAppearance(Appearance.dark)
        }
        compose.waitForIdle()
        tag("add-member-skills").assertTextEquals("New").assertContentDescriptionEquals("Add skills")
        tag("add-connector").assertTextEquals("New").assertContentDescriptionEquals("Add connector")
        captureUxScreenshot("bindings-en-dark")
        compose.runOnIdle {
            state.changeLanguage(Language.zh)
            state.changeAppearance(Appearance.light)
        }
        compose.closeChatMemberDetails("收起")
        compose.openChatHistory()
        compose.onNodeWithTag("cloud-override").assertDoesNotExist()
        compose.closeChatPanel()
        compose.openChatMemberDetails("详情")
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("add-connector").fetchSemanticsNodes().isNotEmpty() }
        tag("add-connector").performClick()
        tag("add-webhook").assertIsDisplayed().performClick()
        tag("connector-name").assertIsDisplayed()
        captureUxScreenshot("pai-connector")
        compose.onNodeWithContentDescription("取消").performClick()
        tag("add-member-skills").performClick()
        tag("member-skill-picker").assertIsDisplayed()
        captureUxScreenshot("pai-skills")
        compose.onNodeWithContentDescription("关闭").performClick()
        tag("add-member-skills").assertIsDisplayed().performClick()
        tag("mount-skill-skill-1").performClick()
        compose.onNodeWithText("保存").performClick()
        compose.waitUntil(5_000) { !state.busy && "skill-1" in state.workspace.bots.single { it.id == "bot-2" }.skills }
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("member-skill-picker").fetchSemanticsNodes().isEmpty() }
        val remove = tag("unmount-skill-skill-1").performScrollTo().assertIsDisplayed()
        remove.assertHasClickAction().assertHeightIsAtLeast(48.dp).assertWidthIsAtLeast(48.dp)
        tag("add-member-skills").assertTextEquals("新建").assertContentDescriptionEquals("添加技能")
        captureUxScreenshot("info-mounted")
        remove.performClick()
        compose.waitUntil(5_000) { !state.busy && state.workspace.bots.single { it.id == "bot-2" }.skills.isEmpty() }
        tag("add-member-skills").assertContentDescriptionEquals("添加技能")
    }

}
