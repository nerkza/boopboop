import XCTest
@testable import Boop

@MainActor
final class DisplayPreferencesTests: XCTestCase {
    // setUp and tearDown are not main-actor isolated; UserDefaults is thread-safe.
    nonisolated(unsafe) private var defaults: UserDefaults!
    private let suite = "boop.tests.display"

    override func setUp() {
        defaults = UserDefaults(suiteName: suite)
        defaults.removePersistentDomain(forName: suite)
    }

    override func tearDown() {
        defaults.removePersistentDomain(forName: suite)
    }

    func testDefaults() {
        let d = DisplayPreferences(defaults: defaults)
        XCTAssertEqual(d.layoutStyle, .comfortable)
        XCTAssertTrue(d.showBodyPreview)
        XCTAssertTrue(d.showTags)
        XCTAssertEqual(d.timestampStyle, .relative)
        XCTAssertEqual(d.maxVisibleTags, 3)
        XCTAssertEqual(d.accentHex, "#7c83e8")
    }

    func testPersistsAcrossInstances() {
        let d = DisplayPreferences(defaults: defaults)
        d.layoutStyle = .compact
        d.showBodyPreview = false
        d.showTags = false
        d.timestampStyle = .absolute
        d.maxVisibleTags = 5
        d.accentHex = "#4fb593"

        let e = DisplayPreferences(defaults: defaults)
        XCTAssertEqual(e.layoutStyle, .compact)
        XCTAssertFalse(e.showBodyPreview)
        XCTAssertFalse(e.showTags)
        XCTAssertEqual(e.timestampStyle, .absolute)
        XCTAssertEqual(e.maxVisibleTags, 5)
        XCTAssertEqual(e.accentHex, "#4fb593")
    }

    func testClampsAndValidates() {
        let d = DisplayPreferences(defaults: defaults)
        d.maxVisibleTags = 40
        XCTAssertEqual(d.maxVisibleTags, 6)
        d.maxVisibleTags = 0
        XCTAssertEqual(d.maxVisibleTags, 1)
        d.accentHex = "not a colour"
        XCTAssertEqual(d.accentHex, DisplayPreferences.defaultAccentHex)

        defaults.set(99, forKey: DisplayPreferences.Keys.maxTags)
        defaults.set("bogus", forKey: DisplayPreferences.Keys.layout)
        let e = DisplayPreferences(defaults: defaults)
        XCTAssertEqual(e.maxVisibleTags, 6)
        XCTAssertEqual(e.layoutStyle, .comfortable)
    }

    /// 2.0 stored "cards"; 2.1 has no card layout and falls back to comfortable.
    func testRetiredCardsLayoutReadsAsComfortable() {
        defaults.set("cards", forKey: DisplayPreferences.Keys.layout)
        XCTAssertEqual(DisplayPreferences(defaults: defaults).layoutStyle, .comfortable)
    }

    func testResetToDefaults() {
        let d = DisplayPreferences(defaults: defaults)
        d.layoutStyle = .compact
        d.accentHex = "#ec7a6b"
        d.resetToDefaults()
        XCTAssertEqual(d.layoutStyle, .comfortable)
        XCTAssertEqual(d.accentHex, DisplayPreferences.defaultAccentHex)
        XCTAssertEqual(DisplayPreferences(defaults: defaults).layoutStyle, .comfortable)
    }

    func testAppearanceModes() {
        XCTAssertNil(AppearanceMode.system.colorScheme)
        XCTAssertEqual(AppearanceMode.light.colorScheme, .light)
        XCTAssertEqual(AppearanceMode.dark.colorScheme, .dark)
        XCTAssertEqual(AppearanceMode.storageKey, "boop.appearance")
    }
}
