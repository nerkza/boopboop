import SwiftUI

/// A `key value` pill coloured by the matching server tag style (exact → key → neutral).
struct TagPill: View {
    let key: String
    let value: String
    var compact = false
    @Environment(\.tagStyles) private var styles

    var body: some View {
        let style = styles.style(key: key, value: value)
        let tint = style.flatMap { Color(hexString: $0.color) }
        HStack(spacing: 4) {
            if let tint {
                Circle().fill(tint).frame(width: 6, height: 6)
            }
            if let label = style?.label, !label.isEmpty {
                Text(label).foregroundStyle(tint ?? DS.Colors.ink)
            } else {
                Text(key).fontWeight(.medium).foregroundStyle(DS.Colors.textMuted)
                if !value.isEmpty { Text(value).foregroundStyle(tint ?? DS.Colors.ink) }
            }
        }
        .font(compact ? DS.Text.caption : DS.Text.small)
        .lineLimit(1)
        .padding(.horizontal, compact ? 7 : 10)
        .padding(.vertical, compact ? 2 : 5)
        .background((tint ?? DS.Colors.textMuted).opacity(tint == nil ? 0.08 : 0.14), in: Capsule())
        .overlay(Capsule().stroke((tint ?? DS.Colors.ink).opacity(tint == nil ? 0.06 : 0.28)))
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Tag \(key) \(value)")
    }
}

/// The colour that represents a project: its `#rrggbb` accent, else its icon colour.
@MainActor
enum ProjectTint {
    static func color(hex: String, icon: String) -> Color? {
        if let c = Color(hexString: hex) { return c }
        return ProjectIcon.parse(icon)?.color
    }
}

/// Filter bar chip: label + optional chevron, filled when active.
struct FilterChip: View {
    let title: String
    var systemImage: String?
    var active = false
    var showsChevron = false
    var tint: Color?

    var body: some View {
        HStack(spacing: 5) {
            if let tint {
                Circle().fill(tint).frame(width: 8, height: 8)
            } else if let systemImage {
                Image(systemName: systemImage).font(.system(size: 11, weight: .semibold))
            }
            Text(title).lineLimit(1)
            if showsChevron {
                Image(systemName: "chevron.down").font(.system(size: 9, weight: .bold)).opacity(0.7)
            }
        }
        .font(DS.Text.small)
        .foregroundStyle(active ? AnyShapeStyle(.tint) : AnyShapeStyle(DS.Colors.textSecondary))
        .padding(.horizontal, 11)
        .frame(height: 30)
        .background(active ? AnyShapeStyle(.tint.opacity(0.14)) : AnyShapeStyle(DS.Colors.surface), in: Capsule())
        .overlay(Capsule().stroke(active ? AnyShapeStyle(.tint.opacity(0.35)) : AnyShapeStyle(DS.Colors.borderControl), lineWidth: 1))
        .contentShape(Capsule())
    }
}

/// Row of colour swatches with a system ColorPicker at the end.
struct SwatchPicker: View {
    @Binding var hex: String
    var allowsNone = true
    var palette: [String] = SwatchPicker.defaultPalette

    static let defaultPalette = ["#7c83e8", "#5aa9e6", "#4fb593", "#e0a03a", "#ec7a6b", "#e88cb0", "#9b7bea", "#7d8296"]

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 10) {
                if allowsNone {
                    swatch(nil)
                }
                ForEach(palette, id: \.self) { swatch($0) }
                ColorPicker("Custom colour", selection: Binding(
                    get: { Color(hexString: hex) ?? DS.Colors.accent },
                    set: { hex = $0.hexString() }
                ), supportsOpacity: false)
                .labelsHidden()
            }
            .padding(.vertical, 4)
            .padding(.horizontal, 2)
        }
    }

    private func swatch(_ value: String?) -> some View {
        let selected = value.map { $0.lowercased() == hex.lowercased() } ?? hex.isEmpty
        return Button {
            hex = value ?? ""
        } label: {
            ZStack {
                if let value, let c = Color(hexString: value) {
                    Circle().fill(c)
                } else {
                    Circle().strokeBorder(DS.Colors.borderControl, lineWidth: 1.5)
                    Image(systemName: "slash.circle").font(.system(size: 14)).foregroundStyle(DS.Colors.textMuted)
                }
            }
            .frame(width: 28, height: 28)
            .overlay(Circle().stroke(selected ? DS.Colors.ink : .clear, lineWidth: 2).padding(-4))
        }
        .buttonStyle(.plain)
        .accessibilityLabel(value ?? "No colour")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
