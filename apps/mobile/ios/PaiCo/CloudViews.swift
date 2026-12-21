import SwiftUI
import SafariServices
import UIKit

extension Preferences {
    func cloudError(_ error: Error) -> String {
        switch error as? CloudFailure {
        case .authRequired, .notFound, .modelUnavailable, .quotaExhausted: message(SkiffError.http(400, (error as? CloudFailure)?.rawValue ?? ""))
        case .invalidCallback: text("请检查回调链接或授权码，然后重试。", "Check the callback link or authorization code, then try again.")
        case .storeUnavailable: text("密钥存储暂不可用，请稍后重试。", "Key storage is unavailable. Try again later.")
        case .directoryEmpty: text("此连接未返回可用模型。", "This connection returned no models.")
        case .accountChanged: text("账号已变化，请重新打开后再试。", "The account changed. Reopen it and try again.")
        case .directoryFailed: text("未能获取模型，请重试。", "Could not load models. Try again.")
        case .directoryDenied: text("无法访问模型目录，请检查密钥和套餐权限。", "Access denied. Check your key and plan permissions.")
        case .directoryUnsupported: text("此接口不支持获取模型目录。", "This endpoint does not support model discovery.")
        case .invalidSelection: text("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
        case .loginMissing: text("登录已过期，请重试。", "Sign-in expired. Try again.")
        case .agentMissing: text("账号已移除。", "Account removed.")
        case .testLimit: text("请稍后再测试。", "Wait a moment before testing again.")
        case .testFailed: text("连接失败，请检查账号和模型。", "Connection failed. Check the account and model.")
        case .setupRequired: text("请先完成派派引擎设置。", "Finish setting up Pai Engine first.")
        default: text("暂时无法连接派派引擎，请重试。", "Pai Engine isn’t reachable right now. Try again.")
        }
    }
}

extension AppState {
    func cloudChanged() {
        #if DEBUG
        if let fixture = cloudClient as? PreviewCloudClient {
            workspace.cloudSetup = fixture.setup
            return
        }
        #endif
        refreshCloudWorkspace()
    }
}

enum ServiceIcon: String {
    case chatGPT = "ServiceChatGPT", google = "ServiceGoogle", github = "ServiceGitHub"

    var image: some View {
        Image(rawValue).foregroundStyle(SkiffTheme.ink).accessibilityHidden(true)
    }
}

private extension CloudAccount {
    var icon: ServiceIcon? {
        guard !key else { return nil }
        switch provider {
        case "openai-codex": return .chatGPT
        case "google": return .google
        case "github-copilot": return .github
        default: return nil
        }
    }
}

extension View {
    func serviceTitle(_ title: String, icon: ServiceIcon?) -> some View {
        navigationTitle(title).toolbar {
            if let icon {
                ToolbarItem(placement: .principal) {
                    HStack(spacing: 7) {
                        icon.image
                        Text(title).font(.headline).lineLimit(1).minimumScaleFactor(0.7)
                    }.accessibilityAddTraits(.isHeader)
                }
            }
        }
    }
}

struct CloudPanel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let onboarding: Bool
    @State private var catalog: CloudCatalog?
    @State private var catalogError: String?
    @State private var reading = false
    private struct KeyForm: Identifiable {
        let account: CloudAccount?
        var id: String { account?.id ?? "new" }
    }
    @State private var keyForm: KeyForm?
    @State private var adding = false
    @State private var reconnect: CloudAccount?
    @State private var confirm: CloudAccount?
    @State private var test: CloudAccount?
    @State private var message: String?
    @State private var busy = false
    @State private var revision = 0
    private var personal: Bool { state.workspace.cloudSetup?.user_managed_models == true }

    var body: some View {
        Group {
            if onboarding {
                ScrollView {
                    VStack(spacing: 20) {
                        Text(p.text("云端模型账号", "Cloud model accounts")).font(.title2.bold())
                        content
                        Button(p.text("退出登录", "Sign out")) { Task { await state.signOut() } }
                            .frame(minHeight: 44).accessibilityIdentifier("cloud-sign-out")
                    }.frame(maxWidth: 520).padding(20).frame(maxWidth: .infinity)
                }.background(ProfileStyle.canvas)
            } else { content }
        }
        .task(id: [revision, state.cloudRefresh, personal ? 1 : 0]) {
            reading = true; catalogError = nil
            do {
                let result = try await state.cloudDirectory.catalog(state.cloudClient, refresh: state.cloudRefresh)
                guard !Task.isCancelled else { return }
                catalog = result; reading = false
                guard personal else { return }
                let ids = [result.chat?.account_id, result.exec?.account_id]
                for account in result.accounts where account.ready && ids.contains(account.id) {
                    guard !Task.isCancelled else { return }
                    do { _ = try await state.cloudDirectory.models(.init(account), client: state.cloudClient) }
                    catch {
                        guard !Task.isCancelled else { return }
                        if case SkiffError.expired = error { state.cloudSessionExpired(); return }
                        if case SkiffError.http(401, _) = error { state.cloudSessionExpired(); return }
                        if error as? CloudFailure == .platformManaged { state.refreshCloudWorkspace(); return }
                    }
                }
            } catch {
                guard !Task.isCancelled else { return }
                reading = false; catalogError = p.cloudError(error)
                if case SkiffError.expired = error { state.cloudSessionExpired() }
            }
        }
        .onChange(of: personal) { _, value in
            if !value { keyForm = nil; adding = false; reconnect = nil; test = nil; confirm = nil }
        }
        .sheet(item: $keyForm) { CloudKeyForm(account: $0.account, saved: changed) }
        .alert(p.text("移除 " + (confirm?.title ?? "") + "？", "Remove " + (confirm?.title ?? "") + "?"), isPresented: shown($confirm), presenting: confirm) { account in
            Button(p.text("移除", "Remove"), role: .destructive) { perform { try await state.cloudClient.removeCloudAgent(account.id, confirm: account.revision); changed() } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { _ in Text(p.text("移除后，派派引擎将无法再使用此账号下的模型。", "Pai Engine will no longer be able to use models from this account.")) }
        .alert(p.text("测试连接？", "Test connection?"), isPresented: shown($test), presenting: test) { account in
            Button(p.text("测试", "Test")) {
                perform {
                    try await state.cloudClient.testKey(account.id)
                    state.showLocalToast(zh: "连接成功", en: "Connected", resourceType: "cloud", resourceID: account.id)
                }
            }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { _ in Text(p.text("将请求一次模型，可能产生费用。", "A model request may incur charges.")) }
    }

    private func shown(_ value: Binding<CloudAccount?>) -> Binding<Bool> {
        Binding(get: { value.wrappedValue != nil }, set: { if !$0 { value.wrappedValue = nil } })
    }

    private var content: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let message { Text(message).font(.footnote).foregroundStyle(SkiffTheme.muted) }
            if let catalogError {
                Text(catalogError).foregroundStyle(SkiffTheme.danger)
                Button(p.text("重试", "Retry")) { revision += 1 }
            }
            if let catalog {
                if personal {
                    CloudChoice(target: .chat, value: catalog.chat, title: p.text("默认对话", "Default chat"), source: source) { selection in
                        self.catalog?.chat = selection
                        preferencesChanged()
                    }
                    if !onboarding {
                        CloudChoice(target: .exec, value: catalog.exec, title: p.text("默认执行", "Default execution"), source: source) { selection in
                            self.catalog?.exec = selection
                            preferencesChanged()
                        }
                    }
                    accountList(catalog.accounts.filter(\.linked))
                    SkiffSectionHeader("API Key") {
                        Button { keyForm = KeyForm(account: nil) } label: { addLabel }.accessibilityIdentifier("cloud-key-add")
                    }
                    if !catalog.accounts.contains(where: \.key) {
                        ProfileGroup {
                            Text(p.text("暂无 API Key", "No API keys")).foregroundStyle(SkiffTheme.muted)
                                .frame(maxWidth: .infinity, minHeight: 48)
                        }
                    }
                    ForEach(catalog.accounts.filter(\.key)) { a in
                        ProfileGroup {
                            HStack(spacing: 12) {
                                Image(systemName: "key").font(.title3).frame(width: 20).accessibilityHidden(true)
                                Button { keyForm = KeyForm(account: a) } label: {
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(a.displayName).lineLimit(1)
                                        Text(a.ready ? a.model.flatMap { $0.isEmpty ? nil : $0 } ?? p.text("已连接", "Connected") :
                                                a.status == "disabled" ? p.text("已停用", "Disabled") : p.text("暂不可用", "Unavailable"))
                                            .font(.caption).foregroundStyle(SkiffTheme.muted)
                                    }.frame(maxWidth: .infinity, minHeight: 48, alignment: .leading).contentShape(Rectangle())
                                }.accessibilityIdentifier("cloud-key-edit")
                                Menu {
                                    if a.ready && a.model?.isEmpty == false { Button(p.text("测试连接", "Test connection")) { test = a } }
                                    Button(a.status == "disabled" ? p.text("启用", "Enable") : p.text("停用", "Disable")) {
                                        perform {
                                            try await state.cloudClient.saveKey(a.id, fields: ["enabled": a.status == "disabled"])
                                            changed()
                                        }
                                    }
                                    Button(p.text("移除", "Remove"), role: .destructive) { confirm = a }
                                } label: { Image(systemName: "ellipsis").frame(width: 44, height: 44) }
                                    .accessibilityIdentifier("cloud-key-menu")
                            }.padding(.horizontal, 14).padding(.vertical, 6)
                        }
                    }
                } else {
                    SkiffSectionHeader(p.text("平台统一配置", "Managed by the platform"))
                    ProfileGroup {
                        SkiffLabeledValueRow(label: p.text("对话模型", "Chat model"), value: catalog.chat?.model ?? "—")
                        if let exec = catalog.exec { SkiffLabeledValueRow(label: p.text("云电脑执行", "Cloud execution"), value: exec.model) }
                    }.accessibilityIdentifier("cloud-platform-models")
                }
            } else if catalogError == nil { ProgressView() }
        }.foregroundStyle(SkiffTheme.ink).disabled(busy).font(.subheadline)
    }

    private var source: CloudSource {
        CloudSource(accounts: catalog?.accounts ?? [], reading: reading, error: catalogError, retry: { revision += 1 })
    }

    private var addLabel: some View {
        Label(p.text("添加", "Add"), systemImage: "plus").foregroundStyle(Color.accentColor).frame(minHeight: 44)
    }

    private func addAccount(empty: Bool) -> some View {
        Button { adding = true } label: {
            if empty {
                Label(p.text("添加账号", "Add account"), systemImage: "plus").foregroundStyle(Color.accentColor)
                    .frame(maxWidth: .infinity, minHeight: 48).contentShape(Rectangle())
            } else { addLabel }
        }
        .accessibilityIdentifier("cloud-account-add")
        .popover(isPresented: $adding) {
            CloudAddAccount(accounts: catalog?.accounts ?? [], reconnect: nil, completed: changed)
        }
    }

    @ViewBuilder private func accountList(_ accounts: [CloudAccount]) -> some View {
        SkiffSectionHeader(p.text("账号", "Accounts")) {
            if !accounts.isEmpty { addAccount(empty: false) }
        }
        ProfileGroup {
            if accounts.isEmpty { addAccount(empty: true) }
            ForEach(accounts) { a in
                if a.id != accounts.first?.id { ProfileSeparator(inset: 46) }
                Menu {
                    if a.status == "reauth" && !a.loginMethods.isEmpty {
                        Button(p.text("重新登录", "Sign in again")) { reconnect = a }
                    }
                    Button(p.text("移除账号", "Remove account"), role: .destructive) { confirm = a }
                } label: {
                    HStack(spacing: 12) {
                        if let icon = a.icon { icon.image.frame(width: 20) }
                        else { Image(systemName: "person.crop.circle").font(.title3).accessibilityHidden(true) }
                        VStack(alignment: .leading, spacing: 4) {
                            Text(a.title).font(.body)
                            HStack(spacing: 6) {
                                Circle().fill(a.ready ? ProfileStyle.verified : SkiffTheme.amber).frame(width: 6, height: 6)
                                Text(a.ready ? p.text("已连接", "Connected") : a.status == "reauth" ?
                                     p.text("需要重新登录", "Sign in again") : p.text("暂不可用", "Unavailable"))
                            }.font(.caption).foregroundStyle(SkiffTheme.muted)
                        }
                        Spacer()
                        Image(systemName: "ellipsis").foregroundStyle(SkiffTheme.muted)
                    }.padding(.horizontal, 14).padding(.vertical, 10).contentShape(Rectangle())
                }.accessibilityIdentifier("cloud-linked-" + a.provider)
                .popover(isPresented: Binding(get: { reconnect?.id == a.id }, set: { if !$0 { reconnect = nil } })) {
                    CloudAddAccount(accounts: [], reconnect: a, completed: changed)
                }
                if a.ready, let quota = a.quota {
                    TimelineView(.periodic(from: .now, by: 60)) { time in
                        QuotaLines(id: a.id, windows: quota.remainingWindows(now: time.date), sharedQuota: false)
                            .padding(.horizontal, 14)
                    }
                }
            }
        }
    }

    private func perform(_ operation: @escaping @MainActor () async throws -> Void) {
        busy = true; message = nil
        Task {
            defer { busy = false }
            do { try await operation() } catch { failure(error) }
        }
    }
    private func failure(_ error: Error) {
        if case SkiffError.expired = error { state.cloudSessionExpired(); return }
        if error as? CloudFailure == .platformManaged { state.refreshCloudWorkspace() }
        message = p.cloudError(error)
    }
    private func changed() {
        state.cloudDirectory.reset()
        catalog = nil
        preferencesChanged()
    }
    private func preferencesChanged() {
        state.cloudDirectory.invalidateListing()
        message = nil; revision += 1
        state.cloudChanged()
    }
}

struct CloudSource {
    var accounts: [CloudAccount] = []
    var reading = false
    var error: String?
    var retry: () -> Void
}

struct CloudChoice: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let target: CloudTarget
    let value: CloudSelection?
    let title: String
    var source: CloudSource? = nil
    var changed: ((CloudSelection?) -> Void)? = nil
    @State private var open = false

    private func detail(_ label: String, _ text: String) -> some View {
        HStack(spacing: 12) {
            Text(label).font(.subheadline).foregroundStyle(SkiffTheme.muted).fixedSize()
            Spacer(minLength: 0)
            Text(text).font(.subheadline.weight(.medium)).lineLimit(1)
        }.padding(.vertical, 8).frame(minHeight: 42)
    }

    var body: some View {
        Button { open = true } label: {
            if let source {
                let account = source.accounts.first { $0.id == value?.account_id }
                let empty = p.text("未设置", "Not set")
                let unavailable = p.text("不可用", "Unavailable")
                let name = account?.displayName ?? (value == nil ? empty : unavailable)
                VStack(spacing: 8) {
                    SkiffSectionHeader(title)
                    ProfileGroup {
                        HStack(spacing: 9) {
                            VStack(spacing: 0) {
                                detail(p.text("账号", "Account"), account?.usable == false ? unavailable + " · " + name : name)
                                ProfileSeparator(inset: 0)
                                detail(p.text("模型", "Model"), value.flatMap { $0.model.isEmpty ? nil : $0.model } ?? empty)
                            }
                            Image(systemName: "chevron.right").font(.footnote.weight(.medium)).foregroundStyle(SkiffTheme.muted)
                        }.padding(.horizontal, 14)
                    }
                }.contentShape(Rectangle())
            } else {
                HStack {
                    Text(title).layoutPriority(1)
                    Spacer()
                    Text(value?.model ?? p.text("继承", "Inherit")).foregroundStyle(SkiffTheme.muted).lineLimit(1)
                    Image(systemName: "chevron.right").foregroundStyle(SkiffTheme.muted)
                }.frame(minHeight: 48).padding(.horizontal, 14).contentShape(Rectangle())
                    .background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 16))
            }
        }
        .buttonStyle(.plain).accessibilityIdentifier(target == .chat ? "cloud-chat" : "cloud-choice")
        .sheet(isPresented: $open) {
            CloudPicker(target: target, title: title, source: source, changed: changed, confirmed: value, value: value)
                .presentationDetents([.medium, .large])
        }
        .onChange(of: state.workspace.cloudSetup?.user_managed_models) { _, _ in open = false }
    }
}

private struct CloudPicker: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let target: CloudTarget
    let title: String
    let source: CloudSource?
    let changed: ((CloudSelection?) -> Void)?
    let confirmed: CloudSelection?
    @State var value: CloudSelection?
    @State private var drafts: [CloudDirectory.Key: CloudSelection] = [:]
    @State private var localAccounts: [CloudAccount] = []
    @State private var reading = true
    @State private var accountError: String?
    @State private var accountAttempt = 0
    @State private var loaded: CloudDirectory.Key?
    @State private var snapshot: CloudDirectory.Snapshot?
    @State private var modelError: String?
    @State private var retry = 0
    @State private var saveError: String?
    @State private var busy = false
    @State private var cleared = false
    @State private var adding = false
    private var directory: CloudSource {
        source ?? CloudSource(accounts: localAccounts, reading: reading, error: accountError, retry: { accountAttempt += 1 })
    }
    private var accounts: [CloudAccount] {
        directory.accounts.filter(\.usable)
    }
    private var account: CloudAccount? { accounts.first { $0.id == value?.account_id } }
    private var key: CloudDirectory.Key? { account.map(CloudDirectory.Key.init) }
    private var entry: CloudDirectory.Snapshot? {
        guard let key else { return nil }
        if loaded == key, let snapshot { return snapshot }
        return state.cloudDirectory.snapshot(key)
    }
    private var rows: [CloudModel] { entry?.rows ?? [] }
    private var model: CloudModel? { rows.first { $0.id == value?.model } }
    private var levels: [String] { model?.thinking ?? [] }
    private var loading: Bool {
        guard key != nil, modelError == nil else { return false }
        if loaded == key, snapshot != nil { return false }
        return retry > 0 || entry?.fresh != true
    }
    private var ready: Bool { !directory.reading && directory.error == nil && !loading && modelError == nil && key != nil }
    private var valid: Bool {
        guard let value else { return cleared && target != .chat }
        return ready && model != nil && (value.thinking.map(levels.contains) ?? true)
    }
    private var issue: String? {
        if let error = directory.error { return error }
        if directory.reading { return nil }
        if value != nil && account == nil { return p.text("请重新连接该账号或选择其他账号", "Reconnect this account or choose another") }
        if accounts.isEmpty { return p.text("请先添加账号，再选择可用模型。", "Add an account to choose a model.") }
        guard let value, !loading else { return nil }
        if let modelError { return modelError }
        if rows.isEmpty { return p.text("暂无可用模型", "No models available") }
        if !value.model.isEmpty && model == nil {
            return p.text("原模型 \(value.model) 已不可用，请重新选择", "Model \(value.model) is unavailable. Choose another.")
        }
        if let level = value.thinking, !levels.contains(level) {
            return p.text("原思考深度 \(level) 已不可用，请重新选择", "Thinking level \(level) is unavailable. Choose again.")
        }
        return nil
    }
    private var loginAction: CloudAccount? {
        let eligible = directory.accounts.filter { !$0.loginMethods.isEmpty }
        return eligible.first { $0.status == "reauth" && ($0.id == value?.account_id || accounts.isEmpty) } ??
            eligible.first { !$0.linked }
    }
    private var thinkingTitle: String {
        if let level = value?.thinking { return level }
        if model != nil && levels.isEmpty { return p.text("不支持", "Not supported") }
        if value?.model.isEmpty == false { return p.text("默认", "Default") }
        return loading ? p.text("加载中…", "Loading…") : "—"
    }

    private func row(_ label: String, _ title: String, _ tag: String, options: [(String, String)],
                     selected: String?, pending: Bool = false, enabled: Bool = true, choose: @escaping (String) -> Void) -> some View {
        let active = enabled && !pending && !options.isEmpty
        return Menu {
            ForEach(options, id: \.0) { id, name in
                Button { if selected != id { choose(id); saveError = nil } } label: {
                    if selected == id { Label(name, systemImage: "checkmark") }
                    else if tag == "cloud-account", let icon = accounts.first(where: { $0.id == id })?.icon {
                        Label(name, image: icon.rawValue)
                    } else { Text(name) }
                }
            }
        } label: {
            HStack {
                Text(label).foregroundStyle(SkiffTheme.ink).fixedSize()
                Spacer()
                if tag == "cloud-account" { account?.icon?.image }
                Text(title).lineLimit(1).foregroundStyle(active ? Color.accentColor : SkiffTheme.muted)
                if pending { ProgressView().controlSize(.small) }
                else if active { Image(systemName: "chevron.down").font(.caption) }
            }.frame(minHeight: 44).contentShape(Rectangle())
        }.disabled(!active).accessibilityIdentifier(tag)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    row(p.text("账号", "Account"), account?.title ?? (directory.reading ? p.text("加载中…", "Loading…") :
                        accounts.isEmpty ? p.text("无可用账号", "No available accounts") : p.text("未选择", "Not selected")),
                        "cloud-account", options: accounts.map { ($0.id, $0.title) }, selected: value?.account_id,
                        pending: directory.reading, enabled: directory.error == nil && (accounts.count > 1 || account == nil)) { id in
                        guard let next = accounts.first(where: { $0.id == id }) else { return }
                        if let key { drafts[key] = value }
                        value = drafts[.init(next)] ?? CloudSelection(account_id: id, model: "")
                        cleared = false; modelError = nil; retry = 0
                    }
                    let placeholder = loading ? p.text("加载中…", "Loading…") : rows.isEmpty ? "—" : p.text("选择模型", "Choose model")
                    let title = value.flatMap { $0.model.isEmpty ? nil : $0.model } ?? placeholder
                    row(p.text("模型", "Model"), title, "cloud-model", options: rows.map { ($0.id, $0.id) },
                        selected: value?.model, pending: loading, enabled: ready) { id in
                        value?.model = id; value?.thinking = nil
                    }
                    row(p.text("思考深度", "Thinking"), thinkingTitle, "cloud-thinking",
                        options: [("", p.text("默认", "Default"))] + levels.map { ($0, $0) },
                        selected: value?.thinking ?? "", pending: loading, enabled: ready && !levels.isEmpty) {
                        value?.thinking = $0.isEmpty ? nil : $0
                    }
                } header: {
                    if target == .chat { Text(p.text("派派默认使用这个模型回复你的消息。", "Pai uses this model to reply by default.")) }
                    if target == .exec { Text(p.text("派派默认使用这个模型在云电脑上执行任务。", "Pai uses this model for cloud tasks by default.")) }
                }.textCase(nil)
                if let issue {
                    Section {
                        Text(issue).foregroundStyle(SkiffTheme.danger)
                        if directory.error != nil {
                            Button(p.text("重试", "Retry"), action: directory.retry)
                        } else if account == nil, let action = loginAction {
                            Button(action.linked ? p.text("重新登录 ", "Sign in again to ") + action.title : p.text("添加账号", "Add account")) {
                                adding = true
                            }.popover(isPresented: $adding) {
                                CloudAddAccount(accounts: directory.accounts,
                                                reconnect: action.linked ? action : nil) {
                                    state.cloudDirectory.reset()
                                    state.cloudChanged()
                                    directory.retry()
                                }
                            }
                        } else if account == nil {
                            Button(p.text("重试", "Retry"), action: directory.retry)
                        } else if modelError != nil || rows.isEmpty {
                            Button(modelError == nil ? p.text("刷新", "Refresh") : p.text("重试", "Retry")) { retry += 1 }
                        } else if model != nil && levels.isEmpty && value?.thinking != nil {
                            Button(p.text("恢复默认", "Use default")) { value?.thinking = nil }
                        }
                    }
                }
                if let saveError { Text(saveError).foregroundStyle(SkiffTheme.danger) }
                if target != .chat && confirmed != nil && value != nil {
                    Button(target == .exec ? p.text("清除", "Clear") : p.text("恢复继承", "Inherit")) {
                        value = nil; cleared = true; saveError = nil; modelError = nil
                    }
                }
            }
            .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { SkiffSheetButton(.cancel) { dismiss() }.disabled(busy) }
                ToolbarItem(placement: .confirmationAction) {
                    SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: busy, action: save)
                        .disabled(!valid || busy).accessibilityIdentifier("cloud-save")
                }
            }
            .disabled(busy).interactiveDismissDisabled(busy)
            .onChange(of: accounts.map(CloudDirectory.Key.init), initial: true) {
                if value == nil, confirmed == nil, !cleared, accounts.count == 1, let only = accounts.first {
                    value = CloudSelection(account_id: only.id, model: "")
                }
            }
            .onChange(of: confirmed) { old, new in if value == old && !cleared { value = new } }
            .task(id: [state.cloudRefresh, accountAttempt]) {
                guard source == nil else { return }
                reading = true; accountError = nil
                defer { if !Task.isCancelled { reading = false } }
                do {
                    let result = try await state.cloudDirectory.catalog(state.cloudClient, refresh: state.cloudRefresh)
                    if !Task.isCancelled { localAccounts = result.accounts }
                } catch { if !Task.isCancelled { accountError = failure(error) } }
            }
            .task(id: Request(key: key, attempt: retry)) { await load() }
            .task(id: snapshot?.at) {
                guard let snapshot, !snapshot.rows.isEmpty else { return }
                try? await Task.sleep(until: snapshot.at.advanced(by: .seconds(300)), clock: .continuous)
                guard !Task.isCancelled else { return }
                self.snapshot = nil
                modelError = p.text("模型目录已过期，请刷新", "Model list expired. Refresh to continue.")
            }
        }
    }

    private struct Request: Equatable {
        let key: CloudDirectory.Key?
        let attempt: Int
    }
    private func load() async {
        loaded = key; modelError = nil; snapshot = nil
        guard let key else { return }
        do {
            let result = try await state.cloudDirectory.models(key, client: state.cloudClient, force: retry > 0)
            guard !Task.isCancelled, key == self.key else { return }
            snapshot = result
        } catch {
            guard !Task.isCancelled, key == self.key else { return }
            snapshot = state.cloudDirectory.snapshot(key)
            modelError = failure(error, fallback: snapshot == nil ? p.text("模型加载失败", "Failed to load models") :
                p.text("模型未能刷新，显示上次结果", "Could not refresh. Showing previous models."))
        }
    }
    private func failure(_ error: Error, fallback: String? = nil) -> String {
        if case SkiffError.expired = error { state.cloudSessionExpired(); return p.text("请重新登录派派协作", "Sign in to PaiCo again") }
        if case SkiffError.http(401, _) = error { state.cloudSessionExpired(); return p.text("请重新登录派派协作", "Sign in to PaiCo again") }
        switch error as? CloudFailure {
        case .platformManaged: snapshot = nil; state.cloudDirectory.reset(); state.refreshCloudWorkspace()
        case .authRequired, .agentMissing:
            snapshot = nil; state.cloudDirectory.reset()
            return p.text("请重新连接该账号", "Reconnect this account")
        case .directoryDenied, .directoryFailed, .directoryUnsupported, .storeUnavailable, .directoryEmpty, .accountChanged: return p.cloudError(error)
        default: return fallback ?? p.cloudError(error)
        }
        return p.cloudError(error)
    }
    private func save() {
        guard valid, !busy else { return }
        let selection = value
        let owner = state.workspace.account?.user_id
        busy = true; saveError = nil
        Task {
            defer { busy = false }
            do {
                try await state.cloudClient.saveCloud(target, selection)
                guard state.workspace.account?.user_id == owner, state.workspace.cloudSetup?.user_managed_models == true else { return }
                if target == .chat && state.workspace.cloudSetup?.needsSetup == true { state.openExistingCloudWelcome() }
                if let changed { changed(selection) } else { state.refreshCloudWorkspace() }
                if case .bot(let id) = target, let i = state.workspace.bots.firstIndex(where: { $0.id == id }) { state.workspace.bots[i].chat = selection }
                if case .session(let id) = target, let i = state.conversations.firstIndex(where: { $0.id == id }) { state.conversations[i].chat = selection }
                dismiss()
            } catch {
                guard state.workspace.account?.user_id == owner else { return }
                let message = failure(error)
                switch error as? CloudFailure {
                case .invalidSelection, .directoryDenied, .directoryUnsupported, .directoryEmpty, .directoryFailed, .storeUnavailable, .accountChanged:
                    snapshot = nil
                    state.cloudDirectory.reset()
                    directory.retry()
                default: break
                }
                if selection != nil && snapshot == nil { modelError = message }
                else { saveError = message }
            }
        }
    }
}

@MainActor final class CloudLoginState: ObservableObject {
    enum Issue { case failed, expired, canceled, callback, network, poll, storeUnavailable }
    @Published private(set) var method: String?
    @Published private(set) var session: CloudLoginSession?
    @Published private(set) var busy = false
    @Published private(set) var submitted = false
    @Published private(set) var checking = false
    @Published private(set) var issue: Issue?
    private var closed = false
    var isOpen: Bool { !closed }
    private var chatGPT = false
    private var pollingStarted = false
    private var polls = 0
    private var networkFailures = 0

    func start(_ id: String, method: String, client: any CloudClient, usable: @escaping () -> Bool,
               accept: @escaping (CloudLoginSession) async -> Void, modeChanged: @escaping () -> Void, expiredIdentity: @escaping () -> Void) {
        guard !closed, !busy, usable() else { return }
        if let old = session?.pendingID {
            guard method != self.method else { return }
            Task { if usable() { _ = try? await client.cancelCloudLogin(old) } }
        }
        chatGPT = id == "oauth_openai-codex"
        self.method = method
        pollingStarted = false
        issue = nil; session = nil; busy = true; submitted = false; polls = 0; networkFailures = 0
        // Let an in-flight start return its ID even if the sheet is closed before the reply.
        Task {
            defer { busy = false }
            do {
                let next = try await client.startCloudLogin(id, method: method)
                if closed || !usable() {
                    if usable(), let id = next.pendingID { _ = try? await client.cancelCloudLogin(id) }
                    return
                }
                guard await canAccept(next, client: client) else { return }
                await accept(next)
            } catch SkiffError.expired {
                if !closed, usable() { expiredIdentity() }
            } catch {
                guard !closed, usable() else { return }
                switch error as? CloudFailure {
                case .platformManaged: modeChanged()
                case .storeUnavailable: issue = .storeUnavailable
                default: issue = .network
                }
            }
        }
    }

    private func canAccept(_ next: CloudLoginSession, client: any CloudClient) async -> Bool {
        guard chatGPT, let id = next.pendingID else { return true }
        // A slow provider may return the session before its challenge is ready.
        let preparing = next.flow == nil && next.auth_url == nil && next.user_code == nil
        let challenge = next.browserURL != nil && (method == "device_code" ? next.deviceCode != nil : next.flow == .callback_url)
        if let deadline = next.deadline, deadline > .now, preparing || challenge { return true }
        session = nil
        issue = (next.deadline ?? .distantFuture) <= .now ? .expired : .failed
        _ = try? await client.cancelCloudLogin(id)
        return false
    }

    func accept(_ next: CloudLoginSession, completed: () -> Void) {
        guard !closed, session?.pendingID == next.session_id || (session == nil && issue == nil) else { return }
        networkFailures = 0
        if issue == .poll { issue = nil }
        session = next.status == .pending ? next : nil
        switch next.status {
        case .pending: break
        case .completed:
            closed = true
            completed()
        case .expired: issue = .expired
        case .canceled: issue = .canceled
        case .failed: issue = .failed
        }
    }

    func poll(client: any CloudClient, usable: () -> Bool, accept: (CloudLoginSession) async -> Void, modeChanged: () -> Void, expiredIdentity: () -> Void) async {
        guard !Task.isCancelled, session != nil else { return }
        // SwiftUI cancels this task when inactive. Only a restart skips the first delay.
        var resuming = pollingStarted
        pollingStarted = true
        while !Task.isCancelled, !closed, usable(), let previous = session, let id = previous.pendingID {
            let wait = networkFailures == 0 && polls < 5 ? 2 : 4
            let immediate = resuming
            resuming = false
            if !immediate {
                let delay = min(Double(wait), max(0, previous.deadline?.timeIntervalSinceNow ?? .infinity))
                do { try await Task.sleep(for: .seconds(delay)) } catch { return }
            }
            guard !Task.isCancelled, !closed, usable(), session?.pendingID == id else { return }
            guard !busy, !checking else { continue }
            if !immediate, let deadline = previous.deadline, deadline <= .now {
                session = nil; issue = .expired
                _ = try? await client.cancelCloudLogin(id)
                return
            }
            do {
                checking = true
                defer { checking = false }
                polls += 1
                let next = try await client.cloudLogin(id)
                guard !Task.isCancelled, !closed, !busy, usable(), session?.pendingID == id else { continue }
                guard next.session_id == id else { continue }
                guard await canAccept(next, client: client) else { return }
                await accept(next)
            } catch SkiffError.expired {
                if !Task.isCancelled, !closed, usable(), session?.pendingID == id { expiredIdentity() }; return
            } catch {
                guard !Task.isCancelled, !closed, !busy, usable(), session?.pendingID == id else { continue }
                switch error as? CloudFailure {
                case .loginMissing: session = nil; issue = .expired
                case .platformManaged: modeChanged(); return
                default:
                    networkFailures += 1
                    if networkFailures >= 2, issue == nil { issue = .poll }
                }
            }
        }
    }

    func submit(_ callback: String, client: any CloudClient, usable: @escaping () -> Bool,
                accept: @escaping (CloudLoginSession) async -> Void, modeChanged: @escaping () -> Void, expiredIdentity: @escaping () -> Void) {
        guard !closed, !busy, !submitted, usable(), session?.flow == .callback_url || session?.flow == .copy_code, let id = session?.pendingID else { return }
        guard CloudLoginSession.validCallback(callback) else { issue = .callback; return }
        busy = true; issue = nil
        Task {
            defer { busy = false }
            do {
                let next: CloudLoginSession
                do { next = try await client.submitCloudCallback(id, callback: callback) }
                catch CloudFailure.loginNotPending { next = try await client.cloudLogin(id) }
                guard !closed, usable(), session?.pendingID == id, next.session_id == id else { return }
                submitted = true
                await accept(next)
            } catch SkiffError.expired {
                if !closed, usable() { expiredIdentity() }
            } catch {
                guard !closed, usable() else { return }
                switch error as? CloudFailure {
                case .invalidCallback: issue = .callback
                case .storeUnavailable: issue = .storeUnavailable
                case .loginMissing: session = nil; issue = .expired
                case .platformManaged: modeChanged()
                default: issue = .network
                }
            }
        }
    }

    func close(client: any CloudClient, usable: @escaping () -> Bool) {
        closed = true
        let id = session?.pendingID
        session = nil; issue = nil
        if let id { Task { if usable() { _ = try? await client.cancelCloudLogin(id) } } }
    }
}


private struct CloudAddAccount: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State private var height: CGFloat = 420
    let accounts: [CloudAccount]
    let reconnect: CloudAccount?
    let completed: () -> Void

    private var services: [CloudAccount] {
        accounts.filter { !$0.linked && !$0.loginMethods.isEmpty }
    }

    @ViewBuilder var body: some View {
        stack.frame(idealWidth: 440, idealHeight: height)
            .presentationCompactAdaptation(.sheet)
            .presentationDetents([.height(height), .large])
    }

    private var stack: some View {
        NavigationStack {
            if let reconnect { methods(reconnect) }
            else {
                page(p.text("添加账号", "Add account")) {
                    ProfileGroup {
                        if services.isEmpty {
                            Text(p.text("可用账号均已添加", "All available accounts added")).foregroundStyle(SkiffTheme.muted).padding()
                        }
                        ForEach(services) { account in
                            if account.id != services.first?.id { ProfileSeparator(inset: 48) }
                            NavigationLink {
                                methods(account)
                            } label: {
                                HStack(spacing: 12) {
                                    if let icon = account.icon { icon.image.frame(width: 20) }
                                    else { Image(systemName: "person.crop.circle").font(.title3).frame(width: 20).accessibilityHidden(true) }
                                    Text(account.title)
                                    Spacer()
                                    chevron
                                }.frame(minHeight: 50).padding(.horizontal, 16).contentShape(Rectangle())
                            }.accessibilityIdentifier("cloud-login-" + account.provider)
                        }
                    }
                }
            }
        }
    }

    private var chevron: some View {
        Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.muted)
    }

    @ViewBuilder private func methods(_ account: CloudAccount) -> some View {
        if let method = account.loginMethods.first, account.loginMethods.count == 1 || method == "device_code" {
            authorize(account, method)
        } else {
            page(account.title, icon: account.icon) {
                ProfileGroup {
                    ForEach(account.loginMethods, id: \.self) { method in
                        if method != account.loginMethods.first { ProfileSeparator(inset: 56) }
                        NavigationLink { authorize(account, method) } label: {
                            HStack(spacing: 14) {
                                Image(systemName: method == "device_code" ? "key" : method == "browser" ? "safari" : "doc.on.doc")
                                    .font(.title3).frame(width: 26)
                                VStack(alignment: .leading, spacing: 5) {
                                    Text(method == "device_code" ? p.text("设备码登录", "Device code") :
                                            method == "browser" ? p.text("浏览器登录", "Browser sign-in") : p.text("复制授权码", "Copy authorization code"))
                                        .font(.body.weight(.medium))
                                    Text(hint(method)).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                                        .fixedSize(horizontal: false, vertical: true)
                                }
                                Spacer(minLength: 0)
                                chevron
                            }.padding(.horizontal, 16).padding(.vertical, 16)
                                .frame(minHeight: 56).contentShape(Rectangle())
                        }.accessibilityIdentifier("cloud-method-" + method)
                    }
                }
            }
        }
    }

    private func hint(_ method: String) -> String {
        switch method {
        case "device_code": p.text("在授权页输入设备码，返回后自动确认", "Enter the code on the authorization page. Return to confirm automatically.")
        case "copy_code": p.text("授权后，复制授权码并粘贴到这里", "Copy the authorization code and paste it here.")
        default: p.text("授权后，粘贴完整返回链接", "Paste the full redirect URL after authorization.")
        }
    }

    private func authorize(_ account: CloudAccount, _ method: String) -> some View {
        let owner = state.workspace.account?.user_id
        return page(account.title) {
            CloudLoginSheet(client: state.cloudClient, account: account, method: method, preview: state.preview,
                canUseClient: { state.workspace.account?.user_id == owner && state.workspace.cloudSetup?.user_managed_models == true },
                expiredIdentity: state.cloudSessionExpired, completed: {
                    dismiss()
                    completed()
                    state.showLocalToast(zh: account.title + " 已连接", en: account.title + " connected",
                                         resourceType: "cloud", resourceID: account.id)
                }, modeChanged: { dismiss(); state.refreshCloudWorkspace() })
        }
    }

    private func page<Content: View>(_ title: String, icon: ServiceIcon? = nil, @ViewBuilder content: () -> Content) -> some View {
        ScrollView {
            content().padding(16).frame(maxWidth: .infinity)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = max(200, ceil($0) + 72) }
        }
        .scrollDismissesKeyboard(.never)
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .foregroundStyle(SkiffTheme.ink)
        .buttonStyle(.plain)
        .serviceTitle(title, icon: icon).navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { dismiss() }.accessibilityIdentifier("cloud-cancel-login")
            }
        }
    }
}

private struct CloudBrowser: UIViewControllerRepresentable {
    let url: URL
    func makeUIViewController(context: Context) -> SFSafariViewController { SFSafariViewController(url: url) }
    func updateUIViewController(_ controller: SFSafariViewController, context: Context) {}
}

private struct CloudLoginSheet: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var phase
    @StateObject private var flow = CloudLoginState()
    @State private var receiver = CloudCallback()
    @State private var browsing = false
    @State private var callback = ""
    @FocusState private var callbackFocused: Bool
    @State private var openFailed = false
    @State private var opening = false
    @State private var opened = false
    @State private var copyFailed = false
    @State private var retry = 0
    private enum Step { case code, help, address, alternative }
    @State private var step = Step.code
    let client: any CloudClient
    let account: CloudAccount
    let method: String
    let preview: Bool
    let canUseClient: () -> Bool
    let expiredIdentity: () -> Void
    let completed: () -> Void
    let modeChanged: () -> Void

    private var chatGPT: Bool { account.provider == "openai-codex" }
    private var usesCode: Bool { chatGPT && (flow.method ?? method) == "device_code" }
    private var canSwitch: Bool { account.loginMethods.contains("browser") }
    private var trouble: String { p.text("登录遇到问题？", "Trouble signing in?") }
    private var title: String {
        guard chatGPT else { return account.title }
        if usesCode && step == .help { return trouble }
        if usesCode && step == .alternative { return p.text("不用设备码登录", "Sign in without a code") }
        if flow.session?.flow == .callback_url { return p.text("粘贴返回链接", "Paste redirect URL") }
        return p.text("登录 ChatGPT 账号", "Sign in to ChatGPT")
    }

    private struct Poll: Equatable {
        let session: String?
        let online: Bool
        let retry: Int
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if usesCode { device }
            else { standardLogin }
        }
        .serviceTitle(title, icon: account.icon)
        .navigationBarBackButtonHidden(usesCode && (step != .code || copyFailed))
        .toolbar {
            if usesCode && (step != .code || copyFailed) {
                ToolbarItem(placement: .topBarLeading) {
                    Button {
                        step = step == .alternative ? .help : .code
                        copyFailed = false
                    } label: { Label(p.text("返回", "Back"), systemImage: "chevron.left") }
                        .accessibilityIdentifier("cloud-back")
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay { if phase != .active { ProfileStyle.canvas.ignoresSafeArea() } }
        .task { if flow.method == nil { start(method) } }
        .task(id: Poll(session: phase == .active ? flow.session?.pendingID : nil, online: !usesCode || state.networkAvailable != false, retry: retry)) {
            if phase == .active { await flow.poll(client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity) }
        }
        .sheet(isPresented: $browsing) {
            if let url = flow.session?.browserURL { CloudBrowser(url: url).ignoresSafeArea() }
        }
        .onChange(of: flow.session?.flow == .device_code ? nil : flow.session?.browserURL) { _, url in
            receiver.close()
            browsing = false
            guard let url, let session = flow.session else { return }
            guard !preview, session.flow == .callback_url, let deadline = session.deadline else { open(url); return }
            receiver.start(url, expires: deadline) { listening in
                guard flow.session?.pendingID == session.session_id else { return }
                guard canUseClient() else { receiver.close(); return }
                if listening { browsing = true } else { open(url) }
            } submit: { value in
                guard flow.session?.pendingID == session.session_id, canUseClient() else { return }
                browsing = false
                callback = value
                submitCallback()
            }
        }
        .onChange(of: flow.session?.pendingID) { _, id in
            callback = ""
            if id == nil { step = .code; copyFailed = false }
        }
        .onChange(of: flow.issue) { _, issue in if issue == .callback { callback = "" } }
        .onDisappear { receiver.close(); callback = ""; flow.close(client: client, usable: canUseClient) }
    }

    @ViewBuilder private var device: some View {
        if step == .help, flow.session?.deviceCode != nil || canSwitch {
            ProfileGroup {
                if flow.session?.deviceCode != nil {
                    option("link", p.text("网页没打开", "Page didn’t open"),
                           p.text("复制授权网址，在浏览器中打开。", "Copy the authorization URL and open it in your browser."), "cloud-help-url") { step = .address }
                    if canSwitch { ProfileSeparator(inset: 50) }
                }
                if canSwitch {
                    option("globe", p.text("无法使用设备码", "Can’t use a device code"),
                           p.text("改用浏览器登录，手动粘贴返回链接。", "Sign in with your browser and paste the redirect URL."), "cloud-method-browser") { step = .alternative }
                }
            }
        } else if step == .alternative {
            Label(p.text("在浏览器登录 ChatGPT 并确认授权。", "Sign in to ChatGPT in your browser and authorize access."), systemImage: "1.circle")
            Label(p.text("复制地址栏的完整返回链接，回到这里粘贴。", "Copy the full redirect URL from the address bar and paste it here."), systemImage: "2.circle")
            go(p.text("前往 ChatGPT", "Go to ChatGPT")) { start("browser") }
        } else if let session = flow.session, let url = session.browserURL, let code = session.deviceCode {
            let offline = flow.issue == .poll || state.networkAvailable == false
            if step == .address {
                warning(p.text("未能自动打开网页", "Couldn’t open the page"), p.text("在浏览器打开下方网址，输入设备码并确认。", "Open this URL in your browser, enter the device code and confirm."))
            } else if offline {
                networkWarning
            } else if copyFailed {
                warning(p.text("设备码未能复制", "Couldn’t copy the device code"), p.text("点设备码重试，或在 ChatGPT 手动输入。", "Tap the code to retry or enter it manually in ChatGPT."))
            } else if opened {
                clock(p.text("等待 ChatGPT 确认", "Waiting for ChatGPT"))
            }
            ProfileGroup {
                VStack(alignment: .leading, spacing: 4) {
                    Text(p.text("设备码", "Device code")).font(.footnote).foregroundStyle(SkiffTheme.muted)
                    Button {
                        copyFailed = !copy(code, session)
                    } label: {
                        HStack {
                            Text(code).font(.title.monospaced().weight(.semibold)).tracking(1.4)
                                .lineLimit(1).minimumScaleFactor(0.4).privacySensitive()
                            Spacer()
                            Image(systemName: "doc.on.doc").foregroundStyle(Color.accentColor).frame(width: 44, height: 44)
                        }.contentShape(Rectangle())
                    }.accessibilityIdentifier("cloud-copy-code")
                        .accessibilityLabel(p.text("复制设备码", "Copy device code")).accessibilityValue(code)
                    if step == .address {
                        Divider().padding(.vertical, 6)
                        Text(p.text("授权网址", "Authorization URL")).font(.footnote).foregroundStyle(SkiffTheme.muted)
                        Text(verbatim: url.absoluteString).font(.subheadline.weight(.medium)).privacySensitive()
                    }
                }.padding(.leading, 18).padding(.trailing, 12).padding(.vertical, 15)
            }
            if step == .address {
                SkiffPrimaryButton(title: p.text("复制授权网址", "Copy authorization URL"), fullWidth: true) {
                    _ = copy(url.absoluteString, session)
                }.accessibilityIdentifier("cloud-copy-url")
                link(p.text("重新打开网页", "Reopen page"), "cloud-browser") { open(url) }
            } else {
                if offline {
                    recheck
                } else if copyFailed {
                    go(p.text("前往 ChatGPT", "Go to ChatGPT")) { copyFailed = false; open(url) }
                } else {
                    if !opened {
                        Text(p.text("在 ChatGPT 粘贴设备码并确认授权。", "Paste the device code in ChatGPT and authorize access."))
                            .font(.subheadline).padding(.horizontal, 4)
                    }
                    go(opened ? p.text("重新复制并前往 ChatGPT", "Copy again and go to ChatGPT") :
                            p.text("复制设备码并前往 ChatGPT", "Copy code and go to ChatGPT")) {
                        copyFailed = !copy(code, session)
                        if !copyFailed { open(url) }
                    }
                }
                help
            }
        } else if flow.issue == .poll {
            networkWarning
            recheck
            if canSwitch { help }
        } else if let issue = flow.issue {
            if issue == .expired { clock(p.text("设备码已过期", "Device code expired")) }
            else { Text(message(issue)).foregroundStyle(SkiffTheme.danger).accessibilityIdentifier("cloud-login-error") }
            SkiffPrimaryButton(title: issue == .expired ? p.text("获取新设备码", "Get a new device code") : p.text("重试", "Retry"), fullWidth: true) {
                start("device_code")
            }.disabled(flow.busy).accessibilityIdentifier("cloud-retry-login")
            if canSwitch { help }
        } else {
            status(p.text("正在获取设备码…", "Getting a device code…"))
            if canSwitch, !flow.busy { help }
        }
    }

    private var networkWarning: some View {
        warning(p.text("暂时无法确认登录状态", "Can’t check sign-in status"), p.text("请检查网络连接，无需重复授权。", "Check your connection. You don’t need to authorize again."))
    }

    private var recheck: some View {
        SkiffPrimaryButton(title: p.text("重新检查", "Check again"), busy: flow.checking, fullWidth: true) { retry += 1 }
            .disabled(flow.checking).accessibilityIdentifier("cloud-check")
    }

    private var help: some View { link(trouble, "cloud-help") { step = .help } }

    private func option(_ symbol: String, _ title: String, _ hint: String, _ id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack(spacing: 12) {
                Image(systemName: symbol).frame(width: 22)
                VStack(alignment: .leading, spacing: 4) {
                    Text(title).font(.body.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                    Text(hint).font(.footnote).fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.caption)
            }.foregroundStyle(SkiffTheme.muted).padding(16).contentShape(Rectangle())
        }.accessibilityIdentifier(id)
    }

    private func link(_ text: String, _ id: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Text(text)
                Image(systemName: "chevron.right").font(.caption)
            }.font(.subheadline).foregroundStyle(SkiffTheme.muted)
                .frame(maxWidth: .infinity, minHeight: 44).contentShape(Rectangle())
        }.accessibilityIdentifier(id)
    }

    private func go(_ text: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Text(text).font(.callout.weight(.semibold)).multilineTextAlignment(.center)
                Image(systemName: "arrow.up.right")
            }.padding(.vertical, 10).frame(minHeight: 50)
        }.buttonStyle(SkiffPrimaryButtonStyle(fullWidth: true)).disabled(opening || flow.busy)
            .accessibilityIdentifier("cloud-browser")
    }

    private func warning(_ title: String, _ hint: String) -> some View {
        VStack(alignment: .leading, spacing: 9) {
            HStack {
                Image(systemName: "exclamationmark.circle").foregroundStyle(SkiffTheme.amber)
                Text(title).font(.headline).accessibilityIdentifier("cloud-login-error")
            }
            Text(hint).font(.subheadline)
        }.padding(.horizontal, 4)
    }

    private func clock(_ text: String) -> some View {
        Label(text, systemImage: "clock").font(.body.weight(.medium)).frame(maxWidth: .infinity)
            .accessibilityIdentifier("cloud-clock")
    }

    private func copy(_ value: String, _ session: CloudLoginSession) -> Bool {
        guard phase == .active, canUseClient(), session.pendingID == flow.session?.pendingID else { return false }
        if state.manualPreview {
            state.showLocalToast(zh: "预览内容未复制", en: "Preview not copied.", resourceType: "clipboard", resourceID: "", informational: true)
            return false
        }
        #if DEBUG
        if usesCode, preview, !copyFailed, ProcessInfo.processInfo.arguments.contains("--preview-copy-error") {
            return state.copyText(value, expiresAt: .distantPast)
        }
        #endif
        return state.copyText(value, expiresAt: min(session.deadline ?? .distantFuture, .now.addingTimeInterval(60)))
    }

    @ViewBuilder private var standardLogin: some View {
        if let session = flow.session, let url = session.browserURL {
            if let code = session.deviceCode {
                Text(account.provider == "kimi-coding" || account.provider == "xai" ?
                     p.text("打开授权页确认，如有提示再输入设备码，返回后自动确认。", "Open the authorization page. Enter the code if prompted, then return to confirm automatically.") :
                     p.text("在授权页输入设备码，返回后自动确认。", "Enter the code on the authorization page. Return to confirm automatically."))
                ProfileGroup {
                    Button {
                        _ = copy(code, session)
                    } label: {
                        HStack {
                            Text(code).font(.title3.monospaced()).privacySensitive()
                            Spacer()
                            Image(systemName: "doc.on.doc")
                                .accessibilityLabel(p.text("复制设备码", "Copy device code"))
                        }.padding().contentShape(Rectangle())
                    }.accessibilityIdentifier("cloud-copy-code")
                }
            }
            if !flow.submitted && session.flow != .device_code {
                Text(chatGPT ?
                     p.text("授权后，粘贴浏览器地址栏里的完整链接。即使返回页无法打开，也请复制完整地址。",
                            "After authorizing, paste the full URL from the browser’s address bar, even if the page doesn’t load.") :
                     account.provider == "google" ?
                     p.text("授权后，粘贴 Google 提供的授权码或完整返回链接。", "After authorization, paste the code from Google or the full redirect URL.") :
                     session.flow == .copy_code ?
                     p.text("授权后，复制完整授权码并粘贴到这里。", "Copy the entire authorization code and paste it here.") :
                     p.text("若未自动连接，即使网页打不开，也请复制浏览器地址栏的完整链接，粘贴到这里。",
                            "If sign-in doesn’t finish automatically, copy the full URL from the browser’s address bar and paste it here, even if the page won’t load."))
                HStack {
                    callbackField
                    if chatGPT {
                        if preview {
                            Button(p.text("粘贴", "Paste")) {
                                if !state.manualPreview { callback = state.copyPasteboard.string ?? "" }
                            }.disabled(state.manualPreview).frame(minWidth: 44, minHeight: 44)
                        } else {
                            PasteButton(payloadType: String.self) { values in
                                guard flow.session?.pendingID == session.session_id, canUseClient() else { return }
                                callback = values.first ?? ""
                            }.labelStyle(.titleOnly).buttonBorderShape(.roundedRectangle)
                        }
                    }
                }
                callbackButton
            }
            if !flow.submitted {
                if openFailed {
                    Text(p.text("未能打开授权页，请重试。", "Could not open the authorization page. Try again."))
                        .foregroundStyle(SkiffTheme.danger).accessibilityIdentifier("cloud-open-error")
                }
                SkiffSecondaryButton(title: openFailed ? p.text("重试", "Retry") :
                    session.flow == .device_code ? p.text("打开授权页", "Open authorization page") :
                    chatGPT ? p.text("重新打开授权页", "Reopen authorization page") : p.text("重新打开浏览器", "Reopen browser"), fullWidth: true) {
                    open(url)
                }.accessibilityIdentifier("cloud-browser")
            }
            if session.flow == .device_code || flow.submitted || flow.busy {
                status(p.text("等待授权…", "Waiting for authorization…"))
            }
        } else if flow.busy || flow.session != nil {
            status(p.text("正在准备授权页…", "Preparing the authorization page…"))
        }
        if let issue = flow.issue {
            Text(message(issue)).font(.subheadline).foregroundStyle(SkiffTheme.danger)
                .accessibilityIdentifier("cloud-login-error")
            if flow.session == nil {
                SkiffSecondaryButton(title: p.text("重试", "Retry"), fullWidth: true) { start(flow.method ?? method) }.disabled(flow.busy)
                    .accessibilityIdentifier("cloud-retry-login")
            }
        }
        if chatGPT, !flow.busy, !flow.submitted || flow.session == nil, account.loginMethods.contains("device_code") {
            link(p.text("改用设备码登录", "Use device code"), "cloud-method-device_code") { start("device_code") }
        }
    }

    private func open(_ url: URL) {
        guard !opening, canUseClient(), let id = flow.session?.pendingID, flow.session?.browserURL == url,
              (flow.session?.deadline ?? .distantFuture) > .now else { return }
        openFailed = false
        opening = true
        func result(_ accepted: Bool) {
            guard flow.isOpen, flow.session?.pendingID == id, canUseClient() else { return }
            opening = false
            if usesCode {
                opened = accepted
                step = accepted ? .code : .address
            } else { openFailed = !accepted }
        }
        if preview { result(!ProcessInfo.processInfo.arguments.contains("--preview-cloud-open-error")) }
        else { openURL(url, completion: result) }
    }

    private var callbackField: some View {
        SecureField(account.provider == "google" ? p.text("授权码或完整返回链接", "Code or full redirect URL") :
                    flow.session?.flow == .copy_code ? p.text("完整授权码", "Authorization code") :
                    p.text("完整返回链接", "Full redirect URL"), text: $callback)
            .focused($callbackFocused).textContentType(.oneTimeCode)
            .textInputAutocapitalization(.never).autocorrectionDisabled()
            .submitLabel(.go)
            .onSubmit(submitCallback)
            .padding(.horizontal, 12).frame(minHeight: 44).linearPanel(SkiffTheme.card, radius: 8)
            .accessibilityIdentifier("cloud-callback")
    }

    private var callbackButton: some View {
        SkiffPrimaryButton(title: chatGPT ? p.text("完成登录", "Finish sign-in") : p.text("提交", "Submit"), fullWidth: true, action: submitCallback)
            .disabled(flow.busy || !CloudLoginSession.validCallback(callback.trimmingCharacters(in: .whitespacesAndNewlines)))
            .accessibilityIdentifier("cloud-submit-callback")
    }

    private func submitCallback() {
        let value = callback.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !flow.busy, CloudLoginSession.validCallback(value) else { return }
        callbackFocused = false
        receiver.close()
        flow.submit(value, client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity)
    }

    private func status(_ title: String) -> some View {
        HStack(spacing: 8) { ProgressView().controlSize(.small); Text(title).font(.subheadline) }
            .foregroundStyle(SkiffTheme.muted)
    }

    private func start(_ selected: String) {
        receiver.close()
        callback = ""; openFailed = false; opening = false; opened = false; copyFailed = false; step = .code
        flow.start(account.id, method: selected, client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity)
    }

    private func accept(_ next: CloudLoginSession) async {
        guard flow.isOpen, canUseClient() else { return }
        if flow.submitted { callback = "" }
        flow.accept(next, completed: completed)
    }

    private func message(_ issue: CloudLoginState.Issue) -> String {
        switch issue {
        case .failed: p.text("未能完成登录，请重试。", "Sign-in didn’t complete. Try again.")
        case .expired: p.cloudError(CloudFailure.loginMissing)
        case .canceled: p.text("登录已取消。", "Sign-in was canceled.")
        case .callback: p.cloudError(CloudFailure.invalidCallback)
        case .storeUnavailable: p.cloudError(CloudFailure.storeUnavailable)
        case .poll: p.text("暂时无法确认授权状态，正在重试…", "Unable to check authorization. Retrying…")
        case .network: p.cloudError(CloudFailure.unavailable)
        }
    }
}
