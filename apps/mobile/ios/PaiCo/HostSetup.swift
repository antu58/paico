import SwiftUI

struct HostSetup: View {
    @EnvironmentObject private var p: Preferences
    let downloadPage: URL?
    var extensions: HostExtensions? = nil

    var body: some View {
        CenteredPanel {
            VStack(spacing: 20) {
                SkiffMark()
                Text(p.text("派派在哪里运行？", "Where will your Pai run?"))
                    .font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text(p.text("接入一台设备，就能在这里与派派对话。", "Connect a device to chat with your Pai here."))
                    .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                ProfileGroup {
                    choice(.computer, "laptopcomputer", p.text("自己的电脑", "Your computer"), "Mac · Windows")
                    ProfileSeparator(inset: 56)
                    choice(.server, "server.rack", p.text("自建 Server", "Your own server"),
                           p.text("Linux、NAS 或家用主机", "Linux, NAS or home server"))
                    if let option = extensions?.view(.acquire) {
                        ProfileSeparator(inset: 56)
                        option.buttonStyle(.plain)
                    }
                }
            }
            .frame(maxWidth: 460)
        }
        .background(ProfileStyle.canvas)
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func choice(_ kind: HostGuide.Kind, _ symbol: String, _ name: String, _ detail: String) -> some View {
        NavigationLink {
            HostGuide(kind: kind, downloadPage: downloadPage)
        } label: {
            HostChoiceLabel(symbol: symbol, name: name, detail: detail)
        }
        .buttonStyle(.plain)
    }
}

struct HostChoiceLabel: View {
    let symbol: String
    let name: String
    let detail: String

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: symbol).font(.title3).frame(width: 28).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                Text(name).font(.body.weight(.medium))
                Text(detail).font(.subheadline).foregroundStyle(SkiffTheme.muted)
            }
            Spacer(minLength: 0)
            Image(systemName: "chevron.right").font(.caption.bold())
                .foregroundStyle(SkiffTheme.weak).accessibilityHidden(true)
        }
        .multilineTextAlignment(.leading)
        .padding(16).contentShape(Rectangle())
    }
}

struct HostGuide: View {
    enum Kind { case computer, server }
    @EnvironmentObject private var p: Preferences
    let kind: Kind
    let downloadPage: URL?

    private var server: Bool { kind == .server }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 22) {
                if server {
                    step(1, p.text("在 Linux、Mac、Windows 主机或 NAS 上安装并启动派派协作 Server 无头版。",
                                   "Install and start headless PaiCo Server on Linux, Mac, Windows or a NAS."))
                    step(2, p.text("在终端登录同一个派派协作账号，配置设备名称、标识和固定的数据目录。", "Sign in with the same PaiCo account. Set a device name, ID and persistent data directory."))
                    Text("node-runner -config <" + p.text("本机配置路径", "local config path") + ">")
                        .font(.footnote.monospaced()).textSelection(.enabled).padding(.leading, 40)
                    Text(p.text("用系统服务管理器保持运行，允许 HTTPS 和 WSS 出站连接。", "Keep it running with the system service manager. Allow outbound HTTPS and WSS."))
                        .font(.footnote).foregroundStyle(SkiffTheme.muted).padding(.leading, 40)
                } else {
                    step(1, p.text("在电脑上下载并安装派派协作 Mac 或 Windows 桌面端。",
                                   "Download and install PaiCo for Mac or Windows on your computer."))
                    if let downloadPage {
                        Link(p.text("打开官网下载页", "Open download page"), destination: downloadPage)
                            .frame(minHeight: 44).padding(.leading, 40)
                    }
                    step(2, p.text("用同一账号登录即可自动接入。打开内置工具箱。",
                                   "Sign in with the same account to connect automatically. Open the built-in toolbox."))
                }
                step(3, p.text("启用支持对话的智能体并登录。",
                               "Enable a chat-capable agent and sign in to it."))
            }
            .frame(maxWidth: 460).padding(20)
        }
        .frame(maxWidth: .infinity)
        .skiffCanvasBackground()
        .navigationTitle(server ? p.text("接入自建 Server", "Connect your server") : p.text("接入自己的电脑", "Connect your computer"))
        .navigationBarTitleDisplayMode(.inline)
    }

    private func step(_ number: Int, _ title: String) -> some View {
        HStack(alignment: .top, spacing: 12) {
            Text("\(number)").font(.callout.bold()).frame(minWidth: 28, minHeight: 28)
                .background(SkiffTheme.surface, in: Circle())
            Text(title).frame(minHeight: 28)
        }
        .accessibilityElement(children: .combine)
    }
}

struct HostWaitingView: View {
    enum Reason {
        case loading, failed
        case offline(String), needsAgent(String)
    }
    @EnvironmentObject private var p: Preferences
    let reason: Reason
    let refresh: () async throws -> Void

    var body: some View {
        Group {
            switch reason {
            case .loading:
                ProgressView(p.text("正在检查设备状态…", "Checking device status…"))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            case .failed:
                SkiffEmptyState(title: p.text("无法获取设备状态", "Couldn’t check device status"),
                                symbol: "exclamationmark.circle") { RefreshHostStatus(refresh: refresh) }
            case .offline(let host):
                SkiffEmptyState(title: p.text("等待设备上线", "Waiting for your device"),
                                subtitle: p.text("\(host) 离线，恢复在线后再创建派派。",
                                                 "You can create a Pai once \(host) is back online."),
                                symbol: "wifi.slash")
            case .needsAgent(let host):
                SkiffEmptyState(title: p.text("等待智能体就绪", "Waiting for an agent"),
                                subtitle: p.text("请在 \(host) 上启用并登录支持对话的智能体。",
                                                 "Enable a chat agent on \(host) and sign in to it."),
                                symbol: "desktopcomputer")
            }
        }
        .skiffCanvasBackground()
    }
}

struct RefreshHostStatus: View {
    @EnvironmentObject private var p: Preferences
    let refresh: () async throws -> Void
    @State private var busy = false
    @State private var refreshed: Bool?

    var body: some View {
        VStack(spacing: 8) {
            Button {
                busy = true
                Task {
                    defer { busy = false }
                    do { try await refresh(); refreshed = true }
                    catch { refreshed = false }
                }
            } label: {
                if busy {
                    ProgressView().accessibilityLabel(p.text("刷新中", "Refreshing"))
                } else {
                    Label(p.text("重试", "Retry"), systemImage: "arrow.clockwise")
                }
            }
            .buttonStyle(SkiffSecondaryButtonStyle(ghost: true)).disabled(busy)
            if let refreshed, !busy {
                Text(refreshed ? p.text("状态已刷新", "Status refreshed")
                     : p.text("刷新失败，请检查网络后重试。", "Couldn’t refresh. Check your connection and try again."))
                    .font(.footnote).foregroundStyle(refreshed ? SkiffTheme.muted : SkiffTheme.danger)
            }
        }
    }
}

@Observable final class PaiDraft {
    var name = ""
    var purpose = ""
    var avatar: String?
    var selected: String?
    var trimmed: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }
    var task: String { purpose.trimmingCharacters(in: .whitespacesAndNewlines) }
    var valid: Bool {
        !trimmed.isEmpty && trimmed.unicodeScalars.count <= 60 &&
            trimmed.rangeOfCharacter(from: .controlCharacters) == nil && !task.isEmpty
    }

    private var previous: [String: String] = [:]
    private var key = ""

    func fields(target: String) -> [String: String] {
        var fields = ["name": trimmed, "purpose": task, "host_node_id": target]
        fields["avatar"] = avatar
        if fields != previous {
            previous = fields
            key = UUID().uuidString
        }
        fields["idempotency_key"] = key
        return fields
    }
}

struct PaiDevice: Identifiable {
    let id, name: String
    let cloud, configured, available: Bool
    var priority: Int { cloud ? 0 : available ? 1 : configured ? 2 : 3 }
}

extension AppState {
    var paiDevices: [PaiDevice] {
        if preview {
            return workspace.listedDevices.filter(\.supportsAgents).map {
                PaiDevice(id: $0.id, name: $0.displayName, cloud: $0.isCloud,
                          configured: !$0.engines.isEmpty, available: $0.online && !$0.engines.isEmpty)
            }
        }
        return (hosts?.baseline?.nodes.values.compactMap { node -> PaiDevice? in
            guard node.host_attached, node.host_protocol == 1, node.owned == true else { return nil }
            return PaiDevice(id: node.node_id, name: node.displayName, cloud: node.cloud,
                             configured: node.cloud || node.configuredAgent, available: node.canHostPai)
        } ?? []).sorted { ($0.priority, $0.name, $0.id) < ($1.priority, $1.name, $1.id) }
    }
}

struct MemberCreateView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let onSaved: () -> Void
    @State var draft = PaiDraft()
    @State private var editingAvatar = false
    @State private var submitting = false
    @State private var failure: String?
    @State private var warning = false

    var body: some View {
        let devices = state.paiDevices
        let target = devices.first { $0.available && $0.id == draft.selected } ?? devices.first(where: \.available)
        let live = state.preview || state.hosts?.current != nil
        ScrollView {
            VStack(spacing: 18) {
                Button { editingAvatar = true } label: {
                    Group {
                        if draft.avatar == nil, let image = UIImage(named: "first-pai") {
                            Image(uiImage: image).resizable().scaledToFit()
                                .frame(width: 72, height: 72).scaleEffect(0.86)
                                .background(SkiffTheme.paiAvatar, in: Circle())
                        } else {
                            BotAvatar(avatarID: draft.avatar, size: 72, variant: .circle, ella: false)
                        }
                    }
                    .overlay(alignment: .bottomTrailing) {
                        Image(systemName: "camera.fill").font(.caption)
                            .foregroundStyle(.white).frame(width: 24, height: 24)
                            .background(SkiffTheme.accent, in: Circle())
                    }
                }
                .buttonStyle(.plain)
                .disabled(submitting)
                .accessibilityLabel(p.text("更换头像", "Change avatar"))
                .accessibilityIdentifier("skiff-first-pai-avatar")
                .sheet(isPresented: $editingAvatar) {
                    MemberAvatarPicker(bot: Bot(avatar: draft.avatar),
                                       owner: state.hosts?.account) { draft.avatar = $0 }
                }
                ProfileGroup {
                    TextField(p.text("派派名称", "Pai name"), text: $draft.name)
                        .accessibilityIdentifier("skiff-member-name-input")
                        .padding(.horizontal, 16).frame(minHeight: 52)
                    ProfileSeparator(inset: 16)
                    TextField(p.text("你需要它做什么", "What do you need it to do?"), text: $draft.purpose, axis: .vertical)
                        .lineLimit(3...8).padding(16)
                        .accessibilityIdentifier("skiff-member-description")
                }
                VStack(alignment: .leading, spacing: 8) {
                    Text(p.text("所属设备", "Device")).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                    ProfileGroup {
                        ForEach(devices) { device in
                            if device.id != devices.first?.id { ProfileSeparator(inset: 16) }
                            Button {
                                if !device.configured { warning = true }
                                else if device.available { draft.selected = device.id }
                            } label: {
                                HStack {
                                    Text(device.name).multilineTextAlignment(.leading)
                                    Spacer()
                                    if !device.configured {
                                        Image(systemName: "exclamationmark.triangle").foregroundStyle(SkiffTheme.amber)
                                            .accessibilityLabel(p.text("未配置智能体", "Agent not configured"))
                                    } else if !device.available {
                                        Text(p.text("暂不可用", "Unavailable")).font(.footnote).foregroundStyle(SkiffTheme.muted)
                                    } else if target?.id == device.id {
                                        Image(systemName: "checkmark").foregroundStyle(Color.accentColor)
                                    }
                                }
                                .padding(.horizontal, 16).padding(.vertical, 10).frame(minHeight: 52).contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .disabled(!live || (device.configured && !device.available))
                            .accessibilityAddTraits(target?.id == device.id ? .isSelected : [])
                        }
                    }
                    if !live || devices.isEmpty {
                        Text(!live ? p.text("正在确认设备…", "Checking devices…") : p.text("暂无可用设备", "No devices available"))
                            .font(.footnote).foregroundStyle(SkiffTheme.muted)
                    }
                }
                if let failure { Text(failure).foregroundStyle(SkiffTheme.danger).font(.footnote) }
            }
            .disabled(submitting).padding(16).frame(maxWidth: 560).frame(maxWidth: .infinity)
        }
        .scrollDismissesKeyboard(.interactively)
        .navigationTitle(p.text("新建派派", "New Pai"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel, action: onSaved).disabled(submitting)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("创建", "Create")), busy: submitting) {
                    guard let target, !submitting else { return }
                    submitting = true
                    failure = nil
                    Task {
                        defer { submitting = false }
                        do {
                            try await state.createPai(draft, target: target.id)
                            onSaved()
                        } catch is CancellationError {
                        } catch { failure = p.message(error) }
                    }
                }
                .disabled(!live || target == nil || !draft.valid || submitting || state.hosts?.submission != nil)
            }
        }
        .alert(p.text("该设备尚未配置可用智能体，请先前往设备页启用后再选择", "Enable an agent on the Devices page before selecting this device."), isPresented: $warning) {
            Button(p.text("知道了", "OK"), role: .cancel) {}
        }
        .skiffSheetNavigation(background: ProfileStyle.canvas)
        .interactiveDismissDisabled(submitting)
        .onChange(of: state.hosts?.account) { onSaved() }
    }
}

struct PaiEmptyView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var offer = false

    var body: some View {
        let hosts = state.hosts
        let empty = hosts?.current?.bots.isEmpty == true && state.workspace.bots.isEmpty &&
            hosts?.submission == nil && hosts?.pendingPai == nil && !state.isHydratingWorkspace
        CenteredPanel {
            VStack(spacing: 14) {
                if hosts?.pendingPai != nil || hosts?.submission != nil {
                    ProgressView(p.text("正在配置派派…", "Setting up your Pai…"))
                } else if empty || state.preview {
                    Text(p.text("还没有派派", "No Pais yet")).font(.headline)
                    Button(p.text("新建派派", "New Pai")) { state.newRecord = .member }
                        .frame(minHeight: 44)
                } else {
                    Text(p.text("正在确认派派状态…", "Checking Pai status…")).foregroundStyle(SkiffTheme.muted)
                }
            }
        }
        .task(id: empty) {
            guard empty else { offer = false; return }
            await Task.yield()
            if !Task.isCancelled, let hosts, !hosts.offeredCreation {
                hosts.offeredCreation = true
                offer = true
            }
        }
        .alert(p.text("现在创建一个派派吗？", "Create a Pai now?"), isPresented: $offer) {
            Button(p.text("暂不", "Not now"), role: .cancel) {}
            Button(p.text("新建派派", "New Pai")) { state.newRecord = .member }
        }
    }
}

struct HostLanding: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let hosts: HostWorkspace
    @State private var logout = false

    var body: some View {
        NavigationStack {
            Group {
                if hosts.baseline != nil {
                    HostSetup(downloadPage: state.gateway.downloadPage, extensions: state.hostExtensions)
                } else {
                    HostWaitingView(reason: hosts.readFailed && !hosts.checking ? .failed : .loading,
                                    refresh: state.refreshHosts)
                }
            }
            .safeAreaInset(edge: .bottom) {
                if hosts.baseline != nil && hosts.readFailed {
                    RefreshHostStatus(refresh: state.refreshHosts)
                }
            }
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Menu {
                        Button(p.text("退出登录", "Sign out")) { logout = true }
                    } label: { Image(systemName: "ellipsis") }
                    .accessibilityLabel(p.text("账号", "Account"))
                }
            }
            .confirmationDialog(p.text("退出登录？", "Sign out?"), isPresented: $logout) {
                Button(p.text("退出登录", "Sign out"), role: .destructive) { Task { await state.signOut() } }
            }
        }
        .id(hosts.account)
    }
}

struct PaiSetupStatus: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let bot: Bot
    let pai: HostPai

    var body: some View {
        let hosts = state.hosts
        let failed = pai.setup_status == "failed"
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                MemberAvatar(bot: bot, size: SidebarGeometry.avatarSize)
                Text(bot.name).lineLimit(1)
                Spacer()
                Menu {
                    Button(p.text("删除", "Delete"), systemImage: "trash", role: .destructive) {
                        state.memberDeletionRequest = bot
                    }
                } label: {
                    Image(systemName: "ellipsis").frame(width: 44, height: 44)
                }
                .disabled(hosts?.current == nil || hosts?.submission != nil)
                .accessibilityLabel(p.text("派派更多操作", "More Pai actions"))
            }
            if failed {
                Text(p.text("配置失败", "Setup failed")).foregroundStyle(SkiffTheme.danger)
                let reason = pai.setup_error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                Text(reason.range(of: "^[A-Z0-9_]*$", options: .regularExpression) != nil
                     ? p.text("请检查所属设备和智能体是否可用。", "Check that the device and agent are available.")
                     : reason)
                    .font(.footnote).foregroundStyle(SkiffTheme.muted)
                Button(p.text("重试配置", "Retry setup")) { Task { await state.retryPai(bot.id) } }
                    .frame(minHeight: 44)
                    .disabled(hosts?.submission != nil || hosts?.current?.nodes[pai.host_node_id]?.canHostPai != true)
            } else {
                HStack {
                    ProgressView().controlSize(.small)
                    Text(p.text("正在配置派派…", "Setting up your Pai…"))
                }.foregroundStyle(SkiffTheme.muted)
            }
        }
        .font(.subheadline)
        .frame(maxWidth: 480)
    }
}
