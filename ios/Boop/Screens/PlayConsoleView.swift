import SwiftUI

/// Loads the Play Console status and apps for `PlayConsoleView`.
@MainActor
@Observable
final class PlayConsoleModel {
    var status: PlayConsoleStatus?
    var apps: [PlayConsoleApp] = []
    var loading = false
    var error: String?

    func load(_ client: APIClient) async {
        loading = true
        defer { loading = false }
        do {
            async let s = client.playStatus()
            async let a = client.playApps()
            let (status, apps) = try await (s, a)
            self.status = status
            self.apps = apps.sorted { $0.displayName.localizedCaseInsensitiveCompare($1.displayName) == .orderedAscending }
            error = nil
        } catch {
            self.error = (error as? APIError)?.message ?? error.localizedDescription
        }
    }
}

/// Read-only Google Play Console health: server status and each monitored Android app.
/// Apps are added and edited in the web UI (Integrations).
struct PlayConsoleView: View {
    @Environment(AppSession.self) private var session
    @Environment(PreferencesStore.self) private var store
    @State private var model = PlayConsoleModel()

    var body: some View {
        ScrollView {
            VStack(spacing: DS.Space.s4) {
                if let error = model.error {
                    Notice(tone: .bad, text: error)
                }
                statusCard
                if model.status != nil || !model.apps.isEmpty {
                    if model.apps.isEmpty {
                        Card {
                            EmptyState(title: "No Android apps", message: "Add an app in the web UI under Integrations.", systemImage: "app.badge")
                        }
                    }
                    ForEach(model.apps) { app in
                        PlayAppCard(app: app, project: store.project(id: app.projectID))
                    }
                }
            }
            .padding(DS.Space.s4)
        }
        .background(DS.Colors.bg)
        .navigationTitle("Google Play Console")
        .navigationBarTitleDisplayMode(.inline)
        .overlay {
            if model.loading && model.status == nil && model.error == nil { ProgressView() }
        }
        .refreshable { await reload() }
        .task { await reload() }
    }

    private func reload() async {
        guard let client = session.client else { return }
        await model.load(client)
    }

    @ViewBuilder
    private var statusCard: some View {
        if let s = model.status {
            Card(title: "Server") {
                SettingRow(label: "Service account", hint: serviceAccountHint(s)) {
                    StatusDot(tone: s.serviceAccountConfigured ? .ok : (s.serviceAccountError.isEmpty ? .warn : .bad),
                              text: s.serviceAccountConfigured ? "Configured" : "Missing")
                }
                SettingRow(label: "RTDN authentication", hint: rtdnHint(s)) {
                    StatusDot(tone: s.rtdnAuthMode == .oidc ? .ok : (s.rtdnAuthMode == .token ? .warn : .bad), text: s.rtdnAuthMode.label)
                }
                SettingRow(label: "Apps", hint: s.defaultGCSBucket.isEmpty ? "No default report bucket." : "Default bucket \(s.defaultGCSBucket)") {
                    Text("\(s.enabledAppsCount) of \(s.appsCount)")
                        .font(DS.Text.small)
                        .foregroundStyle(DS.Colors.textSecondary)
                        .monospacedDigit()
                }
                if !s.webhookURL.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("RTDN webhook URL").font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted)
                        CodeBlock(text: s.webhookURL)
                    }
                }
            }
        }
    }

    private func serviceAccountHint(_ s: PlayConsoleStatus) -> String {
        if s.serviceAccountConfigured { return s.serviceAccountEmail.isEmpty ? "Reviews, tracks and reports can be polled." : s.serviceAccountEmail }
        return s.serviceAccountError.isEmpty ? "Set BOOP_PLAY_SERVICE_ACCOUNT_JSON on the server." : s.serviceAccountError
    }

    private func rtdnHint(_ s: PlayConsoleStatus) -> String {
        switch s.rtdnAuthMode {
        case .oidc: s.rtdnTokenFallback ? "Pub/Sub OIDC push. A header token fallback is also set." : "Pub/Sub OIDC push."
        case .token: "X-Boop-Play-Token header only. OIDC is safer."
        case .unconfigured: "The webhook refuses messages until OIDC or a header token is set."
        }
    }
}

private struct PlayAppCard: View {
    let app: PlayConsoleApp
    let project: Project?

    var body: some View {
        Card {
            HStack(alignment: .top, spacing: DS.Space.s3) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(app.displayName).font(DS.Text.rowTitle).foregroundStyle(DS.Colors.ink).lineLimit(1)
                        if !app.enabled { chip("Paused", tint: DS.Colors.textMuted) }
                    }
                    Text(app.packageName).font(DS.Text.code).foregroundStyle(DS.Colors.textMuted).lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: 0)
                if let project {
                    HStack(spacing: 5) {
                        ProjectIcon(icon: project.icon, size: 13)
                        Text(project.name).font(DS.Text.caption).foregroundStyle(DS.Colors.textSecondary).lineLimit(1)
                    }
                    .accessibilityElement(children: .combine)
                    .accessibilityLabel("Project \(project.name)")
                }
            }

            FlowChips(app: app)

            VStack(alignment: .leading, spacing: 4) {
                fact("Last poll", app.lastPolledAt.map { "\(Formatting.relative($0)) ago · \(Formatting.full($0))" } ?? "Never")
                fact("Last report", app.lastReportDate.isEmpty ? "None yet" : app.lastReportDate)
                fact("Poll interval", "\(app.pollIntervalMinutes) min")
            }

            if !app.lastError.isEmpty {
                Notice(tone: .bad, text: "Last error: \(app.lastError)")
            }
        }
    }

    private func fact(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text(label).font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted)
            Text(value).font(DS.Text.caption).foregroundStyle(DS.Colors.textSecondary)
        }
        .accessibilityElement(children: .combine)
    }

    private func chip(_ text: String, tint: Color) -> some View {
        Text(text)
            .font(DS.Text.caption)
            .foregroundStyle(tint)
            .padding(.horizontal, 7)
            .padding(.vertical, 1)
            .background(tint.opacity(0.14), in: Capsule())
    }
}

/// Collector and baseline chips, wrapping onto new lines.
private struct FlowChips: View {
    let app: PlayConsoleApp

    private var items: [(text: String, tint: Color)] {
        var out: [(String, Color)] = app.collectors.map { ($0.label, DS.Colors.accentHover) }
        if out.isEmpty { out.append(("No collectors on", DS.Colors.textMuted)) }
        if app.reviewsEnabled {
            out.append(app.reviewsBaselined ? ("Reviews baselined · \(app.reviewsTracked)", DS.Colors.okText) : ("Reviews baseline pending", DS.Colors.degradedStrong))
        }
        if app.tracksEnabled {
            out.append(app.tracksBaselined ? ("Tracks baselined", DS.Colors.okText) : ("Tracks baseline pending", DS.Colors.degradedStrong))
        }
        return out
    }

    var body: some View {
        ChipLayout(spacing: 6) {
            ForEach(items, id: \.text) { item in
                Text(item.text)
                    .font(DS.Text.caption)
                    .foregroundStyle(item.tint)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 1)
                    .background(item.tint.opacity(0.14), in: Capsule())
            }
        }
    }
}

/// A minimal wrapping layout for chips.
private struct ChipLayout: Layout {
    var spacing: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? .infinity
        var x: CGFloat = 0, y: CGFloat = 0, rowHeight: CGFloat = 0, maxX: CGFloat = 0
        for v in subviews {
            let s = v.sizeThatFits(.unspecified)
            if x > 0, x + s.width > width {
                x = 0
                y += rowHeight + spacing
                rowHeight = 0
            }
            x += s.width + spacing
            maxX = max(maxX, x - spacing)
            rowHeight = max(rowHeight, s.height)
        }
        return CGSize(width: min(maxX, width), height: y + rowHeight)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX, y = bounds.minY, rowHeight: CGFloat = 0
        for v in subviews {
            let s = v.sizeThatFits(.unspecified)
            if x > bounds.minX, x + s.width > bounds.maxX {
                x = bounds.minX
                y += rowHeight + spacing
                rowHeight = 0
            }
            v.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(s))
            x += s.width + spacing
            rowHeight = max(rowHeight, s.height)
        }
    }
}
