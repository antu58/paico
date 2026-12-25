package com.paico.mobile

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class SessionTabsTest {
    private val now = Instant.parse("2026-12-07T12:00:00Z")
    private val a = Selection("a", "a-1")
    private val b = Selection("b", "b-1")
    private val c = Selection("a", "a-2")
    private fun Selection.session() = Conversation(id = conversation, botId = bot, lastMessageAt = now.minusSeconds(60).toString())

    private fun SessionShelf.tabs(rows: List<Conversation>, current: Selection) =
        visible(rows, current.bot, current = current).asTabs(current)

    @Test fun sortKeysFollowTimestampChangesAndKeepStableTies() {
        val row = a.session().copy(lastMessageAt = "2026-01-01T00:00:00Z")
        val rows = listOf(row.copy(id = "broken", lastMessageAt = "bad"),
            row.copy(id = "b", lastMessageAt = "2026-01-01T09:00:00+09:00"),
            row.copy(id = "z", lastMessageAt = "2026-01-01T00:00:00.001Z"), row.copy(id = "a"))
        assertEquals(listOf("z", "a", "b", "broken"), visibleConversations(rows).map { it.id })
    }

    @Test fun defaultTabsEqualOnlyCurrentBotShortcutsIncludingAllUrgentStates() {
        val old = c.session().copy(lastMessageAt = now.minusSeconds(72 * 3600).toString())
        val sessions = listOf(a.session(), b.session(), old,
            old.copy(id = "unread", unreadCount = 1), old.copy(id = "attention", needsYou = true),
            old.copy(id = "running", status = "running"))
        val shelf = SessionShelf()
        val tabs = shelf.tabs(sessions, a)
        assertEquals(shelf.visible(sessions, "a").map { it.id }, tabs.entries.map { it.conversation })
        assertEquals(setOf("a-1", "unread", "attention", "running"), tabs.entries.map { it.conversation }.toSet())
        assertEquals(a, tabs.active)
        assertEquals(listOf(b), shelf.tabs(sessions, b).entries)
    }

    @Test fun closingAndHistoryReopeningShareOneInMemoryShelf() {
        val session = a.session()
        val archived = c.session().copy(lastMessageAt = now.minusSeconds(72 * 3600).toString())
        val sessions = listOf(session, archived, b.session())
        val initial = SessionShelf()
        val hidden = initial.hide(session)
        assertEquals(listOf(archived), hidden.visible(sessions, "a"))
        assertEquals(listOf(c), hidden.tabs(sessions, a).entries)
        assertTrue(hidden.reconcile(sessions).hidden.contains(session.id))
        assertEquals(listOf(session, archived), SessionShelf().visible(sessions, "a"))
        val reopened = hidden.reopen(archived).reopen(session)
        assertEquals(listOf(a, c), reopened.tabs(sessions, c).entries)
        assertEquals(c, reopened.tabs(sessions, c).active)
        assertEquals(listOf(b), reopened.tabs(sessions, b).entries)
        assertEquals(SessionShelf(), reopened.reconcile(emptyList()))
    }

    @Test fun oldHistoryFillsOnlyVacantSlotsAfterPriorityAndDrafts() {
        val history = (1..6).map { Conversation("h$it", "a", lastMessageAt = now.minusSeconds(it * 90_000L).toString()) }
        val priority = listOf(Conversation("n", "a", needsYou = true), Conversation("u", "a", unreadCount = 1)) +
            (1..3).map { Conversation("r$it", "a", status = "running") }
        val shelf = SessionShelf()
        for (count in listOf(0, 2, 4, 5)) {
            val rows = history.reversed() + priority.take(count)
            val expected = priority.take(count) + history.take((4 - count).coerceAtLeast(0))
            assertEquals(expected, shelf.visible(rows, "a"))
            assertEquals(expected.map { it.id }, shelf.tabs(rows, a).entries.map { it.conversation })
        }
        assertEquals(history.first(), defaultConversation(history.reversed()))
        assertEquals(listOf("h6", "h1", "h2"), shelf.visible(history, "a", setOf("h6"), 1).map { it.id })
        assertEquals(6, shelf.visible(history + priority, "a", setOf("h6", "u")).size)
    }

    @Test fun activeHistorySurvivesFullShortlistUntilClosed() {
        val urgent = (1..5).map { Conversation("r$it", "a", status = "running") }
        val sessions = urgent + a.session()
        val tabs = SessionShelf().tabs(sessions, a)
        assertEquals(a, tabs.active)
        assertEquals(a, tabs.entries.last())
        assertEquals(6, tabs.entries.size)
        val switched = SessionShelf().reopen(a.session()).tabs(sessions, Selection("a", "r1"))
        assertTrue(a in switched.entries)
        assertNull(SessionShelf().hide(a.session()).tabs(sessions, a).active)
        assertNull(SessionShelf().tabs(urgent, a).active)
    }

    @Test fun onlyTextOrAttachmentsSurviveLeavingTheComposer() {
        val draft = NewSessionDraft(SessionDraftKey("account", "a"))
        for (blank in listOf("", " \n\t", "\u3000")) {
            assertFalse(draft.edit(blank).hasContent(false))
            assertTrue(draft.edit(blank).discardOnLeave(false))
            assertTrue(draft.edit(blank).hasContent(true))
            assertFalse(draft.edit(blank).discardOnLeave(true))
        }
        val typed = draft.edit(" 字 ")
        assertTrue(typed.hasContent(false))
        assertFalse(typed.discardOnLeave(false))
        assertFalse(typed.edit("").hasContent(false))
        assertTrue(typed.edit("").discardOnLeave(false))
    }

    @Test fun returningToMainOnlyChangesTheNextCloseTarget() {
        val tabs = TopicTabs().visit(null, listOf("1","2","3")).visit("2", null).visit(null, null)
        val third = tabs.visit("3", null)
        assertEquals(tabs.open, third.open)
        assertNull(third.close("3").history.last())
        assertEquals(listOf("1", "2"), third.close("3").open)
    }

    @Test fun closeAndDeleteConfirmationsProtectIndependentStates() {
        val plain = a.session()
        assertFalse(plain.needsCloseConfirmation)
        assertFalse(plain.needsDeleteConfirmation)
        for (protected in listOf(plain.copy(status = "running"), plain.copy(needsYou = true),
            plain.copy(unreadCount = 1))) {
            assertTrue(protected.needsCloseConfirmation)
            assertTrue(protected.needsDeleteConfirmation)
        }
        val attachment = Attachment("a", "notes.txt", "text/plain", 4, "file", "")
        for (attached in listOf(plain.copy(messages = listOf(Message("user", "Already read"))),
            plain.copy(preview = "Earlier reply"), plain.copy(activeTurnId = "turn"),
            plain.copy(messages = listOf(Message("user", "Note", attachment_count = 1))),
            plain.copy(draft_attachments = listOf(attachment)))) {
            assertFalse(attached.needsCloseConfirmation)
            assertTrue(attached.needsDeleteConfirmation)
        }
    }

    @Test fun fourRingStatesUseCorrectPrioritySweepAndThemeColors() {
        for (needs in listOf(false, true)) for (unread in listOf(false, true)) {
            assertEquals(if (needs) SessionRingState.NeedsYou else SessionRingState.Running, sessionRingState("running", needs, unread))
        }
        for (status in listOf("idle", "completed", "done", "succeeded")) {
            for (unread in listOf(false, true)) {
                assertEquals(SessionRingState.NeedsYou, sessionRingState(status, true, unread))
            }
            assertEquals(SessionRingState.CompletedUnread, sessionRingState(status, false, true))
            assertEquals(SessionRingState.CompletedRead, sessionRingState(status, false, false))
        }
        assertEquals(260f, SessionRingState.Running.sweep, 0f)
        assertEquals(270f, SessionRingState.NeedsYou.sweep, 0f)
        assertEquals(360f, SessionRingState.CompletedUnread.sweep, 0f)
        assertEquals(SessionRingState.CompletedUnread.sweep, SessionRingState.CompletedRead.sweep, 0f)
        for (palette in listOf(LinearDark, LinearLight)) {
            val orange = SessionRingState.Running.color(palette)
            val red = SessionRingState.NeedsYou.color(palette)
            val green = SessionRingState.CompletedUnread.color(palette)
            val gray = SessionRingState.CompletedRead.color(palette)
            assertEquals(if (palette.dark) Color(0xFFFFBF37) else Color(0xFFFFA000), orange)
            assertNotEquals(palette.runningInk, orange)
            assertNotEquals(palette.warning, orange)
            assertTrue(red.red > red.green && red.red > red.blue)
            assertTrue(green.green > green.red && green.green > green.blue)
            assertEquals(green, palette.unreadDot)
            assertNotEquals(green, gray)
            assertTrue(maxOf(gray.red, gray.green, gray.blue) - minOf(gray.red, gray.green, gray.blue) < 0.04f)
            for (background in listOf(palette.canvas, palette.navigation, palette.panel, palette.selected)) {
                val luminances = listOf(gray.luminance(), background.luminance()).sorted()
                assertTrue("Read ring must remain distinguishable from its background",
                    (luminances[1] + 0.05f) / (luminances[0] + 0.05f) >= 3f)
            }
        }
    }

    @Test fun ringLabelsDistinguishReadAndUnreadInBothLanguages() {
        assertEquals(listOf("Running", "Needs you", "Completed, unread", "Completed, read"),
            SessionRingState.entries.map { it.label(english = true) })
        assertEquals(listOf("进行中", "需要你", "已完成，未读", "已完成，已读"),
            SessionRingState.entries.map { it.label(english = false) })
    }

    @Test fun ordinaryDraftResumesByAccountAndPaiWithoutReusingDelegationOrLosingText() {
        val key = SessionDraftKey("account", "a")
        val draft = NewSessionDraft(key, text = "  unsent\ntext  ")
        val delegation = NewSessionDraft(key.copy(delegationId = "independent"))
        val (drafts, other) = NewSessionDrafts().put(draft).put(delegation).getOrCreate(key.copy(botId = "b"))
        assertEquals(draft, drafts.ordinary("account", "a"))
        val tabs = SessionTabs(listOf(a), a).includingPending(draft.selection)
        assertEquals(listOf(a, draft.selection), tabs.entries)
        assertEquals(a, tabs.active)
        assertEquals(tabs, tabs.includingPending(draft.selection))
        assertEquals(other, drafts.ordinary("account", "b"))
        assertEquals(draft, drafts.getOrCreate(key).second)
        assertNull(drafts.ordinary("other-account", "a"))
        assertNull(drafts.remove(draft).ordinary("account", "a"))
        assertEquals(delegation, drafts.remove(draft).find(delegation.selection))
    }

    @Test fun temporaryTabIsActiveOnlyAndDoesNotTouchShelfOrBook() {
        val (memory, draft) = NewSessionDrafts().getOrCreate(SessionDraftKey("account", a.bot))
        val sessions = listOf(a.session(), c.session(), b.session())
        val shelf = SessionShelf()
        val tabs = shelf.tabs(sessions, draft.selection).withActiveDraft(draft.render(), draft.selection)
        assertEquals(listOf(a, c, draft.selection), tabs.entries)
        assertEquals(draft.selection, tabs.active)
        assertEquals(listOf(a, c), shelf.tabs(sessions, a).withActiveDraft(draft.render(), a).entries)
        assertEquals(listOf(b), shelf.tabs(sessions, b).withActiveDraft(draft.render(), b).entries)
        assertEquals(setOf(a.conversation, c.conversation), shelf.visible(sessions, a.bot).map { it.id }.toSet())
        assertFalse(SessionBook(sessions).sessions.any { it.id == draft.draftSessionId })
        assertNull(memory.remove(draft).find(draft.selection))
    }

    @Test fun sidebarUsesServerAttentionEvenWithStaleCollaborations() {
        val read = a.session()
        val unread = c.session().copy(unreadCount = 1)
        val run = read.copy(id = "running", activeTurnId = "turn")
        val waiting = read.copy(id = "waiting")
        val collaboration = BotCollaboration("order", "Review", "waiting_user", "a", waiting.id, "remote")
        val workspace = Workspace(collaborations = listOf(collaboration))
        val rows = listOf(read, unread, run, waiting)
        val shelf = SessionShelf()
        val visible = shelf.visible(rows, "a")
        assertEquals(mapOf(read.id to SessionRingState.CompletedRead, unread.id to SessionRingState.CompletedUnread,
            run.id to SessionRingState.Running, waiting.id to SessionRingState.CompletedRead),
            visible.associate { it.id to sidebarRingState(it, workspace) })
        assertEquals(listOf(read.id, unread.id, run.id).toSet(),
            shelf.hide(waiting).visible(rows, "a").map { it.id }.toSet())
        assertEquals(SessionRingState.NeedsYou, sidebarRingState(waiting.copy(activeTurnId = "turn", unreadCount = 1, needsYou = true), workspace))
        assertEquals(SessionRingState.Running, sidebarRingState(run.copy(unreadCount = 1), Workspace()))
        assertEquals(SessionRingState.Running, sidebarRingState(read, Workspace(workers = listOf(Worker("w", "a", "", "queued", "", "", session_id = read.id)))))
        assertEquals(SessionRingState.CompletedRead, sessionRingState(waiting.status, waiting.needsYou, waiting.unread))
        assertEquals(SessionRingState.Running, sidebarRingState(waiting,
            workspace.copy(collaborations = listOf(collaboration.copy(status = "queued")))))
        assertEquals(SessionRingState.CompletedUnread, sidebarRingState(waiting.copy(unreadCount = 1),
            workspace.copy(collaborations = listOf(collaboration.copy(status = "completed")))))
    }

}
