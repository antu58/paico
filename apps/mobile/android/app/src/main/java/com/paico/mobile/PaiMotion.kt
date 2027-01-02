package com.paico.mobile

import android.app.ActivityManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.PowerManager
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.layout.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.MotionDurationScale
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.*
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import kotlin.math.abs
import kotlin.math.tanh

internal enum class PaiMotion { Work, Ponder, Device }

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
    var device = false
    for (row in sessions) {
        if (!owns(row)) continue
        if ((row.runtimeActivity?.active_collaborations ?: 0) > 0) return PaiMotion.Work
        // The summary also counts tasks waiting for confirmation. Don't park
        // for a known question, but do cover jobs whose details haven't arrived.
        val workers = row.runtimeActivity?.running_workers ?: 0
        if (!device && workers > 0) device = workers > workspace.workers.count {
            it.session_id == row.id && it.status == "waiting_user"
        }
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
    if (thinking) return PaiMotion.Ponder
    if (device || workspace.workers.any {
            it.bot_id == bot && (it.status == "queued" || it.status == "running") &&
                (it.user_id.isNullOrEmpty() || it.user_id == owner) && accepts(it.session_id)
        }) return PaiMotion.Device
    return null
}

@Composable
internal fun portraitMotionEnabled(): Boolean {
    val context = LocalContext.current
    val scale = rememberCoroutineScope().coroutineContext[MotionDurationScale]
    val power = remember(context) { context.getSystemService(PowerManager::class.java) }
    var saving by remember(power) { mutableStateOf(power?.isPowerSaveMode == true) }
    DisposableEffect(context) {
        val listener = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) { saving = power?.isPowerSaveMode == true }
        }
        context.registerReceiver(listener, IntentFilter(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED))
        onDispose { context.unregisterReceiver(listener) }
    }
    return !saving && scale?.scaleFactor != 0f
}

private class PortraitHandle {
    var texture: JellyTexture? = null
}

/** Do not consume down or vertical motion. Once a horizontal drag wins, cancel
 * the click recognizer before it sees up, including on a quick return to center. */
private fun Modifier.turnPortrait(handle: PortraitHandle) = pointerInput(handle) {
    awaitEachGesture {
        val down = awaitFirstDown(requireUnconsumed = false)
        handle.texture?.poke()
        var dragging = false
        try {
            while (true) {
                val event = awaitPointerEvent(PointerEventPass.Initial)
                val move = event.changes.singleOrNull { it.id == down.id } ?: break
                if (!move.pressed || move.isConsumed) break
                val delta = move.position - down.position
                if (!dragging) {
                    if (delta.getDistance() < viewConfiguration.touchSlop) continue
                    if (abs(delta.y) >= abs(delta.x)) break
                    dragging = true
                }
                move.consume()
                handle.texture?.drag(.59f * tanh(delta.x / 70.dp.toPx()), .35f * tanh(delta.y / 60.dp.toPx()))
            }
        } finally {
            if (dragging) handle.texture?.releaseDrag()
        }
    }
}

@Composable
internal fun PaiHeaderAvatar(
    model: AppModel, member: Bot, paused: Boolean, diameter: Dp = 46.dp,
    action: String, open: () -> Unit
) = key(model.topics, member.id) {
    val context = LocalContext.current
    val name = model.memberName(member)
    val appearance = remember(member.avatar, member.avatar_filename, member.protected) {
        model.softAvatarCatalog.appearance(member)
    }
    val supported = remember(context) { context.getSystemService(ActivityManager::class.java)?.isLowRamDevice != true }
    val active = !paused && model.foreground && LocalWindowInfo.current.isWindowFocused &&
        !model.globalSearchOpen && model.taskDetail == null && model.railMenu == null
    val motion by remember {
        derivedStateOf {
            paiMotion(member.id, model.workspaceAccount?.user_id, model.book.sessions, model.workspace) { chat ->
                model.streamRow(chat.id)
                model.liveChatStreams
            }
        }
    }
    // Same Pai, same pose, even if Android replaces the texture or the outfit changes.
    val clock = remember { JellyTimeline(motion) }
    val handle = remember { PortraitHandle() }
    val hit = Modifier.clickable(role = Role.Button, onClickLabel = action,
        indication = null, interactionSource = null, onClick = open)
    Box(Modifier.size(48.dp).testTag("pai-header").paiStatus(model, member)
        .semantics { contentDescription = name }.turnPortrait(handle).then(hit),
        contentAlignment = Alignment.Center) {
        val drawing = Modifier.offset(y = (-4).dp)
        var failed by remember(appearance) { mutableStateOf(false) }
        if (!failed && supported && appearance != null && model.hosts?.sync?.isOffline(member) != true &&
            LocalView.current.isHardwareAccelerated && portraitMotionEnabled()) {
            key(appearance) {
                val px = with(LocalDensity.current) { diameter.toPx() }
                val tag = if (active) "pai-motion-${motion?.name ?: "Idle"}" else "pai-motion-paused"
                AndroidView(factory = {
                    JellyTexture(it, appearance, clock) { failed = true }.also { view -> handle.texture = view }
                }, modifier = drawing.requiredSize(88.dp).testTag(tag), onRelease = {
                    if (handle.texture === it) handle.texture = null
                }) { it.update(motion, active, px) }
            }
        } else Avatar(model, member, diameter, drawing.testTag("pai-still"), AvatarVariant.Header(appearance))
    }
}
