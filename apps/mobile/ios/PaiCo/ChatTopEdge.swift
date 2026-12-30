import SwiftUI

/// Keep the scroll view adjacent to the top safe area. The system reserves the
/// measured bar for the first row, but scrolls later rows underneath it.
extension View {
    @ViewBuilder
    func chatTopBar<Bar: View>(enabled: Bool = true, @ViewBuilder bar: () -> Bar) -> some View {
        if !enabled {
            self
        } else {
            // Only the backdrop extends below the bar. Keep the gap tappable.
            let header = bar().background { ChatEdge().padding(.bottom, -16) }
            if #available(iOS 26.0, *) {
                safeAreaBar(edge: .top, spacing: 4) { header }
            } else {
                safeAreaInset(edge: .top, spacing: 4) { header }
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

private struct ChatEdge: View {
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency

    var body: some View {
        ZStack {
            if !reduceTransparency {
                Rectangle().fill(.ultraThinMaterial)
                if #unavailable(iOS 26.0) {
                    Rectangle().fill(.thinMaterial)
                        .mask(LinearGradient(colors: [.black, .clear, .clear], startPoint: .top, endPoint: .bottom))
                }
            }
            SkiffTheme.canvas.opacity(reduceTransparency ? 1 : 0.55)
        }
        .mask(alignment: .bottom) {
            VStack(spacing: 0) {
                Color.black
                LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom)
                    .frame(height: 16)
            }
        }
        .ignoresSafeArea(.container, edges: .top)
        .allowsHitTesting(false)
        .accessibilityHidden(true)
    }
}
