package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.io.EOFException
import java.time.Instant

class FolderGrantTest {
    private val paths = listOf("/Work/Case  Study", "/Work/**Read Me**", "D:\\Apps\\Release")
    private fun row() = json("role" to "assistant", "id" to "activity", "content" to "**private path**",
        "question_card" to json("kind" to "workspace-action", "task_id" to "task", "activity_id" to "activity",
            "decision_id" to "activity", "revision" to 7, "version" to 101,
            "expires_at" to Instant.now().plusSeconds(600).toString(), "target_kind" to "working-folder-grant",
            "target_id" to "desk", "workspace_action" to json("action" to "grant_working_folders",
                "proposal_id" to "proposal", "node_name" to "Studio", "target_id" to "desk",
                "paths" to paths, "reason" to "[project](https://example.org)")))
    private val posts = mutableListOf<JsonObject>()
    private val endpoint = object : Endpoint by PreviewEndpoint(false) {
        override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
            assertEquals("/api/v1/sessions/original/workspace-action", path)
            assertEquals("POST", method)
            posts += requireNotNull(body)
            return json("session_id" to "original", "proposal_id" to "proposal",
                "status" to if (body.str("choice") == "confirm") "confirmed" else "denied")
        }
    }
    private val repo = Repository(endpoint, "fixture@example.org")

    @Test fun ordinaryActionMustMatchOptionalCardTarget() = runBlocking {
        val raw = row()
        val card = raw.obj("question_card")!!
        card.remove("target_kind")
        card.add("workspace_action", json("action" to "trigger_update", "proposal_id" to "proposal", "target_id" to "desk"))
        assertTrue(Message.from(raw).pendingWorkspaceAction)
        card.remove("target_id")
        assertTrue(Message.from(raw).pendingWorkspaceAction)
        card.addProperty("target_id", "Desk")
        val mismatch = Message.from(raw)
        assertFalse(mismatch.pendingWorkspaceAction)
        for (choice in listOf("confirm", "cancel"))
            assertTrue(runCatching { repo.answerWorkspaceAction("original", mismatch, choice) }.isFailure)
        assertTrue(posts.isEmpty())
    }

    @Test fun bothDecisionsUseOnlyVisibleRevision() = runBlocking {
        for (choice in listOf("confirm", "cancel")) {
            val raw = row()
            if (choice == "confirm") raw.obj("question_card")!!.addProperty("decision_only", true)
            val message = Message.from(raw)
            assertEquals(paths, message.question_card!!.workspace_action!!.paths)
            assertNull(message.transcriptText)
            assertNull(message.copy(replyKind = "question").replyTarget)
            assertNull(message.copy(replyKind = "message").replyTarget)
            repo.answerWorkspaceAction("original", message, choice)
            assertEquals(json("task_id" to "task", "activity_id" to "activity", "proposal_id" to "proposal",
                "choice" to choice, "expected_version" to 7), posts.last())
            assertEquals("denied", message.settleDecision("task", "activity", "denied").card_status)
        }
        assertEquals(2, posts.size)
    }

    @Test fun completeOrNoDecision() = runBlocking {
        fun edit(block: JsonObject.() -> Unit) = Message.from(row().also { it.obj("question_card")!!.block() })
        fun action(block: JsonObject.() -> Unit) = edit { obj("workspace_action")!!.block() }
        val limit = (1..20).map { "/$it/".padEnd(2048, 'X') }
        assertTrue(action {
            add("paths", gson.toJsonTree(limit))
            addProperty("reason", "🌱".repeat(300))
        }.pendingWorkspaceAction)
        val invalid = listOf(
            edit { remove("workspace_action") }, edit { remove("revision") }, edit { addProperty("revision", "7") },
            edit { addProperty("revision", 0) }, edit { addProperty("revision", 1.9) }, edit { remove("target_kind") },
            edit { addProperty("kind", "item-decision") }, edit { addProperty("target_id", "Desk") },
            edit { addProperty("target_kind", "device") }, edit {
                remove("target_kind")
                obj("workspace_action")!!.addProperty("action", "trigger_update")
            },
            edit { remove("task_id") }, edit { remove("activity_id") }, edit { addProperty("activity_id", "other") },
            edit { addProperty("decision_id", "other") }, edit { remove("expires_at") },
            edit { addProperty("expires_at", "yesterday") }, edit { addProperty("expires_at", Instant.EPOCH.toString()) },
            action { remove("proposal_id") }, action { addProperty("action", "other") },
            action { addProperty("action", "disable_device_agent") }, action { remove("node_name") },
            action { remove("reason") }, action { addProperty("reason", "字".repeat(301)) }, action { remove("paths") }
        ) + listOf("cloud", "browser-123", "not/a/device", "a".repeat(65)).map { id ->
            edit { addProperty("target_id", id); obj("workspace_action")!!.addProperty("target_id", id) }
        } + listOf(emptyList<String>(), limit + "/21", listOf("/ok", null), listOf("/ok", 1), listOf("/ok", ""),
            listOf("/" + "字".repeat(683)), listOf("relative"), listOf("/a/../b"), listOf("/a\nsecret"),
            listOf("/a\u202eb"), listOf("/a", "/a")).map { entries -> action { add("paths", gson.toJsonTree(entries)) } } +
            listOf("confirmed", "denied", "expired", "failed", "unknown").map { Message.from(row()).copy(card_status = it) }
        for (message in invalid) {
            assertFalse(message.pendingWorkspaceAction)
            for (choice in listOf("confirm", "cancel"))
                assertTrue(runCatching { repo.answerWorkspaceAction("original", message, choice) }.isFailure)
            assertTrue(runCatching { repo.answerTask(message, "done", "OK") }.isFailure)
        }
        assertTrue(posts.isEmpty())
    }

    @Test fun noAuthOrServiceReplayOnWire() = runBlocking {
        MockWebServer().use { server ->
            val gateway = Gateway(server.url("/").toString())
            val store = MemorySessionStore().apply {
                value = TokenSession("sample", "fixture@example.org", System.currentTimeMillis() + 600_000,
                    gateway.transport, gateway.clientId, "sample-refresh", System.currentTimeMillis() + 1_200_000)
            }
            val auth = AuthClient(gateway, store, HttpTransport(gateway))
            auth.restore()
            val client = Repository(auth, "fixture@example.org")
            server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
            server.enqueue(MockResponse().setResponseCode(401))
            server.enqueue(MockResponse().setResponseCode(500))
            for ((choice, status) in listOf("confirm" to 503, "cancel" to 401)) {
                val error = runCatching { client.answerWorkspaceAction("original", Message.from(row()), choice) }.exceptionOrNull()
                assertEquals(status, (error as ApiFailure).status)
                val request = server.takeRequest()
                assertEquals("POST", request.method)
                assertEquals("/api/v1/sessions/original/workspace-action", request.path)
                assertEquals("no-store", request.getHeader("Cache-Control"))
                assertEquals(json("task_id" to "task", "activity_id" to "activity", "proposal_id" to "proposal",
                    "choice" to choice, "expected_version" to 7), gson.fromJson(request.body.readUtf8(), JsonObject::class.java))
            }
            assertEquals(2, server.requestCount)
        }
    }

    @Test fun neverReplayWhenResponseIsLost() = runBlocking {
        var sent = 0
        val client = Repository(object : Endpoint by endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                sent++
                throw EOFException()
            }
        }, "fixture@example.org")
        assertTrue(runCatching { client.answerWorkspaceAction("original", Message.from(row()), "confirm") }.exceptionOrNull() is EOFException)
        assertEquals(1, sent)
    }

    @Test fun failedWriteIsNotARefreshAndRetry() {
        for ((code, hint) in listOf("CLIENT_UPDATE" to "更新", "OFFLINE" to "离线", "CHANGED" to "重新连接")) {
            val e = ApiFailure(409, json("error" to "FOLDER_GRANT_$code: detail"))
            assertTrue(folderGrantErrorText(e, false).contains(hint))
            assertFalse(folderGrantErrorText(e, true).contains("detail"))
        }
        assertEquals("No folders added.", folderGrantErrorText(ApiFailure(409,
            json("status" to "failed", "text" to "No folders added.")), true))
    }
}
