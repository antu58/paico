import SwiftUI
import Network

struct MCPServer: Codable, Identifiable, Equatable {
    struct Tool: Codable, Equatable {
        let name, description: String
    }
    let id, name, url: String
    var enabled: Bool
    let header_names: [String]
    let tools: [Tool]
    let tools_synced_at: String
    let version: Int

    var synced: Date? {
        try? Date.ISO8601FormatStyle(includingFractionalSeconds: tools_synced_at.contains(".")).parse(tools_synced_at)
    }
}

typealias MCPClient = @Sendable (MCPRequest) async throws -> Data

struct MCPRequest: Sendable {
    let method: String
    let id: String?
    let body: Data?

    init(_ method: String, _ id: String? = nil, body: Data? = nil) {
        self.method = method
        self.id = id
        self.body = body
    }

    var refresh: Bool { method == "POST" && id != nil }
    var status: Int { method == "DELETE" ? 204 : method == "POST" && !refresh ? 201 : 200 }
    var path: String {
        Repository.base + "/mcp-servers" + (id.map { "/" + HTTPClient.segment($0) } ?? "") + (refresh ? "/refresh" : "")
    }
}

struct MCPDraft: Identifiable {
    struct Header: Identifiable {
        let id = UUID()
        var name = "Authorization"
        var value = ""
    }
    enum Mode { case keep, replace, clear }

    let id = UUID()
    let original: MCPServer?
    var name, url: String
    var enabled: Bool
    var mode = Mode.keep
    var headers = [Header]()

    init(_ server: MCPServer?) {
        original = server
        name = server?.name ?? ""
        url = server?.url ?? ""
        enabled = server?.enabled ?? true
    }

    var authenticated: Bool { original?.header_names.isEmpty == false }
    var target: String { url.trimmingCharacters(in: .whitespacesAndNewlines) }
    var probing: Bool { original?.url != target || mode != .keep }
    var changed: Bool { probing || original?.name != trimmedName || original?.enabled != enabled }
    var invalidHeaders: Bool { mode == .replace && (try? values()) == nil }

    var canSave: Bool {
        guard changed, !trimmedName.isEmpty, !target.isEmpty else { return false }
        return !invalidHeaders && !(mode == .keep && authenticated && probing)
    }

    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    mutating func setURL(_ value: String) {
        guard url != value else { return }
        url = value
        setMode(.keep)
    }

    mutating func setMode(_ choice: Mode) {
        mode = choice
        headers = choice == .replace ? [Header()] : []
    }

    // Reject non-public literals locally. Only the gateway resolves names and checks DNS answers.
    static func validURL(_ raw: String) -> Bool {
        guard raw.utf8.count <= 512,
              raw.range(of: #"\Ahttps://(?:[A-Za-z0-9.-]+|\[[A-Fa-f0-9:]+\])(?::443)?(?:/[A-Za-z0-9._~-]+)*/?\z"#,
                        options: [.regularExpression, .caseInsensitive]) != nil,
              let parts = URLComponents(string: raw), let host = parts.host?.lowercased(),
              !parts.path.split(separator: "/").contains(where: { $0 == "." || $0 == ".." }) else { return false }
        if host.hasPrefix("[") {
            guard let ip = IPv6Address(String(host.dropFirst().dropLast())) else { return false }
            let bytes = ip.rawValue
            return bytes[0] & 0xe0 == 0x20 && !bytes.starts(with: [0x20, 2]) &&
                !bytes.starts(with: [0x20, 1, 0x0d, 0xb8]) && !bytes.starts(with: [0x3f, 0xff]) &&
                !(bytes.starts(with: [0x20, 1]) && bytes[2] < 2)
        }
        if let ip = IPv4Address(host) {
            let b = ip.rawValue
            switch (b[0], b[1], b[2]) {
            case (0, _, _), (10, _, _), (100, 64...127, _), (127, _, _), (169, 254, _),
                 (172, 16...31, _), (192, 168, _), (192, 0, 0), (192, 0, 2), (192, 88, 99),
                 (198, 18...19, _), (198, 51, 100), (203, 0, 113), (224..., _, _): return false
            default: return host != "168.63.129.16"
            }
        }
        return host.range(of: #"\A(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{1,62}\z"#,
                          options: .regularExpression) != nil &&
            ![".local", ".localhost", ".internal"].contains(where: host.hasSuffix)
    }

    private func values() throws -> [String: String] {
        let invalid = SkiffError.http(400, "MCP_INVALID_HEADERS")
        guard (1...8).contains(headers.count) else { throw invalid }
        let reserved = ["host", "content-length", "content-type", "content-encoding", "transfer-encoding",
                        "connection", "keep-alive", "te", "trailer", "upgrade", "expect", "accept", "accept-encoding",
                        "origin", "referer", "user-agent", "cookie", "forwarded", "via", "x-real-ip", "idempotency-key", "x-idempotency-key"]
        var result = [String: String]()
        for header in headers {
            let key = header.name.lowercased(), value = header.value
            guard header.name.range(of: #"\A[A-Za-z][A-Za-z0-9-]{0,63}\z"#, options: .regularExpression) != nil,
                  !reserved.contains(key), !["proxy-", "mcp-", "sec-", "x-forwarded-", "x-http-method-"].contains(where: key.hasPrefix),
                  !result.keys.contains(where: { $0.lowercased() == key }), (1...4096).contains(value.utf8.count), value.first != " ", value.last != " ",
                  value.utf8.allSatisfy({ (32...126).contains($0) }) else { throw invalid }
            result[header.name] = value
        }
        return result
    }

    func request() throws -> MCPRequest {
        guard changed, (1...80).contains(trimmedName.unicodeScalars.count),
              trimmedName.rangeOfCharacter(from: .controlCharacters) == nil else { throw SkiffError.http(400, "MCP_INVALID_SERVER") }
        guard Self.validURL(target) else { throw SkiffError.http(400, "MCP_INVALID_URL") }
        var fields = [String: Any]()
        if let original { fields["expected_version"] = original.version }
        if original?.name != trimmedName { fields["name"] = trimmedName }
        if original?.url != target { fields["url"] = target }
        if original?.enabled != enabled { fields["enabled"] = enabled }
        switch mode {
        case .keep:
            if authenticated && probing { throw SkiffError.http(400, "MCP_HEADERS_REQUIRED") }
        case .clear:
            fields["headers"] = [String: String]()
        case .replace:
            fields["headers"] = try values()
        }
        let data = try JSONSerialization.data(withJSONObject: fields, options: .withoutEscapingSlashes)
        guard data.count <= 16 * 1024 else { throw SkiffError.http(413, "") }
        return MCPRequest(original == nil ? "POST" : "PATCH", original?.id, body: data)
    }
}

enum MCPFailure: Error {
    case name, url, headers, required, duplicate, conflict, missing, auth, remote, unsafe, unavailable, tooLarge, offline, timeout, retry

    init(_ error: Error) {
        switch error {
        case SkiffError.http(400, "MCP_INVALID_URL"): self = .url
        case SkiffError.http(400, "MCP_INVALID_HEADERS"): self = .headers
        case SkiffError.http(400, "MCP_HEADERS_REQUIRED"): self = .required
        case SkiffError.http(400, "MCP_INVALID_SERVER"): self = .name
        case SkiffError.http(409, "MCP_NAME_CONFLICT"): self = .duplicate
        case SkiffError.http(409, _): self = .conflict
        case SkiffError.http(404, _): self = .missing
        case SkiffError.http(401, _), SkiffError.http(403, _), SkiffError.expired: self = .auth
        case SkiffError.http(502, "MCP_UNSAFE_RESPONSE"): self = .unsafe
        case SkiffError.http(502, _): self = .remote
        case SkiffError.http(503, _): self = .unavailable
        case SkiffError.http(413, _): self = .tooLarge
        case SkiffError.http(408, _), SkiffError.http(504, _), URLError.timedOut: self = .timeout
        case is URLError: self = .offline
        default: self = .retry
        }
    }

    var needsReload: Bool { self == .missing || self == .conflict }

    @MainActor func message(_ p: Preferences) -> String {
        switch self {
        case .name: p.text("请检查服务配置，名称需为 1–80 个字符。", "Check the settings. Use 1–80 characters for the name.")
        case .url: p.text("请填写公网 HTTPS 地址，不含账号、查询参数或片段。", "Use a public HTTPS URL without credentials, query or fragment.")
        case .headers: p.text("请检查认证头名称是否保留或重复，值需为可打印的英文字符。", "Check for reserved or duplicate headers. Use printable ASCII values.")
        case .required: p.text("更换地址后，请替换全部认证头或确认清空。", "Replace all headers or confirm clearing them for the new URL.")
        case .duplicate: p.text("名称已存在，请换一个。", "This name is taken. Choose another.")
        case .conflict: p.text("服务已在别处修改。", "This server changed elsewhere.")
        case .missing: p.text("服务已删除。", "This server was deleted.")
        case .auth: p.text("请检查账号权限或重新登录。", "Check account access or sign in again.")
        case .remote: p.text("检测失败，请检查地址和认证头后重试。", "Connection failed. Check the URL and headers and retry.")
        case .unsafe: p.text("服务响应不安全，请检查服务后重试。", "Unsafe response. Check the server before retrying.")
        case .unavailable: p.text("认证暂不可用，请稍后重试。", "Authentication unavailable. Try again later.")
        case .tooLarge: p.text("配置超过 16 KiB，请缩短后重试。", "Reduce the configuration to 16 KiB or less.")
        case .offline: p.text("网络不可用，请检查连接后重试。", "Check your network connection and retry.")
        case .timeout: p.text("连接超时，请重试。", "Connection timed out. Try again.")
        case .retry: p.text("操作失败，请检查配置后重试。", "Couldn’t complete this action. Check the settings and retry.")
        }
    }
}

@MainActor @Observable
final class MCPDirectory {
    var client: MCPClient?
    var rows: [MCPServer]?
    var busy = false
    var failure: MCPFailure?
    var stale = Set<String>()
    var selected: String?
    var editing: MCPDraft?

    private var revision = 0
    private(set) var readError: Error?

    @discardableResult
    func perform(_ request: MCPRequest) async -> MCPServer? {
        guard !busy, let client else { return nil }
        revision += 1
        let ticket = revision
        let silent = request.method == "GET" && rows != nil
        if !silent { busy = true }
        defer { if !silent { busy = false } }
        if request.method != "GET" { failure = nil }
        do {
            let data = try await client(request)
            try Task.checkCancellation()
            if request.method == "GET" {
                let fresh = try JSONDecoder().decode([MCPServer].self, from: data)
                guard ticket == revision, editing == nil else { return nil }
                readError = nil
                if failure?.needsReload == true { failure = nil }
                guard rows != fresh else { return nil }
                stale = stale.filter { id in
                    fresh.first { $0.id == id }?.tools_synced_at == rows?.first { $0.id == id }?.tools_synced_at
                }
                rows = fresh
                if !fresh.contains(where: { $0.id == selected }) { selected = nil }
            } else if request.method == "DELETE" {
                selected = nil
                rows?.removeAll { $0.id == request.id }
            } else {
                let row = try JSONDecoder().decode(MCPServer.self, from: data)
                if let id = request.id {
                    guard id == row.id, let index = rows?.firstIndex(where: { $0.id == id }),
                          let old = rows?[index], old.version < row.version else { throw SkiffError.http(409, "") }
                    if request.refresh || row.tools_synced_at != old.tools_synced_at { stale.remove(id) }
                    rows?[index] = row
                } else {
                    rows?.insert(row, at: 0)
                }
                return row
            }
        } catch {
            guard !Task.isCancelled, ticket == revision else { return nil }
            if request.method == "GET" { readError = error; return nil }
            failure = MCPFailure(error)
            if request.refresh, let id = request.id { stale.insert(id) }
        }
        return nil
    }

    #if DEBUG
    // Preview is entirely local. It retains only the same public metadata as the server.
    func preview(_ request: MCPRequest, description: String) throws -> Data {
        if request.method == "GET" { return try JSONEncoder().encode(rows ?? []) }
        if request.method == "DELETE" { return Data() }
        let old = rows?.first { $0.id == request.id }
        let fields = try request.body.flatMap { try JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
        let names = (fields["headers"] as? [String: String])?.keys.sorted()
        let row = MCPServer(id: request.id ?? UUID().uuidString, name: fields["name"] as? String ?? old?.name ?? "",
                            url: fields["url"] as? String ?? old?.url ?? "", enabled: fields["enabled"] as? Bool ?? old?.enabled ?? true,
                            header_names: names ?? old?.header_names ?? [], tools: [.init(name: "forecast", description: description)],
                            tools_synced_at: Date().ISO8601Format(), version: (old?.version ?? 0) + 1)
        return try JSONEncoder().encode(row)
    }
    #endif
}

struct MCPServersView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var sidebarWidth: CGFloat? = nil
    @State var directory = MCPDirectory()
    @State private var created: String?
    @State private var confirming = false

    private var addTitle: String { p.text("添加服务", "Add server") }
    private var locked: Bool { directory.busy || directory.failure?.needsReload == true }

    var body: some View {
        @Bindable var directory = directory
        Group {
            if let sidebarWidth {
                HStack(spacing: 0) {
                    VStack(spacing: 0) {
                        TabletSidebarHeader {
                            Text(Area.mcp.label(p)).font(.headline).foregroundStyle(SkiffTheme.ink)
                        } trailing: {
                            TabletBarButton(symbol: "plus", label: addTitle) { edit(nil) }
                                .disabled(locked || directory.rows == nil)
                                .accessibilityIdentifier("mcp-add")
                        }
                        if directory.rows?.isEmpty == true && directory.failure == nil && !directory.busy {
                            RiverEmptyState(scene: .drift, title: p.text("暂无服务", "No servers"))
                        } else {
                            ScrollView {
                                LazyVStack(spacing: 2) {
                                    ForEach(directory.rows ?? []) { row in
                                        serverRow(row)
                                            .padding(.horizontal, 10).padding(.vertical, 6)
                                            .background(row.id == directory.selected ? SkiffTheme.tabletListSelection : Color.clear,
                                                        in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                                    }
                                }.padding(.horizontal, 8)
                            }
                        }
                    }
                    .modifier(TabletListPanel(width: sidebarWidth))
                    NavigationStack {
                        if let row = directory.rows?.first(where: { $0.id == directory.selected }) {
                            detail(row).id(row.id)
                        } else {
                            placeholder.background(SkiffTheme.canvas.ignoresSafeArea())
                        }
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            } else {
                Group {
                    if let rows = directory.rows, !rows.isEmpty {
                        List {
                            feedback
                            ForEach(rows) { row in
                                serverRow(row).listRowBackground(ProfileStyle.card)
                            }
                        }.scrollContentBackground(.hidden)
                    } else { placeholder }
                }
                .background(ProfileStyle.canvas)
                .navigationTitle(Area.mcp.label(p))
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button(addTitle, systemImage: "plus") { edit(nil) }
                            .disabled(locked || directory.rows == nil)
                            .accessibilityIdentifier("mcp-add")
                    }
                }
                .navigationDestination(item: $directory.selected) { id in
                    if let row = directory.rows?.first(where: { $0.id == id }) { detail(row) }
                }
            }
        }
        .sheet(item: $directory.editing, onDismiss: {
            if let created { directory.selected = created; self.created = nil }
        }) { draft in
            MCPEditor(draft: draft, directory: directory) { id in
                if draft.original == nil { created = id }
                directory.editing = nil
                state.showLocalToast(zh: "服务已保存", en: "Server saved", resourceType: "mcp", resourceID: id)
            }.skiffSheetNavigation(background: ProfileStyle.canvas)
        }
        .recoveringRead(id: [directory.editing == nil, directory.failure?.needsReload == true]) {
            guard directory.editing == nil, !directory.busy else { return true }
            if directory.client == nil, state.preview {
                #if DEBUG
                let text = p.text("查询指定城市未来七天的天气预报，包括每日最高和最低气温、降水概率、湿度、风向与风速，并按当地时区返回结果。可按日期筛选。", "Get a seven-day forecast for a city, including highs and lows, precipitation, humidity and wind. Results use the local time zone and can be filtered by date.")
                directory.client = { [weak preview = directory] request in
                    guard let directory = preview else { throw CancellationError() }
                    return try await directory.preview(request, description: text)
                }
                #endif
            } else if directory.client == nil {
                directory.client = await state.auth.mcpClient()
            }
            await directory.perform(MCPRequest("GET"))
            if let error = directory.readError { throw error }
            return true
        }
    }

    @ViewBuilder private var placeholder: some View {
        if directory.failure != nil || directory.busy {
            CenteredPanel { feedback }
        } else if let rows = directory.rows {
            if rows.isEmpty {
                RiverEmptyState(scene: .crossing, title: p.text("暂无 MCP 服务", "No MCP servers yet"),
                                subtitle: p.text("启用后，所有派派都能按需使用", "Once enabled, all Pais can use it as needed."))
            } else {
                RiverEmptyState(scene: .lookout, title: p.text("选择一个服务", "Select a server"))
            }
        } else { CenteredPanel { ProgressView() } }
    }

    private func edit(_ row: MCPServer?) {
        directory.failure = nil
        directory.editing = MCPDraft(row)
    }

    @ViewBuilder private var feedback: some View {
        if let failure = directory.failure, directory.editing == nil {
            VStack(alignment: .leading) {
                Text(failure.message(p)).foregroundStyle(ProfileStyle.danger)
            }.listRowBackground(ProfileStyle.card)
        } else if directory.busy && directory.editing == nil {
            ProgressView().listRowBackground(ProfileStyle.card)
        }
    }

    private func count(_ row: MCPServer) -> String {
        let n = row.tools.count
        return p.text("\(n) 个工具", n == 1 ? "1 tool" : "\(n) tools")
    }

    private func serverRow(_ row: MCPServer) -> some View {
        HStack {
            Button { directory.selected = row.id } label: {
                VStack(alignment: .leading, spacing: 5) {
                    Text(verbatim: row.name)
                        .font(sidebarWidth == nil ? .headline : .subheadline.weight(row.id == directory.selected ? .semibold : .medium))
                        .lineLimit(1)
                    let host = URLComponents(string: row.url)?.host ?? ""
                    HStack(spacing: 4) {
                        Text(verbatim: host).lineLimit(1)
                        Text("· " + count(row)).layoutPriority(1)
                    }.font(.caption).foregroundStyle(SkiffTheme.muted)
                    if directory.stale.contains(row.id) {
                        Text(p.text("刷新失败", "Refresh failed")).font(.caption).foregroundStyle(ProfileStyle.danger)
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.plain).hoverEffect(.highlight, isEnabled: sidebarWidth != nil)
            .accessibilityIdentifier("mcp-detail")
            Toggle(row.name, isOn: Binding(get: { row.enabled }, set: { value in
                var draft = MCPDraft(row)
                draft.enabled = value
                Task {
                    do { await directory.perform(try draft.request()) }
                    catch { directory.failure = MCPFailure(error) }
                }
            })).labelsHidden().frame(minHeight: 44).accessibilityIdentifier("mcp-toggle")
        }.disabled(locked)
    }

    private func detail(_ row: MCPServer) -> some View {
        List {
            feedback
            Section {
                Text(verbatim: row.url).font(.callout)
                LabeledContent(p.text("上次同步", "Last synced")) {
                    if let date = row.synced { Text(date, format: .dateTime.year().month().day().hour().minute().second()) }
                    else { Text("—") }
                }
                Button {
                    Task {
                        if await directory.perform(MCPRequest("POST", row.id)) != nil {
                            state.showLocalToast(zh: "工具已刷新", en: "Tools refreshed", resourceType: "mcp", resourceID: row.id)
                        }
                    }
                } label: {
                    Label(p.text("检测可用工具", "Discover tools"), systemImage: "scope").frame(minHeight: 44)
                }.disabled(locked).accessibilityIdentifier("mcp-refresh")
            }.listRowBackground(ProfileStyle.card)
            Section {
                if directory.stale.contains(row.id) {
                    Text(p.text("刷新失败，显示上次同步的清单。", "Refresh failed. Showing the last synced tools."))
                        .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                }
                if row.tools.isEmpty {
                    Text(p.text("暂无工具", "No tools yet")).foregroundStyle(SkiffTheme.muted)
                }
                ForEach(row.tools, id: \.name) { tool in MCPToolRow(tool: tool) }
            } header: { Text(count(row)).textCase(nil) }
            .listRowBackground(ProfileStyle.card)
        }
        .scrollContentBackground(.hidden)
        .background(sidebarWidth == nil ? ProfileStyle.canvas : SkiffTheme.canvas)
        .navigationTitle(row.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    Button(p.text("编辑", "Edit"), systemImage: "pencil") { edit(row) }
                    Button(p.text("删除服务", "Delete server"), systemImage: "trash", role: .destructive) { confirming = true }
                } label: {
                    Label(p.text("更多", "More"), systemImage: "ellipsis")
                }.disabled(locked).accessibilityIdentifier("mcp-menu")
            }
        }
        .alert(p.text("删除「\(row.name)」？", "Delete “\(row.name)”?"), isPresented: $confirming) {
            Button(p.text("删除", "Delete"), role: .destructive) {
                Task {
                    await directory.perform(MCPRequest("DELETE", row.id))
                    if directory.failure == nil {
                        state.showLocalToast(zh: "服务已删除", en: "Server deleted", resourceType: "mcp", resourceID: row.id)
                    }
                }
            }.accessibilityIdentifier("mcp-confirm-delete")
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: {
            Text(p.text("所有派派都将无法再使用此服务。此操作无法撤销。", "All Pais will lose access to this server. This can’t be undone."))
        }
    }
}

private struct MCPToolRow: View {
    @EnvironmentObject private var p: Preferences
    @State private var expanded = false
    let tool: MCPServer.Tool

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(verbatim: tool.name).font(.body.weight(.medium))
            if !tool.description.isEmpty {
                let long = tool.description.count > 50 || tool.description.contains("\n")
                Text(verbatim: tool.description).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                    .lineLimit(long && !expanded ? 2 : nil)
                if long {
                    Button(expanded ? p.text("收起", "Show less") : p.text("展开", "Show more")) { expanded.toggle() }
                        .buttonStyle(.borderless).font(.subheadline).frame(minHeight: 44)
                }
            }
        }.padding(.vertical, 4)
    }
}

private struct MCPEditor: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.scenePhase) private var phase
    @State var draft: MCPDraft
    let directory: MCPDirectory
    let saved: (String) -> Void
    @State private var clearing = false

    var body: some View {
        Form {
            Section {
                VStack(alignment: .leading, spacing: 4) {
                    SkiffFieldLabel(p.text("名称", "Name")).accessibilityHidden(true)
                    TextField(p.text("服务名称", "Server name"), text: $draft.name)
                        .accessibilityIdentifier("mcp-name")
                }
                VStack(alignment: .leading, spacing: 4) {
                    SkiffFieldLabel(p.text("公网 HTTPS 地址", "Public HTTPS URL")).accessibilityHidden(true)
                    TextField("https://example.org/mcp", text: Binding(get: { draft.url }, set: { draft.setURL($0) }),
                              axis: .vertical)
                        .keyboardType(.URL).accessibilityLabel(p.text("公网 HTTPS 地址", "Public HTTPS URL"))
                        .accessibilityIdentifier("mcp-url")
                }
                Toggle(p.text("启用", "Enabled"), isOn: $draft.enabled)
            }.listRowBackground(ProfileStyle.card)
            authentication
        }
        .textInputAutocapitalization(.never).autocorrectionDisabled()
        .disabled(directory.busy)
        .scrollDismissesKeyboard(.interactively)
        .scrollContentBackground(.hidden)
        .background(ProfileStyle.canvas)
        .navigationTitle(draft.original == nil ? p.text("添加服务", "Add server") : p.text("编辑服务", "Edit server"))
        .navigationBarTitleDisplayMode(.inline)
        .safeAreaInset(edge: .top) {
            if directory.busy {
                Text(draft.probing ? p.text("正在检测…", "Checking server…") : p.text("正在保存…", "Saving…"))
                    .font(.callout).padding(8)
            } else if let failure = directory.failure {
                VStack {
                    Text(failure.message(p)).foregroundStyle(ProfileStyle.danger).font(.callout)
                    if failure.needsReload {
                        Button(p.text("放弃编辑", "Discard edits")) { directory.editing = nil }.frame(minHeight: 44)
                    }
                }.padding(.horizontal).padding(.vertical, 8).frame(maxWidth: .infinity).background(ProfileStyle.canvas)
            }
        }
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { directory.editing = nil }.disabled(directory.busy)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: directory.busy) {
                    if draft.mode == .clear { clearing = true } else { submit() }
                }
                .disabled(directory.busy || !draft.canSave || directory.failure?.needsReload == true)
                .accessibilityIdentifier("mcp-save")
            }
        }
        .interactiveDismissDisabled(directory.busy)
        .alert(p.text("清空全部认证头？", "Clear all authentication headers?"), isPresented: $clearing) {
            Button(p.text("清空并保存", "Clear and save"), role: .destructive) { submit() }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { Text(p.text("服务将不再使用原有认证。", "This server will no longer use the saved credentials.")) }
        .onChange(of: phase) { _, phase in
            if phase == .background { clearValues() }
        }
        .onDisappear {
            draft.setMode(.keep)
            if directory.failure?.needsReload != true { directory.failure = nil }
        }
    }

    private var authentication: some View {
        Section {
            if draft.authenticated {
                LabeledContent(p.text("已保存", "Saved")) {
                    Text(verbatim: draft.original?.header_names.joined(separator: ", ") ?? "")
                        .foregroundStyle(SkiffTheme.muted)
                }.font(.callout)
                Picker(p.text("处理方式", "Action"), selection: Binding(get: { draft.mode }, set: { draft.setMode($0) })) {
                    Text(p.text("不修改", "Keep")).tag(MCPDraft.Mode.keep)
                    Text(p.text("全部替换", "Replace all")).tag(MCPDraft.Mode.replace)
                    Text(p.text("清空", "Clear all")).tag(MCPDraft.Mode.clear)
                }
                if draft.mode == .keep && draft.probing && directory.failure != .required {
                    Text(MCPFailure.required.message(p)).font(.footnote).foregroundStyle(ProfileStyle.danger)
                }
            }
            ForEach($draft.headers) { $header in
                VStack(alignment: .leading, spacing: 4) {
                    SkiffFieldLabel(p.text("新认证头名称", "New header name")).accessibilityHidden(true)
                    HStack {
                        TextField(p.text("新认证头名称", "New header name"), text: $header.name)
                            .keyboardType(.asciiCapable)
                        if !draft.authenticated || draft.headers.count > 1 {
                            Button(role: .destructive) {
                                draft.headers.removeAll { $0.id == header.id }
                                if draft.headers.isEmpty { draft.mode = .keep }
                            } label: {
                                Image(systemName: "trash").frame(width: 44, height: 44)
                            }
                            .buttonStyle(.borderless).accessibilityLabel(p.text("移除认证头", "Remove header"))
                        }
                    }
                    SecureField(p.text("新认证值", "New header value"), text: $header.value)
                        .textContentType(.oneTimeCode).privacySensitive().keyboardType(.asciiCapable).frame(minHeight: 44)
                }
            }
            if draft.invalidHeaders && draft.headers.allSatisfy({ !$0.name.isEmpty && !$0.value.isEmpty }) {
                Text(MCPFailure.headers.message(p)).font(.footnote).foregroundStyle(ProfileStyle.danger)
            }
            if draft.headers.count < 8 && (!draft.authenticated || draft.mode == .replace) {
                Button(p.text("添加认证头", "Add header"), systemImage: "plus") {
                    if draft.headers.isEmpty { draft.setMode(.replace) }
                    else { draft.headers.append(.init(name: "")) }
                }.frame(minHeight: 44)
            }
        } header: { Text(p.text("认证头（可选）", "Authentication headers (optional)")).textCase(nil) }
        .listRowBackground(ProfileStyle.card)
    }

    private func clearValues() {
        for index in draft.headers.indices { draft.headers[index].value = "" }
    }

    private func submit() {
        guard !directory.busy else { return }
        do {
            let request = try draft.request()
            clearValues()
            Task {
                if let row = await directory.perform(request) { saved(row.id) }
            }
        } catch {
            directory.failure = MCPFailure(error)
        }
    }
}
