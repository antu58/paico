import SwiftUI

// A phone has no execution engine. Upload staging ends with the transfer and
// personal downloads do not count as topic files. No host command is sent.
private let emptyFiles = "0 B"

private func mediaSize(_ bytes: Int) -> String {
    StorageMeter.size(Int64(bytes)).replacingOccurrences(of: "iB", with: "B")
}

struct StorageEntry: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState

    var body: some View {
        ProfileGroup {
            NavigationLink { StorageHome() } label: {
                HStack(spacing: 12) {
                    Image(systemName: "square.3.layers.3d").foregroundStyle(SkiffTheme.muted)
                    Text(p.text("存储与缓存", "Storage & Cache"))
                    StorageAmount(value: mediaSize(state.media.bytes))
                }
                .padding(.horizontal, 16).frame(minHeight: 54).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("storage-entry")
        }
    }
}

private struct StorageAmount: View {
    var value = emptyFiles

    var body: some View {
        Spacer(minLength: 4)
        Text(verbatim: value).font(.subheadline.monospacedDigit()).foregroundStyle(SkiffTheme.muted)
        Image(systemName: "chevron.right").font(.caption.bold()).foregroundStyle(SkiffTheme.weak)
    }
}

private struct CachePanel: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var files = false

    var body: some View {
        let amount = files ? 0 : state.media.bytes
        VStack(alignment: .leading, spacing: 10) {
            ProfileGroup {
                HStack(spacing: 8) {
                    VStack(alignment: .leading, spacing: 5) {
                        Text(files ? p.text("本机文件缓存", "Local file cache") : p.text("本机临时缓存", "Local temporary cache"))
                            .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                        Text(verbatim: mediaSize(amount)).font(.system(size: 28, weight: .semibold).monospacedDigit())
                    }
                    Spacer(minLength: 0)
                    Button(amount == 0 ? p.text("暂无缓存", "No cache") : p.text("清理临时缓存", "Clear cache")) {
                        do {
                            let freed = mediaSize(try state.media.clear(state.conversations))
                            state.showLocalToast(zh: "已释放 " + freed, en: "Freed " + freed,
                                                 resourceType: "account", resourceID: "storage")
                        } catch { state.error = error }
                    }
                    .buttonStyle(.borderedProminent).font(.subheadline.weight(.medium))
                    .frame(minHeight: 44).disabled(amount == 0).accessibilityIdentifier("storage-clear")
                }.padding(16)
            }
            Text(files ? p.text("保留聊天文字，不影响其他设备。", "Messages and other devices are unaffected.") :
                    p.text("小图、轻量 HTML 等浏览副本。清理不影响正常使用和其他设备。", "Small images and light HTML previews. Clearing them won’t affect normal use or other devices."))
                .font(.footnote).foregroundStyle(SkiffTheme.muted).fixedSize(horizontal: false, vertical: true)
        }
    }
}

private extension AppState {
    func storedTopics(_ bot: String) -> [Conversation] {
        let rows = conversations.filter {
            $0.botID == bot && $0.is_main == false && $0.topic_status != nil && $0.deleting_at == nil &&
            $0.connector_id == nil && $0.connector_kind == nil && $0.external_chat_id == nil &&
            ($0.user_id == nil || $0.user_id == workspace.account?.user_id)
        }
        return [mainSession(bot)].compactMap { $0 } + Conversation.ordered(rows, byPriority: false)
    }

    func loadStoredTopics(_ bot: String) async throws {
        guard mainSession(bot) == nil || conversations.contains(where: {
            $0.botID == bot && $0.is_main != true && $0.topic_status == nil && $0.connector_kind == nil && $0.connector_id == nil
        }) else { return }
        for archived in [false, true] {
            var offset = 0
            var seen = Set<String>()
            while true {
                try Task.checkCancellation()
                let page = try await fetchTopics(bot, archived: archived, offset: offset, limit: 100)
                if !page.has_more { break }
                let count = seen.count
                seen.formUnion(page.items.map(\.id))
                guard seen.count > count else { throw SkiffError.invalidResponse }
                offset += page.items.count
            }
        }
    }
}

private struct StorageHome: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState

    var body: some View {
        let bots = state.workspace.orderedMembers.filter { $0.deleting_at == nil && state.hosts?.baseline?.bots[$0.id]?.needsSetup != true }
        ScrollView {
            VStack(alignment: .leading, spacing: 28) {
                CachePanel()
                VStack(alignment: .leading, spacing: 12) {
                    HStack {
                        Text(p.text("聊天记录与文件", "Chats & files")).font(.headline)
                        Spacer()
                        Text(p.text("本机文件 ", "Local files ") + emptyFiles).font(.footnote).foregroundStyle(SkiffTheme.muted)
                    }
                    if bots.isEmpty {
                        Text(p.text("暂无派派", "No Pais")).foregroundStyle(SkiffTheme.muted)
                    }
                    ProfileGroup {
                        ForEach(bots) { bot in
                            if bot.id != bots.first?.id { ProfileSeparator(inset: 68) }
                            NavigationLink { StorageTopics(botID: bot.id) } label: {
                                HStack(spacing: 10) {
                                    MemberAvatar(bot: bot)
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(bot.displayName(chinese: p.chinese)).font(.body.weight(.medium)).lineLimit(2)
                                        Text(String(state.storedTopics(bot.id).count) + p.text(" 个话题", " topics"))
                                            .font(.footnote).foregroundStyle(SkiffTheme.muted)
                                    }
                                    StorageAmount()
                                }
                                .padding(.horizontal, 16).frame(minHeight: 68).contentShape(Rectangle())
                            }
                            .buttonStyle(.plain).accessibilityIdentifier("storage-pai-" + bot.id)
                        }
                    }
                }
            }
            .padding(16).frame(maxWidth: 680)
        }
        .navigationTitle(p.text("存储与缓存", "Storage & Cache")).navigationBarTitleDisplayMode(.inline)
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .recoveringRead(id: bots.map(\.id)) {
            do { for bot in bots { try await state.loadStoredTopics(bot.id) }; return true }
            catch { return false }
        }
    }
}

struct StorageTopics: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let botID: String

    var body: some View {
        let bot = state.workspace.bots.first { $0.id == botID && $0.deleting_at == nil }
        let rows = state.storedTopics(botID)
        ScrollView {
            if let bot {
                VStack(alignment: .leading, spacing: 24) {
                    HStack(spacing: 12) {
                        MemberAvatar(bot: bot, size: 54, variant: .circle)
                        VStack(alignment: .leading, spacing: 4) {
                            Text(bot.displayName(chinese: p.chinese)).font(.headline)
                            Text(p.text("本机文件 ", "Local files ") + emptyFiles).font(.footnote).foregroundStyle(SkiffTheme.muted)
                        }
                    }
                    ProfileGroup {
                        ForEach(rows) { row in
                            if row.id != rows.first?.id { ProfileSeparator(inset: 48) }
                            NavigationLink { StorageDetail(session: row.id) } label: {
                                HStack(spacing: 12) {
                                    Image(systemName: row.is_main == true ? "bubble.left" : "number")
                                        .frame(width: 20).foregroundStyle(SkiffTheme.muted)
                                    Text(row.displayTitle(chinese: p.chinese)).font(.callout).lineLimit(2).multilineTextAlignment(.leading)
                                    StorageAmount()
                                }
                                .padding(.horizontal, 16).frame(minHeight: 58).contentShape(Rectangle())
                            }
                            .buttonStyle(.plain).accessibilityIdentifier("storage-topic-" + row.id)
                        }
                    }
                }
                .padding(16).frame(maxWidth: 680)
            }
        }
        .navigationTitle(p.text("聊天记录与文件", "Chats & files")).navigationBarTitleDisplayMode(.inline)
        .toolbar(.visible, for: .navigationBar)
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .onChange(of: bot == nil) { _, missing in if missing { dismiss() } }
        .recoveringRead(id: botID) {
            do { try await state.loadStoredTopics(botID); return true } catch { return false }
        }
    }
}

private struct StorageDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let session: String

    var body: some View {
        let row = state.chatConversation(session)
        ScrollView {
            if let row {
                let history = row.hasHistory || !row.messages.isEmpty || row.history_pending == true && row.history_cleared_through != row.revision
                VStack(alignment: .leading, spacing: 28) {
                    Text(row.displayTitle(chinese: p.chinese)).font(.title3.weight(.semibold))
                    CachePanel(files: true)
                    ProfileGroup {
                        Button(role: .destructive) {
                            Task { await state.requestSessionCleanup(row) }
                        } label: {
                            HStack(spacing: 10) {
                                Image(systemName: "trash")
                                Text(history ? p.text("清空聊天记录", "Clear chat history") : p.text("暂无聊天记录", "No chat history"))
                                Spacer()
                                Text(p.text("所有设备", "All devices")).font(.footnote).foregroundStyle(SkiffTheme.muted)
                            }.frame(minHeight: 56).padding(.horizontal, 16).contentShape(Rectangle())
                        }
                        .disabled(!history || state.busy || state.networkAvailable == false)
                        .accessibilityIdentifier("storage-history")
                    }.padding(.top, 4)
                }.padding(16).frame(maxWidth: 680)
            }
        }
        .navigationTitle(p.text("话题详情", "Topic details")).navigationBarTitleDisplayMode(.inline)
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .onChange(of: row == nil) { _, missing in if missing { dismiss() } }
        .onDisappear { if state.sessionCleanup?.row.id == session { state.sessionCleanup = nil } }
    }
}
