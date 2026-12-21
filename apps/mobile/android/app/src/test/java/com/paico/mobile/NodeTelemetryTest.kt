package com.paico.mobile

import com.google.gson.JsonParser
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class NodeTelemetryTest {
    private val now = Instant.parse("2026-01-01T00:00:00Z")
    private val gib = 1024L * 1024 * 1024
    private val desktop = Node("desktop", "Workstation", true, listOf("codex"), "desktop")

    @Test fun parsesOptionalFieldsAndIgnoresUnknownOrMalformedTelemetry() {
        val node = Node.from(JsonParser.parseString("""{
            "node_id":"fixture","name":"Fixture","kind":"device","device_type":"server","online":true,
            "metrics":{"cpu_percent":0,"gpu_percent":80.5,"gpu_name":"GPU","gpu_memory_used_mb":256,
                "gpu_memory_total_mb":1024,"disk_used_bytes":500,"disk_total_bytes":1000,
                "memory_used_bytes":100,"memory_total_bytes":200,"scope":"user","sampled_at":"2026-01-01T00:00:00Z","future_metric":true},
            "agents":[{"id":"codex","engine":"codex","enabled":true,"quota":{"scope":"shared","label":"Plan",
                "windows":[{"name":"7天窗口","used_percent":12.3,"resets_at":"2026-01-02T12:00:00Z","future":{}},
                {"name":"bad","used_percent":"50"},null,{"name":"missing"},{"name":"invalid reset","used_percent":10,"resets_at":{}},
                {"name":"5小时窗口","used_percent":0}],"summary":"Summary","updated_at":"2026-01-01T00:00:00Z","extra":[]}}]
            }""").asJsonObject)
        assertEquals("device", node.kind)
        assertEquals(NodeMetrics(0.0, 80.5, "GPU", 256, 1024, 500, 1000, 100, 200, "user", now.toString()), node.metrics)
        assertEquals(AgentQuota("shared", "Plan", listOf(QuotaWindow("7天窗口", 12.3, "2026-01-02T12:00:00Z"),
            QuotaWindow("5小时窗口", 0.0)), "Summary", now.toString()), node.agents.single().quota)
        val legacy = Node.from(JsonParser.parseString("""{"node_id":"legacy","agents":[{"id":"old","engine":"codex"}]}""").asJsonObject)
        assertNull(legacy.metrics)
        assertNull(legacy.agents.single().quota)
        val malformed = Node.from(JsonParser.parseString("""{"node_id":"fixture","device_type":"desktop",
            "metrics":{"cpu_percent":{},"gpu_percent":"90","disk_used_bytes":1.5,"disk_total_bytes":100},
            "agents":[{"id":"old","quota":false},{"id":"new","quota":{"windows":{},"summary":"Valid"}}]}""").asJsonObject)
        assertNull(hardwareLine(malformed, true))
        assertNull(malformed.agents.first().quota)
        assertTrue(remainingQuotaWindows(malformed.agents.last(), true, now).isEmpty())
    }

    @Test fun hardwareOnlyForWorkNodesAndOnlyRealValidMetrics() {
        val metrics = NodeMetrics(cpu_percent = 0.0, gpu_percent = 85.0, disk_used_bytes = 90 * gib, disk_total_bytes = 100 * gib)
        for (type in listOf("ios", "android", "unknown", "mobile")) {
            assertNull(hardwareLine(desktop.copy(device_type = type, metrics = metrics), true))
        }
        assertNull(hardwareLine(desktop.copy(device_type = "ios", kind = "cloud", metrics = metrics), true))
        assertNull(hardwareLine(desktop, true))
        assertNotNull(hardwareLine(desktop.copy(metrics = NodeMetrics(memory_used_bytes = 1, memory_total_bytes = 2)), true))
        assertNull(hardwareLine(desktop.copy(online = false, metrics = metrics), true))
        assertNull(hardwareLine(desktop.copy(metrics = NodeMetrics(cpu_percent = Double.NaN, gpu_percent = 101.0,
            disk_used_bytes = 0, disk_total_bytes = 0)), true))
        assertNull(hardwareLine(desktop.copy(metrics = NodeMetrics(cpu_percent = -1.0, disk_used_bytes = 11, disk_total_bytes = 10)), true))
        assertNull(hardwareLine(desktop.copy(metrics = NodeMetrics(disk_used_bytes = -1, disk_total_bytes = 10)), true))
        assertNull(hardwareLine(desktop.copy(metrics = NodeMetrics(disk_total_bytes = 10)), true))
        assertEquals(HardwareLine(null, listOf(MetricPart("CPU 0%"))), hardwareLine(desktop.copy(metrics = NodeMetrics(cpu_percent = 0.0)), true))
        assertEquals(HardwareLine(null, listOf(MetricPart("CPU 0%"), MetricPart("GPU 85%", true), MetricPart("Disk 90/100 GB", true))),
            hardwareLine(desktop.copy(metrics = metrics), true))
        assertEquals(HardwareLine(null, listOf(MetricPart("CPU 85%"), MetricPart("GPU 85%"), MetricPart("硬盘 0.5/2 GB"))),
            hardwareLine(desktop.copy(device_type = "server", metrics = NodeMetrics(cpu_percent = 84.9, gpu_percent = 84.9,
                disk_used_bytes = gib / 2, disk_total_bytes = 2 * gib)), false))
    }

    @Test fun sharedHostAndPersonalCloudSpaceAreIndependent() {
        val cloud = desktop.copy(kind = "cloud", device_type = "cloud", storage_used_bytes = gib, storage_quota_bytes = 5 * gib,
            metrics = NodeMetrics(cpu_percent = 18.0, disk_used_bytes = 86 * gib, disk_total_bytes = 117 * gib))
        assertNull(hardwareLine(cloud, false))
        assertNull(hardwareLine(cloud, true))
        assertEquals("Shared", hardwareLine(desktop.copy(metrics = NodeMetrics(cpu_percent = 18.0, scope = "shared")), true)?.scope)
        assertEquals(0.2f, cloudStorageFraction(cloud)!!, 0.0001f)
        assertEquals("5.0 GiB", cloudStorageBytes(cloud.storage_quota_bytes!!))
        assertEquals(0.2f, cloudStorageFraction(cloud.copy(metrics = null))!!, 0.0001f)
        assertNull(cloudStorageFraction(cloud.copy(storage_quota_bytes = null)))
        assertNull(hardwareLine(cloud.copy(storage_quota_bytes = null), false))
    }

    @Test fun quotaFiltersInvalidAndExpiredWindowsClampsAndLocalizesResets() {
        val agent = NodeAgent(quota = AgentQuota(scope = "shared", label = "Pro", summary = "Summary", windows = listOf(
            QuotaWindow("7天窗口", 54.0, now.plusSeconds(113 * 3600).toString()),
            QuotaWindow("5小时窗口", 20.0, now.plusSeconds(8100).toString()),
            QuotaWindow("15分钟窗口", 100.0),
            QuotaWindow("24-hour window", 85.0),
            QuotaWindow("Expired", 12.0, now.toString()), QuotaWindow("Past", 12.0, now.minusSeconds(1).toString()),
            QuotaWindow("Bad date", 12.0, "yesterday"), QuotaWindow("1周", -1.0),
            QuotaWindow("30天", 101.0), QuotaWindow("NaN", Double.NaN), QuotaWindow(" ", 50.0))))
        val zh = remainingQuotaWindows(agent, false, now)
        val en = remainingQuotaWindows(agent, true, now)
        assertEquals(listOf("7d", "5h", "15m", "24h", "1w", "30d"), zh.map { it.label })
        assertEquals(zh.map { it.label }, en.map { it.label })
        assertEquals(listOf(46.0, 80.0, 0.0, 15.0, 100.0, 0.0), zh.map { it.remaining })
        assertEquals(listOf("46%", "80%", "0%", "15%", "100%", "0%"), zh.map { it.percent })
        assertEquals(listOf(false, false, true, true, false, true), zh.map { it.low })
        assertEquals(0.46f, zh.first().fraction, 0.0001f)
        assertEquals("4天17小时后重置", zh.first().resetText)
        assertEquals("Resets in 4d 17h", en.first().resetText)
        assertEquals("5小时剩余 80% · 2小时15分钟后重置", zh[1].description)
        assertEquals("5-hour remaining: 80% · Resets in 2h 15m", en[1].description)
        assertNull(zh[2].resetText)
        assertEquals(now.plusSeconds(60), nextQuotaChange(agent, now))
        assertEquals(now.plusSeconds(60), nextQuotaChange(agent.copy(quota = AgentQuota(windows = listOf(
            QuotaWindow("5h", 10.0, now.plusSeconds(60).toString())))), now))
        assertTrue(remainingQuotaWindows(agent.copy(enabled = false), true, now).isEmpty())
        assertTrue(remainingQuotaWindows(NodeAgent(quota = AgentQuota(scope = "shared", label = "Plan", summary = "Summary",
            windows = listOf(QuotaWindow("Expired", 12.0, now.toString())))), false, now).isEmpty())
        assertTrue(remainingQuotaWindows(NodeAgent(quota = AgentQuota(summary = "Summary")), true, now).isEmpty())
        assertTrue(remainingQuotaWindows(NodeAgent(), false, now).isEmpty())
    }

    @Test fun windowLabelsAlwaysUseCompactUnitsAndResetTimesAreRelative() {
        for ((name, expected) in mapOf("5小时" to "5h", "5小时窗口" to "5h", "5-hour window" to "5h",
            "7天" to "7d", "7天窗口" to "7d", "7-day window" to "7d", "30分钟窗口" to "30m",
            "24 hours" to "24h", "1d" to "1d", "30 days" to "30d", "1-week window" to "1w",
            "1周" to "1w", "1星期" to "1w")) assertEquals(expected, shortQuotaWindowName(name))
        assertEquals("1分钟后重置", quotaResetText(now, now.plusSeconds(1), false))
        assertEquals("Resets in 1m", quotaResetText(now, now.plusSeconds(1), true))
        assertEquals("Resets in 2h 15m", quotaResetText(now, now.plusSeconds(8100), true))
        assertNull(quotaResetText(now, now, false))
    }

    @Test fun quotaGroupsParseExplicitFieldsAndNormalizeLegacyNames() {
        val quota = AgentQuota.from(JsonParser.parseString("""{"windows":[
            {"name":"7天窗口","used_percent":11,"group":"Gemini Models"},
            {"name":"Claude and GPT models · 5小时窗口","used_percent":0},
            {"name":"Gemini Models · 5h","used_percent":4,"group":""},
            {"name":"7d","used_percent":68},
            {"name":"7d","used_percent":0,"group":null},
            {"name":"5h","used_percent":0,"group":17},
            {"name":"5 hours","used_percent":0,"group":"New Models"}
        ]}""").asJsonObject)
        assertEquals(listOf(
            QuotaWindow("7天窗口", 11.0, group = "Gemini Models"),
            QuotaWindow("5小时窗口", 0.0, group = "Claude and GPT models"),
            QuotaWindow("5h", 4.0, group = "Gemini Models"),
            QuotaWindow("7d", 68.0), QuotaWindow("7d", 0.0), QuotaWindow("5h", 0.0),
            QuotaWindow("5 hours", 0.0, group = "New Models")
        ), quota.windows)
        assertEquals(quota, AgentQuota.from(gson.toJsonTree(quota).asJsonObject))
    }

    @Test fun quotaGroupsKeepFirstAppearanceAndWindowOrderWithLocalizedDescriptions() {
        // The same grouping works for any engine, including old cached name prefixes.
        val agent = NodeAgent(engine = "future-engine", quota = AgentQuota(windows = listOf(
            QuotaWindow("7天窗口", 11.0, now.plusSeconds(152 * 3600).toString(), "Gemini Models"),
            QuotaWindow("Claude and GPT models · 7天窗口", 0.0, now.plusSeconds(150 * 3600).toString()),
            QuotaWindow("Gemini Models · 5小时窗口", 4.0, now.plusSeconds(12300).toString()),
            QuotaWindow("5h", 0.0, group = "Claude and GPT models"),
            QuotaWindow("7d", 68.0),
            QuotaWindow("7d", 30.0, now.toString(), "Expired group")
        )))
        val zh = remainingQuotaWindows(agent, false, now).byGroup()
        val en = remainingQuotaWindows(agent, true, now).byGroup()
        assertEquals(listOf("Gemini Models", "Claude and GPT models", ""), zh.keys.toList())
        assertEquals(zh.keys.toList(), en.keys.toList())
        assertEquals(listOf(listOf("7d", "5h"), listOf("7d", "5h"), listOf("7d")), zh.values.map { rows -> rows.map { it.label } })
        assertEquals(listOf(
            "7天剩余 89% · 6天8小时后重置", "5小时剩余 96% · 3小时25分钟后重置",
            "7天剩余 100% · 6天6小时后重置", "5小时剩余 100%", "7天剩余 32%"
        ), zh.values.flatten().map { it.description })
        assertEquals(listOf(
            "7-day remaining: 89% · Resets in 6d 8h", "5-hour remaining: 96% · Resets in 3h 25m",
            "7-day remaining: 100% · Resets in 6d 6h", "5-hour remaining: 100%", "7-day remaining: 32%"
        ), en.values.flatten().map { it.description })
        assertNull(zh.getValue("Claude and GPT models").last().resetText)
    }

    @Test fun explicitQuotaGroupDoesNotSplitANameContainingADot() {
        val window = QuotaWindow("Model · 7d", 10.0, group = "Actual group")
        assertEquals(window, window.normalized())
        assertEquals(window.copy(group = "Model", name = "7d"), window.copy(group = " ").normalized())
        assertEquals(QuotaWindow("Standalone", 10.0), QuotaWindow("Standalone", 10.0).normalized())
    }

    @Test fun osVersionWireRoundTripAndOptionalField() {
        val node = Node.from(json("node_id" to "device", "os_version" to "macOS 15.4"))
        assertEquals("macOS 15.4", node.osVersion)
        val encoded = gson.toJsonTree(node).asJsonObject
        assertEquals("macOS 15.4", encoded.str("os_version"))
        assertFalse(encoded.has("osVersion"))
        assertEquals(node, Node.from(encoded))
        for (value in listOf(null, " ", 42, json("unexpected" to true)))
            assertNull(Node.from(json("node_id" to "old", "os_version" to value)).osVersion)
        assertNull(Node.from(json("node_id" to "old")).osVersion)
    }

    @Test fun detailOrderDoesNotDependOnViewportOrTelemetryAvailability() {
        val node = desktop.copy(owned = true, supports_agents = true, supports_terminal = true)
        val expected = listOf(NodeDetailSection.DeviceInfo, NodeDetailSection.ThirdPartyTools, NodeDetailSection.Agents)
        assertEquals(listOf(NodeDetailSection.DeviceInfo, NodeDetailSection.Agents, NodeDetailSection.ThirdPartyTools),
            nodeDetailSections(node.copy(device_type = "cloud")))
        assertEquals(expected, nodeDetailSections(node))
        assertEquals(expected, nodeDetailSections(node.copy(online = false, metrics = null)))
        assertEquals(listOf(NodeDetailSection.DeviceInfo), nodeDetailSections(node.copy(device_type = "browser")))
        assertEquals(listOf(NodeDetailSection.DeviceInfo),
            nodeDetailSections(node.copy(device_type = "android", supports_agents = false, supports_file_transfer = true)))
        assertEquals(listOf(NodeDetailSection.DeviceInfo, NodeDetailSection.Agents),
            nodeDetailSections(Node("cloud", "Cloud", true, listOf("codex"))))
    }

    @Test fun detailActionsFollowAvailableCapabilitiesAndKeepDeleteLast() {
        val node = desktop.copy(owned = true, supports_agents = true, supports_file_transfer = true,
            supports_terminal = true, supports_remote_desktop = true)
        fun actions(n: Node, local: String? = "local", hasOps: Boolean = true, customFolder: Boolean = false) =
            nodeDetailActions(n, hasOps, local, customFolder)
        assertEquals(listOf(NodeDetailAction.Update, NodeDetailAction.SendFile, NodeDetailAction.Terminal, NodeDetailAction.Desktop, NodeDetailAction.Rename, NodeDetailAction.Delete), actions(node))
        assertEquals(listOf(NodeDetailAction.Update, NodeDetailAction.Rename, NodeDetailAction.Delete), actions(node.copy(online = false)))
        assertEquals(listOf(NodeDetailAction.Update, NodeDetailAction.Rename, NodeDetailAction.Delete), actions(node, hasOps = false))
        assertTrue(actions(node.copy(owned = false)).isEmpty())
        assertEquals(listOf(NodeDetailAction.Rename), actions(node.copy(kind = "cloud")))
        assertTrue(actions(node.copy(device_type = "browser")).isEmpty())
        val mobile = node.copy(device_type = "android", supports_agents = false)
        assertEquals(listOf(NodeDetailAction.SendFile, NodeDetailAction.Rename, NodeDetailAction.Delete), actions(mobile))
        assertEquals(listOf(NodeDetailAction.ReceiveFolder, NodeDetailAction.ResetReceiveFolder,
            NodeDetailAction.ConnectionSettings, NodeDetailAction.Rename, NodeDetailAction.Delete), actions(mobile, local = mobile.node_id, customFolder = true))
        assertTrue(node.canManageExternalAgents())
        assertTrue(node.copy(online = false).canManageExternalAgents())
        assertTrue(node.copy(owned = null).canManageExternalAgents())
        assertFalse(node.copy(supports_agents = false).canManageExternalAgents())
        assertFalse(node.copy(device_type = "ios").canManageExternalAgents())
        assertFalse(node.copy(kind = "cloud").canManageExternalAgents())
        assertFalse(node.copy(owned = false).canManageExternalAgents())
    }

    @Test fun previewRepositoryRoundTripsBothNodeEndpointsWithTelemetry() = runBlocking {
        for (english in listOf(false, true)) {
            val endpoint = PreviewEndpoint(english)
            val device = AndroidDevice("test", "Android tablet", "preview", "Android 15")
            val nodes = Repository(endpoint, "preview@test", device).load().nodes
            val direct = endpoint.request("/api/v1/nodes").asJsonArray.map { Node.from(it.asJsonObject) }
            assertEquals(nodes, direct)
            val probes = nodes.single { it.node_id == "demo-mac" }.agent_probes
            assertEquals(externalAgents.map { it.first }.toSet(), probes.map { it.engine }.toSet())
            assertTrue(probes.filter { it.engine in listOf("copilot", "cursor", "kimi") }
                .all { it.state == AgentAvailability.Available && it.models.single().supported_thinking_levels.isEmpty() })
            val cloud = nodes.single { it.isCloud }
            assertEquals(5 * gib, cloud.storage_quota_bytes)
            assertNotNull(cloudStorageFraction(cloud))
            assertNull(hardwareLine(cloud, english))
            assertTrue(remainingQuotaWindows(cloud.agents.single { it.engine == "codex" }, english).isNotEmpty())
            val cloudAgy = cloud.agents.single { it.engine == "agy" }
            assertTrue(cloudAgy.enabled && cloudAgy.ready)
            assertEquals("shared", cloudAgy.quota!!.scope)
            assertEquals(if (english) "Shared quota" else "共享额度", cloudAgy.quota.sharedQuotaLabel(english))
            val cloudGroups = remainingQuotaWindows(cloudAgy, english).byGroup()
            assertEquals(listOf("Gemini Models", "Claude and GPT models"), cloudGroups.keys.toList())
            assertTrue(cloudGroups.values.all { it.map(RemainingQuotaWindow::label) == listOf("7d", "5h") })
            assertFalse(cloud.canManageExternalAgents())
            val mac = nodes.single { it.node_id == "demo-mac" }
            assertEquals("macOS 15.4", mac.osVersion)
            assertEquals("Ubuntu 24.04 LTS", nodes.single { it.node_id == "demo-linux" }.osVersion)
            assertEquals("iOS 18.4", nodes.single { it.device_type == "ios" }.osVersion)
            assertEquals("Android 15", nodes.single { it.device_type == "android" }.osVersion)
            assertEquals("iPadOS · Safari", nodes.single { it.device_type == "browser" }.osVersion)
            assertTrue(hardwareLine(mac, english)!!.parts.none { it.text.startsWith("GPU") })
            val codexAgent = mac.agents.single { it.engine == "codex" }
            assertNull(codexAgent.quota!!.sharedQuotaLabel(english))
            assertNull(AgentQuota().sharedQuotaLabel(english))
            val codex = remainingQuotaWindows(codexAgent, english).byGroup()
            assertEquals(listOf(""), codex.keys.toList())
            assertEquals(2, codex.getValue("").size)
            val longAgent = mac.agents.single { it.engine == "agy" }
            val agy = remainingQuotaWindows(longAgent, english).byGroup()
            assertEquals(listOf("Gemini Models", "Claude and GPT models"), agy.keys.toList())
            assertTrue(agy.values.all { rows -> rows.map { it.label } == listOf("7d", "5h") })
            // Keep full names in the model/wire; only the composed one-line rows ellipsize.
            assertTrue(longAgent.name.length > 64)
            assertEquals(longAgent.name, Node.from(gson.toJsonTree(mac).asJsonObject).agents.single { it.engine == "agy" }.name)
            val longDevice = nodes.single { it.device_type == "ios" }
            assertTrue(longDevice.name.length > 40)
            assertEquals(longDevice.name, Node.from(gson.toJsonTree(longDevice).asJsonObject).name)
            assertTrue(nodes.filter { it.device_type in listOf("android", "ios") }.all { hardwareLine(it, english) == null })
        }
    }

    @Test fun manualClientUpdateEligibility() = runBlocking {
        val preview = PreviewEndpoint(false)
        val repo = Repository(preview, "preview")
        val device = repo.load().nodes.first { it.node_id == "demo-mac" }
        assertTrue(device.hasClientUpdate)
        assertFalse(device.copy(node_update = NodeUpdate("update_required", true)).hasClientUpdate)
        assertFalse(device.copy(update_status = "current").hasClientUpdate)
        assertFalse(device.copy(update_status = "failed").hasClientUpdate)
        assertFalse(device.copy(node_update = NodeUpdate("update_available", true, "updated")).hasClientUpdate)
        assertFalse(device.copy(node_update = NodeUpdate("update_available", true, "rolled_back")).hasClientUpdate)
        val blocked = listOf(device.copy(online = false), device.copy(owned = false), device.copy(node_update = null),
            device.copy(device_type = "server"), device.copy(node_update = NodeUpdate("update_available", false))) +
            listOf("checking", "downloading", "verifying", "draining", "installing").map { device.copy(update_status = it) }
        for (node in blocked) {
            assertFalse(node.hasClientUpdate)
            assertTrue(runCatching { repo.updateClient(node) }.isFailure)
        }
        repo.setAutoUpdate(device, true)
        repo.updateClient(device)
        val updated = repo.load().nodes.first { it.node_id == device.node_id }
        assertTrue(updated.auto_update)
        assertEquals("current", updated.update_status)
        assertTrue(WorkspaceEvent("", "node.updated", device.node_id, json()).refreshesNodes())
    }
}
