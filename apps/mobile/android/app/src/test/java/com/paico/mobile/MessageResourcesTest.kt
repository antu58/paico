package com.paico.mobile

import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.*
import okhttp3.mockwebserver.*
import org.junit.Assert.*
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.net.InetAddress
import java.util.concurrent.TimeUnit

/** Offline synthetic contracts. From apps/mobile/android:
 * ./gradlew :app:testDebugUnitTest --tests com.paico.mobile.MessageResourcesTest.fixedOwnerPaths
 * Substitute any single method below to rerun only its assertion, e.g. snapshotRevision or transferActions.
 */
class MessageResourcesTest {
    private val files = """{"schema":1,"id":"a","rev":1,"kind":"files","title":"报告","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf"}]}"""
    private val transfer = """{"schema":1,"id":"b","rev":3,"kind":"transfer","title":"报告","operation":"copy","target_node_id":"cloud","target_name":"云电脑","status":"running","items":[{"id":"f","node_id":"desktop-1","device_name":"Mac","name":"report.pdf","size_bytes":1024,"mime_type":"application/pdf","status":"running","bytes_done":512}]}"""
    private val artifact = """{"schema":1,"id":"c","rev":2,"kind":"artifact","title":"设计稿","versions":[{"version":1,"name":"design.html","mime_type":"text/html","size_bytes":200},{"version":2,"name":"design.html","mime_type":"text/html","size_bytes":300}]}"""
    private fun row(value: String) = JsonParser.parseString(value).asJsonObject
    private fun card(value: String) = MessageResource.parse(row(value), row(value).str("id"))!!
    private fun message(value: String, role: String = "assistant") =
        json("id" to "a", "content" to "报告", "role" to role, "resource_card" to row(value))

    @Test fun replyResultsAreBoundToSentMessagesAndSelectedVersions() {
        val body = json("id" to "reply", "role" to "assistant", "status" to "sent",
            "resource_links" to listOf(row(artifact), row(files), row(transfer), json("id" to "forged")))
        body.getAsJsonArray("resource_links").add("malformed")
        val message = Message.from(body)
        val file = "/api/v1/message-resources/a/files/f"
        val page = "/api/v1/message-resources/c/versions/2"
        assertEquals(setOf(file, page), message.results.keys)
        assertEquals("reply", message.results[file]?.reply)
        assertEquals("report.pdf", message.results[file]?.item?.filename)
        assertEquals(message.results, Message.from(message.wire()).results)
        assertNull(message.results[page + "?preview=1"])
        assertNull(message.results["https://example.invalid$file"])
        assertNull(message.results[page.dropLast(1) + "1"])
        assertTrue(message.copy(interrupted = true).results.isEmpty())
        assertTrue(message.copy(status = "queued").results.isEmpty())
        assertTrue(message.copy(role = "user").results.isEmpty())
        assertTrue(message.copy(id = "").results.isEmpty())
        val key = CanvasKey("owner", "s", "c", 2, reply = "reply")
        fun chat(row: Message) = Conversation("s", "bot", messages = listOf(row))
        assertNull(key.row(chat(message)))
        val marker = json("schema" to 1, "mode" to "standalone", "kind" to "html", "complete" to true, "assets" to emptyList<String>())
        val version = body.getAsJsonArray("resource_links")[0].asJsonObject.rows("versions").last()
        version.add("canvas", marker)
        val linked = Message.from(body)
        val history = Conversation("s", "bot", window = MessageWindow(listOf(linked), "", "tail"))
        assertEquals("c", key.row(chat(linked))?.resource?.id)
        assertEquals("c", key.row(history)?.resource?.id)
        assertNull(key.row(history.copy(window = null)))
        assertNull(key.row(history.copy(id = "other")))
        assertNull(key.copy(reply = "other").row(chat(linked)))
        assertNull(key.copy(version = 1).row(chat(linked)))
        assertNull(key.row(chat(linked.copy(interrupted = true))))
        marker.addProperty("mode", "isolated")
        assertNull(key.row(chat(Message.from(body))))
    }

    @Test fun replyTimelineAndImageGroups() {
        val images = row(files).apply {
            val items = getAsJsonArray("items")
            val first = items[0].asJsonObject
            first.addProperty("name", "one.jpg")
            first.addProperty("mime_type", "image/jpeg")
            first.addProperty("preview_kind", "image")
            items.add(first.deepCopy().apply { addProperty("id", "g"); addProperty("name", "two.jpg") })
        }
        val work = row(artifact)
        val version = work.rows("versions").last()
        version.add("canvas", json("schema" to 1, "mode" to "standalone", "kind" to "html", "complete" to true, "assets" to emptyList<String>()))
        val line = row("""{"unit":"kW","initial":600,"points":[{"minute":480,"value":24,"image":"f"},{"minute":720,"value":32,"image":"g"}]}""")
        version.add("timeline", line)
        fun message() = Message.from(json("id" to "reply", "role" to "assistant", "status" to "sent", "resource_links" to listOf(images, work)))
        val sent = message()
        assertEquals(sent.results, Message.from(sent.wire()).results)
        val path = "/api/v1/message-resources/c/versions/2"
        fun links(row: Message = message()) = ResultLinks(row.results) { _, _ -> }
        val links = links(sent)
        val player = requireNotNull(links.players[path])
        assertEquals("10:00", player.time)
        assertEquals(28.0, player.value, 0.001)
        assertEquals("f", player.frame.item.id)
        player.seek(540)
        assertEquals(25.25, player.value, 0.001)
        player.seek(Int.MAX_VALUE)
        assertEquals("g", player.frame.item.id)
        assertEquals("12:00", player.time)
        val opened = mutableListOf<ChatResult>()
        val viewer = ResultLinks(sent.results) { file, _ -> opened += file }
        listOf("cover", "gallery", "chart", "poster").forEach { viewer.activate(sent.results.getValue(path), "$path#$it") }
        assertEquals(listOf("f", "f", sent.results.getValue(path).item.id, sent.results.getValue(path).item.id), opened.map { it.item.id })
        assertEquals(sent.results[path], links.resolve("$path#at=720"))
        listOf("#at=721", "#at=0480", "#at=-1", "#at=720#table", "#js", "?version=2", "#").forEach {
            assertNull(links.resolve(path + it))
        }
        val photo = "/api/v1/message-resources/a/files/f"
        assertNull(links.resolve("$photo#chart"))
        fun groups(gap: String) = androidx.compose.ui.text.buildAnnotatedString {
            pushStringAnnotation("image", photo); append("One"); pop()
            append(gap)
            pushStringAnnotation("image", photo.dropLast(1) + "g"); append("Two"); pop()
        }.imageGroups(links).map { it.size }
        assertEquals(listOf(2), groups(" \n"))
        assertEquals(listOf(1, 1), groups("分开"))
        assertTrue(links(sent.copy(interrupted = true)).players.isEmpty())
        line.rows("points").last().addProperty("image", "unknown")
        assertTrue(links().players.isEmpty())
        assertNotNull(links().resolve(path))
        line.rows("points").last().addProperty("image", "f")
        line.rows("points").last().addProperty("minute", 480)
        assertTrue(links().players.isEmpty())
        line.rows("points").last().addProperty("minute", 720)
        version.remove("canvas")
        assertTrue(links().players.isEmpty())
    }

    @Test fun replyCanvasOnlyGetsTheExactGrant() = runBlocking {
        MockWebServer().use { server ->
            val client = auth(server).canvasClient()
            val key = CanvasKey("owner", "s", "c", 2, reply = "reply")
            server.enqueue(MockResponse().setResponseCode(403))
            assertEquals(403, (runCatching { client.request(key) }.exceptionOrNull() as ApiFailure).status)
            val request = server.takeRequest()
            assertEquals("/api/v1/message-resources/c/versions/2/canvas?reply_id=reply", request.path)
            assertEquals("Bearer synthetic", request.getHeader("Authorization"))
            assertTrue(runCatching { client.request(key, json()) }.isFailure)
            assertEquals(1, server.requestCount)
        }
    }

    @Test fun chatImageSources() {
        val origin = "https://example.invalid"
        for (path in listOf("/api/photo.png", "/api/v1/attachments/photo-1/content")) {
            assertEquals(path, chatImagePath(path, origin))
            assertEquals(path, chatImagePath(origin + path, origin))
        }
        for (url in listOf("file:///api/a.png", "//example.invalid/api/a.png", "$origin.other/api/a.png",
            "/api/../a.png", "/api/a.svg", "/api/a.png?next=x", "/api/v1/attachments/x/content#x")) {
            assertNull(chatImagePath(url, origin))
        }
    }

    @Test fun markdownImageUsesBoundedSameOriginReader() = runBlocking {
        MockWebServer().use { server ->
            val client = auth(server)
            val path = "/api/photo.png"
            for (forbidden in listOf("https://example.invalid$path", "/api/v1/attachments/x/content", "/api/me")) {
                assertTrue(runCatching { client.chatImageContent(forbidden) }.isFailure)
            }
            assertEquals(0, server.requestCount)
            server.enqueue(MockResponse().setResponseCode(302).setHeader("Location", "/next"))
            server.enqueue(MockResponse().setHeader("Content-Type", "image/svg+xml").setBody("<svg/>"))
            repeat(2) { assertTrue(runCatching { client.chatImageContent(path) }.isFailure) }
            server.enqueue(MockResponse().setHeader("Content-Type", "image/png").setBody("png"))
            assertEquals("png", client.chatImageContent(path).decodeToString())
            assertEquals(3, server.requestCount)
            repeat(3) {
                val request = server.takeRequest()
                assertEquals(path, request.path)
                assertNotNull(request.getHeader("Authorization"))
            }
        }
    }

    @Test fun longDownloadNamesPreserveExtension() {
        val file = card(files).items.single()
        for (base in listOf("a", "设计", "x😀")) {
            val name = file.copy(name = "../../" + base.repeat(600) + ".PDF").filename
            assertTrue(name.endsWith(".PDF"))
            assertFalse(name.contains("/") || name.contains("�"))
            assertTrue(name.toByteArray().size <= 220)
            assertTrue(distinctName(name) { it == name }.endsWith(" (1).PDF"))
        }
        assertEquals("received-file", file.copy(name = "../..").filename)
        assertEquals("plan.txt", file.copy(name = "x\\plan.txt").filename)
    }

    @Test fun legacyHTML() {
        for (marker in listOf("{}", "null", """{"schema":1}""")) {
            val page = card(artifact.replace("\"version\":2", "\"version\":2,\"canvas\":$marker")).items.last()
            assertEquals("design.html", page.name)
            assertNull(page.canvas)
        }
    }

    @Test fun samplesAndFallback() {
        assertEquals("report.pdf", Message.from(message(files)).resource?.items?.single()?.name)
        assertEquals(512L, card(transfer).items.single().bytes_done)
        assertEquals(2L, card(artifact).items.last().version)
        assertNull(Message.from(message(files, "user")).resource)
        assertNull(Message.from(message(artifact)).resource)
        for (bad in listOf("{}", files.replace("files", "future"), files.replace(":1,", ":2,"),
                files.replace(":1,", ":1.3,"), files.replace("\"f\"", "\"..\""), files.replace("\"f\"", "\"%2e%2e\""))) {
            val message = Message.from(message(bad))
            assertNull(message.resource)
            assertEquals("报告", message.transcriptText)
        }
    }

    @Test fun snapshotRevision() {
        val old = message(files)
        val newer = message(files).apply { obj("resource_card")!!.addProperty("rev", 4); addProperty("content", "") }
        fun snapshot(vararg messages: JsonObject) = json("sessions" to listOf(json("id" to "s", "messages" to messages)))
        val previous = mergeWorkspace(Workspace(), snapshot(old, newer, old))
        for (delta in listOf(snapshot(old), snapshot(newer))) {
            val merged = mergeWorkspace(previous, delta)
            val message = merged.sessions.single().messages.single()
            assertEquals(4L, message.resource?.rev)
            assertEquals("报告", message.text)
        }
        assertEquals(1L, Conversation.from(json("id" to "s2", "messages" to listOf(old)))
            .mergeResources(previous.sessions.single()).messages.single().resource?.rev)
        for (type in listOf("session.updated", "message.created")) assertTrue(WorkspaceEvent("a", type, "s", json()).invalidatesWorkspace())
        assertTrue(null.invalidatesWorkspace())
    }

    @Test fun reconnectAndAccountChange() = runBlocking {
        var account = "account-a"
        var rev = 4
        val endpoint = object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?) = when {
                path == "/api/me" -> json("subject" to account, "user_id" to account)
                path.substringBefore('?') == "/api/v1/workspace" -> {
                    val row = message(files).apply { obj("resource_card")!!.addProperty("rev", rev) }
                    json("cursor" to "c1", "sessions" to listOf(json("id" to "s", "messages" to listOf(row))))
                }
                path == "/api/v1/workspace/delta?since=c1&message_limit=48&session_ids=s" -> json("resync_required" to true)
                else -> error(path)
            }
        }
        val repo = Repository(endpoint, "")
        val initial = repo.load()
        rev = 1
        val reconnected = repo.load(initial, sessionIds = setOf("s"))
        assertEquals(4L, reconnected.sessions.single().messages.single().resource?.rev)
        account = "account-b"
        val switched = repo.load(reconnected, sessionIds = setOf("s"))
        assertEquals(1L, switched.sessions.single().messages.single().resource?.rev)
    }

    @Test fun ambiguousRows() {
        for (value in listOf(files, artifact, transfer)) {
            val original = card(value)
            assertEquals(original, MessageResource.parse(original.wire(), original.id))
            val missing = row(value).apply { remove("title") }
            assertNull(MessageResource.parse(missing, original.id))
            val invalid = row(value)
            val item = invalid.rows(if (original.kind == "artifact") "versions" else "items").first()
            item.addProperty(if (original.kind == "artifact") "id" else "version", "1")
            assertNull(MessageResource.parse(invalid, original.id))
        }
    }

    @Test fun fullResourceBoundaries() = runBlocking {
        val file = card(files)
        val batch = file.copy(items = List(10) { file.items.single().copy(id = "entry-$it", size_bytes = 20L * 1024 * 1024) })
        assertEquals(batch, MessageResource.parse(batch.wire(), batch.id))
        val versions = card(artifact)
        val all = versions.copy(items = List(50) { versions.items.first().copy(version = it + 1L, size_bytes = 65536) })
        assertEquals(all, MessageResource.parse(all.wire(), all.id))
        val source = "x".repeat(4095) + "😀" + "y".repeat(65536 - 4095 - 4)
        MockWebServer().use { server ->
            val client = auth(server).resourceClient()
            server.enqueue(MockResponse().setBody(source))
            val blocks = resourceTextBlocks(client.preview(all, all.items.last()).text)
            assertFalse(blocks.any { it.first().isLowSurrogate() })
            assertEquals(source, blocks.joinToString(""))
            assertEquals("/api/v1/message-resources/c/versions/50", server.takeRequest().path)
        }
    }

    @Test fun deviceErrors() {
        assertEquals("送达未确认，请先核对接收目录", resourceError("DELIVERY_UNKNOWN").first)
        assertEquals("设备忙，请稍后重试", resourceError("BUSY").first)
        val quota = ApiFailure(413, json("code" to "CLOUD_STORAGE_QUOTA_EXCEEDED"))
        assertEquals("个人云空间不足，请清理文件后重试" to "Personal cloud storage is full. Delete files and try again.", resourceError(quota))
    }

    @Test fun transferActions() {
        val running = card(transfer)
        assertEquals(listOf("cancel"), running.actions)
        val item = running.items.single().copy(status = "failed")
        for (state in listOf("partial", "failed", "canceled")) {
            fun actions(vararg entries: ResourceItem) = running.copy(status = state, items = entries.toList()).actions
            assertTrue(actions(item).isEmpty())
            val safe = item.copy(retryable = true)
            assertEquals(listOf("retry"), actions(safe))
            assertTrue(actions(safe.copy(error_code = "SOURCE_RETAINED"), safe.copy(status = "completed"),
                safe.copy(error_code = "DELIVERY_UNKNOWN")).isEmpty())
        }
        assertEquals(listOf("cancel"), running.copy(status = "pending").actions)
        assertTrue(running.copy(status = "completed").actions.isEmpty())
    }

    private suspend fun auth(server: MockWebServer): AuthClient {
        server.start(InetAddress.getByName("127.0.0.1"), 0)
        val gateway = Gateway("http://127.0.0.1:${server.port}")
        val store = MemorySessionStore().apply {
            value = TokenSession("synthetic", "test@example.test", System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId)
        }
        return AuthClient(gateway, store).also { assertNotNull(it.restore()) }
    }

    @Test fun transferConflictKeepsReasonAndRefreshesOnce() = runBlocking {
        MockWebServer().use { server ->
            val client = auth(server).resourceClient()
            val card = card(transfer)
            for (code in listOf("BUSY", "CLOUD_STORAGE_QUOTA_EXCEEDED", "CONFLICT", "")) {
                server.enqueue(MockResponse().setResponseCode(409).setBody(json("code" to code).toString()))
                server.enqueue(MockResponse().setBody(card.copy(rev = 4).wire().toString()))
                val errors = mutableListOf<Pair<String, String>>()
                val updated = client.submitTransfer(card, "cancel") { errors.add(it) }
                assertEquals(4L, updated.rev)
                assertEquals(listOf(resourceError(code.ifBlank { "CONFLICT" })), errors)
                val post = server.takeRequest()
                assertEquals("POST", post.method)
                assertEquals("${card.path}/cancel", post.path)
                val get = server.takeRequest()
                assertEquals("GET", get.method)
                assertEquals(card.path, get.path)
            }
            assertEquals(8, server.requestCount)
        }
    }

    @Test fun fixedOwnerPaths() = runBlocking {
        MockWebServer().use { server ->
            val auth = auth(server)
            val client = auth.resourceClient()
            val data = "<script>location='file:///private'</script>"
            val versions = card(artifact)
            val entry = versions.items.first().copy(size_bytes = data.length.toLong())
            server.enqueue(MockResponse().setBody(data))
            assertEquals(data, client.preview(versions.copy(items = listOf(entry)), entry).text)
            val request = server.takeRequest()
            assertEquals("/api/v1/message-resources/c/versions/1", request.path)
            assertEquals("Bearer synthetic", request.getHeader("Authorization"))
            assertEquals("no-store", request.getHeader("Cache-Control"))
            assertNull(request.getHeader("Cookie"))
            val files = card(files)
            server.enqueue(MockResponse().setResponseCode(307).setHeader("Location", "/unexpected"))
            assertEquals(307, (runCatching { client.preview(files, files.items.first()) }.exceptionOrNull() as ApiFailure).status)
            assertEquals("/api/v1/message-resources/a/files/f", server.takeRequest().path)
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
            val transfer = card(transfer)
            assertEquals(503, (runCatching { client.update(transfer, "cancel") }.exceptionOrNull() as ApiFailure).status)
            val post = server.takeRequest()
            assertEquals("POST", post.method)
            assertEquals("/api/v1/message-resources/b/cancel", post.path)
            assertEquals("""{"rev":3}""", post.body.readUtf8())
            auth.clearSession()
            assertTrue(runCatching { client.update(transfer, "cancel") }.exceptionOrNull() is SessionExpired)
            assertEquals(3, server.requestCount)
        }
    }

    @Test fun cancelAndBound() = runBlocking {
        MockWebServer().use { server ->
            val client = auth(server).resourceClient()
            val card = card(files)
            val item = card.items.first()
            val tooLarge = item.copy(size_bytes = 1024 * 1024 + 1)
            assertEquals(413, (runCatching { client.preview(card, tooLarge) }.exceptionOrNull() as ApiFailure).status)
            assertEquals(0, server.requestCount)
            server.enqueue(MockResponse().setResponseCode(206).setBody("x".repeat(1024)))
            assertEquals(206, (runCatching { client.preview(card, item) }.exceptionOrNull() as ApiFailure).status)
            server.takeRequest()
            server.enqueue(MockResponse().setBody("short"))
            assertTrue(runCatching { client.preview(card, item) }.exceptionOrNull() is ApiFailure)
            server.takeRequest()
            server.enqueue(MockResponse().setBody("x".repeat(1024)).setBodyDelay(2, TimeUnit.SECONDS))
            val pending = launch(Dispatchers.IO) { client.preview(card, item) }
            assertNotNull(server.takeRequest(2, TimeUnit.SECONDS))
            withTimeout(1000) { pending.cancelAndJoin() }
            assertTrue(pending.isCancelled)
            for (length in listOf(5L, 7L)) assertTrue(runCatching {
                copyResource("123456".byteInputStream(), ByteArrayOutputStream(), length)
            }.exceptionOrNull() is ApiFailure)
            assertEquals("plan (1).txt", distinctName("../../plan.txt") { it == "plan.txt" })
        }
    }
}
