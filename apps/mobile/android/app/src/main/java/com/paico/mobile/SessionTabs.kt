package com.paico.mobile

import androidx.compose.ui.graphics.Color

/** The recent page seeds a Pai once. Main is pinned, represented by null in visit history. */
internal data class TopicTabs(
    val open: List<String> = emptyList(),
    val history: List<String?> = emptyList(),
    private val closedBeforeLoad: Set<String>? = emptySet()
) {
    fun seed(recent: List<String>): TopicTabs {
        val closed = closedBeforeLoad ?: return this
        return copy(open = (recent.take(4).filterNot { it in closed } + open).distinct(), closedBeforeLoad = null)
    }

    fun visit(id: String?, recent: List<String>?): TopicTabs {
        val tabs = if (recent == null) this else seed(recent)
        return tabs.copy(open = if (id == null || id in tabs.open) tabs.open else tabs.open + id,
            history = history.filterNot { it == id } + id)
    }

    fun close(id: String) = if (id !in open) this else copy(
        open = open - id, history = history - id, closedBeforeLoad = closedBeforeLoad?.plus(id)
    )

    fun retain(ids: Set<String>) = copy(open = open.filter { it in ids }, history = history.filter { it == null || it in ids })
}

internal data class SessionTabs(val entries: List<Selection> = emptyList(), val active: Selection? = null) {
    fun includingPending(pending: Selection?) =
        if (pending != null && pending !in entries) copy(entries = entries + pending) else this
}

internal data class SessionShelf(
    val hidden: Set<String> = emptySet(),
    val reopened: Set<String> = emptySet()
) {
    fun hide(session: Conversation) = copy(hidden = hidden + session.id, reopened = reopened - session.id)
    fun reopen(session: Conversation) = copy(hidden = hidden - session.id, reopened = reopened + session.id)
    fun reconcile(sessions: List<Conversation>): SessionShelf {
        val ids = sessions.map { it.id }.toSet()
        return SessionShelf(hidden.intersect(ids), reopened.intersect(ids))
    }
    fun listCandidates(sessions: List<Conversation>) = sessions.filter {
        it.id !in hidden && (it.closedAt.isEmpty() || it.id in reopened)
    }
    fun visible(
        sessions: List<Conversation>, bot: String, draftIds: Set<String> = emptySet(), reservedDrafts: Int = 0,
        current: Selection? = null
    ): List<Conversation> {
        val candidates = listCandidates(sessions.filter { it.botId == bot })
        val rows = visibleConversations(candidates, draftIds, reservedDrafts)
        // History and search may open a session beyond the four ordinary shortcuts.
        if (current?.bot != bot) return rows
        return rows + candidates.filter { (it.id == current.conversation || it.id in reopened) && it !in rows }
            .sortedWith(conversationOrder)
    }
}

internal fun List<Conversation>.asTabs(selection: Selection): SessionTabs {
    val entries = map { Selection(it.botId, it.id) }
    return SessionTabs(entries, selection.takeIf { it in entries })
}

/** Unused conversations are scoped to this ViewModel, never a session projection. */
internal data class SessionDraftKey(val accountScope: String, val botId: String, val delegationId: String = "")

internal data class NewSessionDraft(
    val key: SessionDraftKey,
    val draftSessionId: String = newDraftSessionId(),
    val text: String = "",
    val submitting: Boolean = false,
    val clientMessageId: String = newDraftSessionId(),
    val shellCreated: Boolean = false,
    val shellReady: Boolean = false,
    val preparingAttachments: Boolean = false
) {
    val selection get() = Selection(key.botId, draftSessionId)
    fun hasContent(hasAttachments: Boolean) = text.isNotBlank() || hasAttachments
    fun discardOnLeave(hasAttachments: Boolean) = !submitting && !hasContent(hasAttachments)
    // A render-only value, never inserted into SessionBook or Workspace.
    fun render() = Conversation(id = draftSessionId, botId = key.botId, updatedAt = "")
    fun edit(value: String) = if (value == text) this else copy(text = value, clientMessageId = newDraftSessionId())
}

internal fun newDraftSessionId(): String = java.util.UUID.randomUUID().toString().replace("-", "").lowercase()

internal data class NewSessionDrafts(val entries: Map<SessionDraftKey, NewSessionDraft> = emptyMap()) {
    fun ordinary(accountScope: String, bot: String) = entries[SessionDraftKey(accountScope, bot)]
    fun getOrCreate(key: SessionDraftKey): Pair<NewSessionDrafts, NewSessionDraft> {
        entries[key]?.let { return this to it }
        val draft = NewSessionDraft(key)
        return put(draft) to draft
    }
    fun put(draft: NewSessionDraft) = copy(entries = entries + (draft.key to draft))
    fun find(selection: Selection): NewSessionDraft? = entries.values.firstOrNull { it.selection == selection }
    fun remove(draft: NewSessionDraft) = if (entries[draft.key]?.draftSessionId == draft.draftSessionId)
        copy(entries = entries - draft.key) else this
    fun retain(accountScope: String, bots: Set<String>) =
        copy(entries = entries.filterKeys { it.accountScope == accountScope && it.botId in bots })
}

internal fun SessionTabs.withActiveDraft(draft: Conversation?, selection: Selection): SessionTabs =
    if (draft?.id == selection.conversation && draft.botId == selection.bot && selection !in entries)
        SessionTabs(entries + selection, selection) else this

/** Ring priority is independent of list ordering and selection. */
internal enum class SessionRingState(val sweep: Float, private val zh: String, private val en: String) {
    Running(260f, "进行中", "Running"),
    NeedsYou(270f, "需要你", "Needs you"),
    CompletedUnread(360f, "已完成，未读", "Completed, unread"),
    CompletedRead(360f, "已完成，已读", "Completed, read");

    fun label(english: Boolean, unread: Boolean = false) = when {
        this == Running && unread -> if (english) "Running, unread" else "进行中，未读"
        english -> en
        else -> zh
    }

    fun color(palette: LinearPalette): Color = when (this) {
        Running -> palette.running
        NeedsYou -> palette.danger
        CompletedUnread -> palette.success
        CompletedRead -> palette.completedRead
    }
}

internal fun sessionRingState(status: String, needsYou: Boolean, unread: Boolean): SessionRingState = when {
    needsYou -> SessionRingState.NeedsYou
    status == "running" -> SessionRingState.Running
    unread -> SessionRingState.CompletedUnread
    else -> SessionRingState.CompletedRead
}

internal fun Conversation.ringState(): SessionRingState {
    val running = !activeTurnId.isNullOrBlank() || (runtimeActivity?.running ?: (status == "running"))
    return sessionRingState(if (running) "running" else "idle", needsYou, unread)
}

internal fun sidebarRingState(session: Conversation, workspace: Workspace): SessionRingState {
    val state = session.ringState()
    // The server already counted related work. A later worker list may be older.
    if (session.runtimeActivity != null || state == SessionRingState.NeedsYou || state == SessionRingState.Running) return state
    val active = workspace.collaborations.any { it.affectsSession(session.id) && it.status in setOf("queued", "running") } ||
        session.workerRows(workspace.workers.associateBy { it.id }).values.any { it.canCancel }
    return if (active) SessionRingState.Running else state
}

internal data class ComposerFocusRequest(val target: Selection, val token: Long)
