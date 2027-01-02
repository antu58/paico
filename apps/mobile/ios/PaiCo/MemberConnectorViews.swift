import SwiftUI
import Combine

private extension WebhookAdapter {
    @MainActor func title(_ p: Preferences) -> String {
        switch self {
        case .standard: p.text("通用", "Standard")
        case .github: "GitHub"
        case .gitlab: "GitLab"
        case .sentry: "Sentry"
        case .linear: "Linear"
        case .pagerduty: "PagerDuty"
        case .stripe: "Stripe"
        }
    }
}

private extension ConnectorTrust {
    @MainActor func title(_ p: Preferences) -> String {
        switch self {
        case .approval: p.text("需要审批", "Require approval")
        case .judged: p.text("替我判断", "Let Pai decide")
        case .full: p.text("完全信任", "Full trust")
        }
    }
}

@MainActor private func webhookStatus(_ value: String, _ p: Preferences) -> String {
    switch value {
    case "accepted": p.text("已接收", "Accepted")
    case "running": p.text("处理中", "Processing")
    case "completed", "succeeded": p.text("已完成", "Completed")
    case "needs_you": p.text("需要你", "Needs you")
    case "failed": p.text("失败", "Failed")
    case "rejected_signature": p.text("验签失败", "Invalid signature")
    case "rate_limited": p.text("已限流", "Rate limited")
    case "deduplicated": p.text("重复调用", "Duplicate")
    case "disabled": p.text("已停用", "Disabled")
    default: p.text("未知状态", "Unknown status")
    }
}

@MainActor private func webhookDate(_ value: String, _ p: Preferences) -> String {
    Conversation.parseDate(value).formatted(Date.FormatStyle(date: .abbreviated, time: .shortened)
        .locale(Locale(identifier: p.chinese ? "zh_CN" : "en_US")))
}

@MainActor final class MemberConnectorPresentation: ObservableObject {
    enum Sheet: Identifiable {
        case edit(ConnectorKind, Connector?), rotate(Connector), deliveries(Connector)
        var id: String {
            switch self {
            case .edit(let kind, let row): "edit-" + (row?.id ?? kind.rawValue)
            case .rotate(let row): "rotate-" + row.id
            case .deliveries(let row): "deliveries-" + row.id
            }
        }
    }
    @Published var sheet: Sheet?
    @Published var deletion: Connector?
    @Published var confirmationName = ""
    @Published var failure: String?
    enum Load { case loading, ready, failed }
    @Published var load = Load.loading
    var session: String?
    func perform(_ p: Preferences, action: () async throws -> Void) async {
        do { try await action() }
        catch { if !Task.isCancelled { failure = p.message(error) } }
    }
}

struct MemberConnectorManagement: ViewModifier {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @ObservedObject var presentation: MemberConnectorPresentation
    let botID: String
    let choose: (String) -> Void
    func body(content: Content) -> some View {
        content
            .task(id: state.networkAvailable) {
                guard state.preview || state.networkAvailable != false else { return }
                presentation.load = .loading
                do {
                    try await state.loadConnectors(botID)
                    if !Task.isCancelled { presentation.load = .ready }
                } catch {
                    guard !Task.isCancelled else { return }
                    presentation.load = .failed
                    if !state.memberConnectors(botID).isEmpty { presentation.failure = p.message(error) }
                }
            }
            .sheet(item: $presentation.sheet, onDismiss: {
                if let id = presentation.session { presentation.session = nil; choose(id) }
            }) { sheet in
                Group {
                    switch sheet {
                    case .edit(let kind, let source):
                        MemberConnectorEditor(botID: botID, kind: kind, source: source)
                    case .rotate(let row):
                        ConnectorSecretRotation(row: row)
                    case .deliveries(let row):
                        ConnectorDeliveries(row: row) { id in
                            presentation.session = id
                            presentation.sheet = nil
                        }
                    }
                }
                .interactiveDismissDisabled(state.busy)
            }
            .alert(p.text("删除连接器？", "Delete connector?"), isPresented: Binding(
                get: { presentation.deletion != nil },
                set: { visible in
                    guard !visible, let id = presentation.deletion?.id else { return }
                    Task { @MainActor in
                        if presentation.deletion?.id == id { presentation.deletion = nil }
                    }
                }
            ), presenting: presentation.deletion) { row in
                TextField(p.text("连接器名称", "Connector name"), text: $presentation.confirmationName)
                    .autocorrectionDisabled()
                    .textInputAutocapitalization(.never)
                    .accessibilityIdentifier("skiff-connector-confirm-name")
                Button(p.text("取消", "Cancel"), role: .cancel) {}
                Button(p.text("删除连接器", "Delete connector"), role: .destructive) {
                    guard !state.busy, presentation.confirmationName == row.name else { return }
                    Task {
                        await presentation.perform(p) {
                            try await state.deleteMemberConnector(row)
                            state.showLocalToast(zh: "连接器已删除", en: "Connector deleted", resourceType: "connector", resourceID: row.id)
                        }
                    }
                }
                .disabled(state.busy || presentation.confirmationName != row.name)
            } message: { row in
                Text(p.text("输入「" + row.name + "」确认删除。已有会话将保留。",
                            "Enter “" + row.name + "” to delete this connector. Existing conversations will be kept."))
            }
            .alert(p.text("操作失败", "Operation failed"), isPresented: Binding(get: { presentation.failure != nil }, set: { if !$0 { presentation.failure = nil } })) {
                Button(p.text("关闭", "Close"), role: .cancel) {}
            } message: { Text(presentation.failure ?? "") }
    }
}

struct MemberConnectorSection: View {
    @Environment(\.inlinePaiDetails) private var inspector
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @ObservedObject var presentation: MemberConnectorPresentation
    let botID: String
    var inline = false
    let status: String?

    private var emptyStatus: String? {
        guard state.memberConnectors(botID).isEmpty else { return nil }
        if let status { return status }
        switch presentation.load {
        case .loading: return p.text("加载中…", "Loading…")
        case .failed: return p.text("暂不可用", "Unavailable")
        case .ready: return nil
        }
    }

    var body: some View {
        if inline {
            MemberSettingRow(symbol: "link", title: p.text("连接器", "Connectors"), status: emptyStatus) { addMenu }
            connectorRows
        } else {
            VStack(alignment: .leading, spacing: 8) {
                SkiffSectionHeader(p.text("连接器", "Connectors")) { addMenu.padding(.trailing, 2) }
                SkiffGroupedCard { connectorRows }
            }
        }
    }

    private var addMenu: some View {
        Menu {
            ForEach(ConnectorKind.allCases) { kind in
                Button { presentation.sheet = .edit(kind, nil) } label: { Label(kind.label(p), systemImage: kind.symbol) }
                    .accessibilityIdentifier("skiff-connector-create-" + kind.rawValue)
            }
        } label: {
            MemberNewLabel()
        }
        .buttonStyle(.plain)
        .accessibilityLabel(p.text("添加连接器", "Add connector"))
        .accessibilityIdentifier("skiff-add-connector")
    }

    @ViewBuilder private var connectorRows: some View {
        let rows = state.memberConnectors(botID)
        if rows.isEmpty {
            if !inline { EmptySectionText(p.text("暂无连接器", "No connectors")) }
        } else {
            ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
                if inline && !inspector { ProfileSeparator(inset: 50) } else if index > 0 { SkiffHairlineDivider() }
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(row.name)
                            .font(.system(size: 14, weight: .medium))
                            .foregroundStyle(SkiffTheme.ink)
                            .lineLimit(2)
                        Text([row.kind == .webhook ? "Webhook" : row.kind.label(p), p.status(row.status)].joined(separator: " · "))
                            .font(.system(size: 12))
                            .foregroundStyle(SkiffTheme.muted)
                        if row.topic_unavailable == true {
                            Text(p.text("原话题不可用，已恢复主会话。可编辑重选。", "The topic is unavailable. New messages go to Main. Edit to choose another."))
                                .font(.footnote).foregroundStyle(SkiffTheme.muted)
                        }
                        if let tested = row.last_tested_at, let ok = row.last_test_ok {
                            Text((ok ? p.text("测试通过", "Test passed") : p.text("测试失败", "Test failed")) + " · " + webhookDate(tested, p))
                                .font(.system(size: 11.5))
                                .foregroundStyle(ok ? SkiffTheme.success : SkiffTheme.danger)
                            if !ok, let reason = row.last_test_error, !reason.isEmpty {
                                Text(p.connectorTestMessage(reason))
                                    .font(.system(size: 11.5))
                                    .foregroundStyle(SkiffTheme.muted)
                            }
                        }
                    }
                    Spacer(minLength: 6)
                    Toggle(row.name, isOn: Binding(get: { row.enabled }, set: { enabled in
                        Task {
                            do {
                                try await state.setConnectorEnabled(row, enabled: enabled)
                                state.showLocalToast(zh: enabled ? "连接器已启用" : "连接器已停用",
                                                     en: enabled ? "Connector enabled" : "Connector disabled",
                                                     resourceType: "connector", resourceID: row.id)
                            } catch {
                                state.showLocalToast(zh: "无法更新连接器，请重试。", en: "Could not update the connector. Try again.",
                                                     resourceType: "connector", resourceID: row.id, error: true)
                            }
                        }
                    }))
                    .labelsHidden()
                    .fixedSize()
                    .accessibilityIdentifier("skiff-connector-toggle-" + row.id)

                    Menu {
                        Button(p.text("编辑", "Edit"), systemImage: "pencil") { presentation.sheet = .edit(row.kind, row) }
                        Button(p.text("测试连接", "Test connection"), systemImage: "network") {
                            Task { await presentation.perform(p) { try await state.testMemberConnector(row) } }
                        }
                        if row.kind == .webhook, row.config.inbound_enabled == true {
                            Button(p.text("最近投递", "Recent deliveries"), systemImage: "clock") { presentation.sheet = .deliveries(row) }
                            Button(p.text("轮换密钥", "Rotate secret"), systemImage: "key") { presentation.sheet = .rotate(row) }
                        }
                        Divider()
                        Button(p.text("删除", "Delete"), systemImage: "trash", role: .destructive) { presentation.confirmationName = ""; presentation.deletion = row }
                    } label: {
                        Image(systemName: "ellipsis")
                            .font(.system(size: 14))
                            .foregroundStyle(SkiffTheme.muted)
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .accessibilityLabel(p.text("管理", "Manage") + " · " + row.name)
                    .accessibilityIdentifier("skiff-connector-actions-" + row.id)
                }
                .padding(.leading, inline && !inspector ? 50 : 14)
                .padding(.trailing, inline ? 6 : 14)
                .padding(.vertical, inspector ? 2 : 10)
                .disabled(state.busy)
            }
        }
    }
}

private struct ConnectorCopyRow: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let title: String
    let value: String
    var body: some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 4) {
                Text(title).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
                Text(value).font(.system(size: 13, design: .monospaced)).foregroundStyle(SkiffTheme.ink).textSelection(.enabled)
            }
            Spacer()
            Button { state.copyText(value, expiresAt: .now.addingTimeInterval(300)) } label: {
                Image(systemName: "doc.on.doc")
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.muted)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(p.text("复制", "Copy"))
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
    }
}

private struct ConnectorCredential: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let result: ConnectorWriteResponse
    @Environment(\.dismiss) private var dismiss
    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                SkiffGroupedCard {
                    if let path = result.connector.config.inbound_url, let url = URL(string: path, relativeTo: URL(string: state.gateway.origin)) {
                        ConnectorCopyRow(title: p.text("接收 URL", "Receiving URL"), value: url.absoluteURL.absoluteString)
                        if result.secret != nil { SkiffHairlineDivider() }
                    }
                    if let secret = result.secret {
                        ConnectorCopyRow(title: p.text("签名密钥", "Signing secret"), value: secret)
                    }
                }
                .padding(16)
            }
        }
        .navigationTitle(p.text("一次性凭据", "One-time credentials"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { dismiss() }
                    .accessibilityIdentifier("skiff-credential-done")
            }
        }
        .skiffSheetNavigation()
    }
}

struct MemberConnectorEditor: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let botID: String
    let source: Connector?
    @State private var destinations: [Conversation] = []
    @State private var loadFailed = false
    @State private var draft: ConnectorDraft
    @State private var credential: ConnectorWriteResponse?

    init(botID: String, kind: ConnectorKind, source: Connector?) {
        self.botID = botID
        self.source = source
        _draft = State(initialValue: ConnectorDraft(kind, source: source))
    }

    private var canSave: Bool {
        draft.valid && !state.busy && !draft.fields(from: source).isEmpty &&
        (draft.trust != .full || source?.bound_sender != nil || !draft.bindingCode.isEmpty)
    }

    @ViewBuilder private var trustControl: some View {
        if draft.kind != .webhook || draft.inbound {
            let label = p.text("默认入口", "Default destination")
            let main = p.text("主会话", "Main")
            let topic = destinations.first { $0.id == draft.defaultTopicID }
            menuRow(title: label, value: draft.defaultTopicID.isEmpty ? main : topic?.title ?? "—") {
                Picker(label, selection: $draft.defaultTopicID) {
                    Text(main).tag("")
                    ForEach(destinations) { Text($0.title).tag($0.id) }
                }
            }
            .accessibilityIdentifier("skiff-connector-destination")
            .task(id: state.topics.changes[botID]) {
                loadFailed = false
                do {
                    var rows: [Conversation] = []
                    while true {
                        let page = try await state.fetchTopics(botID, offset: rows.count, limit: 100)
                        rows += page.items
                        if !page.has_more { break }
                    }
                    destinations = rows
                } catch is CancellationError {} catch { loadFailed = true }
            }
            if loadFailed {
                Text(p.text("无法加载话题，请重新打开。", "Couldn’t load topics. Reopen to retry."))
                    .font(.footnote).foregroundStyle(SkiffTheme.muted)
            } else if source?.topic_unavailable == true && draft.defaultTopicID.isEmpty {
                Text(p.text("原话题不可用，已恢复主会话，可重新选择。", "The topic is unavailable. New messages go to Main until you choose another."))
                    .font(.footnote).foregroundStyle(SkiffTheme.muted)
            }
            menuRow(title: p.text("入口信任", "Incoming requests"), value: draft.trust.title(p)) {
                Picker(p.text("入口信任", "Incoming requests"), selection: $draft.trust) {
                    ForEach(ConnectorTrust.allCases.filter { $0 != .full || (draft.kind != .webhook && source != nil) }) {
                        Text($0.title(p)).tag($0)
                    }
                }
            }
            if draft.trust == .judged {
                Text(p.text("派派可读取记忆并直接处理请求。请只接入可信来源。", "Pai can read memory and handle requests directly. Use trusted sources only."))
                    .font(.footnote).foregroundStyle(SkiffTheme.muted)
            } else if draft.trust == .full {
                Text(p.text("此私聊等同本人操作。", "This private chat acts as you.") + (source?.bound_sender ?? ""))
                    .font(.footnote).foregroundStyle(SkiffTheme.muted)
                if source?.bound_sender == nil {
                    SkiffInputFrame {
                        SecureField(p.text("私聊发送 /bind 获取验证码", "Send /bind in private chat for a code"), text: $draft.bindingCode)
                    }
                }
            }
        }
    }

    var body: some View {
        if let credential {
            ConnectorCredential(result: credential)
        } else {
            VStack(spacing: 0) {
                ScrollView {
                    VStack(alignment: .leading, spacing: 16) {
                        SkiffGroupedCard {
                            VStack(alignment: .leading, spacing: 12) {
                                VStack(alignment: .leading, spacing: 6) {
                                    SkiffFieldLabel(p.text("名称", "Name"))
                                    SkiffInputFrame {
                                        TextField(p.text("名称", "Name"), text: $draft.name,
                                                  prompt: Text(p.text("名称", "Name")).foregroundStyle(SkiffTheme.weak))
                                            .font(.system(size: 14.5))
                                            .foregroundStyle(SkiffTheme.ink)
                                            .textFieldStyle(.plain)
                                            .accessibilityIdentifier("skiff-connector-name")
                                    }
                                }
                                trustControl
                                Toggle(p.text("启用", "Enabled"), isOn: $draft.enabled)
                                    .font(.system(size: 14, weight: .medium))
                                    .foregroundStyle(SkiffTheme.ink)
                            }
                            .padding(14)
                        }

                        if draft.kind == .webhook {
                            webhookFields
                        } else {
                            SkiffGroupedCard {
                                VStack(alignment: .leading, spacing: 12) {
                                    VStack(alignment: .leading, spacing: 6) {
                                        SkiffFieldLabel(draft.kind == .feishu ? "App ID" : p.text("智能机器人 ID", "Smart bot ID"))
                                        SkiffInputFrame {
                                            TextField(draft.kind == .feishu ? "App ID" : p.text("智能机器人 ID", "Smart bot ID"),
                                                      text: $draft.account,
                                                      prompt: Text(draft.kind == .feishu ? "App ID" : p.text("智能机器人 ID", "Smart bot ID")).foregroundStyle(SkiffTheme.weak))
                                                .font(.system(size: 14.5))
                                                .foregroundStyle(SkiffTheme.ink)
                                                .textFieldStyle(.plain)
                                                .textInputAutocapitalization(.never)
                                                .autocorrectionDisabled()
                                                .accessibilityIdentifier("skiff-connector-account")
                                        }
                                    }
                                    secretField(draft.kind == .feishu ? "App Secret" : "Secret", value: $draft.secret, configured: draft.hasSecret)
                                    VStack(alignment: .leading, spacing: 6) {
                                        SkiffFieldLabel(p.text("允许发送者（可选）", "Allowed senders (optional)"))
                                        SkiffInputFrame {
                                            TextField(p.text("允许发送者（可选）", "Allowed senders (optional)"),
                                                      text: $draft.senders,
                                                      prompt: Text(p.text("逗号分隔", "Comma separated")).foregroundStyle(SkiffTheme.weak),
                                                      axis: .vertical)
                                                .font(.system(size: 14.5))
                                                .foregroundStyle(SkiffTheme.ink)
                                                .textFieldStyle(.plain)
                                                .textInputAutocapitalization(.never)
                                                .autocorrectionDisabled()
                                        }
                                    }
                                }
                                .padding(14)
                            }
                        }

                    }
                    .padding(16)
                    .frame(maxWidth: 560)
                    .frame(maxWidth: .infinity)
                }
                .scrollDismissesKeyboard(.interactively)
                .accessibilityIdentifier("skiff-connector-form-scroll")
            }
            .navigationTitle(draft.kind.label(p))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    SkiffSheetButton(.cancel) { dismiss() }
                        .accessibilityIdentifier("skiff-connector-cancel")
                }
                ToolbarItem(placement: .confirmationAction) {
                    SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: state.busy) {
                        Task {
                            do {
                                let result = try await state.saveMemberConnector(botID, draft: draft, baseline: source)
                                if result.secret != nil { credential = result } else { dismiss() }
                                state.showLocalToast(zh: "连接器已保存", en: "Connector saved", resourceType: "connector", resourceID: botID)
                            } catch {
                                state.showLocalToast(zh: "无法保存连接器，请重试。", en: "Could not save the connector. Try again.",
                                                     resourceType: "connector", resourceID: botID, error: true)
                            }
                        }
                    }
                    .disabled(!canSave)
                    .accessibilityIdentifier("skiff-connector-save")
                }
            }
            .skiffSheetNavigation()
        }
    }

    private func secretField(_ title: String, value: Binding<String>, configured: Bool) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            SkiffFieldLabel(title)
            SkiffInputFrame {
                SecureField(configured ? p.text("已配置 · 留空保留", "Configured · leave blank to keep") : title,
                            text: value,
                            prompt: Text(configured ? p.text("已配置 · 留空保留", "Configured · leave blank to keep") : title).foregroundStyle(SkiffTheme.weak))
                    .font(.system(size: 14.5))
                    .foregroundStyle(SkiffTheme.ink)
                    .textFieldStyle(.plain)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .accessibilityIdentifier("skiff-connector-secret")
            }
        }
    }

    @ViewBuilder private var webhookFields: some View {
        SkiffGroupedCard {
            Toggle(p.text("接收外部调用", "Receive external calls"), isOn: $draft.inbound)
                .font(.system(size: 14, weight: .medium))
                .padding(.horizontal, 14)
                .padding(.vertical, 11)
                .accessibilityIdentifier("skiff-connector-inbound")
            if draft.inbound {
                SkiffHairlineDivider()
                menuRow(title: p.text("来源适配器", "Source adapter"), value: draft.adapter.title(p)) {
                    Picker(p.text("来源适配器", "Source adapter"), selection: $draft.adapter) {
                        ForEach(WebhookAdapter.allCases) { Text($0.title(p)).tag($0) }
                    }
                }
                SkiffHairlineDivider()
                HStack {
                    Text(p.text("每小时限额", "Calls per hour")).font(.system(size: 14)).foregroundStyle(SkiffTheme.ink)
                    Spacer()
                    TextField("1–300", text: $draft.rate)
                        .keyboardType(.numberPad)
                        .multilineTextAlignment(.trailing)
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.ink)
                        .frame(width: 90)
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 11)
                if let path = source?.config.inbound_url, let url = URL(string: path, relativeTo: URL(string: state.gateway.origin)) {
                    SkiffHairlineDivider()
                    ConnectorCopyRow(title: p.text("接收 URL", "Receiving URL"), value: url.absoluteURL.absoluteString)
                }
                if let hint = source?.config.inbound_secret_hint {
                    SkiffHairlineDivider()
                    SkiffLabeledValueRow(label: p.text("签名密钥", "Signing secret"), value: hint, monospaced: true)
                }
            }
        }

        SkiffGroupedCard {
            Toggle(p.text("向外发送消息", "Send outgoing messages"), isOn: $draft.outbound)
                .font(.system(size: 14, weight: .medium))
                .padding(.horizontal, 14)
                .padding(.vertical, 11)
                .accessibilityIdentifier("skiff-connector-outbound")
            if draft.outbound {
                SkiffHairlineDivider()
                VStack(alignment: .leading, spacing: 12) {
                    VStack(alignment: .leading, spacing: 6) {
                        SkiffFieldLabel(p.text("目标 HTTPS URL", "Target HTTPS URL"))
                        SkiffInputFrame {
                            TextField("https://…", text: $draft.target,
                                      prompt: Text("https://…").foregroundStyle(SkiffTheme.weak))
                                .font(.system(size: 14.5))
                                .foregroundStyle(SkiffTheme.ink)
                                .textFieldStyle(.plain)
                                .keyboardType(.URL)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                                .accessibilityIdentifier("skiff-connector-target")
                        }
                    }
                    HStack {
                        Text(p.text("请求方法", "HTTP method")).font(.system(size: 14)).foregroundStyle(SkiffTheme.ink)
                        Spacer()
                        Menu {
                            Picker(p.text("请求方法", "HTTP method"), selection: $draft.method) { Text("POST").tag("POST"); Text("PUT").tag("PUT") }
                        } label: {
                            HStack(spacing: 4) {
                                Text(draft.method).font(.system(size: 13.5, weight: .medium)).foregroundStyle(SkiffTheme.ink)
                                Image(systemName: "chevron.up.chevron.down").font(.system(size: 10)).foregroundStyle(SkiffTheme.muted)
                            }
                            .padding(.horizontal, 10).frame(height: 32)
                            .linearPanel(SkiffTheme.canvas, radius: 6)
                            .frame(minWidth: 44, minHeight: 44)
                            .contentShape(Rectangle())
                        }
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        SkiffFieldLabel(p.text("签名头", "Signature header"))
                        SkiffInputFrame {
                            TextField("X-Skiff-Signature-256", text: $draft.header)
                                .font(.system(size: 14))
                                .foregroundStyle(SkiffTheme.ink)
                                .textFieldStyle(.plain)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                        }
                    }
                    if !draft.clearSecret {
                        secretField(p.text("出站签名密钥（可选）", "Outbound signing secret (optional)"),
                                    value: $draft.outboundSecret,
                                    configured: source?.config.has_outbound_secret == true)
                    }
                    if source?.config.has_outbound_secret == true {
                        Toggle(p.text("清除出站密钥", "Clear outbound secret"), isOn: $draft.clearSecret)
                            .font(.system(size: 14))
                    }
                }
                .padding(14)
            }
        }

        if draft.outbound {
            VStack(alignment: .leading, spacing: 8) {
                SkiffSectionHeader(p.text("推送时机", "Send on"))
                SkiffGroupedCard {
                    if draft.inbound {
                        Toggle(p.text("入站完成后回传回复", "Return replies to incoming calls"), isOn: $draft.reply)
                            .font(.system(size: 14))
                            .padding(.horizontal, 14)
                            .padding(.vertical, 10)
                        SkiffHairlineDivider()
                    }
                    ForEach(Array(ConnectorDraft.eventKeys.enumerated()), id: \.element) { index, key in
                        if index > 0 { SkiffHairlineDivider() }
                        Toggle(eventLabel(key), isOn: Binding(get: { draft.events.contains(key) }, set: {
                            if $0 { draft.events.insert(key) } else { draft.events.remove(key) }
                        }))
                        .font(.system(size: 14))
                        .padding(.horizontal, 14)
                        .padding(.vertical, 10)
                    }
                }
            }
        }

        if !draft.inbound && !draft.outbound {
            Text(p.text("请开启接收或发送。", "Enable receiving or sending."))
                .font(.system(size: 13))
                .foregroundStyle(SkiffTheme.danger)
        }
    }

    private func menuRow<Content: View>(title: String, value: String, @ViewBuilder content: () -> Content) -> some View {
        Menu(content: content) {
            SkiffSurfaceRow(title: title, trailing: {
                HStack(spacing: 5) {
                    Text(value).font(.system(size: 13.5)).foregroundStyle(SkiffTheme.muted)
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 10, weight: .semibold)).foregroundStyle(SkiffTheme.weak)
                }
            })
        }
        .buttonStyle(.plain)
    }

    private func eventLabel(_ key: String) -> String {
        switch key {
        case "worker.completed": p.text("任务完成", "Task completed")
        case "worker.failed": p.text("任务失败", "Task failed")
        case "schedule.failed": p.text("定时任务失败", "Scheduled task failed")
        default: p.text("允许派派主动外发", "Allow Pai to send")
        }
    }
}

private struct ConnectorSecretRotation: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let row: Connector
    @State private var value = ""
    @State private var confirmingRotation = false
    @State private var credential: ConnectorWriteResponse?
    private var valid: Bool {
        return value.isEmpty || ((8...512).contains(value.count) && value == value.trimmingCharacters(in: .whitespacesAndNewlines) &&
            value.rangeOfCharacter(from: .controlCharacters) == nil)
    }
    var body: some View {
        if let credential {
            ConnectorCredential(result: credential)
        } else {
            VStack(spacing: 0) {
                ScrollView {
                    VStack(alignment: .leading, spacing: 14) {
                        SkiffSecureField(placeholder: p.text("平台签发的密钥（留空自动生成）", "Platform secret (leave blank to generate)"), text: $value)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                    .padding(18)
                }
            }
            .navigationTitle(row.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    SkiffSheetButton(.cancel) { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    SkiffSheetButton(.confirm(p.text("轮换密钥", "Rotate secret")), busy: state.busy) {
                        confirmingRotation = true
                    }
                    .disabled(state.busy || !valid)
                }
            }
            .alert(p.text("轮换密钥？", "Rotate secret?"), isPresented: $confirmingRotation) {
                Button(p.text("取消", "Cancel"), role: .cancel) {}
                Button(p.text("轮换密钥", "Rotate secret"), role: .destructive) {
                    Task {
                        do {
                            credential = try await state.rotateConnectorSecret(row, proposed: value)
                            state.showLocalToast(zh: "密钥已轮换", en: "Secret rotated", resourceType: "connector", resourceID: row.id)
                        } catch {
                            state.showLocalToast(zh: "操作失败，请重试。", en: "Operation failed. Try again.",
                                                 resourceType: "connector", resourceID: row.id, error: true)
                        }
                    }
                }
            } message: {
                Text(p.text("旧签名密钥将立即失效。", "The previous signing secret will stop working immediately."))
            }
            .skiffSheetNavigation()
        }
    }
}

private struct ConnectorDeliveries: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let row: Connector
    let choose: (String) -> Void
    var body: some View {
        let deliveries = state.memberConnectors(row.bot_id).first { $0.id == row.id }?.deliveries ?? []
        VStack(spacing: 0) {
            if deliveries.isEmpty {
                SkiffEmptyState(title: p.text("暂无投递", "No deliveries"), symbol: "tray")
            } else {
                ScrollView {
                    VStack(spacing: 8) {
                        ForEach(deliveries) { delivery in
                            Button {
                                guard let id = delivery.session_id else { return }
                                Task {
                                    do { try await state.prepareSourceConversation(row.bot_id, sessionID: id); choose(id) }
                                    catch {
                                        state.showLocalToast(zh: "暂时无法打开会话，请重试。", en: "Could not open the chat. Try again.",
                                                             resourceType: "connector", resourceID: row.id, error: true)
                                    }
                                }
                            } label: {
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(delivery.event_key.isEmpty ? webhookStatus(delivery.status, p) : delivery.event_key)
                                        .font(.system(size: 14, weight: .medium))
                                        .foregroundStyle(SkiffTheme.ink)
                                    Text(webhookStatus(delivery.status, p) + " · " + webhookDate(delivery.created_at, p))
                                        .font(.system(size: 12))
                                        .foregroundStyle(SkiffTheme.muted)
                                }
                                .padding(12)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .linearPanel(SkiffTheme.card, radius: 10)
                            }
                            .buttonStyle(.plain)
                            .disabled(delivery.session_id?.isEmpty != false)
                            .accessibilityIdentifier("skiff-connector-delivery-" + delivery.id)
                        }
                    }
                    .padding(16)
                }
            }
        }
        .navigationTitle(p.text("最近投递", "Recent deliveries"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { dismiss() }
            }
        }
        .skiffSheetNavigation()
    }
}
