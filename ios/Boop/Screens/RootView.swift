import SwiftUI

struct RootView: View {
    @Environment(AppSession.self) private var session
    @Environment(PushManager.self) private var push
    @Environment(PreferencesStore.self) private var store

    var body: some View {
        ZStack {
            DS.Colors.bg.ignoresSafeArea()
            if session.isPaired && !session.onboarding {
                MainTabs()
                    .transition(.opacity.combined(with: .scale(scale: 0.98)))
            } else {
                PairingView()
                    .transition(.opacity)
            }
        }
        .animation(DS.Motion.settle, value: session.isPaired && !session.onboarding)
        .onChange(of: session.isPaired) { _, paired in
            // Disconnect or re-pair: drop the old server's data and clear the badge.
            if !paired { store.reset() }
        }
        .onChange(of: session.serverURL) { old, new in
            // Paired to a different server without a disconnect in between.
            if old != nil, new != nil, old != new { store.reset() }
        }
    }
}

private struct MainTabs: View {
    @Environment(AppSession.self) private var session
    @Environment(PushManager.self) private var push
    @Environment(PreferencesStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @State private var selected: EventRoute?
    @State private var tagFilter: String?
    @State private var tab: Section = .inbox
    @State private var foregroundRefreshTask: Task<Void, Never>?

    enum Section: Hashable { case inbox, mutes, projects, settings }

    var body: some View {
        TabView(selection: $tab) {
            Tab("Inbox", systemImage: "tray.full", value: Section.inbox) {
                InboxView(selected: $selected, tagFilterRequest: $tagFilter)
            }
            .badge(store.unreadCount)
            Tab("Mutes", systemImage: "bell.slash", value: Section.mutes) {
                SilencesView()
            }
            Tab("Projects", systemImage: "square.stack", value: Section.projects) {
                ProjectsView()
            }
            Tab("Settings", systemImage: "slider.horizontal.3", value: Section.settings) {
                SettingsView()
            }
        }
        .task { if let c = session.client { await store.refresh(c) } }
        .onChange(of: scenePhase) { _, phase in
            guard phase == .active, let c = session.client else { return }
            foregroundRefreshTask?.cancel()
            foregroundRefreshTask = Task { await store.refresh(c) }
        }
        .onDisappear {
            foregroundRefreshTask?.cancel()
            foregroundRefreshTask = nil
        }
        .onChange(of: push.pendingEventID) { _, id in
            guard let id else { return }
            tab = .inbox
            selected = EventRoute(id: id, summary: push.pendingSummary)
            push.pendingEventID = nil
        }
    }
}

/// Navigation destination for an event, carrying the push title/body as a fallback.
struct EventRoute: Hashable, Identifiable {
    let id: String
    var summary: (title: String, body: String)?

    static func == (a: EventRoute, b: EventRoute) -> Bool { a.id == b.id }
    func hash(into hasher: inout Hasher) { hasher.combine(id) }
}
