import Foundation

// Keep the wire value open: a newer server may send more engines than this build knows.
struct CloudEngine: RawRepresentable, Codable, Hashable {
    let rawValue: String
    static let codex = Self(rawValue: "codex")
    static let claude = Self(rawValue: "claude")
    static let gemini = Self(rawValue: "gemini")
    static let agy = Self(rawValue: "agy")
    static let zcode = Self(rawValue: "zcode")
    static let copilot = Self(rawValue: "copilot")
    static let cursor = Self(rawValue: "cursor")
    static let kimi = Self(rawValue: "kimi")
    static let standard: [Self] = [.codex, .claude, .gemini, .agy, .zcode, .copilot, .cursor, .kimi]

    var title: String {
        switch self {
        case .codex: "Codex"
        case .claude: "Claude Code"
        case .gemini: "Gemini CLI"
        case .agy: "Agy"
        case .zcode: "ZCode"
        case .copilot: "GitHub Copilot CLI"
        case .cursor: "Cursor CLI"
        case .kimi: "Kimi Code CLI"
        default: rawValue
        }
    }
}

struct CloudSelection: Codable, Equatable {
    var account_id: String
    var model: String
    var thinking: String?
    var fields: [String: String] {
        var result = ["account_id": account_id, "model": model]
        result["thinking"] = thinking
        return result
    }
}

struct CloudSetup: Codable, Equatable {
    var auth_mode: String
    var user_managed_models: Bool
    var setup_required: Bool
    var logged_in_count: Int
    var needsSetup: Bool { user_managed_models && setup_required }
}

// A missing delta field is different from an explicit JSON null.
enum CloudSetupPatch: Decodable {
    case absent, value(CloudSetup?)

    init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        self = .value(try container.decodeNil() ? nil : container.decode(CloudSetup.self))
    }

    func applying(to previous: CloudSetup?) -> CloudSetup? {
        switch self {
        case .absent: previous
        case .value(let setup): setup
        }
    }
}

extension KeyedDecodingContainer {
    func decode(_ type: CloudSetupPatch.Type, forKey key: Key) throws -> CloudSetupPatch {
        guard contains(key) else { return .absent }
        return try decodeIfPresent(type, forKey: key) ?? .value(nil)
    }
}

struct CloudAccount: Decodable, Identifiable {
    static let logins = [("openai-codex", "ChatGPT"), ("anthropic", "Claude"), ("github-copilot", "GitHub Copilot"),
                         ("kimi-coding", "Kimi Code"), ("xai", "xAI"), ("openrouter", "OpenRouter"), ("google", "Google")]
    static let providers = [("deepseek", "DeepSeek"), ("qwen", "Qwen"), ("zai", "Z.AI"), ("minimax", "MiniMax"),
                            ("google", "Google Gemini"), ("openai", "OpenAI"), ("anthropic", "Anthropic"), ("openrouter", "OpenRouter"),
                            ("openai-completions", "OpenAI · Completions"), ("anthropic-messages", "Anthropic · Messages")]
    let id: String
    var provider: String
    var status: String
    var methods: [String]?
    var name: String?
    var model: String?
    var base_url: String?
    var revision: String?
    var added: Bool?
    var quota: AgentQuota?
    var ready: Bool { status == "ready" }
    private var login: Bool { id == "oauth_" + provider && Self.logins.contains { $0.0 == provider } }
    var linked: Bool { login && (ready || status == "reauth" || (status == "unavailable" && added == true)) }
    var loginMethods: [String] {
        login ? ["device_code", "browser", "copy_code"].filter { methods?.contains($0) == true } : []
    }
    var usable: Bool { ready && (key || login) }
    var key: Bool { id.hasPrefix("key_") }
    var displayName: String {
        if let name = name?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty { return name }
        return key ? Self.providers.first { $0.0 == provider }?.1 ?? "API Key" : title
    }
    var title: String {
        if !key { return Self.logins.first { $0.0 == provider }?.1 ?? "—" }
        return [name, Self.providers.first { $0.0 == provider }?.1].compactMap { $0 }.joined(separator: " · ")
    }
}
struct CloudCatalog: Decodable {
    var accounts: [CloudAccount]
    var chat: CloudSelection?
    var exec: CloudSelection?
}
struct CloudModel: Decodable, Identifiable {
    let id: String
    var thinking: [String]?
}
enum CloudTarget: Equatable {
    case chat, exec, bot(String), session(String)

    var path: String {
        switch self {
        case .chat, .exec: "/cloud/preferences"
        case .bot(let id): "/bots/" + HTTPClient.segment(id)
        case .session(let id): "/sessions/" + HTTPClient.segment(id) + "/state"
        }
    }
}
struct CloudLoginSession: Decodable, CustomStringConvertible {
    // Keep session IDs, links, codes and instructions out of diagnostic interpolation.
    var description: String { "CloudLoginSession(\(status.rawValue))" }

    enum Status: String, Decodable {
        case pending, completed, failed, expired, canceled
    }
    enum Flow: String, Decodable { case device_code, callback_url, copy_code }

    let session_id: String
    var status: Status
    let expires_at: String
    var flow: Flow? = nil
    var auth_url: String? = nil
    var user_code: String? = nil

    var deadline: Date? {
        let format = ISO8601DateFormatter()
        format.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let fractional = format.date(from: expires_at) { return fractional }
        format.formatOptions = [.withInternetDateTime]
        return format.date(from: expires_at)
    }
    var browserURL: URL? {
        guard status == .pending, let auth_url, let parts = URLComponents(string: auth_url),
              parts.scheme?.lowercased() == "https", parts.host?.isEmpty == false,
              parts.user == nil, parts.password == nil else { return nil }
        return parts.url
    }
    var deviceCode: String? {
        guard status == .pending, flow == .device_code, let code = user_code?.trimmingCharacters(in: .whitespacesAndNewlines),
              !code.isEmpty else { return nil }
        return code
    }
    var pendingID: String? { status == .pending ? session_id : nil }

    static func validCallback(_ text: String) -> Bool { !text.isEmpty && text.utf8.count <= 8192 }
}

enum CloudFailure: String, Error {
    case authRequired = "CLI_AUTH_REQUIRED"
    case notFound = "CLI_NOT_FOUND"
    case modelUnavailable = "CLI_MODEL_UNAVAILABLE"
    case quotaExhausted = "CLI_QUOTA_EXHAUSTED"
    case setupRequired = "CLOUD_AGENT_SETUP_REQUIRED"
    case confirmLast = "LAST_CLOUD_AGENT_CONFIRM_REQUIRED"
    case platformManaged = "CLOUD_MODE_PLATFORM_MANAGED"
    case invalidCallback = "INVALID_CLI_CALLBACK"
    case invalidSelection = "INVALID_CLOUD_SELECTION"
    case loginMissing = "CLI_LOGIN_NOT_FOUND"
    case loginNotPending = "CLI_LOGIN_NOT_PENDING"
    case agentMissing = "CLOUD_ACCOUNT_NOT_FOUND"
    case testLimit = "CLOUD_TEST_LIMIT"
    case testFailed = "CLOUD_TEST_FAILED"
    case unavailable = "CLOUD_AGENT_UNAVAILABLE"
    case storeUnavailable = "CLOUD_STORE_UNAVAILABLE"
    case directoryEmpty = "CLOUD_DIRECTORY_EMPTY"
    case accountChanged = "CLOUD_ACCOUNT_CHANGED"
    case directoryFailed = "CLOUD_DIRECTORY_FAILED"
    case directoryDenied = "CLOUD_DIRECTORY_DENIED"
    case directoryUnsupported = "CLOUD_DIRECTORY_UNSUPPORTED"
}

@MainActor protocol CloudClient {
    func cloudAgents() async throws -> CloudCatalog
    func cloudModels(_ id: String, refresh: Bool) async throws -> [CloudModel]
    func discoverModels(_ fields: [String: String]) async throws -> [CloudModel]
    func startCloudLogin(_ id: String, method: String) async throws -> CloudLoginSession
    func cloudLogin(_ id: String) async throws -> CloudLoginSession
    func submitCloudCallback(_ id: String, callback: String) async throws -> CloudLoginSession
    func cancelCloudLogin(_ id: String) async throws -> CloudLoginSession
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws
    func saveKey(_ id: String?, fields: [String: Any]) async throws
    func testKey(_ id: String) async throws
    func removeCloudAgent(_ id: String, confirm: String?) async throws
}

extension Repository: CloudClient {
    private static var cloudPath: String { base + "/cloud/agents" }
    private func cloudLoginPath(_ id: String) throws -> String {
        guard id.range(of: "^[a-f0-9]{32}$", options: .regularExpression) != nil else { throw CloudFailure.loginMissing }
        return Self.cloudPath + "/login/" + id
    }
    func cloudAgents() async throws -> CloudCatalog { try await get(Self.cloudPath) }
    func discoverModels(_ fields: [String: String]) async throws -> [CloudModel] {
        struct Result: Decodable { let models: [CloudModel] }
        let result: Result = try await write(Self.cloudPath + "/discover", "POST", fields)
        return result.models
    }
    func cloudModels(_ id: String, refresh: Bool = false) async throws -> [CloudModel] {
        struct Result: Decodable { let id: String; let models: [CloudModel] }
        let result: Result = try await get(Self.cloudPath + "?" + HTTPClient.form(["account_id": id]) + (refresh ? "&refresh=1" : ""))
        guard result.id == id else { throw CloudFailure.invalidSelection }
        return result.models
    }
    func startCloudLogin(_ id: String, method: String) async throws -> CloudLoginSession {
        try await write(Self.cloudPath + "/" + HTTPClient.segment(id) + "/login/start", "POST", ["method": method])
    }
    func cloudLogin(_ id: String) async throws -> CloudLoginSession { try await get(cloudLoginPath(id)) }
    func submitCloudCallback(_ id: String, callback: String) async throws -> CloudLoginSession {
        guard CloudLoginSession.validCallback(callback) else { throw CloudFailure.invalidCallback }
        return try await write(cloudLoginPath(id) + "/callback", "POST", ["callback": callback])
    }
    func cancelCloudLogin(_ id: String) async throws -> CloudLoginSession {
        try await write(cloudLoginPath(id) + "/cancel", "POST")
    }
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws {
        let fields: Any = value.map { $0.fields as Any } ?? NSNull()
        try await change(Self.base + target.path, "PATCH", [target == .exec ? "exec" : "chat": fields])
    }
    func saveKey(_ id: String?, fields: [String: Any]) async throws {
        try await change(Self.cloudPath + (id.map { "/" + HTTPClient.segment($0) } ?? ""), id == nil ? "POST" : "PATCH", fields)
    }
    func testKey(_ id: String) async throws {
        try await change(Self.cloudPath + "/" + HTTPClient.segment(id) + "/test", "POST")
    }
    func removeCloudAgent(_ id: String, confirm: String?) async throws {
        try await change(Self.cloudPath + "/" + HTTPClient.segment(id) + (confirm.map { "?confirm=" + HTTPClient.segment($0) } ?? ""), "DELETE")
    }
}

#if DEBUG
@MainActor final class PreviewCloudClient: CloudClient {
    enum Mode { case onboarding, managed, platform }
    private let mode: Mode
    private(set) var catalog: CloudCatalog
    private var session: CloudLoginSession?
    private var failStorage = ProcessInfo.processInfo.arguments.contains("--preview-cloud-store-error")
    private var account = ""
    private var reads = 0
    private(set) var modelReads = 0
    private var expireNextLogin: Bool

    init(_ mode: Mode, expireNextLogin: Bool = false) {
        self.mode = mode
        self.expireNextLogin = expireNextLogin
        let accounts = CloudAccount.logins.compactMap { provider, _ -> CloudAccount? in
            if mode == .platform && provider != "google" { return nil }
            let methods: [String] = switch provider {
            case "openai-codex": ["browser", "device_code"]
            case "anthropic": ["browser", "copy_code"]
            case "openrouter", "google": ["browser"]
            default: ["device_code"]
            }
            let status = mode != .onboarding && provider == "google" ? "ready" :
                (provider == "anthropic" && ProcessInfo.processInfo.arguments.contains("--preview-cloud-reauth") ? "reauth" : "disconnected")
            return .init(id: "oauth_" + provider, provider: provider, status: status, methods: mode == .platform ? nil : methods, revision: "preview")
        }
        catalog = .init(accounts: accounts, chat: mode == .onboarding ? nil : .init(account_id: "oauth_google", model: "gemini-pro"))
        if ProcessInfo.processInfo.arguments.contains("--preview-cloud-quota"),
           let index = catalog.accounts.firstIndex(where: { $0.provider == "google" }) {
            catalog.accounts[index].quota = AgentQuota(scope: "user", windows: [
                .init(name: "5小时窗口", group: "Gemini Models", used_percent: 22),
                .init(name: "7天窗口", group: "Gemini Models", used_percent: 100)
            ])
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-engine-choices") {
            catalog.accounts[0].status = "ready"
            let shared = ProcessInfo.processInfo.arguments.contains("--preview-engine-shared")
            let aliases = shared ? ["Studio API"] : ["Studio · Collaborative Research and Engineering", "Design"]
            for (index, alias) in aliases.enumerated() {
                catalog.accounts.append(.init(id: "key_\(index)", provider: "openai-completions", status: "ready",
                                              name: alias, base_url: "https://example.invalid", revision: "fixture"))
            }
            catalog.chat = .init(account_id: "key_0", model: "demo-large")
            catalog.exec = shared ? .init(account_id: "key_0", model: "demo-small") : .init(account_id: "key_1", model: "demo-large")
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-cloud-pinned-key") {
            catalog.accounts.append(.init(id: "key_fixture", provider: "openai-completions", status: "ready",
                name: "Example", model: "demo-pinned", base_url: "https://denied.invalid", revision: "pinned"))
        }
    }
    var setup: CloudSetup {
        let ready = catalog.accounts.filter(\.ready)
        return .init(auth_mode: mode == .platform ? "platform_managed" : "user_cli", user_managed_models: mode != .platform,
                     setup_required: mode != .platform && !ready.contains { $0.id == catalog.chat?.account_id }, logged_in_count: ready.count)
    }
    func cloudAgents() async throws -> CloudCatalog { catalog }
    func discoverModels(_ fields: [String: String]) async throws -> [CloudModel] {
        try await Task.sleep(for: .milliseconds(500))
        switch fields["base_url"] {
        case "https://denied.invalid": throw CloudFailure.directoryDenied
        case "https://empty.invalid": return []
        default: return [.init(id: "demo-small"), .init(id: "demo-large")]
        }
    }
    func cloudModels(_ id: String, refresh: Bool = false) async throws -> [CloudModel] {
        guard let a = catalog.accounts.first(where: { $0.id == id && $0.ready }) else { throw CloudFailure.invalidSelection }
        modelReads += 1
        if ProcessInfo.processInfo.arguments.contains("--preview-model-retry") {
            if modelReads == 1 {
                try await Task.sleep(for: .seconds(8))
                throw CloudFailure.unavailable
            }
            if modelReads == 2 { return [] }
        }
        if let model = a.model, !model.isEmpty { return [.init(id: model)] }
        if a.provider == "openai-completions" { return try await discoverModels([:]) }
        let prefix = a.provider == "google" ? "gemini" : a.provider
        return [.init(id: prefix + "-pro", thinking: ["low", "medium", "high"]), .init(id: prefix + "-fast")]
    }
    func startCloudLogin(_ id: String, method: String) async throws -> CloudLoginSession {
        guard mode != .platform, catalog.accounts.contains(where: { $0.id == id && $0.methods?.contains(method) == true }) else { throw CloudFailure.platformManaged }
        if failStorage && id != "oauth_google" { failStorage = false; throw CloudFailure.storeUnavailable }
        account = id
        reads = 0
        let device = method == "device_code"
        let login = CloudLoginSession(session_id: UUID().uuidString, status: .pending,
            expires_at: ISO8601DateFormatter().string(from: Date().addingTimeInterval(300)),
            flow: device ? .device_code : method == "copy_code" ? .copy_code : .callback_url,
            auth_url: "https://example.invalid/", user_code: device ? "DEMO-CODE" : nil)
        session = login
        return login
    }
    private func finish(_ id: String, _ status: CloudLoginSession.Status) throws -> CloudLoginSession {
        guard var login = session, login.pendingID == id else { throw CloudFailure.loginMissing }
        login.status = status
        login.auth_url = nil
        login.user_code = nil
        session = login
        if status == .completed, let i = catalog.accounts.firstIndex(where: { $0.id == account }) { catalog.accounts[i].status = "ready" }
        return login
    }
    func cloudLogin(_ id: String) async throws -> CloudLoginSession {
        guard let session, session.session_id == id else { throw CloudFailure.loginMissing }
        if ProcessInfo.processInfo.arguments.contains("--preview-cloud-poll-error"), reads < 2 {
            reads += 1
            throw CloudFailure.unavailable
        }
        if ProcessInfo.processInfo.arguments.contains("--preview-cloud-pending") { return session }
        if expireNextLogin { expireNextLogin = false; return try finish(id, .expired) }
        reads += 1
        return session.deviceCode != nil && reads >= 3 ? try finish(id, .completed) : session
    }
    func submitCloudCallback(_ id: String, callback: String) async throws -> CloudLoginSession {
        guard CloudLoginSession.validCallback(callback), callback != "bad", session?.deviceCode == nil else { throw CloudFailure.invalidCallback }
        return try finish(id, .completed)
    }
    func cancelCloudLogin(_ id: String) async throws -> CloudLoginSession { try finish(id, .canceled) }
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws {
        guard mode != .platform else { throw CloudFailure.platformManaged }
        if target == .chat { catalog.chat = value }
        if target == .exec { catalog.exec = value }
    }
    func saveKey(_ id: String?, fields: [String: Any]) async throws {
        guard mode != .platform else { throw CloudFailure.platformManaged }
        let key = id ?? "key_" + UUID().uuidString
        if id == nil { catalog.accounts.append(.init(id: key, provider: "", status: "ready", revision: "preview")) }
        guard let i = catalog.accounts.firstIndex(where: { $0.id == key }) else { throw CloudFailure.agentMissing }
        var a = catalog.accounts[i]
        a.name = fields["name"] as? String ?? a.name
        a.provider = fields["provider"] as? String ?? a.provider
        a.model = fields["model"] as? String ?? a.model
        a.base_url = fields["base_url"] as? String ?? a.base_url
        if let enabled = fields["enabled"] as? Bool { a.status = enabled ? "ready" : "disabled" }
        a.revision = UUID().uuidString
        catalog.accounts[i] = a
    }
    func testKey(_ id: String) async throws {
        guard mode != .platform && catalog.accounts.contains(where: { $0.id == id && $0.ready && $0.key }) else { throw CloudFailure.unavailable }
    }
    func removeCloudAgent(_ id: String, confirm: String?) async throws {
        guard mode != .platform, let i = catalog.accounts.firstIndex(where: { $0.id == id }) else { throw CloudFailure.agentMissing }
        if let confirm, confirm != catalog.accounts[i].revision { throw CloudFailure.unavailable }
        if confirm == nil && (setup.logged_in_count <= 1 || catalog.chat?.account_id == id || catalog.exec?.account_id == id) { throw CloudFailure.confirmLast }
        if catalog.accounts[i].key { catalog.accounts.remove(at: i) } else { catalog.accounts[i].status = "disconnected" }
    }
}
#endif

// Owned by one AppState (fixed gateway). A session or management change drops all entries.
@MainActor final class CloudDirectory {
    struct Key: Hashable {
        let id: String
        let provider: String
        let revision: String?
        init(_ account: CloudAccount) {
            id = account.id; provider = account.provider; revision = account.revision
        }
    }
    struct Snapshot {
        let rows: [CloudModel]
        let at: ContinuousClock.Instant
        var fresh: Bool { at.duration(to: .now) < .seconds(60) }
    }
    private var snapshots: [Key: Snapshot] = [:]
    private var requests: [Key: Task<Snapshot, Error>] = [:]
    private var listing: Task<CloudCatalog, Error>?
    private var generation = 0

    func invalidateListing() {
        listing?.cancel(); listing = nil
    }

    func reset() {
        invalidateListing()
        for request in requests.values { request.cancel() }
        requests.removeAll()
        snapshots.removeAll()
    }

    func catalog(_ client: any CloudClient, refresh: Int) async throws -> CloudCatalog {
        if generation != refresh {
            invalidateListing()
            generation = refresh
        }
        if let listing { return try await listing.value }
        let task = Task {
            defer { if !Task.isCancelled { listing = nil } }
            let result = try await client.cloudAgents()
            try Task.checkCancellation()
            let active = Set(result.accounts.filter(\.ready).map(Key.init))
            snapshots = snapshots.filter { active.contains($0.key) }
            for (key, request) in requests where !active.contains(key) {
                request.cancel(); requests[key] = nil
            }
            return result
        }
        listing = task
        return try await task.value
    }

    func snapshot(_ key: Key) -> Snapshot? {
        guard let entry = snapshots[key], entry.at.duration(to: .now) < .seconds(300) else { return nil }
        return entry
    }

    func models(_ key: Key, client: any CloudClient, force: Bool = false) async throws -> Snapshot {
        if let request = requests[key] { return try await request.value }
        if !force, let entry = snapshot(key), entry.fresh { return entry }
        let task = Task {
            defer { if !Task.isCancelled { requests[key] = nil } }
            let rows: [CloudModel]
            do { rows = try await client.cloudModels(key.id, refresh: force) }
            catch {
                try Task.checkCancellation()
                switch error as? CloudFailure {
                case .authRequired, .agentMissing, .platformManaged, .invalidSelection, .accountChanged,
                     .directoryDenied, .directoryEmpty, .directoryUnsupported, .storeUnavailable: snapshots[key] = nil
                default: break
                }
                throw error
            }
            try Task.checkCancellation()
            let entry = Snapshot(rows: rows, at: .now)
            snapshots[key] = rows.isEmpty ? nil : entry
            return entry
        }
        requests[key] = task
        return try await task.value
    }
}
