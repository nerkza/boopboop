import SwiftUI

/// Opens the Quick Mute sheet for an event (or a blank rule), optionally preselecting a target.
struct MuteRequest: Identifiable {
    let id = UUID()
    let event: Event?
    var target: MuteTarget?
}

/// Creates a mute rule: pick what to match, how long, and an optional note.
struct QuickMuteSheet: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let event: Event?
    var onCreated: ((Silence) -> Void)?

    @State private var draft: MuteDraft
    @State private var saving = false
    @State private var error: String?

    init(event: Event?, initialTarget: MuteTarget? = nil, onCreated: ((Silence) -> Void)? = nil) {
        self.event = event
        self.onCreated = onCreated
        _draft = State(initialValue: MuteDraft(event: event, target: initialTarget))
    }

    var body: some View {
        NavigationStack {
            Form {
                if let event {
                    Section {
                        HStack(spacing: 12) {
                            LevelGlyph(level: event.level, size: 20)
                            VStack(alignment: .leading, spacing: 4) {
                                Text(event.displayTitle).font(DS.Text.rowTitle).foregroundStyle(DS.Colors.ink).lineLimit(2)
                                HStack(spacing: 6) {
                                    ProjectLogo(event: event, size: 16)
                                    Text(event.projectName).font(DS.Text.small).foregroundStyle(DS.Colors.textMuted)
                                }
                            }
                        }
                        .padding(.vertical, DS.Space.s1)
                        .accessibilityElement(children: .combine)
                    }
                    eventTargets(event)
                    if draft.target == .titleContains {
                        Section("Title contains") {
                            TextField("Text to match", text: $draft.text)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                        }
                    }
                    if draft.target != .project {
                        Section {
                            Toggle("Only in \(event.projectName.isEmpty ? "this project" : event.projectName)", isOn: $draft.scopeToProject)
                        }
                    }
                } else {
                    customRule
                }
                durationSection
                Section("Note") {
                    TextField("Optional: why you muted this", text: $draft.note, axis: .vertical)
                        .lineLimit(1...3)
                }
                if let error {
                    Section { Text(error).font(DS.Text.meta).foregroundStyle(DS.Colors.danger) }
                }
            }
            .scrollContentBackground(.hidden)
            .background(DS.Colors.bg)
            .navigationTitle(event == nil ? "New mute" : "Mute")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        Task { await save() }
                    } label: {
                        if saving { ProgressView() } else { Text("Mute").bold() }
                    }
                    .disabled(saving || draft.input(event: event) == nil)
                    .accessibilityIdentifier("mute.save")
                }
            }
        }
        .presentationDetents([.large])
    }

    // MARK: Sections

    private func eventTargets(_ event: Event) -> some View {
        Section {
            ForEach(MuteDraft.targets(for: event), id: \.self) { t in
                Button {
                    withAnimation(DS.Motion.snappy) { draft.target = t }
                } label: {
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(MuteDraft.label(t)).font(DS.Text.setting).foregroundStyle(DS.Colors.ink)
                            let preview = MuteDraft.preview(t, event: event)
                            if !preview.isEmpty {
                                Text(preview)
                                    .font(t == .fingerprint ? DS.Text.code : DS.Text.caption)
                                    .foregroundStyle(DS.Colors.textMuted)
                                    .lineLimit(1)
                            }
                        }
                        Spacer()
                        if draft.target == t {
                            Image(systemName: "checkmark").font(.system(size: 14, weight: .semibold)).foregroundStyle(.tint)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(draft.target == t ? .isSelected : [])
            }
        } header: {
            Text("Match")
        } footer: {
            Text("Muted events are still stored and shown in the inbox; they are just not pushed.")
        }
    }

    @ViewBuilder
    private var customRule: some View {
        Section("Match") {
            Picker("Field", selection: $draft.customField) {
                ForEach(SilenceField.allCases) { f in Text(f.label).tag(f) }
            }
            switch draft.customField {
            case .all:
                Text("Every event").foregroundStyle(DS.Colors.textMuted)
            case .level:
                Picker("Level", selection: $draft.customLevel) {
                    ForEach(Level.allCases) { l in Label(l.label, systemImage: l.symbol).tag(l) }
                }
            default:
                if draft.customField.supportsContains {
                    Picker("Mode", selection: $draft.customMode) {
                        ForEach(MatchMode.allCases) { m in Text(m.label).tag(m) }
                    }
                    .pickerStyle(.segmented)
                }
                TextField(draft.customField == .tag ? "key=value or key" : "Value", text: $draft.text)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
        }
        Section("Project") {
            Picker("Project", selection: $draft.projectID) {
                Text("All projects").tag(String?.none)
                ForEach(store.projects) { p in
                    Text(p.name).tag(String?.some(p.id))
                }
            }
        }
    }

    private var durationSection: some View {
        Section("Duration") {
            FlowLayout(spacing: 8) {
                ForEach(MuteDuration.allCases) { d in
                    Button {
                        withAnimation(DS.Motion.snappy) { draft.duration = d }
                    } label: {
                        FilterChip(title: d.label, active: draft.duration == d)
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(draft.duration == d ? .isSelected : [])
                }
            }
            .padding(.vertical, 4)
            if draft.duration == .custom {
                DatePicker("Until", selection: $draft.customEnd, in: Date.now..., displayedComponents: [.date, .hourAndMinute])
            }
        }
    }

    // MARK: Save

    private func save() async {
        guard let client = session.client, let input = draft.input(event: event) else { return }
        saving = true
        error = nil
        defer { saving = false }
        do {
            let s = try await client.createSilence(input)
            onCreated?(s)
            dismiss()
        } catch {
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}
