package com.paico.mobile

import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import com.google.gson.JsonObject

internal enum class SearchScope(val wire: String) {
    All("all"), Messages("messages"), Sessions("sessions"), Projects("projects");
    val groups get() = if (this == All) entries.drop(1) else listOf(this)
}

internal val searchChannels = listOf("manual", "feishu", "wechat", "webhook")

internal data class SearchOptions(val query: String, val scope: SearchScope = SearchScope.All,
                                  val botId: String? = null, val connector: String? = null, val limit: Int = 20) {
    val normalized get() = query.trim(::searchWhitespace)
    val valid get() = normalized.isNotEmpty() && normalized.codePointCount(0, normalized.length) <= 200 &&
        normalized.codePoints().noneMatch { it == 0 || it in 0xD800..0xDFFF }
    val terms get() = normalized.split(Regex("[\\t\\n\\x0B\\f\\r \\u0085\\u00A0\\u1680\\u2000-\\u200A\\u2028\\u2029\\u202F\\u205F\\u3000]+")).filter(String::isNotEmpty)
    fun path(): String {
        require(valid && limit in 1..50)
        require(connector == null || connector in searchChannels)
        return buildString {
            append("/search?q=").append(enc(normalized).replace(".", "%2E")).append("&scope=").append(scope.wire).append("&limit=").append(limit)
            botId?.takeIf(String::isNotBlank)?.let { append("&bot_id=").append(enc(it)) }
            connector?.let { append("&connector_kind=").append(enc(it)) }
        }
    }
}

private fun searchWhitespace(c: Char) = c in '\t'..'\r' || c in '\u2000'..'\u200A' ||
    c in listOf(' ', '\u0085', '\u00A0', '\u1680', '\u2028', '\u2029', '\u202F', '\u205F', '\u3000')

internal data class SearchRange(val start: Int, val end: Int)
private fun JsonObject.searchRanges(): List<SearchRange> {
    val values = get("highlights")?.takeIf { it.isJsonArray }?.asJsonArray ?: return emptyList()
    return values.map { value ->
        val row = value.takeIf { it.isJsonObject }?.asJsonObject
        fun index(key: String) = row?.get(key)?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isNumber }
            ?.asString?.toIntOrNull() ?: -1
        SearchRange(index("start"), index("end"))
    }
}

/** All server ranges are rune offsets. One invalid/overlapping range discards styling for this whole string. */
internal fun searchAnnotated(text: String, ranges: List<SearchRange>, style: SpanStyle): AnnotatedString {
    val count = text.codePointCount(0, text.length)
    var previousEnd = 0
    for (range in ranges) {
        if (range.start < previousEnd || range.end <= range.start || range.end > count) return AnnotatedString(text)
        previousEnd = range.end
    }
    return buildAnnotatedString {
        append(text)
        ranges.forEach { range ->
            addStyle(style, text.offsetByCodePoints(0, range.start), text.offsetByCodePoints(0, range.end))
        }
    }
}

internal sealed interface SearchHit {
    val stableId: String
    val ranges: List<SearchRange>
    data class MessageHit(val id: String, val sessionId: String, val sessionTitle: String, val botId: String,
                          val botName: String, val role: String, val connector: String, val closedAt: String,
                          val snippet: String, override val ranges: List<SearchRange>, val createdAt: String) : SearchHit {
        override val stableId get() = "message-$id"
    }
    data class SessionHit(val id: String, val title: String, val botId: String, val botName: String,
                          val connector: String, val closedAt: String, val preview: String, val lastMessageAt: String,
                          override val ranges: List<SearchRange>) : SearchHit {
        override val stableId get() = "session-$id"
    }
    data class ProjectHit(val kind: String, val id: String, val code: String, val name: String,
                          val description: String, val matchedField: String, val snippet: String,
                          override val ranges: List<SearchRange>, val updatedAt: String) : SearchHit {
        override val stableId get() = "$kind-$id"
        val taskCode: String? get() = snippet.substringBefore(' ').takeIf {
            kind == "project" && matchedField == "task_code" && taskCodePattern.matches(it)
        }
    }
}

internal data class SearchResponse(val messages: List<SearchHit.MessageHit>, val sessions: List<SearchHit.SessionHit>,
                                   val projects: List<SearchHit.ProjectHit>, val counts: Map<String, Int>,
                                   val hasMore: Map<String, Boolean>) {
    fun hits(scope: SearchScope): List<SearchHit> = when (scope) {
        SearchScope.Messages -> messages
        SearchScope.Sessions -> sessions
        SearchScope.Projects -> projects
        SearchScope.All -> messages + sessions + projects
    }
    fun count(scope: SearchScope) = scope.groups.sumOf { counts[it.wire] ?: 0 }
    companion object {
        fun from(row: JsonObject) = SearchResponse(
            row.rows("messages").map { with(it) { SearchHit.MessageHit(str("message_id"), str("session_id"), str("session_title"),
                str("bot_id"), str("bot_name"), str("role"), str("connector_kind"), str("closed_at"), str("snippet"),
                searchRanges(), str("created_at")) } },
            row.rows("sessions").map { with(it) { SearchHit.SessionHit(str("session_id"), str("title"), str("bot_id"),
                str("bot_name"), str("connector_kind"), str("closed_at"), str("last_message_preview"), str("last_message_at"),
                searchRanges()) } },
            row.rows("projects").map { with(it) { SearchHit.ProjectHit(str("kind"), str("id"), str("code"), str("name"),
                str("description"), str("matched_field"), str("snippet"), searchRanges(), str("updated_at")) } },
            SearchScope.All.groups.associate { it.wire to (row.obj("counts")?.str(it.wire)?.toIntOrNull() ?: 0) },
            SearchScope.All.groups.associate { it.wire to (row.obj("has_more")?.str(it.wire) == "true") })
    }
}

internal data class SearchMessageTarget(val sessionId: String, val messageId: String, val sequence: Long)

/** Preview uses the same literal, case-insensitive AND and code-point excerpt rules as the service. */
internal fun searchFold(text: String) = buildString {
    text.replace("[已脱敏]", "\u0000".repeat(5)).codePoints().forEach { appendCodePoint(Character.toLowerCase(it)) }
}
internal fun searchMatches(text: String, terms: List<String>) = terms.all { it in searchFold(text) }
internal fun searchExcerpt(text: String, terms: List<String>, truncate: Boolean = true): Pair<String, List<SearchRange>> {
    val points = text.codePoints().toArray()
    val folded = searchFold(text).codePoints().toArray()
    val allRanges = mutableListOf<SearchRange>()
    for (term in terms) {
        val needle = term.codePoints().toArray()
        for (i in 0..(folded.size - needle.size)) {
            if (needle.indices.all { folded[i + it] == needle[it] }) allRanges += SearchRange(i, i + needle.size)
        }
    }
    var start = 0
    var end = points.size
    if (truncate && points.size > 160) {
        val first = allRanges.minWithOrNull(compareBy<SearchRange> { it.start }.thenByDescending { it.end })
        val width = first?.let { it.end - it.start } ?: 0
        start = ((first?.start ?: 0) - (158 - width).coerceIn(0, 48)).coerceIn(0, points.size - 158)
        end = start + 158
    }
    val prefix = if (start > 0) "…" else ""
    val suffix = if (end < points.size) "…" else ""
    val ranges = mutableListOf<SearchRange>()
    allRanges.sortedWith(compareBy<SearchRange> { it.start }.thenBy { it.end })
        .filter { it.start < end && it.end > start }.forEach { range ->
            val clipped = SearchRange(maxOf(range.start, start) - start + prefix.length, minOf(range.end, end) - start + prefix.length)
            val previous = ranges.lastOrNull()
            if (previous != null && clipped.start < previous.end)
                ranges[ranges.lastIndex] = previous.copy(end = maxOf(previous.end, clipped.end))
            else ranges += clipped
        }
    return (prefix + String(points, start, end - start) + suffix) to ranges
}
