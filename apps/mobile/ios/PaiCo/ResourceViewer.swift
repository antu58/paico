import SwiftUI
import WebKit
import ImageIO
import UniformTypeIdentifiers

// Only the first raster frame, with EXIF orientation applied. No URL or document renderer.
func attachmentRaster(_ data: Data, for item: Attachment, edge: Int) throws -> CGImage {
    guard item.isImage, data.count == item.size_bytes else { throw SkiffError.invalidResponse }
    return try chatRaster(data, mime: item.mime_type, edge: edge)
}

func chatRaster(_ data: Data, mime: String, edge: Int) throws -> CGImage {
    guard data.count <= 20 * 1024 * 1024, AppState.UploadInput.rasterMIME(data) == mime,
          let source = CGImageSourceCreateWithData(data as CFData, nil),
          let type = CGImageSourceGetType(source) as String?, UTType(type)?.preferredMIMEType == mime,
          let info = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [CFString: Any],
          let w = info[kCGImagePropertyPixelWidth] as? Int, let h = info[kCGImagePropertyPixelHeight] as? Int,
          (1...16384).contains(w), (1...16384).contains(h), w * h <= 48_000_000,
          let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: min(edge, 3072)
          ] as CFDictionary) else { throw SkiffError.invalidResponse }
    return image
}

struct PreviewZoom {
    var scale: CGFloat = 1
    var center = CGPoint(x: 0.5, y: 0.5)
}

struct ResourceRoute: Identifiable {
    let sessionID: String
    let card: MessageResource
    let item: MessageResource.Item
    let owner: UUID
    let kind: FilePreview.Kind?
    var replyID: String?
    var gallery: [MessageResult] = []
    var player: MediaPlayhead?
    var id: String { card.id }

    func showing(_ result: MessageResult) -> ResourceRoute {
        .init(sessionID: sessionID, card: result.card, item: result.item, owner: owner,
              kind: .image, replyID: replyID, gallery: gallery)
    }
}

extension MessageResource.Item {
    var isHTML: Bool { ["html", "htm"].contains((name as NSString).pathExtension.lowercased()) }
}

// The conversation, not a recycled row, owns this route. Source is a display
// mode inside the cover; it never replaces the route or the authorized view.
struct ResourcePage: View {
    let route: ResourceRoute
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State var controls = MessageResourceControls()
    @State private var zoom = PreviewZoom()

    var body: some View {
        Group {
            if let file = controls.filePreview {
                FilePreviewScreen(preview: file, route: route, close: { dismiss() }) { result in
                    guard state.isCurrent(result.card, route.sessionID, route.owner) else { return }
                    controls.openFile(result.item, card: result.card, state: state, sessionID: route.sessionID, owner: route.owner)
                }
                    .onChange(of: file.issue) { _, issue in if let issue { file.stop(issue) } }
            } else {
                NavigationStack {
                    content
                        .navigationTitle(Text(verbatim: route.item.name))
                        .navigationBarTitleDisplayMode(.inline)
                        .toolbar {
                            if route.item.isHTML {
                                ToolbarItem(placement: .topBarLeading) { SourceButton(source: $controls.source) }
                            }
                            ToolbarItemGroup(placement: .topBarTrailing) {
                                ResourceDownload(route: route)
                                SkiffSheetButton(.close) { dismiss() }.keyboardShortcut(.cancelAction)
                            }
                        }
                }
            }
        }
        .task {
            let item = route.item
            if let kind = route.kind {
                controls.openFile(item, card: route.card, state: state, sessionID: route.sessionID, owner: route.owner, kind: kind)
            } else if route.card.kind == .artifact, controls.preview == nil, let host = state.canvasHost {
                if let core = host as? CoreCanvasHost, core.row(route.id, replyID: route.replyID)?.canvasCandidate?.version == item.version {
                    controls.replyID = route.replyID
                    core.load(route.id, controls)
                    await controls.readCanvas?.value
                } else if route.replyID == nil,
                          let row = state.chatConversation(route.sessionID)?.message(route.id),
                          row.canvasCandidate?.version == item.version {
                    controls.surface = host.attach(row)
                }
                if !Task.isCancelled && controls.surface == nil { read() }
            } else if route.card.kind == .artifact, controls.preview == nil { read() }
        }
        .onChange(of: controls.source || controls.surface == nil) { _, inactive in
            if inactive && controls.preview == nil && controls.work == nil { read() }
        }
        .onChange(of: state.isCurrent(route.card, route.sessionID, route.owner), initial: true) { _, valid in
            if !valid { dismiss() }
        }
        .onDisappear {
            (state.canvasHost as? CoreCanvasHost)?.detach(route.id, controls)
            controls.stop()
        }
    }

    private func read() {
        controls.read([route.item], card: route.card, state: state, sessionID: route.sessionID, owner: route.owner)
    }

    @ViewBuilder private var content: some View {
        if let surface = controls.surface, !controls.source {
            VStack(spacing: 0) {
                CanvasMount(surface: surface, minute: route.player?.minute).id(ObjectIdentifier(surface))
                if let player = route.player { TimelineControls(player: player).padding(.horizontal) }
            }
        } else if let error = controls.errors[route.item.key] {
            let reason = resourceError(error)
            ContentUnavailableView(p.text(reason.zh, reason.en), systemImage: "doc.badge.ellipsis")
        } else if let preview = controls.preview {
            switch preview {
            case .source(let text):
                if route.item.isHTML && !controls.source {
                    VStack(spacing: 0) {
                        if route.item.canvas?.mode == "standalone" {
                            Text(p.text("静态预览", "Static preview")).font(.caption).foregroundStyle(.secondary)
                        }
                        StaticPage(html: text)
                    }
                } else { FileSource(text: text) }
            case .image(let image): ZoomedRaster(image: image, zoom: $zoom)
            }
        } else if route.card.kind == .files && route.kind == nil {
            ContentUnavailableView(p.text("暂不支持预览，请下载查看", "Download to view this file"), systemImage: "doc")
        } else { ProgressView() }
    }
}

struct ResourceDownload: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let route: ResourceRoute
    @State private var controls = MessageResourceControls()
    @State private var selection: [MessageResource.Item] = []

    var body: some View {
        let download = p.text("下载", "Download")
        let icon = Label(p.text("更多", "More"), systemImage: "ellipsis")
        let files = route.card.visibleItems
        Group {
            if controls.work != nil {
                Button(p.text("取消", "Cancel")) { controls.stop() }
            } else {
                Menu {
                    Button(download, systemImage: "arrow.down.to.line") { selection = [route.item] }
                    if files.count > 1 { Button(p.text("全部下载", "Download all")) { selection = files } }
                } label: { icon }
            }
        }
        .accessibilityIdentifier("resource-more")
        .fileImporter(isPresented: Binding(get: { !selection.isEmpty }, set: { _ in }),
                      allowedContentTypes: [.folder], allowsMultipleSelection: false) { result in
            defer { selection = [] }
            guard !selection.isEmpty, state.isCurrent(route.card, route.sessionID, route.owner) else { return }
            guard case .success(let folders) = result, let folder = folders.first else {
                state.showLocalToast(zh: "无法访问所选目录", en: "Could not access this folder",
                                     resourceType: "message", resourceID: route.card.id, error: true)
                return
            }
            controls.read(selection, card: route.card, state: state, sessionID: route.sessionID, owner: route.owner, folder: folder)
        } onCancellation: { selection = [] }
        .onDisappear { controls.stop() }
    }
}

struct SourceButton: View {
    @EnvironmentObject private var p: Preferences
    @Binding var source: Bool
    var body: some View {
        Button(source ? p.text("预览", "Preview") : p.text("源码", "Source")) { source.toggle() }
            .accessibilityIdentifier("resource-source-toggle")
    }
}

// Unmarked HTML is a document, never a canvas grant.
struct StaticPage: UIViewRepresentable {
    let html: String
    final class Delegate: NSObject, WKNavigationDelegate {
        private var initial = true
        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                     decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
            let allow = initial && action.request.url?.absoluteString == "about:blank"
            initial = false
            decisionHandler(allow ? .allow : .cancel)
        }
    }
    func makeCoordinator() -> Delegate { Delegate() }
    func makeUIView(context: Context) -> WKWebView {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = false
        let view = WKWebView(frame: .zero, configuration: config)
        view.navigationDelegate = context.coordinator
        view.allowsLinkPreview = false
        let policy = #"<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'none'; base-uri 'none'"><meta name="viewport" content="width=device-width">"#
        view.loadHTMLString(policy + html, baseURL: nil)
        return view
    }
    func updateUIView(_ view: WKWebView, context: Context) {}
}

struct DownloadFile: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let name: String
    let read: () async throws -> Data
    @State private var choosing = false
    @State private var job: Task<Void, Never>?

    var body: some View {
        Menu {
            if let job { Button(p.text("取消", "Cancel")) { job.cancel() } }
            else { Button(p.text("下载", "Download"), systemImage: "arrow.down.to.line") { choosing = true } }
        } label: { Label(p.text("更多", "More"), systemImage: "ellipsis") }
        .accessibilityIdentifier("attachment-more")
        .fileImporter(isPresented: $choosing, allowedContentTypes: [.folder]) { result in
            guard case .success(let folder) = result else { return }
            let owner = state.draftGeneration, token = state.media.generation
            job = Task {
                let access = folder.startAccessingSecurityScopedResource()
                defer { if access { folder.stopAccessingSecurityScopedResource() }; job = nil }
                do {
                    let data = try await read()
                    guard owner == state.draftGeneration, token == state.media.generation else { return }
                    try saveDownload(data, as: name, in: folder)
                    state.showLocalToast(zh: "已下载", en: "Downloaded", resourceType: "message", resourceID: "download")
                } catch {
                    if !Task.isCancelled && owner == state.draftGeneration { state.error = error }
                }
            }
        }
        .onDisappear { job?.cancel() }
    }
}

struct AttachmentPage: View {
    let item: Attachment
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @State private var data: Data?
    @State private var image: CGImage?
    @State private var zoom = PreviewZoom()
    @State private var video: FileVideo?
    @State private var source = false
    @State private var failed = false
    private var ext: String { (item.filename as NSString).pathExtension.lowercased() }
    private var html: Bool { ["html", "htm"].contains(ext) }
    private var movie: Bool { FilePreview.Kind.video.accepts(item.mime_type) }
    private var pdf: Bool { ext == "pdf" || item.mime_type == "application/pdf" }
    private var text: Bool { html || item.mime_type.hasPrefix("text/") || ["txt", "md", "json", "csv", "log"].contains(ext) }

    var body: some View {
        NavigationStack {
            Group {
                if failed { Text(p.text("读取失败", "Could not read file")) }
                else if let image { ZoomedRaster(image: image, zoom: $zoom).accessibilityLabel(item.filename) }
                else if let video { VideoPlayerScreen(video: video) }
                else if let data {
                    if pdf, data.starts(with: "%PDF-".utf8), let provider = CGDataProvider(data: data as CFData),
                       let pdf = CGPDFDocument(provider), pdf.numberOfPages > 0 {
                        ScrollView {
                            LazyVStack {
                                ForEach(1...pdf.numberOfPages, id: \.self) { page in PDFSheet(page: pdf.page(at: page)) }
                            }
                        }
                    } else if text, let content = try? FilePreview.source(data, truncated: data.count < item.size_bytes) {
                        if html && !source && data.count == item.size_bytes { StaticPage(html: content) }
                        else { FileSource(text: content) }
                    } else { Text(p.text("不支持此预览", "Preview unavailable")) }
                } else if !item.isImage && !movie && !pdf && !text {
                    ContentUnavailableView(p.text("暂不支持预览，请下载查看", "Download to view this file"), systemImage: "doc")
                } else { ProgressView() }
            }
            .navigationTitle(Text(verbatim: item.filename))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if html { ToolbarItem(placement: .topBarLeading) { SourceButton(source: $source) } }
                ToolbarItemGroup(placement: .topBarTrailing) {
                    DownloadFile(name: item.filename) {
                        if let data, data.count == item.size_bytes { return data }
                        return try await state.attachmentData(item)
                    }
                    SkiffSheetButton(.close) { dismiss() }
                }
            }
        }
        .task { await load() }
        .onChange(of: state.draftGeneration) { dismiss() }
        .onDisappear { video?.stop(); video = nil; data = nil; image = nil }
    }

    private func load() async {
        let session = state.activeConversation
        let owner = state.draftGeneration, token = state.media.generation
        func active() -> Bool {
            state.activeConversation == session && owner == state.draftGeneration && token == state.media.generation
        }
        do {
            if item.isImage {
                let contents = try await state.attachmentData(item)
                guard active(), !Task.isCancelled else { return }
                image = try attachmentRaster(contents, for: item, edge: 3072)
                data = contents
            } else if movie && !state.preview {
                let player = try await FileVideo(size: item.size_bytes, mime: item.mime_type, valid: active, read: {
                    try await state.repository.attachmentBytes(item, range: $0)
                }, fail: { _ in failed = true; video?.stop(); video = nil })
                guard active(), !Task.isCancelled else { player.stop(); return }
                video = player
            } else if pdf || text {
                let contents: Data
                if text && !pdf && item.size_bytes > FilePreview.textLimit && !state.preview {
                    contents = try await state.repository.attachmentBytes(item, range: 0..<524_288)
                } else if let session, html && item.size_bytes <= FilePreview.textLimit {
                    contents = try await state.media.load(MediaRef(session, "a/" + item.id), html: true) {
                        try await state.attachmentData(item)
                    }
                } else { contents = try await state.attachmentData(item) }
                if active(), !Task.isCancelled { data = contents }
            } else if movie { failed = true }
        } catch { if active() && !Task.isCancelled { failed = true } }
    }
}

private struct PDFSheet: View {
    let page: CGPDFPage?
    @State private var image: CGImage?
    var body: some View {
        Group {
            if let image { Image(decorative: image, scale: 1).resizable().scaledToFit() }
            else { ProgressView().frame(minHeight: 300) }
        }
        .task { image = await FilePage.raster(page) }
        .onDisappear { image = nil }
    }
}

struct ZoomedRaster: View {
    let image: CGImage
    @Binding var zoom: PreviewZoom
    @GestureState private var pinch: CGFloat = 1
    @GestureState private var drag: CGSize = .zero

    var body: some View {
        GeometryReader { proxy in
            let size = proxy.size
            let w = CGFloat(image.width), h = CGFloat(image.height)
            let scale = min(6, max(1, zoom.scale * pinch))
            let fit = min(size.width / w, size.height / h) * scale
            let width = max(1, fit * w), height = max(1, fit * h)
            let dx = max(0, (width - size.width) / 2), dy = max(0, (height - size.height) / 2)
            Image(decorative: image, scale: 1).resizable()
                .frame(width: width, height: height)
                .position(x: size.width / 2 + min(dx, max(-dx, (0.5 - zoom.center.x) * width + drag.width)),
                          y: size.height / 2 + min(dy, max(-dy, (0.5 - zoom.center.y) * height + drag.height)))
                .contentShape(Rectangle())
                .gesture(MagnifyGesture().updating($pinch) { value, state, _ in state = value.magnification }
                    .onEnded { value in
                        zoom.scale = min(6, max(1, zoom.scale * value.magnification))
                        if zoom.scale == 1 { zoom = PreviewZoom() }
                    })
                .simultaneousGesture(DragGesture().updating($drag) { value, state, _ in state = value.translation }
                    .onEnded { value in
                        zoom.center = CGPoint(
                            x: min(0.5 + dx / width, max(0.5 - dx / width, zoom.center.x - value.translation.width / width)),
                            y: min(0.5 + dy / height, max(0.5 - dy / height, zoom.center.y - value.translation.height / height)))
                    })
                .onTapGesture(count: 2) {
                    zoom = PreviewZoom(scale: zoom.scale == 1 ? 2 : 1)
                }
        }.clipped()
    }
}
