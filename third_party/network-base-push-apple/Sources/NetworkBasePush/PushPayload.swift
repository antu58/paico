import Foundation

public struct PushNotificationPayload: Equatable, Sendable {
    public let title: String?
    public let subtitle: String?
    public let body: String?
    public let badge: Int?
    public let sound: String?
    public let threadId: String?
    public let isSilent: Bool
    public let deepLink: String?
    public let customData: [String: String]

    public init(
        title: String? = nil,
        subtitle: String? = nil,
        body: String? = nil,
        badge: Int? = nil,
        sound: String? = nil,
        threadId: String? = nil,
        isSilent: Bool = false,
        deepLink: String? = nil,
        customData: [String: String] = [:]
    ) {
        self.title = title
        self.subtitle = subtitle
        self.body = body
        self.badge = badge
        self.sound = sound
        self.threadId = threadId
        self.isSilent = isSilent
        self.deepLink = deepLink
        self.customData = customData
    }

    /// Parses an APNs `userInfo` dictionary (foreground, tap, or cold launch) into a typed payload.
    public static func parse(userInfo: [AnyHashable: Any]) -> PushNotificationPayload {
        var title: String?
        var subtitle: String?
        var body: String?
        var badge: Int?
        var sound: String?
        var threadId: String?
        var isSilent = false

        if let aps = userInfo["aps"] as? [AnyHashable: Any] {
            if let alertDict = aps["alert"] as? [AnyHashable: Any] {
                title = alertDict["title"] as? String
                subtitle = alertDict["subtitle"] as? String
                body = alertDict["body"] as? String
            } else if let alertText = aps["alert"] as? String {
                body = alertText
            }
            if let badgeNum = aps["badge"] as? Int {
                badge = badgeNum
            } else if let badgeNS = aps["badge"] as? NSNumber {
                badge = badgeNS.intValue
            }
            sound = aps["sound"] as? String
            threadId = aps["thread-id"] as? String
            if let ca = aps["content-available"] as? Int, ca == 1 {
                isSilent = true
            } else if let caNS = aps["content-available"] as? NSNumber, caNS.intValue == 1 {
                isSilent = true
            }
        }

        var deepLink = userInfo["deep_link"] as? String
        if deepLink == nil, let nested = userInfo["data"] as? [AnyHashable: Any] {
            deepLink = nested["deep_link"] as? String
        }

        var custom: [String: String] = [:]
        for (rawKey, rawValue) in userInfo {
            guard let key = rawKey as? String, key != "aps" else { continue }
            if let str = rawValue as? String {
                custom[key] = str
            } else if let num = rawValue as? NSNumber {
                custom[key] = num.stringValue
            }
        }

        return PushNotificationPayload(
            title: title,
            subtitle: subtitle,
            body: body,
            badge: badge,
            sound: sound,
            threadId: threadId,
            isSilent: isSilent,
            deepLink: deepLink,
            customData: custom
        )
    }
}

public enum ForegroundPresentationMode: Equatable, Sendable {
    case bannerAndSound
    case listOnly
    case silent
}
