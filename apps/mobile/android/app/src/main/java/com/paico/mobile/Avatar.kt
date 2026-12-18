package com.paico.mobile

import android.content.ContentResolver
import android.database.ContentObserver
import android.graphics.BitmapFactory
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.provider.Settings
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.draw.scale
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

internal enum class AvatarVariant { Transparent, Circle }

/** Product identity is always the approved flat artwork, including active conversations. */
@Composable
internal fun Avatar(
    model: AppModel, name: String, avatarId: String, fileId: String, filename: String,
    size: Dp = 32.dp, modifier: Modifier = Modifier, variant: AvatarVariant = AvatarVariant.Transparent
) {
    val context = LocalContext.current
    val catalogue = model.softAvatarCatalog
    val id = catalogue.normalize(avatarId)
    val large = with(LocalDensity.current) { size.roundToPx() } > 256
    val local = remember(id, large, context.assets) {
        catalogue.flatBitmap(context.assets, id, large)
            ?: catalogue.flatBitmap(context.assets, id, false)
    }
    val remote by produceState<ImageBitmap?>(null, id, fileId, filename, local, model.preview) {
        value = if (local == null && catalogue.matchesFlatFile(id, filename)) model.avatarBytes(fileId, filename)?.let { bytes ->
            withContext(Dispatchers.IO) { BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap() }
        } else null
    }
    val fallback = remember(local, context.assets) {
        (local ?: catalogue.flatBitmap(context.assets, catalogue.defaultId, false))?.asImageBitmap()
    }
    val bitmap = remote ?: fallback
    val circle = variant == AvatarVariant.Circle
    Box(
        modifier.size(size).then(if (circle) Modifier.background(linear.paiAvatar, CircleShape) else Modifier),
        contentAlignment = Alignment.Center
    ) {
        if (bitmap != null) {
            Image(bitmap, null, Modifier.fillMaxSize().scale(if (circle) 0.86f else catalogue.transparentScale(id)), contentScale = ContentScale.Fit)
        } else {
            Text(name.take(1).uppercase().ifBlank { "?" }, fontWeight = FontWeight.SemiBold,
                color = linear.muted, style = MaterialTheme.typography.labelSmall)
        }
    }
}

/** Retained for dedicated future 3D placements. Ordinary identity never registers with EGL. */
@Composable
internal fun AnimatedSoftAvatar(
    model: AppModel, name: String, avatarId: String, fileId: String, filename: String,
    size: Dp = 32.dp, modifier: Modifier = Modifier,
    animated: Boolean = false, state: SoftAvatarState = SoftAvatarState.Idle, picker: Boolean = false
) {
    val context = LocalContext.current
    val catalog = model.softAvatarCatalog
    if (catalog.normalize(avatarId) == SoftAvatarCatalog.ELLA_ID) {
        Avatar(model, name, avatarId, fileId, filename, size, modifier)
        return
    }
    val avatar = catalog.avatar(avatarId)
    val fileOnly = avatarId.isBlank() && filename.isNotBlank()
    val dynamic = animated && !fileOnly
    val local = remember(avatar.id, dynamic, context.assets) {
        catalog.bitmap(context.assets, avatar.id, large = dynamic)
            ?: catalog.bitmap(context.assets, avatar.id, large = false)
    }
    val remote by produceState<ImageBitmap?>(null, fileId, filename, local, fileOnly, model.preview) {
        value = if (fileOnly || local == null) model.avatarBytes(fileId, filename)?.let { bytes ->
            withContext(Dispatchers.IO) { BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap() }
        } else null
    }
    val localImage = remember(local) { local?.asImageBitmap() }
    val fallback = remote ?: localImage
    Box(modifier.size(size), contentAlignment = Alignment.Center) {
        if (dynamic && fallback != null) {
            DynamicAvatar(model, avatar, size, state, picker, fallback)
        } else if (fallback != null) {
            Image(fallback, null, Modifier.fillMaxSize(), contentScale = ContentScale.Fit)
        } else {
            Text(name.take(1).uppercase().ifBlank { "?" }, fontWeight = FontWeight.SemiBold,
                color = linear.muted, style = MaterialTheme.typography.labelSmall)
        }
    }
}

/** One observer, even while all 24 picker targets are composed. Main-thread only. */
private object AvatarMotion {
    var enabled by mutableStateOf(true)
        private set
    private var users = 0
    private var resolver: ContentResolver? = null
    private val observer = object : ContentObserver(Handler(Looper.getMainLooper())) {
        override fun onChange(selfChange: Boolean) { refresh() }
    }
    private fun refresh() {
        enabled = runCatching {
            Settings.Global.getFloat(resolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) != 0f
        }.getOrDefault(true)
    }
    fun acquire(contentResolver: ContentResolver) {
        if (users++ == 0) {
            resolver = contentResolver
            refresh()
            runCatching {
                contentResolver.registerContentObserver(Settings.Global.getUriFor(Settings.Global.ANIMATOR_DURATION_SCALE), false, observer)
            }
        }
    }
    fun release() {
        if (--users == 0) {
            runCatching { resolver?.unregisterContentObserver(observer) }
            resolver = null
        }
    }
}

@Composable
private fun DynamicAvatar(model: AppModel, avatar: SoftAvatar, size: Dp, state: SoftAvatarState,
                          picker: Boolean, fallback: ImageBitmap) {
    val context = LocalContext.current
    val pixels = with(LocalDensity.current) { size.roundToPx() }.coerceIn(1, if (picker) 128 else 512)
    var visible by remember { mutableStateOf(false) }
    var frame by remember(avatar.id, pixels) { mutableStateOf<ImageBitmap?>(null, neverEqualPolicy()) }
    var target by remember { mutableStateOf<SoftAvatarGlRenderer.Target?>(null) }
    DisposableEffect(context) {
        AvatarMotion.acquire(context.contentResolver)
        onDispose { AvatarMotion.release() }
    }
    // MainActivity drives foreground from ON_RESUME/ON_PAUSE; disposal also
    // unregisters targets when the screen or dialog leaves composition.
    val running = visible && model.foreground && AvatarMotion.enabled
    DisposableEffect(running, avatar.id, pixels) {
        if (running) {
            target = SoftAvatarGlRenderer.register(context, avatar, pixels, state,
                onFrame = { frame = it.asImageBitmap() }, onFailure = { frame = null })
        }
        onDispose {
            target?.close()
            target = null
            frame = null
        }
    }
    SideEffect { target?.state = state }
    Image(if (running) frame ?: fallback else fallback, null,
        Modifier.fillMaxSize().onGloballyPositioned {
            val bounds = it.boundsInWindow()
            visible = it.isAttached && bounds.width > 0 && bounds.height > 0
        }, contentScale = ContentScale.Fit)
}

@Composable
internal fun rememberSoftAvatarState(model: AppModel, member: Bot, conversation: Conversation?): SoftAvatarState {
    val feedback = conversation?.id?.let { model.avatarFeedback[it] }
    // Expire the two transient expressions with a one-shot timer, not a poll.
    var timestamp by remember(conversation?.id) { mutableLongStateOf(0L) }
    val now = maxOf(SystemClock.elapsedRealtime(), timestamp)
    val expiry = feedback?.expiry(now)
    LaunchedEffect(expiry) {
        if (expiry != null) {
            delay((expiry - SystemClock.elapsedRealtime()).coerceAtLeast(0))
            timestamp = SystemClock.elapsedRealtime()
        }
    }
    val live = conversation?.id?.let { model.liveChatStreams.entries[it] }
    val activeLive = live?.takeUnless { it.ended }
    val workers = model.workspace.workers
    val working = if (conversation != null) {
        conversation.workerRows(workers.associateBy { it.id }).values.any { it.status == "running" || it.status == "queued" }
    } else workers.any { it.bot_id == member.id && it.status in setOf("running", "queued") }
    return softAvatarState(
        pendingSend = model.avatarSendPending(member.id, conversation?.id),
        needsYou = conversation?.needsYou == true,
        activeTurnId = activeLive?.stream?.turnId ?: conversation?.activeTurnId,
        liveText = activeLive?.stream?.text?.isNotEmpty() == true,
        workerRunning = working, feedback = feedback, now = now
    )
}
