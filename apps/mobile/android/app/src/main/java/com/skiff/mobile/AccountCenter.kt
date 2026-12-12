package com.skiff.mobile

import com.google.gson.JsonObject
import java.util.UUID
import java.time.Instant

internal typealias AccountRequest = suspend (String, String, JsonObject?) -> JsonObject

/** A one-shot mutation is retained only while recent authentication is required. */
internal class AccountMutations(private val request: AccountRequest) {
    private var pending: (suspend () -> JsonObject)? = null
    suspend fun write(path: String, method: String, body: JsonObject?): JsonObject? {
        val operation: suspend () -> JsonObject = { request(path, method, body) }
        return try { operation() } catch (e: ApiFailure) {
            if (e.status != 428 || e.body.str("error") != "reauthentication_required") throw e
            pending = operation
            null
        }
    }
    suspend fun sendCode() = request("/api/reauth/verification-codes", "POST", json())
    suspend fun verifyAndReplay(code: String): JsonObject {
        val operation = checkNotNull(pending)
        request("/api/reauth", "POST", json("verification_code" to code))
        val result = operation()
        pending = null
        return result
    }
    fun cancel() { pending = null }
}

internal class PreviewAccountEndpoint {
    private var profile = json("id" to "preview", "name" to "Skiff", "email" to "preview@skiff.test",
        "email_verified" to true, "phone" to "+8613800000000", "phone_verified" to true)
    private val tokens = mutableListOf(json("id" to "preview-token", "name" to "Development", "token_prefix" to "pat_demo",
        "status" to "active", "expires_at" to "2027-01-01"))
    private var recent = false
    private var contactType = ""
    private var contactAction = ""
    private var target = ""
    private var changeId = ""
    private var oldVerified = false
    private fun checkCode(input: JsonObject) {
        if (!input.str("verification_code").matches(Regex("[0-9]{6}"))) throw ApiFailure(400, json("error" to "invalid_verification_code"))
    }
    fun request(path: String, method: String, body: JsonObject?): JsonObject {
        val input = body ?: json()
        val pats = "/api/me/personal-access-tokens"
        return when {
            path == "/api/me" && method == "GET" -> profile.deepCopy()
            path == "/api/me" && method == "PATCH" -> profile.apply { addProperty("name", input.str("name")) }.deepCopy()
            path == pats && method == "GET" -> json("personal_access_tokens" to tokens)
            path == "/api/reauth/verification-codes" -> json("identifier" to "p***@skiff.test")
            path == "/api/reauth" -> { checkCode(input); recent = true; json("status" to "verified") }
            path == pats || path.startsWith("$pats/") -> {
                if (!recent) throw ApiFailure(428, json("error" to "reauthentication_required"))
                if (method == "DELETE") {
                    tokens.removeAll { it.str("id") == path.substringAfterLast('/') }
                    json("status" to "revoked")
                } else {
                    val item = json("id" to UUID.randomUUID().toString(), "name" to input.str("name"),
                        "token_prefix" to "pat_demo", "status" to "active",
                        "expires_at" to input.str("expires_in_days", "90").toLong().takeIf { it > 0 }?.let { Instant.now().plusSeconds(it * 86400).toString() })
                    tokens.add(item)
                    item.deepCopy().apply { addProperty("token", "preview_" + UUID.randomUUID()) }
                }
            }
            path == "/api/me/contact-changes" -> {
                changeId = UUID.randomUUID().toString(); oldVerified = false
                contactType = input.str("contact_type"); contactAction = input.str("action")
                target = ""
                val verifyType = if (contactAction == "unbind") contactType else input.str("verification_contact")
                if (verifyType !in setOf("email", "phone") || profile.str("${verifyType}_verified") != "true")
                    throw ApiFailure(409, json("error" to "verified_contact_required"))
                if (contactAction == "unbind" && listOf("email", "phone").count { profile.str("${it}_verified") == "true" } < 2)
                    throw ApiFailure(409, json("error" to "last_login_contact"))
                json("id" to changeId, "identifier" to profile.str(verifyType), "retry_after" to 60)
            }
            path == "/api/me/contact-changes/$changeId/verify-existing" -> {
                checkCode(input); oldVerified = true; json("stage" to "verified")
            }
            path == "/api/me/contact-changes/$changeId/target-code" && oldVerified -> {
                target = input.str("identifier"); json("identifier" to target, "retry_after" to 60)
            }
            path == "/api/me/contact-changes/$changeId/confirm" && oldVerified -> {
                if (contactAction == "bind") checkCode(input)
                profile.addProperty(contactType, if (contactAction == "bind") target else "")
                profile.addProperty("${contactType}_verified", contactAction == "bind")
                profile.deepCopy()
            }
            path == "/api/me/deletion/verification-codes" -> json("identifier" to input.str("identifier"))
            path == "/api/me/deletion" -> { checkCode(input); json("status" to "deleted") }
            else -> throw ApiFailure(404)
        }
    }
}
