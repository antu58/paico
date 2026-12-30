package com.paico.mobile

import com.google.gson.JsonParser
import org.junit.Assert.*
import org.junit.Test
import kotlinx.coroutines.runBlocking

class SessionCacheTest {
    @Test fun historyConfirmationExpiresOnUploadAndRetainsTheSession() = runBlocking {
        val endpoint = PreviewEndpoint(false)
        val api = Repository(endpoint, "test")
        val session = api.createConversation("bot-1")
        val before = endpoint.storageUsed
        suspend fun file(name: String) = api.uploadAttachment(session.botId, session.id, "demo-mac", name, "text/plain", "abc".toByteArray())
        val sent = file("note.txt")
        api.chat(session.botId, "正文", session.id, attachmentIds = listOf(sent.id))
        val old = api.historyVersion(session.id)
        file("draft.txt")
        assertEquals("SESSION_HISTORY_CHANGED", (runCatching {
            api.clearSessionHistory(session.id, old)
        }.exceptionOrNull() as ApiFailure).body.str("code"))
        assertEquals("正文", api.conversationMessages(session.id).first { it.role == "user" }.text)
        assertArrayEquals("bc".toByteArray(), api.attachmentRange(sent, 1L..2L))
        assertTrue(runCatching { api.attachmentRange(sent, 1L..3L) }.isFailure)
        assertTrue(api.clearSessionHistory(session.id, api.historyVersion(session.id)) > 0)
        assertEquals(before, endpoint.storageUsed)
        assertTrue(api.conversationMessages(session.id).isEmpty())
        assertTrue(runCatching { api.attachmentContent(sent) }.isFailure)
    }

    @Test fun largePhotoIsReadInBoundedRangesAndRejectsALostSegment() = runBlocking {
        val size = (2L shl 20) + 1
        val item = Attachment("p", "photo.jpg", "image/jpeg", size, "image", "/api/v1/attachments/p/content")
        val ranges = mutableListOf<LongRange>()
        var short = false
        val api = Repository(object : Endpoint by PreviewEndpoint(false) {
            override suspend fun attachmentContent(path: String): ByteArray = error("not a bounded read")
            override suspend fun attachmentRange(path: String, size: Long, range: LongRange): ByteArray {
                ranges += range
                return ByteArray(range.count() - if (short) 1 else 0) { ranges.size.toByte() }
            }
        }, "test")
        val bytes = api.attachmentContent(item)
        assertEquals(size.toInt(), bytes.size)
        assertEquals(listOf(0L until (1L shl 20), (1L shl 20) until (2L shl 20), (size-1)..(size-1)), ranges)
        assertEquals(3,bytes.last().toInt())
        short = true
        assertTrue(runCatching { api.attachmentContent(item) }.isFailure)
    }

    @Test fun missedClearDropsLoadedPagesAndRejectsLateSnapshots() {
        val messages = listOf(Message("user", "old", "one"))
        val old = Conversation("main", "pai", messages = messages, revision = 2, window = MessageWindow(messages, "old", "new"))
        val after = old.copy(revision = 5, historyClearedThrough = 4, window = null, messages = listOf(Message("user", "new", "two")))
        val snapshot = json("session_ids" to listOf(old.id), "sessions" to listOf(after.wire().apply {
            add("changed_message_ids", gson.toJsonTree(listOf("two")))
        }))
        val next = mergeWorkspace(Workspace(sessions = listOf(old)), snapshot)
        assertEquals(listOf("two"), next.sessions.single().visibleMessages.map { it.id })
        assertNull(next.sessions.single().window)
        assertEquals(next.sessions, mergeWorkspace(next, json("sessions" to listOf(old.wire())), true).sessions)
    }

    @Test fun smallCopiesSurviveRestartOnlyUntilRevokedOrCleared() = runBlocking {
        val root = java.nio.file.Files.createTempDirectory("chat-media").toFile()
        try {
            val row = Conversation("main", "pai", revision = 8)
            val old = Message("user", "old", "one", position = 8)
            val photo = MediaRef(row.id, "picture", "desk")
            val png = byteArrayOf(-119,80,78,71,13,10,26,10)
            val html = MediaRef(row.id, "page")
            fun open() = MediaStore(root, 16).apply { bind("alice", listOf(row), setOf("desk")) }
            val store = open()
            store.load(photo) { png }
            store.load(html, html = true) { "<b>A</b>".toByteArray() }
            assertArrayEquals(png, store.load(photo) { error("cache miss") })
            store.load(MediaRef(row.id, "second")) { png }
            assertFalse(store.contains(html))
            val resumed = open()
            assertEquals(16L, resumed.bytes)
            resumed.clear(listOf(row))
            assertTrue(open().manual(photo, old))
            assertFalse(resumed.manual(photo, old.copy(position = 9)))
            assertTrue(resumed.manual(photo, old.copy(position = 9), 3L shl 20))
            resumed.load(photo) { png }
            assertFalse(resumed.manual(photo, old))
            resumed.bind("alice", listOf(row), emptySet())
            assertFalse(resumed.contains(photo))
            assertTrue(runCatching { resumed.load(html) { resumed.clear(listOf(row)); png } }.isFailure)
            resumed.load(html, html = true) { "<p>ok".toByteArray() }
            resumed.bind("alice", listOf(row.copy(historyClearedThrough = 8)), emptySet())
            assertEquals(0L, resumed.bytes)
            resumed.load(html) { ByteArray((2 shl 20) + 1) }
            resumed.load(html) { "binary".toByteArray() }
            assertEquals(0L, resumed.bytes)
            resumed.load(html) { png }
            resumed.bind("bob", listOf(row), emptySet())
            assertFalse(resumed.contains(html))
            resumed.reset()
            assertFalse(root.exists())
        } finally { root.deleteRecursively() }
    }

    @Test fun revokedCopiesAndLateReadsCannotReturnAfterRestart() = runBlocking {
        val root = java.nio.file.Files.createTempDirectory("revoked-media").toFile()
        try {
            val row = Conversation("s","b")
            val a = MediaRef(row.id, "a", "A")
            val b = MediaRef(row.id, "b", "B")
            val page = MediaRef(row.id, "page")
            val png = byteArrayOf(-119,80,78,71,13,10,26,10)
            MediaStore(root).apply {
                bind("me", listOf(row), setOf("A","B"))
                load(a) { png }
                load(b) { png }
                load(page,true) { "hello".toByteArray() }
            }
            val store = MediaStore(root)
            store.bind("me", listOf(row), setOf("A"))
            assertTrue(store.contains(a))
            assertFalse(store.contains(b))
            assertFalse(store.contains(page))
            assertTrue(runCatching { store.load(b) { png } }.isFailure)
            assertTrue(runCatching {
                store.load(page, true) {
                    store.bind("me", listOf(row), emptySet())
                    "hello".toByteArray()
                }
            }.isFailure)
            assertEquals(0L, store.bytes)
        } finally { root.deleteRecursively() }
    }

    @Test fun retirementAtSameVersionWinsEvenAfterALateSnapshot() {
        val item = ResourceItem("page.html", 12, "text/html", version = 1)
        val card = MessageResource("design", 2, "artifact", "Page", listOf(item, item.copy(version = 2)), "", "", "", "")
        val old = Message("assistant", "page", "design", resource = card)
        val newer = old.copy(resource = card.copy(items = listOf(item.copy(status = "cleared"), card.items.last())))
        assertEquals(newer, newer.mergeResource(old))
        assertEquals(newer, old.mergeResource(newer))
        assertEquals("cleared", Message.from(newer.wire()).resource?.items?.first()?.status)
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
