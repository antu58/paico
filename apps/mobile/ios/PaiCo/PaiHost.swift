import SwiftUI

struct PaiHostLabel: View {
    @EnvironmentObject private var p: Preferences
    let host: String
    let online: Bool

    var body: some View {
        HStack(spacing: 5) {
            Text(p.text("来自 \(host)", "From \(host)")).lineLimit(1)
            Circle().fill(online ? ProfileStyle.verified : SkiffTheme.muted)
                .frame(width: 7, height: 7).accessibilityHidden(true)
            Text(online ? p.text("在线", "Online") : p.text("离线", "Offline")).layoutPriority(1)
        }
        .font(.caption).foregroundStyle(SkiffTheme.muted)
        .accessibilityElement(children: .combine)
    }
}

struct PaiMemorySheet: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    let workspace: HostWorkspace
    let botID: String
    var entryID: String? = nil
    let fetch: (String) async throws -> Data

    var body: some View {
        VStack(spacing: 8) {
            if let snapshot = workspace.current, let pai = snapshot.bots[botID],
               let node = snapshot.nodes[pai.host_node_id] {
                Text(pai.name).font(.headline).multilineTextAlignment(.center)
                PaiHostLabel(host: node.displayName, online: pai.host_online)
                if !pai.host_online {
                    SkiffEmptyState(title: p.text("宿主机离线，暂不可查看", "The host is offline. Its memory is unavailable."),
                                    symbol: "wifi.slash")
                } else if phase == .active, let scope = workspace.memoryScope(botID: botID, entryID: entryID) {
                    MemoryReader { try await workspace.readMemory(scope, using: fetch) }.id(scope)
                } else {
                    unavailable
                }
            } else {
                unavailable
            }
        }
        .onChange(of: phase) { _, phase in
            if phase != .active { workspace.disconnect() }
        }
        .transaction { $0.animation = nil }
        .padding()
        .frame(maxWidth: .infinity)
        .navigationTitle(p.text("长期记忆", "Long-term memory"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) { SkiffSheetButton(.close) { dismiss() } }
        }
        .skiffSheetNavigation()
    }

    private var unavailable: some View {
        SkiffEmptyState(title: p.text("暂时无法读取记忆", "Memory is unavailable"), symbol: "lock")
    }
}

private struct MemoryReader: View {
    @EnvironmentObject private var p: Preferences
    let read: () async throws -> String
    @State private var text: String?
    @State private var failed = false
    @State private var request = UUID()

    var body: some View {
        VStack {
            if let text {
                if text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    SkiffEmptyState(title: p.text("还没有长期记忆", "No long-term memory yet"), symbol: "brain")
                } else {
                    ScrollView {
                        VStack(alignment: .leading, spacing: 12) {
                            Text(p.text("只读", "Read only")).font(.caption).foregroundStyle(SkiffTheme.muted)
                            Text(verbatim: text).privacySensitive()
                        }
                        .frame(maxWidth: 620, alignment: .leading)
                    }
                    .padding(.top, 12)
                }
            } else if failed {
                SkiffEmptyState(title: p.text("暂时无法读取记忆", "Couldn’t read memory"), symbol: "exclamationmark.circle") {
                    SkiffSecondaryButton(title: p.text("重试", "Retry")) { failed = false }
                }
            } else {
                ProgressView(p.text("正在读取记忆…", "Reading memory…"))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .task {
                        let ticket = UUID()
                        request = ticket
                        do {
                            let result = try await read()
                            if !Task.isCancelled, request == ticket { text = result }
                        } catch {
                            if !Task.isCancelled, request == ticket {
                                request = UUID()
                                text = nil
                                failed = true
                            }
                        }
                    }
            }
        }
        .onDisappear {
            request = UUID()
            text = nil
            failed = false
        }
    }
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

struct HostOrigin: View {
    @EnvironmentObject private var p: Preferences
    let hosts: HostWorkspace
    let id: String

    var body: some View {
        if let snapshot = hosts.current, let pai = snapshot.bots[id], let host = snapshot.nodes[pai.host_node_id] {
            HStack(spacing: 6) {
                PaiHostLabel(host: host.displayName, online: pai.host_online)
                if pai.host_online, !pai.online {
                    Text(p.text("暂不可用", "Unavailable")).font(.caption).foregroundStyle(SkiffTheme.muted)
                }
            }.lineLimit(1)
        } else {
            Text(p.text("正在确认设备状态…", "Checking device…")).font(.caption).foregroundStyle(SkiffTheme.muted)
        }
    }
}

struct HostInformation: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let hosts: HostWorkspace
    let id: String
    @State private var memory = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HostOrigin(hosts: hosts, id: id)
            if let snapshot = hosts.current, let pai = snapshot.bots[id], let node = snapshot.nodes[pai.host_node_id] {
                if node.capabilities?.memory_read == true {
                    Button { memory = true } label: {
                        Label(p.text("长期记忆", "Long-term memory"), systemImage: "brain")
                            .frame(minHeight: 44)
                    }.buttonStyle(.plain)
                }
                if let scope = hosts.configuration(id) {
                    HostChatPicker(scope: scope, node: node, pai: pai).id(scope)
                } else if let effective = pai.effective_chat, node.device_type == "cloud" {
                    Text(node.agents?.first(where: { $0.engine == effective.engine })?.name ?? effective.engine)
                        .font(.subheadline)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .sheet(isPresented: $memory) {
            NavigationStack { PaiMemorySheet(workspace: hosts, botID: id, fetch: state.readHostMemory) }
        }
    }
}

private struct HostChatPicker: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let scope: HostWorkspace.Configuration
    let node: HostDevice
    let pai: HostPai
    @State private var choice: HostChoice?
    @State private var saving = false

    private var saved: HostChoice? {
        pai.chat.map { HostChoice(engine: $0.engine, model: $0.model ?? "", thinking: $0.thinking ?? "") }
    }
    private var probe: AgentProbe? { node.chatProbes.first { $0.engine == choice?.engine } }
    private var models: [AgentModelCatalog.Model] { probe?.models ?? [] }
    private var levels: [String] { models.first { $0.id == choice?.model }?.levels ?? [] }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let effective = pai.effective_chat {
                Text(node.chatSummary(effective, chinese: p.chinese))
                    .font(.caption).foregroundStyle(SkiffTheme.muted)
            } else {
                Text(p.text("当前选择不可用", "Selection unavailable")).font(.caption)
            }
            Picker(p.text("智能体", "Agent"), selection: Binding(get: { choice?.engine ?? "" }, set: { value in
                choice = value.isEmpty ? nil : HostChoice(engine: value)
            })) {
                Text(p.text("跟随设备", "Device default")).tag("")
                if let choice, probe == nil { Text(p.text("不可用", "Unavailable")).tag(choice.engine).disabled(true) }
                ForEach(node.chatProbes, id: \.engine) { Text(node.chatAgentName($0.engine)).tag($0.engine) }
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
                    ForEach(models) { Text($0.hostTitle).tag($0.id) }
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
            if choice != saved {
                Button(p.text("保存", "Save")) {
                    let selection = choice
                    saving = true
                    Task {
                        defer { saving = false }
                        do { try await state.saveHostChoice(selection, scope: scope) }
                        catch {
                            guard state.hosts?.account == scope.owner else { return }
                            choice = saved
                            state.showLocalToast(zh: "无法更新模型，请重新选择。", en: "Couldn’t update the model. Select it again.",
                                                 resourceType: "bot", resourceID: scope.bot, error: true)
                        }
                    }
                }
                .disabled(choice?.valid(in: node) == false)
            }
        }
        .pickerStyle(.menu)
        .disabled(saving)
        .onChange(of: saved, initial: true) { _, value in choice = value }
    }
}
