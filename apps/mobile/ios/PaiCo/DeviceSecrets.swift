import SwiftUI

struct DeviceSecret: Decodable, Equatable {
    let name: String
    let description: String?
    let updated_at: String

    static func validName(_ name: String) -> Bool {
        name.wholeMatch(of: #/[A-Z_][A-Z0-9_]*/#) != nil
    }

    static func payload(_ value: String, description: String, createOnly: Bool = false) throws -> Data {
        guard value.contains(where: { !$0.isWhitespace }) else { throw SkiffError.invalidInput }
        struct Write: Encodable {
            let value, description: String
            let create_only: Bool?
        }
        return try JSONEncoder().encode(Write(value: value, description: description, create_only: createOnly ? true : nil))
    }
}

// Metadata belongs to one mounted detail. Never bind a value to this object.
@MainActor @Observable final class DeviceSecrets {
    enum Access { case pending, live, offline, denied }
    enum Failure: Error { case offline, denied, load, write, duplicate }
    struct Edit: Identifiable {
        let id = UUID()
        let row: DeviceSecret?
    }
    private let state: AppState
    private let node: Node
    private let owner: HostWorkspace.AccountScope?
    private let user: String?
    private let preview: Bool
    private(set) var rows: [DeviceSecret]?
    private(set) var failure: Failure?
    private(set) var task: Task<Void, Never>?
    var edit: Edit? {
        didSet { clearDuplicate() }
    }

    func clearDuplicate() {
        if failure == .duplicate { failure = nil }
    }

    init(state: AppState, node: Node) {
        self.state = state
        self.node = node
        owner = state.hosts?.account
        user = state.workspace.account?.user_id
        preview = state.preview
    }

    var isCloud: Bool { node.isCloud }

    var access: Access {
        guard state.signedIn, !state.pushSigningOut, user != nil, user == state.deviceWorkspace.account?.user_id,
              preview == state.preview, let current = state.deviceWorkspace.nodes.first(where: { $0.id == node.id }),
              current.owned == true, !current.isBrowser, current.type == node.type else { return .denied }
        if preview { return current.online ? .live : .offline }
        guard let owner, owner.userID == user, owner.origin == state.session?.origin,
              let hosts = state.hosts, hosts.account == owner,
              let host = hosts.baseline?.nodes[node.id], host.owned == true,
              host.device_type == node.type else { return .denied }
        guard host.online, current.online else { return .offline }
        return hosts.current?.nodes[node.id] == nil ? .pending : .live
    }

    var enabled: Bool { access == .live && task == nil && rows != nil }
    var showsAddLabel: Bool { rows?.isEmpty == true && showsActions && failure == nil }
    var showsActions: Bool { enabled || (access == .pending && task == nil && rows != nil && state.hosts?.deviceDisplay != nil) }

    func clear() {
        task?.cancel()
        task = nil
        edit = nil
        rows = nil
        failure = nil
    }

    func update() {
        switch access {
        case .denied, .offline: clear()
        case .pending: break
        case .live:
            guard rows == nil, task == nil, failure == nil || failure == .load else { return }
            start {
                let error = await recoverRead {
                    guard self.access == .live else { return true }
                    self.rows = try await self.list()
                    return true
                }
                if let error { throw error }
            }
        }
    }

    private func start(_ operation: @escaping @MainActor () async throws -> Void) {
        failure = nil
        task = Task {
            defer { if !Task.isCancelled { task = nil } }
            do {
                try Task.checkCancellation()
                try await operation()
            } catch {
                guard !Task.isCancelled else { return }
                if access == .denied || access == .offline { clear(); return }
                if error is CancellationError, rows == nil, access == .pending { return }
                let reason = error as? Failure ?? (rows == nil ? .load : .write)
                if reason == .offline || reason == .denied { clear() }
                if reason != .duplicate { edit = nil }
                failure = reason
            }
        }
    }

    private func request(_ name: String? = nil, body: Data? = nil) async throws -> Data {
        guard access == .live else { throw CancellationError() }
        let data = try await state.auth.deviceSecrets(node.id, name: name, body: body) {
            self.access == .live
        }
        try Task.checkCancellation()
        guard access == .live || access == .pending else { throw CancellationError() }
        return data
    }

    private func list() async throws -> [DeviceSecret] {
        if preview {
            if let rows { return rows }
            return node.id == "preview-mac" ? [.init(name: "MY_API_KEY", description: state.preferences.text("每周报表", "Weekly reports"), updated_at: Conversation.now())] : []
        }
        struct Page: Decodable {
            let node_id: String
            let online: Bool
            let secrets: [DeviceSecret]
        }
        let page = try JSONDecoder().decode(Page.self, from: await request())
        guard page.node_id == node.id, page.online,
              page.secrets.allSatisfy({ DeviceSecret.validName($0.name) }),
              Set(page.secrets.map(\.name)).count == page.secrets.count else { throw SkiffError.invalidResponse }
        return page.secrets
    }

    func submit(_ target: Edit, name: String, value: String, description: String, delete: Bool) {
        guard enabled, edit?.id == target.id, DeviceSecret.validName(name),
              target.row?.name == name || (target.row == nil && !delete),
              rows?.first(where: { $0.name == name }) == target.row else { return }
        let payload = delete ? nil : try? DeviceSecret.payload(value, description: description, createOnly: target.row == nil)
        guard delete || payload != nil else { return }
        if target.row != nil { edit = nil }
        start { [self] in
            guard access == .live else { throw CancellationError() }
            let response = preview ? Data() : try await request(name, body: payload)
            edit = nil
            if delete {
                rows?.removeAll { $0.name == name }
            } else {
                let row = preview ? DeviceSecret(name: name, description: description, updated_at: Conversation.now())
                                  : try JSONDecoder().decode(DeviceSecret.self, from: response)
                guard row.name == name else { throw SkiffError.invalidResponse }
                if let index = rows?.firstIndex(where: { $0.name == name }) { rows?[index] = row }
                else { rows?.append(row) }
            }
        }
    }
}

struct DeviceSecretsSection: View {
    @EnvironmentObject private var state: AppState
    let node: Node

    var body: some View {
        DeviceSecretsContent(model: DeviceSecrets(state: state, node: node),
                             computer: node.localizedDisplayName(chinese: state.preferences.chinese))
            .id([state.hosts?.account?.authEpoch.uuidString, state.workspace.account?.user_id, node.id, node.type])
    }
}

struct DeviceSecretsContent: View {
    @EnvironmentObject private var p: Preferences
    @State var model: DeviceSecrets
    let computer: String

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 0) {
                DeviceHelpHeading(title: p.text("环境变量", "Environment Variables"),
                    label: p.text("环境变量使用说明", "About environment variables"),
                    question: p.text("环境变量如何保护？", "How are environment variables protected?"),
                    message: model.isCloud
                        ? p.text("可添加 API Key、令牌等。值在这台设备上加密保存，执行任务时安全注入。", "Add API keys or tokens. Values are encrypted on this device and injected securely when tasks run.")
                        : p.text("可添加 API Key、令牌等。值仅在这台设备上加密保存，执行任务时安全注入，不在云端存储。", "Add API keys or tokens. Values are encrypted on this device, injected securely when tasks run, and never stored in the cloud."),
                    identifier: "device-secrets-heading")
                Spacer(minLength: 8)
                if model.rows != nil {
                    if model.task != nil { ProgressView().controlSize(.small) }
                    else {
                        Button { if model.enabled { model.edit = .init(row: nil) } } label: {
                            if model.showsAddLabel { MemberAddLabel() }
                            else { DeviceAddIcon() }
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(p.text("添加环境变量", "Add environment variable"))
                        .accessibilityIdentifier("node-secret-add")
                        .disabled(!model.showsActions)
                        .allowsHitTesting(model.enabled)
                    }
                }
            }
            .padding(.horizontal, 2)
            if model.rows?.isEmpty != true || model.failure == .write {
                content.font(.subheadline).foregroundStyle(SkiffTheme.muted)
                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    .padding(.horizontal, 14).padding(.vertical, 6).linearPanel(width: 0)
            }
        }
        .onChange(of: model.access, initial: true) { _, _ in model.update() }
        .onDisappear { model.clear() }
        .sheet(item: $model.edit) { edit in
            DeviceSecretEditor(model: model, target: edit, computer: computer)
                .skiffSheetNavigation(background: ProfileStyle.canvas)
        }
    }

    @ViewBuilder private var content: some View {
        if model.access == .denied || model.failure == .denied {
            Text(p.text("无权管理本机环境变量", "You don’t have permission to manage environment variables on this device."))
        } else if model.access == .offline || model.failure == .offline {
            Text(p.text("设备离线，暂无法查看或修改本机环境变量", "Device offline. You can’t view or change environment variables on this device right now."))
        } else if let rows = model.rows {
            VStack(alignment: .leading, spacing: 10) {
                if model.failure == .write {
                    Text(p.text("未能确认操作结果，请重新打开设备详情核对。", "Couldn’t confirm the change. Reopen device details to check."))
                        .foregroundStyle(ProfileStyle.danger)
                }
                ForEach(rows, id: \.name) { row in
                    if row.name != rows.first?.name { SkiffHairlineDivider() }
                    Button { if model.enabled { model.edit = .init(row: row) } } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 5) {
                                Text(verbatim: row.name).font(.system(.subheadline, design: .monospaced).weight(.medium))
                                    .foregroundStyle(SkiffTheme.ink)
                                if let info = row.description, !info.isEmpty { Text(verbatim: info) }
                                let date = Conversation.parseDate(row.updated_at)
                                if date != .distantPast {
                                    Text(date, format: .dateTime.year().month().day().hour().minute())
                                        .environment(\.locale, p.locale).font(.caption)
                                }
                            }.fixedSize(horizontal: false, vertical: true)
                            Spacer(minLength: 0)
                            Image(systemName: "chevron.right").font(.caption)
                        }
                        .frame(minHeight: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain).disabled(!model.showsActions)
                    .allowsHitTesting(model.enabled)
                    .accessibilityIdentifier("node-secret-row")
                }
            }
        } else if model.failure == .load {
            Text(p.text("无法加载本机环境变量", "Couldn’t load environment variables on this device."))
        } else {
            ProgressView(p.text("加载中…", "Loading…"))
        }
    }
}

private struct DeviceSecretEditor: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.scenePhase) private var phase
    let model: DeviceSecrets
    let target: DeviceSecrets.Edit
    let computer: String
    @State private var name = ""
    @State private var info = ""
    @State private var value = ""
    @State private var deleting = false
    @State private var confirming = false

    private var duplicate: Bool { target.row == nil && (model.failure == .duplicate || model.rows?.contains { $0.name == name } == true) }
    private var valid: Bool { DeviceSecret.validName(name) && !duplicate && value.contains { !$0.isWhitespace } }

    var body: some View {
        let title = target.row == nil ? p.text("添加环境变量", "Add environment variable") : p.text("更新环境变量", "Update environment variable")
        Form {
            Section {
                Text(verbatim: computer).font(.headline)
                if let row = target.row {
                    Text(verbatim: row.name).font(.system(.body, design: .monospaced))
                } else {
                    TextField("MY_API_KEY", text: $name)
                        .accessibilityLabel(p.text("变量名", "Variable name"))
                        .accessibilityIdentifier("node-secret-name")
                        .onChange(of: name) { _, _ in model.clearDuplicate() }
                    if duplicate {
                        Text(p.text("该变量名已存在", "This variable name already exists.")).foregroundStyle(ProfileStyle.danger)
                    } else if !name.isEmpty && !DeviceSecret.validName(name) {
                        Text(p.text("仅限大写字母、数字和下划线，首字符不能是数字。", "Use uppercase letters, digits and underscores. Don’t start with a digit."))
                            .foregroundStyle(ProfileStyle.danger)
                    }
                }
                SecureField(p.text("变量值", "Variable value"), text: $value)
                    .textContentType(.init(rawValue: "")).privacySensitive()
                    .foregroundStyle(value.isEmpty ? SkiffTheme.ink : Color.clear)
                    .overlay(alignment: .leading) {
                        if !value.isEmpty {
                            Text("••••••••").allowsHitTesting(false).accessibilityHidden(true)
                        }
                    }
                    .accessibilityIdentifier("node-secret-value")
                TextField(p.text("说明（可选）", "Description (optional)"), text: $info, axis: .vertical)
            }.listRowBackground(ProfileStyle.card)
            if target.row != nil {
                Button(p.text("删除环境变量", "Delete environment variable"), role: .destructive) { deleting = true; confirming = true }
                    .listRowBackground(ProfileStyle.card)
            }
        }
        .disabled(!model.showsActions)
        .textInputAutocapitalization(.never).autocorrectionDisabled()
        .scrollContentBackground(.hidden)
        .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { value = ""; model.edit = nil }
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save"))) { deleting = false; confirming = true }
                    .disabled(!valid || !model.showsActions)
            }
        }
        .onAppear { name = target.row?.name ?? ""; info = target.row?.description ?? "" }
        .onDisappear { value = "" }
        .onChange(of: phase) { _, phase in if phase != .active { value = ""; confirming = false } }
        .onChange(of: model.access) { _, access in if access != .live { confirming = false } }
        .alert(deleting ? p.text("删除环境变量？", "Delete environment variable?") : title, isPresented: $confirming) {
            Button(p.text("取消", "Cancel"), role: .cancel) {}
            Button(deleting ? p.text("删除", "Delete") : p.text("保存", "Save"), role: deleting ? .destructive : nil) {
                model.submit(target, name: name, value: value, description: info, delete: deleting)
            }.disabled(!model.showsActions || (!deleting && !valid))
        } message: {
            let subject = computer + "\n" + name
            Text(verbatim: deleting ? subject + "\n" + p.text("删除后无法恢复。", "This can’t be undone.") : subject)
        }
    }
}
