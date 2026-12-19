package com.paico.mobile

import java.io.IOException
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URI
import java.net.URLDecoder
import java.time.Duration
import java.time.Instant
import java.util.concurrent.atomic.AtomicReference
import kotlin.coroutines.resume
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

private fun URI.values(key: String) = rawQuery.orEmpty().split('&').filter {
    URLDecoder.decode(it.substringBefore('='), "UTF-8") == key
}.map { URLDecoder.decode(it.substringAfter('=', ""), "UTF-8") }

private class Challenge(val redirect: URI, val state: String?) {
    fun callback(request: String): String? {
        val lines = request.split("\r\n")
        val first = lines.first().split(' ')
        val host = lines.filter { it.startsWith("Host:", ignoreCase = true) }.singleOrNull()?.substringAfter(':')?.trim()
        if (host != redirect.authority || first.size != 3 || first[0] != "GET" || first[2] != "HTTP/1.1") return null
        val path = first[1]
        if (!path.startsWith(redirect.path + "?") || '#' in path) return null
        val raw = redirect.toString() + path.drop(redirect.path.length)
        if (!CloudLoginSession.validCallback(raw)) return null
        val url = URI(raw)
        return raw.takeIf { url.values("state") == listOfNotNull(state) && url.values("error").isEmpty() &&
            !url.values("code").singleOrNull().isNullOrBlank() }
    }
}

private fun challenge(raw: String): Challenge? {
    val url = URI(raw)
    val router = raw.startsWith("https://openrouter.ai/auth?")
    val target = url.values(if (router) "callback_url" else "redirect_uri").singleOrNull() ?: return null
    val redirect = URI(target)
    if (redirect.port !in 1024..65535) return null
    val states = url.values("state")
    if (router) {
        // OpenRouter binds the session with a random UUID in the callback path.
        if (states.isNotEmpty() || !Regex("""http://(localhost|127\.0\.0\.1):\d{4,5}/oauth/callback/[a-f0-9-]{36}""").matches(target)) return null
    } else {
        if (states.singleOrNull().isNullOrEmpty()) return null
        when {
            raw.startsWith("https://auth.openai.com/oauth/authorize?") -> if (target != "http://localhost:1455/auth/callback") return null
            raw.startsWith("https://claude.ai/oauth/authorize?") -> if (target != "http://localhost:${redirect.port}/callback") return null
            else -> return null
        }
    }
    return Challenge(redirect, states.singleOrNull())
}

private fun Socket.receive(auth: Challenge): String? {
    soTimeout = 3000
    val input = getInputStream().buffered()
    val bytes = ByteArray(16384)
    var end = 0
    while (end < bytes.size) {
        val byte = input.read()
        if (byte == -1) return null
        bytes[end++] = byte.toByte()
        if (end < 4 || byte != 10 || bytes[end-2] != 13.toByte() || bytes[end-3] != 10.toByte() || bytes[end-4] != 13.toByte()) continue
        val value = runCatching { auth.callback(String(bytes, 0, end, Charsets.US_ASCII)) }.getOrNull()
        val status = if (value != null) "200 OK" else "400 Bad Request"
        val text = if (value != null) "请返回派派协作。 Return to PaiCo." else "Invalid callback"
        val reply = "HTTP/1.1 $status\r\nContent-Type: text/plain; charset=utf-8\r\nCache-Control: no-store\r\n" +
            "Referrer-Policy: no-referrer\r\nConnection: close\r\n\r\n$text"
        runCatching { getOutputStream().write(reply.toByteArray()) }
        return value
    }
    return null
}

internal suspend fun awaitCloudCallback(url: String, expires: Instant): String? {
    val auth = runCatching { challenge(url) }.getOrNull() ?: return null
    val timeout = Duration.between(Instant.now(), expires).toMillis().coerceAtMost(300_000)
    return withTimeoutOrNull(timeout) {
        withContext(Dispatchers.IO) {
            suspendCancellableCoroutine { continuation ->
                val result = try {
                    ServerSocket().use { server ->
                        val active = AtomicReference<Socket>()
                        continuation.invokeOnCancellation {
                            server.close()
                            active.get()?.close()
                        }
                        server.bind(InetSocketAddress(InetAddress.getByName("127.0.0.1"), auth.redirect.port))
                        var value: String? = null
                        while (continuation.isActive && value == null) {
                            server.accept().use { client ->
                                active.set(client)
                                try { if (continuation.isActive) value = client.receive(auth) } catch (_: IOException) { /* Browser preconnect. */ }
                            }
                        }
                        value
                    }
                } catch (_: IOException) { null } // Port in use: leave manual submission available.
                continuation.resume(result)
            }
        }
    }
}
