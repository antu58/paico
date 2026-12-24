import SwiftUI

struct ModelSelection: Codable, Hashable {
    let provider, model: String
    var thinking, speed, engine: String?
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
        var epoch: Int64?
        switch target {
        case .chat: saved = host.default_chat_model.map(BotModel.selected)
        case .worker: saved = host.default_worker_model.map(BotModel.selected)
        case .pai(let id):
            guard let bot = page?.bots[id], bot.host_node_id == nodeID else { return nil }
            epoch = bot.host_epoch
            saved = bot.chat_model
        }
        if case .selected(let value) = saved, host.device_type == "cloud", value.engine != nil { return nil }
        let options = host.model_catalog?.filter {
            !$0.provider.isEmpty && !$0.model.isEmpty && $0.engine?.isEmpty != true &&
                (host.device_type != "cloud" || $0.engine == nil) &&
                (target == .worker ? $0.supports_worker : $0.supports_chat)
        }
        let unique = options.map { Set($0.map(\.value)).count == $0.count } == true
        return ModelContext(owner: account, nodeID: nodeID, revision: revision, generation: lease(nodeID),
                            target: target, epoch: epoch, online: host.online, options: unique ? options : nil, saved: saved)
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

@MainActor private func levelLabel(_ key: String, _ p: Preferences) -> String {
    switch key {
    case "fast": p.text("快速", "Fast")
    case "standard": p.text("标准", "Standard")
    case "normal": p.text("普通", "Normal")
    case "default": p.text("默认", "Default")
    default: NodeAgent.thinkingLevels.contains(key) ? NodeAgent.thinkingLabel(key, chinese: p.chinese) : key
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
    @MainActor func label(_ p: Preferences) -> String? {
        guard !provider.isEmpty, !model.isEmpty else { return nil }
        let source: String? = switch inherited_from {
        case "platform": p.text("跟随平台默认", "Platform default")
        case "device": p.text("跟随设备默认", "Device default")
        default: nil
        }
        return [inherited ? source : nil, provider, model, reasoning_effort.map { levelLabel($0, p) },
                speed.map { levelLabel($0, p) }].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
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
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(target.title(p)).font(.subheadline.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                        Text(summary(context)).font(.footnote).foregroundStyle(SkiffTheme.muted)
                    }
                    Spacer(minLength: 0)
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.weak)
                }
                .padding(.vertical, 11).frame(minHeight: 44).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier(target.canInherit ? "host-chat-model" : target == .worker ? "default-worker" : "default-chat")
            .sheet(isPresented: Binding(get: { editor != nil }, set: { if !$0 { editor = nil } })) {
                if let editor { ModelPicker(hosts: hosts, context: editor) }
            }
            .onChange(of: hosts.account) { editor = nil }
        }
    }

    private func summary(_ context: ModelContext) -> String {
        let effective = switch target {
        case .chat: host.effective_chat_model
        case .worker: host.effective_worker_model
        case .pai(let id): state.hosts?.baseline?.bots[id]?.effective_chat_model
        }
        if let label = effective?.label(p) { return label }
        if case .legacy(let name) = context.saved { return name }
        let follow = p.text("跟随电脑默认", "Use computer default")
        let inherits = target.canInherit && context.saved == nil
        guard let value = inherits ? host.default_chat_model : context.saved?.selection else {
            return inherits ? follow : p.text("未设置", "Not set")
        }
        let option = context.option(value)
        return [inherits ? follow : nil, option?.sourceLabel ?? value.provider, option?.name ?? value.model,
                value.thinking.map { levelLabel($0, p) }, value.speed.map { levelLabel($0, p) }]
            .compactMap { $0 }.joined(separator: " · ")
    }
}

private struct ModelPicker: View {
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
        if case .legacy(let id) = context.saved {
            _draft = State(initialValue: ModelSelection(provider: "", model: id))
        } else {
            _draft = State(initialValue: context.saved?.selection)
        }
    }

    private var readOnly: Bool { hosts.revalidated(context).flatMap { hosts.modelWriter?($0) } == nil }

    private var status: String? {
        if hosts.revalidated(context, display: true) == nil || failure == .invalidInput {
            return p.text("设置已变化，请重新打开。", "Settings changed. Reopen to choose again.")
        }
        if !context.online { return p.text("设备离线", "Device offline") }
        guard let options = context.options else { return p.text("模型列表暂不可用", "Model list unavailable") }
        if options.isEmpty && !context.accepts(nil) { return p.text("没有可用模型", "No models available") }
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
                    .disabled(status != nil || readOnly || !context.accepts(draft))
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
        if context.target.canInherit {
            Button { draft = nil } label: {
                HStack {
                    Text(p.text("跟随电脑默认", "Use computer default")).foregroundStyle(SkiffTheme.ink)
                    Spacer()
                    if draft == nil { Image(systemName: "checkmark") }
                }.frame(minHeight: 44)
            }.accessibilityIdentifier("model-inherit").accessibilityAddTraits(draft == nil ? .isSelected : [])
        }
        if options.isEmpty {
            Text(p.text("没有可用模型", "No models available")).foregroundStyle(SkiffTheme.muted)
        } else {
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
                if let draft, !draft.model.isEmpty, selected == nil || (context.saved?.selection == draft && selected?.accepts(draft) != true) {
                    Text(p.text("原设置不可用，请重新选择。", "Previous selection unavailable. Choose again."))
                }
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
