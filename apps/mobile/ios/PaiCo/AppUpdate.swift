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

        var storeURL: URL? {
            guard let raw = external_url, let url = URL(string: raw, encodingInvalidCharacters: false),
                  url.scheme == "https", url.host?.isEmpty == false, url.user == nil, url.password == nil
            else { return nil }
            return url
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
        guard has_update, let latest, !latest.release_id.isEmpty, !latest.version.isEmpty,
              latest.channel == (beta ? "beta" : "stable") else { return false }
        return force_update || latest.release_id != dismissed
    }
}

extension AppState {
    func changeBetaUpdates(_ enabled: Bool) {
        preferences.defaults.removeObject(forKey: "dismissedUpdate")
        appUpdate = nil
        preferences.betaUpdates = enabled
    }

    func dismissUpdate() {
        guard let update = appUpdate, !update.force_update else { return }
        preferences.defaults.set(update.latest?.release_id, forKey: "dismissedUpdate")
        appUpdate = nil
    }

    func checkUpdate() async {
        let beta = preferences.betaUpdates
        let defaults = preferences.defaults
        let query = HTTPClient.form(["platform": "ios", "arch": "universal", "channel": beta ? "beta" : "stable",
                                     "current_version": AppUpdate.version, "current_build": AppUpdate.build])
        guard let data = try? await auth.http.request("/release/v1/public/apps/paico/check?" + query),
              let result = try? JSONDecoder().decode(AppUpdate.self, from: data),
              !Task.isCancelled, preferences.betaUpdates == beta else { return }
        appUpdate = result.visible(beta: beta, dismissed: defaults.string(forKey: "dismissedUpdate")) ? result : nil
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
                    if let url = release.storeURL {
                        SkiffSecondaryButton(title: p.text("前往更新", "Update"), compact: true) {
                            openURL(url) { success in
                                if !success {
                                    state.showLocalToast(zh: "无法打开更新链接", en: "Could not open the update link",
                                                         resourceType: "update", resourceID: release.release_id, error: true)
                                }
                            }
                        }
                    }
                    if !update.force_update {
                        SkiffSecondaryButton(title: p.text("忽略", "Dismiss"), compact: true, ghost: true) {
                            state.dismissUpdate()
                        }
                    }
                }
            }.frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 14)
        }
    }
}
