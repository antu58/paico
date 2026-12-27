package com.paico.mobile

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.OkHttpClient
import okhttp3.Request
import java.io.File
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import java.util.concurrent.ConcurrentHashMap

interface AvatarSource {
    suspend fun fetch(fileId: String, filename: String): ByteArray
}

class GatewayAvatarSource(private val auth: AuthClient) : AvatarSource {
    private val client = OkHttpClient.Builder().followRedirects(false).followSslRedirects(false).build()
    override suspend fun fetch(fileId: String, filename: String): ByteArray {
        val ticket = auth.request("/api/v1/bot-avatar-files/${enc(fileId)}/download", "POST", json()).asJsonObject
        require(ticket.str("filename") == filename)
        val path = ticket.str("url")
        require(path.matches(Regex("/api/v1/bot-avatar-content/[A-Za-z0-9_.~-]+")))
        return withContext(Dispatchers.IO) {
            val request = Request.Builder().url(auth.gateway.transport + path).apply {
                auth.gateway.hostHeader?.let { header("Host", it) }
            }.build()
            client.newCall(request).execute().use { response ->
                if (!response.isSuccessful) throw ApiFailure(response.code)
                val body = requireNotNull(response.body)
                val media = body.contentType()
                require(media?.type == "image" && media.subtype == if (filename.endsWith(".png")) "png" else "webp")
                body.byteStream().use { it.readNBytes(MAX_AVATAR_SIZE + 1) }.also { require(it.size <= MAX_AVATAR_SIZE) }
            }
        }
    }
}

internal const val MAX_AVATAR_SIZE = 4 * 1024 * 1024
private val PNG_MAGIC = byteArrayOf(0x89.toByte(), 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)

private val pngPattern = Regex("[a-z0-9]+(?:-[a-z0-9]+)*-([a-f0-9]{64})\\.png")
private val webpPattern = Regex("[A-Z][0-9]+-([a-f0-9]{64})\\.webp")
internal fun avatarFileDigest(filename: String): String? =
    if (filename.length > 255) null else (if (filename.endsWith(".png")) pngPattern else webpPattern)
        .matchEntire(filename)?.groupValues?.get(1)

/** File name is the immutable content key. Tickets exist only inside fetch(). */
class AvatarCache(private val root: File) {
    private val memory = object : LinkedHashMap<String, ByteArray>(24, .75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, ByteArray>?) = size > 24
    }
    private val locks = ConcurrentHashMap<String, Mutex>()
    suspend fun load(fileId: String, filename: String, source: AvatarSource): ByteArray? {
        val png = filename.endsWith(".png")
        val digest = avatarFileDigest(filename) ?: return null
        val minSize = if (png) 8 else 12
        return withContext(Dispatchers.IO) {
            locks.getOrPut(filename) { Mutex() }.withLock {
                try {
                    synchronized(memory) { memory[filename] }?.let { return@withLock it }
                    fun valid(bytes: ByteArray) = bytes.size in minSize..MAX_AVATAR_SIZE &&
                        (if (png) bytes.copyOfRange(0, 8).contentEquals(PNG_MAGIC)
                         else bytes.copyOfRange(0, 4).contentEquals("RIFF".toByteArray()) &&
                              bytes.copyOfRange(8, 12).contentEquals("WEBP".toByteArray())) &&
                        sha256(bytes.inputStream()) == digest
                    val file = File(root, filename)
                    val cached = if (file.isFile && file.length() in minSize.toLong()..MAX_AVATAR_SIZE.toLong()) file.readBytes().takeIf(::valid) else null
                    val bytes = cached ?: run {
                        if (fileId.isBlank()) return@withLock null
                        val fetched = source.fetch(fileId, filename)
                        require(valid(fetched))
                        root.mkdirs()
                        val temp = Files.createTempFile(root.toPath(), ".avatar-", ".tmp")
                        try {
                            Files.write(temp, fetched)
                            Files.move(temp, file.toPath(), StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING)
                        } finally { Files.deleteIfExists(temp) }
                        fetched
                    }
                    synchronized(memory) { memory[filename] = bytes }
                    bytes
                } catch (e: CancellationException) { throw e }
                catch (_: Exception) { null }
            }
        }
    }
}
