package com.paico.mobile

import com.google.gson.JsonElement
import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class ChatReplyTest {
    private val card = QuestionCard("item-decision", "Choice", "", "Details", emptyList(), version = 17)
    private val question = Message("assistant", "Choose", "q1", card, replyKind = "question")
    private val posts = mutableListOf<JsonObject>()
    private val repo = Repository(object : Endpoint by PreviewEndpoint(true) {
        override suspend fun request(path: String, method: String, body: JsonObject?): JsonElement {
            assertEquals("/api/v1/bots/bot/chat", path)
            assertEquals("POST", method)
            posts.add(requireNotNull(body))
            return json()
        }
    }, "fixture")

    private fun turn(message: Message) = LocalSend("account", Selection("bot", "session"), "text",
        emptyList(), false, null, false, null, 1L, reply = requireNotNull(message.replyTarget))

    @Test fun admissionLocksOnlyThisSessionAndSettlesOnlyConfirmedSource() {
        val send = turn(question)
        val outbox = LocalChatTurns().begin(send)
        assertTrue(outbox.sending(send.id))
        assertFalse(outbox.sending("other"))
        val failed = outbox.fail(send)
        assertFalse(failed.sending(send.id))
        assertNull(failed.begin(turn(question)).retry(send.key))
        val answer = send.bubble.copy(id = "answer", quote = MessageQuote(question.id, answered = true))
        val rows = listOf(question, question.copy(id = "other"))
        assertTrue(rows.withReceipt(answer.copy(quote = MessageQuote(question.id))).first().pendingAnswer)
        val accepted = rows.withReceipt(Message.from(answer.wire()))
        assertEquals("confirmed", accepted.first().card_status)
        assertTrue(accepted[1].pendingAnswer)
        val row = Conversation(send.id, "bot", messages = accepted)
        assertFalse(outbox.observe("account", listOf(row)).sending(send.id))
    }

    @Test fun retryOriginalVersion() = runBlocking {
        val send = turn(Message.from(question.wire()))
        send.post(repo)
        val retry = LocalChatTurns().begin(send).fail(send).retry(send.key)!!.second
        retry.post(repo)
        assertEquals(posts.first(), posts.last())
        assertEquals(json("session_id" to "session", "message" to "text", "quoted_message_id" to "q1",
            "delivery" to "queue", "expected_version" to 17, "client_message_id" to send.key), posts.first())
        assertTrue(posts.first()["expected_version"].asJsonPrimitive.isNumber)
        assertNotEquals(retry.reply, question.copy(question_card = card.copy(version = 18)).replyTarget)
    }

    @Test fun omitVersionUnlessItemQuestion() = runBlocking {
        listOf(question.copy(replyKind = "message"), question.copy(question_card = null),
            question.copy(question_card = card.copy(kind = "worker-decision"))).forEach {
            turn(it).post(repo)
            assertFalse(posts.last().has("expected_version"))
            assertFalse(posts.last().has("execute"))
            assertEquals("q1", posts.last().str("quoted_message_id"))
        }
        assertTrue(posts.first().has("attachment_ids"))
        val execution = turn(question.copy(replyKind = "message")).copy(execute = true)
        assertTrue(runCatching { execution.post(repo) }.exceptionOrNull() is IllegalArgumentException)
        assertEquals(3, posts.size)
    }

    @Test fun rejectInvalidQuestion() = runBlocking {
        val send = turn(question)
        listOf("5", 1.5, 7.0).forEach {
            val malformed = question.wire()
            malformed.obj("question_card")!!.add("version", gson.toJsonTree(it))
            assertFalse(Message.from(malformed).replyTarget!!.valid)
        }
        val attempts = listOf(null, 0L, -5L).map { turn(question.copy(question_card = card.copy(version = it))) } +
            listOf(send.copy(text = " "), send.copy(interrupt = true), send.copy(execute = true),
                send.copy(slots = listOf(AttachmentDraft("a", "a", 1, Attachment("a", "a", "text/plain", 1, "file", ""), false))))
        attempts.forEach { assertTrue(runCatching { it.post(repo) }.exceptionOrNull() is IllegalArgumentException) }
        assertTrue(posts.isEmpty())
    }

    @Test fun fileOnlyDraft() {
        val file = Attachment("f", "brief.pdf", "application/pdf", 48, "file", "")
        val local = DeviceFileRef("d", "Computer", "notes.txt", "/private/notes.txt", 25)
        val source = Message("user", "", "src", attachments = listOf(file.copy(deleting = true), file),
            localFiles = listOf(local), replyKind = "message")
        assertEquals("brief.pdf", source.draftQuoteText)
        assertEquals("caption", source.copy(text = "caption").draftQuoteText)
        assertEquals("notes.txt", source.copy(attachments = emptyList()).draftQuoteText)
        assertNull(source.copy(attachments = listOf(file.copy(filename = "/private/file")),
            localFiles = listOf(local.copy(name = ""))).draftQuoteText)
        assertNull(Message.from(json("role" to "user", "quote" to json("message_id" to source.id))).quote!!.content)
    }

    @Test fun inactiveAndLegacyCards() {
        val send = turn(question)
        fun row(id: String) = Conversation("session", "bot", "", listOf(send.bubble.copy(quote = MessageQuote(id))))
        assertTrue(send.matches(row("q1")))
        assertFalse(send.matches(row("q2")))
        listOf("confirmed", "pending", "expired", "canceled").forEach {
            assertNull(question.copy(card_status = it).replyTarget)
        }
        val legacy = question.copy(replyKind = null)
        assertNull(legacy.replyTarget)
        assertTrue(legacy.isPendingCard)
        assertNull(legacy.copy(question_card = card.copy(kind = "agent-approval")).replyTarget)
        assertEquals("Details", question.copy(text = "").transcriptText)
        val redacted = Message.from(json("role" to "user", "quote" to json("message_id" to "q1")))
        assertEquals(MessageQuote("q1"), redacted.quote)
        assertNull(redacted.replyToMessageId)
    }
}
