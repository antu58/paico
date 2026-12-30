import SwiftUI

/// Keep the scroll view adjacent to the top safe area. The system reserves the
/// measured bar for the first row, but scrolls later rows underneath it.
extension View {
    @ViewBuilder
    func chatTopBar<Bar: View>(enabled: Bool = true, @ViewBuilder bar: () -> Bar) -> some View {
        if !enabled {
            self
        } else if #available(iOS 26.0, *) {
            // Keep the gap outside the bar's hit area as messages scroll behind it.
            safeAreaBar(edge: .top, spacing: 4) { bar() }
        } else {
            safeAreaInset(edge: .top, spacing: 4) {
                bar().background { LegacyChatEdge() }
            }
        }
    }

    // iPhone controls already get glass from the system toolbar.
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
            scrollEdgeEffectStyle(.soft, for: .top)
        } else {
            self
        }
    }
}

private struct LegacyChatEdge: View {
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency

    var body: some View {
        ZStack {
            if reduceTransparency {
                SkiffTheme.canvas
            } else {
                Rectangle().fill(.ultraThinMaterial)
                    .mask(LinearGradient(stops: [
                        .init(color: .black, location: 0.32),
                        .init(color: .black.opacity(0.84), location: 0.60),
                        .init(color: .black.opacity(0.18), location: 0.88),
                        .init(color: .clear, location: 1)
                    ], startPoint: .top, endPoint: .bottom))
                Rectangle().fill(.thinMaterial)
                    .mask(LinearGradient(colors: [.black, .clear, .clear], startPoint: .top, endPoint: .bottom))
            }
        }
        .ignoresSafeArea(.container, edges: .top)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}
