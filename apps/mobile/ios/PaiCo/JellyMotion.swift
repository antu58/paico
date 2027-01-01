import Foundation
import simd

enum HeaderMotion: String { case idle = "nap", device, ponder, work }

struct PortraitMotion: Hashable {
    let action: HeaderMotion
    let rgb, ornament: Int
    var camera = JellyCamera.standard
}

func jellyEase(_ a: Float, _ b: Float, _ x: Float) -> Float {
    let u = min(1, max(0, (x - a) / (b - a)))
    return u * u * (3 - 2 * u)
}

private func arc(at t: Float) -> (Float, Float, Float, Float) -> Float {
    { a, b, c, d in jellyEase(a, b, t) - jellyEase(c, d, t) }
}

/// One alternating phrase. Key travel, supporting wrists, head and delayed
/// ornament all sample this same clock, including at 60/120 Hz transitions.
struct JellyBeat {
    private static let strokes: [Float] = [0.146, 0.318, 0.485, 0.649, 0.827, 0.995, 1.156, 1.325]
    private static let bar: Float = 1.776
    struct Hand { var fall, pressure, high: Float }
    let left, right: Hand
    let show, reach, drive, check, nod, squeeze, pulse, sweep, rock, late, lead: Float
    var impact: Float { left.pressure + right.pressure }
    var swing: Float { drive * (0.238 * rock - 0.049 * (late - rock)) }
    var lag: Float { drive * (late - rock) }
    func hand(_ near: Bool) -> Hand { near ? left : right }

    init(_ t: Float, amount: Float) {
        let s = t.truncatingRemainder(dividingBy: Self.bar)
        let sign: Float = Int(t / Self.bar).isMultiple(of: 2) ? 1 : -1
        let beat = arc(at: s)
        let strength = jellyEase(0.32, 0.99, amount)
        drive = strength
        show = jellyEase(0.54, 0.982, amount)
        reach = jellyEase(0.03, 0.68, amount)
        check = beat(1.354, 1.51, 1.576, 1.748)
        nod = beat(1.57, 1.678, 1.687, 1.775)
        sweep = sign * 0.33 * check
        squeeze = beat(0.396, 0.524, 0.616, 0.743) + beat(1.077, 1.22, 1.277, 1.429)
        pulse = beat(0.112, 0.218, 0.238, 0.415) + beat(0.455, 0.552, 0.584, 0.741)
              + beat(0.792, 0.886, 0.921, 1.082) + beat(1.125, 1.223, 1.265, 1.433)
        func wave(_ delay: Float) -> Float {
            let p = s - delay, phase = 2 * Float.pi * (p - 0.212) / 0.674
            let envelope = jellyEase(0, 0.156, p) * (1 - jellyEase(1.27, 1.656, p))
            let accent = 0.83 + 0.19 * cos(Float.pi * (p - 0.214) / 0.674)
            return envelope * sign * (cos(phase) * accent + 0.085 * sin(phase * 2))
        }
        rock = wave(0); late = wave(0.086); lead = wave(-0.04)
        func wrist(_ side: Float) -> Hand {
            var h = Hand(fall: 0, pressure: 0, high: 0)
            for (i, k) in Self.strokes.enumerated() {
                let at = k - 0.019
                if (i.isMultiple(of: 2) ? -sign : sign) == side {
                    h.fall += beat(at - 0.118, at - 0.017, at + 0.062, at + 0.159)
                    h.pressure += beat(at - 0.017, at + 0.016, at + 0.026, at + 0.062)
                } else {
                    let accent: Float = i == 0 || i == 4 || i == 7 ? 1 : 0.75
                    h.high += accent * beat(at - 0.118, at + 0.009, at + 0.026, at + 0.156)
                }
            }
            h.pressure *= jellyEase(0.98, 1, amount)
            h.fall *= jellyEase(0.92, 0.98, amount)
            h.high *= strength
            return h
        }
        left = wrist(-1); right = wrist(1)
    }
}

struct JellyThought {
    let lean, answer, taps, circle, reach, lift, glance, blink, idea: Float
    init(_ t: Float, amount: Float) {
        let s = t.truncatingRemainder(dividingBy: 4), phase = arc(at: s)
        lean = amount * phase(0.6, 1.5, 2.8, 3.46)
        answer = amount * phase(2.84, 3.44, 3.46, 3.97)
        taps = phase(1.59, 1.76, 1.78, 1.98) + phase(2.10, 2.27, 2.30, 2.52)
        circle = Int(t / 4) % 3 == 2 ? 2 * .pi * jellyEase(1.80, 2.253, s) : 0
        let h = amount * phase(0.49, 1.49, 2.8, 3.57)
        reach = jellyEase(0, 0.52, h); lift = jellyEase(0.48, 1, h)
        glance = amount * phase(0.02, 0.57, 2.78, 3.36)
        blink = amount * phase(2.26, 2.49, 2.53, 2.79)
        idea = amount * phase(2.80, 3.10, 3.13, 3.57)
    }
}

struct JellyPose {
    var time: Float = 0.26, ponder: Float = 0, work: Float = 0
    var thoughts: Float = 1.76, phrase: Float = 0.146, deploy: Float = 1
    var doze: Float = 0, wake: Float = 0, flop: Float = 0, blink: Float = 0, look: Float = 0
    var poke: Float = 0, swim: Float = 0, drag: SIMD2<Float> = .zero, photo: Float = 0
}

/// Time advances only on displayed ticks. The one-shot nap wake skips precisely
/// the held pose, not any time spent offscreen. No SwiftUI state is ticked.
struct JellyClock {
    enum Schedule: Equatable { case display, idle, sleep(Float), stop }
    private(set) var action: HeaderMotion
    private(set) var time: Float = 0
    private var changed: Float = -1, lastInput: Float = 0, poked: Float = -1
    private var workStart: Float = 0.69, thinkStart: Float = 0.68
    private var from: SIMD3<Float> = .zero, target: SIMD3<Float> = .zero
    private var heldDoze: Float = 0, released: Float = -1
    private var turn: SIMD2<Float> = .zero, goal: SIMD2<Float> = .zero
    private var dragging = false
    private(set) var still: Bool

    init(_ action: HeaderMotion, still: Bool = false) {
        self.action = action; self.still = still
        target = Self.weights(action)
        if still { time = 1; lastInput = time }
    }

    private static func weights(_ action: HeaderMotion) -> SIMD3<Float> {
        switch action {
        case .idle: .zero
        case .ponder: [1, 0, 0]
        case .work: [0, 1, 0]
        case .device: [0, 0, 1]
        }
    }
    private var weights: SIMD3<Float> { from + (target - from) * jellyEase(0, 0.52, time - changed) }
    private var nap: Float { action == .idle ? time - lastInput - 60 : -1 }
    private var doze: Float {
        let d = arc(at: nap)
        return 0.38 * d(0.22, 0.93, 0.94, 1.34) + d(1.55, 3.28, 5.27, 5.53)
             + heldDoze * (1 - jellyEase(0, 0.42, time - released))
    }
    private mutating func wake() {
        if nap > 0 { heldDoze = doze; released = time }
        lastInput = time
    }
    mutating func update(_ next: HeaderMotion, still: Bool) {
        guard next != action || self.still != still else { return }
        if still || self.still {
            self = JellyClock(next, still: true)
            self.still = still
            return
        }
        wake()
        from = weights; target = Self.weights(next); changed = time; action = next
        if next == .work && from.y < 0.01 { workStart = time + 0.46 }
        if next == .ponder && from.x < 0.01 { thinkStart = time }
    }
    mutating func poke() { wake(); poked = time }
    mutating func drag(_ translation: SIMD2<Float>?) {
        wake(); dragging = translation != nil
        let d = translation ?? .zero
        goal = [0.59 * tanh(d.x / 70), 0.35 * tanh(d.y / 60)]
    }
    mutating func tick(_ dt: Float) {
        guard !still else { return }
        time += dt
        turn += (goal - turn) * (1 - exp(-dt * (dragging ? 24 : 11)))
    }
    var schedule: Schedule {
        if still { return .stop }
        if time < 0.71 || dragging || simd_length(goal - turn) > 0.001 || time - poked < 0.72 ||
            time - changed < 0.52 || time - released < 0.42 { return .display }
        // Unlike Reduce Motion, the device pose still accepts a poke or drag.
        if action == .device { return .stop }
        if action != .idle { return time - lastInput < 100 ? .display : .stop }
        if nap < 0 { return .idle }
        if nap >= 3.28 && nap < 5.27 { return .sleep((lastInput + 65.27).nextUp - time) }
        return nap >= 8 ? .stop : .display
    }
    var pose: JellyPose {
        // Keep the real action for the panel and for resuming, never freeze a gesture.
        if still { return JellyPose(photo: 1) }
        let t = time, age = t - poked, p = weights.x, photo = weights.z
        func blink(_ v: Float, _ center: Float) -> Float { 1 - jellyEase(0.015, 0.12, abs(v - center)) }
        let normal = max(blink(t.truncatingRemainder(dividingBy: 4.91), 2.26),
                         blink(t.truncatingRemainder(dividingBy: 8.18), 6.42))
        let eyes = max((1 - p - photo) * normal, blink(nap, 6.21), blink(nap, 6.54), blink(age, 0.18))
        let swim = 2.1 * (1 - jellyEase(-0.04, 0.47, t)) - 0.091 * arc(at: t)(0.34, 0.49, 0.49, 0.71)
        return JellyPose(time: t, ponder: p, work: weights.y, thoughts: max(0, t - thinkStart),
                         phrase: max(0, (action == .device ? changed : t) - workStart), deploy: jellyEase(0.26, 0.69, t), doze: doze,
                         wake: arc(at: nap)(5.27, 5.47, 5.47, 6.15), flop: sin(t * .pi / 0.34) * (1 - jellyEase(0.22, 0.7, t)),
                         blink: eyes, look: (1 - photo) * 0.13 * sin(t * 1.93), poke: age < 0.72 ? sin(age * 16) * exp(-age * 5) * 1.75 : 0,
                         swim: swim, drag: schedule == .stop ? .zero : turn, photo: photo)
    }
}
