import SwiftUI

/// Quiet hours, default cooldown and per-level push sound / interruption level (server preferences).
struct DeliveryPreferencesView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @State private var draft = Preferences.default
    @State private var loaded = false
    @State private var saving = false
    @State private var error: String?
    @State private var saved = false
    /// Hides "Saved" after a pause. Cancelled by a new save and when the view goes away.
    @State private var savedReset: Task<Void, Never>?

    private static let cooldownChoices = [0, 30, 60, 120, 300, 600, 900, 1800, 3600]

    var body: some View {
        Form {
            Section {
                Toggle("Quiet hours", isOn: $draft.quietHours.enabled)
                if draft.quietHours.enabled {
                    DatePicker("Start", selection: clock(\.start), displayedComponents: .hourAndMinute)
                    DatePicker("End", selection: clock(\.end), displayedComponents: .hourAndMinute)
                    NavigationLink {
                        TimeZonePicker(selection: $draft.quietHours.timezone)
                    } label: {
                        LabeledContent("Time zone", value: draft.quietHours.timezone)
                    }
                    Picker("Let through", selection: $draft.quietHours.bypassLevel) {
                        Text("Nothing").tag("")
                        ForEach(Level.allCases) { l in Label("\(l.label) and above", systemImage: l.symbol).tag(l.rawValue) }
                    }
                }
            } header: {
                Text("Quiet hours")
            } footer: {
                Text("During quiet hours events are stored but not pushed, except levels you let through.")
            }

            Section {
                Picker("Default cooldown", selection: $draft.defaultCooldownSeconds) {
                    ForEach(cooldownOptions(including: draft.defaultCooldownSeconds), id: \.self) { s in
                        Text(s == 0 ? "Off" : Durations.short(s)).tag(s)
                    }
                }
            } header: {
                Text("Cooldown")
            } footer: {
                Text("After a push, repeats of the same fingerprint stay quiet for this long. Projects can override it.")
            }

            Section {
                ForEach(Level.allCases) { level in
                    LevelPushRow(level: level, config: Binding(
                        get: { draft.push(for: level) },
                        set: { draft.levelPushConfig[level.rawValue] = $0 }
                    ))
                }
            } header: {
                Text("Per-level push")
            } footer: {
                Text("A project's own sound or interruption level wins over these.")
            }

            if let error {
                Section { Text(error).foregroundStyle(DS.Colors.danger) }
            }
        }
        .scrollContentBackground(.hidden)
        .background(DS.Colors.bg)
        .navigationTitle("Delivery")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button {
                    Task { await save() }
                } label: {
                    if saving { ProgressView() } else { Text(saved ? "Saved" : "Save").bold() }
                }
                .disabled(!loaded || saving || draft == store.preferences)
            }
        }
        .onDisappear {
            savedReset?.cancel()
            savedReset = nil
        }
        .task {
            if let p = store.preferences { draft = p; loaded = true }
            if let client = session.client {
                await store.refresh(client)
                if let p = store.preferences { draft = p; loaded = true }
            }
        }
    }

    private func cooldownOptions(including v: Int) -> [Int] {
        Self.cooldownChoices.contains(v) ? Self.cooldownChoices : (Self.cooldownChoices + [v]).sorted()
    }

    /// Binds an "HH:MM" string to a Date for DatePicker.
    private func clock(_ key: WritableKeyPath<QuietHours, String>) -> Binding<Date> {
        Binding(
            get: { ClockTime.date(from: draft.quietHours[keyPath: key]) },
            set: { draft.quietHours[keyPath: key] = ClockTime.string(from: $0) }
        )
    }

    private func save() async {
        guard let client = session.client else { return }
        savedReset?.cancel()
        savedReset = nil
        saved = false
        saving = true
        do {
            try await store.updatePreferences(client, PreferencesUpdate(
                quietHours: draft.quietHours,
                defaultCooldownSeconds: draft.defaultCooldownSeconds,
                levelPushConfig: draft.levelPushConfig
            ))
            // Stop the spinner first, so the button can show "Saved".
            saving = false
            if let p = store.preferences { draft = p }
            error = nil
            saved = true
            savedReset = Task {
                try? await Task.sleep(for: .seconds(1.5))
                if !Task.isCancelled { saved = false }
            }
        } catch {
            saving = false
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}

/// "HH:MM" ↔ Date (today, current calendar).
enum ClockTime {
    static func date(from s: String, calendar: Calendar = .current) -> Date {
        let parts = s.split(separator: ":").compactMap { Int($0) }
        let h = parts.count > 0 ? parts[0] : 0, m = parts.count > 1 ? parts[1] : 0
        return calendar.date(bySettingHour: min(max(h, 0), 23), minute: min(max(m, 0), 59), second: 0, of: .now) ?? .now
    }

    static func string(from d: Date, calendar: Calendar = .current) -> String {
        let c = calendar.dateComponents([.hour, .minute], from: d)
        return String(format: "%02d:%02d", c.hour ?? 0, c.minute ?? 0)
    }
}

private struct LevelPushRow: View {
    let level: Level
    @Binding var config: LevelPush
    @Environment(\.levelPalette) private var palette

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                LevelGlyph(level: level, size: 16)
                Text(level.label).font(DS.Text.setting).foregroundStyle(palette.strong(level))
                Spacer()
                SoundPreviewButton(sound: config.sound)
            }
            Picker("Sound", selection: $config.sound) {
                ForEach(PushSound.allCases) { s in Text(s.label).tag(s) }
            }
            Picker("Interruption", selection: $config.interruptionLevel) {
                ForEach(InterruptionLevel.allCases) { i in Text(i.label).tag(i) }
            }
        }
        .padding(.vertical, 4)
    }
}

/// Searchable list of IANA time zones.
struct TimeZonePicker: View {
    @Binding var selection: String
    @Environment(\.dismiss) private var dismiss
    @State private var search = ""

    private var zones: [String] {
        let all = ["UTC"] + TimeZone.knownTimeZoneIdentifiers.sorted()
        let q = search.trimmingCharacters(in: .whitespaces)
        return q.isEmpty ? all : all.filter { $0.localizedCaseInsensitiveContains(q) }
    }

    var body: some View {
        List {
            if search.isEmpty {
                Section {
                    zoneRow(TimeZone.current.identifier, title: "Current: \(TimeZone.current.identifier)")
                }
            }
            Section {
                ForEach(zones, id: \.self) { zoneRow($0, title: $0) }
            }
        }
        .searchable(text: $search, prompt: "Search time zones")
        .navigationTitle("Time zone")
        .navigationBarTitleDisplayMode(.inline)
    }

    private func zoneRow(_ id: String, title: String) -> some View {
        Button {
            selection = id
            dismiss()
        } label: {
            HStack {
                Text(title).foregroundStyle(DS.Colors.ink)
                Spacer()
                if selection == id { Image(systemName: "checkmark").foregroundStyle(.tint) }
            }
        }
    }
}
