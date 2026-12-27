package com.paico.mobile

import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.io.File
import java.time.Instant

class CanvasContractTest {
    private val key = CanvasKey("scope", "session", "m", 1)
    private val marker = json("schema" to 1, "kind" to "html", "mode" to "isolated",
        "complete" to true, "assets" to emptyList<String>())
    private val item = ResourceItem("example.html", 100, "text/html", version = 1, canvas = marker)
    private val sample = json("schema" to 1, "owner" to "user", "session_id" to "session", "message_id" to "m",
        "version" to 1, "mode" to "isolated", "expires_at" to "1970-01-01T00:04:00Z", "sha256" to "b".repeat(64),
        "size_bytes" to 100, "assets" to emptyList<String>(), "surface" to listOf(
            json("kind" to "heading", "text" to "<script>"),
            json("kind" to "range", "max" to 20, "key" to "radius"),
            json("kind" to "button", "text" to "B", "state" to json("focus" to "B"))),
        "state_rev" to 1, "delivered_rev" to 0, "state" to json("focus" to "B"), "edit_id" to "edit",
        "saved_at" to Instant.EPOCH.toString())

    @Test fun strictEnvelopeAndClosedBlocks() {
        fun parse(row: JsonObject) = canvasEnvelope(row.toString()).canvasDocument(key, "user", item, 100, 3000)
        val doc = parse(sample)
        assertEquals(3000L, doc.expires)
        assertEquals("<script>", doc.blocks.first().text)
        assertEquals(0, doc.blocks[1].min)
        assertEquals(0, doc.blocks[1].value)
        assertTrue(runCatching { canvasEnvelope("""{"state":{"a":0,"a":1}}""") }.isFailure)
        assertNull(canvasState("""{"name":"\u0000"}"""))
        for ((name, value) in listOf("owner" to "else", "version" to "1", "session_id" to "x",
            "schema" to "1", "sha256" to "x", "size_bytes" to "100", "edit_id" to "e!",
            "expires_at" to Instant.EPOCH.toString(), "mode" to "snapshot")) {
            assertTrue(name, runCatching { parse(sample.deepCopy().apply { addProperty(name, value) }) }.isFailure)
        }
        for (block in listOf(json("kind" to "iframe"), json("kind" to "text", "text" to "x", "src" to "remote"),
            json("kind" to "range", "key" to "secret", "max" to 10), json("kind" to "range", "key" to "x", "max" to 0),
            json("kind" to "button", "text" to "OK", "state" to json("token" to "x")))) {
            assertTrue(runCatching { parse(sample.deepCopy().apply { add("surface", gson.toJsonTree(listOf(block))) }) }.isFailure)
        }
    }

    @Test fun standaloneChecksOriginalBytes() {
        val entry = item.copy(canvas = marker.deepCopy().apply { addProperty("mode", "standalone") })
        val html = "<svg/>".padEnd(100)
        val row = sample.deepCopy().apply {
            addProperty("mode", "standalone")
            addProperty("html", html)
            addProperty("sha256", java.security.MessageDigest.getInstance("SHA-256").digest(html.toByteArray()).joinToString("") { "%02x".format(it) })
            add("surface", com.google.gson.JsonArray())
            add("state", JsonObject())
            addProperty("state_rev", 0)
            addProperty("edit_id", "")
            add("saved_at", com.google.gson.JsonNull.INSTANCE)
        }
        fun parse() = canvasEnvelope(row.toString()).canvasDocument(key, "user", entry, 100, 3000)
        assertEquals(html, parse().html)
        for (other in listOf("<div/>".padEnd(100), html + " ", html.padEnd(65537))) {
            row.addProperty("html", other)
            assertTrue(runCatching { parse() }.isFailure)
        }
    }

    @Test fun imagesRejectMissingExtraForeignOversizeAndWrongDigestBeforeDecoding() {
        val marked = item.copy(canvas = marker.deepCopy().apply {
            addProperty("mode", "images")
            add("assets", gson.toJsonTree(listOf("a")))
        })
        val image = json("id" to "a", "width" to 1, "height" to 1, "size_bytes" to 3, "mime_type" to "image/png",
            "data" to "YWJj", "sha256" to "0".repeat(64))
        for (assets in listOf(emptyList(), listOf(image, image), listOf(image.deepCopy().apply { addProperty("id", "b") }),
            listOf(image.deepCopy().apply { addProperty("width", 4097) }), listOf(image))) {
            val row = sample.deepCopy().apply {
                addProperty("mode", "images")
                addProperty("state_rev", 0)
                addProperty("edit_id", "")
                add("state", json())
                add("saved_at", null)
                add("surface", gson.toJsonTree(listOf(json("kind" to "image", "asset" to "a"))))
                add("assets", gson.toJsonTree(assets))
            }
            assertTrue(runCatching { row.canvasDocument(key, "user", marked, 100, 3000) }.isFailure)
        }
    }

    @Test fun coarseHttpDateOnlyShortensLeasesAndDeliveryWindows() {
        val date = "Thu, 01 Jan 1970 00:00:10 GMT"
        fun response(expiry: Long, start: Long, header: String? = date) = sample.deepCopy().apply {
            addProperty("expires_at", Instant.ofEpochMilli(expiry).toString())
            addProperty("saved_at", Instant.ofEpochMilli(10_500).toString())
            boundCanvasTimes(header, start, start + 50)
        }
        val slow = response(310_500, 10_225)
        assertEquals(309_725L, Instant.parse(slow.str("expires_at")).toEpochMilli())
        assertEquals(9_725L, Instant.parse(slow.str("saved_at")).toEpochMilli())
        assertEquals(300_000L, slow.canvasDocument(key, "user", item, 10_275, 300_000).expires)
        assertEquals(310_500L, Instant.parse(response(310_500, 12_000).str("expires_at")).toEpochMilli())
        for (bad in listOf<String?>(null, "bad")) assertTrue(runCatching { response(310_500, 10_225, bad) }.isFailure)
        for (start in listOf(4_999L, 15_001L)) assertTrue(runCatching { response(310_500, start) }.isFailure)
        for (expiry in listOf(10_500L, 11_050L, 311_000L)) assertTrue(runCatching { response(expiry, 10_225) }.isFailure)
    }

    @Test fun workspaceNegotiatesEverySnapshot() {
        val enabled = json("capabilities" to json("canvas" to 1))
        val first = mergeWorkspace(Workspace(), enabled, true)
        assertTrue(first.canvasEnabled)
        assertTrue(mergeWorkspace(first, enabled).canvasEnabled)
        assertFalse(mergeWorkspace(first, json()).canvasEnabled)
        assertFalse(mergeWorkspace(first, json("capabilities" to json("canvas" to "1"))).canvasEnabled)
    }

    @Test fun restoresUndeliveredWatermarkWithoutASecondPut() {
        val state = CanvasSession("scope", "session") { 100L }
        val grant = CanvasGrant(key, Any(), "instance", "core")
        val card = MessageResource("m", 1, "artifact", "A", listOf(item), "", "", "", "")
        val row = Message("assistant", "", "m", resource = card).wire().apply { addProperty("session_id", "session") }
        assertTrue(Message.from(row).canvasEligible)
        assertTrue(state.open(grant, 1, row, 1, """{"focus":"B"}""", "edit"))
        state.watermarks(key, 1, 0, "edit", 0)
        assertNull(state.due(key))
        val turn = LocalSend("scope", Selection("bot", "session"), "continue", emptyList(), false, null, false, null, 1)
        val edit = state.freeze(turn) {}.single()
        assertTrue(edit.alreadySaved)
        assertEquals("edit", edit.id)
        assertEquals(1, edit.base)
        state.watermarks(key, 1, 1, "edit", 0)
        assertEquals(edit, state.retry(turn)!!.single())
        assertTrue(state.accepted(turn, listOf(CanvasAck(key, edit.id, 1))))
        state.watermarks(key, 1, 0, "edit", 0)
        assertTrue(state.freeze(turn) {}.isEmpty())
        assertTrue(state.receive(key, 2, """{"focus":"A"}""", "next"))
        state.watermarks(key, 2, 1, "next", -600_000)
        assertTrue(state.freeze(turn) {}.isEmpty())
    }
}

/** Opt-in JVM read through the actual temporary Gateway, using only the local synthetic owner. */
class CanvasGatewayTest {
    @Test fun readFromTemporaryCore() = runBlocking {
        assumeTrue(!System.getenv("CANVAS_TEST_FIXTURE").isNullOrEmpty())
        val fixture = JsonParser.parseString(File(requireNotNull(System.getenv("CANVAS_TEST_FIXTURE"))).readText()).asJsonObject
        val gateway = Gateway("http://127.0.0.1:" + requireNotNull(System.getenv("CANVAS_TEST_PORT")).toInt())
        val store = MemorySessionStore()
        store.write(TokenSession(requireNotNull(System.getenv("CANVAS_TEST_TOKEN")), "fixture@example.test",
            System.currentTimeMillis() + 900_000, gateway.transport, gateway.clientId))
        val auth = AuthClient(gateway, store)
        checkNotNull(auth.restore())
        val repo = Repository(auth, "fixture@example.test")
        val sync = HostSync(HostAccount(gateway.canonical, fixture.str("owner"), 1)).apply { foreground(true); connectionReady(true) }
        val host = HostClient(sync, auth, HostExtensions())
        repo.hostClient = { host }
        val w = repo.load()
        assertTrue(w.canvasEnabled)
        assertTrue(repo.load(w).canvasEnabled)
        assertTrue(sync.current?.canChat(fixture.str("bot")) == true)
        val client = checkNotNull(repo.canvas)
        for (field in listOf("message", "snapshot")) {
            val key = CanvasKey("scope", fixture.str("session"), fixture.str(field), 1)
            val message = w.sessions.single { it.id == key.session }.messages.single { it.id == key.message }
            assertTrue(message.canvasEligible)
            val item = message.resource!!.items.last()
            assertTrue(key.candidate(message.wire().apply { addProperty("session_id", key.session) }, canvasMode(item.canvas)!!))
            val data = client.request(key).canvasDocument(key, w.account!!.user_id, item, System.currentTimeMillis(), client.expires)
            if (field == "message") assertEquals(listOf("heading","range","button","button"), data.blocks.map { it.kind })
            else assertTrue(data.blocks.all { it.kind == "text" || it.kind == "heading" })
        }
    }
}
