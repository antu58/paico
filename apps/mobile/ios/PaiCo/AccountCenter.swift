import SwiftUI
import PhotosUI
import UIKit

struct IdentityPerson: Codable, Equatable {
    var id: String
    var name: String
    var email: String?
    var email_verified: Bool
    var phone: String?
    var phone_verified: Bool
    var verifiedKinds: [String] {
        [email_verified && !(email ?? "").isEmpty ? "email" : nil,
         phone_verified && !(phone ?? "").isEmpty ? "phone" : nil].compactMap { $0 }
    }
    func contact(_ kind: String) -> String? { kind == "email" ? email : phone }
    var verifiedContacts: [String] { verifiedKinds.compactMap(contact) }
}

struct PersonalAccessToken: Codable, Identifiable, Equatable {
    var id: String
    var name: String
    var token_prefix: String
    var expires_at: String?
    var last_used_at: String?
    var created_at: String
    var status: String
    var token: String? = nil
    var admin_enabled: Bool? = nil
}

struct AccountCodeReply: Codable {
    var id: String?
    var identifier: String?
    var retry_after: Int?
    var stage: String?
    var status: String?
}

struct PersonalInvites: Decodable {
    struct Code: Decodable {
        let code: String?
        let code_hint, status: String
        let active: Bool
    }
    struct Use: Decodable {
        let invited_user_id, used_at: String
    }
    let enabled: Bool
    let user_invite_quota, used_count, remaining_uses, offset, limit, total: Int
    let invite_code: Code?
    let uses: [Use]

    var visible: Bool { enabled || invite_code != nil || used_count > 0 }
    var canClaim: Bool { enabled && invite_code == nil }
    var shareableCode: String? {
        guard enabled, remaining_uses > 0, invite_code?.active == true else { return nil }
        return invite_code?.code
    }
}

enum AccountPATOperation: Equatable {
    case create(name: String, days: Int)
    case revoke(String)
}

@MainActor final class AccountCenterModel: ObservableObject {
    enum Sheet: Equatable {
        case create, reauthenticate, revealed
    }
    typealias Request = @MainActor (String, String, [String: Any]?) async throws -> Data
    private let request: Request
    private let updated: (IdentityPerson) -> Void
    @Published private(set) var person: IdentityPerson?
    @Published private(set) var tokens: [PersonalAccessToken] = []
    @Published private(set) var tokensLoaded = false
    @Published private(set) var invites: PersonalInvites?
    @Published private(set) var inviteBusy = false
    @Published var sheet: Sheet?
    @Published private(set) var pending: AccountPATOperation?
    @Published private(set) var revealedToken: String?
    @Published private(set) var codeDestination = ""
    @Published private(set) var retryAt = Date.distantPast
    @Published private(set) var busy = false
    @Published var error: Error?
    var showSaved: () -> Void = {}
    private static let patPath = "/api/me/personal-access-tokens"

    init(request: @escaping Request, updated: @escaping (IdentityPerson) -> Void = { _ in }) {
        self.request = request
        self.updated = updated
    }
    func read<T: Decodable>(_ type: T.Type, _ path: String, _ method: String = "GET", _ fields: [String: Any]? = nil) async throws -> T {
        try JSONDecoder().decode(type, from: await request(path, method, fields))
    }
    func raw(_ path: String, _ method: String, _ fields: [String: Any]? = nil) async throws {
        _ = try await request(path, method, fields)
    }
    func accept(_ person: IdentityPerson) {
        if self.person?.id != person.id { invites = nil }
        self.person = person
        updated(person)
    }
    @discardableResult
    func load() async -> Error? {
        guard !busy, sheet == nil else { return nil }
        do {
            let fresh = try await read(IdentityPerson.self, "/api/me")
            try Task.checkCancellation()
            guard !busy, sheet == nil else { return nil }
            accept(fresh)
            try await loadTokens()
            return nil
        } catch { return error }
    }
    private func loadTokens() async throws {
        struct Reply: Decodable { var personal_access_tokens: [PersonalAccessToken] }
        let fresh = try await read(Reply.self, Self.patPath).personal_access_tokens
        try Task.checkCancellation()
        tokens = fresh
        tokensLoaded = true
    }
    func loadInvites(offset: Int = 0, claim: Bool = false) async throws {
        guard !inviteBusy else { return }
        inviteBusy = true
        defer { inviteBusy = false }
        let owner = person?.id
        let path = "/api/me/invite-code?limit=5&offset=\(offset)"
        do {
            let page = try await read(PersonalInvites.self, path, claim ? "POST" : "GET")
            try Task.checkCancellation()
            guard owner == person?.id else { return }
            invites = page.visible ? page : nil
        } catch SkiffError.http(let status, let reason) where [401, 403, 404].contains(status) {
            invites = nil
            if claim { throw SkiffError.http(status, reason) }
        }
    }
    func claimInvite() async {
        guard invites?.canClaim == true else { return }
        do { try await loadInvites(claim: true) }
        catch {
            self.error = error
            try? await loadInvites()
        }
    }
    func rename(_ name: String) async -> Bool {
        await run {
            accept(try await read(IdentityPerson.self, "/api/me", "PATCH", ["name": name]))
            showSaved()
        }
    }
    func beginPAT(_ operation: AccountPATOperation) async {
        await run {
            do {
                try await execute(operation)
            } catch SkiffError.http(428, let reason) where (IdentityHTTPFailure.decode(reason)?.error ?? reason) == "reauthentication_required" {
                pending = operation
                sheet = .reauthenticate
                try await sendReauthCode()
            } catch {
                // A write may have succeeded before a transport failure. Reload
                // the list rather than issuing the same mutation a second time.
                if error is URLError || (error as? SkiffError).map({
                    if case .http(let status, _) = $0 { return status >= 500 }; return false
                }) == true {
                    sheet = nil
                    try? await loadTokens()
                }
                throw error
            }
        }
    }
    func resendReauth() async {
        await run { try await sendReauthCode() }
    }
    private func sendReauthCode() async throws {
        do {
            let response = try await read(AccountCodeReply.self, "/api/reauth/verification-codes", "POST", [:])
            codeDestination = response.identifier ?? ""
            retryAt = .now.addingTimeInterval(Double(response.retry_after ?? 60))
        } catch {
            if let delay = (error as? SkiffError)?.retryAfter { retryAt = .now.addingTimeInterval(Double(delay)) }
            throw error
        }
    }
    func verifyAndReplay(_ code: String) async {
        await run {
            guard let operation = pending else { throw SkiffError.invalidInput }
            try await raw("/api/reauth", "POST", ["verification_code": code])
            // Clear the pending operation before the write so a failed response
            // cannot cause an accidental second creation or revocation.
            pending = nil
            do { try await execute(operation) }
            catch {
                sheet = nil
                try? await loadTokens()
                throw error
            }
        }
    }
    private func execute(_ operation: AccountPATOperation) async throws {
        switch operation {
        case .create(let name, let days):
            let created = try await read(PersonalAccessToken.self, Self.patPath, "POST", ["name": name, "expires_in_days": days])
            guard let plaintext = created.token, !plaintext.isEmpty else { throw SkiffError.invalidResponse }
            revealedToken = plaintext
            var metadata = created
            metadata.token = nil
            tokens.insert(metadata, at: 0)
            sheet = .revealed
        case .revoke(let id):
            try await raw(Self.patPath + "/" + HTTPClient.segment(id), "DELETE")
            tokens.removeAll { $0.id == id }
            sheet = nil
        }
        pending = nil
    }
    func closeSheet() {
        sheet = nil; pending = nil; revealedToken = nil
        codeDestination = ""; retryAt = .distantPast
    }
    @discardableResult private func run(_ operation: () async throws -> Void) async -> Bool {
        guard !busy else { return false }
        busy = true; error = nil
        defer { busy = false }
        do { try await operation(); return true }
        catch { self.error = error; return false }
    }
}

// The preview transport implements the same state transitions without contacting
// Identity or storing authentication data outside the isolated preview process.
@MainActor final class PreviewAccountAPI {
    private var person: IdentityPerson
    private var tokens = [PersonalAccessToken(id: "preview-token", name: "Development", token_prefix: "skiff_preview", expires_at: nil, created_at: "2026-01-01T00:00:00Z", status: "active")]
    private var recentUntil = Date.distantPast
    private var change: (id: String, kind: String, action: String, target: String?, stage: String)?
    private var deletionContact: String?

    init(hasPhone: Bool = true, sample: IdentityPerson? = nil) {
        if let sample {
            person = sample
            tokens = []
            return
        }
        person = IdentityPerson(id: "preview", name: "Alex", email: hasPhone ? "alex@example.com" : "long-address-for-account-center-preview@example.test", email_verified: true,
                                phone: hasPhone ? "+8613800000000" : nil, phone_verified: hasPhone)
    }

    func request(_ path: String, method: String, fields: [String: Any]) throws -> Data {
        let encoder = JSONEncoder()
        func json(_ value: [String: Any]) throws -> Data { try JSONSerialization.data(withJSONObject: value) }
        func string(_ key: String) -> String { fields[key] as? String ?? "" }
        func masked(_ value: String) -> String {
            guard value.count > 4 else { return "••••" }
            return String(value.prefix(2)) + "••••" + String(value.suffix(2))
        }
        func code() throws {
            guard string("verification_code") == "123456" else { throw SkiffError.http(400, "invalid_verification_code") }
        }
        switch (method, path) {
        case ("GET", "/api/me"): return try encoder.encode(person)
        case ("PATCH", "/api/me"):
            person.name = string("name")
            return try encoder.encode(person)
        case ("GET", "/api/me/personal-access-tokens"):
            struct Reply: Encodable { var personal_access_tokens: [PersonalAccessToken] }
            return try encoder.encode(Reply(personal_access_tokens: tokens))
        case ("POST", "/api/reauth/verification-codes"):
            return try json(["status": "sent", "identifier": masked(person.email ?? person.phone ?? "")])
        case ("POST", "/api/reauth"):
            try code(); recentUntil = .now.addingTimeInterval(300)
            return try json(["status": "verified"])
        case ("POST", "/api/me/personal-access-tokens"):
            guard recentUntil > .now else { throw SkiffError.http(428, "reauthentication_required") }
            let days = fields["expires_in_days"] as? Int ?? 90
            let date = ISO8601DateFormatter()
            var token = PersonalAccessToken(id: UUID().uuidString, name: string("name"), token_prefix: "preview_", expires_at: days > 0 ? date.string(from: .now.addingTimeInterval(Double(days) * 86400)) : nil, created_at: date.string(from: .now), status: "active")
            tokens.insert(token, at: 0)
            token.token = "preview_" + UUID().uuidString
            return try encoder.encode(token)
        case ("POST", "/api/me/contact-changes"):
            let id = UUID().uuidString
            let kind = string("contact_type")
            let action = string("action")
            guard person.verifiedKinds.contains(action == "unbind" ? kind : string("verification_contact")) else {
                throw SkiffError.http(409, "verified_contact_required")
            }
            if action == "unbind", person.verifiedKinds.count < 2 { throw SkiffError.http(409, "last_login_contact") }
            change = (id, kind, action, nil, "existing")
            return try json(["id": id, "stage": "existing", "identifier": masked(person.contact(action == "unbind" ? kind : string("verification_contact")) ?? ""), "retry_after": 60])
        case ("POST", "/api/me/deletion/verification-codes"):
            guard person.verifiedContacts.contains(string("identifier")), string("confirmation") == "我确认注销账号" else { throw SkiffError.invalidInput }
            deletionContact = string("identifier")
            return try json(["status": "sent", "identifier": masked(string("identifier"))])
        case ("POST", "/api/me/deletion"):
            guard deletionContact == string("identifier"), string("confirmation") == "我确认注销账号" else { throw SkiffError.invalidInput }
            try code(); tokens = []; deletionContact = nil
            return try json(["status": "deleted"])
        default:
            if method == "DELETE", path.hasPrefix("/api/me/personal-access-tokens/") {
                guard recentUntil > .now else { throw SkiffError.http(428, "reauthentication_required") }
                tokens.removeAll { $0.id == path.split(separator: "/").last.map(String.init) }
                return try json(["status": "revoked"])
            }
            guard var change, path.hasPrefix("/api/me/contact-changes/" + HTTPClient.segment(change.id) + "/") else {
                throw SkiffError.invalidResponse
            }
            if path.hasSuffix("/verify-existing") {
                guard change.stage == "existing" else { throw SkiffError.http(409, "verification_order") }
                try code(); change.stage = "verified"; self.change = change
                return try json(["stage": "verified"])
            }
            if path.hasSuffix("/target-code") {
                guard change.action == "bind", ["verified", "target"].contains(change.stage) else { throw SkiffError.http(409, "verification_order") }
                change.target = string("identifier"); change.stage = "target"; self.change = change
                return try json(["stage": "target", "identifier": masked(change.target ?? ""), "retry_after": 60])
            }
            if path.hasSuffix("/confirm") {
                guard change.stage == (change.action == "bind" ? "target" : "verified") else { throw SkiffError.http(409, "verification_order") }
                if change.action == "bind" { try code() }
                if change.kind == "email" { person.email = change.target; person.email_verified = change.target != nil }
                else { person.phone = change.target; person.phone_verified = change.target != nil }
                self.change = nil
                return try encoder.encode(person)
            }
            throw SkiffError.invalidResponse
        }
    }
}

struct AccountCenterView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    var sheet = false
    @State private var model: AccountCenterModel?

    var body: some View {
        VStack(spacing: 0) {
            if let model {
                AccountCenterForm(model: model, showsExtensions: sheet)
            } else {
                CenteredPanel { ProgressView().tint(SkiffTheme.muted) }
            }
        }
        .navigationTitle(p.text("账号中心", "Account center"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if sheet {
                ToolbarItem(placement: .topBarTrailing) {
                    SkiffSheetButton(.close) { dismiss() }
                        .keyboardShortcut(.cancelAction)
                        .accessibilityIdentifier("skiff-account-close")
                }
            }
        }
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .task {
            guard model == nil else { return }
            let next = AccountCenterModel(request: { path, method, fields in
                try await state.identityRequest(path, method: method, fields: fields)
            }, updated: { state.accountUpdated($0) })
            next.showSaved = { [state] in
                state.showLocalToast(zh: "已保存", en: "Saved", resourceType: "account", resourceID: "profile", durationMs: 2000)
            }
            model = next
        }
    }
}

private struct AccountCenterForm: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @ObservedObject var model: AccountCenterModel
    let showsExtensions: Bool
    @State private var revoke: PersonalAccessToken?
    @State private var logout = false

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let person = model.person {
                    ProfileGroup {
                        let name = ProfileStyle.name(person.name, contact: person.email ?? person.phone ?? "")
                        HStack(spacing: 13) {
                            AccountAvatarMenu(initial: String(name.prefix(1)).uppercased())
                            NavigationLink {
                                AccountNicknameView(model: model, name: person.name)
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 3) {
                                        Text(name).font(.system(size: 17, weight: .semibold)).foregroundStyle(SkiffTheme.ink)
                                        Text(p.text("昵称 · 点击修改", "Nickname · Tap to edit"))
                                            .font(.system(size: 12.5)).foregroundStyle(SkiffTheme.muted)
                                    }.lineLimit(1)
                                    Spacer(minLength: 0)
                                    Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(SkiffTheme.weak)
                                }
                                .frame(minHeight: 54).contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityIdentifier("skiff-account-nickname")
                        }
                        .padding(.horizontal, 15).padding(.vertical, 14)
                        if let error = state.userAvatarError, !error.isEmpty {
                            Text(error).font(.footnote).foregroundStyle(SkiffTheme.danger)
                                .padding(.horizontal, 15).padding(.bottom, 8)
                        }
                        ProfileSeparator()
                        contactRow("email", person.email, person.email_verified)
                        ProfileSeparator()
                        contactRow("phone", person.phone, person.phone_verified)
                    }
                } else {
                    HStack { Spacer(); ProgressView().tint(SkiffTheme.muted); Spacer() }.padding(.vertical, 40)
                }

                if !state.deviceWorkspace.nodes.contains(where: { $0.id == state.localNodeID && !$0.isCloud && !$0.isBrowser }) {
                    StorageEntry()
                }

                if let invites = model.invites {
                    PersonalInviteCard(model: model, page: invites)
                }

                if showsExtensions { state.hostExtensions.view(.accountExtensions) }

                ProfileGroup {
                    Button { logout = true } label: {
                        Text(p.text("退出登录", "Sign Out"))
                            .font(.body.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                            .frame(maxWidth: .infinity, minHeight: 48).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(state.busy)
                    .accessibilityIdentifier("skiff-account-sign-out")
                    .alert(p.text("退出当前账号？", "Sign out of this account?"), isPresented: $logout) {
                        Button(p.text("取消", "Cancel"), role: .cancel) {}
                        Button(p.text("退出登录", "Sign Out")) { Task { await state.signOut() } }
                    }
                }

                if let person = model.person {
                    VStack(alignment: .leading, spacing: 0) {
                        SkiffSectionHeader(p.text("个人访问令牌", "Personal access tokens")) {
                            Button(p.text("+ 创建", "+ Create")) { model.sheet = .create }
                                .font(.system(size: 12.5, weight: .medium))
                                .foregroundStyle(SkiffTheme.accentText)
                                .disabled(model.busy || !model.tokensLoaded)
                                .frame(minHeight: 44)
                                .accessibilityIdentifier("skiff-create-pat")
                        }.padding(.horizontal, 10)
                        ProfileGroup {
                            if !model.tokensLoaded {
                                HStack {
                                    Spacer()
                                    ProgressView()
                                    Spacer()
                                }
                                .padding(14)
                            } else if model.tokens.isEmpty {
                                Text(p.text("暂无访问令牌", "No access tokens"))
                                    .font(.footnote).foregroundStyle(SkiffTheme.muted)
                                    .frame(maxWidth: .infinity, minHeight: 76)
                            } else {
                                ForEach(Array(model.tokens.enumerated()), id: \.element.id) { index, token in
                                    if index > 0 { ProfileSeparator() }
                                    VStack(alignment: .leading, spacing: 6) {
                                        HStack {
                                            Text(token.name)
                                                .font(.system(size: 14, weight: .semibold))
                                                .foregroundStyle(SkiffTheme.ink)
                                            Spacer()
                                            Text(token.status == "expired" ? p.text("已过期", "Expired") : p.text("有效", "Active"))
                                                .font(.footnote)
                                                .foregroundStyle(token.status == "expired" ? SkiffTheme.danger : SkiffTheme.success)
                                        }
                                        Text(token.token_prefix)
                                            .font(.system(size: 12, design: .monospaced))
                                            .foregroundStyle(SkiffTheme.muted)
                                        HStack(spacing: 12) {
                                            Text(p.text("有效期", "Expires") + " · " + (token.expires_at.flatMap(accountDate) ?? p.text("长期", "Never")))
                                            if let used = token.last_used_at.flatMap(accountDate) {
                                                Text(p.text("最近使用", "Last used") + " · " + used)
                                            }
                                            if token.admin_enabled == true {
                                                Text(p.text("管理权限", "Admin access"))
                                            }
                                        }
                                        .font(.system(size: 12))
                                        .foregroundStyle(SkiffTheme.weak)
                                        HStack {
                                            Spacer()
                                            Button(p.text("撤销", "Revoke"), role: .destructive) { revoke = token }
                                                .font(.system(size: 12.5, weight: .medium))
                                                .foregroundStyle(SkiffTheme.danger)
                                                .buttonStyle(.plain)
                                        }
                                    }
                                    .padding(14)
                                }
                            }
                        }
                    }

                    NavigationLink {
                        AccountDeletionView(model: model, person: person)
                            .id(p.chinese)
                    } label: {
                        Text(p.text("注销账号", "Delete Account"))
                            .font(.footnote).foregroundStyle(SkiffTheme.danger)
                            .padding(.horizontal, 12).frame(minHeight: 44).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("skiff-account-delete")
                    .frame(maxWidth: .infinity)
                    .padding(.top, 16)
                }
            }
            .padding(16)
            .frame(maxWidth: 640)
            .frame(maxWidth: .infinity)
        }
        .recoveringRead(id: state.workspace.account?.user_id) {
            guard !model.busy else { return false }
            if let error = await model.load() { throw error }
            return true
        }
        .recoveringRead(id: model.person?.id) {
            guard model.person != nil else { return true }
            guard !model.inviteBusy else { return false }
            try await model.loadInvites(offset: model.invites?.offset ?? 0)
            return true
        }
        .confirmationDialog(p.text("撤销此令牌？", "Revoke this token?"), isPresented: Binding(get: { revoke != nil }, set: { if !$0 { revoke = nil } }), titleVisibility: .visible) {
            if let revoke { Button(p.text("撤销令牌", "Revoke token"), role: .destructive) { Task { await model.beginPAT(.revoke(revoke.id)) } } }
        } message: { Text(p.text("此令牌将立即失效。", "This token will stop working immediately.")) }
        .sheet(isPresented: Binding(get: { model.sheet != nil }, set: { if !$0 { model.closeSheet() } })) {
            AccountPATSheet(model: model)
        }
        .accountError(Binding(get: { model.sheet == nil ? model.error : nil }, set: { model.error = $0 }), p: p)
    }

    private func contactRow(_ kind: String, _ value: String?, _ verified: Bool) -> some View {
        NavigationLink {
            AccountContactView(model: model, kind: kind)
        } label: {
            SkiffSurfaceRow(title: kind == "email" ? p.text("邮箱", "Email") : p.text("手机号", "Phone"), chevron: true, trailing: {
                Group {
                    if verified, let value, !value.isEmpty {
                        Text(value).lineLimit(1).truncationMode(.middle)
                            .accessibilityLabel(p.text("已验证，", "Verified, ") + value)
                    } else {
                        Text(value?.isEmpty != false ? p.text("未绑定", "Not linked") : p.text("未验证", "Unverified"))
                    }
                }.font(.system(size: 13.5)).foregroundStyle(SkiffTheme.muted)
            })
        }
        .buttonStyle(.plain)
        .accessibilityIdentifier("skiff-account-" + kind)
    }
}

private struct PersonalInviteCard: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @ObservedObject var model: AccountCenterModel
    let page: PersonalInvites

    var body: some View {
        ProfileGroup {
            HStack(alignment: .firstTextBaseline) {
                Text(p.text("我的邀请码", "My invite code")).font(.body.weight(.semibold)).foregroundStyle(SkiffTheme.ink)
                Spacer(minLength: 8)
                if page.user_invite_quota > 0 {
                    Text(p.text("已用 \(page.used_count) / \(page.user_invite_quota)", "\(page.used_count) / \(page.user_invite_quota) used"))
                        .monospacedDigit()
                } else {
                    Text(p.text("已邀请 \(page.used_count) 人", "\(page.used_count) invited"))
                }
            }
            .font(.footnote)
            .foregroundStyle(SkiffTheme.muted)
            .padding(.horizontal, 15)
            .padding(.top, 15)

            if page.canClaim {
                Button {
                    Task { await model.claimInvite() }
                } label: {
                    if model.inviteBusy { ProgressView() }
                    else { Text(p.text("领取邀请码", "Get invite code")) }
                }
                .padding(.horizontal, 3)
                .accessibilityIdentifier("skiff-invite-claim")
            } else if let code = page.shareableCode {
                Text(code)
                    .font(.system(.title3, design: .monospaced).weight(.medium))
                    .tracking(1)
                    .foregroundStyle(SkiffTheme.ink)
                    .padding(.horizontal, 15)
                    .padding(.top, 10)
                HStack(spacing: 0) {
                    Button(p.text("复制邀请码", "Copy code")) { state.copyText(code) }
                        .accessibilityIdentifier("skiff-invite-copy")
                    Button(p.text("复制邀请链接", "Copy invite link")) { state.copyText(state.gateway.inviteLink(code)) }
                        .accessibilityIdentifier("skiff-invite-link")
                }
                .padding(.horizontal, 3)
            } else {
                Text([page.invite_code?.code_hint, status].compactMap { $0 }.joined(separator: " · "))
                    .font(.callout).foregroundStyle(SkiffTheme.muted).padding(15)
            }

            if !page.uses.isEmpty {
                ProfileSeparator()
                VStack(alignment: .leading, spacing: 10) {
                    Text(p.text("成功邀请", "Successful invitations")).font(.footnote.weight(.medium)).foregroundStyle(SkiffTheme.muted)
                    ForEach(page.uses.indices, id: \.self) { index in
                        let use = page.uses[index]
                        VStack(alignment: .leading, spacing: 3) {
                            Text(use.invited_user_id.isEmpty ? p.text("账号已注销", "Deleted account") : use.invited_user_id)
                                .font(.subheadline)
                            if let date = try? Date.ISO8601FormatStyle(includingFractionalSeconds: use.used_at.contains(".")).parse(use.used_at) {
                                Text(date, format: .dateTime.year().month().day().hour().minute())
                                    .font(.caption).foregroundStyle(SkiffTheme.muted)
                            }
                        }
                    }
                    if page.total > page.limit {
                        HStack {
                            Button(p.text("上一页", "Previous")) { move(-page.limit) }.disabled(page.offset == 0)
                            Spacer()
                            Button(p.text("下一页", "Next")) { move(page.limit) }.disabled(page.offset + page.limit >= page.total)
                        }
                    }
                }
                .padding(15)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .foregroundStyle(SkiffTheme.ink)
        .font(.subheadline)
        .buttonStyle(SkiffSecondaryButtonStyle(compact: true, ghost: true))
        .disabled(model.inviteBusy)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("skiff-personal-invite")
    }

    private var status: String {
        switch page.invite_code?.status {
        case "revoked": p.text("已作废", "Revoked")
        case "expired": p.text("已过期", "Expired")
        case "exhausted": p.text("名额已用完", "All spots used")
        default: p.text("已停用", "Disabled")
        }
    }

    private func move(_ delta: Int) {
        Task {
            do { try await model.loadInvites(offset: max(0, page.offset + delta)) }
            catch { model.error = error }
        }
    }
}

private struct AccountPATSheet: View {
    @EnvironmentObject private var p: Preferences
    @ObservedObject var model: AccountCenterModel
    var body: some View {
        Group {
            switch model.sheet {
            case .create: AccountPATCreateView(model: model)
            case .reauthenticate: AccountReauthView(model: model)
            case .revealed: AccountRevealView(model: model)
            case nil: EmptyView()
            }
        }
        .interactiveDismissDisabled(model.busy || model.sheet == .revealed)
        .accountError($model.error, p: p)
    }
}

private func accountDate(_ value: String) -> String? {
    let formatter = ISO8601DateFormatter()
    if let date = formatter.date(from: value) { return date.formatted(date: .abbreviated, time: .omitted) }
    formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return formatter.date(from: value)?.formatted(date: .abbreviated, time: .omitted)
}

private struct AccountNicknameView: View {
    @EnvironmentObject private var p: Preferences
    @Environment(\.dismiss) private var dismiss
    @ObservedObject var model: AccountCenterModel
    @State var name: String
    private var canSave: Bool { !model.busy && !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    SkiffFieldLabel(p.text("昵称", "Nickname"))
                    SkiffTextField(placeholder: p.text("昵称", "Nickname"), text: $name)
                }
                .padding(16)
            }
        }
        .navigationTitle(p.text("修改昵称", "Edit nickname"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("保存", "Save")), busy: model.busy) {
                    Task { if await model.rename(name.trimmingCharacters(in: .whitespacesAndNewlines)) { dismiss() } }
                }
                .disabled(!canSave)
            }
        }
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .accountError($model.error, p: p)
    }
}

private struct AccountPATCreateView: View {
    @EnvironmentObject private var p: Preferences
    @ObservedObject var model: AccountCenterModel
    @State private var name = ""
    @State private var days = 90
    private var canCreate: Bool {
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        return !model.busy && !trimmed.isEmpty && name.utf8.count <= 100
    }
    private func daysLabel(_ d: Int) -> String {
        d == 0 ? p.text("长期", "Never") : d == 365 ? p.text("1 年", "1 year") : p.text("\(d) 天", "\(d) days")
    }
    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                SkiffCard {
                    VStack(alignment: .leading, spacing: 14) {
                        VStack(alignment: .leading, spacing: 6) {
                            SkiffFieldLabel(p.text("名称", "Name"))
                            SkiffInputFrame {
                                TextField(p.text("名称", "Name"), text: $name,
                                          prompt: Text(p.text("名称", "Name")).foregroundStyle(SkiffTheme.weak))
                                    .font(.system(size: 14.5))
                                    .foregroundStyle(SkiffTheme.ink)
                                    .textFieldStyle(.plain)
                                    .accessibilityIdentifier("skiff-pat-name")
                            }
                        }
                        HStack {
                            Text(p.text("有效期", "Expires")).font(.system(size: 14)).foregroundStyle(SkiffTheme.ink)
                            Spacer()
                            Menu {
                                Picker(p.text("有效期", "Expires"), selection: $days) {
                                    ForEach([30, 90, 180, 365, 0], id: \.self) { d in
                                        Text(daysLabel(d)).tag(d)
                                    }
                                }
                            } label: {
                                HStack(spacing: 5) {
                                    Text(daysLabel(days)).font(.system(size: 13.5)).foregroundStyle(SkiffTheme.muted)
                                    Image(systemName: "chevron.up.chevron.down").font(.system(size: 10)).foregroundStyle(SkiffTheme.weak)
                                }
                                .padding(.horizontal, 10).frame(height: 34)
                                .linearPanel(SkiffTheme.canvas, radius: 7)
                            }
                        }
                    }
                }
                .padding(16)
            }
        }
        .navigationTitle(p.text("创建令牌", "Create token"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { model.closeSheet() }
                    .disabled(model.busy)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("创建", "Create")), busy: model.busy) {
                    Task { await model.beginPAT(.create(name: name.trimmingCharacters(in: .whitespacesAndNewlines), days: days)) }
                }
                .disabled(!canCreate)
            }
        }
        .skiffSheetNavigation()
    }
}

private struct AccountReauthView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @ObservedObject var model: AccountCenterModel
    @State private var code = ""
    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    SkiffCard {
                        VStack(alignment: .leading, spacing: 12) {
                            if !model.codeDestination.isEmpty {
                                Text(p.text("验证码已发送至 \(model.codeDestination)", "Code sent to \(model.codeDestination)"))
                                    .font(.system(size: 13.5))
                                    .foregroundStyle(SkiffTheme.inkMuted)
                            } else if model.busy {
                                ProgressView().tint(SkiffTheme.muted)
                            }
                            HStack(spacing: 8) {
                                AccountCodeField(code: $code)
                                AccountResendButton(retryAt: model.retryAt, busy: model.busy) { Task { await model.resendReauth() } }
                            }
                        }
                    }
                    if state.preview {
                        Text(p.text("预览验证码：123456", "Preview code: 123456"))
                            .font(.system(size: 12.5))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                }
                .padding(16)
            }
        }
        .navigationTitle(p.text("验证身份", "Verify identity"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .cancellationAction) {
                SkiffSheetButton(.cancel) { model.closeSheet() }
                    .disabled(model.busy)
            }
            ToolbarItem(placement: .confirmationAction) {
                SkiffSheetButton(.confirm(p.text("验证", "Verify")), busy: model.busy) { Task { await model.verifyAndReplay(code) } }
                    .disabled(model.busy || code.count != 6)
            }
        }
        .skiffSheetNavigation()
    }
}

private struct AccountRevealView: View {
    @EnvironmentObject private var state: AppState
    @EnvironmentObject private var p: Preferences
    @ObservedObject var model: AccountCenterModel
    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    SkiffCard {
                        VStack(alignment: .leading, spacing: 12) {
                            Text(model.revealedToken ?? "")
                                .font(.system(size: 13.5, design: .monospaced))
                                .foregroundStyle(SkiffTheme.ink)
                                .textSelection(.enabled)
                            Button {
                                if let token = model.revealedToken {
                                    state.copyText(token, expiresAt: .now.addingTimeInterval(300))
                                }
                            } label: {
                                Label(p.text("复制令牌", "Copy token"), systemImage: "doc.on.doc")
                            }
                            .buttonStyle(SkiffPrimaryButtonStyle(fullWidth: true, compact: true))
                        }
                    }
                    Text(p.text("此令牌仅显示一次，请妥善保存。", "This token is shown only once. Keep it somewhere safe."))
                        .font(.system(size: 12.5))
                        .foregroundStyle(SkiffTheme.muted)
                }
                .padding(16)
            }
        }
        .navigationTitle(p.text("令牌已创建", "Token created"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                SkiffSheetButton(.close) { model.closeSheet() }
            }
        }
        .skiffSheetNavigation()
    }
}

private struct AccountCodeField: View {
    @EnvironmentObject private var p: Preferences
    @Binding var code: String
    var isSMS = false
    var focusOnSend = false
    @FocusState private var focused: Bool
    var body: some View {
        SkiffInputFrame(focused: focused) {
            TextField(p.text("6 位验证码", "6-digit code"), text: $code,
                      prompt: Text(p.text("6 位验证码", "6-digit code")).foregroundStyle(SkiffTheme.weak))
                .font(.system(size: 15))
                .monospacedDigit()
                .foregroundStyle(SkiffTheme.ink)
                .textFieldStyle(.plain)
                .keyboardType(UIDevice.current.userInterfaceIdiom == .pad ? .numbersAndPunctuation : .numberPad)
                .textContentType(.oneTimeCode)
                .focused($focused)
                .submitLabel(.done)
                .onSubmit { focused = false }
                .onChange(of: code) { _, value in code = String(value.filter { $0.isASCII && $0.isNumber }.prefix(6)) }
                .accessibilityLabel(isSMS ? p.text("短信验证码", "SMS code") : p.text("验证码", "Verification code"))
                .accessibilityIdentifier("skiff-account-code")
        }
        .onChange(of: focusOnSend) { _, active in
            if active { focused = true }
        }
    }
}

private struct AccountResendButton: View {
    @EnvironmentObject private var p: Preferences
    var retryAt: Date
    var busy: Bool
    var action: () -> Void
    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { context in
            let seconds = max(0, Int(ceil(retryAt.timeIntervalSince(context.date))))
            Button(seconds > 0 ? p.text("\(seconds) 秒后重新发送", "Resend in \(seconds)s") : p.text("重新发送", "Resend"), action: action)
                .buttonStyle(SkiffSecondaryButtonStyle(compact: false))
                .fixedSize(horizontal: true, vertical: false)
                .disabled(busy || seconds > 0)
        }
    }
}

private struct AccountContactView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @Environment(\.dismiss) private var dismiss
    @ObservedObject var model: AccountCenterModel
    let kind: String
    private enum Stage { case choose, existing, target, confirm, unbind }
    @State private var stage = Stage.choose
    @State private var action = "bind"
    @State private var contact = ""
    @State private var target = ""
    @State private var region: PhoneRegion = .china
    @State private var invalidPhone = false
    @State private var code = ""
    @State private var stepID = ""
    @State private var destination = ""
    @State private var retryAt = Date.distantPast
    @State private var verifyAt = Date.distantPast
    @State private var busy = false
    @State private var error: Error?
    @State private var confirmUnbind = false

    init(model: AccountCenterModel, kind: String) {
        self.model = model; self.kind = kind
        _contact = State(initialValue: model.person?.verifiedKinds.first ?? "")
        if kind == "phone", let current = model.person?.phone, let parsed = PhoneRegion.parts(current) {
            _region = State(initialValue: parsed.region)
        }
    }

    private var current: String? { kind == "email" ? model.person?.email : model.person?.phone }
    private var verified: Bool { kind == "email" ? model.person?.email_verified == true : model.person?.phone_verified == true }
    private var canUnbind: Bool { verified && (model.person?.verifiedContacts.count ?? 0) >= 2 }
    private var title: String { kind == "email" ? p.text("邮箱", "Email") : p.text("手机号", "Phone") }
    private var pageTitle: String {
        guard kind == "phone", action == "bind" else { return title }
        if current == nil { return p.text("绑定手机号", "Link phone number") }
        return verified ? p.text("更换手机号", "Change phone number") : p.text("验证手机号", "Verify phone number")
    }
    private var base: String { "/api/me/contact-changes/" + HTTPClient.segment(stepID) }
    private var targetIdentifier: String? {
        if kind == "phone" { return region.identifier(for: target) }
        let email = target.trimmingCharacters(in: .whitespacesAndNewlines)
        return email.isEmpty ? nil : email
    }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    switch stage {
                    case .choose:
                        if let current {
                            SkiffGroupedCard {
                                SkiffLabeledValueRow(label: title, value: current)
                            }
                        }
                        SkiffCard {
                            VStack(alignment: .leading, spacing: 14) {
                                if model.person?.verifiedKinds.isEmpty != false {
                                    Text(p.text("没有已验证的联系方式，请联系管理员。", "No verified contact. Contact your administrator."))
                                        .font(.system(size: 13.5))
                                        .foregroundStyle(SkiffTheme.muted)
                                } else {
                                    HStack {
                                        Text(p.text("使用以下方式验证", "Verify with")).font(.system(size: 14)).foregroundStyle(SkiffTheme.ink)
                                        Spacer()
                                        Menu {
                                            Picker(p.text("使用以下方式验证", "Verify with"), selection: $contact) {
                                                ForEach(model.person?.verifiedKinds ?? [], id: \.self) { k in
                                                    Text(model.person?.contact(k) ?? "").tag(k)
                                                }
                                            }
                                        } label: {
                                            HStack(spacing: 5) {
                                                Text(model.person?.contact(contact) ?? "").font(.system(size: 13.5)).foregroundStyle(SkiffTheme.muted)
                                                Image(systemName: "chevron.up.chevron.down").font(.system(size: 10)).foregroundStyle(SkiffTheme.weak)
                                            }
                                            .padding(.horizontal, 10).frame(height: 34)
                                            .linearPanel(SkiffTheme.canvas, radius: 7)
                                        }
                                    }
                                }
                                TimelineView(.periodic(from: .now, by: 1)) { context in
                                    let seconds = max(0, Int(ceil(retryAt.timeIntervalSince(context.date))))
                                    SkiffPrimaryButton(title: seconds > 0 ? p.text("\(seconds) 秒后重试", "Retry in \(seconds)s") :
                                                       kind == "phone" ? p.text("发送验证码", "Send code") :
                                                       current == nil ? p.text("新增", "Add") : p.text("更换或验证", "Change or verify"),
                                                       fullWidth: true) {
                                        action = "bind"; Task { await run { try await start() } }
                                    }
                                    .disabled(contact.isEmpty || busy || seconds > 0)
                                    .accessibilityIdentifier("skiff-account-change-contact")
                                }
                                if canUnbind {
                                    Button(role: .destructive) { confirmUnbind = true } label: {
                                        Text(p.text("解绑", "Unlink"))
                                    }
                                    .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: false))
                                    .disabled(busy)
                                }
                            }
                        }
                    case .existing:
                        SkiffCard {
                            VStack(alignment: .leading, spacing: 12) {
                                Text(p.text("验证现有联系方式：\(destination)", "Verify existing contact: \(destination)"))
                                    .font(.system(size: 13.5)).foregroundStyle(SkiffTheme.inkMuted)
                                HStack(spacing: 8) {
                                    AccountCodeField(code: $code)
                                    AccountResendButton(retryAt: retryAt, busy: busy) { Task { await run { try await start() } } }
                                }
                                verificationButton(p.text("验证", "Verify"), id: "skiff-account-verify-existing") {
                                    try await verifyExisting()
                                }
                            }
                        }
                    case .target, .confirm:
                        if kind == "phone" {
                            phoneTarget
                        } else if stage == .target {
                            emailTarget
                        } else {
                            emailConfirmation
                        }
                    case .unbind:
                        Button(role: .destructive) {
                            Task { await run { try await finish([:]) } }
                        } label: {
                            Text(p.text("确认解绑", "Confirm unlink"))
                        }
                        .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: true))
                        .disabled(busy)
                    }
                    if state.preview, stage != .choose {
                        Text(p.text("预览验证码：123456", "Preview code: 123456"))
                            .font(.system(size: 12.5))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                }
                .padding(16)
                .frame(maxWidth: 560)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .navigationTitle(pageTitle)
        .navigationBarTitleDisplayMode(.inline)
        .background(SkiffTheme.canvas.ignoresSafeArea())
        .confirmationDialog(p.text("解绑此联系方式？", "Unlink this contact?"), isPresented: $confirmUnbind, titleVisibility: .visible) {
            Button(p.text("解绑", "Unlink"), role: .destructive) { action = "unbind"; Task { await run { try await start() } } }
        } message: { Text(p.text("解绑后不能用此联系方式登录。", "You will no longer be able to sign in with this contact.")) }
        .accountError($error, p: p)
    }

    private var emailTarget: some View {
        SkiffCard {
            VStack(alignment: .leading, spacing: 12) {
                SkiffTextField(placeholder: p.text("新邮箱", "New email"), text: $target)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                TimelineView(.periodic(from: .now, by: 1)) { context in
                    let seconds = max(0, Int(ceil(retryAt.timeIntervalSince(context.date))))
                    SkiffPrimaryButton(title: seconds > 0 ? p.text("\(seconds) 秒后重试", "Retry in \(seconds)s") :
                                        p.text("发送验证码", "Send code"), fullWidth: true) {
                        Task { await run { try await sendTarget() } }
                    }
                    .disabled(busy || targetIdentifier == nil || seconds > 0)
                }
            }
        }
    }

    private var emailConfirmation: some View {
        SkiffCard {
            VStack(alignment: .leading, spacing: 12) {
                Text(p.text("验证新联系方式：\(destination)", "Verify new contact: \(destination)"))
                    .font(.system(size: 13.5)).foregroundStyle(SkiffTheme.inkMuted)
                HStack(spacing: 8) {
                    AccountCodeField(code: $code)
                    AccountResendButton(retryAt: retryAt, busy: busy) { Task { await run { try await sendTarget() } } }
                }
                verificationButton(p.text("确认", "Confirm"), id: "skiff-account-confirm-contact") {
                    try await finish(["verification_code": code])
                }
            }
        }
    }

    private var phoneTarget: some View {
        SkiffCard {
            VStack(alignment: .leading, spacing: 12) {
                VStack(alignment: .leading, spacing: 7) {
                    SkiffFieldLabel(p.text("新手机号", "New phone number"))
                    PhoneNumberField(region: $region, number: $target, placeholder: p.text("手机号", "Phone number"),
                                     identifier: "skiff-account-phone-number")
                        .disabled(busy)
                    if invalidPhone {
                        Text(p.text("请输入有效的手机号。", "Enter a valid phone number."))
                            .font(.system(size: 13))
                            .foregroundStyle(SkiffTheme.danger)
                            .accessibilityIdentifier("skiff-account-invalid-phone")
                    }
                }
                VStack(alignment: .leading, spacing: 7) {
                    SkiffFieldLabel(p.text("短信验证码", "SMS code"))
                    HStack(spacing: 8) {
                        AccountCodeField(code: $code, isSMS: true, focusOnSend: stage == .confirm)
                            .disabled(busy || stage != .confirm)
                        CodeCountdown(deadline: retryAt) { seconds in
                            Button {
                                Task { await run { try await sendTarget() } }
                            } label: {
                                Text(seconds > 0 ? p.text("\(seconds) 秒后重发", "Resend in \(seconds)s") :
                                        stage == .confirm ? p.text("重新发送", "Resend") : p.text("发送验证码", "Send code"))
                                    .lineLimit(1)
                            }
                            .buttonStyle(SkiffSecondaryButtonStyle(compact: false))
                            .fixedSize(horizontal: true, vertical: false)
                            .disabled(busy || target.isEmpty || seconds > 0)
                            .accessibilityIdentifier("skiff-account-send-phone-code")
                        }
                    }
                }
                if stage == .confirm {
                    Text(p.text("验证码已发送至 \(destination)", "Code sent to \(destination)"))
                        .font(.system(size: 13))
                        .foregroundStyle(SkiffTheme.muted)
                        .accessibilityIdentifier("skiff-account-phone-code-sent")
                }
                verificationButton(p.text("确认", "Confirm"), id: "skiff-account-confirm-contact", ready: stage == .confirm) {
                    try await finish(["verification_code": code])
                }
            }
        }
        .onChange(of: targetIdentifier) { _, _ in
            invalidPhone = false
            if stage == .confirm { stage = .target; code = ""; destination = "" }
        }
        .onChange(of: target) { _, _ in invalidPhone = false }
    }

    private func verificationButton(_ title: String, id: String, ready: Bool = true,
                                    operation: @escaping () async throws -> Void) -> some View {
        CodeCountdown(deadline: verifyAt) { seconds in
            SkiffPrimaryButton(title: seconds > 0 ? p.text("\(seconds) 秒后重试", "Retry in \(seconds)s") : title, fullWidth: true) {
                guard verifyAt <= .now else { return }
                Task { await run(verification: true, operation) }
            }
            .disabled(!ready || busy || code.count != 6 || seconds > 0)
            .accessibilityIdentifier(id)
        }
    }

    private func start() async throws {
        var fields = ["action": action, "contact_type": kind]
        if action == "bind" { fields["verification_contact"] = contact }
        let reply = try await model.read(AccountCodeReply.self, "/api/me/contact-changes", "POST", fields)
        guard let id = reply.id else { throw SkiffError.invalidResponse }
        stepID = id; receive(reply); stage = .existing
    }
    private func verifyExisting() async throws {
        try await model.raw(base + "/verify-existing", "POST", ["verification_code": code])
        code = ""; retryAt = .distantPast; verifyAt = .distantPast
        if action == "unbind" { stage = .unbind }
        else { stage = .target }
    }
    private func sendTarget() async throws {
        guard retryAt <= .now else { return }
        guard let targetIdentifier else {
            invalidPhone = kind == "phone"
            return
        }
        let reply = try await model.read(AccountCodeReply.self, base + "/target-code", "POST", ["identifier": targetIdentifier])
        receive(reply); stage = .confirm
    }
    private func receive(_ reply: AccountCodeReply) {
        destination = reply.identifier ?? ""
        retryAt = .now.addingTimeInterval(Double(reply.retry_after ?? 60))
        code = ""
    }
    private func finish(_ fields: [String: Any]) async throws {
        model.accept(try await model.read(IdentityPerson.self, base + "/confirm", "POST", fields))
        model.showSaved()
        dismiss()
    }
    private func run(verification: Bool = false, _ operation: () async throws -> Void) async {
        guard !busy else { return }
        busy = true; defer { busy = false }
        do { try await operation() }
        catch {
            if let delay = (error as? SkiffError)?.retryAfter {
                let deadline = Date.now.addingTimeInterval(Double(delay))
                if verification { verifyAt = deadline } else { retryAt = deadline }
            }
            self.error = error
        }
    }
}

enum AccountDeletionPhrase: String {
    case chinese = "我确认注销账号"
    case english = "I confirm account deletion"

    func matches(_ text: String) -> Bool {
        text.utf8.elementsEqual(rawValue.utf8)
    }
}

// A marked IME candidate must never authorize a write, even if it displays the exact phrase.
private struct DeletionPhraseField: UIViewRepresentable {
    let label: String
    @Binding var text: String

    // Some input methods commit the marked range without changing the visible text.
    final class Field: UITextField {
        override func unmarkText() {
            super.unmarkText()
            sendActions(for: .editingChanged)
        }
    }

    func makeUIView(context: Context) -> UITextField {
        let field = Field()
        field.accessibilityLabel = label
        field.accessibilityIdentifier = "skiff-account-delete-confirmation"
        field.autocorrectionType = .no
        field.autocapitalizationType = .none
        field.inlinePredictionType = .no
        field.spellCheckingType = .no
        field.returnKeyType = .done
        field.font = .preferredFont(forTextStyle: .body)
        field.adjustsFontForContentSizeCategory = true
        field.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        field.addAction(UIAction { [weak field] _ in
            guard let field else { return }
            text = field.markedTextRange == nil ? field.text ?? "" : ""
        }, for: .editingChanged)
        field.addAction(UIAction { [weak field] _ in field?.resignFirstResponder() }, for: .editingDidEndOnExit)
        return field
    }

    func updateUIView(_ field: UITextField, context: Context) {
        if field.markedTextRange == nil, field.text != text { field.text = text }
        field.isEnabled = context.environment.isEnabled
    }
}

private struct AccountDeletionView: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    @State private var session: AuthSession?
    @ObservedObject var model: AccountCenterModel
    let person: IdentityPerson
    @State private var identifier = ""
    @State private var confirmation = ""
    @State private var code = ""
    @State private var sent = false
    @State private var sentTo = ""
    @State private var retryAt = Date.distantPast
    @State private var busy = false
    @State private var error: Error?
    @State private var confirm = false
    private func normalized(_ value: String) -> String {
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.contains("@") ? trimmed.lowercased() : trimmed
    }
    private var phrase: AccountDeletionPhrase { p.chinese ? .chinese : .english }
    private var prompt: String { p.text("请输入「\(phrase.rawValue)」", "Type “\(phrase.rawValue)”") }
    private var current: Bool {
        state.identityProfile?.id == person.id && state.session == session && (session != nil || state.preview)
    }
    private var valid: Bool {
        current && !busy && phrase.matches(confirmation) && person.verifiedContacts.map(normalized).contains(normalized(identifier))
    }
    private var canDelete: Bool { valid && sent && code.count == 6 && code.allSatisfy { $0.isASCII && $0.isNumber } }
    // Identity expects the same fixed confirmation regardless of the UI language.
    private var fields: [String: Any] { ["identifier": normalized(identifier), "confirmation": AccountDeletionPhrase.chinese.rawValue] }

    var body: some View {
        VStack(spacing: 0) {
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    Text(p.text(
                        "注销后，你的账号和云端数据（包括历史消息、任务、技能、远程 MCP 及\(AppEdition.storage.zh)中的数据等）将永久清除，无法恢复。你电脑上的本地项目文件不受影响。",
                        "Your account and all cloud data will be permanently deleted. This includes your message history, tasks, skills, remote MCP servers, and data stored \(AppEdition.storage.en). This can’t be undone. Local project files on your computer won’t be affected."
                    ))
                    .font(.callout.weight(.medium)).foregroundStyle(SkiffTheme.ink)
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityIdentifier("skiff-account-delete-warning")

                    ProfileGroup {
                        VStack(alignment: .leading, spacing: 12) {
                            VStack(alignment: .leading, spacing: 6) {
                                SkiffFieldLabel(p.text("已验证邮箱或手机号", "Verified email or phone"))
                                SkiffInputFrame {
                                    TextField(p.text("已验证邮箱或手机号", "Verified email or phone"), text: $identifier,
                                              prompt: Text(p.text("已验证邮箱或手机号", "Verified email or phone")).foregroundStyle(SkiffTheme.weak))
                                        .font(.system(size: 14.5))
                                        .foregroundStyle(SkiffTheme.ink)
                                        .textFieldStyle(.plain)
                                        .textInputAutocapitalization(.never)
                                        .autocorrectionDisabled()
                                        .disabled(sent || busy)
                                        .accessibilityIdentifier("skiff-account-delete-identifier")
                                }
                            }
                            VStack(alignment: .leading, spacing: 6) {
                                Text(prompt).font(.subheadline).foregroundStyle(SkiffTheme.ink)
                                SkiffInputFrame {
                                    DeletionPhraseField(label: prompt, text: $confirmation)
                                        .disabled(busy).privacySensitive()
                                }
                            }
                        }
                        .padding(15)
                    }

                    ProfileGroup {
                        VStack(alignment: .leading, spacing: 12) {
                            if sent {
                                if !sentTo.isEmpty {
                                    Text(p.text("验证码已发送至 \(sentTo)", "Code sent to \(sentTo)"))
                                        .font(.system(size: 13.5))
                                        .foregroundStyle(SkiffTheme.inkMuted)
                                }
                                HStack(spacing: 8) {
                                    AccountCodeField(code: $code)
                                    AccountResendButton(retryAt: retryAt, busy: !valid) { Task { await send() } }
                                }
                                Button(role: .destructive) { if canDelete { confirm = true } } label: {
                                    Text(p.text("注销账号", "Delete Account"))
                                }
                                .buttonStyle(SkiffDangerButtonStyle(fullWidth: true, solid: true))
                                .disabled(!canDelete)
                                .accessibilityIdentifier("skiff-account-delete-review")
                            } else {
                                TimelineView(.periodic(from: .now, by: 1)) { context in
                                    let seconds = max(0, Int(ceil(retryAt.timeIntervalSince(context.date))))
                                    SkiffPrimaryButton(title: seconds > 0 ? p.text("\(seconds) 秒后重试", "Retry in \(seconds)s") : p.text("发送验证码", "Send code"),
                                                       fullWidth: true) {
                                        Task { await send() }
                                    }
                                    .disabled(!valid || seconds > 0)
                                    .accessibilityIdentifier("skiff-account-delete-send")
                                }
                            }
                        }
                        .padding(15)
                    }

                    if state.preview && sent {
                        Text(p.text("预览验证码：123456", "Preview code: 123456"))
                            .font(.system(size: 12.5))
                            .foregroundStyle(SkiffTheme.muted)
                    }
                }
                .padding(16)
                .frame(maxWidth: 560)
                .frame(maxWidth: .infinity)
            }
        }
        .navigationTitle(p.text("注销账号", "Delete Account"))
        .navigationBarTitleDisplayMode(.inline)
        .background(ProfileStyle.canvas.ignoresSafeArea())
        .scrollDismissesKeyboard(.interactively)
        .onAppear { session = state.session }
        .onDisappear { confirmation = "" }
        .onChange(of: current) { _, active in
            if !active { confirmation = ""; confirm = false }
        }
        .alert(p.text("永久注销账号？", "Permanently delete account?"), isPresented: $confirm) {
            Button(p.text("取消", "Cancel"), role: .cancel) { confirmation = "" }
                .keyboardShortcut(.defaultAction)
            Button(p.text("确认注销", "Delete Account"), role: .destructive) { Task { await delete() } }
                .disabled(!canDelete)
        } message: {
            Text(p.text("账号、所有设备会话和个人访问令牌将永久失效。", "Your account, device sessions and personal access tokens will be permanently revoked."))
        }
        .accountError($error, p: p)
    }

    private func send() async {
        guard valid, retryAt <= .now else { return }
        busy = true; defer { busy = false }
        do {
            let reply = try await model.read(AccountCodeReply.self, "/api/me/deletion/verification-codes", "POST", fields)
            retryAt = .now.addingTimeInterval(Double(reply.retry_after ?? 60)); sent = true; code = ""; sentTo = reply.identifier ?? ""
        } catch {
            if let delay = (error as? SkiffError)?.retryAfter { retryAt = .now.addingTimeInterval(Double(delay)) }
            self.error = error
        }
    }
    private func delete() async {
        guard canDelete else { return }
        confirmation = ""
        busy = true; defer { busy = false }
        do {
            var body = fields; body["verification_code"] = code
            try await model.raw("/api/me/deletion", "POST", body)
            guard current else { return }
            try await state.accountDeleted()
        } catch { self.error = error }
    }
}

private extension View {
    func accountError(_ error: Binding<Error?>, p: Preferences) -> some View {
        alert(p.text("提示", "Notice"), isPresented: Binding(get: { error.wrappedValue != nil }, set: { if !$0 { error.wrappedValue = nil } })) {
            Button(p.text("确定", "OK")) { error.wrappedValue = nil }
        } message: {
            if let value = error.wrappedValue {
                Text(accountErrorText(value, p: p))
            }
        }
    }
}

@MainActor private func accountErrorText(_ error: Error, p: Preferences) -> String {
    guard case SkiffError.http(let status, let payload) = error else { return p.message(error) }
    let reason = IdentityHTTPFailure.decode(payload)?.error ?? payload
    switch reason {
    case "reauthentication_failed", "invalid_verification_code", "invalid verification code", "code_expired":
        return p.text("验证码错误或已过期，请核对后重试。", "The code is incorrect or expired. Check it and try again.")
    case "invite_code_revoked": return p.text("邀请码已作废。", "This code has been revoked.")
    case "user_invites_disabled": return p.text("邀请已停用。", "Invitations have been disabled.")
    case "last_login_contact", "verified_contact_required":
        return p.text("请至少保留一种已验证的联系方式。", "Keep at least one verified contact.")
    case "identifier_in_use", "already_bound":
        return p.text("此联系方式已绑定，请更换后重试。", "This contact is already linked. Try another.")
    case "invalid_identifier":
        return p.text("请检查邮箱或手机号。", "Check your email or phone number.")
    case "delivery_failed":
        return p.text("验证码发送失败，请检查联系方式后重试。", "Could not send the code. Check the contact details and try again.")
    case "change_expired", "unknown_step", "verification_order":
        return p.text("验证流程已失效，请返回后重新开始。", "This verification has expired. Go back and start again.")
    case "reauthentication_unavailable":
        return p.text("请先验证邮箱或手机号。", "Verify an email address or phone number first.")
    default:
        switch status {
        case 400: return p.text("请核对填写的信息后重试。", "Check the information you entered and try again.")
        case 401: return p.text("身份验证失败，请重试。", "Identity verification failed. Try again.")
        case 403: return p.text("当前账号无法使用此账号中心功能。", "This account cannot use this account center feature.")
        case 429: return p.text("发送太频繁，请稍后重试。", "Too many requests. Try again later.")
        case 500..<600: return p.text("服务暂不可用，请稍后重试。", "Service unavailable. Try again later.")
        default: return p.text("操作失败，请稍后再试。", "The operation failed. Try again later.")
        }
    }
}

struct UserAvatarView: View {
    @EnvironmentObject private var state: AppState
    var size: CGFloat = 42
    var fallbackInitial: String = "S"
    var identifierPrefix: String = "skiff-user-avatar"
    var fallbackIcon: NavigationIcon? = nil
    var profileStyle = false
    @State private var image: UIImage?

    private var reloadKey: String {
        let profile = state.workspace.profile
        return "\(profile?.user_id ?? ""):\(profile?.avatar_sha256 ?? ""):\(state.userAvatarVersion)"
    }

    var body: some View {
        ZStack {
            if let image {
                Image(uiImage: image)
                    .resizable()
                    .scaledToFill()
            } else if let fallbackIcon {
                fallbackIcon.image()
                    .foregroundStyle(SkiffTheme.ink)
            } else {
                Text(fallbackInitial.isEmpty ? "S" : fallbackInitial)
                    .font(.system(size: profileStyle ? 19 : size >= 42 ? 16 : 13, weight: .semibold))
                    .foregroundStyle(profileStyle ? Color.white : SkiffTheme.ink)
            }
        }
        .frame(width: size, height: size)
        .background(profileStyle ? SkiffTheme.accent : SkiffTheme.selected, in: Circle())
        .clipShape(Circle())
        .overlay { if !profileStyle { Circle().strokeBorder(SkiffTheme.line, lineWidth: 1) } }
        .accessibilityIdentifier("\(identifierPrefix)-\(image != nil ? "custom" : "default")")
        .task(id: reloadKey) {
            guard let profile = state.workspace.profile, profile.hasCustomAvatar else {
                image = nil
                return
            }
            if let data = await state.userAvatarData(for: profile),
               let decoded = UIImage(data: data) {
                image = decoded
            } else {
                image = nil
            }
        }
    }
}

private struct AccountAvatarMenu: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let initial: String
    @State private var picking = false
    @State private var pickedItem: PhotosPickerItem?

    var body: some View {
        Menu {
            Button(p.text("更换头像", "Change Avatar"), systemImage: "photo") { picking = true }
                .accessibilityIdentifier("skiff-account-avatar-change")
            if state.workspace.profile?.hasCustomAvatar == true {
                Button(p.text("恢复默认头像", "Reset to Default"), systemImage: "arrow.counterclockwise") {
                    Task {
                        if await state.resetUserAvatar(preferences: p) {
                            state.showLocalToast(zh: "已恢复默认头像", en: "Default avatar restored", resourceType: "account", resourceID: "avatar")
                        }
                    }
                }.accessibilityIdentifier("skiff-account-avatar-reset")
            }
        } label: {
            UserAvatarView(size: 54, fallbackInitial: initial, identifierPrefix: "skiff-account-avatar", profileStyle: true)
                .overlay(alignment: .bottomTrailing) {
                    Group {
                        if state.userAvatarBusy { ProgressView().controlSize(.mini) }
                        else { Image(systemName: "camera.fill").font(.system(size: 10)).foregroundStyle(SkiffTheme.ink) }
                    }
                    .frame(width: 21, height: 21).background(ProfileStyle.subtle, in: Circle())
                    .overlay { Circle().strokeBorder(ProfileStyle.card, lineWidth: 2.5) }
                    .offset(x: 2, y: 2)
                }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(p.text("头像", "Avatar"))
        .accessibilityIdentifier("skiff-account-avatar-menu")
        .disabled(state.userAvatarBusy)
        .photosPicker(isPresented: $picking, selection: $pickedItem, matching: .images)
        .onChange(of: pickedItem) { _, item in
            guard let item else { return }
            pickedItem = nil
            Task {
                if let data = try? await item.loadTransferable(type: Data.self) {
                    if await state.uploadUserAvatar(rawData: data, preferences: p) {
                        state.showLocalToast(zh: "头像已更新", en: "Avatar updated", resourceType: "account", resourceID: "avatar")
                    }
                } else {
                    state.userAvatarError = p.text("无法读取所选图片，请重新选择。", "Could not read the selected photo. Try again.")
                }
            }
        }
    }
}
