import Foundation

/// What a mute rule compares against.
enum SilenceField: String, CaseIterable, Codable, Sendable, Identifiable {
    case fingerprint, title, source, type, level, tag, all

    var id: String { rawValue }

    var label: String {
        switch self {
        case .fingerprint: "Fingerprint"
        case .title: "Title"
        case .source: "Source"
        case .type: "Type"
        case .level: "Level"
        case .tag: "Tag"
        case .all: "Everything"
        }
    }

    /// Fields where `contains` makes sense.
    var supportsContains: Bool { self == .title || self == .source || self == .type || self == .fingerprint || self == .tag }
}

enum MatchMode: String, CaseIterable, Codable, Sendable, Identifiable {
    case exact, contains
    var id: String { rawValue }
    var label: String { self == .exact ? "is" : "contains" }
}

struct Silence: Codable, Identifiable, Sendable, Hashable {
    let id: String
    let projectID: String?
    let projectName: String?
    let field: String
    let value: String
    let matchMode: String
    let note: String
    let expiresAt: Date?
    let active: Bool
    let createdAt: Date

    enum CodingKeys: String, CodingKey {
        case id, field, value, note, active
        case projectID = "project_id"
        case projectName = "project_name"
        case matchMode = "match_mode"
        case expiresAt = "expires_at"
        case createdAt = "created_at"
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        let pid = try c.decodeIfPresent(String.self, forKey: .projectID)
        projectID = (pid?.isEmpty ?? true) ? nil : pid
        projectName = try c.decodeIfPresent(String.self, forKey: .projectName)
        field = try c.decodeIfPresent(String.self, forKey: .field) ?? "fingerprint"
        value = try c.decodeIfPresent(String.self, forKey: .value) ?? ""
        matchMode = try c.decodeIfPresent(String.self, forKey: .matchMode) ?? "exact"
        note = try c.decodeIfPresent(String.self, forKey: .note) ?? ""
        expiresAt = try c.decodeIfPresent(String.self, forKey: .expiresAt).flatMap { $0.isEmpty ? nil : ISO8601.parse($0) }
        active = try c.decodeIfPresent(Bool.self, forKey: .active) ?? true
        createdAt = try c.decode(Date.self, forKey: .createdAt)
    }

    var fieldKind: SilenceField? { SilenceField(rawValue: field) }
    var isPermanent: Bool { expiresAt == nil }

    /// "Title contains "timeout"", "Everything", "Tag env=prod".
    var summary: String {
        let kind = fieldKind
        if kind == .all { return "Everything" }
        let mode = MatchMode(rawValue: matchMode) ?? .exact
        return "\(kind?.label ?? field) \(mode.label) “\(value)”"
    }

    /// Short remaining time, "Permanent", or "Expired".
    func remaining(now: Date = .now) -> String {
        guard let expiresAt else { return "Permanent" }
        let s = expiresAt.timeIntervalSince(now)
        if s <= 0 || !active { return "Expired" }
        return "Ends in " + Durations.short(Int(s.rounded(.up)))
    }
}

/// POST body for a mute rule. Leave both `durationSeconds` and `expiresAt` nil for a permanent rule.
struct SilenceInput: Encodable, Sendable, Equatable {
    var projectID: String?
    var field: SilenceField
    var value: String
    var matchMode: MatchMode?
    var note: String?
    var durationSeconds: Int?
    var expiresAt: String?

    enum CodingKeys: String, CodingKey {
        case field, value, note
        case projectID = "project_id"
        case matchMode = "match_mode"
        case durationSeconds = "duration_seconds"
        case expiresAt = "expires_at"
    }
}

struct SilenceList: Decodable, Sendable {
    let silences: [Silence]
    let silencedEvents: Int

    enum CodingKeys: String, CodingKey {
        case silences
        case silencedEvents = "silenced_events"
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        silences = try c.decodeIfPresent([Silence].self, forKey: .silences) ?? []
        silencedEvents = try c.decodeIfPresent(Int.self, forKey: .silencedEvents) ?? 0
    }
}

enum Durations {
    /// "45s", "12m", "3h 5m", "2d 4h".
    static func short(_ seconds: Int) -> String {
        if seconds < 60 { return "\(max(seconds, 0))s" }
        let m = seconds / 60
        if m < 60 { return "\(m)m" }
        let h = m / 60, rm = m % 60
        if h < 24 { return rm == 0 ? "\(h)h" : "\(h)h \(rm)m" }
        let d = h / 24, rh = h % 24
        return rh == 0 ? "\(d)d" : "\(d)d \(rh)h"
    }
}
