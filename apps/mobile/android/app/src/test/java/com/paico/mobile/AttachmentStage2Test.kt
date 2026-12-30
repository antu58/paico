package com.paico.mobile

import com.sun.net.httpserver.HttpServer
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.runBlocking
import java.net.InetSocketAddress
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import org.junit.Assert.*
import org.junit.Test

class AttachmentStage2Test {
    private val png = java.util.Base64.getDecoder().decode("iVBORw0KGgoAAAANSUhEUgAAACAAAAAYCAIAAAAUMWhjAAAASElEQVR4nGNQUrejKWIYRhaYOKZgotLuO+ShUQuoZoFfVAN5aJBZcO/xL+LRqAU0sWDop6KVW58Sg0ayBUM/kqljAY3Q0LcAADOfU6HrDV2+AAAAAElFTkSuQmCC")

    @Test fun attachmentOnlySendCancelAndCascadeRestoreQuota() = runBlocking {
        val endpoint = PreviewEndpoint(false)
        val r = Repository(endpoint, "test")
        fun used() = endpoint.storageUsed
        val baseline = used()
        val bot = run {
            r.paiDraft.apply { name = "Archive"; purpose = "Organize documents" }
            val created = r.createMember("demo-mac")
            r.load().bots.single { it.id == created }
        }
        val session = r.createConversation(bot.id)
        val fileBytes = "test document".toByteArray()
        val image = r.uploadAttachment(bot.id, session.id, "demo-mac", "photo.png", "application/octet-stream", png)
        val file = r.uploadAttachment(bot.id, session.id, "demo-mac", "document.txt", "text/plain", fileBytes)
        assertEquals("image", image.kind)
        assertEquals("image/png", image.mime_type)
        assertEquals("file", file.kind)
        assertEquals(baseline + png.size + fileBytes.size, used())
        assertArrayEquals(png, r.attachmentContent(image))
        assertArrayEquals(fileBytes, r.attachmentContent(file))
        r.deleteAttachment(file.id)
        assertEquals(baseline + png.size, used())
        val other = r.createConversation(bot.id)
        assertEquals(409, (runCatching { r.chat(bot.id, "", other.id, attachmentIds = listOf(image.id)) }.exceptionOrNull() as ApiFailure).status)
        r.chat(bot.id, "", session.id, attachmentIds = listOf(image.id))
        val user = r.conversationMessages(session.id).first()
        assertTrue(user.id.isNotBlank())
        assertEquals("", user.text)
        assertEquals(listOf(image), user.attachments)
        assertEquals(user, r.load().sessions.single { it.id == session.id }.messages.first())
        assertTrue(r.load().sessions.single { it.id == session.id }.needsDeleteConfirmation)
        assertEquals(409, (runCatching { r.deleteAttachment(image.id) }.exceptionOrNull() as ApiFailure).status)
        assertEquals(409, (runCatching { r.chat(bot.id, "", session.id, attachmentIds = listOf(image.id)) }.exceptionOrNull() as ApiFailure).status)
        r.deleteConversation(session.id)
        assertEquals(baseline, used())
        val draft = r.uploadAttachment(bot.id, other.id, "demo-mac", "draft.txt", "text/plain", fileBytes)
        assertNotNull(r.attachmentContent(draft))
        r.deleteBot(bot)
        assertEquals(baseline, used())
        assertEquals(404, (runCatching { r.attachmentContent(draft) }.exceptionOrNull() as ApiFailure).status)
    }

    @Test fun attachmentLimitsUseAuthoritativeErrorsAndDoNotBindRejectedDrafts() = runBlocking {
        val r = Repository(PreviewEndpoint(false), "test")
        val session = r.createConversation("bot-1")
        val tooLarge = runCatching { r.uploadAttachment(session.botId, session.id, "demo-mac", "large", "application/octet-stream",
            ByteArray(20 * 1024 * 1024 + 1)) }.exceptionOrNull() as ApiFailure
        assertEquals(413, tooLarge.status)
        assertEquals("ATTACHMENT_TOO_LARGE", tooLarge.body.str("code"))
        val largeImage = ByteArray(14 * 1024 * 1024).also { png.copyInto(it) }
        val drafts = List(3) { i -> r.uploadAttachment(session.botId, session.id, "demo-mac", "$i.png", "image/png", largeImage) }
        val rejected = runCatching { r.chat(session.botId, "", session.id, attachmentIds = drafts.map { it.id }) }.exceptionOrNull() as ApiFailure
        assertEquals("CHAT_IMAGE_SIZE_EXCEEDED", rejected.body.str("code"))
        assertTrue(r.conversationMessages(session.id).isEmpty())
        drafts.forEach { r.deleteAttachment(it.id) }
        val full = Repository(PreviewEndpoint(false, 5L * 1024 * 1024 * 1024), "test")
        val fullSession = full.createConversation("bot-1")
        val quota = runCatching { full.uploadAttachment(fullSession.botId, fullSession.id, "demo-mac", "photo.png", "image/png", png) }.exceptionOrNull() as ApiFailure
        assertEquals(413, quota.status)
        assertEquals("CLOUD_STORAGE_QUOTA_EXCEEDED", quota.body.str("code"))
        assertEquals(5L * 1024 * 1024 * 1024, quota.body.str("quota_bytes").toLong())
        val fresh = newDraftSessionId()
        val rejectedFirst = runCatching { full.chatDelivery("bot-1", "hello", "", newSessionId = fresh,
            clientMessageId = newDraftSessionId()) }.exceptionOrNull() as ApiFailure
        assertEquals(413, rejectedFirst.status)
        assertEquals("CLOUD_STORAGE_QUOTA_EXCEEDED", rejectedFirst.body.str("code"))
        assertTrue(full.load().sessions.none { it.id == fresh })
    }

    @Test fun realHttpMultipartAndProtectedImageReadRotateBearerWithoutQueryOrRedirect() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val foreign = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val leaked = AtomicInteger()
        val refreshes = AtomicInteger()
        val headers = CopyOnWriteArrayList<String>()
        val queries = CopyOnWriteArrayList<String>()
        val multipart = CopyOnWriteArrayList<String>()
        foreign.createContext("/") { exchange -> exchange.use { leaked.incrementAndGet(); it.sendResponseHeaders(200, -1) } }
        foreign.start()
        server.createContext("/api/v1/attachments") { exchange ->
            exchange.use {
                val bearer = exchange.requestHeaders.getFirst("Authorization").orEmpty()
                headers += bearer
                queries += exchange.requestURI.rawQuery.orEmpty()
                val path = exchange.requestURI.path
                if (bearer != "Bearer fresh") {
                    exchange.sendResponseHeaders(401, -1)
                    return@createContext
                }
                when {
                    path.endsWith("/redirect/content") -> {
                        exchange.responseHeaders.set("Location", "http://127.0.0.1:${foreign.address.port}/")
                        exchange.sendResponseHeaders(302, -1)
                    }
                    exchange.requestHeaders.getFirst("Range") == "bytes=1-3" -> {
                        exchange.responseHeaders.set("Accept-Ranges", "bytes")
                        exchange.responseHeaders.set("Content-Range", "bytes 1-3/${png.size}")
                        exchange.sendResponseHeaders(206, 3)
                        exchange.responseBody.write(png, 1, 3)
                    }
                    exchange.requestMethod == "POST" -> {
                        multipart += exchange.requestHeaders.getFirst("Content-Type").orEmpty()
                        multipart += String(exchange.requestBody.readBytes(), Charsets.ISO_8859_1)
                        val reply = json("id" to "uploaded", "filename" to "fixture.txt", "mime_type" to "text/plain",
                            "kind" to "file", "size_bytes" to 9L, "content_url" to "/api/v1/attachments/uploaded/content").toString().toByteArray()
                        exchange.sendResponseHeaders(201, reply.size.toLong())
                        exchange.responseBody.write(reply)
                    }
                    else -> {
                        exchange.responseHeaders.set("Content-Type", "image/png")
                        exchange.sendResponseHeaders(200, png.size.toLong())
                        exchange.responseBody.write(png)
                    }
                }
            }
        }
        server.start()
        try {
            val gw = Gateway("http://127.0.0.1:${server.address.port}")
            val store = MemorySessionStore().apply {
                value = TokenSession("expired-on-server", "test@skiff.test", System.currentTimeMillis() + 600_000,
                    gw.transport, gw.clientId, refresh = "refresh")
            }
            val client = AuthClient(gw, store, Transport { path, _, body, _ ->
                assertEquals("/oauth2/token", path)
                assertTrue(body!!.contains("refresh_token=refresh"))
                refreshes.incrementAndGet()
                HttpReply(json("access_token" to "fresh", "refresh_token" to "rotated", "expires_in" to 900))
            })
            client.restore()
            val repo = Repository(client, "test")
            val valid = Attachment("image", "photo.png", "image/png", png.size.toLong(), "image", "/api/v1/attachments/image/content")
            listOf(async { repo.attachmentContent(valid) }, async { repo.attachmentContent(valid) }).awaitAll().forEach { assertArrayEquals(png, it) }
            assertArrayEquals(png.copyOfRange(1, 4), repo.attachmentRange(valid, 1L..3L))
            assertTrue(runCatching { repo.attachmentRange(valid.copy(size_bytes = valid.size_bytes + 1), 1L..3L) }.isFailure)
            assertTrue(runCatching { repo.attachmentRange(valid, 2L..4L) }.isFailure)
            assertEquals(1, refreshes.get())
            assertEquals("rotated", store.value?.refresh)
            assertTrue(headers.contains("Bearer expired-on-server"))
            assertTrue(headers.count { it == "Bearer fresh" } >= 2)
            val file = repo.uploadAttachment("bot-id", "session-id", "demo-mac", "fixture.txt", "text/plain", "file data".toByteArray())
            assertEquals("uploaded", file.id)
            assertTrue(multipart.first().startsWith("multipart/form-data; boundary="))
            assertTrue(multipart.last().contains("name=\"bot_id\""))
            assertTrue(multipart.last().contains("bot-id"))
            assertTrue(multipart.last().contains("name=\"session_id\""))
            assertTrue(multipart.last().contains("session-id"))
            assertTrue(multipart.last().contains("name=\"client_upload_id\""))
            assertTrue(multipart.last().contains("name=\"file\"; filename=\"fixture.txt\""))
            assertTrue(multipart.last().contains("file data"))
            assertTrue(runCatching { repo.attachmentContent(valid.copy(content_url = "http://127.0.0.1:${foreign.address.port}/")) }.isFailure)
            assertTrue(runCatching { repo.attachmentContent(valid.copy(content_url = valid.content_url + "?token=secret")) }.isFailure)
            assertTrue(runCatching { client.attachmentContent("/api/v1/attachments/redirect/content") }.isFailure)
            assertTrue(queries.all(String::isBlank))
            assertEquals(0, leaked.get())
        } finally { server.stop(0); foreign.stop(0) }
    }

    @Test fun explicitShellIsIdempotentHiddenUntilUploadAndHiddenAgainAfterLastDelete() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "test")
        val id = newDraftSessionId()
        val shell = repo.createConversation("secretary", id)
        assertEquals(id, shell.id)
        assertEquals(id, repo.createConversation("secretary", id).id)
        assertFalse(repo.load().sessions.any { it.id == id })
        assertFalse(repo.memberSessions("secretary").any { it.id == id })
        val draft = repo.uploadAttachment("secretary", id, "demo-mac", "notes.txt", "text/plain", "notes".toByteArray())
        assertEquals(id, repo.load().sessions.single { it.id == id }.id)
        assertEquals(409, (runCatching { repo.createConversation("secretary", id) }.exceptionOrNull() as ApiFailure).status)
        repo.deleteAttachment(draft.id)
        assertFalse(repo.load().sessions.any { it.id == id })
        assertFalse(repo.memberSessions("secretary").any { it.id == id })
        assertEquals(id, repo.createConversation("secretary", id).id)
        assertEquals(409, (runCatching { repo.chatDelivery("secretary", "collision", "", newSessionId = id,
            clientMessageId = newDraftSessionId()) }.exceptionOrNull() as ApiFailure).status)
    }

}
