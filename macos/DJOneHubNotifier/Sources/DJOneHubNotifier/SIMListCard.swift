import SwiftUI

/// 已记录的 SIM 列表：用于区分不同 SIM 卡并设置别名。
struct SIMListCard: View {
    @EnvironmentObject private var calls: CallCenter
    @State private var sims: [SIMInfo] = []
    @State private var activeSimID: Int64?
    @State private var stateText: String?
    @State private var editingSim: SIMInfo?
    @State private var aliasDraft = ""
    @State private var errorText: String?
    @State private var loading = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "simcard.2")
                    .foregroundStyle(Color.accentColor)
                    .font(.system(size: 15, weight: .semibold))
                Text(L10n.t("SIM 记录"))
                    .font(.footnote.weight(.semibold))
                Spacer()
                if loading {
                    ProgressView().controlSize(.small)
                } else {
                    Button {
                        Task { await load() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(.secondary)
                }
            }
            if let errorText {
                Text(errorText)
                    .font(.caption)
                    .foregroundStyle(.red)
            }
            if sims.isEmpty {
                Text(L10n.t("尚未记录到 SIM 身份；连接模块读取到 ICCID 后会出现在这里。"))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else {
                ForEach(sims) { sim in
                    HStack(spacing: 8) {
                        VStack(alignment: .leading, spacing: 2) {
                            HStack(spacing: 5) {
                                Text(sim.label)
                                    .font(.system(size: 13, weight: .medium))
                                    .lineLimit(1)
                                if sim.id == activeSimID {
                                    Text(L10n.t("当前"))
                                        .font(.caption2)
                                        .foregroundStyle(.white)
                                        .padding(.horizontal, 5)
                                        .padding(.vertical, 1)
                                        .background(Capsule().fill(Color.accentColor))
                                }
                                if sim.isESIM {
                                    Text("eSIM")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                            }
                            Text("ICCID •••• \(sim.iccid.suffix(4))" + (sim.operatorName.map { !$0.isEmpty ? " · \($0)" : "" } ?? ""))
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                        Spacer()
                        Button(L10n.t("改名")) {
                            aliasDraft = sim.displayName ?? ""
                            editingSim = sim
                        }
                        .buttonStyle(.plain)
                        .font(.caption)
                        .foregroundStyle(Color.accentColor)
                    }
                    .padding(.vertical, 3)
                    if sim.id != sims.last?.id {
                        Divider()
                    }
                }
            }
            if let stateText, !stateText.isEmpty {
                Text(L10n.t("SIM 识别状态：") + stateText)
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(12)
        .modifier(PhoneCard())
        .task { await load() }
        .sheet(item: $editingSim) { sim in
            VStack(alignment: .leading, spacing: 12) {
                Text(L10n.t("设置 SIM 别名"))
                    .font(.headline)
                Text("ICCID •••• \(sim.iccid.suffix(4))")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                TextField(L10n.t("留空则使用 Profile 名称或运营商"), text: $aliasDraft)
                    .textFieldStyle(.roundedBorder)
                HStack {
                    Spacer()
                    Button(L10n.t("取消")) { editingSim = nil }
                    Button(L10n.t("保存")) {
                        Task { await saveAlias(sim: sim) }
                    }
                    .buttonStyle(.borderedProminent)
                }
            }
            .padding(16)
            .frame(width: 320)
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            let response = try await calls.apiClient.sims()
            sims = response.sims
            activeSimID = response.activeSimID
            stateText = response.state
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func saveAlias(sim: SIMInfo) async {
        do {
            _ = try await calls.apiClient.renameSIM(id: sim.id, displayName: aliasDraft)
            editingSim = nil
            await load()
        } catch {
            errorText = error.localizedDescription
        }
    }
}
