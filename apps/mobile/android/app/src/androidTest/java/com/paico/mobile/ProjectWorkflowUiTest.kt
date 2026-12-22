package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test

class ProjectWorkflowUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun lightChinese() = workflow(Language.zh, Appearance.light)
    @Test fun darkEnglish() = workflow(Language.en, Appearance.dark)

    private fun workflow(language: Language, theme: Appearance) {
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        fun t(zh: String, en: String) = if (language == Language.zh) zh else en
        fun tag(id: String) = compose.onNodeWithTag(id)
        fun text(zh: String, en: String) = compose.onNodeWithText(t(zh, en))
        fun shot(name: String) {
            compose.waitForIdle()
            captureUxScreenshot("projects-${theme.name}-$name")
        }
        fun await(id: String) = compose.waitUntil(10_000) {
            !model.busy && compose.onAllNodesWithTag(id).fetchSemanticsNodes().isNotEmpty()
        }
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(theme)
        }
        compose.enterPreviewIfSignedOut(model)
        compose.waitUntil(10_000) { model.preview && !model.busy }
        compose.runOnIdle { model.page = Page.Projects }
        val phone = compose.activity.resources.configuration.screenWidthDp < 600
        val project = t("文档校对", "Copy review")
        val group = t("新版发布", "Release")
        for (isGroup in listOf(false, true)) {
            val name = if (isGroup) group else project
            val kind = if (isGroup) "group" else "project"
            if (phone) compose.onNodeWithContentDescription(t("新建", "Create")).performClick()
            if (isGroup) text("新建项目组", "New group").performClick() else text("新建项目", "New project").performClick()
            val create = if (isGroup) text("创建项目组", "Create group") else text("创建项目", "Create project")
            create.assertIsNotEnabled()
            compose.onAllNodes(hasSetTextAction()).assertCountEquals(if (isGroup) 3 else 2)
            text("名称", "Name").performTextReplacement(name)
            text("简短描述（选填）", "Description (optional)").performTextReplacement(t("检查版本说明", "Check release notes"))
            if (isGroup) compose.onNode(hasText("$project 2") and isToggleable()).performScrollTo().performClick()
            shot("$kind-new")
            create.assertIsEnabled().performClick()
            await("project-detail-code")
            val code = if (isGroup) model.workspace.groups.single { it.name == name }.code
                else model.workspace.projects.single { it.name == name }.code
            tag("project-detail-code").assertTextEquals(code)
            if (!isGroup) tag("project-info-tab").performClick()
            text("编辑", "Edit").performClick()
            compose.onAllNodes(hasSetTextAction()).assertCountEquals(2)
            text("名称", "Name").performTextReplacement("$name 2")
            shot("$kind-edit")
            text("保存", "Save").performClick()
            compose.waitUntil(10_000) {
                !model.busy && if (isGroup) model.workspace.groups.any { it.name == "$name 2" }
                    else model.workspace.projects.any { it.name == "$name 2" }
            }
            tag("project-detail-code").assertTextEquals(code)
            text("共享信息", "Shared information").assertIsDisplayed()
            text("项目协调员", "Project lead").assertDoesNotExist()
            if (isGroup) {
                val child = model.workspace.projects.single { it.name == "$project 2" }
                assertEquals(listOf(child.id), model.workspace.groups.single { it.name == "$group 2" }.project_ids)
                compose.onNodeWithText(child.name).performScrollTo().assertIsDisplayed()
            }
            shot("$kind-details")
            compose.onNodeWithContentDescription(t("返回", "Back")).performClick()
        }
        tag("project-tile-g-1").performClick()
        text("派派协作", "PaiCo").performScrollTo().performClick()
        val release = tag("structured-task-link-task-preview-release")
        release.performScrollTo().assertTextContains(t("项目协调员", "Project lead"))
        shot("tasks")
        release.performClick()
        val collab = tag("project-activity-collaboration-collab-stage2-review")
        collab.performScrollTo().assertTextContains(t("开发助手", "Developer"), substring = true)
        shot("activity")
        collab.performClick()
        compose.waitUntil(10_000) { model.viewedConversation == "session-workspace-stage2" }
        tag("runtime-collaboration").assertIsDisplayed()
        shot("chat")
        compose.openChatMemberDetails(t("详情", "Details"))
        text("信息", "Info").performClick()
        tag("add-member-skills").performScrollTo().assertIsDisplayed()
        compose.onNode(hasText("P-003") and hasAnyAncestor(hasTestTag("member-details"))).assertDoesNotExist()
        shot("info")
    }
}
