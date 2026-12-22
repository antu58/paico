package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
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
    private fun waitForTag(tag: String) = compose.waitUntil(8_000) {
        compose.onAllNodesWithTag(tag, useUnmergedTree = true).fetchSemanticsNodes(atLeastOneRootRequired = false).isNotEmpty()
    }
    private fun tag(id: String) = compose.onNodeWithTag(id)

    @Test fun phonePaiInformation() {
        org.junit.Assume.assumeTrue(compose.activity.resources.configuration.screenWidthDp < 600)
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
        compose.onNodeWithText("信息").performClick()
        tag("cloud-override").assertDoesNotExist()
        compose.onNodeWithText("此派派").assertDoesNotExist()
        compose.onNodeWithText("暂无技能").assertDoesNotExist()
        compose.onNodeWithText("参与的项目  1").assertIsDisplayed()
        captureUxScreenshot("682-empty")
        compose.onNodeWithText("会话").performClick()
        compose.onNodeWithTag("cloud-override").assertDoesNotExist()
        compose.onNodeWithText("信息").performClick()
        compose.onNodeWithTag("add-connector").performClick()
        tag("add-webhook").assertIsDisplayed().performClick()
        tag("connector-name").assertIsDisplayed()
        captureUxScreenshot("pai-connector")
        compose.onNodeWithContentDescription("取消").performClick()
        tag("add-member-skills").performClick()
        tag("member-skill-picker").assertIsDisplayed()
        captureUxScreenshot("pai-skills")
        compose.onNodeWithContentDescription("关闭").performClick()
        compose.onNodeWithText("P-003").performScrollTo().performClick()
        waitForTag("project-detail-p-1")
        captureUxScreenshot("pai-project")
    }

}
