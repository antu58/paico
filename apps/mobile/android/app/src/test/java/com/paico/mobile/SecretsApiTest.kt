package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class SecretsApiTest {
    @Test fun writeOnlyCredential() = runBlocking {
        val row = SecretMetadata("row", "Test", "ci", "env", "TEST_VAR", "", "", true, listOf("pai"), "stamp")
        val calls = mutableListOf<Triple<String,String,JsonObject?>>()
        val api = SecretsApi(object: Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                calls += Triple(path, method, body)
                return if (method == "GET") gson.toJsonTree(listOf(row)) else gson.toJsonTree(row)
            }
        })
        val created = api.save(row.copy(id = ""), "demo-value")
        assertEquals("demo-value", calls.last().third!!.str("value"))
        assertFalse(gson.toJson(created).contains("demo-value"))
        api.save(created, "")
        assertFalse(calls.last().third!!.has("value"))
        assertFalse(calls.last().third!!.has("kind"))
        api.save(created, "rotated-fixture")
        assertEquals("rotated-fixture", calls.last().third!!.str("value"))
        assertEquals(listOf(row), api.list())
        api.delete(created.id)
        assertEquals("/api/v1/secrets/row", calls.last().first)
        assertEquals(listOf("POST", "PATCH", "PATCH", "GET", "DELETE"), calls.map { it.second })
    }
}
