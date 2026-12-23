package com.paico.mobile

import com.google.gson.JsonObject

internal val variableName = Regex("[A-Z_][A-Z0-9_]*")
internal data class DeviceSecret(val name: String, val description: String, val updatedAt: String)

internal class DeviceSecretsApi(
    private val node: String,
    private val send: suspend (String, String, JsonObject?) -> HttpReply
) {
    init { require(node.isNotBlank() && node != "." && node != "..") }
    private val path = "/api/v1/nodes/${enc(node)}/secrets"

    private fun JsonObject.metadata(): DeviceSecret {
        require(keySet().all { it in setOf("name", "description", "updated_at") })
        fun string(key: String) = getAsJsonPrimitive(key).also { require(it.isString) }.asString
        return DeviceSecret(string("name").also { require(variableName.matches(it)) },
            if (has("description")) string("description") else "", string("updated_at").also { require(it.isNotBlank()) })
    }

    suspend fun list(): List<DeviceSecret> {
        val reply = send(path, "GET", null)
        require(reply.status == 200)
        val page = reply.value.asJsonObject
        require(page.getAsJsonPrimitive("node_id").isString && page.str("node_id") == node &&
            page.getAsJsonPrimitive("online").isBoolean && page["online"].asBoolean)
        val rows = page.getAsJsonArray("secrets").map { it.asJsonObject.metadata() }
        require(rows.distinctBy { it.name }.size == rows.size)
        return rows
    }

    suspend fun save(name: String, value: String, description: String, createOnly: Boolean = false): DeviceSecret {
        require(variableName.matches(name) && value.isNotBlank())
        val body = json("value" to value, "description" to description)
        if (createOnly) body.addProperty("create_only", true)
        val reply = send("$path/${enc(name)}", "PUT", body)
        require(reply.status == 200)
        return reply.value.asJsonObject.metadata().also { require(it.name == name) }
    }

    suspend fun delete(name: String) {
        require(variableName.matches(name))
        val reply = send("$path/${enc(name)}", "DELETE", null)
        require(reply.status == 200 || reply.status == 204)
    }
}
