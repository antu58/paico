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
    var engine: String
    var model: String
    var thinking: String

    var fields: [String: String] { ["engine": engine, "model": model, "thinking": thinking] }
}

extension CloudSelection {
    init(from decoder: Decoder) throws {
        let wire = try decoder.container(keyedBy: CodingKeys.self)
        engine = try wire.decode(String.self, forKey: .engine)
        model = try wire.decode(String.self, forKey: .model)
        thinking = try wire.decodeIfPresent(String.self, forKey: .thinking) ?? ""
    }
}

struct CloudSetup: Codable, Equatable {
    var auth_mode: String
    var user_managed_models: Bool
    var auth_kind: String?
    var setup_required: Bool
    var onboarding_completed: Bool
    var logged_in_count: Int
    var chat_selection: CloudSelection?
    var exec_selection: CloudSelection?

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

enum CloudModelUse { case chat, execution }

struct CloudAgent: Decodable, Identifiable {
    var engine: CloudEngine
    var name: String
    var auth_kind: String
    var found: Bool
    var logged_in: Bool
    var available: Bool
    var runnable: Bool
    var status: String?
    var version: String?
    var default_model: String?
    var default_thinking: String?
    var models: [AgentModelCatalog.Model]
    var recommended_chat: CloudSelection?
    var recommended_exec: CloudSelection?

    var id: CloudEngine { engine }
    var title: String { CloudEngine.standard.contains(engine) || name.isEmpty ? engine.title : name }

    func selection(for model: AgentModelCatalog.Model, keeping thinking: String? = nil) -> CloudSelection {
        let levels = model.supported_thinking_levels ?? []
        let resolved = [thinking, model.default_thinking, default_thinking].compactMap { $0 }
            .first(where: levels.contains) ?? levels.first ?? ""
        return .init(engine: engine.rawValue, model: model.id, thinking: resolved)
    }
}

struct CloudCatalog: Decodable {
    var setup: CloudSetup
    var available_engines: [CloudAgent]
    var recommended_chat: CloudSelection?
    var recommended_exec: CloudSelection?

    private enum CodingKeys: String, CodingKey { case available_engines, recommended_chat, recommended_exec }

    init(from decoder: Decoder) throws {
        setup = try CloudSetup(from: decoder)
        let wire = try decoder.container(keyedBy: CodingKeys.self)
        available_engines = try wire.decodeIfPresent([CloudAgent].self, forKey: .available_engines) ?? []
        recommended_chat = try wire.decodeIfPresent(CloudSelection.self, forKey: .recommended_chat)
        recommended_exec = try wire.decodeIfPresent(CloudSelection.self, forKey: .recommended_exec)
    }

    init(setup: CloudSetup, engines: [CloudAgent], chat: CloudSelection?, exec: CloudSelection?) {
        self.setup = setup
        available_engines = engines
        recommended_chat = chat
        recommended_exec = exec
    }

    var installed: [CloudAgent] { setup.user_managed_models ? available_engines.filter(\.found) : [] }
    var loggedIn: [CloudAgent] { installed.filter(\.logged_in) }
    var selectable: [CloudAgent] { loggedIn.filter { !$0.models.isEmpty } }

    func validated(_ selection: CloudSelection?) -> CloudSelection? {
        guard let selection, let agent = selectable.first(where: { $0.engine.rawValue == selection.engine }),
              let model = agent.models.first(where: { $0.id == selection.model }) else { return nil }
        let levels = model.supported_thinking_levels ?? []
        guard levels.isEmpty ? selection.thinking.isEmpty : levels.contains(selection.thinking) else { return nil }
        return selection
    }

    func recommended(_ role: CloudModelUse, preferred: CloudEngine? = nil) -> CloudSelection? {
        if let agent = selectable.first(where: { $0.engine == preferred }) {
            return selection(role, engine: agent)
        }
        return validated(role == .chat ? recommended_chat : recommended_exec)
            ?? selectable.first.flatMap { selection(role, engine: $0) }
    }

    func selection(_ role: CloudModelUse, engine: CloudAgent) -> CloudSelection? {
        let suggestion = role == .chat ? engine.recommended_chat : engine.recommended_exec
        if let valid = validated(suggestion), valid.engine == engine.engine.rawValue { return valid }
        let model = engine.models.first { $0.id == engine.default_model }
            ?? engine.models.first { $0.is_default == true } ?? engine.models.first
        return model.map { engine.selection(for: $0) }
    }

    func needsRemoveConfirmation(_ engine: CloudEngine) -> Bool {
        setup.logged_in_count <= 1 && loggedIn.contains(where: { $0.engine == engine })
    }
}

struct CloudLoginSession: Decodable, CustomStringConvertible {
    // Keep session IDs, links, codes and instructions out of diagnostic interpolation.
    var description: String { "CloudLoginSession(\(status.rawValue))" }

    enum Status: String, Decodable {
        case pending, completed, failed, expired, canceled

        init(from decoder: Decoder) throws {
            let value = try decoder.singleValueContainer()
            let raw = try value.decode(String.self)
            guard let status = Self(rawValue: raw == "succeeded" ? "completed" : raw) else {
                throw DecodingError.dataCorruptedError(in: value, debugDescription: "Unknown login status")
            }
            self = status
        }
    }
    enum Flow: String, Decodable { case device_code, callback_url }
    struct Instructions: Decodable { let zh: String; let en: String }

    let session_id: String
    let engine: CloudEngine
    var status: Status
    let expires_at: String
    var flow: Flow? = nil
    var auth_url: String? = nil
    var user_code: String? = nil
    var instructions: Instructions? = nil
    var agents: CloudCatalog? = nil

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
    case agentMissing = "CLOUD_AGENT_NOT_FOUND"
    case unavailable = "CLOUD_AGENT_UNAVAILABLE"
}

@MainActor protocol CloudClient {
    func cloudAgents(engine: CloudEngine?) async throws -> CloudCatalog
    func startCloudLogin(_ engine: CloudEngine) async throws -> CloudLoginSession
    func cloudLogin(_ id: String) async throws -> CloudLoginSession
    func submitCloudCallback(_ id: String, callback: String) async throws -> CloudLoginSession
    func cancelCloudLogin(_ id: String) async throws -> CloudLoginSession
    func saveCloudPreferences(chat: CloudSelection, exec: CloudSelection, complete: Bool) async throws -> CloudCatalog
    func removeCloudAgent(_ engine: CloudEngine, confirm: Bool) async throws -> CloudCatalog
}

extension Repository: CloudClient {
    private static var cloudPath: String { base + "/cloud/agents" }
    private func cloudLoginPath(_ id: String) throws -> String {
        guard id.range(of: "^[a-f0-9]{32}$", options: .regularExpression) != nil else { throw CloudFailure.loginMissing }
        return Self.cloudPath + "/login/" + id
    }
    func cloudAgents(engine: CloudEngine? = nil) async throws -> CloudCatalog {
        try await get(Self.cloudPath + (engine.map { "?engine=" + HTTPClient.segment($0.rawValue) } ?? ""))
    }
    func startCloudLogin(_ engine: CloudEngine) async throws -> CloudLoginSession {
        try await write(Self.cloudPath + "/" + HTTPClient.segment(engine.rawValue) + "/login/start", "POST")
    }
    func cloudLogin(_ id: String) async throws -> CloudLoginSession { try await get(cloudLoginPath(id)) }
    func submitCloudCallback(_ id: String, callback: String) async throws -> CloudLoginSession {
        guard CloudLoginSession.validCallback(callback) else { throw CloudFailure.invalidCallback }
        return try await write(cloudLoginPath(id) + "/callback", "POST", ["callback": callback])
    }
    func cancelCloudLogin(_ id: String) async throws -> CloudLoginSession {
        try await write(cloudLoginPath(id) + "/cancel", "POST")
    }
    func saveCloudPreferences(chat: CloudSelection, exec: CloudSelection, complete: Bool) async throws -> CloudCatalog {
        var fields: [String: Any] = ["chat": chat.fields, "exec": exec.fields]
        if complete { fields["complete_onboarding"] = true }
        return try await write(Self.base + "/cloud/preferences", "PATCH", fields)
    }
    func removeCloudAgent(_ engine: CloudEngine, confirm: Bool) async throws -> CloudCatalog {
        try await write(Self.cloudPath + "/" + HTTPClient.segment(engine.rawValue) + (confirm ? "?confirm=true" : ""), "DELETE")
    }
}

#if DEBUG
// Only synthetic authorization sessions; the browser never opens in Preview.
@MainActor final class PreviewCloudClient: CloudClient {
    enum Mode { case onboarding, managed, platform }
    private let mode: Mode
    private var loggedIn: Set<CloudEngine>
    private var chat: CloudSelection?
    private var exec: CloudSelection?
    private var completed = false
    private var session: CloudLoginSession?
    private var reads = 0
    private var expireNextLogin: Bool

    init(_ mode: Mode, expireNextLogin: Bool = false) {
        self.mode = mode
        self.expireNextLogin = expireNextLogin
        loggedIn = mode == .managed ? [.codex, .claude] : []
        if mode == .managed {
            chat = .init(engine: "codex", model: "preview-fast", thinking: "low")
            exec = .init(engine: "claude", model: "preview-pro", thinking: "high")
            completed = true
        }
    }

    var catalog: CloudCatalog {
        let platform = mode == .platform
        let platformChat = CloudSelection(engine: "codex", model: "preview-fast", thinking: "low")
        let platformExec = CloudSelection(engine: "agy", model: "preview-pro", thinking: "high")
        let previewCount = ProcessInfo.processInfo.environment["SKIFF_PREVIEW_AGENT_COUNT"].flatMap(Int.init) ?? CloudEngine.standard.count
        let agents: [CloudAgent] = platform ? [] : CloudEngine.standard.prefix(max(0, previewCount)).map { engine in
            let logged = loggedIn.contains(engine)
            func recommendation(_ model: String, _ thinking: String) -> CloudSelection? {
                logged ? .init(engine: engine.rawValue, model: model, thinking: thinking) : nil
            }
            let native = engine.previewNativeModel
            let models: [AgentModelCatalog.Model] = native.map { [.init(id: $0, is_default: true)] } ?? [
                .init(id: "preview-fast", name: mode == .managed && engine == .claude ? "Sonnet" : "Swift", is_default: true, supported_thinking_levels: ["low", "medium"], default_thinking: "low"),
                .init(id: "preview-pro", name: "Pro", supported_thinking_levels: ["high"], default_thinking: "high"),
                .init(id: "preview-simple", name: "Mini")
            ]
            return CloudAgent(engine: engine, name: engine.title, auth_kind: "cli_login", found: true,
                logged_in: logged, available: logged, runnable: logged, status: logged ? "available" : "unavailable",
                models: logged ? models : [], recommended_chat: recommendation(native ?? "preview-fast", native == nil ? "low" : ""),
                recommended_exec: recommendation(native ?? "preview-pro", native == nil ? "high" : ""))
        }
        return CloudCatalog(setup: .init(auth_mode: platform ? "platform_managed" : "user_cli", user_managed_models: !platform,
            auth_kind: platform ? nil : "cli_login", setup_required: !platform && (!completed || chat == nil || exec == nil),
            onboarding_completed: platform || completed, logged_in_count: loggedIn.count,
            chat_selection: platform ? platformChat : chat, exec_selection: platform ? platformExec : exec),
            engines: agents, chat: agents.compactMap(\.recommended_chat).first, exec: agents.compactMap(\.recommended_exec).first)
    }

    func cloudAgents(engine: CloudEngine? = nil) async throws -> CloudCatalog { catalog }
    func startCloudLogin(_ engine: CloudEngine) async throws -> CloudLoginSession {
        guard mode != .platform else { throw CloudFailure.platformManaged }
        guard catalog.installed.contains(where: { $0.engine == engine }) else { throw CloudFailure.agentMissing }
        let flow: CloudLoginSession.Flow = [.claude, .gemini, .agy].contains(engine) ? .callback_url : .device_code
        let code = [CloudEngine.codex, .copilot, .kimi].contains(engine) ? "DEMO-CODE" : nil
        let help: CloudLoginSession.Instructions
        if flow == .callback_url {
            help = .init(zh: "在浏览器中授权后，粘贴回调链接或授权码。", en: "Authorize in the browser, then paste the callback link or code.")
        } else if code != nil {
            help = .init(zh: "在浏览器中输入设备码，然后返回。", en: "Enter the device code in the browser, then return.")
        } else {
            help = .init(zh: "在浏览器中授权后返回。", en: "Authorize in the browser, then return.")
        }
        let next = CloudLoginSession(session_id: UUID().uuidString.replacingOccurrences(of: "-", with: "").lowercased(), engine: engine,
            status: .pending, expires_at: ISO8601DateFormatter().string(from: .now.addingTimeInterval(300)),
            flow: flow, auth_url: "https://example.invalid/authorize", user_code: code, instructions: help)
        reads = 0
        session = next
        return next
    }
    private func checked(_ id: String) throws -> CloudLoginSession {
        guard let session, session.session_id == id else { throw CloudFailure.loginMissing }
        return session
    }
    private func terminate(_ old: CloudLoginSession, _ status: CloudLoginSession.Status) -> CloudLoginSession {
        if status == .completed { loggedIn.insert(old.engine) }
        let next = CloudLoginSession(session_id: old.session_id, engine: old.engine, status: status,
            expires_at: old.expires_at, agents: status == .completed ? catalog : nil)
        session = next
        return next
    }
    func cloudLogin(_ id: String) async throws -> CloudLoginSession {
        let existing = try checked(id)
        if existing.status == .pending && expireNextLogin {
            expireNextLogin = false
            return terminate(existing, .expired)
        }
        reads += 1
        return existing.status == .pending && existing.flow == .device_code && reads >= 3 ? terminate(existing, .completed) : existing
    }
    func submitCloudCallback(_ id: String, callback: String) async throws -> CloudLoginSession {
        let existing = try checked(id)
        guard existing.status == .pending else { throw CloudFailure.loginNotPending }
        guard existing.flow == .callback_url, callback == "demo" else { throw CloudFailure.invalidCallback }
        return terminate(existing, .completed)
    }
    func cancelCloudLogin(_ id: String) async throws -> CloudLoginSession {
        let existing = try checked(id)
        return existing.status == .pending ? terminate(existing, .canceled) : existing
    }
    func saveCloudPreferences(chat: CloudSelection, exec: CloudSelection, complete: Bool) async throws -> CloudCatalog {
        guard mode != .platform else { throw CloudFailure.platformManaged }
        guard catalog.validated(chat) != nil, catalog.validated(exec) != nil else { throw CloudFailure.invalidSelection }
        if ProcessInfo.processInfo.arguments.contains("--preview-cloud-switch") {
            try await Task.sleep(for: .seconds(5))
            if chat.engine == "codex" { throw URLError(.notConnectedToInternet) }
        }
        self.chat = chat; self.exec = exec
        completed = completed || complete
        return catalog
    }
    func removeCloudAgent(_ engine: CloudEngine, confirm: Bool) async throws -> CloudCatalog {
        guard mode != .platform else { throw CloudFailure.platformManaged }
        guard loggedIn.contains(engine) else { throw CloudFailure.agentMissing }
        if catalog.needsRemoveConfirmation(engine) && !confirm { throw CloudFailure.confirmLast }
        loggedIn.remove(engine)
        if chat?.engine == engine.rawValue { chat = catalog.recommended(.chat) }
        if exec?.engine == engine.rawValue { exec = catalog.recommended(.execution) }
        if loggedIn.isEmpty { completed = false }
        return catalog
    }
}
#endif
