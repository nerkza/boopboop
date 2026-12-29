import SwiftUI
import UIKit

/// A project's identity mark, used everywhere a project shows. With a logo
/// (`logo_version` not empty) it loads `GET /api/v1/projects/{id}/logo` once and
/// shows it as a rounded square. Without one, or while it loads, it shows the
/// project's shape or emoji icon.
struct ProjectLogo: View {
    let projectID: String
    let version: String
    var icon: String = ""
    var color: String = ""
    var size: CGFloat = 16
    @Environment(AppSession.self) private var session
    @State private var image: UIImage?

    init(projectID: String, version: String, icon: String = "", color: String = "", size: CGFloat = 16) {
        self.projectID = projectID
        self.version = version
        self.icon = icon
        self.color = color
        self.size = size
        _image = State(initialValue: ProjectLogoCache.shared.cached(projectID: projectID, version: version))
    }

    init(project: Project, size: CGFloat = 16) {
        self.init(projectID: project.id, version: project.logoVersion, icon: project.icon, color: project.color, size: size)
    }

    init(event: Event, size: CGFloat = 16) {
        self.init(projectID: event.projectID, version: event.projectLogoVersion, icon: event.projectIcon, color: event.projectColor, size: size)
    }

    private var shape: RoundedRectangle { RoundedRectangle(cornerRadius: size * 0.22, style: .continuous) }

    var body: some View {
        Group {
            if let image, !version.isEmpty {
                Image(uiImage: image)
                    .resizable()
                    .interpolation(.high)
                    .scaledToFill()
                    .frame(width: size, height: size)
                    .clipShape(shape)
                    .overlay(shape.stroke(DS.Colors.imageOutline, lineWidth: 1))
            } else {
                fallback
            }
        }
        .frame(width: size, height: size)
        .accessibilityHidden(true)
        .task(id: ProjectLogoCache.key(projectID: projectID, version: version)) {
            guard !version.isEmpty else { image = nil; return }
            if let hit = ProjectLogoCache.shared.cached(projectID: projectID, version: version) { image = hit; return }
            guard let client = session.client else { return }
            let loaded = await ProjectLogoCache.shared.load(client: client, projectID: projectID, version: version)
            if !Task.isCancelled, let loaded { image = loaded }
        }
    }

    private var tint: Color { ProjectTint.color(hex: color, icon: icon) ?? DS.Colors.textMuted }

    @ViewBuilder
    private var fallback: some View {
        if size < 24 {
            if icon.isEmpty {
                Circle().fill(tint).frame(width: size * 0.6, height: size * 0.6)
            } else {
                ProjectIcon(icon: icon, size: size)
            }
        } else {
            ZStack {
                shape.fill(tint.opacity(0.16))
                if icon.isEmpty {
                    Circle().fill(tint).frame(width: size * 0.32, height: size * 0.32)
                } else {
                    ProjectIcon(icon: icon, size: size * 0.5)
                }
            }
            .overlay(shape.stroke(DS.Colors.imageOutline, lineWidth: 1))
        }
    }
}

/// Logos in memory and on disk, keyed by project id + logo version. A new
/// version is a new key, so a changed logo is never served from a stale entry.
@MainActor
final class ProjectLogoCache {
    static let shared = ProjectLogoCache()

    private var memory: [String: UIImage] = [:]
    private var inFlight: [String: Task<UIImage?, Never>] = [:]
    let directory: URL

    init(directory: URL = URL.cachesDirectory.appending(path: "ProjectLogos", directoryHint: .isDirectory)) {
        self.directory = directory
    }

    nonisolated static func key(projectID: String, version: String) -> String {
        "\(projectID)@\(version)"
    }

    /// A safe file name for the disk cache: "<id>-<version>.img", other characters removed.
    nonisolated static func fileName(projectID: String, version: String) -> String {
        func safe(_ s: String) -> String { String(s.unicodeScalars.filter { CharacterSet.alphanumerics.contains($0) || $0 == "_" }.map(Character.init)) }
        return "\(safe(projectID))-\(safe(version)).img"
    }

    func cached(projectID: String, version: String) -> UIImage? {
        guard !version.isEmpty else { return nil }
        return memory[Self.key(projectID: projectID, version: version)]
    }

    /// Memory, then disk, then the server. Parallel requests for one key share one load.
    func load(client: APIClient, projectID: String, version: String) async -> UIImage? {
        guard !version.isEmpty else { return nil }
        let key = Self.key(projectID: projectID, version: version)
        if let hit = memory[key] { return hit }
        if let running = inFlight[key] { return await running.value }
        let dir = directory
        let task = Task.detached(priority: .utility) { () -> UIImage? in
            let file = dir.appending(path: Self.fileName(projectID: projectID, version: version))
            if let data = try? Data(contentsOf: file), let img = UIImage(data: data) { return img }
            guard let data = try? await client.projectLogo(id: projectID, version: version), let img = UIImage(data: data) else { return nil }
            Self.writeToDisk(data, projectID: projectID, version: version, directory: dir)
            return img
        }
        inFlight[key] = task
        let image = await task.value
        inFlight[key] = nil
        if let image { memory[key] = image }
        return image
    }

    /// Puts a logo the app just uploaded straight into the cache.
    func store(_ data: Data, projectID: String, version: String) {
        guard !version.isEmpty, let img = UIImage(data: data) else { return }
        memory[Self.key(projectID: projectID, version: version)] = img
        let dir = directory
        Task.detached(priority: .utility) { Self.writeToDisk(data, projectID: projectID, version: version, directory: dir) }
    }

    /// Writes the file and removes older versions of the same project's logo.
    nonisolated private static func writeToDisk(_ data: Data, projectID: String, version: String, directory: URL) {
        let fm = FileManager.default
        try? fm.createDirectory(at: directory, withIntermediateDirectories: true)
        let name = fileName(projectID: projectID, version: version)
        let prefix = String(name.prefix(upTo: name.lastIndex(of: "-") ?? name.endIndex)) + "-"
        for old in (try? fm.contentsOfDirectory(atPath: directory.path())) ?? [] where old.hasPrefix(prefix) && old != name {
            try? fm.removeItem(at: directory.appending(path: old))
        }
        try? data.write(to: directory.appending(path: name), options: .atomic)
    }
}

/// Prepares a picked photo for `PUT /api/v1/projects/{id}/logo`: a centre square,
/// at most 512 x 512, PNG when that fits in 512 KiB, else JPEG.
enum LogoEncoder {
    static let maxSide: CGFloat = 512
    static let maxBytes = 512 * 1024

    struct Encoded: Equatable {
        let data: Data
        let contentType: String
    }

    /// The centre square of `size`, in pixels.
    static func centreSquare(_ size: CGSize) -> CGRect {
        let side = min(size.width, size.height)
        return CGRect(x: ((size.width - side) / 2).rounded(.down), y: ((size.height - side) / 2).rounded(.down), width: side, height: side)
    }

    static func encode(_ image: UIImage) -> Encoded? {
        guard let cg = image.normalisedCGImage() else { return nil }
        let crop = centreSquare(CGSize(width: cg.width, height: cg.height))
        guard let square = cg.cropping(to: crop) else { return nil }
        let side = min(CGFloat(square.width), maxSide)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        format.opaque = false
        let scaled = UIGraphicsImageRenderer(size: CGSize(width: side, height: side), format: format).image { _ in
            UIImage(cgImage: square).draw(in: CGRect(x: 0, y: 0, width: side, height: side))
        }
        if let png = scaled.pngData(), png.count <= maxBytes { return Encoded(data: png, contentType: "image/png") }
        for quality in [0.9, 0.8, 0.7, 0.6, 0.5, 0.4] {
            if let jpeg = scaled.jpegData(compressionQuality: quality), jpeg.count <= maxBytes {
                return Encoded(data: jpeg, contentType: "image/jpeg")
            }
        }
        return nil
    }
}

private extension UIImage {
    /// The bitmap drawn upright (photos often carry an EXIF orientation).
    func normalisedCGImage() -> CGImage? {
        if imageOrientation == .up, let cgImage { return cgImage }
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        let px = CGSize(width: size.width * scale, height: size.height * scale)
        return UIGraphicsImageRenderer(size: px, format: format).image { _ in
            draw(in: CGRect(origin: .zero, size: px))
        }.cgImage
    }
}
