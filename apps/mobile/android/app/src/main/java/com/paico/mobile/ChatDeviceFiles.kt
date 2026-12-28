package com.paico.mobile

import com.google.gson.JsonObject

internal const val MAX_CHAT_DEVICE_FILES = 10

data class DeviceFileRef(val node_id: String, val device_name: String, val name: String, val path: String,
                         val size_bytes: Long, val is_directory: Boolean = false, val cleared: Boolean? = null) {
    internal val key get() = node_id to path
    internal companion object {
        fun from(row: JsonObject) = DeviceFileRef(row.str("node_id"), row.str("device_name"), row.str("name"),
            row.str("path"), row.str("size_bytes").toLongOrNull() ?: 0L, row.str("is_directory") == "true",
            true.takeIf { row.str("cleared") == "true" })
    }
}

internal val Node.isUploadComputer get() = owned == true && !isCloud && !isTemporary &&
    !node_id.startsWith("browser-") && supports_file_transfer == true && device_type in setOf("desktop", "server")

internal fun Workspace.attachmentHost(botId: String): Node? {
    val target = bots.find { it.id == botId }?.host_node_id ?: return null
    return nodes.find { it.node_id == target && it.owned == true && !it.isTemporary && (it.isCloud || it.isUploadComputer) }
}

internal fun validUploadName(name: String) = name.isNotEmpty() && name == name.trim() &&
    name != "." && name != ".." && name.toByteArray().size <= 255 &&
    name.none { it == '/' || it == '\\' || it.isISOControl() }

internal fun computerFileReceipt(row: TransferRecord, node: Node, size: Long): DeviceFileRef {
    val path = requireNotNull(row.saved_path)
    val name = path.substringAfterLast('/').substringAfterLast('\\')
    require(row.status == "completed" && row.target_node_id == node.node_id && row.file_size == size && size > 0 &&
        (path.startsWith("/") || Regex("^[A-Za-z]:[/\\\\]").containsMatchIn(path)) &&
        path.length <= 2048 && path.none { it.isISOControl() } && validUploadName(name))
    return DeviceFileRef(node.node_id, node.displayName, name, path, size)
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
