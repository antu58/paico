import Metal
import simd

/// Immutable geometry and pipeline shared by chat headers. Creating the renderer
/// is lazy and independent of the SwiftUI view tree (including all list rows).
final class JellyRenderer {
    enum Failure: Error { case metal, allocation }
    let device: MTLDevice
    let arms: [JellyArm]
    private let queue: MTLCommandQueue
    private let pipeline: MTLRenderPipelineState
    private let depth: MTLDepthStencilState
    private let vertices, indices: MTLBuffer
    private let body, keyboard: Range<Int>
    private let accessories: [Range<Int>]
    private let samples: Int

    init(mesh: JellyMesh, device: MTLDevice? = MTLCreateSystemDefaultDevice(), library: MTLLibrary? = nil) throws {
        guard let device, let library = library ?? device.makeDefaultLibrary(),
              let queue = device.makeCommandQueue() else { throw Failure.metal }
        self.device = device; self.queue = queue
        samples = device.supportsTextureSampleCount(4) ? 4 : 1
        let desc = MTLRenderPipelineDescriptor()
        desc.vertexFunction = library.makeFunction(name: "jellyVertex")
        desc.fragmentFunction = library.makeFunction(name: "jellyFragment")
        desc.colorAttachments[0].pixelFormat = .bgra8Unorm
        desc.depthAttachmentPixelFormat = .depth32Float
        desc.rasterSampleCount = samples
        pipeline = try device.makeRenderPipelineState(descriptor: desc)
        let z = MTLDepthStencilDescriptor()
        z.depthCompareFunction = .lessEqual; z.isDepthWriteEnabled = true
        guard let depth = device.makeDepthStencilState(descriptor: z),
              let vertices = mesh.vertices.withUnsafeBytes({ device.makeBuffer(bytes: $0.baseAddress!, length: $0.count, options: .storageModeShared) }),
              let indices = mesh.indices.withUnsafeBytes({ device.makeBuffer(bytes: $0.baseAddress!, length: $0.count, options: .storageModeShared) })
        else { throw Failure.allocation }
        self.depth = depth; self.vertices = vertices; self.indices = indices
        body = mesh.body; keyboard = mesh.keyboard; accessories = mesh.accessories; arms = mesh.arms
    }

    /// Per presentation surface. Never shared across windows or sizes.
    struct Target {
        fileprivate var color, depth: MTLTexture?
    }
    private struct Parameters {
        var tint, camera: SIMD4<Float>
        let axes = JellyCamera.axes
    }
    private func attachment(_ format: MTLPixelFormat, _ edge: Int) -> MTLTexture? {
        let d = MTLTextureDescriptor.texture2DDescriptor(pixelFormat: format, width: edge, height: edge, mipmapped: false)
        d.storageMode = .private; d.usage = .renderTarget
        d.sampleCount = samples
        if samples > 1 { d.textureType = .type2DMultisample }
        return device.makeTexture(descriptor: d)
    }

    func encode(_ rig: JellyRig, motion: PortraitMotion, scale: Float, offline: Bool = false,
                into texture: MTLTexture, target: inout Target) -> MTLCommandBuffer? {
        let edge = texture.width
        if target.depth?.width != edge {
            target.depth = attachment(.depth32Float, edge)
            if samples > 1 { target.color = attachment(.bgra8Unorm, edge) }
        }
        guard let depthTexture = target.depth, samples == 1 || target.color != nil,
              let command = queue.makeCommandBuffer(), accessories.indices.contains(motion.ornament) else { return nil }
        let pass = MTLRenderPassDescriptor()
        let color = pass.colorAttachments[0]!
        color.texture = target.color ?? texture
        color.loadAction = .clear; color.clearColor = MTLClearColorMake(0,0,0,0)
        if samples > 1 { color.resolveTexture = texture; color.storeAction = .multisampleResolve }
        else { color.storeAction = .store }
        pass.depthAttachment.texture = depthTexture
        pass.depthAttachment.loadAction = .clear; pass.depthAttachment.storeAction = .dontCare
        pass.depthAttachment.clearDepth = 1
        guard let encoder = command.makeRenderCommandEncoder(descriptor: pass) else { return nil }
        encoder.setRenderPipelineState(pipeline); encoder.setDepthStencilState(depth)
        encoder.setVertexBuffer(vertices, offset: 0, index: 0)
        rig.bones.withUnsafeBytes { encoder.setVertexBytes($0.baseAddress!, length: $0.count, index: 1) }
        func channel(_ bits: Int) -> Float { Float((motion.rgb >> bits) & 255)/255 }
        var p = Parameters(tint: [channel(16), channel(8), channel(0), Float(motion.ornament)],
                           camera: [offline ? -scale : scale, rig.curve, rig.beat.left.fall, rig.beat.right.fall])
        encoder.setVertexBytes(&p, length: MemoryLayout<Parameters>.stride, index: 2)
        func render(_ range: Range<Int>) {
            guard !range.isEmpty else { return }
            encoder.drawIndexedPrimitives(type: .triangle, indexCount: range.count, indexType: .uint32,
                                          indexBuffer: indices, indexBufferOffset: range.lowerBound * MemoryLayout<UInt32>.stride)
        }
        render(body); render(accessories[motion.ornament])
        if rig.beat.show > 0 { render(keyboard) }
        encoder.endEncoding()
        return command
    }

    /// Only on gesture start. Intersect the posed triangles in camera space;
    /// no per-frame CPU skinning, GPU readback or rectangular invisible button.
    func contains(_ point: SIMD2<Float>, rig: JellyRig, ornament: Int) -> Bool {
        let vs = vertices.contents().assumingMemoryBound(to: JellyMesh.Vertex.self)
        let ids = indices.contents().assumingMemoryBound(to: UInt32.self)
        func xy(_ i: Int) -> SIMD2<Float> {
            let v = vs[Int(ids[i])], k = Int(v.normal.w), p = SIMD4(v.point.xyz, 1)
            var q = p * rig.bones[k]
            if v.point.w > 0 { q += (p * rig.bones[k+1] - q) * v.point.w }
            return SIMD2(q.x, q.y) - point
        }
        func cross(_ a: SIMD2<Float>, _ b: SIMD2<Float>) -> Float { a.x*b.y - b.x*a.y }
        for range in [body, accessories[ornament]] {
            for i in stride(from: range.lowerBound, to: range.upperBound, by: 3) {
                let a = xy(i), b = xy(i+1), c = xy(i+2)
                let u = cross(a,b), v = cross(b,c), w = cross(c,a)
                if (min(u,v,w) >= 0 || max(u,v,w) <= 0) && abs(u+v+w) > 1e-9 { return true }
            }
        }
        return false
    }
}
