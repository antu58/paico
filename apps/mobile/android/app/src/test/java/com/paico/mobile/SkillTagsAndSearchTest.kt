package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class SkillTagsAndSearchTest {
    @Test fun parsesEnglishAndChineseCommasAndKeepsFirstOccurrence() {
        assertEquals(listOf("设计", "UI", "通用"), parseSkillTags(" 设计， UI, 设计 , , 通用，，UI "))
        assertEquals(listOf("UI", "ui"), parseSkillTags("UI,ui"))
        assertTrue(parseSkillTags(" ,， , \t").isEmpty())
    }

    @Test fun parsesTagsFromOptionalSkillMetadata() {
        val skill = Skill.from(json("id" to "1", "name" to "Design", "tags" to listOf("设计", "UI")))
        assertEquals(listOf("设计", "UI"), skill.tags)
        assertEquals(skill.tags, gson.toJsonTree(skill).asJsonObject.strings("tags"))
        assertTrue(Skill.from(json("id" to "1", "name" to "Design")).tags.isEmpty())
        assertTrue(Skill.from(json("tags" to null)).tags.isEmpty())
        assertTrue(Skill.from(json("tags" to emptyList<String>())).tags.isEmpty())
    }

    @Test fun allSkillSearchesMatchNameDescriptionAndTagsIgnoringCase() {
        val personal = Skill("1", "Design", "Delivery check", tags = listOf("UI", "设计"))
        val recommended = RecommendedSkill("2", "design-guide", personal.name, personal.description,
            tags = personal.tags, recommendedRoles = listOf("unrelated-role"))
        for (query in listOf(" design " , "DELIVERY", "ui", "设计", " ")) {
            assertTrue(personal.matches(query))
            assertTrue(recommended.matches(query))
            assertEquals(listOf(personal), searchMemberSkills(listOf(personal, personal.copy(id = "internal", builtin = true)), query))
        }
        assertFalse(personal.matches("missing"))
        assertFalse(recommended.matches("unrelated-role"))
        assertTrue(searchMemberSkills(listOf(personal), "missing").isEmpty())
    }

    @Test fun savesAndClearsTagsWithoutChangingSkillContent() = runBlocking {
        val preview = PreviewEndpoint(true)
        val writes = mutableListOf<JsonObject>()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path.startsWith("/api/v1/skills") && method in setOf("POST", "PATCH")) writes += requireNotNull(body)
                return preview.request(path, method, body)
            }
        }
        val repository = Repository(fixture, "preview")
        val tags = parseSkillTags(" UI，设计, UI " )
        val id = repository.saveSkill(Skill("", "Manual", content = "# Notes", tags = tags), null)
        val saved = repository.load().skills.single { it.id == id }
        assertEquals(tags, writes.single().strings("tags"))
        assertEquals(tags, saved.tags)
        repository.saveSkill(saved.copy(tags = emptyList()), saved)
        val edited = repository.load().skills.single { it.id == id }
        assertTrue(writes.last().has("tags"))
        assertTrue(writes.last().strings("tags").isEmpty())
        assertFalse(writes.last().has("content"))
        assertEquals(saved.content, edited.content)
        assertEquals(saved.version, edited.version)
        assertTrue(edited.tags.isEmpty())
    }

    @Test fun defaultTagsAndInstalledCopiesMatchServerSeeds() = runBlocking {
        val expected = mapOf(
            "paico-design" to listOf("设计", "UI", "通用"),
            "okf-generate" to listOf("文档", "开发", "通用"),
            "okf-consume" to listOf("文档", "通用"),
            "okf-audit" to listOf("文档", "审查", "开发"),
            "ui-auto-test" to listOf("测试", "自动化", "UI"),
            "flow-closure-audit" to listOf("测试", "审查", "通用")
        )
        for (english in listOf(true, false)) {
            val repo = Repository(PreviewEndpoint(english), "preview")
            val catalog = repo.recommendedSkills()
            assertEquals(expected, catalog.associate { it.slug to it.tags })
            for (item in catalog) {
                assertEquals(item.tags, repo.recommendedSkill(item.id).tags)
                val installed = repo.installRecommendedSkill(item.id)
                assertEquals(item.tags, installed.tags)
                assertEquals(item.tags, repo.load().skills.single { it.id == installed.id }.tags)
            }
        }
    }

    @Test fun installedReferenceContentIsReadOnlyAndLimitedToManifest() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val installed = repo.installRecommendedSkill("paico-design")
        val path = installed.references.first().path
        val content = repo.skillReferenceContent(installed.id, path)
        assertEquals(path, content.path)
        assertFalse(content.binary)
        assertTrue(content.content.isNotBlank())
        assertEquals(404, (runCatching { repo.skillReferenceContent(installed.id, "references/missing.md") }.exceptionOrNull() as ApiFailure).status)
        assertEquals(400, (runCatching { repo.skillReferenceContent(installed.id, "../missing.md") }.exceptionOrNull() as ApiFailure).status)
        repo.deleteSkill(installed.id)
        assertEquals(404, (runCatching { repo.skillReferenceContent(installed.id, path) }.exceptionOrNull() as ApiFailure).status)
    }
}
