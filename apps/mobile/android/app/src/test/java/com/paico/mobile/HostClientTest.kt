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
}
