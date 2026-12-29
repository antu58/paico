package com.paico.mobile

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class WebhooksTest {
    @Test fun independentDirectionsAndWriteOnlyCredentials() = runBlocking {
        val repo = Repository(PreviewEndpoint(true), "preview")
        val bot = "bot-2"
        val row = repo.saveConnector(bot, "", json("kind" to "webhook", "name" to "Release",
            "config" to json("outbound_enabled" to true, "target_url" to "https://example.org/release", "outbound_secret" to "outgoing")))
        assertFalse(row.has("inbound_secret"))
        val id = row.str("id")
        val started = repo.saveConnector(bot, id, json("config" to json("inbound_enabled" to true, "reply_callback" to true)))
        assertTrue(started.str("inbound_secret").isNotEmpty())
        val url = started.obj("config")!!.str("inbound_url")
        val rotated = repo.rotateConnectorSecret(bot, id, "new-provider-secret")
        assertEquals("new-provider-secret", rotated.str("inbound_secret"))
        assertEquals(url, rotated.obj("config")!!.str("inbound_url"))
        val public = repo.connectors(bot).single()
        assertTrue(public.config.str("has_outbound_secret").toBoolean())
        assertFalse(public.toString().contains("new-provider-secret"))
        val inbound = repo.saveConnector(bot, id, json("config" to json("outbound_enabled" to false, "outbound_secret" to "")))
        assertFalse(inbound.obj("config")!!.str("has_outbound_secret").toBoolean())
        val failure = runCatching { repo.saveConnector(bot, id, json("config" to json("inbound_enabled" to false))) }.exceptionOrNull() as ApiFailure
        assertEquals(400, failure.status)
        assertTrue(repo.connectors(bot).single().config.str("inbound_enabled").toBoolean())
    }

    @Test fun closingConnectorConversationRetainsItsHistoryAndTimestamp() = runBlocking {
        val preview = PreviewEndpoint(true)
        val repo = Repository(preview, "preview")
        val main = repo.topicPage("preview","bot-1","active",4,0).main
        assertEquals(main.id, preview.receivePreviewIM("c-1", "chat-team", "First message"))
        val history = repo.conversationMessages("s-1")
        val first = repo.closeConversation("s-1")
        assertEquals("feishu", first.connectorKind)
        assertTrue(first.closedAt.isNotBlank())
        assertEquals(first.closedAt, repo.closeConversation("s-1").closedAt)
        val next = preview.receivePreviewIM("c-1", "chat-team", "Next message")
        assertEquals(main.id, next)
        assertEquals(next, preview.receivePreviewIM("c-1", "chat-team", "Follow-up"))
        assertEquals(history, repo.conversationMessages("s-1"))
        assertEquals(first.closedAt, repo.load().sessions.single { it.id == "s-1" }.closedAt)
        assertTrue(WorkspaceEvent("1", "connector.updated", "c-1", json()).invalidatesWorkspace())
    }
}
