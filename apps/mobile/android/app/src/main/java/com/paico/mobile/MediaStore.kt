package com.paico.mobile

import androidx.compose.runtime.*
import kotlinx.coroutines.*
import java.io.File
import java.time.Instant

internal data class MediaRef(val session: String, val id: String, val source: String = "") {
    constructor(session: String, card: MessageResource, item: ResourceItem) : this(
        session, card.id + if (item.version > 0) "/v/${item.version}" else "/f/${item.id}", item.node_id)
    val key = sha256("$session\n$id".byteInputStream())
}

// Only verified small rasters and HTML enter this account's directory. Neither
// user downloads nor decoder buffers live under this root.
internal class MediaStore(private val root: File, private val limit: Long = 64L shl 20) {
    private data class Copy(val session: String, val scope: String, val source: String, val size: Int)
    private data class Index(val copies: LinkedHashMap<String, Copy> = linkedMapOf(), val cleared: Long = 0,
                             val positions: MutableMap<String, Long> = mutableMapOf(), var sources: Set<String> = emptySet())
    private var directory: File? = null
    private var index = Index()
    private var scopes = emptyMap<String, String>()
    private var revoked = emptySet<String>()
    var bytes by mutableLongStateOf(0)
        private set
    var generation by mutableLongStateOf(0)
        private set

    @Synchronized fun bind(account: String, rows: List<Conversation>, sources: Set<String>) {
        if (account.isBlank()) return reset()
        val dir = File(root, sha256(account.byteInputStream()))
        if (directory != dir) {
            if (directory != null) reset()
            root.listFiles()?.filter { it != dir }?.forEach { it.deleteRecursively() }
            directory = dir
            index = runCatching { gson.fromJson(File(dir, "index").readText(), Index::class.java) }.getOrNull() ?: Index()
            index.copies.entries.removeAll { (key, copy) ->
                !key.matches(Regex("[0-9a-f]{64}")) || copy.size !in 1..(2 shl 20) || File(dir, key).length() != copy.size.toLong()
            }
            dir.listFiles()?.filter { it.name != "index" && it.name !in index.copies }?.forEach { it.delete() }
            bytes = index.copies.values.sumOf { it.size.toLong() }
        }
        val old = scopes
        scopes = rows.filter { it.deletingAt.isEmpty() }.associate { it.id to "${it.createdAt}/${it.historyClearedThrough}" }
        val denied = buildSet {
            for (row in rows) for (message in row.messages) {
                for (item in message.attachments) if (item.cleared || item.deleting) add(MediaRef(row.id, "a/" + item.id).key)
                for (card in message.resourceLinks + listOfNotNull(message.resource)) for (item in card.items)
                    if (card.status == "cleared" || item.status == "cleared") add(MediaRef(row.id, card, item).key)
            }
        }
        val lost = !sources.containsAll(index.sources)
        var changed = old.any { scopes[it.key] != it.value } || lost || !revoked.containsAll(denied)
        index.sources = sources
        revoked = denied
        index.copies.filter { (key, copy) ->
            scopes[copy.session] != copy.scope || key in denied || if (copy.source.isEmpty()) lost else copy.source !in sources
        }.keys.forEach { discard(it); changed = true }
        if (index.positions.keys.retainAll(scopes.keys) || changed) { generation++; save() }
    }

    @Synchronized fun reset() {
        root.deleteRecursively()
        directory = null
        index = Index()
        scopes = emptyMap()
        revoked = emptySet()
        bytes = 0
        generation++
    }

    @Synchronized fun clear(rows: List<Conversation>): Long {
        val dir = directory ?: return 0
        check(dir.deleteRecursively())
        val freed = bytes
        bytes = 0
        generation++
        index = Index(cleared = System.currentTimeMillis(), sources = index.sources, positions = rows.associateTo(mutableMapOf()) { it.id to (it.revision ?: 0) })
        save()
        return freed
    }

    @Synchronized fun remove(session: String) {
        scopes = scopes - session
        index.positions.remove(session)
        index.copies.filterValues { it.session == session }.keys.forEach(::discard)
        generation++
        save()
    }

    @Synchronized fun contains(ref: MediaRef) = ref.key in index.copies && File(directory, ref.key).isFile

    @Synchronized fun manual(ref: MediaRef, message: Message?, size: Long = 0): Boolean {
        if (contains(ref)) return false
        if (size > 2 shl 20) return true
        if (index.cleared == 0L) return false
        val through = index.positions[ref.session] ?: 0
        if (through > 0 && message?.position != null) return message.position <= through
        return runCatching { Instant.parse(message?.createdAt).toEpochMilli() <= index.cleared }.getOrDefault(true)
    }

    suspend fun load(ref: MediaRef, html: Boolean = false, read: suspend () -> ByteArray): ByteArray = withContext(Dispatchers.IO) {
        val key = ref.key
        val token = synchronized(this@MediaStore) {
            if (ref.session !in scopes || key in revoked || ref.source.isNotEmpty() && ref.source !in index.sources)
                throw CancellationException()
            index.copies.remove(key)?.let { copy ->
                val data = runCatching { File(directory, key).readBytes() }.getOrNull()
                if (data?.size == copy.size) {
                    index.copies[key] = copy
                    save()
                    return@withContext data
                }
                bytes -= copy.size
            }
            generation
        }
        val data = try { read() } catch (e: ApiFailure) {
            if (e.status == 403 || e.body.str("code") == "ACCESS_REVOKED")
                synchronized(this@MediaStore) { if (generation == token) remove(ref.session) }
            throw e
        }
        ensureActive()
        synchronized(this@MediaStore) {
            if (token != generation || key in revoked) throw CancellationException()
            val scope = scopes[ref.session] ?: throw CancellationException()
            val dir = directory ?: throw CancellationException()
            if (data.isEmpty() ||
                data.size > minOf(limit, (if (html) 1L else 2L) shl 20) ||
                !(if (html) 0.toByte() !in data && runCatching { data.decodeToString(throwOnInvalidSequence = true) }.isSuccess else isChatImage(data)))
                return@withContext data
            discard(key)
            while (bytes + data.size > limit || index.copies.size >= 256) discard(index.copies.keys.first())
            dir.mkdirs()
            val file = File(dir, key)
            try {
                file.writeBytes(data)
                index.copies[key] = Copy(ref.session, scope, ref.source, data.size)
                bytes += data.size
                save()
            } catch (_: java.io.IOException) { file.delete() }
        }
        data
    }

    private fun discard(key: String) {
        val copy = index.copies.remove(key) ?: return
        bytes -= copy.size
        File(directory, key).delete()
    }

    private fun save() {
        val dir = directory ?: return
        dir.mkdirs()
        try {
            val tmp = File(dir, "index.tmp")
            tmp.writeText(gson.toJson(index))
            tmp.renameTo(File(dir, "index"))
        } catch (_: java.io.IOException) { /* Cache failures must not block viewing. */ }
    }
}
