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
            "host_revision": revision, "owned": true, "capabilities": ["memory_read": canRead, "configure_chat": true],
            "agents": [["id": String(repeating: "c", count: 32), "engine": engine, "name": engine, "enabled": !disabled,
                        "ready": ready, "auth_status": "authenticated"] as [String: Any]]
        ]
        let effective: [String: Any] = ["engine": engine, "source": "host_default"]
        let pai: [String: Any] = [
            "id": bot, "name": "Robin", "host_node_id": node, "host_online": online, "host_epoch": epoch,
            "online": ready, "availability": online ? (disabled ? "agent_unavailable" : "ready") : "host_offline",
            "chat": NSNull(), "effective_chat": ready ? effective as Any : NSNull()
        ]
        return ["host_schema_version": 1, "cursor": "opaque/+?", "onboarding": onboarding,
                "nodes": [host], "bots": created ? [pai] : []]
    }

    static func event(_ type: String, id: String = bot, marker: String = "") throws -> NotificationSignal {
        let data = MockProtocol.json(["event_id": "7", "type": type, "user_id": "owner", "resource_id": id,
                                      "resource_type": "bot", "occurred_at": "2026-12-22T03:00:00Z",
                                      "payload": ["text": marker, "summary": marker, "memory": marker]])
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
        let extensions = HostExtensions(workspace: workspace, registered: [.acquire: { _, _ in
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
        XCTAssertNil(workspace.current)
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
        XCTAssertEqual(try decoder.decode([String:HostVectors.HTTP].self, from: HostVectors.data("http")).count, 53)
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
                    data = event == "ready" ? nil : try c.decode(WorkspaceEvent.self, forKey: .data)
                }
            }
            let events: [Frame]
        }
        let events = try decoder.decode(Events.self, from: HostVectors.data("sse")).events
        XCTAssertEqual(events.count, 15)
        for frame in events where frame.event != "ready" { XCTAssertEqual(frame.event, frame.data?.type) }
        struct Failure: Decodable { struct Body: Decodable { let code: String }; let body: Body }
        let errors = try decoder.decode([Failure].self, from: HostVectors.data("errors"))
        XCTAssertEqual(Set(errors.map(\.body.code)).count, 24)
    }
}

// URLProtocol provides a real URLSession byte stream held open until the test
// disconnects. No server, production auth, APNs or WebSocket is involved.
private final class HostStream: URLProtocol {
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

    func testRemoteHostSessionAndCreation() async throws {
        try await exerciseRemoteHost(firstStatus: 409)
    }

    func testMissingFirstReceiptChecksWithoutRepeating() async throws {
        try await exerciseRemoteHost(firstStatus: 503)
    }

    func testFirstReceiptAndSession() async throws {
        try await exerciseRemoteHost(firstStatus: 201)
    }

    private func exerciseRemoteHost(firstStatus: Int) async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let prefs = Preferences(defaults: storage.defaults)
        let store = storage.makeSessionStore()
        try store.write(.init(token: "fixture", email: "owner@example.test", expiresAt: .distantFuture, origin: Gateway.local))
        let state = AppState(preferences: prefs, gateway: try Gateway(Gateway.local), store: store,
                             transport: MockProtocol.session(), notificationTransport: HostStream.session(), storage: storage)
        XCTAssertNil(state.hosts)
        state.enableHostClient()
        let hosts = try XCTUnwrap(state.hosts)
        let examples = try HostVectors.http()
        let lock = NSLock()
        var stage = "first", sent = 0, memoryReads = 0, edits = 0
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
                switch request.url?.path {
                case "/api/me": return (200, MockProtocol.json(["subject":"fixture","user_id":uid]))
                case "/api/v1/nodes/register-device": return (200, Data())
                case "/api/v1/transfers": return (200, MockProtocol.json([]))
                case "/api/v1/workspace/streams": return (200, MockProtocol.json(["streams":[]]))
                case "/api/v1/workspace", "/api/v1/workspace/delta":
                    var result = try XCTUnwrap(examples[stage]?["body"] as? [String:Any])
                    if stage == "complete" {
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
                        let chat = Conversation(id: sid, botID: Sample.bot)
                        result["sessions"] = try JSONSerialization.jsonObject(with: JSONEncoder().encode([chat]))
                    }
                    return (200, MockProtocol.json(result))
                case "/api/v1/account/upload-target":
                    XCTAssertEqual(request.httpMethod, "PATCH")
                    return (200, MockProtocol.json(try XCTUnwrap(examples["clear_upload"]?["body"])))
                case "/api/v1/bots/first":
                    XCTAssertEqual(request.httpMethod, "POST")
                    sent += 1
                    XCTAssertEqual(request.value(forHTTPHeaderField: "Cache-Control"), "no-store")
                    if firstStatus == 503 { return (503, Data()) }
                    stage = "complete"
                    if firstStatus == 201 {
                        return (201, MockProtocol.json(try XCTUnwrap(examples["create_first"]?["body"])))
                    }
                    return (409, MockProtocol.json(["code":"FIRST_PAI_EXISTS","first_bot_id":Sample.bot]))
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
        let draft = hosts.firstDraft
        draft.name = "小禾"
        draft.submit { _ in }
        await state.createFirstPai(name: draft.trimmed, target: "desk-1", draft: draft)
        if firstStatus == 503 {
            XCTAssertTrue(draft.pending)
            draft.submit { _ in XCTFail("Duplicated uncertain creation") }
            await state.createFirstPai(name: draft.trimmed, target: "desk-1", draft: draft)
            XCTAssertNil(state.navigationRequest)
            lock.withLock { stage = "complete" }
            try await state.refreshHosts()
        }
        try await waitFor { state.navigationRequest?.conversation == sid }
        XCTAssertEqual(lock.withLock { sent }, 1)
        XCTAssertEqual(lock.withLock { memoryReads }, 0)
        XCTAssertEqual(state.workspace.bots.first?.name, "小禾")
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
        guard firstStatus == 409 else { return }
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
        await state.changeUploadTarget("")
        XCTAssertNil(state.uploadPreferenceError)
        XCTAssertEqual(state.workspace.defaultUploadNodeID, "")
        state.setDraftText("Unsent fixture", sessionID: sid)
        let beforeEvent = try XCTUnwrap(hosts.memoryScope(botID: Sample.bot))
        HostStream.send("id: 7\nevent: node.updated\ndata: {\"event_id\":\"7\",\"type\":\"node.updated\",\"user_id\":\"\(uid)\",\"resource_type\":\"node\",\"resource_id\":\"desk-1\",\"occurred_at\":\"2026-12-22T03:00:00Z\",\"payload\":{}}\n\n")
        try await waitFor { hosts.memoryScope(botID: Sample.bot) != beforeEvent }
        try await waitFor { hosts.current != nil }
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
