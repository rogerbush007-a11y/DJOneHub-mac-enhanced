import SwiftUI
import AppKit

// MARK: - 本地通讯录（系统通讯录作为导入源）

struct ContactsView: View {
    @EnvironmentObject private var calls: CallCenter
    @EnvironmentObject private var contacts: ContactStore
    let onComposeSMS: (String) -> Void

    @State private var search = ""
    @State private var selected: ContactStore.Contact?
    @State private var refreshing = false
    @State private var importing = false
    @State private var statusText: String?
    @State private var errorText: String?
    @State private var showingAdd = false
    @State private var editingContact: ContactStore.Contact?
    @State private var showSIMImportConfirm = false

    private var filtered: [ContactStore.Contact] {
        let query = search.trimmingCharacters(in: .whitespaces)
        guard !query.isEmpty else { return contacts.contacts }
        return contacts.contacts.filter {
            $0.name.localizedCaseInsensitiveContains(query)
                || $0.phones.contains { $0.contains(query) }
                || $0.emails.contains { $0.localizedCaseInsensitiveContains(query) }
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Text(L10n.t("通讯录"))
                    .font(.title3.weight(.semibold))
                Spacer()
                Text(L10n.f("%@ 位联系人", String(contacts.contacts.count)))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Button {
                    showingAdd = true
                } label: {
                    Image(systemName: "plus")
                        .font(.body.weight(.semibold))
                }
                .buttonStyle(.plain)
                .help(L10n.t("新建本地联系人"))

                Button {
                    Task { await refresh() }
                } label: {
                    if refreshing {
                        ProgressView().controlSize(.small)
                    } else {
                        Image(systemName: "arrow.clockwise")
                            .font(.body.weight(.semibold))
                    }
                }
                .buttonStyle(.plain)
                .disabled(refreshing)
                .help(L10n.t("刷新同步本机系统通讯录"))

                Menu {
                    Button(L10n.t("从系统通讯录刷新")) {
                        Task { await refresh() }
                    }
                    Button(L10n.t("导入 SIM / 模块电话本…")) {
                        showSIMImportConfirm = true
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                        .font(.body.weight(.semibold))
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)

            if !contacts.isAuthorized {
                HStack(spacing: 8) {
                    Image(systemName: "person.crop.circle.badge.questionmark")
                        .foregroundStyle(.orange)
                    Text(L10n.t("未授权系统通讯录，仍显示本地已导入联系人"))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Button(L10n.t("授权并同步")) {
                        Task { await contacts.requestAccess() }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(.mini)
                }
                .padding(.horizontal, 14)
                .padding(.bottom, 8)
            }

            if importing {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text(L10n.t("正在读取 SIM / 模块电话本…"))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    Spacer()
                }
                .padding(.horizontal, 14)
                .padding(.bottom, 8)
            } else if let statusText {
                Text(statusText)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 14)
                    .padding(.bottom, 8)
            } else if let errorText {
                Text(errorText)
                    .font(.caption)
                    .foregroundStyle(.red)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 14)
                    .padding(.bottom, 8)
            } else {
                Text(L10n.t("本地通讯录保存在本机；系统通讯录仅作为导入源"))
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 14)
                    .padding(.bottom, 8)
            }

            Divider()

            if let selected {
                ContactDetailView(
                    contact: selected,
                    onBack: { self.selected = nil },
                    onComposeSMS: onComposeSMS,
                    onEdit: { editingContact = selected },
                    onDeleted: {
                        self.selected = nil
                        Task { await contacts.load() }
                    }
                )
            } else {
                HStack {
                    Spacer(minLength: 0)
                    LocalContactSearchField(placeholder: L10n.t("搜索姓名、号码或邮箱"), text: $search)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 8)

                if filtered.isEmpty {
                    Spacer()
                    VStack(spacing: 10) {
                        Image(systemName: "person.crop.circle")
                            .font(.system(size: 30))
                            .foregroundStyle(.secondary)
                        Text(contacts.contacts.isEmpty ? L10n.t("通讯录为空") : L10n.t("没有匹配的联系人"))
                            .font(.body)
                            .foregroundStyle(.secondary)
                        if contacts.contacts.isEmpty {
                            Button(L10n.t("从系统通讯录导入")) {
                                Task { await contacts.requestAccess() }
                            }
                            .buttonStyle(.borderedProminent)
                            .controlSize(.regular)
                        }
                    }
                    Spacer()
                } else {
                    ScrollView {
                        LazyVStack(spacing: 8) {
                            ForEach(filtered) { contact in
                                Button {
                                    selected = contact
                                } label: {
                                    HStack(spacing: 10) {
                                        ContactAvatarView(photoData: contact.photoData, name: contact.name, size: 36)
                                        VStack(alignment: .leading, spacing: 2) {
                                            HStack(spacing: 6) {
                                                Text(contact.name)
                                                    .font(.body.weight(.medium))
                                                    .lineLimit(1)
                                                ContactSourceBadges(sources: contact.sources)
                                            }
                                            Text(contact.phones.first ?? contact.emails.first ?? "")
                                                .font(.footnote)
                                                .foregroundStyle(.secondary)
                                                .lineLimit(1)
                                        }
                                        Spacer()
                                        Image(systemName: "chevron.right")
                                            .font(.system(size: 12, weight: .semibold))
                                            .foregroundStyle(.tertiary)
                                    }
                                    .modifier(PhoneCard())
                                    .contentShape(Rectangle())
                                }
                                .buttonStyle(.plain)
                            }
                        }
                        .padding(12)
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task { await contacts.load() }
        .sheet(isPresented: $showingAdd) {
            ContactEditSheet(contact: nil) { saved in
                showingAdd = false
                Task {
                    await contacts.load()
                    if let saved, let match = contacts.contacts.first(where: { $0.id == saved.id }) {
                        selected = match
                    }
                }
            } onCancel: {
                showingAdd = false
            }
        }
        .sheet(item: $editingContact) { contact in
            ContactEditSheet(contact: contact) { saved in
                editingContact = nil
                Task {
                    await contacts.load()
                    if let saved, let match = contacts.contacts.first(where: { $0.id == saved.id }) {
                        selected = match
                    } else {
                        selected = nil
                    }
                }
            } onCancel: {
                editingContact = nil
            }
        }
        .alert(L10n.t("导入 SIM / 模块电话本？"), isPresented: $showSIMImportConfirm) {
            Button(L10n.t("导入")) {
                Task { await importPhonebook() }
            }
            Button(L10n.t("取消"), role: .cancel) {}
        } message: {
            Text(L10n.t("将读取 SIM 卡（SM）和模块（ME）电话本并导入本地通讯录；会自动跳过 eSIM Profile 备注条目，不改写卡片内容。"))
        }
    }

    private func refresh() async {
        refreshing = true
        defer { refreshing = false }
        errorText = nil
        if !contacts.isAuthorized {
            await contacts.requestAccess()
        } else {
            let ok = await contacts.refreshFromSystem()
            if ok {
                statusText = L10n.t("已从系统通讯录同步")
            } else {
                errorText = contacts.authError
            }
        }
        if let authError = contacts.authError, !contacts.isAuthorized {
            errorText = authError
        }
    }

    private func importPhonebook() async {
        importing = true
        statusText = nil
        errorText = nil
        defer { importing = false }
        do {
            let response = try await contacts.importSIMPhonebook(storage: "all")
            if response.storages.isEmpty {
                statusText = L10n.t("当前没有可读取的电话本条目")
            } else {
                let parts = response.storages.map { item in
                    "\(item.storage)：导入 \(item.import.imported)，跳过备注 \(item.import.skipped)（\(item.used)/\(item.total)）"
                }
                statusText = L10n.t("已导入 SIM/模块电话本：") + parts.joined(separator: "；")
            }
        } catch {
            errorText = error.localizedDescription
        }
    }
}

private struct ContactSourceBadges: View {
    let sources: [String]

    private var labels: [String] {
        var out: [String] = []
        if sources.contains("sim") { out.append("SIM") }
        if sources.contains("system") { out.append(L10n.t("系统")) }
        if sources.contains("manual") || sources.isEmpty { out.append(L10n.t("本地")) }
        return out
    }

    var body: some View {
        HStack(spacing: 4) {
            ForEach(labels, id: \.self) { label in
                Text(label)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 1)
                    .background(Capsule().fill(Color(nsColor: .controlBackgroundColor)))
            }
        }
    }
}

private struct ContactDetailView: View {
    @EnvironmentObject private var calls: CallCenter
    @EnvironmentObject private var contacts: ContactStore
    let contact: ContactStore.Contact
    let onBack: () -> Void
    let onComposeSMS: (String) -> Void
    let onEdit: () -> Void
    let onDeleted: () -> Void

    @State private var exportStatus: String?
    @State private var exportError: String?
    @State private var exporting = false
    @State private var showingDeleteConfirm = false

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Button(action: onBack) {
                    Image(systemName: "chevron.left")
                        .font(.body.weight(.semibold))
                        .padding(.trailing, 2)
                    Text(L10n.t("通讯录"))
                        .font(.system(size: 14, weight: .medium))
                }
                .buttonStyle(.plain)
                .foregroundStyle(Color.accentColor)
                Spacer()
                Button(action: onEdit) {
                    Text(L10n.t("编辑"))
                        .font(.system(size: 13, weight: .medium))
                }
                .buttonStyle(.plain)
                .foregroundStyle(Color.accentColor)
                Menu {
                    Button(L10n.t("复制到 SM（SIM 卡）")) {
                        Task { await exportToSIM(storage: "SM") }
                    }
                    Button(L10n.t("复制到 ME（模块）")) {
                        Task { await exportToSIM(storage: "ME") }
                    }
                    Divider()
                    Button(L10n.t("删除本地联系人"), role: .destructive) {
                        showingDeleteConfirm = true
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                        .font(.body.weight(.semibold))
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)

            Divider()

            ScrollView {
                VStack(spacing: 16) {
                    VStack(spacing: 8) {
                        ContactAvatarView(photoData: contact.photoData, name: contact.name, size: 76)
                        Text(contact.name)
                            .font(.system(size: 18, weight: .semibold))
                        ContactSourceBadges(sources: contact.sources)
                    }
                    .padding(.top, 16)

                    if exporting {
                        HStack(spacing: 6) {
                            ProgressView().controlSize(.small)
                            Text(L10n.t("正在写入电话本…"))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    if let exportStatus {
                        Text(exportStatus)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    if let exportError {
                        Text(exportError)
                            .font(.caption)
                            .foregroundStyle(.red)
                    }

                    if !contact.phones.isEmpty {
                        VStack(spacing: 0) {
                            ForEach(Array(contact.phones.enumerated()), id: \.offset) { index, phone in
                                HStack(spacing: 12) {
                                    Button {
                                        calls.dialNumber(phone)
                                    } label: {
                                        Image(systemName: "phone.fill")
                                            .font(.system(size: 14, weight: .semibold))
                                            .foregroundStyle(.white)
                                            .frame(width: 34, height: 34)
                                            .background(Circle().fill(PhoneStyle.green))
                                    }
                                    .buttonStyle(.plain)
                                    .help(L10n.f("呼叫 %@", phone))

                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(phone)
                                            .font(.system(size: 14, weight: .medium))
                                        Text(L10n.t("手机"))
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()

                                    Button {
                                        onComposeSMS(phone)
                                    } label: {
                                        Image(systemName: "message.fill")
                                            .font(.system(size: 14, weight: .semibold))
                                            .foregroundStyle(.white)
                                            .frame(width: 34, height: 34)
                                            .background(Circle().fill(Color.accentColor))
                                    }
                                    .buttonStyle(.plain)
                                    .help(L10n.f("发短信给 %@", phone))
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 10)
                                if index < contact.phones.count - 1 {
                                    Divider().padding(.leading, 60)
                                }
                            }
                        }
                        .modifier(PhoneCard())
                    }

                    if !contact.emails.isEmpty {
                        VStack(spacing: 0) {
                            ForEach(Array(contact.emails.enumerated()), id: \.offset) { index, email in
                                HStack(spacing: 12) {
                                    Image(systemName: "envelope.fill")
                                        .font(.system(size: 14, weight: .semibold))
                                        .foregroundStyle(.white)
                                        .frame(width: 34, height: 34)
                                        .background(Circle().fill(Color.accentColor))
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(email)
                                            .font(.system(size: 14, weight: .medium))
                                            .lineLimit(1)
                                        Text(L10n.t("邮箱"))
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 10)
                                if index < contact.emails.count - 1 {
                                    Divider().padding(.leading, 60)
                                }
                            }
                        }
                        .modifier(PhoneCard())
                    }
                }
                .padding(14)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .alert(L10n.t("删除本地联系人？"), isPresented: $showingDeleteConfirm) {
            Button(L10n.t("删除"), role: .destructive) {
                Task {
                    do {
                        try await contacts.deleteContact(id: contact.id)
                        onDeleted()
                    } catch {
                        exportError = error.localizedDescription
                    }
                }
            }
            Button(L10n.t("取消"), role: .cancel) {}
        } message: {
            Text(L10n.t("只会删除 DJOneHub 本地通讯录中的记录，不会修改 macOS 系统通讯录或 SIM 卡。"))
        }
    }

    private func exportToSIM(storage: String) async {
        guard let phone = contact.phones.first else {
            exportError = L10n.t("该联系人没有可写入电话本的号码")
            return
        }
        exporting = true
        exportStatus = nil
        exportError = nil
        defer { exporting = false }
        do {
            let item = SIMPhonebookWriteItem(contactID: contact.id, name: contact.name, number: phone)
            let result = try await calls.apiClient.exportSIMPhonebook(storage: storage, items: [item])
            if let indices = result.indices, !indices.isEmpty {
                exportStatus = L10n.t("已复制到 \(storage) 第 \(indices.map(String.init).joined(separator: ",")) 个索引")
            } else {
                exportStatus = L10n.f("已复制到 %@（%@ 条）", storage, String(result.written ?? 1))
            }
        } catch {
            exportError = error.localizedDescription
        }
    }
}

private struct ContactEditSheet: View {
    @EnvironmentObject private var contacts: ContactStore
    let contact: ContactStore.Contact?
    let onSave: (ContactStore.Contact?) -> Void
    let onCancel: () -> Void

    @State private var name: String
    @State private var phonesText: String
    @State private var emailsText: String
    @State private var saving = false
    @State private var errorText: String?

    init(
        contact: ContactStore.Contact?,
        onSave: @escaping (ContactStore.Contact?) -> Void,
        onCancel: @escaping () -> Void
    ) {
        self.contact = contact
        self.onSave = onSave
        self.onCancel = onCancel
        self._name = State(initialValue: contact?.name ?? "")
        self._phonesText = State(initialValue: (contact?.phones ?? []).joined(separator: "\n"))
        self._emailsText = State(initialValue: (contact?.emails ?? []).joined(separator: "\n"))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text(contact == nil ? L10n.t("新建本地联系人") : L10n.t("编辑本地联系人"))
                    .font(.headline)
                Spacer()
                Button(L10n.t("取消")) { onCancel() }
                    .buttonStyle(.plain)
                    .foregroundStyle(.secondary)
            }
            TextField(L10n.t("姓名"), text: $name)
                .textFieldStyle(.roundedBorder)
            Text(L10n.t("号码（每行一个）"))
                .font(.caption)
                .foregroundStyle(.secondary)
            TextEditor(text: $phonesText)
                .font(.body)
                .frame(height: 80)
                .border(Color.secondary.opacity(0.25))
            Text(L10n.t("邮箱（每行一个）"))
                .font(.caption)
                .foregroundStyle(.secondary)
            TextEditor(text: $emailsText)
                .font(.body)
                .frame(height: 60)
                .border(Color.secondary.opacity(0.25))
            if let errorText {
                Text(errorText)
                    .font(.caption)
                    .foregroundStyle(.red)
            }
            HStack {
                Spacer()
                Button(contact == nil ? L10n.t("创建") : L10n.t("保存")) {
                    Task { await save() }
                }
                .buttonStyle(.borderedProminent)
                .disabled(saving || name.trimmingCharacters(in: .whitespaces).isEmpty)
            }
        }
        .padding(16)
        .frame(width: 360)
    }

    private func save() async {
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        let phones = phonesText.split(whereSeparator: \.isNewline).map { String($0).trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        let emails = emailsText.split(whereSeparator: \.isNewline).map { String($0).trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        guard !trimmedName.isEmpty else { return }
        saving = true
        defer { saving = false }
        do {
            if let contact {
                let saved = try await contacts.updateContact(id: contact.id, name: trimmedName, phones: phones, emails: emails)
                onSave(saved)
            } else {
                let saved = try await contacts.createContact(name: trimmedName, phones: phones, emails: emails)
                onSave(saved)
            }
        } catch {
            errorText = error.localizedDescription
        }
    }
}

private struct LocalContactSearchField: View {
    let placeholder: String
    @Binding var text: String

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: "magnifyingglass")
                .font(.system(size: 12, weight: .medium))
                .foregroundStyle(.secondary)
            TextField(placeholder, text: $text)
                .textFieldStyle(.plain)
                .font(.system(size: 13))
        }
        .padding(.horizontal, 9)
        .frame(width: 250, height: 34)
        .background(
            RoundedRectangle(cornerRadius: 9, style: .continuous)
                .fill(Color(nsColor: .textBackgroundColor))
        )
    }
}
