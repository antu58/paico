import SwiftUI
import UIKit

private extension Preferences {
    func cloudError(_ error: Error) -> String {
        switch error as? CloudFailure {
        case .authRequired, .notFound, .modelUnavailable, .quotaExhausted: message(SkiffError.http(400, (error as? CloudFailure)?.rawValue ?? ""))
        case .invalidCallback: text("请检查回调链接或授权码，然后重试。", "Check the callback link or authorization code, then try again.")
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

struct CloudPanel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let onboarding: Bool
    @State private var catalog: CloudCatalog?
    @State private var catalogError: String?
    @State private var reading = false
    @State private var login: CloudAccount?
    @State private var edit: CloudAccount?
    @State private var keyForm = false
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
                }.background(SkiffTheme.canvas)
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
            if !value { login = nil; keyForm = false; test = nil; confirm = nil }
        }
        .sheet(item: $login) { account in
            let owner = state.workspace.account?.user_id
            NavigationStack {
                CloudLoginSheet(client: state.cloudClient, account: account, preview: state.preview,
                    canUseClient: { state.workspace.account?.user_id == owner },
                    expiredIdentity: state.cloudSessionExpired, completed: { login = nil; changed() },
                    modeChanged: { login = nil; state.refreshCloudWorkspace() })
            }
        }
        .sheet(isPresented: $keyForm) { CloudKeyForm(account: edit, saved: changed) }
        .alert(p.text("移除账号？", "Remove account?"), isPresented: shown($confirm), presenting: confirm) { account in
            Button(p.text("移除", "Remove"), role: .destructive) { remove(account, confirm: true) }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { _ in Text(p.text("相关对话或任务需要重新配置。", "Affected chats or tasks will need to be reconfigured.")) }
        .alert(p.text("测试连接？", "Test connection?"), isPresented: shown($test), presenting: test) { account in
            Button(p.text("测试", "Test")) {
                perform {
                    try await state.cloudClient.testKey(account.id)
                    message = p.text("连接成功", "Connected")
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
                    if !onboarding && (catalog.exec != nil || catalog.accounts.contains { $0.id == "oauth_google" && $0.ready }) {
                        CloudChoice(target: .exec, value: catalog.exec, title: p.text("云电脑执行", "Cloud execution"), source: source) { selection in
                            self.catalog?.exec = selection
                            preferencesChanged()
                        }
                    }
                    SkiffSectionHeader(p.text("账号登录", "Account sign-in"))
                    ProfileGroup {
                        ForEach(catalog.accounts.filter { !$0.key }) { a in
                            if a.id != catalog.accounts.first?.id { ProfileSeparator() }
                            HStack {
                                Button {
                                    login = a
                                } label: {
                                    HStack {
                                        Text(p.text("登录 " + a.title + " 账号", "Sign in to " + a.title))
                                        Spacer()
                                        if a.ready { Image(systemName: "checkmark.circle").foregroundStyle(SkiffTheme.success) }
                                        else if a.status == "reauth" { Image(systemName: "exclamationmark.circle") }
                                        else { Image(systemName: "chevron.right").foregroundStyle(SkiffTheme.muted) }
                                    }.frame(minHeight: 48).contentShape(Rectangle())
                                }.disabled(a.methods?.isEmpty != false).accessibilityIdentifier("cloud-login-" + a.provider)
                                if a.status != "disconnected" { trash(a) }
                            }.padding(.horizontal, 14)
                        }
                    }
                    SkiffSectionHeader("API Key") {
                        Button(p.text("添加", "Add")) { edit = nil; keyForm = true }.accessibilityIdentifier("cloud-key-add")
                    }
                    ForEach(catalog.accounts.filter(\.key)) { a in
                        ProfileGroup {
                            HStack {
                                Button { edit = a; keyForm = true } label: {
                                    VStack(alignment: .leading) {
                                        Text(a.title)
                                        Text(a.model ?? "").font(.caption).foregroundStyle(SkiffTheme.muted)
                                    }
                                }
                                Spacer()
                                Menu {
                                    if a.ready { Button(p.text("测试连接", "Test connection")) { test = a } }
                                    Button(a.status == "disabled" ? p.text("启用", "Enable") : p.text("停用", "Disable")) {
                                        perform {
                                            try await state.cloudClient.saveKey(a.id, fields: ["enabled": a.status == "disabled"])
                                            changed()
                                        }
                                    }
                                    Button(p.text("移除", "Remove"), role: .destructive) { remove(a) }
                                } label: { Image(systemName: "ellipsis").frame(width: 44, height: 44) }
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

    private func trash(_ a: CloudAccount) -> some View {
        SkiffIconButton(symbol: "trash", label: p.text("移除", "Remove")) { remove(a) }
    }
    private func remove(_ a: CloudAccount, confirm: Bool = false) {
        perform {
            do { try await state.cloudClient.removeCloudAgent(a.id, confirm: confirm ? a.revision ?? "" : nil); changed() }
            catch CloudFailure.confirmLast { self.confirm = a }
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

    var body: some View {
        Button { open = true } label: {
            ProfileGroup {
                HStack {
                    Text(title)
                    Spacer()
                    Text(value?.model ?? (target == .chat || target == .exec ? p.text("选择模型", "Choose model") : p.text("继承", "Inherit")))
                        .foregroundStyle(SkiffTheme.muted).lineLimit(1)
                    Image(systemName: "chevron.right").foregroundStyle(SkiffTheme.muted)
                }.frame(minHeight: 48).padding(.horizontal, 14)
            }
        }.buttonStyle(.plain).accessibilityIdentifier(target == .chat ? "cloud-chat" : "cloud-choice")
        .sheet(isPresented: $open) {
            CloudPicker(target: target, title: title, source: source, changed: changed, confirmed: value, value: value)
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
    private var directory: CloudSource {
        source ?? CloudSource(accounts: localAccounts, reading: reading, error: accountError, retry: { accountAttempt += 1 })
    }
    private var accounts: [CloudAccount] {
        directory.accounts.filter { $0.ready && (target != .exec || $0.id == "oauth_google") }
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
        if accounts.isEmpty { return p.text("暂无已连接账号", "No accounts connected") }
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
                    if selected == id { Label(name, systemImage: "checkmark") } else { Text(name) }
                }
            }
        } label: {
            HStack {
                Text(label).foregroundStyle(SkiffTheme.ink).fixedSize()
                Spacer()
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
                    let saved = directory.accounts.first { $0.id == value?.account_id }
                    row(p.text("账号", "Account"), saved?.title ?? (directory.reading ? p.text("加载中…", "Loading…") : p.text("选择账号", "Choose account")),
                        "cloud-account", options: accounts.map { ($0.id, $0.title) }, selected: value?.account_id,
                        pending: directory.reading, enabled: directory.error == nil) { id in
                        guard let next = accounts.first(where: { $0.id == id }) else { return }
                        if let key { drafts[key] = value }
                        value = drafts[.init(next)] ?? CloudSelection(account_id: id, model: "")
                        cleared = false; modelError = nil; retry = 0
                    }
                    let placeholder = loading ? p.text("加载中…", "Loading…") : p.text("选择模型", "Choose model")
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
                }
                if let issue {
                    Section {
                        Text(issue).foregroundStyle(SkiffTheme.danger)
                        if directory.error != nil || account == nil {
                            Button(p.text("重试", "Retry"), action: directory.retry)
                        } else if modelError != nil || rows.isEmpty {
                            Button(modelError == nil ? p.text("刷新", "Refresh") : p.text("重试", "Retry")) { retry += 1 }
                        } else if model != nil && levels.isEmpty && value?.thinking != nil {
                            Button(p.text("恢复默认", "Use default")) { value?.thinking = nil }
                        }
                    }
                }
                if let saveError { Text(saveError).foregroundStyle(SkiffTheme.danger) }
                if target != .chat && value != nil {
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
                if selection != nil && snapshot == nil { modelError = message }
                else { saveError = message }
            }
        }
    }
}

@MainActor final class CloudLoginState: ObservableObject {
    enum Issue { case failed, expired, canceled, callback, network }
    @Published private(set) var method: String?
    @Published private(set) var session: CloudLoginSession?
    @Published private(set) var busy = false
    @Published private(set) var submitted = false
    @Published private(set) var issue: Issue?
    private var closed = false
    var isOpen: Bool { !closed }
    private var pollingStarted = false
    private var polls = 0
    private var networkFailures = 0

    func start(_ id: String, method: String, client: any CloudClient, usable: @escaping () -> Bool,
               accept: @escaping (CloudLoginSession) async -> Void, modeChanged: @escaping () -> Void, expiredIdentity: @escaping () -> Void) {
        guard !closed, !busy, session == nil, usable() else { return }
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
                await accept(next)
            } catch SkiffError.expired {
                if usable() { expiredIdentity() }
            } catch {
                guard !closed, usable() else { return }
                if error as? CloudFailure == .platformManaged { modeChanged() } else { issue = .network }
            }
        }
    }

    func accept(_ next: CloudLoginSession, completed: () -> Void) {
        guard !closed, session == nil || session?.session_id == next.session_id else { return }
        networkFailures = 0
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
            let wait = networkFailures > 0 ? min(15, 2 << min(networkFailures, 3)) : (polls < 5 ? 2 : 4)
            let immediate = resuming
            resuming = false
            if !immediate {
                do { try await Task.sleep(for: .seconds(wait)) } catch { return }
            }
            guard !Task.isCancelled, !closed, usable(), session?.pendingID == id else { return }
            guard !busy else { continue }
            if !immediate, let deadline = previous.deadline, deadline <= .now {
                session = nil; issue = .expired
                _ = try? await client.cancelCloudLogin(id)
                return
            }
            do {
                polls += 1
                let next = try await client.cloudLogin(id)
                guard !Task.isCancelled, !closed, !busy, usable(), session?.pendingID == id else { continue }
                await accept(next)
            } catch SkiffError.expired {
                if usable() { expiredIdentity() }; return
            } catch {
                guard !Task.isCancelled, !closed, !busy, session?.pendingID == id else { continue }
                switch error as? CloudFailure {
                case .loginMissing: session = nil; issue = .expired
                case .platformManaged: modeChanged(); return
                default: networkFailures += 1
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
                guard !closed, usable() else { return }
                submitted = true
                await accept(next)
            } catch SkiffError.expired {
                if usable() { expiredIdentity() }
            } catch {
                guard !closed, usable() else { return }
                switch error as? CloudFailure {
                case .invalidCallback: issue = .callback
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

private struct CloudLoginSheet: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var phase
    @StateObject private var flow = CloudLoginState()
    @State private var callback = ""
    @FocusState private var callbackFocused: Bool
    @State private var copied = false
    let client: any CloudClient
    let account: CloudAccount
    let preview: Bool
    let canUseClient: () -> Bool
    let expiredIdentity: () -> Void
    let completed: () -> Void
    let modeChanged: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if flow.method == nil {
                        ForEach(account.methods ?? [], id: \.self) { method in
                            SkiffSecondaryButton(title: method == "browser" ? p.text("浏览器登录", "Browser sign-in") :
                                method == "copy_code" ? p.text("复制授权码", "Copy authorization code") : p.text("使用设备码", "Use device code")) {
                                start(method)
                            }.accessibilityIdentifier("cloud-method-" + method)
                        }
                    } else if let session = flow.session {
                        if let url = session.browserURL {
                            if let code = session.deviceCode {
                                SkiffGroupedCard {
                                    HStack {
                                        if phase == .active { Text(code).monospaced().accessibilityIdentifier("cloud-device-code") }
                                        Spacer()
                                        SkiffIconButton(symbol: copied ? "checkmark" : "doc.on.doc", label: p.text("复制设备码", "Copy device code")) {
                                            if !preview {
                                                UIPasteboard.general.setItems([["public.utf8-plain-text": code]], options: [
                                                    .localOnly: true, .expirationDate: min(session.deadline ?? .distantFuture, .now.addingTimeInterval(60))
                                                ])
                                            }
                                            copied = true
                                        }.accessibilityIdentifier("cloud-copy-code")
                                    }.padding(8)
                                }
                            }
                            SkiffPrimaryButton(title: p.text("在浏览器中授权", "Authorize in browser")) {
                                if !preview { openURL(url) }
                            }.accessibilityIdentifier("cloud-browser")
                            if session.flow != .device_code && !flow.submitted {
                                if UIDevice.current.userInterfaceIdiom == .pad {
                                    HStack(spacing: 8) { callbackField; callbackButton }
                                } else {
                                    callbackField
                                    callbackButton
                                }
                            }
                            if session.flow == .device_code || flow.submitted || flow.busy {
                                status(p.text("等待授权…", "Waiting for authorization…"))
                            }
                        } else { status(p.text("正在准备授权页…", "Preparing the authorization page…")) }
                    } else if flow.busy { status(p.text("正在准备授权页…", "Preparing the authorization page…")) }
                    if let issue = flow.issue {
                        Text(message(issue)).font(.subheadline).foregroundStyle(SkiffTheme.danger)
                            .accessibilityIdentifier("cloud-login-error")
                        if flow.session == nil, let method = flow.method {
                            SkiffSecondaryButton(title: p.text("重试", "Retry")) { start(method) }.disabled(flow.busy)
                                .accessibilityIdentifier("cloud-retry-login")
                        }
                    }
                }.frame(maxWidth: 520, alignment: .leading).padding(20).frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.never)
        }
        .foregroundStyle(SkiffTheme.ink)
        .navigationTitle(account.title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) {
                    flow.close(client: client, usable: canUseClient)
                    dismiss()
                }
                .accessibilityIdentifier("cloud-cancel-login")
            }
        }
        .skiffSheetNavigation()
        .overlay { if phase != .active { SkiffTheme.canvas.ignoresSafeArea() } }
        .task { if flow.method == nil, account.methods?.count == 1, let method = account.methods?.first { start(method) } }
        .task(id: phase == .active ? flow.session?.pendingID : nil) {
            if phase == .active { await flow.poll(client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity) }
        }
        .onChange(of: flow.session?.pendingID) { _, _ in callback = "" }
        .onDisappear { callback = ""; flow.close(client: client, usable: canUseClient) }
    }

    private var callbackField: some View {
        SecureField(flow.session?.flow == .copy_code ? p.text("授权码 code#state", "Code#state") : p.text("回跳链接", "Redirect URL"), text: $callback)
            .focused($callbackFocused)
            .textInputAutocapitalization(.never).autocorrectionDisabled()
            .submitLabel(.go)
            .onSubmit(submitCallback)
            .padding(.horizontal, 12).frame(minHeight: 44).linearPanel(SkiffTheme.card, radius: 8)
            .accessibilityIdentifier("cloud-callback")
    }

    private var callbackButton: some View {
        SkiffSecondaryButton(title: p.text("提交", "Submit"), action: submitCallback)
            .disabled(flow.busy || !CloudLoginSession.validCallback(callback.trimmingCharacters(in: .whitespacesAndNewlines)))
            .accessibilityIdentifier("cloud-submit-callback")
    }

    private func submitCallback() {
        let value = callback.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !flow.busy, CloudLoginSession.validCallback(value) else { return }
        callbackFocused = false
        callback = ""
        flow.submit(value, client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity)
    }

    private func status(_ title: String) -> some View {
        HStack(spacing: 8) { ProgressView().controlSize(.small); Text(title).font(.subheadline) }
            .foregroundStyle(SkiffTheme.muted)
    }

    private func start(_ method: String) {
        callback = ""; copied = false
        flow.start(account.id, method: method, client: client, usable: canUseClient, accept: accept, modeChanged: modeChanged, expiredIdentity: expiredIdentity)
    }

    private func accept(_ next: CloudLoginSession) async {
        guard flow.isOpen, canUseClient() else { return }
        flow.accept(next, completed: completed)
    }

    private func message(_ issue: CloudLoginState.Issue) -> String {
        switch issue {
        case .failed: p.text("未能完成登录，请重试。", "Sign-in didn’t complete. Try again.")
        case .expired: p.cloudError(CloudFailure.loginMissing)
        case .canceled: p.text("登录已取消。", "Sign-in was canceled.")
        case .callback: p.cloudError(CloudFailure.invalidCallback)
        case .network: p.cloudError(CloudFailure.unavailable)
        }
    }
}
