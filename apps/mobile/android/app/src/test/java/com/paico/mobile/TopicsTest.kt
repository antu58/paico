package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Test

class TopicsTest {
    private val main = Conversation("m", "b", userId = "u", isMain = true)
    private val topic = Conversation("t", "b", "Plan", userId = "u", isMain = false, topicStatus = "active")
    private fun split(state: String, id: String? = null) = json("proposal_id" to "p", "status" to state,
        "title" to "Plan", "context_summary" to "Scope", "session_id" to id)
    private fun card(state: String) = json("id" to "p", "role" to "assistant", "content" to "fallback",
        "topic_split" to split(state, "t".takeIf { state == "accepted" }))

    @Test fun closedTopicSummary() {
        val summary = topic.copy(topicStatus = null, closedAt = "2025-01-01T00:00:00Z")
        assertTrue(summary.mergeTopicState(topic).archivedSince(topic))
    }

    @Test fun archiveTransitionKeepsExplicitHistoryVisits() {
        val archived = topic.copy(topicStatus = "archived")
        assertTrue(archived.archivedSince(topic))
        assertFalse(archived.archivedSince(archived))
        assertFalse(topic.archivedSince(archived))
        assertFalse(archived.archivedSince(topic.copy(id = "other")))
    }

    @Test fun activityPinsMainWithoutChangingTheRecentPageOrLeakingAnotherSelection() {
        val rows = (1..5).map { topic.copy(id = "t$it") }
        val page = rows.take(4)
        fun list(current: Conversation? = null, pending: Conversation? = null) =
            activityRows("b", "u", main, page, current, pending)
        assertEquals(listOf(main) + page, list())
        assertEquals(listOf(main) + page, list(page.last()))
        assertEquals(listOf(main) + rows, list(rows.last()))
        assertEquals(page, rows.take(4))
        for (wrong in listOf(topic.copy(userId="other"),topic.copy(botId="peer"),
            topic.copy(deletingAt="now"),topic.copy(topicStatus="archived"))) {
            assertEquals(list(), list(wrong))
        }
        val draft = NewSessionDraft(SessionDraftKey("account", "b")).render()
        assertEquals(list() + draft, list(draft, draft))
        assertEquals(list(), list(main, draft.copy(botId="other")))
        assertEquals(listOf(main), activityRows("b","u",main, emptyList(), main, null))
    }

    @Test fun archivedActivityRows() {
        val old = topic.copy(topicStatus = "archived")
        val selected = old.copy(id = "selected")
        val page = listOf(old, main, topic, old.copy(id = "foreign", userId = "other"),
            old.copy(id = "peer", botId = "other"), old.copy(id = "removed", deletingAt = "now"))
        fun rows(current: Conversation) = activityRows("b", "u", main, page, current,
            NewSessionDraft(SessionDraftKey("account", "b")).render(), archived = true)
        assertEquals(listOf(old), rows(old))
        assertEquals(listOf(old), rows(selected.copy(userId = "other")))
        assertEquals(listOf(old, selected), rows(selected))
        assertEquals(listOf(old), rows(selected.copy(topicStatus = "active")))
    }

    @Test fun emptyCollaborationTitle() {
        val old = topic.copy(id = "old", collaborationId = "c").wire()
        for (title in listOf("", " ", null)) {
            old.addProperty("title", title)
            val page = TopicPage.from(json("main_session" to main.wire(), "has_more" to false,
                "items" to listOf(old, topic.wire())), "u", "b", "active")
            assertEquals(listOf("old", "t"), page.items.map { it.id })
        }
    }

    @Test fun stableIdentityAndServerOrder() {
        assertTrue(TopicPage.from(json("main_session" to main.wire(), "items" to null, "has_more" to false),
            "u", "b", "active").items.isEmpty())
        for (count in listOf(0, 1, 4, 5, 32)) {
            val items = (0 until count).map { topic.copy(id = "t$it", unreadCount = it, status = "running") }
            val page = TopicPage.from(json("main_session" to main.wire(), "has_more" to false,
                "items" to items.map { it.wire() }), "u", "b", "active")
            assertEquals(items.take(4), page.items.take(4))
            assertEquals(main, page.main)
        }
        for (invalid in listOf(main, topic.copy(isMain = null), topic.copy(botId = "x"),
            topic.copy(topicStatus = null), topic.copy(topicStatus = "archived"), topic.copy(connectorKind = "webhook"))) {
            assertTrue(runCatching { TopicPage.from(json("main_session" to main.wire(), "has_more" to false,
                "items" to listOf(invalid.wire())), "u", "b", "active") }.isFailure)
        }
        assertFalse(main.copy(preview = "hello").hasTitleTarget("u"))
        assertFalse(topic.copy(topicStatus = "archived", preview = "hello").hasTitleTarget("u"))
        assertTrue(topic.hasTitleTarget("u"))
        assertTrue("   😄".trim().validTopicTitle())
        assertTrue("😄".repeat(60).validTopicTitle())
        assertFalse("😄".repeat(61).validTopicTitle())
        assertFalse("  ".validTopicTitle())
    }

    @Test fun terminalUpdatesAndMalformedCards() {
        val pending = Message.from(card("pending"))
        assertTrue(pending.topicCard is TopicCard.Split)
        val previous = Workspace(sessions = listOf(main.copy(messages = listOf(pending))))
        val result = mergeWorkspace(previous, json("sessions" to listOf(main.wire().apply {
            add("messages", gson.toJsonTree(listOf(card("accepted"), card("accepted"))))
            add("changed_message_ids", gson.toJsonTree(listOf("p")))
        })))
        val accepted = result.sessions.single().messages.single().topicCard as TopicCard.Split
        assertEquals("t", accepted.sessionId)
        for (row in listOf(card("pending").apply { addProperty("id", "x") }, card("unknown"),
            card("accepted").apply { getAsJsonObject("topic_split").remove("session_id") },
            card("pending").apply { getAsJsonObject("topic_split").add("title", json()) },
            card("declined").apply { addProperty("role", "user") })) {
            assertNull(Message.from(row).topicCard)
            assertEquals("fallback", Message.from(row).text)
        }
    }

    @Test fun rejectedActionsCannotBeRevivedByReorderedSnapshots() {
        val original = main.copy(messages = listOf(Message.from(card("pending"))))
        for (state in listOf("accepted", "declined", "expired")) {
            val terminal = main.copy(messages = listOf(Message.from(card(state))))
            assertEquals(state, (terminal.messages.single().topicCard as TopicCard.Split).status)
            assertEquals(terminal, original.mergeTopicState(terminal))
            assertEquals(terminal, terminal.mergeTopicState(original))
            val focus = original.copy(window = MessageWindow(original.messages, "", ""))
            assertEquals(terminal.messages, focus.mergeTopicState(terminal).visibleMessages)
            val closed = main.copy(window = MessageWindow(terminal.messages, "", ""))
            assertEquals(terminal.messages, original.mergeTopicState(closed).messages)
            val delta = original.wire().apply { add("changed_message_ids", gson.toJsonTree(listOf("p"))) }
            val replay = mergeWorkspace(Workspace(sessions = listOf(closed)), json("sessions" to listOf(delta)))
            assertEquals(terminal.messages, replay.sessions.single().visibleMessages)
        }
        val archived = topic.copy(topicStatus = "archived")
        val generic = topic.copy(topicStatus = null)
        assertEquals(archived, generic.mergeTopicState(archived))
        assertEquals(topic, topic.mergeTopicState(archived))
        assertEquals(generic, generic.mergeTopicState(archived.copy(botId = "x")))
    }

    @Test fun splitFencesOnlyItsOwnLiveDraft() {
        val proposal = Message.from(card("pending")).copy(activityTurnId = "split")
        val live = Message("assistant", "再确认一次？", "live", turnId = "split")
        assertEquals(listOf(proposal), chatTimeline(listOf(proposal), live))
        assertEquals(2, chatTimeline(listOf(proposal), live.copy(turnId = "next")).size)
        assertEquals(2, chatTimeline(listOf(proposal.copy(topicCard = null)), live).size)
    }

    @Test fun lateCreationNeverReopensAnArchivedTopic() {
        assertEquals(topic, topic.creationTarget(null))
        assertEquals(topic, topic.creationTarget(topic.copy(topicStatus = null)))
        val renamed = topic.copy(title = "Latest")
        assertEquals(renamed, topic.creationTarget(renamed))
        val created = topic.copy(messages = listOf(Message("assistant", "Context", "c")), beforeCursor = "")
        assertEquals(created.copy(title = renamed.title), created.creationTarget(renamed))
        val populated = renamed.copy(messages = listOf(Message("assistant", "Latest", "r")), beforeCursor = "")
        assertEquals(populated, created.creationTarget(populated))
        for (blocked in listOf(topic.copy(topicStatus = "archived"), topic.copy(botId = "other"),
            topic.copy(userId = "other"), topic.copy(isMain = true), topic.copy(deletingAt = "now"))) {
            assertNull(topic.creationTarget(blocked))
        }
    }

    @Test fun directedCardsRequireTypedFieldsAndDoNotGrantActions() {
        val directed = json("id" to "ask", "role" to "assistant", "content" to "fallback",
            "topic_message" to json("source_session_id" to "s", "source_bot_id" to "b", "ask" to true))
        val parsed = Message.from(directed)
        assertEquals(TopicCard.Directed("s", "b", true, null), parsed.topicCard)
        assertFalse(parsed.isPendingCard)
        assertFalse(parsed.pendingWorkspaceAction)
        directed.getAsJsonObject("topic_message").addProperty("ask", "true")
        assertNull(Message.from(directed).topicCard)
        val context = json("id" to "context", "role" to "assistant", "topic_context" to
            json("source_session_id" to "m", "proposal_id" to "p", "context_summary" to "Scope"))
        assertEquals(TopicCard.Context("m", "p", "Scope"), Message.from(context).topicCard)
        context.add("topic_split", split("pending"))
        assertNull(Message.from(context).topicCard)
    }

    @Test fun pageWriteAndDeclineUseExactRoutesAndTitles() = runBlocking {
        val gateway = Gateway("https://gateway.example.org")
        val store = MemorySessionStore().apply {
            value = TokenSession("fixture", "test@example.test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
        }
        val requests = mutableListOf<String>()
        val auth = AuthClient(gateway, store, Transport { path, method, body, headers ->
            assertEquals("Bearer fixture", headers["Authorization"])
            requests.add("$method $path")
            when (method) {
                "GET" -> HttpReply(json("main_session" to main.wire(), "items" to emptyList<Any>(), "has_more" to false))
                "PATCH" -> {
                    assertEquals("""{"status":"archived"}""", body)
                    HttpReply(topic.copy(topicStatus = "archived").wire())
                }
                "POST" -> if (path.endsWith("topics")) {
                    assertEquals("""{"title":"Plan"}""", body)
                    HttpReply(topic.wire(), 201)
                } else {
                    assertEquals("""{"proposal_id":"p","decision":"decline"}""", body)
                    HttpReply(json("topic_split" to split("declined")))
                }
                else -> error("Unexpected request")
            }
        })
        auth.restore()
        val repo = Repository(auth, "")
        assertEquals(main, repo.topicPage("u", "b", "archived", 30, 30).main)
        assertEquals(topic, repo.createTopic("u", "b", " Plan "))
        assertEquals("archived", repo.changeTopic("u", topic, "archived").topicStatus)
        assertNull(repo.decideTopic("u", main, "p", null).second)
        assertTrue(runCatching { repo.changeTopic("u", main, "archived") }.isFailure)
        assertTrue(runCatching { repo.createTopic("u", "b", "  ") }.isFailure)
        assertTrue(runCatching { repo.decideTopic("u", topic, "p", "Plan") }.isFailure)
        assertEquals(listOf("GET /api/v1/bots/b/topics?status=archived&limit=30&offset=30",
            "POST /api/v1/bots/b/topics", "PATCH /api/v1/sessions/t/topic", "POST /api/v1/sessions/m/topic-split"), requests)
    }

    @Test fun exactStatusBoundReceiptAndNoReplay() = runBlocking {
        val gateway = Gateway("https://gateway.example.org")
        val store = MemorySessionStore()
        fun session(token: String) = TokenSession(token, "test@example.test", Long.MAX_VALUE, gateway.transport, gateway.clientId)
        store.value = session("before")
        var failures = 0
        var responseCode = 200
        var response = topic
        val received = CompletableDeferred<Unit>()
        val finish = CompletableDeferred<Unit>()
        var hold = false
        val auth = AuthClient(gateway, store, Transport { path, method, body, headers ->
            assertEquals("Bearer before", headers["Authorization"])
            assertEquals("/api/v1/sessions/m/topic-split", path)
            assertEquals("POST", method)
            assertEquals(json("proposal_id" to "p", "decision" to "accept", "title" to "Plan"),
                gson.fromJson(body, JsonObject::class.java))
            failures++
            if (hold) { received.complete(Unit); finish.await() }
            if (responseCode == 409) throw ApiFailure(409)
            HttpReply(json("topic_split" to split("accepted", "t"), "session_id" to "t", "session" to response.wire()), responseCode)
        })
        auth.restore()
        val repo = Repository(auth, "")
        suspend fun request() = repo.decideTopic("u", main, "p", " Plan ")
        for (code in listOf(201, 202, 409)) {
            responseCode = code
            assertTrue(runCatching { request() }.isFailure)
        }
        assertEquals(3, failures)
        responseCode = 200
        for (bad in listOf(topic.copy(id = "x"), topic.copy(userId = "x"), topic.copy(botId = "x"), main)) {
            response = bad
            assertTrue(runCatching { request() }.isFailure)
        }
        response = topic
        assertEquals(topic, request().second)
        hold = true
        val late = async { runCatching { request() } }
        received.await()
        auth.clearSession()
        store.value = session("after")
        auth.restore()
        finish.complete(Unit)
        assertTrue(late.await().isFailure)
        assertTrue(runCatching { request() }.isFailure)
    }
}
