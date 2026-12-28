import SwiftUI
import UIKit
import SafariServices

struct GitHubBrowser: UIViewControllerRepresentable {
    let url: URL
    func makeUIViewController(context: Context) -> SFSafariViewController { SFSafariViewController(url: url) }
    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}

struct DeviceTool: Codable, Equatable {
    enum State: String { case loggedIn = "logged_in", loggedOut = "logged_out", notInstalled = "not_installed", unknown }
    let id: String
    let name: String?
    let installed: Bool?
    let logged_in: Bool?
    let status: String?
    let account_label: String?
    let supports_remote_login: Bool?
    let login_flow: String?
    var manageable: Bool?
    var added: Bool { installed == true || status == "installing" || status == "install_failed" }

    var state: State {
        switch State(rawValue: status ?? "") {
        case .loggedIn where installed == true && logged_in == true: .loggedIn
        case .loggedOut where installed == true && logged_in == false: .loggedOut
        case .notInstalled where installed == false && logged_in == false: .notInstalled
        default: .unknown
        }
    }
    var canDisconnect: Bool { id == "github" && state == .loggedIn }
    var canSignIn: Bool {
        id == "github" && state == .loggedOut && supports_remote_login == true && login_flow == "device_code"
    }
    static func preview(_ status: State) -> Self {
        .init(id: "github", name: "GitHub", installed: status != .notInstalled, logged_in: status == .loggedIn,
              status: status.rawValue, account_label: status == .loggedIn ? "octo-preview" : nil,
              supports_remote_login: status != .notInstalled, login_flow: "device_code", manageable: true)
    }
}

struct DeviceToolsReceipt: Codable {
    let node_id: String
    let tools: [DeviceTool]
}

struct DeviceToolLogin: Codable {
    static let authorizationPage = "https://github.com/login/device"
    let session_id: String
    let node_id: String
    let tool: String
    let status: String
    let flow: String
    let expires_at: String
    var auth_url: String? = nil
    var user_code: String? = nil
    var tools: [DeviceTool]? = nil
    var error_code: String?
    var failure: DeviceToolFailure { .http(200, code: error_code) }
    private var challengeFieldsPresent = false

    private enum CodingKeys: String, CodingKey { case session_id, node_id, tool, status, flow, expires_at, auth_url, user_code, tools, error_code }

    init(session_id: String, node_id: String, tool: String, status: String, flow: String, expires_at: String,
         auth_url: String? = nil, user_code: String? = nil, tools: [DeviceTool]? = nil) {
        self.session_id = session_id; self.node_id = node_id; self.tool = tool
        self.status = status == "succeeded" ? "completed" : status
        self.flow = flow; self.expires_at = expires_at; self.auth_url = auth_url; self.user_code = user_code; self.tools = tools
    }
    init(from decoder: Decoder) throws {
        let row = try decoder.container(keyedBy: CodingKeys.self)
        func string(_ key: CodingKeys) -> String? { try? row.decode(String.self, forKey: key) }
        self.init(session_id: string(.session_id) ?? "", node_id: string(.node_id) ?? "", tool: string(.tool) ?? "",
                  status: string(.status) ?? "", flow: string(.flow) ?? "", expires_at: string(.expires_at) ?? "",
                  auth_url: string(.auth_url), user_code: string(.user_code), tools: try? row.decode([DeviceTool].self, forKey: .tools))
        error_code = string(.error_code)
        challengeFieldsPresent = row.contains(.auth_url) || row.contains(.user_code)
    }

    var validSessionID: Bool { session_id.range(of: #"\A[a-f0-9]{32}\z"#, options: .regularExpression) != nil }
    var hasChallenge: Bool { challengeFieldsPresent || auth_url != nil || user_code != nil }
    var challenge: String? {
        guard status == "pending", tool == "github", flow == "device_code", auth_url == Self.authorizationPage,
              let user_code, user_code.range(of: #"\A[A-Z0-9]{4}-[A-Z0-9]{4}\z"#, options: .regularExpression) != nil else { return nil }
        return user_code
    }
    var expiry: Date? {
        guard expires_at.range(of: #"\A[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,9})?(?:Z|[+-][0-9]{2}:[0-9]{2})\z"#,
                               options: .regularExpression) != nil else { return nil }
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = formatter.date(from: expires_at) { return date }
        formatter.formatOptions = [.withInternetDateTime]
        return formatter.date(from: expires_at)
    }
}

enum DeviceToolFailure: String, Error {
    case offline = "DEVICE_TOOL_OFFLINE", busy = "DEVICE_TOOL_BUSY", unavailable = "DEVICE_TOOL_UNAVAILABLE"
    case timeout = "DEVICE_TOOL_TIMEOUT", notFound = "DEVICE_TOOL_NOT_FOUND", loginNotFound = "DEVICE_TOOL_LOGIN_NOT_FOUND"
    case network = "DEVICE_TOOL_NETWORK"
    case rateLimit = "DEVICE_TOOL_RATE_LIMIT"
    case auth = "DEVICE_TOOL_AUTH"
    case noCode = "DEVICE_TOOL_NO_CODE"
    case loginFailed = "DEVICE_TOOL_LOGIN_FAILED"
    case forbidden, expired, retry, gateway

    static func http(_ status: Int, code: String?) -> Self {
        switch status {
        case 401, 403: return .forbidden
        default: break
        }
        if let code {
            // The gateway also uses `error: "CODE: …"`. Keep only a recognized code.
            let prefix = String(code.prefix(80)).split(separator: ":", maxSplits: 1).first.map(String.init)
            if prefix == "operation_not_found" || prefix == "route_not_found" { return .gateway }
            if let prefix, let known = Self(rawValue: prefix), prefix.hasPrefix("DEVICE_TOOL_") { return known }
        }
        switch status {
        case 404: return .notFound
        case 502, 503: return .unavailable
        case 504: return .timeout
        default: return .retry
        }
    }

    @MainActor func message(_ p: Preferences) -> String {
        switch self {
        case .network: p.text("无法连接 GitHub，请检查设备网络后重试。", "Can’t reach GitHub. Check the device’s network and try again.")
        case .rateLimit: p.text("GitHub 请求过于频繁，请稍后重试。", "Too many GitHub requests. Try again later.")
        case .auth: p.text("GitHub 授权失败，请确认账号并重新授权。", "GitHub authorization failed. Check your account and authorize again.")
        case .noCode: p.text("GitHub 未发放设备码，可能已限流，请稍后重试。", "GitHub didn’t issue a code. You may have reached a request limit. Try again later.")
        case .loginFailed: p.text("GitHub 登录失败，请检查设备上的 GitHub CLI 后重试。", "GitHub sign-in failed. Check GitHub CLI on the device and try again.")
        case .gateway: p.text("服务端接口版本不匹配，请联系管理员更新网关。", "Server API mismatch. Ask your administrator to update the gateway.")
        case .offline: p.text("设备已离线，请在重新上线后重试。", "The device is offline. Try again when it’s online.")
        case .busy: p.text("工具正在处理另一项操作，请稍后重试。", "The tool is busy. Try again in a moment.")
        case .unavailable: p.text("此设备暂时无法操作该工具。", "This tool isn’t available on the device right now.")
        case .timeout: p.text("设备响应超时，请重试。", "The device took too long to respond. Try again.")
        case .notFound: p.text("未找到设备或工具。", "The device or tool is no longer available.")
        case .loginNotFound: p.text("此次登录已结束，请重新登录。", "This sign-in session has ended. Start again.")
        case .forbidden: p.text("无法操作此设备，请检查当前账号。", "You can’t manage this device. Check which account is signed in.")
        case .expired: p.text("设备码已过期，请重新登录。", "The code expired. Sign in again.")
        case .retry: p.text("操作未完成，请重试。", "Couldn’t complete the action. Try again.")
        }
    }
}

enum DeviceToolsRoute {
    case list, start(String), status(String), cancel(String), disconnect(String), manage(String, install: Bool)
    func request(_ node: String) -> (path: String, method: String) {
        let path = "/api/v1/nodes/" + HTTPClient.segment(node) + "/tools"
        switch self {
        case .list: return (path, "GET")
        case .manage(let tool, let install): return (path + "/" + HTTPClient.segment(tool) + (install ? "/install" : "/uninstall"), "POST")
        case .start(let tool): return (path + "/" + HTTPClient.segment(tool) + "/login/start", "POST")
        case .status(let session): return (path + "/login/" + HTTPClient.segment(session), "GET")
        case .cancel(let session): return (path + "/login/" + HTTPClient.segment(session) + "/cancel", "POST")
        case .disconnect(let tool): return (path + "/" + HTTPClient.segment(tool), "DELETE")
        }
    }
    var isCancel: Bool { if case .cancel = self { true } else { false } }
}

@MainActor protocol DeviceToolsClient {
    func request(_ route: DeviceToolsRoute, node: String) async throws -> Data
    func authorizePreview(_ session: String)
}

struct RemoteDeviceToolsClient: DeviceToolsClient {
    let auth: AuthService
    let authorization: AuthService.DeviceToolsAuthorization
    func request(_ route: DeviceToolsRoute, node: String) async throws -> Data {
        try await auth.deviceToolsRequest(route, node: node, authorization: authorization)
    }
    func authorizePreview(_ session: String) {}
}

#if DEBUG
@MainActor final class PreviewDeviceToolsClient: DeviceToolsClient {
    private var snapshots: [String: [DeviceTool]]
    private struct Attempt { let node: String; let expires: Date; var authorized = false }
    private var pending: [String: Attempt] = [:]

    init(nodes: [Node]) { snapshots = Dictionary(uniqueKeysWithValues: nodes.compactMap { n in n.tools.map { (n.id, $0) } }) }

    func authorizePreview(_ session: String) { pending[session]?.authorized = true }

    func request(_ route: DeviceToolsRoute, node: String) async throws -> Data {
        let encoder = JSONEncoder()
        func receipt() throws -> Data { try encoder.encode(DeviceToolsReceipt(node_id: node, tools: snapshots[node] ?? [])) }
        func login(_ session: String, _ attempt: Attempt, status: String, showCode: Bool = false) throws -> Data {
            try encoder.encode(DeviceToolLogin(session_id: session, node_id: node, tool: "github", status: status, flow: "device_code",
                expires_at: ISO8601DateFormatter().string(from: attempt.expires), auth_url: showCode ? DeviceToolLogin.authorizationPage : nil,
                user_code: showCode ? "DEMO-390A" : nil, tools: status == "completed" ? snapshots[node] : nil))
        }
        switch route {
        case .list: return try receipt()
        case .manage(let tool, let install):
            guard tool == "github" else { throw DeviceToolFailure.unavailable }
            pending = pending.filter { $0.value.node != node }
            snapshots[node] = [.preview(install ? .loggedOut : .notInstalled)]
            return try receipt()
        case .disconnect(let tool):
            guard tool == "github", snapshots[node]?.first?.canDisconnect == true else { throw DeviceToolFailure.unavailable }
            snapshots[node] = [.preview(.loggedOut)]
            return try receipt()
        case .start(let tool):
            guard tool == "github", snapshots[node]?.first?.canSignIn == true else { throw DeviceToolFailure.unavailable }
            pending = pending.filter { $0.value.expires > .now }
            guard !pending.values.contains(where: { $0.node == node }) else { throw DeviceToolFailure.busy }
            let id = UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased()
            let attempt = Attempt(node: node, expires: Date().addingTimeInterval(300))
            pending[id] = attempt
            return try login(id, attempt, status: "pending")
        case .status(let id), .cancel(let id):
            guard let attempt = pending[id], attempt.node == node else { throw DeviceToolFailure.loginNotFound }
            if route.isCancel || attempt.expires <= .now || attempt.authorized {
                pending.removeValue(forKey: id)
                if route.isCancel { return try login(id, attempt, status: "canceled") }
                if attempt.expires <= .now { return try login(id, attempt, status: "expired") }
                snapshots[node] = [.preview(.loggedIn)]
                return try login(id, attempt, status: "completed")
            }
            return try login(id, attempt, status: "pending", showCode: true)
        }
    }
}
#endif

private extension Node {
    var canRestoreGitHubLogin: Bool {
        isCloud && (tools?.isEmpty != false || tools?.contains { $0.id == "github" && $0.state == .loggedOut } == true)
    }
}

@MainActor final class DeviceToolsController: ObservableObject {
    struct Context {
        let node: String
        let read: () -> Node?
        let online: () -> Bool
        let client: () async throws -> any DeviceToolsClient
        let apply: ([DeviceTool], Bool) -> Void
        var signedIn: () -> Void = {}
    }
    enum Dialog { case login, disconnect }
    @Published private(set) var dialog: Dialog?
    enum Progress { case fetching, confirming, reconnecting }
    @Published private(set) var progress = Progress.fetching
    @Published private(set) var code: String?
    @Published private(set) var failure: DeviceToolFailure?
    @Published private(set) var disconnecting = false
    private(set) var presentation: UUID?

    private final class Attempt {
        let context: Context
        let tool: String
        let limit: Date
        let monotonicLimit: ContinuousClock.Instant
        var deadline: Date
        var client: (any DeviceToolsClient)?
        var session: String?
        init(context: Context, tool: String, now: Date, monotonic: ContinuousClock.Instant) {
            self.context = context; self.tool = tool
            limit = now.addingTimeInterval(300); deadline = limit; monotonicLimit = monotonic.advanced(by: .seconds(300))
        }
    }
    private var context: Context?
    private var attempt: Attempt?
    private var bootstrap: Task<Void, Never>?
    private var didBootstrap = false
    private var poll: Task<Void, Never>?
    private var timer: Task<Void, Never>?
    private var disconnect: Task<Void, Never>?
    private var foreground = true
    private let now: () -> Date
    private let monotonic: () -> ContinuousClock.Instant
    init(now: @escaping () -> Date = { .now }, monotonic: @escaping () -> ContinuousClock.Instant = { .now }) {
        self.now = now; self.monotonic = monotonic
    }

    func attach(_ id: UUID, context: Context) {
        if presentation == id { return }
        detach()
        presentation = id; self.context = context; didBootstrap = false
        reconcile()
    }
    func detach(_ id: UUID? = nil) {
        guard id == nil || presentation == id else { return }
        // A cloud detail subtree can be rebuilt during SSE grant reconciliation.
        // Only an explicit close or account teardown cancels its remote login.
        if id != nil, context?.read()?.isCloud == true { attempt?.session = nil }
        close()
        bootstrap?.cancel(); bootstrap = nil
        context = nil; presentation = nil
    }
    func reconcile() {
        guard let context, let id = presentation else { return }
        guard let node = context.read(), node.id == context.node, node.showsDeviceTools else { detach(); return }
        if let attempt, node.tools?.contains(where: { $0.id == attempt.tool && $0.state == .loggedIn }) == true {
            succeed(attempt)
            return
        }
        guard context.online() else {
            if bootstrap?.isCancelled == false && attempt == nil { didBootstrap = false }
            bootstrap?.cancel(); bootstrap = nil
            poll?.cancel(); poll = nil; code = nil
            if attempt != nil { progress = .reconnecting }
            return
        }
        if foreground, let attempt, poll == nil, check(attempt) {
            progress = attempt.session == nil ? .fetching : .confirming
            schedule(attempt, after: .zero)
        }
        let restore = node.canRestoreGitHubLogin
        guard attempt == nil, node.tools?.isEmpty != false || restore, !didBootstrap, foreground else { return }
        didBootstrap = true
        bootstrap = Task { [weak self] in
            await recoverRead { [weak self] in
                guard self?.presentation == id, context.online() else { return true }
                let client = try await context.client()
                try Task.checkCancellation()
                if restore, let response: DeviceToolLogin = try? await Self.read(client, .status("current"), node.id),
                   !Task.isCancelled, let self, self.presentation == id, self.dialog == nil, context.online(),
                   let latest = context.read(), latest.id == node.id, latest.canRestoreGitHubLogin,
                   response.tool == "github", response.node_id == node.id, response.validSessionID,
                   response.status == "pending" || response.status == "completed" {
                    let a = Attempt(context: context, tool: response.tool, now: self.now(), monotonic: self.monotonic())
                    a.client = client
                    self.attempt = a
                    self.progress = .confirming
                    self.dialog = .login
                    self.accept(response, a)
                    return true
                }
                guard !Task.isCancelled, context.read()?.tools?.isEmpty != false else { return true }
                let receipt: DeviceToolsReceipt = try await Self.read(client, .list, node.id)
                guard !Task.isCancelled, self?.presentation == id, context.online(), receipt.node_id == node.id else { return true }
                context.apply(receipt.tools, true)
                return true
            }
        }
    }
    func setForeground(_ active: Bool) {
        guard foreground != active else { return }
        foreground = active
        if !active {
            poll?.cancel(); poll = nil; code = nil
            if attempt?.session != nil { progress = .confirming }
        } else {
            reconcile()
        }
    }
    func begin(_ id: UUID, _ tool: DeviceTool) {
        guard presentation == id, dialog == nil, foreground, let context, context.online(),
              let current = context.read()?.tools?.first(where: { $0.id == tool.id }) else { return }
        bootstrap?.cancel(); bootstrap = nil
        if current.canDisconnect { dialog = .disconnect }
        else if current.canSignIn { start(context, tool: current.id) }
    }
    func retry(_ id: UUID) {
        guard presentation == id, foreground, dialog == .login, failure != nil, let context, context.online(),
              let current = context.read()?.tools?.first(where: { $0.canSignIn }) else { return }
        start(context, tool: current.id)
    }
    private func start(_ context: Context, tool: String) {
        progress = .fetching; failure = nil; dialog = .login
        let a = Attempt(context: context, tool: tool, now: now(), monotonic: monotonic())
        attempt = a
        armTimer(a)
        // Do not cancel start in flight: its response may be the only way to release the session.
        Task { [weak self] in
            do {
                let client = try await context.client()
                guard self?.attempt === a else { return }
                guard context.online() else { throw DeviceToolFailure.offline }
                guard self?.check(a) == true else { return }
                a.client = client
                let response: DeviceToolLogin = try await Self.read(client, .start(tool), context.node)
                if let self, self.attempt === a { self.accept(response, a) }
                else if Self.matches(response, a), response.status == "pending" { Self.release(a, response.session_id) }
            } catch {
                if self?.attempt === a { self?.fail(Self.failure(error)) }
            }
        }
    }
    private static func matches(_ response: DeviceToolLogin, _ a: Attempt) -> Bool {
        response.validSessionID && response.node_id == a.context.node && response.tool == a.tool &&
            (a.session == nil || a.session == response.session_id)
    }
    private func accept(_ response: DeviceToolLogin, _ a: Attempt) {
        guard attempt === a else { return }
        guard Self.matches(response, a) else { fail(.retry); return }
        if response.status == "pending" { a.session = response.session_id }
        guard let node = a.context.read(), node.id == a.context.node, node.showsDeviceTools else { detach(); return }
        guard check(a, requireOnline: false) else { return }
        guard response.flow == "device_code", let expiry = response.expiry,
              !response.hasChallenge || response.challenge != nil else { fail(.retry); return }
        switch response.status {
        case "completed":
            guard let tools = response.tools, tools.contains(where: { $0.id == a.tool && $0.state == .loggedIn }) else { fail(.retry); return }
            succeed(a, tools: tools)
        case "expired": fail(.expired)
        case "failed": fail(response.failure)
        case "canceled": fail(.retry)
        case "pending":
            a.deadline = min(a.deadline, expiry)
            armTimer(a)
            guard check(a) else { return }
            if progress == .reconnecting { progress = .confirming }
            let nextCode = foreground ? response.challenge : nil
            if code != nextCode { code = nextCode }
            if foreground { schedule(a, after: code == nil ? .milliseconds(600) : .milliseconds(1800)) }
        default: fail(.retry)
        }
    }
    private func check(_ a: Attempt, requireOnline: Bool = true) -> Bool {
        guard attempt === a else { return false }
        guard !requireOnline || a.context.online() else { poll = nil; code = nil; progress = .reconnecting; return false }
        guard now() < a.deadline, monotonic() < a.monotonicLimit else { fail(.expired); return false }
        return true
    }
    private func schedule(_ a: Attempt, after delay: Duration) {
        guard let session = a.session, let client = a.client else { return }
        poll = Task { [weak self] in
            do {
                try await Task.sleep(for: delay)
                guard self?.check(a) == true else { return }
                let response: DeviceToolLogin = try await Self.read(client, .status(session), a.context.node)
                guard !Task.isCancelled || response.status == "completed" else { return }
                self?.accept(response, a)
            } catch {
                guard !Task.isCancelled, let self, self.attempt === a else { return }
                let reason = Self.failure(error)
                if [.offline, .timeout, .unavailable].contains(reason) || error is URLError {
                    self.code = nil; self.progress = .reconnecting
                    self.schedule(a, after: .seconds(2))
                } else { self.fail(reason) }
            }
        }
    }
    private func armTimer(_ a: Attempt) {
        timer?.cancel()
        let remaining = min(monotonic().duration(to: a.monotonicLimit), .seconds(a.deadline.timeIntervalSince(now())))
        timer = Task { [weak self] in
            do { try await Task.sleep(for: remaining) } catch { return }
            guard self?.attempt === a else { return }
            self?.fail(.expired)
        }
    }
    private static func release(_ a: Attempt, _ session: String) {
        guard let client = a.client else { return }
        Task { _ = try? await client.request(.cancel(session), node: a.context.node) }
    }
    private func succeed(_ a: Attempt, tools: [DeviceTool]? = nil) {
        a.session = nil
        close()
        if let tools { a.context.apply(tools, false) }
        a.context.signedIn()
    }
    private func invalidate() {
        let prior = attempt; attempt = nil
        code = nil; poll?.cancel(); poll = nil; timer?.cancel(); timer = nil
        if let prior, let session = prior.session { Self.release(prior, session) }
    }
    private func fail(_ error: DeviceToolFailure) { invalidate(); failure = error }
    func close(_ id: UUID? = nil) {
        guard id == nil || presentation == id else { return }
        if dialog == .login { bootstrap = nil }
        invalidate(); disconnect?.cancel(); disconnect = nil
        dialog = nil; disconnecting = false; failure = nil
    }
    func confirmDisconnect(_ id: UUID) {
        guard presentation == id, foreground, dialog == .disconnect, !disconnecting, let context, context.online(),
              let tool = context.read()?.tools?.first(where: { $0.canDisconnect }) else { return }
        change(context, id, .disconnect(tool.id))
    }
    func manage(_ id: UUID, _ tool: DeviceTool, install: Bool) {
        guard presentation == id, foreground, dialog == nil, !disconnecting, let context, context.online(),
              tool.manageable == true, context.read()?.tools?.contains(tool) == true else { return }
        change(context, id, .manage(tool.id, install: install))
    }
    private func change(_ context: Context, _ id: UUID, _ route: DeviceToolsRoute) {
        bootstrap?.cancel()
        let previous = context.read()?.tools
        failure = nil; disconnecting = true
        disconnect = Task { [weak self] in
            do {
                let client = try await context.client()
                try Task.checkCancellation()
                guard context.online() else { throw DeviceToolFailure.offline }
                let receipt: DeviceToolsReceipt = try await Self.read(client, route, context.node)
                guard !Task.isCancelled, self?.presentation == id, context.online() else { return }
                guard receipt.node_id == context.node else { throw DeviceToolFailure.retry }
                self?.close()
                if previous == context.read()?.tools { context.apply(receipt.tools, false) }
            } catch {
                guard !Task.isCancelled, self?.presentation == id else { return }
                self?.failure = Self.failure(error); self?.disconnecting = false
            }
        }
    }
    func copyCode(_ id: UUID, state: AppState) {
        guard presentation == id, foreground, let a = attempt, check(a), let code else { return }
        let expiry = min(a.deadline, now().addingTimeInterval(60))
        state.copyText(code, expiresAt: expiry)
    }
    func openAuthorization(_ id: UUID, preview: Bool, open: (URL) -> Void) {
        guard presentation == id, foreground, let a = attempt, check(a), code != nil, let session = a.session else { return }
        if preview {
            a.client?.authorizePreview(session)
            poll?.cancel(); schedule(a, after: .zero)
        } else if let url = URL(string: DeviceToolLogin.authorizationPage) { open(url) }
    }
    static func read<T: Decodable>(_ client: any DeviceToolsClient, _ route: DeviceToolsRoute, _ node: String) async throws -> T {
        // Don't retain decoder diagnostics; they may reference a challenge.
        let data = try await client.request(route, node: node)
        guard let value = try? JSONDecoder().decode(T.self, from: data) else { throw DeviceToolFailure.retry }
        return value
    }
    private static func failure(_ error: Error) -> DeviceToolFailure {
        if let error = error as? DeviceToolFailure { return error }
        if case SkiffError.http(let status, let code) = error { return .http(status, code: code) }
        if case SkiffError.expired = error { return .forbidden }
        if (error as? URLError)?.code == .timedOut { return .timeout }
        return .retry
    }
}

struct DeviceToolsSection: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @ObservedObject var controller: DeviceToolsController
    @Environment(\.scenePhase) private var scenePhase
    @State private var presentation = UUID()
    @State private var authorizationURL: URL?
    @State private var picker = false
    @State private var removal: DeviceTool?
    private var addLabel: String { p.text("添加第三方工具", "Add third-party tool") }
    let node: Node

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            let tools = node.tools ?? []
            let added = tools.filter(\.added)
            let available = tools.filter { $0.manageable == true && !$0.added }
            HStack(spacing: 0) {
                DeviceHelpHeading(title: p.text("第三方工具", "Third-Party Tools"),
                label: p.text("第三方工具使用说明", "About third-party tools"),
                question: p.text("第三方工具有什么用？", "What do third-party tools do?"),
                message: p.text("连接后，派派可以在这台电脑上按你授权的范围使用 GitHub 等第三方服务。", "Once connected, Pai can use services like GitHub on this computer within the permissions you grant."),
                identifier: "device-tools-heading")
                Spacer(minLength: 8)
                if tools.contains(where: { $0.manageable == true }) {
                    Button { picker = true } label: { SectionAddIcon() }
                        .buttonStyle(.plain).accessibilityLabel(addLabel)
                        .accessibilityIdentifier("device-tool-add")
                        .disabled(!node.online || controller.disconnecting)
                }
            }
            .padding(.horizontal, 2)
            .sheet(isPresented: $picker) {
                NavigationStack {
                    List {
                        if available.isEmpty { Text(p.text("暂无可添加的工具", "No tools to add")) }
                        ForEach(available, id: \.id) { tool in
                            Button {
                                picker = false
                                controller.manage(presentation, tool, install: true)
                            } label: {
                                HStack {
                                    githubIcon
                                    Text(tool.name ?? tool.id).foregroundStyle(SkiffTheme.ink)
                                    Spacer()
                                    Text(p.text("添加", "Add"))
                                }
                            }
                            .accessibilityIdentifier("device-tool-install")
                            .disabled(!node.online)
                        }
                    }
                    .navigationTitle(addLabel).navigationBarTitleDisplayMode(.inline)
                    .toolbar { ToolbarItem(placement: .topBarTrailing) { SkiffSheetButton(.close) { picker = false } } }
                }.presentationDetents([.medium, .large])
            }
            if !added.isEmpty {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(added, id: \.id) { tool in
                        if tool.id != added.first?.id { SkiffHairlineDivider() }
                        row(tool)
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .padding(.horizontal, 14).padding(.vertical, 6).linearPanel(width: 0)
            }
            if controller.dialog == nil, let failure = controller.failure {
                Text(failure.message(p)).font(.footnote).foregroundStyle(.red)
            }
        }
        .alert(p.text("移除工具？", "Remove tool?"), isPresented: Binding(get: { removal != nil }, set: { if !$0 { removal = nil } }), presenting: removal) { tool in
            Button(p.text("移除", "Remove"), role: .destructive) { controller.manage(presentation, tool, install: false) }
                .accessibilityIdentifier("device-tool-remove-confirm")
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { _ in Text(p.text("将断开此设备上的连接并移除工具。", "This disconnects and removes the tool on this device.")) }
        .onAppear { state.attachDeviceTools(presentation, node: node.id) }
        .onDisappear { controller.detach(presentation) }
        .onChange(of: state.deviceToolsOnline(node)) { _, _ in controller.reconcile() }
        .sheet(isPresented: Binding(get: { controller.presentation == presentation && controller.dialog == .login },
                                    set: { if !$0 { controller.close(presentation) } })) {
            modal.interactiveDismissDisabled(true).presentationDetents([.height(300), .large])
                .onChange(of: controller.dialog) { _, value in if value == nil { authorizationURL = nil } }
                .presentationDragIndicator(.visible)
        }
        .alert(p.text("断开 GitHub？", "Disconnect GitHub?"), isPresented: Binding(
            get: { controller.presentation == presentation && controller.dialog == .disconnect && !controller.disconnecting },
            set: { visible in
                guard !visible, !controller.disconnecting else { return }
                Task { @MainActor in
                    if controller.dialog == .disconnect, !controller.disconnecting { controller.close(presentation) }
                }
            }
        )) {
            Button(p.text("取消", "Cancel"), role: .cancel) {}
                .accessibilityIdentifier("device-tool-close")
            Button(p.text("断开", "Disconnect"), role: .destructive) { controller.confirmDisconnect(presentation) }
                .accessibilityIdentifier("device-tool-disconnect-confirm")
        } message: {
            Text(controller.failure?.message(p) ?? p.text("仅在此设备上退出 GitHub。", "This signs out of GitHub on this device only."))
        }
    }

    private var githubIcon: some View {
        Image("ServiceGitHub").foregroundStyle(SkiffTheme.ink).accessibilityHidden(true)
    }

    private func row(_ tool: DeviceTool) -> some View {
        HStack(spacing: 8) {
            if tool.id == "github" {
                githubIcon
            } else {
                Image(systemName: "powerplug").font(.system(size: 17)).foregroundStyle(SkiffTheme.muted).accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text(tool.id == "github" ? "GitHub" : (tool.name ?? "").isEmpty ? p.text("未知工具", "Unknown tool") : (tool.name ?? ""))
                    .font(.system(size: 14, weight: .medium)).lineLimit(1)
                HStack(spacing: 5) {
                    if tool.state == .loggedIn {
                        Circle().fill(SkiffTheme.success).frame(width: 6, height: 6).accessibilityHidden(true)
                    }
                    Text(label(tool)).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
                        .accessibilityIdentifier(tool.id == "github" ? "device-tool-github-status" : "device-tool-status")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if node.online, tool.status == "install_failed" {
                Button(p.text("重试", "Retry")) { controller.manage(presentation, tool, install: true) }
            }
            if node.online, tool.canDisconnect || tool.canSignIn {
                Button(tool.canDisconnect ? p.text("断开", "Disconnect") : p.text("远程登录", "Remote sign in")) {
                    controller.begin(presentation, tool)
                }
                .buttonStyle(SkiffSecondaryButtonStyle(compact: true, ghost: tool.canDisconnect))
                .fixedSize(horizontal: true, vertical: false)
                .accessibilityIdentifier(tool.canDisconnect ? "device-tool-disconnect" : "device-tool-sign-in")
            }
            if node.online, tool.manageable == true, tool.status != "installing" {
                Menu {
                    Button(p.text("移除", "Remove"), role: .destructive) { removal = tool }
                        .accessibilityIdentifier("device-tool-remove")
                } label: { Image(systemName: "ellipsis").frame(width: 44, height: 44) }
                    .accessibilityLabel(p.text("更多", "More")).accessibilityIdentifier("device-tool-more")
                    .padding(.trailing, -12)
            }
        }.disabled(controller.disconnecting)
    }

    private func label(_ tool: DeviceTool) -> String {
        if tool.status == "installing" { return p.text("安装中…", "Installing…") }
        if tool.status == "install_failed" { return p.text("安装失败", "Installation failed") }
        switch tool.state {
        case .loggedIn:
            let account = tool.account_label?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return account.isEmpty ? p.text("已登录", "Signed in") : "@" + account
        case .loggedOut: return p.text("未登录", "Signed out")
        case .notInstalled, .unknown: return p.text("状态未知", "Status unknown")
        }
    }

    private var modal: some View {
        DeviceLoginForm(title: p.text("登录 GitHub", "Sign in to GitHub"), icon: Image("ServiceGitHub"),
                        prefix: "device-tool", busy: controller.disconnecting, cancel: { controller.close(presentation) }) {
            if let failure = controller.failure {
                Text(failure.message(p)).foregroundStyle(SkiffTheme.danger)
                Button(p.text("重试", "Try again")) { controller.retry(presentation) }
                    .buttonStyle(SkiffSecondaryButtonStyle())
            } else if scenePhase == .active, let code = controller.code {
                Text(p.text("复制设备码，在 GitHub 授权页输入后返回。", "Copy the code, enter it on GitHub, then return here."))
                DeviceLoginCode(code: code, title: p.text("复制设备码", "Copy code"), prefix: "device-tool") {
                    controller.copyCode(presentation, state: state)
                }
                DeviceLoginButton(title: p.text("前往 GitHub 授权", "Continue to GitHub")) {
                    controller.openAuthorization(presentation, preview: state.preview) { authorizationURL = $0 }
                }
                .accessibilityIdentifier("device-tool-authorize")
                DeviceLoginProgress(text: p.text("等待授权…", "Waiting for authorization…"))
            } else {
                switch controller.progress {
                case .fetching: DeviceLoginProgress(text: p.text("正在获取授权码…", "Getting an authorization code…"))
                case .confirming: DeviceLoginProgress(text: p.text("正在确认授权…", "Confirming authorization…"))
                case .reconnecting: DeviceLoginProgress(text: p.text("等待重新连接…", "Waiting to reconnect…"))
                }
            }
        }
        .skiffSheetNavigation(background: SkiffTheme.floatingBg)
        .sheet(isPresented: Binding(get: { authorizationURL != nil }, set: { if !$0 { authorizationURL = nil } })) {
            if let authorizationURL { GitHubBrowser(url: authorizationURL) }
        }
    }
}

struct DeviceLoginForm<Content: View>: View {
    @EnvironmentObject private var p: Preferences
    let title: String
    let icon: Image
    let prefix: String
    var busy = false
    let cancel: () -> Void
    @ViewBuilder let content: () -> Content

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 15, content: content)
                .font(.system(size: 14)).foregroundStyle(SkiffTheme.ink)
                .frame(maxWidth: 500, alignment: .leading).padding(20).frame(maxWidth: .infinity)
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                HStack(spacing: 7) {
                    icon.resizable().scaledToFit().frame(width: 20, height: 20)
                        .foregroundStyle(SkiffTheme.ink).accessibilityHidden(true)
                    Text(title).font(.headline).lineLimit(1).minimumScaleFactor(0.7)
                }.accessibilityAddTraits(.isHeader)
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button(p.text("取消", "Cancel"), action: cancel)
                    .environment(\.isEnabled, !busy).accessibilityIdentifier(prefix + "-close")
            }
        }
    }
}

struct DeviceLoginCode: View {
    let code: String
    let title: String
    let prefix: String
    let copy: () -> Void

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 12) { label; copyButton }
            VStack(alignment: .leading, spacing: 8) { label; copyButton }
        }
    }

    private var label: some View {
        Text(code).font(.system(size: 20, weight: .semibold, design: .monospaced)).privacySensitive()
            .frame(minWidth: 126, alignment: .leading) // Reserve ten monospaced characters.
            .accessibilityIdentifier(prefix + "-code")
    }
    private var copyButton: some View {
        Button(title, action: copy)
            .buttonStyle(SkiffSecondaryButtonStyle(ghost: true)).accessibilityIdentifier(prefix + "-copy")
    }
}

struct DeviceLoginButton: View {
    @EnvironmentObject private var p: Preferences
    let title: String
    let action: () -> Void

    var body: some View {
        Button(action: action) { Text(title).frame(minWidth: p.chinese ? 120 : 140) }
            .buttonStyle(SkiffPrimaryButtonStyle())
    }
}

struct DeviceLoginProgress: View {
    let text: String
    var body: some View {
        HStack(spacing: 8) { ProgressView().controlSize(.small); Text(text).foregroundStyle(SkiffTheme.muted) }
    }
}
