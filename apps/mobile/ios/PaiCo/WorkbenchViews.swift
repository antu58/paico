import SwiftUI

struct Destination: Hashable {
    var id: String
    var conversation: String?
    var startNewSession = false

    func initialSession(in sessions: [Conversation]) -> String? {
        if startNewSession { return nil }
        return conversation ?? Conversation.defaultConversation(sessions)?.id
    }

    @MainActor func creatingSessionIfNeeded(in state: AppState) async -> Self? {
        resolvingDraft(in: state)
    }
    @MainActor func resolvingDraft(in state: AppState) -> Self? {
        guard startNewSession else {
            return Destination(id: id, conversation: conversation ?? state.initialChat(for: id))
        }
        guard let id = state.newChat(self.id) else { return nil }
        return Destination(id: self.id, conversation: id)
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
    private(set) var entries: [SessionTab] = []
    private(set) var active: SessionTab?
    private(set) var lastBotID: String?
    private(set) var temporary: SessionTab?

    mutating func select(botID: String, visible: [SessionTab], activeDraft: SessionTab? = nil) {
        if lastBotID != botID { active = nil; temporary = nil }
        lastBotID = botID
        let draft = activeDraft ?? temporary
        temporary = draft == active && draft?.botID == botID && !visible.contains(where: { $0 == draft }) ? draft : nil
        if let active, !visible.contains(active), temporary != active {
            let index = entries.firstIndex(of: active) ?? 0
            self.active = entries.dropFirst(index + 1).first(where: visible.contains)
                ?? entries.prefix(index).reversed().first(where: visible.contains)
                ?? visible.first
        }
        entries = visible.filter { $0.botID == botID }
        if let temporary { entries.append(temporary) }
    }

    mutating func open(_ tab: SessionTab, temporary isTemporary: Bool = false) {
        if lastBotID != tab.botID { select(botID: tab.botID, visible: []) }
        if let temporary, temporary != tab { entries.removeAll { $0 == temporary } }
        temporary = isTemporary && (temporary == tab || !entries.contains(tab)) ? tab : nil
        if !entries.contains(tab) { entries.append(tab) }
        active = tab
        lastBotID = tab.botID
    }

    mutating func close(_ tab: SessionTab) {
        if temporary == tab { temporary = nil }
        retain(Set(entries.filter { $0 != tab }))
    }

    @MainActor @discardableResult
    mutating func close(_ tab: SessionTab, in state: AppState, confirmed: Bool = false) -> Bool {
        guard entries.contains(tab) else { return false }
        if state.newChatDraft(for: tab.sessionID) != nil { state.discardNewChat(tab.sessionID) }
        else if !state.collapseConversation(tab.sessionID, confirmed: confirmed) { return false }
        close(tab)
        return true
    }

    mutating func retain(_ valid: Set<SessionTab>) {
        guard let botID = lastBotID else { return }
        if let temporary, !valid.contains(temporary) { self.temporary = nil }
        select(botID: botID, visible: entries.filter { valid.contains($0) && $0 != temporary })
    }

    static func showsTabBar(size: UserInterfaceSizeClass?) -> Bool { size == .regular }
}

// A pending decision stays visible while background work continues.
enum SessionRingState: Equatable {
    case running, needsYou, completedUnread, completedRead

    init(status: String, needsYou: Bool, unread: Bool) {
        if needsYou { self = .needsYou }
        else if status == "running" { self = .running }
        else { self = unread ? .completedUnread : .completedRead }
    }
    func showsInTab(active: Bool, sidebarRingVisible: Bool) -> Bool {
        self == .needsYou || (self == .running && !(active && sidebarRingVisible))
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

// The sidebar uses compact marks; history and session tabs keep their shared rings.
enum SidebarSessionStatus {
    static func resolve(_ conversation: Conversation, collaborations: [BotCollaboration]) -> SessionRingState {
        let related = collaborations.filter { $0.affectsSession(conversation.id) }
        if conversation.needs_you {
            return .needsYou
        }
        if conversation.foregroundBusy || conversation.status == "running" || conversation.executingWorkers || related.contains(where: \.executing) {
            return .running
        }
        // The authoritative unread fields include collaboration receipts.
        return conversation.unread ? .completedUnread : .completedRead
    }

}

struct SidebarSessionStatusMark: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    let status: SessionRingState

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
                ZStack {
                    Circle().fill(SkiffTheme.statusAttention.opacity(0.22)).frame(width: 14, height: 14)
                    Circle().fill(SkiffTheme.statusAttention).frame(width: 8, height: 8)
                }
            case .completedUnread:
                Circle().fill(SkiffTheme.statusComplete).frame(width: 8, height: 8)
            case .completedRead:
                Color.clear
            }
        }
        .accessibilityHidden(true)
    }

    private var runningRing: some View {
        let width: CGFloat = 1.8
        let size: CGFloat = 13
        return Circle().inset(by: width / 2).trim(from: 0, to: 0.75)
            .stroke(SkiffTheme.statusRunning, style: StrokeStyle(lineWidth: width, lineCap: .round))
            .frame(width: size, height: size)
    }
}

// Keep the trailing column exactly as wide as the pen and header add action.
private enum SidebarGeometry {
    static let controlWidth: CGFloat = 44
    static let gap: CGFloat = 7
    static let avatarSize: CGFloat = 20
}

enum NewRecord: String, Identifiable {
    case member, project, group, skill
    var id: String { rawValue }
}

struct WorkspaceList: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let area: Area
    var selected: String?
    var selectedSession: String?
    var select: ((String, String?) -> Void)?
    var chooseArea: ((Area) -> Void)?
    @Binding var botPath: [Destination]
    @State private var newRecord: NewRecord?
    @State private var localSearch = ""
    @State private var showsSearchBar = false
    var externalSearch: Binding<String>?
    var isRoot = true
    var embeddedSidebar = false
    var tabletRoot = false

    private var searchBinding: Binding<String> { externalSearch ?? $localSearch }
    private var search: String { area == .nodes ? "" : searchBinding.wrappedValue }
    private var w: Workspace { state.workspace }

    init(area: Area, selected: String? = nil, selectedSession: String? = nil,
         select: ((String, String?) -> Void)? = nil, chooseArea: ((Area) -> Void)? = nil,
         botPath: Binding<[Destination]> = .constant([]), isRoot: Bool = true,
         embeddedSidebar: Bool = false, tabletRoot: Bool = false, externalSearch: Binding<String>? = nil) {
        self.area = area
        self.selected = selected; self.selectedSession = selectedSession; self.select = select; self.chooseArea = chooseArea
        self.isRoot = isRoot
        self.embeddedSidebar = embeddedSidebar; self.tabletRoot = tabletRoot
        self.externalSearch = externalSearch
        _botPath = botPath
    }

    var body: some View {
        VStack(spacing: 0) {
            if !embeddedSidebar {
                if area != .nodes && showsSearchBar {
                    SkiffSearchField(placeholder: area == .bots ? p.text("筛选派派", "Filter Pais") : p.text("搜索", "Search"),
                                     text: searchBinding,
                                     clearLabel: p.text("清除搜索", "Clear search"))
                        .padding(.horizontal, 14)
                        .padding(.vertical, 8)
                        .background(SkiffTheme.canvas)
                    SkiffHairlineDivider()
                }
            }

            listContent
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background((embeddedSidebar ? SkiffTheme.sidebar : area == .nodes ? ProfileStyle.canvas : SkiffTheme.canvas).ignoresSafeArea())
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
        }
        .sheet(item: $newRecord) { type in
            switch type {
            case .member: MemberCreateView { newRecord = nil }
            case .project: ProjectBootstrapEditor(onSaved: { newRecord = nil })
            case .group: GroupBootstrapEditor(onSaved: { newRecord = nil })
            case .skill: AddSkillSheet(onClose: { newRecord = nil })
            }
        }
    }

    @ToolbarContentBuilder private var workspaceActions: some ToolbarContent {
        if area == .projects || area == .skills {
            ToolbarItem(placement: .topBarTrailing) {
                Button(area == .projects ? p.text("筛选", "Filter") : p.text("搜索", "Search"),
                       systemImage: area == .projects ? "line.3.horizontal.decrease" : "magnifyingglass") {
                    withAnimation(.easeInOut(duration: 0.16)) {
                        showsSearchBar.toggle()
                        if !showsSearchBar { searchBinding.wrappedValue = "" }
                    }
                }
            }
        }
        if area == .projects {
            ToolbarItem(placement: .topBarTrailing) {
                Menu(p.text("新建", "Create"), systemImage: "plus") {
                    Button(p.text("新建项目", "New project"), systemImage: "folder.badge.plus") { newRecord = .project }
                    Button(p.text("新建项目组", "New group"), systemImage: "rectangle.3.group") { newRecord = .group }
                }
                .disabled(state.busy)
            }
        }
        if isRoot && select == nil && !tabletRoot {
            ToolbarItem(placement: .topBarTrailing) { NotificationBell() }
        }
        if area == .bots {
            ToolbarItem(placement: .topBarTrailing) { add(.member, title: p.text("新建派派", "New Pai")) }
        }
        if area == .skills {
            ToolbarItem(placement: .topBarTrailing) { add(.skill, title: p.text("添加技能", "Add skill")) }
        }
    }

    @ViewBuilder private var listContent: some View {
        if area == .projects {
            projectGrid
        } else if area == .skills && w.skills.isEmpty {
            if select != nil {
                SkiffEmptyState(title: p.text("暂无技能", "No skills"), symbol: "sparkles")
            } else if state.recommendedSkillsLoaded && state.recommendedSkills.isEmpty {
                SkiffEmptyState(title: p.text("暂无技能", "No skills"),
                                subtitle: p.text("暂无推荐技能", "No recommendations"),
                                symbol: "sparkles")
                    .task { await state.loadRecommendedSkills() }
                    .refreshable { await state.loadRecommendedSkills() }
            } else {
                VStack(spacing: 0) {
                    LibraryEmptyState(title: p.text("暂无技能", "No skills"), symbol: "sparkles")
                        .padding(.vertical, 24)
                        .frame(maxWidth: .infinity)
                    SkiffHairlineDivider()
                    RecommendedSkillsHome(query: search)
                }
            }
        } else if area == .nodes && w.physicalNodes.isEmpty {
            if embeddedSidebar { Color.clear } else { PhysicalDevicesEmptyState() }
        } else if area == .bots && state.isHydratingWorkspace {
            if state.busy || state.loading {
                chatSkeleton
            } else {
                ContentUnavailableView {
                    Label(p.text("无法加载对话", "Couldn't load chats"), systemImage: "wifi.exclamationmark")
                } actions: {
                    Button(p.text("重试", "Retry")) { Task { await state.refresh() } }
                }
            }
        } else if area == .bots && w.orderedMembers.isEmpty {
            SkiffEmptyState(title: p.text("暂无派派", "No Pais"), symbol: "person.crop.circle")
        } else if !search.isEmpty && !hasSearchResults {
            SkiffEmptyState(title: p.text("未找到匹配内容", "No matching results"),
                            subtitle: search,
                            symbol: "magnifyingglass")
        } else {
            let rows = ScrollView {
                LazyVStack(alignment: .leading, spacing: area == .bots ? 12 : area == .nodes && !embeddedSidebar ? 10 : 2) {
                    switch area {
                    case .bots:
                        ForEach(w.orderedMembers.filter { includes($0.displayName(chinese: p.chinese) + " " + ($0.summary ?? "")) }) { bot in
                            memberSection(bot)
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
                    case .tasks, .projects, .me, .search, .schedules: EmptyView()
                    }
                }
                .padding(.leading, area == .bots ? (embeddedSidebar ? 14 : 16) : (embeddedSidebar ? 8 : 12))
                .padding(.trailing, embeddedSidebar ? 8 : (area == .bots ? 16 : 12))
                .padding(.vertical, 8)
            }
            if area == .nodes { rows } else { rows.refreshable { await state.refresh() } }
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
        let short = state.conversationRows(for: bot.id, sidebar: true)
        let deleting = state.deletingBotIDs.contains(bot.id)
        let destination = Destination(id: bot.id, conversation: nil, startNewSession: true)
        let name = bot.displayName(chinese: p.chinese)
        let heading = HStack(spacing: SidebarGeometry.gap) {
            MemberAvatar(bot: bot, size: SidebarGeometry.avatarSize)
            Text(name)
                .font(.system(size: 13, weight: .regular))
                .foregroundStyle(SkiffTheme.paiHeading)
                .lineLimit(1)
            Spacer(minLength: 0)
        }
        .frame(minHeight: SidebarGeometry.controlWidth)
        .contentShape(Rectangle())

        return VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 0) {
                if short.isEmpty {
                    Button { open(destination) } label: { heading }
                        .buttonStyle(.plain)
                        .accessibilityValue(p.text("新建会话", "New conversation"))
                        .accessibilityIdentifier("skiff-member-row-" + bot.id)
                        .disabled(deleting)
                } else {
                    heading
                        .accessibilityElement(children: .combine)
                        .accessibilityAddTraits(.isHeader)
                        .accessibilityIdentifier("skiff-member-row-" + bot.id)
                }

                Button { open(destination) } label: {
                    Group {
                        if deleting {
                            ProgressView().controlSize(.small)
                        } else {
                            Image(systemName: "square.and.pencil")
                                .font(.system(size: 15, weight: .medium))
                                .foregroundStyle(SkiffTheme.muted)
                        }
                    }
                    .frame(width: SidebarGeometry.controlWidth, height: SidebarGeometry.controlWidth)
                    .contentShape(Rectangle())
                    .hoverEffect(.highlight)
                }
                .buttonStyle(.plain)
                .disabled(deleting)
                .accessibilityLabel(p.text("与" + name + "新建会话", "New conversation with " + name))
                .accessibilityIdentifier("skiff-compose-" + bot.id)
            }

            ForEach(short) { c in
                let isSelected = selectedSession == c.id
                let status = SidebarSessionStatus.resolve(c, collaborations: w.collaborations)
                target(bot.id, conversation: c.id) {
                    SidebarSessionLabel(conversation: c, status: status, selected: isSelected)
                        .background(isSelected ? SkiffTheme.selectionBg : Color.clear,
                                    in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityValue(status.accessibilityLabel(p))
                .accessibilityAddTraits(isSelected ? .isSelected : [])
                .accessibilityIdentifier("skiff-sidebar-session-" + c.id)
                .disabled(deleting)
            }
        }
    }

    private func open(_ destination: Destination) {
        if let concrete = destination.resolvingDraft(in: state) {
            if destination.startNewSession, let id = concrete.conversation { state.requestDraftFocus(id) }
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
            newRecord = type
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
        } else {
            NavigationLink(value: Destination(id: id, conversation: conversation)) { label() }
        }
    }

    @ViewBuilder private var projectGrid: some View {
        let cards = ProjectCardData.mixed(w).filter { includes($0.name + " " + $0.code + " " + $0.description) }
        if cards.isEmpty {
            SkiffEmptyState(title: search.isEmpty ? p.text("暂无项目", "No projects") : p.text("未找到匹配项目", "No matching projects"),
                            subtitle: search.isEmpty ? nil : search,
                            symbol: search.isEmpty ? "folder" : "magnifyingglass")
        } else {
            GeometryReader { bounds in
                let gap: CGFloat = tabletRoot ? 16 : 12
                let count = UIDevice.current.userInterfaceIdiom == .phone ? 1 : ProjectCardData.columns(width: bounds.size.width)
                ScrollView {
                    LazyVStack(spacing: gap) {
                        ForEach(cards.filter(\.group)) { card in projectLink(card) }
                        LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: gap), count: count), spacing: gap) {
                            ForEach(cards.filter { !$0.group }) { card in projectLink(card) }
                        }
                    }
                    .padding(tabletRoot ? 24 : 16)
                }
                .refreshable { await state.refresh() }
            }
        }
    }

    private func projectLink(_ card: ProjectCardData) -> some View {
        target(card.id) {
            ProjectOverview(card: card, workspace: w)
                .padding(.horizontal, 14)
                .padding(.vertical, card.group ? 10 : 14)
                .linearPanel(SkiffTheme.sidebar, radius: 12)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-project-" + card.id)
    }
}

private struct ProjectOverview: View {
    @EnvironmentObject private var p: Preferences
    let card: ProjectCardData
    let workspace: Workspace

    private var code: some View {
        Text(card.code)
            .font(.system(size: 11.5, weight: .medium, design: .monospaced))
            .foregroundStyle(SkiffTheme.inkMuted)
            .padding(.horizontal, 8).frame(height: 22)
            .background(SkiffTheme.muted.opacity(0.10), in: Capsule())
    }

    private var members: some View {
        let bots = workspace.bots.filter { card.botIDs.contains($0.id) }
        return HStack(spacing: -1) {
            ForEach(bots.prefix(4)) { bot in MemberAvatar(bot: bot, size: 26) }
            if bots.count > 4 { Text("+\(bots.count - 4)").padding(.leading, 5) }
        }
    }

    private var title: some View {
        Text(card.name).font(.system(size: 16, weight: .semibold)).foregroundStyle(SkiffTheme.ink)
    }

    var body: some View {
        Group {
            if let project = card.project {
                VStack(alignment: .leading, spacing: 9) {
                    HStack {
                        code
                        Spacer()
                        Text(String(card.created.prefix(10))).monospacedDigit()
                    }
                    VStack(alignment: .leading, spacing: 4) {
                        title
                        Text(card.description).font(.system(size: 13)).frame(minHeight: 18)
                    }
                    summary(project).frame(height: 22)
                    HStack {
                        members
                        Spacer(minLength: 4)
                        let n = project.archived_task_count ?? workspace.projectTaskHistory[project.id]?.count ?? 0
                        Text(n > 0 ? p.text("历史 \(n)", "\(n) archived") : p.text("详情", "Details"))
                        Image(systemName: "chevron.right").font(.caption2)
                    }
                    .frame(height: 26)
                }
            } else {
                HStack(spacing: 10) {
                    code
                    title
                    Spacer(minLength: 0)
                    let n = card.projectCount
                    Text(p.text("\(n) 个项目", n == 1 ? "1 project" : "\(n) projects")).fixedSize()
                    Image(systemName: "chevron.right")
                }
                .frame(minHeight: 30)
            }
        }
        .font(.system(size: 12))
        .foregroundStyle(SkiffTheme.muted)
        .lineLimit(1)
    }

    private func summary(_ project: Project) -> some View {
        let tasks = workspace.activeTasks(for: project)
        let statuses = workspace.hasStructuredTasks(for: project) ? tasks.map(\.status) : (project.active_tasks ?? []).map(\.status)
        let counts = statuses.reduce(into: [String:Int]()) { $0[$1, default: 0] += 1 }
        let activityCount = tasks.reduce(0) { $0 + $1.activities.count }
        var badges: [(String, Color)] = []
        if statuses.isEmpty { badges.append((p.text("无进行中任务", "No active tasks"), SkiffTheme.muted)) }
        for status in ["blocked", "needs-you", "waiting_user", "doing", "running", "todo", "queued", "planned"] {
            guard let count = counts[status] else { continue }
            let legacy = ["waiting_user", "running", "queued"].contains(status)
            let label = legacy ? p.activityStatus(status) : p.taskStatus(status)
            let color = status == "blocked" ? SkiffTheme.danger :
                (["needs-you", "waiting_user"].contains(status) ? SkiffTheme.amber : SkiffTheme.inkMuted)
            badges.append(("\(count) \(label)", color))
        }
        if activityCount > 0 {
            badges.append((p.text("\(activityCount) 条动态", activityCount == 1 ? "1 activity" : "\(activityCount) activities"), SkiffTheme.muted))
        }
        return ViewThatFits(in: .horizontal) {
            ForEach((1...max(1, badges.count)).reversed(), id: \.self) { limit in
                HStack(spacing: 5) {
                    ForEach(badges.prefix(limit).indices, id: \.self) { index in
                        let badge = badges[index]
                        Text(badge.0).font(.system(size: 11.5, weight: .medium))
                            .foregroundStyle(badge.1).padding(.horizontal, 7).frame(height: 22)
                            .background(badge.1.opacity(0.09), in: Capsule())
                    }
                }
                .fixedSize()
            }
        }
    }
}

struct LibraryEmptyState: View {
    let title: String
    let symbol: String
    var body: some View {
        VStack(spacing: 12) {
            ZStack {
                RoundedRectangle(cornerRadius: 18, style: .continuous)
                    .fill(SkiffTheme.sidebar)
                    .frame(width: 68, height: 68)
                    .rotationEffect(.degrees(-8))
                RoundedRectangle(cornerRadius: 14, style: .continuous)
                    .fill(SkiffTheme.canvas)
                    .overlay {
                        RoundedRectangle(cornerRadius: 14, style: .continuous)
                            .strokeBorder(SkiffTheme.line, lineWidth: 1)
                    }
                    .frame(width: 58, height: 58)
                    .rotationEffect(.degrees(6))
                Image(systemName: symbol)
                    .font(.system(size: 24, weight: .light))
                    .foregroundStyle(SkiffTheme.muted)
            }
            .accessibilityHidden(true)
            Text(title)
                .font(.system(size: 14, weight: .medium))
                .foregroundStyle(SkiffTheme.muted)
        }
        .multilineTextAlignment(.center)
    }
}

struct ProjectCardData: Identifiable {
    let id: String
    let code: String
    let name: String
    let description: String
    let created: String
    let botIDs: [String]
    var group: Bool { project == nil }
    var project: Project?
    var projectCount = 0

    static func columns(width: CGFloat) -> Int { width >= 960 ? 3 : width >= 600 ? 2 : 1 }

    static func mixed(_ workspace: Workspace) -> [Self] {
        let groups = workspace.groups.map { Self(id: "group:" + $0.id, code: $0.code ?? "", name: $0.name, description: $0.description, created: $0.created_at ?? "", botIDs: $0.bot_ids ?? [], projectCount: $0.project_ids?.count ?? 0) }
        let projects = workspace.projects.filter { $0.group_id == nil }.map { Self(id: $0.id, code: $0.code ?? "", name: $0.name, description: $0.description, created: $0.created_at ?? "", botIDs: $0.bot_ids, project: $0) }
        let formatter = ISO8601DateFormatter()
        func date(_ value: String) -> Date {
            formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            if let parsed = formatter.date(from: value) { return parsed }
            formatter.formatOptions = [.withInternetDateTime]
            return formatter.date(from: value) ?? .distantPast
        }
        return (groups + projects).sorted { (date($0.created), $0.id) > (date($1.created), $1.id) }
    }
}

struct ProjectTaskStatusIcon: View {
    let status: String
    var body: some View {
        Group {
            switch status {
            case "planned":
                Circle()
                    .strokeBorder(SkiffTheme.muted, style: StrokeStyle(lineWidth: 1.2, dash: [2, 2]))
                    .frame(width: 12, height: 12)
            case "doing":
                Image(systemName: "circle.lefthalf.filled").font(.system(size: 13)).foregroundStyle(SkiffTheme.amber)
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
        .frame(width: 14, height: 14)
        .accessibilityHidden(true)
    }
}

struct ProjectActivityListView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let activities: [ProjectActivity]
    var clickable: Bool = false

    private func iconName(_ type: String) -> String {
        switch type {
        case "device_run": "desktopcomputer"
        case "collaboration": "person.2"
        default: "questionmark.circle"
        }
    }

    private func title(for activity: ProjectActivity) -> String {
        switch activity.activity_type {
        case "device_run":
            if let nodeID = activity.node_id,
               let node = state.workspace.nodes.first(where: { $0.id == nodeID }) {
                return node.localizedDisplayName(chinese: p.chinese)
            }
            if activity.node_id == "cloud" { return p.text("派派引擎", "Pai Engine") }
            if let alias = activity.node_alias, !alias.isEmpty { return alias }
            if let name = activity.node_name, !name.isEmpty { return name }
            return p.text("设备执行", "Device run")
        case "collaboration":
            if let botID = activity.target_bot_id,
               let bot = state.workspace.bots.first(where: { $0.id == botID }) {
                return bot.displayName(chinese: p.chinese)
            }
            if let name = activity.target_bot_name, !name.isEmpty { return name }
            return p.text("派派协作", "Pai collaboration")
        default:
            if activity.decision_kind == "agent-approval" { return activity.summary.isEmpty ? p.text("权限申请", "Permission request") : activity.summary }
            return p.text("需要你确认", "Your confirmation")
        }
    }

    private func statusColor(_ status: String) -> Color {
        switch status {
        case "running", "queued": SkiffTheme.statusRunning
        case "waiting_user", "needs-you": SkiffTheme.statusAttention
        case "blocked": SkiffTheme.amber
        case "failed": SkiffTheme.danger
        case "done", "succeeded", "completed": SkiffTheme.statusComplete
        default: SkiffTheme.muted
        }
    }

    var body: some View {
        if !activities.isEmpty {
            VStack(alignment: .leading, spacing: 5) {
                Text(p.text("动态", "Activity"))
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(SkiffTheme.weak)
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(activities, id: \.uniqueKey) { activity in
                        let row = HStack(alignment: .center, spacing: 6) {
                            Image(systemName: iconName(activity.activity_type))
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(SkiffTheme.muted)
                                .frame(width: 14)
                                .accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(title(for: activity))
                                    .font(.system(size: 12, weight: .medium))
                                    .foregroundStyle(SkiffTheme.inkMuted)
                                    .lineLimit(1)
                                if activity.activity_type != "needs_you", !activity.summary.isEmpty {
                                    Text(activity.summary)
                                        .font(.system(size: 11.5))
                                        .foregroundStyle(SkiffTheme.muted)
                                        .lineLimit(1)
                                }
                            }
                            Spacer(minLength: 6)
                            Text(p.activityStatus(activity.status))
                                .font(.system(size: 11, weight: .medium))
                                .foregroundStyle(statusColor(activity.status))
                                .lineLimit(1)
                        }
                        .padding(.horizontal, 8)
                        .padding(.vertical, 5)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(SkiffTheme.sidebar.opacity(0.75), in: RoundedRectangle(cornerRadius: 6, style: .continuous))

                        if clickable, let botID = activity.bot_id, !botID.isEmpty,
                           let sessionID = activity.session_id, !sessionID.isEmpty {
                            Button {
                                Task { await state.openProjectActivity(activity) }
                            } label: { row.frame(minHeight: 44).contentShape(Rectangle()) }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-project-activity-" + activity.id)
                        } else {
                            row.accessibilityIdentifier("skiff-project-activity-" + activity.id)
                        }
                    }
                }
            }
        }
    }
}

struct ProjectTaskEditSheet: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    // Keep the initial version paired with the draft across workspace refreshes.
    @State private var task: ProjectTask
    @State private var title: String
    @State private var summary: String
    @State private var description: String
    @State private var status: String
    @State private var saving = false
    @State private var errorText = ""

    init(task: ProjectTask) {
        _task = State(initialValue: task)
        _title = State(initialValue: task.title)
        _summary = State(initialValue: task.summary)
        _description = State(initialValue: task.description)
        _status = State(initialValue: task.status)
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
                        TaskStatusMenu(status: $status, choices: ProjectTaskFilter.active)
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
                        let err = await state.editProjectTask(task.id, version: task.version, title: title, summary: summary, description: description, status: status == task.status ? nil : status)
                        saving = false
                        if let err { errorText = err } else { dismiss() }
                    }
                }
                .disabled(!canSave)
                .accessibilityIdentifier("skiff-task-edit-save")
            }
        }
        .skiffSheetNavigation()
        .presentationDetents([.medium])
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

struct ProjectTaskDetail: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let initial: ProjectTask
    var source: String? = nil
    private var task: ProjectTask {
        state.workspace.activeTaskRows.first { $0.id == initial.id } ?? initial
    }
    var body: some View {
        ScrollView {
            ProjectTaskCardView(task: task, detail: true, source: source)
                .padding(10).frame(maxWidth: 740)
        }
        .background(SkiffTheme.canvas)
        .navigationTitle(task.code)
        .navigationBarTitleDisplayMode(.inline)
        .onChange(of: state.workspace.activeTaskRows.contains { $0.id == initial.id }) { _, active in
            if initial.isActive != active { dismiss() }
        }
    }
}

private struct TimelineEntry<Header: View>: View {
    @EnvironmentObject private var p: Preferences
    let item: ProjectActivity?
    let jump: (() -> Void)?
    @ViewBuilder let header: () -> Header
    @State private var expanded = false
    @State private var fullHeight: CGFloat = 0
    @State private var shortHeight: CGFloat = 0

    var body: some View {
        let content = VStack(alignment: .leading, spacing: 5) {
            header()
            if let item, !item.summary.isEmpty, item.summary != item.action_title {
                let text = Text(verbatim: item.summary).foregroundStyle(SkiffTheme.muted)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                text.lineLimit(expanded ? nil : 3)
                    .background {
                        text.lineLimit(3).hidden().onGeometryChange(for: CGFloat.self) { $0.size.height } action: { shortHeight = $0 }
                        text.lineLimit(nil).hidden().onGeometryChange(for: CGFloat.self) { $0.size.height } action: { fullHeight = $0 }
                    }
            }
        }
        .padding(.vertical, 13)
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        .contentShape(Rectangle()).accessibilityElement(children: .combine)
        VStack(alignment: .leading, spacing: 0) {
            if let jump, let item {
                Button(action: jump) { content }.buttonStyle(.plain)
                    .accessibilityHint(p.text("查看原消息", "View original message"))
                    .accessibilityIdentifier("task-source-" + item.id)
            } else { content }
            if let item, fullHeight > shortHeight + 1, shortHeight > 0 {
                Button { expanded.toggle() } label: {
                    Text(expanded ? p.text("收起", "Collapse") : p.text("展开", "Expand"))
                        .font(.footnote).frame(minWidth: 44, minHeight: 44, alignment: .leading).contentShape(Rectangle())
                }
                .accessibilityIdentifier("timeline-toggle-" + item.id)
            }
        }
    }
}

private struct TaskTimeline: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let task: ProjectTask
    let name: String
    let source: String?

    private func action(_ item: ProjectActivity) -> String {
        switch item.activity_type {
        case "device_run":
            let node = state.workspace.nodes.first { $0.id == item.node_id }
            let device = node?.localizedDisplayName(chinese: p.chinese) ?? item.node_alias ?? item.node_name ?? p.text("设备", "device")
            let title = item.action_title ?? p.text("任务", "a task")
            return p.text("使用 \(device) 执行\(title)", "ran \(title) on \(device)")
        case "collaboration":
            let target = item.target_bot_name ?? p.text("派派", "a Pai")
            return p.text("与 \(target) 协作", "worked with \(target)")
        default:
            return item.isActive ? p.text("等待你的确认", "requested confirmation") : p.text("收到你的决定", "received your decision")
        }
    }

    @ViewBuilder
    private func entry(_ item: ProjectActivity?, last: Bool) -> some View {
        let status = item?.status ?? ""
        let done = ["done","completed","succeeded","allowed","confirmed","delivered"].contains(status)
        let waiting = ["waiting_user","needs-you"].contains(status)
        let running = ["queued","running"].contains(status)
        let ring = done ? SkiffTheme.success : waiting ? SkiffTheme.amber :
            status == "failed" ? SkiffTheme.danger.opacity(0.8) : SkiffTheme.weak.opacity(0.7)
        let label = done ? p.text("节点完成", "Completed") : waiting ? p.text("待确认", "Pending") :
            running ? p.text("处理中", "Processing") : p.activityStatus(status)
        let title = item.map(action) ?? p.text("创建了任务", "created the task")
        let suffix = item == nil || (waiting && item?.activity_type == "needs_you") ? "" : " · " + label
        let jump: (() -> Void)? = item.flatMap { activity in
            guard !(activity.session_id ?? "").isEmpty, !(activity.bot_id ?? "").isEmpty,
                  activity.activity_type != "needs_you" || activity.id != task.id else { return nil }
            return {
                if source != nil { dismiss() }
                Task { await state.openProjectActivity(activity, returningTo: source) }
            }
        }
        TimelineEntry(item: item, jump: jump) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text("\(Text(name).fontWeight(.semibold).foregroundStyle(SkiffTheme.ink)) \(title)\(suffix)")
                    .foregroundStyle(waiting ? SkiffTheme.amber : SkiffTheme.muted)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if jump != nil && waiting {
                    Text(p.text("去处理", "Review")).font(.caption).foregroundStyle(SkiffTheme.amber).fixedSize()
                }
                Text(shortTaskTime(item?.updated_at ?? task.created_at, p, clock: true))
                    .font(.caption.monospacedDigit()).foregroundStyle(SkiffTheme.weak).fixedSize()
                if jump != nil {
                    Image(systemName: "chevron.right").font(.caption2).foregroundStyle(SkiffTheme.muted).accessibilityHidden(true)
                }
            }
        }
        .font(.subheadline)
        .multilineTextAlignment(.leading)
        .fixedSize(horizontal: false, vertical: true)
        .padding(.leading, 27)
        .background(alignment: .topLeading) {
            ZStack(alignment: .topLeading) {
                if !last {
                    Rectangle().fill(SkiffTheme.line).frame(width: 1)
                        .padding(.leading, 9).padding(.vertical, 8).offset(y: 22)
                }
                Circle().strokeBorder(ring, lineWidth: 1.5)
                    .frame(width: 10, height: 10).padding(.leading, 4.5).padding(.top, 17)
            }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(p.text("动态", "Activity")).font(.headline).padding(.vertical, 16)
            entry(nil, last: task.activities.isEmpty)
            let rows = task.activities.sorted { Conversation.parseDate($0.updated_at) < Conversation.parseDate($1.updated_at) }
            ForEach(rows, id: \.uniqueKey) { item in entry(item, last: rows.last == item) }
        }
    }
}

struct ProjectTaskCardView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let task: ProjectTask
    var compact: Bool = false
    var highlighted = false
    var showProject = false
    var detail = false
    var source: String? = nil

    @State private var editing = false
    @State private var cancelVersion: Int?
    @State private var confirmingCancel = false
    @State private var errorText = ""

    private var memberName: String {
        if let botID = task.bot_id, let bot = state.workspace.bots.first(where: { $0.id == botID }) {
            return bot.displayName(chinese: p.chinese)
        }
        return task.bot_name ?? ""
    }

    private func move(to project: String?) {
        Task { errorText = await state.linkTask(task, projectID: project) ?? "" }
    }

    private var canOpenSource: Bool {
        !(task.bot_id ?? "").isEmpty && !(task.session_id ?? "").isEmpty
    }

    private var inFlight: Bool {
        state.taskActionsInFlight.contains(task.id)
    }

    private var projectCode: String? {
        guard let id = task.project_id else { return nil }
        return state.workspace.projects.first { $0.id == id }?.code ?? task.project_code ?? task.project_name
    }

    private func code(_ text: String) -> some View {
        Text(text).font(.system(size: 11, weight: .medium, design: .monospaced))
            .lineLimit(1).layoutPriority(1)
    }

    private var meta: some View {
        HStack(spacing: 6) {
            if !detail { code(task.code) }
            if let projectCode {
                if !detail { Text("·") }
                code(projectCode).foregroundStyle(SkiffTheme.inkMuted)
            }
            if let bot = state.workspace.bots.first(where: { $0.id == task.bot_id }) {
                MemberAvatar(bot: bot, size: 14)
            }
            Text(memberName).lineLimit(1)
            if task.status == "blocked" {
                Text(p.taskStatus(task.status)).foregroundStyle(SkiffTheme.statusAttention).fixedSize()
            }
            Spacer(minLength: 0)
            Text(shortTaskTime(task.updated_at, p)).fixedSize()
        }.font(.caption).foregroundStyle(SkiffTheme.muted)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .center, spacing: 4) {
                if detail {
                    Button { editing = true } label: {
                        HStack(spacing: 6) {
                            ProjectTaskStatusIcon(status: task.status)
                            Text(p.taskStatus(task.status))
                            if task.isActive { Image(systemName: "chevron.down").font(.caption2) }
                        }.font(.subheadline).frame(minHeight: 44)
                    }.disabled(!task.isActive)
                    Spacer()
                    if task.isPlanned {
                        Button(p.text("开始执行", "Start task")) {
                            Task { errorText = await state.startProjectTask(task.id, version: task.version) ?? "" }
                        }.frame(minHeight: 44).disabled(inFlight)
                        .accessibilityIdentifier("skiff-project-task-start-" + task.id)
                    }
                } else {
                    NavigationLink {
                        ProjectTaskDetail(initial: task)
                    } label: {
                        HStack(alignment: .top, spacing: 8) {
                            ProjectTaskStatusIcon(status: task.status).padding(.top, 2)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(task.title).font(.subheadline.weight(.semibold)).lineLimit(2)
                                    .multilineTextAlignment(.leading)
                                meta
                            }
                        }.frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
                    }.buttonStyle(.plain).accessibilityLabel([task.title, task.code, p.taskStatus(task.status), memberName].joined(separator: " · "))
                    .accessibilityIdentifier("skiff-project-task-" + task.id)
                }
                Menu {
                    if canOpenSource {
                        Button(p.text("查看对话", "Open chat"), systemImage: "bubble.left") {
                            Task { await state.openProjectTask(task) }
                        }
                    }
                    if task.isActive {
                        let alternatives = state.workspace.projects.filter { $0.id != task.project_id }
                        if !alternatives.isEmpty {
                            Menu(task.project_id == nil ? p.text("关联项目", "Link to project") : p.text("更换项目", "Move to project")) {
                                ForEach(alternatives) { project in
                                    Button(project.name) { move(to: project.id) }
                                }
                            }
                        }
                        if task.project_id != nil {
                            Button(p.text("解除关联", "Unlink project")) { move(to: nil) }
                        }
                        Button {
                            errorText = ""
                            Task {
                                if let err = await state.completeProjectTask(task.id, version: task.version) { errorText = err }
                            }
                        } label: {
                            Label(p.text("标记完成", "Mark complete"), systemImage: "checkmark.circle")
                        }
                        Button {
                            errorText = ""
                            editing = true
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
                                if let err = await state.reopenProjectTask(task.id, version: task.version) { errorText = err }
                            }
                        } label: {
                            Label(p.text("重新打开", "Reopen"), systemImage: "arrow.counterclockwise")
                        }
                        .accessibilityIdentifier("skiff-project-task-reopen-" + task.id)
                    }
                } label: {
                    Image(systemName: "ellipsis")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(SkiffTheme.muted)
                        .frame(width: 44, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(inFlight)
                .accessibilityLabel(p.text("任务操作", "Task actions") + " · " + task.title)
                .accessibilityIdentifier("skiff-project-task-menu-" + task.id)
            }

            if detail {
                Text(task.title).font(.title2.bold()).padding(.top, 8)
                if let id = task.project_id {
                    NavigationLink { WorkspaceDetail(area: .projects, id: id) } label: {
                        meta.frame(minHeight: 44).contentShape(Rectangle())
                    }.buttonStyle(.plain).accessibilityIdentifier("task-project-" + task.id)
                } else { meta }
                if !task.description.isEmpty { Text(task.description).font(.body).lineSpacing(4) }
                if !task.summary.isEmpty && task.description != task.summary {
                    Text(task.summary).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                }
                Divider().padding(.top, 8)
                TaskTimeline(task: task, name: memberName.isEmpty ? p.text("你", "You") : memberName, source: source)
            }

            if !errorText.isEmpty {
                Text(errorText)
                    .font(.footnote)
                    .foregroundStyle(SkiffTheme.danger)
                    .padding(.leading, 22)
            }
        }
        .padding(.horizontal, showProject ? 0 : 10)
        .padding(.vertical, showProject ? 9 : 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .linearPanel(SkiffTheme.canvas, radius: 9, border: detail || showProject ? .clear : highlighted ? SkiffTheme.accentText : SkiffTheme.line)
        .sheet(isPresented: $editing) {
            ProjectTaskEditSheet(task: task)
        }
        .alert(p.text("取消任务？", "Cancel task?"), isPresented: $confirmingCancel) {
            Button(p.text("返回", "Go back"), role: .cancel) {}
            Button(p.text("取消任务", "Cancel task"), role: .destructive) {
                errorText = ""
                Task {
                    if let err = await state.cancelProjectTask(task.id, version: cancelVersion) { errorText = err }
                }
            }
        } message: {
            Text(p.text("任务将移入历史。仍在设备上运行的执行任务不会停止。",
                        "The task will move to history. Existing device runs will not stop."))
        }
    }
}

struct ProjectTasksSectionView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let project: Project
    var compact: Bool = false
    var openAll: (() -> Void)? = nil
    var locate: ((String) -> Void)? = nil

    @State private var highlightedTaskID: String?
    @State private var historyExpanded = false
    @State private var historyFailed = false
    @State private var historyRetryCount = 0

    private var activeTasks: [ProjectTask] { state.workspace.activeTasks(for: project) }
    private var historyTasks: [ProjectTask]? { state.workspace.projectTaskHistory[project.id] }
    private var planned: [ProjectTask] { activeTasks.planQueue }
    private var pending: [ProjectTask] { activeTasks.filter { !$0.isPlanned } }
    private var visibleTasks: [ProjectTask] { compact ? Array((pending + planned).prefix(2)) : pending }
    private var jump: ProjectTaskJump? {
        guard !compact, state.projectTaskJump?.projectID == project.id else { return nil }
        return state.projectTaskJump
    }
    private var focusID: String? {
        guard let jump else { return nil }
        return activeTasks.first(where: jump.matches)?.id ??
            (historyExpanded ? historyTasks?.first(where: jump.matches)?.id : nil)
    }
    private var historyReloadKey: String {
        "\(historyExpanded)-\(project.id)-\(state.projectHistoryRevision)-\(activeTasks.map(\.id).joined(separator: ","))-\(historyRetryCount)"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if compact && !activeTasks.isEmpty {
                Text(p.text("任务", "Tasks"))
                    .font(.system(size: 11.5, weight: .semibold))
                    .foregroundStyle(SkiffTheme.muted)
            }

            if compact {
                ForEach(visibleTasks) { task in card(task) }
            } else {
                ForEach(ProjectTaskFilter.active) { group in
                    let rows = group == .planned ? planned : pending.filter(group.includes)
                    if !rows.isEmpty {
                        SkiffSectionHeader(group.label(p))
                        ForEach(rows) { task in card(task) }
                    }
                }
            }

            if compact && visibleTasks.count < activeTasks.count {
                let moreTitle = p.text("还有 \(activeTasks.count - visibleTasks.count) 项任务",
                                       "\(activeTasks.count - visibleTasks.count) more")
                if let openAll {
                    Button(action: openAll) {
                        Text(moreTitle)
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(SkiffTheme.accentText)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-project-tasks-more-" + project.id)
                } else {
                    NavigationLink { ProjectEditor(project: project) } label: {
                        Text(moreTitle)
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(SkiffTheme.accentText)
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-project-tasks-more-" + project.id)
                }
            }

            Button {
                historyExpanded.toggle()
            } label: {
                HStack(spacing: 5) {
                    Image(systemName: historyExpanded ? "chevron.down" : "chevron.right")
                        .font(.system(size: 11, weight: .semibold))
                    Text(p.text("历史任务", "Past tasks"))
                        .font(.system(size: 12, weight: .medium))
                }
                .foregroundStyle(SkiffTheme.muted)
                .frame(minHeight: 44)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("skiff-project-history-toggle-" + project.id)

            if historyExpanded {
                if let historyTasks {
                    if historyTasks.isEmpty {
                        Text(p.text("暂无历史任务", "No past tasks"))
                            .font(.system(size: 12.5))
                            .foregroundStyle(SkiffTheme.muted)
                    } else {
                        VStack(alignment: .leading, spacing: 8) {
                            ForEach(historyTasks) { task in card(task) }
                        }
                    }
                }
                if historyFailed {
                    Button {
                        historyRetryCount += 1
                    } label: {
                        Text(p.text("无法加载历史任务，请重试。", "Could not load past tasks. Try again."))
                            .font(.system(size: 12))
                            .foregroundStyle(SkiffTheme.danger)
                    }
                    .buttonStyle(.plain)
                } else if historyTasks == nil {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini).tint(SkiffTheme.muted)
                        Text(p.text("加载中…", "Loading…"))
                            .font(.system(size: 12))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                }
            }
        }
        .task(id: jump) {
            if let jump, !activeTasks.contains(where: jump.matches) { historyExpanded = true }
        }
        .task(id: focusID) {
            guard let id = focusID, let jump else { return }
            await Task.yield()
            guard !Task.isCancelled, state.projectTaskJump == jump else { return }
            highlightedTaskID = id
            locate?(id)
            state.projectTaskJump = nil
        }
        .task(id: historyReloadKey) {
            guard historyExpanded else { return }
            historyFailed = false
            do {
                _ = try await state.loadProjectTasksHistory(project.id)
            } catch {
                guard !Task.isCancelled else { return }
                historyFailed = true
            }
        }
    }

    private func card(_ task: ProjectTask) -> some View {
        ProjectTaskCardView(task: task, compact: compact, highlighted: highlightedTaskID == task.id)
            .id(task.id)
    }
}

private struct TaskStatusMenu: View {
    @EnvironmentObject private var p: Preferences
    @Binding var status: String
    let choices: [ProjectTaskFilter]
    var body: some View {
        Menu {
            ForEach(choices) { choice in
                Button { status = choice.rawValue } label: {
                    Label(choice.label(p), systemImage: choice.symbol)
                }
            }
        } label: {
            HStack {
                ProjectTaskStatusIcon(status: status)
                Text(p.taskStatus(status))
                Image(systemName: "chevron.down").font(.caption)
            }.foregroundStyle(SkiffTheme.ink).frame(minHeight: 44)
        }
    }
}

extension ProjectTaskFilter {
    var symbol: String {
        switch self {
        case .open: "line.3.horizontal.decrease"
        case .needsYou: "exclamationmark.circle.fill"
        case .doing: "circle.lefthalf.filled"
        case .todo: "circle"
        case .planned: "circle.dashed"
        case .done: "checkmark.circle.fill"
        case .canceled: "xmark.circle"
        }
    }
}

struct NewProjectPlanView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let projectID: String?
    @State private var selectedProject: String?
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
                        TaskStatusMenu(status: $status, choices: [.planned, .todo])
                        Spacer()
                        if projectID == nil {
                            Picker(p.text("项目", "Project"), selection: $selectedProject) {
                                Text(p.text("个人任务", "Personal task")).tag(String?.none)
                                ForEach(state.workspace.projects) { project in Text(project.name).tag(Optional(project.id)) }
                            }
                        }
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
                        errorText = await state.createProjectTask(projectID ?? selectedProject, title: title, description: description, status: status, requestID: requestID)
                        saving = false
                        if errorText == nil { dismiss() }
                    }
                }
                .disabled(!canSave)
                .accessibilityIdentifier("skiff-new-plan-save")
            }
        }
        .onChange(of: [title, description, status, selectedProject ?? ""]) { requestID = UUID().uuidString }
        .skiffSheetNavigation()
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(saving)
    }
}

struct AllProjectTasksView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @State private var creating = false
    @State private var filter: ProjectTaskFilter = .open
    @State private var query = ""
    @State private var remote: [ProjectTask]?
    @State private var failed = false
    @State private var retry = 0

    private var openRows: [ProjectTask] {
        state.workspace.activeTaskRows
    }
    private var rows: [ProjectTask] {
        let open = openRows
        let openIDs = Set(open.map(\.id))
        let source = filter.isHistory ? (remote ?? []).filter { !openIDs.contains($0.id) } : open
        let matches = source.filter { filter.includes($0) && $0.matches(query) }
        return filter == .planned ? matches.planQueue : matches
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            SkiffSearchField(placeholder: p.text("搜索编号或标题", "Search code or title"), text: $query,
                             clearLabel: p.text("清除搜索", "Clear search"), identifier: "skiff-project-task-query")
                .padding(14)
            if failed {
                Button(p.text("无法加载任务，重试", "Couldn't load tasks. Retry")) { retry += 1 }
                    .foregroundStyle(SkiffTheme.danger)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if filter.isHistory && remote == nil {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if rows.isEmpty {
                SkiffEmptyState(title: p.text("未找到任务", "No tasks found"), symbol: "checklist")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        ForEach(filter == .open ? ProjectTaskFilter.active : [filter]) { group in
                            let items = rows.filter(group.includes)
                            if !items.isEmpty {
                                HStack(spacing: 7) {
                                    Text(group.label(p)).font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.inkMuted)
                                    Text(items.count.formatted()).font(.caption.monospacedDigit()).foregroundStyle(SkiffTheme.muted)
                                }.padding(.top, 14).padding(.bottom, 2)
                                ForEach(items) { task in
                                    ProjectTaskCardView(task: task, showProject: true)
                                    if task.id != items.last?.id { Divider().padding(.leading, 24) }
                                }
                            }
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.bottom, 14)
                }
                .scrollDismissesKeyboard(.interactively)
            }
        }
        .frame(maxWidth: 900)
        .navigationTitle(p.text("任务", "Tasks"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button(p.text("新建任务", "New task"), systemImage: "plus") { creating = true }
                    .accessibilityIdentifier("skiff-new-task")
            }
            ToolbarItem(placement: .topBarLeading) {
                Menu {
                    ForEach(ProjectTaskFilter.allCases) { selection in
                        Button {
                            if selection != filter { remote = nil; failed = false; filter = selection }
                        } label: {
                            Label(selection.label(p), systemImage: selection.symbol)
                        }
                    }
                    Divider()
                    NavigationLink { SchedulesView() } label: {
                        Label(p.text("定时任务", "Schedules"), systemImage: "clock.arrow.circlepath")
                    }
                    .accessibilityIdentifier("skiff-task-schedules")
                } label: {
                    Label(filter.label(p), systemImage: filter.symbol)
                }
                .accessibilityIdentifier("skiff-project-task-filter")
            }
        }
        .sheet(isPresented: $creating) { NewProjectPlanView(projectID: nil) }
        .task(id: "\(filter.rawValue):\(state.projectHistoryRevision):\(retry)") {
            guard filter.isHistory else { return }
            failed = false
            do { remote = try await state.loadTaskList(filter) }
            catch { if !Task.isCancelled { failed = true } }
        }
    }
}

struct ProjectActiveTaskRow: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let task: ProjectActiveTask
    var body: some View {
        if let id = task.session_id, !id.isEmpty {
            Button {
                Task { await state.openProjectTask(task) }
            } label: { label }
            .buttonStyle(.plain)
            .accessibilityIdentifier("skiff-project-task-" + task.id)
        } else { label }
    }

    private var label: some View {
        let nodeID = task.node_id ?? state.workspace.workers.first(where: { $0.id == task.worker_id })?.node_id
        let nodeName = state.workspace.nodes.first { $0.id == nodeID }?.localizedDisplayName(chinese: p.chinese) ?? task.node_name
        return HStack(alignment: .top, spacing: 8) {
            Group {
                switch task.status {
                case "running": SessionStatusRing(status: .running)
                case "waiting_user": SessionStatusRing(status: .needsYou)
                default: Image(systemName: "clock").font(.caption).foregroundStyle(SkiffTheme.muted)
                }
            }
            .padding(.top, 2)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 5) {
                Text(task.title)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(2)
                if !task.description.isEmpty {
                    Text(task.description)
                        .font(.footnote)
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(2)
                }
                Text([p.status(task.status), task.bot_name, nodeName].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(SkiffTheme.weak)
                    .lineLimit(2)
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 5)
        .multilineTextAlignment(.leading)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}

enum AvatarVariant { case transparent, circle }

struct MemberAvatar: View {
    let bot: Bot
    var size: CGFloat = 42
    var variant: AvatarVariant = .transparent
    var body: some View {
        BotAvatar(avatarID: bot.protected ? bot.softAvatarID : bot.avatar, size: size, variant: variant)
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
                    .font(.system(size: 13.5, weight: selected ? .semibold : .medium))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                if !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.system(size: 12))
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(2)
                }
            }
            Spacer(minLength: 0)
            if !trailing.isEmpty {
                Text(trailing)
                    .font(.system(size: 12))
                    .foregroundStyle(color)
                    .monospacedDigit()
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 9)
        .frame(minHeight: 44)
        .background(selected ? SkiffTheme.selectionBg : Color.clear,
                    in: RoundedRectangle(cornerRadius: 7, style: .continuous))
        .contentShape(Rectangle())
    }
}

struct BotAvatar: View {
    var avatarID: String?
    var size: CGFloat = 42
    var variant: AvatarVariant = .transparent
    @Environment(\.displayScale) private var displayScale

    var body: some View {
        Group {
            if let image = SoftAvatarCatalog.shared.flatImage(avatarID, highResolution: size * displayScale > 256) ?? SoftAvatarCatalog.shared.flatImage(SoftAvatarCatalog.defaultID) {
                Image(uiImage: image).resizable().scaledToFit()
            } else {
                // Only a missing/corrupt app bundle can reach this placeholder.
                Image(systemName: "person.crop.circle").resizable().scaledToFit()
                    .foregroundStyle(SkiffTheme.muted)
            }
        }
        .frame(width: size, height: size)
        .scaleEffect(variant == .circle ? 0.86 : 1)
        .background(variant == .circle ? SkiffTheme.paiAvatar : .clear, in: Circle())
        .accessibilityHidden(true)
    }
}

private struct ConversationPreview: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let conversation: Conversation

    var body: some View {
        if let draft = state.draftPreview(for: conversation.id) {
            Text("\(Text(p.text("[草稿]", "[Draft]")).fontWeight(.medium).foregroundColor(SkiffTheme.draftPrefix)) \(draft)")
                .fontWeight(.regular)
                .foregroundStyle(SkiffTheme.muted)
                .lineLimit(1)
        } else {
            Text(conversation.displayTitle(chinese: p.chinese))
        }
    }
}

struct VisibleRunningSession: PreferenceKey {
    static let defaultValue: String? = nil
    static func reduce(value: inout String?, nextValue: () -> String?) { value = value ?? nextValue() }
}

struct SidebarSessionLabel: View {
    @State private var visible = false
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var conversation: Conversation
    var status: SessionRingState
    var selected = false

    var body: some View {
        let highlighted = selected || status != .completedRead
        HStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 5) {
                    ConversationPreview(conversation: conversation)
                        .font(.system(size: 15, weight: .regular))
                        .foregroundStyle(highlighted ? SkiffTheme.ink : SkiffTheme.inkMuted)
                        .lineLimit(1)
                    if let channel = conversation.channelLabel(p) {
                        Text(channel)
                            .font(.system(size: 10.5, weight: .medium))
                            .foregroundStyle(SkiffTheme.muted)
                            .lineLimit(1)
                            .fixedSize()
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1.5)
                            .background(SkiffTheme.hover, in: RoundedRectangle(cornerRadius: 4))
                    }
                }
                if let source = state.workspace.bots.first(where: { $0.id == conversation.source_bot_id }) {
                    Text(p.text("来自 ", "From ") + source.displayName(chinese: p.chinese))
                        .font(.system(size: 11.5))
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.leading, 8)
            SidebarSessionStatusMark(status: status)
                .frame(width: SidebarGeometry.controlWidth, height: 44)
                .onGeometryChange(for: Bool.self) { proxy in
                    let frame = proxy.frame(in: .scrollView)
                    return frame.midY > 0 && frame.midY < (proxy.bounds(of: .scrollView)?.height ?? 0)
                } action: { visible = $0 }
                .preference(key: VisibleRunningSession.self, value: selected && visible && status == .running ? conversation.id : nil)
        }
        .frame(minHeight: 44)
        .contentShape(Rectangle())
    }
}

struct SessionLabel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var conversation: Conversation
    var selected = false
    var compact = false
    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            SessionStatusRing(conversation: conversation).padding(.top, compact ? 2 : 3)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 5) {
                    ConversationPreview(conversation: conversation)
                        .font(.system(size: compact ? 13 : 14, weight: conversation.unread || selected ? .semibold : .regular))
                        .foregroundStyle(selected || conversation.unread ? SkiffTheme.ink : SkiffTheme.inkMuted)
                        .lineLimit(1)
                    if let channel = conversation.channelLabel(p) {
                        Text(channel)
                            .font(.system(size: 10.5, weight: .medium))
                            .foregroundStyle(SkiffTheme.muted)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1.5)
                            .background(SkiffTheme.hover, in: RoundedRectangle(cornerRadius: 4, style: .continuous))
                            .fixedSize()
                    }
                }
                if let source = state.workspace.bots.first(where: { $0.id == conversation.source_bot_id }) {
                    Text(p.text("来自 ", "From ") + source.displayName(chinese: p.chinese))
                        .font(.system(size: 11.5))
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(1)
                } else if !compact, let preview = conversation.last_message_preview, !preview.isEmpty {
                    Text(preview)
                        .font(.system(size: 12))
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(1)
                }
            }
            Spacer(minLength: 0)
        }
        .frame(minHeight: compact ? 28 : 38, alignment: .center)
        .contentShape(Rectangle())
        .accessibilityValue(conversation.unread ? p.text("未读", "Unread") : "")
    }
}

struct SessionActions: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var conversation: Conversation
    var body: some View {
        Menu {
            if conversation.unread {
                Button(p.text("标为已读", "Mark as read"), systemImage: "envelope.open") { Task { await state.markConversationRead(conversation.id) } }
            }
            Button(p.text("删除会话", "Delete conversation"), systemImage: "trash", role: .destructive) { Task { await state.requestConversationDeletion(conversation) } }
        } label: {
            Image(systemName: "ellipsis")
                .font(.system(size: 14))
                .foregroundStyle(SkiffTheme.muted)
                .frame(width: 34, height: 34)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(p.text("管理会话", "Manage conversation"))
        .disabled(state.busy)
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
                    BotChat(bot: bot, requestedSession: requestedSession, startNewSession: startNewSession,
                            showsConversationToolbar: true, showsBackButton: showsBackButton)
                } else { unavailable }
            case .projects:
                if id.hasPrefix("group:"), let group = state.workspace.groups.first(where: { $0.id == String(id.dropFirst(6)) }) {
                    GroupEditor(group: group)
                } else if let project = state.workspace.projects.first(where: { $0.id == id }) {
                    ProjectEditor(project: project)
                } else { unavailable }
            case .skills:
                if let skill = state.workspace.skills.first(where: { $0.id == id }) {
                    SkillDetailView(skill: skill, content: state.workspace.skillContent[id] ?? "",
                                    showsBackButton: showsBackButton).id(skill.id)
                } else { unavailable }
            case .nodes:
                if let node = state.workspace.nodes.first(where: { $0.id == id }) {
                    NodeDetail(node: node, showsBackButton: showsBackButton)
                } else { unavailable }
            case .tasks, .me, .search, .schedules: unavailable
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

struct ItemDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    var item: Item
    var messageID: String
    private var current: Item? { state.workspace.items.first { $0.id == item.id } }
    private var pending: Bool {
        guard let current, ["needs-you", "blocked"].contains(current.status) else { return false }
        return state.conversations.contains { session in
            session.messages.contains { $0.id == messageID && $0.item_id == item.id && $0.settledCardStatus == nil }
        }
    }
    @State private var decision = ""
    @State private var cancel = false

    var body: some View {
        VStack(spacing: 0) {
            if let item = current {
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader(p.text("待办事项", "Action item"))
                            SkiffGroupedCard {
                                VStack(alignment: .leading, spacing: 8) {
                                    if item.status == "needs-you" {
                                        LinearBadge(title: p.text("需要你", "Needs you"), color: SkiffTheme.amber)
                                    }
                                    Text(item.title)
                                        .font(.system(size: 15, weight: .semibold))
                                        .foregroundStyle(SkiffTheme.ink)
                                    if !item.description.isEmpty {
                                        Text(item.description)
                                            .font(.system(size: 13.5))
                                            .foregroundStyle(SkiffTheme.muted)
                                    }
                                }
                                .padding(14)
                                SkiffHairlineDivider()
                                SkiffLabeledValueRow(label: p.text("状态", "Status"), value: p.taskStatus(item.status))
                                if let project = state.workspace.projects.first(where: { $0.id == item.project_id }) {
                                    SkiffHairlineDivider()
                                    SkiffLabeledValueRow(label: p.text("项目", "Project"), value: project.name)
                                }
                            }
                        }

                        if pending {
                            VStack(alignment: .leading, spacing: 10) {
                                SkiffSectionHeader(p.text("处理", "Resolve"))
                                SkiffTextField(placeholder: p.text("处理决定（可选）", "Decision (optional)"),
                                               text: $decision, axis: .vertical, lineLimit: 2...5)
                                if item.status == "needs-you" {
                                    SkiffPrimaryButton(title: p.text("确认", "Confirm"), fullWidth: true) {
                                        update("done", defaultDecision: p.text("确认", "Confirmed"))
                                    }
                                }
                                HStack(spacing: 8) {
                                    SkiffSecondaryButton(title: p.text("进行中", "In progress"), fullWidth: true, compact: true) { update("doing") }
                                    SkiffSecondaryButton(title: p.text("已完成", "Completed"), fullWidth: true, compact: true) { update("done") }
                                }
                                Button { cancel = true } label: {
                                    Text(p.text("取消事项", "Cancel item"))
                                }
                                .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: false))
                            }
                            .disabled(state.busy)
                        }
                    }
                    .padding(16)
                    .frame(maxWidth: 640)
                    .frame(maxWidth: .infinity)
                }
                .onAppear { decision = item.decision }
            } else {
                SkiffEmptyState(title: p.text("事项已不存在", "Item no longer available"), symbol: "checkmark.circle")
            }
        }
        .navigationTitle(p.text("待确认事项", "Decision"))
        .navigationBarTitleDisplayMode(.inline)
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .confirmationDialog(p.text("取消此事项？", "Cancel this item?"), isPresented: $cancel) {
            Button(p.text("确认取消", "Cancel item"), role: .destructive) {
                Task { if let current, await state.updateItem(current, status: "canceled", messageID: messageID) { dismiss() } }
            }
            Button(p.text("保留", "Keep"), role: .cancel) {}
        }
    }
    private func update(_ status: String, defaultDecision: String = "") {
        Task { if let current, await state.updateItem(current, status: status, decision: decision.isEmpty ? defaultDecision : decision, messageID: messageID) { dismiss() } }
    }
}
