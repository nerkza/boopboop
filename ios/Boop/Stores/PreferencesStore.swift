import SwiftUI
import Observation
import UserNotifications
import os

/// Level colours with the server's `custom_level_colors` applied on top of the built-in palette.
struct LevelPalette: Sendable, Equatable {
    var overrides: [String: LevelColor] = [:]

    func fill(_ level: Level) -> Color {
        overrides[level.rawValue].flatMap { Color(hexString: $0.fill) } ?? level.fill
    }

    func strong(_ level: Level) -> Color {
        overrides[level.rawValue].flatMap { Color(hexString: $0.strong) } ?? level.strong
    }

    /// The glyph colour: a custom strong colour when one is set, else the default glyph shade.
    func glyph(_ level: Level) -> Color {
        overrides[level.rawValue].flatMap { Color(hexString: $0.strong) } ?? level.glyph
    }
}

extension EnvironmentValues {
    @Entry var levelPalette = LevelPalette()
    @Entry var tagStyles = TagStyleLookup()
}

/// Server-synced settings and catalogues the screens share: preferences, tag styles,
/// projects, recent tags and the unread count (which also drives the app badge).
@MainActor
@Observable
final class PreferencesStore {
    private(set) var preferences: Preferences?
    private(set) var tagStyles: [TagStyle] = []
    private(set) var projects: [Project] = []
    private(set) var tags: [TagCount] = []
    private(set) var unreadCount = 0
    private(set) var unreadByProject: [String: Int] = [:]
    /// Unread events per level. Empty until a v2.1 server answers.
    private(set) var unreadByLevel: [Level: Int] = [:]
    /// True once the server sent `by_level` in its unread counts: a v2.1 server.
    /// A v2.0 server keeps the level filter single-select, the chips without counts
    /// and the logo section hidden (see `apply(_:)`).
    private(set) var supportsV21 = false
    var lastError: String?

    /// Sets the app icon badge. Tests replace it.
    @ObservationIgnored var badgeSetter: @Sendable (Int) async throws -> Void = { n in
        try await UNUserNotificationCenter.current().setBadgeCount(n)
    }
    /// The latest badge update. Each update waits for the one before it, so the
    /// last count set is the count shown.
    @ObservationIgnored private(set) var badgeTask: Task<Void, Never>?
    /// Bumped on every `reset()`. Async fetches capture the generation before
    /// awaiting and drop their result if a disconnect or re-pair happened first.
    @ObservationIgnored private(set) var generation: Int = 0
    private static let log = Logger(subsystem: "BoopBoop", category: "badge")

    var palette: LevelPalette { LevelPalette(overrides: preferences?.customLevelColors ?? [:]) }
    var tagLookup: TagStyleLookup { TagStyleLookup(tagStyles) }

    func project(id: String) -> Project? { projects.first { $0.id == id } }

    /// Loads everything; individual failures are tolerated (older servers lack some endpoints).
    func refresh(_ client: APIClient, expectedGeneration: Int? = nil) async {
        let gen = expectedGeneration ?? generation
        guard gen == generation else { return }
        async let p = try? client.preferences()
        async let s = try? client.tagStyles()
        async let pr = try? client.projects()
        async let t = try? client.tags()
        async let u = try? client.unreadCount()
        let (prefs, styles, projects, tags, unread) = await (p, s, pr, t, u)
        guard gen == generation, !Task.isCancelled else { return }
        if let prefs { preferences = prefs }
        if let styles { tagStyles = styles }
        if let projects { self.projects = projects.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending } }
        if let tags { self.tags = tags }
        if let unread { apply(unread) }
    }

    /// Takes in an unread-count reply; a missing `by_level` marks a v2.0 server.
    func apply(_ unread: APIClient.UnreadCounts) {
        unreadByProject = unread.byProject
        unreadByLevel = unread.byLevel ?? [:]
        supportsV21 = unread.byLevel != nil
        setUnread(unread.unreadCount)
    }

    func refreshProjects(_ client: APIClient, expectedGeneration: Int? = nil) async {
        let gen = expectedGeneration ?? generation
        guard gen == generation else { return }
        do {
            let fetched = try await client.projects().sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
            guard gen == generation, !Task.isCancelled else { return }
            projects = fetched
            lastError = nil
        } catch {
            guard gen == generation, !Task.isCancelled else { return }
            lastError = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    func refreshUnread(_ client: APIClient, expectedGeneration: Int? = nil) async {
        let gen = expectedGeneration ?? generation
        guard gen == generation else { return }
        guard let u = try? await client.unreadCount() else { return }
        guard gen == generation, !Task.isCancelled else { return }
        apply(u)
    }

    /// Updates the count and the app icon badge only when the pairing
    /// generation has not changed since the request began.
    func setUnread(_ count: Int, ifGeneration gen: Int) {
        guard gen == generation else { return }
        setUnread(count)
    }

    /// Updates the count and the app icon badge.
    func setUnread(_ count: Int) {
        unreadCount = max(count, 0)
        let n = unreadCount
        let previous = badgeTask
        previous?.cancel()
        let setter = badgeSetter
        badgeTask = Task {
            await previous?.value
            guard !Task.isCancelled else { return }
            do {
                try await setter(n)
            } catch is CancellationError {
            } catch {
                Self.log.error("Could not set the badge to \(n, privacy: .public): \(error.localizedDescription, privacy: .public)")
            }
        }
    }

    /// Forgets everything from the paired server. Called on disconnect and before
    /// a new pairing, so no data or badge from the old server stays on screen.
    func reset() {
        generation &+= 1
        preferences = nil
        tagStyles = []
        projects = []
        tags = []
        unreadByProject = [:]
        unreadByLevel = [:]
        supportsV21 = false
        lastError = nil
        setUnread(0)
    }

    func updatePreferences(_ client: APIClient, _ update: PreferencesUpdate) async throws {
        let gen = generation
        let updated = try await client.updatePreferences(update)
        guard gen == generation else { return }
        preferences = updated
    }

    func replace(_ project: Project, ifGeneration gen: Int) {
        guard gen == generation else { return }
        replace(project)
    }

    func replace(_ project: Project) {
        if let i = projects.firstIndex(where: { $0.id == project.id }) { projects[i] = project } else { projects.append(project) }
    }

    func upsertTagStyle(_ client: APIClient, _ input: TagStyleInput) async throws {
        let gen = generation
        let style = try await client.upsertTagStyle(input)
        guard gen == generation else { return }
        if let i = tagStyles.firstIndex(where: { $0.id == style.id }) { tagStyles[i] = style } else { tagStyles.append(style) }
    }

    func deleteTagStyle(_ client: APIClient, id: String) async throws {
        let gen = generation
        try await client.deleteTagStyle(id: id)
        guard gen == generation else { return }
        tagStyles.removeAll { $0.id == id }
    }
}
