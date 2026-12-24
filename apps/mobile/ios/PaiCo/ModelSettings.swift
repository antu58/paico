import SwiftUI

struct ModelSelection: Codable, Hashable {
    let provider, model: String
    var thinking, speed, engine: String?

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
        thinking = try c.decodeIfPresent(String.self, forKey: .thinking).flatMap { $0.isEmpty ? nil : $0 }
        speed = try c.decodeIfPresent(String.self, forKey: .speed).flatMap { $0.isEmpty ? nil : $0 }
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

struct ModelOption: Decodable, Hashable {
    let provider, provider_label, model, model_label: String
    let thinking_levels, speed_levels: [String]
    let supports_chat, supports_worker: Bool
    let engine: String?

    var source: ModelSelection { ModelSelection(provider: provider, model: "", engine: engine) }
    var value: ModelSelection { ModelSelection(provider: provider, model: model, engine: engine) }
    var sourceLabel: String {
        let name = provider_label.isEmpty ? provider : provider_label
        return engine.map { name + " · " + AgentProbe.label($0) } ?? name
    }
    var name: String { model_label.isEmpty ? model : model_label }

    func accepts(_ choice: ModelSelection) -> Bool {
        func valid(_ key: String?, _ levels: [String]) -> Bool {
            if levels.isEmpty { return key == nil }
            guard let key, !key.isEmpty else { return false }
            return levels.contains(key)
        }
        return valid(choice.thinking, thinking_levels) && valid(choice.speed, speed_levels)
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
    let effective, fallback: ModelSelection?

    var initial: ModelSelection? {
        if target.canInherit && options?.isEmpty == true { return nil }
        var value = effective ?? saved?.selection
        if target.canInherit && effective == nil && (value == nil || (options != nil && option(value) == nil)) {
            value = fallback
        }
        if let item = option(value) {
            if item.thinking_levels.isEmpty { value?.thinking = nil }
            if item.speed_levels.isEmpty { value?.speed = nil }
        }
        return value
    }

    func option(_ choice: ModelSelection?) -> ModelOption? {
        guard let choice else { return nil }
        return options?.first { $0.provider == choice.provider && $0.engine == choice.engine && $0.model == choice.model }
    }

    func accepts(_ choice: ModelSelection?) -> Bool {
        guard online, options != nil else { return false }
        guard let choice else { return target.canInherit && saved != nil }
        return saved?.selection != choice && option(choice)?.accepts(choice) == true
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
                (host.device_type != "cloud" || $0.engine == nil) &&
                (target == .worker ? $0.supports_worker : $0.supports_chat)
        }
        let unique = options.map { Set($0.map(\.value)).count == $0.count } == true
        return ModelContext(owner: account, nodeID: nodeID, revision: revision, generation: lease(nodeID),
                            target: target, epoch: epoch, online: host.online, options: unique ? options : nil, saved: saved,
                            effective: effective?.selection, fallback: target.canInherit ? host.effective_chat_model?.selection ?? host.default_chat_model : nil)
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
        guard account == context.owner, current?.nodes[context.nodeID]?.owned == true else { throw CancellationError() }
        if case .pai(let id) = context.target {
            guard let bot = current?.bots[id], bot.host_node_id == context.nodeID, bot.host_epoch == context.epoch else {
                throw CancellationError()
            }
        }
    }
}

@MainActor func levelLabel(_ key: String, _ p: Preferences) -> String {
    switch key {
    case "fast": p.text("快速", "Fast")
    case "priority", "standard", "default", "normal": p.text("标准", "Standard")
    case "flex": p.text("弹性", "Flex")
    case "batch": p.text("批量", "Batch")
    case "turbo": p.text("极速", "Turbo")
    case "none": p.text("无", "None")
    case "auto": p.text("自动", "Auto")
    default: NodeAgent.thinkingLevels.contains(key) ? NodeAgent.thinkingLabel(key, chinese: p.chinese) : p.text("其他", "Other")
    }
}

struct DeviceModelDefaults: View {
    let host: HostDevice

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ModelSettingRow(host: host, target: .chat).padding(.horizontal, 14)
            SkiffHairlineDivider()
            ModelSettingRow(host: host, target: .worker).padding(.horizontal, 14)
        }.linearPanel(width: 0)
    }
}

extension EffectiveModel {
    var selection: ModelSelection {
        ModelSelection(provider: provider, model: model, thinking: reasoning_effort, speed: speed, engine: engine)
    }

    @MainActor func label(_ p: Preferences) -> String? {
        guard !provider.isEmpty, !model.isEmpty else { return nil }
        return selection.summary(nil, p)
    }
}

extension ModelSelection {
    @MainActor func summary(_ option: ModelOption?, _ p: Preferences) -> String {
        [option?.sourceLabel ?? provider, option?.name ?? model, thinking.map { levelLabel($0, p) },
         speed.map { levelLabel($0, p) }].compactMap { $0 }.joined(separator: " · ")
    }
}

struct CompactModelValue: View {
    @EnvironmentObject private var p: Preferences
    let value: ModelSelection?
    var option: ModelOption?
    let fallback: String

    var body: some View {
        if let value {
            HStack(spacing: 5) {
                Group {
                    if let brand = value.brand {
                        Image("Model-\(brand)").resizable().frame(width: 16, height: 16)
                    } else {
                        Image(systemName: "cube").font(.subheadline)
                    }
                }.padding(.trailing, 3).fixedSize()
                Text(option?.name ?? value.model).foregroundStyle(SkiffTheme.ink).layoutPriority(-1)
                if let level = value.thinking { Text(levelLabel(level, p)).fixedSize() }
                if value.showsFastIcon(in: option?.speed_levels) {
                    Image(systemName: "bolt.fill").font(.footnote).foregroundStyle(Color(red: 0.91, green: 0.65, blue: 0.1))
                }
            }
            .lineLimit(1).foregroundStyle(SkiffTheme.muted)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(value.summary(option, p))
        } else {
            Text(fallback).lineLimit(1).foregroundStyle(SkiffTheme.muted)
        }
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
                HStack(spacing: 6) {
                    Text(target.title(p)).foregroundStyle(SkiffTheme.ink).fixedSize()
                    Spacer(minLength: 0)
                    CompactModelValue(value: context.initial, option: context.option(context.initial), fallback: fallback(context))
                    Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(SkiffTheme.weak)
                }
                .font(.subheadline).frame(minHeight: 44).contentShape(Rectangle())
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
        return p.text("未设置", "Not set")
    }
}

struct ModelPicker: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let hosts: HostWorkspace
    let context: ModelContext
    @State private var draft: ModelSelection?
    @State private var failure: SkiffError?
    @State private var saving = false

    init(hosts: HostWorkspace, context: ModelContext) {
        self.hosts = hosts
        self.context = context
        if case .legacy(let id) = context.saved, context.initial == nil {
            _draft = State(initialValue: ModelSelection(provider: "", model: id))
        } else {
            _draft = State(initialValue: context.initial)
        }
    }

    private var readOnly: Bool { hosts.revalidated(context, display: true).flatMap { hosts.modelWriter?($0) } == nil }

    private var status: String? {
        if hosts.revalidated(context, display: true) == nil || failure == .invalidInput {
            return p.text("设置已变化，请重新打开。", "Settings changed. Reopen to choose again.")
        }
        if !context.online { return p.text("设备离线", "Device offline") }
        guard let options = context.options else { return p.text("模型列表暂不可用", "Model list unavailable") }
        if options.isEmpty { return p.text("没有可用模型", "No models available") }
        if failure == .expired { return p.text("当前无法修改", "Editing unavailable") }
        return nil
    }

    var body: some View {
        Form {
            if let status { Text(status).foregroundStyle(SkiffTheme.muted) }
            else if let options = context.options {
                fields(options).disabled(readOnly)
                if readOnly && hosts.revalidated(context) != nil {
                    Text(p.text("暂时无法更改", "Changes unavailable")).foregroundStyle(SkiffTheme.muted)
                }
                if failure != nil {
                    Text(p.text("保存失败，请重试。", "Couldn’t save. Try again.")).foregroundStyle(SkiffTheme.danger)
                }
            }
        }
        .disabled(saving)
        .navigationTitle(context.target.title(p))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { SkiffSheetButton(.cancel) { dismiss() }.disabled(saving) }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving, action: save)
                    .disabled(status != nil || readOnly || draft == context.initial || !context.accepts(draft))
                    .accessibilityIdentifier("model-save")
            }
        }
        .interactiveDismissDisabled(saving)
        .skiffSheetNavigation()
    }

    @ViewBuilder private func fields(_ options: [ModelOption]) -> some View {
        let selected = context.option(draft)
        let models = options.filter { $0.provider == draft?.provider && $0.engine == draft?.engine }
        var seen = Set<ModelSelection>()
        let providers = options.filter { seen.insert($0.source).inserted }
        Section {
            menu("provider", p.text("供应商", "Provider"), models.first?.sourceLabel ?? draft?.provider) {
                ForEach(providers, id: \.source) { item in
                    Button(item.sourceLabel) { if models.first?.source != item.source { draft = item.source } }
                }
            }
            menu("model", p.text("模型", "Model"), selected?.name ?? draft?.model) {
                ForEach(models, id: \.model) { item in
                    Button(item.name) {
                        if selected != item || draft.map(item.accepts) != true { draft = item.value }
                    }
                }
            }.disabled(models.isEmpty)
            if let selected {
                levels("thinking", p.text("思考强度", "Thinking"), selected.thinking_levels, \.thinking)
                levels("speed", p.text("速度", "Speed"), selected.speed_levels, \.speed)
            }
        } footer: {
            if let draft, !draft.model.isEmpty, selected == nil || (context.initial == draft && selected?.accepts(draft) != true) {
                Text(p.text("原设置不可用，请重新选择。", "Previous selection unavailable. Choose again."))
            }
        }
    }

    @ViewBuilder private func levels(_ id: String, _ title: String, _ choices: [String],
                                    _ key: WritableKeyPath<ModelSelection, String?>) -> some View {
        if !choices.isEmpty {
            menu(id, title, draft?[keyPath: key].map { levelLabel($0, p) }) {
                ForEach(choices, id: \.self) { value in
                    Button(levelLabel(value, p)) { draft?[keyPath: key] = value }
                }
            }
        }
    }

    private func menu<Items: View>(_ id: String, _ title: String, _ value: String?, @ViewBuilder items: () -> Items) -> some View {
        Menu(content: items) {
            HStack(spacing: 10) {
                Text(title).foregroundStyle(SkiffTheme.ink).layoutPriority(1)
                Spacer(minLength: 0)
                Text(value.flatMap { $0.isEmpty ? nil : $0 } ?? p.text("选择", "Choose"))
                    .foregroundStyle(SkiffTheme.muted).multilineTextAlignment(.trailing)
                Image(systemName: "chevron.up.chevron.down").font(.caption)
            }.frame(minHeight: 44).contentShape(Rectangle())
        }.accessibilityIdentifier("model-" + id)
    }

    private func save() {
        guard !saving, let context = hosts.revalidated(context) else { return }
        saving = true
        let value = draft
        Task {
            defer { saving = false }
            do {
                try await hosts.saveModel(value, in: context)
                dismiss()
            } catch {
                switch error {
                case SkiffError.http(409, _), SkiffError.http(412, _), SkiffError.invalidInput: failure = .invalidInput
                case SkiffError.http(403, _), SkiffError.expired: failure = .expired
                default: failure = .invalidResponse
                }
            }
        }
    }
}
