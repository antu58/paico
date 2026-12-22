package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class TokenUsageTest {
    @Test fun usageIsOwnerScopedAndIndependent() = runBlocking {
        val paths = mutableListOf<String>()
        val endpoint = object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                assertEquals("GET", method)
                paths += path
                return json("bots" to emptyList<Any>(), "nodes" to emptyList<Any>())
            }
        }
        val repo = Repository(endpoint, "")
        assertNull(repo.tokenUsage(7, "Asia/Shanghai").total_tokens)
        repo.tokenUsage(1)
        repo.tokenUsage(30, null)
        val zone = java.time.ZoneId.systemDefault().id
        assertEquals(listOf("/api/v1/me/token-usage?days=7&tz=Asia%2FShanghai",
            "/api/v1/me/token-usage?days=1&tz=${enc(zone)}", "/api/v1/me/token-usage?days=30"), paths)
        assertFalse(WorkspaceEvent("1", "token_usage.updated", "me", json()).invalidatesWorkspace())
        assertTrue(WorkspaceEvent("2", "profile.updated", "me", json()).invalidatesWorkspace())
    }
}
