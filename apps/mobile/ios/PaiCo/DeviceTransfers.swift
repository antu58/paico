import Foundation
import CryptoKit
import SwiftUI
import UIKit
@preconcurrency import WebRTC
import UserNotifications
import Darwin

struct DeviceIdentity {
    static func id(installation: String, origin: String, subject: String) -> String {
        "ios-" + SHA256.hash(data: Data((installation + "|" + origin + "|" + subject).utf8))
            .map { String(format: "%02x", $0) }.joined().prefix(40)
    }
    @MainActor static var osVersion: String { "\(UIDevice.current.systemName) \(UIDevice.current.systemVersion)" }
    @MainActor static func fields(id: String, name: String) -> [String: Any] {
        ["node_id": id, "name": name, "device_type": "ios", "os_version": osVersion, "supports_agents": false,
         "supports_file_transfer": true, "supports_terminal": false,
         "supports_remote_desktop": false, "mcp_capabilities": []]
    }
}

struct TransferICEServer: Codable, Equatable {
    var urls: [String]
    var username: String?
    var credential: String?
}

struct FileTransfer: Codable, Identifiable, Equatable {
    var id: String
    var source_node_id: String?
    var target_node_id: String = ""
    var source_name: String?
    var target_name: String?
    var file_name: String = ""
    var file_size: Int64 = 0
    var sha256: String = ""
    var status: String = "connecting"
    var bytes_transferred: Int64?
    var saved_path: String?
    var error_message: String?
    var ice_servers: [TransferICEServer]?
    var active: Bool { status == "connecting" || status == "transferring" }
    var progress: Double { file_size == 0 ? (status == "transferring" ? 1 : 0) : min(1, max(0, Double(bytes_transferred ?? 0) / Double(file_size))) }
}

struct ICECandidate: Codable, Equatable {
    var candidate: String
    var sdpMid: String?
    var sdpMLineIndex: Int32
}
struct TransferSignal: Codable, Equatable {
    var type: String
    var sdp: String? = nil
    var candidate: ICECandidate? = nil
    init(type: String, sdp: String? = nil, candidate: ICECandidate? = nil) {
        self.type = type; self.sdp = sdp; self.candidate = candidate
    }
    enum CodingKeys: String, CodingKey { case type, sdp, candidate }
    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        type = try container.decode(String.self, forKey: .type)
        sdp = try container.decodeIfPresent(String.self, forKey: .sdp)
        // One malformed ICE candidate must not invalidate a batch of signals.
        candidate = try? container.decode(ICECandidate.self, forKey: .candidate)
    }
    var fields: [String: Any] {
        var result: [String: Any] = ["type": type]
        if let sdp { result["sdp"] = sdp }
        if let candidate, let data = try? JSONEncoder().encode(candidate) {
            result["candidate"] = try? JSONSerialization.jsonObject(with: data)
        }
        return result
    }
}
struct SequencedSignal: Codable, Equatable {
    var seq: Int
    var signal: TransferSignal
}
enum TransferError: LocalizedError {
    case checksum, invalidFile, folderUnavailable, connectionFailed, handshakeTimeout, stalled, cancelled, remoteCancelled
    case remoteFailure(String)
    var errorDescription: String? {
        switch self {
        case .checksum: "File SHA-256 verification failed."
        case .invalidFile: "The file is invalid or has changed."
        case .folderUnavailable: "The receive folder is unavailable."
        case .connectionFailed: "Direct connection failed. Check both networks and retry."
        case .handshakeTimeout: "Direct connection timed out."
        case .stalled: "File transfer timed out while waiting for data or acknowledgement."
        case .cancelled, .remoteCancelled: "File transfer cancelled."
        case .remoteFailure(let reason): reason
        }
    }
}
struct TransferFailure: Identifiable {
    let record: FileTransfer
    let error: Error
    var id: String { record.id }
}


struct DeviceAPI {
    let repository: Repository
    static let prefix = "/api/v1/transfers"
    @MainActor func register(id: String, name: String) async throws {
        try await repository.change("/api/v1/nodes/register-device", "POST", DeviceIdentity.fields(id: id, name: name))
    }
    func delete(nodeID: String) async throws {
        do {
            try await repository.change("/api/v1/nodes/" + HTTPClient.segment(nodeID), "DELETE")
        } catch SkiffError.http(409, let message) {
            switch message.split(separator: ":", maxSplits: 1).first {
            case "CLOUD_NODE_PROTECTED": throw SkiffError.nodeDeletionProtected(.cloud)
            case "NODE_BUSY": throw SkiffError.nodeDeletionProtected(.busy)
            default: throw SkiffError.http(409, message)
            }
        }
    }
    func list() async throws -> [FileTransfer] { try await repository.get(Self.prefix) }
    func get(_ id: String) async throws -> FileTransfer { try await repository.get(path(id)) }
    func create(source: String, target: String, name: String, size: Int64, hash: String) async throws -> FileTransfer {
        try await repository.write(Self.prefix, "POST", ["source_node_id": source, "target_node_id": target,
                                      "file_name": name, "file_size": size, "sha256": hash])
    }
    func send(_ id: String, signal: TransferSignal) async throws {
        try await repository.change(path(id) + "/signals", "POST", signal.fields)
    }
    func signals(_ id: String, after: Int) async throws -> [SequencedSignal] {
        try await repository.get(path(id) + "/signals?after=\(after)")
    }
    func fail(_ id: String, reason: String? = nil, canceled: Bool = true) async throws {
        var fields: [String: Any] = ["canceled": canceled]
        if !canceled { fields["reason"] = reason ?? TransferError.connectionFailed.localizedDescription }
        try await repository.change(path(id) + "/fail", "POST", fields)
    }
    func failReceipt(_ id: String, reason: String, canceled: Bool) async throws -> FileTransfer {
        let fields: [String: Any] = canceled ? ["canceled": true] : ["canceled": false, "reason": reason]
        return try await repository.write(path(id) + "/fail", "POST", fields)
    }
    func renew(nodeID: String, connectionID: String) async throws {
        try await repository.change("/api/v1/nodes/" + HTTPClient.segment(nodeID) + "/renew-connection", "POST", ["connection_id": connectionID])
    }
    private func path(_ id: String) -> String { Self.prefix + "/" + HTTPClient.segment(id) }
    func ticketURL(node: String, kind: String, origin: String) async throws -> URL {
        guard ["terminal", "desktop"].contains(kind) else { throw SkiffError.invalidInput }
        struct Ticket: Decodable { var ticket: String }
        let result: Ticket = try await repository.write("/api/v1/nodes/" + HTTPClient.segment(node) + "/session-ticket",
                                                         "POST", ["kind": kind])
        guard !result.ticket.isEmpty, var url = URLComponents(string: origin + "/ws/" + kind + "/" + HTTPClient.segment(node))
        else { throw SkiffError.invalidResponse }
        url.scheme = url.scheme == "https" ? "wss" : "ws"
        url.queryItems = [URLQueryItem(name: "ticket", value: result.ticket)]
        guard let address = url.url else { throw SkiffError.invalidResponse }
        return address
    }
}

struct ReceivedFile: Equatable {
    var id: String
    var name: String
    var localName: String
    var acknowledgedPath: String
    var folderWarning: Bool = false
}

struct ReceiveFolder {
    let bookmark: Data
    let name: String
    init(url: URL) throws {
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        guard try url.resourceValues(forKeys: [.isDirectoryKey]).isDirectory == true else { throw TransferError.folderUnavailable }
        bookmark = try url.bookmarkData(options: .minimalBookmark, includingResourceValuesForKeys: nil, relativeTo: nil)
        name = url.lastPathComponent
    }
    init(bookmark: Data, name: String) { self.bookmark = bookmark; self.name = name }
    func withURL<T>(_ action: (URL) throws -> T) throws -> T {
        var stale = false
        let url = try URL(resolvingBookmarkData: bookmark, options: .withoutUI, relativeTo: nil, bookmarkDataIsStale: &stale)
        guard !stale else { throw TransferError.folderUnavailable }
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        return try action(url)
    }
}

struct TransferDisk {
    let root: URL
    let archive: URL
    private let fm = FileManager.default
    init(scope: String, documents: URL? = nil, cache: URL? = nil) {
        let docs = documents ?? SkiffStorage.current.documentsDirectory
        let support = cache ?? SkiffStorage.current.temporaryDirectory
        archive = docs
        root = support.appendingPathComponent("SkiffP2P", isDirectory: true).appendingPathComponent(scope, isDirectory: true)
    }
    func prepare() throws {
        try fm.createDirectory(at: root, withIntermediateDirectories: true)
        try fm.createDirectory(at: archive, withIntermediateDirectories: true)
    }
    static func metadata(_ file: URL) throws -> (Int64, String) {
        guard try file.resourceValues(forKeys: [.isRegularFileKey]).isRegularFile == true else { throw TransferError.invalidFile }
        let handle = try FileHandle(forReadingFrom: file)
        defer { try? handle.close() }
        var size: Int64 = 0
        var digest = SHA256()
        while let data = try handle.read(upToCount: 1 << 20), !data.isEmpty {
            try Task.checkCancellation()
            size += Int64(data.count); digest.update(data: data)
        }
        return (size, digest.finalize().map { String(format: "%02x", $0) }.joined())
    }
    static func validName(_ name: String) -> Bool {
        !name.isEmpty && name != "." && name != ".." && name.utf8.count <= 255 &&
        name.rangeOfCharacter(from: CharacterSet(charactersIn: "/\\\0\r\n")) == nil
    }
    static func uniqueURL(in directory: URL, name: String) throws -> URL {
        guard validName(name) else { throw TransferError.invalidFile }
        let fm = FileManager.default
        let base = (name as NSString).deletingPathExtension
        let ext = (name as NSString).pathExtension
        var i = 0
        while true {
            let suffix = i == 0 ? "" : " (\(i))"
            var extensionPart = ext.isEmpty ? "" : "." + ext
            // Keep at least one stem character even for a maximum-length extension.
            while (suffix + extensionPart).utf8.count > 240 { extensionPart.removeLast() }
            var stem = base
            while (stem + suffix + extensionPart).utf8.count > 255 && !stem.isEmpty { stem.removeLast() }
            let candidate = i == 0 ? name : stem + suffix + extensionPart
            let url = directory.appendingPathComponent(candidate)
            if !fm.fileExists(atPath: url.path), (try? fm.destinationOfSymbolicLink(atPath: url.path)) == nil { return url }
            i += 1
        }
    }
    func partial(_ id: String) -> URL { root.appendingPathComponent(HTTPClient.segment(id) + ".part") }
    func staged(_ id: String) -> URL { root.appendingPathComponent(HTTPClient.segment(id) + ".upload") }
    func finalize(_ transfer: FileTransfer, partial file: URL, folder: ReceiveFolder?) throws -> ReceivedFile {
        let (size, sum) = try Self.metadata(file)
        guard size == transfer.file_size, sum == transfer.sha256 else {
            try? fm.removeItem(at: file)
            throw TransferError.checksum
        }
        return try commitVerified(transfer, partial: file, folder: folder)
    }
    // Only called after streaming SHA-256/length verification (or finalize).
    // Avoid reading a multi-GB received file again on the UI actor.
    fileprivate func commitVerified(_ transfer: FileTransfer, partial file: URL, folder: ReceiveFolder?) throws -> ReceivedFile {
        try Task.checkCancellation()
        var destination = try Self.uniqueURL(in: archive, name: transfer.file_name)
        // renameatx_np(RENAME_EXCL) atomically refuses overwrite, including a
        // competing system Files operation between the name check and move.
        while true {
            let status = file.path.withCString { source in
                destination.path.withCString { target in renameatx_np(AT_FDCWD, source, AT_FDCWD, target, UInt32(RENAME_EXCL)) }
            }
            if status == 0 { break }
            let code = errno
            guard code == EEXIST else { throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO) }
            destination = try Self.uniqueURL(in: archive, name: transfer.file_name)
        }
        var result = ReceivedFile(id: transfer.id, name: transfer.file_name, localName: destination.lastPathComponent,
                                  acknowledgedPath: destination.path)
        if let folder {
            do {
                try folder.withURL { dir in
                    let target = try Self.uniqueURL(in: dir, name: transfer.file_name)
                    // Coordinate access for iCloud Drive and other document providers.
                    let coordinator = NSFileCoordinator()
                    var coordinationError: NSError?
                    var copyError: Error?
                    coordinator.coordinate(writingItemAt: target, options: [], error: &coordinationError) { url in
                        do { try fm.copyItem(at: destination, to: url) } catch { copyError = error }
                    }
                    if let error = coordinationError ?? copyError as NSError? { throw error }
                    result.acknowledgedPath = target.path
                }
            } catch { result.folderWarning = true }
        }
        return result
    }
}


struct TransferControl: Codable {
    var type: String
    var file_name: String? = nil
    var file_size: Int64? = nil
    var sha256: String? = nil
    var saved_path: String? = nil
    var error: String? = nil
}

enum DirectICE {
    static let defaults = ["stun:stun.miwifi.com:3478", "stun:stun.cloudflare.com:3478"]
    static func fallback(_ configured: [String]?) -> [String] {
        let valid = (configured ?? []).filter { $0.hasPrefix("stun:") && !$0.contains("@") }
        return valid.isEmpty ? defaults : valid
    }

    static func servers(_ supplied: [TransferICEServer]?, fallback stun: [String]) -> [RTCIceServer] {
        guard let supplied else { return [RTCIceServer(urlStrings: fallback(stun))] }
        return supplied.map { RTCIceServer(urlStrings: $0.urls, username: $0.username, credential: $0.credential) }
    }
}

// A single target-side stream owns its temporary file. There is no receipt,
// persisted offset or transfer log; only verified files survive the transfer.
final class IncomingFile {
    private let transfer: FileTransfer
    private let disk: TransferDisk
    private let file: URL
    private var handle: FileHandle?
    private var digest = SHA256()
    private(set) var count: Int64 = 0
    init(transfer: FileTransfer, disk: TransferDisk) throws {
        self.transfer = transfer; self.disk = disk
        try disk.prepare()
        file = disk.partial(UUID().uuidString)
    }
    func metadata(_ control: TransferControl) throws {
        guard handle == nil, control.type == "metadata", control.file_name == transfer.file_name,
              control.file_size == transfer.file_size, control.sha256 == transfer.sha256,
              transfer.file_size >= 0, TransferDisk.validName(transfer.file_name) else { throw TransferError.invalidFile }
        guard FileManager.default.createFile(atPath: file.path, contents: nil) else { throw TransferError.invalidFile }
        handle = try FileHandle(forWritingTo: file)
    }
    func append(_ data: Data) throws {
        guard let handle, !data.isEmpty, data.count <= 64 * 1024, Int64(data.count) <= transfer.file_size - count else { throw TransferError.invalidFile }
        try handle.write(contentsOf: data)
        digest.update(data: data); count += Int64(data.count)
    }
    func finish(folder: ReceiveFolder?) throws -> ReceivedFile {
        guard let handle, count == transfer.file_size,
              digest.finalize().map({ String(format: "%02x", $0) }).joined() == transfer.sha256 else { throw TransferError.checksum }
        try handle.close(); self.handle = nil
        return try disk.commitVerified(transfer, partial: file, folder: folder)
    }
    deinit { try? handle?.close(); try? FileManager.default.removeItem(at: file) }
}

@MainActor
final class TransferPeer: NSObject, RTCPeerConnectionDelegate, RTCDataChannelDelegate {
    private static let factory = RTCPeerConnectionFactory()
    let record: FileTransfer
    let outgoing: Bool
    private let peer: RTCPeerConnection
    private let incoming: IncomingFile?
    private let selected: URL?
    private let folder: ReceiveFolder?
    private var handle: FileHandle?
    private var channel: RTCDataChannel?
    private var timeout: Task<Void, Never>?
    private var candidates: [ICECandidate] = []
    private var localCandidates: [TransferSignal] = []
    private var localDescriptionSent = false
    private var remoteSet = false
    private(set) var started = false
    private var endSent = false
    private var transportEnded = false
    private var sent: Int64 = 0
    private var lastReported: Int64 = 0
    private var lastProgress = Date.distantPast
    private var closed = false
    var publishSignal: ((TransferSignal) -> Void)?
    var progress: ((Int64) -> Void)?
    var finished: ((String?, Error?) -> Void)?

    init(record: FileTransfer, disk: TransferDisk, source: URL?, folder: ReceiveFolder?, stun: [String]) throws {
        self.record = record; selected = source; outgoing = source != nil; self.folder = folder
        incoming = source == nil ? try IncomingFile(transfer: record, disk: disk) : nil
        let config = RTCConfiguration()
        config.sdpSemantics = .unifiedPlan
        config.iceServers = DirectICE.servers(record.ice_servers, fallback: stun)
        let constraints = RTCMediaConstraints(mandatoryConstraints: nil, optionalConstraints: nil)
        guard let connection = Self.factory.peerConnection(with: config, constraints: constraints, delegate: nil) else { throw TransferError.connectionFailed }
        peer = connection
        super.init()
        peer.delegate = self
        if let source {
            handle = try FileHandle(forReadingFrom: source)
            let options = RTCDataChannelConfiguration()
            options.isOrdered = true
            options.maxRetransmits = -1
            options.maxPacketLifeTime = -1
            guard let dc = peer.dataChannel(forLabel: "skiff-file", configuration: options) else { throw TransferError.connectionFailed }
            channel = dc; dc.delegate = self
        }
        armTimeout(handshake: true)
    }
    private func armTimeout(handshake: Bool = false) {
        timeout?.cancel()
        timeout = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(handshake ? 25 : 30)) } catch { return }
            self?.fail(handshake ? TransferError.handshakeTimeout : TransferError.stalled)
        }
    }
    func offer() async throws {
        guard !closed else { return }
        let description = try await peer.offer(for: RTCMediaConstraints(mandatoryConstraints: nil, optionalConstraints: nil))
        guard !closed else { return }
        try await peer.setLocalDescription(description)
        sendDescription(.init(type: "offer", sdp: description.sdp))
    }
    func apply(_ signal: TransferSignal) async throws {
        guard !closed else { return }
        switch signal.type {
        case "offer", "answer":
            guard !remoteSet, let sdp = signal.sdp, signal.type == (outgoing ? "answer" : "offer") else { throw TransferError.invalidFile }
            try await peer.setRemoteDescription(RTCSessionDescription(type: outgoing ? .answer : .offer, sdp: sdp))
            guard !closed else { return }
            remoteSet = true
            for candidate in candidates where !closed { await add(candidate) }
            candidates = []
            if !closed, !outgoing {
                let description = try await peer.answer(for: RTCMediaConstraints(mandatoryConstraints: nil, optionalConstraints: nil))
                guard !closed else { return }
                try await peer.setLocalDescription(description)
                sendDescription(.init(type: "answer", sdp: description.sdp))
            }
        case "ice_candidate":
            guard let candidate = signal.candidate, Self.accepts(candidate.candidate) else { return }
            if !remoteSet { candidates.append(candidate) }
            else { await add(candidate) }
        case "cancel": fail(TransferError.remoteCancelled)
        default: break
        }
    }
    static func accepts(_ candidate: String) -> Bool {
        !candidate.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }
    private func add(_ candidate: ICECandidate) async {
        // WebRTC may reject a single stale or invalid candidate. Other routes can still connect.
        try? await peer.add(RTCIceCandidate(sdp: candidate.candidate, sdpMLineIndex: candidate.sdpMLineIndex, sdpMid: candidate.sdpMid))
    }
    private func sendDescription(_ signal: TransferSignal) {
        guard !closed else { return }
        publishSignal?(signal); localDescriptionSent = true
        localCandidates.forEach { publishSignal?($0) }; localCandidates = []
    }
    private func sendCandidate(_ candidate: RTCIceCandidate) {
        guard !closed, Self.accepts(candidate.sdp) else { return }
        let signal = TransferSignal(type: "ice_candidate", candidate: .init(candidate: candidate.sdp, sdpMid: candidate.sdpMid, sdpMLineIndex: candidate.sdpMLineIndex))
        if localDescriptionSent { publishSignal?(signal) } else { localCandidates.append(signal) }
    }
    private func send(_ control: TransferControl) throws {
        guard let channel, channel.sendData(RTCDataBuffer(data: try JSONEncoder().encode(control), isBinary: false)) else { throw TransferError.connectionFailed }
    }
    private func opened() {
        guard !closed, !started, channel?.readyState == .open else { return }
        started = true; armTimeout(); progress?(0)
        if outgoing {
            do {
                try send(.init(type: "metadata", file_name: record.file_name, file_size: record.file_size, sha256: record.sha256))
                try pump()
            } catch { fail(error) }
        }
    }
    // Bounded buffering; WebRTC notifies when bytes have drained. No timer or
    // cloud upload is involved. File bytes are read only as capacity permits.
    private func pump() throws {
        guard outgoing, started, !closed, !endSent, let channel, channel.readyState == .open, let handle else { return }
        reportSent()
        while channel.bufferedAmount < 512 * 1024 {
            if let data = try handle.read(upToCount: 64 * 1024), !data.isEmpty {
                guard sent + Int64(data.count) <= record.file_size,
                      channel.sendData(RTCDataBuffer(data: data, isBinary: true)) else { throw TransferError.connectionFailed }
                sent += Int64(data.count)
            } else {
                guard sent == record.file_size else { throw TransferError.checksum }
                try send(.init(type: "end")); endSent = true
                try handle.close(); self.handle = nil
                return
            }
        }
    }
    private func reportSent() {
        guard outgoing, let channel, !closed, !transportEnded, started else { return }
        // bufferedAmount includes control frames. Clamp conservatively to file bytes.
        let count = max(0, sent - Int64(clamping: channel.bufferedAmount))
        guard count > lastReported else { return }
        armTimeout()
        if count == record.file_size || count - lastReported >= 256 * 1024 || Date().timeIntervalSince(lastProgress) >= 0.15 {
            lastReported = count; lastProgress = .now; progress?(count)
        }
    }
    private func received(_ buffer: RTCDataBuffer) {
        guard !closed else { return }
        if !started { opened() }
        guard started else { return }
        do {
            if buffer.isBinary {
                guard let incoming else { throw TransferError.invalidFile }
                try incoming.append(buffer.data)
                if incoming.count == record.file_size || incoming.count - lastReported >= 256 * 1024 || Date().timeIntervalSince(lastProgress) >= 0.15 {
                    lastReported = incoming.count; lastProgress = .now; armTimeout(); progress?(incoming.count)
                }
            } else {
                guard buffer.data.count <= 8192 else { throw TransferError.invalidFile }
                let message = try JSONDecoder().decode(TransferControl.self, from: buffer.data)
                switch message.type {
                case "metadata":
                    guard let incoming else { throw TransferError.invalidFile }
                    try incoming.metadata(message)
                case "end":
                    guard let incoming else { throw TransferError.invalidFile }
                    let saved = try incoming.finish(folder: folder)
                    // Acknowledge the direct sender and report the same
                    // authoritative terminal status via the node connection.
                    try send(.init(type: "completed", saved_path: saved.acknowledgedPath))
                    terminate(path: saved.acknowledgedPath)
                case "completed":
                    guard outgoing, endSent, let path = message.saved_path, !path.isEmpty else { throw TransferError.invalidFile }
                    terminate(path: path)
                case "failed", "error":
                    if message.error == TransferError.cancelled.localizedDescription {
                        fail(TransferError.remoteCancelled)
                    } else { fail(message.error.map(TransferError.remoteFailure) ?? TransferError.connectionFailed) }
                default: throw TransferError.invalidFile
                }
            }
        } catch { fail(error) }
    }
    func fail(_ error: Error) { terminate(error: error) }
    func shutdown() { terminate() }

    // ACK, snapshot, cancellation and timeout all take the same one-shot exit.
    // A silent shutdown (no path or error) leaves notification to the controller.
    private func terminate(path: String? = nil, error: Error? = nil) {
        guard !closed else { return }
        closed = true
        timeout?.cancel(); timeout = nil
        var drain = !outgoing && path != nil
        if !outgoing, let error {
            switch error {
            case TransferError.remoteCancelled: break // Don't echo the sender's cancellation.
            default: drain = (try? send(.init(type: "failed", error: error.localizedDescription))) != nil
            }
        }
        let channel = self.channel
        self.channel = nil
        channel?.delegate = nil
        peer.delegate = nil
        try? handle?.close(); handle = nil
        // Keep both native objects alive until the callback stack has unwound.
        // Only a receiver with a final control frame needs time to drain it.
        DispatchQueue.main.asyncAfter(deadline: .now() + (drain ? 1 : 0)) { [peer] in
            channel?.close()
            peer.close()
        }
        let completion = finished
        let report = progress
        finished = nil; progress = nil; publishSignal = nil
        if outgoing, path != nil { report?(record.file_size) }
        if path != nil || error != nil { completion?(path, error) }
    }

    func transportClosed() {
        guard !closed, !transportEnded else { return }
        transportEnded = true
        guard outgoing, endSent else { fail(TransferError.connectionFailed); return }
        // ICE/DTLS closure may overtake an already queued ACK or the receiver's
        // authoritative completion snapshot. Never treat close alone as success.
        timeout?.cancel()
        timeout = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(1)) } catch { return }
            self?.fail(TransferError.connectionFailed)
        }
    }

    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didChange stateChanged: RTCSignalingState) {}
    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didAdd stream: RTCMediaStream) {}
    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didRemove stream: RTCMediaStream) {}
    nonisolated func peerConnectionShouldNegotiate(_ peerConnection: RTCPeerConnection) {}
    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didChange newState: RTCIceConnectionState) {
        if newState == .failed || newState == .closed { DispatchQueue.main.async { [weak self] in self?.transportClosed() } }
    }
    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didChange newState: RTCIceGatheringState) {}
    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didGenerate candidate: RTCIceCandidate) {
        DispatchQueue.main.async { [weak self] in self?.sendCandidate(candidate) }
    }
    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didRemove candidates: [RTCIceCandidate]) {}
    nonisolated func peerConnection(_ peerConnection: RTCPeerConnection, didOpen dataChannel: RTCDataChannel) {
        dataChannel.delegate = self
        DispatchQueue.main.async { [weak self] in
            guard let self, !self.closed, !self.outgoing, self.channel == nil,
                  dataChannel.label == "skiff-file", dataChannel.isOrdered else {
                dataChannel.delegate = nil; dataChannel.close(); return
            }
            self.channel = dataChannel; self.opened()
        }
    }
    nonisolated func dataChannelDidChangeState(_ dataChannel: RTCDataChannel) {
        DispatchQueue.main.async { [weak self] in
            guard let self, self.channel === dataChannel else { return }
            switch dataChannel.readyState {
            case .open: self.opened()
            case .closed: self.transportClosed()
            default: break
            }
        }
    }
    nonisolated func dataChannel(_ dataChannel: RTCDataChannel, didReceiveMessageWith buffer: RTCDataBuffer) {
        DispatchQueue.main.async { [weak self] in
            guard let self, self.channel === dataChannel else { return }
            self.received(buffer)
        }
    }
    nonisolated func dataChannel(_ dataChannel: RTCDataChannel, didChangeBufferedAmount amount: UInt64) {
        DispatchQueue.main.async { [weak self] in
            guard let self, self.channel === dataChannel, !self.transportEnded else { return }
            self.reportSent()
            do { try self.pump() } catch { self.fail(error) }
        }
    }
}

@MainActor
final class DeviceTransferController: ObservableObject {
    @Published private(set) var records: [FileTransfer] = []
    @Published private(set) var failures: [TransferFailure] = []
    @Published private(set) var folder: ReceiveFolder?
    @Published private(set) var connected = false
    @Published private(set) var toast: TransferToast?
    @Published private(set) var working = false
    @Published var issue: Error?
    struct TransferToast: Identifiable {
        let id = UUID()
        let name: String
        let success: Bool
        let peerName: String?
        let outgoing: Bool
    }
    let defaults: UserDefaults
    private let storage: SkiffStorage
    private var api: DeviceAPI?
    private var disk: TransferDisk?
    private var nodeID = ""
    private var userID = ""
    private var name = ""
    private var preview = false
    private var generation = 0
    private var connectionGeneration = 0
    private var socket: URLSessionWebSocketTask?
    private(set) var connectionID: String?
    private var socketBearer: String?
    private var connectionTask: Task<Void, Never>?
    private var peers: [String: TransferPeer] = [:]
    private var outgoingFiles: [String: URL] = [:]
    private var outgoingSignals: [String: Task<Void, Never>] = [:]
    private var incomingSignals: [String: Task<Void, Never>] = [:]
    private var handshakePolls: [String: Task<Void, Never>] = [:]
    private var completedToastIDs = Set<String>()
    private var terminalIDs = Set<String>()
    private struct FailureReport {
        var reason: String
        var canceled: Bool
    }
    private var pendingFailureReports: [String: FailureReport] = [:]
    private var failureReports: [String: Task<Void, Never>] = [:]
    private var cursors: [String: Int] = [:]
    private var syncingSignals = Set<String>()
    private var pendingSignals = Set<String>()
    private var syncing = false
    private var refreshPending = false
    private var sendTask: Task<Void, Never>?
    private var chatCompletions: [String: CheckedContinuation<Void, Error>] = [:]
    private var toastTask: Task<Void, Never>?
    private var snapshotRevision = 0
    private var activeRegistration = false
    init(defaults: UserDefaults? = nil, storage: SkiffStorage = .current) {
        self.defaults = defaults ?? storage.defaults
        self.storage = storage
    }
    private var bookmarkKey: String { "receiveFolder.bookmark." + nodeID }
    private var folderKey: String { "receiveFolder.name." + nodeID }
    var onConnection: (() -> Void)?
    var onExpired: (() -> Void)?
    var onFailureReported: (() -> Void)?

    func configure(api: DeviceAPI?, nodeID: String, preview: Bool) {
        guard self.nodeID != nodeID || self.preview != preview else { return }
        reset()
        self.api = api; self.nodeID = nodeID; self.preview = preview
        let temporary = preview ? storage.temporaryDirectory.appendingPathComponent("SkiffPreview-" + UUID().uuidString) : nil
        disk = TransferDisk(scope: nodeID, documents: temporary ?? storage.documentsDirectory, cache: temporary ?? storage.temporaryDirectory)
        // No recovery receipts or partials from an earlier process are used.
        if let disk { try? FileManager.default.removeItem(at: disk.root) }
        if !preview, !storage.isIsolated {
            let oldRoot = storage.applicationSupportDirectory
                .appendingPathComponent("SkiffTransfers", isDirectory: true)
            try? FileManager.default.removeItem(at: oldRoot)
        }
        if !preview, let data = defaults.data(forKey: bookmarkKey), let name = defaults.string(forKey: folderKey) {
            folder = ReceiveFolder(bookmark: data, name: name)
        }
    }
    func reset() {
        generation += 1; stopConnection(silent: true)
        sendTask?.cancel(); sendTask = nil; toastTask?.cancel(); toastTask = nil
        for peer in peers.values { peer.shutdown() }
        for task in outgoingSignals.values { task.cancel() }
        for task in incomingSignals.values { task.cancel() }
        for task in handshakePolls.values { task.cancel() }
        handshakePolls = [:]; completedToastIDs = []; terminalIDs = []
        for task in failureReports.values { task.cancel() }
        failureReports = [:]; pendingFailureReports = [:]
        peers = [:]; outgoingSignals = [:]; incomingSignals = [:]; cursors = [:]
        syncingSignals = []; pendingSignals = []
        outgoingFiles = [:]
        if let disk { try? FileManager.default.removeItem(at: disk.root) }
        if preview, let disk { try? FileManager.default.removeItem(at: disk.archive) }
        api = nil; disk = nil; nodeID = ""; userID = ""; name = ""; preview = false
        records = []; folder = nil; working = false; syncing = false; refreshPending = false
        issue = nil; toast = nil; failures = []
    }
    func chooseFolder(_ url: URL) {
        do {
            let selected = try ReceiveFolder(url: url)
            folder = selected
            if !preview { defaults.set(selected.bookmark, forKey: bookmarkKey); defaults.set(selected.name, forKey: folderKey) }
        } catch { issue = TransferError.folderUnavailable }
    }
    func clearFolder() {
        folder = nil
        if !preview { defaults.removeObject(forKey: bookmarkKey); defaults.removeObject(forKey: folderKey) }
    }
    static func registration(userID: String, nodeID: String, name: String) -> [String: Any] {
        var capabilities = DeviceIdentity.fields(id: nodeID, name: name)
        capabilities.removeValue(forKey: "node_id"); capabilities.removeValue(forKey: "name")
        return ["type": "register", "user_id": userID, "node_id": nodeID, "name": name,
                "engines": [], "detected_engines": [], "os_version": DeviceIdentity.osVersion, "capabilities": capabilities]
    }
    static func socketRequest(origin: String, token: String) throws -> URLRequest {
        guard var address = URLComponents(string: origin + "/ws/node") else { throw SkiffError.invalidGateway }
        address.scheme = address.scheme == "https" ? "wss" : "ws"
        guard let url = address.url else { throw SkiffError.invalidGateway }
        var request = URLRequest(url: url)
        request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        return request
    }
    func startConnection(userID: String, name: String) {
        guard !preview, let api, connectionTask == nil, !nodeID.isEmpty else { return }
        self.userID = userID; self.name = name
        activeRegistration = true
        connectionGeneration += 1
        let epoch = connectionGeneration
        let id = nodeID
        connectionTask = Task { [weak self] in
            await api.repository.auth.onRenewal { [weak self] _ in await self?.renewConnection() }
            var delay = 0.25
            var rejected: String?
            while !Task.isCancelled {
                guard let self, self.connectionGeneration == epoch, self.activeRegistration else { return }
                let configuration = URLSessionConfiguration.ephemeral
                configuration.timeoutIntervalForRequest = 30
                let transport = URLSession(configuration: configuration, delegate: NoRedirect(), delegateQueue: nil)
                var heartbeat: Task<Void, Never>?
                do {
                    let value = try await api.repository.auth.validSession(rejectedToken: rejected)
                    rejected = nil
                    let ws = transport.webSocketTask(with: try Self.socketRequest(origin: value.origin, token: value.token))
                    self.socket = ws; self.socketBearer = value.token
                    ws.resume()
                    try await self.writeSocket(Self.registration(userID: userID, nodeID: id, name: name), to: ws)
                    heartbeat = Task { [weak self] in
                        while !Task.isCancelled {
                            do {
                                try await Task.sleep(for: .seconds(15))
                                guard let self, self.socket === ws else { return }
                                try await self.writeSocket(["type": "heartbeat"], to: ws)
                            } catch { ws.cancel(with: .goingAway, reason: nil); return }
                        }
                    }
                    while !Task.isCancelled, self.connectionGeneration == epoch {
                        let message = try await ws.receive()
                        guard self.connectionGeneration == epoch else { break }
                        let data: Data
                        switch message {
                        case .string(let string): data = Data(string.utf8)
                        case .data(let bytes): data = bytes
                        @unknown default: continue
                        }
                        if self.handleSocket(data) { delay = 0.25 }
                    }
                } catch SkiffError.expired {
                    self.onExpired?(); transport.invalidateAndCancel(); heartbeat?.cancel(); return
                } catch {
                    if (self.socket?.response as? HTTPURLResponse)?.statusCode == 401 {
                        rejected = try? await api.repository.auth.validSession().token
                    }
                }
                heartbeat?.cancel()
                transport.invalidateAndCancel()
                guard self.connectionGeneration == epoch else { return }
                self.socket = nil; self.connectionID = nil; self.connected = false
                self.failPeers(TransferError.connectionFailed)
                do { try await Task.sleep(for: .seconds(delay + Double.random(in: 0...delay * 0.2))) } catch { return }
                delay = min(15, delay * 2)
            }
        }
    }
    func stopConnection(silent: Bool = false) {
        if !silent { failPeers(TransferError.connectionFailed) }
        activeRegistration = false; connectionGeneration += 1
        connectionTask?.cancel(); connectionTask = nil
        connectionID = nil; connected = false
        socket?.cancel(with: .goingAway, reason: nil); socket = nil
        failPeers(TransferError.connectionFailed, silent: true)
    }
    private func renewConnection() async {
        guard let api, let connectionID, let ws = socket else { return }
        do {
            let session = try await api.repository.auth.validSession()
            try await api.renew(nodeID: nodeID, connectionID: connectionID)
            if socket === ws { socketBearer = session.token }
        }
        catch {
            // A token may have rotated immediately before registration.
            // Reconnect only when the same generation is no longer valid.
            if case SkiffError.http(409, _) = error, socket === ws { ws.cancel(with: .goingAway, reason: nil) }
        }
    }
    private func writeSocket(_ fields: [String: Any], to ws: URLSessionWebSocketTask) async throws {
        let data = try JSONSerialization.data(withJSONObject: fields)
        try await ws.send(.string(String(decoding: data, as: UTF8.self)))
    }
    func handleSocket(_ data: Data) -> Bool {
        guard let body = try? JSONSerialization.jsonObject(with: data) as? [String: Any], let type = body["type"] as? String else { return false }
        if type == "registered", let id = body["connection_id"] as? String, !id.isEmpty,
           body["node_id"] as? String == nodeID, body["user_id"] as? String == userID {
            connectionID = id; connected = true; onConnection?()
            if let api {
                Task {
                    if let current = try? await api.repository.auth.validSession(), current.token != socketBearer {
                        await renewConnection()
                    }
                }
            }
            return true
        }
        guard type == "transfer_signal",
              let raw = body["transfer"] as? [String: Any], let id = raw["id"] as? String, !terminalIDs.contains(id),
              let signal = body["signal"] as? [String: Any],
              let signalData = try? JSONSerialization.data(withJSONObject: signal),
              let decoded = try? JSONDecoder().decode(TransferSignal.self, from: signalData) else { return false }
        if decoded.type == "cancel" { peers[id]?.fail(TransferError.remoteCancelled); return false }
        if peers[id] == nil {
            guard let disk, let encoded = try? JSONSerialization.data(withJSONObject: raw),
                  let record = try? JSONDecoder().decode(FileTransfer.self, from: encoded), record.target_node_id == nodeID,
                  record.active else { return false }
            do { try addPeer(record, disk: disk, source: nil) }
            catch {
                terminalIDs.insert(id)
                rememberFailure(record, error: error)
                reportFailure(id, error: error)
                return false
            }
        }
        let previous = incomingSignals[id]
        incomingSignals[id] = Task { [weak self] in
            await previous?.value
            guard !Task.isCancelled, let self, let peer = self.peers[id] else { return }
            do { try await peer.apply(decoded) } catch { peer.fail(error) }
        }
        return false
    }
    private func addPeer(_ record: FileTransfer, disk: TransferDisk, source: URL?) throws {
        let id = record.id
        guard !terminalIDs.contains(id), peers[id] == nil else { throw TransferError.invalidFile }
        let peer = try TransferPeer(record: record, disk: disk, source: source, folder: folder, stun: defaults.stringArray(forKey: "transfer.stun") ?? DirectICE.defaults)
        peers[id] = peer
        if let source { outgoingFiles[id] = source }
        update(record)
        peer.publishSignal = { [weak self] signal in self?.enqueueSignal(id, signal: signal) }
        peer.progress = { [weak self] count in
            guard let self, var row = self.records.first(where: { $0.id == id }) else { return }
            self.handshakePolls.removeValue(forKey: id)?.cancel()
            row.status = "transferring"
            row.bytes_transferred = max(row.bytes_transferred ?? 0, min(count, row.file_size))
            self.update(row)
            if source == nil { self.enqueueStatus(id, status: "transferring", count: count) }
        }
        peer.finished = { [weak self] path, error in
            guard let self else { return }
            if let error {
                if self.chatCompletions[id] == nil {
                    if case TransferError.remoteCancelled = error {} else { self.reportFailure(id, error: error) }
                }
                self.finish(id, error: error)
            } else {
                if source == nil { self.enqueueStatus(id, status: "completed", path: path) }
                self.finish(id)
            }
        }
        if source != nil {
            // Only while establishing this individual connection, not a workspace/list poll.
            // SSE remains the fast path; this catches missed or delayed signaling events.
            handshakePolls[id] = Task { [weak self, weak peer] in
                while !Task.isCancelled {
                    guard let self, let peer, self.peers[id] === peer, !peer.started else { return }
                    await self.signalAvailable(id)
                    do { try await Task.sleep(for: .milliseconds(300)) } catch { return }
                }
            }
        }
    }
    private func enqueueSignal(_ id: String, signal: TransferSignal) {
        guard let api, let peer = peers[id] else { return }
        if peer.outgoing {
            let previous = outgoingSignals[id]
            outgoingSignals[id] = Task { [weak self] in
                await previous?.value
                guard !Task.isCancelled, let self, self.peers[id] === peer else { return }
                do { try await api.send(id, signal: signal) }
                catch { peer.fail(error) }
            }
        } else {
            guard let ws = socket else { peer.fail(TransferError.connectionFailed); return }
            enqueueWire(id, ["type": "transfer_signal", "transfer": ["id": id], "signal": signal.fields], ws: ws)
        }
    }
    private func enqueueStatus(_ id: String, status: String, count: Int64? = nil, path: String? = nil) {
        guard let ws = socket else { return }
        var record: [String: Any] = ["id": id, "status": status]
        if let count { record["bytes_transferred"] = count }
        if let path { record["saved_path"] = path }
        enqueueWire(id, ["type": "transfer_status", "transfer": record], ws: ws)
    }
    private func enqueueWire(_ id: String, _ fields: [String: Any], ws: URLSessionWebSocketTask) {
        let previous = outgoingSignals[id]
        outgoingSignals[id] = Task { [weak self] in
            await previous?.value
            guard !Task.isCancelled, let self, self.socket === ws else { return }
            do { try await self.writeSocket(fields, to: ws) }
            catch { self.peers[id]?.fail(error) }
        }
    }
    func signalAvailable(_ id: String) async {
        guard let api, let peer = peers[id], peer.outgoing else { return }
        if syncingSignals.contains(id) { pendingSignals.insert(id); return }
        syncingSignals.insert(id)
        defer { syncingSignals.remove(id) }
        repeat {
            pendingSignals.remove(id)
            do {
                let rows = try await api.signals(id, after: cursors[id] ?? 0)
                guard peers[id] === peer else { return }
                for row in rows.sorted(by: { $0.seq < $1.seq }) where row.seq > (cursors[id] ?? 0) {
                    do { try await peer.apply(row.signal) }
                    catch { peer.fail(error); return }
                    guard peers[id] === peer else { return }
                    cursors[id] = row.seq
                }
            } catch {
                // A reconnect/ready snapshot retries queued signaling.
                return
            }
        } while pendingSignals.contains(id)
    }
    func refresh() async {
        guard !preview, let api else { return }
        flushFailureReports()
        if syncing { refreshPending = true; return }
        syncing = true
        let epoch = generation
        defer { if generation == epoch { syncing = false } }
        repeat {
            refreshPending = false
            let revision = snapshotRevision
            do {
                let list = try await api.list()
                guard generation == epoch, !Task.isCancelled else { return }
                if snapshotRevision != revision {
                    refreshPending = true
                    continue
                }
                for row in list where row.source_node_id == nodeID || row.target_node_id == nodeID {
                    if row.active {
                        // Only peer-owned in-process sessions can continue.
                        if peers[row.id] != nil {
                            var merged = row
                            if let current = records.first(where: { $0.id == row.id }) {
                                if current.status == "transferring" { merged.status = current.status }
                                merged.bytes_transferred = max(current.bytes_transferred ?? 0, row.bytes_transferred ?? 0)
                                merged.target_name = row.target_name ?? current.target_name
                                merged.source_name = row.source_name ?? current.source_name
                            }
                            update(merged)
                        }
                    } else if records.contains(where: { $0.id == row.id }) {
                        peers[row.id]?.shutdown()
                        let error: Error? = row.status == "completed" ? nil :
                            row.error_message.flatMap { $0.isEmpty ? nil : TransferError.remoteFailure($0) } ?? TransferError.connectionFailed
                        finish(row.id, error: error)
                    }
                }
                let authoritativeIDs = Set(list.map(\.id))
                for id in Array(peers.keys) where !authoritativeIDs.contains(id) {
                    peers[id]?.fail(TransferError.connectionFailed)
                }
                for id in Array(peers.keys) where peers[id]?.outgoing == true { await signalAvailable(id) }
            } catch SkiffError.expired {
                if generation == epoch, !Task.isCancelled { onExpired?() }
                return
            }
            catch { return }
        } while refreshPending
    }
    private func update(_ row: FileTransfer) {
        guard row.active, !terminalIDs.contains(row.id), records.first(where: { $0.id == row.id }) != row else { return }
        snapshotRevision += 1
        records.upsert(row)
    }
    func cancel(_ id: String) {
        if let peer = peers[id] { peer.fail(TransferError.cancelled) }
        else if records.contains(where: { $0.id == id }) {
            reportFailure(id, error: TransferError.cancelled)
            finish(id, error: TransferError.cancelled)
        }
    }
    func dismissFailure(_ id: String) { failures.removeAll { $0.id == id } }
    // Local acknowledgement and the SSE completion share this identity set.
    func claimCompletionToast(_ id: String) -> Bool { completedToastIDs.insert(id).inserted }
    private func rememberFailure(_ record: FileTransfer, error: Error) {
        switch error {
        case TransferError.cancelled, TransferError.remoteCancelled: return
        default: break
        }
        failures.removeAll { $0.id == record.id }
        failures.append(.init(record: record, error: error))
    }
    private func reportFailure(_ id: String, error: Error) {
        guard api != nil else { return }
        let canceled: Bool
        if case TransferError.cancelled = error { canceled = true } else { canceled = false }
        let reason: String
        if case SkiffError.http(_, let message) = error { reason = message }
        else if case TransferError.connectionFailed = error { reason = "connection_failed" }
        else { reason = error.localizedDescription }
        pendingFailureReports[id] = .init(reason: reason, canceled: canceled)
        flushFailureReports()
    }
    private func flushFailureReports() {
        guard let api else { return }
        let epoch = generation
        for (id, report) in pendingFailureReports where failureReports[id] == nil {
            failureReports[id] = Task { [weak self] in
                do {
                    try await api.fail(id, reason: report.reason, canceled: report.canceled)
                    guard let self, self.generation == epoch else { return }
                    self.pendingFailureReports.removeValue(forKey: id)
                    self.failureReports.removeValue(forKey: id)
                    self.onFailureReported?()
                } catch {
                    guard let self, self.generation == epoch else { return }
                    self.failureReports.removeValue(forKey: id)
                    if case SkiffError.expired = error { self.onExpired?() }
                    else if case SkiffError.http(let status, _) = error, (400..<500).contains(status), status != 429 {
                        self.pendingFailureReports.removeValue(forKey: id)
                    }
                    // Keep undelivered reports in memory for the next ready or foreground
                    // refresh. No extra polling and no cross-account persistence.
                }
            }
        }
    }
    private func finish(_ id: String, error: Error? = nil, silent: Bool = false) {
        guard terminalIDs.insert(id).inserted else { return }
        let row = records.first { $0.id == id }
        records.removeAll { $0.id == id }
        snapshotRevision += 1
        peers.removeValue(forKey: id)
        handshakePolls.removeValue(forKey: id)?.cancel()
        // Preserve already enqueued WS terminal status until it is written.
        incomingSignals.removeValue(forKey: id)?.cancel()
        cursors.removeValue(forKey: id)
        if let file = outgoingFiles.removeValue(forKey: id) { try? FileManager.default.removeItem(at: file) }
        if let task = outgoingSignals.removeValue(forKey: id) { Task { await task.value } }
        if let completion = chatCompletions.removeValue(forKey: id) {
            if let error { completion.resume(throwing: error) }
            else { completion.resume() }
            return
        }
        guard !silent, let row else { return }
        if let error { rememberFailure(row, error: error) }
        else if claimCompletionToast(id) {
            let outgoing = row.source_node_id == nodeID
            notify(row.file_name, success: true, peerName: outgoing ? row.target_name : row.source_name, outgoing: outgoing)
        }
    }
    private func failPeers(_ error: Error, silent: Bool = false) {
        for id in Array(peers.keys) {
            if silent { peers[id]?.shutdown(); finish(id, error: error, silent: true) }
            else { peers[id]?.fail(error) }
        }
    }
    nonisolated private static func stagedSource(_ url: URL, disk: TransferDisk) throws -> (URL, Int64, String) {
        try disk.prepare()
        let accessed = url.startAccessingSecurityScopedResource()
        defer { if accessed { url.stopAccessingSecurityScopedResource() } }
        let file = disk.staged(UUID().uuidString)
        var coordinationError: NSError?
        var copyError: Error?
        NSFileCoordinator().coordinate(readingItemAt: url, options: [], error: &coordinationError) { coordinated in
            do { try FileManager.default.copyItem(at: coordinated, to: file) } catch { copyError = error }
        }
        do {
            if let error = coordinationError ?? copyError as NSError? { throw error }
            let meta = try TransferDisk.metadata(file)
            return (file, meta.0, meta.1)
        } catch { try? FileManager.default.removeItem(at: file); throw error }
    }

    /// Await the existing direct peer, then require the receiver's authoritative terminal receipt.
    func sendChatFile(_ url: URL, filename: String, target: Node) async throws -> DeviceFileRef {
        guard connected, let api, let disk, target.id != nodeID else { throw TransferError.connectionFailed }
        let epoch = generation, sourceID = nodeID
        let (file, size, hash) = try await Task.detached { try Self.stagedSource(url, disk: disk) }.value
        var adopted = false
        defer { if !adopted { try? FileManager.default.removeItem(at: file) } }
        try Task.checkCancellation()
        guard size > 0, epoch == generation else { throw TransferError.invalidFile }
        // Do not cancel admission in mid-flight: we need the ID to cancel the
        // server record if the draft disappears before the response comes back.
        let record = try await Task { try await api.create(source: sourceID, target: target.id, name: filename, size: size, hash: hash) }.value
        let id = record.id
        do {
            try Task.checkCancellation()
            guard epoch == generation else { throw CancellationError() }
            try addPeer(record, disk: disk, source: file)
            adopted = true
            try await withTaskCancellationHandler {
                try await withCheckedThrowingContinuation { (completion: CheckedContinuation<Void, Error>) in
                    chatCompletions[id] = completion
                    Task {
                        guard generation == epoch, let peer = peers[id] else { return }
                        do { try await peer.offer(); await signalAvailable(id) }
                        catch { peer.fail(error) }
                    }
                }
            } onCancel: {
                Task { @MainActor in
                    guard self.generation == epoch, self.chatCompletions[id] != nil else { return }
                    self.peers[id]?.shutdown()
                    self.finish(id, error: CancellationError(), silent: true)
                }
            }
            let clock = ContinuousClock()
            let deadline = clock.now.advanced(by: .seconds(60))
            repeat {
                try Task.checkCancellation()
                let receipt = try await api.get(id)
                if !receipt.active {
                    return try DeviceFileRef.received(receipt, nodeID: target.id, deviceName: target.displayName, size: size)
                }
                try await Task.sleep(for: .milliseconds(400))
            } while clock.now < deadline
            throw TransferError.stalled
        } catch {
            // Use an independent task so a canceled composer can still terminate
            // the transfer. Cloud upload is never a fallback.
            let canceled = error is CancellationError || Task.isCancelled
            if epoch == generation,
               let receipt = try? await Task(operation: { try await api.failReceipt(id, reason: "Chat file transfer failed", canceled: canceled) }).value,
               !canceled, receipt.id == id, receipt.status == "completed",
               let ref = try? DeviceFileRef.received(receipt, nodeID: target.id, deviceName: target.displayName, size: size) {
                return ref
            }
            throw error
        }
    }

    func send(_ url: URL, target: String, targetName: String? = nil) {
        guard !working, let disk, target != nodeID else { return }
        working = true
        let epoch = generation
        sendTask = Task { [weak self] in
            guard let self else { return }
            defer { if self.generation == epoch { self.working = false; self.sendTask = nil } }
            do {
                guard TransferDisk.validName(url.lastPathComponent) else { throw TransferError.invalidFile }
                if self.preview {
                    var record = FileTransfer(id: UUID().uuidString, source_node_id: self.nodeID, target_node_id: target, target_name: targetName, file_name: url.lastPathComponent, file_size: 100)
                    self.update(record)
                    try await Task.sleep(for: .milliseconds(300))
                    guard self.records.contains(where: { $0.id == record.id }) else { return }
                    record.status = "transferring"; record.bytes_transferred = 50
                    self.update(record)
                    try await Task.sleep(for: .milliseconds(300))
                    self.finish(record.id); return
                }
                guard self.connected, let api = self.api else { throw TransferError.connectionFailed }
                let source = try await Task.detached { try Self.stagedSource(url, disk: disk) }.value
                var adopted = false
                defer { if !adopted { try? FileManager.default.removeItem(at: source.0) } }
                guard self.generation == epoch, !Task.isCancelled else { return }
                var record = try await api.create(source: self.nodeID, target: target, name: url.lastPathComponent, size: source.1, hash: source.2)
                guard self.generation == epoch, !Task.isCancelled else { try? await api.fail(record.id, canceled: true); return }
                record.target_name = record.target_name ?? targetName
                do {
                    try self.addPeer(record, disk: disk, source: source.0)
                    adopted = true
                    guard let peer = self.peers[record.id] else { throw TransferError.connectionFailed }
                    try await peer.offer()
                    await self.signalAvailable(record.id)
                } catch {
                    guard self.generation == epoch, !self.terminalIDs.contains(record.id) else { return }
                    if let peer = self.peers[record.id] { peer.fail(error) }
                    else {
                        self.terminalIDs.insert(record.id)
                        self.rememberFailure(record, error: error)
                        self.reportFailure(record.id, error: error)
                    }
                }
            } catch {
                if self.generation == epoch, !Task.isCancelled {
                    let record = FileTransfer(id: UUID().uuidString, source_node_id: self.nodeID, target_node_id: target,
                                              target_name: targetName, file_name: url.lastPathComponent)
                    self.rememberFailure(record, error: error)
                }
            }
        }
    }
    func requestNotificationPermission() async {
        guard !preview, api != nil, !storage.isIsolated else { return }
        let center = UNUserNotificationCenter.current()
        if await center.notificationSettings().authorizationStatus == .notDetermined {
            _ = try? await center.requestAuthorization(options: [.alert, .sound])
        }
    }
    private func notify(_ name: String, success: Bool, peerName: String?, outgoing: Bool) {
        toastTask?.cancel()
        toast = TransferToast(name: name, success: success, peerName: peerName, outgoing: outgoing)
        toastTask = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(4)) } catch { return }
            self?.toast = nil
        }
        guard !preview, !storage.isIsolated else { return }
        Task {
            let center = UNUserNotificationCenter.current()
            let settings = await center.notificationSettings()
            guard settings.authorizationStatus == .authorized || settings.authorizationStatus == .provisional else { return }
            let content = UNMutableNotificationContent()
            let language = defaults.string(forKey: "language")
            let chinese = language == "zh" || (language != "en" && Locale.preferredLanguages.first?.hasPrefix("zh") == true)
            content.title = success ? (chinese ? "文件传输完成" : "File transfer completed") : (chinese ? "点对点传输失败" : "Direct transfer failed")
            content.body = name
            content.sound = .default
            try? await center.add(UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil))
        }
    }
}
