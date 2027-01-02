package com.paico.mobile

import com.google.gson.JsonObject
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class HostSyncTest {
    private val account = HostAccount("test", "owner", 1)
    private var now = 0L
    private val sync = HostSync(account) { now }.apply { foreground(true); connectionReady(true) }
    private val bot = "b".repeat(32)
    private val entry = "e".repeat(32)
    private val marker = "private-" + java.util.UUID.randomUUID()
    private fun snapshot(
        cursor: String = "z?=+", type: String = "desktop", host: String = "desk", epoch: Long = 1,
        configured: Boolean = true, online: Boolean = true, disabled: Boolean = false,
        complete: Boolean = configured, attached: Boolean = true, permission: Boolean = true,
        revision: String = "R", availability: String = when {
            !online -> "host_offline"
            disabled -> "agent_unavailable"
            else -> "ready"
        }
    ): JsonObject {
        val ready = configured && online && !disabled
        val engine = if (type == "cloud") "managed" else "codex"
        val agent = json("id" to "d".repeat(32), "engine" to engine, "enabled" to !disabled, "ready" to ready,
            "name" to "Agent", "auth_status" to "authenticated", "model" to "m", "thinking" to "")
        val probe = json("engine" to engine, "managed" to true, "available" to true, "found" to true,
            "runnable" to true, "status" to "update_available", "supports_chat" to true,
            "models" to listOf(json("id" to "m", "supported_thinking_levels" to listOf("low"))))
        val node = json("node_id" to host, "device_type" to type, "host_protocol" to 1, "owned" to true,
            "name" to "Computer", "alias" to "Home", "online" to online, "host_attached" to true,
            "host_revision" to revision, "all_agents_disabled" to disabled, "host_configured" to configured,
            "host_ready" to ready, "host_bot_ids" to if (complete) listOf(bot) else emptyList(),
            "capabilities" to json("memory_read" to permission, "chat" to true, "configure_chat" to true),
            "agents" to listOf(agent), "agent_probes" to listOf(probe),
            "default_chat_engine" to engine.takeIf { ready })
        val pai = json("id" to bot, "name" to "Orbit", "kind" to "secretary", "host_node_id" to host, "host_epoch" to epoch,
            "host_online" to online, "online" to (availability == "ready"), "availability" to availability, "chat" to null,
            "memory" to marker, "memory_change" to json("at" to marker),
            "effective_chat" to json("engine" to engine, "model" to "", "source" to "host_default").takeIf { availability == "ready" })
        return json("cursor" to cursor, "host_schema_version" to 1, "onboarding" to json(
            "stage" to if (complete) "complete" else if (configured) "first_pai_required" else "host_required",
            "ever_configured" to configured, "setup_host_node_id" to host.takeIf { configured },
            "configured_host_node_ids" to listOfNotNull(host.takeIf { configured }),
            "ready_host_node_ids" to listOfNotNull(host.takeIf { ready }),
            "first_bot_id" to bot.takeIf { complete }, "first_session_id" to null, "can_create_first" to (!complete && ready),
            "extensions" to json("host_acquisition" to true, "unknown" to true, "node_detail" to "true")),
            "nodes" to listOfNotNull(node.takeIf { attached }), "bots" to listOfNotNull(pai.takeIf { complete }))
    }

    private fun apply(row: JsonObject) = assertEquals(HostResult.Applied, sync.finish(sync.begin()!!, row))
    private fun event(type: String) = sync.event(WorkspaceEvent("1", type,
        if (type == "node.agent.updated") entry else if (type.startsWith("node.")) sync.baseline?.nodes?.keys?.firstOrNull() ?: "desk" else bot,
        json("node_id" to "desk")))
    private fun lease() = sync.current?.bots?.get(bot)?.takeIf { it.hostOnline }?.let { sync.lease(it.hostId) }

    @Test fun setupNeedsLiveOwnedDeviceAndReadyStatus() {
        val page = snapshot()
        val row = page.rows("nodes").single()
        val pai = page.rows("bots").single()
        assertNull(snapshot().rows("bots").single().hostPai().memorySummary)
        pai.add("memory_updated_at", com.google.gson.JsonNull.INSTANCE)
        assertEquals("暂无", memorySummaryText(false, pai.hostPai().memorySummary))
        pai.addProperty("memory_updated_at", "2026-05-01T12:30:00Z")
        pai.addProperty("setup_status", "initializing")
        row.addProperty("has_configured_agent", false)
        row.addProperty("ready_for_bots", true)
        apply(page)
        assertFalse(sync.current!!.nodes.getValue("desk").canCreate)
        assertFalse(sync.current!!.canChat(bot))
        row.addProperty("has_configured_agent", true)
        row.addProperty("ready_for_bots", false)
        apply(page)
        assertFalse(sync.current!!.nodes.getValue("desk").canCreate)
        val cloud = snapshot(type = "cloud").apply {
            rows("nodes").single().apply {
                remove("agents")
                addProperty("has_configured_agent", false)
                addProperty("is_cloud_pc", true)
            }
        }
        apply(cloud)
        assertTrue(sync.current!!.nodes.getValue("desk").canCreate)
        cloud.rows("nodes").single().addProperty("is_cloud_pc", false)
        apply(cloud)
        assertFalse(sync.current!!.nodes.getValue("desk").canCreate)
        val stale = sync.begin()!!
        event("bot.updated")
        assertEquals(HostResult.Applied, sync.finish(stale, page))
        assertFalse(sync.current!!.canChat(bot))
        pai.addProperty("setup_status", "failed")
        apply(page)
        assertFalse(sync.current!!.canChat(bot))
        sync.connectionReady(false)
        sync.connectionReady(true)
        pai.addProperty("setup_status", "ready")
        apply(page)
        assertTrue(sync.current!!.canChat(bot))
        assertTrue(memorySummaryText(true, sync.deviceDisplay!!.memorySummary(bot)).startsWith("2026-05"))
        val empty = snapshot(complete = false)
        empty.obj("onboarding")!!.addProperty("stage", "complete")
        empty.obj("onboarding")!!.addProperty("can_create_first", false)
        apply(empty)
        assertTrue(sync.current!!.bots.isEmpty())
        sync.close()
        assertNull(sync.current)
        assertNull(sync.begin())
    }

    @Test fun effectiveModelIsReadOnlyAndMemoryNeverUsesPaiUpdateTime() {
        val page = snapshot()
        val effective = json("provider" to "Example", "model" to "A", "reasoning_effort" to "high",
            "speed" to "fast", "inherited" to true, "inherited_from" to "platform")
        page.rows("nodes").single().add("effective_worker_model", effective)
        page.rows("bots").single().add("effective_chat_model", effective)
        apply(page)
        val pai = sync.current!!.bots.getValue(bot)
        assertNull(pai.chatModel)
        val inherited = requireNotNull(pai.effectiveChatModel)
        assertEquals("Example", inherited.value.provider)
        assertEquals("high", inherited.value.thinking)
        assertEquals("A · Fast", inherited.summary(true))
        assertEquals(pai.effectiveChatModel, sync.current!!.nodes.getValue("desk").effectiveWorkerModel)
        assertEquals("暂无", memorySummaryText(false, PaiMemorySummary(null)))
        assertEquals("暂不可用", memorySummaryText(false, null))
        assertEquals("Unavailable", memorySummaryText(true, PaiMemorySummary("bad")))
        assertTrue(memorySummaryText(true, PaiMemorySummary("2026-05-01T12:00:00Z")).startsWith("2026-05"))
    }

    @Test fun offlineAvatarRequiresConfirmedMatchingHost() {
        val member = Bot(bot, "Orbit", host_node_id = "desk")
        fun unknown(row: JsonObject, expected: HostResult = HostResult.Applied) {
            sync.connectionReady(false)
            assertEquals(expected, sync.finish(sync.begin(workspace = true)!!, row))
            assertNull(sync.current)
            sync.connectionReady(true)
        }
        unknown(snapshot(online = false))
        assertFalse(sync.isOffline(member))
        apply(snapshot(availability = "model_unavailable"))
        assertFalse(sync.isOffline(member))
        assertFalse(sync.current!!.bots.getValue(bot).online)
        assertTrue(sync.current!!.canChat(bot)) // The grant is independent of host acceptance.
        apply(snapshot(disabled = true))
        assertFalse(sync.isOffline(member))
        apply(snapshot(online = false))
        assertTrue(sync.isOffline(member))
        assertFalse(sync.isOffline(member.copy(id = entry)))
        assertFalse(sync.isOffline(member.copy(host_node_id = "other")))
        assertFalse(HostSync(account.copy(userId = "other")).isOffline(member))
        unknown(snapshot())
        assertTrue(sync.isOffline(member))
        repeat(40) {
            event("node.updated")
            assertNull(sync.current?.nodes?.get("desk"))
            assertTrue(sync.isOffline(member))
            apply(snapshot(online = false))
        }
        apply(snapshot())
        assertFalse(sync.isOffline(member))
        apply(snapshot(online = false))
        unknown(snapshot(epoch = 2, online = false))
        assertFalse(sync.isOffline(member))
        apply(snapshot(epoch = 2, online = false))
        unknown(snapshot(host = "other", epoch = 2), HostResult.Resync)
        assertTrue(sync.isOffline(member))
        assertFalse(sync.isOffline(member.copy(host_node_id = "other")))
        unknown(snapshot(host = "other", epoch = 3, online = false))
        assertFalse(sync.isOffline(member))
        assertFalse(sync.isOffline(member.copy(host_node_id = "other")))
        apply(snapshot(epoch = 4, online = false))
        assertTrue(sync.isOffline(member))
        sync.close()
        assertFalse(sync.isOffline(member))
    }

    @Test fun deviceSecretsRequireCurrentOwnership() {
        val node = Node("desk", "Computer", true, emptyList(), "desktop", owned = true)
        apply(snapshot(disabled = true))
        val first = requireNotNull(sync.secretLease(node))
        for (invalid in listOf(node.copy(online = false), node.copy(owned = false), node.copy(owned = null),
            node.copy(node_id = "other"), node.copy(device_type = "server"), node.copy(ephemeral = true))) {
            assertNull(sync.secretLease(invalid))
        }
        sync.connectionReady(false)
        assertNotNull(sync.baseline)
        assertNull(sync.secretLease(node))
        sync.connectionReady(true)
        assertNull(sync.secretLease(node))
        apply(snapshot())
        assertNotEquals(first, sync.secretLease(node))
        apply(snapshot(online = false))
        assertNull(sync.secretLease(node))
        apply(snapshot().apply { rows("nodes").single().addProperty("owned", false) })
        assertNull(sync.secretLease(node))
        apply(snapshot())
        assertNotNull(sync.secretLease(node))
        sync.close()
        assertNull(sync.secretLease(node))
    }

    @Test fun nodeProgressKeepsDisplayWithoutReusingGrants() {
        apply(snapshot(revision = "0"))
        repeat(20) { step ->
            sync.event(WorkspaceEvent("$step", "node.updated", "desk", json()))
            assertEquals("$step", sync.deviceDisplay?.nodes?.get("desk")?.revision)
            assertNull(sync.current?.nodes?.get("desk"))
            assertNull(lease())
            val ticket = sync.begin()!!
            assertTrue(ticket.force)
            assertEquals(HostResult.Applied, sync.finish(ticket, snapshot(revision = "${step + 1}")))
            assertEquals("${step + 1}", sync.deviceDisplay?.nodes?.get("desk")?.revision)
            assertNotNull(sync.current?.nodes?.get("desk"))
        }
        sync.connectionReady(false)
        assertNull(sync.current)
        assertSame(sync.baseline, sync.deviceDisplay)
        assertEquals("20", sync.baseline?.nodes?.get("desk")?.revision)
    }

    @Test fun foregroundResumeCache() {
        val row = snapshot()
        row.obj("onboarding")!!.obj("extensions")!!.addProperty("node.list.banner", true)
        apply(row)
        val cached = sync.deviceDisplay!!
        repeat(12) {
            val previous = sync.lease("desk")
            fun checkDisplay() {
                assertEquals(cached, sync.deviceDisplay)
                assertTrue(sync.showsEntry(HostSlot.NodeListBanner))
                assertTrue(sync.deviceDisplay!!.canChat(bot))
                assertTrue(sync.deviceDisplay!!.nodes.getValue("desk").online)
                assertNull(sync.current)
                assertNull(sync.lease("desk"))
                assertNull(lease())
                assertFalse(sync.canAcquire(HostSlot.NodeListBanner))
            }
            sync.foreground(false)
            sync.connectionReady(false)
            checkDisplay()
            sync.foreground(true)
            checkDisplay()
            sync.connectionReady(true)
            checkDisplay()
            val ticket = sync.begin()!!
            assertTrue(ticket.path.contains("/delta?"))
            checkDisplay()
            assertEquals(HostResult.Applied, sync.finish(ticket, row))
            assertEquals(cached, sync.deviceDisplay)
            assertNotEquals(previous, sync.lease("desk"))
        }
        assertEquals(HostResult.Failed, sync.finish(sync.begin()!!, null))
        assertEquals(cached, sync.deviceDisplay)
        apply(snapshot(online = false, revision = "new"))
        assertFalse(sync.deviceDisplay!!.nodes.getValue("desk").online)
        assertFalse(sync.showsEntry(HostSlot.NodeListBanner))
        sync.finish(sync.begin()!!, null, denied = true)
        assertNull(sync.deviceDisplay)
        apply(row)
        sync.close()
        assertNull(sync.deviceDisplay)
        assertNull(HostSync(account.copy(authEpoch = 2)).deviceDisplay)
    }

    @Test fun stableDisplayDuringReconnect() {
        val registry = HostExtensions(mapOf(HostSlot.Account to {}, HostSlot.NodeListBanner to {}))
        fun page(online: Boolean) = snapshot(type = "cloud", online = online).apply {
            obj("onboarding")!!.add("extensions", json("account_extensions" to true, "node.list.banner" to true))
        }
        apply(page(false))
        val surface = requireNotNull(registry.resolve(HostSlot.Account, sync))
        for (online in listOf(false, true)) {
            apply(page(online))
            fun stale() {
                assertSame(surface, registry.resolve(HostSlot.Account, sync))
                assertEquals(online, sync.baseline!!.bots.getValue(bot).hostOnline)
                assertNull(sync.current?.nodes?.get("desk"))
                assertEquals(sync.current != null, registry.resolve(HostSlot.NodeListBanner, sync) != null)
                assertNull(lease())
            }
            repeat(5) { step ->
                when (step) {
                    3 -> event("node.updated")
                    4 -> event("profile.updated")
                    else -> { sync.connectionReady(false); stale(); sync.connectionReady(true) }
                }
                stale()
                val previous = sync.baseline
                apply(page(online))
                assertNotSame(previous, sync.current)
                apply(json("host_schema_version" to 1, "cursor" to "delta"))
                assertSame(surface, registry.resolve(HostSlot.Account, sync))
                assertNotNull(registry.resolve(HostSlot.NodeListBanner, sync))
                assertEquals(online, lease() != null)
            }
        }
        apply(snapshot(type = "cloud"))
        assertNull(registry.resolve(HostSlot.Account, sync))
        apply(page(true))
        sync.event(WorkspaceEvent("2", "node.deleted", "desk", json()))
        assertNull(sync.baseline?.nodes?.get("desk"))
        assertSame(surface, registry.resolve(HostSlot.Account, sync))
        apply(page(true))
        assertEquals(HostResult.Failed, sync.finish(sync.begin()!!, null, denied = true))
        assertNull(sync.baseline)
        apply(page(true))
        sync.close()
        assertNull(sync.baseline)
        assertNull(registry.resolve(HostSlot.Account, HostSync(account.copy(authEpoch = 2))))
    }

    @Test fun independentHostFactsAndNoGuessing() {
        apply(snapshot(configured = false, attached = false))
        assertEquals(HostStage.host_required, sync.current!!.onboarding.stage)
        val legacy = snapshot(configured = false, attached = false)
        legacy.getAsJsonArray("nodes").add(json("node_id" to "cloud", "online" to true, "device_type" to "cloud",
            "capabilities" to json("memory_read" to true)))
        apply(legacy)
        assertFalse(sync.current!!.nodes.getValue("cloud").capabilities.memoryRead)
        apply(snapshot(configured = false))
        assertTrue(sync.current!!.nodes.getValue("desk").attached)
        assertFalse(sync.current!!.onboarding.everConfigured)
        apply(snapshot(type = "server", complete = false, online = false))
        assertEquals(HostStage.first_pai_required, sync.current!!.onboarding.stage)
        assertFalse(sync.current!!.onboarding.canCreateFirst)
        apply(snapshot(complete = false))
        assertTrue(sync.current!!.onboarding.canCreateFirst)
        apply(snapshot(online = false, disabled = true))
        assertEquals(HostStage.complete, sync.current!!.onboarding.stage)
        assertTrue(sync.current!!.nodes.getValue("desk").allAgentsDisabled)
        assertNull(lease())
        apply(snapshot(disabled = true))
        assertFalse(sync.current!!.bots.getValue(bot).online)
        assertNotNull(lease())
        assertTrue(sync.current!!.nodes.getValue("desk").chatChoices.isEmpty())
        assertFalse(sync.current.toString().contains(marker))
    }

    @Test fun authorityAndStaticRegistrationAreBothRequired() {
        apply(snapshot())
        val node = sync.current!!.nodes.getValue("desk")
        assertEquals("Home", node.displayName)
        assertEquals("codex", node.chatChoices.single().engine)
        assertEquals(listOf("low"), node.probes.single().models.single().supported_thinking_levels)
        assertTrue(node.copy(probes = emptyList()).chatChoices.isEmpty())
        assertEquals(setOf(HostSlot.Acquire), sync.current!!.onboarding.extensions)
        val registry = HostExtensions(mapOf(HostSlot.NodeDetail to {}), acquisition = mapOf(HostSlot.Acquire to {}))
        assertNull(HostExtensions().acquisitionSlot(HostSlot.Acquire, sync))
        assertNull(registry.resolve(HostSlot.NodeDetail, sync))
        assertNotNull(registry.acquisitionSlot(HostSlot.Acquire, sync))
        event("profile.updated")
        assertNull(registry.acquisitionSlot(HostSlot.Acquire, sync))
        apply(snapshot(type = "cloud", host = "any-id", epoch = 2))
        val managed = sync.current!!.nodes.getValue("any-id")
        assertFalse(managed.capabilities.configureChat)
        assertTrue(managed.agents.single().model.isEmpty())
        assertTrue(managed.chatChoices.isEmpty() && managed.probes.isEmpty())
    }

    @Test fun strictDomainsEpochAndCursor() {
        val initial = sync.begin()!!
        assertNull(initial.cursor)
        assertEquals(HostResult.Applied, sync.finish(initial, snapshot()))
        val delta = sync.begin()!!
        assertTrue(delta.path.contains("since=z%3F%3D%2B"))
        assertEquals(HostResult.Applied, sync.finish(delta, json("host_schema_version" to 1, "cursor" to "a")))
        assertEquals("a", sync.current!!.cursor)
        assertNotNull(lease())
        apply(snapshot(epoch = 2, host = "new"))
        for (bad in listOf(
            snapshot(), snapshot(epoch = 2), snapshot(epoch = 3).apply { remove("bots") },
            snapshot(epoch = 3).apply { addProperty("resync_required", true) },
            snapshot(epoch = 3).apply { addProperty("host_schema_version", 2) },
            snapshot(epoch = 3).apply { remove("cursor") },
            snapshot(epoch = 3).apply { rows("bots").single().addProperty("host_node_id", "missing") },
            snapshot(epoch = 3).apply { getAsJsonArray("nodes").add(rows("nodes").single()) },
            snapshot(epoch = 3).apply { rows("nodes").single().addProperty("host_ready", "true") },
            snapshot(epoch = 3).apply { obj("onboarding")!!.remove("first_session_id") }
        )) {
            assertEquals(HostResult.Resync, sync.finish(sync.begin()!!, bad))
            assertNull(lease())
            val full = sync.begin()!!
            assertNull(full.cursor)
            assertEquals(HostResult.Applied, sync.finish(full, snapshot(epoch = 2, host = "new")))
        }
    }

    @Test fun unknownEventAndInvalidReadyCannotExtendALease() {
        assertTrue(json("protocol_version" to 1, "requires_snapshot" to true).hostStreamReady())
        assertFalse(json("protocol_version" to 1).hostStreamReady())
        assertFalse(json("protocol_version" to "1", "requires_snapshot" to true).hostStreamReady())
        assertFalse(json("protocol_version" to 2, "requires_snapshot" to true).hostStreamReady())
        apply(snapshot())
        val prior = lease()!!
        event("chat.stream.delta")
        assertEquals(prior, lease())
        val pending = sync.begin()!!
        event("future.unknown")
        assertNull(lease())
        assertEquals(HostResult.Stale, sync.finish(pending, snapshot()))
        val next = sync.begin()!!
        assertNull(next.cursor)
        assertEquals(HostResult.Applied, sync.finish(next, snapshot()))
        assertNotEquals(prior, lease())
    }

    @Test fun progressDoesNotStarveReadbackOrRevokeSiblingMemory() {
        apply(snapshot())
        val original = lease()!!
        repeat(30) { step ->
            val before = sync.current!!.nodes.getValue("desk")
            val read = sync.begin()!!
            sync.event(WorkspaceEvent("$step", "node.agent.updated", entry, json("node_id" to "other")))
            assertEquals(original, lease())
            assertEquals(HostResult.Applied, sync.finish(read, snapshot(cursor = "$step")))
            assertSame(before, sync.current!!.nodes["desk"])
        }
        event("node.updated")
        assertNull(lease())
        apply(snapshot())
        assertNotEquals(original, lease())
    }

    @Test fun staleWorkIsRevokedBeforeReread() {
        apply(snapshot())
        var prior = lease()!!
        for (type in listOf("node.registered", "node.updated", "node.agent.updated", "node.deleted",
            "bot.created", "bot.updated", "bot.deleted", "profile.updated")) {
            val old = sync.begin()!!
            assertNull(sync.begin())
            event(type)
            assertNull(lease())
            val superseded = type.endsWith(".deleted") || type == "profile.updated"
            assertEquals(if (superseded) HostResult.Stale else HostResult.Applied, sync.finish(old, snapshot()))
            assertNull(lease())
            val forced = sync.begin()!!
            assertTrue(forced.path.contains("domains=onboarding,nodes,bots"))
            assertEquals(HostResult.Resync, sync.finish(forced, json("cursor" to "other", "host_schema_version" to 1)))
            apply(snapshot())
            assertNotEquals(prior, lease())
            prior = lease()!!
        }
        sync.foreground(false)
        assertNull(lease())
        sync.foreground(true)
        assertNull(lease())
        apply(snapshot())
        sync.connectionReady(false)
        assertNull(lease())
        sync.connectionReady(true)
        assertNull(lease())
        apply(snapshot())
        assertNotEquals(prior, lease())
        val late = sync.begin()!!
        sync.close()
        assertEquals(HostResult.Stale, sync.finish(late, snapshot()))
        assertNull(sync.current)
        assertNull(sync.begin())
    }

    @Test fun memorySummaryFollowsTheLastConfirmedSnapshot() {
        val time = "2026-05-01T12:30:00Z"
        fun update(page: JsonObject) {
            page.rows("bots").single().addProperty("memory_updated_at", time)
            apply(page)
        }
        for (status in listOf("host_initializing", "storage_unavailable", "moving")) {
            update(snapshot(availability = status))
            assertNull(sync.deviceDisplay!!.memorySummary(bot))
        }
        update(snapshot(disabled = true))
        assertEquals(time, sync.deviceDisplay!!.memorySummary(bot)?.updatedAt)
        assertFalse(sync.deviceDisplay.toString().contains(marker))
        sync.connectionReady(false)
        assertNull(sync.current)
        assertEquals(time, sync.deviceDisplay!!.memorySummary(bot)?.updatedAt)
        sync.connectionReady(true)
        update(snapshot(permission = false))
        assertNull(sync.deviceDisplay!!.memorySummary(bot))
        sync.close()
        assertNull(sync.deviceDisplay)
    }

    @Test fun readCannotReturnAfterLogoutOrUseCache() = runBlocking {
        val gateway = Gateway("http://127.0.0.1:19011")
        val store = MemorySessionStore().apply {
            value = TokenSession("test", "fixture@example.invalid", System.currentTimeMillis() + 600_000,
                gateway.transport, gateway.clientId)
        }
        lateinit var auth: AuthClient
        var requests = 0
        auth = AuthClient(gateway, store, Transport { path, method, body, headers ->
            requests++
            assertEquals("GET", method)
            assertNull(body)
            assertEquals("no-store", headers["Cache-Control"])
            assertEquals("/api/v1/workspace?message_limit=30", path)
            auth.clearSession()
            HttpReply(snapshot())
        })
        assertNotNull(auth.restore())
        val result = runCatching { auth.request("/api/v1/workspace?message_limit=30") }
        assertEquals(1, requests)
        assertTrue(result.exceptionOrNull() is SessionExpired)
    }

    @Test fun executionAndFirstPaiUseIndependentCapabilities() {
        for ((engine, supportsChat) in listOf("agy" to false, "codex" to true, "claude" to true, "gemini" to true, "codex" to false)) {
            val data = snapshot(complete = false)
            val node = data.rows("nodes").single()
            node.obj("capabilities")!!.addProperty("worker", true)
            node.rows("agents").single().addProperty("engine", engine)
            node.rows("agent_probes").single().apply {
                addProperty("engine", engine)
                addProperty("supports_chat", supportsChat)
            }
            node.addProperty("default_chat_engine", engine)
            data.getAsJsonArray("nodes").add(json("node_id" to "browser-1", "device_type" to "browser",
                "owned" to true, "ephemeral" to true, "online" to true))
            apply(data)
            val live = sync.current!!
            assertEquals(supportsChat, live.nodes.getValue("desk").canCreate)
            val desk = live.nodes.getValue("desk")
            assertTrue(desk.canWork)
            assertFalse(desk.copy(online = false).canWork)
            assertFalse(live.nodes.getValue("browser-1").canWork)
            assertEquals(if (supportsChat) listOf(engine) else emptyList(), desk.chatChoices.map { it.engine })
        }
    }

    @Test fun nodeListBannerRequiresExactLiveGrantForThisAccount() {
        val slot = HostSlot.NodeListBanner
        assertEquals("node.list.banner", slot.key)
        val registry = HostExtensions(acquisition = mapOf(slot to {}))
        for (grant in listOf(null, false, "true", true)) {
            val projection = snapshot(configured = false, attached = false)
            projection.obj("onboarding")!!.add("extensions", json(
                "host_acquisition" to true, "node_list_banner" to true, "node.list.banner" to grant))
            apply(projection)
            assertNull(HostExtensions().acquisitionSlot(slot, sync))
            assertEquals(grant == true, registry.acquisitionSlot(slot, sync) != null)
        }
        sync.connectionReady(false)
        assertNull(registry.acquisitionSlot(slot, sync))
        sync.connectionReady(true)
        val granted = snapshot()
        granted.obj("onboarding")!!.add("extensions", json("node.list.banner" to true))
        apply(granted)
        assertNotNull(registry.acquisitionSlot(slot, sync))
        assertEquals(setOf(slot), sync.current!!.onboarding.extensions)
        apply(snapshot())
        assertNull(registry.acquisitionSlot(slot, sync))
        apply(granted)
        sync.close()
        assertNull(registry.acquisitionSlot(slot, sync))
        assertNull(registry.acquisitionSlot(slot, HostSync(account.copy(userId = "another", authEpoch = 2))))
    }

    private fun acquiredWorkspace() = sync.current!!.let { current ->
        Workspace(account = Account("fixture", account.userId), cursor = current.cursor,
            bots = current.bots.values.map { Bot(it.id, it.name) },
            nodes = current.nodes.values.map { Node(it.id, it.name, it.online, emptyList(), it.deviceType, owned = it.owned) })
    }

    @Test fun acquisitionSurvivesInvalidationAndCoalescesWithAForcedRead() {
        apply(snapshot(configured = false, attached = false))
        val operation = sync.acquisitionContext(HostSlot.Acquire) { fail("Already refreshing") }!!
        event("node.registered")
        val ticket = sync.begin()!!
        operation.onHostAcquired("desk")
        operation.onHostAcquired("other")
        assertTrue(sync.awaitingAcquisition)
        assertEquals(HostResult.Applied, sync.finish(ticket, snapshot(complete = false)))
        assertEquals(HostSync.Arrival.Workspace, sync.takeAcquisition(acquiredWorkspace()))
        assertNull(sync.takeAcquisition(acquiredWorkspace()))
        operation.onHostAcquired("desk")
        assertFalse(sync.awaitingAcquisition)
    }

    @Test fun bannerAwaitsExactNodeAndFreshOnboardingThenReturnsToWorkspace() {
        fun page(extra: Boolean, complete: Boolean) = snapshot(complete = complete).apply {
            val setup = obj("onboarding")!!
            setup.add("extensions", json("node.list.banner" to true))
            if (extra) {
                getAsJsonArray("nodes").add(snapshot(type = "server", host = "target", complete = false).rows("nodes").single())
                setup.getAsJsonArray("configured_host_node_ids").add("target")
                setup.getAsJsonArray("ready_host_node_ids").add("target")
            }
        }
        var reads = 0
        for (complete in listOf(false, true)) {
            apply(page(false, complete))
            val operation = sync.acquisitionContext(HostSlot.NodeListBanner) { reads++ }!!
            apply(page(false, complete).apply { obj("onboarding")!!.remove("extensions") })
            operation.detach()
            operation.onHostAcquired("target")
            assertNull(sync.takeAcquisition(acquiredWorkspace()))
            apply(page(false, complete))
            assertNull(sync.takeAcquisition(acquiredWorkspace()))
            assertTrue(sync.awaitingAcquisition)
            apply(page(true, complete).apply { obj("onboarding")!!.remove("extensions") })
            val expected = if (complete) HostSync.Arrival.Detail("target") else HostSync.Arrival.Workspace
            assertEquals(expected, sync.takeAcquisition(acquiredWorkspace()))
            assertFalse(sync.awaitingAcquisition)
        }
        assertEquals(2, reads)
    }

    @Test fun detachedCallbackHasBoundedGraceAndCannotRunOnBackgroundThreads() {
        apply(snapshot())
        val token = sync.acquisitionContext(HostSlot.Acquire) {}!!
        Thread { token.onHostAcquired("desk") }.apply { start(); join() }
        assertFalse(sync.awaitingAcquisition)
        token.detach()
        now += HostSync.ACQUISITION_MS
        token.onHostAcquired("desk")
        assertFalse(sync.awaitingAcquisition)
    }

    @Test fun acquisitionRejectsBadInputStaleLoginNavigationAndUnauthorizedOrExpiredTargets() {
        apply(snapshot())
        val old = sync.acquisitionContext(HostSlot.Acquire) { fail("No active operation") }!!
        for (bad in listOf("", " ", " browser", "browser-1", "a/b", "a".repeat(65))) {
            old.onHostAcquired(bad)
        }
        assertNull(sync.acquisitionContext(HostSlot.NodeListBanner) {})
        sync.cancelAcquisition()
        old.onHostAcquired("desk")
        for (reason in listOf("unowned", "expired", "wrong-owner", "temporary", "cancelled")) {
            apply(snapshot())
            sync.acquisitionContext(HostSlot.Acquire) {}!!.onHostAcquired("desk")
            assertTrue(sync.awaitingAcquisition)
            assertNull(sync.takeAcquisition(acquiredWorkspace()))
            apply(snapshot().apply {
                if (reason == "unowned") rows("nodes").single().addProperty("owned", false)
            })
            if (reason == "expired") now += HostSync.ACQUISITION_MS
            if (reason == "cancelled") sync.cancelAcquisition()
            val work = acquiredWorkspace()
            val changed = when (reason) {
                "wrong-owner" -> work.copy(account = Account("fixture", "someone"))
                "temporary" -> work.copy(nodes = listOf(work.nodes.single().copy(ephemeral = true)))
                else -> work
            }
            assertNull(reason, sync.takeAcquisition(changed))
            assertFalse(reason, sync.awaitingAcquisition)
        }
        val oldLogin = sync.acquisitionContext(HostSlot.Acquire) { fail("Signed out") }!!
        sync.close()
        oldLogin.onHostAcquired("desk")
        assertFalse(sync.awaitingAcquisition)
    }

    @Test fun managedWorkerSwitchKeepsAnExplicitFalse() {
        val data = snapshot(type = "cloud", host = "personal")
        val host = data.rows("nodes").single()
        host.addProperty("managed_models", true)
        host.add("default_worker_model", json("provider" to "org", "model" to "m"))
        apply(data)
        assertNull(sync.current!!.nodes["personal"]?.workerEnabled)
        for (enabled in listOf(true, false)) {
            host.addProperty("worker_enabled", enabled)
            apply(data)
            val current = sync.current!!.nodes.getValue("personal")
            assertEquals(enabled, current.workerEnabled)
            assertEquals("m", current.defaultWorkerModel?.model)
        }
        host.addProperty("managed_models", false)
        apply(data)
        assertNull(sync.current!!.nodes["personal"]?.workerEnabled)
    }

    @Test fun managedModelsKeepTheirGrantDuringSiblingUpdates() {
        val registry = HostExtensions(managedAgents = { {} })
        val data = snapshot(type = "cloud", host = "pc-target")
        data.rows("nodes").single().addProperty("managed_models", true)
        data.obj("onboarding")!!.obj("extensions")!!.addProperty("node_detail", true)
        apply(data)
        sync.event(WorkspaceEvent("2", "node.updated", "desk", json()))
        assertSame(sync.baseline!!.nodes["pc-target"], sync.current!!.nodes["pc-target"])
        assertNotNull(registry.managedAgentSection("pc-target", sync))
        sync.event(WorkspaceEvent("3", "node.updated", "pc-target", json()))
        assertNull(sync.current!!.nodes["pc-target"])
        assertNotNull(registry.managedAgentSection("pc-target", sync))
        data.obj("onboarding")!!.obj("extensions")!!.addProperty("node_detail", false)
        apply(data)
        assertNull(registry.managedAgentSection("pc-target", sync))
    }

    @Test fun managedAgentProviderOnlyResolvesTheCurrentGrantedNode() {
        val registry = HostExtensions(managedAgents = { if (it.id == "host-3") ({}) else null })
        val data = snapshot(type = "cloud", host = "host-3")
        apply(data)
        assertNull(registry.managedAgentSection("host-3", sync))
        data.obj("onboarding")!!.obj("extensions")!!.addProperty("node_detail", true)
        apply(data)
        assertNull(HostExtensions().managedAgentSection("host-3", sync))
        assertNull(registry.managedAgentSection("another", sync))
        assertNotNull(registry.managedAgentSection("host-3", sync))
        event("node.updated")
        assertNotNull(registry.managedAgentSection("host-3", sync))
        assertNull(sync.current?.nodes?.get("host-3"))
        apply(snapshot(type = "desktop", host = "host-3").apply {
            obj("onboarding")!!.obj("extensions")!!.addProperty("node_detail", true)
        })
        assertNull(registry.managedAgentSection("host-3", sync))
    }
}
