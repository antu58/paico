import Foundation
#if canImport(UserNotifications)
import UserNotifications
#endif

public actor PushClient {
    public typealias ForegroundPolicyHandler = @Sendable (PushNotificationPayload) -> ForegroundPresentationMode
    public typealias NotificationOpenHandler = @Sendable (PushNotificationPayload) -> Void

    private let configuration: PushConfiguration
    private let transport: PushHTTPTransport
    private let tokenStore: PushTokenStore

    private var foregroundPolicy: ForegroundPolicyHandler?
    private var openHandler: NotificationOpenHandler?
    private var lastKnownTokenData: Data?

    public init(
        configuration: PushConfiguration,
        transport: PushHTTPTransport = URLSessionPushTransport(),
        tokenStore: PushTokenStore = UserDefaultsPushTokenStore()
    ) {
        self.configuration = configuration
        self.transport = transport
        self.tokenStore = tokenStore
    }

    public func setForegroundPresentationHandler(_ handler: ForegroundPolicyHandler?) {
        self.foregroundPolicy = handler
    }

    public func setNotificationOpenHandler(_ handler: NotificationOpenHandler?) {
        self.openHandler = handler
    }

    /// Uploads the APNs device token to `/v1/devices/register`, skipping redundant network calls
    /// when the same `(appId, deviceId, tokenHex, sandbox, userScope)` was already registered.
    /// Pass a distinct `userScope` (such as userId) on login/account switch to automatically force rebind.
    @discardableResult
    public func register(deviceToken: Data, userScope: String = "", force: Bool = false) async throws -> Bool {
        let tokenHex = try APNsTokenEncoder.encodeHex(deviceToken)
        self.lastKnownTokenData = deviceToken

        let desired = RegisteredTokenRecord(
            appId: configuration.appId,
            deviceId: configuration.deviceId,
            tokenHex: tokenHex,
            sandbox: configuration.sandbox,
            userScope: userScope
        )
        if !force, let cached = tokenStore.load(), cached == desired {
            return false
        }

        let payload: [String: Any] = [
            "app_id": configuration.appId,
            "device_id": configuration.deviceId,
            "platform": configuration.platform.rawValue,
            "vendor": "apple",
            "channel": "apns",
            "push_token": tokenHex,
            "sandbox": configuration.sandbox,
            "app_version": configuration.appVersion,
            "locale": configuration.locale
        ]
        let body = try JSONSerialization.data(withJSONObject: payload, options: [])
        try await sendWithRetry(method: "POST", path: "/v1/devices/register", body: body)
        tokenStore.save(desired)
        return true
    }

    /// Re-registers the cached APNs token after an account switch so the backend atomically rebinds the device.
    @discardableResult
    public func rebindForAccountSwitch(userScope: String) async throws -> Bool {
        if let raw = lastKnownTokenData {
            return try await register(deviceToken: raw, userScope: userScope, force: true)
        }
        guard let existing = tokenStore.load(), let tokenData = dataFromHex(existing.tokenHex) else {
            return false
        }
        return try await register(deviceToken: tokenData, userScope: userScope, force: true)
    }

    /// Reports active presence heartbeat for this device.
    public func heartbeat() async throws {
        let encodedDevice = configuration.deviceId.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? configuration.deviceId
        let encodedApp = configuration.appId.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? configuration.appId
        try await sendWithRetry(
            method: "POST",
            path: "/v1/devices/\(encodedDevice)/heartbeat?app_id=\(encodedApp)",
            body: Data("{}".utf8)
        )
    }

    /// Explicitly unbinds this device on logout and clears the local registration deduplication cache.
    public func unregister() async throws {
        let encodedDevice = configuration.deviceId.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? configuration.deviceId
        let encodedApp = configuration.appId.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? configuration.appId
        try await sendWithRetry(
            method: "DELETE",
            path: "/v1/devices/\(encodedDevice)?app_id=\(encodedApp)",
            body: nil
        )
        tokenStore.clear()
    }

    /// Evaluates foreground presentation strategy for an incoming APNs notification.
    public func evaluateForegroundPresentation(userInfo: [AnyHashable: Any]) -> ForegroundPresentationMode {
        let payload = PushNotificationPayload.parse(userInfo: userInfo)
        if let handler = foregroundPolicy {
            return handler(payload)
        }
        return payload.isSilent ? .silent : .bannerAndSound
    }

    /// Dispatches a tapped or cold-start notification payload to the unified open handler.
    @discardableResult
    public func handleNotificationOpen(userInfo: [AnyHashable: Any]) -> PushNotificationPayload {
        let payload = PushNotificationPayload.parse(userInfo: userInfo)
        openHandler?(payload)
        return payload
    }

    #if canImport(UserNotifications)
    /// Requests standard notification authorization (`alert`, `badge`, `sound`) via UNUserNotificationCenter.
    public func requestNotificationAuthorization(
        options: UNAuthorizationOptions = [.alert, .badge, .sound]
    ) async throws -> Bool {
        try await UNUserNotificationCenter.current().requestAuthorization(options: options)
    }
    #endif

    private func sendWithRetry(method: String, path: String, body: Data?) async throws {
        let base = configuration.baseURL.absoluteString.trimmingCharacters(in: CharacterSet(charactersIn: "/"))
        guard let url = URL(string: base + path) else {
            throw PushClientError.invalidResponse
        }

        var lastError: Error = PushClientError.invalidResponse
        for attempt in 1...configuration.maxRetryAttempts {
            do {
                let bearer = try await configuration.authTokenProvider()
                var request = URLRequest(url: url)
                request.httpMethod = method
                request.setValue("application/json", forHTTPHeaderField: "Accept")
                request.setValue("Bearer \(bearer)", forHTTPHeaderField: "Authorization")
                if let body {
                    request.httpBody = body
                    request.setValue("application/json", forHTTPHeaderField: "Content-Type")
                }

                let response = try await transport.send(request)
                if (200...299).contains(response.statusCode) {
                    return
                }
                if response.statusCode == 401 {
                    throw PushClientError.unauthorized
                }
                let text = String(data: response.data, encoding: .utf8) ?? ""
                let err = PushClientError.httpStatus(response.statusCode, text)
                let retryable = response.statusCode == 429 || response.statusCode >= 500
                if !retryable || attempt == configuration.maxRetryAttempts {
                    throw err
                }
                lastError = err
            } catch {
                if case PushClientError.unauthorized = error {
                    throw error
                }
                if case PushClientError.httpStatus(let code, _) = error, code < 500, code != 429 {
                    throw error
                }
                if attempt == configuration.maxRetryAttempts {
                    throw error
                }
                lastError = error
            }

            let delay = configuration.baseRetryDelayNanoseconds * UInt64(1 << (attempt - 1))
            if delay > 0 {
                try? await Task.sleep(nanoseconds: delay)
            }
        }
        throw lastError
    }
}

private func dataFromHex(_ hex: String) -> Data? {
    let chars = Array(hex)
    guard chars.count % 2 == 0 else { return nil }
    var data = Data(capacity: chars.count / 2)
    var index = 0
    while index < chars.count {
        let byteString = String(chars[index..<(index + 2)])
        guard let byte = UInt8(byteString, radix: 16) else { return nil }
        data.append(byte)
        index += 2
    }
    return data
}
