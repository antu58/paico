import SwiftUI

enum SearchScope: String, CaseIterable, Hashable {
    case all, messages, sessions, projects
    @MainActor func label(_ p: Preferences) -> String {
        switch self {
        case .all: p.text("全部", "All")
        case .messages: p.text("消息", "Messages")
        case .sessions: p.text("会话", "Chats")
        case .projects: p.text("项目", "Projects")
        }
    }
}

enum SearchChannel: String, CaseIterable, Hashable {
    case all, manual, feishu, wechat, webhook
    @MainActor func label(_ p: Preferences) -> String {
        switch self {
        case .all: p.text("全部渠道", "All channels")
        case .manual: p.text("工作台", "Workbench")
        case .feishu: p.text("飞书", "Feishu")
        case .wechat: p.text("企业微信", "WeCom")
        case .webhook: "Webhook"
        }
    }
}

struct SearchRequest: Hashable {
    var query: String
    var scope = SearchScope.all
    var botID: String? = nil
    var channel = SearchChannel.all
    var limit = 20
    var trimmed: String {
        let scalars = query.unicodeScalars
        guard let first = scalars.firstIndex(where: { !$0.properties.isWhitespace }),
              let last = scalars.lastIndex(where: { !$0.properties.isWhitespace }) else { return "" }
        return String(String.UnicodeScalarView(scalars[first...last]))
    }
    var valid: Bool { (1...200).contains(trimmed.unicodeScalars.count) && !trimmed.unicodeScalars.contains("\0") && (1...50).contains(limit) }
    var terms: [String] { trimmed.unicodeScalars.split(whereSeparator: { $0.properties.isWhitespace }).map { String(String.UnicodeScalarView($0)) } }
    // String's default equality normalizes canonically equivalent text.
    // A literal code-point query must retain the original scalar sequence.
    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.query.utf8.elementsEqual(rhs.query.utf8) && lhs.scope == rhs.scope &&
        lhs.botID == rhs.botID && lhs.channel == rhs.channel && lhs.limit == rhs.limit
    }
    func hash(into hasher: inout Hasher) {
        for byte in query.utf8 { hasher.combine(byte) }
        hasher.combine(scope); hasher.combine(botID); hasher.combine(channel); hasher.combine(limit)
    }
    var path: String {
        var fields = ["q": trimmed, "scope": scope.rawValue, "limit": String(limit)]
        if let botID, !botID.isEmpty { fields["bot_id"] = botID }
        if channel != .all { fields["connector_kind"] = channel.rawValue }
        return Repository.base + "/search?" + HTTPClient.form(fields)
    }
}

struct SearchRange: Codable, Equatable {
    let start: Int
    let end: Int

    // A malformed element must not make the rest of a response unusable.
    init(start: Int, end: Int) { self.start = start; self.end = end }
    init(from decoder: Decoder) throws {
        let box = try? decoder.container(keyedBy: CodingKeys.self)
        start = (try? box?.decode(Int.self, forKey: .start)) ?? -1
        end = (try? box?.decode(Int.self, forKey: .end)) ?? -1
    }
}

struct SearchTextPiece: Equatable {
    let text: String
    let matched: Bool
}

func searchTextPieces(_ text: String, ranges: [SearchRange]) -> [SearchTextPiece] {
    let scalars = Array(text.unicodeScalars)
    var position = 0
    var parts: [SearchTextPiece] = []
    func piece(_ start: Int, _ end: Int, matched: Bool) -> SearchTextPiece {
        .init(text: String(String.UnicodeScalarView(scalars[start..<end])), matched: matched)
    }
    for range in ranges {
        guard range.start >= position, range.end > range.start, range.end <= scalars.count else {
            return [.init(text: text, matched: false)]
        }
        if position < range.start { parts.append(piece(position, range.start, matched: false)) }
        parts.append(piece(range.start, range.end, matched: true))
        position = range.end
    }
    if position < scalars.count { parts.append(piece(position, scalars.count, matched: false)) }
    return parts
}

struct SearchMessage: Codable, Identifiable {
    var id: String { message_id }
    var message_id: String
    var session_id: String
    var session_title: String
    var bot_id: String
    var bot_name: String
    var role: String
    var connector_kind: ConnectorKind?
    var closed_at: String?
    var snippet: String
    var highlights: [SearchRange]
    var created_at: String
}

struct SearchSession: Codable, Identifiable {
    var id: String { session_id }
    var session_id: String
    var title: String
    var bot_id: String
    var bot_name: String
    var connector_kind: ConnectorKind?
    var closed_at: String?
    var last_message_preview: String
    var last_message_at: String
    var highlights: [SearchRange]
}

struct SearchProject: Codable, Identifiable {
    enum Kind: String, Codable, Hashable { case project, group }
    var kind: Kind
    var id: String
    var code: String
    var name: String
    var description: String
    var matched_field: String
    var snippet: String
    var highlights: [SearchRange]
    var updated_at: String
    var key: String { kind.rawValue + ":" + id }
    var target: SearchTarget {
        let prefix = String(snippet.prefix(while: { $0 != " " }))
        if kind == .project, matched_field == "task_code", validTaskCode(prefix) {
            return .projectTask(projectID: id, code: prefix)
        }
        return .project(kind: kind, id: id)
    }
    @MainActor func fieldLabel(_ p: Preferences) -> String {
        switch matched_field {
        case "code": p.text("编号", "Code")
        case "task_code": p.text("任务编号", "Task code")
        case "name": p.text("名称", "Name")
        case "description": p.text("简介", "Description")
        default: p.text("共享档案", "Shared notes")
        }
    }
}

struct SearchResponse: Codable {
    var query: String
    var terms: [String]
    var scope: String
    var messages: [SearchMessage] = []
    var sessions: [SearchSession] = []
    var projects: [SearchProject] = []
    var counts: [String: Int] = ["messages": 0, "sessions": 0, "projects": 0]
    var has_more: [String: Bool] = ["messages": false, "sessions": false, "projects": false]
    var total: Int { counts.values.reduce(0, +) }
}

enum SearchTarget: Hashable {
    case conversation(botID: String, sessionID: String, messageID: String?)
    case project(kind: SearchProject.Kind, id: String)
    case projectTask(projectID: String, code: String)
}
func validTaskCode(_ value: String) -> Bool {
    let bytes = value.utf8
    guard bytes.count > 2, bytes.first == 84 || bytes.first == 116, bytes.dropFirst().first == 45 else { return false }
    return bytes.dropFirst(2).allSatisfy { (48...57).contains($0) }
}
struct SearchMessageJump: Hashable {
    let sessionID: String
    let messageID: String
    let requestID = UUID()
}

// Preview runs the same literal AND, field precedence, ranking and bounded
// scalar excerpt contract against live preview state (not a canned response).
enum PreviewWorkspaceSearch {
    private static func folded(_ scalars: [Unicode.Scalar]) -> [Unicode.Scalar] {
        scalars.map { String($0).lowercased().unicodeScalars.first ?? $0 }
    }
    private static func positions(_ text: [Unicode.Scalar], _ term: [Unicode.Scalar]) -> [Int] {
        guard !term.isEmpty, term.count <= text.count else { return [] }
        return (0...(text.count - term.count)).filter { text[$0..<($0 + term.count)].elementsEqual(term) }
    }
    private static func folded(_ text: String) -> [Unicode.Scalar] {
        folded(Array(text.replacingOccurrences(of: "[已脱敏]", with: "\0\0\0\0\0").unicodeScalars))
    }
    private static func includes(_ text: String, _ term: String) -> Bool { !positions(folded(text), folded(term)).isEmpty }
    private static func matches(_ text: String, _ terms: [String]) -> Bool { terms.allSatisfy { includes(text, $0) } }
    static func excerpt(_ text: String, terms: [String], bounded: Bool = true) -> (String, [SearchRange]) {
        let raw = Array(text.unicodeScalars)
        let lower = folded(text)
        let ranges = terms.flatMap { term -> [SearchRange] in
            let needle = folded(term)
            return positions(lower, needle).map { .init(start: $0, end: $0 + needle.count) }
        }.sorted { ($0.start, -$0.end) < ($1.start, -$1.end) }
        var start = 0
        var end = raw.count
        if bounded, raw.count > 160 {
            let first = ranges.first ?? .init(start: 0, end: 0)
            start = min(max(0, first.start - max(0, min(48, 158 - (first.end - first.start)))), raw.count - 158)
            end = start + 158
        }
        let offset = start > 0 ? 1 : 0
        var merged: [SearchRange] = []
        for range in ranges where range.start < end && range.end > start {
            let next = SearchRange(start: max(range.start, start) - start + offset, end: min(range.end, end) - start + offset)
            if let last = merged.last, next.start < last.end {
                merged[merged.count - 1] = .init(start: last.start, end: max(last.end, next.end))
            } else { merged.append(next) }
        }
        let snippet = (offset > 0 ? "…" : "") + String(String.UnicodeScalarView(raw[start..<end])) + (end < raw.count ? "…" : "")
        return (snippet, merged)
    }

    private static func sorted<T>(_ items: [(Int, String, String, T)]) -> [T] {
        items.sorted {
            if $0.0 != $1.0 { return $0.0 < $1.0 }
            let left = Conversation.parseDate($0.1), right = Conversation.parseDate($1.1)
            if left != right { return left > right }
            return $0.2 < $1.2
        }.map(\.3)
    }
    @MainActor static func search(_ request: SearchRequest, workspace: Workspace, sessions: [Conversation], chinese: Bool) -> SearchResponse {
        let terms = request.terms
        var out = SearchResponse(query: request.trimmed, terms: terms, scope: request.scope.rawValue)
        guard request.valid else { return out }
        let phrase = request.trimmed
        let bots = workspace.bots.filter { $0.deleting_at == nil }
        let members = Dictionary(uniqueKeysWithValues: bots.map { ($0.id, $0.displayName(chinese: chinese)) })
        let list = sessions.filter { s in
            s.deleting_at == nil && members[s.botID] != nil && (request.botID == nil || s.botID == request.botID) &&
            (request.channel == .all || (s.connector_kind?.rawValue ?? "manual") == request.channel.rawValue)
        }
        if request.scope == .all || request.scope == .messages {
            var rows: [(Int, String, String, SearchMessage)] = []
            for s in list {
                for message in s.realMessages where matches(message.content, terms) {
                    let (snippet, ranges) = excerpt(message.content, terms: terms)
                    let date = message.created_at ?? s.last_message_at ?? s.created_at ?? ""
                    rows.append((includes(message.content, phrase) ? 0 : 1, date, message.id,
                        .init(message_id: message.id, session_id: s.id, session_title: s.title, bot_id: s.botID,
                              bot_name: members[s.botID] ?? "", role: message.role, connector_kind: s.connector_kind,
                              closed_at: s.closed_at, snippet: snippet, highlights: ranges, created_at: date)))
                }
            }
            out.counts["messages"] = rows.count
            out.messages = Array(sorted(rows).prefix(request.limit))
        }
        if request.scope == .all || request.scope == .sessions {
            let rows: [(Int, String, String, SearchSession)] = list.filter { matches($0.title, terms) }.map { s in
                let rank = folded(s.title).starts(with: folded(phrase)) ? 0 : includes(s.title, phrase) ? 1 : 2
                let date = s.last_message_at ?? s.created_at ?? ""
                let preview = s.last_message_preview ?? s.realMessages.last?.content ?? ""
                return (rank, date, s.id, .init(session_id: s.id, title: s.title, bot_id: s.botID, bot_name: members[s.botID] ?? "",
                    connector_kind: s.connector_kind, closed_at: s.closed_at,
                    last_message_preview: String(String.UnicodeScalarView(preview.unicodeScalars.prefix(160))),
                    last_message_at: date, highlights: excerpt(s.title, terms: terms, bounded: false).1))
            }
            out.counts["sessions"] = rows.count
            out.sessions = Array(sorted(rows).prefix(request.limit))
        }
        if request.scope == .all || request.scope == .projects {
            var rows: [(Int, String, String, SearchProject)] = []
            let matchingProjects = Set((workspace.activeTaskRows + workspace.projectTaskHistory.values.flatMap { $0 })
                .filter { $0.bot_id == request.botID }.compactMap(\.project_id))
            func append(kind: SearchProject.Kind, id: String, code: String?, name: String, description: String, note: String?, date: String?, projectIDs: [String]) {
                if let bot = request.botID, members[bot] == nil || matchingProjects.isDisjoint(with: projectIDs) { return }
                let fields = [code ?? "", name, description, note ?? ""]
                guard matches(fields.joined(separator: "\n"), terms) else { return }
                let exact = fields.prefix(2).firstIndex { folded($0) == folded(phrase) }
                guard let index = exact ?? fields.firstIndex(where: { field in terms.contains(where: { includes(field, $0) }) }) else { return }
                let rank = exact != nil ? 0 : max(1, index)
                let (snippet, ranges) = excerpt(fields[index], terms: terms)
                rows.append((rank, date ?? "", id + ":" + kind.rawValue,
                             .init(kind: kind, id: id, code: code ?? "", name: name, description: description,
                                   matched_field: ["code","name","description","context_note"][index], snippet: snippet,
                                   highlights: ranges, updated_at: date ?? "")))
            }
            for project in workspace.projects {
                let tasks = workspace.activeTasks(for: project) + (workspace.projectTaskHistory[project.id] ?? [])
                if validTaskCode(phrase), let match = tasks.first(where: {
                    $0.code.lowercased() == phrase.lowercased() && (request.botID == nil || $0.bot_id == request.botID)
                }) {
                    let (snippet, ranges) = excerpt(match.code + " " + match.title, terms: terms)
                    rows.append((0, match.updated_at, project.id + ":project",
                        .init(kind: .project, id: project.id, code: project.code ?? "", name: project.name,
                              description: project.description, matched_field: "task_code", snippet: snippet,
                              highlights: ranges, updated_at: match.updated_at)))
                    continue
                }
                append(kind: .project, id: project.id, code: project.code, name: project.name, description: project.description,
                       note: project.context_note, date: project.created_at, projectIDs: [project.id])
            }
            for group in workspace.groups {
                let children = workspace.projects.filter { $0.group_id == group.id }.map(\.id)
                append(kind: .group, id: group.id, code: group.code, name: group.name, description: group.description,
                       note: group.context_note, date: group.updated_at ?? group.created_at, projectIDs: children)
            }
            out.counts["projects"] = rows.count
            out.projects = Array(sorted(rows).prefix(request.limit))
        }
        for (scope, count) in [("messages", out.messages.count), ("sessions", out.sessions.count), ("projects", out.projects.count)] {
            out.has_more[scope] = (out.counts[scope] ?? 0) > count
        }
        return out
    }
}

struct GlobalSearchButton: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var railStyle = false
    var body: some View {
        Button { state.showsGlobalSearch.toggle() } label: {
            if railStyle {
                Area.search.icon.image()
                    .foregroundStyle(state.showsGlobalSearch ? SkiffTheme.ink : SkiffTheme.muted)
                    .frame(width: 34, height: 34)
                    .background(state.showsGlobalSearch ? SkiffTheme.selected : Color.clear,
                                in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            } else {
                Area.search.icon.image(size: 18)
                    .foregroundStyle(SkiffTheme.muted)
                    .frame(width: 32, height: 32)
                    .frame(minWidth: 44, minHeight: 44)
                    .contentShape(Rectangle())
            }
        }
        .buttonStyle(.plain)
        .keyboardShortcut("k", modifiers: .command)
        .accessibilityLabel(p.text("全局搜索", "Search workspace"))
        .accessibilityIdentifier("skiff-global-search")
    }
}

struct WorkspaceSearchState {
    var request = SearchRequest(query: "")
    var anchor: String?
    var sheetPosition: CGFloat = 0
}

extension SearchRequest {
    var filtered: Bool { scope != .all || botID != nil || channel != .all }

    // All returns the same per-group limit, plus complete counts. A scope change only selects a group.
    var grouped: SearchRequest { SearchRequest(query: query, botID: botID, channel: channel, limit: limit) }
}

extension SearchResponse {
    func count(_ scope: SearchScope) -> Int {
        scope == .all ? total : counts[scope.rawValue] ?? 0
    }
}

struct GlobalSearchContent: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @Binding var search: WorkspaceSearchState
    var embedded: Bool
    var onOpen: (SearchTarget) -> Void
    @State private var editing = false
    @State private var draft = SearchRequest(query: "")
    @State private var result: SearchResponse?
    @State private var responseJob: Job?
    @State private var retry = 0
    @State private var opening: Selection?
    @State private var openError: String?
    @FocusState private var searchFocused: Bool
    // Track geometry without invalidating the whole result list for every pixel.
    private final class ReadingPosition { var ratio: CGFloat = 0 }
    @State private var reading = ReadingPosition()

    private struct Job: Hashable { var owner: String?; var request: SearchRequest; var retry: Int }
    private struct Selection: Hashable { var target: SearchTarget; var job: Job }
    private var request: SearchRequest { search.request }
    private var job: Job { .init(owner: state.workspace.account?.user_id, request: request.grouped, retry: retry) }
    private var currentResult: SearchResponse? { responseJob == job ? result : nil }
    private var selectableMembers: [Bot] { state.workspace.orderedMembers.filter { $0.deleting_at == nil } }
    private var scope: SearchScope { request.scope }
    private var filterLabel: String { p.text("筛选", "Filter") }
    private var clearLabel: String { p.text("清除筛选", "Clear filters") }

    var body: some View {
        GeometryReader { pane in
            // Keep at least one result readable when the software keyboard compresses a small window.
            let hasRanges = pane.size.height >= 220 && (currentResult?.total ?? 0) > 0
            let showScope = scope != .all && !hasRanges
            VStack(spacing: 0) {
                WorkspaceSearchField(placeholder: p.text("搜索消息、会话、项目", "Search messages, chats, projects"),
                                     query: $search.request.query, focused: $searchFocused)
                if pane.size.height >= 150 && (request.botID != nil || request.channel != .all || showScope) {
                    appliedFilters(showScope: showScope)
                }
                if hasRanges, let response = currentResult { ranges(response) }
                content.frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .navigationTitle(embedded ? Area.search.label(p) : p.text("全局搜索", "Search workspace"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    searchFocused = false
                    draft = request
                    editing = true
                } label: {
                    Image(systemName: "slider.horizontal.3")
                        .foregroundStyle(request.filtered ? SkiffTheme.accentText : SkiffTheme.ink)
                }
                .accessibilityLabel(filterLabel)
                .accessibilityValue(request.filtered ? p.text("已筛选", "Filters applied") : p.text("未筛选", "No filters"))
                .accessibilityIdentifier("skiff-search-filter")
            }
            if embedded {
                ToolbarItem(placement: .topBarTrailing) { NotificationBell() }
            } else {
                ToolbarItem(placement: .topBarTrailing) {
                    SkiffSheetButton(.close) { dismiss() }
                        .keyboardShortcut("k", modifiers: .command)
                        .accessibilityIdentifier("skiff-search-close")
                }
            }
        }
        .sheet(isPresented: $editing) { filterSheet }
        .alert(p.text("无法打开", "Couldn't open"), isPresented: Binding(
            get: { openError != nil }, set: { if !$0 { openError = nil } }
        )) { Button(p.text("知道了", "OK"), role: .cancel) { openError = nil } }
        message: { Text(openError ?? "") }
        .onAppear { if !embedded && request.query.isEmpty { searchFocused = true } }
        .onChange(of: request) { _, _ in opening = nil; search.anchor = nil; search.sheetPosition = 0 }
        .onChange(of: job.owner) { _, _ in
            editing = false
            draft = SearchRequest(query: "")
            openError = nil
            opening = nil
        }
        .onChange(of: selectableMembers.map(\.id), initial: true) { _, members in
            if let id = request.botID, !members.contains(id) { search.request.botID = nil }
            if let id = draft.botID, !members.contains(id) { draft.botID = nil }
        }
        .task(id: job) { await load(job) }
        .task(id: opening) {
            guard !Task.isCancelled, let selection = opening, selection.job == job else { return }
            do {
                try await state.prepareSearchTarget(selection.target)
                try Task.checkCancellation()
                guard opening == selection, selection.job == job else { return }
                searchFocused = false
                opening = nil
                onOpen(selection.target)
                if !embedded { dismiss() }
            } catch {
                guard !Task.isCancelled, opening == selection, selection.job == job else { return }
                opening = nil
                switch error {
                case SkiffError.http(404, _), SkiffError.http(403, _):
                    openError = p.text("该记录已不存在或不可访问，已刷新搜索。", "This result is no longer available. Search refreshed.")
                    retry += 1
                default:
                    openError = p.text("打开失败，请稍后重试。", "Couldn't open the result. Try again.")
                }
            }
        }
    }

    private var filterSheet: some View {
        NavigationStack {
            Form {
                Picker(p.text("范围", "Scope"), selection: $draft.scope) {
                    ForEach(SearchScope.allCases, id: \.self) { Text($0.label(p)).tag($0) }
                }.accessibilityIdentifier("skiff-search-scope")
                Picker(p.text("派派", "Pai"), selection: $draft.botID) {
                    Text(p.text("全部派派", "All Pais")).tag(String?.none)
                    ForEach(selectableMembers) { member in
                        Text(member.displayName(chinese: p.chinese)).tag(Optional(member.id))
                    }
                }.accessibilityIdentifier("skiff-search-member")
                Picker(p.text("渠道", "Channel"), selection: $draft.channel) {
                    ForEach(SearchChannel.allCases, id: \.self) { Text($0.label(p)).tag($0) }
                }.accessibilityIdentifier("skiff-search-channel")
                Button(p.text("重置", "Reset")) { draft = SearchRequest(query: request.query) }
                    .disabled(!draft.filtered)
            }
            .pickerStyle(.menu)
            .navigationTitle(filterLabel)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    SkiffSheetButton(.cancel) { editing = false }
                }
                ToolbarItem(placement: .confirmationAction) {
                    SkiffSheetButton(.confirm(p.text("应用", "Apply"))) {
                        search.request = draft
                        editing = false
                    }.accessibilityIdentifier("skiff-search-apply")
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func reset() { search.request = SearchRequest(query: request.query) }

    private func appliedFilters(showScope: Bool) -> some View {
        HStack(spacing: 4) {
            ScrollView(.horizontal) {
                HStack(spacing: 6) {
                    if showScope {
                        chip(scope.label(p), "scope") { search.request.scope = .all }
                    }
                    if let bot = selectableMembers.first(where: { $0.id == request.botID }) {
                        chip(bot.displayName(chinese: p.chinese), "member") { search.request.botID = nil }
                    }
                    if request.channel != .all {
                        chip(request.channel.label(p), "channel") { search.request.channel = .all }
                    }
                }
            }
            .scrollIndicators(.hidden)
            Button(action: reset) {
                Text(clearLabel).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted)
                    .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
            }
            .accessibilityIdentifier("skiff-search-reset")
        }
        .padding(.horizontal, 16)
    }

    private func chip(_ title: String, _ id: String, remove: @escaping () -> Void) -> some View {
        Button(action: remove) {
            HStack(spacing: 5) {
                Text(title).lineLimit(1).frame(maxWidth: 150)
                Image(systemName: "xmark").font(.system(size: 10, weight: .semibold))
            }
            .font(.system(size: 13, weight: .medium))
            .foregroundStyle(SkiffTheme.ink)
            .padding(.horizontal, 10).frame(height: 30)
            .background(SkiffTheme.selectionBg, in: RoundedRectangle(cornerRadius: 8))
            .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(p.text("移除\(title)", "Remove \(title)"))
        .accessibilityIdentifier("skiff-search-remove-" + id)
    }

    private func ranges(_ result: SearchResponse) -> some View {
        ScrollViewReader { scroll in
            ScrollView(.horizontal) {
                HStack(spacing: 2) {
                    ForEach(SearchScope.allCases, id: \.self) { item in
                        Button { search.request.scope = item } label: {
                            HStack(spacing: 4) {
                                Text(item.label(p)).font(.system(size: 14, weight: item == scope ? .semibold : .regular))
                                Text(String(result.count(item))).font(.system(size: 12).monospacedDigit())
                            }
                            .foregroundStyle(item == scope ? SkiffTheme.ink : SkiffTheme.muted)
                            .padding(.horizontal, 9).frame(height: 32)
                            .background(item == scope ? SkiffTheme.selectionBg : Color.clear, in: RoundedRectangle(cornerRadius: 8))
                            .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(item == scope ? .isSelected : [])
                        .accessibilityIdentifier("skiff-search-range-" + item.rawValue)
                    }
                }.padding(.horizontal, 16)
            }
            .scrollIndicators(.hidden)
            .onChange(of: scope, initial: true) { _, selected in scroll.scrollTo(selected) }
        }
    }

    @ViewBuilder private var content: some View {
        if request.trimmed.isEmpty {
            RiverEmptyState(scene: .lookout, title: p.text("想找什么？", "What are you looking for?"), focused: searchFocused)
        } else if !request.valid {
            SkiffEmptyState(title: p.text("请输入 1 至 200 个有效字符", "Enter 1–200 valid characters"), symbol: "text.magnifyingglass")
        } else if responseJob != job {
            ProgressView().tint(SkiffTheme.muted)
        } else if let result = currentResult {
            if result.count(scope) == 0 {
                RiverEmptyState(scene: .drift, title: request.filtered ? p.text("没有符合条件的结果", "No results match these filters")
                                : p.text("没有找到相关内容", "No results found"),
                                subtitle: request.filtered ? nil : p.text("换个关键词试试", "Try another keyword."),
                                focused: searchFocused)
            } else {
                results(result)
                    .disabled(opening != nil)
                    .overlay { if opening != nil { ProgressView() } }
            }
        } else {
            SkiffEmptyState(title: p.text("搜索失败", "Search failed"), symbol: "exclamationmark.circle") {
                SkiffSecondaryButton(title: p.text("重试", "Retry"), compact: true) { retry += 1 }
            }
        }
    }

    @ViewBuilder private func results(_ result: SearchResponse) -> some View {
        // Search requests twenty results per group. Lay out every target before restoring a sheet.
        let list = ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                if scope == .all || scope == .messages {
                    group(result, .messages, result.messages, id: \.id) { hit in
                        row(title: Text(hit.session_title), excerpt: highlighted(hit.snippet, hit.highlights),
                            source: source(hit.bot_name, hit.connector_kind, hit.closed_at),
                            date: hit.created_at, bot: hit.bot_id, fromUser: hit.role == "user")
                    } target: { .conversation(botID: $0.bot_id, sessionID: $0.session_id, messageID: $0.message_id) }
                }
                if scope == .all || scope == .sessions {
                    group(result, .sessions, result.sessions, id: \.id) { hit in
                        row(title: highlighted(hit.title, hit.highlights),
                            excerpt: hit.last_message_preview.isEmpty ? nil : Text(hit.last_message_preview),
                            source: source(hit.bot_name, hit.connector_kind, hit.closed_at),
                            date: hit.last_message_at, bot: hit.bot_id)
                    } target: { .conversation(botID: $0.bot_id, sessionID: $0.session_id, messageID: nil) }
                }
                if scope == .all || scope == .projects {
                    group(result, .projects, result.projects, id: \.key) { hit in
                        row(title: Text(hit.name), excerpt: highlighted(hit.snippet, hit.highlights),
                            source: hit.code + " · " + hit.fieldLabel(p), date: hit.updated_at)
                    } target: { $0.target }
                }
            }
            .scrollTargetLayout()
            .padding(.horizontal, 18)
            .padding(.bottom, 18)
            .onGeometryChange(for: CGFloat.self) { content in
                guard let viewport = content.bounds(of: .scrollView) else { return 0 }
                let distance = max(1, content.size.height - viewport.height)
                return min(1, max(0, viewport.minY / distance))
            } action: { reading.ratio = $0 }
        }
        .scrollDismissesKeyboard(.interactively)
        .accessibilityIdentifier("skiff-search-results")
        if embedded {
            list.scrollPosition(id: $search.anchor, anchor: .top)
        } else {
            list.defaultScrollAnchor(UnitPoint(x: 0.5, y: search.sheetPosition))
        }
    }

    @ViewBuilder private func group<Item: Identifiable, Content: View>(_ result: SearchResponse, _ kind: SearchScope,
        _ rows: [Item], id: KeyPath<Item, String>, @ViewBuilder content: @escaping (Item) -> Content,
        target: @escaping (Item) -> SearchTarget) -> some View where Item.ID == String {
        if !rows.isEmpty {
            if scope == .all {
                Text("\(kind.label(p))  \(result.count(kind))")
                    .font(.system(size: 13, weight: .medium)).foregroundStyle(SkiffTheme.muted)
                    .padding(.top, 16).padding(.bottom, 3).accessibilityAddTraits(.isHeader)
                    .id(kind.rawValue)
            }
            ForEach(rows, id: id) { hit in
                let key = kind.rawValue + hit[keyPath: id]
                Button {
                    if !embedded { search.sheetPosition = reading.ratio }
                    opening = Selection(target: target(hit), job: job)
                } label: { content(hit) }
                    .buttonStyle(.plain)
                    .overlay(alignment: .top) {
                        if hit[keyPath: id] != rows.first?[keyPath: id] { SkiffHairlineDivider().padding(.leading, 36) }
                    }
                    .accessibilityIdentifier("skiff-search-" + String(kind.rawValue.dropLast()) + "-" + hit.id)
                    .id(key)
            }
            if result.has_more[kind.rawValue] == true {
                Text(p.text("仅显示前 \(rows.count) 条，请缩小关键词", "Showing first \(rows.count). Refine your search."))
                    .font(.footnote).foregroundStyle(SkiffTheme.muted).padding(.vertical, 10)
            }
        }
    }

    private func source(_ name: String, _ kind: ConnectorKind?, _ closed: String?) -> String {
        let channel = kind.flatMap { SearchChannel(rawValue: $0.rawValue) } ?? .manual
        return name + " · " + channel.label(p) + (closed == nil ? "" : " · " + p.text("已关闭", "Closed"))
    }

    private func row(title: Text, excerpt: Text?, source: String, date: String, bot: String? = nil, fromUser: Bool = false) -> some View {
        HStack(alignment: .top, spacing: 12) {
            if let bot, let member = selectableMembers.first(where: { $0.id == bot }) {
                MemberAvatar(bot: member, size: 24).accessibilityHidden(true)
            } else {
                (bot == nil ? Area.projects : Area.bots).icon.image().foregroundStyle(SkiffTheme.muted)
                    .frame(width: 24, height: 24).accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 4) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    title.font(.system(size: 15, weight: .semibold))
                        .foregroundStyle(SkiffTheme.ink).lineLimit(2)
                    Spacer(minLength: 0)
                    let timestamp = Conversation.parseDate(date)
                    if timestamp != .distantPast {
                        Text(timestamp, format: Calendar.current.isDateInToday(timestamp)
                             ? .dateTime.hour().minute() : .dateTime.month().day())
                            .font(.system(size: 12)).foregroundStyle(SkiffTheme.muted).fixedSize()
                    }
                }
                if let excerpt {
                    (fromUser ? Text(p.text("你：", "You: ")) + excerpt : excerpt)
                        .font(.system(size: 14)).foregroundStyle(SkiffTheme.inkMuted).lineLimit(3)
                }
                Text(source).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted).lineLimit(2)
            }
        }
        .multilineTextAlignment(.leading)
        .padding(.vertical, 11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }

    private func highlighted(_ text: String, _ ranges: [SearchRange]) -> Text {
        searchTextPieces(text, ranges: ranges).reduce(Text(verbatim: "")) { combined, piece in
            let segment = Text(verbatim: piece.text)
            return combined + (piece.matched ? segment.bold().foregroundColor(SkiffTheme.accentText) : segment)
        }
    }

    private func load(_ job: Job) async {
        guard !Task.isCancelled, job == self.job else { return }
        if responseJob != job { result = nil; responseJob = nil }
        guard job.request.valid else { return }
        do {
            try await Task.sleep(for: .milliseconds(230))
            let response = try await state.searchWorkspace(job.request)
            guard !Task.isCancelled, job == self.job else { return }
            result = response
        } catch {
            guard !Task.isCancelled, job == self.job else { return }
            result = nil
        }
        responseJob = job
    }
}
