package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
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
class SkillDetailUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun browseReferencesEditCancelSaveAndSwitchSkill() {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(false)
        val installed = runBlocking {
            val repository = Repository(preview, "preview")
            val copy = repository.installRecommendedSkill("skiff-design")
            val original = repository.load().skills.single { it.id == copy.id }
            repository.saveSkill(original.copy(content = """# 阅读指南

## 界面规范

使用 **统一主题**，轻量的 `Surface` 与细描边。

- 保持内容清晰
- 检查不同窗口尺寸

> 先确认目标，再验证结果。

```kotlin
val spacing = 16
```

[项目文档](https://example.com/docs)
""".trimIndent()), original)
            repository.addBotSkill("bot-1", copy.id)
            val untagged = repository.load().skills.single { it.id == "skill-1" }
            repository.saveSkill(untagged.copy(description = ""), untagged)
            copy
        }
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.changeAppearance(Appearance.light)
            model.enterPreview(preview)
        }
        fun ready(check: () -> Boolean) = compose.waitUntil(10_000) { !model.busy && check() }
        fun tag(name: String) = compose.onNodeWithTag(name)
        fun shot(name: String) { compose.waitForIdle(); captureUxScreenshot("skill-detail-$name") }
        ready { model.preview }
        compose.runOnIdle { model.page = Page.Skills }
        tag("personal-skill-${installed.id}").performClick()
        tag("skill-detail").assertIsDisplayed()
        tag("skill-tags").assertIsDisplayed()
        tag("skill-markdown").assertIsDisplayed()
        tag("edit-skill-form").assertDoesNotExist()
        compose.onAllNodes(hasSetTextAction()).assertCountEquals(0)
        compose.onNodeWithText("设计").assertIsDisplayed()
        compose.onNodeWithText("UI").assertIsDisplayed()
        compose.onNodeWithText("通用").assertIsDisplayed()
        compose.onNodeWithText("v1").assertDoesNotExist()
        compose.onNodeWithText("推荐角色").assertDoesNotExist()
        shot("zh-light")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        shot("zh-dark")
        tag("skill-reference-references/DESIGN.md").performScrollTo().performClick()
        compose.onNodeWithText("核对目标、范围与实际结果，记录验证依据。").assertIsDisplayed()
        shot("reference-zh-dark")
        compose.onNodeWithText("关闭").performClick()
        tag("skill-members").performScrollTo().assertIsDisplayed()
        shot("members-zh-dark")
        if (!tag("skill-more-menu").isDisplayed()) tag("skill-more-menu").performScrollTo()
        tag("skill-more-menu").performClick()
        tag("edit-skill").assertIsDisplayed()
        tag("delete-skill").assertIsDisplayed()
        shot("menu-zh-dark")
        tag("edit-skill").performClick()
        tag("edit-skill-form").assertIsDisplayed()
        tag("skill-tags-input").performScrollTo().performTextReplacement("discard-me")
        Espresso.closeSoftKeyboard()
        tag("cancel-skill-edit").performClick()
        tag("skill-detail").assertIsDisplayed()
        assertEquals(listOf("设计", "UI", "通用"), model.workspace.skills.single { it.id == installed.id }.tags)
        tag("skill-more-menu").performClick()
        tag("edit-skill").performClick()
        tag("skill-tags-input").performScrollTo().performTextReplacement(" 设计， UI, 通用，UI, 测试, 跨平台业务验收, 界面回归自动化 " )
        Espresso.closeSoftKeyboard()
        shot("editor-zh-dark")
        tag("save-skill-edit").performClick()
        ready { model.workspace.skills.single { it.id == installed.id }.tags == listOf("设计", "UI", "通用", "测试", "跨平台业务验收", "界面回归自动化") }
        tag("edit-skill-form").assertDoesNotExist()
        tag("skill-tags").assertIsDisplayed()
        compose.onNodeWithText("测试").assertIsDisplayed()
        compose.onNodeWithText("界面回归自动化").assertIsDisplayed()
        shot("wrapped-tags-zh-dark")
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.light) }
        shot("en-light")
        tag("skill-more-menu").performClick()
        tag("edit-skill").performClick()
        // In the split layout selecting another item discards the current edit draft.
        if (tag("personal-skill-skill-1").isDisplayed()) {
            tag("skill-tags-input").performScrollTo().performTextReplacement("discard-me")
            Espresso.closeSoftKeyboard()
            tag("personal-skill-skill-1").performClick()
        } else {
            tag("cancel-skill-edit").performClick()
            compose.onNodeWithContentDescription("Back").performClick()
            tag("personal-skill-skill-1").performClick()
        }
        tag("edit-skill-form").assertDoesNotExist()
        tag("skill-detail").assertIsDisplayed()
        tag("skill-tags").assertDoesNotExist()
        compose.onNodeWithText("交付检查清单").assertDoesNotExist()
        shot("untagged-en-light")
    }
}
