import SwiftUI

extension AppState {
    func editableSession(_ id: String) -> Conversation? {
        guard signedIn, let account = workspace.account, !id.isEmpty, newChatDraft(for: id) == nil,
              let row = conversations.first(where: { $0.id == id }), row.deleting_at == nil,
              row.is_main == false, row.topic_status == "active",
              row.user_id == nil || row.user_id == account.user_id,
              attachmentShellByBot[row.botID] != id, !deletingBotIDs.contains(row.botID),
              workspace.bots.contains(where: { $0.id == row.botID && $0.deleting_at == nil }) else { return nil }
        return row
    }

    func editSessionTitle(_ id: String) {
        guard let row = editableSession(id), let account = workspace.account else { return }
        titleEdit = SessionTitleEdit(row, account: account, owner: draftGeneration)
    }
}

@MainActor @Observable
final class SessionTitleEdit: Identifiable {
    let id: String
    private let bot: String
    private let account: Account
    private let owner: UUID
    private let original: String
    private(set) var draft: String
    private(set) var before: String?
    private(set) var generation: Task<Void, Never>?
    private(set) var saving = false
    private(set) var denied = false
    private(set) var error: String?
    var composing = false

    init(_ row: Conversation, account: Account, owner: UUID) {
        id = row.id
        bot = row.botID
        self.account = account
        self.owner = owner
        original = row.title
        draft = row.title
    }

    var title: String { draft.trimmingCharacters(in: .whitespacesAndNewlines) }
    var count: Int { title.unicodeScalars.count }
    var canSubmit: Bool {
        !denied && !saving && !composing && generation == nil && (1...60).contains(count) &&
        title != original.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func current(in state: AppState) -> Conversation? {
        guard state.titleEdit === self, owner == state.draftGeneration,
              account.user_id == state.workspace.account?.user_id, account.subject == state.workspace.account?.subject,
              let row = state.editableSession(id), row.botID == bot else { return nil }
        return row
    }

    func conflict(in state: AppState) -> String? {
        guard let latest = current(in: state)?.title, latest != original else { return nil }
        return latest
    }

    func input(_ value: String) {
        guard !saving else { return }
        cancel()
        draft = String(value.map { $0.isNewline ? " " : $0 })
        if !denied { error = nil }
    }

    func cancel() {
        generation?.cancel()
        generation = nil
    }

    func undo() {
        guard let before, !saving, !composing else { return }
        input(before)
        self.before = nil
    }

    func generate(_ state: AppState) {
        guard generation == nil, !denied, !saving, !composing, current(in: state) != nil else { return }
        error = nil
        generation = Task {
            defer { if !Task.isCancelled { generation = nil } }
            guard !Task.isCancelled, current(in: state) != nil else { return }
            do {
                let candidate = try await state.endpoint.generateChatSessionTitle(state, id: id)
                guard !Task.isCancelled, current(in: state) != nil else { return }
                let clean = candidate.trimmingCharacters(in: .whitespacesAndNewlines)
                guard (1...60).contains(clean.unicodeScalars.count), !clean.contains(where: \.isNewline) else {
                    throw SkiffError.invalidResponse
                }
                before = draft
                draft = clean
            } catch {
                guard !Task.isCancelled, current(in: state) != nil else { return }
                self.error = failure(error, state.preferences)
            }
        }
    }

    func save(_ state: AppState, overriding: String? = nil) async {
        guard canSubmit, let row = current(in: state), row.title == (overriding ?? original), title != row.title else { return }
        saving = true
        error = nil
        defer { saving = false }
        do {
            let result = try await state.endpoint.updateChatSessionTitle(state, id: id, title: title)
            guard !Task.isCancelled, let latest = current(in: state) else { return }
            guard result.id == id, result.botID == bot, result.title == title,
                  result.user_id == nil || result.user_id == account.user_id else { throw SkiffError.invalidResponse }
            guard latest.title == title || latest.title == row.title else { return }
            if latest.title != title {
                if let stamp = result.updated_at, Conversation.parseDate(stamp) < Conversation.parseDate(latest.updated_at) {
                    throw SkiffError.invalidResponse
                }
                // A title-only receipt must never replace history, unread state or a concurrent turn.
                state.revision += 1
                if let i = state.conversations.firstIndex(where: { $0.id == id }) {
                    state.conversations[i].title = title
                }
                if let i = state.workspace.sessions.firstIndex(where: { $0.id == id }) {
                    state.workspace.sessions[i].title = title
                }
            }
            state.titleEdit = nil
        } catch {
            guard !Task.isCancelled, current(in: state) != nil else { return }
            self.error = failure(error, state.preferences)
        }
    }

    private func failure(_ error: Error, _ p: Preferences) -> String {
        switch error {
        case SkiffError.http(400, "INVALID_SESSION_TITLE"):
            return p.text("请输入 1 至 60 个字符的标题。", "Enter a title with 1 to 60 characters.")
        case SkiffError.http(403, let code):
            denied = true
            return code == "SESSION_ACCESS_DENIED"
                ? p.text("没有权限编辑这个会话。", "You don’t have permission to edit this chat.")
                : p.text("暂时无法编辑这个会话。", "This chat can’t be edited right now.")
        case SkiffError.http(422, "INSUFFICIENT_CONTEXT"):
            return p.text("对话内容还不够，可以先手动命名。", "Not enough conversation yet. Enter a title instead.")
        case SkiffError.http(409, "PAI_HOST_OFFLINE"):
            return p.text("派派所在的设备已离线，可以先手动命名。", "Your Pai’s device is offline. Enter a title instead.")
        case SkiffError.http(409, "HOST_MODEL_UNAVAILABLE"), SkiffError.http(409, "HOST_AGENT_UNAVAILABLE"):
            return p.text("派派暂时无法生成标题，可以先手动命名。", "Your Pai can’t generate a title right now. Enter a title instead.")
        case SkiffError.http(504, "HOST_TIMEOUT"):
            return p.text("生成超时，请重试或手动输入。", "Generation timed out. Try again or type a title.")
        case SkiffError.http(502, "TITLE_GENERATION_FAILED"):
            return p.text("暂时无法生成，稍后再试或手动输入。", "Couldn’t generate a title. Try again or type one.")
        case SkiffError.http(429, _):
            return p.text("请求过于频繁，请稍后重试。", "Too many requests. Try again later.")
        case SkiffError.expired, SkiffError.http(401, _):
            return p.text("请重新登录后再试。", "Sign in again and retry.")
        default:
            return saving ? p.text("保存失败，请重试。", "Couldn’t save. Try again.")
                          : p.text("生成失败，请重试或手动输入。", "Couldn’t generate a title. Try again or type one.")
        }
    }
}

struct SessionTitleAction: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let id: String
    enum Placement { case item, toolbar, header }
    var placement = Placement.item

    var body: some View {
        if state.editableSession(id) != nil {
            let edit = Button(p.text("编辑话题标题", "Edit topic title"), systemImage: "pencil") {
                state.editSessionTitle(id)
            }
            if placement == .item {
                edit
            } else {
                Menu { edit } label: {
                    let label = Label(p.text("更多", "More"), systemImage: "ellipsis").labelStyle(.iconOnly)
                    if placement == .header {
                        label.frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                    } else { label }
                }
                .accessibilityIdentifier("skiff-chat-more")
            }
        }
    }
}

struct SessionTitleEditor: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let edit: SessionTitleEdit

    private var feedback: String? {
        if edit.composing { return nil }
        if let error = edit.error { return error }
        if edit.count == 0 { return p.text("请输入标题", "Enter a title") }
        if edit.count > 60 { return p.text("标题不能超过 60 个字符", "Use 60 characters or fewer") }
        return nil
    }

    var body: some View {
        let latest = edit.conflict(in: state)
        ScrollView {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    TitleField(text: Binding(get: { edit.draft }, set: edit.input),
                               composing: Binding(get: { edit.composing }, set: { edit.composing = $0 }),
                               disabled: edit.saving, placeholder: p.text("输入话题标题", "Enter a topic title"))
                        .frame(minHeight: 48)
                    Text("\(edit.count)/60")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(edit.count > 60 ? SkiffTheme.danger : SkiffTheme.muted)
                        .fixedSize()
                }
                .padding(.horizontal, 12)
                .background(SkiffTheme.userBubble, in: RoundedRectangle(cornerRadius: 10))
                .overlay(RoundedRectangle(cornerRadius: 10).stroke(SkiffTheme.lineStrong, lineWidth: 1))
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 14) { controls }
                    VStack(alignment: .leading, spacing: 0) { controls }
                }
                .font(.subheadline)
                .foregroundStyle(SkiffTheme.muted)
                .disabled(edit.saving || edit.composing)
                if let feedback {
                    Text(feedback).font(.footnote).foregroundStyle(SkiffTheme.danger)
                }
                if let latest, !edit.saving {
                    Text(p.text("标题已在其他设备更改", "Title changed on another device")).font(.headline)
                    Text(latest).foregroundStyle(SkiffTheme.inkMuted)
                    Button {
                        Task { await edit.save(state, overriding: latest) }
                    } label: {
                        Text(p.text("覆盖并保存", "Overwrite and save")).frame(minHeight: 48).contentShape(Rectangle())
                    }
                    .disabled(!edit.canSubmit || latest == edit.title)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(16)
        }
        .navigationTitle(p.text("编辑话题标题", "Edit topic title"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { state.titleEdit = nil }
                    .disabled(edit.saving)
                    .accessibilityIdentifier("skiff-title-cancel")
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: edit.saving) {
                    Task { await edit.save(state) }
                }
                .disabled(!edit.canSubmit || latest != nil)
                .accessibilityIdentifier("skiff-title-save")
            }
        }
        .skiffSheetNavigation()
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(edit.saving)
        .onChange(of: edit.current(in: state) == nil, initial: true) { _, invalid in
            if invalid, state.titleEdit === edit { state.titleEdit = nil }
        }
        .onChange(of: edit.generation != nil) { _, busy in
            if busy { AccessibilityNotification.Announcement(p.text("正在生成…", "Generating…")).post() }
            else if edit.before != nil && edit.error == nil { AccessibilityNotification.Announcement(edit.draft).post() }
        }
        .onChange(of: feedback) { _, message in
            if let message { AccessibilityNotification.Announcement(message).post() }
        }
        .onDisappear { edit.cancel() }
    }

    @ViewBuilder private var controls: some View {
        if edit.generation != nil {
            HStack(spacing: 6) {
                SessionStatusRing(status: .running).accessibilityHidden(true)
                Text(p.text("正在生成…", "Generating…"))
            }
            Button(action: edit.cancel) {
                Text(p.text("取消生成", "Stop")).frame(minWidth: 48, minHeight: 48).contentShape(Rectangle())
            }
            .accessibilityIdentifier("skiff-title-stop")
        } else {
            Button { edit.generate(state) } label: {
                Label(edit.before == nil ? p.text("AI 生成标题", "Generate with AI") : p.text("重新生成", "Regenerate"),
                      systemImage: "sparkles")
                    .foregroundStyle(SkiffTheme.accentText)
                    .frame(minHeight: 48).contentShape(Rectangle())
            }
            .accessibilityIdentifier("skiff-title-generate")
            .disabled(edit.denied)
            if edit.before != nil {
                Button(action: edit.undo) {
                    Text(p.text("撤销生成", "Undo")).frame(minWidth: 48, minHeight: 48).contentShape(Rectangle())
                }
                .accessibilityIdentifier("skiff-title-undo")
            }
        }
    }
}

// UITextField exposes marked text and selection on iOS 17 as well as later releases.
struct TitleField: UIViewRepresentable {
    @Binding var text: String
    @Binding var composing: Bool
    let disabled: Bool
    let placeholder: String

    func makeUIView(context: Context) -> Field {
        let field = Field()
        field.font = .preferredFont(forTextStyle: .body)
        field.adjustsFontForContentSizeCategory = true
        field.accessibilityIdentifier = "skiff-title-field"
        field.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        field.setContentHuggingPriority(.defaultLow, for: .horizontal)
        field.addAction(UIAction { [weak field] _ in
            guard let field else { return }
            composing = field.markedTextRange != nil
            text = field.text ?? ""
        }, for: .editingChanged)
        return field
    }

    func updateUIView(_ field: Field, context: Context) {
        field.isEnabled = !disabled
        field.placeholder = placeholder
        field.accessibilityLabel = placeholder
        if field.markedTextRange == nil && field.text != text {
            field.text = text
        }
    }

    final class Field: UITextField {
        override func didMoveToWindow() {
            super.didMoveToWindow()
            guard window != nil else { return }
            DispatchQueue.main.async {
                if self.becomeFirstResponder() { self.selectAll(nil) }
            }
        }
    }
}
