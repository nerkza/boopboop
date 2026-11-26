import SwiftUI

@main
struct BoopApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @State private var session = AppSession()
    @State private var push = PushManager()
    @State private var store = PreferencesStore()
    @State private var display = DisplayPreferences()
    @AppStorage(AppearanceMode.storageKey) private var appearance = AppearanceMode.system.rawValue

    init() {}

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(session)
                .environment(push)
                .environment(store)
                .environment(display)
                .environment(\.levelPalette, store.palette)
                .environment(\.tagStyles, store.tagLookup)
                .tint(display.accentColor)
                .preferredColorScheme((AppearanceMode(rawValue: appearance) ?? .system).colorScheme)
                .onChange(of: appearance, initial: true) { _, raw in
                    // preferredColorScheme(nil) does not always hand control back to the system; set the windows too.
                    let style: UIUserInterfaceStyle = switch AppearanceMode(rawValue: raw) ?? .system {
                    case .system: .unspecified
                    case .light: .light
                    case .dark: .dark
                    }
                    for case let scene as UIWindowScene in UIApplication.shared.connectedScenes {
                        for window in scene.windows { window.overrideUserInterfaceStyle = style }
                    }
                }
                .task {
                    push.attach(session: session)
                    AppDelegate.push = push
                    await push.refreshAuthorization()
                    if session.isPaired {
                        await push.requestAndRegister()
                        await session.checkConnection()
                    }
                }
        }
    }
}
