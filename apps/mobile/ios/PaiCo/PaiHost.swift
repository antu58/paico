import SwiftUI

struct PaiHostLabel: View {
    @EnvironmentObject private var p: Preferences
    let online: Bool

    var body: some View {
        HStack(spacing: 5) {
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
               snapshot.nodes[pai.host_node_id] != nil {
                Text(pai.name).font(.headline).multilineTextAlignment(.center)
                PaiHostLabel(online: pai.host_online)
                if !pai.host_online {
                    SkiffEmptyState(title: p.text("工作电脑离线，暂时无法查看记忆", "The computer is offline. Memory is unavailable."),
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

struct PaiStatus: View {
    @EnvironmentObject private var p: Preferences
    let hosts: HostWorkspace
    let id: String

    var body: some View {
        if let pai = hosts.current?.bots[id] {
            HStack(spacing: 6) {
                PaiHostLabel(online: pai.host_online)
                if pai.host_online, !pai.online {
                    Text(p.text("暂不可用", "Unavailable")).font(.caption).foregroundStyle(SkiffTheme.muted)
                }
            }.lineLimit(1)
        } else {
            Text(p.text("确认中…", "Checking…")).font(.caption).foregroundStyle(SkiffTheme.muted)
        }
    }
}

struct HostInformation: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let hosts: HostWorkspace
    let id: String
    @State private var memory = false
    @State private var editor: HostWorkspace.Configuration?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let snapshot = hosts.current, let pai = snapshot.bots[id], let node = snapshot.nodes[pai.host_node_id] {
                HStack(spacing: 8) {
                    Text(p.text("工作电脑", "Computer")).layoutPriority(1)
                    Spacer(minLength: 0)
                    Text(node.displayName).foregroundStyle(SkiffTheme.muted)
                        .multilineTextAlignment(.trailing)
                    PaiStatus(hosts: hosts, id: id).fixedSize()
                }
                .font(.subheadline)
                if node.capabilities?.memory_read == true {
                    Button { memory = true } label: {
                        HStack {
                            Text(p.text("长期记忆", "Long-term memory"))
                            Spacer()
                            Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(SkiffTheme.weak)
                        }
                        .font(.subheadline)
                        .frame(minHeight: 44).contentShape(Rectangle())
                    }.buttonStyle(.plain)
                }
                let scope = hosts.configuration(id)
                let summary = pai.effective_chat.map { node.chatSummary($0, chinese: p.chinese) }
                if scope != nil || summary != nil {
                    Button { editor = scope } label: {
                        HStack(spacing: 8) {
                            Text(p.text("对话模型", "Chat model")).layoutPriority(1)
                            Spacer(minLength: 0)
                            Text(summary ?? p.text("当前选择不可用", "Selection unavailable"))
                                .foregroundStyle(SkiffTheme.muted).lineLimit(1)
                            if scope != nil {
                                Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(SkiffTheme.weak)
                            }
                        }
                        .font(.subheadline)
                        .frame(minHeight: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain).disabled(scope == nil)
                    .accessibilityIdentifier("host-chat-model")
                }
            } else {
                PaiStatus(hosts: hosts, id: id)
                if hosts.readFailed {
                    Button(p.text("重试", "Retry")) { Task { try? await state.refreshHosts() } }
                        .frame(minHeight: 44).disabled(hosts.checking)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .sheet(isPresented: $memory) {
            PaiMemorySheet(workspace: hosts, botID: id, fetch: state.readHostMemory)
        }
        .sheet(item: $editor) { scope in
            HostChatPicker(hosts: hosts, scope: scope)
        }
        .onChange(of: hosts.account) { _, _ in
            memory = false
            editor = nil
        }
    }
}

extension HostWorkspace.Configuration: Identifiable {
    var id: Self { self }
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
            if let current = hosts.configuration(scope.bot), current.owner == scope.owner,
               current.node == scope.node, current.epoch == scope.epoch, current.revision == scope.revision,
               let node = hosts.current?.nodes[current.node], let pai = hosts.current?.bots[current.bot] {
                form(node, pai, current)
            } else if hosts.checking {
                ProgressView()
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
        let saved = pai.chat.map { HostChoice(engine: $0.engine, model: $0.model ?? "", thinking: $0.thinking ?? "") }
        let probe = node.chatProbes.first { $0.engine == choice?.engine }
        let models = probe?.models ?? []
        let levels = models.first { $0.id == choice?.model }?.levels ?? []
        return Form {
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
                .disabled(!initialized || choice == saved || choice?.valid(in: node) == false)
            }
        }
    }
}
