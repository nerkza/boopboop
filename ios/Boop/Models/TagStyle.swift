import Foundation

/// A colour (and optional label) for a tag key, or for one exact `key=value`.
struct TagStyle: Codable, Identifiable, Sendable, Hashable {
    let id: String
    let tagKey: String
    /// "" styles every value of `tagKey`.
    let tagValue: String
    /// `#rrggbb`.
    let color: String
    let label: String

    enum CodingKeys: String, CodingKey {
        case id, color, label
        case tagKey = "tag_key"
        case tagValue = "tag_value"
    }

    init(id: String, tagKey: String, tagValue: String = "", color: String, label: String = "") {
        self.id = id
        self.tagKey = tagKey
        self.tagValue = tagValue
        self.color = color
        self.label = label
    }

    init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        tagKey = try c.decodeIfPresent(String.self, forKey: .tagKey) ?? ""
        tagValue = try c.decodeIfPresent(String.self, forKey: .tagValue) ?? ""
        color = try c.decodeIfPresent(String.self, forKey: .color) ?? ""
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? ""
    }
}

struct TagStyleInput: Encodable, Sendable, Equatable {
    var tagKey: String
    var tagValue: String?
    var color: String
    var label: String?

    enum CodingKeys: String, CodingKey {
        case color, label
        case tagKey = "tag_key"
        case tagValue = "tag_value"
    }
}

struct TagStyleList: Decodable, Sendable {
    let tagStyles: [TagStyle]
    enum CodingKeys: String, CodingKey { case tagStyles = "tag_styles" }
}

/// One distinct tag pair seen in recent events.
struct TagCount: Codable, Sendable, Hashable, Identifiable {
    let key: String
    let value: String
    let count: Int

    var id: String { filter }
    /// The `tag` query value: "key=value".
    var filter: String { "\(key)=\(value)" }
}

struct TagList: Decodable, Sendable {
    let tags: [TagCount]
}

/// Resolves the style for a tag: exact `key=value` first, then a key-wide style, else none.
struct TagStyleLookup: Sendable, Equatable {
    private var exact: [String: TagStyle] = [:]
    private var byKey: [String: TagStyle] = [:]

    init(_ styles: [TagStyle] = []) {
        for s in styles {
            if s.tagValue.isEmpty {
                byKey[s.tagKey] = s
            } else {
                exact["\(s.tagKey)=\(s.tagValue)"] = s
            }
        }
    }

    func style(key: String, value: String) -> TagStyle? {
        exact["\(key)=\(value)"] ?? byKey[key]
    }
}
