import SwiftUI

struct ChatCoverPresented: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) { value = value || nextValue() }
}

/// In a split workspace this lives above the conversation's identity boundary.
/// Changing topics replaces the transcript, not the Pai or its animation clock.
struct ChatHeader<Controls: View>: ViewModifier {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.verticalSizeClass) private var verticalSize
    @Environment(\.chatObscured) private var obscured
    @State private var covered = false
    @Binding var panel: ChatPanelTab?
    let bot: Bot?
    let session: Conversation?
    var enabled = true
    var native = false
    let prepare: () -> Void
    @ViewBuilder var controls: () -> Controls

    func body(content: Content) -> some View {
        if enabled {
            let tab = ChatPanelTab.opening(for: state.chatWork(for: session))
            let open = {
                guard panel == nil else { return }
                prepare()
                panel = tab
            }
            content
                .onPreferenceChange(ChatCoverPresented.self) { covered = $0 }
                .chatTopBar {
                    VStack(spacing: 0) {
                        if !native {
                            ZStack {
                                controls()
                                if let bot { portrait(bot, tab: tab, open: open) }
                            }
                            .frame(height: 54)
                        }
                        if tab == .activity { ChatActivityPill(open: open) }
                        if let source = session?.channelLabel(p) {
                            Text(source).font(.caption).foregroundStyle(SkiffTheme.muted).lineLimit(1)
                        }
                    }
                }
                .toolbar {
                    if native, let bot {
                        ToolbarItem(placement: .principal) { portrait(bot, tab: tab, open: open) }
                    }
                }
        } else {
            content
        }
    }

    private func portrait(_ bot: Bot, tab: ChatPanelTab, open: @escaping () -> Void) -> some View {
        let compact = verticalSize == .compact
        let title = [bot.displayName(chinese: p.chinese), session?.channelLabel(p)].compactMap { $0 }.joined(separator: " · ")
        return Button(action: open) {
            ChatPortrait(bot: bot, paused: obscured || covered || panel != nil, size: compact ? 32 : 46)
                .offset(y: compact ? 0 : -4)
                .frame(width: 76, height: 44, alignment: .top)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityValue(state.paiStatusLabel(bot))
        .accessibilityHint(tab == .activity ? p.text("查看进行中的活动", "View activity") : p.text("切换会话", "Switch conversation"))
        .accessibilityIdentifier("skiff-chat-portrait")
    }
}
