import SwiftUI
import AudioToolbox

/// Plays the bundled notification sounds so users can hear their choice.
@MainActor
enum SoundPreview {
    private static var ids: [String: SystemSoundID] = [:]

    static func play(_ sound: PushSound) {
        switch sound {
        case .none: return
        case .default:
            AudioServicesPlaySystemSound(1007)
        default:
            guard let file = sound.fileName else { return }
            if let id = ids[file] {
                AudioServicesPlaySystemSound(id)
                return
            }
            let name = (file as NSString).deletingPathExtension
            guard let url = Bundle.main.url(forResource: name, withExtension: "caf") else { return }
            var id: SystemSoundID = 0
            if AudioServicesCreateSystemSoundID(url as CFURL, &id) == kAudioServicesNoError {
                ids[file] = id
                AudioServicesPlaySystemSound(id)
            }
        }
    }
}

struct SoundPreviewButton: View {
    let sound: PushSound

    var body: some View {
        Button {
            SoundPreview.play(sound)
        } label: {
            Image(systemName: sound == .none ? "speaker.slash" : "speaker.wave.2.fill")
                .font(.system(size: 13, weight: .semibold))
        }
        .buttonStyle(.borderless)
        .disabled(sound == .none)
        .accessibilityLabel("Play \(sound.label)")
    }
}
