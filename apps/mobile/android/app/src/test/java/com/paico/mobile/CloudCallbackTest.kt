package com.paico.mobile

import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.time.Instant
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class CloudCallbackTest {
    private val auth = "https://auth.openai.com/oauth/authorize?state=fixture&redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback"
    private val path = "/auth/callback?code=sample&state=fixture"

    private suspend fun request(target: String, host: String = "localhost:1455"): String {
        repeat(60) {
            val socket = runCatching { Socket("127.0.0.1", 1455) }.getOrNull()
            if (socket != null) return socket.use {
                it.soTimeout = 1000
                it.getOutputStream().write("GET $target HTTP/1.1\r\nHost: $host\r\n\r\n".toByteArray())
                it.getInputStream().bufferedReader().readText()
            }
            delay(10)
        }
        error("listener did not start")
    }

    @Test fun chatGPTCallbackIsOneShotAndStateBound() = runBlocking {
        val result = async { awaitCloudCallback(auth, Instant.now().plusSeconds(5)) }
        for (bad in listOf("/wrong$path", path + "x", path + "&code=x", path + "&state=fixture"))
            assertTrue(request(bad).startsWith("HTTP/1.1 400"))
        assertTrue(request(path, "localhost:1456").startsWith("HTTP/1.1 400"))
        val response = request(path)
        assertTrue(response.startsWith("HTTP/1.1 200"))
        assertFalse(response.contains("sample") || response.contains("fixture"))
        assertEquals("http://localhost:1455$path", result.await())
        assertTrue(runCatching { Socket("127.0.0.1", 1455).close() }.isFailure)
    }

    @Test fun cancelExpiryAndPortConflictLeaveManualPath() = runBlocking {
        val end = Instant.now().plusSeconds(5)
        assertNull(awaitCloudCallback(auth.replace("1455", "1456"), end))
        assertNull(awaitCloudCallback(auth + "&state=x", end))
        val result = async { awaitCloudCallback(auth, end) }
        request("/wrong")
        result.cancelAndJoin()
        ServerSocket(1455, 1, InetAddress.getByName("127.0.0.1")).use {
            assertNull(awaitCloudCallback(auth, end))
        }
        assertNull(awaitCloudCallback(auth, Instant.now().plusMillis(50)))
        assertTrue(runCatching { Socket("127.0.0.1", 1455).close() }.isFailure)
    }
}
