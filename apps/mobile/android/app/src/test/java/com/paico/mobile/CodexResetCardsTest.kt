package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer

class CodexResetCardsTest {
    @Test fun wireContractAndPreviewQuotaRefresh() = runBlocking {
        val preview = PreviewEndpoint(true)
        var last: JsonObject? = null
        var route = ""
        val endpoint = object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                if (path.contains("reset-credits")) {
                    route = path
                    last = body?.deepCopy()
                }
                return preview.request(path, method, body)
            }
        }
        val repo = Repository(endpoint, "preview")
        val before = repo.load().nodes.first { it.node_id == "demo-mac" }
        val agent = before.agents.first { it.engine == "codex" }
        val cards = repo.resetCredits("demo-mac", agent.id)
        assertEquals("/api/v1/nodes/demo-mac/agents/codex/reset-credits", route)
        assertEquals(2, cards.available_count)
        val id = cards.credits!!.first().id
        val used = repo.consumeResetCredit("demo-mac", agent.id, id, "one")
        assertEquals("/api/v1/nodes/demo-mac/agents/codex/reset-credits/consume", route)
        assertEquals(json("credit_id" to id, "idempotency_key" to "one"), last)
        assertEquals(CodexResetOutcome.Reset, used.outcome)
        assertEquals(1, used.summary!!.available_count)
        assertEquals(agent.quota!!.scope, used.quota?.scope)
        assertTrue(used.quota!!.windows.all { it.used_percent == 0.0 })
        assertTrue(repo.load().nodes.first { it.node_id == "demo-mac" }.agents.first { it.id == agent.id }.quota!!.windows.all { it.used_percent == 0.0 })
        assertEquals(used, repo.consumeResetCredit("demo-mac", agent.id, id, "one"))
        assertEquals(CodexResetOutcome.AlreadyRedeemed, repo.consumeResetCredit("demo-mac", agent.id, id, "two").outcome)
        assertEquals(CodexResetOutcome.NothingToReset, repo.consumeResetCredit("demo-mac", agent.id, null, "three").outcome)
        assertEquals(json("credit_id" to null, "idempotency_key" to "three"), last)
        assertEquals(CodexResetOutcome.NoCredit, repo.consumeResetCredit("demo-mac", agent.id, "missing", "four").outcome)
        assertNull(CodexResetCredits.from(json("available_count" to 2, "credits" to null)).credits)
        for (outcome in CodexResetOutcome.entries) {
            val parsed = CodexResetResult.from(json("outcome" to outcome.wire))
            assertEquals(outcome, parsed.outcome)
            assertNull(parsed.summary)
            assertTrue(outcome.message(true).isNotEmpty())
        }
    }

    @Test fun unavailableCardsNeverFallBackToAnonymousUse() {
        val expired = CodexResetCredit("expired", null, null, "available", "codexRateLimits", 0, 1)
        val used = expired.copy(status = "redeemed", expires_at = null)
        val summary = CodexResetCredits(1, listOf(expired, used), null)
        assertFalse(summary.canUse(expired))
        assertFalse(summary.canUse(used))
        assertFalse(summary.canUse(null))
        val unsupported = expired.copy(reset_type = "unknown", expires_at = null)
        assertFalse(summary.copy(credits = listOf(unsupported)).canUse(unsupported))
        assertFalse(summary.copy(credits = emptyList()).canUse(null))
        assertFalse(CodexResetCredits.from(json("available_count" to 1)).canUse(null))
        assertTrue(summary.copy(credits = null).canUse(null))
        assertFalse(summary.copy(credits = null, available_count = 0).canUse(null))
    }

    @Test fun resetCardReadDoesNotRetryBrokenConnection() = runBlocking {
        var reads = 0
        val repo = Repository(object : Endpoint {
            override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
                reads++
                assertEquals("GET", method)
                throw java.io.EOFException()
            }
        }, "preview")
        assertTrue(runCatching { repo.resetCredits("demo-mac", "codex") }.exceptionOrNull() is java.io.EOFException)
        assertEquals(1, reads)
    }

    @Test fun maintenanceNeverReplaysAfterServiceError() = runBlocking {
        MockWebServer().use { server ->
            val transport = HttpTransport(Gateway(server.url("/").toString()))
            val cards = "/api/v1/nodes/desktop/agents/cli/reset-credits"
            for (path in listOf("/api/v1/nodes/desktop/update", cards, "$cards/consume")) {
                val before = server.requestCount
                server.enqueue(MockResponse().setResponseCode(503).setHeader("Retry-After", "0"))
                server.enqueue(MockResponse().setBody("{}"))
                val error = runCatching {
                    if (path == cards) transport.send(path, "GET", null, emptyMap())
                    else transport.send(path, "POST", "{}", emptyMap())
                }.exceptionOrNull()
                assertEquals(before + 1, server.requestCount)
                assertEquals(503, (error as ApiFailure).status)
                transport.send("/read", "GET", null, emptyMap())
            }
        }
    }
}
