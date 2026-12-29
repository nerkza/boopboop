import XCTest
@testable import Boop

/// Intercepts URLSession traffic so the client can be tested without a server.
final class StubProtocol: URLProtocol {
    nonisolated(unsafe) static var handler: ((URLRequest) -> (Int, Data))?

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func startLoading() {
        guard let handler = Self.handler else { return }
        let (status, data) = handler(request)
        let resp = HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: ["Content-Type": "application/json"])!
        client?.urlProtocol(self, didReceive: resp, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: data)
        client?.urlProtocolDidFinishLoading(self)
    }
    override func stopLoading() {}
}

final class APIClientTests: XCTestCase {
    var client: APIClient!

    override func setUp() {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [StubProtocol.self]
        client = APIClient(baseURL: URL(string: "https://boop.test")!, credential: "boop_dev_secret", session: URLSession(configuration: cfg))
    }

    func testEventsSendsBearerAndQuery() async throws {
        nonisolated(unsafe) var captured: URLRequest?
        StubProtocol.handler = { req in
            captured = req
            return (200, Data(#"{"events":[],"next_cursor":"evt_9"}"#.utf8))
        }
        let page = try await client.events(project: "prj_1", level: .error, before: "evt_5", limit: 20)
        XCTAssertEqual(page.nextCursor, "evt_9")
        XCTAssertEqual(captured?.value(forHTTPHeaderField: "Authorization"), "Bearer boop_dev_secret")
        let q = URLComponents(url: captured!.url!, resolvingAgainstBaseURL: false)!.queryItems!
        XCTAssertEqual(q.first { $0.name == "project" }?.value, "prj_1")
        XCTAssertEqual(q.first { $0.name == "level" }?.value, "error")
        XCTAssertEqual(q.first { $0.name == "before" }?.value, "evt_5")
        XCTAssertEqual(q.first { $0.name == "limit" }?.value, "20")
        XCTAssertEqual(captured?.url?.path(), "/api/v1/events")
    }

    func testPairingExchangeIsUnauthenticatedAndPostsJSON() async throws {
        nonisolated(unsafe) var captured: URLRequest?
        StubProtocol.handler = { req in
            captured = req
            return (201, Data(#"{"device":{"id":"dev_1","name":"Phone","push_registered":false,"platform":"ios","app_bundle_id":"","last_seen_at":null,"created_at":"2026-08-28T12:00:00Z"},"credential":"boop_dev_new"}"#.utf8))
        }
        let r = try await client.exchangePairing(token: "pair_x", name: "Phone")
        XCTAssertEqual(r.credential, "boop_dev_new")
        XCTAssertEqual(r.device.id, "dev_1")
        XCTAssertNil(captured?.value(forHTTPHeaderField: "Authorization"))
        XCTAssertEqual(captured?.httpMethod, "POST")
        let body = try XCTUnwrap(captured?.httpBody ?? captured?.httpBodyStream.map { s in
            s.open(); defer { s.close() }
            var d = Data(); var buf = [UInt8](repeating: 0, count: 1024)
            while s.hasBytesAvailable { let n = s.read(&buf, maxLength: 1024); if n > 0 { d.append(buf, count: n) } else { break } }
            return d
        })
        let dict = try JSONSerialization.jsonObject(with: body) as? [String: String]
        XCTAssertEqual(dict?["token"], "pair_x")
        XCTAssertEqual(dict?["platform"], "ios")
    }

    func testErrorsSurfaceServerMessage() async {
        StubProtocol.handler = { _ in (401, Data(#"{"error":"unauthorized","message":"invalid device credential"}"#.utf8)) }
        do {
            _ = try await client.event(id: "evt_1")
            XCTFail("expected error")
        } catch let e as APIError {
            XCTAssertTrue(e.isUnauthorized)
            XCTAssertEqual(e.message, "invalid device credential")
        } catch {
            XCTFail("wrong error type \(error)")
        }
    }

    // MARK: v2 endpoints

    private func capture(_ body: String, status: Int = 200) -> () -> URLRequest? {
        nonisolated(unsafe) var captured: URLRequest?
        StubProtocol.handler = { req in
            captured = req
            return (status, Data(body.utf8))
        }
        return { captured }
    }

    private func bodyJSON(_ req: URLRequest?) throws -> [String: Any] {
        let data = try XCTUnwrap(req?.httpBody ?? req?.httpBodyStream.map { s in
            s.open(); defer { s.close() }
            var d = Data(); var buf = [UInt8](repeating: 0, count: 1024)
            while s.hasBytesAvailable { let n = s.read(&buf, maxLength: 1024); if n > 0 { d.append(buf, count: n) } else { break } }
            return d
        })
        return try XCTUnwrap(JSONSerialization.jsonObject(with: data) as? [String: Any])
    }

    func testEventQueryBuildsSearchTagsAndUnread() async throws {
        let req = capture(#"{"events":[],"unread_count":3}"#)
        var q = APIClient.EventQuery()
        q.project = "prj_1"
        q.source = "sentry"
        q.type = "error"
        q.tags = ["env=prod", "region"]
        q.unread = true
        q.query = "  timeout  "
        q.grouped = true
        q.limit = 25
        let page = try await client.events(q)
        XCTAssertEqual(page.unreadCount, 3)
        let items = URLComponents(url: try XCTUnwrap(req()?.url), resolvingAgainstBaseURL: false)!.queryItems!
        XCTAssertEqual(items.filter { $0.name == "tag" }.map { $0.value }, ["env=prod", "region"])
        XCTAssertEqual(items.first { $0.name == "q" }?.value, "timeout")
        XCTAssertEqual(items.first { $0.name == "unread" }?.value, "true")
        XCTAssertEqual(items.first { $0.name == "source" }?.value, "sentry")
        XCTAssertEqual(items.first { $0.name == "type" }?.value, "error")
        XCTAssertEqual(items.first { $0.name == "grouped" }?.value, "true")
        XCTAssertEqual(items.first { $0.name == "limit" }?.value, "25")
    }

    func testEventQueryOmitsEmptyValues() {
        let items = APIClient.EventQuery(project: "", query: "   ").items
        XCTAssertEqual(items.map { $0.name }, ["limit"])
        XCTAssertEqual(APIClient.EventQuery(unread: false).items.first { $0.name == "unread" }?.value, "false")
    }

    func testMarkReadAndReadAll() async throws {
        let event = #"{"id":"evt_1","project_id":"p","title":"t","level":"info","occurred_at":"2026-11-26T10:00:00Z","created_at":"2026-11-26T10:00:00Z","read":true}"#
        var req = capture(#"{"event":\#(event),"unread_count":4}"#)
        let r = try await client.markRead(id: "evt_1")
        XCTAssertEqual(r.unreadCount, 4)
        XCTAssertTrue(r.event.read)
        XCTAssertEqual(req()?.httpMethod, "POST")
        XCTAssertEqual(req()?.url?.path(), "/api/v1/events/evt_1/read")

        req = capture(#"{"updated":9,"unread_count":0}"#)
        let all = try await client.readAll(.init(projectID: "prj_1", levels: [.error]))
        XCTAssertEqual(all.updated, 9)
        XCTAssertEqual(req()?.url?.path(), "/api/v1/events/read-all")
        let body = try bodyJSON(req())
        XCTAssertEqual(body["project_id"] as? String, "prj_1")
        XCTAssertEqual(body["level"] as? String, "error")
        XCTAssertNil(body["before"])
    }

    func testUnreadCountDecodes() async throws {
        _ = capture(#"{"unread_count":5,"by_project":{"prj_1":3,"prj_2":2}}"#)
        let u = try await client.unreadCount()
        XCTAssertEqual(u.unreadCount, 5)
        XCTAssertEqual(u.byProject["prj_1"], 3)
    }

    func testSilencesListCreateDelete() async throws {
        var req = capture(#"{"silences":[],"fields":[],"match_modes":[],"silenced_events":0}"#)
        _ = try await client.silences(includeExpired: true)
        XCTAssertEqual(URLComponents(url: try XCTUnwrap(req()?.url), resolvingAgainstBaseURL: false)?.queryItems?.first?.value, "true")

        req = capture(#"{"id":"sil_1","field":"tag","value":"env=prod","match_mode":"exact","note":"","active":true,"created_at":"2026-11-26T10:00:00Z"}"#, status: 201)
        let s = try await client.createSilence(SilenceInput(projectID: "prj_1", field: .tag, value: "env=prod", matchMode: .exact, durationSeconds: 900))
        XCTAssertEqual(s.id, "sil_1")
        let body = try bodyJSON(req())
        XCTAssertEqual(body["field"] as? String, "tag")
        XCTAssertEqual(body["duration_seconds"] as? Int, 900)
        XCTAssertEqual(body["project_id"] as? String, "prj_1")
        XCTAssertNil(body["expires_at"])
        XCTAssertNil(body["note"])

        req = capture("", status: 204)
        try await client.deleteSilence(id: "sil_1")
        XCTAssertEqual(req()?.httpMethod, "DELETE")
        XCTAssertEqual(req()?.url?.path(), "/api/v1/silences/sil_1")
    }

    func testPreferencesPatchAndProjects() async throws {
        var req = capture(#"{"quiet_hours":{"enabled":true,"start":"22:00","end":"07:00","timezone":"UTC","bypass_level":""},"default_cooldown_seconds":0,"level_push_config":{},"custom_level_colors":{}}"#)
        let p = try await client.updatePreferences(PreferencesUpdate(quietHours: QuietHours(enabled: true, start: "22:00", end: "07:00", timezone: "UTC", bypassLevel: "")))
        XCTAssertEqual(p.quietHours.bypassLevel, "")
        XCTAssertEqual(req()?.httpMethod, "PATCH")
        let body = try bodyJSON(req())
        XCTAssertEqual(Array(body.keys), ["quiet_hours"])
        XCTAssertEqual((body["quiet_hours"] as? [String: Any])?["bypass_level"] as? String, "")

        req = capture(#"{"projects":[{"id":"prj_1","name":"Uini","slug":"uini","icon":""}]}"#)
        let projects = try await client.projects()
        XCTAssertEqual(projects.map(\.id), ["prj_1"])

        req = capture(#"{"id":"prj_1","name":"Uini","slug":"uini","icon":"","notify":false}"#)
        var u = ProjectUpdate()
        u.notify = false
        let updated = try await client.updateProject(id: "prj_1", u)
        XCTAssertFalse(updated.notify)
        XCTAssertEqual(req()?.url?.path(), "/api/v1/projects/prj_1")
        XCTAssertEqual(try bodyJSON(req())["notify"] as? Bool, false)
    }

    func testTagStylesUpsert() async throws {
        let req = capture(##"{"id":"ts_1","tag_key":"env","tag_value":"prod","color":"#ff0000","label":"","created_at":"x","updated_at":"x"}"##, status: 201)
        let st = try await client.upsertTagStyle(TagStyleInput(tagKey: "env", tagValue: "prod", color: "#ff0000"))
        XCTAssertEqual(st.tagValue, "prod")
        XCTAssertEqual(req()?.httpMethod, "PUT")
        let body = try bodyJSON(req())
        XCTAssertEqual(body["tag_key"] as? String, "env")
        XCTAssertNil(body["label"])
    }
}
