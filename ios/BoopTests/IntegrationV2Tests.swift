import XCTest
@testable import Boop

/// Slice 5: Play Console models and client, the per-project cooldown Off value,
/// PreferencesStore.reset(), thread-safe ISO 8601 dates and Event equality.
final class PlayConsoleTests: XCTestCase {
    func testDecodesStatus() throws {
        let json = #"{"service_account_configured":true,"service_account_email":"poller@proj.iam.gserviceaccount.com","rtdn_auth_mode":"oidc","rtdn_token_fallback":true,"rtdn_audience":"https://b.example","rtdn_service_account":"push@proj.iam.gserviceaccount.com","webhook_url":"https://b.example/api/v1/integrations/play/rtdn","default_gcs_bucket":"pubsite_prod_rev_1","apps_count":2,"enabled_apps_count":1}"#
        let s = try APIClient.decoder.decode(PlayConsoleStatus.self, from: Data(json.utf8))
        XCTAssertTrue(s.serviceAccountConfigured)
        XCTAssertEqual(s.serviceAccountEmail, "poller@proj.iam.gserviceaccount.com")
        XCTAssertEqual(s.rtdnAuthMode, .oidc)
        XCTAssertEqual(s.rtdnAuthMode.label, "OIDC")
        XCTAssertTrue(s.rtdnTokenFallback)
        XCTAssertEqual(s.webhookURL, "https://b.example/api/v1/integrations/play/rtdn")
        XCTAssertEqual(s.defaultGCSBucket, "pubsite_prod_rev_1")
        XCTAssertEqual(s.appsCount, 2)
        XCTAssertEqual(s.enabledAppsCount, 1)
    }

    func testStatusToleratesMissingFieldsAndUnknownMode() throws {
        let s = try APIClient.decoder.decode(PlayConsoleStatus.self, from: Data(#"{"rtdn_auth_mode":"something-new","webhook_url":"x","default_gcs_bucket":""}"#.utf8))
        XCTAssertFalse(s.serviceAccountConfigured)
        XCTAssertEqual(s.rtdnAuthMode, .unconfigured)
        XCTAssertEqual(PlayConsoleStatus.RTDNAuthMode.token.label, "Header token")
        XCTAssertEqual(PlayConsoleStatus.RTDNAuthMode.unconfigured.label, "Unconfigured")
    }

    func testDecodesApp() throws {
        let json = #"{"id":"pca_1","project_id":"prj_1","package_name":"uk.co.petrolpal.app","app_name":"","enabled":true,"rtdn_enabled":true,"reviews_enabled":true,"tracks_enabled":false,"reports_enabled":true,"gcs_bucket":"","poll_interval_minutes":15,"last_report_date":"2026-11-25","last_polled_at":"2026-11-26T08:00:00.123456789Z","last_error":"reviews: 403 forbidden","reviews_baselined":true,"reviews_tracked":12,"tracks_baselined":false,"created_at":"2026-11-20T10:00:00Z","updated_at":"2026-11-26T08:00:00Z"}"#
        let a = try APIClient.decoder.decode(PlayConsoleApp.self, from: Data(json.utf8))
        XCTAssertEqual(a.displayName, "uk.co.petrolpal.app")
        XCTAssertEqual(a.collectors, [.rtdn, .reviews, .reports])
        XCTAssertEqual(a.collectors.map(\.label), ["RTDN", "Reviews", "Daily reports"])
        XCTAssertEqual(a.lastReportDate, "2026-11-25")
        XCTAssertEqual(a.lastError, "reviews: 403 forbidden")
        XCTAssertTrue(a.reviewsBaselined)
        XCTAssertEqual(a.reviewsTracked, 12)
        XCTAssertEqual(a.lastPolledAt, ISO8601.parse("2026-11-26T08:00:00.123Z"))
    }

    func testAppWithoutPollHasNoDate() throws {
        let a = try APIClient.decoder.decode(PlayConsoleApp.self, from: Data(#"{"id":"pca_2","package_name":"com.example.app","app_name":"Example","last_polled_at":""}"#.utf8))
        XCTAssertNil(a.lastPolledAt)
        XCTAssertEqual(a.displayName, "Example")
        XCTAssertEqual(a.collectors, [])
    }
}

final class PlayConsoleClientTests: XCTestCase {
    var client: APIClient!

    override func setUp() {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [StubProtocol.self]
        client = APIClient(baseURL: URL(string: "https://boop.test")!, credential: "boop_dev_secret", session: URLSession(configuration: cfg))
    }

    func testStatusAndAppsUseReaderEndpoints() async throws {
        nonisolated(unsafe) var paths: [String] = []
        nonisolated(unsafe) var auth: [String?] = []
        StubProtocol.handler = { req in
            paths.append(req.url!.path())
            auth.append(req.value(forHTTPHeaderField: "Authorization"))
            if req.url!.path().hasSuffix("/status") {
                return (200, Data(#"{"service_account_configured":false,"rtdn_auth_mode":"token","rtdn_token_fallback":true,"webhook_url":"w","default_gcs_bucket":"","apps_count":0,"enabled_apps_count":0}"#.utf8))
            }
            return (200, Data(#"{"apps":[{"id":"pca_1","package_name":"com.example.app"}]}"#.utf8))
        }
        let s = try await client.playStatus()
        XCTAssertEqual(s.rtdnAuthMode, .token)
        let apps = try await client.playApps()
        XCTAssertEqual(apps.map(\.id), ["pca_1"])
        XCTAssertEqual(paths, ["/api/v1/integrations/play/status", "/api/v1/integrations/play/apps"])
        XCTAssertEqual(auth, ["Bearer boop_dev_secret", "Bearer boop_dev_secret"])
    }

    func testServerErrorSurfaces() async {
        StubProtocol.handler = { _ in (401, Data(#"{"error":"unauthorized","message":"invalid credential"}"#.utf8)) }
        do {
            _ = try await client.playApps()
            XCTFail("expected an error")
        } catch let e as APIError {
            XCTAssertTrue(e.isUnauthorized)
            XCTAssertEqual(e.message, "invalid credential")
        } catch {
            XCTFail("unexpected \(error)")
        }
    }
}

final class ProjectCooldownTests: XCTestCase {
    func testChoicesIncludeOffAndDefault() {
        XCTAssertEqual(ProjectCooldown.choices, [-1, 0, 30, 60, 120, 300, 600, 900, 1800, 3600])
        XCTAssertEqual(ProjectCooldown.label(-1), "Off")
        XCTAssertEqual(ProjectCooldown.label(0), "Use default")
        XCTAssertEqual(ProjectCooldown.label(300), "5m")
    }

    func testRowText() {
        XCTAssertEqual(ProjectCooldown.rowText(-1), "Cooldown off")
        XCTAssertNil(ProjectCooldown.rowText(0))
        XCTAssertEqual(ProjectCooldown.rowText(120), "2m cooldown")
    }

    func testCustomValueIsKeptInOptions() {
        XCTAssertEqual(ProjectCooldown.options(including: 45), [-1, 0, 30, 45, 60, 120, 300, 600, 900, 1800, 3600])
        XCTAssertEqual(ProjectCooldown.options(including: -1), ProjectCooldown.choices)
    }

    func testUpdateSendsMinusOne() throws {
        let old = Project(id: "prj_1", name: "A", slug: "a", icon: "", cooldownSeconds: 0)
        var new = old
        new.cooldownSeconds = ProjectCooldown.off
        let data = try JSONEncoder().encode(ProjectUpdate(from: old, to: new))
        let obj = try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
        XCTAssertEqual(obj["cooldown_seconds"] as? Int, -1)
    }

    func testDecodesMinusOne() throws {
        let p = try APIClient.decoder.decode(Project.self, from: Data(#"{"id":"prj_1","name":"A","slug":"a","icon":"","cooldown_seconds":-1}"#.utf8))
        XCTAssertEqual(p.cooldownSeconds, -1)
    }
}

/// Records badge values set by a store under test.
actor BadgeRecorder {
    private(set) var values: [Int] = []
    func record(_ n: Int) { values.append(n) }
}

@MainActor
final class PreferencesStoreResetTests: XCTestCase {
    func testResetClearsEverythingAndTheBadge() async {
        let store = PreferencesStore()
        let recorder = BadgeRecorder()
        store.badgeSetter = { n in await recorder.record(n) }
        store.replace(Project(id: "prj_1", name: "A", slug: "a", icon: ""))
        store.lastError = "old server error"
        store.setUnread(7)
        await store.badgeTask?.value
        XCTAssertEqual(store.projects.count, 1)
        XCTAssertEqual(store.unreadCount, 7)

        store.reset()
        await store.badgeTask?.value
        XCTAssertTrue(store.projects.isEmpty)
        XCTAssertNil(store.preferences)
        XCTAssertTrue(store.tagStyles.isEmpty)
        XCTAssertTrue(store.tags.isEmpty)
        XCTAssertTrue(store.unreadByProject.isEmpty)
        XCTAssertNil(store.lastError)
        XCTAssertEqual(store.unreadCount, 0)
        let values = await recorder.values
        XCTAssertEqual(values.last, 0)
    }

    func testBadgeUpdatesKeepTheLastCount() async {
        let store = PreferencesStore()
        let recorder = BadgeRecorder()
        store.badgeSetter = { n in await recorder.record(n) }
        for n in 1...20 { store.setUnread(n) }
        await store.badgeTask?.value
        let values = await recorder.values
        XCTAssertEqual(values.last, 20)
        XCTAssertEqual(values, values.sorted(), "updates ran out of order: \(values)")
    }

    func testResetDropsInFlightRefresh() async {
        let store = PreferencesStore()
        let recorder = BadgeRecorder()
        store.badgeSetter = { n in await recorder.record(n) }

        let release = DispatchSemaphore(value: 0)
        let stateLock = NSLock()
        nonisolated(unsafe) var enteredCont: CheckedContinuation<Void, Never>?
        nonisolated(unsafe) var enteredAlready = false

        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [StubProtocol.self]
        StubProtocol.handler = { req in
            stateLock.lock()
            let cont = enteredCont
            enteredCont = nil
            enteredAlready = true
            stateLock.unlock()
            cont?.resume()
            release.wait()
            let path = req.url?.path() ?? ""
            if path.hasSuffix("/projects") {
                return (200, Data(#"{"projects":[{"id":"prj_old","name":"Old","slug":"old","icon":""}]}"#.utf8))
            }
            if path.hasSuffix("/unread-count") {
                return (200, Data(#"{"unread_count":9,"by_project":{"prj_old":9}}"#.utf8))
            }
            if path.hasSuffix("/tag-styles") {
                return (200, Data(#"{"tag_styles":[]}"#.utf8))
            }
            if path.hasSuffix("/tags") {
                return (200, Data(#"{"tags":[]}"#.utf8))
            }
            return (200, Data(#"{"quiet_hours":{"enabled":false,"start":"23:00","end":"07:00","timezone":"UTC","bypass_level":"critical"},"default_cooldown_seconds":0,"level_push_config":{},"custom_level_colors":{}}"#.utf8))
        }
        let client = APIClient(baseURL: URL(string: "https://old.boop.test")!, credential: "boop_dev_old", session: URLSession(configuration: cfg))

        let refreshTask = Task { await store.refresh(client) }
        // Wait until at least one request from the old server is in flight.
        await withCheckedContinuation { (c: CheckedContinuation<Void, Never>) in
            stateLock.lock()
            if enteredAlready {
                stateLock.unlock()
                c.resume()
            } else {
                enteredCont = c
                stateLock.unlock()
            }
        }
        // User disconnects before the old server replies.
        store.reset()
        // Unblock all 5 concurrent requests.
        for _ in 0..<5 { release.signal() }
        await refreshTask.value
        await store.badgeTask?.value

        XCTAssertTrue(store.projects.isEmpty, "in-flight old projects must not repopulate after reset")
        XCTAssertNil(store.preferences, "in-flight old preferences must not repopulate after reset")
        XCTAssertEqual(store.unreadCount, 0, "in-flight old unread count must not overwrite reset badge")
        XCTAssertTrue(store.unreadByProject.isEmpty)
        let values = await recorder.values
        XCTAssertEqual(values.last, 0)
    }

    func testStaleExternalWritesDroppedAfterReset() async {
        let store = PreferencesStore()
        let recorder = BadgeRecorder()
        store.badgeSetter = { n in await recorder.record(n) }

        let oldGen = store.generation
        store.reset()
        XCTAssertNotEqual(oldGen, store.generation)

        // Late responses from InboxView or ProjectsView carrying oldGen must be ignored.
        store.setUnread(42, ifGeneration: oldGen)
        store.replace(Project(id: "prj_stale", name: "Stale", slug: "stale", icon: ""), ifGeneration: oldGen)
        await store.badgeTask?.value

        XCTAssertEqual(store.unreadCount, 0)
        XCTAssertTrue(store.projects.isEmpty)
        let values = await recorder.values
        XCTAssertEqual(values.last, 0)

        // Current generation writes still apply normally.
        let curGen = store.generation
        store.setUnread(3, ifGeneration: curGen)
        store.replace(Project(id: "prj_new", name: "New", slug: "new", icon: ""), ifGeneration: curGen)
        await store.badgeTask?.value
        XCTAssertEqual(store.unreadCount, 3)
        XCTAssertEqual(store.projects.map(\.id), ["prj_new"])

        // Passing an expired expectedGeneration to refreshUnread drops the call
        // before sending a request or mutating the current pairing's badge.
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [StubProtocol.self]
        nonisolated(unsafe) var hitCount = 0
        StubProtocol.handler = { _ in
            hitCount += 1
            return (200, Data(#"{"unread_count":99,"by_project":{"prj_old":99}}"#.utf8))
        }
        let staleClient = APIClient(baseURL: URL(string: "https://old.boop.test")!, credential: "boop_dev_old", session: URLSession(configuration: cfg))
        await store.refreshUnread(staleClient, expectedGeneration: oldGen)
        await store.badgeTask?.value
        XCTAssertEqual(hitCount, 0)
        XCTAssertEqual(store.unreadCount, 3)

        // InboxModel drops results if the pairing generation changes mid-flight.
        let model = InboxModel()
        StubProtocol.handler = { _ in
            return (200, Data(#"{"events":[{"id":"evt_old","project_id":"prj_old","title":"Old","level":"info","occurred_at":"2026-11-26T10:00:00Z","created_at":"2026-11-26T10:00:00Z"}],"unread_count":5}"#.utf8))
        }
        var currentGen = 1
        let startGen = currentGen
        let unread = await model.refresh(staleClient, isCurrentPairing: {
            if currentGen == startGen {
                currentGen = 2 // simulate pairing reset before completion
                return true
            }
            return false
        })
        XCTAssertNil(unread)
        XCTAssertTrue(model.events.isEmpty)
    }
}

final class ISO8601ThreadSafetyTests: XCTestCase {
    func testParsesNanosecondsAndOffsets() {
        let ms = ISO8601.parse("2026-11-26T08:00:00.123Z")
        XCTAssertNotNil(ms)
        XCTAssertEqual(ISO8601.parse("2026-11-26T08:00:00.123456789Z"), ms)
        XCTAssertEqual(ISO8601.parse("2026-11-26T08:00:00Z"), ISO8601.parse("2026-11-26T09:00:00+01:00"))
        XCTAssertEqual(ISO8601.parse("2026-11-26T09:00:00.123+01:00"), ms)
        XCTAssertNil(ISO8601.parse("not a date"))
    }

    func testFormatsUTCWithMilliseconds() {
        let d = ISO8601.parse("2026-11-26T08:00:00.250Z")!
        XCTAssertEqual(ISO8601.format(d), "2026-11-26T08:00:00.250Z")
        XCTAssertEqual(ISO8601.formatPlain(d), "2026-11-26T08:00:00Z")
        XCTAssertEqual(ISO8601.parse(ISO8601.format(d)), d)
    }

    func testConcurrentUseGivesStableResults() {
        let inputs = (0..<64).map { String(format: "2026-11-%02dT%02d:%02d:07.%09dZ", 1 + $0 % 28, $0 % 24, $0 % 60, $0 * 1_000_003) }
        let expected = inputs.map { ISO8601.parse($0) }
        nonisolated(unsafe) var mismatches = 0
        let lock = NSLock()
        DispatchQueue.concurrentPerform(iterations: 2_000) { i in
            let k = i % inputs.count
            let d = ISO8601.parse(inputs[k])
            let round = d.map(ISO8601.format).flatMap(ISO8601.parse)
            if d != expected[k] || round != expected[k] {
                lock.lock(); mismatches += 1; lock.unlock()
            }
        }
        XCTAssertEqual(mismatches, 0)
        XCTAssertTrue(expected.allSatisfy { $0 != nil })
    }
}

final class EventEqualityTests: XCTestCase {
    private func event(_ extra: String) throws -> Event {
        let json = #"{"id":"evt_1","project_id":"prj_1","title":"Hi","level":"info","occurred_at":"2026-08-28T12:51:44Z","created_at":"2026-08-28T12:51:44Z""# + extra + "}"
        return try APIClient.decoder.decode(Event.self, from: Data(json.utf8))
    }

    func testRowFieldsTakePartInEquality() throws {
        let base = try event("")
        XCTAssertEqual(base, try event(""))
        XCTAssertNotEqual(base, try event(#","tags":{"env":"prod"}"#))
        XCTAssertNotEqual(base, try event(##","project_color":"#4a90e2""##))
        XCTAssertNotEqual(base, try event(#","project_icon":"circle:mint""#))
        XCTAssertNotEqual(base, try event(#","suppressed_reason":"cooldown""#))
        XCTAssertNotEqual(base, try event(#","group":{"count":3,"first_seen":"2026-08-28T09:31:00Z","last_seen":"2026-08-28T10:42:00Z"}"#))
        XCTAssertNotEqual(try event(#","project_name":"B""#), base)
    }

    func testHashStaysOnID() throws {
        XCTAssertEqual(try event("").hashValue, try event(#","tags":{"env":"prod"}"#).hashValue)
    }
}
