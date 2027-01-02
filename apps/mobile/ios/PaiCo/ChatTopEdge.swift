import SwiftUI

extension View {
    @ViewBuilder
    func chatTopBar<Bar: View>(enabled: Bool = true, extraDepth: CGFloat = 0, @ViewBuilder bar: () -> Bar) -> some View {
        if enabled {
            modifier(ChatTopBar(extraDepth: extraDepth, bar: bar()))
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

struct ChatEdgeMetrics: Equatable, Sendable {
    let extent: CGFloat
    let transition: CGFloat
    let outerFadeStart, outerFadeEnd: CGFloat

    init(headerBottom: CGFloat, pillCenter: CGFloat?, compact: Bool, extraDepth: CGFloat = 0) {
        // Extend the portrait band once. The pill already has an absolute window
        // anchor, and the first row starts one clearance below the header.
        let limit: CGFloat = compact ? 64 : pillCenter.map { max(144 + extraDepth, ($0 + 6) / 0.84) } ?? (136 + extraDepth)
        extent = min(limit, max(1, headerBottom))
        // The first layout pass can put the pill above the window.
        let target = pillCenter.map { $0 + 6 } ?? extent * 0.8
        transition = min(extent * 0.94, max(extent * 0.16, target))
        outerFadeStart = pillCenter == nil ? transition * 0.86 : transition
        // Only the light blur can feather into the empty gap before row one.
        outerFadeEnd = extent + (pillCenter == nil ? 0 : ChatHeaderLayout.clearance)
    }
}

extension EnvironmentValues {
    @Entry fileprivate var chatDefocusBand: ChatEdgeMetrics?
    @Entry var inChatTranscript = false
}

private struct ChatTopBar<Bar: View>: ViewModifier {
    @Environment(\.accessibilityReduceTransparency) private var reduced
    @Environment(\.verticalSizeClass) private var verticalSize
    @State private var band: ChatEdgeMetrics?
    let extraDepth: CGFloat
    let bar: Bar

    func body(content: Content) -> some View {
        content
            .environment(\.chatDefocusBand, reduced ? nil : band)
            .safeAreaInset(edge: .top, spacing: ChatHeaderLayout.clearance) {
                bar.frame(maxWidth: .infinity)
                    .backgroundPreferenceValue(ActivityPillCenter.self) { center in
                        GeometryReader { proxy in
                            let frame = proxy.frame(in: .global)
                            let edge = ChatEdgeMetrics(headerBottom: frame.maxY,
                                                       pillCenter: center.map { proxy[$0].y + frame.minY },
                                                       compact: verticalSize == .compact,
                                                       extraDepth: reduced ? 0 : extraDepth)
                            Color.clear
                                .onChange(of: edge, initial: true) { _, value in band = value }
                                .background(alignment: .top) {
                                    if reduced {
                                        LinearGradient(stops: [
                                            .init(color: SkiffTheme.canvas, location: 0.14),
                                            .init(color: SkiffTheme.canvas, location: 0.94),
                                            .init(color: .clear, location: 1)
                                        ], startPoint: .top, endPoint: .bottom)
                                        .frame(height: edge.extent)
                                        .offset(y: -frame.minY)
                                    }
                                }
                        }
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                    }
            }
    }
}

/// Filter only SwiftUI ink inside the transcript. In particular, never flatten
/// an attachment ScrollView, UIKit host, button or the whole timeline.
struct ChatTranscriptDefocus: ViewModifier {
    @Environment(\.chatDefocusBand) private var edge
    @Environment(\.inChatTranscript) private var transcript

    func body(content: Content) -> some View {
        if transcript {
            let extent = edge?.outerFadeEnd ?? 0
            let pill = edge.flatMap { $0.outerFadeEnd > $0.extent ? $0.outerFadeStart : nil } ?? 0
            let vertical = CGSize(width: 0, height: 12)
            let horizontal = CGSize(width: 12, height: 0)
            content.visualEffect { effect, geometry in
                let frame = geometry.frame(in: .global)
                let active = extent > 0 && frame.minY < extent && frame.maxY > 0
                let band = Shader.Argument.float2(frame.minY, extent)
                return effect
                    .layerEffect(ShaderLibrary.chatDefocus(band, .float2(vertical), .float(pill)),
                                 maxSampleOffset: vertical, isEnabled: active)
                    .layerEffect(ShaderLibrary.chatDefocus(band, .float2(horizontal), .float(pill)),
                                 maxSampleOffset: horizontal, isEnabled: active)
            }
        } else {
            content
        }
    }
}
