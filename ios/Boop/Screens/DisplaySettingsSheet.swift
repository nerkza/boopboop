import SwiftUI

/// Inbox layout and presentation, with a live preview row at the top.
struct DisplaySettingsSheet: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            DisplaySettingsForm()
                .navigationTitle("Display & Layout")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Done") { dismiss() }.bold()
                    }
                }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
    }
}

struct DisplaySettingsForm: View {
    @Environment(DisplayPreferences.self) private var display
    @AppStorage(AppearanceMode.storageKey) private var appearance = AppearanceMode.system.rawValue

    var body: some View {
        @Bindable var display = display
        Form {
            Section("Preview") {
                VStack(spacing: display.layoutStyle == .cards ? 10 : 0) {
                    EventRow(event: SampleEvents.unread)
                    if display.layoutStyle != .cards { Divider().overlay(DS.Colors.borderHairline) }
                    EventRow(event: SampleEvents.read)
                }
                .listRowBackground(DS.Colors.bg)
                .animation(DS.Motion.snappy, value: display.layoutStyle)
            }

            Section("Appearance") {
                Picker("Theme", selection: $appearance) {
                    ForEach(AppearanceMode.allCases) { m in Text(m.label).tag(m.rawValue) }
                }
                .pickerStyle(.segmented)
                VStack(alignment: .leading, spacing: 8) {
                    Text("Accent")
                    AccentPicker(hex: $display.accentHex)
                }
            }

            Section("Layout") {
                Picker("Rows", selection: $display.layoutStyle) {
                    ForEach(DisplayPreferences.LayoutStyle.allCases) { s in
                        Text(s.label).tag(s)
                    }
                }
                .pickerStyle(.segmented)
                Picker("Timestamps", selection: $display.timestampStyle) {
                    ForEach(DisplayPreferences.TimestampStyle.allCases) { s in Text(s.label).tag(s) }
                }
            }

            Section("Show") {
                Toggle("Body preview", isOn: $display.showBodyPreview)
                Toggle("Source", isOn: $display.showSource)
                Toggle("Project colour stripe", isOn: $display.showProjectColorStripe)
                Toggle("Tags", isOn: $display.showTags)
                if display.showTags {
                    Stepper(value: $display.maxVisibleTags, in: DisplayPreferences.tagRange) {
                        LabeledContent("Tags per row", value: "\(display.maxVisibleTags)")
                    }
                }
            }

            Section {
                Button("Reset to defaults", role: .destructive) {
                    withAnimation(DS.Motion.snappy) { display.resetToDefaults() }
                }
            }
        }
        .scrollContentBackground(.hidden)
        .background(DS.Colors.bg)
    }
}

/// Curated accent swatches.
struct AccentPicker: View {
    @Binding var hex: String

    var body: some View {
        HStack(spacing: 10) {
            ForEach(DisplayPreferences.accentPalette, id: \.hex) { item in
                let selected = item.hex.lowercased() == hex.lowercased()
                Button {
                    hex = item.hex
                } label: {
                    Circle()
                        .fill(item.hex == DisplayPreferences.defaultAccentHex ? DS.Colors.accent : (Color(hexString: item.hex) ?? .gray))
                        .frame(width: 26, height: 26)
                        .overlay(Circle().stroke(selected ? DS.Colors.ink : .clear, lineWidth: 2).padding(-4))
                }
                .buttonStyle(.plain)
                .accessibilityLabel(item.name)
                .accessibilityAddTraits(selected ? .isSelected : [])
            }
        }
        .padding(.vertical, 4)
    }
}

/// Fixed events for the display preview.
enum SampleEvents {
    static let unread = Event(
        id: "preview_1", projectID: "preview", projectName: "Checkout", projectIcon: "circle:periwinkle", projectColor: "#7c83e8",
        source: "api", type: "error", level: .error, title: "Payment webhook timed out",
        body: "Stripe did not answer within 10 s; retry scheduled.", fingerprint: "webhook-timeout",
        occurredAt: .now.addingTimeInterval(-240), createdAt: .now.addingTimeInterval(-240),
        read: false, tags: ["env": "prod", "region": "eu-west", "service": "billing", "team": "payments"]
    )
    static let read = Event(
        id: "preview_2", projectID: "preview2", projectName: "Deploys", projectIcon: "square:mint", projectColor: "#4fb593",
        source: "ci", type: "deploy", level: .success, title: "web@4f2a1c shipped",
        body: "All checks passed in 3m 12s.", occurredAt: .now.addingTimeInterval(-5400), createdAt: .now.addingTimeInterval(-5400),
        read: true, tags: ["env": "prod"]
    )
}
