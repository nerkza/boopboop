import SwiftUI

/// Lists, creates and deletes tag styles (colour + optional label per tag key or key=value).
struct TagStylesView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @State private var key = ""
    @State private var value = ""
    @State private var label = ""
    @State private var color = "#7c83e8"
    @State private var saving = false
    @State private var error: String?

    var body: some View {
        Form {
            Section {
                if store.tagStyles.isEmpty {
                    Text("No tag styles yet.").foregroundStyle(DS.Colors.textMuted)
                }
                ForEach(store.tagStyles) { s in
                    HStack {
                        TagPill(key: s.tagKey, value: s.tagValue.isEmpty ? "any" : s.tagValue)
                        Spacer()
                        Text(s.tagValue.isEmpty ? "All values" : "Exact value")
                            .font(DS.Text.caption)
                            .foregroundStyle(DS.Colors.textMuted)
                    }
                }
                .onDelete { idx in
                    let ids = idx.map { store.tagStyles[$0].id }
                    Task {
                        guard let client = session.client else { return }
                        for id in ids {
                            do { try await store.deleteTagStyle(client, id: id) } catch {
                                self.error = (error as? APIError)?.message ?? error.localizedDescription
                            }
                        }
                    }
                }
            } header: {
                Text("Styles")
            } footer: {
                Text("An exact key=value style wins over a style for the whole key.")
            }

            Section {
                TextField("Tag key, e.g. env", text: $key)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                TextField("Value (optional), e.g. prod", text: $value)
                    .textInputAutocapitalization(.never).autocorrectionDisabled()
                TextField("Label (optional)", text: $label)
                SwatchPicker(hex: $color, allowsNone: false)
                if !key.trimmingCharacters(in: .whitespaces).isEmpty {
                    HStack {
                        Text("Preview").foregroundStyle(DS.Colors.textMuted)
                        Spacer()
                        TagPill(key: key, value: value.isEmpty ? "any" : value)
                            .environment(\.tagStyles, TagStyleLookup([TagStyle(id: "draft", tagKey: key, tagValue: value.isEmpty ? "" : value, color: color, label: label)]))
                    }
                }
                Button {
                    Task { await save() }
                } label: {
                    if saving { ProgressView() } else { Text("Save style") }
                }
                .disabled(saving || key.trimmingCharacters(in: .whitespaces).isEmpty || !HexColor.isValid(color))
            } header: {
                Text("Add or update")
            }

            if !store.tags.isEmpty {
                Section("Recent tags") {
                    ForEach(store.tags.prefix(20)) { t in
                        Button {
                            key = t.key
                            value = t.value
                        } label: {
                            HStack {
                                TagPill(key: t.key, value: t.value)
                                Spacer()
                                Text("\(t.count)").font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted).monospacedDigit()
                            }
                        }
                        .buttonStyle(.plain)
                    }
                }
            }

            if let error {
                Section { Text(error).foregroundStyle(DS.Colors.outageStrong) }
            }
        }
        .scrollContentBackground(.hidden)
        .background(DS.Colors.bg)
        .navigationTitle("Tag styles")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar { EditButton() }
        .task { if let c = session.client { await store.refresh(c) } }
    }

    private func save() async {
        guard let client = session.client else { return }
        saving = true
        defer { saving = false }
        let v = value.trimmingCharacters(in: .whitespaces)
        let l = label.trimmingCharacters(in: .whitespaces)
        do {
            try await store.upsertTagStyle(client, TagStyleInput(
                tagKey: key.trimmingCharacters(in: .whitespaces),
                tagValue: v.isEmpty ? nil : v,
                color: color.lowercased(),
                label: l.isEmpty ? nil : l
            ))
            key = ""; value = ""; label = ""
            error = nil
        } catch {
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}
