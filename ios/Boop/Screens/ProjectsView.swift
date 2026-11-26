import SwiftUI

/// The Projects tab: every project with its colour, push settings and unread count.
struct ProjectsView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @State private var loading = false

    var body: some View {
        NavigationStack {
            List {
                if let error = store.lastError, store.projects.isEmpty {
                    Notice(tone: .bad, text: error)
                        .listRowBackground(DS.Colors.bg)
                        .listRowSeparator(.hidden)
                }
                if store.projects.isEmpty && !loading {
                    EmptyState(title: "No projects", message: "Create a project in the web UI to get an API key.", systemImage: "square.stack")
                        .listRowBackground(DS.Colors.bg)
                        .listRowSeparator(.hidden)
                }
                ForEach(store.projects) { p in
                    NavigationLink(value: p.id) {
                        ProjectRow(project: p, unread: store.unreadByProject[p.id] ?? 0)
                    }
                    .listRowBackground(DS.Colors.surface)
                }
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(DS.Colors.bg)
            .navigationTitle("Projects")
            .navigationDestination(for: String.self) { id in
                if let p = store.project(id: id) {
                    ProjectEditView(project: p)
                }
            }
            .refreshable { await reload() }
            .task { await reload() }
            .overlay {
                if loading && store.projects.isEmpty { ProgressView() }
            }
        }
    }

    private func reload() async {
        guard let client = session.client else { return }
        let gen = store.generation
        loading = true
        defer { if gen == store.generation { loading = false } }
        await store.refreshProjects(client, expectedGeneration: gen)
        guard gen == store.generation else { return }
        await store.refreshUnread(client, expectedGeneration: gen)
    }
}

struct ProjectRow: View {
    let project: Project
    var unread = 0
    @Environment(\.levelPalette) private var palette

    var body: some View {
        HStack(spacing: 12) {
            ZStack {
                RoundedRectangle(cornerRadius: 8, style: .continuous)
                    .fill((ProjectTint.color(hex: project.color, icon: project.icon) ?? DS.Colors.textMuted).opacity(0.16))
                if project.icon.isEmpty {
                    Circle().fill(ProjectTint.color(hex: project.color, icon: project.icon) ?? DS.Colors.textMuted).frame(width: 12, height: 12)
                } else {
                    ProjectIcon(icon: project.icon, size: 18)
                }
            }
            .frame(width: 34, height: 34)
            .overlay(alignment: .leading) {
                if let c = Color(hexString: project.color) {
                    RoundedRectangle(cornerRadius: 2).fill(c).frame(width: 3, height: 22).offset(x: -8)
                }
            }

            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(project.name).font(DS.Text.rowTitle).foregroundStyle(DS.Colors.ink).lineLimit(1)
                    if unread > 0 {
                        Text("\(unread)")
                            .font(DS.Text.caption)
                            .foregroundStyle(.tint)
                            .padding(.horizontal, 6)
                            .padding(.vertical, 1)
                            .background(.tint.opacity(0.14), in: Capsule())
                            .monospacedDigit()
                    }
                }
                HStack(spacing: 6) {
                    Image(systemName: project.notify ? "bell.fill" : "bell.slash")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundStyle(project.notify ? DS.Colors.textSecondary : DS.Colors.textInactive)
                    Text(project.notify ? "≥ \(project.minLevel.label)" : "Pushes off")
                    if project.pushSound != .default { Text("· \(project.pushSound.label)") }
                    if project.interruptionLevel != .auto { Text("· \(project.interruptionLevel.label)") }
                    if let cooldown = ProjectCooldown.rowText(project.cooldownSeconds) { Text("· \(cooldown)") }
                }
                .font(DS.Text.caption)
                .foregroundStyle(DS.Colors.textMuted)
                .lineLimit(1)
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 4)
    }
}

/// Edits a project's identity and push behaviour (PATCH /api/v1/projects/{id}).
struct ProjectEditView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    let original: Project
    @State private var draft: Project
    @State private var tagsText: String
    @State private var saving = false
    @State private var error: String?


    init(project: Project) {
        original = project
        _draft = State(initialValue: project)
        _tagsText = State(initialValue: project.tags.joined(separator: ", "))
    }

    private var edited: Project {
        var p = draft
        p.tags = tagsText.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        p.name = p.name.trimmingCharacters(in: .whitespacesAndNewlines)
        return p
    }

    private var update: ProjectUpdate { ProjectUpdate(from: original, to: edited) }

    var body: some View {
        Form {
            Section("Identity") {
                TextField("Name", text: $draft.name)
                HStack {
                    Text("Icon")
                    Spacer()
                    TextField("Emoji or shape:color", text: $draft.icon)
                        .multilineTextAlignment(.trailing)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .frame(maxWidth: 180)
                    ProjectIcon(icon: draft.icon, size: 18)
                }
            }

            Section {
                SwatchPicker(hex: $draft.color)
                if !draft.color.isEmpty {
                    LabeledContent("Hex", value: draft.color)
                        .font(DS.Text.code)
                }
            } header: {
                Text("Colour")
            } footer: {
                Text("Shown as the stripe on inbox rows and in notifications.")
            }

            Section {
                TextField("e.g. team=web, prod", text: $tagsText)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } header: {
                Text("Project labels")
            } footer: {
                Text("Comma separated. Labels on the project itself, shown in the web UI. They are not added to events.")
            }

            Section("Push") {
                Toggle("Push notifications", isOn: $draft.notify)
                Picker("Minimum level", selection: $draft.minLevel) {
                    ForEach(Level.allCases) { l in Text(l.label).tag(l) }
                }
                .disabled(!draft.notify)
                HStack {
                    Picker("Sound", selection: $draft.pushSound) {
                        ForEach(PushSound.allCases) { s in Text(s.label).tag(s) }
                    }
                    SoundPreviewButton(sound: draft.pushSound)
                }
                .disabled(!draft.notify)
                Picker("Interruption", selection: $draft.interruptionLevel) {
                    ForEach(InterruptionLevel.allCases) { i in Text(i.label).tag(i) }
                }
                .disabled(!draft.notify)
                Picker("Cooldown", selection: $draft.cooldownSeconds) {
                    ForEach(ProjectCooldown.options(including: draft.cooldownSeconds), id: \.self) { s in
                        Text(ProjectCooldown.label(s)).tag(s)
                    }
                }
                .disabled(!draft.notify)
            }

            if let error {
                Section { Text(error).foregroundStyle(DS.Colors.outageStrong) }
            }
        }
        .scrollContentBackground(.hidden)
        .background(DS.Colors.bg)
        .navigationTitle(original.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button {
                    Task { await save() }
                } label: {
                    if saving { ProgressView() } else { Text("Save").bold() }
                }
                .disabled(saving || update.isEmpty || edited.name.isEmpty)
            }
        }
    }

    private func save() async {
        guard let client = session.client else { return }
        let gen = store.generation
        saving = true
        defer { saving = false }
        do {
            let p = try await client.updateProject(id: original.id, update)
            guard gen == store.generation else { return }
            store.replace(p, ifGeneration: gen)
            dismiss()
        } catch {
            guard gen == store.generation else { return }
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}
