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

    @Test fun guideRequiresExplicitBooleanAndNeverReopensFromOlderReads() = runBlocking {
        val client = client()
        val sync = client.sync
        sync.connectionReady(true)
        fun apply(page: com.google.gson.JsonObject, step: GuideStep) {
            assertEquals(HostResult.Applied, sync.finish(sync.begin()!!, page))
            client.updateGuide(true)
            assertEquals(step, client.guide)
        }
        apply(hostBody("zero"), GuideStep.Pending)
        apply(hostBody("zero").apply { addProperty("show_onboarding_guide", "true") }, GuideStep.Pending)
        apply(hostBody("zero").apply { addProperty("show_onboarding_guide", true) }, GuideStep.Device)
        apply(hostBody("unchanged"), GuideStep.Device)
        val stale = sync.begin()!!
        sync.connectionReady(false)
        assertNull(sync.current)
        assertEquals(HostResult.Stale, sync.finish(stale, hostBody("zero").apply { addProperty("show_onboarding_guide", false) }))
        assertEquals(GuideStep.Device, client.guide)
        sync.connectionReady(true)
        val cloud = hostBody("managed").apply { rows("nodes").single().addProperty("owned", true) }
        apply(cloud.deepCopy().apply {
            addProperty("show_onboarding_guide", true)
            rows("nodes").single().apply { addProperty("online", false); addProperty("host_ready", false) }
            obj("onboarding")!!.apply {
                add("ready_host_node_ids", com.google.gson.JsonArray())
                addProperty("can_create_first", false)
            }
        }, GuideStep.Device)
        apply(cloud, GuideStep.Invite)
        client.startCreation()
        apply(hostBody("unchanged"), GuideStep.Create)
        apply(hostBody("unchanged").apply { addProperty("show_onboarding_guide", false) }, GuideStep.Closed)
        client.closeGuide(bot)
        assertEquals(bot, client.waitingFor)
        apply(hostBody("zero").apply { addProperty("show_onboarding_guide", true) }, GuideStep.Closed)
    }

    @Test fun guideDismissalIsSingleFlightAndScopedToItsLogin() = runBlocking {
        var writes = 0
        var show = true
        val release = CompletableDeferred<Unit>()
        val transport = Transport { path, method, body, headers ->
            if (path == "/api/me") return@Transport HttpReply(identity)
            if (method == "PATCH") {
                assertEquals("/api/v1/workspace/onboarding", path)
                assertEquals("no-store", headers["Cache-Control"])
                assertEquals(json("dismissed" to true), JsonParser.parseString(body))
                if (++writes == 1) throw IOException()
                release.await()
                show = false
                HttpReply(json("show_onboarding_guide" to false))
            } else HttpReply(hostBody("zero").apply { addProperty("show_onboarding_guide", show) })
        }
        suspend fun login(): HostClient = client(transport = transport).also {
            Repository(it.endpoint, "test").apply { hostClient = { _ -> it } }.load()
            it.updateGuide(true)
        }
        val original = login()
        original.closeGuide()
        assertTrue(runCatching { original.saveDismissal() }.isFailure)
        original.closeGuide(bot)
        assertNull(original.waitingFor)
        assertEquals(GuideStep.Exited, original.guide)
        val retry = async(start = CoroutineStart.UNDISPATCHED) { runCatching { original.saveDismissal() } }
        original.saveDismissal()
        original.sync.close()
        (original.endpoint as AuthClient).clearSession()
        val sync = HostSync(HostAccount("test", "another", 2))
        val other = HostClient(sync, PreviewEndpoint(false), HostExtensions())
        sync.finish(sync.begin(workspace = true)!!, hostBody("zero").apply { addProperty("show_onboarding_guide", true) })
        other.updateGuide(true)
        assertEquals(GuideStep.Device, other.guide)
        release.complete(Unit)
        assertTrue(retry.await().exceptionOrNull() is SessionExpired)
        original.saveDismissal()
        assertEquals(2, writes)
        assertEquals(GuideStep.Device, other.guide)
        assertEquals(GuideStep.Closed, login().guide)
    }

    @Test fun creationAndRetryUseExactRoutesAndReuseOnlyIdenticalRequests() = runBlocking {
        val posts = mutableListOf<com.google.gson.JsonObject>()
        val routes = mutableListOf<String>()
        val client = client(transport = Transport { path, method, body, headers ->
            if (path == "/api/me") return@Transport HttpReply(identity)
            assertEquals("no-store", headers["Cache-Control"])
            routes += "$method $path"
            if (path == "/api/v1/bots") {
                posts += JsonParser.parseString(body).asJsonObject
                if (posts.size == 1) throw IOException()
            } else assertNull(body)
            HttpReply(json("id" to bot, "setup_status" to "initializing"))
        })
        val repo = Repository(client.endpoint, "test")
        val draft = repo.paiDraft
        draft.name = " Orbit "
        assertTrue(runCatching { repo.createMember("desk") }.isFailure)
        draft.purpose = " Review "
        assertTrue(runCatching { repo.createMember("desk") }.isFailure)
        assertEquals(bot, repo.createMember("desk"))
        assertEquals(posts.first(), posts.last())
        val key = posts.first().str("idempotency_key")
        assertTrue(key.isNotBlank())
        assertEquals(json("name" to "Orbit", "purpose" to "Review", "host_node_id" to "desk",
            "idempotency_key" to key), posts.first())
        assertEquals("", draft.name)
        draft.name = "Orbit"
        draft.purpose = "Review"
        draft.avatar = "mascot:panda"
        repo.createMember("desk")
        assertNotEquals(key, posts.last().str("idempotency_key"))
        assertEquals("mascot:panda", posts.last().str("avatar"))
        assertEquals("", draft.avatar)
        repo.retrySetup(bot)
        repo.deleteBot(Bot(bot, "Orbit", kind = "secretary"))
        assertEquals(List(3) { "POST /api/v1/bots" } +
            listOf("POST /api/v1/bots/$bot/retry-setup", "DELETE /api/v1/bots/$bot"), routes)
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
                path == fixtureWorkspace -> hostBody("complete").toString()
                path == "$fixtureWorkspace/delta" -> hostBody("resync").toString()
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
            assertNull(client.sync.current)
            val seen = CompletableDeferred<Unit>()
            val stream = launch {
                WorkspaceNotifications(client.endpoint as AuthClient,owner).subscribe(client.sync::connectionReady,
                    {}, { error("Invalid auth") }, { client.sync.resync(); seen.complete(Unit) })
            }
            try { withTimeout(4000) { seen.await() } } finally { stream.cancelAndJoin() }
            assertNull(client.sync.current)
            client.sync.connectionReady(true)
            repo.load(repo.load(initial))
            assertEquals("2026-12-22T03:00:00Z", client.sync.deviceDisplay?.memorySummary(bot)?.updatedAt)
            client.sync.connectionReady(false)
            assertNull(client.sync.current)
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
                    json("node_id" to "desk-1", field to choice.wire().apply { addProperty("speed", "standard"); addProperty("thinking", "off") })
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
        val cloud = host.copy(deviceType = "cloud")
        assertFalse(client.canEditModel(cloud.copy(managedModels = true), pai))
        client.authorizeManagedModel = { _, _ -> true }
        assertFalse(client.canEditModel(cloud, pai))
        assertTrue(client.canEditModel(cloud.copy(managedModels = true), pai))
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
        device.add("model_catalog", gson.toJsonTree(listOf(model, model.copy(engine = "codex"))))
        var writes = 0
        val client = client(transport = Transport { path, method, body, _ ->
            HttpReply(when {
                path == "/api/me" -> identity
                method == "PATCH" -> {
                    writes++
                    assertEquals(json("chat_model" to json("provider" to "org", "model" to "m", "engine" to "codex")),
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
        val missing = ModelSelection("org", "m")
        assertTrue(runCatching { client.saveModel(host, pai, missing) }.isFailure)
        assertTrue(runCatching { client.writeDefault!!(host, false, missing) }.isFailure)
        assertEquals(0, writes)
        val stale = runCatching { client.saveModel(host, pai, missing.copy(engine = "codex")) }.exceptionOrNull()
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
                        "cloud_setup" to json("logged_in_count" to 1))
                    1 -> json("host_schema_version" to 1, "nodes" to emptyList<String>())
                    2 -> hostBody("complete").apply { addProperty("host_schema_version", 2) }
                    else -> hostBody("complete")
                }
            })
        })
        val repo = Repository(client.endpoint,"test").apply { hostClient = { client } }
        client.sync.connectionReady(true)
        var state = Workspace(account = repo.identity())
        repeat(3) {
            state = repo.load(state)
            assertEquals(owner, state.account!!.user_id)
            assertEquals("old", state.sessions.single().id)
            assertEquals("Orbit", state.bots.single().name)
            assertTrue(state.nodes.isEmpty())
            assertNull(state.cursor)
            assertTrue(client.failed)
            assertNull(client.sync.current)
        }
        repo.load(state)
        assertEquals(4, reads)
        assertFalse(client.failed)
        assertTrue(client.sync.current!!.canChat(bot))
    }
}
