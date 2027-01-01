import SwiftUI

struct ChatCoverPresented: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) { value = value || nextValue() }
}

struct ChatHeaderLayout {
    let height, size, lift, pillOverlap: CGFloat

    init(compact: Bool, top: CGFloat?) {
        height = compact ? 32 : 54
        // Measure the unshifted native slot, not the animated mesh or the pill.
        let clearance = top ?? 54
        if compact { size = 32; lift = 0 }
        else if clearance >= 48 { size = 46; lift = 4 }
        else if clearance >= 45 { size = 44; lift = 1 }
        else { size = 42; lift = 0 }
        pillOverlap = compact ? 0 : 6
    }
}

/// In a split workspace this lives above the conversation's identity boundary.
/// Changing topics replaces the transcript, not the Pai or its animation clock.
struct ChatHeader<Controls: View>: ViewModifier {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.verticalSizeClass) private var verticalSize
    @Environment(\.chatObscured) private var obscured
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

    private var layout: ChatHeaderLayout { ChatHeaderLayout(compact: verticalSize == .compact, top: native ? top : nil) }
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
                .chatTopBar {
                    VStack(spacing: 0) {
                        if !native {
                            ZStack {
                                controls()
                                if let bot { portrait(bot, tab: tab, open: open) }
                            }
                            .frame(height: layout.height)
                        }
                        if tab == .activity {
                            ChatActivityPill(paused: paused, open: open)
                                .padding(.top, -layout.pillOverlap)
                        }
                        if let source = session?.channelLabel(p) {
                            Text(source).font(.caption).foregroundStyle(SkiffTheme.muted).lineLimit(1)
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
        return ChatPortrait(bot: bot, paused: paused, size: layout.size, touches: touches,
                            title: title, hint: hint, open: open)
            .id(bot.id).id(state.workspace.account?.user_id).id(state.draftGeneration)
            .frame(width: 76, height: min(44, layout.height))
            .offset(y: -layout.lift)
    }
}
