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

/// Scope the read to the current sign-in, Pai, host and ownership revision.
/// Disconnects remove the entire reader, including any plaintext in its state.
struct PaiMemorySheet<Scope: Hashable>: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    let pai: String
    let host: String
    let online: Bool
    let scope: Scope
    let read: () async throws -> String

    var body: some View {
        VStack(spacing: 8) {
            Text(pai).font(.headline).multilineTextAlignment(.center)
            PaiHostLabel(host: host, online: online)
            if !online {
                SkiffEmptyState(title: p.text("所在电脑离线，暂无法查看本机记忆。",
                                              "The host is offline. Its memory is unavailable."), symbol: "wifi.slash")
            } else if phase == .active {
                MemoryReader(read: read).id(scope)
            } else {
                Spacer()
            }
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
}

private struct MemoryReader: View {
    @EnvironmentObject private var p: Preferences
    let read: () async throws -> String
    @State private var text: String?
    @State private var failed = false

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
                        do {
                            let result = try await read()
                            if !Task.isCancelled { text = result }
                        } catch {
                            if !Task.isCancelled { failed = true }
                        }
                    }
            }
        }
        .onDisappear { text = nil }
    }
}
