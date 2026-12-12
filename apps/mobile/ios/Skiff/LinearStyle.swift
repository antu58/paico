import SwiftUI
import UIKit

/// Skiff's unified Linear-inspired design tokens, mapped 1:1 to apps/web/src/styles.css.
/// Dynamic UIKit colors automatically follow SwiftUI's preferredColorScheme and runtime changes.
enum LinearStyle {
    private static func rgb(_ hex: UInt32, alpha: CGFloat = 1) -> UIColor {
        UIColor(red: CGFloat((hex >> 16) & 255) / 255,
                green: CGFloat((hex >> 8) & 255) / 255,
                blue: CGFloat(hex & 255) / 255, alpha: alpha)
    }

    static func adaptive(dark: UInt32, light: UInt32, darkAlpha: CGFloat = 1, lightAlpha: CGFloat = 1) -> Color {
        Color(uiColor: UIColor { traits in
            traits.userInterfaceStyle == .dark ? rgb(dark, alpha: darkAlpha) : rgb(light, alpha: lightAlpha)
        })
    }

    // Surfaces (aligned with apps/web/src/styles.css)
    static let canvas = adaptive(dark: 0x08090A, light: 0xFFFFFF)
    static let sidebar = adaptive(dark: 0x0F1011, light: 0xF7F8F9)
    static let rail = sidebar
    static let surface = adaptive(dark: 0x141517, light: 0xF0F1F4)
    static let card = adaptive(dark: 0x141517, light: 0xF7F8F9)
    static let input = adaptive(dark: 0x141517, light: 0xFFFFFF)
    static let raised = adaptive(dark: 0x191A1B, light: 0xF0F1F4)
    static let hover = raised
    static let selected = adaptive(dark: 0x1F2023, light: 0xE9EBEF)
    static let paiAvatar = adaptive(dark: 0x23252A, light: 0xE2E5EA)
    static let paiAvatarSelected = adaptive(dark: 0x2C2E34, light: 0xDCE0E6)
    static let floatingBg = adaptive(dark: 0x1B1C1E, light: 0xFFFFFF)
    static let floatingHover = adaptive(dark: 0xFFFFFF, light: 0x0F172A, darkAlpha: 0.07, lightAlpha: 0.045)
    static let floatingDivider = adaptive(dark: 0xFFFFFF, light: 0x0F172A, darkAlpha: 0.07, lightAlpha: 0.06)
    static let scrim = adaptive(dark: 0x000000, light: 0x111318, darkAlpha: 0.50, lightAlpha: 0.32)

    // Borders
    static let line = adaptive(dark: 0x23252A, light: 0xE4E6EB)
    static let sidebarGuide = adaptive(dark: 0x26282E, light: 0xDFE2E8)
    static let sidebarCount = adaptive(dark: 0x62666D, light: 0x8C93A0)
    static let lineStrong = adaptive(dark: 0x34343A, light: 0xD2D5DC)
    static let hairlineBorder = adaptive(dark: 0xFFFFFF, light: 0x111318, darkAlpha: 0.08, lightAlpha: 0.08)

    // Typography ink
    static let ink = adaptive(dark: 0xF7F8F8, light: 0x111318)
    static let inkMuted = adaptive(dark: 0xD0D6E0, light: 0x363B45)
    static let muted = adaptive(dark: 0x8A8F98, light: 0x5E6470)
    static let weak = adaptive(dark: 0x62666D, light: 0x717782)

    // Single chromatic accent (Linear lavender-blue)
    static let accent = Color(uiColor: rgb(0x5E6AD2))
    static let accentStrong = Color(uiColor: rgb(0x7170FF))
    static let accentFocus = Color(uiColor: rgb(0x5E69D1))
    static let accentText = adaptive(dark: 0xA4AAFF, light: 0x515DC4)
    static let onAccent = Color.white
    static let active = adaptive(dark: 0x7170FF, light: 0x515DC4)
    static let focus = accentFocus

    // Chat composer send / stop / disabled neutral action buttons
    static let composerSendBg = adaptive(dark: 0xF7F8F8, light: 0x181818)
    static let composerSendFg = adaptive(dark: 0x0E0F12, light: 0xFFFFFF)
    static let composerSendDisabledBg = adaptive(dark: 0x3D4047, light: 0x858585)
    static let composerSendDisabledFg = adaptive(dark: 0x9AA0AA, light: 0xFFFFFF)
    static let composerStopBg = adaptive(dark: 0x2A2C31, light: 0xF2F2F2)
    static let composerStopFg = adaptive(dark: 0xF7F8F8, light: 0x181818)

    // Semantic colors
    static let amber = adaptive(dark: 0xD5AF76, light: 0x916326)
    static let amberBg = adaptive(dark: 0x221E18, light: 0xFCF8EE)
    static let amberLine = adaptive(dark: 0x3D3325, light: 0xE9DCC1)
    static let runningBookmarkSurface = adaptive(dark: 0x221D15, light: 0xFAF4E8)
    static let runningBookmarkBorder = adaptive(dark: 0x423624, light: 0xE5D5B7)
    static let runningBookmarkInk = adaptive(dark: 0xE5C693, light: 0x6E4D1F)
    static let success = adaptive(dark: 0x47BA69, light: 0x25833D)
    static let successBg = adaptive(dark: 0x17271C, light: 0xEDF7EF)
    static let danger = adaptive(dark: 0xEC8589, light: 0xB84043)
    static let dangerBg = adaptive(dark: 0x352124, light: 0xFBEDEE)
    static let dangerStrong = Color(uiColor: rgb(0xB84043))
    static let unread = adaptive(dark: 0xE06364, light: 0xC44249)

    // Four-state session ring colors
    static let statusRunning = adaptive(dark: 0xE8A25C, light: 0xC46B1E)
    static let statusAttention = adaptive(dark: 0xEC777C, light: 0xD44750)
    static let statusComplete = adaptive(dark: 0x52BF78, light: 0x268B49)
    static let statusCompleteRead = adaptive(dark: 0x8A8F98, light: 0x717782)

    // Terminal
    static let terminal = Color(uiColor: rgb(0x0F1011))
    static let terminalInk = Color(uiColor: rgb(0xD0D6E0))

    // Geometry
    static let hairline: CGFloat = 1
    static let radiusSM: CGFloat = 6
    static let radiusMD: CGFloat = 8
    static let radiusLG: CGFloat = 12
    static let radiusXL: CGFloat = 14
}

typealias SkiffTheme = LinearStyle

// MARK: - Dividers & Surfaces

struct LinearDivider: View {
    var vertical = false
    var color: Color = SkiffTheme.line
    var body: some View {
        Rectangle().fill(color)
            .frame(width: vertical ? SkiffTheme.hairline : nil,
                   height: vertical ? nil : SkiffTheme.hairline)
            .accessibilityHidden(true)
    }
}

typealias SkiffHairlineDivider = LinearDivider

extension View {
    func linearPanel(_ fill: Color = SkiffTheme.card, radius: CGFloat = SkiffTheme.radiusLG,
                     border: Color = SkiffTheme.line, width: CGFloat = SkiffTheme.hairline) -> some View {
        background(fill, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: radius, style: .continuous)
                    .strokeBorder(border, lineWidth: width)
                    .allowsHitTesting(false)
            }
    }

    func skiffFloating(radius: CGFloat = 13) -> some View {
        modifier(SkiffFloatingModifier(radius: radius))
    }

    func skiffCanvasBackground() -> some View {
        background(SkiffTheme.canvas.ignoresSafeArea())
            .foregroundStyle(SkiffTheme.ink)
    }
}

private struct SkiffFloatingModifier: ViewModifier {
    @Environment(\.colorScheme) private var scheme
    let radius: CGFloat

    func body(content: Content) -> some View {
        content
            .background(SkiffTheme.floatingBg, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: radius, style: .continuous)
                    .strokeBorder(scheme == .dark ? Color.white.opacity(0.09) : Color(red: 15/255, green: 23/255, blue: 42/255).opacity(0.08), lineWidth: 1)
                    .allowsHitTesting(false)
            }
            .shadow(color: scheme == .dark ? Color.black.opacity(0.45) : Color(red: 15/255, green: 23/255, blue: 42/255).opacity(0.08),
                    radius: scheme == .dark ? 10 : 6, y: scheme == .dark ? 6 : 3)
            .shadow(color: scheme == .dark ? Color.black.opacity(0.55) : Color(red: 15/255, green: 23/255, blue: 42/255).opacity(0.12),
                    radius: scheme == .dark ? 28 : 22, y: scheme == .dark ? 16 : 12)
    }
}

// MARK: - Cards & Rows

struct SkiffCard<Content: View>: View {
    var fill: Color = SkiffTheme.card
    var padding: CGFloat = 14
    var radius: CGFloat = SkiffTheme.radiusLG
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            content()
        }
        .padding(padding)
        .frame(maxWidth: .infinity, alignment: .leading)
        .linearPanel(fill, radius: radius)
    }
}

struct SkiffGroupedCard<Content: View>: View {
    var fill: Color = SkiffTheme.card
    var radius: CGFloat = SkiffTheme.radiusLG
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .clipShape(RoundedRectangle(cornerRadius: radius, style: .continuous))
        .linearPanel(fill, radius: radius)
    }
}

struct SkiffSectionHeader<Trailing: View>: View {
    let title: String
    @ViewBuilder let trailing: () -> Trailing

    init(_ title: String, @ViewBuilder trailing: @escaping () -> Trailing) {
        self.title = title
        self.trailing = trailing
    }

    var body: some View {
        HStack(spacing: 8) {
            Text(title)
                .font(.system(size: 12, weight: .semibold))
                .foregroundStyle(SkiffTheme.muted)
            Spacer(minLength: 8)
            trailing()
        }
        .frame(minHeight: 24)
        .padding(.horizontal, 2)
    }
}

extension SkiffSectionHeader where Trailing == EmptyView {
    init(_ title: String) {
        self.title = title
        self.trailing = { EmptyView() }
    }
}

struct SkiffSurfaceRow<Leading: View, Trailing: View>: View {
    var title: String
    var subtitle: String? = nil
    var titleColor: Color = SkiffTheme.ink
    var chevron: Bool = false
    @ViewBuilder let leading: () -> Leading
    @ViewBuilder let trailing: () -> Trailing

    init(title: String, subtitle: String? = nil, titleColor: Color = SkiffTheme.ink, chevron: Bool = false,
         @ViewBuilder leading: @escaping () -> Leading = { EmptyView() },
         @ViewBuilder trailing: @escaping () -> Trailing = { EmptyView() }) {
        self.title = title
        self.subtitle = subtitle
        self.titleColor = titleColor
        self.chevron = chevron
        self.leading = leading
        self.trailing = trailing
    }

    var body: some View {
        HStack(spacing: 11) {
            leading()
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.system(size: 14, weight: .medium))
                    .foregroundStyle(titleColor)
                    .lineLimit(1)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.system(size: 12))
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(2)
                }
            }
            Spacer(minLength: 8)
            trailing()
            if chevron {
                Image(systemName: "chevron.right")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(SkiffTheme.weak)
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
        .frame(minHeight: 46, alignment: .leading)
        .contentShape(Rectangle())
    }
}

struct SkiffLabeledValueRow: View {
    let label: String
    let value: String
    var monospaced = false
    var body: some View {
        HStack(spacing: 12) {
            Text(label)
                .font(.system(size: 14))
                .foregroundStyle(SkiffTheme.muted)
            Spacer(minLength: 8)
            Text(value)
                .font(monospaced ? .system(size: 13, design: .monospaced) : .system(size: 14, weight: .medium))
                .monospacedDigit()
                .foregroundStyle(SkiffTheme.ink)
                .lineLimit(1)
                .truncationMode(.tail)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
        .frame(minHeight: 44)
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Inputs

struct SkiffFieldLabel: View {
    let title: String
    init(_ title: String) { self.title = title }
    var body: some View {
        Text(title)
            .font(.system(size: 13, weight: .medium))
            .foregroundStyle(SkiffTheme.inkMuted)
    }
}

struct SkiffInputFrame<Content: View>: View {
    var focused: Bool = false
    var minHeight: CGFloat = 44
    var fill: Color = SkiffTheme.input
    @ViewBuilder let content: () -> Content

    var body: some View {
        content()
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .frame(minHeight: minHeight, alignment: .leading)
            .background(fill, in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
                    .strokeBorder(focused ? SkiffTheme.accentFocus : SkiffTheme.line, lineWidth: focused ? 1.5 : 1)
                    .allowsHitTesting(false)
            }
    }
}

struct SkiffTextField: View {
    let placeholder: String
    @Binding var text: String
    var axis: Axis = .horizontal
    var lineLimit: ClosedRange<Int>? = nil
    var isFocused: Bool = false
    var fill: Color = SkiffTheme.input

    var body: some View {
        SkiffInputFrame(focused: isFocused, fill: fill) {
            Group {
                if let lineLimit {
                    TextField(placeholder, text: $text, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak), axis: axis)
                        .lineLimit(lineLimit)
                } else {
                    TextField(placeholder, text: $text, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak), axis: axis)
                }
            }
            .font(.system(size: 15))
            .foregroundStyle(SkiffTheme.ink)
            .textFieldStyle(.plain)
        }
    }
}

struct SkiffSecureField: View {
    let placeholder: String
    @Binding var text: String
    var isFocused: Bool = false
    var fill: Color = SkiffTheme.input

    var body: some View {
        SkiffInputFrame(focused: isFocused, fill: fill) {
            SecureField(placeholder, text: $text, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak))
                .font(.system(size: 15))
                .foregroundStyle(SkiffTheme.ink)
                .textFieldStyle(.plain)
        }
    }
}

struct SkiffTextEditor: View {
    @Binding var text: String
    var minHeight: CGFloat = 110
    var monospaced: Bool = false
    var isFocused: Bool = false
    var fill: Color = SkiffTheme.input

    var body: some View {
        TextEditor(text: $text)
            .font(monospaced ? .system(size: 13, design: .monospaced) : .system(size: 14))
            .foregroundStyle(SkiffTheme.ink)
            .scrollContentBackground(.hidden)
            .padding(8)
            .frame(minHeight: minHeight)
            .background(fill, in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
                    .strokeBorder(isFocused ? SkiffTheme.accentFocus : SkiffTheme.line, lineWidth: isFocused ? 1.5 : 1)
                    .allowsHitTesting(false)
            }
    }
}

// MARK: - Buttons

struct SkiffPrimaryButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled
    var fullWidth: Bool = false
    var compact: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: compact ? 13 : 14, weight: .medium))
            .foregroundStyle(SkiffTheme.onAccent)
            .padding(.horizontal, compact ? 12 : 16)
            .frame(maxWidth: fullWidth ? .infinity : nil)
            .frame(minHeight: compact ? 36 : 44)
            .background(
                (configuration.isPressed ? SkiffTheme.accentFocus : SkiffTheme.accent),
                in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
            )
            .opacity(isEnabled ? (configuration.isPressed ? 0.92 : 1.0) : 0.45)
            .contentShape(RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous))
    }
}

struct SkiffSecondaryButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled
    var fullWidth: Bool = false
    var compact: Bool = false
    var fill: Color = SkiffTheme.sidebar

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: compact ? 13 : 14, weight: .medium))
            .foregroundStyle(SkiffTheme.ink)
            .padding(.horizontal, compact ? 12 : 14)
            .frame(maxWidth: fullWidth ? .infinity : nil)
            .frame(minHeight: compact ? 36 : 44)
            .background(
                (configuration.isPressed ? SkiffTheme.hover : fill),
                in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
            )
            .overlay {
                RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
                    .strokeBorder(SkiffTheme.line, lineWidth: 1)
                    .allowsHitTesting(false)
            }
            .opacity(isEnabled ? 1.0 : 0.45)
            .contentShape(RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous))
    }
}

struct SkiffDangerButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled
    var fullWidth: Bool = false
    var compact: Bool = false
    var solid: Bool = true

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.system(size: compact ? 13 : 14, weight: .medium))
            .foregroundStyle(solid ? Color.white : SkiffTheme.danger)
            .padding(.horizontal, compact ? 12 : 14)
            .frame(maxWidth: fullWidth ? .infinity : nil)
            .frame(minHeight: compact ? 36 : 44)
            .background(
                solid ? SkiffTheme.dangerStrong : (configuration.isPressed ? SkiffTheme.dangerBg : Color.clear),
                in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
            )
            .overlay {
                if !solid {
                    RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
                        .strokeBorder(SkiffTheme.danger.opacity(0.32), lineWidth: 1)
                        .allowsHitTesting(false)
                }
            }
            .opacity(isEnabled ? (configuration.isPressed ? 0.88 : 1.0) : 0.45)
            .contentShape(RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous))
    }
}

struct SkiffPrimaryButton: View {
    let title: String
    var busy: Bool = false
    var fullWidth: Bool = false
    var compact: Bool = false
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 8) {
                if busy { ProgressView().tint(.white).controlSize(.small) }
                Text(title)
            }
        }
        .buttonStyle(SkiffPrimaryButtonStyle(fullWidth: fullWidth, compact: compact))
    }
}

struct SkiffSecondaryButton: View {
    let title: String
    var fullWidth: Bool = false
    var compact: Bool = false
    var fill: Color = SkiffTheme.sidebar
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
        }
        .buttonStyle(SkiffSecondaryButtonStyle(fullWidth: fullWidth, compact: compact, fill: fill))
    }
}

struct SkiffIconButton: View {
    let symbol: String
    let label: String
    var active: Bool = false
    var size: CGFloat = 16
    var hitSize: CGFloat = 36
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: size, weight: .medium))
                .foregroundStyle(active ? SkiffTheme.ink : SkiffTheme.muted)
                .frame(width: 32, height: 32)
                .background(active ? SkiffTheme.selected : Color.clear,
                            in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                .frame(minWidth: hitSize, minHeight: hitSize)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
    }
}

// MARK: - Segmented Control

struct SkiffSegmentedControl<Option: Hashable>: View {
    let options: [(Option, String)]
    @Binding var selection: Option

    var body: some View {
        HStack(spacing: 2) {
            ForEach(Array(options.enumerated()), id: \.offset) { _, item in
                let active = selection == item.0
                Button {
                    withAnimation(.easeInOut(duration: 0.16)) { selection = item.0 }
                } label: {
                    Text(item.1)
                        .font(.system(size: 13, weight: active ? .semibold : .medium))
                        .foregroundStyle(active ? SkiffTheme.ink : SkiffTheme.muted)
                        .frame(maxWidth: .infinity)
                        .frame(minHeight: 32)
                        .background(active ? SkiffTheme.canvas : Color.clear,
                                    in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                        .overlay {
                            if active {
                                RoundedRectangle(cornerRadius: 6, style: .continuous)
                                    .strokeBorder(SkiffTheme.line, lineWidth: 1)
                                    .allowsHitTesting(false)
                            }
                        }
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(active ? .isSelected : [])
            }
        }
        .padding(3)
        .background(SkiffTheme.sidebar, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .strokeBorder(SkiffTheme.line, lineWidth: 1)
                .allowsHitTesting(false)
        }
    }
}

// MARK: - Navigation Bars & Sheet Headers

struct SkiffTopBar<Leading: View, Center: View, Trailing: View>: View {
    var background: Color = SkiffTheme.canvas
    var showsDivider: Bool = true
    var height: CGFloat = 48
    @ViewBuilder let leading: () -> Leading
    @ViewBuilder let center: () -> Center
    @ViewBuilder let trailing: () -> Trailing

    init(background: Color = SkiffTheme.canvas, showsDivider: Bool = true, height: CGFloat = 48,
         @ViewBuilder leading: @escaping () -> Leading = { EmptyView() },
         @ViewBuilder center: @escaping () -> Center = { EmptyView() },
         @ViewBuilder trailing: @escaping () -> Trailing = { EmptyView() }) {
        self.background = background
        self.showsDivider = showsDivider
        self.height = height
        self.leading = leading
        self.center = center
        self.trailing = trailing
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                leading()
                center()
                Spacer(minLength: 4)
                trailing()
            }
            .padding(.horizontal, 14)
            .frame(maxWidth: .infinity)
            .frame(height: height)
            .background(background)
            if showsDivider {
                SkiffHairlineDivider()
            }
        }
    }
}

struct SkiffSheetHeader<Leading: View, Trailing: View>: View {
    let title: String
    var fill: Color
    @ViewBuilder let leading: () -> Leading
    @ViewBuilder let trailing: () -> Trailing

    init(title: String, fill: Color = SkiffTheme.canvas,
         @ViewBuilder leading: @escaping () -> Leading = { EmptyView() },
         @ViewBuilder trailing: @escaping () -> Trailing = { EmptyView() }) {
        self.title = title
        self.fill = fill
        self.leading = leading
        self.trailing = trailing
    }

    var body: some View {
        VStack(spacing: 0) {
            ZStack {
                Text(title)
                    .font(.system(size: 16, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                    .lineLimit(1)
                    .padding(.horizontal, 88)
                    .accessibilityAddTraits(.isHeader)
                HStack(spacing: 8) {
                    leading()
                    Spacer(minLength: 8)
                    trailing()
                }
            }
            .padding(.horizontal, 14)
            .frame(height: 50)
            .background(fill)
            SkiffHairlineDivider()
        }
    }
}

/// Restores UIKit's native swipe-back gesture when a NavigationStack hides the system bar
/// in favor of Skiff's custom single-row top bar.
struct SkiffInteractivePopEnabler: UIViewControllerRepresentable {
    func makeUIViewController(context: Context) -> Controller { Controller() }
    func updateUIViewController(_ uiViewController: Controller, context: Context) {}

    final class Controller: UIViewController, UIGestureRecognizerDelegate {
        override func viewDidAppear(_ animated: Bool) {
            super.viewDidAppear(animated)
            enablePopGesture()
        }
        override func didMove(toParent parent: UIViewController?) {
            super.didMove(toParent: parent)
            enablePopGesture()
        }
        private func enablePopGesture() {
            guard let nav = navigationController else { return }
            nav.interactivePopGestureRecognizer?.isEnabled = true
            nav.interactivePopGestureRecognizer?.delegate = self
        }
        func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
            (navigationController?.viewControllers.count ?? 0) > 1
        }
    }
}

extension View {
    func skiffNavigationChrome() -> some View {
        background(SkiffInteractivePopEnabler().frame(width: 0, height: 0))
            .toolbarBackground(SkiffTheme.canvas, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
    }
}

// MARK: - Empty States & Badges

/// Centers an empty block in its own safe-area viewport, not the device screen.
/// In a short split pane or at large Dynamic Type sizes the content can still scroll.
struct CenteredPanel<Content: View>: View {
    @ViewBuilder let content: () -> Content

    var body: some View {
        GeometryReader { geometry in
            ScrollView {
                content()
                    .multilineTextAlignment(.center)
                    .padding(16)
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: geometry.size.height)
            }
            .scrollIndicators(.hidden)
        }
    }
}

struct SkiffEmptyState<Action: View>: View {
    let title: String
    var subtitle: String? = nil
    let symbol: String
    @ViewBuilder let action: () -> Action

    init(title: String, subtitle: String? = nil, symbol: String, @ViewBuilder action: @escaping () -> Action) {
        self.title = title
        self.subtitle = subtitle
        self.symbol = symbol
        self.action = action
    }

    var body: some View {
        CenteredPanel {
            VStack(spacing: 14) {
                ZStack {
                    RoundedRectangle(cornerRadius: 18, style: .continuous)
                        .fill(SkiffTheme.sidebar)
                        .frame(width: 68, height: 68)
                        .rotationEffect(.degrees(-8))
                    RoundedRectangle(cornerRadius: 14, style: .continuous)
                        .fill(SkiffTheme.canvas)
                        .overlay {
                            RoundedRectangle(cornerRadius: 14, style: .continuous)
                                .strokeBorder(SkiffTheme.line, lineWidth: 1)
                        }
                        .frame(width: 58, height: 58)
                        .rotationEffect(.degrees(6))
                    Image(systemName: symbol)
                        .font(.system(size: 24, weight: .light))
                        .foregroundStyle(SkiffTheme.muted)
                }
                .accessibilityHidden(true)
                Text(title)
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.system(size: 13))
                        .foregroundStyle(SkiffTheme.muted)
                        .frame(maxWidth: 300)
                }
                action()
            }
            .frame(maxWidth: 340)
        }
    }
}

extension SkiffEmptyState where Action == EmptyView {
    init(title: String, subtitle: String? = nil, symbol: String) {
        self.title = title
        self.subtitle = subtitle
        self.symbol = symbol
        self.action = { EmptyView() }
    }
}

/// Compact empty state text inside a SkiffCard section.
struct EmptySectionText: View {
    let title: String
    init(_ title: String) { self.title = title }

    var body: some View {
        Text(title)
            .font(.system(size: 13))
            .foregroundStyle(SkiffTheme.muted)
            .multilineTextAlignment(.center)
            .frame(maxWidth: .infinity)
            .padding(.vertical, 16)
    }
}

struct LinearBadge: View {
    let title: String
    var color: Color = SkiffTheme.muted
    var body: some View {
        Text(title)
            .font(.system(size: 11, weight: .medium))
            .monospacedDigit()
            .foregroundStyle(color)
            .padding(.horizontal, 6)
            .padding(.vertical, 2.5)
            .linearPanel(color.opacity(0.10), radius: 5, border: color.opacity(0.24), width: 1)
            .fixedSize()
    }
}

typealias SkiffBadge = LinearBadge

/// Subtle search bar styled for Skiff's unified surface ladder.
struct SkiffSearchField: View {
    let placeholder: String
    @Binding var text: String
    var clearLabel: String = "Clear"
    var identifier: String? = nil
    var fill: Color = SkiffTheme.input

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 13, weight: .medium))
                .foregroundStyle(SkiffTheme.muted)
            if let identifier {
                TextField(placeholder, text: $text, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak))
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.ink)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .accessibilityIdentifier(identifier)
            } else {
                TextField(placeholder, text: $text, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak))
                    .font(.system(size: 14))
                    .foregroundStyle(SkiffTheme.ink)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            if !text.isEmpty {
                Button { text = "" } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.weak)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(clearLabel)
            }
        }
        .padding(.horizontal, 10)
        .frame(height: 36)
        .background(fill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .strokeBorder(SkiffTheme.line, lineWidth: 1)
                .allowsHitTesting(false)
        }
    }
}
