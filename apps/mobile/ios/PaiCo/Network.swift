import Foundation
import CryptoKit
import Security
import UIKit

enum ChatRecovery {
    @TaskLocal static var deadline: Date?
    @TaskLocal static var canvasLookup = false
}

enum SkiffError: Error, Equatable {
    case invalidGateway, invalidResponse, invalidCallback, noChallenge, expired, storage, invalidInput, invalidNodeAlias
    case workspaceActionExpired, ellaUnavailable
    case http(Int, String)
    case persistedMessageFailure(Int, String, sessionID: String, messageID: String)
    case sessionEngineUnavailable(String?)
    case skillReferenced([NamedRef])
    case executionRoute(ExecutionRoute)
    case nodeDeletionProtected(NodeDeletionProtection)

    var retryAfter: Int? {
        guard case .http(429, let reason) = self else { return nil }
        return IdentityHTTPFailure.decode(reason)?.retryAfter ?? 60
    }
}

// Identity responses have several independent error fields. Keep them together in
// the existing HTTP error payload, without changing the business API's exact codes.
struct IdentityHTTPFailure: Codable {
    var error: String?
    var error_description: String?
    var code: String?
    var retryAfter: Int?

    var reason: String {
        [error, error_description, code].compactMap { $0 }.joined(separator: " ")
    }
    var rejectsRefreshToken: Bool {
        let rejected = ["invalid_grant", "invalid_token"]
        return rejected.contains(error ?? "") || rejected.contains(code ?? "")
    }
    static func decode(_ payload: String) -> Self? {
        try? JSONDecoder().decode(Self.self, from: Data(payload.utf8))
    }
    func encoded() -> String {
        guard let data = try? JSONEncoder().encode(self) else { return reason }
        return String(decoding: data, as: UTF8.self)
    }
    static func retrySeconds(_ header: String?) -> Int? {
        guard let header, let seconds = Int(header.trimmingCharacters(in: .whitespacesAndNewlines)), seconds >= 0 else { return nil }
        return seconds
    }
}
struct Gateway: Equatable {
    static let defaultOrigin = configuredOrigin(Bundle.main.object(forInfoDictionaryKey: "PaiCoGatewayOrigin") as? String)
    static func configuredOrigin(_ value: String?) -> String {
        (try? Gateway(value ?? "").origin) ?? AppEdition.fallbackOrigin
    }
    static let defaultClientID = "skiff-client"
    static let local = "http://127.0.0.1:28130"
    static let localClientID = "skiff-local-cli"
    let origin: String
    let clientID: String
    var downloadPage: URL? { origin.hasPrefix("https://") ? URL(string: origin + "/download", encodingInvalidCharacters: false) : nil }
    var redirect: String { origin + "/skiff/callback" }
    var resource: String { origin + "/api/skiff" }

    init(_ raw: String = Gateway.defaultOrigin, clientID: String = Gateway.defaultClientID) throws {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let parts = URLComponents(string: value),
              let host = parts.host, !host.isEmpty,
              parts.user == nil, parts.password == nil, parts.query == nil, parts.fragment == nil,
              parts.path.isEmpty || parts.path == "/",
              parts.scheme == "https" || (parts.scheme == "http" && ["127.0.0.1", "localhost", "::1", "[::1]"].contains(host))
        else { throw SkiffError.invalidGateway }
        var normalized = parts
        normalized.path = ""
        guard let address = normalized.string, !clientID.isEmpty else { throw SkiffError.invalidGateway }
        origin = address
        self.clientID = clientID
    }
}
struct AuthSession: Codable, Equatable {
    var token: String
    var email: String
    var expiresAt: Date
    var origin: String
    var refreshToken: String? = nil
    var clientID: String? = nil
    var valid: Bool { !token.isEmpty && expiresAt > Date() }
}
protocol SessionStore {
    func read() throws -> AuthSession?
    func write(_ value: AuthSession) throws
    func clear() throws
}

/// Select storage before the SwiftUI test host constructs Preferences or restores auth.
/// The normal app never shares its Keychain, preferences or files with automation.
struct SkiffStorage {
    enum Mode: Equatable { case production, isolatedPersistent, isolatedFresh }
    static let productionKeychainService = Bundle.main.bundleIdentifier ?? AppEdition.bundleID
    static let testNamespace = productionKeychainService + ".uitests"
    static let current = SkiffStorage(
        mode: mode(environment: ProcessInfo.processInfo.environment, arguments: ProcessInfo.processInfo.arguments)
    )

    let mode: Mode
    let namespace: String?
    let defaults: UserDefaults
    let documentsDirectory: URL
    let cachesDirectory: URL
    let applicationSupportDirectory: URL
    let temporaryDirectory: URL
    var isIsolated: Bool { mode != .production }

    static func mode(environment: [String: String], arguments: [String]) -> Mode {
        // Hosted XCTest launches must start blank, even if a previous automation
        // session has valid credentials. A separate UI acceptance launch may reuse
        // its own persistent session, never the normal app session.
        if environment["XCTestConfigurationFilePath"] != nil ||
            environment["XCTestSessionIdentifier"] != nil ||
            environment["XCTestBundlePath"] != nil ||
            environment["SKIFF_TEST_MODE"] == "fresh" ||
            arguments.contains("--ui-testing-fresh") || arguments.contains("--preview") {
            return .isolatedFresh
        }
        if environment["SKIFF_TEST_MODE"] == "1" || environment["SKIFF_TEST_MODE"] == "persistent" ||
            arguments.contains("--ui-testing") {
            return .isolatedPersistent
        }
        return .production
    }

    init(mode: Mode, testID: String? = nil) {
        // A test process cannot opt itself back into production storage.
        let mode = mode == .production
            ? Self.mode(environment: ProcessInfo.processInfo.environment, arguments: ProcessInfo.processInfo.arguments)
            : mode
        self.mode = mode
        let files = FileManager.default
        if mode == .production {
            namespace = nil
            defaults = .standard
            documentsDirectory = files.urls(for: .documentDirectory, in: .userDomainMask)[0]
            cachesDirectory = files.urls(for: .cachesDirectory, in: .userDomainMask)[0]
            applicationSupportDirectory = files.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            temporaryDirectory = files.temporaryDirectory
        } else {
            let suffix = testID ?? (mode == .isolatedFresh ? UUID().uuidString : nil)
            let name = Self.testNamespace + (suffix.map { "." + $0 } ?? "")
            namespace = name
            // Never fall back to .standard if a test suite cannot be created.
            defaults = UserDefaults(suiteName: name)!
            let base = mode == .isolatedFresh ? files.temporaryDirectory :
                files.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
            let root = base.appendingPathComponent("SkiffAutomation", isDirectory: true)
                .appendingPathComponent(name, isDirectory: true)
            documentsDirectory = root.appendingPathComponent("Documents", isDirectory: true)
            cachesDirectory = root.appendingPathComponent("Caches", isDirectory: true)
            applicationSupportDirectory = root.appendingPathComponent("Support", isDirectory: true)
            temporaryDirectory = root.appendingPathComponent("Temporary", isDirectory: true)
        }
    }

    func makeSessionStore() -> SessionStore {
        if mode == .isolatedFresh { return EphemeralSessionStore() }
        return KeychainStore(service: namespace ?? Self.productionKeychainService)
    }
}

final class EphemeralSessionStore: SessionStore {
    private let lock = NSLock()
    private var session: AuthSession?
    func read() throws -> AuthSession? { lock.withLock { session } }
    func write(_ value: AuthSession) throws { lock.withLock { session = value } }
    func clear() throws { lock.withLock { session = nil } }
}

struct KeychainStore: SessionStore {
    let service: String
    init(service: String? = nil) {
        let storage = SkiffStorage.current
        let requested = service ?? SkiffStorage.productionKeychainService
        // Even an accidental explicit reference to the production service in
        // a test host cannot read, update or delete actual credentials.
        self.service = requested == SkiffStorage.productionKeychainService && storage.isIsolated
            ? storage.namespace! : requested
    }
    private var query: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
         kSecAttrAccount as String: "session.v1"]
    }
    func read() throws -> AuthSession? {
        var q = query
        q[kSecReturnData as String] = true
        var result: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = result as? Data else { throw SkiffError.storage }
        return try JSONDecoder().decode(AuthSession.self, from: data)
    }
    func write(_ value: AuthSession) throws {
        let data = try JSONEncoder().encode(value)
        let status = SecItemUpdate(query as CFDictionary, [kSecValueData as String: data] as CFDictionary)
        if status == errSecItemNotFound {
            var q = query
            q[kSecValueData as String] = data
            q[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            guard SecItemAdd(q as CFDictionary, nil) == errSecSuccess else { throw SkiffError.storage }
        } else if status != errSecSuccess { throw SkiffError.storage }
    }
    func clear() throws {
        let status = SecItemDelete(query as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw SkiffError.storage }
    }
}
final class NoRedirect: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest, completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}
enum MobileConnectionFailure {
    private static func matches(_ error: Error, url: Set<URLError.Code>, posix: Set<Int32>) -> Bool {
        var cause: NSError? = error as NSError
        // URLSession often wraps the socket error in NSUnderlyingErrorKey.
        for _ in 0..<5 {
            guard let current = cause else { break }
            if current.domain == NSURLErrorDomain, url.contains(URLError.Code(rawValue: current.code)) { return true }
            if current.domain == NSPOSIXErrorDomain, let code = Int32(exactly: current.code), posix.contains(code) { return true }
            cause = current.userInfo[NSUnderlyingErrorKey] as? NSError
        }
        return false
    }

    static func isCancellation(_ error: Error) -> Bool {
        error is CancellationError || matches(error, url: [.cancelled], posix: [ECANCELED])
    }

    static func canReplay(_ error: Error) -> Bool {
        !isCancellation(error) && matches(error, url: [.networkConnectionLost, .cannotConnectToHost], posix: [ECONNABORTED, ECONNRESET])
    }

    static func isTransient(_ error: Error) -> Bool {
        isCancellation(error) || canReplay(error) || matches(error, url: [.notConnectedToInternet, .timedOut], posix: [])
    }
}

@MainActor @Observable final class UpgradeGate {
    nonisolated init() {}
    private(set) var required = false
    func requireUpdate() { required = true }
}

struct HTTPClient {
    enum ResourceRead { case complete, mapped, prefix }
    let upgrade = UpgradeGate()
    let seats = SeatAccess()
    let gateway: Gateway
    let transport: URLSession
    let acceptLanguage: @MainActor @Sendable () -> String
    let isForeground: @MainActor @Sendable () -> Bool
    init(gateway: Gateway, transport: URLSession? = nil,
         acceptLanguage: @escaping @MainActor @Sendable () -> String = { Locale.autoupdatingCurrent.identifier(.bcp47) },
         isForeground: @escaping @MainActor @Sendable () -> Bool = { UIApplication.shared.applicationState == .active }) {
        self.acceptLanguage = acceptLanguage
        self.isForeground = isForeground
        self.gateway = gateway
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.timeoutIntervalForRequest = 60
        config.timeoutIntervalForResource = 660
        self.transport = transport ?? URLSession(configuration: config, delegate: NoRedirect(), delegateQueue: nil)
    }
    static func form(_ fields: [String: String]) -> String {
        var parts = URLComponents()
        parts.queryItems = fields.sorted(by: { $0.key < $1.key }).map { URLQueryItem(name: $0.key, value: $0.value) }
        return (parts.percentEncodedQuery ?? "").replacingOccurrences(of: "+", with: "%2B")
    }
    static func segment(_ value: String) -> String {
        value.addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? ""
    }
    func request(_ path: String, method: String = "GET", body: Data? = nil,
                 contentType: String = "application/json", token: String? = nil) async throws -> Data {
        try await response(path, method: method, body: body, contentType: contentType, token: token).0
    }
    func response(_ path: String, method: String = "GET", body: Data? = nil,
                  contentType: String = "application/json", token: String? = nil,
                  headers: [String: String] = [:], resourceLimit: Int64? = nil, read: ResourceRead = .complete,
                  canvasChat: Bool = false, titleEdit: Bool = false,
                  secretAccess: (@MainActor () -> Bool)? = nil) async throws -> (Data, HTTPURLResponse) {
        guard path.hasPrefix("/"), !path.hasPrefix("//"),
              let url = URL(string: gateway.origin + path) else { throw SkiffError.invalidResponse }
        let models = method == "PATCH" && (url.path.hasPrefix("/api/v1/bots/") || url.path.hasSuffix("/state"))
        let pathParts = path.split(separator: "/")
        let deviceTools = pathParts.count >= 5 && pathParts[0] == "api" && pathParts[1] == "v1" && pathParts[2] == "nodes" && pathParts[4] == "tools"
        var req = URLRequest(url: url)
        let release = url.path == "/release/v1/public/apps/paico/check"
        let mcp = pathParts.prefix(3) == ["api", "v1", "mcp-servers"]
        let route = SeatAdmission.Request(method, path, subscriptions: SeatAccess.subscriptionRequests)
        let epoch = try await seats.begin(route)
        if route == .subscription {
            guard token?.isEmpty == false, headers.isEmpty, url.absoluteString == gateway.origin + path else {
                throw SkiffError.invalidResponse
            }
        }
        let protected = route == .seat || route == .subscription || path == "/api/me" || secretAccess != nil || titleEdit || canvasChat || ChatRecovery.canvasLookup || url.path == "/api/v1/bots" || url.path.hasSuffix("/retry-setup") || deviceTools || models || release || mcp || resourceLimit != nil
        if protected {
            if deviceTools && (url.query != nil || url.fragment != nil) { throw SkiffError.invalidResponse }
            req.cachePolicy = .reloadIgnoringLocalCacheData
            req.setValue("no-store", forHTTPHeaderField: "Cache-Control")
            req.httpShouldHandleCookies = false
            req.timeoutInterval = titleEdit && method == "POST" ? 60 : 25
        }
        req.httpMethod = method
        req.httpBody = body
        if url.path.hasPrefix("/identity-api/") || url.path == "/oauth2/token" {
            req.httpShouldHandleCookies = false
        }
        req.setValue(await acceptLanguage(), forHTTPHeaderField: "Accept-Language")
        await SeatAccess.identify(&req)
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        req.setValue(gateway.origin, forHTTPHeaderField: "Origin")
        if body != nil { req.setValue(contentType, forHTTPHeaderField: "Content-Type") }
        if let token { req.setValue("Bearer " + token, forHTTPHeaderField: "Authorization") }
        for (key, value) in headers { req.setValue(value, forHTTPHeaderField: key) }
        if path.hasSuffix("/chat") { req.timeoutInterval = 15 }
        if let deadline = ChatRecovery.deadline {
            let remaining = deadline.timeIntervalSinceNow
            guard remaining > 0 else { throw URLError(.timedOut) }
            req.timeoutInterval = min(remaining, 5)
        }
        if path == "/api/logout" { req.timeoutInterval = 5 }
        if route == .subscription { try await seats.check(epoch) }
        let (data, response): (Data, URLResponse)
        do {
            if let resourceLimit, read == .mapped {
                // URLSession stages in this app’s private sandbox. Unlink immediately,
                // retaining only a read-only mapping for the lifetime of the viewer.
                let (location, reply) = try await transport.download(for: req, delegate: NoRedirect())
                defer { try? FileManager.default.removeItem(at: location) }
                try Task.checkCancellation()
                let limit = (reply as? HTTPURLResponse)?.statusCode == 200 ? resourceLimit : 16_384
                guard try location.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0 <= limit else {
                    throw SkiffError.http(413, "TOO_LARGE")
                }
                data = try Data(contentsOf: location, options: .alwaysMapped)
                response = reply
            } else if let resourceLimit {
                let (bytes, reply) = try await transport.bytes(for: req, delegate: NoRedirect())
                defer { bytes.task.cancel() }
                let status = (reply as? HTTPURLResponse)?.statusCode
                let limit = [200, 206].contains(status) ? resourceLimit : 16_384
                let prefix = read == .prefix && status == 200
                guard prefix || reply.expectedContentLength <= limit else { throw SkiffError.http(413, "TOO_LARGE") }
                data = try await withTaskCancellationHandler {
                    var content = Data()
                    for try await byte in bytes {
                        guard content.count < limit else { throw SkiffError.http(413, "TOO_LARGE") }
                        content.append(byte)
                        if prefix && content.count == limit { break }
                    }
                    return content
                } onCancel: { bytes.task.cancel() }
                response = reply
            } else {
                if let secretAccess {
                    guard await secretAccess() else { throw CancellationError() }
                    try Task.checkCancellation()
                }
                (data, response) = try await transport.data(for: req, delegate: protected ? NoRedirect() : nil)
            }
        } catch {
            let idempotent = !protected && (method == "GET" ||
                (method == "POST" && url.path.hasPrefix("/api/v1/sessions/") && url.path.hasSuffix("/read")))
            guard idempotent, MobileConnectionFailure.canReplay(error), !Task.isCancelled, await isForeground() else { throw error }
            try await Task.sleep(for: .milliseconds(250))
            guard await isForeground() else { throw error }
            try Task.checkCancellation()
            try await seats.check(epoch)
            (data, response) = try await transport.data(for: req)
        }
        guard let http = response as? HTTPURLResponse else { throw SkiffError.invalidResponse }
        if route == .subscription && http.url != url { throw SkiffError.invalidResponse }
        if route == .subscription || (route == .business && path.hasPrefix("/api/")) {
            try await seats.check(epoch)
            if http.statusCode == 423,
               let failure = try? JSONDecoder().decode(IdentityHTTPFailure.self, from: data),
               failure.error == "seat_pending" || failure.code == "seat_pending" {
                await seats.recheck(epoch)
                throw CancellationError()
            }
        }
        if secretAccess != nil {
            guard http.url == url else { throw SkiffError.invalidResponse }
            if [409, 503].contains(http.statusCode) {
                struct Failure: Decodable { let code: String }
                let code = (try? JSONDecoder().decode(Failure.self, from: data))?.code
                if code == "node_offline" { throw DeviceSecrets.Failure.offline }
                if http.statusCode == 409, method == "PUT", code == "secret_exists" { throw DeviceSecrets.Failure.duplicate }
            }
            if [401, 403].contains(http.statusCode) { throw DeviceSecrets.Failure.denied }
            if method == "GET", http.statusCode != 200 { throw SkiffError.http(http.statusCode, "") }
            guard http.statusCode == 200 || (method == "DELETE" && http.statusCode == 204) else { throw SkiffError.invalidResponse }
            return (data, http)
        }
        if canvasChat, (200..<300).contains(http.statusCode), http.statusCode != 202 { throw SkiffError.invalidResponse }
        // A release response must first pass the active channel check.
        if http.statusCode == 426 && !release { await upgrade.requireUpdate() }
        guard (200..<300).contains(http.statusCode) else {
            struct Failure: Decodable { var error: String?; var error_description: String?; var code: String?; var status: String?; var bots: [NamedRef]?; var execution_route: ExecutionRoute?; var session_id: String?; var message_id: String? }
            let failure = try? JSONDecoder().decode(Failure.self, from: data)
            if mcp || titleEdit || resourceLimit != nil { throw SkiffError.http(http.statusCode, failure?.code ?? "") }
            if deviceTools {
                if http.statusCode == 401 { throw SkiffError.http(401, "") }
                if http.statusCode == 404 && path.hasSuffix("/cancel") { throw DeviceToolFailure.loginNotFound }
                throw DeviceToolFailure.http(http.statusCode, code: failure?.code ?? failure?.error)
            }
            if models && http.statusCode == 401 { throw SkiffError.http(401, "") }
            if path.hasSuffix("/chat"), let failure {
                let fallbackCodes = ["bad_gateway", "identity_unavailable", "protection_state_unavailable",
                                     "rate_limit_exceeded", "concurrency_limit_exceeded", "duplicate_request_limit_exceeded",
                                     "request_body_too_large", "insufficient_scope", "unauthorized", "invalid_access_token",
                                     "invalid_request_path", "workload_principal_not_supported",
                                     "SESSION_CLOSED", "SESSION_ENGINE_UNAVAILABLE", "PAI_HOST_OFFLINE", "VERSION_CONFLICT"]
                let code = failure.code.flatMap { $0.isEmpty ? nil : $0 } ?? fallbackCodes.first { $0 == failure.error } ?? ""
                if let sessionID = failure.session_id, let messageID = failure.message_id, !messageID.isEmpty {
                    throw SkiffError.persistedMessageFailure(http.statusCode, code, sessionID: sessionID, messageID: messageID)
                }
                if http.statusCode == 409, failure.execution_route == nil, failure.status != "expired" {
                    if code == "SESSION_ENGINE_UNAVAILABLE" {
                        throw SkiffError.sessionEngineUnavailable(failure.error == code ? nil : failure.error)
                    }
                    throw SkiffError.http(409, code)
                }
                if http.statusCode >= 500 { throw SkiffError.http(http.statusCode, code) }
            }
            if http.statusCode == 409, failure?.status == "expired" { throw SkiffError.workspaceActionExpired }
            if http.statusCode == 409, let bots = failure?.bots { throw SkiffError.skillReferenced(bots) }
            if http.statusCode == 409, let route = failure?.execution_route { throw SkiffError.executionRoute(route) }
            if http.statusCode == 409, failure?.code == "SESSION_ENGINE_UNAVAILABLE" || failure?.error == "SESSION_ENGINE_UNAVAILABLE" {
                let message = failure?.error == "SESSION_ENGINE_UNAVAILABLE" ? failure?.error_description : failure?.error ?? failure?.error_description
                throw SkiffError.sessionEngineUnavailable(message)
            }
            if http.statusCode == 409, failure?.code == "SESSION_CLOSED" || failure?.error == "SESSION_CLOSED" {
                throw SkiffError.http(409, "SESSION_CLOSED")
            }
            let reason = failure?.code
            let code = reason ?? (failure?.error == "invalid_grant" || failure?.error == "invalid_token" ? failure?.error : failure?.error_description ?? failure?.error) ?? ""
            if let sessionID = failure?.session_id, let messageID = failure?.message_id, [413, 503].contains(http.statusCode) { throw SkiffError.persistedMessageFailure(http.statusCode, code, sessionID: sessionID, messageID: messageID) }
            if ["/login", "/login/codes", "/login/activate", "/oauth2/authorize", "/oauth2/token"].contains(url.path)
                || url.path.hasPrefix("/oauth2/providers/") || url.path.hasPrefix("/identity-api/") {
                let detail = IdentityHTTPFailure(error: failure?.error, error_description: failure?.error_description,
                    code: failure?.code, retryAfter: http.statusCode == 429 ? IdentityHTTPFailure.retrySeconds(http.value(forHTTPHeaderField: "Retry-After")) : nil)
                throw SkiffError.http(http.statusCode, detail.encoded())
            }
            throw SkiffError.http(http.statusCode, code)
        }
        return (data, http)
    }
    func json(_ path: String, method: String = "POST", fields: [String: Any], token: String? = nil) async throws -> Data {
        let canvas = path.hasSuffix("/chat") && fields["canvas_states"] != nil
        let body = try JSONSerialization.data(withJSONObject: fields, options: canvas ? [.withoutEscapingSlashes] : [])
        return try await response(path, method: method, body: body, token: token, canvasChat: canvas).0
    }
}

struct PKCE {
    let verifier: String
    let state: String
    let nonce: String
    var challenge: String { Self.base64(Data(SHA256.hash(data: Data(verifier.utf8)))) }
    static func base64(_ data: Data) -> String {
        data.base64EncodedString().replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
    }
    static func random(_ count: Int) throws -> String {
        var bytes = [UInt8](repeating: 0, count: count)
        let status = bytes.withUnsafeMutableBytes { SecRandomCopyBytes(kSecRandomDefault, count, $0.baseAddress!) }
        guard status == errSecSuccess else { throw SkiffError.storage }
        return base64(Data(bytes))
    }
    static func fresh(statePrefix: String = "") throws -> PKCE {
        try .init(verifier: random(64), state: statePrefix + random(24), nonce: random(24))
    }
}
@MainActor protocol RefreshBackgroundTasks {
    func beginBackgroundTask(expirationHandler handler: (@MainActor @Sendable () -> Void)?) -> UIBackgroundTaskIdentifier
    func endBackgroundTask(_ identifier: UIBackgroundTaskIdentifier)
}
extension UIApplication: RefreshBackgroundTasks {}

actor AuthService {
    private let backgroundTasks: RefreshBackgroundTasks?
    let http: HTTPClient
    private let store: SessionStore
    private var session: AuthSession?
    private var pending: (id: String, attempt: LoginAttempt)?
    private var generation = 0
    private var refreshFlight: Task<AuthSession, Error>?
    private var accountRefreshFlight: Task<String, Error>?
    private var accountBearer: (token: String, expiry: Date)?
    private var renewal: (@Sendable (AuthSession) async -> Void)?
    private struct Tokens: Decodable {
        var access_token: String; var expires_in: Double?; var refresh_token: String?
    }
    func onRenewal(_ handler: (@Sendable (AuthSession) async -> Void)?) { renewal = handler }
    init(gateway: Gateway, store: SessionStore = SkiffStorage.current.makeSessionStore(), transport: URLSession? = nil,
         backgroundTasks: RefreshBackgroundTasks? = nil,
         acceptLanguage: @escaping @MainActor @Sendable () -> String = { Locale.autoupdatingCurrent.identifier(.bcp47) },
         isForeground: @escaping @MainActor @Sendable () -> Bool = { UIApplication.shared.applicationState == .active }) {
        self.backgroundTasks = backgroundTasks
        http = HTTPClient(gateway: gateway, transport: transport, acceptLanguage: acceptLanguage, isForeground: isForeground)
        self.store = store
    }
    func restore() throws -> AuthSession? {
        let value = try store.read()
        guard let value else { session = nil; return nil }
        guard (value.valid || value.refreshToken != nil), value.origin == http.gateway.origin,
              (value.clientID == nil && value.refreshToken == nil) || value.clientID == http.gateway.clientID else { try clear(); return nil }
        session = value
        return value
    }
    struct Provider: Decodable {
        let provider_id, type, name: String
    }
    struct LoginAttempt {
        let identifier: String
        let pkce: PKCE
        let generation: Int
    }
    struct PendingInvite {
        fileprivate let ticket: String
        fileprivate let attempt: LoginAttempt
        let expiresAt: Date
    }
    enum LoginResult {
        case signedIn(AuthSession)
        case invite(PendingInvite)
    }
    func loginOptions() async throws -> [Provider] {
        struct Reply: Decodable { let login_options: [Provider] }
        let g = http.gateway
        let query = HTTPClient.form(["client_id": g.clientID, "redirect_uri": g.redirect])
        return try JSONDecoder().decode(Reply.self, from: await http.request("/oauth2/login-options?" + query)).login_options
    }
    private func beginLogin(_ identifier: String = "", browser: Bool = false) throws -> LoginAttempt {
        generation += 1
        pending = nil
        return try LoginAttempt(identifier: identifier, pkce: .fresh(statePrefix: browser ? "paico-ios." : ""), generation: generation)
    }
    private func authorization(_ attempt: LoginAttempt, provider: String) -> [String: String] {
        let g = http.gateway, pkce = attempt.pkce
        return ["client_id": g.clientID, "response_type": "code", "redirect_uri": g.redirect, "identity_provider": provider,
                "scope": "openid profile skiff.access", "resource": g.resource, "state": pkce.state,
                "nonce": pkce.nonce, "code_challenge": pkce.challenge, "code_challenge_method": "S256"]
    }
    func sendCode(_ identifier: String) async throws {
        let attempt = try beginLogin(identifier)
        let query = HTTPClient.form(authorization(attempt, provider: "self"))
        struct Challenge: Decodable { var login_challenge: String }
        let challenge = try JSONDecoder().decode(Challenge.self, from: await http.request("/oauth2/authorize?" + query))
        guard !challenge.login_challenge.isEmpty, attempt.generation == generation else { throw SkiffError.invalidResponse }
        _ = try await http.json("/login/codes", fields: ["identifier": identifier, "login_challenge": challenge.login_challenge])
        guard attempt.generation == generation else { throw SkiffError.noChallenge }
        pending = (challenge.login_challenge, attempt)
    }
    func login(identifier: String, code: String) async throws -> LoginResult {
        guard let pending, pending.attempt.identifier == identifier else { throw SkiffError.noChallenge }
        return try await verify("/login", fields: ["identifier": identifier, "login_challenge": pending.id,
                                                  "verification_code": code], attempt: pending.attempt)
    }
    func login(provider: String, identityToken: @MainActor (String) async throws -> String) async throws -> LoginResult {
        struct Transaction: Decodable { let transaction_id, nonce: String }
        let attempt = try beginLogin()
        let path = "/oauth2/providers/" + HTTPClient.segment(provider) + "/id-token"
        // The form contract, unlike the transaction JSON, carries the required resource audience.
        let form = HTTPClient.form(authorization(attempt, provider: provider))
        let data = try await http.request(path + "/transactions", method: "POST", body: Data(form.utf8),
                                          contentType: "application/x-www-form-urlencoded")
        let transaction = try JSONDecoder().decode(Transaction.self, from: data)
        guard generation == attempt.generation, !transaction.transaction_id.isEmpty, !transaction.nonce.isEmpty else {
            throw SkiffError.invalidResponse
        }
        let token = try await identityToken(transaction.nonce)
        guard generation == attempt.generation, !token.isEmpty else { throw SkiffError.invalidCallback }
        return try await verify(path, fields: ["transaction_id": transaction.transaction_id, "id_token": token], attempt: attempt)
    }
    func login(provider: String, invite: String?, browser: @MainActor (URL) async throws -> URL) async throws -> LoginResult {
        let attempt = try beginLogin(browser: true)
        var fields = authorization(attempt, provider: provider)
        fields["invite"] = invite
        guard let url = URL(string: http.gateway.origin + "/oauth2/authorize?" + HTTPClient.form(fields)) else {
            throw SkiffError.invalidGateway
        }
        let reply = try await browser(url)
        guard let callback = URLComponents(url: reply, resolvingAgainstBaseURL: false),
              callback.scheme == "skiff", callback.host == "callback", callback.path.isEmpty,
              callback.port == nil, callback.user == nil, callback.password == nil, callback.fragment == nil,
              let items = callback.queryItems, Set(items.map(\.name)).count == items.count,
              items.first(where: { $0.name == "state" })?.value == attempt.pkce.state else { throw SkiffError.invalidCallback }
        if let error = items.first(where: { $0.name == "error" }) {
            if error.value == "access_denied" { throw CancellationError() }
            throw SkiffError.invalidCallback
        }
        guard let code = items.first(where: { $0.name == "code" })?.value else { throw SkiffError.invalidCallback }
        return .signedIn(try await exchange(code, attempt: attempt))
    }
    private func verify(_ path: String, fields: [String: String], attempt: LoginAttempt) async throws -> LoginResult {
        let (data, response) = try await http.response(path, method: "POST", body: JSONEncoder().encode(fields))
        guard generation == attempt.generation else { throw SkiffError.noChallenge }
        pending = nil
        if response.statusCode == 202 {
            struct Reply: Decodable { let status, pending_invite_ticket: String; let expires_in: Int }
            let reply = try JSONDecoder().decode(Reply.self, from: data)
            guard reply.status == "invite_required", !reply.pending_invite_ticket.isEmpty,
                  !reply.pending_invite_ticket.contains(where: \.isWhitespace), reply.expires_in > 0 else {
                throw SkiffError.invalidResponse
            }
            return .invite(.init(ticket: reply.pending_invite_ticket, attempt: attempt,
                                 expiresAt: .now.addingTimeInterval(Double(min(600, reply.expires_in)))))
        }
        guard response.statusCode == 200 else { throw SkiffError.invalidResponse }
        return .signedIn(try await finish(data, attempt: attempt))
    }
    func activate(_ invite: PendingInvite, code: String) async throws -> AuthSession {
        guard generation == invite.attempt.generation, invite.expiresAt > .now else { throw SkiffError.noChallenge }
        let fields = ["pending_invite_ticket": invite.ticket, "invite_code": InviteRegistration.normalize(code)]
        let (data, response) = try await http.response("/login/activate", method: "POST", body: JSONEncoder().encode(fields))
        guard response.statusCode == 200 else { throw SkiffError.invalidResponse }
        return try await finish(data, attempt: invite.attempt)
    }
    private func finish(_ data: Data, attempt: LoginAttempt) async throws -> AuthSession {
        struct Parameters: Decodable { let state, code: String }
        struct Callback: Decodable { let redirect_uri: String; let response_parameters: Parameters? }
        let callback = try JSONDecoder().decode(Callback.self, from: data)
        let params = try callback.response_parameters ?? JSONDecoder().decode(Parameters.self, from: data)
        guard callback.redirect_uri == http.gateway.redirect, params.state == attempt.pkce.state else {
            throw SkiffError.invalidCallback
        }
        return try await exchange(params.code, attempt: attempt)
    }
    private func exchange(_ code: String, attempt: LoginAttempt) async throws -> AuthSession {
        guard generation == attempt.generation, !code.isEmpty else { throw SkiffError.invalidCallback }
        generation += 1
        let current = generation, g = http.gateway
        let form = HTTPClient.form(["grant_type": "authorization_code", "code": code,
                    "redirect_uri": g.redirect, "client_id": g.clientID, "code_verifier": attempt.pkce.verifier, "resource": g.resource])
        let tokens = try JSONDecoder().decode(Tokens.self, from: await http.request("/oauth2/token", method: "POST",
                     body: Data(form.utf8), contentType: "application/x-www-form-urlencoded"))
        let expiry = tokens.expires_in ?? 3600
        guard current == generation, !tokens.access_token.isEmpty, expiry > 0 else { throw SkiffError.invalidResponse }
        let value = AuthSession(token: tokens.access_token, email: attempt.identifier, expiresAt: Date().addingTimeInterval(expiry),
                                origin: g.origin, refreshToken: tokens.refresh_token, clientID: g.clientID)
        try store.write(value)
        session = value
        return value
    }
    func clear() throws {
        generation += 1
        pending = nil
        refreshFlight?.cancel(); refreshFlight = nil
        accountRefreshFlight?.cancel(); accountRefreshFlight = nil; accountBearer = nil
        renewal = nil
        session = nil
        try store.clear()
    }
    // Remove persistent credentials before a cancellable network operation.
    // A failed cancellation can only retry the detached login in memory.
    func detachSeatLogin() async throws -> AuthSession? {
        let epoch = generation
        if let refreshFlight { _ = try? await refreshFlight.value }
        guard epoch == generation else { throw CancellationError() }
        let previous = session
        try clear()
        return previous
    }
    func logout() async throws {
        let previous = session
        try clear()
        if let previous { _ = try? await http.request("/api/logout", method: "POST", token: previous.token) }
    }
    // Cancelling a caller must not interrupt rotation between the POST and Keychain write.
    private func refreshTask<T>(_ exchange: @escaping () async throws -> T) -> Task<T, Error> {
        Task { @MainActor [backgroundTasks] in
            let app = backgroundTasks ?? (SkiffStorage.current.isIsolated ? nil : UIApplication.shared)
            var id = UIBackgroundTaskIdentifier.invalid
            @MainActor func finish() {
                guard id != .invalid else { return }
                app?.endBackgroundTask(id)
                id = .invalid
            }
            id = app?.beginBackgroundTask { finish() } ?? .invalid
            defer { finish() }
            return try await exchange()
        }
    }
    func validSession(rejectedToken: String? = nil) async throws -> AuthSession {
        let epoch = generation
        while let flight = accountRefreshFlight {
            // A failed account entitlement exchange does not invalidate business auth.
            _ = try? await flight.value
            guard generation == epoch else { throw SkiffError.expired }
        }
        if let refreshFlight {
            do { return try await refreshFlight.value }
            catch SkiffError.expired { throw SkiffError.expired }
            catch {
                if rejectedToken == nil, let session, session.valid { return session }
                throw error
            }
        }
        guard let value = session else { throw SkiffError.expired }
        if let rejectedToken, rejectedToken != value.token, value.valid { return value }
        if rejectedToken == nil, value.expiresAt.timeIntervalSinceNow > 120 { return value }
        guard let refreshToken = value.refreshToken, !refreshToken.isEmpty else {
            if rejectedToken == nil, value.valid { return value }
            try clear(); throw SkiffError.expired
        }
        try Task.checkCancellation() // The scene may have paused while waiting for the account exchange.
        let g = http.gateway
        let task = refreshTask { [self] in
            defer { if generation == epoch { refreshFlight = nil } }
            let form = HTTPClient.form(["grant_type": "refresh_token", "refresh_token": refreshToken,
                                       "client_id": g.clientID, "resource": g.resource])
            do {
                let data = try await http.request("/oauth2/token", method: "POST",
                    body: Data(form.utf8), contentType: "application/x-www-form-urlencoded")
                let tokens = try JSONDecoder().decode(Tokens.self, from: data)
                let expiry = tokens.expires_in ?? 900
                guard generation == epoch else { throw SkiffError.expired }
                guard !tokens.access_token.isEmpty, expiry > 0 else { throw SkiffError.invalidResponse }
                var next = value
                next.token = tokens.access_token; next.refreshToken = tokens.refresh_token ?? refreshToken
                next.expiresAt = Date().addingTimeInterval(expiry); next.clientID = g.clientID
                try store.write(next)
                session = next
                if let renewal { Task { await renewal(next) } }
                return next
            } catch SkiffError.http(_, let error) where error == "invalid_grant" || error == "invalid_token" || IdentityHTTPFailure.decode(error)?.rejectsRefreshToken == true {
                if generation == epoch { try clear() }
                throw SkiffError.expired
            } catch {
                guard generation == epoch else { throw SkiffError.expired }
                throw error
            }
        }
        refreshFlight = task
        do { return try await task.value }
        catch SkiffError.expired { throw SkiffError.expired }
        catch {
            if rejectedToken == nil, generation == epoch, value.valid { return value }
            throw error
        }
    }
    /// Both resource exchanges serialize against the same rotating refresh token.
    /// The actor alone is not sufficient: awaiting HTTP permits actor reentrancy.
    func accountToken(rejectedToken: String? = nil) async throws -> String {
        let epoch = generation
        while let flight = refreshFlight {
            _ = try? await flight.value
            guard generation == epoch else { throw SkiffError.expired }
        }
        if let flight = accountRefreshFlight { return try await flight.value }
        if let bearer = accountBearer, bearer.token != rejectedToken,
           bearer.expiry.timeIntervalSinceNow > 30 { return bearer.token }
        guard let value = session else { throw SkiffError.expired }
        guard let refresh = value.refreshToken, !refresh.isEmpty else { throw SkiffError.invalidInput }
        let g = http.gateway
        let task = refreshTask { [self] in
            defer { if generation == epoch { accountRefreshFlight = nil } }
            let form = HTTPClient.form(["grant_type": "refresh_token", "refresh_token": refresh,
                                        "client_id": g.clientID, "resource": g.origin + "/api/me",
                                        "scope": "account:read account:write"])
            do {
                let body = Data(form.utf8)
                let data: Data
                do {
                    data = try await http.request("/identity-api/oauth2/token", method: "POST", body: body, contentType: "application/x-www-form-urlencoded")
                } catch SkiffError.http(404, _) {
                    data = try await http.request("/oauth2/token", method: "POST", body: body, contentType: "application/x-www-form-urlencoded")
                }
                let tokens = try JSONDecoder().decode(Tokens.self, from: data)
                let expiry = tokens.expires_in ?? 900
                guard generation == epoch else { throw SkiffError.expired }
                guard !tokens.access_token.isEmpty, expiry > 0 else { throw SkiffError.invalidResponse }
                var next = value
                next.refreshToken = tokens.refresh_token ?? refresh
                try store.write(next)
                session = next
                accountBearer = (tokens.access_token, Date().addingTimeInterval(expiry))
                return tokens.access_token
            } catch SkiffError.http(_, let error) where error == "invalid_grant" || error == "invalid_token" || IdentityHTTPFailure.decode(error)?.rejectsRefreshToken == true {
                if generation == epoch { try clear() }
                throw SkiffError.expired
            }
        }
        accountRefreshFlight = task
        return try await task.value
    }
    func accountRequest(_ path: String, method: String = "GET", body: Data? = nil) async throws -> Data {
        guard path.hasPrefix("/api/"), !path.contains("..") else { throw SkiffError.invalidResponse }
        let epoch = generation
        let token = try await accountToken()
        guard generation == epoch else { throw SkiffError.expired }
        let result: Data
        do {
            result = try await http.request("/identity-api" + path, method: method, body: body, token: token)
        } catch SkiffError.http(401, let reason) where ["invalid bearer token", "invalid_token"].contains(IdentityHTTPFailure.decode(reason)?.error ?? reason) {
            guard generation == epoch else { throw SkiffError.expired }
            let renewed = try await accountToken(rejectedToken: token)
            guard generation == epoch else { throw SkiffError.expired }
            result = try await http.request("/identity-api" + path, method: method, body: body, token: renewed)
        }
        guard generation == epoch else { throw SkiffError.expired }
        return result
    }

    private func authorized<T>(replay: Bool = true, _ operation: (String) async throws -> T) async throws -> T {
        let current = generation
        let value = try await validSession()
        do {
            let result = try await operation(value.token)
            guard generation == current else { throw SkiffError.expired }
            return result
        } catch SkiffError.http(401, _) {
            guard replay else { throw SkiffError.expired }
            guard generation == current else { throw SkiffError.expired }
            let renewed = try await validSession(rejectedToken: value.token)
            let result = try await operation(renewed.token)
            guard generation == current else { throw SkiffError.expired }
            return result
        }
    }
    func sessionTitle(_ path: String, method: String, fields: [String: String], active: @MainActor () -> Bool) async throws -> Data {
        try await sessionRequest(path, method: method, fields: fields, expected: 200, active: active)
    }

    func sessionRequest(_ path: String, method: String, fields: [String: String]?, expected: Int, active: @MainActor () -> Bool) async throws -> Data {
        let epoch = generation
        return try await authorized(replay: method == "GET") { token in
            guard await active(), generation == epoch else { throw CancellationError() }
            try Task.checkCancellation()
            let (data, response) = try await http.response(path, method: method, body: fields.map { try JSONEncoder().encode($0) },
                                                           token: token, titleEdit: true)
            guard response.statusCode == expected else { throw SkiffError.invalidResponse }
            return data
        }
    }

    func resource(_ card: MessageResource, item: MessageResource.Item? = nil,
                  action: MessageResource.Action? = nil, active: @MainActor () -> Bool) async throws -> Data {
        let current = generation
        let body = try action.map { _ in try JSONEncoder().encode(["rev": card.rev]) }
        let suffix = item?.suffix ?? action.map { "/" + $0.rawValue } ?? ""
        let limit = item?.size_bytes ?? 1_048_576
        guard card.valid(for: card.id), action.map(card.actions.contains) != false,
              item.map({ (card.kind == .files ? card.items : card.versions)?.contains($0) == true }) != false
        else { throw SkiffError.invalidInput }
        return try await authorized(replay: action == nil) { token in
            try Task.checkCancellation()
            guard await active(), current == generation else { throw CancellationError() }
            let (data, response) = try await http.response(card.path + suffix, method: body == nil ? "GET" : "POST",
                body: body, token: token, headers: ["Accept": "*/*"], resourceLimit: limit)
            guard response.statusCode == 200, item == nil || data.count == limit else { throw SkiffError.http(0, "INTERRUPTED") }
            return data
        }
    }

    func filePreview(_ card: MessageResource, item: MessageResource.Item, kind: FilePreview.Kind,
                     range: Range<Int64>? = nil, active: @MainActor () -> Bool) async throws -> (Data, HTTPURLResponse) {
        guard card.kind == .files, card.valid(for: card.id), card.items?.contains(item) == true,
              (kind == .video) == (range != nil) else { throw SkiffError.invalidInput }
        guard item.size_bytes <= 512 * 1_048_576 else { throw SkiffError.http(413, "TOO_LARGE") }
        var headers = ["Accept": "*/*", "Accept-Encoding": "identity"]
        let text = kind == .text || kind == .markdown
        // One lookahead byte detects an unmarked, chunked overflow. It never reaches a renderer.
        var limit = text ? FilePreview.textLimit + 1 : item.size_bytes
        if let range {
            guard !range.isEmpty, range.lowerBound >= 0, range.upperBound <= item.size_bytes,
                  range.count <= 524_288 else { throw SkiffError.invalidInput }
            headers["Range"] = "bytes=\(range.lowerBound)-\(range.upperBound - 1)"
            limit = Int64(range.count)
        }
        let epoch = generation
        return try await authorized { token in
            guard await active(), epoch == generation else { throw CancellationError() }
            try Task.checkCancellation()
            let (data, response) = try await http.response(card.path + item.suffix + "?preview=1",
                token: token, headers: headers, resourceLimit: limit,
                read: text ? .prefix : kind == .video ? .complete : .mapped)
            if let range {
                let expected = "bytes \(range.lowerBound)-\(range.upperBound - 1)/\(item.size_bytes)"
                guard response.statusCode == 206, response.value(forHTTPHeaderField: "Content-Range") == expected,
                      response.value(forHTTPHeaderField: "Accept-Ranges")?.lowercased() == "bytes",
                      response.value(forHTTPHeaderField: "Content-Length") == String(limit) else { throw SkiffError.http(0, "INTERRUPTED") }
            } else if response.statusCode != 200 { throw SkiffError.invalidResponse }
            guard text || data.count == limit else { throw SkiffError.http(0, "INTERRUPTED") }
            guard kind.accepts(response.mimeType) else { throw SkiffError.http(415, "UNSUPPORTED") }
            return (data, response)
        }
    }

    func canvas(_ card: MessageResource, version: Int, replyID: String? = nil, edit: CanvasState.Snapshot? = nil) async throws -> Data {
        guard card.valid(for: card.id), card.versions?.last?.version == version,
              let item = card.versions?.last, item.canvas != nil else { throw SkiffError.invalidInput }
        if replyID != nil && (item.canvas?.mode != "standalone" || edit != nil) { throw SkiffError.invalidInput }
        let scope = replyID.map { "?reply_id=" + HTTPClient.segment($0) } ?? ""
        let body = try edit.map { edit -> Data in
            guard edit.version == version, edit.message_id == card.id, item.canvas?.mode == "isolated" else {
                throw SkiffError.invalidInput
            }
            var fields = try edit.fields()
            fields.removeValue(forKey: "message_id")
            fields.removeValue(forKey: "version")
            return try JSONSerialization.data(withJSONObject: fields, options: [.withoutEscapingSlashes])
        }
        return try await authorized(replay: body == nil) { token in
            try Task.checkCancellation()
            let (data, reply) = try await http.response(card.path + item.suffix + "/canvas" + scope,
                method: body == nil ? "GET" : "PUT", body: body, token: token,
                resourceLimit: body == nil ? 6_291_456 : 4096)
            guard reply.statusCode == 200 else { throw SkiffError.invalidResponse }
            return data
        }
    }

    func deviceSecrets(_ node: String, name: String? = nil, body: Data? = nil,
                       active: @escaping @MainActor () -> Bool) async throws -> Data {
        guard HostSnapshot.validNodeID(node), name.map(DeviceSecret.validName) ?? (body == nil) else { throw SkiffError.invalidInput }
        let path = Repository.base + "/nodes/" + HTTPClient.segment(node) + "/secrets" + (name.map { "/" + HTTPClient.segment($0) } ?? "")
        let method = name == nil ? "GET" : body == nil ? "DELETE" : "PUT"
        let owner = generation
        return try await authorized(replay: false) { token in
            guard owner == generation else { throw SkiffError.expired }
            return try await http.response(path, method: method, body: body, token: token, secretAccess: active).0
        }
    }

    func mcpClient() -> MCPClient {
        let owner = generation
        return { request in
            try await self.sendMCP(request, owner: owner)
        }
    }

    private func sendMCP(_ request: MCPRequest, owner: Int) async throws -> Data {
        guard generation == owner else { throw SkiffError.expired }
        return try await authorized(replay: request.method == "GET") { token in
            try Task.checkCancellation()
            guard generation == owner else { throw SkiffError.expired }
            let (data, response) = try await http.response(request.path, method: request.method, body: request.body, token: token)
            guard response.statusCode == request.status else { throw SkiffError.invalidResponse }
            return data
        }
    }

    struct DeviceToolsAuthorization: Sendable {
        fileprivate let generation: Int
        fileprivate let fallback: String
    }
    func deviceToolsAuthorization() throws -> DeviceToolsAuthorization {
        guard let session else { throw SkiffError.expired }
        return .init(generation: generation, fallback: session.token)
    }
    func deviceToolsRequest(_ route: DeviceToolsRoute, node: String, authorization: DeviceToolsAuthorization) async throws -> Data {
        let (path, method) = route.request(node)
        // A stale attempt may only release its own session, never use the next owner's bearer.
        func send(_ token: String) async throws -> Data {
            try Task.checkCancellation()
            return try await http.request(path, method: method, token: token)
        }
        let current: AuthSession
        do {
            guard generation == authorization.generation else { throw SkiffError.expired }
            current = try await validSession()
            guard generation == authorization.generation else { throw SkiffError.expired }
        } catch {
            if route.isCancel { return try await send(authorization.fallback) }
            throw error
        }
        do { return try await send(current.token) }
        catch SkiffError.http(401, _) {
            guard generation == authorization.generation else { throw SkiffError.expired }
            let renewed = try await validSession(rejectedToken: current.token)
            guard generation == authorization.generation else { throw SkiffError.expired }
            return try await send(renewed.token)
        }
        // Don't discard a late start receipt here: the controller uses its ID to cancel.
    }
    func hostWrite(_ path: String, method: String, fields: [String: Any]?, headers: [String: String] = [:]) async throws -> Data {
        let body = try fields.map { try JSONSerialization.data(withJSONObject: $0) }
        return try await authorized(replay: false) { token in
            let (data, response) = try await http.response(path, method: method, body: body, token: token, headers: headers)
            if path.hasSuffix("/retry-setup") { return data }
            guard response.statusCode == 200 || (method == "POST" && response.statusCode == 201) else {
                throw SkiffError.invalidResponse
            }
            return data
        }
    }
    func deviceCommand(_ path: String, fields: [String: Any]) async throws -> (Data, HTTPURLResponse) {
        guard path.hasPrefix("/api/v1/nodes/") else { throw SkiffError.invalidResponse }
        let body = try JSONSerialization.data(withJSONObject: fields)
        return try await authorized(replay: false) { token in
            try await http.response(path, method: "POST", body: body, token: token)
        }
    }
    func chatImage(_ path: String) async throws -> Data {
        guard NativeMarkdown.imagePath(path, origin: http.gateway.origin) == path,
              !path.hasSuffix("/content") else { throw SkiffError.invalidInput }
        let (data, response) = try await binary(path, headers: ["Accept": "image/*"], limit: 20 * 1024 * 1024)
        guard response.statusCode == 200, let mime = response.mimeType else { throw SkiffError.invalidResponse }
        guard AppState.UploadInput.rasterMIME(data) == mime else { throw SkiffError.invalidResponse }
        return data
    }

    func binary(_ path: String, method: String = "GET", body: Data? = nil, headers: [String: String] = [:],
                contentType: String = "application/octet-stream", limit: Int64? = nil, ranged: Bool = false) async throws -> (Data, HTTPURLResponse) {
        guard path.hasPrefix("/api/") else { throw SkiffError.invalidResponse }
        return try await authorized { token in
            try await http.response(path, method: method, body: body, contentType: contentType, token: token,
                                    headers: headers, resourceLimit: limit, read: ranged ? .complete : .mapped)
        }
    }
    func request(_ path: String, method: String = "GET", fields: [String: Any]? = nil) async throws -> Data {
        guard path.hasPrefix("/api/") else { throw SkiffError.invalidResponse }
        let replay = method == "GET" || (!path.hasSuffix("/chat") && fields?["chat"] == nil)
        return try await authorized(replay: replay) { token in
            if let fields { return try await http.json(path, method: method, fields: fields, token: token) }
            return try await http.request(path, method: method, token: token)
        }
    }
}

struct Repository {
    let auth: AuthService
    func get<T: Decodable>(_ path: String, as type: T.Type = T.self) async throws -> T {
        try JSONDecoder().decode(type, from: await auth.request(path))
    }
    func write<T: Decodable>(_ path: String, _ method: String, _ fields: [String: Any]? = nil, as type: T.Type = T.self) async throws -> T {
        try JSONDecoder().decode(type, from: await auth.request(path, method: method, fields: fields))
    }
    func change(_ path: String, _ method: String, _ fields: [String: Any]? = nil) async throws {
        _ = try await auth.request(path, method: method, fields: fields)
    }
    static let base = "/api/v1"
    func probeAgents(nodeID: String) async throws -> [AgentProbe] {
        struct Response: Decodable { let agent_probes: [AgentProbe] }
        let response: Response = try await write(Self.base + "/nodes/" + HTTPClient.segment(nodeID) + "/probe-agents", "POST")
        return response.agent_probes
    }
    func checkClientUpdate(nodeID: String) async throws {
        struct Receipt: Decodable { let node_id: String; let status: String }
        let path = Self.base + "/nodes/" + HTTPClient.segment(nodeID) + "/update"
        let (data, response) = try await auth.deviceCommand(path, fields: [:])
        let receipt = try JSONDecoder().decode(Receipt.self, from: data)
        guard response.statusCode == 202, receipt.node_id == nodeID, receipt.status == "checking" else { throw SkiffError.invalidResponse }
    }
    private func resetCreditsPath(_ node: String, _ agent: String) -> String {
        Self.base + "/nodes/" + HTTPClient.segment(node) + "/agents/" + HTTPClient.segment(agent) + "/reset-credits"
    }
    func resetCredits(node: String, agent: String) async throws -> CodexResetCredits {
        try await get(resetCreditsPath(node, agent))
    }
    func consumeResetCredit(node: String, agent: String, creditID: String?, idempotencyKey: String) async throws -> CodexResetResult {
        let (data, _) = try await auth.deviceCommand(resetCreditsPath(node, agent) + "/consume",
                                                    fields: ["credit_id": creditID as Any? ?? NSNull(), "idempotency_key": idempotencyKey])
        return try JSONDecoder().decode(CodexResetResult.self, from: data)
    }
    struct Snapshot: Decodable {
        var capabilities: CanvasCapabilities?
        var cursor: String?
        var resync_required: Bool?
        var bots: [Bot]?
        var tasks: [WorkspaceTask]?
        var skills: [Skill]?; var nodes: [Node]?; var workers: [Worker]?; var sessions: [Conversation]?
        var collaborations: [BotCollaboration]?
        var session_ids: [String]?
        var notifications: [UserNotification]?
        var schedules: [ScheduledTask]?
        var schedule_limits: ScheduleLimits?
        var profile: UserProfile?

        var isFull: Bool {
            bots != nil && tasks != nil && skills != nil &&
            nodes != nil && workers != nil && sessions != nil
        }

        func applying(to previous: Workspace) -> Workspace {
            var w = previous
            w.cursor = cursor
            w.canvasAvailable = capabilities?.canvas == 1
            w.sessionChanges = session_ids.map(Set.init) ?? (sessions == nil ? [] : nil)
            if let bots {
                w.bots = bots
                w.botDetails = Dictionary(uniqueKeysWithValues: bots.map {
                    ($0.id, BotDetails(skills: Set($0.skill_ids ?? [])))
                })
            }
            if let skills {
                w.skills = skills
                w.skillContent = Dictionary(uniqueKeysWithValues: skills.map { ($0.id, $0.content ?? "") })
            }
            if let tasks { w.tasks = tasks.filter(\.isActive) }
            if let nodes { w.nodes = nodes }
            if let workers { w.workers = workers }
            if let collaborations { w.collaborations = collaborations }
            if var sessions = sessions ?? (session_ids == nil ? nil : []) {
                let known = Dictionary(previous.sessions.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
                for index in sessions.indices {
                    let previous = known[sessions[index].id]
                    sessions[index].applyMessageChanges(to: previous)
                }
                if let session_ids {
                    let changed = Set(session_ids).union(sessions.map(\.id))
                    w.sessions.removeAll { changed.contains($0.id) }
                    w.sessions.append(contentsOf: sessions)
                    w.sessions = Conversation.ordered(w.sessions, byPriority: false)
                } else { w.sessions = sessions }
            }
            if let notifications { w.notifications = notifications }
            if let schedules {
                w.schedules = schedules.map { item in
                    guard item.timezone.isEmpty else { return item }
                    var task = item
                    task.timezone = (profile ?? w.profile)?.scheduleTimezone ?? TimeZone.current.identifier
                    return task
                }
            }
            if let schedule_limits { w.scheduleLimits = schedule_limits }
            if let profile { w.profile = profile }
            w.hideSystemSkills()
            return w
        }
    }
    func load(account existing: Account? = nil) async throws -> Workspace {
        let account: Account
        if let existing { account = existing } else { account = try await get("/api/me") }
        let snapshot: Snapshot = try await get(Self.base + "/workspace?message_limit=48")
        guard snapshot.isFull else { throw SkiffError.invalidResponse }
        return snapshot.applying(to: Workspace(account: account))
    }
    func loadChanges(from previous: Workspace, refreshNodes: Bool = false, refreshTasks: Bool = false, refreshProfile: Bool = false, sessionIDs: Set<String> = []) async throws -> Workspace {
        guard let account = previous.account, let cursor = previous.cursor, !cursor.isEmpty else {
            return try await load(account: previous.account)
        }
        var path = Self.base + "/workspace/delta?since=" + HTTPClient.segment(cursor) + "&message_limit=48"
        var domains: [String] = []
        if refreshNodes { domains.append("nodes") }
        if refreshTasks { domains.append("tasks") }
        if refreshProfile { domains.append("profile") }
        if !domains.isEmpty { path += "&domains=" + domains.joined(separator: ",") }
        if !sessionIDs.isEmpty { path += "&session_ids=" + sessionIDs.sorted().map(HTTPClient.segment).joined(separator: ",") }
        let delta: Snapshot
        do {
            delta = try await get(path)
        } catch SkiffError.http(404, _) {
            // Older servers support snapshots only.
            return try await load(account: account)
        }
        if delta.resync_required == true { return try await load(account: account) }
        guard let cursor = delta.cursor, !cursor.isEmpty else { throw SkiffError.invalidResponse }
        return delta.applying(to: previous)
    }
    func taskCards(_ task: String, before: Int64, cardID: String? = nil) async throws -> HandoffPage {
        var query = ["task_id": task, "before_card": String(before)]
        query["card_id"] = cardID
        return try await get(Self.base + "/tasks?" + HTTPClient.form(query))
    }
    func taskReport(_ task: String, report: String, offset: Int) async throws -> ReportPage {
        try await get(Self.base + "/tasks?" + HTTPClient.form(["task_id": task, "report_id": report, "offset": String(offset)]))
    }
    func tasks(status: String = "active", taskCode: String? = nil,
               taskID: String? = nil) async throws -> TaskProjection {
        var query = ["status": status]
        query["task_code"] = taskCode
        query["task_id"] = taskID
        return try await get(Self.base + "/tasks?" + HTTPClient.form(query))
    }
    func createTask(title: String, description: String = "",
                           status: String = "planned", requestID: String = UUID().uuidString) async throws -> WorkspaceTask {
        var fields = ["title": title, "status": status, "client_request_id": requestID]
        if !description.isEmpty { fields["description"] = description }
        return try await write(Self.base + "/tasks", "POST", fields)
    }
    private func taskFields(_ fields: [String: Any], _ version: Int?) -> [String: Any] {
        var body = fields
        body["expected_version"] = version
        return body
    }
    func startTask(_ id: String, version: Int? = nil) async throws -> TaskMutationResult {
        try await write(Self.base + "/tasks/" + HTTPClient.segment(id) + "/start", "POST", taskFields([:], version))
    }
    func completeTask(_ id: String, version: Int? = nil) async throws -> TaskMutationResult {
        try await write(Self.base + "/tasks/" + HTTPClient.segment(id), "PATCH", taskFields(["status": "done"], version))
    }
    func cancelTask(_ id: String, version: Int? = nil) async throws -> TaskMutationResult {
        try await write(Self.base + "/tasks/" + HTTPClient.segment(id), "PATCH", taskFields(["status": "canceled"], version))
    }
    func reopenTask(id: String, summary: String? = nil, version: Int? = nil) async throws -> TaskReopenResult {
        let fields: [String: Any] = summary.map { ["summary": $0] } ?? [:]
        return try await write(Self.base + "/tasks/" + HTTPClient.segment(id) + "/reopen", "POST", taskFields(fields, version))
    }
    func updateTask(_ id: String, title: String? = nil, summary: String? = nil,
                    description: String? = nil, status: String? = nil, version: Int? = nil) async throws -> TaskMutationResult {
        var fields: [String: String] = [:]
        fields["title"] = title?.trimmingCharacters(in: .whitespacesAndNewlines)
        fields["summary"] = summary?.trimmingCharacters(in: .whitespacesAndNewlines)
        fields["description"] = description?.trimmingCharacters(in: .whitespacesAndNewlines)
        fields["status"] = status
        return try await write(Self.base + "/tasks/" + HTTPClient.segment(id), "PATCH", taskFields(fields, version))
    }
    func answerWorkspaceAction(sessionID: String, message: ChatMessage, proposalID: String, choice: String,
                               active: @MainActor () -> Bool) async throws {
        guard !sessionID.isEmpty, let action = message.workspaceAction, action.proposal_id == proposalID,
              message.pendingCard, ["confirm", "cancel"].contains(choice) else { throw SkiffError.invalidInput }
        let path = Self.base + "/sessions/" + HTTPClient.segment(sessionID) + "/workspace-action"
        guard await active() else { throw SkiffError.invalidInput }
        try await change(path, "POST", message.decisionFields(["proposal_id": proposalID, "choice": choice]))
    }
    func activeChatStreams() async throws -> [LiveChatStream] {
        struct Streams: Decodable { var streams: [LiveChatStream] }
        do {
            let result: Streams = try await get(Self.base + "/workspace/streams")
            return result.streams
        } catch SkiffError.http(404, _) {
            return []
        }
    }
    func recommendedSkills() async throws -> [RecommendedSkill] {
        try await get(Self.base + "/recommended-skills")
    }
    func recommendedSkill(_ id: String) async throws -> RecommendedSkill {
        try await get(Self.base + "/recommended-skills/" + HTTPClient.segment(id))
    }
    func installRecommendedSkill(_ id: String) async throws -> Skill {
        let skill: Skill = try await write(Self.base + "/recommended-skills/" + HTTPClient.segment(id) + "/install", "POST", [:])
        guard skill.isPersonal, !skill.id.isEmpty else { throw SkiffError.invalidResponse }
        return skill
    }
    func skillReference(_ id: String, path: String) async throws -> String {
        let resource = Self.base + "/skills/" + HTTPClient.segment(id) + "/references?" + HTTPClient.form(["path": path])
        let (data, response) = try await auth.binary(resource)
        struct ReferenceBody: Decodable { let content: String }
        if response.mimeType == "application/json", let body = try? JSONDecoder().decode(ReferenceBody.self, from: data) {
            return body.content
        }
        guard let body = String(data: data, encoding: .utf8), !body.contains("\0") else {
            throw SkiffError.invalidResponse
        }
        return body
    }
    func setScheduleEnabled(_ id: String, enabled: Bool) async throws -> ScheduledTask {
        let result: ScheduledTask = try await write(Self.base + "/schedules/" + HTTPClient.segment(id), "PATCH", ["enabled": enabled])
        guard result.id == id else { throw SkiffError.invalidResponse }
        return result
    }
    func runSchedule(_ id: String) async throws {
        struct Accepted: Decodable { var status: String; var schedule_id: String }
        let result: Accepted = try await write(Self.base + "/schedules/" + HTTPClient.segment(id) + "/run", "POST", [:])
        guard result.status == "accepted", result.schedule_id == id else { throw SkiffError.invalidResponse }
    }
    func deleteSchedule(_ id: String) async throws {
        try await change(Self.base + "/schedules/" + HTTPClient.segment(id), "DELETE")
    }
    func connectorsPath(_ botID: String, _ connectorID: String? = nil) -> String {
        Self.base + "/bots/" + HTTPClient.segment(botID) + "/connectors" + (connectorID.map { "/" + HTTPClient.segment($0) } ?? "")
    }
    func reportView(_ installation: String, scene: String, generation: String, sequence: Int, session: String, typing: Bool) async throws {
        try await change(Self.base + "/notifications/visibility", "POST", [
            "installation": installation, "scene": scene, "generation": generation, "seq": sequence,
            "visible_session_id": session, "typing": typing, "idle_ms": 0
        ])
    }
    func pendingNotifications() async throws -> NotificationPage {
        try await get(Self.base + "/notifications?status=pending")
    }
    func retryNotification(_ id: String) async throws {
        let accepted: AcceptedOperation = try await write(Self.base + "/notifications/" + HTTPClient.segment(id) + "/retry", "POST", [:])
        guard accepted.status == "accepted", accepted.notification_id == id else { throw SkiffError.invalidResponse }
    }
    func dismissNotification(_ id: String) async throws -> UserNotification {
        try await write(Self.base + "/notifications/" + HTTPClient.segment(id) + "/dismiss", "POST", [:])
    }
    func updateRegion(_ change: RegionChange) async throws -> UserProfile {
        try await write(Self.base + "/me/profile", "PATCH", [change.field: change.value as Any? ?? NSNull()])
    }
    func userProfile() async throws -> UserProfile {
        try await get(Self.base + "/me/profile")
    }
    func uploadUserAvatar(data: Data, contentType: String) async throws -> UserProfile {
        let cleanType = contentType.split(separator: ";").first.map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() } ?? ""
        guard !data.isEmpty, data.count <= UserAvatarCache.maximumUploadBytes,
              ["image/png", "image/jpeg", "image/webp"].contains(cleanType) else {
            throw SkiffError.invalidInput
        }
        let (reply, _) = try await auth.binary(
            Self.base + "/me/avatar",
            method: "PUT",
            body: data,
            headers: ["Accept": "application/json"],
            contentType: cleanType
        )
        return try JSONDecoder().decode(UserProfile.self, from: reply)
    }
    func deleteUserAvatar() async throws -> UserProfile {
        try await write(Self.base + "/me/avatar", "DELETE")
    }
    func userAvatarBytes(userID: String, sha256: String, url: String) async throws -> Data {
        guard UserAvatarCache.validAvatarPath(url, userID: userID, sha256: sha256) else {
            throw SkiffError.invalidInput
        }
        let (data, _) = try await auth.binary(url, method: "GET", headers: ["Accept": "image/png, image/*"])
        guard UserAvatarCache.validImage(data, expectedSHA256: sha256, maxBytes: UserAvatarCache.maximumResponseBytes) else {
            throw SkiffError.invalidResponse
        }
        return data
    }
    func deleteBot(_ id: String) async throws {
        let (_, response) = try await auth.binary(Self.base + "/bots/" + HTTPClient.segment(id), method: "DELETE")
        guard response.statusCode == 204 || response.statusCode == 200 else { throw SkiffError.invalidResponse }
    }
    func uploadAttachment(data: Data, filename: String, mime: String, botID: String, sessionID: String, hostID: String, clientUploadID: String = UUID().uuidString) async throws -> Attachment {
        guard !sessionID.isEmpty, !clientUploadID.isEmpty, clientUploadID.utf8.count <= 128 else { throw SkiffError.invalidInput }
        guard !data.isEmpty, data.count <= 20 * 1024 * 1024 else { throw SkiffError.http(413, "ATTACHMENT_TOO_LARGE") }
        let boundary = "Skiff-" + UUID().uuidString
        let cleanName = filename.replacingOccurrences(of: "\r", with: "").replacingOccurrences(of: "\n", with: "")
            .replacingOccurrences(of: "\"", with: "\\\"")
        var body = Data()
        func append(_ value: String) { body.append(Data(value.utf8)) }
        for (key, value) in [("bot_id", botID), ("session_id", sessionID), ("target_node_id", hostID), ("client_upload_id", clientUploadID)] {
            append("--\(boundary)\r\nContent-Disposition: form-data; name=\"\(key)\"\r\n\r\n\(value)\r\n")
        }
        append("--\(boundary)\r\nContent-Disposition: form-data; name=\"file\"; filename=\"\(cleanName)\"\r\nContent-Type: \(mime)\r\n\r\n")
        body.append(data)
        append("\r\n--\(boundary)--\r\n")
        let (bytes, _) = try await auth.binary(Self.base + "/attachments", method: "POST", body: body, contentType: "multipart/form-data; boundary=\(boundary)")
        return try JSONDecoder().decode(Attachment.self, from: bytes)
    }
    func attachmentBytes(_ attachment: Attachment, range: Range<Int64>? = nil) async throws -> Data {
        guard attachment.deleting != true, attachment.cleared != true else { throw SkiffError.invalidInput }
        let expected = Self.base + "/attachments/" + HTTPClient.segment(attachment.id) + "/content"
        guard attachment.content_url == expected || attachment.content_url == Self.base + "/attachments/" + attachment.id + "/content",
              !attachment.id.contains("/"), !attachment.id.contains("?"), !attachment.id.contains("#") else { throw SkiffError.invalidResponse }
        if let range {
            guard !range.isEmpty, range.lowerBound >= 0, range.upperBound <= attachment.size_bytes, range.count <= 524_288 else {
                throw SkiffError.invalidInput
            }
            let span = "\(range.lowerBound)-\(range.upperBound - 1)"
            let (bytes, response) = try await auth.binary(expected, headers: ["Accept-Encoding": "identity", "Range": "bytes=" + span],
                                                          limit: Int64(range.count), ranged: true)
            guard response.statusCode == 206, response.value(forHTTPHeaderField: "Content-Range") == "bytes " + span + "/\(attachment.size_bytes)",
                  response.value(forHTTPHeaderField: "Accept-Ranges") == "bytes", bytes.count == range.count else {
                throw SkiffError.http(0, "INTERRUPTED")
            }
            return bytes
        }
        let limit = attachment.isImage ? min(attachment.size_bytes, 20 * 1024 * 1024) : attachment.size_bytes
        let (bytes, response) = try await auth.binary(expected, limit: limit)
        guard response.statusCode == 200, bytes.count == attachment.size_bytes else { throw SkiffError.invalidResponse }
        return bytes
    }
    func deleteAttachment(_ id: String) async throws {
        try await change(Self.base + "/attachments/" + HTTPClient.segment(id), "DELETE")
    }
    func avatarBytes(fileID: String, filename: String) async throws -> Data {
        struct Ticket: Decodable { var url: String; var filename: String }
        guard let mime = BotAvatarCache.mimeType(for: filename) else { throw SkiffError.invalidInput }
        let ticket: Ticket = try await write(Self.base + "/bot-avatar-files/" + HTTPClient.segment(fileID) + "/download", "POST", [:])
        guard ticket.filename == filename, ticket.url.hasPrefix(Self.base + "/bot-avatar-content/") else { throw SkiffError.invalidResponse }
        let (bytes, response) = try await auth.http.response(ticket.url, headers: ["Accept": mime])
        guard response.mimeType == mime, BotAvatarCache.validImage(bytes, filename: filename) else { throw SkiffError.invalidResponse }
        return bytes
    }
}
