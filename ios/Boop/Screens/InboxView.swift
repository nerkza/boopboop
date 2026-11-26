import SwiftUI

@MainActor
@Observable
final class InboxModel {
    var events: [Event] = []
    var cursor: String?
    var loading = false
    var loadingMore = false
    var error: String?
    var level: Level?
    var project: String?
    /// Tag filters, each "key=value" or "key".
    var tags: [String] = []
    var unreadOnly = false
    /// Bound to the search bar; sent as `q` after a short debounce.
    var searchText = ""
    /// Collapse repeats of the same fingerprint into one row. Remembered across launches.
    var grouped: Bool {
        didSet { UserDefaults.standard.set(grouped, forKey: "boop.inbox.grouped") }
    }
    private(set) var loadedOnce = false

    init() {
        grouped = UserDefaults.standard.object(forKey: "boop.inbox.grouped") as? Bool ?? true
    }

    /// The server query for the current filters (also the reload trigger).
    var query: APIClient.EventQuery {
        APIClient.EventQuery(project: project, level: level, tags: tags, unread: unreadOnly ? true : nil,
                             query: searchText.trimmingCharacters(in: .whitespacesAndNewlines), grouped: grouped)
    }

    var hasFilters: Bool {
        level != nil || project != nil || !tags.isEmpty || unreadOnly || !searchText.trimmingCharacters(in: .whitespaces).isEmpty
    }

    func clearFilters() {
        level = nil
        project = nil
        tags = []
        unreadOnly = false
        searchText = ""
    }

    func toggleTag(_ tag: String) {
        if let i = tags.firstIndex(of: tag) { tags.remove(at: i) } else { tags.append(tag) }
    }

    /// Projects seen in the loaded events (fallback when the server has no projects endpoint).
    var projectsFromEvents: [Project] {
        var seen = Set<String>()
        return events.compactMap { e in
            guard seen.insert(e.projectID).inserted else { return nil }
            return Project(id: e.projectID, name: e.projectName, slug: e.projectSlug, icon: e.projectIcon, color: e.projectColor)
        }.sorted { $0.name < $1.name }
    }

    struct Group: Identifiable {
        let label: String
        let events: [Event]
        var id: String { label }
    }

    var groups: [Group] {
        var out: [Group] = []
        for e in events {
            let label = Formatting.dayGroup(e.createdAt)
            if let last = out.last, last.label == label {
                out[out.count - 1] = Group(label: label, events: last.events + [e])
            } else {
                out.append(Group(label: label, events: [e]))
            }
        }
        return out
    }

    /// The current list generation. `refresh` starts a new one; a reply from an
    /// older generation (a previous filter, or a load-more of a previous list) is dropped.
    private(set) var requestID = 0

    /// True when the reply for generation `id` may change state. A cancelled
    /// request of the current generation still clears its own spinner. A reply
    /// from a previous pairing generation is dropped completely.
    private func isCurrent(_ id: Int, clearing flag: ReferenceWritableKeyPath<InboxModel, Bool>, isCurrentPairing: () -> Bool) -> Bool {
        guard id == requestID, isCurrentPairing() else { return false }
        if Task.isCancelled {
            self[keyPath: flag] = false
            return false
        }
        return true
    }

    /// Reloads the first page. Returns the server's unread count when it sent one.
    @discardableResult
    func refresh(_ client: APIClient, isCurrentPairing: () -> Bool = { true }) async -> Int? {
        guard isCurrentPairing() else { return nil }
        requestID += 1
        let id = requestID
        loading = true
        loadingMore = false
        error = nil
        do {
            let page = try await client.events(query)
            guard isCurrent(id, clearing: \.loading, isCurrentPairing: isCurrentPairing) else { return nil }
            loadedOnce = true
            loading = false
            withAnimation(DS.Motion.settle) {
                events = page.events
                cursor = page.nextCursor
            }
            return page.unreadCount
        } catch {
            guard isCurrent(id, clearing: \.loading, isCurrentPairing: isCurrentPairing) else { return nil }
            loadedOnce = true
            loading = false
            self.error = (error as? APIError)?.message ?? error.localizedDescription
            return nil
        }
    }

    func loadMore(_ client: APIClient, isCurrentPairing: () -> Bool = { true }) async {
        guard isCurrentPairing(), let cursor, !loadingMore, !loading else { return }
        let id = requestID
        loadingMore = true
        var q = query
        q.before = cursor
        do {
            let page = try await client.events(q)
            guard isCurrent(id, clearing: \.loadingMore, isCurrentPairing: isCurrentPairing) else { return }
            loadingMore = false
            let known = Set(events.map(\.id))
            withAnimation(DS.Motion.settle) {
                events += page.events.filter { !known.contains($0.id) }
                self.cursor = page.nextCursor
            }
        } catch {
            guard isCurrent(id, clearing: \.loadingMore, isCurrentPairing: isCurrentPairing) else { return }
            loadingMore = false
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    /// Swaps in a fresher copy of an event (read state, unsilence), keeping its group info.
    func replace(_ e: Event) {
        guard let i = events.firstIndex(where: { $0.id == e.id }) else { return }
        var fresh = e
        if fresh.group == nil { fresh.group = events[i].group }
        events[i] = fresh
    }

    func setRead(_ id: String, _ read: Bool) {
        guard let i = events.firstIndex(where: { $0.id == id }) else { return }
        events[i].read = read
        events[i].readAt = read ? .now : nil
    }

    func markAllReadLocally() {
        for i in events.indices { events[i].read = true }
    }
}

struct InboxView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @Environment(DisplayPreferences.self) private var display
    @Environment(\.levelPalette) private var palette
    @Binding var selected: EventRoute?
    /// Set by other tabs (e.g. a tag tapped elsewhere) to filter the inbox.
    @Binding var tagFilterRequest: String?
    @State private var model = InboxModel()
    @State private var path: [GroupRoute] = []
    @State private var muteTarget: Event?
    @State private var showDisplay = false
    @State private var confirmReadAll = false

    var body: some View {
        NavigationStack(path: $path) {
            list
                .background(DS.Colors.bg)
                .navigationTitle("Inbox")
                .navigationBarTitleDisplayMode(.large)
                .searchable(text: $model.searchText, placement: .navigationBarDrawer(displayMode: .automatic), prompt: "Search events")
                .toolbar { toolbar }
                .sheet(item: $selected) { route in
                    EventDetailView(
                        route: route,
                        onChange: { model.replace($0) },
                        onFilterTag: { tag in
                            selected = nil
                            if !model.tags.contains(tag) { model.tags.append(tag) }
                        }
                    )
                    .presentationDetents([.fraction(0.75), .large])
                    .presentationDragIndicator(.visible)
                    .presentationBackground(DS.Colors.bg)
                    .presentationCornerRadius(DS.Radius.card + 10)
                }
                .sheet(item: $muteTarget) { event in
                    QuickMuteSheet(event: event)
                }
                .sheet(isPresented: $showDisplay) {
                    DisplaySettingsSheet()
                }
                .confirmationDialog(readAllTitle, isPresented: $confirmReadAll, titleVisibility: .visible) {
                    Button("Mark all read") { Task { await readAll() } }
                    Button("Cancel", role: .cancel) {}
                }
                .refreshable { await reload() }
                .task(id: model.query) {
                    // Debounce typing in the search bar; filter taps land almost immediately.
                    if model.loadedOnce {
                        try? await Task.sleep(for: .milliseconds(model.searchText.isEmpty ? 50 : 350))
                        if Task.isCancelled { return }
                    }
                    await reload()
                }
                .onChange(of: tagFilterRequest) { _, tag in
                    guard let tag else { return }
                    if !model.tags.contains(tag) { model.tags.append(tag) }
                    tagFilterRequest = nil
                }
                .navigationDestination(for: GroupRoute.self) { route in
                    GroupView(route: route, selected: $selected)
                }
        }
    }

    private var readAllTitle: String {
        if model.project != nil || model.level != nil { return "Mark every matching event read?" }
        return "Mark every event read?"
    }

    // MARK: List

    @ViewBuilder
    private var list: some View {
        if model.loading && model.events.isEmpty {
            ScrollView {
                filterBar
                skeleton
            }
        } else if let error = model.error, model.events.isEmpty {
            ScrollView {
                filterBar
                EmptyState(title: "Can't reach your server", message: error, systemImage: "wifi.exclamationmark")
                Button("Retry") { Task { await reload() } }.buttonStyle(.boopGhost)
            }
        } else if model.events.isEmpty {
            ScrollView {
                filterBar
                EmptyState(
                    title: model.hasFilters ? "Nothing matches" : "No events yet",
                    message: model.hasFilters ? "Try another search or clear the filters." : "Send one with curl or a client and it will show up here.",
                    systemImage: model.hasFilters ? "line.3.horizontal.decrease.circle" : "tray"
                )
                if model.hasFilters {
                    Button("Clear filters") { model.clearFilters() }.buttonStyle(.boopGhost)
                }
            }
        } else {
            let cards = display.layoutStyle == .cards
            List {
                filterBar
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                    .listRowBackground(DS.Colors.bg)
                ForEach(model.groups) { group in
                    Section {
                        ForEach(group.events) { event in
                            Button {
                                open(event)
                            } label: {
                                EventRow(event: event)
                            }
                            .buttonStyle(RowButtonStyle(cards: cards))
                            .listRowInsets(cards
                                ? EdgeInsets(top: 5, leading: DS.Space.s4, bottom: 5, trailing: DS.Space.s4)
                                : EdgeInsets(top: 0, leading: DS.Space.s4, bottom: 0, trailing: DS.Space.s4))
                            .listRowSeparator(cards ? .hidden : .automatic)
                            .listRowSeparatorTint(DS.Colors.borderHairline)
                            .listRowBackground(DS.Colors.bg)
                            .swipeActions(edge: .leading, allowsFullSwipe: true) {
                                Button {
                                    Task { await toggleRead(event) }
                                } label: {
                                    Label(event.read ? "Unread" : "Read", systemImage: event.read ? "envelope.badge" : "envelope.open")
                                }
                                .tint(display.accentColor)
                            }
                            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                                Button {
                                    muteTarget = event
                                } label: {
                                    Label("Mute…", systemImage: "bell.slash")
                                }
                                .tint(DS.Colors.degradedStrong)
                            }
                            .contextMenu {
                                Button(event.read ? "Mark unread" : "Mark read", systemImage: event.read ? "envelope.badge" : "envelope.open") {
                                    Task { await toggleRead(event) }
                                }
                                Button("Mute…", systemImage: "bell.slash") { muteTarget = event }
                                let tags = event.sortedTags
                                if !tags.isEmpty {
                                    Section("Filter by tag") {
                                        ForEach(tags) { t in
                                            Button(tagFilterLabel(t), systemImage: model.tags.contains(t.filter) ? "tag.slash" : "tag") { model.toggleTag(t.filter) }
                                        }
                                    }
                                }
                            }
                            // A tap on the row opens the event; tag filters are actions, not a gesture inside the button.
                            .accessibilityActions {
                                ForEach(event.sortedTags) { t in
                                    Button(tagFilterLabel(t)) { model.toggleTag(t.filter) }
                                }
                            }
                            .transition(.opacity.combined(with: .move(edge: .top)))
                        }
                    } header: {
                        Text(group.label)
                            .font(DS.Text.caption)
                            .foregroundStyle(DS.Colors.textFaint)
                            .textCase(nil)
                    }
                }
                if model.cursor != nil {
                    HStack {
                        Spacer()
                        ProgressView()
                        Spacer()
                    }
                    .listRowBackground(DS.Colors.bg)
                    .listRowSeparator(.hidden)
                    .task {
                        if let c = session.client {
                            let gen = store.generation
                            await model.loadMore(c, isCurrentPairing: { store.generation == gen })
                        }
                    }
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .animation(DS.Motion.settle, value: model.events)
        }
    }

    private var skeleton: some View {
        VStack(spacing: 0) {
            ForEach(0..<6, id: \.self) { i in
                HStack(spacing: 12) {
                    RoundedRectangle(cornerRadius: 4).fill(DS.Colors.borderHairline).frame(width: 60, height: 12)
                    VStack(alignment: .leading, spacing: 6) {
                        RoundedRectangle(cornerRadius: 4).fill(DS.Colors.borderHairline).frame(width: 160 + CGFloat(i % 3) * 30, height: 14)
                        RoundedRectangle(cornerRadius: 4).fill(DS.Colors.borderHairline).frame(width: 220, height: 11)
                    }
                    Spacer()
                }
                .padding(.horizontal, DS.Space.s4)
                .padding(.vertical, 14)
            }
            Spacer()
        }
        .modifier(Shimmer())
    }

    // MARK: Filter bar

    private var projects: [Project] { store.projects.isEmpty ? model.projectsFromEvents : store.projects }

    private var filterBar: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                Button {
                    model.unreadOnly.toggle()
                } label: {
                    FilterChip(title: store.unreadCount > 0 ? "Unread \(store.unreadCount)" : "Unread",
                               systemImage: model.unreadOnly ? "circle.inset.filled" : "circle", active: model.unreadOnly)
                }
                .accessibilityIdentifier("filter.unread")

                projectMenu
                levelMenu
                tagMenu

                ForEach(model.tags, id: \.self) { tag in
                    Button {
                        model.toggleTag(tag)
                    } label: {
                        FilterChip(title: tag, systemImage: "xmark", active: true)
                    }
                    .accessibilityLabel("Remove tag filter \(tag)")
                }

                Button {
                    model.grouped.toggle()
                } label: {
                    FilterChip(title: "Grouped", systemImage: "square.stack.3d.up", active: model.grouped)
                }

                if model.hasFilters {
                    Button("Clear") { withAnimation(DS.Motion.snappy) { model.clearFilters() } }
                        .font(DS.Text.small)
                        .padding(.horizontal, 6)
                }
            }
            .padding(.horizontal, DS.Space.s4)
            .padding(.vertical, 8)
        }
        .background(DS.Colors.bg)
        .buttonStyle(.plain)
        .animation(DS.Motion.snappy, value: model.query)
    }

    private var projectMenu: some View {
        let current = projects.first { $0.id == model.project }
        return Menu {
            Button {
                model.project = nil
            } label: {
                if model.project == nil { Label("All projects", systemImage: "checkmark") } else { Text("All projects") }
            }
            Divider()
            ForEach(projects) { p in
                Button {
                    model.project = p.id
                } label: {
                    let unread = store.unreadByProject[p.id] ?? 0
                    let title = unread > 0 ? "\(p.name)  ·  \(unread)" : p.name
                    if model.project == p.id {
                        Label(title, systemImage: "checkmark")
                    } else if let tint = ProjectTint.color(hex: p.color, icon: p.icon) {
                        let shape = ProjectIcon.parse(p.icon)?.shape ?? .circle
                        Label { Text(title) } icon: { Image(uiImage: shape.image(tint, size: 16)) }
                    } else {
                        Text(p.icon.isEmpty ? title : "\(p.icon) \(title)")
                    }
                }
            }
        } label: {
            FilterChip(title: current?.name ?? "Project", active: current != nil, showsChevron: true,
                       tint: current.flatMap { ProjectTint.color(hex: $0.color, icon: $0.icon) })
        }
    }

    private var levelMenu: some View {
        Menu {
            Button {
                model.level = nil
            } label: {
                if model.level == nil { Label("All levels", systemImage: "checkmark") } else { Text("All levels") }
            }
            Divider()
            ForEach(Level.allCases) { l in
                Button {
                    model.level = l
                } label: {
                    if model.level == l {
                        Label(l.label, systemImage: "checkmark")
                    } else {
                        Label { Text(l.label) } icon: { Image(uiImage: IconShape.circle.image(palette.strong(l), size: 14)) }
                    }
                }
            }
        } label: {
            FilterChip(title: model.level?.label ?? "Level", active: model.level != nil, showsChevron: true,
                       tint: model.level.map { palette.strong($0) })
        }
    }

    private var tagMenu: some View {
        Menu {
            if store.tags.isEmpty {
                Text("No tags in recent events")
            }
            ForEach(store.tags.prefix(40)) { t in
                Toggle(isOn: Binding(
                    get: { model.tags.contains(t.filter) },
                    set: { _ in model.toggleTag(t.filter) }
                )) {
                    Text("\(t.key) = \(t.value)  ·  \(t.count)")
                }
            }
        } label: {
            FilterChip(title: "Tags", systemImage: "tag", active: false, showsChevron: true)
        }
        .menuActionDismissBehavior(.disabled)
    }

    // MARK: Toolbar

    @ToolbarContentBuilder
    private var toolbar: some ToolbarContent {
        ToolbarItemGroup(placement: .topBarTrailing) {
            Button {
                confirmReadAll = true
            } label: {
                Image(systemName: "checkmark.circle")
            }
            .accessibilityLabel("Mark all read")
            .disabled(store.unreadCount == 0 && !model.events.contains { !$0.read })

            Button {
                showDisplay = true
            } label: {
                Image(systemName: "textformat.size")
            }
            .accessibilityLabel("Display and layout")
            .accessibilityIdentifier("inbox.display")
        }
    }

    // MARK: Actions

    private func tagFilterLabel(_ t: TagPair) -> String {
        model.tags.contains(t.filter) ? "Remove filter \(t.filter)" : "Filter by \(t.filter)"
    }

    private func open(_ event: Event) {
        if event.isRepeated {
            path.append(GroupRoute(event: event))
        } else {
            selected = EventRoute(id: event.id, summary: nil)
        }
    }

    private func toggleRead(_ event: Event) async {
        guard let client = session.client else { return }
        let gen = store.generation
        let target = !event.read
        withAnimation(DS.Motion.snappy) { model.setRead(event.id, target) }
        do {
            let r = target ? try await client.markRead(id: event.id) : try await client.markUnread(id: event.id)
            guard gen == store.generation else { return }
            model.replace(r.event)
            store.setUnread(r.unreadCount, ifGeneration: gen)
        } catch {
            guard gen == store.generation else { return }
            withAnimation(DS.Motion.snappy) { model.setRead(event.id, !target) }
            model.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func readAll() async {
        guard let client = session.client else { return }
        let gen = store.generation
        do {
            let r = try await client.readAll(.init(projectID: model.project, level: model.level))
            guard gen == store.generation else { return }
            store.setUnread(r.unreadCount, ifGeneration: gen)
            if model.project == nil && model.level == nil {
                withAnimation(DS.Motion.snappy) { model.markAllReadLocally() }
            }
            await reload()
        } catch {
            guard gen == store.generation else { return }
            model.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func reload() async {
        guard let client = session.client else { return }
        let gen = store.generation
        if let n = await model.refresh(client, isCurrentPairing: { store.generation == gen }) {
            store.setUnread(n, ifGeneration: gen)
        }
        guard gen == store.generation else { return }
        await store.refreshUnread(client, expectedGeneration: gen)
    }
}

// MARK: Row

struct EventRow: View {
    let event: Event
    @Environment(DisplayPreferences.self) private var display
    @Environment(\.levelPalette) private var palette

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            if display.showProjectColorStripe {
                stripe
            }
            switch display.layoutStyle {
            case .compact: compact
            case .comfortable, .cards: comfortable
            }
        }
        .padding(.vertical, display.layoutStyle == .compact ? 9 : 12)
        .padding(.horizontal, display.layoutStyle == .cards ? 12 : 0)
        .background {
            if display.layoutStyle == .cards {
                RoundedRectangle(cornerRadius: DS.Radius.card, style: .continuous).fill(DS.Colors.surface)
                RoundedRectangle(cornerRadius: DS.Radius.card, style: .continuous).stroke(DS.Colors.borderHairline, lineWidth: 1)
            }
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityValue(event.read ? "" : "Unread")
    }

    private var tint: Color? { ProjectTint.color(hex: event.projectColor, icon: event.projectIcon) }

    private var stripe: some View {
        RoundedRectangle(cornerRadius: 1.5, style: .continuous)
            .fill(tint ?? .clear)
            .frame(width: 3)
            .frame(maxHeight: .infinity)
            .padding(.vertical, 2)
    }

    private var timestamp: String {
        display.timestampStyle == .relative ? Formatting.relative(event.createdAt) : Formatting.clock(event.createdAt)
    }

    private var titleFont: Font { event.read ? .figtree(15, .medium) : .figtree(15, .bold) }
    private var titleColor: Color { event.read ? DS.Colors.ink.opacity(0.82) : DS.Colors.ink }

    private var unreadDot: some View {
        Circle()
            .fill(.tint)
            .frame(width: 7, height: 7)
            .opacity(event.read ? 0 : 1)
            .accessibilityHidden(true)
    }

    private var compact: some View {
        HStack(alignment: .center, spacing: 8) {
            unreadDot
            Circle().fill(palette.strong(event.level)).frame(width: 7, height: 7)
            Text(event.title)
                .font(titleFont)
                .foregroundStyle(titleColor)
                .lineLimit(1)
            if let g = event.group, g.count > 1 { CountPill(count: g.count) }
            Spacer(minLength: 6)
            if display.showSource && !event.source.isEmpty {
                Text(event.source).font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted).lineLimit(1)
            }
            Text(timestamp)
                .font(DS.Text.caption)
                .foregroundStyle(DS.Colors.textMuted)
                .monospacedDigit()
            if event.isRepeated { chevron }
        }
    }

    private var comfortable: some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    ProjectIcon(icon: event.projectIcon, size: 12)
                    Text(event.projectName).font(DS.Text.caption).foregroundStyle(DS.Colors.textSecondary).lineLimit(1)
                    Text("·").foregroundStyle(DS.Colors.textFaint).font(DS.Text.caption)
                    LevelBadge(level: event.level)
                    if display.showSource && !event.source.isEmpty {
                        Text("·").foregroundStyle(DS.Colors.textFaint).font(DS.Text.caption)
                        Text(event.source).font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted).lineLimit(1)
                    }
                    if event.silenced || !event.suppressedReason.isEmpty {
                        Image(systemName: "bell.slash.fill")
                            .font(.system(size: 9, weight: .semibold))
                            .foregroundStyle(DS.Colors.textInactive)
                            .accessibilityLabel("Not pushed")
                    }
                }
                HStack(spacing: 7) {
                    unreadDot
                        .frame(width: event.read ? 0 : 7)
                    Text(event.title)
                        .font(titleFont)
                        .foregroundStyle(titleColor)
                        .lineLimit(1)
                    if let g = event.group, g.count > 1 {
                        CountPill(count: g.count)
                    }
                }
                if let g = event.group, g.count > 1 {
                    Text(Formatting.seenRange(g))
                        .font(DS.Text.meta)
                        .foregroundStyle(DS.Colors.textSecondary)
                        .lineLimit(1)
                } else if display.showBodyPreview && !event.body.isEmpty {
                    Text(event.body)
                        .font(DS.Text.meta)
                        .foregroundStyle(DS.Colors.textMuted)
                        .lineLimit(2)
                }
                if display.showTags {
                    let tags = event.sortedTags
                    if !tags.isEmpty {
                        HStack(spacing: 5) {
                            ForEach(tags.prefix(display.maxVisibleTags)) { t in
                                TagPill(key: t.key, value: t.value, compact: true)
                            }
                            if tags.count > display.maxVisibleTags {
                                Text("+\(tags.count - display.maxVisibleTags)")
                                    .font(DS.Text.caption)
                                    .foregroundStyle(DS.Colors.textMuted)
                            }
                        }
                        .padding(.top, 2)
                    }
                }
            }
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 6) {
                Text(timestamp)
                    .font(DS.Text.caption)
                    .foregroundStyle(DS.Colors.textMuted)
                    .monospacedDigit()
                if event.isRepeated { chevron }
            }
        }
    }

    private var chevron: some View {
        Image(systemName: "chevron.right")
            .font(.system(size: 11, weight: .semibold))
            .foregroundStyle(DS.Colors.textFaint)
            .accessibilityHidden(true)
    }
}

/// "×47" pill for grouped rows.
struct CountPill: View {
    let count: Int

    var body: some View {
        Text("×\(count)")
            .font(DS.Text.small)
            .foregroundStyle(DS.Colors.accentHover)
            .padding(.horizontal, 8)
            .padding(.vertical, 1)
            .background(DS.Colors.accentTint, in: Capsule())
            .monospacedDigit()
    }
}

/// Rows tint to bg-hover on press, no scale.
struct RowButtonStyle: ButtonStyle {
    var cards = false

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? DS.Colors.bgHover : .clear, in: RoundedRectangle(cornerRadius: cards ? DS.Radius.card : DS.Radius.control, style: .continuous))
            .animation(DS.Motion.gentle, value: configuration.isPressed)
    }
}

/// Soft shimmer for skeleton rows.
struct Shimmer: ViewModifier {
    @State private var phase: CGFloat = -1

    func body(content: Content) -> some View {
        content
            .overlay {
                LinearGradient(colors: [.clear, DS.Colors.bg.opacity(0.8), .clear], startPoint: .leading, endPoint: .trailing)
                    .offset(x: phase * 400)
                    .blendMode(.plusLighter)
            }
            .mask(content)
            .onAppear {
                withAnimation(.linear(duration: 1.3).repeatForever(autoreverses: false)) { phase = 1.5 }
            }
    }
}
