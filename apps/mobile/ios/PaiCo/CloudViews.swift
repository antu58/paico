import SwiftUI
import UIKit

extension Preferences {
    func cloudError(_ error: Error) -> String {
        switch error as? CloudFailure {
        case .authRequired, .notFound, .modelUnavailable, .quotaExhausted: message(SkiffError.http(400, (error as? CloudFailure)?.rawValue ?? ""))
        case .storeUnavailable: text("密钥存储暂不可用，请稍后重试。", "Key storage is unavailable. Try again later.")
        case .directoryEmpty: text("此连接未返回可用模型。", "This connection returned no models.")
        case .conflict, .nextRequired, .confirmationRequired: text("设置已更改，请核对后重试。", "Settings changed. Review and try again.")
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
    var thinkingStrength: String { text("思考强度", "Thinking effort") }
    var unavailableModel: String { text("暂无可用模型", "No models available") }
    var unknownModel: String { text("暂时无法确认", "Could not verify") }
    var fixedThinking: String { text("不可调节", "Not adjustable") }

    func strength(_ result: CloudThinking) -> String {
        if let value = result.resolved { return thinking(value) }
        switch result.state {
        case "provider_default": return text("请选择", "Choose a level")
        case "unsupported": return fixedThinking
        default: return unknownModel
        }
    }
}

func sourceMark(_ kind: String?) -> Image {
    switch kind {
    case "oauth_google": Image(ServiceIcon.google.rawValue)
    case "oauth_openai": Image(ServiceIcon.chatGPT.rawValue)
    case "oauth_github_copilot": Image(ServiceIcon.github.rawValue)
    case "api_key": Image(systemName: "key")
    default: Image(systemName: "cube")
    }
}

struct CloudPanel: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @State private var directory: ExecutionDirectory?
    @State private var editing: ExecutionAgent?
    @State private var retry = 0
    @State private var reading = true
    @State private var writing = false
    @State private var failure: String?

    private func row(_ agent: ExecutionAgent) -> CloudAgentRow {
        let detail = switch agent.status {
        case "invalid": p.text("需重新选择", "Choose again")
        case "unverified": p.text("暂时无法核实", "Could not verify")
        default: p.strength(agent.thinking)
        }
        return .init(id: agent.id, name: agent.display_name, kind: agent.kind,
                     model: agent.model.isEmpty ? p.unavailableModel : agent.model, effort: detail, enabled: agent.enabled)
    }

    var body: some View {
        CloudAgentList(rows: directory?.agents.map(row), defaultID: directory?.agents.first(where: \.is_default)?.id,
            failed: failure != nil, busy: reading || writing, retry: { retry += 1 },
            edit: { id in editing = directory?.agents.first { $0.id == id } }, apply: submit)
        .task(id: [retry, state.cloudRefresh, phase == .active ? 1 : 0, state.networkAvailable == false ? 1 : 0]) {
            guard phase == .active else { return }
            let identity = state.session
            reading = true
            do {
                guard state.networkAvailable != false || state.preview else { throw URLError(.notConnectedToInternet) }
                let result = try await state.cloudClient.executionAgents()
                guard !Task.isCancelled, identity == state.session else { return }
                directory = result
                failure = nil
            } catch {
                guard !Task.isCancelled, identity == state.session else { return }
                failure = state.cloudFailure(error)
            }
            reading = false
        }
        .sheet(item: $editing) { original in
            let current = directory?.agents.first { $0.id == original.id }
            let account = current.map { CloudAccount(id: $0.id, status: "ready", kind: $0.kind, display_name: $0.display_name) }
            CloudPicker(target: .exec, title: current?.display_name ?? original.display_name,
                catalog: CloudCatalog(accounts: account.map { [$0] } ?? [], catalog_revision: "execution"),
                reading: reading, failure: failure ?? (current == nil ? p.text("来源已不可用", "Source unavailable") : nil),
                retry: $retry, agent: .init(sourceID: original.id, effective: current?.effective) { value in
                    try await state.cloudClient.updateAgent(.configure(value))
                })
        }
    }

    private func submit(_ action: ExecutionChange) {
        guard !reading, !writing, failure == nil else { return }
        let identity = state.session
        writing = true
        Task {
            guard identity == state.session else { return }
            do { try await state.cloudClient.updateAgent(action) }
            catch {
                guard identity == state.session else { return }
                let message = state.cloudFailure(error)
                state.showLocalToast(zh: message, en: message, resourceType: "node", resourceID: "cloud", error: true)
            }
            guard identity == state.session else { return }
            writing = false
            reading = true
            state.invalidateCloud(.exec)
        }
    }
}

struct CloudChoice: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let target: CloudTarget
    var inline = false
    @State private var open = false
    @State private var catalog: CloudCatalog?
    @State private var reading = true
    @State private var failure: String?
    @State private var retry = 0

    private var effective: CloudEffective? { (catalog ?? state.cloudDirectory.summaries.cached(target))?.effective(target) }
    private var title: String { target == .exec ? p.text("执行模型", "Execution model") : p.text("对话模型", "Chat model") }
    private var summary: String {
        guard let e = effective else { return failure ?? p.text("读取中…", "Loading…") }
        if e.status == "unconfigured" { return p.unavailableModel }
        if e.status == "invalid" { return p.text("原选择不可用，请重新选择", "Selection unavailable. Choose again.") }
        return [e.source_display_name, e.model].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var row: some View {
        Button {
            if state.cloudDirectory.summaries.cached(target, fresh: true) == nil {
                reading = true
                retry += 1
            }
            open = true
        } label: {
            HStack(spacing: 12) {
                sourceMark(effective?.source_kind).resizable().scaledToFit().frame(width: 21, height: 21)
                VStack(alignment: .leading, spacing: 4) {
                    if inline { Text(title).font(.callout) }
                    Text(summary).font(.subheadline.weight(.medium)).fixedSize(horizontal: false, vertical: true)
                    if let effective, effective.status == "ready" {
                        Text(p.thinkingStrength + " · " + p.strength(effective.thinking))
                            .font(.footnote).foregroundStyle(SkiffTheme.muted)
                        if let failure { Text(failure).font(.footnote).foregroundStyle(SkiffTheme.danger) }
                    }
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.weak)
            }
            .foregroundStyle(SkiffTheme.ink)
            .padding(.horizontal, 16).padding(.vertical, 12).frame(minHeight: 55).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(target == .exec ? "cloud-choice" : "cloud-override")
    }

    var body: some View {
        Group {
            if inline { row } else { ProfileGroup { row } }
        }
        .sheet(isPresented: $open) {
            CloudPicker(target: target, title: title, catalog: catalog, reading: reading, failure: failure, retry: $retry)
                .presentationDetents([.large])
        }
        .onChange(of: state.workspace.account?.user_id) { _, _ in open = false; catalog = nil; failure = nil; retry += 1 }
        .task(id: [retry, state.cloudRefresh, state.networkAvailable == false ? 1 : 0]) {
            let directory = state.cloudDirectory
            catalog = directory.summaries.cached(target)
            reading = true
            let identity = state.session
            do {
                guard state.networkAvailable != false || state.preview else { throw URLError(.notConnectedToInternet) }
                let result = try await directory.catalog(target, client: state.cloudClient)
                guard !Task.isCancelled, identity == state.session else { return }
                catalog = result
                failure = nil
            } catch {
                guard !Task.isCancelled, identity == state.session else { return }
                failure = state.cloudFailure(error)
            }
            reading = false
        }
    }
}

struct CloudAgentEdit {
    let sourceID: String
    let effective: CloudEffective?
    let save: (CloudSelection) async throws -> Void
}

struct CloudPicker: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let target: CloudTarget
    let title: String
    let catalog: CloudCatalog?
    let reading: Bool
    let failure: String?
    @Binding var retry: Int
    var agent: CloudAgentEdit?

    @State private var draft: CloudSelection?
    @State private var query = ""
    @State private var rows: [CloudModel] = []
    @State private var loaded: CloudDirectory.Key?
    @State private var loading = true
    @State private var error: String?
    @State private var busy = false
    @State private var conflict = false
    @State private var force = false
    @State private var reconciled = false

    @FocusState private var searching: Bool
    private struct Request: Equatable {
        let key: CloudDirectory.Key?
        let revision: Int
        let retry: Int
    }
    private var accounts: [CloudAccount] {
        catalog?.accounts.filter { $0.usable && (agent == nil || $0.id == agent?.sourceID) } ?? []
    }
    private var effective: CloudEffective? {
        guard let agent else { return catalog?.effective(target) }
        return agent.effective?.account_id == agent.sourceID ? agent.effective : nil
    }
    private var source: String { agent?.sourceID ?? draft?.account_id ?? effective?.account_id ?? "" }
    private var account: CloudAccount? { accounts.first { $0.id == source } }
    private var key: CloudDirectory.Key? {
        guard let account, let revision = catalog?.catalog_revision else { return nil }
        return .init(id: account.id, revision: revision, execution: target == .exec)
    }
    private var model: CloudModel? {
        guard loaded == key, key != nil else { return nil }
        return rows.first { $0.id == (draft?.model ?? effective?.model) }
    }
    private var choice: CloudSelection? {
        guard let model else { return nil }
        if let draft, !model.fixed(target) { return draft }
        return model.initial(target, source: source, effective: effective)
    }
    private var valid: Bool {
        guard !reading, !loading, !busy, !conflict, error == nil, failure == nil, state.preview || state.networkAvailable != false,
              let model, let choice, choice.account_id == source else { return false }
        return model.accepts(target, choice)
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if let failure { retryButton(failure) }
                    if !accounts.isEmpty {
                        if agent == nil {
                            SkiffSectionHeader(p.text("来源", "Source"))
                            sourceMenu
                        }
                        if account != nil {
                            SkiffSectionHeader(p.text("模型", "Model"))
                            modelList
                            if error == nil || !rows.isEmpty {
                                SkiffSectionHeader(p.thinkingStrength)
                                strength
                            }
                        }
                    } else if reading { ProgressView() }
                    else if failure == nil { retryButton(p.unavailableModel) }
                    if let error { retryButton(error) }
                    if conflict {
                        Button(p.text("设置已刷新，确认保留当前编辑", "Settings refreshed. Keep my edits")) {
                            conflict = false
                        }.foregroundStyle(SkiffTheme.railActiveFg).frame(minHeight: 44)
                    }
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
                        .disabled(!valid).accessibilityIdentifier("cloud-save")
                }
            }
            .disabled(busy).interactiveDismissDisabled(busy)
            .onChange(of: effective) { old, new in
                if (agent != nil || old != nil), draft != nil, !busy, new != old { conflict = true }
            }
            .task(id: Request(key: reading || failure != nil ? nil : key, revision: state.cloudRefresh, retry: retry)) {
                await load()
            }
        }
    }

    // Native menus truncate the tail, which may contain the stable disambiguator.
    // The source row and accessibility label retain the complete public name.
    private func menuName(_ name: String) -> String {
        let width = (name as NSString).size(withAttributes: [.font: UIFont.preferredFont(forTextStyle: .body)]).width
        guard width > 250, name.count > 16 else { return name }
        return name.prefix(7) + "…" + name.suffix(8)
    }

    private var sourceMenu: some View {
        Menu {
            Picker(p.text("来源", "Source"), selection: Binding(get: { source }, set: { id in
                guard id != source else { return }
                query = ""
                searching = false
                draft = .init(account_id: id, model: "")
                error = nil
            })) {
                ForEach(accounts) { a in
                    let name = a.display_name ?? ""
                    Label { Text(menuName(name)) } icon: { sourceMark(a.kind) }
                        .accessibilityLabel(name).tag(a.id)
                }
            }.pickerStyle(.inline).labelsHidden()
        } label: {
            HStack(spacing: 10) {
                sourceMark(account?.kind).resizable().scaledToFit().frame(width: 20, height: 20)
                Text(account?.display_name ?? p.text("请选择来源", "Choose a source"))
                    .multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
                Spacer()
                Image(systemName: "chevron.down").foregroundStyle(SkiffTheme.muted)
            }
            .padding(.horizontal, 14).padding(.vertical, 10).frame(minHeight: 48)
            .background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 14))
        }
        .tint(SkiffTheme.ink)
        .accessibilityIdentifier("cloud-source")
    }

    @ViewBuilder private var modelList: some View {
        let visible = loaded == key ? rows.filter { query.isEmpty || $0.id.localizedCaseInsensitiveContains(query) } : []
        if rows.count > 4 {
            TextField(p.text("搜索模型", "Search models"), text: $query)
                .focused($searching).submitLabel(.search).onSubmit { searching = false }
                .textInputAutocapitalization(.never).autocorrectionDisabled()
                .padding(.horizontal, 14).frame(minHeight: 44)
                .background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 12))
                .accessibilityIdentifier("cloud-search")
        }
        if loaded != key || (loading && rows.isEmpty) { ProgressView().frame(minHeight: 48) }
        else if visible.isEmpty && error == nil && failure == nil {
            if rows.isEmpty { retryButton(p.unavailableModel) }
            else { Text(p.text("没有匹配的模型", "No matching models")).foregroundStyle(SkiffTheme.muted) }
        } else if !visible.isEmpty {
            ScrollViewReader { scroll in
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(visible) { item in
                            let active = item.id == model?.id
                            Button {
                                searching = false
                                guard !active else { return }
                                draft = item.initial(target, source: source, effective: effective)
                            } label: {
                                HStack {
                                    Text(item.id).multilineTextAlignment(.leading)
                                    Spacer()
                                    if active { Image(systemName: "checkmark") }
                                }
                                .padding(.horizontal, 14).padding(.vertical, 10).frame(minHeight: 48)
                                .background(active ? SkiffTheme.selectionBg : .clear)
                                .contentShape(Rectangle())
                            }
                            .id(item.id).accessibilityIdentifier("cloud-model-\(item.id)")
                            .accessibilityAddTraits(active ? .isSelected : [])
                            if item.id != visible.last?.id { ProfileSeparator() }
                        }
                    }
                }
                .frame(height: CGFloat(min(visible.count, 4)) * 49)
                .background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 14))
                .clipShape(RoundedRectangle(cornerRadius: 14))
                .onAppear { if let id = model?.id { scroll.scrollTo(id, anchor: .center) } }
            }
            .disabled(loading || reading || failure != nil || loaded != key)
        }
    }

    @ViewBuilder private var strength: some View {
        if let model, !model.verified(target) { retryButton(p.unknownModel) }
        else if let model, !model.fixed(target) {
            let columns = Array(repeating: GridItem(.flexible(minimum: 44), spacing: 4), count: min(model.levels.count, 4))
            LazyVGrid(columns: columns, spacing: 4) {
                ForEach(model.levels, id: \.self) { level in
                    let selected = choice?.thinking == level
                    Button {
                        draft = .init(account_id: source, model: model.id, thinking: level)
                    } label: {
                        Text(p.thinking(level)).frame(maxWidth: .infinity, minHeight: 44)
                            .background(selected ? SkiffTheme.selectionBg : .clear, in: RoundedRectangle(cornerRadius: 10))
                            .contentShape(Rectangle())
                    }
                    .accessibilityIdentifier("cloud-thinking-" + level)
                    .accessibilityAddTraits(selected ? .isSelected : [])
                }
            }.padding(4).background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 14))
                .disabled(loading || reading || failure != nil || loaded != key)
        } else {
            Text(model == nil ? p.text("请先选择模型", "Choose a model first") : p.fixedThinking)
                .foregroundStyle(SkiffTheme.muted).padding(.horizontal, 14)
                .frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
                .background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 14))
        }
    }

    private func retryButton(_ message: String) -> some View {
        HStack {
            Text(message).foregroundStyle(SkiffTheme.danger)
            Spacer()
            Button(p.text("重试", "Retry")) {
                state.cloudDirectory.summaries.invalidate(target)
                reconciled = false
                force = true
                retry += 1
            }.foregroundStyle(SkiffTheme.railActiveFg).frame(minWidth: 44, minHeight: 44)
        }
    }

    private func load() async {
        guard !reading, failure == nil, let key else { return }
        let directory = state.cloudDirectory
        loading = true
        error = nil
        rows = directory.directories.cached(key) ?? []
        loaded = key
        let identity = state.session
        do {
            let result = try await directory.models(key, client: state.cloudClient, force: force)
            guard !Task.isCancelled, identity == state.session else { return }
            rows = result
            reconciled = false
        } catch {
            guard !Task.isCancelled, identity == state.session else { return }
            self.error = state.cloudFailure(error)
            if agent != nil, !reconciled, let failure = error as? CloudFailure,
               [.agentMissing, .conflict, .accountChanged, .invalidSelection].contains(failure) {
                reconciled = true
                state.invalidateCloud(.exec)
            }
        }
        force = false
        loading = false
    }

    private func save() {
        guard valid, let selection = choice, let owner = state.workspace.account?.user_id, let key else { return }
        let cache = state.cloudDirectory
        guard agent != nil || cache.summaries.cached(target, fresh: true) != nil, cache.directories.cached(key, fresh: true) != nil else {
            state.invalidateCloud(target)
            conflict = true
            return
        }
        let identity = state.session
        busy = true
        Task {
            defer { busy = false }
            guard identity == state.session, state.workspace.account?.user_id == owner else { return }
            do {
                if let agent {
                    guard target == .exec, selection.account_id == agent.sourceID else { return }
                    try await agent.save(selection)
                } else {
                    try await state.cloudClient.saveCloud(target, selection)
                }
                guard identity == state.session, state.workspace.account?.user_id == owner else { return }
                state.invalidateCloud(target)
                state.cloudChanged()
                dismiss()
            } catch {
                guard identity == state.session, state.workspace.account?.user_id == owner else { return }
                self.error = state.cloudFailure(error)
                if agent != nil {
                    state.invalidateCloud(.exec)
                    conflict = true
                    force = true
                }
            }
        }
    }
}
