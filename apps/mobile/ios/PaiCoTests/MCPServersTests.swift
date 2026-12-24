import XCTest
import SwiftUI
@testable import PaiCo

final class MCPServersTests: XCTestCase {
    private func server(_ version: Int = 1) -> MCPServer {
        .init(id: "mcp_1", name: "Weather", url: "https://example.org/mcp", enabled: false,
              header_names: ["Authorization"], tools: [.init(name: "forecast", description: "<b>Text</b>")],
              tools_synced_at: "2026-09-04T12:00:00.123456Z", version: version)
    }

    func testPatchAndTargetProtection() throws {
        var edit = MCPDraft(server())
        func fields() throws -> [String: Any] {
            try JSONSerialization.jsonObject(with: XCTUnwrap(edit.request().body)) as! [String: Any]
        }
        XCTAssertThrowsError(try edit.request())
        edit.enabled = true
        XCTAssertEqual(try Set(fields().keys), ["expected_version", "enabled"])
        XCTAssertEqual(try fields()["expected_version"] as? Int, 1)
        edit.setMode(.replace)
        XCTAssertThrowsError(try edit.request())
        edit.headers[0].value = UUID().uuidString
        XCTAssertEqual(try (fields()["headers"] as? [String: String])?.count, 1)
        edit.setURL("https://example.org/new")
        XCTAssertTrue(edit.headers.isEmpty)
        XCTAssertThrowsError(try edit.request())
        edit.setMode(.clear)
        XCTAssertEqual(try (fields()["headers"] as? [String: String])?.count, 0)
        edit.setURL("https://example.org/other")
        XCTAssertThrowsError(try edit.request())
    }

    func testIncompleteReplacementNeverBecomesKeepOrClear() throws {
        var draft = MCPDraft(server())
        draft.name = "Changed"
        draft.setMode(.replace)
        let valid = MCPDraft.Header(value: UUID().uuidString)
        for invalid in [MCPDraft.Header(name: "", value: UUID().uuidString),
                        .init(name: "X-Test"), .init(name: "X-Test", value: " "),
                        .init(name: "X-Test", value: "a\nb"), .init(name: "Host", value: UUID().uuidString),
                        .init(name: "authorization", value: UUID().uuidString)] {
            draft.headers = [valid, invalid]
            XCTAssertFalse(draft.canSave)
            XCTAssertThrowsError(try draft.request()) { XCTAssertEqual(MCPFailure($0), .headers) }
        }
        draft.headers = []
        XCTAssertFalse(draft.canSave)
        XCTAssertThrowsError(try draft.request())
        draft.headers = [valid]
        XCTAssertTrue(draft.canSave)
        _ = try draft.request()
        draft.setURL("https://example.org/other")
        XCTAssertFalse(draft.canSave)
        draft.setMode(.clear)
        XCTAssertTrue(draft.canSave)
    }

    func testValidationAndRequestLimit() throws {
        for raw in ["http://example.org", "https://user@example.org", "https://example.org?", "https://example.org#",
                    "https://example.org:444", "https://example.org/../mcp", "https://example.org/x%20y",
                    "https://127.0.0.1", "https://10.0.0.1", "https://[::1]", "https://localhost"] {
            XCTAssertFalse(MCPDraft.validURL(raw), raw)
        }
        var edit = MCPDraft(nil)
        edit.setURL("https://example.org:443/tools/")
        edit.name = String(repeating: "中", count: 80)
        XCTAssertEqual(try edit.request().status, 201)
        edit.name += "a"
        XCTAssertThrowsError(try edit.request())
        edit.name = "Weather"
        edit.setMode(.replace)
        for name in ["Host", "Sec-test", "Mcp-Session-Id", "Proxy-test", "x-forwarded-test", "cookie", "x-http-method-test", "X_REAL_IP"] {
            edit.headers = [.init(name: name, value: UUID().uuidString)]
            XCTAssertThrowsError(try edit.request())
        }
        edit.headers = [.init(name: "x-test", value: UUID().uuidString), .init(name: "X-Test", value: UUID().uuidString)]
        XCTAssertThrowsError(try edit.request())
        edit.headers = (1...9).map { .init(name: "X-\($0)", value: UUID().uuidString) }
        XCTAssertThrowsError(try edit.request())
        edit.headers = (1...4).map { .init(name: "X-\($0)", value: String(repeating: String(UUID().uuidString.prefix(1)), count: 4096)) }
        XCTAssertThrowsError(try edit.request()) { XCTAssertEqual(MCPFailure($0), .tooLarge) }
    }

    @MainActor func testFailureRecoveryAndConcurrentActions() async throws {
        let model = MCPDirectory()
        let row = server()
        model.rows = [row]
        let refresh = MCPRequest("POST", row.id)
        model.client = { _ in throw SkiffError.http(502, "MCP_REMOTE_ERROR") }
        await model.perform(refresh)
        XCTAssertTrue(model.stale.contains(row.id))
        XCTAssertEqual(model.rows?.first?.tools.first?.name, "forecast")
        XCTAssertNotNil(model.rows?.first?.synced)
        var edit = MCPDraft(row)
        edit.enabled.toggle()
        model.client = { _ in throw SkiffError.http(409, "VERSION_CONFLICT") }
        await model.perform(try edit.request())
        XCTAssertEqual(model.failure, .conflict)
        XCTAssertEqual(model.rows?.first?.enabled, false)
        let updated = try JSONEncoder().encode(server(2))
        model.client = { _ in
            try await Task.sleep(for: .milliseconds(100))
            return updated
        }
        let pending = Task { await model.perform(refresh) }
        for _ in 0..<100 where !model.busy { await Task.yield() }
        XCTAssertTrue(model.busy)
        await model.perform(MCPRequest("DELETE", row.id))
        _ = await pending.value
        XCTAssertTrue(model.stale.isEmpty)
        XCTAssertEqual(model.rows?.first?.version, 2)
        XCTAssertNil(model.failure)
    }

    func testProtectedTransportAndAccountChange() async throws {
        let gateway = try Gateway(Gateway.local)
        let store = EphemeralSessionStore()
        let auth = AuthService(gateway: gateway, store: store, transport: MockProtocol.session())
        func signIn() async throws {
            try store.write(.init(token: UUID().uuidString, email: "", expiresAt: .distantFuture, origin: gateway.origin))
            _ = try await auth.restore()
        }
        try await signIn()
        let send = await auth.mcpClient()
        defer { MockProtocol.respond = nil }
        var create = MCPDraft(nil)
        create.name = "Weather"
        create.setURL(server().url)
        var edit = MCPDraft(server())
        edit.enabled = true
        let base = "/api/v1/mcp-servers"
        for (request, path, method, status, hasBody) in [
            (MCPRequest("GET"), base, "GET", 200, false),
            (try create.request(), base, "POST", 201, true),
            (try edit.request(), base + "/mcp_1", "PATCH", 200, true),
            (MCPRequest("POST", "mcp_1"), base + "/mcp_1/refresh", "POST", 200, false),
            (MCPRequest("DELETE", "mcp_1"), base + "/mcp_1", "DELETE", 204, false)
        ] {
            MockProtocol.respond = { req in
                XCTAssertEqual(req.url?.host, "127.0.0.1")
                XCTAssertEqual(req.url?.path, path)
                XCTAssertEqual(req.httpMethod, method)
                XCTAssertEqual(req.httpBody != nil || req.httpBodyStream != nil, hasBody)
                XCTAssertTrue(req.value(forHTTPHeaderField: "Authorization") != nil)
                XCTAssertEqual(req.value(forHTTPHeaderField: "Cache-Control"), "no-store")
                XCTAssertFalse(req.httpShouldHandleCookies)
                return (status, Data())
            }
            _ = try await send(request)
        }
        MockProtocol.respond = { _ in (409, MockProtocol.json(["code":"MCP_NAME_CONFLICT", "message":"upstream"])) }
        do { _ = try await send(create.request()); XCTFail() }
        catch { XCTAssertEqual(MCPFailure(error), .duplicate) }
        try await auth.clear()
        try await signIn()
        MockProtocol.respond = { _ in XCTFail("Old client used the new account"); return (201, Data()) }
        do { _ = try await send(create.request()); XCTFail() }
        catch { XCTAssertEqual(MCPFailure(error), .auth) }
    }

    @MainActor func testRecoveryAndHeaderSheetAtLargeType() async throws {
        let storage = SkiffStorage(mode: .isolatedFresh)
        let p = Preferences(defaults: storage.defaults)
        let state = AppState(preferences: p, storage: storage)
        let model = MCPDirectory()
        let row = server()
        model.client = { _ in throw SkiffError.http(502, "MCP_UNSAFE_RESPONSE") }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        func capture(_ label: String) async throws {
            try await Task.sleep(for: .milliseconds(800))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            let shot = XCTAttachment(image: image)
            shot.name = "mcp-\(phone ? "phone" : "pad")-\(label)"
            shot.lifetime = .keepAlways
            add(shot)
        }
        p.language = .zh
        window.overrideUserInterfaceStyle = .dark
        let host = UIHostingController(rootView: NavigationStack { MCPServersView(sidebarWidth: phone ? nil : 272, directory: model) }
            .environmentObject(p).environmentObject(state).environment(\.locale, p.locale)
            .dynamicTypeSize(.xxxLarge))
        window.rootViewController = host
        window.makeKeyAndVisible()
        await model.perform(MCPRequest("GET"))
        XCTAssertNil(model.rows)
        try await capture("zh-dark-list-failure")
        model.rows = [row]
        model.selected = row.id
        await model.perform(MCPRequest("POST", row.id))
        XCTAssertEqual(model.failure, .unsafe)
        try await capture("zh-dark-refresh-failure")
        p.language = .en
        window.overrideUserInterfaceStyle = .light
        model.failure = nil
        var draft = MCPDraft(row)
        draft.setMode(.replace)
        model.editing = draft
        try await capture("en-light-replace")
    }
}
