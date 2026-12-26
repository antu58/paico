import SwiftUI
import XCTest
@testable import PaiCo

@MainActor final class DeviceSecretsTests: XCTestCase {
    private let node = Node(node_id: "desk_1", name: "Studio Workspace", online: true, engines: [], device_type: "desktop", owned: true)
    private let row = ["name": "MY_API_KEY", "description": "Reports", "updated_at": "2026-01-03T08:12:23Z"]

    override func tearDown() {
        MockProtocol.respond = nil
        MockProtocol.hold = nil
        super.tearDown()
    }

    private func fixture() async throws -> (AppState, DeviceSecrets) {
        XCTAssertTrue(SkiffStorage.current.isIsolated)
        let storage = SkiffStorage(mode: .isolatedFresh)
        let store = EphemeralSessionStore()
        let state = AppState(preferences: Preferences(defaults: storage.defaults), gateway: try Gateway(Gateway.local),
                             store: store, transport: MockProtocol.session(), storage: storage)
        try store.write(.init(token: UUID().uuidString, email: "", expiresAt: .distantFuture, origin: Gateway.local))
        state.session = try await state.auth.restore()
        state.workspace.account = .init(subject: "lin", user_id: "owner", name: "Lin", email: "lin@example.test")
        state.workspace.nodes = [node]
        let hosts = try XCTUnwrap(state.hosts)
        hosts.reset(HostExample.account)
        try await connect(hosts)
        return (state, DeviceSecrets(state: state, node: node))
    }

    private func connect(_ hosts: HostWorkspace) async throws {
        _ = hosts.receive(.ready, from: HostExample.account)
        try await hosts.refresh { _ in MockProtocol.json(HostExample.page(node: self.node.id)) }
    }

    private func page(_ rows: [[String: String]]) -> Data {
        MockProtocol.json(["node_id": node.id, "online": true, "secrets": rows])
    }

    func testWriteOnlyAndDuplicateProtection() async throws {
        for name in ["", "1NAME", "key", "A/B", "X\n", "ABC ", "全"] { XCTAssertFalse(DeviceSecret.validName(name)) }
        XCTAssertTrue(DeviceSecret.validName("_X2"))
        let sample = " " + UUID().uuidString + " "
        let payload = try DeviceSecret.payload(sample, description: "Reports")
        let fields = try JSONDecoder().decode([String: String].self, from: payload)
        XCTAssertTrue(fields == ["value": sample, "description": "Reports"])
        let create = try DeviceSecret.payload(sample, description: "Reports", createOnly: true)
        XCTAssertTrue((try JSONSerialization.jsonObject(with: create) as? [String: Any])?["create_only"] as? Bool == true)
        let (state, model) = try await fixture()
        let empty = page([]), receipt = MockProtocol.json(row)
        var methods = [String]()
        var taken = false
        MockProtocol.respond = { req in
            let method = req.httpMethod ?? ""
            methods.append(method)
            XCTAssertTrue(req.url?.host == "127.0.0.1" && req.url?.query == nil)
            XCTAssertTrue(req.url?.path == "/api/v1/nodes/desk_1/secrets" + (method == "GET" ? "" : "/MY_API_KEY"))
            XCTAssertFalse(req.httpShouldHandleCookies)
            XCTAssertEqual(req.value(forHTTPHeaderField: "Cache-Control"), "no-store")
            XCTAssertTrue((req.httpBody != nil || req.httpBodyStream != nil) == (method == "PUT"))
            if method == "GET" { return (200, empty) }
            if taken { return (409, MockProtocol.json(["code": "secret_exists"])) }
            return method == "DELETE" ? (204, Data()) : (200, receipt)
        }
        model.update()
        XCTAssertFalse(model.showsAddLabel)
        await model.task?.value
        XCTAssertTrue(model.showsAddLabel)
        let hosts = try XCTUnwrap(state.hosts)
        hosts.disconnect()
        XCTAssertTrue(model.showsAddLabel)
        XCTAssertTrue(model.showsActions)
        XCTAssertFalse(model.enabled)
        try await connect(hosts)
        XCTAssertTrue(model.showsAddLabel)
        func submit(_ row: DeviceSecret?, _ value: String, delete: Bool = false) async {
            let target = DeviceSecrets.Edit(row: row)
            model.edit = target
            for _ in 0..<2 {
                model.submit(target, name: "MY_API_KEY", value: value, description: "Reports", delete: delete)
            }
            await model.task?.value
        }
        await submit(nil, " \t ")
        XCTAssertEqual(methods, ["GET"])
        await submit(nil, sample)
        let first = try XCTUnwrap(model.rows?.first)
        XCTAssertFalse(model.showsAddLabel)
        await submit(nil, sample)
        await submit(first, "")
        await submit(first, sample)
        XCTAssertEqual(methods, ["GET", "PUT", "PUT"])
        model.edit = .init(row: first)
        model.edit = nil
        XCTAssertEqual(model.rows, [first])
        await submit(first, "", delete: true)
        XCTAssertEqual(model.rows, [])
        XCTAssertTrue(model.showsAddLabel)
        taken = true
        await submit(nil, sample)
        XCTAssertEqual(model.failure, .duplicate)
        XCTAssertNotNil(model.edit)
        XCTAssertEqual(model.rows, [])
        XCTAssertEqual(methods, ["GET", "PUT", "PUT", "DELETE", "PUT"])
    }

    func testTransientMetadataFailure() async throws {
        let (_, model) = try await fixture()
        let empty = page([])
        var reads = 0
        MockProtocol.respond = { _ in
            reads += 1
            return reads == 1 ? (502, Data()) : (200, empty)
        }
        model.update()
        model.update()
        try await Task.sleep(for: .milliseconds(1400))
        XCTAssertEqual(reads, 2)
        XCTAssertEqual(model.rows, [])
        XCTAssertNil(model.failure)
        model.clear()
    }

    func testTransientDisconnectAndRevocation() async throws {
        let (state, model) = try await fixture()
        let hosts = try XCTUnwrap(state.hosts)
        let full = page([row])
        var reads = 0
        MockProtocol.respond = { _ in reads += 1; return (200, full) }
        model.update()
        await model.task?.value
        let first = try XCTUnwrap(model.rows?.first)
        let edit = DeviceSecrets.Edit(row: first)
        model.edit = edit
        for _ in 0..<3 {
            hosts.disconnect()
            model.update()
            XCTAssertEqual(model.access, .pending)
            XCTAssertEqual(model.rows, [first])
            XCTAssertFalse(model.enabled)
            model.submit(edit, name: first.name, value: "", description: "", delete: true)
            try await connect(hosts)
            model.update()
            XCTAssertTrue(model.enabled)
        }
        XCTAssertEqual(reads, 1)
        state.workspace.nodes[0].online = false
        model.update()
        XCTAssertEqual(model.access, .offline)
        XCTAssertNil(model.rows)
        XCTAssertNil(model.edit)
        state.workspace.nodes[0].online = true
        model.update()
        await model.task?.value
        XCTAssertEqual(reads, 2)
        state.workspace.nodes[0].owned = false
        model.update()
        XCTAssertNil(model.rows)
        XCTAssertEqual(model.access, .denied)
        state.workspace.nodes[0].owned = true
        hosts.reset(.init(origin: Gateway.local, userID: "owner", authEpoch: UUID()))
        model.update()
        XCTAssertEqual(model.access, .denied)
        XCTAssertEqual(reads, 2)
    }

    func testWrongReceiptAndRejectedWrites() async throws {
        let (state, model) = try await fixture()
        let full = page([row])
        for (status, data, failure) in [
            (200, MockProtocol.json(["name": "OTHER", "updated_at": row["updated_at"]!]), DeviceSecrets.Failure.write),
            (503, MockProtocol.json(["code": "node_offline"]), .offline),
            (401, MockProtocol.json(["code": "unauthorized"]), .denied)
        ] {
            var attempts = 0
            MockProtocol.respond = { request in
                if request.httpMethod == "GET" { return (200, full) }
                attempts += 1
                return (status, data)
            }
            model.update()
            await model.task?.value
            let first = try XCTUnwrap(model.rows?.first)
            let edit = DeviceSecrets.Edit(row: first)
            model.edit = edit
            model.submit(edit, name: "OTHER", value: UUID().uuidString, description: "", delete: false)
            XCTAssertNil(model.task)
            model.submit(edit, name: first.name, value: UUID().uuidString, description: "", delete: false)
            await model.task?.value
            XCTAssertEqual(attempts, 1)
            XCTAssertEqual(model.failure, failure)
            XCTAssertEqual(model.rows, failure == .write ? [first] : nil)
            XCTAssertNil(model.edit)
            model.clear()
        }
        MockProtocol.respond = { _ in XCTFail("No request without live permission"); return (200, full) }
        do { _ = try await state.auth.deviceSecrets(node.id, active: { false }); XCTFail() } catch is CancellationError {}
        do { _ = try await state.auth.deviceSecrets("../other", active: { true }); XCTFail() } catch SkiffError.invalidInput {}
        state.pushSigningOut = true
        model.update()
        XCTAssertEqual(model.access, .denied)
    }

    func testErrorsAndLateWrites() async throws {
        let (state, model) = try await fixture()
        let full = page([row])
        for (status, data, failure) in [
            (409, MockProtocol.json(["code": "node_offline"]), DeviceSecrets.Failure.offline),
            (503, MockProtocol.json(["code": "node_offline"]), .offline),
            (409, MockProtocol.json(["code": "other"]), .load),
            (403, Data(), .denied),
            (200, MockProtocol.json(["node_id": "another", "online": true, "secrets": [row]]), .load)
        ] {
            MockProtocol.respond = { _ in (status, data) }
            model.update()
            await model.task?.value
            XCTAssertEqual(model.failure, failure)
            XCTAssertNil(model.rows)
            XCTAssertFalse(model.showsAddLabel)
            model.clear()
        }
        MockProtocol.respond = { _ in (200, full) }
        model.update()
        await model.task?.value
        let first = try XCTUnwrap(model.rows?.first)
        var writes = 0
        MockProtocol.respond = { _ in writes += 1; throw URLError(.networkConnectionLost) }
        func write() {
            let edit = DeviceSecrets.Edit(row: first)
            model.edit = edit
            model.submit(edit, name: first.name, value: UUID().uuidString, description: "", delete: false)
        }
        write()
        await model.task?.value
        XCTAssertEqual(model.failure, .write)
        XCTAssertEqual(model.rows, [first])
        XCTAssertEqual(writes, 1)
        let started = expectation(description: "writing")
        var finish: (() -> Void)?
        MockProtocol.hold = { _, release in finish = release; started.fulfill(); return true }
        let receipt = MockProtocol.json(row)
        MockProtocol.respond = { _ in (200, receipt) }
        write()
        let late = model.task
        await fulfillment(of: [started], timeout: 3)
        state.hosts?.reset(nil)
        model.update()
        finish?()
        await late?.value
        XCTAssertNil(model.rows)
        XCTAssertNil(model.failure)
        XCTAssertFalse(model.enabled)
    }
}

extension DeviceSecretsTests {
    func testSecureFieldAndRevocation() async throws {
        let (state, model) = try await fixture()
        let long = String(repeating: "VERYLONG_", count: 9)
        let full = page([["name": long, "description": long, "updated_at": "2026-01-03T08:12:23Z"]])
        MockProtocol.respond = { _ in (200, full) }
        let scene = try XCTUnwrap(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let previous = scene.windows.first { $0.isKeyWindow }
        let window = UIWindow(windowScene: scene)
        defer { window.isHidden = true; previous?.makeKeyAndVisible() }
        let view = DeviceSecretsContent(model: model, computer: node.displayName)
            .padding().environmentObject(state).environmentObject(state.preferences)
        window.rootViewController = UIHostingController(rootView: view)
        window.makeKeyAndVisible()
        try await Task.sleep(for: .milliseconds(500))
        let row = try XCTUnwrap(model.rows?.first)
        let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
            XCTAssertTrue(window.drawHierarchy(in: window.bounds, afterScreenUpdates: true))
        }
        let shot = XCTAttachment(image: image)
        shot.name = "long-metadata"
        shot.lifetime = .keepAlways
        add(shot)
        func secure(_ view: UIView) -> UITextField? {
            if let field = view as? UITextField, field.isSecureTextEntry { return field }
            for child in view.subviews {
                if let field = secure(child) { return field }
            }
            return nil
        }
        model.edit = .init(row: row)
        try await Task.sleep(for: .milliseconds(900))
        let field = try XCTUnwrap(secure(window))
        XCTAssertTrue(field.text?.isEmpty != false)
        XCTAssertFalse([.password, .newPassword].contains(field.textContentType))
        let draft = UUID().uuidString
        field.insertText(draft)
        let hosts = try XCTUnwrap(state.hosts)
        for step in 1...10 {
            XCTAssertTrue(hosts.receive(try HostExample.event("node.updated", id: node.id), from: HostExample.account))
            XCTAssertEqual(model.access, .pending)
            XCTAssertFalse(model.enabled)
            try await Task.sleep(for: .milliseconds(20))
            XCTAssertTrue(secure(window) === field)
            try await hosts.refresh { _ in MockProtocol.json(HostExample.page(node: self.node.id, revision: "download-\(step)")) }
            XCTAssertEqual(model.access, .live)
            XCTAssertTrue(secure(window) === field)
            XCTAssertTrue(field.text == draft)
        }
        state.workspace.nodes[0].owned = false
        try await Task.sleep(for: .milliseconds(900))
        XCTAssertNil(model.rows)
        XCTAssertNil(model.edit)
        XCTAssertTrue(secure(window) == nil)
    }
}
