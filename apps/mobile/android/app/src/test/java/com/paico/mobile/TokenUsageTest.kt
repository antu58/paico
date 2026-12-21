package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class TokenUsageTest {
    @Test fun usageIsOwnerScopedAndIndependent() = runBlocking {
        val endpoint = object : Endpoint by PreviewEndpoint(true) {
            override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
                assertEquals("GET", method)
                assertEquals("/api/v1/me/token-usage?days=7&tz=Asia%2FShanghai", path)
                return json("bots" to emptyList<Any>(), "nodes" to emptyList<Any>())
            }
        }
        assertNull(Repository(endpoint, "").tokenUsage(7, "Asia/Shanghai").total_tokens)
        assertFalse(WorkspaceEvent("1", "token_usage.updated", "me", json()).invalidatesWorkspace())
        assertTrue(WorkspaceEvent("2", "profile.updated", "me", json()).invalidatesWorkspace())
    }
}
