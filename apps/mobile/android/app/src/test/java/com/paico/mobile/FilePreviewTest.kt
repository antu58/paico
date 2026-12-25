package com.paico.mobile

import kotlinx.coroutines.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okio.Buffer
import org.junit.Assert.*
import org.junit.Test
import java.net.InetAddress
import java.util.concurrent.TimeUnit

class FilePreviewTest {
    private val item = ResourceItem("sample.txt", 4, "text/plain", "id", "node", "Mac")
    private val card = MessageResource("file", 1, "files", "", listOf(item), "", "", "", "")
    private fun ResourceItem.card() = card.copy(items = listOf(this))

    private fun fixture(block: suspend MockWebServer.(ResourceClient) -> Unit) = runBlocking {
        MockWebServer().use { server ->
            server.start(InetAddress.getByName("127.0.0.1"), 0)
            val gateway = Gateway("http://127.0.0.1:${server.port}")
            val store = MemorySessionStore().apply {
                value = TokenSession("temporary", "unit@example.test", System.currentTimeMillis() + 60_000,
                    gateway.transport, gateway.clientId)
            }
            val auth = AuthClient(gateway, store)
            auth.restore()
            server.block(auth.resourceClient())
        }
    }

    @Test fun authorizationAndOldCards() = fixture { client ->
        val known = item.copy(preview_kind = "text")
        val legacy = MessageResource.parse(card.wire(), card.id)!!
        assertNull(legacy.items.single().preview_kind)
        enqueue(MockResponse().setBody(known.card().wire().toString()))
        val refreshed = client.update(legacy, null)
        assertEquals(known, refreshed.items.single())
        assertEquals(card.path, takeRequest().path)
        for (kind in listOf(null, "none", "future", "")) {
            val denied = item.copy(preview_kind = kind)
            assertNull(denied.previewKind)
            assertTrue(runCatching { client.readPreview(denied.card(), denied, null) { _, _ -> fail() } }.isFailure)
        }
        assertEquals(1, requestCount)
        enqueue(MockResponse().setResponseCode(307).setHeader("Location", "http://127.0.0.1:1/leak"))
        val cause = runCatching { client.previewText(refreshed, known) }.exceptionOrNull()
        assertEquals(307, (cause as ApiFailure).status)
        takeRequest().let {
            assertEquals("${card.path}/files/id?preview=1", it.path)
            assertEquals("Bearer temporary", it.getHeader("Authorization"))
            assertNull(it.getHeader("Cookie"))
            assertEquals("no-store", it.getHeader("Cache-Control"))
        }
        enqueue(MockResponse().setBody("file"))
        client.read(refreshed, known) { assertEquals("file", it.reader().readText()) }
        assertEquals("${card.path}/files/id", takeRequest().path)
    }

    @Test fun textLimitAndInactiveMarkup() = fixture { client ->
        val limit = 1 shl 20
        val source = "a".repeat(limit - 1) + "你" + "unread"
        val file = item.copy(preview_kind = "text", size_bytes = source.toByteArray().size.toLong())
        enqueue(MockResponse().setBody(source).setHeader("Content-Type", "text/plain; charset=utf-8"))
        val result = client.previewText(file.card(), file)
        assertTrue(result.truncated)
        assertEquals(limit - 1, result.text.length)
        assertTrue(result.text.all { it == 'a' })
        val short = item.copy(preview_kind = "text")
        enqueue(MockResponse().setBody("text").setHeader("Content-Type", "text/plain").setHeader("X-Preview-Truncated", "true"))
        assertTrue(client.previewText(short.card(), short).truncated)
        val document = fileMarkdown("[go](https://example.test) ![a](file:///tmp/x) <script>alert(1)</script>")
        val first = document.first().firstChild as org.commonmark.node.Link
        assertTrue(first.destination.isBlank())
        assertTrue((first.next.next as org.commonmark.node.Image).destination.isBlank())
        enqueue(MockResponse().setBody("text").setHeader("Content-Type", "text/html"))
        assertTrue(runCatching { client.previewText(short.card(), short) }.isFailure)
    }

    @Test fun activeMarkupIsAlwaysSourceOnlyAfterARealGrant() = fixture { client ->
        val source = "<svg onload='alert(1)'/>"
        val allowed = listOf("markdown", "text", "image", "pdf", "video")
        val byName = listOf("SVG", "svgz", "html", "htm", "xhtml", "xml", "xsl").map {
            item.copy(name = "sample.$it", mime_type = "image/png")
        }
        val byType = listOf(" Text/HTML ; charset=UTF-8", "image/svg+xml", "application/xml", "text/xml", "application/xhtml+xml")
            .map { item.copy(name = "sample.mp4", mime_type = it) }
        for (invalid in byName + byType) {
            for (kind in allowed) assertEquals("text", invalid.copy(preview_kind = kind).previewKind)
            for (kind in listOf(null, "none", "other", "")) assertNull(invalid.copy(preview_kind = kind).previewKind)
        }
        for (kind in allowed) {
            val file = byType.first().copy(preview_kind = kind)
            enqueue(MockResponse().setHeader("Content-Type", "text/plain; charset=utf-8").setBody(source))
            assertEquals(source, client.previewText(file.card(), file).text)
            assertNull(takeRequest().getHeader("Range"))
        }
    }

    @Test fun mixedCardOnlyFillsExactMissingEntries() {
        val entries = listOf(item, item.copy(id = "none", preview_kind = "none"),
            item.copy(id = "future", preview_kind = "future"), item.copy(id = "stale"))
        val old = card.copy(items = entries)
        val fresh = old.copy(items = entries.map {
            it.copy(preview_kind = "video", node_id = if (it.id == "stale") "wrong" else it.node_id)
        })
        assertEquals(listOf("video", null, null, null), old.withPreviewTypes(fresh).items.map { it.previewKind })
        assertTrue(runCatching { old.withPreviewTypes(fresh.copy(id = "other")) }.isFailure)
    }

    @Test fun revokedSourceCannotKeepAnOpenPreview() {
        val node = Node("node", "Mac", true, emptyList(), owned = true, working_folders = listOf("a", "b"))
        val revoked = listOf(null, node.copy(owned = false), node.copy(owned = null),
            node.copy(working_folders = listOf("b")), node.copy(working_folders = listOf("a", "c")))
        for (current in revoked) assertEquals("ACCESS_REVOKED", filePreviewBlock(node, current, true))
        assertEquals("NODE_OFFLINE", filePreviewBlock(node, node.copy(online = false), true))
        assertEquals("NODE_OFFLINE", filePreviewBlock(node, node, false))
        assertNull(filePreviewBlock(node, node.copy(working_folders = listOf("b", "a", "c")), true))
        assertNull(filePreviewBlock(null, null, true))
    }

    @Test fun sparseRangesAndDenials() = fixture { client ->
        for (kind in listOf("pdf", "video")) {
            val file = item.copy(name = "sample.bin", preview_kind = kind, size_bytes = 8L shl 20)
            val mime = if (kind == "video") "video/mp4" else "application/pdf"
            val ranges = PreviewRanges(client, file.card(), file)
            val bytes = ByteArray(32)
            val offset = file.size_bytes - 32
            enqueue(MockResponse().setResponseCode(206).setBody(Buffer().write(ByteArray(32) { 4 }))
                .setHeader("Content-Type", mime).setHeader("Accept-Ranges", "bytes")
                .setHeader("Content-Range", "bytes $offset-${file.size_bytes - 1}/${file.size_bytes}"))
            assertEquals(32, ranges.read(offset, bytes, 0, 32))
            assertEquals(4, bytes.first().toInt())
            assertEquals(8, ranges.read(offset + 24, bytes, 0, 8))
            assertEquals("bytes=$offset-${file.size_bytes - 1}", takeRequest().getHeader("Range"))
            println("$kind 206 confirmed, offset $offset, 32 bytes, reused cached tail")
            ranges.close()
            for (code in listOf(416, 403, 206, 200)) {
                val denied = PreviewRanges(client, file.card(), file)
                enqueue(MockResponse().setResponseCode(code).setHeader("Content-Type", mime).setBody("no"))
                assertTrue(runCatching { denied.read(0, bytes, 0, 32) }.isFailure)
                assertTrue(runCatching { denied.read(offset, bytes, 0, 8) }.isFailure)
                assertEquals("bytes=0-262143", takeRequest().getHeader("Range"))
                println("$kind $code rejected for bytes=0-262143, reader closed")
            }
            assertTrue(runCatching { ranges.read(offset, bytes, 0, 8) }.isFailure)
        }
        val large = item.copy(preview_kind = "video", size_bytes = (512L shl 20) + 1)
        assertNull(large.previewKind)
    }

    @Test fun rangeCanceledOnClose() = fixture { client ->
        val file = item.copy(preview_kind = "video")
        val ranges = PreviewRanges(client, file.card(), file)
        enqueue(MockResponse().setResponseCode(206).setBody("data").setBodyDelay(3, TimeUnit.SECONDS)
            .setHeader("Content-Type", "video/mp4").setHeader("Accept-Ranges", "bytes").setHeader("Content-Range", "bytes 0-3/4"))
        coroutineScope {
            val read = async(Dispatchers.IO) { runCatching { ranges.read(0, ByteArray(4), 0, 4) } }
            assertNotNull(takeRequest(2, TimeUnit.SECONDS))
            ranges.close()
            assertTrue(withTimeout(1000) { read.await() }.isFailure)
        }
    }
}
