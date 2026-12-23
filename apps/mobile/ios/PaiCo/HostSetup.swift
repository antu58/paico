import SwiftUI

struct HostSetup: View {
    @EnvironmentObject private var p: Preferences
    let downloadPage: URL?
    let refresh: () async throws -> Void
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
                RefreshHostStatus(refresh: refresh)
            }
            .frame(maxWidth: 460)
        }
        .background(ProfileStyle.canvas)
        .navigationTitle("")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func choice(_ kind: HostGuide.Kind, _ symbol: String, _ name: String, _ detail: String) -> some View {
        NavigationLink {
            HostGuide(kind: kind, downloadPage: downloadPage, refresh: refresh)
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
    let refresh: () async throws -> Void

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
                step(3, p.text("启用支持对话的智能体并登录，等它就绪后回来刷新状态。",
                               "Enable a chat-capable agent and sign in to it. When it’s ready, come back here and refresh."))
                RefreshHostStatus(refresh: refresh).frame(maxWidth: .infinity)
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
                                symbol: "wifi.slash") { RefreshHostStatus(refresh: refresh) }
            case .needsAgent(let host):
                SkiffEmptyState(title: p.text("等待智能体就绪", "Waiting for an agent"),
                                subtitle: p.text("请在 \(host) 上启用并登录支持对话的智能体。",
                                                 "Enable a chat agent on \(host) and sign in to it."),
                                symbol: "desktopcomputer") { RefreshHostStatus(refresh: refresh) }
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
                    Label(p.text("刷新状态", "Refresh status"), systemImage: "arrow.clockwise")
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

/// The owner keeps this draft while reconciling a pending creation and discards it on account or device change.
@Observable final class FirstPaiDraft {
    var avatar: String?

    func fields(target: String) -> [String: Any] {
        var fields: [String: Any] = ["name": trimmed, "host_node_id": target]
        if let avatar { fields["avatar"] = avatar }
        return fields
    }

    var name = "" { didSet { rejected = false } }
    private(set) var pending = false
    private var started = false

    func begin(_ value: String) -> Bool {
        guard pending, !started, value == trimmed else { return false }
        started = true
        return true
    }

    private(set) var rejected = false
    var trimmed: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    func submit(_ create: (String) -> Void) {
        guard !pending, !trimmed.isEmpty else { return }
        guard trimmed.unicodeScalars.count <= 60, trimmed.rangeOfCharacter(from: .controlCharacters) == nil else {
            rejected = true
            return
        }
        rejected = false
        pending = true
        create(trimmed)
    }

    private(set) var agentUnavailable = false

    func creationRejected(agentUnavailable: Bool = false) {
        self.agentUnavailable = agentUnavailable
        started = false
        pending = false
        rejected = true
    }
}

struct FirstPaiForm: View {
    @EnvironmentObject private var p: Preferences
    @FocusState private var focused: Bool
    @EnvironmentObject private var state: AppState
    @State private var editingAvatar = false
    @Bindable var draft: FirstPaiDraft
    let host: String
    let create: (String) -> Void
    var confirm: (() async throws -> Void)?

    var body: some View {
        CenteredPanel {
            VStack(spacing: 18) {
                Button { focused = false; editingAvatar = true } label: {
                    Group {
                        if draft.avatar == nil, let image = UIImage(named: "first-pai") {
                            Image(uiImage: image).resizable().scaledToFit()
                                .frame(width: 72, height: 72).scaleEffect(0.86)
                                .background(SkiffTheme.paiAvatar, in: Circle())
                        } else {
                            BotAvatar(avatarID: draft.avatar, size: 72, variant: .circle, ella: true)
                        }
                    }
                    .overlay(alignment: .bottomTrailing) {
                        Image(systemName: "camera.fill").font(.caption)
                            .foregroundStyle(.white).frame(width: 24, height: 24)
                            .background(SkiffTheme.accent, in: Circle())
                    }
                }
                .buttonStyle(.plain)
                .disabled(draft.pending)
                .accessibilityLabel(p.text("更换头像", "Change avatar"))
                .accessibilityIdentifier("skiff-first-pai-avatar")
                .sheet(isPresented: $editingAvatar) {
                    MemberAvatarPicker(bot: Bot(kind: .secretary, avatar: draft.avatar),
                                       owner: state.hosts?.account) { draft.avatar = $0 }
                }
                Text(p.text("给你的第一个派派取名", "Name your first Pai"))
                    .font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text(p.text("来自 \(host) · 全能助理", "From \(host) · General assistant"))
                    .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                SkiffTextField(placeholder: p.text("输入名字", "Enter a name"), text: $draft.name, isFocused: focused)
                    .focused($focused).disabled(draft.pending).multilineTextAlignment(.leading)
                    .accessibilityLabel(p.text("派派名称", "Pai name"))
                    .submitLabel(.done).onSubmit { draft.submit(create) }
                if draft.rejected {
                    Text(draft.agentUnavailable
                         ? p.text("请在设备上启用并登录支持对话的智能体。", "Enable a chat agent and sign in on the device.")
                         : p.text("未能创建派派，请重试。", "Couldn’t create your Pai. Try again."))
                        .font(.footnote).foregroundStyle(SkiffTheme.danger)
                }
                if draft.pending, let confirm {
                    Text(p.text("正在确认创建结果…", "Checking creation status…")).font(.subheadline)
                    RefreshHostStatus(refresh: confirm)
                } else {
                    SkiffPrimaryButton(title: p.text("创建派派", "Create Pai"), busy: draft.pending, fullWidth: true) {
                        draft.submit(create)
                    }
                    .disabled(draft.pending || draft.trimmed.isEmpty)
                }
            }
            .frame(maxWidth: 420)
        }
        .skiffCanvasBackground()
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
                if let snapshot = hosts.current {
                    if snapshot.onboarding.stage == .host_required {
                        HostSetup(downloadPage: state.gateway.downloadPage, refresh: state.refreshHosts,
                                  extensions: state.hostExtensions)
                    } else {
                        first(snapshot)
                    }
                } else {
                    HostWaitingView(reason: hosts.checking || state.busy || state.loading ? .loading : .failed,
                                    refresh: state.refreshHosts)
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

    @ViewBuilder private func first(_ snapshot: HostSnapshot) -> some View {
        let setup = snapshot.onboarding
        let targets = setup.ready_host_node_ids.compactMap { snapshot.nodes[$0] }
        let selected = hosts.selectedHost.flatMap { target in targets.first { $0.node_id == target } }
        if hosts.firstDraft.pending, let id = hosts.selectedHost {
            form(id, snapshot.nodes[id]?.displayName ?? id)
        } else if setup.can_create_first, let node = selected ?? (targets.count == 1 ? targets.first : nil) {
            form(node.node_id, node.displayName)
                .toolbar {
                    if targets.count > 1 {
                        ToolbarItem(placement: .topBarLeading) {
                            Button(p.text("更换设备", "Change device")) {
                                hosts.cancelAcquisition()
                                hosts.selectedHost = nil
                                hosts.firstDraft = FirstPaiDraft()
                            }
                        }
                    }
                }
        } else if setup.can_create_first {
            List(targets, id: \.node_id) { device in
                Button(device.displayName) {
                    hosts.firstDraft = FirstPaiDraft()
                    hosts.cancelAcquisition()
                    hosts.selectedHost = device.node_id
                }
            }
            .navigationTitle(p.text("选择设备", "Choose a device"))
        } else if let device = setup.setup_host_node_id.flatMap({ snapshot.nodes[$0] }) {
            HostWaitingView(reason: device.online ? .needsAgent(device.displayName) : .offline(device.displayName),
                            refresh: state.refreshHosts)
        } else {
            HostWaitingView(reason: .failed, refresh: state.refreshHosts)
        }
    }

    private func form(_ id: String, _ name: String) -> some View {
        let draft = hosts.firstDraft
        return FirstPaiForm(draft: draft, host: name, create: { entered in
            hosts.selectedHost = id
            Task { await state.createFirstPai(name: entered, target: id, draft: draft) }
        }, confirm: state.refreshHosts)
        .id(id)
    }
}
