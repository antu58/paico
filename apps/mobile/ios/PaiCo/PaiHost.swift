import SwiftUI

struct PaiMemorySummary: Equatable {
    let updated_at: String?
}

extension HostWorkspace {
    // Only this visible-page request can decode memory. Never put the response on a store.
    func readMemory(_ scope: MemoryScope, using fetch: (String) async throws -> Data) async throws -> String {
        struct Page: Decodable {
            struct Entry: Decodable {
                let entry_id, body: String
            }
            let host_node_id, host_revision: String
            let host_epoch: Int64
            let content: String?
            let entries: [Entry]?
        }
        guard scope == memoryScope(botID: scope.botID, entryID: scope.entryID) else { throw SkiffError.invalidResponse }
        try Task.checkCancellation()
        let query = scope.entryID.map { "?entry_id=" + $0 } ?? ""
        let data = try await fetch(Repository.base + "/bots/" + scope.botID + "/memory" + query)
        try Task.checkCancellation()
        guard scope == memoryScope(botID: scope.botID, entryID: scope.entryID),
              let page = try? JSONDecoder().decode(Page.self, from: data),
              page.host_node_id == scope.nodeID, page.host_epoch == scope.epoch, page.host_revision == scope.revision
        else { throw SkiffError.invalidResponse }
        if let id = scope.entryID {
            guard let entries = page.entries, entries.count == 1, entries[0].entry_id == id,
                  page.content == nil else { throw SkiffError.invalidResponse }
            return entries[0].body
        }
        guard let content = page.content, page.entries == nil else { throw SkiffError.invalidResponse }
        return content
    }
}

struct PaiPresence: Equatable {
    let node: String
    let epoch: Int64
    let offline, available: Bool

    init(_ pai: HostPai) {
        node = pai.host_node_id
        epoch = pai.host_epoch
        offline = !pai.host_online
        available = pai.online
    }
}

extension AppState {
    func paiPresence(_ bot: Bot) -> PaiPresence? {
        guard let status = hosts?.paiPresence[bot.id], status.node == bot.host_node_id else { return nil }
        return status
    }

    func paiStatusLabel(_ bot: Bot) -> String {
        guard let status = paiPresence(bot) else { return "" }
        if status.offline { return preferences.text("离线", "Offline") }
        return status.available ? preferences.text("在线", "Online") : preferences.text("暂不可用", "Unavailable")
    }
}

struct HostInformation: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let hosts: HostWorkspace
    let id: String
    private var memoryStatus: String {
        let unavailable = p.text("暂不可用", "Unavailable")
        guard let page = hosts.deviceDisplay, let pai = page.bots[id] else { return unavailable }
        guard pai.host_online else { return p.text("设备离线", "Device offline") }
        guard pai.availability.memoryAvailable, let node = page.nodes[pai.host_node_id], node.owned == true,
              node.capabilities?.memory_read == true, node.host_revision != nil, let summary = pai.memorySummary else { return unavailable }
        guard let raw = summary.updated_at else { return p.text("暂无长期记忆", "No memory yet") }
        let date = Conversation.parseDate(raw)
        guard date != .distantPast else { return unavailable }
        return date.formatted(.dateTime.year().month().day().hour().minute().locale(p.locale))
    }

    @State private var editor: HostWorkspace.Configuration?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let snapshot = hosts.baseline, let pai = snapshot.bots[id], let node = snapshot.nodes[pai.host_node_id] {
                HStack(spacing: 8) {
                    Text(p.text("所属设备", "Device")).layoutPriority(1)
                    Spacer(minLength: 0)
                    Text(node.displayName).foregroundStyle(SkiffTheme.muted)
                        .multilineTextAlignment(.trailing)
                }
                .font(.subheadline).frame(minHeight: 44)
                HStack(spacing: 8) {
                    Text(p.text("长期记忆", "Long-term memory")).layoutPriority(1)
                    Spacer(minLength: 0)
                    Text(memoryStatus).foregroundStyle(SkiffTheme.muted).multilineTextAlignment(.trailing)
                }
                .font(.subheadline).frame(minHeight: 44)
                let scope = hosts.configuration(id, display: true)
                if node.hasModelSettings || pai.chat_model?.selection != nil || (pai.effective_chat_model != nil && node.readyChatProbes.isEmpty) {
                    ModelSettingRow(host: node, target: .pai(id))
                } else if scope != nil || pai.effective_chat_model != nil || (node.showModelAgent && pai.effective_chat != nil) {
                    let legacy = pai.effective_chat_model == nil ? pai.effective_chat : nil
                    let value = pai.effective_chat_model?.selection ?? legacy.map {
                        ModelSelection(provider: "", model: $0.model ?? "", thinking: $0.thinking, engine: $0.engine)
                    }
                    Button { editor = scope } label: {
                        ModelSummaryRow(title: p.text("对话模型", "Chat model"),
                            value: CompactModelValue(value: value, showAgent: node.showModelAgent,
                                agentTitle: legacy.map(node.chatModelTitle), effective: pai.effective_chat_model, fallback: p.text("当前选择不可用", "Selection unavailable")),
                            disclosure: scope != nil)
                    }
                    .buttonStyle(.plain).disabled(hosts.deviceDisplay == nil)
                    .accessibilityIdentifier("host-chat-model")
                }
            } else if hosts.readFailed {
                Button(p.text("重试", "Retry")) { Task { try? await state.refreshHosts() } }
                    .frame(minHeight: 44).disabled(hosts.checking && hosts.deviceDisplay == nil)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .sheet(item: $editor) { scope in
            HostChatPicker(hosts: hosts, scope: scope)
        }
        .onChange(of: hosts.account) { _, _ in
            editor = nil
        }
    }
}

extension HostWorkspace.Configuration: Identifiable {
    var id: String { bot }
}

struct HostChatPicker: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let hosts: HostWorkspace
    let scope: HostWorkspace.Configuration
    @State private var choice: HostChoice?
    @State private var saving = false
    @State private var initialized = false

    var body: some View {
        Group {
            if let current = hosts.configuration(scope.bot, display: true), current.owner == scope.owner,
               current.node == scope.node, current.epoch == scope.epoch, current.revision == scope.revision,
               let node = hosts.baseline?.nodes[current.node], let pai = hosts.baseline?.bots[current.bot] {
                form(node, pai, current)
            } else {
                SkiffEmptyState(title: p.text("设备状态已变化，请重新选择", "Device status changed. Reopen the model picker."),
                                symbol: "exclamationmark.circle")
            }
        }
        .navigationTitle(p.text("对话模型", "Chat model"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }.disabled(saving)
            }
        }
        .interactiveDismissDisabled(saving)
        .skiffSheetNavigation()
    }

    private func form(_ node: HostDevice, _ pai: HostPai, _ current: HostWorkspace.Configuration) -> some View {
        let saved = (pai.effective_chat ?? pai.chat).map { HostChoice(engine: $0.engine, model: $0.model ?? "", thinking: $0.thinking ?? "") }
        let probe = node.chatProbes.first { $0.engine == choice?.engine }
        let models = probe?.models ?? []
        let levels = models.first { $0.id == choice?.model }?.levels ?? []
        return Form {
            Picker(p.text("智能体", "Agent"), selection: Binding(get: { choice?.engine ?? "" }, set: { value in
                choice = value.isEmpty ? nil : HostChoice(engine: value)
            })) {
                if choice == nil { Text(p.text("选择", "Choose")).tag("").disabled(true) }
                if let choice, probe == nil { Text(p.text("不可用", "Unavailable")).tag(choice.engine).disabled(true) }
                ForEach(node.chatProbes, id: \.engine) { probe in
                    Label { Text(node.chatAgentName(probe.engine)) } icon: { ServiceMark.agent(probe.engine) }.tag(probe.engine)
                }
            }
            if choice != nil, !models.isEmpty {
                Picker(p.text("模型", "Model"), selection: Binding(get: { choice?.model ?? "" }, set: {
                    choice?.model = $0
                    choice?.thinking = ""
                })) {
                    Text(p.text("跟随智能体", "Agent default")).tag("")
                    if let value = choice?.model, !value.isEmpty, !models.contains(where: { $0.id == value }) {
                        Text(p.text("不可用", "Unavailable")).tag(value).disabled(true)
                    }
                    ForEach(models) { item in
                        Label { Text(item.hostTitle) } icon: {
                            ServiceMark.image(ServiceMark.agentModel(item.id, engine: probe?.engine ?? "").brand)
                        }.tag(item.id)
                    }
                }
            }
            if !levels.isEmpty {
                Picker(p.text("思考强度", "Thinking"), selection: Binding(get: { choice?.thinking ?? "" }, set: { choice?.thinking = $0 })) {
                    Text(p.text("选择强度", "Choose effort")).tag("").disabled(true)
                    if let value = choice?.thinking, !value.isEmpty, !levels.contains(value) {
                        Text(p.text("不可用", "Unavailable")).tag(value).disabled(true)
                    }
                    ForEach(levels, id: \.self) { Text(NodeAgent.thinkingLabel($0, chinese: p.chinese)).tag($0) }
                }
            }
        }
        .pickerStyle(.menu)
        .disabled(saving)
        .onAppear {
            if !initialized { choice = saved; initialized = true }
        }
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving) {
                    let selection = choice
                    saving = true
                    Task {
                        defer { saving = false }
                        do {
                            try await state.saveHostChoice(selection, scope: current)
                            dismiss()
                        } catch {
                            guard hosts.account == scope.owner else { return }
                            state.showLocalToast(zh: "未能保存对话模型，请检查设备状态后重试。", en: "Couldn’t save the chat model. Check the device and try again.",
                                                 resourceType: "bot", resourceID: scope.bot, error: true)
                        }
                    }
                }
                .disabled(hosts.deviceDisplay == nil || !initialized || choice == saved || choice?.valid(in: node) == false)
            }
        }
    }
}
