package com.skiff.mobile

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
        val includeGroup = java.util.concurrent.atomic.AtomicBoolean(false)
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/recommended-skills") return JsonArray()
                val result = preview.request(path, method, body)
                if (path == "/api/v1/workspace") result.asJsonObject.apply {
                    listOf("projects", "groups", "skills", "nodes", "connectors", "sessions", "schedules").forEach {
                        add(it, JsonArray())
                    }
                    if (includeGroup.get()) getAsJsonArray("groups").add(json(
                        "id" to "empty-group", "name" to "Empty group", "code" to "PG-EMPTY"))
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
                model.closeSessionTab(model.selection)
            }
            compose.waitForIdle()
            if (wide) tag("session-tab-bar").assertExists() else tag("session-tab-bar").assertDoesNotExist()
            val guide = tag("chat-empty-guide-content")
            centered("chat-empty-guide", guide)
            val pane = bounds(tag("chat-pane"))
            val guideArea = bounds(tag("chat-empty-guide"))
            assertEquals(pane.bottom, guideArea.bottom, 2f)
            assertEquals(pane.left, guideArea.left, 2f)
            assertEquals(pane.right, guideArea.right, 2f)
            val headerBottom = if (wide) pane.top else bounds(tag("page-top-bar")).bottom
            assertEquals("Guide fills available height below the header", headerBottom, guideArea.top, 4f)
            val title = text(t("和 艾拉 开始对话", "Start a conversation with Ella"))
            val description = text(t("告诉派派你想完成什么，开始协作。", "Tell your Pai your goal and start collaborating."))
            val axis = bounds(guide).center.x
            listOf(title, tag("chat-guide-avatar"), description, tag("guide-new-chat")).forEach {
                assertEquals("Chat guide common axis", axis, bounds(it).center.x, 2f)
            }
            shot("chat-guide")
            compose.openChatMemberDetails(t("详情", "Details"))
            centered("member-history-empty", text(t("暂无会话", "No conversations")))
            if (wide) centered("chat-empty-guide", guide)
            shot("member-history")
            compose.onNodeWithText(t("信息", "Info")).performClick()
            tag("add-connector").performScrollTo().assertIsDisplayed()
            shot("member-info")
            compose.onNodeWithText(t("会话", "Conversations")).performClick()
            compose.closeChatMemberDetails(t("收起", "Close"))

            route(Page.Skills)
            compose.waitUntil(10_000) { model.recommendedSkills != null && !model.busy }
            centered("resource-empty-skill", tag("resource-empty-skill-content"))
            centered("recommended-skill-empty", text(t("暂无推荐技能", "No recommended skills")))
            if (!wide) assertTrue("Two empty skill panels share the phone viewport",
                bounds(tag("resource-empty-skill")).height > bounds(tag("recommended-skill-empty")).height)
            shot("skills")

            route(Page.Projects)
            centered("project-list-empty", text(t("暂无项目", "No projects yet")))
            shot("projects")
            includeGroup.set(true)
            compose.runOnIdle { model.refresh() }
            compose.waitUntil(10_000) { !model.busy && model.workspace.groups.any { it.id == "empty-group" } }
            compose.runOnIdle { model.openProject("empty-group", "project_group") }
            tag("group-children-empty").performScrollTo()
            centered("group-children-empty", text(t("暂无子项目", "No projects")))
            shot("project-group")
            compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
            includeGroup.set(false)
            compose.runOnIdle { model.refresh() }
            compose.waitUntil(10_000) { !model.busy && model.workspace.groups.isEmpty() }

            route(Page.Schedules)
            centered("schedule-empty", text(scheduleEmptyText(english)))
            shot("schedules")

            route(Page.Nodes)
            centered("node-list-empty", text(t("暂无设备", "No devices")))
            if (wide) centered("resource-detail-empty", text(t("选择一项", "Select an item")))
            shot("nodes")
        }
        compose.runOnIdle { model.openChat("secretary"); model.closeSessionTab(model.selection) }
        compose.onNodeWithTag("guide-new-chat").performClick()
        compose.waitUntil(10_000) { !model.busy && model.selection.conversation.isNotBlank() }
        // The composer requests focus here. Measure after the IME animation, not across two frames.
        compose.onNodeWithTag("composer-input").assertIsFocused()
        captureUxScreenshot("empty-center-en-light-draft")
        centered("chat-history-empty", text("Start a conversation"))
        tag("chat-composer").assertIsDisplayed()
    }
}
