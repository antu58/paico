import Foundation

public enum ApplePushPlatform: String, Sendable, Codable {
    case ios
    case ipados
    case macos

    public static var current: ApplePushPlatform {
        #if os(macOS)
        return .macos
        #else
        return .ios
        #endif
    }
}

public struct PushConfiguration: Sendable {
    public let baseURL: URL
    public let appId: String
    public let deviceId: String
    public let platform: ApplePushPlatform
    public let sandbox: Bool
    public let appVersion: String
    public let locale: String
    public let authTokenProvider: @Sendable () async throws -> String
    public let maxRetryAttempts: Int
    public let baseRetryDelayNanoseconds: UInt64

    public init(
        baseURL: URL,
        appId: String,
        deviceId: String,
        platform: ApplePushPlatform = .current,
        sandbox: Bool = false,
        appVersion: String = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "",
        locale: String = Locale.current.identifier,
        maxRetryAttempts: Int = 3,
        baseRetryDelayNanoseconds: UInt64 = 300_000_000,
        authTokenProvider: @escaping @Sendable () async throws -> String
    ) {
        self.baseURL = baseURL
        self.appId = appId
        self.deviceId = deviceId
        self.platform = platform
        self.sandbox = sandbox
        self.appVersion = appVersion
        self.locale = locale
        self.maxRetryAttempts = max(1, maxRetryAttempts)
        self.baseRetryDelayNanoseconds = baseRetryDelayNanoseconds
        self.authTokenProvider = authTokenProvider
    }
}

public enum PushClientError: Error, Equatable, Sendable {
    case emptyDeviceToken
    case invalidResponse
    case httpStatus(Int, String)
    case unauthorized
}

public enum APNsTokenEncoder {
    /// Converts raw APNs device token bytes into the standard lowercase hex string.
    public static func encodeHex(_ tokenData: Data) throws -> String {
        guard !tokenData.isEmpty else {
            throw PushClientError.emptyDeviceToken
        }
        return tokenData.map { String(format: "%02x", $0) }.joined()
    }
}
