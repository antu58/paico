import SwiftUI

struct Destination: Hashable {
    var id: String
    var conversation: String?
    var startNewSession = false
    var setupCompleted = false

    func initialSession(in sessions: @autoclosure () -> [Conversation]) -> String? {
        conversation ?? sessions().first { $0.botID == id && $0.is_main == true }?.id
    }

    // The phone route keeps its entry topic even after a tab switch. The
    // active conversation can clear before the wider stack takes over.
    func expandedSession(visible: Conversation?, tab: SessionTab?) -> String? {
        if let visible { return visible.botID == id ? visible.id : conversation }
        if let tab, tab.botID == id { return tab.sessionID }
        return conversation
    }

    @MainActor func creatingSessionIfNeeded(in state: AppState) async -> Self? {
        resolvingDraft(in: state)
    }
    @MainActor func resolvingDraft(in state: AppState) -> Self? {
        Destination(id: id, conversation: conversation ?? state.initialChat(for: id))
    }
}

struct SessionTab: Hashable, Identifiable {
    let botID: String
    let sessionID: String
    var id: String { sessionID }
    var destination: Destination { Destination(id: botID, conversation: sessionID) }
}

// Keep identities only: titles, avatars and statuses always come from the live workspace.
struct SessionTabs: Equatable {
    private var opened: [SessionTab] = []
    private var history: [SessionTab] = []
    private var mains: Set<SessionTab> = []
    private var seeded: Set<SessionTab> = []
    private var closedWhileLoading: Set<SessionTab> = []
    private(set) var active: SessionTab?
    private(set) var lastBotID: String?
    private(set) var temporary: SessionTab?
    var entries: [SessionTab] { opened.filter { $0.botID == lastBotID } }

    // nil means the first recent page is still loading. An empty page is authoritative.
    mutating func seed(main: SessionTab, recent: [SessionTab]?) {
        guard main.botID == lastBotID else { return }
        if mains.insert(main).inserted {
            opened.removeAll { $0 == main }
            opened.insert(main, at: 0)
        }
        guard let recent, seeded.insert(main).inserted else { return }
        let initial = recent.prefix(4).filter { $0.botID == main.botID && $0 != main && !closedWhileLoading.contains($0) }
        closedWhileLoading = closedWhileLoading.filter { $0.botID != main.botID }
        opened.removeAll { initial.contains($0) }
        opened.insert(contentsOf: initial, at: (opened.firstIndex(of: main) ?? 0) + 1)
    }

    mutating func select(botID: String, visible: [SessionTab] = []) {
        if lastBotID != botID {
            if let temporary { close(temporary) }
            lastBotID = botID
            active = nil
        }
        for tab in visible where tab.botID == botID && !opened.contains(tab) { opened.append(tab) }
    }

    mutating func open(_ tab: SessionTab, temporary isTemporary: Bool = false) {
        select(botID: tab.botID)
        if let temporary, temporary != tab { close(temporary) }
        temporary = isTemporary && (temporary == tab || !opened.contains(tab)) ? tab : nil
        if !opened.contains(tab) { opened.append(tab) }
        history.removeAll { $0 == tab }
        history.append(tab)
        active = tab
    }

    mutating func close(_ tab: SessionTab) {
        guard !mains.contains(tab), opened.contains(tab) else { return }
        if !seeded.contains(where: { $0.botID == tab.botID }) { closedWhileLoading.insert(tab) }
        opened.removeAll { $0 == tab }
        history.removeAll { $0 == tab }
        if temporary == tab { temporary = nil }
        if active == tab { active = history.last { $0.botID == lastBotID } ?? entries.first }
    }

    mutating func retain(_ valid: Set<SessionTab>) {
        opened.removeAll { !valid.contains($0) }
        history.removeAll { !valid.contains($0) }
        mains.formIntersection(valid)
        seeded.formIntersection(valid)
        closedWhileLoading.formIntersection(valid)
        if let temporary, !valid.contains(temporary) { self.temporary = nil }
        if let active, !valid.contains(active) {
            self.active = history.last { $0.botID == lastBotID } ?? entries.first
        }
    }
}

extension Binding where Value == SessionTabs {
    // A disappearing navigation stack can still publish its original tab.
    func forCurrentStack(_ isCurrent: @escaping () -> Bool) -> Self {
        Binding(get: { wrappedValue }, set: { value, transaction in
            guard isCurrent() else { return }
            self.transaction(transaction).wrappedValue = value
        })
    }
}

// A pending decision stays visible while background work continues.
enum SessionRingState: Equatable {
    case running, needsYou, completedUnread, completedRead

    init(status: String, needsYou: Bool, unread: Bool) {
        if needsYou { self = .needsYou }
        else if status == "running" { self = .running }
        else { self = unread ? .completedUnread : .completedRead }
    }
    var color: Color {
        switch self {
        case .running: SkiffTheme.statusRunning
        case .needsYou: SkiffTheme.statusAttention
        case .completedUnread: SkiffTheme.statusComplete
        case .completedRead: SkiffTheme.statusCompleteRead.opacity(0.65)
        }
    }
    var trimEnd: CGFloat {
        switch self {
        case .running: 0.72
        case .needsYou: 0.75
        case .completedUnread, .completedRead: 1
        }
    }
    @MainActor func accessibilityLabel(_ p: Preferences) -> String {
        switch self {
        case .running: p.text("进行中", "Running")
        case .needsYou: p.text("需要你", "Needs you")
        case .completedUnread: p.text("已完成，未读", "Completed, unread")
        case .completedRead: p.text("已完成，已读", "Completed, read")
        }
    }
}

struct SessionStatusRing: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let status: SessionRingState
    init(status: SessionRingState) { self.status = status }
    init(conversation: Conversation) {
        status = SessionRingState(status: conversation.status, needsYou: conversation.needs_you, unread: conversation.unread)
    }
    var body: some View {
        Group {
            if status == .running && !reduceMotion {
                TimelineView(.animation(minimumInterval: 1.0 / 30)) { timeline in
                    ring.rotationEffect(.degrees(timeline.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.2) * 300))
                }
            } else { ring }
        }
        .frame(width: 12, height: 12)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(status.accessibilityLabel(p))
    }
    private var ring: some View {
        Circle().trim(from: 0, to: status.trimEnd)
            .stroke(status.color, style: StrokeStyle(lineWidth: 1.8, lineCap: .round))
    }
}

// Keep the status local to the conversation, including collaboration receipts.
enum SidebarSessionStatus {
    static func resolve(_ conversation: Conversation, collaborations: [BotCollaboration]) -> SessionRingState {
        let related = collaborations.filter { $0.affectsSession(conversation.id) }
        if conversation.needs_you {
            return .needsYou
        }
        if conversation.foregroundBusy || conversation.status == "running" || conversation.executingWorkers || conversation.runtime_activity == nil && related.contains(where: \.executing) {
            return .running
        }
        // The authoritative unread fields include collaboration receipts.
        return conversation.unread ? .completedUnread : .completedRead
    }

}

struct SidebarSessionStatusMark: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let status: SessionRingState
    var unread = false

    var body: some View {
        Group {
            switch status {
            case .running:
                if reduceMotion { runningRing }
                else {
                    TimelineView(.animation(minimumInterval: 1.0 / 30)) { timeline in
                        runningRing.rotationEffect(.degrees(timeline.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.05) / 1.05 * 360))
                    }
                }
            case .needsYou:
                Text(status.accessibilityLabel(p))
                    .font(.caption2.weight(.medium))
                    .foregroundStyle(SkiffTheme.statusAttention)
                    .lineLimit(1)
                    .padding(.horizontal, 7).padding(.vertical, 3)
                    .background(SkiffTheme.statusAttention.opacity(0.1), in: Capsule())
            case .completedUnread:
                Circle().fill(SkiffTheme.statusComplete).frame(width: 8, height: 8)
            case .completedRead:
                EmptyView()
            }
        }
        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
        .accessibilityHidden(true)
    }

    private var runningRing: some View {
        let width: CGFloat = 1.8
        let size: CGFloat = 13
        return Circle().inset(by: width / 2).trim(from: 0, to: 0.75)
            .stroke(SkiffTheme.statusRunning, style: StrokeStyle(lineWidth: width, lineCap: .round))
            .frame(width: size, height: size)
            .overlay { if unread { Circle().fill(SkiffTheme.statusComplete).frame(width: 4, height: 4) } }
    }
}

// Keep the trailing column exactly as wide as the pen and header add action.
enum SidebarGeometry {
    static let controlWidth: CGFloat = 44
    static let gap: CGFloat = 7
    static let avatarSize: CGFloat = 30
}

enum NewRecord: String, Identifiable {
    case member, skill, device, guide
    var id: String { rawValue }
}

struct WorkspaceList: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let area: Area
    var selected: String?
    var selectedSession: String?
    var select: ((String, String?) -> Void)?
    var chooseArea: ((Area) -> Void)?
    @Binding var botPath: [Destination]
    @State private var localSearch = ""
    @State private var showsSearchBar = false
    var isRoot = true
    var embeddedSidebar = false
    var tabletRoot = false

    private var search: String { area == .nodes ? "" : localSearch }
    private var w: Workspace { area == .nodes ? state.deviceWorkspace : state.workspace }

    init(area: Area, selected: String? = nil, selectedSession: String? = nil,
         select: ((String, String?) -> Void)? = nil, chooseArea: ((Area) -> Void)? = nil,
         botPath: Binding<[Destination]> = .constant([]), isRoot: Bool = true,
         embeddedSidebar: Bool = false, tabletRoot: Bool = false) {
        self.area = area
        self.selected = selected; self.selectedSession = selectedSession; self.select = select; self.chooseArea = chooseArea
        self.isRoot = isRoot
        self.embeddedSidebar = embeddedSidebar; self.tabletRoot = tabletRoot
        _botPath = botPath
    }

    var body: some View {
        VStack(spacing: 0) {
            if !embeddedSidebar {
                if area != .nodes && showsSearchBar {
                    SkiffSearchField(placeholder: area == .bots ? p.text("筛选派派", "Filter Pais") : p.text("搜索", "Search"),
                                     text: $localSearch,
                                     clearLabel: p.text("清除搜索", "Clear search"))
                        .padding(.horizontal, 14)
                        .padding(.vertical, 4)
                        .background(SkiffTheme.canvas)
                    SkiffHairlineDivider()
                }
            }

            listContent
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background((embeddedSidebar ? Color.clear : area == .nodes ? ProfileStyle.canvas : SkiffTheme.canvas).ignoresSafeArea())
        .navigationTitle(embeddedSidebar ? "" : area.label(p))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !embeddedSidebar {
                workspaceActions
            }
        }
        .navigationDestination(for: Destination.self) { dest in
            WorkspaceDetail(area: area, id: dest.id, requestedSession: dest.conversation,
                            startNewSession: dest.startNewSession, showsBackButton: true).id(dest)
                .toolbar(.hidden, for: .tabBar)
        }
    }

    @ToolbarContentBuilder private var workspaceActions: some ToolbarContent {
        if area == .skills {
            ToolbarItem(placement: .topBarTrailing) {
                Button(p.text("搜索", "Search"), systemImage: "magnifyingglass") {
                    withAnimation(.easeInOut(duration: 0.16)) {
                        showsSearchBar.toggle()
                        if !showsSearchBar { localSearch = "" }
                    }
                }
            }
        }
        if area == .bots && isRoot && select == nil && !tabletRoot {
            ToolbarItem(placement: .topBarTrailing) {
                Button(p.text("全局搜索", "Search workspace"), systemImage: "magnifyingglass") {
                    state.showsGlobalSearch = true
                }
                .accessibilityIdentifier("skiff-global-search")
            }
        }
        if area == .bots, !state.isHydratingWorkspace {
            ToolbarItem(placement: .topBarTrailing) { add(.member, title: p.text("新建派派", "New Pai")) }
        }
        if area == .nodes, !w.listedDevices.isEmpty {
            ToolbarItem(placement: .topBarTrailing) { add(.device, title: p.text("添加设备", "Add device")) }
        }
        if area == .skills {
            ToolbarItem(placement: .topBarTrailing) { add(.skill, title: p.text("添加技能", "Add skill")) }
        }
    }

    private var deviceFooter: AnyView? {
        guard state.hosts != nil, let action = state.hostExtensions.view(.nodeListBanner) else { return nil }
        return AnyView(action.environment(\.compactDeviceList, embeddedSidebar).buttonStyle(.plain))
    }

    @ViewBuilder private var listContent: some View {
        if area == .skills && w.skills.isEmpty {
            if select != nil {
                RiverEmptyState(scene: .summit, title: p.text("暂无技能", "No skills"))
            } else if state.recommendedSkillsLoaded && state.recommendedSkills.isEmpty {
                RiverEmptyState(scene: .summit, title: p.text("暂无技能", "No skills"),
                                subtitle: p.text("暂无推荐技能", "No recommendations"))
                    .recoveringRead(id: area) { await state.loadRecommendedSkills() }
            } else {
                VStack(spacing: 0) {
                    RiverEmptyState(scene: .summit, title: p.text("暂无技能", "No skills"))
                        .frame(height: 220)
                    SkiffHairlineDivider()
                    RecommendedSkillsHome(query: search)
                }
            }
        } else if area == .nodes && w.listedDevices.isEmpty {
            if embeddedSidebar {
                if state.preview || state.hosts?.baseline != nil {
                    RiverEmptyState(scene: .drift, title: p.text("尚未接入设备", "No connected devices"), footer: deviceFooter)
                }
            } else {
                PhysicalDevicesEmptyState(footer: deviceFooter)
            }
        } else if area == .bots && state.isHydratingWorkspace {
            chatSkeleton
        } else if area == .bots && w.orderedMembers.isEmpty {
            if embeddedSidebar {
                RiverEmptyState(scene: .drift, title: p.text("暂无派派", "No Pais"))
            } else if w.bots.isEmpty {
                PaiEmptyView()
            } else {
                RiverEmptyState(scene: .call, title: p.text("还没有派派", "No Pais yet"))
            }
        } else if !search.isEmpty && !hasSearchResults {
            RiverEmptyState(scene: .drift, title: p.text("未找到匹配内容", "No matching results"), subtitle: search)
        } else {
            let rows = ScrollView {
                LazyVStack(alignment: .leading, spacing: area == .bots ? 12 : area == .nodes && !embeddedSidebar ? 10 : 2) {
                    switch area {
                    case .bots:
                        ForEach(w.orderedMembers.filter { includes($0.displayName(chinese: p.chinese) + " " + ($0.summary ?? "")) }) { bot in
                            if state.hosts?.baseline?.bots[bot.id]?.needsSetup == true {
                                target(bot.id) {
                                    HStack(spacing: SidebarGeometry.gap) {
                                        MemberAvatar(bot: bot, size: SidebarGeometry.avatarSize)
                                        Text(bot.name).font(.body).foregroundStyle(SkiffTheme.paiHeading)
                                        let failed = state.hosts?.setupFailure(bot.id) != nil
                                        Text(failed ? p.text("配置失败", "Setup failed") : p.text("配置中", "Setting up"))
                                            .font(.caption).foregroundStyle(SkiffTheme.muted).layoutPriority(1)
                                    }
                                    .lineLimit(1)
                                    .frame(maxWidth: .infinity, minHeight: SidebarGeometry.controlWidth, alignment: .leading)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                            } else {
                                memberSection(bot)
                            }
                        }
                    case .skills:
                        ForEach(w.skills.filter { $0.matches(search) }) { skill in
                            target(skill.id) {
                                RowInfo(title: skill.name, subtitle: skill.description, symbol: "sparkles",
                                        selected: selected == skill.id)
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-personal-skill-" + skill.id)
                        }
                    case .nodes:
                        ForEach(w.nodesByName(p)) { node in
                            nodeTarget(node)
                        }
                        deviceFooter
                    case .tasks, .me, .notifications, .schedules, .mcp: EmptyView()
                    }
                }
                .padding(.leading, area == .bots ? (embeddedSidebar ? 14 : 16) : (embeddedSidebar ? 8 : 12))
                .padding(.trailing, embeddedSidebar ? 8 : (area == .bots ? 16 : 12))
                .padding(.vertical, 8)
            }
            rows
        }
    }

    private var chatSkeleton: some View {
        let size = SidebarGeometry.avatarSize
        return VStack(alignment: .leading, spacing: 4) {
            ForEach([92, 126, 76, 108], id: \.self) { width in
                HStack(spacing: SidebarGeometry.gap) {
                    RoundedRectangle(cornerRadius: size * 0.24, style: .continuous)
                        .frame(width: size, height: size)
                    RoundedRectangle(cornerRadius: 4, style: .continuous)
                        .frame(width: CGFloat(width), height: 12)
                }
                .frame(minHeight: 48)
            }
        }
        .foregroundStyle(SkiffTheme.line)
        .padding(.leading, 14)
        .padding(.vertical, 8)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(p.text("正在加载对话", "Loading chats"))
        .accessibilityIdentifier("skiff-chat-skeleton")
    }

    private func memberSection(_ bot: Bot) -> some View {
        let main = state.mainSession(bot.id)
        let short = state.recentTopics(bot.id)
        let deleting = state.deletingBotIDs.contains(bot.id)
        let selected = main != nil && selectedSession == main?.id
        let selection = embeddedSidebar ? SkiffTheme.tabletListSelection : SkiffTheme.hover
        let name = bot.displayName(chinese: p.chinese)
        let status = main.map { SidebarSessionStatus.resolve($0, collaborations: w.collaborations) }
        return VStack(alignment: .leading, spacing: 2) {
            target(bot.id, conversation: main?.id) {
                HStack(spacing: SidebarGeometry.gap) {
                    MemberAvatar(bot: bot, size: SidebarGeometry.avatarSize)
                    Text(name)
                        .font(.body.weight(selected || main?.unread == true ? .semibold : .medium))
                        .foregroundStyle(SkiffTheme.ink)
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    if let status { SidebarSessionStatusMark(status: status, unread: main?.unread == true).fixedSize() }
                }
                .padding(.horizontal, 8)
                .frame(minHeight: 48)
                .background(selected ? selection : Color.clear, in: RoundedRectangle(cornerRadius: embeddedSidebar ? 7 : 10, style: .continuous))
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(selected ? [.isSelected, .isHeader] : .isHeader)
            .accessibilityValue([state.paiStatusLabel(bot), status?.accessibilityLabel(p)].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ", "))
            .accessibilityIdentifier("skiff-member-row-" + bot.id)
            .disabled(deleting)

            ForEach(short) { c in
                let isSelected = selectedSession == c.id
                let status = SidebarSessionStatus.resolve(c, collaborations: w.collaborations)
                HStack(spacing: 0) {
                    target(bot.id, conversation: c.id) {
                        SidebarSessionLabel(conversation: c, status: status, selected: isSelected)
                    }
                    .buttonStyle(.plain)
                    .accessibilityValue(status.accessibilityLabel(p))
                    .accessibilityAddTraits(isSelected ? .isSelected : [])
                    .contextMenu { SessionTitleAction(id: c.id) }
                    .accessibilityActions { SessionTitleAction(id: c.id) }
                    .accessibilityIdentifier("skiff-sidebar-session-" + c.id)
                    .disabled(deleting)
                }
                .background(isSelected ? selection : Color.clear,
                            in: RoundedRectangle(cornerRadius: 7, style: .continuous))
            }
        }
        .task(id: state.topics.changes[bot.id, default: 0]) {
            do { try await Task.sleep(for: .milliseconds(140)) } catch { return }
            await state.loadRecentTopics(bot.id)
        }
    }

    private func open(_ destination: Destination) {
        if let concrete = destination.resolvingDraft(in: state) {
            navigate(concrete)
        }
    }
    private func navigate(_ destination: Destination) {
        if let select { select(destination.id, destination.conversation) }
        else if botPath.last != destination { botPath.append(destination) }
    }
    private var hasSearchResults: Bool {
        switch area {
        case .bots: w.orderedMembers.contains { includes($0.displayName(chinese: p.chinese) + " " + ($0.summary ?? "")) }
        case .skills: w.skills.contains { $0.matches(search) }
        default: true
        }
    }
    private func includes(_ value: String) -> Bool { search.isEmpty || value.localizedCaseInsensitiveContains(search) }
    private func add(_ type: NewRecord, title: String) -> some View {
        Button(title, systemImage: "plus") {
            state.newRecord = type
        }
        .disabled(state.busy)
        .accessibilityIdentifier("skiff-add-" + type.rawValue)
    }
    private func nodeTarget(_ node: Node) -> some View {
        NodeListRow(node: node, compact: embeddedSidebar, selected: selected == node.id) {
            open(Destination(id: node.id, conversation: nil))
        }
    }
    @ViewBuilder private func target<Label: View>(_ id: String, conversation: String? = nil, @ViewBuilder label: () -> Label) -> some View {
        if let select {
            Button { select(id, conversation) } label: { label() }
                .hoverEffect(.highlight, isEnabled: embeddedSidebar)
        } else {
            NavigationLink(value: Destination(id: id, conversation: conversation)) { label() }
        }
    }

}

// Native menus need an image, so render the same two concentric arcs at each display size.
private func runningTaskImage(_ size: CGFloat, scheme: ColorScheme) -> Image {
    let format = UIGraphicsImageRendererFormat()
    let color = UIColor(SkiffTheme.statusRunning).resolvedColor(with: UITraitCollection(userInterfaceStyle: scheme == .dark ? .dark : .light))
    let image = UIGraphicsImageRenderer(size: CGSize(width: size, height: size), format: format).image { renderer in
        let context = renderer.cgContext
        context.scaleBy(x: size / 24, y: size / 24)
        context.setStrokeColor(color.cgColor)
        context.setLineWidth(1.75)
        context.strokeEllipse(in: CGRect(x: 2, y: 2, width: 20, height: 20))
        context.setFillColor(color.cgColor)
        context.addArc(center: CGPoint(x: 12, y: 12), radius: 7.35, startAngle: -.pi / 2, endAngle: .pi / 2, clockwise: false)
        context.fillPath()
    }
    return Image(uiImage: image.withRenderingMode(.alwaysOriginal))
}

struct TaskStatusIcon: View {
    @Environment(\.colorScheme) private var scheme
    let status: String
    var size: CGFloat = 16
    var body: some View {
        Group {
            switch status {
            case "planned":
                Circle()
                    .strokeBorder(SkiffTheme.muted, style: StrokeStyle(lineWidth: 1.2, dash: [2, 2]))
                    .frame(width: 12, height: 12)
            case "doing":
                runningTaskImage(size, scheme: scheme)
            case "needs-you":
                Image(systemName: "exclamationmark.circle.fill").font(.system(size: 13)).foregroundStyle(SkiffTheme.danger)
            case "blocked":
                Image(systemName: "minus.circle")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(SkiffTheme.danger)
            case "done":
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(SkiffTheme.statusComplete)
            case "canceled", "cancelled":
                Image(systemName: "xmark.circle")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(SkiffTheme.muted)
            default: // todo
                Circle()
                    .strokeBorder(SkiffTheme.muted, lineWidth: 1.5)
                    .frame(width: 12, height: 12)
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
    }
}

struct TaskEditSheet: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    // Keep the initial version paired with the draft across workspace refreshes.
    @State private var task: WorkspaceTask
    @State private var title: String
    @State private var summary: String
    @State private var description: String
    @State private var status: String
    @State private var saving = false
    @State private var errorText = ""

    init(task: WorkspaceTask, status: String?) {
        _task = State(initialValue: task)
        _title = State(initialValue: task.title)
        _summary = State(initialValue: task.summary)
        _description = State(initialValue: task.description)
        _status = State(initialValue: status ?? task.status)
    }

    private var canSave: Bool {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return !saving && !cleanTitle.isEmpty && cleanTitle.unicodeScalars.count <= 120 && summary.unicodeScalars.count <= 4000 && description.unicodeScalars.count <= 8000
    }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    VStack(alignment: .leading, spacing: 6) {
                        TaskStatusMenu(status: status, choices: TaskFilter.active) { status = $0 }
                        SkiffFieldLabel(p.text("标题", "Title"))
                        SkiffTextField(placeholder: p.text("任务标题", "Task title"), text: $title)
                            .accessibilityIdentifier("skiff-task-edit-title")
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        SkiffFieldLabel(p.text("描述", "Description"))
                        SkiffTextField(placeholder: p.text("任务描述", "Task description"), text: $description, axis: .vertical, lineLimit: 3...8)
                        SkiffFieldLabel(p.text("进展摘要", "Progress summary"))
                        SkiffTextField(placeholder: p.text("简述当前进展", "Brief progress summary"), text: $summary, axis: .vertical, lineLimit: 3...6)
                            .accessibilityIdentifier("skiff-task-edit-summary")
                    }
                    if !errorText.isEmpty {
                        Text(errorText)
                            .font(.system(size: 12.5))
                            .foregroundStyle(SkiffTheme.danger)
                            .accessibilityIdentifier("skiff-task-edit-error")
                    }
                }
                .padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .navigationTitle(p.text("编辑任务", "Edit task"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }
                    .disabled(saving)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving) {
                    guard canSave else { return }
                    saving = true
                    errorText = ""
                    Task {
                        let err = await state.editTask(task.id, version: task.version, title: title, summary: summary, description: description, status: status == task.status ? nil : status)
                        saving = false
                        if let err { errorText = err } else { dismiss() }
                    }
                }
                .disabled(!canSave)
                .accessibilityIdentifier("skiff-task-edit-save")
            }
        }
        .skiffSheetNavigation()
    }
}

@MainActor private func shortTaskTime(_ value: String, _ p: Preferences, clock: Bool = false) -> String {
    let date = Conversation.parseDate(value)
    guard date != .distantPast else { return "" }
    if clock { return date.formatted(date: .omitted, time: .shortened) }
    let minutes = Int(-date.timeIntervalSinceNow / 60)
    if minutes < 1 { return p.text("刚刚", "Now") }
    if minutes < 60 { return p.text("\(minutes) 分钟前", "\(minutes)m ago") }
    let parts = Calendar.current.dateComponents([.month, .day], from: date)
    return String(format: "%02d-%02d", parts.month ?? 0, parts.day ?? 0)
}

struct MessageTaskLink: Identifiable {
    let id: String
    let source: String
}

func messageTaskHeight(content: CGFloat, available: CGFloat) -> CGFloat {
    // Content includes the grabber on iPad. Reserve space for the system toolbar.
    min(max(240, content + 64), max(280, available * 0.72), available)
}

struct MessageTaskPresenter: ViewModifier {
    @Binding var link: MessageTaskLink?
    @State private var available: CGFloat = 0

    func body(content: Content) -> some View {
        if UIDevice.current.userInterfaceIdiom == .pad {
            // Regular-width system sheets float in the middle. Keep the same
            // presentation when the iPad window moves between split sizes.
            content.fullScreenCover(item: $link) { item in
                MessageTaskSheet(link: item, phoneHeight: nil)
                    .presentationBackground(.clear)
            }
        } else {
            content
                .onGeometryChange(for: CGFloat.self) { $0.size.height + $0.safeAreaInsets.top } action: {
                    if $0 > 0 { available = $0 }
                }
                .sheet(item: $link) { item in
                    MessageTaskSheet(link: item, phoneHeight: available)
                }
        }
    }
}

private struct MessageTaskClose: View {
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        SkiffSheetButton(.close) { dismiss() }
            .keyboardShortcut(.cancelAction)
            .accessibilityIdentifier("message-task-close")
    }
}

private struct MessageTaskSheet: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let link: MessageTaskLink
    let phoneHeight: CGFloat?
    @State private var task: WorkspaceTask?
    @State private var contentHeight: CGFloat = 0
    @State private var expanded = false
    @GestureState private var drag: CGFloat = 0

    var body: some View {
        if let phoneHeight {
            let compact = PresentationDetent.height(messageTaskHeight(content: contentHeight, available: phoneHeight))
            detail
                .presentationDetents([compact, .large], selection: Binding(
                    get: { expanded ? .large : compact }, set: { expanded = $0 == .large }
                ))
                .presentationDragIndicator(.visible)
                .presentationCompactAdaptation(.sheet)
        } else {
            GeometryReader { geometry in
                let available = geometry.size.height
                let compact = messageTaskHeight(content: contentHeight + 44, available: available)
                let height = expanded ? available : compact
                ZStack(alignment: .bottom) {
                    SkiffTheme.scrim.ignoresSafeArea().onTapGesture { dismiss() }
                        .accessibilityHidden(true)
                    VStack(spacing: 0) {
                        grabber
                        detail
                    }
                    .frame(maxWidth: 640)
                    .frame(height: min(available, height - min(drag, 0)))
                    .background {
                        UnevenRoundedRectangle(topLeadingRadius: 24, topTrailingRadius: 24)
                            .fill(SkiffTheme.canvas).ignoresSafeArea(.container, edges: .bottom)
                    }
                    .offset(y: max(0, drag))
                    .animation(.snappy, value: expanded)
                    .animation(.snappy, value: compact)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottom)
            }
            .accessibilityAction(.escape) { dismiss() }
        }
    }

    private var grabber: some View {
        Button { expanded.toggle() } label: {
            Capsule().fill(SkiffTheme.weak.opacity(0.55)).frame(width: 36, height: 5)
                .frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(expanded ? p.text("收起", "Collapse") : p.text("展开", "Expand"))
        .accessibilityIdentifier("message-task-grabber")
        .simultaneousGesture(DragGesture().updating($drag) { value, offset, _ in
            offset = value.translation.height
        }.onEnded { value in
            let distance = value.predictedEndTranslation.height
            if distance < -44 { expanded = true }
            else if distance > 44 {
                if expanded { expanded = false } else { dismiss() }
            }
        })
    }

    private var detail: some View {
        Group {
            if let task {
                TaskDetail(initial: task, source: link.source, messageHeight: $contentHeight)
                    .accessibilityIdentifier("message-task-content")
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                Text(verbatim: link.id).font(.footnote.monospaced()).foregroundStyle(SkiffTheme.muted)
                    .lineLimit(1)
            }
            if task == nil {
                ToolbarItem(placement: .topBarTrailing) { MessageTaskClose() }
            }
        }
        .skiffSheetNavigation()
        .task {
            guard task == nil else { return }
            let result = await state.linkedTask(link.id)
            guard !Task.isCancelled else { return }
            if let result { task = result } else { dismiss() }
        }
    }
}

struct TaskDetail: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State private var locatedActivityID: String?
    @State private var highlightedActivityID: String?
    let initial: WorkspaceTask
    var source: String? = nil
    var activityID: String?
    var close: (() -> Void)?
    var messageHeight: Binding<CGFloat>?
    private var task: WorkspaceTask {
        guard let current = state.workspace.tasks.first(where: { $0.id == initial.id }),
              (current.version ?? 0) >= (initial.version ?? 0) else { return initial }
        return current
    }
    var body: some View {
        ScrollViewReader { proxy in
            ScrollView {
                TaskCardView(task: task, source: source, activityID: activityID,
                             highlightedActivityID: highlightedActivityID, close: close, fromMessage: messageHeight != nil)
                    .padding(.horizontal, 20).padding(.bottom, 20).frame(maxWidth: 740)
                    .onGeometryChange(for: CGFloat.self) { messageHeight == nil ? 0 : ceil($0.size.height) } action: {
                        messageHeight?.wrappedValue = $0
                    }
            }
            .onChange(of: activityID, initial: true) {
                guard let activityID, locatedActivityID != activityID, task.handoffActivity(activityID) != nil else { return }
                locatedActivityID = activityID
                proxy.scrollTo(activityID, anchor: .center)
                highlightedActivityID = activityID
            }
            .modifier(LocationHighlightExpiry(target: $highlightedActivityID))
        }
        .onChange(of: task.activities) {
            if let activityID, task.handoffActivity(activityID) == nil { dismiss() }
        }
        .background(SkiffTheme.canvas)
        .navigationTitle(messageHeight == nil ? task.code : "")
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: state.workspace.tasks.contains { $0.id == initial.id }) { _, active in
            if initial.isActive != active {
                if let close { close() } else { dismiss() }
            }
        }
    }
}

private struct TaskTimeline: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let task: WorkspaceTask
    let name: String
    let source: String?
    let activityID: String?
    let highlightedActivityID: String?
    let fromMessage: Bool
    @State private var collapsed = false
    @Environment(\.dynamicTypeSize) private var typeSize

    private func action(_ item: TaskActivity) -> String {
        let receipt = item.activity_type == "receipt"
        if item.activity_type == "schedule" { return p.text("发起定时任务", "Scheduled request") }
        if item.activity_type == "needs_you" {
            return item.reviewable(in: task) ? p.text("等待你的确认", "Awaiting your decision") : p.text("发起确认", "Requested a decision")
        }
        let peer: String
        if item.activity_type == "device_run" || item.node_id != nil {
            let node = state.deviceWorkspace.nodes.first { $0.id == item.node_id }
            peer = node?.localizedDisplayName(chinese: p.chinese) ?? item.node_alias ?? item.node_name ?? p.text("设备", "Device")
        } else {
            let id = receipt ? item.source_bot_id : item.target_bot_id
            let bot = state.workspace.bots.first { $0.id == id }
            peer = bot?.displayName(chinese: p.chinese) ?? (receipt ? item.source_bot_name : item.target_bot_name) ?? p.text("派派", "Pai")
        }
        let issue: String
        switch item.channel_status {
        case .undelivered: issue = p.text("请求未送达", "Request not delivered")
        case .disconnected: issue = p.text("连接中断", "Connection lost")
        case .timeout: issue = p.text("调用超时", "Call timed out")
        case .interrupted: issue = p.text("执行通道异常", "Execution channel error")
        case .receiptError: issue = p.text("回执整理中断", "Reply processing interrupted")
        default: return HandoffCard.flow(receipt ? item.receipt_source ?? "unknown" : "out", peer, item.action_title, p.chinese)
        }
        return (receipt ? "← " : "→ ") + issue + " · " + peer
    }

    @ViewBuilder
    private func entry(_ item: TaskActivity?, last: Bool) -> some View {
        let waiting = item?.reviewable(in: task) == true
        let title = item.map(action) ?? name + p.text(" 创建了任务", " created the task")
        let ring = item?.channel_status.map { $0 == .returned ? SkiffTheme.success : SkiffTheme.danger }
            ?? (waiting ? SkiffTheme.amber : SkiffTheme.weak)
        let jump: (() -> Void)? = item.flatMap { activity in
            guard !(activity.session_id ?? "").isEmpty, !(activity.bot_id ?? "").isEmpty,
                  activity.activity_type != "needs_you" || activity.id != task.id else { return nil }
            return {
                if source != nil { dismiss() }
                Task { await state.openTaskActivity(activity, returningTo: source) }
            }
        }
        let stacked = fromMessage && typeSize.isAccessibilitySize
        let layout = stacked
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: 4))
            : AnyLayout(HStackLayout(alignment: .firstTextBaseline, spacing: 8))
        let row = layout {
            Text(verbatim: title).lineLimit(stacked || (item != nil && item?.id == activityID && !collapsed) ? nil : 1)
                .foregroundStyle(waiting ? SkiffTheme.amber : SkiffTheme.muted)
                .frame(maxWidth: .infinity, alignment: .leading)
            HStack(spacing: 8) {
                if jump != nil && waiting {
                    Text(p.text("去处理", "Review")).font(.caption).foregroundStyle(SkiffTheme.amber).fixedSize()
                }
                Text(shortTaskTime(item?.created_at ?? item?.updated_at ?? task.created_at, p, clock: true))
                    .font(.caption.monospacedDigit()).foregroundStyle(SkiffTheme.weak).fixedSize()
                if jump != nil {
                    Image(systemName: "chevron.right").font(.caption2).foregroundStyle(SkiffTheme.muted).accessibilityHidden(true)
                }
            }
        }
        .font(.subheadline)
        .padding(.vertical, fromMessage ? 6 : 0)
        .frame(minHeight: 44)
        .padding(.leading, 27)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .background(alignment: .topLeading) {
            ZStack(alignment: .topLeading) {
                if !last {
                    Rectangle().fill(SkiffTheme.line.opacity(fromMessage ? 0.75 : 1)).frame(width: 1)
                        .padding(.leading, 9).padding(.vertical, 8).offset(y: 22)
                }
                Circle().strokeBorder(ring, lineWidth: 1.5)
                    .frame(width: 10, height: 10).padding(.leading, 4.5).padding(.top, 17)
            }
        }
        if let jump, let item {
            Button(action: jump) { row }.buttonStyle(.plain)
                .accessibilityHint(p.text("查看原消息", "View original message"))
                .accessibilityIdentifier("task-source-" + item.id)
        } else { row }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(p.text("动态", "Activity")).font(fromMessage ? .subheadline.weight(.semibold) : .headline).padding(.vertical, 16)
            entry(nil, last: task.activities.isEmpty)
            let rows = task.activities.sorted {
                (Conversation.parseDate($0.created_at ?? $0.updated_at), $0.created_seq ?? 0, $0.reply_to_card_id == nil ? 0 : 1)
                    < (Conversation.parseDate($1.created_at ?? $1.updated_at), $1.created_seq ?? 0, $1.reply_to_card_id == nil ? 0 : 1)
            }
            ForEach(rows, id: \.uniqueKey) { item in
                if item.id == activityID {
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(spacing: 0) {
                            entry(item, last: rows.last == item)
                            Button { collapsed.toggle() } label: {
                                Image(systemName: collapsed ? "chevron.down" : "chevron.up")
                                    .font(.caption).foregroundStyle(SkiffTheme.muted)
                                    .frame(width: 44, height: 44).contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel((collapsed ? p.text("展开动态", "Expand activity") : p.text("收起动态", "Collapse activity")) + " · " + action(item))
                            .accessibilityIdentifier("task-toggle-" + item.id)
                        }
                        if !collapsed {
                            let summary = NativeMarkdown.summary(item.summary)
                            let date = Conversation.parseDate(item.created_at ?? item.updated_at)
                            Text(verbatim: summary.isEmpty ? date.formatted(date: .abbreviated, time: .standard) : summary)
                                .font(.subheadline).foregroundStyle(SkiffTheme.inkMuted)
                                .padding(.leading, 27).padding([.trailing, .bottom], 12)
                                .accessibilityIdentifier("task-expanded-" + item.id)
                        }
                    }
                    .locationHighlight(highlightedActivityID == item.id)
                    .id(item.id)
                } else { entry(item, last: rows.last == item) }
            }
        }
    }
}

private struct TaskProgress: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let task: WorkspaceTask
    let source: String?

    var body: some View {
        let reviews = task.reviews
        let active = task.activities.filter { $0.current(in: task) && ($0.status == "queued" || $0.status == "running") }
        let returning = active.filter { $0.activity_type == "receipt" }.count
        let delegated = active.count - returning
        let labels = [
            reviews.isEmpty ? nil : p.text("\(reviews.count) 项待确认", "\(reviews.count) to review"),
            delegated == 0 ? nil : p.text("\(delegated) 项进行中", "\(delegated) in progress"),
            returning == 0 ? nil : p.text("\(returning) 项交接中", returning == 1 ? "1 handoff pending" : "\(returning) handoffs pending")
        ].compactMap { $0 }
        if !labels.isEmpty {
            Text(labels.joined(separator: " · ")).font(.subheadline).foregroundStyle(SkiffTheme.muted)
        }
        ForEach(reviews) { item in
            Button {
                if source != nil { dismiss() }
                Task { await state.openTaskActivity(item, returningTo: source) }
            } label: {
                HStack(spacing: 6) {
                    Text(item.summary.isEmpty ? p.text("查看原消息", "View original message") : item.summary)
                        .lineLimit(1).frame(maxWidth: .infinity, alignment: .leading)
                    Text(p.text("去处理", "Review")).foregroundStyle(SkiffTheme.amber).fixedSize()
                    Image(systemName: "chevron.right").font(.caption2).foregroundStyle(SkiffTheme.muted)
                }.font(.subheadline).frame(minHeight: 44).contentShape(Rectangle())
            }.buttonStyle(.plain)
        }
    }
}

struct TaskLine<Icon: View, Metadata: View>: View {
    let title: String
    @ViewBuilder let icon: () -> Icon
    @ViewBuilder let metadata: () -> Metadata

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            icon().frame(width: 16, height: 16).padding(.top, 2)
            VStack(alignment: .leading, spacing: 8) {
                Text(title).font(.body.weight(.medium)).lineSpacing(4).lineLimit(2)
                    .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                metadata()
            }
        }
        .padding(.vertical, 13)
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
    }
}

extension View {
    func taskRow(selected: Bool, divider: Bool) -> some View {
        padding(.leading, 10)
            .background(selected ? SkiffTheme.tabletListSelection : Color.clear, in: RoundedRectangle(cornerRadius: 7))
            .accessibilityAddTraits(selected ? .isSelected : [])
            .overlay(alignment: .bottom) {
                if divider && !selected { Divider().padding(.leading, 36).padding(.trailing, 10) }
            }
    }

    func taskDetailTitle() -> some View {
        foregroundStyle(SkiffTheme.ink).font(.title3.weight(.semibold)).lineSpacing(4).fixedSize(horizontal: false, vertical: true)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct TaskCardView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let task: WorkspaceTask
    var open: (() -> Void)?
    var compact = false
    private var detail: Bool { open == nil }
    var source: String? = nil
    var activityID: String?
    var highlightedActivityID: String?

    var close: (() -> Void)?
    var fromMessage = false
    @State private var draftStatus: String?
    @State private var cancelVersion: Int?
    @State private var confirmingCancel = false
    @State private var errorText = ""

    private var memberName: String {
        if let botID = task.bot_id, let bot = state.workspace.bots.first(where: { $0.id == botID }) {
            return bot.displayName(chinese: p.chinese)
        }
        return task.bot_name ?? ""
    }

    private var canOpenSource: Bool {
        !(task.bot_id ?? "").isEmpty && !(task.session_id ?? "").isEmpty
    }

    private var inFlight: Bool {
        state.taskActionsInFlight.contains(task.id)
    }

    private func code(_ text: String) -> some View {
        Text(text).font(.system(size: 11, weight: .medium, design: .monospaced))
            .lineLimit(1).layoutPriority(1)
    }

    private var meta: some View {
        HStack(spacing: 6) {
            if !detail { code(task.code).padding(.trailing, 3) }
            if !compact || (task.reviews.isEmpty && task.status != "blocked") {
                if let bot = state.workspace.bots.first(where: { $0.id == task.bot_id }) {
                    MemberAvatar(bot: bot, size: 14)
                }
                Text(memberName).lineLimit(1)
            }
            if !detail && !task.reviews.isEmpty {
                Text(p.text("\(task.reviews.count) 项待确认", "\(task.reviews.count) to review")).foregroundStyle(SkiffTheme.amber).fixedSize()
            }
            if !detail && task.status == "blocked" {
                Text(p.taskStatus(task.status)).foregroundStyle(SkiffTheme.statusAttention).fixedSize()
            }
            Spacer(minLength: 0)
            if !compact && !detail { Text(shortTaskTime(task.updated_at, p)).fixedSize() }
        }.font(.caption).foregroundStyle(SkiffTheme.muted)
    }

    private func openChat() {
        if fromMessage { dismiss() }
        Task { await state.openTask(task) }
    }

    private var statusMenu: some View {
        TaskStatusMenu(status: task.status, choices: TaskFilter.active, select: { draftStatus = $0 })
            .disabled(!task.isActive)
            .accessibilityIdentifier("skiff-task-status")
    }

    @ViewBuilder private var owner: some View {
        let label = HStack(spacing: 6) {
            if let bot = state.workspace.bots.first(where: { $0.id == task.bot_id }) {
                MemberAvatar(bot: bot, size: 18)
            }
            Text(verbatim: memberName).multilineTextAlignment(.leading)
        }
        .font(.subheadline).foregroundStyle(SkiffTheme.muted)
        .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
        if !memberName.isEmpty {
            if canOpenSource {
                Button(action: openChat) { label }.buttonStyle(.plain)
                    .accessibilityHint(p.text("查看对话", "Open chat"))
            } else { label }
        }
    }

    @ViewBuilder private var actions: some View {
        if fromMessage { taskMenu } else { taskMenu.buttonStyle(.plain) }
    }

    private var taskMenu: some View {
        Menu {
            if canOpenSource {
                Button(p.text("查看对话", "Open chat"), systemImage: "bubble.left", action: openChat)
            }
            if task.isActive {
                Button {
                    errorText = ""
                    Task {
                        if let err = await state.completeTask(task.id, version: task.version) { errorText = err }
                    }
                } label: {
                    Label(p.text("标记完成", "Mark complete"), systemImage: "checkmark.circle")
                }
                Button {
                    errorText = ""
                    draftStatus = task.status
                } label: {
                    Label(p.text("编辑标题/摘要", "Edit title / summary"), systemImage: "pencil")
                }
                Button(role: .destructive) {
                    errorText = ""
                    cancelVersion = task.version
                    confirmingCancel = true
                } label: {
                    Label(p.text("取消任务", "Cancel task"), systemImage: "xmark.circle")
                }
            } else {
                Button {
                    errorText = ""
                    Task {
                        if let err = await state.reopenTask(task.id, version: task.version) { errorText = err }
                    }
                } label: {
                    Label(p.text("重新打开", "Reopen"), systemImage: "arrow.counterclockwise")
                }
                .accessibilityIdentifier("skiff-task-reopen-" + task.id)
            }
        } label: {
            if fromMessage {
                Image(systemName: "ellipsis")
            } else {
                Image(systemName: "ellipsis")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(SkiffTheme.muted)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
        }
        .disabled(inFlight)
        .accessibilityLabel(p.text("任务操作", "Task actions") + " · " + task.title)
        .accessibilityIdentifier("skiff-task-menu-" + task.id)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let open {
                HStack(spacing: 0) {
                    Button(action: open) {
                        TaskLine(title: task.title) {
                            TaskStatusIcon(status: task.status)
                        } metadata: { meta }
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel([task.title, task.code, p.taskStatus(task.status), memberName].joined(separator: " · "))
                    .accessibilityIdentifier("skiff-task-" + task.id)
                    actions
                }
            } else {
                if let close {
                    HStack(spacing: 0) {
                        Text(task.code).font(.subheadline.monospaced()).foregroundStyle(SkiffTheme.muted)
                        Spacer()
                        actions
                        TabletBarButton(symbol: "xmark", label: p.text("关闭", "Close"), action: close)
                            .accessibilityIdentifier("skiff-task-close")
                    }
                }
                Text(task.title).taskDetailTitle()
                if fromMessage {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 18) { statusMenu; owner }.fixedSize(horizontal: true, vertical: false)
                        VStack(alignment: .leading, spacing: 0) { statusMenu; owner }
                    }
                    .padding(.bottom, 8)
                } else {
                    HStack(spacing: 12) { statusMenu; meta }
                }
                if task.isPlanned {
                    Button(p.text("开始执行", "Start task")) {
                        Task { errorText = await state.startTask(task.id, version: task.version) ?? "" }
                    }.frame(minHeight: 44).disabled(inFlight)
                    .accessibilityIdentifier("skiff-task-start-" + task.id)
                }
                TaskProgress(task: task, source: source)
                if !task.description.isEmpty { Text(task.description).font(.body).lineSpacing(4) }
                if let done = task.done_means?.trimmingCharacters(in: .whitespacesAndNewlines), !done.isEmpty { Text(p.text("完成标准：", "Done when: ") + done) }
                if !task.summary.isEmpty && task.description != task.summary {
                    Text(task.summary).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                }
                if let note = task.terminalNote {
                    Text((task.status == "done" ? p.text("完成说明：", "Completion note: ") : p.text("取消原因：", "Cancellation reason: ")) + note)
                }
                Divider().padding(.top, 8)
                TaskTimeline(task: task, name: memberName.isEmpty ? p.text("你", "You") : memberName,
                             source: source, activityID: activityID, highlightedActivityID: highlightedActivityID,
                             fromMessage: fromMessage)
            }

            if !errorText.isEmpty {
                Text(errorText)
                    .font(.footnote)
                    .foregroundStyle(SkiffTheme.danger)
                    .padding(.leading, 22)
            }
        }
        .toolbar {
            if detail && close == nil {
                ToolbarItem(placement: .topBarTrailing) { actions }
                if fromMessage {
                    ToolbarItem(placement: .topBarTrailing) { MessageTaskClose() }
                }
            }
        }
        .padding(.vertical, detail ? 4 : 0)
        .frame(maxWidth: .infinity, alignment: .leading)
        .sheet(isPresented: Binding(get: { !fromMessage && draftStatus != nil }, set: { if !$0 { draftStatus = nil } })) {
            TaskEditSheet(task: task, status: draftStatus).presentationDetents([.medium])
        }
        .fullScreenCover(isPresented: Binding(get: { fromMessage && draftStatus != nil }, set: { if !$0 { draftStatus = nil } })) {
            TaskEditSheet(task: task, status: draftStatus)
        }
        .alert(p.text("取消任务？", "Cancel task?"), isPresented: $confirmingCancel) {
            Button(p.text("返回", "Go back"), role: .cancel) {}
            Button(p.text("取消任务", "Cancel task"), role: .destructive) {
                errorText = ""
                Task {
                    if let err = await state.cancelTask(task.id, version: cancelVersion) { errorText = err }
                }
            }
        } message: {
            Text(p.text("任务将移入历史。仍在设备上运行的执行任务不会停止。",
                        "The task will move to history. Existing device runs will not stop."))
        }
    }
}

private struct TaskStatusMenu: View {
    @Environment(\.isEnabled) private var enabled
    @EnvironmentObject private var p: Preferences
    let status: String
    let choices: [TaskFilter]
    let select: (String) -> Void
    var body: some View {
        Menu {
            ForEach(choices) { choice in
                Button { select(choice.rawValue) } label: {
                    TaskChoice(filter: choice)
                }
            }
        } label: {
            HStack {
                TaskStatusIcon(status: status, size: 15)
                Text(p.taskStatus(status))
                if enabled { Image(systemName: "chevron.down").font(.caption2) }
            }.font(.subheadline).foregroundStyle(SkiffTheme.muted).frame(minHeight: 44)
        }
    }
}

private struct TaskChoice: View {
    @Environment(\.colorScheme) private var scheme
    @EnvironmentObject private var p: Preferences
    let filter: TaskFilter

    var body: some View {
        Label { Text(filter.label(p)) } icon: {
            filter == .doing ? runningTaskImage(14, scheme: scheme) : Image(systemName: filter.symbol)
        }
    }
}

extension TaskFilter {
    var symbol: String {
        switch self {
        case .open: "line.3.horizontal.decrease"
        case .needsYou: "exclamationmark.circle.fill"
        case .doing: "circle.righthalf.filled"
        case .todo: "circle"
        case .planned: "circle.dashed"
        case .done: "checkmark.circle.fill"
        case .canceled: "xmark.circle"
        }
    }
}

struct NewTaskView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State private var status = "planned"
    @State private var requestID = UUID().uuidString
    @State private var title = ""
    @State private var description = ""
    @State private var saving = false
    @State private var errorText: String?

    private var canSave: Bool {
        !saving && !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
            title.unicodeScalars.count <= 120 && description.unicodeScalars.count <= 8000
    }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    HStack {
                        TaskStatusMenu(status: status, choices: [.planned, .todo, .doing]) { status = $0 }
                        Spacer()
                    }
                    SkiffTextField(placeholder: p.text("任务标题", "Task title"), text: $title)
                        .accessibilityIdentifier("skiff-new-plan-title")
                    SkiffTextField(placeholder: p.text("说明（可选）", "Description (optional)"),
                                   text: $description, axis: .vertical, lineLimit: 2...5)
                    if let errorText {
                        Text(errorText).font(.system(size: 12.5)).foregroundStyle(SkiffTheme.danger)
                    }
                }
                .disabled(saving)
                .padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .navigationTitle(p.text("新建任务", "New task"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }
                    .disabled(saving)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("新建", "Create")), busy: saving) {
                    guard canSave else { return }
                    saving = true
                    Task {
                        errorText = await state.createTask(title: title, description: description, status: status, requestID: requestID)
                        saving = false
                        if errorText == nil { dismiss() }
                    }
                }
                .disabled(!canSave)
                .accessibilityIdentifier("skiff-new-plan-save")
            }
        }
        .onChange(of: [title, description, status]) { requestID = UUID().uuidString }
        .skiffSheetNavigation()
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(saving)
    }
}

extension TaskFilter {
    func rows(active: [WorkspaceTask], fetched: [WorkspaceTask], query: String) -> [WorkspaceTask] {
        let source: [WorkspaceTask]
        if isHistory {
            let openIDs = Set(active.map(\.id))
            source = fetched.filter { !openIDs.contains($0.id) }
        } else {
            source = active
        }
        let matches = source.filter { includes($0) && $0.matches(query) }
        return self == .planned ? matches.planQueue : matches
    }
}

struct TaskListState {
    var filter: TaskFilter = .open
    var query = ""
    var selection: WorkspaceTask?
    var scheduled = false
    var scheduleID: String?
    var scheduleQuery = ""
    var scheduleFilter = ScheduleFilter.all
}

struct TaskListView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @State private var creating = false
    @Binding var list: TaskListState
    var sidebarWidth: CGFloat?
    @State private var remote: [WorkspaceTask]?
    @State private var completed: Fetch?
    @FocusState private var focused: Bool

    private struct Fetch: Equatable {
        let owner: String?
        let filter: TaskFilter?
        let revision: Int
    }

    private var filter: TaskFilter { list.filter }
    private var unavailable: Bool {
        state.isHydratingWorkspace || (state.workspace.tasks.isEmpty && state.networkAvailable == false && !state.preview)
    }
    private var fetch: Fetch? {
        guard !unavailable, filter.isHistory || (filter == .open && state.workspace.tasks.isEmpty) else { return nil }
        return Fetch(owner: state.workspace.account?.user_id, filter: filter.isHistory ? filter : nil,
                     revision: state.taskRevision)
    }

    private func taskList(_ rows: [WorkspaceTask], fetched: [WorkspaceTask]?, request: Fetch?) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            if unavailable {
                WorkspaceUnavailable()
            } else if request != nil && fetched == nil {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if rows.isEmpty {
                let searching = !list.query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                if filter == .open && !searching {
                    RiverEmptyState(scene: .summit, title: fetched?.isEmpty == true ? p.text("暂无任务", "No tasks yet")
                                    : p.text("暂无未完成的任务", "No open tasks"), focused: focused)
                } else {
                    RiverEmptyState(scene: .drift, title: searching ? p.text("没有找到相关任务", "No matching tasks")
                                    : p.text("没有符合条件的任务", "No tasks match this filter"),
                                    focused: focused, actionTitle: searching ? p.text("清除搜索", "Clear search")
                                    : p.text("清除筛选", "Clear filter")) {
                        if searching { list.query = "" }
                        else { list.filter = .open }
                    }
                }
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(filter == .open ? TaskFilter.active : [filter]) { group in
                            let items = rows.filter(group.includes)
                            if !items.isEmpty {
                                if rows.count > 1 && filter == .open {
                                    HStack(spacing: 7) {
                                        Text(group.label(p)).font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.inkMuted)
                                        Text(items.count.formatted()).font(.caption.monospacedDigit()).foregroundStyle(SkiffTheme.muted)
                                    }.padding(.leading, 10).padding(.top, 10).padding(.bottom, 2)
                                }
                                // Each section owns its lazy rows so moved tasks cannot reuse a stale status.
                                LazyVStack(spacing: 0) {
                                    ForEach(items) { task in
                                        let selected = sidebarWidth != nil && list.selection?.id == task.id
                                        TaskCardView(task: task, open: { focused = false; list.selection = task }, compact: sidebarWidth != nil)
                                            .taskRow(selected: selected, divider: task.id != items.last?.id)
                                    }
                                }
                            }
                        }
                    }
                    .padding(.horizontal, 6)
                    .padding(.bottom, 14)
                }
                .scrollDismissesKeyboard(.interactively)
            }
        }
        .recoveringRead(id: request) {
            guard let request else { return true }
            let rows = try await state.loadTaskList(request.filter)
            guard !Task.isCancelled, request == fetch else { return true }
            remote = rows
            completed = request
            return true
        }
    }

    private var filterMenu: some View {
        let scheduled = list.scheduled
        let label = scheduled ? list.scheduleFilter.label(p) : filter.label(p)
        let active = scheduled ? list.scheduleFilter != .all : filter != .open
        return Menu {
            if scheduled {
                ForEach(ScheduleFilter.allCases, id: \.self) { choice in
                    Button(choice.label(p)) { list.scheduleFilter = choice }
                }
            } else {
                ForEach(TaskFilter.allCases) { choice in
                    Button { list.filter = choice } label: { TaskChoice(filter: choice) }
                }
            }
        } label: {
            HStack(spacing: 4) {
                if active { Text(label).font(.caption.weight(.medium)).lineLimit(1) }
                Image(systemName: "slider.horizontal.3").font(.system(size: 15))
            }
            .foregroundStyle(active ? SkiffTheme.ink : SkiffTheme.muted)
            .padding(.horizontal, active ? 8 : 0)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
        }
        .layoutPriority(1)
        .accessibilityLabel(p.text("筛选", "Filter") + " · " + label)
        .accessibilityIdentifier(scheduled ? "skiff-schedule-filter" : "skiff-task-filter")
    }

    private var tabs: some View {
        HStack(spacing: 7) {
            ForEach([false, true], id: \.self) { scheduled in
                let current = scheduled == list.scheduled
                Button {
                    focused = false
                    list.scheduled = scheduled
                } label: {
                    Text(scheduled ? p.text("定时", "Schedules") : Area.tasks.label(p))
                        .font(.system(size: sidebarWidth == nil ? 17 : 15, weight: current ? .semibold : .regular))
                        .foregroundStyle(current ? SkiffTheme.ink : SkiffTheme.muted)
                        .lineLimit(1).minimumScaleFactor(0.8)
                        .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier(scheduled ? "skiff-task-schedules" : "skiff-task-ordinary")
                .accessibilityAddTraits(current ? .isSelected : [])
            }
        }
    }

    @ViewBuilder private var trailing: some View {
        if list.scheduled {
            let count = "\(state.workspace.activeScheduleCount) / \(state.workspace.scheduleLimits.max_active)"
            Text(count).font(.caption.monospacedDigit()).foregroundStyle(SkiffTheme.muted)
                .fixedSize().padding(.trailing, 8)
                .accessibilityLabel(p.text("活跃定时任务", "Active scheduled tasks"))
                .accessibilityValue(count)
                .accessibilityIdentifier("skiff-schedule-count")
        } else {
            Button(p.text("新建任务", "New task"), systemImage: "plus") { creating = true }
                .labelStyle(.iconOnly).frame(minWidth: 44, minHeight: 44)
                .accessibilityIdentifier("skiff-new-task")
        }
    }

    private var schedule: ScheduledTask? {
        state.workspace.schedules.first { $0.id == list.scheduleID }
    }

    @ViewBuilder private var detail: some View {
        if list.scheduled, let schedule {
            ScheduleDetail(task: schedule, close: sidebarWidth == nil ? nil : { list.scheduleID = nil })
                .id(schedule.id)
        } else if !list.scheduled, let selection = list.selection {
            TaskDetail(initial: selection, close: sidebarWidth == nil ? nil : { list.selection = nil })
                .id(selection.id)
        }
    }

    private var selected: Bool { list.scheduled ? schedule != nil : list.selection != nil }

    var body: some View {
        let request = fetch
        let fetched = request != nil && completed?.owner == request?.owner && completed?.filter == request?.filter ? remote : nil
        let rows = filter.rows(active: state.workspace.tasks, fetched: fetched ?? [], query: list.query)
        let content = VStack(spacing: 0) {
            WorkspaceSearchField(placeholder: list.scheduled ? p.text("搜索定时任务", "Search schedules") : p.text("搜索编号或标题", "Search code or title"),
                                 query: list.scheduled ? $list.scheduleQuery : $list.query, focused: $focused,
                                 identifier: list.scheduled ? "skiff-schedule-query" : "skiff-task-query") { filterMenu }
            ZStack(alignment: .top) {
                taskList(rows, fetched: fetched, request: request)
                    .opacity(list.scheduled ? 0 : 1)
                    .allowsHitTesting(!list.scheduled).accessibilityHidden(list.scheduled)
                ScheduleRows(list: $list, focused: $focused, split: sidebarWidth != nil)
                    .opacity(list.scheduled ? 1 : 0)
                    .allowsHitTesting(list.scheduled).accessibilityHidden(!list.scheduled)
            }
        }
        Group {
            if let sidebarWidth {
                HStack(spacing: 0) {
                    VStack(alignment: .leading, spacing: 0) {
                        TabletSidebarHeader { tabs } trailing: { trailing }
                        content
                    }
                    .modifier(TabletListPanel(width: sidebarWidth))
                    Group {
                        if selected {
                            detail
                        } else {
                            let empty = list.scheduled ? state.workspace.schedules.isEmpty : rows.isEmpty
                            RiverEmptyState(scene: .lookout, title: empty
                                            ? p.text("未选择任务", "No task selected") : p.text("选择一个任务", "Select a task"))
                        }
                    }.frame(maxWidth: .infinity, maxHeight: .infinity)
                }
                .toolbar(.hidden, for: .navigationBar)
            } else {
                content
                    .navigationTitle(Area.tasks.label(p))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar {
                        ToolbarItem(placement: .principal) { tabs }
                        ToolbarItem(placement: .topBarTrailing) { trailing }
                    }
                    .navigationDestination(isPresented: Binding(get: { selected }, set: { presented in
                        if !presented {
                            if list.scheduled { list.scheduleID = nil }
                            else { list.selection = nil }
                        }
                    })) { detail }
            }
        }
        .onChange(of: schedule?.id) { _, id in if id == nil { list.scheduleID = nil } }
        .sheet(isPresented: $creating) { NewTaskView() }
    }
}

enum AvatarVariant: Equatable { case transparent, circle, chatHeader(CGFloat) }

struct MemberAvatar: View {
    @EnvironmentObject private var state: AppState
    let bot: Bot
    var size: CGFloat = 42
    var variant: AvatarVariant = .transparent
    var body: some View {
        BotAvatar(avatarID: bot.avatar, filename: bot.avatar_filename, size: size, variant: variant, ella: bot.protected,
                  offline: state.paiPresence(bot)?.offline == true)
    }
}

struct RowInfo: View {
    var title: String
    var subtitle = ""
    var symbol: String
    var trailing = ""
    var color: Color = SkiffTheme.muted
    var selected: Bool = false

    var body: some View {
        HStack(spacing: 11) {
            Image(systemName: symbol)
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(selected ? SkiffTheme.ink : color)
                .frame(width: 30, height: 30)
                .linearPanel(selected ? SkiffTheme.canvas : SkiffTheme.card, radius: 7)
            VStack(alignment: .leading, spacing: 3) {
                Text(title)
                    .font(.body.weight(selected ? .semibold : .medium))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                if !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.footnote)
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(2)
                }
            }
            Spacer(minLength: 0)
            if !trailing.isEmpty {
                Text(trailing)
                    .font(.footnote)
                    .foregroundStyle(color)
                    .monospacedDigit()
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 9)
        .frame(minHeight: 44)
        .background(selected ? SkiffTheme.tabletListSelection : Color.clear,
                    in: RoundedRectangle(cornerRadius: 7, style: .continuous))
        .contentShape(Rectangle())
    }
}

struct BotAvatar: View {
    var avatarID: String?
    var filename: String?
    var size: CGFloat = 42
    var variant: AvatarVariant = .transparent
    var ella = false
    var offline = false
    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let photo = JellyPhoto.image(avatarID, ella: ella)
        let id = SoftAvatarCatalog.shared.normalize(avatarID, ella: ella, filename: filename)
        let scale: CGFloat = switch variant {
        case .transparent: SoftAvatarCatalog.shared.transparentScale(photo == nil ? id : avatarID)
        case .circle: 0.86
        case .chatHeader(let scale): scale
        }
        Group {
            if let image = photo ?? SoftAvatarCatalog.shared.image(id, highResolution: size * displayScale > 256) {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                // Only a missing/corrupt app bundle can reach this placeholder.
                Image(systemName: "person.crop.circle").resizable().scaledToFit()
                    .foregroundStyle(SkiffTheme.muted)
            }
        }
        .frame(width: size, height: size)
        .grayscale(offline ? 1 : 0)
        .scaleEffect(scale)
        .background(variant == .circle ? SkiffTheme.paiAvatar : .clear, in: Circle())
        .accessibilityHidden(true)
    }
}

struct SidebarSessionLabel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var conversation: Conversation
    var status: SessionRingState
    var selected = false

    var body: some View {
        HStack(spacing: SidebarGeometry.gap) {
            Text("#").font(.body.weight(selected ? .semibold : .regular))
                .foregroundStyle(selected ? SkiffTheme.ink : SkiffTheme.weak)
                .frame(width: SidebarGeometry.avatarSize).accessibilityHidden(true)
            Text(conversation.displayTitle(chinese: p.chinese))
                .font(.callout.weight(selected ? .semibold : conversation.unread ? .medium : .regular))
                .foregroundStyle(selected ? SkiffTheme.ink : SkiffTheme.inkMuted)
                .lineLimit(1)
                .truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
            if status == .completedRead && state.hasTextDraft(conversation) {
                Text(p.text("[草稿]", "[Draft]")).font(.caption2.weight(.medium))
                    .foregroundStyle(SkiffTheme.draftPrefix)
                    .dynamicTypeSize(...DynamicTypeSize.xxxLarge).fixedSize()
            } else {
                SidebarSessionStatusMark(status: status, unread: conversation.unread).fixedSize()
            }
        }
        .padding(.horizontal, 8)
        .frame(minHeight: 44)
        .contentShape(Rectangle())
    }
}

struct SessionLabel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var conversation: Conversation
    var selected = false
    var body: some View {
        let status = SidebarSessionStatus.resolve(conversation, collaborations: state.workspace.collaborations)
        HStack(spacing: 6) {
            if status != .completedRead {
                SidebarSessionStatusMark(status: status, unread: conversation.unread).fixedSize()
            }
            Text(conversation.displayTitle(chinese: p.chinese))
                .font(.callout.weight(conversation.unread || selected ? .semibold : .medium))
                .foregroundStyle(SkiffTheme.ink)
                .lineLimit(1)
                .truncationMode(.tail)
        }
    }
}

struct WorkspaceDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let area: Area
    let id: String
    var requestedSession: String?
    var startNewSession = false
    var showsBackButton = true

    var body: some View {
        Group {
            switch area {
            case .bots:
                if let bot = state.workspace.bots.first(where: { $0.id == id }) {
                    if state.hosts?.baseline?.bots[id]?.needsSetup == true {
                        PaiSetupStatus(bot: bot)
                    } else {
                        BotChat(bot: bot, requestedSession: requestedSession, startNewSession: startNewSession,
                                showsConversationToolbar: true, showsBackButton: showsBackButton)
                    }
                } else { unavailable }
            case .skills:
                if let skill = state.workspace.skills.first(where: { $0.id == id }) {
                    SkillDetailView(skill: skill, content: state.workspace.skillContent[id] ?? "",
                                    showsBackButton: showsBackButton).id(skill.id)
                } else { unavailable }
            case .nodes:
                if let node = state.deviceWorkspace.nodes.first(where: { $0.id == id }) {
                    NodeDetail(node: node, showsBackButton: showsBackButton)
                } else { unavailable }
            case .tasks, .me, .notifications, .schedules, .mcp: unavailable
            }
        }
        .onChange(of: state.workspace.skills.map(\.id)) { _, ids in
            if area == .skills && !ids.contains(id) { dismiss() }
        }
    }
    private var unavailable: some View {
        VStack(spacing: 0) {
            SkiffEmptyState(title: p.text("该记录已不存在", "This record is no longer available"), symbol: area.emptyStateSymbol)
        }
        .navigationTitle(area.label(p))
        .navigationBarTitleDisplayMode(.inline)
        .background(SkiffTheme.canvas.ignoresSafeArea())
    }
}
