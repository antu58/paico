package com.skiff.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.ViewModelProvider
import androidx.test.espresso.Espresso
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class MilestoneAndroidUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()
    private val wide get() = InstrumentationRegistry.getArguments().getString("viewport") == "tablet"
    private val model get() = ViewModelProvider(compose.activity)[AppModel::class.java]
    private fun tag(name: String) = compose.onNodeWithTag(name)
    private fun ready(whenReady: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.loading && !model.busy && whenReady() }
    private fun shot(name: String) { compose.waitForIdle(); captureUxScreenshot("milestone-$name") }
    private fun fixture(emptySkills: Boolean = false, english: Boolean = true): PreviewEndpoint {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        ready()
        val preview = PreviewEndpoint(english)
        val repo = Repository(preview, "preview")
        runBlocking {
            if (emptySkills) repo.load().userSkills.forEach { repo.deleteSkill(it.id, true) }
        }
        compose.runOnIdle { model.changeLanguage(if (english) Language.en else Language.zh); model.changeAppearance(Appearance.light); model.enterPreview(preview) }
        ready { model.preview }
        return preview
    }
    private fun page(page: Page) {
        compose.runOnIdle { model.page = page }
        compose.waitForIdle()
    }

    @Test fun emptySkillsRecommendDirectCopiesAndMembersDoNotDuplicateNewChat() {
        fixture(emptySkills = true)
        page(Page.Skills)
        ready { model.recommendedSkills?.size == 6 }
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.zh to Appearance.dark,
            Language.en to Appearance.light, Language.en to Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            tag("resource-empty-skill").assertIsDisplayed()
            tag("skill-recommendations").assertIsDisplayed()
            tag("install-skiff-design").assertIsDisplayed()
            shot("skills-empty-${language.name}-${appearance.name}")
        }
        tag("install-skiff-design").performClick()
        ready { model.workspace.userSkills.size == 1 }
        val skill = model.workspace.userSkills.single()
        assertEquals("skiff-design", skill.recommendedSkillId)
        tag("personal-skill-${skill.id}").assertIsDisplayed()
        if (wide) tag("installed-skiff-design").assertIsDisplayed()
        shot("skills-added")
        page(Page.Bots)
        tag("member-row-secretary").assertTextContains("Ella")
        compose.onNodeWithTag("member-indicator-secretary", useUnmergedTree = true).assertDoesNotExist()
        tag("new-chat-secretary").assertDoesNotExist()
        tag("member-row-bot-1").assertIsDisplayed().performClick()
        tag("conversation-row-s-1").assertIsDisplayed()
        tag("new-chat-bot-1").assertDoesNotExist()
        tag("compose-bot-1").assertIsDisplayed()
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.zh to Appearance.dark,
            Language.en to Appearance.light, Language.en to Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            tag("member-row-secretary").assertTextContains(if (language == Language.en) "Ella" else "艾拉")
            shot("members-${language.name}-${appearance.name}")
        }
        page(Page.Nodes)
        tag("node-row-demo-mac").performClick()
        tag("agent-card-codex").performScrollTo()
        for ((language, appearance) in listOf(Language.zh to Appearance.light, Language.zh to Appearance.dark,
            Language.en to Appearance.light, Language.en to Appearance.dark)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            tag("agent-name-codex").assertIsDisplayed()
            tag("agent-model-codex").assertIsDisplayed()
            tag("agent-quota-codex").assertIsDisplayed()
            val name = tag("agent-name-codex").fetchSemanticsNode().boundsInRoot
            val subtitle = tag("agent-model-codex").fetchSemanticsNode().boundsInRoot
            assertTrue(name.right <= subtitle.left)
            assertTrue(kotlin.math.abs(name.center.y - subtitle.center.y) <= 3)
            val percent = compose.onNodeWithText("46%", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
            val action = tag("agent-menu-codex").fetchSemanticsNode().boundsInRoot
            assertTrue(kotlin.math.abs(action.right - percent.right) <= 1f)
            shot("agents-${language.name}-${appearance.name}")
        }
        fixture(emptySkills = true, english = false)
        page(Page.Skills)
        ready { model.recommendedSkills?.size == 6 }
        for (appearance in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(appearance) }
            compose.onNodeWithText("派派协作设计规范").assertIsDisplayed()
            shot("skills-empty-zh-${appearance.name}")
        }
        page(Page.Bots)
        if (compose.onAllNodesWithTag("conversation-row-s-1").fetchSemanticsNodes().isEmpty()) tag("member-row-bot-1").performClick()
        for (appearance in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(appearance) }
            tag("member-row-secretary").assertTextContains("艾拉")
            shot("members-zh-${appearance.name}")
        }
    }

    @Test fun resumeImmediatelyFetchesFreshWorkspaceSnapshot() {
        val endpoint = fixture()
        val repo = Repository(endpoint, "preview")
        page(Page.Bots)
        compose.activityRule.scenario.moveToState(Lifecycle.State.STARTED)
        assertFalse(model.foreground)
        runBlocking { repo.saveConnector("bot-1", "c-1", json("name" to "Changed while background")) }
        compose.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        compose.waitUntil(2_000) { model.foreground && model.workspace.bots.first { it.id == "bot-1" }.connectors.any { it.name == "Changed while background" } }
    }
}
