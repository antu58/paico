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
