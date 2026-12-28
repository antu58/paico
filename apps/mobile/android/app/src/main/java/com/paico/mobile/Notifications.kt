package com.paico.mobile

import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.channels.trySendBlocking
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.withTimeoutOrNull
import okhttp3.Call
import okhttp3.Callback
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlin.random.Random

internal data class SseFrame(val event: String, val id: String?, val data: String) {
    override fun toString() = "SseFrame(event=$event, id=$id)"
}

/** One parser per HTTP response. Comments are heartbeats, not business events. */
internal class SseFrames {
    private var event = "message"
    private var id: String? = null
    private val data = mutableListOf<String>()
    private var size = 0

    fun line(raw: String): SseFrame? {
        val line = raw.removeSuffix("\r")
        if (line.isEmpty()) {
            val frame = if (data.isEmpty()) null else SseFrame(event, id, data.joinToString("\n"))
            event = "message"; id = null; data.clear(); size = 0
            return frame
        }
        if (line.startsWith(":")) return null
        size += line.length
        if (size > 1_048_576) throw IOException("Notification frame too large")
        val field = line.substringBefore(':')
        val value = line.substringAfter(':', "").removePrefix(" ")
        when (field) {
            "event" -> event = value.ifBlank { "message" }
            "id" -> if ('\u0000' !in value) id = value
            "data" -> data.add(value)
        }
        return null
    }
}

internal data class WorkspaceEvent(val id: String, val type: String, val resourceId: String, val payload: JsonObject, val resourceType: String = "")

internal val WorkspaceEvent.runtimeActivity: RuntimeActivity?
    get() = if (type == "session.updated") runCatching { payload.obj("runtime_activity")?.decode<RuntimeActivity>() }.getOrNull() else null

/** Durable messages, including system rows, are read back through workspace sync. */
internal fun WorkspaceEvent?.invalidatesWorkspace() =
    this == null || (!type.startsWith("transfer.") && !type.startsWith("chat.stream.") &&
        type != "token_usage.updated")
internal fun WorkspaceEvent?.refreshesNodes() = this == null || resourceType in setOf("node", "node_agent") ||
    type.startsWith("node.")
internal val WorkspaceEvent.systemMessage get() = type == "message.created" && payload.str("role") == "system"
internal fun WorkspaceEvent?.workspaceDomains(): Set<String> = when {
    this == null -> setOf("tasks")
    systemMessage -> emptySet()
    resourceType == "bot" || type.startsWith("bot.") -> setOf("bots", "tasks")
    type == "worker.updated" -> setOf("workers")
    type == "collaboration.updated" -> setOf("collaborations")
    resourceType in setOf("task", "item") ||
        type in setOf("item.updated", "task.updated", "question.updated", "message.created") -> setOf("tasks")
    else -> emptySet()
}
internal fun WorkspaceEvent?.refreshesProfile() = this == null || resourceType == "profile" ||
    type == "profile.updated"

internal data class LiveChatStream(
    val sessionId: String, val botId: String, val turnId: String, val seq: Int, val text: String,
    val turnRevision: Long? = null, val waitingMillis: Long? = null, val thinkingMillis: Long? = null
) {
    fun accepts(bot: String, turn: String, revision: Long?): Boolean {
        if (bot != botId) return false
        val current = turnRevision ?: return true
        if (revision == null) return false
        return if (turn == turnId) revision == current else revision > current
    }
    fun supersededBy(chat: Conversation): Boolean {
        if (botId != chat.botId) return true
        val current = chat.turnRevision ?: return false
        val revision = turnRevision ?: return true
        return current > revision || current == revision && chat.activeTurnId != turnId
    }
    companion object {
        fun from(row: JsonObject): LiveChatStream? {
            val seq = row.str("seq").toIntOrNull()?.takeIf { it >= 0 } ?: return null
            val session = row.str("session_id")
            val bot = row.str("bot_id")
            val turn = row.str("turn_id")
            if (session.isBlank() || bot.isBlank() || turn.isBlank()) return null
            fun field(name: String) = row[name]?.takeUnless { it.isJsonNull }
            val revision = field("turn_revision")?.let { it.toString().toLongOrNull()?.takeIf { v -> v > 0 } ?: return null }
            val waiting = field("waiting_ms")?.let { it.toString().toLongOrNull()?.takeIf { v -> v >= 0 } ?: return null }
            val thinking = field("thinking_ms")?.let { it.toString().toLongOrNull()?.takeIf { v -> v >= 0 } ?: return null }
            return LiveChatStream(session, bot, turn, seq, row.str("text"), revision, waiting, thinking)
        }
    }
}
internal data class LiveChatStreams(val entries: Map<String, Entry> = emptyMap(), private val retired: List<String> = emptyList()) {
    data class Entry(val stream: LiveChatStream, val ended: Boolean = false, val pending: Map<Int, String> = emptyMap(),
                     val messageId: String? = null, val showedBody: Boolean = false,
                     val thinkingSince: Long? = null, val pausedMillis: Long? = null) {
        val needsRecovery get() = pending.isNotEmpty()
        fun drain(): Entry {
            var sequence = if (stream.seq < 0 && 1 in pending) 0 else stream.seq
            val text = StringBuilder(stream.text)
            val remaining = pending.filterKeys { it > sequence }.toMutableMap()
            while (remaining.containsKey(sequence + 1)) text.append(remaining.remove(++sequence))
            val body = showedBody || text.isNotBlank() || stream.thinkingMillis != null
            val waiting = !body && !ended && remaining.isEmpty()
            return copy(stream = stream.copy(seq = sequence, text = text.toString()), pending = remaining, showedBody = body,
                thinkingSince = thinkingSince.takeIf { waiting }, pausedMillis = pausedMillis.takeIf { waiting })
        }
    }
    fun pauseThinking(now: Long) = copy(entries = entries.mapValues { (_, entry) ->
        // A second disconnect also invalidates an in-flight recovery read.
        if (entry.thinkingSince == null && entry.pausedMillis == null) entry
        else entry.copy(thinkingSince = null, pausedMillis = entry.pausedMillis ?: entry.thinkingSince?.let { now - it })
    })

    fun accept(event: WorkspaceEvent, now: Long? = null, chat: Conversation? = null): LiveChatStreams {
        val p = event.payload
        val frame = LiveChatStream.from(p) ?: return this
        val (session, bot, turn, seq) = frame
        if (session != event.resourceId || turn in retired || chat != null && frame.supersededBy(chat)) return this
        val current = entries[session]
        if (current?.stream?.accepts(bot, turn, frame.turnRevision) == false) return this
        var state = this
        if (current != null && current.stream.turnId != turn) {
            // A newer turn may arrive before the old end. Never give ownership to a late end.
            val replaces = when (event.type) {
                "chat.stream.start" -> true
                "chat.stream.snapshot" -> current.ended || frame.turnRevision != null
                "chat.stream.delta" -> frame.turnRevision != null
                else -> false
            }
            if (!replaces) return this
            state = retire(session)
        }
        var next = state.entries[session] ?: Entry(LiveChatStream(session, bot, turn, -1, ""))
        if (next.ended) return this
        next = next.copy(stream = next.stream.copy(turnRevision = frame.turnRevision,
            thinkingMillis = next.stream.thinkingMillis ?: frame.thinkingMillis))
        next = when (event.type) {
            "chat.stream.start" -> if (seq == 0 && next.stream.seq < 0) next.copy(
                stream = next.stream.copy(seq = seq), thinkingSince = now?.minus(frame.waitingMillis ?: 0)) else return this
            "chat.stream.delta" -> if (seq > next.stream.seq && seq !in next.pending && next.pending.size < 256 && p["delta"]?.isJsonNull == false)
                next.copy(pending = next.pending + (seq to p.str("delta")), pausedMillis = null) else return this
            "chat.stream.snapshot" -> if (seq >= next.stream.seq && p["text"]?.isJsonNull == false)
                next.copy(stream = next.stream.copy(seq = seq, text = p.str("text")),
                    thinkingSince = next.thinkingSince.takeIf { seq <= next.stream.seq + 1 },
                    pausedMillis = next.pausedMillis.takeIf { seq == next.stream.seq }) else return this
            "chat.stream.end" -> {
                if (seq < next.stream.seq) return this
                val messageId = p.str("message_id").ifBlank { null }
                if (p.str("status") == "canceled" || messageId == null && p.str("status") == "completed") return state.retire(session, turn)
                next.copy(ended = true, messageId = messageId)
            }
            else -> return this
        }
        return state.copy(entries = state.entries + (session to next.drain()))
    }
    fun restore(streams: List<LiveChatStream>, previous: Map<String, Entry>, now: Long? = null): LiveChatStreams {
        var state = this
        streams.filterNot { it.turnId in retired }.forEach { stream ->
            val id = stream.sessionId
            val current = state.entries[id]
            if (current?.stream?.accepts(stream.botId, stream.turnId, stream.turnRevision) == false) return@forEach
            if (current != null && current.stream.turnId != stream.turnId) {
                if (stream.turnRevision == null && current != previous[id]) return@forEach
                state = state.retire(id)
            }
            // A changed prefix may have already shown text and then replaced it.
            val since = stream.waitingMillis?.let { now?.minus(it) }
            if (current?.stream == stream && since == null) return@forEach
            val next = state.entries[id] ?: Entry(stream)
            if (!next.ended && stream.seq >= next.stream.seq)
                state = state.copy(entries = state.entries + (id to next.copy(
                    stream = stream, thinkingSince = since, pausedMillis = null).drain()))
        }
        val active = streams.map { it.sessionId }.toSet()
        previous.forEach { (id, before) ->
            if (id !in active && state.entries[id] == before)
                state = state.copy(entries = state.entries + (id to before.copy(ended = true, thinkingSince = null, pausedMillis = null)))
        }
        return state
    }
    val activeTurns get() = entries.mapValues { it.value.stream.turnId }
    val terminalTurns get() = entries.filterValues { it.ended }.mapValues { it.value.stream.turnId }
    fun reconcile(sessions: List<Conversation>, endedBeforeRequest: Map<String, String>,
                  checkedTurns: Map<String, String> = emptyMap(), changedSessions: Set<String>? = null,
                  recovered: Map<String, Entry> = emptyMap(), now: Long? = null,
                  blocked: (Conversation) -> Boolean = { false }): LiveChatStreams {
        if (entries.isEmpty()) return this
        val byId = sessions.associateBy { it.id }
        var state = this
        entries.forEach { (id, entry) ->
            val turn = entry.stream.turnId
            val session = byId[id]
            if (session != null && entry.stream.supersededBy(session)) {
                state = state.retire(id)
                return@forEach
            }
            if (session != null && (entry.stream.turnRevision ?: 0) > (session.turnRevision ?: 0)) return@forEach
            val persisted = session?.messages?.persistedTurn(turn, entry.messageId) == true
            // The refreshed durable turn also retires a stream if an end
            // frame was lost (failure, cancellation or deletion).
            val closed = checkedTurns[id] == turn && (changedSessions == null || id in changedSessions) && session?.activeTurnId != turn
            if (persisted || closed || (entry.ended && endedBeforeRequest[id] == turn)) state = state.retire(id)
            else if (session != null && (entry.thinkingSince != null || entry.pausedMillis != null)) {
                val next = when {
                    blocked(session) || waitingRow(session) == null ->
                        entry.copy(thinkingSince = null, pausedMillis = null)
                    // Both the stream and the workspace (including decisions) must still match.
                    entry.pausedMillis != null && recovered[id] === entry && now != null && session.activeTurnId == turn ->
                        entry.copy(thinkingSince = now - entry.pausedMillis, pausedMillis = null)
                    else -> return@forEach
                }
                state = state.copy(entries = state.entries + (id to next))
            }
        }
        return state
    }
    fun retire(id: String, turn: String? = entries[id]?.stream?.turnId): LiveChatStreams {
        if (turn == null) return this
        val remaining = if (entries[id]?.stream?.turnId == turn) entries - id else entries
        return copy(entries = remaining, retired = (retired + turn).takeLast(256))
    }
    fun entryFor(chat: Conversation) = entries[chat.id]?.takeUnless {
        it.stream.supersededBy(chat) || chat.messages.persistedTurn(it.stream.turnId, it.messageId)
    }
    fun foregroundTurn(chat: Conversation): String? {
        val entry = entryFor(chat)
        val turn = entry?.takeUnless { it.ended }?.stream?.turnId ?: chat.activeTurnId ?: return null
        return turn.takeUnless { it.isBlank() || it in retired || (entry?.ended == true && entry.stream.turnId == it) ||
            chat.messages.persistedTurn(it) }
    }
    fun waitingRow(chat: Conversation): Message? {
        if (chat.window != null) return null
        val turn = foregroundTurn(chat) ?: return null
        val entry = entries[chat.id]
        if (entry?.stream?.turnId == turn && entry.showedBody) return null
        if (chat.turnRevision != null && entry?.stream?.turnId != turn &&
            chat.messages.none { it.role == "user" && it.turnId == turn }) return null
        if (chat.messages.any {
                (it.isPendingCard && (it.turnId == turn || it.activityTurnId == turn)) ||
                    (it.activityTurnId == turn && (it.task_card != null || it.toolSteps != null)) ||
                    (it.activityTurnId == turn && it.role == "assistant" && it.question_card == null && it.task_card == null && it.text.isNotBlank())
            }) return null
        return Message("assistant", "", "stream-$turn", turnId = turn)
    }
    fun message(session: String): Message? = entries[session]?.stream?.takeIf { it.text.isNotEmpty() }
        ?.let { Message("assistant", it.text, "stream-${it.turnId}", turnId = it.turnId, thinkingMillis = it.thinkingMillis) }
}


/** IDs identify duplicates; they are not a commit-order cursor. */
internal class EventCursor(private val userId: String) {
    private val seen = LinkedHashSet<String>()
    var lastEventId: String? = null
        private set

    fun accept(frame: SseFrame): WorkspaceEvent? {
        if (frame.event == "memory.save.status" || frame.event == "bot.memory.changed") return null
        val body = runCatching { JsonParser.parseString(frame.data).asJsonObject }.getOrNull() ?: return null
        val id = body.str("event_id")
        if (id.isEmpty() || id.any { it !in '0'..'9' } || frame.id != id ||
            body.str("type") != frame.event || body.str("user_id") != userId || !seen.add(id)) return null
        if (seen.size > 2048) seen.remove(seen.first())
        lastEventId = id
        val payload = body.obj("payload") ?: JsonObject()
        when {
            frame.event.startsWith("bot.") -> payload.entrySet().clear()
            else -> payload.keySet().removeAll {
                it == "memory" || it == "last_memory_upkeep_at" ||
                    (it.startsWith("memory_") && it != "memory_used_bytes" && it != "memory_total_bytes")
            }
        }
        return WorkspaceEvent(id, frame.event, body.str("resource_id"), payload, body.str("resource_type"))
    }
}

internal fun OkHttpClient.frames(request: Request) = callbackFlow {
    val call = newCall(request)
    call.enqueue(object : Callback {
        override fun onFailure(call: Call, e: IOException) { close(e) }
        override fun onResponse(call: Call, response: Response) {
            try {
                response.use {
                    if (!it.isSuccessful) {
                        val error = if (it.code == 423) runCatching { JsonParser.parseString(it.body?.string()).asJsonObject }.getOrNull() else null
                        throw ApiFailure(it.code, error ?: JsonObject())
                    }
                    if (it.header("Content-Type")?.substringBefore(';')?.trim() != "text/event-stream")
                        throw IOException("Invalid notification content type")
                    val source = it.body?.source() ?: throw IOException("Missing notification response")
                    val parser = SseFrames()
                    while (!call.isCanceled() && !source.exhausted()) {
                        val frame = parser.line(source.readUtf8LineStrict(1_048_576)) ?: continue
                        if (trySendBlocking(frame).isFailure) break
                    }
                }
                close()
            } catch (e: Exception) { close(e) }
        }
    })
    awaitClose { call.cancel() }
}

/**
 * OkHttp reads the streaming body off the main thread. Cancelling the flow
 * cancels its Call, including a blocked read. Auth/Host match the REST gateway.
 */
internal class WorkspaceNotifications(
    private val auth: AuthClient,
    userId: String,
    private val http: OkHttpClient = OkHttpClient.Builder()
        .followRedirects(false).followSslRedirects(false)
        .connectTimeout(15, TimeUnit.SECONDS).readTimeout(40, TimeUnit.SECONDS).build()
) {
    private val cursor = EventCursor(userId)
    private fun viewId() = java.util.UUID.randomUUID().toString().replace("-", "")
    private val scene = viewId()
    var installation = viewId()
    private var generation = ""
    private var seq = 0L

    suspend fun reportView(session: String, typing: Boolean) {
        if (generation.isEmpty()) return
        val body = json("installation" to installation, "scene" to scene, "generation" to generation,
            "seq" to ++seq, "idle_ms" to 0, "visible_session_id" to session, "typing" to typing)
        auth.request("/api/v1/notifications/visibility", "POST", body)
    }
    private fun frames(token: String): kotlinx.coroutines.flow.Flow<SseFrame> {
        val request = Request.Builder().url(auth.gateway.transport + "/notifications/stream")
            .header("Authorization", "Bearer $token").header("Accept", "text/event-stream")
            .header("X-Skiff-View", "$installation:$scene:$generation")
            .header("Cache-Control", "no-cache").header("X-Skiff-Notification-Features", "chat-stream-v1").apply {
                auth.gateway.hostHeader?.let { header("Host", it) }
                cursor.lastEventId?.let { header("Last-Event-ID", it) }
            }.build()
        return http.frames(request)
    }

    /** Null event means re-read both snapshots (ready, including after resync). */
    suspend fun subscribe(onConnection: (Boolean) -> Unit, onEvent: (WorkspaceEvent?) -> Unit,
                          onUnauthorized: suspend () -> Unit, onResync: () -> Unit = {}) {
        var backoff = 250L
        var rejected: String? = null
        var retried = false
        while (currentCoroutineContext().isActive) {
            var token: String? = null
            try {
                token = rejected?.let { auth.renewRejectedToken(it) } ?: auth.notificationToken()
                rejected = null
                generation = viewId()
                frames(token).collect { frame ->
                    when (frame.event) {
                        "ready" -> {
                            val ready = runCatching { JsonParser.parseString(frame.data).asJsonObject }.getOrNull()
                            if (ready?.hostStreamReady() != true)
                                throw IOException("Unsupported notification protocol")
                            backoff = 250
                            retried = false
                            onConnection(true)
                            onEvent(null)
                        }
                        "resync-required" -> { onResync(); throw IOException("Notification resync required") }
                        else -> cursor.accept(frame)?.let(onEvent)
                    }
                }
            } catch (e: CancellationException) { throw e }
            catch (e: SessionExpired) { onUnauthorized(); return }
            catch (e: ApiFailure) {
                if (auth.seatRequired(e) || e.status == 400) return
                if (e.status == 426) { auth.upgradeRequired.value = true; return }
                if (e.status == 401 && token != null && !retried) {
                    rejected = token
                    retried = true
                }
            } catch (_: Exception) {
                // Transport loss / heartbeat timeout / EOF: REST remains available.
            } finally { onConnection(false) }
            delay((backoff + Random.nextLong(backoff / 5 + 1)).coerceAtMost(15_000))
            backoff = (backoff * 2).coerceAtMost(15_000)
        }
    }
}

/** Coalesce bursts, but retain an invalidation that arrives while sync is suspended. */
internal class SnapshotInvalidations {
    private val pending = Channel<Unit>(Channel.CONFLATED)
    fun request() { pending.trySend(Unit) }

    suspend fun run(retryMillis: Long,
                    onError: suspend (Exception) -> Unit, sync: suspend () -> Unit) {
        var retry = false
        while (currentCoroutineContext().isActive) {
            val requested = if (retry) withTimeoutOrNull(retryMillis) { pending.receive() } != null
                else { pending.receive(); true }
            if (requested) {
                delay(100)
                while (pending.tryReceive().isSuccess) { /* merge waiting events */ }
            }
            try {
                sync()
                retry = false
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                retry = e !is ApiFailure || e.status !in 400..499 || e.status == 408 || e.status == 429
                onError(e)
            }
        }
    }
}
