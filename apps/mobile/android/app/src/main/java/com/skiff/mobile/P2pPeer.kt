package com.skiff.mobile

import android.content.Context
import android.util.Log
import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import org.webrtc.*
import java.io.File
import java.io.IOException
import java.nio.ByteBuffer
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

internal val DEFAULT_STUN = listOf("stun:stun.miwifi.com:3478", "stun:stun.cloudflare.com:3478")
private val stunUrl = Regex("stuns?:[^\\s/?#@]+")
private fun configuredStun(raw: String?) = raw.orEmpty().split(',', '\n').map(String::trim).filter(String::isNotEmpty)
internal fun validStunConfig(raw: String) = configuredStun(raw).let { it.size <= 8 && it.all(stunUrl::matches) }
internal fun stunServers(raw: String?): List<String> = configuredStun(raw).filter(stunUrl::matches).distinct().ifEmpty { DEFAULT_STUN }

internal const val SIGNAL_FALLBACK_MS = 300L
internal const val HANDSHAKE_TIMEOUT_MS = 25_000L

internal fun terminalIceState(state: PeerConnection.IceConnectionState) =
    state == PeerConnection.IceConnectionState.FAILED || state == PeerConnection.IceConnectionState.CLOSED

/** A blank candidate is end-of-candidates; malformed individual candidates are not fatal. */
internal fun remoteIceCandidate(signal: JsonObject): IceCandidate? {
    val candidate = signal.obj("candidate") ?: throw IllegalArgumentException("Missing ICE candidate")
    val sdp = candidate.str("candidate")
    if (sdp.isBlank()) return null
    require(sdp.startsWith("candidate:") && sdp.length <= 4096)
    val index = candidate.str("sdpMLineIndex").toInt()
    require(index in 0..65535)
    return IceCandidate(candidate.str("sdpMid"), index, sdp)
}

internal fun TransferRecord.iceServers(fallback: List<String>) =
    (ice_servers ?: fallback.map { TransferIceServer(listOf(it)) }).map { server ->
        PeerConnection.IceServer.builder(server.urls)
            .setUsername(server.username.orEmpty()).setPassword(server.credential.orEmpty()).createIceServer()
    }

internal class RtcFactory(context: Context, private val servers: List<String>) : AutoCloseable {
    private val factory: PeerConnectionFactory
    init {
        PeerConnectionFactory.initialize(PeerConnectionFactory.InitializationOptions.builder(context.applicationContext)
            .createInitializationOptions())
        factory = PeerConnectionFactory.builder().createPeerConnectionFactory()
    }
    fun peer(record: TransferRecord, observer: PeerConnection.Observer): PeerConnection {
        val config = PeerConnection.RTCConfiguration(record.iceServers(servers))
        config.sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
        config.iceTransportsType = PeerConnection.IceTransportsType.ALL
        return requireNotNull(factory.createPeerConnection(config, observer))
    }
    override fun close() = factory.dispose()
}

private open class SdpCallback : SdpObserver {
    override fun onCreateSuccess(sdp: SessionDescription) {}
    override fun onSetSuccess() {}
    override fun onCreateFailure(error: String) {}
    override fun onSetFailure(error: String) {}
}
private suspend fun PeerConnection.describe(offer: Boolean): SessionDescription = suspendCancellableCoroutine { c ->
    val callback = object : SdpCallback() {
        override fun onCreateSuccess(sdp: SessionDescription) { if (c.isActive) c.resume(sdp) }
        override fun onCreateFailure(error: String) { if (c.isActive) c.resumeWithException(IllegalStateException("WebRTC SDP: $error")) }
    }
    if (offer) createOffer(callback, MediaConstraints()) else createAnswer(callback, MediaConstraints())
}
private suspend fun PeerConnection.setDescription(sdp: SessionDescription, local: Boolean) = suspendCancellableCoroutine<Unit> { c ->
    val callback = object : SdpCallback() {
        override fun onSetSuccess() { if (c.isActive) c.resume(Unit) }
        override fun onSetFailure(error: String) { if (c.isActive) c.resumeWithException(IllegalStateException("WebRTC SDP: $error")) }
    }
    if (local) setLocalDescription(callback, sdp) else setRemoteDescription(callback, sdp)
}

/**
 * One reliable ordered DataChannel per transfer. Signaling contains only SDP/ICE;
 * file bytes never enter REST or the node socket. All protocol jobs run in a
 * child scope, so terminal status or socket loss cancels the whole generation.
 */
internal class P2pPeer(
    owner: CoroutineScope, factory: RtcFactory, val record: TransferRecord,
    private val source: File?, private val temporary: File,
    private val publish: (File) -> String,
    private val emit: suspend (JsonObject) -> Unit,
    private val progress: (Long) -> Unit,
    private val opened: () -> Unit,
    private val finish: (String?, Throwable?) -> Unit
) : AutoCloseable {
    private val job = SupervisorJob(owner.coroutineContext[Job])
    private val scope = CoroutineScope(owner.coroutineContext + job)
    private val localSignals = Channel<JsonObject>(Channel.UNLIMITED)
    private val remoteSignals = Channel<JsonObject>(Channel.UNLIMITED)
    private val received = Channel<Pair<Boolean, ByteArray>>(128)
    private val buffered = Channel<Unit>(Channel.CONFLATED)
    private val channelReady = CompletableDeferred<Unit>()
    val channelOpen get() = channelReady.isCompleted
    private val remoteIce = mutableListOf<IceCandidate>()
    private val localIce = mutableListOf<JsonObject>()
    private var remoteSet = false
    private var localSet = false
    private var channel: DataChannel? = null
    private var terminal = false
    private var started = false
    private var closed = false
    private var lastActivity = android.os.SystemClock.elapsedRealtime()
    private fun failed(error: Throwable = IllegalStateException("Peer connection failed")) {
        if (!closed && !terminal) { terminal = true; finish(null, error) }
    }
    private fun done(path: String) {
        if (!closed && !terminal) { terminal = true; finish(path, null) }
    }
    private fun guarded(block: suspend () -> Unit) = scope.launch {
        // Let the owner register this peer before an immediate callback can finish it.
        yield()
        try { block() } catch (e: TimeoutCancellationException) { failed(TransferException(if (channelOpen) TransferProblem.Timeout else TransferProblem.HandshakeTimeout, e)) } catch (e: CancellationException) { throw e } catch (e: Exception) { failed(e) }
    }
    private val peer = factory.peer(record, object : PeerConnection.Observer {
        override fun onSignalingChange(state: PeerConnection.SignalingState) {}
        override fun onIceConnectionChange(state: PeerConnection.IceConnectionState) {
            if (terminalIceState(state)) scope.launch { failed(TransferException(TransferProblem.Disconnected)) }
        }
        override fun onIceConnectionReceivingChange(receiving: Boolean) {}
        override fun onIceGatheringChange(state: PeerConnection.IceGatheringState) {}
        override fun onIceCandidate(candidate: IceCandidate) {
            if (candidate.sdp.isBlank()) return
            scope.launch {
                if (closed || terminal) return@launch
                val message = json("type" to "ice_candidate", "candidate" to json("candidate" to candidate.sdp,
                    "sdpMid" to candidate.sdpMid, "sdpMLineIndex" to candidate.sdpMLineIndex))
                if (localSet) localSignals.trySend(message) else localIce.add(message)
            }
        }
        override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>) {}
        override fun onAddStream(stream: MediaStream) {}
        override fun onRemoveStream(stream: MediaStream) {}
        override fun onDataChannel(data: DataChannel) { scope.launch { attach(data) } }
        override fun onRenegotiationNeeded() {}
        override fun onAddTrack(receiver: RtpReceiver, streams: Array<out MediaStream>) {}
    })
    init {
        guarded { for (signal in localSignals) emit(signal) }
        guarded { for (signal in remoteSignals) handle(signal) }
        guarded { withTimeout(HANDSHAKE_TIMEOUT_MS) { channelReady.await() } }
        guarded {
            channelReady.await()
            // A dead DataChannel or a peer that stops mid-transfer must not
            // leave a permanent active row; progress resets this idle deadline.
            while (!terminal) {
                delay(15_000)
                if (android.os.SystemClock.elapsedRealtime() - lastActivity > 60_000) {
                    failed(TransferException(TransferProblem.Timeout)); break
                }
            }
        }
        if (source != null) guarded {
            attach(requireNotNull(peer.createDataChannel("skiff-file", DataChannel.Init().apply { ordered = true })))
            description(true)
        }
    }
    fun accept(signal: JsonObject) { if (!closed && !terminal) remoteSignals.trySend(signal) }
    private suspend fun description(offer: Boolean) {
        val desc = peer.describe(offer)
        peer.setDescription(desc, true)
        localSignals.send(json("type" to if (offer) "offer" else "answer", "sdp" to desc.description))
        localSet = true
        localIce.forEach { localSignals.send(it) }
        localIce.clear()
    }
    private suspend fun handle(signal: JsonObject) {
        when (signal.str("type")) {
            "offer", "answer" -> {
                val offer = signal.str("type") == "offer"
                require(offer == (source == null))
                val sdp = signal.str("sdp")
                require(sdp.startsWith("v=0") && sdp.length <= 32 * 1024)
                if (remoteSet) return
                peer.setDescription(SessionDescription(if (offer) SessionDescription.Type.OFFER else SessionDescription.Type.ANSWER, sdp), false)
                remoteSet = true
                remoteIce.forEach(::addRemoteIce)
                remoteIce.clear()
                if (offer) description(false)
            }
            "ice_candidate" -> {
                try {
                    val ice = remoteIceCandidate(signal) ?: return
                    if (remoteSet) addRemoteIce(ice)
                    else if (remoteIce.size < 128) remoteIce.add(ice)
                    else Log.w("SkiffP2P", "Ignoring excess remote ICE candidate")
                } catch (_: Exception) {
                    Log.w("SkiffP2P", "Ignoring malformed remote ICE candidate")
                }
            }
            "cancel" -> failed(IllegalStateException("Transfer cancelled"))
        }
    }
    private fun addRemoteIce(candidate: IceCandidate) {
        if (!runCatching { peer.addIceCandidate(candidate) }.getOrDefault(false))
            Log.w("SkiffP2P", "Ignoring rejected remote ICE candidate")
    }
    private fun attach(data: DataChannel) {
        if (closed || terminal || channel != null || data.label() != "skiff-file") {
            data.close(); data.dispose()
            if (!closed && !terminal) failed()
            return
        }
        channel = data
        fun state() {
            if (closed || terminal) return
            when (data.state()) {
                DataChannel.State.OPEN -> {
                    if (started) return
                    started = true
                    lastActivity = android.os.SystemClock.elapsedRealtime()
                    channelReady.complete(Unit)
                    opened()
                    guarded { if (source != null) sendFile(data, source) else receiveFile(data) }
                }
                DataChannel.State.CLOSED -> failed(TransferException(TransferProblem.Disconnected))
                else -> Unit
            }
        }
        data.registerObserver(object : DataChannel.Observer {
            override fun onBufferedAmountChange(previousAmount: Long) { buffered.trySend(Unit) }
            override fun onStateChange() { scope.launch { state() } }
            override fun onMessage(buffer: DataChannel.Buffer) {
                val length = buffer.data.remaining()
                if (length > CHUNK_SIZE || length == 0) { scope.launch { failed(IntegrityFailure()) }; return }
                val bytes = ByteArray(length).also { buffer.data.get(it) }
                if (received.trySend(buffer.binary to bytes).isFailure) scope.launch { failed(IllegalStateException("Peer receive buffer overflow")) }
            }
        })
        state()
    }
    private suspend fun send(data: DataChannel, bytes: ByteArray, binary: Boolean) {
        while (data.bufferedAmount() > 512 * 1024) withTimeout(60_000) { buffered.receive() }
        if (data.state() != DataChannel.State.OPEN || !data.send(DataChannel.Buffer(ByteBuffer.wrap(bytes), binary)))
            throw TransferException(TransferProblem.Disconnected)
        lastActivity = android.os.SystemClock.elapsedRealtime()
    }
    private suspend fun sendJson(data: DataChannel, frame: JsonObject) = send(data, frame.toString().toByteArray(), false)
    private suspend fun sendFile(data: DataChannel, file: File) {
        sendJson(data, json("type" to "metadata", "file_name" to record.file_name, "file_size" to record.file_size, "sha256" to record.sha256))
        file.inputStream().use { stream ->
            val buffer = ByteArray(CHUNK_SIZE)
            var count = 0L
            while (true) {
                val n = try { withContext(Dispatchers.IO) { stream.read(buffer) } }
                catch (e: IOException) { throw TransferException(TransferProblem.ReadFile, e) }
                if (n < 0) break
                send(data, buffer.copyOf(n), true)
                count += n
                progress(count)
            }
            check(count == record.file_size)
        }
        sendJson(data, json("type" to "end"))
        val (binary, bytes) = withTimeout(60_000) { received.receive() }
        require(!binary)
        val result = JsonParser.parseString(String(bytes, Charsets.UTF_8)).asJsonObject
        if (result.str("type") == "completed" && result.str("saved_path").isNotBlank()) done(result.str("saved_path"))
        else throw IntegrityFailure()
    }
    private suspend fun receiveFile(data: DataChannel) {
        val verifier = try { withContext(Dispatchers.IO) { ReceiveVerifier(record, temporary.outputStream().buffered()) } }
        catch (e: IOException) { throw TransferException(TransferProblem.SaveFile, e) }
        try {
            while (true) {
                val (binary, bytes) = received.receive()
                lastActivity = android.os.SystemClock.elapsedRealtime()
                val end = try {
                    withContext(Dispatchers.IO) {
                        if (binary) { verifier.binary(bytes); false }
                        else verifier.control(JsonParser.parseString(String(bytes, Charsets.UTF_8)).asJsonObject)
                    }
                } catch (e: IOException) { throw TransferException(TransferProblem.SaveFile, e) }
                progress(verifier.bytes)
                if (end) break
            }
        } finally { withContext(NonCancellable + Dispatchers.IO) { verifier.close() } }
        val path = try { withContext(Dispatchers.IO) { publish(temporary) } }
        catch (e: CancellationException) { throw e }
        catch (e: Exception) { throw TransferException(TransferProblem.SaveFile, e) }
        // Recipient is the authoritative completion source. WS is sent before
        // teardown; the DataChannel acknowledgement is an additional fast path.
        runCatching { sendJson(data, json("type" to "completed", "saved_path" to path)) }
        done(path)
    }
    override fun close() {
        if (closed) return
        closed = true
        job.cancel()
        channel?.unregisterObserver()
        channel?.close()
        channel?.dispose()
        peer.close()
        peer.dispose()
        source?.delete()
        temporary.delete()
    }
}
