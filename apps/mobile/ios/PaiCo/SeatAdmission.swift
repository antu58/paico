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

    var complete: Bool {
        guard let limit, [2, 4, 20].contains(limit), let devices, let attempt_id,
              !attempt_id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return false }
        return Set(devices.map(\.id)).count == devices.count && devices.allSatisfy { !$0.id.isEmpty }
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
            return phase == .pending && seat.attempt_id == snapshot?.attempt_id ? .exit : .none
        case .pending:
            guard phase != .active, snapshot?.attempt_id == nil || snapshot?.attempt_id == seat.attempt_id else { return .none }
            phase = .pending
            snapshot = seat
        case .active:
            guard phase == .pending, let attempt = snapshot?.attempt_id, !attempt.isEmpty,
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
