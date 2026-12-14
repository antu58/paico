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
            func append(kind: SearchProject.Kind, id: String, code: String?, name: String, description: String, note: String?, date: String?, botIDs: Set<String>) {
                if let bot = request.botID, members[bot] == nil || !botIDs.contains(bot) { return }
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
                let group = workspace.groups.first { $0.id == project.group_id }
                let inherited = group?.direct_bot_ids ?? group?.bot_ids ?? []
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
                       note: project.context_note, date: project.created_at, botIDs: Set(project.bot_ids + inherited))
            }
            for group in workspace.groups {
                let childIDs = workspace.projects.filter { $0.group_id == group.id }.flatMap(\.bot_ids)
                append(kind: .group, id: group.id, code: group.code, name: group.name, description: group.description,
                       note: group.context_note, date: group.updated_at ?? group.created_at, botIDs: Set((group.bot_ids ?? []) + childIDs))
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

struct GlobalSearchTabView: View {
    var onOpen: (SearchTarget) -> Void
    var body: some View {
        GlobalSearchContent(embedded: true, onOpen: onOpen)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("skiff-search-tab")
    }
}

struct GlobalSearchSheet: View {
    var onOpen: (SearchTarget) -> Void
    var body: some View {
        GlobalSearchContent(embedded: false, onOpen: onOpen)
            .presentationDetents([.large])
    }
}

private struct GlobalSearchContent: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    var embedded: Bool
    @State private var query = ""
    @State private var scope = SearchScope.all
    @State private var botID: String?
    @State private var channel = SearchChannel.all
    @State private var result: SearchResponse?
    @State private var responseJob: Job?
    @State private var loading = false
    @State private var failed = false
    @State private var retry = 0
    @State private var opening: Selection?
    @State private var openError: String?
    @FocusState private var searchFocused: Bool
    var onOpen: (SearchTarget) -> Void
    private struct Job: Hashable { var request: SearchRequest; var retry: Int }
    private struct Selection: Hashable { var target: SearchTarget; var job: Job }
    private var currentResult: SearchResponse? { responseJob == job ? result : nil }
    private var selectableMembers: [Bot] { state.workspace.orderedMembers.filter { $0.deleting_at == nil } }
    private var request: SearchRequest { .init(query: query, scope: scope, botID: botID, channel: channel) }
    private var job: Job { .init(request: request, retry: retry) }

    var body: some View {
        VStack(spacing: 0) {
            if embedded {
                SkiffTopBar(showsDivider: false, leading: {
                    Text(Area.search.label(p))
                        .font(.system(size: 17, weight: .semibold))
                        .foregroundStyle(SkiffTheme.ink)
                        .lineLimit(1)
                        .accessibilityIdentifier("skiff-workspace-title")
                }, trailing: {
                    NotificationBell()
                })
            } else {
                SkiffSheetHeader(title: p.text("全局搜索", "Search workspace"), leading: {
                    Button { dismiss() } label: {
                        Text(p.text("关闭", "Close"))
                            .frame(minWidth: 44, minHeight: 44)
                            .contentShape(Rectangle())
                    }
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.muted)
                        .keyboardShortcut("k", modifiers: .command)
                        .accessibilityIdentifier("skiff-search-close")
                })
            }

            VStack(spacing: 10) {
                HStack(spacing: 8) {
                    Image(systemName: "magnifyingglass")
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(SkiffTheme.muted)
                    TextField(p.text("搜索消息、会话、项目", "Search messages, chats, projects"), text: $query,
                              prompt: Text(p.text("搜索消息、会话、项目", "Search messages, chats, projects")).foregroundStyle(SkiffTheme.weak))
                        .font(.system(size: 15))
                        .foregroundStyle(SkiffTheme.ink)
                        .textFieldStyle(.plain)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .submitLabel(.search)
                        .focused($searchFocused)
                        .accessibilityIdentifier("skiff-search-input")
                    if !query.isEmpty {
                        Button { query = "" } label: {
                            Image(systemName: "xmark.circle.fill")
                                .font(.system(size: 14))
                                .foregroundStyle(SkiffTheme.weak)
                                .frame(width: 44, height: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(p.text("清除搜索", "Clear search"))
                        .accessibilityIdentifier("skiff-search-clear")
                    }
                }
                .padding(.leading, 12)
                .padding(.trailing, query.isEmpty ? 12 : 0)
                .frame(height: 44)
                .background(SkiffTheme.input, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                .overlay {
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(searchFocused ? SkiffTheme.lineStrong : SkiffTheme.line, lineWidth: 1)
                }

                filters
            }
            .padding(.horizontal, 16)
            .padding(.top, embedded ? 4 : 12)
            .padding(.bottom, 12)
            .background(SkiffTheme.canvas)

            SkiffHairlineDivider()

            content
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .alert(p.text("无法打开", "Couldn't open"), isPresented: Binding(
            get: { openError != nil }, set: { if !$0 { openError = nil } }
        )) { Button(p.text("知道了", "OK"), role: .cancel) { openError = nil } }
        message: { Text(openError ?? "") }
        .onAppear { if !embedded { searchFocused = true } }
        .onChange(of: job) { _, _ in opening = nil }
        .onChange(of: selectableMembers.map(\.id)) { _, members in
            if let botID, !members.contains(botID) { self.botID = nil }
        }
        .task(id: job) { await load(job) }
        .task(id: opening) {
            guard !Task.isCancelled, let selection = opening, selection.job == job else { return }
            let target = selection.target
            do {
                try await state.prepareSearchTarget(target)
                try Task.checkCancellation()
                guard opening == selection, selection.job == job else { return }
                searchFocused = false
                opening = nil
                onOpen(target)
                if !embedded { dismiss() }
            } catch {
                guard !Task.isCancelled, opening == selection, selection.job == job else { return }
                opening = nil
                switch error {
                case SkiffError.http(404, _), SkiffError.http(403, _):
                    openError = p.text("该记录已不存在或不可访问，已刷新搜索。", "This result is no longer available. Search refreshed.")
                    result = nil; retry += 1
                default:
                    openError = p.text("打开失败，请稍后重试。", "Couldn't open the result. Try again.")
                }
            }
        }
    }

    private var memberLabel: String {
        selectableMembers.first { $0.id == botID }?.displayName(chinese: p.chinese) ??
            p.text("全部派派", "All Pais")
    }
    private var filters: some View {
        HStack(spacing: 8) {
            filterMenu(scopeLabel(scope), title: p.text("范围", "Scope"), id: "skiff-search-scope") {
                Picker(p.text("范围", "Scope"), selection: $scope) {
                    ForEach(SearchScope.allCases, id: \.self) { item in
                        Text(scopeLabel(item)).tag(item)
                    }
                }
            }
            filterMenu(memberLabel, title: p.text("派派", "Pai"), id: "skiff-search-member") {
                Picker(p.text("派派", "Pai"), selection: $botID) {
                    Text(p.text("全部派派", "All Pais")).tag(String?.none)
                    ForEach(selectableMembers) { member in
                        Text(member.displayName(chinese: p.chinese)).tag(Optional(member.id))
                    }
                }
            }
            filterMenu(channel.label(p), title: p.text("渠道", "Channel"), id: "skiff-search-channel") {
                Picker(p.text("渠道", "Channel"), selection: $channel) {
                    ForEach(SearchChannel.allCases, id: \.self) { item in Text(item.label(p)).tag(item) }
                }
            }
            Spacer(minLength: 0)
        }
        .disabled(opening != nil)
    }

    private func filterMenu<Options: View>(_ value: String, title: String, id: String,
                                          @ViewBuilder options: () -> Options) -> some View {
        Menu(content: options) {
            HStack(spacing: 5) {
                Text(value)
                    .font(.system(size: 12.5, weight: .medium))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Image(systemName: "chevron.down")
                    .font(.system(size: 9.5, weight: .semibold))
                    .foregroundStyle(SkiffTheme.muted)
            }
            .padding(.horizontal, 10)
            .frame(height: 32)
            .linearPanel(SkiffTheme.card, radius: 7)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
        }
        .accessibilityLabel(title)
        .accessibilityValue(value)
        .accessibilityIdentifier(id)
    }

    private func scopeLabel(_ item: SearchScope) -> String {
        let label = item.label(p)
        guard let result = currentResult else { return label }
        if result.scope == "all" && item == .all { return "\(label) \(result.total)" }
        if item != .all && (result.scope == "all" || result.scope == item.rawValue) {
            return "\(label) \(result.counts[item.rawValue] ?? 0)"
        }
        return label
    }

    @ViewBuilder private var content: some View {
        if request.trimmed.isEmpty {
            SkiffEmptyState(title: p.text("输入关键词", "Enter a keyword"),
                            subtitle: p.text("搜索消息、会话、项目和共享信息", "Search messages, chats, projects and notes"),
                            symbol: "magnifyingglass")
        } else if !request.valid {
            SkiffEmptyState(title: p.text("关键词最多 200 个字符", "Use up to 200 characters"), symbol: "text.magnifyingglass")
        } else if opening != nil || loading {
            CenteredPanel { ProgressView().tint(SkiffTheme.muted) }
        } else if failed && responseJob == job {
            SkiffEmptyState(title: p.text("搜索失败", "Search failed"), symbol: "exclamationmark.circle") {
                SkiffSecondaryButton(title: p.text("重试", "Retry"), compact: true) { retry += 1 }
            }
        } else if let result = currentResult {
            if result.total == 0 {
                SkiffEmptyState(title: p.text("未找到结果", "No results"), symbol: "magnifyingglass")
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        if !result.messages.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                SkiffSectionHeader(scopeLabel(.messages))
                                SkiffGroupedCard {
                                    ForEach(Array(result.messages.enumerated()), id: \.element.id) { index, hit in
                                        if index > 0 { SkiffHairlineDivider() }
                                        Button {
                                            opening = .init(target: .conversation(botID: hit.bot_id, sessionID: hit.session_id, messageID: hit.message_id), job: job)
                                        } label: { messageRow(hit) }
                                            .buttonStyle(.plain)
                                            .accessibilityIdentifier("skiff-search-message-" + hit.id)
                                    }
                                    more(result, scope: .messages, count: result.messages.count)
                                }
                            }
                        }
                        if !result.sessions.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                SkiffSectionHeader(scopeLabel(.sessions))
                                SkiffGroupedCard {
                                    ForEach(Array(result.sessions.enumerated()), id: \.element.id) { index, hit in
                                        if index > 0 { SkiffHairlineDivider() }
                                        Button {
                                            opening = .init(target: .conversation(botID: hit.bot_id, sessionID: hit.session_id, messageID: nil), job: job)
                                        } label: { sessionRow(hit) }
                                            .buttonStyle(.plain)
                                            .accessibilityIdentifier("skiff-search-session-" + hit.id)
                                    }
                                    more(result, scope: .sessions, count: result.sessions.count)
                                }
                            }
                        }
                        if !result.projects.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                SkiffSectionHeader(scopeLabel(.projects))
                                SkiffGroupedCard {
                                    ForEach(Array(result.projects.enumerated()), id: \.element.key) { index, hit in
                                        if index > 0 { SkiffHairlineDivider() }
                                        Button { opening = .init(target: hit.target, job: job) } label: { projectRow(hit) }
                                            .buttonStyle(.plain)
                                            .accessibilityIdentifier("skiff-search-project-" + hit.id)
                                    }
                                    more(result, scope: .projects, count: result.projects.count)
                                }
                            }
                        }
                    }
                    .padding(16)
                }
                .scrollDismissesKeyboard(.interactively)
                .accessibilityIdentifier("skiff-search-results")
            }
        } else { Color.clear }
    }
    @ViewBuilder private func more(_ result: SearchResponse, scope: SearchScope, count: Int) -> some View {
        if result.has_more[scope.rawValue] == true {
            SkiffHairlineDivider()
            Text(p.text("仅显示前 \(count) 条，请缩小关键词", "Showing first \(count). Refine your search."))
                .font(.system(size: 12))
                .foregroundStyle(SkiffTheme.muted)
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
        }
    }
    private func highlighted(_ text: String, _ ranges: [SearchRange]) -> Text {
        searchTextPieces(text, ranges: ranges).reduce(Text(verbatim: "")) { combined, piece in
            let segment = Text(verbatim: piece.text)
            return combined + (piece.matched ? segment.bold().foregroundColor(SkiffTheme.accentText) : segment)
        }
    }
    private func date(_ raw: String) -> Text {
        Text(Conversation.parseDate(raw), format: .dateTime.month().day().hour().minute())
    }
    @ViewBuilder private func badges(_ kind: ConnectorKind?, _ closed: String?) -> some View {
        if let kind, let channel = SearchChannel(rawValue: kind.rawValue) {
            SkiffBadge(title: channel.label(p))
        }
        if closed != nil {
            SkiffBadge(title: p.text("已关闭", "Closed"))
        }
    }
    private func messageRow(_ hit: SearchMessage) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Text(hit.bot_name + " · " + hit.session_title)
                    .font(.system(size: 13.5, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                badges(hit.connector_kind, hit.closed_at)
            }
            HStack {
                Text(hit.role == "user" ? p.text("你", "You") : p.text("派派", "Pai"))
                Spacer(minLength: 4)
                date(hit.created_at)
            }
            .font(.system(size: 11.5))
            .foregroundStyle(SkiffTheme.muted)
            highlighted(hit.snippet, hit.highlights)
                .font(.system(size: 13.5))
                .foregroundStyle(SkiffTheme.inkMuted)
                .lineLimit(3)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }
    private func sessionRow(_ hit: SearchSession) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Text(hit.bot_name).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted).lineLimit(1)
                badges(hit.connector_kind, hit.closed_at)
                Spacer(minLength: 4)
                date(hit.last_message_at).font(.system(size: 11.5)).foregroundStyle(SkiffTheme.muted)
            }
            highlighted(hit.title, hit.highlights)
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(SkiffTheme.ink)
                .lineLimit(2)
            if !hit.last_message_preview.isEmpty {
                Text(hit.last_message_preview)
                    .font(.system(size: 13))
                    .foregroundStyle(SkiffTheme.muted)
                    .lineLimit(2)
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }
    private func projectRow(_ hit: SearchProject) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                Text(hit.code)
                    .font(.system(size: 11.5, design: .monospaced))
                    .foregroundStyle(SkiffTheme.muted)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 2)
                    .background(SkiffTheme.hover, in: RoundedRectangle(cornerRadius: 4, style: .continuous))
                    .fixedSize(horizontal: true, vertical: false)
                Text(hit.name)
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                Spacer(minLength: 4)
                Text(hit.fieldLabel(p)).font(.system(size: 11.5)).foregroundStyle(SkiffTheme.muted)
            }
            highlighted(hit.snippet, hit.highlights)
                .font(.system(size: 13.5))
                .foregroundStyle(SkiffTheme.inkMuted)
                .lineLimit(3)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }
    private func load(_ job: Job) async {
        guard !Task.isCancelled, job == self.job else { return }
        responseJob = nil
        result = nil
        failed = false
        loading = false
        guard job.request.valid else { return }
        loading = true
        do {
            try await Task.sleep(for: .milliseconds(230))
            let response = try await state.searchWorkspace(job.request)
            try Task.checkCancellation()
            guard job == self.job else { return }
            result = response; responseJob = job; loading = false
        } catch {
            guard !Task.isCancelled, job == self.job else { return }
            failed = true; responseJob = job; loading = false
        }
    }
}
