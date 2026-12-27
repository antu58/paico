package com.paico.mobile

import android.app.ActivityManager
import android.graphics.ImageDecoder
import android.graphics.drawable.AnimatedImageDrawable
import android.os.PowerManager
import android.widget.ImageView
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.MotionDurationScale
import androidx.compose.ui.platform.*
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

internal enum class PaiMotion { Work, Ponder, Nap }

internal fun Bot.canAnimate() = protected && (avatarId == SoftAvatarCatalog.ELLA_ID ||
    avatarId.startsWith("jelly:1:6068DE:0:-3300:-1600:") && jellyPhoto(avatarId) != null)

internal fun paiMotion(
    bot: String, owner: String?, sessions: List<Conversation>, workspace: Workspace,
    replying: (String) -> Boolean
): PaiMotion? {
    fun owns(row: Conversation) = row.botId == bot && (row.userId.isEmpty() || row.userId == owner)
    // An execution may arrive before its session. Never override a known ownership mismatch.
    fun accepts(id: String?) = sessions.none { it.id == id && !owns(it) }
    fun executing(status: String) = status == "queued" || status == "running"
    if (workspace.workers.any { it.bot_id == bot && executing(it.status) && accepts(it.session_id) })
        return PaiMotion.Work
    for (order in workspace.collaborations) {
        if (!executing(order.status)) continue
        if (order.to_bot_id == bot && accepts(order.target_session_id)) return PaiMotion.Work
        if (order.expect_reply && sessions.any { it.id == order.origin_session_id && owns(it) }) return PaiMotion.Work
    }
    var thinking = false
    for (row in sessions) {
        if (!owns(row)) continue
        val activity = row.runtimeActivity
        if ((activity?.running_workers ?: 0) > 0 || (activity?.active_collaborations ?: 0) > 0) return PaiMotion.Work
        if (activity?.active_turn == true || !row.activeTurnId.isNullOrBlank() || replying(row.id)) thinking = true
    }
    return if (thinking) PaiMotion.Ponder else null
}

@Composable
internal fun PaiHeaderAvatar(model: AppModel, member: Bot) = key(model.topics, member.id, member.avatarId) {
    val context = LocalContext.current
    val name = model.memberName(member)
    val focused = LocalWindowInfo.current.isWindowFocused
    val allowed = remember { member.canAnimate() &&
        context.getSystemService(ActivityManager::class.java)?.isLowRamDevice != true }
    val active = allowed && model.foreground && focused && model.hosts?.sync?.isOffline(member) != true &&
        !model.globalSearchOpen && model.taskDetail == null && model.railMenu == null
    val scale = rememberCoroutineScope().coroutineContext[MotionDurationScale]
    val enabled = active && scale?.scaleFactor != 0f && remember(active) {
        context.getSystemService(PowerManager::class.java)?.isPowerSaveMode != true
    }
    Box(Modifier.size(84.dp, 56.dp).testTag("pai-header").paiStatus(model, member)
        .semantics { contentDescription = name }, contentAlignment = Alignment.Center) {
        val animation = if (enabled) {
            val activity by remember {
                derivedStateOf {
                    paiMotion(member.id, model.workspaceAccount?.user_id, model.book.sessions, model.workspace) {
                        model.streamRow(it)?.ended == false && model.liveChatStreams.entries[it]?.stream?.botId == member.id
                    }
                }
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
