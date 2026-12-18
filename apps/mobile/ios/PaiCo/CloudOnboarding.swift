import SwiftUI

struct CloudKeyForm: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    let account: CloudAccount?
    let saved: () -> Void
    @State private var provider = "deepseek"
    @State private var alias = ""
    @State private var model = ""
    @State private var base = ""
    @State private var key = ""
    @State private var busy = false
    @State private var error: String?
    private var custom: Bool { ["openai-completions", "anthropic-messages"].contains(provider) }
    private var needKey: Bool { account?.provider != provider || base != (account?.base_url ?? "") }

    var body: some View {
        NavigationStack {
            Form {
                Picker(p.text("厂商", "Provider"), selection: Binding(get: { provider }, set: {
                    provider = $0; base = ""; key = ""; model = ""
                })) {
                    ForEach(CloudAccount.providers, id: \.0) { id, name in
                        Text((id.contains("-") ? p.text("自定义 · ", "Custom · ") : "") + name).tag(id)
                    }
                }
                TextField(p.text("别名", "Alias"), text: $alias)
                if custom { TextField("HTTPS Base URL", text: $base).keyboardType(.URL).onChange(of: base) { _, _ in key = "" } }
                TextField(p.text("模型 ID", "Model ID"), text: $model)
                SecureField(needKey ? "API Key" : p.text("留空保留原密钥", "Leave blank to keep existing key"), text: $key)
                    .privacySensitive().accessibilityIdentifier("cloud-key")
                if let error { Text(error).foregroundStyle(SkiffTheme.danger) }
            }
            .textInputAutocapitalization(.never).autocorrectionDisabled()
            .navigationTitle("API Key").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button(p.text("取消", "Cancel")) { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(p.text("保存", "Save"), action: save)
                        .disabled(busy || alias.isEmpty || model.isEmpty || (custom && !base.hasPrefix("https://")) || (needKey && key.isEmpty))
                }
            }
            .disabled(busy).interactiveDismissDisabled(busy)
            .overlay { if phase != .active { SkiffTheme.canvas.ignoresSafeArea() } }
            .onAppear {
                if let account {
                    provider = account.provider; alias = account.name ?? ""
                    model = account.model ?? ""; base = account.base_url ?? ""
                }
            }
            .onDisappear { key = "" }
        }
    }

    private func save() {
        var fields: [String: Any] = [:]
        if provider != account?.provider { fields["provider"] = provider }
        if alias != account?.name { fields["name"] = alias }
        if model != account?.model { fields["model"] = model }
        if base != (account?.base_url ?? "") { fields["base_url"] = base }
        if !key.isEmpty { fields["api_key"] = key }
        key = ""
        if fields.isEmpty { dismiss(); return }
        busy = true
        Task {
            defer { busy = false }
            do {
                try await state.cloudClient.saveKey(account?.id, fields: fields)
                saved(); dismiss()
            } catch {
                if error as? CloudFailure == .platformManaged { state.refreshCloudWorkspace() }
                self.error = p.text("保存失败，请检查账号、模型和密钥。", "Check the account, model and key.")
            }
        }
    }
}
