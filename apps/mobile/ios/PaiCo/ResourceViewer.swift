import SwiftUI
import ImageIO
import UniformTypeIdentifiers

// Only the first raster frame, with EXIF orientation applied. No URL or document renderer.
func attachmentRaster(_ data: Data, for item: Attachment, edge: Int) throws -> CGImage {
    guard item.isImage, data.count == item.size_bytes, data.count <= 20 * 1024 * 1024,
          AppState.UploadInput.rasterMIME(data) == item.mime_type,
          let source = CGImageSourceCreateWithData(data as CFData, nil),
          let type = CGImageSourceGetType(source) as String?, UTType(type)?.preferredMIMEType == item.mime_type,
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

// A scene-local window leaves the transcript, its scroll anchor and composer mounted.
// In particular a fullScreenCover would trigger BotChat.onDisappear and cancel uploads.
struct ResourceViewer: UIViewRepresentable {
    let title: String
    let preview: ResourcePreview?
    var hosted: MessageResourceControls? = nil
    @Binding var zoom: PreviewZoom
    var file: FilePreview? = nil
    let close: () -> Void
    @EnvironmentObject private var p: Preferences
    @Environment(\.colorScheme) private var scheme

    final class Anchor: UIView {
        var viewer: UIHostingController<AnyView>?
        private var overlay: UIWindow?
        private weak var previous: UIWindow?

        override func didMoveToWindow() {
            super.didMoveToWindow()
            hideViewer()
            guard let window, window.isKeyWindow, let scene = window.windowScene, let viewer else { return }
            let overlay = UIWindow(windowScene: scene)
            previous = window
            overlay.rootViewController = viewer
            overlay.makeKeyAndVisible()
            self.overlay = overlay
        }

        func hideViewer() {
            guard let overlay else { return }
            if overlay.isKeyWindow { previous?.makeKey() }
            overlay.isHidden = true
            overlay.rootViewController = nil
            self.overlay = nil
        }
    }

    func makeUIView(context: Context) -> Anchor {
        let anchor = Anchor()
        anchor.isUserInteractionEnabled = false
        anchor.viewer = UIHostingController(rootView: content)
        return anchor
    }

    func updateUIView(_ view: Anchor, context: Context) {
        view.viewer?.rootView = content
    }

    static func dismantleUIView(_ view: Anchor, coordinator: ()) {
        view.hideViewer()
        view.viewer = nil
    }

    private var content: AnyView {
        if let file {
            return AnyView(FilePreviewScreen(preview: file, close: close)
                .id(ObjectIdentifier(file)).environmentObject(p).environment(\.locale, p.locale).preferredColorScheme(scheme))
        }
        return AnyView(NavigationStack {
            Group {
                switch preview {
                case nil:
                    if let hosted { CanvasMount(controls: hosted, overlay: true).padding() }
                case .image(let image):
                    ZoomedRaster(image: image, zoom: $zoom)
                        .accessibilityLabel(title)
                case .source(let source):
                    ScrollView {
                        Text(verbatim: source).font(.callout.monospaced()).textSelection(.enabled)
                            .foregroundStyle(LinearStyle.ink).frame(maxWidth: .infinity, alignment: .leading).padding()
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(LinearStyle.canvas.ignoresSafeArea())
            .navigationTitle(Text(verbatim: title))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(action: close) {
                        Label(p.text("退出全屏", "Exit full screen"), systemImage: "arrow.down.right.and.arrow.up.left")
                    }.keyboardShortcut(.cancelAction)
                }
            }
            .accessibilityAction(.escape, close)
        }.environment(\.locale, p.locale).preferredColorScheme(scheme))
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
