import Foundation

struct Event: Codable, Identifiable, Hashable, Sendable {
    let id: String
    var externalID: String?
    let projectID: String
    let projectName: String
    let projectSlug: String
    let projectIcon: String
    /// The project's `#rrggbb` accent, "" when unset.
    let projectColor: String
    let source: String
    let type: String
    let level: Level
    let title: String
    let body: String
    let fingerprint: String
    let data: JSONValue
    let occurredAt: Date
    let createdAt: Date
    /// True when a silence rule stopped this event from being pushed.
    let silenced: Bool
    /// Buttons that open a URL, shown on the notification and in the detail.
    let actions: [EventAction]
    /// Present in grouped listings: this event is the latest of `group.count` occurrences.
    var group: GroupInfo?
    /// False until the event is opened (or marked read). Servers before v2 omit it: treat as read.
    var read: Bool
    var readAt: Date?
    /// Flat `key: value` tags extracted by the server.
    let tags: [String: String]
    /// Why the server stored the event without a push ("" = pushed), e.g. "silenced", "quiet_hours", "cooldown".
    let suppressedReason: String

    enum CodingKeys: String, CodingKey {
        case id
        case externalID = "external_id"
        case projectID = "project_id"
        case projectName = "project_name"
        case projectSlug = "project_slug"
        case projectIcon = "project_icon"
        case projectColor = "project_color"
        case source, type, level, title, body, fingerprint, data
        case occurredAt = "occurred_at"
        case createdAt = "created_at"
        case silenced, actions, group, read, tags
        case readAt = "read_at"
        case suppressedReason = "suppressed_reason"
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        externalID = try c.decodeIfPresent(String.self, forKey: .externalID)
        projectID = try c.decode(String.self, forKey: .projectID)
        projectName = try c.decodeIfPresent(String.self, forKey: .projectName) ?? ""
        projectSlug = try c.decodeIfPresent(String.self, forKey: .projectSlug) ?? ""
        projectIcon = try c.decodeIfPresent(String.self, forKey: .projectIcon) ?? ""
        projectColor = try c.decodeIfPresent(String.self, forKey: .projectColor) ?? ""
        source = try c.decodeIfPresent(String.self, forKey: .source) ?? ""
        type = try c.decodeIfPresent(String.self, forKey: .type) ?? ""
        level = Level(lenient: try c.decodeIfPresent(String.self, forKey: .level) ?? "info")
        title = try c.decode(String.self, forKey: .title)
        body = try c.decodeIfPresent(String.self, forKey: .body) ?? ""
        fingerprint = try c.decodeIfPresent(String.self, forKey: .fingerprint) ?? ""
        data = try c.decodeIfPresent(JSONValue.self, forKey: .data) ?? .object([:])
        occurredAt = try c.decode(Date.self, forKey: .occurredAt)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        silenced = try c.decodeIfPresent(Bool.self, forKey: .silenced) ?? false
        actions = try c.decodeIfPresent([EventAction].self, forKey: .actions) ?? []
        group = try c.decodeIfPresent(GroupInfo.self, forKey: .group)
        read = try c.decodeIfPresent(Bool.self, forKey: .read) ?? true
        readAt = try? c.decodeIfPresent(Date.self, forKey: .readAt)
        tags = (try? c.decodeIfPresent([String: String].self, forKey: .tags)) ?? [:]
        suppressedReason = try c.decodeIfPresent(String.self, forKey: .suppressedReason) ?? ""
    }

    init(id: String, projectID: String, projectName: String, projectIcon: String = "", projectColor: String = "", source: String = "", type: String = "",
         level: Level, title: String, body: String = "", fingerprint: String = "", data: JSONValue = .object([:]),
         occurredAt: Date, createdAt: Date, silenced: Bool = false, actions: [EventAction] = [], group: GroupInfo? = nil,
         read: Bool = true, tags: [String: String] = [:], suppressedReason: String = "") {
        self.id = id
        self.externalID = nil
        self.projectID = projectID
        self.projectName = projectName
        self.projectSlug = projectName.lowercased()
        self.projectIcon = projectIcon
        self.projectColor = projectColor
        self.source = source
        self.type = type
        self.level = level
        self.title = title
        self.body = body
        self.fingerprint = fingerprint
        self.data = data
        self.occurredAt = occurredAt
        self.createdAt = createdAt
        self.silenced = silenced
        self.actions = actions
        self.group = group
        self.read = read
        self.readAt = nil
        self.tags = tags
        self.suppressedReason = suppressedReason
    }

    /// True when this row stands for more than one occurrence.
    var isRepeated: Bool { (group?.count ?? 1) > 1 }

    func hash(into hasher: inout Hasher) { hasher.combine(id) }
    /// Compares the fields a row shows, so SwiftUI redraws a row when any of them
    /// changes (a new group count, a project rename or recolour, new tags).
    /// `hash` stays on `id`: equal events always have the same id.
    static func == (a: Event, b: Event) -> Bool {
        a.id == b.id && a.createdAt == b.createdAt && a.read == b.read && a.silenced == b.silenced
            && a.group == b.group && a.suppressedReason == b.suppressedReason
            && a.projectColor == b.projectColor && a.projectName == b.projectName && a.projectIcon == b.projectIcon
            && a.tags == b.tags
    }

    /// Tags sorted by key: the server's flat tags, else `data.tags`.
    var sortedTags: [TagPair] {
        if !tags.isEmpty { return tags.sorted { $0.key < $1.key }.map { TagPair(key: $0.key, value: $0.value) } }
        return (sections.tags ?? []).map { TagPair(key: $0.0, value: $0.1.display) }
    }

    /// Plain-language reason the event was not pushed, nil when it was.
    var suppressionText: String? {
        if silenced { return "Matched a mute rule, so it was not pushed." }
        switch suppressedReason {
        case "": return nil
        case "quiet_hours": return "Arrived during quiet hours, so it was not pushed."
        case "cooldown": return "Arrived inside the cooldown window, so it was not pushed."
        case "silence": return "Matched a mute rule, so it was not pushed."
        case "project_disabled": return "Pushes are off for this project."
        case "below_min_level": return "Below the project's minimum push level."
        default: return "Not pushed: \(suppressedReason.replacingOccurrences(of: "_", with: " "))."
        }
    }

    /// Rich sections recognised from `data`; everything else is `rest`.
    var sections: EventSections { EventSections(data: data) }
}

struct TagPair: Hashable, Sendable, Identifiable {
    let key: String
    let value: String
    var id: String { key }
    /// The `tag` filter / silence value: "key=value".
    var filter: String { "\(key)=\(value)" }
}

struct GroupInfo: Codable, Hashable, Sendable {
    let count: Int
    let firstSeen: Date
    let lastSeen: Date

    enum CodingKeys: String, CodingKey {
        case count
        case firstSeen = "first_seen"
        case lastSeen = "last_seen"
    }
}

struct EventPage: Codable, Sendable {
    let events: [Event]
    let nextCursor: String?
    /// Total unread events across all projects (v2 servers).
    let unreadCount: Int?

    enum CodingKeys: String, CodingKey {
        case events
        case nextCursor = "next_cursor"
        case unreadCount = "unread_count"
    }
}

/// Splits `data` into the sections the detail screen renders specially.
struct EventSections: Sendable {
    static let knownKeys: Set<String> = ["exception", "stacktrace", "tags", "context", "breadcrumbs"]

    var exception: [String: JSONValue]?
    var frames: [StackFrame]?
    var tags: [(String, JSONValue)]?
    var context: [(String, JSONValue)]?
    var breadcrumbs: [Breadcrumb]?
    var rest: [(String, JSONValue)]

    init(data: JSONValue) {
        let obj = data.objectValue ?? [:]
        exception = obj["exception"]?.objectValue
        frames = obj["stacktrace"]?.arrayValue?.map(StackFrame.init(json:))
        tags = obj["tags"]?.objectValue.map { $0.sorted { $0.key < $1.key } }
        context = obj["context"]?.objectValue.map { $0.sorted { $0.key < $1.key } }
        breadcrumbs = obj["breadcrumbs"]?.arrayValue?.map(Breadcrumb.init(json:))
        rest = obj.filter { !Self.knownKeys.contains($0.key) }.sorted { $0.key < $1.key }
    }

    var isEmpty: Bool {
        exception == nil && frames == nil && tags == nil && context == nil && breadcrumbs == nil && rest.isEmpty
    }
}

struct StackFrame: Identifiable, Sendable {
    let id = UUID()
    let function: String
    let file: String
    let line: String?
    let inApp: Bool

    init(json: JSONValue) {
        if let o = json.objectValue {
            function = o["function"]?.display ?? o["module"]?.display ?? "—"
            file = o["file"]?.display ?? o["filename"]?.display ?? ""
            line = o["line"]?.display
            inApp = o["in_app"] == .bool(true)
        } else {
            function = json.display
            file = ""
            line = nil
            inApp = false
        }
    }
}

struct Breadcrumb: Identifiable, Sendable {
    let id = UUID()
    let timestamp: String
    let category: String
    let message: String

    init(json: JSONValue) {
        if let o = json.objectValue {
            timestamp = o["timestamp"]?.display ?? o["time"]?.display ?? ""
            category = o["category"]?.display ?? o["type"]?.display ?? ""
            message = o["message"]?.display ?? o["msg"]?.display ?? json.pretty
        } else {
            timestamp = ""
            category = ""
            message = json.display
        }
    }
}
