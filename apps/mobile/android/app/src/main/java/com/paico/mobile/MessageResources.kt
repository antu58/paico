package com.paico.mobile

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import com.google.gson.JsonObject
import java.io.InputStream
import java.io.OutputStream
import java.nio.ByteBuffer

data class ResourceItem(
    val name: String, val size_bytes: Long, val mime_type: String,
    val id: String = "", val node_id: String = "", val device_name: String = "",
    val status: String = "", val bytes_done: Long = 0, val error_code: String = "",
    val retryable: Boolean = false, val version: Long = 0, val canvas: JsonObject? = null,
    val preview_kind: String? = null, val timeline: JsonObject? = null
) {
    val mayRetry get() = retryable && status in setOf("failed", "canceled") &&
        error_code !in setOf("SOURCE_RETAINED", "DELIVERY_UNKNOWN")
    val filename: String get() {
        val leaf = name.substringAfterLast('/').substringAfterLast('\\')
            .filterNot { it.isISOControl() || it.category == CharCategory.FORMAT }.trim()
        if (leaf.toByteArray().size <= 220) return safeFileName(leaf)
        val suffix = leaf.substringAfterLast('.', "").takeIf { it.length in 1..16 && it.all(Char::isLetterOrDigit) }
            ?.let { ".$it" }.orEmpty()
        var stem = leaf.dropLast(suffix.length).take(220)
        if (stem.last().isHighSurrogate()) stem = stem.dropLast(1)
        val budget = 220 - suffix.toByteArray().size
        while (stem.toByteArray().size > budget) stem = stem.take(stem.offsetByCodePoints(stem.length, -1))
        return safeFileName(stem + suffix)
    }
}

data class MessageResource(
    val id: String, val rev: Long, val kind: String, val title: String,
    val items: List<ResourceItem>, val operation: String, val target_node_id: String,
    val target_name: String, val status: String, val schema: Int = 1
) {
    val retired get() = items.count { it.status == "cleared" } + if (status == "cleared") 1 else 0
    val path get() = "/api/v1/message-resources/" + enc(id)
    fun path(item: ResourceItem): String {
        require(status != "cleared" && item.status != "cleared" && item in items)
        return when (kind) {
            "files" -> "$path/files/${enc(item.id)}"
            "artifact" -> "$path/versions/${item.version}"
            else -> error("No content")
        }
    }
    val actions get() = if (kind != "transfer") emptyList() else when (status) {
        "pending" -> if (items.any { it.status == "pending" }) listOf("confirm", "cancel") else listOf("cancel")
        "running" -> listOf("cancel")
        "partial", "failed", "canceled" -> if (items.any { it.mayRetry }) listOf("retry") else emptyList()
        else -> emptyList()
    }

    fun wire() = gson.toJsonTree(this).asJsonObject.apply {
        rows("items").forEach {
            it.remove(if (kind == "artifact") "id" else "version")
            if (it.get("canvas")?.isJsonNull == true) it.remove("canvas")
            if (it.get("preview_kind")?.isJsonNull == true) it.remove("preview_kind")
            if (it.get("timeline")?.isJsonNull == true) it.remove("timeline")
        }
        if (kind == "artifact") add("versions", remove("items"))
    }

    companion object {
        private val states = setOf("pending", "running", "completed", "failed", "canceled")
        private fun String.validSegment() = isNotBlank() && this != "." && this != ".." &&
            none { it.isISOControl() || it in "/\\" } && !Regex("%[a-fA-F0-9]{2}").containsMatchIn(this)
        private fun JsonObject.string(key: String) = get(key)?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }
            ?.asString.orEmpty()
        private fun JsonObject.number(key: String) = getAsJsonPrimitive(key).also { require(it.isNumber) }
            .asString.toLong().also { require(it in 0..9_007_199_254_740_991L) }

        fun parse(row: JsonObject, id: String): MessageResource? = runCatching {
            require(row.number("schema") == 1L && id.validSegment() && row.string("id") == id)
            require(row.getAsJsonPrimitive("title").isString)
            val rev = row.number("rev").also { require(it > 0) }
            val kind = row.string("kind")
            require(kind in setOf("files", "artifact", "transfer"))
            val artifact = kind == "artifact"
            val transfer = kind == "transfer"
            require(!row.has(if (artifact) "items" else "versions"))
            val operation = row.string("operation")
            val target = row.string("target_node_id")
            val targetName = row.string("target_name")
            val status = row.string("status")
            if (transfer) {
                require(operation in setOf("copy", "move") && target.isNotBlank() && targetName.isNotBlank())
                require(status in states || status == "partial")
            }
            val entries = row.rows(if (artifact) "versions" else "items").map {
                val name = it.string("name").also { name -> require(name.isNotBlank()) }
                val size = it.number("size_bytes")
                require(!it.has(if (artifact) "id" else "version") && it.getAsJsonPrimitive("mime_type").isString)
                val mime = it.string("mime_type")
                if (artifact) ResourceItem(name, size, mime, node_id = it.string("node_id"), status = it.string("status"),
                    version = it.number("version").also { v -> require(v > 0) },
                    canvas = it.obj("canvas")?.takeIf { marker -> canvasMode(marker) != null }, timeline = it.obj("timeline"))
                else {
                    val node = it.string("node_id")
                    val source = it.string("device_name")
                    val itemId = it.string("id")
                    require(itemId.validSegment() && node.isNotBlank() && source.isNotBlank())
                    if (transfer) {
                        require(node != target && it.string("status") in states)
                        require(!it.has("error_code") || it.getAsJsonPrimitive("error_code").isString)
                        require(!it.has("retryable") || it.getAsJsonPrimitive("retryable").isBoolean)
                    }
                    val bytes = if (transfer && it.has("bytes_done")) it.number("bytes_done") else 0L
                    require(bytes <= size)
                    ResourceItem(name, size, mime, itemId, node, source, it.string("status"), bytes,
                        it.string("error_code"), transfer && it.get("retryable")?.asBoolean == true,
                        preview_kind = if (transfer || it.get("preview_kind")?.isJsonNull != false) null else it.string("preview_kind"))
                }
            }
            require(entries.isNotEmpty())
            if (artifact) require(entries.zipWithNext().all { (a,b) -> a.version < b.version })
            else require(entries.distinctBy { it.id }.size == entries.size)
            MessageResource(id, rev, kind, row.string("title"), entries, operation, target, targetName, status)
        }.getOrNull()
    }
}

internal data class ChatResult(val card: MessageResource, val item: ResourceItem, val reply: String? = null)

internal val Message.results: Map<String, ChatResult>
    get() {
        if (role != "assistant" || status != "sent" || interrupted || id.isBlank()) return emptyMap()
        return buildMap {
            for (card in resourceLinks) {
                if (card.status == "cleared") continue
                val items = if (card.kind == "artifact") card.items.takeLast(1) else card.items
                for (item in items) if (item.status != "cleared") put(card.path(item), ChatResult(card, item, id))
            }
        }
    }

internal fun Message.mergeResource(previous: Message?): Message {
    if (role != "assistant" || previous?.role != "assistant" || previous.id != id) return this
    val prior = previous.resource
    return if (resource != null && (prior == null || resource.rev > prior.rev ||
            resource.rev == prior.rev && resource.retired > prior.retired)) copy(text = text.ifEmpty { previous.text })
        else copy(text = previous.text.ifEmpty { text }, resource = previous.resource)
}

internal fun Conversation.mergeResources(previous: Conversation?): Conversation {
    if (previous == null || previous === this || !sameHistory(previous) || messages === previous.messages) return this
    if (previous.messages.none { it.resource != null } && messages.none { it.resource != null }) return this
    val known = previous.messages.associateBy { it.id }
    return copy(messages = messages.map {
        val before = known[it.id]
        if (it.resource == null && before?.resource == null) it else it.mergeResource(before)
    })
}

internal interface ResourceClient {
    suspend fun update(card: MessageResource, action: String?): MessageResource
    suspend fun readPreview(card: MessageResource, item: ResourceItem, range: LongRange?,
                            receive: (InputStream, Boolean) -> Unit): Unit = error("Preview unavailable")
    suspend fun read(card: MessageResource, item: ResourceItem, receive: (InputStream) -> Unit)
}

internal fun copyResource(input: InputStream, output: OutputStream, size: Long) {
    val buffer = ByteArray(DEFAULT_BUFFER_SIZE)
    var remaining = size
    while (true) {
        val n = input.read(buffer)
        if (n < 0) break
        remaining -= n
        if (remaining < 0) throw ApiFailure(400, json("code" to "INTERRUPTED"))
        output.write(buffer, 0, n)
    }
    if (remaining != 0L) throw ApiFailure(400, json("code" to "INTERRUPTED"))
}

internal data class ResourcePreview(val text: String = "", val bitmap: Bitmap? = null)

internal suspend fun ResourceClient.preview(card: MessageResource, item: ResourceItem, media: MediaStore? = null, session: String = ""): ResourcePreview {
    if (item.size_bytes > 1024 * 1024) throw ApiFailure(413, json("code" to "TOO_LARGE"))
    suspend fun content(): ByteArray {
        val output = java.io.ByteArrayOutputStream()
        read(card, item) { copyResource(it, output, item.size_bytes) }
        return output.toByteArray()
    }
    val bytes = if (item.isHTML && media != null) media.load(MediaRef(session, card, item), true, ::content) else content()
    val png = bytes.size >= 8 && bytes.copyOf(8).contentEquals(byteArrayOf(-119, 80, 78, 71, 13, 10, 26, 10))
    val jpeg = bytes.size >= 3 && bytes[0] == (-1).toByte() && bytes[1] == (-40).toByte() && bytes[2] == (-1).toByte()
    if (png || jpeg) {
        val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
        if (options.outMimeType !in setOf("image/png", "image/jpeg") || minOf(options.outWidth, options.outHeight) < 1)
            throw ApiFailure(415, json("code" to "UNSUPPORTED"))
        val dimension = maxOf(options.outWidth, options.outHeight)
        if (dimension > 4096) throw ApiFailure(413, json("code" to "TOO_LARGE"))
        options.inJustDecodeBounds = false
        options.inSampleSize = when {
            dimension > 2048 -> 4
            dimension > 1024 -> 2
            else -> 1
        }
        return ResourcePreview(bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
            ?: throw ApiFailure(415, json("code" to "UNSUPPORTED")))
    }
    val source = runCatching {
        Charsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes)).toString()
            .also { text -> require(text.none { it.isISOControl() && !it.isWhitespace() }) }
    }.getOrElse { throw ApiFailure(415, json("code" to "UNSUPPORTED")) }
    return ResourcePreview(text = source)
}

// Bound each text layout even for a one-line document. Keep all UTF-16 pairs intact.
internal fun resourceTextBlocks(source: String) = buildList {
    var start = 0
    while (start < source.length) {
        var end = minOf(start + 4096, source.length)
        if (end < source.length && source[end].isLowSurrogate()) end--
        add(source.substring(start, end))
        start = end
    }
}

internal fun resourceError(e: Exception) = resourceError((e as? ApiFailure)?.body?.str("code").orEmpty())
internal fun resourceError(code: String) = when (code) {
    "BUSY" -> "设备忙，请稍后重试" to "Device busy. Try again later."
    "CLOUD_STORAGE_QUOTA_EXCEEDED" -> "个人云空间不足，请清理文件后重试" to "Personal cloud storage is full. Delete files and try again."
    "NODE_OFFLINE" -> "来源设备离线" to "Source offline"
    "FILE_CHANGED" -> "文件已改动" to "File changed"
    "NOT_FOUND" -> "文件已失效" to "File unavailable"
    "ACCESS_REVOKED" -> "访问权限已撤销" to "Access revoked"
    "TOO_LARGE" -> "文件过大" to "File too large"
    "UNSUPPORTED" -> "不支持预览，请下载" to "No preview. Download instead."
    "CONFLICT" -> "状态已变更" to "Status changed"
    "INTERRUPTED" -> "传输中断" to "Interrupted"
    "CANCELED" -> "已取消" to "Canceled"
    "SOURCE_RETAINED" -> "已送达，源文件保留" to "Delivered, source retained"
    "DELIVERY_UNKNOWN" -> "送达未确认，请先核对接收目录" to "Delivery unconfirmed. Check the receiving folder first."
    else -> "操作失败" to "Operation failed"
}
