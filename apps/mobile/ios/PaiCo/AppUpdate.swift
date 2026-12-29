import SwiftUI
import UserNotifications

struct AppUpdate: Decodable {
    enum Status { case idle, checking, current, failed }

    let has_update: Bool
    let force_update: Bool
    let latest: Release?

    struct Release: Decodable {
        let platform: String
        let arch: String
        let release_id: String
        let version: String
        let build_number: Int
        let channel: String
        let release_notes: String?
        let external_url: String?

        func storeURL(info: [String: Any] = Bundle.main.infoDictionary ?? [:]) -> URL? {
            guard let raw = external_url, let identifier = raw.split(separator: "/").last else { return nil }
            // Match the entire target before URL parsing can normalize the authority or path.
            let app = #"^https://apps\.apple\.com(?::443)?/(?:[a-z]{2}/)?app/(?:(?:[\p{L}\p{N}_-]|%[89A-Fa-f][0-9A-Fa-f])+/)?id[1-9][0-9]{0,17}\z"#
            let flight = #"^https://testflight\.apple\.com(?::443)?/join/[A-Za-z0-9]{8}\z"#
            let appID = info["PaiCoAppStoreID"] as? String
            let invite = info["PaiCoTestFlightInviteCode"] as? String
            guard (channel == "stable" && appID == String(identifier.dropFirst(2)) && raw.range(of: app, options: .regularExpression) != nil) ||
                    (channel == "beta" && invite == String(identifier) && raw.range(of: flight, options: .regularExpression) != nil) else { return nil }
            return URL(string: raw)
        }

        func updateURL(gateway: Gateway, required: Bool, info: [String: Any] = Bundle.main.infoDictionary ?? [:]) -> URL? {
            storeURL(info: info) ?? (required ? nil : gateway.downloadPage)
        }

        func title(chinese: Bool) -> String {
            let label = "\(version) (\(build_number))"
            return (chinese ? "发现新版本 \(label)" : "Version \(label) available") +
                (channel == "beta" ? " · Beta" : (chinese ? " · 正式版" : " · Stable"))
        }
    }

    static let notificationID = "paico.app-update"
    static let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "—"
    static let build = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "—"

    func valid(for channel: String) -> Bool {
        guard let latest else { return !has_update && !force_update }
        return latest.platform == "ios" && ["universal", "any"].contains(latest.arch) &&
            latest.channel == channel && !latest.release_id.isEmpty && latest.build_number >= 0 &&
            latest.version.range(of: #"^[0-9]+\.[0-9]+\.[0-9]+\z"#, options: .regularExpression) != nil
    }

    func newer(than other: Release? = nil) -> Bool {
        guard has_update, let latest else { return false }
        let order = latest.version.compare(other?.version ?? Self.version, options: .numeric)
        return order == .orderedDescending ||
            (order == .orderedSame && latest.build_number > (other?.build_number ?? Int(Self.build) ?? 0))
    }
}

extension AppState {
    private func clearUpdateNotification() {
        guard !storage.isIsolated else { return }
        let center = UNUserNotificationCenter.current()
        center.removePendingNotificationRequests(withIdentifiers: [AppUpdate.notificationID])
        center.removeDeliveredNotifications(withIdentifiers: [AppUpdate.notificationID])
    }

    func changeBetaUpdates(_ enabled: Bool) {
        guard !updateRequired, enabled != preferences.betaUpdates else { return }
        preferences.defaults.removeObject(forKey: "dismissedUpdate")
        updateRevision += 1
        updateStatus = .idle
        appUpdate = nil
        clearUpdateNotification()
        preferences.betaUpdates = enabled
    }

    func dismissUpdate() {
        guard let update = appUpdate, !updateRequired else { return }
        preferences.defaults.set(update.latest?.release_id, forKey: "dismissedUpdate")
        updateRevision += 1
        updateStatus = .idle
        appUpdate = nil
        clearUpdateNotification()
    }

    private func release(_ channel: String, revision: Int) async -> AppUpdate? {
        let query = HTTPClient.form(["platform": "ios", "arch": "universal", "channel": channel,
                                     "current_version": AppUpdate.version, "current_build": AppUpdate.build])
        do {
            let data = try await auth.http.request("/release/v1/public/apps/paico/check?" + query)
            let result = try JSONDecoder().decode(AppUpdate.self, from: data)
            return result.valid(for: channel) ? result : nil
        } catch SkiffError.http(426, _) {
            if !Task.isCancelled, updateRevision == revision { auth.http.upgrade.requireUpdate() }
        } catch {}
        return nil
    }

    func checkUpdate(manual: Bool = false) async {
        guard updateStatus != .checking else { return }
        guard gateway.downloadPage != nil, !storage.isIsolated || transport != nil else {
            updateStatus = .failed
            return
        }
        updateRevision += 1
        let revision = updateRevision
        let beta = preferences.betaUpdates
        updateStatus = .checking
        async let stable = release("stable", revision: revision)
        async let preview = beta ? release("beta", revision: revision) : nil
        let (stableResult, betaResult) = await (stable, preview)
        guard revision == updateRevision else { return }
        guard !Task.isCancelled, beta == preferences.betaUpdates else { updateStatus = .idle; return }

        let defaults = preferences.defaults
        let candidates = [stableResult, betaResult].compactMap { $0 }.filter { $0.newer() }
        let forced = candidates.contains { $0.force_update }
        let next = candidates.max { left, right in right.newer(than: left.latest) }
        let failed = stableResult == nil || (beta && betaResult == nil)
        updateStatus = failed ? .failed : next == nil ? .current : .idle
        if appUpdate?.force_update == true && !forced { return }
        guard let release = next?.latest, manual || forced || updateRequired ||
                release.release_id != defaults.string(forKey: "dismissedUpdate") else {
            appUpdate = nil
            clearUpdateNotification()
            return
        }
        if appUpdate?.latest?.release_id != release.release_id { clearUpdateNotification() }
        appUpdate = AppUpdate(has_update: true, force_update: forced, latest: release)
        guard !storage.isIsolated, !manual else { return }
        let notified = defaults.stringArray(forKey: "notifiedUpdates") ?? []
        let center = UNUserNotificationCenter.current()
        guard !notified.contains(release.release_id),
              await center.notificationSettings().authorizationStatus == .authorized,
              !Task.isCancelled, revision == updateRevision else { return }
        let content = UNMutableNotificationContent()
        content.title = release.title(chinese: preferences.chinese)
        content.body = String((release.release_notes ?? "").prefix(140))
        content.userInfo = ["release_id": release.release_id]
        do {
            try await center.add(UNNotificationRequest(identifier: AppUpdate.notificationID, content: content, trigger: nil))
            guard revision == updateRevision else {
                if appUpdate == nil { clearUpdateNotification() }
                return
            }
            defaults.set(notified + [release.release_id], forKey: "notifiedUpdates")
        } catch { return }
    }
}

struct UpdateSettingsView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @State private var notificationsOff = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                VStack(spacing: 12) {
                    SkiffMark()
                    Text(p.text("和多位派派一起分工、交接，随时查看进展。", "Work with your Pais to share tasks, hand off work and follow progress."))
                        .font(.callout).multilineTextAlignment(.center)
                }.frame(maxWidth: .infinity)
                ProfileGroup {
                    LabeledContent(p.text("当前版本", "Current version"),
                                   value: "\(AppUpdate.version) (\(AppUpdate.build))")
                        .padding(15)
                    ProfileSeparator()
                    Toggle(p.text("接收 Beta 版更新", "Receive Beta Updates"), isOn: Binding(
                        get: { p.betaUpdates }, set: { enabled in
                            state.changeBetaUpdates(enabled)
                            Task { await state.checkUpdate() }
                        }))
                        .tint(.accentColor)
                        .padding(.horizontal, 15).padding(.vertical, 10)
                        .accessibilityIdentifier("skiff-beta-updates")
                    ProfileSeparator()
                    UpdateCheckButton()
                }
                if notificationsOff {
                    Text(p.text("系统通知未开启", "System notifications are off"))
                        .font(.footnote).foregroundStyle(SkiffTheme.muted).padding(.horizontal, 15)
                }
                if state.appUpdate != nil {
                    ProfileGroup { UpdateCard(expanded: true).padding(.vertical, 15) }
                }
            }
            .font(.callout)
            .padding(15)
            .frame(maxWidth: 560)
            .frame(maxWidth: .infinity)
        }
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .navigationTitle(p.text("派派协作", "PaiCo"))
        .navigationBarTitleDisplayMode(.inline)
        .task(id: phase) {
            guard phase == .active else { return }
            let status = await UNUserNotificationCenter.current().notificationSettings().authorizationStatus
            notificationsOff = status != .authorized
        }
    }
}

private struct UpdateCheckButton: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState

    var body: some View {
        VStack(spacing: 0) {
            if state.updateStatus == .failed {
                Text(state.appUpdate == nil ? p.text("检查更新失败", "Couldn’t check for updates") :
                        p.text("部分更新信息暂不可用", "Some update information is unavailable"))
                    .foregroundStyle(ProfileStyle.danger).padding(.top, 14)
            } else if state.updateStatus == .current && !state.updateRequired {
                Text(p.text("已是最新版本", "You’re up to date"))
                    .foregroundStyle(SkiffTheme.muted).padding(.top, 14)
            }
            Button {
                Task { await state.checkUpdate(manual: true) }
            } label: {
                HStack {
                    if state.updateStatus == .checking {
                        ProgressView()
                        Text(p.text("正在检查…", "Checking…"))
                    } else {
                        Text(state.updateStatus == .failed ? p.text("重试", "Retry") : p.text("检查更新", "Check for Updates"))
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 48)
                .contentShape(Rectangle())
            }
            .disabled(state.updateStatus == .checking)
            .accessibilityIdentifier("skiff-check-updates")
        }
        .frame(maxWidth: .infinity)
    }
}

struct UpdateGateView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState

    var body: some View {
        ScrollView {
            VStack(spacing: 20) {
                Text(p.text("当前版本过旧，请先更新", "Update required to continue"))
                    .font(.title2.bold()).foregroundStyle(SkiffTheme.ink)
                UpdateCard(expanded: true)
                UpdateCheckButton()
                if let url = state.gateway.downloadPage {
                    Link(p.text("打开官网下载页", "Open download page"), destination: url).frame(minHeight: 44)
                }
            }
            .padding().frame(maxWidth: 420)
            .frame(maxWidth: .infinity)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
    }
}

struct UpdateCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.openURL) private var openURL
    @State private var opening = false
    var expanded = false

    var body: some View {
        if let release = state.appUpdate?.latest {
            let store = release.storeURL()
            VStack(alignment: .leading, spacing: 8) {
                Text(release.title(chinese: p.chinese)).font(.headline)
                    .foregroundStyle(SkiffTheme.ink)
                if let notes = release.release_notes, !notes.isEmpty {
                    Text(notes).font(.callout).foregroundStyle(SkiffTheme.muted)
                        .lineLimit(expanded ? nil : 3)
                }
                if store == nil {
                    Text(release.channel == "beta" ? p.text("TestFlight 链接不可用", "TestFlight link unavailable") :
                            p.text("App Store 链接不可用", "App Store link unavailable"))
                        .font(.footnote).foregroundStyle(SkiffTheme.muted)
                }
                ViewThatFits(in: .horizontal) {
                    HStack { actions(release, store: store) }.fixedSize(horizontal: true, vertical: false)
                    VStack(alignment: .leading) { actions(release, store: store) }
                }
            }.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 14)
        }
    }

    @ViewBuilder private func actions(_ release: AppUpdate.Release, store: URL?) -> some View {
        if let url = release.updateURL(gateway: state.gateway, required: state.updateRequired) {
            Button {
                guard !opening, state.appUpdate?.latest?.release_id == release.release_id else { return }
                opening = true
                openURL(url) { success in
                    opening = false
                    if !success {
                        state.showLocalToast(zh: "无法打开更新链接", en: "Could not open the update link",
                                             resourceType: "update", resourceID: release.release_id, error: true)
                    }
                }
            } label: {
                Text(store == nil ? p.text("打开官网下载页", "Open download page") :
                        release.channel == "beta" ? p.text("前往 TestFlight", "Open TestFlight") :
                        p.text("前往 App Store", "Open App Store"))
            }
            .buttonStyle(.borderedProminent).controlSize(.large)
            .foregroundStyle(SkiffTheme.canvas)
            .disabled(opening)
        }
        if !state.updateRequired {
            Button(p.text("忽略", "Dismiss")) { state.dismissUpdate() }
                .foregroundStyle(SkiffTheme.muted).frame(minWidth: 64, minHeight: 44)
        }
    }
}
