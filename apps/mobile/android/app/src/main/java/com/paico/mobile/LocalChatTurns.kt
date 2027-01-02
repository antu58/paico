package com.paico.mobile

import com.google.gson.JsonObject
import java.time.Instant

internal fun mergeQueuedText(text: String, draft: String) = when {
    text.isEmpty() -> draft
    draft.isEmpty() -> text
    else -> "$text\n$draft"
}

// Keep external edits away from a live IME composition until it commits.
internal class QueueRestores(private val restore: (Selection, String) -> Unit) {
    private val composing = mutableMapOf<Selection, MutableList<String>>()
    fun begin(target: Selection) { composing.getOrPut(target) { mutableListOf() } }
    fun end(target: Selection) { composing.remove(target)?.forEach { restore(target, it) } }
    fun accept(target: Selection, text: String) {
        if (text.isNotEmpty()) composing[target]?.add(text) ?: restore(target, text)
    }
    fun forget(id: String) { composing.keys.removeAll { it.conversation == id } }
    fun clear() = composing.clear()
}

// Pin the original version, but never keep a copy of text that might be revoked.
internal data class ReplyTarget(val id: String, val question: Boolean, val item: Boolean, val version: Long?) {
    val valid get() = id.isNotBlank() && if (item) question && version != null && version > 0 else version == null
    fun source(row: Conversation) = row.messages.firstOrNull { it.id == id && it.replyTarget == this }
}

internal val Message.isQuestion get() = replyKind == "question" && question_card?.kind != "workspace-action"
internal val Message.pendingAnswer get() = isQuestion && card_status == null
internal fun List<Message>.withReceipt(message: Message): List<Message> {
    val answered = message.quote?.takeIf { it.answered && message.role == "user" } ?: return this + message
    return map { if (it.id == answered.message_id && it.pendingAnswer) it.copy(card_status = "confirmed") else it } + message
}

internal val Message.draftQuoteText: String?
    get() = transcriptText ?: attachments.firstOrNull { !it.deleting && validUploadName(it.filename) }?.filename
        ?: localFiles.firstOrNull { validUploadName(it.name) }?.name

internal val Message.replyTarget: ReplyTarget?
    get() {
        if (question_card?.kind == "workspace-action" || id.isBlank() || !isSettled || (!pendingAnswer && replyKind != "message")) return null
        val item = pendingAnswer && question_card?.kind == "item-decision"
        return ReplyTarget(id, pendingAnswer, item, if (item) question_card?.version else null)
    }

/** Only this immutable request owns the submitted text and references until admission. */
internal data class LocalSend(
    val account: String,
    val target: Selection,
    val text: String,
    val slots: List<AttachmentDraft>,
    val execute: Boolean,
    val agent: Agent?,
    val interrupt: Boolean,
    val first: NewSessionDraft?,
    val revision: Long?,
    val key: String = first?.clientMessageId ?: newDraftSessionId(),
    val createdAt: String = Instant.now().toString(),
    val failure: Failure? = null,
    val reply: ReplyTarget? = null,
    val explicitQueue: Boolean = false,
    val canvas: CanvasSession? = null,
    val observedTurn: String? = null
) {
    enum class Failure { Offline, HostOffline, Unconfirmed, Rejected }
    val failed get() = failure != null
    val id get() = target.conversation
    val attachments = slots.mapNotNull { it.attachment }
    val files = slots.mapNotNull { it.deviceFile }
    val bubble = Message("user", text, "local-$key", clientMessageId = key, attachments = attachments,
        localFiles = files, createdAt = createdAt)

    // A broad SSE projection must never settle a frozen edit. Only a 202 or exact lookup may admit it.
    fun matches(row: Conversation) = canvas == null && row.id == id && row.botId == target.bot &&
        row.messages.any { it.role == "user" && it.clientMessageId == key && it.quote?.message_id == reply?.id }

    fun admit(message: Message?): Boolean {
        val state = canvas ?: return true
        return message != null && state.accepted(this, state.receipts(this, message) ?: return false)
    }

    suspend fun post(repo: Repository): JsonObject {
        val lazy = first?.shellCreated == false
        if (first?.shellCreated == true && !first.shellReady) repo.createConversation(target.bot, id)
        return repo.chatDelivery(target.bot, text, if (lazy) "" else id, execute, agent, attachments.map { it.id },
            interrupt, newSessionId = id.takeIf { lazy }, clientMessageId = key, localFiles = files, reply = reply, explicitQueue = explicitQueue,
            canvas = canvas?.let { checkNotNull(it.retry(this)) }.orEmpty(), observedTurn = observedTurn)
    }

    val submission get() = SubmittedDraft(id, text, revision)
}

internal data class LocalChatTurns(val rows: List<LocalSend> = emptyList()) {
    fun owns(turn: LocalSend) = rows.any { it === turn }
    fun has(id: String) = rows.any { it.id == id }
    fun sending(id: String) = rows.any { it.id == id && !it.failed }
    fun visible(account: String, row: Conversation) = rows.filter {
        it.account == account && it.id == row.id && it.target.bot == row.botId && !it.matches(row)
    }
    fun observe(account: String, sessions: List<Conversation>) =
        copy(rows = rows.filterNot { turn ->
            turn.account != account || sessions.any(turn::matches)
        })
    fun begin(turn: LocalSend) = copy(rows = rows + turn)
    fun finish(turn: LocalSend) = copy(rows = rows.filterNot { it === turn })
    fun fail(turn: LocalSend, reason: LocalSend.Failure = LocalSend.Failure.Unconfirmed) =
        copy(rows = rows.map { if (it === turn) it.copy(failure = reason) else it })
    fun discard(key: String) = copy(rows = rows.filterNot {
        (it.key == key && it.failed).also { discard -> if (discard) it.canvas?.discard(it) }
    })
    fun retry(key: String): Pair<LocalChatTurns, LocalSend>? {
        val failed = rows.find { it.key == key && it.failed } ?: return null
        if (sending(failed.id)) return null
        val retry = failed.copy(failure = null)
        return copy(rows = rows.map { if (it === failed) retry else it }) to retry
    }
}

internal val ApiFailure.chatCode: String
    get() = body.str("code").ifBlank {
        body.str("error").takeIf { it in setOf("bad_gateway", "identity_unavailable", "protection_state_unavailable",
            "rate_limit_exceeded", "concurrency_limit_exceeded", "duplicate_request_limit_exceeded",
            "request_body_too_large", "insufficient_scope", "unauthorized", "invalid_access_token",
            "invalid_request_path", "workload_principal_not_supported") }.orEmpty()
    }

internal fun uncertainAdmission(error: Exception): Boolean = when (error) {
    is SessionExpired, is IllegalArgumentException -> false
    is ApiFailure -> error.status !in 400..499 || error.status in setOf(408, 429, 499)
    else -> true
}
