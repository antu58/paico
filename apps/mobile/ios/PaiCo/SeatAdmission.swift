import Foundation

struct Seat: Codable, Equatable {
    enum Status: String, Codable { case pending, active, cancelled, evicted }
    struct Device: Codable, Equatable, Identifiable {
        let seat_id, name, kind, seat_state: String
        let connected, busy, recommended: Bool
        let last_used_at: String?
        var id: String { seat_id }
    }
    struct Waiting: Codable, Equatable {
        let seat_id, name, reservation_id: String
    }
    let status: Status
    let attempt_id, activation_id, reason: String?
    let limit, used: Int?
    let devices: [Device]?
    let waiting: Waiting?

    var attempt: String? {
        guard let attempt_id, !attempt_id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return nil }
        return attempt_id
    }

    var complete: Bool {
        guard let limit, [2, 4, 20].contains(limit), let devices, attempt != nil else { return false }
        return Set(devices.map(\.id)).count == devices.count && devices.filter(\.recommended).count <= 3
            && devices.allSatisfy { !$0.id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    }
}

// One epoch per local login. Only the gateway can commit a pending attempt.
struct SeatAdmission {
    enum Phase { case legacy, checking, pending, active, cancelling, cancelFailed }
    enum Action { case none, activate, exit }
    private(set) var epoch = UUID()
    var phase: Phase = .legacy
    private(set) var snapshot: Seat?
    var blocked: Bool { phase != .legacy && phase != .active }
    var watching: Bool { phase == .pending || phase == .active }

    mutating func apply(_ seat: Seat, epoch: UUID) -> Action {
        guard self.epoch == epoch, phase != .cancelling, phase != .cancelFailed else { return .none }
        switch seat.status {
        case .evicted: return .exit
        case .cancelled:
            return phase == .pending && seat.attempt != nil && seat.attempt == snapshot?.attempt ? .exit : .none
        case .pending:
            guard phase != .active, snapshot?.attempt == nil || snapshot?.attempt == seat.attempt,
                  snapshot?.waiting == nil || seat.waiting != nil,
                  snapshot?.complete != true || seat.complete else { return .none }
            phase = .pending
            snapshot = seat
        case .active:
            guard phase == .pending, let attempt = snapshot?.attempt,
                  seat.attempt_id == attempt, let activation = seat.activation_id,
                  !activation.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return .none }
            phase = .active
            snapshot = seat
            return .activate
        }
        return .none
    }

    mutating func cancel() {
        epoch = UUID()
        phase = .cancelling
    }
}

extension SeatAdmission {
    enum Request {
        case identity, seat, subscription, business

        init(_ method: String, _ path: String, subscriptions: Set<String>) {
            switch (method, path) {
            case ("GET", "/api/me"), ("POST", "/api/logout"), ("POST", "/oauth2/token"):
                self = .identity
            case ("GET", "/api/v1/seats"), ("POST", "/api/v1/seats/swap"),
                 ("POST", "/api/v1/seats/cancel"), ("POST", "/api/v1/seats/logout"):
                self = .seat
            default:
                guard subscriptions.contains(method + " " + path),
                      method.range(of: #"\A[A-Z]+\z"#, options: .regularExpression) != nil,
                      path.range(of: #"\A/api/[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*\z"#, options: .regularExpression) != nil
                else { self = .business; return }
                self = .subscription
            }
        }
    }

    func authorize(_ request: Request) throws -> UUID {
        if blocked && (request == .business || (request == .subscription && phase != .pending)) {
            throw CancellationError()
        }
        return epoch
    }

    func check(_ expected: UUID?) throws {
        guard epoch == expected else { throw CancellationError() }
    }
}
