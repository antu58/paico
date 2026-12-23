package com.paico.mobile

import android.content.ContentValues
import android.content.Context
import android.net.Uri
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.MediaStore
import com.google.gson.JsonObject
import java.io.File
import java.io.OutputStream
import java.security.MessageDigest


internal enum class TransferProblem(val zh: String, val en: String) {
    HandshakeTimeout("建立直连超时，请检查双方网络后重试。", "Direct connection timed out. Check both networks and try again."),
    Timeout("传输超时，请检查双方网络后重试。", "File transfer timed out. Check both networks and try again."),
    Disconnected("直连已中断，请检查双方网络后重试。", "Direct connection interrupted. Check both networks and try again."),
    NodeDisconnected("设备连接已断开，请重新连接后重试。", "Device connection lost. Reconnect and try again."),
    Integrity("文件校验失败，请重新发送。", "File verification failed. Send it again."),
    ReadFile("无法读取所选文件，请重新选择。", "Cannot read the selected file. Select it again."),
    SaveFile("无法保存接收的文件，请检查接收目录和可用空间。", "Cannot save the received file. Check the receiving folder and available space."),
    Offline("目标设备不可用，请确认设备在线后重试。", "Target device unavailable. Check that it is online and retry."),
    Rejected("目标设备暂时无法接收文件，请稍后重试。", "The target cannot accept the file right now. Try again later."),
    RemoteEnded("对方已结束传输。", "The other device ended the transfer."),
    Negotiation("无法建立直连，请检查双方网络后重试。", "Could not establish a direct connection. Check both networks and try again."),
    Failed("文件传输中断，请重新发送。", "File transfer interrupted. Send it again.");

    fun text(english: Boolean) = if (english) en else zh
}

internal fun transferFailureMessage(reason: String, english: Boolean): String {
    if (reason in listOf("connection_failed", "Direct connection failed. Check both networks and retry.",
            "Direct connection failed. Check both network connections and try again.",
            "点对点直连失败，请检查双方网络环境后重试", "点对点连接失败，请检查双方网络后重试。"))
        return if (english) "Direct connection failed. Check both networks and retry." else "点对点连接失败，请检查双方网络后重试。"
    TransferProblem.entries.firstOrNull { reason == it.zh || reason == it.en }?.let { return it.text(english) }
    if (reason == "Direct connection timed out.") return TransferProblem.HandshakeTimeout.text(english)
    if (reason.isNotBlank() && english != reason.any { it in '一'..'鿿' }) return reason
    return TransferProblem.Failed.text(english)
}

internal class TransferException(val problem: TransferProblem, cause: Throwable? = null) : Exception(problem.en, cause)

internal fun transferProblem(error: Throwable, connecting: Boolean): TransferProblem = when (error) {
    is TransferException -> error.problem
    is IntegrityFailure -> TransferProblem.Integrity
    is ApiFailure -> when {
        error.status == 409 && listOf(error.body.str("code"), error.body.str("error"), error.body.str("message"))
            .any { it.contains("NODE_OFFLINE", ignoreCase = true) } -> TransferProblem.Offline
        error.status == 409 -> TransferProblem.Rejected
        error.status == 404 || error.status == 403 -> TransferProblem.Offline
        else -> TransferProblem.NodeDisconnected
    }
    is java.io.IOException -> TransferProblem.NodeDisconnected
    else -> if (connecting) TransferProblem.Negotiation else TransferProblem.Failed
}

internal data class TransferIssue(val nodeId: String, val fileName: String, val problem: TransferProblem,
                                  val remoteReason: String? = null, val transferId: String? = null) {
    fun reason(english: Boolean) = remoteReason?.takeIf(String::isNotBlank)?.let { transferFailureMessage(it, english) } ?: problem.text(english)
}

internal fun List<TransferIssue>.replacing(issue: TransferIssue) = filterNot { it.nodeId == issue.nodeId } + issue
internal fun List<TransferIssue>.withoutIssue(nodeId: String) = filterNot { it.nodeId == nodeId }

internal fun transferStage(row: TransferRecord, english: Boolean): String {
    if (row.status == "connecting") return if (english) "Connecting directly…" else "正在建立直连…"
    val bytes = fileSizeLabel((row.bytes_transferred ?: 0L).coerceIn(0L, row.file_size.coerceAtLeast(0L)))
    val total = fileSizeLabel(row.file_size.coerceAtLeast(0L))
    return if (english) "Transferring ${row.percent}% ($bytes / $total)" else "传输中 ${row.percent}%（$bytes / $total）"
}

internal fun transferCompletedEvent(row: TransferRecord, localNode: String): WorkspaceEvent {
    val incoming = row.target_node_id == localNode
    val name = row.file_name
    val target = row.target_name.orEmpty()
    val source = row.source_name.orEmpty()
    val zh = if (incoming) (if (source.isBlank()) "已接收「$name」" else "已接收来自 $source 的「$name」")
        else "已发送「$name」到 ${target.ifBlank { "目标设备" }}"
    val en = if (incoming) (if (source.isBlank()) "Received “$name”" else "Received “$name” from $source")
        else "Sent “$name” to ${target.ifBlank { "target device" }}"
    return WorkspaceEvent("local-transfer-${row.id}", "toast", row.id,
        json("kind" to "transfer.completed", "resource_id" to row.id, "title" to zh, "title_en" to en))
}

internal fun safeFileName(input: String): String {
    val clean = input.substringAfterLast('/').substringAfterLast('\\')
        .filterNot { it.isISOControl() }.trim().takeUnless { it in listOf("", ".", "..") } ?: "received-file"
    var result = clean
    while (result.toByteArray().size > 220) result = result.substring(0, result.offsetByCodePoints(result.length, -1))
    return result.ifBlank { "received-file" }
}

internal fun distinctName(name: String, exists: (String) -> Boolean): String {
    val base = safeFileName(name)
    val dot = base.lastIndexOf('.').takeIf { it > 0 } ?: base.length
    var candidate = base
    var n = 1
    while (exists(candidate)) candidate = "${base.substring(0, dot)} (${n++})${base.substring(dot)}"
    return candidate
}

/** Accept exactly metadata, bounded binary frames, then end; never publish unverified bytes. */
internal class ReceiveVerifier(private val record: TransferRecord, private val output: OutputStream) : AutoCloseable {
    private val digest = MessageDigest.getInstance("SHA-256")
    var bytes = 0L
        private set
    private var metadata = false
    private var ended = false
    fun control(frame: JsonObject): Boolean {
        if (ended) throw IntegrityFailure()
        return when (frame.str("type")) {
            "metadata" -> {
                if (metadata || frame.str("file_name") != record.file_name ||
                    frame.str("file_size").toLongOrNull() != record.file_size ||
                    frame.str("sha256") != record.sha256) throw IntegrityFailure()
                metadata = true
                false
            }
            "end" -> {
                if (!metadata || bytes != record.file_size || digest.digest().hex() != record.sha256) throw IntegrityFailure()
                output.flush()
                ended = true
                true
            }
            else -> throw IntegrityFailure()
        }
    }
    fun binary(data: ByteArray) {
        if (!metadata || ended || data.isEmpty() || data.size > CHUNK_SIZE ||
            data.size.toLong() > record.file_size - bytes) throw IntegrityFailure()
        output.write(data)
        digest.update(data)
        bytes += data.size
    }
    override fun close() = output.close()
}

/** Publish only verified files. MediaStore creates a new row (never overwrites another
 * download); IS_PENDING hides incomplete copies. SAF uses a temporary document then rename. */
internal class DownloadPublisher(context: Context, private val storage: AppStorage = AppStorage.current(context),
                                private val mime: String = "application/octet-stream") {
    private val resolver = context.contentResolver
    @Synchronized fun publish(file: File, name: String, tree: String?): String =
        if (tree == null) downloads(name) { copy(file, it) } else document(file, name, Uri.parse(tree))

    fun saveResource(name: String, write: (OutputStream) -> Unit) = downloads(name) { uri ->
        resolver.openOutputStream(uri, "w")?.use(write) ?: error("Cannot write file")
    }

    private fun downloads(name: String, write: (Uri) -> Unit): String {
        val collection = MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY)
        val directory = "${Environment.DIRECTORY_DOWNLOADS}/${storage.downloads}/"
        val names = resolver.query(collection, arrayOf(MediaStore.MediaColumns.DISPLAY_NAME),
            "${MediaStore.MediaColumns.RELATIVE_PATH}=?", arrayOf(directory), null)?.use { cursor ->
            buildSet { while (cursor.moveToNext()) add(cursor.getString(0)) }
        }.orEmpty()
        val chosen = distinctName(name) { it in names }
        val uri = resolver.insert(collection, ContentValues().apply {
            put(MediaStore.MediaColumns.DISPLAY_NAME, chosen)
            put(MediaStore.MediaColumns.MIME_TYPE, mime)
            put(MediaStore.MediaColumns.RELATIVE_PATH, directory)
            put(MediaStore.MediaColumns.IS_PENDING, 1)
        }) ?: error("Cannot create download")
        try {
            write(uri)
            check(resolver.update(uri, ContentValues().apply { put(MediaStore.MediaColumns.IS_PENDING, 0) }, null, null) == 1)
            // Provider may further disambiguate a concurrent external insertion.
            val actual = resolver.query(uri, arrayOf(MediaStore.MediaColumns.DISPLAY_NAME), null, null, null)?.use {
                if (it.moveToFirst()) it.getString(0) else null
            } ?: chosen
            return "Downloads/${storage.downloads}/$actual"
        } catch (e: Exception) {
            runCatching { resolver.delete(uri, null, null) }
            throw e
        }
    }
    private fun document(file: File, name: String, tree: Uri): String {
        val parentId = DocumentsContract.getTreeDocumentId(tree)
        val parent = DocumentsContract.buildDocumentUriUsingTree(tree, parentId)
        val children = DocumentsContract.buildChildDocumentsUriUsingTree(tree, parentId)
        fun names() = resolver.query(children, arrayOf(DocumentsContract.Document.COLUMN_DISPLAY_NAME), null, null, null)?.use { cursor ->
            buildSet { while (cursor.moveToNext()) add(cursor.getString(0)) }
        }.orEmpty()
        val tmp = DocumentsContract.createDocument(resolver, parent, "application/octet-stream",
            ".skiff-${java.util.UUID.randomUUID()}.part") ?: error("Cannot create document")
        try {
            copy(file, tmp)
            val existing = names()
            val chosen = distinctName(name) { it in existing }
            val saved = DocumentsContract.renameDocument(resolver, tmp, chosen) ?: error("Cannot publish document")
            return saved.toString()
        } catch (e: Exception) {
            runCatching { DocumentsContract.deleteDocument(resolver, tmp) }
            throw e
        }
    }
    private fun copy(file: File, uri: Uri) {
        resolver.openOutputStream(uri, "w")?.use { output -> file.inputStream().use { it.copyTo(output) } }
            ?: error("Cannot write file")
    }
}

class DirectorySelection(private val read: () -> String?, private val write: (String?) -> Unit,
                         private val hasGrant: (String) -> Boolean) {
    fun current(): String? = read()?.takeIf { hasGrant(it) }
    fun choose(uri: String?) {
        require(uri == null || hasGrant(uri))
        write(uri)
    }
}
