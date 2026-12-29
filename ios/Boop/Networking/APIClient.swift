import Foundation

struct APIError: Error, LocalizedError, Sendable, Equatable {
    let status: Int
    let code: String
    let message: String

    var errorDescription: String? { message }

    static func transport(_ error: any Error) -> APIError {
        APIError(status: 0, code: "unreachable", message: error.localizedDescription)
    }

    var isUnauthorized: Bool { status == 401 }
    var isUnreachable: Bool { status == 0 }
}

/// Typed client for the Boop API. Stateless; the session owns the base URL and credential.
struct APIClient: Sendable {
    let baseURL: URL
    var credential: String?
    var session: URLSession = .shared

    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .custom { decoder in
            let s = try decoder.singleValueContainer().decode(String.self)
            if let date = ISO8601.parse(s) { return date }
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "Bad date \(s)"))
        }
        return d
    }()

    // MARK: Endpoints

    func health() async throws -> Bool {
        struct H: Decodable { let status: String }
        let h: H = try await request("GET", "/health", auth: false)
        return h.status == "ok"
    }

    func exchangePairing(token: String, name: String) async throws -> PairingResult {
        try await request("POST", "/api/v1/pairing/exchange", body: ["token": token, "name": name, "platform": "ios"], auth: false)
    }

    func registerDevice(token: String?, name: String?, bundleID: String) async throws -> Device {
        var body: [String: String] = ["app_bundle_id": bundleID]
        if let token { body["device_token"] = token }
        if let name { body["name"] = name }
        return try await request("POST", "/api/v1/devices", body: body)
    }

    func updateDevice(id: String, name: String) async throws -> Device {
        try await request("PATCH", "/api/v1/devices/\(id)", body: ["name": name])
    }

    func deleteDevice(id: String) async throws {
        let _: Empty = try await request("DELETE", "/api/v1/devices/\(id)")
    }

    /// Filters for `GET /api/v1/events`. Empty values are left out of the query.
    struct EventQuery: Sendable, Equatable {
        var project: String?
        /// One level, or several on a v2.1 server (sent as "error,critical").
        var levels: Set<Level> = []
        var source: String?
        var type: String?
        var fingerprint: String?
        /// Exact group key (v2.1, with `project`): the occurrences of one grouped row.
        var groupKey: String?
        /// Each entry is "key=value" (exact) or "key" (present).
        var tags: [String] = []
        /// true = unread only, false = read only, nil = both.
        var unread: Bool?
        /// Case-insensitive search over title, body, source, fingerprint and data.
        var query: String?
        var grouped = false
        var before: String?
        var limit = 50

        var items: [URLQueryItem] {
            var items = [URLQueryItem(name: "limit", value: String(limit))]
            func add(_ name: String, _ value: String?) {
                if let v = value?.trimmingCharacters(in: .whitespacesAndNewlines), !v.isEmpty { items.append(.init(name: name, value: v)) }
            }
            add("project", project)
            add("level", Level.queryValue(levels))
            add("source", source)
            add("type", type)
            add("fingerprint", fingerprint)
            add("group_key", groupKey)
            for t in tags { add("tag", t) }
            if let unread { items.append(.init(name: "unread", value: unread ? "true" : "false")) }
            add("q", query)
            if grouped { items.append(.init(name: "grouped", value: "true")) }
            add("before", before)
            return items
        }
    }

    func events(_ q: EventQuery) async throws -> EventPage {
        try await request("GET", "/api/v1/events", query: q.items)
    }

    func events(project: String? = nil, level: Level? = nil, fingerprint: String? = nil, grouped: Bool = false, before: String? = nil, limit: Int = 50) async throws -> EventPage {
        try await events(EventQuery(project: project, levels: level.map { [$0] } ?? [], fingerprint: fingerprint, grouped: grouped, before: before, limit: limit))
    }

    func event(id: String) async throws -> Event {
        try await request("GET", "/api/v1/events/\(id)")
    }

    // MARK: Read state

    struct ReadState: Decodable, Sendable {
        let event: Event
        let unreadCount: Int
        enum CodingKeys: String, CodingKey { case event; case unreadCount = "unread_count" }
    }

    struct ReadAllResult: Decodable, Sendable {
        let updated: Int
        let unreadCount: Int
        enum CodingKeys: String, CodingKey { case updated; case unreadCount = "unread_count" }
    }

    struct UnreadCounts: Decodable, Sendable {
        let unreadCount: Int
        let byProject: [String: Int]
        /// Unread events per level. nil means a v2.0 server: the app then keeps
        /// level filters single-select, hides chip counts and the logo section.
        let byLevel: [Level: Int]?
        enum CodingKeys: String, CodingKey { case unreadCount = "unread_count"; case byProject = "by_project"; case byLevel = "by_level" }
        init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            unreadCount = try c.decodeIfPresent(Int.self, forKey: .unreadCount) ?? 0
            byProject = try c.decodeIfPresent([String: Int].self, forKey: .byProject) ?? [:]
            if let raw = try? c.decodeIfPresent([String: Int].self, forKey: .byLevel) {
                var out: [Level: Int] = [:]
                for l in Level.allCases { out[l] = raw[l.rawValue] ?? 0 }
                byLevel = out
            } else {
                byLevel = nil
            }
        }
    }

    struct ReadAllFilter: Encodable, Sendable, Equatable {
        var projectID: String?
        /// One level, or a comma-separated list on a v2.1 server.
        var level: String?
        /// Marks one group read (v2.1); needs `projectID`.
        var groupKey: String?
        var before: String?
        enum CodingKeys: String, CodingKey { case level, before; case projectID = "project_id"; case groupKey = "group_key" }

        init(projectID: String? = nil, levels: Set<Level> = [], groupKey: String? = nil, before: String? = nil) {
            self.projectID = projectID
            self.level = Level.queryValue(levels)
            self.groupKey = groupKey
            self.before = before
        }

        func encode(to encoder: any Encoder) throws {
            var c = encoder.container(keyedBy: CodingKeys.self)
            try c.encodeIfPresent(projectID, forKey: .projectID)
            try c.encodeIfPresent(level, forKey: .level)
            try c.encodeIfPresent(groupKey, forKey: .groupKey)
            try c.encodeIfPresent(before, forKey: .before)
        }
    }

    func markRead(id: String) async throws -> ReadState {
        try await request("POST", "/api/v1/events/\(id)/read")
    }

    func markUnread(id: String) async throws -> ReadState {
        try await request("POST", "/api/v1/events/\(id)/unread")
    }

    func readAll(_ filter: ReadAllFilter = ReadAllFilter()) async throws -> ReadAllResult {
        try await request("POST", "/api/v1/events/read-all", body: filter)
    }

    func unreadCount() async throws -> UnreadCounts {
        try await request("GET", "/api/v1/events/unread-count")
    }

    struct UnsilenceResult: Decodable, Sendable { let event: Event }

    /// Clears the mute flag on an event and pushes it now.
    func unsilence(id: String) async throws -> Event {
        let r: UnsilenceResult = try await request("POST", "/api/v1/events/\(id)/unsilence")
        return r.event
    }

    // MARK: Projects

    func projects() async throws -> [Project] {
        let r: ProjectList = try await request("GET", "/api/v1/projects")
        return r.projects
    }

    func updateProject(id: String, _ update: ProjectUpdate) async throws -> Project {
        try await request("PATCH", "/api/v1/projects/\(id)", body: update)
    }

    /// `GET /api/v1/projects/{id}/logo?v=<version>`: the logo bytes (PNG or JPEG).
    func projectLogo(id: String, version: String) async throws -> Data {
        try await raw("GET", "/api/v1/projects/\(id)/logo", query: [.init(name: "v", value: version)])
    }

    /// Stores a PNG or JPEG (at most 512 KiB and 1024 x 1024) as the project's logo.
    func setProjectLogo(id: String, data: Data, contentType: String) async throws -> Project {
        let d = try await raw("PUT", "/api/v1/projects/\(id)/logo", body: data, contentType: contentType)
        return try decode(Project.self, d, status: 200)
    }

    func deleteProjectLogo(id: String) async throws -> Project {
        let d = try await raw("DELETE", "/api/v1/projects/\(id)/logo")
        return try decode(Project.self, d, status: 200)
    }

    // MARK: Silences

    func silences(includeExpired: Bool = false) async throws -> SilenceList {
        try await request("GET", "/api/v1/silences", query: includeExpired ? [.init(name: "include_expired", value: "true")] : [])
    }

    func createSilence(_ input: SilenceInput) async throws -> Silence {
        try await request("POST", "/api/v1/silences", body: input)
    }

    func deleteSilence(id: String) async throws {
        let _: Empty = try await request("DELETE", "/api/v1/silences/\(id)")
    }

    // MARK: Preferences

    func preferences() async throws -> Preferences {
        try await request("GET", "/api/v1/preferences")
    }

    func updatePreferences(_ update: PreferencesUpdate) async throws -> Preferences {
        try await request("PATCH", "/api/v1/preferences", body: update)
    }

    // MARK: Tags

    func tags() async throws -> [TagCount] {
        let r: TagList = try await request("GET", "/api/v1/tags")
        return r.tags
    }

    func tagStyles() async throws -> [TagStyle] {
        let r: TagStyleList = try await request("GET", "/api/v1/tag-styles")
        return r.tagStyles
    }

    func upsertTagStyle(_ input: TagStyleInput) async throws -> TagStyle {
        try await request("PUT", "/api/v1/tag-styles", body: input)
    }

    func deleteTagStyle(id: String) async throws {
        let _: Empty = try await request("DELETE", "/api/v1/tag-styles/\(id)")
    }

    // MARK: Google Play Console (read only on iOS; the web UI edits)

    func playStatus() async throws -> PlayConsoleStatus {
        try await request("GET", "/api/v1/integrations/play/status")
    }

    func playApps() async throws -> [PlayConsoleApp] {
        let r: PlayConsoleAppList = try await request("GET", "/api/v1/integrations/play/apps")
        return r.apps
    }

    // MARK: Plumbing

    private struct Empty: Decodable {}
    private struct ServerError: Decodable { let error: String; let message: String }

    private func request<T: Decodable>(_ method: String, _ path: String, query: [URLQueryItem] = [], body: (any Encodable & Sendable)? = nil, auth: Bool = true) async throws -> T {
        let encoded = try body.map { try JSONEncoder().encode($0) }
        let data = try await raw(method, path, query: query, body: encoded, contentType: encoded == nil ? nil : "application/json", auth: auth)
        if T.self == Empty.self { return Empty() as! T }
        return try decode(T.self, data, status: 200)
    }

    private func decode<T: Decodable>(_ type: T.Type, _ data: Data, status: Int) throws -> T {
        do {
            return try Self.decoder.decode(T.self, from: data)
        } catch {
            throw APIError(status: status, code: "decode", message: "Unexpected response from server")
        }
    }

    /// Sends a request and returns the body of a 2xx reply. Other replies throw an `APIError`.
    private func raw(_ method: String, _ path: String, query: [URLQueryItem] = [], body: Data? = nil, contentType: String? = nil, auth: Bool = true) async throws -> Data {
        var comps = URLComponents(url: baseURL.appending(path: path), resolvingAgainstBaseURL: false)!
        if !query.isEmpty { comps.queryItems = query }
        var req = URLRequest(url: comps.url!)
        req.httpMethod = method
        req.timeoutInterval = 15
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if auth, let credential { req.setValue("Bearer \(credential)", forHTTPHeaderField: "Authorization") }
        if let body {
            req.setValue(contentType ?? "application/octet-stream", forHTTPHeaderField: "Content-Type")
            req.httpBody = body
        }
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: req)
        } catch {
            throw APIError.transport(error)
        }
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            if let e = try? Self.decoder.decode(ServerError.self, from: data) {
                throw APIError(status: status, code: e.error, message: e.message)
            }
            throw APIError(status: status, code: "http_\(status)", message: "Request failed (\(status))")
        }
        return data
    }
}

/// ISO 8601 / RFC 3339 dates. Uses `Date.ISO8601FormatStyle`, a `Sendable`
/// value type, so any thread can format and parse at the same time
/// (`ISO8601DateFormatter` is a shared mutable class and is not safe for that).
enum ISO8601 {
    private static let fractional = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
    private static let plain = Date.ISO8601FormatStyle()
    /// The same, for offsets written as "+01:00" instead of "Z".
    private static let fractionalColon = Date.ISO8601FormatStyle(timeZoneSeparator: .colon, includingFractionalSeconds: true)
    private static let plainColon = Date.ISO8601FormatStyle(timeZoneSeparator: .colon)

    /// RFC 3339 with milliseconds, UTC. The style truncates, and a parsed
    /// ".002" can be stored as 0.0019999…, so round to the nearest millisecond
    /// first: then `parse(format(d))` gives `d` back.
    static func format(_ date: Date) -> String {
        date.addingTimeInterval(0.0005).formatted(fractional)
    }

    /// RFC 3339 without fractional seconds, UTC.
    static func formatPlain(_ date: Date) -> String {
        date.formatted(plain)
    }

    static func parse(_ s: String) -> Date? {
        // The server emits nanosecond precision; keep at most 3 fractional digits.
        var t = s
        if let dot = t.firstIndex(of: "."), let end = t[dot...].firstIndex(where: { $0 == "Z" || $0 == "+" || $0 == "-" }) {
            let frac = t[t.index(after: dot)..<end]
            if frac.count > 3 {
                t.replaceSubrange(dot..<end, with: "." + frac.prefix(3))
            }
        }
        for style in [fractional, plain, fractionalColon, plainColon] {
            if let d = try? style.parse(t) { return d }
        }
        return nil
    }
}
