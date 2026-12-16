package com.paico.mobile

import com.sun.net.httpserver.HttpServer
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.io.IOException
import java.net.InetSocketAddress
import java.net.SocketTimeoutException

class LoginErrorTest {
    private fun failure(status: Int, field: String, value: String, path: String = "/login/codes",
                        retryAfter: Int = 0) = ApiFailure(status, json(field to value), retryAfter, path)

    private fun mapped(zh: String, en: String, vararg failures: Throwable) {
        failures.forEach {
            assertEquals(zh, loginErrorText(it, false))
            assertEquals(en, loginErrorText(it, true))
            assertNotEquals("请求内容无效，请检查填写项。", loginErrorText(it, false))
            assertNotEquals("Invalid request. Check the form.", loginErrorText(it, true))
        }
    }

    @Test fun inactiveAccountsTakePrecedenceOverGenericVerificationFailure() {
        mapped("该邮箱尚未开通账号或已被停用，请检查是否输错或联系管理员。",
            "This email does not have an active account. Check for typos or contact your administrator.",
            failure(400, "error", "user not found or disabled"),
            failure(401, "error_description", "account disabled", "/login"),
            failure(403, "message", "account not provisioned"),
            failure(400, "error", "not registered"),
            failure(403, "error_description", "not enabled"),
            failure(400, "error", "registration disabled"),
            failure(400, "code", "registration_disabled"),
            failure(400, "error_description", "auto_registration is disabled"),
            failure(403, "error", "access_denied", "/oauth2/authorize?client_id=skiff-client"),
            ApiFailure(400, json("error" to "invalid_grant", "error_description" to "user not found or disabled"), path = "/login"))
    }

    @Test fun invalidOrMissingEmail() {
        mapped("请输入正确的邮箱地址。", "Please enter a valid email address.",
            failure(400, "error", "identifier must be a valid email address or phone number"),
            failure(400, "error", "identifier is required"),
            failure(400, "message", "Invalid email address", "/login"))
    }

    @Test fun invalidOrExpiredCode() {
        mapped("验证码错误或已过期，请核对后重试或重新获取。",
            "Verification code is invalid or expired. Check it or request a new code.",
            ApiFailure(400, json("error" to "invalid_grant", "error_description" to "invalid verification code"), path = "/login"),
            failure(400, "error", "invalid_grant", "/login"),
            failure(401, "error", "", "/login"),
            failure(400, "message", "verification code does not match", "/login"),
            failure(400, "error_description", "verification code expired", "/login"),
            failure(400, "code", "INVALID_VERIFICATION_CODE", "/login"))
    }

    @Test fun expiredChallengeAndInvalidCallback() {
        mapped("登录验证已失效，请重新发送验证码。",
            "Sign-in session expired. Please request a new verification code.",
            failure(400, "error", "invalid login challenge", "/login"),
            failure(409, "error", "login_context_expired"),
            failure(401, "error_description", "invalid login challenge", "/login"),
            AuthFailure())
    }

    @Test fun rateLimitWithAndWithoutRetryAfter() {
        mapped("发送过于频繁，请 37 秒后再试。", "Too many requests. Try again in 37s.",
            failure(429, "error", "", retryAfter = 37),
            failure(400, "error_description", "too soon", retryAfter = 37))
        mapped("发送过于频繁，请稍后再试。", "Too many requests. Please try again later.",
            failure(429, "error", ""),
            failure(400, "error", "rate limit"),
            failure(400, "message", "too many requests"))
    }

    @Test fun deliveryFailure() {
        mapped("验证码发送失败，请检查邮箱地址或稍后重试。",
            "Failed to send verification code. Check your email address or try again later.",
            failure(400, "error", "delivery failed"),
            failure(502, "error_description", "delivery failed"))
    }

    @Test fun networkAndServerFailures() {
        mapped("网络连接失败或服务暂不可用，请检查网络后稍后重试。",
            "Network error or service unavailable. Check your connection and try again.",
            failure(500, "error", ""),
            failure(503, "error", "", "/oauth2/authorize?client_id=skiff-client"),
            failure(502, "error", "", "/oauth2/token"),
            failure(400, "error", "server_error"),
            failure(400, "error_description", "temporarily unavailable", "/oauth2/token"),
            failure(400, "message", "failed to persist verification code"),
            IOException(), SocketTimeoutException())
    }

    @Test fun unknownIdentityErrorsNeverUseGenericFormErrorAndBusinessErrorsStaySeparate() {
        mapped("登录失败，请检查邮箱或重新发送验证码后重试。",
            "Sign-in failed. Check your email or request a new code and try again.",
            *listOf("/login", "/login/codes", "/oauth2/authorize?client_id=skiff-client", "/oauth2/token")
                .map { failure(400, "error", "unknown", it) }.toTypedArray())
        assertNull(loginErrorText(failure(403, "error", "access_denied", "/api/v1/projects"), false))
        assertNull(loginErrorText(ApiFailure(400), true))
        assertNull(loginErrorText(SessionExpired(), false))
    }

    @Test fun httpTransportPreservesIdentityBodyPathAndRetryAfterSeconds() = runBlocking {
        val server = HttpServer.create(InetSocketAddress("127.0.0.1", 0), 0)
        val cases = listOf("35" to 35, "0" to 0, "-10" to 0, "later" to 0, null to 0)
        cases.forEachIndexed { index, (header, _) ->
            server.createContext("/case$index") { exchange ->
                header?.let { exchange.responseHeaders.set("Retry-After", it) }
                val body = """{"error":"too many requests"}""".toByteArray()
                exchange.sendResponseHeaders(429, body.size.toLong())
                exchange.responseBody.use { it.write(body) }
            }
        }
        server.start()
        try {
            val transport = HttpTransport(Gateway("http://127.0.0.1:${server.address.port}"))
            cases.forEachIndexed { index, (_, seconds) ->
                val path = "/case$index?source=android"
                val result = runCatching { transport.send(path, "GET", null, emptyMap()) }.exceptionOrNull() as ApiFailure
                assertEquals(429, result.status)
                assertEquals(path, result.path)
                assertEquals(seconds, result.retryAfter)
                assertEquals("too many requests", result.body.str("error"))
            }
        } finally { server.stop(0) }
    }
}
