package com.paico.mobile

import com.google.gson.*
import com.google.gson.stream.JsonReader
import com.google.gson.stream.JsonToken
import java.util.UUID

private const val MAX_REV = 9_007_199_254_740_991L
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
                require(it.encodeToByteArray(throwOnInvalidSequence = true).size <= 512)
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

internal data class CanvasKey(val account: String, val session: String, val message: String, val version: Long)

/** Host-owned identity. The production Android client has no isolated renderer and never issues a grant. */
internal class CanvasGrant(val key: CanvasKey, val window: Any, val instance: String, val origin: String) {
    fun eligible(serviceVersion: Int, row: JsonObject): Boolean {
        if (serviceVersion != 1 || instance.isBlank() || origin.isBlank() || key.account.isBlank() || key.session.isBlank() ||
            row.get("session_id") != JsonPrimitive(key.session) || row.str("status") != "sent" || row.str("role") != "assistant" ||
            row.get("id") != JsonPrimitive(key.message) || row.has("interrupted") && row.get("interrupted") != JsonPrimitive(false) ||
            listOf("question_card", "task_card", "secret_export_card", "execution_route", "source", "card_status")
                .any { row.get(it)?.isJsonNull == false } ||
            listOf("attachments", "local_files").any { row.get(it)?.let { value -> !value.isJsonNull && value != JsonArray() } == true }) return false
        val raw = row.obj("resource_card") ?: return false
        val card = MessageResource.parse(raw, key.message) ?: return false
        val item = card.items.last()
        return card.kind == "artifact" && item.version == key.version && item.mime_type == "text/html" &&
            (item.name.endsWith(".html", true) || item.name.endsWith(".htm", true)) &&
            item.size_bytes in 1..65536 && raw.rows("versions").last().obj("canvas") ==
            json("schema" to 1, "kind" to "html", "complete" to true, "mode" to "isolated", "assets" to emptyList<String>())
    }
}

internal data class CanvasEdit(val key: CanvasKey, val base: Long, val id: String, val state: String, val at: Long) {
    fun wire() = json("message_id" to key.message, "version" to key.version, "base_rev" to base,
        "edit_id" to id, "state" to checkNotNull(canvasState(state)))
}

internal data class CanvasAck(val key: CanvasKey, val edit: String, val revision: Long)

/** Isolated adapter for a single session. Only a future trusted host may supply the gesture and visibility. */
internal class CanvasSession(private val account: String, private val session: String, private val now: () -> Long) {
    private class Entry(var grant: CanvasGrant, var revision: Long, var state: JsonObject) {
        var dirty: CanvasEdit? = null
        var sequence = 0L
        var conflict = false
        val events = ArrayDeque<Long>()
    }
    private val entries = mutableMapOf<String, Entry>()
    private var closed = false
    private var pending: Pair<LocalSend, List<CanvasEdit>>? = null

    fun open(grant: CanvasGrant, capability: Int, row: JsonObject, revision: Long, initial: String): Boolean {
        val key = grant.key
        if (closed || key.account != account || key.session != session || !grant.eligible(capability, row) || revision !in 0..MAX_REV) return false
        val state = canvasState(initial) ?: return false
        val previous = entries[key.message]
        if (previous != null && previous.grant.key.version > key.version) return false
        if (previous != null && previous.grant.key == key) {
            if (previous.grant.instance == grant.instance) return false
            previous.grant = grant
            previous.sequence = 0L
            receive(key, revision, initial)
            return true
        }
        if (previous == null && entries.size >= 3) return false
        revoke(key.message)
        entries[key.message] = Entry(grant, revision, state)
        return true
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
        if (e.grant.key != key || e.grant.window !== window || e.grant.instance != instance ||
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
        if (e.grant.key != key || revision <= e.revision || revision > MAX_REV) return false
        val state = canvasState(raw) ?: return false
        if (e.dirty != null && (e.dirty?.id != editId || e.state != state)) {
            e.conflict = true
            return false
        }
        e.revision = revision
        e.state = state
        return true
    }

    // The host schedules a one-shot callback. A successful PUT advances the base; it is not a chat ACK.
    fun due(key: CanvasKey): CanvasEdit? {
        val e = entries[key.message] ?: return null
        return e.dirty?.takeIf { it.key == key && !e.conflict && pending == null && it.base == e.revision &&
            now() - it.at in 300L..600_000L }
    }

    fun saved(edit: CanvasEdit, ack: CanvasAck) {
        val e = entries[edit.key.message] ?: return
        if (e.grant.key != edit.key || ack.key != edit.key || ack.edit != edit.id || edit.base != e.revision ||
            ack.revision != e.revision + 1 || ack.revision > MAX_REV) return
        e.revision = ack.revision
        if (e.dirty?.id != edit.id) e.dirty = e.dirty?.copy(base = ack.revision)
    }

    // Freeze after a synchronous final frame drain. The immutable LocalSend remains the retry identity.
    fun freeze(turn: LocalSend, drain: () -> Unit): List<CanvasEdit> {
        if (closed || pending != null || turn.failed || turn.key.isBlank() || turn.account != account || turn.id != session || turn.first != null || turn.execute ||
            turn.agent != null || turn.reply != null || turn.text.isBlank()) return emptyList()
        drain()
        val edits = entries.values.filterNot { it.conflict }.mapNotNull { e ->
            e.dirty?.takeIf { now() - it.at in 0L..600_000L }?.copy(base = e.revision)
        }.sortedByDescending { it.at }
        if (edits.isNotEmpty()) pending = turn to edits
        return edits.toList()
    }

    fun retry(turn: LocalSend): List<CanvasEdit>? {
        val (sent, edits) = pending ?: return null
        if (sent != turn.copy(failure = null) || edits.any {
            now() - it.at !in 0L..600_000L || entries[it.key.message]?.conflict != false
        }) return null
        return edits.toList()
    }

    fun discard(turn: LocalSend) {
        if (turn.copy(failure = null) == pending?.first) pending = null
    }

    fun accepted(turn: LocalSend, receipts: List<CanvasAck>): Boolean {
        val (sent, edits) = pending ?: return false
        if (turn.copy(failure = null) != sent || receipts.size != edits.size || edits.any { edit ->
            receipts.none { it.key == edit.key && it.edit == edit.id && it.revision in edit.base..minOf(edit.base + 1, MAX_REV) }
        }) return false
        receipts.forEach { ack ->
            val e = entries.getValue(ack.key.message)
            e.revision = maxOf(e.revision, ack.revision)
            e.dirty = e.dirty?.takeUnless { it.id == ack.edit }?.copy(base = e.revision)
        }
        pending = null
        return true
    }
}
