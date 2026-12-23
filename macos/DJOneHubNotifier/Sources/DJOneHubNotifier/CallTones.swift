import AppKit
import Foundation

// MARK: - 通话提示设置键

enum CallTonePreferences {
    static let connectedPromptKey = "djonehub.call.connectedPrompt"
    static let waitingToneKey = "djonehub.call.waitingTone"
    static let callEndedPromptKey = "djonehub.call.endedPrompt"

    static var connectedPromptEnabled: Bool {
        guard let value = UserDefaults.standard.object(forKey: connectedPromptKey) as? Bool else {
            return true
        }
        return value
    }

    static var waitingToneEnabled: Bool {
        guard let value = UserDefaults.standard.object(forKey: waitingToneKey) as? Bool else {
            return true
        }
        return value
    }

    static var callEndedPromptEnabled: Bool {
        guard let value = UserDefaults.standard.object(forKey: callEndedPromptKey) as? Bool else {
            return true
        }
        return value
    }
}

// MARK: - 合成提示音（无需内置音频资源）

enum CallToneGenerator {
    static let sampleRate = 22_050

    /// 标准回铃等待音：450Hz 响 1 秒、静音 4 秒，循环播放。
    static func makeWaitingToneWAV() -> Data {
        var samples = makeTone(frequency: 450, duration: 1.0, amplitude: 0.22, fade: 0.02)
        samples.append(contentsOf: [Int16](repeating: 0, count: sampleRate * 4))
        return wavData(samples: samples)
    }

    /// 接通提示：两声短促双音（880Hz → 1175Hz）。
    static func makeConnectedPromptWAV() -> Data {
        var samples = makeTone(frequency: 880, duration: 0.12, amplitude: 0.32, fade: 0.012)
        samples.append(contentsOf: [Int16](repeating: 0, count: sampleRate * 60 / 1000))
        samples.append(contentsOf: makeTone(frequency: 1175, duration: 0.18, amplitude: 0.32, fade: 0.015))
        return wavData(samples: samples)
    }

    /// 通话结束提示：两声下行短音（660Hz → 440Hz）。
    static func makeCallEndedPromptWAV() -> Data {
        var samples = makeTone(frequency: 660, duration: 0.14, amplitude: 0.30, fade: 0.012)
        samples.append(contentsOf: [Int16](repeating: 0, count: sampleRate * 60 / 1000))
        samples.append(contentsOf: makeTone(frequency: 440, duration: 0.22, amplitude: 0.30, fade: 0.015))
        return wavData(samples: samples)
    }

    private static func makeTone(
        frequency: Double,
        duration: TimeInterval,
        amplitude: Double,
        fade: TimeInterval
    ) -> [Int16] {
        let count = Int(duration * Double(sampleRate))
        var samples = [Int16](repeating: 0, count: count)
        let fadeSamples = max(1, Int(fade * Double(sampleRate)))
        for index in 0..<count {
            let t = Double(index) / Double(sampleRate)
            var envelope = 1.0
            if index < fadeSamples {
                envelope = min(envelope, Double(index) / Double(fadeSamples))
            }
            let remaining = count - 1 - index
            if remaining < fadeSamples {
                envelope = min(envelope, Double(remaining) / Double(fadeSamples))
            }
            let value = sin(2.0 * Double.pi * frequency * t) * amplitude * envelope
            let clamped = max(-1.0, min(1.0, value))
            samples[index] = Int16(clamped * Double(Int16.max))
        }
        return samples
    }

    private static func wavData(samples: [Int16]) -> Data {
        let sampleRate = Self.sampleRate
        let dataBytes = UInt32(samples.count * MemoryLayout<Int16>.size)
        var data = Data(capacity: 44 + Int(dataBytes))
        func appendASCII(_ value: String) {
            data.append(value.data(using: .ascii)!)
        }
        func appendUInt16(_ value: UInt16) {
            var little = value.littleEndian
            withUnsafeBytes(of: &little) { data.append(contentsOf: $0) }
        }
        func appendUInt32(_ value: UInt32) {
            var little = value.littleEndian
            withUnsafeBytes(of: &little) { data.append(contentsOf: $0) }
        }
        appendASCII("RIFF")
        appendUInt32(36 + dataBytes)
        appendASCII("WAVE")
        appendASCII("fmt ")
        appendUInt32(16)
        appendUInt16(1) // PCM
        appendUInt16(1) // mono
        appendUInt32(UInt32(sampleRate))
        appendUInt32(UInt32(sampleRate * 2))
        appendUInt16(2)
        appendUInt16(16)
        appendASCII("data")
        appendUInt32(dataBytes)
        for sample in samples {
            appendUInt16(UInt16(bitPattern: sample))
        }
        return data
    }
}

// MARK: - 等待音 / 接通提示播放器

@MainActor
final class CallTonePlayer {
    private var waitingSound: NSSound?
    private var connectedSound: NSSound?
    private var endedSound: NSSound?
    private var waitingActive = false
    private var waitingURL: URL?
    private var connectedURL: URL?
    private var endedURL: URL?

    init() {
        prepareFiles()
    }

    func startWaitingTone() {
        guard !waitingActive else { return }
        guard let url = waitingURL ?? ensureFile(name: "waiting-ringback.wav", data: CallToneGenerator.makeWaitingToneWAV()) else {
            return
        }
        waitingURL = url
        let sound = NSSound(contentsOf: url, byReference: true)
        sound?.loops = true
        sound?.volume = 0.35
        waitingSound = sound
        waitingActive = true
        let started = sound?.play() ?? false
        djToneLog("waiting tone start play=\(started) url=\(url.path)")
    }

    func stopWaitingTone() {
        if waitingActive || waitingSound != nil {
            djToneLog("waiting tone stop")
        }
        waitingSound?.stop()
        waitingSound = nil
        waitingActive = false
    }

    func playConnectedPrompt() {
        guard let url = connectedURL ?? ensureFile(name: "connected-prompt.wav", data: CallToneGenerator.makeConnectedPromptWAV()) else {
            return
        }
        connectedURL = url
        connectedSound?.stop()
        let sound = NSSound(contentsOf: url, byReference: true)
        sound?.loops = false
        sound?.volume = 0.55
        connectedSound = sound
        let started = sound?.play() ?? false
        djToneLog("connected prompt play=\(started) url=\(url.path)")
    }

    func playCallEndedPrompt() {
        guard let url = endedURL ?? ensureFile(name: "call-ended-prompt.wav", data: CallToneGenerator.makeCallEndedPromptWAV()) else {
            return
        }
        endedURL = url
        endedSound?.stop()
        let sound = NSSound(contentsOf: url, byReference: true)
        sound?.loops = false
        sound?.volume = 0.55
        endedSound = sound
        let started = sound?.play() ?? false
        djToneLog("call ended prompt play=\(started) url=\(url.path)")
    }

    func stopAll() {
        stopWaitingTone()
        connectedSound?.stop()
        connectedSound = nil
        endedSound?.stop()
        endedSound = nil
    }

    private func prepareFiles() {
        if let dir = tonesDirectory() {
            let waiting = dir.appendingPathComponent("waiting-ringback.wav")
            let connected = dir.appendingPathComponent("connected-prompt.wav")
            let ended = dir.appendingPathComponent("call-ended-prompt.wav")
            if FileManager.default.fileExists(atPath: waiting.path) { waitingURL = waiting }
            if FileManager.default.fileExists(atPath: connected.path) { connectedURL = connected }
            if FileManager.default.fileExists(atPath: ended.path) { endedURL = ended }
        }
    }

    private func tonesDirectory() -> URL? {
        guard let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first else {
            return nil
        }
        let dir = base.appendingPathComponent("DJOneHub/tones", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        return dir
    }

    private func ensureFile(name: String, data: Data) -> URL? {
        guard let dir = tonesDirectory() else { return nil }
        let url = dir.appendingPathComponent(name)
        do {
            try data.write(to: url, options: .atomic)
            return url
        } catch {
            djToneLog("tone file write failed: \(error.localizedDescription)")
            return nil
        }
    }
}

private func djToneLog(_ message: String) {
    let line = "DJOneHub tone: \(message)\n"
    FileHandle.standardError.write(Data(line.utf8))
}
