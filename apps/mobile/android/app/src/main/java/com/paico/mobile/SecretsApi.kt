package com.paico.mobile

// No credential value in a read model, Workspace, or the saved UI state.
internal data class SecretMetadata(
    val id: String, val name: String, val handle: String, val kind: String,
    val env_var_name: String, val file_name: String, val description: String,
    val enabled: Boolean, val authorized_bot_ids: List<String>, val updated_at: String,
    val last_used_at: String? = null
)

internal class SecretsApi(private val endpoint: Endpoint) {
    private val path = "/api/v1/secrets"

    suspend fun list() = endpoint.request(path).asJsonArray.map { it.asJsonObject.decode<SecretMetadata>() }

    suspend fun reveal(id: String): String =
        endpoint.request("$path/${enc(id)}/reveal", "POST").asJsonObject["value"].asString

    suspend fun save(row: SecretMetadata, value: String): SecretMetadata {
        val creating = row.id.isEmpty()
        val input = json("name" to row.name, "description" to row.description,
            "authorized_bot_ids" to row.authorized_bot_ids, "enabled" to row.enabled)
        if (creating) {
            input.addProperty("kind", row.kind)
            input.addProperty("handle", row.handle)
            input.addProperty("env_var_name", row.env_var_name)
            if (row.kind == "file") input.addProperty("file_name", row.file_name)
        } else input.addProperty("if_updated_at", row.updated_at)
        if (value.isNotEmpty()) input.addProperty("value", value)
        return if (creating) endpoint.request(path, "POST", input).asJsonObject.decode()
        else endpoint.request("$path/${enc(row.id)}", "PATCH", input).asJsonObject.decode()
    }

    suspend fun delete(id: String) { endpoint.request("$path/${enc(id)}", "DELETE") }
}
