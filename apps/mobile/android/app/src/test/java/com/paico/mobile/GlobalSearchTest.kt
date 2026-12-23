package com.paico.mobile

import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.font.FontWeight
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class GlobalSearchTest {
    @Test fun queryLengthAndEncodingUseCodePointsAndLiteralTerms() {
        assertTrue(SearchOptions("　" + "😀".repeat(200) + "\u0085").valid)
        assertFalse(SearchOptions("😀".repeat(201)).valid)
        assertFalse(SearchOptions("　\u0085 ").valid)
        assertFalse(SearchOptions("a\u0000b").valid)
        assertFalse(SearchOptions("\uD800").valid)
        assertEquals(listOf("飞书", "12小时", "Search"), SearchOptions(" 飞书　12小时\u0085Search ").terms)
        val default = SearchOptions(" %_..&😀 ").path()
        assertTrue(default.startsWith("/search?q=%25_%2E%2E%26%F0%9F%98%80&scope=all&limit=20"))
        assertFalse(default.contains("bot_id"))
        assertFalse(default.contains("connector_kind"))
        val filtered = SearchOptions("x", SearchScope.Sessions, "bot-2", "feishu", 50).path()
        assertEquals("/search?q=x&scope=sessions&limit=50&bot_id=bot-2&connector_kind=feishu", filtered)
    }

    @Test fun highlightingDoesNotSplitEmojiAndBadRangesFallBackToPlainText() {
        val text = "😀飞书 12小时"
        val style = SpanStyle(fontWeight = FontWeight.Bold)
        val result = searchAnnotated(text, listOf(SearchRange(1, 3), SearchRange(4, 8)), style)
        assertEquals(text, result.text)
        assertEquals(listOf(2 to 4, 5 to 9), result.spanStyles.map { it.start to it.end })
        for (ranges in listOf(listOf(SearchRange(-1, 2)), listOf(SearchRange(3, 9)), listOf(SearchRange(2, 2)),
            listOf(SearchRange(1, 3), SearchRange(2, 4)), listOf(SearchRange(4, 5), SearchRange(0, 1)))) {
            val fallback = searchAnnotated("<b>😀</b>", ranges + SearchRange(100, 101), style)
            assertEquals("<b>😀</b>", fallback.text)
            assertTrue(fallback.spanStyles.isEmpty())
        }
        assertTrue(searchAnnotated(text, listOf(SearchRange(1, 9)), style).spanStyles.isEmpty())
        val malformed = SearchResponse.from(json("messages" to listOf(json("message_id" to "x", "snippet" to text,
            "highlights" to listOf(json("start" to 1.2, "end" to 3)))))).messages.single()
        assertTrue(searchAnnotated(text, malformed.ranges, style).spanStyles.isEmpty())
    }

    @Test fun previewUnicodeAndAndScopeCountsAndFiltersMatchContract() = runBlocking {
        val preview = PreviewEndpoint(true)
        val repo = Repository(preview, "test@preview")
        val all = repo.search(SearchOptions(" 搜索 sEaRcH "))
        assertEquals(3, all.count(SearchScope.Messages))
        assertEquals(2, all.count(SearchScope.Sessions))
        assertEquals(2, all.count(SearchScope.Tasks))
        assertEquals(7, all.count(SearchScope.All))
        val historic = all.messages.single { it.id == "m-search-history" }
        assertEquals(listOf(SearchRange(2, 4), SearchRange(5, 11)), historic.ranges)
        val limited = repo.search(SearchOptions("搜索 SEARCH", limit = 1))
        assertEquals(all.counts, limited.counts)
        assertTrue(limited.hasMore.values.all { it })
        assertEquals(1, limited.sessions.size)
        val bot = repo.search(SearchOptions("搜索 SEARCH", botId = "bot-2", connector = "manual"))
        assertEquals(listOf("m-search-history"), bot.messages.map { it.id })
        assertEquals(listOf("s-search-history"), bot.sessions.map { it.id })
        assertTrue(bot.tasks.isEmpty())
        assertEquals(setOf("task-preview-release", "task-preview-history"), repo.search(SearchOptions("搜索 SEARCH", botId = "bot-1")).tasks.map { it.id }.toSet())
        val closed = repo.search(SearchOptions("搜索 SEARCH", SearchScope.Messages, connector = "feishu"))
        assertTrue(closed.messages.any { it.id == "m-search-feishu" && it.closedAt.isNotBlank() })
        assertEquals(0, closed.count(SearchScope.Tasks))
        assertTrue(closed.sessions.isEmpty())
        assertTrue(repo.search(SearchOptions("搜索 Missing")).hits(SearchScope.All).isEmpty())
        assertTrue(repo.search(SearchOptions("%_")).messages.isEmpty())
        for (hit in all.tasks) {
            assertEquals("description", hit.matchedField)
            assertEquals(listOf(SearchRange(2, 4), SearchRange(5, 11)), hit.ranges)
        }
        assertEquals("code", repo.search(SearchOptions("T-001 release", SearchScope.Tasks)).tasks.single().matchedField)
        assertEquals("done", repo.search(SearchOptions("t-005", connector = "wechat")).tasks.single().status)
        for (query in listOf("T-5", "T-0005", "T-0050", "T-123456789012345678901234567890"))
            assertTrue(repo.search(SearchOptions(query)).tasks.isEmpty())
        val session = repo.memberSessions("bot-2").single { it.id == historic.sessionId }
        assertFalse(session.latest.isAfter(java.time.Instant.now().minusSeconds(24*3600)))
        assertTrue(repo.conversationMessages(session.id).any { it.id == historic.id })
        repo.deleteConversation(session.id)
        assertTrue(repo.search(SearchOptions("搜索 SEARCH")).messages.none { it.id == historic.id })
        assertTrue(repo.memberSessions("bot-2").none { it.id == historic.sessionId })
    }

    @Test fun excerptClipsRangesAroundLongAndOverlappingLiteralMatches() {
        val text = "😀".repeat(180) + "Ababa" + "😀".repeat(180)
        val (snippet, ranges) = searchExcerpt(text, listOf("aba", "bab"))
        assertTrue(snippet.startsWith("…") && snippet.endsWith("…"))
        assertEquals(160, snippet.codePointCount(0, snippet.length))
        assertEquals(1, ranges.size)
        val range = ranges.single()
        assertEquals("Ababa", snippet.substring(snippet.offsetByCodePoints(0, range.start), snippet.offsetByCodePoints(0, range.end)))
    }

    @Test fun unusedShellAndUnsentComposerTextNeverAppearInSearch() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "test")
        val (_, draft) = NewSessionDrafts().getOrCreate(SessionDraftKey("account", "secretary"))
        val typed = draft.edit("unique draft phrase xyz")
        repo.createConversation("secretary", typed.draftSessionId)
        assertTrue(repo.search(SearchOptions(typed.text)).hits(SearchScope.All).isEmpty())
        assertTrue(repo.memberSessions("secretary").isEmpty())
        val real = newDraftSessionId()
        repo.chatDelivery("secretary", typed.text, "", newSessionId = real,
            clientMessageId = typed.clientMessageId)
        assertTrue(repo.search(SearchOptions("unique draft phrase")).hits(SearchScope.All).isNotEmpty())
    }

}
