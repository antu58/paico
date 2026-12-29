import SwiftUI

func scheduleFailure(_ raw: String, chinese: Bool) -> String {
    let lower = raw.lowercased()
    if (lower.contains("模型") || lower.contains("model")) &&
        (lower.contains("不可用") || lower.contains("unavailable")) {
        return chinese ? "模型服务暂时不可用，请稍后重试。" : "Model service unavailable. Try again later."
    }
    if lower.contains("超时") || lower.contains("timeout") || lower.contains("timed out") {
        return chinese ? "执行超时，请稍后重试。" : "The run timed out. Try again later."
    }
    let parts = raw.components(separatedBy: " / ").map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
    if let reason = parts.first(where: {
        !$0.isEmpty && $0.count <= 90 && !$0.contains(where: \.isNewline) &&
        $0.range(of: #"[{}_/]|://"#, options: .regularExpression) == nil &&
        ($0.range(of: #"[一-鿿]"#, options: .regularExpression) != nil) == chinese
    }) {
        return reason + (chinese ? " · 请稍后重试。" : " · Try again later.")
    }
    return chinese ? "执行失败，请检查任务设置后重试。" : "Run failed. Check the task settings and retry."
}

private struct ScheduleFailureView: View {
    let raw: String
    let chinese: Bool
    @State private var expanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text((chinese ? "最近失败 · " : "Last failure · ") + scheduleFailure(raw, chinese: chinese))
                .foregroundStyle(SkiffTheme.danger)
            Button {
                expanded.toggle()
            } label: {
                Label(expanded ? (chinese ? "收起详情" : "Hide details") : (chinese ? "查看详情" : "Details"),
                      systemImage: expanded ? "chevron.down" : "chevron.right")
                    .frame(minHeight: 44)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("skiff-schedule-error-toggle")
            if expanded {
                Text(verbatim: raw).textSelection(.enabled).accessibilityIdentifier("skiff-schedule-error-detail")
            }
        }
        .font(.system(size: 12))
        .foregroundStyle(SkiffTheme.muted)
    }
}

extension ScheduledTask {
    func frequency(chinese: Bool, compact: Bool = false) -> String {
        func t(_ zh: String, _ en: String) -> String { chinese ? zh : en }
        switch schedule_kind {
        case "once":
            return t("单次", "Once") + (dateLabel(run_at, chinese: chinese, compact: compact).map { " · " + $0 } ?? "")
        case "interval":
            let units: [(Int64, String, String)] = [(86400, "天", "day"), (3600, "小时", "hour"), (60, "分钟", "minute"), (1, "秒", "second")]
            var seconds = interval_seconds
            var parts: [String] = []
            for (divisor, zh, en) in units where seconds >= divisor {
                let count = seconds / divisor
                seconds %= divisor
                parts.append(chinese ? "\(count) \(zh)" : "\(count) \(en)" + (count == 1 ? "" : "s"))
            }
            return t("每 ", "Every ") + (parts.isEmpty ? "—" : parts.joined(separator: " "))
        case "cron":
            return cronLabel(chinese: chinese, compact: compact)
        default:
            return t("定时执行", "Scheduled")
        }
    }

    func dateLabel(_ value: String?, chinese: Bool, includesTimezone: Bool = true, compact: Bool = false) -> String? {
        let date = Conversation.parseDate(value)
        guard date != .distantPast else { return nil }
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: chinese ? "zh_CN" : "en_US")
        formatter.timeZone = TimeZone(identifier: timezone) ?? .current
        if compact {
            formatter.dateFormat = "MM-dd HH:mm"
            return formatter.string(from: date)
        }
        formatter.dateStyle = .medium
        formatter.timeStyle = .short
        let localTime = formatter.string(from: date)
        return includesTimezone ? localTime + " · " + timezone : localTime
    }

    private func cronLabel(chinese: Bool, compact: Bool) -> String {
        func t(_ zh: String, _ en: String) -> String { chinese ? zh : en }
        let fields = cron_expr.split(whereSeparator: \.isWhitespace).map(String.init)
        guard fields.count == 5 else { return t("自定义定时", "Custom schedule") }
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: chinese ? "zh_CN" : "en_US")
        let weekdays = formatter.weekdaySymbols ?? []
        let months = formatter.monthSymbols ?? []
        func values(_ field: String, _ range: ClosedRange<Int>) -> [Int] {
            var result = Set<Int>()
            for item in field.split(separator: ",") {
                let pieces = item.split(separator: "/")
                guard let base = pieces.first else { continue }
                let step = pieces.count == 2 ? Int(pieces[1]) ?? 0 : 1
                guard step > 0 else { continue }
                let bounds = base.split(separator: "-").compactMap { Int($0) }
                let start = base == "*" ? range.lowerBound : bounds.first ?? -1
                let end = base == "*" || (pieces.count == 2 && bounds.count == 1) ? range.upperBound : bounds.last ?? -1
                guard range.contains(start), range.contains(end), start <= end else { continue }
                result.formUnion(stride(from: start, through: end, by: step))
            }
            return result.sorted()
        }
        let minutes = values(fields[0], 0...59)
        let hours = values(fields[1], 0...23)
        let days = values(fields[2], 1...31)
        let monthNumbers = values(fields[3], 1...12)
        let weekNumbers = Set(values(fields[4], 0...7).map { $0 % 7 }).sorted()
        func hasWildcard(_ field: String) -> Bool {
            field.split(separator: ",").contains { $0.split(separator: "/").first == "*" }
        }
        let weekly = weekNumbers.compactMap { weekdays.indices.contains($0) ? weekdays[$0] : nil }.joined(separator: t("、", ", "))
        let monthly = days.map(String.init).joined(separator: t("、", ", "))
        var calendar = t("每天", "Daily")
        if fields[2] != "*" && fields[4] != "*" {
            if hasWildcard(fields[2]) || hasWildcard(fields[4]) {
                calendar = t("每月 \(monthly) 日且为\(weekly)", "On day \(monthly) of the month and \(weekly)")
            } else {
                calendar = t("每月 \(monthly) 日或\(weekly)", "On day \(monthly) of the month or \(weekly)")
            }
        } else if fields[2] != "*" {
            calendar = t("每月 \(monthly) 日", "Monthly on day \(monthly)")
        } else if fields[4] != "*" {
            calendar = weekNumbers == Array(1...5) ? t("每个工作日", "Weekdays") : t("每周 \(weekly)", "Every \(weekly)")
        }
        if fields[3] != "*" {
            let names = monthNumbers.compactMap { months.indices.contains($0 - 1) ? months[$0 - 1] : nil }.joined(separator: t("、", ", "))
            calendar = names + " · " + calendar
        }
        let time: String
        if !minutes.isEmpty && !hours.isEmpty && minutes.count * hours.count <= 8 {
            time = hours.flatMap { hour in minutes.map { String(format: "%02d:%02d", hour, $0) } }.joined(separator: t("、", ", "))
        } else {
            let hourLabel = fields[1] == "*" ? t("每小时", "Every hour") : t("\(hours.map(String.init).joined(separator: "、")) 时", "Hours " + hours.map(String.init).joined(separator: ", "))
            let minuteLabel = fields[0] == "*" ? t("每分钟", "every minute") : t("\(minutes.map(String.init).joined(separator: "、")) 分", "minutes " + minutes.map(String.init).joined(separator: ", "))
            time = hourLabel + " · " + minuteLabel
        }
        return calendar + t(" ", " at ") + time + (compact ? "" : " · " + timezone)
    }
}

enum ScheduleFilter: CaseIterable {
    case all, enabled, paused, completed

    @MainActor func label(_ p: Preferences) -> String {
        switch self {
        case .all: p.text("全部", "All")
        case .enabled: p.text("已启用", "Enabled")
        case .paused: p.text("已暂停", "Paused")
        case .completed: p.text("已完成", "Completed")
        }
    }
}

extension ScheduledTask {
    var scheduleFilter: ScheduleFilter { completed ? .completed : enabled ? .enabled : .paused }
}

struct SchedulesView: View {
    @State private var list = TaskListState(scheduled: true)
    var sidebarWidth: CGFloat?

    var body: some View { TaskListView(list: $list, sidebarWidth: sidebarWidth) }
}

struct ScheduleRows: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Binding var list: TaskListState
    @FocusState.Binding var focused: Bool
    let split: Bool

    var body: some View {
        let query = list.scheduleQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        let rows = state.workspace.schedules.filter {
            (list.scheduleFilter == .all || $0.scheduleFilter == list.scheduleFilter)
            && (query.isEmpty || $0.content.localizedCaseInsensitiveContains(query))
        }
        Group {
            if state.workspace.schedules.isEmpty {
                SkiffEmptyState(title: p.text("暂无定时任务", "No Scheduled Tasks"),
                                subtitle: p.text("可在对话中让派派为你创建", "Ask a Pai in chat to create one."),
                                symbol: "clock")
            } else if rows.isEmpty {
                RiverEmptyState(scene: .drift, title: p.text("没有找到相关定时任务", "No matching schedules"),
                                focused: focused, actionTitle: p.text("清除条件", "Clear search and filter")) {
                    list.scheduleQuery = ""
                    list.scheduleFilter = .all
                }
            } else {
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(rows) { task in
                            let selected = split && list.scheduleID == task.id
                            Button {
                                focused = false
                                list.scheduleID = task.id
                            } label: {
                                TaskLine(title: task.content) {
                                    Image(systemName: "clock.arrow.circlepath").font(.system(size: 14))
                                        .foregroundStyle(SkiffTheme.muted)
                                } metadata: {
                                    HStack(spacing: 6) {
                                        Text(task.frequency(chinese: p.chinese, compact: true)).lineLimit(1).minimumScaleFactor(0.86)
                                        Spacer(minLength: 0)
                                        if task.running { SessionStatusRing(status: .running) }
                                        Text(task.scheduleFilter.label(p)).fixedSize()
                                    }.font(.caption).foregroundStyle(SkiffTheme.muted)
                                }.padding(.trailing, 12)
                            }
                            .buttonStyle(.plain)
                            .taskRow(selected: selected, divider: task.id != rows.last?.id)
                            .accessibilityIdentifier("skiff-schedule-" + task.id)
                        }
                    }
                    .padding(.horizontal, 6)
                }
                .scrollDismissesKeyboard(.interactively)
            }
        }
        .task(id: list.scheduled) {
            if list.scheduled { state.requestSync(workspace: true, transfers: false, refreshTasks: true) }
        }
    }
}

struct ScheduleDetail: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let task: ScheduledTask
    var close: (() -> Void)?
    @State private var deleting = false

    private var deleteButton: some View {
        Button(role: .destructive) { deleting = true } label: {
            Image(systemName: "trash").frame(width: 44, height: 44).contentShape(Rectangle())
        }
        .disabled(state.busy)
        .accessibilityLabel(p.text("删除", "Delete"))
        .accessibilityIdentifier("skiff-schedule-delete-" + task.id)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let close {
                    HStack(spacing: 0) {
                        Text(Area.schedules.label(p)).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                        Spacer()
                        deleteButton
                        TabletBarButton(symbol: "xmark", label: p.text("关闭", "Close"), action: close)
                    }
                }
                Text(task.content).taskDetailTitle()
                    .accessibilityIdentifier("skiff-schedule-content-" + task.id)
                HStack(spacing: 8) {
                    if task.running {
                        SessionStatusRing(status: .running)
                        Text(p.text("运行中", "Running")).foregroundStyle(SkiffTheme.statusRunningText)
                    }
                    Text(task.scheduleFilter.label(p))
                    Spacer()
                    if !task.completed {
                        Toggle(p.text("启用", "Enabled"), isOn: Binding(get: { task.enabled }, set: { enabled in
                            Task { await state.setScheduleEnabled(task.id, enabled: enabled) }
                        }))
                        .labelsHidden()
                        .disabled(state.busy || (task.running && !task.enabled))
                        .accessibilityIdentifier("skiff-schedule-toggle-" + task.id)
                    }
                }.frame(minHeight: 44)
                VStack(alignment: .leading, spacing: 8) {
                    Label(task.frequency(chinese: p.chinese), systemImage: "clock")
                    if let next = task.dateLabel(task.next_run_at, chinese: p.chinese, includesTimezone: task.schedule_kind == "interval") {
                        Text(p.text("下次：", "Next: ") + next)
                    }
                    Text(p.text("执行：", "Executor: ") + (state.workspace.bots.first { $0.id == task.executor_bot_id }?.displayName(chinese: p.chinese) ?? task.executor_bot_name))
                    Text(p.text("创建：", "Created by: ") + (state.workspace.bots.first { $0.id == task.creator_bot_id }?.displayName(chinese: p.chinese) ?? task.creator_bot_name))
                }
                if !task.running && !task.last_error.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    ScheduleFailureView(raw: task.last_error, chinese: p.chinese).id(task.last_error)
                }
                Divider()
                HStack(spacing: 10) {
                    Button { Task { await state.runSchedule(task.id) } } label: {
                        Label(p.text("立即执行", "Run now"), systemImage: "play").frame(minHeight: 44)
                    }
                    .disabled(state.busy || task.running)
                    .accessibilityIdentifier("skiff-schedule-run-" + task.id)
                    if task.conversationID != nil {
                        Button { state.openScheduleConversation(task.id) } label: {
                            Label(p.text("查看会话", "Chat"), systemImage: "bubble.left").frame(minHeight: 44)
                        }
                        .accessibilityIdentifier("skiff-schedule-chat-" + task.id)
                    }
                }
                .buttonStyle(.plain).foregroundStyle(SkiffTheme.ink)
                if let id = task.task_id { ScheduleHistory(task: id).id(task.updated_at) }
            }
            .font(.subheadline).foregroundStyle(SkiffTheme.muted)
            .padding(.horizontal, 20).padding(.vertical, 4).frame(maxWidth: 740)
        }
        .background(SkiffTheme.canvas)
        .navigationTitle(Area.schedules.label(p))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if close == nil { ToolbarItem(placement: .topBarTrailing) { deleteButton } }
        }
        .alert(p.text("删除定时任务？", "Delete scheduled task?"), isPresented: $deleting) {
            Button(p.text("删除", "Delete"), role: .destructive) { Task { await state.deleteSchedule(task.id) } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: {
            Text(p.text("「\(task.content)」将不再定时执行，已有会话保留。", "“\(task.content)” will no longer run on a schedule. Its conversation will be kept."))
        }
    }
}

private struct ScheduleHistory: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    let task: String
    @State private var rows: [HandoffCard] = []
    @State private var expanded = false
    @State private var more = false
    @State private var cursor: Int64 = 0
    @State private var failed = false

    var body: some View {
        DisclosureGroup(p.text("运行记录", "Run history"), isExpanded: $expanded) {
            if expanded {
                let days = Dictionary(grouping: rows) { String($0.created_at.prefix(10)) }
                ForEach(days.keys.sorted(by: >), id: \.self) { day in
                    DisclosureGroup(day) {
                        ForEach(days[day] ?? []) { card in HandoffRow(card: card) }
                    }
                }
                if more { Button(p.text("更早", "Earlier")) { cursor = rows.last?.created_seq ?? 0 } }
                if failed { Text(p.text("读取失败", "Failed to load")) }
            }
        }
        .recoveringRead(id: "\(expanded)-\(cursor)") {
            guard expanded, let session = state.session else { return true }
            do {
                let page = try await state.repository.taskCards(task, before: cursor)
                guard !Task.isCancelled, session == state.session else { return true }
                rows = (cursor == 0 ? [] : rows.filter { $0.created_seq >= cursor }) + page.cards
                more = page.cards.count == 50
                failed = false
            } catch { if !Task.isCancelled && rows.isEmpty { failed = true }; throw error }
            return true
        }
    }
}
