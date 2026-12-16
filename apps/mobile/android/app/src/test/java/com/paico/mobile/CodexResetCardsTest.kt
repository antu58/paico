package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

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
}
