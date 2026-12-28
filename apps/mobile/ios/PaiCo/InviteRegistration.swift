import AuthenticationServices
import SwiftUI

extension Gateway {
    func inviteLink(_ code: String) -> String {
        origin + "/?invite=" + HTTPClient.segment(code)
    }
}

extension AppState {
    var invitePrefill: String? {
        guard let inviteHint, inviteHint.expiry > .now else { return nil }
        return inviteHint.code
    }

    // An incoming link can suggest a code, never an identity or a pending ticket.
    func acceptInvite(_ url: URL) -> Bool {
        guard !signedIn, registration == nil, var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              parts.user == nil, parts.password == nil, parts.fragment == nil,
              let items = parts.queryItems?.filter({ $0.name == "invite" }), items.count == 1,
              let value = items.first?.value, value.utf8.count <= 128 else { return false }
        let deep = parts.scheme == "skiff" && parts.host == "login" && parts.port == nil && ["", "/"].contains(parts.path)
        let path = parts.path
        parts.path = ""
        parts.query = nil
        let web = parts.string == gateway.origin && ["", "/", "/login", "/login/"].contains(path)
        let code = InviteRegistration.normalize(value.replacingOccurrences(of: "+", with: " "))
        guard deep || web, !code.isEmpty else { return false }
        inviteHint = (code, .now.addingTimeInterval(600))
        return true
    }
}

@MainActor @Observable final class InviteRegistration: Identifiable {
    enum Failure { case invalidCode, expired, changed, unavailable }
    let pending: AuthService.PendingInvite
    var code: String
    var failure: Failure?
    var retryAt = Date.distantPast
    var restart: Bool { failure == .expired || failure == .changed }
    var canSubmit: Bool { !restart && retryAt <= .now && pending.expiresAt > .now && !Self.normalize(code).isEmpty }

    init(_ pending: AuthService.PendingInvite, code: String) {
        self.pending = pending
        self.code = code
    }

    nonisolated static func normalize(_ raw: String) -> String {
        raw.filter { !$0.isWhitespace }.uppercased()
    }

    func reject(_ error: Error) {
        guard pending.expiresAt > .now else { failure = .expired; return }
        if let delay = (error as? SkiffError)?.retryAfter {
            retryAt = min(pending.expiresAt, .now.addingTimeInterval(Double(delay)))
            failure = nil
        } else if case SkiffError.http(let status, let reason) = error {
            switch IdentityHTTPFailure.decode(reason)?.error ?? reason {
            case "invalid_invite_code": failure = .invalidCode
            case "registration_mode_changed": failure = .changed
            default: failure = status >= 500 ? .unavailable : .expired
            }
        } else {
            failure = error is URLError ? .unavailable : .expired
        }
    }
}

struct InviteRegistrationSheet: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Bindable var form: InviteRegistration
    @FocusState private var focused: Bool

    var body: some View {
        CodeCountdown(deadline: form.retryAt) { remaining in
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    if !form.restart {
                        SkiffTextField(placeholder: p.text("邀请码", "Invite code"), text: $form.code, isFocused: focused)
                            .autocorrectionDisabled()
                            .keyboardType(.asciiCapable)
                            .textInputAutocapitalization(.characters)
                            .focused($focused)
                            .submitLabel(.done)
                            .onSubmit(submit)
                            .disabled(state.busy)
                            .accessibilityIdentifier("skiff-invite-input")
                            .onChange(of: form.code) { _, _ in
                                if !form.restart { form.failure = nil }
                            }
                    }
                    if let message = message(remaining) {
                        Text(message).font(.footnote)
                            .foregroundStyle(form.restart || remaining > 0 ? SkiffTheme.muted : SkiffTheme.danger)
                            .fixedSize(horizontal: false, vertical: true)
                            .accessibilityIdentifier("skiff-invite-feedback")
                    }
                    if form.restart {
                        Button(p.text("重新登录", "Sign in again")) { state.registration = nil }
                            .buttonStyle(SkiffSecondaryButtonStyle(compact: false))
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(20)
            }
            .navigationTitle(p.text("输入邀请码完成注册", "Finish registration"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    SkiffSheetButton(.cancel) { state.registration = nil }
                        .disabled(state.busy)
                        .accessibilityIdentifier("skiff-invite-cancel")
                }
                if !form.restart {
                    ToolbarItem(placement: .confirmationAction) {
                        SkiffSheetButton(.confirm(p.text("完成注册", "Finish registration")), busy: state.busy, action: submit)
                            .disabled(!form.canSubmit || state.busy)
                            .accessibilityIdentifier("skiff-invite-submit")
                    }
                }
            }
        }
        .skiffSheetNavigation()
        .interactiveDismissDisabled(state.busy)
        .presentationDetents([.height(224), .large])
        .task {
            focused = true
            do { try await Task.sleep(for: .seconds(max(0, form.pending.expiresAt.timeIntervalSinceNow))) } catch { return }
            if !form.restart { form.failure = .expired }
        }
    }

    private func submit() {
        guard form.canSubmit, !state.busy else { return }
        Task { await state.activateInvite() }
    }

    private func message(_ remaining: Int) -> String? {
        switch form.failure {
        case .invalidCode: p.text("邀请码无效或已用完，请核对后重试。", "Invalid or unavailable invite code. Check the code and try again.")
        case .expired: p.text("登录验证已过期，请重新登录。", "Verification expired. Sign in again.")
        case .changed: p.text("注册方式已更改，请重新登录。", "Registration has changed. Sign in again.")
        case .unavailable: p.text("暂时无法完成注册，请稍后重试。", "Couldn’t finish registration. Try again later.")
        case nil: remaining > 0 ? p.text("尝试次数过多，请 \(remaining) 秒后再试。", "Too many attempts. Try again in \(remaining)s.") : nil
        }
    }
}

struct ProviderLoginButton: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @Environment(\.authorizationController) private var controller
    @Environment(\.webAuthenticationSession) private var browser
    let provider: AuthService.Provider

    var body: some View {
        Button {
            Task { await state.signIn { try await signIn() } }
        } label: {
            Text(p.text("使用 \(provider.name) 登录", "Continue with \(provider.name)"))
                .frame(maxWidth: .infinity)
        }
        .buttonStyle(SkiffSecondaryButtonStyle(compact: false))
        .disabled(state.busy)
    }

    private func signIn() async throws -> AuthService.LoginResult {
        state.challengeIdentifier = ""
        if provider.type == "apple" {
            do {
                return try await state.auth.login(provider: provider.provider_id, identityToken: { nonce in
                    let request = ASAuthorizationAppleIDProvider().createRequest()
                    request.nonce = nonce
                    guard case .appleID(let apple) = try await controller.performRequest(request),
                          let data = apple.identityToken, let token = String(data: data, encoding: .utf8) else {
                        throw SkiffError.invalidCallback
                    }
                    return token
                })
            } catch ASAuthorizationError.canceled { throw CancellationError() }
            catch is ASAuthorizationError {
                // Deployments without native Apple sign-in can still use their configured web provider.
            }
        }
        do {
            return try await state.auth.login(provider: provider.provider_id, invite: state.invitePrefill, browser: { url in
                try await browser.authenticate(using: url, callbackURLScheme: "skiff", preferredBrowserSession: .ephemeral)
            })
        } catch ASWebAuthenticationSessionError.canceledLogin { throw CancellationError() }
    }
}
