package com.paico.mobile

import com.google.gson.JsonObject

const val CLOUD_UPLOAD_TARGET = "cloud"
internal const val MAX_CHAT_DEVICE_FILES = 10

data class DeviceFileRef(val node_id: String, val device_name: String, val name: String, val path: String,
                         val size_bytes: Long, val is_directory: Boolean = false) {
    internal val key get() = node_id to path
    internal fun label(english: Boolean) = if (node_id == CLOUD_UPLOAD_TARGET) {
        if (english) "Personal Cloud Space" else "个人云空间"
    } else device_name
    internal companion object {
        fun from(row: JsonObject) = DeviceFileRef(row.str("node_id"), row.str("device_name"), row.str("name"),
            row.str("path"), row.str("size_bytes").toLongOrNull() ?: 0L, row.str("is_directory") == "true")
    }
}

internal val Node.isUploadComputer get() = owned == true && !isCloud && !isTemporary &&
    node_id != CLOUD_UPLOAD_TARGET && !node_id.startsWith("browser-") && supports_file_transfer == true && device_type in setOf("desktop", "server")

internal fun projectedUploadTarget(snapshot: JsonObject, previous: String, full: Boolean) =
    if (full || snapshot.has("default_upload_node_id")) snapshot.str("default_upload_node_id") else previous

internal fun validUploadName(name: String) = name.isNotEmpty() && name == name.trim() &&
    name != "." && name != ".." && name.toByteArray().size <= 255 &&
    name.none { it == '/' || it == '\\' || it.isISOControl() }

internal fun cloudFileReceipt(row: JsonObject, session: String, size: Long, preview: Boolean = false): DeviceFileRef {
    val ref = DeviceFileRef.from(row)
    val sessionFormat = if (preview) Regex("[A-Za-z0-9_-]{1,64}") else Regex("[0-9a-f]{32}")
    require(ref.node_id == CLOUD_UPLOAD_TARGET && row.str("is_directory") == "false" &&
        row.get("is_directory")?.let { it.isJsonPrimitive && it.asJsonPrimitive.isBoolean } == true &&
        row.get("size_bytes")?.let { it.isJsonPrimitive && it.asJsonPrimitive.isNumber } == true &&
        ref.device_name.isNotBlank() && ref.device_name.length <= 128 && ref.device_name.none { it.isISOControl() } &&
        session.matches(sessionFormat) && validUploadName(ref.name) &&
        ref.path == "/uploads/$session/${ref.name}" && ref.size_bytes == size && size > 0)
    return ref
}

internal fun computerFileReceipt(row: TransferRecord, node: Node, size: Long): DeviceFileRef {
    val path = requireNotNull(row.saved_path)
    val name = path.substringAfterLast('/').substringAfterLast('\\')
    require(row.status == "completed" && row.target_node_id == node.node_id && row.file_size == size && size > 0 &&
        (path.startsWith("/") || Regex("^[A-Za-z]:[/\\\\]").containsMatchIn(path)) &&
        path.length <= 2048 && path.none { it.isISOControl() } && validUploadName(name))
    return DeviceFileRef(node.node_id, node.displayName, name, path, size)
}

internal fun cloudUploadError(error: Exception, english: Boolean): String {
    fun text(zh: String, en: String) = if (english) en else zh
    val failure = error as? ApiFailure
    return when {
        failure?.body?.str("code") == "CLOUD_STORAGE_QUOTA_EXCEEDED" || failure?.status == 507 ->
            text("个人云空间不足，无法上传文件。", "Personal Cloud Space is full. Could not upload the file.")
        failure?.status == 413 -> text("单个文件不能超过 20 MB。", "Files must be 20 MB or smaller.")
        failure?.status == 429 -> text("个人云空间正忙，请稍后重试。", "Personal Cloud Space is busy. Try again shortly.")
        failure?.status == 503 -> text("个人云空间暂时不可用，请稍后重试。", "Personal Cloud Space is unavailable. Try again shortly.")
        failure?.status == 400 -> text("无法上传此文件，请重新选择。", "Could not upload this file. Choose it again.")
        else -> text("上传到个人云空间失败，请稍后重试。", "Upload to Personal Cloud Space failed. Try again shortly.")
    }
}

internal fun uniqueUploadName(name: String, exists: (String) -> Boolean): String {
    val dot = name.lastIndexOf('.')
    val stem = if (dot > 0) name.substring(0, dot) else name
    val ext = if (dot > 0) name.substring(dot) else ""
    var next = name
    var index = 1
    while (exists(next)) next = "$stem (${index++})$ext"
    return next
}
