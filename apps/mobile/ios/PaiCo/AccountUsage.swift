import SwiftUI

// One instance per registered account and sign-in epoch. A temporary loss of
// confirmation keeps the last display, but cannot start a request.
@MainActor @Observable final class AccountUsage {
    enum Access { case confirmed, pending, revoked }
    enum Period: Int, CaseIterable { case today = 1, week = 7, month = 30 }

    struct Summary {
        let used: Int64
        let limit: Int64?
    }

    struct Report {
        struct Model {
            let name: String
            let chat, execution: Int64
            var total: Int64 { chat + execution }
        }
        let models: [Model]
        let chat, execution: Int64
        var total: Int64 { chat + execution }

        init(models: [Model]) throws {
            var chat: Int64 = 0, execution: Int64 = 0
            for row in models {
                guard row.chat >= 0, row.execution >= 0,
                      row.chat <= Int64.max - chat - execution,
                      row.execution <= Int64.max - chat - execution - row.chat else {
                    throw SkiffError.invalidResponse
                }
                chat += row.chat
                execution += row.execution
            }
            self.models = models.sorted { $0.total > $1.total }
            self.chat = chat
            self.execution = execution
        }
    }

    private let current: @MainActor () -> Access
    private var revoked = false
    var access: Access { revoked ? .revoked : current() }
    let summary: UsageRead<Summary>
    private(set) var reports: [Period: UsageRead<Report>] = [:]
    var period = Period.today
    var presented = false

    init(access: @escaping @MainActor () -> Access,
         summary: @escaping @MainActor () async throws -> Summary?,
         report: @escaping @MainActor (Period) async throws -> Report?) {
        self.current = access
        self.summary = UsageRead(load: summary)
        for period in Period.allCases { reports[period] = UsageRead { try await report(period) } }
    }

    func update() {
        switch access {
        case .pending: return
        case .revoked: revoke()
        case .confirmed:
            summary.start(current)
            if presented { reports[period]?.start(current) }
        }
    }

    func revoke() {
        revoked = true
        presented = false
        period = .today
        clear()
    }

    func invalidate() {
        clear()
        update()
    }

    private func clear() {
        summary.clear()
        for read in reports.values { read.clear() }
    }
}

@MainActor @Observable final class UsageRead<Value> {
    private let load: @MainActor () async throws -> Value?
    @ObservationIgnored private var task: Task<Void, Never>?
    private(set) var result: Result<Value?, Error>?

    init(load: @escaping @MainActor () async throws -> Value?) { self.load = load }

    func start(_ access: @escaping @MainActor () -> AccountUsage.Access) {
        guard task == nil, result == nil else { return }
        task = Task { [weak self, load] in
            guard !Task.isCancelled else { return }
            guard access() == .confirmed else { self?.task = nil; return }
            let value: Result<Value?, Error>
            do { value = .success(try await load()) }
            catch { value = .failure(error) }
            guard !Task.isCancelled else { return }
            self?.task = nil
            if access() != .revoked { self?.result = value }
        }
    }

    func clear() {
        task?.cancel()
        task = nil
        result = nil
    }

    deinit { task?.cancel() }
}

struct AccountUsageCard: View {
    @Environment(\.dynamicTypeSize) private var typeSize
    @EnvironmentObject private var p: Preferences
    @Bindable var usage: AccountUsage

    private func subtitle(exact: Bool = false) -> String {
        switch usage.summary.result {
        case nil: usage.access == .pending ? p.text("等待连接…", "Waiting for connection…") : p.text("加载中…", "Loading…")
        case .failure: p.text("暂时无法加载", "Usage unavailable")
        case .success(nil): p.text("暂无用量数据", "No usage data")
        case .success(let value?):
            p.text("累计已用 ", "All-time used ") + (exact ? value.used.formatted(.number.locale(p.locale)) : formatTokenUsage(value.used))
                + (value.limit.map { p.text(" / 额度 ", " / Limit ") + $0.formatted(.number.locale(p.locale)) } ?? "")
        }
    }

    var body: some View {
        Group {
            if usage.access != .revoked {
                ProfileGroup {
                    Button { usage.period = .today; usage.presented = true } label: {
                        HStack(spacing: 11) {
                            Image(systemName: "chart.bar").frame(width: 22).foregroundStyle(SkiffTheme.muted)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(p.text("Token 用量", "Token usage"))
                                    .font(.subheadline.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                                ZStack(alignment: .leading) {
                                    if typeSize >= .xxLarge { Text("\n").hidden() }
                                    Text(subtitle()).accessibilityLabel(subtitle(exact: true))
                                }
                                .font(.footnote).monospacedDigit().foregroundStyle(SkiffTheme.muted)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .fixedSize(horizontal: false, vertical: true)
                            Image(systemName: "chevron.right")
                                .font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.weak)
                        }
                        .padding(.horizontal, 14).padding(.vertical, 11)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("account-usage")
                }
                .sheet(isPresented: $usage.presented) {
                    AccountUsageDetails(usage: usage).skiffSheetNavigation(background: ProfileStyle.canvas)
                }
            }
        }
        .onChange(of: usage.access, initial: true) { usage.update() }
        .onChange(of: usage.presented) { usage.update() }
        .onDisappear { if usage.access == .revoked { usage.update() } }
    }
}

private struct AccountUsageDetails: View {
    @EnvironmentObject private var p: Preferences
    @Bindable var usage: AccountUsage

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Picker(p.text("时间范围", "Period"), selection: $usage.period) {
                    Text(p.text("今日", "Today")).tag(AccountUsage.Period.today)
                    Text(p.text("近 7 天", "Last 7 days")).tag(AccountUsage.Period.week)
                    Text(p.text("近 30 天", "Last 30 days")).tag(AccountUsage.Period.month)
                }
                .pickerStyle(.segmented)
                .onChange(of: usage.period, initial: true) { usage.update() }

                switch usage.reports[usage.period]?.result {
                case nil:
                    if usage.access == .pending { status(p.text("等待连接…", "Waiting for connection…")) }
                    else { ProgressView().frame(maxWidth: .infinity) }
                case .failure: status(p.text("暂时无法加载", "Usage unavailable"))
                case .success(nil): status(p.text("暂无用量数据", "No usage data"))
                case .success(let report?):
                    ProfileGroup {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(p.text("周期总量", "Period total")).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                            tokenUsageText(report.total).font(.largeTitle.bold())
                                .fixedSize(horizontal: false, vertical: true)
                        }.padding(15)
                        ProfileSeparator()
                        row(p.text("对话", "Chat"), report.chat)
                        ProfileSeparator()
                        row(p.text("执行", "Execution"), report.execution)
                    }
                    if report.models.isEmpty {
                        status(p.text("本周期暂无用量", "No usage this period"))
                    } else {
                        VStack(alignment: .leading, spacing: 8) {
                            SkiffSectionHeader(p.text("按模型", "By model")).padding(.horizontal, 10)
                            ProfileGroup {
                                ForEach(report.models.indices, id: \.self) { index in
                                    if index > 0 { ProfileSeparator() }
                                    let model = report.models[index]
                                    row(model.name, model.total)
                                }
                            }
                        }
                    }
                }
            }
            .monospacedDigit()
            .frame(maxWidth: 560)
            .padding(16)
        }
        .navigationTitle(p.text("Token 用量", "Token usage"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { usage.presented = false }
            }
        }
    }

    private func status(_ message: String) -> some View {
        Text(message).foregroundStyle(SkiffTheme.muted).frame(maxWidth: .infinity)
    }

    private func row(_ label: String, _ value: Int64) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack {
                Text(label)
                Spacer(minLength: 12)
                tokenUsageText(value)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text(label)
                tokenUsageText(value)
            }
        }
        .font(.subheadline)
        .padding(.horizontal, 15).padding(.vertical, 11)
        .frame(maxWidth: .infinity, minHeight: 48, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}
