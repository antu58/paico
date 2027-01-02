import SwiftUI
import Metal
import OSLog

/// The title view is a sibling of the transcript (in a navigation bar on phones).
/// Give actual touches a target inside that transcript so its native pan recognizer
/// can take vertical drags, including deceleration and interactive keyboard dismissal.
/// No recognizer on the window, scroll observation, or synthetic content offsets.
final class ChatPortraitTouches {
    weak var target: ChatPortraitTouchTarget.Contact?
}

extension EnvironmentValues {
    @Entry var chatPortraitTouches: ChatPortraitTouches?
}

struct ChatPortraitTouchTarget: UIViewRepresentable {
    @Environment(\.chatPortraitTouches) private var route
    func makeUIView(context: Context) -> Contact { Contact() }
    func updateUIView(_ view: Contact, context: Context) { route?.target = view }
    static func dismantleUIView(_ view: Contact, coordinator: ()) {
        view.portrait?.cancelTracking(with: nil)
        view.portrait = nil
    }

    final class Contact: UIView {
        weak var portrait: JellySurface?
        private weak var tracked: UITouch?

        override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
            guard let touch = touches.first, portrait?.beginTracking(touch, with: event) == true else { return }
            tracked = touch
        }
        override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
            guard let tracked, touches.contains(tracked) else { return }
            if portrait?.continueTracking(tracked, with: event) != true { self.tracked = nil }
        }
        override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
            guard let tracked, touches.contains(tracked) else { return }
            self.tracked = nil
            portrait?.endTracking(tracked, with: event)
        }
        override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
            tracked = nil
            portrait?.cancelTracking(with: event)
        }
    }
}

/// The only live portrait in a chat. Changes to titles and streaming messages
/// update accessibility and the destination, not the surface or its clock.
struct ChatPortrait: View {
    @EnvironmentObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @Environment(\.accessibilityReduceMotion) private var reduced
    @State private var constrained = Self.constrained
    @State private var fallback: JellyPhotoFraming?
    @State private var visible = false
    let bot: Bot
    let paused: Bool
    let size: CGFloat
    let touches: ChatPortraitTouches
    let title, hint: String
    let open: () -> Void

    private static var constrained: Bool {
        let process = ProcessInfo.processInfo
        return process.isLowPowerModeEnabled || process.thermalState.rawValue >= ProcessInfo.ThermalState.serious.rawValue
    }
    var body: some View {
        let status = state.paiStatusLabel(bot)
        let offline = state.paiPresence(bot)?.offline == true
        let hidden = !visible || phase != .active || paused || state.showsGlobalSearch || state.showsNotificationCenter ||
            state.newRecord != nil || state.titleEdit != nil
        let motion = bot.animation(for: state.headerMotion(for: bot.id))
        Group {
            if fallback == nil, let motion {
                JellyCanvas(config: .init(motion: motion, size: size, paused: hidden,
                                          still: reduced || constrained || offline, offline: offline),
                            touches: touches, title: title, status: status, hint: hint, open: open, failure: { fallback = $0 })
            } else {
                let scale = (fallback ?? JellyPhotoFraming()).scale(for: motion)
                Button(action: open) {
                    MemberAvatar(bot: bot, size: size, variant: .chatHeader(scale))
                        .offset(y: JellyCamera.photoOffset(size))
                        .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(title).accessibilityValue(status).accessibilityHint(hint)
                .accessibilityIdentifier("skiff-chat-portrait")
            }
        }
        .onAppear { visible = true }
        .onDisappear { visible = false }
        .onReceive(NotificationCenter.default.publisher(for: .NSProcessInfoPowerStateDidChange)) { _ in constrained = Self.constrained }
        .onReceive(NotificationCenter.default.publisher(for: ProcessInfo.thermalStateDidChangeNotification)) { _ in constrained = Self.constrained }
    }
}

private struct JellyCanvas: UIViewRepresentable {
    let config: JellySurface.Config
    let touches: ChatPortraitTouches
    let title, status, hint: String
    let open: () -> Void
    let failure: (JellyPhotoFraming) -> Void
    func makeUIView(context: Context) -> JellySurface { JellySurface(frame: .zero) }
    func updateUIView(_ view: JellySurface, context: Context) {
        view.accessibilityLabel = title; view.accessibilityValue = status; view.accessibilityHint = hint
        view.open = open; view.failure = failure; view.route = touches
        view.configure(config)
    }
    static func dismantleUIView(_ view: JellySurface, coordinator: ()) { view.dispose() }
}

@MainActor final class JellySurface: UIControl {
    struct Config: Equatable {
        let motion: PortraitMotion
        let size: CGFloat
        let paused, still, offline: Bool
    }
    private static let logger = Logger(subsystem: "app.skiff", category: "chat-portrait")
    private static let resource = Task.detached(priority: .userInitiated) {
        let mesh = try JellyMesh()
        return (renderer: try? JellyRenderer(mesh: mesh), framing: mesh.photoFraming)
    }
    private let canvas = CAMetalLayer()
    private var renderer: JellyRenderer?
    private var target = JellyRenderer.Target()
    private var config: Config?
    private var load: Task<Void, Never>?
    private var rendered: JellyRig?
    private var link: CADisplayLink?
    private var wake, pendingOpen: Task<Void, Never>?
    private var last: CFTimeInterval?
    private var start = CGPoint.zero
    private var turning = false, vertical = false
    private var inFlight = 0
    private var dirty = true
    private var active = false
    private(set) var clock = JellyClock(.idle)
    private(set) var submitted = 0, completed = 0
    var drawing: Bool { link != nil }
    var sleeping: Bool { wake != nil }
    weak var route: ChatPortraitTouches?
    var open: (() -> Void)?
    var failure: ((JellyPhotoFraming) -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        isOpaque = false; backgroundColor = .clear
        canvas.isOpaque = false; canvas.pixelFormat = .bgra8Unorm
        canvas.framebufferOnly = true
        layer.addSublayer(canvas)
        isAccessibilityElement = true; accessibilityTraits = .button
        accessibilityIdentifier = "skiff-chat-portrait"
        addTarget(self, action: #selector(activate), for: .primaryActionTriggered)
    }
    required init?(coder: NSCoder) { nil }

    func configure(_ value: Config) {
        guard config != value else { return }
        if config == nil { clock = JellyClock(value.motion.action, still: value.still) }
        else { clock.update(value.motion.action, still: value.still) }
        config = value; dirty = true
        refresh()
    }
    override func didMoveToWindow() {
        super.didMoveToWindow()
        let center = NotificationCenter.default
        center.removeObserver(self, name: UIWindow.didBecomeVisibleNotification, object: nil)
        center.removeObserver(self, name: UIWindow.didBecomeHiddenNotification, object: nil)
        if let window {
            for name in [UIWindow.didBecomeVisibleNotification, UIWindow.didBecomeHiddenNotification] {
                center.addObserver(self, selector: #selector(visibilityChanged(_:)), name: name, object: window)
            }
        }
        refresh()
    }
    override var isHidden: Bool { didSet { refresh() } }
    override func layoutSubviews() {
        super.layoutSubviews()
        // Extra room for the swim-in, hats and the far edge of the turned keyboard.
        let side: CGFloat = 112
        let box = CGRect(x: bounds.midX-side/2, y: bounds.midY-side/2, width: side, height: side)
        let pixels = (side * traitCollection.displayScale).rounded()
        if canvas.frame != box || canvas.drawableSize.width != pixels {
            CATransaction.begin(); CATransaction.setDisableActions(true)
            canvas.frame = box; canvas.drawableSize = CGSize(width: pixels, height: pixels)
            CATransaction.commit(); dirty = true
        }
        refresh()
    }

    private var visible: Bool {
        guard let window, !bounds.isEmpty, !isHidden, !window.isHidden, config?.paused == false,
              window.windowScene?.activationState == .foregroundActive else { return false }
        return convert(bounds, to: window).intersects(window.bounds)
    }
    @objc private func visibilityChanged(_ note: Notification) { refresh() }
    private func refresh() {
        guard visible else { suspend(); return }
        if renderer == nil {
            guard load == nil else { return }
            load = Task { [weak self] in
                let renderer = try? await Self.resource.value.renderer
                guard let self, !Task.isCancelled else { return }
                guard let renderer else { fail("asset/pipeline"); return }
                self.renderer = renderer; self.canvas.device = renderer.device
                self.refresh()
            }
            return
        }
        guard !canvas.drawableSize.equalTo(.zero), !active || dirty else { return }
        active = true; dirty = false
        wake?.cancel(); wake = nil
        drawPose()
    }
    private func suspend() {
        active = false; stopLink()
        wake?.cancel(); wake = nil; pendingOpen?.cancel(); pendingOpen = nil
        if turning { clock.drag(nil); turning = false }
    }
    func dispose() {
        suspend(); load?.cancel(); load = nil
        config = nil; open = nil; failure = nil
    }
    private func fail(_ stage: String) {
        Self.logger.error("Portrait unavailable: \(stage, privacy: .public)")
        suspend()
        let callback = failure
        dispose()
        Task { @MainActor in
            let framing = try? await Self.resource.value.framing
            callback?(framing ?? JellyPhotoFraming())
        }
    }
    private func drawPose() {
        guard let config, let renderer, active else { return }
        guard let drawable = canvas.nextDrawable() else { fail("drawable"); return }
        let rig = JellyRig(clock.pose, arms: renderer.arms, ornament: config.motion.ornament, camera: config.motion.camera)
        let scale = Float(2 * config.size / (canvas.bounds.width * JellyCamera.span))
        guard let command = renderer.encode(rig, motion: config.motion, scale: scale, offline: config.offline,
                                            into: drawable.texture, target: &target) else { fail("encode"); return }
        command.addCompletedHandler { [weak self] buffer in
            let success = buffer.status == .completed
            Task { @MainActor in
                guard let self else { return }
                self.inFlight -= 1
                if success { self.completed += 1 }
                else if self.visible { self.fail("command") }
            }
        }
        inFlight += 1
        command.present(drawable); command.commit()
        rendered = rig; submitted += 1
        schedule()
    }
    private func stopLink() {
        link?.invalidate(); link = nil; last = nil
    }
    private func schedule() {
        let next = clock.schedule
        switch next {
        case .stop: stopLink()
        case .sleep(let delay):
            stopLink()
            wake = Task { [weak self] in
                do { try await Task.sleep(for: .seconds(Double(delay))) } catch { return }
                guard let self, self.visible else { return }
                self.wake = nil
                self.clock.tick(delay); self.drawPose()
            }
        case .idle, .display:
            guard let screen = window?.windowScene?.screen else { suspend(); return }
            let rate = next == .idle ? 20 : Float(screen.maximumFramesPerSecond)
            if link == nil {
                let timer = screen.displayLink(withTarget: self, selector: #selector(tick(_:)))
                timer?.add(to: .main, forMode: .common)
                link = timer
            }
            if link?.preferredFrameRateRange.preferred != rate {
                link?.preferredFrameRateRange = .init(minimum: min(rate, 60), maximum: rate, preferred: rate)
            }
        }
    }
    @objc private func tick(_ sender: CADisplayLink) {
        guard visible else { suspend(); return }
        // Drop a tick rather than block input on a saturated GPU/drawable pool.
        guard inFlight < 2 else { return }
        let dt = sender.targetTimestamp - (last ?? sender.timestamp)
        last = sender.targetTimestamp
        clock.tick(Float(max(0, min(dt, 1.0/15))))
        drawPose()
    }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        let hit = super.hitTest(point, with: event)
        guard hit === self, event?.type == .touches, let target = route?.target,
              let window, target.window === window else { return hit }
        target.portrait = self
        return target
    }
    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        if isTracking { return bounds.contains(point) }
        guard active, let renderer, let config, let rendered, bounds.contains(point) else { return false }
        let k = Float(JellyCamera.span / config.size)
        return renderer.contains(SIMD2(Float(point.x-bounds.midX), Float(bounds.midY-point.y))*k,
                                 rig: rendered, ornament: config.motion.ornament)
    }
    override func beginTracking(_ touch: UITouch, with event: UIEvent?) -> Bool {
        guard active, pendingOpen == nil else { return false }
        start = touch.location(in: self); vertical = false; turning = false
        return true
    }
    override func continueTracking(_ touch: UITouch, with event: UIEvent?) -> Bool {
        guard active else { return false }
        let point = touch.location(in: self), x = point.x-start.x, y = point.y-start.y
        if !turning && hypot(x,y) > 4 {
            vertical = abs(y) > abs(x)
            if vertical { return false }
            turning = true
        }
        if turning && !clock.still {
            clock.drag([Float(x), Float(y)])
            wake?.cancel(); wake = nil; schedule()
        }
        return true
    }
    override func endTracking(_ touch: UITouch?, with event: UIEvent?) {
        defer { finishTurn() }
        guard !turning, !vertical, let p = touch?.location(in: self), hypot(p.x-start.x,p.y-start.y) < 5 else { return }
        activate()
    }
    override func cancelTracking(with event: UIEvent?) { finishTurn() }
    private func finishTurn() {
        if turning { clock.drag(nil); turning = false }
    }
    override var canBecomeFocused: Bool { true }
    override func accessibilityActivate() -> Bool { activate(); return true }
    override var keyCommands: [UIKeyCommand]? {
        [" ", "\r"].map { UIKeyCommand(input: $0, modifierFlags: [], action: #selector(activate)) }
    }
    @objc private func activate() {
        guard visible, pendingOpen == nil else { return }
        if !active || clock.still || UIAccessibility.isVoiceOverRunning { open?(); return }
        clock.poke(); wake?.cancel(); wake = nil; schedule()
        pendingOpen = Task { [weak self] in
            do { try await Task.sleep(for: .milliseconds(170)) } catch { return }
            guard let self else { return }
            self.pendingOpen = nil
            if self.visible { self.open?() }
        }
    }
}
