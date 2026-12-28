import Foundation
import CoreGraphics
import Compression

enum HeaderMotion: String {
    case idle = "nap", ponder, work
}

struct PortraitMotion: Hashable {
    let action: HeaderMotion
    let rgb, ornament: Int
}

// Each little-endian directory entry locates one independent raw DEFLATE block.
private struct MotionPack {
    let bytes: Data
    let width, height, count: Int
    let directory: Int

    init?(_ name: String, ornament: Bool = false) {
        guard let url = Bundle.main.url(forResource: name, withExtension: "pma", subdirectory: "motion"),
              let data = try? Data(contentsOf: url, options: .mappedIfSafe), data.count >= 16,
              data.starts(with: (ornament ? "PMO1" : "PMA1").utf8) else { return nil }
        bytes = data
        directory = ornament ? 1040 : 16
        width = data.word(4)
        height = data.word(6)
        count = data.word(8)
        let first = directory + (count + 1) * 4
        guard count > 0, (1...65536).contains(width * height), first <= data.count,
              offset(0) == first, offset(count) == data.count else { return nil }
    }

    func offset(_ index: Int) -> Int {
        bytes.withUnsafeBytes { Int($0.loadUnaligned(fromByteOffset: directory + 4 * index, as: UInt32.self)) }
    }

    func unpack(_ index: Int, into out: inout [UInt8], skip: Int = 0) -> Bool {
        guard (0..<count).contains(index) else { return false }
        let start = offset(index) + skip, end = offset(index + 1)
        guard start >= offset(0), start < end, end <= bytes.count else { return false }
        let size = bytes.withUnsafeBytes { source in
            out.withUnsafeMutableBufferPointer { dest in
                compression_decode_buffer(dest.baseAddress!, dest.count,
                    source.bindMemory(to: UInt8.self).baseAddress! + start, end - start, nil, COMPRESSION_ZLIB)
            }
        }
        return size == out.count
    }
}

private extension Data {
    func word(_ i: Int) -> Int { Int(self[i]) | Int(self[i + 1]) << 8 }
    func float(_ i: Int) -> Float {
        withUnsafeBytes { $0.loadUnaligned(fromByteOffset: i, as: Float.self) }
    }
}

private let linear: [Float] = (0...255).map {
    let c = Double($0) / 255
    return Float(c <= 0.04045 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4))
}
private let display: [UInt8] = (0...8192).map {
    let c = Double($0) / 8192
    return UInt8((255 * (c <= 0.0031308 ? c * 12.92 : 1.055 * pow(c, 1 / 2.4) - 0.055)).rounded())
}

private typealias Pixel = SIMD4<Float>

private struct Ornament {
    let pack: MotionPack
    let palette: [Pixel]
    var ids: [UInt8]

    init?(_ id: Int) {
        guard let art = MotionPack("ornament-\(id)", ornament: true) else { return nil }
        pack = art
        ids = .init(repeating: 0, count: art.width * art.height * 2)
        palette = stride(from: 16, to: 1040, by: 4).map { i in
            let p = art.bytes
            return Pixel(linear[Int(p[i])], linear[Int(p[i+1])], linear[Int(p[i+2])], 1) * (Float(p[i+3]) / 255)
        }
    }

    // Sample both sides in premultiplied linear light, including transparent edges.
    func sample(_ u: Float, _ v: Float, _ visibility: Float) -> (Pixel, Pixel) {
        let w = pack.width, h = pack.height
        let x = u * Float(w) - 0.5, y = v * Float(h) - 0.5
        guard x >= 0, y >= 0, x < Float(w-1), y < Float(h-1) else { return (.zero, .zero) }
        let dx = x - Float(Int(x)), dy = y - Float(Int(y))
        func side(_ pos: Int) -> Pixel {
            if ids[pos] | ids[pos+1] | ids[pos+w] | ids[pos+w+1] == 0 { return .zero }
            let a = palette[Int(ids[pos])] * (1-dx) + palette[Int(ids[pos+1])] * dx
            let b = palette[Int(ids[pos+w])] * (1-dx) + palette[Int(ids[pos+w+1])] * dx
            return (a * (1-dy) + b * dy) * visibility
        }
        let pos = Int(y) * w + Int(x)
        return (side(pos), side(pos + w*h))
    }
}

actor HeaderFrames {
    struct Frame {
        let image: CGImage
        let aspect, extent: CGFloat
        let delay: Duration
    }
    nonisolated let count: Int
    private let aspect, extent: CGFloat
    private let clip: MotionPack
    private let action: HeaderMotion
    private let rgb: [Int]
    private let swap: Bool
    private var art: Ornament?
    private var planes: [UInt8]
    private static let space = CGColorSpace(name: CGColorSpace.sRGB)!

    init?(_ motion: PortraitMotion) {
        guard let pack = MotionPack(motion.action.rawValue), pack.bytes.word(14) > 0 else { return nil }
        if motion.ornament > 0 {
            guard let patch = Ornament(motion.ornament) else { return nil }
            art = patch
        }
        clip = pack
        count = pack.count
        aspect = CGFloat(pack.bytes.word(12)) / CGFloat(pack.bytes.word(14))
        extent = 1 + 26 / CGFloat(pack.bytes.word(14))
        action = motion.action
        swap = motion.ornament > 0 && motion.ornament == Int(pack.bytes[11])
        rgb = [motion.rgb >> 16, motion.rgb >> 8 & 255, motion.rgb & 255]
        planes = .init(repeating: 0, count: pack.width * pack.height * 8)
    }

    func frame(_ index: Int) -> Frame? {
        guard clip.unpack(index, into: &planes, skip: 32) else { return nil }
        let header = clip.offset(index), data = clip.bytes
        let delay = data.word(header)
        guard delay > 0 else { return nil }
        if let pack = art?.pack, !pack.unpack(data.word(header + 4), into: &art!.ids) { return nil }
        let width = clip.width, height = clip.height, n = width * height
        let scale = Float(data[10]), visibility = Float(data.word(header + 6)) / 65535
        let a = data.float(header + 8), b = data.float(header + 12), c = data.float(header + 16)
        let d = data.float(header + 20), e = data.float(header + 24), f = data.float(header + 28)
        planes.withUnsafeMutableBufferPointer { p in
            for i in 1..<p.count { p[i] &+= p[i-1] }
        }
        var output = Data(count: n * 4)
        let art = self.art, rgb = self.rgb, swap = self.swap
        output.withUnsafeMutableBytes { bytes in
            let dst = bytes.bindMemory(to: UInt8.self)
            planes.withUnsafeBufferPointer { p in
                for y in 0..<height {
                    for x in 0..<width {
                        let i = y * width + x
                        let u = a * Float(x) + b * Float(y) + c
                        let v = d * Float(x) + e * Float(y) + f
                        let (back, front) = art?.sample(u, v, visibility) ?? (.zero, .zero)
                        let body = Float(p[2*n+i]) / 255, fixed = Float(p[6*n+i]) / 255
                        let lower = (1-front.w) * (1-fixed)
                        let alpha = 1 - lower * (1-body) * (1-back.w)
                        let opacity = UInt8((255 * alpha).rounded())
                        if opacity == 0 { continue }
                        dst[4*i+3] = opacity
                        // Only the screen goes over the rim. Count its coverage once.
                        let panel = swap && p[7*n+i] != 0
                        let fg = panel ? 1-fixed : 1
                        let keep = scale * fixed * (panel ? 1 : 1-front.w)
                        for k in 0..<3 {
                            let tint = min(255, (rgb[k] * Int(p[i]) + 64) / 128 + Int(p[n+i]))
                            let base = linear[tint] * body + back[k] * (1-body)
                            let value = base * lower + keep * linear[Int(p[(3+k)*n+i])] + fg * front[k]
                            dst[4*i+k] = display[min(8192, Int((8192 * value / alpha).rounded()))]
                        }
                    }
                }
            }
        }
        guard let provider = CGDataProvider(data: output as CFData),
              let image = CGImage(width: width, height: height, bitsPerComponent: 8, bitsPerPixel: 32,
                  bytesPerRow: width * 4, space: Self.space, bitmapInfo: .init(rawValue: CGImageAlphaInfo.last.rawValue),
                  provider: provider, decode: nil, shouldInterpolate: true, intent: .defaultIntent) else { return nil }
        return Frame(image: image, aspect: aspect, extent: extent, delay: .milliseconds(delay))
    }

    func play(_ show: @MainActor (Frame) -> Void) async {
        var deadline = ContinuousClock.now
        repeat {
            for index in 0..<count {
                guard !Task.isCancelled, let next = frame(index), !Task.isCancelled else { return }
                await show(next)
                deadline = max(.now, deadline + next.delay)
                do { try await Task.sleep(until: deadline, clock: .continuous) } catch { return }
            }
        } while action != .idle
    }
}
