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
    var name: String?
    var revision: String?
    var ready: Bool { status == "ready" }
    private var login: Bool { id == "oauth_" + provider && Self.logins.contains { $0.0 == provider } }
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
    var chat_inherited: Bool?
    var exec_inherited: Bool?
}
struct CloudModel: Decodable, Identifiable {
    let id: String
    var thinking: [String]?
}
enum CloudTarget: Equatable {
    case chat, exec, bot(String)

    var path: String {
        switch self {
        case .chat, .exec: "/cloud/preferences"
        case .bot(let id): "/bots/" + HTTPClient.segment(id)
        }
    }
}
enum CloudFailure: String, Error {
    case authRequired = "CLI_AUTH_REQUIRED"
    case notFound = "CLI_NOT_FOUND"
    case modelUnavailable = "CLI_MODEL_UNAVAILABLE"
    case quotaExhausted = "CLI_QUOTA_EXHAUSTED"
    case setupRequired = "CLOUD_AGENT_SETUP_REQUIRED"
    case invalidSelection = "INVALID_CLOUD_SELECTION"
    case agentMissing = "CLOUD_ACCOUNT_NOT_FOUND"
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
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws

}

extension Repository: CloudClient {
    private static var cloudPath: String { base + "/cloud/agents" }
    func cloudAgents() async throws -> CloudCatalog { try await get(Self.cloudPath) }
    func cloudModels(_ id: String, refresh: Bool = false) async throws -> [CloudModel] {
        struct Result: Decodable { let id: String; let models: [CloudModel] }
        let result: Result = try await get(Self.cloudPath + "?" + HTTPClient.form(["account_id": id]) + (refresh ? "&refresh=1" : ""))
        guard result.id == id else { throw CloudFailure.invalidSelection }
        return result.models
    }
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws {
        let fields: Any = value.map { $0.fields as Any } ?? NSNull()
        try await change(Self.base + target.path, "PATCH", [target == .exec ? "exec" : "chat": fields])
    }

}

#if DEBUG
@MainActor final class PreviewCloudClient: CloudClient {
    private(set) var catalog: CloudCatalog
    private(set) var modelReads = 0
    private let systemChat: CloudSelection?

    init(configured: Bool = true) {
        let accounts = ["openai-codex", "anthropic", "google"].map {
            CloudAccount(id: "oauth_" + $0, provider: $0, status: "ready")
        }
        systemChat = configured ? .init(account_id: "oauth_google", model: "gemini-pro") : nil
        catalog = .init(accounts: accounts, chat: systemChat, chat_inherited: true, exec_inherited: true)
        if ProcessInfo.processInfo.arguments.contains("--preview-engine-choices") {
            let shared = ProcessInfo.processInfo.arguments.contains("--preview-engine-shared")
            let aliases = shared ? ["Studio API"] : ["Studio · Collaborative Research and Engineering", "Design"]
            for (index, alias) in aliases.enumerated() {
                catalog.accounts.append(.init(id: "key_\(index)", provider: "openai-completions", status: "ready",
                                              name: alias, revision: "fixture"))
            }
            catalog.chat = .init(account_id: "key_0", model: "demo-large")
            catalog.chat_inherited = false; catalog.exec_inherited = false
            catalog.exec = shared ? .init(account_id: "key_0", model: "demo-small") : .init(account_id: "key_1", model: "demo-large")
        }
    }
    var setup: CloudSetup {
        .init(auth_mode: "platform_managed", user_managed_models: false, setup_required: catalog.chat == nil, logged_in_count: catalog.accounts.count)
    }
    func cloudAgents() async throws -> CloudCatalog { catalog }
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
        if a.key { return [.init(id: "demo-small"), .init(id: "demo-large")] }
        let prefix = a.provider == "google" ? "gemini" : a.provider
        return [.init(id: prefix + "-pro", thinking: ["low", "medium", "high"]), .init(id: prefix + "-fast")]
    }
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws {
        if target == .chat { catalog.chat = value ?? systemChat; catalog.chat_inherited = value == nil }
        if target == .exec { catalog.exec = value; catalog.exec_inherited = value == nil }
    }

}
#endif

// Owned by one AppState (fixed gateway). A session change drops all entries.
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
                case .authRequired, .agentMissing, .invalidSelection, .accountChanged,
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
