import Foundation

/// Push sound names accepted by the server (`aps.sound` is `<name>.caf` for the bundled ones).
enum PushSound: String, CaseIterable, Codable, Sendable, Identifiable {
    case `default`, none, bell, chime, ping, urgent

    var id: String { rawValue }

    var label: String {
        switch self {
        case .default: "System default"
        case .none: "Silent"
        case .bell: "Bell"
        case .chime: "Chime"
        case .ping: "Ping"
        case .urgent: "Urgent"
        }
    }

    /// The bundled file name, nil for the system sound or silence.
    var fileName: String? {
        switch self {
        case .default, .none: nil
        default: rawValue + ".caf"
        }
    }

    init(lenient raw: String) { self = PushSound(rawValue: raw) ?? .default }
}

/// APNs interruption levels; `auto` defers to the next layer (project → level → built-in).
enum InterruptionLevel: String, CaseIterable, Codable, Sendable, Identifiable {
    case auto, passive, active
    case timeSensitive = "time-sensitive"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .auto: "Automatic"
        case .passive: "Passive"
        case .active: "Active"
        case .timeSensitive: "Time sensitive"
        }
    }

    init(lenient raw: String) { self = InterruptionLevel(rawValue: raw) ?? .auto }
}

struct Project: Codable, Identifiable, Sendable, Hashable {
    let id: String
    var name: String
    let slug: String
    var icon: String
    /// `#rrggbb` or "".
    var color: String
    var tags: [String]
    var notify: Bool
    var minLevel: Level
    var pushSound: PushSound
    var interruptionLevel: InterruptionLevel
    var cooldownSeconds: Int
    /// Changes when the logo changes (v2.1). "" = no logo, or a v2.0 server.
    var logoVersion: String

    enum CodingKeys: String, CodingKey {
        case id, name, slug, icon, color, tags, notify
        case minLevel = "min_level"
        case pushSound = "push_sound"
        case interruptionLevel = "interruption_level"
        case cooldownSeconds = "cooldown_seconds"
        case logoVersion = "logo_version"
    }

    init(id: String, name: String, slug: String, icon: String, color: String = "", tags: [String] = [], notify: Bool = true,
         minLevel: Level = .info, pushSound: PushSound = .default, interruptionLevel: InterruptionLevel = .auto, cooldownSeconds: Int = 0,
         logoVersion: String = "") {
        self.id = id
        self.name = name
        self.slug = slug
        self.icon = icon
        self.color = color
        self.tags = tags
        self.notify = notify
        self.minLevel = minLevel
        self.pushSound = pushSound
        self.interruptionLevel = interruptionLevel
        self.cooldownSeconds = cooldownSeconds
        self.logoVersion = logoVersion
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        slug = try c.decodeIfPresent(String.self, forKey: .slug) ?? ""
        icon = try c.decodeIfPresent(String.self, forKey: .icon) ?? ""
        color = try c.decodeIfPresent(String.self, forKey: .color) ?? ""
        tags = try c.decodeIfPresent([String].self, forKey: .tags) ?? []
        notify = try c.decodeIfPresent(Bool.self, forKey: .notify) ?? true
        minLevel = Level(lenient: try c.decodeIfPresent(String.self, forKey: .minLevel) ?? "info")
        pushSound = PushSound(lenient: try c.decodeIfPresent(String.self, forKey: .pushSound) ?? "default")
        interruptionLevel = InterruptionLevel(lenient: try c.decodeIfPresent(String.self, forKey: .interruptionLevel) ?? "auto")
        cooldownSeconds = try c.decodeIfPresent(Int.self, forKey: .cooldownSeconds) ?? 0
        logoVersion = (try? c.decodeIfPresent(String.self, forKey: .logoVersion)) ?? ""
    }
}

/// PATCH body for a project; nil fields are left unchanged.
struct ProjectUpdate: Encodable, Sendable, Equatable {
    var name: String?
    var icon: String?
    var color: String?
    var tags: [String]?
    var notify: Bool?
    var minLevel: Level?
    var pushSound: PushSound?
    var interruptionLevel: InterruptionLevel?
    var cooldownSeconds: Int?

    enum CodingKeys: String, CodingKey {
        case name, icon, color, tags, notify
        case minLevel = "min_level"
        case pushSound = "push_sound"
        case interruptionLevel = "interruption_level"
        case cooldownSeconds = "cooldown_seconds"
    }

    /// Only the fields that differ between `old` and `new`.
    init(from old: Project, to new: Project) {
        if old.name != new.name { name = new.name }
        if old.icon != new.icon { icon = new.icon }
        if old.color != new.color { color = new.color }
        if old.tags != new.tags { tags = new.tags }
        if old.notify != new.notify { notify = new.notify }
        if old.minLevel != new.minLevel { minLevel = new.minLevel }
        if old.pushSound != new.pushSound { pushSound = new.pushSound }
        if old.interruptionLevel != new.interruptionLevel { interruptionLevel = new.interruptionLevel }
        if old.cooldownSeconds != new.cooldownSeconds { cooldownSeconds = new.cooldownSeconds }
    }

    init() {}

    var isEmpty: Bool { self == ProjectUpdate() }
}

struct ProjectList: Decodable, Sendable {
    let projects: [Project]
}

/// Per-project push cooldown values: 0 uses the global default, -1 turns the
/// cooldown off for this project, and a positive value is the project's own window.
enum ProjectCooldown {
    static let off = -1
    static let useDefault = 0
    static let choices = [-1, 0, 30, 60, 120, 300, 600, 900, 1800, 3600]

    /// The picker choices, plus `current` when it is a custom value from the web UI.
    static func options(including current: Int) -> [Int] {
        choices.contains(current) ? choices : (choices + [current]).sorted()
    }

    /// Picker label: "Off", "Use default", "5m".
    static func label(_ seconds: Int) -> String {
        switch seconds {
        case off: "Off"
        case useDefault: "Use default"
        default: Durations.short(seconds)
        }
    }

    /// Project list text, or nil when the project follows the default.
    static func rowText(_ seconds: Int) -> String? {
        if seconds == off { return "Cooldown off" }
        if seconds > 0 { return "\(Durations.short(seconds)) cooldown" }
        return nil
    }
}
