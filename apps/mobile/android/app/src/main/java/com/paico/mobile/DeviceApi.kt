package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.isActive
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.coroutines.channels.ReceiveChannel
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.io.File
import java.io.InputStream
import java.security.MessageDigest
import java.util.Base64
import java.util.concurrent.TimeUnit

internal const val CHUNK_SIZE = 64 * 1024
internal fun ByteArray.hex() = joinToString("") { "%02x".format(it) }
internal fun sha256(input: InputStream): String = input.use {
    val digest = MessageDigest.getInstance("SHA-256")
    val buffer = ByteArray(64 * 1024)
    while (true) {
        val count = it.read(buffer)
        if (count < 0) break
        digest.update(buffer, 0, count)
    }
    digest.digest().hex()
}
internal fun File.sha256() = sha256(inputStream())

data class AndroidDevice(val installation: String, val name: String, val namespace: String = "", val osVersion: String? = null) {
    // Stable within one installation/account/gateway, separate across accounts and environments.
    fun id(subject: String): String = "android-" + MessageDigest.getInstance("SHA-256")
        .digest("$namespace:$installation:$subject".toByteArray()).hex().take(48)
    fun payload(subject: String) = json(
        "node_id" to id(subject), "name" to name, "device_type" to "android",
        "os_version" to osVersion,
        "supports_agents" to false, "supports_file_transfer" to true,
        "supports_terminal" to false, "supports_remote_desktop" to false,
        "mcp_capabilities" to emptyList<String>()
    )
}

data class TransferIceServer(val urls: List<String>, val username: String? = null, val credential: String? = null) {
    override fun toString() = "TransferIceServer(urlCount=${urls.size})"
}

data class TransferRecord(
    val id: String, val target_node_id: String, val file_name: String, val file_size: Long,
    val sha256: String, val status: String = "connecting", val source_node_id: String? = null,
    val source_name: String? = null, val target_name: String? = null, val bytes_transferred: Long? = null,
    val saved_path: String? = null, val error_message: String? = null,
    val ice_servers: List<TransferIceServer>? = null
) {
    val fraction get() = if (file_size <= 0L) 1f else ((bytes_transferred ?: 0L).toDouble() / file_size).coerceIn(0.0, 1.0).toFloat()
    val percent get() = if (file_size <= 0L) 100 else (((bytes_transferred ?: 0L).toDouble() / file_size).coerceIn(0.0, 1.0) * 100).toInt()
    val active get() = status == "connecting" || status == "transferring"
}
data class TransferSignal(val seq: Int, val signal: JsonObject)
class IntegrityFailure : Exception()

class DeviceApi(internal val auth: AuthClient) {
    private val gateway get() = auth.gateway
    private val http = OkHttpClient.Builder().followRedirects(false).followSslRedirects(false)
        .connectTimeout(15, TimeUnit.SECONDS).readTimeout(30, TimeUnit.SECONDS).build()
    private fun path(id: String) = "/api/v1/transfers/" + enc(id)
    private fun request(path: String) = Request.Builder().url(gateway.transport + path).apply {
        gateway.hostHeader?.let { header("Host", it) }
    }
    suspend fun list(node: String) = auth.request("/api/v1/transfers?node_id=" + enc(node)).asJsonArray.map { it.asJsonObject.decode<TransferRecord>() }
    suspend fun get(id: String) = auth.request(path(id)).asJsonObject.decode<TransferRecord>()
    suspend fun create(source: String, target: String, name: String, length: Long, digest: String, chat: Selection? = null) =
        auth.request("/api/v1/transfers", "POST", json("source_node_id" to source, "target_node_id" to target, "file_name" to name,
            "file_size" to length, "sha256" to digest).apply {
            if (chat != null) { addProperty("bot_id", chat.bot); addProperty("session_id", chat.conversation) }
        }).asJsonObject.decode<TransferRecord>()
    suspend fun signal(id: String, signal: JsonObject) { auth.request(path(id) + "/signals", "POST", signal) }
    suspend fun signals(id: String, after: Int) = auth.request(path(id) + "/signals?after=$after").asJsonArray
        .map { it.asJsonObject.decode<TransferSignal>() }.sortedBy { it.seq }
    suspend fun fail(id: String, reason: String? = null, canceled: Boolean) {
        failRequest(id, reason, canceled)
    }
    internal suspend fun failReceipt(id: String, reason: String, canceled: Boolean): TransferRecord =
        failRequest(id, reason, canceled).asJsonObject.decode<TransferRecord>()
    private suspend fun failRequest(id: String, reason: String?, canceled: Boolean) =
        auth.request(path(id) + "/fail", "POST", transferFailurePayload(reason, canceled))
    suspend fun renew(node: String, connection: String) {
        auth.request("/api/v1/nodes/${enc(node)}/renew-connection", "POST", json("connection_id" to connection))
    }
    internal fun nodeSocket(token: String, listener: WebSocketListener) =
        http.newWebSocket(request("/ws/node").header("Authorization", "Bearer $token").build(), listener)

    suspend fun ticket(node: String, kind: String): String {
        require(kind in listOf("terminal", "desktop"))
        return auth.request("/api/v1/nodes/${enc(node)}/session-ticket", "POST", json("kind" to kind))
            .asJsonObject.str("ticket").also { require(it.isNotBlank()) }
    }
    internal fun socket(node: String, kind: String, ticket: String, listener: WebSocketListener, login: String? = null): WebSocket {
        require(kind in listOf("terminal", "desktop"))
        val builder = request("/ws/$kind/${enc(node)}?ticket=${enc(ticket)}" + (login?.let { "&login=${enc(it)}" } ?: ""))
        if (kind == "desktop") builder.header("Sec-WebSocket-Protocol", "binary")
        return http.newWebSocket(builder.build(), listener)
    }
    fun close() {
        http.dispatcher.cancelAll()
        http.connectionPool.evictAll()
    }
}

/** SSE wakes this loop immediately, with a short fallback only during an active handshake. */
internal suspend fun awaitPeerSignals(
    wake: ReceiveChannel<Unit>, active: () -> Boolean,
    fetch: suspend (Int) -> List<TransferSignal>, accept: (JsonObject) -> Unit,
    fallbackMs: Long = SIGNAL_FALLBACK_MS,
    connecting: () -> Boolean = { true }
) {
    var cursor = 0
    while (currentCoroutineContext().isActive && active()) {
        try {
            for (signal in fetch(cursor).sortedBy { it.seq }) {
                if (!active()) return
                if (signal.seq > cursor) {
                    accept(signal.signal)
                    cursor = signal.seq
                }
            }
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) {
            // A transient signal GET error is not fatal; the peer has its own handshake deadline.
        }
        if (active()) {
            if (connecting()) withTimeoutOrNull(fallbackMs) { wake.receive() }
            else wake.receive() // During file transfer, fetch late ICE only on SSE invalidation.
        }
    }
}

internal fun transferFailurePayload(reason: String?, canceled: Boolean): JsonObject =
    if (canceled) json("canceled" to true) else json("reason" to requireNotNull(reason).also { require(it.isNotBlank()) }, "canceled" to false)

internal object TerminalProtocol {
    fun input(text: String) = json("type" to "terminal_input", "data" to Base64.getEncoder().encodeToString(text.toByteArray())).toString()
    fun resize(rows: Int, cols: Int) = json("type" to "terminal_resize", "rows" to rows, "cols" to cols).toString()
    fun close() = json("type" to "terminal_close").toString()
    fun output(frame: JsonObject): ByteArray? =
        if (frame.str("type") == "terminal_output") Base64.getDecoder().decode(frame.str("data")) else null
}
