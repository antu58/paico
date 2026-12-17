import SwiftUI
import UniformTypeIdentifiers

// Never include a value in a response model or Workspace.
private struct SecretRow: Decodable, Identifiable {
    let id, name, handle, kind, env_var_name, file_name, description, updated_at: String
    let enabled: Bool
    let authorized_bot_ids: [String]
    let last_used_at: String?

    var lastUsed: String? {
        guard let last_used_at else { return nil }
        let parser = ISO8601DateFormatter()
        parser.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let date = parser.date(from: last_used_at) ?? ISO8601DateFormatter().date(from: last_used_at)
        return date?.formatted(date: .abbreviated, time: .shortened)
    }
}

private struct SecretDraft: Identifiable {
    let id = UUID()
    let row: SecretRow?
    var name, handle, kind, env, file, purpose: String
    var enabled: Bool
    var grants: Set<String>

    init(_ row: SecretRow?) {
        self.row = row
        name = row?.name ?? ""
        handle = row?.handle ?? ""
        kind = row?.kind ?? "env"
        env = row?.env_var_name ?? ""
        file = row?.file_name ?? ""
        purpose = row?.description ?? ""
        enabled = row?.enabled ?? true
        grants = Set(row?.authorized_bot_ids ?? [])
    }

    func fields(_ value: String) -> [String: Any] {
        var result: [String: Any] = ["name": name, "description": purpose, "enabled": enabled,
                                     "authorized_bot_ids": grants.sorted()]
        if let row {
            result["if_updated_at"] = row.updated_at
        } else {
            result["handle"] = handle
            result["kind"] = kind
            result["env_var_name"] = env
            if kind == "file" { result["file_name"] = file }
        }
        if !value.isEmpty { result["value"] = value }
        return result
    }
}

private extension Repository {
    func listSecrets() async throws -> [SecretRow] { try await get(Self.base + "/secrets") }

    func saveSecret(_ draft: SecretDraft, value: String, delete: Bool) async throws {
        let path = Self.base + "/secrets"
        if let row = draft.row {
            try await change(path + "/" + HTTPClient.segment(row.id), delete ? "DELETE" : "PATCH",
                             delete ? nil : draft.fields(value))
        } else {
            try await change(path, "POST", draft.fields(value))
        }
    }
}

struct SecretsView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @State private var rows: [SecretRow]?
    @State private var failed = false
    @State private var editor: SecretDraft?
    @State private var refresh = UUID()

    var body: some View {
        List {
            if failed {
                Button(p.text("无法加载，点击重试", "Couldn’t load secrets. Retry")) { refresh = UUID() }
            } else if let rows {
                if rows.isEmpty {
                    Text(p.text("暂无密钥", "No secrets yet")).foregroundStyle(SkiffTheme.muted)
                }
                ForEach(rows) { row in
                    Button { editor = SecretDraft(row) } label: { content(row) }
                        .buttonStyle(.plain)
                        .listRowBackground(ProfileStyle.card)
                }
            } else {
                ProgressView()
            }
        }
        .scrollContentBackground(.hidden)
        .background(ProfileStyle.canvas)
        .navigationTitle(p.text("密钥管理", "Secrets"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button(p.text("新建密钥", "New secret"), systemImage: "plus") { editor = SecretDraft(nil) }
            }
        }
        .sheet(item: $editor) { draft in
            SecretEditor(draft: draft) { refresh = UUID() }
                .skiffSheetNavigation(background: ProfileStyle.canvas)
        }
        .onChange(of: phase) { _, next in if next == .active { refresh = UUID() } }
        .task(id: refresh) {
            failed = false
            do {
                let result = state.preview ? [] : try await state.repository.listSecrets()
                if !Task.isCancelled { rows = result }
            } catch {
                if !Task.isCancelled { failed = true }
            }
        }
    }

    private func content(_ row: SecretRow) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack {
                Text(row.name).font(.headline)
                Spacer()
                Text(row.enabled ? p.text("已启用", "Enabled") : p.text("已停用", "Disabled"))
                    .font(.caption).foregroundStyle(row.enabled ? ProfileStyle.verified : SkiffTheme.muted)
            }
            Text(row.handle + " · " + (row.kind == "file" ? p.text("文件", "File") : p.text("环境变量", "Environment variable")))
                .font(.subheadline).foregroundStyle(SkiffTheme.muted)
            if !row.description.isEmpty { Text(row.description).font(.subheadline) }
            let count = row.authorized_bot_ids.count
            let used = row.lastUsed.map { p.text("最近使用 ", "Last used ") + $0 } ?? p.text("未使用", "Never used")
            Text(p.text("已授权 \(count) 个派派", count == 1 ? "1 authorized Pai" : "\(count) authorized Pais") + " · " + used)
                .font(.caption).foregroundStyle(SkiffTheme.muted)
        }
        .padding(.vertical, 5).contentShape(Rectangle())
    }
}

private struct SecretEditor: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @State var draft: SecretDraft
    let saved: () -> Void
    @State private var value = ""
    @State private var busy = false
    @State private var confirming = false
    @State private var deleting = false
    @State private var importing = false
    @State private var failure = ""

    private var valid: Bool {
        !draft.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
        !draft.handle.isEmpty && !draft.env.isEmpty && (draft.kind == "env" || !draft.file.isEmpty) &&
        (draft.row != nil || !value.isEmpty)
    }

    var body: some View {
        Form {
            Section {
                TextField(p.text("名称", "Name"), text: $draft.name)
                Group {
                    TextField(p.text("代号", "Handle"), text: $draft.handle)
                    Picker(p.text("类型", "Type"), selection: $draft.kind) {
                        Text(p.text("环境变量", "Environment variable")).tag("env")
                        Text(p.text("文件", "File")).tag("file")
                    }
                    if draft.kind == "file" { TextField(p.text("文件名", "File name"), text: $draft.file) }
                    TextField(draft.kind == "file" ? p.text("文件路径变量", "File path variable") :
                                p.text("环境变量名", "Environment variable"), text: $draft.env)
                }
                .disabled(draft.row != nil)
                TextField(p.text("用途", "Purpose"), text: $draft.purpose, axis: .vertical)
                Toggle(p.text("启用", "Enabled"), isOn: $draft.enabled)
            }.listRowBackground(ProfileStyle.card)
            Section(draft.row == nil ? p.text("密钥值", "Secret value") : p.text("轮换密钥", "Rotate secret")) {
                SecureField(draft.row == nil ? p.text("输入密钥", "Enter secret") : p.text("留空不更改", "Leave blank to keep current value"), text: $value)
                    .textContentType(.newPassword)
                if draft.kind == "file" {
                    Button(p.text("从文件导入", "Import from file")) { importing = true }
                }
            }.listRowBackground(ProfileStyle.card)
            Section(p.text("授权派派", "Authorized Pais")) {
                ForEach(state.workspace.bots.filter { $0.deleting_at == nil }) { bot in
                    Toggle(bot.displayName(chinese: p.chinese), isOn: Binding(
                        get: { draft.grants.contains(bot.id) },
                        set: { if $0 { draft.grants.insert(bot.id) } else { draft.grants.remove(bot.id) } }))
                }
            }.listRowBackground(ProfileStyle.card)
            if !failure.isEmpty { Text(failure).foregroundStyle(ProfileStyle.danger) }
            if draft.row != nil {
                Button(p.text("删除密钥", "Delete secret"), role: .destructive) { deleting = true; confirming = true }
            }
        }
        .disabled(busy)
        .interactiveDismissDisabled(busy)
        .textInputAutocapitalization(.never).autocorrectionDisabled()
        .scrollContentBackground(.hidden)
        .navigationTitle(draft.row == nil ? p.text("新建密钥", "New secret") : p.text("编辑密钥", "Edit secret"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { SkiffSheetButton(.cancel) { dismiss() }.disabled(busy) }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: busy) {
                    deleting = false
                    if draft.row?.enabled == true && !draft.enabled { confirming = true }
                    else { submit() }
                }.disabled(busy || !valid)
            }
        }
        .alert(deleting ? p.text("删除密钥？", "Delete secret?") : p.text("停用密钥？", "Disable secret?"), isPresented: $confirming) {
            Button(p.text("取消", "Cancel"), role: .cancel) {}
            Button(deleting ? p.text("删除", "Delete") : p.text("停用", "Disable"), role: .destructive) { submit() }
        } message: {
            Text(deleting ? p.text("“\(draft.name)”及其授权将永久删除。", "“\(draft.name)” and its grants will be permanently deleted.") :
                  p.text("新任务将无法使用“\(draft.name)”。", "New tasks will no longer use “\(draft.name)”."))
        }
        .fileImporter(isPresented: $importing, allowedContentTypes: [.data]) { result in
            do {
                let url = try result.get()
                let scoped = url.startAccessingSecurityScopedResource()
                defer { if scoped { url.stopAccessingSecurityScopedResource() } }
                let file = try FileHandle(forReadingFrom: url)
                defer { try? file.close() }
                guard let data = try file.read(upToCount: 32769), data.count <= 32768,
                      let raw = String(data: data, encoding: .utf8) else { throw SkiffError.invalidInput }
                value = raw
                failure = ""
            } catch { failure = p.text("请选择不超过 32 KB 的文本文件。", "Choose a text file up to 32 KB.") }
        }
    }

    private func submit() {
        guard !busy else { return }
        if !deleting && !value.isEmpty && (value.trimmingCharacters(in: .whitespacesAndNewlines).utf8.count < 6 || value.utf8.count > 32768) {
            failure = p.text("密钥值应为 6 至 32768 字节。", "Enter a value of 6 to 32,768 bytes.")
            return
        }
        busy = true
        Task {
            defer { busy = false }
            do {
                guard !state.preview else { throw SkiffError.invalidInput }
                try await state.repository.saveSecret(draft, value: value, delete: deleting)
                value = ""
                state.showLocalToast(zh: deleting ? "密钥已删除" : "密钥已保存", en: deleting ? "Secret deleted" : "Secret saved",
                                     resourceType: "secret", resourceID: draft.row?.id ?? "")
                saved()
                dismiss()
            } catch { failure = p.text("操作失败，请检查输入后重试。", "Check the fields and try again.") }
        }
    }
}
