import SwiftUI

extension AppState {
    func chatWork(for session: Conversation?) -> ConversationBackgroundWork {
        session?.backgroundWork(workspaceWorkers: workspace.workers, collaborations: workspace.collaborations)
            ?? ConversationBackgroundWork()
    }
}

enum ChatPanelTab: String, Identifiable {
    case sessions, activity, tasks
    var id: String { rawValue }

    static func opening(for work: ConversationBackgroundWork) -> Self {
        work.isEmpty ? .sessions : .activity
    }

    static func tasks(in session: String, active: [WorkspaceTask], history: [WorkspaceTask]) -> [WorkspaceTask] {
        let open = Set(active.map(\.id))
        return active.filter { $0.session_id == session }
            + history.filter { $0.session_id == session && !$0.isActive && !open.contains($0.id) }
    }
}

// Finish dismissing the panel before presenting another sheet or jumping to a message.
struct ChatPanelTarget {
    enum Destination {
        case message(String)
        case peer(BotCollaboration)
        case task(WorkspaceTask, activityID: String? = nil)
    }
    let sessionID: String
    let generation: UUID
    let destination: Destination
}

struct ChatPanelPresented: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) { value = value || nextValue() }
}

struct ChatPanelPresenter: ViewModifier {
    @EnvironmentObject private var state: AppState
    @Binding var panel: ChatPanelTab?
    @State private var target: ChatPanelTarget?
    let bot: String
    let session: Conversation?
    let choose: (String) -> Void
    let openTask: (WorkspaceTask, String?) -> Void

    func body(content: Content) -> some View {
        content
            .preference(key: ChatPanelPresented.self, value: panel != nil)
            .sheet(item: $panel, onDismiss: followTarget) { initial in
                ChatPanel(tab: initial, bot: bot, session: session) { id in
                    panel = nil
                    if session?.id != id { choose(id) }
                } navigate: { destination in
                    guard let session else { return }
                    target = ChatPanelTarget(sessionID: session.id, generation: state.draftGeneration, destination: destination)
                    panel = nil
                }
            }
            .onChange(of: state.draftGeneration) { panel = nil; target = nil }
    }

    private func followTarget() {
        defer { target = nil }
        guard let target, let session, session.id == target.sessionID, session.botID == bot,
              target.generation == state.draftGeneration else { return }
        switch target.destination {
        case .message(let id): state.searchMessageJump = .init(sessionID: session.id, messageID: id)
        case .task(let task, let activity): openTask(task, activity)
        case .peer(let order): state.navigationRequest = Destination(id: order.to_bot_id, conversation: order.target_session_id)
        }
    }
}

struct ChatActivityPill: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.accessibilityReduceMotion) private var reduced
    @Environment(\.accessibilityReduceTransparency) private var opaque
    @Environment(\.scenePhase) private var phase
    @State private var pulse = false
    let layout: ChatHeaderLayout
    let paused: Bool
    let open: () -> Void

    private var label: some View {
        HStack(spacing: 7) {
            Text(p.text("进行中", "In progress")).font(.footnote.weight(.medium))
            Circle().fill(SkiffTheme.statusComplete).frame(width: 7, height: 7)
                .opacity(pulse ? 0.5 : 1)
                .onChange(of: !paused && !reduced && phase == .active, initial: true) { _, breathing in
                    withAnimation(breathing ? .easeInOut(duration: 1.35).repeatForever() : nil) { pulse = breathing }
                }
                .accessibilityHidden(true)
        }
        .foregroundStyle(SkiffTheme.ink)
    }

    var body: some View {
        Button(action: open) {
            let pill = label.lineLimit(1).padding(.horizontal, 12).frame(height: layout.pillHeight)
            Group {
                if opaque {
                    pill.background(SkiffTheme.card, in: Capsule())
                } else if #available(iOS 26, *) {
                    pill.glassEffect(.regular.interactive(), in: .capsule)
                } else {
                    pill.background(.regularMaterial, in: Capsule())
                }
            }
            .chatActivityAnchor()
            .padding(.bottom, ChatHeaderLayout.clearance)
            .frame(minHeight: 44, alignment: .bottom).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-chat-activity")
    }
}

struct ChatPanel: View {
    enum Page: Hashable { case archived }

    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State var tab: ChatPanelTab
    let bot: String
    let session: Conversation?
    let choose: (String) -> Void
    let navigate: (ChatPanelTarget.Destination) -> Void

    var body: some View {
        VStack(spacing: 0) {
            Picker(p.text("聊天", "Chat"), selection: $tab) {
                Text(p.text("会话", "Chats")).tag(ChatPanelTab.sessions)
                Text(p.text("进行中", "In progress")).tag(ChatPanelTab.activity)
                Text(p.text("任务", "Tasks")).tag(ChatPanelTab.tasks)
            }
            .pickerStyle(.segmented)
            switch tab {
            case .sessions:
                TopicList(bot: bot, selection: session?.id, choose: choose, archived: false)
            case .activity:
                if let session {
                    ChatActivityList(session: session, navigate: navigate).id(session.id)
                } else {
                    Text(p.text("暂无进行中的活动", "No activity"))
                }
            case .tasks:
                if let session {
                    ChatPanelTasks(session: session, navigate: navigate).id(session.id)
                } else {
                    Text(p.text("暂无任务", "No tasks"))
                }
            }
        }
        .padding(.horizontal, 16)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .navigationTitle(p.text("活动", "Activity"))
        .navigationBarTitleDisplayMode(.inline)
        .navigationDestination(for: Page.self) { page in
            switch page {
            case .archived:
                TopicList(bot: bot, selection: session?.id, choose: choose, archived: true)
                    .padding(.horizontal, 16)
                    .background(ProfileStyle.canvas.ignoresSafeArea())
                    .navigationTitle(p.text("已归档", "Archived"))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar(.hidden, for: .bottomBar)
            }
        }
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                SkiffSheetButton(.close) { dismiss() }.accessibilityIdentifier("skiff-close-chat-panel")
            }
        }
        .skiffSheetNavigation(background: ProfileStyle.canvas)
        .modifier(ConversationPrompts(enabled: true))
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }
}

private struct ChatPanelTasks: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var history: [WorkspaceTask]?
    @State private var error: String?
    let session: Conversation
    let navigate: (ChatPanelTarget.Destination) -> Void

    var body: some View {
        let tasks = ChatPanelTab.tasks(in: session.id, active: state.workspace.tasks, history: history ?? [])
        let revision = state.taskRevision
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                Text(session.displayTitle(chinese: p.chinese))
                    .font(.footnote).foregroundStyle(SkiffTheme.muted).padding(10)
                ForEach(tasks) { task in
                    TaskCardView(task: task, open: { navigate(.task(task)) }, compact: true)
                        .taskRow(selected: false, divider: task.id != tasks.last?.id)
                }
                Group {
                    if let error {
                        Text(error).foregroundStyle(SkiffTheme.danger)
                    } else if history == nil && state.networkAvailable == false && !state.preview {
                        Text(p.text("恢复连接后可查看历史任务", "Reconnect to see past tasks"))
                    } else if history == nil {
                        ProgressView()
                    } else if tasks.isEmpty {
                        Text(p.text("当前会话还没有任务", "No tasks in this conversation"))
                    }
                }
                .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                .frame(maxWidth: .infinity).padding()
            }
        }
        .recoveringRead(id: revision) {
            do {
                let all = try await state.loadTaskList(nil)
                guard !Task.isCancelled, state.taskRevision == revision else { return true }
                history = all.filter { !$0.isActive && $0.session_id == session.id }
                error = nil
                return true
            } catch {
                if !Task.isCancelled { self.error = p.taskError(error) }
                throw error
            }
        }
    }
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
    enum Kind { case device, collaboration }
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

private struct ChatActivityList: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var expanded: String?
    @State private var stopping: ChatActivity?
    let session: Conversation
    let navigate: (ChatPanelTarget.Destination) -> Void

    private func name(_ item: ChatActivity) -> String {
        switch item {
        case .collaboration(let order):
            state.workspace.bots.first { $0.id == order.to_bot_id }?.displayName(chinese: p.chinese) ?? p.text("派派", "Pai")
        case .device(let group):
            state.deviceWorkspace.nodes.first { $0.id == group.id }?.localizedDisplayName(chinese: p.chinese) ?? p.text("设备", "Device")
        }
    }

    private func stopLabel(_ item: ChatActivity) -> String {
        let title = name(item)
        switch item {
        case .collaboration: return p.text("停止与\(title)的协作", "Stop collaboration with \(title)")
        case .device: return p.text("停止 \(title) 执行", "Stop \(title) execution")
        }
    }

    var body: some View {
        let rows = ChatActivity.rows(work: state.chatWork(for: session))
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 0) {
                if rows.isEmpty {
                    Text(p.text("当前会话暂无进行中的活动", "No activity in this conversation"))
                        .font(.subheadline).foregroundStyle(SkiffTheme.muted).frame(maxWidth: .infinity).padding()
                }
                section(rows, .collaboration, title: p.text("协作派派", "Pais"))
                let count = rows.filter { $0.kind == .device }.count
                section(rows, .device, title: p.text("\(count) 台设备在工作", "\(count) \(count == 1 ? "device" : "devices") at work"))
            }
        }
        .alert(stopping.map(stopLabel) ?? "", isPresented: Binding(get: { stopping != nil }, set: { if !$0 { stopping = nil } }),
               presenting: stopping) { target in
            Button(p.text("停止", "Stop"), role: .destructive) {
                Task {
                    // Use only the attempts shown before confirmation, never new work on the same device.
                    switch target {
                    case .device(let group):
                        await state.cancelWorkers(sessionID: session.id, activities: group.activities)
                    case .collaboration(let order):
                        guard state.workspace.collaborations.contains(where: {
                            $0.id == order.id && $0.origin_session_id == session.id && $0.executing && $0.expectsReply
                        }) else { return }
                        await state.cancelCollaboration(order)
                    }
                }
            }.accessibilityIdentifier("skiff-confirm-activity-stop")
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        }
    }

    @ViewBuilder private func section(_ rows: [ChatActivity], _ kind: ChatActivity.Kind, title: String) -> some View {
        let items = rows.filter { $0.kind == kind }
        if !items.isEmpty {
            Text(title).font(.footnote).foregroundStyle(SkiffTheme.muted).padding(.top, 12)
            ForEach(items) { item in
                HStack(spacing: 4) {
                    Button { expanded = expanded == item.id ? nil : item.id } label: {
                        HStack(spacing: 12) {
                            if case .collaboration(let order) = item, let bot = state.workspace.bots.first(where: { $0.id == order.to_bot_id }) {
                                MemberAvatar(bot: bot, size: 30)
                            } else {
                                Image(systemName: kind == .device ? "desktopcomputer" : "person")
                                    .foregroundStyle(SkiffTheme.muted).frame(width: 30)
                            }
                            VStack(alignment: .leading, spacing: 4) {
                                Text(name(item)).font(.subheadline.weight(.medium)).lineLimit(1)
                                if case .collaboration(let order) = item {
                                    Text(order.title).font(.footnote).lineLimit(1).foregroundStyle(SkiffTheme.muted)
                                }
                            }
                            Spacer(minLength: 0)
                            if case .device(let group) = item {
                                if let start = group.start { Text(start, style: .timer).monospacedDigit().fixedSize() }
                                else if group.workers.allSatisfy({ $0.status == "queued" }) { Text(p.text("排队中", "Queued")) }
                            }
                            Image(systemName: expanded == item.id ? "chevron.down" : "chevron.right")
                                .font(.caption).foregroundStyle(SkiffTheme.muted)
                        }
                        .font(.footnote).foregroundStyle(SkiffTheme.ink)
                        .frame(minHeight: 60).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-activity-" + item.id)
                    Button { stopping = item } label: {
                        RoundedRectangle(cornerRadius: 1.8).frame(width: 8.5, height: 8.5)
                    }
                    .buttonStyle(RuntimeStopStyle())
                    .disabled(state.stoppingSessions.contains(session.id) || state.busy)
                    .help(stopLabel(item)).accessibilityLabel(stopLabel(item))
                    .accessibilityIdentifier("skiff-stop-" + item.id)
                }
                if expanded == item.id {
                    details(item)
                        .padding(.leading, 42)
                }
            }
        }
    }

    private func details(_ item: ChatActivity) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            switch item {
            case .collaboration(let order):
                Text(order.summary ?? order.title)
                link(order.id, taskID: order.task_id, activityID: order.activity_id ?? order.id)
                Button(p.text("查看协作会话", "View conversation")) { navigate(.peer(order)) }
                    .frame(minHeight: 44)
            case .device(let group):
                ForEach(group.workers) { worker in
                    if let summary = worker.summary, !summary.isEmpty { Text(summary) }
                    link(worker.id, taskID: worker.task_id, activityID: worker.id)
                }
            }
        }
        .font(.subheadline).foregroundStyle(SkiffTheme.inkMuted)
    }

    @ViewBuilder private func link(_ id: String, taskID: String?, activityID: String) -> some View {
        if let task = state.workspace.tasks.first(where: { task in
            taskID.map { task.id == $0 } ?? (task.handoffActivity(activityID) != nil)
        }) {
            Button(p.text("查看任务", "View task")) {
                navigate(.task(task, activityID: task.handoffActivity(activityID)?.id))
            }.frame(minHeight: 44)
        }
        if let source = session.realMessages.last(where: {
            $0.question_card?.collaboration?.id == id || $0.task_card?.id == id || $0.workerDecision?.worker_id == id
        }) {
            Button(p.text("定位原消息", "Show message")) { navigate(.message(source.id)) }.frame(minHeight: 44)
        }
    }
}
