import SwiftUI

@MainActor
@Observable
final class SilencesModel {
    var silences: [Silence] = []
    var silencedEvents = 0
    var includeExpired = false
    var loading = false
    var error: String?
    private(set) var loadedOnce = false

    func refresh(_ client: APIClient) async {
        loading = true
        defer { loading = false; loadedOnce = true }
        do {
            let r = try await client.silences(includeExpired: includeExpired)
            withAnimation(DS.Motion.settle) {
                silences = r.silences
                silencedEvents = r.silencedEvents
            }
            error = nil
        } catch {
            if Task.isCancelled { return }
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    func delete(_ client: APIClient, _ s: Silence) async {
        let before = silences
        withAnimation(DS.Motion.snappy) { silences.removeAll { $0.id == s.id } }
        do {
            try await client.deleteSilence(id: s.id)
        } catch {
            withAnimation(DS.Motion.snappy) { silences = before }
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}

/// The Mutes tab: quiet hours summary, active (and optionally expired) mute rules.
struct SilencesView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @State private var model = SilencesModel()
    @State private var newMute: MuteRequest?

    var body: some View {
        NavigationStack {
            List {
                Section {
                    NavigationLink {
                        DeliveryPreferencesView()
                    } label: {
                        quietHoursCard
                    }
                    .listRowBackground(DS.Colors.surface)
                }

                Section {
                    if let error = model.error {
                        Notice(tone: .bad, text: error)
                            .listRowBackground(DS.Colors.bg)
                            .listRowSeparator(.hidden)
                    }
                    if model.silences.isEmpty && model.loadedOnce {
                        EmptyState(title: model.includeExpired ? "No mutes" : "No active mutes",
                                   message: "Swipe left on an inbox row, or tap + to mute something.",
                                   systemImage: "bell.slash")
                            .listRowBackground(DS.Colors.bg)
                            .listRowSeparator(.hidden)
                    }
                    ForEach(model.silences) { s in
                        SilenceRow(silence: s)
                            .listRowBackground(DS.Colors.surface)
                            .swipeActions(edge: .trailing) {
                                Button(role: .destructive) {
                                    Task { if let c = session.client { await model.delete(c, s) } }
                                } label: {
                                    Label(s.active ? "Unmute" : "Delete", systemImage: "trash")
                                }
                            }
                    }
                } header: {
                    HStack {
                        Text(model.includeExpired ? "All mutes" : "Active mutes")
                        Spacer()
                        Toggle("Show expired", isOn: $model.includeExpired)
                            .toggleStyle(.button)
                            .font(DS.Text.caption)
                            .accessibilityIdentifier("mutes.showExpired")
                    }
                    .textCase(nil)
                } footer: {
                    if model.silencedEvents > 0 {
                        Text("\(model.silencedEvents) stored events matched a mute rule.")
                    }
                }
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(DS.Colors.bg)
            .navigationTitle("Mutes")
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button {
                        newMute = MuteRequest(event: nil)
                    } label: {
                        Image(systemName: "plus")
                    }
                    .accessibilityLabel("New mute")
                }
            }
            .sheet(item: $newMute, onDismiss: { Task { await reload() } }) { req in
                QuickMuteSheet(event: req.event, initialTarget: req.target)
            }
            .refreshable { await reload() }
            .task(id: model.includeExpired) { await reload() }
        }
    }

    private var quietHoursCard: some View {
        let q = store.preferences?.quietHours ?? .default
        return HStack(spacing: 12) {
            Image(systemName: q.enabled ? "moon.fill" : "moon")
                .font(.system(size: 18, weight: .semibold))
                .foregroundStyle(q.enabled ? AnyShapeStyle(.tint) : AnyShapeStyle(DS.Colors.textMuted))
                .frame(width: 28)
            VStack(alignment: .leading, spacing: 3) {
                Text("Quiet hours").font(DS.Text.setting).foregroundStyle(DS.Colors.ink)
                Text(store.preferences == nil ? "Loading…" : q.summary)
                    .font(DS.Text.caption)
                    .foregroundStyle(DS.Colors.textMuted)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 4)
    }

    private func reload() async {
        guard let client = session.client else { return }
        await model.refresh(client)
        if store.preferences == nil || store.projects.isEmpty { await store.refresh(client) }
    }
}

struct SilenceRow: View {
    let silence: Silence
    @Environment(PreferencesStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                if let id = silence.projectID, let p = store.project(id: id) {
                    ProjectLogo(project: p, size: 16)
                } else {
                    Image(systemName: silence.fieldKind == .all ? "speaker.slash.fill" : "bell.slash.fill")
                        .font(.system(size: 11, weight: .semibold))
                        .foregroundStyle(silence.active ? AnyShapeStyle(.tint) : AnyShapeStyle(DS.Colors.textInactive))
                        .frame(width: 16)
                }
                Text(silence.projectName ?? (silence.projectID == nil ? "All projects" : "Project"))
                    .font(DS.Text.caption)
                    .foregroundStyle(DS.Colors.textSecondary)
                Spacer()
                remaining
            }
            Text(silence.summary)
                .font(DS.Text.rowTitle)
                .foregroundStyle(silence.active ? DS.Colors.ink : DS.Colors.textMuted)
                .lineLimit(2)
            if !silence.note.isEmpty {
                Text(silence.note)
                    .font(DS.Text.meta)
                    .foregroundStyle(DS.Colors.textMuted)
                    .lineLimit(2)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder
    private var remaining: some View {
        if let end = silence.expiresAt, silence.active, end > .now {
            // Re-renders each minute so the countdown stays current.
            TimelineView(.periodic(from: .now, by: 30)) { ctx in
                Text(silence.remaining(now: ctx.date))
                    .font(DS.Text.caption)
                    .foregroundStyle(DS.Colors.textMuted)
                    .monospacedDigit()
            }
        } else {
            Text(silence.remaining())
                .font(DS.Text.caption)
                .foregroundStyle(silence.isPermanent ? AnyShapeStyle(.tint) : AnyShapeStyle(DS.Colors.textInactive))
        }
    }
}
