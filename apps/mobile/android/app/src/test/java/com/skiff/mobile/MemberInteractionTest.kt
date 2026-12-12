package com.skiff.mobile

import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class MemberInteractionTest {
    private val now = Instant.parse("2026-12-07T00:00:00Z")
    private val sessions = listOf(
        Conversation(id = "a-1", botId = "a", lastMessageAt = now.toString()),
        Conversation(id = "b-1", botId = "b", lastMessageAt = now.minusSeconds(90_000).toString(), hasUnread = true),
        Conversation(id = "old-1", botId = "old", lastMessageAt = now.minusSeconds(86_401).toString()))

    private fun click(id: String, expanded: List<String>, new: (String) -> Unit) =
        clickMember(id, visibleConversations(sessions.filter { it.botId == id }, now), expanded, new)

    @Test fun visibleSessionsOnlyToggleTheirOwnMemberWithoutOpeningConversation() {
        val opened = mutableListOf<String>()
        var expanded = click("a", emptyList(), { opened.add(it) })
        assertEquals(listOf("a"), expanded)
        expanded = click("b", expanded, { opened.add(it) })
        assertEquals(listOf("a", "b"), expanded)
        expanded = click("a", expanded, { opened.add(it) })
        assertEquals(listOf("b"), expanded)
        expanded = click("b", expanded, { opened.add(it) })
        assertTrue(expanded.isEmpty())
        assertTrue(opened.isEmpty())
    }

    @Test fun emptyOrHistoryOnlyMembersOpenNewConversationWithoutCollapsingOthers() {
        val opened = mutableListOf<String>()
        val expanded = listOf("a", "b")
        assertEquals(expanded, click("empty", expanded, { opened.add(it) }))
        assertEquals(expanded, click("old", expanded, { opened.add(it) }))
        assertEquals(listOf("empty", "old"), opened)
        assertTrue(visibleConversations(sessions.filter { it.botId == "old" }, now).isEmpty())
    }

    @Test fun memberIndicatorAndFoldCountOnlyReflectVisibleShortcuts() {
        assertEquals(MemberIndicator.NewChat, memberIndicator(emptyList(), false))
        assertEquals(MemberIndicator.NewChat, memberIndicator(emptyList(), true))
        assertEquals(MemberIndicator.NewChat, memberIndicator(visibleConversations(sessions.filter { it.botId == "old" }, now), false))
        val visible = visibleConversations(sessions.filter { it.botId == "a" }, now)
        assertEquals(MemberIndicator.Collapsed, memberIndicator(visible, false))
        assertEquals(MemberIndicator.Expanded, memberIndicator(visible, true))
        assertNull(memberFoldCount(emptyList(), false))
        assertNull(memberFoldCount(emptyList(), true))
        assertNull(memberFoldCount(visible, true))
        assertEquals(1, memberFoldCount(visible, false))
        assertEquals(2, memberFoldCount(visible + sessions[1], false))
    }

    @Test fun hiddenShelfAndDraftOnlyPaiHasNoFoldCount() {
        val read = sessions.first()
        val hidden = SessionShelf().hide(read)
        val (_, draft) = NewSessionDrafts().getOrCreate(SessionDraftKey("scope", read.botId))
        assertEquals(MemberIndicator.NewChat, memberIndicator(hidden.visible(sessions, read.botId, now), true))
        assertNull(memberFoldCount(hidden.visible(sessions, read.botId, now), false))
        assertFalse(hidden.visible(sessions, read.botId, now).any { it.id == draft.draftSessionId })
    }

    @Test fun expandedRowsDistinguishCompletedUnreadAndReadWithoutChangingPriority() {
        val read = sessions.first()
        val running = read.copy(id = "running", status = "running", needsYou = true, unreadCount = 2)
        val needs = read.copy(id = "needs", needsYou = true, hasUnread = true)
        val unread = read.copy(id = "unread", unreadCount = 1)
        val unreadFlag = read.copy(id = "unread-flag", hasUnread = true)
        val empty = read.copy(id = "empty", title = "", messages = emptyList())
        val book = SessionBook(listOf(read, running, needs, unread, unreadFlag, empty))
        fun state(s: Conversation) = sidebarRingState(s, Workspace())
        val rows = visibleConversations(book.sessions, now)
        assertEquals(mapOf(
            "a-1" to SessionRingState.CompletedRead,
            "running" to SessionRingState.NeedsYou,
            "needs" to SessionRingState.NeedsYou,
            "unread" to SessionRingState.CompletedUnread,
            "unread-flag" to SessionRingState.CompletedUnread,
            "empty" to SessionRingState.CompletedRead
        ), rows.associate { it.id to state(it) })
        assertEquals(SessionRingState.CompletedRead, state(book.read(unread.id).sessions.single { it.id == unread.id }))
        assertEquals(SessionRingState.CompletedRead, state(book.read(unreadFlag.id).sessions.single { it.id == unreadFlag.id }))
        assertEquals(SessionRingState.NeedsYou, state(book.read(needs.id).sessions.single { it.id == needs.id }))
        assertEquals(SessionRingState.NeedsYou, state(book.read(running.id).sessions.single { it.id == running.id }))
    }

    @Test fun repeatedNewActionsReuseOneMemoryDraftPerAccountAndMember() {
        val key = SessionDraftKey("account-1", "empty")
        val (initial, first) = NewSessionDrafts().getOrCreate(key)
        val typed = first.edit("unsent")
        val pending = initial.put(typed.copy(submitting = true))
        val (same, repeated) = pending.getOrCreate(key)
        assertEquals(pending, same)
        assertEquals(first.draftSessionId, repeated.draftSessionId)
        assertEquals("unsent", repeated.text)
        assertTrue(repeated.submitting)
        assertEquals(typed.clientMessageId, repeated.clientMessageId)
        assertTrue(repeated.draftSessionId.matches(Regex("[0-9a-f]{32}")))
        val (other, different) = same.getOrCreate(SessionDraftKey("account-1", "another"))
        assertNotEquals(first.draftSessionId, different.draftSessionId)
        assertEquals(repeated, other.find(first.selection))
        assertEquals(1, other.retain("account-1", setOf("another")).entries.size)
        assertTrue(other.retain("account-2", setOf("empty", "another")).entries.isEmpty())
        assertTrue(NewSessionDrafts().entries.isEmpty())
        assertEquals(MemberIndicator.NewChat, memberIndicator(emptyList(), true))
    }


    @Test fun delayedPromotionConsumesOnlyTextThatWasActuallyAccepted() {
        val draft = NewSessionDraft(SessionDraftKey("account", "bot")).edit(" first ")
            .copy(submittedText = "first", submitting = false)
        val accepted = draft.render().copy(messages = listOf(Message("user", "first", "accepted")))
        assertEquals("", draft.textAfterPromotion(accepted))
        assertEquals("next text", draft.edit("next text").textAfterPromotion(accepted))
        assertEquals(" first ", draft.textAfterPromotion(draft.render()))
    }
}
