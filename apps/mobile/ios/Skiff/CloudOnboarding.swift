import SwiftUI

struct CloudWizardLayout {
    let wide: Bool
    let columns: Int

    init(width: CGFloat, agentCount: Int) {
        wide = width >= 600
        columns = wide && agentCount >= 4 ? 2 : 1
    }

    var gap: CGFloat { wide ? 10 : 8 }
    var tileHeight: CGFloat { wide ? 54 : 52 }
    var contentWidth: CGFloat { wide ? (columns == 2 ? 560 : 440) : .infinity }
    var actionWidth: CGFloat { wide ? (columns == 2 ? 420 : 440) : .infinity }
}

struct CloudWizardFrame<Content: View, Actions: View>: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.colorScheme) private var scheme
    let step: Int
    let agentCount: Int
    @ViewBuilder var content: (CloudWizardLayout) -> Content
    @ViewBuilder var actions: () -> Actions

    var body: some View {
        GeometryReader { proxy in
            let layout = CloudWizardLayout(width: proxy.size.width, agentCount: step == 1 ? agentCount : 0)
            let short = proxy.size.height < 480
            VStack(spacing: 0) {
                header(wide: layout.wide, short: short)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.bottom, short ? 10 : layout.wide ? 12 : 22)
                GeometryReader { body in
                    ScrollView {
                        content(layout)
                            .frame(maxWidth: layout.contentWidth)
                            .frame(maxWidth: .infinity, minHeight: body.size.height, alignment: layout.wide ? .center : .top)
                    }
                    .scrollBounceBehavior(.basedOnSize)
                    .id(step)
                    .accessibilityIdentifier("cloud-agent-scroll")
                }
                actions()
                    .frame(maxWidth: layout.actionWidth)
                    .padding(.top, short ? 10 : layout.wide ? 12 : 18)
            }
            .padding(.horizontal, 20)
            .padding(.top, short ? 6 : layout.wide ? 12 : proxy.size.height < 740 ? 20 : 38)
            .padding(.bottom, short ? 6 : layout.wide ? 12 : 20)
            // Reserve the same stage for the four grid rows and the three-field form.
            .frame(maxHeight: layout.wide ? 500 : .infinity)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .foregroundStyle(SkiffTheme.ink)
        .background {
            RadialGradient(colors: [SkiffTheme.accent.opacity(scheme == .dark ? 0.11 : 0.075), SkiffTheme.accent.opacity(0)],
                           center: .top, startRadius: 0, endRadius: 216)
                .scaleEffect(x: 620 / 300, y: 1, anchor: .top)
                .background(SkiffTheme.canvas)
                .ignoresSafeArea()
        }
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("cloud-onboarding")
    }

    private func header(wide: Bool, short: Bool) -> some View {
        let title = switch step {
        case 1: p.text("登录你要使用的智能体", "Sign in to the agent you want to use")
        case 2: p.text("选择对话模型", "Choose a chat model")
        default: p.text("选择执行模型", "Choose an execution model")
        }
        let wrap = wide ? "" : "\n"
        let subtitle = switch step {
        case 1: p.text("与派派对话或者云端执行任务时使用", "Used for chatting with Pai and running cloud tasks.")
        case 2: p.text("对话建议选响应快、性价比均衡的模型，\(wrap)后续随时可在云电脑页修改。", "Choose a fast, balanced model. Change it anytime in Cloud Computer.")
        default: p.text("执行工作建议选能力更强的旗舰模型，\(wrap)写代码与长链路任务更稳妥。", "Choose a powerful model for coding and multi-step tasks.")
        }
        let shape = RoundedRectangle(cornerRadius: 11)
        return VStack(spacing: 0) {
            SkiffMark(size: 44)
                .clipShape(shape)
                .overlay(shape.strokeBorder(SkiffTheme.hairlineBorder, lineWidth: 1))
                .shadow(color: .black.opacity(scheme == .dark ? 0.5 : 0.08), radius: 3, y: 2)
                .shadow(color: SkiffTheme.accent.opacity(scheme == .dark ? 0.28 : 0.22), radius: 9, y: 6)
                .padding(.bottom, short ? 6 : 16)
            Text(title).font(.system(size: wide ? 25 : 22, weight: .semibold)).tracking(-0.55)
                .accessibilityAddTraits(.isHeader)
                .padding(.bottom, short ? 4 : 8)
            Text(subtitle).font(.system(size: 14)).lineSpacing(4).foregroundStyle(SkiffTheme.muted)
                .frame(maxWidth: 440, minHeight: 22)
        }.multilineTextAlignment(.center)
    }
}

struct CloudActionStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    let primary: Bool

    func makeBody(configuration: Configuration) -> some View {
        let active = primary && enabled
        let shape = RoundedRectangle(cornerRadius: 10)
        return configuration.label
            .font(.system(size: 14, weight: .semibold))
            .frame(maxWidth: .infinity, minHeight: 48)
            .foregroundStyle(active ? .white : primary ? SkiffTheme.muted : SkiffTheme.inkMuted)
            .background(shape.fill(active ? SkiffTheme.accent : primary ? SkiffTheme.selected : SkiffTheme.canvas)
                .shadow(color: SkiffTheme.accent.opacity(active ? 0.25 : 0), radius: 7, y: 4))
            .overlay(shape.strokeBorder(active ? .white.opacity(0.08) : SkiffTheme.line, lineWidth: 1))
            .contentShape(shape)
            .opacity(configuration.isPressed || (!primary && !enabled) ? 0.65 : 1)
    }
}

private let cardColor = SkiffTheme.adaptive(dark: 0x111214, light: 0xFFFFFF)
private let success = SkiffTheme.success
private let successLine = SkiffTheme.adaptive(dark: 0x47BA69, light: 0x25833D, darkAlpha: 0.30, lightAlpha: 0.28)

struct CloudFormCard<Content: View>: View {
    @ViewBuilder var content: () -> Content

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 14)
        VStack(alignment: .leading, spacing: 14, content: content)
            .padding(20)
            .background(shape.fill(cardColor).shadow(color: .black.opacity(0.07), radius: 9, y: 5))
            .overlay(shape.strokeBorder(SkiffTheme.line, lineWidth: 1))
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("cloud-model-card")
    }
}

struct CloudAgentTiles: View {
    @EnvironmentObject private var p: Preferences
    let agents: [CloudAgent]
    let layout: CloudWizardLayout
    let choose: (CloudAgent) -> Void

    // Presentation order only; model recommendations still follow the catalog.
    private static let order: [CloudEngine] = [.codex, .claude, .agy, .zcode, .gemini, .copilot, .cursor, .kimi]

    var body: some View {
        let agents = agents.sorted {
            (Self.order.firstIndex(of: $0.engine) ?? .max) < (Self.order.firstIndex(of: $1.engine) ?? .max)
        }
        VStack(spacing: layout.gap) {
            ForEach(Array(stride(from: 0, to: agents.count, by: layout.columns)), id: \.self) { start in
                HStack(spacing: layout.gap) {
                    tile(agents[start])
                    if layout.columns == 2 {
                        if start + 1 < agents.count { tile(agents[start + 1]) }
                        else { Color.clear.frame(height: layout.tileHeight) }
                    }
                }
            }
        }
    }

    private func tile(_ agent: CloudAgent) -> some View {
        let signed = agent.logged_in
        let status = signed ? p.text("已登录", "Signed in") : p.text("登录", "Sign in")
        let shape = RoundedRectangle(cornerRadius: 12)
        return Button { choose(agent) } label: {
            HStack(spacing: 11) {
                CloudAgentMark(engine: agent.engine)
                Text(agent.title).font(.system(size: 13.5, weight: .medium))
                    .lineLimit(1).minimumScaleFactor(0.8).frame(maxWidth: .infinity, alignment: .leading)
                if signed {
                    HStack(spacing: 4) {
                        Image(systemName: "checkmark").font(.system(size: 10, weight: .bold))
                        Text(status).font(.system(size: 11.5, weight: .semibold))
                    }
                    .foregroundStyle(success)
                    .padding(.leading, 7).padding(.trailing, 10).padding(.vertical, 4)
                    .background(Capsule().fill(SkiffTheme.adaptive(dark: 0x47BA69, light: 0xEDF7EF, darkAlpha: 0.11)))
                    .overlay(Capsule().strokeBorder(successLine, lineWidth: 1))
                    .fixedSize()
                } else {
                    HStack(spacing: 2) {
                        Text(status).font(.system(size: 12, weight: .medium))
                        Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold)).frame(width: 14)
                    }.foregroundStyle(SkiffTheme.muted).fixedSize()
                }
            }
            .padding(.leading, 12).padding(.trailing, 13).frame(minHeight: layout.tileHeight)
            .background(shape.fill(success.opacity(signed ? 0.055 : 0)))
            .background(shape.fill(cardColor).shadow(color: .black.opacity(0.055), radius: 2, y: 1))
            .overlay(shape.strokeBorder(signed ? successLine : SkiffTheme.line, lineWidth: 1))
            .contentShape(shape)
        }
        .buttonStyle(.plain)
        .accessibilityLabel(agent.title + ", " + status)
        .accessibilityAddTraits(signed ? .isSelected : [])
        .accessibilityIdentifier("cloud-engine-\(agent.engine.rawValue)")
    }
}

extension CloudEngine {
    var markTint: Color {
        switch self {
        case .codex: SkiffTheme.adaptive(dark: 0x34D399, light: 0x10A37F)
        case .claude: SkiffTheme.adaptive(dark: 0xE89275, light: 0xD97757)
        case .agy: SkiffTheme.adaptive(dark: 0x8B96F6, light: 0x5E6AD2)
        case .zcode: SkiffTheme.adaptive(dark: 0x7BA6FF, light: 0x4F86F7)
        case .gemini: SkiffTheme.adaptive(dark: 0x8DA6FF, light: 0x5C7CFA)
        case .copilot: SkiffTheme.adaptive(dark: 0x9AA2AD, light: 0x6E7681)
        case .cursor: SkiffTheme.adaptive(dark: 0x9194F7, light: 0x6366F1)
        case .kimi: SkiffTheme.adaptive(dark: 0x56C2F5, light: 0x0EA5E9)
        default: SkiffTheme.muted
        }
    }
}

private struct CloudAgentMark: View {
    let engine: CloudEngine

    var body: some View {
        let tint = engine.markTint
        let shape = RoundedRectangle(cornerRadius: 7)
        Canvas { context, size in
            context.scaleBy(x: size.width / 24, y: size.height / 24)
            var path = Path()
            func dot(_ x: CGFloat, _ y: CGFloat, _ radius: CGFloat) {
                let rect = CGRect(x: x - radius, y: y - radius, width: 2 * radius, height: 2 * radius)
                context.fill(Path(ellipseIn: rect), with: .color(tint))
            }
            switch engine {
            case .codex:
                path.addEllipse(in: CGRect(x: 4, y: 4, width: 16, height: 16))
                path.addLines([CGPoint(x: 9.5, y: 9.5), CGPoint(x: 14.5, y: 14.5)])
                path.addLines([CGPoint(x: 14.5, y: 9.5), CGPoint(x: 9.5, y: 14.5)])
            case .claude:
                path.addLines([CGPoint(x: 12, y: 4), CGPoint(x: 12, y: 20)])
                path.addLines([CGPoint(x: 4, y: 12), CGPoint(x: 20, y: 12)])
                path.addLines([CGPoint(x: 6.5, y: 6.5), CGPoint(x: 17.5, y: 17.5)])
                path.addLines([CGPoint(x: 17.5, y: 6.5), CGPoint(x: 6.5, y: 17.5)])
            case .agy:
                path.addLines([CGPoint(x: 12, y: 4), CGPoint(x: 4.5, y: 19), CGPoint(x: 19.5, y: 19)])
                path.closeSubpath()
                dot(12, 14, 1.5)
            case .zcode:
                path.addLines([CGPoint(x: 6, y: 7), CGPoint(x: 18, y: 7), CGPoint(x: 6, y: 17), CGPoint(x: 18, y: 17)])
            case .gemini:
                path.move(to: CGPoint(x: 12, y: 3))
                path.addCurve(to: CGPoint(x: 21, y: 12), control1: CGPoint(x: 12.6, y: 8.2), control2: CGPoint(x: 15.8, y: 11.4))
                path.addCurve(to: CGPoint(x: 12, y: 21), control1: CGPoint(x: 15.8, y: 12.6), control2: CGPoint(x: 12.6, y: 15.8))
                path.addCurve(to: CGPoint(x: 3, y: 12), control1: CGPoint(x: 11.4, y: 15.8), control2: CGPoint(x: 8.2, y: 12.6))
                path.addCurve(to: CGPoint(x: 12, y: 3), control1: CGPoint(x: 8.2, y: 11.4), control2: CGPoint(x: 11.4, y: 8.2))
            case .copilot:
                path.addRoundedRect(in: CGRect(x: 4, y: 8, width: 16, height: 9), cornerSize: CGSize(width: 4.5, height: 4.5))
                dot(9.5, 12.5, 1.2); dot(14.5, 12.5, 1.2)
            case .cursor:
                path.addLines([CGPoint(x: 5.5, y: 4.5), CGPoint(x: 19, y: 10.5), CGPoint(x: 12.8, y: 12.7), CGPoint(x: 10.5, y: 19)])
                path.closeSubpath()
            case .kimi:
                path.addLines([CGPoint(x: 7, y: 5), CGPoint(x: 7, y: 19)])
                path.addLines([CGPoint(x: 17, y: 5), CGPoint(x: 9.5, y: 12), CGPoint(x: 17, y: 19)])
            default:
                path.addLines([CGPoint(x: 4, y: 5), CGPoint(x: 10, y: 11), CGPoint(x: 4, y: 17)])
                path.addLines([CGPoint(x: 12, y: 19), CGPoint(x: 20, y: 19)])
            }
            let stroke: CGFloat = switch engine {
            case .codex, .gemini, .copilot: 1.85
            case .zcode: 2
            default: 1.9
            }
            context.stroke(path, with: .color(tint), style: StrokeStyle(lineWidth: stroke, lineCap: .round, lineJoin: .round))
        }
        .frame(width: 15, height: 15)
        .frame(width: 28, height: 28)
        .background(shape.fill(tint.opacity(0.11))).background(shape.fill(SkiffTheme.card))
        .overlay(shape.strokeBorder(tint.opacity(0.18), lineWidth: 1))
        .accessibilityHidden(true)
    }
}
