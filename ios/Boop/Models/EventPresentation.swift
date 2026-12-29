import Foundation

/// Removes a redundant project prefix from an event title, because the row
/// already shows the project: "Budgitrack · New subscriber" → "New subscriber",
/// "PetrolPal website is down" → "Website is down".
enum TitleCleaner {
    /// Checked in order; a plain space is the last resort.
    static let separators = [" · ", " • ", ": ", " - ", " – ", " — ", " | "]

    static func clean(_ title: String, projectName: String, projectSlug: String = "") -> String {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        for name in [projectName, projectSlug] {
            let name = name.trimmingCharacters(in: .whitespaces)
            guard !name.isEmpty, let r = t.range(of: name, options: [.caseInsensitive, .anchored]) else { continue }
            let rest = t[r.upperBound...]
            var remainder: Substring?
            if let sep = separators.first(where: { rest.hasPrefix($0) }) {
                remainder = rest.dropFirst(sep.count)
            } else if rest.first == " " {
                remainder = rest.dropFirst()
            }
            guard let remainder else { continue }
            let cleaned = remainder.trimmingCharacters(in: .whitespacesAndNewlines)
            // Never leave an empty title, or one that is only punctuation.
            guard cleaned.contains(where: { $0.isLetter || $0.isNumber }) else { continue }
            return capitalisedFirst(cleaned)
        }
        return t.isEmpty ? title : t
    }

    /// Upper-cases the first letter, except in a mixed-case word such as "iOS" or "eBay".
    static func capitalisedFirst(_ s: String) -> String {
        guard let first = s.first, first.isLowercase else { return s }
        let word = s.prefix { !$0.isWhitespace }
        if word.dropFirst().contains(where: \.isUppercase) { return s }
        return first.uppercased() + s.dropFirst()
    }
}

/// The `surface` tag (where a sign-up came from) in plain words.
struct SurfaceLabel: Equatable, Sendable {
    let label: String
    let symbol: String

    /// nil for "unknown" and values the app does not know; those stay ordinary tags.
    static func from(_ value: String) -> SurfaceLabel? {
        switch value.trimmingCharacters(in: .whitespaces).lowercased() {
        case "web": SurfaceLabel(label: "Web", symbol: "globe")
        case "ios": SurfaceLabel(label: "iOS app", symbol: "iphone")
        case "android": SurfaceLabel(label: "Android app", symbol: "smartphone")
        case "mobile": SurfaceLabel(label: "Mobile app", symbol: "apps.iphone")
        default: nil
        }
    }
}

extension Event {
    /// The sign-up surface from the `surface` tag, when the app knows the value.
    var surface: SurfaceLabel? {
        sortedTags.first { $0.key == "surface" }.flatMap { SurfaceLabel.from($0.value) }
    }

    /// Tags for the row: `surface` is shown as its own label when known, and
    /// `provider` comes first because it says how someone signed up.
    var rowTags: [TagPair] {
        let showSurface = surface != nil
        let tags = sortedTags.filter { !(showSurface && $0.key == "surface") }
        return tags.filter { $0.key == "provider" } + tags.filter { $0.key != "provider" }
    }

    /// The source, only when it adds information: not when it repeats the project name or slug.
    var metaSource: String? {
        let s = source.trimmingCharacters(in: .whitespaces)
        guard !s.isEmpty else { return nil }
        func norm(_ x: String) -> String { x.lowercased().filter { $0.isLetter || $0.isNumber } }
        let n = norm(s)
        if n == norm(projectName) || n == norm(projectSlug) { return nil }
        return s
    }
}
