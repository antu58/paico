import SwiftUI
import UserNotifications
import NetworkBasePush

enum AuthScreenState: String, CaseIterable {
    case loading = "loading"
    case seats = "seats"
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
            let id = notification.request.content.userInfo["release_id"] as? String
            DispatchQueue.main.async { [weak self] in
                completionHandler(id != nil && self?.state?.appUpdate?.latest?.release_id == id ? [.banner, .list] : [])
            }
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
    #if DEBUG
    private var previewWidth: CGFloat? {
        guard state.storage.isIsolated else { return nil }
        let arguments = ProcessInfo.processInfo.arguments
        if arguments.contains("--preview-compact-workbench") { return 600 }
        if arguments.contains("--preview-columns-workbench") { return 669 }
        return nil
    }
    #endif

    var body: some Scene {
        WindowGroup {
            Group {
                switch state.authScreenState {
                case .updateRequired:
                    UpdateGateView()
                case .loading:
                    VStack(spacing: 16) {
                        if state.busy || state.loading { ProgressView() }
                        else {
                            ProgressView()
                            Button(preferences.text("退出登录", "Sign out")) { Task { await state.signOut() } }
                        }
                    }.accessibilityIdentifier(AuthScreenState.loading.identifier(isIsolated: state.storage.isIsolated))
                case .seats:
                    SeatLoginView(subscription: state.seatSubscription)
                        .id(state.admission.epoch)
                        .accessibilityElement(children: .contain)
                        .accessibilityIdentifier(AuthScreenState.seats.identifier(isIsolated: state.storage.isIsolated))
                case .signedIn:
                    Workbench()
                        #if DEBUG
                        .frame(maxWidth: previewWidth)
                        #endif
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
            .task {
                guard !state.storage.isIsolated, !ProcessInfo.processInfo.arguments.contains("--preview") else { return }
                while !Task.isCancelled {
                    if !state.admission.blocked { await state.checkUpdate() }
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
            .task(id: state.workspace.account?.user_id) {
                await state.syncSystemTimeZone()
            }
            .onReceive(NotificationCenter.default.publisher(for: .NSSystemTimeZoneDidChange)) { _ in
                guard phase == .active else { return }
                Task { await state.syncSystemTimeZone() }
            }
            .onOpenURL { url in
                if !state.acceptInvite(url), url.scheme == "skiff", url.query == nil, url.fragment == nil {
                    notifications.receiveLink(url.absoluteString)
                }
            }
            .observingApp(state, phase: phase)
            .task(id: phase) {
                if phase == .active {
                    await state.setSceneActive(true)
                    await state.syncSystemTimeZone()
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
    @State private var providers: [AuthService.Provider]?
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
                                if providers?.contains(where: { $0.type == "self" }) != false {
                                    localLogin
                                }
                                if providers?.isEmpty == true {
                                    Text(p.text("当前无法登录，请联系管理员。", "Sign-in is unavailable. Contact your administrator."))
                                        .font(.callout).foregroundStyle(SkiffTheme.muted)
                                }
                                ForEach(providers ?? [], id: \.provider_id) { provider in
                                    if provider.type != "self" { ProviderLoginButton(provider: provider) }
                                }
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
        .task {
            guard !state.storage.isIsolated || ProcessInfo.processInfo.arguments.contains("--host-v1") else { return }
            providers = try? await state.auth.loginOptions()
        }
        .onChange(of: state.challengeIdentifier) { _, challenge in
            if challenge.isEmpty { code = ""; focused = nil }
        }
        .sheet(item: $state.registration) { form in
            InviteRegistrationSheet(form: form)
        }
    }

    @ViewBuilder private var localLogin: some View {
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
                 ? p.text("请留意短信中的验证码。", "Check your text messages for a verification code.")
                 : p.text("请留意邮箱中的验证码。", "Check your email for a verification code."))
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
    var body: some View {
        Picker(p.text("语言", "Language"), selection: $p.language) {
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
    case skills = "NavSkills"
    case mcp = "NavMCP"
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
    case bots, tasks, skills, mcp, nodes, notifications, schedules, me
    static let phoneTabs: [Self] = [.bots, .nodes, .notifications, .me]
    static let tabletAreas: [Self] = [.bots, .nodes, .tasks, .skills, .mcp]
    var phoneTab: Self { Self.phoneTabs.contains(self) ? self : .me }
    var id: String { rawValue }
    var icon: NavigationIcon {
        switch self {
        case .bots: .chats
        case .tasks: .tasks
        case .skills: .skills
        case .mcp: .mcp
        case .nodes: .devices
        case .notifications: .notifications
        case .schedules: .schedules
        case .me: .me
        }
    }
    // Empty-state illustrations still use the system symbol style.
    var emptyStateSymbol: String {
        switch self {
        case .bots: "bubble.left.and.bubble.right"
        case .tasks: "checkmark.circle"
        case .skills: "sparkles.rectangle.stack"
        case .mcp: "server.rack"
        case .nodes: "desktopcomputer"
        case .notifications: "bell"
        case .schedules: "clock"
        case .me: "person.crop.circle"
        }
    }
    @MainActor func label(_ p: Preferences) -> String {
        switch self {
        case .bots: p.text("对话", "Chats")
        case .tasks: p.text("任务", "Tasks")
        case .skills: p.text("技能", "Skills")
        case .mcp: p.text("MCP 服务", "MCP servers")
        case .nodes: p.text("设备", "Devices")
        case .notifications: p.text("通知", "Notifications")
        case .schedules: p.text("定时任务", "Schedules")
        case .me: p.text("我的", "Me")
        }
    }
}

// MARK: - Window-adaptive workbench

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

enum WorkbenchLayout: Equatable, Sendable {
    case phone
    case columns(rail: CGFloat, list: CGFloat)

    static func minimums(_ textScale: CGFloat) -> (list: CGFloat, body: CGFloat) {
        let scale = max(1, textScale)
        return (124 + ceil(80 * scale), 32 + ceil(328 * scale))
    }

    init(width: CGFloat, textScale: CGFloat = 1) {
        let (minimumList, minimumBody) = Self.minimums(textScale)
        guard width >= 50 + minimumList + minimumBody else { self = .phone; return }

        // Grow the list faster in small windows, then reserve extra space for reading.
        let rail = min(60, max(50, (width * 0.036 + 26).rounded()), width - minimumList - minimumBody)
        let preferred = min(276, (width * 0.194 + 74).rounded(), (width * 0.12 + 136).rounded())
        self = .columns(rail: rail, list: min(max(minimumList, preferred), width - rail - minimumBody))
    }

    var railWidth: CGFloat {
        if case let .columns(rail, _) = self { return rail }
        return 0
    }

    var listWidth: CGFloat {
        if case let .columns(_, list) = self { return list }
        return 0
    }
}

enum PaiDetailsPlacement: Equatable, Sendable {
    case bottom, center, sidebar(width: CGFloat)

    func needsRegularContainer(compactWindow: Bool, isolated: Bool) -> Bool {
        self == .center && compactWindow && isolated
    }

    var sidebarWidth: CGFloat? {
        if case let .sidebar(width) = self { return width }
        return nil
    }
}

// Never mount a second BotPanel under a dismissing sheet. A nested editor
// keeps its original presenter until the user finishes the edit.
enum PaiDetailsRoute: Equatable {
    case closed, sheet, dismissing, sidebar

    mutating func update(open: Bool, placement: PaiDetailsPlacement, editing: Bool) {
        guard self != .dismissing else { return }
        guard open else { self = .closed; return }
        guard !editing else { return }
        if placement.sidebarWidth != nil {
            self = self == .sheet ? .dismissing : .sidebar
        } else {
            self = .sheet
        }
    }

    mutating func didDismiss(open: Bool, placement: PaiDetailsPlacement) {
        guard self == .dismissing else { return }
        self = .closed
        update(open: open, placement: placement, editing: false)
    }
}

// SwiftUI proposes the safe content width. Do not subtract the insets again.
// Only an active vertical division through the pane affects horizontal capacity.
struct WorkbenchSpace: Equatable, Sendable {
    let width: CGFloat
    let layout: WorkbenchLayout
    private(set) var leading: CGFloat = 0
    private(set) var trailing: CGFloat = 0
    private(set) var gap: CGFloat = 0

    private let scale: CGFloat

    var details: PaiDetailsPlacement {
        guard layout != .phone else { return .bottom }
        // Reserve the conversation list even while it is collapsed. Opening
        // it again must never push the detail pane over the transcript.
        let available = width - leading - trailing - gap
        let body = available - layout.railWidth - layout.listWidth
        // Match the 304 pt inspector at the default size. The 108 pt for
        // margins and fixed controls does not scale with its text.
        let panel = 108 + ceil(196 * scale)
        guard available >= 1100, body >= WorkbenchLayout.minimums(scale).body + panel else { return .center }
        return .sidebar(width: panel)
    }

    init(size: CGSize, textScale: CGFloat = 1, reserved: [CGRect] = []) {
        scale = max(1, textScale)
        width = size.width
        let normal = WorkbenchLayout(width: size.width, textScale: textScale)
        // System edge strips aren't dividers. Only reserve an interior band
        // with usable content on both sides of the view's safe proposal.
        guard let fold = reserved.first(where: {
            $0.minY <= 0 && $0.maxY >= size.height && $0.minX > 0 && $0.maxX < size.width && $0.width > 0
        }) else { layout = normal; return }

        let left = fold.minX
        let right = size.width - fold.maxX
        let minimum = WorkbenchLayout.minimums(textScale)
        if left >= 50 + minimum.list && right >= minimum.body {
            let rail = min(normal.railWidth, left - minimum.list)
            layout = .columns(rail: rail, list: left - rail)
            gap = fold.width
        } else {
            // Don't put the composer across a fold when one pane is too small.
            if left >= right { trailing = size.width - left }
            else { leading = size.width - right }
            layout = WorkbenchLayout(width: max(left, right), textScale: textScale)
        }
    }
}

struct Workbench: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @ScaledMetric(relativeTo: .body) private var bodySize: CGFloat = 17
    @Environment(\.scenePhase) private var deviceScenePhase
    @State private var area: Area
    init(initialArea: Area = .bots, initialTasks: TaskListState = TaskListState(),
         initialTabs: SessionTabs = SessionTabs(), initialMemberInspector: Bool = false) {
        _area = State(initialValue: initialArea)
        _tasks = State(initialValue: initialTasks)
        _tabs = State(initialValue: initialTabs)
        _memberDetails = State(initialValue: initialMemberInspector ? initialTabs.active.map { PaiDetailsTarget(botID: $0.botID, sessionID: $0.sessionID) } : nil)
        _openInitialDetails = State(initialValue: initialMemberInspector && initialTabs.active == nil)
    }
    @State private var botPath: [Destination] = []
    @State private var pendingPhoneRoute: Destination?
    @State private var tasks: TaskListState
    @State private var nodePath: [Destination] = []
    @State private var profilePath = NavigationPath()
    @State private var skillSelection: String?
    @State private var tabs = SessionTabs()
    @State private var memberDetails: PaiDetailsTarget?
    @State private var detailsRoute = PaiDetailsRoute.closed
    @State private var editingDetails = false
    @State private var openInitialDetails: Bool
    @State private var sidebarOpen = true
    @State private var focus: TabletFocus?
    @State private var phoneSearch = false
    @State private var pendingSearchTarget: SearchTarget?
    @State private var search = WorkspaceSearchState()
    @State private var phoneHit: SearchTarget?
    private var currentBotID: String? {
        let ids = state.workspace.bots.map(\.id)
        return tabs.lastBotID.flatMap { ids.contains($0) ? $0 : nil } ?? state.workspace.orderedMembers.first?.id
    }
    private var mainTab: SessionTab? {
        guard let id = currentBotID, let main = state.mainSession(id) else { return nil }
        return SessionTab(botID: id, sessionID: main.id)
    }
    private func validTabs(includingArchived: Bool) -> Set<SessionTab> {
        let members = Set(state.workspace.bots.map(\.id))
        return Set(state.conversations.filter { members.contains($0.botID) && $0.deleting_at == nil && (includingArchived || !$0.archived) }.map {
            SessionTab(botID: $0.botID, sessionID: $0.id)
        }).union(state.newChatDrafts.values.filter { members.contains($0.botID) }.map {
            SessionTab(botID: $0.botID, sessionID: $0.draftSessionId)
        })
    }
    @State private var floatingWindow = false
    @State private var space = WorkbenchSpace(size: .zero)
    private var layout: WorkbenchLayout { space.layout }
    @State private var tabletChat = TabletChatWindow()
    private var isTablet: Bool { layout != .phone }
    private var sidebarWidth: CGFloat { layout.listWidth }

    private var shell: some View {
        HStack(spacing: 0) {
            Group {
                if isTablet {
                    tabletShell.environment(\.workbenchTabs, $tabs.forCurrentStack { isTablet })
                } else {
                    phoneShell.environment(\.workbenchTabs, $tabs.forCurrentStack { !isTablet })
                }
            }
            .frame(minWidth: 0, maxWidth: .infinity)
            if detailsRoute == .sidebar, let entry = memberDetails, let bot = detailBot {
                detailSidebar(bot, entry: entry)
            }
        }
        .padding(.leading, space.leading)
        .padding(.trailing, space.trailing)
        .padding(.top, floatingWindow ? 44 : 0)
        .environment(\.workbenchGap, space.gap)
        .background {
            if #available(iOS 26, *), UIDevice.current.userInterfaceIdiom == .pad {
                FloatingWindowProbe(floating: $floatingWindow)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .environment(\.tabletChatWindow, tabletChat)
        .environment(\.workbenchDetails, $memberDetails)
        .task(id: area) {
            guard deviceScenePhase == .active, !state.preview else { return }
            state.requestSync(workspace: true, transfers: false, refreshNodes: area == .nodes,
                              refreshTasks: area == .tasks, refreshProfile: area == .me)
        }
        .onChange(of: state.workspace.listedDevices.map(\.id)) { _, ids in
            nodePath.removeAll { !ids.contains($0.id) }
        }
        .onChange(of: isTablet ? mainTab : nil, initial: true) { _, main in
            if let main, tabs.active == nil { tabs.open(main) }
        }
        .onChange(of: validTabs(includingArchived: false)) { _, valid in
            tabs.retain(valid)
        }
        .onChange(of: state.workspace.bots.map(\.id)) { _, ids in
            botPath.removeAll { !ids.contains($0.id) }
            if let pendingPhoneRoute, !ids.contains(pendingPhoneRoute.id) { self.pendingPhoneRoute = nil }
            if let memberDetails, !ids.contains(memberDetails.botID) { self.memberDetails = nil }
        }
    }

    private var presentedShell: some View {
        let owner = state.hosts?.account
        let scale = bodySize / 17
        let record = Binding<NewRecord?>(get: { state.newRecord }, set: { value in
            guard state.hosts?.account == owner else { return }
            if value == nil {
                if state.newRecord == .guide { state.dismissGuide(for: owner); return }
                if state.newRecord == .device { state.hosts?.cancelAcquisition() }
            }
            state.newRecord = value
        })
        return shell
        .onChange(of: state.draftGeneration) {
            focus = nil
            tabletChat = TabletChatWindow()
            botPath = []
            tabs = SessionTabs()
            pendingPhoneRoute = nil
            memberDetails = nil
            state.newRecord = nil
            tasks = TaskListState()
            profilePath = NavigationPath()
            state.showsNotificationCenter = false
            area = .bots
            search = WorkspaceSearchState()
            state.showsGlobalSearch = false
            pendingSearchTarget = nil
            phoneHit = nil
            phoneSearch = false
        }
        .onChange(of: state.showsGlobalSearch, initial: true) { _, show in
            guard !isTablet, show else { return }
            area = .bots
            phoneSearch = true
            state.showsGlobalSearch = false
        }
        .onChange(of: state.showsNotificationCenter, initial: true) { _, show in
            guard !isTablet, show else { return }
            area = .notifications
            state.showsNotificationCenter = false
        }
        .sheet(isPresented: tabletSheet($state.showsGlobalSearch), onDismiss: openSearchTarget) {
            GlobalSearchContent(search: $search, embedded: false) { target in pendingSearchTarget = target }
                .skiffSheetNavigation()
                .presentationDetents([.large])
        }
        .modifier(ConversationPrompts(enabled: detailsRoute != .sheet && detailsRoute != .dismissing))
        .background { detailsPresenter }
        .onChange(of: detailsPlacement, initial: true) { _, placement in
            if placement == nil { editingDetails = false }
            updateDetails()
        }
        .onChange(of: detailsEditing) { updateDetails() }
        .onChange(of: tabs.active, initial: true) { _, entry in
            if openInitialDetails, let entry {
                openInitialDetails = false
                memberDetails = PaiDetailsTarget(botID: entry.botID, sessionID: entry.sessionID)
            } else if detailsRoute == .sidebar, memberDetails != nil {
                if let entry, entry.botID != memberDetails?.botID {
                    memberDetails = PaiDetailsTarget(botID: entry.botID, sessionID: entry.sessionID)
                } else if let entry {
                    memberDetails?.sessionID = entry.sessionID
                } else {
                    memberDetails = nil
                }
            }
        }
        .sheet(isPresented: tabletSheet($state.showsNotificationCenter)) { NotificationCenterSheet() }
        .onChange(of: state.hosts?.guide == .visible ? owner : nil, initial: true) { _, candidate in
            if candidate != nil {
                guard area == .bots, state.newRecord == nil, !state.showsGlobalSearch,
                      !state.showsNotificationCenter, state.navigationRequest == nil else { return }
                state.newRecord = .guide
            } else if state.newRecord == .guide {
                state.newRecord = nil
            }
        }
        .sheet(item: record) { type in
            switch type {
            case .member: MemberCreateView(onSaved: { state.newRecord = nil })
            case .skill: AddSkillSheet(onClose: { state.newRecord = nil })
            case .device, .guide:
                HostLanding(guided: type == .guide) { record.wrappedValue = nil }
            }
        }
        .onGeometryChange(for: WorkbenchSpace.self) { geometry in
            var reserved: [CGRect] = []
            #if compiler(>=6.4)
            if #available(iOS 27.1, *) {
                reserved = (geometry.reservedRegions(kind: .division) + geometry.reservedRegions(kind: .occlusion))
                    .map(\.frame)
            }
            #endif
            return WorkbenchSpace(size: geometry.size, textScale: scale, reserved: reserved)
        } action: { next in
            guard next.width > 0 else { return }
            if area == .bots {
                if (layout == .phone) != (next.layout == .phone) { tabletChat.resize() }
                else { tabletChat.willReflow() }
            }
            space = next
        }
        .onChange(of: isTablet) { _, expanded in
            if expanded {
                if area == .notifications {
                    area = .bots
                    state.showsNotificationCenter = true
                }
                if area == .me { area = .bots }
                if phoneSearch {
                    phoneSearch = false
                    if let target = phoneHit {
                        phoneHit = nil
                        if let active = tabs.active { openTab(active.botID, active.sessionID) }
                        else { openSearchTarget(target) }
                    } else { state.showsGlobalSearch = true }
                    return
                }
                if area == .bots, let destination = botPath.last {
                    let selected = state.chatConversation(state.activeConversation)
                    openTab(destination.id, destination.expandedSession(visible: selected, tab: tabs.active))
                }
            } else {
                focus = nil
                phoneSearch = state.showsGlobalSearch
                if phoneSearch { area = .bots }
                state.showsGlobalSearch = false
                if state.showsNotificationCenter {
                    state.showsNotificationCenter = false
                    area = .notifications
                }
                botPath = phoneSearch ? [] : tabs.active.map { [$0.destination] } ?? []
            }
        }
    }

    private func tabletSheet(_ flag: Binding<Bool>) -> Binding<Bool> {
        Binding(get: { isTablet && flag.wrappedValue }, set: { flag.wrappedValue = $0 })
    }

    private var pendingSetup: HostPai? {
        guard let hosts = state.hosts, hosts.submission == nil, let id = hosts.pendingPai, state.workspace.cursor == hosts.cursor,
              let pai = hosts.current?.bots[id], pai.needsSetup else { return nil }
        return pai
    }

    var body: some View {
        presentedShell
        .onChange(of: pendingSetup, initial: true) { _, pai in
            guard let pai, area == .bots else { return }
            if pai.setup_status == "failed" { state.hosts?.pendingPai = nil }
            if isTablet {
                openTab(pai.id, nil)
            } else {
                botPath = [Destination(id: pai.id)]
            }
        }
        .onChange(of: area) { previous, next in
            if next != .bots { memberDetails = nil }
            if previous == .tasks { tasks.selection = nil; tasks.scheduleID = nil }
            state.hosts?.cancelAcquisition()
            state.hosts?.pendingPai = nil
        }
        .onChange(of: botPath) {
            if !isTablet, botPath.last?.id != state.hosts?.pendingPai { state.hosts?.pendingPai = nil }
        }
        .onChange(of: tabs.lastBotID) {
            if isTablet, tabs.lastBotID != state.hosts?.pendingPai { state.hosts?.pendingPai = nil }
        }
        .task(id: state.hosts?.pendingPai) {
            guard let hosts = state.hosts, let id = hosts.pendingPai else { return }
            do { try await Task.sleep(for: .seconds(45)) } catch { return }
            guard hosts.pendingPai == id else { return }
            hosts.pendingPai = nil
            state.showLocalToast(zh: "配置时间较长，可稍后在对话列表查看", en: "Setup is taking longer. Check Chats later.",
                                 resourceType: "bot", resourceID: id, informational: true)
        }
        .onChange(of: nodePath) { _, _ in state.hosts?.cancelAcquisition() }
        .onChange(of: state.hosts?.arrival, initial: true) { _, arrival in
            guard arrival != nil, let route = state.hosts?.takeArrival(in: state.workspace) else { return }
            guard state.newRecord != .guide else { return }
            if state.newRecord == .device { state.newRecord = nil }
            switch route {
            case .workspace:
                botPath = []
                area = .bots
            case .detail(let id):
                nodePath = [Destination(id: id, conversation: nil)]
                area = .nodes
            }
        }
        .onChange(of: state.navigationRequest, initial: true) { _, request in
            guard let original = request, let request = original.resolvingDraft(in: state) else { return }
            focus = nil
            // The setup destination switches to BotChat in place when its Pai becomes ready.
            if original.setupCompleted, !isTablet, area == .bots, botPath == [Destination(id: request.id)] {
                state.navigationRequest = nil
                return
            }
            let needsNewStack = area != .bots || (!botPath.isEmpty &&
                (botPath != [request] || tabs.active?.sessionID != request.conversation))
            pendingSearchTarget = nil
            phoneHit = nil
            phoneSearch = false
            state.showsNotificationCenter = false
            state.showsGlobalSearch = false
            memberDetails = nil
            state.newRecord = nil
            area = .bots
            profilePath = NavigationPath()
            pendingPhoneRoute = nil
            if request.id.isEmpty { botPath = [] }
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
        ZStack(alignment: .leading) {
            Group {
                switch area {
                case .bots:
                    NavigationStack { tabletBotsArea.toolbar(.hidden, for: .navigationBar) }
                case .tasks:
                    NavigationStack { TaskListView(list: $tasks, sidebarWidth: sidebarWidth).id(state.workspace.account?.user_id) }
                    .id(area)
                case .nodes:
                    tabletNodesArea
                case .skills:
                    tabletSkillsArea
                case .mcp:
                    MCPServersView(sidebarWidth: sidebarWidth).id(state.workspace.account?.user_id)
                case .schedules:
                    NavigationStack {
                        SchedulesView(sidebarWidth: sidebarWidth)
                    }
                    .id(area)
                case .notifications:
                    NavigationStack { NotificationList() }
                case .me:
                    NavigationStack { TabletSettingsView() }
                    .id(area)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(SkiffTheme.canvas)
            .padding(.leading, layout.railWidth)
            .environment(\.chatObscured, focus != nil)
            .accessibilityHidden(focus != nil)
            .allowsHitTesting(focus == nil)
            TabletIconRail(width: layout.railWidth, area: $area, focus: $focus)
        }
    }

    private var tabletBotsArea: some View {
        let activeBot = state.workspace.bots.first { $0.id == (tabs.active?.botID ?? tabs.lastBotID) }
            ?? state.workspace.orderedMembers.first
        let settingUp = activeBot.flatMap { state.hosts?.baseline?.bots[$0.id] }?.needsSetup == true
        return HStack(spacing: 0) {
            if sidebarOpen {
                conversationList(activeBot)
                    .tabletListBackground()
                    .padding(.vertical, 10)
            }
            tabletConversation(activeBot, settingUp: settingUp)
                .frame(maxWidth: .infinity)
                .padding(.leading, space.gap == 0 || sidebarOpen ? space.gap : layout.listWidth + space.gap)
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
    }

    private var detailBot: Bot? {
        guard let memberDetails else { return nil }
        return state.workspace.bots.first { $0.id == memberDetails.botID }
    }

    private var detailsPlacement: PaiDetailsPlacement? {
        guard space.width > 0, area == .bots, detailBot != nil else { return nil }
        return space.details
    }

    private var detailsEditing: Bool {
        editingDetails || state.titleEdit != nil || state.memberDeletionRequest != nil || state.sessionCleanup != nil
    }

    private func updateDetails() {
        let previous = detailsRoute
        var next = previous
        next.update(open: detailsPlacement != nil, placement: space.details, editing: detailsEditing)
        guard next != previous else { return }
        // Hand off on native dismissal without playing a second slide-out during a resize.
        var transaction = Transaction()
        transaction.disablesAnimations = next == .dismissing
        withTransaction(transaction) { detailsRoute = next }
        if (previous == .sidebar) != (detailsRoute == .sidebar) { tabletChat.willReflow() }
    }

    // The sheet presenter lives outside both chat stacks. Switching the
    // horizontal trait here does not change the phone navigation or tab bar.
    private var detailsPresenter: some View {
        let showing = Binding(get: { detailsRoute == .sheet }, set: { shown in
            if !shown, detailsRoute == .sheet { memberDetails = nil }
        })
        return Color.clear
            .sheet(isPresented: showing, onDismiss: {
                if detailsRoute == .dismissing {
                    tabletChat.willReflow()
                    detailsRoute.didDismiss(open: detailsPlacement != nil, placement: space.details)
                }
            }) {
                if let entry = memberDetails, let bot = detailBot {
                    PaiDetailsSheet(bot: bot, session: entry.sessionID, columns: isTablet, page: entry.page) { id in
                        memberDetails = nil
                        guard tabs.active != SessionTab(botID: entry.botID, sessionID: id) else { return }
                        if isTablet { openTab(entry.botID, id) }
                        else { state.navigationRequest = Destination(id: entry.botID, conversation: id) }
                    }
                    .background { PaiDetailsContainer(placement: space.details) }
                    .onPreferenceChange(PaiDetailsEditing.self) { editingDetails = $0 }
                }
            }
            .environment(\.horizontalSizeClass, isTablet ? .regular : .compact)
    }

    private func detailSidebar(_ bot: Bot, entry: PaiDetailsTarget) -> some View {
        let width = space.details.sidebarWidth
        return BotPanel(bot: bot, selectedSession: entry.sessionID, choose: { id in
            openTab(bot.id, id)
        }, page: entry.page)
        .environment(\.inlinePaiDetails, true)
        .id(bot.id)
        .overlay(alignment: .topTrailing) {
            TabletBarButton(symbol: "sidebar.right", label: p.text("收起派派详情", "Collapse Pai Details")) {
                tabletChat.willReflow()
                memberDetails = nil
            }
            .accessibilityIdentifier("skiff-close-pai-details")
            .padding(.trailing, 6)
            .padding(.top, 2)
        }
        .overlay(alignment: .leading) {
            LinearDivider(vertical: true, color: SkiffTheme.tabletInspectorLine)
        }
        .onPreferenceChange(PaiDetailsEditing.self) { editingDetails = $0 }
        // A child sheet owns its drafts. If a resize crosses the boundary
        // during editing, keep that presenter mounted without taking space.
        .frame(width: width ?? 304)
        .frame(width: width ?? 0)
        .clipped()
        .accessibilityHidden(width == nil || focus != nil)
        .allowsHitTesting(width != nil && focus == nil)
    }

    private func detailsButton(_ bot: Bot) -> some View {
        TabletBarButton(symbol: space.details.sidebarWidth == nil ? "ellipsis" : "sidebar.right",
                        label: p.text("派派详情", "Pai Details")) {
            tabletChat.willReflow()
            memberDetails = PaiDetailsTarget(botID: bot.id, sessionID: tabs.active?.sessionID)
        }
        .accessibilityIdentifier("skiff-chat-member-details")
    }

    private func tabletConversation(_ activeBot: Bot?, settingUp: Bool) -> some View {
        TabletChatWorkspace(tabs: $tabs, activeBot: activeBot)
            .chatTopBar {
                VStack(spacing: 0) {
                    ZStack(alignment: .bottom) {
                        if let activeBot, !settingUp {
                            ChatPortrait(bot: activeBot, paused: focus != nil || memberDetails != nil)
                        }
                        HStack {
                            if !sidebarOpen { sidebarToggle.chatGlassControl() }
                            Spacer()
                            if !settingUp, detailsRoute != .sidebar, let activeBot { detailsButton(activeBot).chatGlassControl() }
                        }
                        .padding(.leading, 6)
                        .padding(.trailing, 18)
                        .frame(height: 48)
                    }
                    .frame(height: 54, alignment: .bottom)
                    .padding(.top, 2)
                    if let active = tabs.active, !settingUp {
                        SessionTabBar(active: active) { openTab(active.botID, $0) }
                    }
                }
            }
            .background(SkiffTheme.canvas.ignoresSafeArea())
            .foregroundStyle(SkiffTheme.ink)
    }

    private func conversationList(_ activeBot: Bot?) -> some View {
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                sidebarToggle
                Text(p.text("对话", "Chats"))
                    .font(.headline)
                    .lineLimit(1)
                    .accessibilityIdentifier("skiff-workspace-title")
                Spacer(minLength: 4)
                if !state.isHydratingWorkspace {
                    TabletBarButton(symbol: "plus", label: p.text("新建派派", "New Pai")) {
                        state.newRecord = .member
                    }
                    .disabled(state.busy)
                    .accessibilityIdentifier("skiff-add-member")
                }
            }
            .padding(.leading, 6)
            .padding(.trailing, 6)
            .frame(height: 48)
            WorkspaceList(area: .bots, selected: activeBot?.id,
                          selectedSession: tabs.active?.sessionID, select: openTab,
                          embeddedSidebar: true)
        }
        .frame(width: layout.listWidth)
        .foregroundStyle(SkiffTheme.ink)
    }

    private var sidebarToggle: some View {
        TabletBarButton(symbol: "sidebar.left",
                       label: sidebarOpen ? p.text("收起左侧栏", "Collapse sidebar") : p.text("展开左侧栏", "Expand sidebar")) {
            tabletChat.willReflow()
            sidebarOpen.toggle()
        }
        .accessibilityIdentifier("skiff-toggle-sidebar")
    }

    private var tabletNodesArea: some View {
        let selected = nodePath.last.flatMap { destination in
            state.deviceWorkspace.listedDevices.first { $0.id == destination.id }
        } ?? state.deviceWorkspace.nodesByName(p).first
        return HStack(spacing: 0) {
            VStack(spacing: 0) {
                TabletSidebarHeader(leading: {
                    Text(Area.nodes.label(p))
                        .font(.headline)
                        .foregroundStyle(SkiffTheme.ink)
                }, trailing: {
                    if selected != nil {
                        TabletBarButton(symbol: "plus", label: p.text("添加设备", "Add device")) {
                            state.newRecord = .device
                        }
                    }
                })
                WorkspaceList(area: .nodes,
                              selected: selected?.id,
                              select: { id, _ in nodePath = [Destination(id: id, conversation: nil)] },
                              embeddedSidebar: true)
            }
            .modifier(TabletListPanel(width: sidebarWidth))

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
                    TabletBarButton(symbol: "plus", label: p.text("添加技能", "Add skill")) {
                        state.newRecord = .skill
                    }
                    .disabled(state.busy)
                    .accessibilityIdentifier("skiff-add-skill")
                })
                WorkspaceList(area: .skills,
                              selected: skillSelection,
                              select: { id, _ in skillSelection = id },
                              embeddedSidebar: true)
            }
            .modifier(TabletListPanel(width: sidebarWidth))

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

    // MARK: - iPhone Minimal Shell

    private var phoneShell: some View {
        let selection = Binding(get: { area.phoneTab }, set: { area = $0 })
        return TabView(selection: selection) {
            ForEach(Area.phoneTabs) { tab in
                phoneStack(tab)
                    .tabItem {
                        if tab == .notifications, state.hasPendingNotifications {
                            Label { Text(tab.label(p)) } icon: { Image(uiImage: notificationIcon) }
                                .accessibilityIdentifier("skiff-phone-tab-notifications")
                                .accessibilityValue(p.text("有待处理通知", "Pending notifications"))
                        } else {
                            Label(tab.label(p), image: tab.icon.rawValue)
                                .accessibilityIdentifier("skiff-phone-tab-" + tab.rawValue)
                        }
                    }
                    .tag(tab)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .background {
            Button {
                if phoneSearch { phoneSearch = false }
                else { state.showsGlobalSearch = true }
            } label: { EmptyView() }
            .keyboardShortcut("k", modifiers: .command)
            .accessibilityHidden(true)
        }
    }

    // Native tab items accept a single image. Bake the dot into that image so it
    // follows the system tab in compact layouts, including the floating iOS 26 bar.
    private var notificationIcon: UIImage {
        let ink = area == .notifications ? UIColor.tintColor : .secondaryLabel
        return UIGraphicsImageRenderer(size: CGSize(width: 24, height: 24)).image { context in
            UIImage(named: NavigationIcon.notifications.rawValue)?.withTintColor(ink).draw(at: .zero)
            context.cgContext.setFillColor(UIColor(SkiffTheme.statusComplete).cgColor)
            context.cgContext.fillEllipse(in: CGRect(x: 16, y: 0, width: 7, height: 7))
        }.withRenderingMode(.alwaysOriginal)
    }

    private var taskList: some View {
        TaskListView(list: $tasks).id(state.workspace.account?.user_id)
    }

    // The same area is a rail destination or a child of Me, depending on the window.
    private var profileSection: Binding<Area?> {
        Binding(get: { area.phoneTab == .me && area != .me ? area : nil }, set: {
            if area.phoneTab == .me { area = $0 ?? .me }
        })
    }

    @ViewBuilder private func phoneStack(_ tab: Area) -> some View {
        switch tab {
        case .nodes:
            NavigationStack(path: $nodePath) {
                WorkspaceList(area: .nodes, botPath: $nodePath)
            }
        case .notifications:
            NavigationStack { NotificationList() }
        case .me:
            NavigationStack(path: $profilePath) {
                ProfileView(secondaryNavigation: true, section: profileSection)
                    .navigationDestination(item: profileSection) { section in
                        switch section {
                        case .tasks: taskList.toolbar(.hidden, for: .tabBar)
                        case .skills: WorkspaceList(area: .skills, isRoot: false)
                        case .mcp: MCPServersView().id(state.workspace.account?.user_id)
                        case .schedules: SchedulesView()
                        default: EmptyView()
                        }
                    }
            }
        default:
            NavigationStack(path: $botPath) {
                WorkspaceList(area: .bots, botPath: $botPath)
                    .navigationDestination(isPresented: $phoneSearch) {
                        GlobalSearchContent(search: $search, embedded: true, onOpen: openSearchTarget)
                            .toolbar(.hidden, for: .tabBar)
                            .navigationDestination(item: $phoneHit) { target in
                                if case .conversation(let bot, let session, _) = target {
                                    WorkspaceDetail(area: .bots, id: bot, requestedSession: session)
                                        .toolbar(.hidden, for: .tabBar)
                                }
                            }
                    }
            }
        }
    }

    private func openSearchTarget() {
        guard let target = pendingSearchTarget else { return }
        pendingSearchTarget = nil
        openSearchTarget(target)
    }

    private func openSearchTarget(_ target: SearchTarget) {
        state.searchMessageJump = nil
        switch target {
        case .conversation(let botID, let sessionID, let messageID):
            state.searchMessageJump = messageID.map { .init(sessionID: sessionID, messageID: $0) }
            if isTablet { area = .bots; openTab(botID, sessionID) }
        case .task: return
        }
        if !isTablet { phoneHit = target }
    }

    private func openTab(_ botID: String, _ sessionID: String?) {
        if tabs.lastBotID != botID {
            tabs.select(botID: botID)
        }
        if state.hosts?.baseline?.bots[botID]?.needsSetup == true {
            memberDetails = nil
            return
        }
        guard let sessionID = sessionID ?? state.initialChat(for: botID) else { return }
        let tab = SessionTab(botID: botID, sessionID: sessionID)
        guard validTabs(includingArchived: true).contains(tab) else { return }
        guard tabs.active != tab else { return }
        state.revealConversation(sessionID)
        tabs.open(tab, temporary: state.newChatDraft(for: sessionID) != nil || state.chatConversation(sessionID)?.archived == true)
    }
}

// These split-pane headers sit outside the navigation bar, so the label owns the hit area.
struct TabletBarButton: View {
    let symbol: String
    let label: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Label(label, systemImage: symbol)
                .labelStyle(.iconOnly)
                .frame(minWidth: 44, minHeight: 44)
                .contentShape(Rectangle())
        }
    }
}

// MARK: - iPad Left Icon Rail

private struct TabletIconRail: View {
    let width: CGFloat
    @EnvironmentObject private var p: Preferences
    @Binding var area: Area
    @Binding var focus: TabletFocus?

    @EnvironmentObject private var state: AppState
    @State private var menuHeight: CGFloat = 0
    @State private var pendingClose: Task<Void, Never>?

    var body: some View {
        GeometryReader { proxy in
            ZStack(alignment: .bottomLeading) {
                if let focus, !focus.detail {
                    Button { self.focus = nil } label: {
                        Color.clear.contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .keyboardShortcut(.cancelAction)
                    .accessibilityLabel(p.text("关闭菜单", "Close menu"))
                    let bottom: CGFloat = focus == .notifications ? 64 : 12
                    ScrollView {
                        menu(notifications: focus == .notifications)
                            .padding(6)
                            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { menuHeight = $0 }
                    }
                    .scrollBounceBehavior(.basedOnSize)
                    .frame(width: focus == .notifications ? 300 : 232,
                           height: min(menuHeight, max(44, proxy.size.height - bottom - 8)))
                    .skiffFloating()
                    .padding(.leading, 6)
                    .contentShape(Rectangle())
                    .onHover { hover(focus, inside: $0) }
                    .accessibilityAction(.escape) { self.focus = nil }
                    .padding(.leading, width - 6)
                    .padding(.bottom, bottom)
                }
                // A docked keyboard can leave less space than the icon stack needs.
                ScrollView {
                    column.frame(maxWidth: .infinity, minHeight: proxy.size.height)
                }
                .scrollBounceBehavior(.basedOnSize)
                .scrollIndicators(.hidden)
                .frame(width: width)
            }
        }
        .sheet(item: Binding(get: { focus?.detail == true ? focus : nil }, set: { focus = $0 })) { item in
            if #available(iOS 18, *) {
                detail(item).presentationSizing(SettingsPresentation(compact: item == .settings))
            } else {
                detail(item)
            }
        }
    }

    // Let a pointer travel diagonally from either trigger into its menu.
    private func hover(_ target: TabletFocus, inside: Bool) {
        guard focus?.detail != true else { return }
        if inside {
            pendingClose?.cancel()
            focus = target
        } else if focus == target {
            pendingClose?.cancel()
            pendingClose = Task {
                try? await Task.sleep(for: .milliseconds(320))
                if !Task.isCancelled, focus == target { focus = nil }
            }
        }
    }

    @ViewBuilder private func detail(_ item: TabletFocus) -> some View {
        switch item {
        case .notice(let selection): NotificationCenterSheet(selection: selection)
        case .account: AccountCenterView(sheet: true).skiffSheetNavigation()
        case .settings:
            TabletSettingsView()
                .toolbar {
                    ToolbarItem(placement: .topBarTrailing) {
                        SkiffSheetButton(.close) { focus = nil }
                            .keyboardShortcut(.cancelAction)
                            .accessibilityIdentifier("skiff-rail-close")
                    }
                }
                .skiffSheetNavigation()
                .preferredColorScheme(p.appearance.scheme)
        default: EmptyView()
        }
    }

    private var column: some View {
        VStack(spacing: 8) {
            Group {
                GlobalSearchButton(railStyle: true)
                    .padding(.top, 14)
                ForEach(Area.tabletAreas) { entry in
                    let active = area == entry
                    Button { area = entry } label: {
                        let icon = entry.icon.image(size: 22)
                        icon
                            .overlay {
                                // Thicken the shared SVG template only on the selected rail item.
                                if active {
                                    icon.offset(x: 0.5)
                                    icon.offset(y: 0.5)
                                }
                            }
                            .foregroundStyle(active ? SkiffTheme.tabletRailSelectedInk : SkiffTheme.muted)
                            .frame(width: 40, height: 40)
                            .background(active ? SkiffTheme.tabletRailSelection : Color.clear,
                                        in: RoundedRectangle(cornerRadius: SkiffTheme.radiusLG, style: .continuous))
                            .frame(width: 44, height: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(entry.label(p))
                    .accessibilityAddTraits(active ? .isSelected : [])
                    .accessibilityIdentifier("skiff-rail-" + entry.rawValue)
                }
            }
            .allowsHitTesting(focus == nil)
            Spacer(minLength: 8)
            NotificationBell { focus = focus == .notifications ? nil : .notifications }
                .onHover { hover(.notifications, inside: $0) }
            Button { focus = focus == .me ? nil : .me } label: {
                UserAvatarView(size: 32, identifierPrefix: "skiff-tablet-rail-avatar", fallbackIcon: .me)
                    .frame(width: 44, height: 44).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(Area.me.label(p))
            .accessibilityIdentifier("skiff-tablet-user-menu")
            .onHover { hover(.me, inside: $0) }
        }
        .padding(.bottom, 12)
    }

    private func menu(notifications: Bool) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            if notifications {
                if let release = state.appUpdate?.latest {
                    item(.notice(.update), title: release.title(chinese: p.chinese))
                }
                ForEach(state.pendingNotifications) { notice in
                    item(.notice(.notice(notice.id)), title: notice.displayTitle(chinese: p.chinese),
                         date: Conversation.parseDate(notice.updated_at))
                        .accessibilityIdentifier("skiff-rail-notice")
                }
                if !state.hasPendingNotifications {
                    RiverEmptyState(scene: .drift, title: p.text("暂无待处理通知", "No pending notifications"))
                        .frame(height: 224)
                        .accessibilityIdentifier("skiff-notifications-empty")
                }
            } else {
                item(.account, title: p.text("账号", "Account"), symbol: "person")
                    .accessibilityIdentifier("skiff-account-center")
                item(.settings, title: p.text("设置", "Settings"), symbol: "gearshape")
            }
        }
        .font(.body)
        .buttonStyle(.plain)
        .recoveringRead(id: notifications) {
            if notifications, let error = await state.refreshNotifications() { throw error }
            return true
        }
    }

    private func item(_ target: TabletFocus, title: String, symbol: String? = nil, date: Date? = nil) -> some View {
        Button { focus = target } label: {
            VStack(alignment: .leading, spacing: 3) {
                if let symbol { Label(title, systemImage: symbol) }
                else { Text(title).lineLimit(2) }
                if let date {
                    Text(date, format: .dateTime.month().day().hour().minute())
                        .font(.caption).foregroundStyle(SkiffTheme.muted)
                }
            }
            .foregroundStyle(SkiffTheme.ink)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .padding(.horizontal, 10)
            .contentShape(Rectangle())
        }
        .hoverEffect(.highlight)
    }
}

private enum TabletFocus: Hashable, Identifiable {
    case me, notifications, account, settings, notice(NotificationSelection)

    var id: Self { self }
    var detail: Bool { self != .me && self != .notifications }
}

@available(iOS 18, *)
private struct SettingsPresentation: PresentationSizing {
    let compact: Bool
    func proposedSize(for root: PresentationSizingRoot, context: PresentationSizingContext) -> ProposedViewSize {
        compact ? ProposedViewSize(width: 480, height: 580) : ProposedViewSize(width: 560, height: 680)
    }
}

// MARK: - iPad Chat Workspace

// Present conversation actions from the currently visible navigation stack.
private struct ConversationPrompts: ViewModifier {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let enabled: Bool

    func body(content: Content) -> some View {
        content
            .modifier(MemberDeletionPrompt(enabled: enabled))
            .sheet(item: Binding(get: { enabled ? state.titleEdit : nil }, set: { if enabled { state.titleEdit = $0 } })) { edit in
                SessionTitleEditor(edit: edit)
            }
            .alert(state.sessionCleanup?.deleting == true ? p.text("删除话题？", "Delete topic?") : p.text("清空聊天记录？", "Clear chat history?"),
                   isPresented: Binding(get: { enabled && state.sessionCleanup != nil }, set: { shown in
                       if enabled && !shown { Task { @MainActor in state.sessionCleanup = nil } }
                   }),
                   presenting: state.sessionCleanup) { request in
                Button(request.deleting ? p.text("删除话题", "Delete topic") : p.text("清空记录", "Clear history"), role: .destructive) {
                    Task { await state.confirmSessionCleanup(request) }
                }
                Button(p.text("取消", "Cancel"), role: .cancel) {}
            } message: { request in
                Text(state.cleanupMessage(request))
            }
    }
}

struct PaiDetailsEditing: PreferenceKey {
    static let defaultValue = false
    static func reduce(value: inout Bool, nextValue: () -> Bool) {
        value = nextValue() || value
    }
}

extension View {
    // Several levels can own sheets. A parent without a sheet must not
    // overwrite a nested editor's preference.
    func paiDetailsEditing(_ editing: Bool) -> some View {
        transformPreference(PaiDetailsEditing.self) { $0 = $0 || editing }
    }
}

@Observable final class PaiDetailsPage {
    var information: Bool
    var archived = false
    init(information: Bool = true) { self.information = information }
}

struct PaiDetailsTarget: Identifiable {
    let botID: String
    var sessionID: String?
    let page = PaiDetailsPage()
    var id: String { botID }
}

// UIKit adapts a sheet using its presentation container, not the content's
// SwiftUI size class. Only the modal's own container may opt into a form sheet.
private struct PaiDetailsContainer: UIViewControllerRepresentable {
    let placement: PaiDetailsPlacement

    final class Controller: UIViewController {
        var placement: PaiDetailsPlacement = .bottom
        private weak var adjusted: UIView?

        override func viewWillLayoutSubviews() {
            super.viewWillLayoutSubviews()
            apply()
        }

        func apply() {
            var ancestor = parent
            while let host = ancestor {
                defer { ancestor = host.parent }
                guard let presenter = host.presentingViewController,
                      presenter.presentedViewController === host,
                      let container = host.sheetPresentationController?.containerView,
                      let window = container.window else { continue }
                let isolated = container !== window && view.isDescendant(of: container)
                    && presenter.viewIfLoaded?.isDescendant(of: container) == false
                let compact = window.traitCollection.horizontalSizeClass == .compact
                guard placement.needsRegularContainer(compactWindow: compact, isolated: isolated) else {
                    restore()
                    return
                }
                guard container !== adjusted else { return }
                restore()
                guard !container.traitOverrides.contains(UITraitHorizontalSizeClass.self) else { return }
                adjusted = container
                container.traitOverrides.horizontalSizeClass = .regular
                return
            }
        }

        func restore() {
            adjusted?.traitOverrides.remove(UITraitHorizontalSizeClass.self)
            adjusted = nil
        }
    }

    func makeUIViewController(context: Context) -> Controller { Controller() }
    func updateUIViewController(_ controller: Controller, context: Context) {
        controller.placement = placement
        controller.apply()
    }
    static func dismantleUIViewController(_ controller: Controller, coordinator: ()) { controller.restore() }
}

struct PaiDetailsSheet: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    let bot: Bot
    let session: String?
    let columns: Bool
    var page: PaiDetailsPage? = nil
    let choose: (String) -> Void

    var body: some View {
        BotPanel(bot: bot, selectedSession: session, choose: choose, page: page)
            .navigationTitle(p.text("派派详情", "Pai Details"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    SkiffSheetButton(.close) { dismiss() }
                        .accessibilityIdentifier("skiff-close-pai-details")
                }
            }
            .skiffSheetNavigation(background: ProfileStyle.canvas)
            .modifier(ConversationPrompts(enabled: true))
            .presentationDetents(columns ? [.large] : [.fraction(0.72), .large])
            .presentationDragIndicator(columns ? .hidden : .visible)
            .presentationCompactAdaptation(.sheet)
    }
}

struct TabletChatWorkspace: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Binding var tabs: SessionTabs
    let activeBot: Bot?

    var body: some View {
        Group {
            if state.isHydratingWorkspace {
                WorkspaceUnavailable()
            } else if state.workspace.bots.isEmpty {
                PaiEmptyView()
            } else if let bot = activeBot, state.hosts?.baseline?.bots[bot.id]?.needsSetup == true {
                PaiSetupStatus(bot: bot)
            } else if activeBot == nil {
                RiverEmptyState(scene: .call, title: p.text("选择一个派派", "Select a Pai"))
            } else if let active = tabs.active, let bot = activeBot {
                // Keep task details inside the active conversation pane.
                NavigationStack {
                    BotChat(bot: bot, requestedSession: active.sessionID, showsConversationToolbar: false, openTopic: { id in
                        guard tabs.active == active else { return }
                        tabs.open(SessionTab(botID: bot.id, sessionID: id))
                    })
                }
                .id(active)
            } else {
                if let bot = activeBot {
                    MainSessionLoader(bot: bot.id) { id in
                        if tabs.active == nil { tabs.open(SessionTab(botID: bot.id, sessionID: id)) }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(SkiffTheme.canvas)
    }
}

extension EnvironmentValues {
    @Entry var workbenchTabs: Binding<SessionTabs>?
    @Entry var workbenchGap: CGFloat = 0
    @Entry var workbenchDetails: Binding<PaiDetailsTarget?>?
    @Entry var chatObscured = false
}

struct SessionTabBar: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.workbenchTabs) private var shared
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @State private var local = SessionTabs()
    let active: SessionTab
    let choose: (String) -> Void

    private var tabs: Binding<SessionTabs> { shared ?? $local }
    private var main: SessionTab? {
        state.mainSession(active.botID).map { SessionTab(botID: active.botID, sessionID: $0.id) }
    }

    var body: some View {
        let main = self.main
        let topics = tabs.wrappedValue.entries.filter {
            $0.botID == active.botID && $0 != main && ($0 == active || state.chatConversation($0.id)?.archived != true)
        }
        VStack(spacing: 0) {
            if let source = state.chatConversation(active.id)?.channelLabel(p) {
                Text(source).font(.caption).foregroundStyle(SkiffTheme.muted).lineLimit(1)
            }
            if let main, !topics.isEmpty {
                HStack(spacing: 3) {
                    tab(main, title: p.text("主会话", "Main"), fixed: true)
                        .fixedSize(horizontal: true, vertical: false)
                    ViewThatFits(in: .horizontal) {
                        topicButtons(topics, width: 200)
                            .fixedSize(horizontal: true, vertical: false)
                        GeometryReader { pane in
                            ScrollViewReader { proxy in
                                ScrollView(.horizontal, showsIndicators: false) {
                                    topicButtons(topics, width: min(200, pane.size.width))
                                }
                                .onChange(of: topics.contains(active) ? active : nil, initial: true) { _, id in
                                    if let id { proxy.scrollTo(id) }
                                }
                                .onChange(of: pane.size.width) { proxy.scrollTo(active) }
                            }
                        }
                    }
                }
                .padding(.horizontal, 8)
                .frame(height: 44)
            }
        }
        .frame(maxWidth: .infinity)
        .onChange(of: active, initial: true) {
            if tabs.wrappedValue.active != active {
                tabs.wrappedValue.open(active, temporary: state.chatConversation(active.id)?.archived == true)
            }
            seed()
        }
        .onChange(of: main) { seed() }
        .onChange(of: state.topics.recent[active.botID] != nil) { seed() }
    }

    private func seed() {
        guard let main else { return }
        tabs.wrappedValue.seed(main: main, recent: state.topics.recent[active.botID].map { _ in
            state.recentTopics(active.botID).map { SessionTab(botID: active.botID, sessionID: $0.id) }
        })
    }

    private func topicButtons(_ topics: [SessionTab], width: CGFloat) -> some View {
        HStack(spacing: 3) {
            ForEach(topics) { entry in
                if let row = state.chatConversation(entry.id), row.botID == entry.botID {
                    tab(entry, title: row.displayTitle(chinese: p.chinese), fixed: false)
                        .frame(maxWidth: width)
                        .id(entry)
                }
            }
        }
    }

    @ViewBuilder private func tab(_ entry: SessionTab, title: String, fixed: Bool) -> some View {
        let selected = active == entry
        let button = Button { if !selected { choose(entry.id) } } label: {
            Text(title)
                .font(.footnote.weight(selected ? .semibold : .regular))
                .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                .foregroundStyle(selected ? SkiffTheme.tabInk : SkiffTheme.inkMuted)
                .lineLimit(1)
                .padding(.horizontal, 10)
                .frame(minWidth: 44, minHeight: 32)
                .background {
                    // ChatEdge already blurs the moving pixels behind every tab.
                    let shape = RoundedRectangle(cornerRadius: 7)
                    let tint = selected ? SkiffTheme.tabSelected : SkiffTheme.tabTint
                    shape.fill(reduceTransparency ? (selected ? SkiffTheme.selectionBg : SkiffTheme.card) : tint)
                        .shadow(color: .black.opacity(0.08), radius: 1, y: 1)
                        .overlay(shape.strokeBorder(
                            LinearGradient(colors: [SkiffTheme.tabHighlight, SkiffTheme.hairlineBorder, SkiffTheme.tabHighlight.opacity(0.35)],
                                           startPoint: .topLeading, endPoint: .bottomTrailing), lineWidth: 1))
                }
                .padding(.bottom, 4)
                .frame(minHeight: 44)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(title)
        .accessibilityAddTraits(selected ? .isSelected : [])
        .accessibilityIdentifier("skiff-tablet-tab-" + entry.id)
        if fixed { button }
        else {
            button.contextMenu { actions(entry) }.accessibilityActions { actions(entry) }
        }
    }

    @ViewBuilder private func actions(_ entry: SessionTab) -> some View {
        SessionTitleAction(id: entry.id)
        Button(p.text("关闭标签", "Close tab"), systemImage: "xmark") {
            let selected = tabs.wrappedValue.active == entry
            tabs.wrappedValue.close(entry)
            if selected, let next = tabs.wrappedValue.active { choose(next.id) }
        }
        .accessibilityIdentifier("skiff-close-session-" + entry.id)
    }
}

enum ProfileRoute: Hashable { case account, privacy }

// MARK: - iPhone "Me" Aggregated Page

struct ProfileView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @Environment(\.horizontalSizeClass) private var size
    var secondaryNavigation: Bool
    var section: Binding<Area?> = .constant(nil)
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
                    state.hostExtensions.view(.accountExtensions)

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("扩展", "Extensions")).padding(.horizontal, 10)
                        ProfileGroup {
                            sectionRow(.tasks)
                                .accessibilityIdentifier("skiff-profile-tasks")
                            ProfileSeparator(inset: 47)
                            sectionRow(.skills)
                                .accessibilityIdentifier("skiff-profile-skills")
                            ProfileSeparator(inset: 47)
                            sectionRow(.mcp)
                                .accessibilityIdentifier("skiff-mcp")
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
                            AboutEntry()
                            NavigationLink(value: ProfileRoute.privacy) {
                                SkiffSurfaceRow(title: p.text("隐私政策", "Privacy Policy"), chevron: true, leading: {
                                    Image(systemName: "hand.raised")
                                        .font(.system(size: 15, weight: .medium))
                                        .foregroundStyle(SkiffTheme.muted)
                                        .frame(width: 22)
                                })
                            }
                            .buttonStyle(.plain)
                        }
                    }
                }
                .padding(.horizontal, 15).padding(.vertical, 8)
            }
        }
        .navigationTitle(p.text("我的", "Me"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !secondaryNavigation {
                ToolbarItem(placement: .topBarTrailing) {
                    SkiffSheetButton(.close) { dismiss() }
                }
            }
        }
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .navigationDestination(for: SettingsRoute.self) { _ in UpdateSettingsView().toolbar(.hidden, for: .tabBar) }
        .navigationDestination(for: ProfileRoute.self) { route in
            Group {
                switch route {
                case .account: AccountCenterView()
                case .privacy: PrivacyPolicyView()
                }
            }.toolbar(.hidden, for: .tabBar)
        }
        .sheet(isPresented: $accountSheet) {
            AccountCenterView(sheet: true).skiffSheetNavigation()
                .presentationDetents([.large])
        }
    }

    private func sectionRow(_ area: Area) -> some View {
        Button { section.wrappedValue = area } label: {
            SkiffSurfaceRow(title: area.label(p), chevron: true) {
                area.icon.image(size: 17).foregroundStyle(SkiffTheme.muted).frame(width: 22)
            } trailing: {
                if area == .tasks, state.workspace.tasks.contains(where: TaskFilter.needsYou.includes) {
                    Text(TaskFilter.needsYou.label(p)).font(.footnote).foregroundStyle(SkiffTheme.statusAttention)
                }
            }
        }
        .buttonStyle(.plain)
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

private extension Language {
    @MainActor func label(_ p: Preferences) -> String {
        switch self {
        case .system: p.text("跟随系统", "System")
        case .zh: "简体中文"
        case .en: "English"
        }
    }

    var aliases: String {
        switch self {
        case .system: "跟随系统 system"
        case .zh: "zh Chinese 中文"
        case .en: "en 英语 英文"
        }
    }
}

struct PreferenceRows: View {
    @EnvironmentObject private var p: Preferences
    private var appearanceLabel: String {
        switch p.appearance {
        case .system: p.text("跟随系统", "System")
        case .light: p.text("浅色", "Light")
        case .dark: p.text("深色", "Dark")
        }
    }

    private func row(_ title: String, _ symbol: String, _ summary: String) -> some View {
        SkiffSurfaceRow(title: title, chevron: true) {
            Image(systemName: symbol).foregroundStyle(SkiffTheme.muted).frame(width: 22)
        } trailing: {
            Text(summary).font(.footnote).foregroundStyle(SkiffTheme.muted).multilineTextAlignment(.trailing)
        }
    }

    var body: some View {
        ProfileGroup {
            NavigationLink {
                LanguageSettingsView().toolbar(.hidden, for: .tabBar)
            } label: {
                row(p.text("语言", "Language"), "globe", p.language.label(p))
            }.accessibilityIdentifier("skiff-language")
            ProfileSeparator(inset: 47)
            NavigationLink {
                AppearanceSettingsView().toolbar(.hidden, for: .tabBar)
            } label: {
                row(p.text("外观与字号", "Appearance and text size"), "circle.lefthalf.filled",
                    appearanceLabel + " · " + p.sizeLabels[p.messageSize])
            }.accessibilityIdentifier("skiff-appearance")
        }.buttonStyle(.plain)
    }
}

private struct LanguageSettingsView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var query = ""

    var body: some View {
        let term = query.trimmingCharacters(in: .whitespacesAndNewlines)
        let matches = Language.allCases.filter { term.isEmpty || ($0.label(p) + " " + $0.aliases).localizedCaseInsensitiveContains(term) }
        ScrollView {
            VStack(spacing: 16) {
                if matches.isEmpty { Text(p.text("未找到语言", "No languages found")).foregroundStyle(SkiffTheme.muted) }
                ForEach([true, false], id: \.self) { system in
                    let group = matches.filter { ($0 == .system) == system }
                    if !group.isEmpty {
                        ProfileGroup {
                            ForEach(group, id: \.self) { language in
                                if language != group.first { ProfileSeparator() }
                                Button {
                                    guard p.language != language else { return }
                                    Task { await state.changeRegion(.language(language)) }
                                } label: {
                                    HStack {
                                        Text(language.label(p)).foregroundStyle(SkiffTheme.ink)
                                        Spacer()
                                        if p.language == language { Image(systemName: "checkmark").foregroundStyle(SkiffTheme.accentText) }
                                    }.padding(.horizontal, 15).frame(minHeight: 48).contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                                .disabled(state.savingRegion)
                                .accessibilityIdentifier("language-" + language.rawValue)
                                .accessibilityAddTraits(p.language == language ? .isSelected : [])
                            }
                        }
                    }
                }
            }.frame(maxWidth: 540).padding(16)
        }
        .frame(maxWidth: .infinity).background(ProfileStyle.canvas.ignoresSafeArea())
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: p.text("搜索语言", "Search languages"))
        .navigationTitle(p.text("语言", "Language"))
        .navigationBarTitleDisplayMode(.inline)
    }
}

private struct AppearanceSettingsView: View {
    @EnvironmentObject private var p: Preferences

    private func question(_ text: String) -> some View {
        Text(text).padding(.horizontal, 13).padding(.vertical, 8)
            .background(SkiffTheme.userBubble, in: UnevenRoundedRectangle(topLeadingRadius: 16, bottomLeadingRadius: 16,
                                                                          bottomTrailingRadius: 5, topTrailingRadius: 16))
            .frame(maxWidth: .infinity, alignment: .trailing)
    }

    private var sizeControl: some View {
        let last = p.sizeLabels.count - 1
        let title = p.text("消息字号", "Message text size")
        return VStack(spacing: 0) {
            HStack {
                Text(title)
                Spacer()
                Text(p.sizeLabels[p.messageSize]).font(.subheadline).foregroundStyle(SkiffTheme.muted)
            }.padding(.horizontal, 14).padding(.top, 12)
            HStack {
                Button { p.messageSize = max(0, p.messageSize - 1) } label: { Text("A").font(.footnote).frame(width: 44, height: 44) }
                    .accessibilityLabel(p.text("缩小字号", "Decrease text size")).disabled(p.messageSize == 0)
                Slider(value: Binding(get: { Double(p.messageSize) }, set: { p.messageSize = Int($0.rounded()) }),
                       in: 0...Double(last), step: 1)
                    .accessibilityLabel(title).accessibilityValue(p.sizeLabels[p.messageSize]).accessibilityIdentifier("skiff-size")
                Button { p.messageSize = min(last, p.messageSize + 1) } label: { Text("A").font(.title2).frame(width: 44, height: 44) }
                    .accessibilityLabel(p.text("放大字号", "Increase text size")).disabled(p.messageSize == last)
            }.buttonStyle(.plain)
        }.padding(.bottom, 6)
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                VStack(alignment: .leading, spacing: 14) {
                    Text(p.text("今天 16:20", "Today 16:20")).font(.caption).foregroundStyle(SkiffTheme.muted).frame(maxWidth: .infinity)
                    question(p.text("傍晚去哪儿散步？", "Where should we walk tonight?"))
                    Text(p.text("去河边吧，吹吹晚风。", "By the river, for the evening breeze."))
                    question(p.text("从哪儿出发好？", "Where should we start?"))
                    Text(p.text("从老桥沿河走到码头，正好能看日落。", "Walk from the old bridge to the pier. We’ll catch the sunset."))
                }
                .font(.system(size: 15 * p.messageScale))
                .padding(16).background(SkiffTheme.canvas, in: RoundedRectangle(cornerRadius: 18))
                ProfileGroup {
                    ViewThatFits(in: .horizontal) {
                        HStack {
                            Text(p.text("外观", "Appearance")).fixedSize()
                            Spacer()
                            AppearancePicker().pickerStyle(.segmented).fixedSize()
                        }
                        AppearancePicker().pickerStyle(.segmented)
                    }.padding(14)
                    ProfileSeparator()
                    sizeControl
                }
                Text(p.text("字号仅影响聊天消息。", "Text size only affects chat messages."))
                    .font(.footnote).foregroundStyle(SkiffTheme.muted).padding(.horizontal, 14)
            }.foregroundStyle(SkiffTheme.ink).frame(maxWidth: 540).padding(16)
        }
        .frame(maxWidth: .infinity).background(ProfileStyle.canvas.ignoresSafeArea())
        .navigationTitle(p.text("外观与字号", "Appearance and text size"))
        .navigationBarTitleDisplayMode(.inline)
    }
}

struct PhysicalDevicesEmptyState: View {
    var footer: AnyView?
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences

    var body: some View {
        let loading = state.isHydratingWorkspace && state.busy
        let unknown = !state.preview && state.hosts?.baseline == nil
        RiverEmptyState(scene: .crossing,
                        title: unknown ? (loading ? p.text("正在加载设备…", "Loading devices…") :
                            p.text("暂时无法获取设备", "Devices unavailable")) : p.text("暂无设备", "No devices yet"),
                        actionTitle: p.text("添加设备", "Add device"),
                        action: { state.newRecord = .device }, footer: footer)
    }
}

private enum SettingsRoute: Hashable { case updates }

private struct AboutEntry: View {
    @EnvironmentObject private var p: Preferences
    var body: some View {
        NavigationLink(value: SettingsRoute.updates) {
            SkiffSurfaceRow(title: p.text("派派协作", "PaiCo"), chevron: true) {
                Image(systemName: "info.circle").foregroundStyle(SkiffTheme.muted).frame(width: 22)
            } trailing: {
                Text(AppUpdate.version).font(.footnote).foregroundStyle(SkiffTheme.muted)
            }
        }.buttonStyle(.plain).accessibilityIdentifier("skiff-updates")
        ProfileSeparator(inset: 47)
    }
}

private struct TokenUsageCard: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences

    var body: some View {
        ProfileGroup {
            NavigationLink {
                TokenUsageView { days in
                    if state.preview { return TokenUsage(total_tokens: nil, bots: [], nodes: []) }
                    let query = HTTPClient.form(AppState.usageQuery(days: days))
                    return try await state.repository.get(Repository.base + "/me/token-usage?" + query)
                }.id(state.hosts?.account)
            } label: {
                SkiffSurfaceRow(title: p.text("Token 统计", "Token Usage"), chevron: true, leading: {
                    Image(systemName: "chart.bar").foregroundStyle(SkiffTheme.muted).frame(width: 22)
                })
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("skiff-token-usage")
        }
    }
}

struct TabletSettingsView: View {
    @EnvironmentObject private var p: Preferences

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("偏好设置", "Preferences")).padding(.horizontal, 10)
                        PreferenceRows()
                    }

                    VStack(alignment: .leading, spacing: 8) {
                        SkiffSectionHeader(p.text("关于", "About")).padding(.horizontal, 10)
                        ProfileGroup {
                            AboutEntry()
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
                        }
                    }
                }
                .padding(24)
                .frame(maxWidth: 560)
                .frame(maxWidth: .infinity)
            }
        }
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .navigationDestination(for: SettingsRoute.self) { _ in UpdateSettingsView() }
        .navigationTitle(p.text("设置", "Settings"))
        .navigationBarTitleDisplayMode(.inline)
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
                    AdditionalPrivacySettings()
                    policy("适用范围", "Scope", "本政策说明派派协作客户端如何处理你的账号、工作台和设备数据。", "This policy explains how the PaiCo client handles your account, workspace and device data.")
                    policy("账号与身份", "Account and identity", "登录使用邮箱或短信验证码。登录凭据存储于系统钥匙串，用于验证身份及保持登录。", "Sign-in uses an email or SMS verification code. Credentials are stored in the system Keychain to verify your identity and keep you signed in.")
                    policy("工作台数据", "Workspace data", "派派、会话、消息、附件、技能和连接器配置由服务端保存及同步。使用模型、设备或连接器功能时，相关内容会按你的操作提供给相应服务。", "Pais, conversations, messages, attachments, skills and connector settings are stored and synchronized by the service. When you use a model, device or connector, relevant content is sent to that service according to your actions.")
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
