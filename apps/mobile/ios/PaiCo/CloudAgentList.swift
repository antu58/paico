import SwiftUI

struct CloudAgentRow: Identifiable, Equatable {
    let id: String
    let name: String
    let kind: String
    let model: String
    var effort: String?
    let enabled: Bool
}

struct CloudAgentList: View {
    @EnvironmentObject private var p: Preferences
    let rows: [CloudAgentRow]?
    let defaultID: String?
    let failed: Bool
    let busy: Bool
    let retry: () -> Void
    let edit: (String) -> Void
    let apply: (ExecutionChange) -> Void

    @State private var help = false
    @State private var choose = false
    @State private var confirm = false
    @State private var replacement: CloudAgentRow?
    private var enabled: [CloudAgentRow] { (rows ?? []).filter(\.enabled) }
    private var others: [CloudAgentRow] { enabled.filter { $0.id != defaultID } }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 0) {
                Text(p.text("智能体", "Agents")).font(.footnote.weight(.semibold)).accessibilityAddTraits(.isHeader)
                Button { help = true } label: {
                    Image(systemName: "questionmark.circle").frame(width: 44, height: 44).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(p.text("了解云电脑智能体", "About cloud agents"))
                .alert(p.text("云电脑智能体", "Cloud computer agents"), isPresented: $help) {
                    Button(p.text("关闭", "Close"), role: .cancel) {}
                } message: {
                    Text(p.text("点名称调整各自的执行模型。没有指定智能体时，新任务使用默认项。这里的设置不改变派派的对话模型。",
                                "Tap a name to change its execution model. New tasks use the default agent unless you specify another. Pai’s chat model stays the same."))
                }
                if busy { ProgressView() }
            }
            .foregroundStyle(SkiffTheme.muted).padding(.leading, 12)
            ProfileGroup {
                if failed {
                    Button(p.text("加载失败，重试", "Could not load agents. Retry"), action: retry)
                        .frame(minHeight: 44).padding(.horizontal).disabled(busy)
                } else if let rows {
                    if enabled.isEmpty {
                        Text(rows.isEmpty ? p.text("暂无可用智能体", "No agents available") :
                                p.text("启用一个智能体后，派派就能在云电脑上执行任务。", "Enable an agent to run tasks on the cloud computer."))
                            .foregroundStyle(SkiffTheme.muted).padding()
                    }
                } else if !busy { ProgressView().padding() }
                ForEach(rows ?? []) { row in
                    if row.id != rows?.first?.id { ProfileSeparator(inset: 48) }
                    item(row).disabled(failed || busy)
                }
            }
        }
        .font(.subheadline)
        .onChange(of: rows) { _, _ in dismiss() }
        .onChange(of: defaultID) { _, _ in dismiss() }
        .onChange(of: failed) { _, _ in dismiss() }
    }

    private func dismiss() {
        choose = false
        confirm = false
        replacement = nil
    }

    private func toggle(_ row: CloudAgentRow) {
        guard !busy, !failed else { return }
        if !row.enabled {
            apply(.enable(row.id))
        } else if row.id != defaultID {
            apply(.disable(row.id))
        } else if others.count > 1 {
            choose = true
        } else {
            replacement = others.first
            confirm = true
        }
    }

    private func item(_ row: CloudAgentRow) -> some View {
        let primary = row.enabled && row.id == defaultID
        return HStack(spacing: 8) {
            Button { edit(row.id) } label: {
                HStack(spacing: 10) {
                    sourceMark(row.kind).resizable().scaledToFit().frame(width: 21, height: 21).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 5) {
                        HStack(spacing: 6) {
                            Text(row.name).font(.subheadline.weight(.semibold))
                            if primary {
                                Text(p.text("默认", "Default")).font(.caption2.weight(.medium)).fixedSize()
                                    .foregroundStyle(SkiffTheme.accentText).padding(.horizontal, 6).padding(.vertical, 2)
                                    .background(ProfileStyle.subtle, in: RoundedRectangle(cornerRadius: 6))
                            }
                        }
                        HStack(spacing: 3) {
                            Text(row.model)
                            if let effort = row.effort { Text("· " + effort).layoutPriority(1) }
                            Image(systemName: "chevron.right").font(.caption2)
                        }.font(.footnote).foregroundStyle(SkiffTheme.muted)
                    }.lineLimit(2).multilineTextAlignment(.leading)
                }
                .frame(maxWidth: .infinity, minHeight: 48, alignment: .leading).contentShape(Rectangle())
            }.buttonStyle(.plain).foregroundStyle(SkiffTheme.ink).accessibilityIdentifier("cloud-edit-" + row.id)
            if row.enabled && !primary {
                Button { apply(.makeDefault(row.id)) } label: {
                    Text(p.text("设为默认", "Set as default")).font(.footnote).frame(minWidth: 44, minHeight: 44)
                }
                .foregroundStyle(SkiffTheme.accentText).accessibilityValue(row.name).accessibilityIdentifier("cloud-default-" + row.id)
            }
            let control = Toggle(row.name, isOn: Binding(get: { row.enabled }, set: { _ in toggle(row) }))
                .labelsHidden().tint(SkiffTheme.accent).frame(minHeight: 44).accessibilityIdentifier("cloud-switch-" + row.id)
            if primary {
                control.confirmationDialog(p.text("请选择新的默认智能体", "Choose a new default agent"),
                                           isPresented: $choose, titleVisibility: .visible) {
                    ForEach(others) { next in
                        Button(next.name) { replacement = next; confirm = true }
                    }
                    Button(p.text("取消", "Cancel"), role: .cancel) {}
                }
                .alert(others.isEmpty ? p.text("停用最后一个智能体？", "Disable the last agent?") :
                        p.text("停用 \(row.name)？", "Disable \(row.name)?"), isPresented: $confirm) {
                    Button(p.text("取消", "Cancel"), role: .cancel) {}
                    Button(others.isEmpty ? p.text("停用", "Disable") : p.text("切换并停用", "Switch and disable"), role: .destructive) {
                        guard !failed, !busy, others.isEmpty || others.contains(where: { $0.id == replacement?.id }) else { return }
                        apply(replacement.map { .replace(row.id, $0.id) } ?? .disableLast(row.id))
                    }
                } message: {
                    if let next = replacement {
                        Text(p.text("将由 \(next.name) 作为默认智能体，执行新的云电脑任务。", "\(next.name) will be the default for new cloud computer tasks."))
                    } else {
                        Text(p.text("停用后，云电脑将无法执行新任务。你可以随时重新启用智能体。", "Your cloud computer won’t be able to run new tasks. You can enable an agent at any time."))
                    }
                }
            } else { control }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
    }
}
