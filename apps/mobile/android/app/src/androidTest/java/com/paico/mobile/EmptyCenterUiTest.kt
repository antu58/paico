package com.paico.mobile

import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonArray
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** Real app shell, deterministic empty workspace and isolated storage. */
@RunWith(AndroidJUnit4::class)
class EmptyCenterUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    private fun tag(value: String) = compose.onNodeWithTag(value, useUnmergedTree = true)
    private fun text(value: String) = compose.onNodeWithText(value, useUnmergedTree = true)
    private fun bounds(node: SemanticsNodeInteraction): Rect =
        node.assertIsDisplayed().fetchSemanticsNode().boundsInRoot

    private fun centered(panel: String, content: SemanticsNodeInteraction) {
        val area = bounds(tag(panel))
        val actual = bounds(content)
        assertEquals("$panel horizontal center", area.center.x, actual.center.x, 2f)
        assertEquals("$panel vertical center", area.center.y, actual.center.y, 2f)
        assertTrue("$panel contains the complete content", actual.left >= area.left && actual.right <= area.right &&
            actual.top >= area.top && actual.bottom <= area.bottom)
    }

    @Test fun allEmptyPanelsCenterTheirContent() {
        val args = InstrumentationRegistry.getArguments()
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val wide = args.getString("viewport") == "tablet"
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val preview = PreviewEndpoint(false)
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/recommended-skills") return JsonArray()
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") result.asJsonObject.apply {
                    listOf("tasks", "skills", "nodes", "connectors", "sessions", "schedules").forEach {
                        add(it, JsonArray())
                    }
                }
                return result
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.enterPreview(fixture) }
        compose.waitUntil(10_000) { model.preview && model.signedIn && !model.busy }
        fun route(page: Page) { compose.runOnIdle { model.page = page }; compose.waitForIdle() }

        for ((language, theme) in listOf(Language.zh to Appearance.light, Language.en to Appearance.dark,
            Language.zh to Appearance.dark, Language.en to Appearance.light)) {
            val english = language == Language.en
            fun t(zh: String, en: String) = if (english) en else zh
            fun shot(scene: String) {
                // All four combinations assert geometry; representative bilingual light/dark
                // states are also captured on both viewport sizes.
                if ((english && theme == Appearance.dark) || (!english && theme == Appearance.light))
                    captureUxScreenshot("empty-center-${language.name}-${theme.name}-$scene")
            }
            compose.runOnIdle {
                model.changeLanguage(language); model.changeAppearance(theme)
                model.openChat("secretary")

            }
            compose.waitForIdle()
            tag("pai-header").assertHasClickAction()
            tag("chat-activity").assertDoesNotExist()
            val pane = bounds(tag("chat-pane"))
            assertEquals(pane.center.x, bounds(tag("pai-header")).center.x, 2f)
            shot("chat-empty")
            compose.openChatHistory()
            compose.onNodeWithTag("chat-panel-Sessions").assertIsSelected()
            compose.onNodeWithTag("topic-add").assertTouchTarget()
            shot("member-history")
            compose.closeChatPanel()
            compose.openChatMemberDetails(t("详情", "Details"))
            tag("add-connector").performScrollTo().assertIsDisplayed()
            shot("member-info")

            compose.closeChatMemberDetails(t("收起", "Close"))

            route(Page.Skills)
            compose.waitUntil(10_000) { model.recommendedSkills != null && !model.busy }
            tag("river-Summit").assertIsDisplayed()
            centered("recommended-skill-empty", text(t("暂无推荐技能", "No recommended skills")))
            if (!wide) assertTrue("Two empty skill panels share the phone viewport",
                bounds(tag("resource-empty-skill")).height > bounds(tag("recommended-skill-empty")).height)
            shot("skills")

            route(Page.Schedules)
            centered("schedule-empty", text(scheduleEmptyText(english)))
            shot("schedules")

            route(Page.Nodes)
            centered("node-list-empty", tag("node-empty-content"))
            shot("nodes")
        }
        compose.runOnIdle { model.openChat("secretary") }
        compose.openChatHistory()
        compose.onNodeWithTag("topic-add").performClick()
        compose.onNodeWithTag("topic-title").performTextReplacement("First chat")
        compose.onNodeWithTag("topic-confirm").performClick()
        compose.waitUntil(10_000) { !model.busy && model.selection.conversation.isNotBlank() }
        // The composer requests focus here. Measure after the IME animation, not across two frames.
        compose.onNodeWithTag("composer-input").assertIsFocused()
        captureUxScreenshot("empty-center-en-light-draft")
        text("Start a conversation").assertIsDisplayed()
        tag("chat-composer").assertIsDisplayed()
    }
}
