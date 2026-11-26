import XCTest
import SwiftUI
@testable import Boop

final class ModelsV2Tests: XCTestCase {
    let dec = APIClient.decoder

    // MARK: Event

    func testV2EventFieldsDecode() throws {
        let json = """
        {"id":"evt_1","project_id":"prj_1","project_name":"Uini","project_color":"#7c83e8","title":"Hi","level":"error",
         "occurred_at":"2026-11-26T10:00:00Z","created_at":"2026-11-26T10:00:00Z",
         "read":false,"read_at":"","tags":{"env":"prod","region":"eu"},"suppressed_reason":"quiet_hours","silenced":false}
        """
        let e = try dec.decode(Event.self, from: Data(json.utf8))
        XCTAssertEqual(e.projectColor, "#7c83e8")
        XCTAssertFalse(e.read)
        XCTAssertNil(e.readAt)
        XCTAssertEqual(e.tags, ["env": "prod", "region": "eu"])
        XCTAssertEqual(e.sortedTags.map(\.filter), ["env=prod", "region=eu"])
        XCTAssertEqual(e.suppressedReason, "quiet_hours")
        XCTAssertEqual(e.suppressionText, "Arrived during quiet hours, so it was not pushed.")
    }

    func testV13EventWithoutNewFieldsIsReadAndUntagged() throws {
        let json = #"{"id":"evt_2","project_id":"prj_1","title":"Old","level":"info","occurred_at":"2026-08-28T12:51:44Z","created_at":"2026-08-28T12:51:44Z","silenced":true,"data":{"tags":{"env":"staging"}}}"#
        let e = try dec.decode(Event.self, from: Data(json.utf8))
        XCTAssertTrue(e.read, "pre-v2 servers have no read state: treat as read")
        XCTAssertEqual(e.projectColor, "")
        XCTAssertEqual(e.tags, [:])
        XCTAssertEqual(e.suppressedReason, "")
        // Falls back to data.tags for display.
        XCTAssertEqual(e.sortedTags.map(\.filter), ["env=staging"])
        XCTAssertNotNil(e.suppressionText, "silenced events explain why")
    }

    func testEventPageUnreadCountIsOptional() throws {
        let v2 = try dec.decode(EventPage.self, from: Data(#"{"events":[],"unread_count":7}"#.utf8))
        XCTAssertEqual(v2.unreadCount, 7)
        let v1 = try dec.decode(EventPage.self, from: Data(#"{"events":[]}"#.utf8))
        XCTAssertNil(v1.unreadCount)
    }

    // MARK: Project

    func testProjectDecodesFullAndLegacy() throws {
        let full = """
        {"id":"prj_1","name":"Uini","slug":"uini","icon":"circle:mint","notify":false,"min_level":"warning","color":"#112233",
         "tags":["team=web"],"push_sound":"chime","interruption_level":"time-sensitive","cooldown_seconds":300,
         "created_at":"2026-11-26T10:00:00Z","updated_at":"2026-11-26T10:00:00Z"}
        """
        let p = try dec.decode(Project.self, from: Data(full.utf8))
        XCTAssertFalse(p.notify)
        XCTAssertEqual(p.minLevel, .warning)
        XCTAssertEqual(p.color, "#112233")
        XCTAssertEqual(p.tags, ["team=web"])
        XCTAssertEqual(p.pushSound, .chime)
        XCTAssertEqual(p.interruptionLevel, .timeSensitive)
        XCTAssertEqual(p.cooldownSeconds, 300)

        let legacy = try dec.decode(Project.self, from: Data(#"{"id":"prj_2","name":"Old","slug":"old","icon":"","push_sound":"kazoo"}"#.utf8))
        XCTAssertTrue(legacy.notify)
        XCTAssertEqual(legacy.minLevel, .info)
        XCTAssertEqual(legacy.pushSound, .default, "unknown sounds fall back to default")
        XCTAssertEqual(legacy.interruptionLevel, .auto)
        XCTAssertEqual(legacy.tags, [])
    }

    func testProjectUpdateOnlySendsChangedFields() throws {
        let old = Project(id: "p", name: "A", slug: "a", icon: "")
        var new = old
        new.color = "#abcdef"
        new.pushSound = .urgent
        let u = ProjectUpdate(from: old, to: new)
        XCTAssertFalse(u.isEmpty)
        let obj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(u)) as? [String: Any]
        XCTAssertEqual(Set(obj?.keys.map { $0 } ?? []), ["color", "push_sound"])
        XCTAssertEqual(obj?["push_sound"] as? String, "urgent")
        XCTAssertTrue(ProjectUpdate(from: old, to: old).isEmpty)
    }

    // MARK: Silence

    func testSilenceDecodingAndSummary() throws {
        let json = """
        {"silences":[
          {"id":"sil_1","project_id":"prj_1","project_name":"Uini","field":"title","value":"timeout","match_mode":"contains","note":"flaky","expires_at":"2026-11-26T12:00:00Z","active":true,"created_at":"2026-11-26T10:00:00Z"},
          {"id":"sil_2","field":"all","value":"*","match_mode":"exact","note":"","active":true,"created_at":"2026-11-26T10:00:00Z"}
        ],"fields":["fingerprint"],"match_modes":["exact","contains"],"silenced_events":4}
        """
        let list = try dec.decode(SilenceList.self, from: Data(json.utf8))
        XCTAssertEqual(list.silencedEvents, 4)
        let a = list.silences[0], b = list.silences[1]
        XCTAssertEqual(a.projectID, "prj_1")
        XCTAssertEqual(a.summary, "Title contains “timeout”")
        XCTAssertFalse(a.isPermanent)
        let now = ISO8601.parse("2026-11-26T10:30:00Z")!
        XCTAssertEqual(a.remaining(now: now), "Ends in 1h 30m")
        XCTAssertEqual(a.remaining(now: ISO8601.parse("2026-11-26T13:00:00Z")!), "Expired")
        XCTAssertNil(b.projectID)
        XCTAssertTrue(b.isPermanent)
        XCTAssertEqual(b.summary, "Everything")
        XCTAssertEqual(b.remaining(), "Permanent")
    }

    func testDurationsShort() {
        XCTAssertEqual(Durations.short(42), "42s")
        XCTAssertEqual(Durations.short(900), "15m")
        XCTAssertEqual(Durations.short(3600), "1h")
        XCTAssertEqual(Durations.short(3 * 3600 + 5 * 60), "3h 5m")
        XCTAssertEqual(Durations.short(7 * 86400), "7d")
        XCTAssertEqual(Durations.short(2 * 86400 + 4 * 3600), "2d 4h")
    }

    // MARK: Mute draft

    private func sampleEvent() -> Event {
        Event(id: "evt_1", projectID: "prj_1", projectName: "Uini", source: "sentry", type: "error", level: .error,
              title: "KeyError: user", fingerprint: "fp_1", occurredAt: .now, createdAt: .now, tags: ["env": "prod"])
    }

    func testMuteDraftTargetsAndInputs() throws {
        let e = sampleEvent()
        XCTAssertEqual(MuteDraft.targets(for: e), [.fingerprint, .titleExact, .titleContains, .source, .type, .level, .tag("env", "prod"), .project])

        var d = MuteDraft(event: e)
        XCTAssertEqual(d.target, .fingerprint)
        d.duration = .hour1
        XCTAssertEqual(d.input(event: e), SilenceInput(projectID: "prj_1", field: .fingerprint, value: "fp_1", matchMode: .exact, durationSeconds: 3600))

        d.target = .tag("env", "prod")
        d.scopeToProject = false
        d.duration = .forever
        d.note = "  noisy  "
        XCTAssertEqual(d.input(event: e), SilenceInput(projectID: nil, field: .tag, value: "env=prod", matchMode: .exact, note: "noisy"))

        d.target = .project
        d.duration = .days7
        XCTAssertEqual(d.input(event: e)?.field, .all)
        XCTAssertEqual(d.input(event: e)?.value, "*")
        XCTAssertEqual(d.input(event: e)?.projectID, "prj_1", "entire-project mutes always carry the project")
        XCTAssertEqual(d.input(event: e)?.durationSeconds, 7 * 86400)

        d.target = .titleContains
        d.text = "  KeyError "
        XCTAssertEqual(d.input(event: e)?.value, "KeyError")
        XCTAssertEqual(d.input(event: e)?.matchMode, .contains)
        d.text = "   "
        XCTAssertNil(d.input(event: e), "empty value is rejected")
    }

    func testMuteDraftCustomEndAndCustomRule() throws {
        let now = ISO8601.parse("2026-11-26T10:00:00Z")!
        var d = MuteDraft(event: nil)
        XCTAssertEqual(d.target, .custom)
        d.customField = .source
        d.customMode = .contains
        d.text = "cron"
        d.duration = .custom
        d.customEnd = now.addingTimeInterval(7200)
        let input = try XCTUnwrap(d.input(event: nil, now: now))
        XCTAssertNil(input.projectID)
        XCTAssertEqual(input.matchMode, .contains)
        XCTAssertNil(input.durationSeconds)
        XCTAssertEqual(input.expiresAt.flatMap(ISO8601.parse), now.addingTimeInterval(7200))

        d.customEnd = now.addingTimeInterval(-60)
        XCTAssertNil(d.input(event: nil, now: now), "custom end in the past is rejected")

        d.duration = .forever
        d.customField = .level
        d.customLevel = .warning
        XCTAssertEqual(d.input(event: nil, now: now)?.value, "warning")
        XCTAssertEqual(d.input(event: nil, now: now)?.matchMode, .exact)
    }

    // MARK: Preferences

    func testPreferencesDecodeAndDefaults() throws {
        let json = """
        {"quiet_hours":{"enabled":true,"start":"23:00","end":"06:30","timezone":"Europe/London","bypass_level":"error"},
         "default_cooldown_seconds":120,
         "level_push_config":{"critical":{"sound":"urgent","interruption_level":"time-sensitive"}},
         "custom_level_colors":{"error":{"fill":"#ffeeee","strong":"#cc0000"}}}
        """
        let p = try dec.decode(Preferences.self, from: Data(json.utf8))
        XCTAssertTrue(p.quietHours.enabled)
        XCTAssertEqual(p.quietHours.summary, "23:00–06:30 · Europe/London · Error and above get through")
        XCTAssertEqual(p.defaultCooldownSeconds, 120)
        XCTAssertEqual(p.push(for: .critical), LevelPush(sound: .urgent, interruptionLevel: .timeSensitive))
        XCTAssertEqual(p.push(for: .info), LevelPush())
        XCTAssertEqual(p.customLevelColors["error"], LevelColor(fill: "#ffeeee", strong: "#cc0000"))

        let empty = try dec.decode(Preferences.self, from: Data("{}".utf8))
        XCTAssertEqual(empty, .default)
        XCTAssertEqual(empty.quietHours.summary, "Off")
    }

    func testPreferencesUpdateOmitsNilFields() throws {
        let u = PreferencesUpdate(defaultCooldownSeconds: 60)
        let obj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(u)) as? [String: Any]
        XCTAssertEqual(obj?.count, 1)
        XCTAssertEqual(obj?["default_cooldown_seconds"] as? Int, 60)
    }

    // MARK: Tag styles

    func testTagStyleListDecodes() throws {
        let json = ##"{"tag_styles":[{"id":"ts_1","tag_key":"env","tag_value":"","color":"#ff0000","label":"","created_at":"x","updated_at":"x"}]}"##
        let list = try dec.decode(TagStyleList.self, from: Data(json.utf8))
        XCTAssertEqual(list.tagStyles.first?.tagKey, "env")
        XCTAssertEqual(list.tagStyles.first?.tagValue, "")
        let tags = try dec.decode(TagList.self, from: Data(#"{"tags":[{"key":"env","value":"prod","count":12}]}"#.utf8))
        XCTAssertEqual(tags.tags.first?.filter, "env=prod")
    }

    func testTagStyleLookupPrefersExactThenKey() {
        let lookup = TagStyleLookup([
            TagStyle(id: "1", tagKey: "env", color: "#000001"),
            TagStyle(id: "2", tagKey: "env", tagValue: "prod", color: "#000002", label: "Production"),
            TagStyle(id: "3", tagKey: "team", tagValue: "web", color: "#000003"),
        ])
        XCTAssertEqual(lookup.style(key: "env", value: "prod")?.id, "2")
        XCTAssertEqual(lookup.style(key: "env", value: "staging")?.id, "1", "falls back to key-wide style")
        XCTAssertEqual(lookup.style(key: "team", value: "web")?.id, "3")
        XCTAssertNil(lookup.style(key: "team", value: "ios"), "no key-wide style for team")
        XCTAssertNil(lookup.style(key: "region", value: "eu"))
    }

    // MARK: Colours

    func testHexColorParsing() {
        XCTAssertEqual(HexColor.parse("#7C83E8"), 0x7C83E8)
        XCTAssertEqual(HexColor.parse("7c83e8"), 0x7C83E8)
        XCTAssertNil(HexColor.parse("#7c83e"))
        XCTAssertNil(HexColor.parse("#zzzzzz"))
        XCTAssertNil(HexColor.parse(""))
        XCTAssertEqual(HexColor.format(0x0A0B0C), "#0a0b0c")
    }

    @MainActor
    func testColorHexRoundTripAndAdaptiveTokens() {
        XCTAssertEqual(Color(hex: 0x7C83E8).hexString(), "#7c83e8")
        XCTAssertEqual(DS.Colors.bg.hexString(dark: false), "#fdfdfe")
        XCTAssertEqual(DS.Colors.bg.hexString(dark: true), "#0e1015")
        XCTAssertEqual(DS.Colors.surface.hexString(dark: true), "#161922")
        XCTAssertEqual(DS.Colors.ink.hexString(dark: true), "#f1f3f9")
    }

    @MainActor
    func testLevelPaletteOverrides() {
        let palette = LevelPalette(overrides: ["error": LevelColor(fill: "#ffeeee", strong: "#cc0000"), "info": LevelColor(fill: "bad", strong: "bad")])
        XCTAssertEqual(palette.strong(.error).hexString(), "#cc0000")
        XCTAssertEqual(palette.fill(.error).hexString(), "#ffeeee")
        XCTAssertEqual(palette.strong(.info).hexString(), Level.info.strong.hexString(), "malformed overrides fall back")
        XCTAssertEqual(palette.strong(.warning).hexString(), Level.warning.strong.hexString())
    }

    // MARK: Notification subtitle

    func testNotificationSubtitle() {
        XCTAssertEqual(NotificationSubtitle.make(userInfo: ["level": "error", "tags": ["env": "prod", "region": "eu"]]), "Error · env=prod · region=eu")
        XCTAssertNil(NotificationSubtitle.make(userInfo: ["level": "info"]), "info adds nothing")
        XCTAssertNil(NotificationSubtitle.make(userInfo: [:]))
        let many = NotificationSubtitle.make(userInfo: ["tags": ["a": "1", "b": "2", "c": "3", "d": "4"]])
        XCTAssertEqual(many, "a=1 · b=2 · c=3 · +1")
    }

    func testClockTimeRoundTrip() {
        XCTAssertEqual(ClockTime.string(from: ClockTime.date(from: "07:05")), "07:05")
        XCTAssertEqual(ClockTime.string(from: ClockTime.date(from: "23:59")), "23:59")
    }
}
