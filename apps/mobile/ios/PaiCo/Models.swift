import Foundation

struct Account: Codable, Equatable {
    var subject: String
    var user_id: String
    var name: String? = nil
    var email: String? = nil
    var seat: Seat? = nil
}
struct UserProfile: Codable, Equatable {
    var user_id: String
    var avatar_url: String? = nil
    var avatar_sha256: String? = nil
    var avatar_updated_at: String? = nil
    var preferred_locale: String? = nil
    var preferred_timezone: String? = nil
    var default_locale: String? = nil
    var default_timezone: String? = nil

    var regionLanguage: Language {
        guard let tag = preferred_locale else { return .system }
        return tag.lowercased().split(separator: "-").first == "zh" ? .zh : .en
    }
    var scheduleTimezone: String { preferred_timezone ?? default_timezone ?? TimeZone.current.identifier }

    var hasCustomAvatar: Bool {
        guard UserAvatarCache.validUserID(user_id),
              let sha = avatar_sha256, UserAvatarCache.validSHA256(sha),
              let url = avatar_url, UserAvatarCache.validAvatarPath(url, userID: user_id, sha256: sha)
        else { return false }
        return true
    }
}
struct AgentModelCatalog {
    struct Model: Codable, Identifiable, Equatable {
        var id: String
        var name: String? = nil
        var is_default: Bool? = nil
        var supported_thinking_levels: [String]? = nil
        var default_thinking: String? = nil
        var levels: [String] { NodeAgent.declaredLevels(supported_thinking_levels ?? []) }
        func supports(_ level: String?) -> Bool {
            let values = levels
            if values.isEmpty { return (supported_thinking_levels ?? []).isEmpty && (level ?? "").isEmpty }
            return values.contains(level ?? "")
        }
        func resolvedThinking(_ previous: String?, fallback: String? = nil) -> String {
            if let previous, levels.contains(previous) { return previous }
            if let default_thinking, levels.contains(default_thinking) { return default_thinking }
            if let fallback, levels.contains(fallback) { return fallback }
            return levels.first ?? ""
        }
    }
    var models: [Model]
    var default_model: String?
    var default_thinking: String? = nil
    var effectiveDefault: Model? { models.first { $0.id == default_model } ?? models.first { $0.is_default == true } ?? models.first }
    func resolve(_ agent: NodeAgent) -> NodeAgent {
        var updated = agent
        let configured = agent.model?.isEmpty == false ? agent.model : nil
        let selected = configured == nil ? effectiveDefault : models.first { $0.id == configured }
        guard let selected else { return updated }
        updated.model = selected.id
        if (agent.thinking ?? "").isEmpty {
            updated.thinking = selected.resolvedThinking(nil, fallback: default_thinking)
        }
        return updated
    }
}
struct Bot: Codable, Identifiable, Equatable {
    var id = UUID().uuidString
    var name = ""
    var persona = ""
    enum Kind: String, Codable { case secretary, member }
    var kind: Kind = .member
    var role_type: String? = nil
    var avatar: String? = nil
    var avatar_file_id: String? = nil
    var avatar_filename: String? = nil
    var softAvatarID: String { SoftAvatarCatalog.shared.normalize(avatar, ella: protected, filename: avatar_filename) }
    var skill_ids: [String]? = nil
    var last_node_id: String? = nil
    var last_engine: String? = nil
    var summary: String? = nil
    var deleting_at: String? = nil
    var connectors: [Connector]? = nil
    var chat_engine: String? = nil
    var chat_model: BotModel? = nil
    var chat_thinking: String? = nil
    var protected: Bool { kind == .secretary }
    var host_node_id: String? = nil
    var isDefaultElla: Bool { host_node_id == nil && protected && ["艾拉", "小秘书", "Ella", "Secretary"].contains(name) }
    func displayName(chinese: Bool) -> String {
        if isDefaultElla { return chinese ? "艾拉" : "Ella" }
        return name
    }
    func avatarFallbackName(chinese: Bool) -> String {
        isDefaultElla ? (chinese ? "小秘书" : "Secretary") : name
    }
    var fields: [String: Any] {
        var result: [String: Any] = ["name": name, "summary": summary ?? ""]
        if let avatar { result["avatar"] = avatar }
        return result
    }
    enum ProfileValidation: Equatable {
        case emptyName, longName, longSummary
    }
    var profileValidation: ProfileValidation? {
        if name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return .emptyName }
        if name.count > 60 { return .longName }
        if (summary ?? "").count > 120 { return .longSummary }
        return nil
    }
    func profileChanges(from baseline: Bot) -> [String: Any] {
        var result: [String: Any] = [:]
        if name != baseline.name { result["name"] = name }
        if (summary ?? "") != (baseline.summary ?? "") { result["summary"] = summary ?? "" }
        if avatar != baseline.avatar { result["avatar"] = avatar as Any? ?? NSNull() }
        return result
    }
    mutating func absorbProfile(_ latest: Bot, baseline: Bot) {
        let editedName = name != baseline.name
        let editedSummary = (summary ?? "") != (baseline.summary ?? "")
        let editedAvatar = avatar != baseline.avatar
        let draft = self
        self = latest
        if editedName { name = draft.name }
        if editedSummary { summary = draft.summary }
        if editedAvatar { avatar = draft.avatar; avatar_file_id = draft.avatar_file_id; avatar_filename = draft.avatar_filename }
    }
}
enum WebhookAdapter: String, Codable, CaseIterable, Identifiable {
    case standard, github, gitlab, sentry, linear, pagerduty, stripe
    var id: String { rawValue }
}

enum ConnectorTrust: String, Codable, CaseIterable, Identifiable {
    case approval = "require_approval"
    case judged = "bot_judged"
    case full = "full_trust"
    var id: String { rawValue }
}

enum WebhookSessionMode: String, Codable, CaseIterable, Identifiable {
    case reuse
    case newEach = "new_each"
    var id: String { rawValue }
}

struct BotWebhookDelivery: Codable, Equatable, Identifiable {
    var id: String
    var event_key: String
    var session_id: String? = nil
    var status: String
    var signature_valid: Bool
    var is_sample: Bool
    var payload_preview: String
    var error_message: String
    var callback_status: String?
    var created_at: String
    var completed_at: String? = nil
}

struct SkillReference: Codable, Identifiable, Equatable {
    var path: String
    var size: Int64? = nil
    var hash: String? = nil
    var id: String { path }
    enum CodingKeys: String, CodingKey { case path, size; case hash = "content_hash" }
}

func parseSkillTags(_ raw: String) -> [String] {
    var seen = Set<String>()
    return raw.components(separatedBy: CharacterSet(charactersIn: ",，"))
        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
        .filter { !$0.isEmpty && seen.insert($0).inserted }
}

struct Skill: Codable, Identifiable, Equatable {
    var id = UUID().uuidString
    var name = ""
    var description = ""
    var scope = "both"
    var version = 1
    var source_ref = ""
    var source_type = "manual"
    var builtin: Bool? = nil
    var content: String? = nil
    var referenceCount: Int? = nil
    var references: [SkillReference]? = nil
    var recommendedSkillID: String? = nil
    var tags: [String] = []
    var isPersonal: Bool { builtin != true }

    func matches(_ query: String) -> Bool {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        return term.isEmpty || ([name, description] + tags).contains { $0.localizedCaseInsensitiveContains(term) }
    }

    enum CodingKeys: String, CodingKey {
        case id, name, description, scope, version, source_ref, source_type, builtin, content, references, tags
        case referenceCount = "reference_count"
        case recommendedSkillID = "recommended_skill_id"
    }
}

extension Skill {
    // Keep the memberwise initializer while decoding old snapshots without tags.
    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        id = try values.decode(String.self, forKey: .id)
        name = try values.decode(String.self, forKey: .name)
        description = try values.decode(String.self, forKey: .description)
        scope = try values.decode(String.self, forKey: .scope)
        version = try values.decode(Int.self, forKey: .version)
        source_ref = try values.decode(String.self, forKey: .source_ref)
        source_type = try values.decode(String.self, forKey: .source_type)
        builtin = try values.decodeIfPresent(Bool.self, forKey: .builtin)
        content = try values.decodeIfPresent(String.self, forKey: .content)
        references = try values.decodeIfPresent([SkillReference].self, forKey: .references)
        referenceCount = try values.decodeIfPresent(Int.self, forKey: .referenceCount)
        recommendedSkillID = try values.decodeIfPresent(String.self, forKey: .recommendedSkillID)
        tags = try values.decodeIfPresent([String].self, forKey: .tags) ?? []
    }
}

struct RecommendedSkill: Codable, Identifiable, Equatable {
    var id: String
    var slug: String
    var name: String
    var description: String
    var scope: String
    var tags: [String]?
    var recommendedRoles: [String]?
    var contentHash: String?
    var referenceCount: Int?
    var references: [SkillReference]?
    var content: String?
    var installed: Bool
    var installedSkillId: String?

    enum CodingKeys: String, CodingKey {
        case id, slug, name, description, scope, tags, references, content, installed
        case recommendedRoles = "recommended_roles"
        case contentHash = "content_hash"
        case referenceCount = "reference_count"
        case installedSkillId = "installed_skill_id"
    }

    var fileCount: Int { referenceCount ?? references?.count ?? 0 }
    func matches(_ query: String) -> Bool {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        return term.isEmpty || ([name, slug, description] + (tags ?? [])).contains { $0.localizedCaseInsensitiveContains(term) }
    }

    static func preview(chinese: Bool) -> [Self] {
        func t(_ zh: String, _ en: String) -> String { chinese ? zh : en }
        let entries: [(String, String, String, [String])] = [
            ("paico-design", t("PaiCo设计风格", "PaiCo Design Style"), t("设计清晰、紧凑的跨端界面。", "Design clear, compact interfaces across platforms."), ["界面", "设计"]),
            ("okf-generate", t("知识文档生成", "Knowledge documentation"), t("创建并维护结构化知识文档。", "Create and maintain structured knowledge documents."), ["文档", "知识库"]),
            ("okf-consume", t("知识文档检索", "Knowledge retrieval"), t("查阅知识文档并核对来源。", "Search knowledge documents and verify sources."), ["知识库", "检索"]),
            ("okf-audit", t("知识文档审计", "Documentation audit"), t("核对知识文档与代码的一致性。", "Check documentation against the implementation."), ["文档", "审查"]),
            ("ui-auto-test", t("界面自动化测试", "UI automation testing"), t("验证跨端交互与真实界面渲染。", "Verify interactions and native rendering across platforms."), ["测试", "界面"]),
            ("flow-closure-audit", t("业务流程闭环审计", "Business flow audit"), t("检查端到端流程是否完整。", "Check that end-to-end business flows are complete."), ["流程", "验收"])
        ]
        return entries.map { slug, title, description, tags in
            .init(id: slug, slug: slug, name: slug == "paico-design" ? title : slug, description: description, scope: "both",
                  tags: tags, recommendedRoles: [], contentHash: nil, referenceCount: 1,
                  references: [.init(path: "references/guide.md")],
                  content: "# \(title)\n\n\(description)", installed: false, installedSkillId: nil)
        }
    }
}

struct MemberSkillSelection: Equatable {
    private(set) var original: Set<String>
    private(set) var selected: Set<String>
    private var available: Set<String>

    init(skills: [Skill], mounted: Set<String>) {
        available = Set(skills.filter(\.isPersonal).map(\.id))
        original = mounted.intersection(available)
        selected = original
    }
    var additions: Set<String> { selected.subtracting(original) }
    var removals: Set<String> { original.subtracting(selected) }
    mutating func toggle(_ id: String) {
        guard available.contains(id) else { return }
        if selected.contains(id) { selected.remove(id) } else { selected.insert(id) }
    }
    mutating func reconcile(skills: [Skill], mounted: Set<String>) {
        let added = additions, removed = removals
        available = Set(skills.filter(\.isPersonal).map(\.id))
        original = mounted.intersection(available)
        selected = original.union(added.intersection(available)).subtracting(removed)
    }
    static func filtered(_ skills: [Skill], query: String) -> [Skill] {
        skills.filter { $0.isPersonal && $0.matches(query) }
    }
}
struct NamedRef: Codable, Identifiable, Equatable { var id: String; var name: String }
struct NodeUpdate: Codable, Equatable {
    let compatibility: String
    let self_update: Bool?
    var client_version: String?
    var result: String?
}

struct Node: Codable, Identifiable, Equatable {
    var node_id: String; var name: String; var online: Bool; var engines: [String]
    var accepting_work: Bool?
    var canSetDeviceWork: Bool {
        owned == true && !isCloud && !isBrowser && !id.hasPrefix("browser-") && (device_type == "desktop" || device_type == "server")
    }
    var workPaused: Bool { canSetDeviceWork && accepting_work == false }
    var alias: String? = nil
    var device_type: String? = nil
    var osVersion: String? = nil
    var node_update: NodeUpdate? = nil
    var update_status: String? = nil
    var hostSelfUpdate: Bool? = nil
    var supportsClientUpdate: Bool {
        !isCloud && type == "desktop" && owned == true && (hostSelfUpdate ?? node_update?.self_update) == true
    }
    var updating: Bool { ![nil, "current", "failed"].contains(update_status) }
    var canUpdateClient: Bool { supportsClientUpdate && !workPaused && online && !updating && !managedCLIs.contains(where: \.running) }
    var clientUpdateAvailable: Bool {
        canUpdateClient && node_update?.compatibility == "update_available" && update_status == nil && node_update?.result == nil
    }
    var updateStage: String? { online ? update_status ?? node_update?.result : nil }
    func canReadCards(_ agent: NodeAgent) -> Bool {
        !workPaused && owned == true && !isCloud && supportsAgents && online && agent.engine == "codex" &&
            agent.enabled && agent.ready && agent.auth_status != "unauthenticated" &&
            probe(agent.engine)?.runnable != false && probe(agent.engine)?.running != true
    }
    var supports_agents: Bool? = nil
    var supports_file_transfer: Bool? = nil
    var supports_terminal: Bool? = nil
    var supports_remote_desktop: Bool? = nil
    var owned: Bool? = nil
    var last_seen: String? = nil
    var created_at: String? = nil
    var agents: [NodeAgent]? = nil
    var kind: String? = nil
    var metrics: NodeMetrics? = nil
    var default_worker_engine: String? = nil
    var worker_selection_required: Bool? = nil
    var ephemeral: Bool? = nil
    var agent_probes: [AgentProbe]? = nil
    var tools: [DeviceTool]? = nil
    var showsDeviceTools: Bool { owned == true && !isBrowser && ["cloud", "desktop", "server"].contains(type) }
    enum CodingKeys: String, CodingKey {
        case node_id, name, alias, online, accepting_work, engines, device_type, supports_agents, supports_file_transfer
        case supports_terminal, supports_remote_desktop, owned, last_seen, created_at, agents
        case kind, metrics, default_worker_engine, worker_selection_required, ephemeral, agent_probes, tools
        case osVersion = "os_version"
        case node_update, update_status
    }
    var trimmedAlias: String { (alias ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    var displayName: String { trimmedAlias.isEmpty ? name : trimmedAlias }
    func localizedDisplayName(chinese: Bool) -> String {
        if isCloud && AppEdition.useCloudLabel(self) { return chinese ? AppEdition.cloud.zh : AppEdition.cloud.en }
        return displayName
    }
    var hasDistinctAlias: Bool { !trimmedAlias.isEmpty && trimmedAlias != name }
    static func normalizedAlias(_ value: String) throws -> String {
        let alias = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard alias.unicodeScalars.count <= 60,
              !value.unicodeScalars.contains(where: {
                  [.control, .lineSeparator, .paragraphSeparator].contains($0.properties.generalCategory)
              }) else { throw SkiffError.invalidNodeAlias }
        return alias
    }
    var isBrowser: Bool { type == "browser" || ephemeral == true }
    var isOwnedPersistentDevice: Bool { !isBrowser && !node_id.hasPrefix("browser-") && (owned == true || (owned == nil && !isCloud)) }
    var visible: Bool { !isBrowser || online }
    var registeredAgents: [NodeAgent] { (agents ?? []).filter { AgentProbe.supportedEngines.contains($0.engine) } }
    var managedCLIs: [AgentProbe] { canManageExternalAgents ? (agent_probes ?? []).filter { $0.managed == true } : [] }
    var detailCLIs: [AgentProbe] {
        managedCLIs.filter { $0.running || ($0.found && externalAgent($0.engine)?.enabled != false) }
    }
    var visibleAgents: [NodeAgent] { registeredAgents.filter(\.enabled) }
    var defaultWorkerCandidates: [NodeAgent] { visibleAgents }
    var readyWorkerEngine: String? {
        let ready = visibleAgents.filter { $0.ready && engines.contains($0.engine) }
        if let preferred = default_worker_engine {
            return ready.contains { $0.engine == preferred } ? preferred : nil
        }
        return worker_selection_required != true && ready.count == 1 ? ready[0].engine : nil
    }
    func probe(_ engine: String) -> AgentProbe? { agent_probes?.first { $0.engine == engine } }
    func availability(_ engine: String) -> AgentProbe.Availability { probe(engine)?.availability ?? .notInstalled }
    var supportsAgents: Bool { !isBrowser && ["cloud", "desktop", "server"].contains(type) && (supports_agents ?? true) }
    var canManageExternalAgents: Bool { supportsAgents && !isCloud && owned != false }
    func externalAgent(_ engine: String) -> NodeAgent? {
        registeredAgents.first { $0.engine == engine }
    }
    func canSetExternalAgent(_ engine: String, enabled: Bool) -> Bool {
        guard canManageExternalAgents, AgentProbe.supportedEngines.contains(engine) else { return false }
        if enabled { return online && availability(engine) == .available }
        return externalAgent(engine).map { $0.enabled && !$0.id.isEmpty } ?? false
    }
    var projectedHost = false
    var isCloud: Bool { projectedHost ? device_type == "cloud" : kind == "cloud" || device_type == "cloud" || node_id == "cloud" }
    // MCP capability objects are reserved by the backend; this release does not invoke them.
    var type: String { isCloud ? "cloud" : device_type ?? "server" }
    var symbol: String {
        switch type {
        case "cloud": "cloud"
        case "desktop": "desktopcomputer"
        case "ios": "ipad.and.iphone"
        case "android": "iphone"
        case "browser": "globe"
        default: "server.rack"
        }
    }
    var isUploadComputer: Bool {
        canSetDeviceWork && !workPaused && supports_file_transfer == true
    }
    var canTransfer: Bool { !workPaused && !isCloud && !isBrowser && online && owned == true && supports_file_transfer == true }
    var canTerminal: Bool { !workPaused && !isCloud && !isBrowser && online && owned == true && supports_terminal == true }
    var canDesktop: Bool { !workPaused && !isCloud && !isBrowser && online && owned == true && supports_remote_desktop == true }
    var id: String { node_id }
}
enum NodeDeletionProtection: Equatable {
    case cloud, busy, missing, browser
    @MainActor func message(_ p: Preferences) -> String {
        switch self {
        case .browser: p.text("浏览器临时设备不可删除。", "Temporary browser devices cannot be deleted.")
        case .cloud: p.text(AppEdition.deleteCloud.zh, AppEdition.deleteCloud.en)
        case .busy: p.text("设备有活动任务或未完成的文件传输，完成后才能删除。", "This device has active tasks or unfinished file transfers. Wait for them to finish before deleting.")
        case .missing: p.text("该设备已不存在。", "This device no longer exists.")
        }
    }
}
struct AgentChoice: Hashable, Identifiable {
    var node: String; var engine: String
    var id: String { node + ":" + engine }
}

// Keep the wire value open: a newer server may send more engines than this build knows.
struct DeviceEngine: RawRepresentable, Codable, Hashable {
    let rawValue: String
    static let codex = Self(rawValue: "codex")
    static let claude = Self(rawValue: "claude")
    static let gemini = Self(rawValue: "gemini")
    static let agy = Self(rawValue: "agy")
    static let zcode = Self(rawValue: "zcode")
    static let copilot = Self(rawValue: "copilot")
    static let cursor = Self(rawValue: "cursor")
    static let kimi = Self(rawValue: "kimi")
    static let piAgent = Self(rawValue: "pi-agent")
    static let openCode = Self(rawValue: "opencode")
    static let qwen = Self(rawValue: "qwen")
    static let standard: [Self] = [.codex, .claude, .gemini, .agy, .zcode, .copilot, .cursor, .kimi, .piAgent, .openCode, .qwen]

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
        case .piAgent: "Pi Agent"
        case .openCode: "OpenCode"
        case .qwen: "Qwen Code"
        default: rawValue
        }
    }

    var previewNativeModel: String? {
        switch self {
        case .copilot, .cursor: "auto"
        case .kimi: "default"
        default: nil
        }
    }
}

struct AgentProbe: Codable, Equatable {
    struct Progress: Codable, Equatable {
        var action: String
        var bytes: Int?
        var total: Int?
        var error: String?
    }
    var managed: Bool? = nil
    var supports_chat: Bool? = nil
    var latest_version: String? = nil
    var progress: Progress? = nil
    var running: Bool { progress != nil && progress?.error == nil }
    var ready: Bool { status == "ready" || status == "update_available" }
    var updatable: Bool { status == "update_required" || status == "update_available" }
    var primaryAction: String? {
        if running { return progress?.action == "logout" || progress?.action == "uninstall" ? nil : "cancel" }
        if ready { return "toggle" }
        if status == "needs_login" { return "login" }
        if updatable { return "update" }
        return reason == "checking" || reason == "unsupported" ? nil : "install"
    }
    var engine: String; var found: Bool; var runnable: Bool; var reason: String?
    var available: Bool? = nil
    var status: String? = nil
    var version: String? = nil
    var models: [AgentModelCatalog.Model]? = nil
    var default_model: String? = nil
    var default_thinking: String? = nil
    enum Availability: Equatable { case available, unavailable, notInstalled }
    var availability: Availability {
        if status == "not_installed" || (!found && status == nil) { return .notInstalled }
        if status == "unavailable" { return .unavailable }
        if status == "available" { return .available }
        return (available ?? runnable) ? .available : .unavailable
    }
    var catalog: AgentModelCatalog { .init(models: models ?? [], default_model: default_model, default_thinking: default_thinking) }
    static let supportedEngines = DeviceEngine.standard.map(\.rawValue)
    static func label(_ engine: String) -> String { DeviceEngine(rawValue: engine).title }

    static func preview(_ engine: String, found: Bool, available: Bool) -> Self {
        if available, let model = DeviceEngine(rawValue: engine).previewNativeModel {
            return .init(engine: engine, found: true, runnable: true, available: true, status: "available",
                         models: [.init(id: model, is_default: true)], default_model: model)
        }
        return .init(engine: engine, found: found, runnable: available, reason: nil, available: available,
              status: found ? (available ? "available" : "unavailable") : "not_installed",
              models: available ? [.init(id: engine + "-standard", is_default: true, supported_thinking_levels: ["off", "low", "medium"], default_thinking: "medium"),
                                   .init(id: engine + "-reasoning", supported_thinking_levels: ["high", "xhigh", "max"], default_thinking: "high")] : nil,
              default_model: available ? engine + "-standard" : nil, default_thinking: available ? "medium" : nil)
    }
}
struct NodeAgent: Codable, Identifiable, Equatable {
    var id = UUID().uuidString
    var engine = "codex"
    var name = ""
    var enabled = true
    var auth_status = "not_required"
    var ready = false
    var reason: String? = nil
    var quota: AgentQuota? = nil
    var model: String? = nil
    var thinking: String? = nil
    var modelFields: [String: Any] { ["model": (model ?? "").trimmingCharacters(in: .whitespacesAndNewlines), "thinking": thinking ?? ""] }
    var fields: [String: Any] {
        var result = modelFields
        result["engine"] = engine; result["name"] = name; result["enabled"] = enabled
        return result
    }
    static func validLevel(_ key: String) -> Bool {
        key.utf8.count <= 32 && key.wholeMatch(of: #/[a-z][a-z0-9_-]{0,31}/#) != nil
    }

    static func declaredLevels(_ ids: [String]) -> [String] {
        var levels = [String]()
        for key in ids where validLevel(key) && !levels.contains(key) {
            levels.append(key)
            if levels.count == 32 { break }
        }
        return levels
    }

    static func thinkingLabel(_ value: String, chinese: Bool) -> String {
        switch value {
        case "off": chinese ? "关闭" : "Off"
        case "minimal": chinese ? "极低" : "Minimal"
        case "low": chinese ? "低" : "Low"
        case "medium": chinese ? "中" : "Medium"
        case "high": chinese ? "高" : "High"
        case "xhigh": chinese ? "极高" : "Extra High"
        case "max": chinese ? "最大" : "Max"
        case "ultra": chinese ? "超高" : "Ultra"
        case "persistent": chinese ? "持续" : "Persistent"
        default: validLevel(value) ? value : ""
        }
    }
}

extension NodeAgent {
    // Older cloud projections omit fields supplied by the node_agents table.
    init(from decoder: Decoder) throws {
        let wire = try decoder.container(keyedBy: CodingKeys.self)
        id = try wire.decodeIfPresent(String.self, forKey: .id) ?? id
        engine = try wire.decodeIfPresent(String.self, forKey: .engine) ?? engine
        name = try wire.decodeIfPresent(String.self, forKey: .name) ?? name
        enabled = try wire.decodeIfPresent(Bool.self, forKey: .enabled) ?? enabled
        auth_status = try wire.decodeIfPresent(String.self, forKey: .auth_status) ?? auth_status
        ready = try wire.decodeIfPresent(Bool.self, forKey: .ready) ?? ready
        reason = try wire.decodeIfPresent(String.self, forKey: .reason)
        quota = try? wire.decode(AgentQuota.self, forKey: .quota)
        model = try wire.decodeIfPresent(String.self, forKey: .model)
        thinking = try wire.decodeIfPresent(String.self, forKey: .thinking)
    }
}

// Optional snapshots from the node runner. Missing values are distinct from
// measured zeroes; the display layer validates each measurement independently.
struct NodeMetrics: Codable, Equatable {
    var cpu_percent: Double?
    var gpu_percent: Double?
    var gpu_name: String?
    var gpu_memory_used_mb: Double?
    var gpu_memory_total_mb: Double?
    struct Disk: Codable, Equatable, Identifiable {
        let id: String
        let name: String?
        let total_bytes, used_bytes, free_bytes: Int64?
    }

    var disks: [Disk]?
    var disk_used_bytes: Double?
    var disk_total_bytes: Double?
    var memory_used_bytes: Double?
    var memory_total_bytes: Double?
    var scope: String?
    var sampled_at: String?
}

// A missing field allows the legacy reading. Even a null or unreadable list supersedes it.
private extension KeyedDecodingContainer {
    func decodeIfPresent(_ type: [NodeMetrics.Disk].Type, forKey key: Key) -> [NodeMetrics.Disk]? {
        guard contains(key) else { return nil }
        return (try? decode(type, forKey: key)) ?? []
    }
}

extension NodeMetrics {
    var storageDisks: [Disk]? {
        if let disks { return disks }
        guard disk_used_bytes != nil || disk_total_bytes != nil else { return nil }
        let total = disk_total_bytes.flatMap { Int64(exactly: $0) }
        let used = disk_used_bytes.flatMap { Int64(exactly: $0) }
        let free: Int64? = if let total, let used, 0 <= used, used <= total { total - used } else { nil }
        return [.init(id: "legacy", name: nil, total_bytes: total, used_bytes: used, free_bytes: free)]
    }
}

struct AgentQuota: Codable, Equatable {
    var scope: String?
    var label: String?
    var windows: [QuotaWindow]?
    var summary: String?
    var updated_at: String?
}

struct CodexResetCredit: Codable, Identifiable, Equatable {
    var id: String
    var title: String?
    var description: String?
    var status: String
    var reset_type: String
    var granted_at: Int64
    var expires_at: Int64?
    var available: Bool {
        !id.isEmpty && reset_type == "codexRateLimits" && status == "available" && (expires_at.map { TimeInterval($0) > Date().timeIntervalSince1970 } ?? true)
    }
}
struct CodexResetCredits: Codable, Equatable {
    var available_count: Int
    func canUse(_ id: String?) -> Bool {
        guard available_count > 0 else { return false }
        guard let credits else { return id == nil }
        return credits.contains { $0.id == id && $0.available }
    }
    var credits: [CodexResetCredit]?
    var quota: AgentQuota?
}
enum CodexResetOutcome: String, Codable {
    case reset, nothingToReset, noCredit, alreadyRedeemed
    @MainActor func message(_ p: Preferences) -> String {
        switch self {
        case .reset: p.text("Codex 额度已重置", "Codex quota reset")
        case .nothingToReset: p.text("当前额度暂无需重置", "Current quota does not need resetting.")
        case .noCredit: p.text("暂无可用重置卡", "No reset cards available")
        case .alreadyRedeemed: p.text("该重置卡已使用", "This reset card has already been used.")
        }
    }
}
struct CodexResetResult: Codable, Equatable {
    var outcome: CodexResetOutcome
    var available_count: Int?
    var credits: [CodexResetCredit]?
    var quota: AgentQuota?
    var summary: CodexResetCredits? {
        available_count.map { CodexResetCredits(available_count: $0, credits: credits, quota: quota) }
    }
}

struct QuotaWindow: Codable, Equatable {
    var name: String?
    var group: String?
    var used_percent: Double?
    var resets_at: String?

    init(name: String? = nil, group: String? = nil, used_percent: Double? = nil, resets_at: String? = nil) {
        self.name = name
        self.group = group?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.used_percent = used_percent
        self.resets_at = resets_at
        if self.group?.isEmpty == true { self.group = nil }
        // Old snapshots encoded the model group in the window name.
        if self.group == nil, let name, let separator = name.range(of: " · ", options: .backwards) {
            let prefix = name[..<separator.lowerBound].trimmingCharacters(in: .whitespacesAndNewlines)
            let suffix = name[separator.upperBound...].trimmingCharacters(in: .whitespacesAndNewlines)
            if !prefix.isEmpty && !suffix.isEmpty {
                self.group = prefix
                self.name = suffix
            }
        }
    }

    init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        self.init(name: try values.decodeIfPresent(String.self, forKey: .name),
                  group: try values.decodeIfPresent(String.self, forKey: .group),
                  used_percent: try values.decodeIfPresent(Double.self, forKey: .used_percent),
                  resets_at: try values.decodeIfPresent(String.self, forKey: .resets_at))
    }
}

struct HardwarePart: Equatable {
    var text: String
    var high = false
    var detail: String? = nil
}

struct NodeHardware: Equatable {
    var sharedLabel: String?
    var cpu, memory, gpu: HardwarePart?
    var parts: [HardwarePart] { [cpu, memory, gpu].compactMap { $0 } }
}

private func validTelemetryPercent(_ value: Double?) -> Double? {
    guard let value, value.isFinite, (0...100).contains(value) else { return nil }
    return value
}

extension Node {
    func hardwareLoad(chinese: Bool, compact: Bool = false) -> NodeHardware? {
        // Explicit mobile device types always win, even over a stale cloud
        // kind or a mistakenly supplied metrics snapshot.
        guard online, !isCloud, !isBrowser, device_type == "desktop" || device_type == "server",
              let metrics else { return nil }
        var load = NodeHardware(sharedLabel: metrics.scope == "shared" ? (chinese ? "共享" : "Shared") : nil)
        if let cpu = validTelemetryPercent(metrics.cpu_percent) {
            load.cpu = .init(text: "CPU \(Int(cpu.rounded()))%", high: cpu >= 85)
        }
        func gb(_ bytes: Double) -> String {
            let value = bytes / 1_073_741_824
            return value < 1 ? String(format: "%.1f", value) : String(format: "%.0f", value.rounded())
        }
        func occupied(_ used: Double, _ total: Double) -> String {
            compact ? "\(Int((100 * used / total).rounded()))%" : "\(gb(used))/\(gb(total)) GB"
        }
        if let used = metrics.memory_used_bytes, let total = metrics.memory_total_bytes,
           used.isFinite, total.isFinite, used >= 0, total > 0, used <= total {
            load.memory = .init(text: "\(chinese ? "内存" : "RAM") \(occupied(used, total))", high: used / total >= 0.9)
        }
        if let gpu = validTelemetryPercent(metrics.gpu_percent), let name = metrics.gpu_name, !name.isEmpty {
            load.gpu = .init(text: "GPU \(Int(gpu.rounded()))%", high: gpu >= 85, detail: metrics.gpu_name)
        }
        return load.parts.isEmpty ? nil : load
    }
}

struct RemainingQuotaWindow: Equatable {
    let name: String
    let group: String?
    let label: String
    let duration: String?
    let unit: String?
    let remaining: Double
    let reset: Date?

    var percentage: String { "\(Int(remaining.rounded()))%" }
    var warning: Bool { remaining <= 15 }

    init?(window: QuotaWindow, now: Date) {
        guard let name = window.name?.trimmingCharacters(in: .whitespacesAndNewlines), !name.isEmpty,
              let used = window.used_percent, used.isFinite else { return nil }
        self.name = name
        remaining = min(100, max(0, 100 - used))
        if let value = window.resets_at {
            let iso = ISO8601DateFormatter()
            iso.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            let fractional = iso.date(from: value)
            iso.formatOptions = [.withInternetDateTime]
            guard let reset = fractional ?? iso.date(from: value), reset > now else { return nil }
            self.reset = reset
        } else { reset = nil }
        group = window.group
        let windowName = name
        let pattern = #"^([0-9]+)\s*[- ]?\s*(分钟|小时|天|周|minutes?|mins?|m|hours?|hrs?|h|days?|d|weeks?|w)(?:\s*(?:窗口|window))?$"#
        if let match = try? NSRegularExpression(pattern: pattern, options: .caseInsensitive)
            .firstMatch(in: windowName, range: NSRange(windowName.startIndex..., in: windowName)),
           let numberRange = Range(match.range(at: 1), in: windowName),
           let unitRange = Range(match.range(at: 2), in: windowName) {
            let number = String(windowName[numberRange])
            let rawUnit = windowName[unitRange].lowercased()
            let shortUnit: String
            switch rawUnit {
            case "分钟", "m", "min", "mins", "minute", "minutes": shortUnit = "m"
            case "小时", "h", "hr", "hrs", "hour", "hours": shortUnit = "h"
            case "天", "d", "day", "days": shortUnit = "d"
            default: shortUnit = "w"
            }
            duration = number
            unit = shortUnit
            label = number + shortUnit
        } else {
            duration = nil; unit = nil; label = windowName
        }
    }

    func resetText(chinese: Bool, now: Date = .now) -> String? {
        guard let reset else { return nil }
        let minutes = max(1, Int(ceil(reset.timeIntervalSince(now) / 60)))
        let days = minutes / 1440
        let hours = minutes % 1440 / 60
        let remainder = minutes % 60
        let parts: [String]
        if days > 0 {
            parts = [chinese ? "\(days)天" : "\(days)d"] + (hours > 0 ? [chinese ? "\(hours)小时" : "\(hours)h"] : [])
        } else if hours > 0 {
            parts = [chinese ? "\(hours)小时" : "\(hours)h"] + (remainder > 0 ? [chinese ? "\(remainder)分钟" : "\(remainder)m"] : [])
        } else {
            parts = [chinese ? "\(remainder)分钟" : "\(remainder)m"]
        }
        return chinese ? parts.joined() + "后重置" : "Resets in " + parts.joined(separator: " ")
    }

    func description(chinese: Bool, now: Date = .now, includeGroup: Bool = true) -> String {
        let fullName: String
        if let duration, let unit {
            let units = chinese ? ["m": "分钟", "h": "小时", "d": "天", "w": "周"] : ["m": "minute", "h": "hour", "d": "day", "w": "week"]
            fullName = duration + (chinese ? "" : "-") + (units[unit] ?? unit)
        } else { fullName = label }
        let windowName = duration == nil ? fullName : fullName + (chinese ? "窗口" : " window")
        let usage = chinese ? "\(windowName)剩余 \(percentage)" : "\(windowName): \(percentage) left"
        return [includeGroup ? group : nil, usage, resetText(chinese: chinese, now: now)].compactMap { $0 }.joined(separator: " · ")
    }
}

struct RemainingQuotaGroup: Equatable {
    let title: String?
    var windows: [RemainingQuotaWindow]

    /// Preserve first appearance of each group and the order of its windows.
    static func grouped(_ windows: [RemainingQuotaWindow]) -> [Self] {
        var groups: [Self] = []
        for window in windows {
            if let index = groups.firstIndex(where: { $0.title == window.group }) {
                groups[index].windows.append(window)
            } else {
                groups.append(.init(title: window.group, windows: [window]))
            }
        }
        return groups
    }

    func descriptions(chinese: Bool, now: Date = .now) -> [String] {
        windows.map { $0.description(chinese: chinese, now: now, includeGroup: false) }
    }
}

extension NodeAgent {
    func remainingQuotaWindows(now: Date = .now) -> [RemainingQuotaWindow] {
        guard enabled else { return [] }
        return quota?.remainingWindows(now: now) ?? []
    }
}
extension AgentQuota {
    func remainingWindows(now: Date) -> [RemainingQuotaWindow] {
        (windows ?? []).compactMap { RemainingQuotaWindow(window: $0, now: now) }
    }
}
struct TaskActivity: Codable, Identifiable, Equatable {
    var message_id: String?
    var action_title: String?
    var id: String
    var activity_type: String
    var status: String
    var summary: String = ""
    var task_id: String? = nil
    var bot_id: String? = nil
    var session_id: String? = nil
    var node_id: String? = nil
    var node_name: String? = nil
    var node_alias: String? = nil
    var target_bot_id: String? = nil
    var target_bot_name: String? = nil
    var updated_at: String = ""

    var activity_id: String?
    var decision_kind: String?
    var approval_id: String?
    var expires_at: String?
    var revision: Int?
    var decision_id: String?
    var task_epoch: Int?
    var source_bot_id: String?
    var source_bot_name: String?
    var reply_to_card_id: String?
    enum Channel: String, Codable { case returned, undelivered, disconnected, timeout, interrupted, receiptError = "receipt_error" }
    var channel_status: Channel?
    var receipt_source: String?
    var created_at: String?
    var created_seq: Int64?

    func current(in task: WorkspaceTask) -> Bool { task_epoch == nil || task_epoch == task.epoch }
    func reviewable(in task: WorkspaceTask) -> Bool {
        task.isActive && current(in: task) && activity_type == "needs_you" && status == "needs-you" &&
            (expires_at == nil || Conversation.parseDate(expires_at) > Date()) &&
            !(bot_id ?? "").isEmpty && !(session_id ?? "").isEmpty && id != task.id
    }
    var uniqueKey: String { activity_type + ":" + (activity_id ?? id) }
    var isActive: Bool { ["queued", "running", "waiting_user", "needs-you"].contains(status) }

    init(id: String, activity_type: String, status: String, summary: String = "",
         task_id: String? = nil, bot_id: String? = nil, session_id: String? = nil,
         node_id: String? = nil, node_name: String? = nil, node_alias: String? = nil,
         target_bot_id: String? = nil, target_bot_name: String? = nil, updated_at: String = "") {
        self.id = id; self.activity_type = activity_type; self.status = status; self.summary = summary
        self.task_id = task_id; self.bot_id = bot_id; self.session_id = session_id
        self.node_id = node_id; self.node_name = node_name; self.node_alias = node_alias
        self.target_bot_id = target_bot_id; self.target_bot_name = target_bot_name; self.updated_at = updated_at
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        message_id = try c.decodeIfPresent(String.self, forKey: .message_id)
        action_title = try c.decodeIfPresent(String.self, forKey: .action_title)
        task_epoch = try c.decodeIfPresent(Int.self, forKey: .task_epoch)
        source_bot_id = try c.decodeIfPresent(String.self, forKey: .source_bot_id)
        source_bot_name = try c.decodeIfPresent(String.self, forKey: .source_bot_name)
        reply_to_card_id = try c.decodeIfPresent(String.self, forKey: .reply_to_card_id)
        receipt_source = try c.decodeIfPresent(String.self, forKey: .receipt_source)
        channel_status = try? c.decode(Channel.self, forKey: .channel_status)
        created_at = try c.decodeIfPresent(String.self, forKey: .created_at)
        created_seq = try c.decodeIfPresent(Int64.self, forKey: .created_seq)
        activity_type = try c.decode(String.self, forKey: .activity_type)
        activity_id = try c.decodeIfPresent(String.self, forKey: .activity_id)
        decision_kind = try c.decodeIfPresent(String.self, forKey: .decision_kind)
        approval_id = try c.decodeIfPresent(String.self, forKey: .approval_id)
        expires_at = try c.decodeIfPresent(String.self, forKey: .expires_at)
        revision = try c.decodeIfPresent(Int.self, forKey: .revision)
        decision_id = try c.decodeIfPresent(String.self, forKey: .decision_id)
        status = try c.decode(String.self, forKey: .status)
        summary = try c.decodeIfPresent(String.self, forKey: .summary) ?? ""
        task_id = try c.decodeIfPresent(String.self, forKey: .task_id)
        bot_id = try c.decodeIfPresent(String.self, forKey: .bot_id)
        session_id = try c.decodeIfPresent(String.self, forKey: .session_id)
        node_id = try c.decodeIfPresent(String.self, forKey: .node_id)
        node_name = try c.decodeIfPresent(String.self, forKey: .node_name)
        node_alias = try c.decodeIfPresent(String.self, forKey: .node_alias)
        target_bot_id = try c.decodeIfPresent(String.self, forKey: .target_bot_id)
        target_bot_name = try c.decodeIfPresent(String.self, forKey: .target_bot_name)
        updated_at = try c.decodeIfPresent(String.self, forKey: .updated_at) ?? ""
    }
}

struct WorkspaceTask: Codable, Identifiable, Equatable {
    var version: Int? = 1
    var epoch = 1
    var schedule_id: String?
    var done_means: String?
    var completion_note: String?
    var cancel_reason: String?
    var last_activity_at: String?
    var id: String
    var code: String = ""
    var bot_id: String? = nil
    var bot_name: String? = nil
    var session_id: String? = nil
    var session_title: String? = nil
    var title: String
    var description: String = ""
    var summary: String = ""
    var status: String
    var created_at: String = ""
    var updated_at: String = ""
    var closed_at: String? = nil
    var activities: [TaskActivity] = []

    var terminalNote: String? {
        let value = status == "done" ? completion_note : status == "canceled" ? cancel_reason : nil
        guard let note = value?.trimmingCharacters(in: .whitespacesAndNewlines), !note.isEmpty,
              note != summary.trimmingCharacters(in: .whitespacesAndNewlines) else { return nil }
        return note
    }
    var isActive: Bool { status != "done" && status != "canceled" }
    func handoffActivity(_ cardID: String) -> TaskActivity? {
        let matches = activities.filter { $0.id == cardID }
        guard !cardID.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              matches.count == 1, let row = matches.first, (row.activity_id ?? row.id) == cardID,
              (row.task_id ?? id) == id, ["device_run", "collaboration", "receipt"].contains(row.activity_type)
        else { return nil }
        return row
    }
    var reviews: [TaskActivity] { activities.filter { $0.reviewable(in: self) } }
    var isPlanned: Bool { status == "planned" }
    var isInProgress: Bool { ["doing", "needs-you", "blocked"].contains(status) }
    func matches(_ query: String) -> Bool {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        return term.isEmpty || code.localizedCaseInsensitiveContains(term) || title.localizedCaseInsensitiveContains(term)
    }
    var displaySummary: String { !summary.isEmpty ? summary : description }

    init(id: String,
         bot_id: String? = nil, bot_name: String? = nil, session_id: String? = nil, session_title: String? = nil,
         title: String, description: String = "", summary: String = "", status: String,
         created_at: String = "", updated_at: String = "", closed_at: String? = nil, activities: [TaskActivity] = [],
         code: String = "") {
        self.id = id; self.code = code
        self.bot_id = bot_id; self.bot_name = bot_name; self.session_id = session_id; self.session_title = session_title
        self.title = title; self.description = description; self.summary = summary; self.status = status
        self.created_at = created_at; self.updated_at = updated_at; self.closed_at = closed_at; self.activities = activities
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        code = try c.decodeIfPresent(String.self, forKey: .code) ?? ""
        bot_id = try c.decodeIfPresent(String.self, forKey: .bot_id)
        bot_name = try c.decodeIfPresent(String.self, forKey: .bot_name)
        session_id = try c.decodeIfPresent(String.self, forKey: .session_id)
        session_title = try c.decodeIfPresent(String.self, forKey: .session_title)
        title = try c.decode(String.self, forKey: .title)
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        summary = try c.decodeIfPresent(String.self, forKey: .summary) ?? ""
        status = try c.decode(String.self, forKey: .status)
        created_at = try c.decodeIfPresent(String.self, forKey: .created_at) ?? ""
        updated_at = try c.decodeIfPresent(String.self, forKey: .updated_at) ?? ""
        closed_at = try c.decodeIfPresent(String.self, forKey: .closed_at)
        version = try c.decodeIfPresent(Int.self, forKey: .version)
        epoch = try c.decodeIfPresent(Int.self, forKey: .epoch) ?? 1
        schedule_id = try c.decodeIfPresent(String.self, forKey: .schedule_id)
        done_means = try c.decodeIfPresent(String.self, forKey: .done_means)
        completion_note = try c.decodeIfPresent(String.self, forKey: .completion_note)
        cancel_reason = try c.decodeIfPresent(String.self, forKey: .cancel_reason)
        last_activity_at = try c.decodeIfPresent(String.self, forKey: .last_activity_at)
        activities = try c.decodeIfPresent([TaskActivity].self, forKey: .activities) ?? []
    }
}

enum TaskFilter: String, CaseIterable, Identifiable {
    case open = "active", needsYou = "needs-you", doing, todo, planned, done, canceled
    static let active: [Self] = [.needsYou, .doing, .todo, .planned]
    var id: String { rawValue }
    var isHistory: Bool { self == .done || self == .canceled }

    func includes(_ task: WorkspaceTask) -> Bool {
        if self == .open { return task.isActive }
        if !task.reviews.isEmpty { return self == .needsYou }
        if task.status == "blocked" || task.status == "needs-you" { return self == .doing }
        return task.status == rawValue
    }

    @MainActor func label(_ p: Preferences) -> String {
        self == .open ? p.text("未完成", "Open") : p.taskStatus(rawValue)
    }

}

extension Array where Element == WorkspaceTask {
    var planQueue: [WorkspaceTask] {
        filter { TaskFilter.planned.includes($0) }.sorted {
            (Conversation.parseDate($0.created_at), $0.id) < (Conversation.parseDate($1.created_at), $1.id)
        }
    }
}

struct TaskProjection: Codable, Equatable {
    var tasks: [WorkspaceTask]
}

struct TaskMutationResult: Decodable {
    let task: WorkspaceTask
    let has_active_workers: Bool

    private enum CodingKeys: String, CodingKey { case has_active_workers }

    init(from decoder: Decoder) throws {
        task = try WorkspaceTask(from: decoder)
        has_active_workers = try decoder.container(keyedBy: CodingKeys.self).decodeIfPresent(Bool.self, forKey: .has_active_workers) ?? false
    }
}

typealias TaskReopenResult = TaskMutationResult

struct WorkspaceAction: Codable, Equatable {
    var proposal_id: String
    var action: String
    var target_id: String
    var affected_members: [String]? = nil
    var node_name: String?
    var paths: [String]?
    var reason: String?


    private static func readable(_ value: String) -> Bool {
        !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
        !value.unicodeScalars.contains { [.control, .format, .lineSeparator, .paragraphSeparator].contains($0.properties.generalCategory) }
    }

    func valid(for card: QuestionCard, messageID: String) -> Bool {
        guard Self.readable(proposal_id), Self.readable(target_id) else { return false }
            return ["update_skill", "delete_skill", "disable_device_agent", "trigger_update"].contains(action)
                && (card.target_kind ?? "").isEmpty && (card.target_id == nil || card.target_id == target_id)
                && paths == nil && node_name == nil && reason == nil
    }

    func displayTitle(chinese: Bool) -> String {
        switch action {
        case "update_skill": chinese ? "修改技能" : "Update skill"
        case "delete_skill": chinese ? "删除技能" : "Delete skill"
        case "trigger_update": chinese ? "更新并重启设备" : "Update and restart device"
        case "disable_device_agent": chinese ? "关停设备智能体" : "Disable device agent"
        default: chinese ? "确认更改" : "Review change"
        }
    }
}

struct AvatarAsset: Codable, Identifiable, Equatable {
    var id: String; var file_id: String; var filename: String; var protected: Bool
    var exclusive_to: String? = nil
}
struct QuestionOption: Codable, Identifiable, Equatable {
    var id: String; var label: String; var recommended: Bool?; var reason: String?; var online: Bool?; var agent_count: Int?
}
struct QuestionField: Codable, Identifiable, Equatable {
    var id: String; var label: String; var mode: String; var options: [QuestionOption]; var `default`: [String]?; var custom_input: Bool?
}

private extension KeyedDecodingContainer {
    func decode(_ type: [QuestionOption].Type, forKey key: Key) throws -> [QuestionOption] {
        try decodeIfPresent(type, forKey: key) ?? []
    }
}
struct WorkerDecision: Codable, Equatable {
    var live_request: String? = nil
    struct Answer: Codable, Equatable { var option_label: String; var custom_input: String }
    var answer: Answer? = nil
    struct Option: Codable, Identifiable, Equatable {
        var id: String; var label: String; var style: String? = nil
        var description: String? = nil; var recommended: Bool? = nil

        // Match the worker-decision cancellation contract, not the localized label.
        var isCancellation: Bool {
            let key = id.lowercased()
            return key == "cancel" || key == "reject" ||
                (style == "danger" && ["cancel", "reject", "deny"].contains { key.contains($0) })
        }
    }
    var worker_id: String; var question_id: String; var kind: String
    var node_id: String? = nil; var node_name: String? = nil
    var title: String; var summary: String
    var guide: String? = nil; var blocked_path: String? = nil
    var options: [Option]; var allow_custom_input: Bool? = nil
    var isPermission: Bool { kind == "permission" }
    func optionsIncludingCancellation(cancelLabel: String) -> [Option] {
        if options.contains(where: \.isCancellation) { return options }
        return options + [.init(id: "cancel", label: cancelLabel, style: "danger")]
    }
}
struct BotCollaboration: Codable, Identifiable, Equatable {
    var task_id: String? = nil
    var activity_id: String?
    var id: String
    var kind: String
    var from_bot_id: String
    var to_bot_id: String
    var origin_session_id: String
    var target_session_id: String
    var title: String
    var status: String
    var progress_note: String?
    var result_summary: String?
    var error_message: String?
    var expect_reply: Bool? = nil
    var expectsReply: Bool { expect_reply != false }
    func affectsSession(_ id: String) -> Bool { target_session_id == id || (origin_session_id == id && expectsReply) }
    var executing: Bool { status == "queued" || status == "running" }
    var active: Bool { executing || status == "waiting_user" }
    var summary: String? {
        (active ? [progress_note] : [result_summary, error_message, progress_note]).compactMap { $0 }.first { !$0.isEmpty }
    }
}
struct ConversationBackgroundWork {
    var workers: [SessionWorker] = []
    var collaborations: [BotCollaboration] = []
    var count: Int { workers.count + collaborations.count }
    var isEmpty: Bool { count == 0 }
}

extension Conversation {
    func backgroundWork(workspaceWorkers: [Worker], collaborations: [BotCollaboration]) -> ConversationBackgroundWork {
        let linked = Set(messages.compactMap { $0.task_card?.id ?? $0.workerDecision?.worker_id })
        let rows = workspaceWorkers.filter { $0.session_id == id || ($0.session_id == nil && linked.contains($0.id)) }
            .map { SessionWorker(task_id: $0.task_id, id: $0.id, status: $0.status, summary: $0.log_summary,
                                 node_id: $0.node_id, stop_id: $0.stop_id, started_at: $0.started_at) }
        return ConversationBackgroundWork(
            workers: rows.filter(\.executing).sorted { $0.id < $1.id },
            collaborations: collaborations.filter { $0.origin_session_id == id && $0.expectsReply && $0.executing }
        )
    }
}
struct QuestionCard: Codable, Equatable {
    var receipt_failed: Bool?
    var kind: String; var title: String; var name: String; var description: String
    var fields: [QuestionField]
    var version: Int?
    var decision: String?
    var collaboration: BotCollaboration? = nil
    var worker_decision: WorkerDecision? = nil
    var workspace_action: WorkspaceAction? = nil
    var target_kind: String?
    var target_id: String?
    var decision_id: String?
    var revision: Int?
    var device: String?
    var bot_id: String?
    var workspaceRequest: Bool { kind == "workspace-action" || workspace_action != nil || target_kind == "working-folder-grant" }
    var task_id: String?
    var activity_id: String?
    var approval_id: String?
    var operation: String?
    var target: String?
    var expires_at: String?

    var deadline: Date? {
        guard let expires_at else { return nil }
        return try? Date.ISO8601FormatStyle(includingFractionalSeconds: expires_at.contains(".")).parse(expires_at)
    }

    init(kind: String, title: String, name: String, description: String, fields: [QuestionField],
         worker_decision: WorkerDecision? = nil,
         workspace_action: WorkspaceAction? = nil) {
        self.kind = kind; self.title = title; self.name = name; self.description = description
        self.fields = fields
        self.worker_decision = worker_decision; self.workspace_action = workspace_action
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = (try? c.decode(String.self, forKey: .kind)) ?? ""
        target_kind = try? c.decode(String.self, forKey: .target_kind)
        target_id = try? c.decode(String.self, forKey: .target_id)
        decision_id = try c.decodeIfPresent(String.self, forKey: .decision_id)
        revision = try? c.decode(Int.self, forKey: .revision)
        device = try? c.decode(String.self, forKey: .device)
        bot_id = try? c.decode(String.self, forKey: .bot_id)
        receipt_failed = try c.decodeIfPresent(Bool.self, forKey: .receipt_failed)
        // Never route malformed workspace requests through a different card handler.
        if kind == "workspace-action" {
            workspace_action = try? c.decode(WorkspaceAction.self, forKey: .workspace_action)
        } else if target_kind == "working-folder-grant" || (c.contains(.workspace_action) && (try? c.decodeNil(forKey: .workspace_action)) != true) {
            kind = "workspace-action"
        }
        worker_decision = kind == "worker-decision" ? try c.decodeIfPresent(WorkerDecision.self, forKey: .worker_decision) : nil
        collaboration = kind == "bot-collaboration" ? try c.decodeIfPresent(BotCollaboration.self, forKey: .collaboration) : nil
        task_id = try c.decodeIfPresent(String.self, forKey: .task_id)
        activity_id = try c.decodeIfPresent(String.self, forKey: .activity_id)
        approval_id = try c.decodeIfPresent(String.self, forKey: .approval_id)
        operation = try c.decodeIfPresent(String.self, forKey: .operation)
        target = try c.decodeIfPresent(String.self, forKey: .target)
        expires_at = try c.decodeIfPresent(String.self, forKey: .expires_at)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? worker_decision?.title ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? worker_decision?.summary ?? ""
        fields = try c.decodeIfPresent([QuestionField].self, forKey: .fields) ?? []
        version = try? c.decode(Int.self, forKey: .version)
        decision = try c.decodeIfPresent(String.self, forKey: .decision)
    }
}
struct ExecutionRoute: Codable, Equatable {
    struct Option: Codable, Identifiable, Equatable { var id: String; var name: String; var online: Bool; var engines: [String]; var recommended: Bool? = nil }
    struct Candidate: Codable, Identifiable, Equatable { var engine: String; var name: String; var id: String { engine } }
    var status: String; var node_id: String?; var node_name: String?; var engine: String?; var message: String; var options: [Option]?
    var model: String? = nil
    var thinking: String? = nil
    var task_id: String?
    var activity_id: String?
    var candidates: [Candidate]? = nil
    var alternatives: [Candidate] { (candidates ?? []).filter { !$0.engine.isEmpty && $0.engine != engine } }
}
struct Worker: Codable, Identifiable, Equatable {
    var updated_at: String? = nil
    var user_id: String? = nil
    var task_id: String? = nil
    var id: String; var bot_id: String; var task: String; var status: String
    var node_id: String; var engine: String; var log_summary: String
    var session_id: String? = nil
    var model: String? = nil
    var thinking: String? = nil
    var stop_id, started_at: String?
    var active: Bool { SessionWorker.isActive(status) }
}
struct SessionWorker: Codable, Identifiable, Equatable {
    var task_id: String? = nil
    var id: String; var status: String; var summary: String?; var error: String?; var updated_at: String?
    var node_id, stop_id, started_at: String?
    static func isActive(_ status: String) -> Bool { ["queued", "running", "waiting_user"].contains(status) }
    var active: Bool { Self.isActive(status) }
    var executing: Bool { status == "queued" || status == "running" }
}
enum ConnectorKind: String, Codable, CaseIterable, Identifiable {
    case feishu, wechat, webhook
    var id: String { rawValue }
    var symbol: String {
        switch self {
        case .feishu: "paperplane"
        case .wechat: "bubble.left.and.bubble.right"
        case .webhook: "link"
        }
    }
    @MainActor func label(_ p: Preferences) -> String {
        switch self {
        case .feishu: p.text("飞书", "Feishu")
        case .wechat: p.text("企业微信", "WeCom")
        case .webhook: p.text("自定义 Webhook", "Custom Webhook")
        }
    }
}

struct ConnectorConfig: Codable, Equatable {
    var app_id: String?
    var bot_id: String?
    var allowed_senders: [String]?
    var has_app_secret: Bool?
    var has_secret: Bool?
    var inbound_enabled: Bool?
    var outbound_enabled: Bool?
    var adapter: String?
    var permission: String?
    var session_mode: String?
    var rate_limit_per_hour: Int?
    var inbound_url: String?
    var inbound_secret_hint: String?
    var target_url: String?
    var http_method: String?
    var signing_header: String?
    var has_outbound_secret: Bool?
    var reply_callback: Bool?
    var events: [String]?
}

struct Connector: Codable, Identifiable, Equatable {
    var default_topic_id: String? = nil
    var topic_unavailable: Bool? = nil
    var trust_mode: String? = nil
    var bound_sender: String? = nil
    var id: String
    var bot_id: String
    var kind: ConnectorKind
    var name: String
    var enabled: Bool
    var configured: Bool
    var status: String
    var config: ConnectorConfig
    var deliveries: [BotWebhookDelivery]?
    var last_tested_at: String?
    var last_test_ok: Bool?
    var last_test_error: String?
}

// The write response can carry a credential. Ordinary workspace records cannot.
struct ConnectorWriteResponse: Decodable {
    let connector: Connector
    let secret: String?
    private enum CodingKeys: String, CodingKey { case inbound_secret }
    init(from decoder: Decoder) throws {
        connector = try Connector(from: decoder)
        secret = try decoder.container(keyedBy: CodingKeys.self).decodeIfPresent(String.self, forKey: .inbound_secret)
    }
    init(_ connector: Connector, secret: String? = nil) { self.connector = connector; self.secret = secret }
}

struct ConnectorDraft {
    let kind: ConnectorKind
    var name: String
    var enabled: Bool
    var account: String
    var secret = ""
    var hasSecret: Bool
    var senders: String
    var inbound: Bool
    var outbound: Bool
    var adapter: WebhookAdapter
    var defaultTopicID: String
    var trust: ConnectorTrust
    var bindingCode = ""
    var mode: WebhookSessionMode
    var rate: String
    var target: String
    var method: String
    var header: String
    var outboundSecret = ""
    var clearSecret = false
    var reply: Bool
    var events: Set<String>
    static let eventKeys = ["worker.completed", "worker.failed", "schedule.failed", "bot.send"]
    init(_ kind: ConnectorKind, source: Connector? = nil) {
        self.kind = kind
        let config = source?.config ?? .init()
        name = source?.name ?? ""
        enabled = source?.enabled ?? true
        account = (kind == .feishu ? config.app_id : config.bot_id) ?? ""
        hasSecret = (kind == .feishu ? config.has_app_secret : config.has_secret) ?? false
        senders = (config.allowed_senders ?? []).joined(separator: ", ")
        inbound = config.inbound_enabled ?? true
        outbound = config.outbound_enabled ?? false
        adapter = WebhookAdapter(rawValue: config.adapter ?? "") ?? .standard
        defaultTopicID = source?.default_topic_id ?? ""
        trust = ConnectorTrust(rawValue: source?.trust_mode ?? "") ?? .approval
        mode = WebhookSessionMode(rawValue: config.session_mode ?? "") ?? .reuse
        rate = String(config.rate_limit_per_hour ?? 60)
        target = config.target_url ?? ""
        method = config.http_method == "PUT" ? "PUT" : "POST"
        header = config.signing_header.flatMap { $0.isEmpty ? nil : $0 } ?? "X-Skiff-Signature-256"
        reply = config.reply_callback ?? false
        events = Set(config.events ?? [])
    }
    private func trimmed(_ text: String) -> String { text.trimmingCharacters(in: .whitespacesAndNewlines) }
    var valid: Bool {
        guard !trimmed(name).isEmpty, trimmed(name).count <= 120 else { return false }
        if kind != .webhook { return !trimmed(account).isEmpty && (hasSecret || !trimmed(secret).isEmpty) }
        guard inbound || outbound, !inbound || (1...300).contains(Int(rate) ?? 0) else { return false }
        guard outbound else { return true }
        guard let url = URLComponents(string: trimmed(target)), url.scheme?.lowercased() == "https",
              url.host?.isEmpty == false, url.user == nil, url.password == nil else { return false }
        let reservedHeaders = ["host", "content-type", "content-length", "transfer-encoding", "connection", "trailer", "upgrade", "te", "proxy-authorization", "proxy-authenticate"]
        return !reservedHeaders.contains(trimmed(header).lowercased()) && trimmed(header).range(of: #"^[!#$%&'*+.^_`|~0-9A-Za-z-]+$"#, options: .regularExpression) != nil
    }

    private var configuration: [String: AnyHashable] {
        if kind != .webhook {
            var seen = Set<String>()
            let ids = senders.components(separatedBy: CharacterSet(charactersIn: ",，").union(.newlines)).map(trimmed).filter { !$0.isEmpty && seen.insert($0).inserted }
            var fields: [String: AnyHashable] = [kind == .feishu ? "app_id" : "bot_id": trimmed(account), "allowed_senders": ids]
            if !secret.isEmpty { fields[kind == .feishu ? "app_secret" : "secret"] = secret }
            return fields
        }
        var fields: [String: AnyHashable] = ["inbound_enabled": inbound, "outbound_enabled": outbound, "reply_callback": inbound && outbound && reply]
        if inbound {
            fields["adapter"] = adapter.rawValue
            fields["session_mode"] = mode.rawValue
            fields["rate_limit_per_hour"] = Int(rate)
        }
        if outbound {
            fields["target_url"] = trimmed(target)
            fields["http_method"] = method
            fields["signing_header"] = trimmed(header)
            fields["events"] = Self.eventKeys.filter(events.contains)
            if clearSecret || !outboundSecret.isEmpty { fields["outbound_secret"] = clearSecret ? "" : outboundSecret }
        }
        return fields
    }
    func matchesCreated(_ row: Connector) -> Bool {
        guard row.kind == kind, row.name == trimmed(name), row.enabled == enabled,
              (row.default_topic_id ?? "") == defaultTopicID else { return false }
        var expected = self
        expected.secret = ""
        expected.outboundSecret = ""
        expected.clearSecret = false
        return expected.configuration == ConnectorDraft(kind, source: row).configuration
    }
    func fields(from baseline: Connector?) -> [String: Any] {
        let original = baseline.map { ConnectorDraft(kind, source: $0) }
        var result = [String: Any]()
        if baseline == nil { result["kind"] = kind.rawValue }
        if (kind != .webhook || inbound) && (original?.defaultTopicID ?? "") != defaultTopicID {
            result["default_topic_id"] = defaultTopicID
        }
        if original?.trust != trust { result["trust_mode"] = trust.rawValue }
        if trust == .full && !bindingCode.isEmpty { result["binding_code"] = trimmed(bindingCode) }
        if trimmed(name) != baseline?.name { result["name"] = trimmed(name) }
        if enabled != baseline?.enabled { result["enabled"] = enabled }
        let previous = original?.configuration ?? [:]
        let changes = configuration.filter { previous[$0.key] != $0.value }.mapValues(\.base)
        if !changes.isEmpty { result["config"] = changes }
        return result
    }
}

struct ConnectorTestResult: Codable, Equatable {
    var ok: Bool
    var status: String
    var http_status: Int?
    var message: String
    var tested_at: String
}
struct ConnectorStatus: Codable { var enabled: Bool; var configured: Bool; var status: String; var last_test_ok: Bool?; var last_tested_at: String?; var last_test_error: String? }
struct Attachment: Codable, Identifiable, Equatable {
    var id: String; var filename: String; var mime_type: String; var size_bytes: Int64
    var kind: String; var content_url: String?
    var cleared: Bool? = nil
    var deleting: Bool? = nil
    var isImage: Bool { kind == "image" }
    var sizeLabel: String { ByteCountFormatter.string(fromByteCount: size_bytes, countStyle: .file) }
}
struct ChatResponse: Codable {
    var text: String?; var session_id: String; var question_card: QuestionCard?; var execution_route: ExecutionRoute?
    var attachments: [Attachment]? = nil
    var messages: [ChatMessage]? = nil
    var message_id: String? = nil
    var queued: Bool? = nil
    var session: Conversation? = nil
    var message: ChatMessage? = nil
}
struct SessionCreationResponse: Decodable {
    let session: Conversation
    private enum CodingKeys: String, CodingKey { case session }
    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        if let row = try container.decodeIfPresent(Conversation.self, forKey: .session) { session = row }
        else { session = try Conversation(from: decoder) }
    }
}
struct StopChatResponse: Decodable {
    var session: Conversation
    var stopped_turn_id: String
    var interrupted_message_id: String
    var canceled_queued: Int
    var canceled_workers: Int?
}
struct MessageSource: Codable, Equatable {
    var kind: String
    var channel: String?
    var bot_name: String?

    @MainActor func label(_ p: Preferences) -> String? {
        switch kind {
        case "collaboration":
            return p.text("来自 ", "From ") + (bot_name.flatMap { $0.isEmpty ? nil : $0 } ?? p.text("其他派派", "another Pai"))
        case "forward", "admission":
            switch channel {
            case "feishu": return p.text("来自飞书", "From Feishu")
            case "wechat": return p.text("来自企业微信", "From WeCom")
            case "webhook": return p.text("来自 Webhook", "From Webhook")
            case "session": return p.text("来自其他会话", "From another chat")
            default: return nil
            }
        default: return nil
        }
    }
}

struct EngineSwitch: Codable, Equatable {
    var from_engine: String
    var to_engine: String
    var to_model: String
    func label(chinese: Bool) -> String {
        let from = AgentProbe.label(from_engine), to = AgentProbe.label(to_engine)
        return chinese ? "已从 \(from) 切换为 \(to)" : "Switched from \(from) to \(to)"
    }
}
struct DeviceFileRef: Codable, Equatable, Identifiable, Sendable {
    static let maximum = 10
    var node_id: String
    var device_name: String
    var name: String
    var path: String
    var size_bytes: Int64
    var is_directory: Bool
    var cleared: Bool? = nil
    var id: String { node_id + "\u{0}" + path }
    var fields: [String: Any] {
        ["node_id": node_id, "device_name": device_name, "name": name, "path": path,
         "size_bytes": size_bytes, "is_directory": is_directory]
    }
    func displayDevice(chinese: Bool) -> String {
        node_id == "cloud" && device_name.isEmpty ? (chinese ? AppEdition.cloud.zh : AppEdition.cloud.en) : device_name
    }
    static func validName(_ name: String) -> Bool {
        !name.isEmpty && name == name.trimmingCharacters(in: .whitespacesAndNewlines) &&
        name != "." && name != ".." && name.utf8.count <= 255 && !name.contains("/") && !name.contains("\\") &&
        name.rangeOfCharacter(from: .controlCharacters) == nil
    }
    static func received(_ row: FileTransfer, nodeID: String, deviceName: String, size: Int64) throws -> Self {
        guard row.status == "completed", row.target_node_id == nodeID, row.file_size == size, size > 0,
              let path = row.saved_path, path.count <= 2048, path.rangeOfCharacter(from: .controlCharacters) == nil,
              path.hasPrefix("/") || path.range(of: #"^[A-Za-z]:[/\\]"#, options: .regularExpression) != nil,
              let name = path.components(separatedBy: CharacterSet(charactersIn: "/\\")).last,
              validName(name) else { throw SkiffError.invalidResponse }
        return Self(node_id: nodeID, device_name: deviceName, name: name, path: path, size_bytes: size, is_directory: false)
    }
    static func uniqueName(_ name: String, exists: (String) -> Bool) -> String {
        let dot = name.lastIndex(of: ".").flatMap { $0 == name.startIndex ? nil : $0 } ?? name.endIndex
        let stem = name[..<dot], ext = name[dot...]
        var next = name, counter = 1
        while exists(next) { next = "\(stem) (\(counter))\(ext)"; counter += 1 }
        return next
    }
}

struct HandoffLine {
    let system: Bool
    let verb, name, subject: String
    var label: String { verb + " " + name + (subject.isEmpty ? "" : " · " + subject) }

    init(_ source: String, _ peer: String, _ title: String?, _ zh: Bool) {
        let incoming = source != "out"
        let dispatch = source == "dispatch", unknown = source == "unknown"
        system = dispatch || unknown
        verb = unknown ? (zh ? "收到" : "Received") : incoming ? (zh ? "来自" : "From") : (zh ? "发给" : "To")
        name = dispatch ? (zh ? "调度系统" : "Dispatch") : unknown ? (zh ? "反馈" : "Feedback") : peer
        subject = [system ? peer : "", NativeMarkdown.summary(title ?? "")].filter { !$0.isEmpty }.joined(separator: " · ")
    }
}

struct HandoffCard: Codable, Identifiable, Equatable {
    struct Peer: Codable, Equatable {
        var session_id, message_id: String
    }
    var peer: Peer?
    var elapsed_ms: Int64?
    struct FileRef: Codable, Equatable {
        var kind: String; var ref: String; var display_name: String; var size: Int64
        var task_id: String?
        var managed_copy: Bool?
    }
    var id: String; var kind: String; var task_code: String?; var task_id: String?
    var activity_id: String?
    var created_at: String; var created_seq: Int64
    var from_name: String?; var to_name: String?; var from_kind: String; var to_kind: String
    var status: String; var outcome: String?; var phase: String?; var progress_note: String?
    var reply_to_message_id: String?; var description: String; var result_summary: String?
    var need_callback: Bool; var attachments: [FileRef]?
    var reason: String?
    var output_report_id: String?
    var model, thinking: String?
    func executionLabel(chinese: Bool) -> String? {
        guard let model, !model.isEmpty else { return nil }
        guard let thinking, !thinking.isEmpty else { return model }
        return model + " · " + NodeAgent.thinkingLabel(thinking, chinese: chinese)
    }
    var title: String?
    var from_bot_id: String?
    var to_bot_id: String?
    var receipt: Bool { kind == "receipt" }
    var isReference: Bool {
        if receipt { return ["device", "pai"].contains(from_kind) }
        return kind == "request" && from_kind == "pai" && ["device", "pai"].contains(to_kind)
            && (status == "canceled" || (!need_callback && ["done", "failed"].contains(status)))
    }
    var receipt_source: String?
    var referenceBody: String { receipt ? description : result_summary ?? "" }

    func incoming(_ current: String?, name: String? = nil) -> Bool {
        if receipt { return from_kind == "device" || current == nil || from_bot_id != current }
        return to_kind == "pai" && (to_bot_id.map { $0 == current } ?? (name != nil && name == to_name))
    }

    func line(name: String, incoming: Bool? = nil, chinese: Bool) -> HandoffLine {
        let source = (incoming ?? receipt) ? (receipt ? receipt_source ?? "unknown" : "in") : "out"
        return HandoffLine(source, name, title, chinese)
    }

    static func flow(_ source: String, _ name: String, _ title: String?, _ zh: Bool) -> String {
        let action = switch source {
        case "out": zh ? "→ 向 \(name) 发起请求" : "→ Request to \(name)"
        case "in": zh ? "← 收到 \(name) 的请求" : "← Request from \(name)"
        case "reply": zh ? "← 收到 \(name) 的回执" : "← Reply from \(name)"
        case "dispatch": zh ? "← 收到调度反馈 · \(name)" : "← Dispatch feedback · \(name)"
        default: zh ? "← 收到反馈 · \(name)" : "← Feedback · \(name)"
        }
        let subject = NativeMarkdown.summary(title ?? "")
        return subject.isEmpty ? action : action + " · " + subject
    }
    var active: Bool { !receipt && ["pending", "running"].contains(status) }
    var displayStatus: String {
        if receipt && status == "failed" { return status }
        let value = outcome ?? phase ?? status
        return value == "done" ? "completed" : value == "pending" ? "queued" : value
    }
}
struct HandoffPage: Decodable { var cards: [HandoffCard] }
struct ReportPage: Decodable { var text: String; var next_offset: Int; var report_chars: Int }

// Presence alone disqualifies legacy handoff messages from canvas rendering.
struct LegacyHandoffMarker: Codable, Equatable {}

struct MessageQuote: Codable, Equatable {
    let message_id: String
    var answered: Bool?
    var role: String?
    var content: String?
    var available: Bool { (role == "user" || role == "assistant") && content != nil }
}

// Keep only the identity and original version in a draft. Resolve visible text from this session.
struct ReplyTarget: Codable, Equatable {
    let id: String
    let question: Bool
    let itemDecision: Bool
    let version: Int?
    var valid: Bool { !itemDecision || version.map { $0 > 0 } == true }

    func quote(in session: Conversation) -> MessageQuote {
        let message = source(in: session)
        let attachment = message?.attachments?.first { $0.deleting != true && !$0.filename.isEmpty }
        let text = message?.transcriptText ?? attachment?.filename ?? message?.local_files?.first?.name
        return MessageQuote(message_id: id, role: message?.role, content: text)
    }

    func source(in session: Conversation) -> ChatMessage? {
        guard let row = session.message(id), row.replyTarget == self else { return nil }
        return row
    }
}

struct MemoryUpdate: Codable, Equatable {
    private let added, edited, removed: Int

    // Discard a malformed update without losing the rest of a history page.
    init(from decoder: Decoder) {
        let c = try? decoder.container(keyedBy: CodingKeys.self)
        added = (try? c?.decode(Int.self, forKey: .added)) ?? -1
        edited = (try? c?.decode(Int.self, forKey: .edited)) ?? -1
        removed = (try? c?.decode(Int.self, forKey: .removed)) ?? -1
    }

    var valid: Bool {
        // Use the same exact integer range as the web client.
        let maxCount = 9_007_199_254_740_991
        return added >= 0 && edited >= 0 && removed >= 0 && added <= maxCount - edited &&
            added + edited <= maxCount - removed && added + edited + removed > 0
    }
    var allKinds: Bool { added > 0 && edited > 0 && removed > 0 }

    func label(chinese: Bool) -> String {
        var parts: [String] = []
        if added > 0 { parts.append(chinese ? "已添加 \(added) 项" : "\(added) added") }
        if edited > 0 { parts.append(chinese ? "已更正 \(edited) 项" : "\(edited) edited") }
        if removed > 0 { parts.append(chinese ? "已移除 \(removed) 项" : "\(removed) removed") }
        return (chinese ? "记忆已更新 · " : "Memory updated · ") + parts.joined(separator: chinese ? "、" : ", ")
    }

    func summary(chinese: Bool) -> String {
        let total = added + edited + removed
        return chinese ? "记忆已更新 · 共变更 \(total) 项" : "Memory updated · \(total) \(total == 1 ? "change" : "changes")"
    }
}

struct ContextCompaction: Codable, Equatable {
    let summarized_messages: Int
}

struct ToolStep: Codable, Equatable, Identifiable {
    enum Status: String, Codable { case running, succeeded, failed, canceled }
    let id, label, label_en: String
    let status: Status
}

private extension KeyedDecodingContainer {
    func decodeIfPresent(_ type: ContextCompaction.Type, forKey key: Key) -> ContextCompaction? {
        guard let value = try? decode(type, forKey: key), value.summarized_messages > 0 else { return nil }
        return value
    }

    func decodeIfPresent(_ type: [ToolStep].Type, forKey key: Key) throws -> [ToolStep]? {
        guard contains(key), try !decodeNil(forKey: key) else { return nil }
        func valid(_ text: String, _ limit: Int) -> Bool {
            text.utf16.count <= limit && text.contains { !$0.isWhitespace } && text.rangeOfCharacter(from: .controlCharacters) == nil
        }
        let steps = try decode(type, forKey: key)
        var ids = Set<String>()
        guard (1...12).contains(steps.count), !steps.dropLast().contains(where: { $0.status == .running }),
              steps.allSatisfy({ valid($0.id, 128) && ids.insert($0.id).inserted && valid($0.label, 16) && valid($0.label_en, 48) })
        else { throw DecodingError.dataCorruptedError(forKey: key, in: self, debugDescription: "Invalid tool steps") }
        return steps
    }
}

// Drop broken notice rows (e.g. a non-string role) without relaxing ordinary message decoding.
struct TranscriptRow: Decodable {
    private enum Keys: CodingKey { case context_compaction, tool_steps }
    let message: ChatMessage?

    init(from decoder: Decoder) throws {
        do {
            var row = try ChatMessage(from: decoder)
            if !row.system || row.engine_switch != nil { row.tool_steps = nil }
            message = row
        }
        catch {
            let fields = try decoder.container(keyedBy: Keys.self)
            guard (try? fields.decodeNil(forKey: .context_compaction)) == false ||
                  (try? fields.decodeNil(forKey: .tool_steps)) == false else { throw error }
            message = nil
        }
    }
}

struct ChatMessage: Codable, Identifiable, Equatable {
    var position: Int?
    var thinking_ms: Int?
    var full_text_length: Int?
    var topic_split: TopicSplit?
    var topic_context: TopicContext?
    var topic_message: TopicMessage?
    var reply_kind: String?
    var quote: MessageQuote?
    var replyQuestion: Bool { reply_kind == "question" && role == "assistant" && question_card?.workspaceRequest != true }
    var awaitingReply: Bool { replyQuestion && (card_status ?? "").isEmpty }
    var replyTarget: ReplyTarget? {
        guard question_card?.workspaceRequest != true, !id.isEmpty, isSettled, !system, awaitingReply || reply_kind == "message" else { return nil }
        let item = awaitingReply && question_card?.kind == "item-decision"
        return ReplyTarget(id: id, question: awaitingReply, itemDecision: item, version: item ? question_card?.version : nil)
    }

    var resource_card: MessageResource? = nil
    var resource_links: [MessageResource]?
    var secret_export_card: LegacyHandoffMarker? = nil
    var task_card: HandoffCard? = nil
    var id = UUID().uuidString
    var client_message_id: String? = nil
    var canvas_ack: [CanvasState.Ack]? = nil
    var awaiting_claim: Bool? = nil
    var role: String
    var engine_switch: EngineSwitch? = nil
    var session_id: String?
    var memory_update: MemoryUpdate?
    var context_compaction: ContextCompaction?
    var tool_steps: [ToolStep]?
    var isSystemNotice: Bool { system && engine_switch == nil && (memory_update != nil || context_compaction != nil) }
    var content: String
    var created_at: String? = nil
    var turn_id: String? = nil
    var reply_to_message_id: String? = nil
    var activity_turn_id: String? = nil
    var question_card: QuestionCard? = nil
    var execution_route: ExecutionRoute? = nil
    var attachment_count: Int? = nil
    var attachments: [Attachment]? = nil
    var local_files: [DeviceFileRef]? = nil
    var card_status: String? = nil
    var status: String? = nil
    var error: String? = nil
    var interrupted: Bool? = nil
    var source: MessageSource? = nil
    var retryable: Bool? = nil
    private var userManaged: Bool { user && source?.kind != "collaboration" }
    var allowsQueuedActions: Bool { userManaged && status == "queued" && awaiting_claim != true }
    var replyFailed: Bool { role == "assistant" && status == "failed" }
    var allowsRetry: Bool { (replyFailed || userManaged && status == "failed") && retryable != false && source?.kind != "collaboration" }
    var isPaiProposal: Bool { question_card?.kind == "pai-create" || question_card?.kind == "pai-delete" }
    var isApproval: Bool { question_card?.kind == "agent-approval" }
    var decisionTaskID: String? { question_card?.task_id ?? execution_route?.task_id }
    var activityID: String? { question_card?.activity_id ?? execution_route?.activity_id }

    func decisionFields(_ input: [String: Any]) throws -> [String: Any] {
        guard let task = decisionTaskID, !task.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              let activity = activityID, !activity.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, activity == id else { throw SkiffError.invalidInput }
        return input.merging(["task_id": task, "activity_id": activity]) { _, bound in bound }
    }

    func approvalState(online: Bool, submitting: Bool, now: Date = Date()) -> ApprovalState {
        switch settledCardStatus {
        case "allowed": return .allowed
        case "denied": return .denied
        case "expired": return .expired
        case nil: break
        default: return .invalid
        }
        guard isApproval, let card = question_card, let approval = card.approval_id,
              !approval.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              (try? decisionFields([:])) != nil, let deadline = card.deadline else { return .invalid }
        guard now < deadline else { return .expired }
        if submitting { return .submitting }
        return online ? .pending : .offline
    }
    var settledCardStatus: String? {
        card_status == "" || card_status == "pending" ? nil : card_status
    }
    var pendingCard: Bool {
        if question_card?.workspaceRequest == true {
            return workspaceAction != nil && settledCardStatus == nil
        }
        return settledCardStatus == nil && (execution_route != nil || isApproval || isPaiProposal || question_card?.kind == "item-decision" ||
                                     workerDecision != nil)
    }
    var workspaceAction: WorkspaceAction? {
        guard let card = question_card, card.kind == "workspace-action", let action = card.workspace_action,
              role == "assistant", execution_route == nil, action.valid(for: card, messageID: id) else { return nil }
        return action
    }
    var workerDecision: WorkerDecision? { question_card?.kind == "worker-decision" ? question_card?.worker_decision : nil }
    func completes(_ turn: String?, owner: String? = nil, messageID: String? = nil) -> Bool {
        if let splitTurn { return splitTurn == turn }
        guard role == "assistant", topic_split == nil, topic_context == nil, topic_message == nil, task_card == nil, !isApproval, question_card?.kind != "bot-collaboration",
              question_card?.kind != "workspace-action",
              (activity_turn_id ?? "").isEmpty else { return false }
        return (turn != nil && turn_id == turn) || (owner != nil && reply_to_message_id == owner) || id == messageID
    }
    fileprivate var timelineMicros: Int64 { Conversation.timestampMicros(created_at) }
    var timestamp: Date? {
        guard !system, let created_at, !created_at.isEmpty else { return nil }
        // Avoid creating an ISO8601DateFormatter for each row on every chat update.
        return try? Date.ISO8601FormatStyle(includingFractionalSeconds: created_at.contains(".")).parse(created_at)
    }
    var user: Bool { role == "user" }
    var system: Bool { role == "system" }
    init(id: String = UUID().uuidString, user: Bool, content: String) {
        self.id = id; role = user ? "user" : "assistant"; self.content = content
    }
}
extension Array where Element == ChatMessage {
    func validatingNotices(in sessionID: String) -> [ChatMessage] {
        guard contains(where: { $0.system && ($0.content.isEmpty || $0.tool_steps != nil || $0.isSystemNotice) }) else { return self }
        var seen = Set<String>()
        return compactMap { row in
            guard row.system, row.engine_switch == nil else { return row }
            guard row.isSystemNotice || row.tool_steps != nil else { return row.content.isEmpty ? nil : row }
            if row.tool_steps != nil {
                guard !sessionID.isEmpty, row.content.isEmpty, !row.isSystemNotice,
                      row.activity_turn_id?.contains(where: { !$0.isWhitespace }) == true else { return nil }
            }
            if let memory = row.memory_update, !memory.valid || !row.content.isEmpty { return nil }
            guard row.session_id == sessionID, row.status == "sent",
                  !row.id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, row.timelineMicros != 0,
                  seen.insert(row.id).inserted else { return nil }
            // Rebuild only public display fields. Tool progress is scoped to its original turn.
            var notice = ChatMessage(id: row.id, user: false, content: "")
            notice.role = "system"
            notice.session_id = sessionID
            notice.status = "sent"
            notice.created_at = row.created_at
            notice.position = row.position
            if let steps = row.tool_steps {
                notice.tool_steps = steps
                notice.activity_turn_id = row.activity_turn_id
            }
            notice.memory_update = row.memory_update
            if row.memory_update == nil { notice.context_compaction = row.context_compaction }
            return notice
        }
    }

    func persistedTurn(_ turn: String, messageID: String? = nil) -> Bool {
        let owner = first { $0.user && $0.turn_id == turn }
        return owner?.status == "failed" || contains { $0.completes(turn, owner: owner?.id, messageID: messageID) }
    }
}

enum ApprovalState { case pending, submitting, offline, invalid, expired, allowed, denied }

struct AttentionEntry: Identifiable {
    let id: String
    let title: String
    var target: BotCollaboration?
}
struct RuntimeActivity: Codable, Equatable {
    var running: Bool
    var active_turn: Bool
    var running_workers: Int
    var active_collaborations: Int
    var pending_receipts: Int
    var queued_messages: Int

    func label(chinese: Bool) -> String {
        var parts: [String] = []
        if active_turn { parts.append(chinese ? "派派回复中" : "Pai is replying") }
        if running_workers > 0 {
            parts.append(chinese ? "\(running_workers) 个设备任务运行中" :
                         "\(running_workers) device task\(running_workers == 1 ? "" : "s") active")
        }
        if active_collaborations > 0 { parts.append(chinese ? "协作处理中" : "Collaborating") }
        if pending_receipts > 0 { parts.append(chinese ? "等待结果" : "Results pending") }
        if queued_messages > 0 { parts.append(chinese ? "消息排队中" : "Messages queued") }
        return parts.joined(separator: " · ")
    }
}

// Immutable message versions share one derived index across value copies.
// Only structural stream changes supply a different placeholder.
final class ChatHistory: Equatable {
    let messages: [ChatMessage]
    init(_ messages: [ChatMessage]) { self.messages = messages }
    static func == (lhs: ChatHistory, rhs: ChatHistory) -> Bool { lhs === rhs || lhs.messages == rhs.messages }

    lazy var byID = Dictionary(messages.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
    lazy var questions = messages.filter(\.awaitingReply)
    lazy var answers = Dictionary(messages.compactMap { row -> (String, ChatMessage)? in
        guard row.user, let quote = row.quote, quote.available else { return nil }
        return (quote.message_id, row)
    }, uniquingKeysWith: { first, _ in first })
    lazy var blocking = Set(messages.filter {
        $0.tool_steps != nil || $0.pendingCard || $0.task_card?.kind == "request" || ($0.activity_turn_id != nil && $0.role == "assistant" && $0.question_card == nil &&
            $0.task_card == nil && !$0.content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }.flatMap { [$0.turn_id, $0.activity_turn_id].compactMap { $0 } })
    private lazy var completed: Set<String> = {
        var turns = Set<String>()
        for row in messages {
            if row.user, row.status == "failed", let turn = row.turn_id { turns.insert(turn) }
            if let turn = row.splitTurn { turns.insert(turn); continue }
            guard row.completes(nil, messageID: row.id) else { continue }
            if let turn = row.turn_id { turns.insert(turn) }
            if let id = row.reply_to_message_id, let owner = byID[id], owner.user, let turn = owner.turn_id { turns.insert(turn) }
        }
        return turns
    }()
    func persisted(_ turn: String, messageID: String? = nil) -> Bool {
        completed.contains(turn) || messageID.flatMap { byID[$0] }?.completes(turn, messageID: messageID) == true
    }
    // An idle direct send is persisted as queued before its first turn is claimed.
    lazy var waitingQueue: [ChatMessage] = {
        var rows = messages.filter { $0.user && $0.status == "queued" && $0.awaiting_claim != true }
        // Legacy servers have no admission fact. Never consult a later stream turn.
        if let head = rows.first, head.awaiting_claim == nil, head.source == nil, head.client_message_id?.isEmpty == false {
            rows.removeFirst()
        }
        return rows
    }()

    private lazy var ordered: [ChatMessage] = {
        // Sort once per row, not once per comparison. Swift's sort is stable.
        var seen = Set<String>()
        var keys = Set<String>()
        var updateTimes = Set<Int64>()
        let visible = messages.filter {
            guard seen.insert($0.id).inserted, !$0.system || $0.engine_switch == nil else { return false }
            if $0.user, let key = $0.client_message_id, !key.isEmpty { return keys.insert(key).inserted }
            return true
        }
        if visible.allSatisfy({ ($0.position ?? 0) > 0 }) {
            return visible.sorted { ($0.position ?? 0) < ($1.position ?? 0) }
        }
        let rows = visible.map { row in
            let micros = row.timelineMicros
            if row.isSystemNotice { updateTimes.insert(micros) }
            return (row, micros)
        }
        return rows.sorted {
            if $0.1 == $1.1, updateTimes.contains($0.1) { return $0.0.id < $1.0.id }
            return $0.1 < $1.1
        }.map(\.0)
    }()

    private var last: (live: ChatMessage?, rows: [ChatMessage])?
    func timeline(_ live: ChatMessage?) -> [ChatMessage] {
        if let last, last.live == live { return last.rows }
        let rows = arrange(live)
        last = (live, rows)
        return rows
    }
    private func arrange(_ live: ChatMessage?) -> [ChatMessage] {
        var rows = ordered
        if rows.allSatisfy({ ($0.position ?? 0) > 0 }) {
            if let live, live.turn_id.map({ persisted($0) }) != true { rows.append(live) }
            return rows
        }
        var users: [String: Int] = [:], turns: [String: Int] = [:], nextUser: [Int: Int] = [:]
        var previous: Int?
        for (index, row) in rows.enumerated() where row.user {
            users[row.id] = index
            if let turn = row.turn_id, !turn.isEmpty { turns[turn] = index }
            if let previous { nextUser[previous] = index }
            previous = index
        }
        if let live, live.turn_id.map({ rows.persistedTurn($0) }) != true { rows.append(live) }

        // Only products crossing the next user need moving. For legacy cards
        // without a turn, the next explicit reply supplies the boundary.
        var before: [Int: [ChatMessage]] = [:], moved = Set<Int>()
        var legacyOwner: Int?
        for index in rows.indices.reversed() where rows[index].role == "assistant" || rows[index].tool_steps != nil {
            let row = rows[index]
            let turn = row.activity_turn_id.flatMap { $0.isEmpty ? nil : $0 } ?? row.turn_id
            var owner = turn.flatMap { turns[$0] }
            if let reply = row.reply_to_message_id, !reply.isEmpty {
                owner = users[reply]
                legacyOwner = owner
            } else if row.id == live?.id, owner != nil {
                legacyOwner = owner
            } else if (turn ?? "").isEmpty, row.task_card?.kind == "request" ||
                        row.question_card?.kind == "bot-collaboration" {
                owner = legacyOwner
            }
            guard let owner, let boundary = nextUser[owner], index >= boundary else { continue }
            before[boundary, default: []].append(row)
            moved.insert(index)
        }
        guard !moved.isEmpty else { return rows }
        var result: [ChatMessage] = []
        for index in rows.indices where !moved.contains(index) {
            if let group = before[index] { result.append(contentsOf: group.reversed()) }
            result.append(rows[index])
        }
        return result
    }
}

struct Conversation: Codable, Identifiable, Equatable {
    var revision: Int?
    var history_cleared_through: Int?
    var turn_revision: Int?
    // A historical window never displaces the live tail or its pending cards.
    struct Window: Equatable {
        let history: ChatHistory
        let before: String?
        let after: String?
    }
    var window: Window?
    var visibleHistory: ChatHistory { window?.history ?? history }
    var olderCursor: String? { window == nil ? next_before_cursor : window?.before }
    func message(_ key: String) -> ChatMessage? { history.byID[key] ?? window?.history.byID[key] }
    // A settled card may be visible in both the original page and the live tail.
    mutating func updateCards(_ change: (inout [ChatMessage]) -> Void) {
        var latest = messages
        change(&latest)
        if latest != messages { messages = latest }
        if let page = window {
            var copy = page.history.messages
            change(&copy)
            if copy != page.history.messages {
                window = Window(history: ChatHistory(copy), before: page.before, after: page.after)
            }
        }
    }
    func sameHistory(as prior: Conversation) -> Bool {
        id == prior.id && botID == prior.botID && history_cleared_through == prior.history_cleared_through &&
            (created_at == nil || prior.created_at == nil || created_at == prior.created_at)
    }
    func older(than prior: Conversation) -> Bool {
        guard id == prior.id, bot_id == prior.bot_id, let saved = prior.revision else { return false }
        return (revision ?? -1) < saved
    }
    var is_main: Bool?
    var topic_status: String?
    var user_id: String?
    var id = UUID().uuidString
    var bot_id: String
    var title: String = ""
    var status = "idle"
    var deleting_at: String?
    var active_turn_id: String?
    var runtime_activity: RuntimeActivity?
    var source_bot_id: String?
    var collaboration_id: String?
    var connector_id: String?
    var external_chat_id: String?
    var connector_kind: ConnectorKind?
    var closed_at: String?
    var foregroundBusy: Bool { !(active_turn_id ?? "").isEmpty }
    var unread_count = 0
    var needs_you = false
    var last_read_at: String?
    var last_message_at: String?
    var last_message_preview: String?
    var handoff_preview: Bool?
    var chatEngine: String? = nil
    var chat_model: String? = nil
    var chat_thinking: String? = nil
    var created_at: String?
    var updated_at: String?
    private(set) var history = ChatHistory([])
    var messages: [ChatMessage] = [] {
        didSet {
            if messages != oldValue {
                messages = messages.validatingNotices(in: id)
                history = ChatHistory(messages)
            }
        }
    }
    var next_before_cursor: String?
    var changed_message_ids: [String]?
    var history_pending: Bool?
    var draft_attachments: [Attachment]? = nil
    var pendingStandardCards: [ChatMessage] {
        messages.filter { $0.pendingCard && $0.workerDecision == nil && $0.workspaceAction == nil }
    }
    func pendingDecision(_ messageID: String?, kind: String) -> ChatMessage? {
        let cards = messageID.map { [message($0)].compactMap { $0 } } ?? messages
        let candidates = cards.filter {
            $0.pendingCard && $0.workerDecision == nil && $0.workspaceAction == nil &&
            ($0.execution_route != nil ? "execution-route" : $0.question_card?.kind) == kind
        }
        guard candidates.count == 1 else { return nil }
        return candidates.first
    }
    var pendingStandardCard: ChatMessage? { pendingStandardCards.last }
    var pendingWorkspaceActions: [ChatMessage] { messages.filter { $0.workspaceAction != nil && $0.pendingCard } }
    var pendingWorkerDecisions: [ChatMessage] { messages.filter { $0.workerDecision != nil && $0.pendingCard } }
    var pendingCard: ChatMessage? { messages.last(where: \.pendingCard) }
    func attentionEntries(collaborations: [BotCollaboration], chinese: Bool = true) -> [AttentionEntry] {
        var entries: [AttentionEntry] = []
        var listed = Set<String>()
        for message in messages {
            if let embedded = message.question_card?.collaboration {
                let c = collaborations.first { $0.id == embedded.id } ?? embedded
                if c.expectsReply, c.status == "waiting_user", listed.insert(c.id).inserted {
                    entries.append(.init(id: c.id, title: c.title, target: c))
                }
            } else if let action = message.workspaceAction, message.pendingCard {
                entries.append(.init(id: message.id, title: action.displayTitle(chinese: chinese)))
            } else if message.pendingCard {
                entries.append(.init(id: message.id, title: message.workerDecision?.title ?? message.question_card?.title ?? message.execution_route?.message ?? message.content))
            }
        }
        for c in collaborations where c.origin_session_id == id && c.expectsReply && c.status == "waiting_user" && listed.insert(c.id).inserted {
            entries.append(.init(id: c.id, title: c.title, target: c))
        }
        return entries
    }
    var executingWorkers: Bool { (runtime_activity?.running_workers ?? 0) > 0 }
    var activeWorkers: Bool { executingWorkers || !pendingWorkerDecisions.isEmpty }
    var canReset: Bool {
        // The service can spend up to ten minutes on a plain model turn.
        // Retry keeps the original message date, but refreshes updated_at.
        let lastActivity = max(lastMessageDate, Self.parseDate(updated_at))
        let awaitingReply = foregroundBusy || messages.contains { $0.status == "sending" } ||
            (realMessages.last?.user == true && realMessages.last?.status != "failed")
        return status == "running" && !activeWorkers && pendingCard == nil &&
            (!awaitingReply || Date.now.timeIntervalSince(lastActivity) > 11 * 60)
    }
    @MainActor func channelLabel(_ p: Preferences) -> String? {
        guard let kind = connector_kind else { return nil }
        let label = kind == .webhook ? "Webhook" : kind.label(p)
        return closed_at == nil ? label : label + " · " + p.text("已关闭", "Closed")
    }
    var botID: String { bot_id }
    var realMessages: [ChatMessage] { messages.filter { !$0.system } }
    var hasHistory: Bool {
        !realMessages.isEmpty || !(last_message_preview?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
    }
    func displayTitle(chinese: Bool) -> String {
        if is_main == true { return chinese ? "主会话" : "Main" }
        if title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
            (topic_status == nil && (title == "新会话" || title == "New conversation")) {
            return chinese ? "新会话" : "New conversation"
        }
        return title
    }
    var unread: Bool { unread_count > 0 }
    var requiresCloseConfirmation: Bool { unread || needs_you || status == "running" }
    var requiresDeleteConfirmation: Bool {
        requiresCloseConfirmation || foregroundBusy || activeWorkers || !messages.isEmpty ||
            !(last_message_preview ?? "").isEmpty || !(draft_attachments ?? []).isEmpty
    }
    var priority: Int { needs_you ? 0 : unread ? 1 : status == "running" ? 2 : 3 }
    init(id: String = UUID().uuidString, botID: String, title: String = "", status: String = "idle",
         unread: Int = 0, needsYou: Bool = false, lastMessageAt: String? = nil) {
        self.id = id; bot_id = botID; self.title = title; self.status = status
        unread_count = unread; needs_you = needsYou; last_message_at = lastMessageAt
        created_at = Self.now(); updated_at = created_at
    }
    enum CodingKeys: String, CodingKey {
        case revision, history_cleared_through, turn_revision, is_main, topic_status, id, user_id, bot_id, title, status, connector_id, external_chat_id, connector_kind, closed_at, deleting_at, active_turn_id, runtime_activity, source_bot_id, collaboration_id, unread_count, needs_you, last_read_at, last_message_at, last_message_preview, handoff_preview, created_at, updated_at, messages, draft_attachments, next_before_cursor, changed_message_ids, history_pending
        case chat_model, chat_thinking
        case chatEngine = "chat_engine"
    }
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        bot_id = try c.decode(String.self, forKey: .bot_id)
        revision = try c.decodeIfPresent(Int.self, forKey: .revision)
        history_cleared_through = try c.decodeIfPresent(Int.self, forKey: .history_cleared_through)
        turn_revision = try c.decodeIfPresent(Int.self, forKey: .turn_revision)
        is_main = try? c.decodeIfPresent(Bool.self, forKey: .is_main)
        topic_status = try? c.decodeIfPresent(String.self, forKey: .topic_status)
        user_id = try c.decodeIfPresent(String.self, forKey: .user_id)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        status = try c.decodeIfPresent(String.self, forKey: .status) ?? "idle"
        connector_id = try c.decodeIfPresent(String.self, forKey: .connector_id)
        external_chat_id = try c.decodeIfPresent(String.self, forKey: .external_chat_id)
        connector_kind = try c.decodeIfPresent(ConnectorKind.self, forKey: .connector_kind)
        closed_at = try c.decodeIfPresent(String.self, forKey: .closed_at)
        deleting_at = try c.decodeIfPresent(String.self, forKey: .deleting_at)
        active_turn_id = try c.decodeIfPresent(String.self, forKey: .active_turn_id)
        runtime_activity = try c.decodeIfPresent(RuntimeActivity.self, forKey: .runtime_activity)
        source_bot_id = try c.decodeIfPresent(String.self, forKey: .source_bot_id)
        collaboration_id = try c.decodeIfPresent(String.self, forKey: .collaboration_id)
        unread_count = try c.decodeIfPresent(Int.self, forKey: .unread_count) ?? 0
        needs_you = try c.decodeIfPresent(Bool.self, forKey: .needs_you) ?? false
        last_read_at = try c.decodeIfPresent(String.self, forKey: .last_read_at)
        last_message_at = try c.decodeIfPresent(String.self, forKey: .last_message_at)
        last_message_preview = try c.decodeIfPresent(String.self, forKey: .last_message_preview)
        handoff_preview = try c.decodeIfPresent(Bool.self, forKey: .handoff_preview)
        chat_model = try c.decodeIfPresent(String.self, forKey: .chat_model)
        chat_thinking = try c.decodeIfPresent(String.self, forKey: .chat_thinking)
        chatEngine = try c.decodeIfPresent(String.self, forKey: .chatEngine)
        created_at = try c.decodeIfPresent(String.self, forKey: .created_at)
        updated_at = try c.decodeIfPresent(String.self, forKey: .updated_at)
        messages = try c.decodeIfPresent([TranscriptRow].self, forKey: .messages)?.compactMap(\.message).validatingNotices(in: id) ?? []
        history = ChatHistory(messages)
        next_before_cursor = try c.decodeIfPresent(String.self, forKey: .next_before_cursor)
        changed_message_ids = try c.decodeIfPresent([String].self, forKey: .changed_message_ids)
        history_pending = try c.decodeIfPresent(Bool.self, forKey: .history_pending)
        draft_attachments = try c.decodeIfPresent([Attachment].self, forKey: .draft_attachments)
    }
    static func now() -> String {
        let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f.string(from: Date())
    }
    var lastMessageDate: Date {
        Self.parseDate(last_message_at ?? updated_at ?? created_at)
    }
    static func parseDate(_ raw: String?) -> Date {
        guard let value = raw else { return .distantPast }
        return (try? Date.ISO8601FormatStyle(includingFractionalSeconds: value.contains(".")).parse(value)) ?? .distantPast
    }
    fileprivate static func timestampMicros(_ raw: String?) -> Int64 {
        guard let raw else { return 0 }
        // Older Foundation parsers round fractions to milliseconds. Parse the
        // offset-aware whole second separately and truncate to PostgreSQL precision.
        var seconds = raw
        var micros: Int64 = 0
        if let dot = raw.firstIndex(of: ".") {
            let digits = raw[raw.index(after: dot)...].prefix(while: \.isNumber)
            micros = Int64((digits + "000000").prefix(6)) ?? 0
            seconds.removeSubrange(dot..<digits.endIndex)
        }
        guard let instant = try? Date.ISO8601FormatStyle().parse(seconds) else { return 0 }
        return Int64(instant.timeIntervalSince1970) * 1_000_000 + micros
    }
    static func ordered(_ list: [Self], byPriority: Bool = true) -> [Self] {
        guard list.count > 1 else { return list }
        return list.map { (row: $0, date: timestampMicros($0.last_message_at ?? $0.updated_at ?? $0.created_at)) }.sorted {
            let a = $0.row, b = $1.row
            if byPriority, a.priority != b.priority { return a.priority < b.priority }
            if byPriority, a.needs_you && a.unread != b.unread { return a.unread }
            if $0.date != $1.date { return $0.date > $1.date }
            return a.id < b.id
        }.map(\.row)
    }
    static func shortlist(_ list: [Self], draftIDs: Set<String> = [], reservedDrafts: Int = 0) -> [Self] {
        var seen = Set<String>()
        let rows = ordered(list).filter { seen.insert($0.id).inserted }
        let priority = rows.filter { $0.priority < 3 || draftIDs.contains($0.id) || !($0.draft_attachments ?? []).isEmpty }
        let ids = Set(priority.map(\.id))
        return priority + rows.lazy.filter { !ids.contains($0.id) }.prefix(max(0, 4 - priority.count - reservedDrafts))
    }
    static func defaultConversation(_ list: [Self]) -> Self? {
        shortlist(list).first
    }
    mutating func resetState(status: String? = nil, needsYou: Bool? = nil) {
        if let status { self.status = status }
        if let needsYou { needs_you = needsYou }
    }
    mutating func applyMessageChanges(to previous: Conversation?) {
        if let previous, older(than: previous) { self = previous; return }
        if let previous, !sameHistory(as: previous) {
            changed_message_ids = nil
            window = nil
            return
        }
        guard let ids = changed_message_ids else { return }
        window = previous?.window
        changed_message_ids = nil
        next_before_cursor = previous?.next_before_cursor
        history_pending = previous == nil || previous?.history_pending == true ? true : nil
        let old = previous?.messages ?? []
        if ids.isEmpty {
            messages = old
            if let previous { history = previous.history }
            return
        }
        let changed = Set(ids)
        let incoming = Dictionary(messages.map { ($0.id, $0) }, uniquingKeysWith: { _, last in last })
        var remaining = Set(incoming.keys)
        func edited(_ message: ChatMessage) -> ChatMessage? {
            guard changed.contains(message.id) else { return message }
            remaining.remove(message.id)
            let update = incoming[message.id]
            return message.status == "sent" && update?.status == "queued" ? message : update
        }
        if let oldWindow = window {
            window = Window(history: ChatHistory(oldWindow.history.messages.compactMap(edited)),
                            before: oldWindow.before, after: oldWindow.after)
        }
        let retained = old.compactMap(edited)
        messages = retained + messages.filter { remaining.contains($0.id) && changed.contains($0.id) }
    }

    var waitingQueue: [ChatMessage] { history.waitingQueue }
    func messagesWithLiveReply(_ live: ChatMessage?) -> [ChatMessage] { visibleHistory.timeline(window == nil ? live : nil) }

    mutating func markRead() { unread_count = 0; last_read_at = Self.now() }
    mutating func receive(_ text: String, isVisible: Bool) {
        receive(.init(user: false, content: text), preview: text, isVisible: isVisible)
    }
    mutating func receive(_ message: ChatMessage, preview: String, isVisible: Bool) {
        messages.append(message)
        status = executingWorkers ? "running" : "idle"
        last_message_at = Self.now(); last_message_preview = preview
        if isVisible { markRead() } else { unread_count += 1 }
    }
}
struct ItemsPage<T: Decodable>: Decodable {
    var items: [T]
    var next_before_cursor: String? = nil
    var next_after_cursor: String? = nil
    var draft_attachments: [Attachment]? = nil
}
struct BotDetails: Equatable {
    var skills: Set<String> = []
}
struct ScheduleLimits: Codable, Equatable {
    var max_active = 20
    var min_interval_hours = 12
}

struct ScheduledTask: Codable, Equatable, Identifiable {
    var task_id: String? = nil
    var id: String
    var user_id: String
    var creator_bot_id: String?
    var creator_bot_name: String
    var executor_bot_id: String
    var executor_bot_name: String
    var session_id: String?
    var schedule_kind: String
    var cron_expr = ""
    var interval_seconds: Int64 = 0
    var timezone = TimeZone.current.identifier
    var run_at: String?
    var content: String
    var enabled = true
    var status = "active"
    var next_run_at: String?
    var last_run_at: String?
    var last_run_status = ""
    var last_error = ""
    var consecutive_failures = 0
    var running_at: String?
    var created_at = Conversation.now()
    var updated_at = Conversation.now()

    var running: Bool { running_at != nil }
    var completed: Bool { schedule_kind == "once" && status == "completed" }
    var active: Bool { enabled && status == "active" }
    var conversationID: String? { session_id.flatMap { $0.isEmpty ? nil : $0 } }

    // Preview fixtures contain a fixed daily cron and an interval. Keep their
    // next-run values consistent with the displayed frequency when toggled.
    func previewNextRun(from now: Date = .now) -> String {
        let iso = ISO8601DateFormatter()
        if schedule_kind == "cron" {
            var calendar = Calendar(identifier: .gregorian)
            calendar.timeZone = TimeZone(identifier: timezone) ?? .current
            if let next = calendar.nextDate(after: now, matching: DateComponents(hour: 9, minute: 0, second: 0), matchingPolicy: .nextTime) {
                return iso.string(from: next)
            }
        }
        return iso.string(from: now.addingTimeInterval(Double(max(interval_seconds, 43200))))
    }

    static func preview(chinese: Bool) -> [Self] {
        func t(_ zh: String, _ en: String) -> String { chinese ? zh : en }
        let iso = ISO8601DateFormatter()
        let previous = iso.string(from: .now.addingTimeInterval(-86400))
        var active = Self(id: "preview-schedule-active", user_id: "preview",
                          creator_bot_id: "preview-bot", creator_bot_name: t("艾拉", "Ella"),
                          executor_bot_id: "preview-manager", executor_bot_name: t("交付助手", "Delivery assistant"),
                          session_id: "preview-schedule-session", schedule_kind: "cron", cron_expr: "0 9 * * *",
                          content: t("整理工作进度并汇报", "Summarize progress"))
        active.next_run_at = active.previewNextRun()
        return [
            active,
            .init(id: "preview-schedule-paused", user_id: "preview",
                  creator_bot_id: "preview-bot", creator_bot_name: t("艾拉", "Ella"),
                  executor_bot_id: "preview-independent-manager", executor_bot_name: t("客户研究", "Customer research"),
                  schedule_kind: "interval", interval_seconds: 43200,
                  content: t("汇总客户反馈", "Summarize customer feedback"), enabled: false, status: "paused",
                  last_run_at: previous, last_run_status: "failed",
                  last_error: t("模型暂不可用", "Model unavailable"), consecutive_failures: 3),
            .init(id: "preview-schedule-completed", user_id: "preview",
                  creator_bot_id: "preview-bot", creator_bot_name: t("艾拉", "Ella"),
                  executor_bot_id: "preview-member", executor_bot_name: t("开发助手", "Developer"),
                  schedule_kind: "once", run_at: previous, content: t("核对发布清单", "Review release checklist"),
                  enabled: false, status: "completed", last_run_at: previous, last_run_status: "succeeded")
        ]
    }
}

struct Workspace: Equatable {
    var canvasAvailable = false
    var account: Account?
    var profile: UserProfile?
    var cursor: String?
    // nil: authoritative session collection; empty: no session changes.
    var sessionChanges: Set<String>?
    var bots: [Bot] = []
    var tasks: [WorkspaceTask] = []
    var skills: [Skill] = []
    var nodes: [Node] = []
    var workers: [Worker] = []
    var collaborations: [BotCollaboration] = []
    var sessions: [Conversation] = []
    var notifications: [UserNotification] = []
    var schedules: [ScheduledTask] = []
    var scheduleLimits = ScheduleLimits()
    var activeScheduleCount: Int { schedules.filter(\.active).count }
    var botDetails: [String: BotDetails] = [:]
    var skillContent: [String: String] = [:]
    // Legacy snapshots may still contain platform-only skills and their mounts.
    // Strip both before exposing workspace data anywhere in the user interface.
    mutating func hideSystemSkills() {
        skills.removeAll { !$0.isPersonal }
        let visible = Set(skills.map(\.id))
        skillContent = skillContent.filter { visible.contains($0.key) }
        for i in bots.indices {
            bots[i].skill_ids = bots[i].skill_ids?.filter { visible.contains($0) }
        }
        for id in Array(botDetails.keys) {
            botDetails[id]?.skills.formIntersection(visible)
        }
    }

    func references(to skill: String) -> [NamedRef] {
        bots.filter { botDetails[$0.id]?.skills.contains(skill) == true }.map { .init(id: $0.id, name: $0.name) }
    }
    var listedDevices: [Node] { nodes.filter { $0.isCloud ? $0.owned != false && !$0.isBrowser : $0.isOwnedPersistentDevice } }
    var visibleNodes: [Node] { nodes.filter(\.visible) }
    var agentChoices: [AgentChoice] {
        nodes.filter { !$0.isBrowser }.flatMap { node in
            Set(node.engines.filter { AgentProbe.supportedEngines.contains($0) } + node.visibleAgents.map(\.engine)).sorted().map { AgentChoice(node: node.id, engine: $0) }
        }
    }
    var secretary: Bot? { bots.first { $0.protected && $0.deleting_at == nil } }
    func agents(for bot: Bot) -> [AgentChoice] { agentChoices }
    var orderedMembers: [Bot] {
        bots.sorted {
            if $0.protected != $1.protected { return $0.protected }
            return ($0.name, $0.id) < ($1.name, $1.id)
        }
    }
    static func preview(chinese: Bool) -> Workspace {
        func t(_ zh: String, _ en: String) -> String { chinese ? zh : en }
        var w = Workspace()
        w.account = .init(subject: "preview", user_id: "preview", name: t("离线预览", "Offline preview"), email: "preview@example.test")
        w.profile = UserProfile(user_id: "preview")
        let bot = Bot(id: "preview-bot", name: t("艾拉", "Ella"), kind: .secretary, avatar: SoftAvatarCatalog.ellaID, summary: t("整理日程与行动事项", "Organize schedules and action items"))
        w.bots = [bot,
                  Bot(id: "preview-manager", name: t("交付助手", "Delivery assistant"), kind: .member, avatar: "mascot:starling", summary: t("协调交付与进度", "Coordinate delivery and progress")),
                  Bot(id: "preview-member", name: t("开发助手", "Developer"), kind: .member, avatar: "mascot:cat", summary: t("实现需求与维护代码", "Implement features and maintain code")),
                  Bot(id: "preview-independent-manager", name: t("客户研究", "Customer research"), kind: .member, avatar: "mascot:sproutling", summary: t("整理客户反馈", "Organize customer feedback"))]
        let gib: Double = 1_073_741_824
        let now = Date()
        let iso = ISO8601DateFormatter()
        let codexQuota = AgentQuota(scope: "user", label: "Pro",
                                    windows: [.init(name: "5小时窗口", used_percent: 38, resets_at: iso.string(from: now.addingTimeInterval(2 * 3600 + 15 * 60))),
                                              .init(name: "7天窗口", used_percent: 89, resets_at: iso.string(from: now.addingTimeInterval(4 * 86400 + 17 * 3600)))],
                                    updated_at: iso.string(from: now))
        let agyQuota = AgentQuota(scope: "user", windows: [
            .init(name: "7天窗口", group: "Gemini Models", used_percent: 11, resets_at: iso.string(from: now.addingTimeInterval(6 * 86400 + 8 * 3600))),
            .init(name: "5小时窗口", group: "Gemini Models", used_percent: 4, resets_at: iso.string(from: now.addingTimeInterval(3 * 3600 + 25 * 60))),
            .init(name: "7天窗口", group: "Claude and GPT models", used_percent: 0, resets_at: iso.string(from: now.addingTimeInterval(6 * 86400 + 6 * 3600))),
            .init(name: "5小时窗口", group: "Claude and GPT models", used_percent: 0)
        ], updated_at: iso.string(from: now))
        w.nodes = [.init(node_id: "preview-mac", name: "Mac Studio", online: true, engines: ["agy", "codex", "claude"],
                         alias: "Studio Workspace", device_type: "desktop", osVersion: "macOS 15.4", node_update: .init(compatibility: "update_available", self_update: true, client_version: "2.4.0"), supports_agents: true, supports_file_transfer: true, supports_terminal: true, supports_remote_desktop: true, owned: true,
                         agents: [.init(id: "preview-agy", engine: "agy", name: "Agy", ready: true, quota: agyQuota, model: "gemini-4-neon-high", thinking: "high"),
                                  .init(id: "preview-codex", engine: "codex", name: "Codex — Long-running engineering workspace assistant", ready: true, quota: codexQuota, model: "gpt-6.2-sol", thinking: "xhigh"),
                                  .init(id: "preview-claude", engine: "claude", name: DeviceEngine.claude.title, ready: true),
                                  .init(id: "preview-gemini", engine: "gemini", name: DeviceEngine.gemini.title, auth_status: "unauthenticated")],
                         metrics: .init(cpu_percent: 87, disk_used_bytes: 186 * gib, disk_total_bytes: 256 * gib, memory_used_bytes: 18 * gib, memory_total_bytes: 32 * gib, scope: "user", sampled_at: iso.string(from: now)),
                         default_worker_engine: "codex",
                         agent_probes: DeviceEngine.standard.map { engine in
                             .preview(engine.rawValue, found: engine != .zcode, available: engine != .zcode && engine != .gemini)
                         }, tools: [.preview(.loggedOut)]),
                   .init(node_id: "preview-no-cli", name: t("备用电脑", "Spare computer"), online: true, engines: [],
                         device_type: "desktop", supports_agents: true, owned: true, tools: [.preview(.notInstalled)]),
                   .init(node_id: "preview-ios", name: t("本机（预览）", "This device (preview)"), online: true, engines: [],
                         device_type: "ios", osVersion: "iOS 18.4", supports_file_transfer: true, owned: true),
                   .init(node_id: "preview-android", name: "Android — Long-name portable development device", online: false, engines: [], device_type: "android", osVersion: "Android 15", supports_file_transfer: true, owned: true),
                   .init(node_id: "preview-server", name: "Linux", online: false, engines: ["codex"], device_type: "server", osVersion: "Ubuntu 24.04 LTS", supports_agents: true, supports_file_transfer: true, supports_terminal: true, owned: true,
                         metrics: .init(cpu_percent: 18, gpu_percent: 91, gpu_name: "NVIDIA", disk_used_bytes: 470 * gib, disk_total_bytes: 512 * gib, scope: "user"),
                         agent_probes: [.preview("codex", found: true, available: true), .preview("claude", found: true, available: false)], tools: [.preview(.notInstalled)]),
                   .init(node_id: "preview-browser", name: "Safari", online: true, engines: [], device_type: "browser", osVersion: "iPadOS · Safari", ephemeral: true)]
        w.skills = [.init(id: "preview-skill", name: t("会议纪要", "Meeting notes"), description: t("整理行动事项", "Summarize action items"), tags: ["会议", "协作"])]
        w.skillContent["preview-skill"] = "# Meeting notes\n- Decisions\n- Action items"
        w.botDetails[bot.id] = .init(skills: ["preview-skill"])
        w.schedules = ScheduledTask.preview(chinese: chinese)
        return w
    }
}

extension Array where Element: Identifiable {
    mutating func upsert(_ element: Element) {
        if let index = firstIndex(where: { $0.id == element.id }) { self[index] = element } else { append(element) }
    }
}
