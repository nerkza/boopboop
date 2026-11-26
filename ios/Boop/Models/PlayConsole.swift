import Foundation

/// GET /api/v1/integrations/play/status. Never contains a credential.
struct PlayConsoleStatus: Decodable, Sendable, Equatable {
    enum RTDNAuthMode: String, Sendable, Equatable {
        case oidc, token, unconfigured

        var label: String {
            switch self {
            case .oidc: "OIDC"
            case .token: "Header token"
            case .unconfigured: "Unconfigured"
            }
        }
    }

    let serviceAccountConfigured: Bool
    let serviceAccountEmail: String
    let serviceAccountError: String
    let rtdnAuthMode: RTDNAuthMode
    /// The X-Boop-Play-Token header fallback is set.
    let rtdnTokenFallback: Bool
    let rtdnServiceAccount: String
    let webhookURL: String
    let defaultGCSBucket: String
    let appsCount: Int
    let enabledAppsCount: Int

    enum CodingKeys: String, CodingKey {
        case serviceAccountConfigured = "service_account_configured"
        case serviceAccountEmail = "service_account_email"
        case serviceAccountError = "service_account_error"
        case rtdnAuthMode = "rtdn_auth_mode"
        case rtdnTokenFallback = "rtdn_token_fallback"
        case rtdnServiceAccount = "rtdn_service_account"
        case webhookURL = "webhook_url"
        case defaultGCSBucket = "default_gcs_bucket"
        case appsCount = "apps_count"
        case enabledAppsCount = "enabled_apps_count"
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        serviceAccountConfigured = try c.decodeIfPresent(Bool.self, forKey: .serviceAccountConfigured) ?? false
        serviceAccountEmail = try c.decodeIfPresent(String.self, forKey: .serviceAccountEmail) ?? ""
        serviceAccountError = try c.decodeIfPresent(String.self, forKey: .serviceAccountError) ?? ""
        // An unknown mode from a newer server reads as unconfigured rather than failing the screen.
        rtdnAuthMode = RTDNAuthMode(rawValue: try c.decodeIfPresent(String.self, forKey: .rtdnAuthMode) ?? "") ?? .unconfigured
        rtdnTokenFallback = try c.decodeIfPresent(Bool.self, forKey: .rtdnTokenFallback) ?? false
        rtdnServiceAccount = try c.decodeIfPresent(String.self, forKey: .rtdnServiceAccount) ?? ""
        webhookURL = try c.decodeIfPresent(String.self, forKey: .webhookURL) ?? ""
        defaultGCSBucket = try c.decodeIfPresent(String.self, forKey: .defaultGCSBucket) ?? ""
        appsCount = try c.decodeIfPresent(Int.self, forKey: .appsCount) ?? 0
        enabledAppsCount = try c.decodeIfPresent(Int.self, forKey: .enabledAppsCount) ?? 0
    }
}

/// An Android app whose Play Console activity goes into a BoopBoop project.
struct PlayConsoleApp: Decodable, Identifiable, Sendable, Equatable {
    enum Collector: String, CaseIterable, Sendable {
        case rtdn, reviews, reports, tracks

        var label: String {
            switch self {
            case .rtdn: "RTDN"
            case .reviews: "Reviews"
            case .reports: "Daily reports"
            case .tracks: "Release tracks"
            }
        }
    }

    let id: String
    let projectID: String
    let packageName: String
    let appName: String
    let enabled: Bool
    let rtdnEnabled: Bool
    let reviewsEnabled: Bool
    let tracksEnabled: Bool
    let reportsEnabled: Bool
    let gcsBucket: String
    let pollIntervalMinutes: Int
    /// YYYY-MM-DD of the last daily report, "" when none.
    let lastReportDate: String
    let lastPolledAt: Date?
    let lastError: String
    let reviewsBaselined: Bool
    let reviewsTracked: Int
    let tracksBaselined: Bool

    enum CodingKeys: String, CodingKey {
        case id, enabled
        case projectID = "project_id"
        case packageName = "package_name"
        case appName = "app_name"
        case rtdnEnabled = "rtdn_enabled"
        case reviewsEnabled = "reviews_enabled"
        case tracksEnabled = "tracks_enabled"
        case reportsEnabled = "reports_enabled"
        case gcsBucket = "gcs_bucket"
        case pollIntervalMinutes = "poll_interval_minutes"
        case lastReportDate = "last_report_date"
        case lastPolledAt = "last_polled_at"
        case lastError = "last_error"
        case reviewsBaselined = "reviews_baselined"
        case reviewsTracked = "reviews_tracked"
        case tracksBaselined = "tracks_baselined"
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        projectID = try c.decodeIfPresent(String.self, forKey: .projectID) ?? ""
        packageName = try c.decode(String.self, forKey: .packageName)
        appName = try c.decodeIfPresent(String.self, forKey: .appName) ?? ""
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        rtdnEnabled = try c.decodeIfPresent(Bool.self, forKey: .rtdnEnabled) ?? false
        reviewsEnabled = try c.decodeIfPresent(Bool.self, forKey: .reviewsEnabled) ?? false
        tracksEnabled = try c.decodeIfPresent(Bool.self, forKey: .tracksEnabled) ?? false
        reportsEnabled = try c.decodeIfPresent(Bool.self, forKey: .reportsEnabled) ?? false
        gcsBucket = try c.decodeIfPresent(String.self, forKey: .gcsBucket) ?? ""
        pollIntervalMinutes = try c.decodeIfPresent(Int.self, forKey: .pollIntervalMinutes) ?? 0
        lastReportDate = try c.decodeIfPresent(String.self, forKey: .lastReportDate) ?? ""
        lastPolledAt = try c.decodeIfPresent(String.self, forKey: .lastPolledAt).flatMap { $0.isEmpty ? nil : ISO8601.parse($0) }
        lastError = try c.decodeIfPresent(String.self, forKey: .lastError) ?? ""
        reviewsBaselined = try c.decodeIfPresent(Bool.self, forKey: .reviewsBaselined) ?? false
        reviewsTracked = try c.decodeIfPresent(Int.self, forKey: .reviewsTracked) ?? 0
        tracksBaselined = try c.decodeIfPresent(Bool.self, forKey: .tracksBaselined) ?? false
    }

    /// The app name, else the package name.
    var displayName: String { appName.isEmpty ? packageName : appName }

    /// Collectors that are on, in display order.
    var collectors: [Collector] {
        Collector.allCases.filter { c in
            switch c {
            case .rtdn: rtdnEnabled
            case .reviews: reviewsEnabled
            case .reports: reportsEnabled
            case .tracks: tracksEnabled
            }
        }
    }
}

struct PlayConsoleAppList: Decodable, Sendable {
    let apps: [PlayConsoleApp]
    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        apps = try c.decodeIfPresent([PlayConsoleApp].self, forKey: .apps) ?? []
    }
    enum CodingKeys: String, CodingKey { case apps }
}
