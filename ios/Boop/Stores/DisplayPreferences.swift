import SwiftUI
import Observation

/// System / Light / Dark, applied with `.preferredColorScheme` at the app root.
enum AppearanceMode: String, CaseIterable, Identifiable, Sendable {
    case system, light, dark

    static let storageKey = "boop.appearance"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .system: "System"
        case .light: "Light"
        case .dark: "Dark"
        }
    }

    var colorScheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }
}

/// How the inbox looks. Local to this phone, backed by `UserDefaults`.
@MainActor
@Observable
final class DisplayPreferences {
    enum LayoutStyle: String, CaseIterable, Identifiable, Sendable {
        /// One line per event.
        case compact
        /// Two lines: meta + title (+ body preview).
        case comfortable
        /// Rounded cards with spacing.
        case cards

        var id: String { rawValue }
        var label: String {
            switch self {
            case .compact: "Compact"
            case .comfortable: "Comfortable"
            case .cards: "Cards"
            }
        }
        var systemImage: String {
            switch self {
            case .compact: "list.bullet"
            case .comfortable: "list.bullet.rectangle"
            case .cards: "rectangle.grid.1x2"
            }
        }
    }

    enum TimestampStyle: String, CaseIterable, Identifiable, Sendable {
        case relative, absolute
        var id: String { rawValue }
        var label: String { self == .relative ? "Relative" : "Absolute" }
    }

    static let defaultAccentHex = "#7c83e8"
    static let tagRange = 1...6

    /// Curated accent palette (name, hex).
    static let accentPalette: [(name: String, hex: String)] = [
        ("Periwinkle", "#7c83e8"),
        ("Sky", "#5aa9e6"),
        ("Mint", "#4fb593"),
        ("Amber", "#e0a03a"),
        ("Coral", "#ec7a6b"),
        ("Blush", "#e88cb0"),
        ("Violet", "#9b7bea"),
        ("Graphite", "#7d8296"),
    ]

    enum Keys {
        static let layout = "boop.display.layout"
        static let body = "boop.display.showBody"
        static let tags = "boop.display.showTags"
        static let source = "boop.display.showSource"
        static let stripe = "boop.display.showStripe"
        static let timestamp = "boop.display.timestamp"
        static let maxTags = "boop.display.maxTags"
        static let accent = "boop.display.accent"
    }

    @ObservationIgnored private let defaults: UserDefaults

    var layoutStyle: LayoutStyle { didSet { defaults.set(layoutStyle.rawValue, forKey: Keys.layout) } }
    var showBodyPreview: Bool { didSet { defaults.set(showBodyPreview, forKey: Keys.body) } }
    var showTags: Bool { didSet { defaults.set(showTags, forKey: Keys.tags) } }
    var showSource: Bool { didSet { defaults.set(showSource, forKey: Keys.source) } }
    var showProjectColorStripe: Bool { didSet { defaults.set(showProjectColorStripe, forKey: Keys.stripe) } }
    var timestampStyle: TimestampStyle { didSet { defaults.set(timestampStyle.rawValue, forKey: Keys.timestamp) } }
    var maxVisibleTags: Int {
        didSet {
            let clamped = min(max(maxVisibleTags, Self.tagRange.lowerBound), Self.tagRange.upperBound)
            if clamped != maxVisibleTags { maxVisibleTags = clamped; return }
            defaults.set(maxVisibleTags, forKey: Keys.maxTags)
        }
    }
    var accentHex: String {
        didSet {
            if !HexColor.isValid(accentHex) { accentHex = Self.defaultAccentHex; return }
            defaults.set(accentHex, forKey: Keys.accent)
        }
    }

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        layoutStyle = defaults.string(forKey: Keys.layout).flatMap(LayoutStyle.init(rawValue:)) ?? .comfortable
        showBodyPreview = defaults.object(forKey: Keys.body) as? Bool ?? true
        showTags = defaults.object(forKey: Keys.tags) as? Bool ?? true
        showSource = defaults.object(forKey: Keys.source) as? Bool ?? true
        showProjectColorStripe = defaults.object(forKey: Keys.stripe) as? Bool ?? true
        timestampStyle = defaults.string(forKey: Keys.timestamp).flatMap(TimestampStyle.init(rawValue:)) ?? .relative
        let tags = defaults.object(forKey: Keys.maxTags) as? Int ?? 3
        maxVisibleTags = min(max(tags, Self.tagRange.lowerBound), Self.tagRange.upperBound)
        let accent = defaults.string(forKey: Keys.accent) ?? Self.defaultAccentHex
        accentHex = HexColor.isValid(accent) ? accent : Self.defaultAccentHex
    }

    /// The app accent: the default periwinkle adapts to dark mode; a custom pick is used as-is.
    var accentColor: Color {
        if accentHex.lowercased() == Self.defaultAccentHex { return DS.Colors.accent }
        return Color(hexString: accentHex) ?? DS.Colors.accent
    }

    func resetToDefaults() {
        layoutStyle = .comfortable
        showBodyPreview = true
        showTags = true
        showSource = true
        showProjectColorStripe = true
        timestampStyle = .relative
        maxVisibleTags = 3
        accentHex = Self.defaultAccentHex
    }
}
