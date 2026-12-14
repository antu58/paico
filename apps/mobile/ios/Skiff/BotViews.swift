import SwiftUI
import Combine
import PhotosUI
import UniformTypeIdentifiers

struct MemberCreateView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var onSaved: () -> Void
    @State private var description = ""
    @FocusState private var focused: Bool

    private var canCreate: Bool {
        !state.busy && !description.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    private func submit() {
        guard canCreate else { return }
        let value = description.trimmingCharacters(in: .whitespacesAndNewlines)
        focused = false
        onSaved()
        Task { await state.createMember(description: value) }
    }

    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(title: p.text("新建派派", "New Pai"), leading: {
                Button(p.text("取消", "Cancel"), action: onSaved)
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.muted)
                    .disabled(state.busy)
            }, trailing: {
                Button(p.text("创建", "Create")) {
                    submit()
                }
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(canCreate ? SkiffTheme.accentText : SkiffTheme.weak)
                .disabled(!canCreate)
            })

            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    ZStack(alignment: .topLeading) {
                        if description.isEmpty {
                            Text(p.text("描述你想创建什么样的派派，例如：帮我做全栈开发和排查线上部署",
                                        "Describe the Pai you want to create, e.g., full-stack development and deployment debugging"))
                                .font(.system(size: 14))
                                .foregroundStyle(SkiffTheme.weak)
                                .padding(.horizontal, 13)
                                .padding(.vertical, 14)
                                .allowsHitTesting(false)
                        }
                        TextEditor(text: $description)
                            .font(.system(size: 14))
                            .foregroundStyle(SkiffTheme.ink)
                            .scrollContentBackground(.hidden)
                            .padding(8)
                            .frame(minHeight: 130)
                            .focused($focused)
                            .accessibilityIdentifier("skiff-member-description")
                    }
                    .background(SkiffTheme.input, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .overlay {
                        RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .strokeBorder(focused ? SkiffTheme.lineStrong : SkiffTheme.line, lineWidth: 1)
                            .allowsHitTesting(false)
                    }

                    HStack(spacing: 10) {
                        Spacer()
                        SkiffSecondaryButton(title: p.text("取消", "Cancel"), compact: true, action: onSaved)
                            .disabled(state.busy)
                        SkiffPrimaryButton(title: state.busy ? p.text("创建中…", "Creating…") : p.text("创建", "Create"),
                                           busy: state.busy, compact: true) {
                            submit()
                        }
                        .disabled(!canCreate)
                    }
                }
                .padding(18)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .onAppear { focused = true }
    }
}

struct ChatEmptyGuide: View {
    @EnvironmentObject private var p: Preferences
    var bot: Bot? = nil
    var canCreate: Bool
    var create: () -> Void
    var body: some View {
        CenteredPanel {
            VStack(spacing: 16) {
                if let bot {
                    MemberAvatar(bot: bot, size: 64)
                        .accessibilityHidden(true)
                    Text(p.text("和 \(bot.displayName(chinese: p.chinese)) 开始对话",
                                "Start a conversation with \(bot.displayName(chinese: p.chinese))"))
                        .font(.system(size: 18, weight: .semibold))
                        .foregroundStyle(SkiffTheme.ink)
                } else {
                    Image(systemName: "bubble.left.and.bubble.right")
                        .font(.system(size: 38, weight: .light))
                        .foregroundStyle(SkiffTheme.muted)
                        .accessibilityHidden(true)
                    Text(p.text("开始一段新对话", "Start a conversation"))
                        .font(.system(size: 18, weight: .semibold))
                        .foregroundStyle(SkiffTheme.ink)
                }
                Text(p.text("告诉派派你想完成什么，开始协作。", "Tell your Pai what you'd like to accomplish."))
                    .font(.system(size: 13.5))
                    .foregroundStyle(SkiffTheme.muted)
                Button(action: create) {
                    Label(p.text("新建会话", "New chat"), systemImage: "square.and.pencil")
                }
                .buttonStyle(SkiffPrimaryButtonStyle())
                .disabled(!canCreate)
                .accessibilityIdentifier("skiff-empty-new-chat")
            }
            .frame(maxWidth: 360)
        }
        .background(SkiffTheme.canvas)
    }
}

struct ChatTimelineLayout: Equatable, Sendable {
    let viewportHeight: CGFloat
    let contentHeight: CGFloat
    let bottomY: CGFloat

    var distanceToBottom: CGFloat { max(0, bottomY - viewportHeight) }
    var isNearBottom: Bool { distanceToBottom <= 64 }
    var canScrollToBottom: Bool { contentHeight > viewportHeight + 1 && distanceToBottom > 1 }

    func sameSize(as other: Self) -> Bool {
        abs(contentHeight - other.contentHeight) < 0.5 && abs(viewportHeight - other.viewportHeight) < 0.5
    }
}

/// An IME resize or a growing reply changes layout, not the reader's scroll intent.
struct ChatTimelineFollow {
    private(set) var follows = true
    private(set) var layout: ChatTimelineLayout?
    private var interaction: Interaction = .idle

    private enum Interaction { case idle, dragging, legacyMomentum }

    var mayFollow: Bool { follows && interaction != .dragging }
    var shouldScroll: Bool { mayFollow && layout?.canScrollToBottom == true }

    mutating func update(_ newLayout: ChatTimelineLayout) -> Bool {
        guard newLayout.viewportHeight > 0 else { return false }
        let sizeChanged = layout.map { !newLayout.sameSize(as: $0) } ?? true
        let moved = layout.map { abs(newLayout.bottomY - $0.bottomY) >= 0.5 } ?? false
        layout = newLayout
        if interaction == .dragging || (interaction == .legacyMomentum && !sizeChanged && moved) {
            follows = newLayout.isNearBottom
        }
        return sizeChanged && shouldScroll
    }

    mutating func beginUserScroll() { interaction = .dragging }

    mutating func endUserScroll(legacyMomentum: Bool = false) {
        guard interaction == .dragging else { return }
        if let layout { follows = layout.isNearBottom }
        interaction = legacyMomentum ? .legacyMomentum : .idle
    }

    mutating func pause() {
        follows = false
        interaction = .idle
    }

    mutating func resume() {
        follows = true
        interaction = .idle
    }
}

@MainActor
private final class ChatBottomScroll {
    private var sessionID: String?
    private var follow = ChatTimelineFollow()
    private var task: Task<Void, Never>?

    func open(_ id: String, followLatest: Bool) {
        guard sessionID != id else { return }
        close()
        sessionID = id
        if !followLatest { follow.pause() }
    }

    func close(_ id: String? = nil) {
        guard id == nil || sessionID == id else { return }
        cancel()
        sessionID = nil
        follow = ChatTimelineFollow()
    }

    private func cancel() {
        task?.cancel()
        task = nil
    }

    func beginUserScroll(_ id: String) {
        guard sessionID == id else { return }
        cancel()
        follow.beginUserScroll()
    }

    func endUserScroll(_ id: String, legacyMomentum: Bool = false) {
        guard sessionID == id else { return }
        follow.endUserScroll(legacyMomentum: legacyMomentum)
    }

    func pause(_ id: String) {
        guard sessionID == id else { return }
        cancel()
        follow.pause()
    }

    func resume(_ id: String) {
        guard sessionID == id else { return }
        follow.resume()
    }

    func update(_ layout: ChatTimelineLayout, session id: String, scroll: @escaping () -> Void) {
        guard sessionID == id, follow.update(layout) else { return }
        request(id, scroll: scroll)
    }

    func request(_ id: String, after delay: Duration = .milliseconds(100), replacing: Bool = false,
                 scroll: @escaping () -> Void) {
        guard sessionID == id else { return }
        if replacing { cancel() }
        // Coalesce updates in the same window, but never restart the timer for
        // each token. A continuous stream must still advance the viewport.
        guard task == nil, replacing ? follow.mayFollow : follow.shouldScroll else { return }
        task = Task { [weak self] in
            do { try await Task.sleep(for: delay) } catch { return }
            guard let self, self.sessionID == id, !Task.isCancelled else { return }
            self.task = nil
            guard self.follow.shouldScroll else { return }
            scroll()
        }
    }
}

private struct ChatTimelineInteraction: ViewModifier {
    let begin: () -> Void
    let end: (Bool) -> Void
    @GestureState private var legacyDragging = false

    func body(content: Content) -> some View {
        if #available(iOS 18.0, *) {
            content.onScrollPhaseChange { _, phase in
                switch phase {
                case .interacting, .decelerating: begin()
                default: end(false)
                }
            }
        } else {
            content
                .simultaneousGesture(DragGesture(minimumDistance: 8)
                    .updating($legacyDragging) { _, dragging, _ in dragging = true })
                .onChange(of: legacyDragging) { _, dragging in
                    if dragging { begin() } else { end(true) }
                }
        }
    }
}

struct BotChat: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @Environment(\.dismiss) private var dismiss
    var bot: Bot
    var requestedSession: String?
    var startNewSession = false
    var showsConversationToolbar = true
    var showsBackButton = false
    @State private var selected: String?
    @State private var detailsSheet = false
    @State private var closingChannel: Conversation?
    @State private var showingRunningConversations = false
    @State private var showingAttention = false
    @State private var highlightedMessage: String?
    @State private var searchHighlight: SearchMessageJump?
    @State private var showPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var importing = false
    @State private var camera = false
    @State private var preparing = false
    @State private var pickerScope: AppState.UploadSelection?
    @State private var visible = false
    @State private var activationOwner = UUID()
    @State private var hasAppeared = false
    @State private var bottomScroll = ChatBottomScroll()
    @State private var scrollRequest = 0
    @FocusState private var composerFocused: Bool
    @State private var compactComposer = false

    var current: Conversation? { state.chatConversation(selected) }
    var sessions: [Conversation] { state.conversations(for: bot.id) }
    var drafts: [AppState.PendingAttachment] { state.drafts(for: selected) }
    static func showsComposer(for conversation: Conversation?) -> Bool { conversation != nil && conversation?.closed_at == nil }
    private var draft: Binding<String> {
        let sessionID = selected
        return Binding(get: { state.draftText(for: sessionID) },
                       set: { value in if let sessionID { state.setDraftText(value, sessionID: sessionID) } })
    }
    var canSend: Bool {
        guard current != nil else { return false }
        return !preparing && state.newChatDraft(for: selected)?.submitting != true &&
        !drafts.contains { $0.pending || $0.attachment?.deleting == true } &&
        (!draft.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !drafts.isEmpty)
    }
    private var headerTitle: String {
        [bot.displayName(chinese: p.chinese), current?.channelLabel(p)].compactMap { $0 }.joined(separator: " · ")
    }

    var body: some View {
        VStack(spacing: 0) {
            if showsConversationToolbar {
                SkiffTopBar(leading: {
                    if showsBackButton {
                        SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back"), hitSize: 44) { dismiss() }
                            .accessibilityIdentifier("skiff-nav-back")
                    }
                    Text(headerTitle)
                        .font(.headline)
                        .foregroundStyle(SkiffTheme.ink)
                        .lineLimit(1)
                        .accessibilityIdentifier("skiff-chat-title")
                        .accessibilityAddTraits(.isHeader)
                }, trailing: {
                    HStack(spacing: 2) {
                        if let current, state.isPendingNewChat(current.id) {
                            SkiffIconButton(symbol: "xmark", label: p.text("关闭草稿", "Close draft"), size: 14, hitSize: 44) {
                                if state.newChatDraft(for: current.id) != nil { state.discardNewChat(current.id) }
                                else { _ = state.collapseConversation(current.id) }
                                choose(nil)
                            }
                        } else if let current, current.connector_kind != nil, current.closed_at == nil {
                            SkiffIconButton(symbol: "archivebox", label: p.text("关闭会话", "Close conversation"), size: 15, hitSize: 44) {
                                if current.requiresCloseConfirmation { closingChannel = current }
                                else { close(current) }
                            }
                            .accessibilityIdentifier("skiff-close-connector-session")
                        }
                        SkiffIconButton(symbol: "square.and.pencil", label: p.text("新建会话", "New conversation"), size: 15, hitSize: 44, action: createConversation)
                            .disabled(state.busy || preparing)
                            .accessibilityIdentifier("skiff-chat-new-conversation")
                        SkiffIconButton(symbol: "info.circle", label: p.text("派派详情", "Pai Details"), size: 16, hitSize: 44) {
                            detailsSheet = true
                        }
                        .accessibilityIdentifier("skiff-chat-member-details")
                    }
                })
            }

            if let current {
                if !current.realMessages.isEmpty || current.foregroundBusy || state.liveChatStreams.message(for: current.id) != nil {
                    messageList(current).id(current.id)
                } else {
                    CenteredPanel {
                        VStack(spacing: 14) {
                            MemberAvatar(bot: bot, size: 56)
                            Text(p.text("开始一段新对话", "Start a conversation"))
                                .font(.headline)
                                .foregroundStyle(SkiffTheme.ink)
                        }
                    }
                }
            } else {
                ChatEmptyGuide(bot: bot, canCreate: !state.busy && !preparing, create: createConversation)
            }
            if Self.showsComposer(for: current) {
                if let uploadError = state.fileUploadError(selected) {
                    Text(uploadError)
                        .font(.system(size: 12)).foregroundStyle(SkiffTheme.danger)
                        .frame(maxWidth: 720, alignment: .leading).padding(.horizontal, 16)
                        .accessibilityIdentifier("skiff-chat-file-upload-error")
                }
                if !drafts.isEmpty { draftBar }
                composer
                    .task(id: state.draftFocusRequest?.targetDraftID == selected ? state.draftFocusRequest?.token : nil) {
                        guard let request = state.draftFocusRequest, request.targetDraftID == selected else { return }
                        // Wait for the selected draft composer to enter the focus tree.
                        await Task.yield()
                        guard !Task.isCancelled, visible, state.consumeDraftFocus(request, selected: selected) else { return }
                        composerFocused = true
                    }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
        .alert(p.text("关闭会话？", "Close conversation?"), isPresented: Binding(get: { closingChannel != nil }, set: { if !$0 { closingChannel = nil } }), presenting: closingChannel) { conversation in
            Button(p.text("关闭", "Close")) { close(conversation) }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { Text(state.closeConfirmationMessage($0)) }
        .navigationDestination(isPresented: $detailsSheet) {
            VStack(spacing: 0) {
                SkiffTopBar(leading: {
                    SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back"), hitSize: 44) { detailsSheet = false }
                        .accessibilityIdentifier("skiff-nav-back")
                }, center: {
                    Text(bot.displayName(chinese: p.chinese))
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundStyle(SkiffTheme.ink)
                        .lineLimit(1)
                })
                BotPanel(bot: bot, selectedSession: selected, choose: { id in
                    choose(id); detailsSheet = false
                }, requestDeletion: { member in
                    detailsSheet = false
                    state.memberDeletionRequest = member
                })
            }
            .background(SkiffTheme.canvas.ignoresSafeArea())
            .toolbar(.hidden, for: .navigationBar)
            .skiffNavigationChrome()
        }
        .photosPicker(isPresented: $showPhotos, selection: $photos, maxSelectionCount: max(1, 5 - drafts.filter { $0.deviceFile == nil }.count), matching: .images)
        .onChange(of: photos) { _, items in
            guard !items.isEmpty, let picked = pickerScope else { return }
            pickerScope = nil
            Task {
                preparing = true
                defer { preparing = false; photos = [] }
                do {
                    var files: [AppState.UploadInput] = []
                    for (index, item) in items.enumerated() {
                        guard let data = try await item.loadTransferable(type: Data.self) else { throw SkiffError.invalidInput }
                        let type = item.supportedContentTypes.first ?? .jpeg
                        let mime = type.preferredMIMEType ?? "image/jpeg"
                        if ["image/png", "image/jpeg", "image/webp", "image/gif"].contains(mime) {
                            files.append(.init(bytes: data, filename: "Image-\(index + 1)." + (type.preferredFilenameExtension ?? "jpg"), mime: mime))
                        } else {
                            guard data.count <= 20 * 1024 * 1024, let jpeg = UIImage(data: data)?.jpegData(compressionQuality: 0.9) else { throw SkiffError.http(413, "ATTACHMENT_TOO_LARGE") }
                            files.append(.init(bytes: jpeg, filename: "Image-\(index + 1).jpg", mime: "image/jpeg"))
                        }
                    }
                    await add(files, picked: picked)
                } catch { state.showUploadError(p.message(error), picked: picked) }
            }
        }
        .fileImporter(isPresented: $importing, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard let picked = pickerScope else { return }
            pickerScope = nil
            Task {
                preparing = true; defer { preparing = false }
                do { await state.uploadPickedFiles(try result.get(), picked: picked) }
                catch { state.showUploadError(p.message(error), picked: picked) }
            }
        }
        .fullScreenCover(isPresented: $camera) {
            CameraCapture { image in
                camera = false
                if let picked = pickerScope, let data = image?.jpegData(compressionQuality: 0.9) {
                    Task { await add([.init(bytes: data, filename: "Camera.jpg", mime: "image/jpeg")], picked: picked) }
                }
                pickerScope = nil
            }
        }
        .onDrop(of: [.image, .fileURL], isTargeted: nil) { providers in
            guard current != nil else { return false }
            addProviders(providers); return true
        }
        .onAppear {
            visible = true
            if hasAppeared {
                choose(selected)
            } else {
                hasAppeared = true
                let destination = Destination(id: bot.id, conversation: requestedSession, startNewSession: startNewSession)
                if destination.startNewSession { choose(state.newChat(bot.id)) }
                else { choose(destination.resolvingDraft(in: state)?.initialSession(in: state.sidebarConversations(for: bot.id))) }
            }
        }
        .onDisappear {
            visible = false
            if let selected {
                let preserve = camera || showPhotos || importing || detailsSheet
                if !preserve { state.invalidateUpload(sessionID: selected) }
                state.cancelDraftFocus(for: selected)
                state.leaveConversation(selected, owner: activationOwner, preserveComposer: preserve)
            }
        }
        .onChange(of: current != nil) { _, exists in
            if showsConversationToolbar, selected != nil, !exists { choose(nil) }
        }
        .onChange(of: phase) { _, phase in
            if let selected {
                if phase == .active && visible { activateIfVisible(selected) }
                else { state.leaveConversation(selected, owner: activationOwner, preserveComposer: true) }
            }
        }
    }

    private func close(_ conversation: Conversation) {
        Task { if await state.closeConnectorConversation(conversation), selected == conversation.id { choose(nil) } }
    }
    private func choose(_ id: String?) {
        if selected != id {
            highlightedMessage = nil
            searchHighlight = nil
            if let old = selected {
                state.invalidateUpload(sessionID: old)
                state.cancelDraftFocus(for: old)
                state.leaveConversation(old, owner: activationOwner)
            }
        }
        selected = id
        if let id { state.revealConversation(id) }
        if let id, visible && phase == .active { activateIfVisible(id) }
    }
    private func createConversation() {
        if let id = state.newChat(bot.id, focus: true) { choose(id) }
    }
    private func activateIfVisible(_ id: String) {
        Task {
            guard visible, selected == id, phase == .active else { return }
            await state.activateConversation(id, owner: activationOwner)
        }
    }
    private func add(_ files: [AppState.UploadInput], picked: AppState.UploadSelection) async {
        await state.uploadAttachments(files, botID: picked.botID, sessionID: picked.sessionID, picked: picked)
    }
    private func addProviders(_ providers: [NSItemProvider]) {
        guard let picked = state.captureUpload(botID: bot.id, sessionID: selected), !preparing else { return }
        Task {
            preparing = true; defer { preparing = false }
            do {
                var urls: [URL] = [], files: [AppState.UploadInput] = []
                for provider in providers.prefix(16) {
                    if provider.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) {
                        let url: URL = try await withCheckedThrowingContinuation { continuation in
                            _ = provider.loadObject(ofClass: URL.self) { url, error in
                                if let url { continuation.resume(returning: url) }
                                else { continuation.resume(throwing: error ?? SkiffError.invalidInput) }
                            }
                        }
                        if url.isFileURL { urls.append(url) }
                    } else if let type = provider.registeredContentTypes.first(where: { $0.conforms(to: .image) }) {
                        let data: Data = try await withCheckedThrowingContinuation { continuation in
                            provider.loadDataRepresentation(forTypeIdentifier: type.identifier) { data, error in
                                if let data { continuation.resume(returning: data) }
                                else { continuation.resume(throwing: error ?? SkiffError.invalidInput) }
                            }
                        }
                        let mime = type.preferredMIMEType ?? ""
                        if ["image/png", "image/jpeg", "image/webp", "image/gif"].contains(mime) {
                            files.append(.init(bytes: data, filename: (provider.suggestedName ?? "Image") + "." +
                                               (type.preferredFilenameExtension ?? "png"), mime: mime))
                        } else if let jpeg = UIImage(data: data)?.jpegData(compressionQuality: 0.9) {
                            files.append(.init(bytes: jpeg, filename: "Image.jpg", mime: "image/jpeg"))
                        }
                    }
                }
                await state.uploadPickedFiles(urls, picked: picked)
                await add(files, picked: picked)
            } catch { state.showUploadError(p.message(error), picked: picked) }
        }
    }

    private func messageList(_ session: Conversation) -> some View {
        let live = state.liveChatStreams.message(for: session.id)
        let messages = session.messagesWithLiveReply(live)
        let mood = state.softAvatarState(for: session)
        let jump = state.searchMessageJump
        let jumpReady = jump?.sessionID == session.id && messages.contains(where: { $0.id == jump?.messageID })
        return ScrollViewReader { proxy in
            let scroll = {
                guard selected == session.id, state.searchMessageJump?.sessionID != session.id,
                      searchHighlight?.sessionID != session.id, highlightedMessage == nil else { return }
                var transaction = Transaction(animation: nil)
                transaction.disablesAnimations = true
                withTransaction(transaction) { proxy.scrollTo("chat-bottom", anchor: .bottom) }
            }
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    ForEach(messages) { message in
                        if message.system {
                            HStack(spacing: 10) {
                                Rectangle().fill(SkiffTheme.line).frame(height: 1)
                                Text(message.content)
                                    .font(.system(size: 12))
                                    .foregroundStyle(SkiffTheme.muted)
                                    .multilineTextAlignment(.center)
                                    .lineLimit(2)
                                    .layoutPriority(1)
                                Rectangle().fill(SkiffTheme.line).frame(height: 1)
                            }
                            .accessibilityElement(children: .combine)
                            .accessibilityIdentifier("skiff-system-message")
                            .id(message.id)
                        } else {
                            let workerOnly = message.isWorkerOnly
                            HStack(alignment: .top, spacing: 10) {
                                if message.user { Spacer(minLength: 28) }
                                else if workerOnly { Color.clear.frame(width: 28, height: 1).accessibilityHidden(true) }
                                else { MemberAvatar(bot: bot, size: 28) }
                                VStack(alignment: .leading, spacing: workerOnly ? 5 : 7) {
                                    if !workerOnly {
                                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                                            if let source = message.source?.label(p) {
                                                Text(source)
                                                    .font(.footnote.weight(.medium))
                                                    .foregroundStyle(SkiffTheme.muted)
                                                    .accessibilityIdentifier("skiff-message-source-" + message.id)
                                            } else {
                                                Text(message.user ? p.text("你", "You") : bot.displayName(chinese: p.chinese))
                                                    .font(.footnote.weight(.medium))
                                                    .foregroundStyle(SkiffTheme.muted)
                                            }
                                            if message.user && message.status == "queued" {
                                                Label(p.text("排队中", "Queued"), systemImage: "clock")
                                                    .font(.caption)
                                                    .fixedSize()
                                                    .foregroundStyle(SkiffTheme.muted)
                                                    .accessibilityIdentifier("skiff-queued-" + message.id)
                                            } else if message.interrupted == true {
                                                Label(p.text("已停止", "Stopped"), systemImage: "stop.circle")
                                                    .font(.caption)
                                                    .foregroundStyle(SkiffTheme.muted)
                                                    .accessibilityIdentifier("skiff-stopped-" + message.id)
                                            }
                                        }
                                        .padding(.top, message.user ? 0 : 4)
                                    }
                                    if !message.isApproval && !message.content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                                        MarkdownText(content: message.content)
                                            .font(.callout)
                                            .foregroundStyle(SkiffTheme.ink)
                                    }
                                    ForEach(message.attachments ?? []) { AttachmentRow(attachment: $0) }
                                    ForEach(message.local_files ?? []) { DeviceFileChip(file: $0) }
                                    if let embedded = message.question_card?.collaboration {
                                        CollaborationCard(collaboration: state.workspace.collaborations.first { $0.id == embedded.id } ?? embedded)
                                    } else if message.isApproval, let card = message.question_card {
                                        ApprovalCard(sessionID: session.id, message: message, card: card)
                                    } else if let action = message.workspaceAction, let card = message.question_card {
                                        WorkspaceActionCard(
                                            sessionID: session.id,
                                            messageID: message.id,
                                            card: card,
                                            action: action,
                                            status: message.settledCardStatus,
                                            disabled: state.busy || session.foregroundBusy
                                        )
                                    } else if let decision = message.workerDecision {
                                        WorkerDecisionCard(sessionID: session.id, messageID: message.id, decision: decision, status: message.settledCardStatus)
                                    } else if message.item_id == nil && (message.question_card != nil || message.execution_route != nil) {
                                        if session.pendingStandardCards.contains(where: { $0.id == message.id }) {
                                            if message.execution_route == nil, let card = message.question_card {
                                                SessionQuestionView(sessionID: session.id, card: card, disabled: state.busy, messageID: message.id)
                                            }
                                            if let route = message.execution_route {
                                                ExecutionRouteView(sessionID: session.id, route: route, disabled: state.busy, messageID: message.id)
                                            }
                                        } else {
                                            Label(p.status(message.card_status ?? "expired"),
                                                  systemImage: message.card_status == "confirmed" ? "checkmark.circle" : message.card_status == "canceled" ? "xmark.circle" : "clock")
                                                .font(.system(size: 12))
                                                .foregroundStyle(SkiffTheme.muted)
                                        }
                                    }
                                    ForEach(message.linkedWorkers(in: session, workspaceWorkers: state.workspace.workers)) { worker in
                                        SessionWorkerCard(worker: worker)
                                    }
                                    if message.user && message.status == "failed" {
                                        FailedMessageActions(sessionID: session.id, message: message, disabled: session.foregroundBusy)
                                    } else if message.allowsQueuedActions {
                                        MessageActions {
                                            Button {
                                                Task {
                                                    await state.interruptQueuedMessage(sessionID: session.id, messageID: message.id)
                                                    if selected == session.id { revealLatestReply() }
                                                }
                                            } label: {
                                                HStack(spacing: 5) {
                                                    Image(systemName: "bolt").imageScale(.small)
                                                    Text(p.text("立即发送", "Send now"))
                                                }
                                            }
                                            .buttonStyle(MessageActionStyle(.accent))
                                            .accessibilityIdentifier("skiff-queue-interrupt-" + message.id)

                                            Button {
                                                Task { await state.cancelQueuedMessage(sessionID: session.id, messageID: message.id) }
                                            } label: {
                                                Text(p.text("取消", "Cancel"))
                                            }
                                            .buttonStyle(MessageActionStyle(.secondary))
                                            .accessibilityIdentifier("skiff-queue-cancel-" + message.id)
                                        }
                                        .disabled(state.queueActions.contains(message.id))
                                    }
                                    if message.settledCardStatus == nil, let id = message.item_id, let item = state.workspace.items.first(where: { $0.id == id }), ["needs-you", "blocked"].contains(item.status) {
                                        PendingItemCard(item: item, messageID: message.id)
                                    }
                                }
                                .padding(.horizontal, message.user ? 14 : 0)
                                .padding(.top, message.user ? 11 : 0)
                                .padding(.bottom, message.user ? (message.allowsQueuedActions ? 6 : 11) : 0)
                                .background(message.user ? SkiffTheme.userBubble : Color.clear,
                                            in: RoundedRectangle(cornerRadius: 15, style: .continuous))
                                .overlay {
                                    if message.user {
                                        RoundedRectangle(cornerRadius: 15, style: .continuous)
                                            .strokeBorder(SkiffTheme.line, lineWidth: 1)
                                            .allowsHitTesting(false)
                                    }
                                }
                                .overlay {
                                    if searchHighlight?.messageID == message.id {
                                        RoundedRectangle(cornerRadius: 15, style: .continuous)
                                            .strokeBorder(SkiffTheme.accent, lineWidth: 1.5)
                                            .padding(message.user ? 0 : -4)
                                            .allowsHitTesting(false)
                                    }
                                }
                                .modifier(MessageTimestamp(message: message))
                                .frame(maxWidth: message.user ? 560 : nil, alignment: .trailing)
                                if !message.user { Spacer(minLength: 0) }
                            }
                            .background(highlightedMessage == message.id ? SkiffTheme.danger.opacity(0.12) : Color.clear,
                                        in: RoundedRectangle(cornerRadius: 8))
                            .accessibilityElement(children: .contain)
                            .accessibilityIdentifier("skiff-chat-message-" + message.id)
                            .id(message.id)
                        }
                    }
                    if (session.foregroundBusy && (live == nil || live?.turn_id != session.active_turn_id)) ||
                        (!showsConversationToolbar && mood == .listening && !session.needs_you && state.sendingConversationIDs.contains(session.id)) {
                        HStack(alignment: .top, spacing: 10) {
                            MemberAvatar(bot: bot, size: 28)
                            VStack(alignment: .leading, spacing: 6) {
                                Text(bot.displayName(chinese: p.chinese))
                                    .font(.footnote.weight(.medium))
                                    .foregroundStyle(SkiffTheme.muted)
                                ChatThinkingLabel(title: p.text("正在思考", "Thinking"))
                            }
                            Spacer(minLength: 0)
                        }
                    }
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 20)
                .frame(maxWidth: 772, alignment: .leading)
                .frame(maxWidth: .infinity)
                .overlay(alignment: .bottom) {
                    Color.clear.frame(height: 1).id("chat-bottom")
                }
                .onGeometryChange(for: ChatTimelineLayout.self) { geometry in
                    ChatTimelineLayout(viewportHeight: geometry.bounds(of: .scrollView)?.height ?? 0,
                                       contentHeight: geometry.size.height,
                                       bottomY: geometry.frame(in: .scrollView).maxY)
                } action: { layout in
                    guard selected == session.id else { return }
                    bottomScroll.open(session.id, followLatest: state.searchMessageJump?.sessionID != session.id)
                    bottomScroll.update(layout, session: session.id, scroll: scroll)
                }
            }
            .modifier(ChatTimelineInteraction(begin: { bottomScroll.beginUserScroll(session.id) },
                                              end: { bottomScroll.endUserScroll(session.id, legacyMomentum: $0) }))
            .scrollDismissesKeyboard(.interactively)
            .accessibilityIdentifier("skiff-chat-message-list")
            .onDisappear { bottomScroll.close(session.id) }
            .task(id: jumpReady ? jump : nil) {
                guard jumpReady, selected == session.id, let jump else { return }
                bottomScroll.open(session.id, followLatest: false)
                bottomScroll.pause(session.id)
                do { try await Task.sleep(for: .milliseconds(100)) } catch { return }
                guard state.searchMessageJump == jump, selected == session.id else { return }
                withAnimation(.easeInOut(duration: 0.25)) {
                    searchHighlight = jump
                    proxy.scrollTo(jump.messageID, anchor: .center)
                }
                state.searchMessageJump = nil
            }
            .task(id: searchHighlight) {
                guard searchHighlight != nil else { return }
                do { try await Task.sleep(for: .seconds(1.8)) } catch { return }
                withAnimation(.easeOut(duration: 0.2)) { searchHighlight = nil }
            }
            .onChange(of: scrollRequest) { _, _ in
                bottomScroll.resume(session.id)
                bottomScroll.request(session.id, scroll: scroll)
            }
            .onChange(of: highlightedMessage) { _, id in
                if let id {
                    bottomScroll.pause(session.id)
                    withAnimation { proxy.scrollTo(id, anchor: .center) }
                }
            }
            .task(id: highlightedMessage) {
                guard highlightedMessage != nil else { return }
                try? await Task.sleep(for: .seconds(1.6))
                if !Task.isCancelled { highlightedMessage = nil }
            }
            .onChange(of: composerFocused) { _, focused in
                if focused {
                    // Let the keyboard's first layout transaction finish;
                    // any subsequent viewport resize uses the same scheduler.
                    bottomScroll.request(session.id, after: .milliseconds(250), replacing: true, scroll: scroll)
                }
            }
        }
    }

    private var draftBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(drafts) { slot in
                    HStack(spacing: 8) {
                        if let file = slot.deviceFile {
                            DeviceFileChip(file: file, embedded: true)
                        } else {
                            if slot.attachment?.deleting == true {
                                Image(systemName: "trash").foregroundStyle(SkiffTheme.muted)
                            } else if let attachment = slot.attachment, attachment.isImage {
                                AttachmentThumbnail(attachment: attachment, size: 36)
                            } else if slot.attachment == nil {
                                ProgressView().controlSize(.small)
                            } else {
                                Image(systemName: "doc").foregroundStyle(SkiffTheme.muted)
                                    .frame(width: 32, height: 32)
                                    .background(SkiffTheme.hover, in: RoundedRectangle(cornerRadius: 6))
                            }
                            VStack(alignment: .leading, spacing: 2) {
                                Text(slot.filename).lineLimit(1).font(.footnote.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                                Text(ByteCountFormatter.string(fromByteCount: slot.size, countStyle: .file))
                                    .font(.system(size: 11)).foregroundStyle(SkiffTheme.muted)
                                if slot.attachment?.deleting == true {
                                    Text(p.text("删除中", "Deleting")).font(.system(size: 10.5)).foregroundStyle(SkiffTheme.muted)
                                }
                            }
                        }
                        Button(role: .destructive) {
                            if let selected { Task { await state.cancelAttachment(slot, sessionID: selected) } }
                        } label: {
                            Image(systemName: "xmark")
                                .font(.system(size: 11, weight: .semibold))
                                .foregroundStyle(SkiffTheme.muted)
                                .frame(width: 24, height: 24)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(p.text("取消附件", "Remove attachment"))
                        .disabled(state.busy || state.newChatDraft(for: selected)?.submitting == true)
                    }
                    .padding(7)
                    .frame(maxWidth: slot.deviceFile == nil ? 166 : 188)
                    .linearPanel(SkiffTheme.canvas, radius: 8)
                }
            }
            .padding(.horizontal, 16)
        }
        .frame(maxWidth: 772)
        .frame(maxWidth: .infinity)
        .frame(minHeight: 52)
        .accessibilityIdentifier("skiff-chat-attachment-drafts")
    }

    private var currentMemorySaveHint: MemorySaveHint? {
        state.memorySaveHint(for: current?.id)
    }

    private var runningWork: ConversationBackgroundWork {
        current?.backgroundWork(workspaceWorkers: state.workspace.workers, collaborations: state.workspace.collaborations)
            ?? ConversationBackgroundWork()
    }

    private var composer: some View {
        let running = runningWork
        let showsInterrupt = canSend && current?.active_turn_id?.isEmpty == false
        let stackActions = compactComposer && showsInterrupt
        return VStack(spacing: 0) {
            if !attention.isEmpty || !running.isEmpty {
                HStack(spacing: 8) {
                    if !attention.isEmpty { attentionBookmark }
                    if !running.isEmpty { runningBookmark(count: running.count) }
                }
                .lineLimit(1)
                .minimumScaleFactor(0.8)
            }
            if let hint = currentMemorySaveHint {
                memorySaveHintPill(hint)
                    .padding(.bottom, 8)
                    .transition(.opacity.combined(with: .scale(scale: 0.98)))
            }
            // Preserve the editor's identity and focus when the extra controls
            // appear. Each button occupies a 44 pt target plus 2 pt spacing.
            ZStack(alignment: .bottom) {
                TextField(p.text("发送消息", "Message"), text: draft,
                          prompt: Text(p.text("发送消息", "Message")).foregroundStyle(SkiffTheme.weak),
                          axis: .vertical)
                    .font(.callout)
                    .foregroundStyle(SkiffTheme.ink)
                    .tint(SkiffTheme.ink)
                    .lineLimit(1...(stackActions ? 4 : 5))
                    .textFieldStyle(.plain)
                    .focused($composerFocused)
                    .padding(.top, stackActions ? 9 : 12)
                    .padding(.bottom, stackActions ? 48 : 12)
                    .padding(.leading, stackActions ? 12 : 46)
                    .padding(.trailing, stackActions ? 12 : (showsInterrupt ? 138 : 46))
                    .accessibilityIdentifier("skiff-chat-composer")
                    .disabled(state.newChatDraft(for: selected)?.submitting == true)

                HStack(alignment: .bottom, spacing: 2) {
                    Menu {
                        Button(p.text("相册选图", "Choose photos"), systemImage: "photo.on.rectangle") {
                            pickerScope = state.captureUpload(botID: bot.id, sessionID: selected)
                            showPhotos = pickerScope != nil
                        }
                        if UIImagePickerController.isSourceTypeAvailable(.camera) {
                            Button(p.text("拍照", "Take photo"), systemImage: "camera") {
                                pickerScope = state.captureUpload(botID: bot.id, sessionID: selected)
                                camera = pickerScope != nil
                            }
                        }
                        Button(p.text("选取文件", "Choose files"), systemImage: "document") { chooseFiles() }
                        Button(p.text("粘贴图片", "Paste image"), systemImage: "doc.on.clipboard") {
                            guard let picked = state.captureUpload(botID: bot.id, sessionID: selected) else { return }
                            Task {
                                let images = UIPasteboard.general.images ?? []
                                guard !images.isEmpty else { return }
                                guard images.count <= 5 else {
                                    state.showUploadError(p.message(SkiffError.http(413, "ATTACHMENT_COUNT_EXCEEDED")), picked: picked); return
                                }
                                let files = images.enumerated().compactMap { index, image in
                                    image.pngData().map { AppState.UploadInput(bytes: $0, filename: "Clipboard-\(index + 1).png", mime: "image/png") }
                                }
                                await add(files, picked: picked)
                            }
                        }
                    } label: {
                        if preparing {
                            ProgressView().frame(width: 44, height: 44)
                        } else {
                            Image(systemName: "plus")
                                .font(.system(size: 17, weight: .medium))
                                .foregroundStyle(SkiffTheme.muted)
                                .frame(width: 44, height: 44)
                                .contentShape(Rectangle())
                        }
                    }
                    .disabled(state.busy || preparing || state.pickingChatFiles || state.newChatDraft(for: selected)?.submitting == true)
                    .accessibilityLabel(p.text("添加附件", "Add attachments"))
                    .accessibilityIdentifier("skiff-composer-attachments")

                    Spacer(minLength: 0)

                    if let session = current, let turn = session.active_turn_id, !turn.isEmpty {
                        if canSend {
                            Button {
                                submit(interrupt: true)
                            } label: {
                                Image(systemName: "bolt.fill")
                                    .font(.system(size: 13, weight: .semibold))
                                    .foregroundStyle(SkiffTheme.ink)
                                    .frame(width: 32, height: 32)
                                    .background(SkiffTheme.hover, in: Circle())
                                    .overlay { Circle().strokeBorder(SkiffTheme.line, lineWidth: 1) }
                                    .frame(width: 44, height: 44)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(p.text("打断并发送", "Interrupt and send"))
                            .accessibilityIdentifier("skiff-interrupt-send")
                        }
                        Button {
                            Task {
                                await state.stopChat(sessionID: session.id, turnID: turn)
                                if selected == session.id { revealLatestReply() }
                            }
                        } label: {
                            RoundedRectangle(cornerRadius: 2.5, style: .continuous)
                                .fill(SkiffTheme.composerStopFg)
                                .frame(width: 11, height: 11)
                                .frame(width: 32, height: 32)
                                .background(SkiffTheme.composerStopBg, in: Circle())
                                .opacity(state.stoppingTurns.contains(turn) ? 0.55 : 1)
                                .frame(width: 44, height: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .disabled(state.stoppingTurns.contains(turn))
                        .accessibilityLabel(p.text("停止生成", "Stop"))
                        .accessibilityIdentifier("skiff-stop-generation")
                    }
                    if current?.foregroundBusy != true || canSend {
                        Button { submit(interrupt: false) } label: {
                            Image(systemName: "arrow.up")
                                .font(.system(size: 14.5, weight: .semibold))
                                .foregroundStyle(canSend ? SkiffTheme.composerSendFg : SkiffTheme.composerSendDisabledFg)
                                .frame(width: 30, height: 30)
                                .background {
                                    Circle()
                                        .fill(canSend ? SkiffTheme.composerSendBg : SkiffTheme.composerSendDisabledBg)
                                        .shadow(color: canSend ? SkiffTheme.composerSendShadow : .clear, radius: 3, y: 2)
                                }
                                .frame(width: 44, height: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .disabled(!canSend)
                        .accessibilityLabel(current?.foregroundBusy == true ? p.text("排队发送", "Queue message") : p.text("发送", "Send"))
                        .accessibilityIdentifier("skiff-send-message")
                    }
                }
            }
            .padding(4)
            .background {
                RoundedRectangle(cornerRadius: 22, style: .continuous)
                    .fill(SkiffTheme.composerBg)
                    .shadow(color: SkiffTheme.composerShadow, radius: 5, y: 3)
            }
            .overlay {
                RoundedRectangle(cornerRadius: 22, style: .continuous)
                    .strokeBorder(composerFocused ? SkiffTheme.lineStrong : SkiffTheme.line, lineWidth: SkiffTheme.hairline)
                    .allowsHitTesting(false)
            }
            .animation(.easeInOut(duration: 0.15), value: composerFocused)
            .frame(maxWidth: 740)
            .onGeometryChange(for: Bool.self) { $0.size.width < 460 } action: { compactComposer = $0 }
        }
        .animation(.easeInOut(duration: 0.18), value: currentMemorySaveHint)
        .onChange(of: attention.isEmpty) { _, empty in if empty { showingAttention = false } }
        .onChange(of: running.isEmpty) { _, empty in if empty { showingRunningConversations = false } }
        .onChange(of: current?.id) { _, _ in showingRunningConversations = false }
        .padding(.horizontal, 14)
        .padding(.top, 6)
        .padding(.bottom, composerFocused ? 8 : 12)
        .frame(maxWidth: .infinity)
        .background(SkiffTheme.canvas)
    }

    private func chooseFiles() {
        guard let picked = state.captureUpload(botID: bot.id, sessionID: selected) else { return }
        #if DEBUG
        if state.preview, state.storage.isIsolated, ProcessInfo.processInfo.arguments.contains("--preview-upload-fixture") {
            Task {
                preparing = true
                let folder = state.storage.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
                defer { preparing = false; try? FileManager.default.removeItem(at: folder) }
                do {
                    try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                    let file = folder.appendingPathComponent("Brief.txt")
                    let photo = folder.appendingPathComponent("Sample.png")
                    try Data("Offline file fixture".utf8).write(to: file)
                    let png = UIGraphicsImageRenderer(size: CGSize(width: 32, height: 24)).image { context in
                        UIColor(red: 0.37, green: 0.42, blue: 0.82, alpha: 1).setFill()
                        context.fill(CGRect(x: 0, y: 0, width: 32, height: 24))
                    }.pngData()
                    try png?.write(to: photo)
                    await state.uploadPickedFiles([file, photo], picked: picked)
                } catch { state.showUploadError(p.message(error), picked: picked) }
            }
            return
        }
        #endif
        pickerScope = picked
        importing = true
    }

    private func submit(interrupt: Bool) {
        guard canSend, let id = current?.id else { return }
        let member = bot, text = draft.wrappedValue
        let attachments = drafts.compactMap { $0.attachment?.id }
        revealLatestReply()
        Task {
            _ = await state.send(bot: member, conversation: id, message: text, dispatch: false, agent: nil, attachmentIDs: attachments, interrupt: interrupt)
            if interrupt && selected == id { revealLatestReply() }
        }
    }

    private func revealLatestReply() {
        scrollRequest += 1
    }

    private func memorySaveHintPill(_ hint: MemorySaveHint) -> some View {
        let shape = Capsule()
        let saving = hint.isSaving
        let visibleText = saving ? p.text("正在保存记忆…", "Saving memory…") : p.text("已保存记忆", "Memory saved")
        let accessibilityText: String = {
            if let summary = hint.summary, !summary.isEmpty {
                return p.text("已保存记忆，\(summary)", "Memory saved: \(summary)")
            }
            return visibleText
        }()
        return HStack(spacing: 6) {
            if saving {
                ProgressView()
                    .controlSize(.mini)
                    .tint(SkiffTheme.muted)
                    .frame(width: 12, height: 12)
                    .accessibilityHidden(true)
            } else {
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(SkiffTheme.success)
                    .frame(width: 12, height: 12)
                    .accessibilityHidden(true)
            }
            Text(visibleText)
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(saving ? SkiffTheme.muted : SkiffTheme.success)
                .lineLimit(1)
        }
        .padding(.horizontal, 11)
        .padding(.vertical, 5)
        .background(saving ? SkiffTheme.card : SkiffTheme.successBg, in: shape)
        .overlay {
            shape.strokeBorder(saving ? SkiffTheme.line : SkiffTheme.success.opacity(0.28),
                               lineWidth: SkiffTheme.hairline)
                .allowsHitTesting(false)
        }
        .allowsHitTesting(false)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityText)
        .accessibilityIdentifier(saving ? "skiff-memory-save-hint-saving" : "skiff-memory-save-hint-saved")
    }

    private var attention: [AttentionEntry] {
        guard let current else { return [] }
        return current.attentionEntries(collaborations: state.workspace.collaborations, items: state.workspace.items, chinese: p.chinese)
    }

    private var attentionBookmark: some View {
        let count = attention.count
        return Button { showingAttention = true } label: {
            HStack(spacing: 6) {
                SessionStatusRing(status: .needsYou)
                    .accessibilityHidden(true)
                Text(p.text("\(count) 项待处理", "\(count) awaiting action"))
                    .font(.system(size: 12, weight: .medium))
            }
            .padding(.horizontal, 11)
            .padding(.vertical, 6)
            .foregroundStyle(SkiffTheme.danger)
            .background(SkiffTheme.dangerBg, in: Capsule())
            .overlay { Capsule().strokeBorder(SkiffTheme.danger.opacity(0.28), lineWidth: 1) }
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-attention-bookmark")
        .popover(isPresented: $showingAttention, attachmentAnchor: .rect(.bounds), arrowEdge: .bottom) {
            VStack(spacing: 0) {
                SkiffSheetHeader(title: p.text("待处理", "Awaiting action"), trailing: {
                    Button(p.text("完成", "Done")) { showingAttention = false }
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(SkiffTheme.accentText)
                })
                ScrollView {
                    LazyVStack(spacing: 6) {
                        ForEach(attention) { item in
                            Button {
                                showingAttention = false
                                if let target = item.target {
                                    state.navigationRequest = Destination(id: target.to_bot_id, conversation: target.target_session_id)
                                } else { highlightedMessage = item.id }
                            } label: {
                                HStack(spacing: 10) {
                                    SessionStatusRing(status: .needsYou)
                                    Text(item.title.isEmpty ? p.text("待确认", "Needs review") : item.title)
                                        .font(.system(size: 14))
                                        .foregroundStyle(SkiffTheme.ink)
                                        .lineLimit(2)
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                }
                                .padding(.horizontal, 12)
                                .padding(.vertical, 10)
                                .linearPanel(SkiffTheme.card, radius: 9)
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-attention-" + item.id)
                        }
                    }
                    .padding(12)
                }
            }
            .background(SkiffTheme.canvas)
            .frame(idealWidth: 320, idealHeight: min(360, 74 + 54 * CGFloat(count)))
            .presentationDetents([.medium, .large])
        }
    }

    private func runningBookmark(count: Int) -> some View {
        let shape = Capsule()
        return Button { showingRunningConversations = true } label: {
            HStack(spacing: 6) {
                SessionStatusRing(status: .running)
                    .accessibilityHidden(true)
                Text(p.text("\(count) 项进行中", "\(count) running"))
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(SkiffTheme.runningBookmarkInk)
            }
            .padding(.horizontal, 11)
            .padding(.vertical, 6)
            .background(SkiffTheme.runningBookmarkSurface, in: shape)
            .overlay { shape.strokeBorder(SkiffTheme.runningBookmarkBorder, lineWidth: 1).allowsHitTesting(false) }
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-running-bookmark")
        .popover(isPresented: $showingRunningConversations, attachmentAnchor: .rect(.bounds), arrowEdge: .bottom) {
            if let id = current?.id {
                RunningWorkList(sessionID: id) { collaboration in
                    showingRunningConversations = false
                    if showsConversationToolbar && collaboration.to_bot_id == bot.id { choose(collaboration.target_session_id) }
                    else { state.navigationRequest = Destination(id: collaboration.to_bot_id, conversation: collaboration.target_session_id) }
                }
                .presentationDetents([.medium, .large])
            }
        }
    }
}

private struct RunningWorkList: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let sessionID: String
    let choose: (BotCollaboration) -> Void

    var body: some View {
        let work = state.chatConversation(sessionID)?.backgroundWork(
            workspaceWorkers: state.workspace.workers, collaborations: state.workspace.collaborations
        ) ?? ConversationBackgroundWork()
        VStack(spacing: 0) {
            SkiffSheetHeader(title: p.text("正在运行", "Running"), trailing: {
                Button(p.text("完成", "Done")) { dismiss() }
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(SkiffTheme.accentText)
            })
            ScrollView {
                LazyVStack(spacing: 6) {
                    ForEach(work.workers) { worker in
                        SessionWorkerCard(worker: worker)
                            .accessibilityElement(children: .contain)
                            .accessibilityIdentifier("skiff-running-worker-" + worker.id)
                    }
                    ForEach(work.collaborations) { collaboration in
                        Button { choose(collaboration) } label: {
                            HStack(spacing: 9) {
                                SessionStatusRing(status: .running)
                                Text(collaboration.title)
                                    .font(.system(size: 13.5, weight: .medium))
                                    .foregroundStyle(SkiffTheme.ink)
                                    .lineLimit(1)
                                Spacer(minLength: 8)
                                Image(systemName: "chevron.right").font(.caption).foregroundStyle(SkiffTheme.muted)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 10)
                            .linearPanel(SkiffTheme.card, radius: 9)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("skiff-running-collaboration-" + collaboration.id)
                    }
                }
                .padding(12)
            }
        }
        .background(SkiffTheme.canvas)
        .frame(idealWidth: 320, idealHeight: min(340, 75 + 56 * CGFloat(work.count)))
    }
}

private struct ChatThinkingLabel: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var started = Date()
    let title: String

    var body: some View {
        Group {
            if reduceMotion {
                label(dots: 3)
            } else {
                TimelineView(.periodic(from: started, by: 0.45)) { tick in
                    label(dots: ChatThinking.dots(elapsed: tick.date.timeIntervalSince(started)))
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(title)
        .accessibilityIdentifier("skiff-chat-thinking")
    }

    private func label(dots: Int) -> some View {
        HStack(spacing: 0) {
            Text(title)
            // A clear reserve keeps the width fixed without hiding the overlay.
            ZStack(alignment: .leading) {
                Text("...").monospaced().foregroundStyle(.clear)
                Text(String(repeating: ".", count: dots)).monospaced()
            }
            .accessibilityHidden(true)
        }
        .font(.system(size: 14))
        .foregroundStyle(SkiffTheme.muted)
    }
}

enum ChatThinking {
    static func dots(elapsed: TimeInterval) -> Int { Int(max(0, elapsed) / 0.45) % 3 + 1 }
}

struct DeviceFileChip: View {
    @EnvironmentObject private var p: Preferences
    let file: DeviceFileRef
    var embedded = false
    var body: some View {
        HStack(spacing: 7) {
            Image(systemName: "doc").font(.system(size: 14)).foregroundStyle(SkiffTheme.muted)
            VStack(alignment: .leading, spacing: 2) {
                Text(file.name).font(.system(size: 12, weight: .medium)).foregroundStyle(SkiffTheme.ink)
                Text(file.displayDevice(chinese: p.chinese) + " · " + ByteCountFormatter.string(fromByteCount: file.size_bytes, countStyle: .file))
                    .font(.system(size: 11)).foregroundStyle(SkiffTheme.muted)
                Text(file.path).font(.system(size: 11)).foregroundStyle(SkiffTheme.muted).truncationMode(.middle)
            }
            .lineLimit(1)
        }
        .padding(embedded ? 0 : 7)
        .background(embedded ? Color.clear : SkiffTheme.canvas, in: RoundedRectangle(cornerRadius: 7))
        .overlay { if !embedded { RoundedRectangle(cornerRadius: 7).strokeBorder(SkiffTheme.line, lineWidth: 1) } }
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("skiff-device-file-chip")
    }
}

struct AttachmentThumbnail: View {
    @EnvironmentObject private var state: AppState
    var attachment: Attachment
    var size: CGFloat = 190
    @State private var image: UIImage?
    var body: some View {
        Group {
            if let image {
                Image(uiImage: image).resizable().scaledToFit().frame(maxWidth: size, maxHeight: size)
                    .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .overlay { RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(SkiffTheme.line, lineWidth: 1) }
            } else {
                Image(systemName: "photo")
                    .frame(width: size, height: min(size, 110))
                    .foregroundStyle(SkiffTheme.muted)
                    .linearPanel(SkiffTheme.card, radius: 8)
            }
        }
        .task(id: attachment.id) {
            if let data = try? await state.attachmentData(attachment), !Task.isCancelled { image = UIImage(data: data) }
        }
    }
}

struct AttachmentRow: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var attachment: Attachment
    @State private var preview = false
    @State private var image: UIImage?
    @State private var file: URL?
    @State private var loading = false
    var body: some View {
        Button {
            Task {
                loading = true; defer { loading = false }
                do {
                    let bytes = try await state.attachmentData(attachment)
                    if attachment.isImage {
                        guard let decoded = UIImage(data: bytes) else { throw SkiffError.invalidResponse }
                        image = decoded; preview = true
                    } else {
                        let path = state.storage.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
                        try FileManager.default.createDirectory(at: path, withIntermediateDirectories: true)
                        let rawName = (attachment.filename as NSString).lastPathComponent
                        let filename = rawName.isEmpty || rawName == "." || rawName == ".." ? "Attachment" : rawName
                        // Active HTML/SVG is intentionally shared as a download, never embedded.
                        let safe = path.appendingPathComponent(filename)
                        try bytes.write(to: safe, options: .atomic)
                        file = safe; preview = true
                    }
                } catch { state.error = error }
            }
        } label: {
            if attachment.isImage { AttachmentThumbnail(attachment: attachment) }
            else {
                HStack(spacing: 10) {
                    Image(systemName: "doc")
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.muted)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(attachment.filename).font(.system(size: 12.5, weight: .medium)).foregroundStyle(SkiffTheme.ink).lineLimit(2)
                        Text(attachment.sizeLabel).font(.system(size: 11)).foregroundStyle(SkiffTheme.muted)
                    }
                    Spacer(minLength: 6)
                    if loading { ProgressView().controlSize(.small) }
                    else { Image(systemName: "arrow.down.circle").foregroundStyle(SkiffTheme.muted) }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 8)
                .linearPanel(SkiffTheme.canvas, radius: 8)
            }
        }
        .buttonStyle(.plain)
        .disabled(loading)
        .sheet(isPresented: $preview, onDismiss: clear) {
            VStack(spacing: 0) {
                SkiffSheetHeader(title: attachment.filename, trailing: {
                    Button(p.text("完成", "Done")) { preview = false }
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(SkiffTheme.accentText)
                })
                Group {
                    if let image {
                        ScrollView([.horizontal, .vertical]) {
                            Image(uiImage: image).resizable().scaledToFit().frame(maxWidth: 1000)
                        }
                    } else if let file {
                        CenteredPanel {
                            ShareLink(item: file) {
                                Label(p.text("共享文件", "Share file"), systemImage: "square.and.arrow.up")
                            }
                            .buttonStyle(SkiffPrimaryButtonStyle())
                        }
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .background(SkiffTheme.canvas)
        }
        .onDisappear { clear() }
    }
    private func clear() {
        image = nil
        if let file { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        file = nil
    }
}

struct CameraCapture: UIViewControllerRepresentable {
    var completion: (UIImage?) -> Void
    func makeCoordinator() -> Coordinator { Coordinator(completion) }
    func makeUIViewController(context: Context) -> UIImagePickerController {
        let controller = UIImagePickerController()
        controller.sourceType = .camera; controller.delegate = context.coordinator
        return controller
    }
    func updateUIViewController(_ uiViewController: UIImagePickerController, context: Context) {}
    final class Coordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate {
        let completion: (UIImage?) -> Void
        init(_ completion: @escaping (UIImage?) -> Void) { self.completion = completion }
        func imagePickerControllerDidCancel(_ picker: UIImagePickerController) { completion(nil) }
        func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) { completion(info[.originalImage] as? UIImage) }
    }
}

// Keep a comfortable touch target without making short chat controls look
// like full-page form buttons. Long translations can stack and wrap.
private struct MessageActions<Content: View>: View {
    @ViewBuilder var content: () -> Content

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8, content: content)
                .fixedSize(horizontal: true, vertical: false)
            VStack(alignment: .leading, spacing: 2, content: content)
        }
    }
}

private struct MessageActionStyle: ButtonStyle {
    enum Kind { case primary, secondary, accent, destructive }
    @Environment(\.isEnabled) private var enabled
    let kind: Kind

    init(_ kind: Kind) { self.kind = kind }

    private var foreground: Color {
        switch kind {
        case .primary: SkiffTheme.onAccent
        case .secondary: SkiffTheme.inkMuted
        case .accent: SkiffTheme.accentText
        case .destructive: SkiffTheme.danger
        }
    }

    private var background: Color {
        switch kind {
        case .primary: SkiffTheme.accent
        case .secondary: SkiffTheme.canvas
        case .accent: SkiffTheme.accent.opacity(0.11)
        case .destructive: SkiffTheme.dangerBg
        }
    }

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.footnote.weight(kind == .secondary ? .medium : .semibold))
            .foregroundStyle(foreground)
            .multilineTextAlignment(.center)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .frame(minWidth: 52, minHeight: 32)
            .linearPanel(background, radius: 9, border: kind == .secondary ? SkiffTheme.line : .clear)
            .opacity(enabled ? (configuration.isPressed ? 0.68 : 1) : 0.50)
            .frame(minHeight: 44)
            .contentShape(Rectangle())
    }
}

struct SessionQuestionView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var sessionID: String; var card: QuestionCard; var disabled: Bool
    var messageID: String? = nil
    var body: some View {
        if let relation = card.relation {
            VStack(alignment: .leading, spacing: 10) {
                Text(p.text("确认项目关系", "Confirm project relationship"))
                    .font(.callout.weight(.semibold))
                    .foregroundStyle(SkiffTheme.ink)
                if let code = relation.code {
                    Text(code + " " + (relation.existing_name ?? ""))
                        .font(.system(size: 13))
                        .foregroundStyle(SkiffTheme.inkMuted)
                }
                if let name = relation.name, relation.action != "unlink" {
                    HStack {
                        Text(p.text("拟新建", "Proposed new project")).foregroundStyle(SkiffTheme.muted)
                        Spacer()
                        Text(name).foregroundStyle(SkiffTheme.ink)
                    }
                    .font(.system(size: 13))
                }
                if !relation.relation_description.isEmpty {
                    Text(relation.relation_description).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted)
                }
                MessageActions {
                    ForEach((card.fields.first(where: { $0.id == "choice" })?.options ?? []).filter { $0.id != "skip" }) { option in
                        Button(choiceTitle(option)) {
                            Task { _ = await state.answerRelation(sessionID: sessionID, proposal: relation, choice: option.id, messageID: messageID) }
                        }
                        .buttonStyle(MessageActionStyle(.primary))
                        .disabled(disabled || state.busy)
                    }
                    Button(p.text("取消", "Cancel")) {
                        Task { _ = await state.answerRelation(sessionID: sessionID, proposal: relation, choice: "skip", messageID: messageID) }
                    }
                    .buttonStyle(MessageActionStyle(.secondary))
                    .disabled(disabled || state.busy)
                }
            }
            .padding(14)
            .linearPanel(SkiffTheme.card, radius: 12)
        } else if card.kind == "group-bootstrap" {
            GroupQuestionView(sessionID: sessionID, card: card, disabled: disabled, messageID: messageID)
        }
    }
    private func choiceTitle(_ option: QuestionOption) -> String {
        switch option.id {
        case "link_existing": p.text("关联已有项目", "Link existing project")
        case "create_and_link": p.text("新建并关联", "Create and link")
        case "unlink": p.text("解除关联", "Unlink")
        case "skip": p.text("暂不关联", "Skip")
        default: option.label
        }
    }
}

struct ApprovalCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let sessionID: String
    let message: ChatMessage
    let card: QuestionCard
    @State private var now = Date()

    private var phase: ApprovalState {
        message.approvalState(online: state.approvalsOnline && !sessionID.isEmpty,
                              submitting: state.approvalRequests.contains(message.id), now: max(now, Date()))
    }

    private var caption: String {
        switch phase {
        case .pending: ""
        case .allowed: p.text("已允许", "Allowed")
        case .denied: p.text("已拒绝", "Denied")
        case .submitting: p.text("正在提交…", "Submitting…")
        case .offline: p.text("离线，连接后再试", "Offline. Reconnect to respond.")
        case .expired: p.text("已超时，请重新发起申请", "Expired. Request permission again.")
        case .invalid: p.text("申请无效，请重新发起", "Invalid request. Request permission again.")
        }
    }

    private var scope: String {
        let operations = ["command": p.text("执行命令", "Run command"), "file": p.text("文件操作", "File access"),
                          "permissions": p.text("访问权限", "Permissions"), "tool": p.text("调用工具", "Use tool")]
        let targets = ["workspace": p.text("工作区", "Workspace"), "network": p.text("网络", "Network"),
                       "external": p.text("外部资源", "External resources"), "skiff": p.text("派派协作", "PaiCo")]
        return [operations[card.operation ?? ""], targets[card.target ?? ""]].compactMap { $0 }.joined(separator: " · ")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(card.title.isEmpty ? p.text("权限申请", "Permission request") : card.title)
                .font(.callout.weight(.semibold)).foregroundStyle(SkiffTheme.ink)
            if !card.description.isEmpty { Text(card.description).font(.subheadline).foregroundStyle(SkiffTheme.ink) }
            if !scope.isEmpty { Text(scope).font(.caption).foregroundStyle(SkiffTheme.muted) }
            MessageActions {
                Button(p.text("允许", "Allow")) { submit("allow") }
                    .buttonStyle(MessageActionStyle(.primary))
                    .accessibilityIdentifier("approval-allow-" + message.id)
                Button(p.text("拒绝", "Deny")) { submit("deny") }
                    .buttonStyle(MessageActionStyle(.secondary))
                    .accessibilityIdentifier("approval-deny-" + message.id)
            }
            .disabled(phase != .pending)
            if !caption.isEmpty { Text(caption).font(.caption).foregroundStyle(SkiffTheme.muted) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .linearPanel(SkiffTheme.card, radius: 12)
        .task(id: card.expires_at) {
            guard message.pendingCard, let deadline = card.deadline else { return }
            let delay = deadline.timeIntervalSinceNow
            if delay > 0 { try? await Task.sleep(for: .seconds(delay)) }
            guard !Task.isCancelled else { return }
            now = Date()
            await state.refreshApproval(sessionID: sessionID, message: message)
        }
    }

    private func submit(_ decision: String) {
        Task { await state.answerApproval(sessionID: sessionID, message: message, decision: decision) }
    }
}

struct WorkspaceActionCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let sessionID: String
    let messageID: String
    let card: QuestionCard
    let action: WorkspaceAction
    let status: String?
    let disabled: Bool

    @State private var pendingChoice: String? = nil
    @State private var errorText = ""

    private var inFlight: Bool {
        pendingChoice != nil || state.workspaceActionsInFlight.contains(action.proposal_id)
    }

    private var quotedParts: [String] {
        let source = (card.worker_decision?.summary.isEmpty == false ? card.worker_decision?.summary : nil) ?? card.description
        guard !source.isEmpty, let regex = try? NSRegularExpression(pattern: "「([^」]+)」") else { return [] }
        let range = NSRange(source.startIndex..<source.endIndex, in: source)
        return regex.matches(in: source, range: range).compactMap { match in
            guard match.numberOfRanges > 1, let r = Range(match.range(at: 1), in: source) else { return nil }
            return String(source[r])
        }
    }

    private var targetDisplay: String {
        let quoted = quotedParts
        if action.action == "disable_device_agent" {
            let matchedNode = state.workspace.nodes.first { node in
                node.registeredAgents.contains { $0.id == action.target_id || "\(node.node_id):\($0.engine)" == action.target_id }
            }
            let matchedAgent = matchedNode?.registeredAgents.first {
                $0.id == action.target_id || "\(matchedNode?.node_id ?? ""):\($0.engine)" == action.target_id
            }
            let nodeLabel = matchedNode?.localizedDisplayName(chinese: p.chinese) ?? quoted.first
            let agentLabel = (matchedAgent?.name.isEmpty == false ? matchedAgent?.name : matchedAgent?.engine) ?? (quoted.count > 1 ? quoted[1] : nil)
            return [nodeLabel, agentLabel].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
        }
        let skillName = state.workspace.skills.first { $0.id == action.target_id }?.name
        return skillName ?? quoted.first ?? ""
    }

    private var affectedMembers: [String] {
        (action.affected_members ?? []).filter { !$0.isEmpty }
    }

    private var riskNote: String? {
        guard status == nil else { return nil }
        switch action.action {
        case "disable_device_agent":
            return p.text("其他派派或定时任务可能无法再使用此智能体。", "Other Pais or scheduled tasks may lose access to this agent.")
        case "delete_skill":
            return p.text("将从所有派派移除，已开始的任务保留原版本。", "Removed from all Pais. Running tasks keep their version.")
        default:
            return nil
        }
    }

    private func statusText(_ value: String) -> String {
        switch value {
        case "confirmed": p.text("已确认", "Confirmed")
        case "canceled", "cancelled": p.text("已取消", "Canceled")
        default: p.text("已失效", "Expired")
        }
    }

    private func submit(_ choice: String) {
        guard status == nil, !disabled, !inFlight else { return }
        pendingChoice = choice
        errorText = ""
        Task {
            let err = await state.answerWorkspaceAction(sessionID: sessionID, messageID: messageID, action: action, choice: choice)
            pendingChoice = nil
            if let err { errorText = err }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            let verb = action.displayTitle(chinese: p.chinese)
            Text(targetDisplay.isEmpty ? verb : "\(verb) · \(targetDisplay)")
                .font(.callout.weight(.semibold))
                .foregroundStyle(SkiffTheme.ink)
                .fixedSize(horizontal: false, vertical: true)

            if let status {
                Text(statusText(status))
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(SkiffTheme.muted)
                    .accessibilityIdentifier("skiff-workspace-action-status-" + action.proposal_id)
            }

            if !affectedMembers.isEmpty {
                Text(p.text("涉及的派派：", "Affected Pais: ") + affectedMembers.joined(separator: p.text("、", ", ")))
                    .font(.system(size: 13))
                    .foregroundStyle(SkiffTheme.inkMuted)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let riskNote {
                Text(riskNote)
                    .font(.system(size: 13))
                    .foregroundStyle(SkiffTheme.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if status == nil {
                MessageActions {
                    Button {
                        submit("confirm")
                    } label: {
                        HStack(spacing: 6) {
                            if pendingChoice == "confirm" { ProgressView().controlSize(.mini).tint(.white) }
                            Text(p.text("确认", "Confirm"))
                        }
                    }
                    .buttonStyle(MessageActionStyle(.primary))
                    .disabled(disabled || inFlight)
                    .accessibilityIdentifier("skiff-workspace-action-confirm-" + action.proposal_id)

                    Button {
                        submit("cancel")
                    } label: {
                        HStack(spacing: 6) {
                            if pendingChoice == "cancel" { ProgressView().controlSize(.mini).tint(SkiffTheme.muted) }
                            Text(p.text("取消", "Cancel"))
                        }
                    }
                    .buttonStyle(MessageActionStyle(.secondary))
                    .disabled(disabled || inFlight)
                    .accessibilityIdentifier("skiff-workspace-action-cancel-" + action.proposal_id)
                }
                .padding(.top, 2)

                if !errorText.isEmpty {
                    Text(errorText)
                        .font(.system(size: 12.5))
                        .foregroundStyle(SkiffTheme.danger)
                        .fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("skiff-workspace-action-error-" + action.proposal_id)
                }
            }
        }
        .padding(14)
        .frame(maxWidth: 520, alignment: .leading)
        .linearPanel(SkiffTheme.card, radius: 12)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("skiff-workspace-action-" + action.proposal_id)
    }
}

struct WorkerDecisionCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let sessionID: String
    let messageID: String
    let decision: WorkerDecision
    let status: String?
    @State private var customInput = ""
    @State private var submitting = false

    private var nodeName: String? {
        if let node = state.workspace.nodes.first(where: { $0.id == decision.node_id }) { return node.localizedDisplayName(chinese: p.chinese) }
        if let name = decision.node_name, !name.isEmpty { return name }
        return nil
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: decision.isPermission ? "lock.shield" : "questionmark.circle")
                    .foregroundStyle(decision.isPermission ? SkiffTheme.amber : SkiffTheme.accentText)
                Text(decision.isPermission
                     ? (status == nil ? p.text("权限受阻", "Permission blocked") : p.text("设备权限", "Device permission"))
                     : (status == nil ? p.text("需要决策", "Decision needed") : p.text("设备决策", "Device decision")))
                    .fontWeight(.medium)
                    .foregroundStyle(decision.isPermission ? SkiffTheme.amber : SkiffTheme.accentText)
                if let nodeName {
                    Text("·").foregroundStyle(SkiffTheme.muted).accessibilityHidden(true)
                    Text(nodeName).foregroundStyle(SkiffTheme.muted).fixedSize(horizontal: false, vertical: true)
                }
            }
            .font(.system(size: 12))
            Text(decision.title)
                .font(.callout.weight(.semibold))
                .foregroundStyle(SkiffTheme.ink)
                .fixedSize(horizontal: false, vertical: true)
            if let status {
                let title = status == "expired" ? p.text("已失效", "Expired") : p.status(status)
                Label(title,
                      systemImage: status == "confirmed" ? "checkmark.circle" : ["canceled", "cancelled"].contains(status) ? "xmark.circle" : "clock")
                    .font(.system(size: 13))
                    .foregroundStyle(SkiffTheme.muted)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(title)
                    .accessibilityIdentifier("skiff-worker-decision-status-" + decision.question_id)
            } else {
                Text(decision.summary)
                    .font(.system(size: 13.5))
                    .foregroundStyle(SkiffTheme.inkMuted)
                    .fixedSize(horizontal: false, vertical: true)
                if decision.isPermission {
                    if let path = decision.blocked_path, !path.isEmpty {
                        detailBlock(p.text("受阻路径", "Blocked path"), value: path, monospaced: true)
                    }
                    if let guide = decision.guide, !guide.isEmpty {
                        detailBlock(p.text("放行指引", "How to proceed"), value: guide)
                    }
                }
                if decision.allow_custom_input == true {
                    let placeholder = p.text("补充说明（可选）", "Additional note (optional)")
                    SkiffInputFrame(minHeight: 44, fill: SkiffTheme.canvas) {
                        TextField(placeholder, text: $customInput, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak))
                            .font(.system(size: 13.5))
                            .foregroundStyle(SkiffTheme.ink)
                            .textFieldStyle(.plain)
                            .disabled(submitting || state.busy)
                            .accessibilityIdentifier("skiff-worker-decision-input-" + decision.question_id)
                    }
                }
                MessageActions { options }
                    .disabled(submitting || state.busy)
            }
        }
        .padding(14)
        .frame(maxWidth: 520, alignment: .leading)
        .linearPanel(SkiffTheme.card, radius: 12)
    }

    private func detailBlock(_ title: String, value: String, monospaced: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title).font(.system(size: 11.5, weight: .medium)).foregroundStyle(SkiffTheme.amber)
            Text(value).font(monospaced ? .system(size: 12, design: .monospaced) : .system(size: 12.5))
                .foregroundStyle(SkiffTheme.ink)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .linearPanel(SkiffTheme.amberBg, radius: 8, border: SkiffTheme.amberLine)
    }

    @ViewBuilder private var options: some View {
        ForEach(decision.optionsIncludingCancellation(cancelLabel: p.text("取消任务", "Cancel task"))) { option in
            if option.style == "primary" {
                optionButton(option).buttonStyle(MessageActionStyle(.primary))
            } else if option.style == "danger" {
                optionButton(option).buttonStyle(MessageActionStyle(.destructive))
            } else {
                optionButton(option).buttonStyle(MessageActionStyle(.secondary))
            }
        }
    }

    private func optionButton(_ option: WorkerDecision.Option) -> some View {
        Button(role: option.style == "danger" ? .destructive : nil) {
            guard !submitting, !state.busy else { return }
            submitting = true
            Task {
                defer { submitting = false }
                _ = await state.answerWorkerDecision(sessionID: sessionID, messageID: messageID, decision: decision,
                                                     optionID: option.id, customInput: customInput)
            }
        } label: {
            Text(option.label).fixedSize(horizontal: false, vertical: true)
        }
        .accessibilityIdentifier("skiff-worker-decision-option-" + decision.question_id + "-" + option.id)
    }
}

struct GroupQuestionView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var sessionID: String; var card: QuestionCard; var disabled: Bool
    var messageID: String? = nil
    @State private var name = ""
    @State private var projects: Set<String> = []
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(p.text("确认创建项目组", "Confirm new project group"))
                .font(.callout.weight(.semibold))
                .foregroundStyle(SkiffTheme.ink)
            SkiffTextField(placeholder: p.text("名称", "Name"), text: $name, fill: SkiffTheme.canvas)
            ForEach(state.workspace.projects.filter { $0.group_id == nil }) { project in
                Toggle((project.code ?? "") + " " + project.name, isOn: Binding(get: { projects.contains(project.id) }, set: { if $0 { projects.insert(project.id) } else { projects.remove(project.id) } }))
                    .font(.system(size: 13.5))
            }
            MessageActions {
                Button(p.text("确认", "Confirm")) {
                    Task { _ = await state.answerGroupQuestion(sessionID: sessionID, name: name, description: card.description, projects: projects.sorted(), messageID: messageID) }
                }
                .buttonStyle(MessageActionStyle(.primary))
                .disabled(disabled || state.busy || (name.isEmpty && projects.isEmpty))
                Button(p.text("取消", "Cancel")) {
                    Task { _ = await state.answerGroupQuestion(sessionID: sessionID, confirm: false, messageID: messageID) }
                }
                .buttonStyle(MessageActionStyle(.secondary))
                .disabled(disabled || state.busy)
            }
        }
        .padding(14)
        .linearPanel(SkiffTheme.card, radius: 12)
        .onAppear { name = card.name; projects = Set(card.fields.first(where: { $0.id == "project_ids" })?.default ?? []) }
    }
}

struct ExecutionRouteView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var sessionID: String; var route: ExecutionRoute; var disabled: Bool
    var messageID: String? = nil
    @State private var selected = ""
    @State private var directory = ""
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(p.text("选择设备", "Choose device"))
                .font(.callout.weight(.semibold))
                .foregroundStyle(SkiffTheme.ink)
            let options = route.options ?? state.workspace.nodes.filter {
                $0.supportsAgents && $0.online && $0.readyWorkerEngine != nil
            }.map { ExecutionRoute.Option(id: $0.id, name: $0.displayName, online: $0.online, engines: $0.engines) }
            let online = options.filter(\.online)
            if route.status == "node_offline" { Text(p.text("设备离线", "The device is offline")).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted) }
            if route.status == "agent_unavailable" { Text(p.text("设备默认智能体不可用", "The device’s default agent is unavailable")).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted) }
            Menu {
                Picker(p.text("设备", "Device"), selection: $selected) {
                    Text(p.text("请选择", "Select")).tag("")
                    ForEach(online) { node in
                        let name = state.workspace.nodes.first { $0.id == node.id }?.localizedDisplayName(chinese: p.chinese) ?? node.name
                        Text(name + (node.recommended == true ? p.text("（推荐）", " (Recommended)") : "")).tag(node.id)
                    }
                }
            } label: {
                let selectedLabel = online.first { $0.id == selected }.map { node in
                    let name = state.workspace.nodes.first { $0.id == node.id }?.localizedDisplayName(chinese: p.chinese) ?? node.name
                    return name + (node.recommended == true ? p.text("（推荐）", " (Recommended)") : "")
                } ?? p.text("请选择", "Select")
                HStack {
                    Text(selectedLabel).font(.system(size: 14)).foregroundStyle(selected.isEmpty ? SkiffTheme.muted : SkiffTheme.ink)
                    Spacer()
                    Image(systemName: "chevron.down").font(.system(size: 11, weight: .semibold)).foregroundStyle(SkiffTheme.muted)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 8)
                .frame(minHeight: 44)
                .linearPanel(SkiffTheme.canvas, radius: 8)
            }
            if online.isEmpty {
                Text(p.text("暂无可执行的在线设备", "No available work devices")).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
            }
            if !selected.isEmpty, state.workspace.nodes.first(where: { $0.id == selected })?.isCloud == false {
                SkiffTextField(placeholder: p.text("工作目录（可选）", "Working directory (optional)"), text: $directory, fill: SkiffTheme.canvas)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            MessageActions {
                Button(p.text("确认执行", "Confirm execution")) {
                    Task { _ = await state.confirmExecution(sessionID: sessionID, nodeID: selected, authorizedDirectory: directory, messageID: messageID) }
                }
                .buttonStyle(MessageActionStyle(.primary))
                .disabled(disabled || state.busy || !online.contains { $0.id == selected })
                Button(p.text("取消", "Cancel")) {
                    Task { _ = await state.confirmExecution(sessionID: sessionID, confirm: false, messageID: messageID) }
                }
                .buttonStyle(MessageActionStyle(.secondary))
                .disabled(disabled || state.busy)
            }
        }
        .padding(14)
        .linearPanel(SkiffTheme.card, radius: 12)
        .onAppear { selected = route.status == "ready" ? route.node_id ?? "" : "" }
        .onChange(of: selected) { _, _ in directory = "" }
    }
}

private struct CollaborationCard: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let collaboration: BotCollaboration
    var body: some View {
        let target = state.workspace.bots.first { $0.id == collaboration.to_bot_id }
        HStack(spacing: 6) {
            Button {
                state.navigationRequest = Destination(id: collaboration.to_bot_id, conversation: collaboration.target_session_id)
            } label: {
                VStack(alignment: .leading, spacing: 5) {
                    HStack(spacing: 6) {
                        if let target {
                            MemberAvatar(bot: target, size: 20)
                            Text(target.displayName(chinese: p.chinese)).font(.system(size: 12, weight: .medium)).foregroundStyle(SkiffTheme.muted).lineLimit(1)
                        }
                        Text(collaboration.title).font(.system(size: 13.5, weight: .medium)).foregroundStyle(SkiffTheme.ink).lineLimit(1)
                        Spacer(minLength: 2)
                        TaskStatusBadge(status: collaboration.status, review: true)
                    }
                    if let summary = collaboration.summary {
                        Text(summary).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted).lineLimit(3)
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 40, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("skiff-collaboration-" + collaboration.id)
            if collaboration.executing {
                Button { Task { await state.cancelCollaboration(collaboration) } } label: {
                    Image(systemName: "xmark").font(.caption).foregroundStyle(SkiffTheme.muted).frame(width: 34, height: 40)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(p.text("取消协作", "Cancel collaboration"))
                .disabled(state.busy)
                .accessibilityIdentifier("skiff-cancel-collaboration-" + collaboration.id)
            }
        }
        .padding(.horizontal, 11)
        .padding(.vertical, 6)
        .linearPanel(SkiffTheme.card, radius: 10)
    }
}

private struct TaskStatusBadge: View {
    @EnvironmentObject private var p: Preferences
    let status: String
    var review = false
    var body: some View {
        HStack(spacing: 4) {
            switch status {
            case "running": SessionStatusRing(status: .running)
            case "waiting_user": SessionStatusRing(status: .needsYou)
            case "completed", "succeeded": Image(systemName: "checkmark.circle").foregroundStyle(SkiffTheme.success)
            case "failed": Image(systemName: "circle.fill").font(.system(size: 7)).foregroundStyle(SkiffTheme.danger)
            default: Image(systemName: status == "queued" ? "circle.fill" : "minus.circle").font(.system(size: 8)).foregroundStyle(SkiffTheme.muted)
            }
            Text(status == "waiting_user" && review ? p.text("去确认", "Review") : p.status(status))
                .accessibilityLabel(review ? p.status(status) : p.text("任务", "Task") + " · " + p.status(status))
        }
        .font(.system(size: 11.5))
        .foregroundStyle(SkiffTheme.muted)
        .fixedSize()
    }
}

private struct MessageTimestamp: ViewModifier {
    @Environment(\.locale) private var locale
    let message: ChatMessage

    func body(content: Content) -> some View {
        VStack(alignment: message.user ? .trailing : .leading, spacing: 4) {
            content
                #if DEBUG
                // A container's accessibility frame can include its children's larger hit areas.
                .background {
                    if ProcessInfo.processInfo.arguments.contains("--preview-timestamps") {
                        Color.clear.accessibilityElement()
                            .accessibilityIdentifier("skiff-message-body-" + message.id)
                    }
                }
                #endif
            if let date = message.timestamp {
                Text(date, format: .dateTime.hour().minute().locale(locale))
                    .font(.system(size: 11).monospacedDigit())
                    .foregroundStyle(SkiffTheme.weak)
                    .lineLimit(1)
                    .fixedSize()
                    .accessibilityIdentifier("skiff-message-time-" + message.id)
            }
        }
    }
}

extension ChatMessage {
    var isWorkerOnly: Bool {
        role == "assistant" && content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
            (!(worker_ids ?? []).isEmpty || !(workers ?? []).isEmpty) &&
            question_card == nil && execution_route == nil && item_id == nil &&
            created_project_id == nil && created_group_id == nil &&
            (attachments ?? []).isEmpty && interrupted != true
    }

    func linkedWorkers(in session: Conversation, workspaceWorkers: [Worker]) -> [SessionWorker] {
        var seen = Set<String>()
        return ((workers ?? []).map(\.id) + (worker_ids ?? [])).compactMap { id in
            guard seen.insert(id).inserted else { return nil }
            return (workers ?? []).first { $0.id == id }
                ?? (session.workers ?? []).first { $0.id == id }
                ?? workspaceWorkers.first { $0.id == id }.map {
                    SessionWorker(id: id, status: $0.status, summary: $0.log_summary, error: nil, updated_at: nil)
                }
        }
    }
}

struct SessionWorkerCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let worker: SessionWorker
    var body: some View {
        let task = state.workspace.workers.first { $0.id == worker.id }
        let node = state.workspace.nodes.first { $0.id == task?.node_id }
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Image(systemName: node?.symbol ?? "desktopcomputer").font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
                if let node { Text(node.localizedDisplayName(chinese: p.chinese)).font(.system(size: 12, weight: .medium)).foregroundStyle(SkiffTheme.muted).lineLimit(1) }
                Text(task?.task ?? p.text("任务", "Task")).font(.system(size: 13.5, weight: .medium)).foregroundStyle(SkiffTheme.ink).lineLimit(1)
                Spacer(minLength: 2)
                TaskStatusBadge(status: worker.status)
                if worker.executing {
                    Button { Task { _ = await state.cancelWorker(workerID: worker.id) } } label: {
                        Image(systemName: "xmark").font(.caption).foregroundStyle(SkiffTheme.muted)
                            .frame(width: 44, height: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(state.busy)
                    .accessibilityLabel(p.text("取消任务", "Cancel"))
                    .accessibilityIdentifier("skiff-worker-cancel-" + worker.id)
                }
            }
            if let summary = [worker.summary, worker.error].compactMap({ $0 }).first(where: { !$0.isEmpty }) {
                Text(summary).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted).lineLimit(3)
            }
        }
        .padding(.horizontal, 11)
        .padding(.vertical, 8)
        .linearPanel(SkiffTheme.card, radius: 10)
    }
}

struct FailedMessageActions: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let sessionID: String
    let message: ChatMessage
    var disabled = false
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Label(p.text("发送失败", "Send failed"), systemImage: "exclamationmark.circle")
                .font(.system(size: 12))
                .foregroundStyle(SkiffTheme.danger)
            if let error = message.error, !error.isEmpty {
                Text(error).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
            }
            if message.allowsRetry {
                Button {
                    Task { _ = await state.retryMessage(sessionID: sessionID, messageID: message.id) }
                } label: {
                    Label(p.text("重试", "Retry"), systemImage: "arrow.clockwise")
                }
                .buttonStyle(MessageActionStyle(.secondary))
                .disabled(disabled || state.busy)
            }
        }
    }
}

private struct PendingItemCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let item: Item
    let messageID: String
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(item.title).font(.callout.weight(.semibold)).foregroundStyle(SkiffTheme.ink)
            if !item.description.isEmpty { Text(item.description).font(.subheadline).foregroundStyle(SkiffTheme.muted) }
            MessageActions {
                Button(p.text("确认", "Confirm")) {
                    Task { _ = await state.updateItem(item, status: "done", decision: p.text("确认", "Confirmed"), messageID: messageID) }
                }
                .buttonStyle(MessageActionStyle(.primary))
                .disabled(state.busy)
                NavigationLink { ItemDetail(item: item) } label: {
                    Text(p.text("查看详情", "View details"))
                }
                .buttonStyle(MessageActionStyle(.secondary))
                .accessibilityIdentifier("skiff-pending-item-details-" + item.id)
            }
        }
        .padding([.top, .horizontal], 14)
        .padding(.bottom, 8)
        .linearPanel(SkiffTheme.card, radius: 12)
    }
}

// Parse blocks locally, never load HTML or remote images. Inline formatting
// is handled by Foundation; only explicit HTTP(S) links are interactive.
enum MarkdownBlock: Equatable {
    case paragraph(String), heading(Int, String), listItem(String, String), quote(String), code(String), table([[String]])
}
enum NativeMarkdown {
    static func inline(_ source: String) -> AttributedString {
        var value = (try? AttributedString(markdown: source, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(source)
        for run in value.runs {
            if let link = run.link, !safeLink(link) { value[run.range].link = nil }
        }
        return value
    }
    static func safeLink(_ url: URL) -> Bool {
        ["https", "http"].contains(url.scheme?.lowercased() ?? "") && url.host != nil && url.user == nil && url.password == nil
    }
    static func blocks(_ source: String) -> [MarkdownBlock] {
        let lines = source.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        var result: [MarkdownBlock] = []
        var paragraph: [String] = []
        func flush() {
            if !paragraph.isEmpty { result.append(.paragraph(paragraph.joined(separator: "\n"))); paragraph = [] }
        }
        func cells(_ line: String) -> [String] {
            var trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.hasPrefix("|") { trimmed.removeFirst() }
            if trimmed.hasSuffix("|") && !trimmed.hasSuffix("\\|") { trimmed.removeLast() }
            return trimmed.replacingOccurrences(of: "\\|", with: "\u{001F}").components(separatedBy: "|").map {
                $0.replacingOccurrences(of: "\u{001F}", with: "|").trimmingCharacters(in: .whitespaces)
            }
        }
        func separator(_ line: String) -> Bool {
            let row = cells(line)
            return !row.isEmpty && row.allSatisfy { $0.range(of: #"^:?-{3,}:?$"#, options: .regularExpression) != nil }
        }
        var i = 0
        while i < lines.count {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)
            if trimmed.isEmpty { flush(); i += 1; continue }
            if trimmed.hasPrefix("```") || trimmed.hasPrefix("~~~") {
                flush()
                let marker = String(trimmed.prefix { $0 == trimmed.first })
                let info = String(trimmed.dropFirst(marker.count)).trimmingCharacters(in: .whitespaces)
                var code: [String] = []; i += 1
                while i < lines.count && !lines[i].trimmingCharacters(in: .whitespaces).hasPrefix(marker) {
                    code.append(lines[i]); i += 1
                }
                if i < lines.count { i += 1 }
                result.append(.code(info + "\n" + code.joined(separator: "\n"))); continue
            }
            let hashes = trimmed.prefix { $0 == "#" }.count
            if (1...6).contains(hashes) && trimmed.dropFirst(hashes).first == " " {
                flush(); result.append(.heading(hashes, String(trimmed.dropFirst(hashes + 1)))); i += 1; continue
            }
            if trimmed.hasPrefix(">") {
                flush()
                var quote: [String] = []
                while i < lines.count {
                    let next = lines[i].trimmingCharacters(in: .whitespaces)
                    guard next.hasPrefix(">") else { break }
                    quote.append(String(next.dropFirst()).trimmingCharacters(in: .whitespaces))
                    i += 1
                }
                result.append(.quote(quote.joined(separator: "\n"))); continue
            }
            if i + 1 < lines.count && trimmed.contains("|") && separator(lines[i + 1]) && cells(trimmed).count == cells(lines[i+1]).count {
                flush(); var rows = [cells(trimmed)]; i += 2
                while i < lines.count && lines[i].contains("|") && !lines[i].trimmingCharacters(in: .whitespaces).isEmpty {
                    let row = cells(lines[i])
                    let columns = rows[0].count
                    rows.append(Array(row.prefix(columns)) + Array(repeating: "", count: max(0, columns - row.count)))
                    i += 1
                }
                result.append(.table(rows)); continue
            }
            if let marker = trimmed.range(of: #"^(?:[-+*]|[0-9]{1,9}[.)])\s+"#, options: .regularExpression) {
                flush()
                let label = String(trimmed[marker]).trimmingCharacters(in: .whitespaces)
                result.append(.listItem(["-", "+", "*"].contains(label) ? "•" : label, String(trimmed[marker.upperBound...])))
                i += 1; continue
            }
            paragraph.append(line); i += 1
        }
        flush()
        return result
    }
}

struct MarkdownText: View {
    let content: String
    var reading = false

    private func inlineText(_ source: String) -> Text {
        var value = NativeMarkdown.inline(source)
        for run in value.runs where run.inlinePresentationIntent?.contains(.code) == true {
            value[run.range].font = .system(size: reading ? 13 : 12.5, design: .monospaced)
            value[run.range].backgroundColor = SkiffTheme.hover
        }
        return Text(value)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: reading ? 12 : 8) {
            ForEach(Array(NativeMarkdown.blocks(content).enumerated()), id: \.offset) { _, block in
                switch block {
                case .paragraph(let text): inlineText(text).textSelection(.enabled)
                case .heading(let level, let text):
                    inlineText(text)
                        .font(level == 1 ? .system(size: 20, weight: .semibold) : level == 2 ? .system(size: 17, weight: .semibold) : .system(size: 15, weight: .semibold))
                        .padding(.top, reading ? 4 : 0)
                        .accessibilityAddTraits(.isHeader).textSelection(.enabled)
                case .listItem(let marker, let text):
                    HStack(alignment: .top, spacing: 8) {
                        Text(marker).foregroundStyle(SkiffTheme.muted)
                        inlineText(text).textSelection(.enabled)
                    }
                case .quote(let text):
                    HStack(alignment: .top, spacing: 10) {
                        UnevenRoundedRectangle(topLeadingRadius: 2, bottomLeadingRadius: 2)
                            .fill(SkiffTheme.lineStrong).frame(width: 3)
                        inlineText(text).foregroundStyle(SkiffTheme.muted).textSelection(.enabled)
                            .padding(.vertical, 3)
                    }
                    .fixedSize(horizontal: false, vertical: true)
                case .code(let code): CodeBlock(content: code)
                case .table(let rows):
                    ScrollView(.horizontal) {
                        Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                            ForEach(Array(rows.enumerated()), id: \.offset) { index, row in
                                GridRow {
                                    ForEach(Array(row.enumerated()), id: \.offset) { _, cell in
                                        Text(NativeMarkdown.inline(cell))
                                            .font(index == 0 ? .system(size: 13, weight: .semibold) : .system(size: 13))
                                            .textSelection(.enabled)
                                            .padding(8)
                                            .frame(minWidth: 72, maxWidth: 200, alignment: .leading)
                                    }
                                }
                                SkiffHairlineDivider().gridCellUnsizedAxes(.horizontal)
                            }
                        }
                    }
                    .linearPanel(SkiffTheme.card, radius: 8)
                }
            }
        }
        .lineSpacing(reading ? 4 : 3)
        .environment(\.openURL, OpenURLAction { NativeMarkdown.safeLink($0) ? .systemAction : .discarded })
    }
}

private struct CodeBlock: View {
    @EnvironmentObject private var p: Preferences
    let content: String
    @State private var copied = false

    private var parsed: (language: String, code: String) {
        guard let newline = content.firstIndex(of: "\n") else { return ("", content) }
        let first = String(content[..<newline]).trimmingCharacters(in: .whitespacesAndNewlines)
        guard first.isEmpty || first.range(of: #"^[a-zA-Z0-9_+.#-]+$"#, options: .regularExpression) != nil else { return ("", content) }
        return (first, String(content[content.index(after: newline)...]))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Text(parsed.language.isEmpty ? p.text("代码", "Code") : parsed.language)
                    .font(.system(size: 11.5, design: .monospaced))
                Spacer()
                Button {
                    UIPasteboard.general.string = parsed.code
                    copied = true
                } label: {
                    Label(copied ? p.text("已复制", "Copied") : p.text("复制", "Copy"),
                          systemImage: copied ? "checkmark" : "doc.on.doc")
                        .font(.system(size: 11.5, weight: .medium))
                        .frame(minHeight: 34)
                }
                .buttonStyle(.plain)
            }
            .foregroundStyle(SkiffTheme.muted)
            .padding(.horizontal, 12)
            SkiffHairlineDivider()
            ScrollView(.horizontal) {
                Text(parsed.code)
                    .font(.system(size: 12.5, design: .monospaced))
                    .foregroundStyle(SkiffTheme.ink)
                    .textSelection(.enabled)
                    .padding(12)
            }
        }
        .linearPanel(SkiffTheme.sidebar, radius: 8)
        .onChange(of: content) { _, _ in copied = false }
    }
}

// MARK: - Member Panel (Sessions + Information)

struct BotPanel: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var bot: Bot
    var selectedSession: String?
    var choose: (String) -> Void
    var requestDeletion: ((Bot) -> Void)?
    @State private var information: Bool
    init(bot: Bot, selectedSession: String?, choose: @escaping (String) -> Void, initialInformation: Bool = false, requestDeletion: ((Bot) -> Void)? = nil) {
        self.bot = bot; self.selectedSession = selectedSession; self.choose = choose; self.requestDeletion = requestDeletion
        _information = State(initialValue: initialInformation)
    }
    @State private var deleting: Conversation?
    var current: Bot { state.workspace.bots.first(where: { $0.id == bot.id }) ?? bot }

    var body: some View {
        VStack(spacing: 0) {
            let rows = state.conversationRows(for: bot.id)
            SkiffSegmentedControl(options: [
                (false, p.text("会话", "Conversations")),
                (true, p.text("信息", "Information"))
            ], selection: $information)
            .padding(.horizontal, 14)
            .padding(.vertical, 10)
            .accessibilityIdentifier("skiff-member-details-tabs")

            if information {
                MemberInformation(bot: current, requestDeletion: requestDeletion, chooseConversation: { id in
                    choose(id)
                    information = false
                }).id(bot.id)
            } else if rows.isEmpty {
                SkiffEmptyState(title: p.text("暂无会话", "No conversations"), symbol: "bubble.left.and.bubble.right")
            } else {
                ScrollView {
                    LazyVStack(spacing: 4) {
                        ForEach(rows) { session in
                            let local = state.newChatDraft(for: session.id) != nil
                            let isSelected = selectedSession == session.id
                            HStack(spacing: 4) {
                                Button { state.revealConversation(session.id); choose(session.id) } label: {
                                    SessionLabel(conversation: session, selected: isSelected, compact: true)
                                        .padding(.leading, 10)
                                        .padding(.vertical, 8)
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("skiff-history-session-" + session.id)

                                if !local {
                                    Button { requestDelete(session) } label: {
                                        Image(systemName: "trash")
                                            .font(.system(size: 16, weight: .medium))
                                            .foregroundStyle(SkiffTheme.muted)
                                            .frame(width: 44, height: 44)
                                            .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(p.text("删除会话", "Delete conversation") + " · " + session.displayTitle(chinese: p.chinese))
                                    .accessibilityIdentifier("skiff-history-delete-" + session.id)
                                }
                            }
                            .background(isSelected ? SkiffTheme.selectionBg : Color.clear,
                                        in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            .contextMenu {
                                if session.connector_kind != nil, session.closed_at == nil {
                                    Button(p.text("关闭会话", "Close conversation"), systemImage: "archivebox") {
                                        Task { _ = await state.closeConnectorConversation(session) }
                                    }
                                }
                                if !local {
                                    recoveryActions(session)
                                    Button(p.text("删除会话", "Delete conversation"), systemImage: "trash", role: .destructive) { requestDelete(session) }
                                }
                            }
                        }
                    }
                    .padding(.horizontal, 10)
                    .padding(.bottom, 16)
                }
            }
        }
        .alert(p.text("删除会话？", "Delete conversation?"), isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), presenting: deleting) { session in
            Button(p.text("删除", "Delete"), role: .destructive) { Task { await state.deleteConversation(session) } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { session in
            Text(state.deleteConfirmationMessage(session))
        }
    }

    private func requestDelete(_ session: Conversation) {
        if state.requiresDeleteConfirmation(session) { deleting = session }
        else { Task { await state.deleteConversation(session) } }
    }
    @ViewBuilder private func recoveryActions(_ session: Conversation) -> some View {
        if session.unread {
            Button(p.text("标为已读", "Mark as read"), systemImage: "envelope.open") { Task { await state.markConversationRead(session.id) } }
                .disabled(state.busy)
        }
        if state.canClearAttention(session) {
            Button(p.text("清除需要你", "Clear attention"), systemImage: "checkmark.circle") { Task { _ = await state.resetConversationState(session.id, needsYou: false) } }
                .disabled(state.busy)
        }
    }
}

struct MemberSkillPicker: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let bot: Bot
    @State private var selection: MemberSkillSelection
    @State private var search = ""
    init(bot: Bot, skills: [Skill], mounted: Set<String>) {
        self.bot = bot
        _selection = State(initialValue: MemberSkillSelection(skills: skills, mounted: mounted))
    }
    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(title: p.text("添加技能", "Add skills"), leading: {
                Button(p.text("取消", "Cancel")) { dismiss() }
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.muted)
            }, trailing: {
                Button(p.text("保存", "Save")) {
                    Task {
                        if await state.setBotSkills(botID: bot.id, adding: selection.additions, removing: selection.removals) { dismiss() }
                    }
                }
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(SkiffTheme.accentText)
                .disabled(state.busy)
            })

            SkiffSearchField(placeholder: p.text("搜索技能", "Search skills"),
                             text: $search,
                             clearLabel: p.text("清除搜索", "Clear search"),
                             identifier: "skiff-member-skill-search")
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
            SkiffHairlineDivider()

            let skills = MemberSkillSelection.filtered(state.workspace.skills, query: search)
            if skills.isEmpty {
                SkiffEmptyState(title: search.isEmpty ? p.text("暂无技能", "No skills") : p.text("暂无匹配技能", "No matching skills"),
                                symbol: search.isEmpty ? "sparkles" : "magnifyingglass")
            } else {
                ScrollView {
                    LazyVStack(spacing: 6) {
                        ForEach(skills) { skill in
                            let chosen = selection.selected.contains(skill.id)
                            Button {
                                selection.toggle(skill.id)
                            } label: {
                                HStack(spacing: 12) {
                                    VStack(alignment: .leading, spacing: 3) {
                                        Text(skill.name)
                                            .font(.system(size: 14, weight: .medium))
                                            .foregroundStyle(SkiffTheme.ink)
                                        if !skill.description.isEmpty {
                                            Text(skill.description)
                                                .font(.system(size: 12.5))
                                                .foregroundStyle(SkiffTheme.muted)
                                                .lineLimit(2)
                                        }
                                    }
                                    Spacer()
                                    Image(systemName: chosen ? "checkmark.circle.fill" : "circle")
                                        .font(.system(size: 18))
                                        .foregroundStyle(chosen ? SkiffTheme.accent : SkiffTheme.lineStrong)
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 11)
                                .linearPanel(chosen ? SkiffTheme.selected : SkiffTheme.card,
                                             radius: 10,
                                             border: chosen ? SkiffTheme.accent.opacity(0.45) : SkiffTheme.line)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .disabled(state.busy)
                            .accessibilityAddTraits(chosen ? .isSelected : [])
                            .accessibilityIdentifier("skiff-skill-option-" + skill.id)
                        }
                    }
                    .padding(14)
                }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .onChange(of: state.workspace.skills.map(\.id)) { _, _ in
            selection.reconcile(skills: state.workspace.skills, mounted: state.workspace.botDetails[bot.id]?.skills ?? [])
        }
        .onChange(of: state.workspace.botDetails[bot.id]?.skills) { _, mounts in
            selection.reconcile(skills: state.workspace.skills, mounted: mounts ?? [])
        }
        .interactiveDismissDisabled(state.busy)
        .presentationDetents([.large])
    }
}

@MainActor
final class MemberDeletionConfirmation: ObservableObject {
    enum Phase: Equatable { case waiting, deleting, completed, failed }
    let bot: Bot
    let chinese: Bool
    @Published var input = ""
    @Published private(set) var phase: Phase = .waiting
    @Published private(set) var failure: Error?
    init(bot: Bot, chinese: Bool) { self.bot = bot; self.chinese = chinese }
    var title: String { chinese ? "删除派派「\(bot.name)」" : "Delete Pai \"\(bot.name)\"" }
    var phrase: String { chinese ? "我确认删除\(bot.name)" : "I confirm deleting \(bot.name)" }
    var prompt: String { chinese ? "请在下方输入「\(phrase)」以确认删除" : "Type \"\(phrase)\" below to confirm" }
    var impact: String {
        chinese
            ? "删除后将永久清空该派派的全部记忆与配置、全部历史会话、会话内上传的图片与文件（同时释放云空间），以及项目关联与派派连接器。已创建的项目本身不会被删除，此操作不可撤销。"
            : "Permanently removes all memory and settings, conversation history, uploaded chat images and files (freeing cloud storage), plus project and connector links for this Pai. Existing projects are not deleted. This action cannot be undone."
    }
    var canDelete: Bool {
        !bot.protected && (phase == .waiting || phase == .failed) &&
            input.trimmingCharacters(in: .whitespacesAndNewlines) == phrase.trimmingCharacters(in: .whitespacesAndNewlines)
    }
    var deletingTitle: String { chinese ? "正在删除「\(bot.name)」…" : "Deleting \"\(bot.name)\"…" }
    var completedTitle: String { chinese ? "已受理" : "Accepted" }
    func confirm(in state: AppState) async -> Bool {
        guard canDelete, !state.busy else { return false }
        phase = .deleting; failure = nil
        if await state.deleteBot(bot) {
            phase = .completed
            return true
        }
        failure = state.error ?? SkiffError.invalidInput
        state.error = nil
        phase = .failed
        return false
    }
}

struct MemberDeletionSheet: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @StateObject private var confirmation: MemberDeletionConfirmation
    @FocusState private var focused: Bool

    init(bot: Bot, chinese: Bool) {
        _confirmation = StateObject(wrappedValue: MemberDeletionConfirmation(bot: bot, chinese: chinese))
    }

    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(title: confirmation.title, leading: {
                if confirmation.phase == .waiting || confirmation.phase == .failed {
                    Button(p.text("取消", "Cancel")) { dismiss() }
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.muted)
                }
            })

            switch confirmation.phase {
            case .waiting, .failed:
                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        Text(confirmation.impact)
                            .font(.system(size: 13.5))
                            .foregroundStyle(SkiffTheme.danger)
                            .lineSpacing(4)
                            .padding(14)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .linearPanel(SkiffTheme.dangerBg, radius: 10, border: SkiffTheme.danger.opacity(0.32))

                        VStack(alignment: .leading, spacing: 8) {
                            Text(confirmation.prompt)
                                .font(.system(size: 13.5, weight: .medium))
                                .foregroundStyle(SkiffTheme.ink)
                            SkiffInputFrame(focused: focused) {
                                TextField(confirmation.phrase, text: $confirmation.input,
                                          prompt: Text(confirmation.phrase).foregroundStyle(SkiffTheme.weak))
                                    .font(.system(size: 14.5))
                                    .foregroundStyle(SkiffTheme.ink)
                                    .textFieldStyle(.plain)
                                    .textInputAutocapitalization(.never)
                                    .autocorrectionDisabled()
                                    .focused($focused)
                                    .accessibilityIdentifier("skiff-member-delete-phrase")
                            }
                        }

                        if let failure = confirmation.failure {
                            Text(p.message(failure))
                                .font(.system(size: 13))
                                .foregroundStyle(SkiffTheme.danger)
                        }

                        Button(role: .destructive) {
                            Task { _ = await confirmation.confirm(in: state) }
                        } label: {
                            Text(p.text("删除", "Delete"))
                        }
                        .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: true))
                        .disabled(!confirmation.canDelete || state.busy)
                        .accessibilityIdentifier("skiff-member-delete-confirm")
                    }
                    .padding(18)
                    .frame(maxWidth: 500)
                    .frame(maxWidth: .infinity)
                }
                .scrollDismissesKeyboard(.interactively)
            case .deleting:
                VStack(spacing: 14) {
                    ProgressView().controlSize(.large).tint(SkiffTheme.muted)
                    Text(confirmation.deletingTitle).font(.system(size: 15, weight: .semibold)).foregroundStyle(SkiffTheme.ink)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .accessibilityIdentifier("skiff-member-deleting")
            case .completed:
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .animation(.easeInOut(duration: 0.2), value: confirmation.phase)
        .interactiveDismissDisabled(confirmation.phase == .deleting)
        .task(id: confirmation.phase) {
            guard confirmation.phase == .completed else { return }
            dismiss()
        }
        .presentationDetents([.large])
    }
}

struct MemberInformation: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @StateObject private var connectorPresentation = MemberConnectorPresentation()
    let initialBot: Bot
    var requestDeletion: ((Bot) -> Void)?
    var chooseConversation: (String) -> Void
    @State private var avatarSheet = false
    @State private var addSkill = false
    @State private var editField: ProfileField?
    private enum ProfileField: String, Identifiable {
        case name, summary
        var id: String { rawValue }
    }
    init(bot: Bot, requestDeletion: ((Bot) -> Void)? = nil, chooseConversation: @escaping (String) -> Void = { _ in }) {
        initialBot = bot
        self.requestDeletion = requestDeletion
        self.chooseConversation = chooseConversation
    }
    var bot: Bot { latest ?? initialBot }
    var mounts: Set<String> { state.workspace.botDetails[bot.id]?.skills ?? [] }
    var latest: Bot? { state.workspace.bots.first { $0.id == initialBot.id } }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                // Read-only member identity card with inline "..." action menu
                SkiffCard {
                    HStack(alignment: .top, spacing: 12) {
                        Button { avatarSheet = true } label: {
                            MemberAvatar(bot: bot, size: 64)
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(p.text("更换头像", "Change avatar"))
                        .accessibilityIdentifier("skiff-member-avatar")
                        .disabled(state.busy || bot.deleting_at != nil)

                        VStack(alignment: .leading, spacing: 4) {
                            HStack(alignment: .center, spacing: 6) {
                                Text(bot.displayName(chinese: p.chinese))
                                    .font(.system(size: 15.5, weight: .semibold))
                                    .foregroundStyle(SkiffTheme.ink)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .accessibilityIdentifier("skiff-member-name")
                                Spacer(minLength: 4)
                                if bot.deleting_at != nil {
                                    Text(p.text("删除中…", "Deleting…"))
                                        .font(.system(size: 12))
                                        .foregroundStyle(SkiffTheme.muted)
                                } else {
                                    Menu {
                                        Button(p.text("修改名称", "Rename"), systemImage: "pencil") { editField = .name }
                                        Button(p.text("编辑简介", "Edit summary"), systemImage: "text.alignleft") { editField = .summary }
                                        if !bot.protected {
                                            Divider()
                                            Button(p.text("删除", "Delete"), systemImage: "trash", role: .destructive) {
                                                if let requestDeletion { requestDeletion(bot) } else { state.memberDeletionRequest = bot }
                                            }.accessibilityIdentifier("skiff-member-delete")
                                        }
                                    } label: {
                                        Image(systemName: "ellipsis")
                                            .font(.system(size: 14, weight: .medium))
                                            .foregroundStyle(SkiffTheme.muted)
                                            .frame(width: 30, height: 30)
                                            .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(p.text("派派更多操作", "More Pai actions"))
                                    .accessibilityIdentifier("skiff-member-more")
                                    .disabled(state.busy)
                                }
                            }
                            if let summary = bot.summary, !summary.isEmpty {
                                Text(summary)
                                    .font(.system(size: 13))
                                    .foregroundStyle(SkiffTheme.muted)
                                    .fixedSize(horizontal: false, vertical: true)
                                    .accessibilityIdentifier("skiff-member-summary")
                            }
                        }
                    }
                }

                // Connectors
                MemberConnectorSection(presentation: connectorPresentation, botID: bot.id)

                // Skills
                VStack(alignment: .leading, spacing: 8) {
                    SkiffSectionHeader(p.text("技能", "Skills")) {
                        Button { addSkill = true } label: {
                            Image(systemName: "plus")
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(SkiffTheme.muted)
                                .frame(width: 24, height: 24)
                                .background(SkiffTheme.card, in: Circle())
                                .overlay { Circle().strokeBorder(SkiffTheme.line, lineWidth: 1) }
                                .frame(width: 36, height: 34, alignment: .trailing)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(p.text("添加技能", "Add skills"))
                        .accessibilityIdentifier("skiff-member-add-skills")
                        .padding(.trailing, 12)
                        .disabled(state.busy)
                    }
                    let selectedSkills = state.workspace.skills.filter { mounts.contains($0.id) }
                    SkiffGroupedCard {
                        if selectedSkills.isEmpty {
                            EmptySectionText(p.text("暂无技能", "No skills"))
                        } else {
                            ForEach(Array(selectedSkills.enumerated()), id: \.element.id) { index, skill in
                                if index > 0 { SkiffHairlineDivider() }
                                HStack(spacing: 10) {
                                    Image(systemName: "sparkles")
                                        .font(.system(size: 13))
                                        .foregroundStyle(SkiffTheme.muted)
                                    Text(skill.name)
                                        .font(.system(size: 13.5, weight: .medium))
                                        .foregroundStyle(SkiffTheme.ink)
                                    Spacer()
                                    Button(role: .destructive) {
                                        Task { _ = await state.setBotSkill(botID: bot.id, skillID: skill.id, mounted: false) }
                                    } label: {
                                        Image(systemName: "minus.circle")
                                            .font(.system(size: 15))
                                            .foregroundStyle(SkiffTheme.muted)
                                            .frame(width: 34, height: 34)
                                            .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .disabled(state.busy)
                                    .accessibilityLabel(p.text("移除技能", "Remove skill"))
                                    .accessibilityIdentifier("skiff-member-remove-skill-" + skill.id)
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 6)
                            }
                        }
                    }
                }

                // Projects
                VStack(alignment: .leading, spacing: 8) {
                    SkiffSectionHeader(p.text("参与的项目", "Projects"))
                    let relations = state.workspace.bots.first(where: { $0.id == bot.id })?.project_relations ?? []
                    SkiffGroupedCard {
                        if relations.isEmpty {
                            EmptySectionText(p.text("暂无项目", "No projects"))
                        } else {
                            ForEach(Array(relations.enumerated()), id: \.element.id) { index, relation in
                                if index > 0 { SkiffHairlineDivider() }
                                NavigationLink {
                                    WorkspaceDetail(area: .projects,
                                                    id: relation.kind == "project_group" ? "group:" + relation.entity_id : relation.entity_id,
                                                    showsBackButton: true)
                                } label: {
                                    SkiffSurfaceRow(title: relation.code + " " + relation.name,
                                                    subtitle: relation.relation_description,
                                                    chevron: true)
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }
                }
            }
            .padding(14)
        }
        .accessibilityIdentifier("skiff-member-info-scroll")
        .modifier(MemberConnectorManagement(presentation: connectorPresentation, botID: bot.id, choose: chooseConversation))
        .onChange(of: latest) { _, next in if next == nil { dismiss() } }
        .fullScreenCover(item: $editField) { field in
            MemberProfileDialog(bot: bot, editingName: field == .name)
                .presentationBackground(.clear)
        }
        .sheet(isPresented: $avatarSheet) {
            VStack(spacing: 0) {
                SkiffSheetHeader(title: p.text("选择头像", "Choose avatar"), leading: {
                    Button(p.text("取消", "Cancel")) { avatarSheet = false }
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.muted)
                })
                ScrollView {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 76), spacing: 10)], spacing: 10) {
                        ForEach(Array(SoftAvatarCatalog.shared.choices(ella: bot.protected, pool: state.avatarPool).enumerated()), id: \.element.id) { index, asset in
                            let isCurrent = bot.softAvatarID == asset.id
                            Button {
                                var changed = bot
                                changed.avatar = asset.id; changed.avatar_file_id = asset.file_id; changed.avatar_filename = asset.filename
                                Task { if await state.saveBotProfile(changed, baseline: bot) { avatarSheet = false } }
                            } label: {
                                BotAvatar(avatarID: asset.id, size: 76, selected: isCurrent)
                                    .overlay(alignment: .bottomTrailing) {
                                        if isCurrent {
                                            Image(systemName: "checkmark")
                                                .font(.system(size: 10, weight: .semibold))
                                                .foregroundStyle(.white)
                                                .frame(width: 18, height: 18)
                                                .background(SkiffTheme.accent, in: Circle())
                                                .padding(3)
                                                .accessibilityHidden(true)
                                        }
                                    }
                            }
                            .buttonStyle(.plain)
                            .disabled(state.busy)
                            .accessibilityLabel(p.text("头像", "Avatar") + " \(index + 1), " +
                                (p.chinese ? SoftAvatarCatalog.shared.name(asset.id) : asset.id.dropFirst(7).replacingOccurrences(of: "-", with: " ").capitalized))
                            .accessibilityAddTraits(isCurrent ? .isSelected : [])
                            .accessibilityIdentifier("skiff-avatar-option-" + asset.id)
                        }
                    }
                    .padding(18)
                }
            }
            .background(SkiffTheme.canvas.ignoresSafeArea())
            .task { await state.loadAvatars() }
        }
        .sheet(isPresented: $addSkill) {
            MemberSkillPicker(bot: bot, skills: state.workspace.skills, mounted: mounts)
        }
    }
}

private struct MemberProfileDialog: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool
    let bot: Bot
    let editingName: Bool
    @State private var text = ""
    @State private var error = ""
    @State private var saving = false
    var title: String { editingName ? p.text("修改名称", "Rename") : p.text("编辑简介", "Edit summary") }

    var body: some View {
        ZStack {
            SkiffTheme.scrim
                .ignoresSafeArea()
                .onTapGesture { if !saving { dismiss() } }
            VStack(alignment: .leading, spacing: 14) {
                Text(title)
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                if editingName {
                    SkiffInputFrame(focused: focused) {
                        TextField(p.text("名称", "Name"), text: $text,
                                  prompt: Text(p.text("名称", "Name")).foregroundStyle(SkiffTheme.weak))
                            .font(.system(size: 15))
                            .foregroundStyle(SkiffTheme.ink)
                            .textFieldStyle(.plain)
                            .focused($focused)
                            .onSubmit(save)
                            .accessibilityIdentifier("skiff-edit-member-name")
                    }
                } else {
                    TextEditor(text: $text)
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.ink)
                        .scrollContentBackground(.hidden)
                        .padding(8)
                        .frame(height: 100)
                        .focused($focused)
                        .background(SkiffTheme.input, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .overlay {
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .strokeBorder(focused ? SkiffTheme.lineStrong : SkiffTheme.line, lineWidth: 1)
                        }
                        .accessibilityIdentifier("skiff-edit-member-summary")
                    Text("\(text.count)/120")
                        .font(.system(size: 11.5))
                        .monospacedDigit()
                        .foregroundStyle(text.count > 120 ? SkiffTheme.danger : SkiffTheme.muted)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                }
                if !error.isEmpty {
                    Text(error).font(.system(size: 12.5)).foregroundStyle(SkiffTheme.danger)
                }
                HStack(spacing: 8) {
                    Spacer()
                    SkiffSecondaryButton(title: p.text("取消", "Cancel"), compact: true) { dismiss() }
                    SkiffPrimaryButton(title: p.text("保存", "Save"), busy: saving, compact: true, action: save)
                        .disabled(state.busy)
                }
            }
            .padding(20)
            .frame(maxWidth: 380)
            .skiffFloating(radius: 14)
            .padding(20)
            .disabled(saving)
            .accessibilityAddTraits(.isModal)
        }
        .onAppear { text = editingName ? bot.displayName(chinese: p.chinese) : bot.summary ?? ""; focused = true }
        .onChange(of: text) { _, _ in error = "" }
    }

    private func save() {
        guard !saving, !state.busy else { return }
        let value = editingName ? text.trimmingCharacters(in: .whitespacesAndNewlines) : text
        guard editingName ? (!value.isEmpty && value.count <= 60) : value.count <= 120 else {
            error = editingName ? p.text("名称不能为空，最多 60 字。", "Enter a name of up to 60 characters.") : p.text("简介最多 120 字。", "Summary can contain up to 120 characters.")
            return
        }
        let current = state.workspace.bots.first { $0.id == bot.id } ?? bot
        var changed = current
        if editingName { changed.name = value } else { changed.summary = value }
        if value == (editingName ? current.displayName(chinese: p.chinese) : current.summary ?? "") { dismiss(); return }
        saving = true
        Task {
            if await state.saveBotProfile(changed, baseline: current) { dismiss() }
            saving = false
        }
    }
}
