import AVKit
import SwiftUI
import UniformTypeIdentifiers

// AVFoundation sees a single opaque asset. Only the resource loader knows how to
// translate its requested offsets to authenticated, redirect-free range reads.
@MainActor final class FileVideo: NSObject, @preconcurrency AVAssetResourceLoaderDelegate {
    let player = AVPlayer()
    private let total: Int64
    private let valid: () -> Bool
    private let read: (Range<Int64>) async throws -> Data
    private let fail: (String) -> Void
    private let asset: AVURLAsset
    private let type: String
    private var reads = [ObjectIdentifier: Task<Void, Never>]()
    private var status: NSKeyValueObservation?
    private var failure: NSObjectProtocol?

    convenience init(_ preview: FilePreview) async throws {
        try await self.init(size: preview.item.size_bytes, mime: preview.item.mime_type, valid: { [weak preview] in
            preview != nil && preview?.issue == nil
        }, read: { [weak preview] range in
            guard let preview else { throw CancellationError() }
            return try await preview.state.auth.filePreview(preview.card, item: preview.item, kind: .video, range: range) {
                preview.issue == nil
            }.0
        }, fail: { [weak preview] in preview?.stop($0) })
    }

    init(size: Int64, mime: String, valid: @escaping () -> Bool, read: @escaping (Range<Int64>) async throws -> Data,
         fail: @escaping (String) -> Void) async throws {
        guard size >= 12, valid() else { throw SkiffError.http(415, "UNSUPPORTED") }
        let prefix = try await read(0..<min(32, size))
        try Task.checkCancellation()
        guard prefix.count >= 12, valid() else { throw CancellationError() }
        total = size
        self.valid = valid
        self.read = read
        self.fail = fail
        guard FilePreview.Kind.video.accepts(mime), let videoType = UTType(mimeType: mime),
              mime == "video/webm" ? prefix.starts(with: [0x1a, 0x45, 0xdf, 0xa3]) :
                ["ftyp", "moov", "mdat", "wide", "free"].contains(String(decoding: prefix[4..<8], as: UTF8.self))
        else { throw SkiffError.http(415, "UNSUPPORTED") }
        type = videoType.identifier
        asset = AVURLAsset(url: URL(string: "paico-preview://media/clip")!, options: [
            AVURLAssetOverrideMIMETypeKey: mime,
            AVURLAssetReferenceRestrictionsKey: AVAssetReferenceRestrictions.forbidAll.rawValue
        ])
        super.init()
        asset.resourceLoader.setDelegate(self, queue: .main)
        let current = AVPlayerItem(asset: asset)
        current.preferredForwardBufferDuration = 4
        status = current.observe(\.status, options: .new) { [weak self] item, _ in
            if item.status == .failed { Task { @MainActor in self?.fail("UNSUPPORTED") } }
        }
        failure = NotificationCenter.default.addObserver(forName: AVPlayerItem.failedToPlayToEndTimeNotification,
                                                           object: current, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.fail("INTERRUPTED") }
        }
        player.allowsExternalPlayback = false
        player.replaceCurrentItem(with: current)
    }

    func stop() {
        status = nil
        if let failure { NotificationCenter.default.removeObserver(failure) }
        player.pause()
        player.replaceCurrentItem(with: nil)
        asset.resourceLoader.setDelegate(nil, queue: nil)
        asset.cancelLoading()
        for read in reads.values { read.cancel() }
        reads.removeAll()
    }

    func resourceLoader(_ loader: AVAssetResourceLoader, didCancel request: AVAssetResourceLoadingRequest) {
        reads.removeValue(forKey: ObjectIdentifier(request))?.cancel()
    }

    func resourceLoader(_ loader: AVAssetResourceLoader, shouldWaitForLoadingOfRequestedResource request: AVAssetResourceLoadingRequest) -> Bool {
        guard request.request.url == asset.url, valid() else { return false }
        if let info = request.contentInformationRequest {
            info.contentType = type
            info.contentLength = total
            info.isByteRangeAccessSupported = true
        }
        guard let data = request.dataRequest else { request.finishLoading(); return true }
        let key = ObjectIdentifier(request)
        var offset = max(data.currentOffset, data.requestedOffset)
        guard offset >= 0, offset < total else { return false }
        let end = data.requestsAllDataToEndOfResource ? total :
            data.requestedOffset + min(total - data.requestedOffset, Int64(data.requestedLength))
        reads[key] = Task {
            defer { reads[key] = nil }
            do {
                while offset < end {
                    let next = min(offset + 524_288, end)
                    guard valid() else { throw CancellationError() }
                    let bytes = try await read(offset..<next)
                    guard !Task.isCancelled, !request.isCancelled, valid() else { return }
                    data.respond(with: bytes)
                    offset = next
                }
                request.finishLoading()
            } catch {
                guard !Task.isCancelled, !request.isCancelled else { return }
                request.finishLoading(with: URLError(.cannotLoadFromNetwork))
                fail(MessageResourceControls.code(error))
            }
        }
        return true
    }
}

struct VideoPlayerScreen: UIViewControllerRepresentable {
    let video: FileVideo
    func makeUIViewController(context: Context) -> AVPlayerViewController {
        let view = AVPlayerViewController()
        view.allowsPictureInPicturePlayback = false
        view.updatesNowPlayingInfoCenter = false
        view.player = video.player
        return view
    }
    func updateUIViewController(_ controller: AVPlayerViewController, context: Context) {}
    static func dismantleUIViewController(_ controller: AVPlayerViewController, coordinator: ()) {
        controller.player = nil
        controller.dismiss(animated: false)
    }
}
