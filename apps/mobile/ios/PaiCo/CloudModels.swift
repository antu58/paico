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
    let id: String
    let status: String
    let kind: String?
    let display_name: String?

    var usable: Bool {
        status == "ready" && !id.isEmpty && !(display_name?.isEmpty ?? true) && !(kind?.isEmpty ?? true)
    }
}

struct CloudThinking: Decodable, Equatable {
    let state: String
    var value: String?

    var resolved: String? {
        guard state == "explicit" || state == "auto", let value,
              !NodeAgent.thinkingLabel(value, chinese: false).isEmpty else { return nil }
        return value
    }
}

struct CloudEffective: Decodable, Equatable {
    let status: String
    let inherited: Bool
    let account_id: String
    let source_kind: String
    let source_display_name: String
    let model: String
    let thinking: CloudThinking
}

struct CloudCatalog: Decodable {
    var accounts: [CloudAccount]
    var chat: CloudSelection?
    var exec: CloudSelection?
    var chat_inherited: Bool?
    var exec_inherited: Bool?
    var catalog_revision: String?
    var effective_bot_chat: CloudEffective?
    var effective_exec: CloudEffective?

    func effective(_ target: CloudTarget) -> CloudEffective? {
        target == .exec ? effective_exec : effective_bot_chat
    }
}

struct CloudModel: Decodable, Identifiable {
    let id: String
    var thinking: [String]?
    var chat_thinking: CloudThinking?
    var exec_thinking: CloudThinking?
    var levels: [String] {
        (thinking ?? []).filter { !NodeAgent.thinkingLabel($0, chinese: false).isEmpty }
    }

    func resolution(_ target: CloudTarget) -> CloudThinking? {
        target == .exec ? exec_thinking : chat_thinking
    }

    func fixed(_ target: CloudTarget) -> Bool {
        let rule = resolution(target)
        return (thinking ?? []).isEmpty && (rule?.state == "unsupported" || rule == CloudThinking(state: "auto", value: "off"))
    }

    func verified(_ target: CloudTarget) -> Bool {
        guard let rule = resolution(target) else { return false }
        return fixed(target) || (!levels.isEmpty && ["explicit", "auto", "provider_default"].contains(rule.state))
    }

    func initial(_ target: CloudTarget, source: String, effective: CloudEffective?) -> CloudSelection {
        let same = effective?.account_id == source && effective?.model == id
        let value = same ? (effective?.status == "ready" ? effective?.thinking.resolved : nil) : resolution(target)?.resolved
        return CloudSelection(account_id: source, model: id, thinking: fixed(target) ? nil : value.flatMap { levels.contains($0) ? $0 : nil })
    }

    func accepts(_ target: CloudTarget, _ selection: CloudSelection) -> Bool {
        guard selection.model == id, verified(target) else { return false }
        return fixed(target) ? selection.thinking == nil : selection.thinking.map(levels.contains) == true
    }
}

enum CloudTarget: Hashable {
    case exec, bot(String)

    var path: String {
        switch self {
        case .exec: "/cloud/preferences"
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
    case conflict = "CLOUD_AGENT_CONFLICT"
    case nextRequired = "CLOUD_NEXT_DEFAULT_REQUIRED"
    case confirmationRequired = "CLOUD_DISABLE_ALL_CONFIRMATION_REQUIRED"
    case accountChanged = "CLOUD_ACCOUNT_CHANGED"
    case directoryFailed = "CLOUD_DIRECTORY_FAILED"
    case directoryDenied = "CLOUD_DIRECTORY_DENIED"
    case directoryUnsupported = "CLOUD_DIRECTORY_UNSUPPORTED"
}

struct ExecutionAgent: Decodable, Identifiable, Equatable {
    let id: String
    let kind: String
    let display_name: String
    var enabled: Bool
    var is_default: Bool
    var model: String
    var thinking: CloudThinking
    let status: String

    var effective: CloudEffective {
        .init(status: status, inherited: false, account_id: id, source_kind: kind,
              source_display_name: display_name, model: model, thinking: thinking)
    }
}

struct ExecutionDirectory: Decodable {
    let all_disabled: Bool
    let agents: [ExecutionAgent]

    func checked() throws -> Self {
        let active = agents.filter(\.enabled)
        guard Set(agents.map(\.id)).count == agents.count,
              agents.allSatisfy({ !$0.id.isEmpty && !$0.kind.isEmpty && !$0.display_name.isEmpty &&
                  ["ready", "invalid", "unverified"].contains($0.status) && (!$0.is_default || $0.enabled) }),
              active.filter(\.is_default).count == (active.isEmpty ? 0 : 1),
              !all_disabled || active.isEmpty else { throw CloudFailure.unavailable }
        return self
    }
}

enum ExecutionChange {
    case enable(String), makeDefault(String), disable(String), replace(String, String), disableLast(String), configure(CloudSelection)

    var fields: [String: Any] {
        switch self {
        case .enable(let id): ["account_id": id, "enabled": true]
        case .makeDefault(let id): ["account_id": id, "is_default": true]
        case .disable(let id): ["account_id": id, "enabled": false]
        case .replace(let id, let next): ["account_id": id, "enabled": false, "next_default_id": next]
        case .disableLast(let id): ["account_id": id, "enabled": false, "confirm_disable_all": true]
        case .configure(let value): value.fields
        }
    }
}

@MainActor protocol CloudClient {
    func executionAgents() async throws -> ExecutionDirectory
    func updateAgent(_ action: ExecutionChange) async throws
    func cloudAgents(_ target: CloudTarget) async throws -> CloudCatalog
    func cloudModels(_ id: String, refresh: Bool) async throws -> [CloudModel]
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws

}

extension Repository: CloudClient {
    func executionAgents() async throws -> ExecutionDirectory {
        let result: ExecutionDirectory = try await get(Self.cloudPath + "?view=execution")
        return try result.checked()
    }
    func updateAgent(_ action: ExecutionChange) async throws {
        try await change(Self.base + "/cloud/preferences", "PATCH", ["agent": action.fields])
    }

    private static var cloudPath: String { base + "/cloud/agents" }
    func cloudAgents(_ target: CloudTarget) async throws -> CloudCatalog {
        if case .bot(let id) = target {
            return try await get(Self.cloudPath + "?" + HTTPClient.form(["bot_id": id]))
        }
        return try await get(Self.cloudPath)
    }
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
    private(set) var catalogReads = 0
    private var bots: [String: CloudSelection] = [:]
    private var disabled = Set<String>()
    private var primary: String?
    private var choices: [String: CloudSelection] = [:]

    func executionAgents() async throws -> ExecutionDirectory {
        let first = primary ?? catalog.exec?.account_id ?? catalog.accounts.first?.id
        return .init(all_disabled: !disabled.isEmpty && disabled.count == catalog.accounts.count,
            agents: catalog.accounts.map { a in
                let value = choices[a.id] ?? (catalog.exec?.account_id == a.id ? catalog.exec : nil)
                let openAI = a.kind == "oauth_openai"
                let model = value?.model ?? (openAI ? "gpt-5.2" : a.kind == "api_key" ? "demo-small" : "gemini-fast")
                let effort = value?.thinking.map { CloudThinking(state: "explicit", value: $0) }
                    ?? (openAI ? CloudThinking(state: "auto", value: "off") : CloudThinking(state: "unsupported"))
                return ExecutionAgent(id: a.id, kind: a.kind!, display_name: a.display_name!, enabled: !disabled.contains(a.id),
                    is_default: first == a.id && !disabled.contains(a.id), model: model, thinking: effort, status: "ready")
            })
    }
    func updateAgent(_ action: ExecutionChange) async throws {
        switch action {
        case .enable(let id):
            if disabled.count == catalog.accounts.count { primary = id }
            disabled.remove(id)
        case .disable(let id), .disableLast(let id): disabled.insert(id)
        case .replace(let id, let next): disabled.insert(id); primary = next
        case .makeDefault(let id): primary = id
        case .configure(let value): choices[value.account_id] = value
        }
    }
    private let systemExec: CloudSelection?

    init(configured: Bool = true) {
        let accounts = [
            CloudAccount(id: "oauth_openai-codex", status: "ready", kind: "oauth_openai", display_name: "OpenAI"),
            CloudAccount(id: "oauth_google", status: "ready", kind: "oauth_google", display_name: "Google"),
            CloudAccount(id: "key_team", status: "ready", kind: "api_key", display_name: "Studio Research and Engineering · 72ad40cb")
        ]
        let systemChat: CloudSelection? = configured ? .init(account_id: "oauth_google", model: "gemini-pro", thinking: "medium") : nil
        systemExec = configured ? .init(account_id: "oauth_google", model: "gemini-fast") : nil
        catalog = .init(accounts: accounts, chat: systemChat, exec: systemExec, chat_inherited: true,
                        exec_inherited: true, catalog_revision: "fixture")
        if ProcessInfo.processInfo.arguments.contains("--preview-engine-choices") {
            let shared = ProcessInfo.processInfo.arguments.contains("--preview-engine-shared")
            let aliases = shared ? ["Studio API"] : ["Studio", "Design"]
            for (index, alias) in aliases.enumerated() {
                catalog.accounts.append(.init(id: "key_\(index)", status: "ready", kind: "api_key", display_name: alias))
            }
            catalog.chat = .init(account_id: "key_0", model: "demo-large")
            catalog.exec_inherited = false
            catalog.exec = shared ? .init(account_id: "key_0", model: "demo-small") : .init(account_id: "key_1", model: "demo-large")
        }
    }
    var setup: CloudSetup {
        .init(auth_mode: "platform_managed", user_managed_models: false, setup_required: catalog.chat == nil, logged_in_count: catalog.accounts.count)
    }
    func cloudAgents(_ target: CloudTarget) async throws -> CloudCatalog {
        catalogReads += 1
        var result = catalog
        func summary(_ value: CloudSelection?, inherited: Bool) -> CloudEffective {
            let account = catalog.accounts.first { $0.id == value?.account_id }
            return .init(status: value == nil ? "unconfigured" : "ready", inherited: inherited,
                         account_id: account?.id ?? "", source_kind: account?.kind ?? "", source_display_name: account?.display_name ?? "",
                         model: value?.model ?? "", thinking: value?.thinking.map { .init(state: "explicit", value: $0) }
                            ?? .init(state: value == nil ? "unknown" : "unsupported"))
        }
        result.effective_exec = summary(catalog.exec, inherited: catalog.exec_inherited == true)
        if case .bot(let id) = target {
            result.effective_bot_chat = summary(bots[id] ?? catalog.chat, inherited: bots[id] == nil)
        }
        return result
    }
    func cloudModels(_ id: String, refresh: Bool = false) async throws -> [CloudModel] {
        guard let a = catalog.accounts.first(where: { $0.id == id && $0.usable }) else { throw CloudFailure.invalidSelection }
        modelReads += 1
        if ProcessInfo.processInfo.arguments.contains("--preview-model-retry") && modelReads == 1 {
            throw CloudFailure.unavailable
        }
        let fixed = CloudThinking(state: "unsupported")
        if a.kind == "api_key" { return ["demo-small", "demo-large"].map { .init(id: $0, chat_thinking: fixed, exec_thinking: fixed) } }
        if a.kind == "oauth_openai" {
            return ["gpt-5.2", "gpt-5.1", "gpt-5-mini", "gpt-4.1", "gpt-4.1-mini"].map {
                .init(id: $0, thinking: ["off", "low", "medium", "high"], chat_thinking: .init(state: "provider_default"),
                      exec_thinking: .init(state: "auto", value: "off"))
            }
        }
        return [.init(id: "gemini-pro", thinking: ["low", "medium", "high"], chat_thinking: .init(state: "auto", value: "medium"),
                      exec_thinking: .init(state: "auto", value: "low")), .init(id: "gemini-fast", chat_thinking: fixed, exec_thinking: fixed)]
    }
    func saveCloud(_ target: CloudTarget, _ value: CloudSelection?) async throws {
        switch target {
        case .exec: catalog.exec = value ?? systemExec; catalog.exec_inherited = value == nil
        case .bot(let id): bots[id] = value
        }
    }
}
#endif

// One AppState owns a fixed gateway. Session changes discard values and in-flight reads.
@MainActor final class CloudDirectory {
    struct Key: Hashable {
        let id: String
        let revision: String
        let execution: Bool
    }

    @MainActor final class Cache<K: Hashable, V> {
        private var entries: [K: (value: V, at: ContinuousClock.Instant, dirty: Bool)] = [:]
        private var flights: [K: Task<V, Error>] = [:]
        var now: () -> ContinuousClock.Instant = { .now }

        func cached(_ key: K, fresh: Bool = false) -> V? {
            guard let entry = entries[key], (!fresh || !entry.dirty),
                  entry.at.duration(to: now()) < .seconds(fresh ? 60 : 300) else { return nil }
            return entry.value
        }

        func invalidate(_ key: K? = nil) {
            if let key {
                entries[key]?.dirty = true
                flights.removeValue(forKey: key)?.cancel()
            } else {
                for k in entries.keys { entries[k]?.dirty = true }
                for task in flights.values { task.cancel() }
                flights.removeAll()
            }
        }

        func reset() {
            invalidate()
            entries.removeAll()
        }

        func read(_ key: K, force: Bool = false, load: @escaping @MainActor () async throws -> V) async throws -> V {
            if let task = flights[key] { return try await task.value }
            if !force, let value = cached(key, fresh: true) { return value }
            entries[key]?.dirty = true
            let task = Task {
                defer { if !Task.isCancelled { flights[key] = nil } }
                try Task.checkCancellation()
                let value = try await load()
                try Task.checkCancellation()
                entries = entries.filter { $0.value.at.duration(to: now()) < .seconds(300) }
                entries[key] = (value, now(), false)
                return value
            }
            flights[key] = task
            return try await task.value
        }
    }

    let summaries = Cache<CloudTarget, CloudCatalog>()
    let directories = Cache<Key, [CloudModel]>()

    func reset() {
        summaries.reset()
        directories.reset()
    }

    func catalog(_ target: CloudTarget, client: any CloudClient, force: Bool = false) async throws -> CloudCatalog {
        try await summaries.read(target, force: force) {
            let result = try await client.cloudAgents(target)
            guard let e = result.effective(target), ["ready", "unconfigured", "invalid"].contains(e.status),
                  result.catalog_revision?.isEmpty == false else { throw CloudFailure.unavailable }
            return result
        }
    }

    func models(_ key: Key, client: any CloudClient, force: Bool = false) async throws -> [CloudModel] {
        try await directories.read(key, force: force) {
            try await client.cloudModels(key.id, refresh: force)
        }
    }
}
