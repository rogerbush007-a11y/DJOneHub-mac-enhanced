import Foundation

struct CallRecord: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let index: Int
    let direction: String
    let state: String
    let number: String?
    let startedAt: Date
    let updatedAt: Date
    let endedAt: Date?
    let missed: Bool
    let simID: Int64?
    let interrupted: Bool?

    enum CodingKeys: String, CodingKey {
        case id, index, direction, state, number, missed, interrupted
        case startedAt = "started_at"
        case updatedAt = "updated_at"
        case endedAt = "ended_at"
        case simID = "sim_id"
    }
}

// MARK: - 本地持久化模型（SIM / 短信会话 / 通讯录 / 通话 / 录音）

struct SIMInfo: Codable, Equatable, Sendable, Identifiable {
    let id: Int64
    let iccid: String
    let imsi: String?
    let eid: String?
    let ownNumber: String?
    let displayName: String?
    let profileName: String?
    let operatorName: String?
    let isESIM: Bool
    let firstSeen: Date
    let lastSeen: Date

    enum CodingKeys: String, CodingKey {
        case id, iccid, imsi, eid
        case ownNumber = "own_number"
        case displayName = "display_name"
        case profileName = "profile_name"
        case operatorName = "operator"
        case isESIM = "is_esim"
        case firstSeen = "first_seen"
        case lastSeen = "last_seen"
    }

    var label: String {
        let alias = displayName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !alias.isEmpty { return alias }
        let profile = profileName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if !profile.isEmpty { return profile }
        let suffix = String(iccid.suffix(4))
        let op = operatorName?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return op.isEmpty ? "SIM •••\(suffix)" : "\(op) •••\(suffix)"
    }
}

struct SIMListResponse: Codable, Sendable {
    let sims: [SIMInfo]
    let activeSimID: Int64?
    let state: String?

    enum CodingKeys: String, CodingKey {
        case sims, state
        case activeSimID = "active_sim_id"
    }
}

struct MessageRecord: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let simID: Int64?
    let sessionID: Int64?
    let peerRaw: String
    let peerNormalized: String
    let direction: String
    let body: String
    let occurredAt: Date
    let storedAt: Date?
    let updatedAt: Date?
    let code: String?
    let source: String?
    let clientRequestID: String?
    let status: String
    let error: String?
    let segments: Int?

    var isOutgoing: Bool { direction == "outgoing" }
    var displayDate: Date { occurredAt }

    enum CodingKeys: String, CodingKey {
        case id, direction, body, code, source, status, error, segments
        case simID = "sim_id"
        case sessionID = "session_id"
        case peerRaw = "peer_raw"
        case peerNormalized = "peer_normalized"
        case occurredAt = "occurred_at"
        case storedAt = "stored_at"
        case updatedAt = "updated_at"
        case clientRequestID = "client_request_id"
    }
}

struct ThreadSummary: Codable, Equatable, Sendable, Identifiable {
    let simID: Int64?
    let peerRaw: String
    let peerNormalized: String
    let lastBody: String
    let lastDirection: String
    let lastOccurredAt: Date
    let lastMessageID: String
    let messageCount: Int
    let unreadCount: Int

    var id: String { "\(simID.map(String.init) ?? "unknown")|\(peerNormalized)" }
    var isUnknownSim: Bool { simID == nil }

    enum CodingKeys: String, CodingKey {
        case simID = "sim_id"
        case peerRaw = "peer_raw"
        case peerNormalized = "peer_normalized"
        case lastBody = "last_body"
        case lastDirection = "last_direction"
        case lastOccurredAt = "last_occurred_at"
        case lastMessageID = "last_message_id"
        case messageCount = "message_count"
        case unreadCount = "unread_count"
    }
}

struct MessageThreadsResponse: Codable, Sendable {
    let threads: [ThreadSummary]
}

struct MessageThreadResponse: Codable, Sendable {
    let messages: [MessageRecord]
    let hasMore: Bool

    enum CodingKeys: String, CodingKey {
        case messages
        case hasMore = "has_more"
    }
}

struct MessageSendResponse: Codable, Sendable {
    let sent: Bool
    let segments: Int?
    let duplicate: Bool?
    let message: MessageRecord?
}

struct MessageDeleteResponse: Codable, Sendable {
    let deleted: Int
}

struct LocalContactDTO: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let name: String
    let givenName: String?
    let familyName: String?
    let organization: String?
    let note: String?
    let phones: [String]
    let emails: [String]
    let photoData: Data?
    let sources: [String]?
    let updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, name, phones, emails, note, organization, sources
        case givenName = "given_name"
        case familyName = "family_name"
        case photoData = "photo_data"
        case updatedAt = "updated_at"
    }
}

struct ContactsResponse: Codable, Sendable {
    let contacts: [LocalContactDTO]
}

struct ContactInputPayload: Encodable, Sendable {
    let name: String
    let givenName: String?
    let familyName: String?
    let organization: String?
    let note: String?
    let phones: [String]
    let emails: [String]
    let photoData: Data?

    enum CodingKeys: String, CodingKey {
        case name, phones, emails, note, organization
        case givenName = "given_name"
        case familyName = "family_name"
        case photoData = "photo_data"
    }
}

struct SystemContactPhonePayload: Encodable, Sendable {
    let number: String
    let label: String
}

struct SystemContactEmailPayload: Encodable, Sendable {
    let email: String
    let label: String
}

struct SystemContactPayload: Encodable, Sendable {
    let identifier: String
    let name: String
    let givenName: String
    let familyName: String
    let organization: String
    let phones: [SystemContactPhonePayload]
    let emails: [SystemContactEmailPayload]
    let photoData: Data?

    enum CodingKeys: String, CodingKey {
        case identifier, name, phones, emails, organization
        case givenName = "given_name"
        case familyName = "family_name"
        case photoData = "photo_data"
    }
}

struct ContactSyncResult: Codable, Sendable {
    let added: Int
    let updated: Int
    let deactivated: Int
    let deleted: Int
}

struct SIMPhonebookImportResponse: Codable, Sendable {
    let storages: [SIMPhonebookStorageResult]
}

struct SIMPhonebookStorageResult: Codable, Sendable {
    let storage: String
    let used: Int
    let total: Int
    let `import`: SIMPhonebookImportCounts
}

struct SIMPhonebookImportCounts: Codable, Sendable {
    let total: Int
    let imported: Int
    let skipped: Int
    let created: Int
    let linked: Int
}

struct SIMPhonebookWriteItem: Encodable, Sendable {
    let contactID: String?
    let name: String?
    let number: String?

    enum CodingKeys: String, CodingKey {
        case name, number
        case contactID = "contact_id"
    }
}

struct SIMPhonebookExportResponse: Codable, Sendable {
    let written: Int?
    let storage: String?
    let indices: [Int]?
}

struct SIMPhonebookExportRequest: Encodable, Sendable {
    let storage: String
    let items: [SIMPhonebookWriteItem]
}

struct RecordingRecord: Codable, Equatable, Sendable, Identifiable {
    let id: Int64
    let callID: String?
    let simID: Int64?
    let fileName: String
    let startedAt: Date
    let durationMS: Int64?
    let sizeBytes: Int64?
    let createdAt: Date

    enum CodingKeys: String, CodingKey {
        case id
        case callID = "call_id"
        case simID = "sim_id"
        case fileName = "file_name"
        case startedAt = "started_at"
        case durationMS = "duration_ms"
        case sizeBytes = "size_bytes"
        case createdAt = "created_at"
    }
}

struct RecordingsResponse: Codable, Sendable {
    let recordings: [RecordingRecord]
}

struct CallsHistoryResponse: Codable, Sendable {
    let calls: [CallRecord]
}

struct DeleteCountResponse: Codable, Sendable {
    let deleted: Int?
}

struct CallStatus: Codable, Sendable {
    let active: CallRecord?
    let history: [CallRecord]?
    let polling: Bool
    let pollIntervalSeconds: Int
    let lastPollError: String

    enum CodingKeys: String, CodingKey {
        case active, history, polling
        case pollIntervalSeconds = "poll_interval_s"
        case lastPollError = "last_poll_error"
    }
}

struct SMSMessage: Codable, Equatable, Sendable {
    let sender: String
    let content: String
    let code: String?
    let timestamp: Date

    var identity: String {
        "\(sender)\u{0}\(timestamp.timeIntervalSince1970)\u{0}\(content)"
    }
}

struct RejectResponse: Codable, Sendable {
    let rejected: Bool
}

struct SMSSendResult: Codable, Sendable {
    let sent: Bool
    let segments: Int?
}

struct CallRecordingResponse: Codable, Sendable {
    let recording: Bool
    let path: String?
}

struct SMSStatus: Codable, Sendable {
    let autoCleanupME: Bool
    enum CodingKeys: String, CodingKey { case autoCleanupME = "auto_cleanup_me" }
}

struct SIMIdentity: Codable, Sendable {
    let phoneNumber: String
    enum CodingKeys: String, CodingKey { case phoneNumber = "phone_number" }
}

struct MaVoAudioHostConfig: Codable, Sendable {
    let vendorID: UInt16
    let productID: UInt16
    let locationID: UInt32
    let routeReady: Bool
    let routeError: String?

    enum CodingKeys: String, CodingKey {
        case vendorID = "vendor_id"
        case productID = "product_id"
        case locationID = "location_id"
        case routeReady = "route_ready"
        case routeError = "route_error"
    }
}

struct GPSStatus: Codable, Sendable {
    let enabled: Bool
    let lastFix: GPSFixSummary?

    enum CodingKeys: String, CodingKey {
        case enabled
        case lastFix = "last_fix"
    }
}

struct GPSFixSummary: Codable, Sendable {
    let latitude: String?
    let longitude: String?
    let hdop: String
    let satellites: String
}

struct NetworkCheckResult: Codable, Sendable {
    let ok: Bool
    let summary: String?
    let detail: String?
}

struct ModemStatus: Codable, Sendable {
    let signalDBM: Int?
    let networkMode: String?
    let operatorName: String?
    let simInserted: Bool?
    let regStatusText: String?
    let imei: String?
    let iccid: String?

    enum CodingKeys: String, CodingKey {
        case signalDBM = "signal_dbm"
        case networkMode = "network_mode"
        case operatorName = "operator"
        case simInserted = "sim_inserted"
        case regStatusText = "reg_status_text"
        case imei, iccid
    }
}

struct ModuleSetupStatus: Codable, Sendable {
    let state: String
    let summary: String
    let detail: String?
    let canInitialize: Bool
    let requiresConfirmation: Bool
    let backupPath: String?

    enum CodingKeys: String, CodingKey {
        case state, summary, detail
        case canInitialize = "can_initialize"
        case requiresConfirmation = "requires_confirmation"
        case backupPath = "backup_path"
    }
}

struct VoiceRuntimeStatus: Codable, Sendable {
    let ready: Bool
    let runtimeInstalled: Bool
    let runtimeSource: String?
    let runtimeDetail: String?
    let lastError: String?

    enum CodingKeys: String, CodingKey {
        case ready
        case runtimeInstalled = "runtime_installed"
        case runtimeSource = "runtime_source"
        case runtimeDetail = "runtime_detail"
        case lastError = "last_error"
    }
}

enum APIError: LocalizedError {
    case invalidResponse
    case http(Int, String?)
    case unreadablePayload(String)

    var errorDescription: String? {
        switch self {
        case .invalidResponse:
            return "DJOneHub 返回了无效响应"
        case let .http(status, message):
            if let message, !message.isEmpty {
                return message
            }
            return "DJOneHub 请求失败（HTTP \(status)）"
        case let .unreadablePayload(message):
            return message
        }
    }
}

private struct APIErrorPayload: Decodable {
    let error: String?
}

struct DJOneHubAPI: Sendable {
    let baseURL: URL

    private static let encoder: JSONEncoder = {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .iso8601
        return encoder
    }()

    private static let decoder: JSONDecoder = {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let container = try decoder.singleValueContainer()
            let raw = try container.decode(String.self)
            if let date = parseDJOneHubISO8601Date(raw) {
                return date
            }
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "Invalid ISO8601 date: \(raw)"
            )
        }
        return decoder
    }()

    func callStatus() async throws -> CallStatus {
        try await get(path: "api/calls/status")
    }

    func messages() async throws -> [SMSMessage] {
        try await get(path: "api/sms")
    }

    func gpsStatus() async throws -> GPSStatus {
        try await get(path: "api/gps")
    }

    func isUsingCellularRoute() async throws -> Bool {
        var request = URLRequest(url: baseURL.appending(path: "api/network/check-4g"))
        request.httpMethod = "POST"
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.timeoutInterval = 5
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        try Self.requireSuccess(http, data: data)
        return try Self.decoder.decode(NetworkCheckResult.self, from: data).ok
    }

    func modemStatus() async throws -> ModemStatus {
        try await get(path: "api/status")
    }

    func moduleSetupStatus() async throws -> ModuleSetupStatus {
        try await get(path: "api/module/setup")
    }

    func voiceRuntimeStatus() async throws -> VoiceRuntimeStatus {
        try await get(path: "api/voice/status")
    }

    func provisionVoiceRuntime() async throws -> VoiceRuntimeStatus {
        try await postDecoded(
            path: "api/voice/provision",
            body: ["confirm": true],
            timeout: 180,
            unreadablePayloadMessage: "语音运行时下载完成，但 DJOneHub 返回的数据无法识别。请更新本机后台服务后重试。"
        )
    }

    func initializeModule() async throws -> ModuleSetupStatus {
        // The endpoint returns as soon as the background state machine starts,
        // but USB AT can be briefly serialized by an SMS/status read. Give that
        // harmless admission check enough room instead of presenting a false
        // timeout while the module has already begun re-enumerating.
        try await postDecoded(path: "api/module/setup", body: ["confirm": true], timeout: 20)
    }

    func rejectCall() async throws -> RejectResponse {
        var request = URLRequest(url: baseURL.appending(path: "api/calls/reject"))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        try Self.requireSuccess(http, data: data)
        return try Self.decoder.decode(RejectResponse.self, from: data)
    }

    private func get<T: Decodable>(path: String) async throws -> T {
        var request = URLRequest(url: baseURL.appending(path: path))
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.timeoutInterval = 5
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        try Self.requireSuccess(http, data: data)
        return try Self.decoder.decode(T.self, from: data)
    }

    private static func requireSuccess(_ response: HTTPURLResponse, data: Data) throws {
        guard (200..<300).contains(response.statusCode) else {
            let message = (try? decoder.decode(APIErrorPayload.self, from: data))?.error
            throw APIError.http(response.statusCode, message)
        }
    }
}

// MARK: - 原生 App 接口（拨号 / 接听 / 挂断 / 静音）

extension DJOneHubAPI {
    func smsStatus() async throws -> SMSStatus { try await get(path: "api/sms/status") }
    func setSMSAutoCleanup(_ enabled: Bool) async throws {
        try await patch(path: "api/sms/settings", body: ["auto_cleanup_me": enabled])
    }
    func simIdentity() async throws -> SIMIdentity { try await get(path: "api/sim/identity") }

    func setMaVoAudioHostEnabled(_ enabled: Bool) async throws {
        try await post(path: "api/calls/audio/host/register", body: ["enabled": enabled])
    }

    func maVoAudioHostConfig() async throws -> MaVoAudioHostConfig {
        try await get(path: "api/calls/audio/host/config")
    }

    func dial(number: String) async throws {
        try await post(path: "api/calls/dial", body: ["number": number])
    }

    func answerCall() async throws {
        try await post(path: "api/calls/answer", body: EmptyBody())
    }

    func hangupCall() async throws {
        try await post(path: "api/calls/hangup", body: EmptyBody())
    }

    func sendDTMF(digit: String) async throws {
        try await post(path: "api/calls/dtmf", body: ["digit": digit])
    }

    func setAudioMuted(_ muted: Bool) async throws {
        try await post(path: "api/calls/audio/mute", body: ["muted": muted])
    }

    func setCallRecording(_ recording: Bool) async throws -> CallRecordingResponse {
        try await postDecoded(
            path: "api/calls/audio/record",
            body: ["action": recording ? "start" : "stop"]
        )
    }

    func sendSMS(to phone: String, message: String) async throws -> SMSSendResult {
        var request = URLRequest(url: baseURL.appending(path: "api/sms/send"))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try Self.encoder.encode(["phone": phone, "message": message])
        request.timeoutInterval = 8
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        try Self.requireSuccess(http, data: data)
        return try Self.decoder.decode(SMSSendResult.self, from: data)
    }

    private func patch<Body: Encodable>(path: String, body: Body) async throws {
        try await send(method: "PATCH", path: path, body: body)
    }

    private func delete<Body: Encodable>(path: String, body: Body) async throws {
        try await send(method: "DELETE", path: path, body: body)
    }

    private func send<Body: Encodable>(method: String, path: String, body: Body) async throws {
        var request = URLRequest(url: baseURL.appending(path: path))
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try Self.encoder.encode(body)
        request.timeoutInterval = 8
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        try Self.requireSuccess(http, data: data)
    }

    private func post<Body: Encodable>(path: String, body: Body) async throws {
        var request = URLRequest(url: baseURL.appending(path: path))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try Self.encoder.encode(body)
        request.timeoutInterval = 5
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        try Self.requireSuccess(http, data: data)
    }

    private func postDecoded<Response: Decodable, Body: Encodable>(
        path: String,
        body: Body,
        timeout: TimeInterval = 5,
        unreadablePayloadMessage: String? = nil
    ) async throws -> Response {
        var request = URLRequest(url: baseURL.appending(path: path))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try Self.encoder.encode(body)
        request.timeoutInterval = timeout
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else {
            throw APIError.invalidResponse
        }
        try Self.requireSuccess(http, data: data)
        do {
            return try Self.decoder.decode(Response.self, from: data)
        } catch {
            if let unreadablePayloadMessage {
                throw APIError.unreadablePayload(unreadablePayloadMessage)
            }
            throw error
        }
    }
}

private struct EmptyBody: Encodable {}

// MARK: - 更多功能（网络 / 定位 / eSIM / AT）

struct CellularPolicyStatus: Codable, Sendable {
    let forceOff: Bool
    let services: [String]

    enum CodingKeys: String, CodingKey {
        case forceOff = "force_off"
        case services
    }
}

struct NetworkTrafficSnapshot: Codable, Sendable {
    let available: Bool
    let interface: String?
    let rxBytes: UInt64
    let txBytes: UInt64
    let sessionRX: UInt64
    let sessionTX: UInt64
    let sessionTotal: UInt64
    let sampledAtMS: Int64
    let error: String?

    enum CodingKeys: String, CodingKey {
        case available, interface, error
        case rxBytes = "rx_bytes"
        case txBytes = "tx_bytes"
        case sessionRX = "session_rx_bytes"
        case sessionTX = "session_tx_bytes"
        case sessionTotal = "session_total_bytes"
        case sampledAtMS = "sampled_at_ms"
    }
}

struct USBProfileStatus: Codable, Sendable {
    let mode: String
    let uacEnabled: Bool
    let configuration: String
    let needsReconnect: Bool
    let message: String?

    enum CodingKeys: String, CodingKey {
        case mode
        case uacEnabled = "uac_enabled"
        case configuration
        case needsReconnect = "needs_reconnect"
        case message
    }
}

struct GPSControlResponse: Codable, Sendable {
    let enabled: Bool
    let lastFix: GPSFixSummary?

    enum CodingKeys: String, CodingKey {
        case enabled
        case lastFix = "last_fix"
    }
}

struct ATResult: Codable, Sendable {
    let response: String
}

struct ESIMOverview: Codable, Sendable {
    let cardType: String?
    let message: String?
    let chipInfo: ESIMChipInfo?
    let profiles: [ESIMProfileGroup]?

    enum CodingKeys: String, CodingKey {
        case cardType = "card_type"
        case message
        case chipInfo = "chip_info"
        case profiles
    }
}

struct ESIMChipInfo: Codable, Sendable {
    let skuName: String?
    let serialNumber: String?
    let firmware: String?
    let eids: [ESIMEID]?

    enum CodingKeys: String, CodingKey {
        case skuName = "sku_name"
        case serialNumber = "serial_number"
        case firmware
        case eids
    }
}

struct ESIMEID: Codable, Sendable, Identifiable {
    let eid: String?
    let aid: String?
    let freeNvram: String?
    let firmware: String?
    let specGuess: String?

    var id: String { eid ?? aid ?? UUID().uuidString }

    enum CodingKeys: String, CodingKey {
        case eid, aid, firmware
        case freeNvram = "free_nvram"
        case specGuess = "spec_guess"
    }
}

struct ESIMProfileGroup: Codable, Sendable {
    let eid: String?
    let aidHex: String?
    let profiles: [ESIMProfile]?

    enum CodingKeys: String, CodingKey {
        case eid
        case aidHex = "aid_hex"
        case profiles
    }
}

struct ESIMProfile: Codable, Sendable, Identifiable {
    let iccid: String?
    let name: String?
    let serviceProviderName: String?
    let state: Int?
    let stateText: String?

    var id: String { iccid ?? name ?? UUID().uuidString }
    var enabled: Bool { state == 1 }

    enum CodingKeys: String, CodingKey {
        case iccid, name, state
        case serviceProviderName = "service_provider_name"
        case stateText = "state_text"
    }
}

// MARK: - 更多功能接口

extension DJOneHubAPI {
    func cellularPolicy() async throws -> CellularPolicyStatus {
        try await get(path: "api/network/cellular-policy")
    }

    func setCellularPolicy(forceOff: Bool) async throws -> CellularPolicyStatus {
        try await postDecoded(path: "api/network/cellular-policy", body: ["force_off": forceOff])
    }

    func check4GRoute() async throws -> NetworkCheckResult {
        try await postDecoded(path: "api/network/check-4g", body: EmptyBody())
    }

    func checkProxyRoute() async throws -> NetworkCheckResult {
        try await postDecoded(path: "api/network/check-proxy", body: EmptyBody())
    }

    func rebootModule() async throws {
        try await post(path: "api/network/reboot-module", body: EmptyBody())
    }

    func networkTraffic() async throws -> NetworkTrafficSnapshot {
        try await get(path: "api/network/traffic")
    }

    func usbProfile() async throws -> USBProfileStatus {
        try await get(path: "api/usb/profile")
    }

    func setUSBProfile(_ mode: String) async throws -> USBProfileStatus {
        try await postDecoded(path: "api/usb/profile", body: ["mode": mode])
    }

    func gpsStart() async throws -> GPSControlResponse {
        try await postDecoded(path: "api/gps/start", body: EmptyBody())
    }

    func gpsStop() async throws -> GPSControlResponse {
        try await postDecoded(path: "api/gps/stop", body: EmptyBody())
    }

    func gpsRefresh() async throws -> GPSFixSummary {
        try await postDecoded(path: "api/gps/refresh", body: EmptyBody())
    }

    func executeAT(_ command: String) async throws -> ATResult {
        try await postDecoded(path: "api/at", body: ["command": command])
    }

    func refreshSMS() async throws {
        try await post(path: "api/sms/refresh", body: EmptyBody())
    }

    func clearModuleSMS() async throws {
        try await post(path: "api/sms/clear-module", body: EmptyBody())
    }

    func esimOverview() async throws -> ESIMOverview {
        try await get(path: "api/esim")
    }

    func switchESIM(iccid: String) async throws -> ESIMSwitchResult {
        try await postDecoded(path: "api/esim/switch", body: ["iccid": iccid])
    }

    func esimHealth() async throws -> ESIMHealth {
        try await get(path: "api/esim/health")
    }

    func esimNotes() async throws -> [String: ESIMNote] {
        let response: ESIMNotesResponse = try await get(path: "api/esim/notes")
        return response.notes
    }

    func saveESIMNote(iccid: String, label: String, phone: String, tags: String) async throws {
        try await post(
            path: "api/esim/notes",
            body: ["iccid": iccid, "label": label, "phone": phone, "tags": tags]
        )
    }

    func renameESIMProfile(iccid: String, name: String) async throws {
        try await patch(path: "api/esim/profile", body: ["iccid": iccid, "name": name])
    }

    func deleteESIMProfile(iccid: String) async throws {
        try await delete(path: "api/esim/profile", body: ["iccid": iccid])
    }

    func probeESIMPhonebook() async throws -> ESIMPhonebookProbe {
        try await postDecoded(path: "api/esim/phonebook/probe", body: EmptyBody())
    }

    func networkDiagnostic() async throws -> NetworkDiagnostic {
        try await get(path: "api/network")
    }
}


// MARK: - 网络诊断与 eSIM 补充模型

struct NetworkDiagnostic: Codable, Sendable {
    let usbnetMode: String?
    let usbcfg: String?
    let pdpContexts: [PDPContext]?
    let activeContexts: [Int]?
    let pdpAddresses: [String]?
    let macInterfaces: [MacNetInterface]?
    let defaultRoute: MacDefaultRoute?
    let usbNetworkPresent: Bool
    let usbDevice: USBDeviceStatus?
    let errors: [String: String]?

    enum CodingKeys: String, CodingKey {
        case usbcfg, errors
        case usbnetMode = "usbnet_mode"
        case pdpContexts = "pdp_contexts"
        case activeContexts = "active_contexts"
        case pdpAddresses = "pdp_addresses"
        case macInterfaces = "mac_interfaces"
        case defaultRoute = "default_route"
        case usbNetworkPresent = "usb_network_present"
        case usbDevice = "usb_device"
    }
}

struct PDPContext: Codable, Sendable {
    let id: Int?
    let pdn: String?
    let apn: String?
}

struct MacNetInterface: Codable, Sendable {
    let name: String?
    let status: String?
    let ipv4: String?
    let mac: String?
    let kind: String?
}

struct MacDefaultRoute: Codable, Sendable {
    let interface: String?
    let gateway: String?
}

struct USBDeviceStatus: Codable, Sendable {
    let vendor: String?
    let product: String?
    let vendorID: String?
    let productID: String?
    let mode: String?

    enum CodingKeys: String, CodingKey {
        case vendor, product, mode
        case vendorID = "vendor_id"
        case productID = "product_id"
    }
}

struct ESIMSwitchResult: Codable, Sendable {
    let switchAccepted: Bool?
    let phase: String?
    let targetICCID: String?
    let recoveryPending: Bool?
    let moduleRebootRequested: Bool?
    let moduleRebootWarning: String?
    let reconnectWaitSeconds: Int?

    enum CodingKeys: String, CodingKey {
        case phase
        case switchAccepted = "switch_accepted"
        case targetICCID = "target_iccid"
        case recoveryPending = "recovery_pending"
        case moduleRebootRequested = "module_reboot_requested"
        case moduleRebootWarning = "module_reboot_warning"
        case reconnectWaitSeconds = "reconnect_wait_seconds"
    }
}

struct ESIMHealth: Codable, Sendable {
    let ok: Bool?
    let message: String?
    let activeProfile: ESIMProfile?
    let moduleICCID: String?
    let imsi: String?
    let operatorName: String?
    let registration: String?
    let registered: Bool?
    let signalDBM: Int?
    let networkMode: String?

    enum CodingKeys: String, CodingKey {
        case ok, message, registration, registered, imsi
        case activeProfile = "active_profile"
        case moduleICCID = "module_iccid"
        case operatorName = "operator"
        case signalDBM = "signal_dbm"
        case networkMode = "network_mode"
    }
}

struct ESIMNote: Codable, Sendable {
    let label: String?
    let phone: String?
    let tags: String?
}

struct ESIMNotesResponse: Codable, Sendable {
    let notes: [String: ESIMNote]
}

struct ESIMPhonebookProbe: Codable, Sendable {
    let storageSupported: Bool?
    let storageSelected: Bool?
    let readSupported: Bool?
    let writeSupported: Bool?
    let storageStatus: String?

    enum CodingKeys: String, CodingKey {
        case storageSupported = "storage_supported"
        case storageSelected = "storage_selected"
        case readSupported = "read_supported"
        case writeSupported = "write_supported"
        case storageStatus = "storage_status"
    }
}


extension ESIMProfile {
    /// 展示名：与网页端 profileDisplayName 一致
    var displayName: String {
        name ?? serviceProviderName ?? iccid ?? "未命名 Profile"
    }
}

struct ESIMDownloadResult: Codable, Sendable {
    let message: String?
}

extension DJOneHubAPI {
    func downloadESIMProfile(
        smdp: String,
        matchingID: String,
        confirmationCode: String,
        imei: String,
        aid: String
    ) async throws -> ESIMDownloadResult {
        try await postDecoded(
            path: "api/esim/download",
            body: [
                "smdp": smdp,
                "matching_id": matchingID,
                "confirmation_code": confirmationCode,
                "imei": imei,
                "aid": aid,
            ]
        )
    }
}


// Go's time.Time JSON encoding uses RFC3339Nano, which may include up to nine
// fractional-second digits. JSONDecoder's built-in .iso8601 strategy rejects
// fractional seconds, so accept both plain and fractional forms here.
private func parseDJOneHubISO8601Date(_ raw: String) -> Date? {
    let plain = ISO8601DateFormatter()
    plain.formatOptions = [.withInternetDateTime]
    if let date = plain.date(from: raw) {
        return date
    }
    let fractional = ISO8601DateFormatter()
    fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    if let date = fractional.date(from: raw) {
        return date
    }
    guard let dot = raw.firstIndex(of: ".") else {
        return nil
    }
    let fractionalStart = raw.index(after: dot)
    var fractionalEnd = fractionalStart
    while fractionalEnd < raw.endIndex, raw[fractionalEnd].isNumber {
        fractionalEnd = raw.index(after: fractionalEnd)
    }
    let digits = raw[fractionalStart..<fractionalEnd]
    guard !digits.isEmpty else {
        return nil
    }
    var millis = String(digits.prefix(3))
    while millis.count < 3 {
        millis.append("0")
    }
    let normalized = String(raw[..<dot]) + "." + millis + String(raw[fractionalEnd...])
    return fractional.date(from: normalized)
}

// MARK: - 本地持久化接口

private struct ThreadReadPayload: Encodable, Sendable {
    let simID: Int64?
    let unknownSim: Bool
    let peer: String

    enum CodingKeys: String, CodingKey {
        case peer
        case simID = "sim_id"
        case unknownSim = "unknown_sim"
    }
}

private struct MessageSendPayload: Encodable, Sendable {
    let phone: String
    let message: String
    let clientRequestID: String

    enum CodingKeys: String, CodingKey {
        case phone, message
        case clientRequestID = "client_request_id"
    }
}

private struct DeleteMessagesPayload: Encodable, Sendable {
    let scope: String
    let simID: Int64?
    let unknownSim: Bool
    let ids: [String]?

    enum CodingKeys: String, CodingKey {
        case scope, ids
        case simID = "sim_id"
        case unknownSim = "unknown_sim"
    }
}

private struct ContactResolveResponse: Codable, Sendable {
    let contact: LocalContactDTO?
}

private struct RecordingRegisterPayload: Encodable, Sendable {
    let fileName: String
    let callID: String?
    let simID: Int64?
    let startedAt: Date
    let durationMS: Int64?
    let sizeBytes: Int64?

    enum CodingKeys: String, CodingKey {
        case fileName = "file_name"
        case callID = "call_id"
        case simID = "sim_id"
        case startedAt = "started_at"
        case durationMS = "duration_ms"
        case sizeBytes = "size_bytes"
    }
}

extension DJOneHubAPI {
    private func requestURL(_ path: String, query: [URLQueryItem] = []) -> URL {
        guard var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else {
            return baseURL.appending(path: path)
        }
        var basePath = comps.path
        if !basePath.hasSuffix("/") { basePath += "/" }
        comps.path = basePath + path
        if !query.isEmpty {
            comps.queryItems = query.filter { $0.value != nil }
        }
        return comps.url ?? baseURL.appending(path: path)
    }

    private func getQuery<T: Decodable>(_ path: String, _ query: [URLQueryItem] = []) async throws -> T {
        var request = URLRequest(url: requestURL(path, query: query))
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.timeoutInterval = 8
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else { throw APIError.invalidResponse }
        guard (200..<300).contains(http.statusCode) else {
            let message = (try? Self.decoder.decode(APIErrorPayload.self, from: data))?.error
            throw APIError.http(http.statusCode, message)
        }
        return try Self.decoder.decode(T.self, from: data)
    }

    private func sendDecoded<Response: Decodable, Body: Encodable>(
        method: String,
        path: String,
        body: Body,
        timeout: TimeInterval = 10
    ) async throws -> Response {
        var request = URLRequest(url: requestURL(path))
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try Self.encoder.encode(body)
        request.timeoutInterval = timeout
        let (data, response) = try await URLSession.shared.data(for: request)
        guard let http = response as? HTTPURLResponse else { throw APIError.invalidResponse }
        guard (200..<300).contains(http.statusCode) else {
            let message = (try? Self.decoder.decode(APIErrorPayload.self, from: data))?.error
            throw APIError.http(http.statusCode, message)
        }
        return try Self.decoder.decode(Response.self, from: data)
    }

    // SIM
    func sims() async throws -> SIMListResponse {
        try await getQuery("api/sims")
    }

    func renameSIM(id: Int64, displayName: String) async throws -> SIMInfo {
        try await sendDecoded(method: "PATCH", path: "api/sims/\(id)", body: ["display_name": displayName])
    }

    // Messages
    func messageThreads(simID: Int64? = nil, unknownSim: Bool = false) async throws -> [ThreadSummary] {
        var query = [URLQueryItem(name: "limit", value: "300")]
        if unknownSim {
            query.append(URLQueryItem(name: "unknown", value: "1"))
        } else if let simID {
            query.append(URLQueryItem(name: "sim_id", value: String(simID)))
        }
        let response: MessageThreadsResponse = try await getQuery("api/messages/threads", query)
        return response.threads
    }

    func messageThread(
        simID: Int64?,
        unknownSim: Bool,
        peer: String,
        before: Date? = nil,
        limit: Int = 200
    ) async throws -> MessageThreadResponse {
        var query = [
            URLQueryItem(name: "peer", value: peer),
            URLQueryItem(name: "limit", value: String(limit)),
        ]
        if unknownSim || simID == nil {
            query.append(URLQueryItem(name: "unknown", value: "1"))
        } else if let simID {
            query.append(URLQueryItem(name: "sim_id", value: String(simID)))
        }
        if let before {
            let formatter = ISO8601DateFormatter()
            formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            query.append(URLQueryItem(name: "before", value: formatter.string(from: before)))
        }
        return try await getQuery("api/messages/thread", query)
    }

    func markThreadRead(simID: Int64?, unknownSim: Bool, peer: String) async throws {
        let payload = ThreadReadPayload(simID: unknownSim ? nil : simID, unknownSim: unknownSim || simID == nil, peer: peer)
        try await post(path: "api/messages/thread/read", body: payload)
    }

    func sendMessage(phone: String, message: String, clientRequestID: String) async throws -> MessageSendResponse {
        try await sendDecoded(
            method: "POST",
            path: "api/messages/send",
            body: MessageSendPayload(phone: phone, message: message, clientRequestID: clientRequestID),
            timeout: 60
        )
    }

    func deleteLocalMessages(
        scope: String,
        simID: Int64? = nil,
        unknownSim: Bool = false,
        ids: [String]? = nil
    ) async throws -> MessageDeleteResponse {
        try await sendDecoded(
            method: "DELETE",
            path: "api/messages",
            body: DeleteMessagesPayload(scope: scope, simID: simID, unknownSim: unknownSim, ids: ids)
        )
    }

    // Contacts
    func contacts(query: String = "") async throws -> [LocalContactDTO] {
        var items: [URLQueryItem] = []
        if !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            items.append(URLQueryItem(name: "query", value: query))
        }
        let response: ContactsResponse = try await getQuery("api/contacts", items)
        return response.contacts
    }

    func createContact(_ payload: ContactInputPayload) async throws -> LocalContactDTO {
        try await postDecoded(path: "api/contacts", body: payload)
    }

    func updateContact(id: String, payload: ContactInputPayload) async throws -> LocalContactDTO {
        try await sendDecoded(method: "PUT", path: "api/contacts/\(id)", body: payload)
    }

    func deleteContact(id: String) async throws {
        try await send(method: "DELETE", path: "api/contacts/\(id)", body: EmptyBody())
    }

    func resolveContact(number: String) async throws -> LocalContactDTO? {
        let response: ContactResolveResponse = try await getQuery(
            "api/contacts/resolve",
            [URLQueryItem(name: "number", value: number)]
        )
        return response.contact
    }

    func syncSystemContacts(_ contacts: [SystemContactPayload]) async throws -> ContactSyncResult {
        try await postDecoded(
            path: "api/contacts/system-sync",
            body: ["contacts": contacts],
            timeout: 30
        )
    }

    func importSIMPhonebook(storage: String = "all") async throws -> SIMPhonebookImportResponse {
        try await postDecoded(path: "api/contacts/sim/import", body: ["storage": storage], timeout: 45)
    }

    func exportSIMPhonebook(storage: String, items: [SIMPhonebookWriteItem]) async throws -> SIMPhonebookExportResponse {
        try await postDecoded(
            path: "api/contacts/sim/export",
            body: SIMPhonebookExportRequest(storage: storage, items: items),
            timeout: 60
        )
    }

    // Calls / recordings
    func callsHistory(limit: Int = 250) async throws -> [CallRecord] {
        let response: CallsHistoryResponse = try await getQuery(
            "api/calls/history",
            [URLQueryItem(name: "limit", value: String(limit))]
        )
        return response.calls
    }

    func clearCallHistory() async throws -> DeleteCountResponse {
        try await sendDecoded(method: "DELETE", path: "api/calls", body: EmptyBody())
    }

    func recordings() async throws -> [RecordingRecord] {
        let response: RecordingsResponse = try await getQuery("api/recordings")
        return response.recordings
    }

    func registerRecording(
        fileName: String,
        callID: String?,
        simID: Int64?,
        startedAt: Date,
        durationMS: Int64?,
        sizeBytes: Int64?
    ) async throws {
        let payload = RecordingRegisterPayload(
            fileName: fileName, callID: callID, simID: simID,
            startedAt: startedAt, durationMS: durationMS, sizeBytes: sizeBytes
        )
        let _: RecordingRecord = try await postDecoded(path: "api/recordings/register", body: payload)
    }
}
