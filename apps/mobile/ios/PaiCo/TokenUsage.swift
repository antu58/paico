import SwiftUI

func formatTokenUsage(_ value: Int64) -> String {
    guard value >= 1_000 else { return String(value) }
    let millions = value >= 999_950
    let step: Int64 = millions ? 100_000 : 100
    let tenths = value / step + (value % step >= step / 2 ? 1 : 0)
    return "\(tenths / 10).\(tenths % 10)" + (millions ? "M" : "K")
}

func tokenUsageText(_ value: Int64) -> Text {
    Text(formatTokenUsage(value)).accessibilityLabel(Text(value, format: .number))
}

struct TokenUsage: Decodable, Equatable {
    struct Model: Decodable, Equatable {
        let model, series: String
        let total_tokens: Int64
    }
    struct Group: Decodable, Identifiable, Equatable {
        let id, name: String
        let total_tokens: Int64
        let models: [Model]
    }
    let total_tokens: Int64?
    let bots, nodes: [Group]
}

struct TokenUsageView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @State private var days = 1
    @State private var retry = 0
    @State private var failed = false
    @State private var data: TokenUsage?
    let load: (Int) async throws -> TokenUsage

    var body: some View {
        ScrollView {
            VStack(spacing: 20) {
                Picker(p.text("时间范围", "Period"), selection: $days) {
                    Text(p.text("今日", "Today")).tag(1)
                    Text(p.text("7 日", "7 days")).tag(7)
                    Text(p.text("30 日", "30 days")).tag(30)
                }
                .pickerStyle(.segmented)
                .onChange(of: days) { data = nil }
                if failed {
                    Text(p.text("加载失败", "Could not load usage"))
                    Button(p.text("重试", "Retry")) { retry += 1 }
                } else if let data {
                    if let total = data.total_tokens {
                        VStack(spacing: 4) {
                            Text(p.text("总消耗", "Total tokens")).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                            tokenUsageText(total).font(.largeTitle.bold()).minimumScaleFactor(0.6).lineLimit(1)
                        }
                        section(p.text("派派", "Pais"), data.bots)
                        section(p.text("工作节点设备", "Execution devices"), data.nodes)
                    } else {
                        Text(p.text("暂无 Token 用量记录", "No token usage reported")).foregroundStyle(SkiffTheme.muted)
                    }
                } else { ProgressView() }
            }
            .monospacedDigit()
            .frame(maxWidth: 560)
            .padding(16)
        }
        .frame(maxWidth: .infinity)
        .background(ProfileStyle.canvas)
        .navigationTitle(p.text("Token 统计", "Token Usage"))
        .navigationBarTitleDisplayMode(.inline)
        .task(id: [days, retry, state.usageRefresh, phase == .active ? 1 : 0]) {
            guard phase == .active else { return }
            failed = false
            do {
                let value = try await load(days)
                if !Task.isCancelled && data != value { data = value }
            } catch { if !Task.isCancelled && data == nil { failed = true } }
        }
    }

    @ViewBuilder private func section(_ title: String, _ groups: [TokenUsage.Group]) -> some View {
        if !groups.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                SkiffSectionHeader(title).padding(.horizontal, 10)
                ProfileGroup {
                    ForEach(groups) { group in
                        if group.id != groups.first?.id { ProfileSeparator() }
                        VStack(spacing: 8) {
                            row(group.name, group.total_tokens).font(.headline)
                            ForEach(group.models.indices, id: \.self) { index in
                                let item = group.models[index]
                                row(item.model.isEmpty ? item.series : item.model, item.total_tokens)
                                    .font(.subheadline).foregroundStyle(SkiffTheme.muted)
                            }
                        }.padding(15)
                    }
                }
            }
        }
    }

    private func row(_ title: String, _ tokens: Int64) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(title)
            Spacer(minLength: 12)
            tokenUsageText(tokens).lineLimit(1).minimumScaleFactor(0.65).layoutPriority(1)
        }
    }
}
