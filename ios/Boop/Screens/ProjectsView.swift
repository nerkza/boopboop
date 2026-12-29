import PhotosUI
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
                    EmptyState(title: "Can't load projects", message: error, systemImage: "wifi.exclamationmark",
                               actionTitle: "Try again", action: { Task { await reload() } })
                        .listRowBackground(DS.Colors.bg)
                        .listRowSeparator(.hidden)
                } else if store.projects.isEmpty && !loading {
                    EmptyState(title: "No projects", message: "Create a project in the web UI to get an API key.", systemImage: "square.stack")
                        .listRowBackground(DS.Colors.bg)
                        .listRowSeparator(.hidden)
                }
                ForEach(store.projects) { p in
                    NavigationLink(value: p.id) {
                        ProjectRow(project: p, unread: store.unreadByProject[p.id] ?? 0)
                    }
                    .listRowInsets(EdgeInsets(top: 0, leading: DS.Space.s4, bottom: 0, trailing: DS.Space.s4))
                    .listRowBackground(DS.Colors.bg)
                    .listRowSeparatorTint(DS.Colors.borderHairline)
                }
            }
            .listStyle(.plain)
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

/// A Projects row: 44 pt logo, name, one status line and the unread count.
struct ProjectRow: View {
    let project: Project
    var unread = 0

    var body: some View {
        HStack(spacing: 12) {
            ProjectLogo(project: project, size: 44)
            VStack(alignment: .leading, spacing: 2) {
                Text(project.name)
                    .font(.figtree(16, .semibold))
                    .foregroundStyle(DS.Colors.ink)
                    .lineLimit(1)
                Text(Self.status(project))
                    .font(DS.Text.meta)
                    .foregroundStyle(DS.Colors.textMuted)
                    .lineLimit(1)
            }
            Spacer(minLength: 8)
            if unread > 0 {
                Text("\(unread)")
                    .font(DS.Text.ui)
                    .foregroundStyle(.tint)
                    .monospacedDigit()
                    .accessibilityLabel("\(unread) unread")
            }
        }
        .padding(.vertical, 12)
        .accessibilityElement(children: .combine)
    }

    /// "Push on", "Push from Warning · 5m cooldown", "Pushes off". The unread count sits on the right.
    static func status(_ p: Project) -> String {
        var parts: [String] = []
        if !p.notify {
            parts.append("Pushes off")
        } else {
            parts.append(p.minLevel == .info ? "Push on" : "Push from \(p.minLevel.label)")
            if let cooldown = ProjectCooldown.rowText(p.cooldownSeconds) { parts.append(cooldown) }
        }
        return parts.joined(separator: " · ")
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
    @State private var photo: PhotosPickerItem?
    @State private var logoBusy = false
    @State private var logoError: String?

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

    /// The live project (a logo change updates the store before the form is saved).
    private var current: Project { store.project(id: original.id) ?? original }

    var body: some View {
        Form {
            if store.supportsV21 {
                logoSection
            }
            Section {
                TextField("Name", text: $draft.name)
                    .accessibilityLabel("Name")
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
            } header: {
                Text("Identity")
            } footer: {
                Text("The icon shows when the project has no logo.")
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
                Text("Tints the project's icon when it has no logo.")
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
                    ForEach(Level.allCases) { l in Label(l.label, systemImage: l.symbol).tag(l) }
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
                Section { Text(error).foregroundStyle(DS.Colors.danger) }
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

    private var logoSection: some View {
        let hasLogo = !current.logoVersion.isEmpty
        return Section {
            HStack(spacing: DS.Space.s4) {
                ProjectLogo(project: current, size: 64)
                VStack(alignment: .leading, spacing: DS.Space.s2) {
                    PhotosPicker(selection: $photo, matching: .images, photoLibrary: .shared()) {
                        Label(hasLogo ? "Replace image" : "Choose image", systemImage: "photo")
                    }
                    .disabled(logoBusy)
                    if hasLogo {
                        Button("Remove logo", systemImage: "trash", role: .destructive) {
                            Task { await removeLogo() }
                        }
                        .disabled(logoBusy)
                    }
                }
                .buttonStyle(.borderless)
                .font(DS.Text.setting)
                Spacer(minLength: 0)
                if logoBusy { ProgressView() }
            }
            .padding(.vertical, DS.Space.s1)
            if let logoError {
                Text(logoError).font(DS.Text.meta).foregroundStyle(DS.Colors.danger)
            }
        } header: {
            Text("Logo")
        } footer: {
            Text("A square crop of the picture, up to 512 × 512. It replaces the icon everywhere in the app.")
        }
        .onChange(of: photo) { _, item in
            guard let item else { return }
            Task { await uploadLogo(item) }
        }
    }

    private func uploadLogo(_ item: PhotosPickerItem) async {
        guard let client = session.client else { return }
        let gen = store.generation
        logoBusy = true
        logoError = nil
        defer { logoBusy = false; photo = nil }
        do {
            guard let data = try await item.loadTransferable(type: Data.self), let image = UIImage(data: data) else {
                logoError = "That file is not an image the app can read."
                return
            }
            guard let encoded = LogoEncoder.encode(image) else {
                logoError = "The image is too large to send. Choose a simpler image."
                return
            }
            let p = try await client.setProjectLogo(id: original.id, data: encoded.data, contentType: encoded.contentType)
            guard gen == store.generation else { return }
            ProjectLogoCache.shared.store(encoded.data, projectID: p.id, version: p.logoVersion)
            store.replace(p, ifGeneration: gen)
        } catch {
            guard gen == store.generation else { return }
            logoError = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func removeLogo() async {
        guard let client = session.client else { return }
        let gen = store.generation
        logoBusy = true
        logoError = nil
        defer { logoBusy = false }
        do {
            let p = try await client.deleteProjectLogo(id: original.id)
            store.replace(p, ifGeneration: gen)
        } catch {
            guard gen == store.generation else { return }
            logoError = (error as? APIError)?.message ?? error.localizedDescription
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
