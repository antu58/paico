import SwiftUI
import UniformTypeIdentifiers
import WebKit
import OSLog

extension Workspace {
    @MainActor func nodesByName(_ p: Preferences) -> [Node] {
        func label(_ node: Node) -> String { node.localizedDisplayName(chinese: p.chinese) }
        return listedDevices.sorted {
            if $0.isCloud != $1.isCloud { return $0.isCloud }
            let order = label($0).compare(label($1), options: [.caseInsensitive, .numeric], locale: p.locale)
            return order == .orderedSame ? $0.id < $1.id : order == .orderedAscending
        }
    }
}

extension Node {
    @MainActor func capabilityLabels(_ p: Preferences) -> String {
        var values: [String] = []
        if supports_file_transfer == true { values.append(p.text("文件", "Files")) }
        if supports_terminal == true { values.append(p.text("终端", "Terminal")) }
        if supports_remote_desktop == true { values.append(p.text("桌面", "Desktop")) }
        if supports_agents == true || !engines.isEmpty { values.append(p.text("智能体", "Agents")) }
        return values.joined(separator: " · ")
    }
}

enum DeviceActivity { case running, standby, offline, paused }

extension Node {
    func deviceActivity(workers: [Worker]) -> DeviceActivity {
        if workPaused { return .paused }
        guard online else { return .offline }
        return workers.contains { $0.node_id == id && $0.active } ? .running : .standby
    }
}

extension EnvironmentValues {
    @Entry var compactDeviceList = false
    @Entry fileprivate var managedLogin: Binding<ManagedLogin?> = .constant(nil)
}

struct DeviceActionLabel: View {
    @Environment(\.compactDeviceList) private var compact
    let symbol: String
    let title: String

    var body: some View {
        HStack(spacing: compact ? 9 : 12) {
            Image(systemName: symbol).font(compact ? .body : .title3)
                .frame(width: compact ? 28 : 36).accessibilityHidden(true)
            Text(title).font((compact ? Font.subheadline : .body).weight(.medium))
            Spacer(minLength: 0)
            Image(systemName: "chevron.right").font(.caption.bold())
                .foregroundStyle(SkiffTheme.weak).accessibilityHidden(true)
        }
        .foregroundStyle(SkiffTheme.ink)
        .multilineTextAlignment(.leading)
        .padding(.horizontal, compact ? 10 : 14)
        .padding(.vertical, 10)
        .frame(minHeight: 44)
        .contentShape(Rectangle())
    }
}

struct NodeListRow: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let node: Node
    let compact: Bool
    let selected: Bool
    let open: () -> Void

    var body: some View {
        let running = !node.isCloud && node.deviceActivity(workers: state.workspace.workers) == .running
        let dot = node.workPaused ? SkiffTheme.weak : running ? SkiffTheme.statusRunning : node.online ? ProfileStyle.verified : SkiffTheme.weak
        let status = node.workPaused ? p.text("已暂停", "Paused") : running ? p.text("正在执行", "Running") : node.online ? p.text("待命", "Standby") : p.text("离线", "Offline")
        let size: CGFloat = compact ? 28 : 36
        return HStack(spacing: 0) {
            Button(action: open) {
                HStack(spacing: compact ? 9 : 12) {
                    Image(systemName: node.symbol)
                        .font(.system(size: compact ? 15 : 18, weight: .medium))
                        .foregroundStyle(running ? SkiffTheme.statusRunning : SkiffTheme.muted)
                        .frame(width: size, height: size)
                        .background(running ? SkiffTheme.statusRunning.opacity(0.12) : SkiffTheme.muted.opacity(0.10),
                                    in: RoundedRectangle(cornerRadius: size / 3.5))
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Text(node.localizedDisplayName(chinese: p.chinese))
                                .font(.system(size: compact ? 14 : 16, weight: compact && !selected ? .medium : .semibold))
                                .foregroundStyle(SkiffTheme.ink).lineLimit(1)
                            if !node.isCloud && node.id == state.localNodeID {
                                Text(p.text("本机", "This device"))
                                    .font(.system(size: 10, weight: .medium))
                                    .foregroundStyle(SkiffTheme.railActiveFg)
                                    .padding(.horizontal, 5).padding(.vertical, 2)
                                    .background(SkiffTheme.accent.opacity(0.10), in: RoundedRectangle(cornerRadius: 5))
                                    .fixedSize()
                            }
                        }
                        HStack(spacing: 6) {
                            Circle().fill(dot).frame(width: 7, height: 7)
                                .shadow(color: dot.opacity(running ? 0.4 : 0), radius: 3)
                            Text(status)
                        }.font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
                    }
                    Spacer(minLength: 0)
                }
                .padding(.leading, compact ? 10 : 14)
                .padding(.vertical, compact ? 9 : 14)
                .opacity(node.isCloud || node.online ? 1 : 0.62)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .hoverEffect(.highlight, isEnabled: compact)
            .accessibilityIdentifier("skiff-node-row-" + node.id)
            if !node.isCloud, state.hosts == nil || state.hosts?.baseline?.nodes[node.id]?.owned == true { NodeRowMenu(node: node).disabled(state.hosts != nil && state.hosts?.deviceDisplay?.nodes[node.id] == nil)
                .allowsHitTesting(state.hosts == nil || state.hosts?.current?.nodes[node.id] != nil).padding(.trailing, compact ? 0 : 6) }
        }
        .background(compact ? (selected ? SkiffTheme.tabletListSelection : Color.clear) : ProfileStyle.card,
                    in: RoundedRectangle(cornerRadius: compact ? 7 : 16, style: .continuous))
    }
}

private struct NodeRowMenu: View {
    @EnvironmentObject private var state: AppState
    let node: Node
    @State private var importing = false
    @State private var terminal = false
    @State private var renaming = false
    @State private var confirmDeletion = false

    var body: some View {
        NodeDetailMenu(controller: state.transfers, node: node, localID: state.localNodeID,
                       importFile: { importing = true }, openTerminal: { terminal = true },
                       openDesktop: nil, rename: { renaming = true }, confirmDeletion: { confirmDeletion = true })
            .modifier(NodeManagement(node: node, importing: $importing, renaming: $renaming, confirmDeletion: $confirmDeletion))
            .sheet(isPresented: $terminal) { NavigationStack { TerminalView(node: node) } }
    }
}

private struct MaintenanceIcon: View {
    let available: Bool

    var body: some View {
        Image(systemName: "ellipsis")
            .overlay(alignment: .topTrailing) {
                if available {
                    Circle().fill(SkiffTheme.accent).frame(width: 6, height: 6).offset(x: 4, y: -6)
                }
            }
    }
}

// A successful probe replaces the sign-in row with an agent card. The device
// page must own the sheet so that replacement cannot discard the result.
private struct ManagedLogin: Identifiable {
    let target: DeviceMaintenance
    let engine: String
    var id: UUID { target.id }
}

private struct ManagedLoginSheet: ViewModifier {
    @EnvironmentObject private var state: AppState
    @State private var login: ManagedLogin?

    func body(content: Content) -> some View {
        content.environment(\.managedLogin, $login)
        .sheet(item: $login) { request in
            let device = request.target.device(in: state)
            Group {
                if let device { TerminalView(node: device, login: request.engine) }
            }
            .skiffSheetNavigation(background: SkiffTheme.floatingBg)
            .interactiveDismissDisabled()
            .presentationDetents([.height(300), .large])
            .presentationDragIndicator(.visible)
            .onChange(of: device, initial: true) { _, current in
                guard login?.id == request.id else { return }
                guard let current, current.owned == true else { login = nil; return }
                if current.probe(request.engine)?.ready == true {
                    login = nil
                    let name = AgentProbe.label(request.engine)
                    state.showLocalToast(zh: "\(name) 登录成功", en: "Signed in to \(name)", resourceType: "node", resourceID: current.id)
                } else if current.online && !current.canTerminal { login = nil }
            }
        }
    }
}

private struct ManagedCLIRow: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let node: Node
    let probe: AgentProbe
    var onEdit: (() -> Void)?
    var onReset: (() -> Void)?
    @Environment(\.managedLogin) private var login
    @State private var confirm = false
    private var name: String { AgentProbe.label(probe.engine) }
    private var agent: NodeAgent? { node.externalAgent(probe.engine) }
    private var selected: Bool { state.usesLegacyWorkerDefault(node.id) && node.default_worker_engine == probe.engine }

    private var updateAvailable: Bool {
        node.online && !node.updating && node.node_update?.compatibility != "update_required" &&
            probe.updatable && probe.latest_version?.isEmpty == false && probe.latest_version != probe.version
    }

    private var status: String? {
        if let op = probe.progress, probe.running {
            if op.action == "logout" { return p.text("正在退出", "Signing out") }
            if op.action == "uninstall" { return p.text("卸载中", "Uninstalling") }
            let title = op.action == "update" ? p.text("更新中", "Updating") : p.text("正在启用", "Enabling")
            if let total = op.total, total > 0 { return title + " \((op.bytes ?? 0) * 100 / total)%" }
            return title + (op.bytes.map { " \($0 / 1048576) MB" } ?? "…")
        }
        switch probe.progress?.error ?? probe.reason {
        case "checking": return p.text("检查中…", "Checking…")
        case "network": return p.text("下载失败，请检查网络", "Download failed. Check your connection.")
        case "integrity": return p.text("文件校验失败", "File verification failed")
        case "unsupported": return p.text("不支持此系统", "Unsupported platform")
        case "auth_check": return p.text("登录检查失败", "Sign-in check failed")
        case "busy": return p.text("正在使用", "In use")
        case "storage": return p.text("请检查磁盘空间和权限", "Check disk space and permissions")
        case .some: return p.text("工具自检失败", "Self-test failed")
        case nil: break
        }
        if probe.status == "update_required" { return p.text("需更新", "Update required") }
        if probe.ready { return nil }
        return probe.found ? p.text("需登录", "Sign-in required") : p.text("未启用", "Not enabled")
    }

    private func act(_ action: String) {
        Task { _ = await state.manageCLI(nodeID: node.id, engine: probe.engine, action: action) }
    }

    var body: some View {
        HStack(spacing: 6) {
            ServiceMark.agentIcon(probe.engine)
            VStack(alignment: .leading, spacing: 4) {
                Text(name).font(.system(size: 14, weight: .semibold))
                if let status { Text(status).font(.caption).foregroundStyle(SkiffTheme.muted) }
                if probe.ready && !probe.running, let agent, agent.enabled {
                    let detail = [agent.model, agent.thinking.map(p.thinking), selected ? p.text("默认执行", "Default") : nil]
                        .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }.joined(separator: " · ")
                    if !detail.isEmpty { Text(detail).font(.caption).foregroundStyle(SkiffTheme.muted) }
                }
            }
            Spacer(minLength: 0)
            switch probe.primaryAction {
            case "cancel": Button(p.text("取消", "Cancel")) { act("cancel") }
            case "login": Button(p.text("登录", "Sign in")) {
                if let target = DeviceMaintenance(state, node) { login.wrappedValue = ManagedLogin(target: target, engine: probe.engine) }
            }.disabled(!node.canTerminal)
                .accessibilityIdentifier("agent-login-" + probe.engine)
            case "install" where !probe.found: Button(p.text("启用", "Enable")) { act("install") }
            default: EmptyView()
            }
            if probe.found && !probe.running {
                Menu {
                    if let version = probe.version, !version.isEmpty { Text(name + " · " + version) }
                    if probe.primaryAction == "toggle" {
                        let enabled = agent?.enabled == true
                        Button(enabled ? p.text("禁用", "Disable") : p.text("启用", "Enable")) {
                            Task { _ = await state.setAgentEnabled(nodeID: node.id, engine: probe.engine, enabled: !enabled) }
                        }
                        .disabled(!node.canSetExternalAgent(probe.engine, enabled: !enabled))
                    }
                    if probe.primaryAction == "install" {
                        Button(p.text("重装", "Reinstall")) { act("install") }
                    }
                    if probe.updatable {
                        Button { act("update") } label: {
                            Text(p.text("更新 \(name)", "Update \(name)"))
                            if node.node_update?.compatibility == "update_required" {
                                Text(p.text("请先更新客户端", "Update the client first"))
                            } else if let version = probe.latest_version, !version.isEmpty {
                                Text(p.text("可更新至 \(version)", "Available version: \(version)"))
                            }
                        }.disabled(!updateAvailable)
                    }
                    if probe.ready, let agent {
                        if let onEdit { Button(p.text("模型设置", "Model"), action: onEdit) }
                        if let onReset { Button(p.text("查看重置卡", "View reset cards"), action: onReset).disabled(!node.canReadCards(agent)) }
                        if state.usesLegacyWorkerDefault(node.id), agent.enabled || selected {
                            Button(selected ? p.text("取消默认", "Clear default") : p.text("设为默认", "Set as default")) {
                                Task { _ = await state.setDefaultWorker(nodeID: node.id, engine: selected ? nil : probe.engine) }
                            }
                        }
                    } else if selected {
                        Button(p.text("取消默认", "Clear default")) { Task { _ = await state.setDefaultWorker(nodeID: node.id, engine: nil) } }
                    }
                    Divider()
                    if probe.ready { Button(p.text("退出登录", "Sign out")) { act("logout") } }
                    Button(p.text("卸载", "Uninstall"), role: .destructive) { confirm = true }
                } label: { MaintenanceIcon(available: updateAvailable).frame(width: 44, height: 44).contentShape(Rectangle()) }
                .accessibilityLabel(updateAvailable ? p.text("更多，有可用更新", "More, update available") : p.text("更多", "More"))
                .accessibilityIdentifier("skiff-managed-menu-" + probe.engine)
            }
        }
        .font(.subheadline)
        .frame(minHeight: 44)
        .disabled(!node.online || state.busy)
        .alert(p.text("卸载 \(name)？", "Uninstall \(name)?"), isPresented: $confirm) {
            Button(p.text("取消", "Cancel"), role: .cancel) {}
            Button(p.text("卸载", "Uninstall"), role: .destructive) { act("uninstall") }
        } message: { Text(p.text("只移除托管程序，保留登录信息。", "Only the managed program will be removed. Your sign-in data will be kept.")) }
    }
}

struct NodeAgentRow: View {
    @EnvironmentObject private var p: Preferences
    let agent: NodeAgent
    var online = true
    var selectedDefault = false
    var onEdit: (() -> Void)? = nil
    var onSelectDefault: (() -> Void)? = nil
    var onDelete: (() -> Void)? = nil
    var onResetCards: (() -> Void)? = nil
    var resetCardsDisabled = false
    var version: String?
    var managed: (Node, AgentProbe)? = nil

    var body: some View {
        let info = [agent.model ?? "", p.thinking(agent.thinking ?? "")].map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }.joined(separator: " · ")
        let windows = online ? agent.remainingQuotaWindows() : []
        VStack(alignment: .leading, spacing: 6) {
            if let (node, probe) = managed {
                ManagedCLIRow(node: node, probe: probe, onEdit: onEdit, onReset: onResetCards)
            } else {
            HStack(spacing: 6) {
                ServiceMark.agentIcon(agent.engine)
                Text(agent.name.isEmpty ? AgentProbe.label(agent.engine) : agent.name)
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .layoutPriority(1)
                    .accessibilityIdentifier("skiff-agent-name-" + agent.id)
                if !info.isEmpty {
                    Text(info)
                        .font(.system(size: 12))
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .layoutPriority(1)
                        .accessibilityIdentifier("skiff-agent-model-" + agent.id)
                }
                if selectedDefault {
                    badge(p.text("默认执行", "Default"), color: SkiffTheme.accentText)
                        .accessibilityIdentifier("skiff-agent-default-" + agent.id)
                }
                if !agent.enabled {
                    badge(p.text("已关闭", "Off"))
                } else if agent.auth_status == "unauthenticated" {
                    badge(p.text("未登录", "Not signed in"))
                } else if !agent.ready {
                    badge(p.text("未就绪", "Not ready"))
                }
                Spacer(minLength: 0)
                if let onEdit {
                    Menu {
                        if let version, !version.isEmpty { Text(AgentProbe.label(agent.engine) + " · " + version) }
                        Button(p.text("模型设置", "Model"), action: onEdit)
                        if let onResetCards {
                            Button(p.text("查看重置卡", "View reset cards"), action: onResetCards).disabled(resetCardsDisabled)
                        }
                        if let onSelectDefault { Button(p.text("设为默认", "Set as default"), action: onSelectDefault) }
                        if let onDelete {
                            Divider()
                            Button(p.text("删除", "Delete"), role: .destructive, action: onDelete)
                        }
                    } label: {
                        Image(systemName: "ellipsis")
                            .font(.system(size: 14))
                            .foregroundStyle(SkiffTheme.muted)
                            .frame(width: 44, height: 44, alignment: .trailing)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .fixedSize()
                    .layoutPriority(3)
                    .accessibilityLabel(p.text("更多", "More"))
                    .accessibilityIdentifier("skiff-agent-menu-" + agent.id)
                }
            }
            }
            QuotaLines(id: agent.id, windows: windows, sharedQuota: agent.quota?.scope == "shared")
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .padding(.bottom, windows.isEmpty ? 0 : 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .linearPanel(SkiffTheme.card, radius: 12)
    }

    private func badge(_ title: String, color: Color = SkiffTheme.muted) -> some View {
        Text(title)
            .font(.system(size: 11, weight: .medium))
            .foregroundStyle(color)
            .lineLimit(1)
            .padding(.horizontal, 6)
            .padding(.vertical, 2)
            .background(color.opacity(0.11), in: RoundedRectangle(cornerRadius: 4, style: .continuous))
            .fixedSize(horizontal: true, vertical: false)
            .layoutPriority(2)
    }
}

struct QuotaLines: View {
    @EnvironmentObject private var p: Preferences
    let id: String
    let windows: [RemainingQuotaWindow]
    let sharedQuota: Bool

    var body: some View {
        let groups = RemainingQuotaGroup.grouped(windows)
        if !groups.isEmpty {
            VStack(alignment: .leading, spacing: 11) {
                if sharedQuota {
                    Text(p.text("共享额度", "Shared quota"))
                        .font(.caption2)
                        .foregroundStyle(SkiffTheme.muted)
                        .accessibilityIdentifier("skiff-agent-shared-quota-" + id)
                }
                ForEach(Array(groups.enumerated()), id: \.offset) { groupIndex, group in
                    VStack(alignment: .leading, spacing: 5) {
                        if let title = group.title {
                            Text(title)
                                .font(.caption.weight(.medium))
                                .foregroundStyle(SkiffTheme.muted)
                                .fixedSize(horizontal: false, vertical: true)
                                .accessibilityIdentifier("skiff-agent-quota-group-\(id)-\(groupIndex)")
                        }
                        ForEach(Array(group.windows.enumerated()), id: \.offset) { index, window in
                            let offset = groups.prefix(groupIndex).reduce(0) { $0 + $1.windows.count } + index
                            NodeQuotaRow(window: window, groups: groups, sharedQuota: sharedQuota,
                                         identifier: "skiff-agent-quota-\(id)-\(offset)")
                        }
                    }
                }
            }
            .padding(.top, 2)
        }
    }
}

private struct NodeQuotaRow: View {
    @EnvironmentObject private var p: Preferences
    @ScaledMetric(relativeTo: .caption) private var labelWidth: CGFloat = 28
    @ScaledMetric(relativeTo: .caption) private var percentageWidth: CGFloat = 42
    @ScaledMetric(relativeTo: .caption) private var rowHeight: CGFloat = 16
    @State private var showingDetails = false
    let window: RemainingQuotaWindow
    let groups: [RemainingQuotaGroup]
    let sharedQuota: Bool
    let identifier: String

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            ViewThatFits(in: .horizontal) {
                Text(window.label).lineLimit(1).fixedSize(horizontal: true, vertical: false)
                Text(window.label).lineLimit(1).truncationMode(.tail)
            }
            .font(.caption)
            .monospacedDigit()
            .foregroundStyle(SkiffTheme.muted)
            .frame(width: labelWidth, height: rowHeight, alignment: .leading)

            VStack(alignment: .leading, spacing: 2) {
                GeometryReader { geometry in
                    ZStack(alignment: .leading) {
                        Capsule().fill(SkiffTheme.line)
                        Capsule().fill(window.warning ? SkiffTheme.amber : SkiffTheme.success)
                            .frame(width: geometry.size.width * window.remaining / 100)
                    }
                }
                .frame(height: 5)
                .frame(height: rowHeight)
                .accessibilityHidden(true)
                if let reset = window.resetText(chinese: p.chinese) {
                    Text(reset)
                        .font(.caption2)
                        .foregroundStyle(SkiffTheme.muted)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            Text(window.percentage)
                .font(.caption.weight(.medium))
                .monospacedDigit()
                .foregroundStyle(window.warning ? SkiffTheme.amber : SkiffTheme.ink)
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
                .frame(width: percentageWidth, height: rowHeight, alignment: .trailing)
                .accessibilityLabel(p.text("剩余 " + window.percentage, window.percentage + " left"))
                .accessibilityIdentifier(identifier + "-percentage")
        }
        .contentShape(Rectangle())
        .onLongPressGesture { showingDetails = true }
        .accessibilityAction(named: Text(p.text("用量详情", "Usage details"))) { showingDetails = true }
        .popover(isPresented: $showingDetails, arrowEdge: .bottom) {
            VStack(alignment: .leading, spacing: 12) {
                if sharedQuota {
                    Text(p.text("共享额度", "Shared quota"))
                        .font(.system(size: 12, weight: .semibold))
                        .foregroundStyle(SkiffTheme.muted)
                        .accessibilityIdentifier("skiff-agent-quota-popover-shared")
                }
                ForEach(Array(groups.enumerated()), id: \.offset) { index, group in
                    VStack(alignment: .leading, spacing: 5) {
                        if let title = group.title {
                            Text(title)
                                .font(.system(size: 12, weight: .semibold))
                                .foregroundStyle(SkiffTheme.muted)
                                .accessibilityIdentifier("skiff-agent-quota-popover-group-\(index)")
                        }
                        ForEach(Array(group.descriptions(chinese: p.chinese).enumerated()), id: \.offset) { row, description in
                            Text(description)
                                .font(.system(size: 13.5))
                                .foregroundStyle(SkiffTheme.ink)
                                .fixedSize(horizontal: false, vertical: true)
                                .accessibilityIdentifier("skiff-agent-quota-popover-\(index)-\(row)")
                        }
                    }
                }
            }
            .padding(16)
            .frame(idealWidth: 256, maxWidth: 290, alignment: .leading)
            .background(SkiffTheme.floatingBg)
            .presentationCompactAdaptation(.popover)
        }
    }
}

struct DeviceAddIcon: View {
    var body: some View {
        Image(systemName: "plus")
            .font(.system(size: 16, weight: .medium))
            .foregroundStyle(SkiffTheme.accentText)
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
    }
}

struct DeviceHelpHeading: View {
    @EnvironmentObject private var p: Preferences
    @State private var open = false
    let title: String
    let label: String
    let question: String
    let message: String
    var identifier: String?

    var body: some View {
        HStack(spacing: 0) {
            Text(title)
                .font(.footnote.weight(.semibold))
                .foregroundStyle(SkiffTheme.muted)
                .accessibilityAddTraits(.isHeader)
                .accessibilityIdentifier(identifier ?? title)
            Button { open = true } label: {
                Image(systemName: "questionmark.circle")
                    .font(.body)
                    .foregroundStyle(SkiffTheme.muted)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(label)
            .alert(question, isPresented: $open) {
                Button(p.text("关闭", "Close"), role: .cancel) {}
            } message: {
                Text(message)
            }
        }
    }
}

private struct DeviceHardwareMetrics: View {
    let load: NodeHardware

    var body: some View {
        VStack(alignment: .leading, spacing: 9) {
            if let cpu = load.cpu, let memory = load.memory {
                ViewThatFits(in: .horizontal) {
                    HStack(alignment: .firstTextBaseline, spacing: 0) {
                        metric(cpu)
                        Spacer(minLength: 12)
                        metric(memory)
                    }
                    VStack(alignment: .leading, spacing: 9) {
                        metric(cpu)
                        metric(memory).frame(maxWidth: .infinity, alignment: .trailing)
                    }
                }
            } else if let cpu = load.cpu {
                metric(cpu)
            } else if let memory = load.memory {
                metric(memory).frame(maxWidth: .infinity, alignment: .trailing)
            }
            if let gpu = load.gpu { metric(gpu) }
        }
        .font(.footnote)
        .monospacedDigit()
    }

    private func metric(_ part: HardwarePart) -> some View {
        Text(part.text)
            .foregroundStyle(part.high ? SkiffTheme.amber : SkiffTheme.ink)
            .accessibilityLabel(part.text + (part.detail.map { " (\($0))" } ?? ""))
    }
}

struct NodeDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var node: Node
    var showsBackButton = true
    @State private var terminal = false
    @State private var desktop = false
    @State private var editingAgent: NodeAgent?
    @State private var maintenance: DeviceMaintenance?
    @State private var managingAgents = false
    @State private var deletingAgent: NodeAgent?
    @State private var confirmDeletion = false
    @State private var renaming = false
    @State private var importing = false
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        if let node = state.deviceWorkspace.nodes.first(where: { $0.id == self.node.id && $0.visible }) {
            detail(node)
        } else {
            VStack(spacing: 0) {
                SkiffEmptyState(title: p.text("该设备已离线", "Device unavailable"), symbol: "desktopcomputer")
            }
            .navigationTitle(Area.nodes.label(p))
            .navigationBarTitleDisplayMode(.inline)
            .background(SkiffTheme.canvas.ignoresSafeArea())
        }
    }

    private func detail(_ node: Node) -> some View {
        let host = state.hosts?.baseline?.nodes[node.id]
        let preview = state.preview
        let interactive = preview || state.hosts?.current?.nodes[node.id] != nil
        let unavailable = !preview && state.hosts?.deviceDisplay?.nodes[node.id] == nil
        return VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    // Device information section
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("设备信息", "Device information"))
                        SkiffGroupedCard {
                            VStack(alignment: .leading, spacing: 10) {
                                HStack(spacing: 8) {
                                    Circle()
                                        .fill(node.online ? SkiffTheme.success : SkiffTheme.weak)
                                        .frame(width: 7, height: 7)
                                    Text(node.online ? p.text("设备在线", "Device online") : p.text("设备离线", "Device offline"))
                                        .font(.system(size: 14, weight: .medium))
                                        .foregroundStyle(node.online ? SkiffTheme.ink : SkiffTheme.muted)
                                    Spacer(minLength: 8)
                                    if let version = node.osVersion?.trimmingCharacters(in: .whitespacesAndNewlines), !version.isEmpty {
                                        Text(version)
                                            .font(.system(size: 13))
                                            .foregroundStyle(SkiffTheme.muted)
                                            .lineLimit(1)
                                            .truncationMode(.tail)
                                            .accessibilityIdentifier("skiff-node-os-version")
                                    }
                                }
                                if node.canSetDeviceWork, preview || host?.owned == true {
                                    Toggle(isOn: Binding(get: { !node.workPaused }, set: { enabled in
                                        Task { await state.setDeviceWork(node, enabled: enabled) }
                                    })) {
                                        Text(node.workPaused ? p.text("接单已暂停", "Work paused") : p.text("允许接单", "Accept work"))
                                            .font(.system(size: 15, weight: .medium))
                                    }
                                    .tint(SkiffTheme.accent)
                                    .disabled(!interactive || state.busy)
                                    .accessibilityIdentifier("device-accept-work")
                                }
                                if let status = node.updateNotice(p) {
                                    Text(status)
                                        .font(.footnote)
                                        .foregroundStyle(node.updating ? SkiffTheme.muted : SkiffTheme.amber)
                                        .accessibilityIdentifier("node-update-notice")
                                }
                                if let load = node.hardwareLoad(chinese: p.chinese) {
                                    DeviceHardwareMetrics(load: load)
                                }
                            }
                            .padding(14)
                            if node.hasDistinctAlias {
                                SkiffHairlineDivider()
                                SkiffLabeledValueRow(label: p.text("原名称", "Original name"), value: node.name)
                                    .accessibilityIdentifier("skiff-node-original-name")
                            }
                            NodeTransferStatus(controller: state.transfers, nodeID: node.id, localID: state.localNodeID)
                        }
                    }

                    if node.owned == true, !node.isCloud, !node.isBrowser,
                       node.device_type == "desktop" || node.device_type == "server" {
                        DeviceStorage(node: node)
                    }

                    if !node.workPaused, let host, host.host_attached, host.owned == true, !node.isCloud,
                       host.hasModelSettings || host.effective_chat_model != nil || host.effective_worker_model != nil || (host.device_type == "desktop" && state.registrationContext(host) != nil) {
                        DeviceModelDefaults(host: host)
                    }

                    if let host, host.device_type == "cloud" {
                        if let detail = state.hostExtensions.view(.nodeDetail, nodeID: node.id) {
                            detail
                        } else if let agents = host.agents?.filter(\.enabled), !agents.isEmpty {
                            VStack(alignment: .leading, spacing: 10) {
                                SkiffSectionHeader(p.text("智能体", "Agents"))
                                ForEach(agents, id: \.id) { agent in
                                    Label(agent.name, systemImage: "sparkles")
                                }
                            }
                        }
                    }

                    if !node.workPaused, !node.isCloud, node.supportsAgents,
                       preview || (host?.online == true && host?.capabilities?.configure_agents == true) {
                        VStack(alignment: .leading, spacing: 10) {
                            HStack(spacing: 0) {
                                DeviceHelpHeading(title: p.text("智能体", "Agents"),
                                    label: p.text("智能体使用说明", "About agents"),
                                    question: p.text("智能体有什么用？", "What do agents do?"),
                                    message: p.text("智能体按当前系统账号权限直接操作文件。停止任务不会撤销修改。",
                                                    "Agents edit files with this account’s permissions. Stopping a task won’t undo changes."))
                                Spacer(minLength: 8)
                                if node.canManageExternalAgents {
                                    Button { managingAgents = true } label: {
                                        DeviceAddIcon()
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(p.text("管理智能体", "Manage agents"))
                                    .accessibilityIdentifier("skiff-manage-agents")
                                }
                            }
                            .padding(.horizontal, 2)

                            if node.visibleAgents.isEmpty && node.detailCLIs.isEmpty {
                                let noCLI = node.canManageExternalAgents && node.registeredAgents.isEmpty &&
                                    AgentProbe.supportedEngines.allSatisfy { node.availability($0) == .notInstalled }
                                SkiffCard {
                                    VStack(spacing: 5) {
                                        Text(noCLI ? p.text("未检测到智能体", "No agents detected") : p.text("暂无智能体", "No agents"))
                                            .font(.system(size: 14, weight: .medium))
                                        if node.canManageExternalAgents {
                                            Text(p.text("点按右上角 + 添加智能体", "Tap + at the top right to add an agent"))
                                                .font(.system(size: 12))
                                                .foregroundStyle(SkiffTheme.muted)
                                        }
                                    }
                                    .multilineTextAlignment(.center)
                                    .frame(maxWidth: .infinity, minHeight: 72)
                                    .accessibilityElement(children: .combine)
                                    .accessibilityIdentifier("skiff-device-agents-empty")
                                }
                            }
                            VStack(spacing: 10) {
                                ForEach(node.detailCLIs, id: \.engine) { probe in
                                    if let agent = node.externalAgent(probe.engine), probe.ready {
                                        NodeAgentRow(agent: effectiveAgent(agent, node: node), online: node.online,
                                                     onEdit: { editingAgent = agent },
                                                     onResetCards: probe.engine == "codex" ? { maintenance = DeviceMaintenance(state, node, agent) } : nil,
                                                     managed: (node, probe))
                                    } else {
                                        ManagedCLIRow(node: node, probe: probe)
                                            .padding(.horizontal, 14).padding(.vertical, 8)
                                            .linearPanel(SkiffTheme.card, radius: 12)
                                    }
                                }
                                ForEach(node.visibleAgents.filter { node.probe($0.engine)?.managed != true }) { agent in
                                    let selected = state.usesLegacyWorkerDefault(node.id) && node.default_worker_engine == agent.engine
                                    NodeAgentRow(agent: effectiveAgent(agent, node: node), online: node.online,
                                                 selectedDefault: selected && node.visibleAgents.count > 1,
                                                 onEdit: { editingAgent = agent },
                                                 onSelectDefault: state.usesLegacyWorkerDefault(node.id) && node.visibleAgents.count > 1 && !selected && agent.enabled ? {
                                                     Task { _ = await state.setDefaultWorker(nodeID: node.id, engine: agent.engine) }
                                                 } : nil,
                                                 onDelete: (node.isCloud || node.owned == false) ? nil : { deletingAgent = agent },
                                                 onResetCards: agent.engine == "codex" ? { maintenance = DeviceMaintenance(state, node, agent) } : nil,
                                                 resetCardsDisabled: !node.canReadCards(agent),
                                                 version: node.probe(agent.engine)?.version)
                                }
                            }
                        }
                    }

                    if !node.workPaused, node.showsDeviceTools, preview || (!node.isCloud && host?.owned == true && node.tools != nil), let account = state.workspace.account {
                        DeviceToolsSection(controller: state.deviceTools, node: node)
                            .id([account.user_id, account.subject, node.id, node.created_at ?? ""])
                    }

                    if !node.workPaused, !node.isBrowser, ["desktop", "server"].contains(node.type) {
                        DeviceSecretsSection(node: node)
                    }
                }
                .padding(16)
                .frame(maxWidth: 760, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
        }
        .disabled(unavailable)
        .allowsHitTesting(interactive)
        .navigationTitle(node.localizedDisplayName(chinese: p.chinese))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if !node.isCloud && !node.isBrowser, preview || host?.owned == true {
                    NodeDetailMenu(controller: state.transfers, node: node, localID: state.localNodeID,
                                   importFile: { importing = true }, openTerminal: { terminal = true },
                                   openDesktop: { desktop = true }, openUpdate: { maintenance = DeviceMaintenance(state, node) },
                                   rename: { renaming = true }, confirmDeletion: { confirmDeletion = true })
                        .disabled(unavailable)
                        .allowsHitTesting(interactive)
                }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .modifier(NodeManagement(node: node, importing: $importing, renaming: $renaming, confirmDeletion: $confirmDeletion, deleted: { dismiss() }))
        .navigationDestination(isPresented: $terminal) { TerminalView(node: node) }
        .modifier(ManagedLoginSheet())
        .sheet(item: $editingAgent) { agent in NodeAgentEditor(nodeID: node.id, agent: agent) }
        .sheet(item: $maintenance) { target in
            Group {
                if let agentID = target.agentID {
                    CodexResetCardsView(target: target, agentID: agentID)
                } else {
                    ClientUpdateView(target: target)
                }
            }
            .presentationDetents([.height(target.agentID == nil ? 450 : 580), .large])
            .onChange(of: target.device(in: state) == nil, initial: true) { _, missing in
                if missing { maintenance = nil }
            }
        }
        .sheet(isPresented: $managingAgents) { ManageAgentsView(nodeID: node.id).presentationDetents([.large]) }
        .navigationDestination(isPresented: $desktop) { RemoteDesktopView(node: node) }
        .confirmationDialog(p.text("删除智能体？", "Delete agent?"), isPresented: Binding(get: { deletingAgent != nil }, set: { if !$0 { deletingAgent = nil } }), titleVisibility: .visible) {
            if let agent = deletingAgent {
                Button(p.text("删除", "Delete"), role: .destructive) { Task { _ = await state.deleteAgent(nodeID: node.id, agent: agent) } }
            }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        }
    }

    private func effectiveAgent(_ agent: NodeAgent, node: Node) -> NodeAgent {
        let catalog = node.probe(agent.engine)?.catalog
        var result = catalog?.resolve(agent) ?? agent
        if let probe = node.agent_probes?.first(where: { $0.engine == agent.engine }), !probe.runnable {
            result.ready = false
        }
        return result
    }
}

// Bind an open sheet to the original login and device registration.
struct DeviceMaintenance: Identifiable {
    let id = UUID()
    let nodeID: String
    let created: String?
    let user: String
    let subject: String
    let agentID: String?
    let authStatus: String?

    @MainActor init?(_ state: AppState, _ node: Node, _ agent: NodeAgent? = nil) {
        guard let account = state.workspace.account else { return nil }
        nodeID = node.id
        created = node.created_at
        user = account.user_id
        subject = account.subject
        agentID = agent?.id
        authStatus = agent?.auth_status
    }

    @MainActor func device(in state: AppState) -> Node? {
        let workspace = state.deviceWorkspace
        guard state.signedIn, workspace.account?.user_id == user, workspace.account?.subject == subject,
              let node = workspace.nodes.first(where: { $0.id == nodeID && $0.created_at == created }) else { return nil }
        if let agentID, !node.registeredAgents.contains(where: { $0.id == agentID && $0.engine == "codex" && $0.auth_status == authStatus }) { return nil }
        return node
    }
}

private extension Node {
    @MainActor func updateNotice(_ p: Preferences) -> String? {
        guard online else { return nil }
        switch updateStage {
        case "checking": return p.text("正在检查更新…", "Checking for updates…")
        case "downloading": return p.text("正在下载更新…", "Downloading update…")
        case "verifying": return p.text("正在校验更新…", "Verifying update…")
        case "draining": return p.text("等待任务和传输结束", "Waiting for tasks and transfers to finish")
        case "installing": return p.text("正在安装更新…", "Installing update…")
        case "rolled_back": return p.text("更新未完成，已恢复原版本。", "Update unsuccessful. Previous version restored.")
        case "failed": return p.text("更新失败，请重新检查。", "Update failed. Check again.")
        default: break
        }
        return updateStage == nil && node_update?.compatibility == "update_required" ? p.text("版本过低，需更新", "Update required") : nil
    }
}

private struct ClientUpdateView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let target: DeviceMaintenance

    var body: some View {
        ScrollView {
            if let node = target.device(in: state) {
                VStack(alignment: .leading, spacing: 16) {
                    SkiffGroupedCard {
                        HStack(spacing: 12) {
                            Image(systemName: node.symbol).font(.title2)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(node.displayName).font(.headline)
                                Text(node.type == "desktop" ? p.text("派派协作桌面端", "PaiCo desktop") : p.text("派派协作服务端", "PaiCo server"))
                                    .font(.footnote).foregroundStyle(SkiffTheme.muted)
                            }
                            Spacer()
                            if let version = node.node_update?.client_version, !version.isEmpty {
                                Text(version).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                            }
                        }.padding(16)
                    }
                    if let status = status(node) {
                        HStack {
                            if node.online && node.updating { ProgressView().controlSize(.small) }
                            Text(status)
                        }.font(.subheadline)
                    }
                }.padding(16)
            }
        }
        .safeAreaInset(edge: .bottom) {
            if let node = target.device(in: state), node.supportsClientUpdate {
                SkiffPrimaryButton(title: p.text("检查并更新", "Check and update"), fullWidth: true) {
                    Task {
                        guard let current = target.device(in: state) else { return }
                        await state.checkClientUpdate(current)
                    }
                }
                .disabled(state.busy || !node.canUpdateClient)
                .padding(16).background(SkiffTheme.canvas)
            }
        }
        .navigationTitle(p.text("客户端更新", "Client update"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar { ToolbarItem(placement: .topBarTrailing) { SkiffSheetButton(.close) { dismiss() } } }
        .skiffSheetNavigation()
    }

    private func status(_ node: Node) -> String? {
        guard node.online else { return p.text("设备已离线，请连接后重试。", "Device offline. Reconnect and try again.") }
        guard node.owned == true else { return p.text("仅设备主人可更新。", "Only the device owner can update this app.") }
        guard node.supportsClientUpdate else { return p.text("不支持远程更新，请在设备上手动更新。", "Remote updates are unavailable. Update the app on the device.") }
        if node.updateStage == "current" { return p.text("已是最新版本", "Up to date") }
        if node.updateStage == "updated" { return p.text("客户端已更新", "Client updated") }
        if let message = node.updateNotice(p) { return message }
        if node.managedCLIs.contains(where: \.running) { return p.text("请等待智能体维护结束。", "Wait for agent maintenance to finish.") }
        return node.clientUpdateAvailable ? p.text("有可用更新", "Update available") : nil
    }
}

private struct CodexResetCardsView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let target: DeviceMaintenance
    let agentID: String
    @State private var data: CodexResetCredits?
    @State private var selected: String?
    @State private var confirming = false
    @State private var submitting = false
    @State private var issue: String?
    @State private var notice: CodexResetOutcome?
    @State private var attempts: [String: String] = [:]
    @State private var revision = 0

    private var ready: Bool {
        target.device(in: state) != nil && (try? state.resetCardAgent(nodeID: target.nodeID, agentID: agentID)) != nil
    }

    var body: some View {
        let expirations = data?.credits?.compactMap { $0.expires_at.map { Date(timeIntervalSince1970: TimeInterval($0)) } } ?? []
        TimelineView(.explicit([Date.distantPast] + expirations.sorted())) { _ in
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if let node = target.device(in: state) {
                        summary(node)
                    }
                    if let issue {
                        Text(issue).foregroundStyle(SkiffTheme.danger)
                    } else if !ready {
                        Text(p.text("请检查电脑连接和 Codex 登录状态。", "Check the computer connection and Codex sign-in."))
                    } else if let notice {
                        Text(notice.message(p))
                    } else if let data {
                        Text(data.available_count == 0 ? CodexResetOutcome.noCredit.message(p) :
                             p.text("仅查看不扣卡，确认使用后才会重置额度。", "Viewing cards is free. Your quota resets only after you confirm."))
                    } else { ProgressView().frame(maxWidth: .infinity) }
                }
                .font(.footnote).foregroundStyle(SkiffTheme.muted).padding(16)
            }
            .safeAreaInset(edge: .bottom) {
                Group {
                    if let data {
                        SkiffPrimaryButton(title: submitting ? p.text("正在使用…", "Using card…") : p.text("使用重置卡", "Use reset card"),
                                           busy: submitting, fullWidth: true) { confirming = true }
                            .disabled(!ready || submitting || !data.canUse(selected))
                    }
                }.padding(16).background(SkiffTheme.canvas)
            }
        }
        .navigationTitle(p.text("Codex 重置卡", "Codex reset cards"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) { SkiffSheetButton(.close) { dismiss() }.disabled(submitting) }
        }
        .alert(p.text("使用 1 张重置卡？", "Use 1 reset card?"), isPresented: $confirming) {
            Button(p.text("取消", "Cancel"), role: .cancel) {}
            Button(p.text("确认使用", "Confirm"), action: redeem)
        } message: {
            if let node = target.device(in: state) {
                Text(p.text("将重置 \(node.displayName) 上当前登录账号的 Codex 额度。",
                            "This resets the Codex quota for the account currently signed in on \(node.displayName).") + confirmationDate)
            }
        }
        .skiffSheetNavigation()
        .interactiveDismissDisabled(submitting)
        .onChange(of: ready) { _, online in
            if !online {
                confirming = false
                data = nil
                issue = nil
            }
        }
        .recoveringRead(id: [revision, ready ? 1 : 0]) {
            guard ready, !submitting, !confirming else { return true }
            let value = try await state.resetCredits(nodeID: target.nodeID, agentID: agentID)
            guard !Task.isCancelled, ready, !submitting, !confirming else { return true }
            issue = nil
            show(value)
            return true
        }
    }

    private func summary(_ node: Node) -> some View {
        SkiffGroupedCard {
            VStack(spacing: 14) {
                HStack(spacing: 12) {
                    Image(systemName: "ticket").font(.title2).foregroundStyle(SkiffTheme.accentText)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(p.text("可用重置卡", "Available reset cards")).font(.headline).foregroundStyle(SkiffTheme.ink)
                        Text(node.displayName + p.text(" · 当前 Codex 账号", " · Current Codex account"))
                    }
                    Spacer()
                    Text(data.map { p.text("\($0.available_count) 张", "\($0.available_count)") } ?? "—")
                        .font(.title3.bold()).foregroundStyle(SkiffTheme.ink).accessibilityIdentifier("reset-card-count")
                }
                if let quota = data?.quota ?? node.externalAgent("codex")?.quota {
                    QuotaLines(id: "reset", windows: quota.remainingWindows(now: .now), sharedQuota: quota.scope == "shared")
                }
            }.padding(16)
            ForEach(Array((data?.credits ?? []).enumerated()), id: \.offset) { index, card in
                SkiffHairlineDivider()
                Button {
                    selected = card.id
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: selected == card.id && card.available ? "checkmark.circle.fill" : "circle")
                            .foregroundStyle(selected == card.id && card.available ? SkiffTheme.accentText : SkiffTheme.muted)
                        Text(card.title.flatMap { $0.isEmpty ? nil : $0 } ?? p.text("额度重置卡", "Quota reset card"))
                            .font(.subheadline).foregroundStyle(SkiffTheme.ink)
                        Spacer(minLength: 0)
                        if !card.available {
                            Text(card.status == "redeemed" ? p.text("已使用", "Used") : p.text("不可用", "Unavailable"))
                        } else if let expires = card.expires_at {
                            Text(p.text("\(date(expires)) 到期", "Expires \(date(expires))"))
                        }
                    }.frame(minHeight: 44).padding(.horizontal, 16).padding(.vertical, 4).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("reset-card-choice-\(index)")
                .accessibilityAddTraits(selected == card.id && card.available ? .isSelected : [])
                .disabled(!ready || submitting || data?.canUse(card.id) != true)
                .opacity(card.available ? 1 : 0.6)
            }
        }
    }

    private func date(_ seconds: Int64) -> String {
        Date(timeIntervalSince1970: TimeInterval(seconds)).formatted(.dateTime.year().month().day().locale(Locale(identifier: p.chinese ? "zh_CN" : "en_US")))
    }

    private var confirmationDate: String {
        guard let expiry = data?.credits?.first(where: { $0.id == selected })?.expires_at else { return "" }
        return p.text("本次使用 \(date(expiry)) 到期的卡。", " The selected card expires on \(date(expiry)).")
    }

    private func show(_ value: CodexResetCredits) {
        data = value
        if !value.canUse(selected) { selected = value.credits?.first(where: \.available)?.id }
    }

    private func redeem() {
        guard ready, !submitting, data?.canUse(selected) == true else { return }
        let id = selected
        let key = id ?? "", attempt = attempts[key] ?? UUID().uuidString
        attempts[key] = attempt
        submitting = true
        notice = nil
        Task {
            defer { submitting = false }
            guard ready, data?.canUse(id) == true else { return }
            do {
                let result = try await state.consumeResetCredit(nodeID: target.nodeID, agentID: agentID, creditID: id, idempotencyKey: attempt)
                guard target.device(in: state) != nil else { return }
                attempts[key] = nil
                if result.outcome == .reset {
                    dismiss()
                    state.showLocalToast(zh: "Codex 额度已重置", en: "Codex quota reset", resourceType: "node", resourceID: target.nodeID)
                    state.requestSync(workspace: true, transfers: false, immediate: true, refreshNodes: true)
                    if result.summary == nil {
                        _ = try? await state.resetCredits(nodeID: target.nodeID, agentID: agentID)
                    }
                    return
                }
                notice = result.outcome
                if let summary = result.summary { show(summary) }
                else { data = nil; revision += 1 }
            } catch {
                data = nil
                revision += 1
                if case SkiffError.http(let code, _) = error, (400..<500).contains(code) {
                    issue = p.message(error)
                } else {
                    issue = p.text("正在核对使用结果，请勿重复使用。",
                                   "Checking the result. Do not use another card yet.")
                }
            }
        }
    }
}

private struct NodeRenameSheet: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let node: Node
    @State private var alias: String
    @State private var issue: String?
    @State private var saving = false
    @FocusState private var focused: Bool

    init(node: Node) {
        self.node = node
        _alias = State(initialValue: node.alias ?? "")
    }

    private var valid: Bool { (try? Node.normalizedAlias(alias)) != nil }

    var body: some View {
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 10) {
                SkiffInputFrame(focused: focused) {
                    TextField(node.name, text: $alias,
                              prompt: Text(node.name).foregroundStyle(SkiffTheme.weak))
                        .font(.system(size: 15))
                        .foregroundStyle(SkiffTheme.ink)
                        .textFieldStyle(.plain)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .focused($focused)
                        .accessibilityIdentifier("skiff-node-alias-input")
                }
                if let issue = valid ? issue : p.message(SkiffError.invalidNodeAlias) {
                    Text(issue)
                        .font(.system(size: 12.5))
                        .foregroundStyle(SkiffTheme.danger)
                        .accessibilityIdentifier("skiff-node-alias-error")
                }
            }
            .padding(18)
            Spacer(minLength: 0)
        }
        .navigationTitle(p.text("修改设备名称", "Rename device"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }
                    .disabled(saving)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: saving) {
                    Task { await save() }
                }
                .disabled(saving || state.busy || !valid)
                .accessibilityIdentifier("skiff-node-alias-save")
            }
        }
        .skiffSheetNavigation()
        .interactiveDismissDisabled(saving)
        .onChange(of: alias) { _, _ in issue = nil }
        .onAppear { focused = true }
    }

    private func save() async {
        saving = true
        issue = nil
        defer { saving = false }
        if await state.renameNode(nodeID: node.id, alias: alias) {
            dismiss()
        } else if let error = state.error {
            issue = p.message(error)
            state.error = nil
        }
    }
}

private struct NodeManagement: ViewModifier {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let node: Node
    @Binding var importing: Bool
    @Binding var renaming: Bool
    @Binding var confirmDeletion: Bool
    var deleted: () -> Void = {}

    func body(content: Content) -> some View {
        content
            .fileImporter(isPresented: $importing, allowedContentTypes: node.id == state.localNodeID ? [.folder] : [.item]) { result in
                do {
                    let url = try result.get()
                    if node.id == state.localNodeID { state.transfers.chooseFolder(url) }
                    else { state.transfers.send(url, target: node.id, targetName: node.localizedDisplayName(chinese: p.chinese)) }
                } catch { state.error = error }
            }
            .sheet(isPresented: $renaming) {
                NodeRenameSheet(node: node)
                    .presentationDetents([.height(240)])
            }
            .confirmationDialog(p.text("删除设备？", "Delete this device?"), isPresented: $confirmDeletion, titleVisibility: .visible) {
                Button(p.text("确认删除", "Delete"), role: .destructive) { Task { if await state.deleteNode(node) { deleted() } } }
                Button(p.text("取消", "Cancel"), role: .cancel) {}
            } message: {
                Text(p.text("将删除设备「\(node.localizedDisplayName(chinese: p.chinese))」及其智能体，不影响设备上的本地文件。", "This removes \(node.localizedDisplayName(chinese: p.chinese)) and its agents, without deleting local files."))
            }
    }
}

private struct NodeDetailMenu: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @ObservedObject var controller: DeviceTransferController
    let node: Node
    let localID: String
    let importFile: () -> Void
    let openTerminal: () -> Void
    let openDesktop: (() -> Void)?
    var openUpdate: (() -> Void)?
    private var quick: Bool { openDesktop == nil }
    private var clientMenu: Bool { !quick && ["desktop", "server"].contains(node.type) }
    let rename: () -> Void
    let confirmDeletion: () -> Void

    var body: some View {
        Menu {
            if !node.workPaused, clientMenu, let openUpdate {
                Button(action: openUpdate) { Label(p.text("客户端更新", "Client update"), systemImage: "arrow.triangle.2.circlepath") }
                Divider()
            }
            if node.canTransfer && (!quick || node.id != localID) {
                if node.id == localID {
                    Menu {
                        Button(p.text("选择文件夹", "Choose folder"), action: importFile)
                        if controller.folder != nil {
                            Button(p.text("恢复默认目录", "Use default folder")) { controller.clearFolder() }
                        }
                    } label: {
                        Label(p.text("接收文件夹", "Receive folder"), systemImage: "folder")
                    }
                } else {
                    Button(action: importFile) { Label(quick ? p.text("发文件", "Send file") : p.text("发送文件", "Send file"), systemImage: "arrow.up.doc") }
                        .disabled((!controller.connected && !state.preview) || controller.working)
                }
            }
            if node.canTerminal {
                Button(action: openTerminal) { Label(quick ? p.text("打开 SSH", "Open SSH") : p.text("开启终端", "Open terminal"), systemImage: "terminal") }
            }
            if node.canDesktop, let openDesktop {
                Button(action: openDesktop) { Label(p.text("远程桌面", "Remote desktop"), systemImage: "display") }
            }
            if quick && (node.canTerminal || (node.canTransfer && node.id != localID)) { Divider() }
            Button(action: rename) { Label(quick ? p.text("重命名", "Rename") : p.text("修改设备名称", "Rename device"), systemImage: "pencil") }
                .accessibilityIdentifier("skiff-node-rename")
            if !node.isCloud && !node.isBrowser {
                if !quick { Divider() }
                Button(role: .destructive, action: confirmDeletion) {
                    Label(quick ? p.text("移除设备", "Remove device") : p.text("删除设备", "Delete device"), systemImage: "trash")
                }
                .disabled(state.busy || state.nodeDeletionProtection(node.id) != nil)
            }
        } label: {
            if quick {
                Image(systemName: "ellipsis").foregroundStyle(SkiffTheme.muted)
                    .frame(width: 44, height: 44).contentShape(Rectangle())
            } else { MaintenanceIcon(available: node.clientUpdateAvailable) }
        }
        .accessibilityLabel(clientMenu && node.clientUpdateAvailable ? p.text("更多，有可用更新", "More, update available") : p.text("更多", "More"))
        .accessibilityIdentifier(quick ? "skiff-node-quick-" + node.id : "skiff-node-more")
        .onChange(of: controller.issue != nil) { _, changed in
            if changed, let issue = controller.issue { state.error = issue; controller.issue = nil }
        }
    }
}

private struct NodeTransferStatus: View {
    @ObservedObject var controller: DeviceTransferController
    let nodeID: String
    let localID: String

    var body: some View {
        let activeRows = controller.records.filter { $0.active && ($0.source_node_id == nodeID || $0.target_node_id == nodeID) }
        let failedRows = controller.failures.filter { $0.record.source_node_id == nodeID || $0.record.target_node_id == nodeID }
        ForEach(activeRows) { row in
            SkiffHairlineDivider()
            TransferProgressRow(record: row, incoming: row.target_node_id == localID) { controller.cancel(row.id) }
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
        }
        ForEach(failedRows) { failure in
            SkiffHairlineDivider()
            TransferFailureRow(failure: failure) { controller.dismissFailure(failure.id) }
                .padding(.horizontal, 14)
                .padding(.vertical, 10)
        }
    }
}

struct TransferProgressRow: View {
    @EnvironmentObject private var p: Preferences
    let record: FileTransfer
    let incoming: Bool
    let cancel: () -> Void
    var body: some View {
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 6) {
                Label(record.file_name, systemImage: incoming ? "arrow.down.doc" : "arrow.up.doc")
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                if record.status == "connecting" {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.small)
                        Text(p.text("正在建立直连…", "Connecting directly…"))
                            .font(.system(size: 12))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                } else {
                    let percent = record.progress.formatted(.percent.precision(.fractionLength(0)))
                    let sent = ByteCountFormatter.string(fromByteCount: record.bytes_transferred ?? 0, countStyle: .file)
                    let total = ByteCountFormatter.string(fromByteCount: record.file_size, countStyle: .file)
                    ProgressView(value: record.progress) {
                        Text(p.text("传输中 \(percent)（\(sent)/\(total)）", "Transferring \(percent) (\(sent) / \(total))"))
                            .font(.system(size: 12))
                            .foregroundStyle(SkiffTheme.muted)
                            .monospacedDigit()
                    }
                    .tint(SkiffTheme.accent)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Button(action: cancel) { Image(systemName: "xmark.circle").foregroundStyle(SkiffTheme.muted) }
                .buttonStyle(.plain)
                .accessibilityLabel(p.text("取消", "Cancel"))
                .frame(minWidth: 36, minHeight: 36)
        }
        .accessibilityIdentifier("skiff-transfer-" + record.id)
    }
}

struct TransferFailureRow: View {
    @EnvironmentObject private var p: Preferences
    let failure: TransferFailure
    let dismiss: () -> Void
    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 5) {
                Label(failure.record.file_name, systemImage: "exclamationmark.circle")
                    .font(.system(size: 13.5, weight: .medium))
                    .foregroundStyle(SkiffTheme.danger)
                Text(p.text("传输失败", "Transfer failed")).font(.system(size: 12, weight: .medium)).foregroundStyle(SkiffTheme.ink)
                Text(p.message(failure.error)).font(.system(size: 12)).foregroundStyle(SkiffTheme.muted)
            }
            Spacer(minLength: 0)
            Button(action: dismiss) { Image(systemName: "xmark.circle").foregroundStyle(SkiffTheme.muted) }
                .buttonStyle(.plain)
                .frame(minWidth: 36, minHeight: 36)
                .accessibilityLabel(p.text("关闭", "Dismiss"))
                .accessibilityIdentifier("skiff-transfer-dismiss-" + failure.id)
        }
    }
}

struct TransferToastView: View {
    @EnvironmentObject private var p: Preferences
    let toast: DeviceTransferController.TransferToast
    var body: some View {
        HStack(spacing: 9) {
            Image(systemName: toast.success ? "checkmark.circle.fill" : "exclamationmark.circle.fill")
                .foregroundStyle(toast.success ? SkiffTheme.success : SkiffTheme.danger)
            if toast.outgoing, let peer = toast.peerName, !peer.isEmpty {
                Text(p.text("已发送「\(toast.name)」到 \(peer)", "Sent \(toast.name) to \(peer)"))
                    .font(.system(size: 13.5, weight: .medium))
            } else {
                Text(toast.outgoing ? p.text("已发送「\(toast.name)」", "Sent \(toast.name)") : p.text("已接收「\(toast.name)」", "Received \(toast.name)"))
                    .font(.system(size: 13.5, weight: .medium))
            }
        }
        .foregroundStyle(SkiffTheme.ink)
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .skiffFloating(radius: 10)
        .allowsHitTesting(false)
        .accessibilityIdentifier("skiff-transfer-toast")
    }
}

struct ManageAgentsView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let nodeID: String
    @State private var working = false
    @State private var scanning = false
    @State private var issue: String?
    private var node: Node? { state.deviceWorkspace.nodes.first { $0.id == nodeID } }

    private func status(_ engine: String) -> String {
        switch node?.availability(engine) ?? .notInstalled {
        case .available: p.text("可用", "Available")
        case .unavailable: p.text("请先在本机登录", "Sign in on this device first")
        case .notInstalled: p.text("未检测到", "Not detected")
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    if node?.online != true {
                        Text(p.text("设备离线，无法扫描或启用智能体。", "Device offline. Rescan and enabling are unavailable."))
                            .font(.system(size: 13))
                            .foregroundStyle(SkiffTheme.muted)
                            .accessibilityIdentifier("skiff-agents-offline")
                    }
                    SkiffGroupedCard {
                        ForEach(Array(AgentProbe.supportedEngines.enumerated()), id: \.element) { index, engine in
                            if index > 0 { SkiffHairlineDivider() }
                            if let node, let probe = node.probe(engine), probe.managed == true {
                                ManagedCLIRow(node: node, probe: probe).padding(.horizontal, 14).padding(.vertical, 8)
                            } else {
                            let enabled = node?.externalAgent(engine)?.enabled ?? false
                            HStack(spacing: 12) {
                                ServiceMark.agentIcon(engine)
                                VStack(alignment: .leading, spacing: 4) {
                                    Text(AgentProbe.label(engine))
                                        .font(.system(size: 14, weight: .medium))
                                        .foregroundStyle(SkiffTheme.ink)
                                    Text(status(engine))
                                        .font(.system(size: 12))
                                        .foregroundStyle(SkiffTheme.muted)
                                }
                                Spacer(minLength: 8)
                                Toggle(AgentProbe.label(engine), isOn: Binding(get: { enabled }, set: { value in
                                    update { await state.setAgentEnabled(nodeID: nodeID, engine: engine, enabled: value) }
                                }))
                                .labelsHidden()
                                .disabled(state.busy || working || node?.canSetExternalAgent(engine, enabled: !enabled) != true)
                                .accessibilityIdentifier("skiff-agent-toggle-" + engine)
                            }
                            .padding(.horizontal, 14)
                            .padding(.vertical, 10)
                            .frame(minHeight: 52)
                            }
                        }
                    }
                    if let issue {
                        Text(issue)
                            .font(.system(size: 13))
                            .foregroundStyle(SkiffTheme.danger)
                            .accessibilityIdentifier("skiff-agents-error")
                    }
                }
                .padding(16)
                .frame(maxWidth: 760)
                .frame(maxWidth: .infinity)
            }
        }
        .modifier(ManagedLoginSheet())
        .navigationTitle(p.text("管理智能体", "Manage agents"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                Button(scanning ? p.text("扫描中…", "Scanning…") : p.text("重新扫描", "Rescan"), systemImage: "arrow.clockwise") {
                    update(scan: true) { await state.probeAgents(nodeID: nodeID) }
                }
                    .disabled(state.busy || working || node?.online != true || node?.canManageExternalAgents != true)
                    .accessibilityIdentifier("skiff-rescan-agents")
            }
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { dismiss() }
                    .disabled(state.busy || working)
            }
        }
        .skiffSheetNavigation()
        .interactiveDismissDisabled(state.busy || working)
    }

    private func update(scan: Bool = false, _ operation: @escaping () async -> Bool) {
        guard !working && !state.busy else { return }
        working = true; scanning = scan; issue = nil
        Task {
            defer { working = false; scanning = false }
            if !(await operation()) {
                issue = state.error.map(p.message) ?? p.text("更新失败，请重试。", "Update failed. Try again.")
                state.error = nil
            }
        }
    }
}

struct NodeAgentEditor: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    let nodeID: String
    @State var agent: NodeAgent
    @State private var catalog: AgentModelCatalog?
    private var node: Node? { state.deviceWorkspace.nodes.first { $0.id == nodeID } }
    private var selected: AgentModelCatalog.Model? { catalog?.models.first { $0.id == agent.model } }
    private var model: Binding<String> {
        Binding(get: { agent.model ?? "" }, set: { value in
            agent.model = value
            if let item = catalog?.models.first(where: { $0.id == value }) {
                agent.thinking = item.resolvedThinking(agent.thinking, fallback: catalog?.default_thinking)
            }
        })
    }
    private var thinking: Binding<String> { Binding(get: { agent.thinking ?? "" }, set: { agent.thinking = $0 }) }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if let catalog, !catalog.models.isEmpty {
                        SkiffGroupedCard {
                            Menu {
                                Picker(p.text("模型", "Model"), selection: model) {
                                    if let model = agent.model, !model.isEmpty, selected == nil {
                                        Text(model + " · " + p.text("暂不可用", "Unavailable")).tag(model)
                                    }
                                    ForEach(catalog.models) { item in
                                        Label { Text(item.id) } icon: {
                                            ServiceMark.image(ServiceMark.agentModel(item.id, engine: agent.engine).brand)
                                        }.tag(item.id)
                                    }
                                }
                            } label: {
                                SkiffSurfaceRow(title: p.text("模型", "Model"), trailing: {
                                    HStack(spacing: 6) {
                                        if let selected {
                                            ServiceMark.image(ServiceMark.agentModel(selected.id, engine: agent.engine).brand)
                                                .resizable().scaledToFit().frame(width: 16, height: 16).accessibilityHidden(true)
                                        }
                                        Text(agent.model ?? "")
                                            .font(.system(size: 13.5))
                                            .foregroundStyle(SkiffTheme.muted)
                                            .lineLimit(1)
                                        Image(systemName: "chevron.up.chevron.down")
                                            .font(.system(size: 10, weight: .semibold))
                                            .foregroundStyle(SkiffTheme.weak)
                                    }
                                })
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-agent-model")

                            if let selected, !selected.supports(agent.thinking) {
                                Text(p.text("原思考强度不可用，请重新选择。", "Thinking level unavailable. Choose again."))
                                    .foregroundStyle(SkiffTheme.muted)
                                if selected.levels.isEmpty {
                                    Button(p.text("使用模型默认值", "Use model default")) { agent.thinking = "" }
                                }
                            }
                            if let selected, !selected.levels.isEmpty {
                                SkiffHairlineDivider()
                                Menu {
                                    Picker(p.text("思考", "Thinking"), selection: thinking) {
                                        ForEach(selected.levels, id: \.self) { Text(p.thinking($0)).tag($0) }
                                    }
                                } label: {
                                    SkiffSurfaceRow(title: p.text("思考", "Thinking"), trailing: {
                                        HStack(spacing: 6) {
                                            Text(p.thinking(agent.thinking ?? ""))
                                                .font(.system(size: 13.5))
                                                .foregroundStyle(SkiffTheme.muted)
                                            Image(systemName: "chevron.up.chevron.down")
                                                .font(.system(size: 10, weight: .semibold))
                                                .foregroundStyle(SkiffTheme.weak)
                                        }
                                    })
                                }
                                .buttonStyle(.plain)
                                .accessibilityIdentifier("skiff-agent-thinking")
                            }
                        }
                    } else if catalog != nil {
                        SkiffCard {
                            VStack(alignment: .leading, spacing: 10) {
                                Text(p.text("模型列表暂不可用", "Model list unavailable"))
                                    .font(.system(size: 14))
                                    .foregroundStyle(SkiffTheme.muted)
                            }
                        }
                    } else {
                        HStack {
                            Spacer()
                            ProgressView().tint(SkiffTheme.muted)
                            Spacer()
                        }
                        .padding(.vertical, 32)
                    }
                }
                .padding(16)
            }
        }
        .navigationTitle(p.modelThinkingTitle)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { dismiss() }
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: state.busy) {
                    Task { if await state.saveAgent(nodeID: nodeID, agent: agent) { dismiss() } }
                }
                .disabled(state.busy || selected?.supports(agent.thinking) != true)
            }
        }
        .skiffSheetNavigation()
        .recoveringRead(id: nodeID) {
            loadCatalog()
            guard catalog?.models.isEmpty != false, node?.online == true else { return true }
            state.requestSync(workspace: true, transfers: false, refreshNodes: true)
            return false
        }
    }

    private func loadCatalog() {
        let updated = node?.probe(agent.engine)?.catalog ?? .init(models: [])
        guard catalog == nil || catalog?.models.isEmpty == true else { return }
        catalog = updated
        agent = updated.resolve(agent)
    }
}

struct ManagedLoginChallenge: Equatable {
    let url: URL
    let code: String?

    static func parse(_ engine: String, _ output: String) -> Self? {
        // Strip complete escape sequences after joining frames; a single CSI
        // or OSC may span multiple transport messages.
        let text = String(output.suffix(16384)).replacingOccurrences(
            of: #"\x1B(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1B]*(?:\x07|\x1B\\))"#, with: "", options: .regularExpression)
        let fields = text.split { $0.isWhitespace || $0 == "<" || $0 == ">" || $0 == "\"" || $0 == "'" }
        let device = engine == "codex" ? "https://auth.openai.com/codex/device" : DeviceToolLogin.authorizationPage
        let tokens = fields.map(String.init) + zip(fields, fields.dropFirst()).map { String($0) + String($1) }
        let code = tokens.first { $0.wholeMatch(of: /[A-Z0-9]{4}-[A-Z0-9]{4,5}/) != nil }
        if engine == "codex" {
            guard tokens.contains(device), let code, let url = URL(string: device) else { return nil }
            return .init(url: url, code: code)
        }
        for field in fields.reversed() where field.hasPrefix("https://") {
            let raw = String(field)
            guard let parts = URLComponents(string: raw), let url = parts.url, let host = parts.host,
                  parts.user == nil, parts.password == nil, parts.port == nil else { continue }
            if raw == device, let code { return .init(url: url, code: code) }
            let route = host + parts.path
            let query = parts.queryItems ?? []
            if ["claude.ai/oauth/authorize", "console.anthropic.com/oauth/authorize", "platform.claude.com/oauth/authorize",
                "accounts.google.com/o/oauth2/v2/auth", "accounts.google.com/o/oauth2/auth", "auth.openai.com/oauth/authorize",
                "github.com/login/oauth/authorize"].contains(route),
               query.contains(where: { $0.name == "client_id" }), query.contains(where: { $0.name == "redirect_uri" }) {
                return .init(url: url, code: nil)
            }
            if ["chat.qwen.ai", "www.kimi.com", "kimi.com"].contains(host), ["/authorize", "/device"].contains(parts.path),
               let value = query.first(where: { $0.name == "user_code" })?.value ?? code,
               value.wholeMatch(of: /[A-Z0-9-]{6,12}/) != nil { return .init(url: url, code: value) }
        }
        return nil
    }
}

struct TerminalFrame: Codable, Equatable {
    var type: String
    var data: String? = nil
    var rows: Int? = nil
    var cols: Int? = nil
    var error: String? = nil
    var normalClose: Bool { type == "terminal_close" && (error ?? "").isEmpty }
    static func input(_ text: String) -> TerminalFrame { .init(type: "terminal_input", data: Data(text.utf8).base64EncodedString()) }
    static var resize: TerminalFrame { .init(type: "terminal_resize", rows: 24, cols: 80) }
    var output: Data? { type == "terminal_output" ? data.flatMap { Data(base64Encoded: $0) } : nil }
    func message() throws -> URLSessionWebSocketTask.Message {
        .string(String(decoding: try JSONEncoder().encode(self), as: UTF8.self))
    }
    static func decode(_ message: URLSessionWebSocketTask.Message) throws -> TerminalFrame {
        switch message {
        case .string(let text): return try JSONDecoder().decode(Self.self, from: Data(text.utf8))
        default: throw SkiffError.invalidResponse
        }
    }
}

func loginResult(_ code: String?, _ chinese: Bool) -> String {
    switch code ?? "" {
    case "": return chinese ? "登录会话已结束，请查看智能体状态。" : "Sign-in session ended. Check the agent status."
    case "login_forbidden": return chinese ? "提供商拒绝访问（HTTP 403）。" : "The provider denied access (HTTP 403)."
    case "login_timeout": return chinese ? "登录超时，请重试。" : "Sign-in timed out. Try again."
    case "login_cancelled": return chinese ? "登录已取消。" : "Sign-in cancelled."
    case "login_start_failed": return chinese ? "无法启动登录进程。" : "Could not start sign-in."
    case "login_unavailable": return chinese ? "智能体暂不可用。" : "Agent unavailable."
    case "login_disconnected": return chinese ? "登录连接已断开，请重试。" : "Sign-in disconnected. Try again."
    default: return chinese ? "登录失败，请重试。" : "Sign-in failed. Try again."
    }
}

@MainActor
private final class TerminalSession: ObservableObject {
    @Published var output = ""
    @Published var connected = false
    @Published var failure: Error?
    @Published var ended = false
    @Published var loginCode: String?
    @Published var awaitingProbe = false
    private var socket: URLSessionWebSocketTask?
    private var session: URLSession?
    private var task: Task<Void, Never>?
    private var generation = 0
    var started: Bool { generation > 0 }
    private var preview = false
    private var pendingUTF8 = Data()
    func start(state: AppState, node: Node, login: String?) {
        stop()
        output = ""; failure = nil; ended = false; awaitingProbe = false; loginCode = nil; pendingUTF8 = Data()
        generation += 1
        let current = generation
        preview = state.preview
        if preview {
            connected = true
            if login == "codex" {
                let sample = Data("\r\nWelcome to Codex [v\u{1b}[90m0.180.0\u{1b}[0m]\r\n\u{1b}[90mOpenAI's command-line coding agent\u{1b}[0m\r\n\r\nFollow these steps to sign in with ChatGPT using device code authorization:\r\n\r\n1. Open this link in your browser and sign in to your account\r\n   \u{1b}[94mhttps://auth.openai.com/\r\ncodex/device\u{1b}[0m\r\n\r\n2. Enter this one-time code \u{1b}[90m(expires in 15 minutes)\u{1b}[0m\r\n   \u{1b}[94mDEMO-\r\n12345\u{1b}[0m\r\n\r\n\u{1b}[90mContinue only if you started this login in Codex. If a website or another person gave you this code, cancel.\u{1b}[0m\r\n\r\n".utf8)
                for i in stride(from: 0, to: sample.count, by: 7) { append(sample.subdata(in: i..<min(sample.count, i+7))) }
            } else if login == "claude", ProcessInfo.processInfo.arguments.contains("--preview-managed-claude") {
                output = "https://claude.ai/oauth/authorize?client_id=test&redirect_uri=fixture"
            } else { output = state.preferences.text("离线终端预览\n", "Offline terminal preview\n") + "$ " }
            return
        }
        task = Task { [weak self] in
            guard let self else { return }
            do {
                var url = try await state.sessionURL(node: node, kind: "terminal")
                if let login { url.append(queryItems: [URLQueryItem(name: "login", value: login)]) }
                guard current == self.generation, !Task.isCancelled else { return }
                let session = HTTPClient(gateway: state.gateway).transport
                let ws = session.webSocketTask(with: url)
                self.session = session; self.socket = ws
                ws.resume()
                try await ws.send(TerminalFrame.resize.message())
                guard current == self.generation else { return }
                self.connected = true
                while !Task.isCancelled {
                    let frame = try TerminalFrame.decode(await ws.receive())
                    guard self.generation == current else { return }
                    if let data = frame.output { self.append(data) }
                    if frame.type == "terminal_close" {
                        self.loginCode = frame.error
                        self.awaitingProbe = login != nil && frame.normalClose
                        self.ended = !self.awaitingProbe
                        if login == nil, let error = frame.error, !error.isEmpty { self.output += "\n" + error }
                        self.stop(); return
                    }
                }
            } catch {
                guard self.generation == current, !Task.isCancelled else { return }
                self.failure = error; self.stop()
            }
        }
    }
    private func append(_ bytes: Data) {
        pendingUTF8.append(bytes)
        var text: String?
        for tail in 0...min(3, pendingUTF8.count) {
            if let decoded = String(data: pendingUTF8.dropLast(tail), encoding: .utf8) {
                text = decoded; pendingUTF8 = Data(pendingUTF8.suffix(tail)); break
            }
        }
        if text == nil { text = String(decoding: pendingUTF8, as: UTF8.self); pendingUTF8.removeAll() }
        let clean = text!.replacingOccurrences(of: #"\x1B\[[0-?]*[ -/]*[@-~]"#, with: "", options: .regularExpression)
            .replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n")
        output += clean
        if output.count > 100_000 { output = String(output.suffix(100_000)) }
    }
    func send(_ text: String) async {
        guard connected else { return }
        if preview { output += text == "\u{3}" ? "^C\n$ " : text + "$ "; return }
        let current = generation
        do { try await socket?.send(TerminalFrame.input(text).message()) }
        catch { if generation == current { failure = error; stop() } }
    }
    func stop() {
        guard connected || task != nil else { return }
        generation += 1
        task?.cancel(); task = nil
        socket?.cancel(with: .normalClosure, reason: nil); socket = nil
        session?.invalidateAndCancel(); session = nil
        connected = false
    }
}

struct TerminalView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    @StateObject private var connection = TerminalSession()
    @State private var command = ""
    @FocusState private var commandFocused: Bool
    let node: Node
    var login: String? = nil
    @State private var interactive = false
    @State private var confirming = false
    @State private var browser: URL?
    var body: some View {
        VStack(spacing: 0) {
            if let login, !interactive || connection.awaitingProbe || connection.ended || connection.failure != nil { signIn(login) }
            else { terminal }
        }
        .onAppear {
            if login == nil || !connection.started { connection.start(state: state, node: node, login: login) }
        }
        .onDisappear { connection.stop() }
        .onChange(of: phase) { _, value in
            if value == .background && login == nil { connection.stop() }
            if value == .active && login != nil && connection.connected { confirming = true }
        }
    }

    private func signIn(_ engine: String) -> some View {
        let name = AgentProbe.label(engine)
        let challenge = ManagedLoginChallenge.parse(engine, connection.output)
        return DeviceLoginForm(title: p.text("登录 \(name)", "Sign in to \(name)"), icon: ServiceMark.agent(engine),
                               prefix: "agent-login", cancel: { dismiss() }) {
            if !node.online || state.networkAvailable == false {
                DeviceLoginProgress(text: p.text("等待重新连接…", "Waiting to reconnect…"))
            } else if connection.awaitingProbe || node.probe(engine)?.ready == true {
                DeviceLoginProgress(text: p.text("正在确认授权…", "Confirming authorization…"))
            } else if connection.ended || connection.failure != nil {
                Text(loginResult(connection.ended ? connection.loginCode : "login_disconnected", p.chinese))
                    .foregroundStyle(SkiffTheme.danger)
                Button(p.text("重试", "Try again")) { interactive = false; confirming = false; connection.start(state: state, node: node, login: engine) }
                    .buttonStyle(SkiffSecondaryButtonStyle())
            } else if !node.online || state.networkAvailable == false {
                DeviceLoginProgress(text: p.text("等待重新连接…", "Waiting to reconnect…"))
            } else if phase == .active {
                if let challenge {
                    if let code = challenge.code {
                        Text(p.text("复制验证码，在授权页输入后返回。", "Copy the code, enter it in your browser, then return."))
                        DeviceLoginCode(code: code, title: p.text("复制验证码", "Copy code"), prefix: "agent-login") {
                            state.copyText(code, expiresAt: .now.addingTimeInterval(300))
                        }
                    } else {
                        Text(p.text("在浏览器中完成登录后返回。", "Sign in using your browser, then return here."))
                    }
                    DeviceLoginButton(title: p.text("打开浏览器登录", "Sign in via browser")) {
                        if !state.preview {
                            browser = challenge.url
                        } else if state.previewLoginExpired(nodeID: node.id, engine: engine) {
                            connection.ended = true
                            connection.stop()
                        }
                    }
                    .accessibilityIdentifier("agent-login-authorize")
                }
                DeviceLoginProgress(text: confirming ? p.text("正在确认授权…", "Confirming authorization…") :
                    challenge == nil ? p.text("正在获取授权码…", "Getting an authorization code…") : p.text("等待授权…", "Waiting for authorization…"))
                if engine != "codex", challenge?.code == nil, connection.connected {
                    Button(p.text("继续交互登录", "Continue interactive sign-in")) { interactive = true }
                        .buttonStyle(SkiffSecondaryButtonStyle(ghost: true))
                }
            }
        }
        .sheet(isPresented: Binding(get: { browser != nil }, set: { if !$0 { browser = nil } })) {
            if let browser { GitHubBrowser(url: browser).presentationCompactAdaptation(.sheet) }
        }
    }

    private var terminal: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Circle().fill(connection.connected ? SkiffTheme.success : SkiffTheme.weak).frame(width: 6, height: 6)
                Text(connection.connected ? p.text("已连接", "Connected") : p.text("未连接", "Disconnected"))
                    .foregroundStyle(SkiffTheme.muted)
                Spacer()
            }
            .padding(.horizontal, 14)
            .frame(height: 36)
            .font(.system(size: 12, weight: .medium))
            .background(SkiffTheme.sidebar)
            SkiffHairlineDivider()

            if let failure = connection.failure {
                Text(p.message(failure)).font(.system(size: 12.5)).foregroundStyle(SkiffTheme.danger).padding(.horizontal, 14).padding(.vertical, 6)
            }

            ScrollViewReader { proxy in
                ScrollView {
                    Text(connection.output)
                        .font(.system(size: 12.5, design: .monospaced))
                        .foregroundStyle(SkiffTheme.terminalInk)
                        .lineSpacing(3)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(12)
                    Color.clear.frame(height: 1).id("end")
                }
                .background(SkiffTheme.terminal)
                .onChange(of: connection.output) { _, _ in proxy.scrollTo("end", anchor: .bottom) }
            }

            SkiffHairlineDivider()
            HStack(spacing: 8) {
                SkiffSecondaryButton(title: "Ctrl+C", compact: true) {
                    Task { await connection.send("\u{3}") }
                }
                .disabled(!connection.connected)
                SkiffInputFrame(focused: commandFocused, minHeight: 38, fill: SkiffTheme.input) {
                    TextField(p.text("输入命令", "Command"), text: $command,
                              prompt: Text(p.text("输入命令", "Command")).foregroundStyle(SkiffTheme.weak))
                        .font(.system(size: 13, design: .monospaced))
                        .foregroundStyle(SkiffTheme.ink)
                        .textFieldStyle(.plain)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .focused($commandFocused)
                        .onSubmit(send)
                        .disabled(!connection.connected)
                }
                Button(action: send) {
                    Image(systemName: "arrow.up")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(Color.white)
                        .frame(width: 44, height: 44)
                        .background(SkiffTheme.accent, in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(p.text("发送", "Send"))
                .disabled(!connection.connected)
            }
            .padding(10)
            .background(SkiffTheme.sidebar)
        }
        .navigationTitle(node.localizedDisplayName(chinese: p.chinese) + " · " + p.text("终端", "Terminal"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                Button(login == nil ? p.text("断开", "Disconnect") : p.text("取消登录", "Cancel sign-in")) { connection.stop(); dismiss() }
                Menu {
                    if !connection.connected { Button(p.text("连接", "Connect")) { connection.start(state: state, node: node, login: login) } }
                    Button(p.text("清屏", "Clear")) { connection.output = "" }
                } label: {
                    Image(systemName: "ellipsis")
                }
                .accessibilityLabel(p.text("更多", "More"))
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
    }
    private func send() {
        let value = command; command = ""
        Task { await connection.send(value + "\r") }
    }
}

@MainActor
final class DesktopSession: ObservableObject {
    @Published var connected = false
    @Published var finished = false
    @Published var needsCredentials = false
    @Published var needsUsername = false
    weak var webView: WKWebView?
    var connectTask: Task<Void, Never>?
    var closed = false
    func disconnect() {
        closed = true
        connectTask?.cancel(); connectTask = nil
        webView?.evaluateJavaScript("window.skiffDisconnect?.()")
        connected = false
    }
    func credentials(user: String, password: String) {
        needsCredentials = false
        Task {
            _ = try? await webView?.callAsyncJavaScript("window.skiffCredentials(username, password)",
                                                       arguments: ["username": user, "password": password],
                                                       in: nil, contentWorld: .page)
        }
    }
}

struct DesktopWebView: UIViewRepresentable {
    private static let logger = Logger(subsystem: "app.skiff", category: "remote-desktop")
    let state: AppState
    let node: Node
    @ObservedObject var controller: DesktopSession
    func makeCoordinator() -> Coordinator { Coordinator(state: state, node: node, controller: controller) }
    func makeUIView(context: Context) -> WKWebView {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        configuration.userContentController.add(context.coordinator, name: "skiff")
        let view = WKWebView(frame: .zero, configuration: configuration)
        view.navigationDelegate = context.coordinator
        view.scrollView.isScrollEnabled = false
        view.isOpaque = true; view.backgroundColor = .black
        controller.webView = view
        guard let url = Bundle.main.url(forResource: "novnc", withExtension: "js", subdirectory: "Desktop"),
              let source = try? String(contentsOf: url, encoding: .utf8) else {
            Self.logger.error("Remote desktop resources or gateway configuration unavailable")
            controller.finished = true; return view
        }
        let gateway = state.gateway
        let connect = gateway.origin.replacingOccurrences(of: "https://", with: "wss://").replacingOccurrences(of: "http://", with: "ws://")
        let markup = """
        <!doctype html><html><head>
        <meta name="viewport" content="width=device-width, initial-scale=1, maximum-scale=1, user-scalable=no">
        <meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; connect-src \(connect)">
        <style>html,body,#screen{width:100%;height:100%;margin:0;background:#262626;overflow:hidden;touch-action:none}</style>
        </head><body><div id="screen"></div><script type="module">
        \(source)
        const send = (type, details = {}) => window.webkit.messageHandlers.skiff.postMessage({type,...details});
        let rfb;
        window.skiffConnect = address => {
            try {
                rfb = new window.SkiffRFB(document.getElementById("screen"), address, {shared:true, wsProtocols:["binary"]});
                rfb.scaleViewport = true;
                rfb.resizeSession = false;
                rfb.addEventListener("connect", () => send("connected"));
                rfb.addEventListener("disconnect", () => send("disconnected"));
                rfb.addEventListener("securityfailure", () => send("failure"));
                rfb.addEventListener("credentialsrequired", e => send("credentials", {username:e.detail.types.includes("username")}));
            } catch (_) { send("failure"); }
        };
        window.skiffCredentials = (username,password) => rfb?.sendCredentials({username,password});
        window.skiffDisconnect = () => { rfb?.disconnect(); rfb = null; };
        send("ready");
        </script></body></html>
        """
        view.loadHTMLString(markup, baseURL: URL(string: gateway.origin))
        return view
    }
    func updateUIView(_ uiView: WKWebView, context: Context) {}
    static func dismantleUIView(_ uiView: WKWebView, coordinator: Coordinator) {
        uiView.evaluateJavaScript("window.skiffDisconnect?.()")
        uiView.configuration.userContentController.removeScriptMessageHandler(forName: "skiff")
        uiView.stopLoading()
    }
    final class Coordinator: NSObject, WKScriptMessageHandler, WKNavigationDelegate {
        let state: AppState
        let node: Node
        weak var controller: DesktopSession?
        private var initialNavigation = true
        init(state: AppState, node: Node, controller: DesktopSession) {
            self.state = state; self.node = node; self.controller = controller
        }
        func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            if initialNavigation && navigationAction.navigationType == .other {
                initialNavigation = false; decisionHandler(.allow)
            } else { decisionHandler(.cancel) }
        }
        func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
            guard message.frameInfo.isMainFrame, let body = message.body as? [String: Any],
                  let kind = body["type"] as? String, let controller, !controller.closed else { return }
            switch kind {
            case "ready":
                guard controller.connectTask == nil else { return }
                controller.connectTask = Task {
                    do {
                        let url = try await state.sessionURL(node: node, kind: "desktop")
                        guard !controller.closed, !Task.isCancelled else { return }
                        _ = try await controller.webView?.callAsyncJavaScript("window.skiffConnect(address)",
                            arguments: ["address": url.absoluteString], in: nil, contentWorld: .page)
                    } catch {
                        DesktopWebView.logger.error("Remote desktop connection failed: \(String(describing: error), privacy: .private)")
                        if !controller.closed { controller.finished = true }
                    }
                }
            case "connected": controller.connected = true
            case "disconnected", "failure": controller.connected = false; controller.finished = true
            case "credentials":
                controller.needsUsername = body["username"] as? Bool ?? false
                controller.needsCredentials = true
            default: break
            }
        }
        func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
            DesktopWebView.logger.error("Remote desktop navigation failed: \(String(describing: error), privacy: .private)")
            controller?.finished = true
        }
        func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
            DesktopWebView.logger.error("Remote desktop initial navigation failed: \(String(describing: error), privacy: .private)")
            controller?.finished = true
        }
        func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { controller?.finished = true; controller?.connected = false }
    }
}

struct RemoteDesktopView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var phase
    @StateObject private var controller = DesktopSession()
    @State private var username = ""
    @State private var password = ""
    @State private var previewOpened = false
    let node: Node
    var body: some View {
        VStack(spacing: 0) {
            if state.preview {
                VStack(spacing: 16) {
                    Image(systemName: "desktopcomputer").font(.system(size: 40, weight: .light)).foregroundStyle(SkiffTheme.muted)
                    Text(p.text("模拟桌面", "Simulated desktop")).font(.system(size: 16, weight: .semibold)).foregroundStyle(SkiffTheme.ink)
                    Button {
                        previewOpened.toggle()
                    } label: {
                        Label(p.text("打开演示文件夹", "Open demo folder"), systemImage: "folder.fill")
                    }
                    .buttonStyle(SkiffSecondaryButtonStyle(compact: true))
                    if previewOpened {
                        Label("PaiCo-demo.txt", systemImage: "doc.text")
                            .font(.system(size: 13.5))
                            .padding(12)
                            .linearPanel(SkiffTheme.card, radius: 10)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(SkiffTheme.canvas)
            } else {
                HStack(spacing: 8) {
                    Circle().fill(controller.connected ? SkiffTheme.success : SkiffTheme.weak).frame(width: 6, height: 6)
                    Text(controller.connected ? p.text("已连接", "Connected")
                         : controller.finished ? p.text("已断开", "Disconnected") : p.text("正在连接…", "Connecting…"))
                    Spacer()
                }
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(SkiffTheme.muted)
                .padding(.horizontal, 14)
                .frame(height: 36)
                .background(SkiffTheme.sidebar)
                SkiffHairlineDivider()
                ZStack {
                    DesktopWebView(state: state, node: node, controller: controller)
                    if !controller.connected && !controller.finished {
                        ProgressView().tint(.white)
                    }
                    if controller.finished {
                        SkiffEmptyState(title: p.text("远程桌面已断开", "Remote desktop disconnected"),
                                        symbol: "display.trianglebadge.exclamationmark")
                            .background(SkiffTheme.canvas)
                    }
                }
            }
        }
        .navigationTitle(node.localizedDisplayName(chinese: p.chinese) + " · " + p.text("远程桌面", "Remote desktop"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Button(p.text("断开", "Disconnect")) { controller.disconnect(); dismiss() }
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .alert(p.text("VNC 凭据", "VNC credentials"), isPresented: $controller.needsCredentials) {
            if controller.needsUsername { TextField(p.text("用户名", "Username"), text: $username) }
            SecureField(p.text("密码", "Password"), text: $password)
            Button(p.text("连接", "Connect")) {
                controller.credentials(user: username, password: password); username = ""; password = ""
            }
            Button(p.text("取消", "Cancel"), role: .cancel) { password = ""; controller.disconnect(); dismiss() }
        }
        .onDisappear { controller.disconnect() }
        .onChange(of: phase) { _, value in if value == .background { controller.disconnect(); dismiss() } }
        .task {
            guard !state.preview else { return }
            try? await Task.sleep(for: .seconds(30))
            if !Task.isCancelled && !controller.connected && !controller.needsCredentials {
                controller.disconnect(); controller.finished = true
            }
        }
    }
}
