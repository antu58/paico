import Foundation
import SwiftUI
import UIKit

struct AppInstalledVersion: Equatable {
    let name: String
    let build: String

    static var current: Self {
        Self(name: Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "",
             build: Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "0")
    }

    // Existing 1.0 metadata is valid for Apple but the release service requires SemVer.
    var semver: String {
        name.range(of: #"^[0-9]+\.[0-9]+$"#, options: .regularExpression) == nil ? name : name + ".0"
    }
}

enum AppUpdatePlatform: String {
    case ios, ipados
    @MainActor static var current: Self { UIDevice.current.userInterfaceIdiom == .pad ? .ipados : .ios }
}

struct AppUpdateRelease: Decodable, Equatable {
    let version: String
    let buildNumber: Int64
    let releaseNotes: String
    let externalURLString: String?

    enum CodingKeys: String, CodingKey {
        case version
        case buildNumber = "build_number"
        case releaseNotes = "release_notes"
        case externalURLString = "external_url"
    }

    var externalURL: URL? {
        guard let externalURLString,
              let parts = URLComponents(string: externalURLString),
              parts.scheme?.lowercased() == "https",
              let host = parts.host, !host.isEmpty,
              parts.user == nil, parts.password == nil else { return nil }
        return parts.url
    }
}

struct AppUpdateCheck: Decodable, Equatable {
    let currentVersion: String
    let hasUpdate: Bool
    let forceUpdate: Bool
    let latest: AppUpdateRelease?

    enum CodingKeys: String, CodingKey {
        case currentVersion = "current_version"
        case hasUpdate = "has_update"
        case forceUpdate = "force_update"
        case latest
    }
}

extension AppUpdateCheck {
    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        currentVersion = try fields.decode(String.self, forKey: .currentVersion)
        hasUpdate = try fields.decode(Bool.self, forKey: .hasUpdate)
        forceUpdate = try fields.decode(Bool.self, forKey: .forceUpdate)
        // Distinguish an explicitly empty release from a malformed response.
        guard fields.contains(.latest) else {
            throw DecodingError.keyNotFound(CodingKeys.latest, .init(codingPath: decoder.codingPath,
                                                                     debugDescription: "Missing latest release"))
        }
        latest = try fields.decodeIfPresent(AppUpdateRelease.self, forKey: .latest)
    }
}

private final class AppUpdateNoRedirectDelegate: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

/// Independent public transport, deliberately never using the authenticated app HTTPClient.
final class AppUpdateService {
    private let origin: String
    private let installed: AppInstalledVersion
    private let platform: AppUpdatePlatform
    private let session: URLSession

    init(gateway: Gateway, installed: AppInstalledVersion, platform: AppUpdatePlatform,
         protocolClasses: [AnyClass]? = nil) {
        origin = gateway.origin
        self.installed = installed
        self.platform = platform
        let config = URLSessionConfiguration.ephemeral
        config.httpShouldSetCookies = false
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        config.urlCache = nil
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        config.timeoutIntervalForRequest = 15
        if let protocolClasses { config.protocolClasses = protocolClasses }
        session = URLSession(configuration: config, delegate: AppUpdateNoRedirectDelegate(), delegateQueue: nil)
    }

    deinit { session.invalidateAndCancel() }

    private func check(_ platform: AppUpdatePlatform) async throws -> AppUpdateCheck {
        guard var parts = URLComponents(string: origin + "/release/v1/public/apps/skiff/check") else {
            throw URLError(.badURL)
        }
        parts.queryItems = [
            .init(name: "platform", value: platform.rawValue),
            .init(name: "arch", value: "arm64"),
            .init(name: "channel", value: "stable"),
            .init(name: "current_version", value: installed.semver),
            .init(name: "current_build", value: installed.build)
        ]
        guard let url = parts.url else { throw URLError(.badURL) }
        var request = URLRequest(url: url)
        request.httpMethod = "GET"
        request.httpShouldHandleCookies = false
        let (data, response) = try await session.data(for: request)
        guard (response as? HTTPURLResponse)?.statusCode == 200 else { throw URLError(.badServerResponse) }
        let result = try JSONDecoder().decode(AppUpdateCheck.self, from: data)
        guard !result.hasUpdate || result.latest != nil else { throw URLError(.cannotParseResponse) }
        return result
    }

    func check() async throws -> AppUpdateCheck {
        let result = try await check(platform)
        // Prefer any dedicated iPad release, even when the installed version is current.
        // Only fall back when the service explicitly has no iPad release.
        if platform == .ipados && result.latest == nil {
            return try await check(.ios)
        }
        return result
    }
}

@MainActor
final class AppUpdateController: ObservableObject {
    enum Notice: Equatable {
        case available(AppUpdateCheck), current, failed
    }

    let installed: AppInstalledVersion
    private let fetch: () async throws -> AppUpdateCheck
    @Published private(set) var checking = false
    @Published private(set) var notice: Notice?
    @Published private(set) var manual = false
    @Published private(set) var retryFailed = false
    private var started = false

    init(installed: AppInstalledVersion, fetch: @escaping () async throws -> AppUpdateCheck) {
        self.installed = installed
        self.fetch = fetch
    }

    convenience init(gateway: Gateway) {
        let installed = AppInstalledVersion.current
        let service = AppUpdateService(gateway: gateway, installed: installed, platform: .current)
        self.init(installed: installed, fetch: service.check)
    }

    var release: AppUpdateRelease? {
        if case let .available(result) = notice { return result.latest }
        return nil
    }

    var required: Bool {
        if case let .available(result) = notice { return result.forceUpdate }
        return false
    }

    func checkOnLaunch() async {
        guard !started else { return }
        started = true
        await check(manual: false)
    }

    func check(manual: Bool = true, retry: Bool = false) async {
        guard !checking, notice == nil || retry else { return }
        checking = true
        retryFailed = false
        if !retry { self.manual = manual }
        defer { checking = false }
        do {
            let result = try await fetch()
            if result.hasUpdate { notice = .available(result) }
            else { notice = manual ? .current : nil }
        } catch {
            guard !Task.isCancelled else { return }
            // A failed retry must not dismiss an already known mandatory update.
            if required { retryFailed = true }
            else if manual { notice = .failed }
        }
    }

    func dismiss() {
        if !required { notice = nil }
    }
}

struct AppUpdateSettingsRows: View {
    @EnvironmentObject private var p: Preferences
    @ObservedObject var controller: AppUpdateController

    var body: some View {
        SkiffLabeledValueRow(label: p.text("版本", "Version"), value: controller.installed.name)
        SkiffHairlineDivider()
        Button { Task { await controller.check() } } label: {
            SkiffSurfaceRow(title: p.text("检查更新", "Check for updates"), chevron: !controller.checking,
                            trailing: {
                if controller.checking { ProgressView().controlSize(.small).tint(SkiffTheme.muted) }
            })
        }
        .buttonStyle(.plain)
        .disabled(controller.checking)
        .accessibilityIdentifier("check-app-update")
        .modifier(AppUpdatePresenter(controller: controller, manual: true))
    }
}

/// Manual prompts are presented by the settings row itself, including the iPad settings sheet.
/// Automatic prompts are presented by the app root, independently of the authentication screen.
struct AppUpdatePresenter: ViewModifier {
    @ObservedObject var controller: AppUpdateController
    @Environment(\.horizontalSizeClass) private var size
    let manual: Bool

    private var preferredHeight: CGFloat {
        guard let release = controller.release else { return controller.notice == .failed ? 150 : 100 }
        if release.releaseNotes.count > 240 { return 390 }
        return controller.required ? 280 : 250
    }

    @ViewBuilder private var updateSheet: some View {
        if #available(iOS 18.0, *), UIDevice.current.userInterfaceIdiom == .pad, size == .regular {
            AppUpdatePrompt(controller: controller)
                .frame(height: preferredHeight)
                .presentationSizing(.form.fitted(horizontal: false, vertical: true))
        } else {
            AppUpdatePrompt(controller: controller)
                .presentationDetents(controller.release == nil ? [.height(preferredHeight)] : [.height(preferredHeight), .large])
        }
    }

    func body(content: Content) -> some View {
        content.sheet(isPresented: Binding(get: {
            controller.notice != nil && controller.manual == manual
        }, set: { if !$0 { controller.dismiss() } })) {
            updateSheet
                .interactiveDismissDisabled(controller.required)
                .presentationDragIndicator(controller.required ? .hidden : .visible)
        }
    }
}

struct AppUpdatePrompt: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.openURL) private var openURL
    @ObservedObject var controller: AppUpdateController
    @State private var openFailed = false

    private var title: String {
        if controller.required { return p.text("需要更新", "Update required") }
        switch controller.notice {
        case .available: return p.text("发现新版本", "Update available")
        case .current: return p.text("已是最新版本", "You're up to date")
        default: return p.text("检查更新失败", "Update check failed")
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            SkiffSheetHeader(title: title, trailing: {
                if !controller.required {
                    Button(p.text("完成", "Done")) { controller.dismiss() }
                        .font(.system(size: 14, weight: .medium))
                        .foregroundStyle(SkiffTheme.accentText)
                        .accessibilityIdentifier("dismiss-app-update")
                }
            })
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if let release = controller.release {
                        Text("\(release.version) (\(release.buildNumber))")
                            .font(.system(size: 15, weight: .medium, design: .monospaced))
                            .foregroundStyle(SkiffTheme.muted)
                        if controller.required {
                            Text(p.text("请更新后继续使用。", "Update to continue using PaiCo."))
                                .foregroundStyle(SkiffTheme.ink)
                        }
                        if !release.releaseNotes.isEmpty {
                            Text(verbatim: release.releaseNotes)
                                .foregroundStyle(SkiffTheme.ink)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                        if release.externalURL == nil {
                            Text(p.text("暂无可用的更新链接。", "No update link is available."))
                                .foregroundStyle(SkiffTheme.muted)
                        }
                        if controller.retryFailed {
                            Text(p.text("暂时无法检查更新，请稍后重试。", "Couldn't check for updates. Try again later."))
                                .foregroundStyle(SkiffTheme.muted)
                        }
                        if openFailed {
                            Text(p.text("无法打开更新，请重试。", "Couldn't open the update. Try again."))
                                .foregroundStyle(SkiffTheme.muted)
                        }
                    } else if controller.notice == .failed {
                        Text(p.text("暂时无法检查更新，请稍后重试。", "Couldn't check for updates. Try again later."))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                }
                .font(.system(size: 14))
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(20)
            }
            if let release = controller.release {
                Group {
                    if let url = release.externalURL {
                        Button(p.text("前往更新", "Open update")) {
                            openURL(url) { accepted in openFailed = !accepted }
                        }
                        .accessibilityIdentifier("perform-app-update")
                    } else {
                        Button(controller.checking ? p.text("检查中…", "Checking…") : p.text("重试", "Retry")) {
                            Task { await controller.check(retry: true) }
                        }
                        .disabled(controller.checking)
                    }
                }
                .buttonStyle(SkiffPrimaryButtonStyle(fullWidth: true))
                .padding(20)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .accessibilityIdentifier("app-update-dialog")
    }
}
