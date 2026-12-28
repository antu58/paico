package com.paico.mobile

import com.google.gson.JsonObject
import java.net.URI
import java.net.URLDecoder

internal fun normalizeInvite(value: String) = value.filterNot(Char::isWhitespace).uppercase()
internal val loginProviderId = Regex("[A-Za-z0-9_-]+")
internal data class LoginProvider(val id: String, val type: String)

// Only an authorization code and the original state may come back via a custom scheme.
// Browser invitation tickets stay on the Identity login page.
internal class LoginLink private constructor(val invite: String = "", val state: String = "", val code: String = "") {
    companion object {
        fun parse(raw: String, gateway: Gateway): LoginLink? = runCatching {
            val uri = URI(raw)
            if (uri.rawFragment != null || uri.rawUserInfo != null) return null
            val fields = mutableMapOf<String, String>()
            for (pair in (uri.rawQuery ?: return null).split('&')) {
                val name = pair.substringBefore('=')
                if (fields.put(name, URLDecoder.decode(pair.substringAfter('=', ""), "UTF-8")) != null) return null
            }
            val entry = raw.substringBefore('?')
            if (entry == "skiff://callback") {
                val state = fields["state"]?.takeIf { it.isNotBlank() } ?: return null
                if (fields.size != 2 || (fields["code"] ?: fields["error"]).isNullOrBlank()) return null
                return LoginLink(state = state, code = fields["code"].orEmpty())
            }
            if (entry !in setOf("skiff://home", "skiff://login") &&
                !(entry.startsWith(gateway.canonical + "/") && uri.rawPath in setOf("/", "/login", "/login/"))) return null
            val invite = normalizeInvite(fields["invite"] ?: return null)
            if (!invite.matches(Regex("[A-Z0-9]{1,32}"))) return null
            LoginLink(invite)
        }.getOrNull()
    }
}

internal class PersonalInvite(data: JsonObject) {
    private val item = data.obj("invite_code")
    val quota = data.str("user_invite_quota").toIntOrNull() ?: 0
    val used = data.str("used_count").toIntOrNull() ?: 0
    val uses = data.rows("uses")
    val total = data.str("total").toIntOrNull() ?: uses.size
    val offset = data.str("offset").toIntOrNull() ?: 0
    private val enabled = data.str("registration_mode") == "invite_only" && quota > 0 && data.str("enabled") == "true"
    val visible = enabled || item != null || used > 0
    val canClaim = enabled && item == null
    val status = item?.str("status")
    val code = item?.str("code")?.takeIf {
        enabled && item.str("active") == "true" && status == "active" &&
            (data.str("remaining_uses").toIntOrNull() ?: 0) > 0 && it.isNotBlank()
    }
}
