import SwiftUI

/// Presented as a 3/4-height sheet from the inbox (and from a notification tap).
struct EventDetailView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.levelPalette) private var palette
    let route: EventRoute
    /// Called with a fresher copy after read state or mute changes.
    var onChange: ((Event) -> Void)?
    /// Filters the inbox by a "key=value" tag; nil hides the option.
    var onFilterTag: ((String) -> Void)?

    @State private var event: Event?
    @State private var error: String?
    @State private var showRaw = false
    @State private var muteTarget: MuteRequest?
    @State private var tagChoice: TagPair?
    @State private var unsilencing = false
    @State private var actionError: String?

    var body: some View {
        NavigationStack {
            content
                .navigationTitle(event?.projectName ?? "Event")
                .navigationBarTitleDisplayMode(.inline)
                .sheet(item: $muteTarget) { req in
                    QuickMuteSheet(event: req.event, initialTarget: req.target)
                }
                .confirmationDialog(tagChoice.map { "\($0.key) = \($0.value)" } ?? "", isPresented: Binding(
                    get: { tagChoice != nil }, set: { if !$0 { tagChoice = nil } }
                ), titleVisibility: .visible, presenting: tagChoice) { tag in
                    if let onFilterTag {
                        Button("Show events with this tag") { onFilterTag(tag.filter) }
                    }
                    if let event {
                        Button("Mute this tag…") { muteTarget = MuteRequest(event: event, target: .tag(tag.key, tag.value)) }
                    }
                    Button("Copy") { copy(tag.filter) }
                    Button("Cancel", role: .cancel) {}
                }
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("Close", systemImage: "xmark") { dismiss() }
                    }
                    if let event {
                        ToolbarItem(placement: .topBarTrailing) {
                            Menu {
                                Button("Mute…", systemImage: "bell.slash") { muteTarget = MuteRequest(event: event) }
                                Button(event.read ? "Mark unread" : "Mark read", systemImage: event.read ? "envelope.badge" : "envelope.open") {
                                    Task { await setRead(!event.read) }
                                }
                            } label: {
                                Image(systemName: "ellipsis.circle")
                            }
                            .accessibilityIdentifier("event.more")
                        }
                        ToolbarItem(placement: .topBarTrailing) {
                            Menu {
                                Button("Copy", systemImage: "doc.on.doc") { copy(event.plainText) }
                                Button("Copy as Markdown", systemImage: "text.document") { copy(event.agentMarkdown) }
                                ShareLink(item: event.agentMarkdown, subject: Text(event.title)) {
                                    Label("Share", systemImage: "square.and.arrow.up")
                                }
                            } label: {
                                Image(systemName: "square.and.arrow.up")
                            }
                            .accessibilityIdentifier("event.share")
                        }
                    }
                }
        }
    }

    private var content: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: DS.Space.s4) {
                if let event {
                    if copied {
                        Notice(tone: .good, text: "Copied.").transition(.opacity.combined(with: .move(edge: .top)))
                    }
                    if let actionError {
                        Notice(tone: .bad, text: actionError)
                    }
                    summary(event)
                    if let reason = event.suppressionText {
                        suppression(event, reason)
                    }
                    tags(event)
                    actions(event)
                    sections(event)
                    raw(event)
                } else if let error {
                    offline(error)
                } else {
                    loading
                }
            }
            .padding(DS.Space.s4)
        }
        .background(DS.Colors.bg)
        .task(id: route.id) { await load() }
    }

    // MARK: Pieces

    @State private var copied = false

    private func copy(_ text: String) {
        UIPasteboard.general.string = text
        withAnimation(DS.Motion.snappy) { copied = true }
        Task {
            try? await Task.sleep(for: .seconds(2.5))
            withAnimation(DS.Motion.gentle) { copied = false }
        }
    }

    @ViewBuilder
    private func actions(_ e: Event) -> some View {
        if !e.actions.isEmpty {
            Card(title: "Actions") {
                FlowLayout(spacing: 8) {
                    ForEach(e.actions, id: \.self) { a in
                        if let url = a.destination {
                            Link(destination: url) {
                                HStack(spacing: 6) {
                                    Text(a.label)
                                    Image(systemName: "arrow.up.right").font(.system(size: 11, weight: .semibold))
                                }
                                .font(DS.Text.ui)
                                .foregroundStyle(DS.Colors.textOnDark)
                                .padding(.horizontal, 14)
                                .frame(height: 34)
                                .background(DS.Colors.accent, in: RoundedRectangle(cornerRadius: DS.Radius.control, style: .continuous))
                            }
                        }
                    }
                }
            }
        }
    }

    private func suppression(_ e: Event, _ reason: String) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Image(systemName: "bell.slash.fill")
                    .font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(DS.Colors.accentHover)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Not pushed").font(DS.Text.setting).foregroundStyle(DS.Colors.ink)
                    Text(reason)
                        .font(DS.Text.meta)
                        .foregroundStyle(DS.Colors.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .accessibilityElement(children: .combine)
            if e.silenced {
                Button {
                    Task { await unsilence() }
                } label: {
                    HStack(spacing: 6) {
                        if unsilencing { ProgressView().controlSize(.small).tint(DS.Colors.textOnDark) }
                        Text("Unsilence & Push")
                    }
                }
                .buttonStyle(BoopButtonStyle(variant: .primary))
                .disabled(unsilencing)
                .accessibilityIdentifier("event.unsilence")
            }
        }
        .padding(DS.Space.s4)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(DS.Colors.accentTint, in: RoundedRectangle(cornerRadius: DS.Radius.card, style: .continuous))
    }

    @ViewBuilder
    private func tags(_ e: Event) -> some View {
        let tags = e.sortedTags
        if !tags.isEmpty {
            Card(title: "Tags") {
                FlowLayout(spacing: 8) {
                    ForEach(tags) { t in
                        Button {
                            tagChoice = t
                        } label: {
                            TagPill(key: t.key, value: t.value)
                        }
                        .buttonStyle(.plain)
                    }
                }
                Text("Tap a tag to filter the inbox or mute it.")
                    .font(DS.Text.caption)
                    .foregroundStyle(DS.Colors.textMuted)
            }
        }
    }

    private func summary(_ e: Event) -> some View {
        VStack(alignment: .leading, spacing: DS.Space.s3) {
            // Level header: glyph and label in the level's ink, on its soft tint.
            HStack(spacing: DS.Space.s2) {
                LevelGlyph(level: e.level, size: 18)
                Text(e.level.label)
                    .font(DS.Text.setting)
                    .foregroundStyle(palette.strong(e.level))
                Spacer(minLength: DS.Space.s2)
                Text(Formatting.relative(e.createdAt))
                    .font(DS.Text.small)
                    .foregroundStyle(DS.Colors.textMuted)
                    .monospacedDigit()
            }
            .padding(.horizontal, 12)
            .frame(height: 40)
            .background(palette.fill(e.level), in: RoundedRectangle(cornerRadius: DS.Radius.control + 2, style: .continuous))
            .accessibilityElement(children: .combine)

            HStack(spacing: 8) {
                ProjectLogo(event: e, size: 20)
                Text(e.projectName).font(DS.Text.meta).foregroundStyle(DS.Colors.textSecondary)
                if let source = e.metaSource {
                    Text("·").foregroundStyle(DS.Colors.textFaint).accessibilityHidden(true)
                    Text(source).font(DS.Text.meta).foregroundStyle(DS.Colors.textMuted)
                }
                if let surface = e.surface {
                    Text("·").foregroundStyle(DS.Colors.textFaint).accessibilityHidden(true)
                    SurfaceBadge(surface: surface).font(DS.Text.meta)
                }
            }
            .accessibilityElement(children: .combine)

            Text(e.displayTitle)
                .font(DS.Text.metric)
                .foregroundStyle(DS.Colors.ink)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
            if !e.body.isEmpty {
                Text(e.body)
                    .font(DS.Text.statusLine)
                    .foregroundStyle(DS.Colors.textSecondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Rectangle().fill(DS.Colors.borderHairline).frame(height: 1).padding(.vertical, DS.Space.s1)
            LazyVGrid(columns: [GridItem(.flexible(), alignment: .topLeading), GridItem(.flexible(), alignment: .topLeading)], alignment: .leading, spacing: 12) {
                Fact(label: "Occurred", value: Formatting.full(e.occurredAt))
                Fact(label: "Received", value: Formatting.full(e.createdAt))
                if e.displayTitle != e.title { Fact(label: "Original title", value: e.title) }
                if !e.type.isEmpty { Fact(label: "Type", value: e.type) }
                if !e.fingerprint.isEmpty { Fact(label: "Fingerprint", value: e.fingerprint, mono: true) }
                if !e.groupKey.isEmpty && e.groupKey != e.fingerprint { Fact(label: "Group key", value: e.groupKey, mono: true) }
                if let ext = e.externalID, !ext.isEmpty { Fact(label: "External id", value: ext, mono: true) }
                Fact(label: "Event id", value: e.id, mono: true)
            }
        }
        .padding(DS.Space.s4)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(DS.Colors.surface, in: RoundedRectangle(cornerRadius: DS.Radius.card, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: DS.Radius.card, style: .continuous).stroke(DS.Colors.borderHairline, lineWidth: 1))
    }

    @ViewBuilder
    private func sections(_ e: Event) -> some View {
        let s = e.sections
        if let exc = s.exception {
            Card(title: "Exception") {
                VStack(alignment: .leading, spacing: 6) {
                    if let t = exc["type"]?.display { Text(t).font(DS.Text.rowTitle).foregroundStyle(DS.Colors.ink) }
                    if let m = exc["message"]?.display {
                        Text(m).font(DS.Text.code).foregroundStyle(DS.Colors.textSecondary).textSelection(.enabled)
                    }
                    ForEach(exc.keys.filter { $0 != "type" && $0 != "message" }.sorted(), id: \.self) { k in
                        JSONTreeView(name: k, value: exc[k]!, depth: 0, expanded: false)
                    }
                }
            }
        }
        if let frames = s.frames {
            Card(title: "Stacktrace") {
                VStack(spacing: DS.Space.s1) {
                    ForEach(frames) { f in
                        StackFrameRow(frame: f)
                    }
                }
            }
        }
        if let ctx = s.context, !ctx.isEmpty {
            Card(title: "Context") {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(ctx, id: \.0) { k, v in
                        if v.isContainer {
                            JSONTreeView(name: k, value: v, depth: 0, expanded: true)
                        } else {
                            HStack(alignment: .firstTextBaseline, spacing: 12) {
                                Text(k).font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted).frame(width: 110, alignment: .leading)
                                Text(v.display).font(DS.Text.code).foregroundStyle(DS.Colors.ink).textSelection(.enabled)
                            }
                        }
                    }
                }
            }
        }
        if let bcs = s.breadcrumbs, !bcs.isEmpty {
            Card(title: "Breadcrumbs") {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(bcs) { b in
                        HStack(alignment: .firstTextBaseline, spacing: 10) {
                            Text(b.timestamp).font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted).frame(width: 64, alignment: .leading)
                            Text(b.category).font(DS.Text.caption).foregroundStyle(DS.Colors.textSecondary).frame(width: 80, alignment: .leading)
                            Text(b.message).font(DS.Text.meta).foregroundStyle(DS.Colors.ink)
                        }
                    }
                }
            }
        }
        if !s.rest.isEmpty {
            Card(title: "Data") {
                VStack(alignment: .leading, spacing: 2) {
                    ForEach(s.rest, id: \.0) { k, v in
                        JSONTreeView(name: k, value: v, depth: 0, expanded: true)
                    }
                }
            }
        }
    }

    private func raw(_ e: Event) -> some View {
        Card {
            HStack {
                Text("Raw JSON").font(DS.Text.setting).foregroundStyle(DS.Colors.ink)
                Spacer()
                Button(showRaw ? "Hide" : "Show") { withAnimation(DS.Motion.snappy) { showRaw.toggle() } }
                    .buttonStyle(.boopGhost)
            }
            if showRaw {
                CodeBlock(text: e.data.pretty)
                    .transition(.opacity.combined(with: .move(edge: .top)))
            }
        }
    }

    private var loading: some View {
        VStack(spacing: 12) {
            if let s = route.summary {
                Card {
                    Text(s.title).font(DS.Text.metric).foregroundStyle(DS.Colors.ink)
                    if !s.body.isEmpty { Text(s.body).font(DS.Text.statusLine).foregroundStyle(DS.Colors.textSecondary) }
                }
            }
            ProgressView().tint(DS.Colors.accent).padding(.top, DS.Space.s5)
        }
    }

    private func offline(_ message: String) -> some View {
        VStack(spacing: DS.Space.s4) {
            if let s = route.summary {
                Card {
                    Text(s.title).font(DS.Text.metric).foregroundStyle(DS.Colors.ink)
                    if !s.body.isEmpty { Text(s.body).font(DS.Text.statusLine).foregroundStyle(DS.Colors.textSecondary) }
                    Text("From the notification · full details unavailable")
                        .font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted)
                }
            }
            Notice(tone: .bad, text: message)
            Button("Retry") { Task { await load() } }.buttonStyle(.boopSecondary)
        }
    }

    private func load() async {
        guard let client = session.client else { return }
        let gen = store.generation
        error = nil
        do {
            let e = try await client.event(id: route.id)
            guard gen == store.generation else { return }
            event = e
            // Opening an event marks it read using the same client and pairing generation.
            if !e.read { await setRead(true, client: client, expectedGeneration: gen) }
        } catch {
            guard gen == store.generation else { return }
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func setRead(_ read: Bool, client explicitClient: APIClient? = nil, expectedGeneration: Int? = nil) async {
        let gen = expectedGeneration ?? store.generation
        guard gen == store.generation, let client = explicitClient ?? session.client, let current = event else { return }
        do {
            let r = read ? try await client.markRead(id: current.id) : try await client.markUnread(id: current.id)
            guard gen == store.generation else { return }
            event = r.event
            store.setUnread(r.unreadCount, ifGeneration: gen)
            onChange?(r.event)
            if !read { dismiss() }
            // Level chips and project pills read the per-level and per-project counts.
            await store.refreshUnread(client, expectedGeneration: gen)
        } catch {
            guard gen == store.generation else { return }
            // Older servers have no read state; stay quiet for those.
            if let e = error as? APIError, e.status == 404 || e.status == 405 { return }
            actionError = (error as? APIError)?.message ?? error.localizedDescription
        }
    }

    private func unsilence() async {
        guard let client = session.client, let current = event else { return }
        let gen = store.generation
        unsilencing = true
        defer { if gen == store.generation { unsilencing = false } }
        do {
            let e = try await client.unsilence(id: current.id)
            guard gen == store.generation else { return }
            withAnimation(DS.Motion.snappy) { event = e }
            actionError = nil
            onChange?(e)
        } catch {
            guard gen == store.generation else { return }
            actionError = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}

struct StackFrameRow: View {
    let frame: StackFrame

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(frame.function).font(DS.Text.ui).foregroundStyle(DS.Colors.ink)
            if !frame.file.isEmpty {
                HStack(spacing: 0) {
                    Text(frame.file).font(DS.Text.code).foregroundStyle(DS.Colors.textSecondary)
                    if let line = frame.line {
                        Text(":").font(DS.Text.code).foregroundStyle(DS.Colors.textFaint)
                        Text(line).font(DS.Text.code).foregroundStyle(DS.Colors.textSecondary)
                    }
                }
                .lineLimit(2)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(frame.inApp ? DS.Colors.accentTint : DS.Colors.bgHover, in: RoundedRectangle(cornerRadius: DS.Radius.row, style: .continuous))
        .overlay {
            if frame.inApp {
                RoundedRectangle(cornerRadius: DS.Radius.row, style: .continuous).stroke(DS.Colors.ink.opacity(0.06))
            }
        }
    }
}

/// Wrapping horizontal layout for tag pills.
struct FlowLayout: Layout {
    var spacing: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        var x: CGFloat = 0, y: CGFloat = 0, rowH: CGFloat = 0
        for s in subviews {
            let size = s.sizeThatFits(.unspecified)
            if x + size.width > width, x > 0 { x = 0; y += rowH + spacing; rowH = 0 }
            x += size.width + spacing
            rowH = max(rowH, size.height)
        }
        return CGSize(width: width == .infinity ? x : width, height: y + rowH)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX, y = bounds.minY, rowH: CGFloat = 0
        for s in subviews {
            let size = s.sizeThatFits(.unspecified)
            if x + size.width > bounds.maxX, x > bounds.minX { x = bounds.minX; y += rowH + spacing; rowH = 0 }
            s.place(at: CGPoint(x: x, y: y), proposal: .unspecified)
            x += size.width + spacing
            rowH = max(rowH, size.height)
        }
    }
}
