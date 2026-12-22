import SwiftUI

/// The same choices appear on first sign-in and when adding another device.
struct HostSetup: View {
    @EnvironmentObject private var p: Preferences
    var addingDevice = false
    let downloadPage: URL?
    let refresh: () async throws -> Void
    var extensions: HostExtensions? = nil

    var body: some View {
        CenteredPanel {
            VStack(spacing: 20) {
                if !addingDevice {
                    SkiffMark()
                    Text(p.text("派派在哪里运行？", "Where will your Pai run?"))
                        .font(.title2.bold()).accessibilityAddTraits(.isHeader)
                    Text(p.text("接入一台设备，就能在这里与派派对话。", "Connect a device to chat with your Pai here."))
                        .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                }
                ProfileGroup {
                    choice(.computer, "laptopcomputer", p.text("自己的电脑", "Your computer"), "Mac · Windows")
                    ProfileSeparator(inset: 56)
                    choice(.server, "server.rack", p.text("自建 Server", "Your own server"),
                           p.text("Linux、NAS 或家用主机", "Linux, NAS or home server"))
                    extensions?.view(.acquire)
                }
                RefreshHostStatus(refresh: refresh)
            }
            .frame(maxWidth: 460)
        }
        .background(ProfileStyle.canvas)
        .navigationTitle(addingDevice ? p.text("添加设备", "Add device") : "")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func choice(_ kind: HostGuide.Kind, _ symbol: String, _ name: String, _ detail: String) -> some View {
        NavigationLink {
            HostGuide(kind: kind, downloadPage: downloadPage, refresh: refresh)
        } label: {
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
        .buttonStyle(.plain)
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
                    step(2, p.text("在终端登录同一个派派协作账号。", "Sign in to the same PaiCo account in the terminal."))
                } else {
                    step(1, p.text("在电脑上下载并安装派派协作 Mac 或 Windows 桌面端。",
                                   "Download and install PaiCo for Mac or Windows on your computer."))
                    if let downloadPage {
                        Link(p.text("打开官网下载页", "Open download page"), destination: downloadPage)
                            .frame(minHeight: 44).padding(.leading, 40)
                    }
                    step(2, p.text("登录同一个派派协作账号，在内置工具箱安装智能体。",
                                   "Sign in to the same PaiCo account and install an agent from the built-in toolbox."))
                }
                step(3, p.text("在主机上配置并登录智能体，等智能体就绪后回来刷新状态。",
                               "Sign in to your agent on that computer. When it’s ready, come back here and refresh."))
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
                                subtitle: p.text("请在 \(host) 上启用并登录一个智能体。",
                                                 "Enable an agent on \(host) and sign in to it."),
                                symbol: "desktopcomputer") { RefreshHostStatus(refresh: refresh) }
            }
        }
        .skiffCanvasBackground()
    }
}

private struct RefreshHostStatus: View {
    @EnvironmentObject private var p: Preferences
    let refresh: () async throws -> Void
    @State private var busy = false
    @State private var refreshed: Bool?

    var body: some View {
        VStack(spacing: 8) {
            Button { busy = true } label: {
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
        .task(id: busy) {
            guard busy else { return }
            defer { busy = false }
            do {
                try await refresh()
                if !Task.isCancelled { refreshed = true }
            } catch {
                if !Task.isCancelled { refreshed = false }
            }
        }
    }
}

/// The owner keeps this draft while reconciling a pending creation and discards it on account or device change.
@Observable final class FirstPaiDraft {
    var name = "" { didSet { rejected = false } }
    private(set) var pending = false
    private(set) var rejected = false
    var trimmed: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    func submit(_ create: (String) -> Void) {
        guard !pending, !trimmed.isEmpty else { return }
        rejected = false
        pending = true
        create(trimmed)
    }

    func creationRejected() {
        pending = false
        rejected = true
    }
}

struct FirstPaiForm: View {
    @EnvironmentObject private var p: Preferences
    @FocusState private var focused: Bool
    @Bindable var draft: FirstPaiDraft
    let host: String
    let create: (String) -> Void

    var body: some View {
        CenteredPanel {
            VStack(spacing: 18) {
                SkiffMark()
                Text(p.text("给你的第一个派派取名", "Name your first Pai"))
                    .font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text(p.text("来自 \(host) · 全能助理", "From \(host) · General assistant"))
                    .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                SkiffTextField(placeholder: p.text("输入名字", "Enter a name"), text: $draft.name, isFocused: focused)
                    .focused($focused).disabled(draft.pending).multilineTextAlignment(.leading)
                    .accessibilityLabel(p.text("派派名称", "Pai name"))
                    .submitLabel(.done).onSubmit { draft.submit(create) }
                if draft.rejected {
                    Text(p.text("未能创建派派，请重试。", "Couldn’t create your Pai. Try again."))
                        .font(.footnote).foregroundStyle(SkiffTheme.danger)
                }
                SkiffPrimaryButton(title: p.text("创建派派", "Create Pai"), busy: draft.pending, fullWidth: true) {
                    draft.submit(create)
                }
                .disabled(draft.pending || draft.trimmed.isEmpty)
            }
            .frame(maxWidth: 420)
        }
        .skiffCanvasBackground()
    }
}
