package com.paico.mobile

import android.content.Context
import android.os.Environment
import android.provider.MediaStore
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test
import org.junit.Rule
import org.junit.runner.RunWith
import java.io.File
import java.util.UUID

@RunWith(AndroidJUnit4::class)
class P2pAndroidTest {
    @get:Rule val temporary = TemporaryStorageRule()
    private val context: Context get() = InstrumentationRegistry.getInstrumentation().targetContext

    @Test fun keystoreEncryptedAtomicRollingSessionSurvivesNewInstance() {
        val gateway = Gateway("https://fixture.example", "fixture")
        val store = SecureSession(context)
        val old = TokenSession("access-secret", "fixture@test", System.currentTimeMillis() + 900_000,
            gateway.transport, gateway.clientId, "refresh-secret", System.currentTimeMillis() + 30L * 24 * 60 * 60 * 1000)
        try {
            store.write(old)
            val bytes = AppStorage.current(context).sessionFile.readBytes().toString(Charsets.UTF_8)
            assertFalse(bytes.contains("refresh-secret"))
            assertFalse(bytes.contains("access-secret"))
            assertEquals(old, SecureSession(context).read())
            val rolled = old.copy(token = "new-access", refresh = "new-refresh")
            store.write(rolled)
            assertEquals(rolled, SecureSession(context).read())
        } finally { store.clear() }
        assertNull(SecureSession(context).read())
    }

    @Test fun nativeReliableDataChannelTransfersAndPublishesTwoDistinctVerifiedDownloads() = runBlocking {
        val name = "skiff-android-test-${UUID.randomUUID()}.bin"
        val bytes = ByteArray(CHUNK_SIZE * 3 + 19) { (it % 251).toByte() }
        val storage = AppStorage.current(context)
        val root = storage.p2p.apply { mkdirs() }
        val first = File.createTempFile("skiff-original", ".bin", root).apply { writeText("existing") }
        val publisher = DownloadPublisher(context, storage)
        val collection = MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY)
        val resolver = context.contentResolver
        fun rows() = resolver.query(collection, arrayOf(MediaStore.MediaColumns._ID, MediaStore.MediaColumns.DISPLAY_NAME),
            "${MediaStore.MediaColumns.DISPLAY_NAME} LIKE ? AND ${MediaStore.MediaColumns.RELATIVE_PATH}=?",
            arrayOf(name.substringBeforeLast('.') + "%", "${Environment.DIRECTORY_DOWNLOADS}/${storage.downloads}/"), null)?.use {
            buildMap { while (it.moveToNext()) put(it.getString(1), android.content.ContentUris.withAppendedId(collection, it.getLong(0))) }
        }.orEmpty()
        try {
            assertEquals("Downloads/${storage.downloads}/$name", publisher.publish(first, name, null))
            val row = TransferRecord("rtc", "target", name, bytes.size.toLong(), sha256(bytes.inputStream()), source_node_id = "source")
            val source = File.createTempFile("skiff-outgoing", ".part", root).apply { writeBytes(bytes) }
            val received = File.createTempFile("skiff-incoming", ".part", root)
            val unused = File.createTempFile("skiff-unused", ".part", root)
            withContext(Dispatchers.Main) {
                val factory = RtcFactory(context, emptyList()) // host ICE only, no external service
                val senderResult = CompletableDeferred<String>()
                val receiverResult = CompletableDeferred<String>()
                val owner = CoroutineScope(coroutineContext + SupervisorJob())
                lateinit var sender: P2pPeer
                lateinit var receiver: P2pPeer
                val sent = mutableListOf<Long>()
                val read = mutableListOf<Long>()
                receiver = P2pPeer(owner, factory, row, null, received,
                    publish = { publisher.publish(it, name, null) }, emit = { sender.accept(it) },
                    progress = { read.add(it) }, opened = {},
                    finish = { path, err -> if (err != null) receiverResult.completeExceptionally(err) else receiverResult.complete(requireNotNull(path)) })
                sender = P2pPeer(owner, factory, row, source, unused, publish = { error("Sender cannot publish") },
                    emit = { receiver.accept(it) }, progress = { sent.add(it) }, opened = {},
                    finish = { path, err -> if (err != null) senderResult.completeExceptionally(err) else senderResult.complete(requireNotNull(path)) })
                // Empty end-of-candidates and a malformed candidate must not break valid host ICE later.
                receiver.accept(json("type" to "ice_candidate", "candidate" to json("candidate" to "")))
                receiver.accept(json("type" to "ice_candidate", "candidate" to json("candidate" to "invalid")))
                try {
                    withTimeout(30_000) {
                        assertEquals("Downloads/${storage.downloads}/${name.substringBeforeLast('.')} (1).bin", receiverResult.await())
                        assertEquals(receiverResult.await(), senderResult.await())
                    }
                    assertEquals(bytes.size.toLong(), sent.last())
                    assertEquals(bytes.size.toLong(), read.last())
                    assertTrue(sent.size > 1 && read.size > 1)
                    assertEquals(sent.sorted(), sent)
                    assertEquals(read.sorted(), read)
                } finally { sender.close(); receiver.close(); owner.cancel(); factory.close() }
            }
            val saved = rows()
            assertEquals(2, saved.size)
            assertEquals("existing", resolver.openInputStream(saved.getValue(name))!!.bufferedReader().use { it.readText() })
            val other = saved.entries.single { it.key != name }.value
            assertArrayEquals(bytes, resolver.openInputStream(other)!!.use { it.readBytes() })
        } finally {
            first.delete()
            rows().values.forEach { resolver.delete(it, null, null) }
        }
    }
}
