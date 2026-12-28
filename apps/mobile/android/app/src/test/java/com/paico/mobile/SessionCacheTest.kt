package com.paico.mobile

import com.google.gson.JsonParser
import org.junit.Assert.*
import org.junit.Test
import kotlinx.coroutines.runBlocking

class SessionCacheTest {
    @Test fun confirmedUploadsReleaseBytesWithoutDeletingHistory() = runBlocking {
        val endpoint = PreviewEndpoint(false)
        val api = Repository(endpoint, "test")
        val session = api.createConversation("bot-1")
        val before = endpoint.storageUsed
        suspend fun file(name: String) = api.uploadAttachment(session.botId, session.id, "demo-mac", name, "text/plain", "abc".toByteArray())
        val sent = file("note.txt")
        api.chat(session.botId, "正文", session.id, attachmentIds = listOf(sent.id))
        val old = api.sessionCache(session.id)
        file("draft.txt")
        assertEquals("SESSION_CACHE_CHANGED", (runCatching {
            api.clearSessionCache(session.id, old.str("version"))
        }.exceptionOrNull() as ApiFailure).body.str("code"))
        val info = api.sessionCache(session.id)
        assertEquals("6", info.str("size_bytes"))
        assertFalse(api.clearSessionCache(session.id, info.str("version")))
        assertEquals(before, endpoint.storageUsed)
        val message = api.conversationMessages(session.id).first { it.role == "user" }
        assertEquals("正文", message.text)
        assertEquals("true", message.wire().rows("attachments").single().str("cleared"))
        assertTrue(runCatching { api.attachmentContent(sent) }.isFailure)
    }

    @Test fun clearedMetadataSurvivesHistoryAndNeverStartsCanvas() {
        val uploads = Message.from(JsonParser.parseString("""{"id":"m","role":"user","content":"保留正文",
            "attachments":[{"id":"p","filename":"海报.png","mime_type":"image/png","size_bytes":32,"kind":"image","cleared":true}],
            "local_files":[{"node_id":"desk","device_name":"电脑","name":"临时.py","path":"","size_bytes":21,"cleared":true},
            {"node_id":"desk","device_name":"电脑","name":"项目.py","path":"/project/项目.py","size_bytes":21}]}""").asJsonObject)
        val history = uploads.wire()
        assertEquals("保留正文", uploads.text)
        assertEquals("true", history.rows("attachments").single().str("cleared"))
        assertEquals("true", history.rows("local_files").first().str("cleared"))
        assertEquals("/project/项目.py", Message.from(history).localFiles.last().path)
        val page = Message.from(JsonParser.parseString("""{"id":"web","role":"assistant","status":"sent","content":"活动页",
            "resource_card":{"id":"web","kind":"artifact","schema":1,"title":"活动页","rev":2,"status":"cleared",
            "versions":[{"version":1,"name":"活动页.html","mime_type":"text/html","size_bytes":90,
            "canvas":{"schema":1,"kind":"html","mode":"standalone","complete":true,"assets":[]}}]}}""").asJsonObject)
        assertFalse(page.canvasEligible)
        assertEquals("活动页.html", page.resource?.items?.single()?.name)
        assertTrue(runCatching { page.resource!!.run { path(items.single()) } }.isFailure)
    }
}
