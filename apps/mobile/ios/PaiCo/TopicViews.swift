import SwiftUI

extension Preferences {
    func topicError(_ error: Error) -> String {
        switch error {
        case SkiffError.http(409, "TOPIC_BUSY"):
            text("话题仍有任务在执行，请稍后再试。", "This topic is busy. Try again later.")
        case SkiffError.http(403, _), SkiffError.http(404, _):
            text("此话题暂时无法访问。", "This topic is unavailable.")
        case SkiffError.http(400, "INVALID_SESSION_TITLE"):
            text("请输入 1–60 个字符。", "Enter 1–60 characters.")
        default: text("暂时无法完成，请重试。", "Couldn't finish. Try again.")
        }
    }
}

private struct TopicTitleSheet: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State var title: String
    var creating = false
    var submit: (String) async throws -> Void
    @State private var composing = false
    @State private var busy = false
    @State private var error: String?

    var body: some View {
        let count = title.trimmingCharacters(in: .whitespacesAndNewlines).unicodeScalars.count
        ScrollView {
            VStack(alignment: .leading, spacing: 8) {
                HStack {
                    TitleField(text: $title, composing: $composing, disabled: busy, placeholder: p.text("话题标题", "Topic title"))
                        .frame(minHeight: 48)
                    Text("\(count)/60").font(.caption.monospacedDigit()).fixedSize()
                        .foregroundStyle(count > 60 ? SkiffTheme.danger : SkiffTheme.muted)
                }
                .padding(.horizontal, 12)
                .background(SkiffTheme.userBubble, in: RoundedRectangle(cornerRadius: 10))
                .overlay(RoundedRectangle(cornerRadius: 10).stroke(SkiffTheme.lineStrong))
                if !composing, count > 60 {
                    Text(p.text("标题不能超过 60 个字符", "Use 60 characters or fewer"))
                        .font(.footnote).foregroundStyle(SkiffTheme.danger)
                } else if let error {
                    Text(error).font(.footnote).foregroundStyle(SkiffTheme.danger)
                }
            }.padding(16)
        }
        .navigationTitle(creating ? p.text("新建话题", "New topic") : p.text("编辑话题标题", "Edit topic title"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }.disabled(busy)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(creating ? p.text("创建", "Create") : p.text("保存", "Save")), busy: busy) {
                    guard let clean = topicTitle(title), !busy else { return }
                    busy = true
                    Task {
                        defer { busy = false }
                        do { try await submit(clean); dismiss() }
                        catch { self.error = p.topicError(error) }
                    }
                }
                .disabled(busy || composing || topicTitle(title) == nil)
                .accessibilityIdentifier("skiff-topic-confirm")
            }
        }
        .interactiveDismissDisabled(busy)
        .skiffSheetNavigation()
        .presentationDetents([.medium, .large])
    }
}

struct TopicList: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let bot: String
    let selection: String?
    let choose: (String) -> Void
    let archived: Bool
    @State private var position: String?
    @State private var revealed = false
    @State private var creating = false
    @State private var ids: [String] = []
    @State private var offset = 0
    @State private var more = false
    @State private var request = UUID()
    @State private var loading = true
    @State private var action: String?
    @State private var error: String?
    @State private var created: String?

    private var sessions: some View {
        let main = archived ? nil : state.mainSession(bot)
        // A deep link may point beyond the loaded page. Keep just that selection
        // reachable without eagerly fetching every older page.
        let visible = ids + [selection].compactMap { $0 }.filter { !ids.contains($0) }
        let rows = visible.compactMap { state.chatConversation($0) }.filter {
            $0.botID == bot && $0.is_main == false && $0.topic_status == (archived ? "archived" : "active")
        }
        return ScrollView {
            LazyVStack(spacing: 0) {
                if let main {
                    sessionButton(main).padding(.horizontal, 10)
                        .background(selection == main.id ? SkiffTheme.selectionBg : Color.clear, in: RoundedRectangle(cornerRadius: 10))
                }
                ForEach(rows) { row in topicRow(row) }
                if loading && (ids.isEmpty || more) {
                    ProgressView().padding()
                } else if let error {
                    Text(error).font(.footnote).foregroundStyle(SkiffTheme.danger)
                    Button(p.text("重试", "Retry")) { Task { await load() } }
                } else if more {
                    Button(p.text("加载更多", "Load more")) { Task { await load(append: true) } }
                        .frame(minHeight: 44)
                } else if archived && rows.isEmpty {
                    Text(p.text("暂无已归档话题", "No archived topics"))
                        .font(.subheadline).foregroundStyle(SkiffTheme.muted).padding()
                }
                if !archived {
                    NavigationLink(value: ChatPanel.Page.archived) {
                        HStack {
                            Label(p.text("已归档", "Archived"), systemImage: "archivebox")
                            Spacer()
                            Image(systemName: "chevron.right").font(.footnote).accessibilityHidden(true)
                        }
                        .foregroundStyle(SkiffTheme.inkMuted)
                        .padding(.horizontal, 10)
                        .frame(minHeight: 48)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-session-archive")
                }
            }
            .scrollTargetLayout()
        }
        .contentMargins(.bottom, 8, for: .scrollContent)
        .scrollPosition(id: $position, anchor: .center)
        .onChange(of: rows.contains { $0.id == selection }, initial: true) { _, available in
            if available && !revealed { position = selection; revealed = true }
        }
    }

    var body: some View {
        Group {
            if archived {
                sessions
            } else {
                sessions
                    .toolbar {
                        if #available(iOS 26, *) {
                            ToolbarSpacer(.flexible, placement: .bottomBar)
                        } else {
                            ToolbarItem(placement: .bottomBar) { Spacer() }
                        }
                        ToolbarItem(placement: .bottomBar) {
                            Button(p.text("新建话题", "New topic"), systemImage: "plus.square") { creating = true }
                                .labelStyle(.iconOnly)
                                .tint(.primary)
                                .accessibilityIdentifier("skiff-new-topic")
                        }
                    }
                    .toolbarBackground(.hidden, for: .bottomBar)
            }
        }
        .recoveringRead(id: "\(bot)/\(archived)/\(state.topics.changes[bot, default: 0])") {
            await load()
            return error == nil
        }
        .sheet(isPresented: $creating, onDismiss: {
            guard let created else { return }
            self.created = nil
            choose(created)
        }) {
            TopicTitleSheet(title: "", creating: true) { title in
                let target = try await state.createTopic(bot, title: title)
                guard creating else { return }
                created = target
            }
        }
    }

    private func load(append: Bool = false) async {
        let token = UUID()
        request = token
        // A push restarts the read on return. Publish the full loaded range
        // together so a long list never collapses to its first page.
        let through = !append ? offset + (more ? 0 : 1) : 0
        var start = append ? offset : 0
        let filter = archived
        loading = true
        error = nil
        defer { if request == token { loading = false } }
        do {
            var next = append ? ids : []
            var seen = Set(next)
            var hasMore: Bool
            repeat {
                let limit = min(100, max(40, through - start))
                let page = try await state.fetchTopics(bot, archived: filter, offset: start, limit: limit)
                guard request == token && archived == filter && !Task.isCancelled else { return }
                for row in page.items where seen.insert(row.id).inserted { next.append(row.id) }
                start += page.items.count
                hasMore = page.has_more
            } while hasMore && start < through
            ids = next
            offset = start
            more = hasMore
        } catch is CancellationError {} catch {
            if request == token { self.error = p.topicError(error) }
        }
    }

    private func sessionButton(_ row: Conversation) -> some View {
        let selected = selection == row.id
        let status = SidebarSessionStatus.resolve(row, collaborations: state.workspace.collaborations)
        return Button { choose(row.id) } label: {
            SessionLabel(conversation: row, status: status, selected: selected)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityValue(status.accessibilityLabel(p))
        .accessibilityIdentifier("skiff-history-session-" + row.id)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func topicRow(_ row: Conversation) -> some View {
        let selected = selection == row.id
        return HStack(spacing: 0) {
            sessionButton(row)
                .contextMenu { actions(row) }
                .accessibilityActions { actions(row) }
            if action == row.id { ProgressView().frame(width: 44) }
            else {
                Menu { actions(row) } label: {
                    Image(systemName: "ellipsis").frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                }
                .foregroundStyle(SkiffTheme.muted)
                .accessibilityLabel(p.text("更多", "More"))
                .accessibilityIdentifier("skiff-topic-actions-" + row.id)
                .disabled(action != nil)
            }
        }
        .padding(.leading, 10)
        .background(selected ? SkiffTheme.selectionBg : Color.clear, in: RoundedRectangle(cornerRadius: 10))
        .overlay(alignment: .bottom) {
            if row.id != ids.last { SkiffHairlineDivider().padding(.leading, 10) }
        }
    }

    @ViewBuilder private func actions(_ row: Conversation) -> some View {
        if !row.archived { SessionTitleAction(id: row.id) }
        Button(row.archived ? p.text("重新激活", "Reactivate") : p.text("归档", "Archive"),
               systemImage: row.archived ? "arrow.uturn.backward" : "archivebox") {
            guard action == nil else { return }
            action = row.id
            Task {
                defer { action = nil }
                do { try await state.setArchived(row, !row.archived) }
                catch { self.error = p.topicError(error) }
            }
        }
        if row.unread {
            Button(p.text("标为已读", "Mark as read"), systemImage: "envelope.open") { Task { await state.markConversationRead(row.id) } }
                .disabled(state.busy)
        }
        if !row.archived {
            Button(p.text("删除话题", "Delete topic"), systemImage: "trash", role: .destructive) {
                Task { await state.requestSessionCleanup(row, deleting: true) }
            }
        }
        if state.canClearAttention(row) {
            Button(p.text("清除需要你", "Clear attention"), systemImage: "checkmark.circle") {
                Task { _ = await state.resetConversationState(row.id, needsYou: false) }
            }.disabled(state.busy)
        }
    }
}

struct ArchivedTopicBar: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let row: Conversation
    @State private var busy = false
    @State private var error: String?
    var body: some View {
        VStack {
            if let error { Text(error).font(.footnote).foregroundStyle(SkiffTheme.danger) }
            HStack {
                Text(p.text("已归档", "Archived")).foregroundStyle(SkiffTheme.muted)
                if busy { ProgressView() }
                else {
                    Button(p.text("重新激活", "Reactivate")) {
                        busy = true
                        Task {
                            defer { busy = false }
                            do { try await state.setArchived(row, false) }
                            catch { self.error = p.topicError(error) }
                        }
                    }.frame(minHeight: 44)
                }
            }
        }.padding(.bottom, 8)
    }
}

struct TopicCardView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let card: TopicCard
    let session: Conversation
    let choose: (String) -> Void
    @State private var editing = false
    @State private var error: String?
    @State private var loading = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            switch card {
            case .split(let split):
                if let id = split.session_id {
                    let title = state.chatConversation(id).flatMap { $0.botID == session.botID ? $0.title : nil } ?? split.title
                    link(p.text("已拆分为话题：" + title, "Topic created: " + title)) {
                        try await state.findTopic(id, bot: session.botID).id
                    }
                } else if split.status == "expired" {
                    Text(p.text("拆分建议已失效", "Topic suggestion expired"))
                        .font(.footnote).foregroundStyle(SkiffTheme.muted)
                } else if split.status == "declined" {
                    Label(p.text("已留在主会话", "Kept in Main"), systemImage: "checkmark")
                        .font(.footnote).foregroundStyle(SkiffTheme.muted)
                } else { proposal(split) }
            case .context(let context):
                VStack(alignment: .leading, spacing: 6) {
                    Text(p.text("来自主会话 · 背景摘要", "From Main · Context")).font(.caption).foregroundStyle(SkiffTheme.muted)
                    Text(context.context_summary).font(.subheadline)
                    link(p.text("回看原对话", "View original messages")) {
                        _ = try await state.fetchTopics(session.botID)
                        guard let main = state.mainSession(session.botID), main.id == context.source_session_id else { throw SkiffError.invalidResponse }
                        if main.visibleHistory.byID[context.proposal_id] == nil {
                            try await state.loadHistory(main.id, before: main.next_before_cursor ?? "", through: context.proposal_id)
                        }
                        guard state.chatConversation(main.id)?.visibleHistory.byID[context.proposal_id] != nil else { throw SkiffError.invalidResponse }
                        return main.id
                    }
                }
                .padding(14)
                .background(SkiffTheme.card, in: RoundedRectangle(cornerRadius: 16))
            case .message(let item):
                let source = state.workspace.bots.first { $0.id == item.source_bot_id }?.displayName(chinese: p.chinese)
                Text((source ?? p.text("其他派派", "Another Pai")) + " · " + (item.ask ? p.text("提问", "Question") : p.text("结论", "Conclusion")))
                    .font(.caption).foregroundStyle(SkiffTheme.muted)
                if let conclusion = item.conclusion, !conclusion.isEmpty { Text(conclusion).font(.subheadline) }
            }
            if let error { Text(error).font(.footnote).foregroundStyle(SkiffTheme.danger) }
        }.fixedSize(horizontal: false, vertical: true)
    }

    private func link(_ label: String, target: @escaping () async throws -> String) -> some View {
        Button {
            guard !loading else { return }
            loading = true
            error = nil
            let visit = state.chatVisit
            Task {
                defer { loading = false }
                do {
                    let id = try await target()
                    guard visit == state.chatVisit, state.activeConversation == session.id else { return }
                    if case .context(let context) = card {
                        state.searchMessageJump = .init(sessionID: id, messageID: context.proposal_id)
                    }
                    choose(id)
                } catch { self.error = p.topicError(error) }
            }
        } label: {
            HStack {
                Text(label).multilineTextAlignment(.leading)
                if loading { ProgressView() } else { Image(systemName: "arrow.right") }
            }.frame(minHeight: 44).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .font(.subheadline.weight(.medium))
        .foregroundStyle(SkiffTheme.accentText)
        .disabled(loading)
    }

    private func proposal(_ split: TopicSplit) -> some View {
        let id = split.proposal_id
        let title = state.topics.edits[id] ?? split.title
        let pending = state.topics.pending.contains(id)
        return VStack(alignment: .leading, spacing: 8) {
            Label(p.text("要拆成一个独立话题吗？", "Start a separate topic?"), systemImage: "arrow.triangle.branch")
                .font(.subheadline).foregroundStyle(SkiffTheme.muted)
            HStack(spacing: 4) {
                Text(title).font(.headline).foregroundStyle(SkiffTheme.ink)
                Button { editing = true } label: {
                    Image(systemName: "pencil").frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                }
                .accessibilityLabel(p.text("微调话题标题", "Edit topic title"))
                .foregroundStyle(SkiffTheme.muted)
            }
            Text(split.context_summary).font(.subheadline).foregroundStyle(SkiffTheme.inkMuted)
            if pending { ProgressView().frame(minHeight: 44) }
            else {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) { actions(id, title: title) }.fixedSize()
                    VStack(alignment: .leading, spacing: 6) { actions(id, title: title) }
                }
            }
        }
        .disabled(pending)
        .padding(15)
        .background(SkiffTheme.card, in: RoundedRectangle(cornerRadius: 16))
        .sheet(isPresented: $editing) {
            TopicTitleSheet(title: title) { state.topics.edits[id] = $0 }
        }
    }

    @ViewBuilder private func actions(_ id: String, title: String) -> some View {
        Button(p.text("拆为话题", "Create topic")) { decide(id, title: title) }
            .buttonStyle(SkiffPrimaryButtonStyle())
        Button(p.text("留在主会话", "Keep in Main")) { decide(id, title: nil) }
            .buttonStyle(SkiffSecondaryButtonStyle())
    }

    private func decide(_ id: String, title: String?) {
        error = nil
        let visit = state.chatVisit
        let index = state.topics
        Task {
            guard state.chatVisit == visit, state.topics === index else { return }
            do {
                if let target = try await state.resolveSplit(id, sessionID: session.id, title: title) { choose(target) }
            } catch { self.error = p.topicError(error) }
        }
    }
}
