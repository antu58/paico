package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.commonmark.ext.gfm.tables.TableBlock
import org.commonmark.node.FencedCodeBlock
import org.commonmark.node.Heading
import org.commonmark.node.OrderedList
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class AuditClosureTest {
    private data class Call(val path: String, val method: String, val body: JsonObject?)
    private class Fixture(private val preview: PreviewEndpoint = PreviewEndpoint(true)) : Endpoint by preview {
        val calls = mutableListOf<Call>()
        override suspend fun request(path: String, method: String, body: JsonObject?): com.google.gson.JsonElement {
            calls.add(Call(path, method, body?.deepCopy()))
            return preview.request(path, method, body)
        }
    }

    @Test fun workerSnapshotsAndTerminalCardsDecodeIndependentlyOfSessionNeedsYou() {
        val statuses = listOf("queued", "running", "succeeded", "failed", "canceled")
        val workers = statuses.map { status -> json("id" to "w-$status", "status" to status,
            "summary" to if (status == "succeeded") "done" else null,
            "error" to if (status == "failed") "failure" else null, "updated_at" to "2026-12-06T00:00:00Z") }
        val row = json("id" to "s", "bot_id" to "b", "needs_you" to false,
            "worker_ids" to statuses.map { "w-$it" }, "workers" to workers,
            "messages" to listOf(json("id" to "card", "role" to "assistant", "content" to "Task",
                "card_status" to "confirmed", "execution_route" to json("status" to "ready", "message" to "Task"),
                "worker_ids" to statuses.map { "w-$it" }, "workers" to workers)))
        val session = Conversation.from(row)
        assertEquals(statuses, session.workers.map { it.status })
        assertEquals(session.workers, session.messages.single().workers)
        assertEquals("done", session.workers[2].summary)
        assertEquals("failure", session.workers[3].error)
        assertFalse(session.pendingConfirmation(session.messages.single()))
        assertEquals(session, Conversation.from(session.wire()))
    }

    @Test fun itemRemainsActionableAfterFollowupAndAllHistoricalCardsStayClosed() {
        val message = Message("assistant", "Decision", "item", item_id = "i")
        val item = WorkItem("i", "Decision", status = "needs-you")
        val session = Conversation("s", "b", messages = listOf(message, Message("user", "Follow-up", "u"),
            Message("assistant", "Answer", "a")), needsYou = false)
        assertTrue(session.pendingItem(message, item))
        assertFalse(session.pendingItem(message, item.copy(status = "done")))
        listOf("confirmed", "canceled", "expired").forEach { assertFalse(session.pendingItem(message.copy(card_status = it), item)) }
        val route = ExecutionRoute("node_offline", "Choose again", options = listOf(RouteOption("cloud", "Cloud", true, listOf("codex"))))
        val older = Message("assistant", "Old", "old", execution_route = route, card_status = "expired")
        val current = Message("assistant", "New", "new", execution_route = route)
        val routeSession = session.copy(messages = listOf(older, current))
        assertFalse(routeSession.pendingConfirmation(older))
        assertTrue(routeSession.pendingConfirmation(current))
        assertTrue(routeSession.copy(status = "running").pendingConfirmation(current))
    }

    @Test fun canceledExecutionAndRelationUseExactWireContracts() = runBlocking {
        val fixture = Fixture()
        val repo = Repository(fixture, "test")
        val session = repo.createConversation("bot-1")
        repo.chat("bot-1", "Execute", session.id, execute = true)
        val route = repo.conversationMessages(session.id).last()
        repo.cancelExecution(session.id, route)
        assertEquals(Call("/api/v1/sessions/${session.id}/execution", "POST", json("confirm" to false, "task_id" to route.decisionTaskId, "activity_id" to route.id)), fixture.calls.last())
        assertEquals("canceled", repo.conversationMessages(session.id).first { it.execution_route != null }.card_status)
        val relation = repo.conversationMessages("s-5").first()
        repo.confirmProjectRelation("s-5", relation, "skip")
        assertEquals(Call("/api/v1/sessions/s-5/project-relation", "POST",
            json("proposal_id" to "proposal-preview", "choice" to "skip", "task_id" to relation.decisionTaskId, "activity_id" to relation.id)), fixture.calls.last())
        assertEquals("canceled", repo.conversationMessages("s-5").first().card_status)
        val group = repo.conversationMessages("s-audit-group").first()
        repo.cancelQuestion("s-audit-group", group)
        assertEquals(Call("/api/v1/sessions/s-audit-group/group-question", "POST",
            json("confirm" to false, "task_id" to group.decisionTaskId, "activity_id" to group.id)), fixture.calls.last())
        assertEquals("canceled", repo.conversationMessages("s-audit-group").first().card_status)
    }

    @Test fun routeConflictCanSelectAnotherDeviceWithoutPostingTaskAgain() = runBlocking {
        val fixture = Fixture()
        val repo = Repository(fixture, "test")
        val session = repo.createConversation("bot-1")
        repo.chat("bot-1", "Stable original task", session.id, execute = true)
        val conflict = repo.confirmExecution(session.id, repo.conversationMessages(session.id).last(), ExecutionConfirmation("demo-no-cli"))!!
        assertEquals("agent_unavailable", conflict.status)
        assertNull(conflict.engine)
        assertTrue(conflict.options.orEmpty().any { it.id == "cloud" && it.online })
        val previousSize = repo.conversationMessages(session.id).size
        assertNull(repo.confirmExecution(session.id, repo.conversationMessages(session.id).last(), ExecutionConfirmation("cloud")))
        val history = repo.conversationMessages(session.id)
        assertEquals(1, history.count { it.role == "user" })
        assertEquals("Stable original task", history.first().text)
        assertEquals("expired", history.first { it.execution_route != null }.card_status)
        assertTrue(history.any { it.execution_route != null && it.card_status == "confirmed" })
        assertEquals(previousSize + 1, history.size)
        val card = history.last()
        assertEquals("assistant", card.role)
        assertTrue(card.workers.any { it.status == "succeeded" })
        assertEquals("", card.text)
    }

    @Test fun profileOnlyPatchesDirtyFieldsAndMountsAreIndependent() = runBlocking {
        val fixture = Fixture()
        val repo = Repository(fixture, "test")
        val initial = repo.load().bots.single { it.id == "bot-1" }
        repo.saveBot(initial.copy(summary = "Other device changed introduction"), initial)
        repo.removeBotSkill(initial.id, "skill-1")
        repo.saveBot(initial.copy(name = "Edited locally"), initial)
        assertEquals(json("name" to "Edited locally"), fixture.calls.last().body)
        val saved = repo.load().bots.single { it.id == initial.id }
        assertEquals("Other device changed introduction", saved.summary)
        assertTrue(saved.skills.isEmpty())
        repo.addBotSkill(saved.id, "skill-1")
        assertEquals(Call("/api/v1/bots/bot-1/skills", "POST", json("skill_id" to "skill-1")), fixture.calls.last())
        assertTrue(repo.load().skills.none { it.builtin })
        val personal = repo.saveSkill(Skill("", "project-bootstrap", content = "# Personal"), null)
        val secretary = repo.load().secretary!!
        repo.addBotSkill(secretary.id, personal)
        assertTrue(personal in repo.load().secretary!!.skills)
        repo.removeBotSkill(secretary.id, personal)
        assertFalse(personal in repo.load().secretary!!.skills)
    }

    @Test fun draftsAreServerOwnedAndRetryKeepsOriginalMessageAndAttachment() = runBlocking {
        val preview = PreviewEndpoint(true)
        val first = Repository(preview, "a")
        val second = Repository(preview, "b")
        val session = first.createConversation("bot-1")
        val bytes = "draft".toByteArray()
        val draft = first.uploadAttachment("bot-1", session.id, "draft.txt", "text/plain", bytes, "same-upload")
        assertEquals(draft, first.uploadAttachment("bot-1", session.id, "draft.txt", "text/plain", bytes, "same-upload"))
        assertEquals(listOf(draft), second.load().sessions.single { it.id == session.id }.draft_attachments)
        assertEquals(listOf(draft), second.conversationHistory(session.id).second)
        assertTrue(second.load().sessions.single { it.id == session.id }.needsDeleteConfirmation)
        second.deleteAttachment(draft.id)
        assertTrue(first.conversationHistory(session.id).second.isEmpty())
        val failed = first.conversationMessages("s-audit-failed").single()
        assertEquals("failed", failed.status)
        assertTrue(failed.error.isNotBlank())
        first.retryMessage("s-audit-failed", failed.id)
        first.retryMessage("s-audit-failed", failed.id)
        val messages = first.conversationMessages("s-audit-failed")
        assertEquals(2, messages.size)
        assertEquals(failed.id, messages.first().id)
        assertEquals(failed.attachments, messages.first().attachments)
        assertEquals("sent", messages.first().status)
        assertFalse(first.load().sessions.any { it.id == session.id })
    }

    @Test fun anotherMemberCannotChangeAnExistingConnector() = runBlocking {
        val repo = Repository(Fixture(), "test")
        val before = repo.connectors("bot-1")
        val error = runCatching { repo.saveConnector("bot-2", "c-1", json("name" to "Changed")) }.exceptionOrNull() as ApiFailure
        assertEquals(404, error.status)
        assertEquals(before, repo.connectors("bot-1"))
    }

    @Test fun deletionFlagsAndStableOrderingForOldMessages() {
        val now = Instant.parse("2026-12-06T00:00:00Z")
        val ordinary = Conversation("b", "bot", lastMessageAt = now.minusSeconds(180000).toString())
        val equal = ordinary.copy(id = "a", updatedAt = now.minusSeconds(2).toString())
        val deleting = Attachment("d", "draft", "text/plain", 1, "file", "/api/v1/attachments/d/content", deleting = true)
        assertTrue(ordinary.copy(draft_attachments = listOf(deleting)).needsDeleteConfirmation)
        assertTrue(ordinary.copy(messages = listOf(Message("user", "", attachment_count = 1))).needsDeleteConfirmation)
        assertFalse(ordinary.needsDeleteConfirmation)
        assertEquals(listOf("a", "b"), visibleConversations(listOf(ordinary, equal)).map { it.id })
    }

    @Test fun markdownParsesBlocksAndOnlyAllowsSafeWebLinks() {
        val doc = parseMarkdown("# Heading\n\n1. **bold**\n2. _italic_\n\n| A | B |\n| - | - |\n| X | Y |\n\n```text\ncode\n```")
        val blocks = generateSequence(doc.firstChild) { it.next }.toList()
        assertTrue(blocks[0] is Heading)
        assertTrue(blocks[1] is OrderedList)
        assertTrue(blocks[2] is TableBlock)
        assertTrue(blocks[3] is FencedCodeBlock)
        assertEquals("https://example.org/docs", safeMarkdownUrl("https://example.org/docs"))
        listOf("javascript:alert(1)", "file:///etc/passwd", "intent://bad", "/relative", "//example.org",
            "https://user@example.org", "https://example.org/\n").forEach { assertNull(safeMarkdownUrl(it)) }
    }
}
