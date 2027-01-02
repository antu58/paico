package com.paico.mobile

import java.util.Base64
import kotlin.math.abs

// Model-space width at the requested chat diameter, independent of the texture's overscan.
internal const val CHAT_PORTRAIT_SPAN = 2.1f

internal data class ChatPhotoFrame(val scale: Float, val x: Float, val y: Float)

/** Map the editor's transparent square onto the parked rig. Off-E shots use a
 * different target and may zoom out to keep the entire accessory in frame. */
internal fun chatPhotoFrame(look: PaiAppearance?): ChatPhotoFrame {
    var span = 2.472917f
    val anchor = if (look == null || look.yaw == -3300 && look.tilt == -1600) {
        JellyTransform.anchor.origin
    } else {
        val camera = JellyTransform.camera(look.yaw, look.tilt)
        val target = Point3(0f, 0f, .5271139f)
        if (look.ornament == 1) {
            // Only the earcups can exceed this span. Mirror their outer profile
            // without unpacking the editor mesh when GL is unavailable or disabled.
            for (side in intArrayOf(-1, 1)) for (p in earcup) {
                val v = camera.rotate(Point3(side * p.x, side * p.y, p.z) - target)
                span = maxOf(span, 2 * maxOf(abs(v.x), abs(v.y)) + .018f)
            }
        }
        camera * JellyTransform.artist.inverse() * JellyTransform.bind * target
    }
    return ChatPhotoFrame(span / CHAT_PORTRAIT_SPAN, anchor.x / CHAT_PORTRAIT_SPAN, -anchor.y / CHAT_PORTRAIT_SPAN)
}

// Support points from editor.html, ornament 1. JellySceneTest checks the fit
// against the full mesh, including views where the earcups extend vertically.
private val earcup = arrayOf(
    Point3(1.26883f, .053f, .33217f), Point3(1.26883f, -.11833f, .51608f),
    Point3(1.26883f, -.10233f, .36808f), Point3(1.26883f, .13508f, .46883f)
)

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
