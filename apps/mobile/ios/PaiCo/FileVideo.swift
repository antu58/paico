import AVKit
import SwiftUI
import UniformTypeIdentifiers

// AVFoundation sees a single opaque asset. Only the resource loader knows how to
// translate its requested offsets to authenticated, redirect-free range reads.
@MainActor final class FileVideo: NSObject, @preconcurrency AVAssetResourceLoaderDelegate {
    let player = AVPlayer()
    private weak var preview: FilePreview?
    private let asset: AVURLAsset
    private let type: String
    private var reads = [ObjectIdentifier: Task<Void, Never>]()
    private var status: NSKeyValueObservation?
    private var failure: NSObjectProtocol?

    init(_ preview: FilePreview) async throws {
        let item = preview.item
        guard item.size_bytes >= 12 else { throw SkiffError.http(415, "UNSUPPORTED") }
        let (prefix, response) = try await preview.state.auth.filePreview(preview.card, item: item, kind: .video,
            range: 0..<min(32, item.size_bytes)) { preview.issue == nil }
        try Task.checkCancellation()
        guard let mime = response.mimeType, let videoType = UTType(mimeType: mime),
              mime == "video/webm" ? prefix.starts(with: [0x1a, 0x45, 0xdf, 0xa3]) :
                ["ftyp", "moov", "mdat", "wide", "free"].contains(String(decoding: prefix[4..<8], as: UTF8.self))
        else { throw SkiffError.http(415, "UNSUPPORTED") }
        type = videoType.identifier
        self.preview = preview
        asset = AVURLAsset(url: URL(string: "paico-preview://media/clip")!, options: [
            AVURLAssetOverrideMIMETypeKey: mime,
            AVURLAssetReferenceRestrictionsKey: AVAssetReferenceRestrictions.forbidAll.rawValue
        ])
        super.init()
        asset.resourceLoader.setDelegate(self, queue: .main)
        let current = AVPlayerItem(asset: asset)
        current.preferredForwardBufferDuration = 4
        status = current.observe(\.status, options: .new) { [weak self] item, _ in
            if item.status == .failed { Task { @MainActor in self?.preview?.stop("UNSUPPORTED") } }
        }
        failure = NotificationCenter.default.addObserver(forName: AVPlayerItem.failedToPlayToEndTimeNotification,
                                                           object: current, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.preview?.stop("INTERRUPTED") }
        }
        player.allowsExternalPlayback = false
        player.replaceCurrentItem(with: current)
    }

    func stop() {
        preview = nil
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
        guard request.request.url == asset.url, let preview, preview.issue == nil else { return false }
        let total = preview.item.size_bytes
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
                    let (bytes, _) = try await preview.state.auth.filePreview(preview.card, item: preview.item,
                        kind: .video, range: offset..<next) { preview.issue == nil }
                    guard !Task.isCancelled, !request.isCancelled, preview.issue == nil else { return }
                    data.respond(with: bytes)
                    offset = next
                }
                request.finishLoading()
            } catch {
                guard !Task.isCancelled, !request.isCancelled else { return }
                request.finishLoading(with: URLError(.cannotLoadFromNetwork))
                preview.stop(MessageResourceControls.code(error))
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
