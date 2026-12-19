import SwiftUI
import UserNotifications
import NetworkBasePush

enum AuthScreenState: String, CaseIterable {
    case loading = "loading"
    case signedIn = "signed-in"
    case signedOut = "signed-out"
    case updateRequired = "update-required"

    var accessibilityIdentifier: String { "skiff-auth-state-" + rawValue }
    var isolatedAccessibilityIdentifier: String { accessibilityIdentifier + "-isolated" }
    func identifier(isIsolated: Bool) -> String {
        isIsolated ? isolatedAccessibilityIdentifier : accessibilityIdentifier
    }

    static func detectAuthState(isPresent: (String) -> Bool) -> Self? {
        let matches = allCases.filter { isPresent($0.accessibilityIdentifier) || isPresent($0.isolatedAccessibilityIdentifier) }
        // Never guess during an in-flight transition or while no screen is ready.
        return matches.count == 1 ? matches.first : nil
    }
}

enum SkiffPushLink: Equatable {
    case home
    case conversation(bot: String, session: String)

    init(_ raw: String?) {
        guard let raw, let url = URLComponents(string: raw), url.scheme == "skiff",
              url.user == nil, url.password == nil, url.port == nil,
              url.query == nil, url.fragment == nil, url.host == "bot" else { self = .home; return }
        let parts = url.percentEncodedPath.split(separator: "/", omittingEmptySubsequences: false)
        guard parts.count == 4, parts[0].isEmpty, parts[2] == "session",
              let bot = parts[1].removingPercentEncoding, let session = parts[3].removingPercentEncoding,
              bot.range(of: "^[A-Za-z0-9_-]+$", options: .regularExpression) != nil,
              session.range(of: "^[A-Za-z0-9_-]+$", options: .regularExpression) != nil else {
            self = .home; return
        }
        self = .conversation(bot: bot, session: session)
    }

    static func payloadURL(_ info: [AnyHashable: Any]) -> String? {
        let nested = info["data"] as? [AnyHashable: Any]
        return [info["deep_link"], info["deepLink"], nested?["deep_link"]]
            .compactMap { $0 as? String }
            .first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }

    func suppress(activeSession: String?) -> Bool {
        if case .conversation(_, let session) = self { return session == activeSession }
        return false
    }
}

final class SkiffNotificationDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    @MainActor weak var state: AppState?
    @MainActor private var pendingLink: String?
    @MainActor private var pendingUpdate = false
    @MainActor private var token: Data?
    @MainActor private var permissionInProgress = false
    @MainActor private var askedForPermission = false

    override init() {
        super.init()
        UNUserNotificationCenter.current().delegate = self
    }

    func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        if let info = launchOptions?[.remoteNotification] as? [AnyHashable: Any] {
            if let link = SkiffPushLink.payloadURL(info) { pendingLink = link }
        }
        return true
    }
    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        token = deviceToken
        state?.registerPushToken(deviceToken)
    }
    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        // Registration failure never prevents login or chatting; allow foreground recovery to retry.
        askedForPermission = false
    }
    @MainActor func attach(_ state: AppState) async {
        self.state = state
        if pendingUpdate && state.signedIn {
            pendingUpdate = false
            state.showsNotificationCenter = true
        }
        if let pendingLink {
            self.pendingLink = nil
            await state.navigatePush(pendingLink)
        } else {
            await state.consumePendingPush()
        }
        guard state.pushEnabled else { askedForPermission = false; return }
        if let token { state.registerPushToken(token) }
        guard !askedForPermission, !permissionInProgress else { return }
        permissionInProgress = true; askedForPermission = true
        defer { permissionInProgress = false }
        let granted = (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .badge, .sound])) ?? false
        if granted, state.pushEnabled { UIApplication.shared.registerForRemoteNotifications() }
    }
    // The notification framework may invoke these on a background queue. Keep
    // both UIKit/SwiftUI state and Apple's completion on the main queue.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                           withCompletionHandler completionHandler: @escaping @Sendable (UNNotificationPresentationOptions) -> Void) {
        if notification.request.identifier == AppUpdate.notificationID && notification.request.trigger == nil {
            completionHandler([.banner, .list])
            return
        }
        let info = notification.request.content.userInfo
        let payload = PushNotificationPayload.parse(userInfo: info)
        let link = SkiffPushLink(SkiffPushLink.payloadURL(info))
        let isRemote = notification.request.trigger is UNPushNotificationTrigger
        DispatchQueue.main.async { [weak self] in
            guard isRemote else { completionHandler([.list, .sound]); return }
            guard let state = self?.state, state.pushEnabled else { completionHandler([]); return }
            if link.suppress(activeSession: state.activeConversation) || payload.isSilent {
                Task { await state.refresh(automatic: true) }
                completionHandler([])
            } else {
                completionHandler([.banner, .list, .sound])
            }
        }
    }
    @MainActor func receiveLink(_ link: String) {
        if let state { Task { await state.navigatePush(link) } }
        else { pendingLink = link }
    }
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                           withCompletionHandler completionHandler: @escaping @Sendable () -> Void) {
        if response.notification.request.identifier == AppUpdate.notificationID,
           response.notification.request.trigger == nil, response.actionIdentifier == UNNotificationDefaultActionIdentifier {
            DispatchQueue.main.async { [weak self] in
                if self?.state?.signedIn == true { self?.state?.showsNotificationCenter = true }
                else { self?.pendingUpdate = true }
                completionHandler()
            }
            return
        }
        completeNotificationClick(userInfo: response.notification.request.content.userInfo,
                                  actionIdentifier: response.actionIdentifier, completionHandler: completionHandler)
    }

    nonisolated func completeNotificationClick(userInfo: [AnyHashable: Any], actionIdentifier: String,
                                                completionHandler: @escaping @Sendable () -> Void) {
        let link = SkiffPushLink.payloadURL(userInfo)
        DispatchQueue.main.async { [weak self] in
            if actionIdentifier == UNNotificationDefaultActionIdentifier, let link { self?.receiveLink(link) }
            completionHandler()
        }
    }
}

@main
struct PaiCoApp: App {
    @UIApplicationDelegateAdaptor(SkiffNotificationDelegate.self) private var notifications
    @StateObject private var preferences: Preferences
    @StateObject private var state: AppState
    @Environment(\.scenePhase) private var phase
    @MainActor static func makeDependencies(storage: SkiffStorage = .current) -> (Preferences, AppState) {
        let preferences = Preferences(defaults: storage.defaults)
        return (preferences, AppState(preferences: preferences, storage: storage))
    }
    init() {
        let (p, appState) = Self.makeDependencies()
        _preferences = StateObject(wrappedValue: p)
        _state = StateObject(wrappedValue: appState)
    }
    var body: some Scene {
        WindowGroup {
            Group {
                switch state.authScreenState {
                case .updateRequired:
                    UpdateGateView()
                case .loading, .signedIn:
                    Group {
                        if state.workspace.cloudSetup?.needsSetup == true {
                            CloudPanel(onboarding: true).id(state.workspace.account?.user_id)
                        } else {
                            Workbench()
                        }
                    }
                        .accessibilityElement(children: .contain)
                        .disabled(state.loading)
                        .accessibilityIdentifier(state.authScreenState.identifier(isIsolated: state.storage.isIsolated))
                case .signedOut:
                    LoginView()
                        .accessibilityElement(children: .contain)
                        .accessibilityIdentifier(AuthScreenState.signedOut.identifier(isIsolated: state.storage.isIsolated))
                }
            }
            .background { BlankTapKeyboardDismissal() }
            .environmentObject(preferences)
            .environmentObject(state)
            .environment(\.locale, preferences.locale)
            .preferredColorScheme(preferences.appearance.scheme)
            .tint(SkiffTheme.accent)
            .task {
                #if DEBUG
                let args = ProcessInfo.processInfo.arguments
                if args.contains("--preview-dark") { preferences.appearance = .dark }
                if args.contains("--preview-light") { preferences.appearance = .light }
                if args.contains("--preview-en") { preferences.language = .en }
                if args.contains("--preview-zh") { preferences.language = .zh }
                #endif
                await state.restore()
                await notifications.attach(state)
                #if DEBUG
                if !state.signedIn && ProcessInfo.processInfo.arguments.contains("--preview") { await state.startPreview() }
                #endif
            }
            .task(id: preferences.betaUpdates) {
                guard !state.storage.isIsolated, !ProcessInfo.processInfo.arguments.contains("--preview") else { return }
                while !Task.isCancelled {
                    await state.checkUpdate()
                    try? await Task.sleep(for: .seconds(4 * 60 * 60))
                }
            }
            .task(id: state.transportAccount?.user_id) {
                // Populate the bell independently on a slow first snapshot.
                guard state.initialAccount != nil, state.workspace.account == nil else { return }
                await state.refreshNotifications()
            }
            .onChange(of: state.transportAccount?.user_id) { _, _ in
                Task { await notifications.attach(state) }
            }
            .onOpenURL { url in
                notifications.receiveLink(url.absoluteString)
            }
            .task(id: phase) {
                if phase == .active {
                    await state.setSceneActive(true)
                    await notifications.attach(state)
                } else {
                    await state.setSceneActive(false, stopTransfers: phase == .background)
                }
            }
            .background { ToastWindowHost(state: state, preferences: preferences) }
            .alert(preferences.text("提示", "Notice"), isPresented: Binding(
                get: { !state.updateRequired && state.error != nil }, set: { if !$0 { state.error = nil } }
            )) {
                Button(preferences.text("知道了", "OK"), role: .cancel) { state.error = nil }
            } message: {
                if let error = state.error { Text(preferences.message(error)) }
            }
        }
    }
}

struct SkiffMark: View {
    @Environment(\.colorScheme) private var colorScheme
    var size: CGFloat = 60

    static func imageName(for colorScheme: ColorScheme) -> String {
        colorScheme == .dark ? "BrandIconDark" : "BrandIconLight"
    }

    var body: some View {
        Image(Self.imageName(for: colorScheme))
            .resizable()
            .interpolation(.high)
            .aspectRatio(contentMode: .fit)
            .frame(width: size, height: size)
            .accessibilityHidden(true)
    }
}

// Attach once to this scene's window. Sheets and popovers in the same
// window are covered without adding a hit-testing overlay to their contents.
private struct BlankTapKeyboardDismissal: UIViewRepresentable {
    func makeUIView(context: Context) -> Host {
        let host = Host()
        host.isUserInteractionEnabled = false
        return host
    }
    func updateUIView(_ uiView: Host, context: Context) {}

    final class Host: UIView, UIGestureRecognizerDelegate {
        private weak var installedWindow: UIWindow?
        private lazy var tap = {
            let recognizer = UITapGestureRecognizer(target: self, action: #selector(dismissKeyboard))
            recognizer.cancelsTouchesInView = false
            recognizer.delaysTouchesBegan = false
            recognizer.delaysTouchesEnded = false
            recognizer.delegate = self
            return recognizer
        }()

        override func didMoveToWindow() {
            super.didMoveToWindow()
            installedWindow?.removeGestureRecognizer(tap)
            installedWindow = window
            window?.addGestureRecognizer(tap)
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
            var view = touch.view
            while let current = view {
                if current is UIControl || current is UITextField || current is UITextView ||
                    current is UISearchBar || current is any UITextInput ||
                    !current.accessibilityTraits.intersection([.button, .link, .adjustable]).isEmpty {
                    return false
                }
                view = current.superview
            }
            return true
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer,
                               shouldRequireFailureOf other: UIGestureRecognizer) -> Bool {
            // A native link/control tap or a double tap for text selection wins.
            other is UITapGestureRecognizer
        }

        func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer,
                               shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }

        @objc private func dismissKeyboard() {
            installedWindow?.endEditing(false)
        }
    }
}

// MARK: - Login (1:1 aligned with PaiCo Web LoginScreen)

struct LoginView: View {
    @Environment(\.horizontalSizeClass) private var sizeClass
    private var wide: Bool { sizeClass == .regular && UIDevice.current.userInterfaceIdiom == .pad }
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var address = ""
    @State private var phone = ""
    @State private var region: PhoneRegion = .china
    @State private var phoneMode = false
    @State private var phoneFocused = false
    @State private var code = ""
    @State private var resendAt = Date.distantPast
    @State private var verifyAt = Date.distantPast
    @State private var invalidPhone = false
    private enum Field { case email, code }
    @FocusState private var focused: Field?
    private var email: String { address.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
    private var emailValid: Bool { !email.isEmpty && email.contains("@") && !email.contains(" ") }
    private var identifier: String? { phoneMode ? region.identifier(for: phone) : (emailValid ? email : nil) }
    private var codeReady: Bool { identifier == state.challengeIdentifier }
    private var compactPhoneForm: Bool {
        UIDevice.current.userInterfaceIdiom == .pad && phoneMode && (phoneFocused || focused == .code)
    }

    init(initialAddress: String = "") {
        if let parsed = PhoneRegion.parts(initialAddress) {
            _phoneMode = State(initialValue: true)
            _region = State(initialValue: parsed.region)
            _phone = State(initialValue: initialAddress)
        } else {
            _address = State(initialValue: initialAddress)
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Spacer()
                Menu {
                    LanguagePicker()
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "globe")
                            .font(.system(size: 13, weight: .medium))
                        Text(p.text("语言", "Language"))
                            .font(.system(size: 13, weight: .medium))
                        Image(systemName: "chevron.down")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                    .foregroundStyle(SkiffTheme.ink)
                    .padding(.horizontal, 11)
                    .frame(minHeight: 44)
                    .background(Color.clear, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .overlay {
                        RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .strokeBorder(SkiffTheme.line, lineWidth: 1)
                    }
                    .contentShape(Rectangle())
                }
                .accessibilityLabel(p.text("语言", "Language"))
                .accessibilityIdentifier("skiff-login-language")
            }
            .padding(.horizontal, 20)
            .padding(.top, 12)
            .padding(.bottom, 4)

            GeometryReader { geometry in
                ScrollView {
                    VStack(spacing: 0) {
                        VStack(alignment: .leading, spacing: 0) {
                            signInBrand

                            VStack(alignment: .leading, spacing: compactPhoneForm ? 12 : 18) {
                                if state.appUpdate != nil { UpdateCard() }
                                signInAddress

                                VStack(alignment: .leading, spacing: 7) {
                                    SkiffFieldLabel(p.text("验证码", "Verification code"))
                                    HStack(spacing: 8) {
                                        SkiffInputFrame(focused: focused == .code, minHeight: 44, fill: SkiffTheme.input) {
                                            TextField(p.text("六位验证码", "Six-digit code"), text: $code,
                                                      prompt: Text(p.text("六位验证码", "Six-digit code")).foregroundStyle(SkiffTheme.weak))
                                                .font(.callout)
                                                .monospacedDigit()
                                                .foregroundStyle(SkiffTheme.ink)
                                                .textFieldStyle(.plain)
                                                .keyboardType(UIDevice.current.userInterfaceIdiom == .pad ? .numbersAndPunctuation : .numberPad)
                                                .textContentType(.oneTimeCode)
                                                .onChange(of: code) { _, value in
                                                    code = String(value.filter { $0.isASCII && $0.isNumber }.prefix(6))
                                                }
                                                .focused($focused, equals: .code)
                                                .submitLabel(.done)
                                                .onSubmit { focused = nil }
                                                .disabled(state.busy || !codeReady)
                                                .accessibilityIdentifier("skiff-login-code")
                                        }

                                        CodeCountdown(deadline: resendAt) { remaining in
                                            Button {
                                                Task { await sendCode() }
                                            } label: {
                                                Text(remaining == 0
                                                     ? p.text("发送验证码", "Send code")
                                                     : p.text("\(remaining) 秒后重发", "Resend in \(remaining)s"))
                                                    .lineLimit(1)
                                            }
                                            .buttonStyle(SkiffSecondaryButtonStyle(compact: false))
                                            .fixedSize(horizontal: true, vertical: false)
                                            .disabled(state.busy || remaining > 0 || (phoneMode ? phone.isEmpty : !emailValid))
                                            .accessibilityIdentifier("skiff-login-send-code")
                                        }
                                    }
                                }

                                if codeReady && state.error == nil {
                                    Text(phoneMode
                                         ? p.text("若该手机号已开通账号，请查收短信验证码。", "If this number has an active account, check your text messages for a code.")
                                         : p.text("若该邮箱已开通账号，验证码将发送至邮箱，请查收。",
                                                  "If this email has an active account, a verification code has been sent."))
                                        .font(.system(size: 13))
                                        .foregroundStyle(SkiffTheme.success)
                                        .fixedSize(horizontal: false, vertical: true)
                                }

                                CodeCountdown(deadline: verifyAt) { remaining in
                                    SkiffPrimaryButton(
                                        title: remaining > 0 ? p.text("\(remaining) 秒后重试", "Retry in \(remaining)s") : p.text("登录", "Sign in"),
                                        busy: state.busy,
                                        fullWidth: true
                                    ) {
                                        Task { await signIn() }
                                    }
                                    .disabled(state.busy || !codeReady || code.count != 6 || remaining > 0)
                                    .accessibilityIdentifier("skiff-login-submit")
                                }
                                .padding(.top, 2)
                            }
                        }
                        .padding(compactPhoneForm ? 16 : (wide ? 32 : 8))
                        .frame(maxWidth: wide ? 428 : 396)
                        .background {
                            if wide {
                                RoundedRectangle(cornerRadius: 20, style: .continuous)
                                    .fill(SkiffTheme.canvas)
                                    .shadow(color: .black.opacity(0.06), radius: 18, y: 6)
                                    .overlay { RoundedRectangle(cornerRadius: 20, style: .continuous).strokeBorder(SkiffTheme.line) }
                            }
                        }
                        .padding(.horizontal, 16)
                        .padding(.vertical, compactPhoneForm ? 12 : 20)
                    }
                    .frame(maxWidth: .infinity)
                    .frame(minHeight: compactPhoneForm ? 0 : max(0, geometry.size.height - 24))
                }
                .scrollDismissesKeyboard(.interactively)
                .scrollIndicators(.hidden)
            }
        }
        .background((wide ? SkiffTheme.sidebar : SkiffTheme.canvas).ignoresSafeArea())
        .foregroundStyle(SkiffTheme.ink)
        .onChange(of: identifier) { _, _ in code = ""; invalidPhone = false }
        .onChange(of: phone) { _, _ in invalidPhone = false }
    }

    private var signInBrand: some View {
        let layout = compactPhoneForm ? AnyLayout(HStackLayout(spacing: 8)) : AnyLayout(VStackLayout(spacing: 12))
        return layout {
            SkiffMark(size: compactPhoneForm ? 24 : 58)
            Text(p.text("派派协作", "PaiCo"))
                .font(.system(size: compactPhoneForm ? 18 : 25, weight: .semibold))
                .tracking(-0.5)
                .foregroundStyle(SkiffTheme.ink)
        }
        .frame(maxWidth: .infinity)
        .padding(.bottom, compactPhoneForm ? 4 : 20)
    }

    private var signInAddress: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                SkiffFieldLabel(phoneMode ? p.text("手机号", "Phone number") : p.text("邮箱", "Email"))
                Spacer(minLength: 8)
                Button {
                    focused = nil
                    phoneFocused = false
                    phoneMode.toggle()
                    code = ""
                    invalidPhone = false
                } label: {
                    Text(phoneMode ? p.text("邮箱登录", "Use email") : p.text("手机号登录", "Use phone number"))
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(SkiffTheme.accentText)
                        .frame(minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityIdentifier("skiff-login-method")
                .disabled(state.busy)
            }
            if phoneMode {
                PhoneNumberField(region: $region, number: $phone, placeholder: p.text("手机号", "Phone number"),
                                 identifier: "skiff-login-phone", focusChanged: { phoneFocused = $0 })
                    .disabled(state.busy)
                if invalidPhone {
                    Text(p.text("请输入有效的手机号。", "Enter a valid phone number."))
                        .font(.system(size: 13))
                        .foregroundStyle(SkiffTheme.danger)
                        .accessibilityIdentifier("skiff-login-invalid-phone")
                }
            } else {
                SkiffInputFrame(focused: focused == .email) {
                    TextField("you@example.com", text: $address,
                              prompt: Text("you@example.com").foregroundStyle(SkiffTheme.weak))
                        .font(.callout)
                        .foregroundStyle(SkiffTheme.ink)
                        .textFieldStyle(.plain)
                        .textContentType(.emailAddress)
                        .keyboardType(.emailAddress)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .focused($focused, equals: .email)
                        .disabled(state.busy)
                        .accessibilityIdentifier("skiff-login-email")
                }
            }
        }
    }

    private func sendCode() async {
        guard !state.busy, resendAt <= .now else { return }
        guard let identifier else {
            invalidPhone = phoneMode
            return
        }
        code = ""
        await state.sendCode(identifier)
        if state.challengeIdentifier == identifier {
            resendAt = .now.addingTimeInterval(60)
            focused = .code
        }
        if let seconds = state.loginRetryAfter {
            resendAt = max(resendAt, .now.addingTimeInterval(TimeInterval(seconds)))
        }
    }

    private func signIn() async {
        guard let identifier, codeReady, code.count == 6, !state.busy, verifyAt <= .now else { return }
        focused = nil
        await state.login(identifier: identifier, code: code)
        if let seconds = state.loginRetryAfter {
            verifyAt = .now.addingTimeInterval(TimeInterval(seconds))
        }
    }
}

struct LanguagePicker: View {
    @EnvironmentObject private var p: Preferences
    var selection: Binding<Language>? = nil
    var body: some View {
        Picker(p.text("语言", "Language"), selection: selection ?? $p.language) {
            Text(p.text("跟随系统", "System")).tag(Language.system)
            Text("简体中文").tag(Language.zh)
            Text("English").tag(Language.en)
        }
    }
}

struct AppearancePicker: View {
    @EnvironmentObject private var p: Preferences
    var body: some View {
        Picker(p.text("外观", "Appearance"), selection: $p.appearance) {
            Text(p.text("跟随系统", "System")).tag(Appearance.system)
            Text(p.text("浅色", "Light")).tag(Appearance.light)
            Text(p.text("深色", "Dark")).tag(Appearance.dark)
        }
    }
}

// Lucide 0.468.0 (apps/web/package-lock.json), 24×24 vector templates.
enum NavigationIcon: String, CaseIterable {
    case chats = "NavChats"
    case tasks = "NavTasks"
    case projects = "NavProjects"
    case skills = "NavSkills"
    case devices = "NavDevices"
    case search = "NavSearch"
    case schedules = "NavSchedules"
    case me = "NavMe"
    case notifications = "NavNotifications"
    case settings = "NavSettings"

    func image(size: CGFloat = 20) -> some View {
        Image(rawValue)
            .renderingMode(.template)
            .resizable()
            .scaledToFit()
            .frame(width: size, height: size)
    }
}

enum Area: String, CaseIterable, Identifiable {
    case bots, tasks, projects, skills, nodes, search, schedules, me
    static let phoneTabs: [Self] = [.bots, .tasks, .nodes, .search, .me]
    static let tabletAreas: [Self] = [.bots, .tasks, .projects, .skills, .nodes]
    var id: String { rawValue }
    var icon: NavigationIcon {
        switch self {
        case .bots: .chats
        case .tasks: .tasks
        case .projects: .projects
        case .skills: .skills
        case .nodes: .devices
        case .search: .search
        case .schedules: .schedules
        case .me: .me
        }
    }
    // Empty-state illustrations still use the system symbol style.
    var emptyStateSymbol: String {
        switch self {
        case .bots: "bubble.left.and.bubble.right"
        case .tasks: "checkmark.circle"
        case .projects: "folder"
        case .skills: "sparkles.rectangle.stack"
        case .nodes: "desktopcomputer"
        case .search: "magnifyingglass"
        case .schedules: "clock"
        case .me: "person.crop.circle"
        }
    }
    @MainActor func label(_ p: Preferences) -> String {
        switch self {
        case .bots: p.text("对话", "Chats")
        case .tasks: p.text("任务", "Tasks")
        case .projects: p.text("项目", "Projects")
        case .skills: p.text("技能", "Skills")
        case .nodes: p.text("设备", "Devices")
        case .search: p.text("搜索", "Search")
        case .schedules: p.text("定时任务", "Schedules")
        case .me: p.text("我的", "Me")
        }
    }
}

// MARK: - Unified Workbench Shell (iPad Web-Aligned 3-Pane / iPhone Minimal Shell)

// A floating iPad window draws the system controls over the first custom
// toolbar. Observe the actual scene so keyboard resizing does not move it.
@available(iOS 26, *)
private struct FloatingWindowProbe: UIViewRepresentable {
    @Binding var floating: Bool

    func makeUIView(context: Context) -> Probe {
        let view = Probe()
        view.isUserInteractionEnabled = false
        view.onChange = { floating = $0 }
        return view
    }

    func updateUIView(_ uiView: Probe, context: Context) {}

    final class Probe: UIView {
        var onChange: ((Bool) -> Void)?
        private var lastValue: Bool?
        override func layoutSubviews() {
            super.layoutSubviews()
            guard let scene = window?.windowScene else { return }
            let size = scene.effectiveGeometry.coordinateSpace.bounds.size
            let full = scene.screen.bounds.size
            let value = size.width < full.width - 1 || size.height < full.height - 1
            guard value != lastValue else { return }
            lastValue = value
            DispatchQueue.main.async { [weak self] in self?.onChange?(value) }
        }
    }
}

struct Workbench: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.horizontalSizeClass) private var size
    @Environment(\.scenePhase) private var deviceScenePhase
    @State private var area: Area
    init(initialArea: Area = .bots, initialTabs: SessionTabs = SessionTabs(), initialMemberInspector: Bool = false) {
        _area = State(initialValue: initialArea)
        _tabs = State(initialValue: initialTabs)
        _memberInspector = State(initialValue: initialMemberInspector)
    }
    @State private var botPath: [Destination] = []
    @State private var pendingPhoneRoute: Destination?
    @State private var taskPath: [Destination] = []
    @State private var projectPath: [Destination] = []
    @State private var nodePath: [Destination] = []
    @State private var profilePath = NavigationPath()
    @State private var skillSelection: String?
    @State private var tabs = SessionTabs()
    @State private var memberInspector = false
    @State private var sidebarOpen = true
    @State private var visibleRunningSession: String?
    @State private var showsSidebarSearch = false
    @State private var sidebarFilter = ""
    @State private var tabletNewRecord: NewRecord?
    @State private var pendingSearchTarget: SearchTarget?
    private var currentBotID: String? {
        let ids = state.workspace.bots.map(\.id)
        return tabs.lastBotID.flatMap { ids.contains($0) ? $0 : nil } ?? state.workspace.orderedMembers.first?.id
    }
    private var defaultTabs: [SessionTab] {
        guard let id = currentBotID else { return [] }
        return visibleTabs(for: id)
    }
    private func visibleTabs(for id: String) -> [SessionTab] {
        var visible = state.sidebarConversations(for: id).map { SessionTab(botID: id, sessionID: $0.id) }
        if let draft = state.pendingNewChat(id), !visible.contains(where: { $0.sessionID == draft }) {
            visible.append(SessionTab(botID: id, sessionID: draft))
        }
        return visible
    }
    private var validTabs: Set<SessionTab> {
        let members = Set(state.workspace.bots.map(\.id))
        return Set(state.conversations.filter { members.contains($0.botID) }.map {
            SessionTab(botID: $0.botID, sessionID: $0.id)
        }).union(state.newChatDrafts.values.filter { members.contains($0.botID) }.map {
            SessionTab(botID: $0.botID, sessionID: $0.draftSessionId)
        })
    }
    // Use the window's actual width in Stage Manager, including when it changes
    // without a size-class transition. Reserve room for the composer and drawer.
    @State private var floatingWindow = false
    @State private var windowWidth: CGFloat = 0
    private var isTablet: Bool {
        UIDevice.current.userInterfaceIdiom == .pad && SessionTabs.showsTabBar(size: size)
            && (windowWidth == 0 || windowWidth >= 700)
    }
    private var sidebarWidth: CGFloat {
        min(304, max(232, (windowWidth * 0.27 + 40).rounded()))
    }
    private var activePhoneTab: Area { Area.phoneTabs.contains(area) ? area : .me }
    private var showsPhoneTabBar: Bool {
        switch activePhoneTab {
        case .bots: botPath.isEmpty
        case .tasks: taskPath.isEmpty
        case .nodes: nodePath.isEmpty
        case .search: true
        case .me: profilePath.isEmpty
        default: false
        }
    }

    var body: some View {
        Group {
            if isTablet {
                tabletShell
            } else {
                phoneShell
            }
        }
        .padding(.top, floatingWindow ? 44 : 0)
        .background {
            if #available(iOS 26, *), UIDevice.current.userInterfaceIdiom == .pad {
                FloatingWindowProbe(floating: $floatingWindow)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .foregroundStyle(SkiffTheme.ink)
        .task(id: area == .nodes && deviceScenePhase == .active && !state.preview) {
            guard area == .nodes, deviceScenePhase == .active, !state.preview else { return }
            await DeviceRefresh.run {
                state.requestSync(workspace: true, transfers: false, refreshNodes: true)
            }
        }
        .onChange(of: state.workspace.physicalNodes.map(\.id)) { _, ids in
            nodePath.removeAll { !ids.contains($0.id) }
        }
        .onChange(of: defaultTabs, initial: true) { _, visible in
            guard let botID = currentBotID else { return }
            // Stopping a reply or resolving a card can drop the current chat
            // from the shortlist. Keep it open until the reader switches away.
            let retained = tabs.active.flatMap { tab -> SessionTab? in
                if state.newChatDraft(for: tab.sessionID) != nil { return tab }
                guard let chat = state.conversations.first(where: { $0.id == tab.sessionID }),
                      chat.closed_at == nil, chat.deleting_at == nil, state.collapsedConversations[tab.sessionID] == nil,
                      state.activeConversation == tab.sessionID ||
                      chat.messages.contains(where: { ($0.workerDecision != nil || $0.question_card?.kind == "item-decision") && $0.settledCardStatus != nil })
                else { return nil }
                return tab
            }
            tabs.select(botID: botID, visible: visible, activeDraft: retained)
        }
        .onChange(of: validTabs) { _, valid in
            tabs.retain(valid)
        }
        .onChange(of: state.workspace.bots.map(\.id)) { _, ids in
            botPath.removeAll { !ids.contains($0.id) }
            if let deleting = state.memberDeletionRequest, !ids.contains(deleting.id) { memberInspector = false }
        }
        .sheet(isPresented: $state.showsGlobalSearch, onDismiss: openSearchTarget) {
            GlobalSearchSheet { target in pendingSearchTarget = target }
        }
        .sheet(isPresented: $state.showsNotificationCenter) { NotificationCenterSheet() }
        .modifier(MemberDeletionPrompt())
        .sheet(item: $tabletNewRecord) { type in
            switch type {
            case .member: MemberCreateView { tabletNewRecord = nil }
            case .project: ProjectBootstrapEditor(onSaved: { tabletNewRecord = nil })
            case .group: GroupBootstrapEditor(onSaved: { tabletNewRecord = nil })
            case .skill: AddSkillSheet(onClose: { tabletNewRecord = nil })
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width in
            if width > 0 { windowWidth = width }
        }
        .onChange(of: isTablet) { _, expanded in
            if expanded {
                if area == .me || area == .search { area = .bots }
                if let destination = botPath.last {
                    let selected = state.chatConversation(state.activeConversation)
                    openTab(destination.id, selected?.botID == destination.id ? selected?.id : destination.conversation)
                }
            } else {
                botPath = tabs.active.map { [$0.destination] } ?? []
            }
        }
        .alert(p.text("删除会话？", "Delete conversation?"), isPresented: Binding(
            get: { state.conversationToDelete != nil }, set: { if !$0 { state.conversationToDelete = nil } }
        ), presenting: state.conversationToDelete) { c in
            Button(p.text("确认删除", "Delete"), role: .destructive) { Task { await state.deleteConversation(c) } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { c in
            Text(state.deleteConfirmationMessage(c))
        }
        .onChange(of: state.navigationRequest, initial: true) { _, request in
            guard let original = request, let request = original.resolvingDraft(in: state) else { return }
            let needsNewStack = area != .bots || (!botPath.isEmpty && botPath != [request])
            pendingSearchTarget = nil
            state.showsNotificationCenter = false
            state.showsGlobalSearch = false
            memberInspector = false
            tabletNewRecord = nil
            area = .bots
            profilePath = NavigationPath()
            pendingPhoneRoute = nil
            if request.id.isEmpty { botPath = []; tabs = SessionTabs() }
            else if isTablet { openTab(request.id, request.conversation) }
            else if needsNewStack {
                botPath = []
                pendingPhoneRoute = request
            } else { botPath = [request] }
            Task { @MainActor in if state.navigationRequest == original { state.navigationRequest = nil } }
        }
        .task(id: pendingPhoneRoute) {
            guard let route = pendingPhoneRoute else { return }
            // Commit the pop/tab change before pushing on the newly mounted stack.
            do { try await Task.sleep(for: .milliseconds(50)) } catch { return }
            guard !Task.isCancelled, area == .bots, !isTablet, pendingPhoneRoute == route else { return }
            botPath = [route]
            pendingPhoneRoute = nil
        }
        .alert(p.text("删除技能？", "Delete skill?"), isPresented: Binding(
            get: { state.deleteRequest != nil }, set: { presented in
                guard !presented, let request = state.deleteRequest else { return }
                Task { @MainActor in
                    if state.deleteRequest?.id == request.id,
                       state.deleteRequest?.requiresServerConfirm == request.requiresServerConfirm {
                        state.deleteRequest = nil
                    }
                }
            }
        ), presenting: state.deleteRequest) { request in
            Button(p.text("确认删除", "Delete"), role: .destructive) { Task { await state.confirmSkillDeletion(request) } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { request in
            Text(request.references.isEmpty ? p.text("删除此技能？", "Delete this skill?")
                : p.text("以下派派将不再使用此技能：", "These Pais will no longer use this skill:") + "\n" + request.references.map(\.name).joined(separator: ", "))
        }
    }

    // MARK: - iPad Web-Aligned Shell

    private var tabletShell: some View {
        HStack(spacing: 0) {
            TabletIconRail(area: $area)
            SkiffHairlineDivider(vertical: true)
            Group {
                switch area {
                case .bots:
                    NavigationStack { tabletBotsArea.toolbar(.hidden, for: .navigationBar) }
                case .tasks:
                    NavigationStack(path: $taskPath) {
                        AllProjectTasksView()
                            .navigationDestination(for: Destination.self) { dest in
                                WorkspaceDetail(area: .projects, id: dest.id, showsBackButton: true)
                            }
                    }
                    .id(area)
                case .projects:
                    NavigationStack(path: $projectPath) {
                        WorkspaceList(area: .projects, botPath: $projectPath, tabletRoot: true)
                    }
                    .id(area)
                case .nodes:
                    tabletNodesArea
                case .skills:
                    tabletSkillsArea
                case .schedules:
                    NavigationStack {
                        SchedulesView(showsBackButton: false)
                    }
                    .id(area)
                case .search:
                    NavigationStack { tabletBotsArea.toolbar(.hidden, for: .navigationBar) }
                case .me:
                    NavigationStack {
                        ProfileView(secondaryNavigation: true)
                    }
                    .id(area)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
    }

    private var tabletBotsArea: some View {
        let activeBot = state.workspace.bots.first { $0.id == (tabs.active?.botID ?? tabs.lastBotID) }
            ?? state.workspace.orderedMembers.first
        return VStack(spacing: 0) {
            // Single-row unified top bar matching PaiCo Web WorkspaceTitleBar
            HStack(spacing: 0) {
                if sidebarOpen {
                    HStack(spacing: 4) {
                        Text(p.text("对话", "Chats"))
                            .font(.headline)
                            .foregroundStyle(SkiffTheme.ink)
                            .lineLimit(1)
                            .accessibilityIdentifier("skiff-workspace-title")
                        Spacer(minLength: 4)
                        SkiffIconButton(symbol: "line.3.horizontal.decrease",
                                        label: p.text("筛选派派", "Filter Pais"),
                                        active: showsSidebarSearch,
                                        size: 15) {
                            withAnimation(.easeInOut(duration: 0.16)) {
                                showsSidebarSearch.toggle()
                                if !showsSidebarSearch { sidebarFilter = "" }
                            }
                        }
                        SkiffIconButton(symbol: "sidebar.left",
                                        label: p.text("收起左侧栏", "Collapse sidebar"),
                                        size: 15) {
                            withAnimation(.easeInOut(duration: 0.18)) { sidebarOpen = false }
                        }
                        .accessibilityIdentifier("skiff-toggle-sidebar")
                        SkiffIconButton(symbol: "plus",
                                        label: p.text("新建派派", "New Pai"),
                                        size: 16) {
                            tabletNewRecord = .member
                        }
                        .disabled(state.busy)
                        .accessibilityIdentifier("skiff-add-member")
                    }
                    .padding(.leading, 14)
                    .padding(.trailing, 8)
                    .frame(width: sidebarWidth, height: 48)
                    .background(SkiffTheme.sidebar)
                    SkiffHairlineDivider(vertical: true)
                }

                HStack(spacing: 6) {
                    if !sidebarOpen {
                        SkiffIconButton(symbol: "sidebar.left",
                                        label: p.text("展开左侧栏", "Expand sidebar"),
                                        size: 15) {
                            withAnimation(.easeInOut(duration: 0.18)) { sidebarOpen = true }
                        }
                        .accessibilityIdentifier("skiff-toggle-sidebar")
                    }

                    if !tabs.entries.isEmpty {
                        SessionTabBar(tabs: $tabs, inspectorOpen: memberInspector, visibleRunningSession: sidebarOpen ? visibleRunningSession : nil)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    } else if let bot = activeBot {
                        Text(bot.displayName(chinese: p.chinese))
                            .font(.system(size: 13, weight: .medium))
                            .foregroundStyle(SkiffTheme.muted)
                            .lineLimit(1)
                            .padding(.leading, 6)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    } else {
                        Spacer(minLength: 0)
                    }

                    HStack(spacing: 2) {
                        SkiffIconButton(symbol: "plus",
                                        label: p.text("新建会话", "New conversation"),
                                        size: 16) {
                            if let bot = activeBot { createTabletSession(for: bot.id) }
                        }
                        .disabled(activeBot == nil || state.busy)
                        .accessibilityIdentifier("skiff-chat-new-conversation")

                        SkiffIconButton(symbol: "sidebar.right",
                                        label: p.text("派派详情", "Pai Details"),
                                        active: memberInspector,
                                        size: 15) {
                            withAnimation(.easeInOut(duration: 0.2)) { memberInspector.toggle() }
                        }
                        .accessibilityValue(memberInspector ? p.text("已展开", "Expanded") : p.text("已收起", "Collapsed"))
                        .accessibilityIdentifier("skiff-chat-member-details")
                        .disabled(activeBot == nil)
                    }
                }
                .padding(.horizontal, 10)
                .frame(maxWidth: .infinity)
                .frame(height: 48)
                .background(SkiffTheme.canvas)
            }
            .frame(height: 48)
            SkiffHairlineDivider()

            HStack(spacing: 0) {
                if sidebarOpen {
                    VStack(spacing: 0) {
                        if showsSidebarSearch {
                            SkiffSearchField(placeholder: p.text("筛选派派", "Filter Pais"),
                                             text: $sidebarFilter,
                                             clearLabel: p.text("清除搜索", "Clear search"),
                                             fill: SkiffTheme.input)
                                .padding(.horizontal, 10)
                                .padding(.top, 8)
                                .padding(.bottom, 4)
                        }
                        WorkspaceList(area: .bots,
                                      selected: activeBot?.id,
                                      selectedSession: tabs.active?.sessionID,
                                      select: openTab,
                                      embeddedSidebar: true,
                                      externalSearch: $sidebarFilter)
                            .onPreferenceChange(VisibleRunningSession.self) { visibleRunningSession = $0 }
                    }
                    .frame(width: sidebarWidth)
                    .background(SkiffTheme.sidebar)
                    SkiffHairlineDivider(vertical: true)
                }

                TabletChatWorkspace(tabs: $tabs, memberInspector: $memberInspector)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private var tabletNodesArea: some View {
        let selected = nodePath.last.flatMap { destination in
            state.workspace.physicalNodes.first { $0.id == destination.id }
        } ?? state.workspace.nodesByName(p).first
        return HStack(spacing: 0) {
            VStack(spacing: 0) {
                TabletSidebarHeader(leading: {
                    Text(Area.nodes.label(p))
                        .font(.headline)
                        .foregroundStyle(SkiffTheme.ink)
                }, trailing: {
                    EmptyView()
                })
                WorkspaceList(area: .nodes,
                              selected: selected?.id,
                              select: { id, _ in nodePath = [Destination(id: id, conversation: nil)] },
                              embeddedSidebar: true)
            }
            .frame(width: sidebarWidth)
            .background(SkiffTheme.sidebar)

            SkiffHairlineDivider(vertical: true)

            NavigationStack {
                Group {
                    if let selected {
                        NodeDetail(node: selected, showsBackButton: false)
                    } else {
                        PhysicalDevicesEmptyState()
                            .background(SkiffTheme.canvas)
                    }
                }
            }
            .id(selected?.id)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private var tabletSkillsArea: some View {
        HStack(spacing: 0) {
            VStack(spacing: 0) {
                TabletSidebarHeader(leading: {
                    Text(Area.skills.label(p))
                        .font(.headline)
                        .foregroundStyle(SkiffTheme.ink)
                }, trailing: {
                    SkiffIconButton(symbol: "plus", label: p.text("添加技能", "Add skill"), size: 16) {
                        tabletNewRecord = .skill
                    }
                    .disabled(state.busy)
                    .accessibilityIdentifier("skiff-add-skill")
                })
                WorkspaceList(area: .skills,
                              selected: skillSelection,
                              select: { id, _ in skillSelection = id },
                              embeddedSidebar: true)
            }
            .frame(width: sidebarWidth)
            .background(SkiffTheme.sidebar)

            SkiffHairlineDivider(vertical: true)

            NavigationStack {
                Group {
                    if let id = skillSelection, state.workspace.skills.contains(where: { $0.id == id }) {
                        WorkspaceDetail(area: .skills, id: id, showsBackButton: false).id(id)
                    } else {
                        VStack(spacing: 0) {
                            RecommendedSkillsHome(embeddedHeaderHidden: true)
                        }
                        .navigationTitle(p.text("平台推荐技能", "Recommended skills"))
                        .navigationBarTitleDisplayMode(.inline)
                        .background(SkiffTheme.canvas)
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private func createTabletSession(for botID: String) {
        if let id = state.newChat(botID, focus: true) { openTab(botID, id) }
    }

    // MARK: - iPhone Minimal Shell

    private var phoneShell: some View {
        VStack(spacing: 0) {
            Group {
                switch activePhoneTab {
                case .bots:
                    NavigationStack(path: $botPath) {
                        WorkspaceList(area: .bots, botPath: $botPath)
                    }
                case .tasks:
                    NavigationStack(path: $taskPath) {
                        AllProjectTasksView()
                            .navigationDestination(for: Destination.self) { dest in
                                WorkspaceDetail(area: .projects, id: dest.id, showsBackButton: true)
                            }
                    }
                    .id(area)
                case .nodes:
                    NavigationStack(path: $nodePath) {
                        WorkspaceList(area: .nodes, botPath: $nodePath)
                    }
                case .search:
                    GlobalSearchTabView { target in
                        openSearchTarget(target)
                    }
                case .me:
                    NavigationStack(path: $profilePath) {
                        ProfileView(secondaryNavigation: true)
                    }
                default:
                    NavigationStack(path: $botPath) {
                        WorkspaceList(area: .bots, botPath: $botPath)
                    }
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)

            if showsPhoneTabBar {
                PhoneTabBar(selection: Binding(
                    get: { activePhoneTab },
                    set: { area = $0 }
                ))
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .background {
            Button {
                if showsPhoneTabBar { area = .search }
                else { state.showsGlobalSearch.toggle() }
            } label: { EmptyView() }
            .keyboardShortcut("k", modifiers: .command)
            .accessibilityHidden(true)
        }
    }

    private func openSearchTarget() {
        guard let target = pendingSearchTarget else { return }
        pendingSearchTarget = nil
        openSearchTarget(target)
    }

    private func openSearchTarget(_ target: SearchTarget) {
        switch target {
        case .conversation(let botID, let sessionID, let messageID):
            area = .bots
            profilePath = NavigationPath()
            state.searchMessageJump = messageID.map { .init(sessionID: sessionID, messageID: $0) }
            if isTablet { openTab(botID, sessionID) }
            else { botPath = [Destination(id: botID, conversation: sessionID)] }
        case .project(let kind, let id):
            state.searchMessageJump = nil
            state.projectTaskJump = nil
            openProject(kind == .group ? "group:" + id : id)
        case .projectTask(let id, let code):
            state.searchMessageJump = nil
            state.projectTaskJump = ProjectTaskJump(projectID: id, reference: code)
            openProject(id)
        }
    }
    private func openProject(_ id: String) {
        if isTablet {
            area = .projects
            projectPath = [Destination(id: id, conversation: nil)]
        } else {
            area = .me
            profilePath = NavigationPath([ProfileRoute.projects, .project(id)])
        }
    }

    private func openTab(_ botID: String, _ sessionID: String?) {
        if tabs.lastBotID != botID {
            tabs.select(botID: botID, visible: visibleTabs(for: botID))
        }
        guard let sessionID = sessionID ?? state.initialChat(for: botID) else { return }
        let tab = SessionTab(botID: botID, sessionID: sessionID)
        guard validTabs.contains(tab) else { return }
        state.revealConversation(sessionID)
        tabs.open(tab, temporary: state.newChatDraft(for: sessionID) != nil)
    }
}

// MARK: - iPad Left Icon Rail (Web-Aligned 52pt)

private struct TabletIconRail: View {
    @EnvironmentObject private var p: Preferences
    @Binding var area: Area

    var body: some View {
        // A docked keyboard can leave less space than the icon stack needs.
        GeometryReader { proxy in
            ScrollView {
                column.frame(maxWidth: .infinity, minHeight: proxy.size.height)
            }
            .scrollBounceBehavior(.basedOnSize)
            .scrollIndicators(.hidden)
        }
        .frame(width: 60)
        .background(SkiffTheme.sidebar.ignoresSafeArea(edges: [.top, .bottom, .leading]))
    }

    private var column: some View {
        VStack(spacing: 4) {
            Button { area = .bots } label: {
                SkiffMark(size: 28)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(p.text("派派协作", "PaiCo"))
            .padding(.top, 8)

            Rectangle()
                .fill(SkiffTheme.line)
                .frame(width: 24, height: 1)
                .padding(.vertical, 4)

            GlobalSearchButton(railStyle: true)

            ForEach(Area.tabletAreas) { entry in
                let active = area == entry
                Button { area = entry } label: {
                    entry.icon.image()
                        .foregroundStyle(active ? SkiffTheme.railActiveFg : SkiffTheme.muted)
                        .frame(width: 38, height: 38)
                        .background(active ? SkiffTheme.railActiveBg : Color.clear,
                                    in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        .frame(width: 44, height: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(entry.label(p))
                .accessibilityAddTraits(active ? .isSelected : [])
                .accessibilityIdentifier("skiff-rail-" + entry.rawValue)
            }

            Spacer(minLength: 8)

            NotificationBell(railStyle: true)
            TabletUserMenu()
                .padding(.bottom, 10)
        }
    }
}

// MARK: - iPhone Minimal Bottom Tab Bar

private struct PhoneTabBar: View {
    @EnvironmentObject private var p: Preferences
    @Binding var selection: Area

    var body: some View {
        VStack(spacing: 0) {
            SkiffHairlineDivider()
            HStack(spacing: 0) {
                ForEach(Area.phoneTabs) { tab in
                    let active = selection == tab
                    Button {
                        selection = tab
                    } label: {
                        VStack(spacing: 3) {
                            tab.icon.image()
                                .frame(height: 22)
                            Text(tab.label(p))
                                .font(.caption2.weight(active ? .semibold : .medium))
                                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                                .lineLimit(1)
                                .minimumScaleFactor(0.85)
                        }
                        .foregroundStyle(active ? SkiffTheme.accentText : SkiffTheme.muted)
                        .frame(maxWidth: .infinity)
                        .frame(height: 50)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(tab.label(p))
                    .accessibilityAddTraits(active ? .isSelected : [])
                    .accessibilityIdentifier("skiff-phone-tab-" + tab.rawValue)
                }
            }
            .padding(.horizontal, 4)
            .padding(.top, 2)
        }
        .background(SkiffTheme.sidebar.ignoresSafeArea(edges: .bottom))
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("skiff-phone-tab-bar")
    }
}

// MARK: - iPad Chat Workspace + Floating Member Drawer

struct TabletChatWorkspace: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Binding var tabs: SessionTabs
    @Binding var memberInspector: Bool
    private var activeBot: Bot? {
        state.workspace.bots.first { $0.id == (tabs.active?.botID ?? tabs.lastBotID) }
            ?? state.workspace.orderedMembers.first
    }

    var body: some View {
        GeometryReader { geometry in
            ZStack(alignment: .trailing) {
                Group {
                    if state.isHydratingWorkspace {
                        SkiffTheme.canvas
                    } else if let active = tabs.active, let bot = activeBot {
                        // Keep task details inside the active conversation pane.
                        NavigationStack {
                            BotChat(bot: bot, requestedSession: active.sessionID, showsConversationToolbar: false)
                        }
                        .id(active)
                    } else {
                        ChatEmptyGuide(bot: activeBot, canCreate: activeBot != nil && !state.busy) {
                            if let bot = activeBot { create(for: bot.id) }
                        }
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(SkiffTheme.canvas)

                if memberInspector, let bot = activeBot {
                    SkiffTheme.scrim
                        .ignoresSafeArea()
                        .onTapGesture {
                            withAnimation(.easeInOut(duration: 0.2)) { memberInspector = false }
                        }
                        .transition(.opacity)

                    VStack(spacing: 0) {
                        HStack(spacing: 8) {
                            Text(bot.displayName(chinese: p.chinese))
                                .font(.system(size: 14, weight: .semibold))
                                .foregroundStyle(SkiffTheme.ink)
                                .lineLimit(1)
                            Spacer(minLength: 8)
                            SkiffIconButton(symbol: "xmark", label: p.text("关闭", "Close"), size: 13) {
                                withAnimation(.easeInOut(duration: 0.2)) { memberInspector = false }
                            }
                        }
                        .padding(.horizontal, 14)
                        .frame(height: 44)
                        SkiffHairlineDivider()
                        BotPanel(bot: bot, selectedSession: tabs.active?.sessionID, choose: { id in
                            state.revealConversation(id)
                            tabs.open(SessionTab(botID: bot.id, sessionID: id))
                        })
                        .id(bot.id)
                    }
                    .frame(width: min(336, max(280, geometry.size.width * 0.40)))
                    .frame(maxHeight: .infinity)
                    .background(SkiffTheme.floatingBg)
                    .overlay(alignment: .leading) { SkiffHairlineDivider(vertical: true) }
                    .shadow(color: .black.opacity(0.24), radius: 24, x: -8, y: 0)
                    .transition(.move(edge: .trailing))
                }
            }
            .animation(.easeInOut(duration: 0.2), value: memberInspector)
        }
        .onChange(of: tabs.active) { _, active in
            if active == nil { memberInspector = false }
        }
    }

    private func create(for botID: String) {
        if let id = state.newChat(botID, focus: true) { tabs.open(SessionTab(botID: botID, sessionID: id), temporary: state.newChatDraft(for: id) != nil) }
    }
}

struct SessionTabBar: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Binding var tabs: SessionTabs
    var inspectorOpen = false
    var visibleRunningSession: String?
    @State private var closing: Conversation?
    private func close(_ conversation: Conversation) {
        Task {
            guard await state.closeConnectorConversation(conversation) else { return }
            tabs.close(SessionTab(botID: conversation.botID, sessionID: conversation.id), in: state, confirmed: true)
        }
    }
    var body: some View {
        ScrollViewReader { proxy in
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 2) {
                    ForEach(tabs.entries) { tab in
                        if let conversation = state.chatConversation(tab.sessionID) {
                            let active = tabs.active == tab
                            let temporary = state.newChatDraft(for: tab.sessionID) != nil
                            let status = SessionRingState(status: conversation.status, needsYou: conversation.needs_you, unread: conversation.unread)
                            HStack(spacing: 2) {
                                Button { state.revealConversation(tab.sessionID); tabs.open(tab, temporary: temporary) } label: {
                                    HStack(spacing: 6) {
                                        if !temporary && status.showsInTab(active: active, sidebarRingVisible: visibleRunningSession == conversation.id) {
                                            SessionStatusRing(status: status).accessibilityHidden(true)
                                        }
                                        Text([conversation.displayTitle(chinese: p.chinese), conversation.channelLabel(p)].compactMap { $0 }.joined(separator: " · "))
                                            .font(.footnote.weight(active || conversation.unread ? .semibold : .regular))
                                            .foregroundStyle(active ? SkiffTheme.ink : SkiffTheme.muted)
                                            .lineLimit(1)
                                            .frame(maxWidth: 168, alignment: .leading)
                                    }
                                    .padding(.leading, 9)
                                    .frame(minWidth: 44, minHeight: 44)
                                    .contentShape(Rectangle())
                                }
                                .accessibilityAddTraits(active ? .isSelected : [])
                                .accessibilityValue(temporary ? "" : status.accessibilityLabel(p))
                                .accessibilityIdentifier("skiff-tablet-tab-" + tab.sessionID)
                                Button {
                                    if temporary { tabs.close(tab, in: state) }
                                    else if conversation.requiresCloseConfirmation { closing = conversation }
                                    else { close(conversation) }
                                } label: {
                                    Image(systemName: "xmark")
                                        .font(.system(size: 10, weight: .semibold))
                                        .foregroundStyle(SkiffTheme.muted)
                                        .frame(width: 44, height: 44)
                                        .contentShape(Rectangle())
                                }
                                .accessibilityLabel(p.text("关闭会话", "Close conversation") + " · " + conversation.displayTitle(chinese: p.chinese))
                                .accessibilityIdentifier("skiff-close-session-" + tab.sessionID)
                            }
                            .buttonStyle(.plain)
                            .padding(.trailing, 2)
                            .background(active ? SkiffTheme.selectionBg : Color.clear,
                                        in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            .id(tab)
                            if tab != tabs.entries.last, !active {
                                Rectangle().fill(SkiffTheme.hairlineBorder)
                                    .frame(width: 1, height: 14)
                                    .padding(.horizontal, 1)
                            }
                        }
                    }
                }
                .padding(.vertical, 4)
            }
            .onChange(of: tabs.active, initial: true) { _, active in
                if let active { proxy.scrollTo(active, anchor: .center) }
            }
            .task(id: inspectorOpen) {
                guard let active = tabs.active else { return }
                do { try await Task.sleep(for: .milliseconds(100)) } catch { return }
                proxy.scrollTo(active, anchor: .trailing)
            }
        }
        .alert(p.text("关闭会话？", "Close conversation?"), isPresented: Binding(
            get: { closing != nil }, set: { if !$0 { closing = nil } }
        ), presenting: closing) { conversation in
            Button(p.text("关闭", "Close")) {
                close(conversation)
            }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        } message: { conversation in
            Text(state.closeConfirmationMessage(conversation))
        }
    }
}

struct CountBadge: View {
    let count: Int
    var color: Color = SkiffTheme.active
    var body: some View {
        LinearBadge(title: "\(count)", color: color)
    }
}

enum ProfileRoute: Hashable { case account, projects, project(String), skills, schedules, privacy }

// MARK: - iPhone "Me" Aggregated Page

struct ProfileView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.horizontalSizeClass) private var size
    var secondaryNavigation: Bool
    @State private var logout = false
    @State private var accountSheet = false

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    ProfileCard {
                        if UIDevice.current.userInterfaceIdiom == .pad {
                            Button { accountSheet = true } label: { ProfileIdentityRow() }
                        } else {
                            NavigationLink(value: ProfileRoute.account) { ProfileIdentityRow() }
                        }
                    }
                    PaiEngineCard()

                    // Extensions section
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("扩展", "Extensions")).padding(.horizontal, 10)
                        ProfileGroup {
                            NavigationLink(value: ProfileRoute.projects) {
                                SkiffSurfaceRow(title: Area.projects.label(p), chevron: true, leading: {
                                    Area.projects.icon.image(size: 17).foregroundStyle(SkiffTheme.muted).frame(width: 22)
                                })
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-profile-projects")
                            ProfileSeparator(inset: 47)
                            NavigationLink(value: ProfileRoute.skills) {
                                SkiffSurfaceRow(title: Area.skills.label(p), chevron: true, leading: {
                                    Area.skills.icon.image(size: 17)
                                        .foregroundStyle(SkiffTheme.muted)
                                        .frame(width: 22)
                                })
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-profile-skills")
                            ProfileSeparator(inset: 47)
                            ExtensionEntries()
                        }
                    }

                    // Preferences section
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("偏好设置", "Preferences")).padding(.horizontal, 10)
                        PreferenceRows()
                    }

                    // About section
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("关于", "About")).padding(.horizontal, 10)
                        ProfileGroup {
                            NavigationLink(value: ProfileRoute.privacy) {
                                SkiffSurfaceRow(title: p.text("隐私政策", "Privacy Policy"), chevron: true, leading: {
                                    Image(systemName: "hand.raised")
                                        .font(.system(size: 15, weight: .medium))
                                        .foregroundStyle(SkiffTheme.muted)
                                        .frame(width: 22)
                                })
                            }
                            .buttonStyle(.plain)

                            ProfileSeparator(inset: 47)
                            AppVersionRow()
                        }
                    }

                    // Sign out
                    Button { logout = true } label: {
                        Text(state.preview ? p.text("退出预览", "Exit preview") : p.text("退出登录", "Sign out"))
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(ProfileStyle.danger)
                            .frame(maxWidth: .infinity, minHeight: 48)
                            .background(ProfileStyle.card, in: RoundedRectangle(cornerRadius: 16))
                    }
                    .buttonStyle(.plain)
                    .disabled(state.busy)
                }
                .padding(.horizontal, 15).padding(.vertical, 8)
            }
        }
        .navigationTitle(p.text("我的", "Me"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if secondaryNavigation {
                    NotificationBell()
                } else {
                    Button(p.text("完成", "Done")) { dismiss() }
                }
            }
        }
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .navigationDestination(for: SettingsRoute.self) { SettingsDestination(route: $0) }
        .navigationDestination(for: ProfileRoute.self) { route in
            Group {
                switch route {
                case .account: AccountCenterView()
                case .projects: WorkspaceList(area: .projects, isRoot: false)
                case .project(let id): WorkspaceDetail(area: .projects, id: id, showsBackButton: true)
                case .skills: WorkspaceList(area: .skills, isRoot: false)
                case .schedules: SchedulesView(showsBackButton: true)
                case .privacy: PrivacyPolicyView()
                }
            }
        }
        .sheet(isPresented: $accountSheet) {
            AccountCenterView(sheet: true).skiffSheetNavigation()
                .presentationDetents([.large])
        }
        .confirmationDialog(p.text("退出当前账号？", "Sign out of this account?"), isPresented: $logout, titleVisibility: .visible) {
            Button(p.text("退出", "Sign out"), role: .destructive) { Task { await state.signOut() } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        }
    }

}

enum ProfileStyle {
    static let canvas = SkiffTheme.adaptive(dark: 0x0D0F13, light: 0xF3F4F7)
    static let card = SkiffTheme.adaptive(dark: 0x181B22, light: 0xFFFFFF)
    static let subtle = SkiffTheme.adaptive(dark: 0x232731, light: 0xECEDF2)
    static let separator = SkiffTheme.adaptive(dark: 0xFFFFFF, light: 0x0F172A).opacity(0.065)
    static let verified = SkiffTheme.adaptive(dark: 0x4ADE80, light: 0x16A34A)
    static let danger = SkiffTheme.adaptive(dark: 0xE06C6C, light: 0xC84B4B)

    static func name(_ nickname: String?, contact: String) -> String {
        let name = nickname?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return name.isEmpty ? String(contact.prefix { $0 != "@" }) : name
    }
}

struct ProfileGroup<Content: View>: View {
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0, content: content)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(ProfileStyle.card)
            .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
    }
}

struct ProfileSeparator: View {
    var inset: CGFloat = 15
    var body: some View {
        ProfileStyle.separator.frame(height: 1).padding(.leading, inset).accessibilityHidden(true)
    }
}

private struct ProfileCard<Link: View>: View {
    @ViewBuilder let link: () -> Link

    var body: some View {
        ProfileGroup {
            link().buttonStyle(.plain).accessibilityIdentifier("skiff-account-center")
        }
    }
}

private struct ProfileIdentityRow: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences

    var body: some View {
        let contact = state.identityProfile?.email ?? state.identityProfile?.phone ?? state.workspace.account?.email ?? state.session?.email ?? ""
        let name = ProfileStyle.name(state.identityProfile?.name ?? state.workspace.account?.name,
                                     contact: contact.isEmpty ? state.workspace.account?.subject ?? "" : contact)
        HStack(spacing: 13) {
            UserAvatarView(size: 52, fallbackInitial: String(name.prefix(1)).uppercased(), identifierPrefix: "skiff-me-avatar", profileStyle: true)
            VStack(alignment: .leading, spacing: 3) {
                Text(name).font(.system(size: 17, weight: .semibold)).foregroundStyle(SkiffTheme.ink)
                if !contact.isEmpty {
                    Text(contact).font(.system(size: 12.5)).foregroundStyle(SkiffTheme.muted)
                }
            }.lineLimit(1)
            Spacer(minLength: 0)
            Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.weak)
        }
        .padding(.horizontal, 15).padding(.vertical, 14)
        .contentShape(Rectangle())
        .accessibilityHint(p.text("账号中心", "Account center"))
        .task(id: state.workspace.account?.user_id) {
            // Workspace snapshots may only carry an ID. Load the same identity as Account Center.
            guard !state.preview, let userID = state.workspace.account?.user_id,
                  let data = try? await state.identityRequest("/api/me"),
                  !Task.isCancelled, state.workspace.account?.user_id == userID,
                  let person = try? JSONDecoder().decode(IdentityPerson.self, from: data) else { return }
            state.accountUpdated(person)
        }
    }
}

// MARK: - iPad Rail User Avatar Menu & Settings Modal

struct TabletUserMenu: View {
    enum Destination: String, Identifiable {
        case account, settings
        var id: String { rawValue }
    }
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var destination: Destination?
    @State private var logout = false

    private var identity: String {
        state.identityProfile?.name ?? state.workspace.account?.name ??
        state.workspace.account?.email ?? state.session?.email ?? p.text("用户", "Account")
    }
    private var initialLetter: String {
        String(identity.prefix(1)).uppercased()
    }

    var body: some View {
        Menu {
            Section {
                Button { destination = .account } label: {
                    Label(p.text("账号中心", "Account center"), image: NavigationIcon.me.rawValue)
                }.accessibilityIdentifier("skiff-tablet-account-center")
                Button { destination = .settings } label: {
                    Label(p.text("设置", "Settings"), image: NavigationIcon.settings.rawValue)
                }.accessibilityIdentifier("skiff-tablet-settings")
                Divider()
                Button(role: .destructive) { logout = true } label: {
                    Label(p.text("退出登录", "Sign out"), systemImage: "rectangle.portrait.and.arrow.right")
                }.disabled(state.busy)
            } header: {
                Text(identity)
            }
        } label: {
            UserAvatarView(
                size: 32,
                fallbackInitial: initialLetter.isEmpty ? "S" : initialLetter,
                identifierPrefix: "skiff-tablet-rail-avatar",
                fallbackIcon: .me
            )
            .frame(width: 44, height: 44)
            .contentShape(Rectangle())
        }
        .menuOrder(.fixed)
        .accessibilityLabel(identity)
        .accessibilityIdentifier("skiff-tablet-user-menu")
        .sheet(item: $destination) { selected in
            switch selected {
            case .account:
                AccountCenterView(sheet: true).skiffSheetNavigation()
                    .presentationDetents([.large])
            case .settings:
                if #available(iOS 18, *) {
                    TabletSettingsView().skiffSheetNavigation()
                        .presentationSizing(SettingsPresentation())
                } else {
                    TabletSettingsView().skiffSheetNavigation()
                }
            }
        }
        .confirmationDialog(p.text("退出当前账号？", "Sign out of this account?"), isPresented: $logout, titleVisibility: .visible) {
            Button(p.text("退出", "Sign out"), role: .destructive) { Task { await state.signOut() } }
            Button(p.text("取消", "Cancel"), role: .cancel) {}
        }
    }
}

private struct AppVersionRow: View {
    @EnvironmentObject private var p: Preferences

    var body: some View {
        SkiffSurfaceRow(title: p.text("版本", "Version"), leading: {
            Image(systemName: "info.circle")
                .font(.system(size: 15, weight: .medium))
                .foregroundStyle(SkiffTheme.muted)
                .frame(width: 22)
        }, trailing: {
            Text("\(AppUpdate.version) (\(AppUpdate.build))")
                .font(.footnote.monospacedDigit())
                .foregroundStyle(SkiffTheme.muted)
        })
        .accessibilityElement(children: .combine)
    }
}

private struct RegionTimeZoneRow: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    private static let zones = Dictionary(grouping: TimeZone.knownTimeZoneIdentifiers) {
        String($0.prefix { $0 != "/" })
    }

    var body: some View {
        let zone = state.workspace.profile?.preferred_timezone
        let fallback = p.text("默认", "Default")
        Menu {
            Button(fallback) { Task { await state.changeRegion(.timezone(nil)) } }
            ForEach(["UTC", "America/Los_Angeles", "Asia/Shanghai"], id: \.self) { zoneButton($0) }
            Divider()
            ForEach(Self.zones.keys.sorted(), id: \.self) { region in
                Menu(region) {
                    ForEach(Self.zones[region] ?? [], id: \.self) { zoneButton($0) }
                }
            }
        } label: {
            SkiffSurfaceRow(title: p.text("时区", "Time zone"), leading: {
                Image(systemName: "clock").font(.system(size: 15, weight: .medium))
                    .foregroundStyle(SkiffTheme.muted).frame(width: 22)
            }, trailing: {
                HStack(spacing: 4) {
                    Text((zone ?? state.workspace.profile?.default_timezone ?? fallback).replacingOccurrences(of: "_", with: " "))
                        .lineLimit(1).font(.system(size: 13)).foregroundStyle(SkiffTheme.muted)
                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 10, weight: .semibold))
                        .foregroundStyle(SkiffTheme.weak)
                }
            })
        }
        .buttonStyle(.plain)
        .disabled(state.savingRegion)
    }

    private func zoneButton(_ zone: String) -> some View {
        Button(zone.replacingOccurrences(of: "_", with: " ")) {
            Task { await state.changeRegion(.timezone(zone)) }
        }
    }
}

struct PreferenceRows: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences

    private var languageLabel: String {
        switch p.language {
        case .system: p.text("跟随系统", "System")
        case .zh: "简体中文"
        case .en: "English"
        }
    }

    private var appearanceLabel: String {
        switch p.appearance {
        case .system: p.text("跟随系统", "System")
        case .light: p.text("浅色", "Light")
        case .dark: p.text("深色", "Dark")
        }
    }

    var body: some View {
        ProfileGroup {
            Menu {
                LanguagePicker(selection: Binding(get: { p.language }, set: { lang in
                    Task { await state.changeRegion(.language(lang)) }
                }))
            } label: {
                SkiffSurfaceRow(title: p.text("语言", "Language"), leading: {
                    Image(systemName: "globe")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(SkiffTheme.muted)
                        .frame(width: 22)
                }, trailing: {
                    HStack(spacing: 4) {
                        Text(languageLabel)
                            .font(.system(size: 13))
                            .foregroundStyle(SkiffTheme.muted)
                        Image(systemName: "chevron.up.chevron.down")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(SkiffTheme.weak)
                    }
                })
            }
            .buttonStyle(.plain)

            .disabled(state.savingRegion)
            ProfileSeparator(inset: 47)
            RegionTimeZoneRow()
            ProfileSeparator(inset: 47)
            Menu { AppearancePicker() } label: {
                SkiffSurfaceRow(title: p.text("外观", "Appearance"), leading: {
                    Image(systemName: "circle.lefthalf.filled")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(SkiffTheme.muted)
                        .frame(width: 22)
                }, trailing: {
                    HStack(spacing: 4) {
                        Text(appearanceLabel)
                            .font(.system(size: 13))
                            .foregroundStyle(SkiffTheme.muted)
                        Image(systemName: "chevron.up.chevron.down")
                            .font(.system(size: 10, weight: .semibold))
                            .foregroundStyle(SkiffTheme.weak)
                    }
                })
            }
            .buttonStyle(.plain)
            ProfileSeparator(inset: 47)
            UploadTargetSetting()
            ProfileSeparator(inset: 47)
            SkiffSurfaceRow(title: p.text("接收测试版更新", "Receive beta updates"), leading: {
                Image(systemName: "arrow.down.circle").foregroundStyle(SkiffTheme.muted).frame(width: 22)
            }, trailing: {
                Toggle(p.text("接收测试版更新", "Receive beta updates"),
                       isOn: Binding(get: { p.betaUpdates }, set: state.changeBetaUpdates)).labelsHidden()
            })
        }
    }
}

private struct UploadTargetSetting: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var saving = false

    private var computers: [Node] { state.workspace.nodes.filter(\.isUploadComputer) }
    private var cloud: String { p.text("个人云空间", "Personal Cloud Space") }
    private func title(_ node: Node) -> String {
        node.displayName + " · " + (node.online ? p.text("在线", "Online") : p.text("离线", "Offline"))
    }

    var body: some View {
        let selected = state.workspace.defaultUploadNodeID
        let current = computers.first { $0.id == selected }
        VStack(alignment: .leading, spacing: 0) {
            Menu {
                option(DeviceFileRef.cloud, cloud, selected: selected)
                ForEach(computers) { node in option(node.id, title(node), selected: selected) }
            } label: {
                HStack(spacing: 11) {
                    Image(systemName: "arrow.up.doc")
                        .font(.system(size: 15, weight: .medium))
                        .foregroundStyle(SkiffTheme.muted)
                        .frame(width: 22)
                    Text(p.text("文件默认保存位置", "Default Save Location"))
                        .font(.subheadline.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                    Spacer(minLength: 0)
                    Text(selected == DeviceFileRef.cloud ? cloud : current.map(title) ?? p.text("设备不可用", "Device unavailable"))
                        .font(.footnote).foregroundStyle(SkiffTheme.muted).lineLimit(2)
                    if saving { ProgressView().controlSize(.mini) }
                    else {
                        Image(systemName: "chevron.up.chevron.down")
                            .font(.system(size: 10, weight: .semibold)).foregroundStyle(SkiffTheme.weak)
                    }
                }
                .padding(.horizontal, 14).padding(.vertical, 9).frame(minHeight: 48)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(saving)
            .accessibilityIdentifier("skiff-upload-target-picker")
            if let error = state.uploadPreferenceError {
                Text(error).font(.system(size: 12)).foregroundStyle(SkiffTheme.danger)
                    .padding(.horizontal, 14).padding(.bottom, 8)
            }
        }
    }

    private func option(_ id: String, _ label: String, selected: String) -> some View {
        Button {
            saving = true
            Task { await state.changeUploadTarget(id); saving = false }
        } label: {
            if id == selected { Label(label, systemImage: "checkmark") }
            else { Text(label) }
        }
        .accessibilityIdentifier("skiff-upload-target-" + id)
    }
}

@available(iOS 18, *)
private struct SettingsPresentation: PresentationSizing {
    func proposedSize(for root: PresentationSizingRoot, context: PresentationSizingContext) -> ProposedViewSize {
        ProposedViewSize(width: 560, height: 680)
    }
}

struct PhysicalDevicesEmptyState: View {
    @EnvironmentObject private var p: Preferences

    var body: some View {
        SkiffEmptyState(title: p.text("还没有绑定的实体设备", "No physical devices linked"),
                        subtitle: p.text("安装派派协作桌面端并登录，即可让派派直接使用你的电脑",
                                         "Install PaiCo on your computer and sign in so Pai can use it directly."),
                        symbol: Area.nodes.emptyStateSymbol)
            .multilineTextAlignment(.center)
    }
}

private enum SettingsRoute: Hashable { case engine, secrets, mcp }

private struct SettingsDestination: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let route: SettingsRoute

    var body: some View {
        switch route {
        case .secrets: SecretsView()
        case .mcp: MCPServersView().id(state.workspace.account?.user_id)
        case .engine:
            if let node = state.workspace.nodes.first(where: \.isCloud) {
                NodeDetail(node: node)
            } else {
                ContentUnavailableView {
                    Label(p.text("派派引擎暂时不可用", "Pai Engine unavailable"), systemImage: "cpu")
                } actions: {
                    Button(p.text("重试", "Retry")) { state.requestSync(workspace: true, transfers: false, refreshNodes: true) }
                }
            }
        }
    }
}

private struct PaiEngineCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    private var node: Node? { state.workspace.nodes.first(where: \.isCloud) }
    private var summary: String {
        let setup = state.workspace.cloudSetup
        if setup?.user_managed_models == false { return p.text("平台统一配置", "Managed by the platform") }
        if let count = setup?.logged_in_count, count > 0 { return p.text("已登录 \(count) 个", "\(count) signed in") }
        if setup == nil, let node, !node.engines.isEmpty {
            return node.engines.map { CloudEngine(rawValue: $0).title }.joined(separator: " / ")
        }
        return p.text("点击配置引擎", "Set up Pai Engine")
    }

    var body: some View {
        ProfileGroup {
            NavigationLink(value: SettingsRoute.engine) {
                VStack(spacing: 0) {
                    SkiffSurfaceRow(title: p.text("派派引擎", "Pai Engine"), subtitle: summary, chevron: true, leading: {
                        Image(systemName: "cpu").foregroundStyle(SkiffTheme.muted).frame(width: 22)
                    })
                    ProfileSeparator().padding(.trailing, 15)
                    StorageBreakdown(usage: state.workspace.account?.cloud_storage)
                        .padding(.horizontal, 15).padding(.vertical, 12)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("skiff-pai-engine")
        }
    }
}

private struct ExtensionEntries: View {
    @EnvironmentObject private var p: Preferences

    var body: some View {
        NavigationLink(value: SettingsRoute.secrets) {
            SkiffSurfaceRow(title: p.text("密钥", "Secrets"), chevron: true, leading: {
                Image(systemName: "key").foregroundStyle(SkiffTheme.muted).frame(width: 22)
            })
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-secrets")
        ProfileSeparator(inset: 47)
        NavigationLink(value: SettingsRoute.mcp) {
            SkiffSurfaceRow(title: p.text("MCP 服务", "MCP servers"), chevron: true, leading: {
                Image(systemName: "server.rack").foregroundStyle(SkiffTheme.muted).frame(width: 22)
            })
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-mcp")
    }
}

struct TabletSettingsView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    ProfileCard {
                        NavigationLink { AccountCenterView() } label: { ProfileIdentityRow() }
                    }
                    PaiEngineCard()
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("扩展", "Extensions")).padding(.horizontal, 10)
                        ProfileGroup { ExtensionEntries() }
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("通用", "General")).padding(.horizontal, 10)
                        PreferenceRows()
                    }

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("关于", "About")).padding(.horizontal, 10)
                        ProfileGroup {
                            NavigationLink {
                                PrivacyPolicyView()
                            } label: {
                                SkiffSurfaceRow(title: p.text("隐私政策", "Privacy Policy"), chevron: true, leading: {
                                    Image(systemName: "hand.raised")
                                        .font(.system(size: 15, weight: .medium))
                                        .foregroundStyle(SkiffTheme.muted)
                                        .frame(width: 22)
                                })
                            }
                            .buttonStyle(.plain)

                            ProfileSeparator(inset: 47)
                            AppVersionRow()
                        }
                    }
                }
                .padding(24)
                .frame(maxWidth: 560)
                .frame(maxWidth: .infinity)
            }
        }
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .navigationDestination(for: SettingsRoute.self) { SettingsDestination(route: $0) }
        .navigationTitle(p.text("设置", "Settings"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { dismiss() }
            }
        }
        .accessibilityIdentifier("skiff-tablet-settings-form")
    }
}

struct PrivacyPolicyView: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    policy("适用范围", "Scope", "本政策说明派派协作客户端如何处理你的账号、工作台和设备数据。", "This policy explains how the PaiCo client handles your account, workspace and device data.")
                    policy("账号与身份", "Account and identity", "登录使用邮箱或短信验证码。登录凭据存储于系统钥匙串，用于验证身份及保持登录。", "Sign-in uses an email or SMS verification code. Credentials are stored in the system Keychain to verify your identity and keep you signed in.")
                    policy("工作台数据", "Workspace data", "派派、项目、会话、消息、附件、技能和连接器配置由服务端保存及同步。使用模型、设备或连接器功能时，相关内容会按你的操作提供给相应服务。", "Pais, projects, conversations, messages, attachments, skills and connector settings are stored and synchronized by the service. When you use a model, device or connector, relevant content is sent to that service according to your actions.")
                    policy("设备与权限", "Devices and permissions", "设备登记及连接状态用于跨端协作。相册、相机、文件与通知权限仅在使用相关功能时请求。设备之间的文件传输通过直连完成；接收的文件保存在你选择的本地位置。", "Device registration and connectivity enable collaboration across devices. Photos, camera, file and notification permissions are requested when needed. Device-to-device transfers use a direct connection; received files are stored in your chosen local location.")
                    policy("存储与安全", "Storage and security", "客户端使用加密网络连接与身份验证访问服务。偏好、草稿和缓存保存在设备上。服务端数据保留及备份由服务运营方管理。", "The client uses encrypted connections and authentication to access the service. Preferences, drafts and caches are stored on your device. Server retention and backups are managed by the service operator.")
                    policy("你的选择", "Your choices", "你可以在工作台编辑或删除相关记录、管理派派连接器、管理设备，并在系统设置中更改权限。退出登录会清除本地登录凭据，不会删除服务端账号。", "You can edit or delete workspace records, manage Pai connectors, manage devices and change permissions in system Settings. Signing out clears local sign-in credentials without deleting the server account.")
                    policy("联系与数据请求", "Contact and data requests", "如需查询个人数据、申请更正或删除账号，或了解服务端数据保留与处理规则，请联系为你开通派派协作账号的服务运营方或管理员。", "To access personal data, request correction or account deletion, or learn about server retention and processing, contact the service operator or administrator who provisioned your PaiCo account.")
                }
                .padding(20)
                .frame(maxWidth: 680, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
        }
        .navigationTitle(p.text("隐私政策", "Privacy Policy"))
        .navigationBarTitleDisplayMode(.inline)
        .background(SkiffTheme.canvas.ignoresSafeArea())
    }
    private func policy(_ zh: String, _ en: String, _ bodyZH: String, _ bodyEN: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(p.text(zh, en))
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(SkiffTheme.ink)
            Text(p.text(bodyZH, bodyEN))
                .font(.system(size: 14))
                .foregroundStyle(SkiffTheme.inkMuted)
                .lineSpacing(4)
                .textSelection(.enabled)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
