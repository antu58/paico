package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test
import java.util.UUID

class HostPrivacyTest {
    private val marker = "memory-${UUID.randomUUID()}"
    private val legacy = json("id" to "pai", "kind" to "member", "name" to "Orbit", "skill_ids" to listOf("skill"),
        "memory" to marker, "memory_change" to json("at" to marker, "source" to "chat"),
        "last_memory_upkeep_at" to marker, "memory_hash" to marker, "entries" to listOf(marker))

    @Test fun fullDeltaAndDetailPreserveOnlyPublicFields() {
        val session = json("id" to "s", "bot_id" to "pai", "messages" to listOf(
            json("id" to "m", "role" to "user", "content" to "history")))
        val draft = NewSessionDraft(SessionDraftKey("account", "pai"), text = "draft")
        val drafts = NewSessionDrafts().put(draft)
        val full = mergeWorkspace(Workspace(), json("bots" to listOf(legacy), "sessions" to listOf(session)), true)
        val delta = mergeWorkspace(full, json("bots" to listOf(legacy)))
        val missing = mergeWorkspace(delta, json("cursor" to "next"))
        val detail = Bot.from(legacy)
        for (snapshot in listOf(full, delta, missing)) {
            assertFalse(snapshot.toString().contains(marker))
            assertEquals(detail, snapshot.bots.single())
            assertEquals("history", snapshot.sessions.single().messages.single().text)
            assertEquals("draft", drafts.retain("account", snapshot.bots.map { it.id }.toSet()).find(draft.selection)?.text)
        }
        assertEquals(setOf("skill"), detail.skills)
        assertFalse(gson.toJson(detail).contains(marker))
        assertFalse(Bot::class.java.declaredFields.any { it.name.startsWith("memory") })
    }

    @Test fun legacySummaryNeverReachesStateLogsOrTalkBack() {
        val cursor = EventCursor("owner")
        for ((index, type) in listOf(MEMORY_SAVE_EVENT_TYPE, "bot.memory.changed", "bot.updated").withIndex()) {
            val payload = legacy.deepCopy().apply {
                addProperty("status", "saved")
                addProperty("count", 2)
                addProperty("changed", true)
                addProperty("summary", marker)
            }
            val id = index.toString()
            val frame = SseFrame(type, id, json("event_id" to id, "type" to type, "user_id" to "owner",
                "resource_id" to "s", "payload" to payload).toString())
            val event = cursor.accept(frame)!!
            assertFalse(frame.toString().contains(marker))
            assertFalse(event.toString().contains(marker))
            if (type == MEMORY_SAVE_EVENT_TYPE) {
                val hint = (parseMemorySaveEvent(event) as MemorySaveUpdate.Show).hint
                assertEquals("2 long-term memories saved", hint.accessibilityLabel(true))
            }
            if (type != "bot.updated") assertNull(cursor.lastEventId)
        }
    }
}
