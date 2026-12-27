package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.yield
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class DeviceToolsTest {
    @Test fun managedLoginResult() {
        assertTrue(loginResult("login_forbidden", false).contains("403"))
        assertEquals(loginResult("login_failed", false), loginResult("legacy fixture", false))
        assertTrue(loginResult("", false).contains("ended"))
    }

    @Test fun loginCloseOrdering() {
        assertEquals("confirming", terminalEnd("open", true, ""))
        assertEquals("confirming", terminalEnd("confirming", true, null))
        assertEquals("failed", terminalEnd("open", true, "failed"))
        assertEquals("failed", terminalEnd("open", true, null))
        assertEquals("failed", terminalEnd("failed", true, ""))
        assertEquals("closed", terminalEnd("open", false, ""))
    }

    @Test fun managedLoginUsesOnlyTrustedChallenges() {
        val link = "https://auth.openai.com/codex/device"
        val buffer = TerminalOutput()
        val prompt = "\u001b[94m$link\u001b[0m\r\n\u001b[94mDEMO-12345\u001b[0m"
        val stream = prompt.chunked(3).joinToString("") { buffer.accept(it.toByteArray()) }
        assertEquals(ManagedLoginChallenge(link, "DEMO-12345"), managedLoginChallenge("codex", stream))
        for (bad in listOf("$link?next=bad", "https://auth.openai.com.evil.invalid/codex/device", "https://auth.openai.com@evil.invalid/codex/device"))
            assertNull(managedLoginChallenge("codex", "$bad\nDEMO-12345"))
        assertNull(managedLoginChallenge("codex", "$link\nDEMO-1"))
        assertNotNull(managedLoginChallenge("claude", "https://claude.ai/oauth/authorize?client_id=test&redirect_uri=fixture"))
        assertEquals("DEMO-1234", managedLoginChallenge("kimi", "https://www.kimi.com/device?user_code=DEMO-1234")?.code)
    }

    private val sid = "a".repeat(32)
    private val signedOut = DeviceTool.preview(DeviceTool.State.LoggedOut)
    private fun node(tools: List<DeviceTool> = listOf(signedOut)) =
        Node("desktop", "Computer", true, emptyList(), "desktop", owned = true, tools = tools)
    private fun login(status: String = "pending", expires: String = "2030-01-01T00:05:00Z") = json(
        "session_id" to sid, "node_id" to "desktop", "tool" to "github", "status" to status, "flow" to "device_code", "expires_at" to expires)
    private fun challenge(row: JsonObject = login()) = row.apply {
        addProperty("auth_url", githubAuthorizationPage); addProperty("user_code", "TEST-1234")
    }

    @Test fun statesAndVisibilityAreIndependentOfAgentSupport() {
        val list = DeviceTool.State.entries.map { DeviceTool.preview(it) }
        val decoded = Node.from(json("node_id" to "desktop", "name" to "PC", "online" to true, "owned" to true,
            "device_type" to "desktop", "supports_agents" to false, "tools" to list))
        assertEquals(DeviceTool.State.entries, decoded.tools.map { it.state })
        assertTrue(decoded.showsDeviceTools)
        assertEquals(listOf(NodeDetailSection.DeviceInfo, NodeDetailSection.Storage, NodeDetailSection.ThirdPartyTools, NodeDetailSection.Secrets), nodeDetailSections(decoded))
        assertTrue(decoded.copy(online = false).showsDeviceTools)
        for (type in listOf("ios", "android", "browser", "future")) assertFalse(decoded.copy(device_type = type).showsDeviceTools)
        assertFalse(decoded.copy(owned = false).showsDeviceTools)
        assertFalse(decoded.copy(ephemeral = true).showsDeviceTools)
        assertTrue(Node.from(json("node_id" to "old")).tools.isEmpty())
        assertTrue(Node.from(json("node_id" to "old", "tools" to emptyList<DeviceTool>())).tools.isEmpty())
        assertTrue(signedOut.canSignIn)
        assertFalse(signedOut.copy(id = "future").canSignIn)
        assertFalse(signedOut.copy(login_flow = "callback_url").canSignIn)
        assertFalse(signedOut.copy(installed = false).canSignIn)
        assertFalse(DeviceTool.preview(DeviceTool.State.LoggedIn).copy(status = "future").canDisconnect)
    }

    @Test fun exactChallengeAndExpiryValidation() {
        assertEquals("TEST-1234", DeviceToolLogin(challenge()).challenge)
        assertFalse(DeviceToolLogin(login()).hasChallenge)
        for (url in listOf("$githubAuthorizationPage?x=1", "$githubAuthorizationPage#x", "https://user@github.com/login/device",
            "https://github.com.evil.test/login/device", "HTTPS://github.com/login/device", "")) {
            assertNull(DeviceToolLogin(challenge().apply { addProperty("auth_url", url) }).challenge)
        }
        for (code in listOf("TEST-1234\n", "test-1234", "TEST1234", "ＴEST-1234", "")) {
            assertNull(DeviceToolLogin(challenge().apply { addProperty("user_code", code) }).challenge)
        }
        val partial = DeviceToolLogin(login().apply { addProperty("user_code", "TEST-1234") })
        assertTrue(partial.hasChallenge); assertNull(partial.challenge)
        assertNull(DeviceToolLogin(challenge(login("completed"))).challenge)
        assertEquals("completed", DeviceToolLogin(login("succeeded")).status)
        assertEquals(Instant.parse("2030-01-01T00:05:00.123Z").toEpochMilli(),
            DeviceToolLogin(login(expires = "2030-01-01T08:05:00.123456+08:00")).expiry)
        assertNull(DeviceToolLogin(login(expires = "not a date")).expiry)
    }

    @Test fun errorCodesAndSegmentEncoding() {
        for (failure in listOf(DeviceToolFailure.Network, DeviceToolFailure.Auth, DeviceToolFailure.RateLimit, DeviceToolFailure.NoCode, DeviceToolFailure.LoginFailed)) {
            assertEquals(failure, DeviceToolLogin(login("failed").apply { addProperty("error_code", failure.code) }).failure)
        }
        for (failure in DeviceToolFailure.entries.filter { it.code != null }) {
            assertEquals(failure, DeviceToolFailure.http(409, "${failure.code}: internal diagnostic"))
            listOf({ zh: String, _: String -> zh }, { _: String, en: String -> en }).forEach { language ->
                assertFalse(failure.message(language).contains("DEVICE_TOOL_"))
            }
        }
        assertEquals(DeviceToolFailure.Forbidden, DeviceToolFailure.http(401, null))
        assertEquals(DeviceToolFailure.Gateway, DeviceToolFailure.from(ApiFailure(404, json("error" to "operation_not_found"))))
        assertEquals(DeviceToolFailure.NotFound, DeviceToolFailure.http(404, "DEVICE_TOOL_NOT_FOUND"))
        assertEquals(DeviceToolFailure.Timeout, DeviceToolFailure.http(504, "private detail"))
        assertEquals(DeviceToolFailure.Retry, DeviceToolFailure.http(400, "private detail"))
        assertEquals("/api/v1/nodes/a%2Fb%3F/tools/c%2Fd/login/start", DeviceToolsRoute.Start("c/d").path("a/b?"))
    }

    @Test fun closingDuringStartCancelsLatePendingAndIgnoresOldOwner() = runBlocking {
        val didStart = CompletableDeferred<Unit>(); val response = CompletableDeferred<JsonObject>()
        val canceled = CompletableDeferred<String>(); var calls = 0
        val fake = object : DeviceToolsClient {
            override suspend fun request(route: DeviceToolsRoute, node: String): JsonObject = when (route) {
                is DeviceToolsRoute.Start -> { calls++; didStart.complete(Unit); response.await() }
                is DeviceToolsRoute.Cancel -> { canceled.complete(route.session); throw ApiFailure(404) }
                else -> error("Unexpected route")
            }
        }
        val c = DeviceToolsController(this, this)
        fun context() = DeviceToolsController.Context("desktop", ::nodeFixture, { fake }, { _, _ -> error("Stale apply") })
        val first = Any(); val second = Any()
        c.attach(first, context()); c.begin(first, signedOut); c.begin(first, signedOut)
        assertEquals(DeviceToolsController.Dialog.Login, c.dialog)
        withTimeout(1_000) { didStart.await() }
        c.detach(first); c.attach(second, context()); c.detach(first)
        response.complete(challenge())
        assertEquals(sid, withTimeout(1_000) { canceled.await() })
        assertSame(second, c.presentation); assertNull(c.code); assertNull(c.dialog); assertEquals(1, calls)
        c.detach()
    }

    private fun nodeFixture() = node()

    @Test fun cloudCurrentCannotReopenAfterSuccessOrCancel() = runBlocking {
        for (cancel in listOf(false, true)) {
            var current = node().copy(device_type = "cloud")
            val reply = CompletableDeferred<JsonObject>()
            val client = object : DeviceToolsClient {
                override suspend fun request(route: DeviceToolsRoute, node: String) =
                    if (route is DeviceToolsRoute.Status && route.session == "current") reply.await() else challenge()
            }
            val c = DeviceToolsController(this, this); val id = Any()
            c.attach(id, DeviceToolsController.Context("desktop", { current }, { client }, { _, _ -> fail() }, { fail() }))
            yield()
            if (cancel) {
                c.begin(id, signedOut); yield()
                assertNotNull(c.code)
                c.close(id)
            } else {
                current = current.copy(tools = listOf(DeviceTool.preview(DeviceTool.State.LoggedIn)))
                c.reconcile()
            }
            reply.complete(challenge()); yield()
            assertNull(c.dialog); assertNull(c.code)
            c.detach()
        }
    }

    @Test fun foregroundRefreshExpiryAndCompletionUseOnlyActiveSession() = runBlocking {
        var now = Instant.parse("2030-01-01T00:00:00Z").toEpochMilli()
        var mono = 0L
        var mode = "pending"
        var count = 0
        var cancelCount = 0
        val finalTools = listOf(DeviceTool.preview(DeviceTool.State.LoggedIn), signedOut.copy(id = "future"))
        var applied: List<DeviceTool>? = null
        var current = node()
        var successes = 0
        val client = object : DeviceToolsClient {
            override suspend fun request(route: DeviceToolsRoute, node: String) = when (route) {
                is DeviceToolsRoute.Start -> challenge(login(expires = "2030-01-01T00:10:00Z"))
                is DeviceToolsRoute.Status -> {
                    assertEquals(sid, route.session); count++
                    if (mode == "completed") login(mode).apply { current = current.copy(online = false); add("tools", gson.toJsonTree(finalTools)) } else challenge()
                }
                is DeviceToolsRoute.Cancel -> { assertEquals(sid, route.session); cancelCount++; login("canceled") }
                else -> error("Unexpected route")
            }
        }
        val c = DeviceToolsController(this, this, { now }, { mono }); val id = Any()
        c.attach(id, DeviceToolsController.Context("desktop", { current }, { client }, { tools, _ -> applied = tools }, { successes++ }))
        c.begin(id, signedOut); yield()
        assertEquals("TEST-1234", c.code)
        c.setForeground(false); assertNull(c.code); assertEquals(0, cancelCount)
        current = current.copy(online = false)
        c.setForeground(true)
        assertEquals(DeviceToolsController.Progress.Reconnecting, c.progress)
        assertNotNull(c.dialog)
        current = node(); c.reconcile()
        assertEquals(DeviceToolsController.Progress.Confirming, c.progress)
        yield(); assertEquals(1, count); assertEquals("TEST-1234", c.code)
        c.setForeground(false)
        // Roll back wall time; the five-minute monotonic ceiling still wins.
        now -= 30_000; mono += 300_001
        c.setForeground(true); yield()
        assertEquals(DeviceToolFailure.Expired, c.failure); assertNull(c.code); assertEquals(1, cancelCount); assertEquals(1, count)
        c.retry(id); yield(); mode = "completed"
        c.setForeground(false); c.setForeground(true); yield()
        assertEquals(1, successes); current = node()
        assertEquals(finalTools, applied); assertNull(c.code); assertNull(c.dialog); assertEquals(1, cancelCount)
        c.begin(id, signedOut); yield()
        assertNotNull(c.dialog)
        c.setForeground(false)
        current = node(finalTools).copy(online = false)
        c.setForeground(true); c.reconcile(); yield()
        assertEquals(2, successes)
        assertNull(c.dialog); assertEquals(1, cancelCount); assertEquals(2, count)
        c.detach()
    }

    @Test fun blankSnapshotsReadOnceAndDisconnectUsesReturnedAccount() = runBlocking {
        var current = node(emptyList()).copy(online = false)
        var reads = 0
        var writes = 0
        val first = DeviceTool.preview(DeviceTool.State.LoggedIn)
        val second = first.copy(account_label = "other-preview")
        val client = object : DeviceToolsClient {
            override suspend fun request(route: DeviceToolsRoute, node: String): JsonObject = when (route) {
                DeviceToolsRoute.ListTools -> { reads++; json("node_id" to node, "tools" to listOf(first)) }
                is DeviceToolsRoute.Disconnect -> { writes++; json("node_id" to node, "tools" to listOf(second)) }
                else -> error("Unexpected route")
            }
        }
        val c = DeviceToolsController(this, this); val id = Any()
        c.attach(id, DeviceToolsController.Context("desktop", { current }, { client }, { tools, _ -> current = current.copy(tools = tools) }))
        c.begin(id, first); yield(); assertEquals(0, reads); assertEquals(0, writes)
        current = current.copy(online = true); c.reconcile(); c.reconcile(); yield()
        assertEquals(1, reads); assertEquals(first, current.tools.single())
        c.begin(id, first); assertEquals(DeviceToolsController.Dialog.Disconnect, c.dialog)
        assertEquals(0, writes)
        c.confirmDisconnect(id); yield()
        assertEquals(1, writes); assertEquals(second, current.tools.single()); assertNull(c.dialog)
        c.detach()
    }

    @Test fun ownerAuthTransportDoesNotFollowRedirectsOrSendRequestBodies() = runBlocking {
        MockWebServer().use { server ->
            server.start()
            val gateway = Gateway(server.url("/").toString().removeSuffix("/"))
            val store = object : SessionStore {
                override fun read() = TokenSession("synthetic", "test@example.test", System.currentTimeMillis() + 600_000,
                    gateway.transport, gateway.clientId)
                override fun write(session: TokenSession) {}
                override fun clear() {}
            }
            val auth = AuthClient(gateway, store)
            assertNotNull(auth.restore())
            val client = auth.deviceToolsClient()
            server.enqueue(MockResponse().setResponseCode(307).setHeader("Location", "/unexpected"))
            val error = runCatching { client.request(DeviceToolsRoute.Start("github"), "desktop") }.exceptionOrNull()
            assertEquals(DeviceToolFailure.Retry, (error as DeviceToolsException).failure)
            val request = server.takeRequest()
            assertEquals("POST", request.method)
            assertEquals("/api/v1/nodes/desktop/tools/github/login/start", request.path)
            assertEquals("Bearer synthetic", request.getHeader("Authorization"))
            assertEquals("no-store", request.getHeader("Cache-Control")); assertEquals(0L, request.body.size)
            assertEquals(1, server.requestCount)
        }
    }
}
