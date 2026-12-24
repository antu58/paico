import SwiftUI

struct DeviceStorage: View {
    @EnvironmentObject private var p: Preferences
    @EnvironmentObject private var state: AppState
    let node: Node

    // A node update suspends actions until refresh, but keeps its confirmed display snapshot.
    static func canDisplay(_ node: Node, hosts: HostWorkspace, userID: String?) -> Bool {
        guard let owner = hosts.account, owner.userID == userID, hosts.current != nil,
              let host = hosts.baseline?.nodes[node.id] else { return false }
        return host.owned == true && host.online && host.device_type == node.type
    }

    static func names(_ disks: [NodeMetrics.Disk], fallback: String) -> [String] {
        let names = disks.map { disk in
            let name = disk.name?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return name.isEmpty ? fallback : name
        }
        let groups = Dictionary(grouping: names, by: { $0 })
        var seen = [String: Int]()
        return names.map { name in
            seen[name, default: 0] += 1
            return groups[name]?.count == 1 ? name : "\(name) \(seen[name, default: 0])"
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            SkiffSectionHeader(p.text("存储空间", "Storage"))
            VStack(alignment: .leading, spacing: 12) {
                let confirmed = state.preview || state.hosts.map {
                    Self.canDisplay(node, hosts: $0, userID: state.deviceWorkspace.account?.user_id)
                } == true
                if confirmed, node.online, let disks = node.metrics?.storageDisks, !disks.isEmpty {
                    let names = Self.names(disks, fallback: p.text("硬盘", "Disk"))
                    ForEach(Array(disks.enumerated()), id: \.element.id) { index, disk in
                        if index > 0 { SkiffHairlineDivider() }
                        StorageMeter(title: names[index], totalBytes: disk.total_bytes,
                                     usedBytes: disk.used_bytes, freeBytes: disk.free_bytes)
                    }
                    if disks.contains(where: \.hasCapacity) {
                        HStack(spacing: 18) {
                            StorageKey(color: SkiffTheme.accent, text: p.text("已使用", "Used"))
                            StorageKey(color: SkiffTheme.lineStrong, text: p.text("剩余", "Free"))
                        }
                    }
                } else {
                    Text(p.text("暂不可用", "Unavailable")).font(.subheadline).foregroundStyle(SkiffTheme.muted)
                }
            }
            .padding(14).frame(maxWidth: .infinity, alignment: .leading).linearPanel(width: 0)
        }
    }
}

extension NodeMetrics.Disk {
    var hasCapacity: Bool {
        guard let total_bytes, let used_bytes, let free_bytes else { return false }
        return total_bytes > 0 && used_bytes >= 0 && free_bytes >= 0 && total_bytes - used_bytes == free_bytes
    }
}

private struct StorageKey: View {
    let color: Color
    let text: String

    var body: some View {
        HStack(spacing: 5) {
            Circle().fill(color).frame(width: 8, height: 8)
            Text(text).font(.caption).monospacedDigit().foregroundStyle(SkiffTheme.inkMuted)
        }
    }
}

struct StorageMeter: View {
    @EnvironmentObject private var p: Preferences
    @State private var width: CGFloat = 0
    let title: String
    let totalBytes: Int64?
    let usedBytes: Int64?
    let freeBytes: Int64?
    var paiBytes: Int64?
    var showsBreakdown = false

    static func size(_ bytes: Int64?) -> String {
        guard let bytes, bytes >= 0 else { return "—" }
        var amount = Double(bytes)
        var unit = "B"
        for next in ["KiB", "MiB", "GiB", "TiB"] {
            guard amount >= 1024 else { break }
            amount /= 1024
            unit = next
        }
        return amount.formatted(.number.precision(.fractionLength(0...2)).grouping(.never)) + " " + unit
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let total = totalBytes, let used = usedBytes, total >= 0, used >= 0,
               showsBreakdown || (used <= total && freeBytes == total - used) {
                let free = max(0, total - used)
                let pai = paiBytes.flatMap { (0...used).contains($0) ? $0 : nil }
                let summary = p.text("已使用 ", "Used ") + Self.size(used) + " / " + Self.size(total)
                let over = used > total
                heading(over ? summary + p.text(" · 超额 ", " · Over by ") + Self.size(used - total) : summary)
                let ratio = total > 0 ? CGFloat(free) / CGFloat(total) : 0
                let freeText = Self.size(free)
                let label = (freeText as NSString).size(withAttributes: [.font: UIFont.monospacedDigitSystemFont(ofSize: 12, weight: .medium)])
                let showBar = total > 0 && (!showsBreakdown || pai != nil)
                let inside = showBar && ratio * width >= ceil(label.width) + 12
                if showBar {
                    let colored = showsBreakdown ? (pai ?? 0) : used
                    bar(first: CGFloat(colored) / CGFloat(max(total, used)), free: ratio, label: inside ? freeText : nil)
                }
                if showsBreakdown {
                    WrappingRow(spacing: 12) {
                        StorageKey(color: SkiffTheme.accent, text: p.text("派派占用 ", "Pais ") + Self.size(pai))
                        StorageKey(color: SkiffTheme.weak, text: p.text("其他 ", "Other ") + Self.size(pai.map { used - $0 }))
                        StorageKey(color: SkiffTheme.lineStrong, text: p.text("剩余", "Free") + (inside ? "" : " " + freeText))
                    }
                } else if !inside && total > 0 {
                    Text(p.text("剩余 ", "Free ") + freeText).font(.caption).monospacedDigit()
                        .foregroundStyle(SkiffTheme.inkMuted).frame(maxWidth: .infinity, alignment: .trailing)
                }
            } else {
                heading(p.text("暂不可用", "Unavailable"))
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func heading(_ summary: String) -> some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 8) {
                Text(title).font(.subheadline.weight(.medium))
                Spacer(minLength: 0)
                Text(summary).font(.footnote).foregroundStyle(SkiffTheme.muted)
            }
            VStack(alignment: .leading, spacing: 4) {
                Text(title).font(.subheadline.weight(.medium)).lineLimit(2).truncationMode(.middle)
                Text(summary).font(.footnote).foregroundStyle(SkiffTheme.muted)
            }
        }.foregroundStyle(SkiffTheme.ink).monospacedDigit()
    }

    private func segment(_ color: Color, width: CGFloat, divide: Bool) -> some View {
        color.frame(width: width).overlay(alignment: .trailing) {
            if divide && width > 2 { SkiffTheme.card.frame(width: 1) }
        }
    }

    private func bar(first: CGFloat, free: CGFloat, label: String?) -> some View {
        GeometryReader { proxy in
            let w = proxy.size.width
            HStack(spacing: 0) {
                segment(SkiffTheme.accent, width: w * first, divide: first < 1)
                if showsBreakdown {
                    segment(SkiffTheme.weak, width: w * max(0, 1 - first - free), divide: free > 0)
                }
                SkiffTheme.lineStrong.frame(width: w * free)
                    .overlay {
                        if let label {
                            Text(label).font(.system(size: 12, weight: .medium)).monospacedDigit()
                                .foregroundStyle(SkiffTheme.ink).accessibilityLabel(p.text("剩余 ", "Free ") + label)
                        }
                    }
            }
        }
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .frame(height: 21).clipShape(RoundedRectangle(cornerRadius: 4))
    }
}
