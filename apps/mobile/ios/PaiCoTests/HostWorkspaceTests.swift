import XCTest
@testable import PaiCo
import SwiftUI

enum HostExample {
    static let bot = String(repeating: "b", count: 32)
    static let account = HostWorkspace.AccountScope(origin: Gateway.local, userID: "owner", authEpoch: UUID())
    static let first: [String: Any] = [
        "host_schema_version": 1, "cursor": "zero", "nodes": [], "bots": [],
        "onboarding": ["stage": "host_required", "ever_configured": false, "configured_host_node_ids": [],
                       "ready_host_node_ids": [], "setup_host_node_id": NSNull(), "first_bot_id": NSNull(),
                       "first_session_id": NSNull(), "can_create_first": false] as [String: Any]
    ]

    static func page(node: String = "desk", kind: String = "desktop", epoch: Int = 1, revision: String = "r",
                     online: Bool = true, disabled: Bool = false, canRead: Bool = true,
                     created: Bool = true, granted: Bool = false) -> [String: Any] {
        let ready = online && !disabled
        let engine = kind == "cloud" ? "managed" : "codex"
        let onboarding: [String: Any] = [
            "stage": created ? "complete" : "first_pai_required", "ever_configured": true,
            "configured_host_node_ids": [node], "ready_host_node_ids": ready ? [node] : [],
            "setup_host_node_id": node, "first_bot_id": created ? bot as Any : NSNull(), "first_session_id": NSNull(),
            "can_create_first": ready && !created, "extensions": ["host_acquisition": granted, "unknown": true]
        ]
        let host: [String: Any] = [
            "node_id": node, "name": "Home Studio", "device_type": kind, "online": online, "host_protocol": 1,
            "host_attached": true, "host_configured": true, "all_agents_disabled": disabled, "host_ready": ready,
            "host_revision": revision, "owned": true, "supports_file_transfer": true, "capabilities": ["memory_read": canRead, "configure_chat": true],
            "agents": [["id": String(repeating: "c", count: 32), "engine": engine, "name": engine, "enabled": !disabled,
                        "ready": ready, "auth_status": "authenticated"] as [String: Any]]
        ]
        let effective: [String: Any] = ["engine": engine, "source": "host_default"]
        let pai: [String: Any] = [
            "id": bot, "name": "Robin", "kind": "member", "host_node_id": node, "host_online": online, "host_epoch": epoch,
            "online": ready, "availability": online ? (disabled ? "agent_unavailable" : "ready") : "host_offline",
            "chat": NSNull(), "effective_chat": ready ? effective as Any : NSNull()
        ]
        return ["host_schema_version": 1, "cursor": "opaque/+?", "onboarding": onboarding,
                "nodes": [host], "bots": created ? [pai] : []]
    }

    static func phone(_ id: String) -> [String: Any] {
        ["node_id": id, "device_type": "ios", "name": "Phone", "online": true, "engines": [],
         "host_attached": false, "host_configured": false, "host_ready": false, "all_agents_disabled": false]
    }

    static func mainTopics(user: String) -> Data {
        let main: [String: Any] = ["id": "main", "bot_id": bot, "user_id": user, "is_main": true]
        return MockProtocol.json(["main_session": main, "items": [], "has_more": false])
    }

    static func chat(_ localID: String) -> [String: Any] {
        var data = page()
        var nodes = data["nodes"] as! [[String: Any]]
        nodes[0]["capabilities"] = ["chat": true, "memory_read": true]
        data["nodes"] = nodes + [phone(localID)]
        data["cursor"] = "same"
        return data
    }

    static let other = String(repeating: "a", count: 32)

    // Exercise the same v1 projection for REST tests of sessions, cards and device actions.
    static func workspace(_ fields: [String: Any]) -> Data {
        let bots = fields["bots"] as! [[String: Any]]
        let devices = fields["nodes"] as! [[String: Any]]
        let host = page(node: "fixture-host")
        var result = fields
        var setup = ((bots.isEmpty ? first : host)["onboarding"] as! [String: Any])
        let template = (host["bots"] as! [[String: Any]])[0]
        var nodes = devices.map { row in
            phone(row["node_id"] as! String).merging(row) { _, value in value }
        }
        if let firstBot = bots.first {
            setup["first_bot_id"] = firstBot["id"]
            var desktop = (host["nodes"] as! [[String: Any]])[0]
            desktop["capabilities"] = ["chat": true]
            nodes.append(desktop)
        }
        if let device = nodes.firstIndex(where: { $0["device_type"] as? String == "desktop" && $0["supports_agents"] as? Bool == true }) {
            nodes[device].merge(["host_protocol": 1, "host_attached": true, "host_revision": "r", "owned": true,
                                 "capabilities": ["configure_agents": true, "worker": true, "probe_agents": true, "manage_cli": true]]) { _, value in value }
        }
        result["host_schema_version"] = 1
        result["onboarding"] = setup
        result["cursor"] = fields["cursor"] ?? "fixture"
        result["bots"] = bots.map { template.merging($0) { _, value in value } }
        result["nodes"] = nodes
        return MockProtocol.json(result)
    }

    // These REST fixtures leave scene recovery suspended so the test controls SSE delivery.
    @MainActor static func connect(_ app: AppState) async throws {
        let workspace = try XCTUnwrap(app.hosts)
        let owner = try XCTUnwrap(workspace.account)
        XCTAssertTrue(workspace.receive(.ready, from: owner))
        workspace.requireFull()
        try await app.reload(refreshNodes: true)
        XCTAssertTrue(workspace.canChat(bot))
    }

    static func event(_ type: String, id: String = bot, marker: String = "") throws -> NotificationSignal {
        let target = type.hasPrefix("node.") && id == bot ? "desk" : id
        let data = MockProtocol.json(["event_id": "7", "type": type, "user_id": "owner", "resource_id": target,
                                      "resource_type": "bot", "occurred_at": "2026-12-22T03:00:00Z",
                                      "payload": ["text": marker, "summary": marker, "memory": marker, "node_id": target]])
        return .changed(try JSONDecoder().decode(WorkspaceEvent.self, from: data))
    }

    @MainActor static func connected() -> HostWorkspace {
        let workspace = HostWorkspace()
        workspace.reset(account)
        XCTAssertTrue(workspace.receive(.ready, from: account))
        return workspace
    }
}

@MainActor final class HostWorkspaceTests: XCTestCase {
    typealias Sample = HostExample

    func testMemoryTransportAndEntryScope() async throws {
        let workspace = Sample.connected()
        try await workspace.refresh { _ in MockProtocol.json(Sample.page()) }
        let entry = String(repeating: "d", count: 32)
        let scope = try XCTUnwrap(workspace.memoryScope(botID: Sample.bot, entryID: entry))
        let gateway = try Gateway(Gateway.local)
        XCTAssertNil(HTTPClient(gateway: gateway).transport.configuration.urlCache)
        let http = HTTPClient(gateway: gateway, transport: MockProtocol.session())
        let marker = UUID().uuidString
        defer { MockProtocol.respond = nil }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.httpMethod, "GET")
            XCTAssertEqual(request.url?.query, "entry_id=" + entry)
            XCTAssertEqual(request.cachePolicy, .reloadIgnoringLocalCacheData)
            XCTAssertEqual(request.value(forHTTPHeaderField: "Cache-Control"), "no-store")
            return (200, MockProtocol.json(["host_node_id": "desk", "host_epoch": 1, "host_revision": "r",
                                            "entries": [["entry_id": entry, "body": marker]]]))
        }
        let value = try await workspace.readMemory(scope) { try await http.request($0) }
        XCTAssertEqual(value, marker)
        MockProtocol.respond = { _ in (403, MockProtocol.json(["error": marker, "code": marker])) }
        do {
            _ = try await workspace.readMemory(scope) { try await http.request($0) }
            XCTFail("Denied read succeeded")
        } catch {
            XCTAssertFalse(String(reflecting: error).contains(marker))
        }
    }

    func testSnapshotsAndStaticExtensions() async throws {
        let workspace = Sample.connected()
        var calls = 0
        let extensions = HostExtensions(workspace: workspace, registered: [.acquire: { _ in
            calls += 1
            return AnyView(Text("Test"))
        }])
        try await workspace.refresh { path in
            XCTAssertEqual(path, "/api/v1/workspace?message_limit=30")
            return MockProtocol.json(Sample.first)
        }
        XCTAssertEqual(workspace.current?.onboarding.stage, .host_required)
        XCTAssertNil(extensions.view(.acquire))
        try await workspace.refresh { _ in MockProtocol.json(Sample.page(kind: "server", online: false, disabled: true, created: false)) }
        XCTAssertEqual(workspace.current?.onboarding.stage, .first_pai_required)
        XCTAssertEqual(workspace.current?.onboarding.can_create_first, false)
        XCTAssertEqual(workspace.current?.nodes["desk"]?.all_agents_disabled, true)
        try await workspace.refresh { _ in MockProtocol.json(Sample.page(created: false, granted: true)) }
        XCTAssertEqual(workspace.current?.onboarding.can_create_first, true)
        XCTAssertNil(HostExtensions(workspace: workspace).view(.acquire))
        XCTAssertNotNil(extensions.view(.acquire))
        XCTAssertEqual(calls, 1)
        try await workspace.refresh { _ in MockProtocol.json(Sample.page(kind: "cloud")) }
        XCTAssertEqual(workspace.current?.onboarding.stage, .complete)
        XCTAssertEqual(workspace.current?.nodes["desk"]?.canConfigureChat, false)
        XCTAssertEqual(workspace.current?.nodes["desk"]?.agents?.first?.engine, "managed")
        XCTAssertNil(extensions.view(.acquire))
        try await workspace.refresh { path in
            XCTAssertTrue(path.contains("since=opaque%2F%2B%3F"))
            return MockProtocol.json(["host_schema_version": 1, "cursor": "a"])
        }
        XCTAssertEqual(workspace.cursor, "a")
        XCTAssertEqual(workspace.current?.bots.count, 1)
    }

    func testStableDisplayDuringReconnect() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        p.language = .en
        let app = AppState(preferences: p, gateway: try Gateway(Gateway.local), transport: MockProtocol.session(), storage: storage)
        let hosts = try XCTUnwrap(app.hosts)
        hosts.reset(Sample.account)
        let bot = Bot(id: Sample.bot, host_node_id: "desk")
        try await hosts.refresh(allowDisconnected: true) { _ in MockProtocol.json(Sample.page(online: false)) }
        XCTAssertNil(app.paiPresence(bot))
        XCTAssertTrue(hosts.receive(.ready, from: Sample.account))
        XCTAssertEqual(app.paiStatusLabel(bot), "")
        var reads = 0, mounts = 0
        let registry = HostExtensions(workspace: hosts, registered: [
            .accountExtensions: { _ in AnyView(Text("Usage").task { reads += 1 }) },
            .nodeListBanner: { _ in AnyView(Text("Banner")) }
        ])
        struct Screen: View {
            let registry: HostExtensions
            let bot: Bot
            let appeared: () -> Void
            var body: some View {
                VStack {
                    MemberAvatar(bot: bot, size: SidebarGeometry.avatarSize).onAppear(perform: appeared)
                    registry.view(.accountExtensions)
                }
            }
        }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true }
        func publish(_ online: Bool, granted: Bool = true) async throws {
            var page = Sample.page(kind: "cloud", online: online)
            var setup = page["onboarding"] as! [String: Any]
            setup["extensions"] = ["account_extensions": granted, "node.list.banner": true]
            page["onboarding"] = setup
            try await hosts.refresh { _ in MockProtocol.json(page) }
        }
        try await publish(false)
        window.rootViewController = UIHostingController(rootView: Screen(registry: registry, bot: bot) { mounts += 1 }
            .environmentObject(app).environmentObject(p))
        window.isHidden = false
        for online in [false, true] {
            try await publish(online)
            let expected = online ? "Online" : "Offline"
            for _ in 0..<30 {
                XCTAssertTrue(hosts.receive(try Sample.event("node.updated", id: "desk"), from: Sample.account))
                XCTAssertEqual(app.paiStatusLabel(bot), expected)
                try await publish(online)
                XCTAssertEqual(app.paiStatusLabel(bot), expected)
            }
            for signals in Array(repeating: [NotificationSignal.disconnected, .ready], count: 3)
                + [[try Sample.event("node.updated")], [try Sample.event("profile.updated")]] {
                for signal in signals {
                    _ = hosts.receive(signal, from: Sample.account)
                    try await Task.sleep(for: .milliseconds(60))
                    XCTAssertEqual(app.paiStatusLabel(bot), expected)
                    XCTAssertNotNil(registry.view(.accountExtensions))
                    XCTAssertNotNil(registry.view(.nodeListBanner))
                    XCTAssertNil(hosts.current?.nodes["desk"])
                    XCTAssertNil(hosts.memoryScope(botID: Sample.bot))
                    XCTAssertFalse(hosts.canChat(Sample.bot))
                }
                try await publish(online)
                XCTAssertNotNil(registry.view(.nodeListBanner))
                try await hosts.refresh { _ in MockProtocol.json(["host_schema_version": 1, "cursor": "next"]) }
                try await Task.sleep(for: .milliseconds(60))
                XCTAssertEqual(reads, 1)
                XCTAssertEqual(mounts, 1)
            }
            hosts.disconnect()
            try await hosts.refresh(allowDisconnected: true) { _ in MockProtocol.json(Sample.page(online: !online)) }
            XCTAssertEqual(app.paiStatusLabel(bot), expected)
            XCTAssertTrue(hosts.receive(.ready, from: Sample.account))
            XCTAssertEqual(app.paiStatusLabel(bot), expected)
        }
        try await publish(true, granted: false)
        XCTAssertNil(registry.view(.accountExtensions))
        try await publish(true)
        _ = hosts.receive(try Sample.event("node.deleted", id: "desk"), from: Sample.account)
        XCTAssertNil(hosts.baseline?.nodes["desk"])
        XCTAssertNotNil(registry.view(.accountExtensions))
        try await publish(true)
        do {
            try await hosts.refresh { _ in throw SkiffError.http(403, "denied") }
            XCTFail("Forbidden workspace was accepted")
        } catch SkiffError.http(403, _) {}
        XCTAssertNil(hosts.baseline)
        try await hosts.refresh { _ in MockProtocol.json(Sample.page(disabled: true)) }
        XCTAssertEqual(app.paiStatusLabel(bot), "Unavailable")
        try await hosts.refresh { _ in MockProtocol.json(Sample.page(node: "studio", epoch: 2, online: false)) }
        XCTAssertNil(app.paiPresence(bot))
        XCTAssertNil(app.paiPresence(Bot(id: Sample.other, host_node_id: "studio")))
        let moved = Bot(id: bot.id, host_node_id: "studio")
        XCTAssertEqual(app.paiStatusLabel(moved), "Offline")
        hosts.disconnect()
        try await hosts.refresh(allowDisconnected: true) { _ in MockProtocol.json(Sample.page(node: "studio", epoch: 3)) }
        XCTAssertNil(app.paiPresence(moved))
        XCTAssertTrue(hosts.receive(.ready, from: Sample.account))
        try await hosts.refresh { _ in MockProtocol.json(Sample.page(node: "studio", epoch: 3)) }
        XCTAssertEqual(app.paiStatusLabel(moved), "Online")
        hosts.reset(.init(origin: Gateway.local, userID: "owner", authEpoch: UUID()))
        XCTAssertNil(app.paiPresence(moved))
        XCTAssertNil(hosts.baseline)
        hosts.reset(nil)
        XCTAssertNil(registry.view(.accountExtensions))
    }

    func testSiblingEventsDoNotRetireMemoryOrStarveReadback() async throws {
        let hosts = Sample.connected()
        try await hosts.refresh { _ in MockProtocol.json(Sample.page()) }
        let lease = try XCTUnwrap(hosts.memoryScope(botID: Sample.bot))
        for _ in 0..<30 {
            try await hosts.refresh { _ in
                XCTAssertTrue(hosts.receive(try Sample.event("node.agent.updated", id: "other"), from: Sample.account))
                return MockProtocol.json(Sample.page())
            }
            XCTAssertEqual(hosts.memoryScope(botID: Sample.bot), lease)
        }
        XCTAssertFalse(hosts.receive(try Sample.event("transfer.signal"), from: Sample.account))
        XCTAssertEqual(hosts.memoryScope(botID: Sample.bot), lease)
    }

    func testNodeProgressKeepsDisplayWithoutReusingGrants() async throws {
        let hosts = Sample.connected()
        try await hosts.refresh { _ in MockProtocol.json(Sample.page(revision: "0")) }
        for step in 1...20 {
            XCTAssertTrue(hosts.receive(try Sample.event("node.updated", id: "desk"), from: Sample.account))
            XCTAssertEqual(hosts.deviceDisplay?.nodes["desk"]?.host_revision, String(step - 1))
            XCTAssertNil(hosts.current?.nodes["desk"])
            XCTAssertNil(hosts.memoryScope(botID: Sample.bot))
            try await hosts.refresh { path in
                XCTAssertTrue(path.contains("domains=onboarding,nodes,bots"))
                return MockProtocol.json(Sample.page(revision: String(step)))
            }
            XCTAssertEqual(hosts.deviceDisplay?.nodes["desk"]?.host_revision, String(step))
            XCTAssertNotNil(hosts.current?.nodes["desk"])
        }
        hosts.disconnect()
        XCTAssertNil(hosts.current)
        XCTAssertEqual(hosts.deviceDisplay, hosts.baseline)
        XCTAssertEqual(hosts.baseline?.nodes["desk"]?.host_revision, "20")
    }

    func testForegroundResumeCache() async throws {
        let hosts = Sample.connected()
        let page = MockProtocol.json(Sample.chat("phone"))
        try await hosts.refresh { _ in page }
        let cached = try XCTUnwrap(hosts.deviceDisplay)
        let node = Node(node_id: "desk", name: "Home Studio", online: true, engines: [], device_type: "desktop", owned: true)
        for _ in 0..<12 {
            let previous = hosts.lease("desk")
            for signal in [NotificationSignal.disconnected, .ready] {
                _ = hosts.receive(signal, from: Sample.account)
                XCTAssertEqual(hosts.deviceDisplay, cached)
                XCTAssertTrue(DeviceStorage.canDisplay(node, hosts: hosts, userID: Sample.account.userID))
                XCTAssertTrue(hosts.canChat(Sample.bot, display: true))
                XCTAssertFalse(hosts.readFailed)
                XCTAssertFalse(hosts.canChat(Sample.bot))
                XCTAssertNil(hosts.memoryScope(botID: Sample.bot))
            }
            try await hosts.refresh { path in
                XCTAssertTrue(path.contains("/delta?"))
                XCTAssertEqual(hosts.deviceDisplay, cached)
                return page
            }
            XCTAssertNotEqual(previous, hosts.lease("desk"))
            XCTAssertEqual(hosts.deviceDisplay, cached)
            XCTAssertTrue(hosts.canChat(Sample.bot))
        }
        try await hosts.refresh { _ in MockProtocol.json(Sample.page(revision: "new", online: false)) }
        XCTAssertEqual(hosts.deviceDisplay?.nodes["desk"]?.online, false)
        do {
            try await hosts.refresh { _ in throw SkiffError.http(401, "") }
            XCTFail("Accepted expired login")
        } catch SkiffError.http(401, _) {}
        XCTAssertNil(hosts.deviceDisplay)
        try await hosts.refresh { _ in page }
        hosts.reset(.init(origin: Gateway.local, userID: "other", authEpoch: UUID()))
        XCTAssertNil(hosts.deviceDisplay)
        XCTAssertNil(hosts.baseline)
    }

    func testLandingKeepsLastPageButNotPermissionsDuringReconnect() async throws {
        let workspace = Sample.connected()
        try await workspace.refresh { _ in MockProtocol.json(Sample.first) }
        for signal in [try Sample.event("node.registered"), .disconnected, .ready] {
            _ = workspace.receive(signal, from: Sample.account)
            XCTAssertNil(workspace.current?.nodes["desk"])
            XCTAssertFalse(workspace.readFailed)
            XCTAssertEqual(workspace.baseline?.onboarding.stage, .host_required)
        }
        try await workspace.refresh { _ in MockProtocol.json(Sample.page(created: false)) }
        XCTAssertEqual(workspace.current?.onboarding.stage, .first_pai_required)
        workspace.reset(nil)
        XCTAssertNil(workspace.baseline)
    }

    func testUnknownEventAndResyncRequireFullSnapshot() async throws {
        let workspace = Sample.connected()
        func fullSnapshot(_ path: String) -> Data {
            XCTAssertEqual(path, "/api/v1/workspace?message_limit=30")
            return MockProtocol.json(Sample.page())
        }
        try await workspace.refresh(using: fullSnapshot)
        let original = try XCTUnwrap(workspace.memoryScope(botID: Sample.bot))
        XCTAssertFalse(workspace.receive(try Sample.event("chat.stream.delta"), from: Sample.account))
        XCTAssertEqual(workspace.memoryScope(botID: Sample.bot), original)
        try await workspace.refresh { _ in
            XCTAssertTrue(workspace.receive(try Sample.event("future.unknown"), from: Sample.account))
            return MockProtocol.json(Sample.page())
        }
        XCTAssertNil(workspace.cursor)
        XCTAssertNil(workspace.memoryScope(botID: Sample.bot))
        try await workspace.refresh(using: fullSnapshot)
        let renewed = try XCTUnwrap(workspace.memoryScope(botID: Sample.bot))
        XCTAssertNotEqual(renewed, original)
        XCTAssertFalse(workspace.receive(.resyncRequired, from: Sample.account))
        XCTAssertNil(workspace.cursor)
        XCTAssertNil(workspace.memoryScope(botID: Sample.bot))
        try await workspace.refresh { _ in XCTFail("No connection"); return Data() }
        XCTAssertTrue(workspace.receive(.ready, from: Sample.account))
        XCTAssertNil(workspace.current)
        try await workspace.refresh(using: fullSnapshot)
        XCTAssertNotEqual(try XCTUnwrap(workspace.memoryScope(botID: Sample.bot)), renewed)
    }

    func testDiscardPartialAndLatePages() async throws {
        let workspace = Sample.connected()
        let initial = Sample.page(epoch: 2)
        try await workspace.refresh { _ in MockProtocol.json(initial) }
        var duplicate = initial
        let nodes = try XCTUnwrap(initial["nodes"] as? [[String: Any]])
        duplicate["nodes"] = nodes + nodes
        var dangling = initial
        dangling["bots"] = Sample.page(node: "other")["bots"]
        for bad in [duplicate, dangling, Sample.page(), Sample.page(node: "other", epoch: 2),
                    ["host_schema_version": 1, "cursor": "next", "nodes": []],
                    ["host_schema_version": 1, "cursor": "next", "resync_required": true],
                    ["host_schema_version": 2, "cursor": "next"], ["cursor": "next"]] {
            var requests = 0
            try await workspace.refresh { path in
                requests += 1
                if requests == 1 { return MockProtocol.json(bad) }
                XCTAssertNil(workspace.current)
                XCTAssertEqual(path, "/api/v1/workspace?message_limit=30")
                return MockProtocol.json(initial)
            }
            XCTAssertEqual(requests, 2)
            XCTAssertEqual(workspace.current?.bots[Sample.bot]?.host_epoch, 2)
        }
        try await workspace.refresh { _ in
            XCTAssertTrue(workspace.receive(try Sample.event("node.deleted"), from: Sample.account))
            return MockProtocol.json(Sample.page(epoch: 3))
        }
        XCTAssertNil(workspace.current?.nodes["desk"])
        try await workspace.refresh { path in
            XCTAssertTrue(path.contains("domains=onboarding,nodes,bots"))
            return MockProtocol.json(Sample.first)
        }
        XCTAssertTrue(workspace.current?.bots.isEmpty == true)
        try await workspace.refresh { _ in
            workspace.reset(.init(origin: Gateway.local, userID: "owner", authEpoch: UUID()))
            return MockProtocol.json(initial)
        }
        XCTAssertNil(workspace.current)
        XCTAssertNil(workspace.cursor)
        XCTAssertFalse(workspace.receive(.ready, from: Sample.account))
    }

    func testMemoryAccessAndRevocation() async throws {
        let workspace = Sample.connected()
        let bot = Sample.bot
        try await workspace.refresh { _ in MockProtocol.json(Sample.page(disabled: true)) }
        let scope = try XCTUnwrap(workspace.memoryScope(botID: bot))
        XCTAssertNil(workspace.memoryScope(botID: bot, entryID: "../escape"))
        let marker = UUID().uuidString
        let page = MockProtocol.json(["host_node_id": "desk", "host_epoch": 1, "host_revision": "r", "content": marker])
        let content = try await workspace.readMemory(scope) { path in
            XCTAssertEqual(path, "/api/v1/bots/" + bot + "/memory")
            return page
        }
        XCTAssertEqual(content, marker)
        let changed = try Sample.event("bot.memory.changed", marker: marker)
        XCTAssertFalse(String(reflecting: changed).contains(marker))
        do {
            _ = try await workspace.readMemory(scope) { _ in
                XCTAssertFalse(workspace.receive(changed, from: Sample.account))
                return page
            }
            XCTFail("Late memory was accepted")
        } catch {}
        XCTAssertNotEqual(workspace.memoryScope(botID: bot), scope)
        for event in ["node.updated", "node.agent.updated", "bot.updated", "profile.updated"] {
            XCTAssertTrue(workspace.receive(try Sample.event(event), from: Sample.account))
            XCTAssertNil(workspace.memoryScope(botID: bot))
            try await workspace.refresh { path in
                XCTAssertTrue(path.contains("domains=onboarding,nodes,bots"))
                return MockProtocol.json(Sample.page())
            }
        }
        let current = try XCTUnwrap(workspace.memoryScope(botID: bot))
        do {
            _ = try await workspace.readMemory(current) { _ in
                XCTAssertFalse(workspace.receive(.disconnected, from: Sample.account))
                return page
            }
            XCTFail("A disconnected read survived")
        } catch {}
        XCTAssertTrue(workspace.receive(.ready, from: Sample.account))
        XCTAssertNil(workspace.memoryScope(botID: bot))
        try await workspace.refresh { _ in MockProtocol.json(Sample.page(canRead: false)) }
        XCTAssertNil(workspace.memoryScope(botID: bot))
        try await workspace.refresh { _ in MockProtocol.json(Sample.page(node: "next", epoch: 2)) }
        let moved = try XCTUnwrap(workspace.memoryScope(botID: bot))
        do {
            _ = try await workspace.readMemory(moved) { _ in page }
            XCTFail("Old host content survived a move")
        } catch {}
        XCTAssertFalse(String(reflecting: workspace.current).contains(marker))
    }
}

enum HostVectors {
    struct HTTP: Decodable {
        let path, method: String
        let status: Int
        let headers: [String:String]?
    }
    static func data(_ name: String) throws -> Data {
        try Data(contentsOf: XCTUnwrap(Bundle(for: HostWorkspaceTests.self)
            .url(forResource: name, withExtension: "json", subdirectory: "host-v1")))
    }
    static func http() throws -> [String:[String:Any]] {
        try XCTUnwrap(JSONSerialization.jsonObject(with: data("http")) as? [String:[String:Any]])
    }
}

extension HostWorkspaceTests {
    func testFrozenHostVectors() async throws {
        let examples = try HostVectors.http()
        let decoder = JSONDecoder()
        XCTAssertEqual(try decoder.decode([String:HostVectors.HTTP].self, from: HostVectors.data("http")).count, 50)
        let workspace = Sample.connected()
        for key in ["zero","attached","first","offline","disabled","managed","unknown_extension","zero_agents","complete","removed","unchanged"] {
            let data = MockProtocol.json(try XCTUnwrap(examples[key]?["body"]))
            try await workspace.refresh { _ in data }
            let page = try XCTUnwrap(workspace.current, key)
            XCTAssertFalse(page.onboarding.extensions?.permits(.acquire) == true)
            if key == "first" || key == "managed" { XCTAssertTrue(page.onboarding.can_create_first) }
            if key == "complete" {
                let scope = try XCTUnwrap(workspace.memoryScope(botID: Sample.bot))
                let memory = try await workspace.readMemory(scope) { path in
                    XCTAssertEqual(examples["memory"]?["path"] as? String, path)
                    return MockProtocol.json(try XCTUnwrap(examples["memory"]?["body"]))
                }
                XCTAssertTrue(memory.contains("周报"))
            } else {
                XCTAssertNil(workspace.memoryScope(botID: Sample.bot))
                XCTAssertFalse(page.nodes.values.contains(where: \.canConfigureChat))
            }
        }
        XCTAssertEqual(workspace.cursor, "next2")
        var full = try XCTUnwrap(examples["complete"]?["body"] as? [String: Any])
        var node = try XCTUnwrap((full["nodes"] as? [[String: Any]])?.first)
        node.removeValue(forKey: "host_protocol")
        full["nodes"] = [node]
        XCTAssertThrowsError(try decoder.decode(HostPage.self, from: MockProtocol.json(full)))
        node["host_protocol"] = 1
        node.removeValue(forKey: "owned")
        full["nodes"] = [node]
        let unowned = try XCTUnwrap(decoder.decode(HostPage.self, from: MockProtocol.json(full)).snapshot?.nodes.values.first)
        XCTAssertNil(unowned.capabilities)
        XCTAssertFalse(unowned.canConfigureChat)
        XCTAssertThrowsError(try decoder.decode(HostPage.self, from: MockProtocol.json(XCTUnwrap(examples["resync"]?["body"]))))
        struct Events: Decodable {
            struct Frame: Decodable {
                let event: String
                let data: WorkspaceEvent?
                enum CodingKeys: CodingKey { case event, data }
                init(from decoder: Decoder) throws {
                    let c = try decoder.container(keyedBy: CodingKeys.self)
                    event = try c.decode(String.self, forKey: .event)
                    if event == "memory.save.status" {
                        XCTAssertThrowsError(try c.decode(WorkspaceEvent.self, forKey: .data))
                        data = nil
                        return
                    }
                    data = event == "ready" ? nil : try c.decode(WorkspaceEvent.self, forKey: .data)
                }
            }
            let events: [Frame]
        }
        let events = try decoder.decode(Events.self, from: HostVectors.data("sse")).events.filter { $0.event != "memory.save.status" }
        let required: Set = ["ready", "node.updated", "node.registered", "node.deleted", "node.agent.updated",
                             "bot.created", "bot.updated", "bot.deleted", "bot.memory.changed", "profile.updated",
                             "chat.stream.start", "chat.stream.delta", "chat.stream.snapshot", "chat.stream.end"]
        XCTAssertTrue(required.isSubset(of: events.map(\.event)))
        for frame in events where frame.event != "ready" { XCTAssertEqual(frame.event, frame.data?.type) }
        struct Failure: Decodable { struct Body: Decodable { let code: String }; let body: Body }
        let errors = try decoder.decode([Failure].self, from: HostVectors.data("errors"))
        XCTAssertEqual(Set(errors.map(\.body.code)).count, 24)
    }
}

// URLProtocol provides a real URLSession byte stream held open until the test
// disconnects. No server, production auth, APNs or WebSocket is involved.
final class HostStream: URLProtocol {
    static let lock = NSLock()
    static weak var live: HostStream?
    static func session() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [HostStream.self]
        return URLSession(configuration: config)
    }
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
        let response = HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: "HTTP/1.1",
                                       headerFields: ["Content-Type":"text/event-stream"])!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        Self.lock.withLock { Self.live = self }
        client?.urlProtocol(self, didLoad: Data("event: ready\ndata: {\"protocol_version\":1,\"requires_snapshot\":true}\n\n".utf8))
    }
    override func stopLoading() { Self.lock.withLock { if Self.live === self { Self.live = nil } } }
    static func finish() {
        guard let stream = lock.withLock({ live }) else { return XCTFail("Missing stream") }
        stream.client?.urlProtocolDidFinishLoading(stream)
    }
    static func send(_ frame: String) {
        guard let stream = lock.withLock({ live }) else { return XCTFail("Missing stream") }
        stream.client?.urlProtocol(stream, didLoad: Data(frame.utf8))
    }
}

extension HostWorkspaceTests {
    func testChatRequiresExplicitOwnedHostGrant() async throws {
        let workspace = Sample.connected()
        let examples = try HostVectors.http()
        let full = try XCTUnwrap(examples["complete"]?["body"] as? [String:Any])
        var offline = Sample.page(node: "desk-1", online: false)
        var devices = try XCTUnwrap(offline["nodes"] as? [[String:Any]])
        devices[0]["capabilities"] = ["chat":true, "memory_read":true, "configure_chat":true]
        offline["nodes"] = devices
        try await workspace.refresh { _ in MockProtocol.json(offline) }
        XCTAssertTrue(workspace.canChat(Sample.bot))
        XCTAssertNil(workspace.configuration(Sample.bot))
        XCTAssertNil(workspace.memoryScope(botID: Sample.bot))
        devices[0]["capabilities"] = ["chat":false]
        offline["nodes"] = devices
        try await workspace.refresh { _ in MockProtocol.json(offline) }
        XCTAssertFalse(workspace.canChat(Sample.bot))
        for key in ["owned", "capabilities"] {
            var page = full
            var nodes = try XCTUnwrap(page["nodes"] as? [[String:Any]])
            nodes[0][key] = nil
            page["nodes"] = nodes
            try await workspace.refresh { _ in MockProtocol.json(page) }
            XCTAssertFalse(workspace.canChat(Sample.bot), key)
        }
    }

    func testEffectiveModelsDoNotReplaceLegacySettingsOrReadiness() async throws {
        let hosts = Sample.connected()
        var page = try XCTUnwrap(HostVectors.http()["complete"]?["body"] as? [String:Any])
        var nodes = try XCTUnwrap(page["nodes"] as? [[String:Any]])
        let effective: [String:Any] = ["provider":"Example", "model":"Studio", "inherited":true, "inherited_from":"platform"]
        nodes[0]["effective_chat_model"] = effective
        nodes[0]["effective_worker_model"] = effective
        page["nodes"] = nodes
        try await hosts.refresh { _ in MockProtocol.json(page) }
        let node = try XCTUnwrap(hosts.current?.nodes["desk-1"])
        XCTAssertFalse(node.hasModelSettings)
        XCTAssertNotNil(hosts.configuration(Sample.bot))
        XCTAssertTrue(node.canHostPai)
        for key in ["has_configured_agent", "ready_for_bots", "owned"] {
            var changed = nodes
            changed[0][key] = false
            page["nodes"] = changed
            try await hosts.refresh { _ in MockProtocol.json(page) }
            XCTAssertFalse(try XCTUnwrap(hosts.current?.nodes["desk-1"]).canHostPai)
        }
    }

    func testHostChoiceRequiresExplicitSupportedEffort() throws {
        let examples = try HostVectors.http()
        let node = try JSONDecoder().decode(HostDevice.self, from: MockProtocol.json(try XCTUnwrap(examples["node"]?["body"])))
        let bot = try JSONDecoder().decode(HostPai.self, from: MockProtocol.json(try XCTUnwrap(examples["choose_chat"]?["body"])))
        let chat = try XCTUnwrap(bot.effective_chat)
        XCTAssertTrue(HostChoice(engine: "codex").valid(in: node))
        XCTAssertFalse(HostChoice(engine: "codex", model: "model-a").valid(in: node))
        XCTAssertFalse(HostChoice(engine: "codex", model: "model-a", thinking: "medium").valid(in: node))
        XCTAssertTrue(HostChoice(engine: "codex", model: "model-a", thinking: "low").valid(in: node))
        XCTAssertEqual(node.chatSummary(chat, chinese: true), "Codex · A · 低")
        XCTAssertEqual(node.chatSummary(chat, chinese: false), "Codex · A · Low")
    }

    func testListAndDetailResolveOnlyForTheCurrentGrantAndNode() async throws {
        let workspace = Sample.connected()
        var bannerCalls = 0, detailCalls = 0
        let provider = HostExtensions(workspace: workspace, registered: [
            .nodeListBanner: { context in
                XCTAssertEqual(context.account, Sample.account)
                XCTAssertNil(context.node)
                bannerCalls += 1
                return AnyView(Text("List fixture"))
            },
            .nodeDetail: { context in
                detailCalls += 1
                return context.node?.node_id == "desk" ? AnyView(Text("Detail fixture")) : nil
            }])
        func apply(_ value: [String: Any], _ grants: [String: Any]) async throws {
            var value = value
            var setup = try XCTUnwrap(value["onboarding"] as? [String:Any])
            setup["extensions"] = grants
            value["onboarding"] = setup
            try await workspace.refresh { _ in MockProtocol.json(value) }
        }
        let grants = ["node.list.banner": true, "node_detail": true]
        try await apply(Sample.first, ["host_acquisition": true, "node_list_banner": true])
        XCTAssertNil(provider.view(.nodeListBanner))
        try await apply(Sample.first, ["node.list.banner": "true", "host_acquisition": true,
                                       "node_detail": true, "account_extensions": true])
        let confirmed = try XCTUnwrap(workspace.current?.onboarding.extensions)
        XCTAssertFalse(confirmed.permits(.nodeListBanner))
        XCTAssertTrue([HostSlot.acquire, .nodeDetail, .accountExtensions].allSatisfy(confirmed.permits))
        XCTAssertNil(provider.view(.nodeListBanner))
        try await apply(Sample.first, grants)
        XCTAssertNil(HostExtensions(workspace: workspace).view(.nodeListBanner))
        XCTAssertNil(HostExtensions(workspace: workspace, registered: [.nodeListBanner: { _ in nil }]).view(.nodeListBanner))
        XCTAssertNotNil(provider.view(.nodeListBanner))
        XCTAssertEqual(bannerCalls, 1)
        try await apply(Sample.page(created: false), grants)
        XCTAssertNil(provider.view(.nodeDetail, nodeID: "desk"))
        try await apply(Sample.page(kind: "cloud", created: false), grants)
        XCTAssertNil(HostExtensions(workspace: workspace).view(.nodeDetail, nodeID: "desk"))
        XCTAssertNotNil(provider.view(.nodeDetail, nodeID: "desk"))
        XCTAssertEqual(detailCalls, 1)
        try await apply(Sample.page(node: "other", kind: "cloud", created: false), grants)
        XCTAssertNil(provider.view(.nodeDetail, nodeID: "desk"))
        XCTAssertNil(provider.view(.nodeDetail, nodeID: "other"))
        XCTAssertEqual(detailCalls, 2)
        try await apply(Sample.page(kind: "cloud", created: false), [:])
        XCTAssertNil(provider.view(.nodeDetail, nodeID: "desk"))
        XCTAssertNil(provider.view(.nodeListBanner))
        try await apply(Sample.page(kind: "cloud", created: false), grants)
        workspace.disconnect()
        XCTAssertNotNil(provider.view(.nodeDetail, nodeID: "desk"))
        XCTAssertNotNil(provider.view(.nodeListBanner))
        XCTAssertNil(workspace.current)
        _ = workspace.receive(.ready, from: Sample.account)
        try await apply(Sample.page(kind: "cloud", created: false), grants)
        workspace.reset(.init(origin: Gateway.local, userID: "other", authEpoch: UUID()))
        XCTAssertNil(provider.view(.nodeDetail, nodeID: "desk"))
        XCTAssertNil(provider.view(.nodeListBanner))
        XCTAssertEqual(detailCalls, 3)
        XCTAssertEqual(bannerCalls, 2)
    }

    func testHostAgentQuotaProjection() throws {
        var root = HostExample.page()
        var nodes = try XCTUnwrap(root["nodes"] as? [[String: Any]])
        var agents = try XCTUnwrap(nodes[0]["agents"] as? [[String: Any]])
        var other = agents[0]
        other["id"] = String(repeating: "d", count: 32)
        other["engine"] = "agy"
        other["quota"] = ["windows": [["name": "Gemini · 7d", "used_percent": 11]]]
        agents.append(other)
        var workspace = Workspace()
        let cases: [(Any?, AgentQuota?)] = [
            (["scope": "shared", "windows": [["name": "5h", "used_percent": 38]]] as [String: Any],
             AgentQuota(scope: "shared", windows: [QuotaWindow(name: "5h", used_percent: 38)])),
            (["summary": "available"], AgentQuota(summary: "available")),
            (["windows": "unknown"], nil), (NSNull(), nil), (nil, nil)
        ]
        for (payload, expected) in cases {
            agents[0]["quota"] = payload
            nodes[0]["agents"] = agents
            root["nodes"] = nodes
            let data = MockProtocol.json(root)
            let page = try JSONDecoder().decode(HostPage.self, from: data)
            XCTAssertEqual(page.snapshot?.nodes["desk"]?.agents?.first?.quota, expected)
            workspace = try page.projection(data).applying(to: workspace)
            XCTAssertEqual(workspace.nodes.first?.agents?.first?.quota, expected)
            let window = try XCTUnwrap(workspace.nodes.first?.agents?.last?.remainingQuotaWindows().first)
            XCTAssertEqual(window.group, "Gemini")
            XCTAssertEqual(window.percentage, "89%")
        }
    }

    func testBrowserPresenceDoesNotRequireHostFields() throws {
        var row = Sample.first
        row["nodes"] = [["device_type": "browser", "name": "Browser", "online": true,
                         "node_id": "browser-" + Sample.bot, "engines": [], "ephemeral": true] as [String:Any]]
        let data = MockProtocol.json(row)
        let page = try JSONDecoder().decode(HostPage.self, from: data)
        XCTAssertTrue(try XCTUnwrap(page.snapshot).nodes.isEmpty)
        let workspace = try page.projection(data).applying(to: Workspace())
        XCTAssertEqual(workspace.nodes.count, 1)
        XCTAssertTrue(workspace.listedDevices.isEmpty)
    }

    @MainActor func testHostErrorMessages() throws {
        let preferences = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        preferences.language = .zh
        XCTAssertEqual(preferences.cliHint("CLI_NOT_FOUND"), "智能体无法启动，请在设备上检查是否已启用。")
        XCTAssertEqual(preferences.message(SkiffError.http(413, "CLOUD_STORAGE_QUOTA_EXCEEDED")),
                       "存储空间不足，请腾出空间后重试。")
    }

    func testExecutionOnlyProbeCannotConfigureChat() throws {
        let examples = try HostVectors.http()
        var device = try XCTUnwrap(examples["node"]?["body"] as? [String:Any])
        var probes = try XCTUnwrap(device["agent_probes"] as? [[String:Any]])
        var agents = try XCTUnwrap(device["agents"] as? [[String:Any]])
        for engine in ["agy", "codex", "claude", "gemini"] {
            probes[0]["engine"] = engine
            agents[0]["engine"] = engine
            device["agents"] = agents
            for supported in [true, false] {
                probes[0]["supports_chat"] = supported
                device["agent_probes"] = probes
                let node = try JSONDecoder().decode(HostDevice.self, from: MockProtocol.json(device))
                XCTAssertEqual(node.chatProbes.map(\.engine), supported ? [engine] : [])
                XCTAssertEqual(node.agents?.first?.engine, engine)
            }
        }
    }

    func testPaiHostRejectionWithoutAccepted() async throws {
        for code in ["HOST_AGENT_UNAVAILABLE", "PAI_HOST_OFFLINE"] {
            try await exerciseRemoteHost(firstStatus: 409, rejection: code)
        }
    }

    func testRemoteHostSessionAndCreation() async throws {
        try await exerciseRemoteHost(firstStatus: 200)
    }

    func testMissingReceiptReusesKeyOnExplicitRetry() async throws {
        try await exerciseRemoteHost(firstStatus: 503)
    }

    func testCreationReceiptAndSession() async throws {
        try await exerciseRemoteHost(firstStatus: 201)
    }

    func testPaiSetupRecoveryAndAccountBoundary() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                           transport: MockProtocol.session(), storage: storage)
        let hosts = try XCTUnwrap(app.hosts)
        hosts.reset(Sample.account)
        _ = hosts.receive(.ready, from: Sample.account)
        func apply(_ status: String) async throws {
            var page = Sample.page()
            var bots = try XCTUnwrap(page["bots"] as? [[String: Any]])
            bots[0]["setup_status"] = status
            page["bots"] = bots
            app.workspace = try await Sample.install(page, on: hosts)
            app.resolvePaiSetup()
        }
        try await apply("initializing")
        XCTAssertNil(app.navigationRequest)
        hosts.pendingPai = Sample.bot
        hosts.disconnect()
        app.resolvePaiSetup()
        XCTAssertNil(app.navigationRequest)
        XCTAssertEqual(hosts.pendingPai, Sample.bot)
        _ = hosts.receive(.ready, from: Sample.account)
        try await apply("ready")
        XCTAssertEqual(app.navigationRequest?.id, Sample.bot)
        app.navigationRequest = nil
        try await apply("ready")
        XCTAssertNil(app.navigationRequest)
        hosts.pendingPai = Sample.bot
        hosts.reset(.init(origin: Gateway.local, userID: "different", authEpoch: UUID()))
        XCTAssertNil(hosts.pendingPai)
        XCTAssertNil(hosts.current)
    }

    func testFailedSetupRetriesOnlyExistingPaiAndDeletesLast() async throws {
        try await exerciseRemoteHost(firstStatus: 201, failedSetup: true)
    }

    private func exerciseRemoteHost(firstStatus: Int, rejection: String? = nil, failedSetup: Bool = false) async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local))
        let state = AppState(preferences: prefs, gateway: try Gateway(Gateway.local), store: store,
                             transport: MockProtocol.session(), notificationTransport: HostStream.session(), storage: storage)
        let hosts = try XCTUnwrap(state.hosts)
        let examples = try HostVectors.http()
        let lock = NSLock()
        var stage = "first", sent = 0, memoryReads = 0, edits = 0, keys = [String]()
        var setup = failedSetup ? "failed" : "ready", retries = 0, deletes = 0
        var offline = false, allowed = true, attempts = 0, lookups = [String]()
        let sid = String(repeating: "c", count: 32)
        let uid = String(repeating: "a", count: 32)
        defer {
            state.resetWorkspace()
            MockProtocol.respond = nil
        }
        MockProtocol.respond = { request in
            try lock.withLock {
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
                let path = try XCTUnwrap(request.url?.path)
                XCTAssertFalse(path.contains("/cloud/") || path.contains("token-usage") || path.contains("chat-resources"))
                XCTAssertFalse(request.url?.query?.contains("cloud_setup") == true)
                switch path {
                case "/api/me": return (200, MockProtocol.json(["subject":"fixture","user_id":uid]))
                case "/api/v1/nodes/register-device": return (200, Data())
                case "/api/v1/transfers": return (200, MockProtocol.json([]))
                case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams":[]]))
                case "/api/v1/workspace", "/api/v1/workspace/delta":
                    var result = try XCTUnwrap(examples[stage]?["body"] as? [String:Any])
                    if stage == "first" {
                        var nodes = try XCTUnwrap(result["nodes"] as? [[String:Any]])
                        nodes[0]["owned"] = true
                        nodes[0]["host_protocol"] = 1
                        nodes[0]["capabilities"] = ["chat":true]
                        nodes[0]["ready_for_bots"] = true
                        nodes[0]["has_configured_agent"] = true
                        result["nodes"] = nodes
                    }
                    if stage == "complete" {
                        var rows = try XCTUnwrap(result["bots"] as? [[String:Any]])
                        rows[0]["setup_status"] = setup
                        result["bots"] = rows
                        if offline {
                            var nodes = try XCTUnwrap(result["nodes"] as? [[String:Any]])
                            var grants = try XCTUnwrap(nodes[0]["capabilities"] as? [String:Any])
                            grants["chat"] = allowed
                            nodes[0]["capabilities"] = grants
                            nodes[0]["online"] = false
                            nodes[0]["host_ready"] = false
                            result["nodes"] = nodes
                            var setup = try XCTUnwrap(result["onboarding"] as? [String:Any])
                            setup["ready_host_node_ids"] = [String]()
                            result["onboarding"] = setup
                            var bots = try XCTUnwrap(result["bots"] as? [[String:Any]])
                            bots[0]["online"] = false
                            bots[0]["host_online"] = false
                            bots[0]["availability"] = "host_offline"
                            bots[0]["effective_chat"] = NSNull()
                            result["bots"] = bots
                        }
                        var chat = Conversation(id: sid, botID: Sample.bot)
                        chat.is_main = true
                        chat.user_id = uid
                        result["sessions"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode([chat]))
                    }
                    return (200, MockProtocol.json(result))
                case "/api/v1/bots":
                    XCTAssertEqual(request.httpMethod, "POST")
                    sent += 1
                    XCTAssertEqual(request.value(forHTTPHeaderField: "Cache-Control"), "no-store")
                    let fields = try JSONDecoder().decode([String:String].self, from: body(request))
                    XCTAssertEqual(Set(fields.keys), ["name", "purpose", "host_node_id", "idempotency_key"])
                    keys.append(try XCTUnwrap(fields["idempotency_key"]))
                    if let rejection { return (409, MockProtocol.json(["code": rejection])) }
                    if firstStatus == 503 && sent == 1 { return (503, Data()) }
                    stage = "complete"
                    return (firstStatus == 201 ? 201 : 200, MockProtocol.json(["id": Sample.bot, "host_node_id": "desk-1",
                                                                             "setup_status": firstStatus == 201 ? setup : "initializing"]))
                case "/api/v1/bots/" + Sample.bot + "/retry-setup":
                    XCTAssertEqual(request.httpMethod, "POST")
                    XCTAssertTrue(body(request).isEmpty)
                    retries += 1
                    setup = "initializing"
                    return (204, Data())
                case "/api/v1/bots/" + Sample.bot + "/chat":
                    XCTAssertEqual(request.httpMethod, "POST")
                    attempts += 1
                    if offline { return (409, MockProtocol.json(["code":"PAI_HOST_OFFLINE","accepted":false])) }
                    return (502, Data())
                case "/api/v1/sessions/" + sid + "/messages":
                    XCTAssertEqual(request.httpMethod, "GET")
                    let url = try XCTUnwrap(request.url)
                    let params = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
                    XCTAssertEqual(params?.map(\.name), ["client_message_id"])
                    let key = try XCTUnwrap(params?.first?.value)
                    lookups.append(key)
                    let message = ["id":"u", "client_message_id":key, "role":"user", "content":"Weekly notes"]
                    return (200, MockProtocol.json(["items":[message], "has_more":false]))
                case "/api/v1/bots/" + Sample.bot + "/memory":
                    memoryReads += 1
                    return (200, MockProtocol.json(try XCTUnwrap(examples["memory"]?["body"])))
                case "/api/v1/bots/" + Sample.bot:
                    if request.httpMethod == "DELETE" {
                        XCTAssertNil(request.url?.query)
                        deletes += 1
                        if deletes == 1 { return (409, MockProtocol.json(["code": "ACTIVE_WORKERS_EXIST"])) }
                        stage = "first"
                        return (204, Data())
                    }
                    edits += 1
                    XCTAssertEqual(request.httpMethod, "PATCH")
                    XCTAssertEqual(request.value(forHTTPHeaderField: "X-Pai-Host-Epoch"),"1")
                    XCTAssertEqual(request.value(forHTTPHeaderField: "X-Pai-Host-Revision"),"r1")
                    return (200, MockProtocol.json(try XCTUnwrap(examples["choose_chat"]?["body"])))
                default: return (404, Data())
                }
            }
        }
        func waitFor(_ test: () -> Bool) async throws {
            let deadline = Date.now.addingTimeInterval(3)
            while !test(), Date.now < deadline { try await Task.sleep(for: .milliseconds(25)) }
            XCTAssertTrue(test())
        }
        await state.restore()
        try await waitFor { hosts.current?.onboarding.can_create_first == true && state.syncTask == nil }
        let draft = PaiDraft()
        draft.name = "小禾"
        draft.purpose = "Review"
        do {
            try await state.createPai(draft, target: "desk-1")
            XCTAssertNil(rejection)
        } catch {
            XCTAssertNil(hosts.submission)
            XCTAssertNil(state.navigationRequest)
            XCTAssertEqual(lock.withLock { sent }, 1)
            if rejection != nil { return }
            XCTAssertEqual(firstStatus, 503)
            try await state.createPai(draft, target: "desk-1")
            XCTAssertEqual(lock.withLock { Set(keys).count }, 1)
        }
        if failedSetup {
            try await waitFor { hosts.current?.bots[Sample.bot]?.setup_status == "failed" }
            XCTAssertNil(state.navigationRequest)
            XCTAssertFalse(hosts.canChat(Sample.bot))
            await state.retryPai(Sample.bot)
            try await waitFor { hosts.current?.bots[Sample.bot]?.setup_status == "initializing" }
            XCTAssertNil(state.navigationRequest)
            XCTAssertFalse(hosts.canChat(Sample.bot))
            XCTAssertEqual(lock.withLock { retries }, 1)
            lock.withLock { setup = "ready" }
            try await state.refreshHosts()
        }
        try await waitFor { state.navigationRequest?.conversation == sid }
        XCTAssertEqual(lock.withLock { sent }, firstStatus == 503 ? 2 : 1)
        state.navigationRequest = nil
        state.resolvePaiSetup()
        XCTAssertNil(state.navigationRequest)
        XCTAssertEqual(lock.withLock { memoryReads }, 0)
        XCTAssertEqual(state.workspace.bots.first?.name, "小禾")
        if failedSetup {
            let bot = try XCTUnwrap(state.workspace.bots.first)
            let rejected = await state.deleteBot(bot)
            XCTAssertFalse(rejected)
            XCTAssertEqual(state.workspace.bots.first?.id, bot.id)
            let deleted = await state.deleteBot(bot)
            XCTAssertTrue(deleted)
            try await waitFor { hosts.current?.bots.isEmpty == true }
            XCTAssertTrue(state.workspace.bots.isEmpty)
            XCTAssertTrue(state.conversations.isEmpty)
            XCTAssertNil(state.navigationRequest)
            XCTAssertEqual(lock.withLock { deletes }, 2)
            return
        }
        if firstStatus == 201 {
            let bot = try XCTUnwrap(state.workspace.bots.first)
            lock.withLock { offline = true }
            try await state.refreshHosts()
            try await waitFor { hosts.current?.bots[bot.id]?.host_online == false }
            let send = try XCTUnwrap(state.beginSend(bot: bot, conversation: sid, message: "Weekly notes", dispatch: false, agent: nil))
            let accepted = await state.deliver(send)
            XCTAssertFalse(accepted)
            XCTAssertEqual(state.localSends.first?.failure, .hostOffline)
            state.setDraftText("Keep me", sessionID: sid)
            lock.withLock { allowed = false }
            try await state.refreshHosts()
            try await waitFor { hosts.current != nil && !hosts.canChat(bot.id) }
            XCTAssertNil(state.beginSend(bot: bot, conversation: sid, message: "Keep me", dispatch: false, agent: nil))
            let denied = await state.retrySend(send.id)
            XCTAssertFalse(denied)
            lock.withLock { offline = false }
            try await state.refreshHosts()
            try await waitFor { hosts.canChat(bot.id) }
            XCTAssertEqual(lock.withLock { attempts }, 1)
            let delivered = await state.retrySend(send.id)
            XCTAssertTrue(delivered)
            XCTAssertEqual(lock.withLock { attempts }, 2)
            XCTAssertEqual(lock.withLock { lookups }, [send.id])
            XCTAssertEqual(state.draftText(for: sid), "Keep me")
            XCTAssertTrue(state.localSends.isEmpty)
            return
        }
        guard firstStatus == 200 else { return }
        XCTAssertTrue(hosts.canChat(Sample.bot))
        let scope = try XCTUnwrap(hosts.memoryScope(botID: Sample.bot))
        let content = try await hosts.readMemory(scope, using: state.readHostMemory)
        XCTAssertTrue(content.contains("周报"))
        let choice = HostChoice(engine: "codex", model: "model-a", thinking: "low")
        let configuration = try XCTUnwrap(hosts.configuration(Sample.bot))
        XCTAssertFalse(HostChoice(engine: "codex", model: "missing").valid(in: try XCTUnwrap(hosts.current?.nodes["desk-1"])))
        try await state.saveHostChoice(choice, scope: configuration)
        try await waitFor { hosts.current != nil }
        XCTAssertEqual(lock.withLock { edits }, 1)
        state.setDraftText("Unsent fixture", sessionID: sid)
        let beforeEvent = try XCTUnwrap(hosts.memoryScope(botID: Sample.bot))
        HostStream.send("id: 7\nevent: node.updated\ndata: {\"event_id\":\"7\",\"type\":\"node.updated\",\"user_id\":\"\(uid)\",\"resource_type\":\"node\",\"resource_id\":\"desk-1\",\"occurred_at\":\"2026-12-22T03:00:00Z\",\"payload\":{}}\n\n")
        try await waitFor {
            guard let next = hosts.memoryScope(botID: Sample.bot) else { return false }
            return next != beforeEvent
        }
        let beforeDisconnect = try XCTUnwrap(hosts.memoryScope(botID: Sample.bot))
        HostStream.finish()
        try await waitFor { hosts.current == nil }
        XCTAssertFalse(hosts.canChat(Sample.bot))
        XCTAssertNil(hosts.memoryScope(botID: Sample.bot))
        try await waitFor { hosts.current != nil }
        XCTAssertNotEqual(hosts.memoryScope(botID: Sample.bot), beforeDisconnect)
        XCTAssertEqual(state.draftText(for: sid), "Unsent fixture")
        do {
            try await state.saveHostChoice(choice, scope: configuration)
            XCTFail("A stale catalog must not submit another PATCH")
        } catch { XCTAssertEqual(lock.withLock { edits }, 1) }
        await state.setSceneActive(false)
        XCTAssertNil(hosts.current)
        XCTAssertEqual(state.conversations.first?.id, sid)
        state.resetWorkspace()
        XCTAssertNil(hosts.account)
        XCTAssertNil(hosts.memoryScope(botID: Sample.bot))
        XCTAssertEqual(state.draftText(for: sid), "")
    }
}

extension HostExample {
    static func acquisition(created: Bool, grant: HostSlot? = nil, acquired: Bool = true, owned: Bool = true) -> [String: Any] {
        var page = page(created: created)
        var setup = page["onboarding"] as! [String: Any]
        setup["extensions"] = ["host_acquisition": grant == .acquire, "node.list.banner": grant == .nodeListBanner]
        if acquired {
            let first = Self.page(node: "other", kind: "cloud", created: false)
            let second = Self.page(node: "studio-2", kind: "cloud", created: false)
            var device = (second["nodes"] as! [[String: Any]])[0]
            device["name"] = "Studio Two"
            device["owned"] = owned
            page["nodes"] = (page["nodes"] as! [[String: Any]]) + (first["nodes"] as! [[String: Any]]) + [device]
            setup["configured_host_node_ids"] = ["desk", "other", "studio-2"]
            setup["ready_host_node_ids"] = ["desk", "other", "studio-2"]
        }
        page["onboarding"] = setup
        return page
    }

    @MainActor static func install(_ value: [String: Any], on hosts: HostWorkspace) async throws -> Workspace {
        let data = MockProtocol.json(value)
        try await hosts.refresh { _ in data }
        let page = try JSONDecoder().decode(HostPage.self, from: data)
        let base = Workspace(account: Account(subject: "fixture", user_id: account.userID))
        let workspace = try page.projection(data).applying(to: base)
        hosts.reconcileAcquisition(in: workspace)
        return workspace
    }
}

extension HostWorkspaceTests {
    func testAcquisitionUsesFreshOnboardingEvenIfExtensionDisappearsFirst() async throws {
        for slot in [HostSlot.acquire, .nodeListBanner] {
            for created in [true, false] {
                let hosts = Sample.connected()
                var captured: HostExtensions.Context?
                var reads = 0
                let entries = HostExtensions(workspace: hosts, registered: [slot: {
                    captured = $0
                    return AnyView(Text("Fixture"))
                }], refresh: { reads += 1 })
                _ = try await Sample.install(Sample.acquisition(created: created, grant: slot, acquired: false), on: hosts)
                XCTAssertNil(HostExtensions(workspace: hosts).view(slot))
                XCTAssertNotNil(entries.view(slot))
                let action = try XCTUnwrap(captured).onHostAcquired
                let value = Sample.acquisition(created: created)
                let before = try await Sample.install(value, on: hosts)
                XCTAssertNil(entries.view(slot))
                for invalid in ["", "  ", "a/b", "browser-1", String(repeating: "x", count: 65)] { action(invalid) }
                XCTAssertEqual(reads, 0)
                action("studio-2")
                action("studio-2")
                XCTAssertEqual(reads, 1)
                XCTAssertNil(hosts.takeArrival(in: before), "The callback is not a read receipt")
                let fresh = try await Sample.install(value, on: hosts)
                XCTAssertEqual(hosts.takeArrival(in: fresh), created ? .detail("studio-2") : .workspace)
                XCTAssertNil(hosts.takeArrival(in: fresh))
                XCTAssertEqual(hosts.current?.onboarding.setup_host_node_id, "desk")
                action("studio-2")
                XCTAssertEqual(reads, 1)
            }
        }
    }

    func testAcquisitionInvalidationAndInFlightRefresh() async throws {
        let hosts = Sample.connected()
        var captured: HostExtensions.Context?
        var reads = 0
        let entries = HostExtensions(workspace: hosts, registered: [.nodeListBanner: {
            captured = $0
            return AnyView(Text("Fixture"))
        }], refresh: { reads += 1 })
        let initial = Sample.acquisition(created: true, grant: .nodeListBanner, acquired: false)
        let latest = Sample.acquisition(created: true)
        func entry() async throws -> @MainActor (String) -> Void {
            _ = try await Sample.install(initial, on: hosts)
            XCTAssertNotNil(entries.view(.nodeListBanner))
            return try XCTUnwrap(captured).onHostAcquired
        }
        let abandoned = try await entry()
        hosts.cancelAcquisition()
        abandoned("studio-2")
        XCTAssertEqual(reads, 0)
        let cancel = try await entry()
        cancel("studio-2")
        hosts.cancelAcquisition()
        _ = try await Sample.install(latest, on: hosts)
        XCTAssertNil(hosts.arrival)
        let denied = try await entry()
        denied("studio-2")
        _ = try await Sample.install(Sample.acquisition(created: true, owned: false), on: hosts)
        XCTAssertFalse(hosts.waitingForAcquisition)
        _ = try await Sample.install(latest, on: hosts)
        XCTAssertNil(hosts.arrival)
        let lost = try await entry()
        lost("studio-2")
        _ = hosts.receive(try Sample.event("node.deleted", id: "studio-2"), from: Sample.account)
        _ = try await Sample.install(latest, on: hosts)
        XCTAssertNil(hosts.arrival)
        let old = try await entry()
        old("studio-2")
        let newLogin = HostWorkspace.AccountScope(origin: Sample.account.origin, userID: Sample.account.userID, authEpoch: UUID())
        hosts.reset(newLogin)
        _ = hosts.receive(.ready, from: newLogin)
        old("studio-2")
        _ = try await Sample.install(latest, on: hosts)
        XCTAssertNil(hosts.arrival)
        XCTAssertEqual(reads, 4)
        let action = try await entry()
        try await hosts.refresh(forceNodes: true) { path in
            XCTAssertTrue(path.contains("domains=onboarding,nodes,bots"))
            action("studio-2")
            return MockProtocol.json(initial)
        }
        XCTAssertNil(hosts.arrival)
        XCTAssertTrue(hosts.waitingForAcquisition)
        XCTAssertEqual(reads, 4, "An in-flight projection handles the callback")
        let target = try await Sample.install(latest, on: hosts)
        hosts.disconnect()
        XCTAssertNil(hosts.takeArrival(in: target))
        _ = hosts.receive(.ready, from: newLogin)
        let fresh = try await Sample.install(latest, on: hosts)
        XCTAssertEqual(hosts.takeArrival(in: fresh), .detail("studio-2"))
    }
}

extension HostWorkspaceTests {
    func testAcquisitionRefreshesOnceThenWaitsForSSE() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local))
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                           store: store, transport: MockProtocol.session(), notificationTransport: HostStream.session(), storage: storage)
        let hosts = try XCTUnwrap(app.hosts)
        let lock = NSLock()
        var synced = false, reads = 0, status = 200
        defer { app.resetWorkspace(); MockProtocol.respond = nil }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            let url = try XCTUnwrap(request.url)
            if url.path == "/api/v1/nodes/register-device" { return (200, Data()) }
            XCTAssertEqual(request.httpMethod, "GET")
            switch url.path {
            case "/api/me": return (200, MockProtocol.json(["subject":"fixture","user_id":"owner"]))
            case "/api/v1/transfers": return (200, MockProtocol.json([]))
            case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams":[]]))
            case "/api/v1/workspace", "/api/v1/workspace/delta":
                if url.path.hasSuffix("delta") { XCTAssertTrue(url.query?.contains("onboarding,nodes,bots") == true) }
                XCTAssertFalse(url.query?.contains("projects") == true)
                let (available, code) = lock.withLock { reads += 1; return (synced, status) }
                if code != 200 { return (code, Data()) }
                return (200, MockProtocol.json(Sample.acquisition(created: true, grant: available ? nil : .nodeListBanner,
                                                                 acquired: available)))
            default: XCTFail("Unexpected request: " + url.path); return (404, Data())
            }
        }
        func waitFor(_ condition: () -> Bool) async throws {
            for _ in 0..<120 where !condition() { try await Task.sleep(for: .milliseconds(25)) }
            XCTAssertTrue(condition())
        }
        await app.restore()
        try await waitFor { app.notificationReady && hosts.current != nil && app.syncTask == nil }
        var context: HostExtensions.Context?
        app.hostExtensions = app.makeHostExtensions([.nodeListBanner: { context = $0; return AnyView(Text("Fixture")) }])
        XCTAssertNotNil(app.hostExtensions.view(.nodeListBanner))
        let callback = try XCTUnwrap(context).onHostAcquired
        let before = lock.withLock { reads }
        callback("studio-2")
        callback("studio-2")
        try await waitFor { app.syncTask == nil }
        XCTAssertEqual(lock.withLock { reads }, before + 1)
        XCTAssertTrue(hosts.waitingForAcquisition)
        XCTAssertNil(hosts.arrival)
        lock.withLock { synced = true }
        HostStream.send("id: 7\nevent: node.updated\ndata: {\"event_id\":\"7\",\"type\":\"node.updated\",\"user_id\":\"owner\",\"resource_type\":\"node\",\"resource_id\":\"studio-2\",\"occurred_at\":\"2026-12-22T03:00:00Z\",\"payload\":{}}\n\n")
        try await waitFor { hosts.arrival != nil && app.syncTask == nil }
        XCTAssertNil(app.hostExtensions.view(.nodeListBanner))
        XCTAssertEqual(hosts.takeArrival(in: app.workspace), .detail("studio-2"))
        XCTAssertEqual(lock.withLock { reads }, before + 2)
        callback("studio-2")
        XCTAssertNil(app.syncTask)
        XCTAssertNil(hosts.arrival)

        let total = lock.withLock { status = 400; return reads }
        app.requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
        try await waitFor { app.syncTask == nil }
        XCTAssertEqual(lock.withLock { reads }, total + 1)
        XCTAssertNil(hosts.current)
        XCTAssertTrue(hosts.readFailed)
        XCTAssertEqual(hosts.baseline?.onboarding.stage, .complete)
        lock.withLock { status = 503 }
        app.requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
        try await waitFor { lock.withLock { reads == total + 2 } }
        lock.withLock { status = 200 }
        try await waitFor { app.syncTask == nil }
        XCTAssertEqual(lock.withLock { reads }, total + 3)
        XCTAssertNotNil(hosts.current)
        XCTAssertFalse(hosts.readFailed)
    }
}

@MainActor final class ModelSettingsTests: XCTestCase {
    private let pai = ModelTarget.pai(HostExample.bot)

    private func page(_ online: Bool = true, revision: String = "r", epoch: Int = 1, empty: Bool = false) -> Data {
        var page = HostExample.page(epoch: epoch, revision: revision, online: online)
        var host = (page["nodes"] as! [[String: Any]])[0]
        var bot = (page["bots"] as! [[String: Any]])[0]
        func item(_ engine: String, _ model: String, _ chat: Bool, _ worker: Bool, _ thinking: [String], _ speed: [String]) -> [String: Any] {
            ["engine": engine, "provider": "one", "provider_label": "One", "model": model, "model_label": model,
             "supports_chat": chat, "supports_worker": worker, "thinking_levels": thinking, "speed_levels": speed]
        }
        host["model_catalog"] = empty ? [] : [
            item("codex", "same", true, false, ["high"], ["fast"]),
            item("pi-agent", "same", true, true, [], []),
            item("pi-agent", "speed", false, true, [], ["fast"]),
            item("pi-agent", "think", true, false, ["max"], [])
        ]
        host["default_chat_model"] = ["provider":"one", "model":"same", "engine":"codex", "thinking":"high", "speed":"fast"]
        host["default_worker_model"] = ["provider":"one", "model":"speed", "engine":"pi-agent", "speed":"fast"]
        bot["chat_model"] = ["provider":"one", "model":"retired", "engine":"pi-agent"]
        page["nodes"] = [host]
        page["bots"] = [bot]
        return MockProtocol.json(page)
    }

    func testSourceSummary() async throws {
        let hosts = HostExample.connected()
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        p.language = .zh
        func load(_ kind: String, label: String = "飞天橙子", saved: ModelSelection? = nil) async throws -> ModelContext {
            var page = HostExample.page(kind: kind)
            var host = try XCTUnwrap((page["nodes"] as? [[String: Any]])?.first)
            func option(_ agent: String, _ provider: String, _ name: String, _ model: String) -> [String: Any] {
                var row: [String: Any] = ["provider": provider, "provider_label": name, "model": model, "model_label": "",
                    "thinking_levels": ["high"], "speed_levels": ["standard", "fast"], "supports_chat": true, "supports_worker": true]
                row[kind == "cloud" ? "agent" : "engine"] = agent
                return row
            }
            let sol = option("codex", "custom", label, "gpt-6.3-sol")
            let pi = option("pi-agent", "openai", "OpenAI", "gpt-6.3-astra")
            host["model_catalog"] = kind == "cloud" ? [pi] : [
                option("pi-agent", "custom", "other", "gpt-6.3-sol"),
                option("codex", "alternate", "another", "gpt-6.3-sol"),
                option("codex", "openai", "OpenAI", "gpt-6.3-astra"), sol, pi]
            var chat = kind == "cloud" ? pi : sol
            chat["thinking"] = "high"
            chat["speed"] = "fast"
            host["default_chat_model"] = chat
            host["default_worker_model"] = pi.merging(["thinking": "high", "speed": "standard"]) { _, new in new }
            page["nodes"] = [host]
            if let saved {
                var bot = try XCTUnwrap((page["bots"] as? [[String: Any]])?.first)
                bot["chat_model"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(saved))
                page["bots"] = [bot]
            }
            try await hosts.refresh { _ in MockProtocol.json(page) }
            return try XCTUnwrap(hosts.modelContext("desk", pai))
        }
        func summary(_ context: ModelContext) throws -> String {
            let value = try XCTUnwrap(context.initial)
            return value.summary(context.option(value), p, showSource: context.ambiguous)
        }
        let desktop = try await load("desktop")
        XCTAssertEqual(try summary(desktop), "Codex · gpt-6.3-sol · 飞天橙子 · 高 · 快速")
        XCTAssertEqual(try summary(XCTUnwrap(hosts.modelContext("desk", .worker))), "Pi · gpt-6.3-astra · 高")
        let same = try XCTUnwrap(desktop.options).filter { $0.providerName == "OpenAI" }
        XCTAssertEqual(Set(same.map(\.source)).count, 2)
        var writes: [ModelSelection] = []
        hosts.modelWriter = { _ in { writes.append(try XCTUnwrap($0)) } }
        var current = desktop
        for item in same {
            var value = item.value
            value.thinking = "high"
            value.speed = "standard"
            try await hosts.saveModel(value, in: current)
            XCTAssertEqual(writes.last, value)
            current = try await load("desktop", saved: writes.last)
            XCTAssertEqual(current.initial, value)
            XCTAssertEqual(try summary(current), (item.engine == "codex" ? "Codex" : "Pi") + " · gpt-6.3-astra · 高")
        }
        let renamed = try await load("desktop", label: "新名字")
        XCTAssertEqual(try summary(renamed), "Codex · gpt-6.3-sol · 新名字 · 高 · 快速")
        XCTAssertNil(hosts.revalidated(desktop))
        let server = try await load("server", label: "custom")
        XCTAssertEqual(try summary(server), "Codex · gpt-6.3-sol · custom · 高 · 快速")
        let cloud = try await load("cloud")
        XCTAssertNil(cloud.initial)
        XCTAssertNil(hosts.modelContext("desk", .chat))
        XCTAssertNotNil(hosts.modelContext("desk", .worker))
        XCTAssertNotEqual(hosts.current?.nodes["desk"]?.capabilities?.configure_chat, true)
        let explicit = try await load("cloud", saved: .init(provider: "openai", model: "gpt-6.3-astra", thinking: "high", speed: "fast"))
        XCTAssertEqual(explicit.option(explicit.initial)?.agentID, "pi-agent")
        XCTAssertEqual(try summary(explicit), "Pi · gpt-6.3-astra · 高 · 快速")
        XCTAssertNil(try XCTUnwrap(explicit.initial).engine)
        XCTAssertNil(hosts.revalidated(server))
        p.language = .en
        let noLevels = ModelOption(provider: "custom", provider_label: " ", model: "test", model_label: "Demo",
                                   thinking_levels: [], speed_levels: [], supports_chat: true, supports_worker: false, engine: nil)
        XCTAssertEqual(noLevels.value.summary(noLevels, p), "Demo")
        XCTAssertEqual(noLevels.value.summary(nil, p), "test")
        let unlabeled: [String: Any] = ["provider": "openai", "model": "gpt-5.4", "thinking_levels": [],
                                        "speed_levels": ["standard"], "supports_chat": true, "supports_worker": true]
        let item = try JSONDecoder().decode(ModelOption.self, from: MockProtocol.json(unlabeled))
        XCTAssertEqual(item.value.summary(item, p), "gpt-5.4")
        var stale = item.value
        stale.speed = "fast"
        XCTAssertEqual(stale.summary(item, p), "gpt-5.4")
        XCTAssertFalse(stale.showsFastIcon(in: item.speed_levels))
        var page = HostExample.page()
        var host = try XCTUnwrap((page["nodes"] as? [[String: Any]])?.first)
        var bot = try XCTUnwrap((page["bots"] as? [[String: Any]])?.first)
        let retired = ["engine":"codex", "provider":"old", "model":"retired"]
        host["model_catalog"] = []
        host["default_chat_model"] = retired
        host["default_worker_model"] = retired
        bot["chat_model"] = retired
        page["bots"] = [bot]
        page["nodes"] = [host]
        try await hosts.refresh { _ in MockProtocol.json(page) }
        for target in [ModelTarget.chat, .worker, pai] {
            let context = try XCTUnwrap(hosts.modelContext("desk", target))
            XCTAssertEqual(context.initial?.model, "retired")
            XCTAssertTrue(context.unavailable)
            XCTAssertFalse(context.accepts(context.initial))
        }
        let effective: [String: Any] = ["engine":"codex", "provider":"custom", "provider_label":"Orange",
            "model":"gpt-6.3-sol", "model_label":"Sol", "thinking":"high", "speed":"fast", "inherited":true]
        host["effective_chat_model"] = effective
        bot["chat_model"] = NSNull()
        page["bots"] = [bot]
        page["nodes"] = [host]
        try await hosts.refresh { _ in MockProtocol.json(page) }
        for target in [ModelTarget.chat, pai] {
            let context = try XCTUnwrap(hosts.modelContext("desk", target))
            XCTAssertEqual(context.initial?.speed, "fast")
            XCTAssertEqual(context.labels?.provider_label, "Orange")
        }
        bot["effective_chat_model"] = effective.merging(["model_label":"Override"]) { _, new in new }
        page["bots"] = [bot]
        try await hosts.refresh { _ in MockProtocol.json(page) }
        let override = try XCTUnwrap(hosts.modelContext("desk", pai))
        XCTAssertEqual(override.initial?.model, "gpt-6.3-sol")
        XCTAssertEqual(override.labels?.model_label, "Override")
    }

    func testPermissionSelection() throws {
        let data = Data(#"{"provider":"one","model":"m","thinking_levels":[],"supports_chat":false,"supports_worker":true,"permissions":[{"key":"custom","label":"甲","label_en":"A","default":true}]}"#.utf8)
        let item = try JSONDecoder().decode(ModelOption.self, from: data)
        var choice = item.initial
        choice.permission = "unknown"
        XCTAssertFalse(item.accepts(choice))
        choice.permission = item.permissions?.first?.key
        XCTAssertEqual(choice.permission, "custom")
        XCTAssertTrue(item.accepts(choice))
        XCTAssertEqual(try JSONDecoder().decode(ModelSelection.self, from: JSONEncoder().encode(choice)), choice)
    }

    func testEffectiveModelLabels() throws {
        let p = Preferences(defaults: SkiffStorage(mode: .isolatedFresh).defaults)
        p.language = .zh
        var wire: [String: Any] = ["provider":"channel-7", "model":"gpt-6.3-sol", "engine":"codex", "inherited": true,
            "provider_label": "飞天橙子", "model_label":"Sol", "thinking":"high", "reasoning":"low", "reasoning_effort":"medium", "speed":"fast"]
        func decode() throws -> EffectiveModel { try JSONDecoder().decode(EffectiveModel.self, from: MockProtocol.json(wire)) }
        XCTAssertEqual(try decode().label(p), "Codex · Sol · 快速")
        wire["speed"] = "priority"
        let legacy = try JSONDecoder().decode(ModelSelection.self, from: MockProtocol.json(wire))
        XCTAssertEqual(try decode().selection, legacy)
        let catalog = wire.merging(["thinking_levels": ["high"], "speed_levels": ["priority"],
                                    "supports_chat": true, "supports_worker": true]) { _, new in new }
        let item = try JSONDecoder().decode(ModelOption.self, from: MockProtocol.json(catalog))
        XCTAssertEqual(item.speed_levels, ["standard", "fast"])
        XCTAssertEqual(item.initial.speed, "standard")
        XCTAssertTrue(item.accepts(legacy))
        let saved = try JSONSerialization.jsonObject(with: JSONEncoder().encode(legacy)) as? [String: String]
        XCTAssertEqual(saved?["speed"], "fast")
        wire["thinking"] = nil
        XCTAssertEqual(try decode().selection.thinking, "low")
        wire["reasoning"] = nil
        XCTAssertEqual(try decode().selection.thinking, "medium")
        wire["provider_label"] = nil
        wire["model_label"] = nil
        XCTAssertEqual(try decode().label(p), "Codex · gpt-6.3-sol · 快速")
    }

    func testModelRegistration() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        let state = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                             store: store, transport: MockProtocol.session(), storage: storage)
        try store.write(.init(token: "test", email: "", expiresAt: .distantFuture, origin: Gateway.local))
        state.session = try await state.auth.restore()
        let hosts = try XCTUnwrap(state.hosts)
        hosts.reset(HostExample.account)
        _ = hosts.receive(.ready, from: HostExample.account)
        var snapshot = HostExample.page()
        var host = try XCTUnwrap((snapshot["nodes"] as? [[String: Any]])?.first)
        let entry: [String: Any] = ["engine": "codex", "provider":"channel-7", "provider_label":"Orange", "model":"gpt-6.3-sol",
            "model_label":"Sol", "supports_chat":true, "supports_worker":true, "thinking_levels":["high"], "speed_levels":["standard","fast"]]
        host["model_catalog"] = [entry.merging(["custom_provider":true]) { _,new in new },
                                 entry.merging(["custom_provider":true, "model":"other"]) { _,new in new },
                                 entry.merging(["provider":"builtin", "custom_provider":false]) { _,new in new },
                                 entry.merging(["provider":"openai"]) { _,new in new }]
        for flags in [["configure_agents":true], ["register_models":true],
                      ["configure_agents":false, "register_models":true], ["configure_agents":true, "register_models":false]] {
            host["capabilities"] = flags
            snapshot["nodes"] = [host]
            state.workspace = try await HostExample.install(snapshot, on: hosts)
            XCTAssertNil(state.registrationContext(try XCTUnwrap(hosts.current?.nodes["desk"])))
        }
        host["capabilities"] = ["configure_agents":true, "register_models":true]
        func defaultsHeight(_ kind: String) async throws -> CGFloat {
            host["device_type"] = kind
            snapshot["nodes"] = [host]
            state.workspace = try await HostExample.install(snapshot, on: hosts)
            let device = try XCTUnwrap(hosts.current?.nodes["desk"])
            XCTAssertNotNil(state.registrationContext(device))
            let panel = DeviceModelDefaults(host: device).environmentObject(state).environmentObject(state.preferences)
            let view = UIHostingController(rootView: panel)
            let size = view.sizeThatFits(in: CGSize(width: 360, height: 500))
            let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
            let window = UIWindow(windowScene: scene)
            window.rootViewController = view
            window.frame = CGRect(x: 0, y: 0, width: size.width, height: size.height + 140)
            window.isHidden = false
            defer { window.isHidden = true }
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let shot = XCTAttachment(image: image)
            shot.name = kind + "-model-defaults"
            shot.lifetime = .keepAlways
            add(shot)
            return size.height
        }
        let serverHeight = try await defaultsHeight("server")
        let desktopHeight = try await defaultsHeight("desktop")
        XCTAssertGreaterThan(serverHeight, 80)
        XCTAssertEqual(desktopHeight - serverHeight, 44, accuracy: 1)
        // Keep the refresh queued so it cannot race with the PUT transport assertion.
        state.scene.active = false
        let original = try XCTUnwrap(hosts.current?.nodes["desk"])
        let item = try XCTUnwrap(original.model_catalog?.first)
        let value = ModelSelection(provider: "channel-7", model: "gpt-6.3-sol", thinking: "high", speed: "fast", engine: "codex")
        let name = "飞天橙子"
        let context = try XCTUnwrap(state.registrationContext(original))
        let unknown = ModelSelection(provider:"channel-8", model:"second", engine:"codex")
        XCTAssertEqual(context.fields(unknown, name: name), ["engine":"codex", "provider":"channel-8", "provider_name":name, "model":"second"])
        func allows(_ provider: String, _ model: String) -> Bool {
            context.fields(ModelSelection(provider: provider, model: model, engine: "codex"), name: name) != nil
        }
        let limit = String(repeating: "a", count: 200)
        XCTAssertTrue(allows("_a@b+c:1", "_group/model@v1+fast"))
        XCTAssertTrue(allows(limit, limit))
        XCTAssertFalse(allows("a/b", "model"))
        for id in ["", ".a", "-a", "a..b", "/a", "C:/a", "a/../b", "a://b", "a b", "a\n", limit + "a"] {
            XCTAssertFalse(allows(id, "model"), id)
            XCTAssertFalse(allows("custom", id), id)
        }
        XCTAssertNotNil(context.fields(ModelSelection(provider:"channel-7", model:"other", thinking:"high", speed:"standard", engine:"codex"), name:name))
        XCTAssertNil(context.fields(ModelSelection(provider:"builtin", model:"second", engine:"codex"), name:name))
        XCTAssertNil(context.fields(ModelSelection(provider:"openai", model:"second", engine:"codex"), name:name))
        XCTAssertNil(context.fields(ModelSelection(provider:"channel-8", model:"second", speed:"fast", engine:"codex"), name:name))
        XCTAssertNil(context.fields(ModelSelection(provider:"channel-8", model:"second", engine:"agy"), name:name))
        for language in [Language.zh, .en] {
            state.preferences.language = language
            let codes = ["HOST_MODEL_UNSUPPORTED", "HOST_MODEL_UNAVAILABLE", "HOST_FORBIDDEN", "HOST_NOT_FOUND", "HOST_MANAGED", "PAI_HOST_OFFLINE", "INVALID_INPUT", "private payload"]
            let messages = codes.map { ModelRegistration.message(.http(409, $0), state.preferences) }
            XCTAssertEqual(Set(messages).count, codes.count)
            for (message, code) in zip(messages, codes) { XCTAssertFalse(message.contains(code)) }
        }
        var requests = 0
        var code = 200
        var response = entry.merging(["custom_provider":true, "thinking":"high", "speed":"fast"]) { _,new in new }
        response["provider_label"] = name
        defer { MockProtocol.respond = nil }
        MockProtocol.respond = { request in
            requests += 1
            XCTAssertEqual(request.httpMethod, "PUT")
            XCTAssertEqual(request.url?.path, "/api/v1/nodes/desk/models")
            let body: Any
            if let data = request.httpBody { body = try JSONSerialization.jsonObject(with: data) }
            else {
                let stream = try XCTUnwrap(request.httpBodyStream)
                stream.open()
                defer { stream.close() }
                body = try JSONSerialization.jsonObject(with: stream)
            }
            XCTAssertEqual(body as? [String: String], ["engine": "codex", "provider":"channel-7", "provider_name":name,
                "model":"gpt-6.3-sol", "thinking":"high", "speed":"fast"])
            return (code, MockProtocol.json(response))
        }
        func reject(_ name: String, _ choice: ModelSelection) async {
            do {
                _ = try await state.registerModel(choice, name: name, in: context)
                XCTFail("Invalid registration")
            } catch {}
        }
        for invalid in ["", " ", "multi\nline", String(repeating: "a", count: 61)] { await reject(invalid, value) }
        await reject(name, item.value)
        XCTAssertEqual(requests, 0)
        code = 403
        await reject(name, value)
        code = 200
        response["engine"] = "pi-agent"
        await reject(name, value)
        response["engine"] = "codex"
        response["custom_provider"] = false
        await reject(name, value)
        response["custom_provider"] = true
        XCTAssertEqual(requests, 3)
        XCTAssertFalse(state.pendingNodes)
        let registered = try await state.registerModel(value, name: name, in: context)
        XCTAssertEqual(registered.provider_label, name)
        XCTAssertEqual(requests, 4)
        XCTAssertTrue(state.pendingNodes)
        XCTAssertNil(hosts.current?.nodes["desk"]?.default_chat_model)
        XCTAssertNil(hosts.current?.nodes["desk"]?.default_worker_model)
        host["capabilities"] = ["configure_agents":true, "register_models":false]
        snapshot["nodes"] = [host]
        state.workspace = try await HostExample.install(snapshot, on: hosts)
        await reject(name, value)
        hosts.reset(nil)
        await reject(name, value)
        XCTAssertEqual(requests, 4)
        XCTAssertNil(state.registrationContext(original))
    }

    func testServiceMarks() throws {
        let engine = ["codex", "claudecode", "geminicli", "antigravity", nil, "githubcopilot",
                      "cursor", "kimi", "pi", "opencode", "qwen"]
        XCTAssertEqual(AgentProbe.supportedEngines.map(ServiceMark.engine), engine)
        XCTAssertNil(ServiceMark.engine("custom"))
        for mark in Set((engine + ["chatgpt", "gemini", "grok", "claude", "minimax", "deepseek"]).compactMap({ $0 })) {
            let image = try XCTUnwrap(UIImage(named: "Model-\(mark)"), mark)
            XCTAssertNotEqual(image.renderingMode, .alwaysTemplate, mark)
        }
        XCTAssertEqual(ServiceMark.agentModel("gpt-5.4", engine: "agy").brand, "chatgpt")
        XCTAssertEqual(ServiceMark.agentModel("claude-opus-5-5", engine: "copilot").brand, "claude")
        XCTAssertNil(ServiceMark.agentModel("gpt-5.4", engine: "custom").brand)
        XCTAssertNil(ServiceMark.agentModel("gpt-5.4", engine: "pi-agent").brand)
        XCTAssertNil(ServiceMark.agentModel("gpt-5.4", engine: "gemini").brand)
    }

    func testModelBrand() {
        var custom = ModelOption(provider: "openai", provider_label: "Orange", model: "gpt-4o", model_label: "",
                                 thinking_levels: [], speed_levels: [], supports_chat: true, supports_worker: true, engine: "codex")
        XCTAssertEqual(custom.brand, "chatgpt")
        custom.custom_provider = true
        XCTAssertNil(custom.brand)
        for mark in ["chatgpt", "claude", "gemini", "deepseek", "qwen", "kimi", "minimax", "grok"] {
            XCTAssertNotNil(UIImage(named: "Model-\(mark)"), mark)
        }
        XCTAssertEqual(ModelSelection(provider: "google", model: "gpt-5.4", engine: "agy").brand, "chatgpt")
        XCTAssertEqual(ModelSelection(provider: "openai", model: "gpt-6.3-astra", engine: "codex").brand, "chatgpt")
        XCTAssertEqual(ModelSelection(provider: "openai-codex", model: "gpt-5.6-luna").brand, "chatgpt")
        XCTAssertEqual(ModelSelection(provider: "github-copilot", model: "gpt-4o", engine: "pi-agent").brand, "chatgpt")
        XCTAssertEqual(ModelSelection(provider: "google", model: "claude-opus-5-5", engine: "agy").brand, "claude")
        XCTAssertEqual(ModelSelection(provider: "anthropic", model: "sonnet", engine: "claude").brand, "claude")
        XCTAssertEqual(ModelSelection(provider: "openrouter", model: "anthropic/claude-fable-5").brand, "claude")
        XCTAssertEqual(ModelSelection(provider: "google", model: "gemini-4-neon", engine: "agy").brand, "gemini")
        XCTAssertEqual(ModelSelection(provider: "google", model: "gemini-3-pro").brand, "gemini")
        XCTAssertEqual(ModelSelection(provider: "alibaba", model: "qwen3-coder", engine: "qwen").brand, "qwen")
        XCTAssertEqual(ModelSelection(provider: "moonshot", model: "kimi-k2.5", engine: "kimi").brand, "kimi")
        XCTAssertEqual(ModelSelection(provider: "deepseek", model: "deepseek-chat", engine: "opencode").brand, "deepseek")
        XCTAssertEqual(ModelSelection(provider: "xai", model: "grok-4").brand, "grok")
        XCTAssertEqual(ModelSelection(provider: "minimax", model: "MiniMax-M2.5").brand, "minimax")
        XCTAssertEqual(ModelSelection(provider: "openai", model: "local-gpt-4o", engine: "codex").brand, nil)
        XCTAssertEqual(ModelSelection(provider: "openai", model: "gpt-custom", engine: "codex").brand, nil)
        XCTAssertEqual(ModelSelection(provider: "openai-compatible", model: "gpt-4o", engine: "pi-agent").brand, nil)
        XCTAssertEqual(ModelSelection(provider: "custom", model: "gpt-6.3-astra", engine: "codex").brand, nil)
        XCTAssertEqual(ModelSelection(provider: "openrouter", model: "custom/gpt-4o").brand, nil)
        XCTAssertEqual(ModelSelection(provider: "google", model: "auto", engine: "agy").brand, nil)
    }

    func testFastIcon() {
        var value = ModelSelection(provider: "openai", model: "m", speed: "fast")
        XCTAssertTrue(value.showsFastIcon(in: nil))
        XCTAssertTrue(value.showsFastIcon(in: ["priority", "fast"]))
        XCTAssertFalse(value.showsFastIcon(in: []))
        XCTAssertFalse(value.showsFastIcon(in: ["priority"]))
        for speed in [nil, "priority", "standard", "default", "normal", "turbo", "unknown"] {
            value.speed = speed
            XCTAssertFalse(value.showsFastIcon(in: nil))
            XCTAssertFalse(value.showsFastIcon(in: ["standard", "fast"]))
        }
    }

    func testDeclaredModelLevelsAndWithdrawal() async throws {
        let hosts = HostExample.connected()
        let levels = ["low", "medium", "high", "xhigh", "max", "ultra", "persistent", "future_v2"]
        var snapshot = HostExample.page(kind: "cloud")
        var host = try XCTUnwrap((snapshot["nodes"] as? [[String: Any]])?.first)
        var bot = try XCTUnwrap((snapshot["bots"] as? [[String: Any]])?.first)
        host["managed_models"] = true
        let option: [String: Any] = ["provider":"one", "agent":"pi-agent", "model":"future",
                                     "thinking_levels":levels + ["--flag", "x y", "high"], "speed_levels":[],
                                     "supports_chat":true, "supports_worker":true]
        host["model_catalog"] = [option]
        host["default_chat_model"] = ["provider":"one", "model":"retired"]
        host["default_worker_model"] = ["provider":"two", "model":"retired"]
        snapshot["nodes"] = [host]
        bot["effective_chat_model"] = ["provider":"one", "model":"future", "thinking":"persistent", "inherited":true, "inherited_from":"platform"]
        snapshot["bots"] = [bot]
        try await hosts.refresh { _ in MockProtocol.json(snapshot) }
        let worker = try XCTUnwrap(hosts.modelContext("desk", .worker))
        XCTAssertEqual(worker.initial?.model, "retired")
        XCTAssertFalse(worker.accepts(worker.initial))
        XCTAssertNil(hosts.modelContext("desk", .chat))
        let context = try XCTUnwrap(hosts.modelContext("desk", pai))
        XCTAssertEqual(context.initial?.model, "future")
        XCTAssertEqual(context.options?.first?.thinking_levels, levels)
        XCTAssertFalse(context.accepts(nil))
        XCTAssertFalse(context.accepts(.init(provider: "one", model: "future", thinking: "--flag")))
        var writes = [ModelSelection?]()
        hosts.modelWriter = { _ in { writes.append($0) } }
        let value = ModelSelection(provider: "one", model: "future", thinking: "future_v2")
        try await hosts.saveModel(value, in: context)
        bot["chat_model"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        bot["effective_chat_model"] = NSNull()
        host["model_catalog"] = []
        snapshot["nodes"] = [host]
        snapshot["bots"] = [bot]
        try await hosts.refresh { _ in MockProtocol.json(snapshot) }
        let retired = try XCTUnwrap(hosts.modelContext("desk", pai))
        XCTAssertEqual(retired.initial, value)
        try await hosts.saveModel(nil, in: retired)
        XCTAssertEqual(writes, [value, nil])

        host["worker_enabled"] = true
        host["default_worker_model"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode(value))
        host["effective_worker_model"] = NSNull()
        host["model_catalog"] = [option]
        snapshot["nodes"] = [host]
        try await hosts.refresh { _ in MockProtocol.json(snapshot) }
        let revoked = try XCTUnwrap(hosts.modelContext("desk", .worker))
        XCTAssertEqual(revoked.initial, value)
        XCTAssertTrue(revoked.unavailable, "Same label can now point to a different account")
        XCTAssertTrue(revoked.accepts(value), "Re-select the new source explicitly")
        try await hosts.saveModel(nil, in: revoked)
        XCTAssertEqual(writes, [value, nil, nil])

        host["worker_enabled"] = false
        snapshot["nodes"] = [host]
        try await hosts.refresh { _ in MockProtocol.json(snapshot) }
        let disabled = try XCTUnwrap(hosts.modelContext("desk", .worker))
        XCTAssertEqual(disabled.initial, value)
        XCTAssertFalse(disabled.unavailable)
        XCTAssertFalse(disabled.accepts(value))
        XCTAssertNil(hosts.revalidated(revoked))
    }

    func testIndependentDefaultsAndNullOverride() async throws {
        let hosts = HostExample.connected()
        let data = page()
        try await hosts.refresh { _ in data }
        let snapshot = try JSONDecoder().decode(HostPage.self, from: data).projection(data)
        XCTAssertEqual(snapshot.bots?.first?.chat_model?.selection?.model, "retired")
        let chat = try XCTUnwrap(hosts.modelContext("desk", .chat))
        let worker = try XCTUnwrap(hosts.modelContext("desk", .worker))
        let override = try XCTUnwrap(hosts.modelContext("desk", pai))
        XCTAssertEqual(chat.options, override.options)
        XCTAssertEqual(chat.options?.count, 3)
        XCTAssertEqual(worker.options?.count, 2)
        XCTAssertEqual(chat.saved?.selection?.engine, "codex")
        XCTAssertEqual(worker.saved?.selection?.model, "speed")
        XCTAssertNil(override.option(override.saved?.selection))
        XCTAssertFalse(chat.accepts(nil))
        let plain = ModelSelection(provider: "one", model: "same", engine: "pi-agent")
        XCTAssertTrue(chat.accepts(plain))
        XCTAssertTrue(worker.accepts(plain))
        XCTAssertFalse(worker.accepts(chat.saved?.selection))
        let thinking = ModelSelection(provider: "one", model: "think", thinking: "max", engine: "pi-agent")
        XCTAssertTrue(override.accepts(thinking))
        XCTAssertFalse(worker.accepts(thinking))
        var both = try XCTUnwrap(chat.saved?.selection)
        XCTAssertTrue(override.accepts(both))
        both.speed = "unknown"
        XCTAssertFalse(override.accepts(both))
        both.speed = nil
        XCTAssertFalse(override.accepts(both))
        both.engine = "pi-agent"
        XCTAssertFalse(override.accepts(both))
        var writes = [(ModelTarget, ModelSelection?)]()
        hosts.modelWriter = { context in { value in writes.append((context.target, value)) } }
        try await hosts.saveModel(plain, in: worker)
        try await hosts.saveModel(nil, in: override)
        XCTAssertEqual(writes.map { $0.0 }, [.worker, pai])
        XCTAssertEqual(writes.map { $0.1 }, [plain, nil])
        XCTAssertEqual(hosts.modelContext("desk", .chat), chat)
    }

    func testModelReceiptWhileNodeRefreshIsPending() async throws {
        for target in [ModelTarget.chat, .worker] {
            let hosts = HostExample.connected()
            try await hosts.refresh { _ in page() }
            let original = try XCTUnwrap(hosts.modelContext("desk", target))
            hosts.modelWriter = { _ in { _ in
                _ = hosts.receive(try HostExample.event("node.updated", id: "desk"), from: HostExample.account)
            } }
            defer { hosts.modelWriter = nil }
            try await hosts.saveModel(ModelSelection(provider: "one", model: "same", engine: "pi-agent"), in: original)
            XCTAssertNil(hosts.revalidated(original))
            try await hosts.refresh { _ in page(revision: "external") }
            XCTAssertNil(hosts.revalidated(original))
        }
    }

    func testDeviceModelsSurviveSiblingChangeWithoutReusingAuthorization() async throws {
        let hosts = HostExample.connected()
        try await hosts.refresh { _ in page() }
        let previous = try XCTUnwrap(hosts.modelContext("desk", .chat))
        _ = hosts.receive(try HostExample.event("node.updated", id: "other"), from: HostExample.account)
        XCTAssertEqual(hosts.modelContext("desk", .chat), previous)
        _ = hosts.receive(try HostExample.event("node.updated", id: "desk"), from: HostExample.account)
        XCTAssertNotNil(hosts.revalidated(previous, display: true))
        XCTAssertNil(hosts.revalidated(previous))
        XCTAssertNil(hosts.modelContext("desk", .chat))
        XCTAssertEqual(hosts.modelContext("desk", .chat, display: true)?.options, previous.options)
        try await hosts.refresh { _ in page() }
        let next = try XCTUnwrap(hosts.modelContext("desk", .chat))
        XCTAssertNotEqual(previous, next)
        XCTAssertEqual(hosts.revalidated(previous), next)
        hosts.reset(nil)
        XCTAssertNil(hosts.modelContext("desk", .chat, display: true))
        XCTAssertNil(hosts.revalidated(previous))
    }

    func testMissingGrantStaleOfflineAndEmptyCatalog() async throws {
        let hosts = HostExample.connected()
        try await hosts.refresh { _ in page() }
        let original = try XCTUnwrap(hosts.modelContext("desk", pai))
        func reject(_ context: ModelContext) async {
            do {
                try await hosts.saveModel(nil, in: context)
                XCTFail("Expected invalid context")
            } catch { XCTAssertEqual(error as? SkiffError, .invalidInput) }
        }
        await reject(original)
        hosts.modelWriter = { _ in { _ in XCTFail("Stale write") } }
        for next in [page(revision: "new"), page(epoch: 2), page(false, epoch: 2), page(epoch: 2, empty: true)] {
            try await hosts.refresh { _ in next }
            await reject(original)
            let current = try XCTUnwrap(hosts.modelContext("desk", pai))
            if !current.online { await reject(current) }
        }
        XCTAssertTrue(try XCTUnwrap(hosts.modelContext("desk", pai)).accepts(nil))
        hosts.reset(.init(origin: Gateway.local, userID: "other", authEpoch: UUID()))
        XCTAssertNil(hosts.modelWriter)
        await reject(original)
    }
}

extension ModelSettingsTests {
    func testLateCompletionAfterReassignment() async throws {
        let hosts = HostExample.connected()
        try await hosts.refresh { _ in page() }
        let old = try XCTUnwrap(hosts.modelContext("desk", pai))
        let changed = page(epoch: 2)
        hosts.modelWriter = { _ in { _ in try await hosts.refresh { _ in changed } } }
        defer { hosts.modelWriter = nil }
        do {
            try await hosts.saveModel(nil, in: old)
            XCTFail("Late completion after reassignment")
        } catch { XCTAssertTrue(error is CancellationError) }
    }

    func testPatchOnlyChatModelAndHostVersion() async throws {
        let hosts = HostExample.connected()
        let missing = ModelSelection(provider: "one", model: "same")
        for kind in ["desktop", "server", "cloud"] {
            var page = HostExample.page(kind: kind)
            var host = try XCTUnwrap((page["nodes"] as? [[String: Any]])?.first)
            host["model_catalog"] = [["provider":"one", "model":"same", "supports_chat":true, "supports_worker":true,
                                       "thinking_levels":[], "speed_levels":[]] as [String: Any]]
            page["nodes"] = [host]
            try await hosts.refresh { _ in MockProtocol.json(page) }
            for target in [ModelTarget.chat, .worker, pai] {
                if kind == "cloud", target == .chat {
                    XCTAssertNil(hosts.modelContext("desk", target))
                    continue
                }
                XCTAssertFalse(try XCTUnwrap(hosts.modelContext("desk", target)).accepts(missing))
            }
        }
        for alias in ["reasoning", "reasoning_effort"] {
            let data = MockProtocol.json(["provider":"one", "model":"same", alias:"high"])
            let decoded = try JSONDecoder().decode(ModelSelection.self, from: data)
            XCTAssertEqual(decoded.thinking, "high")
            let fields = try JSONDecoder().decode([String:String].self, from: JSONEncoder().encode(decoded))
            XCTAssertNil(fields[alias])
        }
        try await hosts.refresh { _ in page() }
        let context = try XCTUnwrap(hosts.modelContext("desk", pai))
        let store = SkiffStorage(mode: .isolatedFresh).makeSessionStore()
        try store.write(.init(token: "test", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local))
        let auth = AuthService(gateway: try Gateway(Gateway.local), store: store, transport: MockProtocol.session())
        _ = try await auth.restore()
        defer { MockProtocol.respond = nil }
        let plain = ModelSelection(provider: "one", model: "same", engine: "pi-agent")
        let nodes = try XCTUnwrap((JSONSerialization.jsonObject(with: page()) as? [String: Any])?["nodes"] as? [[String: Any]])
        for target in [ModelTarget.chat, .worker] {
            let field = target == .chat ? "default_chat_model" : "default_worker_model"
            MockProtocol.respond = { request in
                XCTAssertEqual(request.httpMethod, "PATCH")
                XCTAssertEqual(request.url?.path, "/api/v1/nodes/desk")
                var node = nodes[0]
                node[field] = ["engine": "pi-agent", "provider": "one", "model": "same", "thinking": "off", "speed": "standard"]
                return (200, MockProtocol.json(node))
            }
            try await XCTUnwrap(hosts.modelContext("desk", target)).patchDefault(plain, auth: auth)
        }
        let selection = ModelSelection(provider: "one", model: "same", thinking: "high", speed: "fast", engine: "codex")
        for value in [selection, plain, nil] {
            MockProtocol.respond = { request in
                XCTAssertEqual(request.httpMethod, "PATCH")
                XCTAssertEqual(request.url?.path, "/api/v1/bots/" + HostExample.bot)
                XCTAssertEqual(request.value(forHTTPHeaderField: "X-Pai-Host-Epoch"), "1")
                XCTAssertEqual(request.value(forHTTPHeaderField: "X-Pai-Host-Revision"), "r")
                let body: Any
                if let data = request.httpBody {
                    body = try JSONSerialization.jsonObject(with: data)
                } else {
                    let stream = try XCTUnwrap(request.httpBodyStream)
                    stream.open()
                    defer { stream.close() }
                    body = try JSONSerialization.jsonObject(with: stream)
                }
                let fields = try XCTUnwrap(body as? [String: Any])
                XCTAssertEqual(Array(fields.keys), ["chat_model"])
                if let value {
                    XCTAssertEqual(try JSONDecoder().decode(ModelSelection.self, from: MockProtocol.json(fields["chat_model"]!)), value)
                } else { XCTAssertTrue(fields["chat_model"] is NSNull) }
                var echo = try XCTUnwrap(fields["chat_model"])
                if value == plain {
                    var copied = try XCTUnwrap(echo as? [String: String])
                    XCTAssertEqual(copied, ["engine":"pi-agent", "provider":"one", "model":"same"])
                    copied["thinking"] = "off"
                    copied["speed"] = "standard"
                    echo = copied
                }
                return (200, MockProtocol.json(["id": HostExample.bot, "host_node_id": "desk", "host_epoch": 1, "chat_model": echo]))
            }
            try await context.patchPai(value, auth: auth)
        }
        MockProtocol.respond = { _ in
            (200, MockProtocol.json(["id": HostExample.bot, "host_node_id": "desk", "host_epoch": 2, "chat_model": NSNull()]))
        }
        do {
            try await context.patchPai(nil, auth: auth)
            XCTFail("Stale response")
        } catch { XCTAssertEqual(error as? SkiffError, .invalidResponse) }
    }
}

extension HostWorkspaceTests {
    func testGuideRequiresExplicitTrueAndClosesOnRemoteDismissal() async throws {
        let hosts = Sample.connected()
        var page = Sample.first
        for flag: Any? in [nil, NSNull(), "true", 1] {
            page["show_onboarding_guide"] = flag
            try await hosts.refresh { _ in MockProtocol.json(page) }
            XCTAssertEqual(hosts.guide, .unknown)
            XCTAssertNotNil(hosts.current)
        }
        var delta: [String: Any] = ["host_schema_version": 1, "cursor": "a", "show_onboarding_guide": true]
        try await hosts.refresh { _ in MockProtocol.json(delta) }
        XCTAssertEqual(hosts.guide, .visible)
        delta["show_onboarding_guide"] = nil
        try await hosts.refresh { _ in MockProtocol.json(delta) }
        XCTAssertEqual(hosts.guide, .visible)
        hosts.disconnect()
        XCTAssertEqual(hosts.guide, .visible)
        XCTAssertNil(hosts.current)
        _ = hosts.receive(.ready, from: Sample.account)
        page = Sample.page(kind: "cloud", online: false, created: false)
        page["show_onboarding_guide"] = true
        try await hosts.refresh { _ in MockProtocol.json(page) }
        XCTAssertEqual(hosts.guide, .visible)
        XCTAssertEqual(hosts.current?.nodes["desk"]?.canHostPai, false)
        delta["show_onboarding_guide"] = false
        try await hosts.refresh { _ in MockProtocol.json(delta) }
        XCTAssertEqual(hosts.guide, .closed)
        page = Sample.first
        page["show_onboarding_guide"] = true
        try await hosts.refresh { _ in MockProtocol.json(page) }
        XCTAssertEqual(hosts.guide, .closed)
        let other = HostWorkspace.AccountScope(origin: Gateway.local, userID: "other", authEpoch: UUID())
        hosts.reset(other)
        XCTAssertTrue(hosts.receive(.ready, from: other))
        XCTAssertEqual(hosts.guide, .unknown)
        hosts.disconnect()
        page = Sample.page(kind: "cloud", created: false)
        var nodes = try XCTUnwrap(page["nodes"] as? [[String: Any]])
        nodes[0]["capabilities"] = ["chat": true]
        page["nodes"] = nodes
        page["show_onboarding_guide"] = true
        try await hosts.refresh(allowDisconnected: true) { _ in MockProtocol.json(page) }
        XCTAssertEqual(hosts.guide, .visible)
        XCTAssertEqual(hosts.guideStep, .invitation)
        XCTAssertNil(hosts.current)
    }

    func testGuidePatchAndLateCreation() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local))
        let app = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                           store: store, transport: MockProtocol.session(), storage: storage)
        let hosts = try XCTUnwrap(app.hosts)
        await app.setSceneActive(false)
        app.session = try await app.auth.restore()
        let lock = NSLock()
        var patches = 0, accepted = false
        var resume: (() -> Void)?
        defer { MockProtocol.respond = nil; MockProtocol.hold = nil; app.resetWorkspace() }
        MockProtocol.respond = { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer fixture")
            switch request.url?.path {
            case "/api/v1/workspace/onboarding":
                XCTAssertEqual(request.httpMethod, "PATCH")
                XCTAssertEqual(try JSONDecoder().decode([String: Bool].self, from: body(request)), ["dismissed": true])
                return lock.withLock {
                    patches += 1
                    if patches == 1 { return (503, Data()) }
                    accepted = true
                    return (200, MockProtocol.json(["show_onboarding_guide": false]))
                }
            case "/api/v1/bots":
                return (201, MockProtocol.json(["id": Sample.bot, "host_node_id": "desk", "setup_status": "ready"]))
            default: XCTFail("Unexpected guide request"); return (404, Data())
            }
        }
        func waitUntil(_ condition: () -> Bool) async throws {
            let end = Date.now.addingTimeInterval(3)
            while !condition(), Date.now < end { try await Task.sleep(for: .milliseconds(10)) }
            XCTAssertTrue(condition())
        }
        func install(_ page: [String: Any]) async throws {
            var next = page
            next["show_onboarding_guide"] = lock.withLock { !accepted }
            app.workspace = try await Sample.install(next, on: hosts)
        }
        enum Outcome { case exit, finish, eventFirst }
        for outcome in [Outcome.exit, .finish, .eventFirst] {
            let close = outcome == .exit
            lock.withLock { accepted = false }
            hosts.reset(Sample.account)
            _ = hosts.receive(.ready, from: Sample.account)
            var page = Sample.page(kind: "cloud", created: false)
            var nodes = try XCTUnwrap(page["nodes"] as? [[String: Any]])
            nodes[0]["capabilities"] = ["chat": true]
            page["nodes"] = nodes
            try await install(page)
            XCTAssertEqual(hosts.guideStep, .invitation)
            hosts.acceptInvitation()
            app.newRecord = .guide
            let draft = PaiDraft()
            draft.name = "Sky"
            draft.purpose = "Notes"
            MockProtocol.hold = nil
            hosts.disconnect()
            try await hosts.refresh(allowDisconnected: true) { _ in MockProtocol.json(page) }
            XCTAssertNil(hosts.current)
            do {
                try await app.createPai(draft, target: "desk")
                XCTFail("A displayed device is not a live grant")
            } catch SkiffError.invalidInput {}
            _ = hosts.receive(.ready, from: Sample.account)
            try await install(page)
            MockProtocol.hold = { path, send in
                guard path == "/api/v1/bots" else { return false }
                lock.withLock { resume = send }
                return true
            }
            let write = Task { try await app.createPai(draft, target: "desk") }
            try await waitUntil { lock.withLock { resume != nil } }
            if close {
                app.dismissGuide(for: Sample.account)
                app.dismissGuide(for: Sample.account)
                XCTAssertNil(app.newRecord)
                try await waitUntil { hosts.guide == .retry }
                XCTAssertEqual(lock.withLock { patches }, 1)
                app.saveGuideDismissal()
                app.saveGuideDismissal()
                try await waitUntil { hosts.guide == .closed }
            } else if outcome == .eventFirst {
                lock.withLock { accepted = true }
                try await install(page)
                XCTAssertEqual(hosts.guide, .closed)
                XCTAssertNotNil(hosts.submission)
                app.newRecord = nil
            }
            lock.withLock { resume }?()
            lock.withLock { resume = nil }
            try await write.value
            try await waitUntil { hosts.guide == .closed }
            XCTAssertEqual(lock.withLock { patches }, close ? 2 : 3)
            XCTAssertNil(app.newRecord)
            var ready = Sample.page()
            var bots = try XCTUnwrap(ready["bots"] as? [[String: Any]])
            bots[0]["setup_status"] = "ready"
            ready["bots"] = bots
            try await install(ready)
            app.resolvePaiSetup()
            XCTAssertEqual(app.navigationRequest?.id, close ? nil : Sample.bot)
            app.navigationRequest = nil
            app.resolvePaiSetup()
            XCTAssertNil(app.navigationRequest)
            hosts.reset(.init(origin: Gateway.local, userID: Sample.account.userID, authEpoch: UUID()))
            _ = hosts.receive(.ready, from: try XCTUnwrap(hosts.account))
            try await install(Sample.first)
            XCTAssertEqual(hosts.guide, .closed)
        }
    }
}
