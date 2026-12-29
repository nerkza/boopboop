import XCTest
import SwiftUI
@testable import Boop

/// v2.1: group keys, level lists, by_level counts, project logos, title clean-up and surfaces.
final class V21DecodingTests: XCTestCase {
    private func event(_ extra: String) throws -> Event {
        let json = #"{"id":"evt_1","project_id":"prj_1","project_name":"PetrolPal","project_slug":"petrolpal","title":"New sign-up","level":"info","occurred_at":"2026-12-12T10:00:00Z","created_at":"2026-12-12T10:00:00Z","read":false"# + extra + "}"
        return try APIClient.decoder.decode(Event.self, from: Data(json.utf8))
    }

    func testDecodesV21Fields() throws {
        let e = try event(#","fingerprint":"signup-1765","group_key":"signups","project_logo_version":"a1b2c3d4e5f60718","group":{"count":5,"first_seen":"2026-12-12T08:00:00Z","last_seen":"2026-12-12T10:00:00Z","unread":2}"#)
        XCTAssertEqual(e.groupKey, "signups")
        XCTAssertEqual(e.projectLogoVersion, "a1b2c3d4e5f60718")
        XCTAssertEqual(e.group?.unread, 2)
        XCTAssertEqual(e.drillDown, .groupKey("signups"))
        XCTAssertTrue(e.isUnread)
    }

    func testDecodesV20EventWithoutNewFields() throws {
        let e = try event(#","fingerprint":"fp-1","group":{"count":3,"first_seen":"2026-12-12T08:00:00Z","last_seen":"2026-12-12T10:00:00Z"}"#)
        XCTAssertEqual(e.groupKey, "")
        XCTAssertEqual(e.projectLogoVersion, "")
        XCTAssertNil(e.group?.unread)
        XCTAssertEqual(e.drillDown, .fingerprint("fp-1"), "a v2.0 server groups and drills down by fingerprint")
        XCTAssertTrue(e.isUnread, "without group.unread the row's own read state counts")
    }

    func testGroupedRowIsUnreadOnlyWhileAnOccurrenceIsUnread() throws {
        var e = try event(#","group_key":"g","group":{"count":4,"first_seen":"2026-12-12T08:00:00Z","last_seen":"2026-12-12T10:00:00Z","unread":0}"#)
        XCTAssertFalse(e.isUnread, "head unread but group.unread 0: the server says the group is read")
        e.group?.unread = 1
        e.read = true
        XCTAssertTrue(e.isUnread)
    }

    func testProjectLogoVersion() throws {
        let with = try APIClient.decoder.decode(Project.self, from: Data(#"{"id":"prj_1","name":"A","slug":"a","icon":"","logo_version":"v1"}"#.utf8))
        XCTAssertEqual(with.logoVersion, "v1")
        let without = try APIClient.decoder.decode(Project.self, from: Data(#"{"id":"prj_1","name":"A","slug":"a","icon":""}"#.utf8))
        XCTAssertEqual(without.logoVersion, "")
    }

    func testUnreadCountsByLevel() throws {
        let v21 = try APIClient.decoder.decode(APIClient.UnreadCounts.self, from: Data(#"{"unread_count":7,"by_project":{},"by_level":{"critical":1,"error":0,"warning":0,"success":1,"info":5}}"#.utf8))
        XCTAssertEqual(v21.byLevel?[.critical], 1)
        XCTAssertEqual(v21.byLevel?[.info], 5)
        XCTAssertEqual(v21.byLevel?.count, 5)
        let partial = try APIClient.decoder.decode(APIClient.UnreadCounts.self, from: Data(#"{"unread_count":1,"by_level":{"error":1}}"#.utf8))
        XCTAssertEqual(partial.byLevel?[.warning], 0, "missing keys count as zero")
        let v20 = try APIClient.decoder.decode(APIClient.UnreadCounts.self, from: Data(#"{"unread_count":7,"by_project":{"prj_1":7}}"#.utf8))
        XCTAssertNil(v20.byLevel)
    }
}

@MainActor
final class OldServerRuleTests: XCTestCase {
    private func counts(_ json: String) throws -> APIClient.UnreadCounts {
        try APIClient.decoder.decode(APIClient.UnreadCounts.self, from: Data(json.utf8))
    }

    func testByLevelMarksAV21Server() throws {
        let store = PreferencesStore()
        store.badgeSetter = { _ in }
        XCTAssertFalse(store.supportsV21, "unknown until the server answers: treated as v2.0")
        store.apply(try counts(#"{"unread_count":2,"by_project":{"p":2},"by_level":{"error":2}}"#))
        XCTAssertTrue(store.supportsV21)
        XCTAssertEqual(store.unreadByLevel[.error], 2)
        XCTAssertEqual(store.unreadCount, 2)

        store.apply(try counts(#"{"unread_count":2,"by_project":{"p":2}}"#))
        XCTAssertFalse(store.supportsV21, "a reply without by_level is a v2.0 server")
        XCTAssertTrue(store.unreadByLevel.isEmpty)
    }

    func testResetForgetsTheServerVersion() throws {
        let store = PreferencesStore()
        store.badgeSetter = { _ in }
        store.apply(try counts(#"{"unread_count":1,"by_level":{"info":1}}"#))
        store.reset()
        XCTAssertFalse(store.supportsV21)
        XCTAssertTrue(store.unreadByLevel.isEmpty)
    }

    func testLevelFilterIsSingleSelectOnAV20Server() {
        let m = InboxModel()
        m.toggleLevel(.error, multiSelect: false)
        m.toggleLevel(.critical, multiSelect: false)
        XCTAssertEqual(m.levels, [.critical])
        m.toggleLevel(.critical, multiSelect: false)
        XCTAssertEqual(m.levels, [])

        m.toggleLevel(.error, multiSelect: true)
        m.toggleLevel(.critical, multiSelect: true)
        XCTAssertEqual(m.levels, [.error, .critical])
        XCTAssertEqual(m.query.items.first { $0.name == "level" }?.value, "error,critical")
        m.toggleLevel(.error, multiSelect: true)
        XCTAssertEqual(m.levels, [.critical])
    }

    func testGroupReadAndRestore() {
        let m = InboxModel()
        let g = GroupInfo(count: 5, firstSeen: .now, lastSeen: .now, unread: 3)
        m.events = [Event(id: "evt_1", projectID: "p", projectName: "P", level: .info, title: "t", occurredAt: .now, createdAt: .now,
                          group: g, read: false, groupKey: "signups")]
        let before = m.setGroupRead("evt_1")
        XCTAssertFalse(m.events[0].isUnread)
        XCTAssertEqual(m.events[0].group?.unread, 0)
        m.restore(before!)
        XCTAssertEqual(m.events[0].group?.unread, 3)
        XCTAssertTrue(m.events[0].isUnread)
    }

    func testSingleReadMovesTheGroupCount() {
        let m = InboxModel()
        m.events = [Event(id: "evt_1", projectID: "p", projectName: "P", level: .info, title: "t", occurredAt: .now, createdAt: .now,
                          group: GroupInfo(count: 5, firstSeen: .now, lastSeen: .now, unread: 1), read: false)]
        m.setRead("evt_1", true)
        XCTAssertEqual(m.events[0].group?.unread, 0)
        m.setRead("evt_1", true)
        XCTAssertEqual(m.events[0].group?.unread, 0, "a repeat does not count twice")
        m.setRead("evt_1", false)
        XCTAssertEqual(m.events[0].group?.unread, 1)
    }

    /// Round 2 finding 1: "Unsilence & Push" on an older, read occurrence (opened
    /// from the group view) sends that event back; the group count must not move.
    func testOlderOccurrenceChangeLeavesTheGroupCountAlone() {
        let m = InboxModel()
        m.events = [Event(id: "evt_head", projectID: "p", projectName: "P", level: .info, title: "t", occurredAt: .now, createdAt: .now,
                          group: GroupInfo(count: 3, firstSeen: .now, lastSeen: .now, unread: 1), read: false, groupKey: "signups")]
        let older = Event(id: "evt_old", projectID: "p", projectName: "P", level: .info, title: "t", occurredAt: .now, createdAt: .now,
                          read: true, groupKey: "signups")
        m.replace(older)
        m.replace(older)
        XCTAssertEqual(m.events[0].group?.unread, 1)
        XCTAssertTrue(m.events[0].isUnread)
    }

    /// The group view hands back the server's grouped row after each reload.
    func testFreshGroupRowReplacesOnlyItsOwnRow() {
        let m = InboxModel()
        func row(_ id: String, _ key: String, unread: Int) -> Event {
            Event(id: id, projectID: "p", projectName: "P", level: .info, title: "t", occurredAt: .now, createdAt: .now,
                  group: GroupInfo(count: 3, firstSeen: .now, lastSeen: .now, unread: unread), read: true, groupKey: key)
        }
        m.events = [row("evt_head", "signups", unread: 0), row("evt_deploy", "deploys", unread: 1)]
        m.replaceGroupRow(row("evt_new_head", "signups", unread: 1))
        XCTAssertEqual(m.events.map(\.id), ["evt_new_head", "evt_deploy"])
        XCTAssertTrue(m.events[0].isUnread)
        m.replaceGroupRow(row("evt_new_head", "signups", unread: 0))
        XCTAssertFalse(m.events[0].isUnread)
        XCTAssertEqual(m.events[1].group?.unread, 1, "another group does not move")
        var ungrouped = row("evt_x", "signups", unread: 5)
        ungrouped.group = nil
        m.replaceGroupRow(ungrouped)
        XCTAssertEqual(m.events[0].id, "evt_new_head", "a row without group info is ignored")
    }
}

/// Round 2 finding 2: after "Mark unread" by swipe and a new read of the same
/// occurrence, each reload takes the read state and counts from the server.
@MainActor
final class GroupReloadTests: XCTestCase {
    func testEachReloadTakesTheServerReadState() async throws {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [StubProtocol.self]
        let client = APIClient(baseURL: URL(string: "https://boop.test")!, credential: "boop_dev_secret", session: URLSession(configuration: cfg))
        let route = GroupRoute(event: Event(id: "evt_1", projectID: "prj_1", projectName: "P", level: .info, title: "t",
                                            occurredAt: .now, createdAt: .now, groupKey: "signups"))
        func page(read: Bool, unread: Int) -> String {
            let e = #"{"id":"evt_1","project_id":"prj_1","project_name":"P","project_slug":"p","title":"t","level":"info","occurred_at":"2026-12-12T10:00:00Z","created_at":"2026-12-12T10:00:00Z","group_key":"signups","read":"# + (read ? "true" : "false")
            return #"{"events":["# + e + #","group":{"count":2,"first_seen":"2026-12-12T08:00:00Z","last_seen":"2026-12-12T10:00:00Z","unread":"# + String(unread) + "}}],\"next_cursor\":null}"
        }
        func serve(read: Bool, unread: Int) {
            let body = Data(page(read: read, unread: unread).utf8)
            StubProtocol.handler = { _ in (200, body) }
        }
        let m = GroupModel()
        serve(read: true, unread: 1)
        await m.refresh(client, route: route)
        XCTAssertEqual(m.head?.group?.unread, 1)
        XCTAssertTrue(m.events[0].read)

        serve(read: false, unread: 2)   // "Mark unread" by swipe in the inbox
        await m.refresh(client, route: route)
        XCTAssertEqual(m.head?.group?.unread, 2)
        XCTAssertFalse(m.events[0].read)

        serve(read: true, unread: 1)    // the same occurrence read again
        await m.refresh(client, route: route)
        XCTAssertEqual(m.head?.group?.unread, 1)
        XCTAssertTrue(m.events[0].read)
    }
}

final class V21QueryTests: XCTestCase {
    func testLevelListQuery() {
        XCTAssertNil(Level.queryValue([]))
        XCTAssertEqual(Level.queryValue([.critical, .error]), "error,critical", "fixed order, whatever the tap order")
        XCTAssertEqual(Level.queryValue([.info]), "info")
        let items = APIClient.EventQuery(project: "prj_1", levels: [.warning, .error], groupKey: "signups").items
        XCTAssertEqual(items.first { $0.name == "level" }?.value, "warning,error")
        XCTAssertEqual(items.first { $0.name == "group_key" }?.value, "signups")
    }

    func testGroupRouteUsesGroupKeyElseFingerprint() {
        let v21 = Event(id: "e", projectID: "prj_1", projectName: "P", level: .info, title: "t", fingerprint: "fp", occurredAt: .now, createdAt: .now, groupKey: "signups")
        let q1 = GroupRoute(event: v21).query().items
        XCTAssertEqual(q1.first { $0.name == "group_key" }?.value, "signups")
        XCTAssertNil(q1.first { $0.name == "fingerprint" })
        XCTAssertEqual(q1.first { $0.name == "project" }?.value, "prj_1")

        let v20 = Event(id: "e", projectID: "prj_1", projectName: "P", level: .info, title: "t", fingerprint: "fp", occurredAt: .now, createdAt: .now)
        let q2 = GroupRoute(event: v20).query(grouped: true, limit: 1).items
        XCTAssertEqual(q2.first { $0.name == "fingerprint" }?.value, "fp")
        XCTAssertNil(q2.first { $0.name == "group_key" })
        XCTAssertEqual(q2.first { $0.name == "grouped" }?.value, "true")
    }

    func testReadAllFilterEncoding() throws {
        func json(_ f: APIClient.ReadAllFilter) throws -> [String: String] {
            try XCTUnwrap(JSONSerialization.jsonObject(with: JSONEncoder().encode(f)) as? [String: String])
        }
        XCTAssertEqual(try json(.init(projectID: "prj_1", groupKey: "signups")), ["project_id": "prj_1", "group_key": "signups"])
        XCTAssertEqual(try json(.init(levels: [.critical, .error])), ["level": "error,critical"])
        XCTAssertEqual(try json(.init()), [:])
    }
}

final class V21ClientTests: XCTestCase {
    var client: APIClient!

    override func setUp() {
        let cfg = URLSessionConfiguration.ephemeral
        cfg.protocolClasses = [StubProtocol.self]
        client = APIClient(baseURL: URL(string: "https://boop.test")!, credential: "boop_dev_secret", session: URLSession(configuration: cfg))
    }

    private static func body(_ r: URLRequest?) -> Data? {
        if let b = r?.httpBody { return b }
        guard let s = r?.httpBodyStream else { return nil }
        s.open(); defer { s.close() }
        var d = Data(); var buf = [UInt8](repeating: 0, count: 4096)
        while s.hasBytesAvailable { let n = s.read(&buf, maxLength: buf.count); if n <= 0 { break }; d.append(buf, count: n) }
        return d
    }

    func testGroupReadAll() async throws {
        nonisolated(unsafe) var captured: URLRequest?
        StubProtocol.handler = { req in captured = req; return (200, Data(#"{"updated":5,"unread_count":2}"#.utf8)) }
        let r = try await client.readAll(.init(projectID: "prj_1", groupKey: "signups"))
        XCTAssertEqual(r.updated, 5)
        XCTAssertEqual(captured?.url?.path(), "/api/v1/events/read-all")
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: XCTUnwrap(Self.body(captured))) as? [String: Any])
        XCTAssertEqual(body["group_key"] as? String, "signups")
        XCTAssertEqual(body["project_id"] as? String, "prj_1")
        XCTAssertNil(body["level"])
    }

    func testLogoEndpoints() async throws {
        nonisolated(unsafe) var captured: [URLRequest] = []
        let project = #"{"id":"prj_1","name":"PetrolPal","slug":"petrolpal","icon":"","logo_version":"abc123"}"#
        StubProtocol.handler = { req in
            captured.append(req)
            if req.httpMethod == "GET" { return (200, Data([0x89, 0x50, 0x4E, 0x47])) }
            return (200, Data(project.utf8))
        }
        let png = Data([0x89, 0x50, 0x4E, 0x47, 1, 2, 3])
        let p = try await client.setProjectLogo(id: "prj_1", data: png, contentType: "image/png")
        XCTAssertEqual(p.logoVersion, "abc123")
        XCTAssertEqual(captured[0].httpMethod, "PUT")
        XCTAssertEqual(captured[0].url?.path(), "/api/v1/projects/prj_1/logo")
        XCTAssertEqual(captured[0].value(forHTTPHeaderField: "Content-Type"), "image/png")
        XCTAssertEqual(Self.body(captured[0]), png, "the raw image bytes, not JSON")

        let bytes = try await client.projectLogo(id: "prj_1", version: "abc123")
        XCTAssertEqual(bytes.count, 4)
        XCTAssertEqual(URLComponents(url: try XCTUnwrap(captured[1].url), resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "v" }?.value, "abc123")
        XCTAssertEqual(captured[1].value(forHTTPHeaderField: "Authorization"), "Bearer boop_dev_secret")

        _ = try await client.deleteProjectLogo(id: "prj_1")
        XCTAssertEqual(captured[2].httpMethod, "DELETE")
    }

    func testLogoErrorsSurface() async {
        StubProtocol.handler = { _ in (413, Data(#"{"error":"too_large","message":"logo is larger than 512 KiB"}"#.utf8)) }
        do {
            _ = try await client.setProjectLogo(id: "prj_1", data: Data([1]), contentType: "image/png")
            XCTFail("expected an error")
        } catch let e as APIError {
            XCTAssertEqual(e.status, 413)
            XCTAssertEqual(e.message, "logo is larger than 512 KiB")
        } catch {
            XCTFail("unexpected \(error)")
        }
    }
}

final class TitleCleanerTests: XCTestCase {
    func clean(_ t: String, _ name: String, _ slug: String = "") -> String { TitleCleaner.clean(t, projectName: name, projectSlug: slug) }

    func testRemovesProjectPrefix() {
        XCTAssertEqual(clean("Budgitrack · New subscriber", "Budgitrack"), "New subscriber")
        XCTAssertEqual(clean("PetrolPal website is down", "PetrolPal"), "Website is down")
        XCTAssertEqual(clean("PetrolPal: fuel sync needs attention", "PetrolPal"), "Fuel sync needs attention")
        XCTAssertEqual(clean("Mission Control - disk pressure", "Mission Control"), "Disk pressure")
        XCTAssertEqual(clean("petrolpal · deploy done", "PetrolPal"), "Deploy done", "case-insensitive")
        XCTAssertEqual(clean("mission-control: OS disk pressure", "Mission Control", "mission-control"), "OS disk pressure", "slug works too")
    }

    func testKeepsTitlesWithoutAPrefix() {
        XCTAssertEqual(clean("KeyError", "Uini"), "KeyError")
        XCTAssertEqual(clean("PetrolPalace opened", "PetrolPal"), "PetrolPalace opened", "the name must end at a word boundary")
        XCTAssertEqual(clean("New sign-up", ""), "New sign-up")
    }

    func testNeverEmpty() {
        XCTAssertEqual(clean("PetrolPal", "PetrolPal"), "PetrolPal")
        XCTAssertEqual(clean("PetrolPal · ", "PetrolPal"), "PetrolPal ·")
        XCTAssertEqual(clean("PetrolPal   ", "PetrolPal"), "PetrolPal")
    }

    func testCapitalisation() {
        XCTAssertEqual(clean("PetrolPal iOS build failed", "PetrolPal"), "iOS build failed", "mixed-case words stay as written")
        XCTAssertEqual(clean("PetrolPal · 3 new sign-ups", "PetrolPal"), "3 new sign-ups")
    }
}

final class SurfaceAndMetaTests: XCTestCase {
    private func e(tags: [String: String] = [:], source: String = "", name: String = "PetrolPal") -> Event {
        Event(id: "e", projectID: "p", projectName: name, source: source, level: .info, title: "t", occurredAt: .now, createdAt: .now, tags: tags)
    }

    func testSurfaceLabels() {
        XCTAssertEqual(SurfaceLabel.from("web"), SurfaceLabel(label: "Web", symbol: "globe"))
        XCTAssertEqual(SurfaceLabel.from("ios")?.label, "iOS app")
        XCTAssertEqual(SurfaceLabel.from("Android")?.label, "Android app")
        XCTAssertEqual(SurfaceLabel.from("mobile")?.label, "Mobile app")
        XCTAssertNil(SurfaceLabel.from("unknown"))
        XCTAssertNil(SurfaceLabel.from("desktop"))
    }

    func testRowTagsPutProviderFirstAndHideAKnownSurface() {
        let ev = e(tags: ["surface": "ios", "provider": "google", "env": "prod"])
        XCTAssertEqual(ev.surface?.label, "iOS app")
        XCTAssertEqual(ev.rowTags.map(\.key), ["provider", "env"])
        let unknown = e(tags: ["surface": "unknown"])
        XCTAssertNil(unknown.surface)
        XCTAssertEqual(unknown.rowTags.map(\.key), ["surface"], "an unknown surface stays a normal tag")
    }

    func testSourceOnlyWhenItAddsInformation() {
        XCTAssertNil(e(source: "petrolpal").metaSource)
        XCTAssertNil(e(source: "mission-control", name: "Mission Control").metaSource)
        XCTAssertNil(e(source: "").metaSource)
        XCTAssertEqual(e(source: "play-console").metaSource, "play-console")
    }
}

@MainActor
final class LogoCacheTests: XCTestCase {
    func testKeysAndFileNames() {
        XCTAssertEqual(ProjectLogoCache.key(projectID: "prj_1", version: "abc"), "prj_1@abc")
        XCTAssertNotEqual(ProjectLogoCache.key(projectID: "prj_1", version: "abc"), ProjectLogoCache.key(projectID: "prj_1", version: "abd"))
        XCTAssertEqual(ProjectLogoCache.fileName(projectID: "prj_1", version: "abc"), "prj_1-abc.img")
        XCTAssertEqual(ProjectLogoCache.fileName(projectID: "../prj", version: "a/b"), "prj-ab.img", "no path characters reach the disk")
    }

    func testStoreThenHitAndEmptyVersionMisses() throws {
        let dir = FileManager.default.temporaryDirectory.appending(path: "logo-tests-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: dir) }
        let cache = ProjectLogoCache(directory: dir)
        let png = try XCTUnwrap(UIGraphicsImageRenderer(size: CGSize(width: 4, height: 4)).image { ctx in
            UIColor.red.setFill(); ctx.fill(CGRect(x: 0, y: 0, width: 4, height: 4))
        }.pngData())
        XCTAssertNil(cache.cached(projectID: "prj_1", version: "v1"))
        cache.store(png, projectID: "prj_1", version: "v1")
        XCTAssertNotNil(cache.cached(projectID: "prj_1", version: "v1"))
        XCTAssertNil(cache.cached(projectID: "prj_1", version: "v2"), "a new version is a new key")
        XCTAssertNil(cache.cached(projectID: "prj_1", version: ""))
    }

    func testEncoderCropsScalesAndStaysUnderTheLimit() throws {
        let image = UIGraphicsImageRenderer(size: CGSize(width: 1200, height: 800), format: {
            let f = UIGraphicsImageRendererFormat(); f.scale = 1; return f
        }()).image { ctx in
            UIColor.blue.setFill(); ctx.fill(CGRect(x: 0, y: 0, width: 1200, height: 800))
            UIColor.yellow.setFill(); ctx.fill(CGRect(x: 500, y: 300, width: 200, height: 200))
        }
        XCTAssertEqual(LogoEncoder.centreSquare(CGSize(width: 1200, height: 800)), CGRect(x: 200, y: 0, width: 800, height: 800))
        let out = try XCTUnwrap(LogoEncoder.encode(image))
        XCTAssertLessThanOrEqual(out.data.count, LogoEncoder.maxBytes)
        let decoded = try XCTUnwrap(UIImage(data: out.data))
        XCTAssertEqual(decoded.size.width * decoded.scale, 512)
        XCTAssertEqual(decoded.size.height * decoded.scale, 512)
        XCTAssertTrue(["image/png", "image/jpeg"].contains(out.contentType))
    }

    func testGlyphMarkContrast() {
        let env = EnvironmentValues()
        XCTAssertEqual(LevelGlyph.mark(on: Color(hex: 0xFFB224).resolve(in: env)), Color(hex: 0x14151F), "dark mark on amber")
        XCTAssertEqual(LevelGlyph.mark(on: Color(hex: 0xD93A3A).resolve(in: env)), .white, "white mark on red")
    }
}
