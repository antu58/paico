package com.skiff.mobile

import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File
import java.util.UUID

internal const val MAX_ATTACHMENT_BYTES = 20 * 1024 * 1024
internal const val MAX_CHAT_IMAGE_BYTES = 40L * 1024 * 1024
internal const val MAX_CHAT_ATTACHMENTS = 5

data class AttachmentDraft(val localId: String, val filename: String, val sizeBytes: Long,
                           val attachment: Attachment? = null, val uploading: Boolean = true,
                           val error: String? = null, val sourceUri: Uri? = null)

internal data class IncomingAttachment(val localId: String = UUID.randomUUID().toString(), val uri: Uri,
                                       val filename: String, val size: Long, val mime: String)

internal fun attachmentLimit(code: String) = ApiFailure(413, json("code" to code))

// Match the supported raster formats. MIME from a document provider can be
// absent or wrong; use the header as a second preflight before uploading.
internal fun isChatImage(bytes: ByteArray): Boolean {
    fun prefix(vararg signature: Int) = bytes.size >= signature.size &&
        signature.indices.all { bytes[it].toInt() and 255 == signature[it] }
    return prefix(0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a) ||
        prefix(0xff, 0xd8, 0xff) || prefix(0x47, 0x49, 0x46, 0x38) ||
        (prefix(0x52, 0x49, 0x46, 0x46) && bytes.size >= 12 &&
            String(bytes, 8, 4, Charsets.US_ASCII) == "WEBP")
}
internal fun isChatImageMime(mime: String) = mime.substringBefore(';').lowercase() in
    setOf("image/png", "image/jpeg", "image/gif", "image/webp")

/** Local opened-file cache only. Draft references are restored from the server. */
internal class AttachmentDraftStore(private val storage: AppStorage) {
    private val prefs = storage.draftPreferences()
    private fun key(origin: String, subject: String) = sha256("$origin|$subject".byteInputStream())
    fun clear(origin: String, subject: String) {
        // Drop references left by older builds; the server retains the actual drafts.
        prefs.edit().remove(key(origin, subject)).apply()
        File(storage.attachments, key(origin, subject)).deleteRecursively()
    }
    private fun directory(origin: String, subject: String, sessionId: String) =
        File(storage.attachments, "${key(origin, subject)}/${sha256(sessionId.byteInputStream())}")
    fun clearSession(origin: String, subject: String, sessionId: String) {
        directory(origin, subject, sessionId).deleteRecursively()
    }
    fun write(origin: String, subject: String, sessionId: String, attachment: Attachment, bytes: ByteArray): File {
        val root = File(directory(origin, subject, sessionId), sha256(attachment.id.byteInputStream()))
        root.mkdirs()
        val filename = attachment.filename.substringAfterLast('/').substringAfterLast('\\')
            .replace(Regex("[\\p{Cntrl}]"), "_").take(150).takeIf { it.isNotBlank() && it != "." && it != ".." } ?: "attachment"
        return File(root, filename).apply { writeBytes(bytes) }
    }
}

internal suspend fun inspectAttachments(context: Context, uris: List<Uri>): List<IncomingAttachment> = withContext(Dispatchers.IO) {
    uris.map { uri ->
        require(uri.scheme == "content")
        var name = uri.lastPathSegment?.substringAfterLast('/') ?: "attachment"
        var size = -1L
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { cursor ->
            if (cursor.moveToFirst()) {
                val n = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                if (n >= 0 && !cursor.isNull(n)) name = cursor.getString(n)
                val s = cursor.getColumnIndex(OpenableColumns.SIZE)
                if (s >= 0 && !cursor.isNull(s)) size = cursor.getLong(s)
            }
        }
        if (size > MAX_ATTACHMENT_BYTES) throw attachmentLimit("ATTACHMENT_TOO_LARGE")
        IncomingAttachment(uri = uri, filename = name.substringAfterLast('/').ifBlank { "attachment" },
            size = size, mime = context.contentResolver.getType(uri) ?: "application/octet-stream")
    }
}

internal suspend fun readAttachment(context: Context, uri: Uri): ByteArray = withContext(Dispatchers.IO) {
    val bytes = requireNotNull(context.contentResolver.openInputStream(uri)).use { readBoundedAttachment(it) }
    require(bytes.isNotEmpty())
    bytes
}

internal fun readBoundedAttachment(stream: java.io.InputStream): ByteArray {
    val output = java.io.ByteArrayOutputStream()
    val buffer = ByteArray(64 * 1024)
    while (true) {
        val count = stream.read(buffer)
        if (count < 0) break
        if (output.size() + count > MAX_ATTACHMENT_BYTES) throw attachmentLimit("ATTACHMENT_TOO_LARGE")
        output.write(buffer, 0, count)
    }
    return output.toByteArray()
}
