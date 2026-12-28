import SwiftUI
import UniformTypeIdentifiers

@MainActor @Observable final class MessageResourceControls {
    var fullScreen = false { didSet { mount() } }
    var surface: CanvasSurface?
    @ObservationIgnored weak var inlineSlot: UIView?
    @ObservationIgnored weak var overlaySlot: UIView?

    // SwiftUI may update the disappearing overlay after the inline view has returned.
    // Only the selected slot can ever acquire the native controls.
    func mount() {
        guard let view = surface?.view, let slot = fullScreen ? overlaySlot : inlineSlot,
              view.superview !== slot else { return }
        view.removeFromSuperview()
        view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.frame = slot.bounds
        slot.addSubview(view)
    }

    var readCanvas: Task<Void, Never>?
    var original = false
    var conflict = false
    var panelHeight: CGFloat = 176
    var zoom = PreviewZoom()
    var version: Int?
    var errors = [String: String]()
    var fileTypes: [String: String]?
    var filePreview: FilePreview?
    var preview: ResourcePreview?
    var previewKey: String?
    var downloads: [MessageResource.Item] = []
    var confirming: MessageResource?
    var work: Task<Void, Never>?

    func stopCanvas() {
        readCanvas?.cancel()
        readCanvas = nil
        if surface != nil { fullScreen = false }
        surface?.close()
        surface = nil
    }

    func stop() {
        stopCanvas()
        filePreview?.stop()
        filePreview = nil
        work?.cancel()
        work = nil
        confirming = nil
        downloads = []
        preview = nil
        previewKey = nil
        fullScreen = false
        zoom = PreviewZoom()
    }

    func read(_ items: [MessageResource.Item], card: MessageResource, state: AppState,
              sessionID: String, owner: UUID, folder: URL? = nil) {
        if folder == nil { stop() } else { work?.cancel() }
        guard folder != nil || card.kind == .artifact else { return }
        work = Task {
            defer { if !Task.isCancelled { work = nil } }
            let scoped = folder?.startAccessingSecurityScopedResource() == true
            defer { if scoped { folder?.stopAccessingSecurityScopedResource() } }
            @MainActor func active() -> Bool {
                !Task.isCancelled && state.isCurrent(card, sessionID, owner)
            }
            var failed = 0
            for item in items {
                guard active() else { return }
                errors[item.key] = nil
                do {
                    if folder == nil && item.size_bytes > 1_048_576 { throw SkiffError.http(413, "TOO_LARGE") }
                    let data = try await state.auth.resource(card, item: item, active: active)
                    guard active() else { return }
                    if let host = state.canvasHost as? CoreCanvasHost, let digest = host.digests[card.id],
                       item.version == card.versions?.last?.version, CanvasDocument.sha(data) != digest {
                        host.revoke(card.id)
                        throw SkiffError.invalidResponse
                    }
                    if let folder {
                        try item.save(data, in: folder)
                    } else {
                        preview = try ResourcePreview(data: data)
                        previewKey = item.key
                    }
                } catch {
                    guard active() else { return }
                    failed += 1
                    errors[item.key] = Self.code(error)
                }
            }
            if active(), folder != nil {
                let saved = items.count - failed
                state.showLocalToast(zh: failed > 0 ? "已保存 \(saved) 项，\(failed) 项失败" : "已保存 \(saved) 项",
                                     en: failed > 0 ? "\(saved) saved, \(failed) failed" : "\(saved) saved",
                                     resourceType: "message", resourceID: card.id, error: failed > 0)
            }
        }
    }

    static func code(_ error: Error) -> String {
        if case SkiffError.http(403, "") = error { return "ACCESS_REVOKED" }
        if case SkiffError.http(_, let code) = error { return code }
        if case SkiffError.expired = error { return "ACCESS_REVOKED" }
        return ""
    }
}

extension AppState {
    func isCurrent(_ card: MessageResource, _ sessionID: String, _ owner: UUID) -> Bool {
        !preview && session != nil && draftGeneration == owner &&
            conversations.first(where: { $0.id == sessionID })?.messages.first(where: { $0.id == card.id })?.resource == card
    }

    func actOnResource(_ action: MessageResource.Action, card: MessageResource, sessionID: String, owner: UUID) async throws {
        let key = [owner.uuidString, sessionID, card.id]
        func active() -> Bool { !Task.isCancelled && isCurrent(card, sessionID, owner) }
        guard active(), card.actions.contains(action), resourceActions.insert(key).inserted else { return }
        defer { resourceActions.remove(key) }
        let data: Data
        var conflict: String?
        do {
            data = try await auth.resource(card, action: action, active: active)
        } catch SkiffError.http(409, let code) {
            guard active() else { return }
            conflict = code.isEmpty ? "CONFLICT" : code
            data = try await auth.resource(card, active: active)
        }
        let next = try JSONDecoder().decode(MessageResource.self, from: data)
        guard next.valid(for: card.id), next.kind == .transfer else { throw SkiffError.invalidResponse }
        if let conflict, next.rev <= card.rev { throw SkiffError.http(409, conflict) }
        guard next.rev > card.rev else { throw SkiffError.invalidResponse }
        guard owner == draftGeneration, session != nil, !Task.isCancelled,
              let i = conversations.firstIndex(where: { $0.id == sessionID }),
              let j = conversations[i].messages.firstIndex(where: { $0.id == card.id }),
              let current = conversations[i].messages[j].resource, current.rev < next.rev else { return }
        conversations[i].messages[j].resource_card = next
        if let conflict {
            let message = resourceError(conflict)
            showLocalToast(zh: message.zh, en: message.en, resourceType: "message", resourceID: card.id,
                           error: conflict != "CONFLICT", informational: conflict == "CONFLICT")
        }
    }
}

struct MessageResourceView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let sessionID: String
    let card: MessageResource
    let owner: UUID
    var bodyText: String? = nil
    let pause: () -> Void
    @State var controls = MessageResourceControls()
    @State private var sourceHeight: CGFloat = 144

    private var rows: [MessageResource.Item] { card.visibleItems }
    private var move: Bool { card.operation == "move" }
    private var target: String { card.target_name ?? "" }
    private var working: Bool { controls.work != nil }

    private var inline: Bool {
        card.kind == .artifact && controls.version == nil && state.canvasHost != nil &&
            card.versions?.last?.canvas?.mode == "standalone"
    }

    var body: some View {
        if card.kind == .artifact, card.status == .cleared, let item = card.versions?.last {
            ClearedFile(name: item.name)
        } else if card.kind == .files {
            ForEach((card.items ?? []).filter { $0.status == .cleared }, id: \.key) { item in
                ClearedFile(name: item.name, image: item.mime_type.hasPrefix("image/"))
            }
            if !rows.isEmpty { available }
        } else { available }
    }

    private var available: some View {
        VStack(alignment: .leading, spacing: 4) {
            Group {
                switch card.kind {
                case .files: files
                case .transfer: transfer
                case .artifact: artifact
                }
            }.disabled(working)
            if working {
                HStack {
                    ProgressView().controlSize(.small)
                    if card.kind != .transfer {
                        Button(p.text("取消", "Cancel")) { controls.stop() }.frame(minHeight: 44)
                    }
                }
            }
        }
        .font(.subheadline)
        .foregroundStyle(LinearStyle.ink)
        .padding(.horizontal, inline ? 0 : 12).padding(.vertical, inline ? 0 : 6)
        .frame(maxWidth: inline ? .infinity : 620, alignment: .leading)
        .background(inline ? Color.clear : LinearStyle.card, in: RoundedRectangle(cornerRadius: 12))
        .onAppear { attach() }
        .onDisappear {
            (state.canvasHost as? CoreCanvasHost)?.detach(card.id, controls)
            controls.stop()
        }
        .onChange(of: state.canvasHost.map(ObjectIdentifier.init)) {
            if card.kind == .artifact { controls.stopCanvas(); attach() }
        }
        .onChange(of: state.draftGeneration) { controls.stop() }
        .onChange(of: card.rev) {
            controls.stop()
            controls.fileTypes = nil
            controls.errors = [:]
            controls.version = nil
            controls.original = false
            attach()
        }
        .fileImporter(isPresented: Binding(get: { !controls.downloads.isEmpty }, set: { _ in }),
                      allowedContentTypes: [.folder], allowsMultipleSelection: false) { result in
            let items = controls.downloads
            controls.downloads = []
            guard !items.isEmpty, state.isCurrent(card, sessionID, owner) else { return }
            guard case .success(let folders) = result, let folder = folders.first else {
                state.showLocalToast(zh: "无法访问所选目录", en: "Could not access this folder", resourceType: "message", resourceID: card.id, error: true)
                return
            }
            controls.read(items, card: card, state: state, sessionID: sessionID, owner: owner, folder: folder)
        } onCancellation: {
            controls.downloads = []
        }
        .alert(p.text("确认移动？", "Move files?"), isPresented: Binding(
            get: { controls.confirming != nil }, set: { if !$0 { controls.confirming = nil } }
        ), presenting: controls.confirming) { pending in
            Button(p.text("移动", "Move"), role: .destructive) { perform(.confirm, pending) }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { pending in
            let count = pending.visibleItems.count
            let name = pending.target_name ?? ""
            Text(p.text("将 \(count) 项移到 \(name) 的接收目录，逐项校验成功后删除对应源文件。",
                        "Move \(count) to the receiving folder on \(name)? Each source file will be deleted after verification."))
        }
    }

    private func attach() {
        guard card.kind == .artifact, !controls.original, controls.surface == nil, controls.version == nil, controls.preview == nil,
              let host = state.canvasHost, state.draftGeneration == owner,
              let account = state.workspace.account?.user_id,
              host.state.scope == .init(account: account, session: sessionID),
              let row = state.conversations.first(where: { $0.id == sessionID })?.messages.first(where: { $0.id == card.id }),
              row.resource == card else { return }
        if let core = host as? CoreCanvasHost {
            core.load(card.id, controls)
        } else { controls.surface = host.attach(row) }
    }

    private func offline(_ item: MessageResource.Item) -> Bool {
        state.deviceWorkspace.nodes.first { $0.id == item.node_id }?.online == false
    }

    private var files: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(rows, id: \.key) { item in
                let kind = controls.fileKind(item)
                let unavailable = state.networkAvailable == false || offline(item)
                HStack(spacing: 8) {
                    Image(systemName: kind?.symbol ?? "doc").font(.title3)
                        .foregroundStyle(LinearStyle.muted).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        Text(verbatim: item.name).fontWeight(.medium).lineLimit(1).truncationMode(.middle)
                        caption(size(item.size_bytes) + " · " + (item.device_name ?? ""))
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    HStack(spacing: 0) {
                        if kind != nil {
                            icon(p.text("预览", "Preview"), "eye", item) {
                                pause()
                                controls.openFile(item, card: card, state: state, sessionID: sessionID, owner: owner)
                            }
                        }
                        icon(p.text("下载", "Download"), "arrow.down.to.line", item) { controls.downloads = [item] }
                    }.disabled(unavailable)
                }
                if unavailable { errorLabel("NODE_OFFLINE") }
                else if let code = controls.errors[item.key] { errorLabel(code) }
            }
            if rows.count > 1 {
                actionButton(p.text("全部下载", "Download all")) { controls.downloads = rows }
                    .disabled(state.networkAvailable == false)
            }
        }
        .task(id: state.activeConversation == sessionID && state.networkAvailable != false ? card.rev : nil) {
            await controls.refreshFiles(card, state: state, sessionID: sessionID, owner: owner)
        }
        .background {
            if let file = controls.filePreview {
                ResourceViewer(title: file.item.name, preview: nil, zoom: $controls.zoom, file: file) {
                    controls.stop()
                }
                .onChange(of: file.issue) { _, issue in
                    if let issue {
                        if state.activeConversation != sessionID || state.draftGeneration != owner || state.session == nil {
                            controls.stop()
                        } else { file.stop(issue) }
                    }
                }
            }
        }
    }

    private var artifact: some View {
        let versions = card.versions ?? []
        return VStack(alignment: .leading, spacing: 0) {
            if let item = versions.first(where: { $0.version == controls.version }) ?? versions.last {
                if !inline {
                    HStack(spacing: 8) {
                        Image(systemName: "doc.text").font(.system(size: 17)).foregroundStyle(LinearStyle.muted)
                            .accessibilityHidden(true)
                        VStack(alignment: .leading, spacing: 2) {
                            if !card.title.isEmpty, card.title != bodyText, card.title != item.name {
                                Text(verbatim: card.title).fontWeight(.medium).lineLimit(2)
                            }
                            Text(verbatim: item.name).lineLimit(1).truncationMode(.middle)
                        }
                        Spacer(minLength: 0)
                        versionMenu(item, versions)
                    }
                }
                if controls.conflict {
                    actionButton(p.text("载入其他设备的修改", "Load changes from other device")) {
                        controls.stop()
                        controls.original = false
                        controls.conflict = false
                        attach()
                    }
                }
                artifactPreview(item)
            }
        }
    }

    private func versionMenu(_ item: MessageResource.Item, _ versions: [MessageResource.Item]) -> some View {
        Menu {
            ForEach(versions.reversed(), id: \.key) { version in
                Button("v" + version.key) {
                    guard version != item else { return }
                    let showingSource = controls.preview != nil
                    controls.stop()
                    controls.original = false
                    controls.conflict = false
                    controls.version = version == versions.last ? nil : version.version
                    if controls.version == nil && version.canvas != nil { attach() }
                    else if showingSource || version.mime_type != "text/html" { preview(version) }
                }
            }
        } label: {
            HStack(spacing: 4) {
                Text("v" + item.key)
                if versions.count > 1 { Image(systemName: "chevron.down").font(.system(size: 12)) }
            }.foregroundStyle(LinearStyle.muted).frame(minWidth: 44, minHeight: 44)
        }.disabled(versions.count == 1).fixedSize()
    }

    private func caption(_ text: String) -> some View {
        Text(verbatim: text).font(.caption).foregroundStyle(LinearStyle.muted)
    }

    @ViewBuilder private func artifactPreview(_ item: MessageResource.Item) -> some View {
        let surface = controls.surface.flatMap { $0.lease.version == item.version ? $0 : nil }
        let content = controls.previewKey == item.key ? controls.preview : nil
        let html = item.mime_type == "text/html"
        let canAttach = item.canvas != nil && controls.version == nil && state.canvasHost != nil
        let title = !card.title.isEmpty && card.title != item.name ? card.title : p.text("预览", "Preview")
        HStack(spacing: 0) {
            if inline {
                Text(verbatim: title).font(.subheadline.weight(.medium)).lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                if let versions = card.versions, versions.count > 1 { versionMenu(item, versions) }
            } else {
                caption(size(item.size_bytes))
                Spacer(minLength: 0)
            }
            if surface == nil && canAttach && (controls.original || content != nil) {
                icon(p.text("返回预览", "Back to preview"), "eye", item) {
                    controls.stop()
                    controls.original = false
                    attach()
                }
            }
            if content == nil {
                icon(html ? p.text("查看源码", "View source") : p.text("预览", "Preview"),
                     html ? "chevron.left.forwardslash.chevron.right" : "eye", item) {
                    controls.original = true
                    preview(item)
                }
            }
            icon(p.text("下载", "Download"), "arrow.down.to.line", item) { controls.downloads = [item] }
            if surface != nil || content != nil {
                icon(p.text("全屏", "Full screen"), "arrow.up.left.and.arrow.down.right", item) {
                    pause()
                    controls.fullScreen = true
                }
                if !inline {
                    icon(p.text("关闭预览", "Close preview"), "xmark", item) {
                        controls.original = true
                        controls.stop()
                    }
                }
            }
        }
        if let code = controls.errors[item.key] { errorLabel(code) }
        if let surface {
            if surface.mode == "snapshot" { caption(p.text("网页快照", "Page snapshot")) }
            CanvasMount(controls: controls, overlay: false).id(ObjectIdentifier(surface.view))
                .frame(height: (surface as? CanvasPanel)?.pageHeight ?? controls.panelHeight)
                .background {
                    if controls.fullScreen {
                        ResourceViewer(title: inline ? title : item.name, preview: nil, hosted: controls, zoom: $controls.zoom) {
                            controls.fullScreen = false
                        }
                    }
                }
        } else if let content {
            VStack(alignment: .leading, spacing: 2) {
                switch content {
                case .source(let text):
                    caption(p.text("只读源码", "Read-only source"))
                    ScrollView {
                        Text(verbatim: text).font(.caption.monospaced()).textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { sourceHeight = $0 }
                    }.frame(height: min(264, sourceHeight))
                case .image(let image):
                    Image(decorative: image, scale: 1).resizable().scaledToFit().frame(maxHeight: 264)
                        .onTapGesture { pause(); controls.fullScreen = true }
                }
            }.background {
                if controls.fullScreen {
                    ResourceViewer(title: inline ? title : item.name, preview: content, zoom: $controls.zoom) {
                        controls.fullScreen = false
                    }
                }
            }
        } else if html && !working && !controls.original && controls.readCanvas == nil {
            caption(p.text("安全预览不可用", "Safe preview unavailable"))
            if canAttach { Button(p.text("重试", "Retry")) { attach() } }
        }
    }

    private func size(_ bytes: Int64) -> String {
        bytes.formatted(.byteCount(style: .file, spellsOutZero: false).locale(p.locale))
    }

    private func preview(_ item: MessageResource.Item) {
        pause()
        controls.read([item], card: card, state: state, sessionID: sessionID, owner: owner)
    }

    private func icon(_ label: String, _ name: String, _ item: MessageResource.Item, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: name).font(.system(size: 16, weight: .regular)).foregroundStyle(LinearStyle.muted)
                .frame(width: 44, height: 44).contentShape(Rectangle())
        }.buttonStyle(.plain).accessibilityLabel(label + " " + item.name)
    }

    private func actionButton(_ title: String, primary: Bool = false, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Text(title).font(.subheadline.weight(.medium))
                .foregroundStyle(primary ? LinearStyle.onAccent : LinearStyle.ink)
                .padding(.horizontal, 12).frame(minHeight: 36)
                .background(primary ? LinearStyle.accent : LinearStyle.raised, in: RoundedRectangle(cornerRadius: 8))
                .frame(minWidth: 44, minHeight: 44).contentShape(Rectangle())
        }.buttonStyle(.plain)
    }

    private var transfer: some View {
        VStack(alignment: .leading, spacing: 6) {
            Label((move ? p.text("移动", "Move") : p.text("复制", "Copy")) + " → " + target, systemImage: "arrow.right.square")
                .fontWeight(.medium)
            if let status = card.status {
                let delivered = status == .completed || rows.contains { $0.status == .completed || $0.error_code == "SOURCE_RETAINED" }
                let destination = delivered ? " · " + p.text("接收目录", "Receiving folder") : ""
                caption(statusText(status) + destination)
            }
            ForEach(rows, id: \.key) { item in
                VStack(alignment: .leading, spacing: 3) {
                    Text(verbatim: item.name).lineLimit(2).truncationMode(.middle)
                    let source = item.device_name ?? ""
                    let count = item.status == .running ? size(item.bytes_done ?? 0) + " / " : ""
                    caption(source + " · " + count + size(item.size_bytes))
                    if item.status == .running, item.size_bytes > 0 {
                        ProgressView(value: Double(item.bytes_done ?? 0), total: Double(item.size_bytes)).tint(LinearStyle.accent)
                    }
                    if let code = item.error_code, !code.isEmpty, code != "CANCELED" || item.status != .canceled { errorLabel(code) }
                    else if let status = item.status, status != card.status { caption(statusText(status)) }
                }
            }
            HStack {
                if card.actions.contains(.confirm) {
                    actionButton(move ? p.text("确认移动", "Confirm move") : p.text("确认复制", "Confirm copy"), primary: true) {
                        if move { controls.confirming = card } else { perform(.confirm, card) }
                    }
                }
                if card.actions.contains(.cancel) {
                    Button(p.text("取消", "Cancel")) { perform(.cancel, card) }
                        .frame(minWidth: 44, minHeight: 44)
                }
                if card.actions.contains(.retry) {
                    actionButton(p.text("重试未完成项", "Retry unfinished files")) { perform(.retry, card) }
                }
            }
        }.padding(.vertical, 6)
    }

    private func perform(_ action: MessageResource.Action, _ pending: MessageResource) {
        guard !working else { return }
        controls.work = Task {
            defer { if !Task.isCancelled { controls.work = nil } }
            do {
                try await state.actOnResource(action, card: pending, sessionID: sessionID, owner: owner)
            } catch {
                guard state.isCurrent(pending, sessionID, owner), !Task.isCancelled else { return }
                let message = resourceError(MessageResourceControls.code(error))
                state.showLocalToast(zh: message.zh, en: message.en, resourceType: "message", resourceID: card.id, error: true)
            }
        }
    }

    private func statusText(_ status: MessageResource.Status) -> String {
        switch status {
        case .partial: p.text("部分失败", "Partially failed")
        case .pending: p.text("待确认", "Awaiting confirmation")
        default: p.status(status.rawValue)
        }
    }

    private func errorLabel(_ code: String) -> some View {
        let message = resourceError(code)
        return Text(p.text(message.zh, message.en)).font(.caption)
            .foregroundStyle(code == "SOURCE_RETAINED" ? LinearStyle.amber : LinearStyle.danger)
    }
}

func resourceError(_ code: String) -> (zh: String, en: String) {
    switch code {
    case "NODE_OFFLINE": ("设备离线", "Device offline")
    case "FILE_CHANGED": ("文件已更改", "File changed")
    case "NOT_FOUND": ("文件已失效", "File unavailable")
    case "ACCESS_REVOKED": ("已无权访问", "Access revoked")
    case "TOO_LARGE": ("文件过大", "File too large")
    case "UNSUPPORTED": ("不支持此操作或格式", "Unsupported action or format")
    case "BUSY": ("设备正忙，请稍后重试", "Device busy. Try again later.")
    case "CLOUD_STORAGE_QUOTA_EXCEEDED": ("个人云空间不足，请清理文件后重试", "Personal cloud storage is full. Delete files and try again.")
    case "CONFLICT": ("传输状态已变化，请核对", "Transfer changed. Review the update.")
    case "INTERRUPTED": ("传输中断", "Transfer interrupted")
    case "CANCELED": ("已取消", "Canceled")
    case "SOURCE_RETAINED": ("已送达，源文件保留", "Delivered. Source retained.")
    case "DELIVERY_UNKNOWN": ("送达未确认，请先核对接收目录", "Delivery unconfirmed. Check the receiving folder first.")
    default: ("操作失败", "Operation failed")
    }
}

// Host-supplied, preverified native content only. No URL, script or HTML entry point.
@MainActor protocol CanvasSurface: AnyObject {
    var view: UIView { get }
    var mode: String { get }
    var lease: CanvasState.Lease { get }
    var revision: Int { get }
    var initial: Data { get }
    var savedEditID: String? { get }
    func bind(_ restored: Data, report: @escaping (Int, CanvasState.Change, Data) throws -> Void)
    func close()
}

@MainActor protocol CanvasHost: AnyObject {
    var state: CanvasState { get }
    func authorize(message: String, item: MessageResource.Item) -> CanvasSurface?
    func drain() throws
}

extension CanvasHost {
    func attach(_ message: ChatMessage) -> CanvasSurface? {
        guard let item = message.canvasCandidate, let mode = item.canvas?.mode,
              let surface = authorize(message: message.id, item: item) else { return nil }
        let lease = surface.lease, view = surface.view
        guard surface.mode == mode, lease.message == message.id, lease.version == item.version,
              !lease.origin.isEmpty, lease.source == ObjectIdentifier(view) else { surface.close(); return nil }
        if mode != "isolated" { state.revoke(message.id) }
        if mode == "isolated" {
            let panel = surface as? CanvasPanel
            guard let data = try? state.open(lease, rev: surface.revision, editID: surface.savedEditID, state: surface.initial,
                                            delivered: panel?.delivered ?? 0, savedAt: panel?.savedAt, expires: panel?.expires ?? .distantFuture)
            else { surface.close(); return nil }
            surface.bind(data) { [weak view, weak state] sequence, change, json in
                guard let view, let window = view.window, window.isKeyWindow, !view.isHidden,
                      view.convert(view.bounds, to: window).intersects(window.bounds) else { throw CanvasState.Issue.revoked }
                try state?.report(lease, sequence: sequence, visible: true, change: change, state: json)
            }
        }
        return surface
    }
}

struct CanvasMount: UIViewRepresentable {
    let controls: MessageResourceControls
    let overlay: Bool

    // UIKit finishes wrapping text after SwiftUI proposes a new width.
    // Observe the measured content instead of reading the preceding layout pass.
    func makeCoordinator() -> NSKeyValueObservation? {
        guard !overlay, let panel = controls.surface as? CanvasPanel else { return nil }
        return panel.scroll.observe(\.contentSize, options: [.initial, .new]) { [weak panel, weak controls] _, _ in
            Task { @MainActor in
                guard let panel, let controls, controls.surface === panel, !controls.fullScreen,
                      panel.scroll.contentSize.height > 0, controls.panelHeight != panel.height else { return }
                controls.panelHeight = panel.height
            }
        }
    }

    func makeUIView(context: Context) -> UIView {
        let slot = UIView()
        slot.clipsToBounds = true
        return slot
    }

    func updateUIView(_ slot: UIView, context: Context) {
        if overlay { controls.overlaySlot = slot }
        else { controls.inlineSlot = slot }
        controls.mount()
    }
}
