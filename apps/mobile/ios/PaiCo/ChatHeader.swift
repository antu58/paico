import SwiftUI

struct ChatCoverPresented: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) { value = value || nextValue() }
}

struct ChatHeaderLayout {
    let height, size, lift, pillOverlap, pillHeight: CGFloat
    static let clearance: CGFloat = 4
    var readingGap: CGFloat { pillHeight - pillOverlap + Self.clearance }

    init(compact: Bool, top: CGFloat?, footnote: CGFloat = 18) {
        height = compact ? 32 : 54
        // Measure the unshifted native slot, not the animated mesh or the pill.
        let clearance = top ?? 54
        if compact { size = 32; lift = 0 }
        else if clearance >= 48 { size = 46; lift = 4 }
        else if clearance >= 45 { size = 44; lift = 1 }
        else { size = 42; lift = 0 }
        pillOverlap = compact ? 0 : 6
        pillHeight = max(28, footnote)
    }
}

/// In a split workspace this lives above the conversation's identity boundary.
/// Changing topics replaces the transcript, not the Pai or its animation clock.
struct ChatHeader<Controls: View>: ViewModifier {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.verticalSizeClass) private var verticalSize
    @Environment(\.chatObscured) private var obscured
    @ScaledMetric(relativeTo: .footnote) private var footnote: CGFloat = 18
    @State private var covered = false
    @State private var top: CGFloat?
    @State private var touches = ChatPortraitTouches()
    @Binding var panel: ChatPanelTab?
    let bot: Bot?
    let session: Conversation?
    var enabled = true
    var native = false
    var sheetShown = false
    let prepare: () -> Void
    @ViewBuilder var controls: () -> Controls

    private var layout: ChatHeaderLayout {
        ChatHeaderLayout(compact: verticalSize == .compact, top: native ? top : nil, footnote: footnote)
    }
    private var phonePortrait: Bool {
        native && UIDevice.current.userInterfaceIdiom == .phone && verticalSize == .regular
    }
    private var portraitSize: CGFloat { layout.size + (phonePortrait ? 4 : 0) }
    private var centerDrop: CGFloat { phonePortrait ? 4 : 0 }
    private var paused: Bool { obscured || covered || sheetShown || panel != nil }

    func body(content: Content) -> some View {
        if enabled {
            let tab = ChatPanelTab.opening(for: state.chatWork(for: session))
            let open = {
                guard panel == nil else { return }
                prepare()
                panel = tab
            }
            content
                .environment(\.chatPortraitTouches, touches)
                .onPreferenceChange(ChatCoverPresented.self) { covered = $0 }
                .chatTopBar(extraDepth: centerDrop + (portraitSize - layout.size) / 2) {
                    VStack(spacing: 0) {
                        // Reuse the first row's top margin. Inserting a button in the
                        // stack changes the scroll inset even far from the first row.
                        ZStack {
                            if !native, let bot { portrait(bot, tab: tab, open: open) }
                        }
                        .frame(maxWidth: .infinity)
                        .frame(height: native ? 0 : layout.height)
                        .padding(.bottom, layout.readingGap)
                        .background(alignment: .top) {
                            // Split controls need their full height even beside a 32 pt portrait.
                            if !native { controls().frame(minHeight: layout.height) }
                        }
                        .background(alignment: .bottom) {
                            if tab == .activity {
                                ChatActivityPill(layout: layout, paused: paused, open: open)
                            }
                        }
                        if let source = session?.channelLabel(p) {
                            Text(source).font(.caption).foregroundStyle(SkiffTheme.muted).lineLimit(1)
                                .offset(y: tab == .activity ? 0 : -layout.readingGap)
                        }
                    }
                }
                .toolbar {
                    if native, let bot {
                        ToolbarItem(placement: .principal) {
                            portrait(bot, tab: tab, open: open)
                                .frame(height: layout.height)
                                .onGeometryChange(for: CGFloat?.self) { slot in
                                    let y = slot.frame(in: .global).minY
                                    return y > 0 ? y.rounded() : nil
                                } action: { top = $0 }
                        }
                    }
                }
        } else {
            content
        }
    }

    private func portrait(_ bot: Bot, tab: ChatPanelTab, open: @escaping () -> Void) -> some View {
        let title = [bot.displayName(chinese: p.chinese), session?.channelLabel(p)].compactMap { $0 }.joined(separator: " · ")
        let hint = tab == .activity ? p.text("查看进行中的活动", "View activity") : p.text("切换会话", "Switch conversation")
        let scale = portraitSize / layout.size
        return ChatPortrait(bot: bot, paused: paused, size: portraitSize, touches: touches,
                            title: title, hint: hint, open: open)
            .id(bot.id).id(state.workspace.account?.user_id).id(state.draftGeneration)
            .frame(width: 76 * scale, height: min(44 * scale, layout.height))
            // The phone already cancels 4 pt of lift; only the new drop moves the edge.
            .offset(y: -layout.lift + (phonePortrait ? 4 : 0) + centerDrop)
    }
}
