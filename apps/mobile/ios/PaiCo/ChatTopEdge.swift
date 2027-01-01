import SwiftUI

extension View {
    @ViewBuilder
    func chatTopBar<Bar: View>(enabled: Bool = true, @ViewBuilder bar: () -> Bar) -> some View {
        if enabled {
            // Inset only the controls. The backdrop is a sibling of the live transcript:
            // never flatten a ScrollView (including horizontal attachments) into a shader.
            safeAreaInset(edge: .top, spacing: ChatHeaderLayout.clearance) {
                bar().frame(maxWidth: .infinity)
                    .backgroundPreferenceValue(ActivityPillCenter.self) { center in
                        ChatEdge(center: center).allowsHitTesting(false).accessibilityHidden(true)
                    }
            }
        } else {
            self
        }
    }

    func chatActivityAnchor() -> some View {
        anchorPreference(key: ActivityPillCenter.self, value: .center) { $0 }
    }

    @ViewBuilder
    func chatGlassControl() -> some View {
        if #available(iOS 26.0, *) {
            glassEffect(.regular.interactive(), in: .circle)
        } else {
            self
        }
    }

    @ViewBuilder
    func chatScrollEdge() -> some View {
        if #available(iOS 26.0, *) {
            scrollEdgeEffectHidden(true, for: .top)
        } else {
            self
        }
    }
}

private struct ActivityPillCenter: PreferenceKey {
    static let defaultValue: Anchor<CGPoint>? = nil
    static func reduce(value: inout Anchor<CGPoint>?, nextValue: () -> Anchor<CGPoint>?) {
        value = nextValue() ?? value
    }
}

struct ChatEdgeMetrics {
    let extent: CGFloat
    let transition: CGFloat
    let outerFadeStart, outerFadeEnd: CGFloat

    init(headerBottom: CGFloat, pillCenter: CGFloat?, compact: Bool) {
        // The tint and strong blur stay inside the header.
        let limit: CGFloat = compact ? 64 : pillCenter.map { max(144, ($0 + 6) / 0.84) } ?? 136
        extent = min(limit, max(1, headerBottom))
        // The first layout pass can put the pill above the window. Keep both
        // masks ordered and the 0.92 × transition tint stop past the 0.14 cap.
        let target = pillCenter.map { $0 + 6 } ?? extent * 0.8
        transition = min(extent * 0.94, max(extent * 0.16, target))
        // Overlapping fades let sharp strokes through beside the pill. Keep
        // the lighter blur intact until the stronger one has faded out.
        outerFadeStart = pillCenter == nil ? transition * 0.86 : transition
        // Only the light blur can feather into the empty gap before row one.
        outerFadeEnd = extent + (pillCenter == nil ? 0 : ChatHeaderLayout.clearance)
    }
}

private struct ChatEdge: View {
    @Environment(\.accessibilityReduceTransparency) private var reduced
    @Environment(\.verticalSizeClass) private var verticalSize
    let center: Anchor<CGPoint>?

    var body: some View {
        GeometryReader { bar in
            let frame = bar.frame(in: .global)
            let edge = ChatEdgeMetrics(headerBottom: frame.maxY,
                                       pillCenter: center.map { bar[$0].y + frame.minY },
                                       compact: verticalSize == .compact)
            let t = edge.transition / edge.extent
            ZStack {
                if !reduced {
                    EdgeBlur(strength: 0.09, start: edge.outerFadeStart / edge.outerFadeEnd, end: 1,
                             midpointOpacity: center == nil ? 0.5 : 0.72)
                        .frame(height: edge.outerFadeEnd)
                        .frame(height: edge.extent, alignment: .top)
                    EdgeBlur(strength: 0.22, start: t * 0.65, end: t)
                }
                LinearGradient(stops: [
                    .init(color: SkiffTheme.canvas, location: 0.14),
                    .init(color: SkiffTheme.canvas.opacity(reduced ? 1 : 0.55), location: reduced ? 0.94 : t * 0.92),
                    .init(color: .clear, location: 1)
                ], startPoint: .top, endPoint: .bottom)
            }
            .frame(height: edge.extent)
            .offset(y: -frame.minY)
        }
    }
}

/// Two fixed, masked backdrop passes. UIKit samples the actual pixels behind each
/// view, including hosted views, without a scroll observer or a second message list.
private struct EdgeBlur: UIViewRepresentable {
    let strength: CGFloat
    let start: CGFloat
    let end: CGFloat
    var midpointOpacity: CGFloat = 0.5

    final class Backdrop: UIVisualEffectView {
        private var animator: UIViewPropertyAnimator?
        let gradient = CAGradientLayer()

        func configure(strength: CGFloat) {
            isUserInteractionEnabled = false
            let fade = UIView()
            fade.layer.addSublayer(gradient)
            mask = fade
            // Freeze a fraction of the system blur instead of tinting the full bar
            // with an opaque material. No animation runs while messages scroll.
            let animator = UIViewPropertyAnimator(duration: 1, curve: .linear) { [weak self] in
                self?.effect = UIBlurEffect(style: .systemUltraThinMaterial)
            }
            animator.fractionComplete = strength
            self.animator = animator
        }

        override func layoutSubviews() {
            mask?.frame = bounds
            gradient.frame = bounds
            super.layoutSubviews()
        }

        func stop() { animator?.stopAnimation(true) }
    }

    func makeUIView(context: Context) -> Backdrop {
        let view = Backdrop(effect: nil)
        view.configure(strength: strength)
        return view
    }

    func updateUIView(_ view: Backdrop, context: Context) {
        // Ease in the sharp transcript rather than revealing half a stroke
        // immediately at the pill. Other masks keep their linear ramp.
        view.gradient.colors = [UIColor.black.cgColor, UIColor.black.withAlphaComponent(midpointOpacity).cgColor,
                                UIColor.clear.cgColor]
        view.gradient.locations = [start, (start + end) / 2, end].map { NSNumber(value: Double($0)) }
    }

    static func dismantleUIView(_ view: Backdrop, coordinator: ()) { view.stop() }
}
