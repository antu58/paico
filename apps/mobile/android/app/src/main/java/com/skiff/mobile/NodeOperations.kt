package com.skiff.mobile

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import android.widget.Toast
import android.util.Log
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.io.File
import kotlin.random.Random

/** Fence an observed deleted registration, even if a later snapshot reuses its ID. */
internal class DeviceRegistration(private val id: String, private val createdAt: String) {
    var active = true
        private set
    fun remove() { active = false }
    fun reconcile(nodes: List<Node>): Boolean {
        if (nodes.none { it.node_id == id && it.created_at == createdAt }) remove()
        return active
    }
}

internal fun registrationFrame(device: AndroidDevice, subject: String, userId: String): JsonObject {
    val caps = device.payload(subject).apply { remove("node_id"); remove("name") }
    return json("type" to "register", "user_id" to userId, "node_id" to device.id(subject),
        "name" to device.name, "os_version" to device.osVersion, "engines" to emptyList<String>(), "detected_engines" to emptyList<String>(), "capabilities" to caps)
}

class NodeOperations internal constructor(
    private val context: Context, private val scope: CoroutineScope, val localNode: String,
    private val device: AndroidDevice, private val subject: String, private val userId: String,
    val remote: DeviceApi?, val demo: Boolean, registrationCreatedAt: String,
    storage: AppStorage = AppStorage.current(context),
    private val onCompleted: (TransferRecord) -> Unit = {},
    private val isForeground: () -> Boolean = { true }
) {
    private val resolver = context.contentResolver
    private val prefs = storage.settings()
    private val root = storage.p2p.apply { deleteRecursively(); mkdirs() }
    private val publisher = DownloadPublisher(context, storage)
    private val registration = DeviceRegistration(localNode, registrationCreatedAt)
    private val dirKey = "receive_tree_$localNode"
    private val directory = DirectorySelection(
        { if (demo) null else prefs.getString(dirKey, null) },
        { prefs.edit().apply { if (it == null) remove(dirKey) else putString(dirKey, it) }.apply() },
        { raw -> resolver.persistedUriPermissions.any { it.uri.toString() == raw && it.isWritePermission } }
    )
    var stunConfig by mutableStateOf(prefs.getString("stun_servers", "").orEmpty())
        private set
    var tree by mutableStateOf(directory.current())
        private set
    var records by mutableStateOf<List<TransferRecord>>(emptyList())
        private set
    internal var issues by mutableStateOf<List<TransferIssue>>(emptyList())
        private set
    var uploading by mutableStateOf(false)
        private set
    var connected by mutableStateOf(false)
        private set
    private var socket: WebSocket? = null
    private var connectionId: String? = null
    private var socketJob: Job? = null
    private var syncJob: Job? = null
    private var actionJob: Job? = null
    private var closed = false
    private var factory: RtcFactory? = null
    private val peers = mutableMapOf<String, P2pPeer>()
    private val finishing = mutableSetOf<P2pPeer>()
    private val chatCompletions = mutableMapOf<String, CompletableDeferred<Unit>>()
    private val failureJobs = mutableSetOf<Job>()
    private val signalJobs = mutableMapOf<String, Job>()
    private val signalWaiters = mutableMapOf<String, Channel<Unit>>()
    private val pendingIce = mutableMapOf<String, MutableList<JsonObject>>()
    private val lastProgress = mutableMapOf<String, Long>()
    private val invalidations = SnapshotInvalidations()
    fun requestSync(signalChanged: Boolean = true) {
        if (closed || demo) return
        invalidations.request()
        if (signalChanged) signalWaiters.values.forEach { it.trySend(Unit) }
    }
    fun registrationRemoved() {
        registration.remove()
        peers.keys.toList().forEach { terminate(it, null, TransferException(TransferProblem.NodeDisconnected), report = true) }
        stop()
    }
    fun reconcileRegistration(nodes: List<Node>) {
        if (!registration.reconcile(nodes)) registrationRemoved()
    }
    fun start() {
        if (closed || demo || !registration.active || remote == null) return
        if (socketJob?.isActive != true) socketJob = scope.launch {
            var backoff = 250L
            var rejected: String? = null
            while (isActive && registration.active) {
                try {
                    val token = rejected?.let { remote.auth.renewRejectedToken(it) } ?: remote.auth.notificationToken()
                    rejected = null
                    connect(token) { rejected = token }
                    backoff = 250
                } catch (e: CancellationException) { throw e }
                catch (e: SessionExpired) { break }
                catch (_: Exception) { /* reconnect with the current bearer */ }
                finally {
                    socket?.cancel(); socket = null; connectionId = null; connected = false
                    pendingIce.clear()
                    // Server fences recipient transfers on every connection generation.
                    peers.keys.toList().forEach { terminate(it, null, TransferException(TransferProblem.NodeDisconnected), report = true) }
                }
                delay(backoff + Random.nextLong(backoff / 5 + 1))
                backoff = (backoff * 2).coerceAtMost(15_000)
            }
        }
        if (syncJob?.isActive != true) syncJob = scope.launch {
            invalidations.run(3_000, onError = {}) { sync() }
        }
    }
    private sealed interface SocketEvent {
        data object Open : SocketEvent
        data class Frame(val json: JsonObject) : SocketEvent
        data class End(val unauthorized: Boolean = false) : SocketEvent
    }
    private suspend fun connect(token: String, reject: () -> Unit) = coroutineScope {
        val api = requireNotNull(remote)
        val events = Channel<SocketEvent>(256)
        val ws = api.nodeSocket(token, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                webSocket.send(registrationFrame(device, subject, userId).toString())
                events.trySend(SocketEvent.Open)
            }
            override fun onMessage(webSocket: WebSocket, text: String) {
                val frame = runCatching { JsonParser.parseString(text).asJsonObject }.getOrNull() ?: return
                if (events.trySend(SocketEvent.Frame(frame)).isFailure) webSocket.cancel()
            }
            override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
                webSocket.close(1000, null); events.trySend(SocketEvent.End()); events.close()
            }
            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                events.trySend(SocketEvent.End(response?.code == 401)); events.close()
            }
        })
        socket = ws
        var heartbeat: Job? = null
        var renew: Job? = null
        try {
            for (event in events) when (event) {
                SocketEvent.Open -> Unit
                is SocketEvent.End -> { if (event.unauthorized) reject(); break }
                is SocketEvent.Frame -> {
                    val frame = event.json
                    when (frame.str("type")) {
                        "registered" -> {
                            if (frame.str("node_id") != localNode || frame.str("user_id") != userId) error("Incorrect node registration")
                            val id = frame.str("connection_id").ifBlank { error("Missing connection ID") }
                            connectionId = id; connected = true
                            heartbeat?.cancel()
                            heartbeat = launch {
                                while (isActive) {
                                    delay(15_000)
                                    if (!ws.send(json("type" to "heartbeat", "engines" to emptyList<String>(),
                                            "detected_engines" to emptyList<String>()).toString())) { ws.cancel(); break }
                                }
                            }
                            renew?.cancel()
                            renew = launch {
                                api.auth.sessions.collect { session ->
                                    if (session == null) { ws.cancel(); return@collect }
                                    if (session.token != token) {
                                        while (isActive && connectionId == id && api.auth.sessions.value?.token == session.token) {
                                            try { api.renew(localNode, id); break }
                                            catch (e: CancellationException) { throw e }
                                            catch (_: Exception) { delay(5_000) }
                                        }
                                    }
                                }
                            }
                            requestSync()
                        }
                        "transfer_signal" -> {
                            if (connected) handleIncoming(frame)
                        }
                    }
                }
            }
        } finally { heartbeat?.cancel(); renew?.cancel(); events.close(); ws.cancel() }
    }
    private fun ws(frame: JsonObject): Boolean = socket?.send(frame.toString()) == true
    private fun status(id: String, state: String, bytes: Long? = null, path: String? = null): Boolean {
        val transfer = json("id" to id, "status" to state).apply {
            if (bytes != null) addProperty("bytes_transferred", bytes)
            if (path != null) addProperty("saved_path", path)
        }
        return ws(json("type" to "transfer_status", "transfer" to transfer))
    }
    private fun handleIncoming(frame: JsonObject) {
        val transfer = frame.obj("transfer") ?: return
        val id = transfer.str("id").takeIf { it.isNotBlank() } ?: return
        val signal = frame.obj("signal") ?: return
        if (signal.str("type") == "cancel") {
            pendingIce.remove(id)
            terminate(id, null, TransferException(TransferProblem.RemoteEnded), report = false)
            requestSync()
            return
        }
        var peer = peers[id]
        if (peer == null) {
            if (signal.str("type") != "offer") {
                if (signal.str("type") == "ice_candidate" && pendingIce.size < 4) {
                    val pending = pendingIce.getOrPut(id) { mutableListOf() }
                    if (pending.size < 128) pending.add(signal)
                }
                return
            }
            val row = runCatching { transfer.decode<TransferRecord>() }.getOrNull() ?: return
            if (row.target_node_id != localNode || row.file_size < 0 || !transfer.str("sha256").matches(Regex("[a-f0-9]{64}"))) return
            try { peer = createPeer(row, null) }
            catch (e: Exception) {
                val problem = transferProblem(e, true)
                recordIssue(row, problem)
                reportFailure(id, problem, canceled = false)
                return
            }
            peer.accept(signal)
            pendingIce.remove(id)?.forEach(peer::accept)
        } else peer.accept(signal)
    }
    private fun replace(row: TransferRecord) {
        val index = records.indexOfFirst { it.id == row.id }
        val next = if (index < 0) records + row else records.map { if (it.id == row.id) row else it }
        if (next != records) records = next
    }
    private fun createPeer(row: TransferRecord, source: File?): P2pPeer {
        val rtc = factory ?: RtcFactory(context, stunServers(stunConfig)).also { factory = it }
        val api = requireNotNull(remote)
        val receiving = source == null
        val temporary = File.createTempFile("incoming-", ".part", root)
        val peer = try {
            P2pPeer(scope, rtc, row, source, temporary, publish = { file -> publisher.publish(file, row.file_name, directory.current()) },
                emit = { signal ->
                    if (receiving) check(ws(json("type" to "transfer_signal", "transfer" to json("id" to row.id), "signal" to signal)))
                    else api.signal(row.id, signal)
                }, progress = { count -> advance(row.id, count, receiving) },
                opened = {
                    records.firstOrNull { it.id == row.id }?.let { replace(it.copy(status = "transferring")) }
                    if (receiving) status(row.id, "transferring", 0)
                    signalWaiters[row.id]?.trySend(Unit)
                },
                finish = { path, failure -> terminate(row.id, path, failure, report = true) })
        } catch (e: Exception) { temporary.delete(); throw e }
        peers[row.id] = peer
        dismissIssue(counterpart(row))
        replace(row)
        if (!receiving) startSignalLoop(peer)
        return peer
    }
    private fun advance(id: String, count: Long, receiving: Boolean) {
        val row = records.firstOrNull { it.id == id } ?: return
        val now = android.os.SystemClock.elapsedRealtime()
        if (count != row.file_size && now - (lastProgress[id] ?: 0L) < 200) return
        lastProgress[id] = now
        replace(row.copy(status = "transferring", bytes_transferred = maxOf(row.bytes_transferred ?: 0, count)))
        if (receiving) status(id, "transferring", count)
    }
    private suspend fun sync() {
        val api = remote ?: return
        tree = directory.current()
        val started = peers.toMap()
        val snapshot = api.list(localNode).associateBy { it.id }
        for ((id, peer) in started) {
            val row = snapshot[id]
            if (peers[id] !== peer) continue
            if (row == null || !row.active) {
                terminate(id, row?.saved_path, if (row?.status == "completed") null else TransferException(TransferProblem.RemoteEnded),
                    report = false, remoteReason = row?.error_message)
                continue
            }
            val current = records.firstOrNull { it.id == id } ?: continue
            replace(current.copy(bytes_transferred = maxOf(current.bytes_transferred ?: 0, row.bytes_transferred ?: 0)))
        }
        // A cancel signal may arrive before the REST snapshot carrying its actual reason.
        // Do not restore an issue the user has already dismissed or replaced.
        issues = issues.map { issue ->
            val reason = snapshot[issue.transferId]?.error_message?.trim()?.take(1024)
            if (issue.problem == TransferProblem.RemoteEnded && issue.remoteReason.isNullOrBlank() && !reason.isNullOrBlank())
                issue.copy(remoteReason = reason) else issue
        }
    }

    /** Only in-flight outgoing handshakes poll; late ICE and list syncing stay SSE-driven. */
    private fun startSignalLoop(peer: P2pPeer) {
        val api = remote ?: return
        val id = peer.record.id
        val wake = Channel<Unit>(Channel.CONFLATED)
        signalWaiters[id] = wake
        signalJobs[id] = scope.launch {
            awaitPeerSignals(wake, { peers[id] === peer }, { api.signals(id, it) }, peer::accept,
                connecting = { !peer.channelOpen })
        }
    }
    private fun stopSignalLoop(id: String) {
        signalJobs.remove(id)?.cancel()
        signalWaiters.remove(id)?.cancel()
    }

    private fun counterpart(row: TransferRecord) =
        if (row.target_node_id == localNode) row.source_node_id?.takeUnless(String::isBlank) ?: localNode else row.target_node_id
    fun dismissIssue(nodeId: String) { issues = issues.withoutIssue(nodeId) }
    private fun recordIssue(row: TransferRecord, problem: TransferProblem, remoteReason: String? = null) {
        recordIssue(TransferIssue(counterpart(row), row.file_name, problem, remoteReason?.trim()?.take(1024), row.id))
    }
    private fun recordIssue(issue: TransferIssue) {
        if (closed || demo) return
        issues = issues.replacing(issue)
        postBackgroundNotice(issue.fileName, issue.reason(english()))
    }
    private fun reportFailure(id: String, problem: TransferProblem, canceled: Boolean) {
        val api = remote ?: return
        if (closed) return
        val job = scope.launch(start = CoroutineStart.LAZY) {
            try {
                repeat(3) { attempt ->
                    try {
                        api.fail(id, reason = problem.text(english()), canceled = canceled)
                        return@launch
                    } catch (e: CancellationException) { throw e }
                    catch (e: ApiFailure) {
                        if (e.status < 500) return@launch
                    } catch (_: Exception) { /* transient network failure */ }
                    if (attempt < 2) delay(300L * (attempt + 1))
                }
                Log.w("SkiffP2P", "Could not report transfer termination")
            } finally { requestSync() }
        }
        failureJobs.add(job)
        job.invokeOnCompletion { failureJobs.remove(job) }
        job.start()
    }
    fun targetUnavailable(target: String) {
        recordIssue(TransferIssue(target, "", TransferProblem.Offline))
    }
    fun send(target: String, uri: Uri) {
        val api = remote ?: return
        if (closed || uploading || target == localNode) return
        dismissIssue(target)
        if (!connected) {
            recordIssue(TransferIssue(target, "", TransferProblem.NodeDisconnected))
            return
        }
        actionJob = scope.launch {
            uploading = true
            var file: File? = null
            var fileName = ""
            var row: TransferRecord? = null
            try {
                val digest = try {
                    fileName = safeFileName(withContext(Dispatchers.IO) {
                        resolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
                            if (it.moveToFirst()) it.getString(0) else null
                        } ?: "file"
                    })
                    val staged = File.createTempFile("outgoing-", ".part", root)
                    file = staged
                    withContext(Dispatchers.IO) {
                        resolver.openInputStream(uri)?.use { input -> staged.outputStream().use { input.copyTo(it) } }
                            ?: error("Cannot read selected file")
                        staged.sha256()
                    }
                } catch (e: CancellationException) { throw e }
                catch (e: Exception) { throw TransferException(TransferProblem.ReadFile, e) }
                val staged = requireNotNull(file)
                row = api.create(localNode, target, fileName, staged.length(), digest)
                createPeer(row, staged)
                file = null // now owned by peer
                requestSync()
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) {
                val problem = transferProblem(e, true)
                row?.let { reportFailure(it.id, problem, canceled = false) }
                recordIssue(TransferIssue(target, fileName, problem, transferId = row?.id))
            } finally { file?.delete(); uploading = false }
        }
    }
    /** Same direct peer as device management, but return a verified server receipt to chat. */
    internal suspend fun sendChatFile(target: Node, input: IncomingAttachment): DeviceFileRef {
        val api = remote ?: throw TransferException(TransferProblem.NodeDisconnected)
        check(!closed && connected && target.node_id != localNode)
        val staged = File.createTempFile("outgoing-", ".part", root)
        var row: TransferRecord? = null
        var sentSize = 0L
        try {
            val digest = withContext(Dispatchers.IO) {
                requireNotNull(resolver.openInputStream(input.uri)).use { source ->
                    staged.outputStream().use { destination ->
                        val buffer = ByteArray(CHUNK_SIZE)
                        while (true) {
                            currentCoroutineContext().ensureActive()
                            val count = source.read(buffer)
                            if (count < 0) break
                            destination.write(buffer, 0, count)
                        }
                    }
                }
                require(staged.length() > 0)
                staged.sha256()
            }
            val size = staged.length()
            sentSize = size
            val created = withContext(NonCancellable) {
                api.create(localNode, target.node_id, input.filename, size, digest).also { row = it }
            }
            val completion = CompletableDeferred<Unit>()
            chatCompletions[created.id] = completion
            createPeer(created, staged)
            requestSync()
            completion.await()
            // Receiver acknowledgement can race the server's final status write.
            return withTimeout(60_000) {
                var receipt = api.get(created.id)
                while (receipt.active) {
                    delay(400)
                    receipt = api.get(created.id)
                }
                computerFileReceipt(receipt, target, size)
            }
        } catch (e: Exception) {
            row?.let {
                terminate(it.id, null, e, report = false, canceled = true)
                val canceled = e is CancellationException && e !is TimeoutCancellationException
                val receipt = if (closed) null else withContext(NonCancellable) {
                    runCatching { api.failReceipt(it.id, reason = TransferProblem.Failed.text(english()), canceled = canceled) }.getOrNull()
                }
                if (!canceled && receipt?.id == it.id && receipt.status == "completed") {
                    runCatching { computerFileReceipt(receipt, target, sentSize) }.getOrNull()?.let { ref -> return ref }
                }
            }
            if (e is TimeoutCancellationException) throw TransferException(TransferProblem.Timeout, e)
            throw e
        } finally {
            row?.let { chatCompletions.remove(it.id) }
            staged.delete()
        }
    }
    fun cancel(id: String) = terminate(id, null, null, report = true, canceled = true)
    private fun terminate(id: String, path: String?, failure: Throwable?, report: Boolean,
                          canceled: Boolean = false, remoteReason: String? = null) {
        val peer = peers.remove(id) ?: return
        val current = records.firstOrNull { it.id == id } ?: peer.record
        records = records.filterNot { it.id == id }
        stopSignalLoop(id); lastProgress.remove(id); pendingIce.remove(id)
        val incoming = peer.record.target_node_id == localNode
        val success = !canceled && failure == null && path != null
        val problem = transferProblem(failure ?: TransferException(TransferProblem.RemoteEnded), current.status == "connecting")
        val chatCompletion = chatCompletions[id]
        if (chatCompletion != null) {
            if (success) chatCompletion.complete(Unit)
            else chatCompletion.completeExceptionally(if (canceled) CancellationException() else failure ?: TransferException(problem))
        }
        if (report && chatCompletion == null) {
            if (incoming && success) status(id, "completed", peer.record.file_size, path)
            else if (!success) reportFailure(id, problem, canceled)
        }
        if (success && chatCompletion == null) {
            if (!closed && !demo) {
                onCompleted(current)
                val message = transferCompletedEvent(current, localNode).payload
                    .str(if (english()) "title_en" else "title")
                postBackgroundNotice(message, "")
            }
        } else if (!success && chatCompletion == null && !canceled) recordIssue(current, problem, remoteReason)
        // Let the recipient's final DataChannel acknowledgement drain briefly.
        if (incoming && success && !closed) {
            finishing.add(peer)
            scope.launch { delay(500); if (finishing.remove(peer)) peer.close() }
        } else peer.close()
    }
    private fun english() = when (prefs.getString("language", "system")) {
        "en" -> true
        "zh" -> false
        else -> java.util.Locale.getDefault().language != "zh"
    }
    // Preserve native background alerts; in the foreground the in-app toast and
    // failure section/notification center are the sole visual feedback.
    private fun postBackgroundNotice(title: String, detail: String) {
        if (closed || demo || isForeground()) return
        val manager = context.getSystemService(NotificationManager::class.java)
        val channel = "skiff-file"
        val message = listOf(title, detail).filter(String::isNotBlank).joinToString(" · ")
        manager.createNotificationChannel(NotificationChannel(channel, if (english()) "File transfers" else "文件传输", NotificationManager.IMPORTANCE_DEFAULT))
        val intent = PendingIntent.getActivity(context, 0, Intent(context, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        runCatching {
            manager.notify(Random.nextInt(), android.app.Notification.Builder(context, channel)
                .setSmallIcon(R.drawable.ic_skiff_notification).setContentTitle(context.getString(R.string.app_name))
                .setContentText(message).setStyle(android.app.Notification.BigTextStyle().bigText(message))
                .setContentIntent(intent).setAutoCancel(true).setTimeoutAfter(60_000).build())
        }
    }
    fun updateStunConfig(value: String) {
        if (demo || peers.isNotEmpty() || finishing.isNotEmpty() || uploading) return
        require(validStunConfig(value))
        stunConfig = value.trim()
        prefs.edit().putString("stun_servers", stunConfig).apply()
        factory?.close(); factory = null
    }
    fun chooseTree(uri: Uri?) {
        if (demo) return
        try {
            if (uri != null) resolver.takePersistableUriPermission(uri, Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION)
            directory.choose(uri?.toString())
            tree = directory.current()
        } catch (_: Exception) { Toast.makeText(context, if (english()) "Cannot use this folder" else "无法使用所选目录", Toast.LENGTH_LONG).show() }
    }
    fun stop() {
        socketJob?.cancel(); socketJob = null
        syncJob?.cancel(); syncJob = null
        actionJob?.cancel(); actionJob = null
        socket?.cancel(); socket = null; connectionId = null; connected = false
        chatCompletions.values.forEach { it.completeExceptionally(TransferException(TransferProblem.NodeDisconnected)) }
        peers.values.toList().forEach(P2pPeer::close); peers.clear(); records = emptyList()
        finishing.toList().forEach(P2pPeer::close); finishing.clear()
        signalJobs.keys.toList().forEach(::stopSignalLoop)
        pendingIce.clear(); lastProgress.clear()
    }
    fun close() {
        closed = true
        failureJobs.toList().forEach(Job::cancel); failureJobs.clear()
        stop()
        factory?.close(); factory = null
        remote?.close()
        root.deleteRecursively()
    }
}
