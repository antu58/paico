package com.paico.mobile

import com.google.gson.JsonParser
import com.google.gson.JsonObject
import kotlinx.coroutines.delay
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import org.junit.Assert.*
import org.junit.Assume.assumeTrue
import org.junit.BeforeClass
import org.junit.ClassRule
import org.junit.Test
import java.io.File
import java.net.URL
import java.net.HttpURLConnection
import java.net.URI
import java.net.http.HttpClient
import java.net.http.HttpRequest
import java.net.http.HttpResponse
import java.util.UUID
import java.time.Instant
import java.util.concurrent.LinkedBlockingQueue
import java.util.concurrent.TimeUnit
import java.nio.file.Files
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString

/** Opt-in. Exercises an isolated test identity against the existing local stack. No Docker commands. */
class GatewayIntegrationTest {
    companion object {
        private val realtimeEmail = "android-notify-${UUID.randomUUID().toString().take(8)}@skiff.test"
        private val workspaceEmail = "android-e2e-${UUID.randomUUID().toString().take(8)}@skiff.test"
        private val telemetryEmail = "android-telemetry-${UUID.randomUUID().toString().take(8)}@skiff.test"
        private val agentDefaultsEmail = "android-agent-defaults-${UUID.randomUUID().toString().take(8)}@skiff.test"
        @ClassRule @JvmField val hostFiles = org.junit.rules.TemporaryFolder()
        private val executable get() = File(hostFiles.root, "host-fixture")

        @BeforeClass @JvmStatic fun provisionLocalTestAccounts() {
            if (System.getenv("SKIFF_GATEWAY_INTEGRATION") != "1") return
            val source = "tests/fixtures/chat/chat-queue-device-fixture.go"
            val root = generateSequence(File(System.getProperty("user.dir"))) { it.parentFile }
                .first { File(it, source).isFile }
            val build = ProcessBuilder("go", "build", "-o", executable.path, source).directory(root).inheritIO().start()
            check(build.waitFor(120, TimeUnit.SECONDS) && build.exitValue() == 0)
            // Identity deliberately disables automatic signup. Provision isolated
            // test identities using the existing local administrator fixture.
            val deploy = System.getenv("SKIFF_LOCAL_DEPLOY_DIR")?.let(::File)
                ?: generateSequence(File(requireNotNull(System.getProperty("user.dir")))) { it.parentFile }
                    .map { File(it, "deploy/local") }.firstOrNull { File(it, ".env").isFile }
                ?: error("Set SKIFF_LOCAL_DEPLOY_DIR to the running local stack's deploy/local directory")
            val process = ProcessBuilder("python3", "-B", "-c",
                "from register_user import register\nimport sys\nfor email in sys.argv[1:]: register(email)",
                realtimeEmail, workspaceEmail, telemetryEmail, agentDefaultsEmail).directory(deploy).redirectErrorStream(true).start()
            if (!process.waitFor(180, TimeUnit.SECONDS)) {
                process.destroyForcibly()
                error("Local test account provisioning timed out")
            }
            assertEquals(process.inputStream.bufferedReader().readText(), 0, process.exitValue())
        }
    }

    private var host: Process? = null
    private lateinit var hostId: String

    @org.junit.After fun stopHost() {
        host?.let { it.outputStream.close(); if (!it.waitFor(5, TimeUnit.SECONDS)) it.destroyForcibly().waitFor() }
    }

    private suspend fun startHost(client: AuthClient, user: String) {
        val process = ProcessBuilder(executable.path, client.gateway.transport, user).directory(hostFiles.newFolder())
            .redirectError(ProcessBuilder.Redirect.INHERIT).start()
        host = process
        client.authorized { token -> process.outputStream.write((token + "\n").toByteArray()); process.outputStream.flush() }
        hostId = requireNotNull(process.inputStream.bufferedReader().readLine())
        withTimeout(15_000) {
            while (!client.request("/api/v1/nodes/$hostId").asJsonObject.get("host_ready").asBoolean) delay(200)
        }
        client.request("/api/v1/bots/first", "POST", json("name" to "Android first Pai", "host_node_id" to hostId))
    }

    private suspend fun member(client: AuthClient, name: String): Bot = withTimeout(15_000) {
        val draft = PaiDraft().apply {
            this.name = name
            purpose = "Local integration test"
        }
        var row = client.request("/api/v1/bots", "POST", draft.request(hostId)).asJsonObject
        while (row.str("setup_status") == "initializing") {
            delay(100)
            row = client.request("/api/v1/bots/" + row.str("id")).asJsonObject
        }
        assertEquals("ready", row.str("setup_status"))
        Bot.from(row)
    }

    private suspend fun Repository.routeCard(session: String) = withTimeout(10_000) {
        suspend fun pending() = conversationMessages(session).lastOrNull { it.execution_route != null && it.isPendingCard }
        var card = pending()
        while (card == null) { delay(100); card = pending() }
        card
    }

    private fun mail(path: String): com.google.gson.JsonObject {
        val connection = URL("http://127.0.0.1:28135$path").openConnection() as HttpURLConnection
        try {
            connection.connectTimeout = 5000; connection.readTimeout = 5000
            return connection.inputStream.bufferedReader().use { JsonParser.parseReader(it).asJsonObject }
        } finally { connection.disconnect() }
    }
    private suspend fun runner(email: String) =
        AuthClient(Gateway("http://127.0.0.1:28130", "skiff-local-cli"), MemorySessionStore()).also { it.loginTestDevice(email) }

    // Each simulated device owns an interactive login, just like a real seat.
    private suspend fun AuthClient.loginTestDevice(address: String): TokenSession {
        val prior = mail("/api/v1/messages").rows("messages").map { it.str("ID") }.toSet()
        try {
            sendCode(address)
        } catch (e: ApiFailure) {
            if (e.status != 429 || e.retryAfter !in 1..120) throw e
            delay((e.retryAfter + 1) * 1000L)
            sendCode(address)
        }
        repeat(100) {
            val messages = mail("/api/v1/messages").rows("messages")
            val own = messages.firstOrNull { row ->
                row.str("ID") !in prior && row.rows("To").any { it.str("Address").equals(address, true) }
            }
            if (own != null) {
                val message = mail("/api/v1/message/" + enc(own.str("ID")))
                Regex("(?<![0-9])[0-9]{6}(?![0-9])").find(message.str("Text") + " " + message.str("HTML"))?.let { return checkNotNull(login(address, it.value)) }
            }
            delay(200)
        }
        error("No verification email for isolated Android test identity")
    }
    @Test fun localGatewayRealtimeRegistrationDeletionAndReregistration() = runBlocking {
        assumeTrue(System.getenv("SKIFF_GATEWAY_INTEGRATION") == "1")
        val email = realtimeEmail
        val gateway = Gateway("http://127.0.0.1:28130", "skiff-local-cli")
        val store = MemorySessionStore()
        val observer = AuthClient(gateway, store)
        val session = observer.loginTestDevice(email)
        val repo = Repository(observer, email)
        val initial = repo.load()
        val account = requireNotNull(initial.account)
        val snapshots = Channel<Workspace>(Channel.UNLIMITED)
        val events = Channel<WorkspaceEvent>(Channel.UNLIMITED)
        val invalidations = SnapshotInvalidations()
        val sync = launch {
            invalidations.run(60_000, onError = { throw it }) {
                snapshots.send(repo.load())
            }
        }
        val stream = launch {
            WorkspaceNotifications(observer, account.user_id).subscribe({}, { event ->
                if (event != null) events.trySend(event)
                invalidations.request()
            }, { error("Unexpected notification 401") })
        }
        // An independent device client restores the same account's authenticated
        // session (no second email challenge/rate-limit dependency).
        suspend fun deviceClient(): AuthClient {
            val deviceStore = MemorySessionStore().apply { value = session }
            return AuthClient(gateway, deviceStore).also { assertNotNull(it.restore()) }
        }
        val device = AndroidDevice(UUID.randomUUID().toString(), "Realtime Android fixture", gateway.canonical)
        val id = device.id(account.subject)
        suspend fun awaitEvent(type: String) = withTimeout(8_000) {
            var found: WorkspaceEvent
            do { found = events.receive() } while (found.type != type || found.resourceId != id)
            found
        }
        suspend fun awaitSnapshot(matches: (Workspace) -> Boolean) = withTimeout(8_000) {
            var found: Workspace
            do { found = snapshots.receive() } while (!matches(found))
            found
        }
        val remote = deviceClient()
        try {
            // The first automated snapshot is triggered by ready, not a manual reload.
            awaitSnapshot { it.nodes.none { n -> n.node_id == id } }
            val remoteRepo = Repository(remote, email, device)
            val first = remoteRepo.load().nodes.single { it.node_id == id }
            assertTrue(first.created_at.isNotBlank())
            awaitEvent("node.registered")
            val registered = awaitSnapshot { it.nodes.any { n -> n.node_id == id } }
            assertEquals(first.created_at, registered.nodes.single { it.node_id == id }.created_at)
            assertTrue(registered.canDeleteNode(first))
            remoteRepo.deleteNode(id)
            awaitEvent("node.deleted")
            awaitSnapshot { it.nodes.none { n -> n.node_id == id } }
            remote.clearSession()
            val nextClient = deviceClient()
            try {
                // A new repository is the same device's fresh login/open path.
                val second = Repository(nextClient, email, device).load().nodes.single { it.node_id == id }
                awaitEvent("node.registered")
                val rejoined = awaitSnapshot { it.nodes.any { n -> n.node_id == id && n.created_at == second.created_at } }
                assertEquals(second.created_at, rejoined.nodes.single { it.node_id == id }.created_at)
                assertTrue(java.time.Instant.parse(second.created_at) > java.time.Instant.parse(first.created_at))
            } finally { nextClient.clearSession() }
        } finally {
            stream.cancelAndJoin()
            sync.cancelAndJoin()
            runCatching { repo.deleteNode(id) }
            remote.clearSession()
            observer.logout()
        }
    }
    private fun patchTransport(gateway: Gateway): Transport {
        // Android's HttpURLConnection supports PATCH; the JDK implementation does not.
        // Exercise the identical serialized request through JDK HttpClient for PATCH only.
        val normal = HttpTransport(gateway)
        return Transport { path, method, body, headers ->
            if (method != "PATCH") normal.send(path, method, body, headers)
            else {
                val request = HttpRequest.newBuilder(URI(gateway.transport + path))
                    .method(method, HttpRequest.BodyPublishers.ofString(body.orEmpty()))
                    .apply { headers.forEach { (key, value) -> header(key, value) }; header("Accept", "application/json") }.build()
                val reply = HttpClient.newHttpClient().send(request, HttpResponse.BodyHandlers.ofString())
                val value = if (reply.body().isBlank()) json() else JsonParser.parseString(reply.body())
                if (reply.statusCode() !in 200..299) throw ApiFailure(reply.statusCode(), value.asJsonObject)
                HttpReply(value)
            }
        }
    }

    @Test fun localGatewayOidcAndPersonalWorkspace() = runBlocking {
        assumeTrue(System.getenv("SKIFF_GATEWAY_INTEGRATION") == "1")
        val email = workspaceEmail
        val store = MemorySessionStore()
        val gateway = Gateway("http://127.0.0.1:28130", "skiff-local-cli")
        val transport = patchTransport(gateway)
        val client = AuthClient(gateway, store, transport)
        client.loginTestDevice(email)
        val renewedClient = AuthClient(gateway, store, transport)
        assertNotNull(renewedClient.restore())
        val device = AndroidDevice(UUID.randomUUID().toString(), "Android integration", gateway.canonical)
        val repository = Repository(renewedClient, email, device)
        val initial = repository.load()
        assertNotNull(initial.account)
        assertTrue(initial.account!!.user_id.isNotBlank())
        val local = device.id(initial.account!!.subject)
        val registered = initial.nodes.single { it.node_id == local }
        assertTrue(registered.canTransfer)
        assertEquals("android", registered.device_type)
        assertFalse(registered.supports_agents || registered.supports_terminal || registered.supports_remote_desktop)
        assertEquals(1, repository.load().nodes.count { it.node_id == local && it.online })
        checkDeviceTransfers(renewedClient, initial.account!!.user_id, local)
        assertTrue(initial.bots.isEmpty())
        startHost(runner(email), initial.account!!.user_id)
        val firstPai = renewedClient.request("/api/v1/bots/first", "POST",
            json("name" to "Android first Pai", "host_node_id" to hostId)).asJsonObject
        assertTrue(firstPai.get("replayed").asBoolean)
        checkDeviceSessions(renewedClient, initial.account!!.user_id, local)
        val secretary = requireNotNull(repository.load().secretary)
        assertEquals(firstPai.obj("bot")!!.str("id"), secretary.id)
        assertTrue(secretary.protected)
        assertTrue(initial.tasks.isEmpty())
        val member = member(renewedClient, "Android documentation")
        val botId = member.id
        assertFalse(member.protected)
        repository.saveBot(member.copy(name = "Android integration assistant", summary = "Connectivity test"), member)
        val task = repository.createTask("Android document archive")
        val other = repository.createTask("Internal design reference")
        val workspace = repository.load()
        assertEquals(setOf(task.id, other.id), workspace.tasks.map { it.id }.toSet())
        assertNull(task.bot_id)
        assertNull(task.session_id)
        val edited = repository.patchTask(task.id, title = "Renamed", version = task.version).task
        assertEquals(task.code, edited.code)
        val stale = runCatching { repository.completeTask(task.id, task.version) }.exceptionOrNull()
        assertEquals(409, (stale as ApiFailure).status)
        val done = repository.completeTask(task.id, edited.version).task
        val canceled = repository.cancelTask(other.id, other.version).task
        assertTrue(repository.load(workspace, forcedDomains = setOf("tasks")).tasks.isEmpty())
        for (closed in listOf(done, canceled)) {
            val hit = repository.search(SearchOptions(closed.code.lowercase(), SearchScope.Tasks)).tasks.single()
            assertEquals(closed.id, hit.id)
            assertEquals(closed.status, repository.tasks("all", taskId = hit.id).tasks.single().status)
        }
        val created = repository.load().bots.single { it.id == botId }
        assertEquals("Connectivity test", created.summary)
        assertTrue(initial.skills.none { it.builtin })
        val recommendation = repository.recommendedSkills().first { !it.installed }
        val detail = repository.recommendedSkill(recommendation.id)
        assertFalse(detail.content.isNullOrBlank())
        val personal = repository.installRecommendedSkill(detail.id)
        assertTrue(repository.recommendedSkill(detail.id).installed)
        assertTrue(repository.load().skills.any { it.id == personal.id && it.content == detail.content })
        repository.addBotSkill(botId, personal.id)
        repository.saveBot(created.copy(summary = "Updated on another device"), created)
        repository.saveBot(created.copy(name = "Edited locally"), created)
        assertTrue(repository.load().bots.single { it.id == botId }.let {
            it.summary == "Updated on another device" && personal.id in it.skills
        })
        repository.removeBotSkill(botId, personal.id)
        repository.deleteSkill(personal.id)
        assertFalse(repository.recommendedSkill(detail.id).installed)
        val connectorId = repository.saveConnector(botId, "", json("kind" to "webhook", "name" to "Android inbound",
            "enabled" to true, "config" to json("inbound_enabled" to true))).str("id")
        try {
            assertTrue(repository.testConnector(botId, connectorId).str("ok").toBoolean())
            assertTrue(repository.connectorStatus(botId, connectorId).str("last_test_ok").toBoolean())
            assertTrue(repository.load().bots.single { it.id == botId }.connectors.any { it.id == connectorId })
        } finally { repository.deleteConnector(botId, connectorId) }
        val session = repository.createConversation(botId)
        assertTrue(repository.conversationMessages(session.id).isEmpty())
        repository.resetConversationState(session.id, status = "running", needsYou = true)
        assertTrue(repository.load().sessions.none { it.id == session.id }) // UI state cannot activate an empty draft.
        repository.resetConversationState(session.id, status = "idle", needsYou = false)
        repository.markRead(session.id)
        val payload = "Android integration attachment".toByteArray()
        val uploadKey = UUID.randomUUID().toString()
        val uploaded = repository.uploadAttachment(botId, session.id, member.host_node_id, "integration.txt", "text/plain", payload, uploadKey)
        assertEquals(uploaded, repository.uploadAttachment(botId, session.id, member.host_node_id, "integration.txt", "text/plain", payload, uploadKey))
        val otherClient = Repository(renewedClient, email)
        val activated = repository.load().sessions.single { it.id == session.id }
        assertEquals("idle", activated.status)
        assertFalse(activated.needsYou)
        assertEquals(listOf(uploaded), otherClient.conversationHistory(session.id).drafts)
        assertEquals(listOf(uploaded), otherClient.load().sessions.single { it.id == session.id }.draft_attachments)
        assertTrue(otherClient.load().sessions.single { it.id == session.id }.needsDeleteConfirmation)
        assertArrayEquals(payload, repository.attachmentContent(uploaded))
        repository.deleteConversation(session.id)
        assertTrue(repository.load().sessions.none { it.id == session.id })
        checkAvatarCache(renewedClient, repository, secretary)
        val kept = repository.createConversation(botId)
        repository.uploadAttachment(botId, kept.id, member.host_node_id, "kept.txt", "text/plain", payload, UUID.randomUUID().toString())
        assertEquals(done.epoch + 1, repository.reopenTask(done.id, version = done.version).task.epoch)
        assertTrue(repository.load().bots.any { it.id == botId })
        assertTrue(repository.load().sessions.any { it.id == kept.id })
        repository.deleteBot(repository.load().bots.single { it.id == botId })
        assertFalse(repository.load().bots.any { it.id == botId })
        assertFalse(repository.load().sessions.any { it.id == kept.id })
        repository.deleteBot(secretary)
        assertTrue(repository.load().bots.isEmpty())
        renewedClient.logout()
        assertNull(store.value)
    }

    @Test fun localGatewayAgentDefaultsLiveUpdatesAndExplicitSwitch() = runBlocking {
        assumeTrue(System.getenv("SKIFF_GATEWAY_INTEGRATION") == "1")
        val gateway = Gateway("http://127.0.0.1:28130", "skiff-local-cli")
        val client = AuthClient(gateway, MemorySessionStore(), patchTransport(gateway))
        client.loginTestDevice(agentDefaultsEmail)
        val repo = Repository(client, agentDefaultsEmail)
        val initial = repo.load()
        val account = requireNotNull(initial.account)
        startHost(client, account.user_id)
        val nodeId = "android-agent-defaults-" + UUID.randomUUID().toString().take(12)
        val frames = LinkedBlockingQueue<com.google.gson.JsonObject>()
        val http = OkHttpClient()
        // Protocol-only fixture: reports completion of a synthetic task without executing anything.
        val socket = runner(agentDefaultsEmail).authorized { token ->
            http.newWebSocket(Request.Builder().url(gateway.transport + "/ws/node").header("Authorization", "Bearer $token").build(),
                object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        webSocket.send(json("type" to "register", "user_id" to account.user_id, "node_id" to nodeId,
                            "protocol_version" to 1, "host_protocol" to 1, "native_execution_v1" to true, "client_version" to "1.0.2",
                            "name" to "Lab desktop", "engines" to listOf("codex", "agy"), "detected_engines" to listOf("codex", "agy"),
                            "agent_probes" to listOf("codex", "agy").map { engine ->
                                json("engine" to engine, "found" to true, "runnable" to true, "available" to true,
                                    "models" to listOf(json("id" to "fixture/$engine", "supports_worker" to true,
                                        "supported_thinking_levels" to listOf(if (engine == "codex") "low" else "medium"))))
                            },
                            "capabilities" to json("device_type" to "desktop", "supports_agents" to true,
                                "mcp_capabilities" to emptyList<String>())).toString())
                    }
                    override fun onMessage(webSocket: WebSocket, text: String) {
                        val frame = JsonParser.parseString(text).asJsonObject
                        frames.offer(frame)
                        if (frame.str("type") == "dispatch") webSocket.send(json("type" to "result",
                            "worker_id" to frame.obj("job")!!.str("worker_id"), "status" to "succeeded",
                            "log" to "Synthetic Android fixture").toString())
                    }
                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { frames.offer(json("type" to "failure")) }
                })
        }
        val events = Channel<WorkspaceEvent>(Channel.UNLIMITED)
        val snapshots = Channel<Workspace>(Channel.UNLIMITED)
        val invalidations = SnapshotInvalidations()
        val sync = launch {
            val observer = Repository(client, agentDefaultsEmail)
            invalidations.run(60_000, onError = { throw it }) { snapshots.send(observer.load()) }
        }
        val stream = launch {
            WorkspaceNotifications(client, account.user_id).subscribe({}, {
                if (it != null) events.trySend(it)
                invalidations.request()
            }, { error("Unexpected notification 401") })
        }
        val heartbeat = launch {
            while (true) { delay(10_000); socket.send(json("type" to "heartbeat").toString()) }
        }
        suspend fun awaitEvent(matches: (WorkspaceEvent) -> Boolean) = withTimeout(10_000) {
            var event: WorkspaceEvent
            do { event = events.receive() } while (!matches(event))
            event
        }
        suspend fun awaitSnapshot(matches: (Workspace) -> Boolean) = withTimeout(10_000) {
            var snapshot: Workspace
            do { snapshot = snapshots.receive() } while (!matches(snapshot))
            snapshot
        }
        suspend fun currentNode() = repo.load().nodes.single { it.node_id == nodeId }
        var botId: String? = null
        try {
            assertEquals("registered", frames.poll(10, TimeUnit.SECONDS)?.str("type"))
            awaitSnapshot { it.nodes.any { n -> n.node_id == nodeId && n.online } }
            assertEquals(setOf("codex", "agy"), currentNode().agents.filter { it.enabled && it.ready }.map { it.engine }.toSet())
            repo.saveAgent(nodeId, NodeAgent(engine = "codex", name = "Codex", model = "fixture/codex", thinking = "low"))
            repo.saveAgent(nodeId, NodeAgent(engine = "agy", name = "Agy", model = "fixture/agy", thinking = "medium"))
            awaitEvent { it.type == "node.agent.updated" && it.payload.str("node_id") == nodeId &&
                it.payload.str("engine") == "agy" }
            awaitSnapshot { w -> w.nodes.any { n -> n.node_id == nodeId &&
                n.agents.any { a -> a.engine == "agy" && a.model == "fixture/agy" } } }
            repo.setDefaultWorker(currentNode(), "codex")
            awaitEvent { it.type == "node.updated" && it.resourceId == nodeId && it.payload.str("default_worker_engine") == "codex" }
            val withDefault = awaitSnapshot { it.nodes.any { n -> n.node_id == nodeId && n.default_worker_engine == "codex" } }
                .nodes.single { it.node_id == nodeId }
            assertEquals("fixture/codex", withDefault.agents.single { it.engine == "codex" }.model)
            val bot = member(client, "Android agent defaults")
            botId = bot.id
            val canceled = repo.createConversation(bot.id)
            repo.chat(bot.id, "Compile examples", canceled.id, execute = true)
            repo.cancelExecution(canceled.id, repo.routeCard(canceled.id))
            assertEquals("canceled", repo.conversationMessages(canceled.id).single { it.execution_route != null }.card_status)
            val session = repo.createConversation(bot.id)
            repo.chat(bot.id, "Compile examples", session.id, execute = true)
            val card = repo.routeCard(session.id)
            assertEquals("select_node", card.execution_route!!.status)
            repo.setDefaultWorker(withDefault, null)
            awaitEvent { it.type == "node.updated" && it.resourceId == nodeId && it.payload.has("default_worker_engine") &&
                it.payload.get("default_worker_engine").isJsonNull }
            awaitSnapshot { it.nodes.any { n -> n.node_id == nodeId && n.default_worker_engine == null } }
            val conflict = runCatching {
                repo.confirmExecution(session.id, card, ExecutionConfirmation(nodeId))
            }.exceptionOrNull() as ApiFailure
            assertEquals(409, conflict.status)
            assertEquals("ROUTE_CHANGED", conflict.body.str("code"))
            assertEquals("expired", repo.conversationMessages(session.id).single { it.id == card.id }.card_status)
            assertTrue(repo.load().workers.none { it.bot_id == bot.id })
            repo.setDefaultWorker(currentNode(), "agy")
            repo.chat(bot.id, "Compile examples", session.id, execute = true)
            assertNull(repo.confirmExecution(session.id, repo.routeCard(session.id), ExecutionConfirmation(nodeId)))
            val completed = awaitSnapshot { w -> w.workers.any { it.bot_id == bot.id && it.status == "succeeded" } &&
                w.bots.any { it.id == bot.id && it.last_engine == "agy" && it.last_node_id == nodeId } }
            val worker = completed.workers.single { it.bot_id == bot.id }
            assertEquals("agy", worker.engine)
            assertEquals("fixture/agy", worker.model)
            assertEquals("medium", worker.thinking)
            assertEquals(session.id, worker.session_id)
            val history = repo.conversationMessages(session.id)
            assertTrue(history.any { it.execution_route != null && it.card_status == "confirmed" })
            assertTrue(history.any { it.task_card?.id == worker.id })
            assertTrue(worker.log_summary.contains("Synthetic Android fixture"))
        } finally {
            heartbeat.cancelAndJoin()
            stream.cancelAndJoin()
            sync.cancelAndJoin()
            socket.close(1000, null)
            http.dispatcher.executorService.shutdown()
            botId?.let { runCatching { repo.delete("bots", it) } }
            runCatching { repo.deleteNode(nodeId) }
            client.logout()
        }
    }

    private suspend fun checkAvatarCache(client: AuthClient, repository: Repository, bot: Bot) {
        val root = Files.createTempDirectory("skiff-android-avatars").toFile()
        val gateway = GatewayAvatarSource(client)
        var fetches = 0
        val source = object : AvatarSource {
            override suspend fun fetch(fileId: String, filename: String): ByteArray {
                fetches++
                return gateway.fetch(fileId, filename)
            }
        }
        try {
            val assets = repository.avatars()
            assertEquals(SoftAvatarCatalog.preview().assets().map { it.id }.toSet(), assets.map { it.id }.toSet())
            assertTrue(assets.all { it.filename.matches(Regex("[a-z0-9]+(?:-[a-z0-9]+)*-[a-f0-9]{64}\\.png")) })
            val first = AvatarCache(root).load(bot.avatar_file_id, bot.avatar_filename, source)
            assertNotNull(first)
            assertEquals(1, fetches)
            val cached = AvatarCache(root).load(bot.avatar_file_id, bot.avatar_filename, source)
            assertArrayEquals(first, cached)
            assertEquals(1, fetches)
            val asset = assets.first { it.filename != bot.avatar_filename }
            repository.saveBot(bot.copy(avatar = asset.id), bot)
            val changed = repository.load().bots.single { it.id == bot.id }
            assertEquals(asset.filename, changed.avatar_filename)
            assertNotNull(AvatarCache(root).load(changed.avatar_file_id, changed.avatar_filename, source))
            assertEquals(2, fetches)
            assertEquals(setOf(bot.avatar_filename, changed.avatar_filename), root.listFiles()!!.map { it.name }.toSet())
            assertNotNull(AvatarCache(root).load(changed.avatar_file_id, changed.avatar_filename, source))
            assertEquals(2, fetches)
            repository.saveBot(changed.copy(avatar = bot.avatar), changed)
        } finally { root.deleteRecursively() }
    }

    @Test fun localGatewayTelemetryFromNodesAndWorkspace() = runBlocking {
        assumeTrue(System.getenv("SKIFF_GATEWAY_INTEGRATION") == "1")
        val client = AuthClient(Gateway("http://127.0.0.1:28130", "skiff-local-cli"), MemorySessionStore())
        client.loginTestDevice(telemetryEmail)
        val device = AndroidDevice(UUID.randomUUID().toString(), "Telemetry Android", client.gateway.canonical)
        val repo = Repository(client, telemetryEmail, device)
        val initial = repo.load()
        val account = requireNotNull(initial.account)
        val nodeId = "android-telemetry-" + UUID.randomUUID().toString().take(12)
        val gib = 1024L * 1024 * 1024
        client.request("/api/v1/nodes/register-device", "POST", json("node_id" to nodeId, "name" to "Telemetry fixture",
            "device_type" to "server", "supports_agents" to true, "mcp_capabilities" to emptyList<String>()))
        val now = Instant.now()
        val metrics = json("cpu_percent" to 0.0, "disk_used_bytes" to 90 * gib, "disk_total_bytes" to 100 * gib,
            "sampled_at" to now.toString())
        val quota = AgentQuota(label = "Test plan", windows = listOf(QuotaWindow("7天窗口", 10.0, now.plusSeconds(3600).toString()),
            QuotaWindow("Expired", 20.0, now.minusSeconds(60).toString())), updated_at = now.toString())
        val frames = LinkedBlockingQueue<String>()
        val http = OkHttpClient()
        val socket = runner(telemetryEmail).authorized { token ->
            http.newWebSocket(Request.Builder().url(client.gateway.transport + "/ws/node").header("Authorization", "Bearer $token").build(),
                object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        webSocket.send(json("type" to "register", "user_id" to account.user_id, "node_id" to nodeId,
                            "protocol_version" to 1, "host_protocol" to 1, "client_version" to "1.0.2",
                            "name" to "Telemetry fixture", "engines" to listOf("codex"), "detected_engines" to listOf("codex"), "capabilities" to json("device_type" to "server",
                                "supports_agents" to true, "mcp_capabilities" to emptyList<String>()),
                            "metrics" to metrics, "agent_quotas" to mapOf("codex" to quota)).toString())
                    }
                    override fun onMessage(webSocket: WebSocket, text: String) {
                        val type = JsonParser.parseString(text).asJsonObject.str("type")
                        if (type !in setOf("host.sync", "seat_drain", "seat_resume")) frames.offer(type)
                    }
                    override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { frames.offer("failure") }
                })
        }
        try {
            assertEquals("registered", frames.poll(10, TimeUnit.SECONDS))
            repo.saveAgent(nodeId, NodeAgent(engine = "codex", name = "Codex"))
            assertTrue(socket.send(json("type" to "heartbeat", "agent_quotas" to mapOf("codex" to quota)).toString()))
            assertEquals("heartbeat", frames.poll(10, TimeUnit.SECONDS))
            fun verify(nodes: List<Node>, updated: Boolean) {
                val mobile = nodes.single { it.node_id == device.id(account.subject) }
                assertNull(mobile.metrics)
                assertNull(hardwareLine(mobile, true))
                val server = nodes.single { it.node_id == nodeId }
                val codex = server.agents.single { it.engine == "codex" }
                if (updated) {
                    assertNull(server.metrics)
                    assertNull(hardwareLine(server, true))
                    assertNull(codex.quota)
                    assertTrue(remainingQuotaWindows(codex, true).isEmpty())
                } else {
                    assertEquals(HardwareLine(null, listOf(MetricPart("CPU 0%"))), hardwareLine(server, true))
                    assertEquals(10 * gib, server.storageDisks(true).single().free_bytes)
                    assertEquals("user", codex.quota?.scope)
                    assertEquals("7天窗口", codex.quota?.windows?.single()?.name)
                    assertTrue(remainingQuotaWindows(codex, false).single().description.startsWith("7天剩余 90% · "))
                    assertTrue(remainingQuotaWindows(codex, true).single().description.startsWith("7-day remaining: 90% · Resets in "))
                }
            }
            suspend fun verifyEndpoints(updated: Boolean) {
                verify(repo.load().nodes, updated)
                verify(client.request("/api/v1/nodes").asJsonArray.map { Node.from(it.asJsonObject) }, updated)
            }
            verifyEndpoints(false)
            assertTrue(socket.send(json("type" to "heartbeat", "metrics" to json(), "agent_quotas" to mapOf("codex" to null)).toString()))
            assertEquals("heartbeat", frames.poll(10, TimeUnit.SECONDS))
            verifyEndpoints(true)
        } finally {
            socket.close(1000, null)
            http.dispatcher.executorService.shutdown()
            runCatching { repo.deleteNode(nodeId) }
            client.logout()
        }
    }

    private suspend fun checkDeviceTransfers(client: AuthClient, user: String, local: String) = coroutineScope {
        val api = DeviceApi(client)
        val frames = LinkedBlockingQueue<JsonObject>()
        val oldToken = client.notificationToken()
        val socket = api.nodeSocket(oldToken, object : WebSocketListener() {
            override fun onOpen(ws: WebSocket, response: Response) {
                ws.send(json("type" to "register", "user_id" to user, "node_id" to local,
                    "name" to "Android integration", "engines" to emptyList<String>(),
                    "capabilities" to json("device_type" to "android", "supports_file_transfer" to true,
                        "mcp_capabilities" to emptyList<String>())).toString())
            }
            override fun onMessage(ws: WebSocket, text: String) { frames.offer(JsonParser.parseString(text).asJsonObject) }
        })
        val changes = Channel<WorkspaceEvent>(Channel.UNLIMITED)
        val ready = CompletableDeferred<Unit>()
        val stream = launch {
            WorkspaceNotifications(client, user).subscribe({}, { event ->
                if (event == null) ready.complete(Unit) else changes.trySend(event)
            }, { error("Unexpected SSE revocation during direct transfer") })
        }
        suspend fun changed(id: String, type: String, status: String? = null) = withTimeout(10_000) {
            var event: WorkspaceEvent
            do { event = changes.receive() } while (event.resourceId != id || event.type != type ||
                (status != null && event.payload.str("status") != status))
            event
        }
        try {
            val registration = requireNotNull(frames.poll(10, TimeUnit.SECONDS))
            assertEquals("registered", registration.str("type"))
            assertNotEquals(oldToken, client.renewRejectedToken(oldToken))
            api.renew(local, registration.str("connection_id"))
            withTimeout(10_000) { ready.await() }
            val row = api.create(local, local, "gateway.bin", 4, sha256("data".byteInputStream()))
            assertEquals("connecting", row.status)
            assertEquals(local, row.source_node_id)
            api.signal(row.id, json("type" to "offer", "sdp" to "v=0\r\n"))
            assertEquals("offer", frames.poll(10, TimeUnit.SECONDS)?.obj("signal")?.str("type"))
            socket.send(json("type" to "transfer_signal", "transfer" to json("id" to row.id),
                "signal" to json("type" to "answer", "sdp" to "v=0\r\n")).toString())
            changed(row.id, "transfer.signal")
            assertEquals("answer", api.signals(row.id, 0).single().signal.str("type"))
            assertTrue(api.signals(row.id, 1).isEmpty())
            assertTrue(socket.send(json("type" to "transfer_status", "transfer" to json("id" to row.id,
                "status" to "transferring", "bytes_transferred" to 3)).toString()))
            assertEquals("3", changed(row.id, "transfer.updated", "transferring").payload.str("bytes_transferred"))
            assertEquals(3L, api.get(row.id).bytes_transferred)
            api.fail(row.id, canceled = true)
            changed(row.id, "transfer.updated", "failed")
            assertEquals("failed", api.get(row.id).status)
            assertTrue(api.list(local).none { it.id == row.id && it.active })
        } finally { stream.cancelAndJoin(); socket.close(1000, null); api.close() }
    }

    /** A temporary device protocol fixture, no shell or production VNC is started. */
    private suspend fun checkDeviceSessions(client: AuthClient, user: String, local: String) {
        val api = DeviceApi(client)
        try { api.ticket(local, "terminal"); fail("Android must not advertise terminal") }
        catch (e: ApiFailure) { assertEquals(403, e.status) }
        val desktop = "android-fixture-" + UUID.randomUUID().toString().take(12)
        val http = OkHttpClient()
        val nodeFrames = LinkedBlockingQueue<String>()
        val fixture = runner(workspaceEmail).authorized { token ->
            val url = client.gateway.transport + "/ws/node"
            http.newWebSocket(Request.Builder().url(url).header("Authorization", "Bearer $token").build(), object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    webSocket.send(json("type" to "register", "user_id" to user, "node_id" to desktop,
                        "protocol_version" to 1, "host_protocol" to 1, "native_execution_v1" to true, "client_version" to "1.0.2", "name" to "Android test fixture",
                        "engines" to emptyList<String>(), "detected_engines" to listOf("claude"), "capabilities" to json("device_type" to "desktop",
                            "supports_agents" to true, "supports_file_transfer" to true, "supports_terminal" to true,
                            "supports_remote_desktop" to true, "mcp_capabilities" to emptyList<String>())).toString())
                }
                override fun onMessage(webSocket: WebSocket, text: String) {
                    val frame = JsonParser.parseString(text).asJsonObject
                    nodeFrames.offer(text)
                    when (frame.str("type")) {
                        "terminal_input" -> webSocket.send(json("type" to "terminal_output", "session_id" to frame.str("session_id"), "data" to frame.str("data")).toString())
                        "desktop_open" -> webSocket.send(json("type" to "desktop_output", "session_id" to frame.str("session_id"),
                            "data" to java.util.Base64.getEncoder().encodeToString("RFB 003.008\n".toByteArray())).toString())
                        "desktop_input" -> webSocket.send(json("type" to "desktop_output", "session_id" to frame.str("session_id"), "data" to frame.str("data")).toString())
                    }
                }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { nodeFrames.offer("failure") }
            })
        }
        fun nextNode(kind: String) : com.google.gson.JsonObject {
            repeat(20) {
                val text = nodeFrames.poll(10, TimeUnit.SECONDS) ?: error("Missing node frame $kind")
                require(text != "failure") { "Fixture connection failed" }
                val frame = JsonParser.parseString(text).asJsonObject
                if (frame.str("type") == kind) return frame
            }
            error("Unexpected node frames for $kind")
        }
        try {
            nextNode("registered")
            val repo = Repository(client, "fixture")
            val desktopNode = repo.load().nodes.single { it.node_id == desktop }
            assertTrue(desktopNode.canManageExternalAgents())
            assertTrue(desktopNode.agents.isEmpty())
            assertNull(desktopNode.readyWorkerEngine)
            repo.saveAgent(desktop, NodeAgent(name = "External Claude", engine = "claude"))
            val external = repo.load().nodes.single { it.node_id == desktop }.agents.single { it.engine == "claude" }
            repo.saveAgent(desktop, external.copy(name = "Updated Claude", enabled = false))
            assertFalse(repo.load().nodes.single { it.node_id == desktop }.agents.single { it.engine == "claude" }.enabled)
            repo.deleteAgent(desktop, external)
            val disabled = repo.load().nodes.single { it.node_id == desktop }.agents.single { it.id == external.id }
            assertFalse(disabled.enabled || disabled.ready)
            val member = member(client, "Check node availability")
            val route = client.request("/api/v1/bots/${member.id}/execution-route?node_id=$desktop").asJsonObject
            assertEquals("agent_unavailable", route.str("status"))
            assertTrue(route.str("engine").isEmpty())
            repo.deleteBot(member)
            val wire = LinkedBlockingQueue<ByteArray>()
            val terminalTicket = api.ticket(desktop, "terminal")
            val terminal = api.socket(desktop, "terminal", terminalTicket, object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    webSocket.send(TerminalProtocol.resize(30, 100))
                    webSocket.send(TerminalProtocol.input("fixture input\r"))
                    webSocket.send(TerminalProtocol.input("\u0003"))
                }
                override fun onMessage(webSocket: WebSocket, text: String) {
                    TerminalProtocol.output(JsonParser.parseString(text).asJsonObject)?.let { wire.offer(it) }
                }
            })
            try {
                nextNode("terminal_open")
                val resize = nextNode("terminal_resize")
                assertEquals("30", resize.str("rows"))
                assertEquals("100", resize.str("cols"))
                assertArrayEquals("fixture input\r".toByteArray(), wire.poll(10, TimeUnit.SECONDS))
                assertArrayEquals(byteArrayOf(3), wire.poll(10, TimeUnit.SECONDS))
                terminal.send(TerminalProtocol.close())
                nextNode("terminal_close")
            } finally { terminal.close(1000, null) }
            val rejected = LinkedBlockingQueue<Int>()
            val reuse = api.socket(desktop, "terminal", terminalTicket, object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) { rejected.offer(101); webSocket.close(1000, null) }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { rejected.offer(response?.code ?: -1) }
            })
            try { assertEquals(401, rejected.poll(10, TimeUnit.SECONDS)) } finally { reuse.cancel() }
            val rfb = LinkedBlockingQueue<ByteArray>()
            val desktopSocket = api.socket(desktop, "desktop", api.ticket(desktop, "desktop"), object : WebSocketListener() {
                override fun onMessage(webSocket: WebSocket, bytes: ByteString) { rfb.offer(bytes.toByteArray()) }
            })
            try {
                nextNode("desktop_open")
                val version = "RFB 003.008\n".toByteArray()
                assertArrayEquals(version, rfb.poll(10, TimeUnit.SECONDS))
                assertTrue(desktopSocket.send(version.toByteString()))
                nextNode("desktop_input")
                assertArrayEquals(version, rfb.poll(10, TimeUnit.SECONDS))
            } finally { desktopSocket.close(1000, null) }
        } finally { fixture.close(1000, null); http.dispatcher.executorService.shutdown() }
    }
}
