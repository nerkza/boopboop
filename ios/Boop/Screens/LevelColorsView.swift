import SwiftUI

/// Edits `custom_level_colors` (synced to the server, so the web UI matches).
struct LevelColorsView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @State private var draft: [String: LevelColor] = [:]
    @State private var saving = false
    @State private var error: String?

    var body: some View {
        Form {
            Section {
                ForEach(Level.allCases) { level in
                    row(level)
                }
            } footer: {
                Text("Fill is the soft background. Strong is the glyph and label colour. Each level keeps its own shape, whatever the colour. Colours sync to every device and the web UI.")
            }
            if let error {
                Section { Text(error).foregroundStyle(DS.Colors.danger) }
            }
            Section {
                Button("Reset all to traffic-light defaults", role: .destructive) { draft = [:] }
                    .disabled(draft.isEmpty)
            }
        }
        .scrollContentBackground(.hidden)
        .background(DS.Colors.bg)
        .environment(\.levelPalette, LevelPalette(overrides: draft))
        .navigationTitle("Level colours")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button {
                    Task { await save() }
                } label: {
                    if saving { ProgressView() } else { Text("Save").bold() }
                }
                .disabled(saving || draft == (store.preferences?.customLevelColors ?? [:]))
            }
        }
        .task { draft = store.preferences?.customLevelColors ?? [:] }
    }

    private func row(_ level: Level) -> some View {
        let custom = draft[level.rawValue]
        return VStack(alignment: .leading, spacing: 10) {
            HStack {
                LevelBadge(level: level, size: 16)
                    .padding(.horizontal, 10)
                    .frame(height: 30)
                    .background(LevelPalette(overrides: draft).fill(level), in: Capsule())
                Spacer()
                if custom != nil {
                    Button("Reset") { draft[level.rawValue] = nil }
                        .font(DS.Text.caption)
                        .buttonStyle(.borderless)
                }
            }
            ColorPicker("Fill", selection: binding(level, \.fill, fallback: level.fill), supportsOpacity: false)
            ColorPicker("Strong", selection: binding(level, \.strong, fallback: level.strong), supportsOpacity: false)
        }
        .padding(.vertical, 4)
    }

    private func binding(_ level: Level, _ key: WritableKeyPath<LevelColor, String>, fallback: Color) -> Binding<Color> {
        Binding(
            get: { draft[level.rawValue].flatMap { Color(hexString: $0[keyPath: key]) } ?? fallback },
            set: { color in
                var c = draft[level.rawValue] ?? LevelColor(fill: level.fill.hexString(), strong: level.strong.hexString())
                c[keyPath: key] = color.hexString()
                draft[level.rawValue] = c
            }
        )
    }

    private func save() async {
        guard let client = session.client else { return }
        saving = true
        defer { saving = false }
        do {
            try await store.updatePreferences(client, PreferencesUpdate(customLevelColors: draft))
            error = nil
        } catch {
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}
