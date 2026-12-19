package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class RecommendedSkillsTest {
    @Test fun catalogDetailInstallEditDeleteAndReinstallUseSeparateUserCopies() = runBlocking {
        val preview = PreviewEndpoint(true)
        val calls = mutableListOf<Pair<String, String>>()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                calls += method to path
                return preview.request(path, method, body)
            }
        }
        val repository = Repository(fixture, "preview")
        val catalog = repository.recommendedSkills()
        assertEquals(setOf("paico-design", "okf-generate", "okf-consume", "okf-audit", "ui-auto-test", "flow-closure-audit"),
            catalog.map { it.slug }.toSet())
        assertTrue(catalog.all { !it.installed && it.content == null })
        val selected = catalog.single { it.slug == "paico-design" }
        assertEquals("PaiCo Design Style", selected.name)
        assertTrue(selected.matches(" paico-design "))
        assertTrue(selected.matches("THEMES"))
        assertFalse(selected.matches("missing"))
        val detail = repository.recommendedSkill(selected.id)
        assertTrue(detail.content!!.startsWith("# ${selected.name}\n"))
        assertEquals(2, detail.referenceCount)
        assertEquals(listOf("references/DESIGN.md", "references/cross-platform-craft.md"), detail.references.map { it.path })
        val saved = repository.installRecommendedSkill(selected.id)
        assertFalse(saved.builtin)
        assertEquals(selected.id, saved.recommendedSkillId)
        assertEquals(detail.references, saved.references)
        assertEquals("recommended:paico-design", saved.source_ref)
        val personal = repository.load().skills.single { it.id == saved.id }
        assertEquals(detail.content, personal.content)
        assertEquals(saved.id, repository.recommendedSkill(selected.id).installedSkillId)
        assertTrue(selected.reconcile(listOf(personal)).installed)
        repository.saveSkill(personal.copy(name = "My design", content = "# My own version"), personal)
        val edited = repository.load().skills.single { it.id == saved.id }
        assertEquals("# My own version", edited.content)
        assertEquals(personal.references, edited.references)
        assertEquals(selected.id, edited.recommendedSkillId)
        assertEquals(saved.id, repository.installRecommendedSkill(selected.id).id)
        assertEquals(1, repository.load().skills.count { it.recommendedSkillId == selected.id })
        assertEquals(detail.content, repository.recommendedSkill(selected.id).content)
        repository.deleteSkill(saved.id)
        assertFalse(repository.recommendedSkill(selected.id).installed)
        assertFalse(detail.reconcile(emptyList()).installed)
        assertFalse(selected.reconcile(listOf(personal)).reconcile(emptyList(), setOf(personal.id)).installed)
        val replacement = repository.installRecommendedSkill(selected.id)
        assertNotEquals(saved.id, replacement.id)
        assertEquals("GET" to "/api/v1/recommended-skills", calls.first())
        assertTrue(("GET" to "/api/v1/recommended-skills/${selected.id}") in calls)
        assertEquals(3, calls.count { it == ("POST" to "/api/v1/recommended-skills/${selected.id}/install") })
    }

    @Test fun installedStateUsesImmutableIdOrServerFlagOnly() {
        val recommendation = RecommendedSkill("rec-123", "paico-design", "PaiCo Design Style")
        val unrelated = Skill("own", recommendation.name, source_ref = "recommended:${recommendation.slug}")
        assertFalse(recommendation.reconcile(listOf(unrelated)).installed)
        assertFalse(recommendation.copy(installedSkillId = unrelated.id).reconcile(listOf(unrelated)).installed)
        val personal = Skill.from(json("id" to "personal", "name" to "Renamed",
            "recommended_skill_id" to recommendation.id))
        assertEquals(recommendation.id, personal.recommendedSkillId)
        assertEquals(recommendation.id, gson.toJsonTree(personal).asJsonObject.str("recommended_skill_id"))
        assertFalse(recommendation.reconcile(listOf(personal.copy(builtin = true))).installed)
        assertEquals("personal", recommendation.reconcile(listOf(unrelated, personal)).installedSkillId)
        val serverInstalled = recommendation.copy(installed = true, installedSkillId = "personal")
        assertTrue(serverInstalled.reconcile(emptyList()).installed)
        assertTrue(serverInstalled.reconcile(listOf(unrelated), setOf("another-copy")).installed)
        assertFalse(serverInstalled.reconcile(listOf(unrelated), setOf("personal")).installed)
    }

    @Test fun sameNamePersonalSkillDoesNotBlockPreviewInstallation() = runBlocking {
        val repository = Repository(PreviewEndpoint(true), "preview")
        val item = repository.recommendedSkills().first()
        val ownId = repository.saveSkill(Skill("", item.name, content = "# My independent skill"), null)
        // General skill writes must not claim the platform's immutable provenance.
        repository.save("skills", ownId, json("recommended_skill_id" to item.id))
        assertNull(repository.load().skills.single { it.id == ownId }.recommendedSkillId)
        assertFalse(repository.recommendedSkill(item.id).installed)
        assertFalse(repository.recommendedSkills().single { it.id == item.id }.installed)
        val first = repository.installRecommendedSkill(item.id)
        val retry = repository.installRecommendedSkill(item.id)
        assertNotEquals(ownId, first.id)
        assertEquals(first.id, retry.id)
        assertEquals(item.id, retry.recommendedSkillId)
        assertEquals(setOf(ownId, first.id), repository.load().userSkills.filter { it.name == item.name }.map { it.id }.toSet())
        repository.deleteSkill(first.id)
        assertFalse(repository.recommendedSkill(item.id).installed)
        assertNotEquals(first.id, repository.installRecommendedSkill(item.id).id)
    }

    @Test fun customCreationSendsEitherManualBodyOrHttpsSource() = runBlocking {
        val preview = PreviewEndpoint(true)
        val writes = mutableListOf<JsonObject>()
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                if (path == "/api/v1/skills" && method == "POST") writes += requireNotNull(body)
                return preview.request(path, method, body)
            }
        }
        val repository = Repository(fixture, "preview")
        val manual = repository.saveSkill(Skill("", "Manual", content = "# My skill"), null)
        val source = "https://example.test/SKILL.md"
        val external = repository.saveSkill(Skill("", "Imported", source_ref = source), null)
        assertEquals("# My skill", writes[0].str("content"))
        assertFalse(writes[0].has("source_ref"))
        assertEquals(source, writes[1].str("source_ref"))
        assertFalse(writes[1].has("content"))
        assertEquals("# My skill", repository.load().skills.single { it.id == manual }.content)
        assertEquals(source, repository.load().skills.single { it.id == external }.source_ref)
    }

    @Test fun snapshotFiltersLegacyBuiltinAndOptionalReferenceFieldsAreSafe() = runBlocking {
        val preview = PreviewEndpoint(true)
        val fixture = object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val result = preview.request(path, method, body)
                if (path.substringBefore('?') == "/api/v1/workspace") result.asJsonObject.apply {
                    getAsJsonArray("skills").add(json("id" to "legacy", "name" to "project-bootstrap", "builtin" to true))
                    getAsJsonArray("bots").first().asJsonObject.getAsJsonArray("skill_ids").add("legacy")
                }
                return result
            }
        }
        val workspace = Repository(fixture, "preview").load()
        assertTrue(workspace.skills.none { it.builtin || it.id == "legacy" })
        assertTrue(workspace.bots.none { "legacy" in it.skills })
        assertTrue(searchMemberSkills(listOf(Skill("legacy", "project-bootstrap", builtin = true)), "").isEmpty())
        val old = Skill.from(json("id" to "old", "name" to "Old", "content" to "# Old"))
        assertNull(old.recommendedSkillId)
        assertEquals(0, old.referenceCount)
        assertTrue(old.references.isEmpty())
        val nullable = Skill.from(json("id" to "null", "name" to "Null", "references" to null, "reference_count" to null))
        assertEquals(0, nullable.referenceCount)
        assertTrue(nullable.references.isEmpty())
        assertNull(Skill.from(json("id" to "null", "name" to "Null", "recommended_skill_id" to null)).recommendedSkillId)
        assertEquals(1, Skill.from(json("id" to "new", "name" to "New",
            "references" to listOf(json("path" to "reference.md")))).referenceCount)
    }
}
