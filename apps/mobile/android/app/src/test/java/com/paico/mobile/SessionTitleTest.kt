package com.paico.mobile

import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.input.TextFieldValue
import com.google.gson.JsonObject
import kotlinx.coroutines.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.net.ServerSocket

class SessionTitleTest {
    private val original = Conversation("s", "b", "Old", listOf(Message("user", "Hi", "m")), beforeCursor = "older")
    private var current: Conversation? = original
    private var committed: Conversation? = null

    private fun CoroutineScope.editor(request: suspend (String, String, JsonObject?) -> JsonObject): SessionTitleEditor {
        val endpoint = object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?) = request.invoke(path, method, body)
        }
        return SessionTitleEditor(original, "owner", Repository(endpoint, ""), this, { current }) { committed = it }
    }

    @Test fun inputAndEligibility() = runBlocking {
        val e = editor { _, _, _ -> error("Unexpected request") }
        assertTrue(original.hasTitleTarget("owner"))
        assertFalse(original.hasTitleTarget(null))
        assertFalse(original.copy(deletingAt = "now").hasTitleTarget("owner"))
        assertFalse(NewSessionDraft(SessionDraftKey("user", "bot")).render().hasTitleTarget("owner"))
        assertFalse(original.copy(messages = emptyList(), title = "").hasTitleTarget("owner"))
        val row = Conversation.from(original.wire().apply { addProperty("user_id", "someone") })
        assertTrue(row.hasTitleTarget("someone"))
        assertFalse(row.hasTitleTarget("owner"))
        assertEquals(TextRange(0, 3), e.input.selection)
        for (invalid in listOf(" Old  ", "\t\u3000", "😀".repeat(61))) {
            e.edit(TextFieldValue(invalid))
            assertFalse(e.canSave)
            e.save("Old")
        }
        assertEquals(61, e.count)
        assertEquals(122, e.input.text.length)
        e.edit(TextFieldValue("a\r\nb"))
        assertEquals("a b", e.input.text)
        e.edit(TextFieldValue("😀", composition = TextRange(0, 2)))
        assertFalse(e.canSave)
        e.edit(TextFieldValue("😀"))
        assertEquals(1, e.count)
        assertTrue(e.canSave)
        e.edit(TextFieldValue("  " + "👩🏽‍💻".repeat(15) + " "))
        assertEquals(60, e.count)
        assertTrue(e.canSave)
    }

    @Test fun candidateUndoConflictAndLateResponses() = runBlocking {
        var calls = 0
        val late = CompletableDeferred<Unit>()
        val e = editor { path, _, body ->
            calls++
            if (calls == 3 || calls == 4) withContext(NonCancellable) { late.await() }
            if (path.endsWith("generate")) json("title" to "Option $calls")
            else original.copy(title = body!!.str("title")).wire()
        }
        e.edit(TextFieldValue("draft"))
        e.generate()
        e.generate()
        yield()
        assertEquals(1, calls)
        assertEquals("Option 1", e.input.text)
        e.edit(TextFieldValue("adjusted"))
        e.generate()
        yield()
        assertEquals("Option 2", e.input.text)
        e.undo()
        assertEquals("adjusted", e.input.text)
        e.generate()
        yield()
        e.edit(TextFieldValue("manual"))
        current = original.copy(title = "remote")
        e.save("Old")
        yield()
        assertEquals(3, calls)
        e.save("remote")
        e.save("remote")
        yield()
        current = original.copy(title = "newest")
        late.complete(Unit)
        coroutineContext.job.children.toList().joinAll()
        assertEquals(4, calls)
        assertNull(committed)
        assertEquals("manual", e.input.text)
        e.save("newest")
        yield()
        assertEquals("manual", committed?.title)
    }

    @Test fun identityChangeOrDeletionDropsResponses() = runBlocking {
        val gate = CompletableDeferred<Unit>()
        val e = editor { _, _, _ -> gate.await(); json("title" to "late") }
        e.generate()
        yield()
        current = null
        gate.complete(Unit)
        yield()
        assertEquals("Old", e.input.text)
        assertNull(committed)
    }

    @Test fun wrongSessionAndOlderReceiptCannotOverwriteAnUpdate() = runBlocking {
        val response = original.copy(title = "New", updatedAt = "2026-01-01T00:00:00Z")
        for (row in listOf(response.copy(id = "other"), response)) {
            val e = editor { _, _, _ -> row.wire() }
            e.edit(TextFieldValue("New"))
            e.save("Old")
            current = original.copy(updatedAt = "2026-01-02T00:00:00Z")
            yield()
            assertNull(committed)
            assertEquals(TitleFailure.Save, e.failure)
            assertEquals("New", e.input.text)
        }
    }

    @Test fun rejectAnotherOwnersReceipt() = runBlocking {
        val e = editor { _, _, _ ->
            original.copy(title = "New").wire().apply { addProperty("user_id", "someone") }
        }
        e.edit(TextFieldValue("New"))
        e.save("Old")
        yield()
        assertNull(committed)
        assertEquals(TitleFailure.Save, e.failure)
    }

    @Test fun titleDeltaKeepsMessagesAndPaging() {
        val event = WorkspaceEvent("1", "session.updated", "s", json(), "session")
        val row = original.copy(title = "Remote", messages = emptyList(), beforeCursor = null).wire().apply {
            add("changed_message_ids", gson.toJsonTree(emptyList<String>()))
        }
        val result = mergeWorkspace(Workspace(sessions = listOf(original)), json(
            "session_ids" to listOf(event.resourceId), "sessions" to listOf(row)))
        assertEquals(setOf("s"), result.sessionChanges)
        assertEquals(original.copy(title = "Remote"), result.sessions.single())
    }

    private suspend fun repo(origin: String): Repository {
        val gateway = Gateway(origin)
        val auth = AuthClient(gateway, MemorySessionStore().apply {
            value = TokenSession("fixture", "fixture@example.test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
        })
        auth.restore()
        return Repository(auth, "")
    }

    @Test fun protectedWireAndNoReplay() = runBlocking {
        MockWebServer().use { server ->
            val repo = repo(server.url("/").toString())
            server.enqueue(MockResponse().setBody("""{"title":"Idea"}"""))
            assertEquals("Idea", repo.generateChatSessionTitle("s"))
            server.enqueue(MockResponse().setBody(original.copy(title = "New").wire().toString()))
            assertEquals("New", repo.updateChatSession("s", "New").title)
            for ((path, method, body) in listOf(Triple("title/generate", "POST", "{}"), Triple("state", "PATCH", """{"title":"New"}"""))) {
                val request = server.takeRequest()
                assertEquals("/api/v1/sessions/s/$path", request.path)
                assertEquals(method, request.method)
                assertEquals(body, request.body.readUtf8())
                assertEquals("Bearer fixture", request.getHeader("Authorization"))
            }
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
            server.enqueue(MockResponse().setBody("""{"title":"Unexpected"}"""))
            assertTrue(runCatching { repo.generateChatSessionTitle("s") }.exceptionOrNull() is ApiFailure)
            assertEquals(3, server.requestCount)
        }
    }

    @Test fun neverReplayUnauthorizedOrReuseAChangedLogin() = runBlocking {
        val gateway = Gateway("https://gateway.example.org")
        val store = MemorySessionStore()
        fun session(token: String) = TokenSession(token, "test@example.test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
        store.value = session("old")
        val received = CompletableDeferred<Unit>()
        val finish = CompletableDeferred<Unit>()
        var calls = 0
        val auth = AuthClient(gateway, store, Transport { _, _, _, headers ->
            calls++
            assertEquals("Bearer old", headers["Authorization"])
            if (calls <= 2) throw ApiFailure(401)
            received.complete(Unit)
            finish.await()
            HttpReply(json("title" to "late"))
        })
        auth.restore()
        val repo = Repository(auth, "")
        assertEquals(401, (runCatching { repo.generateChatSessionTitle("s") }.exceptionOrNull() as ApiFailure).status)
        assertEquals(401, (runCatching { repo.updateChatSession("s", "New") }.exceptionOrNull() as ApiFailure).status)
        assertEquals(2, calls)
        val pending = async { runCatching { repo.generateChatSessionTitle("s") } }
        received.await()
        auth.clearSession()
        store.value = session("new")
        auth.restore()
        finish.complete(Unit)
        assertTrue(pending.await().exceptionOrNull() is SessionExpired)
        assertTrue(runCatching { repo.updateChatSession("s", "New") }.exceptionOrNull() is SessionExpired)
        assertEquals(3, calls)
    }

    @Test fun stopTypingAndCloseDisconnectHttp() = runBlocking {
        ServerSocket(0, 1, java.net.InetAddress.getByName("127.0.0.1")).use { server ->
            server.soTimeout = 4000
            val repo = repo("http://127.0.0.1:${server.localPort}")
            repeat(3) { i ->
                val e = SessionTitleEditor(original, "owner", repo, this, { current }) { fail("Unexpected save") }
                e.generate()
                withContext(Dispatchers.IO) { server.accept() }.use { socket ->
                    socket.soTimeout = 4000
                    val reader = socket.getInputStream().bufferedReader()
                    assertTrue(reader.readLine().startsWith("POST /api/v1/sessions/s/title/generate "))
                    while (reader.readLine().isNotEmpty()) Unit
                    assertEquals('{'.code, reader.read())
                    assertEquals('}'.code, reader.read())
                    when (i) {
                        0 -> e.cancel()
                        1 -> e.edit(TextFieldValue("manual"))
                        else -> e.close()
                    }
                    assertEquals(-1, reader.read())
                    assertEquals(if (i == 1) "manual" else "Old", e.input.text)
                }
            }
        }
    }

    @Test fun failuresAreLocalizedAndKeepInput() = runBlocking {
        for ((status, code) in listOf(400 to "INVALID_SESSION_TITLE", 403 to "SESSION_ACCESS_DENIED",
            422 to "INSUFFICIENT_CONTEXT", 409 to "PAI_HOST_OFFLINE", 409 to "HOST_MODEL_UNAVAILABLE",
            409 to "HOST_AGENT_UNAVAILABLE", 504 to "HOST_TIMEOUT", 502 to "TITLE_GENERATION_FAILED",
            401 to "TOKEN", 429 to "QUOTA", 500 to "UNEXPECTED")) {
            val e = editor { _, _, _ -> throw ApiFailure(status, json("code" to code, "error" to "private")) }
            e.edit(TextFieldValue("draft"))
            e.generate()
            yield()
            val error = checkNotNull(e.failure)
            assertFalse(error.en.contains("private") || error.zh.contains(code))
            assertNotEquals(error.zh, error.en)
            assertEquals("draft", e.input.text)
            assertNull(committed)
        }
    }
}
