import SwiftUI
import UniformTypeIdentifiers

struct MemberRelationFields: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Binding var relations: [MemberRelation]
    var body: some View {
        SkiffGroupedCard {
            ForEach(Array(state.workspace.orderedMembers.enumerated()), id: \.element.id) { index, bot in
                if index > 0 { SkiffHairlineDivider() }
                let selected = relations.contains { $0.bot_id == bot.id }
                VStack(alignment: .leading, spacing: 8) {
                    Toggle(isOn: Binding(get: { selected }, set: { value in
                        if value { relations.append(.init(bot_id: bot.id, relation_description: "", direct: true)) }
                        else { relations.removeAll { $0.bot_id == bot.id } }
                    })) {
                        HStack(spacing: 10) {
                            MemberAvatar(bot: bot, size: 28)
                            Text(bot.displayName(chinese: p.chinese))
                                .font(.system(size: 14, weight: .medium))
                                .foregroundStyle(SkiffTheme.ink)
                        }
                    }
                    if selected {
                        SkiffTextField(placeholder: p.text("关系描述（可选）", "Relationship (optional)"), text: Binding(
                            get: { relations.first { $0.bot_id == bot.id }?.relation_description ?? "" },
                            set: { value in if let i = relations.firstIndex(where: { $0.bot_id == bot.id }) { relations[i].relation_description = String(value.prefix(1000)) } }
                        ), axis: .vertical, fill: SkiffTheme.canvas)
                    }
                }
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
            }
        }
    }
}

struct ProjectBootstrapEditor: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var groupID: String? = nil
    var onSaved: () -> Void
    @State private var name = ""
    @State private var description = ""
    @State private var relations: [MemberRelation] = []
    private var canCreate: Bool {
        !state.busy && !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && name.count <= 80
    }
    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(title: p.text("新建项目", "New project"), leading: {
                Button(p.text("取消", "Cancel"), action: onSaved)
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.muted)
            }, trailing: {
                Button(p.text("创建", "Create")) {
                    Task { if await state.createProject(name: name, description: description, groupID: groupID, relations: relations) { onSaved() } }
                }
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(canCreate ? SkiffTheme.accentText : SkiffTheme.weak)
                .disabled(!canCreate)
            })

            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    SkiffCard {
                        VStack(alignment: .leading, spacing: 12) {
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(p.text("名称", "Name"))
                                SkiffTextField(placeholder: p.text("名称", "Name"), text: $name)
                            }
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(p.text("简介（可选）", "Description (optional)"))
                                SkiffTextField(placeholder: p.text("简介（可选）", "Description (optional)"), text: $description, axis: .vertical, lineLimit: 2...5)
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("关联派派（可选）", "Link Pais (optional)"))
                        MemberRelationFields(relations: $relations)
                    }
                }
                .padding(16)
                .frame(maxWidth: 600)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
    }
}

struct GroupBootstrapEditor: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    var initialProjects: [String] = []
    var onSaved: () -> Void
    @State private var name = ""
    @State private var description = ""
    @State private var search = ""
    @State private var projects: Set<String> = []
    private var canCreate: Bool {
        !state.busy && !(name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && projects.isEmpty) && name.count <= 80
    }
    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(title: p.text("新建项目组", "New group"), leading: {
                Button(p.text("取消", "Cancel"), action: onSaved)
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.muted)
            }, trailing: {
                Button(p.text("创建", "Create")) {
                    Task { if await state.createGroup(name: name, description: description, projects: projects.sorted()) { onSaved() } }
                }
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(canCreate ? SkiffTheme.accentText : SkiffTheme.weak)
                .disabled(!canCreate)
            })

            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    SkiffCard {
                        VStack(alignment: .leading, spacing: 12) {
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(projects.isEmpty ? p.text("名称", "Name") : p.text("名称（可选）", "Name (optional)"))
                                SkiffTextField(placeholder: projects.isEmpty ? p.text("名称", "Name") : p.text("名称（可选）", "Name (optional)"), text: $name)
                            }
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(p.text("简介（可选）", "Description (optional)"))
                                SkiffTextField(placeholder: p.text("简介（可选）", "Description (optional)"), text: $description, axis: .vertical, lineLimit: 2...5)
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("合并已有项目", "Combine existing projects"))
                        SkiffSearchField(placeholder: p.text("搜索项目", "Search projects"), text: $search, clearLabel: p.text("清除搜索", "Clear search"))
                        let available = state.workspace.projects.filter { $0.group_id == nil && (search.isEmpty || ($0.name + " " + ($0.code ?? "") + " " + $0.description).localizedCaseInsensitiveContains(search)) }
                        SkiffGroupedCard {
                            if available.isEmpty {
                                EmptySectionText(search.isEmpty ? p.text("暂无可合并项目", "No projects to combine") : p.text("暂无匹配项目", "No matching projects"))
                            } else {
                                ForEach(Array(available.enumerated()), id: \.element.id) { index, project in
                                    if index > 0 { SkiffHairlineDivider() }
                                    Toggle(isOn: Binding(get: { projects.contains(project.id) }, set: { if $0 { projects.insert(project.id) } else { projects.remove(project.id) } })) {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text(project.name).font(.system(size: 14, weight: .medium)).foregroundStyle(SkiffTheme.ink)
                                            if let code = project.code, !code.isEmpty {
                                                Text(code).font(.system(size: 11.5, design: .monospaced)).foregroundStyle(SkiffTheme.muted)
                                            }
                                        }
                                    }
                                    .padding(.horizontal, 14)
                                    .padding(.vertical, 10)
                                }
                            }
                        }
                    }
                }
                .padding(16)
                .frame(maxWidth: 600)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .onAppear { projects = Set(initialProjects) }
    }
}

struct ProjectEditor: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State var project: Project
    @State private var info = false
    @State private var baseline: Project?
    @State private var relations: [MemberRelation] = []
    @State private var confirmDelete = false
    @State private var upgrade = false
    @State private var showPreview = false

    private var titleText: String {
        [project.code, project.name].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }
    private var canSave: Bool {
        !state.busy && !project.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && project.name.count <= 80
    }
    private var selectedGroupLabel: String {
        if let gid = project.group_id, let group = state.workspace.groups.first(where: { $0.id == gid }) {
            return (group.code ?? "") + " " + group.name
        }
        return p.text("独立项目", "Standalone")
    }

    var body: some View {
        VStack(spacing: 0) {
            SkiffTopBar(leading: {
                SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back")) { dismiss() }
                    .accessibilityIdentifier("skiff-nav-back")
                Text(titleText)
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                    .accessibilityAddTraits(.isHeader)
                    .accessibilityIdentifier("skiff-project-detail-code-" + project.id)
            }, trailing: {
                if info {
                    Button(p.text("保存", "Save")) {
                        project.members = relations
                        Task {
                            if await state.saveProject(project, baseline: baseline), let latest = state.workspace.projects.first(where: { $0.id == project.id }) {
                                project = latest; baseline = latest; relations = latest.members ?? []
                            }
                        }
                    }
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(canSave ? SkiffTheme.accentText : SkiffTheme.weak)
                    .frame(minWidth: 44, minHeight: 44)
                    .disabled(!canSave)
                }
            })

            HStack(spacing: 4) {
                ForEach([false, true], id: \.self) { details in
                    Button { info = details } label: {
                        Text(details ? p.text("资料", "Details") : p.text("任务", "Tasks"))
                            .font(.system(size: 14, weight: .medium))
                            .foregroundStyle(info == details ? SkiffTheme.ink : SkiffTheme.muted)
                            .frame(minWidth: 70, minHeight: 32)
                            .background(info == details ? SkiffTheme.selectionBg : .clear, in: RoundedRectangle(cornerRadius: 8))
                            .frame(height: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier(details ? "project-info-tab" : "project-tasks-tab")
                    .accessibilityAddTraits(info == details ? .isSelected : [])
                }
            }
            .padding(.top, 6)

            ScrollViewReader { proxy in
                projectContent { id in proxy.scrollTo(id, anchor: .center) }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
        .task(id: project.id) { await state.refreshProjectTasks(project.id) }
        .onAppear { if baseline == nil { baseline = project; relations = project.members ?? [] } }
        .sheet(isPresented: $upgrade) {
            GroupBootstrapEditor(initialProjects: [project.id], onSaved: {
                upgrade = false
                if let updated = state.workspace.projects.first(where: { $0.id == project.id }) {
                    project = updated; baseline = updated; relations = updated.members ?? []
                }
            })
        }
        .alert(p.text("删除项目？", "Delete project?"), isPresented: $confirmDelete) {
            Button(p.text("删除", "Delete"), role: .destructive) { Task { if await state.deleteProject(project) { dismiss() } } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { Text(p.text("将同步更新关联派派的记忆，不删除派派与会话。", "Related Pais' memory will be updated. Pais and conversations are kept.")) }
    }

    private func projectContent(locate: @escaping (String) -> Void) -> some View {
            ScrollView {
                let liveProject = state.workspace.projects.first(where: { $0.id == project.id }) ?? project
                VStack(alignment: .leading, spacing: 20) {
                    if !info {
                        SkiffCard {
                            if !state.workspace.hasStructuredTasks(for: liveProject) {
                                ForEach(liveProject.active_tasks ?? []) { task in ProjectActiveTaskRow(task: task) }
                            }
                            ProjectTasksSectionView(project: liveProject, locate: locate)
                        }
                    } else {
                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader(p.text("基本信息", "Details"))
                            SkiffGroupedCard {
                                SkiffLabeledValueRow(label: p.text("编号", "Code"), value: project.code ?? "", monospaced: true)
                                SkiffHairlineDivider()
                                VStack(alignment: .leading, spacing: 12) {
                                    VStack(alignment: .leading, spacing: 6) {
                                        SkiffFieldLabel(p.text("名称", "Name"))
                                        SkiffTextField(placeholder: p.text("名称", "Name"), text: $project.name)
                                    }
                                    VStack(alignment: .leading, spacing: 6) {
                                        SkiffFieldLabel(p.text("简介", "Description"))
                                        SkiffTextField(placeholder: p.text("简介", "Description"), text: $project.description, axis: .vertical, lineLimit: 2...5)
                                    }
                                }
                                .padding(14)
                            }
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader(p.text("共享信息", "Shared information")) {
                                if let note = project.context_note, !note.isEmpty {
                                    Button(showPreview ? p.text("编辑", "Edit") : p.text("预览", "Preview")) {
                                        showPreview.toggle()
                                    }
                                    .font(.system(size: 12.5, weight: .medium))
                                    .foregroundStyle(SkiffTheme.accentText)
                                }
                            }
                            SkiffCard {
                                if showPreview, let note = project.context_note, !note.isEmpty {
                                    MarkdownText(content: note, reading: true)
                                } else {
                                    SkiffTextEditor(text: Binding(get: { project.context_note ?? "" }, set: { project.context_note = $0 }), minHeight: 110)
                                }
                            }
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader(p.text("关联派派", "Link Pais"))
                            MemberRelationFields(relations: $relations)
                        }

                        ProjectDevicesSectionView(project: liveProject)

                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader(p.text("项目组", "Group"))
                            SkiffGroupedCard {
                                Menu {
                                    Picker(p.text("所属项目组", "Group"), selection: $project.group_id) {
                                        Text(p.text("独立项目", "Standalone")).tag(String?.none)
                                        ForEach(state.workspace.groups) { group in Text((group.code ?? "") + " " + group.name).tag(Optional(group.id)) }
                                    }
                                } label: {
                                    SkiffSurfaceRow(title: p.text("所属项目组", "Group"), trailing: {
                                        HStack(spacing: 5) {
                                            Text(selectedGroupLabel).font(.system(size: 13.5)).foregroundStyle(SkiffTheme.muted)
                                            Image(systemName: "chevron.up.chevron.down").font(.system(size: 10, weight: .semibold)).foregroundStyle(SkiffTheme.weak)
                                        }
                                    })
                                }
                                .buttonStyle(.plain)

                                if project.group_id == nil {
                                    SkiffHairlineDivider()
                                    Button { upgrade = true } label: {
                                        SkiffSurfaceRow(title: p.text("升级为项目组", "Upgrade to group"), titleColor: SkiffTheme.accentText, leading: {
                                            Image(systemName: "rectangle.3.group").font(.system(size: 14)).foregroundStyle(SkiffTheme.accentText)
                                        })
                                    }
                                    .buttonStyle(.plain)
                                }
                            }
                        }

                        Button(role: .destructive) { confirmDelete = true } label: {
                            Text(p.text("删除项目", "Delete project"))
                        }
                        .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: false))
                    }
                }
                .padding(16)
                .frame(maxWidth: 720)
                .frame(maxWidth: .infinity)
            }
            .id(info)
            .scrollDismissesKeyboard(.interactively)
    }
}

struct ProjectDevicesSectionView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let project: Project

    struct EditTarget: Identifiable {
        let id: String
        let nodeID: String
        let description: String
        let isExisting: Bool
    }
    @State private var editTarget: EditTarget? = nil

    private var relations: [ProjectNodeRelation] { project.node_relations ?? [] }
    private var availableNodes: [Node] { state.workspace.availablePurposeNodes(for: project) }

    private func displayName(for relation: ProjectNodeRelation) -> String {
        state.workspace.nodes.first(where: { $0.id == relation.node_id })?.localizedDisplayName(chinese: p.chinese) ?? relation.node_name
    }

    private func symbol(for nodeID: String) -> String {
        guard let node = state.workspace.nodes.first(where: { $0.id == nodeID }) else { return "desktopcomputer" }
        if node.isCloud { return "cloud" }
        switch node.device_type {
        case "ios": return "iphone"
        case "android": return "smartphone"
        case "server": return "server.rack"
        default: return "desktopcomputer"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            SkiffSectionHeader(p.text("设备", "Devices")) {
                if let first = availableNodes.first {
                    Button {
                        editTarget = EditTarget(id: "add-" + first.id, nodeID: first.id, description: "", isExisting: false)
                    } label: {
                        HStack(spacing: 4) {
                            Image(systemName: "plus").font(.system(size: 11, weight: .semibold))
                            Text(p.text("添加用途", "Add purpose")).font(.system(size: 12, weight: .medium))
                        }
                        .foregroundStyle(SkiffTheme.ink)
                        .padding(.horizontal, 9)
                        .padding(.vertical, 5)
                        .background(SkiffTheme.card, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                        .overlay { RoundedRectangle(cornerRadius: 7, style: .continuous).strokeBorder(SkiffTheme.line, lineWidth: 1) }
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-project-device-add-" + project.id)
                }
            }

            SkiffGroupedCard {
                if relations.isEmpty {
                    EmptySectionText(p.text("暂无设备用途备注", "No device purposes"))
                } else {
                    ForEach(Array(relations.enumerated()), id: \.element.id) { index, relation in
                        if index > 0 { SkiffHairlineDivider() }
                        let name = displayName(for: relation)
                        SkiffSurfaceRow(
                            title: name,
                            subtitle: relation.relation_description.isEmpty ? nil : relation.relation_description,
                            leading: {
                                Image(systemName: symbol(for: relation.node_id))
                                    .font(.system(size: 14, weight: .medium))
                                    .foregroundStyle(SkiffTheme.muted)
                                    .frame(width: 28, height: 28)
                                    .background(SkiffTheme.sidebar, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                                    .overlay { RoundedRectangle(cornerRadius: 7, style: .continuous).strokeBorder(SkiffTheme.line, lineWidth: 1) }
                            },
                            trailing: {
                                SkiffIconButton(symbol: "pencil", label: p.text("编辑用途", "Edit purpose") + " · " + name, size: 13, hitSize: 34) {
                                    editTarget = EditTarget(id: "edit-" + relation.node_id, nodeID: relation.node_id,
                                                            description: relation.relation_description, isExisting: true)
                                }
                                .accessibilityIdentifier("skiff-project-device-edit-" + relation.node_id)
                            }
                        )
                        .accessibilityElement(children: .contain)
                        .accessibilityIdentifier("skiff-project-device-row-" + relation.node_id)
                    }
                }
            }
        }
        .sheet(item: $editTarget) { target in
            ProjectDevicePurposeSheet(
                project: project,
                initialNodeID: target.nodeID,
                initialDescription: target.description,
                isExisting: target.isExisting
            )
        }
    }
}

struct ProjectDevicePurposeSheet: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let project: Project
    let isExisting: Bool
    @State private var selectedNodeID: String
    @State private var purpose: String
    @State private var saving = false
    @State private var errorText = ""

    init(project: Project, initialNodeID: String, initialDescription: String, isExisting: Bool) {
        self.project = project
        self.isExisting = isExisting
        _selectedNodeID = State(initialValue: initialNodeID)
        _purpose = State(initialValue: initialDescription)
    }

    private var availableNodes: [Node] { state.workspace.availablePurposeNodes(for: project) }
    private var selectedNodeName: String {
        if let node = state.workspace.nodes.first(where: { $0.id == selectedNodeID }) {
            return node.localizedDisplayName(chinese: p.chinese)
        }
        return project.node_relations?.first(where: { $0.node_id == selectedNodeID })?.node_name ?? selectedNodeID
    }
    private var isValid: Bool { ProjectNodeRelation.isValidPurpose(purpose) }
    private var canSave: Bool { !saving && !selectedNodeID.isEmpty && isValid }

    private func submit(_ text: String) {
        guard !saving, !selectedNodeID.isEmpty, ProjectNodeRelation.isValidPurpose(text) else { return }
        saving = true
        errorText = ""
        Task {
            let err = await state.saveProjectNodeRelation(projectID: project.id, nodeID: selectedNodeID, description: text)
            saving = false
            if let err { errorText = err } else { dismiss() }
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(
                title: isExisting ? p.text("编辑设备用途", "Edit device purpose") : p.text("添加设备用途", "Add device purpose"),
                leading: {
                    Button(p.text("取消", "Cancel")) { dismiss() }
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.muted)
                        .disabled(saving)
                },
                trailing: {
                    Button(p.text("保存", "Save")) { submit(purpose) }
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(canSave ? SkiffTheme.accentText : SkiffTheme.weak)
                        .disabled(!canSave)
                        .accessibilityIdentifier("skiff-device-purpose-save")
                }
            )

            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    VStack(alignment: .leading, spacing: 6) {
                        SkiffFieldLabel(p.text("设备", "Device"))
                        if isExisting {
                            SkiffGroupedCard {
                                SkiffSurfaceRow(title: selectedNodeName)
                            }
                        } else {
                            SkiffGroupedCard {
                                Menu {
                                    Picker(p.text("设备", "Device"), selection: $selectedNodeID) {
                                        ForEach(availableNodes) { node in
                                            Text(node.localizedDisplayName(chinese: p.chinese)).tag(node.id)
                                        }
                                    }
                                } label: {
                                    SkiffSurfaceRow(title: selectedNodeName, trailing: {
                                        Image(systemName: "chevron.up.chevron.down")
                                            .font(.system(size: 10, weight: .semibold))
                                            .foregroundStyle(SkiffTheme.weak)
                                    })
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("skiff-device-purpose-picker")
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: 6) {
                        SkiffFieldLabel(p.text("用途备注", "Purpose"))
                        SkiffTextField(placeholder: p.text("一句话描述用途", "Describe its purpose"), text: $purpose, axis: .horizontal)
                            .submitLabel(.done)
                            .onSubmit { if canSave { submit(purpose) } }
                            .accessibilityIdentifier("skiff-device-purpose-input")
                    }

                    if !isValid {
                        Text(p.text("用途备注限 200 字，且只能填写一行。", "Use one line, up to 200 characters."))
                            .font(.system(size: 12.5))
                            .foregroundStyle(SkiffTheme.danger)
                            .accessibilityIdentifier("skiff-device-purpose-validation-error")
                    }
                    if !errorText.isEmpty {
                        Text(errorText)
                            .font(.system(size: 12.5))
                            .foregroundStyle(SkiffTheme.danger)
                            .accessibilityIdentifier("skiff-device-purpose-error")
                    }

                    if isExisting && !purpose.isEmpty {
                        Button {
                            purpose = ""
                            submit("")
                        } label: {
                            Text(p.text("清空用途备注", "Clear purpose"))
                        }
                        .buttonStyle(SkiffSecondaryButtonStyle(fullWidth: true, compact: true))
                        .disabled(saving)
                        .accessibilityIdentifier("skiff-device-purpose-clear")
                    }
                }
                .padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .presentationDetents([.medium])
    }
}

struct GroupEditor: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State var group: GroupRecord
    @State private var baseline: GroupRecord?
    @State private var relations: [MemberRelation] = []
    @State private var confirmDelete = false
    @State private var addProject = false
    @State private var showPreview = false
    private var latest: GroupRecord? { state.workspace.groups.first { $0.id == group.id } }

    private var titleText: String {
        [group.code, group.name].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
    }
    private var canSave: Bool {
        !state.busy && !group.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && group.name.count <= 80
    }

    var body: some View {
        VStack(spacing: 0) {
            SkiffTopBar(leading: {
                SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back")) { dismiss() }
                    .accessibilityIdentifier("skiff-nav-back")
                Text(titleText)
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                    .accessibilityAddTraits(.isHeader)
            }, trailing: {
                Button(p.text("保存", "Save")) {
                    group.members = relations
                    Task {
                        if await state.saveGroup(group, baseline: baseline), let latest = state.workspace.groups.first(where: { $0.id == group.id }) {
                            group = latest; baseline = latest; relations = latest.members?.filter { $0.direct != false } ?? []
                        }
                    }
                }
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(canSave ? SkiffTheme.accentText : SkiffTheme.weak)
                .disabled(!canSave)
            })

            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("基本信息", "Details"))
                        SkiffGroupedCard {
                            SkiffLabeledValueRow(label: p.text("编号", "Code"), value: group.code ?? "", monospaced: true)
                                .accessibilityIdentifier("skiff-group-detail-code-" + group.id)
                            SkiffHairlineDivider()
                            VStack(alignment: .leading, spacing: 12) {
                                VStack(alignment: .leading, spacing: 6) {
                                    SkiffFieldLabel(p.text("名称", "Name"))
                                    SkiffTextField(placeholder: p.text("名称", "Name"), text: $group.name)
                                }
                                VStack(alignment: .leading, spacing: 6) {
                                    SkiffFieldLabel(p.text("简介", "Description"))
                                    SkiffTextField(placeholder: p.text("简介", "Description"), text: $group.description, axis: .vertical, lineLimit: 2...5)
                                }
                            }
                            .padding(14)
                        }
                    }

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("共享信息", "Shared information")) {
                            if let note = group.context_note, !note.isEmpty {
                                Button(showPreview ? p.text("编辑", "Edit") : p.text("预览", "Preview")) {
                                    showPreview.toggle()
                                }
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(SkiffTheme.accentText)
                            }
                        }
                        SkiffCard {
                            if showPreview, let note = group.context_note, !note.isEmpty {
                                MarkdownText(content: note, reading: true)
                            } else {
                                SkiffTextEditor(text: Binding(get: { group.context_note ?? "" }, set: { group.context_note = $0 }), minHeight: 110)
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("关联派派", "Link Pais"))
                        MemberRelationFields(relations: $relations)
                    }

                    let indirect = latest?.members?.filter { candidate in candidate.direct == false && !relations.contains(where: { $0.bot_id == candidate.bot_id }) } ?? []
                    if !indirect.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader(p.text("子项目派派", "Project Pais"))
                            SkiffGroupedCard {
                                ForEach(Array(indirect.enumerated()), id: \.element.id) { index, relation in
                                    if index > 0 { SkiffHairlineDivider() }
                                    SkiffSurfaceRow(title: state.workspace.bots.first(where: { $0.id == relation.bot_id })?.name ?? relation.name ?? "")
                                }
                            }
                        }
                    }

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("子项目", "Projects")) {
                            Button { addProject = true } label: {
                                Image(systemName: "plus")
                                    .font(.system(size: 12, weight: .semibold))
                                    .foregroundStyle(SkiffTheme.muted)
                                    .frame(width: 24, height: 24)
                                    .background(SkiffTheme.card, in: Circle())
                                    .overlay { Circle().strokeBorder(SkiffTheme.line, lineWidth: 1) }
                                    .frame(width: 34, height: 34)
                            }
                            .buttonStyle(.plain)
                            .accessibilityLabel(p.text("新建项目", "New project"))
                        }
                        let projects = state.workspace.projects.filter { $0.group_id == group.id }
                        SkiffGroupedCard {
                            if projects.isEmpty {
                                EmptySectionText(p.text("暂无子项目", "No projects in this group"))
                            } else {
                                ForEach(Array(projects.enumerated()), id: \.element.id) { index, project in
                                    if index > 0 { SkiffHairlineDivider() }
                                    VStack(alignment: .leading, spacing: 8) {
                                        NavigationLink { ProjectEditor(project: project) } label: {
                                            SkiffSurfaceRow(title: project.name, subtitle: project.code, chevron: true)
                                        }
                                        .buttonStyle(.plain)
                                        if state.workspace.hasStructuredTasks(for: project) {
                                            ProjectTasksSectionView(project: project, compact: true)
                                                .padding(.horizontal, 14)
                                                .padding(.bottom, 10)
                                        } else {
                                            let tasks = project.active_tasks ?? []
                                            if !tasks.isEmpty {
                                                VStack(alignment: .leading, spacing: 6) {
                                                    ForEach(tasks.prefix(2)) { task in ProjectActiveTaskRow(task: task) }
                                                    if tasks.count > 2 {
                                                        NavigationLink { ProjectEditor(project: project) } label: {
                                                            Text(p.text("还有 \(tasks.count - 2) 项任务", "\(tasks.count - 2) more"))
                                                                .font(.system(size: 12))
                                                                .foregroundStyle(SkiffTheme.muted)
                                                        }
                                                        .buttonStyle(.plain)
                                                    }
                                                }
                                                .padding(.horizontal, 14)
                                                .padding(.bottom, 10)
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }

                    Button(role: .destructive) { confirmDelete = true } label: {
                        Text(p.text("删除项目组", "Delete group"))
                    }
                    .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: false))
                }
                .padding(16)
                .frame(maxWidth: 720)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
        .onAppear { if baseline == nil { baseline = group; relations = group.members?.filter { $0.direct != false } ?? [] } }
        .onChange(of: latest) { _, next in
            guard let next else { dismiss(); return }
            guard let baseline else { group = next; self.baseline = next; relations = next.members?.filter { $0.direct != false } ?? []; return }
            let old = baseline.members?.filter { $0.direct != false } ?? []
            let removed = Set(old.map(\.bot_id)).subtracting(relations.map(\.bot_id))
            let changed = relations.filter { relation in
                !old.contains { $0.bot_id == relation.bot_id && $0.relation_description == relation.relation_description }
            }
            var merged = next.members?.filter { $0.direct != false && !removed.contains($0.bot_id) } ?? []
            for relation in changed { merged.upsert(relation) }
            relations = merged
            if group.name == baseline.name { group.name = next.name }
            if group.description == baseline.description { group.description = next.description }
            if group.context_note == baseline.context_note { group.context_note = next.context_note }
            self.baseline = next
        }
        .sheet(isPresented: $addProject) { ProjectBootstrapEditor(groupID: group.id, onSaved: { addProject = false }) }
        .alert(p.text("删除项目组？", "Delete group?"), isPresented: $confirmDelete) {
            Button(p.text("删除", "Delete"), role: .destructive) { Task { if await state.dissolveGroup(group) { dismiss() } } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { Text(p.text("子项目恢复独立，并同步更新派派记忆；不删除项目、派派或会话。", "Projects become standalone and Pai memory is updated. Projects, Pais and conversations are kept.")) }
    }
}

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
            SkiffSheetHeader(title: p.text("添加技能", "Add skill"), leading: {
                Button(mode == .custom ? p.text("取消", "Cancel") : p.text("完成", "Done"), action: onClose)
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(SkiffTheme.accentText)
                    .accessibilityIdentifier("skiff-add-skill-done")
                    .disabled(state.busy)
            })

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
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .navigationDestination(for: String.self) { id in
            RecommendedSkillDetail(id: id)
        }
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
        if item.installed {
            HStack(spacing: 4) {
                Image(systemName: "checkmark").font(.system(size: 11, weight: .semibold))
                Text(p.text("已添加", "Added")).font(.system(size: 12.5, weight: .medium))
            }
            .foregroundStyle(SkiffTheme.muted)
            .padding(.horizontal, 10)
            .frame(height: 32)
            .linearPanel(SkiffTheme.canvas, radius: 7)
            .accessibilityElement(children: .combine)
            .accessibilityIdentifier(identifierPrefix + "-added-" + item.id)
        } else if state.installingRecommendedSkillID == item.id {
            ProgressView().controlSize(.small).accessibilityLabel(p.text("正在添加", "Adding"))
        } else {
            Button(p.text("添加", "Add")) {
                Task { await state.installRecommendedSkill(item.id) }
            }
            .buttonStyle(SkiffSecondaryButtonStyle(compact: true, fill: SkiffTheme.canvas))
            .disabled(state.busy)
            .accessibilityLabel(p.text("添加", "Add") + " " + item.name)
            .accessibilityIdentifier(identifierPrefix + "-install-" + item.id)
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
            SkiffTopBar(leading: {
                SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back")) { dismiss() }
                    .accessibilityIdentifier("skiff-nav-back")
                Text(item?.name ?? p.text("技能", "Skill"))
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
            }, trailing: {
                if let item { RecommendedSkillInstallButton(item: item, inToolbar: true) }
            })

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
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
        .task { loaded = await state.loadRecommendedSkill(id) }
    }
}

private struct SkillTagLayout: Layout {
    private let spacing: CGFloat = 6

    private func rows(width: CGFloat, subviews: Subviews) -> (size: CGSize, frames: [CGRect]) {
        var x: CGFloat = 0, y: CGFloat = 0, rowHeight: CGFloat = 0, usedWidth: CGFloat = 0
        var frames: [CGRect] = []
        for view in subviews {
            let natural = view.sizeThatFits(.unspecified)
            let size = CGSize(width: min(natural.width, width), height: natural.height)
            if x > 0 && x + size.width > width {
                x = 0; y += rowHeight + spacing; rowHeight = 0
            }
            frames.append(CGRect(origin: CGPoint(x: x, y: y), size: size))
            usedWidth = max(usedWidth, x + size.width)
            x += size.width + spacing; rowHeight = max(rowHeight, size.height)
        }
        return (CGSize(width: usedWidth, height: y + rowHeight), frames)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        rows(width: proposal.width ?? .infinity, subviews: subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let frames = rows(width: bounds.width, subviews: subviews).frames
        for (view, frame) in zip(subviews, frames) {
            view.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY),
                       anchor: .topLeading, proposal: ProposedViewSize(frame.size))
        }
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
            .overlay { Capsule().strokeBorder(tone.opacity(0.24), lineWidth: 1).allowsHitTesting(false) }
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
        Group {
            if presentation.isEditing(skill.id) {
                SkillEditor(skill: skill, content: content, onSaved: { presentation.browse() }, onCancel: { presentation.browse() })
            } else {
                VStack(spacing: 0) {
                    SkiffTopBar(showsDivider: showsBackButton, leading: {
                        if showsBackButton {
                            SkiffIconButton(symbol: "chevron.left", label: p.text("返回", "Back")) { dismiss() }
                                .accessibilityIdentifier("skiff-nav-back")
                        }
                    }, trailing: {
                        HStack(spacing: 4) {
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
                                    .font(.system(size: 15, weight: .medium))
                                    .foregroundStyle(SkiffTheme.muted)
                                    .frame(width: 34, height: 34)
                                    .contentShape(Rectangle())
                            }
                            .accessibilityLabel(p.text("更多", "More"))
                            .accessibilityIdentifier("skiff-skill-more")
                            .disabled(state.busy)
                        }
                    })
                    reader
                }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
        .skiffNavigationChrome()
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
                        SkillTagLayout {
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
            SkiffSheetHeader(title: (file.path as NSString).lastPathComponent, trailing: {
                Button(p.text("完成", "Done")) { dismiss() }
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(SkiffTheme.accentText)
                    .accessibilityIdentifier("skiff-skill-reference-done")
            })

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
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .foregroundStyle(SkiffTheme.ink)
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
            if !embedded {
                SkiffTopBar(leading: {
                    if let onCancel {
                        Button(p.text("取消", "Cancel"), action: onCancel)
                            .font(.system(size: 14))
                            .foregroundStyle(SkiffTheme.muted)
                            .disabled(state.busy)
                            .accessibilityIdentifier("skiff-skill-cancel")
                    }
                    Text(existing ? p.text("编辑技能", "Edit skill") : p.text("新建技能", "New skill"))
                        .font(.system(size: 16, weight: .semibold))
                        .foregroundStyle(SkiffTheme.ink)
                }, trailing: {
                    saveHeaderButton
                })
            }
            form
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .toolbar(.hidden, for: .navigationBar)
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
                                .buttonStyle(SkiffSecondaryButtonStyle(compact: true, fill: SkiffTheme.canvas))
                            }
                        }
                    }
                }

                if embedded {
                    SkiffPrimaryButton(title: p.text("保存技能", "Save skill"), fullWidth: true, action: performSave)
                        .disabled(state.busy || !valid)
                        .accessibilityIdentifier("skiff-skill-save")
                }
            }
            .padding(16)
            .frame(maxWidth: 720)
            .frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
    }

    private var saveHeaderButton: some View {
        Button(p.text("保存", "Save"), action: performSave)
            .font(.system(size: 14, weight: .semibold))
            .foregroundStyle((state.busy || !valid) ? SkiffTheme.weak : SkiffTheme.accentText)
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
