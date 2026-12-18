import SwiftUI
import UserNotifications

struct AppUpdate: Decodable {
    let has_update: Bool
    let force_update: Bool
    let latest: Release?

    struct Release: Decodable {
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
            guard (appID == String(identifier.dropFirst(2)) && raw.range(of: app, options: .regularExpression) != nil) ||
                    (invite == String(identifier) && raw.range(of: flight, options: .regularExpression) != nil) else { return nil }
            return URL(string: raw)
        }

        func updateURL(gateway: Gateway, required: Bool, info: [String: Any] = Bundle.main.infoDictionary ?? [:]) -> URL? {
            storeURL(info: info) ?? (required ? nil : gateway.downloadPage)
        }

        func title(chinese: Bool) -> String {
            let label = "\(version) (\(build_number))"
            return (chinese ? "发现新版本 \(label)" : "Version \(label) available") +
                (channel == "beta" ? (chinese ? " · 测试版" : " · Beta") : "")
        }
    }

    static let notificationID = "paico.app-update"
    static let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "—"
    static let build = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "—"

    func visible(beta: Bool, dismissed: String?) -> Bool {
        guard has_update, let latest, !latest.release_id.isEmpty,
              latest.version.range(of: #"^[0-9]+\.[0-9]+\.[0-9]+$"#, options: .regularExpression) != nil,
              latest.build_number >= 0, latest.channel == (beta ? "beta" : "stable") else { return false }
        let order = latest.version.compare(Self.version, options: .numeric)
        guard order == .orderedDescending || (order == .orderedSame && latest.build_number > (Int(Self.build) ?? 0))
        else { return false }
        return force_update || latest.release_id != dismissed
    }
}

extension AppState {
    func changeBetaUpdates(_ enabled: Bool) {
        guard !updateRequired else { return }
        preferences.defaults.removeObject(forKey: "dismissedUpdate")
        appUpdate = nil
        preferences.betaUpdates = enabled
    }

    func dismissUpdate() {
        guard let update = appUpdate, !updateRequired else { return }
        preferences.defaults.set(update.latest?.release_id, forKey: "dismissedUpdate")
        appUpdate = nil
    }

    func checkUpdate() async {
        guard gateway.downloadPage != nil else { return }
        let beta = preferences.betaUpdates
        let defaults = preferences.defaults
        let query = HTTPClient.form(["platform": "ios", "arch": "universal", "channel": beta ? "beta" : "stable",
                                     "current_version": AppUpdate.version, "current_build": AppUpdate.build])
        guard let data = try? await auth.http.request("/release/v1/public/apps/paico/check?" + query),
              let result = try? JSONDecoder().decode(AppUpdate.self, from: data),
              !Task.isCancelled, preferences.betaUpdates == beta else { return }
        let next = result.visible(beta: beta, dismissed: defaults.string(forKey: "dismissedUpdate")) ? result : nil
        if appUpdate?.force_update == true && next?.force_update != true { return }
        appUpdate = next
        let notified = defaults.stringArray(forKey: "notifiedUpdates") ?? []
        let center = UNUserNotificationCenter.current()
        guard let release = appUpdate?.latest, !notified.contains(release.release_id),
              await center.notificationSettings().authorizationStatus == .authorized,
              !Task.isCancelled, appUpdate?.latest?.release_id == release.release_id else { return }
        let content = UNMutableNotificationContent()
        content.title = release.title(chinese: preferences.chinese)
        content.body = String((release.release_notes ?? "").prefix(140))
        do {
            try await center.add(UNNotificationRequest(identifier: AppUpdate.notificationID, content: content, trigger: nil))
            defaults.set(notified + [release.release_id], forKey: "notifiedUpdates")
        } catch { return }
    }
}

struct UpdateGateView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState

    var body: some View {
        VStack(spacing: 20) {
            Text(p.text("当前版本过旧，请先更新", "Update required to continue"))
                .font(.title2.bold()).foregroundStyle(SkiffTheme.ink)
            UpdateCard()
            if let url = state.gateway.downloadPage {
                Link(p.text("打开官网下载页", "Open download page"), destination: url).frame(minHeight: 44)
            }
        }
        .padding().frame(maxWidth: 420)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(SkiffTheme.canvas.ignoresSafeArea())
    }
}

struct UpdateCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.openURL) private var openURL

    var body: some View {
        if let update = state.appUpdate, let release = update.latest {
            VStack(alignment: .leading, spacing: 8) {
                Text(release.title(chinese: p.chinese)).font(.system(size: 14.5, weight: .semibold))
                    .foregroundStyle(SkiffTheme.ink)
                if let notes = release.release_notes, !notes.isEmpty {
                    Text(notes).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted).lineLimit(3)
                }
                HStack {
                    if let url = release.updateURL(gateway: state.gateway, required: state.updateRequired) {
                        SkiffSecondaryButton(title: p.text("前往更新", "Update"), compact: true) {
                            openURL(url) { success in
                                if !success {
                                    state.showLocalToast(zh: "无法打开更新链接", en: "Could not open the update link",
                                                         resourceType: "update", resourceID: release.release_id, error: true)
                                }
                            }
                        }
                    }
                    if !state.updateRequired {
                        SkiffSecondaryButton(title: p.text("忽略", "Dismiss"), compact: true, ghost: true) {
                            state.dismissUpdate()
                        }
                    }
                }
            }.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 14)
        }
    }
}
