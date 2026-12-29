import SwiftUI

/// The traffic-light glyph of a level: shape and colour together, never colour alone.
/// Filled glyphs get a white or dark mark, whichever reads better on the shape colour,
/// so custom level colours stay legible.
struct LevelGlyph: View {
    let level: Level
    var size: CGFloat = 20
    @Environment(\.levelPalette) private var palette
    @Environment(\.self) private var environment
    @ScaledMetric(relativeTo: .body) private var scale: CGFloat = 1

    var body: some View {
        let shape = palette.glyph(level)
        let side = size * min(scale, 1.6)
        Group {
            if level == .info {
                Image(systemName: level.symbol)
                    .font(.system(size: side, weight: .medium))
                    .foregroundStyle(shape)
            } else {
                Image(systemName: level.symbol)
                    .font(.system(size: side, weight: .medium))
                    .symbolRenderingMode(.palette)
                    .foregroundStyle(Self.mark(on: shape.resolve(in: environment)), shape)
            }
        }
        .frame(width: side + 2, height: side + 2)
        .accessibilityLabel(level.label)
    }

    /// White on dark shapes (reds, deep greens), near-black on light ones (amber, bright green).
    static func mark(on c: Color.Resolved) -> Color {
        let luminance = 0.2126 * Double(c.linearRed) + 0.7152 * Double(c.linearGreen) + 0.0722 * Double(c.linearBlue)
        return luminance > 0.4 ? Color(hex: 0x14151F) : .white
    }
}

/// Glyph + label in the level's ink: event detail, group view, occurrences.
struct LevelBadge: View {
    let level: Level
    var showLabel = true
    var size: CGFloat = 14
    @Environment(\.levelPalette) private var palette

    var body: some View {
        HStack(spacing: 6) {
            LevelGlyph(level: level, size: size)
            if showLabel {
                Text(level.label).font(DS.Text.small).foregroundStyle(palette.strong(level))
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(level.label)
    }
}
