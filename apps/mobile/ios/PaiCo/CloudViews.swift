import SwiftUI
import UIKit

extension Preferences {
    func cloudError(_ error: Error) -> String {
        switch error as? CloudFailure {
        case .authRequired, .notFound, .modelUnavailable, .quotaExhausted: message(SkiffError.http(400, (error as? CloudFailure)?.rawValue ?? ""))
        case .storeUnavailable: text("密钥存储暂不可用，请稍后重试。", "Key storage is unavailable. Try again later.")
        case .directoryEmpty: text("此连接未返回可用模型。", "This connection returned no models.")
        case .accountChanged: text("账号已变化，请重新打开后再试。", "The account changed. Reopen it and try again.")
        case .directoryFailed: text("未能获取模型，请重试。", "Could not load models. Try again.")
        case .directoryDenied: text("暂时无法访问模型目录，请联系管理员。", "Model list unavailable. Contact your administrator.")
        case .directoryUnsupported: text("此接口不支持获取模型目录。", "This endpoint does not support model discovery.")
        case .invalidSelection: text("可用模型已变化，请重新选择。", "Available models changed. Choose again.")
        case .agentMissing: text("账号已移除。", "Account removed.")
        case .setupRequired: text("云端模型不可用，请选择其他模型或联系管理员。", "Choose another cloud model or contact your administrator.")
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
    @State private var catalog: CloudCatalog?
    @State private var catalogError: String?
    @State private var reading = false
    @State private var revision = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let catalogError {
                Text(catalogError).foregroundStyle(SkiffTheme.danger)
                Button(p.text("重试", "Retry")) { revision += 1 }
            }
            if let catalog {
                let source = CloudSource(accounts: catalog.accounts, reading: reading, error: catalogError, retry: { revision += 1 })
                CloudChoice(target: .chat, value: catalog.chat, title: p.text("默认对话", "Default chat"), inherited: catalog.chat_inherited == true, source: source) { selection in
                    self.catalog?.chat = selection
                    preferencesChanged()
                }
                CloudChoice(target: .exec, value: catalog.exec, title: p.text("默认执行", "Default execution"), inherited: catalog.exec_inherited == true, source: source) { selection in
                    self.catalog?.exec = selection
                    preferencesChanged()
                }
            } else if catalogError == nil { ProgressView() }
        }.foregroundStyle(SkiffTheme.ink).font(.subheadline)
        .task(id: [revision, state.cloudRefresh]) {
            reading = true; catalogError = nil
            do {
                let result = try await state.cloudDirectory.catalog(state.cloudClient, refresh: state.cloudRefresh)
                guard !Task.isCancelled else { return }
                catalog = result; reading = false
                let ids = [result.chat?.account_id, result.exec?.account_id]
                for account in result.accounts where account.ready && ids.contains(account.id) {
                    guard !Task.isCancelled else { return }
                    do { _ = try await state.cloudDirectory.models(.init(account), client: state.cloudClient) }
                    catch {
                        guard !Task.isCancelled else { return }
                        if case SkiffError.expired = error { state.cloudSessionExpired(); return }
                        if case SkiffError.http(401, _) = error { state.cloudSessionExpired(); return }
                    }
                }
            } catch {
                guard !Task.isCancelled else { return }
                reading = false; catalogError = p.cloudError(error)
                if case SkiffError.expired = error { state.cloudSessionExpired() }
            }
        }
    }

    private func preferencesChanged() {
        state.cloudDirectory.invalidateListing()
        revision += 1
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
    var inherited = false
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
                    SkiffSectionHeader(inherited && value != nil ? title + p.text(" · 跟随默认", " · Following default") : title)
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
                    Text(value?.model ?? p.text("跟随默认", "Follow default")).foregroundStyle(SkiffTheme.muted).lineLimit(1)
                    Image(systemName: "chevron.right").foregroundStyle(SkiffTheme.muted)
                }.frame(minHeight: 48).padding(.horizontal, 14).contentShape(Rectangle())
                    .background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 16))
            }
        }
        .buttonStyle(.plain).accessibilityIdentifier(target == .chat ? "cloud-chat" : target == .exec ? "cloud-choice" : "cloud-override")
        .sheet(isPresented: $open) {
            CloudPicker(target: target, title: title, source: source, changed: changed, confirmed: inherited ? nil : value, value: value)
                .presentationDetents([.medium, .large])
        }
        .onChange(of: state.workspace.account?.user_id) { _, _ in open = false }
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
        guard let value else { return cleared }
        return ready && model != nil && (value.thinking.map(levels.contains) ?? true)
    }
    private var issue: String? {
        if let error = directory.error { return error }
        if directory.reading { return nil }
        if value != nil && account == nil { return p.text("账号已不可用，请重新选择。", "Account unavailable. Choose another.") }
        if accounts.isEmpty { return p.text("暂无可用模型，请联系管理员。", "No models available. Contact your administrator.") }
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
                if confirmed != nil && value != nil {
                    Button(p.text("跟随默认", "Follow default")) {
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
        case .authRequired, .agentMissing:
            snapshot = nil; state.cloudDirectory.reset()
            return p.text("账号已不可用，请重新选择。", "Account unavailable. Choose another.")
        case .directoryDenied, .directoryFailed, .directoryUnsupported, .storeUnavailable, .directoryEmpty, .accountChanged: return p.cloudError(error)
        default: return fallback ?? p.cloudError(error)
        }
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
                guard state.workspace.account?.user_id == owner else { return }
                if let changed { changed(selection) } else { state.refreshCloudWorkspace() }
                if case .bot(let id) = target, let i = state.workspace.bots.firstIndex(where: { $0.id == id }) { state.workspace.bots[i].chat = selection }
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
