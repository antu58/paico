package com.paico.mobile

import android.app.ActivityManager
import android.content.res.AssetManager
import android.graphics.Bitmap
import android.os.PowerManager
import android.os.SystemClock
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.MotionDurationScale
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.*
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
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
    Box(Modifier.size(84.dp, 63.dp).testTag("pai-header").paiStatus(model, member)
        .semantics { contentDescription = name }, contentAlignment = Alignment.BottomCenter) {
        val image = if (enabled && appearance != null) {
            val activity by remember {
                derivedStateOf {
                    paiMotion(member.id, model.workspaceAccount?.user_id, model.book.sessions, model.workspace) { chat ->
                        model.streamRow(chat.id)
                        model.liveChatStreams
                    }
                }
            }
            key(activity) { portrait(context.assets, appearance, activity ?: PaiMotion.Nap) }
        } else null
        if (image != null) {
            image.Draw()
        } else Box(Modifier.size(84.dp, 56.dp), contentAlignment = Alignment.Center) {
            Avatar(model, member, 48.dp)
        }
    }
}

internal class PaiPortrait(frames: PaiFrames, private val motion: PaiMotion) {
    private val bitmap = Bitmap.createBitmap(frames.pixels, frames.width, frames.height, Bitmap.Config.ARGB_8888).asImageBitmap()
    private val aspect = frames.aspect
    private val extent = frames.extent

    @Composable fun Draw() {
        Image(bitmap, null, contentScale = ContentScale.FillBounds,
            modifier = Modifier.size(56.dp * aspect, 56.dp * extent).testTag("pai-motion-$motion"))
    }
}

@Composable
private fun portrait(assets: AssetManager, look: PaiAppearance, motion: PaiMotion): PaiPortrait? {
    val image by produceState<PaiPortrait?>(null) {
        val nap = motion == PaiMotion.Nap
        fun read(name: String) = assets.open("motion/$name.pma").use { it.readBytes() }
        try {
            do {
                if (nap) delay(60_000)
                withContext(Dispatchers.Default) {
                    PaiFrames(read(motion.name.lowercase()), look,
                        if (look.ornament > 0) read("ornament-${look.ornament}") else null)
                }.use { frames ->
                    do {
                        for (index in 0 until frames.count) {
                            val start = SystemClock.uptimeMillis()
                            val (next, duration) = withContext(Dispatchers.Default) {
                                val ms = frames.frame(index)
                                PaiPortrait(frames, motion) to ms
                            }
                            value = next
                            delay(maxOf(1, start + duration - SystemClock.uptimeMillis()))
                        }
                    } while (!nap)
                }
                value = null
            } while (nap)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            value = null // A missing or incomplete pack keeps the original photo.
        }
    }
    return image
}
