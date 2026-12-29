import SwiftUI

/// Navigation target for the occurrences of one grouped row: its `group_key`
/// within the project (v2.1), or its fingerprint (v2.0 server).
struct GroupRoute: Hashable {
    let projectID: String
    let projectName: String
    let projectIcon: String
    let projectColor: String
    let projectLogoVersion: String
    let drillDown: GroupDrillDown
    let fingerprint: String
    let level: Level
    /// The cleaned title of the grouped row.
    let title: String

    init(event: Event) {
        projectID = event.projectID
        projectName = event.projectName
        projectIcon = event.projectIcon
        projectColor = event.projectColor
        projectLogoVersion = event.projectLogoVersion
        drillDown = event.drillDown
        fingerprint = event.fingerprint
        level = event.level
        title = event.displayTitle
    }

    /// The listing filter for this group's occurrences.
    func query(grouped: Bool = false, before: String? = nil, limit: Int = 50) -> APIClient.EventQuery {
        var q = APIClient.EventQuery(project: projectID, grouped: grouped, before: before, limit: limit)
        switch drillDown {
        case .groupKey(let key): q.groupKey = key
        case .fingerprint(let fp): q.fingerprint = fp
        }
        return q
    }
}

@MainActor
@Observable
final class GroupModel {
    var head: Event?
    var events: [Event] = []
    var cursor: String?
    var loading = false
    var loadingMore = false
    var error: String?

    func refresh(_ client: APIClient, route: GroupRoute, isCurrentPairing: () -> Bool = { true }) async {
        guard isCurrentPairing() else { return }
        loading = true
        error = nil
        defer { if isCurrentPairing() { loading = false } }
        do {
            async let headPage = client.events(route.query(grouped: true, limit: 1))
            async let page = client.events(route.query())
            let h = try await headPage.events.first
            let p = try await page
            guard isCurrentPairing(), !Task.isCancelled else { return }
            head = h
            withAnimation(DS.Motion.settle) {
                events = p.events
                cursor = p.nextCursor
            }
        } catch {
            guard isCurrentPairing(), !Task.isCancelled else { return }
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    func loadMore(_ client: APIClient, route: GroupRoute, isCurrentPairing: () -> Bool = { true }) async {
        guard isCurrentPairing(), let cursor, !loadingMore else { return }
        loadingMore = true
        defer { if isCurrentPairing() { loadingMore = false } }
        do {
            let page = try await client.events(route.query(before: cursor))
            guard isCurrentPairing(), !Task.isCancelled else { return }
            let known = Set(events.map(\.id))
            withAnimation(DS.Motion.settle) {
                events += page.events.filter { !known.contains($0.id) }
                self.cursor = page.nextCursor
            }
        } catch {
            guard isCurrentPairing(), !Task.isCancelled else { return }
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}

/// Every occurrence of a grouped row, newest first. Pushed from a grouped inbox row.
struct GroupView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @Environment(\.levelPalette) private var palette
    let route: GroupRoute
    @Binding var selected: EventRoute?
    /// Changes when the detail sheet closes: reload the occurrences and counts.
    var reloadToken = 0
    /// Receives the fresh grouped row after each reload, for the inbox list.
    var onHead: (Event) -> Void = { _ in }
    @State private var model = GroupModel()

    var body: some View {
        List {
            Section {
                header
                    .listRowInsets(EdgeInsets(top: DS.Space.s2, leading: DS.Space.s4, bottom: DS.Space.s4, trailing: DS.Space.s4))
                    .listRowSeparator(.hidden)
                    .listRowBackground(DS.Colors.bg)
            }
            Section {
                if let error = model.error, model.events.isEmpty {
                    EmptyState(title: "Can't load the occurrences", message: error, systemImage: "wifi.exclamationmark",
                               actionTitle: "Try again", action: { Task { await reload() } })
                        .listRowBackground(DS.Colors.bg)
                        .listRowSeparator(.hidden)
                } else if model.events.isEmpty && !model.loading {
                    EmptyState(title: "No occurrences", message: "Nothing in this group any more.", systemImage: "square.stack.3d.up.slash")
                        .listRowBackground(DS.Colors.bg)
                        .listRowSeparator(.hidden)
                }
                ForEach(model.events) { event in
                    Button {
                        selected = EventRoute(id: event.id, summary: nil)
                    } label: {
                        OccurrenceRow(event: event, groupTitle: route.title)
                    }
                    .buttonStyle(RowButtonStyle())
                    .listRowInsets(EdgeInsets(top: 0, leading: DS.Space.s4, bottom: 0, trailing: DS.Space.s4))
                    .listRowSeparatorTint(DS.Colors.borderHairline)
                    .listRowBackground(event.level == .critical ? palette.glyph(.critical).opacity(0.10) : DS.Colors.bg)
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
                            await model.loadMore(c, route: route, isCurrentPairing: { store.generation == gen })
                        }
                    }
                }
            } header: {
                Text("Occurrences")
                    .font(DS.Text.small)
                    .foregroundStyle(DS.Colors.textMuted)
                    .textCase(nil)
                    .accessibilityAddTraits(.isHeader)
            }
        }
        .listStyle(.plain)
        .listSectionSpacing(0)
        .scrollContentBackground(.hidden)
        .background(DS.Colors.bg)
        .navigationTitle(route.projectName)
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { await reload() }
        .task { await reload() }
        .onChange(of: reloadToken) { Task { await reload() } }
    }

    private var level: Level { model.head?.level ?? route.level }

    /// The id that the group's occurrences share: the group key, else the fingerprint.
    private var groupID: String {
        switch route.drillDown {
        case .groupKey(let key): key
        case .fingerprint(let fp): fp
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            HStack(spacing: 8) {
                LevelBadge(level: level, size: 16)
                Spacer()
                HStack(spacing: 6) {
                    ProjectLogo(projectID: route.projectID, version: route.projectLogoVersion, icon: route.projectIcon, color: route.projectColor, size: 16)
                    Text(route.projectName).font(DS.Text.small).foregroundStyle(DS.Colors.textMuted)
                }
                .accessibilityElement(children: .combine)
            }
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(route.title)
                    .font(DS.Text.metric)
                    .foregroundStyle(DS.Colors.ink)
                    .fixedSize(horizontal: false, vertical: true)
                if let g = model.head?.group, g.count > 1 { CountPill(count: g.count) }
            }
            if let g = model.head?.group {
                Grid(alignment: .leading, horizontalSpacing: DS.Space.s4, verticalSpacing: 4) {
                    GridRow {
                        Text("First seen").foregroundStyle(DS.Colors.textMuted)
                        Text(Formatting.full(g.firstSeen)).foregroundStyle(DS.Colors.ink).monospacedDigit()
                    }
                    GridRow {
                        Text("Last seen").foregroundStyle(DS.Colors.textMuted)
                        Text(Formatting.full(g.lastSeen)).foregroundStyle(DS.Colors.ink).monospacedDigit()
                    }
                    if let unread = g.unread, unread > 0 {
                        GridRow {
                            Text("Unread").foregroundStyle(DS.Colors.textMuted)
                            Text("\(unread) of \(g.count)").foregroundStyle(DS.Colors.ink).monospacedDigit()
                        }
                    }
                }
                .font(DS.Text.meta)
            }
            if !groupID.isEmpty {
                Text(groupID)
                    .font(DS.Text.code)
                    .foregroundStyle(DS.Colors.textMuted)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .textSelection(.enabled)
            }
        }
        .padding(DS.Space.s4)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(level == .critical ? palette.glyph(.critical).opacity(0.10) : DS.Colors.surface,
                    in: RoundedRectangle(cornerRadius: DS.Radius.card, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: DS.Radius.card, style: .continuous).stroke(DS.Colors.borderHairline, lineWidth: 1))
    }

    private func reload() async {
        guard let client = session.client else { return }
        let gen = store.generation
        await model.refresh(client, route: route, isCurrentPairing: { store.generation == gen })
        guard gen == store.generation else { return }
        if let head = model.head { onHead(head) }
        await store.refreshUnread(client, expectedGeneration: gen)
    }
}

/// One occurrence: its time, title, body and tags, so each sign-up's surface is visible.
struct OccurrenceRow: View {
    let event: Event
    var groupTitle = ""

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            LevelGlyph(level: event.level, size: 18)
                .padding(.top, 1)
            VStack(alignment: .leading, spacing: 2) {
                Text(event.displayTitle)
                    .font(event.isUnread ? .figtree(15, .bold) : .figtree(15, .medium))
                    .foregroundStyle(event.isUnread ? DS.Colors.ink : DS.Colors.textSecondary)
                    .lineLimit(2)
                if !event.body.isEmpty {
                    Text(event.body).font(DS.Text.meta).foregroundStyle(DS.Colors.textSecondary).lineLimit(2)
                }
                let tags = event.rowTags
                if event.surface != nil || !tags.isEmpty {
                    FlowLayout(spacing: 4) {
                        if let s = event.surface {
                            SurfaceBadge(surface: s)
                                .font(DS.Text.caption)
                                .padding(.horizontal, 7)
                                .padding(.vertical, 2)
                                .background(DS.Colors.accentTint, in: Capsule())
                        }
                        ForEach(tags.prefix(6)) { t in TagPill(key: t.key, value: t.value, compact: true) }
                    }
                    .padding(.top, 4)
                }
                if event.suppressionText != nil {
                    Label("Not pushed", systemImage: "bell.slash")
                        .font(DS.Text.caption)
                        .foregroundStyle(DS.Colors.textMuted)
                        .padding(.top, 2)
                }
            }
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 2) {
                Text(Formatting.clock(event.createdAt)).font(DS.Text.small).foregroundStyle(DS.Colors.ink).monospacedDigit()
                Text(Formatting.relative(event.createdAt)).font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted).monospacedDigit()
            }
        }
        .padding(.vertical, 12)
        .frame(minHeight: 44)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityValue(event.isUnread ? "Unread" : "")
    }
}
