import SwiftUI

typealias SeatSubscription = @MainActor (@escaping () -> Void, @escaping () -> Void) -> AnyView

struct SeatPresentation: Identifiable {
    let id: UUID
    let view: AnyView
}

enum SeatExit: Error { case drained, replaced }

// Shared by every REST operation, including requests that bypass Repository.
@MainActor final class SeatAccess {
    nonisolated static let subscriptionRequests = AppEdition.subscriptions
    weak var state: AppState?
    nonisolated init() {}

    static func identify(_ request: inout URLRequest) {
        request.setValue("ios", forHTTPHeaderField: "X-Skiff-Client")
        if UIDevice.current.userInterfaceIdiom == .pad {
            request.setValue("tablet", forHTTPHeaderField: "X-Skiff-Device-Kind")
        }
    }

    func begin(_ request: SeatAdmission.Request) throws -> UUID? {
        try state?.admission.authorize(request)
    }

    func check(_ epoch: UUID?) throws {
        guard let state else {
            if epoch != nil { throw CancellationError() }
            return
        }
        try state.admission.check(epoch)
    }

    func recheck(_ epoch: UUID?) {
        guard let state, state.session != nil, epoch == state.admission.epoch, !state.admission.blocked else { return }
        state.resetWorkspace(keepingSession: true)
        state.admission.phase = .checking
        state.resumeLogin()
    }
}

extension AppState {
    func readIdentity() async throws -> Account? {
        guard !admission.blocked || admission.phase == .checking else { return nil }
        let epoch = admission.epoch
        var account: Account
        do { account = try await repository.get("/api/me") }
        catch is DecodingError { try await rejectIdentity(epoch) }
        catch SkiffError.http(401, _) { try await rejectIdentity(epoch) }
        guard epoch == admission.epoch, session != nil else { return nil }
        guard !account.user_id.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              !account.subject.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              transportAccount.map({ $0.user_id == account.user_id && $0.subject == account.subject }) ?? true else {
            try await rejectIdentity(epoch)
        }
        guard let seat = account.seat else {
            if admission.phase == .checking { admission.phase = .legacy }
            return account
        }
        account.seat = nil
        switch seat.status {
        case .active:
            admission.phase = .active
            startSeatStream()
            return account
        case .pending:
            if transportAccount != nil || admission.phase == .active { resetWorkspace(keepingSession: true) }
            _ = admission.apply(seat, epoch: admission.epoch)
            await refreshSeat(epoch: admission.epoch)
            startSeatStream()
            startAuthRefresh()
        case .evicted, .cancelled:
            await finishSeatLogin(seat)
        }
        return nil
    }

    private func rejectIdentity(_ epoch: UUID) async throws -> Never {
        guard epoch == admission.epoch else { throw CancellationError() }
        try? await auth.clear()
        throw SkiffError.expired
    }

    func resumeLogin() {
        let epoch = admission.epoch
        Task { [weak self] in
            guard let self else { return }
            if busy { for await value in $busy.values where !value { break } }
            guard admission.epoch == epoch, session != nil else { return }
            await refresh(automatic: true)
            startAuthRefresh()
        }
    }

    func openSubscription(_ build: SeatSubscription) {
        guard admission.phase == .pending, subscription == nil, admission.snapshot?.waiting == nil else { return }
        let id = UUID(), epoch = admission.epoch
        let view = build({ [weak self] in
            guard self?.subscription?.id == id else { return }
            self?.subscription = nil
        }, { [weak self] in
            guard let self, subscription?.id == id else { return }
            subscription = nil
            Task { await self.refreshSeat(epoch: epoch) }
        })
        subscription = SeatPresentation(id: id, view: view)
    }

    func receiveSeat(_ seat: Seat, epoch: UUID) async {
        guard epoch == admission.epoch, session != nil else { return }
        switch admission.apply(seat, epoch: epoch) {
        case .activate:
            subscription = nil
            resumeLogin()
        case .exit:
            await finishSeatLogin(seat)
        case .none:
            if admission.snapshot?.waiting != nil { subscription = nil }
        }
    }

    private func finishSeatLogin(_ seat: Seat) async {
        resetWorkspace()
        try? await auth.clear()
        if seat.status == .evicted {
            error = seat.reason == "evicted_after_drain" ? SeatExit.drained : SeatExit.replaced
        }
    }

    func refreshSeat(epoch: UUID) async {
        guard epoch == admission.epoch, admission.watching else { return }
        let previous = admission.snapshot
        do {
            let seat: Seat = try await repository.get("/api/v1/seats")
            guard epoch == admission.epoch, !Task.isCancelled,
                  seat.status != .pending || previous == admission.snapshot else { return }
            await receiveSeat(seat, epoch: epoch)
        } catch {
            await seatFailure(error, epoch: epoch)
        }
    }

    func swapSeat(_ id: String) async {
        guard admission.phase == .pending, !seatSubmitting, let seat = admission.snapshot, seat.waiting == nil,
              seat.complete, let attempt = seat.attempt, seat.devices?.contains(where: { $0.id == id && $0.seat_state == "active" }) == true else { return }
        let epoch = admission.epoch
        seatSubmitting = true
        defer { if epoch == admission.epoch { seatSubmitting = false } }
        do {
            let result: Seat = try await repository.write("/api/v1/seats/swap", "POST", ["attempt_id": attempt, "seat_id": id])
            await receiveSeat(result, epoch: epoch)
        } catch SkiffError.http(409, _) { await refreshSeat(epoch: epoch) }
        catch { await seatFailure(error, epoch: epoch) }
    }

    private func seatFailure(_ error: Error, epoch: UUID) async {
        guard epoch == admission.epoch, !Task.isCancelled, let session else { return }
        switch error {
        case SkiffError.expired, SkiffError.http(401, _): await expireSession(session)
        default:
            if admission.phase == .pending { reportActionError(error) }
        }
    }

    func revokeSeat(_ action: String, fields: [String: String], token: String) async throws {
        let body = try JSONSerialization.data(withJSONObject: fields)
        let (_, response) = try await auth.http.response("/api/v1/seats/" + action, method: "POST", body: body, token: token)
        guard response.statusCode == 204 else { throw SkiffError.invalidResponse }
    }

    @discardableResult
    func cancelSeatLogin() -> Task<Void, Never>? {
        guard admission.phase == .pending || admission.phase == .cancelFailed,
              let id = admission.snapshot?.attempt, let session else { return nil }
        admission.cancel()
        stopSeatStream()
        authRefreshTask?.cancel(); authRefreshTask = nil
        subscription = nil
        let epoch = admission.epoch
        return Task {
            do {
                let original = try await auth.detachSeatLogin() ?? session
                guard epoch == admission.epoch else { return }
                self.session = original
                do { try await revokeSeat("cancel", fields: ["attempt_id": id], token: original.token) }
                catch SkiffError.http(409, _) {
                    try await revokeSeat("logout", fields: [:], token: original.token)
                }
                _ = try? await auth.http.request("/api/logout", method: "POST", token: original.token)
            } catch SkiffError.http(401, _) {
                // Revocation already took effect.
            } catch {
                if epoch == admission.epoch { admission.phase = .cancelFailed }
                return
            }
            if epoch == admission.epoch { resetWorkspace() }
        }
    }

    func stopSeatStream() {
        seatStream?.cancel()
        seatStream = nil
    }

    func startSeatStream() {
        guard sceneActive, admission.watching, seatStream == nil else { return }
        let epoch = admission.epoch
        let service = auth
        seatStream = Task { [weak self] in
            var delay = 1
            while !Task.isCancelled, self?.admission.epoch == epoch {
                do {
                    try await service.streamSeats { [weak self] value in
                        guard !Task.isCancelled else { return }
                        delay = 1
                        await self?.receiveSeat(value, epoch: epoch)
                    }
                } catch SkiffError.expired {
                    await self?.seatFailure(SkiffError.expired, epoch: epoch)
                    return
                } catch {}
                do { try await Task.sleep(for: .seconds(delay)) } catch { return }
                delay = min(30, delay * 2)
                await self?.refreshSeat(epoch: epoch)
            }
        }
    }
}

extension AuthService {
    func streamSeats(_ receive: @MainActor (Seat) async -> Void) async throws {
        let token = try await validSession().token
        var request = URLRequest(url: URL(string: http.gateway.origin + "/api/v1/seats/stream")!)
        request.cachePolicy = .reloadIgnoringLocalCacheData
        request.httpShouldHandleCookies = false
        request.setValue("no-store", forHTTPHeaderField: "Cache-Control")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        request.setValue("Bearer " + token, forHTTPHeaderField: "Authorization")
        request.setValue(http.gateway.origin, forHTTPHeaderField: "Origin")
        await SeatAccess.identify(&request)
        try Task.checkCancellation()
        let (bytes, response) = try await http.transport.bytes(for: request, delegate: NoRedirect())
        defer { bytes.task.cancel() }
        guard let http = response as? HTTPURLResponse else { throw SkiffError.invalidResponse }
        if http.statusCode == 401 { throw SkiffError.expired }
        guard http.statusCode == 200, http.mimeType == "text/event-stream" else { throw SkiffError.invalidResponse }
        var parser = SSEParser()
        try await withTaskCancellationHandler {
            for try await byte in bytes {
                try Task.checkCancellation()
                if let frame = try parser.push(byte), frame.event == "seat" {
                    try await receive(JSONDecoder().decode(Seat.self, from: Data(frame.data.utf8)))
                }
            }
        } onCancel: { bytes.task.cancel() }
    }
}
