import SwiftUI

@MainActor
@Observable
final class InboxModel {
    var events: [Event] = []
    var cursor: String?
    var loading = false
    var loadingMore = false
    var error: String?
    /// Level filter. Several levels on a v2.1 server; at most one on a v2.0 server.
    var levels: Set<Level> = []
    var project: String?
    /// Tag filters, each "key=value" or "key".
    var tags: [String] = []
    var unreadOnly = false
    /// Bound to the search bar; sent as `q` after a short debounce.
    var searchText = ""
    /// Collapse repeats (same group key, or fingerprint on a v2.0 server) into one row. Remembered across launches.
    var grouped: Bool {
        didSet { UserDefaults.standard.set(grouped, forKey: "boop.inbox.grouped") }
    }
    private(set) var loadedOnce = false

    init() {
        grouped = UserDefaults.standard.object(forKey: "boop.inbox.grouped") as? Bool ?? true
    }

    /// The server query for the current filters (also the reload trigger).
    var query: APIClient.EventQuery {
        APIClient.EventQuery(project: project, levels: levels, tags: tags, unread: unreadOnly ? true : nil,
                             query: searchText.trimmingCharacters(in: .whitespacesAndNewlines), grouped: grouped)
    }

    var hasFilters: Bool {
        !levels.isEmpty || project != nil || !tags.isEmpty || unreadOnly || !searchText.trimmingCharacters(in: .whitespaces).isEmpty
    }

    func clearFilters() {
        levels = []
        project = nil
        tags = []
        unreadOnly = false
        searchText = ""
    }

    func toggleTag(_ tag: String) {
        if let i = tags.firstIndex(of: tag) { tags.remove(at: i) } else { tags.append(tag) }
    }

    /// Adds or removes a level. With `multiSelect` off (a v2.0 server) a tap
    /// replaces the selection, because that server takes only one level.
    func toggleLevel(_ level: Level, multiSelect: Bool) {
        if levels.contains(level) {
            levels.remove(level)
        } else if multiSelect {
            levels.insert(level)
        } else {
            levels = [level]
        }
    }

    /// Projects seen in the loaded events (fallback when the server has no projects endpoint).
    var projectsFromEvents: [Project] {
        var seen = Set<String>()
        return events.compactMap { e in
            guard seen.insert(e.projectID).inserted else { return nil }
            return Project(id: e.projectID, name: e.projectName, slug: e.projectSlug, icon: e.projectIcon, color: e.projectColor,
                           logoVersion: e.projectLogoVersion)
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

    /// Swaps in a fresher copy of an event (read state, unsilence), keeping its
    /// group info. A changed read state moves the group's unread count with it.
    func replace(_ e: Event) {
        guard let i = events.firstIndex(where: { $0.id == e.id }) else { return }
        var fresh = e
        if fresh.group == nil {
            fresh.group = events[i].group
            if fresh.read != events[i].read { Self.shiftUnread(&fresh.group, by: fresh.read ? -1 : 1) }
        }
        events[i] = fresh
    }

    func setRead(_ id: String, _ read: Bool) {
        guard let i = events.firstIndex(where: { $0.id == id }), events[i].read != read else { return }
        events[i].read = read
        events[i].readAt = read ? .now : nil
        Self.shiftUnread(&events[i].group, by: read ? -1 : 1)
    }

    /// Puts the server's fresh grouped row (from the group view) in place of the
    /// row of the same group, so its unread state needs no local arithmetic.
    func replaceGroupRow(_ head: Event) {
        guard head.group != nil, let i = events.firstIndex(where: {
            $0.group != nil && $0.projectID == head.projectID && $0.drillDown == head.drillDown
        }) else { return }
        events[i] = head
    }

    /// Marks a whole grouped row read. Returns the row as it was, for `restore` on failure.
    @discardableResult
    func setGroupRead(_ id: String) -> Event? {
        guard let i = events.firstIndex(where: { $0.id == id }) else { return nil }
        let before = events[i]
        events[i].read = true
        events[i].readAt = .now
        if events[i].group?.unread != nil { events[i].group?.unread = 0 }
        return before
    }

    /// Puts back a row saved by `setGroupRead` (the request failed).
    func restore(_ e: Event) {
        guard let i = events.firstIndex(where: { $0.id == e.id }) else { return }
        events[i] = e
    }

    func markAllReadLocally() {
        for i in events.indices {
            events[i].read = true
            if events[i].group?.unread != nil { events[i].group?.unread = 0 }
        }
    }

    /// Moves a v2.1 group's unread count; a v2.0 group (no count) stays nil.
    private static func shiftUnread(_ group: inout GroupInfo?, by delta: Int) {
        guard var g = group, let unread = g.unread else { return }
        g.unread = min(max(unread + delta, 0), g.count)
        group = g
    }
}


struct InboxView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @Environment(DisplayPreferences.self) private var display
    @Environment(\.levelPalette) private var palette
    @Binding var selected: EventRoute?
    /// Counts detail-sheet closes; the group view reloads from the server on each one.
    @State private var detailCloses = 0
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
                // Title and toolbar share one row (the design); a plain large title
                // starts collapsed under an always-visible search field on iOS 26.
                .toolbarTitleDisplayMode(.inlineLarge)
                // Always visible at rest: in 2.0 the field hid in a pull-down drawer.
                .searchable(text: $model.searchText, placement: .navigationBarDrawer(displayMode: .always), prompt: "Search")
                .toolbar { toolbar }
                .sheet(item: $selected, onDismiss: { detailCloses += 1 }) { route in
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
                    // Debounce typing in the search field; filter taps land almost immediately.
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
                .onChange(of: store.supportsV21) { _, v21 in
                    // A v2.0 server takes one level only.
                    if !v21, model.levels.count > 1 { model.levels = [] }
                }
                .navigationDestination(for: GroupRoute.self) { route in
                    GroupView(route: route, selected: $selected, reloadToken: detailCloses,
                              onHead: { model.replaceGroupRow($0) })
                }
        }
    }

    private var readAllTitle: String {
        if model.project != nil || !model.levels.isEmpty { return "Mark every matching event read?" }
        return "Mark every event read?"
    }

    // MARK: List

    private var list: some View {
        List {
            VStack(alignment: .leading, spacing: 0) {
                projectRow
                levelRow
            }
            .listRowInsets(EdgeInsets())
            .listRowSeparator(.hidden)
            .listRowBackground(DS.Colors.bg)

            if model.loading && model.events.isEmpty {
                skeleton
            } else if let error = model.error, model.events.isEmpty {
                stateRow(EmptyState(title: "Can't reach your server", message: error, systemImage: "wifi.exclamationmark",
                                    actionTitle: "Try again", action: { Task { await reload() } }))
            } else if model.events.isEmpty && model.loadedOnce {
                if model.hasFilters {
                    stateRow(EmptyState(title: "Nothing matches", message: "Try another search, or clear the filters.",
                                        systemImage: "magnifyingglass", actionTitle: "Clear filters",
                                        action: { withAnimation(DS.Motion.snappy) { model.clearFilters() } }))
                } else {
                    stateRow(EmptyState(title: "No events yet", message: "Events your projects send to this server show up here.",
                                        systemImage: "tray"))
                }
            } else {
                rows
            }
        }
        .listStyle(.plain)
        .listSectionSpacing(0)
        .scrollContentBackground(.hidden)
        .environment(\.defaultMinListRowHeight, 44)
    }

    private func stateRow(_ state: EmptyState) -> some View {
        state
            .listRowBackground(DS.Colors.bg)
            .listRowSeparator(.hidden)
    }

    @ViewBuilder
    private var rows: some View {
        ForEach(model.groups) { group in
            Section {
                ForEach(group.events) { event in
                    row(event)
                }
            } header: {
                Text(group.label)
                    .font(DS.Text.small)
                    .foregroundStyle(DS.Colors.textMuted)
                    .textCase(nil)
                    .accessibilityAddTraits(.isHeader)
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

    private func row(_ event: Event) -> some View {
        Button {
            open(event)
        } label: {
            EventRow(event: event)
        }
        .buttonStyle(RowButtonStyle())
        .listRowInsets(EdgeInsets(top: 0, leading: DS.Space.s4, bottom: 0, trailing: DS.Space.s4))
        .listRowSeparatorTint(DS.Colors.borderHairline)
        // Critical rows carry a red wash; no other level tints the row.
        .listRowBackground(event.level == .critical ? palette.glyph(.critical).opacity(0.10) : DS.Colors.bg)
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            Button {
                Task { await toggleRead(event) }
            } label: {
                Label(event.isUnread ? "Read" : "Unread", systemImage: event.isUnread ? "envelope.open" : "envelope.badge")
            }
            .tint(display.accentColor)
        }
        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
            Button {
                muteTarget = event
            } label: {
                Label("Mute…", systemImage: "bell.slash")
            }
            .tint(DS.Colors.levelWarningStrong)
        }
        .contextMenu {
            Button(readLabel(event), systemImage: event.isUnread ? "envelope.open" : "envelope.badge") {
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
            Button(readLabel(event)) { Task { await toggleRead(event) } }
            ForEach(event.sortedTags) { t in
                Button(tagFilterLabel(t)) { model.toggleTag(t.filter) }
            }
        }
    }

    private func readLabel(_ event: Event) -> String {
        if event.isUnread { return event.isRepeated && store.supportsV21 && !event.groupKey.isEmpty && !event.projectID.isEmpty ? "Mark group read" : "Mark read" }
        return "Mark unread"
    }

    private var skeleton: some View {
        ForEach(0..<7, id: \.self) { i in
            HStack(alignment: .top, spacing: 12) {
                Circle().fill(DS.Colors.borderHairline).frame(width: 22, height: 22)
                VStack(alignment: .leading, spacing: 8) {
                    RoundedRectangle(cornerRadius: 4).fill(DS.Colors.borderHairline).frame(width: 150 + CGFloat(i % 3) * 36, height: 14)
                    RoundedRectangle(cornerRadius: 4).fill(DS.Colors.borderHairline).frame(width: 220 - CGFloat(i % 2) * 40, height: 10)
                    RoundedRectangle(cornerRadius: 4).fill(DS.Colors.borderHairline).frame(width: 84, height: 10)
                }
                Spacer()
                RoundedRectangle(cornerRadius: 4).fill(DS.Colors.borderHairline).frame(width: 32, height: 10)
            }
            .padding(.vertical, 14)
            .listRowInsets(EdgeInsets(top: 0, leading: DS.Space.s4, bottom: 0, trailing: DS.Space.s4))
            .listRowBackground(DS.Colors.bg)
            .listRowSeparatorTint(DS.Colors.borderHairline)
            .modifier(Shimmer())
            .accessibilityHidden(true)
        }
    }

    // MARK: Filter rows

    private var projects: [Project] { store.projects.isEmpty ? model.projectsFromEvents : store.projects }

    /// "All", then one pill per project with its logo and unread count.
    private var projectRow: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: DS.Space.s2) {
                Button {
                    withAnimation(DS.Motion.snappy) { model.project = nil }
                } label: {
                    ProjectPill(title: "All", count: store.unreadCount, active: model.project == nil) { EmptyView() }
                }
                .accessibilityLabel(store.unreadCount > 0 ? "All projects, \(store.unreadCount) unread" : "All projects")
                .accessibilityAddTraits(model.project == nil ? .isSelected : [])
                .accessibilityIdentifier("filter.project.all")
                ForEach(projects) { p in
                    let unread = store.unreadByProject[p.id] ?? 0
                    Button {
                        withAnimation(DS.Motion.snappy) { model.project = model.project == p.id ? nil : p.id }
                    } label: {
                        ProjectPill(title: p.name, count: unread, active: model.project == p.id) {
                            ProjectLogo(project: p, size: 20)
                        }
                    }
                    .accessibilityLabel(unread > 0 ? "\(p.name), \(unread) unread" : p.name)
                    .accessibilityAddTraits(model.project == p.id ? .isSelected : [])
                }
            }
            .padding(.horizontal, DS.Space.s4)
            .padding(.top, DS.Space.s1)
        }
        .buttonStyle(ChipButtonStyle())
    }

    /// "Unread", the five level chips (glyph + unread count) and active tag filters.
    private var levelRow: some View {
        let v21 = store.supportsV21
        return ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: DS.Space.s2) {
                Button {
                    withAnimation(DS.Motion.snappy) { model.unreadOnly.toggle() }
                } label: {
                    Chip(active: model.unreadOnly) {
                        Text("Unread").font(DS.Text.ui)
                    }
                }
                .accessibilityAddTraits(model.unreadOnly ? .isSelected : [])
                .accessibilityIdentifier("filter.unread")

                ForEach(Level.bySeverity) { level in
                    let count = store.unreadByLevel[level] ?? 0
                    let active = model.levels.contains(level)
                    Button {
                        withAnimation(DS.Motion.snappy) { model.toggleLevel(level, multiSelect: v21) }
                    } label: {
                        Chip(active: active, dimmed: v21 && count == 0 && !active) {
                            HStack(spacing: 5) {
                                LevelGlyph(level: level, size: 16)
                                if v21 {
                                    Text("\(count)").font(DS.Text.ui).monospacedDigit()
                                }
                            }
                        }
                    }
                    .accessibilityLabel(v21 ? "\(level.label), \(count) unread" : level.label)
                    .accessibilityHint(active ? "Removes the filter" : "Shows only \(level.label.lowercased()) events")
                    .accessibilityAddTraits(active ? .isSelected : [])
                    .accessibilityIdentifier("filter.level.\(level.rawValue)")
                }

                ForEach(model.tags, id: \.self) { tag in
                    Button {
                        withAnimation(DS.Motion.snappy) { model.toggleTag(tag) }
                    } label: {
                        Chip(active: true) {
                            HStack(spacing: 5) {
                                Text(tag).font(DS.Text.ui).lineLimit(1)
                                Image(systemName: "xmark").font(.system(size: 10, weight: .bold))
                            }
                        }
                    }
                    .accessibilityLabel("Remove tag filter \(tag)")
                }
            }
            .padding(.horizontal, DS.Space.s4)
        }
        .buttonStyle(ChipButtonStyle())
    }

    // MARK: Toolbar

    @ToolbarContentBuilder
    private var toolbar: some ToolbarContent {
        ToolbarItem(placement: .topBarTrailing) {
            Button {
                confirmReadAll = true
            } label: {
                Image(systemName: "checkmark.circle")
            }
            .accessibilityLabel("Mark all read")
            .disabled(store.unreadCount == 0 && !model.events.contains { $0.isUnread })
        }
        ToolbarItem(placement: .topBarTrailing) {
            Menu {
                Toggle(isOn: $model.grouped) {
                    Label("Grouped", systemImage: "square.stack.3d.up")
                }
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
                    Label("Tags", systemImage: "tag")
                }
                .menuActionDismissBehavior(.disabled)
                if model.hasFilters {
                    Button("Clear filters", systemImage: "xmark.circle") {
                        withAnimation(DS.Motion.snappy) { model.clearFilters() }
                    }
                }
                Divider()
                Button("Display and layout", systemImage: "textformat.size") { showDisplay = true }
                    .accessibilityIdentifier("inbox.display")
            } label: {
                Image(systemName: "line.3.horizontal.decrease")
            }
            .accessibilityLabel("View options")
            .accessibilityIdentifier("inbox.view")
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
        // An unread grouped row on a v2.1 server: mark every occurrence read.
        if event.isRepeated, event.isUnread, event.group?.unread != nil, !event.groupKey.isEmpty, !event.projectID.isEmpty {
            await readGroup(event, client: client, generation: gen)
            return
        }
        let target = event.isUnread
        withAnimation(DS.Motion.snappy) { model.setRead(event.id, target) }
        do {
            let r = target ? try await client.markRead(id: event.id) : try await client.markUnread(id: event.id)
            guard gen == store.generation else { return }
            model.replace(r.event)
            store.setUnread(r.unreadCount, ifGeneration: gen)
            await store.refreshUnread(client, expectedGeneration: gen)
        } catch {
            guard gen == store.generation else { return }
            withAnimation(DS.Motion.snappy) { model.setRead(event.id, !target) }
            model.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func readGroup(_ event: Event, client: APIClient, generation gen: Int) async {
        guard let before = withAnimation(DS.Motion.snappy, { model.setGroupRead(event.id) }) else { return }
        do {
            let r = try await client.readAll(.init(projectID: event.projectID, groupKey: event.groupKey))
            guard gen == store.generation else { return }
            store.setUnread(r.unreadCount, ifGeneration: gen)
            await store.refreshUnread(client, expectedGeneration: gen)
        } catch {
            guard gen == store.generation else { return }
            withAnimation(DS.Motion.snappy) { model.restore(before) }
            model.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func readAll() async {
        guard let client = session.client else { return }
        let gen = store.generation
        do {
            let r = try await client.readAll(.init(projectID: model.project, levels: model.levels))
            guard gen == store.generation else { return }
            store.setUnread(r.unreadCount, ifGeneration: gen)
            if model.project == nil && model.levels.isEmpty {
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

/// One inbox row: the level glyph first, then the title, a body line, the
/// project line and tags; time and the unread dot on the right.
struct EventRow: View {
    let event: Event
    @Environment(DisplayPreferences.self) private var display
    @Environment(\.levelPalette) private var palette

    var body: some View {
        Group {
            switch display.layoutStyle {
            case .compact: compact
            case .comfortable: comfortable
            }
        }
        .frame(minHeight: 44)
        .contentShape(Rectangle())
        // Combined, so VoiceOver reads the level (the glyph's label) first, then
        // the title, body and project; the unread state is the value.
        .accessibilityElement(children: .combine)
        .accessibilityValue(unread ? "Unread" : "")
    }

    private var title: String { event.displayTitle }
    private var unread: Bool { event.isUnread }

    private var timestamp: String {
        display.timestampStyle == .relative ? Formatting.relative(event.createdAt) : Formatting.clock(event.createdAt)
    }

    private var titleFont: Font { unread ? .figtree(15, .bold) : .figtree(15, .medium) }
    private var titleColor: Color { unread ? DS.Colors.ink : DS.Colors.textSecondary }

    private var unreadDot: some View {
        Circle()
            .fill(.tint)
            .frame(width: 8, height: 8)
            .opacity(unread ? 1 : 0)
    }

    private var time: some View {
        Text(timestamp)
            .font(DS.Text.small)
            .foregroundStyle(DS.Colors.textMuted)
            .monospacedDigit()
            .lineLimit(1)
    }

    private var compact: some View {
        HStack(alignment: .center, spacing: 10) {
            LevelGlyph(level: event.level, size: 18)
            Text(title)
                .font(titleFont)
                .foregroundStyle(titleColor)
                .lineLimit(1)
            if let g = event.group, g.count > 1 { CountPill(count: g.count) }
            Spacer(minLength: 6)
            ProjectLogo(event: event, size: 16)
            time
            unreadDot
        }
        .padding(.vertical, 10)
    }

    private var comfortable: some View {
        HStack(alignment: .top, spacing: 12) {
            LevelGlyph(level: event.level, size: 20)
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 0) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(title)
                        .font(titleFont)
                        .foregroundStyle(titleColor)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                    if let g = event.group, g.count > 1 { CountPill(count: g.count) }
                }
                if display.showBodyPreview && !event.body.isEmpty {
                    Text(event.body)
                        .font(DS.Text.meta)
                        .foregroundStyle(unread ? DS.Colors.textSecondary : DS.Colors.textMuted)
                        .lineLimit(1)
                        .padding(.top, 2)
                }
                meta.padding(.top, 6)
                if display.showTags {
                    let tags = event.rowTags
                    if !tags.isEmpty {
                        HStack(spacing: 4) {
                            ForEach(tags.prefix(display.maxVisibleTags)) { t in
                                TagPill(key: t.key, value: t.value, compact: true)
                            }
                            if tags.count > display.maxVisibleTags {
                                Text("+\(tags.count - display.maxVisibleTags)")
                                    .font(DS.Text.caption)
                                    .foregroundStyle(DS.Colors.textMuted)
                            }
                        }
                        .padding(.top, 6)
                    }
                }
            }
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 8) {
                time
                unreadDot
            }
            .padding(.top, 2)
        }
        .padding(.vertical, 12)
    }

    /// Project logo and name, the source when it adds something, the sign-up surface and "not pushed".
    private var meta: some View {
        HStack(spacing: 6) {
            ProjectLogo(event: event, size: 16)
            Text(event.projectName).lineLimit(1)
            if let source = event.metaSource {
                Text("·").foregroundStyle(DS.Colors.textFaint).accessibilityHidden(true)
                Text(source).lineLimit(1)
            }
            if let surface = event.surface {
                Text("·").foregroundStyle(DS.Colors.textFaint).accessibilityHidden(true)
                SurfaceBadge(surface: surface)
            }
            if event.suppressionText != nil {
                Image(systemName: "bell.slash")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(DS.Colors.textMuted)
            }
        }
        .font(DS.Text.small)
        .foregroundStyle(DS.Colors.textMuted)
    }
}

/// "iOS app" with its symbol: where a sign-up came from.
struct SurfaceBadge: View {
    let surface: SurfaceLabel

    var body: some View {
        HStack(spacing: 4) {
            Image(systemName: surface.symbol).font(.system(size: 11, weight: .semibold))
            Text(surface.label).lineLimit(1)
        }
        .foregroundStyle(DS.Colors.textSecondary)
        .accessibilityElement(children: .combine)
    }
}

/// "×47" pill for grouped rows.
struct CountPill: View {
    let count: Int

    var body: some View {
        Text("×\(count)")
            .font(DS.Text.small)
            .foregroundStyle(.tint)
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .background(DS.Colors.accentTint, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
            .monospacedDigit()
            .fixedSize()
    }
}

/// Rows tint to bg-hover on press, no scale.
struct RowButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .background(configuration.isPressed ? DS.Colors.bgHover : .clear)
            .animation(DS.Motion.gentle, value: configuration.isPressed)
    }
}

/// Filter chips: a tiny press scale; the hit area is 44 pt tall even though the chip is 32.
struct ChipButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .padding(.vertical, 6)
            .contentShape(Rectangle())
            .scaleEffect(configuration.isPressed ? 0.96 : 1)
            .animation(DS.Motion.gentle, value: configuration.isPressed)
    }
}

/// A 32 pt filter chip on the control radius: surface when off, accent tint when on.
struct Chip<Content: View>: View {
    var active = false
    var dimmed = false
    @ViewBuilder var content: Content

    var body: some View {
        content
            .foregroundStyle(active ? DS.Colors.ink : DS.Colors.textSecondary)
            .padding(.horizontal, 10)
            .frame(minHeight: 32)
            .background(active ? DS.Colors.accentTint : DS.Colors.surface, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous)
                .stroke(active ? DS.Colors.accentLine.opacity(0.6) : DS.Colors.borderHairline, lineWidth: 1))
            .opacity(dimmed ? 0.45 : 1)
    }
}

/// Project filter pill: logo, name and unread count.
struct ProjectPill<Logo: View>: View {
    let title: String
    var count = 0
    var active = false
    @ViewBuilder var logo: Logo

    var body: some View {
        HStack(spacing: 6) {
            logo
            Text(title).font(DS.Text.ui).foregroundStyle(active ? DS.Colors.ink : DS.Colors.textSecondary).lineLimit(1)
            if count > 0 {
                Text("\(count)").font(DS.Text.ui).foregroundStyle(active ? AnyShapeStyle(.tint) : AnyShapeStyle(DS.Colors.textMuted)).monospacedDigit()
            }
        }
        .padding(.leading, Logo.self == EmptyView.self ? 12 : 6)
        .padding(.trailing, 12)
        .frame(minHeight: 32)
        .background(active ? DS.Colors.accentTint : DS.Colors.surface, in: Capsule())
        .overlay(Capsule().stroke(active ? DS.Colors.accentLine.opacity(0.6) : DS.Colors.borderHairline, lineWidth: 1))
    }
}

/// Soft shimmer for skeleton rows (the list is loading).
struct Shimmer: ViewModifier {
    @State private var phase: CGFloat = -1
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content
            .overlay {
                if !reduceMotion {
                    LinearGradient(colors: [.clear, DS.Colors.bg.opacity(0.7), .clear], startPoint: .leading, endPoint: .trailing)
                        .offset(x: phase * 400)
                }
            }
            .onAppear {
                guard !reduceMotion else { return }
                withAnimation(.linear(duration: 1.4).repeatForever(autoreverses: false)) { phase = 1.5 }
            }
    }
}
