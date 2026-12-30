import SwiftUI
import ImageIO
import UniformTypeIdentifiers

extension MessageResource.Item {
    func previewKind(fallback: String? = nil) -> FilePreview.Kind? {
        guard let kind = FilePreview.Kind(rawValue: preview_kind ?? fallback ?? "") else { return nil }
        let ext = (name as NSString).pathExtension.lowercased()
        let type = mime_type.lowercased().split(separator: ";").first?.trimmingCharacters(in: .whitespaces) ?? ""
        if ["html", "htm", "xhtml", "xml", "svg", "svgz"].contains(ext)
            || type == "text/html" || type.hasSuffix("xml") { return .text }
        return kind
    }
}

extension MessageResourceControls {
    func refreshFiles(_ card: MessageResource, state: AppState, sessionID: String, owner: UUID) async {
        guard card.kind == .files, card.visibleItems.contains(where: { $0.preview_kind == nil }),
              fileTypes == nil, state.activeConversation == sessionID, state.networkAvailable != false else { return }
        fileTypes = [:]
        defer { if Task.isCancelled { fileTypes = nil } }
        func active() -> Bool {
            !Task.isCancelled && state.activeConversation == sessionID && state.networkAvailable != false &&
                state.isCurrent(card, sessionID, owner)
        }
        do {
            let data = try await state.auth.resource(card, active: active)
            let fresh = try JSONDecoder().decode(MessageResource.self, from: data)
            guard active(), fresh.kind == .files, fresh.valid(for: card.id), fresh.rev >= card.rev else { return }
            for var row in fresh.visibleItems {
                let kind = row.preview_kind
                row.preview_kind = nil
                if card.visibleItems.contains(row) { fileTypes?[row.key] = kind }
            }
        } catch {
            if active() {
                for item in card.visibleItems where item.preview_kind == nil {
                    errors[item.key] = Self.code(error)
                }
            }
        }
    }

    func fileKind(_ item: MessageResource.Item) -> FilePreview.Kind? {
        item.previewKind(fallback: fileTypes?[item.key])
    }

    func openFile(_ item: MessageResource.Item, card: MessageResource, state: AppState, sessionID: String, owner: UUID, kind: FilePreview.Kind? = nil) {
        stop()
        guard let kind = kind ?? fileKind(item) else { return }
        errors[item.key] = nil
        let preview = FilePreview(item, card: card, state: state, sessionID: sessionID, owner: owner)
        filePreview = preview
        preview.load(kind)
    }
}

@MainActor @Observable
final class FilePreview {
    nonisolated static let textLimit: Int64 = 1_048_576

    enum Kind: String {
        case markdown, text, image, video, pdf

        func accepts(_ mime: String?) -> Bool {
            switch self {
            case .markdown, .text: return mime == "text/plain"
            case .pdf: return mime == "application/pdf"
            case .video: return ["video/mp4", "video/quicktime", "video/webm"].contains(mime)
            case .image: return ["image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp",
                                 "image/heic", "image/heif", "image/avif"].contains(mime)
            }
        }
    }

    enum Content {
        case source(String, Bool)
        case markdown([MarkdownBlock], Bool)
        case image(CGImage)
        case pdf(CGPDFDocument)
        case video(FileVideo)
        case failed(String)
    }

    let item: MessageResource.Item
    let card: MessageResource
    let state: AppState
    let sessionID: String
    let owner: UUID
    private let account: String?
    private let device: Node?
    private(set) var content: Content?
    var zoom = PreviewZoom()
    var page = 1 { didSet { zoom = PreviewZoom() } }
    @ObservationIgnored private(set) var work: Task<Void, Never>?

    init(_ item: MessageResource.Item, card: MessageResource, state: AppState, sessionID: String, owner: UUID) {
        self.item = item
        self.card = card
        self.state = state
        self.sessionID = sessionID
        self.owner = owner
        account = state.transportAccount?.user_id
        device = state.deviceWorkspace.nodes.first { $0.id == item.node_id }
    }

    var issue: String? {
        guard state.isCurrent(card, sessionID, owner), state.activeConversation == sessionID,
              state.transportAccount?.user_id == account else { return "ACCESS_REVOKED" }
        let current = state.deviceWorkspace.nodes.first { $0.id == item.node_id }
        if let device, current == nil ||
            (device.owned == true && current?.owned != true) { return "ACCESS_REVOKED" }
        if state.networkAvailable == false || current?.online == false {
            return state.media.contains(MediaRef(sessionID, card, item)) ? nil : "NODE_OFFLINE"
        }
        return nil
    }

    func stop(_ error: String? = nil) {
        work?.cancel()
        work = nil
        if case .video(let video) = content { video.stop() }
        content = error.map(Content.failed)
    }

    func load(_ kind: Kind) {
        if let issue { stop(issue); return }
        work = Task {
            do {
                if kind == .video {
                    let video = try await FileVideo(self)
                    guard !Task.isCancelled, issue == nil else { video.stop(); return }
                    content = .video(video)
                    return
                }
                var response: HTTPURLResponse?
                func read() async throws -> Data {
                    let result = try await state.auth.filePreview(card, item: item, kind: kind) { self.issue == nil }
                    response = result.1
                    return result.0
                }
                let data: Data
                if kind == .image || item.isHTML && item.size_bytes <= Self.textLimit {
                    data = try await state.media.load(MediaRef(sessionID, card, item), html: item.isHTML, read: read)
                } else { data = try await read() }
                try Task.checkCancellation()
                let truncated = item.size_bytes > Self.textLimit || data.count > Self.textLimit ||
                    response?.value(forHTTPHeaderField: "X-Preview-Truncated")?.lowercased() == "true"
                let result = try await Self.decode(data, kind: kind, truncated: truncated)
                guard !Task.isCancelled, issue == nil else { return }
                content = result
            } catch {
                guard !Task.isCancelled, issue == nil else { return }
                stop(MessageResourceControls.code(error))
            }
        }
    }

    nonisolated static func source(_ data: Data, truncated: Bool) throws -> String {
        guard data.count <= textLimit, !data.contains(0) else { throw SkiffError.http(415, "UNSUPPORTED") }
        if let text = String(data: data, encoding: .utf8) { return text }
        if truncated, let lead = data.lastIndex(where: { $0 & 0xc0 != 0x80 }),
           data[lead] >= 0xc2, data[lead] <= 0xf4,
           data.endIndex - lead < (data[lead] < 0xe0 ? 2 : data[lead] < 0xf0 ? 3 : 4),
           let text = String(data: data[..<lead], encoding: .utf8) { return text }
        throw SkiffError.http(415, "UNSUPPORTED")
    }

    nonisolated static func inline(_ text: String) -> AttributedString {
        var value = NativeMarkdown.inline(text)
        value.link = nil
        value.imageURL = nil
        return value
    }

    nonisolated static func raster(_ data: Data, edge: Int) throws -> CGImage {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil),
              let id = CGImageSourceGetType(source) as String?, Kind.image.accepts(UTType(id)?.preferredMIMEType),
              let image = CGImageSourceCreateThumbnailAtIndex(source, 0, [
                kCGImageSourceCreateThumbnailFromImageAlways: true,
                kCGImageSourceCreateThumbnailWithTransform: true,
                kCGImageSourceThumbnailMaxPixelSize: edge
              ] as CFDictionary) else { throw SkiffError.http(415, "UNSUPPORTED") }
        return image
    }

    private nonisolated static func decode(_ data: Data, kind: Kind, truncated: Bool) async throws -> Content {
        switch kind {
        case .markdown, .text:
            let text = try source(data.prefix(Int(textLimit)), truncated: truncated)
            return kind == .text ? .source(text, truncated) : .markdown(NativeMarkdown.blocks(text, tables: false), truncated)
        case .pdf:
            guard data.starts(with: "%PDF-".utf8), let provider = CGDataProvider(data: data as CFData),
                  let document = CGPDFDocument(provider), document.isUnlocked, document.numberOfPages > 0
            else { throw SkiffError.http(415, "UNSUPPORTED") }
            return .pdf(document)
        case .image: return .image(try raster(data, edge: 4096))
        case .video: throw SkiffError.invalidInput
        }
    }
}

struct FilePreviewScreen: View {
    @State private var source = false
    @Bindable var preview: FilePreview
    let route: ResourceRoute
    @EnvironmentObject private var p: Preferences
    let close: () -> Void
    let show: (MessageResult) -> Void

    private var index: Int? {
        route.gallery.firstIndex { $0.card.id == preview.card.id && $0.item.key == preview.item.key }
    }

    private func step(_ delta: Int) {
        guard let index, route.gallery.indices.contains(index + delta) else { return }
        show(route.gallery[index + delta])
    }

    var body: some View {
        NavigationStack {
            Group {
                switch preview.content {
                case nil: ProgressView()
                case .failed(let code):
                    let message = resourceError(code)
                    ContentUnavailableView(p.text(message.zh, message.en), systemImage: "doc.badge.ellipsis")
                case .image(let image):
                    ZoomedRaster(image: image, zoom: $preview.zoom).accessibilityLabel(preview.item.name)
                        .simultaneousGesture(DragGesture().onEnded { drag in
                            let x = drag.translation.width
                            if preview.zoom.scale == 1 && abs(x) > max(48, abs(drag.translation.height)) { step(x < 0 ? 1 : -1) }
                        })
                        .safeAreaInset(edge: .bottom) {
                            if let index, route.gallery.count > 1 {
                                HStack(spacing: 16) {
                                    Button { step(-1) } label: { Image(systemName: "chevron.left").frame(width: 44, height: 44) }
                                        .disabled(index == 0).accessibilityLabel(p.text("上一张", "Previous")).accessibilityIdentifier("media-prev")
                                    Text("\(index + 1) / \(route.gallery.count)").font(.footnote.monospacedDigit())
                                    Button { step(1) } label: { Image(systemName: "chevron.right").frame(width: 44, height: 44) }
                                        .disabled(index + 1 == route.gallery.count).accessibilityLabel(p.text("下一张", "Next")).accessibilityIdentifier("media-next")
                                }
                            }
                        }
                case .pdf(let document):
                    FilePage(document: document, preview: preview)
                case .video(let video): VideoPlayerScreen(video: video)
                case .markdown(let blocks, let truncated):
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 14) {
                            if truncated { notice }
                            ForEach(blocks.indices, id: \.self) { i in markdown(blocks[i]) }
                        }
                        .textSelection(.enabled).lineSpacing(4)
                        .frame(maxWidth: 760, alignment: .leading).padding(20)
                        .frame(maxWidth: .infinity)
                    }.environment(\.openURL, OpenURLAction { _ in .discarded })
                case .source(let text, let truncated):
                    VStack(spacing: 0) {
                        if truncated { notice.padding() }
                        if !truncated && !source && preview.item.isHTML { StaticPage(html: text) }
                        else { FileSource(text: text) }
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .foregroundStyle(LinearStyle.ink)
            .background(LinearStyle.canvas.ignoresSafeArea())
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if preview.item.isHTML, case .source(_, false) = preview.content {
                    ToolbarItem(placement: .topBarLeading) { SourceButton(source: $source) }
                }
                ToolbarItem(placement: .principal) {
                    Text(verbatim: preview.item.name).font(.headline).lineLimit(1).truncationMode(.middle)
                }
                ToolbarItemGroup(placement: .topBarTrailing) {
                    ResourceDownload(route: route.gallery.isEmpty ? route : route.showing(.init(card: preview.card, item: preview.item))).id(preview.item.key)
                    SkiffSheetButton(.close, action: close).keyboardShortcut(.cancelAction)
                }
            }
            .accessibilityAction(.escape, close)
        }
    }

    private var notice: some View {
        Text(p.text("已截断，仅展示前 1 MiB，可下载查看完整文件", "Truncated to the first 1 MiB. Download to view the full file."))
            .font(.subheadline).foregroundStyle(LinearStyle.amber)
    }

    @ViewBuilder private func markdown(_ block: MarkdownBlock) -> some View {
        switch block {
        case .paragraph(let text): Text(FilePreview.inline(text))
        case .heading(let level, let text):
            Text(FilePreview.inline(text))
                .font(level == 1 ? .title : level == 2 ? .title2 : .headline)
                .fontWeight(.semibold).accessibilityAddTraits(.isHeader)
        case .listItem(let marker, let text, _):
            HStack(alignment: .firstTextBaseline) { Text(verbatim: marker); Text(FilePreview.inline(text)) }
        case .quote(let text):
            Text(FilePreview.inline(text)).foregroundStyle(LinearStyle.muted).padding(.leading)
                .overlay(alignment: .leading) { Rectangle().fill(LinearStyle.lineStrong).frame(width: 3) }
        case .code(let code):
            Text(verbatim: String(code.drop(while: { $0 != "\n" }).dropFirst()))
                .font(.callout.monospaced()).padding(14).frame(maxWidth: .infinity, alignment: .leading)
                .background(LinearStyle.card, in: RoundedRectangle(cornerRadius: 10))
        case .table: EmptyView()
        }
    }
}

struct FileSource: UIViewRepresentable {
    let text: String
    func makeUIView(context: Context) -> UITextView {
        let view = UITextView()
        view.isEditable = false
        view.dataDetectorTypes = []
        view.backgroundColor = .clear
        view.textContainerInset = .init(top: 16, left: 12, bottom: 16, right: 12)
        view.adjustsFontForContentSizeCategory = true
        view.font = UIFontMetrics(forTextStyle: .callout).scaledFont(for: .monospacedSystemFont(ofSize: 15, weight: .regular))
        view.text = text
        return view
    }
    func updateUIView(_ view: UITextView, context: Context) {}
}

// Draw page content only. No annotation, action, JavaScript or external link handling.
struct FilePage: View {
    let document: CGPDFDocument
    @Bindable var preview: FilePreview
    @State private var image: CGImage?
    @EnvironmentObject private var p: Preferences

    var body: some View {
        VStack(spacing: 0) {
            if let image {
                ZoomedRaster(image: image, zoom: $preview.zoom)
            } else { ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity) }
            HStack {
                Button { preview.page -= 1 } label: {
                    Image(systemName: "chevron.left").frame(width: 44, height: 44).contentShape(Rectangle())
                }.disabled(preview.page == 1).accessibilityLabel(p.text("上一页", "Previous page"))
                Text("\(preview.page) / \(document.numberOfPages)").monospacedDigit()
                Button { preview.page += 1 } label: {
                    Image(systemName: "chevron.right").frame(width: 44, height: 44).contentShape(Rectangle())
                }.disabled(preview.page == document.numberOfPages).accessibilityLabel(p.text("下一页", "Next page"))
            }
        }
        .background(LinearStyle.card)
        .task(id: preview.page) {
            image = nil
            let page = document.page(at: preview.page)
            let rendered = await Self.raster(page)
            guard !Task.isCancelled, preview.issue == nil else { return }
            if let rendered { image = rendered } else { preview.stop("UNSUPPORTED") }
        }
    }

    nonisolated static func raster(_ page: CGPDFPage?) async -> CGImage? {
        guard let page else { return nil }
        let box = page.getBoxRect(.cropBox)
        guard (0.1...200_000).contains(box.width), (0.1...200_000).contains(box.height) else { return nil }
        let scale = 2560 / max(box.width, box.height)
        let rotated = page.rotationAngle % 180 != 0
        let bounds = CGRect(x: 0, y: 0, width: rotated ? box.height : box.width, height: rotated ? box.width : box.height)
        let rect = bounds.applying(CGAffineTransform(scaleX: scale, y: scale)).integral
        guard let ctx = CGContext(data: nil, width: Int(rect.width), height: Int(rect.height),
                                  bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceRGB(),
                                  bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return nil }
        ctx.setFillColor(gray: 1, alpha: 1)
        ctx.fill(rect)
        // getDrawingTransform fits large pages but does not enlarge small ones.
        ctx.scaleBy(x: scale, y: scale)
        ctx.concatenate(page.getDrawingTransform(.cropBox, rect: bounds, rotate: 0, preserveAspectRatio: true))
        ctx.drawPDFPage(page)
        return ctx.makeImage()
    }
}
