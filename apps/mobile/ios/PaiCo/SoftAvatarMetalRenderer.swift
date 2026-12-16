import SwiftUI
import Metal
import UIKit

/// One lazily initialized device, queue and pipeline for the whole app.
/// Work and texture readback are serialized off the main actor. Static
/// avatars never reference this renderer.
actor SoftAvatarMetalRenderer {
    static let shared = SoftAvatarMetalRenderer()

    private struct Uniforms {
        var geometry: SIMD4<Float>
        var animation: SIMD4<Float>
        var tint: SIMD4<Float>
        var shadowTint: SIMD4<Float>
        var accentTint: SIMD4<Float>
        var blushTint: SIMD4<Float>
        var origin: SIMD4<Float>
    }
    private struct Frame {
        let avatar: SoftAvatar
        let state: SoftAvatarState
        let time: Float
        let pixels: Int
    }
    private struct Request {
        let frame: Frame
        let result: CheckedContinuation<UIImage?, Never>
    }
    // Device and shader compilation are deferred until an animated view
    // actually requests a frame, and happen on this actor, not the UI thread.
    private let makeDevice: () -> MTLDevice?
    private lazy var device = makeDevice()
    private lazy var queue = device?.makeCommandQueue()
    private lazy var pipeline: MTLRenderPipelineState? = {
        guard let device, let library = device.makeDefaultLibrary(),
              let vertex = library.makeFunction(name: "softAvatarVertex"),
              let fragment = library.makeFunction(name: "softAvatarFragment") else { return nil }
        let descriptor = MTLRenderPipelineDescriptor()
        descriptor.vertexFunction = vertex
        descriptor.fragmentFunction = fragment
        descriptor.colorAttachments[0].pixelFormat = .rgba8Unorm
        return try? device.makeRenderPipelineState(descriptor: descriptor)
    }()
    private var textures: [String: MTLTexture] = [:]
    private var pending: [Request] = []
    private var batchScheduled = false

    init() { makeDevice = { MTLCreateSystemDefaultDevice() } }
    /// Also used to exercise the no-Metal fallback in unit tests.
    init(device: MTLDevice?) { makeDevice = { device } }
    var hasDevice: Bool { device != nil }
    var available: Bool { queue != nil && pipeline != nil }

    func render(_ avatar: SoftAvatar, state: SoftAvatarState, time: Float, pixels: Int) -> UIImage? {
        guard !Task.isCancelled, (1...512).contains(pixels) else { return nil }
        return renderBatch([Frame(avatar: avatar, state: state, time: time, pixels: pixels)]).first ?? nil
    }

    /// Concurrent visible views (notably the picker) share one render pass
    /// and GPU completion/readback boundary, rather than 24 command waits.
    func frame(_ avatar: SoftAvatar, state: SoftAvatarState, time: Float, pixels: Int) async -> UIImage? {
        guard !Task.isCancelled, (1...512).contains(pixels), available else { return nil }
        return await withCheckedContinuation { result in
            pending.append(Request(frame: Frame(avatar: avatar, state: state, time: time, pixels: pixels), result: result))
            if !batchScheduled {
                batchScheduled = true
                Task {
                    try? await Task.sleep(for: .milliseconds(2))
                    flush()
                }
            }
        }
    }

    private func flush() {
        let batch = pending
        pending.removeAll(keepingCapacity: true)
        batchScheduled = false
        // Bound atlas size even if several windows request frames together.
        for start in stride(from: 0, to: batch.count, by: 32) {
            let requests = batch[start..<min(start + 32, batch.count)]
            let images = renderBatch(requests.map(\.frame))
            for (request, image) in zip(requests, images) { request.result.resume(returning: image) }
        }
    }

    private func renderBatch(_ frames: [Frame]) -> [UIImage?] {
        let failed = [UIImage?](repeating: nil, count: frames.count)
        guard let device, let queue, let pipeline,
              let cell = frames.map(\.pixels).max(), !frames.isEmpty else { return failed }
        let columns = Int(ceil(sqrt(Double(frames.count))))
        let rows = (frames.count + columns - 1) / columns
        let width = cell * columns, height = cell * rows
        let textureKey = "\(width)x\(height)"
        let texture: MTLTexture
        if let cached = textures[textureKey] { texture = cached }
        else {
            let descriptor = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: .rgba8Unorm,
                width: width, height: height, mipmapped: false)
            descriptor.storageMode = .shared
            descriptor.usage = .renderTarget
            guard let created = device.makeTexture(descriptor: descriptor) else { return failed }
            if textures.count >= 8 { textures.removeAll() }
            textures[textureKey] = created
            texture = created
        }
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = texture
        pass.colorAttachments[0].loadAction = .clear
        pass.colorAttachments[0].storeAction = .store
        pass.colorAttachments[0].clearColor = MTLClearColorMake(0, 0, 0, 0)
        guard let command = queue.makeCommandBuffer(),
              let encoder = command.makeRenderCommandEncoder(descriptor: pass) else { return failed }
        encoder.setRenderPipelineState(pipeline)
        for (index, frame) in frames.enumerated() {
            let x = (index % columns) * cell, y = (index / columns) * cell
            let avatar = frame.avatar, pixels = frame.pixels
            var uniforms = Uniforms(
                geometry: SIMD4(Float(pixels), Float(pixels), frame.time, Float(avatar.shape)),
                animation: SIMD4(avatar.width, avatar.height, avatar.irregular, Float(frame.state.rawValue)),
                tint: avatar.colorVector(avatar.color), shadowTint: avatar.colorVector(avatar.shadow),
                accentTint: avatar.colorVector(avatar.accent), blushTint: avatar.colorVector(avatar.blush),
                origin: SIMD4(Float(x), Float(y), 0, 0))
            encoder.setViewport(MTLViewport(originX: Double(x), originY: Double(y),
                                           width: Double(pixels), height: Double(pixels), znear: 0, zfar: 1))
            encoder.setScissorRect(MTLScissorRect(x: x, y: y, width: pixels, height: pixels))
            encoder.setFragmentBytes(&uniforms, length: MemoryLayout<Uniforms>.stride, index: 0)
            encoder.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 3)
        }
        encoder.endEncoding()
        command.commit()
        command.waitUntilCompleted()
        guard command.status == .completed else { return failed }

        return frames.enumerated().map { index, frame in
            let x = (index % columns) * cell, y = (index / columns) * cell
            return image(from: texture, x: x, y: y, pixels: frame.pixels)
        }
    }

    private func image(from texture: MTLTexture, x: Int, y: Int, pixels: Int) -> UIImage? {
        // Shader output is straight RGBA with sRGB numeric values, just like
        // WebGL and the PNGs. Core Graphics is told the alpha representation.
        let stride = pixels * 4
        var bytes = Data(count: stride * pixels)
        bytes.withUnsafeMutableBytes { raw in
            if let base = raw.baseAddress {
                texture.getBytes(base, bytesPerRow: stride, from: MTLRegionMake2D(x, y, pixels, pixels), mipmapLevel: 0)
            }
        }
        guard let provider = CGDataProvider(data: bytes as CFData),
              let space = CGColorSpace(name: CGColorSpace.sRGB),
              let image = CGImage(width: pixels, height: pixels, bitsPerComponent: 8, bitsPerPixel: 32,
                bytesPerRow: stride, space: space, bitmapInfo: CGBitmapInfo(rawValue: CGImageAlphaInfo.last.rawValue),
                provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent) else { return nil }
        return UIImage(cgImage: image)
    }

    func imageOrFallback(_ avatar: SoftAvatar, state: SoftAvatarState, time: Float, pixels: Int) -> UIImage? {
        render(avatar, state: state, time: time, pixels: pixels)
            ?? SoftAvatarCatalog.shared.image(avatar.canonicalID, highResolution: true)
    }
}

/// Only the explicitly animated surfaces create this view. Its task is
/// cancelled on disappearance, backgrounding or Reduce Motion changes.
struct AnimatedSoftAvatar: View {
    let avatar: SoftAvatar
    let size: CGFloat
    let state: SoftAvatarState
    var picker = false
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.displayScale) private var scale
    @State private var visible = false
    @State private var withinViewport = true
    @State private var frame: UIImage?
    @State private var frameID: String?

    private var active: Bool { visible && withinViewport && phase == .active && !reduceMotion }
    private var identity: String { avatar.canonicalID + ":\(size):\(scale)" }
    private var key: String { identity + ":\(state.rawValue):\(active)" }

    var body: some View {
        let image = (active && frameID == identity ? frame : nil)
            ?? SoftAvatarCatalog.shared.image(avatar.canonicalID, highResolution: true)
        Group {
            if let image { Image(uiImage: image).resizable().scaledToFit() }
            else {
                Image(systemName: "person.crop.circle").resizable().scaledToFit()
                    .foregroundStyle(SkiffTheme.muted)
            }
        }
        .frame(width: size, height: size)
        .onAppear { visible = true }
        .onDisappear { visible = false }
        .onGeometryChange(for: Bool.self) { proxy in
            guard let bounds = proxy.bounds(of: .scrollView) else { return true }
            return bounds.intersects(CGRect(origin: .zero, size: proxy.size))
        } action: { withinViewport = $0 }
        .task(id: key) {
            guard active else { frame = nil; frameID = nil; return }
            let pixels = min(picker ? 128 : 512, max(32, Int((size * scale).rounded(.up))))
            let start = ContinuousClock.now
            while !Task.isCancelled {
                let tick = ContinuousClock.now
                let elapsed = start.duration(to: .now).components
                let time = Float(elapsed.seconds) + Float(elapsed.attoseconds) / 1e18
                guard let next = await SoftAvatarMetalRenderer.shared.frame(avatar, state: state, time: time + 1.5, pixels: pixels),
                      !Task.isCancelled else {
                    if !Task.isCancelled { frame = nil; frameID = nil }
                    return
                }
                frame = next
                frameID = identity
                let spent = tick.duration(to: .now).components
                let delay = max(0, 1.0 / 30 - Double(spent.seconds) - Double(spent.attoseconds) / 1e18)
                do { try await Task.sleep(for: .seconds(delay)) } catch { return }
            }
        }
        .accessibilityHidden(true)
    }
}
