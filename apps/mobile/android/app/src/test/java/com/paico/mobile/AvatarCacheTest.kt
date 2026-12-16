package com.paico.mobile

import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.io.File
import java.nio.file.Files
import java.util.concurrent.atomic.AtomicInteger

class AvatarCacheTest {
    @Test fun pngAndLegacyWebpValidateDigestMagicNameAndSize() = runBlocking {
        val root = Files.createTempDirectory("png-avatar-cache").toFile()
        val pngMagic = byteArrayOf(0x89.toByte(), 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a)
        val png = ByteArray(256 * 1024).apply { pngMagic.copyInto(this) }
        var response = png
        val count = AtomicInteger()
        val source = object : AvatarSource {
            override suspend fun fetch(fileId: String, filename: String): ByteArray {
                count.incrementAndGet()
                return response
            }
        }
        fun filename(bytes: ByteArray, slug: String = "visual-orange", extension: String = "png") =
            "$slug-${sha256(bytes.inputStream())}.$extension"
        try {
            val cache = AvatarCache(root)
            assertArrayEquals(png, cache.load("file", filename(png), source))
            assertArrayEquals(png, AvatarCache(root).load("", filename(png), source))
            assertEquals(1, count.get())
            listOf("../cloudlet", "Cloudlet", "visual--orange", "visual_orange", "-cloudlet", "cloudlet-").forEach {
                assertNull(cache.load("file", filename(png, it), source))
            }
            assertEquals(1, count.get())
            response = png.copyOf().apply { this[0] = 0 }
            assertNull(cache.load("file", filename(response), source)) // correct digest, wrong signature
            response = png.copyOf().apply { this[8] = 1 }
            assertNull(cache.load("file", filename(png, "cloudlet"), source)) // valid signature, wrong digest
            response = ByteArray(MAX_AVATAR_SIZE + 1).apply { pngMagic.copyInto(this) }
            assertNull(cache.load("file", filename(response), source))
            response = "RIFF0000WEBPlegacy".toByteArray()
            assertArrayEquals(response, cache.load("file", filename(response, "A1", "webp"), source))
            assertNull(cache.load("file", filename(response, "a1", "webp"), source))
            assertNull(cache.load("file", filename(response, "cloudlet", "png"), source))
            assertNull(cache.load("file", filename(png, "A1", "webp"), source))
            assertEquals(2, root.listFiles()!!.size)
        } finally { root.deleteRecursively() }
    }

    @Test fun byFilenameConcurrentMemoryAndDiskHitsAndNewVersion() = runBlocking {
        val root = Files.createTempDirectory("avatar-cache").toFile()
        val first = "RIFF0000WEBPfirst".toByteArray()
        val second = "RIFF0000WEBPsecond".toByteArray()
        fun filename(bytes: ByteArray) = "A1-${sha256(bytes.inputStream())}.webp"
        val count = AtomicInteger()
        val source = object : AvatarSource {
            override suspend fun fetch(fileId: String, filename: String): ByteArray {
                count.incrementAndGet()
                delay(20)
                return if (filename == filename(first)) first else second
            }
        }
        try {
            val cache = AvatarCache(root)
            List(8) { async { cache.load("shared", filename(first), source) } }.awaitAll().forEach { assertArrayEquals(first, it) }
            assertEquals(1, count.get())
            assertArrayEquals(first, cache.load("new-file-id", filename(first), source))
            assertArrayEquals(first, AvatarCache(root).load("other-file-id", filename(first), source))
            assertEquals(1, count.get())
            assertArrayEquals(second, cache.load("switched", filename(second), source))
            assertEquals(2, count.get())
            assertNull(cache.load("bad", "../unsafe.webp", source))
            assertEquals(2, count.get())
            File(root, filename(first)).writeText("corrupt file")
            assertArrayEquals(first, AvatarCache(root).load("shared", filename(first), source))
            assertEquals(3, count.get())
        } finally { root.deleteRecursively() }
    }
}
