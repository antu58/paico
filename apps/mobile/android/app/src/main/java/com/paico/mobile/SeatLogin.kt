package com.paico.mobile

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.*
import java.time.Instant

// Registered at build time. Neither a server response nor a renderer can grant a route.
internal typealias SeatSubscription = @androidx.compose.runtime.Composable (() -> Unit, () -> Unit) -> Unit
internal val seatSubscriptionRequests = AppEdition.subscriptions
private val subscriptionRoute = Regex("[A-Z]+ /api/[a-zA-Z0-9_~-]+(?:/[a-zA-Z0-9_~-]+)*")
internal fun Set<String>.permitsSubscription(path: String, method: String): Boolean {
    val key = "$method $path"
    return key in this && subscriptionRoute.matches(key)
}

internal const val SEAT_PATH = "/api/v1/seats"
internal fun JsonObject.seatRequired() = str("code") == "seat_pending" || str("error") == "seat_pending"

private fun JsonObject.text(key: String) = get(key)?.takeIf { it.isJsonPrimitive && it.asJsonPrimitive.isString }
    ?.asString?.takeIf { it.isNotBlank() }
private fun JsonObject.flag(key: String) = getAsJsonPrimitive(key).also { require(it.isBoolean) }.asBoolean

internal data class SeatDevice(
    val id: String, val name: String, val kind: String, val recommended: Boolean, val busy: Boolean,
    val connected: Boolean, val draining: Boolean, val lastUsed: Instant?
)
internal data class SeatSnapshot(val limit: Int, val devices: List<SeatDevice>, val waiting: String?)

private fun JsonObject.pendingSnapshot(): SeatSnapshot {
    val limit = getAsJsonPrimitive("limit").also { require(it.isNumber) }.asString.toInt()
    require(limit == 2 || limit == 4 || limit == 20)
    val devices = get("devices").asJsonArray.map {
        val row = it.asJsonObject
        val kind = requireNotNull(row.text("kind"))
        require(kind in setOf("phone", "tablet", "desktop", "web"))
        val state = row.text("seat_state")
        require(state == "active" || state == "draining")
        SeatDevice(requireNotNull(row.text("seat_id")), requireNotNull(row.text("name")),
            kind, row.flag("recommended"), row.flag("busy"), row.flag("connected"),
            state == "draining", row.text("last_used_at")?.let { date -> runCatching { Instant.parse(date) }.getOrNull() })
    }
    require(devices.distinctBy { it.id }.size == devices.size && devices.count { it.recommended } <= 3)
    val waiting = get("waiting")?.takeUnless { it.isJsonNull }?.asJsonObject?.let {
        require(it.text("seat_id") != null && it.text("reservation_id") != null)
        requireNotNull(it.text("name"))
    }
    return SeatSnapshot(limit, devices, waiting)
}

/** One instance per authenticated login. All state changes run on the model's main scope. */
internal class SeatLogin(
    private val scope: CoroutineScope, private val auth: AuthClient,
    private val ready: (Account) -> Unit, private val signedOut: (String) -> Unit
) {
    private val owner = auth.ownerGeneration
    private lateinit var account: Account
    private var attempt: String? = null
    private var admitted = false
    private var closed = false
    private var watching = false
    private var visible = false
    private var stream: Job? = null
    private var mutation: Job? = null
    private var read: Job? = null
    private val current get() = !closed && owner == auth.ownerGeneration
    private val listening get() = current && !cancelling
    var snapshot by mutableStateOf<SeatSnapshot?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var failed by mutableStateOf(false)
        private set
    var cancelling by mutableStateOf(false)
        private set

    internal val pending get() = listening && !admitted && snapshot != null

    internal suspend fun <T> whilePending(request: suspend () -> T): T {
        if (!pending) throw CancellationException()
        return try { request() } finally { if (!pending) throw CancellationException() }
    }

    suspend fun start(visible: Boolean) {
        this.visible = visible
        val token = auth.sessions.value ?: throw SessionExpired()
        auth.restricted = true
        token.cancellingSeat?.let {
            attempt = it
            cancelling = true
            failed = true
            return
        }
        val me = retryMobileRead("GET", false, { this.visible }) { auth.request("/api/me") }.asJsonObject
        if (!current) return
        account = Account(me.text("subject") ?: throw SessionExpired(), me.text("user_id") ?: throw SessionExpired(), token.email)
        if (!me.has("seat")) return admit()
        val seat = me.obj("seat") ?: throw SessionExpired()
        attempt = seat.text("attempt_id")
        when (seat.text("status")) {
            "active" -> admit()
            "pending" -> {
                auth.pendingSeat = this
                if (attempt != null) snapshot = runCatching { seat.pendingSnapshot() }.getOrNull()
                if (snapshot == null) load()
            }
            "evicted", "cancelled" -> return end(seat.str("reason"))
            else -> throw SessionExpired()
        }
        watching = true
        if (this.visible) watch()
    }

    private fun admit() {
        if (!listening || admitted) return
        admitted = true
        auth.pendingSeat = null
        auth.restricted = false
        snapshot = null
        ready(account)
    }

    private suspend fun accept(seat: JsonObject) {
        if (!listening) return
        val id = seat.text("attempt_id")
        when (seat.text("status")) {
            "evicted" -> end(seat.str("reason"))
            "cancelled" -> if (!admitted && id == attempt) end("")
            "pending" -> if (!admitted && id != null && (attempt == null || attempt == id)) {
                val next = seat.pendingSnapshot()
                if (snapshot?.waiting != null && next.waiting == null) return
                attempt = id
                snapshot = next
                failed = false
            }
            "active" -> if (id != null && id == attempt && seat.text("activation_id") != null) admit()
            else -> error("Invalid seat status")
        }
    }

    private suspend fun load() {
        try {
            accept(auth.seatRequest(owner))
            if (listening && !admitted && snapshot == null) failed = true
        } catch (e: CancellationException) { throw e }
        catch (e: Exception) {
            if (e is ApiFailure && e.status == 401) end("")
            else if (listening && !admitted) failed = true
        }
    }

    fun refresh() {
        if (!listening) return
        read?.cancel()
        read = scope.launch { load() }
    }

    fun foreground(visible: Boolean) {
        this.visible = visible
        stream?.cancel()
        if (visible && listening && watching) {
            refresh()
            watch()
        }
    }

    private fun watch() {
        if (!listening) return
        stream = scope.launch {
            var backoff = 500L
            while (isActive && listening) {
                try {
                    auth.seatFrames(owner).collect { frame ->
                        if (frame.event == "seat") {
                            accept(JsonParser.parseString(frame.data).asJsonObject)
                            backoff = 500L
                        }
                    }
                } catch (e: CancellationException) { throw e }
                catch (e: Exception) {
                    if (e is ApiFailure && e.status == 401) { end(""); return@launch }
                }
                delay(backoff)
                backoff = (backoff * 2).coerceAtMost(15_000)
                refresh()
            }
        }
    }

    fun swap(device: SeatDevice) {
        val id = attempt ?: return
        val page = snapshot ?: return
        if (!listening || admitted || busy || page.waiting != null || device.draining || device !in page.devices) return
        busy = true
        failed = false
        mutation = scope.launch {
            try {
                accept(auth.seatRequest(owner, "/swap", json("attempt_id" to id, "seat_id" to device.id)))
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                if (closed || cancelling || admitted) return@launch
                when ((e as? ApiFailure)?.status) {
                    409 -> load()
                    401 -> end("")
                    else -> failed = true
                }
            } finally { if (listening) busy = false }
        }
    }

    fun cancel() {
        if (!current || admitted || cancelling && busy) return
        cancelling = true
        busy = true
        failed = false
        stream?.cancel()
        read?.cancel()
        mutation?.cancel()
        mutation = scope.launch {
            try {
                val id = attempt ?: auth.seatRequest(owner).text("attempt_id")?.also { attempt = it } ?: error("Missing attempt")
                auth.markSeatCancellation(owner, id)
                try {
                    auth.seatRequest(owner, "/cancel", json("attempt_id" to id))
                } catch (e: ApiFailure) {
                    if (e.status != 409) throw e
                    if (!current) return@launch
                    auth.seatRequest(owner, "/logout", json())
                }
                if (current) auth.logout(owner)
                if (!closed && auth.expired) signedOut("")
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                if (e is ApiFailure && e.status == 401) end("")
                else if (current) { failed = true; busy = false }
            }
        }
    }

    suspend fun logout() {
        if (current && watching) {
            stream?.cancel()
            read?.cancel()
            auth.seatRequest(owner, "/logout", json())
        }
    }

    private suspend fun end(reason: String) {
        if (closed) return
        if (current) auth.restricted = true
        close()
        withContext(NonCancellable) {
            if (auth.clearSeatSession(owner)) signedOut(reason)
        }
    }

    fun close() {
        closed = true
        if (auth.pendingSeat === this) auth.pendingSeat = null
        stream?.cancel()
        mutation?.cancel()
        read?.cancel()
    }
}
