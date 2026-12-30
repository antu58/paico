import SwiftUI

struct MediaTimeline: Codable, Equatable {
    struct Point: Codable, Equatable {
        let minute: Int
        let value: Double
        let image, label: String?
    }
    let unit: String
    let initial: Int
    let points: [Point]
}

// A single message and version own the clock. A frame is a verified file
// reference from this answer, never a URL supplied by a page.
@Observable final class MediaPlayhead {
    let timeline: MediaTimeline
    let range: ClosedRange<Int>
    private let frames: [(Int, MessageResult)]
    private let integral: Bool
    private(set) var minute: Int
    var table = false
    private(set) var playing = false
    @ObservationIgnored private var ticker: Task<Void, Never>?

    init?(_ work: MessageResult, images: [MessageResult]) {
        guard work.card.kind == .artifact, work.item.isHTML, work.item.mime_type == "text/html",
              work.item.canvas == CanvasMarker(schema: 1, kind: "html", mode: "standalone", complete: true, assets: []),
              let series = work.item.timeline, !series.unit.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              let first = series.points.first, let last = series.points.last, first.minute < last.minute,
              first.image != nil, last.image != nil, (first.minute...last.minute).contains(series.initial) else { return nil }
        var previous = -1
        var photos = [(Int, MessageResult)]()
        for point in series.points {
            guard point.minute > previous, point.minute < 1440, point.value.isFinite else { return nil }
            previous = point.minute
            if let key = point.image {
                guard let item = images.first(where: { $0.item.key == key }) else { return nil }
                photos.append((point.minute, item))
            }
        }
        timeline = series
        frames = photos
        integral = series.points.allSatisfy { $0.value.rounded() == $0.value }
        range = first.minute...last.minute
        minute = series.initial
    }

    static func clock(_ minute: Int) -> String { String(format: "%02d:%02d", minute / 60, minute % 60) }
    var time: String { Self.clock(minute) }
    var frame: MessageResult { frames.min { abs($0.0 - minute) < abs($1.0 - minute) }!.1 }
    var label: String? { timeline.points.min { abs($0.minute - minute) < abs($1.minute - minute) }?.label }
    var value: Double {
        let points = timeline.points
        let i = max(1, points.firstIndex { $0.minute >= minute }!)
        let a = points[i - 1], b = points[i]
        let t = Double(minute - a.minute) / Double(b.minute - a.minute)
        let blend = t * t * (3 - 2 * t)
        return (1 - blend) * a.value + blend * b.value
    }
    func display(_ value: Double) -> String {
        value.formatted(.number.precision(.fractionLength(0...(integral ? 0 : 2))))
    }

    func pause() {
        ticker?.cancel()
        ticker = nil
        playing = false
    }
    func seek(_ value: Int) {
        guard range.contains(value) else { return }
        pause()
        minute = value
    }
    @MainActor func toggle() {
        if playing { pause(); return }
        if minute == range.upperBound { minute = range.lowerBound }
        let step = max(1, Int((Double(range.upperBound - range.lowerBound) / 192).rounded()))
        playing = true
        ticker = Task { [weak self] in
            while !Task.isCancelled {
                do { try await Task.sleep(for: .milliseconds(90)) } catch { return }
                guard let self, self.playing, !Task.isCancelled else { return }
                self.minute = min(self.range.upperBound, self.minute + step)
                if self.minute == self.range.upperBound { self.pause(); return }
            }
        }
    }
}

extension NativeMarkdown {
    enum MediaPart {
        case text(AttributedString)
        case images([(url: URL, alt: String)])
    }

    static func mediaParts(_ value: AttributedString, links: [String: MessageResult]) -> [MediaPart] {
        var parts = [MediaPart]()
        var pendingSpace: AttributedString?
        for (url, range) in value.runs[\.imageURL] {
            let span = AttributedString(value[range])
            if let url {
                let item = (url, String(span.characters))
                if case .images(let last) = parts.last, last.count == 1,
                   links[last[0].url.absoluteString]?.item.previewKind() == .image,
                   links[url.absoluteString]?.item.previewKind() == .image {
                    parts[parts.count - 1] = .images(last + [item])
                } else {
                    if let pendingSpace { parts.append(.text(pendingSpace)) }
                    parts.append(.images([item]))
                }
                pendingSpace = nil
            } else if span.characters.allSatisfy(\.isWhitespace) {
                pendingSpace = span
            } else {
                parts.append(.text(span))
            }
        }
        return parts
    }

    static func resultPath(_ url: URL, links: [String: MessageResult]) -> String? {
        let parts = url.absoluteString.components(separatedBy: "#")
        guard let work = links[parts[0]] else { return nil }
        if parts.count == 1 { return parts[0] }
        guard parts.count == 2, work.item.timeline != nil else { return nil }
        let fragment = parts[1]
        if ["cover", "chart", "time", "poster", "table", "gallery"].contains(fragment) { return parts[0] }
        if fragment.hasPrefix("at="), let n = Int(fragment.dropFirst(3)), fragment == "at=\(n)", (0..<1440).contains(n) { return parts[0] }
        return nil
    }
}

struct TimelineControls: View {
    let player: MediaPlayhead
    @EnvironmentObject private var p: Preferences
    @Environment(\.scenePhase) private var phase

    var body: some View {
        let bounds = player.range
        HStack(spacing: 8) {
            Button { player.toggle() } label: {
                Image(systemName: player.playing ? "pause.fill" : "play.fill")
                    .font(.system(size: 14)).frame(width: 44, height: 44).foregroundStyle(LinearStyle.replyInk)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(player.playing ? p.text("暂停", "Pause") : p.text("播放", "Play"))
            .accessibilityIdentifier("media-play")
            Slider(value: Binding(get: { Double(player.minute) }, set: { player.seek(Int($0.rounded())) }),
                   in: Double(bounds.lowerBound)...Double(bounds.upperBound), step: 1)
                .tint(LinearStyle.accentText).accessibilityLabel(p.text("时间轴", "Timeline"))
                .accessibilityValue(player.time).accessibilityIdentifier("media-slider")
            Text(player.time).monospacedDigit().fontWeight(.medium)
                .accessibilityIdentifier("media-time")
            if let label = player.label {
                Text(verbatim: label).lineLimit(1).truncationMode(.tail).foregroundStyle(LinearStyle.muted)
            }
        }
        .font(.caption).foregroundStyle(LinearStyle.ink)
        .onChange(of: phase) { _, phase in if phase != .active { player.pause() } }
        .onDisappear { player.pause() }
    }
}

struct TimelinePart: View {
    let player: MediaPlayhead
    let results: ChatResults
    let url: URL
    let path, part, alt: String
    @Environment(\.horizontalSizeClass) private var sizeClass

    var body: some View {
        let wide = sizeClass == .regular
        let image = ResultImage(route: results.route(player.frame),
                                ratio: part == "chart" ? 1.9 : wide ? 2.35 : 1.57,
                                radius: part == "chart" ? 7 : 12) { results.open(url) }
            .id(player.frame.item.key)
        let anchor = results.reply + path
        switch part {
        case "chart":
            TimelineChart(player: player, anchor: anchor, reveal: results.reveal) {
                image.frame(width: wide ? 86 : 69).accessibilityIdentifier("media-thumbnail")
            }
        case "poster":
            image.overlay(alignment: .bottomLeading) {
                HStack(spacing: 5) {
                    Text(verbatim: alt)
                    Image(systemName: "arrow.up.right")
                }.font(.headline).foregroundStyle(.white).shadow(radius: 4).padding(16)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(LinearGradient(colors: [.clear,.black.opacity(0.55)], startPoint: .top, endPoint: .bottom))
                    .clipShape(RoundedRectangle(cornerRadius: 12)).allowsHitTesting(false)
            }.accessibilityIdentifier("media-poster")
        default:
            VStack(spacing: 2) {
                image.accessibilityIdentifier("media-cover")
                TimelineControls(player: player)
            }.id(anchor)
        }
    }
}

private struct TimelineChart<Thumbnail: View>: View {
    let player: MediaPlayhead
    let anchor: String
    let reveal: (String) -> Void
    @ViewBuilder let thumbnail: () -> Thumbnail
    @EnvironmentObject private var p: Preferences
    @Environment(\.horizontalSizeClass) private var sizeClass

    var body: some View {
        let series = player.timeline
        let bounds = player.range
        let length = bounds.upperBound - bounds.lowerBound
        let steps = min(length, 4)
        VStack(spacing: 5) {
            HStack(spacing: 9) {
                thumbnail()
                Text(player.display(player.value)).font(.title2.weight(.semibold)).monospacedDigit()
                    .lineLimit(1).minimumScaleFactor(0.6).accessibilityIdentifier("media-reading")
                Text(verbatim: series.unit).font(.caption).foregroundStyle(LinearStyle.muted)
                Spacer(minLength: 0)
                Button { player.table.toggle() } label: {
                    HStack(spacing: 4) {
                        Image(systemName: "tablecells")
                        Image(systemName: player.table ? "chevron.up" : "chevron.down").font(.caption2)
                    }.frame(minWidth: 44, minHeight: 44)
                }.accessibilityLabel(p.text("数据表", "Data table")).accessibilityIdentifier("media-expand")
            }
            TimelinePlot(player: player).frame(height: sizeClass == .regular ? 174 : 150)
            HStack(spacing: 0) {
                ForEach(0...steps, id: \.self) { index in
                    if index > 0 { Spacer(minLength: 0) }
                    Text(MediaPlayhead.clock(bounds.lowerBound + Int((Double(index * length) / Double(steps)).rounded())))
                }
            }.font(.caption2.monospacedDigit()).foregroundStyle(LinearStyle.muted).lineLimit(1).minimumScaleFactor(0.65)
            if player.table {
                Grid(horizontalSpacing: 12, verticalSpacing: 0) {
                    GridRow {
                        Text(p.text("时间", "Time")).gridColumnAlignment(.leading)
                        Text(p.text("说明", "Note")).frame(maxWidth: .infinity, alignment: .leading)
                        Text(verbatim: series.unit).gridColumnAlignment(.trailing)
                    }.fontWeight(.medium).foregroundStyle(LinearStyle.muted).padding(.vertical, 10)
                    ForEach(series.points, id: \.minute) { point in
                        Divider()
                        GridRow {
                            Button {
                                player.seek(point.minute)
                                reveal(anchor)
                            } label: {
                                Text(MediaPlayhead.clock(point.minute)).underline().frame(minWidth: 44, minHeight: 44)
                            }.accessibilityIdentifier("media-at-\(point.minute)")
                            Text(verbatim: point.label ?? "").frame(maxWidth: .infinity, alignment: .leading)
                            Text(player.display(point.value))
                        }.fontWeight(player.minute == point.minute ? .semibold : .regular)
                    }
                }
                .id(anchor + "#table")
                .font(.footnote.monospacedDigit()).padding(.top, 8)
            }
        }.tint(LinearStyle.accentText).buttonStyle(.plain)
    }
}

private struct TimelinePlot: View {
    let player: MediaPlayhead

    var body: some View {
        GeometryReader { proxy in
            let size = proxy.size
            let values = player.timeline.points.map(\.value)
            let low = values.min()!, high = values.max()!
            let bounds = player.range
            let span = CGFloat(bounds.upperBound - bounds.lowerBound)
            let marker = position(player.minute, player.value, size, low, high)
            let caption = player.time + " · " + player.display(player.value)
            let plot = Canvas { context, size in
                let ink = LinearStyle.accentText
                for k in [24, 47, 70, 94] {
                    var grid = Path()
                    let y = size.height * CGFloat(k) / 100
                    grid.move(to: CGPoint(x: 0, y: y))
                    grid.addLine(to: CGPoint(x: size.width, y: y))
                    context.stroke(grid, with: .color(LinearStyle.lineStrong), style: .init(lineWidth: 0.7, dash: [3,4]))
                }
                var curve = Path()
                for point in player.timeline.points {
                    let next = position(point.minute, point.value, size, low, high)
                    if let prev = curve.currentPoint {
                        let dx = (next.x - prev.x) / 3
                        curve.addCurve(to: next, control1: CGPoint(x: prev.x + dx, y: prev.y), control2: CGPoint(x: next.x - dx, y: next.y))
                    } else { curve.move(to: next) }
                }
                context.stroke(curve, with: .color(ink), lineWidth: 2.3)
                curve.addLine(to: CGPoint(x: size.width, y: size.height * 0.94))
                curve.addLine(to: CGPoint(x: 0, y: size.height * 0.94))
                context.fill(curve, with: .linearGradient(.init(colors: [ink.opacity(0.22), ink.opacity(0.015)]),
                                                          startPoint: .zero, endPoint: CGPoint(x: 0, y: size.height)))
                var line = Path()
                line.move(to: CGPoint(x: marker.x, y: 24))
                line.addLine(to: CGPoint(x: marker.x, y: size.height * 0.97))
                context.stroke(line, with: .color(ink.opacity(0.7)), lineWidth: 1)
            }
            plot.overlay {
                Circle().fill(LinearStyle.accentText).stroke(LinearStyle.canvas, lineWidth: 2)
                    .frame(width: 10, height: 10).position(marker)
                Text(caption).font(.caption2.monospacedDigit().weight(.medium)).lineLimit(1).minimumScaleFactor(0.6)
                    .padding(.horizontal, 9).padding(.vertical, 4)
                    .foregroundStyle(LinearStyle.canvas).background(LinearStyle.ink, in: Capsule())
                    .frame(width: min(119, size.width))
                    .position(x: min(max(60, marker.x), max(60, size.width - 60)), y: 12)
            }
            .contentShape(Rectangle())
            .simultaneousGesture(SpatialTapGesture().onEnded { scrub($0.location.x, width: size.width, span: span) })
            .simultaneousGesture(DragGesture(minimumDistance: 10).onChanged { drag in
                guard abs(drag.translation.width) > abs(drag.translation.height) else { return }
                scrub(drag.location.x, width: size.width, span: span)
            })
            .onContinuousHover { phase in
                if case .active(let point) = phase { scrub(point.x, width: size.width, span: span) }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityIdentifier("media-plot")
            .accessibilityLabel(player.timeline.unit).accessibilityValue(caption)
            .accessibilityAdjustableAction { player.seek(player.minute + ($0 == .increment ? 1 : -1)) }
        }
    }

    private func scrub(_ x: CGFloat, width: CGFloat, span: CGFloat) {
        player.seek(player.range.lowerBound + Int((min(1, max(0, x / max(1, width))) * span).rounded()))
    }

    private func position(_ minute: Int, _ value: Double, _ size: CGSize, _ low: Double, _ high: Double) -> CGPoint {
        let bounds = player.range
        let t = CGFloat(minute - bounds.lowerBound) / CGFloat(bounds.upperBound - bounds.lowerBound)
        let relative = high == low ? 0.5 : (value - low) / (high - low)
        return CGPoint(x: size.width * t, y: size.height * (0.94 - 0.7 * relative))
    }
}
