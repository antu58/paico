package com.paico.mobile

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.mockwebserver.*
import org.junit.Assert.*
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.net.Proxy
import java.net.URI

/**
 * Only with a fresh, disposable TestMessageResourcePreview fixture. Set RESOURCE_SNAPSHOT
 * to its loopback /api/v1/sessions/{session}/messages address, then from apps/mobile/android:
 * ./gradlew :app:testDebugUnitTest --tests com.paico.mobile.MessageResourcePreviewTest.snapshotBytesAndCancel --rerun
 * Verifies actual fixture metadata, bytes, cancel receipt and stale revision conflict on the same card.
 */
class MessageResourcePreviewTest {
    @Test fun snapshotBytesAndCancel() = runBlocking {
        val snapshot = System.getenv("RESOURCE_SNAPSHOT").orEmpty()
        assumeTrue(snapshot.isNotEmpty())
        require(snapshot.matches(Regex("http://127[.]0[.]0[.]1:[0-9]+/api/v1/sessions/[a-zA-Z0-9_-]+/messages")))
        val path = URI(snapshot).path
        val http = OkHttpClient.Builder().proxy(Proxy.NO_PROXY).followRedirects(false).followSslRedirects(false)
            .retryOnConnectionFailure(false).build()
        val allowed = mutableSetOf("GET $path?message_limit=48")
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    if ("${request.method} ${request.path}" !in allowed ||
                        request.getHeader("Authorization") != "Bearer synthetic") return MockResponse().setResponseCode(403)
                    // Construct a new request; never forward credentials, cookies, Origin or Host.
                    val next = Request.Builder().url(snapshot.removeSuffix(path) + request.path)
                    if (request.method == "POST") next.post(request.body.readByteArray().toRequestBody("application/json".toMediaType()))
                    return http.newCall(next.build()).execute().use {
                        MockResponse().setResponseCode(it.code).setBody(okio.Buffer().write(requireNotNull(it.body).bytes()))
                    }
                }
            }
            server.start(InetAddress.getByName("127.0.0.1"), 0)
            val gateway = Gateway("http://127.0.0.1:${server.port}")
            val store = MemorySessionStore().apply {
                value = TokenSession("synthetic", "", System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId)
            }
            val auth = AuthClient(gateway, store)
            assertNotNull(auth.restore())
            val repo = Repository(auth, "")
            val client = requireNotNull(repo.resources)
            val session = path.substringBeforeLast("/").substringAfterLast("/")
            val messages = repo.conversationMessages(session)
            val cards = messages.mapNotNull { it.resource }
            assertEquals(listOf("transfer", "transfer"), cards.map { it.kind })
            val reply = messages.single { it.results.isNotEmpty() }
            assertEquals(3, reply.results.size)
            assertTrue(reply.results.keys.all { reply.text.contains("($it)") })
            val files = reply.resourceLinks.single { it.kind == "files" }
            val artifact = reply.resourceLinks.single { it.kind == "artifact" }
            assertEquals(2L, artifact.items.single().version)
            val move = cards.single { it.operation == "move" }
            assertEquals(listOf("draft.md", "notes.txt"), files.items.map { it.name })
            for (card in listOf(files, artifact)) {
                for (entry in card.items) {
                    val route = card.path(entry)
                    require(route.matches(Regex("/api/v1/message-resources/[a-zA-Z0-9_-]+/(files|versions)/[a-zA-Z0-9_-]+")))
                    allowed.add("GET $route")
                    val output = ByteArrayOutputStream()
                    client.read(card, entry) { copyResource(it, output, entry.size_bytes) }
                    assertEquals(entry.size_bytes, output.size().toLong())
                    val expected = when {
                        card == files -> "示例文件 ${entry.name}\n" + "x".repeat(70_000)
                        entry.version == 2L -> "<h1>v2</h1><script>throw 1</script>"
                        else -> error("Unexpected fixture version")
                    }
                    assertArrayEquals(expected.toByteArray(), output.toByteArray())
                }
            }
            require(move.path.matches(Regex("/api/v1/message-resources/[a-zA-Z0-9_-]+")))
            allowed.add("GET ${move.path}")
            allowed.add("POST ${move.path}/cancel")
            assertEquals("pending", move.status)
            val canceled = client.update(move, "cancel")
            assertTrue(canceled.rev > move.rev)
            assertEquals("canceled", canceled.status)
            assertEquals(409, (runCatching { client.update(move, "cancel") }.exceptionOrNull() as ApiFailure).status)
            assertEquals(canceled, client.update(move, null))
            assertEquals(canceled, repo.conversationMessages(session).single { it.id == move.id }.resource)
        }
    }
}
