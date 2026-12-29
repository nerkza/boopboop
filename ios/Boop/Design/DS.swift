import SwiftUI

/// Design tokens, mirroring the CSS variables in `server/web/src/app.css`.
enum DS {
    // MARK: Colors
    /// Adaptive tokens: `Color(light, dark)`. Light values mirror `server/web/src/app.css`;
    /// dark values follow the web UI's dark palette (canvas #0E1015, card #161922).
    enum Colors {
        static let bg = Color(light: 0xFDFDFE, dark: 0x0E1015)
        /// Raised surfaces (cards, sheets' cards).
        static let surface = Color(light: 0xFDFDFE, dark: 0x161922)
        static let bgHover = Color(light: 0xFAFAFC, dark: 0x1D212D)
        static let ink = Color(light: 0x1A1B25, dark: 0xF1F3F9)
        static let surfaceDark = Color(light: 0x17181F, dark: 0x090A0E)

        static let text = ink
        static let textSecondary = Color(light: 0x6B6D7C, dark: 0xA3A8B8)
        static let textMuted = Color(light: 0x9C9EAB, dark: 0x6E7487)
        static let textInactive = Color(light: 0xB4B6C2, dark: 0x5A6072)
        static let textFaint = Color(light: 0xC2C4CE, dark: 0x4A5062)
        static let textOnDark = Color(hex: 0xFDFDFE)
        static let textOnDarkMuted = Color(hex: 0xFDFDFE).opacity(0.55)

        static let borderHairline = Color(light: 0xF0F1F5, dark: 0x232735)
        static let borderControl = Color(light: 0xE4E6EE, dark: 0x2E3345)
        /// 1 pt outline around images and logos: black 10% in light, white 10% in dark.
        static let imageOutline = Color(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(white: 1, alpha: 0.1) : UIColor(white: 0, alpha: 0.1) })
        static let dividerOnDark = Color(hex: 0xFDFDFE).opacity(0.12)

        static let accent = Color(light: 0x7C83E8, dark: 0x8B92EC)
        static let accentHover = Color(light: 0x5A62D4, dark: 0xA9AEF2)
        static let accentLine = Color(light: 0x8B92EC, dark: 0x9CA2F0)
        static let accentTint = Color(light: 0xEEF0FB, dark: 0x22264A)

        static let operational = Color(light: 0xDBDFF8, dark: 0x262B4A)
        static let operationalStrong = Color(light: 0xA9ADD9, dark: 0xA9AEF0)
        static let degraded = Color(light: 0xF5B266, dark: 0xF2A957)
        static let degradedStrong = Color(light: 0xE0912F, dark: 0xF2A957)
        static let outage = Color(light: 0x9B7BEA, dark: 0x8C6CE6)
        static let outageStrong = Color(light: 0x8A63E0, dark: 0xB59CF5)

        static let altMint = Color(light: 0x5FBF9F, dark: 0x6FD3B0)
        static let altBlush = Color(light: 0xE88CB0, dark: 0xF09CBC)
        static let altAmber = Color(light: 0xE8B34C, dark: 0xF0C060)

        // Boop event levels: a traffic light. Red for critical and error, amber for
        // warning, green for success and a quiet grey for info. `Strong` is the ink
        // (labels and counts, 4.5:1 on the canvas), `Glyph` is the shape colour and
        // the plain token is the soft tint behind badges and the critical row.
        static let levelInfo = Color(light: 0xEEEFF3, dark: 0x1F2230)
        static let levelInfoStrong = Color(light: 0x6B7084, dark: 0x8B8FA3)
        static let levelInfoGlyph = Color(light: 0x7A7F94, dark: 0x8B8FA3)
        static let levelSuccess = Color(light: 0xE3F5EC, dark: 0x14301F)
        static let levelSuccessStrong = Color(light: 0x167F4E, dark: 0x3DD68C)
        static let levelSuccessGlyph = Color(light: 0x1E9E62, dark: 0x3DD68C)
        static let levelWarning = Color(light: 0xFDF1DC, dark: 0x3A2A12)
        static let levelWarningStrong = Color(light: 0xA86400, dark: 0xFFB224)
        static let levelWarningGlyph = Color(light: 0xF5A524, dark: 0xFFB224)
        static let levelError = Color(light: 0xFCE9E9, dark: 0x3B1B20)
        static let levelErrorStrong = Color(light: 0xC62F2F, dark: 0xFF6369)
        static let levelErrorGlyph = Color(light: 0xD93A3A, dark: 0xFF6369)
        static let levelCritical = levelError
        static let levelCriticalStrong = levelErrorStrong
        static let levelCriticalGlyph = levelErrorGlyph

        /// Error text and destructive feedback (the error ink).
        static let danger = levelErrorStrong

        /// Healthy/ok status uses the success green.
        static let ok = levelSuccessGlyph
        /// Text on a success notice.
        static let okText = levelSuccessStrong

        /// Unread dot / emphasis (follows the app accent through `.tint`).
        static let unread = accent
    }

    // MARK: Radii
    enum Radius {
        static let bar: CGFloat = 2
        static let cell: CGFloat = 3
        static let row: CGFloat = 6
        static let control: CGFloat = 8
        static let tooltip: CGFloat = 10
        static let card: CGFloat = 14
        static let pill: CGFloat = 999
    }

    // MARK: Spacing
    enum Space {
        static let s1: CGFloat = 3
        static let s2: CGFloat = 8
        static let s3: CGFloat = 10
        static let s4: CGFloat = 16
        static let s5: CGFloat = 24
        static let s6: CGFloat = 40
        static let s7: CGFloat = 56
        static let pagePad: CGFloat = 20
    }

    // MARK: Type scale (Figtree, hierarchy by weight + gray)
    enum Text {
        static var wordmark: Font { .figtree(20, .bold) }
        static var metric: Font { .figtree(24, .bold) }
        static var rowTitle: Font { .figtree(15, .semibold) }
        static var statusLine: Font { .figtree(15, .medium) }
        static var setting: Font { .figtree(14, .semibold) }
        static var ui: Font { .figtree(13, .semibold) }
        static var meta: Font { .figtree(13, .medium) }
        static var small: Font { .figtree(12, .semibold) }
        static var caption: Font { .figtree(11, .medium) }
        static var code: Font { .system(size: 12, design: .monospaced) }
        static var title: Font { .figtree(28, .bold) }
    }

    /// Restrained motion: state changes should feel near-instant.
    enum Motion {
        static let snappy = Animation.spring(response: 0.32, dampingFraction: 0.86)
        static let gentle = Animation.easeOut(duration: 0.18)
        static let settle = Animation.spring(response: 0.45, dampingFraction: 0.8)
    }
}

extension Color {
    /// A colour that follows the current light/dark appearance.
    init(light: UInt32, dark: UInt32) {
        self.init(uiColor: UIColor { traits in
            UIColor(hex: traits.userInterfaceStyle == .dark ? dark : light)
        })
    }

    /// `#rrggbb` / `rrggbb` → colour; nil when malformed.
    init?(hexString: String) {
        guard let v = HexColor.parse(hexString) else { return nil }
        self.init(hex: v)
    }

    /// `#rrggbb` for this colour in the given appearance.
    func hexString(dark: Bool = false) -> String {
        let ui = UIColor(self).resolvedColor(with: UITraitCollection(userInterfaceStyle: dark ? .dark : .light))
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        ui.getRed(&r, green: &g, blue: &b, alpha: &a)
        func c(_ x: CGFloat) -> UInt32 { UInt32((min(max(x, 0), 1) * 255).rounded()) }
        return HexColor.format((c(r) << 16) | (c(g) << 8) | c(b))
    }

    init(hex: UInt32) {
        self.init(
            .sRGB,
            red: Double((hex >> 16) & 0xFF) / 255,
            green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255,
            opacity: 1
        )
    }
}

extension UIColor {
    convenience init(hex: UInt32) {
        self.init(
            red: CGFloat((hex >> 16) & 0xFF) / 255,
            green: CGFloat((hex >> 8) & 0xFF) / 255,
            blue: CGFloat(hex & 0xFF) / 255,
            alpha: 1
        )
    }
}

/// `#rrggbb` parsing shared by project colours, tag styles and level overrides.
enum HexColor {
    static func parse(_ s: String) -> UInt32? {
        var t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.hasPrefix("#") { t.removeFirst() }
        guard t.count == 6, t.allSatisfy(\.isHexDigit) else { return nil }
        return UInt32(t, radix: 16)
    }

    static func format(_ v: UInt32) -> String {
        String(format: "#%06x", v & 0xFFFFFF)
    }

    static func isValid(_ s: String) -> Bool { parse(s) != nil }
}

extension Font {
    /// Figtree when the bundled font loaded, system font otherwise.
    static func figtree(_ size: CGFloat, _ weight: Font.Weight = .regular) -> Font {
        let name: String
        switch weight {
        case .bold, .heavy, .black: name = "Figtree-Bold"
        case .semibold: name = "Figtree-SemiBold"
        case .medium: name = "Figtree-Medium"
        default: name = "Figtree-Regular"
        }
        if UIFont(name: name, size: size) != nil {
            return .custom(name, size: size)
        }
        return .system(size: size, weight: weight)
    }
}
