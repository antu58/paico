package com.skiff.mobile

import com.google.gson.JsonObject
import com.google.gson.annotations.SerializedName

internal fun parseSkillTags(raw: String): List<String> =
    raw.split(',', '，').map(String::trim).filter(String::isNotEmpty).distinct()

internal fun matchesSkillSearch(query: String, name: String, description: String, tags: List<String>): Boolean {
    val term = query.trim()
    return term.isEmpty() || (listOf(name, description) + tags).any { it.contains(term, ignoreCase = true) }
}

data class SkillReference(
    val path: String,
    val size: Long = 0,
    @SerializedName("content_hash") val contentHash: String = ""
) {
    companion object {
        fun from(row: JsonObject) = SkillReference(row.str("path"), row.str("size").toLongOrNull() ?: 0,
            row.str("content_hash", row.str("contentHash")))
    }
}

data class SkillReferenceContent(val path: String, val content: String, val binary: Boolean = false) {
    companion object {
        fun from(row: JsonObject) = SkillReferenceContent(row.str("path"), row.str("content"), row.str("binary") == "true")
    }
}

data class RecommendedSkill(
    val id: String,
    val slug: String,
    val name: String,
    val description: String = "",
    val scope: String = "both",
    val tags: List<String> = emptyList(),
    @SerializedName("recommended_roles") val recommendedRoles: List<String> = emptyList(),
    @SerializedName("content_hash") val contentHash: String = "",
    @SerializedName("reference_count") val referenceCount: Int = 0,
    val references: List<SkillReference> = emptyList(),
    // List responses intentionally omit the body. Load it on demand for preview.
    val content: String? = null,
    val installed: Boolean = false,
    @SerializedName("installed_skill_id") val installedSkillId: String? = null
) {
    companion object {
        fun from(row: JsonObject): RecommendedSkill {
            val references = row.rows("references").map(SkillReference::from)
            return RecommendedSkill(row.str("id"), row.str("slug"), row.str("name"), row.str("description"),
                row.str("scope", "both"), row.strings("tags"),
                if (row.has("recommended_roles")) row.strings("recommended_roles") else row.strings("recommendedRoles"),
                row.str("content_hash", row.str("contentHash")),
                row.str("reference_count", row.str("referenceCount")).toIntOrNull() ?: references.size,
                references, row.get("content")?.takeUnless { it.isJsonNull }?.asString,
                row.str("installed") == "true", row.str("installed_skill_id", row.str("installedSkillId")).ifBlank { null })
        }
    }

    fun matches(query: String): Boolean {
        val term = query.trim()
        return matchesSkillSearch(term, name, description, tags) || slug.contains(term, ignoreCase = true)
    }

    fun reconcile(skills: List<Skill>, removedSkillIds: Set<String> = emptySet()): RecommendedSkill {
        val installedCopy = skills.firstOrNull { !it.builtin && it.recommendedSkillId == id }
        if (installedCopy != null) return copy(installed = true, installedSkillId = installedCopy.id)
        // Keep the server's installed flag unless a subsequent workspace sync
        // confirms that its previously known personal copy was deleted.
        if (installedSkillId != null && installedSkillId in removedSkillIds)
            return copy(installed = false, installedSkillId = null)
        return this
    }
}
