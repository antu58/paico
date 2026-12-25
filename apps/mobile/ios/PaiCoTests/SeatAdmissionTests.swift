import XCTest
@testable import PaiCo

final class SeatAdmissionTests: XCTestCase {
    func testDeviceOrderAndWaiting() throws {
        let data = Data("""
        {"status":"pending","attempt_id":"abc","limit":20,"used":20,
         "devices":[
            {"seat_id":"w","name":"Web","kind":"web","seat_state":"active","connected":true,"busy":false,"recommended":true},
            {"seat_id":"d","name":"Desk","kind":"desktop","seat_state":"draining","connected":true,"busy":true,"recommended":false},
            {"seat_id":"t","name":"Tab","kind":"tablet","seat_state":"active","connected":false,"busy":false,"recommended":true}],
         "waiting":{"seat_id":"d","name":"Desk","reservation_id":"r"}}
        """.utf8)
        let seat = try JSONDecoder().decode(Seat.self, from: data)
        XCTAssertTrue(seat.complete)
        XCTAssertEqual(seat.devices?.filter(\.recommended).map(\.id), ["w", "t"])
        XCTAssertEqual(seat.devices?.filter { !$0.recommended }.map(\.id), ["d"])
        var gate = SeatAdmission()
        _ = gate.apply(seat, epoch: gate.epoch)
        XCTAssertTrue(gate.blocked)
        XCTAssertTrue(gate.watching)
        XCTAssertEqual(gate.snapshot?.waiting?.reservation_id, "r")
        let stale = Data(#"{"status":"pending","attempt_id":"abc","limit":20,"used":20,"devices":[]}"#.utf8)
        _ = gate.apply(try JSONDecoder().decode(Seat.self, from: stale), epoch: gate.epoch)
        XCTAssertEqual(gate.snapshot?.waiting?.reservation_id, "r")
        let other = try JSONDecoder().decode(Seat.self, from: Data(#"{"status":"cancelled","attempt_id":"x"}"#.utf8))
        XCTAssertEqual(gate.apply(other, epoch: gate.epoch), .none)
        let evicted = try JSONDecoder().decode(Seat.self, from: Data(#"{"status":"evicted","reason":"evicted_by_swap"}"#.utf8))
        XCTAssertEqual(gate.apply(evicted, epoch: gate.epoch), .exit)
        gate.cancel()
        XCTAssertFalse(gate.watching)
        XCTAssertEqual(gate.apply(evicted, epoch: gate.epoch), .none)
    }

    func testMalformedSnapshots() throws {
        func snapshot(_ ids: [String]) -> Seat {
            let devices = ids.map { Seat.Device(seat_id: $0, name: "Web", kind: "web", seat_state: "active",
                                                connected: true, busy: false, recommended: true, last_used_at: nil) }
            return Seat(status: .pending, attempt_id: "a", activation_id: nil, reason: nil,
                        limit: 4, used: 4, devices: devices, waiting: nil)
        }
        XCTAssertTrue(snapshot(["a", "b", "c"]).complete)
        for ids in [["a", "a"], ["a", " "], ["a", "b", "c", "d"]] {
            XCTAssertFalse(snapshot(ids).complete)
        }
        var gate = SeatAdmission()
        let pending = Data(#"{"status":"pending","attempt_id":" ","limit":2,"used":2,"devices":[]}"#.utf8)
        let active = Data(#"{"status":"active","attempt_id":" ","activation_id":"x"}"#.utf8)
        _ = gate.apply(try JSONDecoder().decode(Seat.self, from: pending), epoch: gate.epoch)
        XCTAssertEqual(gate.apply(try JSONDecoder().decode(Seat.self, from: active), epoch: gate.epoch), .none)
        XCTAssertTrue(gate.blocked)
    }

    func testSubscriptionRequests() throws {
        var gate = SeatAdmission()
        gate.phase = .pending
        let path = "/api/example"
        let keys: Set<String> = ["GET " + path, "POST /api/example/confirm"]
        typealias Request = SeatAdmission.Request
        XCTAssertThrowsError(try gate.authorize(Request("GET", path, subscriptions: [])))
        XCTAssertThrowsError(try gate.authorize(Request("POST", path, subscriptions: keys)))
        XCTAssertThrowsError(try gate.authorize(Request("get", path, subscriptions: keys)))
        for other in ["/api/examples", "/api/example/more", "/api/Example"] {
            XCTAssertThrowsError(try gate.authorize(Request("GET", other, subscriptions: keys)))
        }
        for alias in ["https://example.invalid/api/example", "//example.invalid/api/example", "/api/./example",
                      "/api/v1/seats/../../example", "/api/%65xample", "/api//example", "/api/example/",
                      "/api/example?x=1", "/api/example#x", "/api/example\\x"] {
            XCTAssertThrowsError(try gate.authorize(Request("GET", alias, subscriptions: ["GET " + alias])))
        }
        let exact = Request("GET", path, subscriptions: keys)
        XCTAssertEqual(exact, .subscription)
        XCTAssertNoThrow(try gate.authorize(Request("POST", "/api/example/confirm", subscriptions: keys)))
        let epoch = try gate.authorize(exact)
        try gate.check(epoch)
        gate.cancel()
        XCTAssertThrowsError(try gate.check(epoch))
        XCTAssertThrowsError(try gate.authorize(exact))
    }

    func testActivation() throws {
        var gate = SeatAdmission()
        let epoch = gate.epoch
        func value(_ fields: String) throws -> Seat { try JSONDecoder().decode(Seat.self, from: Data(fields.utf8)) }
        let pending = try value(#"{"status":"pending","attempt_id":"a","limit":2,"used":2,"devices":[]}"#)
        let committed = try value(#"{"status":"active","attempt_id":"a","activation_id":"x"}"#)
        XCTAssertEqual(gate.apply(pending, epoch: epoch), .none)
        for data in [#"{"status":"active","attempt_id":"a"}"#, #"{"status":"active","attempt_id":"a","activation_id":" "}"#,
                     #"{"status":"active","attempt_id":"b","activation_id":"x"}"#] {
            XCTAssertEqual(gate.apply(try value(data), epoch: epoch), .none)
            XCTAssertEqual(gate.phase, .pending)
        }
        var cancelled = gate
        cancelled.cancel()
        XCTAssertEqual(cancelled.apply(committed, epoch: epoch), .none)
        XCTAssertEqual(cancelled.apply(committed, epoch: cancelled.epoch), .none)
        XCTAssertEqual(gate.apply(committed, epoch: epoch), .activate)
        XCTAssertEqual(gate.apply(committed, epoch: epoch), .none)
        XCTAssertEqual(gate.apply(pending, epoch: epoch), .none)
        XCTAssertEqual(gate.phase, .active)
        gate = SeatAdmission()
        XCTAssertEqual(gate.apply(pending, epoch: gate.epoch), .none)
        XCTAssertEqual(gate.apply(committed, epoch: epoch), .none)
        XCTAssertEqual(gate.phase, .pending)
    }
}
