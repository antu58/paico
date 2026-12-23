package com.paico.mobile

import org.junit.Assert.*
import org.junit.Test

/** From apps/mobile/android run ./gradlew --offline :app:testUiTestUnitTest --tests com.paico.mobile.CanvasStateTest */
class CanvasStateTest {
    private var clock = 0L
    private var seq = 0L
    private val state = CanvasSession("account", "session") { clock }
    private val key = CanvasKey("account", "session", "m", 1)
    private val grant = CanvasGrant(key, Any(), "instance", "isolated")
    private val turn = LocalSend("account", Selection("bot", "session"), "继续", emptyList(), false, null, false, null, 1)
    private fun row(version: Long = 1) = json("id" to "m", "session_id" to "session", "role" to "assistant", "status" to "sent",
        "resource_card" to json("schema" to 1, "id" to "m", "rev" to version, "title" to "Demo", "kind" to "artifact",
            "versions" to listOf(json("name" to "demo.html", "mime_type" to "text/html", "version" to version, "size_bytes" to 60,
                "canvas" to json("schema" to 1, "kind" to "html", "mode" to "isolated", "complete" to true, "assets" to emptyList<String>())))))
    private fun change(raw: String = """{"focus":"A"}""") = state.change(key, grant.window, grant.instance, grant.origin, ++seq, true, true, raw)

    @Test fun roundTripViaRealChatRequest() = kotlinx.coroutines.runBlocking {
        val posts = mutableListOf<com.google.gson.JsonObject>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: com.google.gson.JsonObject?): com.google.gson.JsonElement {
                assertEquals("POST", method)
                assertEquals("/api/v1/bots/bot/chat", path)
                posts.add(checkNotNull(body))
                return json()
            }
        }, "fixture")
        turn.post(repo)
        assertFalse(posts.single().has("canvas_states"))
        assertTrue(state.open(grant, 1, row(), 3, "{}"))
        val file = DeviceFileRef("computer", "Computer", "file", "/file", 12)
        val slots = listOf(AttachmentDraft("a", "a", 1, Attachment("a", "a", "text/plain", 1, "file", ""), false),
            AttachmentDraft("ref", "file", 12, uploading = false, deviceFile = file))
        val sent = state.prepare(turn.copy(slots = slots)) { assertTrue(change()) }
        sent.post(repo)
        assertEquals(listOf("a"), posts.last().strings("attachment_ids"))
        assertEquals(file, DeviceFileRef.from(posts.last().rows("local_files").single()))
        val edit = posts.last().rows("canvas_states").single()
        assertEquals("A", edit.obj("state")!!.str("focus"))
        val retry = LocalChatTurns().begin(sent).fail(sent).retry(sent.key)!!.second
        assertFalse(retry.admit(Message.from(sent.bubble.wire())))
        assertTrue(change("""{"focus":"B"}"""))
        assertTrue(runCatching { state.prepare(turn.copy(key = "new")) {} }.isFailure)
        retry.post(repo)
        assertEquals(posts[1], posts[2])
        fun receipt(rev: Int) = Message.from(sent.bubble.wire().apply {
            addProperty("id", "server")
            add("canvas_ack", gson.toJsonTree(listOf(json("message_id" to "m", "version" to 1,
                "edit_id" to edit.str("edit_id"), "state_rev" to rev))))
        })
        val sse = Conversation("session", "bot", messages = listOf(receipt(4)))
        assertEquals(retry, LocalChatTurns().begin(retry).observe("account", listOf(sse)).rows.single())
        assertFalse(retry.admit(receipt(3)))
        assertTrue(retry.admit(receipt(4)))
        assertFalse(retry.admit(receipt(4)))
        assertEquals("B", state.freeze(turn.copy(key = "new")) {}.single().wire().obj("state")!!.str("focus"))
    }

    @Test fun putAndChatShareAnEdit() {
        assertTrue(state.open(grant, 1, row(), 5, "{}"))
        assertTrue(change())
        clock = 301
        val put = state.due(key)!!
        assertNull(state.due(key))
        val ack = CanvasAck(key, put.id, 6)
        assertEquals(put, state.freeze(turn) {}.single())
        assertTrue(change("""{"focus":"B"}"""))
        assertTrue(state.receive(key, 6, put.state, put.id))
        assertTrue(state.accepted(turn, listOf(ack)))
        state.saved(put, ack)
        clock += 301
        val newer = state.due(key)!!
        assertEquals(6, newer.base)
        state.saved(newer, CanvasAck(key, newer.id, 7))
        assertFalse(state.receive(key, 8, newer.state, newer.id))
        val next = turn.copy(key = "second")
        assertEquals(7, state.freeze(next) {}.single().base)
        assertFalse(state.accepted(next, listOf(CanvasAck(key, newer.id, 8))))
        assertTrue(state.accepted(next, listOf(CanvasAck(key, newer.id, 7))))
        assertTrue(state.freeze(turn) {}.isEmpty())
    }

    @Test fun expiredGrantAndLatePutFailureCannotAlterDelivery() {
        val short = CanvasGrant(key, grant.window, grant.instance, grant.origin, expires = 500)
        assertTrue(state.open(short, 1, row(), 0, "{}"))
        assertTrue(change())
        clock = 301
        val put = state.due(key)!!
        assertTrue(state.writing(put))
        assertEquals(put, state.freeze(turn) {}.single())
        assertTrue(state.accepted(turn, listOf(CanvasAck(key, put.id, 1))))
        assertFalse(state.writing(put))
        assertTrue(change("""{"focus":"B"}"""))
        state.saved(put, null)
        clock = 501
        assertFalse(change())
        assertTrue(state.freeze(turn) {}.isEmpty())
        assertNull(state.due(key))
    }

    @Test fun nullResourceIsNotCanvasEligible() {
        assertFalse(Message.from(row().apply { add("resource_card", null) }).canvasEligible)
    }

    @Test fun staticHasNoState() {
        val static = row().apply {
            obj("resource_card")!!.rows("versions").single().obj("canvas")!!.apply {
                addProperty("mode", "snapshot")
                addProperty("kind", "snapshot")
            }
        }
        val grant = CanvasGrant(key, Any(), "static", "verified", "snapshot")
        val parsed = Message.from(static)
        assertTrue(parsed.canvasEligible)
        assertTrue(grant.eligible(1, parsed.wire().apply { addProperty("session_id", key.session) }))
        assertFalse(state.open(grant, 1, static, 0, "{}"))
        assertFalse(Message.from(static.apply { remove("status") }).canvasEligible)
    }

    @Test fun strictJson() {
        for (raw in listOf("[]", """{"a":1,"a":2}""", """{"a":NaN}""", """{"a":1e999}""",
            """{"a":-9007199254740992}""", """{"a":[[[[[[]]]]]]}""", """{"a":"${"文".repeat(171)}"}""",
            """{"a":[${List(127) { 1 }.joinToString()}]}""", """{"a":1}""" + " ".repeat(4090), """{"a":1} {}""")) {
            assertNull(raw.take(50), canvasState(raw))
        }
        for (name in listOf("__proto__", "prototype", "constructor", "passWord", "credential", "secret", "token", "passcode", "x".repeat(41))) {
            assertNull(canvasState("""{"nested":{"$name":1}}"""))
        }
        assertNotNull(canvasState("""{"chart":[0,1.1,true,null,{"series":"甲"}]}"""))
    }

    @Test fun nativeCardsAndOrdinaryFilesStayNative() {
        for (field in listOf("question_card", "task_card", "secret_export_card", "execution_route", "source", "card_status")) {
            assertFalse(field, grant.eligible(1, row().apply { add(field, json()) }))
        }
        assertFalse(grant.eligible(1, row().apply { addProperty("attachment_count", 1) }))
        for (field in listOf("attachments", "local_files")) {
            assertFalse(field, grant.eligible(1, row().apply { add(field, gson.toJsonTree(listOf(json("name" to "ordinary.html")))) }))
        }
        fun named(name: String) = row().apply { obj("resource_card")!!.rows("versions").single().addProperty("name", name) }
        assertFalse(grant.eligible(1, named("demo.html.txt")))
        assertTrue(grant.eligible(1, named("DEMO.HTM")))
        assertTrue(grant.eligible(1, named("demo.html")))
    }

    @Test fun failClosed() {
        assertFalse(state.open(grant, 0, row(), 0, "{}"))
        for (bad in listOf(row().apply { addProperty("status", "streaming") }, row().apply { addProperty("interrupted", true) },
            row().apply { add("question_card", json()) }, row().apply { addProperty("role", "user") },
            row().apply { obj("resource_card")!!.rows("versions").single().remove("canvas") },
            row().apply { obj("resource_card")!!.rows("versions").single().obj("canvas")!!.addProperty("complete", false) },
            row().apply { obj("resource_card")!!.rows("versions").single().obj("canvas")!!.addProperty("mode", "images") })) {
            assertFalse(state.open(grant, 1, bad, 0, "{}"))
        }
        assertTrue(state.open(grant, 1, row(), 0, "{}"))
        val payload = """{"radius":14}"""
        assertFalse(state.change(key, grant.window, grant.instance, "other", ++seq, true, true, payload))
        assertFalse(state.change(key, Any(), grant.instance, grant.origin, ++seq, true, true, payload))
        assertFalse(state.change(key, grant.window, "old", grant.origin, ++seq, true, true, payload))
        assertFalse(state.change(key, grant.window, grant.instance, grant.origin, ++seq, false, true, payload))
        assertFalse(state.change(key, grant.window, grant.instance, grant.origin, ++seq, true, false, payload))
        assertFalse(state.change(key.copy(account = "other"), grant.window, grant.instance, grant.origin, ++seq, true, true, payload))
        assertFalse(state.change(key, grant.window, grant.instance, grant.origin, 1, true, true, payload))
        assertTrue(state.freeze(turn) {}.isEmpty())
    }

    @Test fun onlyThreeRecentEditsOnAnOrdinaryExistingChat() {
        repeat(5) { index ->
            val id = "m$index"
            val scope = key.copy(message = id)
            val frame = CanvasGrant(scope, Any(), "instance", "isolated")
            val source = row().apply {
                addProperty("id", id)
                obj("resource_card")!!.addProperty("id", id)
            }
            assertTrue(state.open(frame, 1, source, 0, "{}"))
            assertTrue(state.change(scope, frame.window, frame.instance, frame.origin, 1, true, true, """{"x":$index}"""))
            clock++
        }
        for (other in listOf(turn.copy(execute = true), turn.copy(text = ""), turn.copy(reply = ReplyTarget("m", false, false, null)))) {
            assertTrue(state.freeze(other) { fail() }.isEmpty())
        }
        assertEquals(listOf("m4", "m3", "m2"), state.freeze(turn) {}.map { it.key.message })
        state.discard(turn)
        clock += 600_000
        assertTrue(state.freeze(turn) {}.isEmpty())
    }

    @Test fun drainRetryAndAck() {
        assertTrue(state.open(grant, 1, row(), 5, "{}"))
        repeat(20) { assertTrue(change("""{"radius":$it}""")) }
        assertNull(state.due(key))
        assertTrue(state.freeze(turn.copy(account = "other")) { fail() }.isEmpty())
        assertTrue(state.freeze(turn.copy(target = Selection("bot", "other"))) { fail() }.isEmpty())
        val sent = state.freeze(turn) { assertTrue(change("""{"radius":42}""")) }.single()
        assertEquals(42, sent.wire().obj("state")!!.get("radius").asInt)
        assertTrue(change())
        val failed = LocalChatTurns().begin(turn).fail(turn)
        val retry = failed.retry(turn.key)!!.second
        assertNull(state.retry(retry.copy(text = "改写")))
        assertEquals(sent, state.retry(retry)!!.single())
        val ack = CanvasAck(key, sent.id, 6)
        assertFalse(state.accepted(turn, emptyList()))
        assertFalse(state.accepted(turn.copy(key = "other"), listOf(ack)))
        assertFalse(state.accepted(turn, listOf(ack.copy(edit = "wrong"))))
        assertFalse(state.accepted(turn, listOf(ack.copy(revision = 4))))
        assertTrue(state.accepted(retry, listOf(ack)))
        val later = state.freeze(turn.copy(key = "next")) {}.single()
        assertEquals(6L, later.base)
        assertEquals("A", later.wire().obj("state")!!.str("focus"))
        assertTrue(state.accepted(turn.copy(key = "next"), listOf(CanvasAck(key, later.id, 7))))
        assertTrue(state.freeze(turn.copy(key = "again")) {}.isEmpty())
    }

    @Test fun reattachAndClose() {
        assertTrue(state.open(grant, 1, row(), 0, "{}"))
        assertTrue(change())
        assertTrue(state.open(CanvasGrant(key, Any(), "next", "isolated"), 1, row(), 0, "{}"))
        assertFalse(change("{}"))
        assertEquals("""{"focus":"A"}""", state.restore(key))
        val edit = state.freeze(turn) {}.single()
        clock += 600_001
        assertNull(state.retry(turn))
        state.close()
        assertNull(state.restore(key))
        assertFalse(state.accepted(turn, listOf(CanvasAck(key, edit.id, 1))))
        assertFalse(state.open(grant, 1, row(), 0, "{}"))
    }

    @Test fun conflictExpiryAndRevoke() {
        assertTrue(state.open(grant, 1, row(), 2, "{}"))
        assertTrue(state.receive(key, 3, """{"focus":"A"}"""))
        assertFalse(change())
        assertTrue(change("""{"focus":"B"}"""))
        clock = 300
        val put = state.due(key)!!
        state.saved(put, CanvasAck(key, put.id, 4))
        assertNull(state.due(key))
        assertTrue(change("""{"focus":"C"}"""))
        assertFalse(state.receive(key, 5, "{}"))
        assertTrue(state.freeze(turn) {}.isEmpty())
        assertEquals("""{"focus":"C"}""", state.restore(key))
        val newer = key.copy(version = 2)
        assertTrue(state.open(CanvasGrant(newer, grant.window, "v2", "isolated"), 1, row(2), 0, "{}"))
        assertNull(state.restore(key))
        assertFalse(change())
        repeat(30) { assertTrue(state.change(newer, grant.window, "v2", grant.origin, ++seq, true, true, """{"point":$it}""")) }
        assertFalse(state.change(newer, grant.window, "v2", grant.origin, ++seq, true, true, "{}"))
        clock += 600_001
        assertTrue(state.freeze(turn) {}.isEmpty())
        state.revoke("m")
        assertNull(state.restore(newer))
    }
}
