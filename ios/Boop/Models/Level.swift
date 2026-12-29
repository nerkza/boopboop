import SwiftUI

enum Level: String, Codable, CaseIterable, Sendable, Identifiable {
    case info, success, warning, error, critical

    var id: String { rawValue }

    var label: String {
        switch self {
        case .info: "Info"
        case .success: "Success"
        case .warning: "Warning"
        case .error: "Error"
        case .critical: "Critical"
        }
    }

    /// The traffic-light glyph. Each level has its own shape, so a level never
    /// depends on colour alone.
    var symbol: String {
        switch self {
        case .critical: "exclamationmark.octagon.fill"
        case .error: "xmark.circle.fill"
        case .warning: "exclamationmark.triangle.fill"
        case .success: "checkmark.circle.fill"
        case .info: "info.circle"
        }
    }

    /// Soft tint: badge backgrounds and the critical row.
    var fill: Color {
        switch self {
        case .info: DS.Colors.levelInfo
        case .success: DS.Colors.levelSuccess
        case .warning: DS.Colors.levelWarning
        case .error: DS.Colors.levelError
        case .critical: DS.Colors.levelCritical
        }
    }

    /// Ink: labels, counts and the glyph.
    var strong: Color {
        switch self {
        case .info: DS.Colors.levelInfoStrong
        case .success: DS.Colors.levelSuccessStrong
        case .warning: DS.Colors.levelWarningStrong
        case .error: DS.Colors.levelErrorStrong
        case .critical: DS.Colors.levelCriticalStrong
        }
    }

    /// The glyph's shape colour. In light mode it is a brighter shade than the
    /// ink, because text needs more contrast than a filled shape does.
    var glyph: Color {
        switch self {
        case .info: DS.Colors.levelInfoGlyph
        case .success: DS.Colors.levelSuccessGlyph
        case .warning: DS.Colors.levelWarningGlyph
        case .error: DS.Colors.levelErrorGlyph
        case .critical: DS.Colors.levelCriticalGlyph
        }
    }

    /// Most severe first, for chips and legends.
    static let bySeverity: [Level] = [.critical, .error, .warning, .success, .info]

    /// Unknown strings from the server decode as `.info` rather than failing.
    init(lenient raw: String) {
        self = Level(rawValue: raw.lowercased()) ?? .info
    }

    /// "error,critical": the comma-separated `level` value of the v2.1 API, in a fixed order.
    static func queryValue(_ levels: Set<Level>) -> String? {
        let list = allCases.filter(levels.contains).map(\.rawValue)
        return list.isEmpty ? nil : list.joined(separator: ",")
    }
}
