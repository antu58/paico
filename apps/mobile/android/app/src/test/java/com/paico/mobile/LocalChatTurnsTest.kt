package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.io.IOException
import java.net.SocketTimeoutException

class LocalChatTurnsTest {
    @Test fun chatRetryAfterZeroNeverReposts() = runBlocking {
        MockWebServer().use { server ->
            val transport = HttpTransport(Gateway(server.url("/").toString()))
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0")
                .setBody("""{"code":"HTTP_503","error":"bad_gateway"}"""))
            server.enqueue(MockResponse().setResponseCode(502))
            val error = runCatching { transport.send("/api/v1/bots/b/chat", "POST", "{}", emptyMap()) }.exceptionOrNull()
            assertEquals(1, server.requestCount)
            assertEquals("HTTP_503", (error as ApiFailure).chatCode)
            assertEquals("", ApiFailure(409, json("error" to "PAI_HOST_OFFLINE")).chatCode)
            assertEquals("bad_gateway", ApiFailure(502, json("error" to "bad_gateway")).chatCode)
        }
    }

    private val draft = NewSessionDraft(SessionDraftKey("account", "secretary"))
    private fun turn(first: NewSessionDraft? = null) =
        LocalSend("account", draft.selection, " same ", emptyList(), false, null, false, first, 1L)

    @Test fun lateInterruptKeepsObservedTurnAndExplainsConflicts() = runBlocking {
        val requests = mutableListOf<JsonObject?>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                requests.add(body)
                return json()
            }
        }, "fixture")
        val send = turn().copy(interrupt = true, observedTurn = "old")
        send.post(repo)
        send.copy(interrupt = false).post(repo)
        repo.interruptQueuedMessage(send.id, "queued", "new")
        assertEquals(listOf("old", null, "new"), requests.map { it?.get("turn_id")?.asString })
        assertTrue(deviceFailureHint("TURN_CHANGED")?.first.orEmpty().contains("轮次已变化"))
        assertTrue(deviceFailureHint("TOPIC_ARCHIVED")?.first.orEmpty().contains("话题已归档"))
    }

    @Test fun exactAdmissionAndLegacyPaging() = runBlocking {
        val send = turn().copy(key = "a+b")
        val row = send.bubble.copy(id = "real", status = "sent").wire()
        for (mode in listOf("exact", "legacy", "loop", "empty", "missing")) {
            val paths = mutableListOf<String>()
            val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
                override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                    assertEquals("GET", method)
                    paths.add(path)
                    if (mode == "missing") throw ApiFailure(404, json())
                    if (mode == "empty") return json("items" to emptyList<Any>())
                    if (mode == "exact" || mode == "legacy" && paths.size == 2) return json("items" to listOf(row))
                    val wrong = listOf("client_message_id" to "other", "session_id" to "other", "role" to "assistant").map { (k, v) ->
                        row.deepCopy().apply { addProperty(k, v) }
                    }
                    return json("items" to wrong, "has_more" to true, "next_before_cursor" to "c+d")
                }
            }, "fixture")
            val result = runCatching { repo.findAdmission(send) }
            if (mode == "missing") assertEquals(404, (result.exceptionOrNull() as ApiFailure).status)
            else assertEquals(if (mode == "exact" || mode == "legacy") row else null, result.getOrThrow())
            val path = "/api/v1/sessions/${send.id}/messages?"
            val expected = mutableListOf(path + "client_message_id=a%2Bb")
            if (mode == "loop" || mode == "legacy") expected.add(path + "message_limit=30&before_cursor=c%2Bd")
            assertEquals(expected, paths)
        }
    }

    @Test fun sameTextDifferentIntentsAndEitherReceiptOrderAreIndependent() {
        val a = turn()
        val b = turn()
        assertNotEquals(a.key, b.key)
        val initial = LocalChatTurns().begin(a).begin(b)
        val row = draft.render()
        assertEquals(listOf(a, b), initial.visible("account", row))
        assertTrue(initial.visible("other", row).isEmpty())
        assertTrue(initial.visible("account", row.copy(botId = "other")).isEmpty())
        val saved = row.copy(messages = listOf(a.bubble.copy(id = "real", status = "failed")))
        assertEquals(listOf(b), initial.visible("account", saved))
        val sse = initial.observe("account", listOf(saved))
        assertEquals(listOf(b), sse.fail(a).rows)
        assertEquals(sse, initial.finish(a).observe("account", listOf(saved)))
        assertTrue(sse.observe("another", listOf(saved)).rows.isEmpty())
        assertEquals(initial, initial.observe("account", listOf(saved.copy(id = "other"))))
        assertEquals(initial, initial.observe("account", listOf(saved.copy(messages = listOf(a.bubble.copy(role = "assistant"))))))
    }

    @Test fun failedTurnOwnsReferencesAndRetryIsSingleFlightAndLocalDeleteIsFinal() = runBlocking {
        val ref = DeviceFileRef("computer", "Computer", "file", "/file", 12)
        val slots = listOf("b", "a").map {
            AttachmentDraft(it, it, 1, Attachment(it, it, "text/plain", 1, "file", ""), false)
        } + AttachmentDraft("ref", "file", 12, uploading = false, deviceFile = ref)
        val first = turn(draft)
        val shell = turn(draft.copy(shellCreated = true, shellReady = true)).copy(slots = slots)
        val existing = turn().copy(slots = slots, interrupt = true)
        val posts = mutableListOf<JsonObject>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                assertEquals("/api/v1/bots/secretary/chat", path)
                posts.add(requireNotNull(body).deepCopy())
                return json("queued" to false)
            }
        }, "fixture")
        for (send in listOf(first, shell, existing)) {
            send.post(repo)
            val sending = LocalChatTurns().begin(send)
            assertNull(sending.retry(send.key))
            val failed = sending.fail(send)
            assertTrue(failed.rows.single().failed)
            val (retrying, retry) = requireNotNull(failed.retry(send.key))
            assertFalse(retrying.rows.single().failed)
            assertEquals(retrying, retrying.finish(send))
            assertNull(retrying.retry(send.key))
            assertEquals("false", retry.post(repo).str("queued"))
            assertEquals(posts.last(), posts[posts.lastIndex - 1])
            assertEquals(" same ", posts.last().str("message"))
            assertEquals(send.key, posts.last().str("client_message_id"))
            if (send == first) {
                assertEquals(first.id, posts.last().str("new_session_id"))
                assertFalse(posts.last().has("session_id"))
            } else {
                assertEquals(send.id, posts.last().str("session_id"))
                assertFalse(posts.last().has("new_session_id"))
                assertEquals(listOf("b", "a"), posts.last().strings("attachment_ids"))
                assertEquals(ref, DeviceFileRef.from(posts.last().rows("local_files").single()))
                assertEquals(if (send == existing) "interrupt" else "queue", posts.last().str("delivery"))
            }
            val deleted = failed.discard(send.key)
            assertNull(deleted.retry(send.key))
            assertTrue(deleted.fail(send).rows.isEmpty())
        }
        assertEquals(6, posts.size)
    }

    @Test fun lostReceiptConvergesByExactKeyWithoutAnotherPost() = runBlocking {
        val preview = PreviewEndpoint(true)
        var posts = 0
        val repo = Repository(object : Endpoint by preview {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                val response = preview.request(path, method, body)
                if (path.endsWith("/chat")) { posts++; throw IOException() }
                return response
            }
        }, "fixture")
        val send = turn(draft)
        val pending = LocalChatTurns().begin(send)
        assertTrue(runCatching { send.post(repo) }.exceptionOrNull() is IOException)
        val after = repo.load(sessionIds = setOf(send.id))
        assertTrue(pending.observe("account", after.sessions).rows.isEmpty())
        assertEquals(1, posts)
    }

    @Test fun ambiguousVsRejectedAndDraftOwnership() {
        listOf(IOException(), SocketTimeoutException(), CancellationException(), ApiFailure(408), ApiFailure(429),
            ApiFailure(499), ApiFailure(503)).forEach { assertTrue(uncertainAdmission(it)) }
        for (code in listOf("CLOUD_AGENT_SETUP_REQUIRED", "INTENT_CONFLICT", "INTENT_CANCELED", "SESSION_ID_CONFLICT")) {
            assertFalse(uncertainAdmission(ApiFailure(409, json("code" to code))))
        }
        val send = turn()
        assertEquals(send.text, send.submission.restore(emptyMap(), 1)[send.id])
        assertEquals("later", send.submission.restore(mapOf(send.id to "later"), 2)[send.id])
        assertTrue(send.submission.restore(emptyMap(), 2).isEmpty())
    }

    @Test fun unavailableAgentAndStorageHintsNeverPointToRetiredSettings() {
        val guidance = "对话智能体暂不可用，请在派派所在的设备上登录并启用支持对话的智能体。" to
            "Chat is unavailable. Sign in to a chat-capable agent on this Pai’s device and enable it."
        for (reason in listOf("HOST_AGENT_UNAVAILABLE", "CHAT_ENGINE_UNAVAILABLE", "SESSION_ENGINE_UNAVAILABLE",
            "CLOUD_AGENT_SETUP_REQUIRED", "当前平台默认对话智能体暂不可用，请稍后重试或联系管理员。")) {
            assertEquals(guidance, deviceFailureHint(reason))
        }
        assertEquals("请检查设备上的智能体。" to "Check the agent on the device.",
            deviceFailureHint("当前模型不可用，请在云端模型设置中切换模型。"))
        assertNull(deviceFailureHint("INTENT_CONFLICT"))
        assertEquals("存储空间不足，请释放空间后重试。" to "Storage is full. Free up space and try again.",
            deviceFailureHint("CLOUD_STORAGE_QUOTA_EXCEEDED"))
        for (code in listOf("CLI_AUTH_REQUIRED", "CLI_NOT_FOUND", "CLI_MODEL_UNAVAILABLE", "CLI_QUOTA_EXHAUSTED",
            "HOST_MODEL_UNAVAILABLE")) {
            val (zh, en) = requireNotNull(deviceFailureHint(code))
            assertFalse("云" in zh || "平台" in zh || "cloud" in en.lowercase() || "platform" in en.lowercase())
        }
    }

    @Test fun executionRetryDoesNotFetchModels() = runBlocking {
        val paths = mutableListOf<String>()
        val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                paths.add(path)
                assertEquals("POST", method)
                assertEquals(json("message_id" to "real"), body)
                return json()
            }
        }, "fixture")
        repo.retryMessage("session", "real")
        assertEquals(listOf("/api/v1/sessions/session/retry"), paths)
    }
}
