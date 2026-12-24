package com.paico.mobile

import android.content.Context
import com.paico.networkbase.push.*
import java.net.URI
import java.util.Locale
import java.util.ServiceLoader
import kotlinx.coroutines.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

internal sealed interface SkiffPushLink {
    data object Home : SkiffPushLink
    data class Conversation(val bot: String, val session: String) : SkiffPushLink
    companion object {
        fun parse(raw: String?): SkiffPushLink {
            val uri = runCatching { URI(raw ?: "") }.getOrNull() ?: return Home
            if (uri.scheme != "skiff" || uri.host != "bot" || uri.rawUserInfo != null ||
                uri.port != -1 || uri.rawQuery != null || uri.rawFragment != null) return Home
            val parts = uri.path.orEmpty().split("/")
            if (parts.size != 4 || parts[0].isNotEmpty() || parts[2] != "session" ||
                !parts[1].matches(Regex("[A-Za-z0-9_-]+")) || !parts[3].matches(Regex("[A-Za-z0-9_-]+"))) return Home
            return Conversation(parts[1], parts[3])
        }
    }
}

/** A cold start keeps exactly one click pending until the real account is ready. */
internal class PushLinkQueue {
    private var pending: SkiffPushLink? = null
    fun submit(raw: String) { pending = SkiffPushLink.parse(raw) }
    fun take(signedIn: Boolean, preview: Boolean, ready: Boolean = true): SkiffPushLink? {
        if (!signedIn || !ready) return null
        val target = pending
        pending = null
        return target.takeUnless { preview }
    }
    fun restoreIfEmpty(target: SkiffPushLink) { if (pending == null) pending = target }
    fun clear() { pending = null }
}

internal enum class PushFailureAction { Home, OpenCached, Retry, KeepCurrent }

internal fun pushFailureAction(error: Exception, verifiedTarget: Boolean) = when {
    error is ApiFailure && error.status in setOf(403, 404) -> PushFailureAction.Home
    error is ApiFailure && error.status in 502..504 -> PushFailureAction.Retry
    error is java.io.IOException -> if (verifiedTarget) PushFailureAction.OpenCached else PushFailureAction.Retry
    else -> PushFailureAction.KeepCurrent
}

/** Official vendor modules may register adapters before account restore, or provide a
 * ServiceLoader implementation of PushChannelAdapter. No fake/default token is uploaded. */
object SkiffPushAdapters {
    private val adapters = mutableListOf<PushChannelAdapter>()
    @Synchronized fun register(adapter: PushChannelAdapter) {
        adapters.removeAll { it.channel == adapter.channel }
        adapters.add(adapter)
    }
    @Synchronized internal fun available(): List<PushChannelAdapter> =
        (runCatching { ServiceLoader.load(PushChannelAdapter::class.java).toList() }.getOrDefault(emptyList()) + adapters)
            .distinctBy { it.channel }
}

/** Serialize delayed vendor callbacks and DELETE so a previous login cannot rebind
 * the device after sign-out. The vendor callback may run on the Android main thread. */
internal class SkiffPushSession(
    private val context: Context?,
    private val scope: CoroutineScope,
    private val deviceId: String,
    private val gateway: Gateway,
    private val token: suspend () -> String,
    private val adapters: () -> List<PushChannelAdapter> = SkiffPushAdapters::available,
    private val manufacturer: () -> String = { android.os.Build.MANUFACTURER.orEmpty() },
    private val brand: () -> String = { android.os.Build.BRAND.orEmpty() },
    private val transport: PushHttpTransport = HttpURLConnectionPushTransport(5_000, 5_000)
) {
    private val lock = Mutex()
    @Volatile private var generation = 0L
    private var client: NetworkBasePushClient? = null
    private var adapter: PushChannelAdapter? = null

    fun login(userScope: String, preview: Boolean) {
        if (preview) return
        val epoch = ++generation
        val next = NetworkBasePushClient(
            PushConfig(gateway.transport + "/push", "skiff", deviceId,
                { runBlocking { token() } }, BuildConfig.VERSION_NAME, Locale.getDefault().toLanguageTag(), maxRetryAttempts = 1),
            adapters(), transport, manufacturerProvider = manufacturer, brandProvider = brand)
        client = next
        adapter = next.selectChannelAdapter(context)
        val selected = adapter ?: return
        selected.register(context, onToken = { raw ->
            if (raw.isNotBlank()) scope.launch(Dispatchers.IO) {
                lock.withLock {
                    if (generation == epoch) runCatching {
                        next.registerToken(selected.channel, selected.vendor, raw, userScope)
                    }
                }
            }
        }, onError = { /* Vendor failure must not block login. */ })
    }

    suspend fun logout() {
        ++generation
        val previous = client
        client = null
        adapter = null
        withContext(Dispatchers.IO) {
            lock.withLock { if (previous != null) runCatching { previous.unregister(context) } }
        }
    }

    fun abandon() { ++generation; client = null; adapter = null }
}
