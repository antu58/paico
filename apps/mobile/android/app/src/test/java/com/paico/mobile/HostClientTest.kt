package com.paico.mobile

import com.google.gson.JsonParser
import com.sun.net.httpserver.HttpServer
import java.io.IOException
import java.net.InetSocketAddress
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class HostClientTest {
    private val owner = "a".repeat(32)
    private val bot = "b".repeat(32)
    private val identity = json("subject" to "test", "user_id" to owner)
    private val gateway = Gateway("http://127.0.0.1:19011")
    private suspend fun client(origin: Gateway = gateway, transport: Transport = HttpTransport(origin)): HostClient {
        val store = MemorySessionStore().apply {
            value = TokenSession("fixture", "test@example.invalid", System.currentTimeMillis()+600_000,
                origin.transport, origin.clientId)
        }
        val auth = AuthClient(origin, store, transport)
        auth.restore()
        return HostClient(HostSync(HostAccount(origin.canonical, owner, 1)).apply { foreground(true) }, auth, HostExtensions())
    }

    @Test fun uploadPreferenceAndClearAreExplicit() = runBlocking {
        for ((target, key) in listOf("srv-2" to "upload", "" to "clear_upload")) {
            val expected = hostCase(key)
            val client = client(transport = Transport { path, method, body, _ ->
                if (path == "/api/me") HttpReply(identity) else {
                    assertEquals(expected.str("path"), path)
                    assertEquals(expected.str("method"), method)
                    assertEquals(expected.obj("request"), JsonParser.parseString(body))
                    HttpReply(hostBody(key))
                }
            })
            assertEquals(target, Repository(client.endpoint, "test").updateUploadTarget(target))
        }
    }

    @Test fun firstAvatarIsSentOnlyWhenSelectedAndIsScopedToLogin() = runBlocking {
        var sent: com.google.gson.JsonObject? = null
        val client = client(transport = Transport { path, _, body, _ ->
            HttpReply(when {
                path == "/api/me" -> identity
                path.startsWith("/api/v1/workspace") -> hostBody("first")
                path == "/api/v1/bots/first" -> {
                    sent = JsonParser.parseString(body).asJsonObject
                    hostBody("create_first")
                }
                else -> error(path)
            })
        })
        client.sync.connectionReady(true)
        Repository(client.endpoint, "test").apply { hostClient = { client } }.load()
        client.firstAvatar = "mascot:panda"
        client.createFirst("desk-1", "小禾")
        assertEquals(json("name" to "小禾", "host_node_id" to "desk-1", "avatar" to "mascot:panda"), sent)
        assertEquals("", client().firstAvatar)
    }

    @Test fun firstCreationReadsWinnerAfterReplayConflictOrUnknownAndNeverReposts() = runBlocking {
        for (result in listOf("create_first", "replay_first", "conflict", "lost")) {
            var calls = 0
            var completed = false
            val client = client(transport = Transport { path, method, body, headers ->
                HttpReply(when {
                    path == "/api/me" -> identity
                    path == "/api/v1/bots/first" -> {
                        calls++
                        assertEquals("POST",method)
                        assertEquals("no-store",headers["Cache-Control"])
                        assertEquals(hostCase("create_first").obj("request"), JsonParser.parseString(body))
                        when (result) {
                            "conflict" -> throw ApiFailure(409,json("code" to "FIRST_PAI_EXISTS"))
                            "lost" -> throw IOException()
                            else -> hostBody(result)
                        }
                    }
                    path.startsWith("/api/v1/workspace") -> hostBody(if (completed) "complete" else "first")
                    else -> error(path)
                })
            })
            val repo = Repository(client.endpoint,"test").apply { hostClient = { client } }
            client.sync.connectionReady(true)
            var state = repo.load()
            client.createFirst("elsewhere", "小禾")
            client.createFirst("desk-1", "x".repeat(61))
            client.createFirst("desk-1", " 小禾 ")
            state = repo.load(state)
            client.createFirst("desk-1", "另一个")
            assertEquals(FirstState.Checking, client.first)
            completed = true
            client.sync.event(WorkspaceEvent("1","bot.created",bot,json()))
            val ready = repo.load(state)
            assertEquals(1, calls)
            assertTrue(client.welcome)
            assertEquals(bot, ready.bots.single().id)
            assertEquals("", ready.defaultUploadNodeId)
        }
    }

    @Test fun taskDeltaPreservesCursorUntilSuccessfulMergeAndResyncs() = runBlocking {
        var reads = 0
        val client = client(transport = Transport { path, _, _, _ ->
            HttpReply(if (path == "/api/me") identity else when (reads++) {
                0 -> hostBody("complete").apply {
                    addProperty("cursor", "one + two")
                    add("tasks", gson.toJsonTree(listOf(Task("task", title = "Review"))))
                }
                1 -> {
                    assertEquals("/api/v1/workspace/delta?since=one%20%2B%20two&message_limit=30&domains=tasks,workers", path)
                    json("host_schema_version" to 1, "cursor" to "next", "workers" to emptyList<Worker>())
                }
                2 -> json("host_schema_version" to 1, "cursor" to "bad", "tasks" to "bad")
                3 -> {
                    assertTrue(path.startsWith("/api/v1/workspace/delta?since=next"))
                    hostBody("resync")
                }
                else -> {
                    assertEquals("/api/v1/workspace?message_limit=30", path)
                    hostBody("complete").apply { add("tasks", com.google.gson.JsonArray()) }
                }
            })
        })
        val repo = Repository(client.endpoint, "test").apply { hostClient = { client } }
        client.sync.connectionReady(true)
        val first = repo.load()
        val second = repo.load(first, forcedDomains = setOf("tasks", "workers"))
        assertEquals(first.tasks, second.tasks)
        val invalid = repo.load(second)
        assertEquals("next", invalid.cursor)
        assertEquals("next", client.sync.baseline!!.cursor)
        assertTrue(client.failed)
        assertTrue(repo.load(invalid).tasks.isEmpty())
        assertEquals(5, reads)
    }

    @Test fun realLoopbackReadyResyncAndMemory() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        server.createContext("/") { exchange -> exchange.use {
            val path = it.requestURI.path
            val stream = path == "/notifications/stream"
            val body = when {
                stream -> "event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\nevent: resync-required\ndata: {}\n\n"
                path == "/api/me" -> identity.toString()
                path == "/api/v1/workspace" -> hostBody("complete").toString()
                path == "/api/v1/workspace/delta" -> hostBody("resync").toString()
                path == hostCase("memory").str("path") && it.requestHeaders.getFirst("Cache-Control") == "no-store" ->
                    hostBody("memory").toString()
                else -> ""
            }.toByteArray()
            it.responseHeaders.set("Content-Type", if (stream) "text/event-stream" else "application/json")
            it.sendResponseHeaders(if (it.requestHeaders.getFirst("Authorization") == "Bearer fixture" && body.isNotEmpty()) 200 else 400, body.size.toLong())
            it.responseBody.write(body)
        } }
        server.start()
        try {
            val client = client(Gateway("http://127.0.0.1:" + server.address.port))
            val repo = Repository(client.endpoint,"test").apply { hostClient = { client } }
            val initial = repo.load()
            assertNull(client.sync.memoryLease(bot,null))
            val seen = CompletableDeferred<Unit>()
            val stream = launch {
                WorkspaceNotifications(client.endpoint as AuthClient,owner).subscribe(client.sync::connectionReady,
                    {}, { error("Invalid auth") }, { client.sync.resync(); seen.complete(Unit) })
            }
            try { withTimeout(4000) { seen.await() } } finally { stream.cancelAndJoin() }
            assertNull(client.sync.current)
            client.sync.connectionReady(true)
            repo.load(repo.load(initial))
            val lease = client.sync.memoryLease(bot,null)!!
            assertTrue(lease.content(client.endpoint.request(lease.path).asJsonObject).isNotBlank())
            client.sync.connectionReady(false)
            assertNull(client.sync.memoryLease(bot,null))
        } finally { server.stop(0) }
    }

    @Test fun modelWriteBoundToVersionAndLiveCatalog() = runBlocking {
        var writes = 0
        val client = client(transport = Transport { path, method, body, headers ->
            HttpReply(when {
                path == "/api/me" -> identity
                method == "PATCH" -> {
                    val key = if (writes++ == 0) "choose_chat" else "follow"
                    val fixture = hostCase(key)
                    assertEquals(fixture.str("path"),path)
                    assertEquals(fixture.obj("request"),JsonParser.parseString(body))
                    fixture.obj("headers")!!.entrySet().forEach { assertEquals(it.value.asString,headers[it.key]) }
                    hostBody(key)
                }
                else -> hostBody("complete")
            })
        })
        val repo = Repository(client.endpoint,"test").apply { hostClient = { client } }
        client.sync.connectionReady(true)
        val state = repo.load()
        val current = client.sync.current!!
        val choice = HostChat("codex","model-a","low",null)
        assertTrue(runCatching { client.saveChat(current,bot,choice.copy(model="missing")) }.isFailure)
        assertTrue(runCatching { client.saveChat(current,bot,choice.copy(thinking="")) }.isFailure)
        client.saveChat(current,bot,choice)
        repo.load(state)
        assertTrue(runCatching { client.saveChat(current,bot,choice) }.isFailure)
        client.saveChat(client.sync.current!!,bot,null)
        assertEquals(2,writes)
    }

    @Test fun writesDeviceDefaultsIndependently() = runBlocking {
        val data = hostBody("complete")
        val device = data.rows("nodes").single()
        val option = ModelOption("org", "Vendor", "m", "Model", emptyList(), emptyList(), true, true, "codex")
        device.add("model_catalog", gson.toJsonTree(listOf(option)))
        val choice = ModelSelection("org", "m", engine = "codex")
        val writes = mutableListOf<String>()
        val client = client(transport = Transport { path, method, body, _ ->
            HttpReply(when {
                path == "/api/me" -> identity
                method == "PATCH" -> {
                    assertEquals("/api/v1/nodes/desk-1", path)
                    val patch = JsonParser.parseString(body).asJsonObject
                    val field = patch.keySet().single()
                    assertEquals(choice.wire(), patch.get(field))
                    writes += field
                    json("node_id" to "desk-1", field to choice.wire().apply { addProperty("speed", "") })
                }
                else -> data
            })
        })
        client.sync.connectionReady(true)
        Repository(client.endpoint, "test").apply { hostClient = { client } }.load()
        val host = client.sync.current!!.nodes.values.single()
        val write = requireNotNull(client.writeDefault)
        assertTrue(runCatching { write(host, false, choice.copy(speed = "fast")) }.isFailure)
        write(host, false, choice)
        write(host, true, choice)
        assertEquals(listOf("default_chat_model", "default_worker_model"), writes)
    }

    @Test fun onlyModelOrExplicitNullIsPatchedOnCurrentHost() = runBlocking {
        val data = hostBody("complete")
        val device = data.rows("nodes").single()
        val row = data.rows("bots").single()
        row.add("chat_model", com.google.gson.JsonNull.INSTANCE)
        val option = ModelOption("org", "Vendor", "m", "Model", emptyList(), listOf("fast"), true, false, "codex")
        device.add("model_catalog", gson.toJsonTree(listOf(option)))
        val writes = mutableListOf<com.google.gson.JsonObject>()
        val client = client(transport = Transport { path, method, body, headers ->
            HttpReply(when {
                path == "/api/me" -> identity
                method == "PATCH" -> {
                    assertEquals("/api/v1/bots/$bot", path)
                    assertEquals("1", headers["X-Pai-Host-Epoch"])
                    assertEquals("r1", headers["X-Pai-Host-Revision"])
                    if (writes.size == 1) assertTrue(requireNotNull(body).contains("\"chat_model\":null"))
                    val patch = JsonParser.parseString(body).asJsonObject
                    writes += patch
                    row.add("chat_model", patch.get("chat_model"))
                    row.deepCopy()
                }
                else -> data
            })
        })
        val repo = Repository(client.endpoint, "test").apply { hostClient = { client } }
        client.sync.connectionReady(true)
        val state = repo.load()
        val host = client.sync.current!!.nodes.values.single()
        val pai = client.sync.current!!.bots.getValue(bot)
        val value = ModelSelection("org", "m", speed = "fast", engine = "codex")
        assertFalse(client.canEditModel(host.copy(capabilities = host.capabilities.copy(chat = false)), pai))
        assertFalse(client.canEditModel(host.copy(capabilities = host.capabilities.copy(configureChat = false)), pai))
        assertFalse(client.canEditModel(host.copy(deviceType = "cloud"), pai))
        for (invalid in listOf(value.copy(speed = null), value.copy(thinking = "low"), value.copy(engine = "other")))
            assertTrue(runCatching { client.saveModel(host, pai, invalid) }.isFailure)
        assertTrue(runCatching { client.saveModel(host, pai.copy(epoch = 2), value) }.isFailure)
        client.saveModel(host, pai, value)
        repo.load(state)
        assertTrue(runCatching { client.saveModel(host, pai, null) }.isFailure)
        client.saveModel(host, client.sync.current!!.bots.getValue(bot), null)
        client.sync.connectionReady(false)
        assertTrue(runCatching { client.saveModel(host, pai, value) }.isFailure)
        assertEquals(listOf(json("chat_model" to json("provider" to "org", "model" to "m", "speed" to "fast",
            "engine" to "codex")), json("chat_model" to null)), writes)
    }

    @Test fun modelWriteRequiresCurrentGrantAndMatchingResponse() = runBlocking {
        val data = hostBody("complete")
        val row = data.rows("bots").single()
        row.add("chat_model", com.google.gson.JsonNull.INSTANCE)
        val device = data.rows("nodes").single()
        val model = ModelOption("org", "Vendor", "m", "Model", emptyList(), emptyList(), true, false)
        device.add("model_catalog", gson.toJsonTree(listOf(model)))
        var writes = 0
        val client = client(transport = Transport { path, method, body, _ ->
            HttpReply(when {
                path == "/api/me" -> identity
                method == "PATCH" -> {
                    writes++
                    assertEquals(json("chat_model" to json("provider" to "org", "model" to "m")),
                        JsonParser.parseString(body))
                    row.deepCopy().apply { addProperty("host_epoch", 2) }
                }
                else -> data
            })
        })
        client.sync.connectionReady(true)
        Repository(client.endpoint, "test").apply { hostClient = { client } }.load()
        val host = client.sync.current!!.nodes.values.single()
        val pai = client.sync.current!!.bots.values.single()
        val stale = runCatching { client.saveModel(host, pai, ModelSelection("org", "m")) }.exceptionOrNull()
        assertEquals(409, (stale as? ApiFailure)?.status)
        assertEquals(1, writes)
        assertNull(client.sync.current!!.bots.values.single().chatModel)
    }

    @Test fun unrecognizedWorkspacePreservesHistoryAndRequiresFullRead() = runBlocking {
        var reads = 0
        val client = client(transport = Transport { path, method, _, _ ->
            assertEquals("GET", method)
            HttpReply(if (path == "/api/me") identity else {
                assertEquals("/api/v1/workspace?message_limit=30", path)
                when (reads++) {
                    0 -> json("bots" to listOf(json("id" to bot, "kind" to "member", "name" to "Orbit")),
                        "sessions" to listOf(json("id" to "old", "bot_id" to bot)),
                        "default_upload_node_id" to "cloud", "cloud_setup" to json("logged_in_count" to 1))
                    1 -> json("host_schema_version" to 1, "nodes" to emptyList<String>())
                    2 -> hostBody("complete").apply { addProperty("host_schema_version", 2) }
                    else -> hostBody("complete")
                }
            })
        })
        val repo = Repository(client.endpoint,"test").apply { hostClient = { client } }
        client.sync.connectionReady(true)
        var state: Workspace? = null
        repeat(3) {
            state = repo.load(state)
            assertEquals(owner, state!!.account!!.user_id)
            assertEquals("old", state!!.sessions.single().id)
            assertEquals("Orbit", state!!.bots.single().name)
            assertEquals("", state!!.defaultUploadNodeId)
            assertTrue(state!!.nodes.isEmpty())
            assertNull(state!!.cursor)
            assertTrue(client.failed)
            assertNull(client.sync.current)
            client.createFirst("desk-1", "Orbit")
        }
        repo.load(state)
        assertEquals(4, reads)
        assertFalse(client.failed)
        assertTrue(client.sync.current!!.canChat(bot))
    }

    @Test fun firstRejectionInvalidatesReadinessWithoutAcceptedFlag() = runBlocking {
        for (code in listOf("HOST_AGENT_UNAVAILABLE", "PAI_HOST_OFFLINE")) {
            var writes = 0
            val client = client(transport = Transport { path, method, _, _ ->
                if (method == "POST") {
                    writes++
                    throw ApiFailure(409, json("code" to code))
                }
                HttpReply(if (path == "/api/me") identity else hostBody("first"))
            })
            client.sync.connectionReady(true)
            Repository(client.endpoint,"test").apply { hostClient = { client } }.load()
            client.createFirst("desk-1", "Orbit")
            assertNull(client.sync.current)
            client.createFirst("desk-1", "Orbit")
            assertEquals(1, writes)
            assertEquals(if (code == "HOST_AGENT_UNAVAILABLE") FirstState.AgentUnavailable else FirstState.Rejected, client.first)
        }
    }
}
