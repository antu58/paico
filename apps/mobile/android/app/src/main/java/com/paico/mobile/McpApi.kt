package com.paico.mobile

import com.google.gson.JsonObject
import java.io.IOException
import java.net.URI
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

internal data class McpServer(
    val id: String, val name: String, val url: String, val enabled: Boolean, val version: Long,
    val header_names: List<String>, val tools_synced_at: String, val tools: List<Tool>
) {
    data class Tool(val name: String, val description: String)
}

private val reserved = setOf("host", "content-length", "content-type", "content-encoding", "transfer-encoding",
    "connection", "keep-alive", "te", "trailer", "upgrade", "expect", "accept", "accept-encoding", "origin",
    "referer", "user-agent", "cookie", "forwarded", "via", "x-real-ip", "idempotency-key", "x-idempotency-key")
private val reservedPrefixes = listOf("proxy-", "mcp-", "sec-", "x-forwarded-", "x-http-method-")
private val headerPattern = Regex("[A-Za-z][A-Za-z0-9-]{0,63}")
private val pathPattern = Regex("(/[A-Za-z0-9._~-]+)*/?")
private fun publicHost(host: String): Boolean {
    if (':' in host) {
        val first = host.substringBefore(':').toIntOrNull(16) ?: return false
        val second = host.substringAfter(':').substringBefore(':').toIntOrNull(16) ?: 0
        return first in 0x2000..0x3fff && first != 0x2002 &&
            !(first == 0x2001 && (second < 512 || second == 0xdb8)) && !(first == 0x3fff && second < 0x1000)
    }
    val parts = host.split('.')
    if (parts.size < 2 || parts.last() in setOf("local", "localhost")) return false
    if (parts.last().any { !it.isDigit() }) return true
    val octets = parts.map { part -> part.toIntOrNull()?.takeIf { it in 0..255 && it.toString() == part } ?: return false }
    if (octets.size != 4) return false
    val (a, b, c) = octets
    return when (a) {
        0, 10, 127, in 224..255 -> false
        100 -> b !in 64..127
        168 -> host != "168.63.129.16"
        169 -> b != 254
        172 -> b !in 16..31
        192 -> b != 168 && !(b == 0 && c in setOf(0, 2)) && !(b == 88 && c == 99)
        198 -> b !in 18..19 && !(b == 51 && c == 100)
        203 -> b != 0 || c != 113
        else -> true
    }
}

// Never resolve a hostname on the phone. The gateway checks all DNS answers.
private fun validMcpUrl(url: String): Boolean {
    if (url.toByteArray().size > 512 || '%' in url) return false
    val uri = runCatching { URI(url) }.getOrNull() ?: return false
    val host = url.toHttpUrlOrNull()?.host?.trimEnd('.') ?: return false
    if (uri.host == null || !publicHost(host)) return false
    return uri.scheme.equals("https", true) && uri.rawUserInfo == null && uri.rawQuery == null &&
        uri.rawFragment == null && (uri.rawAuthority == uri.host || uri.rawAuthority == "${uri.host}:443") &&
        pathPattern.matches(uri.rawPath) && uri.rawPath.split('/').none { it == ".." || it == "." }
}

internal fun mcpBody(original: McpServer?, name: String, url: String, enabled: Boolean,
                     headers: List<Pair<String, String>>?): JsonObject {
    fun requireField(ok: Boolean, code: String) {
        if (!ok) throw ApiFailure(400, json("code" to code))
    }
    requireField(name.isNotBlank() && name.codePointCount(0, name.length) in 1..80 && name.none { it.isISOControl() }, "MCP_INVALID_SERVER")
    val input = JsonObject()
    if (name != original?.name) input.addProperty("name", name)
    if (enabled != original?.enabled) input.addProperty("enabled", enabled)
    if (url != original?.url) {
        requireField(validMcpUrl(url), "MCP_INVALID_URL")
        requireField(original?.header_names.isNullOrEmpty() || headers != null, "MCP_HEADERS_REQUIRED")
        input.addProperty("url", url)
    }
    if (headers != null) {
        val keys = mutableSetOf<String>()
        requireField(headers.size <= 8 && headers.all { (key, value) ->
            val lower = key.lowercase()
            headerPattern.matches(key) && keys.add(lower) && lower !in reserved && reservedPrefixes.none(lower::startsWith) &&
                value.length in 1..4096 && value == value.trim() && value.all { it.code in 32..126 }
        }, "MCP_INVALID_HEADERS")
        val metadata = name + " " + url + " " + keys.joinToString()
        requireField(headers.none { (_, value) ->
            val token = if (value.substringBefore(' ').lowercase() in setOf("basic", "bearer")) value.substringAfter(' ').trim() else value
            token in metadata
        }, "MCP_INVALID_SERVER")
        input.add("headers", gson.toJsonTree(headers.toMap()))
    }
    requireField(input.size() > 0, "MCP_INVALID_SERVER")
    if (original != null) input.addProperty("expected_version", original.version)
    if (input.toString().toByteArray().size > 16 * 1024) throw ApiFailure(413)
    return input
}

internal class McpApi(source: Endpoint) {
    private val endpoint = if (source is AuthClient) source.mcpEndpoint() else source
    private val path = "/api/v1/mcp-servers"
    suspend fun list() = endpoint.request(path).asJsonArray.map { it.asJsonObject.decode<McpServer>() }
    suspend fun save(original: McpServer?, input: JsonObject): McpServer =
        if (original == null) endpoint.request(path, "POST", input).asJsonObject.decode()
        else endpoint.request("$path/${enc(original.id)}", "PATCH", input).asJsonObject.decode()
    suspend fun refresh(id: String) = endpoint.request("$path/${enc(id)}/refresh", "POST").asJsonObject.decode<McpServer>()
    suspend fun delete(id: String) { endpoint.request("$path/${enc(id)}", "DELETE") }
}

internal fun Exception.mcpMessage(t: (String, String) -> String): String {
    val status = (this as? ApiFailure)?.status
    return when ((this as? ApiFailure)?.body?.str("code")) {
        "MCP_INVALID_URL" -> t("请输入公网 HTTPS 地址，不含账号、参数或片段。", "Enter a public HTTPS URL without credentials, query or fragment.")
        "MCP_INVALID_SERVER" -> t("请检查配置，名称需为 1–80 个字符。", "Check the settings and enter a name of 1–80 characters.")
        "MCP_INVALID_HEADERS" -> t("请检查认证头的名称和值，避免重复或保留名称。", "Check header names and values. Avoid duplicate and reserved names.")
        "MCP_HEADERS_REQUIRED" -> t("更改地址后，请全部替换或清空认证头。", "Replace all headers or clear them for the new URL.")
        "MCP_NAME_CONFLICT" -> t("名称已被使用，请换一个。", "This name is taken. Try another.")
        "MCP_UNSAFE_RESPONSE" -> t("响应可能包含敏感信息，请检查服务。", "The response may contain sensitive data. Check the server.")
        else -> when {
            status == 400 -> t("请检查配置后重试。", "Check your settings and try again.")
            status == 401 -> t("请重新登录。", "Sign in again.")
            status == 403 -> t("无权管理此服务。", "You don’t have permission to manage this server.")
            status == 404 -> t("服务已不存在，请重新加载。", "Server no longer exists. Reload the list.")
            status == 409 -> t("服务已更改，请重新加载后核对。", "Server changed. Reload and review the latest settings.")
            status == 413 -> t("配置不能超过 16 KiB。", "Settings must fit within 16 KiB.")
            status == 502 -> t("检测失败，请检查地址和认证后重试。", "Check the URL and authentication, then try again.")
            status == 503 -> t("认证暂不可用，请稍后重试。", "Authentication unavailable. Try again later.")
            this is java.io.InterruptedIOException -> t("请求超时，请重试。", "Request timed out. Try again.")
            this is IOException -> t("请检查网络后重试。", "Check your connection and try again.")
            else -> t("操作失败，请重试。", "Couldn’t complete the request. Try again.")
        }
    }
}
