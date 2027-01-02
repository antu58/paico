import SwiftUI
import UIKit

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
    static let tabletList = adaptive(dark: 0x101114, light: 0xF8F9FB)
    static let tabletListSelection = adaptive(dark: 0x1D2026, light: 0xEEF0F4)
    static let tabletInspectorLine = adaptive(dark: 0x202329, light: 0xE8EBEF)
    static let tabletRailSelection = adaptive(dark: 0x2A303A, light: 0xDFE3E9)
    static let tabletRailSelectedInk = adaptive(dark: 0xF0F3F8, light: 0x252C39)
    static let surface = adaptive(dark: 0x141517, light: 0xF0F1F4)
    static let card = adaptive(dark: 0x141517, light: 0xF7F8F9)
    static let input = adaptive(dark: 0x141517, light: 0xFFFFFF)
    static let raised = adaptive(dark: 0x191A1B, light: 0xF0F1F4)
    static let hover = adaptive(dark: 0x181A1D, light: 0xEEF0F3)
    static let selected = adaptive(dark: 0x1F2023, light: 0xE9EBEF)
    static let selectionBg = adaptive(dark: 0x242630, light: 0xDFE3EC)

    static let userBubble = adaptive(dark: 0x17181C, light: 0xF2F3F6)
    static let railActiveFg = Color("AccentColor")
    static let paiHeading = adaptive(dark: 0x969DAC, light: 0x5E6575)
    static let floatingBg = adaptive(dark: 0x1B1C1E, light: 0xFFFFFF)
    static let floatingHover = adaptive(dark: 0xFFFFFF, light: 0x0F172A, darkAlpha: 0.07, lightAlpha: 0.045)
    static let floatingDivider = adaptive(dark: 0xFFFFFF, light: 0x0F172A, darkAlpha: 0.07, lightAlpha: 0.06)
    static let scrim = adaptive(dark: 0x000000, light: 0x111318, darkAlpha: 0.50, lightAlpha: 0.32)

    // Borders
    static let line = adaptive(dark: 0x23252A, light: 0xE4E6EB)
    static let lineStrong = adaptive(dark: 0x393C44, light: 0xC8CDD6)
    static let hairlineBorder = adaptive(dark: 0xFFFFFF, light: 0x111318, darkAlpha: 0.08, lightAlpha: 0.08)

    // Typography ink
    static let ink = adaptive(dark: 0xF7F8F8, light: 0x111318)
    static let inkMuted = adaptive(dark: 0xD0D6E0, light: 0x363B45)
    static let muted = adaptive(dark: 0x8A8F98, light: 0x5E6470)
    static let weak = adaptive(dark: 0x878C96, light: 0x69707C)

    // Assistant replies
    static let replyInk = adaptive(dark: 0xE6E8EC, light: 0x1F2329)
    static let replyMuted = adaptive(dark: 0xC8CFD9, light: 0x363B45)
    static let replyMarker = adaptive(dark: 0x666C77, light: 0x8A909E)
    static let replyRule = adaptive(dark: 0x1C1E23, light: 0xECEEF2)
    static let replyCode = adaptive(dark: 0xB4B9FF, light: 0x3B46A8)
    static let replyCodeBg = adaptive(dark: 0xA4AAFF, light: 0x5E6AD2, darkAlpha: 0.13, lightAlpha: 0.09)
    static let replyWarning = adaptive(dark: 0xE7C996, light: 0x6B4819)
    static let replyWarningBg = adaptive(dark: 0xD5AF76, light: 0x916326, darkAlpha: 0.1, lightAlpha: 0.07)

    // Single chromatic accent (Linear lavender-blue)
    static let accent = Color(uiColor: rgb(0x5E6AD2))
    static let accentStrong = Color(uiColor: rgb(0x7170FF))
    static let accentFocus = Color(uiColor: rgb(0x5E69D1))
    static let accentText = adaptive(dark: 0xA4AAFF, light: 0x515DC4)
    static let onAccent = Color.white
    static let active = adaptive(dark: 0x7170FF, light: 0x515DC4)
    static let focus = accentFocus

    // Chat composer
    static let composerBg = adaptive(dark: 0x111215, light: 0xFFFFFF)
    static let composerSendBg = adaptive(dark: 0x636FE0, light: 0x5E6AD2)
    static let composerSendFg = Color.white
    static let composerSendShadow = adaptive(dark: 0x636FE0, light: 0x5E6AD2, darkAlpha: 0.34, lightAlpha: 0.28)
    static let composerSendDisabledBg = adaptive(dark: 0x23252A, light: 0xE6E8EC)
    static let composerSendDisabledFg = adaptive(dark: 0x62666D, light: 0x9AA0AA)
    static let composerControlBg = adaptive(dark: 0x1E212A, light: 0xF1F2F6)
    static let paiAvatar = composerControlBg

    // Semantic colors
    static let amber = adaptive(dark: 0xD5AF76, light: 0x916326)
    static let amberBg = adaptive(dark: 0x221E18, light: 0xFCF8EE)
    static let amberLine = adaptive(dark: 0x3D3325, light: 0xE9DCC1)
    static let runningBookmarkSurface = adaptive(dark: 0x221D15, light: 0xFAF4E8)
    static let runningBookmarkInk = adaptive(dark: 0xE5C693, light: 0x6E4D1F)
    static let success = adaptive(dark: 0x47BA69, light: 0x25833D)
    static let successBg = adaptive(dark: 0x17271C, light: 0xEDF7EF)
    static let danger = adaptive(dark: 0xEC8589, light: 0xB84043)
    static let dangerBg = adaptive(dark: 0x352124, light: 0xFBEDEE)
    static let dangerStrong = Color(uiColor: rgb(0xB84043))
    static let draftPrefix = adaptive(dark: 0xEA7E83, light: 0xC44249)
    static let unread = adaptive(dark: 0xE06364, light: 0xC44249)

    // Status marks and labels
    static let statusRunning = adaptive(dark: 0xFFBF37, light: 0xFFA000)
    static let statusRunningText = adaptive(dark: 0xE8A25C, light: 0xC46B1E)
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
    func locationHighlight(_ visible: Bool, padding: CGFloat = -4) -> some View {
        overlay {
            if visible {
                RoundedRectangle(cornerRadius: 15, style: .continuous)
                    .strokeBorder(SkiffTheme.accent, lineWidth: 1.5)
                    .padding(padding)
                    .allowsHitTesting(false)
            }
        }
    }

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

struct LocationHighlightExpiry<Target: Equatable>: ViewModifier {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Binding var target: Target?

    func body(content: Content) -> some View {
        content.task(id: target) { [target] in
            guard let target else { return }
            do { try await Task.sleep(for: .seconds(1.5)) } catch { return }
            guard !Task.isCancelled, self.target == target else { return }
            withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) { self.target = nil }
        }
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

struct WrappingRow: Layout {
    var spacing: CGFloat = 6

    private func rows(width: CGFloat, subviews: Subviews) -> (size: CGSize, frames: [CGRect]) {
        var x: CGFloat = 0, y: CGFloat = 0, rowHeight: CGFloat = 0, usedWidth: CGFloat = 0
        var frames: [CGRect] = []
        for view in subviews {
            let natural = view.sizeThatFits(.unspecified)
            let size = CGSize(width: min(natural.width, width), height: natural.height)
            if x > 0 && x + size.width > width {
                x = 0; y += rowHeight + spacing; rowHeight = 0
            }
            frames.append(CGRect(origin: CGPoint(x: x, y: y), size: size))
            usedWidth = max(usedWidth, x + size.width)
            x += size.width + spacing; rowHeight = max(rowHeight, size.height)
        }
        return (CGSize(width: usedWidth, height: y + rowHeight), frames)
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        rows(width: proposal.width ?? .infinity, subviews: subviews).size
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let frames = rows(width: bounds.width, subviews: subviews).frames
        for (view, frame) in zip(subviews, frames) {
            view.place(at: CGPoint(x: bounds.minX + frame.minX, y: bounds.minY + frame.minY),
                       anchor: .topLeading, proposal: ProposedViewSize(frame.size))
        }
    }
}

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

struct SectionAddIcon: View {
    var body: some View {
        Image(systemName: "plus")
            .font(.system(size: 16, weight: .medium))
            .foregroundStyle(SkiffTheme.muted)
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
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
                .font(.footnote.weight(.semibold))
                .foregroundStyle(SkiffTheme.muted)
                .accessibilityAddTraits(.isHeader)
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
                    .font(.body.weight(.medium))
                    .foregroundStyle(titleColor)
                    .lineLimit(2)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.footnote)
                        .foregroundStyle(SkiffTheme.muted)
                        .lineLimit(2)
                }
            }
            Spacer(minLength: 8)
            trailing()
            if chevron {
                Image(systemName: "chevron.right")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(SkiffTheme.weak)
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 11)
        .frame(minHeight: 48, alignment: .leading)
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
                .font(.subheadline)
                .foregroundStyle(SkiffTheme.muted)
            Spacer(minLength: 8)
            Text(value)
                .font(monospaced ? .footnote.monospaced() : .subheadline.weight(.medium))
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
            .font(.footnote.weight(.medium))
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
                    .strokeBorder(focused ? SkiffTheme.lineStrong : SkiffTheme.line, lineWidth: 1)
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
            .font(.body)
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
                .font(.body)
                .foregroundStyle(SkiffTheme.ink)
                .textFieldStyle(.plain)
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
            .font(compact ? .subheadline.weight(.semibold) : .headline)
            .foregroundStyle(SkiffTheme.onAccent)
            .padding(.horizontal, compact ? 12 : 16)
            .frame(maxWidth: fullWidth ? .infinity : nil)
            .frame(minHeight: compact ? 36 : 44)
            .background(
                (configuration.isPressed ? SkiffTheme.accentFocus : SkiffTheme.accent),
                in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
            )
            .opacity(isEnabled ? (configuration.isPressed ? 0.92 : 1.0) : 0.60)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
    }
}

struct SkiffSecondaryButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled
    var fullWidth: Bool = false
    var compact: Bool = false
    var ghost: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font((compact ? Font.subheadline : .callout).weight(.semibold))
            .foregroundStyle(SkiffTheme.ink)
            .padding(.horizontal, compact ? 12 : 14)
            .frame(maxWidth: fullWidth ? .infinity : nil)
            .frame(minHeight: compact ? 36 : 44)
            .background(
                configuration.isPressed ? SkiffTheme.selectionBg : (ghost ? Color.clear : SkiffTheme.selected),
                in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
            )
            .opacity(isEnabled ? 1.0 : 0.60)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
    }
}

struct SkiffDangerButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var isEnabled
    var fullWidth: Bool = false
    var compact: Bool = false
    var solid: Bool = true

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font((compact ? Font.subheadline : .callout).weight(.medium))
            .foregroundStyle(solid ? Color.white : SkiffTheme.danger)
            .padding(.horizontal, compact ? 12 : 14)
            .frame(maxWidth: fullWidth ? .infinity : nil)
            .frame(minHeight: compact ? 36 : 44)
            .background(
                solid ? SkiffTheme.dangerStrong : (configuration.isPressed ? SkiffTheme.dangerBg : Color.clear),
                in: RoundedRectangle(cornerRadius: SkiffTheme.radiusMD, style: .continuous)
            )
            .opacity(isEnabled ? (configuration.isPressed ? 0.88 : 1.0) : 0.45)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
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
    var ghost: Bool = false
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            Text(title)
        }
        .buttonStyle(SkiffSecondaryButtonStyle(fullWidth: fullWidth, compact: compact, ghost: ghost))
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
                        .font(.subheadline.weight(active ? .semibold : .medium))
                        .foregroundStyle(active ? SkiffTheme.ink : SkiffTheme.muted)
                        .frame(maxWidth: .infinity)
                        .frame(minHeight: 32)
                        .background(active ? SkiffTheme.selectionBg : Color.clear,
                                    in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(active ? .isSelected : [])
            }
        }
    }
}

// MARK: - Native navigation

/// Persistent iPad list columns have no navigation stack of their own.
struct TabletSidebarHeader<Leading: View, Trailing: View>: View {
    @ViewBuilder let leading: () -> Leading
    @ViewBuilder let trailing: () -> Trailing

    var body: some View {
        HStack(spacing: 8) {
            leading()
            Spacer(minLength: 4)
            trailing()
        }
        .padding(.leading, 50)
        .padding(.trailing, 6)
        .frame(maxWidth: .infinity)
        .frame(height: 48)
    }
}

extension View {
    func tabletListBackground() -> some View {
        let shape = RoundedRectangle(cornerRadius: 16, style: .continuous)
        return background(SkiffTheme.tabletList, in: shape).clipShape(shape)
    }
}

struct TabletListPanel: ViewModifier {
    @Environment(\.workbenchGap) private var gap
    @EnvironmentObject private var p: Preferences
    @State private var collapsed = false
    let width: CGFloat

    func body(content: Content) -> some View {
        Group {
            if collapsed {
                Color.clear.frame(width: gap > 0 ? width : 56)
            } else {
                content.frame(width: width).tabletListBackground().padding(.vertical, 10)
            }
        }
        .overlay(alignment: .topLeading) {
            TabletBarButton(symbol: "sidebar.left",
                label: collapsed ? p.text("展开左侧栏", "Expand sidebar") : p.text("收起左侧栏", "Collapse sidebar")) {
                collapsed.toggle()
            }
            .foregroundStyle(SkiffTheme.ink)
            .accessibilityIdentifier("skiff-toggle-sidebar")
            .padding(.leading, 6).padding(.top, 12)
        }
        .padding(.trailing, gap)
    }
}

/// Leave toolbar geometry and glass rendering to SwiftUI. The spoken action
/// stays specific (Create, Save, Verify…) even when the symbol is identical.
struct SkiffSheetButton: View {
    enum Kind { case close, cancel, confirm(String) }

    @EnvironmentObject private var p: Preferences
    private let kind: Kind
    private let busy: Bool
    private let action: () -> Void

    init(_ kind: Kind, busy: Bool = false, action: @escaping () -> Void) {
        self.kind = kind
        self.busy = busy
        self.action = action
    }

    var body: some View {
        switch kind {
        case .close:
            if #available(iOS 26, *) {
                Button(role: .close, action: action)
                    .accessibilityLabel(p.text("关闭", "Close"))
            } else {
                Button(p.text("关闭", "Close"), systemImage: "xmark", action: action)
            }
        case .cancel:
            if #available(iOS 26, *) {
                Button(role: .cancel, action: action)
                    .accessibilityLabel(p.text("取消", "Cancel"))
            } else {
                Button(p.text("取消", "Cancel"), systemImage: "xmark", role: .cancel, action: action)
            }
        case .confirm(let title):
            if busy {
                ProgressView().accessibilityLabel(p.text("提交中", "Submitting"))
            } else if #available(iOS 26, *) {
                Button(role: .confirm, action: action)
                    .accessibilityLabel(title)
            } else {
                Button(title, systemImage: "checkmark", action: action)
            }
        }
    }
}

extension View {
    /// Only sheet roots own a stack. Pushed pages inherit their parent's back button and edge gesture.
    func skiffSheetNavigation(background: Color = SkiffTheme.canvas) -> some View {
        NavigationStack {
            self.background(background.ignoresSafeArea())
        }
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
            VStack(spacing: 12) {
                Image(systemName: symbol)
                    .font(.system(size: 23, weight: .regular))
                    .foregroundStyle(SkiffTheme.muted)
                    .frame(width: 52, height: 52)
                    .linearPanel(SkiffTheme.card, radius: 15)
                    .accessibilityHidden(true)
                Text(title)
                    .font(.headline)
                    .foregroundStyle(SkiffTheme.ink)
                if let subtitle, !subtitle.isEmpty {
                    Text(subtitle)
                        .font(.subheadline)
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
            .background(color.opacity(0.10), in: RoundedRectangle(cornerRadius: 5))
            .fixedSize()
    }
}

typealias SkiffBadge = LinearBadge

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
                    .font(.body)
                    .foregroundStyle(SkiffTheme.ink)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .accessibilityIdentifier(identifier)
            } else {
                TextField(placeholder, text: $text, prompt: Text(placeholder).foregroundStyle(SkiffTheme.weak))
                    .font(.body)
                    .foregroundStyle(SkiffTheme.ink)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            if !text.isEmpty {
                Button { text = "" } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 14))
                        .foregroundStyle(SkiffTheme.weak)
                        .frame(width: 44, height: 44).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(clearLabel)
            }
        }
        .padding(.leading, 10)
        .padding(.trailing, text.isEmpty ? 10 : 0)
        .frame(minHeight: 44)
        .background(fill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        .overlay {
            RoundedRectangle(cornerRadius: 8, style: .continuous)
                .strokeBorder(SkiffTheme.line, lineWidth: 1)
                .allowsHitTesting(false)
        }
    }
}

struct WorkspaceSearchField<Trailing: View>: View {
    @EnvironmentObject private var p: Preferences
    let placeholder: String
    @Binding var query: String
    @FocusState.Binding var focused: Bool
    let identifier: String
    let trailing: Trailing

    init(placeholder: String, query: Binding<String>, focused: FocusState<Bool>.Binding,
         identifier: String = "skiff-search-input", @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.placeholder = placeholder
        _query = query
        _focused = focused
        self.identifier = identifier
        self.trailing = trailing()
    }

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass").font(.system(size: 15, weight: .medium))
                .foregroundStyle(SkiffTheme.muted)
            TextField(placeholder, text: $query, prompt: Text(placeholder).foregroundStyle(SkiffTheme.muted))
                .font(.body)
                .foregroundStyle(SkiffTheme.ink)
                .textFieldStyle(.plain)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .submitLabel(.search)
                .focused($focused)
                .onSubmit { focused = false }
                .accessibilityIdentifier(identifier)
            if !query.isEmpty {
                Button { query = "" } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(.system(size: 15)).foregroundStyle(SkiffTheme.muted)
                        .frame(width: 44, height: 44).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(p.text("清除搜索", "Clear search"))
                .accessibilityIdentifier("skiff-search-clear")
            }
            trailing
        }
        .padding(.leading, 12)
        .padding(.trailing, query.isEmpty && Trailing.self == EmptyView.self ? 12 : 0)
        .frame(minHeight: 44)
        .background(SkiffTheme.input, in: RoundedRectangle(cornerRadius: 12))
        .overlay {
            RoundedRectangle(cornerRadius: 12).strokeBorder(focused ? SkiffTheme.lineStrong : SkiffTheme.line)
                .allowsHitTesting(false)
        }
        .padding(.horizontal, 16).padding(.vertical, 10)
    }
}

struct WorkspaceUnavailable: View {
    var body: some View {
        ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// Assets are cropped to the visible drawing. Measure the pane after navigation and keyboard insets.
enum RiverScene: String {
    case call = "RiverCall", summit = "RiverSummit", crossing = "RiverCrossing"
    case lookout = "RiverLookout", drift = "RiverDrift"

    func layout(in size: CGSize, focused: Bool) -> (width: CGFloat, gap: CGFloat) {
        let w = size.width, h = size.height
        let tiny = w < 300 || h < 290
        let short = focused || h < 410
        let cap: CGFloat = tiny ? 136 : short ? 166 : w >= 600 ? 248 : w >= 480 ? 224 : 216
        let optical: CGFloat = self == .crossing ? 0.94 : self == .call || self == .drift ? 1.045 : 1
        let width = min(w - 32, optical * min(cap, w * (tiny ? 0.72 : 0.553), h * (tiny ? 0.54 : short ? 0.53 : 0.46)))
        return (width < 114 || w < 176 || h < 182 ? 0 : width.rounded(.down), tiny ? 12 : short ? 16 : 22)
    }
}

struct RiverEmptyState: View {
    let scene: RiverScene
    let title: String
    var subtitle: String?
    var focused = false
    var actionTitle: String?
    var action: (() -> Void)?
    var footer: AnyView?

    var body: some View {
        GeometryReader { pane in
            let layout = scene.layout(in: pane.size, focused: focused)
            ViewThatFits(in: .vertical) {
                if layout.width > 0 {
                    VStack(spacing: layout.gap) {
                        Image(scene.rawValue).resizable().scaledToFit()
                            .frame(width: layout.width).accessibilityHidden(true)
                        caption
                    }
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.bottom, pane.size.height * 0.09)
                }
                caption.fixedSize(horizontal: false, vertical: true)
                ScrollView { caption }
            }
            .padding(.horizontal, 16)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .multilineTextAlignment(.center)
        }
    }

    private var caption: some View {
        VStack(spacing: 6) {
            Text(title).font(.headline).foregroundStyle(SkiffTheme.ink)
            if let subtitle {
                Text(subtitle).font(.subheadline).foregroundStyle(SkiffTheme.muted).frame(maxWidth: 300)
            }
            if let actionTitle, let action {
                SkiffSecondaryButton(title: actionTitle, compact: true, action: action)
            }
            footer?.padding(.top, 10)
        }
    }
}
