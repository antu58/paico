import XCTest
@testable import PaiCo

final class DeviceToolsTests: XCTestCase {
    func testManagedLoginResult() {
        XCTAssertTrue(loginResult("login_forbidden", false).contains("403"))
        XCTAssertEqual(loginResult("legacy fixture", false), loginResult("login_failed", false))
        XCTAssertTrue(loginResult(nil, false).contains("ended"))
    }

    func testManagedLoginEnd() {
        XCTAssertTrue(TerminalFrame(type: "terminal_close").normalClose)
        XCTAssertFalse(TerminalFrame(type: "terminal_close", error: "failed").normalClose)
        XCTAssertFalse(TerminalFrame(type: "terminal_output").normalClose)
    }

    func testManagedLoginChallenge() {
        let link = "https://auth.openai.com/codex/device"
        let result = ManagedLoginChallenge.parse("codex", "Welcome to Codex [v0.180.0]\r\n\u{1b}[34m\(link)\u{1b}[0m\r\nDEMO-12345\r\n")
        XCTAssertEqual(result?.code, "DEMO-12345")
        XCTAssertEqual(result?.url.absoluteString, link)
        for raw in [link + "?next=bad", "https://auth.openai.com.evil.invalid/codex/device", "https://auth.openai.com@evil.invalid/codex/device"] {
            XCTAssertNil(ManagedLoginChallenge.parse("codex", raw + "\nDEMO-12345"))
        }
        XCTAssertNil(ManagedLoginChallenge.parse("codex", link + "\nDEMO-12"))
        XCTAssertNotNil(ManagedLoginChallenge.parse("claude", "https://claude.ai/oauth/authorize?client_id=test&redirect_uri=fixture"))
        XCTAssertEqual(ManagedLoginChallenge.parse("kimi", "https://www.kimi.com/device?user_code=DEMO-1234")?.code, "DEMO-1234")
    }

    private let session = String(repeating: "a", count: 32)
    private func login(status: String = "pending", deadline: String = "2030-01-01T00:05:00Z", code: String? = nil,
                       url: String? = nil, tools: [DeviceTool]? = nil) -> DeviceToolLogin {
        .init(session_id: session, node_id: "desktop", tool: "github", status: status, flow: "device_code",
              expires_at: deadline, auth_url: url, user_code: code, tools: tools)
    }

    func testDeviceWork() throws {
        for kind in ["desktop", "server"] {
            var node = try JSONDecoder().decode(Node.self, from: Data("""
                {"node_id":"desk","name":"Desk","online":true,"engines":[],"owned":true,
                 "device_type":"\(kind)","supports_terminal":true,"supports_file_transfer":true,"accepting_work":false}
                """.utf8))
            XCTAssertTrue(node.canSetDeviceWork && node.online)
            XCTAssertEqual(node.deviceActivity(workers: []), .paused)
            XCTAssertFalse(node.canTransfer || node.canTerminal)
            node.accepting_work = nil
            XCTAssertTrue(node.canTransfer && node.canTerminal)
            XCTAssertEqual(node.deviceActivity(workers: []), .standby)
            node.owned = false
            XCTAssertFalse(node.canSetDeviceWork)
            node.owned = true
            node.device_type = "cloud"
            XCTAssertFalse(node.canSetDeviceWork)
        }
    }

    func testNodeUpdateCapability() throws {
        let node = try JSONDecoder().decode(Node.self, from: Data(#"{"node_id":"desk","name":"Mac","online":true,"engines":[],"node_update":{"compatibility":"update_required","self_update":true}}"#.utf8))
        XCTAssertEqual(node.node_update?.compatibility, "update_required")
        XCTAssertTrue(node.node_update?.self_update == true)
    }

    func testDeviceActivityOnWorkerOnlyDeltas() throws {
        var workspace = Workspace()
        let node = Node(node_id: "desk", name: "Mac Studio", online: true, engines: [])
        workspace.nodes = [node]
        for (status, expected) in [("running", DeviceActivity.running), ("succeeded", .standby)] {
            let run = Worker(id: "1", bot_id: "pai", task: "", status: status, node_id: "desk", engine: "codex", log_summary: "")
            let data = try JSONEncoder().encode(["workers": [run]])
            workspace = try JSONDecoder().decode(Repository.Snapshot.self, from: data).applying(to: workspace)
            XCTAssertEqual(workspace.nodes.first?.deviceActivity(workers: workspace.workers), expected)
        }
    }

    func testDeviceActivityFollowsLastWorkerAndAvailability() {
        var node = Node(node_id: "desk", name: "Mac Studio", online: true, engines: [])
        var run = Worker(id: "1", bot_id: "a", task: "", status: "running", node_id: "other", engine: "", log_summary: "")
        XCTAssertEqual(node.deviceActivity(workers: [run]), .standby)
        run.node_id = node.id
        var other = run
        other.id = "2"
        XCTAssertEqual(node.deviceActivity(workers: [run, other]), .running)
        run.status = "succeeded"
        XCTAssertEqual(node.deviceActivity(workers: [run, other]), .running)
        node.online = false
        XCTAssertEqual(node.deviceActivity(workers: [other]), .offline)
        other.status = "failed"
        node.online = true
        XCTAssertEqual(node.deviceActivity(workers: [run, other]), .standby)
    }

    func testNodeProjectionAndUnknownStates() throws {
        let json = #"{"node_id":"desktop","name":"Computer","device_type":"desktop","owned":true,"online":true,"engines":[],"supports_agents":false}"#
        let decoder = JSONDecoder()
        let omitted = try decoder.decode(Node.self, from: Data(json.utf8))
        XCTAssertNil(omitted.tools)
        let empty = try decoder.decode(Node.self, from: Data((json.dropLast() + #", "tools":[]}"#).utf8))
        XCTAssertEqual(empty.tools, [])
        var node = omitted
        XCTAssertTrue(node.showsDeviceTools)
        node.online = false
        XCTAssertTrue(node.showsDeviceTools)
        for type in ["ios", "android", "browser", "future"] {
            node.device_type = type
            XCTAssertFalse(node.showsDeviceTools)
        }
        node.device_type = "server"; node.owned = false
        XCTAssertFalse(node.showsDeviceTools)
        node.owned = true; node.ephemeral = true
        XCTAssertFalse(node.showsDeviceTools)
        let tools = try decoder.decode([DeviceTool].self, from: Data(#"""
        [{"id":"github","name":"GitHub","installed":true,"logged_in":true,"status":"logged_in","account_label":"octo-preview"},
         {"id":"github","installed":true,"logged_in":false,"status":"logged_out","login_flow":"device_code","supports_remote_login":true},
         {"id":"github","installed":false,"logged_in":false,"status":"not_installed"},
         {"id":"future","installed":true,"logged_in":false,"status":"logged_out","login_flow":"device_code","supports_remote_login":true},
         {"id":"github","installed":true,"logged_in":true,"status":"future"}]
        """#.utf8))
        XCTAssertEqual(tools.map(\.state), [.loggedIn, .loggedOut, .notInstalled, .loggedOut, .unknown])
        XCTAssertEqual(tools.filter(\.canSignIn), [tools[1]])
        XCTAssertEqual(tools.filter(\.canDisconnect), [tools[0]])
    }

    func testStrictChallengeAndEncoding() throws {
        let failed = try JSONDecoder().decode(DeviceToolLogin.self, from: Data(#"{"status":"failed","error_code":"DEVICE_TOOL_NETWORK"}"#.utf8))
        XCTAssertEqual(failed.failure, .network)
        let page = DeviceToolLogin.authorizationPage
        XCTAssertEqual(login(code: "TEST-1234", url: page).challenge, "TEST-1234")
        XCTAssertFalse(login().hasChallenge)
        XCTAssertTrue(login(code: "TEST-1234").hasChallenge)
        XCTAssertNil(login(code: "TEST-1234").challenge)
        for url in [page + "?x=1", page + "#x", "https://user@github.com/login/device", "https://github.com.evil.test/login/device", "HTTPS://github.com/login/device", ""] {
            XCTAssertNil(login(code: "TEST-1234", url: url).challenge)
        }
        for code in ["TEST-1234\n", "test-1234", "TEST1234", "ＴEST-1234", ""] {
            XCTAssertNil(login(code: code, url: page).challenge)
        }
        XCTAssertNil(login(status: "completed", code: "TEST-1234", url: page).challenge)
        XCTAssertEqual(login(deadline: "2030-01-01T08:05:00.123456+08:00").expiry,
                       login(deadline: "2030-01-01T00:05:00.123Z").expiry)
        XCTAssertNotNil(login().expiry)
        XCTAssertNil(login(deadline: "not a date").expiry)
        let request = DeviceToolsRoute.start("c/d").request("a/b?")
        XCTAssertEqual(request.path, "/api/v1/nodes/a%2Fb%3F/tools/c%2Fd/login/start")
        XCTAssertEqual(request.method, "POST")
    }

    @MainActor func testFriendlyErrorsDiscardDiagnostics() {
        let known: [DeviceToolFailure] = [.offline, .busy, .unavailable, .timeout, .notFound, .loginNotFound, .network, .rateLimit, .auth, .noCode, .loginFailed]
        let p = Preferences(defaults: UserDefaults(suiteName: #function)!)
        defer { p.defaults.removePersistentDomain(forName: #function) }
        for failure in known {
            XCTAssertEqual(DeviceToolFailure.http(409, code: failure.rawValue + ": internal diagnostic"), failure)
            for language in [Language.zh, .en] {
                p.language = language
                XCTAssertFalse(failure.message(p).contains("DEVICE_TOOL_"))
                XCTAssertFalse(failure.message(p).contains("internal diagnostic"))
            }
        }
        XCTAssertEqual(DeviceToolFailure.http(401, code: nil), .forbidden)
        XCTAssertEqual(DeviceToolFailure.http(404, code: "operation_not_found"), .gateway)
        XCTAssertEqual(DeviceToolFailure.http(404, code: "DEVICE_TOOL_NOT_FOUND"), .notFound)
        XCTAssertEqual(DeviceToolFailure.http(504, code: "private detail"), .timeout)
        XCTAssertEqual(DeviceToolFailure.http(400, code: "private detail"), .retry)
    }

    @MainActor private final class Client: DeviceToolsClient {
        let reply: (DeviceToolsRoute) async throws -> DeviceToolLogin
        init(_ reply: @escaping (DeviceToolsRoute) async throws -> DeviceToolLogin) { self.reply = reply }
        func request(_ route: DeviceToolsRoute, node: String) async throws -> Data { try await JSONEncoder().encode(reply(route)) }
        func authorizePreview(_ session: String) {}
    }
    @MainActor private func eventually(_ predicate: () -> Bool, line: UInt = #line) async {
        let deadline = ContinuousClock.now.advanced(by: .seconds(2))
        while !predicate() && ContinuousClock.now < deadline { try? await Task.sleep(for: .milliseconds(10)) }
        XCTAssertTrue(predicate(), line: line)
    }
    private func node() -> Node {
        .init(node_id: "desktop", name: "Computer", online: true, engines: [], device_type: "desktop", owned: true, tools: [.preview(.loggedOut)])
    }

    @MainActor func testCanceledDuringStartReleasesLatePendingAndCannotTouchReplacement() async {
        var reply: CheckedContinuation<DeviceToolLogin, Never>?
        var startCount = 0
        var cancelIDs: [String] = []
        let client = Client { route in
            switch route {
            case .start:
                startCount += 1
                return await withCheckedContinuation { reply = $0 }
            case .cancel(let sid):
                cancelIDs.append(sid)
                throw DeviceToolFailure.loginNotFound
            default: XCTFail("Unexpected route"); return self.login(status: "failed")
            }
        }
        let controller = DeviceToolsController()
        let context = DeviceToolsController.Context(node: "desktop", read: { self.node() }, online: { true },
            client: { client }, apply: { _, _ in XCTFail("Stale apply") })
        let first = UUID(), second = UUID()
        controller.attach(first, context: context)
        controller.begin(first, .preview(.loggedOut)); controller.begin(first, .preview(.loggedOut))
        XCTAssertEqual(controller.dialog, .login)
        await eventually { reply != nil }
        controller.detach(first); controller.attach(second, context: context); controller.detach(first)
        reply?.resume(returning: login(code: "TEST-1234", url: DeviceToolLogin.authorizationPage))
        await eventually { cancelIDs == [self.session] }
        XCTAssertEqual(controller.presentation, second)
        XCTAssertNil(controller.code); XCTAssertNil(controller.dialog); XCTAssertEqual(startCount, 1)
        controller.detach()
    }

    @MainActor func testCloudCurrentCannotReopenAfterSuccessOrCancel() async {
        for cancel in [false, true] {
            var current = node()
            current.device_type = "cloud"
            var reply: CheckedContinuation<DeviceToolLogin, Never>?
            let pending = login(code: "TEST-1234", url: DeviceToolLogin.authorizationPage)
            var returned = false
            let client = Client { route in
                if case .status("current") = route {
                    defer { returned = true }
                    return await withCheckedContinuation { reply = $0 }
                }
                return pending
            }
            let controller = DeviceToolsController(), id = UUID()
            controller.attach(id, context: .init(node: current.id, read: { current }, online: { true },
                client: { client }, apply: { _, _ in XCTFail() }, signedIn: { XCTFail() }))
            await eventually { reply != nil }
            if cancel {
                controller.begin(id, .preview(.loggedOut))
                await eventually { controller.code != nil }
                controller.close(id)
            } else {
                current.tools = [.preview(.loggedIn)]
                controller.reconcile()
            }
            reply?.resume(returning: pending)
            await eventually { returned }
            XCTAssertNil(controller.dialog); XCTAssertNil(controller.code)
            controller.detach()
        }
    }

    @MainActor func testCloudLoginRestoresAfterHostRefreshAndForeground() async {
        var current = node()
        current.device_type = "cloud"
        var done = false
        var requests: [String] = []
        let client = Client { route in
            guard case .status(let sid) = route else {
                XCTFail("Unintended login mutation")
                return self.login(status: "failed")
            }
            requests.append(sid)
            return done ? self.login(status: "completed", tools: [.preview(.loggedIn)]) :
                self.login(code: "TEST-1234", url: DeviceToolLogin.authorizationPage)
        }
        let controller = DeviceToolsController()
        let context = DeviceToolsController.Context(node: current.id, read: { current }, online: { current.online },
            client: { client }, apply: { tools, _ in current.tools = tools })
        let first = UUID()
        controller.attach(first, context: context)
        await eventually { controller.code != nil }
        controller.setForeground(false)
        current.online = false
        controller.reconcile()
        XCTAssertEqual(controller.dialog, .login)
        controller.detach(first)
        current.online = true
        controller.attach(UUID(), context: context)
        controller.setForeground(true)
        await eventually { controller.code != nil }
        controller.setForeground(false)
        done = true
        controller.setForeground(true)
        await eventually { current.tools?.first?.account_label == "octo-preview" }
        XCTAssertEqual(requests, ["current", "current", session])
        XCTAssertNil(controller.dialog)
        controller.detach()
    }

    @MainActor func testBlankSnapshotReadsOnceAndDisconnectUsesReturnedAccount() async {
        var current = node()
        current.online = false; current.tools = []
        let first = DeviceTool.preview(.loggedIn)
        let second = DeviceTool(id: "github", name: "GitHub", installed: true, logged_in: true, status: "logged_in",
                                account_label: "other-preview", supports_remote_login: true, login_flow: "device_code")
        let client = SnapshotClient(list: first, replacement: second)
        let controller = DeviceToolsController()
        let id = UUID()
        controller.attach(id, context: .init(node: "desktop", read: { current }, online: { current.online },
            client: { client }, apply: { tools, _ in current.tools = tools }))
        controller.begin(id, first)
        XCTAssertEqual(client.reads, 0); XCTAssertEqual(client.writes, 0)
        current.online = true; controller.reconcile(); controller.reconcile()
        await eventually { current.tools == [first] }
        XCTAssertEqual(client.reads, 1)
        controller.begin(id, first)
        XCTAssertEqual(controller.dialog, .disconnect); XCTAssertEqual(client.writes, 0)
        controller.confirmDisconnect(id)
        await eventually { current.tools == [second] }
        XCTAssertNil(controller.dialog); XCTAssertEqual(client.writes, 1)
        controller.detach()
    }

    @MainActor private final class SnapshotClient: DeviceToolsClient {
        let list: DeviceTool
        let replacement: DeviceTool
        var reads = 0
        var writes = 0
        init(list: DeviceTool, replacement: DeviceTool) { self.list = list; self.replacement = replacement }
        func request(_ route: DeviceToolsRoute, node: String) async throws -> Data {
            let tools: [DeviceTool]
            switch route {
            case .list: reads += 1; tools = [list]
            case .disconnect: writes += 1; tools = [replacement]
            default: XCTFail("Unexpected route"); tools = []
            }
            return try JSONEncoder().encode(DeviceToolsReceipt(node_id: node, tools: tools))
        }
        func authorizePreview(_ session: String) {}
    }

    @MainActor func testForegroundRefreshAndExpiryClearCodeAndCompletionUpdatesTools() async throws {
        var now = try XCTUnwrap(login(deadline: "2030-01-01T00:00:00Z").expiry)
        var monotonic = ContinuousClock.now
        var completed = false
        var polls = 0
        var cancels = 0
        let final = [DeviceTool.preview(.loggedIn)]
        let success = try JSONEncoder().encode(login(status: "succeeded", tools: final))
        XCTAssertEqual(try JSONDecoder().decode(DeviceToolLogin.self, from: success).status, "completed")
        var current = node()
        var written: [DeviceTool]?
        var successes = 0
        let client = Client { route in
            switch route {
            case .start: return self.login(deadline: "2030-01-01T00:10:00Z", code: "TEST-1234", url: DeviceToolLogin.authorizationPage)
            case .status(let sid):
                XCTAssertEqual(sid, self.session); polls += 1
                if completed { current.online = false; return self.login(status: "completed", tools: final) }
                return self.login(code: "TEST-1234", url: DeviceToolLogin.authorizationPage)
            case .cancel(let sid): XCTAssertEqual(sid, self.session); cancels += 1; return self.login(status: "canceled")
            default: XCTFail("Unexpected route"); return self.login(status: "failed")
            }
        }
        let controller = DeviceToolsController(now: { now }, monotonic: { monotonic })
        let id = UUID()
        controller.attach(id, context: .init(node: "desktop", read: { current }, online: { current.online }, client: { client },
            apply: { tools, _ in written = tools }, signedIn: { successes += 1 }))
        controller.begin(id, .preview(.loggedOut))
        await eventually { controller.code == "TEST-1234" }
        controller.setForeground(false)
        XCTAssertNil(controller.code); XCTAssertEqual(cancels, 0)
        current.online = false
        controller.setForeground(true)
        XCTAssertEqual(controller.progress, .reconnecting); XCTAssertEqual(controller.dialog, .login)
        current.online = true; controller.reconcile()
        XCTAssertEqual(controller.progress, .confirming)
        await eventually { polls == 1 && controller.code == "TEST-1234" }
        controller.setForeground(false)
        now = now.addingTimeInterval(-30); monotonic = monotonic.advanced(by: .seconds(301))
        controller.setForeground(true)
        await eventually { cancels == 1 }
        XCTAssertEqual(polls, 1); XCTAssertEqual(controller.failure, .expired); XCTAssertNil(controller.code)
        controller.retry(id)
        await eventually { controller.code == "TEST-1234" }
        completed = true
        controller.setForeground(false); controller.setForeground(true)
        await eventually { written == final }
        XCTAssertEqual(successes, 1); current.online = true
        XCTAssertNil(controller.code); XCTAssertNil(controller.dialog); XCTAssertEqual(cancels, 1)
        controller.begin(id, .preview(.loggedOut))
        await eventually { controller.code != nil }
        controller.setForeground(false)
        current.online = false; current.tools = final
        controller.setForeground(true); controller.reconcile()
        XCTAssertEqual(successes, 2)
        XCTAssertNil(controller.dialog); XCTAssertEqual(cancels, 1); XCTAssertEqual(polls, 2)
        controller.detach()
    }
}
