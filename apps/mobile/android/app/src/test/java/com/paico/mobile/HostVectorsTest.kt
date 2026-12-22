package com.paico.mobile

import com.google.gson.JsonParser
import java.io.File
import org.junit.Assert.*
import org.junit.Test

private fun vector(name: String) = JsonParser.parseString(
    File("../../../../packages/protocol/testdata/host-v1/$name.json").readText()
)
internal fun hostCase(name: String) = vector("http").asJsonObject.obj(name)!!
internal fun hostBody(name: String) = hostCase(name).obj("body")!!

class HostVectorsTest {
    @Test fun onlyCurrentAuthorizedHostAllowsNewChat() {
        val sync = HostSync(HostAccount("test", "a".repeat(32), 1))
        sync.foreground(true)
        sync.connectionReady(true)
        val id = "b".repeat(32)
        assertEquals(HostResult.Applied, sync.finish(sync.begin()!!, hostBody("complete")))
        assertTrue(sync.current!!.canChat(id))
        assertFalse(sync.current!!.canChat("e".repeat(32)))
        sync.connectionReady(false)
        assertNull(sync.current)
        for (field in listOf("owned", "host_protocol", "capabilities")) {
            val partial = hostBody("complete").apply { rows("nodes").single().remove(field) }
            assertFalse(partial.hostSnapshot(null, true, false).canChat(id))
        }
    }

    @Test fun snapshots() {
        fun snapshot(key: String) = hostBody(key).hostSnapshot(null, true, false)
        assertEquals(HostStage.host_required, snapshot("zero").onboarding.stage)
        assertTrue(snapshot("attached").nodes.values.single().attached)
        val first = snapshot("first")
        assertTrue(first.onboarding.canCreateFirst)
        assertNull(first.nodes.values.single().protocol)
        for (key in listOf("first", "offline", "managed", "zero_agents", "disabled")) {
            val host = snapshot(key).nodes.values.single()
            assertFalse(host.capabilities.memoryRead)
            assertTrue(host.chatChoices.isEmpty())
        }
        assertTrue(snapshot("disabled").nodes.values.single().allAgentsDisabled)
        assertFalse(snapshot("zero_agents").nodes.values.single().allAgentsDisabled)
        assertTrue(snapshot("unknown_extension").onboarding.extensions.isEmpty())
        val complete = snapshot("complete")
        assertEquals("codex", complete.nodes.values.single().chatChoices.single().engine)
        val partial = hostBody("complete").apply { rows("nodes").single().remove("host_protocol") }
        assertFalse(partial.hostSnapshot(null, true, false).nodes.values.single().capabilities.memoryRead)
        partial.rows("nodes").single().addProperty("host_protocol", 0)
        assertTrue(runCatching { partial.hostSnapshot(null, true, false) }.isFailure)
        val removed = hostBody("removed").hostSnapshot(first, true, true)
        assertTrue(removed.nodes.isEmpty())
        val unchanged = hostBody("unchanged").hostSnapshot(removed, false, true)
        assertEquals(removed.copy(cursor = "next2"), unchanged)
        assertTrue(runCatching { hostBody("resync").hostSnapshot(unchanged, false, true) }.isFailure)
    }

    @Test fun authenticatedEventsAndLiveReads() {
        val sync = HostSync(HostAccount("test", "a".repeat(32), 1))
        val cursor = EventCursor(sync.account.userId)
        sync.foreground(true)
        val events = vector("sse").asJsonObject.rows("events")
        assertEquals(15, events.size)
        sync.connectionReady(events.first().obj("data")!!.hostStreamReady())
        for (row in events.drop(1)) {
            val frame = SseFrame(row.str("event"), row.str("id"), row.obj("data").toString())
            val event = requireNotNull(cursor.accept(frame))
            assertNull(cursor.accept(frame))
            sync.event(event)
        }
        assertEquals(HostResult.Applied, sync.finish(sync.begin()!!, hostBody("complete")))
        for (key in listOf("memory","entry")) {
            val receipt = hostCase(key)
            val id = receipt.str("path").substringAfter("entry_id=", "").ifBlank { null }
            val lease = sync.memoryLease("b".repeat(32), id)!!
            assertEquals(receipt.str("path"), lease.path)
            assertTrue(lease.content(receipt.obj("body")!!).isNotEmpty())
        }
    }
}
