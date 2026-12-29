import SwiftUI
import UserNotifications

struct SettingsView: View {
    @Environment(AppSession.self) private var session
    @Environment(PushManager.self) private var push
    @State private var name = ""
    @State private var confirmDisconnect = false
    @State private var rePair = false
    @State private var showDisplay = false
    @AppStorage(AppearanceMode.storageKey) private var appearance = AppearanceMode.system.rawValue
    @Environment(DisplayPreferences.self) private var display
    @Environment(PreferencesStore.self) private var store

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(spacing: DS.Space.s4) {
                    appearanceCard
                    customiseCard
                    integrationsCard
                    serverCard
                    deviceCard
                    notificationsCard
                    aboutCard
                }
                .padding(DS.Space.s4)
            }
            .background(DS.Colors.bg)
            .navigationTitle("Settings")
            .sheet(isPresented: $showDisplay) { DisplaySettingsSheet() }
            .task {
                name = session.deviceName
                await push.refreshAuthorization()
                await session.checkConnection()
            }
            .refreshable {
                await push.refreshAuthorization()
                await session.checkConnection()
                if let c = session.client { await store.refresh(c) }
            }
            .confirmationDialog("Disconnect from this server?", isPresented: $confirmDisconnect, titleVisibility: .visible) {
                Button("Disconnect", role: .destructive) { Task { await session.disconnect() } }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("The device is removed from the server and pushes stop. You can pair again any time.")
            }
        }
    }

    private var appearanceCard: some View {
        Card(title: "Appearance") {
            Picker("Theme", selection: $appearance) {
                ForEach(AppearanceMode.allCases) { m in Text(m.label).tag(m.rawValue) }
            }
            .pickerStyle(.segmented)
            .accessibilityIdentifier("settings.appearance")
            VStack(alignment: .leading, spacing: DS.Space.s2) {
                Text("Accent").font(DS.Text.setting).foregroundStyle(DS.Colors.ink)
                AccentPicker(hex: Binding(get: { display.accentHex }, set: { display.accentHex = $0 }))
            }
            .padding(.top, DS.Space.s2)
        }
    }

    private var customiseCard: some View {
        Card(title: "Customise") {
            Button {
                showDisplay = true
            } label: {
                linkRow("Display and layout", hint: "\(display.layoutStyle.label) rows, body line, tags, timestamps.", systemImage: "textformat.size")
            }
            .buttonStyle(.plain)
            NavigationLink {
                DeliveryPreferencesView()
            } label: {
                linkRow("Quiet hours & delivery", hint: store.preferences.map { "Quiet hours: \($0.quietHours.summary)" } ?? "Quiet hours, cooldown, per-level sounds.", systemImage: "moon")
            }
            .buttonStyle(.plain)
            NavigationLink {
                LevelColorsView()
            } label: {
                linkRow("Level colours", hint: (store.preferences?.customLevelColors.isEmpty ?? true) ? "Traffic-light defaults." : "\(store.preferences!.customLevelColors.count) customised.", systemImage: "paintpalette")
            }
            .buttonStyle(.plain)
            NavigationLink {
                TagStylesView()
            } label: {
                linkRow("Tag styles", hint: store.tagStyles.isEmpty ? "Colour tags by key or value." : "\(store.tagStyles.count) styles.", systemImage: "tag")
            }
            .buttonStyle(.plain)
        }
    }

    private var integrationsCard: some View {
        Card(title: "Integrations") {
            NavigationLink {
                PlayConsoleView()
            } label: {
                linkRow("Google Play Console", hint: "Service account, RTDN and monitored Android apps.", systemImage: "app.badge")
            }
            .buttonStyle(.plain)
        }
    }

    private func linkRow(_ label: String, hint: String, systemImage: String) -> some View {
        SettingRow(label: label, hint: hint) {
            HStack(spacing: 8) {
                Image(systemName: systemImage).foregroundStyle(DS.Colors.textMuted)
                Image(systemName: "chevron.right")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(DS.Colors.textFaint)
            }
        }
        .contentShape(Rectangle())
    }

    private var serverCard: some View {
        Card(title: "Server") {
            VStack(alignment: .leading, spacing: 8) {
                Text(session.serverURL?.absoluteString ?? "—")
                    .font(DS.Text.code).foregroundStyle(DS.Colors.ink).textSelection(.enabled)
                connectionStatus
                    .animation(DS.Motion.gentle, value: session.connection)
            }
            SettingRow(label: "Re-pair", hint: "Scan a new code, for example after moving the server.") {
                Button("Re-pair") { session.forget() }.buttonStyle(BoopButtonStyle(variant: .secondary))
            }
            SettingRow(label: "Disconnect", hint: "Removes this phone from the server.") {
                Button("Disconnect") { confirmDisconnect = true }.buttonStyle(BoopButtonStyle(variant: .danger))
            }
        }
    }

    @ViewBuilder
    private var connectionStatus: some View {
        switch session.connection {
        case .unknown: StatusDot(tone: .muted, text: "Not checked")
        case .checking: StatusDot(tone: .muted, text: "Checking")
        case .connected: StatusDot(tone: .ok, text: "Connected")
        case .unauthorized: StatusDot(tone: .bad, text: "Credential rejected · re-pair")
        case .unreachable(let why): StatusDot(tone: .bad, text: "Unreachable · \(why)")
        }
    }

    private var deviceCard: some View {
        Card(title: "Device") {
            SettingRow(label: "Name", hint: "Shown in the web UI's device list.") {
                BoopTextField(placeholder: "iPhone", text: $name)
                    .frame(width: 170)
                    .onSubmit { Task { await session.rename(name) } }
            }
            SettingRow(label: "Push registration", hint: session.pushRegistered ? "APNs token is on the server." : "No APNs token yet. Push registration fails in the simulator.") {
                StatusDot(tone: session.pushRegistered ? .ok : .warn, text: session.pushRegistered ? "Registered" : "Not registered")
            }
            if let err = push.lastError {
                Text(err).font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted)
            }
        }
    }

    private var notificationsCard: some View {
        Card(title: "Notifications") {
            SettingRow(label: "Permission") {
                switch push.authorization {
                case .authorized, .provisional, .ephemeral: StatusDot(tone: .ok, text: "Allowed")
                case .denied: StatusDot(tone: .bad, text: "Denied")
                case .notDetermined: StatusDot(tone: .warn, text: "Not asked")
                @unknown default: StatusDot(tone: .muted, text: "Unknown")
                }
            }
            if push.authorization == .denied {
                Button("Open iOS Settings") {
                    if let url = URL(string: UIApplication.openSettingsURLString) { UIApplication.shared.open(url) }
                }
                .buttonStyle(.boopSecondary)
            } else if push.authorization == .notDetermined {
                Button("Allow notifications") { Task { await push.requestAndRegister() } }
                    .buttonStyle(.boopPrimary)
            } else {
                Button("Re-register with APNs") { Task { await push.requestAndRegister() } }
                    .buttonStyle(.boopGhost)
            }
        }
    }

    private var aboutCard: some View {
        Card(title: "About") {
            LazyVGrid(columns: [GridItem(.flexible()), GridItem(.flexible())], alignment: .leading, spacing: 12) {
                Fact(label: "App version", value: Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "—")
                Fact(label: "Bundle id", value: Bundle.main.bundleIdentifier ?? "—", mono: true)
            }
            Text("Boop Boop is a customised build of the open-source Boop app. It is signed with your own Apple team; the bundle id must match APNS_BUNDLE_ID on your server.")
                .font(DS.Text.caption).foregroundStyle(DS.Colors.textMuted)
        }
    }
}
