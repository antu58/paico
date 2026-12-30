package com.paico.mobile

import kotlinx.coroutines.*
import okhttp3.Response
import org.commonmark.node.Image
import org.commonmark.node.Link
import org.commonmark.node.Node as MarkdownNode
import java.io.Closeable
import java.io.DataInputStream
import java.nio.ByteBuffer
import java.nio.CharBuffer

private const val textLimit = 1 shl 20
private const val rangeSize = 256 shl 10

// Metadata may restrict a server grant, never create one.
internal val ResourceItem.previewKind: String?
    get() {
        if (size_bytes !in 0..(512L shl 20)) return null
        val kind = preview_kind?.takeIf { it in setOf("text", "markdown", "image", "video", "pdf") } ?: return null
        val type = mime_type.substringBefore(';').trim().lowercase()
        if (filename.substringAfterLast('.', "").lowercase() in setOf("htm", "html", "xhtm", "xhtml", "xml", "svg", "svgz", "xsl") ||
            type.endsWith("xml") || type == "text/html") return "text"
        return kind
    }

internal fun MessageResource.withPreviewTypes(fresh: MessageResource): MessageResource {
    require(fresh.kind == kind && fresh.id == id && fresh.rev >= rev)
    return copy(items = items.map { item ->
        if (item.preview_kind != null) item else fresh.items.find { it.copy(preview_kind = null) == item } ?: item
    })
}

internal fun filePreviewBlock(previous: Node?, current: Node?, online: Boolean): String? = when {
    previous != null && (current == null || previous.owned == true && current.owned != true) -> "ACCESS_REVOKED"
    !online || current?.online == false -> "NODE_OFFLINE"
    else -> null
}

internal fun Response.checkPreview(kind: String, size: Long, range: LongRange?) {
    val type = header("Content-Type")?.substringBefore(';')?.trim()?.lowercase()
    val valid = when (kind) {
        "text", "markdown" -> type == "text/plain"
        "image" -> type in setOf("image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp", "image/heic", "image/heif", "image/avif")
        "video" -> type in setOf("video/mp4", "video/quicktime", "video/webm")
        "pdf" -> type == "application/pdf"
        else -> false
    }
    if (!valid) throw ApiFailure(415, json("code" to "UNSUPPORTED"))
    if (range == null) require(code == 200)
    else checkRange(size, range)
}

internal fun Response.checkRange(size: Long, range: LongRange) {
    if (code != 206 || header("Content-Range") != "bytes ${range.first}-${range.last}/$size" ||
        header("Accept-Ranges") != "bytes" || body?.contentLength() != range.last - range.first + 1)
        throw ApiFailure(code, json("code" to "INTERRUPTED"))
}

internal data class FileText(val text: String, val truncated: Boolean)

internal suspend fun ResourceClient.previewText(card: MessageResource, file: ResourceItem): FileText {
    require(file.previewKind in setOf("text", "markdown"))
    lateinit var value: FileText
    readPreview(card, file, null) { input, header ->
        value = input.readFileText(header || file.size_bytes > textLimit)
    }
    return value
}

internal fun java.io.InputStream.readFileText(truncated: Boolean): FileText {
    val bytes = ByteArray(textLimit)
    var count = 0
    while (count < bytes.size) {
        val n = read(bytes, count, bytes.size - count)
        if (n < 0) break
        count += n
    }
    val output = CharBuffer.allocate(count)
    // Leave an incomplete final code point unread when the prefix is truncated.
    val result = Charsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes, 0, count), output, !truncated)
    if (result.isError) throw ApiFailure(415, json("code" to "UNSUPPORTED"))
    return FileText(output.flip().toString(), truncated)
}

// Parse bounded chunks. Strip all destinations before using the chat renderer.
internal fun fileMarkdown(source: String): List<MarkdownNode> {
    fun sanitize(node: MarkdownNode, depth: Int) {
        require(depth <= 32)
        when (node) {
            is Link -> node.destination = ""
            is Image -> node.destination = ""
        }
        generateSequence(node.firstChild) { it.next }.forEach { sanitize(it, depth + 1) }
    }
    val root = parseMarkdown(source)
    sanitize(root, 0)
    return generateSequence(root.firstChild) { it.next }.toList()
}

// Native decoders call this synchronously on their own threads. Keep at most one range.
internal class PreviewRanges(val size: Long, private val fetch: suspend (LongRange) -> ByteArray) : Closeable {
    constructor(client: ResourceClient, card: MessageResource, item: ResourceItem) : this(item.size_bytes, { range ->
        val data = ByteArray((range.last - range.first + 1).toInt())
        client.readPreview(card, item, range) { input, _ -> DataInputStream(input).readFully(data) }
        data
    })

    private val job = SupervisorJob()
    private var start = 0L
    private var chunk = ByteArray(0)

    @Synchronized fun read(position: Long, target: ByteArray, offset: Int, count: Int): Int {
        job.ensureActive()
        if (count == 0) return 0
        if (position >= size) return -1
        if (position !in start until start + chunk.size) {
            val length = minOf(size - position, rangeSize.toLong()).toInt()
            val next = try {
                runBlocking(job) { fetch(position until position + length).also { require(it.size == length) } }
            } catch (e: Exception) {
                close()
                throw e
            }
            job.ensureActive()
            start = position
            chunk = next
        }
        val index = (position - start).toInt()
        val copied = minOf(chunk.size - index, count)
        chunk.copyInto(target, offset, index, index + copied)
        return copied
    }

    override fun close() {
        job.cancel()
        synchronized(this) { chunk = ByteArray(0) }
    }
}
