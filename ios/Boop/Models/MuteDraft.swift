import Foundation

/// What a quick mute matches, relative to one event.
enum MuteTarget: Hashable, Sendable {
    case fingerprint, titleExact, titleContains, source, type, level
    case tag(String, String)
    /// Every event of the project.
    case project
    /// A free-form rule (no event to copy from).
    case custom
}

enum MuteDuration: Hashable, Sendable, CaseIterable, Identifiable {
    case minutes15, hour1, hours8, hours24, days7, forever, custom

    var id: Self { self }

    var label: String {
        switch self {
        case .minutes15: "15m"
        case .hour1: "1h"
        case .hours8: "8h"
        case .hours24: "24h"
        case .days7: "7d"
        case .forever: "Forever"
        case .custom: "Custom"
        }
    }

    var seconds: Int? {
        switch self {
        case .minutes15: 15 * 60
        case .hour1: 3600
        case .hours8: 8 * 3600
        case .hours24: 24 * 3600
        case .days7: 7 * 24 * 3600
        case .forever, .custom: nil
        }
    }
}

/// Mutable state behind the Quick Mute sheet; turns into a `SilenceInput`.
struct MuteDraft: Equatable, Sendable {
    var target: MuteTarget
    /// Limit the rule to the event's project (ignored for `.project`, which always is).
    var scopeToProject = true
    /// For `.custom`: nil means every project.
    var projectID: String?
    var duration: MuteDuration = .hour1
    var customEnd: Date = .now.addingTimeInterval(3 * 3600)
    var note = ""
    /// Substring for `.titleContains`; free value for `.custom`.
    var text = ""
    var customField: SilenceField = .title
    var customMode: MatchMode = .contains
    var customLevel: Level = .info

    init(event: Event?, target: MuteTarget? = nil) {
        if let event {
            self.target = target ?? (event.fingerprint.isEmpty ? .titleExact : .fingerprint)
            text = event.title
            projectID = event.projectID
        } else {
            self.target = target ?? .custom
        }
    }

    /// Targets that make sense for `event`, in display order.
    static func targets(for event: Event) -> [MuteTarget] {
        var out: [MuteTarget] = []
        if !event.fingerprint.isEmpty { out.append(.fingerprint) }
        out += [.titleExact, .titleContains]
        if !event.source.isEmpty { out.append(.source) }
        if !event.type.isEmpty { out.append(.type) }
        out.append(.level)
        out += event.sortedTags.map { .tag($0.key, $0.value) }
        out.append(.project)
        return out
    }

    static func label(_ target: MuteTarget) -> String {
        switch target {
        case .fingerprint: "Same fingerprint"
        case .titleExact: "Same title"
        case .titleContains: "Title contains…"
        case .source: "Same source"
        case .type: "Same type"
        case .level: "Same level"
        case .tag(let k, _): "Tag \(k)"
        case .project: "Entire project"
        case .custom: "Custom rule"
        }
    }

    /// The value the rule would match for `event`, for display.
    static func preview(_ target: MuteTarget, event: Event) -> String {
        switch target {
        case .fingerprint: event.fingerprint
        case .titleExact: event.title
        case .titleContains: event.title
        case .source: event.source
        case .type: event.type
        case .level: event.level.label
        case .tag(let k, let v): "\(k)=\(v)"
        case .project: event.projectName
        case .custom: ""
        }
    }

    /// The POST body, or nil when the rule would be empty or the custom end is in the past.
    func input(event: Event?, now: Date = .now) -> SilenceInput? {
        let field: SilenceField
        var value: String
        var mode: MatchMode = .exact
        switch target {
        case .fingerprint:
            field = .fingerprint; value = event?.fingerprint ?? ""
        case .titleExact:
            field = .title; value = event?.title ?? ""
        case .titleContains:
            field = .title; value = text; mode = .contains
        case .source:
            field = .source; value = event?.source ?? ""
        case .type:
            field = .type; value = event?.type ?? ""
        case .level:
            field = .level; value = event?.level.rawValue ?? ""
        case .tag(let k, let v):
            field = .tag; value = "\(k)=\(v)"
        case .project:
            field = .all; value = "*"
        case .custom:
            field = customField
            switch customField {
            case .all: value = "*"
            case .level: value = customLevel.rawValue
            default:
                value = text
                mode = customField.supportsContains ? customMode : .exact
            }
        }
        value = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !value.isEmpty else { return nil }

        var project: String?
        switch target {
        case .project: project = event?.projectID ?? projectID
        case .custom: project = projectID
        default: project = scopeToProject ? (event?.projectID ?? projectID) : nil
        }
        if target == .project && (project ?? "").isEmpty { return nil }

        var input = SilenceInput(projectID: project, field: field, value: value, matchMode: mode)
        let trimmedNote = note.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmedNote.isEmpty { input.note = trimmedNote }
        switch duration {
        case .forever: break
        case .custom:
            guard customEnd > now else { return nil }
            input.expiresAt = ISO8601.format(customEnd)
        default:
            input.durationSeconds = duration.seconds
        }
        return input
    }
}
