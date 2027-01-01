import SwiftUI
import Combine
import PhotosUI
import UniformTypeIdentifiers

struct MainSessionLoader: View {
    @EnvironmentObject private var state: AppState
    let bot: String
    let choose: (String) -> Void
    var body: some View {
        CenteredPanel { ProgressView() }
            .recoveringRead(id: bot) {
                if state.mainSession(bot) == nil { await state.loadRecentTopics(bot) }
                guard !Task.isCancelled, let main = state.mainSession(bot) else { return false }
                choose(main.id)
                return true
            }
    }
}

private struct SystemNoticePill: View {
    let update: MemoryUpdate?
    let chinese: Bool

    var body: some View {
        let detail = update?.label(chinese: chinese) ?? (chinese ? "已整理较早对话上下文" : "Earlier context summarized")
        let summary = update?.summary(chinese: chinese) ?? detail
        ViewThatFits(in: .horizontal) {
            Text(update?.allKinds == true ? summary : detail).fixedSize()
            Text(summary).fixedSize(horizontal: false, vertical: true)
        }
        .font(.caption.monospacedDigit())
        .multilineTextAlignment(.center)
        .foregroundStyle(LinearStyle.adaptive(dark: 0xB4BAC4, light: 0x5E6470))
        .frame(minHeight: 18)
        .padding(.horizontal, 11)
        .padding(.vertical, 4)
        .background(LinearStyle.adaptive(dark: 0x23252A, light: 0xEEF0F3), in: Capsule())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(detail)
        .frame(maxWidth: .infinity)
        .padding(.vertical, -3)
    }
}

struct ChatTimelineLayout: Equatable, Sendable {
    let viewportHeight: CGFloat
    let contentHeight: CGFloat
    let bottomY: CGFloat
    var rows = 0
    var updates = 0

    var outsideViewport: Bool {
        viewportHeight > 0 && contentHeight > 0 && (bottomY <= 0 || bottomY - contentHeight >= viewportHeight)
    }

    var distanceToBottom: CGFloat { max(0, bottomY - viewportHeight) }
    var isNearBottom: Bool { distanceToBottom <= 64 }
    // Lazy rows can shrink, leaving empty space below the last message after a resize.
    var canScrollToBottom: Bool { contentHeight > viewportHeight + 1 && abs(bottomY - viewportHeight) > 1 }

    func sameSize(as other: Self) -> Bool {
        abs(contentHeight - other.contentHeight) < 0.5 && abs(viewportHeight - other.viewportHeight) < 0.5
    }
}

/// An IME resize or a growing reply changes layout, not the reader's scroll intent.
struct ChatTimelineFollow {
    private(set) var follows = true
    private(set) var layout: ChatTimelineLayout?
    private var interaction: Interaction = .idle
    private var settlingNotice = false

    private enum Interaction { case idle, dragging, legacyMomentum }

    var dragging: Bool { interaction == .dragging }
    var mayFollow: Bool { follows && !dragging }
    var shouldScroll: Bool { mayFollow && layout?.canScrollToBottom == true }

    mutating func update(_ newLayout: ChatTimelineLayout) -> Bool {
        guard newLayout.viewportHeight > 0 else { return false }
        let sizeChanged = layout.map { !newLayout.sameSize(as: $0) } ?? true
        let moved = layout.map { abs(newLayout.bottomY - $0.bottomY) >= 0.5 } ?? false
        // LazyVStack first estimates a notice at normal row height, then shrinks it.
        settlingNotice = layout.map {
            $0.rows == newLayout.rows && $0.viewportHeight == newLayout.viewportHeight &&
                ($0.updates != newLayout.updates || (settlingNotice && newLayout.contentHeight <= $0.contentHeight))
        } ?? false
        layout = newLayout
        if interaction == .dragging || (interaction == .legacyMomentum && !sizeChanged && moved) {
            follows = newLayout.isNearBottom
        }
        // Re-estimating lazy rows can shift the offset after the content size
        // has settled. Only correct offset-only changes outside user motion.
        return !settlingNotice && (sizeChanged || (interaction == .idle && moved)) && shouldScroll
    }

    mutating func beginUserScroll() { interaction = .dragging }

    @discardableResult
    mutating func endUserScroll(legacyMomentum: Bool = false) -> Bool {
        guard dragging else { return false }
        if let layout { follows = layout.isNearBottom }
        interaction = legacyMomentum ? .legacyMomentum : .idle
        // The final size change can arrive during deceleration, with no
        // further geometry callback until the next token.
        return !legacyMomentum && !settlingNotice && shouldScroll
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

struct ChatReadingPosition: Equatable {
    let row: String
    let point: UnitPoint
    let layout: ChatTimelineLayout?

    // Before a lazy stack has measured the target, start at the previous
    // relative offset. The measured row below is authoritative.
    var initialOffset: UnitPoint? {
        guard let layout, layout.contentHeight > layout.viewportHeight else { return nil }
        let range = layout.contentHeight - layout.viewportHeight
        return UnitPoint(x: 0.5, y: max(0, min(1, 1 - layout.distanceToBottom / range)))
    }
}

private struct ChatRowMeasurement: Equatable, Sendable {
    let top: CGFloat
    let span: CGFloat
    let centered: Bool
}

// One lifetime per topic history. A window can outlive its transcript, and
// SwiftUI can keep several pages alive while transferring a single window.
@MainActor
final class ChatReadingScope {
    private let windows = NSHashTable<TabletChatWindow>.weakObjects()
    private let readers = NSHashTable<ChatBottomScroll>.weakObjects()
    private(set) var valid = true

    func track(_ scroll: ChatBottomScroll, in window: TabletChatWindow?) {
        readers.add(scroll)
        if let window { windows.add(window) }
    }

    func invalidate(_ id: String) {
        valid = false
        for window in windows.allObjects { window.forget(id) }
        for reader in readers.allObjects where reader.sessionID == id {
            reader.resume(id)
            reader.close(id)
        }
    }
}

// Each workbench owns its reading positions, even when two windows share AppState.
@MainActor
final class TabletChatWindow {
    private weak var active: ChatBottomScroll?
    private var positions: [String: ChatReadingPosition] = [:]

    fileprivate func forget(_ id: String) { positions[id] = nil }

    func willReflow() { active?.willReflow() }

    func save(_ scroll: ChatBottomScroll, session: String) {
        guard active === scroll, scroll.sessionID == session else { return }
        // SwiftUI may keep this page alive and remeasure it while the
        // next tab appears. Protect the live offset as well as the snapshot.
        scroll.willReflow()
        positions[session] = scroll.position
    }

    func resize() {
        if let active, let id = active.sessionID { save(active, session: id) }
        active = nil
    }

    func attach(_ scroll: ChatBottomScroll, session: String?, searching: Bool = false) {
        // A new tab can appear before the old scroll view disappears.
        if active !== scroll || scroll.sessionID != session { resize() }
        active = scroll
        guard scroll.sessionID != session else { return }
        scroll.close()
        guard let session, !searching, let position = positions[session] else { return }
        scroll.open(session, followLatest: false)
        scroll.prepare(position)
    }
}

extension EnvironmentValues {
    @Entry var tabletChatWindow: TabletChatWindow?
    @Entry fileprivate var chatPhoto: Binding<BotChat.Photo?>?
    @Entry fileprivate var chatDocument: Binding<Attachment?>?
    @Entry var chatResults: ChatResults?
    @Entry fileprivate var taskLink: Binding<String?>?
    @Entry fileprivate var mediaMessage: ChatMessage?
}

@MainActor
final class ChatBottomScroll {
    var readingAnchor: String?
    private(set) var sessionID: String?
    var readingPoint = UnitPoint.center
    private var pendingPosition: ChatReadingPosition?
    private var restoring: ChatReadingPosition?
    private var corrected = false
    private var viewportWidth: CGFloat = 0

    var position: ChatReadingPosition? {
        guard readingHistory else { return nil }
        return pendingPosition ?? restoring ?? readingAnchor.map {
            ChatReadingPosition(row: $0, point: readingPoint, layout: follow.layout)
        }
    }

    fileprivate func prepare(_ position: ChatReadingPosition) {
        readingAnchor = position.row
        readingPoint = position.point
        pendingPosition = position
    }

    // The list resizes the same transcript in place. Pin the intended
    // row before reflow can report a different center, until the next gesture.
    func willReflow() {
        guard !dragging, pendingPosition == nil, let position else { return }
        restoring = position
    }

    var readingChanged: ((String, Bool) -> Void)?
    private var follow = ChatTimelineFollow() {
        didSet {
            if let sessionID, oldValue.follows != follow.follows { readingChanged?(sessionID, !follow.follows) }
        }
    }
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
        readingAnchor = nil
        readingPoint = .center
        follow = ChatTimelineFollow()
    }

    func suspend(_ id: String) {
        guard sessionID == id else { return }
        follow.endUserScroll()
        let saved = position
        cancel()
        pendingPosition = saved
    }

    func appeared(_ id: String, openingRow: String? = nil,
                  restore: (String, UnitPoint) -> Void, scroll: () -> Void) {
        guard !dragging, sessionID == nil || sessionID == id else { return }
        if let openingRow {
            open(id, followLatest: false)
            pause(id)
            restore(openingRow, .center)
            return
        }
        guard sessionID == id else { return }
        if follow.mayFollow {
            scroll()
        } else if let saved = pendingPosition {
            restorePosition(saved, restore: restore)
        }
    }

    private func cancel() {
        task?.cancel()
        task = nil
        pendingPosition = nil
        restoring = nil
        corrected = false
    }

    func beginUserScroll(_ id: String) {
        guard sessionID == id else { return }
        cancel()
        follow.beginUserScroll()
    }

    func endUserScroll(_ id: String, legacyMomentum: Bool, scroll: @escaping () -> Void) {
        guard sessionID == id, follow.endUserScroll(legacyMomentum: legacyMomentum) else { return }
        request(id, scroll: scroll)
    }

    func pause(_ id: String) {
        guard sessionID == id else { return }
        cancel()
        follow.pause()
    }

    func resume(_ id: String) {
        guard sessionID == id else { return }
        cancel()
        follow.resume()
    }

    var readingHistory: Bool { !follow.follows }
    var dragging: Bool { follow.dragging }

    func resized(_ id: String, width: CGFloat, restore: (String, UnitPoint) -> Void,
                 scroll: @escaping () -> Void) {
        let previous = viewportWidth
        viewportWidth = width
        guard previous > 0, previous != width, sessionID == id else { return }
        if follow.mayFollow {
            scroll()
            request(id, replacing: true, scroll: scroll)
        } else if let restoring {
            // The first width can belong to an intermediate navigation layout.
            corrected = false
            restore(restoring.row, restoring.point)
        }
    }

    private func restorePosition(_ saved: ChatReadingPosition, restore: (String, UnitPoint) -> Void) {
        cancel()
        restoring = saved
        readingAnchor = saved.row
        readingPoint = saved.point
        restore(saved.row, saved.point)
    }

    func observe(_ id: String, row: String, top: CGFloat, span: CGFloat, centered: Bool,
                 restore: (String, UnitPoint) -> Void) {
        guard sessionID == id, pendingPosition == nil else { return }
        if let target = restoring {
            // A temporary center row must not replace the reader's intended row.
            // Reconcile the actual row, including an offscreen eager last reply.
            guard target.row == row else { return }
            if abs(top - span * target.point.y) <= 1 {
                corrected = false
            } else if !corrected {
                corrected = true
                restore(row, target.point)
            }
            return
        }
        guard centered else { return }
        readingAnchor = row
        readingPoint = UnitPoint(x: 0.5, y: abs(span) < 1 ? 0.5 : min(1, max(0, top / span)))
    }

    func update(_ layout: ChatTimelineLayout, session id: String, scroll: @escaping () -> Void) {
        guard sessionID == id else { return }
        let previous = follow.layout
        let shouldScroll = follow.update(layout)
        if let saved = restoring?.layout, saved.rows != layout.rows || saved.updates != layout.updates {
            cancel()
        } else if let previous, !previous.sameSize(as: layout) {
            corrected = false
        }
        guard shouldScroll else { return }
        if previous?.rows != layout.rows || !layout.isNearBottom {
            cancel()
            scroll()
            return
        }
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
    let initialOffset: UnitPoint?
    @State var readingAnchor: String?

    func body(content: Content) -> some View {
        if #available(iOS 18.0, *) {
            content.scrollPosition(id: $readingAnchor)
                .defaultScrollAnchor(initialOffset, for: .initialOffset)
                .onScrollPhaseChange { _, phase in
                    switch phase {
                    case .interacting, .decelerating: begin()
                    case .idle: end(false)
                    default: break
                    }
                }
        } else {
            content.scrollPosition(id: $readingAnchor)
                .simultaneousGesture(DragGesture(minimumDistance: 8)
                    .updating($legacyDragging) { _, dragging, _ in dragging = true })
                .onChange(of: legacyDragging) { _, dragging in
                    if dragging { begin() } else { end(true) }
                }
        }
    }
}

enum ComposerAction: Equatable {
    case idle, send, stop(String)

    init(turn: String?, text: String, hasAttachments: Bool) {
        if hasAttachments || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { self = .send }
        else if let turn { self = .stop(turn) }
        else { self = .idle }
    }
}

// Only the composer and its list previews subscribe to edits within a draft.
struct DraftContent<Content: View>: View {
    @ObservedObject var input: AppState.DraftText
    @ViewBuilder var content: () -> Content
    var body: some View { content() }
}

struct BotChat: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @Environment(\.tabletChatWindow) private var tabletWindow
    @Environment(\.verticalSizeClass) private var verticalSize
    @Environment(\.chatObscured) private var obscured
    var bot: Bot
    var requestedSession: String?
    var startNewSession = false
    var showsConversationToolbar = true
    var openTopic: ((String) -> Void)?
    var showsBackButton = false
    @State private var selected: String?
    fileprivate struct Photo: Identifiable {
        let id: String
        let title: String
        let image: CGImage
        let filename: String
        let original: () async throws -> Data
    }
    @State private var resource: ResourceRoute?
    @State private var document: Attachment?
    @State private var photo: Photo?
    @State private var streamed = VisibleReplies()
    @State private var photoZoom = PreviewZoom()
    @Environment(\.workbenchDetails) private var workbenchDetails
    @State private var detailsSheet = false
    private struct ChatTask: Identifiable {
        let task: WorkspaceTask
        var activityID: String?
        var id: String { task.id }
    }
    @State private var runningTask: ChatTask?
    @State private var linkedCode: String?
    @State private var questionCursor: String?
    @State private var searchHighlight: SearchMessageJump?
    @State private var openingJump: SearchMessageJump?
    @State private var showPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    @State private var importing = false
    @State private var camera = false
    @State private var preparing = false
    @State private var pickerScope: AppState.UploadSelection?
    @State private var visible = false
    @State private var activationOwner = UUID()
    @State private var hasAppeared = false
    @State private var today = Calendar.current.startOfDay(for: .now)
    @State private var bottomScroll = ChatBottomScroll()
    @State private var scrollRequest = 0
    @State private var timelineOrigin = 0
    @State private var composerFocused = false
    @State private var mention: ComposerMention?
    @State private var highlighted = 0
    @State private var composerRef = TabletComposer.Reference()

    var current: Conversation? { state.chatConversation(selected) }
    var sessions: [Conversation] { state.conversations(for: bot.id) }
    var drafts: [AppState.PendingAttachment] { state.drafts(for: selected) }
    static func showsComposer(for conversation: Conversation?) -> Bool { conversation != nil && conversation?.closed_at == nil && conversation?.archived != true }
    private var draft: Binding<String> {
        let sessionID = selected
        return Binding(get: { state.draftText(for: sessionID) },
                       set: { value in if let sessionID { state.composerTyping(sessionID); state.setDraftText(value, sessionID: sessionID) } })
    }
    private var composerAction: ComposerAction {
        ComposerAction(turn: current.flatMap { state.activeReply(in: $0) },
                       text: state.draftText(for: selected), hasAttachments: !drafts.isEmpty)
    }
    var canSend: Bool {
        if let hosts = state.hosts, !hosts.canChat(bot.id, display: true) { return false }
        guard let current, Self.showsComposer(for: current), current.deleting_at == nil else { return false }
        return !preparing && !state.sending(selected) && !state.blocksFirstSend(selected) &&
        !drafts.contains { $0.pending || $0.attachment?.deleting == true } && composerAction == .send
    }
    private var headerTitle: String {
        [bot.displayName(chinese: p.chinese), current?.channelLabel(p)].compactMap { $0 }.joined(separator: " · ")
    }

    private var navigationBackground: Visibility {
        if #available(iOS 26.0, *) { return .automatic }
        return showsConversationToolbar ? .hidden : .automatic
    }

    private var inlinePortrait: Bool {
        if #available(iOS 26.0, *) { return verticalSize != .compact }
        return false
    }

    private var portrait: some View {
        ChatPortrait(bot: bot, paused: obscured || detailsSheet || workbenchDetails?.wrappedValue != nil || runningTask != nil || photo != nil ||
                     camera || showPhotos || importing, size: 42)
            .accessibilityLabel(headerTitle)
    }

    var body: some View {
        VStack(spacing: 0) {
            Group {
                if let current {
                    if current.window != nil || !state.outbox(for: current).isEmpty || current.messages.contains(where: { !$0.system || $0.isSystemNotice }) || replying || state.liveChatStreams.message(for: current.id) != nil {
                        let scope = state.topics.readingScope(current.id)
                        messageList(current, scope: scope).id(ObjectIdentifier(scope))
                            .environment(\.taskLink, $linkedCode)
                            .task(id: linkedCode) {
                                guard let code = linkedCode else { return }
                                let task = await state.linkedTask(code)
                                guard !Task.isCancelled, linkedCode == code else { return }
                                linkedCode = nil
                                if let task, selected == current.id { runningTask = ChatTask(task: task) }
                            }
                    } else {
                        RiverEmptyState(scene: .call, title: p.text("开始一段新对话", "Start a conversation"))
                    }
                } else {
                    if requestedSession == nil {
                        MainSessionLoader(bot: bot.id, choose: choose)
                    } else {
                        SkiffEmptyState(title: p.text("无法打开对话", "Chat unavailable"), symbol: "bubble.left")
                    }
                }
            }
            .overlay(alignment: .bottom) {
                if Self.showsComposer(for: current) { activityOverlay }
            }
            if let current, let window = current.window {
                HStack(spacing: 8) {
                    if let before = window.before, !before.isEmpty {
                        Button(p.text("更早", "Earlier")) { page(current.id, before: before) }
                            .frame(minWidth: 52, minHeight: 44)
                    }
                    if let after = window.after, !after.isEmpty {
                        Button(p.text("后续", "Newer")) { page(current.id, after: after) }
                            .frame(minWidth: 52, minHeight: 44)
                    }
                    Button {
                        Task {
                            do {
                                try await state.showLatest(current.id)
                                if selected == current.id { revealLatestReply() }
                            } catch is CancellationError { return }
                            catch { state.error = error }
                        }
                    } label: {
                        Text(p.text("回到最新", "Back to latest") + (current.unread ? " · " + String(current.unread_count) : ""))
                            .frame(minHeight: 44)
                    }.accessibilityIdentifier("skiff-history-latest")
                }
                .font(.footnote).buttonStyle(.borderless)
            }
            if let current, current.archived {
                ArchivedTopicBar(row: current).id(current.id)
            } else if Self.showsComposer(for: current) {
                if let uploadError = state.fileUploadError(selected) {
                    Text(uploadError)
                        .font(.system(size: 12)).foregroundStyle(SkiffTheme.danger)
                        .frame(maxWidth: 720, alignment: .leading).padding(.horizontal, 16)
                        .accessibilityIdentifier("skiff-chat-file-upload-error")
                }
                if !drafts.isEmpty { draftBar }
                DraftContent(input: state.draftInput(for: selected) ?? AppState.DraftText()) { composer }
                    .task(id: state.draftFocusRequest?.targetDraftID == selected ? state.draftFocusRequest?.token : nil) {
                        guard let request = state.draftFocusRequest, request.targetDraftID == selected else { return }
                        // Wait for the selected draft composer to enter the focus tree.
                        await Task.yield()
                        guard !Task.isCancelled, visible, state.consumeDraftFocus(request, selected: selected) else { return }
                        composerFocused = true
                    }
            }
        }
        .chatTopBar(enabled: showsConversationToolbar) {
            VStack(spacing: 0) {
                if !inlinePortrait {
                    // Shorter bars need a little room below the native controls.
                    Color.clear.frame(height: verticalSize == .compact ? 15 : 5)
                        .overlay(alignment: .bottom) { portrait }
                        .allowsHitTesting(false)
                }
                if let current {
                    SessionTabBar(active: SessionTab(botID: bot.id, sessionID: current.id), choose: choose)
                }
            }
            .frame(maxWidth: .infinity)
        }
        .onChange(of: selected) { streamed = VisibleReplies(); photo = nil; resource = nil; document = nil; linkedCode = nil }
        .onChange(of: state.draftGeneration) { streamed = VisibleReplies(); photo = nil; resource = nil; document = nil; linkedCode = nil; runningTask = nil }
        .onChange(of: current?.history_cleared_through) { streamed = VisibleReplies() }
        .sheet(item: $runningTask) { task in
            // The chat already lives inside the selected tab's navigation stack.
            // Keep this detail independent of changes to that tab's selection.
            NavigationStack {
                TaskDetail(initial: task.task, source: selected, activityID: task.activityID)
                    .toolbar {
                        ToolbarItem(placement: .topBarTrailing) {
                            SkiffSheetButton(.close) { runningTask = nil }
                        }
                    }
            }
            .skiffSheetNavigation()
        }
        .navigationTitle(showsConversationToolbar && inlinePortrait ? headerTitle : "")
        .navigationBarTitleDisplayMode(.inline)
        .toolbarBackground(navigationBackground, for: .navigationBar)
        .toolbar {
            if showsConversationToolbar && inlinePortrait {
                ToolbarItem(placement: .principal) {
                    // Align the 47 pt drawing slot with the safe top of the native 44 pt controls.
                    portrait.frame(height: 44, alignment: .top)
                }
            }
            ToolbarItemGroup(placement: .topBarTrailing) {
                if showsConversationToolbar {
                    Button(p.text("派派详情", "Pai Details"), systemImage: "ellipsis") {
                        bottomScroll.willReflow()
                        if let workbenchDetails {
                            workbenchDetails.wrappedValue = PaiDetailsTarget(botID: bot.id, sessionID: selected)
                        } else { detailsSheet = true }
                    }
                    .accessibilityIdentifier("skiff-chat-member-details")
                }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .sheet(isPresented: $detailsSheet) {
            PaiDetailsSheet(bot: bot, session: selected, columns: false) { id in
                choose(id)
                detailsSheet = false
            }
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
            guard Self.showsComposer(for: current) else { return false }
            addProviders(providers); return true
        }
        .onAppear {
            today = Calendar.current.startOfDay(for: .now)
            visible = true
            if hasAppeared {
                choose(selected)
            } else {
                hasAppeared = true
                choose(requestedSession ?? state.initialChat(for: bot.id))
            }
        }
        .onDisappear {
            // A native full-screen cover hides the presenting view without leaving its conversation.
            guard resource == nil, document == nil, photo == nil else { return }
            visible = false
            if let selected {
                let preserve = camera || showPhotos || importing || detailsSheet || workbenchDetails?.wrappedValue != nil
                if !preserve {
                    streamed = VisibleReplies()
                    state.invalidateUpload(sessionID: selected)
                }
                state.cancelDraftFocus(for: selected)
                state.leaveConversation(selected, owner: activationOwner, preserveComposer: preserve)
            }
        }
        .onChange(of: current?.id) { old, currentID in
            guard let old, selected == old, currentID == nil else { return }
            choose(state.mainSession(bot.id)?.id)
        }
        .onChange(of: current?.topic_status == "active" ? current?.id : nil) { archived, _ in
            guard let archived, archived == selected, current?.archived == true,
                  let main = state.mainSession(bot.id) else { return }
            if let openTopic { openTopic(main.id) } else { choose(main.id) }
        }
        .task(id: "\(selected ?? "")/\(state.topics.changes[bot.id, default: 0])") {
            guard let selected else { return }
            do { try await Task.sleep(for: .milliseconds(140)) } catch { return }
            await state.refreshOpenTopic(bot.id, id: selected)
        }
        .task(id: today) {
            guard let midnight = Calendar.current.dateInterval(of: .day, for: today)?.end else { return }
            try? await Task.sleep(for: .seconds(max(0, midnight.timeIntervalSinceNow)))
            if !Task.isCancelled { today = Calendar.current.startOfDay(for: .now) }
        }
        .onReceive(NotificationCenter.default.publisher(for: UIApplication.significantTimeChangeNotification)
            .merge(with: NotificationCenter.default.publisher(for: UIApplication.didBecomeActiveNotification))) { _ in
            today = Calendar.current.startOfDay(for: .now)
        }
        .onChange(of: phase == .active && !obscured) { _, onScreen in
            if let selected {
                if onScreen && visible { activateIfVisible(selected) }
                else { state.leaveConversation(selected, owner: activationOwner, preserveComposer: true) }
            }
        }
        .onChange(of: state.media.generation) { _, _ in photo = nil; document = nil; resource = nil }
        .fullScreenCover(item: $resource) { ResourcePage(route: $0) }
        .fullScreenCover(item: $document) { AttachmentPage(item: $0) }
        .fullScreenCover(item: $photo, onDismiss: { photoZoom = PreviewZoom() }) { item in
            NavigationStack {
                ZoomedRaster(image: item.image, zoom: $photoZoom)
                    .accessibilityLabel(item.title)
                    .background(SkiffTheme.canvas.ignoresSafeArea())
                    .navigationTitle(Text(verbatim: item.title))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .topBarTrailing) {
                            DownloadFile(name: item.filename, read: item.original)
                        }
                        ToolbarItem(placement: .cancellationAction) {
                            Button(p.text("退出全屏", "Exit full screen"), systemImage: "arrow.down.right.and.arrow.up.left") {
                                photo = nil
                            }.keyboardShortcut(.cancelAction)
                        }
                    }
                    .accessibilityAction(.escape) { photo = nil }
            }
        }
    }

    private func choose(_ id: String?) {
        if selected != id {
            questionCursor = nil
            searchHighlight = nil
            openingJump = state.searchMessageJump?.sessionID == id ? state.searchMessageJump : nil
            if let old = selected {
                state.invalidateUpload(sessionID: old)
                state.cancelDraftFocus(for: old)
                state.leaveConversation(old, owner: activationOwner)
            }
        }
        selected = id
        if let id { state.revealConversation(id) }
        state.topics.attachReader(bottomScroll, in: tabletWindow, session: id, searching: state.searchMessageJump?.sessionID == id)
        if let id, visible && phase == .active { activateIfVisible(id) }
    }
    private func activateIfVisible(_ id: String) {
        guard visible, !obscured, selected == id, phase == .active else { return }
        bottomScroll.readingChanged = { [weak state, activationOwner] session, earlier in
            state?.setReadingEarlier(earlier, session: session, owner: activationOwner)
        }
        state.selectVisibleConversation(id, owner: activationOwner,
                                        readingEarlier: bottomScroll.sessionID == id && bottomScroll.readingHistory)
        Task { [state, activationOwner] in await state.readVisibleConversation(id, owner: activationOwner) }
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

    private func selectReply(_ message: ChatMessage, in session: Conversation) {
        guard let target = message.replyTarget, selected == session.id, Self.showsComposer(for: current) else { return }
        state.selectReply(target, in: session.id)
        questionCursor = target.question ? target.id : nil
        composerRef.editor?.becomeFirstResponder()
    }

    private func locateQuestion(_ questions: [ChatMessage]) {
        guard let session = current, !questions.isEmpty else { return }
        let index = questions.firstIndex { $0.id == questionCursor } ?? -1
        let message = questions[(index + 1) % questions.count]
        questionCursor = message.id
        if !state.hasDraftText(draft.wrappedValue), drafts.isEmpty {
            state.selectReply(message.replyTarget, in: session.id)
        } else if state.replyDrafts[session.id]?.id != message.id {
            state.showLocalToast(zh: "已保留草稿。点回复可切换引用", en: "Draft kept. Tap Reply to change the quote.",
                                 resourceType: "session", resourceID: session.id, informational: true)
        }
        state.searchMessageJump = .init(sessionID: session.id, messageID: message.id)
    }

    @ViewBuilder private func questionBadge(_ message: ChatMessage, in session: Conversation) -> some View {
        if message.replyQuestion, message.card_status == "confirmed" {
            let answer = session.visibleHistory.answers[message.id]
            Button {
                if let answer { state.searchMessageJump = .init(sessionID: session.id, messageID: answer.id) }
            } label: {
                replyBadge(p.text("已回复", "Replied"), waiting: false)
                    .frame(minHeight: 44).contentShape(Rectangle())
            }.padding(.vertical, -12).buttonStyle(.plain).disabled(answer == nil)
                .accessibilityIdentifier("skiff-reply-status-" + message.id)
        }
    }

    private func locateMessage(_ id: String, in session: Conversation) {
        Task {
            if session.visibleHistory.byID[id] == nil {
                do { try await state.loadHistory(session.id, through: id) }
                catch is CancellationError { return }
                catch {
                    guard state.activeConversation == session.id else { return }
                    state.showLocalToast(zh: "暂时无法查看原消息", en: "Original message unavailable",
                                         resourceType: "message", resourceID: id, error: true)
                    return
                }
            }
            guard state.activeConversation == session.id,
                  state.chatConversation(session.id)?.visibleHistory.byID[id] != nil else { return }
            state.searchMessageJump = .init(sessionID: session.id, messageID: id)
        }
    }

    private func quoteLine(_ quote: MessageQuote, session: Conversation, editing: Bool = false) -> some View {
        let author = quote.role == "user" ? p.text("我", "Me") : bot.displayName(chinese: p.chinese)
        let jump = quote.available && (session.visibleHistory.byID[quote.message_id] != nil || !state.preview)
        return HStack(spacing: 0) {
            Button {
                locateMessage(quote.message_id, in: session)
            } label: {
                HStack(spacing: 6) {
                    if editing {
                        Image(systemName: "arrowshape.turn.up.left")
                        if quote.available { Text(author).fontWeight(.medium).foregroundStyle(SkiffTheme.inkMuted) }
                    } else {
                        MessageTimestamp.replyIcon
                            .stroke(style: StrokeStyle(lineWidth: 1.2, lineCap: .round, lineJoin: .round))
                            .frame(width: 14, height: 14)
                            .accessibilityLabel(jump ? author : "")
                    }
                    if editing && quote.available {
                        Text(quote.content ?? "")
                    } else if jump, let content = quote.content {
                        QuoteSummary(content: content).equatable()
                    } else {
                        Text(p.text("引用已失效", "Quote unavailable"))
                    }
                }
                .lineLimit(1)
                .frame(minWidth: 44, maxWidth: editing ? .infinity : 220, minHeight: 44, alignment: .leading)
                .fixedSize(horizontal: !editing, vertical: false)
                .contentShape(Rectangle())
            }
            .padding(.vertical, editing ? 0 : -7)
            .disabled(!jump)
            .accessibilityHint(jump ? p.text("查看原文", "Show original") : "")
            .accessibilityIdentifier(editing ? "skiff-reply-draft" : "skiff-quote-" + quote.message_id)
            if editing {
                Button { state.selectReply(nil, in: session.id) } label: {
                    Image(systemName: "xmark").frame(width: 44, height: 44).contentShape(Rectangle())
                }.accessibilityLabel(p.text("取消引用", "Remove quote")).accessibilityIdentifier("skiff-reply-clear")
            }
        }
        .font(.caption).foregroundStyle(SkiffTheme.muted).buttonStyle(.plain)
        .padding(.leading, editing ? 10 : 0)
        .background(editing ? SkiffTheme.card : .clear, in: RoundedRectangle(cornerRadius: 11))
    }

    private func page(_ id: String, before: String = "", after: String = "") {
        Task {
            do { try await state.loadHistory(id, before: before, after: after) }
            catch is CancellationError { return }
            catch { if selected == id { state.error = error } }
        }
    }

    private func messageList(_ session: Conversation, scope: ChatReadingScope) -> some View {
        let entry = session.window == nil ? state.liveChatStreams.entry(for: session) : nil
        let live = entry.flatMap { entry -> ChatMessage? in
            guard entry.visible else { return nil }
            var row = ChatMessage(id: "stream-" + entry.stream.turn_id, user: false, content: "")
            row.turn_id = entry.stream.turn_id
            row.thinking_ms = entry.stream.thinking_ms
            return row
        }
        let outbox = session.window == nil ? state.outbox(for: session) : []
        let waiting = live == nil ? state.liveChatStreams.waitingRow(in: session) : nil
        let queued = Set(session.waitingQueue.map(\.id))
        let local = outbox.filter { $0.failed || !$0.explicitQueue }
        let reserved = Set(local.filter { $0.canvas != nil }.map(\.id))
        let timeline = session.messagesWithLiveReply(live ?? waiting).filter {
            $0.tool_steps == nil && !queued.contains($0.id) && !($0.user && reserved.contains($0.client_message_id ?? ""))
        }
        let messages = timeline + local.map(\.message)
        // Measure the latest exchange, including the local send, in one stack.
        // Advance the boundary in groups, so adding a reply doesn't reparent
        // the preceding tall answer and discard its measured height.
        let offset = (max(1, messages.first?.position ?? 1) - 1) % 4
        let tail = messages.suffix(4 + (offset + messages.count) % 4)
        let history = messages.dropLast(tail.count)
        let jump = state.searchMessageJump
        let updates = messages.reduce(0) { $0 + ($1.isSystemNotice ? 1 : 0) }
        let rows = messages.count - updates
        let lastRowID = messages.last?.timelineKey
        let jumpRow = jump.flatMap { target -> String? in
            guard target.sessionID == session.id else { return nil }
            return messages.first { $0.id == target.messageID }?.timelineKey
        }
        let spacing: CGFloat = 18
        // A delayed callback may target a newly populated history with the same session ID.
        let isCurrent = { scope.valid && selected == session.id }
        let reading = bottomScroll.position
        @ViewBuilder func row(_ message: ChatMessage, proxy: ScrollViewProxy) -> some View {
            let isTarget = reading?.row == message.timelineKey
            if message.isSystemNotice {
                SystemNoticePill(update: message.memory_update, chinese: p.chinese)
                    .id(message.id)
            } else if message.system {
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
                let local = outbox.first { $0.message.id == message.id }
                let topic = message.topicCard(in: session)
                let title = message.resource.map { $0.kind != .transfer && message.content == $0.title } == true
                let liveText = streamed.body(message)
                let text = topic == nil && !title ? liveText ?? message.transcriptText : nil
                HStack(alignment: .top, spacing: 0) {
                    if message.user { Spacer(minLength: 28) }
                    VStack(alignment: .leading, spacing: 7) {
                        if topic == nil && (message.source?.label(p) != nil || message.interrupted == true || (message.replyQuestion && message.card_status == "confirmed")) {
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                if let source = message.source?.label(p) {
                                    Text(source)
                                        .font(.footnote.weight(.medium))
                                        .foregroundStyle(SkiffTheme.muted)
                                        .accessibilityIdentifier("skiff-message-source-" + message.id)
                                }
                                questionBadge(message, in: session)
                                if message.interrupted == true {
                                    Label(p.text("已停止", "Stopped"), systemImage: "stop.circle")
                                        .font(.caption)
                                        .foregroundStyle(SkiffTheme.muted)
                                        .accessibilityIdentifier("skiff-stopped-" + message.id)
                                }
                            }
                            .padding(.top, message.user ? 0 : 4)
                        }
                        if let quote = message.quote {
                            quoteLine(quote, session: session)
                        } else if let reply = local?.reply {
                            quoteLine(reply.quote(in: session), session: session)
                        }
                        if message.question_card?.receipt_failed == true {
                            Text(p.text("答复后续处理已中断", "Follow-up interrupted"))
                                .font(.caption).foregroundStyle(SkiffTheme.muted)
                        }
                        if message.activity_turn_id == nil, message.question_card == nil, message.task_card == nil, let ms = message.thinking_ms, let duration = ChatThinking.elapsed(.milliseconds(ms), chinese: p.chinese, complete: true) {
                            Text(duration).font(.caption.monospacedDigit()).foregroundStyle(SkiffTheme.muted)
                        }
                        if message.id == waiting?.id {
                            HStack(spacing: 8) {
                                ChatThinkingLabel(title: p.text("正在思考", "Thinking"))
                                if phase == .active, let entry,
                                   entry.stream.turn_id == session.active_turn_id, entry.stream.bot_id == bot.id,
                                   !state.stoppingTurns.contains(entry.stream.turn_id), !state.stoppingSessions.contains(session.id),
                                   state.paiPresence(bot)?.offline != true, case .running(let start) = entry.thinking {
                                    ThinkingTime(start: start, chinese: p.chinese)
                                }
                            }
                        } else if message.id == live?.id, let entry {
                            StreamText(signal: entry.signal, state: state, sessionID: session.id, streamed: streamed)
                                .id(ObjectIdentifier(entry.signal))
                        } else if let topic {
                            TopicCardView(card: topic, session: session) { target in
                                if let openTopic { openTopic(target) } else { choose(target) }
                            }
                        } else if let text {
                            if message.full_text_length != nil && liveText == nil {
                                UserMessageBody(content: text, total: message.full_text_length, load: {
                                    await state.messageFullText(bot: bot.id, session: session.id, message: message.id)
                                })
                            } else if message.user && message.source == nil {
                                UserMessageBody(content: text)
                            } else {
                                MarkdownText(content: text, reply: message.role == "assistant")
                                    .task(id: streamed.retry.contains(message.id)) {
                                        guard !streamed.retry.contains(message.id), let shown = liveText, let total = message.full_text_length,
                                              !shown.hasPrefix(message.content) || shown.unicodeScalars.count != total else { return }
                                        let page = streamed
                                        let full = await state.messageFullText(bot: bot.id, session: session.id, message: message.id) {
                                            page.final[message.id] = ""
                                            if let turn = message.turn_id { page.texts[turn] = nil }
                                        }
                                        guard !Task.isCancelled, page === streamed, page.final[message.id] == nil else { return }
                                        guard let full else { page.retry.insert(message.id); return }
                                        page.final[message.id] = full
                                        if let turn = message.turn_id { page.texts[turn] = nil }
                                    }
                                    .environment(\.chatResults, message.resource_links.map { _ in
                                        ChatResults(links: message.results, images: message.resultImages, session: session.id,
                                                    owner: state.draftGeneration, reply: message.id, reveal: { id in
                                            guard isCurrent() else { return }
                                            bottomScroll.pause(session.id)
                                            DispatchQueue.main.async {
                                                guard isCurrent() else { return }
                                                withAnimation { proxy.scrollTo(id, anchor: .center) }
                                            }
                                        }) {
                                            guard isCurrent() else { return }
                                            bottomScroll.pause(session.id)
                                            resource = $0
                                        }
                                    })
                                    .font(.callout)
                                    .foregroundStyle(SkiffTheme.ink)
                            }
                        }
                        if streamed.retry.contains(message.id) {
                            Button(p.text("重试同步", "Retry sync")) { streamed.retry.remove(message.id) }
                                .font(.footnote).frame(minHeight: 44)
                        }
                        let attachments = message.attachments ?? []
                        let photos = attachments.filter { $0.isImage && $0.cleared != true && $0.deleting != true }
                        if !photos.isEmpty {
                            ScrollView(.horizontal, showsIndicators: false) {
                                HStack(spacing: 6) {
                                    ForEach(photos) { attachment in
                                        InlinePicture(ref: MediaRef(session.id, "a/" + attachment.id), title: attachment.filename,
                                                      size: attachment.size_bytes, compact: true, openLarge: { document = attachment }, read: {
                                            try await state.attachmentData(attachment)
                                        }, opened: { image, original in
                                            guard selected == session.id, visible else { return }
                                            photo = Photo(id: attachment.id, title: attachment.filename, image: image,
                                                          filename: attachment.filename, original: original)
                                        }).id("\(state.media.generation)-\(attachment.id)")
                                    }
                                }
                            }.frame(height: 96)
                        }
                        ForEach(attachments.filter { !$0.isImage || $0.cleared == true || $0.deleting == true }) { attachment in
                            AttachmentRow(attachment: attachment, showFile: { document = attachment })
                        }
                        ForEach(Array((message.local_files ?? []).enumerated()), id: \.offset) { _, file in
                            if file.cleared == true { ClearedFile(name: file.name) }
                            else { DeviceFileChip(file: file) }
                        }
                        if let card = message.resource {
                            MessageResourceView(sessionID: session.id, card: card, owner: state.draftGeneration, present: {
                                guard isCurrent() else { return }
                                bottomScroll.pause(session.id)
                                resource = $0
                            })
                            .id([state.draftGeneration.uuidString, session.id, card.id, session.topic_status ?? ""])
                        }
                        if let card = message.task_card {
                            HandoffRow(card: card, current: bot, openTask: { runningTask = ChatTask(task: $0, activityID: $1) }) { id in
                                locateMessage(id, in: session)
                            }
                        } else if let embedded = message.question_card?.collaboration {
                            CollaborationCard(collaboration: state.workspace.collaborations.first { $0.id == embedded.id } ?? embedded, openTask: { runningTask = ChatTask(task: $0, activityID: $1) })
                        } else if let card = message.question_card, message.isPaiProposal {
                            PaiProposalCard(sessionID: session.id, message: message, card: card).id(message.id)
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
                            .id(action.proposal_id)
                        } else if message.question_card?.workspaceRequest == true {
                            Text(p.text("无法处理此申请。", "This request is unavailable."))
                                .font(.footnote).foregroundStyle(SkiffTheme.muted)
                        } else if !message.replyQuestion, let decision = message.workerDecision {
                            WorkerDecisionCard(sessionID: session.id, messageID: message.id, decision: decision, status: message.settledCardStatus)
                        } else if !message.replyQuestion, let card = message.question_card, card.kind == "item-decision" {
                            PendingTaskCard(card: card, message: message, source: bot.displayName(chinese: p.chinese))
                        } else if !message.replyQuestion, message.question_card != nil || message.execution_route != nil {
                            if message.pendingCard, let route = message.execution_route {
                                ExecutionRouteView(sessionID: session.id, route: route, disabled: state.busy, messageID: message.id)
                            } else {
                                Label(p.status(message.settledCardStatus ?? "expired"),
                                      systemImage: message.card_status == "confirmed" ? "checkmark.circle" : message.card_status == "canceled" ? "xmark.circle" : "clock")
                                    .font(.system(size: 12))
                                    .foregroundStyle(SkiffTheme.muted)
                            }
                        }
                        if (message.replyFailed || message.allowsRetry) && !session.archived {
                            FailedMessageActions(sessionID: session.id, message: message, disabled: session.foregroundBusy)
                        }
                    }
                    .environment(\.mediaMessage, message)
                    .padding(.horizontal, message.user ? 14 : 0)
                    .padding(.top, message.user ? 11 : 0)
                    .padding(.bottom, message.user ? 11 : 0)
                    .background(message.user ? SkiffTheme.userBubble : Color.clear,
                                in: RoundedRectangle(cornerRadius: 15, style: .continuous))
                    .overlay {
                        if searchHighlight?.messageID == message.id {
                            RoundedRectangle(cornerRadius: 15, style: .continuous)
                                .strokeBorder(SkiffTheme.accent, lineWidth: 1.5)
                                .padding(message.user ? 0 : -4)
                                .allowsHitTesting(false)
                        }
                    }
                    .modifier(SendFailureIndicator(send: local))
                    .modifier(MessageTimestamp(message: message, today: today, sending: local?.failed == false || message.status == "queued",
                        canCopy: message.full_text_length == nil && text != nil && local == nil &&
                        message.id != live?.id && message.id != waiting?.id && message.isSettled,
                        canReply: topic == nil && Self.showsComposer(for: session) && message.replyTarget != nil,
                        reply: { selectReply(message, in: session) }))
                    .frame(maxWidth: message.user ? 560 : nil, alignment: .trailing)
                    if !message.user { Spacer(minLength: 0) }
                }
                .accessibilityElement(children: .contain)
                .accessibilityIdentifier("skiff-chat-message-" + message.id)
                .padding(.vertical, message.isHandoff ? -6 : 0)
                .id(message.timelineKey)
                .onGeometryChange(for: ChatRowMeasurement?.self) { geometry in
                    guard let height = geometry.bounds(of: .scrollView)?.height, height > 0 else { return nil }
                    let frame = geometry.frame(in: .scrollView)
                    let centered = frame.minY <= height / 2 && frame.maxY + spacing > height / 2
                    guard centered || isTarget else { return nil }
                    return ChatRowMeasurement(top: frame.minY, span: height - frame.height, centered: centered)
                } action: { measurement in
                    guard isCurrent(), let measurement, !detailsSheet else { return }
                    bottomScroll.observe(session.id, row: message.timelineKey, top: measurement.top,
                                         span: measurement.span, centered: measurement.centered) { row, point in
                        guard state.searchMessageJump?.sessionID != session.id else { return }
                        proxy.scrollTo(row, anchor: point)
                    }
                }
            }
        }

        return ScrollViewReader { proxy in
            let restore = { (row: String, point: UnitPoint) in
                guard isCurrent() else { return }
                if let target = state.searchMessageJump, target.sessionID == session.id {
                    guard target == openingJump, row == jumpRow else { return }
                }
                proxy.scrollTo(row, anchor: point)
            }
            let scroll = {
                guard isCurrent(), !detailsSheet, state.searchMessageJump?.sessionID != session.id,
                      searchHighlight?.sessionID != session.id else { return }
                var transaction = Transaction(animation: nil)
                transaction.disablesAnimations = true
                withTransaction(transaction) { proxy.scrollTo("timeline-bottom", anchor: .bottom) }
            }
            ScrollView {
                VStack(alignment: .leading, spacing: spacing) {
                    if !history.isEmpty {
                        LazyVStack(alignment: .leading, spacing: spacing) {
                            ForEach(history, id: \.timelineKey) { row($0, proxy: proxy) }
                        }
                        .scrollTargetLayout()
                    }
                    ForEach(tail, id: \.timelineKey) { row($0, proxy: proxy) }
                    // Include the floating controls in both the measured content and the scroll target.
                    Color.clear.frame(height: 48 - spacing).id("timeline-bottom")
                }
                .environment(\.chatPhoto, $photo)
                .environment(\.chatDocument, $document)
                .padding(.horizontal, 16)
                .padding(.top, 20)
                .frame(maxWidth: 772, alignment: .leading)
                .frame(maxWidth: .infinity)
                .onGeometryChange(for: ChatTimelineLayout.self) { geometry in
                    ChatTimelineLayout(viewportHeight: geometry.bounds(of: .scrollView)?.height ?? 0,
                                       contentHeight: geometry.size.height,
                                       bottomY: geometry.frame(in: .scrollView).maxY, rows: rows, updates: updates)
                } action: { layout in
                    guard isCurrent(), !detailsSheet, layout.viewportHeight > 0 else { return }
                    if layout.outsideViewport, visible, !bottomScroll.dragging, state.searchMessageJump == nil {
                        if bottomScroll.readingHistory, let row = bottomScroll.readingAnchor {
                            proxy.scrollTo(row, anchor: bottomScroll.readingPoint)
                        } else { scroll() }
                        return
                    }
                    bottomScroll.open(session.id, followLatest: state.searchMessageJump?.sessionID != session.id)
                    bottomScroll.update(layout, session: session.id, scroll: scroll)
                    if bottomScroll.readingHistory, layout.contentHeight - layout.bottomY < 60,
                       let before = session.olderCursor, !before.isEmpty {
                        page(session.id, before: before)
                    }
                }
            }
            // LazyVStack can overestimate an inserted row by more than a viewport.
            // Keep the current offset until we can align the bottom marker.
            .transaction(value: lastRowID) { transaction in
                if #available(iOS 18.0, *), !bottomScroll.readingHistory {
                    transaction.scrollContentOffsetAdjustmentBehavior = .disabled
                }
            }
            .modifier(ChatTimelineInteraction(begin: { if isCurrent() { bottomScroll.beginUserScroll(session.id) } },
                                              end: { momentum in
                                                  guard isCurrent() else { return }
                                                  bottomScroll.endUserScroll(session.id, legacyMomentum: momentum, scroll: scroll)
                                              },
                                              initialOffset: reading == nil ? .bottom : reading?.initialOffset,
                                              readingAnchor: reading?.row))
            .scrollDismissesKeyboard(.interactively)
            .id(timelineOrigin)
            .chatScrollEdge()
            .overlay(alignment: .bottom) {
                LinearGradient(colors: [.clear, SkiffTheme.canvas], startPoint: .top, endPoint: .bottom)
                    .frame(height: 24).allowsHitTesting(false)
            }
            .accessibilityIdentifier("skiff-chat-message-list")
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width in
                guard isCurrent(), width > 0 else { return }
                bottomScroll.resized(session.id, width: width, restore: restore, scroll: scroll)
            }
            .onAppear {
                guard isCurrent() else { return }
                scope.track(bottomScroll, in: tabletWindow)
                bottomScroll.appeared(session.id, openingRow: openingJump == jump ? jumpRow : nil,
                                      restore: restore, scroll: scroll)
            }
            .onDisappear {
                guard scope.valid else { return }
                // A detail push can lose the offset inside a message taller than the viewport.
                if detailsSheet, selected == session.id {
                    bottomScroll.suspend(session.id)
                    return
                }
                if selected == session.id { tabletWindow?.save(bottomScroll, session: session.id) }
                bottomScroll.close(session.id)
            }
            .task(id: jumpRow == nil ? nil : jump) {
                guard isCurrent(), let jumpRow, let jump else { return }
                bottomScroll.open(session.id, followLatest: false)
                bottomScroll.pause(session.id)
                // A newly opened chat should start at the requested result, not animate from its tail.
                await Task.yield()
                guard isCurrent(), !Task.isCancelled, state.searchMessageJump == jump else { return }
                let animation: Animation? = openingJump == jump ? nil : .easeInOut(duration: 0.25)
                openingJump = nil
                withAnimation(animation) {
                    searchHighlight = jump
                    proxy.scrollTo(jumpRow, anchor: .center)
                }
                state.searchMessageJump = nil
            }
            .task(id: searchHighlight) {
                guard searchHighlight != nil else { return }
                do { try await Task.sleep(for: .seconds(1.5)) } catch { return }
                withAnimation(.easeOut(duration: 0.2)) { searchHighlight = nil }
            }
            .onChange(of: scrollRequest) { _, _ in
                guard isCurrent() else { return }
                bottomScroll.resume(session.id)
                bottomScroll.request(session.id, scroll: scroll)
            }
            .onChange(of: composerFocused) { _, focused in
                guard isCurrent() else { return }
                if !focused { state.composerTyping(nil) }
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
                    let thumbnail = slot.image && slot.attachment?.deleting != true
                    let remove = Button(role: .destructive) {
                        if let selected { Task { await state.cancelAttachment(slot, sessionID: selected) } }
                    } label: {
                        Image(systemName: "xmark")
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(SkiffTheme.muted)
                            .frame(width: 24, height: 24)
                            .background(thumbnail ? SkiffTheme.raised : Color.clear, in: Circle())
                            .frame(width: 44, height: 44, alignment: thumbnail ? .topTrailing : .center)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(p.text("取消附件 ", "Remove attachment ") + slot.filename)
                    .disabled(state.busy || state.blocksFirstSend(selected))
                    if thumbnail {
                        ZStack(alignment: .topTrailing) {
                            Group {
                                if let attachment = slot.attachment {
                                    AttachmentThumbnail(attachment: attachment, size: 64)
                                } else {
                                    ProgressView().controlSize(.small)
                                }
                            }
                            .frame(width: 64, height: 64)
                            .accessibilityLabel(slot.filename)
                            remove.padding(2)
                        }
                    } else {
                        HStack(spacing: 8) {
                            if let file = slot.deviceFile {
                                DeviceFileChip(file: file, embedded: true)
                            } else {
                                if slot.attachment?.deleting == true {
                                    Image(systemName: "trash").foregroundStyle(SkiffTheme.muted)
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
                        }
                        .padding(7)
                        .padding(.trailing, 44)
                        .frame(minHeight: 44)
                        .frame(maxWidth: slot.deviceFile == nil ? 166 : 188)
                        .background(SkiffTheme.raised, in: RoundedRectangle(cornerRadius: 8))
                        .overlay(alignment: .trailing) { remove }
                    }
                }
            }
            .padding(.horizontal, 16)
        }
        .frame(maxWidth: 772)
        .frame(maxWidth: .infinity)
        .frame(minHeight: 52)
        .accessibilityIdentifier("skiff-chat-attachment-drafts")
    }

    private var runningWork: ConversationBackgroundWork {
        current?.backgroundWork(workspaceWorkers: state.workspace.workers, collaborations: state.workspace.collaborations)
            ?? ConversationBackgroundWork()
    }

    private var replying: Bool { current.flatMap { state.activeReply(in: $0) } != nil }

    private var candidates: [Bot] {
        guard composerFocused, let mention else { return [] }
        return mention.matches(state.workspace.bots, current: bot.id, chinese: p.chinese)
    }

    private func insertMention(_ member: Bot) {
        guard let mention, let editor = composerRef.editor else { return }
        editor.replaceMention(mention, with: member.displayName(chinese: p.chinese))
        self.mention = nil
    }

    private func mentionKey(_ key: String) {
        let rows = candidates
        guard !rows.isEmpty else { return }
        switch key {
        case UIKeyCommand.inputEscape: mention = nil
        case UIKeyCommand.inputUpArrow: highlighted = (highlighted + rows.count - 1) % rows.count
        case UIKeyCommand.inputDownArrow: highlighted = (highlighted + 1) % rows.count
        default: insertMention(rows[min(highlighted, rows.count - 1)])
        }
    }

    @ViewBuilder private var mentionPanel: some View {
        let rows = candidates
        if !rows.isEmpty {
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(rows.indices, id: \.self) { index in
                            let member = rows[index]
                            Button { insertMention(member) } label: {
                                HStack(spacing: 8) {
                                    MemberAvatar(bot: member, size: 20)
                                    Text(member.displayName(chinese: p.chinese))
                                        .font(.system(size: 15, weight: .medium)).lineLimit(1)
                                        .foregroundStyle(SkiffTheme.ink)
                                }
                                .padding(.horizontal, 10)
                                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                                .contentShape(Rectangle())
                                .background(index == min(highlighted, rows.count - 1) ? LinearStyle.selectionBg : Color.clear,
                                            in: RoundedRectangle(cornerRadius: 7))
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(index == min(highlighted, rows.count - 1) ? .isSelected : [])
                            .accessibilityIdentifier("skiff-mention-" + member.id)
                            .id(index)
                        }
                    }
                }
                .scrollBounceBehavior(.basedOnSize)
                .frame(height: CGFloat(min(5, rows.count)) * 44)
                .onChange(of: highlighted) { _, index in proxy.scrollTo(index) }
                .onChange(of: mention) { _, _ in proxy.scrollTo(0) }
            }
            .padding(4)
            .frame(maxWidth: 740)
            .background { ChatFloatingSurface() }
            .padding(.bottom, 6)
        }
    }

    private var answering: Bool { selected.flatMap { state.replyDrafts[$0] }?.question == true }

    private var composerField: some View {
        let prompt = answering ? p.text("输入回答", "Your answer") : p.text("发消息", "Message")
        return TabletComposer(text: draft, focused: $composerFocused, prompt: prompt, canQueue: replying && canSend,
                              reference: composerRef, onMention: { token in
            if token != mention {
                highlighted = 0
                mention = token
            }
        }, onMentionKey: candidates.isEmpty ? nil : mentionKey) { submit(queue: $0) }
        .background(alignment: .topLeading) {
            if draft.wrappedValue.isEmpty {
                Text(prompt).font(.body).foregroundStyle(SkiffTheme.weak).accessibilityHidden(true)
            }
        }
        .padding(.horizontal, 10)
        .padding(.top, 9)
        .padding(.bottom, 5)
        .onChange(of: selected) { _, _ in mention = nil }
    }

    private var activityOverlay: some View {
        VStack(spacing: 0) {
            if let current {
                ChatActivityBar(session: current, work: runningWork, select: openActivity, mentioning: !candidates.isEmpty, locate: locateQuestion)
                    .id(current.id)
            }
            mentionPanel
        }
        .padding(.horizontal, 14)
    }

    private var composer: some View {
        let enabled = canSend
        return VStack(spacing: 0) {
            if let current, let reply = state.replyDrafts[current.id] {
                quoteLine(reply.quote(in: current), session: current, editing: true)
            }
            composerField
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
                            .frame(width: 33, height: 33)
                            .background(SkiffTheme.composerControlBg, in: Circle())
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                }
                .disabled(state.busy || preparing || state.pickingChatFiles || state.blocksFirstSend(selected))
                .accessibilityLabel(p.text("添加附件", "Add attachments"))
                .accessibilityIdentifier("skiff-composer-attachments")
                Spacer(minLength: 0)
                if replying && !answering && composerAction == .send {
                    Button { submit(queue: true) } label: {
                        Text(p.text("排队", "Queue")).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
                            .frame(width: 54, height: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain).disabled(!enabled)
                    .accessibilityIdentifier("skiff-queue-message")
                }
                if let session = current, !state.sending(selected), case .stop(let turn) = composerAction {
                    let label = p.text("停止回复", "Stop response")
                    Button {
                        Task { await state.stopChat(sessionID: session.id, turnID: turn) }
                    } label: {
                        RoundedRectangle(cornerRadius: 2).fill(SkiffTheme.ink)
                            .frame(width: 10, height: 10)
                            .frame(width: 33, height: 33).background(SkiffTheme.composerControlBg, in: Circle())
                            .frame(width: 44, height: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain).disabled(state.stoppingTurns.contains(turn))
                    .help(label).accessibilityLabel(label).accessibilityIdentifier("skiff-stop-reply-" + turn)
                } else {
                    Button { submit() } label: {
                        Image(systemName: "arrow.up")
                            .font(.system(size: 14.5, weight: .semibold))
                            .foregroundStyle(enabled ? SkiffTheme.composerSendFg : SkiffTheme.composerSendDisabledFg)
                            .frame(width: 33, height: 33)
                            .background {
                                Circle()
                                    .fill(enabled ? SkiffTheme.composerSendBg : SkiffTheme.composerSendDisabledBg)
                                    .shadow(color: enabled ? SkiffTheme.composerSendShadow : .clear, radius: 3, y: 2)
                            }
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(!enabled)
                    .accessibilityLabel(replying && !answering ? p.text("引导发送", "Steer reply") : p.text("发送", "Send"))
                    .accessibilityIdentifier("skiff-send-message")
                }
            }
        }
        .padding(4)
        .background {
            RoundedRectangle(cornerRadius: 20, style: .continuous)
                .fill(SkiffTheme.composerBg)
        }
        .overlay {
            RoundedRectangle(cornerRadius: 20, style: .continuous)
                .strokeBorder(composerFocused ? SkiffTheme.lineStrong : SkiffTheme.hairlineBorder, lineWidth: SkiffTheme.hairline)
                .allowsHitTesting(false)
        }
        .animation(.easeInOut(duration: 0.15), value: composerFocused)
        .frame(maxWidth: 740)
        .padding(.horizontal, 16)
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
                    if ProcessInfo.processInfo.arguments.contains("--preview-image-batches") {
                        let batch = 1 + (state.chatConversation(selected)?.messages.filter { $0.attachments?.count == 2 }.count ?? 0)
                        let urls = try [UIColor.systemTeal, .systemOrange, .systemIndigo].enumerated().map { n, color in
                            let size = n == 0 ? CGSize(width: 180, height: 80) : CGSize(width: 80, height: 180)
                            let url = folder.appendingPathComponent("Batch-\(batch)-\(n + 1).png")
                            try UIGraphicsImageRenderer(size: size).pngData { context in
                                color.setFill()
                                context.fill(CGRect(origin: .zero, size: size))
                            }.write(to: url)
                            return url
                        }
                        await state.uploadPickedFiles(urls, picked: picked)
                        return
                    }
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

    private func submit(queue: Bool = false) {
        guard canSend, state.hosts?.canChat(bot.id) != false, let id = current?.id else { return }
        let member = bot, text = state.draftText(for: id)
        let attachments = drafts.compactMap { $0.attachment?.id }
        guard let send = state.beginSend(bot: member, conversation: id, message: text, dispatch: false,
                                         agent: nil, attachmentIDs: attachments, interrupt: replying && !queue, explicitQueue: queue) else { return }
        composerRef.editor?.unmarkText()
        state.composerTyping(nil)
        mention = nil
        revealLatestReply()
        Task {
            if await state.deliver(send), let current, current.id == send.sessionID, current.window != nil {
                do { try await state.showLatest(current.id); revealLatestReply() }
                catch is CancellationError { return }
                catch { state.error = error }
            }
        }
    }

    private func revealLatestReply() {
        // A drag pins the old reading row across history prepends. Returning from
        // history needs a fresh bottom anchor, not a jump through estimated rows.
        if bottomScroll.readingHistory { timelineOrigin += 1 }
        scrollRequest += 1
    }

    private func openActivity(_ id: String, _ taskID: String?) {
        guard let current else { return }
        if let source = current.realMessages.last(where: { $0.question_card?.collaboration?.id == id }) {
            state.searchMessageJump = .init(sessionID: current.id, messageID: source.id)
        } else if let task = state.workspace.tasks.first(where: { task in
            taskID.map { task.id == $0 } ?? task.activities.contains { $0.id == id }
        }) {
            runningTask = ChatTask(task: task)
        } else if let message = current.realMessages.last(where: {
            $0.task_card?.id == id ||
            $0.workerDecision?.worker_id == id
        }) {
            state.searchMessageJump = .init(sessionID: current.id, messageID: message.id)
        } else if let order = state.workspace.collaborations.first(where: { $0.id == id }) {
            state.navigationRequest = Destination(id: order.to_bot_id, conversation: order.target_session_id)
        }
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
        HStack(spacing: 4) {
            ForEach(1...3, id: \.self) { index in
                Circle().frame(width: 5, height: 5)
                    .offset(y: !reduceMotion && index == dots ? -2 : 0)
                    .opacity(reduceMotion || index == dots ? 1 : 0.45)
            }
        }
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.22), value: dots)
        .foregroundStyle(SkiffTheme.muted)
        .padding(.horizontal, 11).padding(.vertical, 9)
        .background(SkiffTheme.card, in: Capsule())
    }
}

private struct ThinkingTime: View {
    let start: ContinuousClock.Instant
    let chinese: Bool
    @State private var now = ContinuousClock.now

    var body: some View {
        Text(ChatThinking.elapsed(now - start, chinese: chinese) ?? "")
            .font(.caption2.monospacedDigit())
            .foregroundStyle(SkiffTheme.weak)
            .lineLimit(1).minimumScaleFactor(0.8).layoutPriority(1)
            .accessibilityHidden(true)
            .task(id: start) {
                while !Task.isCancelled {
                    now = .now
                    let next = max(3, (now - start).components.seconds + 1)
                    do { try await Task.sleep(until: start + .seconds(next), clock: .continuous) } catch { return }
                }
            }
    }
}

enum ChatThinking {
    static func elapsed(_ duration: Duration, chinese: Bool, complete: Bool = false) -> String? {
        let seconds = duration.components.seconds
        guard seconds >= 3 else { return nil }
        return (chinese ? "已思考 " : complete ? "Thought for " : "Thinking · ") + durationLabel(seconds, chinese: chinese)
    }

    static func durationLabel(_ seconds: Int64, chinese: Bool) -> String {
        let units = chinese ? [" 小时", " 分", " 秒"] : ["h", "m", "s"]
        let values = [seconds / 3600, seconds / 60 % 60, seconds % 60]
        return zip(values, units)
            .compactMap { $0 > 0 ? "\($0)\($1)" : nil }.joined(separator: " ")
    }

    static func dots(elapsed: TimeInterval) -> Int { Int(max(0, elapsed) / 0.45) % 3 + 1 }
}

private struct RuntimeStopStyle: ButtonStyle {
    @State private var hovered = false

    func makeBody(configuration: Configuration) -> some View {
        let highlighted = hovered || configuration.isPressed
        let fill = LinearStyle.adaptive(dark: 0xFFFFFF, light: 0x0F172A,
            darkAlpha: configuration.isPressed ? 0.18 : 0.12, lightAlpha: configuration.isPressed ? 0.14 : 0.09)
        let size: CGFloat = 24
        configuration.label
            .foregroundStyle(highlighted ? SkiffTheme.ink : LinearStyle.adaptive(dark: 0x8D94A3, light: 0x6B7280))
            .frame(width: size, height: size)
            .background(highlighted ? fill : .clear, in: Circle())
            .frame(width: 44, height: 44).contentShape(Rectangle())
            .onHover { hovered = $0 }
    }
}

enum ChatActivity: Identifiable {
    enum Kind: String, CaseIterable { case queue, device, collaboration }
    var kind: Kind {
        switch self {
        case .device: .device
        case .collaboration: .collaboration
        }
    }
    struct Device {
        let id: String
        let workers: [SessionWorker]
        var activities: [String] { workers.map { $0.stop_id ?? $0.id } }
        var start: Date? {
            workers.filter { $0.status == "running" }.map { Conversation.parseDate($0.started_at) }
                .filter { $0 != .distantPast }.min()
        }
    }
    case device(Device), collaboration(BotCollaboration)
    var id: String {
        switch self {
        case .device(let worker): "device-" + worker.id
        case .collaboration(let order): "collaboration-" + order.id
        }
    }
    static func rows(work: ConversationBackgroundWork) -> [Self] {
        let groups = Dictionary(grouping: work.workers.filter(\.executing)) { $0.node_id ?? $0.id }
        return groups.map { Self.device(Device(id: $0.key, workers: $0.value)) }.sorted { $0.id < $1.id }
            + work.collaborations.map(Self.collaboration)
    }
}

private struct ChatFloatingSurface: View {
    @Environment(\.colorScheme) private var scheme
    var tab: Color?

    var body: some View {
        let dark = scheme == .dark
        let panel = tab == nil
        let shape = RoundedRectangle(cornerRadius: panel ? 10 : 7)
        let ink = dark ? Color.black : Color(red: 15/255, green: 23/255, blue: 42/255)
        shape.fill(tab ?? LinearStyle.adaptive(dark: 0x1E2028, light: 0xFFFFFF))
            .overlay { shape.strokeBorder(dark ? .white.opacity(0.08) : ink.opacity(0.06), lineWidth: SkiffTheme.hairline) }
            .shadow(color: ink.opacity(panel ? (dark ? 0.28 : 0.05) : 0), radius: 3, y: 1)
            .shadow(color: ink.opacity(panel ? (dark ? 0.32 : 0.09) : 0), radius: 10, y: 6)
            .shadow(color: ink.opacity(panel ? (dark ? 0.20 : 0.05) : 0), radius: 18, y: 12)
    }
}

private struct ChatActivityBar: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.horizontalSizeClass) private var horizontalSizeClass
    @State private var active: ChatActivity.Kind?
    let session: Conversation
    let work: ConversationBackgroundWork
    let select: (String, String?) -> Void
    let mentioning: Bool
    let locate: ([ChatMessage]) -> Void
    private let idle = LinearStyle.adaptive(dark: 0x1C2029, light: 0xF1F2F6)

    private func deviceTitle(_ count: Int) -> String {
        p.text("\(count) 台设备在工作", "\(count) \(count == 1 ? "device" : "devices") at work")
    }

    private func deviceSheet(_ items: [ChatActivity]) -> some View {
        VStack(spacing: 8) {
            HStack {
                Text(deviceTitle(items.count)).font(.headline)
                Spacer()
                Button { active = nil } label: {
                    Image(systemName: "xmark").frame(width: 44, height: 44).contentShape(Rectangle())
                }.accessibilityLabel(p.text("关闭", "Close")).accessibilityIdentifier("device-sheet-close")
            }
            ScrollView {
                VStack(spacing: 0) {
                    ForEach(items) { item in
                        if case .device(let group) = item {
                            let node = state.deviceWorkspace.nodes.first { $0.id == group.id }
                            let name = node?.localizedDisplayName(chinese: p.chinese) ?? group.id
                            HStack(spacing: 12) {
                                Image(systemName: "desktopcomputer").foregroundStyle(SkiffTheme.muted)
                                Text(name).lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
                                    .accessibilityIdentifier("skiff-activity-" + item.id)
                                Group {
                                    if let date = group.start { Text(date, style: .timer).monospacedDigit() }
                                    else if group.workers.allSatisfy({ $0.status == "queued" }) {
                                        Text(p.text("排队中", "Queued"))
                                    }
                                }.font(.subheadline).foregroundStyle(SkiffTheme.muted)
                                stop(item, name: name)
                            }.frame(height: 56)
                        }
                    }
                }
            }.scrollBounceBehavior(.basedOnSize)
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("device-sheet")
        .padding(.leading, 20).padding(.trailing, 10).padding(.top, 14)
        .foregroundStyle(SkiffTheme.ink).background(SkiffTheme.canvas)
        .presentationDetents([.height(CGFloat(82 + 56 * min(6, items.count))), .large])
        .presentationDragIndicator(.visible)
    }

    private func stop(_ item: ChatActivity, name: String) -> some View {
        let label = switch item {
        case .device: p.text("停止 \(name) 执行", "Stop \(name) execution")
        case .collaboration: p.text("停止与\(name)的协作", "Stop collaboration with \(name)")
        }
        let side: CGFloat = 8.5
        return Button {
            Task {
                switch item {
                case .device(let group): await state.cancelWorkers(sessionID: session.id, activities: group.activities)
                case .collaboration(let order): await state.cancelCollaboration(order)
                }
            }
        } label: {
            RoundedRectangle(cornerRadius: 1.8).frame(width: side, height: side)
        }
        .buttonStyle(RuntimeStopStyle())
        .disabled(state.stoppingSessions.contains(session.id) || state.busy)
        .help(label).accessibilityLabel(label).accessibilityIdentifier("skiff-stop-" + item.id)
    }

    @ViewBuilder private func control(_ item: ChatActivity) -> some View {
        if case .collaboration(let order) = item {
            let peer = state.workspace.bots.first { $0.id == order.to_bot_id }
            let name = peer?.displayName(chinese: p.chinese) ?? p.text("派派", "Pai")
            HStack(spacing: 6) {
                Button { select(order.id, nil) } label: {
                    Text("\(Text(name).bold()) · \(order.title)").lineLimit(1)
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
                }
                .accessibilityIdentifier("skiff-activity-" + item.id)
                stop(item, name: name)
            }
        }
    }

    private func queuedRow(_ message: ChatMessage) -> some View {
        HStack(spacing: 4) {
            Text("↳")
            if let source = message.source?.label(p) {
                Text(source).foregroundStyle(SkiffTheme.muted).lineLimit(1)
                    .accessibilityIdentifier("skiff-message-source-" + message.id)
            }
            Text(message.content.isEmpty ? p.text("附件", "Attachment") : message.content)
                .lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
            if message.allowsQueuedActions {
                Button {
                    let turn = state.activeReply(in: session) ?? session.active_turn_id
                    Task { await state.interruptQueuedMessage(sessionID: session.id, messageID: message.id, observedTurn: turn) }
                } label: {
                    Text(p.text("引导", "Steer")).foregroundStyle(SkiffTheme.accentText)
                        .frame(width: 44, height: 44).contentShape(Rectangle())
                }.accessibilityIdentifier("skiff-queue-interrupt-" + message.id)
                Button { Task { await state.cancelQueuedMessage(sessionID: session.id, messageID: message.id) } } label: {
                    Image(systemName: "xmark").frame(width: 44, height: 44).contentShape(Rectangle())
                }.accessibilityLabel(p.text("取消排队", "Cancel queued message"))
                    .accessibilityIdentifier("skiff-queue-cancel-" + message.id)
            }
        }.disabled(state.queueActions.contains(message.id))
    }

    private func tab(_ kind: ChatActivity.Kind, count: Int, compact: Bool) -> some View {
        let selected = active == kind
        let title = switch kind {
        case .queue: p.text("排队中", "Queued")
        case .device: deviceTitle(count)
        case .collaboration: p.text("协作中", "Collaborating")
        }
        let tint = kind == .collaboration ? SkiffTheme.accentText : SkiffTheme.ink
        let fill = switch kind {
        case .collaboration: LinearStyle.adaptive(dark: 0x20243D, light: 0xEBEEFE)
        default: LinearStyle.adaptive(dark: 0x272C38, light: 0xE2E5EE)
        }
        return Button {
            active = selected ? nil : kind
        } label: {
            HStack(spacing: compact ? 2 : 5) {
                Text(kind == .device ? title : "\(title) · \(count)").lineLimit(1)
                Image(systemName: kind == .device ? "chevron.right" : selected ? "chevron.up" : "chevron.down").font(.system(size: 9)).opacity(0.7)
            }.foregroundStyle(selected ? tint : SkiffTheme.inkMuted)
                .padding(.horizontal, compact ? 4 : 8).frame(height: 28)
                .background { ChatFloatingSurface(tab: selected ? fill : idle) }
                .frame(height: 44).contentShape(Rectangle())
        }.accessibilityIdentifier("skiff-runtime-" + kind.rawValue)
            .accessibilityAddTraits(selected ? .isSelected : [])
    }

    var body: some View {
        let rows = ChatActivity.rows(work: work)
        let queue = session.waitingQueue
        let kinds = ChatActivity.Kind.allCases.filter { kind in
            kind == .queue ? !queue.isEmpty : rows.contains { $0.kind == kind }
        }
        let compact = kinds.count == 3 && horizontalSizeClass == .compact
        let visible = rows.filter { $0.kind == .collaboration && active == .collaboration }
        let entries = active == .queue ? queue : []
        let ids = visible.map(\.id) + entries.map(\.id)
        let questions = session.history.questions
        VStack(alignment: .leading, spacing: 3) {
            if !kinds.isEmpty || !questions.isEmpty {
                if !ids.isEmpty && !mentioning {
                    ScrollView {
                        VStack(spacing: 0) {
                            ForEach(visible) { item in control(item).modifier(RuntimeRow(first: item.id == ids.first)) }
                            ForEach(entries) { message in queuedRow(message).modifier(RuntimeRow(first: message.id == ids.first)) }
                        }
                    }.scrollBounceBehavior(.basedOnSize)
                        .frame(height: CGFloat(min(ids.count, 4) * 44))
                        .background { ChatFloatingSurface() }
                }
                let tabs = HStack(spacing: compact ? 4 : 6) {
                    if !questions.isEmpty {
                        Button {
                            active = nil
                            locate(questions)
                        } label: {
                            HStack(spacing: 5) {
                                Circle().fill(SkiffTheme.statusAttention).frame(width: 6, height: 6)
                                Text(p.text("需要你", "Needs you") + " · " + String(questions.count))
                                Image(systemName: questions.count > 1 ? "chevron.up.chevron.down" : "chevron.up").font(.system(size: 9))
                            }.padding(.horizontal, 9).frame(height: 28)
                                .background(idle, in: RoundedRectangle(cornerRadius: 7))
                                .frame(height: 44).contentShape(Rectangle())
                        }.accessibilityIdentifier("skiff-reply-next")
                            .accessibilityHint(p.text("定位下一条待回复的问题", "Show next unanswered question"))
                    }
                    ForEach(kinds, id: \.self) { kind in
                        tab(kind, count: kind == .queue ? queue.count : rows.filter { $0.kind == kind }.count, compact: compact)
                    }
                }.font(.system(size: compact ? 11 : 12, weight: .medium))
                ViewThatFits(in: .horizontal) {
                    tabs.fixedSize()
                    ScrollView(.horizontal, showsIndicators: false) { tabs }.scrollClipDisabled()
                }.frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .sheet(isPresented: Binding(get: { active == .device }, set: { if !$0 { active = nil } })) {
            deviceSheet(rows.filter { $0.kind == .device })
        }
        .onChange(of: Set(queue.map(\.id)), initial: true) { old, next in
            if active != .device && !next.isEmpty && (old == next || !next.isSubset(of: old)) { active = .queue }
        }
        .onChange(of: kinds) { _, next in
            if let current = active, !next.contains(current) { active = nil }
        }
        .font(.system(size: 12)).buttonStyle(.plain).foregroundStyle(SkiffTheme.inkMuted)
        .frame(maxWidth: 740).padding(.bottom, kinds.isEmpty && questions.isEmpty ? 0 : 4)
    }
}

private struct RuntimeRow: ViewModifier {
    let first: Bool
    func body(content: Content) -> some View {
        content.frame(height: 44).overlay(alignment: .top) {
            if !first {
                LinearStyle.adaptive(dark: 0xFFFFFF, light: 0x0F172A, darkAlpha: 0.075, lightAlpha: 0.07)
                    .frame(height: SkiffTheme.hairline).padding(.trailing, 10)
            }
        }.padding(.leading, 12)
    }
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
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("skiff-device-file-chip")
    }
}

struct AttachmentThumbnail: View {
    @EnvironmentObject private var state: AppState
    var attachment: Attachment
    var size: CGFloat = 96
    @State private var image: CGImage?
    var body: some View {
        Group {
            if let image {
                Image(decorative: image, scale: 1).resizable()
                    .frame(width: size, height: size)
                    .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            } else {
                Image(systemName: "photo")
                    .frame(width: size, height: size)
                    .foregroundStyle(SkiffTheme.muted)
                    .background(SkiffTheme.card, in: RoundedRectangle(cornerRadius: 8))
            }
        }
        .task(id: [state.draftGeneration.uuidString, attachment.id]) {
            image = nil
            guard attachment.size_bytes <= 2 << 20,
                  let data = try? await state.attachmentData(attachment), !Task.isCancelled else { return }
            // Crop the pixels, not an overflowing view whose hit and accessibility frames survive clipping.
            guard let raster = try? attachmentRaster(data, for: attachment, edge: Int(size * 3)) else { return }
            let side = min(raster.width, raster.height)
            image = raster.cropping(to: CGRect(x: (raster.width - side) / 2, y: (raster.height - side) / 2,
                                               width: side, height: side))
        }
    }
}

struct ClearedFile: View {
    @EnvironmentObject private var p: Preferences
    let name: String
    var image = false
    private var icon: String {
        let ext = (name as NSString).pathExtension.lowercased()
        if image || ["png", "jpg", "jpeg", "webp", "gif", "heic"].contains(ext) { return "photo" }
        if ["py", "js", "ts", "sh", "html", "css", "sql"].contains(ext) { return "chevron.left.forwardslash.chevron.right" }
        return "doc.text"
    }
    var body: some View {
        let status = p.text("文件已清理", "File cleared")
        HStack(spacing: 10) {
            Image(systemName: icon).font(.system(size: 16)).foregroundStyle(SkiffTheme.muted)
                .frame(width: 34, height: 34).background(SkiffTheme.muted.opacity(0.12), in: RoundedRectangle(cornerRadius: 9))
            VStack(alignment: .leading, spacing: 2) {
                Text(verbatim: name).font(.subheadline.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1).truncationMode(.middle)
                Text(status).font(.caption).foregroundStyle(SkiffTheme.muted)
            }
        }
        .frame(maxWidth: 226, alignment: .leading)
        .padding(10)
        .background(SkiffTheme.hover, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).strokeBorder(SkiffTheme.hairlineBorder))
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: name + "，" + status))
        .accessibilityIdentifier("session-cleared-file")
    }
}

struct AttachmentRow: View {
    let attachment: Attachment
    var showFile: (() -> Void)?
    @State private var preview = false

    var body: some View {
        if attachment.cleared == true || attachment.deleting == true {
            ClearedFile(name: attachment.filename, image: attachment.isImage)
        } else {
            Button {
                if let showFile { showFile() } else { preview = true }
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "doc").font(.system(size: 14)).foregroundStyle(SkiffTheme.muted)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(attachment.filename).underline().font(.subheadline).foregroundStyle(SkiffTheme.inkMuted).lineLimit(2)
                        Text(attachment.sizeLabel).font(.system(size: 11)).foregroundStyle(SkiffTheme.muted)
                    }
                    Spacer(minLength: 6)
                }
                .padding(.horizontal, 10).padding(.vertical, 8)
                .background(SkiffTheme.canvas, in: RoundedRectangle(cornerRadius: 8))
            }
            .buttonStyle(.plain)
            .fullScreenCover(isPresented: $preview) { AttachmentPage(item: attachment) }
        }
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
    enum Kind { case primary, secondary, ghost, accent, destructive }
    @Environment(\.isEnabled) private var enabled
    let kind: Kind

    init(_ kind: Kind) { self.kind = kind }

    private var foreground: Color {
        switch kind {
        case .primary: SkiffTheme.onAccent
        case .secondary, .ghost: SkiffTheme.inkMuted
        case .accent: SkiffTheme.accentText
        case .destructive: SkiffTheme.danger
        }
    }

    private var background: Color {
        switch kind {
        case .primary: SkiffTheme.accent
        case .secondary: SkiffTheme.selected
        case .ghost: Color.clear
        case .destructive: SkiffTheme.dangerBg
        case .accent: Color.clear
        }
    }

    private var pressedBackground: Color {
        switch kind {
        case .secondary, .ghost: SkiffTheme.selectionBg
        default: background
        }
    }

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(kind == .secondary ? .medium : .semibold))
            .foregroundStyle(foreground)
            .multilineTextAlignment(.center)
            .fixedSize(horizontal: false, vertical: true)
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .frame(minWidth: 52, minHeight: 32)
            .background(configuration.isPressed ? pressedBackground : background,
                        in: RoundedRectangle(cornerRadius: 9, style: .continuous))
            .opacity(enabled ? (configuration.isPressed ? 0.68 : 1) : 0.50)
            .frame(minHeight: 44)
            .contentShape(Rectangle())
    }
}

private struct PaiProposalCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let sessionID: String
    let message: ChatMessage
    let card: QuestionCard
    @State private var persona: String?

    private var deleting: Bool { card.kind == "pai-delete" }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text((deleting ? p.text("删除派派", "Delete Pai") : p.text("创建派派", "Create Pai")) + " · " + card.title).font(.callout.weight(.semibold))
            Text(card.description).font(.subheadline)
            Text(p.text("所属设备", "Device") + " · " + (card.device ?? "—")).font(.caption).foregroundStyle(SkiffTheme.muted)
            if let status = message.settledCardStatus {
                if deleting && status == "confirmed" {
                    Text(p.text("已删除", "Deleted")).font(.caption)
                } else if status == "missing" {
                    Text(p.text("该派派已不存在", "This Pai no longer exists")).font(.caption)
                } else if status == "confirmed", let id = card.bot_id, state.workspace.bots.contains(where: { $0.id == id }) {
                    Button(p.text("已创建 · 打开对话", "Created · Open chat")) { state.navigationRequest = Destination(id: id) }
                        .buttonStyle(MessageActionStyle(.ghost))
                } else {
                    Text(status == "confirmed" ? p.text("已创建 · 暂不可用", "Created · Unavailable") :
                            status == "canceled" ? p.text("已取消", "Canceled") : p.text("已失效", "Expired")).font(.caption)
                }
            } else if (card.deadline ?? .distantPast) <= Date() {
                Text(p.text("已失效", "Expired")).font(.caption)
            } else {
                Group {
                    if deleting {
                        Text(p.text("将清理该派派及相关会话、任务数据，不可撤销。", "This removes the Pai and related chat and task data. This cannot be undone."))
                            .font(.subheadline).foregroundStyle(SkiffTheme.danger).fixedSize(horizontal: false, vertical: true)
                    } else {
                        Button(persona == nil ? p.text("查看完整人设", "View full profile") : p.text("收起人设", "Hide profile")) {
                            if persona == nil { submit("preview") } else { persona = nil }
                        }.buttonStyle(MessageActionStyle(.ghost))
                        if let persona { Text(verbatim: persona).font(.subheadline).fixedSize(horizontal: false, vertical: true) }
                    }
                    MessageActions {
                        if deleting {
                            Button(p.text("确认删除", "Confirm deletion"), role: .destructive) { submit("confirm") }
                                .buttonStyle(MessageActionStyle(.destructive))
                                .disabled(card.target_id?.isEmpty != false || card.title.isEmpty || card.description.isEmpty || card.device?.isEmpty != false)
                        } else {
                            Button(p.text("确认创建", "Confirm creation")) { submit("confirm") }
                                .buttonStyle(MessageActionStyle(.primary)).disabled(persona == nil)
                        }
                        Button(p.text("取消", "Cancel")) { submit("cancel") }.buttonStyle(MessageActionStyle(.ghost))
                    }
                }.disabled(!state.approvalsOnline || state.approvalRequests.contains(message.id) || card.activity_id != message.id ||
                    card.task_id == nil || card.device == nil || card.revision != 1 || (card.deadline ?? .distantPast) <= Date())
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12).linearPanel(SkiffTheme.card, radius: 12)
    }

    private func submit(_ decision: String) {
        Task {
            let text = await state.paiDecision(sessionID: sessionID, message: message, decision: decision)
            if decision == "preview" { persona = text }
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
        message.approvalState(online: (state.approvalsOnline || state.hosts?.deviceDisplay != nil) && !sessionID.isEmpty,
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
                    .buttonStyle(MessageActionStyle(.ghost))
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
        pendingChoice != nil || state.workspaceActionsInFlight.contains(messageID)
    }

    private var quotedParts: [String] {
        let source = card.description
        guard !source.isEmpty, let regex = try? NSRegularExpression(pattern: "「([^」]+)」") else { return [] }
        let range = NSRange(source.startIndex..<source.endIndex, in: source)
        return regex.matches(in: source, range: range).compactMap { match in
            guard match.numberOfRanges > 1, let r = Range(match.range(at: 1), in: source) else { return nil }
            return String(source[r])
        }
    }

    private var targetDisplay: String {
        let quoted = quotedParts
        if action.action == "trigger_update" { return "" }
        if action.action == "disable_device_agent" {
            let matchedNode = state.deviceWorkspace.nodes.first { node in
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
        case "trigger_update": return card.description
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

    @ViewBuilder private var details: some View {
            if !affectedMembers.isEmpty {
                Text(p.text("涉及的派派：", "Affected Pais: ") + affectedMembers.joined(separator: p.text("、", ", ")))
                    .font(.system(size: 13)).foregroundStyle(SkiffTheme.inkMuted)
            }
            if let riskNote {
                Text(riskNote).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted)
            }
    }

    private func button(_ choice: String, label: String) -> some View {
        Button {
            submit(choice)
        } label: {
            HStack(spacing: 6) {
                if pendingChoice == choice {
                    ProgressView().controlSize(.mini).tint(choice == "confirm" ? Color.white : SkiffTheme.muted)
                }
                Text(label)
            }
            .frame(minWidth: 54, minHeight: 32)
        }
        .buttonStyle(MessageActionStyle(choice == "confirm" ? .primary : .secondary))
        .accessibilityIdentifier("skiff-workspace-action-" + choice + "-" + action.proposal_id)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            let verb = action.displayTitle(chinese: p.chinese)
            Text(targetDisplay.isEmpty ? verb : "\(verb) · \(targetDisplay)")
                .font(.callout.weight(.semibold))
            details
            if let status {
                Text(statusText(status))
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(SkiffTheme.muted)
                    .accessibilityIdentifier("skiff-workspace-action-status-" + action.proposal_id)
            } else {
                MessageActions {
                        button("confirm", label: p.text("确认", "Confirm"))
                        button("cancel", label: p.text("取消", "Cancel"))
                }
                .disabled(disabled || inFlight)
                .padding(.top, 8)
            }

            let feedback = (status == nil ? errorText : "")
            if !feedback.isEmpty {
                Text(verbatim: feedback)
                    .font(.footnote).foregroundStyle(SkiffTheme.danger)
                    .accessibilityIdentifier("skiff-workspace-action-error-" + action.proposal_id)
            }
        }
        .foregroundStyle(SkiffTheme.ink)
        .lineLimit(nil)
        .fixedSize(horizontal: false, vertical: true)
        .padding(16)
        .frame(maxWidth: 520, alignment: .leading)
        .linearPanel(SkiffTheme.card, radius: 14, border: .clear)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("skiff-workspace-action-" + action.proposal_id)
    }
}

private struct DecisionOptionRow: View {
    @EnvironmentObject private var p: Preferences
    let index: Int?
    let label: String
    let detail: String?
    let recommended: Bool?
    let selected: Bool
    let toggle: () -> Void

    var body: some View {
        Button(action: toggle) {
            HStack(spacing: 10) {
                ZStack {
                    Circle().fill(selected ? SkiffTheme.accent : SkiffTheme.hover)
                    if selected { Image(systemName: "checkmark").foregroundStyle(.white) }
                    else if let index { Text(String(index + 1)).foregroundStyle(SkiffTheme.muted) }
                    else { Circle().strokeBorder(SkiffTheme.weak, lineWidth: 1.5) }
                }.frame(width: 20, height: 20).font(.caption)
                VStack(alignment: .leading, spacing: 3) {
                    Text(label).foregroundStyle(SkiffTheme.ink)
                    if let detail = detail { Text(detail).font(.caption).foregroundStyle(SkiffTheme.muted) }
                }.font(.subheadline).fixedSize(horizontal: false, vertical: true).multilineTextAlignment(.leading)
                Spacer(minLength: 0)
                if recommended == true {
                    Text(p.text("推荐", "Recommended")).font(.caption2).fixedSize().foregroundStyle(SkiffTheme.accentText)
                        .padding(4).background(SkiffTheme.accent.opacity(0.1), in: RoundedRectangle(cornerRadius: 5))
                }
            }.padding(11).frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .background(selected ? SkiffTheme.accent.opacity(0.1) : LinearStyle.adaptive(dark: 0x1E222C, light: 0xFFFFFF), in: RoundedRectangle(cornerRadius: 11))
                .overlay { if selected { RoundedRectangle(cornerRadius: 11).strokeBorder(SkiffTheme.accent, lineWidth: 1.5) } }
                .contentShape(Rectangle())
        }.buttonStyle(.plain).accessibilityAddTraits(selected ? .isSelected : [])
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
        if let node = state.deviceWorkspace.nodes.first(where: { $0.id == decision.node_id }) { return node.localizedDisplayName(chinese: p.chinese) }
        if decision.node_id == "cloud" { return p.text(AppEdition.cloud.zh, AppEdition.cloud.en) }
        if let name = decision.node_name, !name.isEmpty { return name }
        return nil
    }
    @State private var choice = ""
    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                if let status {
                    let done = status == "confirmed"
                    Label(done ? p.text("已完成决策", "Decision submitted") : p.status(status),
                          systemImage: done ? "checkmark.circle" : "minus.circle")
                        .foregroundStyle(done ? SkiffTheme.success : SkiffTheme.muted)
                        .accessibilityIdentifier("skiff-worker-decision-status-" + decision.question_id)
                } else {
                    Label(decision.live_request != nil ? p.text("权限申请", "Permission request") :
                            decision.isPermission ? p.text("系统权限受阻", "Permission needed") : p.text("需要决策", "Decision needed"),
                          systemImage: decision.isPermission ? "lock.shield" : "questionmark.circle")
                        .foregroundStyle(decision.isPermission ? SkiffTheme.amber : SkiffTheme.accentText)
                }
                Spacer()
                if let nodeName { Text(nodeName).foregroundStyle(SkiffTheme.muted) }
            }.font(.system(size: 12))
            Text(decision.title)
                .font(.callout.weight(.semibold))
                .foregroundStyle(SkiffTheme.ink)
                .fixedSize(horizontal: false, vertical: true)
            if status != nil {
                if let answer = decision.answer, status == "confirmed" {
                    if !answer.option_label.isEmpty { Text(answer.option_label).font(.subheadline) }
                    if !answer.custom_input.isEmpty { Text(answer.custom_input).font(.subheadline).foregroundStyle(SkiffTheme.inkMuted) }
                }
            } else {
                Text(decision.live_request != nil ? decision.summary : NativeMarkdown.summary(decision.summary))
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
                options.disabled(submitting || state.busy)
                if decision.allow_custom_input == true {
                    let placeholder = decision.isPermission ? p.text("补充说明（可选）", "Additional note (optional)") : p.text("补充说明，或直接输入你的决定（可选）…", "Add a note or enter your own decision…")
                    SkiffInputFrame(minHeight: 44, fill: SkiffTheme.canvas) {
                        TextField(placeholder, text: $customInput, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak))
                            .font(.body)
                            .foregroundStyle(SkiffTheme.ink)
                            .textFieldStyle(.plain)
                            .disabled(submitting || state.busy)
                            .accessibilityIdentifier("skiff-worker-decision-input-" + decision.question_id)
                    }
                }
                HStack {
                    Button {
                        submit(decision.options.first(where: \.isCancellation)?.id ?? "cancel", cancel: true)
                    } label: {
                        Text(p.text("取消任务", "Cancel task")).frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                    }.buttonStyle(.plain).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                        .accessibilityIdentifier("skiff-worker-decision-cancel-" + decision.question_id)
                    Spacer()
                    Button(p.text("确认提交", "Confirm")) { submit(choice) }
                        .buttonStyle(MessageActionStyle(.primary))
                        .disabled(choice.isEmpty && (decision.isPermission || customInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
                        .accessibilityIdentifier("skiff-worker-decision-submit-" + decision.question_id)
                }
                    .disabled(submitting || state.busy)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(LinearStyle.adaptive(dark: 0x171A21, light: 0xF8F9FB), in: RoundedRectangle(cornerRadius: 12))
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
        .background(SkiffTheme.amberBg, in: RoundedRectangle(cornerRadius: 8))
    }

    private var options: some View {
        ForEach(Array(decision.options.filter { !$0.isCancellation }.enumerated()), id: \.element.id) { index, option in
            let selected = choice == option.id
            DecisionOptionRow(index: index, label: option.label, detail: option.description,
                              recommended: option.recommended, selected: selected) { choice = selected ? "" : option.id }
                .accessibilityIdentifier("skiff-worker-decision-option-" + decision.question_id + "-" + option.id)
        }
    }

    private func submit(_ id: String, cancel: Bool = false) {
        guard !submitting, !state.busy else { return }
        submitting = true
        Task {
            defer { submitting = false }
            _ = await state.answerWorkerDecision(sessionID: sessionID, messageID: messageID, decision: decision,
                                                  optionID: id, customInput: cancel ? "" : customInput)
        }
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
            let options = route.options ?? state.deviceWorkspace.nodes.filter {
                state.canExecute(on: $0) && $0.readyWorkerEngine != nil
            }.map { ExecutionRoute.Option(id: $0.id, name: $0.displayName, online: $0.online, engines: $0.engines) }
            let online = options.filter { option in
                option.online && state.deviceWorkspace.nodes.contains { $0.id == option.id && state.canExecute(on: $0) }
            }
            if route.status == "node_offline" { Text(p.text("设备离线", "The device is offline")).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted) }
            if route.status == "agent_unavailable" { Text(p.text("设备默认智能体不可用", "The device’s default agent is unavailable")).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted) }
            Menu {
                Picker(p.text("设备", "Device"), selection: $selected) {
                    Text(p.text("请选择", "Select")).tag("")
                    ForEach(online) { node in
                        let name = state.deviceWorkspace.nodes.first { $0.id == node.id }?.localizedDisplayName(chinese: p.chinese) ?? node.name
                        Text(name + (node.recommended == true ? p.text("（推荐）", " (Recommended)") : "")).tag(node.id)
                    }
                }
            } label: {
                let selectedLabel = online.first { $0.id == selected }.map { node in
                    let name = state.deviceWorkspace.nodes.first { $0.id == node.id }?.localizedDisplayName(chinese: p.chinese) ?? node.name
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
            let native = state.deviceWorkspace.nodes.contains { $0.id == selected && ["desktop", "server"].contains($0.type) }
            if native {
                SkiffTextField(placeholder: p.text("起始目录（可选）", "Starting directory (optional)"), text: $directory, axis: .vertical, lineLimit: 1...5, fill: SkiffTheme.canvas)
                    .onChange(of: directory) { _, value in directory = value.filter { !$0.isNewline } }
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            MessageActions {
                Button(p.text("确认执行", "Confirm execution")) {
                    Task { _ = await state.confirmExecution(sessionID: sessionID, nodeID: selected, startingDirectory: native ? directory : nil, messageID: messageID) }
                }
                .buttonStyle(MessageActionStyle(.primary))
                .disabled(disabled || state.busy || !online.contains { $0.id == selected })
                Button(p.text("取消", "Cancel")) {
                    Task { _ = await state.confirmExecution(sessionID: sessionID, confirm: false, messageID: messageID) }
                }
                .buttonStyle(MessageActionStyle(.ghost))
                .disabled(disabled || state.busy)
            }
        }
        .padding(14)
        .linearPanel(SkiffTheme.card, radius: 12)
        .onAppear { selected = route.status == "ready" ? route.node_id ?? "" : "" }
        .onChange(of: selected) { _, _ in directory = "" }
    }
}

private struct ActivityDisclosure<Detail: View>: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var expanded = false
    let id: String
    let line: HandoffLine
    var peer: Bot?
    var target: HandoffCard.Peer?
    var device = false
    var taskID: String?
    var activityID: String?
    var locate: (() -> Void)?
    var openTask: ((WorkspaceTask, String) -> Void)?
    var stop: (() -> Void)?
    @ViewBuilder let detail: () -> Detail

    @State private var historical: WorkspaceTask?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.18)) { expanded.toggle() }
            } label: {
                HStack(spacing: 6) {
                    Text(line.verb).fixedSize()
                    if let peer, !line.system { MemberAvatar(bot: peer, size: 20) }
                    else { Image(systemName: line.system ? "network" : device ? "laptopcomputer" : "person.crop.circle") }
                    Text(line.name).fontWeight(.semibold).foregroundStyle(SkiffTheme.ink).layoutPriority(1)
                    if !line.subject.isEmpty { Text(line.subject) }
                    Image(systemName: "chevron.right").font(.caption2)
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .font(.subheadline).lineLimit(1).foregroundStyle(SkiffTheme.muted)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(line.label)
            .accessibilityIdentifier("activity-toggle-" + id)
            .accessibilityValue(expanded ? p.text("收起", "Collapse") : p.text("展开", "Expand"))
            if expanded {
                VStack(alignment: .leading, spacing: 7) {
                    detail()
                    let matches = state.workspace.tasks.filter { task in
                        taskID.map { task.id == $0 } ?? (task.handoffActivity(activityID ?? "") != nil)
                    }
                    let live = matches.count == 1 ? matches.first : nil
                    MessageActions {
                        if let locate {
                            Button(action: locate) {
                                HStack(spacing: 5) {
                                    Image(systemName: "viewfinder").accessibilityHidden(true)
                                    Text(p.text("定位原消息", "Locate original message"))
                                }
                            }
                            .buttonStyle(MessageActionStyle(.ghost))
                            .accessibilityIdentifier("activity-locate-" + id)
                        }
                        if let openTask, let activityID, let linked = live ?? historical, linked.handoffActivity(activityID) != nil {
                            Button { openTask(linked, activityID) } label: {
                                HStack(spacing: 6) {
                                    Text(p.text("查看动态详情", "View activity details"))
                                    Image(systemName: "chevron.right").font(.caption2).accessibilityHidden(true)
                                }
                            }.accessibilityIdentifier("activity-task-" + id)
                        }
                        if let target, let peer, !line.system {
                            Button {
                                Task {
                                    do {
                                        try await state.prepareSearchTarget(.conversation(botID: peer.id, sessionID: target.session_id, messageID: target.message_id))
                                        state.searchMessageJump = .init(sessionID: target.session_id, messageID: target.message_id)
                                        state.navigationRequest = Destination(id: peer.id, conversation: target.session_id)
                                    } catch { state.error = error }
                                }
                            } label: {
                                HStack { Text(p.text("切到", "Switch to ") + line.name); Image(systemName: "arrow.left.arrow.right") }
                            }
                            .accessibilityIdentifier("activity-peer-" + id)
                        }
                        if let stop {
                            Button(p.text("停止", "Stop"), action: stop)
                                .disabled(state.busy).accessibilityIdentifier("activity-stop-" + id)
                        }
                    }.buttonStyle(MessageActionStyle(.accent))
                    .task(id: state.taskRevision) {
                        historical = nil
                        guard openTask != nil, matches.isEmpty, let taskID, !taskID.isEmpty, let activityID, !activityID.isEmpty else { return }
                        let source = state.activeConversation
                        let found = try? await state.prepareSearchTarget(.task(id: taskID))
                        guard !Task.isCancelled, source == state.activeConversation, found?.id == taskID else { return }
                        historical = found
                    }
                    .onDisappear { historical = nil }
                }
                .font(.subheadline).foregroundStyle(SkiffTheme.ink)
                .padding(.leading, 14).overlay(alignment: .leading) { Rectangle().fill(SkiffTheme.muted.opacity(0.25)).frame(width: 1) }
                .padding(.bottom, 10).transition(.opacity)
            }
        }
    }
}

private struct CollaborationCard: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let collaboration: BotCollaboration
    let openTask: (WorkspaceTask, String) -> Void
    var body: some View {
        let target = state.workspace.bots.first { $0.id == collaboration.to_bot_id }
        let name = target?.displayName(chinese: p.chinese) ?? p.text("派派", "Pai")
        let title = NativeMarkdown.summary(collaboration.title)
        ActivityDisclosure(id: collaboration.id, line: HandoffLine("out", name, title, p.chinese),
                           peer: target, taskID: collaboration.task_id, activityID: collaboration.activity_id ?? collaboration.id, openTask: openTask) {
            Text(title)
            Button(p.text("查看协作会话", "View conversation")) {
                state.navigationRequest = Destination(id: collaboration.to_bot_id, conversation: collaboration.target_session_id)
            }.accessibilityIdentifier("skiff-collaboration-" + collaboration.id)
        }
    }
}

struct HandoffRow: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let card: HandoffCard
    var current: Bot?
    var openTask: ((WorkspaceTask, String) -> Void)?
    var jump: ((String) -> Void)?

    var body: some View {
        if let jump, card.from_kind == "pai" || card.from_kind == "device" {
            let device = card.to_kind == "device" || card.from_kind == "device"
            let incoming = card.incoming(current?.id, name: current?.name)
            let peerID = incoming ? card.from_bot_id : card.to_bot_id
            let raw = incoming ? card.from_name : card.to_name
            let peer = device ? nil : state.workspace.bots.first { $0.id == peerID && $0.deleting_at == nil }
            let name = peer?.displayName(chinese: p.chinese) ?? raw ?? (device ? p.text("设备", "Device") : p.text("派派", "Pai"))
            let line = card.line(name: name, incoming: incoming, chinese: p.chinese)
            let source = incoming && card.receipt && !line.system ? card.reply_to_message_id : nil
            ActivityDisclosure(id: card.id, line: line, peer: peer, target: card.peer, device: device,
                               taskID: card.task_id, activityID: card.activity_id, locate: source.map { message in { jump(message) } },
                               openTask: openTask, stop: card.active && !incoming ? stop : nil) {
                let me = current?.displayName(chinese: p.chinese)
                let from = incoming ? line.name : me ?? sender
                let to = incoming ? me ?? card.to_name ?? p.text("派派", "Pai") : line.name
                if !card.receipt, !card.description.isEmpty {
                    Text(NativeMarkdown.summary(card.description)).textSelection(.enabled)
                }
                if card.isReference || (card.to_kind == "pai" && card.description.isEmpty) {
                    ReferenceDetail(card: card)
                } else {
                    HandoffFiles(card: card)
                }
                let date = Conversation.parseDate(card.created_at)
                let time = date == .distantPast ? nil : date.formatted(date: .omitted, time: .standard)
                let duration = card.elapsed_ms.map { ChatThinking.durationLabel(max(1, $0 / 1000), chinese: p.chinese) }
                Text(["\(from) → \(to)", time, duration.map { p.text("用时 ", "Took ") + $0 }, card.executionLabel(chinese: p.chinese)]
                    .compactMap { $0 }.joined(separator: " · "))
                    .font(.caption.monospacedDigit()).foregroundStyle(SkiffTheme.muted)
            }
        } else {
            VStack(alignment: .leading, spacing: 7) {
                HStack {
                    Text(card.task_code ?? "")
                    Text(sender).lineLimit(1)
                    Image(systemName: "arrow.right")
                    Text(card.to_name ?? (card.to_kind == "device" ? p.text("设备", "Device") : p.text("派派", "Pai"))).lineLimit(1)
                    Spacer()
                    TaskStatusBadge(status: card.displayStatus)
                }.font(.caption)
                Text(card.description).font(.subheadline)
                if card.active {
                    if let note = card.progress_note { Text(note).font(.caption) }
                    if let stop { Button(p.text("停止", "Stop"), action: stop) }
                } else if !card.receipt, let summary = card.result_summary { Text(summary).font(.subheadline) }
                if card.receipt || card.active || !card.need_callback { HandoffFiles(card: card) }
            }.padding(12).linearPanel(Color.clear, radius: 12)
        }
    }

    private var sender: String {
        if let name = card.from_name, !name.isEmpty { return name }
        switch card.from_kind {
        case "device": return p.text("设备", "Device")
        case "pai": return p.text("派派", "Pai")
        case "schedule": return p.text("定时", "Schedule")
        default: return p.text("主人", "Owner")
        }
    }

    private var stop: (() -> Void)? {
        if card.to_kind == "device" {
            guard let row = state.workspace.workers.first(where: { $0.id == card.id }),
                  let session = row.session_id, row.status == "running" || row.status == "queued" else { return nil }
            return { Task { await state.cancelWorkers(sessionID: session, activities: [row.stop_id ?? row.id]) } }
        }
        guard let order = state.workspace.collaborations.first(where: { $0.id == card.id }) else { return nil }
        return { Task { await state.cancelCollaboration(order) } }
    }
}

private struct ReferenceDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let card: HandoffCard
    @State private var text = ""
    @State private var offset = 0
    @State private var next: Int?
    @State private var failed = false
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if failed && text.isEmpty {
                Text(p.text("暂时无法读取", "Unavailable"))
            } else if text.isEmpty {
                ProgressView()
            } else {
                Text(verbatim: NativeMarkdown.summary(text)).textSelection(.enabled)
                if let next {
                    Button(p.text("下一页", "Next page")) { offset = next }
                }
            }
            HandoffFiles(card: card)
        }
        .recoveringRead(id: offset) {
            if card.output_report_id == nil, !card.referenceBody.isEmpty {
                text = card.referenceBody
                return true
            }
            guard let task = card.task_id, let session = state.session else { failed = true; return true }
            do {
                if let id = card.output_report_id {
                    let page = try await state.repository.taskReport(task, report: id, offset: offset)
                    guard !Task.isCancelled, session == state.session else { return true }
                    text = page.text
                    next = page.next_offset < page.report_chars ? page.next_offset : nil
                } else {
                    let page = try await state.repository.taskCards(task, before: 0, cardID: card.id)
                    guard !Task.isCancelled, session == state.session else { return true }
                    if let activity = page.cards.first(where: { $0.id == card.id && $0.task_id == task }) {
                        text = card.receipt || card.description.isEmpty ? activity.description : activity.referenceBody
                    }
                }
                failed = text.isEmpty
            } catch { if !Task.isCancelled { failed = true }; throw error }
            return true
        }
    }
}

private struct HandoffFiles: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let card: HandoffCard
    @State private var report: ReportPage?
    @State private var selected: HandoffCard.FileRef?
    @State private var failed = false

    var body: some View {
        ForEach((card.attachments ?? []).filter { $0.ref != card.output_report_id }, id: \.ref) { file in
            if file.managed_copy == true {
                Text(verbatim: file.display_name).font(.footnote)
            } else if file.kind == "report" {
                Button(file.display_name) { load(file, offset: 0) }
            } else {
                AttachmentRow(attachment: Attachment(id: file.ref, filename: file.display_name, mime_type: "application/octet-stream", size_bytes: file.size, kind: "file", content_url: "/api/v1/attachments/" + file.ref + "/content"))
            }
        }
        if failed { Text(p.text("附件无法读取", "Cannot read attachment")).font(.caption) }
        if let report, let selected {
            ScrollView { Text(report.text).textSelection(.enabled) }.frame(maxHeight: 280)
            if report.next_offset < report.report_chars {
                Button(p.text("下一页", "Next page")) { load(selected, offset: report.next_offset) }
            }
            Button(p.text("收起", "Close")) { self.report = nil }
        }
    }

    private func load(_ file: HandoffCard.FileRef, offset: Int) {
        guard let task = file.task_id ?? card.task_id, let session = state.session else { return }
        selected = file
        Task {
            do {
                let page = try await state.repository.taskReport(task, report: file.ref, offset: offset)
                guard session == state.session, selected == file else { return }
                report = page
                failed = false
            } catch { failed = true }
        }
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
            Text(status == "running" && review ? p.text("协作中", "Collaborating") :
                 status == "waiting_user" && review ? p.text("去确认", "Review") : p.status(status))
        }
        .font(.system(size: 11.5))
        .foregroundStyle(SkiffTheme.muted)
        .fixedSize()
    }
}

private struct QuoteSummary: View, Equatable {
    let content: String
    var body: some View { Text(verbatim: NativeMarkdown.summary(content)) }
}

func messageTimeStyle(_ date: Date, today: Date, locale: Locale, calendar: Calendar = .current) -> Date.FormatStyle {
    var style = Date.FormatStyle.dateTime.hour().minute().locale(locale)
    style.timeZone = calendar.timeZone
    if calendar.isDate(date, inSameDayAs: today) { return style }
    style = style.month(.abbreviated).day()
    return calendar.isDate(date, equalTo: today, toGranularity: .year) ? style : style.year()
}

@MainActor private func replyBadge(_ label: String, waiting: Bool) -> some View {
    Text(label)
        .font(.system(size: 11, weight: .medium))
        .foregroundStyle(waiting ? SkiffTheme.danger : SkiffTheme.muted)
        .padding(.horizontal, 6).padding(.vertical, 2)
        .background(waiting ? SkiffTheme.dangerBg : SkiffTheme.surface, in: RoundedRectangle(cornerRadius: 5))
}

private struct MessageTimestamp: ViewModifier {
    @EnvironmentObject private var p: Preferences
    @Environment(\.locale) private var locale
    @EnvironmentObject private var state: AppState
    @State private var hovering: String?
    let message: ChatMessage
    let today: Date
    let sending: Bool
    let canCopy: Bool
    let canReply: Bool

    let reply: () -> Void
    private static let copyIcon = Path { path in
        path.addRoundedRect(in: CGRect(x: 5, y: 5, width: 8, height: 8), cornerSize: CGSize(width: 1.8, height: 1.8))
        path.move(to: CGPoint(x: 2.5, y: 9))
        path.addQuadCurve(to: CGPoint(x: 1, y: 7.5), control: CGPoint(x: 1, y: 9))
        path.addLine(to: CGPoint(x: 1, y: 2.5))
        path.addQuadCurve(to: CGPoint(x: 2.5, y: 1), control: CGPoint(x: 1, y: 1))
        path.addLine(to: CGPoint(x: 7.5, y: 1))
        path.addQuadCurve(to: CGPoint(x: 9, y: 2.5), control: CGPoint(x: 9, y: 1))
    }
    static let replyIcon = Path { path in
        path.addLines([CGPoint(x: 6, y: 2), CGPoint(x: 1, y: 6.5), CGPoint(x: 6, y: 11)])
        path.move(to: CGPoint(x: 1, y: 6.5))
        path.addLine(to: CGPoint(x: 7.5, y: 6.5))
        path.addQuadCurve(to: CGPoint(x: 13, y: 12), control: CGPoint(x: 13, y: 6.5))
    }

    private var paired: Bool { canCopy && canReply }

    private var actions: some View {
        HStack(spacing: 0) {
            if canCopy {
                action("copy", Self.copyIcon, p.text("复制", "Copy")) {
                    if let text = message.transcriptText { state.copyText(text) }
                }
            }
            if canReply {
                if message.awaitingReply {
                    let label = p.text("回复", "Reply")
                    Button(action: reply) {
                        replyBadge(label, waiting: true)
                            .padding(.horizontal, 6)
                            .frame(minWidth: 44, minHeight: 44)
                            .fixedSize().contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .hoverEffect(.highlight)
                    .help(label)
                    .accessibilityIdentifier("skiff-message-reply-" + message.id)
                } else {
                    action("reply", Self.replyIcon, p.text("回复", "Reply"), reply)
                }
            }
        }
        .padding(.leading, paired ? -27 : -15)
        .padding(.vertical, -8)
    }

    private func action(_ name: String, _ icon: Path, _ label: String, _ perform: @escaping () -> Void) -> some View {
        let hovering = self.hovering == name
        return Button(action: perform) {
            icon.stroke(style: StrokeStyle(lineWidth: 1.2, lineCap: .round, lineJoin: .round))
                .frame(width: 14, height: 14)
                .scaleEffect(name == "copy" ? 0.72 : 0.82)
                .foregroundStyle(hovering ? SkiffTheme.ink : SkiffTheme.weak)
                .frame(width: 24, height: 24)
                .background(hovering ? SkiffTheme.adaptive(dark: 0xFFFFFF, light: 0x0F172A, darkAlpha: 0.08, lightAlpha: 0.06) : .clear,
                            in: RoundedRectangle(cornerRadius: 6))
                // Move only the ink inward. The adjacent targets stay 44 pt apart.
                .offset(x: paired ? (name == "copy" ? 12 : -3) : 0)
                .frame(width: 44, height: 44)
                .onHover { self.hovering = $0 ? name : nil }
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(label)
        .accessibilityLabel(label)
        .accessibilityIdentifier("skiff-message-" + name + "-" + message.id)
    }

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
            let date = message.isHandoff ? nil : message.timestamp
            let hasActions = canCopy || canReply
            if hasActions || date != nil {
                HStack(spacing: 0) {
                    if hasActions { actions }
                    if let date {
                        let style = messageTimeStyle(date, today: today, locale: locale)
                        Group {
                            if date < today {
                                ViewThatFits(in: .horizontal) {
                                    Text(date, format: style)
                                    Text(date, format: style.month(.defaultDigits))
                                }
                            } else {
                                Text(date, format: style)
                            }
                        }
                        .font(.system(size: 11).monospacedDigit())
                        .foregroundStyle(SkiffTheme.weak)
                        .lineLimit(1)
                        .accessibilityValue(sending ? p.text("发送中", "Sending") : "")
                        .accessibilityIdentifier("skiff-message-time-" + message.id)
                    }
                }
            }
        }
    }
}

extension ChatMessage {
    var failureReason: String {
        let reason = error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return reason.isEmpty ? content.trimmingCharacters(in: .whitespacesAndNewlines) : reason
    }

    var transcriptText: String? {
        if replyFailed { return nil }
        if question_card?.workspaceRequest == true && workspaceAction == nil { return nil }
        if replyQuestion {
            return [content, question_card?.description, workerDecision?.summary, question_card?.title]
                .compactMap { $0 }.first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        }
        guard task_card == nil, question_card?.collaboration == nil, !isApproval, !isPaiProposal,
              content != workerDecision?.summary, !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        return content
    }

    var isSettled: Bool {
        interrupted != true && (status == nil || status == "sent" || status == "completed")
    }

}

private extension ChatMessage {
    var isHandoff: Bool { question_card?.collaboration != nil || task_card.map { $0.from_kind == "device" || $0.from_kind == "pai" } == true }
    var timelineKey: String {
        if user, let key = client_message_id, !key.isEmpty { return "intent:" + key }
        return id
    }
}

private struct SendFailureIndicator: ViewModifier {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let send: AppState.LocalSend?
    @State private var confirming = false

    func body(content: Content) -> some View {
        if let send, let failure = send.failure {
            let title = p.text("发送失败", "Send failed")
            HStack(spacing: 0) {
                Button { Task { @MainActor in confirming = true } } label: {
                    Image(systemName: "exclamationmark.circle.fill")
                        .font(.system(size: 18)).symbolRenderingMode(.palette)
                        .foregroundStyle(.white, SkiffTheme.danger)
                        .frame(width: 44, height: 44).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(title)
                .accessibilityIdentifier("skiff-send-failed")
                .alert(title, isPresented: $confirming) {
                    Button(p.text("取消", "Cancel"), role: .cancel) {}
                    Button(p.text("重新发送", "Resend")) {
                        Task {
                            guard state.activeConversation == send.sessionID else { return }
                            await state.retrySend(send.id)
                        }
                    }
                    .disabled(state.hosts?.canChat(send.bot.id, display: true) == false)
                } message: {
                    if state.networkAvailable == false {
                        Text(p.text("网络未连接，请联网后重发。", "You’re offline. Reconnect before resending."))
                    } else if failure == .rejected {
                        Text(p.text("消息未发送，要重发吗？", "Message not sent. Resend?"))
                    } else if failure == .offline {
                        Text(p.text("发送时网络未连接，要重发吗？", "You were offline. Resend this message?"))
                    } else if failure == .hostOffline {
                        Text(p.text("派派所在的设备已离线，请在设备上线后重发。", "This Pai’s device is offline. Resend when it’s online."))
                    } else {
                        Text(p.text("未能确认消息是否送达，要重发吗？", "Delivery couldn’t be confirmed. Resend this message?"))
                    }
                }
                content
            }
        } else {
            content
        }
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
            let reason = message.user ? p.text("发送失败", "Delivery failed") : message.failureReason
            Label(reason.isEmpty ? p.text("回复失败，请重试", "The reply failed. Try again.") : p.cliHint(reason) ?? reason, systemImage: "exclamationmark.circle")
                .font(.system(size: 12))
                .foregroundStyle(SkiffTheme.danger)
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

private struct PendingTaskCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let card: QuestionCard
    let message: ChatMessage
    let source: String
    @State private var selections: [String: [String]] = [:]
    @State private var note = ""
    private var fields: [QuestionField] {
        if !card.fields.isEmpty { return card.fields }
        return [QuestionField(id: "item", label: "", mode: "single", options: [QuestionOption(id: "yes", label: p.text("确认", "Confirm"))])]
    }

    private func selected(_ field: QuestionField) -> [String] {
        selections[field.id] ?? field.default ?? []
    }

    private var answer: String {
        var lines: [String] = []
        for field in fields {
            let labels = field.options.filter { selected(field).contains($0.id) }.map(\.label)
            if !labels.isEmpty {
                let prefix = field.label.isEmpty ? "" : field.label + p.text("：", ": ")
                lines.append(prefix + labels.joined(separator: p.text("、", ", ")))
            }
        }
        lines.append(note.trimmingCharacters(in: .whitespacesAndNewlines))
        return lines.filter { !$0.isEmpty }.joined(separator: "\n")
    }

    private func submit(_ cancel: Bool) {
        Task {
            _ = await state.answerTask(message, decision: cancel ? "" : answer, cancel: cancel)
        }
    }

    var body: some View {
        let pending = message.pendingCard
        let done = message.settledCardStatus == "confirmed"
        let implicitChoice = card.fields.isEmpty
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Label(pending ? p.text("需要决策", "Decision needed") : done ? p.text("已完成决策", "Decision submitted") : p.status(message.card_status ?? "expired"),
                      systemImage: pending ? "questionmark.circle" : done ? "checkmark.circle" : "minus.circle")
                    .foregroundStyle(done ? SkiffTheme.success : SkiffTheme.accentText)
                Spacer()
                Text(source).foregroundStyle(SkiffTheme.muted)
            }.font(.caption)
            Text(card.title).font(.callout.weight(.semibold)).foregroundStyle(SkiffTheme.ink)
            if pending {
                if !card.description.isEmpty { Text(card.description).font(.subheadline).foregroundStyle(SkiffTheme.muted) }
                ForEach(fields) { field in
                    if !field.label.isEmpty { Text(field.label).font(.subheadline.weight(.medium)) }
                    ForEach(Array(field.options.enumerated()), id: \.element.id) { index, option in
                        let ids = selected(field)
                        let checked = ids.contains(option.id)
                        DecisionOptionRow(index: implicitChoice ? nil : index,
                                          label: implicitChoice ? p.text("同意此计划", "Agree to this plan") : option.label,
                                          detail: option.reason, recommended: option.recommended, selected: checked) {
                            selections[field.id] = checked ? ids.filter { $0 != option.id } : field.mode == "multiple" ? ids + [option.id] : [option.id]
                        }.disabled(option.online == false)
                    }
                }
                SkiffInputFrame(minHeight: 44, fill: SkiffTheme.canvas) {
                    TextField(implicitChoice ? (selections["item"]?.isEmpty != false
                              ? p.text("或输入其他决定", "Or enter another decision")
                              : p.text("补充说明（可选）", "Add a note (optional)"))
                              : p.text("补充说明，或直接输入你的决定（可选）…", "Add a note or enter your own decision…"), text: $note)
                        .font(.body).textFieldStyle(.plain)
                }
                HStack {
                    Button { submit(true) } label: {
                        Text(p.text("取消任务", "Cancel task")).frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                    }.buttonStyle(.plain).foregroundStyle(SkiffTheme.muted)
                    Spacer()
                    Button(implicitChoice ? p.text("提交决定", "Submit decision") : p.text("确认提交", "Confirm")) { submit(false) }.buttonStyle(MessageActionStyle(.primary)).disabled(answer.isEmpty)
                }.font(.subheadline)
            } else if let decision = card.decision, !decision.isEmpty {
                Text(decision).font(.subheadline)
            }
        }.disabled(state.busy).padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(LinearStyle.adaptive(dark: 0x171A21, light: 0xF8F9FB), in: RoundedRectangle(cornerRadius: 12))
    }
}

// Parse blocks locally, never load HTML or remote images. Inline formatting
// is handled by Foundation. Local results must match this reply's manifest.
enum MarkdownBlock: Equatable {
    case paragraph(String), heading(Int, String), listItem(String, String, indent: Int = 0), quote(String), code(String), table([[String]])

    func replyGap(after previous: MarkdownBlock?) -> CGFloat {
        guard let previous else { return 0 }
        switch (previous, self) {
        case (_, .heading(2, _)): return 18
        case (.heading, _): return 7
        case (.listItem, .listItem): return 4
        case (_, .heading(3, _)): return 18
        case (.table, _): return 12
        default: return 13
        }
    }
}
enum NativeMarkdown {
    static func summary(_ source: String) -> String {
        guard !source.isEmpty else { return "" }
        var markdown = source
        // Stored receipts may have lost line breaks. Only recover unmistakable list markers.
        if !source.contains(where: \.isNewline) {
            markdown = markdown.replacingOccurrences(
                of: #"((`+).*?\2(?!`))|(?<=[ \t])(?:[-+*]|[0-9]{1,9}[.)])[ \t]+(?:\[[ xX]\][ \t]+|(?=(?:\*\*[^*]+\*\*|__[^_]+__)[ \t]*[:：]))"#,
                with: "$1", options: .regularExpression
            ).replacingOccurrences(
                of: #"(`{3,})([A-Za-z][\w.+-]*)[ \t]+([^`]+?)\1(?!`)"#,
                with: "\n\n$1$2\n$3\n$1\n\n", options: .regularExpression
            )
        }
        guard let value = try? AttributedString(markdown: markdown) else {
            return source.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        }
        var text = ""
        var block: Int?
        for run in value.runs {
            let content = String(value[run.range].characters)
            let components = run.presentationIntent?.components ?? []
            let nextBlock = components.first?.identity
            if nextBlock != block {
                text += " "
                block = nextBlock
                let isListParagraph = components.contains { component in
                    if case .listItem = component.kind { return true }
                    return false
                }
                if case .paragraph? = components.first?.kind, isListParagraph,
                   run.inlinePresentationIntent?.contains(.code) != true {
                    text += content.replacingOccurrences(of: #"^\[[ xX]\](?:\s+|$)"#, with: "", options: .regularExpression)
                    continue
                }
            }
            // Foundation uses an object replacement character for images with no alt text.
            if content != "\u{FFFC}" { text += content }
        }
        return text.replacingOccurrences(of: #"(?i)file://[^\s<>]+"#, with: "", options: .regularExpression)
            .split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }

    static func imagePath(_ source: String, origin: String) -> String? {
        let path = source.hasPrefix(origin + "/") ? String(source.dropFirst(origin.count)) : source
        guard !path.hasPrefix("/api/v1/message-resources/") else { return nil }
        return path.wholeMatch(of: #/\/api\/(?:v1\/attachments\/[a-zA-Z0-9_-]+\/content|(?:[a-zA-Z0-9_-]+\/)*[a-zA-Z0-9_-]+\.(?:png|jpe?g|gif|webp))/#) == nil ? nil : path
    }

    static func taskCode(_ url: URL) -> String? {
        guard url.scheme?.lowercased() == "task" else { return nil }
        let code = String(url.absoluteString.dropFirst(5))
        return validTaskCode(code) ? code.uppercased() : nil
    }

    static func inline(_ source: String, results: [String: MessageResult] = [:]) -> AttributedString {
        var value = (try? AttributedString(markdown: source, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(source)
        for run in value.runs {
            if let link = run.link, !safeLink(link), taskCode(link) == nil, resultPath(link, links: results) == nil { value[run.range].link = nil }
        }
        return value
    }
    static func tableText(_ rows: [[String]]) -> String {
        rows.map { row in
            row.map { String(inline($0).characters).replacingOccurrences(of: "\t", with: " ") }.joined(separator: "\t")
        }.joined(separator: "\n")
    }
    static func numericColumns(_ rows: [[String]]) -> Set<Int> {
        guard let header = rows.first else { return [] }
        let number = #/[+-]?(?:[0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)(?:\.[0-9]+)?[%％]?/#
        return Set(header.indices.filter { column in
            var found = false
            for row in rows.dropFirst() {
                var value = row[column].trimmingCharacters(in: .whitespaces)
                if value.isEmpty { continue }
                if value.hasPrefix("**") || value.hasPrefix("`") { value = String(inline(value).characters) }
                guard value.wholeMatch(of: number) != nil else { return false }
                found = true
            }
            return found
        })
    }
    static func codeParts(_ content: String, reply: Bool) -> (language: String, code: String) {
        guard let newline = content.firstIndex(of: "\n") else { return ("", content) }
        let info = content[..<newline]
        let language = reply ? String(info.prefix { !$0.isWhitespace }) : String(info)
        let valid = language.wholeMatch(of: #/[a-zA-Z0-9_+.#-]*/#) != nil
        if !valid && !reply { return ("", content) }
        return (valid ? language : "", String(content[content.index(after: newline)...]))
    }
    static func safeLink(_ url: URL) -> Bool {
        ["https", "http"].contains(url.scheme?.lowercased() ?? "") && url.host != nil && url.user == nil && url.password == nil
    }
    static func blocks(_ source: String) -> [MarkdownBlock] { blocks(source, tables: true) }
    static func blocks(_ source: String, tables: Bool) -> [MarkdownBlock] {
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
            if tables && i + 1 < lines.count && trimmed.contains("|") && separator(lines[i + 1]) && cells(trimmed).count == cells(lines[i+1]).count {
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
                let indent = line.prefix(while: \.isWhitespace).reduce(0) { $0 + ($1 == "\t" ? 4 : 1) }
                result.append(.listItem(["-", "+", "*"].contains(label) ? "•" : label, String(trimmed[marker.upperBound...]), indent: indent))
                i += 1; continue
            }
            paragraph.append(line); i += 1
        }
        flush()
        return result
    }
}

private struct CodeRun: TextAttribute {}

private struct StreamingText: View {
    let text: Text
    let streaming: Bool
    var tintCode = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    @ViewBuilder private var cursor: some View {
        let mark = Capsule().fill(LinearStyle.adaptive(dark: 0x8E98FF, light: 0x5E6AD2))
        if reduceMotion {
            mark
        } else {
            TimelineView(.animation(minimumInterval: 1 / 24)) { tick in
                mark.opacity(0.68 + 0.32 * cos(tick.date.timeIntervalSinceReferenceDate * 4))
            }
        }
    }

    var body: some View {
        if streaming || tintCode {
            // Decorate the native text after layout, without changing selection or wrapping.
            text.backgroundPreferenceValue(Text.LayoutKey.self) { layouts in
                if let entry = layouts.first {
                    GeometryReader { proxy in
                        let origin = proxy[entry.origin]
                        if tintCode {
                            Path { path in
                                for line in entry.layout {
                                    for run in line where run[CodeRun.self] != nil {
                                        let rect = run.typographicBounds.rect.insetBy(dx: -3, dy: -1)
                                        path.addRoundedRect(in: rect, cornerSize: CGSize(width: 4, height: 4))
                                    }
                                }
                            }
                            .fill(SkiffTheme.replyCodeBg)
                            .offset(x: origin.x, y: origin.y)
                        }
                        if streaming, let line = entry.layout.last {
                            let rect = line.typographicBounds.rect
                            let x = line.last?.layoutDirection == .rightToLeft ? rect.minX - 4 : rect.maxX + 2
                            cursor.frame(width: 2, height: max(1, rect.height - 2))
                                .offset(x: origin.x + x, y: origin.y + rect.minY + 1)
                        }
                    }
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
                }
            }
        } else {
            text
        }
    }
}

// NativeMarkdown closes paragraphs, quotes, lists and tables at a blank
// line. A fence may span that boundary, so keep it in the reparsed tail.
final class StreamingBlocks {
    private var prefix = ""
    private var sealed: [MarkdownBlock] = []

    func blocks(_ source: String, parse: (String) -> [MarkdownBlock] = NativeMarkdown.blocks) -> [MarkdownBlock] {
        if !source.utf8.starts(with: prefix.utf8) { prefix = ""; sealed = [] }
        let tail = source[String.Index(utf16Offset: prefix.utf16.count, in: source)...]
        if let end = tail.range(of: "\n\n", options: .backwards)?.upperBound {
            let complete = tail[..<end]
            if !complete.contains("```") && !complete.contains("~~~") {
                sealed += parse(String(complete))
                prefix += complete
                return tail[end...].isEmpty ? sealed : sealed + parse(String(tail[end...]))
            }
        }
        return sealed + parse(String(tail))
    }
}

@Observable private final class VisibleReplies {
    @ObservationIgnored var texts: [String: String] = [:]
    var final: [String: String] = [:]
    var retry: Set<String> = []
    func body(_ message: ChatMessage) -> String? {
        guard message.role == "assistant", message.full_text_length != nil, let turn = message.turn_id,
              let value = final[message.id] ?? texts[turn], !value.isEmpty else { return nil }
        return value
    }
}

private struct StreamText: View {
    @State private var parser = StreamingBlocks()
    @ObservedObject var signal: StreamSignal
    let state: AppState
    let sessionID: String
    let streamed: VisibleReplies

    var body: some View {
        if let entry = state.liveChatStreams.entries[sessionID], entry.signal === signal {
            MarkdownText(content: entry.stream.text, reply: true, streaming: !entry.ended, parser: parser)
                .onChange(of: entry.stream.text, initial: true) { _, value in
                    if !value.isEmpty { streamed.texts[entry.stream.turn_id] = value }
                }
        }
    }
}

@MainActor
struct MessageTypography: DynamicProperty {
    static let base: CGFloat = 17
    static let userSpacing: CGFloat = 3
    @EnvironmentObject private var preferences: Preferences
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var size: CGFloat {
        // ScaledMetric rounds layout distances to pixels, unlike the preferred font size.
        let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
        return UIFont.preferredFont(forTextStyle: .body, compatibleWith: traits).pointSize * preferences.messageScale
    }
    var font: Font { .system(size: size) }
    var scale: CGFloat { size / Self.base }
}

private struct MessageStyle: Equatable {
    let scale: CGFloat
    let isReply: Bool
    var reply: Self? { isReply ? self : nil }
    var codeFont: Font { font(isReply ? 12 : 12.5, design: .monospaced) }

    func font(_ size: CGFloat, _ weight: Font.Weight = .regular, design: Font.Design = .default) -> Font {
        .system(size: size * scale, weight: weight, design: design)
    }
}

struct ChatResults {
    let links: [String: MessageResult]
    let images: [MessageResult]
    let session: String
    let owner: UUID
    let reply: String
    let reveal: (String) -> Void
    let present: (ResourceRoute) -> Void
    var players: [String: MediaPlayhead] = [:]

    func route(_ result: MessageResult) -> ResourceRoute {
        ResourceRoute(sessionID: session, card: result.card, item: result.item, owner: owner,
                      kind: result.item.previewKind(), replyID: reply, gallery: images,
                      player: players[result.card.path + result.item.suffix])
    }

    @discardableResult
    func open(_ url: URL) -> Bool {
        guard let path = NativeMarkdown.resultPath(url, links: links), let result = links[path] else { return false }
        if let player = players[path] {
            player.pause()
            switch url.fragment {
            case "cover", "gallery": present(route(player.frame))
            case "table":
                player.table = true
                reveal(reply + path + "#table")
            case "time": reveal(reply + path)
            case let part? where part.hasPrefix("at="):
                if let n = Int(part.dropFirst(3)), player.range.contains(n) {
                    player.seek(n)
                    reveal(reply + path)
                }
            default: present(route(result))
            }
        } else { present(route(result)) }
        return true
    }
}

private struct InlinePicture: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.mediaMessage) private var message
    let ref: MediaRef
    let title: String
    let size: Int64
    var compact = false
    var ratio: CGFloat? = nil
    var radius: CGFloat = 10
    var openLarge: (() -> Void)?
    let read: () async throws -> Data
    let opened: (CGImage, @escaping () async throws -> Data) -> Void
    @State private var visible = false
    @State private var image: CGImage?
    @State private var reason = ""
    @State private var attempt = 0
    @State private var handled = 0

    var body: some View {
        let loading = reason.isEmpty && attempt > 0
        let prompt = loading ? p.text("正在加载…", "Loading…") :
            reason == "large" ? p.text("点击查看大图", "Open large image") :
            reason == "manual" ? p.text("点击重新加载", "Tap to reload") :
            reason == "NODE_OFFLINE" ? p.text("来源电脑离线，稍后再试", "Source computer offline. Try later.") :
            p.text("图片暂不可用", "Image unavailable")
        Button {
            if let image {
                opened(image) { try await state.media.load(ref, read: read) }
            } else if reason == "large" { openLarge?() }
            else if !reason.isEmpty { attempt += 1 }
        } label: {
            if let image {
                if compact {
                    Image(decorative: image, scale: 1).resizable().scaledToFill().frame(width: 96, height: 96).clipped()
                } else if ref.source != nil {
                    LinearStyle.card.aspectRatio(ratio ?? CGFloat(image.width) / CGFloat(image.height), contentMode: .fit)
                        .frame(maxWidth: .infinity, maxHeight: 620)
                        .overlay {
                            Image(decorative: image, scale: 1).resizable()
                                .aspectRatio(contentMode: ratio == nil ? .fit : .fill)
                        }
                } else {
                    Image(decorative: image, scale: 1).resizable().scaledToFit()
                        .frame(maxWidth: 480, maxHeight: 360, alignment: .leading)
                }
            } else {
                VStack(spacing: 5) {
                    Image(systemName: "photo").font(.title3)
                    if loading || !reason.isEmpty {
                        Text(prompt).font(.caption)
                        if !loading && reason != "manual" && reason != "large" { Text(p.text("重试", "Retry")).font(.caption).foregroundStyle(SkiffTheme.accent) }
                    }
                }
                .multilineTextAlignment(.center).foregroundStyle(SkiffTheme.muted)
                .frame(maxWidth: compact ? 96 : ratio == nil ? 260 : .infinity, maxHeight: .infinity)
                .aspectRatio(ratio ?? (compact ? 1 : 260 / 113), contentMode: .fit)
                .frame(maxWidth: compact ? 96 : ratio == nil ? 260 : .infinity)
                .background(SkiffTheme.hover)
            }
        }
        .frame(width: compact ? 96 : nil)
        .clipShape(RoundedRectangle(cornerRadius: radius))
        .buttonStyle(.plain).contentShape(Rectangle())
        .accessibilityLabel(Text(verbatim: (image == nil && (loading || !reason.isEmpty) ? prompt + " " : "") + title))
        .accessibilityIdentifier(reason == "manual" ? "storage-picture-placeholder" :
            compact ? "chat-attachment-image" : ref.source == nil ? "chat-markdown-image" : "chat-result-image")
        .onGeometryChange(for: Bool.self) { proxy in
            proxy.bounds(of: .scrollView)?.intersects(proxy.frame(in: .local)) == true
        } action: { visible = $0 }
        .task(id: visible && state.activeConversation == ref.session ? attempt : -1) {
            guard visible, state.activeConversation == ref.session else { image = nil; return }
            let manual = attempt != handled
            handled = attempt
            if !manual && !reason.isEmpty { return }
            if size > 2 << 20, openLarge != nil { reason = "large"; return }
            if !manual && state.media.manual(ref, message: message, size: size) { reason = "manual"; return }
            reason = ""
            do {
                let data = try await state.media.load(ref, read: read)
                let mime = AppState.UploadInput.rasterMIME(data) ?? ""
                let raster = try ref.source == nil ? chatRaster(data, mime: mime, edge: compact ? 1536 : 2048)
                    : FilePreview.raster(data, edge: 2048)
                if !Task.isCancelled { image = raster }
            } catch {
                guard !Task.isCancelled else { return }
                let code = MessageResourceControls.code(error)
                reason = state.networkAvailable == false || code == "NODE_OFFLINE" ? "NODE_OFFLINE" : "RETRY"
            }
        }
    }
}

struct ResultImage: View {
    @EnvironmentObject private var state: AppState
    let route: ResourceRoute
    var ratio: CGFloat? = nil
    var radius: CGFloat = 12
    let open: () -> Void

    var body: some View {
        let ref = MediaRef(route.sessionID, route.card, route.item)
        InlinePicture(ref: ref, title: route.item.name, size: route.item.size_bytes, ratio: ratio, radius: radius,
                      openLarge: open, read: {
            let source = state.deviceWorkspace.nodes.first { $0.id == route.item.node_id }
            guard source?.online != false, state.networkAvailable != false else { throw SkiffError.http(409, "NODE_OFFLINE") }
            return try await state.auth.filePreview(route.card, item: route.item, kind: .image) {
                state.isCurrent(route.card, route.sessionID, route.owner) && state.activeConversation == route.sessionID
            }.0
        }, opened: { _, _ in open() })
        .id("\(state.media.generation)-\(ref.key)")
    }
}

private struct ChatMarkdownImage: View {
    @Environment(\.chatResults) private var results
    @Environment(\.chatPhoto) private var photo
    @Environment(\.chatDocument) private var document
    @EnvironmentObject private var state: AppState
    let url: URL
    let alt: String
    var paired = false
    @ScaledMetric(relativeTo: .caption) private var caption: CGFloat = 11
    @Environment(\.horizontalSizeClass) private var sizeClass

    var body: some View {
        if let results, let path = NativeMarkdown.resultPath(url, links: results.links), let result = results.links[path] {
            if let player = results.players[path], let part = url.fragment, ["cover", "poster", "chart"].contains(part) {
                TimelinePart(player: player, results: results, url: url, path: path, part: part, alt: alt)
            } else if result.item.previewKind() == .image {
                VStack(alignment: .leading, spacing: 6) {
                    ResultImage(route: results.route(result), radius: paired ? 10 : 12) { results.open(url) }.id(url)
                    if !alt.isEmpty && alt != "\u{FFFC}" && alt != result.item.name {
                        Text(verbatim: alt).font(.system(size: caption + (sizeClass == .regular ? 1 : 0)))
                            .foregroundStyle(LinearStyle.muted)
                    }
                }.frame(maxWidth: .infinity, alignment: .leading)
            } else {
                Button { results.open(url) } label: { Label(result.item.name, systemImage: "arrow.up.right") }
            }
        } else if let photo, let path = NativeMarkdown.imagePath(url.absoluteString, origin: state.gateway.origin),
                  let session = state.conversations.first(where: { $0.id == state.activeConversation }) {
            let file = path.hasSuffix("/content") ? session.visibleHistory.messages.lazy.flatMap { $0.attachments ?? [] }.first {
                $0.content_url == path && $0.isImage && $0.deleting != true && $0.cleared != true
            } : nil
            let title = alt == "\u{FFFC}" || alt.isEmpty ? url.lastPathComponent : alt
            if let key = file.map({ "a/" + $0.id }) ?? (path.hasSuffix("/content") ? nil : path) {
                InlinePicture(ref: MediaRef(session.id, key), title: title, size: file?.size_bytes ?? 0, openLarge: { document?.wrappedValue = file }, read: {
                    if let file { return try await state.attachmentData(file) }
                    guard !state.preview else { throw SkiffError.invalidInput }
                    return try await state.auth.chatImage(path)
                }, opened: { image, original in
                    photo.wrappedValue = .init(id: path, title: title, image: image,
                                               filename: file?.filename ?? url.lastPathComponent, original: original)
                })
                .id("\(state.media.generation)-\(path)")
            } else { Text(verbatim: title) }
        } else if alt != "\u{FFFC}" { Text(verbatim: alt) }
    }
}

private struct MarkdownInline: View {
    @Environment(\.horizontalSizeClass) private var sizeClass
    @Environment(\.chatResults) private var results
    let source: String
    let style: MessageStyle?
    private var reply: MessageStyle? { style?.reply }
    let tail: Bool
    var list = false

    private func text(_ input: AttributedString) -> Text {
        var value = input
        for run in value.runs {
            let intent = run.inlinePresentationIntent
            if intent?.contains(.code) == true {
                value[run.range].font = style?.codeFont ?? .system(size: 13, design: .monospaced)
                if reply != nil {
                    value[run.range].foregroundColor = SkiffTheme.replyCode
                } else {
                    value[run.range].backgroundColor = SkiffTheme.hover
                }
            } else if let reply, list, intent?.contains(.stronglyEmphasized) == true {
                value[run.range].font = reply.font(MessageTypography.base, .semibold)
                value[run.range].foregroundColor = SkiffTheme.ink
                value[run.range].inlinePresentationIntent?.remove(.stronglyEmphasized)
            }
        }
        if reply != nil {
            for (link, range) in value.runs[\.link].reversed() {
                guard let link else { continue }
                var label = AttributedString(value[range])
                if let results, let path = NativeMarkdown.resultPath(link, links: results.links),
                   let player = results.players[path], link.fragment == "time" {
                    label = AttributedString(player.time)
                }
                if link.fragment?.hasPrefix("at=") != true && link.fragment != "time" { label += AttributedString(" ↗") }
                label.foregroundColor = LinearStyle.accentText
                label.underlineStyle = .single
                label.link = link
                value.replaceSubrange(range, with: label)
            }
        }
        if reply != nil, source.contains("`") {
            return value.runs.reduce(Text("")) { line, run in
                let part = Text(AttributedString(value[run.range]))
                let span = run.inlinePresentationIntent?.contains(.code) == true ? part.customAttribute(CodeRun()) : part
                return Text("\(line)\(span)")
            }
        }
        return Text(value)
    }

    var body: some View {
        let value = NativeMarkdown.inline(source, results: results?.links ?? [:])
        let tint = reply != nil && source.contains("`")
        if value.runs.contains(where: { $0.imageURL != nil }) {
            let parts = NativeMarkdown.mediaParts(value, links: results?.links ?? [:])
            VStack(alignment: .leading, spacing: 8) {
                ForEach(parts.indices, id: \.self) { i in
                    switch parts[i] {
                    case .text(let span):
                        StreamingText(text: text(span), streaming: tail && i == parts.count - 1, tintCode: tint)
                    case .images(let images):
                        HStack(alignment: .top, spacing: sizeClass == .regular ? 12 : 8) {
                            ForEach(images.indices, id: \.self) { j in
                                ChatMarkdownImage(url: images[j].url, alt: images[j].alt, paired: images.count == 2)
                            }
                        }
                    }
                }
            }
        } else {
            StreamingText(text: text(value), streaming: tail, tintCode: tint)
        }
    }
}

private struct MarkdownBlockView: View, Equatable {
    let block: MarkdownBlock
    let symbol: String?
    let reading: Bool
    let style: MessageStyle?
    let tail: Bool

    private func inline(_ source: String, list: Bool = false) -> some View {
        MarkdownInline(source: source, style: style, tail: tail, list: list)
            .textSelection(.enabled)
    }

    var body: some View {
        let reply = style?.reply
        switch block {
        case .paragraph(let text):
            if let reply, text.unicodeScalars.first == "⚠" {
                inline(text).font(reply.font(16, .semibold)).foregroundStyle(SkiffTheme.replyWarning)
                    .padding(.vertical, 6).padding(.horizontal, 10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(SkiffTheme.replyWarningBg, in: RoundedRectangle(cornerRadius: 6))
            } else {
                inline(text)
            }
        case .heading(let level, let text):
            let size: CGFloat = level == 1 ? 20 : 17
            let title = inline(text)
                .font(style?.font(size, .semibold)
                      ?? .system(size: level == 1 ? 20 : level == 2 ? 17 : 15, weight: .semibold))
                .padding(.top, reading ? 4 : 0)
                .accessibilityAddTraits(.isHeader)
            if let reply {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    if let symbol {
                        Image(systemName: symbol).font(reply.font(16)).frame(minWidth: 18)
                            .foregroundStyle(SkiffTheme.muted).accessibilityHidden(true)
                    }
                    title.foregroundStyle(SkiffTheme.ink)
                }
            } else { title }
        case .listItem(let marker, let text, let indent):
            let item = HStack(alignment: reply == nil ? .top : .firstTextBaseline, spacing: reply == nil ? 8 : 5) {
                Text(marker).foregroundStyle(reply == nil ? SkiffTheme.muted : SkiffTheme.replyMarker)
                    .frame(minWidth: reply == nil ? nil : 11, alignment: .leading)
                inline(text, list: true)
            }
            if reply != nil {
                item.foregroundStyle(SkiffTheme.replyMuted).padding(.leading, CGFloat(min(8, indent)) * 8)
            } else { item }
        case .quote(let text):
            if let reply {
                inline(text).font(reply.font(15)).foregroundStyle(SkiffTheme.replyMuted)
                    .padding(.vertical, 4).padding(.horizontal, 10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(SkiffTheme.card, in: Rectangle())
                    .overlay(alignment: .leading) { Rectangle().fill(SkiffTheme.railActiveFg).frame(width: 2) }
            } else {
                HStack(alignment: .top, spacing: 10) {
                    UnevenRoundedRectangle(topLeadingRadius: 2, bottomLeadingRadius: 2)
                        .fill(SkiffTheme.lineStrong).frame(width: 3)
                    inline(text).foregroundStyle(SkiffTheme.muted).padding(.vertical, 3)
                }
                .fixedSize(horizontal: false, vertical: true)
            }
        case .code(let code): CodeBlock(content: code, style: style, streaming: tail)
        case .table(let rows): MarkdownTable(rows: rows, style: style, streaming: tail)
        }
    }
}

private struct MarkdownTable: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let rows: [[String]]
    let style: MessageStyle?
    let streaming: Bool
    @State private var expanded = false
    @State private var full = false

    private var copyButton: some View {
        Button { state.copyText(NativeMarkdown.tableText(rows)) } label: {
            Label(p.text("复制表格", "Copy table"), systemImage: "doc.on.doc")
        }
        .labelStyle(.iconOnly)
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                Spacer()
                copyButton
                Button { full = true } label: {
                    Label(p.text("全屏查看表格", "View table full screen"), systemImage: "arrow.up.left.and.arrow.down.right")
                }
            }
            .labelStyle(.iconOnly)
            .buttonStyle(TableToolStyle())
            MarkdownGrid(rows: rows, style: style, limit: expanded ? rows.count : 11, streaming: streaming)
            if rows.count > 11 {
                Button { expanded.toggle() } label: {
                    HStack(spacing: 4) {
                        Text(expanded ? p.text("收起", "Collapse") : p.text("展开全部 \(rows.count - 1) 行", "Show all \(rows.count - 1) rows"))
                        Image(systemName: expanded ? "chevron.up" : "chevron.down").font(.caption2)
                    }
                    .font(.subheadline)
                    .foregroundStyle(SkiffTheme.muted)
                    .frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .fullScreenCover(isPresented: $full) {
            NavigationStack {
                ScrollView {
                    MarkdownGrid(rows: rows, style: style, limit: rows.count, streaming: streaming, large: true)
                        .padding(16)
                }
                .skiffCanvasBackground()
                .navigationTitle(p.text("表格", "Table"))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) { copyButton }
                    ToolbarItem(placement: .topBarTrailing) { SkiffSheetButton(.close) { full = false } }
                }
            }
        }
    }
}

private struct TableToolStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.font(.system(size: 15, weight: .medium))
            .foregroundStyle(configuration.isPressed ? SkiffTheme.ink : SkiffTheme.muted)
            .frame(width: 44, height: 44).contentShape(Rectangle())
    }
}

// A horizontal scroll view proposes no width. Measure the wrapped cell before Grid chooses its row height.
private struct MarkdownCell: Layout {
    let maximum: CGFloat
    let numeric: Bool

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let cell = subviews[0]
        let width = min(maximum, max(76, ceil(cell.sizeThatFits(.unspecified).width)))
        return CGSize(width: width, height: cell.sizeThatFits(.init(width: width, height: nil)).height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let origin = CGPoint(x: numeric ? bounds.maxX : bounds.minX, y: bounds.minY)
        subviews[0].place(at: origin, anchor: numeric ? .topTrailing : .topLeading, proposal: ProposedViewSize(bounds.size))
    }
}

private struct MarkdownGrid: View {
    let rows: [[String]]
    let style: MessageStyle?
    let limit: Int
    let streaming: Bool
    var large = false
    @State private var overflow = false

    var body: some View {
        let reply = style?.reply
        let numeric = reply == nil ? [] : NativeMarkdown.numericColumns(rows)
        let font = style?.font(large ? 20 : 15) ?? (large ? Font.title3 : .subheadline)
        let header = large ? font.weight(.semibold) : reply?.font(13, .semibold) ?? font.weight(.semibold)
        let radius: CGFloat = reply == nil ? 10 : 8
        ScrollView(.horizontal) {
            Grid(alignment: .topLeading, horizontalSpacing: 0, verticalSpacing: 0) {
                Color.clear.containerRelativeFrame(.horizontal).frame(height: 0)
                ForEach(0..<min(limit, rows.count), id: \.self) { index in
                    if index > 0 {
                        SkiffHairlineDivider(color: reply != nil && index > 1 ? SkiffTheme.replyRule : SkiffTheme.line)
                            .gridCellUnsizedAxes(.horizontal)
                    }
                    GridRow {
                        ForEach(rows[index].indices, id: \.self) { column in
                            let cell = rows[index][column]
                            let tail = streaming && index == rows.count - 1 && column == rows[index].count - 1
                            let number = numeric.contains(column)
                            let face = index == 0 ? header : font
                            MarkdownCell(maximum: reply != nil && index == 0 ? .infinity : large ? 420 : 280, numeric: number) {
                                Group {
                                    if let reply {
                                        MarkdownInline(source: cell, style: reply, tail: tail)
                                            .foregroundStyle(index == 0 ? SkiffTheme.muted : SkiffTheme.replyInk)
                                    } else {
                                        StreamingText(text: Text(NativeMarkdown.inline(cell)), streaming: tail)
                                    }
                                }
                                .font(number ? face.monospacedDigit() : face)
                                .textSelection(.enabled)
                                .padding(.horizontal, reply == nil ? 12 : 10).padding(.vertical, reply == nil ? 9 : 6)
                                .accessibilityAddTraits(index == 0 ? .isHeader : [])
                            }
                            .frame(maxWidth: .infinity, alignment: number ? .trailing : .leading)
                        }
                    }
                    .background {
                        if index == 0 {
                            if reply != nil { SkiffTheme.card } else { ContainerRelativeShape().fill(SkiffTheme.sidebar) }
                        }
                    }
                }
            }
            .onGeometryChange(for: Bool.self) {
                $0.frame(in: .scrollView(axis: .horizontal)).maxX > ($0.bounds(of: .scrollView(axis: .horizontal))?.width ?? 0) + 1
            } action: { overflow = $0 }
        }
        .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
        .overlay(alignment: .trailing) {
            if overflow {
                LinearGradient(colors: [.clear, (reply == nil ? SkiffTheme.card : SkiffTheme.canvas).opacity(0.94)], startPoint: .leading, endPoint: .trailing)
                    .frame(width: 22).allowsHitTesting(false)
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: radius))
        .linearPanel(reply == nil ? SkiffTheme.card : SkiffTheme.canvas, radius: radius)
    }
}

// Offer a height to ViewThatFits without forcing short bubbles to fill it or capping the button.
private struct MessageBodyLimit: Layout {
    let height: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        subviews[0].sizeThatFits(.init(width: proposal.width, height: height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews[0].place(at: bounds.origin, proposal: .init(width: proposal.width, height: height))
    }
}

struct UserMessageBody: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    private var message = MessageTypography()
    @State private var reading = false
    @Environment(\.taskLink) private var taskLink
    @State private var pendingCode: String?
    let content: String
    var total: Int? = nil
    var load: (() async -> String?)? = nil
    @State private var original: String?
    @State private var loading = false

    private func open() {
        guard let load else { reading = true; return }
        loading = true
        Task {
            defer { loading = false }
            if let value = await load() {
                original = value
                reading = true
            }
        }
    }

    var body: some View {
        let parsed = NativeMarkdown.blocks(content)
        let plain = parsed.allSatisfy { if case .paragraph = $0 { true } else { false } }
        let blocks = plain ? [MarkdownBlock.paragraph(content)] : parsed
        let document = MarkdownText(content: content, parsed: blocks).fixedSize(horizontal: false, vertical: true)
        let line = ceil(UIFont.systemFont(ofSize: message.size).lineHeight) + MessageTypography.userSpacing
        MessageBodyLimit(height: 8 * line) {
            ViewThatFits(in: .vertical) {
                if total == nil { document }
                VStack(alignment: .leading, spacing: 0) {
                    document.frame(height: 6 * line, alignment: .top)
                        .mask(LinearGradient(stops: [.init(color: .black, location: 0.62), .init(color: .clear, location: 1)],
                                             startPoint: .top, endPoint: .bottom))
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                    let count = total ?? content.unicodeScalars.count
                    Button(action: open) {
                        Text(p.text(total == nil ? "查看全文（\(count) 字）" : "查看全文（共 \(count) 字）", "Read more (\(count) characters)"))
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(SkiffTheme.accentText)
                            .frame(minHeight: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain).disabled(loading)
                }
                .fixedSize(horizontal: false, vertical: true)
            }
        }
        .font(message.font)
        .foregroundStyle(SkiffTheme.ink)
        .fullScreenCover(isPresented: $reading, onDismiss: {
            original = nil
            if let pendingCode { taskLink?.wrappedValue = pendingCode; self.pendingCode = nil }
        }) {
            NavigationStack {
                ScrollView {
                    MarkdownText(content: original ?? content, reply: true, parsed: original == nil ? blocks : nil)
                        .environment(\.taskLink, $pendingCode)
                        .onChange(of: pendingCode) { if pendingCode != nil { reading = false } }
                        .frame(maxWidth: 780, alignment: .leading)
                        .padding(20)
                }
                .accessibilityIdentifier("skiff-message-reader")
                .skiffCanvasBackground()
                .navigationTitle(p.text("消息全文", "Full message"))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button { state.copyText(original ?? content) } label: {
                            Label(p.text("复制全文", "Copy full text"), systemImage: "doc.on.doc")
                        }
                    }
                    ToolbarItem(placement: .topBarTrailing) { SkiffSheetButton(.close) { reading = false } }
                }
            }
        }
    }
}

struct MarkdownText: View {
    @Environment(\.taskLink) private var taskLink
    @Environment(\.chatResults) private var results
    @EnvironmentObject private var p: Preferences
    @ScaledMetric(relativeTo: .callout) private var readingSize: CGFloat = 16
    private var message = MessageTypography()
    let content: String
    var reading = false
    var reply = false
    var streaming = false
    var parser: StreamingBlocks? = nil
    var parsed: [MarkdownBlock]? = nil
    @State private var paused = false
    @State private var players = [String: MediaPlayhead]()

    private var prepared: ChatResults? {
        var copy = results
        copy?.players = players
        return copy
    }

    private func symbol(_ blocks: [MarkdownBlock], _ index: Int) -> String? {
        guard reply, case .heading(let level, _) = blocks[index], level > 1 else { return nil }
        for block in blocks.dropFirst(index + 1) {
            switch block {
            case .heading: return nil
            case .table: return "tablecells"
            case .paragraph(let text):
                if text.contains("#chart)") { return "chart.xyaxis.line" }
                if text.contains("#poster)") { return "globe" }
                if text.contains("![") { return "photo.on.rectangle.angled" }
            default: continue
            }
        }
        return nil
    }

    private func document(_ style: MessageStyle?) -> some View {
        VStack(alignment: .leading, spacing: reply ? 0 : reading ? 12 : 8) {
            let blocks = parsed ?? (streaming ? parser?.blocks(content) : nil) ?? NativeMarkdown.blocks(content)
            ForEach(Array(blocks.enumerated()), id: \.offset) { offset, block in
                let tail = streaming && !paused && offset == blocks.count - 1
                let view = MarkdownBlockView(block: block, symbol: symbol(blocks, offset), reading: reading, style: style, tail: tail).equatable()
                let gap = reply ? block.replyGap(after: offset == 0 ? nil : blocks[offset - 1]) : 0
                if gap > 0 {
                    VStack(alignment: .leading, spacing: 12) {
                        if case .heading(2, _) = block { SkiffHairlineDivider(color: SkiffTheme.replyRule) }
                        view
                    }
                    .padding(.top, gap)
                } else {
                    view
                }
            }
        }
    }

    var body: some View {
        Group {
            if reply {
                let style = MessageStyle(scale: message.scale, isReply: true)
                document(style).fixedSize(horizontal: false, vertical: true)
                    .font(message.font).lineSpacing(7 * style.scale)
                    .foregroundStyle(SkiffTheme.replyInk).tint(LinearStyle.accentText)
            } else if reading {
                document(nil).font(.system(size: readingSize * p.messageScale)).lineSpacing(4)
            } else {
                document(MessageStyle(scale: message.scale, isReply: false))
                    .font(message.font).lineSpacing(MessageTypography.userSpacing)
            }
        }
        .task(id: streaming ? content : nil) {
            paused = false
            guard streaming else { return }
            do { try await Task.sleep(for: .seconds(2)) } catch { return }
            paused = true
        }
        .environment(\.chatResults, prepared)
        .onChange(of: results?.links, initial: true) { _, links in
            players.values.forEach { $0.pause() }
            let images = results?.images ?? []
            players = links?.compactMapValues { MediaPlayhead($0, images: images) } ?? [:]
        }
        .onDisappear { players.values.forEach { $0.pause() } }
        .environment(\.openURL, OpenURLAction { url in
            if let code = NativeMarkdown.taskCode(url) {
                guard let taskLink else { return .discarded }
                taskLink.wrappedValue = code
                return .handled
            }
            if prepared?.open(url) == true { return .handled }
            return NativeMarkdown.safeLink(url) ? .systemAction : .discarded
        })
    }
}

private struct CodeBlock: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let content: String
    let style: MessageStyle?
    var streaming = false

    var body: some View {
        let reply = style?.reply
        let parsed = NativeMarkdown.codeParts(content, reply: reply != nil)
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 8) {
                Text(parsed.language.isEmpty ? p.text("代码", "Code") : parsed.language)
                    .font(style?.font(reply == nil ? 11.5 : 11, design: .monospaced) ?? .system(size: 11.5, design: .monospaced))
                    .lineLimit(reply == nil ? nil : 1)
                Spacer()
                Button {
                    state.copyText(parsed.code)
                } label: {
                    Label(p.text("复制", "Copy"), systemImage: "doc.on.doc")
                        .font(reply?.font(13, .medium) ?? .footnote.weight(.medium))
                        .fixedSize(horizontal: false, vertical: style != nil)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .layoutPriority(style == nil ? 0 : 1)
                .accessibilityLabel(reply == nil ? p.text("复制", "Copy") : p.text("复制代码", "Copy code"))
            }
            .foregroundStyle(SkiffTheme.muted)
            .padding(.horizontal, reply == nil ? 12 : 10)
            SkiffHairlineDivider(color: reply == nil ? SkiffTheme.line : SkiffTheme.replyRule)
            ScrollView(.horizontal) {
                let code = StreamingText(text: Text(parsed.code), streaming: streaming)
                    .font(style?.codeFont ?? .system(size: 12.5, design: .monospaced))
                    .foregroundStyle(reply == nil ? SkiffTheme.ink : SkiffTheme.replyInk)
                    .textSelection(.enabled)
                    .padding(.horizontal, reply == nil ? 12 : 11)
                    .padding(.vertical, reply == nil ? 12 : 9)
                if let reply { code.fixedSize().lineSpacing(3.5 * reply.scale) } else { code }
            }
            .fixedSize(horizontal: false, vertical: reply != nil)
        }
        .linearPanel(reply == nil ? SkiffTheme.sidebar : SkiffTheme.card, radius: reply == nil ? 8 : 7)
    }
}

// MARK: - Member Panel (Sessions + Information)

extension EnvironmentValues {
    @Entry var inlinePaiDetails = false
}

struct BotPanel: View {
    @Environment(\.inlinePaiDetails) private var inline
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var bot: Bot
    var selectedSession: String?
    var choose: (String) -> Void
    var requestDeletion: ((Bot) -> Void)?
    @State private var page: PaiDetailsPage
    init(bot: Bot, selectedSession: String?, choose: @escaping (String) -> Void, initialInformation: Bool = true,
         requestDeletion: ((Bot) -> Void)? = nil, page: PaiDetailsPage? = nil) {
        self.bot = bot; self.selectedSession = selectedSession; self.choose = choose; self.requestDeletion = requestDeletion
        _page = State(initialValue: page ?? PaiDetailsPage(information: initialInformation))
    }
    var current: Bot { state.workspace.bots.first(where: { $0.id == bot.id }) ?? bot }

    var body: some View {
        VStack(spacing: 0) {
            Group {
                if inline {
                    HStack(spacing: 20) {
                        tab(p.text("信息", "Information"), info: true)
                        tab(p.text("话题", "Topics"), info: false)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.leading, 16)
                    .padding(.trailing, 54)
                } else {
                    Picker(p.text("派派详情", "Pai Details"), selection: $page.information) {
                        Text(p.text("信息", "Information")).tag(true)
                        Text(p.text("话题", "Topics")).tag(false)
                    }
                    .pickerStyle(.segmented)
                    .frame(minHeight: 48)
                    .background {
                        // Extend only the uncovered edges of the native segments.
                        HStack(spacing: 0) {
                            ForEach([true, false], id: \.self) { info in
                                Color.clear.contentShape(Rectangle()).onTapGesture { page.information = info }
                            }
                        }
                        .accessibilityHidden(true)
                    }
                    .padding(.horizontal, 16)
                }
            }
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("skiff-member-details-tabs")

            if page.information {
                MemberInformation(bot: current, selectedSession: selectedSession, requestDeletion: requestDeletion, chooseConversation: { id in
                    choose(id)
                    page.information = false
                }).id(bot.id)
            } else {
                TopicList(bot: bot.id, selection: selectedSession, choose: choose, archived: $page.archived)
            }
        }
        .background(inline ? Color.clear : ProfileStyle.canvas)
    }

    private func tab(_ title: String, info: Bool) -> some View {
        let selected = page.information == info
        return Button { page.information = info } label: {
            Text(title)
                .font(.footnote.weight(selected ? .semibold : .regular))
                .foregroundStyle(selected ? SkiffTheme.ink : SkiffTheme.muted)
                .frame(minWidth: 44, minHeight: 48)
                .contentShape(Rectangle())
                .overlay(alignment: .bottom) {
                    if selected { SkiffTheme.muted.frame(height: 2) }
                }
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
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
            SkiffSearchField(placeholder: p.text("搜索技能", "Search skills"),
                             text: $search,
                             clearLabel: p.text("清除搜索", "Clear search"),
                             identifier: "skiff-member-skill-search")
                .padding(.horizontal, 14)
                .padding(.vertical, 6)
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
                                            .font(.body.weight(.medium))
                                            .foregroundStyle(SkiffTheme.ink)
                                        if !skill.description.isEmpty {
                                            Text(skill.description)
                                                .font(.footnote)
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
                                .frame(minHeight: 44)
                                .background(chosen ? SkiffTheme.selectionBg : SkiffTheme.card,
                                            in: RoundedRectangle(cornerRadius: 10))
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
        .navigationTitle(p.text("添加技能", "Add skills"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: state.busy) {
                    Task {
                        if await state.setBotSkills(botID: bot.id, adding: selection.additions, removing: selection.removals) { dismiss() }
                    }
                }
                .disabled(state.busy || selection.selected == selection.original)
            }
        }
        .skiffSheetNavigation()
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
            ? "将删除\(bot.name)和全部话题，销毁\(bot.name)的长期记忆，并清空所有设备上的对应聊天记录和缓存。配置、连接器及定时任务也会删除。此操作不可撤销。离线设备下次上线时补清。其他派派不受影响。"
            : "This will delete this Pai’s long-term memory, topics, settings, connectors and scheduled tasks. Chats and caches will clear on all devices, including offline devices when they reconnect. Other Pais are unaffected. This action cannot be undone."
    }
    var canDelete: Bool { accepts(input) }
    func accepts(_ candidate: String) -> Bool {
        (phase == .waiting || phase == .failed) &&
            candidate.trimmingCharacters(in: .whitespacesAndNewlines) == phrase.trimmingCharacters(in: .whitespacesAndNewlines)
    }
    var deletingTitle: String { chinese ? "正在删除「\(bot.name)」…" : "Deleting \"\(bot.name)\"…" }
    var completedTitle: String { chinese ? "已受理" : "Accepted" }
    func confirm(in state: AppState) async -> Bool {
        guard canDelete, !state.busy else { return false }
        let owner = state.hosts?.account
        phase = .deleting; failure = nil
        let deleted = await state.deleteBot(bot)
        guard state.hosts?.account == owner else { return false }
        if deleted {
            phase = .completed
            return true
        }
        failure = state.error ?? SkiffError.invalidInput
        state.error = nil
        phase = .failed
        return false
    }
}

struct MemberDeletionPrompt: ViewModifier {
    var enabled = true
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var prompt: MemberDeletionConfirmation?
    @State private var input = ""
    @State private var deleting = false

    func body(content: Content) -> some View {
        content
            .onChange(of: enabled ? state.memberDeletionRequest?.id : nil, initial: true) { _, _ in
                deleting = false
                input = ""
                prompt = enabled ? state.memberDeletionRequest.map { MemberDeletionConfirmation(bot: $0, chinese: p.chinese) } : nil
            }
            .overlay {
                if deleting, let prompt {
                    ProgressView(prompt.deletingTitle)
                        .padding()
                        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 16))
                        .accessibilityIdentifier("skiff-member-deleting")
                }
            }
            .alert(prompt?.title ?? "", isPresented: Binding(
                get: { prompt != nil && !deleting },
                set: { visible in
                    guard !visible, !deleting, let current = prompt else { return }
                    Task { @MainActor in
                        if prompt === current, !deleting, state.memberDeletionRequest?.id == current.bot.id {
                            state.memberDeletionRequest = nil
                        }
                    }
                }
            ), presenting: prompt) { confirmation in
                TextField(confirmation.phrase, text: $input)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button(p.text("取消", "Cancel"), role: .cancel) {}
                Button(p.text("删除", "Delete"), role: .destructive) {
                    guard confirmation.accepts(input), !state.busy else { return }
                    confirmation.input = input
                    deleting = true
                    Task {
                        let accepted = await confirmation.confirm(in: state)
                        guard prompt === confirmation else { return }
                        if accepted {
                            prompt = nil
                            state.memberDeletionRequest = nil
                        }
                        deleting = false
                    }
                }
                .disabled(!confirmation.accepts(input) || state.busy)
            } message: { confirmation in
                Text([confirmation.failure.map { p.message($0) }, confirmation.impact, confirmation.prompt]
                    .compactMap { $0 }.joined(separator: "\n\n"))
            }
    }
}

struct MemberSettingRow<Content: View>: View {
    @Environment(\.inlinePaiDetails) private var inline
    let symbol: String
    let title: String
    let status: String?
    @ViewBuilder var content: () -> Content

    var body: some View {
        HStack(spacing: 12) {
            if !inline { Image(systemName: symbol).frame(width: 22) }
            Text(title).layoutPriority(1)
            Spacer(minLength: 0)
            if let status {
                Text(status).font(.subheadline).foregroundStyle(SkiffTheme.muted)
            } else {
                content()
            }
        }
        .font(inline ? .callout : .body).foregroundStyle(SkiffTheme.ink)
        .padding(.horizontal, 16).frame(minHeight: inline ? 44 : 55).contentShape(Rectangle())
    }
}

struct MemberInformation: View {
    @Environment(\.inlinePaiDetails) private var inline
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @StateObject private var connectorPresentation = MemberConnectorPresentation()
    let initialBot: Bot
    var selectedSession: String?
    var requestDeletion: ((Bot) -> Void)?
    var chooseConversation: (String) -> Void
    @State private var storage = false
    @State private var avatarSheet = false
    @State private var addSkill = false
    @State private var editField: ProfileField?
    private enum ProfileField: String, Identifiable {
        case name, summary
        var id: String { rawValue }
    }
    init(bot: Bot, selectedSession: String? = nil, requestDeletion: ((Bot) -> Void)? = nil, chooseConversation: @escaping (String) -> Void = { _ in }) {
        initialBot = bot
        self.selectedSession = selectedSession
        self.requestDeletion = requestDeletion
        self.chooseConversation = chooseConversation
    }
    var bot: Bot { latest ?? initialBot }
    var mounts: Set<String> { state.workspace.botDetails[bot.id]?.skills ?? [] }
    var latest: Bot? { state.workspace.bots.first { $0.id == initialBot.id } }

    private var memberMenu: some View {
        Menu {
            Button(p.text("更换头像", "Change avatar"), systemImage: "camera") { avatarSheet = true }
                .accessibilityIdentifier("skiff-member-avatar")
            Button(p.text("修改名称", "Rename"), systemImage: "pencil") { editField = .name }
            Button(p.text("编辑简介", "Edit summary"), systemImage: "text.alignleft") { editField = .summary }
            Divider()
            Button(p.text("管理聊天记录与文件", "Manage chats and files"), systemImage: "folder") { storage = true }
                .accessibilityIdentifier("storage-manage")
            Button(p.text("删除", "Delete"), systemImage: "trash", role: .destructive) {
                if let requestDeletion { requestDeletion(bot) } else { state.memberDeletionRequest = bot }
            }
            .disabled(state.hosts != nil && state.hosts?.deviceDisplay?.bots[bot.id] == nil)
            .accessibilityIdentifier("skiff-member-delete")
        } label: {
            Image(systemName: "ellipsis")
        }
        .accessibilityLabel(p.text("派派更多操作", "More Pai actions"))
        .accessibilityIdentifier("skiff-member-more")
        .disabled(state.busy)
    }

    private var phone: Bool { UIDevice.current.userInterfaceIdiom == .phone }

    private var profile: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .center, spacing: 6) {
                Text(bot.displayName(chinese: p.chinese))
                    .font(phone ? .title3.weight(.semibold) : .headline)
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                    .accessibilityIdentifier("skiff-member-name")
                    .accessibilityValue(state.paiStatusLabel(bot))
                if state.paiPresence(bot)?.offline == true {
                    Text(p.text("离线", "Offline"))
                        .font(.caption.weight(.medium))
                        .foregroundStyle(SkiffTheme.muted)
                        .padding(.horizontal, 6).padding(.vertical, 2)
                        .background(ProfileStyle.subtle, in: RoundedRectangle(cornerRadius: 5))
                        .fixedSize()
                        .accessibilityHidden(true)
                }
                Spacer(minLength: 4)
                if bot.deleting_at != nil {
                    Text(p.text("删除中…", "Deleting…"))
                        .font(.system(size: 12))
                        .foregroundStyle(SkiffTheme.muted)
                } else if requestDeletion == nil {
                    memberMenu.frame(minWidth: 44, minHeight: 44)
                }
            }
            if let summary = bot.summary, !summary.isEmpty {
                Text(summary)
                    .font(.subheadline)
                    .foregroundStyle(SkiffTheme.muted)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("skiff-member-summary")
            }
        }
    }

    private var bindingStatus: String? {
        if bot.deleting_at != nil { return p.text("删除中…", "Deleting…") }
        if !state.preview && state.networkAvailable == false { return p.text("离线", "Offline") }
        if state.isHydratingWorkspace { return p.text("加载中…", "Loading…") }
        if !state.signedIn || latest == nil { return p.text("暂不可用", "Unavailable") }
        return nil
    }

    private var skillRows: some View {
        let selectedSkills = state.workspace.skills.filter { mounts.contains($0.id) }
        return Group {
            MemberSettingRow(symbol: "sparkles", title: p.text("技能", "Skills"), status: selectedSkills.isEmpty ? bindingStatus : nil) {
                Button { addSkill = true } label: { SectionAddIcon() }
                    .buttonStyle(.plain)
                    .accessibilityLabel(p.text("添加技能", "Add skills"))
                    .accessibilityIdentifier("skiff-member-add-skills")
                    .disabled(state.busy)
            }
            ForEach(Array(selectedSkills.enumerated()), id: \.element.id) { index, skill in
                if phone { ProfileSeparator(inset: 50) } else if index > 0 { SkiffHairlineDivider() }
                HStack(spacing: 10) {
                    if !phone && !inline {
                        Image(systemName: "sparkles")
                            .font(.system(size: 13))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                    Text(skill.name)
                        .font(phone ? .subheadline : .subheadline.weight(.medium))
                        .foregroundStyle(SkiffTheme.ink)
                    Spacer()
                    Button(role: .destructive) {
                        Task { _ = await state.setBotSkill(botID: bot.id, skillID: skill.id, mounted: false) }
                    } label: {
                        Image(systemName: "xmark")
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(SkiffTheme.muted)
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(state.busy)
                    .accessibilityLabel(p.text("移除技能 " + skill.name, "Remove skill " + skill.name))
                    .accessibilityIdentifier("skiff-member-remove-skill-" + skill.id)
                }
                .padding(.leading, phone ? 50 : 14)
                .padding(.trailing, 14)
                .padding(.vertical, phone || inline ? 0 : 6)
            }
        }
    }

    @ViewBuilder private var settings: some View {
        if let hosts = state.hosts {
            HostInformation(hosts: hosts, id: bot.id).id(bot.id)
                .allowsTightening(inline)
                .minimumScaleFactor(inline ? 0.8 : 1)
                .padding(.horizontal, inline ? 16 : 14)
                .padding(.vertical, inline ? 6 : 14)
            if !inline { ProfileSeparator(inset: 50) }
        }
        skillRows
        if !inline { ProfileSeparator(inset: 50) }
        MemberConnectorSection(presentation: connectorPresentation, botID: bot.id, inline: true, status: bindingStatus)
    }

    private var informationGroups: some View {
        VStack(alignment: .leading, spacing: inline ? 0 : 16) {
            if inline {
                profile.padding(.horizontal, 16).padding(.vertical, 12)
                SkiffHairlineDivider().padding(.horizontal, 16)
                settings
            } else {
                ProfileGroup { profile.padding(.horizontal, 16).padding(.vertical, 18) }
                ProfileGroup { settings }
            }
        }
        .padding(.horizontal, inline ? 0 : 16).padding(.top, inline ? 0 : 10).padding(.bottom, 16)
    }

    var body: some View {
        ScrollView {
            informationGroups
        }
        .accessibilityIdentifier("skiff-member-info-scroll")
        .navigationDestination(isPresented: $storage) { StorageTopics(botID: bot.id) }
        .toolbar {
            if requestDeletion != nil && bot.deleting_at == nil {
                ToolbarItem(placement: .topBarTrailing) { memberMenu }
            }
        }
        .modifier(MemberConnectorManagement(presentation: connectorPresentation, botID: bot.id, choose: chooseConversation))
        .onChange(of: latest) { _, next in if next == nil { dismiss() } }
        .paiDetailsEditing(editField != nil || avatarSheet || addSkill ||
                    connectorPresentation.sheet != nil || connectorPresentation.deletion != nil || connectorPresentation.failure != nil)
        .sheet(item: $editField) { field in
            MemberProfileDialog(bot: bot, editingName: field == .name)
                .presentationDetents([.medium, .large])
        }
        .sheet(isPresented: $avatarSheet) {
            MemberAvatarPicker(bot: bot, owner: state.hosts?.account)
        }
        .sheet(isPresented: $addSkill) {
            MemberSkillPicker(bot: bot, skills: state.workspace.skills, mounted: mounts)
        }
    }
}

struct MemberAvatarPicker: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @State private var saving = false
    @State private var loading = true
    @State private var bot: Bot
    @State private var owner: HostWorkspace.AccountScope?
    let select: ((String) -> Void)?

    init(bot: Bot, owner: HostWorkspace.AccountScope?, select: ((String) -> Void)? = nil) {
        _bot = State(initialValue: bot)
        _owner = State(initialValue: owner)
        self.select = select
    }

    var body: some View {
        let photo = JellyPhoto.image(bot.avatar, ella: bot.protected)
        JellyAvatarEditor(avatar: photo == nil ? bot.softAvatarID : bot.avatar ?? "", chinese: p.chinese,
                          ella: bot.protected, save: save, cancel: { dismiss() }, fallback: {
            dismiss()
            state.showLocalToast(zh: "暂时无法拍照，请重试。", en: "Camera unavailable. Try again.",
                                 resourceType: "bot", resourceID: bot.id, error: true)
        }, ready: { loading = false })
        .overlay { if loading { ProgressView().allowsHitTesting(false) } }
        .navigationTitle(p.text("调整头像", "Edit avatar"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }.disabled(saving)
            }
        }
        .skiffSheetNavigation()
        .interactiveDismissDisabled(saving)
        .onChange(of: state.hosts?.account) { _, _ in dismiss() }
    }

    private func save(_ avatar: String) async -> Bool {
        guard !saving, !state.busy, state.signedIn, owner == state.hosts?.account else { return false }
        saving = true
        defer { saving = false }
        if let toast = state.currentOperationToast, toast.kind == "local.failed",
           toast.resource_type == "bot", toast.resource_id == bot.id {
            state.dismissOperationToast()
        }
        if let select {
            select(avatar)
        } else {
            var changed = bot
            changed.avatar = avatar
            changed.avatar_file_id = nil
            changed.avatar_filename = nil
            guard await state.saveBotProfile(changed, baseline: bot) else { return false }
        }
        dismiss()
        return true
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
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if editingName {
                    SkiffInputFrame(focused: focused) {
                        TextField(p.text("名称", "Name"), text: $text,
                                  prompt: Text(p.text("名称", "Name")).foregroundStyle(SkiffTheme.weak))
                            .font(.body)
                            .foregroundStyle(SkiffTheme.ink)
                            .textFieldStyle(.plain)
                            .focused($focused)
                            .onSubmit(save)
                            .accessibilityIdentifier("skiff-edit-member-name")
                    }
                } else {
                    TextEditor(text: $text)
                        .font(.body)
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
                        .font(.caption)
                        .monospacedDigit()
                        .foregroundStyle(text.count > 120 ? SkiffTheme.danger : SkiffTheme.muted)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                }
                if !error.isEmpty {
                    Text(error).font(.footnote).foregroundStyle(SkiffTheme.danger)
                }
            }
            .padding(20)
            .disabled(saving)
        }
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }.disabled(saving)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving, action: save)
                    .disabled(saving || state.busy || !valid)
            }
        }
        .skiffSheetNavigation()
        .interactiveDismissDisabled(saving)
        .onAppear { text = editingName ? bot.displayName(chinese: p.chinese) : bot.summary ?? ""; focused = true }
        .onChange(of: text) { _, _ in error = "" }
    }

    private var valid: Bool {
        let name = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return editingName ? (!name.isEmpty && name.count <= 60) : text.count <= 120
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

// Keep hardware Return distinct from the iPad software keyboard's newline.
enum ComposerKey: Equatable {
    case send, queue, newline

    static func resolve(_ input: String, flags: UIKeyModifierFlags, composing: Bool, canQueue: Bool) -> Self? {
        guard !composing else { return nil }
        let modifiers = flags.intersection([.command, .control, .shift, .alternate])
        if input == "\t" { return modifiers.isEmpty && canQueue ? .queue : nil }
        guard input == "\r" else { return nil }
        if modifiers.isEmpty { return .send }
        if canQueue && (modifiers == .command || modifiers == .alternate) { return .queue }
        return .newline
    }
}

struct ComposerMention: Equatable {
    let range: NSRange
    let query: String

    init?(_ text: String, selection: NSRange) {
        guard selection.length == 0, let cursor = Range(selection, in: text)?.lowerBound,
              let at = text[..<cursor].lastIndex(of: "@") else { return nil }
        if let before = text[..<at].last, !before.isWhitespace && !before.isPunctuation { return nil }
        if text[..<at].last == "@" { return nil }
        let value = text[text.index(after: at)..<cursor]
        guard !value.contains(where: \.isWhitespace) else { return nil }
        range = NSRange(at..<cursor, in: text)
        query = String(value)
    }

    func matches(_ bots: [Bot], current: String, chinese: Bool) -> [Bot] {
        bots.filter {
            query.isEmpty || $0.displayName(chinese: chinese).localizedCaseInsensitiveContains(query)
                || $0.name.localizedCaseInsensitiveContains(query) || $0.id.localizedCaseInsensitiveContains(query)
        }.sorted { $0.id != current && $1.id == current }
    }
}

struct TabletComposer: UIViewRepresentable {
    final class Reference {
        weak var editor: Editor?
    }
    @Binding var text: String
    @Binding var focused: Bool
    let prompt: String
    let canQueue: Bool
    let reference: Reference
    let onMention: (ComposerMention?) -> Void
    let onMentionKey: ((String) -> Void)?
    let submit: (Bool) -> Void

    final class Editor: UITextView, UITextViewDelegate {
        // TextKit rounds line fragments independently, so four font.lineHeights can clip the last line.
        private var limit: (font: UIFont, height: CGFloat)?
        func fourLineHeight(for font: UIFont) -> CGFloat {
            if let limit, limit.font == font { return limit.height }
            let sample = UITextView()
            sample.font = font
            sample.textContainerInset = .zero
            sample.text = "A\nA\nA\nA"
            let height = sample.sizeThatFits(CGSize(width: 320, height: CGFloat.greatestFiniteMagnitude)).height
            limit = (font, height)
            return height
        }

        var onSubmit: ((Bool) -> Void)?
        var onTextChange: ((String) -> Void)?
        var onFocusChange: ((Bool) -> Void)?
        var canQueue = false
        var onMention: ((ComposerMention?) -> Void)?
        var onMentionKey: ((String) -> Void)?
        private var dismissedAt: Int?
        func textView(_ textView: UITextView, shouldChangeTextIn range: NSRange, replacementText replacement: String) -> Bool {
            dismissedAt = replacement.isEmpty && range.length > 0 ? range.location : nil
            return true
        }
        var currentMention: ComposerMention? {
            guard markedTextRange == nil, let token = ComposerMention(text, selection: selectedRange) else { return nil }
            return token.query.isEmpty && dismissedAt == selectedRange.location ? nil : token
        }
        func replaceMention(_ token: ComposerMention, with name: String) {
            guard currentMention == token else { return }
            selectedRange = token.range
            insertText("@" + name + " ")
        }

        // Handle hardware keys sent directly to the text view as well as menu commands.
        override func pressesBegan(_ presses: Set<UIPress>, with event: UIPressesEvent?) {
            if let onMentionKey, markedTextRange == nil, let key = presses.first?.key,
               key.modifierFlags.intersection([.command, .control, .shift, .alternate]).isEmpty {
                switch key.keyCode {
                case .keyboardReturnOrEnter, .keyboardReturn, .keypadEnter: onMentionKey("\r"); return
                case .keyboardTab: onMentionKey("\t"); return
                default: break
                }
            }
            super.pressesBegan(presses, with: event)
        }

        override var keyCommands: [UIKeyCommand]? {
            guard markedTextRange == nil else { return super.keyCommands }
            var inputs: [(String, UIKeyModifierFlags)] = [("\r", []), ("\r", .alternate), ("\r", .command), ("\r", .shift), ("\r", .control)]
            if canQueue || onMentionKey != nil { inputs.append(("\t", [])) }
            if onMentionKey != nil {
                inputs += [UIKeyCommand.inputUpArrow, UIKeyCommand.inputDownArrow, UIKeyCommand.inputEscape].map { ($0, []) }
            }
            return inputs.map { input, flags in
                let key = UIKeyCommand(input: input, modifierFlags: flags, action: #selector(handle(_:)))
                key.wantsPriorityOverSystemBehavior = true
                return key
            }
        }

        @objc private func handle(_ command: UIKeyCommand) {
            if let onMentionKey, let input = command.input, markedTextRange == nil,
               command.modifierFlags.intersection([.command, .control, .shift, .alternate]).isEmpty {
                onMentionKey(input)
                return
            }
            switch ComposerKey.resolve(command.input ?? "", flags: command.modifierFlags, composing: markedTextRange != nil, canQueue: canQueue) {
            case .send: onSubmit?(false)
            case .queue: onSubmit?(true)
            case .newline: insertText("\n")
            case nil: break
            }
        }

        func textViewDidChange(_ textView: UITextView) {
            onTextChange?(textView.text)
            onMention?(currentMention)
            invalidateIntrinsicContentSize()
        }

        func textViewDidChangeSelection(_ textView: UITextView) {
            if isFirstResponder { onMention?(currentMention) }
        }
        func textViewDidBeginEditing(_ textView: UITextView) {
            dismissedAt = nil
            onFocusChange?(true)
            onMention?(currentMention)
        }
        func textViewDidEndEditing(_ textView: UITextView) { onFocusChange?(false); onMention?(nil) }
    }

    func makeUIView(context: Context) -> Editor {
        let editor = Editor()
        reference.editor = editor
        editor.delegate = editor
        editor.font = .preferredFont(forTextStyle: .body)
        editor.adjustsFontForContentSizeCategory = true
        editor.backgroundColor = .clear
        editor.textContainerInset = .zero
        editor.textContainer.lineFragmentPadding = 0
        editor.accessibilityIdentifier = "skiff-chat-composer"
        return editor
    }

    func updateUIView(_ editor: Editor, context: Context) {
        if editor.canQueue != canQueue || (editor.onMentionKey == nil) != (onMentionKey == nil) {
            UIMenuSystem.main.setNeedsRebuild()
        }
        editor.canQueue = canQueue
        editor.onMentionKey = onMentionKey
        editor.onMention = onMention
        editor.onSubmit = submit
        editor.onTextChange = { text = $0 }
        editor.onFocusChange = { if focused != $0 { focused = $0 } }
        editor.textColor = UIColor(SkiffTheme.ink)
        editor.tintColor = editor.textColor
        editor.accessibilityLabel = prompt
        if editor.text != text && editor.markedTextRange == nil {
            editor.delegate = nil
            editor.text = text
            editor.delegate = editor
        }
        if focused && !editor.isFirstResponder { editor.becomeFirstResponder() }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: Editor, context: Context) -> CGSize? {
        guard let width = proposal.width, let font = uiView.font else { return nil }
        let natural = uiView.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude))
        return CGSize(width: width, height: ceil(min(uiView.fourLineHeight(for: font), max(font.lineHeight, natural.height))))
    }
}
