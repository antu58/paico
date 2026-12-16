package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class PlatformChatDefaultsTest {
    @Test fun platformDefaultAndDeviceExecutionAreIndependent() = runBlocking {
        val repo = Repository(PreviewEndpoint(true),"preview")
        val cloud = repo.load().nodes.single { it.isCloud }
        repo.setDefaultWorker(cloud,"agy")
        assertEquals("codex",repo.createConversation("bot-1").chatEngine)
        assertEquals("agy",repo.load().nodes.single { it.isCloud }.default_worker_engine)
    }

    @Test fun historicalSwitchIsDecodedButNotRendered() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val messages = repo.conversationMessages("s-1")
        val historical = messages.single { it.role == "system" }
        assertEquals("codex", historical.engineSwitch?.from_engine)
        assertEquals(historical, Message.from(historical.wire()))
        val other = Message("system","Other system message","other")
        assertEquals(messages.filterNot { it.id == historical.id } + other, chatTimeline(messages + other, null))
    }

    @Test fun chatSnapshotRoundTripsAndLegacySessionsCanOmitTheEngine() {
        val legacy = json("id" to "s", "bot_id" to "b")
        assertNull(Conversation.from(legacy).chatEngine)
        for (value in listOf(null, "", "  ")) {
            legacy.add("chat_engine", gson.toJsonTree(value))
            assertNull(Conversation.from(legacy).chatEngine)
        }
        for (id in listOf("copilot", "cursor", "kimi", "next-cli")) {
            val session = Conversation.from(json("id" to "s", "bot_id" to "b", "chat_engine" to id))
            assertEquals(id, Conversation.from(session.wire()).chatEngine)
        }
        val stored = Conversation.from(json("id" to "s", "bot_id" to "b", "chat_engine" to "agy",
            "chat_model" to "gemini-3", "chat_thinking" to "high"))
        assertEquals("gemini-3", stored.chat_model)
        assertEquals("high", stored.chat_thinking)
        assertEquals(stored, Conversation.from(stored.wire()))
    }

    @Test fun submittedDraftClearsImmediatelyAndOnlyUntouchedDraftRestores() {
        val draft = SubmittedDraft("s","hello",1L)
        val cleared = draft.clear(mapOf("s" to "hello","other" to "draft"))
        assertEquals(mapOf("other" to "draft"),cleared)
        assertEquals("hello",draft.restore(cleared,1L)["s"])
        assertEquals("new",draft.restore(cleared + ("s" to "new"),2L)["s"])
        assertFalse(draft.restore(cleared,3L).containsKey("s"))
    }

    @Test fun tinyStorageSegmentsAndOverQuota() {
        val usage = CloudUsage(100,1,9,10,90)
        val widths = usage.widths(100f,3f)
        assertEquals(100f,widths.sum(),0.001f)
        assertTrue(widths.first() >= 3)
        assertEquals(0f,usage.copy(free_bytes=0,worker_used_bytes=200).widths(100f,3f).last(),0f)
    }
}
