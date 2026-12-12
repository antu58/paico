// Example: Integrating NetworkBasePush into an iOS / iPadOS / macOS app.
import Foundation
import NetworkBasePush

func configureSkiffApplePush(accessTokenProvider: @escaping @Sendable () async throws -> String) -> PushClient {
    let config = PushConfiguration(
        baseURL: URL(string: "https://api.network-base.example.com/push")!,
        appId: "skiff",
        deviceId: "stable-keychain-device-uuid",
        platform: .current,
        sandbox: false,
        authTokenProvider: accessTokenProvider
    )
    return PushClient(configuration: config)
}
