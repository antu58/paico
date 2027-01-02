import Foundation
import simd
import zlib

/// Decode only the embedded compressed mesh from the same offline asset as
/// the editor. No script execution, web view, copied model, or network loader.
struct JellyMesh {
    struct Vertex {
        var point: SIMD4<Float>      // E position, weight of the next station
        var normal: SIMD4<Float>     // native normal, first station
        var color: SIMD4<UInt8>
        var occlusion = SIMD8<UInt8>.zero
    }
    enum Failure: Error { case missing, compressedData, geometry }
    private(set) var arms: [JellyArm] = []
    private(set) var vertices: [Vertex] = []
    private(set) var photoFraming = JellyPhotoFraming()
    private(set) var indices: [UInt32] = []
    private(set) var body = 0..<0
    private(set) var accessories = [Range<Int>](repeating: 0..<0, count: 9)
    private(set) var keyboard = 0..<0

    init(url: URL? = Bundle.main.url(forResource: "editor", withExtension: "html")) throws {
        guard let url else { throw Failure.missing }
        let source = try String(contentsOf: url, encoding: .utf8)
        guard let start = source.range(of: "Uint8Array.from(atob('"),
              let end = source[start.upperBound...].firstIndex(of: "'"),
              let packed = Data(base64Encoded: String(source[start.upperBound..<end])) else { throw Failure.missing }
        var reader = try Reader(gzip: packed)
        var sphere: Geometry?
        var shadow = 0, bell: Range<Int> = 0..<0
        while reader.hasData {
            let header = try reader.read(UInt16.self, 4).map(Int.init)
            let (kind, count, length, mode) = (header[0], header[1], header[2], header[3])
            if kind == 99 {
                guard count == bell.count, shadow < 8 else { throw Failure.geometry }
                let map = try reader.read(UInt8.self, count)
                for (i, v) in bell.enumerated() { vertices[v].occlusion[shadow] = map[i] }
                shadow += 1
                continue
            }
            guard kind <= 10, count > 0, length > 0, length % 3 == 0, mode <= 2 else { throw Failure.geometry }
            let colors = try reader.read(UInt8.self, kind < 3 ? count * 3 : 3)
            let matrix = mode == 0 ? [] : try reader.read(Float.self, 12)
            let geo: Geometry
            if mode == 2 {
                guard let sphere, sphere.points.count == count, sphere.triangles.count == length else { throw Failure.geometry }
                geo = sphere
            } else {
                geo = try reader.geometry(count, length)
                if mode == 1 { sphere = geo }
            }
            var points = geo.points, normals = geo.normals
            if mode != 0 {
                // Instanced accessory spheres carry a row-major affine transform.
                let rows = matrix.withUnsafeBytes { $0.loadUnaligned(as: simd_float3x4.self) }
                let m = rows.transpose.columns
                let normal = simd_float3x3(m.0, m.1, m.2).inverse.transpose
                for i in points.indices {
                    points[i] = SIMD4(points[i], 1) * rows
                    normals[i] = simd_normalize(normal * normals[i])
                }
            }
            let first = vertices.count, offset = indices.count
            let base: Int
            var arm: JellyArm?
            switch kind {
            case 0: base = JellyRig.bell; bell = first..<(first + count)
            case 1:
                let ring = points.filter { $0.z > 0.16 }
                guard !ring.isEmpty, let bottom = points.map(\.z).min(), bottom < 0 else { throw Failure.geometry }
                var socket = ring.reduce(JellyPoint.zero, +) / Float(ring.count)
                socket.z = 0.105
                let limb = JellyArm(socket: socket, length: socket.z - bottom - JellyArm.cap)
                base = JellyRig.arms + arms.count * JellyRig.joints
                arm = limb; arms.append(limb)
            case 2: base = points[0].x < 0 ? JellyRig.nearEye : JellyRig.farEye
            default: base = JellyRig.ornament
            }
            for i in 0..<count {
                var k = base, weight: Float = 0
                if let arm {
                    let last = JellyRig.joints - 1
                    let joint = min(Float(last), max(0, (arm.socket.z-points[i].z)/arm.length * Float(last)))
                    let lower = min(last-1, Int(joint))
                    k += lower; weight = joint - Float(lower)
                }
                let rgb = kind < 3 ? SIMD4(colors[i], colors[i+count], colors[i+count*2], 255)
                                   : SIMD4(colors[0], colors[1], colors[2], 255)
                let point = JellyCamera.project(points[i])
                if kind >= 3 { photoFraming.include(point, ornament: kind - 2) }
                vertices.append(Vertex(point: SIMD4(point, weight),
                                       normal: SIMD4(normals[i], Float(k)), color: rgb))
            }
            indices.append(contentsOf: geo.triangles.map { UInt32(first) + $0 })
            if kind < 3 { body = 0..<indices.count }
            else {
                let old = accessories[kind-2]
                guard old.isEmpty || old.upperBound == offset else { throw Failure.geometry }
                accessories[kind-2] = (old.isEmpty ? offset : old.lowerBound)..<indices.count
            }
        }
        guard !bell.isEmpty, shadow == 8, arms.count == 4, arms.filter(\.front).count == 2,
              accessories.dropFirst().allSatisfy({ !$0.isEmpty && $0.lowerBound >= body.upperBound }) else { throw Failure.geometry }
        let board = indices.count
        makeKeyboard()
        keyboard = board..<indices.count
    }

    private struct Geometry {
        let points, normals: [JellyPoint]
        let triangles: [UInt32]
    }
    private struct Reader {
        private var data: Data
        private var offset = 0
        var hasData: Bool { offset < data.count }
        init(gzip: Data) throws {
            var stream = z_stream()
            guard inflateInit2_(&stream, 15 + 16, ZLIB_VERSION, Int32(MemoryLayout<z_stream>.size)) == Z_OK else {
                throw Failure.compressedData
            }
            defer { inflateEnd(&stream) }
            var output = Data(count: 2 * 1024 * 1024)
            let result = gzip.withUnsafeBytes { src in
                output.withUnsafeMutableBytes { dst in
                    stream.next_in = UnsafeMutablePointer(mutating: src.bindMemory(to: UInt8.self).baseAddress)
                    stream.avail_in = UInt32(src.count)
                    stream.next_out = dst.bindMemory(to: UInt8.self).baseAddress
                    stream.avail_out = UInt32(dst.count)
                    return inflate(&stream, Z_FINISH)
                }
            }
            guard result == Z_STREAM_END else { throw Failure.compressedData }
            data = output.prefix(Int(stream.total_out))
        }
        mutating func read<T>(_ type: T.Type, _ count: Int) throws -> [T] {
            let end = offset + MemoryLayout<T>.stride * count
            guard end <= data.count else { throw Failure.geometry }
            defer { offset = (end + 3) & ~3 }
            return data.withUnsafeBytes { Array($0[offset..<end].bindMemory(to: T.self)) }
        }
        mutating func geometry(_ n: Int, _ length: Int) throws -> Geometry {
            let v = try read(Int16.self, n*3), normal = try read(Int8.self, n*3), tri = try read(Int16.self, length)
            var points = [JellyPoint](repeating: .zero, count: n), normals = points
            var indices = [UInt32](repeating: 0, count: length)
            for axis in 0..<3 {
                var x = 0, index = 0
                for i in 0..<n {
                    x += Int(v[axis*n+i])
                    points[i][axis] = Float(x)/12000
                    normals[i][axis] = Float(normal[axis*n+i])/127
                }
                for i in 0..<(length/3) {
                    index += Int(tri[axis*(length/3)+i])
                    guard index >= 0, index < n else { throw Failure.geometry }
                    indices[3*i+axis] = UInt32(index)
                }
            }
            return Geometry(points: points, normals: normals, triangles: indices)
        }
    }
}

private extension JellyMesh {
    mutating func makeKeyboard() {
        solid(1.681, 0.767, 0.131, -0.106, -0.056, 0.018, [0x5C6695,0x7B88BF,0xA7B4E2,0xCBD5FF,0x616FA9])
        solid(1.618, 0.718, 0.111, -0.063, -0.048, 0.005, [0x5E6398,0x5D67A3,0x7078AF,0x7D88C2,0x3F4B8A])
        for row in -1...1 {
            for col in -2...2 where row != -1 || abs(col) != 1 {
                let space = row == -1 && col == 0
                let colors = space ? [0x8592D5,0x9EAAE1,0xB0C1EF,0xDAE8FF,0xD1E0FF] : [0x9199C0,0xA6B1DA,0xC1CCEE,0xFFFFFF,0xF7FAFF]
                let bone = row != 0 || abs(col) != 1 ? JellyRig.deck : col < 0 ? JellyRig.leftKey : JellyRig.rightKey
                solid(space ? 0.884 : 0.252, 0.169, 0.048, -0.054, 0.036, 0.018, colors, bone: bone,
                      key: [Float(col)*JellyRig.pitchX, Float(row)*0.223, 0])
            }
        }
    }

    // Five rings give the rim, beveled deck and individual keycaps real depth.
    mutating func solid(_ w: Float, _ d: Float, _ r: Float, _ bottom: Float, _ top: Float, _ bevel: Float,
                        _ colors: [Int], bone: Int = JellyRig.deck, key: JellyPoint? = nil) {
        let rings: [(Float, Float)] = [(bottom,bevel*0.64), (bottom+bevel*0.57,0), (top-bevel,0), (top-bevel*0.28,bevel*0.27), (top,bevel)]
        let n: UInt32 = 28
        for (k, ring) in rings.enumerated() {
            let start = UInt32(vertices.count), (z, inset) = ring
            for i in 0..<4 {
                for j in 0...6 {
                    let a = Float.pi*0.5*(Float(i)+Float(j)/6)
                    let x = (w/2-r)*(i == 0 || i == 3 ? 1 : -1) + (r-inset)*cos(a)
                    let y = (d/2-r)*(i < 2 ? 1 : -1) + (r-inset)*sin(a)
                    let shade = 1 + (0.035*sin(a)-0.045*cos(a))*(k == 4 ? 0.22 : 1)
                    func channel(_ shift: Int) -> UInt8 { UInt8(min(255, (Float((colors[k] >> shift) & 255)*shade).rounded())) }
                    let rgb = SIMD4(channel(16), channel(8), channel(0), key == nil ? 0 : 255)
                    vertices.append(Vertex(point: SIMD4((key ?? .zero) + [x,y,z], 0), normal: [0,0,1,Float(bone)], color: rgb))
                }
            }
            for i in 0..<n {
                let a = start+i, b = start+(i+1)%n
                if k > 0 { indices += [a-n,b-n,b,a-n,b,a] } else { indices += [start,b,a] }
                if k == 4 { indices += [start,a,b] }
            }
        }
    }
}
