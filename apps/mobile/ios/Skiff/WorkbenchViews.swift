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
        if conversation.needs_you || related.contains(where: { $0.status == "waiting_user" }) {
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
    static let gap: CGFloat = 10
    static let guideGap: CGFloat = 12
    static func avatarSize(compact: Bool) -> CGFloat { compact ? 32 : 36 }
}

enum MemberConversationEntry: Identifiable, Equatable {
    case conversation(Conversation)

    var id: String {
        switch self {
        case .conversation(let conversation): "session:" + conversation.id
        }
    }
}

enum MemberRowIndicator {
    case newChat
    case expanded
    case collapsed

    @MainActor func accessibilityValue(_ p: Preferences) -> String {
        switch self {
        case .newChat: p.text("新建会话", "New conversation")
        case .expanded: p.text("已展开", "Expanded")
        case .collapsed: p.text("已折叠", "Collapsed")
        }
    }
}

struct MemberConversationExpansion {
    private var collapsed: Set<String> = []

    func isExpanded(_ id: String) -> Bool { !collapsed.contains(id) }

    func indicator(_ id: String, visibleSessions: [Conversation]) -> MemberRowIndicator {
        guard !visibleSessions.isEmpty else { return .newChat }
        return isExpanded(id) ? .expanded : .collapsed
    }

    func collapsedCount(_ id: String, visibleSessions: [Conversation]) -> Int? {
        indicator(id, visibleSessions: visibleSessions) == .collapsed ? visibleSessions.count : nil
    }

    func entries(_ id: String, visibleSessions: [Conversation]) -> [MemberConversationEntry] {
        guard isExpanded(id), !visibleSessions.isEmpty else { return [] }
        return visibleSessions.map { .conversation($0) }
    }

    // A member with visible sessions toggles only itself; otherwise open a fresh chat.
    mutating func expand(_ id: String) { collapsed.remove(id) }
    mutating func tap(_ id: String, visibleSessions: [Conversation]) -> Destination? {
        guard !visibleSessions.isEmpty else {
            return Destination(id: id, conversation: nil, startNewSession: true)
        }
        if collapsed.contains(id) { collapsed.remove(id) } else { collapsed.insert(id) }
        return nil
    }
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
    @State private var expansion = MemberConversationExpansion()
    @State private var localSearch = ""
    @State private var showsSearchBar = false
    @State private var showsProjectTasks = false
    @State private var taskToOpen: ProjectTask?
    @State private var creatingPersonalTask = false
    var externalSearch: Binding<String>?
    var isRoot = true
    var embeddedSidebar = false
    var tabletRoot = false

    private var searchBinding: Binding<String> { externalSearch ?? $localSearch }
    private var search: String { searchBinding.wrappedValue }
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
                topBar
                if showsSearchBar {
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
        .background((embeddedSidebar ? SkiffTheme.sidebar : SkiffTheme.canvas).ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
        .navigationDestination(for: Destination.self) { dest in
            WorkspaceDetail(area: area, id: dest.id, requestedSession: dest.conversation,
                            startNewSession: dest.startNewSession, showsBackButton: true).id(dest)
        }
        .sheet(isPresented: $creatingPersonalTask) { NewProjectPlanView(projectID: nil) }
        .sheet(isPresented: $showsProjectTasks, onDismiss: {
            guard let task = taskToOpen else { return }
            taskToOpen = nil
            guard let projectID = task.project_id else { return }
            state.projectTaskJump = ProjectTaskJump(projectID: projectID, reference: task.id)
            botPath.append(Destination(id: projectID, conversation: nil))
        }) {
            AllProjectTasksView { task in
                taskToOpen = task
                showsProjectTasks = false
            }
        }
        .sheet(item: $newRecord) { type in
            NavigationStack {
                switch type {
                case .member: MemberCreateView { newRecord = nil }
                case .project: ProjectBootstrapEditor(onSaved: { newRecord = nil })
                case .group: GroupBootstrapEditor(onSaved: { newRecord = nil })
                case .skill: AddSkillSheet(onClose: { newRecord = nil })
                }
            }
        }
    }

    private var topBar: some View {
        SkiffTopBar(leading: {
            if !isRoot {
                SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back")) { dismiss() }
                    .accessibilityIdentifier("skiff-nav-back")
            }
            Text(area.label(p))
                .font(.headline)
                .foregroundStyle(SkiffTheme.ink)
                .lineLimit(1)
                .accessibilityIdentifier("skiff-workspace-title")
        }, trailing: {
            HStack(spacing: 2) {
                if area == .projects || area == .skills || (area == .nodes && !embeddedSidebar) {
                    let filterStyle = area == .projects || area == .nodes
                    SkiffIconButton(symbol: filterStyle ? "line.3.horizontal.decrease" : "magnifyingglass",
                                    label: filterStyle ? p.text("筛选", "Filter") : p.text("搜索", "Search"),
                                    active: showsSearchBar,
                                    size: 15, hitSize: 44) {
                        withAnimation(.easeInOut(duration: 0.16)) {
                            showsSearchBar.toggle()
                            if !showsSearchBar { searchBinding.wrappedValue = "" }
                        }
                    }
                }
                switch area {
                case .bots:
                    if isRoot && select == nil && !tabletRoot { NotificationBell() }
                    add(.member, title: p.text("新建派派", "New Pai"))
                case .projects:
                    SkiffIconButton(symbol: "checklist", label: p.text("任务", "Tasks"), size: 15, hitSize: 44) {
                        showsProjectTasks = true
                    }
                    .accessibilityIdentifier("skiff-project-all-tasks")
                    Menu {
                        Button(p.text("新建项目", "New project"), systemImage: "folder.badge.plus") { newRecord = .project }
                        Button(p.text("新建项目组", "New group"), systemImage: "rectangle.3.group") { newRecord = .group }
                        Button(p.text("新建个人任务", "New personal task"), systemImage: "checklist") { creatingPersonalTask = true }
                    } label: {
                        Image(systemName: "plus")
                            .font(.system(size: 16, weight: .medium))
                            .foregroundStyle(SkiffTheme.muted)
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .disabled(state.busy)
                    .accessibilityLabel(p.text("新建", "Create"))
                case .skills:
                    add(.skill, title: p.text("添加技能", "Add skill"))
                case .nodes:
                    SkiffIconButton(symbol: "arrow.clockwise", label: p.text("刷新", "Refresh"), size: 15, hitSize: 44) {
                        Task { await state.refresh() }
                    }
                    .disabled(state.busy)
                case .me, .search, .schedules: EmptyView()
                }
                if area != .bots && isRoot && select == nil && !tabletRoot {
                    NotificationBell()
                }
            }
        })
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
        } else if area == .nodes && w.visibleNodes.isEmpty {
            SkiffEmptyState(title: p.text("暂无设备", "No devices"), symbol: Area.nodes.emptyStateSymbol)
        } else if area == .bots && w.orderedMembers.isEmpty {
            SkiffEmptyState(title: p.text("暂无派派", "No Pais"), symbol: "person.crop.circle")
        } else if !search.isEmpty && !hasSearchResults {
            SkiffEmptyState(title: p.text("未找到匹配内容", "No matching results"),
                            subtitle: search,
                            symbol: "magnifyingglass")
        } else {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: area == .bots ? 4 : 2) {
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
                        ForEach(w.nodesByName(p).filter { includes($0.localizedDisplayName(chinese: p.chinese) + " " + $0.name + " " + $0.node_id) }) { node in
                            nodeTarget(node)
                        }
                    case .projects, .me, .search, .schedules: EmptyView()
                    }
                }
                .padding(.leading, area == .bots ? 14 : (embeddedSidebar ? 8 : 12))
                .padding(.trailing, embeddedSidebar ? 8 : (area == .bots ? 14 : 12))
                .padding(.vertical, 8)
            }
            .refreshable { await state.refresh() }
        }
    }

    private func memberSection(_ bot: Bot) -> some View {
        let short = state.conversationRows(for: bot.id, sidebar: true)
        let pending = state.resumableChat(bot.id)
        let indicator = expansion.indicator(bot.id, visibleSessions: short)
        let entries = expansion.entries(bot.id, visibleSessions: short)
        let avatarSize = SidebarGeometry.avatarSize(compact: embeddedSidebar)
        let deleting = state.deletingBotIDs.contains(bot.id)
        let newDestination = Destination(id: bot.id, conversation: nil, startNewSession: true)

        return VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 0) {
                Button {
                    if let pending, selectedSession != pending {
                        expansion.expand(bot.id)
                        open(Destination(id: bot.id, conversation: pending))
                    } else if let destination = expansion.tap(bot.id, visibleSessions: short) {
                        open(destination)
                    }
                } label: {
                    HStack(spacing: SidebarGeometry.gap) {
                        MemberAvatar(bot: bot, size: avatarSize)
                        HStack(spacing: 6) {
                            Text(bot.displayName(chinese: p.chinese))
                                .font((embeddedSidebar ? Font.subheadline : .callout).weight(.semibold))
                                .minimumScaleFactor(0.92)
                                .foregroundStyle(SkiffTheme.ink)
                                .lineLimit(1)
                            if let count = expansion.collapsedCount(bot.id, visibleSessions: short) {
                                Text(count.formatted())
                                    .font(.system(size: 11, weight: .medium))
                                    .foregroundStyle(SkiffTheme.sidebarCount)
                                    .fixedSize()
                            }
                        }
                        Spacer(minLength: 0)
                    }
                    .frame(minHeight: 48)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityValue(pending != nil && selectedSession != pending ? p.text("打开草稿", "Open draft") : indicator.accessibilityValue(p))
                .accessibilityIdentifier("skiff-member-row-" + bot.id)
                .disabled(deleting)

                Button { open(newDestination) } label: {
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
                .accessibilityLabel(p.text("与" + bot.displayName(chinese: p.chinese) + "新建会话", "New conversation with " + bot.displayName(chinese: p.chinese)))
                .accessibilityIdentifier("skiff-compose-" + bot.id)
            }
            .frame(minHeight: 48)

            if !entries.isEmpty {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(entries) { entry in
                        switch entry {
                        case .conversation(let c):
                            let isSelected = selectedSession == c.id
                            let status = SidebarSessionStatus.resolve(c, collaborations: w.collaborations)
                            target(bot.id, conversation: c.id) {
                                SidebarSessionLabel(conversation: c, status: status, selected: isSelected, compact: embeddedSidebar)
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
                .padding(.leading, avatarSize / 2 + SidebarGeometry.guideGap)
                .overlay(alignment: .leading) {
                    SkiffHairlineDivider(vertical: true, color: SkiffTheme.sidebarGuide)
                        .padding(.leading, avatarSize / 2 - SkiffTheme.hairline / 2)
                        .allowsHitTesting(false)
                }
                .padding(.bottom, 6)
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
        case .nodes: w.visibleNodes.contains { includes($0.localizedDisplayName(chinese: p.chinese) + " " + $0.name + " " + $0.node_id) }
        case .skills: w.skills.contains { $0.matches(search) }
        default: true
        }
    }
    private func includes(_ value: String) -> Bool { search.isEmpty || value.localizedCaseInsensitiveContains(search) }
    private func add(_ type: NewRecord, title: String) -> some View {
        SkiffIconButton(symbol: "plus", label: title, size: 16, hitSize: SidebarGeometry.controlWidth) {
            newRecord = type
        }
        .disabled(state.busy)
        .accessibilityIdentifier("skiff-add-" + type.rawValue)
    }
    private func nodeTarget(_ node: Node) -> some View {
        let isSelected = selected == node.id
        return Button { open(Destination(id: node.id, conversation: nil)) } label: {
            NodeListRow(node: node, compact: embeddedSidebar)
                .padding(.horizontal, 10)
                .padding(.vertical, 10)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .background(isSelected ? SkiffTheme.selectionBg : Color.clear,
                            in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                .contentShape(RoundedRectangle(cornerRadius: 7, style: .continuous))
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-node-row-" + node.id)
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
        let personal = w.personalTasks.filter { $0.matches(search) }
        if cards.isEmpty && personal.isEmpty {
            SkiffEmptyState(title: search.isEmpty ? p.text("暂无项目", "No projects") : p.text("未找到匹配项目", "No matching projects"),
                            subtitle: search.isEmpty ? nil : search,
                            symbol: search.isEmpty ? "folder" : "magnifyingglass")
        } else {
            GeometryReader { bounds in
                let gap: CGFloat = tabletRoot ? 16 : 12
                let count = UIDevice.current.userInterfaceIdiom == .phone ? 1 : ProjectCardData.columns(width: bounds.size.width)
                ScrollView {
                    LazyVStack(spacing: gap) {
                        if !personal.isEmpty {
                            Text(p.text("个人任务", "Personal tasks"))
                                .font(.subheadline.weight(.semibold)).foregroundStyle(SkiffTheme.ink)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .accessibilityIdentifier("skiff-personal-tasks")
                            ForEach(personal) { task in ProjectTaskCardView(task: task) }
                        }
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
                SessionStatusRing(status: .running)
            case "needs-you":
                SessionStatusRing(status: .needsYou)
            case "blocked":
                Image(systemName: "minus.circle")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(SkiffTheme.amber)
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
                        .overlay {
                            RoundedRectangle(cornerRadius: 6, style: .continuous)
                                .strokeBorder(SkiffTheme.line.opacity(0.7), lineWidth: 1)
                                .allowsHitTesting(false)
                        }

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
    let task: ProjectTask
    @State private var title: String
    @State private var summary: String
    @State private var saving = false
    @State private var errorText = ""

    init(task: ProjectTask) {
        self.task = task
        _title = State(initialValue: task.title)
        _summary = State(initialValue: task.summary)
    }

    private var canSave: Bool {
        let cleanTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return !saving && !cleanTitle.isEmpty && cleanTitle.unicodeScalars.count <= 120 && summary.unicodeScalars.count <= 4000
    }

    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(title: p.text("编辑任务", "Edit task"), leading: {
                Button(p.text("取消", "Cancel")) { dismiss() }
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.muted)
                    .disabled(saving)
            }, trailing: {
                Button(p.text("保存", "Save")) {
                    guard canSave else { return }
                    saving = true
                    errorText = ""
                    Task {
                        let err = await state.editProjectTask(task.id, title: title, summary: summary)
                        saving = false
                        if let err { errorText = err } else { dismiss() }
                    }
                }
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(canSave ? SkiffTheme.accentText : SkiffTheme.weak)
                .disabled(!canSave)
                .accessibilityIdentifier("skiff-task-edit-save")
            })

            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    VStack(alignment: .leading, spacing: 6) {
                        SkiffFieldLabel(p.text("标题", "Title"))
                        SkiffTextField(placeholder: p.text("任务标题", "Task title"), text: $title)
                            .accessibilityIdentifier("skiff-task-edit-title")
                    }
                    VStack(alignment: .leading, spacing: 6) {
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
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .presentationDetents([.medium])
    }
}

struct ProjectTaskTitle: View {
    let task: ProjectTask
    var body: some View {
        HStack(spacing: 5) {
            if !task.code.isEmpty {
                Text(task.code)
                    .font(.system(size: 11, weight: .medium, design: .monospaced))
                    .foregroundStyle(SkiffTheme.muted)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 2)
                    .linearPanel(SkiffTheme.selected, radius: 4)
            }
            Text(task.title)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(SkiffTheme.ink)
                .lineLimit(2)
                .multilineTextAlignment(.leading)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct ProjectTaskCardView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let task: ProjectTask
    var compact: Bool = false
    var highlighted = false

    @State private var editing = false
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

    private var headContent: some View {
        HStack(alignment: .top, spacing: 8) {
            ProjectTaskStatusIcon(status: task.status)
                .padding(.top, 2)
            VStack(alignment: .leading, spacing: 3) {
                ProjectTaskTitle(task: task)
                Text([p.taskStatus(task.status), memberName].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(SkiffTheme.weak)
                    .lineLimit(1)
                if !task.displaySummary.isEmpty {
                    Text(task.displaySummary)
                        .font(.footnote)
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(compact ? 2 : 3)
                        .multilineTextAlignment(.leading)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .contentShape(Rectangle())
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .top, spacing: 6) {
                if canOpenSource {
                    Button {
                        Task { await state.openProjectTask(task) }
                    } label: { headContent.frame(minHeight: 44).contentShape(Rectangle()) }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-project-task-" + task.id)
                } else {
                    headContent
                        .accessibilityIdentifier("skiff-project-task-" + task.id)
                }

                if task.isPlanned && !compact {
                    Button {
                        errorText = ""
                        Task {
                            if let err = await state.startProjectTask(task.id) { errorText = err }
                        }
                    } label: {
                        Text(p.text("开始执行", "Start task"))
                            .font(.system(size: 12, weight: .medium))
                            .foregroundStyle(SkiffTheme.accentText)
                            .lineLimit(1)
                            .fixedSize(horizontal: true, vertical: false)
                            .frame(minHeight: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(inFlight)
                    .accessibilityIdentifier("skiff-project-task-start-" + task.id)
                }

                Menu {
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
                                if let err = await state.completeProjectTask(task.id) { errorText = err }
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
                            confirmingCancel = true
                        } label: {
                            Label(p.text("取消任务", "Cancel task"), systemImage: "xmark.circle")
                        }
                    } else {
                        Button {
                            errorText = ""
                            Task {
                                if let err = await state.reopenProjectTask(task.id) { errorText = err }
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

            if !task.activities.isEmpty {
                ProjectActivityListView(activities: task.activities, clickable: true)
                    .padding(.leading, 22)
            }

            if !errorText.isEmpty {
                Text(errorText)
                    .font(.footnote)
                    .foregroundStyle(SkiffTheme.danger)
                    .padding(.leading, 22)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .linearPanel(SkiffTheme.canvas, radius: 9, border: highlighted ? SkiffTheme.accentText : SkiffTheme.line)
        .sheet(isPresented: $editing) {
            ProjectTaskEditSheet(task: task)
        }
        .alert(p.text("取消任务？", "Cancel task?"), isPresented: $confirmingCancel) {
            Button(p.text("返回", "Go back"), role: .cancel) {}
            Button(p.text("取消任务", "Cancel task"), role: .destructive) {
                errorText = ""
                Task {
                    if let err = await state.cancelProjectTask(task.id) { errorText = err }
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

    @State private var creating = false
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

            if !visibleTasks.isEmpty {
                if !compact { SkiffSectionHeader(ProjectTaskFilter.inProgress.label(p)) }
                ForEach(visibleTasks) { task in card(task) }
            }

            if !compact {
                SkiffSectionHeader(p.text("计划中", "Planned")) {
                    Button {
                        creating = true
                    } label: {
                        Label(p.text("新建计划", "New plan"), systemImage: "plus")
                            .font(.system(size: 12.5, weight: .medium))
                            .foregroundStyle(SkiffTheme.accentText)
                            .frame(minHeight: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-new-plan-" + project.id)
                }
                ForEach(planned) { task in card(task) }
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
        .sheet(isPresented: $creating) { NewProjectPlanView(projectID: project.id) }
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

private struct NewProjectPlanView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let projectID: String?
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
            SkiffSheetHeader(title: projectID == nil ? p.text("新建个人任务", "New personal task") : p.text("新建计划", "New plan"), leading: {
                Button(p.text("取消", "Cancel")) { dismiss() }
                    .foregroundStyle(SkiffTheme.muted)
                    .disabled(saving)
            }, trailing: {
                Button(p.text("新建", "Create")) {
                    guard canSave else { return }
                    saving = true
                    Task {
                        errorText = await state.createProjectTask(projectID, title: title, description: description)
                        saving = false
                        if errorText == nil { dismiss() }
                    }
                }
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(canSave ? SkiffTheme.accentText : SkiffTheme.weak)
                .disabled(!canSave)
                .accessibilityIdentifier("skiff-new-plan-save")
            })
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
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
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(saving)
    }
}

private struct AllProjectTasksView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let open: (ProjectTask) -> Void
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
            SkiffSheetHeader(title: p.text("任务", "Tasks"), leading: {
                Button(p.text("关闭", "Close")) { dismiss() }
                    .foregroundStyle(SkiffTheme.muted)
            }, trailing: {
                Menu {
                    ForEach(ProjectTaskFilter.allCases) { selection in
                        Button {
                            if selection != filter { remote = nil; failed = false; filter = selection }
                        } label: {
                            if filter == selection { Label(selection.label(p), systemImage: "checkmark") }
                            else { Text(selection.label(p)) }
                        }
                    }
                } label: {
                    Label(filter.label(p), systemImage: "chevron.down")
                        .font(.system(size: 12.5, weight: .medium))
                        .foregroundStyle(SkiffTheme.accentText)
                }
                .accessibilityIdentifier("skiff-project-task-filter")
            })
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
                    LazyVStack(spacing: 6) {
                        ForEach(rows) { task in
                            if task.project_id == nil {
                                ProjectTaskCardView(task: task)
                            } else {
                                Button { open(task) } label: {
                                    HStack(spacing: 8) {
                                        ProjectTaskStatusIcon(status: task.status)
                                        VStack(alignment: .leading, spacing: 3) {
                                            ProjectTaskTitle(task: task)
                                            Text([p.taskStatus(task.status), state.workspace.projects.first { $0.id == task.project_id }?.name ?? task.project_name ?? ""]
                                                .filter { !$0.isEmpty }.joined(separator: " · "))
                                                .font(.system(size: 11.5))
                                                .foregroundStyle(SkiffTheme.muted)
                                                .lineLimit(1)
                                        }
                                        Image(systemName: "chevron.right")
                                            .font(.system(size: 11, weight: .semibold))
                                            .foregroundStyle(SkiffTheme.weak)
                                    }
                                    .padding(10)
                                    .linearPanel(SkiffTheme.card, radius: 8)
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("skiff-tasks-result-" + task.id)
                            }
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.bottom, 14)
                }
                .scrollDismissesKeyboard(.interactively)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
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

struct MemberAvatar: View {
    let bot: Bot
    var size: CGFloat = 42
    var selected = false
    var body: some View {
        BotAvatar(avatarID: bot.softAvatarID, size: size, selected: selected)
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
    var selected = false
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
        .background(selected ? SkiffTheme.paiAvatarSelected : SkiffTheme.paiAvatar)
        .clipShape(RoundedRectangle(cornerRadius: size * 0.24, style: .continuous))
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

struct SidebarSessionLabel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var conversation: Conversation
    var status: SessionRingState
    var selected = false
    var compact = false

    var body: some View {
        let highlighted = selected || status != .completedRead
        HStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 5) {
                    ConversationPreview(conversation: conversation)
                        .font((compact ? Font.footnote : .subheadline).weight(selected ? .semibold : (highlighted ? .medium : .regular)))
                        .foregroundStyle(highlighted ? SkiffTheme.ink : SkiffTheme.muted)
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
            case .me, .search, .schedules: unavailable
            }
        }
        .onChange(of: state.workspace.skills.map(\.id)) { _, ids in
            if area == .skills && !ids.contains(id) { dismiss() }
        }
    }
    private var unavailable: some View {
        VStack(spacing: 0) {
            if showsBackButton {
                SkiffTopBar(leading: {
                    SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back")) { dismiss() }
                        .accessibilityIdentifier("skiff-nav-back")
                })
            }
            SkiffEmptyState(title: p.text("该记录已不存在", "This record is no longer available"), symbol: area.emptyStateSymbol)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
    }
}

struct ItemDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    var item: Item
    private var current: Item? { state.workspace.items.first { $0.id == item.id } }
    @State private var decision = ""
    @State private var cancel = false

    var body: some View {
        VStack(spacing: 0) {
            SkiffTopBar(leading: {
                SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back")) { dismiss() }
                    .accessibilityIdentifier("skiff-nav-back")
            }, center: {
                Text(p.text("待确认事项", "Decision"))
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
            })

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
                                SkiffLabeledValueRow(label: p.text("状态", "Status"), value: p.status(item.status))
                                if let project = state.workspace.projects.first(where: { $0.id == item.project_id }) {
                                    SkiffHairlineDivider()
                                    SkiffLabeledValueRow(label: p.text("项目", "Project"), value: project.name)
                                }
                            }
                        }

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
                                SkiffSecondaryButton(title: p.text("已阻塞", "Blocked"), fullWidth: true, compact: true) { update("blocked") }
                            }
                            Button { cancel = true } label: {
                                Text(p.text("取消事项", "Cancel item"))
                            }
                            .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: false))
                        }
                        .disabled(state.busy)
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
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
        .confirmationDialog(p.text("取消此事项？", "Cancel this item?"), isPresented: $cancel) {
            Button(p.text("确认取消", "Cancel item"), role: .destructive) {
                Task { if let current, await state.updateItem(current, status: current.status, cancel: true) { dismiss() } }
            }
            Button(p.text("保留", "Keep"), role: .cancel) {}
        }
    }
    private func update(_ status: String, defaultDecision: String = "") {
        Task { if let current, await state.updateItem(current, status: status, decision: decision.isEmpty ? defaultDecision : decision) { dismiss() } }
    }
}
