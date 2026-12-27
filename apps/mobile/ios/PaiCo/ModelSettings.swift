import SwiftUI

// Keep engine identities distinct from providers and the model families they can serve.
enum ServiceMark {
    static func engine(_ id: String) -> String? {
        switch id {
        case "codex", "cursor", "kimi", "opencode", "qwen": id
        case "claude": "claudecode"
        case "gemini": "geminicli"
        case "agy": "antigravity"
        case "copilot": "githubcopilot"
        case "pi-agent": "pi"
        default: nil
        }
    }

    // Older agent catalogs only carry an engine and an ID.
    static func agentModel(_ id: String, engine: String, thinking: String? = nil) -> ModelSelection {
        let source: String
        switch engine {
        case "codex": source = "openai"
        case "claude": source = "anthropic"
        case "agy", "gemini": source = "google"
        case "copilot", "cursor", "opencode", "qwen": source = engine
        case "kimi": source = "moonshot"
        default: source = ""
        }
        return ModelSelection(provider: source, model: id, thinking: thinking, engine: engine)
    }

    static func image(_ mark: String?, fallback: String = "cube") -> Image {
        guard let mark else { return Image(systemName: fallback) }
        return Image("Model-\(mark)").renderingMode(.original)
    }

    static func agent(_ id: String) -> Image { image(engine(id), fallback: "terminal") }

    static func agentIcon(_ id: String) -> some View {
        agent(id).resizable().scaledToFit().frame(width: 20, height: 20).accessibilityHidden(true)
    }

    static let gold = Color(red: 1, green: 191 / 255, blue: 0)

}

private func modelSpeed(_ value: String?) -> String? {
    switch value {
    case "priority": "fast"
    case "default", "normal": "standard"
    case "": nil
    default: value
    }
}

@MainActor private func speedNotice(_ p: Preferences) -> some View {
    Text(p.text("快速模式会加快用量／额度消耗", "Fast mode uses quota faster")).font(.footnote)
}

struct ModelSelection: Codable, Hashable {
    let provider, model: String
    var thinking, speed, engine, permission: String?

    // Match the effective ID. Agy and Copilot can serve several model families.
    var brand: String? {
        let id = model.lowercased()
        let parts = provider == "openrouter" ? id.components(separatedBy: "/") : [provider, id]
        guard parts.count == 2 else { return nil }
        let source = parts[0], name = parts[1]
        let multi = ["github-copilot", "copilot", "cursor", "opencode"].contains(provider) ||
            (provider == "google" && (engine == nil || engine == "agy"))
        func matches(_ pattern: String, _ sources: String...) -> Bool {
            (multi || sources.contains(source)) && name.range(of: "^\(pattern)(?:[.:-][a-z0-9._:-]+)?$", options: .regularExpression) != nil
        }
        if source == "anthropic" && ["opus", "sonnet", "haiku"].contains(name) { return "claude" }
        if matches("(?:gpt-(?:[0-9]+o?|oss)|o[134])", "openai", "openai-codex") { return "chatgpt" }
        if matches("claude-(?:[0-9]+|opus|sonnet|haiku|fable)", "anthropic") { return "claude" }
        if matches("gemini-(?:[0-9]+|pro|flash)", "google") { return "gemini" }
        if matches("deepseek-(?:chat|reasoner|coder|[vr][0-9]+)", "deepseek") { return "deepseek" }
        if matches("qwen(?:[0-9]+|-(?:coder|plus|max|turbo))", "alibaba", "qwen") { return "qwen" }
        if matches("kimi-(?:k[0-9]+|for-coding)", "moonshot", "moonshotai", "kimi-coding") { return "kimi" }
        if matches("grok-(?:[0-9]+|code)", "xai", "x-ai") { return "grok" }
        if matches("minimax-m[0-9]+", "minimax") { return "minimax" }
        return nil
    }

    func showsFastIcon(in speeds: [String]?) -> Bool {
        speed == "fast" && speeds?.contains("fast") != false
    }
}

extension ModelSelection {
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        provider = try c.decode(String.self, forKey: .provider)
        model = try c.decode(String.self, forKey: .model)
        engine = try c.decodeIfPresent(String.self, forKey: .engine)
        permission = try c.decodeIfPresent(String.self, forKey: .permission)
        thinking = try c.decodeIfPresent(String.self, forKey: .thinking).flatMap { $0.isEmpty ? nil : $0 }
        if thinking == nil {
            enum Legacy: CodingKey { case reasoning, reasoning_effort }
            let legacy = try decoder.container(keyedBy: Legacy.self)
            thinking = try legacy.decodeIfPresent(String.self, forKey: .reasoning) ?? legacy.decodeIfPresent(String.self, forKey: .reasoning_effort)
        }
        speed = modelSpeed(try c.decodeIfPresent(String.self, forKey: .speed))
    }
}

// Existing Pai records can still contain a model ID without provider metadata.
enum BotModel: Codable, Equatable {
    case legacy(String)
    case selected(ModelSelection)

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let id = try? c.decode(String.self) { self = .legacy(id) }
        else { self = .selected(try c.decode(ModelSelection.self)) }
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .legacy(let id): try c.encode(id)
        case .selected(let value): try c.encode(value)
        }
    }

    var selection: ModelSelection? {
        if case .selected(let value) = self { return value }
        return nil
    }
}

struct PermissionMode: Decodable, Hashable {
    let key, label, label_en: String
    let `default`: Bool?
}

struct ModelOption: Decodable, Hashable {
    var agent: String?
    var agentID: String? { engine ?? agent }
    var permissions: [PermissionMode]?
    let provider, provider_label, model, model_label: String
    let thinking_levels, speed_levels: [String]
    let supports_chat, supports_worker: Bool
    let engine: String?
    var custom_provider: Bool?
    var thinking, speed: String?

    var source: ModelSelection { ModelSelection(provider: provider, model: "", engine: engine) }
    var value: ModelSelection { ModelSelection(provider: provider, model: model, engine: engine) }
    var initial: ModelSelection { ModelSelection(provider: provider, model: model, thinking: thinking.flatMap { thinking_levels.contains($0) ? $0 : nil }, speed: speed_levels.isEmpty ? nil : "standard", engine: engine) }
    var brand: String? { custom_provider == true ? nil : value.brand }
    var providerName: String? {
        let label = provider_label.trimmingCharacters(in: .whitespacesAndNewlines)
        return label.isEmpty || label == provider ? nil : label
    }
    var name: String { model_label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? model : model_label }

    func accepts(_ choice: ModelSelection) -> Bool {
        func valid(_ key: String?, _ levels: [String]) -> Bool {
            if levels.isEmpty { return key == nil }
            guard let key, !key.isEmpty else { return false }
            return levels.contains(key)
        }
        if let permission = choice.permission, permissions?.contains(where: { $0.key == permission }) != true { return false }
        return valid(choice.thinking, thinking_levels) && valid(choice.speed, speed_levels)
    }
}

extension ModelOption {
    init(from decoder: Decoder) throws {
        enum Key: CodingKey {
            case provider, provider_label, model, model_label, thinking_levels, speed_levels, supports_chat, supports_worker, engine
            case custom_provider, thinking, speed, permissions, agent
        }
        let c = try decoder.container(keyedBy: Key.self)
        agent = try c.decodeIfPresent(String.self, forKey: .agent)
        permissions = try c.decodeIfPresent([PermissionMode].self, forKey: .permissions)
        custom_provider = try c.decodeIfPresent(Bool.self, forKey: .custom_provider)
        thinking = try c.decodeIfPresent(String.self, forKey: .thinking)
        speed = modelSpeed(try c.decodeIfPresent(String.self, forKey: .speed))
        provider = try c.decode(String.self, forKey: .provider)
        provider_label = try c.decodeIfPresent(String.self, forKey: .provider_label) ?? ""
        model = try c.decode(String.self, forKey: .model)
        model_label = try c.decodeIfPresent(String.self, forKey: .model_label) ?? ""
        thinking_levels = NodeAgent.declaredLevels(try c.decode([String].self, forKey: .thinking_levels))
        let speeds = try c.decodeIfPresent([String].self, forKey: .speed_levels) ?? []
        speed_levels = speeds.contains { modelSpeed($0) == "fast" } ? ["standard", "fast"] : []
        supports_chat = try c.decode(Bool.self, forKey: .supports_chat)
        supports_worker = try c.decode(Bool.self, forKey: .supports_worker)
        engine = try c.decodeIfPresent(String.self, forKey: .engine)
    }
}

enum ModelTarget: Equatable {
    case chat, worker, pai(String)

    @MainActor func title(_ p: Preferences) -> String {
        switch self {
        case .chat: p.text("默认对话", "Default chat")
        case .worker: p.text("默认执行", "Default execution")
        case .pai: p.text("对话模型", "Chat model")
        }
    }
    var canInherit: Bool {
        if case .pai = self { return true }
        return false
    }
}

typealias ModelWriter = @MainActor (ModelSelection?) async throws -> Void

struct ModelContext: Equatable {
    let owner: HostWorkspace.AccountScope
    let nodeID, revision: String
    var generation: UUID
    let target: ModelTarget
    let epoch: Int64?
    let online: Bool
    let options: [ModelOption]?
    let saved: BotModel?
    let effective: ModelSelection?
    var fallback: ModelSelection?
    var usesLocalEngine = false
    var managedModels = false
    var workerEnabled: Bool?
    var labels: EffectiveModel?

    var initial: ModelSelection? {
        var value = effective ?? saved?.selection ?? fallback
        if let item = option(value) {
            if item.thinking_levels.isEmpty && value?.thinking == "off" { value?.thinking = nil }
            if item.speed_levels.isEmpty && value?.speed == "standard" { value?.speed = nil }
            else if !item.speed_levels.isEmpty && value?.speed == nil { value?.speed = "standard" }
        }
        return value
    }

    // A retired source can reappear under the same public name.
    var sourceUnavailable: Bool {
        workerEnabled == true && saved != nil && effective == nil
    }

    var unavailable: Bool {
        if sourceUnavailable { return true }
        guard let initial, options != nil, labels == nil else { return false }
        return option(initial)?.accepts(initial) != true
    }

    var ambiguous: Bool {
        guard let current = option(initial) else { return false }
        return options?.contains { $0.agentID == current.agentID && $0.provider != current.provider && $0.name == current.name } == true
    }

    func option(_ choice: ModelSelection?) -> ModelOption? {
        guard let choice else { return nil }
        return options?.first { $0.provider == choice.provider && $0.engine == choice.engine && $0.model == choice.model }
    }

    func accepts(_ choice: ModelSelection?) -> Bool {
        guard online, usesLocalEngine || managedModels else { return false }
        guard let choice else { return saved != nil && (target.canInherit || workerEnabled != nil) }
        guard let item = option(choice) else { return false }
        if target != .worker && choice.permission != nil { return false }
        if target == .worker && choice.permission == nil {
            if initial?.permission != nil { return false }
            if let modes = item.permissions, !modes.isEmpty,
               choice.engine != initial?.engine || !modes.contains(where: { $0.default == true }) { return false }
        }
        return (sourceUnavailable || saved?.selection != choice) && item.accepts(choice)
    }
}

extension HostWorkspace {
    func modelContext(_ nodeID: String, _ target: ModelTarget, display: Bool = false) -> ModelContext? {
        let page = display ? baseline : current
        guard let account, let host = page?.nodes[nodeID], host.owned == true, host.host_attached,
              host.host_protocol == 1, let revision = host.host_revision else { return nil }
        let saved: BotModel?
        let effective: EffectiveModel?
        var epoch: Int64?
        switch target {
        case .chat:
            guard host.usesLocalEngine else { return nil }
            saved = host.default_chat_model.map(BotModel.selected)
            effective = host.effective_chat_model
        case .worker:
            saved = host.default_worker_model.map(BotModel.selected)
            effective = host.effective_worker_model
        case .pai(let id):
            guard let bot = page?.bots[id], bot.host_node_id == nodeID else { return nil }
            epoch = bot.host_epoch
            saved = bot.chat_model
            effective = bot.effective_chat_model
        }
        if case .selected(let value) = saved, host.device_type == "cloud", value.engine != nil { return nil }
        let options = host.model_catalog?.filter {
            !$0.provider.isEmpty && !$0.model.isEmpty && $0.engine?.isEmpty != true &&
                $0.agentID?.isEmpty == false && (host.usesLocalEngine == ($0.engine != nil)) &&
                (target == .worker ? $0.supports_worker : $0.supports_chat)
        }
        let unique = options.map { Set($0.map(\.value)).count == $0.count } == true
        var context = ModelContext(owner: account, nodeID: nodeID, revision: revision, generation: lease(nodeID),
                            target: target, epoch: epoch, online: host.online, options: unique ? options : nil, saved: saved,
                            effective: effective?.selection, usesLocalEngine: host.usesLocalEngine, managedModels: host.managed_models == true)
        context.labels = effective
        if target == .worker && !host.usesLocalEngine && context.managedModels {
            context.workerEnabled = host.worker_enabled
        }
        if host.usesLocalEngine && target.canInherit && effective == nil && saved?.selection == nil {
            context.labels = host.effective_chat_model
            context.fallback = context.labels?.selection ?? (context.option(host.default_chat_model) == nil ? nil : host.default_chat_model)
        }
        return context
    }

    // Rebind a draft only if the new grant describes exactly the same setting.
    func revalidated(_ draft: ModelContext, display: Bool = false) -> ModelContext? {
        var expected = draft
        expected.generation = lease(draft.nodeID)
        let live = modelContext(draft.nodeID, draft.target, display: display)
        return live == expected ? live : nil
    }

    // The adapter grants access per account, target and version. Never use the legacy chat PATCH for these values.
    func saveModel(_ value: ModelSelection?, in context: ModelContext) async throws {
        guard context == modelContext(context.nodeID, context.target),
              context.accepts(value), let write = modelWriter?(context) else { throw SkiffError.invalidInput }
        try Task.checkCancellation()
        try await write(value)
        // A node.updated event retires write access during refresh. The validated
        // receipt can still close this editor within the same account and target.
        guard account == context.owner, let page = baseline,
              page.nodes[context.nodeID]?.owned == true else { throw CancellationError() }
        if case .pai(let id) = context.target {
            guard let bot = page.bots[id], bot.host_node_id == context.nodeID, bot.host_epoch == context.epoch else {
                throw CancellationError()
            }
        }
    }
}

@MainActor func levelLabel(_ key: String, _ p: Preferences) -> String {
    switch key {
    case "priority", "fast": p.text("快速", "Fast")
    case "standard", "default", "normal": p.text("标准", "Standard")
    case "flex": p.text("弹性", "Flex")
    case "batch": p.text("批量", "Batch")
    case "turbo": p.text("极速", "Turbo")
    case "none": p.text("无", "None")
    case "auto": p.text("自动", "Auto")
    default: p.thinking(key)
    }
}

struct DeviceModelDefaults: View {
    let host: HostDevice

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if host.usesLocalEngine {
                ModelSettingRow(host: host, target: .chat).padding(.horizontal, 14)
                SkiffHairlineDivider()
            }
            ModelSettingRow(host: host, target: .worker).padding(.horizontal, 14)
        }.linearPanel(width: 0)
    }
}

extension EffectiveModel {
    var selection: ModelSelection {
        ModelSelection(provider: provider, model: model, thinking: thinking ?? reasoning ?? reasoning_effort, speed: modelSpeed(speed), engine: engine, permission: permission)
    }

    @MainActor func label(_ p: Preferences) -> String? {
        guard !provider.isEmpty, !model.isEmpty else { return nil }
        return ModelSummary(selection, nil, p, effective: self).text
    }
}

extension HostDevice {
    var usesLocalEngine: Bool { device_type == "desktop" || device_type == "server" }
}

private func agentName(_ id: String) -> String {
    id == "pi-agent" ? "Pi" : AgentProbe.label(id)
}

extension ModelSelection {
    @MainActor func summary(_ option: ModelOption?, _ p: Preferences, showSource: Bool = false) -> String {
        ModelSummary(self, option, p, showSource: showSource).text
    }
}

private struct ModelSummary {
    let agent, provider: String?
    let model, thinking, speed: String
    var text: String { [agent, model, provider, thinking, speed].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ") }

    @MainActor init(_ value: ModelSelection, _ option: ModelOption?, _ p: Preferences, showSource: Bool = false, legacyTitle: String? = nil, effective: EffectiveModel? = nil) {
        let unknown = p.text("未知", "Unknown")
        agent = (option?.agentID ?? value.engine).map(agentName)
        func label(_ value: String?) -> String? {
            let trimmed = value?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return trimmed.isEmpty ? nil : trimmed
        }
        provider = showSource ? (label(effective?.provider_label) ?? option?.providerName ?? label(value.provider) ?? unknown) : nil
        let name = label(effective?.model_label) ?? legacyTitle ?? option?.name ?? value.model
        model = name.isEmpty ? unknown : name
        if let level = value.thinking, level != option?.thinking, option?.thinking_levels.contains(level) == true {
            thinking = p.thinking(level)
        } else { thinking = "" }
        speed = value.showsFastIcon(in: option?.speed_levels) ? levelLabel("fast", p) : ""
    }
}

struct CompactModelValue: View {
    @EnvironmentObject private var p: Preferences
    let value: ModelSelection?
    var option: ModelOption?
    var showSource = false
    var agentTitle: String?
    var effective: EffectiveModel?
    var unavailable = false
    let fallback: String

    var body: some View {
        if let value {
            let row = ModelSummary(value, option, p, showSource: showSource, legacyTitle: agentTitle, effective: effective)
            let model = Text(row.model).foregroundStyle(SkiffTheme.ink)
            let status = unavailable ? p.text(" · 不可用", " · Unavailable") : ""
            let bolt = value.showsFastIcon(in: option?.speed_levels) ?
                Text("\(Image(systemName: "bolt.fill")) ").font(.footnote).foregroundStyle(ServiceMark.gold) : Text("")
            HStack(alignment: .firstTextBaseline, spacing: 5) {
                if let engine = option?.agentID ?? value.engine {
                    ServiceMark.agent(engine).resizable().scaledToFit().frame(width: 16, height: 16)
                        .alignmentGuide(.firstTextBaseline) { $0.height - 3 }
                }
                Text("\(model)\(row.provider.map { "  " + $0 } ?? "")\(row.thinking.isEmpty ? "" : "  " + row.thinking) \(bolt)\(status)")
                    .foregroundStyle(SkiffTheme.muted).fixedSize(horizontal: false, vertical: true)
            }
            .accessibilityElement(children: .ignore).accessibilityLabel(row.text + status)
        } else {
            Text(fallback).foregroundStyle(SkiffTheme.muted)
        }
    }
}

struct ModelSummaryRow: View {
    let title: String
    let value: CompactModelValue
    var disclosure = true

    var body: some View {
        HStack(spacing: 6) {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 6) {
                    Text(title)
                    Spacer(minLength: 0)
                    value
                }
                VStack(alignment: .leading, spacing: 4) {
                    Text(title)
                    value
                }.padding(.vertical, 8).frame(maxWidth: .infinity, alignment: .leading)
            }
            if disclosure {
                Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(SkiffTheme.weak)
            }
        }
        .foregroundStyle(SkiffTheme.ink).multilineTextAlignment(.leading)
        .font(.subheadline).frame(minHeight: 44).contentShape(Rectangle())
    }
}

struct ModelSettingRow: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let host: HostDevice
    let target: ModelTarget
    @State private var editor: ModelContext?

    var body: some View {
        if let hosts = state.hosts, let context = hosts.modelContext(host.node_id, target, display: true) {
            Button { editor = context } label: {
                ModelSummaryRow(title: target.title(p), value: CompactModelValue(value: context.initial,
                    option: context.option(context.initial), showSource: context.ambiguous, effective: context.labels,
                    unavailable: context.unavailable, fallback: fallback(context)))
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier(target.canInherit ? "host-chat-model" : target == .worker ? "default-worker" : "default-chat")
            .sheet(isPresented: Binding(get: { editor != nil }, set: { if !$0 { editor = nil } })) {
                if let editor { ModelPicker(hosts: hosts, context: editor) }
            }
            .onChange(of: hosts.account) { editor = nil }
        }
    }

    private func fallback(_ context: ModelContext) -> String {
        if target.canInherit && context.options?.isEmpty == true { return p.text("没有可用模型", "No models available") }
        if case .legacy(let name) = context.saved { return name }
        if context.workerEnabled != nil { return p.text("跟随平台默认", "Use platform default") }
        if target == .worker && host.usesLocalEngine {
            if let engine = host.default_worker_engine {
                let missing = context.options?.contains(where: { $0.engine == engine }) == false
                return agentName(engine) + (missing ? p.text(" · 不可用", " · Unavailable") : "")
            }
            if host.worker_selection_required == true { return p.text("请选择", "Choose") }
        }
        return p.text("未设置", "Not set")
    }
}

extension AppState {
    func registrationContext(for picker: ModelContext) -> ModelRegistration? {
        guard picker.target == .worker, let hosts, hosts.revalidated(picker) != nil,
              let host = hosts.current?.nodes[picker.nodeID], host.device_type == "desktop" else { return nil }
        return registrationContext(host)
    }
}

struct ModelPicker: View {
    @EnvironmentObject private var state: AppState
    @State private var registration: ModelRegistration?
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let hosts: HostWorkspace
    let context: ModelContext
    @State private var chosenAgent: String?
    @State private var reset = false
    @State private var draft: ModelSelection?
    @State private var failure: SkiffError?
    @State private var saving = false

    init(hosts: HostWorkspace, context: ModelContext) {
        self.hosts = hosts
        self.context = context
        if case .legacy(let id) = context.saved, context.initial == nil {
            _draft = State(initialValue: ModelSelection(provider: "", model: id))
        } else {
            _draft = State(initialValue: context.sourceUnavailable ? nil : context.initial)
        }
    }

    private var readOnly: Bool { hosts.revalidated(context, display: true).flatMap { hosts.modelWriter?($0) } == nil }

    private var status: String? {
        if saving { return nil }
        if hosts.revalidated(context, display: true) == nil || failure == .invalidInput {
            return p.text("设置已变化，请重新打开。", "Settings changed. Reopen to choose again.")
        }
        if !context.online { return p.text("设备离线", "Device offline") }
        if failure == .expired { return p.text("当前无法修改", "Editing unavailable") }
        if reset { return nil }
        guard let options = context.options else { return p.text("模型列表暂不可用", "Model list unavailable") }
        if options.isEmpty {
            if let draft { return draft.model + p.text(" · 不可用", " · Unavailable") }
            return p.text("没有可用模型", "No models available")
        }
        return nil
    }

    private var resetLabel: String {
        context.usesLocalEngine ? p.text("跟随设备默认", "Use device default") : p.text("跟随平台默认", "Use platform default")
    }

    private var canSave: Bool {
        guard !readOnly, !saving, status == nil else { return false }
        if reset { return context.accepts(nil) }
        guard let draft, context.sourceUnavailable || draft != context.initial else { return false }
        return context.accepts(draft)
    }

    var body: some View {
        Form {
            if let status { Text(status).foregroundStyle(SkiffTheme.muted) }
            else if reset { Text(resetLabel) }
            else if let options = context.options {
                fields(options).disabled(readOnly)
                if readOnly && hosts.revalidated(context) != nil {
                    Text(p.text("暂时无法更改", "Changes unavailable")).foregroundStyle(SkiffTheme.muted)
                }
            }
            if !readOnly && context.accepts(nil) && failure != .invalidInput && failure != .expired {
                Button(reset ? p.text("保留当前选择", "Keep current choice") : resetLabel) {
                    failure = nil
                    reset.toggle()
                }.accessibilityIdentifier("model-reset")
            }
            if failure != nil && status == nil {
                Text(p.text("保存失败，请重试。", "Couldn’t save. Try again.")).foregroundStyle(SkiffTheme.danger)
            }
            if let current = state.registrationContext(for: context) {
                Button { registration = current } label: {
                    Label(p.text("添加或编辑模型", "Add or edit model"), systemImage: "plus")
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                }
            }
        }
        .sheet(isPresented: Binding(get: { registration != nil }, set: { if !$0 { registration = nil } })) {
            if let registration { ModelRegistrationForm(context: registration) }
        }
        .disabled(saving)
        .navigationTitle(context.target.title(p))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { SkiffSheetButton(.cancel) { dismiss() }.disabled(saving) }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving, action: save)
                    .disabled(!canSave)
                    .accessibilityIdentifier("model-save")
            }
        }
        .interactiveDismissDisabled(saving)
        .skiffSheetNavigation()
    }

    @ViewBuilder private func fields(_ options: [ModelOption]) -> some View {
        let selected = context.option(draft)
        let agent = chosenAgent ?? selected?.agentID
        let models = options.filter { $0.agentID == agent }
        let groups = Dictionary(grouping: models, by: \.provider)
        Section {
            menu("agent", p.text("智能体", "Agent"), agent.map(agentName), icon: agent.map(ServiceMark.agent)) {
                ForEach(Array(Set(options.compactMap(\.agentID))).sorted(), id: \.self) { id in
                    Button { if id != agent { chosenAgent = id; draft = nil } } label: {
                        Label { Text(agentName(id)) } icon: { ServiceMark.agent(id) }
                    }
                }
            }
            menu("model", p.text("模型", "Model"), selected?.name ?? draft?.model) {
                if groups.count == 1 { modelButtons(models) }
                else {
                    ForEach(groups.keys.sorted(), id: \.self) { id in
                        Section(groups[id]?.first?.providerName ?? id) { modelButtons(groups[id] ?? []) }
                    }
                }
            }.disabled(models.isEmpty)
            if let selected {
                if !selected.thinking_levels.isEmpty {
                    menu("thinking", p.text("思考强度", "Thinking"), draft?.thinking.map(p.thinking)) {
                        ForEach(selected.thinking_levels, id: \.self) { key in
                            Button(p.thinking(key)) { draft?.thinking = key }
                        }
                    }
                } else if draft?.thinking != nil {
                    Button(p.text("使用模型默认值", "Use model default")) { draft?.thinking = nil }
                }
                if selected.speed_levels.contains("fast") {
                    Toggle(p.text("快速模式", "Fast mode"), isOn: Binding(get: { draft?.speed == "fast" },
                        set: { draft?.speed = $0 ? "fast" : "standard" })).accessibilityIdentifier("model-speed")
                    speedNotice(p)
                } else if draft?.speed == "fast" {
                    Button(p.text("改用标准", "Use standard speed")) { draft?.speed = nil }
                }
                if context.target == .worker, let modes = selected.permissions, !modes.isEmpty {
                    let key = draft?.permission ?? modes.first(where: { $0.default == true && context.initial?.engine == selected.engine && context.initial?.permission == nil })?.key
                    let name = modes.first { $0.key == key }.map { p.text($0.label, $0.label_en) }
                    menu("permission", p.text("权限", "Permissions"), name ?? p.text("不可用", "Unavailable")) {
                        ForEach(modes, id: \.key) { mode in
                            Button(p.text(mode.label, mode.label_en)) { draft?.permission = mode.key }
                        }
                    }
                }
            }
        } footer: {
            if context.sourceUnavailable && draft == nil {
                Text(p.text("原来源不可用，请重新选择。", "Source unavailable. Choose again."))
            } else if let draft, !draft.model.isEmpty, selected == nil || (context.initial == draft && selected?.accepts(draft) != true) {
                Text(p.text("原设置不可用，请重新选择。", "Previous selection unavailable. Choose again."))
            }
        }
    }

    private func modelButtons(_ models: [ModelOption]) -> some View {
        ForEach(models, id: \.value) { item in
            Button(item.name) {
                guard context.option(draft) != item else { return }
                let previous = draft ?? context.initial
                var next = item.initial
                if context.target == .worker, previous?.engine == item.engine,
                   let key = previous?.permission, item.permissions?.contains(where: { $0.key == key }) == true {
                    next.permission = key
                }
                draft = next
            }
        }
    }

    private func menu<Items: View>(_ id: String, _ title: String, _ value: String?, icon: Image? = nil,
                                   @ViewBuilder items: () -> Items) -> some View {
        let text = value.flatMap { $0.isEmpty ? nil : $0 } ?? p.text("选择", "Choose")
        return Menu(content: items) {
            HStack(spacing: 8) {
                Text(title).foregroundStyle(SkiffTheme.ink).layoutPriority(1)
                Spacer(minLength: 0)
                if let icon { icon.resizable().scaledToFit().frame(width: 18, height: 18) }
                Text(text).foregroundStyle(SkiffTheme.muted).multilineTextAlignment(.trailing)
                Image(systemName: "chevron.up.chevron.down").font(.caption)
            }
            .lineLimit(nil).fixedSize(horizontal: false, vertical: true)
            .frame(minHeight: 44).contentShape(Rectangle())
        }
        .accessibilityLabel(title).accessibilityValue(text)
        .accessibilityIdentifier("model-" + id)
    }

    private func save() {
        guard canSave, let context = hosts.revalidated(context) else { return }
        failure = nil
        saving = true
        let value = reset ? nil : draft
        Task {
            do {
                try await hosts.saveModel(value, in: context)
                dismiss()
            } catch {
                saving = false
                switch error {
                case SkiffError.http(409, _), SkiffError.http(412, _), SkiffError.invalidInput: failure = .invalidInput
                case SkiffError.http(403, _), SkiffError.expired: failure = .expired
                default: failure = .invalidResponse
                }
            }
        }
    }
}

struct ModelRegistrationForm: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let context: ModelRegistration
    @State var selection = ModelSelection(provider: "", model: "")
    @State var name = ""
    @State private var manual = false
    @State private var saving = false
    @State private var failure: SkiffError?

    private var options: [ModelOption] {
        context.catalog.filter { $0.engine == selection.engine && $0.provider == selection.provider }
    }

    private var channels: [ModelOption] {
        var seen = Set<ModelSelection>()
        return context.catalog.filter { $0.engine == selection.engine && seen.insert($0.source).inserted }
    }

    private var active: Bool { state.registrationContext(context.host) == context }

    var body: some View {
        Form {
            Section {
                Menu {
                    ForEach(context.engines, id: \.self) { id in
                        Button {
                            if id != selection.engine {
                                selection = ModelSelection(provider: "", model: "", engine: id)
                                manual = true
                                name = ""
                                failure = nil
                            }
                        } label: { Label { Text(agentName(id)) } icon: { ServiceMark.agent(id) } }
                    }
                } label: {
                    LabeledContent(p.text("智能体", "Agent")) {
                        if let engine = selection.engine {
                            HStack { ServiceMark.agentIcon(engine); Text(agentName(engine)) }
                        } else { Text(p.text("选择", "Choose")) }
                    }.frame(minHeight: 44)
                }
                if let engine = selection.engine {
                    Menu {
                        ForEach(channels, id: \.source) { channel in
                            source(engine, channel.providerName ?? channel.provider, channel)
                        }
                        source(engine, p.text("新渠道", "New channel"), nil)
                    } label: {
                        LabeledContent(p.text("来源", "Source"), value: manual ? p.text("新渠道", "New channel") : options.first?.providerName ?? selection.provider)
                    }
                    if manual {
                        field(p.text("渠道键", "Provider key"), Binding(get: { selection.provider }, set: {
                            selection = ModelSelection(provider: $0, model: "", engine: engine)
                        }))
                    }
                    field(p.text("渠道名称", "Channel name"), $name)
                    HStack {
                        field(p.text("模型 ID", "Model ID"), Binding(get: { selection.model }, set: {
                            let id = $0
                            selection = options.first { $0.model == id }?.initial ?? ModelSelection(provider: selection.provider, model: id, engine: engine)
                        }))
                        if !options.isEmpty {
                            Menu {
                                ForEach(options, id: \.model) { item in
                                    Button(item.name) { selection = item.initial }
                                }
                            } label: {
                                Image(systemName: "chevron.up.chevron.down").frame(width: 44, height: 44)
                            }.accessibilityLabel(p.text("选择模型", "Choose model"))
                        }
                    }
                    if let option = options.first(where: { $0.model == selection.model }) {
                        if !option.thinking_levels.isEmpty {
                            Picker(p.text("思考强度", "Thinking"), selection: $selection.thinking) {
                                Text(p.text("选择", "Choose")).tag(String?.none).disabled(true)
                                ForEach(option.thinking_levels, id: \.self) { key in
                                    Text(p.thinking(key)).tag(Optional(key))
                                }
                            }
                        }
                        if option.speed_levels.contains("fast") {
                            Toggle(p.text("快速模式", "Fast mode"), isOn: Binding(get: { selection.speed == "fast" },
                                set: { selection.speed = $0 ? "fast" : "standard" }))
                            speedNotice(p)
                        }
                    }
                }
            }.textInputAutocapitalization(.never).autocorrectionDisabled()
            if !saving && !active {
                Text(p.text("设置已变化，请重新打开。", "Settings changed. Reopen to continue."))
            } else if let failure { Text(ModelRegistration.message(failure, p)).foregroundStyle(SkiffTheme.danger) }
        }
        .disabled(saving || !active)
        .navigationTitle(p.text("添加或编辑模型", "Add or edit model"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { SkiffSheetButton(.cancel) { dismiss() }.disabled(saving) }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving, action: save)
                    .disabled(saving || !active || context.fields(selection, name: name) == nil)
            }
        }
        .interactiveDismissDisabled(saving)
        .skiffSheetNavigation()
    }

    private func field(_ title: String, _ value: Binding<String>) -> some View {
        LabeledContent(title) {
            TextField("", text: value).multilineTextAlignment(.trailing).accessibilityLabel(title)
        }.frame(minHeight: 44)
    }

    private func source(_ id: String, _ title: String, _ item: ModelOption?) -> some View {
        Button {
            manual = item == nil
            selection = item?.source ?? ModelSelection(provider: "", model: "", engine: id)
            name = item == nil ? "" : title
            failure = nil
        } label: {
            Text(title)
        }
    }

    private func save() {
        guard !saving && active else { return }
        failure = nil
        saving = true
        Task {
            do {
                let item = try await state.registerModel(selection, name: name, in: context)
                name = item.provider_label
                dismiss()
            } catch { saving = false; failure = error as? SkiffError ?? .invalidResponse }
        }
    }
}
