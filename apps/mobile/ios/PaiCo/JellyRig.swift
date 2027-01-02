import simd
import Foundation

// E camera: all animation happens in its orthographic axes. The bind points
// and wrist tangents below are in the editor's Z-up coordinates.
typealias JellyPoint = SIMD3<Float>
private typealias Matrix = simd_float4x4

private func transform(_ point: JellyPoint = .zero, pitch: Float = 0, yaw: Float = 0, roll: Float = 0,
                       scale: JellyPoint = .one) -> Matrix {
    let a = cos(pitch), b = sin(pitch), c = cos(yaw), d = sin(yaw), e = cos(roll), f = sin(roll)
    return Matrix(SIMD4(c*e, c*f, -d, 0) * scale.x,
                  SIMD4(b*d*e-a*f, b*d*f+a*e, b*c, 0) * scale.y,
                  SIMD4(a*d*e+b*f, a*d*f-b*e, a*c, 0) * scale.z, SIMD4(point, 1))
}

private extension simd_float4x4 {
    func point(_ p: JellyPoint) -> JellyPoint { (self * SIMD4(p, 1)).xyz }
    func vector(_ v: JellyPoint) -> JellyPoint { (self * SIMD4(v, 0)).xyz }
    func about(_ p: JellyPoint) -> Self {
        var m = self
        m.columns.3 += SIMD4(p - vector(p), 0)
        return m
    }
}

extension SIMD4 where Scalar == Float {
    var xyz: JellyPoint { JellyPoint(x, y, z) }
}

enum JellyCamera {
    static let span: CGFloat = 2.1
    static let standard = SIMD2<Int>(-3300, -1600)
    static let pivot = project([0, 0, 0.5066944 / cos(-16 * Float.pi / 180)])
    static func photoOffset(_ size: CGFloat) -> CGFloat { -size * CGFloat(pivot.y) / span }
    static let axes = view(SIMD2<Float>(standard))

    private static func view(_ angle: SIMD2<Float>) -> simd_float4x4 {
        let yaw = angle.x * .pi / 18000, tilt = angle.y * .pi / 18000
        return Matrix(SIMD4(cos(yaw), -sin(yaw)*sin(tilt), sin(yaw)*cos(tilt), 0),
                      SIMD4(sin(yaw), cos(yaw)*sin(tilt), -cos(yaw)*cos(tilt), 0),
                      SIMD4(0, cos(tilt), sin(tilt), 0), SIMD4(0, 0, 0, 1))
    }

    // Mesh vertices already live in E. Rotate back through the editor's
    // model-space pivot without changing the portrait's scale or baseline.
    static func photo(_ camera: SIMD2<Int>, amount: Float) -> simd_float4x4 {
        guard amount > 0, camera != standard else { return matrix_identity_float4x4 }
        var delta = SIMD2<Float>(camera) - SIMD2<Float>(standard)
        delta.x = delta.x.remainder(dividingBy: 36000)
        let angle = SIMD2<Float>(standard) + delta * amount
        return (view(angle) * axes.transpose).about(pivot)
    }
    static let facing = axes.transpose.columns.2.xyz
    private static let center = JellyPoint(-4.2643914, -6.5665874, -1.718033) - 8 * facing
    static func project(_ p: JellyPoint) -> JellyPoint { axes.vector(p - center) + [0, 0.084, 0.07] }
}

/// The editor widens non-E photos only when a projected extremity needs
/// extra room. Undo that transparent margin, not the user's camera angle.
struct JellyPhotoFraming {
    private static let editorSpan: Float = 2.472917
    private static let padding: Float = 0.018
    private var edges: [Int: [JellyPoint]] = [:]

    mutating func include(_ point: JellyPoint, ornament: Int) {
        let p = point - JellyCamera.pivot
        // Retain only vertices capable of expanding the frame at any angle.
        if 2 * simd_length(p) + Self.padding > Self.editorSpan {
            edges[ornament, default: []].append(p)
        }
    }

    func scale(for motion: PortraitMotion?) -> CGFloat {
        var span = Self.editorSpan
        if let motion, motion.camera != JellyCamera.standard, let points = edges[motion.ornament] {
            let rotation = JellyCamera.photo(motion.camera, amount: 1)
            for p in points {
                let q = rotation.vector(p)
                span = max(span, 2 * max(abs(q.x), abs(q.y)) + Self.padding)
            }
        }
        return CGFloat(span) / JellyCamera.span
    }
}

struct JellyArm {
    static let cap: Float = 0.101
    let socket: JellyPoint
    let length: Float
    var front: Bool { socket.y < 0 }
    var side: Float { socket.x < 0 ? -1 : 1 }
    var near: Bool { front && side < 0 }
    func bind(_ u: Float) -> JellyPoint { JellyCamera.project(socket - [0, 0, length * u]) }
}

struct JellyRig {
    // One palette for the whole mesh. 71 affine matrices at 48 bytes each fit
    // in a single small Metal constant buffer, independent of vertex count.
    static let bell = 0, ornament = 1, nearEye = 2, farEye = 3, arms = 4, joints = 16
    static let deck = arms + 4 * joints, leftKey = deck + 1, rightKey = deck + 2
    static let pitchX: Float = 0.307, travel: Float = 0.041
    private(set) var bones = [simd_float3x4](repeating: .init(), count: rightKey + 1)
    let curve: Float
    let beat: JellyBeat

    private mutating func store(_ i: Int, _ m: Matrix) {
        let rows = m.transpose.columns
        bones[i] = simd_float3x4(rows.0, rows.1, rows.2)
    }

    init(_ pose: JellyPose, arms: [JellyArm], ornament: Int, camera: SIMD2<Int> = JellyCamera.standard) {
        let t = pose.time, w = pose.work, p = pose.ponder, d = pose.doze, a = pose.wake
        let h = JellyThought(pose.thoughts, amount: p * (1 - jellyEase(0.84, 0.92, w)))
        let g = JellyBeat(pose.phrase, amount: w * pose.deploy)
        beat = g
        let up = max(0, pose.drag.y), joint = jellyEase(0.015, 0.58, w)
        // The keyboard follows the user's rotation, never the head swing.
        let stage = transform([0, pose.swim + 0.138*w + 0.105*up*w, 0],
                              pitch: pose.drag.y * 0.095 * joint, yaw: pose.drag.x * 0.59 * joint)
                  * JellyCamera.photo(camera, amount: pose.photo)
        let drift = 1 - pose.photo
        let hat = ornament == 8 || ornament == 6
        let room: Float = hat ? w : 0, drive = g.drive, impact = g.impact * (1 - drive)
        let bob = drift*0.027*sin(t*2.12) + h.glance*0.04 + h.idea*0.057
        let lift = drive * ((hat ? 0.011 : 0.044) - 0.094*g.pulse + 0.023*g.late)
        var y = bob + lift - 0.092*room - 0.033*d + 0.097*a + 0.068*pose.poke*(1 - 0.68*room)
        y += 0.03*p + 0.16*up*p + w*(0.034*g.check - 0.019*impact - 0.031*g.nod)
        var pitch = pose.drag.y*(1-joint)*(1-0.38*p) + 0.24*d + w*(0.102 - 0.136*g.check + 0.079*g.nod + 0.017*impact)
        pitch += drive*(0.094*g.pulse - 0.08 + 0.074*g.check) - 0.05*h.glance - 0.046*pose.flop
        let yaw = pose.drag.x*(1-joint) + 0.024*pose.look + 0.044*w*g.sweep - 0.045*drive*g.late
        var roll = h.lean*0.21 - h.answer*0.091 - 0.32*d + 0.065*a + drift*0.014*sin(t*1.36) + pose.poke*0.032
        roll += g.swing + w*(1-drive)*0.019*(g.left.fall - g.right.fall)
        let body = transform([-0.097*drive*g.lead, y, 0], pitch: pitch, yaw: yaw, roll: roll)
        let bell = stage * body
        let bounce = drift*0.02*sin(t*3) + 0.015*g.lag + 0.055*pose.flop - 0.026*pose.poke*(1-0.6*room)
        var lag = 0.115*g.lag + drift*0.038*sin(t*2.12-0.7) - pose.flop*0.13 + pose.poke*0.11
        lag += w*(0.017*impact - 0.026*g.nod) + d*0.063

        var closed = pose.blink*(1-drive*g.check) + drive*(0.12 + 0.385*g.squeeze - 0.12*g.check)
        closed = min(1, max(0, closed + d*1.25 + h.blink + pose.poke*0.48))
        curve = closed*2.9
        store(Self.bell, bell)
        store(Self.ornament, bell * transform([0, bounce, 0], roll: lag).about([0, 0.65, 0]))
        let gaze = 0.012 - 0.047*g.check + 0.076*g.sweep + 0.011*(g.right.fall-g.left.fall)
        let dx = -0.027*drive*g.lead + 0.027*pose.look + w*gaze - 0.048*h.glance + 0.042*h.idea
        let dy = drive*(0.058-0.05*g.check) + 0.070*h.glance + 0.035*h.idea + w*(-0.064+0.096*g.check-0.012*impact)
        for near in [true, false] {
            let pivot: JellyPoint = near ? [0.235, 0.385, 0.65] : [0.745, 0.30, 0.36]
            let dz = 0.017*closed + 0.038*w + max(0, -dx)*(near ? 0.43 : 1.14)
            let scale = JellyPoint(1+closed*0.14+0.12*a, 1-0.86*closed+0.16*a, 1)
            store(near ? Self.nearEye : Self.farEye, bell * transform([dx,dy,dz], scale: scale).about(pivot))
        }
        let plane = transform([0.866, -0.791 + 0.008*sin(pose.phrase*2.2), 1.481], pitch: -0.91, yaw: 0.51, roll: 0.015)
        if g.show > 0 {
            let inset = 1 - g.show
            let deck = stage * plane * transform([0.32*inset, 0, -0.15*inset], roll: -0.12*inset, scale: .init(repeating: g.show))
            store(Self.deck, deck)
            store(Self.leftKey, deck * transform([0, 0, -Self.travel*g.left.pressure]))
            store(Self.rightKey, deck * transform([0, 0, -Self.travel*g.right.pressure]))
        }
        let desk = body.inverse * plane
        for (i, arm) in arms.enumerated() {
            let start = Self.arms + i * Self.joints
            let phase = 2.3*t + arm.side*1.3 + (arm.front ? 0 : 1.15)
            let wake = arm.socket * a * (arm.front ? 0.4 : 0.2)
            let sway = 0.017*sin(phase) + 0.022*d + 0.016*pose.flop*arm.side
            let x = sway + arm.side*0.012 + wake.x + (arm.front ? 0 : -0.087 + 0.088*g.lag)
            let y = 0.018*cos(phase) - 0.026*pose.flop + wake.y, z = -0.011*(1+sin(phase)) - 0.04*a
            let offset = JellyPoint(x,y,z) * drift
            let typing = arm.front && g.reach > 0 ? Typing(arm, g, desk) : nil
            // Station zero is shared with the rigid bell in every state.
            store(start, bell)
            for k in 1..<Self.joints {
                let u = Float(k) / Float(Self.joints - 1)
                var pose = Joint(offset * (u*u), tangent: offset * (2*u) - [0,0,arm.length])
                if let typing {
                    pose.blend(typing.sample(arm, u), amount: g.reach)
                    pose.offset.z -= 0.71*g.reach*(1-g.reach)*jellyEase(0, 0.57, u)
                }
                if arm.near && h.reach > 0 { pose.blend(arm.cradle(u, h), amount: h.reach) }
                let axes = JellyCamera.axes
                let joint = axes * transform(pose.offset, pitch: pose.pitch) * transform(yaw: pose.bend) * axes.transpose
                store(start + k, bell * joint.about(arm.bind(u)))
            }
        }
    }
}

private struct Joint {
    var offset: JellyPoint
    var pitch, bend: Float
    init(_ offset: JellyPoint, tangent: JellyPoint, wrap: Float = .pi) {
        self.offset = offset
        pitch = atan2(tangent.y, -tangent.z)
        if pitch > wrap { pitch -= 2 * .pi }
        bend = -atan2(tangent.x, hypot(tangent.y, tangent.z))
    }
    mutating func blend(_ target: Self, amount: Float) {
        offset += (target.offset-offset)*amount
        pitch += (target.pitch-pitch)*amount; bend += (target.bend-bend)*amount
    }
}

private extension JellyArm {
    func cradle(_ u: Float, _ h: JellyThought) -> Joint {
        let circle = 1 - cos(h.circle), v = 1-u
        let b = JellyPoint(socket.x, socket.y, -0.448)
        let c = JellyPoint(-0.974, -0.835 - 0.343*h.lift, -0.505 - 0.077*h.lift)
        let x = -0.565 + 0.075*h.taps - 0.062*sin(h.circle)
        let y = -1.055 + 0.036*h.taps - 0.018*circle
        let z = -0.344 + 0.429*h.lift + 0.073*h.taps + 0.043*circle
        let d = JellyPoint(x,y,z)
        let pt = socket*(v*v*v) + b*(3*v*v*u) + c*(3*v*u*u) + d*(u*u*u)
        let tangent = (b-socket)*(v*v) + (c-b)*(2*v*u) + (d-c)*(u*u)
        let nativeCurve = JellyPoint(0.032*u*u*u*u, 0.043*pow(u, 1.6), length*u)
        return Joint(pt - socket + nativeCurve, tangent: tangent, wrap: 0)
    }
}

/// Cubic Hermite segments leave the socket along -Z, curl outside the rim,
/// and meet the moving key along its normal. The round cap extends one radius
/// past the final bind station, so contact stays exact even in side view.
private struct Typing {
    let points, slopes: [JellyPoint]
    init(_ arm: JellyArm, _ g: JellyBeat, _ desk: Matrix) {
        let side = arm.side, col = side*JellyRig.pitchX, h = g.hand(arm.near)
        let flick = h.high*(1-h.fall)
        let gap = (1-h.fall)*(0.11 + 0.012*g.check + 0.052*g.drive + 0.248*h.high)
        let lift = gap - JellyRig.travel*h.pressure
        let x = arm.socket.x, y = arm.socket.y
        let p = [arm.bind(0), JellyCamera.project([x, y-0.116, side > 0 ? -0.167 : -0.226]),
                 JellyCamera.project([x-(side > 0 ? 0.004 : 0.04), -0.854, side > 0 ? -0.187 : -0.251]),
                 desk.point([col+side*0.043*flick, 0.48, 0.122+0.155*flick]),
                 desk.point([col+side*0.084*flick, 0.229+0.046*flick, 0.217+lift*0.54+0.060*flick]),
                 desk.point([col+side*0.063*flick, 0.054*flick, 0.036+JellyArm.cap+lift])]
        points = p
        slopes = [-0.38 * JellyCamera.axes.columns.2.xyz, (p[2]-p[0])*0.5, (p[3]-p[1])*0.5,
                  (p[4]-p[2])*0.5, (p[5]-p[3])*0.5, -0.231 * desk.columns.2.xyz]
    }
    func sample(_ arm: JellyArm, _ u: Float) -> Joint {
        let j = min(4, Int(u*5)), r = u*5 - Float(j), s = 1-r
        func combine(_ a: Float, _ b: Float, _ c: Float, _ d: Float) -> JellyPoint {
            points[j]*a + points[j+1]*b + slopes[j]*c + slopes[j+1]*d
        }
        let pt = combine(s*s*(1+2*r), r*r*(1+2*s), r*s*s, -s*r*r)
        let tangent = combine(-6*r*s, 6*r*s, s*(1-3*r), r*(3*r-2))
        let native = JellyCamera.axes.transpose
        return Joint(native.vector(pt - arm.bind(u)), tangent: native.vector(tangent), wrap: .pi*0.75)
    }
}
