package com.skiff.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant
import java.util.Locale
import java.net.URLDecoder

internal class MemorySessionStore : SessionStore {
    var value: TokenSession? = null
    override fun read() = value
    override fun write(session: TokenSession) { value = session }
    override fun clear() { value = null }
}

class CoreTest {
    @Test fun pkceRfc7636Vector() {
        assertEquals("E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
            pkceChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"))
    }
    @Test fun gatewayCanonicalAndValidation() {
        val gateway = Gateway("http://10.0.2.2:28130/", "skiff-local-cli")
        assertEquals("http://10.0.2.2:28130", gateway.transport)
        assertEquals("http://127.0.0.1:28130/skiff/callback", gateway.redirect)
        assertEquals("http://127.0.0.1:28130/api/skiff", gateway.resource)
        assertEquals("127.0.0.1:28130", gateway.hostHeader)
        assertNull(Gateway("https://example.com").hostHeader)
        listOf("file:///tmp", "http://name:pass@example.com", "https://example.com/api", "http://x?a=b").forEach {
            assertTrue(runCatching { Gateway(it) }.isFailure)
        }
    }
    @Test fun defaultGatewayAndOidcDeriveFromOrigin() {
        val gateway = Gateway()
        assertEquals(BuildConfig.DEFAULT_GATEWAY_ORIGIN, gateway.transport)
        assertEquals("skiff-client", gateway.clientId)
        val origin = gateway.canonical
        if (origin == gateway.transport) assertNull(gateway.hostHeader)
        assertEquals("$origin/api/skiff", gateway.resource)
        assertEquals("$origin/skiff/callback", gateway.redirect)
        val testId = if (BuildConfig.UI_TEST_STORAGE) BuildConfig.APPLICATION_ID else BuildConfig.APPLICATION_ID + ".uitest"
        assertEquals(testId, EXPECTED_UI_TEST_APP_ID)
        val custom = Gateway("https://self-hosted.example:9443/", "custom-client")
        assertEquals("https://self-hosted.example:9443/api/skiff", custom.resource)
        assertEquals("https://self-hosted.example:9443/skiff/callback", custom.redirect)
        assertEquals("custom-client", LoginChallenge.create("a@b").parameters(custom)["client_id"])
        assertTrue(runCatching { Gateway(clientId = " ") }.isFailure)
    }
    @Test fun officialGatewayClearsMismatchedSavedSessionWithoutNetwork() = runBlocking {
        val official = Gateway()
        val store = MemorySessionStore()
        val never = Transport { _, _, _, _ -> error("Foreign credentials must not be sent") }
        for (previous in listOf(Gateway("https://self-hosted.example:9443", "self-hosted-client"),
            Gateway("http://10.0.2.2:28130", "skiff-local-cli"), Gateway(clientId = "other-client"))) {
            store.write(TokenSession("secret", "a@b", Long.MAX_VALUE, previous.transport, previous.clientId,
                "refresh-secret", Long.MAX_VALUE))
            assertNull(AuthClient(official, store, never).restore())
            assertNull(store.read())
        }
    }
    @Test fun cloudStorageFieldsSupportLargeValuesAndOlderServers() {
        val cloud = json("node_id" to "cloud", "name" to "Cloud", "online" to true,
            "engines" to listOf("pi"), "storage_used_bytes" to 0L, "storage_quota_bytes" to 100_000_000_000L)
        val node = Node.from(cloud)
        assertEquals(0L, node.storage_used_bytes)
        assertEquals(100_000_000_000L, node.storage_quota_bytes)
        cloud.addProperty("storage_used_bytes", 5_000_000_000L)
        assertEquals(5_000_000_000L, Node.from(cloud).storage_used_bytes)
        cloud.remove("storage_used_bytes"); cloud.remove("storage_quota_bytes")
        assertNull(Node.from(cloud).storage_used_bytes)
        assertNull(Node.from(cloud).storage_quota_bytes)
        cloud.addProperty("storage_used_bytes", -1)
        cloud.add("storage_quota_bytes", com.google.gson.JsonNull.INSTANCE)
        assertNull(Node.from(cloud).storage_used_bytes)
        assertNull(Node.from(cloud).storage_quota_bytes)
    }
    @Test fun callbackRejectsStateAndRedirectMismatch() {
        val gw = Gateway(Gateway.DEFAULT)
        val pending = LoginChallenge.create("TEST@example.com")
        assertEquals("test@example.com", pending.identifier)
        assertTrue(pending.verifier.length in 43..128)
        assertNotEquals(pending.state, pending.nonce)
        assertEquals("S256", pending.parameters(gw)["code_challenge_method"])
        fun reply(state: String, redirect: String) = json("redirect_uri" to redirect, "response_parameters" to mapOf("state" to state, "code" to "valid"))
        assertEquals("valid", pending.authorizationCode(reply(pending.state, gw.redirect), gw))
        assertTrue(runCatching { pending.authorizationCode(reply("bad", gw.redirect), gw) }.isFailure)
        assertTrue(runCatching { pending.authorizationCode(reply(pending.state, "https://wrong.example"), gw) }.isFailure)
    }
    @Test fun fullOidcBearerRestoreAndLogout() = runBlocking {
        val gw = Gateway("https://skiff.example")
        val store = MemorySessionStore()
        var state = ""; var challenge = ""
        fun fields(raw: String) = raw.split("&").associate { pair ->
            pair.substringBefore("=") to URLDecoder.decode(pair.substringAfter("="), "UTF-8")
        }
        val transport = Transport { path, method, body, headers ->
            when {
                path.startsWith("/oauth2/authorize?") -> {
                    val p = fields(path.substringAfter('?'))
                    state = p.getValue("state"); challenge = p.getValue("code_challenge")
                    assertEquals(gw.resource, p["resource"])
                    assertEquals("openid profile skiff.access", p["scope"])
                    HttpReply(json("login_challenge" to "challenge-id"))
                }
                path == "/login/codes" -> {
                    assertEquals("tester@example.com", gson.fromJson(body, JsonObject::class.java).str("identifier"))
                    assertEquals(gw.canonical, headers["Origin"])
                    HttpReply(json())
                }
                path == "/login" -> {
                    assertEquals("123456", gson.fromJson(body, JsonObject::class.java).str("verification_code"))
                    HttpReply(json("redirect_uri" to gw.redirect, "response_parameters" to mapOf("state" to state, "code" to "auth-code")))
                }
                path == "/oauth2/token" -> {
                    val p = fields(body!!)
                    assertEquals("authorization_code", p["grant_type"])
                    assertEquals(challenge, pkceChallenge(p.getValue("code_verifier")))
                    HttpReply(json("access_token" to "access", "expires_in" to 3600))
                }
                path == "/api/logout" -> HttpReply(json())
                path == "/api/me" -> {
                    assertEquals("Bearer access", headers["Authorization"])
                    HttpReply(json("subject" to "subject", "user_id" to "user"))
                }
                else -> error("Unexpected request")
            }
        }
        val auth = AuthClient(gw, store, transport)
        auth.sendCode("tester@example.com")
        val session = auth.login("tester@example.com", "123456")
        assertTrue(session.valid())
        assertEquals(session, store.value)
        assertEquals("user", auth.request("/api/me").asJsonObject.str("user_id"))
        val restarted = AuthClient(gw, store, transport)
        assertEquals(session, restarted.restore())
        restarted.logout()
        assertNull(store.value)
        assertNull(AuthClient(gw, store, transport).restore())
        Unit
    }
    @Test fun wrongOriginAndExpiredTokenClearedAndRefreshRenewed() = runBlocking {
        val gateway = Gateway("https://skiff.example")
        val store = MemorySessionStore()
        val never = Transport { _,_,_,_ -> error("Unexpected network request") }
        store.value = TokenSession("access", "a@b", 1000, gateway.transport, gateway.clientId)
        assertNull(AuthClient(gateway, store, never).restore())
        store.value = TokenSession("access", "a@b", Long.MAX_VALUE, "https://other.example", gateway.clientId)
        assertNull(AuthClient(gateway, store, never).restore())
        store.value = TokenSession("old", "a@b", 1, gateway.transport, gateway.clientId,
            "refresh", Long.MAX_VALUE)
        val renew = Transport { path, method, body, _ ->
            assertEquals("/oauth2/token", path); assertEquals("POST", method)
            assertTrue(body!!.contains("grant_type=refresh_token"))
            HttpReply(json("access_token" to "new", "expires_in" to 3600, "refresh_token" to "renew"))
        }
        assertEquals("new", AuthClient(gateway, store, renew).restore()!!.token)
        assertEquals("new", store.value!!.token)
    }
    @Test fun displaySettingsImmediateStateAndSystem() {
        assertEquals(Language.system, DisplaySettings().language)
        assertEquals(Appearance.system, DisplaySettings().appearance)
        assertTrue(DisplaySettings().english(Locale.US)); assertFalse(DisplaySettings().english(Locale.SIMPLIFIED_CHINESE))
        assertFalse(DisplaySettings(Language.zh).english(Locale.US)); assertTrue(DisplaySettings(Language.en).english(Locale.CHINA))
        assertTrue(DisplaySettings().dark(true)); assertFalse(DisplaySettings(appearance = Appearance.light).dark(true))
        assertTrue(DisplaySettings(appearance = Appearance.dark).dark(false))
    }
    @Test fun apiWireAndNullableGroup() {
        val p = json("name" to "P", "group_id" to null)
        assertTrue(p.has("group_id")); assertTrue(p.get("group_id").isJsonNull)
        val wire = json("id" to "s", "bot_id" to "b", "title" to "t", "status" to "running", "unread_count" to 2,
            "has_unread" to false, "needs_you" to true, "last_message_at" to "2026-12-05T12:00:00Z")
        val s = Conversation.from(wire)
        assertTrue(s.unread); assertTrue(s.needsYou); assertEquals(1, s.priority)
        assertEquals("b", s.botId)
    }
    @Test fun previewCrudAndSkillReferencesProtected() = runBlocking {
        val r = Repository(PreviewEndpoint(true), "preview@test")
        var w = r.load()
        assertEquals(1, w.needsYou)
        val skill = w.skills.first()
        try { r.deleteSkill(skill.id); fail("Must require reference confirmation") }
        catch (e: SkillReferences) { assertEquals(w.bots.filter { skill.id in it.skills }.map { it.name }, e.names) }
        assertEquals(w.skills, r.load().skills)
        r.deleteSkill(skill.id, true)
        w = r.load()
        assertTrue(w.skills.none { it.id == skill.id })
        assertTrue(w.bots.all { skill.id !in it.skills })
        val member = r.createMember("Document archive assistant")
        assertFalse(member.protected)
        assertTrue(member.project_relations.isEmpty())
        r.saveBot(member.copy(name = "Archive", summary = "Organizes documents"), member)
        assertEquals("Organizes documents", r.load().bots.single { it.id == member.id }.summary)
        val id = r.saveProject(Project("", "Document archive", members = listOf(ProjectMember(member.id, relation_description = "Organizes docs"))))
        val project = r.load().projects.single { it.id == id }
        assertTrue(project.node_ids.isEmpty())
        assertEquals(listOf(member.id), project.bot_ids)
        Unit
    }
    @Test fun previewSessionEndpointsReadDeleteAndChat() = runBlocking {
        val r = Repository(PreviewEndpoint(true), "preview@test")
        val w = r.load()
        var book = SessionBook(r.load().sessions)
        assertTrue(book.sessions.any { it.unread && it.needsYou })
        val old = book.sessions.first { it.unread }
        r.markRead(old.id)
        book = SessionBook(r.load().sessions)
        assertFalse(book.sessions.first { it.id == old.id }.unread)
        assertTrue(book.sessions.first { it.id == old.id }.needsYou)
        r.resetConversationState(old.id, needsYou = false)
        assertFalse(SessionBook(r.load().sessions).sessions.first { it.id == old.id }.needsYou)
        r.resetConversationState(old.id, needsYou = true)
        r.chat(old.botId, "confirmed", old.id)
        // A follow-up message does not settle an item that still needs a decision.
        assertTrue(SessionBook(r.load().sessions).sessions.first { it.id == old.id }.needsYou)
        val running = book.sessions.first { it.status == "running" }
        r.resetConversationState(running.id, status = "idle")
        assertEquals("idle", SessionBook(r.load().sessions).sessions.first { it.id == running.id }.status)
        val new = r.createConversation(w.bots.first().id)
        assertTrue(r.chat(new.botId, "hello", new.id).contains("hello"))
        book = SessionBook(r.load().sessions)
        assertTrue(book.sessions.first { it.id == new.id }.unread)
        assertEquals(listOf("user","assistant"), r.conversationMessages(new.id).map { it.role })
        r.markRead(new.id)
        r.deleteConversation(new.id)
        assertFalse(SessionBook(r.load().sessions).sessions.any { it.id == new.id })
    }
    @Test fun personalWorkspaceIndependentMembersAndProjectLifecycle() = runBlocking {
        val r = Repository(PreviewEndpoint(true), "preview@test")
        var w = r.load()
        assertTrue(requireNotNull(w.secretary).protected)
        assertEquals(1, w.bots.count { it.protected })
        assertTrue(w.bots.all { it.project_id == null && it.group_id == null })
        assertTrue(runCatching { r.deleteBot(w.secretary!!) }.isFailure)
        val initialIds = w.bots.map { it.id }.toSet()
        val member = w.bots.single { it.id == "bot-2" }
        val session = r.createConversation(member.id)
        val projectId = r.saveProject(Project("", "Reference", context_note = "# Shared\n- Markdown",
            members = listOf(ProjectMember(member.id, relation_description = "Reviews documents"))))
        w = r.load()
        val project = w.projects.single { it.id == projectId }
        assertTrue(project.code.startsWith("P-"))
        assertEquals("# Shared\n- Markdown", project.context_note)
        assertEquals("Reviews documents", project.members.single().relation_description)
        assertEquals(initialIds, w.bots.map { it.id }.toSet())
        assertTrue(w.bots.single { it.id == member.id }.project_relations.any { it.code == project.code })
        r.saveProject(project.copy(name = "Renamed", context_note = "New notes"))
        assertEquals(project.code, r.load().projects.single { it.id == project.id }.code)
        r.memberRel("project", project.id, member.id, "Updated responsibility")
        assertEquals("Updated responsibility", r.load().projects.single { it.id == project.id }.members.single().relation_description)
        val groupId = r.saveGroup(Group("", "", project_ids = listOf(project.id)))
        w = r.load()
        val group = w.groups.single { it.id == groupId }
        assertTrue(group.code.startsWith("PG-"))
        assertEquals(listOf(project.id), group.project_ids)
        assertEquals(setOf(member.id), group.bot_ids.toSet())
        assertFalse(group.members.single().direct)
        assertTrue(group.direct_bot_ids.isEmpty())
        r.memberRel("project_group", group.id, member.id, "Coordinates the group")
        assertEquals("Coordinates the group", r.load().groups.single { it.id == groupId }.members.single().relation_description)
        r.delete("project-groups", groupId)
        assertTrue(r.load().standaloneProjects.any { it.id == project.id })
        r.delete("projects", project.id)
        assertFalse(r.load().sessions.any { it.id == session.id })
        assertEquals(initialIds, r.load().bots.map { it.id }.toSet())
        val replacement = r.saveProject(Project("", "Replacement"))
        assertNotEquals(project.code, r.load().projects.single { it.id == replacement }.code)
        r.deleteBot(member)
        assertFalse(r.load().bots.any { it.id == member.id })
        assertFalse(r.load().sessions.any { it.botId == member.id })
        assertTrue(r.load().projects.any { it.id == "p-1" })
    }

    @Test fun itemDecisionAndProjectRelationConfirmationAreSessionScoped() = runBlocking {
        val r = Repository(PreviewEndpoint(true), "preview@test")
        val initial = r.load()
        val decision = initial.sessions.single { s -> s.messages.any { it.item_id == "i-1" } }
        assertTrue(decision.needsYou)
        r.updateItem(initial.items.single { it.id == "i-1" }, "done", "Proceed")
        assertFalse(r.load().sessions.single { it.id == decision.id }.needsYou)

        val chat = initial.sessions.single { it.id == "s-5" }
        val card = chat.messages.last().question_card!!
        assertEquals("project-relation", card.kind)
        val relation = card.relation!!
        assertEquals("P-003", relation.code)
        assertEquals("Provides engineering support", relation.relation_description)
        assertEquals(setOf("link_existing", "create_and_link", "skip"), card.fields.single().options.map { it.id }.toSet())
        val conflict = runCatching { r.confirmProjectRelation(chat.id, "stale-proposal", "link_existing") }.exceptionOrNull() as ApiFailure
        assertEquals(409, conflict.status)
        r.confirmProjectRelation(chat.id, relation.proposal_id, "link_existing")
        val after = r.load()
        assertFalse(after.sessions.single { it.id == chat.id }.needsYou)
        assertEquals("Provides engineering support", after.bots.single { it.id == chat.botId }.project_relations.single { it.code == "P-003" }.relation_description)
        assertEquals(409, (runCatching { r.confirmProjectRelation(chat.id, relation.proposal_id, "link_existing") }.exceptionOrNull() as ApiFailure).status)
    }

    @Test fun nodeAgentProtectionAndCrudInPreview() = runBlocking {
        val r = Repository(PreviewEndpoint(true), "preview@test")
        val desktop = r.load().nodes.single { it.node_id == "demo-mac" }
        val builtin = desktop.agents.single { it.is_builtin }
        assertFalse(builtin.ready)
        assertTrue(runCatching { r.deleteAgent(desktop.node_id, builtin) }.isFailure)
        r.saveAgent(desktop.node_id, builtin.copy(name = "changed", model = "preview/default", thinking = "high"))
        val configured = r.load().nodes.single { it.node_id == desktop.node_id }.agents.single { it.is_builtin }
        assertEquals(builtin.name, configured.name)
        assertEquals("preview/default", configured.model)
        assertEquals("high", configured.thinking)
        r.saveAgent(desktop.node_id, NodeAgent(name = "External", engine = "claude"))
        val external = r.load().nodes.single { it.node_id == desktop.node_id }.agents.single { it.engine == "claude" }
        r.saveAgent(desktop.node_id, external.copy(enabled = false))
        assertFalse(r.load().nodes.single { it.node_id == desktop.node_id }.agents.single { it.engine == "claude" }.enabled)
        r.deleteAgent(desktop.node_id, external)
        assertTrue(r.load().nodes.single { it.node_id == desktop.node_id }.agents.none { it.engine == "claude" })
    }
}

class ConversationRulesTest {
    private val now = Instant.parse("2026-12-05T12:00:00Z")
    private fun session(id: String, hours: Long = 0, unread: Boolean = false, needs: Boolean = false, status: String = "idle") =
        Conversation(id, "b", id, status = status, unreadCount = if (unread) 1 else 0,
            needsYou = needs, lastMessageAt = now.minusSeconds(hours * 3600).toString())
    @Test fun fiveUnreadAllShown() {
        val unread = (1..5).map { session("u$it", it.toLong(), unread = true) }
        assertEquals(unread.map { it.id } + "read", visibleConversations(unread.reversed() + session("read"), now).map { it.id })
    }
    @Test fun oldUnreadAndAllRecentHistory() {
        val sessions = (1..7).map { session("r$it", it.toLong()) } + session("old", 96, unread = true)
        assertEquals(listOf("old", "r1", "r2", "r3", "r4", "r5", "r6", "r7"), visibleConversations(sessions, now).map { it.id })
    }
    @Test fun fourLevelsAndNoPriorityTruncation() {
        val input = listOf(session("history", 0), session("running1", 1, status = "running"),
            session("needsOld", 96, needs = true), session("unreadOld", 120, unread = true),
            session("needsNew", 25, needs = true, status = "running"), session("running2", 2, status = "running"),
            session("unreadNew", 1, unread = true, needs = true, status = "running"))
        assertEquals(listOf("unreadNew","unreadOld","needsNew","needsOld","running1","running2","history"), visibleConversations(input.shuffled(), now).map { it.id })
        assertEquals(listOf("r1","r2","r3","r4","r5","r6","r7"), visibleConversations((1..7).map { session("r$it", it.toLong()) } + session("old", 25), now).map { it.id })
    }
    @Test fun defaultConversationAllPriorityLevelsAndTwentyFourHours() {
        val history = session("history", 1)
        val running = session("running", 20, status = "running")
        val needs = session("needs", 120, needs = true)
        val unread = session("unread", 200, unread = true)
        assertEquals(unread, defaultConversation(listOf(history, running, needs, unread), now))
        assertEquals(needs, defaultConversation(listOf(history, running, needs), now))
        assertEquals(running, defaultConversation(listOf(history, running), now))
        assertEquals(history, defaultConversation(listOf(history), now))
        assertNotNull(defaultConversation(listOf(session("twenty-four", 24)), now))
        assertNull(defaultConversation(listOf(session("old", 25)), now))
        assertNotNull(defaultConversation(listOf(session("inside").copy(lastMessageAt = now.minusSeconds(24*3600L - 1).toString())), now))
        assertNull(defaultConversation(emptyList(), now))
    }
    @Test fun sidebarStatesNeverPromoteHiddenOrExpiredHistory() {
        val old = session("old", 25)
        val attention = session("attention", 96, needs = true)
        val recent = session("recent", 1)
        val rows = listOf(old, attention, recent)
        val shortcuts = SessionShelf().hide(attention).visible(rows, "b", now)
        assertEquals(listOf(recent), shortcuts)
        assertEquals(listOf(SessionRingState.CompletedRead), shortcuts.map { sidebarRingState(it, Workspace()) })
        assertEquals(listOf(SessionRingState.NeedsYou, SessionRingState.CompletedRead),
            SessionShelf().visible(rows, "b", now).map { sidebarRingState(it, Workspace()) })
    }

    @Test fun directDeleteOnlyOrdinaryReadHistory() {
        assertFalse(session("read").needsDeleteConfirmation)
        assertTrue(session("unread", unread = true).needsDeleteConfirmation)
        assertTrue(session("needs", needs = true).needsDeleteConfirmation)
        assertTrue(session("running", status = "running").needsDeleteConfirmation)
        assertTrue(session("flag").copy(hasUnread = true).needsDeleteConfirmation)
    }
    @Test fun viewModelSelectionAndReadStateReducer() {
        val workspace = Workspace(bots = listOf(Bot("b", "B"), Bot("other", "Other")))
        val old = session("old", 99, needs = true)
        var book = SessionBook(listOf(old, session("other").copy(botId = "other")))
        val picked = Selection("b", "old").reconcile(workspace, book)
        assertEquals("old", picked.conversation) // explicit old history never applies the 24-hour rule
        book = book.append("old", "user", "reply", viewed = false)
        assertTrue(book.sessions.first().unread)
        book = book.read("old")
        assertFalse(book.sessions.first().unread)
        assertTrue(book.sessions.first().needsYou)
        assertEquals("other", book.remove("old").sessions.single().id)
    }
}
