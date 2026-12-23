import Foundation
import Contacts
import Combine

/// 非隔离的联系人读取器：避免 MainActor 持有 CNContactStore 引发 Swift 6 并发检查。
/// 只负责从 macOS 系统通讯录读取快照，并上传给本机后台的本地通讯录。
struct ContactFetcher: Sendable {
    func requestAccess() async throws -> Bool {
        try await CNContactStore().requestAccess(for: .contacts)
    }

    func fetchAll() throws -> [SystemContactPayload] {
        let store = CNContactStore()
        let keys: [CNKeyDescriptor] = [
            CNContactGivenNameKey,
            CNContactFamilyNameKey,
            CNContactOrganizationNameKey,
            CNContactPhoneNumbersKey,
            CNContactEmailAddressesKey,
            CNContactThumbnailImageDataKey,
            CNContactIdentifierKey,
        ] as [CNKeyDescriptor]
        let request = CNContactFetchRequest(keysToFetch: keys)
        request.sortOrder = .userDefault
        var result: [SystemContactPayload] = []
        try store.enumerateContacts(with: request) { contact, _ in
            // 中文姓名按「姓在前名在后」显示（张三），西文保持「名在前」（John Smith）
            let given = contact.givenName
            let family = contact.familyName
            let cjk = Self.containsCJK(given + family)
            let name: String
            if cjk {
                name = [family, given].filter { !$0.isEmpty }.joined(separator: "")
            } else {
                name = [given, family].filter { !$0.isEmpty }.joined(separator: " ")
            }
            let organization = contact.organizationName.trimmingCharacters(in: .whitespacesAndNewlines)
            let phones = contact.phoneNumbers.compactMap { entry -> SystemContactPhonePayload? in
                let raw = entry.value.stringValue.trimmingCharacters(in: .whitespacesAndNewlines)
                guard !raw.isEmpty else { return nil }
                return SystemContactPhonePayload(number: raw, label: entry.label ?? "")
            }
            guard (!name.isEmpty || !organization.isEmpty || !phones.isEmpty) else { return }
            let display = !name.isEmpty ? name : organization
            let emails = contact.emailAddresses.compactMap { entry -> SystemContactEmailPayload? in
                let value = (entry.value as String).trimmingCharacters(in: .whitespacesAndNewlines)
                guard !value.isEmpty else { return nil }
                return SystemContactEmailPayload(email: value, label: entry.label ?? "")
            }
            result.append(SystemContactPayload(
                identifier: contact.identifier,
                name: display,
                givenName: given,
                familyName: family,
                organization: organization,
                phones: phones,
                emails: emails,
                photoData: contact.thumbnailImageData
            ))
        }
        return result
    }

    private static func containsCJK(_ text: String) -> Bool {
        text.unicodeScalars.contains { scalar in
            switch scalar.value {
            case 0x4E00...0x9FFF,   // CJK 统一表意文字
                 0x3400...0x4DBF,   // 扩展 A
                 0xF900...0xFAFF,   // 兼容表意文字
                 0x3040...0x30FF:   // 日文假名（常见于联系人备注）
                return true
            default:
                return false
            }
        }
    }
}

/// 本地通讯录数据中心：数据来自后台 SQLite（系统通讯录作为导入源同步进去），
/// 权限被拒或离线时仍保留上次导入的本地联系人。
@MainActor
final class ContactStore: ObservableObject {
    struct Contact: Identifiable, Equatable, Sendable {
        let id: String
        let name: String
        let phones: [String]
        let emails: [String]
        let photoData: Data?
        var sources: [String] = []
    }

    @Published var contacts: [Contact] = []
    @Published var isAuthorized = false
    @Published var authError: String?
    @Published var isSyncing = false

    private let api: DJOneHubAPI
    private let fetcher = ContactFetcher()

    init(api: DJOneHubAPI = DJOneHubAPI(baseURL: URL(string: "http://127.0.0.1:7575/")!)) {
        self.api = api
    }

    nonisolated static func normalized(_ phone: String) -> String {
        var value = phone.filter { $0.isNumber || $0 == "+" }
        if value.hasPrefix("+86") {
            value = String(value.dropFirst(3))
        } else if value.hasPrefix("86"), value.count > 11 {
            value = String(value.dropFirst(2))
        }
        return value
    }

    /// 读取本地通讯录（后台 SQLite）。不依赖系统通讯录权限。
    func load() async {
        do {
            let items = try await api.contacts()
            contacts = items.map { item in
                Contact(
                    id: item.id,
                    name: item.name,
                    phones: item.phones,
                    emails: item.emails,
                    photoData: item.photoData,
                    sources: item.sources ?? []
                )
            }
            authError = nil
        } catch {
            authError = error.localizedDescription
        }
    }

    /// 首次/手动授权系统通讯录：授权成功后读取快照并同步到本地库。
    func requestAccess() async {
        do {
            let granted = try await fetcher.requestAccess()
            isAuthorized = granted
            if granted {
                authError = nil
                await load()
                await syncSystemContacts()
            } else {
                authError = "未获得通讯录访问权限，仅显示已导入的本地联系人"
                await load()
            }
        } catch {
            authError = error.localizedDescription
            await load()
        }
    }

    /// 重新读取 macOS 系统通讯录并做一次完整快照同步。
    @discardableResult
    func refreshFromSystem() async -> Bool {
        guard isAuthorized else {
            authError = "需要授权访问系统通讯录"
            return false
        }
        isSyncing = true
        defer { isSyncing = false }
        do {
            let snapshot = try fetcher.fetchAll()
            _ = try await api.syncSystemContacts(snapshot)
            await load()
            return true
        } catch {
            authError = error.localizedDescription
            await load()
            return false
        }
    }

    private func syncSystemContacts() async {
        guard isAuthorized else { return }
        isSyncing = true
        defer { isSyncing = false }
        do {
            let snapshot = try fetcher.fetchAll()
            _ = try await api.syncSystemContacts(snapshot)
            await load()
        } catch {
            authError = error.localizedDescription
        }
    }

    /// 精确匹配，再退化为长号码后缀匹配（≥7 位）。返回完整联系人（含照片/邮箱）。
    func contact(for number: String) -> Contact? {
        let target = Self.normalized(number)
        guard !target.isEmpty else { return nil }
        for contact in contacts where contact.phones.contains(where: { Self.normalized($0) == target }) {
            return contact
        }
        guard target.count >= 7 else { return nil }
        let suffix = String(target.suffix(7))
        for contact in contacts {
            for phone in contact.phones {
                let normalized = Self.normalized(phone)
                if normalized.count >= 7 && normalized.hasSuffix(suffix) {
                    return contact
                }
            }
        }
        return nil
    }

    func name(for number: String) -> String? {
        contact(for: number)?.name
    }

    /// 通话记录/短信/来电界面统一使用的显示名。
    func displayName(for number: String?) -> String {
        guard let number, !number.isEmpty else { return "未知号码" }
        return name(for: number) ?? number
    }

    @discardableResult
    func createContact(name: String, phones: [String], emails: [String]) async throws -> Contact? {
        let payload = ContactInputPayload(
            name: name, givenName: nil, familyName: nil, organization: nil,
            note: nil, phones: phones, emails: emails, photoData: nil
        )
        let saved = try await api.createContact(payload)
        await load()
        return contacts.first(where: { $0.id == saved.id })
    }

    @discardableResult
    func updateContact(id: String, name: String, phones: [String], emails: [String]) async throws -> Contact? {
        let payload = ContactInputPayload(
            name: name, givenName: nil, familyName: nil, organization: nil,
            note: nil, phones: phones, emails: emails, photoData: nil
        )
        let saved = try await api.updateContact(id: id, payload: payload)
        await load()
        return contacts.first(where: { $0.id == saved.id })
    }

    func deleteContact(id: String) async throws {
        try await api.deleteContact(id: id)
        await load()
    }

    func importSIMPhonebook(storage: String = "all") async throws -> SIMPhonebookImportResponse {
        let result = try await api.importSIMPhonebook(storage: storage)
        await load()
        return result
    }
}
