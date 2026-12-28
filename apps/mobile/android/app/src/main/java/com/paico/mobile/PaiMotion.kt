package com.paico.mobile

import android.app.ActivityManager
import android.content.res.AssetManager
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.graphics.drawable.AnimatedImageDrawable
import android.os.PowerManager
import android.widget.ImageView
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.MotionDurationScale
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.*
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

internal enum class PaiMotion { Work, Ponder, Nap }

internal fun paiMotion(
    bot: String, owner: String?, sessions: List<Conversation>, workspace: Workspace,
    streams: (Conversation) -> LiveChatStreams = { LiveChatStreams() }
): PaiMotion? {
    if (workspace.account != null && workspace.account.user_id != owner) return null
    fun owns(row: Conversation) = row.botId == bot && row.deletingAt.isBlank() && (row.userId.isEmpty() || row.userId == owner)
    fun accepts(id: String?) = sessions.none { it.id == id && !owns(it) }
    if (workspace.schedules.any { it.running && it.executor_bot_id == bot &&
            (it.user_id.isEmpty() || it.user_id == owner) && accepts(it.session_id) }) return PaiMotion.Work
    for (order in workspace.collaborations) {
        if (order.status != "queued" && order.status != "running") continue
        if (order.to_bot_id == bot && accepts(order.target_session_id)) return PaiMotion.Work
        if (order.expect_reply && accepts(order.origin_session_id) &&
            (order.from_bot_id == bot || order.from_bot_id.isBlank() && sessions.any { it.id == order.origin_session_id && owns(it) }))
            return PaiMotion.Work
    }
    var thinking = false
    for (row in sessions) {
        if (!owns(row)) continue
        if ((row.runtimeActivity?.active_collaborations ?: 0) > 0) return PaiMotion.Work
        val chats = streams(row)
        val live = chats.entryFor(row)
        val turn = chats.foregroundTurn(row)
        if (turn == null) {
            if (row.activeTurnId == null && live == null && row.runtimeActivity?.active_turn == true) thinking = true
            continue
        }
        val steps = row.messages.filter { it.activityTurnId == turn }
        if (steps.any { it.task_card?.kind == "request" && it.task_card.to_kind == "device" }) continue
        if (steps.any { it.toolSteps?.lastOrNull()?.status == "running" }) return PaiMotion.Work
        if (live?.stream?.turnId == turn && live.stream.text.isNotBlank()) continue
        if (steps.any { it.toolSteps != null || it.role == "assistant" && it.task_card == null && it.question_card == null &&
                it.execution_route == null && it.text.isNotBlank() }) return PaiMotion.Work
        if (live?.stream?.turnId == turn && live.showedBody) continue
        // A missing cursor means that only the session summary has arrived.
        if (live == null && row.turnRevision != null && row.beforeCursor != null &&
            row.messages.none { it.role == "user" && it.turnId == turn }) return PaiMotion.Work
        thinking = true
    }
    return if (thinking) PaiMotion.Ponder else null
}

@Composable
internal fun PaiHeaderAvatar(model: AppModel, member: Bot, paused: Boolean) = key(model.topics, model.workspaceAccount?.user_id, member.id, member.avatar, member.avatar_filename, member.protected) {
    val context = LocalContext.current
    val name = model.memberName(member)
    val focused = LocalWindowInfo.current.isWindowFocused
    val appearance = remember { model.softAvatarCatalog.appearance(member) }
    val allowed = remember { appearance != null &&
        context.getSystemService(ActivityManager::class.java)?.isLowRamDevice != true }
    val active = allowed && !paused && model.foreground && focused && model.hosts?.sync?.isOffline(member) != true &&
        !model.globalSearchOpen && model.taskDetail == null && model.railMenu == null
    val scale = rememberCoroutineScope().coroutineContext[MotionDurationScale]
    val enabled = active && scale?.scaleFactor != 0f && remember(active) {
        context.getSystemService(PowerManager::class.java)?.isPowerSaveMode != true
    }
    Box(Modifier.size(84.dp, 56.dp).testTag("pai-header").paiStatus(model, member)
        .semantics { contentDescription = name }, contentAlignment = Alignment.Center) {
        val animation = if (enabled && appearance != null) {
            val activity by remember {
                derivedStateOf {
                    paiMotion(member.id, model.workspaceAccount?.user_id, model.book.sessions, model.workspace) { chat ->
                        // Observe visibility changes without subscribing to every text delta.
                        model.streamRow(chat.id)
                        model.liveChatStreams
                    }
                }
            }
            if (!appearance.original) {
                if (activity == PaiMotion.Work) WorkPortrait(context.assets, appearance) { Avatar(model, member, 48.dp) }
                else Avatar(model, member, 48.dp)
                return@Box
            }
            var nap by remember { mutableStateOf(false) }
            LaunchedEffect(activity) {
                nap = false
                while (activity == null) {
                    delay(60_000)
                    nap = true
                    delay(8_000)
                    nap = false
                }
            }
            activity ?: PaiMotion.Nap.takeIf { nap }
        } else null
        val height = with(LocalDensity.current) { 56.dp.roundToPx() }
        // Only the visible clip owns a native streaming decoder. Never cache a sequence of full bitmaps.
        val drawable = animation?.let { motion ->
            key(motion, height) {
                produceState<AnimatedImageDrawable?>(null) {
                    value = withContext(Dispatchers.IO) {
                        runCatching {
                            val source = ImageDecoder.createSource(context.assets, "motion/${motion.name.lowercase()}.webp")
                            ImageDecoder.decodeDrawable(source) { decoder, info, _ ->
                                if (height < info.size.height)
                                    decoder.setTargetSize(height * info.size.width / info.size.height, height)
                            } as? AnimatedImageDrawable
                        }.getOrNull()
                    }
                }.value
            }
        }
        if (drawable == null) Avatar(model, member, 48.dp)
        else {
            AndroidView(factory = { ImageView(it) }, modifier = Modifier.size(84.dp, 56.dp)
                .testTag("pai-motion-$animation"), update = { image ->
                if (image.drawable !== drawable) {
                    image.setImageDrawable(drawable)
                    drawable.repeatCount = if (animation == PaiMotion.Nap) 0 else AnimatedImageDrawable.REPEAT_INFINITE
                    drawable.start()
                }
            })
            DisposableEffect(drawable) { onDispose { drawable.stop() } }
        }
    }
}

// The bell and tentacles share G/B lighting at R=0. Keep accessories,
// eyes, screen and all alpha values unchanged, including partially covered edges.
internal fun workPixel(pixel: Int, rgb: Int): Int {
    if (pixel ushr 24 == 0 || pixel and 0xFF0000 != 0) return pixel
    val gain = pixel ushr 8 and 255
    val light = pixel and 255
    fun channel(shift: Int) = minOf(255, ((rgb ushr shift and 255) * gain + 64) / 128 + light) shl shift
    return (pixel and -0x1000000) or channel(16) or channel(8) or channel(0)
}

private const val FRAME_WIDTH = 288
private const val FRAME_HEIGHT = 192

private fun workAtlas(assets: AssetManager, appearance: WorkAppearance): ImageBitmap? {
    val (rgb, accessory) = appearance
    val options = BitmapFactory.Options().apply { inMutable = true; inPremultiplied = false }
    val image = assets.open("motion/work-$accessory.webp").use { BitmapFactory.decodeStream(it, null, options) } ?: return null
    val w = image.width
    val h = image.height
    if (w != FRAME_WIDTH * 8 || h != FRAME_HEIGHT * 6) return null
    // Read straight RGB, then write premultiplied pixels for Canvas, one strip at a time.
    val pixels = IntArray(w * FRAME_HEIGHT)
    for (y in 0 until h step FRAME_HEIGHT) {
        image.setPremultiplied(false)
        image.getPixels(pixels, 0, w, 0, y, w, FRAME_HEIGHT)
        for (i in pixels.indices) pixels[i] = workPixel(pixels[i], rgb)
        image.setPremultiplied(true)
        image.setPixels(pixels, 0, w, 0, y, w, FRAME_HEIGHT)
    }
    return image.asImageBitmap()
}

@Composable
private fun WorkPortrait(assets: AssetManager, appearance: WorkAppearance, fallback: @Composable () -> Unit) {
    val atlas by produceState<ImageBitmap?>(null) {
        value = withContext(Dispatchers.Default) { runCatching { workAtlas(assets, appearance) }.getOrNull() }
    }
    val image = atlas ?: return fallback()
    var frame by remember { mutableIntStateOf(0) }
    LaunchedEffect(image) {
        while (true) {
            delay(if (frame % 3 == 2) 84L else 83L)
            frame = (frame + 1) % 48
        }
    }
    Canvas(Modifier.size(84.dp, 56.dp).testTag("pai-motion-Work")) {
        drawImage(image, srcOffset = IntOffset(frame % 8 * FRAME_WIDTH, frame / 8 * FRAME_HEIGHT),
            srcSize = IntSize(FRAME_WIDTH, FRAME_HEIGHT), dstSize = IntSize(size.width.toInt(), size.height.toInt()))
    }
}
