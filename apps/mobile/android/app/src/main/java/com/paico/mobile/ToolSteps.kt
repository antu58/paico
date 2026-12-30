package com.paico.mobile

import com.google.gson.JsonElement

data class ToolStep(val id: String, val label: String, val label_en: String, val status: String)

// Only retain the public display fields. Never forward arbitrary tool data to the row or the cache.
internal fun parseToolSteps(raw: JsonElement): List<ToolStep>? {
    if (!raw.isJsonArray || raw.asJsonArray.size() !in 1..12) return null
    val ids = mutableSetOf<String>()
    return raw.asJsonArray.mapIndexed { index, item ->
        if (!item.isJsonObject) return null
        val row = item.asJsonObject
        fun field(name: String, limit: Int) = row[name]?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }
            ?.asString?.takeIf { it.length <= limit && it.isNotBlank() && it.none(Char::isISOControl) }
        val id = field("id", 128)?.takeIf(ids::add) ?: return null
        val status = row.str("status")
        when (status) {
            "running" -> if (index != raw.asJsonArray.size() - 1) return null
            "succeeded", "failed", "canceled" -> Unit
            else -> return null
        }
        ToolStep(id, field("label", 16) ?: return null, field("label_en", 48) ?: return null, status)
    }
}
