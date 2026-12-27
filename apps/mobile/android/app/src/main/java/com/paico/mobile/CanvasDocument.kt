package com.paico.mobile

import android.graphics.Bitmap
import android.graphics.ImageDecoder
import com.google.gson.*
import com.google.gson.stream.JsonReader
import com.google.gson.stream.JsonToken
import java.nio.ByteBuffer
import java.security.MessageDigest
import java.time.Instant
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.util.Base64

internal interface CanvasClient {
    val expires: Long
    suspend fun request(key: CanvasKey, body: JsonObject? = null): JsonObject
}

// Reject duplicate members before Gson can replace them. Limit the decoded response as well as transport bytes.
internal fun canvasEnvelope(raw: String): JsonObject {
    val reader = JsonReader(raw.reader()).apply { strictness = Strictness.STRICT }
    var budget = 36_000
    fun value(depth: Int): JsonElement {
        require(depth <= 12 && --budget >= 0)
        return when (reader.peek()) {
            JsonToken.BEGIN_ARRAY -> JsonArray().apply {
                reader.beginArray()
                while (reader.hasNext()) add(value(depth + 1))
                reader.endArray()
            }
            JsonToken.BEGIN_OBJECT -> JsonObject().apply {
                reader.beginObject()
                while (reader.hasNext()) {
                    val name = reader.nextName()
                    require(!has(name))
                    add(name, value(depth + 1))
                }
                reader.endObject()
            }
            else -> JsonParser.parseReader(reader)
        }
    }
    return value(0).asJsonObject.also { require(reader.peek() == JsonToken.END_DOCUMENT) }
}

private fun JsonObject.stringValue(key: String) = getAsJsonPrimitive(key).also { require(it.isString) }.asString
private fun JsonObject.numberValue(key: String) = getAsJsonPrimitive(key).also { require(it.isNumber) }.asString.toLong()
private val digestPattern = Regex("[a-f0-9]{64}")

// HTTP Date has whole-second precision. Use the latest possible server time at request start,
// never extending either the five-minute lease or the ten-minute delivery window.
internal fun JsonObject.boundCanvasTimes(date: String?, started: Long, received: Long) {
    val server = ZonedDateTime.parse(requireNotNull(date), DateTimeFormatter.RFC_1123_DATE_TIME).toInstant().toEpochMilli()
    require(received - started in 0..5_000 && server - started in -5_000..5_000)
    val expires = Instant.parse(stringValue("expires_at")).toEpochMilli()
    require(expires - server in 1..300_999)
    val latest = server + 1_000
    val shorten = (latest - started).coerceAtLeast(0)
    require(expires - shorten > received)
    addProperty("expires_at", Instant.ofEpochMilli(expires - shorten).toString())
    if (get("saved_at")?.isJsonNull == false) {
        val saved = Instant.parse(stringValue("saved_at")).toEpochMilli()
        require(saved < latest)
        addProperty("saved_at", Instant.ofEpochMilli(saved - shorten).toString())
    }
}

internal data class CanvasBlock(val kind: String, val text: String, val state: JsonObject? = null,
                                val key: String = "", val min: Int = 0, val max: Int = 0, val value: Int = 0,
                                val bitmap: Bitmap? = null)
internal data class CanvasDocument(val blocks: List<CanvasBlock>, val expires: Long, val hash: String,
                                   val revision: Long, val delivered: Long, val edit: String, val at: Long, val state: String,
                                   val html: String? = null)

private fun JsonObject.raster(remaining: Long): Bitmap {
    val width = numberValue("width")
    val height = numberValue("height")
    val size = numberValue("size_bytes")
    val mime = stringValue("mime_type")
    require(width in 1..4096 && height in 1..4096 && width * height <= remaining && size in 1..1_048_576)
    val encoded = stringValue("data")
    require(encoded.length.toLong() == ((size + 2) / 3) * 4)
    val bytes = Base64.getDecoder().decode(encoded)
    require(bytes.size.toLong() == size && MessageDigest.getInstance("SHA-256").digest(bytes)
        .joinToString("") { "%02x".format(it) } == stringValue("sha256"))
    val signature = bytes.toString(Charsets.ISO_8859_1)
    require(when (mime) {
        "image/png" -> signature.startsWith("\u0089PNG\r\n\u001a\n") && signature.endsWith("IEND\u00aeB\u0060\u0082") && "acTL" !in signature
        "image/jpeg" -> signature.startsWith("\u00ff\u00d8\u00ff") && signature.indexOf("\u00ff\u00d9") == bytes.size - 2
        else -> false
    })
    return ImageDecoder.decodeBitmap(ImageDecoder.createSource(ByteBuffer.wrap(bytes))) { decoder, info, _ ->
        require(!info.isAnimated && info.mimeType == mime && info.size.width.toLong() == width && info.size.height.toLong() == height)
        decoder.allocator = ImageDecoder.ALLOCATOR_SOFTWARE
    }.also { require(it.width.toLong() == width && it.height.toLong() == height) }
}

internal fun JsonObject.canvasDocument(key: CanvasKey, owner: String, item: ResourceItem, now: Long, loginExpiry: Long): CanvasDocument {
    val mode = requireNotNull(canvasMode(item.canvas))
    val expires = Instant.parse(stringValue("expires_at")).toEpochMilli()
    val hash = stringValue("sha256")
    require(numberValue("schema") == 1L && owner.isNotBlank() && stringValue("owner") == owner &&
        key.message == stringValue("message_id") && key.session == stringValue("session_id") &&
        key.version == numberValue("version") && key.version == item.version && mode == stringValue("mode") &&
        numberValue("size_bytes") == item.size_bytes && hash.matches(digestPattern) &&
        expires - now in 1..300_000 && loginExpiry > now)
    val revision = numberValue("state_rev")
    val delivered = numberValue("delivered_rev")
    val edit = stringValue("edit_id")
    val state = requireNotNull(canvasState(getAsJsonObject("state").toString()))
    require(revision in 0..MAX_REV && delivered in 0..revision)
    val at = if (revision == 0L) {
        require(get("saved_at")?.isJsonNull == true && state.size() == 0 && edit.isEmpty())
        0L
    } else {
        require(mode == "isolated" && edit.matches(Regex("[A-Za-z0-9_-]{1,128}")))
        Instant.parse(stringValue("saved_at")).toEpochMilli().also { require(it <= now + 1000) }
    }
    var pixels = 8_000_000L
    val ids = item.canvas!!.getAsJsonArray("assets").map { it.asString }
    val assets = getAsJsonArray("assets").also { require(it.size() == ids.size) }.mapIndexed { i, asset ->
        val row = asset.asJsonObject
        require(row.stringValue("id") == ids[i])
        val image = row.raster(pixels)
        pixels -= image.width * image.height
        ids[i] to image
    }.toMap().toMutableMap()
    var textBudget = 65_536
    val html = if (mode == "standalone") stringValue("html").also {
        val bytes = it.encodeToByteArray(throwOnInvalidSequence = true)
        require(bytes.size in 1..65536 && bytes.size.toLong() == item.size_bytes &&
            MessageDigest.getInstance("SHA-256").digest(bytes).joinToString("") { byte -> "%02x".format(byte) } == hash)
    } else null
    val blocks = getAsJsonArray("surface").also { require(if (html == null) it.size() in 1..256 else it.size() == 0) }.map { entry ->
        val row = entry.asJsonObject
        val kind = row.stringValue("kind")
        val text = if (row.has("text")) row.stringValue("text") else ""
        textBudget -= text.encodeToByteArray(throwOnInvalidSequence = true).size
        require(textBudget >= 0)
        fun only(vararg extra: String) = require(row.keySet().all { it == "kind" || it == "text" || it in extra })
        when (kind) {
            "text", "heading" -> {
                only()
                require(text.isNotBlank())
                CanvasBlock(kind, text)
            }
            "button" -> {
                only("state")
                require(mode == "isolated" && text.isNotBlank())
                CanvasBlock(kind, text, requireNotNull(canvasState(row.getAsJsonObject("state").toString())))
            }
            "range" -> {
                only("min", "max", "key", "value")
                val field = row.stringValue("key")
                require(mode == "isolated" && canvasState(json(field to 0).toString()) != null)
                fun number(name: String) = if (row.has(name)) row.numberValue(name).also { require(it in -1_000_000..1_000_000) }.toInt() else 0
                val lo = number("min")
                val hi = number("max")
                val v = number("value")
                require(lo < hi && v in lo..hi)
                CanvasBlock(kind, text, key = field, min = lo, max = hi, value = v)
            }
            "image" -> {
                only("asset")
                require(mode == "images")
                CanvasBlock(kind, text, bitmap = requireNotNull(assets.remove(row.stringValue("asset"))))
            }
            else -> error("Invalid canvas block")
        }
    }
    require(assets.isEmpty())
    return CanvasDocument(blocks, minOf(expires, loginExpiry), hash, revision, delivered, edit, at, state.toString(), html)
}

internal fun JsonObject.canvasReceipt(edit: CanvasEdit): CanvasAck {
    require(stringValue("message_id") == edit.key.message && numberValue("version") == edit.key.version &&
        stringValue("edit_id") == edit.id && numberValue("state_rev") == edit.base + 1)
    return CanvasAck(edit.key, edit.id, edit.base + 1)
}
