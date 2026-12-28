package com.paico.mobile

import com.google.gson.JsonParser
import kotlinx.coroutines.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test
import java.net.URLDecoder

class InviteRegistrationTest {
    private val gateway = Gateway("https://auth.example.test")
    private val store = MemorySessionStore()
    private val email = "qa@example.test"
    private fun fields(query: String) = query.substringAfter('?').split('&').associate {
        it.substringBefore('=') to URLDecoder.decode(it.substringAfter('='), "UTF-8")
    }
    private fun required() = HttpReply(json("status" to "invite_required", "pending_invite_ticket" to "fixture-ticket", "expires_in" to 600), 202)
    private fun authorized(state: String) = HttpReply(json("redirect_uri" to gateway.redirect,
        "response_parameters" to mapOf("code" to "fixture-grant", "state" to state)))
    private fun tokens() = HttpReply(json("access_token" to "fixture-access", "expires_in" to 900))
    private fun failure(reason: String, status: Int = 400, retry: Int = 0) =
        ApiFailure(status, json("error" to reason), retry, "/login/activate")

    @Test fun activationReusesVerifiedChallengeAndOriginalVerifier() = runBlocking {
        var state = ""
        var challenge = ""
        var sent = 0
        var logins = 0
        var attempts = 0
        val auth = AuthClient(gateway, store, Transport { path, method, body, headers ->
            when (path.substringBefore('?')) {
                "/oauth2/authorize" -> {
                    val args = fields(path)
                    assertEquals("self", args["identity_provider"])
                    assertFalse(args.containsKey("invite"))
                    state = args.getValue("state")
                    challenge = args.getValue("code_challenge")
                    HttpReply(json("login_challenge" to "fixture-challenge"))
                }
                "/login/codes" -> { sent++; HttpReply(json()) }
                "/login" -> {
                    logins++
                    assertFalse(body!!.contains("invite"))
                    required()
                }
                "/login/activate" -> {
                    assertNull(store.value)
                    assertEquals("POST", method)
                    assertEquals(gateway.canonical, headers["Origin"])
                    assertEquals("application/json", headers["Content-Type"])
                    val input = JsonParser.parseString(body).asJsonObject
                    assertEquals(setOf("pending_invite_ticket", "invite_code"), input.keySet())
                    assertEquals("fixture-ticket", input.str("pending_invite_ticket"))
                    attempts++
                    if (attempts == 1) throw failure("invalid_invite_code")
                    if (attempts == 2) throw failure("slow_down", 429, 17)
                    assertEquals("DEMA7TEST2", input.str("invite_code"))
                    authorized(state)
                }
                "/oauth2/token" -> {
                    assertEquals("fixture-grant", fields(body!!)["code"])
                    assertEquals(challenge, pkceChallenge(fields(body).getValue("code_verifier")))
                    HttpReply(json("access_token" to "fixture-access", "expires_in" to 900))
                }
                else -> error("Unexpected path")
            }
        })
        auth.sendCode(email)
        assertNull(auth.login(email, "123456"))
        assertNotNull(auth.inviteExpiresAt)
        assertNull(store.value)
        assertNull(AuthClient(gateway, store, Transport { _, _, _, _ -> error("Unexpected restore") }).inviteExpiresAt)
        assertTrue(runCatching { auth.login(email, "123456") }.exceptionOrNull() is AuthFailure)
        val wrong = runCatching { auth.activateInvite("wrong") }.exceptionOrNull()!!
        assertTrue(loginErrorText(wrong, false)!!.contains("邀请码"))
        val limited = runCatching { auth.activateInvite("wrong") }.exceptionOrNull()!!
        assertTrue(loginErrorText(limited, false)!!.contains("17 秒"))
        assertEquals("fixture-access", auth.activateInvite(" dEma 7\nTest2 ").token)
        assertEquals(email, store.value!!.email)
        assertNull(auth.inviteExpiresAt)
        assertTrue(runCatching { auth.activateInvite("DEMA7TEST2") }.isFailure)
        assertEquals(1, sent)
        assertEquals(1, logins)
        assertEquals(3, attempts)
    }

    @Test fun cancellationExpiryPolicyChangesAndMismatchedStateCannotExchange() = runBlocking {
        for (reason in listOf("cancel", "invalid_invite_ticket", "registration_mode_changed", "mismatch", "malformed")) {
            var attempts = 0
            val auth = AuthClient(gateway, store, Transport { path, _, _, _ ->
                when (path.substringBefore('?')) {
                    "/oauth2/authorize" -> HttpReply(json("login_challenge" to "fixture"))
                    "/login/codes" -> HttpReply(json())
                    "/login" -> if (reason == "malformed") HttpReply(json("status" to "invite_required"), 202) else required()
                    "/login/activate" -> {
                        attempts++
                        when (reason) {
                            "mismatch" -> authorized("wrong")
                            "registration_mode_changed" -> throw failure(reason, 409)
                            else -> throw failure(reason)
                        }
                    }
                    else -> error("Do not exchange this authorization")
                }
            })
            auth.sendCode(email)
            val login = runCatching { auth.login(email, "123456") }
            if (reason == "malformed") assertTrue(login.exceptionOrNull() is AuthFailure) else assertNull(login.getOrThrow())
            if (reason == "cancel") auth.cancelLogin()
            val error = runCatching { auth.activateInvite("DEMA7TEST2") }.exceptionOrNull()!!
            if (reason in setOf("invalid_invite_ticket", "registration_mode_changed"))
                assertTrue(loginErrorText(error, false)!!.contains("重新登录"))
            assertNull(auth.inviteExpiresAt)
            assertNull(store.value)
            assertTrue(runCatching { auth.activateInvite("DEMA7TEST2") }.isFailure)
            assertEquals(if (reason in setOf("cancel", "malformed")) 0 else 1, attempts)
        }
    }

    @Test fun phoneActivationDecodesRetryAfterOnTheGatewayTransport() = runBlocking {
        MockWebServer().use { server ->
            val gateway = Gateway(server.url("/").toString())
            val auth = AuthClient(gateway, store, HttpTransport(gateway))
            val phone = "+12025550128"
            server.enqueue(MockResponse().setBody(json("login_challenge" to "fixture").toString()))
            server.enqueue(MockResponse())
            server.enqueue(MockResponse().setResponseCode(202).setBody(required().value.toString()))
            server.enqueue(MockResponse().setResponseCode(429).setHeader("Retry-After", "21"))
            auth.sendCode(phone)
            val args = fields(server.takeRequest().path!!)
            assertEquals(phone, JsonParser.parseString(server.takeRequest().body.readUtf8()).asJsonObject.str("identifier"))
            assertNull(auth.login(phone, "123456"))
            assertEquals("/login", server.takeRequest().path)
            val limited = runCatching { auth.activateInvite("wrong") }.exceptionOrNull() as ApiFailure
            assertEquals(21, limited.retryAfter)
            assertEquals("/login/activate", server.takeRequest().path)
            assertNull(store.value)
            server.enqueue(MockResponse().setBody(json("redirect_uri" to gateway.redirect,
                "response_parameters" to mapOf("code" to "fixture-grant", "state" to args.getValue("state"))).toString()))
            server.enqueue(MockResponse().setBody(tokens().value.toString()))
            assertEquals(phone, auth.activateInvite(" dEmA 7TeSt2 ").email)
            val activation = server.takeRequest()
            assertEquals("/login/activate", activation.path)
            assertEquals(gateway.canonical, activation.getHeader("Origin"))
            assertEquals("DEMA7TEST2", JsonParser.parseString(activation.body.readUtf8()).asJsonObject.str("invite_code"))
            assertEquals(args["code_challenge"], pkceChallenge(fields(server.takeRequest().body.readUtf8()).getValue("code_verifier")))
            assertEquals(6, server.requestCount)
        }
    }

    @Test fun nativeIdTokenUsesNonceAndAcceptsDirectOrPendingGrants() = runBlocking {
        for (provider in listOf("google", "apple")) {
            var state = ""
            var challenge = ""
            val root = "/oauth2/providers/$provider/id-token"
            val auth = AuthClient(gateway, store, Transport { path, _, body, _ ->
                fun grant() = HttpReply(json("state" to state, "redirect_uri" to gateway.redirect, "code" to "fixture-grant"))
                when (path) {
                    "$root/transactions" -> {
                        val args = fields(body!!)
                        assertEquals(gateway.resource, args["resource"])
                        state = args.getValue("state")
                        challenge = args.getValue("code_challenge")
                        HttpReply(json("nonce" to "fixture-nonce", "transaction_id" to "fixture-transaction"), 201)
                    }
                    root -> {
                        assertEquals(json("transaction_id" to "fixture-transaction", "id_token" to "fixture-id-token"), JsonParser.parseString(body))
                        if (provider == "google") required() else grant()
                    }
                    "/login/activate" -> { assertEquals("google", provider); grant() }
                    "/oauth2/token" -> {
                        assertEquals(challenge, pkceChallenge(fields(body!!).getValue("code_verifier")))
                        tokens()
                    }
                    else -> error("Unexpected path")
                }
            })
            val session = auth.loginWithIdToken(provider) { nonce ->
                assertEquals("fixture-nonce", nonce)
                "fixture-id-token"
            }
            if (provider == "google") {
                assertNull(session)
                assertNull(store.value)
                auth.activateInvite("DEMA7TEST2")
            } else assertNotNull(session)
            assertEquals("fixture-access", store.value!!.token)
            auth.clearSession()
        }
    }

    @Test fun invitationLinksNeverImportTicketsAndBrowserCallbackRequiresTheOriginalState() = runBlocking {
        fun link(raw: String) = LoginLink.parse(raw, gateway)
        for (entry in listOf("skiff://login", "skiff://home", gateway.canonical + "/", gateway.canonical + "/login/"))
            assertEquals("DEMA7TEST2", link("$entry?invite=dema%207test2")!!.invite)
        listOf("https://other.example/?invite=bad", "skiff://bot/a/session/b?invite=bad", "skiff://untrusted@login?invite=bad",
            "skiff://login?invite=a&invite=b", "skiff://login#pending_invite_ticket=bad", "skiff://callback?code=bad",
            "skiff://callback?state=x&code=a&code=b", "skiff://callback?code=a&state=x&error=denied",
            "skiff://callback?state=x&code=a&pending_invite_ticket=bad", "skiff://callback?code=a&state=x&error=",
            "skiff://callback?state=x&error=denied&code=").forEach { assertNull(link(it)) }
        var exchanges = 0
        val auth = AuthClient(gateway, store, Transport { path, _, _, _ ->
            when (path.substringBefore('?')) {
                "/oauth2/login-options" -> HttpReply(json("login_options" to listOf(
                    json("type" to "self", "provider_id" to "self"),
                    json("type" to "google", "provider_id" to "company_google", "authorize_url" to "https://other.example"),
                    json("type" to "apple", "provider_id" to "../untrusted"))))
                "/oauth2/token" -> { exchanges++; tokens() }
                else -> error("Unexpected path")
            }
        })
        assertEquals(listOf("self", "company_google"), auth.loginOptions().map { it.id })
        val denied = fields(auth.browserLoginUrl("company_google", "")).getValue("state")
        assertNull(auth.finishBrowserLogin(link("skiff://callback?error=access_denied&state=$denied")!!))
        assertNull(auth.finishBrowserLogin(link("skiff://callback?code=stale&state=$denied")!!))
        assertEquals(0, exchanges)
        val url = auth.browserLoginUrl("company_google", "dema 7test2")
        assertTrue(url.startsWith(gateway.canonical + "/oauth2/authorize?"))
        val args = fields(url)
        assertEquals("company_google", args["identity_provider"])
        assertEquals("DEMA7TEST2", args["invite"])
        assertEquals(gateway.redirect, args["redirect_uri"])
        val state = args.getValue("state")
        assertTrue(state.matches(Regex("paico-android\\.[A-Za-z0-9_-]{32}")))
        val accepted = link("skiff://callback?code=fixture&state=$state")!!
        assertNull(auth.finishBrowserLogin(link("skiff://callback?code=bad&state=wrong")!!))
        assertNull(store.value)
        auth.finishBrowserLogin(accepted)
        assertEquals("fixture-access", store.value!!.token)
        assertNull(auth.finishBrowserLogin(accepted))
        assertEquals(1, exchanges)
    }

    @Test fun hideUnusedInvitesAndKeepQuotaTighteningAndRevocationReadOnly() {
        fun summary(mode: String = "invite_only", quota: Int = 3, status: String? = null, used: Int = 0) =
            PersonalInvite(json("registration_mode" to mode, "enabled" to (mode == "invite_only" && quota > 0),
                "user_invite_quota" to quota, "used_count" to used, "remaining_uses" to (quota - used).coerceAtLeast(0),
                "invite_code" to status?.let { json("code" to "DEMA7TEST2", "status" to it, "active" to (it == "active")) },
                "uses" to List(used) { json("invited_user_id" to "fixture-$it", "used_at" to "2026-05-01T00:00:00Z") },
                "total" to used))
        assertFalse(summary(mode = "open").visible)
        assertFalse(summary(mode = "admin_only").visible)
        assertFalse(summary(quota = 0).visible)
        assertTrue(summary().canClaim)
        assertEquals("DEMA7TEST2", summary(status = "active").code)
        assertNull(summary(used = 3, status = "active").code)
        for (value in listOf(summary(status = "revoked"), summary(used = 3, status = "exhausted"),
            summary(quota = 0, used = 1, status = "disabled"), summary(mode = "open", used = 1, status = "disabled"))) {
            assertTrue(value.visible)
            assertFalse(value.canClaim)
            assertNull(value.code)
            assertEquals(value.used, value.uses.size)
        }
    }

    @Test fun accountInviteCannotReadOrRetryUsingAnotherLogin() = runBlocking {
        for (expired in listOf(false, true)) {
            val session = TokenSession("business", email, System.currentTimeMillis() + 600_000, gateway.transport, gateway.clientId, "r0")
            store.value = session
            val pending = CompletableDeferred<Unit>()
            var attempts = 0
            val auth = AuthClient(gateway, store, Transport { path, method, body, headers ->
                when (path) {
                    "/identity-api/oauth2/token" -> HttpReply(json("access_token" to "account", "expires_in" to 900))
                    "/identity-api/api/me/invite-code" -> {
                        assertEquals("POST", method)
                        assertNull(body)
                        assertEquals("Bearer account", headers["Authorization"])
                        attempts++
                        pending.await()
                        if (expired) throw ApiFailure(401)
                        HttpReply(json("enabled" to true))
                    }
                    else -> error("Unexpected path")
                }
            })
            auth.restore()
            val result = async(start = CoroutineStart.UNDISPATCHED) {
                runCatching { auth.accountRequest("/api/me/invite-code", "POST", null) }
            }
            auth.clearSession()
            store.value = session.copy(email = "other@example.test")
            auth.restore()
            pending.complete(Unit)
            assertTrue(result.await().exceptionOrNull() is CancellationException)
            assertEquals(1, attempts)
        }
    }

    @Test fun sensitiveWritesDoNotReplayOnImmediate503() = runBlocking {
        for (path in listOf("/login/activate", "/identity-api/api/me/invite-code?limit=5")) {
            MockWebServer().use { server ->
                server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
                server.enqueue(MockResponse().setResponseCode(200))
                val transport = HttpTransport(Gateway(server.url("/").toString()))
                val error = runCatching { transport.send(path, "POST", null, emptyMap()) }.exceptionOrNull()
                assertEquals(503, (error as ApiFailure).status)
                assertEquals(1, server.requestCount)
            }
        }
    }
}
