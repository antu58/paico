package com.paico.mobile

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.ViewModelProvider
import androidx.test.espresso.Espresso
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

@RunWith(AndroidJUnit4::class)
class RecommendedSkillsUiTest {
    @get:Rule(order = 0) val storage = TemporaryStorageRule()
    @get:Rule(order = 1) val compose = createAndroidComposeRule<MainActivity>()

    @Test fun sameNameSkillCanBeAddedInChineseLight() = verifySameName(Language.zh, Appearance.light)
    @Test fun sameNameSkillCanBeAddedInEnglishDark() = verifySameName(Language.en, Appearance.dark)

    private fun verifySameName(language: Language, appearance: Appearance) {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val english = language == Language.en
        val preview = PreviewEndpoint(english)
        val (item, ownId) = runBlocking {
            val repo = Repository(preview, "preview")
            val recommendation = repo.recommendedSkills().first()
            recommendation to repo.saveSkill(Skill("", recommendation.name, content = "# Independent skill"), null)
        }
        compose.runOnIdle {
            model.changeLanguage(language)
            model.changeAppearance(appearance)
            model.enterPreview(preview)
        }
        fun ready(check: () -> Boolean) = compose.waitUntil(10_000) { !model.busy && check() }
        ready { model.preview }
        compose.runOnIdle { model.page = Page.Skills }
        compose.onNodeWithContentDescription(if (english) "Add Skills" else "添加技能").performClick()
        ready { model.recommendedSkills?.size == 6 }
        assertEquals(if (english) "PaiCo Design Style" else "PaiCo设计风格", item.name)
        compose.onNode(hasText(item.name) and hasAnyAncestor(hasTestTag("recommended-skill-${item.id}")),
            useUnmergedTree = true).assertIsDisplayed()
        val add = compose.onNodeWithTag("install-${item.id}")
        val added = compose.onNodeWithTag("installed-${item.id}")
        add.assertIsDisplayed().assertIsEnabled()
        // A fresh workspace sync must not misidentify the same-name skill.
        compose.runOnIdle { model.refresh() }
        ready { model.workspace.userSkills.any { it.id == ownId } }
        add.assertIsDisplayed().assertIsEnabled()
        added.assertDoesNotExist()
        captureUxScreenshot("skills-collision-${appearance.name}-available")
        add.performClick()
        ready { model.workspace.userSkills.any { it.recommendedSkillId == item.id } }
        assertEquals(2, model.workspace.userSkills.count { it.name == item.name })
        added.assertIsDisplayed()
        add.assertDoesNotExist()
        captureUxScreenshot("skills-collision-${appearance.name}-added")
    }

    @Test fun catalogCopyDeleteReinstallAndUserMemberSkills() {
        assertEquals(EXPECTED_UI_TEST_APP_ID, InstrumentationRegistry.getInstrumentation().targetContext.packageName)
        val model = ViewModelProvider(compose.activity)[AppModel::class.java]
        compose.waitUntil(10_000) { !model.loading && !model.busy }
        val preview = PreviewEndpoint(true)
        // Exercise an empty personal library even if an older gateway sends all nine legacy rows.
        runBlocking {
            val repo = Repository(preview, "test")
            repo.load().userSkills.forEach { repo.deleteSkill(it.id, true) }
        }
        val legacy = listOf("project-bootstrap", "project-management", "group-management", "development",
            "design", "product", "quality-assurance", "operations", "growth")
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.endsWith("/install")) delay(900)
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") result.asJsonObject.apply {
                    legacy.forEach { slug ->
                        getAsJsonArray("skills").add(json("id" to "system-$slug", "name" to slug, "builtin" to true))
                        getAsJsonArray("bots").first().asJsonObject.getAsJsonArray("skill_ids").add("system-$slug")
                    }
                }
                return result
            }
        }
        compose.runOnIdle {
            model.changeLanguage(Language.en); model.changeAppearance(Appearance.light)
            model.enterPreview(fixture)
        }
        fun ready(check: () -> Boolean = { true }) = compose.waitUntil(10_000) { !model.busy && check() }
        fun tag(value: String) = compose.onNodeWithTag(value)
        fun shot(scene: String) { compose.waitForIdle(); captureUxScreenshot("skills-$scene") }
        fun openCatalog() {
            compose.onNodeWithContentDescription("Add Skills").performClick()
            ready { model.recommendedSkills?.size == 6 }
            tag("add-skill-dialog").assertIsDisplayed()
            tag("skill-tab-0").assertIsSelected()
        }
        ready { model.preview }
        compose.runOnIdle { model.page = Page.Skills }
        assertTrue(model.workspace.skills.isEmpty())
        legacy.forEach { compose.onNodeWithText(it).assertDoesNotExist() }
        compose.onNodeWithText("No skills").assertIsDisplayed()
        compose.onNodeWithContentDescription("Add Skills").performClick()
        ready { model.recommendedSkills?.size == 6 }
        tag("skill-tab-0").assertIsSelected()
        for ((language, appearance) in listOf(Language.en to Appearance.light, Language.en to Appearance.dark,
            Language.zh to Appearance.dark, Language.zh to Appearance.light)) {
            compose.runOnIdle { model.changeLanguage(language); model.changeAppearance(appearance) }
            compose.onNodeWithText(if (language == Language.en) "Recommended" else "平台推荐").assertIsDisplayed()
            shot("catalog-${language.name}-${appearance.name}")
        }
        compose.runOnIdle { model.changeLanguage(Language.en); model.changeAppearance(Appearance.dark) }
        val search = tag("recommended-skill-search")
        search.performTextReplacement("no such skill")
        compose.onNodeWithText("No matching skills").assertIsDisplayed()
        search.performTextReplacement("设计") // Tag-only match against English catalog metadata.
        tag("recommended-skill-paico-design").assertIsDisplayed()
        tag("recommended-skill-okf-generate").assertDoesNotExist()
        search.performTextReplacement("paico-design")
        tag("recommended-skill-paico-design").assertIsDisplayed()
        tag("recommended-skill-okf-generate").assertDoesNotExist()
        Espresso.closeSoftKeyboard()
        tag("preview-paico-design").performClick()
        ready { model.recommendedSkills?.single { it.id == "paico-design" }?.content != null }
        tag("recommended-content-paico-design").assertIsDisplayed()
        compose.onNodeWithText("references/DESIGN.md").performScrollTo().assertIsDisplayed()
        tag("skill-references").assertIsDisplayed()
        shot("preview-en-dark")
        tag("install-paico-design").performClick()
        tag("installing-paico-design").assertIsDisplayed()
        ready { model.workspace.skills.size == 1 && model.recommendedSkills?.single { it.id == "paico-design" }?.installed == true }
        val first = model.workspace.skills.single()
        assertFalse(first.builtin)
        assertTrue(first.content.isNotBlank())
        assertEquals(2, first.references.size)
        tag("installed-paico-design").assertIsDisplayed()
        tag("install-paico-design").assertDoesNotExist()
        shot("added-en-dark")
        tag("close-skill-dialog").performClick()
        tag("personal-skill-${first.id}").performClick()
        tag("skill-more-menu").assertIsEnabled()
        tag("skill-markdown").assertIsDisplayed()
        shot("personal-detail-en-dark")
        tag("skill-more-menu").performClick()
        tag("edit-skill").performClick()
        compose.onNodeWithText("Name").assertIsDisplayed()
        compose.onNodeWithText("Skill content").assertExists()
        compose.onNodeWithText("Name").performTextReplacement("My design copy")
        Espresso.closeSoftKeyboard()
        compose.onNodeWithText("Save").performClick()
        ready { model.workspace.skills.single().name == "My design copy" }
        assertEquals("recommended:paico-design", model.workspace.skills.single().source_ref)
        assertTrue(model.recommendedSkills!!.single { it.id == "paico-design" }.installed)
        tag("skill-more-menu").performClick()
        tag("delete-skill").performClick()
        compose.onNodeWithText("Confirm").performClick()
        ready { model.workspace.skills.isEmpty() }
        assertFalse(model.recommendedSkills!!.single { it.id == "paico-design" }.installed)
        openCatalog()
        tag("install-paico-design").assertIsEnabled().performClick()
        ready { model.workspace.skills.size == 1 }
        assertNotEquals(first.id, model.workspace.skills.single().id)
        tag("installed-paico-design").assertIsDisplayed()
        tag("skill-tab-1").performClick()
        tag("custom-skill-form").assertIsDisplayed()
        shot("custom-en-dark")
        compose.onNodeWithText("Name").performTextInput("project-bootstrap")
        compose.onNodeWithText("Import method: Manual / file").performScrollTo().performClick()
        compose.onNodeWithText("Link").performClick()
        compose.onNodeWithText("Link URL").performTextInput("not-https")
        tag("create-custom-skill").assertIsNotEnabled()
        Espresso.closeSoftKeyboard()
        compose.onNodeWithText("Import method: Link").performClick()
        compose.onNodeWithText("Manual / file").performClick()
        compose.onNodeWithText("Skill content").performScrollTo().performTextInput("# Personal project helper")
        Espresso.closeSoftKeyboard()
        tag("create-custom-skill").assertIsEnabled().performClick()
        ready { model.workspace.skills.any { it.name == "project-bootstrap" } }
        tag("add-skill-dialog").assertDoesNotExist()
        val personal = model.workspace.skills.single { it.name == "project-bootstrap" }
        compose.runOnIdle { model.page = Page.Bots; model.openChat("secretary", "") }
        ready { model.selection.bot == "secretary" }
        compose.openChatMemberDetails()
        compose.onNodeWithText("Info").performClick()
        legacy.forEach { compose.onNodeWithText(it).assertDoesNotExist() }
        tag("add-member-skills").performScrollTo().performClick()
        legacy.forEach { tag("mount-skill-system-$it").assertDoesNotExist() }
        val row = tag("mount-skill-${personal.id}")
        row.assertIsOff().assertIsEnabled().performClick()
        shot("member-picker-en-dark")
        compose.onNodeWithText("Save").performClick()
        ready { personal.id in model.workspace.secretary!!.skills }
        tag("add-member-skills").performScrollTo().performClick()
        row.assertIsOn().assertIsEnabled().performClick()
        compose.onNodeWithText("Save").performClick()
        ready { model.workspace.secretary!!.skills.isEmpty() }
        assertTrue(model.workspace.skills.none { it.builtin })
        // Also render Chinese catalog metadata and the custom form, not only localized UI labels.
        compose.runOnIdle {
            model.changeLanguage(Language.zh)
            model.changeAppearance(Appearance.light)
            model.enterPreview(PreviewEndpoint(false))
        }
        ready { model.preview }
        compose.runOnIdle { model.page = Page.Skills }
        compose.onNodeWithContentDescription("添加技能").performClick()
        ready { model.recommendedSkills?.size == 6 }
        compose.onNodeWithText("PaiCo设计风格").assertIsDisplayed()
        shot("catalog-zh-light")
        compose.runOnIdle { model.changeAppearance(Appearance.dark) }
        shot("catalog-zh-dark")
        tag("recommended-skill-list").performScrollToNode(hasTestTag("recommended-skill-flow-closure-audit"))
        tag("recommended-skill-flow-closure-audit").assertIsDisplayed()
        shot("catalog-zh-bottom-dark")
        tag("skill-tab-1").performClick()
        shot("custom-zh-dark")
        compose.runOnIdle { model.changeAppearance(Appearance.light) }
        shot("custom-zh-light")
    }
}
