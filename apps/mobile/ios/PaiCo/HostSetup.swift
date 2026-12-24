import SwiftUI

struct HostSetup: View {
    @EnvironmentObject private var p: Preferences
    let downloadPage: URL?
    var extensions: HostExtensions? = nil
    var close: (() -> Void)?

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
        .navigationTitle(p.text("添加设备", "Add device"))
        .navigationBarTitleDisplayMode(.inline)
    }

    private func choice(_ kind: HostGuide.Kind, _ symbol: String, _ name: String, _ detail: String) -> some View {
        NavigationLink {
            HostGuide(kind: kind, downloadPage: downloadPage, close: close)
        } label: {
            HostChoiceLabel(symbol: symbol, name: name, detail: detail)
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier(kind == .computer ? "skiff-guide-computer" : "skiff-guide-server")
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

    var close: (() -> Void)?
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
        .toolbar {
            if let close {
                ToolbarItem(placement: .topBarTrailing) {
                    SkiffSheetButton(.close, action: close)
                        .accessibilityIdentifier("skiff-guide-close")
                }
            }
        }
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
    var onCancel: (() -> Void)?
    @State var draft = PaiDraft()
    @State private var editingAvatar = false
    @State private var submitting = false
    @State private var failure: String?
    @State private var warning = false

    var body: some View {
        let devices = state.paiDevices
        let target = devices.first { $0.available && $0.id == draft.selected } ?? devices.first(where: \.available)
        let current = state.hosts?.deviceDisplay
        let live = state.preview || current != nil
        let authorized = state.preview || target.map { current?.nodes[$0.id]?.canHostPai == true } == true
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
                    if !live {
                        Text(p.text("设备连接恢复后即可创建。", "You can create a Pai when the connection returns."))
                            .font(.footnote).foregroundStyle(SkiffTheme.muted)
                    }
                    if target == nil && onCancel == nil {
                        NavigationLink(p.text("添加设备", "Add device")) {
                            HostSetup(downloadPage: state.gateway.downloadPage, extensions: state.hostExtensions)
                        }
                        .frame(minHeight: 44)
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
                if let onCancel {
                    SkiffSheetButton(.close, action: onCancel).accessibilityIdentifier("skiff-guide-close")
                } else {
                    SkiffSheetButton(.cancel, action: onSaved).disabled(submitting)
                }
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("创建", "Create")), busy: submitting) {
                    guard let target, !submitting, state.preview || state.hosts?.current?.nodes[target.id]?.canHostPai == true else { return }
                    let owner = state.hosts?.account
                    submitting = true
                    failure = nil
                    Task {
                        defer { submitting = false }
                        guard owner == state.hosts?.account, onCancel == nil || state.newRecord == .guide else { return }
                        do {
                            try await state.createPai(draft, target: target.id)
                            onSaved()
                        } catch is CancellationError {
                        } catch { failure = p.message(error) }
                    }
                }
                .disabled(!authorized || target == nil || !draft.valid || submitting || state.hosts?.submission != nil)
            }
        }
        .alert(p.text("该设备尚未配置可用智能体，请先前往设备页启用后再选择", "Enable an agent on the Devices page before selecting this device."), isPresented: $warning) {
            Button(p.text("知道了", "OK"), role: .cancel) {}
        }
        .skiffSheetNavigation(background: ProfileStyle.canvas)
        .interactiveDismissDisabled(submitting && onCancel == nil)
        .onChange(of: state.hosts?.account) { onSaved() }
    }
}

struct PaiEmptyView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    var body: some View {
        if state.hosts?.pendingPai != nil || state.hosts?.submission != nil {
            ProgressView(p.text("正在配置派派…", "Setting up your Pai…"))
        } else {
            let needsDevice = !state.paiDevices.contains(where: \.available)
            RiverEmptyState(scene: .call, title: p.text("还没有派派", "No Pais yet"),
                            subtitle: needsDevice ? p.text("接入设备后即可创建派派。", "Connect a device to create a Pai.") : nil,
                            actionTitle: needsDevice ? p.text("添加设备", "Add device") : p.text("新建派派", "New Pai")) {
                state.newRecord = needsDevice ? .device : .member
            }
        }
    }
}

struct HostLanding: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let guided: Bool
    let close: () -> Void

    var body: some View {
        let step = guided ? state.hosts?.guideStep : .devices
        if step == .create {
            MemberCreateView(onSaved: {}, onCancel: close)
        } else {
            NavigationStack {
                Group {
                    if step == .invitation {
                        invitation
                    } else {
                        HostSetup(downloadPage: state.gateway.downloadPage, extensions: state.hostExtensions, close: close)
                    }
                }
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button(p.text("暂不", "Not now"), action: close)
                            .accessibilityIdentifier("skiff-guide-skip")
                    }
                }
            }
            .id(step)
            .safeAreaInset(edge: .bottom) {
                status.font(.footnote).foregroundStyle(SkiffTheme.muted)
                    .multilineTextAlignment(.center).padding(.horizontal, 16).padding(.bottom, 8)
            }
        }
    }

    private var invitation: some View {
        CenteredPanel {
            VStack(spacing: 18) {
                if let image = UIImage(named: "first-pai") {
                    Image(uiImage: image).resizable().scaledToFit().frame(width: 84, height: 84).scaleEffect(0.86)
                        .background(SkiffTheme.paiAvatar, in: Circle()).accessibilityHidden(true)
                }
                Text(p.text("创建你的第一位派派", "Create your first Pai"))
                    .font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text(p.text("给派派取个名字，告诉它你想做什么。", "Give your Pai a name and tell it what you need."))
                    .foregroundStyle(SkiffTheme.muted)
                SkiffPrimaryButton(title: p.text("新建派派", "New Pai")) { state.hosts?.acceptInvitation() }
                    .accessibilityIdentifier("skiff-guide-create")
            }
            .multilineTextAlignment(.center)
        }
        .background(ProfileStyle.canvas)
        .navigationTitle(p.text("使用教学", "Getting started"))
        .navigationBarTitleDisplayMode(.inline)
    }

    @ViewBuilder private var status: some View {
        if let hosts = state.hosts {
            if hosts.deviceDisplay == nil && (hosts.readFailed || state.networkAvailable == false) {
                Text(p.text("连接恢复后将继续。", "Setup will continue when you reconnect."))
            } else if hosts.waitingForAcquisition {
                ProgressView(p.text("正在连接设备…", "Connecting device…"))
            } else if guided, hosts.guideStep == .devices, let device = state.paiDevices.first {
                Text(p.text("请确认「\(device.name)」在线，并启用支持对话的智能体后登录。",
                            "Check that \(device.name) is online. Enable a chat agent and sign in to it."))
            }
        }
    }
}

struct PaiSetupStatus: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let bot: Bot

    var body: some View {
        let hosts = state.hosts
        CenteredPanel {
            VStack(spacing: 12) {
                MemberAvatar(bot: bot, size: 64, variant: .circle).accessibilityHidden(true)
                Text(bot.name).font(.headline).foregroundStyle(SkiffTheme.ink)
                if let pai = hosts?.setupFailure(bot.id) {
                    Text(p.text("配置失败", "Setup failed")).foregroundStyle(SkiffTheme.danger)
                    let reason = pai.setup_error?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
                    Text(reason.range(of: "^[A-Z0-9_]*$", options: .regularExpression) != nil
                         ? p.text("请检查所属设备和智能体是否可用。", "Check that the device and agent are available.")
                         : reason)
                        .font(.footnote).foregroundStyle(SkiffTheme.muted)
                    Button(p.text("重试配置", "Retry setup")) { Task { await state.retryPai(bot.id) } }
                        .buttonStyle(SkiffSecondaryButtonStyle())
                        .disabled(hosts?.deviceDisplay?.nodes[pai.host_node_id]?.canHostPai != true)
                    Button(p.text("删除派派", "Delete Pai"), role: .destructive) {
                        state.memberDeletionRequest = bot
                    }
                    .buttonStyle(SkiffDangerButtonStyle(solid: false))
                    .onDisappear {
                        if state.memberDeletionRequest?.id == bot.id { state.memberDeletionRequest = nil }
                    }
                } else {
                    HStack {
                        ProgressView().controlSize(.small)
                        Text(p.text("正在配置派派…", "Setting up your Pai…"))
                    }.foregroundStyle(SkiffTheme.muted)
                }
            }
            .font(.subheadline)
            .frame(maxWidth: 480)
            .disabled(state.busy || state.deletingBotIDs.contains(bot.id))
        }
    }
}
