import Foundation

struct QuietHours: Codable, Sendable, Equatable {
    var enabled: Bool
    /// "HH:MM", inclusive.
    var start: String
    /// "HH:MM", exclusive.
    var end: String
    var timezone: String
    /// Lowest level that still pushes during quiet hours; "" lets nothing through.
    var bypassLevel: String

    enum CodingKeys: String, CodingKey {
        case enabled, start, end, timezone
        case bypassLevel = "bypass_level"
    }

    static let `default` = QuietHours(enabled: false, start: "22:00", end: "07:00", timezone: "UTC", bypassLevel: "critical")

    init(enabled: Bool, start: String, end: String, timezone: String, bypassLevel: String) {
        self.enabled = enabled
        self.start = start
        self.end = end
        self.timezone = timezone
        self.bypassLevel = bypassLevel
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let d = QuietHours.default
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? d.enabled
        start = try c.decodeIfPresent(String.self, forKey: .start) ?? d.start
        end = try c.decodeIfPresent(String.self, forKey: .end) ?? d.end
        timezone = try c.decodeIfPresent(String.self, forKey: .timezone) ?? d.timezone
        bypassLevel = try c.decodeIfPresent(String.self, forKey: .bypassLevel) ?? d.bypassLevel
    }

    /// "22:00–07:00 · Europe/London · Critical gets through", or "Off".
    var summary: String {
        guard enabled else { return "Off" }
        let bypass = Level(rawValue: bypassLevel).map { "\($0.label) and above get through" } ?? "Nothing gets through"
        return "\(start)–\(end) · \(timezone) · \(bypass)"
    }
}

struct LevelPush: Codable, Sendable, Equatable {
    var sound: PushSound
    var interruptionLevel: InterruptionLevel

    enum CodingKeys: String, CodingKey {
        case sound
        case interruptionLevel = "interruption_level"
    }

    init(sound: PushSound = .default, interruptionLevel: InterruptionLevel = .auto) {
        self.sound = sound
        self.interruptionLevel = interruptionLevel
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sound = PushSound(lenient: try c.decodeIfPresent(String.self, forKey: .sound) ?? "default")
        interruptionLevel = InterruptionLevel(lenient: try c.decodeIfPresent(String.self, forKey: .interruptionLevel) ?? "auto")
    }
}

/// `#rrggbb` pair overriding a level's pastel fill and strong colour.
struct LevelColor: Codable, Sendable, Equatable {
    var fill: String
    var strong: String
}

struct Preferences: Codable, Sendable, Equatable {
    var quietHours: QuietHours
    var defaultCooldownSeconds: Int
    /// Keyed by level raw value.
    var levelPushConfig: [String: LevelPush]
    /// Keyed by level raw value.
    var customLevelColors: [String: LevelColor]

    enum CodingKeys: String, CodingKey {
        case quietHours = "quiet_hours"
        case defaultCooldownSeconds = "default_cooldown_seconds"
        case levelPushConfig = "level_push_config"
        case customLevelColors = "custom_level_colors"
    }

    static let `default` = Preferences(quietHours: .default, defaultCooldownSeconds: 0, levelPushConfig: [:], customLevelColors: [:])

    init(quietHours: QuietHours, defaultCooldownSeconds: Int, levelPushConfig: [String: LevelPush], customLevelColors: [String: LevelColor]) {
        self.quietHours = quietHours
        self.defaultCooldownSeconds = defaultCooldownSeconds
        self.levelPushConfig = levelPushConfig
        self.customLevelColors = customLevelColors
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        quietHours = try c.decodeIfPresent(QuietHours.self, forKey: .quietHours) ?? .default
        defaultCooldownSeconds = try c.decodeIfPresent(Int.self, forKey: .defaultCooldownSeconds) ?? 0
        levelPushConfig = try c.decodeIfPresent([String: LevelPush].self, forKey: .levelPushConfig) ?? [:]
        customLevelColors = try c.decodeIfPresent([String: LevelColor].self, forKey: .customLevelColors) ?? [:]
    }

    func push(for level: Level) -> LevelPush { levelPushConfig[level.rawValue] ?? LevelPush() }
}

/// PATCH body for preferences; nil fields are left unchanged.
struct PreferencesUpdate: Encodable, Sendable, Equatable {
    var quietHours: QuietHours?
    var defaultCooldownSeconds: Int?
    var levelPushConfig: [String: LevelPush]?
    var customLevelColors: [String: LevelColor]?

    enum CodingKeys: String, CodingKey {
        case quietHours = "quiet_hours"
        case defaultCooldownSeconds = "default_cooldown_seconds"
        case levelPushConfig = "level_push_config"
        case customLevelColors = "custom_level_colors"
    }
}
