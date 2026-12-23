import SwiftUI
import AppKit

// MARK: - 持久化短信界面（按 SIM + 对端号码分会话）

private struct ThreadSelection: Hashable {
    let simID: Int64?
    let unknownSim: Bool
    let peerRaw: String
    let peerNormalized: String

    var id: String { "\(simID.map(String.init) ?? "unknown")|\(peerNormalized)" }
}

struct MessagesView: View {
    @EnvironmentObject private var calls: CallCenter
    @EnvironmentObject private var contacts: ContactStore
    @Binding var pendingRecipient: String?

    @State private var threads: [ThreadSummary] = []
    @State private var sims: [SIMInfo] = []
    @State private var activeSimID: Int64?
    @State private var simFilter = "all"
    @State private var selected: ThreadSelection?
    @State private var messages: [MessageRecord] = []
    @State private var hasMoreMessages = false
    @State private var loadingOlder = false
    @State private var loading = false
    @State private var error: String?
    @State private var showingComposer = false
    @State private var composerRecipient = ""
    @State private var autoCleanupME = true
    @State private var showingClearLocalConfirm = false
    @State private var showingClearModuleConfirm = false
    @State private var threadRefreshToken = 0

    private var activeSimLabel: String {
        guard let activeSimID else { return "未确认 SIM" }
        return simLabel(activeSimID)
    }

    private func simLabel(_ id: Int64?) -> String {
        guard let id else { return "未知 SIM" }
        if let sim = sims.first(where: { $0.id == id }) {
            return sim.label
        }
        return "SIM #\(id)"
    }

    private func loadThreads() async {
        loading = true
        defer { loading = false }
        do {
            let simResponse = try await calls.apiClient.sims()
            sims = simResponse.sims
            activeSimID = simResponse.activeSimID
            let threadList: [ThreadSummary]
            if simFilter == "unknown" {
                threadList = try await calls.apiClient.messageThreads(unknownSim: true)
            } else if simFilter.hasPrefix("sim:"), let id = Int64(simFilter.dropFirst(4)) {
                threadList = try await calls.apiClient.messageThreads(simID: id)
            } else {
                threadList = try await calls.apiClient.messageThreads()
            }
            threads = threadList
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func loadMessages(_ selection: ThreadSelection, preserveOlder: Bool = false) async {
        do {
            let response = try await calls.apiClient.messageThread(
                simID: selection.simID,
                unknownSim: selection.unknownSim,
                peer: selection.peerNormalized,
                limit: 200
            )
            if preserveOlder, !messages.isEmpty, let firstNew = response.messages.first {
                let older = messages.filter { message in
                    message.occurredAt < firstNew.occurredAt
                        && !response.messages.contains(where: { $0.id == message.id })
                }
                messages = older + response.messages
            } else {
                messages = response.messages
                hasMoreMessages = response.hasMore
            }
            try? await calls.apiClient.markThreadRead(
                simID: selection.simID,
                unknownSim: selection.unknownSim,
                peer: selection.peerNormalized
            )
            error = nil
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func loadOlderMessages(_ selection: ThreadSelection) async {
        guard hasMoreMessages, !loadingOlder, let oldest = messages.first else { return }
        loadingOlder = true
        defer { loadingOlder = false }
        do {
            let response = try await calls.apiClient.messageThread(
                simID: selection.simID,
                unknownSim: selection.unknownSim,
                peer: selection.peerNormalized,
                before: oldest.occurredAt,
                limit: 200
            )
            let existingIDs = Set(messages.map(\.id))
            let older = response.messages.filter { !existingIDs.contains($0.id) }
            messages = older + messages
            hasMoreMessages = response.hasMore
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func refreshAll() async {
        await loadThreads()
        if let selected {
            await loadMessages(selected, preserveOlder: true)
        }
    }

    private func selectThread(_ thread: ThreadSummary) {
        let selection = ThreadSelection(
            simID: thread.simID,
            unknownSim: thread.simID == nil,
            peerRaw: thread.peerRaw,
            peerNormalized: thread.peerNormalized
        )
        selected = selection
    }

    private func selectAfterCompose(peer: String) async {
        let normalized = ContactStore.normalized(peer)
        if let all = try? await calls.apiClient.messageThreads() {
            threads = all
            if let match = all.first(where: { $0.peerNormalized == normalized }) {
                selectThread(match)
                return
            }
        }
        await loadThreads()
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                Text(L10n.t("短信"))
                    .font(.title3.weight(.semibold))
                Spacer()
                if let error {
                    Text(error)
                        .font(.caption)
                        .foregroundStyle(.red)
                        .lineLimit(1)
                }
                Menu {
                    Button(L10n.t("全部 SIM")) { simFilter = "all"; Task { await loadThreads() } }
                    ForEach(sims) { sim in
                        Button(sim.label + (sim.id == activeSimID ? "（当前）" : "")) {
                            simFilter = "sim:\(sim.id)"
                            Task { await loadThreads() }
                        }
                    }
                    Divider()
                    Button(L10n.t("未知 SIM")) { simFilter = "unknown"; Task { await loadThreads() } }
                } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "simcard.2")
                        Text(filterLabel)
                            .lineLimit(1)
                    }
                    .font(.caption.weight(.medium))
                }
                .menuStyle(.borderlessButton)
                .fixedSize()

                Button {
                    composerRecipient = ""
                    showingComposer = true
                } label: {
                    Image(systemName: "square.and.pencil")
                        .font(.body.weight(.semibold))
                }
                .buttonStyle(.plain)
                .help(L10n.t("撰写新短信"))

                Menu {
                    Button(L10n.t("清空本地短信…"), role: .destructive) {
                        showingClearLocalConfirm = true
                    }
                    Button(L10n.t("清空模块短信存储…"), role: .destructive) {
                        showingClearModuleConfirm = true
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                        .font(.body.weight(.semibold))
                }
                .menuStyle(.borderlessButton)
                .fixedSize()

                Button {
                    Task { await refreshAll() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                        .font(.body.weight(.semibold))
                }
                .buttonStyle(.plain)
                .disabled(loading)
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)

            HStack(spacing: 8) {
                Toggle(L10n.t("读取后自动清理模块短信"), isOn: $autoCleanupME)
                    .font(.caption)
                    .onChange(of: autoCleanupME) { enabled in
                        Task { try? await calls.apiClient.setSMSAutoCleanup(enabled) }
                    }
                Spacer()
                Text(activeSimID != nil ? L10n.f("当前 SIM：%@", activeSimLabel) : L10n.t("当前 SIM 未确认"))
                    .font(.caption2)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            .padding(.horizontal, 14)
            .padding(.bottom, 7)

            Divider()

            if let selected {
                ThreadView(
                    selection: selected,
                    messages: messages,
                    hasMore: hasMoreMessages,
                    loadingOlder: loadingOlder,
                    simLabel: simLabel(selected.simID),
                    activeSimID: activeSimID,
                    activeSimLabel: activeSimLabel,
                    onBack: {
                        self.selected = nil
                        Task { await loadThreads() }
                    },
                    onLoadOlder: {
                        await loadOlderMessages(selected)
                    },
                    onReload: {
                        await loadMessages(selected, preserveOlder: true)
                        await loadThreads()
                    },
                    simLabelProvider: { simLabel($0) }
                )
            } else {
                ScrollView {
                    LazyVStack(spacing: 8) {
                        ForEach(threads) { thread in
                            Button {
                                selectThread(thread)
                            } label: {
                                ConversationRowView(
                                    thread: thread,
                                    simLabel: simLabel(thread.simID)
                                )
                                .modifier(PhoneCard())
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(12)
                }
                .overlay {
                    if threads.isEmpty && !loading {
                        VStack(spacing: 8) {
                            Image(systemName: "message.fill")
                                .font(.system(size: 28))
                                .foregroundStyle(.secondary)
                            Text(L10n.t("暂无短信"))
                                .font(.body)
                                .foregroundStyle(.secondary)
                        }
                    }
                }
            }
        }
        .task {
            if let status = try? await calls.apiClient.smsStatus() {
                autoCleanupME = status.autoCleanupME
            }
            while !Task.isCancelled {
                await refreshAll()
                try? await Task.sleep(nanoseconds: 4_000_000_000)
            }
        }
        .task(id: selected) {
            guard let selected else {
                messages = []
                return
            }
            await loadMessages(selected)
        }
        .task(id: pendingRecipient) {
            if let pendingRecipient, !pendingRecipient.isEmpty {
                composerRecipient = pendingRecipient
                showingComposer = true
                self.pendingRecipient = nil
            }
        }
        .overlay {
            if showingComposer {
                ZStack {
                    Color.black.opacity(0.25)
                        .ignoresSafeArea()
                        .onTapGesture { showingComposer = false }
                    ComposeMessageView(
                        initialRecipient: composerRecipient,
                        onSent: { phone in
                            showingComposer = false
                            Task { await selectAfterCompose(peer: phone) }
                        },
                        onClose: { showingComposer = false }
                    )
                    .transition(.scale(scale: 0.96).combined(with: .opacity))
                }
                .animation(.easeInOut(duration: 0.18), value: showingComposer)
            }
        }
        .alert(L10n.t("清空本地短信？"), isPresented: $showingClearLocalConfirm) {
            Button(L10n.t("删除"), role: .destructive) {
                Task {
                    do {
                        _ = try await calls.apiClient.deleteLocalMessages(scope: "all")
                        selected = nil
                        await loadThreads()
                    } catch {
                        self.error = error.localizedDescription
                    }
                }
            }
            Button(L10n.t("取消"), role: .cancel) {}
        } message: {
            Text(L10n.t("只删除本机保存的短信历史，不会清理模块存储；已删除的短信可能不会从模块重新导入。"))
        }
        .alert(L10n.t("清空模块短信存储？"), isPresented: $showingClearModuleConfirm) {
            Button(L10n.t("删除"), role: .destructive) {
                Task {
                    do {
                        try await calls.apiClient.clearModuleSMS()
                    } catch {
                        self.error = error.localizedDescription
                    }
                }
            }
            Button(L10n.t("取消"), role: .cancel) {}
        } message: {
            Text(L10n.t("只删除 SIM 卡和模块存储中的短信，不会删除本机保存的短信历史。"))
        }
    }

    private var filterLabel: String {
        if simFilter == "unknown" { return L10n.t("未知 SIM") }
        if simFilter.hasPrefix("sim:"), let id = Int64(simFilter.dropFirst(4)) {
            return simLabel(id)
        }
        return L10n.t("全部 SIM")
    }
}

private struct ConversationRowView: View {
    @EnvironmentObject private var contacts: ContactStore
    let thread: ThreadSummary
    let simLabel: String

    var body: some View {
        HStack(spacing: 10) {
            ContactAvatarView(
                photoData: contacts.contact(for: thread.peerRaw)?.photoData,
                name: contacts.displayName(for: thread.peerRaw),
                size: 38
            )
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(contacts.displayName(for: thread.peerRaw))
                        .font(.body.weight(.semibold))
                        .lineLimit(1)
                    Text(simLabel)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 5)
                        .padding(.vertical, 1)
                        .background(Capsule().fill(Color(nsColor: .controlBackgroundColor)))
                        .lineLimit(1)
                }
                Text((thread.lastDirection == "outgoing" ? L10n.t("我：") : "") + thread.lastBody)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 6)
            VStack(alignment: .trailing, spacing: 4) {
                Text(smsShortTime(thread.lastOccurredAt))
                    .font(.caption)
                    .foregroundStyle(.secondary)
                if thread.unreadCount > 0 {
                    Text("\(thread.unreadCount)")
                        .font(.caption2.weight(.bold))
                        .foregroundStyle(.white)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 2)
                        .background(Capsule().fill(Color.accentColor))
                }
            }
        }
        .padding(.vertical, 2)
    }
}

private struct ThreadView: View {
    @EnvironmentObject private var contacts: ContactStore
    @EnvironmentObject private var calls: CallCenter
    let selection: ThreadSelection
    let messages: [MessageRecord]
    let hasMore: Bool
    let loadingOlder: Bool
    let simLabel: String
    let activeSimID: Int64?
    let activeSimLabel: String
    let onBack: () -> Void
    let onLoadOlder: () async -> Void
    let onReload: () async -> Void
    let simLabelProvider: (Int64?) -> String

    @State private var draft = ""
    @State private var sending = false
    @State private var sendError: String?
    @State private var pendingContent: String?

    private var peerTitle: String {
        contacts.displayName(for: selection.peerRaw)
    }

    private var lineWarning: String? {
        if selection.simID == nil {
            return L10n.f("该会话来自未知 SIM；回复将从当前线路 %@ 发送", activeSimLabel)
        }
        if let activeSimID, activeSimID != selection.simID {
            return L10n.f("当前活动线路为 %@；回复将从该线路发送，而不是此会话原本的 %@", activeSimLabel, simLabel)
        }
        return nil
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                Button(action: onBack) {
                    Image(systemName: "chevron.left")
                        .font(.system(size: 14, weight: .semibold))
                }
                .buttonStyle(.plain)
                ContactAvatarView(
                    photoData: contacts.contact(for: selection.peerRaw)?.photoData,
                    name: peerTitle,
                    size: 26
                )
                VStack(alignment: .leading, spacing: 1) {
                    Text(peerTitle)
                        .font(.system(size: 14, weight: .semibold))
                        .lineLimit(1)
                    HStack(spacing: 5) {
                        Text(selection.peerRaw)
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                        Text(simLabel)
                            .font(.caption2)
                            .foregroundStyle(.secondary)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Capsule().fill(Color(nsColor: .controlBackgroundColor)))
                    }
                }
                Spacer()
                Text(L10n.f("%@ 条", String(messages.count)))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 10)

            Divider()

            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(spacing: 7) {
                        if hasMore {
                            Button {
                                Task { await onLoadOlder() }
                            } label: {
                                HStack(spacing: 6) {
                                    if loadingOlder { ProgressView().controlSize(.mini) }
                                    Text(L10n.t("加载更早的短信"))
                                        .font(.caption)
                                }
                                .foregroundStyle(Color.accentColor)
                            }
                            .buttonStyle(.plain)
                            .disabled(loadingOlder)
                            .padding(.bottom, 4)
                        }
                        ForEach(messages) { message in
                            MessageRecordBubble(
                                message: message,
                                simLabel: simLabelProvider(message.simID)
                            )
                            .id(message.id)
                        }
                        if let pendingContent {
                            PendingBubble(content: pendingContent)
                                .id("pending-bubble")
                        }
                    }
                    .padding(12)
                }
                .onChange(of: messages.count) { _ in
                    if let last = messages.last {
                        withAnimation { proxy.scrollTo(last.id, anchor: .bottom) }
                    }
                }
                .onChange(of: pendingContent) { value in
                    if value != nil {
                        withAnimation { proxy.scrollTo("pending-bubble", anchor: .bottom) }
                    }
                }
            }

            Divider()

            if let sendError {
                Text(sendError)
                    .font(.caption)
                    .foregroundStyle(.red)
                    .padding(.horizontal, 12)
                    .padding(.top, 6)
            }
            if let lineWarning {
                Text(lineWarning)
                    .font(.caption2)
                    .foregroundStyle(.orange)
                    .padding(.horizontal, 12)
                    .padding(.top, 6)
            }

            HStack(spacing: 8) {
                TextField(L10n.t("回复短信…"), text: $draft, axis: .vertical)
                    .textFieldStyle(.plain)
                    .font(.body)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .background(
                        RoundedRectangle(cornerRadius: 12, style: .continuous)
                            .fill(Color(nsColor: .textBackgroundColor))
                    )
                    .lineLimit(1...4)
                    .onSubmit { send() }
                Button(action: send) {
                    Image(systemName: "arrow.up.circle.fill")
                        .font(.system(size: 25))
                        .foregroundStyle(
                            draft.trimmingCharacters(in: .whitespaces).isEmpty || sending
                                ? Color.secondary : Color.accentColor
                        )
                }
                .buttonStyle(.plain)
                .disabled(draft.trimmingCharacters(in: .whitespaces).isEmpty || sending)
            }
            .padding(10)
        }
    }

    private func send() {
        let content = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !content.isEmpty, !sending else { return }
        draft = ""
        sending = true
        sendError = nil
        pendingContent = content
        Task {
            defer {
                sending = false
                pendingContent = nil
            }
            do {
                let response = try await calls.apiClient.sendMessage(
                    phone: selection.peerRaw,
                    message: content,
                    clientRequestID: UUID().uuidString
                )
                if !response.sent {
                    sendError = (response.message?.error ?? L10n.t("短信未提交")) + "：" + (response.message?.status ?? "unknown")
                }
                await onReload()
            } catch {
                sendError = error.localizedDescription
                await onReload()
            }
        }
    }
}

private struct PendingBubble: View {
    let content: String

    var body: some View {
        HStack {
            Spacer(minLength: 46)
            VStack(alignment: .trailing, spacing: 4) {
                Text(content)
                    .font(.body)
                    .textSelection(.enabled)
                Text(L10n.t("发送中…"))
                    .font(.caption2)
                    .foregroundStyle(.white.opacity(0.8))
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(MessageRecordBubbleShape(sent: true).fill(Color.accentColor.opacity(0.65)))
            .foregroundStyle(.white)
        }
    }
}

private struct MessageRecordBubble: View {
    let message: MessageRecord
    let simLabel: String

    private var sent: Bool { message.isOutgoing }

    private var statusText: String? {
        guard sent else { return nil }
        switch message.status {
        case "pending": return L10n.t("发送中…")
        case "failed": return L10n.t("发送失败") + (message.error.map { "：\($0)" } ?? "")
        case "interrupted": return L10n.t("发送状态未知（后台曾中断）")
        case "submitted": return L10n.t("已提交到模块")
        default: return nil
        }
    }

    var body: some View {
        HStack {
            if sent { Spacer(minLength: 46) }
            VStack(alignment: sent ? .trailing : .leading, spacing: 4) {
                if !sent && message.simID == nil {
                    Text(simLabel)
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                }
                Text(message.body)
                    .font(.body)
                    .textSelection(.enabled)
                if !sent, let code = message.code, !code.isEmpty {
                    HStack(spacing: 8) {
                        Text(L10n.f("验证码 %@", code))
                            .font(.caption.weight(.semibold))
                        Button(L10n.t("复制")) {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setString(code, forType: .string)
                        }
                        .buttonStyle(.plain)
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(Color.accentColor)
                    }
                    .padding(.top, 1)
                }
                if let statusText {
                    Text(statusText)
                        .font(.caption2)
                        .foregroundStyle(message.status == "failed" ? Color.red : (sent ? .white.opacity(0.8) : .secondary))
                }
                Text(smsShortTime(message.displayDate))
                    .font(.caption2)
                    .foregroundStyle(sent ? .white.opacity(0.75) : .secondary)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            .background(
                MessageRecordBubbleShape(sent: sent)
                    .fill(sent ? Color.accentColor : Color(nsColor: .controlBackgroundColor))
            )
            .foregroundStyle(sent ? .white : .primary)
            if !sent { Spacer(minLength: 46) }
        }
    }
}

private struct MessageRecordBubbleShape: Shape {
    let sent: Bool

    func path(in rect: CGRect) -> Path {
        let radius: CGFloat = 18
        let tail: CGFloat = 12
        let tip: CGFloat = 4
        let w = rect.width
        let h = rect.height
        var path = Path()
        if sent {
            path.move(to: CGPoint(x: radius, y: 0))
            path.addLine(to: CGPoint(x: w - radius, y: 0))
            path.addArc(tangent1End: CGPoint(x: w, y: 0), tangent2End: CGPoint(x: w, y: radius), radius: radius)
            path.addLine(to: CGPoint(x: w, y: h - tail))
            path.addLine(to: CGPoint(x: w + tip, y: h + tip))
            path.addLine(to: CGPoint(x: w - tail, y: h))
            path.addLine(to: CGPoint(x: radius, y: h))
            path.addArc(tangent1End: CGPoint(x: 0, y: h), tangent2End: CGPoint(x: 0, y: h - radius), radius: radius)
            path.addLine(to: CGPoint(x: 0, y: radius))
            path.addArc(tangent1End: CGPoint(x: 0, y: 0), tangent2End: CGPoint(x: radius, y: 0), radius: radius)
        } else {
            path.move(to: CGPoint(x: w - radius, y: 0))
            path.addLine(to: CGPoint(x: radius, y: 0))
            path.addArc(tangent1End: CGPoint(x: 0, y: 0), tangent2End: CGPoint(x: 0, y: radius), radius: radius)
            path.addLine(to: CGPoint(x: 0, y: h - tail))
            path.addLine(to: CGPoint(x: -tip, y: h + tip))
            path.addLine(to: CGPoint(x: tail, y: h))
            path.addLine(to: CGPoint(x: w - radius, y: h))
            path.addArc(tangent1End: CGPoint(x: w, y: h), tangent2End: CGPoint(x: w, y: h - radius), radius: radius)
            path.addLine(to: CGPoint(x: w, y: radius))
            path.addArc(tangent1End: CGPoint(x: w, y: 0), tangent2End: CGPoint(x: w - radius, y: 0), radius: radius)
        }
        path.closeSubpath()
        return path
    }
}

private struct ComposeMessageView: View {
    @EnvironmentObject private var calls: CallCenter
    @EnvironmentObject private var contacts: ContactStore
    @State private var recipient: String
    @State private var content = ""
    @State private var sending = false
    @State private var errorText: String?
    @State private var showingContacts = false
    @State private var contactSearch = ""
    @State private var phoneChooser: ContactStore.Contact?
    let onSent: (String) -> Void
    let onClose: () -> Void

    init(
        initialRecipient: String = "",
        onSent: @escaping (String) -> Void,
        onClose: @escaping () -> Void
    ) {
        self._recipient = State(initialValue: initialRecipient)
        self.onSent = onSent
        self.onClose = onClose
    }

    private var suggestions: [ContactStore.Contact] {
        let query = recipient.trimmingCharacters(in: .whitespaces)
        guard !query.isEmpty else { return [] }
        let lowered = query.lowercased()
        return Array(
            contacts.contacts.filter { contact in
                contact.name.lowercased().contains(lowered)
                    || contact.phones.contains { $0.lowercased().contains(lowered) || $0.hasSuffix(lowered) }
            }.prefix(5)
        )
    }

    private var filteredContacts: [ContactStore.Contact] {
        let query = contactSearch.trimmingCharacters(in: .whitespaces)
        guard !query.isEmpty else { return contacts.contacts }
        let lowered = query.lowercased()
        return contacts.contacts.filter {
            $0.name.lowercased().contains(lowered)
                || $0.phones.contains { $0.contains(lowered) }
        }
    }

    private var canSend: Bool {
        !recipient.trimmingCharacters(in: .whitespaces).isEmpty
            && !content.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && !sending
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Button(L10n.t("取消")) { onClose() }
                    .buttonStyle(.plain)
                    .font(.system(size: 14))
                    .foregroundStyle(Color.accentColor)
                Spacer()
                Text(L10n.t("新信息"))
                    .font(.system(size: 14, weight: .semibold))
                Spacer()
                Button(L10n.t("发送")) {
                    Task { await sendNow() }
                }
                .buttonStyle(.plain)
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(canSend ? Color.accentColor : Color.secondary)
                .disabled(!canSend)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            Divider()

            if !suggestions.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(suggestions) { contact in
                            Button {
                                recipient = contact.phones.first ?? contact.name
                            } label: {
                                HStack(spacing: 6) {
                                    ContactAvatarView(photoData: contact.photoData, name: contact.name, size: 20)
                                    Text(contact.name)
                                        .font(.footnote.weight(.medium))
                                        .lineLimit(1)
                                    Text(contact.phones.first ?? "")
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                                .padding(.horizontal, 10)
                                .padding(.vertical, 4)
                                .background(Capsule().fill(Color(nsColor: .controlBackgroundColor)))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 6)
                }
                Divider()
            }

            HStack(spacing: 8) {
                Button {
                    showingContacts = true
                    contactSearch = ""
                } label: {
                    Image(systemName: "plus.circle.fill")
                        .font(.system(size: 15))
                        .foregroundStyle(Color.accentColor)
                }
                .buttonStyle(.plain)
                .help(L10n.t("从通讯录选择"))
                Text(L10n.t("收件人："))
                    .font(.system(size: 14))
                    .foregroundStyle(.secondary)
                TextField(L10n.t("输入号码或姓名"), text: $recipient)
                    .textFieldStyle(.plain)
                    .font(.system(size: 14))
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 9)
            Divider()

            TextField(L10n.t("输入短信内容…"), text: $content, axis: .vertical)
                .textFieldStyle(.plain)
                .font(.body)
                .padding(12)
                .lineLimit(3...6)

            if let errorText {
                Text(errorText)
                    .font(.caption)
                    .foregroundStyle(.red)
                    .padding(.horizontal, 12)
                    .padding(.bottom, 6)
            }
            if sending {
                ProgressView().controlSize(.small).padding(.bottom, 8)
            }
            Spacer(minLength: 0)
        }
        .frame(width: 320, height: 300)
        .background(PhoneStyle.appBackground)
        .overlay {
            if showingContacts {
                ZStack {
                    Color.black.opacity(0.22).ignoresSafeArea()
                        .onTapGesture { closeContactPicker() }
                    VStack(spacing: 0) {
                        if let chooser = phoneChooser {
                            phoneChooserList(chooser)
                        } else {
                            HStack(spacing: 8) {
                                Text(L10n.t("通讯录"))
                                    .font(.system(size: 14, weight: .semibold))
                                Spacer()
                                Button(L10n.t("刷新")) {
                                    Task { await contacts.refreshFromSystem() }
                                }
                                .buttonStyle(.plain)
                                .font(.system(size: 12))
                                .foregroundStyle(Color.accentColor)
                                Button {
                                    closeContactPicker()
                                } label: {
                                    Image(systemName: "xmark.circle.fill")
                                        .font(.system(size: 16))
                                        .foregroundStyle(.tertiary)
                                }
                                .buttonStyle(.plain)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 9)
                            Divider()
                            TextField(L10n.t("搜索姓名或号码"), text: $contactSearch)
                                .textFieldStyle(.plain)
                                .padding(.horizontal, 12)
                                .padding(.vertical, 8)
                            Divider()
                            if filteredContacts.isEmpty {
                                Spacer()
                                Text(contacts.contacts.isEmpty ? L10n.t("通讯录为空，可在通讯录页刷新本机通讯录") : L10n.t("没有匹配的联系人"))
                                    .font(.body)
                                    .foregroundStyle(.secondary)
                                    .multilineTextAlignment(.center)
                                    .padding()
                                Spacer()
                            } else {
                                ScrollView {
                                    LazyVStack(spacing: 0) {
                                        ForEach(filteredContacts) { contact in
                                            Button {
                                                pickContact(contact)
                                            } label: {
                                                HStack(spacing: 10) {
                                                    ContactAvatarView(photoData: contact.photoData, name: contact.name, size: 30)
                                                    VStack(alignment: .leading, spacing: 1) {
                                                        Text(contact.name)
                                                            .font(.system(size: 13, weight: .medium))
                                                        Text(contact.phones.first ?? "")
                                                            .font(.caption)
                                                            .foregroundStyle(.secondary)
                                                    }
                                                    Spacer()
                                                    if contact.phones.count > 1 {
                                                        Image(systemName: "chevron.right")
                                                            .font(.caption)
                                                            .foregroundStyle(.tertiary)
                                                    }
                                                }
                                                .padding(.horizontal, 12)
                                                .padding(.vertical, 7)
                                                .contentShape(Rectangle())
                                            }
                                            .buttonStyle(.plain)
                                            Divider().padding(.leading, 52)
                                        }
                                    }
                                }
                            }
                        }
                    }
                    .frame(width: 280, height: 380)
                    .background(PhoneStyle.appBackground)
                    .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                }
            }
        }
    }

    @ViewBuilder
    private func phoneChooserList(_ contact: ContactStore.Contact) -> some View {
        HStack {
            Button {
                phoneChooser = nil
            } label: {
                Image(systemName: "chevron.left")
            }
            .buttonStyle(.plain)
            Spacer()
            Text(contact.name).font(.system(size: 14, weight: .semibold))
            Spacer()
            Image(systemName: "chevron.left").opacity(0)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 9)
        Divider()
        ScrollView {
            LazyVStack(spacing: 0) {
                ForEach(Array(contact.phones.enumerated()), id: \.offset) { index, phone in
                    Button {
                        recipient = phone
                        closeContactPicker()
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: "iphone")
                                .font(.system(size: 13))
                                .foregroundStyle(Color.accentColor)
                                .frame(width: 30, height: 30)
                                .background(Circle().fill(Color.accentColor.opacity(0.12)))
                            VStack(alignment: .leading, spacing: 1) {
                                Text(phone).font(.system(size: 13, weight: .medium))
                                Text(L10n.t("手机")).font(.caption).foregroundStyle(.secondary)
                            }
                            Spacer()
                            Image(systemName: "plus.circle.fill")
                                .font(.system(size: 15))
                                .foregroundStyle(Color.accentColor)
                        }
                        .padding(.horizontal, 12)
                        .padding(.vertical, 8)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    if index < contact.phones.count - 1 {
                        Divider().padding(.leading, 52)
                    }
                }
            }
        }
    }

    private func pickContact(_ contact: ContactStore.Contact) {
        if contact.phones.count == 1 {
            recipient = contact.phones[0]
            closeContactPicker()
        } else {
            phoneChooser = contact
        }
    }

    private func closeContactPicker() {
        showingContacts = false
        phoneChooser = nil
        contactSearch = ""
    }

    private func sendNow() async {
        let phone = recipient.trimmingCharacters(in: .whitespaces)
        let text = content.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !phone.isEmpty, !text.isEmpty else { return }
        sending = true
        defer { sending = false }
        do {
            let response = try await calls.apiClient.sendMessage(
                phone: phone,
                message: text,
                clientRequestID: UUID().uuidString
            )
            guard response.sent else {
                errorText = response.message?.error ?? L10n.t("短信未提交")
                return
            }
            onSent(phone)
        } catch {
            errorText = error.localizedDescription
        }
    }
}

private func smsShortTime(_ date: Date) -> String {
    let formatter = DateFormatter()
    let isEN = L10n.effectiveLanguage == .en
    formatter.locale = Locale(identifier: isEN ? "en_US" : "zh_CN")
    if Calendar.current.isDateInToday(date) {
        formatter.dateFormat = "HH:mm"
    } else if Calendar.current.isDate(date, equalTo: Date(), toGranularity: .year) {
        formatter.dateFormat = "M/d HH:mm"
    } else {
        formatter.dateFormat = "yy/M/d"
    }
    return formatter.string(from: date)
}
