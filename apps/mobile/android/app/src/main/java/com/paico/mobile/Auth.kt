package com.paico.mobile

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import com.google.gson.Gson
import com.google.gson.GsonBuilder
import com.google.gson.JsonElement
import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.delay
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.suspendCancellableCoroutine
import okhttp3.Call
import okhttp3.Callback
import okhttp3.Response
import java.io.IOException
import java.io.InputStream
import kotlinx.coroutines.ensureActive
import kotlin.coroutines.resumeWithException
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.MultipartBody
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.RequestBody.Companion.toRequestBody
import java.util.concurrent.TimeUnit
import java.net.URI
import java.net.URLEncoder
import java.security.KeyStore
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.Base64
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal val gson: Gson = GsonBuilder().serializeNulls().create()
internal fun json(vararg fields: Pair<String, Any?>): JsonObject = gson.toJsonTree(fields.toMap()).asJsonObject
internal fun JsonObject.str(key: String, fallback: String = ""): String =
    get(key)?.takeUnless { it.isJsonNull }?.takeIf { it.isJsonPrimitive }?.asString ?: fallback
internal fun JsonObject.rows(key: String): List<JsonObject> =
    get(key)?.takeIf { it.isJsonArray }?.asJsonArray?.map { it.asJsonObject }.orEmpty()
private fun String.paiMutation(method: String) = method == "POST" && this == "/api/v1/bots" ||
    (method == "POST" && endsWith("/retry-setup") || method == "DELETE") &&
        matches(Regex("/api/v1/bots/[a-f0-9]{32}(?:/retry-setup)?"))
private fun String.nodeMaintenance() = startsWith("/api/v1/nodes/") &&
    (endsWith("/reset-credits") || endsWith("/reset-credits/consume") || endsWith("/update"))

internal fun enc(value: String) = URLEncoder.encode(value, "UTF-8").replace("+", "%20")
internal fun form(fields: Map<String, String>) = fields.entries.joinToString("&") { enc(it.key) + "=" + enc(it.value) }
internal fun pkceChallenge(verifier: String): String = Base64.getUrlEncoder().withoutPadding()
    .encodeToString(MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray(Charsets.US_ASCII)))
private fun random(size: Int) = Base64.getUrlEncoder().withoutPadding().encodeToString(ByteArray(size).also { SecureRandom().nextBytes(it) })

data class Gateway(val base: String = DEFAULT, val clientId: String = DEFAULT_CLIENT_ID) {
    init { require(clientId.isNotBlank()) { "Invalid OIDC client ID" } }
    val transport: String = base.trim().trimEnd('/').also {
        val uri = URI(it)
        require(uri.scheme in listOf("http", "https") && uri.host != null &&
            uri.rawUserInfo == null && uri.rawQuery == null && uri.rawFragment == null &&
            (uri.path.isNullOrEmpty() || uri.path == "/")) { "Invalid gateway origin" }
    }
    // Local gateway registers 127.0.0.1 as its OIDC issuer and virtual host.
    // Android Emulator's 10.0.2.2 is only a transport alias for that same origin.
    val canonical: String = if (URI(transport).host == "10.0.2.2") transport.replace("://10.0.2.2", "://127.0.0.1") else transport
    val redirect: String get() = "$canonical/skiff/callback"
    val resource: String get() = "$canonical/api/skiff"
    val hostHeader: String? get() = if (transport != canonical) URI(canonical).rawAuthority else null
    companion object {
        const val DEFAULT = BuildConfig.DEFAULT_GATEWAY_ORIGIN
        const val DEFAULT_CLIENT_ID = "skiff-client"
    }
}

data class LoginChallenge(val identifier: String, val verifier: String, val state: String, val nonce: String, val id: String = "") {
    fun parameters(gateway: Gateway) = mapOf(
        "client_id" to gateway.clientId, "response_type" to "code", "redirect_uri" to gateway.redirect,
        "scope" to "openid profile skiff.access", "resource" to gateway.resource,
        "state" to state, "nonce" to nonce, "code_challenge" to pkceChallenge(verifier), "code_challenge_method" to "S256"
    )
    fun authorizationCode(reply: JsonObject, gateway: Gateway): String {
        val params = reply.obj("response_parameters") ?: reply
        if (reply.str("redirect_uri") != gateway.redirect || params.str("state") != state) throw AuthFailure()
        return params.str("code").takeIf { it.isNotBlank() } ?: throw AuthFailure()
    }
    companion object {
        fun create(identifier: String) = LoginChallenge(identifier.trim().lowercase(), random(64), random(24), random(24))
    }
}

data class TokenSession(val token: String, val email: String, val expiresAt: Long, val origin: String, val clientId: String,
                        val refresh: String = "", val refreshExpiresAt: Long = 0L, val cancellingSeat: String? = null) {
    fun matches(gateway: Gateway) = origin == gateway.transport && clientId == gateway.clientId
    fun valid(now: Long = System.currentTimeMillis()) = token.orEmpty().isNotBlank() && expiresAt > now
    fun canRefresh(now: Long = System.currentTimeMillis()) = refresh.orEmpty().isNotBlank() &&
        (refreshExpiresAt == 0L || refreshExpiresAt > now)
    fun needsRefresh(now: Long = System.currentTimeMillis()) = canRefresh(now) && expiresAt - now <= 120_000
    companion object {
        fun from(reply: JsonObject, email: String, gateway: Gateway, now: Long = System.currentTimeMillis()): TokenSession {
            val token = reply.str("access_token")
            val expiry = reply.str("expires_in", "900").toLongOrNull() ?: 0L
            if (token.isBlank() || expiry <= 0) throw AuthFailure()
            val refreshExpiry = reply.str("refresh_expires_in").toLongOrNull()?.let { now + it * 1000 }
                ?: now + 30L * 24 * 60 * 60 * 1000
            return TokenSession(token, email, now + expiry * 1000, gateway.transport, gateway.clientId,
                reply.str("refresh_token"), refreshExpiry)
        }
    }
}
class AuthFailure : Exception()
open class ApiFailure(val status: Int, val body: JsonObject = JsonObject(),
                      val retryAfter: Int = 0, val path: String = "") : Exception("HTTP $status")
class SessionExpired : ApiFailure(401)
interface SessionStore {
    fun read(): TokenSession?
    fun write(session: TokenSession)
    fun clear()
}

/** AndroidKeyStore + AES/GCM + AtomicFile pattern. No backup, no plaintext token. */
class SecureSession internal constructor(storage: AppStorage) : SessionStore {
    constructor(context: Context) : this(AppStorage.current(context))
    private val file = AtomicFile(storage.sessionFile)
    private val alias = storage.sessionAlias
    private fun key(): SecretKey {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (store.getKey(alias, null) as? SecretKey)?.let { return it }
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").run {
            init(KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setRandomizedEncryptionRequired(true).build())
            generateKey()
        }
    }
    override fun read(): TokenSession? {
        if (!file.baseFile.exists()) return null
        return try {
            val bytes = file.readFully()
            require(bytes.size > 12)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, bytes.copyOfRange(0, 12)))
            gson.fromJson(String(cipher.doFinal(bytes.copyOfRange(12, bytes.size)), Charsets.UTF_8), TokenSession::class.java)
        } catch (_: Exception) { clear(); null }
    }
    override fun write(session: TokenSession) {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val bytes = cipher.iv + cipher.doFinal(gson.toJson(session).toByteArray())
        val stream = file.startWrite()
        try { stream.write(bytes); file.finishWrite(stream) }
        catch (e: Exception) { file.failWrite(stream); throw e }
    }
    override fun clear() { file.delete() }
}

internal fun suppressMobileError(failure: Throwable, foreground: Boolean, automatic: Boolean = false) =
    failure is kotlinx.coroutines.CancellationException ||
        (!foreground || automatic) && failure is IOException

// Only idempotent reads owned by the visible page. Cancellation stops backoff.
internal suspend fun <T> recoverMobileRead(read: suspend () -> T): T {
    var wait = 1000L
    while (true) {
        try {
            return read()
        } catch (e: Exception) {
            if (e !is IOException && !(e is ApiFailure && (e.status in 500..599 || e.status == 408 || e.status == 429))) throw e
        }
        kotlinx.coroutines.delay(wait)
        wait = minOf(30000L, wait * 2)
    }
}

/** Replay only reads, never a mutation whose first response might have been lost. */
internal suspend fun <T> retryMobileRead(
    method: String, sessionRead: Boolean, foreground: () -> Boolean, request: suspend () -> T
): T {
    val idempotent = method == "GET" || method == "POST" && sessionRead
    try {
        return request()
    } catch (e: IOException) {
        val disconnected = generateSequence<Throwable>(e) { it.cause }.take(5).any {
            it is java.io.EOFException || it is java.net.SocketException ||
                it.message?.let { msg ->
                    msg.contains("connection reset", ignoreCase = true) ||
                        msg.contains("unexpected end of stream", ignoreCase = true)
                } == true
        }
        if (!idempotent || !disconnected || !foreground()) throw e
        kotlinx.coroutines.delay(250)
        if (!foreground()) throw e
        kotlinx.coroutines.currentCoroutineContext().ensureActive()
        return request()
    }
}

data class HttpReply(val value: JsonElement, val status: Int = 200)
fun interface Transport {
    suspend fun send(path: String, method: String, body: String?, headers: Map<String, String>): HttpReply
}
class HttpTransport(private val gateway: Gateway) : Transport {
    private val http = OkHttpClient.Builder().followRedirects(false).followSslRedirects(false)
        .retryOnConnectionFailure(false).connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS).build()
    private val toolsHttp = http.newBuilder().callTimeout(25, TimeUnit.SECONDS).build()
    private val noReplayHttp = http.newBuilder().addNetworkInterceptor { chain ->
        // OkHttp follows 503 + Retry-After: 0 even for bodyless DELETE with connection retries off.
        val response = chain.proceed(chain.request())
        if (response.code == 503 && response.header("Retry-After")?.toIntOrNull() == 0)
            response.newBuilder().removeHeader("Retry-After").build()
        else response
    }.build()

    private val chatHttp = noReplayHttp.newBuilder().callTimeout(15, TimeUnit.SECONDS).build()

    override suspend fun send(path: String, method: String, body: String?, headers: Map<String, String>): HttpReply =
        suspendCancellableCoroutine { continuation ->
            require(path.startsWith("/") && !path.startsWith("//"))
            val contentType = headers.entries.firstOrNull { it.key.equals("Content-Type", true) }?.value?.toMediaTypeOrNull()
            val nodeSecrets = path.matches(Regex("/api/v1/nodes/[^/]+/secrets(?:/[^/]+)?"))
            val payload = when {
                // OkHttp may replay a 503 with Retry-After: 0 even when connection retries are off.
                body != null && (nodeSecrets || path.endsWith("/chat") || path.endsWith("/workspace-action") || path.startsWith("/api/v1/message-resources/")) -> object : okhttp3.RequestBody() {
                    override fun contentType() = contentType
                    override fun contentLength() = body.toByteArray().size.toLong()
                    override fun writeTo(sink: okio.BufferedSink) { sink.writeUtf8(body) }
                    override fun isOneShot() = true
                }
                body != null -> body.toRequestBody(contentType)
                method in setOf("POST", "PUT", "PATCH") -> ByteArray(0).toRequestBody(contentType)
                else -> null
            }
            val request = Request.Builder().url(gateway.transport + AppEdition.route(path)).header("Accept", "application/json").apply {
                gateway.hostHeader?.let { header("Host", it) }
                headers.forEach { (key, value) -> header(key, value) }
            }.method(method, payload).build()
            val toolRequest = path.matches(Regex("/api/v1/nodes/[^/]+/tools(?:/.*)?"))
            val client = when {
                method == "POST" && (path == "/login" || path == "/login/activate" ||
                    path.substringBefore('?') == "/identity-api/api/me/invite-code" ||
                    path.startsWith("/oauth2/providers/")) -> noReplayHttp
                nodeSecrets || path.endsWith("/topic-split") || path.endsWith("/topics") || path.paiMutation(method) || path.nodeMaintenance() || path.endsWith("/title/generate") ||
                    method == "PATCH" && headers["Cache-Control"] == "no-store" -> noReplayHttp
                method in setOf("POST", "PATCH", "DELETE") &&
                    (path == "/api/v1/mcp-servers" || path.startsWith("/api/v1/mcp-servers/")) -> noReplayHttp
                path == SEAT_PATH || path.startsWith("$SEAT_PATH/") ||
                    seatSubscriptionRequests.permitsSubscription(path, method) -> noReplayHttp
                toolRequest -> toolsHttp
                path.endsWith("/chat") -> chatHttp
                else -> http
            }
            val call = client.newCall(request)
            // A stale workspace read must release its snapshot mutex on foreground
            // reconnect, rather than waiting out a blocking socket/read timeout.
            continuation.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) {
                    if (continuation.isActive) continuation.resumeWithException(e)
                }
                override fun onResponse(call: Call, response: Response) {
                    val result = runCatching {
                        response.use {
                            if (it.isSuccessful && path.startsWith("/api/v1/message-resources/") && path.substringBefore('?').endsWith("/canvas")) {
                                require(it.code == 200)
                                val source = requireNotNull(it.body).source()
                                require(!source.request(6L * 1024 * 1024 + 1))
                                val data = canvasEnvelope(source.readByteArray().decodeToString(throwOnInvalidSequence = true))
                                if (method == "GET") data.boundCanvasTimes(it.headers.values("Date").singleOrNull(),
                                    it.sentRequestAtMillis, it.receivedResponseAtMillis)
                                return@use HttpReply(data)
                            }
                            val raw = it.body?.string().orEmpty()
                            val value = if (raw.isBlank()) JsonObject() else runCatching { JsonParser.parseString(raw) }.getOrDefault(JsonObject())
                            if (!it.isSuccessful) {
                                if (it.code == 426) throw ApiFailure(426)
                                if (it.code == 423 && value.isJsonObject && value.asJsonObject.seatRequired())
                                    throw ApiFailure(423, json("code" to "seat_pending"))
                                if (nodeSecrets) {
                                    val code = if (value.isJsonObject) value.asJsonObject.str("code") else ""
                                    throw ApiFailure(it.code, if (code == "node_offline" || code == "secret_exists") json("code" to code) else JsonObject())
                                }
                                if (toolRequest && it.code != 401) {
                                    val error = value.takeIf { json -> json.isJsonObject }?.asJsonObject
                                    val code = listOf("code", "error").firstNotNullOfOrNull { field ->
                                        error?.get(field)?.takeIf { item -> item.isJsonPrimitive && item.asJsonPrimitive.isString }?.asString
                                    }
                                    throw DeviceToolsException(DeviceToolFailure.http(it.code, code))
                                }
                                if (toolRequest) throw ApiFailure(it.code)
                                val retryAfter = it.header("Retry-After")?.trim()?.toIntOrNull()?.coerceAtLeast(0) ?: 0
                                throw ApiFailure(it.code, if (value.isJsonObject) value.asJsonObject else JsonObject(), retryAfter, path)
                            }
                            HttpReply(value, it.code)
                        }
                    }
                    if (continuation.isActive) continuation.resumeWith(result)
                }
            })
        }
}

interface Endpoint {
    suspend fun request(path: String, method: String = "GET", body: JsonObject? = null): JsonElement
    suspend fun uploadAttachment(botId: String, sessionId: String, hostId: String, filename: String, mimeType: String, bytes: ByteArray,
                                 clientUploadId: String = java.util.UUID.randomUUID().toString()): JsonObject =
        throw UnsupportedOperationException("Attachment upload unavailable")
    suspend fun attachmentContent(path: String): ByteArray =
        throw UnsupportedOperationException("Attachment content unavailable")
    suspend fun attachmentRange(path: String, size: Long, range: LongRange): ByteArray =
        throw UnsupportedOperationException("Attachment ranges unavailable")
    suspend fun uploadUserAvatar(bytes: ByteArray, mimeType: String, filename: String = "avatar.png"): JsonObject =
        throw UnsupportedOperationException("User avatar upload unavailable")
    suspend fun userAvatarContent(path: String): ByteArray =
        throw UnsupportedOperationException("User avatar content unavailable")
}

class AuthClient(val gateway: Gateway, private val store: SessionStore, transport: Transport = HttpTransport(gateway),
                 private val tablet: Boolean = false, internal val acceptLanguage: () -> String = { java.util.Locale.getDefault().toLanguageTag() }) : Endpoint {
    internal val upgradeRequired = androidx.compose.runtime.mutableStateOf(false)
    internal val publicTransport = transport.withUpgradeGate { upgradeRequired.value = true }
    @Volatile internal var onSeatRequired: (() -> Unit)? = null
    @Volatile internal var restricted = false
    @Volatile internal var pendingSeat: SeatLogin? = null

    private fun pendingRequest(path: String, method: String) =
        path == "/api/me" && method == "GET" ||
            pendingSeat?.pending == true && seatSubscriptionRequests.permitsSubscription(path, method)

    private val clientHeaders = buildMap {
        put("X-Skiff-Client", "android")
        if (tablet) put("X-Skiff-Device-Kind", "tablet")
    }

    internal fun seatRequired(e: ApiFailure): Boolean {
        if (e.status != 423 || !e.body.seatRequired()) return false
        if (!restricted) onSeatRequired?.invoke()
        return true
    }

    private val http = Transport { path, method, body, headers ->
        val owner = ownerGeneration
        if (restricted && !pendingRequest(path, method) && "$method $path" !in setOf(
            "POST /api/logout", "POST /oauth2/token", "GET $SEAT_PATH", "POST $SEAT_PATH/swap",
            "POST $SEAT_PATH/cancel", "POST $SEAT_PATH/logout"
        )) throw CancellationException("Waiting for a seat")
        try {
            val reply = publicTransport.send(path, method, body, headers + clientHeaders + ("Accept-Language" to acceptLanguage()))
            if (path == "/api/me" && onSeatRequired != null && !restricted && reply.value.isJsonObject && reply.value.asJsonObject.obj("seat")?.str("status") == "pending")
                throw ApiFailure(423, json("code" to "seat_pending"))
            reply
        } catch (e: ApiFailure) {
            if (owner == ownerGeneration && path.startsWith("/api/") && path != "/api/logout" && !path.startsWith(SEAT_PATH)) seatRequired(e)
            throw e
        }
    }
    private val attachmentHttp = OkHttpClient.Builder().followRedirects(false).followSslRedirects(false)
        .connectTimeout(15, TimeUnit.SECONDS).readTimeout(60, TimeUnit.SECONDS).writeTimeout(60, TimeUnit.SECONDS).build()
    private val mutex = Mutex()
    private var challenge by mutableStateOf<LoginChallenge?>(null)
    internal val challengeIdentifier get() = challenge?.identifier.orEmpty()
    private class Invite(val pending: LoginChallenge, val ticket: String, val expiresAt: Long)
    private var invite by mutableStateOf<Invite?>(null)
    internal val inviteExpiresAt get() = invite?.expiresAt
    private var session: TokenSession? = null
    @Volatile internal var ownerGeneration = 0L
        private set
    private var accountBearer: Pair<String, Long>? = null
    private val updates = MutableStateFlow<TokenSession?>(null)
    internal val sessions = updates.asStateFlow()
    internal val expired get() = updates.value == null

    private fun headers() = buildMap {
        put("Content-Type", "application/json")
        put("Origin", gateway.canonical)
    }
    internal fun cancelLogin() {
        challenge = null
        invite = null
    }
    internal suspend fun loginOptions(): List<LoginProvider> {
        val params = mapOf("client_id" to gateway.clientId, "redirect_uri" to gateway.redirect, "scope" to "openid profile skiff.access")
        val value = http.send("/oauth2/login-options?" + form(params), "GET", null, emptyMap()).value.asJsonObject
        return value.rows("login_options").mapNotNull {
            val id = it.str("provider_id")
            val type = it.str("type")
            if (id.matches(loginProviderId) && type in setOf("self", "google", "apple")) LoginProvider(id, type) else null
        }
    }
    internal suspend fun browserLoginUrl(provider: String, prefill: String): String = mutex.withLock {
        require(provider.matches(loginProviderId))
        cancelLogin()
        val pending = LoginChallenge.create("").let { it.copy(state = "paico-android." + it.state) }
        challenge = pending
        // Build a same-origin URL locally. Never open an arbitrary URL from login options.
        val params = pending.parameters(gateway).toMutableMap()
        params["identity_provider"] = provider
        if (prefill.isNotBlank()) params["invite"] = normalizeInvite(prefill)
        gateway.canonical + "/oauth2/authorize?" + form(params)
    }
    internal fun awaitsBrowserState(state: String) = challenge?.let { it.id.isEmpty() && it.state == state } == true
    internal suspend fun finishBrowserLogin(link: LoginLink): TokenSession? = mutex.withLock {
        val pending = challenge?.takeIf { awaitsBrowserState(link.state) } ?: return@withLock null
        challenge = null
        if (link.code.isBlank()) return@withLock null
        exchange(pending, link.code)
    }
    internal suspend fun loginWithIdToken(provider: String, credential: suspend (String) -> String): TokenSession? = mutex.withLock {
        require(provider.matches(loginProviderId))
        cancelLogin()
        val pending = LoginChallenge.create("")
        val path = "/oauth2/providers/$provider/id-token"
        // The form endpoint accepts the original resource as well as the PKCE parameters.
        val transaction = http.send("$path/transactions", "POST", form(pending.parameters(gateway)),
            mapOf("Content-Type" to "application/x-www-form-urlencoded")).also {
                if (it.status != 201) throw AuthFailure()
            }.value.asJsonObject
        val id = transaction.str("transaction_id").ifBlank { throw AuthFailure() }
        val nonce = transaction.str("nonce").ifBlank { throw AuthFailure() }
        val input = json("transaction_id" to id, "id_token" to credential(nonce).ifBlank { throw AuthFailure() })
        verifiedLogin(pending, http.send(path, "POST", input.toString(), headers()))
    }
    suspend fun sendCode(identifier: String) = mutex.withLock {
        cancelLogin()
        val pending = LoginChallenge.create(identifier)
        val params = pending.parameters(gateway) + ("identity_provider" to "self")
        val auth = http.send("/oauth2/authorize?" + form(params), "GET", null, emptyMap())
        val id = auth.value.asJsonObject.str("login_challenge").takeIf { it.isNotBlank() } ?: throw AuthFailure()
        http.send("/login/codes", "POST", json("identifier" to pending.identifier, "login_challenge" to id).toString(), headers())
        challenge = pending.copy(id = id)
    }
    suspend fun login(identifier: String, code: String): TokenSession? = mutex.withLock {
        val pending = challenge ?: throw AuthFailure()
        if (pending.id.isEmpty() || pending.identifier != identifier.trim().lowercase()) throw AuthFailure()
        val reply = http.send("/login", "POST", json("identifier" to pending.identifier,
            "login_challenge" to pending.id, "verification_code" to code).toString(), headers())
        challenge = null
        verifiedLogin(pending, reply)
    }
    private suspend fun verifiedLogin(pending: LoginChallenge, reply: HttpReply): TokenSession? {
        val payload = reply.value.asJsonObject
        if (reply.status == 202) {
            val ticket = payload.str("pending_invite_ticket")
            val ttl = payload.str("expires_in", "600").toIntOrNull() ?: throw AuthFailure()
            if (payload.str("status") != "invite_required" || ticket.isBlank() || ticket.length > 128 || ttl !in 1..600) throw AuthFailure()
            invite = Invite(pending, ticket, System.currentTimeMillis() + ttl * 1000L)
            return null
        }
        if (reply.status != 200) throw AuthFailure()
        return exchange(pending, pending.authorizationCode(payload, gateway))
    }
    internal suspend fun activateInvite(code: String): TokenSession = mutex.withLock {
        val current = invite ?: throw AuthFailure()
        val path = "/login/activate"
        val body = json("pending_invite_ticket" to current.ticket, "invite_code" to normalizeInvite(code))
        val reply = try {
            if (System.currentTimeMillis() >= current.expiresAt)
                throw ApiFailure(400, json("error" to "invalid_invite_ticket"), path = path)
            http.send(path, "POST", body.toString(), headers())
        } catch (e: ApiFailure) {
            if (e.body.str("error") in setOf("invalid_invite_ticket", "registration_mode_changed")) invite = null
            throw e
        }
        if (invite !== current) throw CancellationException()
        invite = null
        if (reply.status != 200) throw AuthFailure()
        exchange(current.pending, current.pending.authorizationCode(reply.value.asJsonObject, gateway))
    }
    private suspend fun exchange(pending: LoginChallenge, authorization: String): TokenSession {
        val tokens = token(mapOf("grant_type" to "authorization_code", "client_id" to gateway.clientId,
            "code" to authorization, "redirect_uri" to gateway.redirect, "code_verifier" to pending.verifier,
            "resource" to gateway.resource))
        val next = TokenSession.from(tokens, pending.identifier, gateway)
        ownerGeneration++
        restricted = false
        persist(next)
        accountBearer = null
        return next
    }
    private suspend fun token(fields: Map<String, String>): JsonObject =
        http.send("/oauth2/token", "POST", form(fields), mapOf("Content-Type" to "application/x-www-form-urlencoded")).value.asJsonObject
    private suspend fun persist(next: TokenSession) {
        withContext(NonCancellable) {
            withContext(Dispatchers.IO) { store.write(next) }
            session = next
            updates.value = next
        }
    }
    suspend fun restore(): TokenSession? = mutex.withLock {
        val previous = session ?: withContext(Dispatchers.IO) { store.read() } ?: return@withLock null
        if (!previous.matches(gateway)) { forget(); return@withLock null }
        session = previous
        updates.value = previous
        if (previous.valid() && !previous.needsRefresh()) previous
        else if (previous.canRefresh()) {
            try { refresh(previous) }
            catch (e: SessionExpired) { null }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { if (previous.valid()) previous else throw e }
        } else { forget(); null }
    }
    private suspend fun forget() {
        ownerGeneration++
        restricted = false
        session = null; cancelLogin(); accountBearer = null
        updates.value = null
        withContext(NonCancellable + Dispatchers.IO) { store.clear() }
    }
    suspend fun clearSession() = mutex.withLock { forget() }
    internal suspend fun clearSeatSession(owner: Long) = mutex.withLock {
        if (owner == ownerGeneration) forget()
        session == null
    }
    internal suspend fun markSeatCancellation(owner: Long, attempt: String) = mutex.withLock {
        if (owner != ownerGeneration) throw CancellationException()
        val current = session ?: throw SessionExpired()
        if (current.cancellingSeat == null) persist(current.copy(cancellingSeat = attempt))
        else check(current.cancellingSeat == attempt)
    }
    internal suspend fun seatRequest(owner: Long, suffix: String = "", body: JsonObject? = null): JsonObject {
        val token = active(owner = owner).token
        val response = http.send(SEAT_PATH + suffix, if (body == null) "GET" else "POST", body?.toString(),
            mapOf("Authorization" to "Bearer $token", "Content-Type" to "application/json", "Cache-Control" to "no-store"))
        if (owner != ownerGeneration) throw CancellationException()
        if (suffix == "/cancel" || suffix == "/logout") {
            check(response.status == 204)
            return JsonObject()
        }
        check(response.status == 200)
        return response.value.asJsonObject
    }

    internal suspend fun seatFrames(owner: Long) = attachmentHttp.frames(
        attachmentRequest("$SEAT_PATH/stream", active(owner = owner).token)
            .header("Accept", "text/event-stream").header("Cache-Control", "no-store").build()
    )
    suspend fun logout(owner: Long? = null) = mutex.withLock {
        if (owner != null && owner != ownerGeneration) return@withLock
        val prior = session ?: withContext(Dispatchers.IO) { store.read() }
        try {
            if (prior?.matches(gateway) == true) {
                suspend fun revoke(access: String) = http.send("/api/logout", "POST", null,
                    mapOf("Authorization" to "Bearer $access", "Origin" to gateway.canonical))
                try { revoke(prior.token) }
                catch (e: ApiFailure) {
                    if (e.status == 401 && prior.canRefresh()) revoke(refresh(prior).token) else throw e
                }
            }
        } catch (e: CancellationException) { throw e }
        catch (_: Exception) { /* Local sign-out is unconditional. */ }
        finally { forget() }
    }
    private suspend fun refresh(previous: TokenSession): TokenSession {
        if (!previous.canRefresh()) { forget(); throw SessionExpired() }
        try {
            return withContext(NonCancellable) {
                val reply = token(mapOf("grant_type" to "refresh_token", "client_id" to gateway.clientId,
                    "refresh_token" to previous.refresh, "resource" to gateway.resource))
                val next = TokenSession.from(reply, previous.email, gateway)
                next.copy(refresh = next.refresh.ifBlank { previous.refresh }, cancellingSeat = previous.cancellingSeat,
                    refreshExpiresAt = if (next.refresh.isBlank() && !reply.has("refresh_expires_in")) previous.refreshExpiresAt else next.refreshExpiresAt)
                    .also { persist(it) }
            }
        } catch (e: ApiFailure) {
            if (e.body.str("error") in setOf("invalid_grant", "invalid_token")) {
                forget(); throw SessionExpired()
            }
            throw e
        }
    }
    // A rotating refresh token belongs to the login, not to either resource.
    // Keep the entire exchange and atomic write inside the same mutex as business refresh.
    private suspend fun accountToken(owner: Long, rejected: String? = null): String = mutex.withLock {
        if (owner != ownerGeneration) throw CancellationException("Account changed")
        val current = session ?: throw SessionExpired()
        accountBearer?.let { (token, expires) ->
            if (token != rejected && expires > System.currentTimeMillis() + 30_000) return@withLock token
        }
        if (!current.canRefresh()) throw ApiFailure(400, json("error" to "account_session_unavailable"))
        try {
            withContext(NonCancellable) {
                val fields = mapOf("grant_type" to "refresh_token", "client_id" to gateway.clientId,
                    "refresh_token" to current.refresh, "resource" to gateway.canonical + "/api/me",
                    "scope" to "account:read account:write")
                val reply = try {
                    http.send("/identity-api/oauth2/token", "POST", form(fields),
                        mapOf("Content-Type" to "application/x-www-form-urlencoded")).value.asJsonObject
                } catch (e: ApiFailure) {
                    if (e.status != 404) throw e
                    token(fields)
                }
                val next = TokenSession.from(reply, current.email, gateway)
                persist(current.copy(refresh = next.refresh.ifBlank { current.refresh },
                    refreshExpiresAt = if (reply.has("refresh_expires_in")) next.refreshExpiresAt else current.refreshExpiresAt))
                accountBearer = next.token to next.expiresAt
                next.token
            }
        } catch (e: ApiFailure) {
            if (e.body.str("error") in setOf("invalid_grant", "invalid_token")) {
                forget(); throw SessionExpired()
            }
            throw e
        }
    }
    internal suspend fun accountRequest(path: String, method: String, body: JsonObject?): JsonObject {
        require((path == "/api/me" || path.startsWith("/api/me/") || path.startsWith("/api/reauth")) &&
            !path.contains(".."))
        suspend fun send(token: String) = http.send("/identity-api$path", method, body?.toString(),
            mapOf("Authorization" to "Bearer $token", "Content-Type" to "application/json")).value.asJsonObject
        val owner = ownerGeneration
        val token = accountToken(owner)
        val result = try { send(token) } catch (e: ApiFailure) {
            // A wrong verification code is also HTTP 401; never replay it as a token failure.
            if (e.status != 401 || e.body.str("error") == "reauthentication_failed") throw e
            send(accountToken(owner, token))
        }
        if (owner != ownerGeneration) throw CancellationException("Account changed")
        return result
    }
    private suspend fun active(rejected: String? = null, owner: Long? = null): TokenSession = mutex.withLock {
        if (owner != null && owner != ownerGeneration) throw SessionExpired()
        val current = session ?: throw SessionExpired()
        if (current.token == rejected || !current.valid() || current.needsRefresh()) {
            try { refresh(current) }
            catch (e: SessionExpired) { throw e }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { if (current.valid() && rejected == null) current else throw e }
        } else current
    }
    internal suspend fun notificationToken(): String = active().token
    internal suspend fun renewRejectedToken(token: String): String = active(token).token
    internal suspend fun maintain(foreground: Flow<Boolean>) = foreground.collectLatest { visible ->
        if (!visible) return@collectLatest
        while (true) {
            val current = sessions.value ?: return@collectLatest
            delay(if (current.canRefresh()) (current.expiresAt - System.currentTimeMillis() - 120_000).coerceAtLeast(1_000)
                else (current.expiresAt - System.currentTimeMillis()).coerceAtLeast(1_000))
            try { active() }
            catch (e: SessionExpired) { throw e }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { delay(15_000) }
            if (sessions.value == current) delay(15_000)
        }
    }
    internal suspend fun <T> authorized(send: suspend (String) -> T): T = authorized(true, null, send = send)

    private suspend fun <T> authorized(replay: Boolean, owner: Long?, path: String = "", method: String = "", send: suspend (String) -> T): T {
        val current = active(owner = owner)
        if (restricted && !pendingRequest(path, method)) throw CancellationException("Waiting for a seat")
        return try { send(current.token) } catch (e: ApiFailure) {
            if (e.status != 401 || !replay) throw e
            send(active(current.token, owner).token)
        }
    }
    internal suspend fun deviceToolsClient(): DeviceToolsClient {
        val (generation, fallback) = mutex.withLock { ownerGeneration to (session?.token ?: throw SessionExpired()) }
        return object : DeviceToolsClient {
            override suspend fun request(route: DeviceToolsRoute, node: String): JsonObject {
                val path = route.path(node)
                require(!path.contains('?') && !path.contains('#') && node !in listOf("", ".", ".."))
                suspend fun send(token: String): JsonObject {
                    val value = http.send(path, route.method, null, mapOf("Authorization" to "Bearer $token", "Cache-Control" to "no-store")).value
                    return value.takeIf { it.isJsonObject }?.asJsonObject ?: throw DeviceToolsException(DeviceToolFailure.Retry)
                }
                // A delayed start may only cancel with this owner's credentials, not a replacement login.
                val token = try { active(owner = generation).token }
                    catch (e: CancellationException) { throw e }
                    catch (e: Exception) { if (route is DeviceToolsRoute.Cancel) return send(fallback) else throw e }
                if (generation != ownerGeneration) {
                    if (route is DeviceToolsRoute.Cancel) return send(fallback)
                    throw SessionExpired()
                }
                return try { send(token) } catch (e: ApiFailure) {
                    if (route is DeviceToolsRoute.Cancel && e.status == 404) return JsonObject()
                    if (e.status != 401) throw DeviceToolsException(DeviceToolFailure.from(e))
                    val renewed = active(token, generation)
                    if (generation != ownerGeneration) throw SessionExpired()
                    send(renewed.token)
                }
            }
        }
    }
    private fun attachmentRequest(path: String, token: String): Request.Builder =
        Request.Builder().url(gateway.transport + path).tag(ownerGeneration)
            .header("Authorization", "Bearer $token").header("Accept-Language", acceptLanguage()).apply {
            clientHeaders.forEach { (key, value) -> header(key, value) }
            gateway.hostHeader?.let { header("Host", it) }
        }
    private val resourceReadHttp by lazy { attachmentHttp.newBuilder().retryOnConnectionFailure(false).build() }
    private fun attachmentFailure(response: okhttp3.Response): ApiFailure {
        if (response.code == 426) upgradeRequired.value = true
        val body = runCatching { JsonParser.parseString(response.body?.string().orEmpty()).asJsonObject }.getOrDefault(JsonObject())
        return ApiFailure(response.code, body).also { if (response.request.tag() == ownerGeneration) seatRequired(it) }
    }
    override suspend fun uploadAttachment(botId: String, sessionId: String, hostId: String, filename: String, mimeType: String, bytes: ByteArray,
                                          clientUploadId: String): JsonObject {
        require(botId.isNotBlank() && sessionId.isNotBlank())
        require(clientUploadId.isNotBlank() && clientUploadId.length <= 128)
        require(bytes.size in 1..MAX_ATTACHMENT_BYTES)
        val multipart = MultipartBody.Builder().setType(MultipartBody.FORM)
            .addFormDataPart("bot_id", botId).addFormDataPart("session_id", sessionId)
            .addFormDataPart("client_upload_id", clientUploadId).addFormDataPart("target_node_id", hostId)
            .addFormDataPart("file", filename, bytes.toRequestBody(mimeType.toMediaTypeOrNull()))
            .build()
        return authorized { token -> withContext(Dispatchers.IO) {
            val request = attachmentRequest("/api/v1/attachments", token).post(multipart).build()
            attachmentHttp.newCall(request).execute().use { response ->
                if (!response.isSuccessful)
                    throw attachmentFailure(response)
                JsonParser.parseString(requireNotNull(response.body).string()).asJsonObject
            }
        } }
    }
    override suspend fun attachmentContent(path: String): ByteArray {
        // A content URL must be a relative path to the current gateway, with no query,
        // redirects or fragments. The bearer credential never leaves this origin.
        require(path.matches(Regex("/api/v1/attachments/[A-Za-z0-9_-]+/content")))
        return readAttachment(path)
    }

    override suspend fun attachmentRange(path: String, size: Long, range: LongRange): ByteArray {
        require(path.matches(Regex("/api/v1/attachments/[A-Za-z0-9_-]+/content")))
        lateinit var bytes: ByteArray
        loadFile(ownerGeneration, path, range) {
            it.checkRange(size, range)
            bytes = requireNotNull(it.body).bytes()
        }
        return bytes
    }

    internal suspend fun chatImageContent(path: String): ByteArray {
        require(chatImagePath(path, gateway.canonical) == path && !path.endsWith("/content"))
        return readAttachment(path, image = true)
    }

    private suspend fun readAttachment(path: String, image: Boolean = false): ByteArray {
        lateinit var bytes: ByteArray
        loadFile(ownerGeneration, path, null) { response ->
            val body = requireNotNull(response.body)
            require(response.code == 200)
            if (image) require(body.contentType()?.let { it.type == "image" && it.subtype in setOf("png", "jpeg", "gif", "webp") } == true)
            bytes = body.byteStream().use(::readBoundedAttachment)
        }
        return bytes
    }
    override suspend fun uploadUserAvatar(bytes: ByteArray, mimeType: String, filename: String): JsonObject {
        require(bytes.size in 1..MAX_USER_AVATAR_UPLOAD_BYTES)
        val cleanMime = mimeType.substringBefore(';').trim().lowercase()
        require(cleanMime in setOf("image/png", "image/jpeg", "image/webp"))
        return authorized { token -> withContext(Dispatchers.IO) {
            val request = attachmentRequest("/api/v1/me/avatar", token)
                .header("Accept", "application/json")
                .put(bytes.toRequestBody(cleanMime.toMediaTypeOrNull()))
                .build()
            attachmentHttp.newCall(request).execute().use { response ->
                if (!response.isSuccessful) throw attachmentFailure(response)
                JsonParser.parseString(requireNotNull(response.body).string()).asJsonObject
            }
        } }
    }
    override suspend fun userAvatarContent(path: String): ByteArray {
        require(path.matches(Regex("/api/v1/users/[A-Za-z0-9_-]+/avatar/[a-f0-9]{64}")))
        return authorized { token -> withContext(Dispatchers.IO) {
            attachmentHttp.newCall(attachmentRequest(path, token).get().build()).execute().use { response ->
                if (!response.isSuccessful) throw attachmentFailure(response)
                val body = requireNotNull(response.body)
                body.byteStream().use { stream ->
                    stream.readNBytes(MAX_USER_AVATAR_RESPONSE_BYTES + 1).also {
                        require(it.size in 8..MAX_USER_AVATAR_RESPONSE_BYTES)
                    }
                }
            }
        } }
    }
    internal fun canvasClient(): CanvasClient = object : CanvasClient {
        private val owner = ownerGeneration
        override val expires get() = if (owner == ownerGeneration) sessions.value?.expiresAt ?: 0L else 0L
        override suspend fun request(key: CanvasKey, body: JsonObject?): JsonObject {
            require(key.reply == null || body == null)
            val path = "/api/v1/message-resources/${enc(key.message)}/versions/${key.version}/canvas" +
                (key.reply?.let { "?reply_id=${enc(it)}" } ?: "")
            val data = apiRequest(path, if (body == null) "GET" else "PUT", body, owner)
            if (owner != ownerGeneration) throw SessionExpired()
            return data.asJsonObject
        }
    }

    internal fun resourceClient(): ResourceClient = object : ResourceClient {
        private val owner = ownerGeneration

        override suspend fun update(card: MessageResource, action: String?): MessageResource {
            require(action == null || action in card.actions)
            val result = if (action == null) apiRequest(card.path, "GET", null, owner)
                else apiRequest("${card.path}/$action", "POST", json("rev" to card.rev), owner)
            if (owner != ownerGeneration) throw SessionExpired()
            return requireNotNull(MessageResource.parse(result.asJsonObject, card.id))
        }

        override suspend fun read(card: MessageResource, item: ResourceItem, receive: (InputStream) -> Unit) {
            loadFile(owner, card.path(item), null) { response ->
                if (response.code != 200) throw ApiFailure(response.code, json("code" to "INTERRUPTED"))
                val body = requireNotNull(response.body)
                if (body.contentLength() >= 0 && body.contentLength() != item.size_bytes)
                    throw ApiFailure(400, json("code" to "INTERRUPTED"))
                receive(body.byteStream())
            }
        }

        override suspend fun readPreview(card: MessageResource, item: ResourceItem, range: LongRange?,
                                         receive: (InputStream, Boolean) -> Unit) {
            val kind = requireNotNull(item.previewKind)
            require(card.kind == "files" && (range != null) == (kind == "video" || kind == "pdf"))
            if (range != null) require(range.first >= 0 && range.last in range.first until item.size_bytes)
            loadFile(owner, card.path(item) + "?preview=1", range) { response ->
                response.checkPreview(kind, item.size_bytes, range)
                receive(requireNotNull(response.body).byteStream(), response.header("X-Preview-Truncated").equals("true", true))
            }
        }
    }

    private suspend fun loadFile(owner: Long, path: String, range: LongRange?, receive: (Response) -> Unit) {
        authorized<Unit>(replay = true, owner = owner) { token ->
            suspendCancellableCoroutine { continuation ->
                val request = attachmentRequest(path, token).header("Cache-Control", "no-store").apply {
                    if (range != null) header("Range", "bytes=${range.first}-${range.last}")
                }.build()
                val call = resourceReadHttp.newCall(request)
                continuation.invokeOnCancellation { call.cancel() }
                call.enqueue(object : Callback {
                    override fun onFailure(call: Call, e: IOException) = continuation.resumeWithException(e)
                    override fun onResponse(call: Call, response: Response) {
                        continuation.resumeWith(runCatching {
                            response.use {
                                if (!it.isSuccessful) throw attachmentFailure(it)
                                if (owner != ownerGeneration || !continuation.isActive) throw SessionExpired()
                                receive(it)
                                if (owner != ownerGeneration) throw SessionExpired()
                            }
                        })
                    }
                })
            }
        }
    }

    internal fun deviceSecrets(node: String, current: () -> Boolean): DeviceSecretsApi {
        val owner = ownerGeneration
        return DeviceSecretsApi(node) { path, method, body ->
            authorized(replay = false, owner = owner) { token ->
                kotlinx.coroutines.currentCoroutineContext().ensureActive()
                check(owner == ownerGeneration && current())
                http.send(path, method, body?.toString(), headers() + mapOf(
                    "Authorization" to "Bearer $token", "Cache-Control" to "no-store"
                )).also { check(owner == ownerGeneration && current()) }
            }
        }
    }

    internal fun mcpEndpoint() = boundEndpoint("/api/v1/mcp-servers")
    internal fun topicBots() = boundEndpoint("/api/v1/bots/")
    internal fun titleEndpoint() = boundEndpoint("/api/v1/sessions/")

    private fun boundEndpoint(prefix: String): Endpoint = object : Endpoint {
        private val owner = ownerGeneration

        override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
            require(path.startsWith(prefix))
            val result = apiRequest(path, method, body, owner)
            if (owner != ownerGeneration) throw SessionExpired()
            return result
        }
    }
    override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
        val preference = method == "PATCH" && (path == "/api/v1/me/profile" && body?.has("preferred_timezone") == true ||
            path.startsWith("/api/v1/bots/") && body?.has("chat") == true)
        val hostRequest = AppEdition.isHostRequest(path) || path.paiMutation(method) || path.startsWith("/api/v1/workspace")
        val defaultModel = method == "PATCH" && path.startsWith("/api/v1/nodes/") &&
            (body?.has("default_chat_model") == true || body?.has("default_worker_model") == true)
        val owner = if (path.nodeMaintenance() || preference || hostRequest || defaultModel || path.endsWith("/workspace-action")) ownerGeneration else null
        val result = apiRequest(path, method, body, owner)
        if (hostRequest && owner != ownerGeneration) throw SessionExpired()
        return result
    }

    internal suspend fun saveHostChat(pai: HostPai, revision: String, body: JsonObject): HostPai {
        val owner = ownerGeneration
        val reply = apiRequest("/api/v1/bots/${pai.id}", "PATCH", body, owner, mapOf(
            "X-Pai-Host-Epoch" to pai.epoch.toString(), "X-Pai-Host-Revision" to revision))
        if (owner != ownerGeneration) throw SessionExpired()
        return reply.asJsonObject.hostPai()
    }

    private suspend fun apiRequest(path: String, method: String, body: JsonObject?, owner: Long?,
                                   extra: Map<String, String> = emptyMap()): JsonElement {
        require(path.startsWith("/api/") && !path.contains(".."))
        val subscription = seatSubscriptionRequests.permitsSubscription(path, method)
        val sensitive = subscription || owner != null || path == "/api/me" || path.endsWith("/chat") ||
            (method == "PATCH" && body?.has("chat") == true)
        val login = if (subscription && restricted) pendingSeat ?: throw CancellationException() else null
        return authorized(!sensitive || method == "GET" && !path.nodeMaintenance(), if (subscription) ownerGeneration else owner, path, method) { token ->
            if (login != null && !login.pending) throw CancellationException()
            val headers = mutableMapOf("Authorization" to "Bearer $token", "Content-Type" to "application/json")
            headers.putAll(extra)
            if (sensitive) headers["Cache-Control"] = "no-store"
            val reply = http.send(path, method, body?.toString(), headers)
            if (login != null && !login.pending) throw CancellationException()
            if (path.substringBefore('?').endsWith("/topics")) check(reply.status == if (method == "POST") 201 else 200)
            if (path.endsWith("/topic-split") || path.endsWith("/topic")) check(reply.status == 200)
            if (path.endsWith("/title/generate") || path.endsWith("/state") && body?.has("title") == true) check(reply.status == 200)
            if (path.endsWith("/chat") && body?.has("canvas_states") == true) check(reply.status == 202)
            if (method == "DELETE" && path.startsWith("/api/v1/sessions/") && "/queue/" in path) check(reply.status == 204)
            reply.value
        }
    }
}
