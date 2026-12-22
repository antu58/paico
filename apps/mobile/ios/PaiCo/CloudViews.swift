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
        default: text("暂时无法连接云端模型，请重试。", "Could not reach cloud models. Try again.")
        }
    }
}

extension AppState {
    fileprivate func cloudFailure(_ error: Error) -> String {
        switch error {
        case SkiffError.expired, SkiffError.http(401, _): cloudSessionExpired()
        default: break
        }
        return preferences.cloudError(error)
    }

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

private extension Preferences {
    var followPlatform: String { text("跟随平台推荐", "Follow platform recommendation") }
    var thinkingStrength: String { text("思考强度", "Thinking effort") }
}

struct CloudPanel: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @State private var catalog: CloudCatalog?
    @State private var failure: String?
    @State private var retry = 0
    @State private var revision = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            SkiffSectionHeader(p.text("执行设置", "Execution"))
            if let failure {
                Text(failure).foregroundStyle(SkiffTheme.danger)
                Button(p.text("重试", "Retry")) { retry += 1 }
            } else if let catalog {
                CloudChoice(target: .exec, value: catalog.exec, title: p.text("执行模型", "Execution model"),
                            inherited: catalog.exec_inherited == true, catalog: catalog, revision: revision)
            } else { ProgressView() }
        }
        .font(.subheadline)
        .task(id: [retry, state.cloudRefresh]) {
            failure = nil
            do {
                let result = try await state.cloudDirectory.catalog(state.cloudClient, refresh: state.cloudRefresh)
                guard !Task.isCancelled else { return }
                catalog = result
                revision += 1
            } catch {
                guard !Task.isCancelled else { return }
                failure = state.cloudFailure(error)
            }
        }
    }
}

struct CloudChoice: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let target: CloudTarget
    let value: CloudSelection?
    let title: String
    var inline = false
    var inherited = false
    var catalog: CloudCatalog?
    var revision = 0
    @State private var open = false
    @State private var selected: CloudModel?
    @State private var invalid = false
    private var execution: Bool { target == .exec }
    private var follows: Bool { execution ? inherited : value == nil }
    private var strength: String {
        if value == nil || invalid { return "—" }
        if follows { return p.text("默认", "Default") }
        guard let selected else { return "—" }
        if selected.levels.isEmpty { return p.text("不支持", "Not supported") }
        return value?.thinking.map(p.thinking) ?? p.text("默认", "Default")
    }
    private var summary: String {
        if execution && (invalid || value == nil) { return p.text("暂无可用模型", "Model unavailable") }
        if follows { return p.followPlatform }
        return value?.model ?? "—"
    }

    private var modelRow: some View {
        Button { open = true } label: {
            let detail = Text(summary).font(.subheadline).foregroundStyle(SkiffTheme.muted).multilineTextAlignment(.trailing)
            if inline {
                MemberSettingRow(symbol: "cube", title: title) {
                    detail
                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.weak)
                }
            } else {
                SkiffSurfaceRow(title: title, chevron: true, trailing: { detail })
            }
        }.accessibilityIdentifier(execution ? "cloud-choice" : "cloud-override")
    }

    var body: some View {
        Group {
            if inline {
                modelRow
            } else {
                ProfileGroup {
                    modelRow
                    if execution {
                        let editable = !follows && !invalid && selected?.levels.isEmpty == false
                        ProfileSeparator()
                        Button { open = true } label: {
                            SkiffSurfaceRow(title: p.thinkingStrength, chevron: editable, trailing: {
                                Text(strength).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                            })
                        }.disabled(!editable).opacity(editable ? 1 : 0.65)
                    }
                }
            }
        }
        .buttonStyle(.plain)
        .sheet(isPresented: $open) {
            CloudPicker(target: target, title: execution ? title : p.text("对话模型", "Chat model"),
                        value: follows ? nil : value)
                .presentationDetents([.medium, .large])
        }
        .onChange(of: state.workspace.account?.user_id) { _, _ in open = false }
        .task(id: [value?.account_id, value?.model, value?.thinking, String(follows), String(revision)]) {
            selected = nil; invalid = false
            guard let catalog, let value, !follows else { return }
            guard let account = catalog.accounts.first(where: { $0.id == value.account_id && $0.usable }) else {
                invalid = true; return
            }
            do {
                let rows = try await state.cloudDirectory.models(.init(account), client: state.cloudClient)
                guard !Task.isCancelled else { return }
                selected = rows.first { $0.id == value.model }
                invalid = selected == nil || (value.thinking.map { selected?.levels.contains($0) != true } ?? false)
            } catch {
                guard !Task.isCancelled else { return }
                _ = state.cloudFailure(error)
                invalid = true
            }
        }
    }
}

private struct CloudPicker: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let target: CloudTarget
    let title: String
    @State var value: CloudSelection?
    @State private var accounts: [CloudAccount] = []
    @State private var models: [String: [CloudModel]] = [:]
    @State private var errors: [String: String] = [:]
    @State private var failure: String?
    @State private var attempt = 0
    @State private var busy = false
    @State private var loading = true
    @State private var saveError: String?
    @State private var readyToFollow = false

    private var model: CloudModel? {
        guard let value else { return nil }
        return models[value.account_id]?.first { $0.id == value.model }
    }
    private var levels: [String] { model?.levels ?? [] }
    private var valid: Bool {
        if loading || failure != nil { return false }
        guard let value else { return readyToFollow }
        return model != nil && (value.thinking.map(levels.contains) ?? true)
    }
    private var complete: Bool { models.count + errors.count == accounts.count }
    private func option(_ name: String, id: String, selection: CloudSelection?) -> some View {
        let active = value?.account_id == selection?.account_id && value?.model == selection?.model
        return Button {
            if !active || !valid { value = selection }
            saveError = nil
        } label: {
            HStack {
                Text(name).multilineTextAlignment(.leading)
                Spacer()
                if active { Image(systemName: "checkmark") }
            }
            .padding(.horizontal, 15).padding(.vertical, 10).frame(minHeight: 48)
            .background(active ? SkiffTheme.selectionBg : Color.clear)
            .contentShape(Rectangle())
        }
        .accessibilityIdentifier(id)
        .accessibilityAddTraits(active ? .isSelected : [])
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    ProfileGroup {
                        option(p.followPlatform, id: "cloud-follow", selection: nil)
                        ForEach(accounts) { account in
                            accountRows(account)
                                .task(id: [state.cloudRefresh, attempt]) { await load(account) }
                        }
                    }
                    if loading || !complete { ProgressView() }
                    else if let failure { retry(failure) }
                    else if models.values.allSatisfy(\.isEmpty) && errors.isEmpty {
                        retry(p.text("暂无可用模型", "No models available"))
                    } else if value != nil && !valid {
                        Text(p.text("所选模型或思考强度不可用，请重新选择。", "Selection unavailable. Choose again."))
                            .foregroundStyle(SkiffTheme.danger)
                    }
                    if let saveError { Text(saveError).foregroundStyle(SkiffTheme.danger) }
                    thinking
                }.padding(16)
            }
            .font(.subheadline).foregroundStyle(SkiffTheme.ink)
            .background(ProfileStyle.canvas)
            .buttonStyle(.plain)
            .navigationTitle(title).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { SkiffSheetButton(.cancel) { dismiss() }.disabled(busy) }
                ToolbarItem(placement: .confirmationAction) {
                    SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: busy, action: save)
                        .disabled(!valid || busy).accessibilityIdentifier("cloud-save")
                }
            }
            .disabled(busy).interactiveDismissDisabled(busy)
            .task(id: [state.cloudRefresh, attempt]) { await read() }
        }
    }

    private func accountRows(_ account: CloudAccount) -> some View {
        VStack(spacing: 0) {
            if let error = errors[account.id] { retry(account.displayName + " · " + error).padding(12) }
            ForEach(models[account.id] ?? []) { row in
                ProfileSeparator()
                let duplicate = models.values.filter { $0.contains { $0.id == row.id } }.count > 1
                let index = accounts.firstIndex { $0.id == account.id } ?? 0
                let ambiguous = accounts.filter { $0.displayName == account.displayName }.count > 1
                let name = account.displayName + (ambiguous ? " \(index + 1)" : "")
                option(duplicate ? row.id + " · " + name : row.id,
                       id: "cloud-model-" + account.id + "-" + row.id,
                       selection: .init(account_id: account.id, model: row.id))
            }
        }
    }

    private var thinking: some View {
        VStack(alignment: .leading, spacing: 8) {
            SkiffSectionHeader(p.thinkingStrength)
            ProfileGroup {
                if value == nil || levels.isEmpty {
                    SkiffSurfaceRow(title: value == nil ? p.followPlatform : model == nil ? "—" : p.text("不支持", "Not supported"))
                        .foregroundStyle(SkiffTheme.muted)
                } else {
                    let options = [""] + levels
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 2) { choices(options) }
                        VStack(spacing: 2) { choices(options) }
                    }.padding(4)
                }
            }
        }
    }
    private func choices(_ options: [String]) -> some View {
        ForEach(options, id: \.self) { level in
            Button {
                value?.thinking = level.isEmpty ? nil : level
                saveError = nil
            } label: {
                Text(level.isEmpty ? p.text("默认", "Default") : p.thinking(level))
                    .fixedSize().padding(.horizontal, 6)
                    .frame(minWidth: 44, maxWidth: .infinity, minHeight: 44)
                    .background((value?.thinking ?? "") == level ? SkiffTheme.selectionBg : Color.clear,
                                in: RoundedRectangle(cornerRadius: 12))
            }.accessibilityIdentifier("cloud-thinking-" + level)
        }
    }
    private func retry(_ message: String) -> some View {
        VStack(alignment: .leading) {
            Text(message).foregroundStyle(SkiffTheme.danger)
            Button(p.text("重试", "Retry")) { attempt += 1 }.frame(minHeight: 44).foregroundStyle(SkiffTheme.accent)
        }
    }
    private func read() async {
        loading = true; failure = nil; accounts = []; models = [:]; errors = [:]
        do {
            let result = try await state.cloudDirectory.catalog(state.cloudClient, refresh: state.cloudRefresh)
            guard !Task.isCancelled else { return }
            accounts = result.accounts.filter(\.usable)
            readyToFollow = target != .exec || result.exec_inherited == false || result.exec != nil
        } catch {
            guard !Task.isCancelled else { return }
            failure = state.cloudFailure(error)
        }
        loading = false
    }
    private func load(_ account: CloudAccount) async {
        do {
            let result = try await state.cloudDirectory.models(.init(account), client: state.cloudClient, force: attempt > 0)
            guard !Task.isCancelled else { return }
            models[account.id] = result.filter { !$0.id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        } catch {
            guard !Task.isCancelled else { return }
            errors[account.id] = state.cloudFailure(error)
        }
    }
    private func save() {
        guard valid, !busy, let owner = state.workspace.account?.user_id else { return }
        let selection = value
        busy = true; saveError = nil
        Task {
            defer { busy = false }
            guard state.workspace.account?.user_id == owner else { return }
            do {
                try await state.cloudClient.saveCloud(target, selection)
                guard state.workspace.account?.user_id == owner else { return }
                if case .bot(let id) = target, let i = state.workspace.bots.firstIndex(where: { $0.id == id }) {
                    state.workspace.bots[i].chat = selection
                } else if target == .exec {
                    state.cloudRefresh += 1
                }
                state.cloudChanged()
                dismiss()
            } catch {
                guard state.workspace.account?.user_id == owner else { return }
                saveError = state.cloudFailure(error)
                switch error as? CloudFailure {
                case .invalidSelection, .modelUnavailable, .agentMissing, .accountChanged, .authRequired:
                    attempt += 1
                default: break
                }
            }
        }
    }
}
