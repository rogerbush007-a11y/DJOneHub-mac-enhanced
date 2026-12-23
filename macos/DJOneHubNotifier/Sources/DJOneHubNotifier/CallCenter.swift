import Foundation
import Combine

/// 原生主窗口的数据中心：轮询后台 /api/calls/status，驱动拨号、通话与最近通话界面。
@MainActor
final class CallCenter: ObservableObject {
    @Published var activeCall: CallRecord?
    @Published var history: [CallRecord] = []
    @Published var isOnline = false
    @Published var lastError: String?
    @Published var lastActionError: String?
    @Published var isMuted = false
    @Published var isRecording = false
    @Published var numberInput = ""
    @Published var isDialing = false

    private let api: DJOneHubAPI
    var apiClient: DJOneHubAPI { api }
    private var pollTask: Task<Void, Never>?
    private var lastActiveID: String?
    private var pollInFlight = false
    private let maVoAudio = VoiceAudioService()
    private var maVoAudioStarting = false
    private var maVoAudioCallID: String?
    private var maVoHostRegistered = false
    private var lastHostRegisterAttempt = Date.distantPast
    private var recordingStartedAt: Date?
    private var recordingCall: CallRecord?
    private let callTones = CallTonePlayer()
    private var lastConnectedPromptCallID: String?
    private var connectedCallID: String?
    private var outgoingDialStartedAt: Date?
    private var waitingTonePlaying = false

    /// 新来电（呼入且响铃/等待）时回调，用于弹窗/聚焦主窗口。
    var onIncoming: ((CallRecord) -> Void)?

    init(api: DJOneHubAPI) {
        self.api = api
    }

    func start() {
        guard pollTask == nil else { return }
        maVoAudio.onError = { [weak self] message in
            djAudioLog("audio service error: \(message)")
            Task { @MainActor in
                self?.lastActionError = "通话音频中断：\(message)"
            }
        }
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                await self?.pollOnce()
                try? await Task.sleep(nanoseconds: 1_000_000_000)
            }
        }
    }

    func stop() {
        pollTask?.cancel()
        pollTask = nil
        callTones.stopAll()
        maVoAudio.stop()
        maVoHostRegistered = false
        Task { _ = try? await api.setMaVoAudioHostEnabled(false) }
    }

    private func pollOnce() async {
        guard !pollInFlight else { return }
        pollInFlight = true
        defer { pollInFlight = false }
        do {
            let status = try await api.callStatus()
            isOnline = true
            // Re-register periodically: a sleep/wake or backend restart clears
            // the backend's in-memory host flag even though this App stays up.
            if !maVoHostRegistered || Date().timeIntervalSince(lastHostRegisterAttempt) >= 5 {
                lastHostRegisterAttempt = Date()
                do {
                    try await api.setMaVoAudioHostEnabled(true)
                    maVoHostRegistered = true
                } catch {
                    maVoHostRegistered = false
                    lastError = error.localizedDescription
                }
            }
            lastError = status.lastPollError
            let previousID = activeCall?.id
            let previousCall = activeCall
            activeCall = status.active
            history = status.history ?? []
            updateCallTones(previous: previousCall, active: status.active)

            if status.active == nil, previousID != nil {
                if isRecording {
                    let call = recordingCall ?? previousCall
                    let started = recordingStartedAt
                    maVoAudio.stopRecording { [weak self] path in
                        Task { @MainActor in
                            self?.isRecording = false
                            self?.recordingStartedAt = nil
                            self?.recordingCall = nil
                            self?.registerRecordingFile(path: path, call: call, startedAt: started)
                        }
                    }
                }
                isRecording = false
                recordingStartedAt = nil
                recordingCall = nil
                maVoAudio.stop()
                maVoAudioCallID = nil
                maVoAudioStarting = false
            }
            if status.active == nil, previousID != nil, isRecording {
                _ = try? await api.setCallRecording(false)
                isRecording = false
            }

            if let active = status.active,
               active.direction == "incoming",
               active.state == "incoming" || active.state == "waiting",
               active.id != lastActiveID {
                lastActiveID = active.id
                onIncoming?(active)
            } else if status.active == nil {
                lastActiveID = nil
            }
            if status.active?.id != previousID, status.active == nil || previousID == nil {
                isMuted = false
            }
            if let active = status.active, active.state == "active" {
                startMaVoAudioIfNeeded(for: active)
            }
        } catch {
            isOnline = false
            lastError = error.localizedDescription
        }
    }

    /// 呼出等待/振铃阶段播放等待音，通话真正接通时播放一次接通提示。
    private func updateCallTones(previous: CallRecord?, active: CallRecord?) {
        let now = Date()
        var desiredWaiting = false
        if let active {
            outgoingDialStartedAt = nil
            desiredWaiting = active.direction == "outgoing"
                && (active.state == "dialing" || active.state == "alerting")
        } else if let started = outgoingDialStartedAt {
            if now.timeIntervalSince(started) < 25 {
                desiredWaiting = true
            } else {
                outgoingDialStartedAt = nil
            }
        }
        let shouldPlayWaiting = desiredWaiting && CallTonePreferences.waitingToneEnabled
        if shouldPlayWaiting && !waitingTonePlaying {
            callTones.startWaitingTone()
            waitingTonePlaying = true
            djAudioLog("waiting tone started")
        } else if !shouldPlayWaiting && waitingTonePlaying {
            callTones.stopWaitingTone()
            waitingTonePlaying = false
            djAudioLog("waiting tone stopped")
        }

        guard let active else {
            if let previous, previous.id == connectedCallID {
                if CallTonePreferences.callEndedPromptEnabled {
                    callTones.playCallEndedPrompt()
                    djAudioLog("call ended prompt played for call \(previous.id)")
                }
                connectedCallID = nil
            }
            lastConnectedPromptCallID = nil
            return
        }
        if let previous, previous.id != active.id, previous.id == connectedCallID {
            if CallTonePreferences.callEndedPromptEnabled {
                callTones.playCallEndedPrompt()
                djAudioLog("call ended prompt played for call \(previous.id)")
            }
            connectedCallID = nil
        }
        if active.state == "active" {
            connectedCallID = active.id
            let sameCall = previous?.id == active.id
            let wasAlreadyActive = sameCall && previous?.state == "active"
            let recentlyStarted = sameCall || Date().timeIntervalSince(active.startedAt) < 20
            if !wasAlreadyActive, recentlyStarted, lastConnectedPromptCallID != active.id {
                if CallTonePreferences.connectedPromptEnabled {
                    callTones.playConnectedPrompt()
                    djAudioLog("connected prompt played for call \(active.id)")
                }
                lastConnectedPromptCallID = active.id
            }
        }
    }

    func reloadHistory() async {
        if let status = try? await api.callStatus() {
            history = status.history ?? []
        }
    }

    func dial() {
        let number = numberInput.trimmingCharacters(in: .whitespaces)
        guard !number.isEmpty else { return }
        isDialing = true
        outgoingDialStartedAt = Date()
        if CallTonePreferences.waitingToneEnabled {
            callTones.startWaitingTone()
            waitingTonePlaying = true
            djAudioLog("waiting tone started immediately on dial")
        }
        Task {
            do {
                try await api.dial(number: number)
                await MainActor.run {
                    self.isDialing = false
                    self.lastActionError = nil
                }
            } catch {
                await MainActor.run {
                    self.isDialing = false
                    self.outgoingDialStartedAt = nil
                    if self.waitingTonePlaying {
                        self.callTones.stopWaitingTone()
                        self.waitingTonePlaying = false
                        djAudioLog("waiting tone stopped after dial error")
                    }
                    self.lastActionError = "拨号失败：\(error.localizedDescription)"
                }
            }
        }
    }

    func answer() {
        Task {
            do {
                try await api.answerCall()
                lastActionError = nil
            } catch {
                lastActionError = "接听失败：\(error.localizedDescription)"
            }
        }
    }

    func reject() {
        Task {
            do {
                _ = try await api.rejectCall()
                lastActionError = nil
            } catch {
                lastActionError = "拒接失败：\(error.localizedDescription)"
            }
        }
    }

    func hangup() {
        isMuted = false
        outgoingDialStartedAt = nil
        if waitingTonePlaying {
            callTones.stopWaitingTone()
            waitingTonePlaying = false
        }
        if isRecording { maVoAudio.stopRecording { _ in } }
        isRecording = false
        maVoAudio.stop()
        Task {
            do {
                try await api.hangupCall()
                lastActionError = nil
            } catch {
                lastActionError = "挂断失败：\(error.localizedDescription)"
            }
        }
    }

    func sendDTMF(_ digit: String) {
        Task { _ = try? await api.sendDTMF(digit: digit) }
    }

    func toggleMute() {
        let muted = !isMuted
        isMuted = muted
        maVoAudio.setMuted(muted)
    }

    func toggleRecording() {
        guard maVoAudio.isRunning else {
            lastActionError = "通话音频尚未连接，无法开始录音。"
            return
        }
        if isRecording {
            let call = recordingCall ?? activeCall
            let started = recordingStartedAt
            maVoAudio.stopRecording { [weak self] path in
                Task { @MainActor in
                    self?.isRecording = false
                    self?.recordingStartedAt = nil
                    self?.recordingCall = nil
                    self?.registerRecordingFile(path: path, call: call, startedAt: started)
                }
            }
            return
        }
        do {
            let path = try maVoAudio.startRecording()
            let started = Date()
            recordingStartedAt = started
            recordingCall = activeCall
            isRecording = true
            lastActionError = nil
            let call = activeCall
            let fileName = URL(fileURLWithPath: path).lastPathComponent
            Task {
                try? await api.registerRecording(
                    fileName: fileName, callID: call?.id, simID: call?.simID,
                    startedAt: started, durationMS: nil, sizeBytes: nil
                )
            }
        } catch {
            lastActionError = "无法创建录音：\(error.localizedDescription)"
        }
    }

    private func registerRecordingFile(path: String?, call: CallRecord?, startedAt: Date?) {
        guard let path else { return }
        let url = URL(fileURLWithPath: path)
        let started = startedAt ?? Date()
        let durationMS = Int64(max(0, Date().timeIntervalSince(started)) * 1000)
        let attributes = try? FileManager.default.attributesOfItem(atPath: path)
        let sizeBytes = (attributes?[.size] as? NSNumber)?.int64Value
        Task {
            try? await api.registerRecording(
                fileName: url.lastPathComponent,
                callID: call?.id,
                simID: call?.simID,
                startedAt: started,
                durationMS: durationMS,
                sizeBytes: sizeBytes
            )
        }
    }

    private func startMaVoAudioIfNeeded(for call: CallRecord) {
        guard !maVoAudio.isRunning, !maVoAudioStarting, maVoAudioCallID != call.id else { return }
        maVoAudioStarting = true
        maVoAudioCallID = call.id
        // Keep MaVo's ordering: acquire microphone permission before creating
        // the engine or opening the UAC media bridge. AVAudioEngine startup is
        // intentionally all-or-nothing in the upstream service.
        djAudioLog("starting audio for call \(call.id)")
        maVoAudio.requestMicrophoneAccess { [weak self] granted in
            guard let self else { return }
            guard granted else {
                djAudioLog("microphone permission denied")
                self.maVoAudioStarting = false
                self.maVoAudioCallID = nil
                self.lastActionError = "需要麦克风权限才能进行双向通话。"
                return
            }
            Task {
                do {
                    _ = try? await self.api.setMaVoAudioHostEnabled(true)
                    let config = try await self.waitForMaVoRoute()
                    djAudioLog("route ready: vendor=\(config.vendorID) product=\(config.productID) location=\(config.locationID)")
                    self.maVoAudio.startUAC(
                        vendorID: config.vendorID,
                        productID: config.productID,
                        matchingLocationID: config.locationID
                    ) { [weak self] result in
                        guard let self else { return }
                        self.maVoAudioStarting = false
                        switch result {
                        case .success:
                            djAudioLog("UAC audio started")
                            self.maVoAudio.setMediaEnabled(true)
                            self.lastActionError = nil
                        case .failure(let message):
                            djAudioLog("UAC audio start failed: \(message)")
                            self.lastActionError = "MaVo 音频启动失败：\(message)"
                            self.maVoAudioCallID = nil
                        }
                    }
                } catch {
                    djAudioLog("audio preparation failed: \(error.localizedDescription)")
                    self.maVoAudioStarting = false
                    self.maVoAudioCallID = nil
                    self.lastActionError = "MaVo 音频准备失败：\(error.localizedDescription)"
                }
            }
        }
    }

    private func waitForMaVoRoute() async throws -> MaVoAudioHostConfig {
        let deadline = Date().addingTimeInterval(40)
        while Date() < deadline {
            let config = try await api.maVoAudioHostConfig()
            if config.routeReady {
                return config
            }
            if let routeError = config.routeError, !routeError.isEmpty {
                throw APIError.http(409, "模块语音路由准备失败：\(routeError)")
            }
            try await Task.sleep(for: .milliseconds(500))
        }
        throw APIError.http(409, "等待模块 UAC 语音路由超过 40 秒。请在设置中查看初始化诊断。")
    }

    func callDuration(now: Date = Date()) -> TimeInterval {
        guard let call = activeCall else { return 0 }
        let end = call.endedAt ?? now
        return max(0, end.timeIntervalSince(call.startedAt))
    }

    func dialNumber(_ number: String) {
        numberInput = number
        dial()
    }
}


private func djAudioLog(_ message: String) {
    let line = "DJOneHub audio: \(message)\n"
    FileHandle.standardError.write(Data(line.utf8))
}
