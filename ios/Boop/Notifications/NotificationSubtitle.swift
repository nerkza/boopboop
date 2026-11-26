import Foundation

/// Builds the notification subtitle from the push payload: "Error · env=prod · region=eu".
/// Shared by the app (tests) and the notification service extension.
enum NotificationSubtitle {
    static let maxTags = 3

    static func make(userInfo: [AnyHashable: Any]) -> String? {
        var parts: [String] = []
        if let level = (userInfo["level"] as? String)?.trimmingCharacters(in: .whitespaces), !level.isEmpty, level.lowercased() != "info" {
            parts.append(level.prefix(1).uppercased() + level.dropFirst().lowercased())
        }
        if let tags = userInfo["tags"] as? [String: Any] {
            let pairs = tags.compactMap { k, v -> String? in
                let value = (v as? String) ?? (v as? NSNumber)?.stringValue ?? ""
                return value.isEmpty ? k : "\(k)=\(value)"
            }.sorted()
            parts += pairs.prefix(maxTags)
            if pairs.count > maxTags { parts.append("+\(pairs.count - maxTags)") }
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
}
