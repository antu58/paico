package com.paico.mobile

import java.util.Base64

private val jellyHeader = Regex("jelly:1:([0-9A-F]{6}):[0-8]:(-?[0-9]{1,5}):(-?[0-9]{1,4}):")
// PNG signature, IHDR and 128 × 128 dimensions. Reject oversized images before decoding.
private val pngHeader = Base64.getDecoder().decode("iVBORw0KGgoAAAANSUhEUgAAAIAAAACA")

internal fun jellyPhoto(avatar: String, ella: Boolean = true): ByteArray? {
    if (!avatar.startsWith("jelly:") || avatar.length > 49152) return null
    val header = jellyHeader.matchAt(avatar, 0) ?: return null
    val (color, yaw, tilt) = header.destructured
    if ((!ella && color == "6068DE") || yaw.toInt() !in -18000..18000 || tilt.toInt() !in -9000..9000) return null
    val payload = avatar.substring(header.value.length)
    if (payload.length % 4 != 0) return null
    val bytes = try { Base64.getDecoder().decode(payload) } catch (_: IllegalArgumentException) { return null }
    return bytes.takeIf { it.size > 57 && pngHeader.indices.all { i -> bytes[i] == pngHeader[i] } }
}
