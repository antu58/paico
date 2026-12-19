import SwiftUI

struct CloudKeyForm: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    let account: CloudAccount?
    let saved: () -> Void
    @State private var provider: String
    @State private var alias: String
    @State private var model: String
    @State private var base: String
    @State private var key = ""
    @State private var models: [CloudModel]?
    @State private var fetching = false
    @State private var saving = false
    @State private var error: String?
    @FocusState private var keyFocused: Bool

    init(account: CloudAccount?, saved: @escaping () -> Void) {
        self.account = account
        self.saved = saved
        _provider = State(initialValue: account?.provider ?? "openai-completions")
        _alias = State(initialValue: account?.name ?? "")
        _model = State(initialValue: account?.model ?? "")
        _base = State(initialValue: account?.base_url ?? "")
    }

    private var directory: Bool { provider == "openai-completions" }
    private var custom: Bool { directory || provider == "anthropic-messages" }
    private var inactive: Bool { account?.status == "disabled" }
    private var needKey: Bool { account?.provider != provider || base != (account?.base_url ?? "") }
    private var connecting: Bool { needKey || !key.isEmpty || models != nil }
    private var busy: Bool { fetching || saving }
    private var validConnection: Bool {
        guard !needKey || !key.isEmpty else { return false }
        if !custom { return true }
        guard let url = URLComponents(string: base), url.scheme == "https", url.host?.isEmpty == false,
              url.user == nil, url.password == nil, url.query == nil, url.fragment == nil else { return false }
        return url.port == nil || url.port == 443
    }
    private var valid: Bool {
        guard !alias.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        if inactive { return alias != account?.name }
        guard validConnection else { return false }
        if directory { return connecting ? models?.isEmpty == false : alias != account?.name }
        return !model.isEmpty && (connecting || model != account?.model || alias != account?.name)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker(p.text("协议", "Protocol"), selection: $provider) {
                        ForEach(CloudAccount.providers, id: \.0) { id, name in
                            Text(id == "openai-completions" ? p.text("OpenAI 兼容", "OpenAI compatible") : name).tag(id)
                        }
                    }.disabled(inactive).onChange(of: provider) { base = ""; key = ""; model = ""; invalidate() }
                    field(p.text("名称", "Name"), "cloud-alias", $alias)
                    if custom {
                        field(p.text("接口地址", "Base URL"), "cloud-base", $base, "https://…")
                            .disabled(inactive).keyboardType(.URL).onChange(of: base) { key = ""; invalidate() }
                    }
                    if !directory { field(p.text("模型 ID", "Model ID"), "cloud-key-model", $model).disabled(inactive) }
                    VStack(alignment: .leading, spacing: 6) {
                        Text("API Key").font(.subheadline)
                        SecureField(needKey ? p.text("输入密钥", "Enter key") : p.text("留空保留原密钥", "Leave blank to keep existing key"), text: $key)
                            .focused($keyFocused).textContentType(.oneTimeCode).privacySensitive().accessibilityIdentifier("cloud-key")
                            .onChange(of: key) { invalidate() }
                    }.disabled(inactive)
                }
                if inactive {
                    Text(p.text("请先启用此连接，再更改连接设置。", "Enable this connection before changing its settings."))
                } else if directory {
                    Section {
                        if let models, !models.isEmpty {
                            Text(p.text("已获取 \(models.count) 个模型", "\(models.count) models found")).foregroundStyle(SkiffTheme.success)
                            ForEach(models) { Text($0.id).font(.subheadline) }
                        } else if fetching {
                            HStack { ProgressView(); Text(p.text("正在获取模型…", "Loading models…")) }
                        } else {
                            if !needKey && key.isEmpty && !model.isEmpty {
                                Text(p.text("当前模型", "Current model") + " · " + model)
                            }
                            Button(action: connect) {
                                Text(error == nil ? p.text("确认连接并获取模型", "Connect and load models") : p.text("重试", "Retry"))
                                    .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                                    .contentShape(Rectangle())
                            }.buttonStyle(.borderless).disabled(!validConnection).accessibilityIdentifier("cloud-discover")
                        }
                    } footer: {
                        if models == nil && !fetching {
                            Text(p.text("确认后，将使用此密钥向上面的接口地址查询模型。", "This will use your API key to request models from the address above."))
                        }
                    }
                }
                if let error { Text(error).foregroundStyle(SkiffTheme.danger).accessibilityIdentifier("cloud-key-error") }
            }
            .textInputAutocapitalization(.never).autocorrectionDisabled()
            .navigationTitle(account == nil ? p.text("添加 API Key", "Add API key") : p.text("编辑 API Key", "Edit API key"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { SkiffSheetButton(.cancel) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving, action: save)
                        .disabled(!valid || busy).accessibilityIdentifier("cloud-key-save")
                }
            }
            .disabled(busy).interactiveDismissDisabled(busy)
            .overlay { if phase != .active { SkiffTheme.canvas.ignoresSafeArea() } }
            .onDisappear { key = "" }
        }
    }

    private func field(_ label: String, _ id: String, _ value: Binding<String>, _ prompt: String? = nil) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(label).font(.subheadline)
            TextField(prompt ?? label, text: value, axis: .vertical).accessibilityIdentifier(id)
        }
    }

    private func invalidate() { models = nil; error = nil }

    private func connect() {
        guard !busy, !inactive, validConnection else { return }
        var fields = ["provider": provider, "base_url": base]
        fields["account_id"] = account?.id
        fields["revision"] = account?.revision
        if !key.isEmpty { fields["api_key"] = key }
        let owner = state.workspace.account?.user_id
        keyFocused = false; fetching = true; error = nil
        Task {
            defer { fetching = false }
            do {
                let result = try await state.cloudClient.discoverModels(fields)
                guard owner == state.workspace.account?.user_id else { return }
                models = result
                if result.isEmpty { error = p.cloudError(CloudFailure.directoryEmpty) }
            } catch { if owner == state.workspace.account?.user_id { failure(error) } }
        }
    }

    private func failure(_ issue: Error) {
        if case SkiffError.expired = issue { state.cloudSessionExpired(); return }
        switch issue as? CloudFailure {
        case .platformManaged: state.refreshCloudWorkspace(); dismiss()
        case .storeUnavailable, .directoryFailed, .directoryDenied, .directoryUnsupported, .directoryEmpty, .accountChanged: error = p.cloudError(issue)
        default: error = fetching ? p.text("未能获取模型，请检查地址后重试。", "Could not load models. Check the address and retry.") :
            p.text("保存失败，请检查连接后重试。", "Could not save. Check your connection and retry.")
        }
    }

    private func save() {
        guard !busy, valid else { return }
        var fields: [String: Any] = [:]
        if provider != account?.provider { fields["provider"] = provider }
        if alias != account?.name { fields["name"] = alias }
        if directory {
            if connecting { fields["model"] = ""; fields["revision"] = account?.revision }
        } else if model != account?.model { fields["model"] = model }
        if base != (account?.base_url ?? "") { fields["base_url"] = base }
        if !key.isEmpty { fields["api_key"] = key }
        if fields.isEmpty { dismiss(); return }
        saving = true; error = nil
        let owner = state.workspace.account?.user_id
        Task {
            defer { saving = false }
            do {
                try await state.cloudClient.saveKey(account?.id, fields: fields)
                guard owner == state.workspace.account?.user_id else { return }
                key = ""
                saved(); dismiss()
            } catch {
                guard owner == state.workspace.account?.user_id else { return }
                models = nil; failure(error)
            }
        }
    }
}
