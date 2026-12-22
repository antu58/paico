package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModelProvider
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

class ProjectOverviewUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun chinese() = overview(Language.zh)
    @Test fun english() = overview(Language.en)

    private fun overview(language: Language) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        val english = language == Language.en
        val preview = PreviewEndpoint(english)
        val endpoint = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") {
                    val projects = result.asJsonObject.getAsJsonArray("projects")
                    val labels = if (english) listOf("Design system", "Release notes", "Documentation", "Onboarding", "Research")
                        else listOf("设计规范", "发布日志", "团队文档", "新手引导", "用户研究")
                    labels.forEachIndexed { i, title ->
                        projects.add(json("id" to "grid-$i", "name" to title, "code" to "P-00${4+i}",
                            "description" to if (i == 0) "" else if (english) "Coordinate the next release" else "跟进下一版本的准备工作",
                            "created_at" to "2025-01-0${6-i}T12:00:00Z", "tasks" to listOf("bot-1", "bot-2", "bot-1").mapIndexed { n, owner ->
                                json("id" to "$i-$n", "project_id" to "grid-$i", "bot_id" to owner, "status" to "doing")
                            }))
                    }
                }
                return result
            }
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle { model.changeLanguage(language) }
        compose.startPostLoginFlow { compose.runOnIdle { model.enterPreview(endpoint) } }
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Projects }
        fun tile(id: String) = compose.onNodeWithTag("project-tile-$id")
        compose.waitUntil(5_000) { compose.onAllNodesWithTag("project-tile-p-3").fetchSemanticsNodes().isNotEmpty() }
        for (theme in listOf(Appearance.light, Appearance.dark)) {
            compose.runOnIdle { model.changeAppearance(theme) }
            compose.waitForIdle()
            val width = compose.activity.resources.configuration.screenWidthDp.dp
            val first = tile("p-3").getUnclippedBoundsInRoot()
            val second = tile("grid-0").getUnclippedBoundsInRoot()
            val third = tile("grid-1").getUnclippedBoundsInRoot()
            val owner = hasContentDescription(if (english) "Project lead" else "项目协调员")
            val secondOwner = hasContentDescription(if (english) "Developer" else "开发助手")
            val onCard = hasAnyAncestor(hasTestTag("project-tile-grid-0"))
            compose.onAllNodes(owner and onCard, useUnmergedTree = true).assertCountEquals(1)
            compose.onAllNodes(secondOwner and onCard, useUnmergedTree = true).assertCountEquals(1)
            assertEquals((first.bottom-first.top).value, (second.bottom-second.top).value, 0.5f)
            assertEquals(width >= 600.dp, first.top == second.top)
            assertEquals(width >= 960.dp, first.top == third.top)
            compose.onNodeWithTag("structured-task-task-preview-api", useUnmergedTree = true).assertDoesNotExist()
            captureUxScreenshot("overview-${language.name}-${theme.name}")
        }
        tile("p-3").performClick()
        compose.onNodeWithTag("structured-task-task-preview-api").assertIsDisplayed()
        compose.onNodeWithTag("project-info-tab").performClick()
        compose.onNodeWithText(if (english) "Shared information" else "共享信息").assertExists()
        compose.onNodeWithTag("project-tasks-tab").performClick()
        compose.onNodeWithTag("project-task-history-p-3").performScrollTo().assertIsDisplayed()
    }
}
