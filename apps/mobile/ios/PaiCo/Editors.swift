import SwiftUI
import UniformTypeIdentifiers

struct AddSkillSheet: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let onClose: () -> Void
    private enum Mode: Hashable { case recommended, custom }
    @State private var mode = Mode.recommended
    @StateObject private var customDraft = SkillEditorDraft(skill: Skill(), content: "")
    @State private var search = ""
    @State private var loading = true

    var body: some View {
        VStack(spacing: 0) {
            SkiffSegmentedControl(options: [
                (Mode.recommended, p.text("平台推荐", "Recommended")),
                (Mode.custom, p.text("自定义创建", "Create custom"))
            ], selection: $mode)
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            .accessibilityIdentifier("skiff-add-skill-mode")

            if mode == .recommended {
                recommendations
            } else {
                SkillEditor(draft: customDraft, onSaved: onClose, embedded: true)
            }
        }
        .navigationTitle(p.text("添加技能", "Add skill"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                if mode == .custom {
                    SkiffSheetButton(.cancel, action: onClose)
                        .accessibilityIdentifier("skiff-add-skill-done")
                        .disabled(state.busy)
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                if mode == .recommended {
                    SkiffSheetButton(.close, action: onClose)
                        .accessibilityIdentifier("skiff-add-skill-done")
                        .disabled(state.busy)
                }
            }
        }
        .navigationDestination(for: String.self) { id in
            RecommendedSkillDetail(id: id)
        }
        .skiffSheetNavigation()
        .task { await reloadCatalog() }
        .presentationDetents([.large])
        .interactiveDismissDisabled(state.busy)
    }

    private var recommendations: some View {
        VStack(spacing: 0) {
            SkiffSearchField(placeholder: p.text("搜索技能", "Search skills"),
                             text: $search,
                             clearLabel: p.text("清除搜索", "Clear search"),
                             identifier: "skiff-recommended-skill-search")
                .padding(.horizontal, 16)
                .padding(.bottom, 10)
            SkiffHairlineDivider()

            if !state.recommendedSkillsLoaded {
                CenteredPanel {
                    if loading { ProgressView().tint(SkiffTheme.muted) }
                    else { SkiffSecondaryButton(title: p.text("重新加载", "Reload"), compact: true) { Task { await reloadCatalog() } } }
                }
            } else {
                let matches = state.recommendedSkills.filter { $0.matches(search) }
                if matches.isEmpty {
                    SkiffEmptyState(title: p.text("暂无匹配技能", "No matching skills"), symbol: "magnifyingglass")
                } else {
                    ScrollView {
                        LazyVStack(spacing: 8) {
                            ForEach(matches) { item in
                                HStack(spacing: 12) {
                                    NavigationLink(value: item.id) {
                                        VStack(alignment: .leading, spacing: 4) {
                                            Text(item.name)
                                                .font(.system(size: 14.5, weight: .semibold))
                                                .foregroundStyle(SkiffTheme.ink)
                                            if !item.description.isEmpty {
                                                Text(item.description)
                                                    .font(.system(size: 12.5))
                                                    .foregroundStyle(SkiffTheme.muted)
                                                    .lineLimit(2)
                                            }
                                            if item.fileCount > 0 {
                                                HStack(spacing: 4) {
                                                    Image(systemName: "doc.on.doc")
                                                    Text(p.text("\(item.fileCount) 个参考文件", item.fileCount == 1 ? "1 reference file" : "\(item.fileCount) reference files"))
                                                }
                                                .font(.system(size: 11.5))
                                                .foregroundStyle(SkiffTheme.weak)
                                            }
                                        }
                                        .frame(maxWidth: .infinity, alignment: .leading)
                                        .contentShape(Rectangle())
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityIdentifier("skiff-recommended-detail-" + item.id)

                                    RecommendedSkillInstallButton(item: item)
                                }
                                .padding(14)
                                .linearPanel(SkiffTheme.card, radius: 10)
                            }
                        }
                        .padding(16)
                    }
                    .refreshable { await reloadCatalog() }
                }
            }
        }
    }

    private func reloadCatalog() async {
        loading = true
        await state.loadRecommendedSkills()
        loading = false
    }
}

struct RecommendedSkillsHome: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var loading = true
    @State private var search = ""
    var query: String? = nil
    var embeddedHeaderHidden = false

    var body: some View {
        VStack(spacing: 0) {
            if query == nil {
                SkiffSearchField(placeholder: p.text("搜索技能", "Search skills"),
                                 text: $search,
                                 clearLabel: p.text("清除搜索", "Clear search"))
                    .padding(.horizontal, 16)
                    .padding(.vertical, 10)
            }
            catalog
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(SkiffTheme.canvas)
        .task { await reload() }
        .refreshable { await reload() }
    }

    private var catalog: some View {
        Group {
            if state.recommendedSkillsLoaded && state.recommendedSkills.isEmpty {
                SkiffEmptyState(title: p.text("暂无推荐技能", "No recommendations"), symbol: "sparkles")
            } else if state.recommendedSkillsLoaded && !state.recommendedSkills.contains(where: { $0.matches(query ?? search) }) {
                SkiffEmptyState(title: p.text("暂无匹配技能", "No matching skills"), symbol: "magnifyingglass")
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 10) {
                        if !embeddedHeaderHidden {
                            SkiffSectionHeader(p.text("平台推荐技能", "Recommended skills"))
                        }
                        if !state.recommendedSkillsLoaded {
                            if loading {
                                HStack { Spacer(); ProgressView().tint(SkiffTheme.muted); Spacer() }.padding(.vertical, 32)
                            } else {
                                SkiffSecondaryButton(title: p.text("重新加载", "Reload"), compact: true) { Task { await reload() } }
                            }
                        } else {
                            let items = state.recommendedSkills.filter { $0.matches(query ?? search) }
                            LazyVGrid(columns: [GridItem(.adaptive(minimum: 260), spacing: 12)], spacing: 12) {
                                ForEach(items) { item in
                                    HStack(spacing: 12) {
                                        VStack(alignment: .leading, spacing: 4) {
                                            Text(item.name)
                                                .font(.system(size: 14, weight: .semibold))
                                                .foregroundStyle(SkiffTheme.ink)
                                            if !item.description.isEmpty {
                                                Text(item.description)
                                                    .font(.system(size: 12.5))
                                                    .foregroundStyle(SkiffTheme.muted)
                                                    .lineLimit(2)
                                            }
                                        }
                                        Spacer(minLength: 8)
                                        RecommendedSkillInstallButton(item: item, identifierPrefix: "skiff-home-recommended")
                                    }
                                    .padding(14)
                                    .linearPanel(SkiffTheme.card, radius: 12)
                                }
                            }
                        }
                    }
                    .padding(16)
                }
            }
        }
    }
    private func reload() async {
        loading = true
        await state.loadRecommendedSkills()
        loading = false
    }
}

struct RecommendedSkillInstallButton: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let item: RecommendedSkill
    var inToolbar = false
    var identifierPrefix = "skiff-recommended"

    var body: some View {
        if item.installed && inToolbar {
            Label(p.text("已添加", "Added"), systemImage: "checkmark")
                .accessibilityIdentifier(identifierPrefix + "-added-" + item.id)
        } else if item.installed {
            HStack(spacing: 4) {
                Image(systemName: "checkmark").font(.system(size: 11, weight: .semibold))
                Text(p.text("已添加", "Added")).font(.system(size: 12.5, weight: .medium))
            }
            .foregroundStyle(SkiffTheme.muted)
            .padding(.horizontal, 10)
            .frame(height: 32)
            .background(SkiffTheme.raised, in: RoundedRectangle(cornerRadius: 7))
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier(identifierPrefix + "-added-" + item.id)
        } else if state.installingRecommendedSkillID == item.id {
            ProgressView().controlSize(.small).accessibilityLabel(p.text("正在添加", "Adding"))
        } else {
            let add = Button(p.text("添加", "Add")) {
                Task { await state.installRecommendedSkill(item.id) }
            }
            .disabled(state.busy)
            .accessibilityLabel(p.text("添加", "Add") + " " + item.name)
            .accessibilityIdentifier(identifierPrefix + "-install-" + item.id)
            if inToolbar { add } else { add.buttonStyle(SkiffSecondaryButtonStyle(compact: true)) }
        }
    }
}

private struct SkillReferenceRows: View {
    let references: [SkillReference]
    var body: some View {
        SkiffGroupedCard {
            ForEach(Array(references.enumerated()), id: \.element.id) { index, file in
                if index > 0 { SkiffHairlineDivider() }
                HStack(spacing: 10) {
                    Image(systemName: "doc").font(.system(size: 14)).foregroundStyle(SkiffTheme.muted)
                    Text(file.path).font(.system(size: 13.5)).foregroundStyle(SkiffTheme.ink)
                    Spacer()
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 11)
                .accessibilityIdentifier("skiff-skill-reference-" + file.path)
            }
        }
    }
}

private struct RecommendedSkillDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let id: String
    @State private var loaded = false
    private var item: RecommendedSkill? { state.recommendedSkills.first { $0.id == id } }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if let item {
                        if !item.description.isEmpty {
                            Text(item.description)
                                .font(.system(size: 14))
                                .foregroundStyle(SkiffTheme.muted)
                        }
                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader("SKILL.md")
                            SkiffCard {
                                if let content = item.content {
                                    MarkdownText(content: content, reading: true)
                                        .accessibilityIdentifier("skiff-recommended-content")
                                } else if state.busy {
                                    ProgressView().tint(SkiffTheme.muted)
                                } else if !loaded {
                                    SkiffSecondaryButton(title: p.text("重新加载", "Reload"), compact: true) {
                                        Task { loaded = await state.loadRecommendedSkill(id) }
                                    }
                                }
                            }
                        }
                        if let references = item.references, !references.isEmpty {
                            VStack(alignment: .leading, spacing: 8) {
                                SkiffSectionHeader(p.text("参考文件", "Reference files"))
                                SkillReferenceRows(references: references)
                            }
                        }
                    }
                }
                .padding(16)
                .frame(maxWidth: 720, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
        }
        .navigationTitle(item?.name ?? p.text("技能", "Skill"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if let item { RecommendedSkillInstallButton(item: item, inToolbar: true) }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .task { loaded = await state.loadRecommendedSkill(id) }
    }
}

private struct SkillTagPill: View {
    let tag: String

    private var tone: Color {
        let palette: [Color] = [
            SkiffTheme.adaptive(dark: 0xA7ACDC, light: 0x4B528B),
            SkiffTheme.adaptive(dark: 0x9DBBD0, light: 0x41647E),
            SkiffTheme.adaptive(dark: 0xA4C2AC, light: 0x3E6951),
            SkiffTheme.adaptive(dark: 0xD5BA91, light: 0x805B32),
            SkiffTheme.adaptive(dark: 0xCBAAC1, light: 0x805573),
            SkiffTheme.adaptive(dark: 0xB1B6C3, light: 0x555D6B)
        ]
        let index: Int
        switch tag.lowercased() {
        case "界面", "ui": index = 1
        case "设计", "design": index = 0
        case "文档", "docs": index = 2
        case "知识库", "knowledge": index = 0
        case "检索", "search": index = 1
        case "审查", "review": index = 3
        case "测试", "testing": index = 4
        case "流程", "workflow": index = 1
        case "验收", "qa": index = 2
        default: index = Int(tag.lowercased().utf8.reduce(UInt(2166136261)) { ($0 ^ UInt($1)) &* 16777619 } % UInt(palette.count))
        }
        return palette[index]
    }

    var body: some View {
        Text(tag)
            .font(.system(size: 11.5, weight: .medium))
            .foregroundStyle(tone)
            .lineLimit(1)
            .padding(.horizontal, 9).padding(.vertical, 4)
            .background(tone.opacity(0.10), in: Capsule())
    }
}

struct SkillDetailPresentation {
    private(set) var editingID: String?
    func isEditing(_ skillID: String) -> Bool { editingID == skillID }
    mutating func edit(_ skillID: String) { editingID = skillID }
    mutating func browse() { editingID = nil }
}

struct SkillDetailView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let skill: Skill
    let content: String
    var showsBackButton = true
    @State private var presentation = SkillDetailPresentation()
    @State private var reference: SkillReference?

    var body: some View {
        VStack(spacing: 0) {
            reader
        }
        .navigationTitle(p.text("技能", "Skill"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    Button(p.text("编辑", "Edit"), systemImage: "pencil") { presentation.edit(skill.id) }
                        .accessibilityIdentifier("skiff-skill-edit")
                    Divider()
                    Button(p.text("删除", "Delete"), systemImage: "trash", role: .destructive) {
                        state.requestSkillDeletion(skill)
                    }
                    .accessibilityIdentifier("skiff-skill-delete")
                } label: {
                    Image(systemName: "ellipsis")
                }
                .accessibilityLabel(p.text("更多", "More"))
                .accessibilityIdentifier("skiff-skill-more")
                .disabled(state.busy)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .sheet(isPresented: Binding(get: { presentation.isEditing(skill.id) }, set: { if !$0 { presentation.browse() } })) {
            SkillEditor(skill: skill, content: content, onSaved: { presentation.browse() }, onCancel: { presentation.browse() })
                .navigationTitle(p.text("编辑技能", "Edit skill"))
                .navigationBarTitleDisplayMode(.inline)
                .skiffSheetNavigation()
                .interactiveDismissDisabled(state.busy)
        }
        .onChange(of: skill.id) { _, _ in presentation.browse(); reference = nil }
        .sheet(item: $reference) { file in
            SkillReferenceReader(skillID: skill.id, file: file)
        }
    }

    private var reader: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 24) {
                VStack(alignment: .leading, spacing: 10) {
                    Text(skill.name)
                        .font(.system(size: 26, weight: .semibold))
                        .tracking(-0.5)
                        .accessibilityAddTraits(.isHeader)
                        .accessibilityIdentifier("skiff-skill-detail-title")
                        .textSelection(.enabled)
                    if !skill.tags.isEmpty {
                        WrappingRow {
                            ForEach(Array(skill.tags.enumerated()), id: \.offset) { _, tag in
                                SkillTagPill(tag: tag)
                            }
                        }
                    }
                    if !skill.description.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text(skill.description)
                            .font(.system(size: 14.5))
                            .foregroundStyle(SkiffTheme.muted)
                            .lineSpacing(4)
                            .textSelection(.enabled)
                    }
                    if skill.source_type == "external", let url = URL(string: skill.source_ref), NativeMarkdown.safeLink(url) {
                        Link(destination: url) {
                            Label(skill.source_ref, systemImage: "link")
                                .font(.system(size: 13.5))
                                .foregroundStyle(SkiffTheme.accentText)
                                .lineLimit(2)
                        }
                        .accessibilityIdentifier("skiff-skill-source-link")
                    }
                }
                VStack(alignment: .leading, spacing: 10) {
                    Text("SKILL.md")
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(SkiffTheme.muted)
                        .accessibilityAddTraits(.isHeader)
                    SkiffHairlineDivider()
                    MarkdownText(content: content, reading: true)
                        .font(.system(size: 14.5))
                        .accessibilityIdentifier("skiff-skill-detail-content")
                }
                if let references = skill.references, !references.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        sectionTitle(p.text("参考文件", "Reference files"))
                        SkiffGroupedCard {
                            ForEach(Array(references.enumerated()), id: \.element.id) { index, file in
                                if index > 0 { SkiffHairlineDivider() }
                                Button { reference = file } label: {
                                    SkiffSurfaceRow(title: file.path, chevron: true, leading: {
                                        Image(systemName: "doc")
                                            .font(.system(size: 14))
                                            .foregroundStyle(SkiffTheme.muted)
                                    })
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("skiff-skill-reference-" + file.path)
                            }
                        }
                    }
                }
                VStack(alignment: .leading, spacing: 10) {
                    sectionTitle(p.text("使用派派", "Pais using this skill"))
                    let members = state.workspace.references(to: skill.id)
                    if members.isEmpty {
                        Text(p.text("暂无派派", "No Pais"))
                            .font(.system(size: 13.5))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                    ForEach(members) { member in
                        if let bot = state.workspace.bots.first(where: { $0.id == member.id }) {
                            HStack(spacing: 10) {
                                MemberAvatar(bot: bot, size: 26)
                                Text(bot.displayName(chinese: p.chinese))
                                    .font(.system(size: 14, weight: .medium))
                            }
                        } else {
                            Text(member.name).font(.system(size: 14))
                        }
                    }
                }
            }
            .frame(maxWidth: 760, alignment: .leading)
            .padding(.horizontal, 24)
            .padding(.top, 12)
            .padding(.bottom, 32)
            .frame(maxWidth: .infinity, alignment: .center)
        }
        .background(SkiffTheme.canvas)
        .foregroundStyle(SkiffTheme.ink)
    }

    private func sectionTitle(_ title: String) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title).font(.system(size: 15, weight: .semibold)).accessibilityAddTraits(.isHeader)
            SkiffHairlineDivider()
        }
    }
}

private struct SkillReferenceReader: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let skillID: String
    let file: SkillReference
    @State private var content: String?
    @State private var loading = true
    @State private var attempt = 0

    var body: some View {
        VStack(spacing: 0) {
            Group {
                if let content {
                    ScrollView {
                        Group {
                            if ["md", "markdown"].contains((file.path as NSString).pathExtension.lowercased()) {
                                MarkdownText(content: content, reading: true)
                            } else {
                                Text(content).font(.system(size: 13.5, design: .monospaced)).textSelection(.enabled)
                            }
                        }
                        .frame(maxWidth: 760, alignment: .leading)
                        .padding(24)
                        .frame(maxWidth: .infinity, alignment: .center)
                        .accessibilityIdentifier("skiff-skill-reference-content")
                    }
                } else if loading {
                    CenteredPanel { ProgressView().tint(SkiffTheme.muted) }
                } else {
                    SkiffEmptyState(title: p.text("暂时无法查看文件", "File unavailable"),
                                    subtitle: p.text("请检查网络连接后重试。", "Check your connection and try again."),
                                    symbol: "doc") {
                        SkiffSecondaryButton(title: p.text("重试", "Retry"), compact: true) { attempt += 1 }
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .foregroundStyle(SkiffTheme.ink)
        .navigationTitle((file.path as NSString).lastPathComponent)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { dismiss() }
                    .accessibilityIdentifier("skiff-skill-reference-done")
            }
        }
        .skiffSheetNavigation()
        .task(id: attempt) {
            loading = true
            defer { loading = false }
            content = try? await state.loadSkillReference(skillID: skillID, path: file.path)
        }
    }
}

@MainActor
final class SkillEditorDraft: ObservableObject {
    @Published var skill: Skill
    @Published var content: String
    @Published var source: String
    @Published var external: Bool
    @Published var tags: String

    init(skill: Skill, content: String) {
        self.skill = skill; self.content = content
        tags = skill.tags.joined(separator: ", ")
        let isExternal = skill.source_type == "external"
        external = isExternal
        source = isExternal ? skill.source_ref : ""
    }
}

struct SkillEditor: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @StateObject private var draft: SkillEditorDraft
    var onSaved: (() -> Void)?
    var onCancel: (() -> Void)?
    var embedded: Bool
    @State private var importing = false

    init(skill: Skill, content: String, onSaved: (() -> Void)? = nil, onCancel: (() -> Void)? = nil) {
        _draft = StateObject(wrappedValue: SkillEditorDraft(skill: skill, content: content))
        self.onSaved = onSaved; self.onCancel = onCancel; embedded = false
    }
    init(draft: SkillEditorDraft, onSaved: (() -> Void)? = nil, embedded: Bool = false) {
        _draft = StateObject(wrappedValue: draft)
        self.onSaved = onSaved; self.embedded = embedded
    }
    var existing: Bool { state.workspace.skills.contains { $0.id == draft.skill.id } }
    var valid: Bool {
        !draft.skill.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
        (draft.external ? draft.source.hasPrefix("https://") : !draft.content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
    }

    private var scopeLabel: String {
        switch draft.skill.scope {
        case "bot": p.text("派派", "Pais")
        case "worker": p.text("执行任务", "Tasks")
        default: p.text("派派和执行任务", "Pais and tasks")
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            form
        }
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                if !embedded, let onCancel {
                    SkiffSheetButton(.cancel, action: onCancel)
                        .disabled(state.busy)
                        .accessibilityIdentifier("skiff-skill-cancel")
                }
            }
            ToolbarItem(placement: .confirmationAction) {
                saveHeaderButton
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .fileImporter(isPresented: $importing, allowedContentTypes: [.plainText, UTType(filenameExtension: "md") ?? .plainText]) { result in
            do {
                let url = try result.get()
                let granted = url.startAccessingSecurityScopedResource()
                defer { if granted { url.stopAccessingSecurityScopedResource() } }
                let data = try Data(contentsOf: url)
                guard data.count <= 1024 * 1024, let text = String(data: data, encoding: .utf8) else { throw SkiffError.invalidInput }
                draft.content = text
                if draft.skill.name.isEmpty { draft.skill.name = url.deletingPathExtension().lastPathComponent }
            } catch { state.error = error }
        }
    }

    private var form: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                VStack(alignment: .leading, spacing: 8) {
                    SkiffSectionHeader(p.text("技能信息", "Skill information"))
                    SkiffCard {
                        VStack(alignment: .leading, spacing: 12) {
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(p.text("名称", "Name"))
                                SkiffInputFrame {
                                    TextField(p.text("名称", "Name"), text: $draft.skill.name,
                                              prompt: Text(p.text("名称", "Name")).foregroundStyle(SkiffTheme.weak))
                                        .font(.system(size: 14.5))
                                        .foregroundStyle(SkiffTheme.ink)
                                        .textFieldStyle(.plain)
                                        .accessibilityIdentifier("skiff-skill-name")
                                }
                            }
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(p.text("描述", "Description"))
                                SkiffTextField(placeholder: p.text("描述", "Description"), text: $draft.skill.description, axis: .vertical, lineLimit: 2...4)
                            }
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(p.text("标签", "Tags"))
                                SkiffInputFrame {
                                    TextField(p.text("逗号分隔", "Comma separated"), text: $draft.tags,
                                              prompt: Text(p.text("逗号分隔", "Comma separated")).foregroundStyle(SkiffTheme.weak),
                                              axis: .vertical)
                                        .font(.system(size: 14.5))
                                        .foregroundStyle(SkiffTheme.ink)
                                        .textFieldStyle(.plain)
                                        .accessibilityIdentifier("skiff-skill-tags")
                                }
                            }
                            HStack {
                                Text(p.text("适用范围", "Scope")).font(.system(size: 14)).foregroundStyle(SkiffTheme.ink)
                                Spacer()
                                Menu {
                                    Picker(p.text("适用范围", "Scope"), selection: $draft.skill.scope) {
                                        Text(p.text("派派和执行任务", "Pais and tasks")).tag("both")
                                        Text(p.text("派派", "Pais")).tag("bot")
                                        Text(p.text("执行任务", "Tasks")).tag("worker")
                                    }
                                } label: {
                                    HStack(spacing: 5) {
                                        Text(scopeLabel).font(.system(size: 13.5)).foregroundStyle(SkiffTheme.muted)
                                        Image(systemName: "chevron.up.chevron.down").font(.system(size: 10)).foregroundStyle(SkiffTheme.weak)
                                    }
                                    .padding(.horizontal, 10).frame(height: 34)
                                    .linearPanel(SkiffTheme.canvas, radius: 7)
                                }
                            }
                        }
                    }
                }

                VStack(alignment: .leading, spacing: 8) {
                    SkiffSectionHeader("SKILL.md")
                    SkiffCard {
                        VStack(alignment: .leading, spacing: 12) {
                            SkiffSegmentedControl(options: [
                                (false, p.text("手动 / 文件", "Manual / file")),
                                (true, p.text("公开链接", "Public link"))
                            ], selection: $draft.external)

                            if draft.external {
                                SkiffInputFrame {
                                    TextField("https://…/SKILL.md", text: $draft.source,
                                              prompt: Text("https://…/SKILL.md").foregroundStyle(SkiffTheme.weak))
                                        .font(.system(size: 14))
                                        .foregroundStyle(SkiffTheme.ink)
                                        .textFieldStyle(.plain)
                                        .keyboardType(.URL)
                                        .textInputAutocapitalization(.never)
                                        .autocorrectionDisabled()
                                        .accessibilityIdentifier("skiff-skill-source")
                                }
                                if !draft.content.isEmpty { MarkdownText(content: draft.content, reading: true) }
                            } else {
                                TextEditor(text: $draft.content)
                                    .font(.system(size: 13, design: .monospaced))
                                    .foregroundStyle(SkiffTheme.ink)
                                    .scrollContentBackground(.hidden)
                                    .padding(8)
                                    .frame(minHeight: 170)
                                    .background(SkiffTheme.input, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                                    .overlay { RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(SkiffTheme.line, lineWidth: 1) }
                                    .accessibilityIdentifier("skiff-skill-content")

                                Button { importing = true } label: {
                                    Label(p.text("导入 Markdown 文件", "Import Markdown file"), systemImage: "square.and.arrow.down")
                                }
                                .buttonStyle(SkiffSecondaryButtonStyle(compact: true))
                            }
                        }
                    }
                }

            }
            .padding(16)
            .frame(maxWidth: 720)
            .frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
    }

    private var saveHeaderButton: some View {
        SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: state.busy, action: performSave)
            .disabled(state.busy || !valid)
            .accessibilityIdentifier("skiff-skill-save")
    }

    private func performSave() {
        var skill = draft.skill
        skill.tags = parseSkillTags(draft.tags)
        Task {
            if await state.saveSkill(skill, content: draft.content, source: draft.external ? draft.source : "") { onSaved?() }
        }
    }
}
