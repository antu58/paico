package com.paico.mobile

import com.google.gson.*
import com.google.gson.stream.JsonReader
import com.google.gson.stream.JsonToken
import java.util.UUID

internal const val MAX_REV = 9_007_199_254_740_991L
private val keyPattern = Regex("[A-Za-z][A-Za-z0-9_]{0,39}")
private val reserved = setOf("constructor", "prototype", "password", "passcode", "secret", "token", "credential")

// Parse before building a tree. Gson's ordinary object parser silently replaces duplicate names.
internal fun canvasState(raw: String): JsonObject? = runCatching {
    require(raw.length <= 4096 && raw.encodeToByteArray(throwOnInvalidSequence = true).size <= 4096)
    val reader = JsonReader(raw.reader()).apply { strictness = Strictness.STRICT }
    var remaining = 128
    fun read(depth: Int): JsonElement {
        require(remaining-- > 0)
        return when (reader.peek()) {
            JsonToken.BEGIN_OBJECT -> JsonObject().apply {
                require(depth <= 6)
                reader.beginObject()
                while (reader.hasNext()) {
                    val key = reader.nextName()
                    require(key.matches(keyPattern) && key.lowercase() !in reserved && !has(key))
                    add(key, read(depth + 1))
                }
                reader.endObject()
            }
            JsonToken.BEGIN_ARRAY -> JsonArray().apply {
                require(depth <= 6)
                reader.beginArray()
                while (reader.hasNext()) add(read(depth + 1))
                reader.endArray()
            }
            JsonToken.STRING -> JsonPrimitive(reader.nextString().also {
                require('\u0000' !in it && it.encodeToByteArray(throwOnInvalidSequence = true).size <= 512)
            })
            JsonToken.NUMBER -> JsonPrimitive(reader.nextString().toDouble().also {
                require(it.isFinite() && kotlin.math.abs(it) <= MAX_REV.toDouble())
            })
            JsonToken.BOOLEAN -> JsonPrimitive(reader.nextBoolean())
            JsonToken.NULL -> { reader.nextNull(); JsonNull.INSTANCE }
            else -> error("Invalid state")
        }
    }
    read(1).asJsonObject.also { require(reader.peek() == JsonToken.END_DOCUMENT && it.toString().toByteArray().size <= 4096) }
}.getOrNull()

internal data class CanvasKey(val account: String, val session: String, val message: String, val version: Long, val reply: String? = null) {
    fun row(chat: Conversation): Message? {
        if (chat.id != session) return null
        val source = chat.message(reply ?: message)?.takeIf { it.canvasEligible } ?: return null
        if (reply == null) return source
        val result = source.results["/api/v1/message-resources/${enc(message)}/versions/$version"] ?: return null
        if (canvasMode(result.item.canvas) != "standalone") return null
        return source.copy(id = message, resource = result.card, resourceLinks = emptyList())
    }
}

internal fun canvasMode(marker: JsonObject?): String? {
    val mode = marker?.str("mode") ?: return null
    val assets = marker.get("assets")?.takeIf { it.isJsonArray }?.asJsonArray ?: return null
    if (mode !in setOf("standalone", "snapshot", "isolated", "images") || marker.size() != 5 ||
        marker.get("schema")?.toString() != "1" || marker.get("complete") != JsonPrimitive(true) ||
        marker.get("kind") != JsonPrimitive(if (mode == "snapshot") mode else "html")) return null
    if (mode == "images") {
        if (assets.size() !in 1..4 || assets.distinct().size != assets.size() || assets.any {
                !it.isJsonPrimitive || !it.asJsonPrimitive.isString || !it.asString.matches(Regex("[A-Za-z0-9_-]{1,128}"))
            }) return null
    } else if (assets.size() != 0) return null
    return mode
}

internal fun canvasRow(row: JsonObject) = row.str("status") == "sent" && row.str("role") == "assistant" &&
    row.obj("resource_card")?.str("status") != "cleared" &&
    (!row.has("interrupted") || row.get("interrupted") == JsonPrimitive(false)) &&
    (!row.has("attachment_count") || row.get("attachment_count")?.toString() == "0") &&
    listOf("question_card", "task_card", "secret_export_card", "execution_route", "source", "card_status",
        "engine_switch")
        .none { row.get(it)?.isJsonNull == false } &&
    listOf("attachments", "local_files").none { row.get(it)?.let { value -> !value.isJsonNull && value != JsonArray() } == true }

// Only the negotiated host can supply a surface. A marker is never an authorization.
internal class CanvasGrant(val key: CanvasKey, val window: Any, val instance: String, val origin: String,
                          val mode: String = "isolated", val expires: Long = Long.MAX_VALUE) {
    fun eligible(serviceVersion: Int, row: JsonObject): Boolean {
        return serviceVersion == 1 && instance.isNotBlank() && origin.isNotBlank() && key.candidate(row, mode)
    }
}

internal fun CanvasKey.candidate(row: JsonObject, mode: String): Boolean {
    if (account.isBlank() || session.isBlank() || row.get("session_id") != JsonPrimitive(session) ||
        row.get("id") != JsonPrimitive(message) || !canvasRow(row)) return false
    val card = MessageResource.parse(row.obj("resource_card") ?: return false, message) ?: return false
    val item = card.items.last()
    return card.kind == "artifact" && item.status != "cleared" && version in 1..50 && item.version == version && item.mime_type == "text/html" &&
        (item.name.endsWith(".html", true) || item.name.endsWith(".htm", true)) &&
        item.size_bytes in 1..65536 && canvasMode(item.canvas) == mode
}

internal data class CanvasEdit(val key: CanvasKey, val base: Long, val id: String, val state: String, val at: Long,
                               val alreadySaved: Boolean = false) {
    fun wire() = json("message_id" to key.message, "version" to key.version, "base_rev" to base,
        "edit_id" to id, "state" to checkNotNull(canvasState(state)))
}

internal data class CanvasAck(val key: CanvasKey, val edit: String, val revision: Long)

/** A single authenticated session. Only native controls may submit user changes. */
internal class CanvasSession(val account: String, val session: String, private val now: () -> Long) {
    private class Entry(var grant: CanvasGrant, var revision: Long, var state: JsonObject) {
        var dirty: CanvasEdit? = null
        var writing: CanvasEdit? = null
        var savedId: String? = null
        var delivered = 0L
        var sequence = 0L
        var conflict = false
        val events = ArrayDeque<Long>()
    }
    private val entries = mutableMapOf<String, Entry>()
    private var closed = false
    private var pending: Pair<LocalSend, List<CanvasEdit>>? = null

    fun open(grant: CanvasGrant, capability: Int, row: JsonObject, revision: Long, initial: String, editId: String? = null): Boolean {
        val key = grant.key
        if (closed || grant.mode != "isolated" || key.account != account || key.session != session || !grant.eligible(capability, row) || revision !in 0..MAX_REV) return false
        val state = canvasState(initial) ?: return false
        if (now() >= grant.expires) return false
        if (entries[key.message]?.let { now() >= it.grant.expires } == true) revoke(key.message)
        val previous = entries[key.message]
        if (previous != null && previous.grant.key.version > key.version) return false
        if (previous != null && previous.grant.key == key) {
            if (previous.grant.instance == grant.instance ||
                revision == previous.revision && previous.savedId != null && previous.savedId != editId) return false
            previous.grant = grant
            previous.sequence = 0L
            receive(key, revision, initial, editId)
            return !previous.conflict
        }
        if (previous == null && entries.size >= 50) return false
        revoke(key.message)
        entries[key.message] = Entry(grant, revision, state).apply { savedId = editId }
        return true
    }

    // A GET can restore an undelivered edit, but must never acknowledge an in-flight chat.
    fun watermarks(key: CanvasKey, revision: Long, delivered: Long, edit: String, savedAt: Long) {
        val e = entries[key.message] ?: return
        if (e.grant.key != key || revision != e.revision || edit != e.savedId || delivered < e.delivered) return
        e.delivered = delivered
        if (revision == 0L || e.dirty?.let { it.id != edit } == true || pending?.second?.any { it.id == edit } == true) return
        e.dirty = if (revision > delivered && now() - savedAt in 0L..600_000L)
            CanvasEdit(key, revision, edit, e.state.toString(), savedAt, true) else null
    }

    fun conflict(key: CanvasKey) { entries[key.message]?.takeIf { it.grant.key == key }?.conflict = true }
    fun conflicted(key: CanvasKey) = entries[key.message]?.conflict == true

    fun keys() = entries.values.map { it.grant.key }
    fun needsSave(key: CanvasKey): Boolean {
        val e = entries[key.message] ?: return false
        return e.grant.key == key && e.dirty != null && e.dirty?.id != e.savedId
    }

    fun close() {
        closed = true
        entries.clear()
        pending = null
    }

    fun revoke(message: String) {
        entries.remove(message)
        if (pending?.second?.any { it.key.message == message } == true) pending = null
    }

    fun change(key: CanvasKey, window: Any, instance: String, origin: String, sequence: Long,
               visible: Boolean, publicGesture: Boolean, raw: String): Boolean {
        val e = entries[key.message] ?: return false
        if (now() >= e.grant.expires || e.grant.key != key || e.grant.window !== window || e.grant.instance != instance ||
            e.grant.origin != origin || !visible || e.conflict || sequence <= e.sequence || sequence > MAX_REV) return false
        e.sequence = sequence
        val time = now()
        while (e.events.isNotEmpty() && time - e.events.first() >= 1000) e.events.removeFirst()
        if (e.events.size >= 30) return false
        e.events.addLast(time)
        if (!publicGesture) return false
        val next = canvasState(raw) ?: return false
        if (e.state == next) return false
        e.state = next
        e.dirty = CanvasEdit(key, e.revision, UUID.randomUUID().toString(), next.toString(), time)
        return true
    }

    fun restore(key: CanvasKey) = entries[key.message]?.takeIf { it.grant.key == key }?.state?.toString()

    // A readback from a different writer cannot overwrite local changes.
    fun receive(key: CanvasKey, revision: Long, raw: String, editId: String? = null): Boolean {
        val e = entries[key.message] ?: return false
        if (e.grant.key != key || revision <= e.revision || revision > MAX_REV || editId != null && editId == e.savedId) return false
        val state = canvasState(raw) ?: return false
        val own = listOfNotNull(e.writing, e.dirty, pending?.second?.find { it.key == key }).any {
            !it.alreadySaved && it.id == editId && it.base + 1 == revision && canvasState(it.state) == state
        }
        if (e.dirty != null && e.dirty?.id != e.savedId && !own) {
            e.conflict = true
            return false
        }
        e.revision = revision
        e.savedId = editId
        if (e.dirty == null || !own) { e.state = state; e.dirty = null }
        else if (e.dirty?.id != editId) e.dirty = e.dirty?.copy(base = revision)
        return true
    }

    // The host schedules a one-shot callback. A successful PUT advances the base; it is not a chat ACK.
    fun due(key: CanvasKey): CanvasEdit? {
        val e = entries[key.message] ?: return null
        return e.dirty?.takeIf { it.key == key && !e.conflict && now() < e.grant.expires &&
            pending?.second?.none { frozen -> frozen.id == it.id } != false && e.writing == null && it.id != e.savedId &&
            it.base == e.revision && now() - it.at in 300L..600_000L }?.also { e.writing = it }
    }

    fun writing(edit: CanvasEdit) = entries[edit.key.message]?.writing == edit

    fun saved(edit: CanvasEdit, ack: CanvasAck?) {
        val e = entries[edit.key.message] ?: return
        if (e.writing != edit) return
        e.writing = null
        if (ack == null || e.grant.key != edit.key || ack.key != edit.key || ack.edit != edit.id || edit.base != e.revision ||
            ack.revision != e.revision + 1 || ack.revision > MAX_REV) return
        e.revision = ack.revision
        e.savedId = edit.id
        if (e.dirty?.id != edit.id) e.dirty = e.dirty?.copy(base = ack.revision)
    }

    // Freeze after a synchronous final frame drain. The immutable LocalSend remains the retry identity.
    fun freeze(turn: LocalSend, drain: () -> Unit): List<CanvasEdit> {
        if (closed || turn.failed || turn.key.isBlank() || turn.account != account || turn.id != session || turn.first != null || turn.execute ||
            turn.agent != null || turn.reply != null || turn.text.isBlank()) return emptyList()
        drain()
        if (turn.canvas != null) check(!closed && entries.values.none { e ->
            e.dirty?.let { edit -> now() - edit.at in 0L..600_000L && now() < e.grant.expires &&
                (e.conflict || pending?.second?.none { it.id == edit.id } == true) } == true
        })
        if (pending != null) return emptyList()
        val edits = entries.values.filterNot { it.conflict || now() >= it.grant.expires }.mapNotNull { e ->
            e.dirty?.takeIf { now() - it.at in 0L..600_000L }?.let { it.copy(base = e.revision, alreadySaved = e.savedId == it.id) }
        }.sortedByDescending { it.at }.take(3)
        if (edits.isNotEmpty()) pending = turn to edits
        return edits.toList()
    }

    fun retry(turn: LocalSend): List<CanvasEdit>? {
        val (sent, edits) = pending ?: return null
        if (sent != turn.copy(failure = null) || edits.any {
            now() - it.at !in 0L..600_000L || entries[it.key.message]?.let { e ->
                e.grant.key == it.key && !e.conflict && now() < e.grant.expires
            } != true
        }) return null
        return edits.toList()
    }

    fun discard(turn: LocalSend) {
        if (turn.copy(failure = null) == pending?.first) pending = null
    }

    fun prepare(turn: LocalSend, drain: () -> Unit): LocalSend {
        val bound = turn.copy(canvas = this)
        return if (freeze(bound, drain).isEmpty()) turn else bound
    }

    fun receipts(turn: LocalSend, message: Message): List<CanvasAck>? {
        val (sent, edits) = pending ?: return null
        val rows = message.canvasAck ?: return null
        if (sent != turn.copy(failure = null) || message.role != "user" || message.id.isBlank() ||
            message.clientMessageId != turn.key || message.quote != null || rows.size() != edits.size) return null
        return edits.map { edit ->
            val row = rows.singleOrNull { it.isJsonObject && it.asJsonObject.get("edit_id") == JsonPrimitive(edit.id) }
                ?.asJsonObject ?: return null
            if (row.size() != 4 || row.get("message_id") != JsonPrimitive(edit.key.message) || row.get("version")?.toString() != edit.key.version.toString()) return null
            val rev = row.get("state_rev")?.toString()?.toLongOrNull() ?: return null
            if (!valid(edit, rev)) return null
            CanvasAck(edit.key, edit.id, rev)
        }
    }

    private fun valid(edit: CanvasEdit, rev: Long): Boolean {
        return rev <= MAX_REV && rev == edit.base + (if (edit.alreadySaved) 0 else 1)
    }

    fun accepted(turn: LocalSend, receipts: List<CanvasAck>): Boolean {
        val (sent, edits) = pending ?: return false
        if (turn.copy(failure = null) != sent || receipts.size != edits.size || edits.any { edit ->
            receipts.none { it.key == edit.key && it.edit == edit.id && valid(edit, it.revision) }
        }) return false
        receipts.forEach { ack ->
            val e = entries.getValue(ack.key.message)
            if (ack.revision >= e.revision) {
                e.revision = ack.revision
                e.savedId = ack.edit
            }
            e.delivered = maxOf(e.delivered, ack.revision)
            if (e.writing?.id == ack.edit) e.writing = null
            e.dirty = e.dirty?.takeUnless { it.id == ack.edit }?.copy(base = e.revision)
        }
        pending = null
        return true
    }
}
